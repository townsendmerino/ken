# ken — Developers guide

For SDK authors building on `mcp.Run`, operators tuning the rerank
pipeline, and anyone shipping ken-embedded-corpus binaries to
their users.

If you're a casual agent user wanting to install ken-mcp, see
[USERS.md](USERS.md) instead.

## Contents

- [mcp.Run library — embedded corpora](#mcprun-library)
- [Prebuilt indices (ADR-024)](#prebuilt-indices)
- [Public API surface](#public-api-surface)
- [Personally-namespaced dependencies](#personally-namespaced-dependencies)
- [JSON output mode](#json-output-mode)
- [Custom chunkers](#custom-chunkers)
- [Tuning rerank](#tuning-rerank)
- [Performance expectations](#performance-expectations)
- [Internals + contributing](#internals--contributing)

## mcp.Run library

Ship your SDK's docs as a **single static MCP binary**. Write ~20
lines of Go, `//go:embed` your corpus and the Model2Vec model,
`go build`, push to GitHub releases. Users `brew install`, add
one line to their agent config, and their coding agent has
high-quality local retrieval over your docs. No backend, no
vector DB, no "is the cache stale" question — the binary IS the
corpus, version-pinned by build artifact.

### Canonical pattern

```go
package main

import (
    "context"
    "embed"
    "io/fs"
    "log"
    "os"

    "github.com/townsendmerino/ken/mcp"

    _ "github.com/townsendmerino/aikit/v2/chunk/markdown" // register markdown
    _ "github.com/townsendmerino/aikit/v2/chunk/regex"    // register regex
)

//go:embed all:docs
var docsCorpus embed.FS

//go:embed all:model
var modelDir embed.FS

func main() {
    sub, err := fs.Sub(docsCorpus, "docs")
    if err != nil {
        log.Fatal(err)
    }
    msub, err := fs.Sub(modelDir, "model")
    if err != nil {
        log.Fatal(err)
    }
    // The corpus FS is the second positional argument; Options carries
    // the rest. ModelFS wins over ModelDir (ModelDir is ignored when set).
    if err := mcp.Run(context.Background(), sub, mcp.Options{
        ModelFS:     msub,
        Mode:        "hybrid",
        ChunkerName: "markdown",
        LogWriter:   os.Stderr,
    }); err != nil {
        log.Fatal(err)
    }
}
```

That's the full server. `mcp.Run` blocks on stdio, handling
JSON-RPC, the SDK transport, and graceful shutdown. The `mcp.Run`
path registers the **`search`, `find_related`, and `status`** tools
(plus `reindex_db` when `Options.DB` is set) — the embedded-corpus
surface. The full nine-tool surface including the structural tools
(`definition` / `references` / `callers` / `outline` / `symbols` /
`recently_changed`) is the `cmd/ken-mcp` / `mcp.NewServer` path, which
indexes a live checkout. The embedded model in `model/` is `~60 MB`;
binary lands at roughly that plus the corpus.

### When to use vs not

**Use mcp.Run** when:

- You're shipping a single-purpose docs server (an SDK's docs,
  an internal handbook, a small corpus you control). Version-
  pinned distribution + zero ops.
- You want the user install to be one binary + one config line.

**Don't use mcp.Run** when:

- The corpus is the user's local repo (use `ken-mcp` directly;
  it indexes on-demand with file-watching).
- The corpus is large (>50 MB compressed). Binary size scales
  with the corpus + model; >100 MB binaries are awkward.
- You need DB introspection. The DB path needs the live
  `ken-mcp` binary's `KEN_DB_DSN` wiring, not embedded.

## Prebuilt indices

For embedded-corpus servers, ADR-024 lets you ship a **prebuilt
search index alongside the corpus** to skip the cold-build cost
on first query.

```bash
# Build the index once at release time
ken build-index /path/to/corpus -o /path/to/corpus/.ken/index.bin \
    --mode hybrid --chunker markdown --model /path/to/model
```

Then `//go:embed all:corpus/.ken` alongside the corpus. `mcp.Run`
auto-detects `.ken/index.bin` and loads it instead of indexing.

**Format**: `KEN1` magic + per-chunk records + CRC32 trailer. See
[reference-prebuilt-indices](../scripts/dogfood_structural.go)
for the operational reference.

**Caveat**: prebuilt indices carry the model reference (model
fingerprint + dimensionality). If your build-time model differs
from the runtime model, the index will refuse to load with a
scope-mismatch error. Use the same `--model` path at build and
ship.

## Public API surface

ken's exported packages and their 1.0 stability commitment. **Audit
closed 2026-06-03** (see [road-to-1.0 §4](internal/road-to-1.0.md#4-strategic--positioning-items)):
every public symbol crossing a package boundary has a tier here, plus
a `Stability:` doc-comment on the function/type itself. Three
internal-type leaks through the mcp package surface
(`Config.Mode` → `search.Mode`, `Config.TelemetryLog` →
`search.Telemetry`, `FormatResults([]search.Result)`) were resolved
by adding [`mcp/api_aliases.go`](../mcp/api_aliases.go) — 1.0-stable
`mcp.Mode` / `mcp.Telemetry` / `mcp.Result` type aliases so SDK
authors never need to import `internal/search`.

### ken's own packages

**`github.com/townsendmerino/ken/mcp`** — Hard, 1.0-committed:

- `Run(ctx, fsys, Options) error` — the embedded-corpus server entry.
- `Options{Mode, ChunkerName, ModelDir, ModelFS, LogLevel, LogWriter,
  DB, PrebuiltIndex}` — the configuration struct (the corpus is
  `Run`'s `fsys` argument).
- `NewServer(Config) *sdk.Server` — the on-demand server entry
  (cmd/ken-mcp uses this).
- `Config{Cache, DefaultRepo, Mode, Chunker, Instructions,
  ServerName, ServerVersion, GoTyped, DB, TelemetryLog,
  TelemetryInResponse, UsageRecorder, EmbedModelDir, RerankModelDir,
  Logf}` — server configuration. `GoTyped`, `EmbedModelDir`,
  `RerankModelDir` and `Logf` were added after 1.0 (best-effort).
- `Mode`, `ModeBM25`, `ModeSemantic`, `ModeHybrid`,
  `ModeHybridRerank` — search-pipeline mode + enum values
  (1.0-stable type aliases in [`api_aliases.go`](../mcp/api_aliases.go)
  for `internal/search`'s `Mode`).
- `Telemetry` — per-query timing struct surfaced by
  `Config.TelemetryLog` (alias for `search.Telemetry`).
- `Result` — single search hit returned by ken's hybrid pipeline
  (alias for `search.Result`); consumed by `FormatResults`.
- `Cache`, `NewCache(max, builder)`, `RepoBundle{Workspace, Index,
  StructuralBuilder, Structural}`, `Builder` — repo cache used by tools.
  `Workspace` (best-effort, added after 1.0) is an `*engine.Workspace` that
  serves the bundle on its own; the other three fields remain for Builders
  that assemble an index themselves (ADR-057).
  `Structural` (a `StructuralSource`: `StructuralIndex`,
  `StructuralPending`, `StructuralIfBuilt`, `Close`) takes precedence over
  `StructuralBuilder`; cmd/ken-mcp sets it to an adapter over the
  `engine.Workspace` that built `Index`, so the structural tools follow
  edits (ADR-048). `StructuralBuilder` builds once and never updates.
- `Cache.{Get, GetBundle, Len, Capacity, Close}` — cache
  read/write surface.
- `DBIntegration` interface, `ReindexResult` — DB tier-2 integration.
- `UsageRecorder` interface — savings-store hook.
- All `*Args` types (`SearchArgs`, `DefinitionArgs`, etc.).
- All `*Response` JSON types
  ([mcp/json_responses.go](../mcp/json_responses.go)).
- `FormatResults(header, []Result) string` — semble-compatible
  markdown shape. (Signature accepts the `mcp.Result` alias as of
  the v0.9.x API audit; runtime behaviour unchanged.)
- `Logger`, `LogLevel`, `NewLogger`, `ParseLogLevel`,
  `LogLevelNames` — logging seam used by `Options.LogWriter`
  consumers.
- `DefaultTopK`, `DefaultCacheSize`,
  `DefaultRecentlyChangedCommits`, `MaxRecentlyChangedCommits` —
  default constants; values may tune across minors but the
  symbols stay.
- `ErrPrivateCloneTarget` — typed error for SSRF-blocked clone
  targets; callers may check via `errors.Is`.

**`github.com/townsendmerino/ken/mcp`** — Best-effort (signatures
stable, semantics may evolve between minors):

- `CloneShallow(ctx, url)` — go-git shallow clone with the
  SSRF guard. Useful for custom `Builder` implementations; the
  temp-dir scheme + allow-list may shift.
- `NormalizeKey(source)` — cache key normalization (URL vs
  local path). Same caveat — useful for custom Builders, may
  evolve if the source-key scheme grows.
- `ValidateEnum(name, raw, allowed, fallback, lg)` — env-var
  validation helper. Internal to ken-mcp's own config parsing;
  external consumers should not depend on it.

**`github.com/townsendmerino/ken/mcp/db`** — Hard, 1.0-committed:

- `Setup(ctx, Config) (*Refresher, error)` — wire a DB
  introspection layer for the `reindex_db` tool; `*Refresher`
  satisfies `mcp.DBIntegration`, and `Setup` returns nil for an
  empty DSN.
- `Config{DSN, SampleRows, ReindexInterval, StartupTimeout,
  EnableListen, IncludeSchemas, ExcludeSchemas, LogWriter}` —
  DB integration options.

**`github.com/townsendmerino/ken/engine`** (ADR-046, since v1.9.0) — Hard,
1.0-committed. ken's library surface for embedding as an in-process
context engine (`cmd/ken-mcp` is its first client; `github.com/townsendmerino/tack`
the first external one) — importable without touching any `internal/*`
package:

- `Open(ctx, root, Options) (*Workspace, error)` — builds or loads an
  ADR-039 snapshot of a watched + structural index over a local directory.
- `Options{Mode, Chunker, ModelDir, Watch, Snapshot, DisableEnrichment,
  LazyEnrichment, StagedEmbedding, MmapModel, DenseRetriever,
  StructuralMaxFileBytes, MaxFileBytes, MaxAvgLineBytes, MaxFiles,
  SkipGenerated, DisableFoldMigrations, EmbedCache, LogWriter}`.
  `StructuralMaxFileBytes` caps the files the structural index parses
  (0 → 1 MiB); it is separate from enrichment's fixed 64 KiB cap.
  `MaxFileBytes`, `MaxAvgLineBytes`, `MaxFiles` and `SkipGenerated` are
  the walk's limits (0 → the default; a negative `MaxAvgLineBytes` or
  `MaxFiles` switches that limit off).
- **`engine` does not read the environment (ADR-053).** `Options` is the
  whole configuration; the `KEN_*` variables in the README are read by the
  `ken` and `ken-mcp` binaries and by servers built on the `mcp` package,
  not by `engine`. A program that imports `engine` sets the fields above.
- **Best-effort additions for the ken CLI (composition-root slice 1,
  outside the 1.0 commitment):** `SearchOptions.Telemetry` and
  `SearchOptions.NoArmRanks`; `Hit.Label` (the enrichment line `Hit.Text`
  omits, so `Label+Text` is the stored chunk); `ParseMode`; `Telemetry`
  (alias of `search.Telemetry`); `BuildError` (what `Open` returns when the
  build fails, with the cause in `Err`); `NeuralReranker` with
  `NewNeuralReranker`, `LoadCache`, `SaveCache`, `CacheStats` and the four
  `ErrRerankCache*` errors; `BuildIndexBytes` / `BuildIndexOptions` (the
  pre-built index format); `Workspace.WriteSnapshot`; `InspectSnapshot`,
  `InspectRerankCache`; `SetEnrichFileBudgetLog`.
- **Best-effort additions for the `mcp` package (composition-root slice
  2a, outside the 1.0 commitment):** `Result` (alias of `search.Result`),
  `ModeNames`, `Workspace.{SearchResults, FindRelatedResults, CurrentMode,
  Warming, IndexStatus, StructuralStatus, StructuralPending, OutlineOfFile,
  StructuralFilesUnder}`, `EnrichFileBudgetCounts`, `NormalizePath`,
  `StripLabel`, and `WrapIndex(index, StructuralSource)`, which returns a
  Workspace view over an index someone else built and owns
  (`ErrWrappedIndex` from `Refresh` / `WriteSnapshot` on such a view).
- **Best-effort additions for `mcp.Run` (composition-root slice 2b):**
  `OpenFS(ctx, fsys, StaticOptions)` returns a Workspace over a fixed
  corpus (never watched, no root, no structural index), optionally from a
  pre-built index (`StaticOptions.Prebuilt`; `*PrebuiltError` when it
  cannot be used); `Workspace.ReplaceExtraChunks` (extra chunks that
  replace one another, with an error return); `Workspace.ChunkCount`.
- **Best-effort additions for `ken-mcp` (composition-root slice 3a):**
  `Options.Prebuilt` (the bytes of a pre-built index: `Open` serves it
  frozen, with no watcher and no snapshot, and returns `*PrebuiltError`
  when it cannot be used; `ErrPrebuiltModeMismatch` and
  `ErrPrebuiltChunkerMismatch` name the two fingerprint failures);
  `NewNeuralRerankerSized` and `DefaultRerankCacheSize`; `LazyReranker`
  (`NewLazyReranker`, `Loaded`, `Inner`), which loads its model on the
  first query that reranks; `ModelFingerprint`.
- `StructuralStatus` also reports `IndexedFiles`, `UniqueSymbols` and
  `UniqueCallees` (best-effort).
- `SetEnrichFileBudget(d time.Duration)` — the per-file parse budget
  behind enrichment and the structural index (what
  `KEN_ENRICH_FILE_BUDGET_MS` sets in the binaries). Process-wide, because
  parser pools are shared: call it once before the first `Open`. 0, the
  default, is no budget.
- `Workspace.{Search, SearchMode, SearchFiles, FindRelated}` — return
  `[]Hit`; `SearchMode`/`SearchFiles` also return the effective `Mode`.
  `SearchFiles` restricts hits to a given set of repo-relative paths, for
  "which sections of this one file match" use cases (added in v1.10.0).
  It is exact at any index size: the hits, scores and order are the whole
  ranking's filtered to those files, so it never re-ranks. It still scores
  every chunk; bm25 and hybrid save the whole-index ordering and boosts,
  while semantic and hybrid-rerank cost about what the whole ranking does
  (see `search.(*Index).SearchFilesMode`). Before
  1.13.0 it post-filtered a ranking capped at 5,000
  candidates, which lost hits on larger indexes.
- `Workspace.SearchWith(ctx, query, k, mode, SearchOptions)` — `SearchMode`
  with per-call options (added in v1.13.0). `SearchOptions.BudgetPacking`
  softens file-saturation decay (0.5 → 0.8) for callers that fill a token
  budget from the list; hybrid modes only. The zero value is exactly
  `SearchMode` (ADR-051/052).
- `Hit{File, StartLine, EndLine, Text, Hash, Score, Rank, Gen, BM25Rank,
  DenseRank, HeadingPath}` — `Text` is exactly the file's lines
  `StartLine..EndLine`, without the Arm B enrichment label (fixed in the
  K10 release; 1.9.0–1.10.0 leaked it); `Hash` is sha256(Text), so it
  changes only when the hit's own lines do; `Gen` is
  `WatchedIndex.Generation()` (ADR-042's counter half); `BM25Rank`/
  `DenseRank` are best-effort per-arm ranks for the hybrid modes;
  `HeadingPath` (v1.10.0) is the markdown heading chain enclosing the hit,
  empty for non-markdown hits.
- `Workspace.{Definition, References, Callers, Outline, Symbols}` —
  structural lookups; return `ErrStructuralBuilding` / `ErrNoStructuralIndex`
  while the lazy structural index isn't ready yet / isn't available.
  Their result types alias `internal/structural`'s, with lines (K11,
  ADR-048; zero means "not recorded"):
  `DefinitionSite{File, Kind, QName, Line, EndLine, DocLine}`,
  `OutlineEntry{Name, Kind, Container, Params, StartLine, EndLine,
  DocLine}`, `CallSite{File, Calls []Call}` with `Call{Line, Caller}`
  (one `CallSite` per file; `Caller` is the enclosing named function's
  qualified name, `""` at file scope), and `Reference{File, Kind, Lines}`
  (`Lines` for calls; `nil` for imports and raises). `DocLine` is Go only.
  A span is the declaration node as tree-sitter reports it — doc comments
  are outside it in every language; whether a decorator/annotation is
  inside depends on the grammar (see `internal/structural`'s package doc,
  "Spans"). A dotted name resolves as `Type.method` and, for Go, as
  `pkg.Name` and `pkg.Type.method` (K14); a Go method-grouping "shell" is
  not a definition.
- `Workspace.SymbolAt(ctx, path, line) ([]SymbolSpan, error)` (K12) — the
  symbols whose spans contain the line, innermost first;
  `SymbolSpan{Name, QName, Kind, StartLine, EndLine}`. Empty at file
  scope; `ErrFileNotIndexed` for a path the structural index doesn't hold.
- `Workspace.Refresh(ctx, changed, deleted) error` (K13) — re-read the
  given repo-relative files and bring the search and structural indexes up
  to date before returning (the watcher's flush, synchronously; works with
  `Watch` off). `ErrPathOutsideRoot` for an absolute or escaping path. The
  watcher's own flush now updates the structural index too.
  `Status.StructuralGeneration` counts structural publishes.
- `Workspace.TestsFor(ctx, symbol, maxDepth) ([]TestSite, error)` and
  `Workspace.Callees(ctx, symbol) ([]Callee, error)` (K15) —
  `TestSite{File, QName, StartLine, EndLine, Dir, Depth, Via}` (Go and
  Python test conventions; `Dir` is the package directory to run);
  `Callee{File, Name, Receiver, Line}`.
- `Workspace.Sections(ctx, path) ([]Section, error)` (v1.10.0) — a
  markdown file's heading-bounded sections, in file order; every markdown
  Hit's line range falls inside exactly one returned Section with the
  same `HeadingPath`.
- `Section{HeadingPath, Level, StartLine, EndLine, ApproxTokens}`.
- `Workspace.{Status, Close, Root, SetOnFlush, SetReranker, SetExtraChunks}`.
- **Best-effort, outside the 1.0 commitment:** the escape hatches
  `Workspace.{WatchedIndex, Structural, StructuralIfBuilt}` and the types
  they return, `engine.WatchedIndex`/`engine.Index`/`engine.StructuralIndex`
  (aliases of `search.WatchedIndex`/`search.Index`/`structural.Index`).
  They reach the lower-level surface for callers (like `cmd/ken-mcp`) that
  need per-call telemetry, filters, token budgeting or their own
  structural lookups, which the `Hit`-based methods don't model. An alias
  carries every exported method of its target, so these expose about 53
  methods of `internal/search` and `internal/structural`, and those change
  without notice.
- `Mode`, `ModeBM25`, `ModeSemantic`, `ModeHybrid`, `ModeHybridRerank`,
  `Telemetry`, `Reranker`, `RerankerOption`, `With{RerankN,
  RerankBlendBeta, AdaptiveRerankN}`, `VecCache` — aliases/wrappers over
  `internal/search`'s equivalents, same pattern as `mcp/api_aliases.go`.
- `ApproxTokens(s string) int` — the same dependency-free token-count
  heuristic `mcp/token_budget.go` uses internally, exported for callers
  assembling their own context budget.

### ken's `internal/*`

All `internal/` packages are **not public**. They're stable
across `ken-mcp` releases but you should not import them from
external code — they may break without ADR.

### aikit packages

ken consumes aikit (
[github.com/townsendmerino/aikit](https://github.com/townsendmerino/aikit))
as a separate module — `require github.com/townsendmerino/aikit/v2`
+ `aikit/chunk/treesitter/v2` in [go.mod](../go.mod) (v2.2.0 and v2.0.0 as
of this writing; the import paths carry the `/v2`). **aikit is past 1.0**, so its hard-tier algorithm packages (`topk`,
`ann`, `bm25`, `embed`, `encoder`, `fuse`, `chunk` + subpackages) are
1.0-committed — ken 1.0's own stability promise composes cleanly on top
of them. ken's CHANGELOG records every aikit bump; the v0.4.1 → v1.0.0
pin (2026-06-06) was validated byte-identical (full suite + build-parity
+ the `grammar_subset` drift guard green), so it changed no behavior.

The full aikit stability table is in
[aikit/README.md](https://github.com/townsendmerino/aikit#stability).
The summary:

- **Hard, 1.0-committed**: `topk` · `ann.New/Flat/Hit` · `bm25` ·
  `embed` · `encoder.Load/Encoder` · `chunk.Chunker/Chunk/...` ·
  `fuse.RRFWeighted` (consolidated onto from `internal/search`'s
  hand-rolled RRF in v0.9.x).
- **Best-effort**: concrete chunker structs (use
  `chunk.Get("regex")` instead), `chunk/treesitter` (depends on
  pre-1.0 gotreesitter), `encoder.LoadQ8`, HNSW internals,
  `decoder` + `tokenizer` (v0.2.0 generative-half packages — explicitly
  best-effort under aikit's own README stability section).

ken pins aikit via `require`; bumping the minor follows ken's
own release rhythm.

### Local aikit development (`go.work`)

ken and aikit are **separate repos**, normally consumed via the
proxy-pinned versions in [go.mod](../go.mod). When you need to change
aikit and ken together — before aikit is tagged — use a Go workspace so
ken builds against your local aikit checkout instead of the pinned release:

```bash
git clone https://github.com/townsendmerino/aikit   # as a sibling of ken/
cd ken
go work init
go work use . ../aikit ../aikit/chunk/treesitter
```

That writes a `go.work` (gitignored — a per-machine dev convenience, never
committed) pointing ken at `../aikit`, so `go build` / `go test` pick up
your local aikit edits immediately — no tag-and-publish round-trip.

**`GOWORK=off` is the production path.** With the workspace active you're
building against *uncommitted* aikit, which is NOT what ships. Validate the
real, proxy-pinned dependency graph by disabling the workspace:

```bash
GOWORK=off go build ./...   # build against the go.mod-pinned aikit
GOWORK=off go test ./...     # exactly what CI runs — CI has no go.work
```

Cross-repo change workflow: edit aikit locally (workspace picks it up) →
commit + **tag** aikit → `GOWORK=off go get github.com/townsendmerino/aikit@<tag>`
in ken → re-validate with `GOWORK=off`. Never pin ken's `go.mod` to an
untagged aikit commit — the workspace is for iteration, the tag is for
shipping.

## Personally-namespaced dependencies

Two of ken's dependencies live under personal GitHub namespaces rather
than an org: `github.com/townsendmerino/aikit` (ken's own algorithm
packages, ADR-034) and `github.com/odvcencio/gotreesitter` (the pure-Go
tree-sitter that backs the treesitter chunker + Arm B enrichment). This
is a deliberate, documented choice — not an oversight. If you're
evaluating ken for adoption, here's the supply-chain picture and the
exit paths.

### Why these deps, and the namespace stance

- **`gotreesitter` is a hard constraint, not a preference.** ken's whole
  premise is *pure Go, no cgo, single static cross-compiled binary*
  (see [CLAUDE.md](../CLAUDE.md) constraints). That rules out the
  canonical C tree-sitter and its cgo bindings. `odvcencio/gotreesitter`
  is the viable pure-Go GLR tree-sitter with the grammar coverage ken's
  sixteen languages need. It's a **third-party** dependency: ken
  consumes its published tags directly (currently `v0.59.0`) — there is
  **no `replace` directive and no source fork** in this repo, so there's
  no parallel codebase for ken to maintain.
- **The namespace itself carries no supply-chain weight.** A personal
  namespace and a one-member org are the same single point of failure
  with different branding; what actually protects an adopter is hash
  pinning + tags + CI, all of which are in place (`go.sum` pins every
  dep by content hash; bumps are gated by ken's test suite). The
  decision to stay under `townsendmerino` rather than migrate to an org
  is recorded in the 1.0 roadmap (#18); the escape hatch, if `aikit`
  ever gains third-party *library* adoption, is a vanity import path
  (`go.<domain>/…`) rather than a GitHub org transfer.

### The gotreesitter delta ken carries

ken carries exactly **one** runtime mitigation against a known
`gotreesitter` limitation — a guard, not a code patch:

> **`(*Parser).Parse` can fatal-stack-overflow on large source files.**
> Its result-tree construction (`buildResultFromNodes`) recurses
> without a bound; on big real-world files (e.g. cobra's 117 KB
> `completions_test.go`) it overflows the goroutine stack. A Go stack
> overflow is a **fatal runtime error** — `recover()` can't catch it,
> it bypasses the library's `(tree, err)` contract, and it takes down
> the **whole host process**. The library exposes no depth/node/stack
> cap to bound it defensively, and its timeout knob fires too late
> (the overflow happens in synchronous recursion).

**Mitigation in ken:** [`internal/structural/extract_file.go`](../internal/structural/extract_file.go)
skips enrichment-time parsing for any file larger than
`maxEnrichBytes = 64 << 10` (64 KiB) and treats it as a graceful no-op
(same path as an unregistered extension). This is a **byte-threshold
proxy** for a node/recursion cost we can't express through the API — it
clears every case ken has hit, but a smaller-yet-pathological file
could in principle still overflow. The full investigation, minimal
repro, and ruled-out hypotheses (it's size/node-count, *not* nesting
depth) are in
[docs/internal/upstream-gotreesitter-overflow.md](internal/upstream-gotreesitter-overflow.md).

**The upstream plan (roadmap #18c).** ken has no patch to "merge
upstream" — what we have to contribute is (1) the bug report + repro
above, **filed as [odvcencio/gotreesitter#110](https://github.com/odvcencio/gotreesitter/issues/110)**,
and optionally (2) a PR making `buildResultFromNodes` iterative or
adding a configurable depth/node budget so `Parse` degrades through its
documented error / stop-reason channel instead of `fatal error`. Once
either lands and `Parse` stops fatally overflowing, **the 64 KiB guard
can be removed**. Until then the guard stays, and a `gotreesitter` bump
should re-run the
treesitter fixture tests + the grammar-subset drift guard
([`internal/buildchecks/subset_test.go`](../internal/buildchecks/subset_test.go))
before pinning.

**Stability tier reminder:** the treesitter chunker is **best-effort**,
not 1.0-committed, *precisely because* it depends on pre-1.0
`gotreesitter` (see the aikit stability summary above). The default
`regex` chunker has no such dependency.

## JSON output mode

All nine MCP tools accept `output: "json"` for a typed
JSON response instead of markdown. The response shapes are
defined in [mcp/json_responses.go](../mcp/json_responses.go) and
are part of the 1.0-stable surface.

### Response types

- `SearchResponse{Query, Mode, Results[], Filter?}` — `search`.
- `FindRelatedResponse{Anchor, Results[]}` — `find_related`.
- `DefinitionResponse{Symbol, Definitions[]}` — `definition`.
- `ReferencesResponse{Symbol, References[], Totals}` — `references`.
- `CallersResponse{Symbol, Files[]}` — `callers`.
- `OutlineResponse{Path, Entries[], ByFile?}` — `outline`.
- `SymbolsResponse{PathPrefix, Symbols[]}` — `symbols`.
- `RecentlyChangedResponse{PathPrefix?, Considered, Commits[]}` —
  `recently_changed` (each commit: hash, short_hash, subject,
  author_name/email, when (RFC3339), changed_files).
- The `status` tool also accepts `output: "json"` and returns
  the full `status.Status` struct.

### Behavior

- Default (`output` empty or `"markdown"`): markdown response,
  unchanged from semble's wire format.
- `output: "json"`: indented JSON, deterministic field order
  (Go struct tags).
- `output: "yaml"` (or any other value): friendly error rather
  than silent fallback. Agents that mis-spell `"jsom"` see the
  typo, not the wrong format.

### Adding fields

Adding a new field to a response struct is non-breaking; renaming
or removing one is a breaking change requiring an ADR.

## Custom chunkers

A **chunker** turns a file's bytes into a slice of `chunk.Chunk`
records. ken ships four: `regex` (default), `treesitter` (opt-in
per ADR-010/011), `line` (universal fallback) and `markdown`
(documentation-aware, for docs corpora).

### The Chunker interface (ADR-032, 1.0-stable)

```go
// aikit/v2/chunk/registry.go
type Chunker interface {
    Chunk(source []byte, language string, chunkSize int) ([]Chunk, error)
    SupportedLanguages() []string // empty = all languages
    Name() string
}

// aikit/v2/chunk/chunk.go (abridged)
type Chunk struct {
    File      string // path relative to the index root; the caller sets it
    StartLine int    // 1-indexed inclusive
    EndLine   int    // 1-indexed inclusive
    Text      string // exact source slice for [StartLine, EndLine]
    // … plus an internal Tombstoned marker used by incremental indexing
}
```

The **byte-fidelity invariant** holds for the structural chunkers
(`regex`, `treesitter`): concatenating every chunk's `Text`
reproduces the source. The `line` chunker is the documented exception:
it emits overlapping line windows, so its concatenation is a superset
of the source. ken's Arm B enrichment (ADR-035) intentionally violates
this at the indexer layer — the chunker itself still satisfies it
on raw source.

### Registering a new chunker

Chunkers self-register via blank-import. The pattern (from
`aikit/v2/chunk/regex/chunker.go`):

```go
func init() { chunk.Register("regex", New()) }
```

To use a custom chunker:

```go
import (
    "github.com/townsendmerino/aikit/v2/chunk"
    _ "your/module/chunker/foo" // registers "foo" via chunk.Register("foo", …)
)

// In mcp.Run:
mcp.Options{
    ChunkerName: "foo",
    // ...
}
```

SupportedLanguages() advertises which languages the chunker handles;
an empty slice means all of them.

## Tuning rerank

The neural reranker is opt-in (`KEN_MCP_RERANK=on`). When enabled,
it re-scores the top-N hybrid candidates using CodeRankEmbed,
blending the neural cosine with the hybrid score. Lift on the
public bench: +0.165 NDCG@10 on CoIR-CSN-Python.

### When to enable

- **Default off**: most agent queries don't need it; hybrid is
  already strong.
- **Turn it on when**: queries are ambiguous (multiple plausible
  matches, agent picking wrong), or the corpus has high name
  collision (many `Login` definitions across files). The +30 ms
  per-query cost is usually worth it.

### Knobs

| Variable | Default | What it does |
|---|---|---|
| `KEN_MCP_RERANK_MODEL_DIR` | (none) | CodeRankEmbed snapshot. ken-mcp has no default: with `KEN_MCP_RERANK=on` and this unset it logs a warning and serves plain hybrid. `ken download-model --rerank` fetches one to `~/.ken/rerank-model`. (The `ken` CLI differs: `--rerank-model`, then `$KEN_RERANK_MODEL_DIR`, then `~/.ken/rerank-model`.) |
| `KEN_MCP_RERANK_TOP_N` | `50` | How many hybrid candidates to rerank. Higher = better quality but slower. 50 is the M0-validated sweet spot. |
| `KEN_MCP_RERANK_BETA` | `0.25` | Blend weight. `0` = pure hybrid (no rerank effect); `1` = pure neural (regresses on semble's bench). `0.25` is the M0-validated default. |
| `KEN_MCP_RERANK_QUANT` | `int8` | As of aikit v1.5.0 `int8` reaches `f32` latency parity (matmulBTQ8 dequant-then-SIMD fix) at ~140 MB resident vs ~547 MB and ~21× less runtime scratch, cosine 0.997 vs f32 — so it's the default. Pass `f32` for the full-precision path. |
| `KEN_MCP_RERANK_ADAPTIVE` | empty | `THRESHOLD:MINN` (e.g. `0.30:10`). When stage-1 is confident, rerank only the top MINN. 2-5× win on the typical workload. |
| `KEN_MCP_RERANK_CACHE_SIZE` | `32768` | LRU bound for the per-process rerank cache (doc-embedding entries). |
| `KEN_MCP_RERANK_CACHE` | `~/.ken/rerank-cache-<quant>.bin` | Persistent cache path. Empty string disables persistence. The `ken` CLI reads `KEN_RERANK_CACHE` for the same purpose. |
| `KEN_MCP_RERANK_TELEMETRY` | `off` | Append the per-query rerank telemetry line to the `search` result text (see Performance expectations). |

### M9 persistent cache

The reranker maintains an LRU of `(query, candidate) → cosine`
results. Persisted across restarts at
`~/.ken/rerank-cache-{f32,int8}.bin`. 40× warm-cache speedup
empirically (M9 memo). The cache is scope-keyed by
`<model_name>:<quant>:<embed_dim>` — switching models or quants
gets a clean cold cache; the disk file stays untouched until the
next compatible run saves over it.

### Lazy load (M2)

As of [ADR-036](internal/DECISIONS.md#adr-036-close-the-startup--query-latency-perf-campaign), the rerank model loads on
the **first hybrid+rerank query**, not at startup. ken-mcp
startup with `KEN_MCP_RERANK=on` is now indistinguishable from
unset (~30 ms median). The 491 ms encoder.Load wall moves to the
first query that actually engages the reranker. If you boot
ken-mcp with rerank on but issue only hybrid queries, the cost
is never paid.

## Performance expectations

Measured on M-series Mac, darwin/arm64, Go 1.26.3, GOMAXPROCS=8.
Numbers from [perf-startup-m0-baselines.md](
internal/results/perf-startup-m0-baselines.md) +
[perf-startup-m4-results.md](internal/results/perf-startup-m4-results.md)
(post-M2 + M4).

### Cold-start budget (first servable query)

| Corpus | Files | Chunks | Cold-start total | Dominant cost |
|---|---:|---:|---:|---|
| tiny (testdata/repo) | 6 | 6 | ~134 ms | embed.Load (~53 ms) + chunk/embed |
| medium (ken itself) | 250 | 1,667 | ~555 ms | search.FromFS (chunk + embed) |
| large (jekyll, 1k files) | 766 | 1,865 | ~1,309 ms | search.FromFS + structural.Build (parallelized) |

### Query latency (warm, sub-millisecond on all sizes)

| Corpus | p50 | p95 | p99 |
|---|---:|---:|---:|
| tiny | 0.27 ms | 0.36 ms | 0.60 ms |
| medium | 0.78 ms | 3.36 ms | 14.17 ms |
| large | 0.92 ms | 1.07 ms | 1.15 ms |

The medium p99 of 14 ms is an outlier (GC pause or scheduler);
typical responses are well under a millisecond. Per-query telemetry
is exposed via `KEN_MCP_RERANK_TELEMETRY=on` for end-of-response
diagnostics.

### Indexing throughput

- Per-file chunk + embed cost is parallelized across NumCPU
  workers (ADR-030).
- structural.Build is parallelized as of M4 (ADR-036): 3.5× on
  jekyll, 4.5× on ken itself.
- Sequential 14.7k-file CSN benchmark indexes in ~12 s on this
  hardware. Scales linearly with file count and chunk count.

### Memory

- Embedding model: ~60 MB resident.
- Rerank model (f32): ~547 MB resident. Q8 variant: ~140 MB.
- Per-corpus index: ~8 KB per chunk (BM25 posting + embed vec).
- Repo cache: bounded by `KEN_MCP_CACHE_SIZE` (default 16 repos);
  each repo's working set is its index + structural + rerank
  cache LRU.

### Token savings

Reported by the `status` tool. ken returns ~40× fewer tokens
than `grep + Read` for the same recall (see
[BENCH.md](BENCH.md#token-budget-recall--agent-side-efficiency)
for methodology).

## Internals + contributing

- **[DESIGN.md](DESIGN.md)** — architecture spec: pipeline,
  fusion algorithm, embed implementation, license chain.
- **[DECISIONS.md](internal/DECISIONS.md)** — every ADR. Read these
  before proposing structural changes — most paths have already
  been explored.
- **[BENCH.md](BENCH.md)** — NDCG@10 / token-budget bench
  methodology. Every quality claim ships with a reproducible
  command.
- **[PERF.md](internal/PERF.md)** — performance discipline. Same
  reproducibility rule for perf claims.
- **[road-to-1.0.md](internal/road-to-1.0.md)** — current state of every
  1.0 ship-list item, plus closed/killed/deferred reasons.
- **[Issues](https://github.com/townsendmerino/ken/issues)** —
  bug tracker. The maintainer (and Claude Code) read these.

### Pull requests

The repo's CI is the Makefile's pinned `golangci-lint` (see
`GOLANGCI_VERSION`) + `go vet` + `make gofmt-check` (gofmt over the
Makefile's `GOFMT_DIRS`; must print nothing) + the full test suite.
Local pre-flight: `GOWORK=off make check` runs all of it as CI does;
it should be clean before pushing.

### Adding a chunker, extractor, or MCP tool

- **Chunker**: implement aikit's `chunk.Chunker` interface,
  register in `init()`. Per ADR-032 the interface is the 1.0
  surface; the concrete struct is best-effort.
- **Structural extractor** (new language): full step-by-step
  walkthrough in [add-a-language.md](internal/add-a-language.md) — AST
  probing via `debug_ast_test.go`, writing the extractor,
  registering in `kenLangToTSLang` + `langExtractor` maps,
  fixture tests, dogfood validation against a real repo,
  precision-sample check. The existing extractors covering ken's
  sixteen languages are the canonical templates.
- **MCP tool**: define `*Args` + `*Response` in
  `mcp/types.go` + `mcp/json_responses.go`. Add handler in
  `mcp/*.go`. Register via `sdk.AddTool` in `mcp/server.go`
  AND `mcp/run.go` if it should land in embedded-corpus
  servers too. Add to tool-count tests.

### License

Apache-2.0. See [LICENSE](../LICENSE) and
[THIRD_PARTY_LICENSES.md](../THIRD_PARTY_LICENSES.md) for upstream
attributions.
