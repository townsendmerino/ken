package mcp

// Stage 8 Track 2 — exact-answer structural tool handlers.
//
// Four tools sit on top of internal/structural.Index:
//
//   - definition(symbol)     → file(s) defining the symbol
//   - references(symbol)     → file(s) referencing the symbol
//                              (calls + imports + raises)
//   - outline(path)          → structural outline of a file or dir
//   - symbols(path)          → every top-level symbol in a path
//
// All return a preformatted markdown string for wire compatibility
// with semble's existing tool surface (FormatResults shape). Tool
// resolution is name-based, tree-sitter-grade — see each tool's
// AddTool description for the honest framing the agent reads.
//
// Lifecycle: each handler resolves the cached RepoBundle via
// Cache.GetBundle, then calls bundle.StructuralIndex(ctx), which builds
// the structural symbol index lazily on first use (cold-start M0).
// It may return nil for repos whose corpus has no files
// matching a registered extractor — the structural index covers
// ten languages (Python, Go, TypeScript, JavaScript, Java, Rust, C,
// C++, PHP, Ruby); files outside this set are silently skipped at
// Build time. Handlers degrade to a clear "no structural index
// available" text response.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/townsendmerino/ken/engine"
)

// resolveBundleForTool wraps Cache.GetBundle with the same repo-
// argument resolution the search and find_related handlers do:
// args.Repo overrides the configured DefaultRepo; an empty repo
// with no default falls back to a clear "configure repo" error.
// Returns the resolved RepoBundle, or a non-nil MCP-shaped error result
// (the caller returns it directly). No error return — the failure IS the
// *CallToolResult (code review §5).
func resolveBundleForTool(ctx context.Context, cfg *Config, repoArg, outputMode string) (*RepoBundle, *sdk.CallToolResult) {
	// Reuse resolveRepo (server.go) rather than reimplement the
	// explicit-arg-wins-else-default-else-error step — the two used to diverge
	// in wording so an agent got different guidance depending on which of the
	// repo-taking tools it called with no repo.
	repo, err := resolveRepo(cfg, repoArg)
	if err != nil {
		return nil, errorResult(outputMode, err.Error())
	}
	if cfg.Cache == nil {
		return nil, errorResult(outputMode, "server cache unavailable; cannot resolve repo")
	}
	bundle, err := cfg.Cache.GetBundle(ctx, repo)
	if err != nil {
		return nil, errorResult(outputMode, fmt.Sprintf("failed to index %s: %v", redactURLUserinfo(repo), err))
	}
	return bundle, nil
}

// structuralUnavailableResult is the error a structural handler returns when
// StructuralIndex yielded nil. It distinguishes "still building" from
// "genuinely no structural index" (audit R3) so an agent on a large repo
// retries instead of concluding the repo has no symbols.
//
// err is why the lookup came back empty (bundle.structuralErr); nil on a
// bundle path that cannot say, which falls back to StructuralPending.
// Three distinct messages: building, failed (with the build error), and
// unsupported (with file counts by language).
func structuralUnavailableResult(bundle *RepoBundle, err error, outputMode string) *sdk.CallToolResult {
	switch {
	case errors.Is(err, engine.ErrStructuralFailed):
		return errorResult(outputMode, fmt.Sprintf(
			"The structural index failed to build for this repo: %v. "+
				"It will be retried automatically after a short cooldown; try again in about a minute.",
			strings.TrimPrefix(err.Error(), engine.ErrStructuralFailed.Error()+": ")))
	case err == nil && bundle.Workspace != nil:
		// The build finished between StructuralIndex and the state read.
		return errorResult(outputMode,
			"The structural index finished building just now. Retry the call.")
	case errors.Is(err, engine.ErrStructuralBuilding) || (err == nil && bundle.StructuralPending()):
		return errorResult(outputMode,
			"The structural index is still building for this repo (large corpus). "+
				"Retry in a few seconds.")
	}
	return errorResult(outputMode,
		"No structural index available for this repo: "+unsupportedDetail(bundle)+
			"The structural index has no extractors registered for any file in this corpus "+
			"(a repo with no supported source files has no structural index).")
}

