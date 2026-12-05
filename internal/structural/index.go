// Package structural builds a name-based structural index over a code
// corpus, using gotreesitter as the parser. It is the shared foundation
// for ken's Stage 8 work:
//
//  1. Retrieval enrichment (Track 1): produces deterministic per-chunk
//     label prefixes — function name + calls + raises + (optionally)
//     callers / imports / signature / siblings — that get prepended to
//     chunks at index time. Lifts recall by surfacing structurally-
//     related identifiers into the indexed text.
//
//  2. Exact-answer MCP tools (Track 2): exposes `definition`,
//     `references` / `callers`, `outline`, `symbols` over the same
//     index. Fast structural navigation, ranked best-guess, no LSP
//     required.
//
// **Tree-sitter-grade, not compiler-grade.** All resolution is by
// identifier name; we do not do type inference, cross-file overload
// resolution, or scope-precise shadow analysis. For repos with
// name collisions, a single name may resolve to multiple definition
// sites — results are ranked and clearly labeled as ambiguous.
// This is the same relevance-over-completeness trade ken makes for
// retrieval; honest in both directions.
//
// Stage 8 supports sixteen languages via dedicated extractors: Python,
// Go, TypeScript, JavaScript, Java, Rust, C, C++, PHP, Ruby, Kotlin,
// Dart, C#, Swift, Scala, Elixir. (C# was un-parked on gotreesitter
// v0.20.2, which bounded the namespace-recovery recursion that OOM'd it;
// Swift on v0.48.1, which fixed the v0.20.x root=ERROR misparse + 2–6s
// hangs — Swift now degrades gracefully to partial-but-additive labels on
// newer syntax rather than failing. Scala + Elixir added 2026-08-19.)
// Adding another language is a new extract_<lang>.go file plus a row in
// the kenLangToTSLang and langExtractor maps; the surface stays the same.
// Languages whose grammar isn't production-viable — e.g. bash
// (pathologically slow) — silently fall through to the chunker's line
// fallback; see DESIGN.md §10.
//
// # Spans
//
// FuncDef and ClassDef record StartLine/EndLine (1-based, inclusive), and
// DefinitionSite, OutlineEntry and SymbolSpan report them. A
// span is the declaration node exactly as tree-sitter reports it, so what
// it covers is the grammar's choice:
//
//   - A doc comment above a declaration is OUTSIDE the span in every
//     language. For Go, DocLine records where the comment block starts.
//   - Decorators, attributes and annotations on their own lines above the
//     declaration are OUTSIDE the span where the grammar makes them a
//     sibling node: Python decorators (the extractor takes the inner
//     function_definition/class_definition, not decorated_definition, so a
//     decorated function's span starts at `def`), Rust `#[...]`
//     attributes, Dart annotations, Elixir `@doc`/`@spec`, and TypeScript/
//     JavaScript decorators on methods.
//   - They are INSIDE the span where the grammar makes them part of the
//     declaration's modifiers: Java, Kotlin, Scala and Swift annotations,
//     PHP `#[...]` attributes, and TypeScript/JavaScript decorators on a
//     class.
//   - A Go type's span is its type_spec: in `type T struct{…}` that starts
//     on the `type` line; inside a grouped `type ( … )` it starts at T.
//
// A caller that edits by span and wants a decorator or annotation that
// sits outside it should read upward from StartLine.
package structural

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/townsendmerino/ken/internal/repo"
)

// FileStruct captures the structural facts a single corpus file
// contains. One per file. For the CSN bench convention each Python
// file IS one chunk; for multi-chunk-per-file repos a future
// revision will split FileStruct per-chunk.
type FileStruct struct {
	// Path is the file path relative to the corpus root. The corpus
	// root prefix is the caller's responsibility — Build() always
	// stores paths as the relative form it walked.
	Path string

	// Functions: every function or method defined in this file, in
	// AST order. Includes both top-level defs and methods nested
	// inside class bodies.
	Functions []FuncDef

	// Classes: every class defined in this file. Each Class.Methods
	// duplicates the corresponding FuncDef entries from Functions
	// (with the same Name); the duplication keeps "list a class's
	// members" a single lookup rather than requiring a re-scan.
	Classes []ClassDef

	// Imports: every imported module / symbol referenced from this
	// file's import statements. Both `import foo` and `from foo
	// import X` contribute; the value is the leaf name as it appears
	// in the local namespace (X in the latter case, foo in the
	// former).
	Imports []string

	// CallRefs is every call site invoked anywhere in this file, in
	// AST order, NOT deduped. Each record carries the callee leaf
	// name, the receiver expression (empty for bare calls), the
	// 1-based line the call sits on, and the enclosing function /
	// method qualified name (empty if at file top level).
	//
	// This is the Phase 0 substrate (see docs/internal/structural-call-graph-plan.md):
	// later phases will resolve Callee against the corpus-wide
	// `defs` / `methods` maps to produce function-level edges. For
	// the existing Arm B enrichment (ADR-035) and the pass-2
	// callers-by-file index, use the CalleeNames() accessor — it
	// returns the same deduped leaf-name list FileStruct.Calls used
	// to expose, byte-identical to the pre-Phase-0 behaviour.
	CallRefs []CallRef

	// ValueRefs is every `x.Name` selector that is NOT a call target
	// (Go only): a method or function taken as a value — passed as an
	// argument, stored in a field, assigned, returned — or a method
	// expression `T.M`. Plain field reads land here too: syntax alone
	// can't tell them apart. Callee is the selector's field name,
	// Receiver its operand text. Not part of the call graph; read by
	// Index.ValueUses.
	ValueRefs []CallRef

	// Raises: every exception type the file's `raise X(...)`
	// statements name. Dedup'd; order matches first occurrence.
	Raises []string

	// Package is the Go package clause's name ("pull" for `package
	// pull`, "pull_test" for an external test package); empty for every
	// other language. Definition and Callers use it to resolve
	// package-qualified names (`pull.Select`). The Arm B label doesn't
	// read it.
	Package string
}