// unsupportedDetail lists the indexed files by extension, so an agent can
// see what the corpus holds. Empty when the bundle has no Workspace.
func unsupportedDetail(bundle *RepoBundle) string {
	if bundle.Workspace == nil {
		return ""
	}
	counts := bundle.Workspace.FileCountsByLanguage()
	if len(counts) == 0 {
		return "the index holds no files. "
	}
	exts := make([]string, 0, len(counts))
	for e := range counts {
		exts = append(exts, e)
	}
	sort.Slice(exts, func(i, j int) bool {
		if counts[exts[i]] != counts[exts[j]] {
			return counts[exts[i]] > counts[exts[j]]
		}
		return exts[i] < exts[j]
	})
	parts := make([]string, 0, len(exts))
	for i, e := range exts {
		if i == 8 {
			parts = append(parts, "…")
			break
		}
		if e == "" {
			e = "(no extension)"
		}
		parts = append(parts, fmt.Sprintf("%s ×%d", e, counts[e]))
	}
	return "files by extension: " + strings.Join(parts, ", ") + ". "
}

// noteStale prepends staleNote to a markdown answer when the repo's
// structural answers currently come from the last good index during a
// rebuild. JSON and error results pass through unchanged.
func noteStale(ctx context.Context, cfg *Config, repo, output string, res *sdk.CallToolResult, a any, err error) (*sdk.CallToolResult, any, error) {
	if res == nil || res.IsError || (output != "" && output != "markdown") || len(res.Content) == 0 || cfg.Cache == nil {
		return res, a, err
	}
	bundle, errRes := resolveBundleForTool(ctx, cfg, repo, output)
	if errRes != nil || bundle.Workspace == nil || !bundle.Workspace.StructuralStale() {
		return res, a, err
	}
	if tc, ok := res.Content[0].(*sdk.TextContent); ok {
		tc.Text = staleNote + tc.Text
	}
	return res, a, err
}

// staleNote is prepended to a markdown structural answer served from the
// last good index while a rebuild runs.
const staleNote = "_Note: the structural index is rebuilding after a file change; this answer is from the index before that change._\n\n"

// resolveStructuralIndex is the shared preamble for every structural handler:
// resolve the repo bundle, then build/fetch its StructuralIndex, nil-checking
// both. On any failure it returns a nil index plus a ready-to-return MCP error
// result (the caller returns it as `errResult, nil, nil`); on success errResult
// is nil. Handlers use only the returned index — the bundle is consumed here.
func resolveStructuralIndex(ctx context.Context, cfg *Config, repoArg, outputMode string) (*structuralLookups, *sdk.CallToolResult) {
	bundle, errResult := resolveBundleForTool(ctx, cfg, repoArg, outputMode)
	if errResult != nil {
		return nil, errResult
	}
	// Builds the structural symbol index on first use (lazy — cold-start M0);
	// nil on unsupported corpus or build failure.
	if bundle.StructuralIndex(ctx) == nil {
		return nil, structuralUnavailableResult(bundle, bundle.structuralErr(), outputMode)
	}
	return &structuralLookups{ctx: ctx, ws: bundle.workspace()}, nil
}

// structuralLookups is the structural index as the tool handlers use it:
// the lookups of one tool call, made through the bundle's Workspace.
// resolveStructuralIndex has already established that an index is
// available, so a lookup that fails after that (the index went away
// between the two calls) reads as "nothing found".
type structuralLookups struct {
	ctx context.Context
	ws  *engine.Workspace
}

func (l *structuralLookups) Definition(sym string) []engine.DefinitionSite {
	out, _ := l.ws.Definition(l.ctx, sym)
	return out
}

func (l *structuralLookups) References(sym string) []engine.Reference {
	out, _ := l.ws.References(l.ctx, sym)
	return out
}

func (l *structuralLookups) Callers(sym string) []engine.CallSite {
	out, _ := l.ws.Callers(l.ctx, sym)
	return out
}

func (l *structuralLookups) ValueUses(sym string) []engine.CallSite {
	out, _ := l.ws.ValueUses(l.ctx, sym)
	return out
}

// HasFile reports whether the index holds path as a file.
func (l *structuralLookups) HasFile(path string) bool {
	_, ok, _ := l.ws.OutlineOfFile(l.ctx, path)
	return ok
}

func (l *structuralLookups) Outline(path string) []engine.OutlineEntry {
	out, _, _ := l.ws.OutlineOfFile(l.ctx, path)
	return out
}