// CalleeNames returns the deduped list of callee leaf names invoked
// anywhere in this file, in first-appearance order. This is the
// drop-in replacement for the pre-Phase-0 `FileStruct.Calls []string`
// field: Arm B enrichment and the pass-2 callers-by-file index both
// consume this surface and must keep producing identical output.
func (fs *FileStruct) CalleeNames() []string {
	if fs == nil || len(fs.CallRefs) == 0 {
		return nil
	}
	out := make([]string, 0, len(fs.CallRefs))
	seen := make(map[string]struct{}, len(fs.CallRefs))
	for _, r := range fs.CallRefs {
		if r.Callee == "" {
			continue
		}
		if _, dup := seen[r.Callee]; dup {
			continue
		}
		seen[r.Callee] = struct{}{}
		out = append(out, r.Callee)
	}
	return out
}

// FuncDef is one function or method definition.
type FuncDef struct {
	Name           string
	Params         []string // parameter names, in declaration order
	ReturnType     string   // text of the return-type annotation, "" if none
	IsMethod       bool     // true if defined inside a class body
	EnclosingClass string   // name of the enclosing class, "" if top-level

	// StartLine, EndLine are 1-based line numbers spanning the
	// definition (inclusive). Zero values for either field mean
	// "not recorded" — the extractor that produced this FuncDef
	// didn't capture spans. Captured by every extractor as of
	// Phase 0 (docs/internal/structural-call-graph-plan.md). The span
	// is the declaration node as tree-sitter reports it; see "Spans" in
	// the package doc for what that covers per language.
	StartLine int
	EndLine   int

	// DocLine is the first line of the comment block directly above
	// the declaration (no blank line between), else StartLine. Go only
	// (extractGo); 0 for every other language.
	DocLine int
}

// ClassDef is one class definition.
type ClassDef struct {
	Name    string
	Methods []FuncDef

	// StartLine, EndLine are 1-based line numbers spanning the
	// class definition (inclusive). Same semantics as FuncDef:
	// zero values mean "not recorded." Captured as of Phase 0.
	//
	// A Go ClassDef that only groups methods whose receiver type is
	// declared elsewhere (a "shell", from linkMethodToClass) has no
	// declaration in this file, so both stay 0.
	StartLine int
	EndLine   int

	// DocLine: as FuncDef.DocLine. Go only.
	DocLine int
}

// CallRef is one call site recorded by the extractor. Phase 0
// substrate: per-call-site facts that later phases will resolve into
// function-level call-graph edges.
//
// Callee is the leaf name of the call target (`obj.bar(...)` records
// "bar", not "obj.bar" — that matches the BM25 tokenizer's split and
// the pre-Phase-0 file-scoped behaviour). Receiver is the text of
// the receiver expression ("obj" in the example above), empty for
// bare calls; retained because Phase 3 type resolution will use it.
// Line is the 1-based line number the call sits on. EnclosingSymbol
// is the qualified name of the function or method this call lives
// inside (e.g. "SessionManager.Login" or "verifyToken"); empty for
// file-top-level calls (rare; exists for some scripting-language
// files).
type CallRef struct {
	Callee          string
	Receiver        string
	Line            int
	EnclosingSymbol string
}

// CallSite represents one file calling a particular name. Used by the
// reverse call-graph index. There is one CallSite per file; Calls holds
// the individual call sites in it.
type CallSite struct {
	File string

	// Calls is every call to the name in File, in line order, one entry
	// per (line, caller). Filled by Index.Callers at query time from the
	// file's CallRefs; nil on the CallSite values the index stores
	// internally.
	Calls []Call
}

// Call is one call site inside a CallSite's file.
type Call struct {
	// Line is the 1-based line the call expression starts on.
	Line int
	// Caller is the qualified name of the enclosing named function or
	// method (CallRef.EnclosingSymbol): "Server.handle" for a method,
	// "resolveRepo" for a function. A call inside a closure or lambda
	// counts for the named function around it. "" at file scope.
	Caller string
}

// Index is the corpus-wide structural index. Goroutine-safe for reads
// after Build returns; mutation only happens during Build.
type Index struct {
	files map[string]*FileStruct // path → struct

	// Reverse call graph: callee name → files that contain a call
	// to that name. Sorted by file path for stable iteration.
	callers map[string][]CallSite

	// Top-level definition lookup: name → files where the name is
	// defined as a top-level function or class. Sorted by file
	// path. Symbols() and SymbolsInPath() iterate this map ONLY —
	// methods are tracked separately so they don't pollute the
	// symbol-list output.
	defs map[string][]string

	// Method definition lookup: name → files where the name is
	// defined as a method. Keyed by BOTH the bare method name
	// ("Login") AND the qualified Type.method form ("User.Login").
	// The qualified key disambiguates when the same bare method
	// name lives on multiple types in the same file.
	//
	// Stage 8 v0+: methods are queryable by either form. Bare
	// lookup returns every class's method with that name across
	// the corpus; qualified lookup pins down a single type.
	methods map[string][]string

	// maxFileBytes is the size cap the index was built with
	// (BuildOptions.MaxFileBytes resolved); Update applies the same one.
	// 0 (an Index not made by BuildWithOptions) means the default.
	maxFileBytes int64
}