func (l *structuralLookups) FilesUnderPath(path string) []string {
	out, _ := l.ws.StructuralFilesUnder(l.ctx, path)
	return out
}

// noMatchHint says what a zero-match path argument was matched as and
// names the nearest directory that does exist.
func (l *structuralLookups) noMatchHint(path string) string {
	dir, _ := l.ws.StructuralNearestDir(l.ctx, path)
	if dir == "" {
		dir = "the repo root"
	}
	return fmt.Sprintf("%q was matched as a path prefix on the indexed files' repo-relative paths "+
		"(an exact file, a directory, or the start of a file name); nothing starts with it. "+
		"The nearest existing directory: %s", path, dir)
}

func (l *structuralLookups) Symbols() []string {
	out, _ := l.ws.Symbols(l.ctx, "")
	return out
}

func (l *structuralLookups) SymbolsInPath(path string) []string {
	out, _ := l.ws.Symbols(l.ctx, path)
	return out
}

// handleDefinition implements the `definition` tool: given a
// symbol name, return the file(s) where it's defined. Tree-sitter-
// grade: collisions return all sites (ordered alphabetically by
// file path); ambiguity is NOT resolved by type.
func handleDefinition(ctx context.Context, cfg *Config, args DefinitionArgs) (*sdk.CallToolResult, any, error) {
	sidx, errResult := resolveStructuralIndex(ctx, cfg, args.Repo, args.Output)
	if errResult != nil {
		return errResult, nil, nil
	}
	sym := strings.TrimSpace(args.Symbol)
	if sym == "" {
		return errorResult(args.Output, "symbol is required"), nil, nil
	}

	sites := sidx.Definition(sym)
	if len(sites) == 0 {
		resp := DefinitionResponse{Symbol: sym, Definitions: []DefinitionRowOut{}}
		return dispatchOutput(args.Output, resp, fmt.Sprintf("No definition found for %q.", sym))
	}

	resp := DefinitionResponse{Symbol: sym, Definitions: make([]DefinitionRowOut, 0, len(sites))}
	for _, s := range sites {
		qname := ""
		if s.Kind == engine.DefinitionKindMethod && s.QName != "" && s.QName != sym {
			qname = s.QName
		}
		resp.Definitions = append(resp.Definitions, DefinitionRowOut{
			File:    s.File,
			Line:    s.Line,
			Kind:    kindLabel(s.Kind),
			QName:   qname,
			EndLine: s.EndLine,
			DocLine: s.DocLine,
		})
	}
	return dispatchOutput(args.Output, resp, renderDefinitionMarkdown(resp))
}

func renderDefinitionMarkdown(r DefinitionResponse) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Definition: `%s`\n\n", r.Symbol)
	if len(r.Definitions) > 1 {
		fmt.Fprintf(&b, "_%d sites — name resolved by identifier, not type. Ambiguous; results ordered alphabetically by file path. Method sites carry their qualified `Type.method` form in parentheses._\n\n", len(r.Definitions))
	}
	for i, d := range r.Definitions {
		loc := d.File
		if d.Line > 0 {
			loc = fmt.Sprintf("%s:%s", d.File, lineSpan(d.Line, d.EndLine))
		}
		if d.Kind == "method" && d.QName != "" {
			fmt.Fprintf(&b, "%d. **%s** — method (%s)\n", i+1, loc, d.QName)
		} else {
			fmt.Fprintf(&b, "%d. **%s** — %s\n", i+1, loc, d.Kind)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// handleReferences implements the `references` tool: given a name,
// return every file where it appears in a recognized syntactic
// context (call site, import statement, or raise statement; the
// per-language extractors map their language-native equivalents
// into these three kinds).
//
// Honest framing in the response header: this is "all places the
// name appears in these specific contexts," not "all places that
// are semantically the same definition's references." A function
// named `parse` and a class field named `parse` in a different
// file both show up; tooling that needs semantic precision should
// use an LSP, not ken's structural index.
func handleReferences(ctx context.Context, cfg *Config, args ReferencesArgs) (*sdk.CallToolResult, any, error) {
	sidx, errResult := resolveStructuralIndex(ctx, cfg, args.Repo, args.Output)
	if errResult != nil {
		return errResult, nil, nil
	}
	sym := strings.TrimSpace(args.Symbol)
	if sym == "" {
		return errorResult(args.Output, "symbol is required"), nil, nil
	}

	refs := sidx.References(sym)
	if len(refs) == 0 {
		resp := ReferencesResponse{
			Symbol:     sym,
			References: []ReferenceRowOut{},
			Totals:     ReferencesRowTotal{},
		}
		return dispatchOutput(args.Output, resp, fmt.Sprintf("No references found for %q.", sym))
	}

	// Group by file so the agent reads "this file uses it in these
	// contexts" rather than a flat list of (file, kind) pairs.
	byFile := make(map[string][]engine.ReferenceKind)
	lines := make(map[string][]int)
	order := make([]string, 0)
	for _, r := range refs {
		if _, ok := byFile[r.File]; !ok {
			order = append(order, r.File)
		}
		byFile[r.File] = append(byFile[r.File], r.Kind)
		lines[r.File] = append(lines[r.File], r.Lines...) // call lines; nil for imports/raises
	}
	sort.Strings(order)

	resp := ReferencesResponse{
		Symbol:     sym,
		References: make([]ReferenceRowOut, 0, len(order)),
		Totals:     ReferencesRowTotal{References: len(refs), Files: len(order)},
	}
	for _, f := range order {
		resp.References = append(resp.References, ReferenceRowOut{
			File:  f,
			Kinds: dedupRefKinds(byFile[f]),
			Lines: lines[f],
		})
	}
	return dispatchOutput(args.Output, resp, renderReferencesMarkdown(resp))
}

func renderReferencesMarkdown(r ReferencesResponse) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# References: `%s`\n\n", r.Symbol)
	fmt.Fprintf(&b, "_%d reference%s across %d file%s. Name-resolved, not type-resolved — same-spelled identifiers in different contexts collapse into one list._\n\n",
		r.Totals.References, pluralS(r.Totals.References),
		r.Totals.Files, pluralS(r.Totals.Files))
	for i, row := range r.References {
		fmt.Fprintf(&b, "%d. **%s** — %s", i+1, row.File, strings.Join(row.Kinds, ", "))
		if len(row.Lines) > 0 {
			fmt.Fprintf(&b, " (call line%s %s)", pluralS(len(row.Lines)), joinLines(row.Lines))
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// maxLinesInMarkdown caps how many line numbers one markdown row lists;
// the JSON output always carries them all.
const maxLinesInMarkdown = 12

// joinLines renders call lines as "4, 9, 31", capped at maxLinesInMarkdown
// with a "+N more" tail.
func joinLines(lines []int) string {
	parts := make([]string, 0, min(len(lines), maxLinesInMarkdown)+1)
	for i, l := range lines {
		if i == maxLinesInMarkdown {
			parts = append(parts, fmt.Sprintf("+%d more", len(lines)-i))
			break
		}
		parts = append(parts, strconv.Itoa(l))
	}
	return strings.Join(parts, ", ")
}

// lineSpan renders a span as "12-30", or "12" for a one-line span or an
// unrecorded end.
func lineSpan(start, end int) string {
	if end > start {
		return fmt.Sprintf("%d-%d", start, end)
	}
	return strconv.Itoa(start)
}

// handleCallers implements the `callers` tool: given a function
// name, return the FILES that contain a call to it, one entry per file,
// and (ADR-048) each file's call sites: the line, and the named function
// or method the call sits in, from the extractor's per-call records.
//
// Honest framing: name-resolved, not type-resolved — the enclosing
// function is exact, but which definition of a same-spelled callee a call
// reaches is not resolved. The Stage 8 Gate 2 precision number (100% on a
// 400-edge sample across 8 languages) is for the file-level edges.
func handleCallers(ctx context.Context, cfg *Config, args CallersArgs) (*sdk.CallToolResult, any, error) {
	sidx, errResult := resolveStructuralIndex(ctx, cfg, args.Repo, args.Output)
	if errResult != nil {
		return errResult, nil, nil
	}
	sym := strings.TrimSpace(args.Symbol)
	if sym == "" {
		return errorResult(args.Output, "symbol is required"), nil, nil
	}

	sites := sidx.Callers(sym)
	valueUses := sidx.ValueUses(sym)
	// path_contains / exclude_path_contains: callers already enumerates every
	// site, so this filters the list with the same per-file decision a search
	// scope makes (engine.Scope), not a limit on what is fetched.
	scope := engine.Scope{PathContains: args.PathContains, ExcludePathContains: args.ExcludePathContains}
	if !scope.IsZero() {
		total := len(sites) + len(valueUses)
		sites = slices.DeleteFunc(sites, func(s engine.CallSite) bool { return !scope.Match(s.File) })
		valueUses = slices.DeleteFunc(valueUses, func(s engine.CallSite) bool { return !scope.Match(s.File) })
		if total > 0 && len(sites)+len(valueUses) == 0 {
			resp := CallersResponse{Symbol: sym, Files: []string{}}
			md := fmt.Sprintf("No callers found for %q in files matching the filter (path_contains=%q, exclude_path_contains=%q); "+
				"%d file%s call or use it outside the filter.", sym, args.PathContains, args.ExcludePathContains, total, pluralS(total))
			return dispatchOutput(args.Output, resp, md)
		}
	}
	if len(sites) == 0 && len(valueUses) == 0 {
		// Empty: same shape in JSON (files: []) so agents don't
		// have to special-case missing data; markdown gets the
		// human-readable hint.
		resp := CallersResponse{Symbol: sym, Files: []string{}}
		md := fmt.Sprintf(
			"No callers found for %q. "+
				"This means no indexed file contains a call to that exact name "+
				"(name-resolved, NOT type-resolved — try the bare method name without a class qualifier).",
			sym)
		return dispatchOutput(args.Output, resp, md)
	}

	// The index returns one CallSite per file, sorted by path; sort
	// anyway so the wire order doesn't depend on that.
	sort.Slice(sites, func(i, j int) bool { return sites[i].File < sites[j].File })
	resp := CallersResponse{
		Symbol: sym,
		Files:  make([]string, 0, len(sites)),
		Sites:  make([]CallerSiteOut, 0, len(sites)),
	}
	for _, s := range sites {
		resp.Files = append(resp.Files, s.File)
		calls := make([]CallOut, 0, len(s.Calls))
		for _, c := range s.Calls {
			calls = append(calls, CallOut{Line: c.Line, Caller: c.Caller})
		}
		resp.Sites = append(resp.Sites, CallerSiteOut{File: s.File, Calls: calls})
	}
	for _, s := range valueUses {
		uses := make([]CallOut, 0, len(s.Calls))
		for _, c := range s.Calls {
			uses = append(uses, CallOut{Line: c.Line, Caller: c.Caller})
		}
		resp.ValueUses = append(resp.ValueUses, CallerSiteOut{File: s.File, Calls: uses})
	}
	resp.Groups = callerGroups(sidx.ws.Root(), resp.Sites, resp.ValueUses)
	return dispatchOutput(args.Output, resp, renderCallersMarkdown(resp))
}

func renderCallersMarkdown(r CallersResponse) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Callers: `%s`\n\n", r.Symbol)
	fmt.Fprintf(&b, "_%d file%s contain%s a call to this name; each call shows its line and the function it's in. "+
		"Tree-sitter-grade, name-resolved, NOT type-resolved._\n\n",
		len(r.Files), pluralS(len(r.Files)), agreeVerb(len(r.Files) == 1, "s", ""))
	writeSites := func(sites []CallerSiteOut) {
		for i, s := range sites {
			fmt.Fprintf(&b, "%d. **%s**", i+1, s.File)
			for j, c := range s.Calls {
				if j == maxLinesInMarkdown {
					fmt.Fprintf(&b, ", +%d more", len(s.Calls)-j)
					break
				}
				sep := ", "
				if j == 0 {
					sep = " — "
				}
				if c.Caller != "" {
					fmt.Fprintf(&b, "%s%d (in %s)", sep, c.Line, c.Caller)
				} else {
					fmt.Fprintf(&b, "%s%d (file scope)", sep, c.Line)
				}
			}
			b.WriteString("\n")
		}
	}
	// With more than one group, each gets a heading (a Go package import
	// path, "(module M)" under a multi-module go.work, or a directory).
	writeGrouped := func(pick func(CallerGroupOut) []CallerSiteOut, flat []CallerSiteOut) {
		if len(r.Groups) < 2 {
			writeSites(flat)
			return
		}
		first := true
		for _, g := range r.Groups {
			sites := pick(g)
			if len(sites) == 0 {
				continue
			}
			if !first {
				b.WriteString("\n")
			}
			first = false
			if g.Module != "" {
				fmt.Fprintf(&b, "### %s  (module %s)\n\n", g.Group, g.Module)
			} else {
				fmt.Fprintf(&b, "### %s\n\n", g.Group)
			}
			writeSites(sites)
		}
	}
	writeGrouped(func(g CallerGroupOut) []CallerSiteOut { return g.Sites }, r.Sites)
	if len(r.ValueUses) > 0 {
		if len(r.Sites) == 0 {
			b.WriteString("**No direct calls, but the name is used as a value — it is not unused.**\n\n")
		} else {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "## Passed as a value (%d file%s)\n\n", len(r.ValueUses), pluralS(len(r.ValueUses)))
		b.WriteString("_Sites where the name is taken as a func value or method expression, or a same-named field is read; " +
			"calls through the func value are not traced._\n\n")
		writeGrouped(func(g CallerGroupOut) []CallerSiteOut { return g.ValueUses }, r.ValueUses)
	}
	return strings.TrimRight(b.String(), "\n")
}

// agreeVerb returns a or b depending on cond — tiny helper to keep
// English subject-verb agreement readable inline (e.g. "1 file
// contains" vs "5 files contain"). Not specific to did/does; the name
// describes the general subject-verb agreement pick.
func agreeVerb(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

// handleOutline implements the `outline` tool: given a file path,
// return the file's structural outline (top-level functions,
// classes, methods). Given a directory path, return the outline of
// every indexed file under that directory.
func handleOutline(ctx context.Context, cfg *Config, args OutlineArgs) (*sdk.CallToolResult, any, error) {
	sidx, errResult := resolveStructuralIndex(ctx, cfg, args.Repo, args.Output)
	if errResult != nil {
		return errResult, nil, nil
	}
	rawPath := strings.TrimSpace(args.Path)
	if rawPath == "" {
		return errorResult(args.Output, "path is required (a file path or directory path relative to the repo root)"), nil, nil
	}
	path := engine.NormalizePath(rawPath)

	// First, try as a single file: if the index has an entry for
	// this exact path, render its outline directly.
	if sidx.HasFile(path) {
		entries := sidx.Outline(path)
		resp := OutlineResponse{
			Path:    path,
			Entries: convertOutlineEntries(path, entries),
		}
		return dispatchOutput(args.Output, resp, formatOutline(path, entries))
	}

	// Otherwise treat as a directory prefix and walk every
	// indexed file under it. Returns empty if the prefix matches
	// nothing.
	files := sidx.FilesUnderPath(path)
	if len(files) == 0 {
		resp := OutlineResponse{Path: path, Entries: []OutlineEntryOut{}}
		// Only a path inside the repo is looked up on disk: "../x" or an
		// absolute path would tell the caller whether a file outside the
		// repository exists.
		if isRegularFileInRepo(sidx.ws.Root(), path) {
			// One file out of the structural index while the rest work: name
			// that, not a repo-wide "no extractors" (F2).
			md := fmt.Sprintf("%q exists but is not in the structural index. Either its extension (%q) has no "+
				"registered extractor, it is over the structural size cap (KEN_STRUCTURAL_MAX_FILE_BYTES), "+
				"or parsing it failed; ken does not record which. It is not retried until the file changes. "+
				"Other files are indexed normally.", path, filepath.Ext(path))
			return dispatchOutput(args.Output, resp, md)
		}
		md := "No indexed files found at or under " + fmt.Sprintf("%q", path) + ". " + sidx.noMatchHint(path) + ". " +
			"Other possible reasons: the files aren't a supported " +
			"language (no registered extractor for that file extension), or the corpus excluded them."
		return dispatchOutput(args.Output, resp, md)
	}

	// Bound the whole-repo dump (audit §6): a path-less outline on a big
	// monorepo would otherwise emit every symbol of every file.
	totalFiles := len(files)
	lo, hi, truncated, overshot := pageWindow(totalFiles, args.Offset, args.Limit, MaxOutlineFiles)
	files = files[lo:hi]

	// Outline each file ONCE (audit §16): keep the raw entries for the
	// markdown render instead of calling sidx.Outline again, and only build
	// the JSON structs when json output was actually requested.
	jsonMode := args.Output == "json"
	// Entries always initialized (audit R15): JSON mode must emit "entries":
	// [] not null on an empty window, matching every other empty path here.
	resp := OutlineResponse{Path: path, Entries: []OutlineEntryOut{}, TotalFiles: totalFiles, Offset: lo, Truncated: truncated, Overshot: overshot}
	if overshot {
		return dispatchOutput(args.Output, resp,
			fmt.Sprintf("offset %d is past the end (%d file%s total). Lower `offset`.", args.Offset, totalFiles, pluralS(totalFiles)))
	}
	type fileOutline struct {
		file    string
		entries []engine.OutlineEntry
	}
	rendered := make([]fileOutline, 0, len(files))
	for _, f := range files {
		entries := sidx.Outline(f)
		if len(entries) == 0 {
			continue
		}
		rendered = append(rendered, fileOutline{file: f, entries: entries})
		if jsonMode {
			converted := convertOutlineEntries(f, entries)
			resp.Entries = append(resp.Entries, converted...)
			resp.ByFile = append(resp.ByFile, OutlineFileEntry{File: f, Entries: converted})
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Outline: `%s` (%d of %d file%s)\n\n",
		path, len(files), totalFiles, pluralS(totalFiles))
	for _, fo := range rendered {
		b.WriteString("## ")
		b.WriteString(fo.file)
		b.WriteString("\n\n")
		b.WriteString(formatOutlineEntries(fo.entries))
		b.WriteString("\n")
	}
	if truncated {
		fmt.Fprintf(&b, "\n_… truncated: showing files %d–%d of %d. Narrow with `path`, or page with `offset: %d`._\n",
			lo+1, hi, totalFiles, hi)
	}
	return dispatchOutput(args.Output, resp, strings.TrimRight(b.String(), "\n"))
}

// isRegularFileInRepo reports whether the repo-relative path names a
// regular file inside root. A path that climbs out ("../x") or is absolute
// is not looked up at all, so the answer never says whether a file outside
// the repository exists.
func isRegularFileInRepo(root, path string) bool {
	p := filepath.FromSlash(path)
	if !filepath.IsLocal(p) {
		return false
	}
	st, err := os.Stat(filepath.Join(root, p))
	return err == nil && st.Mode().IsRegular()
}

// convertOutlineEntries adapts engine.OutlineEntry rows into the
// JSON-stable shape. File is the path being outlined (added so a
// flat Entries slice across multiple files is self-describing).
func convertOutlineEntries(file string, entries []engine.OutlineEntry) []OutlineEntryOut {
	out := make([]OutlineEntryOut, 0, len(entries))
	for _, e := range entries {
		out = append(out, OutlineEntryOut{
			File:      file,
			Name:      e.Name,
			Kind:      kindLabel(e.Kind),
			Container: e.Container,
			Params:    e.Params,
			StartLine: e.StartLine,
			EndLine:   e.EndLine,
			DocLine:   e.DocLine,
		})
	}
	return out
}

// handleSymbols implements the `symbols` tool: given an optional
// path prefix, return every top-level symbol (function or class)
// defined under it. Useful as a "what's in this repo?" or "what's
// in this package?" overview.
func handleSymbols(ctx context.Context, cfg *Config, args SymbolsArgs) (*sdk.CallToolResult, any, error) {
	sidx, errResult := resolveStructuralIndex(ctx, cfg, args.Repo, args.Output)
	if errResult != nil {
		return errResult, nil, nil
	}
	path := strings.TrimSpace(args.Path)
	var names []string
	if path == "" || path == "." {
		names = sidx.Symbols()
	} else {
		names = sidx.SymbolsInPath(engine.NormalizePath(path))
	}
	if names == nil {
		names = []string{}
	}
	// Bound the whole-repo dump (audit §6).
	totalSymbols := len(names)
	lo, hi, truncated, overshot := pageWindow(totalSymbols, args.Offset, args.Limit, MaxSymbols)
	names = names[lo:hi]
	resp := SymbolsResponse{
		PathPrefix:   path,
		Symbols:      names,
		TotalSymbols: totalSymbols,
		Offset:       lo,
		Truncated:    truncated,
		Overshot:     overshot,
	}
	if overshot {
		// Paged past the end (audit R15): tell the agent it overshot rather
		// than returning a silent empty page that reads as "no symbols".
		return dispatchOutput(args.Output, resp,
			fmt.Sprintf("offset %d is past the end (%d symbols total). Lower `offset`.", args.Offset, totalSymbols))
	}
	if totalSymbols == 0 {
		md := ""
		if path == "" {
			md = "No symbols indexed. " +
				"The structural index has no extractors for this corpus."
		} else {
			md = fmt.Sprintf("No symbols found at or under %q. %s.", path, sidx.noMatchHint(path))
		}
		return dispatchOutput(args.Output, resp, md)
	}
	return dispatchOutput(args.Output, resp, renderSymbolsMarkdown(resp))
}

func renderSymbolsMarkdown(r SymbolsResponse) string {
	var b strings.Builder
	shown := len(r.Symbols)
	if r.PathPrefix == "" {
		fmt.Fprintf(&b, "# Symbols (%d of %d total)\n\n", shown, r.TotalSymbols)
	} else {
		fmt.Fprintf(&b, "# Symbols under `%s` (%d of %d total)\n\n", r.PathPrefix, shown, r.TotalSymbols)
	}
	for _, n := range r.Symbols {
		fmt.Fprintf(&b, "- `%s`\n", n)
	}
	if r.Truncated {
		fmt.Fprintf(&b, "\n_… truncated: showing symbols %d–%d of %d. Narrow with `path`, or page with `offset: %d`._\n",
			r.Offset+1, r.Offset+shown, r.TotalSymbols, r.Offset+shown)
	}
	return strings.TrimRight(b.String(), "\n")
}

// pageWindow clamps an offset/limit request against a total, returning
// the half-open [lo, hi) bounds to slice and whether the window stops
// short of the total (i.e. the caller should page or narrow). A
// zero-or-negative limit means "use the cap"; limit is itself capped at
// max so a client can't ask past the hard bound (audit §6).
func pageWindow(total, offset, limit, max int) (lo, hi int, truncated, overshot bool) {
	if offset < 0 {
		offset = 0
	}
	// overshot: the caller paged PAST the end of a non-empty set (audit R15).
	// Handlers surface this as "offset N is past the end (total M)" instead
	// of a silent empty page that reads as "nothing here".
	overshot = total > 0 && offset >= total
	if offset > total {
		offset = total
	}
	if limit <= 0 || limit > max {
		limit = max
	}
	lo = offset
	hi = min(offset+limit, total)
	return lo, hi, hi < total, overshot
}

// === formatting helpers ===

func formatOutline(path string, entries []engine.OutlineEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Outline: `%s`\n\n", path)
	if len(entries) == 0 {
		b.WriteString("_No symbols extracted._")
		return b.String()
	}
	b.WriteString(formatOutlineEntries(entries))
	return strings.TrimRight(b.String(), "\n")
}

func formatOutlineEntries(entries []engine.OutlineEntry) string {
	var b strings.Builder
	for _, e := range entries {
		params := ""
		if len(e.Params) > 0 {
			params = "(" + strings.Join(e.Params, ", ") + ")"
		}
		lines := ""
		if e.StartLine > 0 {
			lines = " — " + lineSpan(e.StartLine, e.EndLine)
		}
		switch {
		case e.Container != "":
			fmt.Fprintf(&b, "  - **%s.%s**%s%s\n", e.Container, e.Name, params, lines)
		case e.Kind == engine.DefinitionKindClass:
			fmt.Fprintf(&b, "- class **%s**%s\n", e.Name, lines)
		default:
			fmt.Fprintf(&b, "- func **%s**%s%s\n", e.Name, params, lines)
		}
	}
	return b.String()
}

func kindLabel(k engine.DefinitionKind) string {
	switch k {
	case engine.DefinitionKindFunction:
		return "function"
	case engine.DefinitionKindClass:
		return "class"
	case engine.DefinitionKindMethod:
		return "method"
	default:
		return "definition"
	}
}

func dedupRefKinds(kinds []engine.ReferenceKind) []string {
	seen := make(map[engine.ReferenceKind]struct{}, len(kinds))
	var out []string
	for _, k := range kinds {
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, refKindLabel(k))
	}
	return out
}

func refKindLabel(k engine.ReferenceKind) string {
	switch k {
	case engine.ReferenceKindCall:
		return "call"
	case engine.ReferenceKindImport:
		return "import"
	case engine.ReferenceKindRaise:
		return "raise"
	case engine.ReferenceKindAnnotation:
		return "annotation"
	case engine.ReferenceKindName:
		return "name"
	default:
		return "reference"
	}
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