// EnrichOptions toggles which structural facts each variant arm
// surfaces in the per-chunk label. Arm B (the M0d winner) maps to
// EnrichOptions{} — all-false except for the always-on baseline of
// func/calls/raises. Each additional arm in Track 1 sets exactly one
// of the booleans below.
//
// The combined-survivors arm sets multiple booleans true after Track 1
// determines which additions earned their place.
//
// EXPERIMENTAL — none of the four arms below are on the production ship
// path. M0e proved that Callers/Imports/Signature/Siblings do NOT improve
// retrieval (they flood the label and net-regress NDCG; see
// docs/internal/results/m0e-results.md). The shipping Arm B baseline (ADR-035) builds
// EnrichOptions{} (all false) — func/calls/raises only. These fields are
// retained solely for the scripts/materialize_heur.go research/drift
// harness (road-to-1.0 §3 keeps that harness as a known-good reference);
// do not enable them on the indexer path.
type EnrichOptions struct {
	// Callers prepends "called by: A, B, C" (the reverse call graph
	// — files that call this file's defining functions). Brings
	// caller-vocabulary into the doc.
	Callers bool

	// Imports prepends "imports: foo, bar". Brings dependency
	// vocabulary into the doc — useful when the query mentions a
	// library or downstream concept the function uses.
	Imports bool

	// Signature prepends "params: a, b, c | returns: T". Surfaces
	// the interface vocabulary (parameter names, return type) that
	// callers will reference by name.
	Signature bool

	// Siblings prepends "siblings: method_a, method_b" — other
	// members of the same enclosing class. Class-cohesion
	// vocabulary; only fires for methods (top-level functions
	// have no siblings).
	Siblings bool
}

// kenLangToTSLang maps file extensions to gotreesitter grammar names.
// Extending to other languages is a matter of adding extract_<lang>.go
// and adding rows here.
// concurrency: read-only after init (extended only by source edits, never
// at runtime) — safe for concurrent reads.
var kenLangToTSLang = map[string]string{
	".py":   "python",
	".go":   "go",
	".ts":   "typescript",
	".tsx":  "typescript",
	".js":   "javascript",
	".jsx":  "javascript",
	".mjs":  "javascript",
	".cjs":  "javascript",
	".java": "java",
	".rs":   "rust",
	".cpp":  "cpp",
	".cc":   "cpp",
	".cxx":  "cpp",
	".hpp":  "cpp",
	".hh":   "cpp",
	".hxx":  "cpp",
	".c":    "c",
	".h":    "c",
	".php":  "php",
	".rb":   "ruby",
	".kt":   "kotlin",
	".kts":  "kotlin",
	".dart": "dart",
	// .cs (C#) is PARKED — see the note at the bottom of this map.
	".swift": "swift", // un-parked 2026-08-19: gotreesitter v0.48.1 fixed the
	// v0.20.x root=ERROR misparse + 2–6s hangs (real-corpus survey now parses to
	// source_file/accepted in <260ms). extractSwift registered below. Newer Swift
	// syntax still yields localized ERROR nodes → partial-but-additive labels; see
	// extract_swift.go + DESIGN.md §10.
	".scala": "scala", // 2026-08-19: good-fit OO+FP (class/object/trait/def/throw).
	".sc":    "scala",
	".ex":    "elixir", // 2026-08-19: defmodule≈class, def/defp≈func, raise≈raises.
	".exs":   "elixir",
	// .cs (C#) — un-parked 2026-06-06 after gotreesitter v0.20.2 bounded
	// the namespace-recovery sub-parses that OOM'd on v0.20.0-rc3, then
	// RE-PARKED 2026-08-24 for a different defect in the same grammar.
	//
	// On gotreesitter v0.51.0 the c_sharp grammar parses a collection
	// initializer of `{ typeof(T), X.Instance }` entries in time that
	// grows explosively with the entry count. MessagePack's
	// BuiltinResolver.cs — 11 KB, 211 lines — does not finish parsing in
	// two minutes; bisecting its prefixes gives 53 lines → 0.13s, 79 →
	// 3.8s, 85 → 5.4s, 88 → 7.6s, 89 → no completion. Six files in that
	// one repo exceed a 30s cap. Reproduced against raw gotreesitter with
	// no ken code in the path, so it is the grammar, not extractCsharp.
	//
	// Filed upstream as odvcencio/gotreesitter#972 (2026-08-24).
	//
	// This is NOT the v0.20.x OOM: RSS stays flat (~400 MB) while a core
	// spins, so neither the 64 KiB size guard (the file is 11 KB) nor the
	// old memory symptom catches it.
	//
	// Why parking rather than a timeout: ADR-040 keeps the CLI's parse
	// budget OFF so `ken build-index` stays byte-identical across runs,
	// and a wall-clock budget would make enrichment load-dependent —
	// trading a hang for the reproducibility bug that ADR closed. Parking
	// is deterministic and matches the existing precedent for the bash
	// grammar. ken-mcp was never exposed (it sets a 500 ms budget), but
	// `ken index` / `ken build-index` hung outright.
	//
	// extractCsharp stays registered below and keeps its tests, so
	// re-enabling is this one line once upstream fixes the grammar.
}

// langExtractor maps a gotreesitter grammar name to its AST-walking
// extractor. Adding a new language is a new function that fills
// FileStruct and a new entry here.
//
// The extractor receives the source bytes, the root *gotreesitter.Node,
// the *gotreesitter.Language handle (needed for every Type() and
// ChildByFieldName() call — gotreesitter requires the language to
// resolve node type names + field-name indices), and the FileStruct
// to populate.
// concurrency: read-only after init — safe for concurrent reads.
var langExtractor = map[string]func([]byte, *gotreesitter.Node, *gotreesitter.Language, *FileStruct){
	"python":     extractPython,
	"go":         extractGo,
	"typescript": extractTypeScript,
	"javascript": extractTypeScript,
	"java":       extractJava,
	"rust":       extractRust,
	"cpp":        extractCpp,
	"c":          extractCpp,
	"php":        extractPhp,
	"ruby":       extractRuby,
	"kotlin":     extractKotlin,
	"dart":       extractDart,
	"c_sharp":    extractCsharp,
	"swift":      extractSwift,  // un-parked 2026-08-19; see kenLangToTSLang above.
	"scala":      extractScala,  // 2026-08-19
	"elixir":     extractElixir, // 2026-08-19
}

// langCache holds the pool + language handle per grammar. Both are
// needed at extraction time: pool.Parse(...) returns the tree, and
// nodes' Type()/ChildByFieldName() calls all take *Language. Cached
// together so the extractor doesn't re-resolve the grammar.
type langCache struct {
	pool *gotreesitter.ParserPool
	lang *gotreesitter.Language
}

// parserPools caches one langCache per grammar across the process.
// sync.Map for the read-heavy access pattern (same shape as the
// treesitter chunker — allocating a fresh parser per file is
// measurably expensive on real corpora).
// concurrency: sync.Map — concurrent-safe by design (the canonical pattern
// for a package-level cache that IS mutated at runtime; cf. defPatternCache's
// RWMutex in internal/search).
var (
	parserPools sync.Map // map[string]*langCache
)

// Per-file parse budget (cold-start M2 / Task 2). Caps any single file's
// tree-sitter parse — the Arm B enrichment label AND the structural symbol
// index share extractGuarded and this pool, so the budget covers both. On
// exhaustion gotreesitter returns a partial tree with
// ParseStopReason()==ParseStopTimeout, which extractGuarded already rejects;
// the file is SKIPPED (no label / no symbol entry), counted, and logged — the
// build never fails.
//
// Why it exists: gotreesitter's own perf_ratio_budgets.json logs a single-file
// cliff (bootstrap-5.blade.php at 159× aggregate vs a 1.55× median) —
// template-like files can be individually pathological, and the 64 KiB size
// cap (maxEnrichBytes) doesn't catch a small file that merely parses slowly.
//
// DEFAULT 0 (disabled) in the library, deliberately. A finite budget makes a
// budget-brushing parse's skip TIMING-DEPENDENT (enriched on one run, skipped
// on the next), which flakes the cross-run determinism contract:
// TestBuildDeterminism_CrossRun builds the whole ken repo under -race, where a
// healthy ~67 ms file balloons toward the budget. So the deterministic build
// path (BuildAndSerializeIndex / golden / parity) leaves it off; ken-mcp — the
// live server, which needs cliff-resilience, not cross-run byte-identity —
// defaults it to 500 ms (cmd/ken-mcp/internal/server/enrich_budget.go). This history is exactly why the
// earlier fixed 1 s budget was removed; the difference now is (a) the
// ParseStopReason guard turns a timeout into a clean skip, not a corrupt
// partial-tree label, and (b) off-by-default keeps the deterministic path
// deterministic.
var parseBudgetMicros atomic.Uint64

// SetParseBudget sets the process-wide per-file parse budget; 0 disables
// it. A program calls it once at startup, before the first parse: each
// grammar's parser pool is built on first use with the budget in force at
// that moment and keeps it. This package does not read
// KEN_ENRICH_FILE_BUDGET_MS itself; the binaries read it at their edge
// (internal/envcfg.EnrichFileBudgetMicros) and call this.
func SetParseBudget(d time.Duration) {
	if d < 0 {
		d = 0
	}
	parseBudgetMicros.Store(uint64(d / time.Microsecond))
}

// ParseBudget returns the budget SetParseBudget last set (0 = disabled).
func ParseBudget() time.Duration {
	return time.Duration(parseBudgetMicros.Load()) * time.Microsecond
}

// parseBudgetOverrideMicros lets tests set a sub-millisecond budget (the env
// knob is whole-ms). 0 = use SetParseBudget's value. Test-only. NOTE: a small wall-clock
// budget does NOT reliably produce a timeout — gotreesitter checks its deadline
// only at parse-step boundaries, so a trivial file can finish before the first
// check (that made TestParseBudget_ExhaustionSkipsCountsLogs flaky on fast
// runners). To exercise the budget-exhausted handling deterministically, use
// parseBudgetForceTimeout instead of a tiny budget here.
var parseBudgetOverrideMicros atomic.Uint64

// parseBudgetForceTimeout, when true, makes extractGuarded take the
// budget-exhausted path (skip + count + log) after the parse, regardless of the
// real ParseStopReason. Test-only, deterministic — it decouples the assertion
// about ken's handling from gotreesitter's timing-dependent deadline check.
var parseBudgetForceTimeout atomic.Bool

func effectiveParseBudgetMicros() uint64 {
	if v := parseBudgetOverrideMicros.Load(); v != 0 {
		return v
	}
	return parseBudgetMicros.Load()
}

// parseBudgetSkips counts files skipped because their parse hit the budget.
var parseBudgetSkips atomic.Uint64

// ParseBudgetSkips returns how many files have been skipped because their
// tree-sitter parse exceeded KEN_ENRICH_FILE_BUDGET_MS since process start.
func ParseBudgetSkips() uint64 { return parseBudgetSkips.Load() }

// parseBudgetLogf, if set, is invoked once per budget-exhausted file with the
// path and the parse duration. ken-mcp wires it to its stderr logger; nil (the
// default) counts silently. MUST NOT write to stdout (the JSON-RPC channel).
var parseBudgetLogf func(path string, d time.Duration)

// SetParseBudgetLogf installs the per-skip logger. Pass nil to silence. Not
// safe to call concurrently with an in-flight build; wire it once at startup.
func SetParseBudgetLogf(f func(path string, d time.Duration)) { parseBudgetLogf = f }

// budgetReached reports whether a parse that took elapsed ran up to a budget
// of budgetMicros (0 = no budget, never reached).
func budgetReached(budgetMicros uint64, elapsed time.Duration) bool {
	return budgetMicros > 0 && elapsed >= time.Duration(budgetMicros)*time.Microsecond
}

// parseBudgetReached counts files whose parse was accepted but ran up to
// the budget: the recovery passes were cut short, and the tree (so the
// enrichment label) may differ from an unbudgeted parse's.
var parseBudgetReached atomic.Uint64

// ParseBudgetReached returns how many accepted parses ran up to the parse
// budget since process start. Unlike ParseBudgetSkips these files are still
// labelled and indexed; the count says their label depended on the budget,
// which is wall-clock, so it can differ from run to run.
func ParseBudgetReached() uint64 { return parseBudgetReached.Load() }

// parseBudgetReachedLogf, if set, is invoked once per budget-reached file.
// MUST NOT write to stdout (the JSON-RPC channel).
var parseBudgetReachedLogf func(path string, d time.Duration)

// SetParseBudgetReachedLogf installs the per-file "budget reached" logger.
// Pass nil to silence. Wire it once at startup, with SetParseBudgetLogf.
func SetParseBudgetReachedLogf(f func(path string, d time.Duration)) { parseBudgetReachedLogf = f }

// parseBudgetForceReached, when true, makes extractGuarded take the
// budget-reached path for every accepted parse. Test-only: a real one needs
// a parse that outlasts a wall-clock budget.
var parseBudgetForceReached atomic.Bool

func recordParseBudgetReached(path string, d time.Duration) {
	parseBudgetReached.Add(1)
	if parseBudgetReachedLogf != nil {
		parseBudgetReachedLogf(path, d)
	}
}

// recordParseBudgetSkip is called by extractGuarded when a parse times out.
func recordParseBudgetSkip(path string, d time.Duration) {
	parseBudgetSkips.Add(1)
	if parseBudgetLogf != nil {
		parseBudgetLogf(path, d)
	}
}

// langCacheFor returns the cached pool + language handle for a
// grammar, or nil if the grammar isn't registered. Lazy-initialized.
// Same pattern as aikit/chunk/treesitter/chunker.go's poolFor, but
// also caches the *Language handle that all node-API methods need.
func langCacheFor(grammarName string) *langCache {
	if v, ok := parserPools.Load(grammarName); ok {
		return v.(*langCache)
	}
	entry := grammars.DetectLanguageByName(grammarName)
	if entry == nil {
		return nil
	}
	lang := entry.Language()
	if lang == nil {
		return nil
	}
	c := &langCache{
		pool: gotreesitter.NewParserPool(lang,
			gotreesitter.WithParserPoolTimeoutMicros(effectiveParseBudgetMicros()),
		),
		lang: lang,
	}
	actual, _ := parserPools.LoadOrStore(grammarName, c)
	return actual.(*langCache)
}

// Build walks corpusDir, parses every supported source file, and
// returns the populated index. Errors propagate up only for the
// directory walk itself; per-file parse failures are silently
// recorded as missing entries (same graceful-degrade as the
// treesitter chunker).
//
// Walk semantics: uses internal/repo.WalkFS, the SAME gitignore-
// respecting walker the regex+treesitter chunkers use. This is a
// real change from the v0 prototype that called filepath.WalkDir
// directly — that walked every file including build artifacts,
// node_modules, and (the discovery case) ken's own gitignored
// testdata/bench/* corpora of 400k+ tiny .py files. Honoring
// gitignore aligns the structural index's notion of "this repo"
// with what the chunker already considers it to be.
func Build(corpusDir string) (*Index, error) {
	return BuildWithContext(context.Background(), corpusDir)
}

// BuildWithContext is Build with cancellation. The whole-corpus tree-sitter
// parse is the dominant cold-start cost on large polyglot repos (M0: a 44s
// build exceeded an MCP client's tool-call timeout), so the lazy structural
// builder threads the request context here (audit db/mcp §8): workers stop
// pulling jobs once ctx is cancelled and the build returns ctx.Err() instead
// of running a whole core to completion on an abandoned request.
func BuildWithContext(ctx context.Context, corpusDir string) (*Index, error) {
	return BuildWithOptions(ctx, corpusDir, BuildOptions{})
}

// BuildOptions configures BuildWithOptions. The zero value is
// BuildWithContext's behavior.
type BuildOptions struct {
	// MaxFileBytes is the largest file the structural index parses;
	// larger files are left out of it. <= 0 means
	// DefaultMaxStructuralFileBytes. Index.Update keeps the cap the
	// index was built with. It doesn't affect enrichment, whose 64 KiB
	// cap is fixed.
	MaxFileBytes int64

	// Walk carries the walker's limits, so the structural index covers
	// the same files the search index does. Root is ignored. The zero
	// value is the walker's defaults.
	Walk repo.Options
}

// BuildWithOptions is BuildWithContext with options.
func BuildWithOptions(ctx context.Context, corpusDir string, opts BuildOptions) (*Index, error) {
	ix := &Index{
		files:        make(map[string]*FileStruct),
		callers:      make(map[string][]CallSite),
		defs:         make(map[string][]string),
		methods:      make(map[string][]string),
		maxFileBytes: ResolveMaxStructuralFileBytes(opts.MaxFileBytes),
	}

	// Gitignore-aware walk via the same internal/repo.WalkFS path
	// the chunker uses. WalkFS returns repo-relative slash paths
	// in deterministic lexical order; binary files and oversized
	// files are already skipped at the walker layer.
	relPaths, err := repo.WalkFS(os.DirFS(corpusDir), opts.Walk)
	if err != nil {
		return nil, fmt.Errorf("structural.Build: walk %s: %w", corpusDir, err)
	}

	// Pass 1: parse + extract per-file structure. Parallelized in
	// M4 (docs/internal/perf-campaign-startup-query.md) — single-threaded
	// build was the dominant cold-start cost on large multi-language
	// corpora (M0: 1577 ms for 167 Ruby files on jekyll). Per-file
	// work is independent: each goroutine reads its file, borrows
	// from gotreesitter's per-grammar parser pool (thread-safe by
	// design), and extracts into a fresh FileStruct. Results are
	// written into an indexed slice and merged into ix.files in
	// lexical order after the fan-in, preserving the deterministic
	// iteration order that pass 2's lookup maps rely on.
	type fileResult struct {
		rel string
		fs  *FileStruct
	}
	results := make([]*fileResult, len(relPaths))
	type job struct {
		idx int
		rel string
	}
	numWorkers := runtime.NumCPU()
	jobs := make(chan job, numWorkers*2)
	var wg sync.WaitGroup
	for range numWorkers {
		wg.Go(func() {
			for j := range jobs {
				if ctx.Err() != nil {
					// Cancelled: drain the channel without doing work so
					// the feeder goroutine below can finish sending and
					// close(jobs) unblocks. Cheap vs the parse we skip.
					continue
				}
				ext := strings.ToLower(filepath.Ext(j.rel))
				gram, ok := kenLangToTSLang[ext]
				if !ok {
					continue
				}
				abs := filepath.Join(corpusDir, j.rel)
				src, err := os.ReadFile(abs)
				if err != nil {
					continue
				}
				// C2/M7: route through the SAME guarded parse ExtractFile
				// uses — a size ceiling and the ParseStopReason acceptance
				// check. Previously Build parsed unguarded, so a 64 KiB–2 MiB
				// pathological file crashed the whole server / emitted
				// nondeterministic trees (the crash is fixed upstream since
				// gotreesitter v0.20.6). The ceiling here is the structural
				// index's own (ix.maxFileBytes, 1 MiB by default), not the
				// enrichment's 64 KiB.
				fs := extractGuardedCap(gram, j.rel, src, ix.maxFileBytes)
				if fs == nil {
					continue
				}
				results[j.idx] = &fileResult{rel: j.rel, fs: fs}
			}
		})
	}
	for i, rel := range relPaths {
		jobs <- job{idx: i, rel: rel}
	}
	close(jobs)
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Merge results in lexical order (results[i] aligned with
	// relPaths[i], from repo.WalkFS's sorted output). NB (audit §28): this
	// ordered merge does NOT by itself make output deterministic — pass 2
	// below ranges `for path, fs := range ix.files`, a randomized map
	// iteration, so the defs/methods/callers slices are built in random
	// order. Determinism is restored downstream by uniqStringsSorted (defs/
	// methods) and the callers sort. Keep those sorts: without them this
	// merge order would NOT save us.
	for _, r := range results {
		if r == nil {
			continue
		}
		ix.files[r.rel] = r.fs
	}

	ix.buildLookups()
	return ix, nil
}

// buildLookups is pass 2: (re)builds defs, methods and callers from
// ix.files. Shared by BuildWithContext and Update, so a refreshed index
// has exactly the maps a fresh build over the same files would.
func (ix *Index) buildLookups() {
	ix.callers = make(map[string][]CallSite)
	ix.defs = make(map[string][]string)
	ix.methods = make(map[string][]string)

	// Pass 2: build the lookup maps.
	//
	//   defs[name]      → files where `name` is a top-level def
	//                     (function or class). Used by Symbols(),
	//                     SymbolsInPath(), and the unqualified
	//                     Definition() path for top-level matches.
	//   methods[name]   → files where `name` is a method. Indexed
	//                     under BOTH the bare method name AND the
	//                     qualified Type.method form. Methods are
	//                     queryable by either; the qualified form
	//                     disambiguates when the bare name lives
	//                     on multiple types.
	//   callers[name]   → files that invoke `name` (call graph
	//                     reverse). Bare callee names; selector
	//                     expressions like `obj.foo()` contribute
	//                     under "foo".
	//
	// Stage 8 v0+ (this Build): methods land in the methods map so
	// the Track 2 `definition` tool can resolve method lookups.
	// Same file may appear under both bare and qualified keys —
	// the Definition() reader dedupes across the two when merging.
	for path, fs := range ix.files {
		for _, fn := range fs.Functions {
			if fn.IsMethod {
				ix.methods[fn.Name] = append(ix.methods[fn.Name], path)
				if fn.EnclosingClass != "" {
					qual := fn.EnclosingClass + "." + fn.Name
					ix.methods[qual] = append(ix.methods[qual], path)
				}
			} else {
				ix.defs[fn.Name] = append(ix.defs[fn.Name], path)
			}
		}
		for _, cls := range fs.Classes {
			if isShell(cls) {
				continue // groups methods; the type is declared elsewhere
			}
			ix.defs[cls.Name] = append(ix.defs[cls.Name], path)
		}
		for _, callee := range fs.CalleeNames() {
			ix.callers[callee] = append(ix.callers[callee], CallSite{File: path})
		}
	}

	// Sort + dedupe the slices for stable iteration and to
	// collapse same-file double-indexing (e.g. a method indexed
	// under both bare and qualified keys lands one file once per
	// key by construction; defs/methods cross-collision would
	// dedupe here).
	for k := range ix.defs {
		ix.defs[k] = uniqStringsSorted(ix.defs[k])
	}
	for k := range ix.methods {
		ix.methods[k] = uniqStringsSorted(ix.methods[k])
	}
	for k := range ix.callers {
		sort.Slice(ix.callers[k], func(i, j int) bool {
			return ix.callers[k][i].File < ix.callers[k][j].File
		})
	}
}

// Update returns a new Index equal to ix with each of paths (repo-relative,
// slash-separated) brought up to date from disk under corpusDir, and
// whether anything changed. ix itself is not modified — it is immutable
// once built, so readers holding it keep a consistent view — and the
// returned Index shares the untouched files' FileStructs with it.
//
// For each path: a file that exists, that admit accepts (nil admits
// everything — pass the same admission rules the walk used, e.g.
// repo.Matcher.ShouldIndex) and that has a registered extractor is
// re-extracted through the guarded parse Build uses, with the size cap the
// index was built with; a file the guarded parse rejects (over the cap, no
// longer accepted by the parser) leaves the index, with a logf line. A path that no longer
// exists is dropped, with every indexed file under it when it was a
// directory. An existing directory is ignored: pass its files.
//
// The lookup maps are rebuilt over all files (buildLookups), so the cost
// is one re-extraction per path plus a pass over the corpus's recorded
// definitions and calls — no re-parse of unchanged files.
func (ix *Index) Update(corpusDir string, paths []string, admit func(rel string) bool, logf func(format string, args ...any)) (*Index, bool) {
	maxBytes := ix.maxFileBytes
	if maxBytes <= 0 {
		maxBytes = ResolveMaxStructuralFileBytes(0)
	}
	files := make(map[string]*FileStruct, len(ix.files)+len(paths))
	maps.Copy(files, ix.files)
	changed := false
	drop := func(rel string) {
		if _, ok := files[rel]; ok {
			delete(files, rel)
			changed = true
		}
	}
	for _, rel := range paths {
		abs := filepath.Join(corpusDir, filepath.FromSlash(rel))
		fi, err := os.Stat(abs)
		if err != nil {
			drop(rel)
			prefix := rel + "/"
			for p := range files {
				if strings.HasPrefix(p, prefix) {
					drop(p)
				}
			}
			continue
		}
		if fi.IsDir() {
			continue
		}
		gram, ok := kenLangToTSLang[strings.ToLower(filepath.Ext(rel))]
		if !ok || (admit != nil && !admit(rel)) {
			drop(rel)
			continue
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			drop(rel)
			continue
		}
		fs := extractGuardedCap(gram, rel, data, maxBytes)
		if fs == nil {
			if _, had := files[rel]; had && logf != nil {
				logf("structural: %s no longer extracts cleanly (oversized or not accepted by the parser); dropped from the structural index", rel)
			}
			drop(rel)
			continue
		}
		files[rel] = fs
		changed = true
	}
	if !changed {
		return ix, false
	}
	nix := &Index{files: files, maxFileBytes: maxBytes}
	nix.buildLookups()
	return nix, true
}

// isShell reports whether cls only groups methods whose receiver type is
// declared in another file — a ClassDef Go's linkMethodToClass created and
// no type_spec in the file filled in. It has no span; every extractor
// records one for a real declaration. A shell is not a definition: it
// stays in Outline (grouping its methods, span 0) but not in defs, so
// Definition, Symbols and SymbolsInPath leave it out.
func isShell(cls ClassDef) bool { return cls.StartLine == 0 }

// uniqStringsSorted sorts the slice and removes consecutive
// duplicates in place. Returns a slice of length ≤ len(in).
func uniqStringsSorted(in []string) []string {
	if len(in) <= 1 {
		return in
	}
	sort.Strings(in)
	out := in[:1]
	for i := 1; i < len(in); i++ {
		if in[i] != in[i-1] {
			out = append(out, in[i])
		}
	}
	return out
}

// Files returns the per-file structures the index contains, keyed by
// path. Read-only.
func (ix *Index) Files() map[string]*FileStruct { return ix.files }

// File returns the per-file struct for path, or nil if the index has
// no entry for it (unsupported language, parse failure, etc.).
func (ix *Index) File(path string) *FileStruct { return ix.files[path] }

// Callers returns the files that call the given name, sorted by path,
// one CallSite per file, each with its Calls filled from the file's
// CallRefs. Used by the Track 1 "callers" enrichment and the Track 2
// `references` tool. Cost is proportional to the matching files' call
// refs, not the corpus. The returned slice is fresh; callers may modify it.
//
// Matching is by the callee's leaf name. A dotted name (K14) narrows it
// where the call text allows:
//
//   - "pkg.F", when pkg.F resolves to a Go function or type in package
//     pkg (see Definition): calls written `pkg.F(…)` (receiver text
//     "pkg"), plus bare `F(…)` calls in files of package pkg. `x.F(…)` on
//     any other receiver is left out. An import alias (`p "…/pkg"`) is
//     text "p", so its calls don't match.
//   - "Type.method" and "pkg.Type.method": a method's receiver is a
//     variable, whose type the index doesn't know, so these match every
//     call to the leaf name, as a bare name does.
//   - A dotted name that resolves to no definition matches nothing.
func (ix *Index) Callers(name string) []CallSite {
	leaf, keep, ok := ix.callMatch(name)
	if !ok {
		return nil
	}
	files := ix.callers[leaf]
	if len(files) == 0 {
		return nil
	}
	out := make([]CallSite, 0, len(files))
	for _, c := range files {
		calls := callsTo(ix.files[c.File], leaf, keep)
		if keep != nil && len(calls) == 0 {
			continue
		}
		out = append(out, CallSite{File: c.File, Calls: calls})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// callMatch resolves a Callers name to the leaf name calls are indexed
// under, plus a filter on individual calls (nil keeps them all). ok is
// false when a dotted name resolves to no definition.
func (ix *Index) callMatch(name string) (leaf string, keep func(*FileStruct, CallRef) bool, ok bool) {
	last := strings.LastIndexByte(name, '.')
	if last < 0 {
		return name, nil, true
	}
	leaf = name[last+1:]
	sites := ix.qualifiedDefinition(name)
	if len(sites) == 0 {
		return "", nil, false
	}
	for _, s := range sites {
		if s.Kind == DefinitionKindMethod {
			return leaf, nil, true // a method form: matched by bare name
		}
	}
	// Only package-qualified sites: "pkg.F".
	pkg := name[:last]
	return leaf, func(fs *FileStruct, r CallRef) bool {
		return r.Receiver == pkg || (r.Receiver == "" && fs.Package == pkg)
	}, true
}

// callsTo returns every call to callee in fs that keep accepts (nil keeps
// all), sorted by line then caller, with duplicate (line, caller) pairs
// (`f(f(x))`) collapsed.
func callsTo(fs *FileStruct, callee string, keep func(*FileStruct, CallRef) bool) []Call {
	if fs == nil {
		return nil
	}
	var out []Call
	for _, r := range fs.CallRefs {
		if r.Callee == callee && (keep == nil || keep(fs, r)) {
			out = append(out, Call{Line: r.Line, Caller: r.EnclosingSymbol})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Caller < out[j].Caller
	})
	return slices.Compact(out)
}

// ValueUses returns the files where the name is used as a value rather
// than called: `Emit: s.emitTurn`, `run(s.emitTurn)`, `f := s.emitTurn`,
// `(*Server).emitTurn`. Calls made later through the func value are not
// traced. Go only. Matching is by leaf name, so a struct field of the
// same spelling also shows up. Sorted by path; Calls holds each use's
// line and enclosing function.
func (ix *Index) ValueUses(name string) []CallSite {
	leaf := name
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		leaf = name[i+1:]
	}
	paths := make([]string, 0)
	for p, fs := range ix.files {
		if len(fs.ValueRefs) > 0 {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	var out []CallSite
	for _, p := range paths {
		fs := ix.files[p]
		var uses []Call
		for _, r := range fs.ValueRefs {
			if r.Callee == leaf {
				uses = append(uses, Call{Line: r.Line, Caller: r.EnclosingSymbol})
			}
		}
		if len(uses) == 0 {
			continue
		}
		sort.SliceStable(uses, func(i, j int) bool {
			if uses[i].Line != uses[j].Line {
				return uses[i].Line < uses[j].Line
			}
			return uses[i].Caller < uses[j].Caller
		})
		out = append(out, CallSite{File: p, Calls: slices.Compact(uses)})
	}
	return out
}

// Defs returns the files that define the given top-level name, sorted
// by path. Used by the Track 2 `definition` tool.
func (ix *Index) Defs(name string) []string { return ix.defs[name] }

// Stats reports per-language fall-through counts and total files
// indexed, for the bench memo's cost ledger.
type Stats struct {
	TotalFiles    int
	IndexedFiles  int
	UniqueSymbols int // distinct names with at least one definition
	UniqueCallees int // distinct names called by at least one file
}

func (ix *Index) Stats() Stats {
	return Stats{
		IndexedFiles:  len(ix.files),
		UniqueSymbols: len(ix.defs),
		UniqueCallees: len(ix.callers),
	}
}

// dedupAppend is a small helper used by the Python extractor and the
// Enrich path to keep slice order stable while filtering duplicates.
func dedupAppend(dst []string, s string) []string {
	if slices.Contains(dst, s) {
		return dst
	}
	return append(dst, s)
}

// trimAndJoin truncates a comma-joined identifier list to at most n
// entries and returns the joined string. Used by Enrich to keep label
// lines bounded even on chunks with hundreds of callees.
func trimAndJoin(items []string, n int) string {
	if len(items) > n {
		items = items[:n]
	}
	return strings.Join(items, ", ")
}

// nodeStartLine returns the 1-based line number a node starts on, or 0
// if the node is nil. gotreesitter's StartPoint().Row is 0-based; the
// +1 produces the conventional human-readable line number.
func nodeStartLine(n *gotreesitter.Node) int {
	if n == nil {
		return 0
	}
	return int(n.StartPoint().Row) + 1
}

// nodeEndLine returns the 1-based line number a node ends on, or 0 if
// the node is nil.
func nodeEndLine(n *gotreesitter.Node) int {
	if n == nil {
		return 0
	}
	return int(n.EndPoint().Row) + 1
}

// fillSpan sets StartLine/EndLine on a FuncDef from a tree-sitter node.
// Zero-line FuncDef fields mean "the extractor that produced this didn't
// capture a span" — every shipping extractor sets both as of Phase 0.
func (fn *FuncDef) fillSpan(n *gotreesitter.Node) {
	fn.StartLine = nodeStartLine(n)
	fn.EndLine = nodeEndLine(n)
}

// fillSpan sets StartLine/EndLine on a ClassDef from a tree-sitter node.
func (cls *ClassDef) fillSpan(n *gotreesitter.Node) {
	cls.StartLine = nodeStartLine(n)
	cls.EndLine = nodeEndLine(n)
}

// appendCall records one call site. callee is the leaf name (empty
// callees are dropped — they happen on unresolvable call shapes like
// `(f or g)()` or `arr[i]()`). receiver is the text of the receiver
// expression in `obj.bar()` ("obj"), empty for bare calls. callNode
// is the call expression itself, used to compute the 1-based line.
// enclosingSymbol is the qualified name of the enclosing function /
// method ("Type.method" if a method, "func" if top-level), empty at
// file scope.
func (fs *FileStruct) appendCall(callee, receiver string, callNode *gotreesitter.Node, enclosingSymbol string) {
	if callee == "" {
		return
	}
	fs.CallRefs = append(fs.CallRefs, CallRef{
		Callee:          callee,
		Receiver:        receiver,
		Line:            nodeStartLine(callNode),
		EnclosingSymbol: enclosingSymbol,
	})
}

// qualifySymbol composes "Type.method" if enclosingClass is non-empty,
// "method" otherwise. Used by every extractor to compute the
// enclosingSymbol string threaded into its walk function so call sites
// can record which function they live inside.
func qualifySymbol(enclosingClass, name string) string {
	if enclosingClass != "" {
		return enclosingClass + "." + name
	}
	return name
}

// markAnonymousMethods marks the functions recorded from fs.Functions[from]
// on, which an anonymous class body declared with no enclosing class, as
// methods: they stay methods (not the file's top-level functions) though
// they have no class to name.
func markAnonymousMethods(fs *FileStruct, from int) {
	for i := from; i < len(fs.Functions); i++ {
		if fs.Functions[i].EnclosingClass == "" {
			fs.Functions[i].IsMethod = true
		}
	}
}
