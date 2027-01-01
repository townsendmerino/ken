# Changelog

All notable changes to ken are documented here.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
As of **1.0**, ken's public API surface (`mcp.Run`, `mcp.NewServer`,
`mcp.NewCache`, `FormatResults`, the `chunk.Chunker` interface, and the
typed JSON-output structs) is stable: breaking changes to it require a
major (2.x) bump; new features land in minor (1.x) releases and fixes in
patch (1.0.x) releases. Best-effort surfaces (noted per-symbol in
[DEVELOPERS.md](docs/DEVELOPERS.md#public-api-surface)) may still evolve
within 1.x. Each release tag has a corresponding GitHub release page with
pre-built binaries.

## [Unreleased]

### Changed

- **Built with Go 1.27.5** (was 1.27.4). The `go` directive in `go.mod` is the pin.

- **aikit v2.2.0.** Unknown tokens are no longer pooled into an embedding, as Model2Vec itself drops them, so text with
  characters the model's vocabulary lacks (emoji, for one) gets a different vector. Snapshots and the embed cache from
  an earlier build are rebuilt on first use. A prebuilt index keeps its old vectors until you run `build-index` again.

- **aikit v2.4.0** (was v2.2.0). Nothing changes in what ken returns: the packages ken ranks with (`embed`, `bm25`,
  `ann`, `chunk`, `fuse`, `topk`, `encoder`, `tokenizer`) are the same source in both versions. The releases in between
  are `linalg` kernels (batched int8 and `Q8_0` products, attention groups, more GGUF low-bit formats), which upstream
  reports as bit-identical, and sharded-file support in `safetensors`.

- **gotreesitter 0.59.0** (1.20.1 shipped 0.57.0). Upstream now parses every grammar with its C-faithful core, so
  some syntax trees differ, and with them the label line ken puts on a chunk (`# ken: func: … | calls: …`). Against
  0.58.0, labels change in 8 of the 63 benchmark repositories (C++, Swift, Scala and one Go repository); the other 55
  index byte for byte the same. Ranking does not move: hybrid NDCG@10 over the 1,251 benchmark queries is 0.8440 with
  0.57.0, 0.8436 with 0.58.0 and 0.8437 with 0.59.0, and 5 queries change score between 0.57.0 and 0.59.0 (parse
  budget off; scored by a script that mirrors `bench/semble/run_ken.py`'s metric over the same queries, not by
  `run_ken.py` itself). Parsing is faster, Swift most of all: a BM25 index of each of the 63 repositories took 23–30 s
  in total with 0.58.0 and 6.5 s with 0.59.0 on an M1 Pro (alamofire 7.7–10 s → 0.3 s, vapor 6.2–6.7 s → 0.3 s). The
  `ken` and `ken-mcp` binaries are about 1.6 MB larger.

- **go-git 5.19.5, MCP go-sdk 1.9.1, modernc.org/sqlite 1.64.0, pgx 5.14.1 and jsonschema-go 0.4.4** (1.20.1 shipped
  go-git 5.19.3, go-sdk 1.8.0, sqlite 1.62.0, pgx 5.13.0 and jsonschema-go 0.4.3). go-git brings `golang.org/x/crypto`
  0.60.0 and `golang.org/x/net` 0.64.0 with it, pgx brings puddle 2.2.4. `THIRD_PARTY_LICENSES.md` is regenerated.

- **Docs audit.** README, ARCHITECTURE, USERS, DEVELOPERS, DESIGN, BENCH and PERF-expectations now match the code: the Go 1.27 floor, the aikit v2 layout (DESIGN §1 shows the current ken and aikit trees), the typed-tier packages in the import graph, tool arguments and env vars that were missing (`KEN_MODEL_DIR`, `KEN_RERANK_MODEL_DIR`, `KEN_RERANK_CACHE`, `KEN_USAGE_STATS_PATH`, `KEN_DB_STARTUP_TIMEOUT`), sixteen structural languages from fourteen extractors, and dead links. The never-implemented `KEN_STRUCTURAL_GRAPH` flag is no longer described as live.
- **The edit hook (`ken hook check-edit` and `ken hook stop`) is now documented as optional, opt-in.** In the F9 trial it made 44 reports over six sessions: 38 described breakage the agent's next edit fixed anyway, and the 2 that were real and acted on were also caught by the agent's own `go vet` within seconds. USERS.md, the README, ARCHITECTURE.md and `ken hook --help` now say it pays in a repository without fast vet or build feedback (ADR-069). Docs only: nothing in ken ever registered the hook, and a setup that has it keeps working unchanged. `go_references` and the `go_check_edit`, `ts_check_edit` and `py_check_edit` tools are unchanged.
- **`ken search --json` prints an object instead of a bare array of hits:**
  `{"query": …, "mode": …, "count": N, "results": […]}`. The hits under `results` keep their fields (`file_path`,
  `start_line`, `end_line`, `score`, `content`), and a search with no hits prints `"count":0,"results":[]`. A script
  that read the array now reads `.results` (`jq '.results[]'`). `ken bench` output and the default text output are
  unchanged. (#210, #218)

### Fixed

- **Nested git repositories and worktrees are skipped when indexing a git repository.** Submodules and nested clones are no longer indexed as part of the parent repository, and linked worktrees do not produce duplicate results. A plain folder with no `.git` of its own that contains several repositories still indexes each one.
- **`KEN_NO_USAGE_STATS` means the same in `ken` as in `ken-mcp`.** The CLI treated any non-empty value as "off" (so `0` and `false` turned the savings log off); it now reads a boolean (`1`/`true`/`yes`/`on` off, `0`/`false`/`no`/`off` on) and warns on stderr about any other value, as ken-mcp does.
- **Two clones of the same URL no longer share a directory.** ken-mcp cloned every copy of a URL into one path under
  `$TMPDIR/ken-mcp/` and cleared it first, so a second ken-mcp process (or a rebuild after the cache was purged)
  deleted the first one's working tree, and either one's cleanup deleted the other's. Each clone now gets its own
  directory. A process that dies without cleaning up leaves its clone behind.
- **A cancelled request no longer fails the other requests waiting on the same repo build.** The build runs under the
  context of the request that started it; a waiting request whose own context is live now retries the build, and a
  waiting request whose own context ends returns at once instead of waiting for the build.
- **`KEN_MCP_CACHE_SIZE=0` keeps one repo's index.** It was documented and logged as "caching disabled" but kept the
  default 16. It now keeps a single repo (a request for another repo rebuilds); USERS.md, the startup log line and
  `ken doctor` say so.
- **A repository cloned by URL is indexed from its files, not from a `.ken/index.bin` it carries.** That file is the
  operator's pre-built index for a local path; in a clone it came from the repository, and it either made the clone
  fail to index (built for another chunker or mode) or was served in place of the repository's contents.
- **`recently_changed` works on a linked git worktree and on a subdirectory of a repository.** It failed with
  "cannot resolve HEAD" and "not a git repository"; a subdirectory's file paths are reported relative to it.
- **A password given as a DSN query parameter (`password=`, `sslpassword=`) no longer appears in ken-mcp's startup
  log.**
- **Credentials in a clone URL (`https://user:token@host/…`) no longer appear in ken-mcp's log or in tool error text.**
- **Token-savings stats for repos given by URL count the files' sizes.** They were looked up under the URL string
  instead of the clone directory, so every such search recorded no savings.
- **`ken search` previews no longer cut a line inside a multi-byte character.**
- **The ken-mcp `status` tool reports on the model directories the server loads from.** It looked at the CLI's
  `KEN_MODEL_DIR` / `KEN_RERANK_MODEL_DIR` (else `~/.ken/model`), while ken-mcp loads from `KEN_MCP_MODEL_DIR` /
  `KEN_MCP_RERANK_MODEL_DIR`, so it could call a model missing while hybrid was being served, or the reverse. Servers
  built on `mcp.NewServer` can pass the directories through the new `Config.EmbedModelDir` / `Config.RerankModelDir`.
- **`ken hook` exits 0 on a usage error.** An unknown flag or subcommand, or a bad `--timeout`/`--max`, used to exit 2, which Claude Code takes as a decision: every Edit/Write was refused (PreToolUse) or the turn held open (Stop). The usage text still goes to standard error, and a panic in the hook is recovered.
- **Rename patches apply to files with no final newline.** `go_rename_plan`, `ts_rename_plan`, `py_rename_plan` and their `ken go|ts|py rename-plan` commands wrote a patch `git apply` rejected when a renamed line was within three lines of the end of such a file; the patch now carries `\ No newline at end of file`.
- **A language server can no longer crash or hang ken.** A Content-Length too large for an int panicked ken-mcp (now: the session ends with an error, and messages and header lines are bounded); a server that stopped reading its input held a call past its deadline and `Close` for ever; and `Close` waited for a child of the server that kept its standard error open.
- **The TypeScript and Python edit checks leave out a file the server refused in either pass.** A file refused before the edit had its existing errors reported as new ("WOULD NOT COMPILE"), and one refused after it had them counted as fixed; such a file is now listed as not asked about and the answer is incomplete.
- **`go_check_edit`:** the `existing` errors are placed on their lines before the edit (they were on wrong lines when the edit moved lines in that file), and a file moved with `move_to` no longer reports the `go vet` problems it already had as new.
- **The Go typed tools work on a repository path that is a symlink, one with an unreadable directory, and generated code with `//line` directives.** `go_references`, `go_implementations`, `go_rename_plan` and `go_uses` answered "no declaration" through a symlinked root (answers are still spelled relative to the path given), failed outright on any directory they could not read, and asked at the wrong line in goyacc-style output.
- **`ken go rename-plan --patch FILE` leaves FILE alone when the plan is refused** (it was emptied).
- **`ken hook stop` no longer drops an error it kept when more than 200 errors stand at the end of the turn.**
- **Smaller Go typed tier fixes:** a pooled gopls started while the pool was closing is stopped; GOOS android, ios and illumos build configurations count `_linux`/`_darwin`/`_solaris` files and tags as the go command does; the answer cache tells answers of different engines (and `GoplsExact`) apart; and mypy's clean run reports the number of files it checked.
- **A scoped hybrid search no longer returns files outside the scope.** With `path_contains`, `languages` or
  `exclude_path_contains` (or `engine.SearchOptions.Scope`), a symbol query such as `Parser` could return a definition
  from a file outside the scope whose name matched, because the definition boosts scanned the whole corpus. They now
  scan the scope only. Unscoped searches are unchanged, byte for byte.
- **`Refresh`, the watcher and the flush no longer index a file reached through a symlinked directory.** Given
  `ext/secret.go` where `ext` links to a directory outside the repository, `engine.Workspace.Refresh` indexed the
  target's file into search and the structural index. The initial walk never follows such a link; the per-path check
  now rejects any path with a symlinked directory above it.
- **The ken-mcp snapshot no longer stores the database chunks.** With a database DSN, the snapshot written to
  `.ken/snapshot.bin` held the schema chunks, so after a restart every table was served twice and a dropped table
  stayed searchable. Snapshots now hold the repository's files only, and an existing snapshot's database chunks are
  dropped when it loads.
- **A file edited while the first index build runs is re-read on the next start.** The snapshot recorded such a file
  as up to date though the index held its old text. Files are now stamped before the build reads them.
- **`.gitignore` negation of a directory (`!/src`) no longer re-includes ignored files under it.** With `*.log` then
  `!/src`, ken indexed `src/a.log`; git ignores it. A test now checks the walker and the watcher against
  `git ls-files` for every supported pattern form.
- **A file deleted while the walk runs no longer fails the whole index build.** An editor's swap file vanishing
  between the directory read and its stat stopped `ken index` and ken-mcp builds with "no such file or directory".
- **`engine` search calls with a negative `k` return no hits instead of panicking**, and a very large `k` is bounded
  by the index size (`Search`, `SearchMode`, `SearchWith`, `FindRelated`).
- **The scope cache no longer confuses `languages: ["go,py"]` with `["go", "py"]`.** Whichever ran first answered for
  both on the same index.
- **An `engine.OpenFS` workspace reads markdown headings, `Sections` and `TextRefs` from its own corpus**, not from a
  same-named file in the process's working directory. An out-of-range `StaticOptions.Mode` is now an error, not a panic.
- **An interrupted model download no longer leaves a directory that looks complete.** `model.safetensors`, the file
  every check looks for, is now downloaded last, so a failed `ken download-model` or ken-mcp auto-fetch is retried
  instead of leaving hybrid search broken.
- **Model downloads no longer have a 5-minute limit.** The whole-request timeout made the 547 MB rerank model
  impossible to fetch below about 1.8 MB/s. A download now fails only when no data arrives for 60 seconds.
- **A corrupt line over 1 MiB in the usage log no longer breaks `ken savings`, `ken status` and `ken doctor`.** The
  line is skipped and the rows after it still count.
- **A huge `KEN_ENRICH_FILE_BUDGET_MS` no longer wraps to a budget under a millisecond**; it saturates.
- **The `outline` tool no longer says whether a file outside the repository exists.** Given a path such as
  `../secret.txt` that matched no indexed file, it looked the path up on disk to explain the miss and answered
  "exists but is not in the structural index" for an existing file, so a client could test for any file the
  server could see, outside the repository and outside `KEN_MCP_ALLOWED_REPO_ROOTS`. No file contents were read.
  A path that leaves the repository, or is absolute, is no longer looked up.
- **`outline` lists every indexed method.** It listed a method only when the extractor also attached it to its class,
  so every Ruby method, Rust `impl` methods, C++ methods defined outside their class (`void Widget::draw()`; such a
  `.cpp` file's outline was empty), Swift `extension` methods and Java enum methods were missing. A method whose class
  is declared in another file is listed under that class's name with no lines, as Go methods already were.
- **C and C++: only a struct, class or union with a body is a definition.** A use of the type (`struct point q;`,
  `static struct ops x = {…};`, a parameter) and a forward declaration (`class Widget;`) were indexed as definitions,
  so `definition`, `outline`, `symbols` and `SymbolAt` listed every file that used a struct. A typedef'd anonymous
  struct (`typedef struct { … } point_t;`) is now a definition under the typedef's name.
- **Dart functions span their bodies, and their calls name the caller.** A Dart function's span covered its signature
  only, so `Callees` found nothing, `SymbolAt` missed every line of a body and `definition` reported a one-line end;
  every Dart call showed in `callers` as file scope.
- **Go type aliases (`type A = B`) are definitions.**
- **Rust: a grouped `use a::b::{X}` no longer records `b` as an imported name** in `references`.
- **The tests `go_check_edit` names qualify a Go function with its package clause**, not its
  directory's name. A function in `package main`, an external test package, or any package not named after its
  directory was reported as called by no test.

None of the `outline`, structural-index and `go_check_edit` fixes above changes the enrichment label, so search
ranking is unchanged by them.

- **Methods and functions are attributed correctly in more shapes.** These change the enrichment label of a file
  that uses them, so hybrid ranking with enrichment on (the default) changes for those files; rebuild an existing
  index to pick the new labels up (a `ken-mcp` snapshot is rebuilt on its own, see the next entry; a pre-built
  `.ken/index.bin` keeps its labels until `ken build-index` is run again). On the
  63-repository semble benchmark corpus 99 of 40,688 labelled files change label (Kotlin 33, Ruby 30, TypeScript 21,
  JavaScript 10, C++ 5) and hybrid NDCG@10 is unchanged (0.8432 before and after, every repository identical to
  four decimals).
  - Go: a method on a pointer to a generic type (`func (s *Stack[T]) Push`) is a method of `Stack`; it was a
    top-level function.
  - C++: an out-of-line method under a namespace or on a class template (`void ui::Widget::draw()`,
    `void Box<T>::put()`) is a method of `Widget` / `Box`; it was named `Widget::draw` in class `ui`, or was a
    top-level function.
  - Dart: each method is recorded once, with its class; every method was also recorded a second time with no class.
  - A function defined inside another function's body (Python, Kotlin, Scala, Rust, Swift, Dart) is no longer a
    method of the enclosing class, and the label never names such a nested function as the file's function
    (in JavaScript, TypeScript and PHP it could).
  - TypeScript `abstract class`, Kotlin `enum class` and one-line `object Name { … }`, and PHP 8.1 `enum` are
    classes holding their methods; their methods were top-level functions, or (Kotlin `enum class`) dropped with
    their calls. A method of an anonymous class (Java `new Runnable() { … }`, PHP `new class { … }`) is a method
    of no class, not of the class around it.
  - TypeScript/JavaScript generator functions (`function* gen()`) are functions, and `throw new errors.NotFound()`
    (TypeScript) and `raise Errors::NotFound.new` (Ruby) record `NotFound` as raised.
- **A `ken-mcp` / `engine` snapshot written by an earlier version is rebuilt instead of loaded.** Its enrichment
  labels came from the extractors before the fixes above, so an unchanged repository loaded from it ranked
  differently from a fresh build. The snapshot config key's version is now `v3`; a `.ken/snapshot.{bin,manifest}`
  stamped `v2` is rejected and rebuilt once on the next start.
- **Kotlin and Scala imports record the name they bind**: `import a.b.C as D` binds `D`, Scala
  `import a.b.{X, Y => Z}` binds `X` and `Z`, and a wildcard import binds nothing (it recorded the package's last
  segment). Imports are not part of the label.
- **Live-schema chunks (`KEN_DB_DSN`):**
  - A Postgres partial or covering index no longer shows its `WHERE (...)` / `INCLUDE (...)` clause inside the column list.
  - Sampled Postgres `numeric`, `uuid`, `interval` and `time` cells render as their SQL text (`12.50`, not `{1250 -2 false finite true}`).
  - A `mysql://` DSN with a bracketed IPv6 host (`[::1]:3307`) connects to that address.
  - SQLite: a view written `CREATE VIEW v AS` + newline keeps its whole body.
  - SQLite: user tables named `sqlite3_*` (or `sqlite` + any character) are indexed.
  - SQLite: a foreign key naming its parent in different case (`REFERENCES users` for `Users`) resolves to the parent's real primary key.
- **`.sql` file chunks:**
  - MySQL backtick-quoted names (mysqldump output) are read as identifiers instead of producing a table named `` ` ``.
  - `CREATE UNLOGGED TABLE`, `CREATE OR REPLACE TEMP|RECURSIVE VIEW`, `CREATE INDEX CONCURRENTLY`, a nameless `CREATE INDEX ON t (...)` and `ON ONLY` are indexed instead of skipped.
  - The last statement of a file without a final `;` cites its real start line.
- **Migration folding:**
  - Replays files in version order, so unpadded `2_x.sql` runs before `10_x.sql`. Zero-padded and timestamp names fold as before.
  - Replays the forward direction only: golang-migrate `*.down.sql` files and the down sections of Goose (`-- +goose Down`) and dbmate (`-- migrate:down`) files are skipped. Before, an in-file down section undid its own up section in the folded table.
- **`THIRD_PARTY_LICENSES.md` lists modules linked only into the Windows binaries** (`github.com/Microsoft/go-winio`). `tools/gen-licenses` now takes the union over every release GOOS/GOARCH instead of the host's.

### Internal

- **`TestDocLinksResolve` skips `.claude/`.** Agent sessions keep whole checkouts of other commits under
  `.claude/worktrees/`, and the test read their CHANGELOG and docs index as if they were this tree's, so
  `make check` failed on a machine that had one.

- **Benchmark and measurement tools no longer report failures as numbers:**
  - `tools/perf-startup-m2` pins `KEN_MCP_LOG_LEVEL=info`; at the default `warn` every launch was timed to its 30 s deadline. A launch that exits or times out is now an error, not a sample.
  - `tools/rss-bench` treats an exited (zombie) server as gone instead of sampling it at 0 MiB.
  - The contextbench parquet loader fails when its reader process fails, instead of returning the rows read so far as the whole task list.
  - contextbench rejects a task whose `gold_context` it cannot parse, instead of scoring it with no gold on every arm.
  - The contextbench per-group breakdown counts every task in the group across arms, instead of one arbitrary arm's.
  - `bench/chunkdiff` counts a definition as top-level only when no other definition contains it, as the MIXED metric is documented; a nested `class Meta:` or inner function no longer marks its enclosing chunk as mixed.
  - `tools/k8-structural` rejects `-reps` below 1 instead of panicking.
  - `tools/build-demo-binaries` resolves a relative output directory against the caller's directory.

## [1.20.1] — 2026-11-25 — aikit v1.80.0

### Changed

- **Builds against aikit v1.80.0** (from v1.77.0). aikit's `linalg` surface rework moved `PackSignBitsRow` to
  `linalg/bitvec`; ken's one call (`internal/search/dense_store.go`) follows. aikit marks this range as touching its
  retrieval zone, so the checks a retrieval change needs ran: `GOWORK=off make check` (gofmt, lint, vet with the bench
  tag, the full suite with the potion-code-16M model) passes, and aikit's embedding goldens (`TestGolden_EmbeddingCosine`
  and its siblings) pass at v1.80.0 with the same model.

### Fixed

- **ken-mcp gives a dropped Go program's memory back to the OS after the idle sweep.** The sweep that deletes resident
  type-checked programs after `KEN_MCP_GO_IDLE` now calls `debug.FreeOSMemory` once, off the query path, so RSS falls
  back instead of staying at its peak.

### Internal

- `github.com/jackc/pgx/v5` 5.12.0 → 5.13.0.

## [1.20.0] — 2026-11-17 — fixes from agent field reports (F1–F9)

Eight reports from agent sessions on three machines, about 100 ken calls, asked for these (`docs/internal/agent-feedback-fixes-plan-2026-11.md`). Before upgrading: a setup that has only the PreToolUse edit hook goes quiet for Go edits until the Stop hook is added (see Changed). The build now needs aikit v1.77.0. Not measured here: a real agent session on the new hook default.

### Changed

- **The edit hook reports a Go edit's errors at the end of the turn by default. A setup without the Stop hook goes quiet for Go after upgrading.** `ken hook check-edit` now keeps a Go edit's errors and says nothing at the edit; `ken hook stop`, on the `Stop` event, hands over the ones still there when the turn ends. A settings file that has only the PreToolUse hook therefore gets no Go reports at all until the Stop hook is added (see the snippet in `docs/USERS.md`). `--at-edit` restores the report at each edit. `--end-of-turn`, the flag 1.19.x callers may have written, is accepted and does nothing. TypeScript and Python are still reported at the edit.

### Fixed
- **A structural index that is still building, or failed to build, no longer reads as "no extractors registered" (F2).** `outline`, `references` and the other structural tools now say "building" (retry shortly), "failed" (with the build error) or "unsupported" (with file counts by extension). While a rebuild after a watcher resync runs, they answer from the last good index and say so in markdown answers. `outline` of one file outside the structural index names that file and lists the possible causes. Engine: `Workspace.StructuralState`, `StructuralStale`, `FileCountsByLanguage`, `ErrStructuralFailed`.
- **`symbols` takes a plain path prefix (F3).** `backend/webgpu/residency` lists the symbols of `residency.go` and `residency_build.go`; a prefix such as `backend/web` also matches `backend/webgpu/...`. A zero-match `symbols` or `outline` says what was matched and names the nearest directory that exists.
- **A data race in the Go typed tier's type checker (internal/gotypes).** `parse` returned a file's syntax without a lock while another package's check dropped it, caught intermittently by the `-race` job in `TestCheckEdit_aNewFileOrPackageChecksOnlyWhatItReaches`. Both now take `parseMu`.
- `search` filters (`languages`, `path_contains`, `exclude_path_contains`) no longer run after retrieval. They go into both retrieval arms as a per-query chunk scope, so a filtered top-k is exact over the scope with no 200-candidate limit; a file the unfiltered ranking puts below 200 is now found. The response's `filter` block reports `files_in_scope` / `chunks_in_scope` instead of `candidates_before_filter`, an empty scope is answered before searching, and a zero result says no chunk in the N files in scope matches.

### Added

- **`callers` groups its results and takes path filters (F4).** Go callers are grouped by package import path (and name the module under a `go.work` that lists several); other languages by directory. JSON gains `groups` and keeps `sites` / `value_uses`. `path_contains` / `exclude_path_contains` filter the callers through `engine.Scope` (new `Scope.Match`). Still name-resolved: `go_references` is the type-resolved answer.
- **`status` says whether the `go_*` tools are on (F8).** A "Typed tools (go_*)" section and a `TypedTier` JSON field: on with the go version and gopls path, or off with the reason (no `go` on the server's `PATH`).
- A test locks in that `callers` lists a method passed only as a struct-field value (`Emit: s.emitTurn`) under "Passed as a value" (F7; the code change was in 1.19.2).
- `ken search --path SUBSTR` / `--exclude-path SUBSTR`, the same scope from the CLI. `engine.SearchOptions.Scope` and `Workspace.ScopeSize` for library callers.
- **`ken hook stop`, and end-of-turn reporting for `ken hook check-edit`: report a Go edit's errors only if they are still there at the end of the turn.** In the F9 trial, 38 of 44 hook reports described breakage that the agent's next edit mended. The PreToolUse hook keeps the errors an edit would cause and says nothing; the Stop hook re-checks and hands over what still stands (and `MOVED` notes), once. `go_check_edit`'s result gains `existing` (the compile errors there now in the packages it re-checked), which the Stop check reads. Made the default in the same release (see Changed).
- **`text_refs(path)`, and `engine.Workspace.TextRefs`: which files read a file as text.** Lists the string literals and `//go:embed` patterns that contain a file's repo path (or its base name, where the directory part fits), with file, line and enclosing function. Go is read from the syntax tree, so comments and identifiers do not match; other languages use the string literals on indexed lines. It is a lead list for source-scan tests and embeds; use grep for every match.

## [1.19.2] — 2026-11-16 — `callers` lists Go values passed without a call

### Fixed

- **`callers` on a Go method or function that is only passed as a value no longer comes back empty.** A method handed over as a value (`Emit: s.emitTurn`, an argument, an assignment, a method expression `(*T).M`) has no call expression, so `callers` returned nothing, and an agent read the empty list as "unused". The Go extractor now records each selector that is not a call target, `Index.ValueUses` and `engine.Workspace.ValueUses` expose them, and `callers` lists them under "Passed as a value" (JSON `value_uses`). Calls made through the func value are not traced. The match is by name, so a same-named field read also appears, and the output says so. Calls through an interface were already found (`TestCallers_InterfaceDispatch`). Go only.

## [1.19.1] — 2026-11-15 — the edit hook on a large Go repository

### Fixed

- **`ken hook check-edit` and `go_check_edit` on a large Go repository: an edit that creates a file or a package, or adds an import, no longer type-checks the whole workspace (ADR-068).** Such an edit changes what the go command lists, and the check then type-checked every package of the listing under every configuration, one after another. Only the packages the edit reaches are checked now, on a fresh listing, and the configurations run side by side when their programs are held. On goinfer (seven modules, about 665 packages per configuration, three configurations; M1 Pro) a Write that creates a file in a new package went from 14 s on the first call and 7.5 s on every later one to under 2 s; a Write that creates a file in a package 63 others depend on from about 8 s to about 3.3 s; an edit to that package with nothing changed on disk from about 2.7 s to about 1.6 s.
- **A directory with no package in it no longer loads the workspace a second time.** The program cache gave the directory a new package is about to be created in a key of its own, loaded every configuration again for it, and evicted the programs just used to make room.
- **`ken-mcp` no longer drops its type-checked Go programs when a file of a watched repository changes.** The next typed query, or the next edit the hook checked, loaded every configuration from nothing: about 9 s on goinfer after any edit that reached the disk. The watcher now has the programs brought up to date in the background, checking again only what the change reaches, and the next check finds them current: 1.6 to 3.7 s in the same cases. A program that could not be brought up to date because the repository's wrap command refused is kept for the next attempt, not dropped.

Before upgrading: `ken-mcp` holds more memory on a large repository (2.2 GB against 1.7 GB resident after the same checks on goinfer), because three configurations are checked at once and programs stay until `KEN_MCP_GO_IDLE` where a file change used to drop them; and a watched repository with programs loaded runs `go list` and a partial type-check after each change to a Go file, behind the repository's wrap command. Not changed: the first check after the server starts, or after the idle timeout, loads every configuration (10 to 13 s on goinfer). Not measured: Linux, and a real agent session.

## [1.19.0] — 2026-11-14 — every edit checked as the agent makes it

1.18 gave an agent three tools that say whether an edit would break the build. An agent has to remember to call them. `ken hook check-edit` is a Claude Code hook that runs the same check on every `Edit` and `Write` before it is made, and hands any new error to the agent as context; it never blocks an edit. For Go it asks the running `ken-mcp`, which already holds the type-checked programs: 0.07 s an edit on ken's own source (about 450 files), against 0.9 to 1.6 s from nothing (ADR-067).

The checks themselves reach further. `py_check_edit` asks mypy and basedpyright as well as ty and pyright. `ts_rename_plan` and `py_rename_plan` take a rename from the project's own tool and refuse it when the edit check finds it would add an error. An edit can delete or move a file. `go_check_edit` puts an edit that compiles to `go vet`. `tests_for` names the tests that reach a symbol, and the edit checks name them for the symbols an edit touches (ADR-066).

Two things to check before upgrading. `ken-mcp` on the stdio transport now listens on a Unix socket in `~/.ken/run` (directory 0700, socket 0600) so the hook can ask it; `KEN_MCP_HOOK_SOCKET=0` turns that off, and the HTTP transport never opens it. `go_check_edit` now runs `go vet` on an edit that compiles, which takes longer; `--no-vet` (`no_vet`) skips it. Not measured: the hook on a large repository, on Windows, or inside a long agent session; the TypeScript and Python hook checks start the project's tool on every edit.

### Added

- **`ken hook check-edit`: a Claude Code hook that checks every edit before it is made.** Registered on `PreToolUse` for `Edit` and `Write`, it runs the edit the agent is about to make to a Go, TypeScript, JavaScript or Python file through the same check as `go_check_edit`, `ts_check_edit` and `py_check_edit`. An edit that would add errors still goes ahead, and the errors are handed to the agent as context; the hook decides nothing about the tool call and always exits 0. A clean edit, a file of another kind, a project with no tool to ask and a check that runs out of time (20 s by default) are silent; `--why` says which on standard error. For Go it asks a running `ken-mcp` first (ADR-067): the server listens on a socket in `~/.ken/run` that only the user can reach, and answers from the type-checked programs it already holds. On ken's own source (about 450 files) that is 0.07 s an edit, against 0.9 to 1.6 s when the check starts from nothing, which is what happens with no server running, with `--no-server`, or with a server started with `KEN_MCP_HOOK_SOCKET=0`. The first edit after the server starts loads the programs (1.1 s there). A large repository is not measured.
- **`ts_rename_plan` and `py_rename_plan` (`ken ts rename-plan`, `ken py rename-plan`): a rename computed by the project's own tool and checked before it is given (ADR-066).** The symbol is named by a place it appears (file, line, name). The project's compiler or type checker computes the edits; ken applies them as unsaved contents and runs the edit check over the result. A plan that would add an error, or that edits a dependency or a file git ignores, is refused and carries no patch. The lines that still spell the old name are listed. Measured on ty 0.0.104, pyright 1.1.414 and basedpyright 1.40.2: none renames a method together with the protocol member it satisfies, and the check reports the class such a plan would break. Not checked: whether a name the rename does not touch now refers to something else.
- **`py_check_edit` asks mypy and basedpyright (ADR-066).** basedpyright is found in the project's virtual environment and asked as pyright is; its pip package carries its own Node. mypy has no language server, so it is run twice from the project directory, as the project is and with each edited file replaced through `--shadow-file`; its cache is kept under the user's cache directory and nothing is written to the repository. mypy cannot be given a file that is not on disk: a file the edit creates is listed as not checked, and the answer is then incomplete. Where a project has several checkers, the one it configures is asked. mypy cannot compute a rename, so `py_rename_plan` is not offered for a project with mypy alone.
- **An edit can delete or move a file.** `{file, delete: true}` and `{file, move_to}` join the two shapes an edit already had, in all three check tools. For Go the file is gone from the build. A language server cannot be told a file on disk is gone, so for TypeScript and Python a file that goes is checked as an empty file: the same lines break, with different wording.
- **`tests_for`, and an edit check that names the tests to run.** `tests_for` lists the tests that reach a symbol through the call graph, with the command that runs them (`go test -run '^(A|B)$' ./dir`, `pytest file::test`). `go_check_edit` and `py_check_edit` append the same for the symbols an edit touches. The call graph is resolved by name, so the list can include a test of another symbol with the same name.
- **`go_check_edit` puts an edit that compiles to `go vet`.** The go command runs with the edit as an overlay, and findings that are not there now are listed as `VET` lines: `go test` runs a subset of these checks first and does not run a package's tests when one fails. `--no-vet` (`no_vet`) skips it.
- **`ken savings` counts edit checks**: how many were run per tool, how many found an edit that would break something, and how many could not be answered. `~/.ken/savings.jsonl` gains an `outcome` field on those rows; no file name or source text is recorded.
- `ts_check_edit` and `py_check_edit` are offered when the compiler or checker is in a project up to two levels below the repository root (`web/node_modules`, `services/api/.venv`), not only at the root.
- The server's instructions name the typed tools it offers (`go_*`, the edit checks, the rename plans) and say when to call them. They name none that the server does not offer.

### Fixed

- `py_check_edit` reported "cannot resolve import" for an import of a module the same edit creates: ty and pyright resolve imports on disk. Such errors are now set aside and counted, and the answer says it is incomplete.

### Measured, nothing changed

- `potion-retrieval-32M` against the shipped `potion-code-16M` on semble's 63 repos: hybrid NDCG@10 0.8201 against 0.8436, semantic 0.5734 against 0.6402. The shipped model stays ([`docs/internal/results/embedder-comparison-2026-11.md`](docs/internal/results/embedder-comparison-2026-11.md)).

## [1.18.0] — 2026-11-14 — check an edit before making it, in Go, TypeScript and Python

Three tools answer one question before a file is written: would this edit break the build? `go_check_edit` applies the edit in memory and type-checks every package it reaches, in ken's own process, under every build configuration (ADR-063). `ts_check_edit` and `py_check_edit` open the edit as unsaved contents in the checker the project itself installed (TypeScript 7; ty or pyright) and ask every source file for its errors, before and after (ADR-064, ADR-065). Each reply lists the errors the edit would cause, wherever they land, and counts the ones it fixes. Nothing is written.

The Go check takes 0.04 to 0.09 s on a server that holds the repository (ken's own source, 449 files). The TypeScript and Python checks are measured on small trees only: 0.24 s on a 58-file TypeScript project, 0.03 s (ty) and 0.38 s (pyright) on a seven-file Python fixture. A large TypeScript or Python repository is not measured.

Three things to check before upgrading. `ts_check_edit` and `py_check_edit` run a program from the repository (`node_modules`, `.venv`), so `ken-mcp` offers them only when its default repository has that program, and refuses a `repo` argument unless `KEN_MCP_ALLOWED_REPO_ROOTS` is set. ken installs no compiler or checker: a project on TypeScript 5 or 6, or on mypy, is told what it needs. And only the Go check reports a name that now refers to another declaration; the other two report errors only.

### Added

- **`py_check_edit` and `ken py check-edit`: check an edit to Python files before making it (ADR-065).** The edit is opened as unsaved contents in the type checker the project itself installed, ty (in `.venv` or `venv`) or pyright (in `node_modules`; needs `node` on PATH), and every Python file is asked for its errors, before and after. The reply lists the errors the edit would cause, with file, line and the checker's rule, and counts the ones it fixes. Nothing is written. ken installs no checker and does not choose one: a project with neither is told what to install, and a project on mypy cannot be served, because mypy has no language server. Measured on a seven-file fixture only (0.03 s with ty, 0.38 s with pyright); a real project with dependencies is not measured.
- `engine.OpenPyTyped`, `engine.PyTyped`, `engine.PyFileEdit` and `engine.PyEditCheck` are the library surface of the Python tier. The check itself is shared with the TypeScript tier (`internal/lspcheck`); `TSEditCheck` gains a `tool` field naming what answered.
- **`ts_check_edit` and `ken ts check-edit`: check an edit to TypeScript or JavaScript files before making it (ADR-064).** The edit, in the shape `go_check_edit` takes, is opened as unsaved contents in the project's own compiler and every source file is asked for its errors, before and after. The reply lists the errors the edit would cause (file, line, `TS` code), across `tsconfig` projects, and counts the ones it fixes. Nothing is written. It needs TypeScript 7.0 or later installed in the repository's `node_modules` (the native compiler; ken runs no Node and downloads nothing); on TypeScript 5 or 6 the error names the installed version. The MCP tool is offered when the server's default repository has that compiler. It does not report a name that now refers to another declaration, as the Go tool does. Measured on small trees only: 0.24 s for a 58-file project; a large repository is not measured.
- **`internal/lsp`, a language-server client with no language of its own**, moved out of the Go tier. `engine.OpenTSTyped`, `engine.TSTyped`, `engine.TSFileEdit` and `engine.TSEditCheck` are the library surface of the TypeScript tier.

- **`go_check_edit` and `ken go check-edit`: check an edit to Go files before making it (ADR-063).** The edit (`{file, old_string, new_string}`, or `{file, content}` for a whole or new file; several together) is applied in memory, every package it reaches is type-checked again under every build configuration, and nothing is written. The reply lists the compile errors that are not there now, in the edited files and in everything that depends on them (`ERROR`, unused variables and imports included); the identifiers on lines the edit does not touch that would refer to another declaration, such as a name it shadows (`MOVED`); and the exported declarations it removes or changes (`API`). It is the check behind `go_rename_plan`, opened to an edit the caller wrote. On ken's own source (449 Go files, one configuration) it takes 0.04 to 0.09 s on a server that holds the repository and 1.1 to 1.9 s from the command line; an edit that changes a file's imports has the go command list the packages again and takes about 1.1 s held. Its verdict is held to `go vet` on the edited tree in tests, and the two ways it builds the edited program (refreshing the held one, loading afresh) are held to the same answer. `engine.GoTyped.CheckEdit`, `GoFileEdit`, `GoEditCheck`. Not covered: deleting a file, edits to `go.mod`, `go vet`'s own checks, and behaviour.

### Fixed

- **A server that holds a repository's type-checked programs reloaded them for every question about a symbol in another directory.** A held program was keyed by the directory of the declaration asked about, so asking about `engine.X` and then `mcp.Y` loaded the repository twice, and with the default size each load evicted the other. On ken's own source every such question took 1.1 s where a repeat in the same directory took 0.02 s. The 0.1 to 0.2 s that 1.17.0 reports for a loaded repository held only while the questions stayed in one directory. A held program now serves every directory of its workspace: the second directory's first question takes 0.02 s.
- **A repository whose packages import each other in a circle made a load wait for itself.** The loader now reports the cycle (`import cycle not allowed: a -> b -> a`).

## [1.17.0] — 2026-11-13 — the Go typed tier in ken's own process: no gopls, and rename plans checked by applying them

The Go typed tier now answers `go_references` and `go_implementations` in ken's own process with Go's type checker, without gopls, and returns the lines gopls would: on goinfer every declaration of the default build configuration (27,217) and a sample of all three were compared with gopls and none differed (ADR-061). A merged three-configuration answer that took 37 s (`ResidentForward.Forward`, 497 lines) or 263 s (`decoder.Options`, 2,525 lines) takes about 5 s and peaks at 0.8 GB instead of 2.9 GB. A long-lived host then keeps the type-checked programs loaded: three configurations hold about 0.65 GB, answer any question on an unchanged tree in 0.1 to 0.2 s, and after an edit re-check only the packages it can affect.

`go_rename_plan` is in process too (ADR-062), and it now checks what it proposes: the merged patch is applied in memory and what it touches is type-checked again, and a rename that would break the build, make an identifier refer to another declaration, or change what a type has, comes back with `CONFLICT` lines and no patch. On a host that holds its programs a plan takes 0.6 s for a type used in 980 files (`decoder.Options`), 0.3 s for a function, and 1.6 s for a field or a method, where asking gopls took 7 to 8 s; from the command line, 4 to 5 s. Compared with gopls on 11,136 renames of goinfer across its three configurations, 10,811 patches are identical, 280 renames are refused by both, 38 are a `main` or `init` that gopls renames and ken will not, and in 6 gopls's patch does not compile: ken's does in 4, and the other 2 are the same patch from both, which ken's check refuses. None is unexplained.

Five things to check before upgrading. No tool of the typed tier needs `gopls` any more: all four need only `go` on PATH. A rename plan can differ from an editor's rename where gopls's patch does not compile (ADR-062 lists the seven places), and it refuses renames gopls makes: a concrete method an interface requires, a field whose rename breaks a conversion between two struct types, `main`, `init`. `ken-mcp` and `engine.Workspace` keep the programs of a repository loaded after its first typed query, a few hundred MB for a large repository, until five idle minutes pass (`KEN_MCP_GO_RESIDENT=0`, or `GoTypedOptions.MaxResident: -1`, keeps nothing; `ken go` never keeps anything). `ken-mcp` also remembers up to 32 MB of answers (`KEN_MCP_GO_CACHE_MB=0` turns that off). And `go_references` can return lines gopls does not: uses of a generic type's field through an instantiation in another package, which gopls's references miss and its rename edits. `--engine lsp` / `KEN_MCP_GO_ENGINE=lsp` asks gopls itself, as a cross-check or a fallback.

### Changed

- **References and implementations are answered in process with `go/types` (ADR-061).** The go command lists the workspace's packages and test variants; the standard library's type checker checks them from source; the search follows gopls's own steps (its cross-reference and method-set indexes, which methods correspond through interfaces, which objects other packages can name, which package variants are searched). The answers are gopls's by rule (`GoplsExact` returns exactly its lines, and is what the comparison checks), plus the one kind of use gopls drops that is plainly a use of the same declaration. `TestDifferentialAgainstGopls` compares the two on every declaration of a repository; a small module of the awkward cases runs the same comparison whenever gopls is installed.
- **A rename plan is computed in process and checked by making it (ADR-062).** The edits follow gopls's rename (identifiers, the name in a declaration's doc comment, doc links, a type with the embedded fields named after it, an interface's method with the methods of the types used as that interface), read off the tables a loaded program already holds; the patch is then checked by refreshing that program with the patched files in memory and comparing. `RenamePlan.Verified` says the check passed under every configuration; `Refused` that the rename is not safe, in which case `Conflicts` says why and `Patch` is empty. A configuration with type errors of its own is renamed anyway, with a `PARTIAL` note (gopls refuses method renames there). A plan that edits a file outside the repository (a go.work sibling) now says so and is refused, where those edits used to be dropped. Leftover mentions include assembly files. `TestRenameDifferentialAgainstGopls` compares every rename with gopls's and checks every patch.
- **The `lsp` and `cli` engines ask gopls over its language-server protocol, not its command line (ADR-060)**, for references, implementations and rename plans alike. The command line opens every file that holds a reference before it prints, so gopls type-checked the packages of all 979 files that mention `decoder.Options`; over the protocol the same request opens one. `ken go … --engine cli` runs the old way. A plan from either is gopls's own and is not checked.
- **The go_* tools are offered when `go` is on PATH**, all four. `go_rename_plan` is withheld only on a server configured with a gopls engine and no gopls.
- **The loader keeps one error it used to drop.** Go's type checker calls a type argument that does not satisfy its constraint a *soft* error, like an unused variable, and soft errors were skipped. That one is a compile error a rename can cause, and is now counted in every load.
- **A data race in the refresh of a held program is fixed** (found with the race detector while testing the rename): a file's remembered facts were rewritten while another goroutine read them to decide how a package is checked.
- **Dependency bumps** (dependabot): `gotreesitter` 0.56.0 → 0.57.0, `modernc.org/sqlite` 1.61.1 → 1.62.0 (`modernc.org/libc` follows to 1.80.1), `golang.org/x/sync` 0.24.0 → 0.25.0.

### Added

- **`engine.GoTypedOptions` and `GoTypedHost`: bounded, releasable state for the typed tier.** `CacheBytes` remembers merged answers (a repeat on an unchanged tree: 0.04 s, under 1 MB). Type-checked programs are kept loaded, one per build configuration (about 0.2 GB each on goinfer), for `IdleTimeout`: a query on an unchanged tree takes 0.1 to 0.2 s, and after an edit the program is refreshed, not reloaded, whenever the edit leaves imports, build constraints and the file set alone. That is the zero value's behaviour, sized to the repository's configurations; `MaxResident` sets the number, and a negative one keeps nothing. `Parallel` type-checks several configurations at once. Everything kept checks the Go and module files on disk before each use, across the whole workspace (go.work siblings and local `replace` targets included), so a stale answer is never returned whether or not the file watcher has run; a `Workspace`'s watcher also tells the host to release sooner. The in-process type-check takes the repository's `wrap` lock while it runs; nothing resident holds it. `engine.Status.GoTyped` and the MCP `status` tool report what is held and its memory.
- **`go_references` says which hits are direct.** For a method, a references answer (gopls's and this one) includes calls that name a *different* method related through an interface: for `ResidentForward.Forward` on goinfer, 177 of the 497 lines call through the interface and 320 call an implementing type's `Forward`. Each such line is now marked with the method it names (`(via cuda.cudaResident.Forward)`; `through` in JSON), the header gives both counts, grouped rows carry the direct count, and `direct_only` / `ken go refs --direct` leaves them out. `engine.GoHit.Through`, `GoResult.Labelled`, `Direct` and `DirectOnly()`.
- **`KEN_MCP_GO_ENGINE`, `KEN_MCP_GO_PARALLEL`, `KEN_MCP_GO_CACHE_MB`, `KEN_MCP_GO_RESIDENT`, `KEN_MCP_GO_IDLE` for `ken-mcp`**, and `ken go … --engine types|lsp|cli` and `--parallel N` (see the README).
- **`tools/gotypedbench`**, the harness behind [`docs/internal/results/gotyped-inprocess-2026-11-13.md`](docs/internal/results/gotyped-inprocess-2026-11-13.md) and [`gotyped-resident-2026-11-13.md`](docs/internal/results/gotyped-resident-2026-11-13.md).

## [1.16.0] — 2026-11-13 — type-resolved Go queries that see every build configuration, and repeatable hybrid search over database chunks

ken can now answer three refactoring questions about Go code with the compiler's precision: which lines refer to this symbol, which types implement this interface, and what a rename would edit. It asks gopls once per build configuration the repository lists (GOOS, GOARCH, tags) and merges the answers, so code behind a build tag is no longer invisible. On a repository that gates its GPU backends behind tags, the host's default configuration saw 68 of the 496 references to one interface method, 1 of its 3 real implementers, and left 15 of 59 files stale in a rename; the merged answer has all of them, each line labelled with the configurations that saw it.

Two additions came out of the first real use, an architecture survey. `group_by` turns a references answer into counts per package, directory or file: one symbol's 2,523 references were 732,078 characters of JSON and are now one row per package. `go_uses` answers the reverse question, which identifiers of one package another package names, in about a second per configuration; on that survey it replaced a regular expression whose count was about a fifth too high because it also matched comments.

Separately, hybrid search over a corpus with live-database chunks (`KEN_DB_DSN`, `mcp/db`) now returns the same scores whenever the schema was read, and `ken-mcp` reads all of its settings at startup.

Three things to check before upgrading. The Go tools appear only when `gopls` is on PATH, and without a `.ken-go.json` at the repository root they ask the host's default configuration only and say so on every reply; they are new and best-effort, not part of the 1.0-stable tool set. If you use database chunks, their ranking changes slightly, and a query for the engine or host name no longer matches them through their first line. Corpora without database chunks return the same search results as 1.15.0.

### Added

- **A Go typed tier: `ken go refs|impls|rename-plan` and the MCP tools `go_references`, `go_implementations`, `go_rename_plan` (ADR-059).** They answer from gopls, where `references` and `callers` match by name, and they ask once per build configuration the repository lists in `.ken-go.json`, merging the answers and labelling each line with the configurations that saw it. A type checker sees one configuration at a time: on a repository that gates backends behind tags, the default configuration returned 68 of 496 references. The rename plan is one merged patch for `git apply` plus the lines that still spell the old name in comments and markdown; ken writes nothing to the repository. The MCP tools appear only when `gopls` is on PATH and take local checkouts only.
- **`group_by` on `go_references` and `go_implementations` (`--group-by` on `ken go refs|impls`): counts instead of lines.** With `package`, `dir` or `file`, the reply keeps its header (totals, declaration, per-configuration counts, any `INCOMPLETE` line) and replaces the reference lines with one row per group, largest first, split into non-test and test (`_test.go`) lines. A question about coupling wants the counts: one symbol's 2,523 references were 732,078 characters of JSON, and are now a row per package. JSON carries the same rows in `groups`.
- **`go_uses` and `ken go uses <repo> <importer> <imported>`: the identifiers of one package that another names.** The reverse of `go_references`, for sizing a package boundary: package-level names and, as `Type.Member`, methods and fields, each with its non-test and test line counts, merged over the configurations in `.ken-go.json` with the same labels and `INCOMPLETE` meaning. Type-resolved, so an aliased or dot import counts and a same-named local does not. It asks `go list` for each configuration's files and type-checks them in process with the standard library's `go/types`: no gopls run, no new module dependency, and about a second per configuration on a 3,000-file repository.

### Changed

- **`ken-mcp` reads every setting at startup, so warnings about invalid values may appear in a different order.** The `KEN_DB_*` family, `KEN_MCP_RERANK_TELEMETRY`, `KEN_NO_USAGE_STATS`, `KEN_USAGE_STATS_PATH` and `KEN_MCP_SHUTDOWN_GRACE` were read where they were used: after the `starting (…)` line, after the default repo was indexed, or, for the shutdown grace, only when a shutdown signal arrived. They are now read with the rest, before `starting (…)`. Their warnings have the same text; an invalid `KEN_MCP_SHUTDOWN_GRACE` is now reported at startup, not at shutdown. Nothing else changes: with valid settings the log and all tool output are identical. With `KEN_DB_DSN` unset the other `KEN_DB_*` variables are still not read or validated.
- **A database chunk's freshness header is shown but no longer indexed (ADR-058). This changes ranking for corpora with live-database chunks (`KEN_DB_DSN`, `mcp/db`).** Every such chunk starts with `-- indexed at <UTC time, to the minute> from <engine>@<host>`. That line was tokenized and embedded with the rest, so a DB chunk's embedding changed every minute and hybrid scores across the whole corpus moved with it: the same query over the same schema gave 33 different score sets in 180 minutes on a small corpus. The line is still in every result; it is left out of BM25, the dense arm and the reranker. Results are now repeatable. DB chunks score a little higher for their own content, other chunks' scores shift slightly, and a query for the header's own words (the engine or host name, `indexed`) no longer matches DB chunks through that line. Corpora without DB chunks are unaffected.

## [1.15.0] — 2026-11-10 — one composition root: the CLI, `ken-mcp` and `mcp` work through `engine.Workspace`

`engine` is now the one place that assembles the search pipeline. `ken`, `ken-mcp` and the `mcp` package build, load and query through `engine.Workspace`, and tests keep it that way. The `ken` and `ken-mcp` binaries return the same tool output as 1.14.0: old and new builds were compared across 30 environment settings in both modes, and the semble benchmark figures are identical.

Three things to check before upgrading. A third-party binary built on `mcp` now chunks `.md` files by heading on a live build. Two `ken-mcp` log lines for repos served from a pre-built index have new wording. A snapshot written by `ken index --write-snapshot` with `KEN_ENRICH` or `KEN_ANN` set is rebuilt once.

### Security

- **Built with Go 1.27.4**, which fixes GO-2026-6859 in the standard library's `net/http` (ken reaches it through the model download, shallow clones and ken-mcp's HTTP transport). The `go` directive is the single toolchain pin. Output is unchanged: builds with 1.27.3 and 1.27.4 are identical across 30 environment settings.

### Changed

- **`mcp` now imports `engine`, and its tools work through `engine.Workspace` (ADR-057, superseding ADR-048's rejection).** `mcp`'s public API is unchanged: its signatures name the same types through engine's aliases, and `RepoBundle` gains a `Workspace` field. One behavior change follows from the import. **Third-party `mcp` binaries that did not link the markdown chunker now chunk `.md` files by heading on a live build**, because importing `engine` registers that chunker; their results for markdown files change, and other chunks' BM25 scores shift with the corpus statistics. `ken-mcp`, `ken-mcp-docs` and pre-built indexes are unaffected: `ken-mcp` returns identical output across 30 environment settings, and a pre-built index was chunked when it was built.
- **`mcp.Run` serves its corpus through an `engine.Workspace`** (`engine.OpenFS`, slice 2b). The embedded shape is unchanged: one fixed `fs.FS`, never watching, an optional pre-built index, DB chunks that replace one another. With this `mcp` no longer imports `internal/search` or `internal/structural`. Output is unchanged: an `mcp.Run` test server returns identical results before and after, over a live build, a pre-built index and with DB chunks, across 30 environment settings.
- **`ken-mcp` builds, loads and queries every repo through `engine.Workspace`** (slice 3a). It no longer imports `internal/search` or `internal/structural`: a pre-built `.ken/index.bin` is served through `engine.Options.Prebuilt`, and the reranker, its cache and the parse budget through engine's wrappers. With this, `engine` is the only product package that imports `internal/search`, apart from the named measurement packages. Tool output is unchanged. Two log lines change, below.
- **`ken-mcp`'s log for a repo served from a pre-built `.ken/index.bin`: the two structural-index lines now read as they do for every other repo.** `engine` builds that index now and reports it in its own words, on stderr at every log level. Built: `engine: structural index built for <repo>: N files, N symbols, N callees in <time>` (was `ken-mcp … structural index built (lazy, first use) for <repo>: N files, N symbols, N unique callees`, shown only at `KEN_MCP_LOG_LEVEL=info`). Failed: `engine: structural index build for <repo> failed (<cause>); structural calls report no index and retry after a cooldown` (was a `ken-mcp` warning ending `(track 2 tools will report no structure available; will retry on next call)`). Anything that matches on the old text needs updating; log text is not a wire format.
- **`ken-mcp`'s `main()` is a few calls; its assembly moved to a private package** (`cmd/ken-mcp/internal/server`: `LoadConfig` reads the environment, `Run` builds and serves). Code moved, none rewritten. Tool output is unchanged, and so is the log, apart from the two pre-built lines above.
- **engine's escape hatches have no new callers inside ken, and a test keeps it so.** `Workspace.WatchedIndex`, `Workspace.Structural`, `Workspace.StructuralIfBuilt` and the three aliases they return are used only where `mcp`'s public API names them and in one bench harness (`TestEscapeHatchesHaveNoNewCallers`). The `tools/k8-structural` measurement tool times the structural `Update` on an index it builds itself from `internal/structural`, as a second named exception beside `ken bench` / `ken perf`; what it prints is unchanged.
- **The `ken` CLI builds and queries through `engine.Workspace`** (composition-root plan, slice 1). `ken search`, `ken index`, `ken build-index`, `ken status` and `ken doctor` no longer assemble the pipeline from `internal/search` themselves. `ken bench` and `ken perf`, which measure the pipeline's internals, moved unchanged into a private package, `cmd/ken/internal/measure`, one of the two named measurement packages that still import `internal/search` (the other is `tools/k8-structural`). Output is unchanged: old and new builds are identical across 30 environment settings in both modes, including error messages, except the fix below.
- **`engine` gains best-effort API for the CLI:** `SearchOptions.Telemetry` and `NoArmRanks`, `Hit.Label`, `ParseMode`, `BuildError`, `NeuralReranker` (with its cache load/save), `BuildIndexBytes`, `Workspace.WriteSnapshot`, `InspectSnapshot`, `InspectRerankCache`, `SetEnrichFileBudgetLog`. All are outside the stability promise.

### Fixed

- **`ken index --write-snapshot` records the settings the snapshot was built with.** It hard-coded "enrichment on" and omitted the dense store in the snapshot's key. Since 1.14.0 made `KEN_ENRICH` and `KEN_ANN` apply to this command, a snapshot written under `KEN_ENRICH=off` was labelled as enriched, and a `ken-mcp` running with enrichment on would have loaded it as its own. The key is now the one `ken-mcp` computes for the same settings. **Who is affected:** a snapshot written by an earlier `ken index --write-snapshot` with `KEN_ENRICH` or `KEN_ANN` set no longer matches and is rebuilt once, on the next `ken-mcp` start or the next `--write-snapshot`. With both variables unset nothing changes: the key and the snapshot bytes are identical.

### Internal

- **Tests that start a ken binary run it in a scratch environment.** `internal/testenv` gives the child a temporary `HOME` and `KEN_NO_USAGE_STATS=1`. Before, the `ken-mcp` subprocess tests ran with the developer's real `HOME`: the reranker test replaced `~/.ken/rerank-cache-int8.bin` on every run and each search appended to `~/.ken/savings.jsonl`. `TestSubprocessTestsUseTestenv` fails for a test file that calls `os/exec` directly for anything but `go` and `git`.
- **`tools/compare-binaries`**, the before/after comparison used for every change above: it runs two builds of `ken`, `ken-mcp` and an `mcp.Run` test server over a fixture corpus under 30 environment settings and reports any difference in output, snapshot and index hashes, and `ken-mcp`'s log.
- **Two more layering guards in `internal/buildchecks`:** `TestOnlyNamedPackagesImportSearch` and `TestEscapeHatchesHaveNoNewCallers`.

### Documentation

- **Two retroactive ADRs record default changes that moved the benchmark figures.** ADR-055: the default-on minified-file skip (`9c3a512`, 2026-07-19) cost 0.001 BM25-only recall@10 on semble (0.841 to 0.840). ADR-056: routing markdown files to the markdown chunker by default (`6756a74`, 2026-09-17) raised it by 0.002 (0.840 to 0.842) and lowered recall@1 by 0.006. Both were found by bisecting on 2026-11-10; neither default changes. docs/BENCH.md records as an open item that the hybrid column's moves since June are not traced.

## [1.14.0] — 2026-11-10 — `KEN_ENRICH` / `KEN_ANN` work on every path, and `engine` takes its configuration from `Options` only

`KEN_ENRICH` and `KEN_ANN` now take effect in `ken-mcp`, `ken index`, `ken build-index` and `mcp.Run`, as the documentation said they did, and the `status` tool reports what the loaded index holds. `engine` no longer reads the environment: a program that imports it sets `engine.Options`. With neither variable set, the `ken` and `ken-mcp` binaries return the same output as 1.13.0.

Two things to check before upgrading. If a server runs with `KEN_ENRICH=off` or `KEN_ANN` set, its results change, because the variable now takes effect. If a program imports `engine` and relied on `KEN_MAX_FILE_BYTES`, `KEN_MAX_AVG_LINE_BYTES`, `KEN_MAX_FILES`, `KEN_SKIP_GENERATED`, `KEN_STRUCTURAL_MAX_FILE_BYTES` or `KEN_ENRICH_FILE_BUDGET_MS` being picked up from its environment, it must now set the matching `Options` field or call `engine.SetEnrichFileBudget`.

### Added

- **Files whose parse was cut short at the parse budget are now reported ("budget reached").** With `KEN_ENRICH_FILE_BUDGET_MS` set (2000 ms by default in `ken`, 500 ms in `ken-mcp`), tree-sitter can return a parse as accepted after its recovery passes ran out of time. The file was enriched from that shorter parse with nothing logged, and because the budget is wall-clock its label could differ from run to run. ken now times each parse and, when an accepted parse ran up to the budget, counts and logs the file beside the existing budget skips: a stderr line from `ken`, a warning from `ken-mcp`, and a new "Parse budget" block (`skipped` / `reached`) in the `status` tool (`ParseBudget` in its JSON). The tree is used exactly as before, so no result changes; old and new builds return identical output. Upstream request for a real signal: [gotreesitter#1600](https://github.com/odvcencio/gotreesitter/issues/1600).

### Fixed

- **`KEN_ENRICH` and `KEN_ANN` now do what the documentation says on every path (behavior fix, ADR-054).** Both were applied only by the one-shot builds (`ken search`, `ken bench`, `ken index --no-watch`, `ken perf`). `ken-mcp`, `ken index` in watch mode, `ken build-index` and `mcp.Run` ignored them, although README and docs/USERS.md said otherwise.
  - `KEN_ENRICH=off` now builds an unenriched index in `ken-mcp`, `ken index`, `ken build-index` and `mcp.Run`.
  - `KEN_ANN=flat-i8` / `flat-binary-i8` now selects the dense store in `ken-mcp`, `ken index` and `mcp.Run`, and for a pre-built index when it is loaded. This is what makes the watched index's ~80% dense-memory saving reachable in `ken-mcp`.
  - **If you had set either variable on a server, its results change**, because it now takes effect. With both unset nothing changes: old and new builds return identical output.
  - Cost of the quantized stores on the semble benchmark: full-pipeline recall@10 is 0.974 for all three stores (measured 2026-09-06), and hybrid NDCG@10 is 0.8436 for `flat`, 0.8431 for `flat-i8` and 0.8428 for `flat-binary-i8` (measured 2026-11-10 at `b6d8ae5`; both differences are within their 95% interval of zero). At Linux-kernel scale `flat-i8` agrees with exact search (1.00 / 0.98 in the top 10) and `flat-binary-i8` is at 0.96, so use `flat-i8` there.
  - A pre-built or embedded-corpus index keeps its full-precision vectors, so there `KEN_ANN` changes query speed, not memory. `KEN_ENRICH` cannot change a pre-built index.
  - `Index.WithExtraChunks` (the `mcp.Run` DB-refresh path) keeps the index's dense store. It used to rebuild with the exact store.
- **The `status` tool reports what the loaded index actually has.** The live-index section gains `enrichment` (how many chunks carry a structural label, counted from the index) and `dense store` (the store being served); the JSON form gains `Index.EnrichedChunks` and `Index.DenseRetriever`. Before, `status` showed only the `KEN_ENRICH` setting, and reported enrichment as off over an enriched index.


### Changed

- **`engine` no longer reads the environment (ADR-053).** `engine.Options` is its whole configuration. Through v1.13 an `engine.Open` caller implicitly picked up `KEN_MAX_FILE_BYTES`, `KEN_MAX_AVG_LINE_BYTES`, `KEN_MAX_FILES`, `KEN_SKIP_GENERATED`, `KEN_STRUCTURAL_MAX_FILE_BYTES` and `KEN_ENRICH_FILE_BUDGET_MS` through `internal/*`. A program that imports `engine` and relied on one of them now sets it explicitly:
  - New `Options` fields `MaxFileBytes`, `MaxAvgLineBytes`, `MaxFiles` and `SkipGenerated`. In the numeric fields 0 means the default; a negative `MaxAvgLineBytes` switches the minified-file heuristic off and a negative `MaxFiles` means unlimited.
  - `Options.StructuralMaxFileBytes` 0 now means 1 MiB; it no longer falls back to `KEN_STRUCTURAL_MAX_FILE_BYTES`.
  - New `engine.SetEnrichFileBudget(d)` sets the per-file parse budget. It is process-wide (parser pools are shared), so call it once before the first `Open`.
  - The `ken` and `ken-mcp` binaries, and servers built on `mcp.Run` / `mcp.NewServer`, honor every variable exactly as before: they read them at their own edge and pass the values down. Old and new builds of both binaries were compared across 65 environment settings with identical output.
  - Library packages (`engine`, and `internal/*` apart from `internal/envcfg`) no longer call `os.Getenv`; a new test, `TestEnvReadsStayAtTheEdge`, enforces it.
- **`engine`'s escape hatches are now documented as best-effort.** The `engine.Index`, `engine.WatchedIndex` and `engine.StructuralIndex` aliases, and the `Workspace.WatchedIndex`, `Workspace.Structural` and `Workspace.StructuralIfBuilt` accessors that return them, are outside the 1.0 stability promise. They alias `internal/search` and `internal/structural` types, so they carry about 53 of those packages' methods, which can change in any release. Their comments said "1.0-stable" before. Nothing was removed or renamed.
- **`mcp.Logger`, `mcp.LogLevel` and `mcp.ValidateEnum` are now aliases and wrappers over `internal/mcplog`.** The names, signatures and behavior are unchanged. `internal/envcfg` no longer imports the public `mcp` package, which was the import graph's one internal-to-public edge.

### Documentation and benchmark harness

- **Recall figures in the docs are re-measured (documentation correction).** docs/BENCH.md's recall@10 table carried figures measured in June with `KEN_ENRICH=off`. Re-measured at `b6d8ae5` with the shipped defaults: hybrid 0.974 overall / 0.970 NL / 0.995 symbol (was quoted as 0.971 / 0.967 / 0.995), BM25-only 0.840 / 0.831 / 0.892 (was 0.841 / 0.832 / 0.892). Enrichment shifts BM25-only recall@10 by 0.002, not the "<0.001" the doc stated. README and docs/USERS.md quote the new NL figure. No code changed.
- **The semble benchmark harness is repeatable.** Two identical hybrid `bench/semble/run_ken.py` runs could differ, because the CLI's default 2000 ms per-file parse budget is wall-clock: a file whose parse takes about that long is labelled fully, labelled from a parse cut short, or skipped, depending on machine load. `run_ken.py` now runs with `KEN_ENRICH_FILE_BUDGET_MS=0` unless you set the variable. The repeatable hybrid headline at `b6d8ae5` is 0.8436 NDCG@10. docs/BENCH.md explains the cause and records the remaining open item: the shipped budget is still wall-clock.

### Internal

- **Two layering guards in `internal/buildchecks`.** `TestImportRules` holds a table of every package's allowed ken imports and fails when the real import graph (from `go list`, across darwin/linux/windows and the `bench`, `embed_corpus` and `kendemo` tags) differs from it, so adding or removing an edge needs a reviewed table change. `TestEnvReadsStayAtTheEdge` fails on `os.Getenv`, `os.LookupEnv` or `os.ExpandEnv` outside the programs, `internal/envcfg`, `mcp` and `bench/`. ARCHITECTURE.md's package map is redrawn from the same graph, with `engine` as the in-process library face.

## [1.13.0] — 2026-11-08 — exact `SearchFiles` at any index size, and opt-in `BudgetPacking` search

`engine.(*Workspace).SearchFiles` now returns exactly the whole ranking filtered to the requested files, at any index size; before, it lost hits past a 5,000-candidate cap. New `engine.(*Workspace).SearchWith` adds an opt-in `BudgetPacking` option for callers that fill a token budget. Default rankings (`Search`, `SearchMode`, `ken search`, ken-mcp) are unchanged.

### Added

- **`engine.(*Workspace).SearchWith(ctx, query, k, mode, SearchOptions)` and `SearchOptions.BudgetPacking` (ADR-051, setting per ADR-052).** For callers that fill a token budget from the ranked list (an agent's context fill) rather than show a ranked list. It softens the rerank pipeline's file-saturation decay from 0.5 to 0.8: a file's second chunk scores 0.8× and its third 0.64×.
  - On ContextBench Lite's held-out half at 8,192 tokens: lines +0.026 [+0.014, +0.040], files −0.012 [−0.020, −0.005] (`docs/BENCH.md`, "Gentler-decay gate results").
  - Semble NDCG@10 is 0.840, against the default's 0.844.
  - Hybrid modes only. A zero `SearchOptions` is exactly `SearchMode`, and the default is unchanged everywhere.

### Fixed

- **`engine.(*Workspace).SearchFiles` is exact at any index size (K9 follow-up, ADR-047 update).** It used to take at most 5,000 candidates from the whole ranking and keep the requested files' hits. Past 5,000 chunks, it silently lost hits that ranked below the cap.
  - On goinfer (about 80k chunks), tack measured 63 of 94 bm25 answers differing from the whole ranking filtered to the file (tack `docs/measurements/searchfiles-exactness-goinfer-2026-11-08.md`).
  - It now calls the new `search.(*Index).SearchFilesMode`. It returns exactly the whole ranking (`SearchMode` with k ≥ `Len()`) filtered to those files: the same chunks, scores and order. Every mode still scores every chunk, since the global statistics and arm ranks need them. What each mode skips:
    - bm25 scores every document (`bm25.Index.Scores`), then sorts only the requested files' hits. It skips TopK's selection over the whole index. The arm ranks take one more pass over the scores.
    - Semantic filters the same dense-retriever call, which scores and sorts every chunk. It costs about what the whole semantic ranking does.
    - Hybrid runs both arms at full depth, plus the RRF fusion and the file-coherence boost over every candidate (on dense slices). It then runs the query boosts, penalties and saturation on the requested chunks only, skipping those scans and the final sort for the rest of the index.
    - Hybrid-rerank with a reranker attached falls back to the whole ranking filtered. That is exact, at whole-ranking cost.
  - A request for only wholly deleted files returns early in every mode. In bm25, a request whose files have no matching chunk returns once the index is scored, skipping the sort and the rank pass.
  - `Hit.BM25Rank`/`DenseRank` from `SearchFiles` are now exact whole-index arm ranks.
  - `Search`/`SearchMode` rankings are unchanged: the shared code was factored, not altered.
  - **Latency on goinfer, indicative only.** tack's night run on the Mac is the measurement that counts.
    - Setup: goinfer `9f95557ad`, 79,919 chunks. The treesitter chunker ran with its parse timeout off, so the chunking is deterministic. The index was loaded from a snapshot built in an untimed step. Model: potion-code-16M.
    - Box: mbp2, 8 threads, timing lock held **shared** (other jobs could run alongside). The timed run started once the 1-minute load average fell below 1.0: it was 0.88 at the start and 2.81 at the end, which includes the run's own work. 12.2 GiB was free.
    - Each mode ran the 94 tack queries (3 `CLAUDE.md` files × their headings + 10 task messages) × k ∈ {5, 20} × 10 rounds, 940 calls:

    | mode | SearchFiles p50 / p95 / max | old capped SearchFiles p50 / p95 | `Search` k=10 p50 / p95 |
    |---|---|---|---|
    | bm25 | 5.7 / 8.3 / 11.7 ms | 157 / 204 ms | 4.1 / 8.6 ms |
    | hybrid | 35.3 / 50.4 / 165.9 ms | 566 / 793 ms | 15.4 / 31.0 ms |

    - Exactness on the same tree and code, in an untimed pass: 0 of 94 answers differ in either mode. The old capped path differed on 63 of 94 (bm25) and 94 of 94 (hybrid).
  - Tests:
    - `engine/searchfiles_exact_test.go` builds 5,301 files. In every mode, every guide hit ranks past 5,000 in the whole ranking: bm25 5,301; semantic 5,301–5,302; hybrid 5,224–5,302. The test asserts that, then checks that `SearchFiles` returns those hits field for field (span, `Score`, `Text`, `Hash`, `Gen`, `BM25Rank`/`DenseRank`, `HeadingPath`, `Rank`, effective mode). On the capped code it fails in bm25, semantic and hybrid, with 0 hits returned.
    - `internal/search/search_files_test.go` checks equivalence across modes, file sets, k, tombstones and a fake reranker, including the arm ranks, plus the one-pass BM25 rank count against brute force. The hybrid-rerank check asserts that some checked answers hold a reranked-head chunk whose score differs from stage 1, and some hold two head chunks in a different order from stage 1, so what the reranker does is itself covered. `TestChunksOfFiles_DropsWhollyTombstonedFiles` pins the target set.

## [1.12.1] — 2026-10-29 — snapshot streaming without re-embedding, K17 gate fixes, and K16–K18 measurement corrections

A follow-up release addressing review findings on v1.12.0 (`K16`–`K18`): snapshot persistence now streams directly from the active dense store without re-embedding, quantized dense-store safety and verification gates are hardened, and measurement records are relabeled to match what the code and data show.

### Fixed

- **Stream `SnapshotBytes()` from `denseStore` without re-embedding (`K17`, ADR-049)**:
  - `(*WatchedIndex).SnapshotBytes()` now calls `serializeIndexFromStore`, streaming rows one at a time via `denseStore.WriteRowF32` (exact `f32` rows for `Flat`; dequantized `int8 × scale` rows for `FlatI8` and `FlatBinaryI8`) with **0 `model.Encode` calls** and no `[][]float32` matrix allocation (`TestK17_SnapshotBytes_NoReEncode`). In 1.12.0, `SnapshotBytes()` called `ix.Vecs()`, which on quantized stores re-encoded the entire corpus on every snapshot write.
  - `engine.Open`'s `snapshotConfigKey` (`engine/snapshot.go`) appends `|ann=<DenseRetriever>` when a non-default retriever is configured so switching back to exact `Flat` invalidates a quantized snapshot.
  - When the R5-1 alignment guard has dropped `ix.flat` on a non-empty `ModeHybrid`/`ModeSemantic` index, `SnapshotBytes()` now returns an error rather than falling through `ix.Vecs()` to re-encode the corpus.
- **Dense-store safety and layout verification (`K17`)**:
  - Restored the R5-1 union alignment check (`mergedDense.Len() != len(merged)`) and empty-FS `extraVecs` dense-store construction in `(*WatchedIndex).buildUnionedIndexLocked()`.
  - Completed `flatI8Raw` in `internal/search/dense_store.go` to mirror all fields of `ann.FlatI8`, backed by compile-time `unsafe.Sizeof` assertions and `TestDenseStore_LayoutCanary` (`reflect.TypeFor` field count, names, byte offsets, and sizes across `ann.Flat`, `ann.FlatI8`, `ann.FlatBinaryI8`, and `binaryPrefilter`).
- **K17 verification gates and quantized snapshot reload tests (`internal/search/k17_gates_test.go`, `internal/search/dense_store_test.go`)**:
  - Rewrote Gate 1 to compare `ix.Vecs()` against `walkAndChunk` build-time vectors, Gate 2 to compare `WatchedIndex` (including post-append/compact `flat-i8`) against a pre-K17 `FromFSWithOptions` reference, Gate 3 to exercise `ModeHybrid` + `SnapshotBytes()`, Gate 4 to measure live `HeapAlloc` delta alongside the formula, and all `_PerturbedFails` tests to perturb the system under test.
  - Added `FlatI8` per-row scale round-trip assertions and `TestDenseStore_FlatBinaryI8_SnapshotReloadGuarantees` verifying `FlatBinaryI8` snapshot reload guarantees (`exact` `int8` codes and scales round-trip, bounded `pf.center` shift from dequantized vectors on first reload, bit-identical idempotence on subsequent reloads, and top-k search parity when `N > k * DefaultOverquery`).
- **ContextBench harness fixes (`K18`, `bench/contextbench/`)**:
  - `ParseEvaluatorOutput` maps only `no_context_extracted` to `(0, 1, 0)` and returns an error on other evaluator failures; `RunBatch` evaluates per `(arm, budget)` slice and joins metrics by `InstanceID` (`AttachEvaluatedMetrics`).
  - `ArmLEANN.Retrieve` parses JSONL/JSON hits via `parseLEANNOutput` and errors on empty or malformed CLI output.
  - `FilterTasks` supports `@<path>` task-ID slice files; `cmd/cb` reports `GoldFound (found/N)` alongside conditional `TokensToGold`.

### Documentation

- **Relabeled `K16`–`K18` measurements and documentation (`docs/PERF-expectations.md`, `docs/internal/DECISIONS.md`, `CLAUDE.md`, `bench/contextbench/BENCH.md`)**:
  - Clarified that `aikit` shipped the BM25 postings arena in `v1.71.0` (`36575ba`) and that `K16` measures its 17.0%–23.5% BM25 memory reduction against a simulated `v1.70.1` per-term slice layout (`simulateBM25V170`).
  - Clarified that `K17` saves 1,048 B/chunk on `WatchedIndex` when a quantized retriever (`flat-i8` or `flat-binary-i8`) is selected while default `Flat` retains its single `[][]float32` store (`1,048 B/chunk`), and labeled the `goinfer` (~207.4 MB / 197.8 MiB) and 584k Linux-kernel (~612.1 MB) savings as formula projections.
  - Closed non-retained workspaces per trial in `measureHeapDeltaStable`, and labeled formula columns, cumulative single-process `MaxRSS`, and OS page-cache sharing (`MmapModel: true`, ADR-045) in `docs/PERF-expectations.md`.
  - Documented `flatBinaryI8Store`'s retained `pf.center` across incremental flushes and recomputed `pf.center` from dequantized `int8 × scale` vectors on snapshot reload, plus `SnapshotBytes()`'s error behavior when R5-1 has dropped the dense store in ADR-049.

## [1.12.0] — 2026-10-28 — ~80% less dense memory with quantized retrievers (K17), BM25 arena (aikit v1.74.0), and ContextBench harness (K18)

**ken v1.12.0** is mostly about memory in long-running processes (`ken-mcp`, `ken index --watch`, `engine.Open`), plus two measurement harnesses. There are no CLI, MCP tool, or public API changes, and the on-disk snapshot format is unchanged.

- **~80% Less Dense Memory with Quantized Retrievers on Watched Indexes (ADR-049)**: Watched indexes no longer keep a 1,048 B/chunk `f32` copy of every vector beside the dense store. Incremental edits quantize directly into the active dense store, and full-precision vectors are recomputed on demand from chunk text via Model2Vec (bit-identical to the index-time vectors). With `KEN_ANN=flat-i8`, dense memory drops from 1,308 B to **260 B/chunk** (~207 MB less on `goinfer`, ~612 MB less at Linux-kernel scale). The default `Flat` retriever changes only slightly (1,048 → 1,024 B/chunk, −2.3%).
- **BM25 Postings Arena (aikit v1.74.0)**: Contiguous postings memory cuts BM25 heap usage by **17.0% to 23.5%** across all measured corpora, with no configuration needed.
- **ContextBench CB1 Retrieval Harness (`bench/contextbench/`)**: Pure-Go benchmark suite to measure coding agent retrieval against real-world SWE-bench tasks under token budgets (2,048, 8,192, 16,384 tokens) with paired bootstrap confidence intervals and zero vendored external code.
- **Index Memory Composition (`K16`)**: Analytic and measured memory harness tracking exact allocations across all 8 index components within 5% precision.

### Added

- **ContextBench retrieval benchmark harness (`K18`)**: Pure-Go CB1 retrieval-only harness under
  `bench/contextbench/` (`//go:build bench`), runnable via CLI (`bench/contextbench/cmd/cb`).
  - Supports arms `G` (tokenized grep), `B` (ken BM25), `K` (ken hybrid default), `KT` (ken hybrid with tree-sitter chunker), and external `L1`/`L2` adapters.
  - Token budget packing with `cl100k_base` across 2,048, 8,192 (primary), and 16,384 tokens with the top-chunk-always-kept rule.
  - Trajectory emitter producing generic ContextBench `traj_data` JSONL and invoking ContextBench's external `evaluate.py`.
  - Direct tokens-to-first-gold-line computation and paired bootstrap 95% confidence intervals (10,000 resamples, deterministic seed 42) for macro and stratified comparisons.
  - Pre-registered Tier-0 unit tests (`budget_test.go`, `gold_test.go`, `determinism_test.go`) proven red first.
  - Strict license isolation: zero ContextBench or LEANN code/data vendored into ken.
- **Index memory composition harness (`K16`)**: `-tags=bench` harness in `internal/search/index_memory.go`
  and `internal/search/index_memory_bench_test.go`.
  - Tier-0 exact formula calculators for all index components (chunk text, BM25, retained f32 vectors, FlatI8, FlatBinaryI8, structural, Model2Vec mmap/heap).
  - Calibration test verifying formulas against single-component heap deltas within 5% on 10k-chunk synthetic fixture.
  - Empirical component measurements across 4 real corpora (tack, ken, aikit, goinfer) plus a combined
    single-process run, recorded in `docs/PERF-expectations.md`.
  - Confirmed that multi-workspace processes using the existing `MmapModel: true` option (ADR-045) share a
    single page-cached mapping of the embedding model rather than one heap copy per workspace.
- **Pluggable `denseStore` (`K17`)**: `internal/search/dense_store.go` providing `flatStore`, `flatI8Store`,
  and `flatBinaryI8Store` with zero-copy row appends and compactions.

### Changed

- **Drop retained f32 vectors from `WatchedIndex` (`K17`, ADR-049)**: `WatchedIndex` no longer retains
  `vecs [][]float32` (1,048 B/chunk). Dense representations (`flatStore`, `flatI8Store`, `flatBinaryI8Store`)
  quantize appends directly and compact rows in place. When full-precision `f32` vectors are needed, they are
  recomputed deterministically on demand from `Chunk.Text` via Model2Vec's bit-identical `f64` accumulation.
  - Under `KEN_ANN=flat-i8`, dense memory drops from 1,308 B/chunk down to **260 B/chunk** (saving 1,048 B/chunk or ~80% of dense memory, ~207 MB on goinfer, ~612 MB at 584k kernel scale).
  - Under the default `Flat` retriever the change is small: 1,048 → 1,024 B/chunk (−2.3%).
  - All 4 pre-registered red-first gates passed (bit-identity byte-for-byte, ranking parity, republish latency 50ms, memory bound ≤300 B/chunk).
- **Bump `aikit` to `v1.74.0`**:
  - BM25 postings arena reduces BM25 index memory by **17.0% to 23.5%** across repos.

## [1.11.0] — 2026-10-22 — `engine`: structural spans, SymbolAt, Refresh, qualified names, TestsFor

K10–K15 for `tack`: exact hit text, line spans on every structural
result, the symbol at a line, a structural index that follows edits,
Go package-qualified names, and a symbol's tests and callees — plus the
structural index's own file-size cap, and ken-mcp's structural tools
following edits and showing lines. See
[ADR-048](docs/internal/DECISIONS.md#adr-048-engine-structural-spans-symbolat-refresh-qualified-names-testsfor-k10k15).
No BM25, embedding, fusion or rerank change, the stored chunks keep their
label, and the snapshot format is unchanged, so the semble NDCG benchmark
needs no re-run.

### Added

- **Lines on every structural result** (K11). All additive fields on the
  `internal/structural` types that `engine` aliases; zero means "not
  recorded":
  - `DefinitionSite.EndLine` — the declaration's last line, inclusive
    (`Line` stays the first).
  - `OutlineEntry.StartLine` / `EndLine` — the same span `Definition`
    reports. A Go class entry that only groups methods whose receiver type
    is declared in another file has both at 0.
  - `CallSite.Calls []Call` with the new `Call{Line, Caller}` (aliased as
    `engine.Call`): every call to the symbol in the file, in line order;
    `Caller` is the enclosing named function or method's qualified name
    (`"Server.handle"`), with calls inside closures counted for it, and
    `""` at file scope.
  - `Reference.Lines` — the call lines for a call reference; `nil` for
    imports and raises, whose lines the extractors don't record.
  - `DefinitionSite.DocLine` / `OutlineEntry.DocLine`, Go only: the first
    line of the comment block directly above the declaration, else the
    declaration's first line.
  - What a span covers per language (doc comments outside everywhere;
    decorators/attributes/annotations inside or outside depending on the
    grammar; a decorated Python function starts at `def`) is documented in
    `internal/structural`'s package doc, and a test-only hook now checks
    every span every extractor test produces, in all 15 languages, lies
    within its file and contains its name.
- **`(*Workspace) Refresh(ctx, changed, deleted) error` — a structural
  index that follows edits** (K13). Refresh re-reads the given
  repo-relative files and brings both indexes up to date before it
  returns: the search side through the same flush the watcher runs
  (`WatchedIndex.ReconcileFiles`), the structural side by re-extracting
  each file with the guarded parse the build uses and rebuilding the
  lookup maps (`structural.Index.Update`), published atomically — a reader
  sees the old structural index or the new one, never a mix. It works with
  `Watch` off. The watcher's own flush now updates the structural index
  the same way (a new `WatchedIndex.SetOnBatch` hook), so a long-lived
  `Watch: true` workspace stays right too; before, the structural index
  never changed after its first build. Refresh never starts a structural
  build; a change that lands during one is applied to its result before it
  publishes. A path that is absolute or escapes the root is rejected with
  the new `ErrPathOutsideRoot` before anything is read; a file the walk
  would skip (gitignored, binary, oversized, symlink) is dropped. With
  `Snapshot` on, Refresh defers the snapshot write to `Close` (or the next
  watcher flush) rather than rewriting the whole snapshot per edit.
  **ken-mcp's structural tools follow edits too**: for a live (watched)
  build, `mcp.RepoBundle` takes its structural index from the engine
  `Workspace` that built the search index, through the new
  `RepoBundle.Structural` field (`mcp.StructuralSource`) and
  `(*Workspace).Structural(ctx)`. Before, `definition`, `outline`,
  `callers` and the rest kept the spans of their first build until the
  repo was evicted or the server restarted. The ADR-024 pre-built (frozen)
  index keeps the build-once `StructuralBuilder`. ken-mcp's structural
  build log lines now come from engine (`engine: structural index built
  for …`) on stderr.
- **`(*Workspace) SymbolAt(ctx, path, line) ([]SymbolSpan, error)` — the
  symbol at a line** (K12). The indexed functions, methods and classes
  whose spans contain the line, innermost first, as
  `SymbolSpan{Name, QName, Kind, StartLine, EndLine}`: a Python method
  gives `[method, class]`; a Go method, not nested in its type's span,
  gives the method alone; file scope or a line past the end gives an empty
  slice; a line in a closure gives the named function around it. A path
  the structural index doesn't hold returns the new `ErrFileNotIndexed`,
  distinct from file scope. Cost is proportional to that file's
  definitions; answers are as current as the structural index (K13). The
  underlying `structural.Index.SymbolsAt` is available too.
- **Qualified names in `Definition`, `Callers` and `References`** (K14).
  `A.B` now gives the union of methods `B` on type `A` (as before) and,
  for Go, a top-level function or type `B` in a file whose package is `A`
  (`pull.Select`); `A.B.C` gives, for Go, method `C` on type `B` in a file
  of package `A` (`decoder.Model.KVF16DeclineReason`). Packages are
  matched by name, so two `config` packages both match `config.Load`; an
  external test package is its own name (`pull_test`); import aliases
  don't resolve. For `Callers("pkg.F")`, calls written `pkg.F(…)` plus bare
  `F(…)` calls inside package `pkg` count, and `x.F(…)` on other receivers
  doesn't; method forms (`Type.m`, `pkg.Type.m`) still match every call by
  the method's name, since the receiver is a variable whose type the index
  doesn't know. A dotted name that resolves to no definition gives no
  callers. Other languages' module qualifiers (Python's `module.func`)
  aren't resolved in this release. To support it, `FileStruct.Package`
  records a Go file's package clause, and the Go extractor now records a
  selector call's receiver text in `CallRef.Receiver` (it was always `""`
  for Go). The Arm B label reads neither, and is byte-identical.
- **`(*Workspace) TestsFor(ctx, symbol, maxDepth) ([]TestSite, error)` and
  `(*Workspace) Callees(ctx, symbol) ([]Callee, error)`** (K15).
  `TestsFor` returns the test functions that call the symbol directly
  (`Depth` 1) or, with `maxDepth >= 2`, through one non-test function
  (`Depth` 2, `Via` naming it), as `TestSite{File, QName, StartLine,
  EndLine, Dir, Depth, Via}`, sorted by depth, file, line. `Dir` is the
  test file's directory — for Go the package directory, so a caller can run
  `go test -run '^(TestA|TestB)$' ./<Dir>` instead of `./...`. A call
  inside a closure (`t.Run`) counts for the enclosing test. Conventions:
  Go `*_test.go` with `Test`/`Benchmark`/`Fuzz`/`Example` functions;
  Python `test_*.py`/`*_test.py` with `test_*` functions and `test_*`
  methods of `Test*` classes; other languages give an empty result. Depth
  2 matches the intermediate by its leaf name and is capped (64
  intermediates, none called from more than 200 files, 500 results).
  `Callees` returns the calls made inside a symbol's span, in line order,
  as `Callee{File, Name, Receiver, Line}`; a call in a closure counts.
- **The structural index's own file-size cap, 1 MiB by default and
  configurable**: `engine.Options.StructuralMaxFileBytes` and the
  `KEN_STRUCTURAL_MAX_FILE_BYTES` environment variable (byte count or
  `KiB`/`MiB`; it applies to ken-mcp too), plus
  `structural.BuildWithOptions`/`BuildOptions`. Until now the structural
  build shared the Arm B enrichment's 64 KiB parse cap, so `Definition`,
  `Outline` and the rest saw nothing in a larger file: in goinfer, 24 files
  (66–223 KB) — `decoder.Options` and `decoder.Model.ResidentDecline`
  among their declarations. Those files now parse in 3–250 ms each. The
  enrichment cap stays at 64 KiB, so the label and ranking don't change;
  `Index.Update` (K13) keeps the cap an index was built with.
- **ken-mcp's structural tools carry the lines** (additive JSON, plus
  markdown): `definition` rows gain `end_line` and (Go) `doc_line`, and the
  markdown shows `file:start-end`; `outline` entries gain `start_line`/
  `end_line`/`doc_line`, shown as `— 12-30`; `references` rows gain
  `lines` (the call lines); `callers` keeps `files` and adds `sites`, each
  file's calls as `{line, caller}`, and its markdown lists them (`— 42 (in
  Server.handle), 97 (in resolveRepo)`, capped at 12 per file). The tool
  descriptions and argument schemas now describe the spans and the Go
  `pkg.Func` / `pkg.Type.Method` qualifiers instead of "no qualification"
  and "file-level only".
- **`Status.StructuralGeneration`** — counts published structural indexes
  (1 after the first build, +1 per update that changed a file's
  structure), beside the search index's `Generation`.

### Fixed

- **`engine.Hit.Text` no longer starts with the Arm B enrichment label**
  (K10). Since 1.9.0, a hit from a file with a structural extractor carried
  the indexer's synthetic `# ken: func: … | calls: …` line ahead of its
  code: a line the file doesn't contain, one more line than
  `StartLine..EndLine`. `Search`, `SearchMode`, `SearchFiles` and
  `FindRelated` now strip it with `structural.StripLabel`, the helper
  ken-mcp already uses at its own boundary, so `Text` is exactly the
  file's lines `StartLine..EndLine`. `Hit.Hash` is the sha256 of that
  text, so it no longer changes when an edit elsewhere in the file changes
  the file-level label. `tack` is the only external `engine` caller today.
  The stored chunks keep their label for BM25 and the embedding, so
  ranking is unchanged and the semble NDCG benchmark needs no re-run.
- **`Workspace.Callers`'s doc said a file "may appear more than once
  (once per call site)"**; the index has always returned one `CallSite`
  per file. The comment now says so, and the sites are in `Calls` (K11).
- **A Go type no longer has a definition in every file that holds its
  methods** (K14). A method whose receiver type is declared in another
  file creates a class "shell" in its own file to group it in `Outline`;
  the shells went into the definition map too, so `Definition("Model")`
  returned the declaring file and, with line 0, every file holding only
  methods of `Model`. Shells now stay out of `Definition`, `Symbols` and
  `SymbolsInPath` (no Go name is lost: a type's methods live in its
  package) and keep grouping methods in `Outline`, with span 0. A type
  declared after its methods in the same file is no longer mistaken for a
  shell: it gets its span. ken-mcp's `definition` and `symbols` tools
  change the same way.

## [1.10.0] — 2026-10-16 — `engine`: section-level retrieval for markdown

K9 for `tack`: a long instruction file (`CLAUDE.md`, `AGENTS.md`) shouldn't
load whole into a small context window. `engine.Hit` now carries heading
structure so a caller can ship just the relevant sections.

### Added

- **`Hit.HeadingPath []string`** — for a markdown hit, the chain of
  headings enclosing it, outermost first (e.g. `["Testing", "A skip is
  not a pass"]`); empty for non-markdown hits.
- **`(*Workspace) Sections(ctx, path) ([]Section, error)`** — a markdown
  file's heading-bounded sections in file order.
  `Section{HeadingPath, Level, StartLine, EndLine, ApproxTokens}`. Every
  markdown `Hit`'s line range falls inside exactly one returned `Section`
  with the same `HeadingPath` (guarded by `engine/sections_test.go`,
  cross-checked against every real chunk the markdown chunker produces for
  ken's own `CLAUDE.md` and a fixture with nested/setext headings, a
  headerless preamble, and a code fence whose `#` line isn't a heading).
- **`(*Workspace) SearchFiles(ctx, query, k, mode, files) ([]Hit, Mode,
  error)`** — `SearchMode` restricted to the given repo-relative files, so
  a caller can ask "which sections of CLAUDE.md match this message"
  without hits from the rest of the repo. Implemented as a post-filter on
  an over-fetched `SearchMode` call — no ranking change.
- `engine` now registers the markdown chunker itself (blank-imports
  `aikit/chunk/markdown`), so any consumer gets heading-aware `.md`
  chunking without remembering the side-effect import `cmd/ken`/
  `cmd/ken-mcp` already carry.
- `docs/DEVELOPERS.md`'s public-API-surface section now documents the full
  `engine` package (it was missed in 1.9.0's entry).

See [ADR-047](docs/internal/DECISIONS.md#adr-047-engine-section-level-retrieval-for-markdown--hitheadingpath-workspacesections-workspacesearchfiles)
for why the heading scanner is a deliberate, documented port of
`aikit/chunk/markdown`'s unexported classifier rather than a shared
function — promoting it to a public `aikit` API is a tracked follow-up,
deferred because `aikit`'s release ritual needs a real-box perfgate run
and tonight's queue was full.

## [1.9.0] — 2026-10-16 — public `ken/engine` library package

A new public package for embedding ken as an in-process context engine
(ADR-046), alongside the existing CLI and MCP server surfaces. The 1.0
public API surface (`mcp.*`) is unchanged and additive-only; this adds a
second, independent public surface rather than modifying it.

### Added

- **`github.com/townsendmerino/ken/engine`.** `Open(ctx, root, Options)
  (*Workspace, error)` builds or loads an ADR-039 snapshot of a watched +
  structural index without touching any `internal/` package. `Workspace`
  methods: `Search`/`SearchMode`/`FindRelated` (returning a new `Hit` type
  — adds `Hash` (sha256 of the chunk text), `Rank`, `Gen` (a new
  `WatchedIndex.Generation()` counter — the generation-counter half of
  ADR-042), and best-effort per-arm `BM25Rank`/`DenseRank` on top of the
  existing hybrid ranking, computed without changing it), `Definition` /
  `References` / `Callers` / `Outline` / `Symbols`, `Status`, `Close`.
  `ApproxTokens` re-exports `mcp/token_budget.go`'s dependency-free token
  estimator for callers assembling their own context budget.
  `cmd/ken-mcp` is the package's first client: its index-construction and
  ADR-039 snapshot wiring now call `engine.Open` instead of carrying a
  second copy of that logic. No ranking or recall change — the full
  `internal/search` test suite and the cross-run build-determinism check
  pass unmodified; the full semble NDCG re-run needs a semble checkout
  this environment didn't have set up, so it wasn't re-run for this
  release (the change touches no scoring/ranking code — see ADR-046).

## [1.8.0] — 2026-09-17 — markdown chunking activated + aikit correctness fixes

A retrieval-quality release: `.md` files finally get proper heading-based
chunking instead of a silent line-fallback, and three real correctness
fixes land via an aikit bump. The 1.0 public API surface is unchanged.

### Changed

- **`.md` files now chunk through the dedicated markdown chunker by
  default.** The markdown chunker (`aikit/chunk/markdown`) has been linked
  into `cmd/ken` and `cmd/ken-mcp` for a while, but nothing ever actually
  selected it for a file — every `.md` file silently fell through to
  whatever chunker was requested (`regex` by default), which has no
  markdown-specific rules and falls back to the line chunker. `chunkOneFile`
  now routes `.md` files to the registered markdown chunker instead, giving
  heading-based chunk boundaries on the default `--chunker=regex` path.
  `--chunker=line` remains an explicit opt-out. `ken perf index`/`search`
  now link the markdown chunker too, so perf measurements reflect the same
  chunking behavior as `ken index`/`search`. Recall/NDCG on semble's 63-repo
  corpus: hybrid recall@10 unchanged (0.973/0.969/0.995 all/nl/symbol);
  BM25-only recall ticks up +0.002 (0.840 → 0.842), consistent with
  markdown files chunking properly instead of falling back.
- **Reduced allocations on the hybrid rerank hot path.** `rerankTopK`
  replaces a scores map + separate ranked-keys slice with one slice,
  dropping a map allocation and per-comparison hash lookups from the sort;
  `hybridSearch`'s query-boost step now mutates its scores map in place
  instead of paying for a defensive copy it doesn't need; per-file stem
  matching in `boostEmbeddedSymbols`/`scanNonCandidates` is now memoized
  instead of recomputed per chunk. Behavior-preserving — verified via
  byte-identical recall@10 on the semble corpus.

### Fixed

- **Three real correctness fixes inherited from bumping `aikit`
  v1.31.0 → v1.45.1** (14 releases, 152 commits — Dependabot's PR only
  reached v1.42.0): BM25's WAND unsound bound at B>1, an ANN/HNSW scoring
  bug, and duplicate-key handling in the inlined RRF fuse. No API changes;
  verified via a full `go test ./...` pass with a real model (semantic/
  hybrid/recall paths exercised) plus aikit's own `TestGolden_EmbeddingCosine`
  parity check.

### Internal

- Dependency bumps: `github.com/modelcontextprotocol/go-sdk` 1.7.0 → 1.8.0,
  `github.com/jackc/pgx/v5` 5.10.0 → 5.11.0.
- New `BenchmarkRerank_Scale` (100/1k/10k chunks) and
  `TestChunkOneFile_MarkdownAutoRoute` — the markdown-routing path had zero
  prior coverage.

## [1.7.0] — 2026-09-10 — ken-mcp mmaps the embedding model

A steady-state-memory release: `ken-mcp` was observed resident at ~1.6 GB.
The 1.0 public API surface is unchanged.

### Added

- **`ken-mcp` mmaps the embedding model instead of heap-reading it, default
  on (`KEN_MCP_MMAP_MODEL`, ADR-045).** Every model-loading call site (the
  live build, the pre-built-index load, and the M1 snapshot load) went
  through `embed.LoadFromFS`, a full heap read of the 64 MB
  `model.safetensors`, with no sharing across the per-process repo LRU
  (`KEN_MCP_CACHE_SIZE`) — each cached repo paid its own copy. aikit's
  `embed.LoadMmap` already existed for this; nothing called it. `ken-mcp`
  now dispatches through a single `search.LoadModelDir(dir, mmap)` entry
  point and defaults to mmap: measured **−18% peak RSS** (306,240 → 250,448
  KB) building a hybrid index over ken's own repo, and the win grows with
  `KEN_MCP_CACHE_SIZE` since a read-only mmap's physical pages are
  kernel-shared across every cached repo's copy of the same model file — a
  benefit a heap read can't get regardless of cache size. `KEN_MCP_MMAP_MODEL=0`
  reverts to the unchanged heap-read behavior (e.g. for a model directory on
  a filesystem where mmap misbehaves). The CLI (`ken index`/`search`/
  `build-index`) and `mcp.Run`'s embedded-corpus path are unaffected — short-
  lived processes where aikit's measured 17%-slower mmap cold start isn't
  worth paying, and an embedded `//go:embed` model has no real directory to
  mmap regardless.

## [1.6.0] — 2026-09-07 — opt-in quantized dense retrievers + another "apparent hang" fix

A feature release: `FlatI8`/`FlatBinaryI8` land as an opt-in, measured swap
for ken's exact-cosine dense retriever, alongside a second instance of the
"apparent hang" failure class v1.5.1 fixed for C# — this time on plain
`.c`/`.h` files. The 1.0 public API surface is unchanged.

### Added

- **Opt-in quantized dense retrievers: `KEN_ANN=flat-i8` / `flat-binary-i8`
  (ADR-043).** ken's semantic arm has always been exact f32 `ann.Flat`. Two
  retained measurement harnesses (a real 63-repo/1251-query benchmark, and a
  13k→800k synthetic scale ramp) plus a real 584k-chunk Linux-kernel spot-check
  found: `FlatBinaryI8` (binary-prefilter + int8 rerank) costs **zero measured
  end-to-end recall** at repo/mid scale and is fastest there — 2× faster than
  `Flat` even at today's typical repo size; `FlatI8` is the safer pick at real
  kernel scale, where `FlatBinaryI8`'s agreement with exact cosine measurably
  drops (0.96 vs `FlatI8`'s 1.00) on real, large, clustered code embeddings —
  a gap neither the repo-scale benchmark nor synthetic vectors could show.
  `HNSW` was evaluated and declined at every scale: competitive query latency
  from ~50k vecs on, but multi-minute build time and *more* memory than
  `Flat`, not less. Default unchanged (exact `Flat`); full writeup in
  [`dense-retriever-adoption-2026-09.md`](docs/internal/dense-retriever-adoption-2026-09.md).

- **`ken doctor` now flags large repos.** A new size-keyed finding reads the
  repo's existing `.ken/snapshot.bin` header — via `search.PeekSnapshotChunks`,
  a header-only KEN1 read that never loads the body — and on a snapshot of
  ≥100k chunks suggests `KEN_MCP_STAGED=1` (SeverityInfo) for an instant BM25
  first query that upgrades to hybrid in the background. Size is the only axis
  surfaced as live advice (churn and query-intent aren't reliably detectable);
  the corresponding repo-shape tuning guide is under Documentation below.

### Fixed

- **`ken index` / `search` / `bench` / `perf` no longer risk an unbounded,
  hang-looking stall from structural enrichment on ordinary real code
  ([gotreesitter#1100], ADR-044).** A survey of a real 37,775-file `.c`/`.h`
  corpus found 504 files (1.33%) — clock drivers, GPU register tables,
  device-ID tables, and other large designated-initializer-array-heavy driver
  code — triggering a `gotreesitter` `c`-grammar slowdown structurally
  similar to the C# issue v1.5.1 fixed, just on a different grammar and
  spread across many files instead of one. These four commands now default
  `KEN_ENRICH_FILE_BUDGET_MS` to 2000ms when unset, skipping (not hanging on)
  a pathological file's structural enrichment and logging it to stderr.
  `ken build-index` is deliberately unaffected — its contract is
  byte-identical, machine-load-independent output (ADR-040), which a
  wall-clock budget would undermine; it keeps the prior unbounded behavior.
- **`ken-mcp` forced shutdown exits non-zero.** Grace-period expiry and a
  second SIGINT/SIGTERM both previously called `os.Exit(0)`, indistinguishable
  from a clean drain to a supervisor even though an in-flight request was
  dropped. Grace expiry now exits `1`; a second signal exits with the shell's
  death-by-signal convention (128+signal — `130` for SIGINT, `143` for
  SIGTERM).

### Security

- Bumped `golang.org/x/crypto` 0.53.0 → 0.56.0 (pulls `x/net` 0.57, `x/text`
  0.41), closing GO-2026-6354 / GO-2026-6355 — reachable via go-git's SSH
  clone path. `govulncheck` is clean again. Bumped `aikit` 1.24.0 → 1.31.0
  alongside it (amd64-only quantized-matmul work + behavior-preserving
  refactors, not on ken's arm64 f32 path — validated no change to rerank
  scores or hybrid rankings).

### Documentation

- `docs/USERS.md` gains a "Tuning for your repo shape" table mapping repo
  size/churn/structure to the flag combination to reach for (`KEN_MCP_STAGED`,
  `KEN_MCP_EMBED_CACHE`, the treesitter chunker), consolidating guidance that
  was previously scattered across the README env table and
  `PERF-expectations.md`.

### Internal

- `internal/repo`: deduplicated the ancestor-directory exclusion logic that
  had drifted into two verbatim copies across `ShouldDescend`/`ShouldIndex`
  (behavior-preserving) and added a direct test for the DB `Config`→`Options`
  mapping.
- Fixed a Windows-only flake in the parse-budget-exhaustion test (was timing-
  dependent; now deterministic).

[gotreesitter#1100]: https://github.com/odvcencio/gotreesitter/issues/1100

## [1.5.1] — 2026-08-24 — fix an apparent hang when indexing C#

A patch release with one user-facing fix. The 1.0 public API surface is
unchanged.

### Fixed

- **`ken index` / `ken build-index` no longer appear to hang on C# sources
  ([gotreesitter#972]).** On gotreesitter `v0.51.0` the `c_sharp` grammar takes
  **250 seconds** to parse an 11 KB / 211-line file of *valid* C# and still
  returns `root=ERROR`. The trigger is a collection initializer built from
  `{ typeof(T), Expr }` entries — a common .NET registration-table idiom — where
  parse time roughly doubles for every 8 entries added. One real repo
  (MessagePack-CSharp) has six files over 30 s and 58 over 1 s, so indexing it
  produced no output for many minutes and looked like a freeze.

  ken now leaves `.cs` out of its structural-extraction language map, matching
  the standing treatment of the bash grammar. Reproduced against raw
  gotreesitter with no ken code in the path, and **filed upstream**; the
  extractor and its tests stay in the tree, so re-enabling is a one-line change
  once the grammar is fixed.

  **This is a trade, not a pure win.** C# repos lose Arm B structural
  enrichment, worth roughly +0.02–0.03 NDCG@10 — C# search quality drops in
  exchange for terminating. `ken-mcp` was never affected (it sets a 500 ms parse
  budget), so a server deployment that wants the enrichment back can keep it.

  Distinct from the C# OOM fixed in gotreesitter v0.20.2: RSS stays flat
  (~400 MB) while one core spins, so neither the old memory symptom nor ken's
  64 KiB size guard catches it.

### Added

- `ken status` now reports the main module version alongside the commit — a
  `go install`ed binary could previously show a commit but no version.
- `ken bench` gains `--alpha-symbol` / `--alpha-nl` / `--alpha-pairs` for the
  α-sensitivity harness. Bench-only by design: `ken search` deliberately has no
  α knob, per `docs/BENCH.md`'s "don't tune ken's constants" rule.

### Documentation

- `docs/BENCH.md` gains two measured sections from the
  [r/Rag thread follow-ups](docs/internal/rag-thread-followups.md): an
  **α-sensitivity** study (swept on a held-out repo split — the shipped
  (0.3, 0.5) constants stand) and a **chunker traceability vs ranking**
  comparison (treesitter cuts the definition-split rate 3.2× across 276,745
  definitions while leaving ranking flat, so ADR-011 stands on ranking grounds).
- Every benchmark result file now carries a `provenance` block — commit,
  chunker, mode, α pair, model digest, corpus revisions, `KEN_*` env — so a
  published number can be traced back to what produced it.
- New ADR-042 records the decision on server-side response provenance
  (a per-response index build id in JSON only; markdown untouched).

[gotreesitter#972]: https://github.com/odvcencio/gotreesitter/issues/972

## [1.5.0] — 2026-08-19 — remote HTTP transport for ken-mcp + reproducible builds

A feature release: ken-mcp can now serve MCP over the network (Streamable HTTP)
for centralized / staging / team-shared deployments, alongside a reproducibility
fix for index builds. The public 1.0 API surface is unchanged; stdio remains the
default and is completely unaffected.

### Added

- **Remote Streamable HTTP transport for `ken-mcp` ([#15], ADR-041).** Set
  `KEN_MCP_TRANSPORT=http` to expose the same tool surface over the network for a
  centralized dev box, staging server, or team-shared instance — agents already
  trained on the stdio server work unchanged. Because this is network-exposed,
  the security model is explicit and fails loud at startup:
  - **Bearer-token auth is mandatory** (`KEN_MCP_AUTH_TOKEN` or, preferred,
    `KEN_MCP_AUTH_TOKEN_FILE`) — HTTP mode refuses to start without a token; no
    insecure default, no localhost exception. Comparison is constant-time and
    length-leak-free.
  - **DB row-sampling is hard-rejected** in HTTP mode (`KEN_DB_SAMPLE_ROWS>0` +
    `transport=http` exits non-zero) — sampled values would be network-searchable.
  - **Per-client-IP rate limiting** (`KEN_MCP_RATE_LIMIT`, default 100 req/min;
    `0` disables), outermost so an unauthenticated flood can't DoS the auth check.
  - **TLS is out of scope by design** — front ken-mcp with a TLS-terminating
    reverse proxy (`KEN_MCP_ADDR`, default `:8080`). Sessions are stateless
    (SEP-2567), so no session affinity is needed behind a load balancer.

  stdio stays the default; its six stdout-cleanliness audits still gate it, and a
  new HTTP test family (middleware unit tests, an in-process authed session, and
  real-binary fail-loud + serving tests) covers the network path.

[#15]: https://github.com/townsendmerino/ken/issues/15

- **Structural (Arm B) enrichment for 3 more languages: Swift, Scala, Elixir.**
  These already had tree-sitter *chunking*; now their files also get the
  `# func: … | calls: … | raises: …` structural label that boosts BM25 +
  embedding signal (16 languages now have extractors, up from 13). **Swift is
  un-parked**: the gotreesitter v0.20.x grammar failures that shelved it (root=
  ERROR misparses, 2–6 s hangs) are fixed on the pinned v0.48.1 — a real-corpus
  survey parses cleanly in <260 ms; newer syntax degrades gracefully to a
  partial-but-additive label. Zig, Lua, and Haskell stay chunker-only (the
  func/calls/raises model fits them poorly — deferred pending a measured case).

### Fixed

- **`ken build-index` / `ken index` are now byte-deterministic regardless of
  machine load ([#35]).** The treesitter chunker parsed under a 1 s **wall-clock**
  timeout; a borderline file whose parse straddled the budget completed on an
  idle machine but timed out and fell back to the line chunker (a *different*
  chunk count) under load, so rebuilds drifted by up to ~0.1% (postgres: 8 chunks
  / 0.012%). Cited files/line ranges were always stable — no retrieval impact —
  but the reproducible-embedded-index path SDK authors depend on was not
  reproducible. The CLI now registers its treesitter chunker with the wall-clock
  timeout **disabled**, making chunk output a pure function of file bytes; a side
  effect is that borderline large files that used to *sometimes* degrade to line
  chunks now *always* get AST chunks (a small quality gain). `ken-mcp` keeps the
  bounded 1 s timeout — the live server prefers a per-parse latency guard over
  byte-identical rebuilds. Backed by `aikit/chunk/treesitter` v1.2.0's new
  `WithParseTimeoutMicros` option; see ADR-040.

[#35]: https://github.com/townsendmerino/ken/issues/35

## [1.4.1] — 2026-08-18 — hardening: unconfined-repo warning + parser-overflow regression guard

Two robustness follow-ups: a security-hygiene warning for the 1.4.0
`KEN_MCP_ALLOWED_REPO_ROOTS` confinement, and a regression guard confirming the
gotreesitter fatal-stack-overflow class stays fixed. No behavior changes.

### Security

- **ken-mcp now logs a loud WARN-level startup warning when
  `KEN_MCP_ALLOWED_REPO_ROOTS` is unset.** The confinement added in 1.4.0 is
  opt-in and off by default, so a long-lived server whose agent *also* handles
  untrusted content (a web page, a hostile repo) could be steered by prompt
  injection into indexing — and returning the contents of — arbitrary local
  paths via the `repo` argument (`/etc`, `~/.ssh`, …). The behavior is unchanged;
  the risky deployment shape is now *visible* instead of silent. Setting
  `KEN_MCP_ALLOWED_REPO_ROOTS` (the mitigation) also silences the warning. The
  check is exposed as `mcp.RepoConfinementWarning()` for embedders. Only affects
  the multi-repo/untrusted-agent deployment; a pinned single-repo server or a
  trusted-agent session is unaffected in practice.

### Reliability

- **Regression guard for the gotreesitter fatal-stack-overflow class (#110).**
  A crafted large table-driven source file used to fatally stack-overflow the
  parser (an uncatchable Go runtime error that killed the whole ken-mcp process,
  taking down search for every repo/session sharing it). That bug was fixed
  upstream in gotreesitter **v0.20.6**; ken already pins **v0.48.1**, and the two
  exact `spf13/cobra` crashers from the original report now parse cleanly — so
  this was already fixed in shipped ken, not a live hole. Added
  `TestParse_LargeTableDrivenGo_NoFatalOverflow` so a future gotreesitter
  downgrade can't silently reintroduce the crash (the test's process dies loudly
  if it regresses), and re-documented the `maxEnrichBytes` 64 KiB parse ceiling
  as retained defense-in-depth rather than the primary safeguard. No new
  dependency and no runtime behavior change.

## [1.4.0] — 2026-08-16 — search controls, `ken doctor`, +5 chunker languages

A feature release: new agent-facing search controls, two opt-in operator guards,
a health-check command, five more tree-sitter chunker languages, and a migration
of the repo's build/perf drivers from shell/Python to Go. All additive and
backward-compatible — every new knob is off by default and the public 1.0 API
surface is unchanged.

### Added

- **`max_tokens` on `search` / `find_related`** — an optional response-size
  budget. `top_k` bounds the result *count*, but a chunk can be tiny or huge, so
  count gives no guarantee on context cost. When set, ken fills the ranked list
  top-down and drops the tail once the estimated token cost would exceed the
  budget (the top hit is always kept). Heuristic, not exact: ken links no BPE
  tokenizer into the binary (slim-binary contract), so it's a soft ceiling; a
  new binary-contract test keeps tiktoken out of the release graph.
- **`explain` on `search`** — opt-in per-result "why this matched": each result
  is annotated `kind=lexical` with the query terms present in the chunk, or
  `kind=semantic` when it surfaced on similarity with no term overlap. A
  lexical-overlap explanation for debugging, not a full ranking breakdown.
- **`queries` (bulk search) on `search`** — run a batch of queries in one MCP
  call instead of N round-trips; results are grouped per query (capped at 20).
- **`definition` results now carry the definition's start `line`** — pass
  `(file, line)` straight to `find_related` without a read-the-file round-trip.
- **`recently_changed` works on `https://` repos** — resolved through the cache
  to the clone working tree. URL repos are shallow (depth-1) clones, so history
  is limited to the tip commit(s); that caveat is surfaced in the response.
- **`ken doctor`** — an advisory health check that folds model availability,
  rerank-cache warmth, Arm B enrichment, token-savings tracking, and ken-mcp
  config into one prioritized set of recommendations (text or `--json`).
- **`KEN_SKIP_GENERATED`** (default off) — opt-in skip of machine-generated
  source at index time (`@generated` / `Code generated … DO NOT EDIT` headers:
  protobuf stubs, client-go listers, mocks). Complements the minified-file sniff.
- **`KEN_MCP_ALLOWED_REPO_ROOTS`** (default off) — confine an *agent-supplied*
  local-path `repo` argument to a set of roots (the local-path analogue of the
  clone SSRF guard). The operator-configured `KEN_MCP_DEFAULT_REPO` is exempt.
- **SQL, HTML, CSS, SCSS, and R tree-sitter chunking** (opt-in
  `--chunker=treesitter`) — five popularity-driven grammars added via aikit
  `chunk/treesitter` v1.1.1. SCSS routes to its own grammar (the CSS grammar
  errors on `$vars`/`@mixin`). Additive to the existing SQL *schema* indexing,
  which is a separate DDL-parsing feature and unchanged. Structural (call-graph)
  extraction for these is intentionally not included.

### Changed

- **aikit v1.19.0 → v1.20.0** and **chunk/treesitter v1.0.0 → v1.1.1** (the new
  grammars + a `Chunker.Grammars()` accessor). Cosine-parity preserved.
- **Dependency bumps** (dependabot): `gotreesitter` → v0.48.1, `go-git/v5` →
  v5.19.2, `modernc.org/sqlite` → v1.56.0.
- **Developer workflow:** `make check` now runs `golangci-lint` (it's a required
  CI job that the target previously skipped), and `make hooks` installs a
  pre-push gate. The repo's build/release/perf drivers moved from shell/Python
  to Go commands under `tools/` (`subset-tags`, `build-subset`, `gen-licenses`,
  `peakrss` — which drops the `gtime`/`brew` dependency, etc.); a couple of
  intentional-Python exceptions (semble-NDCG reuse, HF corpus fetch) are now
  documented as such.

### Internal

- Behavior-preserving refactors: split `internal/search/watch.go` (1611 lines)
  and the MCP cache/structural-build state machine into focused files; extracted
  `internal/envcfg` (the KEN_MCP_* parsers, with their tests), `internal/binfmt`
  (the KEN1/KNRC/KMAN binary-envelope primitives), and `internal/devtools`;
  `go fix ./...` (Go 1.26 modernizers). No behavior change; full test + `-race`
  green throughout.

## [1.3.3] — 2026-08-13 — Go security toolchain + aikit currency

A security fast-follow to 1.3.2. No feature or behavior changes; the point is
to rebuild the distributed binaries against the patched Go toolchain.

### Security

- **Bumped the Go toolchain 1.26.5 → 1.26.6.** go1.26.6 (2026-08-13) is a Go
  security release with fixes across the `go` command plus `crypto/tls`,
  `net/http`, `net/url`, `encoding/asn1`, `encoding/xml`, and `html/template`.
  Several land on paths ken exercises — `crypto/tls` via the MySQL TLS +
  model-fetch/clone HTTPS paths, `net/http` via ken-mcp — the same reachability
  class as the 1.1.1 / 1.2.1 CVE fixes. 1.3.2's binaries shipped on go1.26.5, so
  upgrade to 1.3.3 for the patched stdlib. The `go` directive in `go.mod` is the
  single toolchain source of truth (CI reads `go-version-file: go.mod`); no
  source changes, `govulncheck` gate clean.

### Changed

- **aikit v1.16.0 → v1.17.1** (latest) — aikit's linalg backend/kernel work.
  Verified cosine-parity-preserving (≥ 1−1e-5 vs the Python reference) and
  build-deterministic; retrieval results unchanged.

## [1.3.2] — 2026-08-11 — model-download fix (HF Xet) + dependency bumps

A patch release. The headline fixes `ken download-model`, which HuggingFace's
Xet storage migration had broken for every user setting up hybrid/semantic mode.

### Fixed

- **`ken download-model` no longer fails with a spurious "checksum mismatch"
  ([#66](https://github.com/townsendmerino/ken/issues/66)).** After HuggingFace
  migrated models to its Xet storage backend, the final CDN response's `ETag`
  became the Xet *block hash* — also 64-hex, but not the file's SHA-256 — so ken
  rejected perfectly good downloads (and `--force` couldn't help). ken now reads
  the authoritative content hash from the `X-Linked-Etag` header carried on the
  redirect. The integrity gate is otherwise unchanged — a genuinely corrupt or
  truncated download is still rejected. Ships with a regression test that
  reproduces the exact Xet redirect flow. Thanks to **@matclab** for the report.

### Changed

- **aikit v1.11.0 → v1.16.0** — aikit's memory / cold-start campaign (HNSW
  persistence, streaming index writes, lower embed/encoder peak memory).
  Cosine-parity + build-determinism verified; retrieval unchanged.
- **`github.com/modelcontextprotocol/go-sdk` v1.6.1 → v1.7.0** — the MCP SDK
  (the ken-mcp stdout/JSON-RPC contract is re-verified green).
- **`modernc.org/sqlite` v1.54.0 → v1.55.0** — the pure-Go SQLite driver used by
  Tier-2 database indexing.

## [1.3.1] — 2026-07-27 — cold-start hardening (5-round audit)

Hardens the 1.3.0 cold-start campaign through five independent re-audit rounds,
each auditing the previous round's fixes. No new features, no breaking changes;
44 commits, all fix/perf/test, green across the full CI matrix on every round.

### Fixed

- **Staged-boot panic.** A `KEN_MCP_STAGED` server loading a snapshot on its
  second start could crash on a vecs/chunks misalignment; staging is now derived
  from the corpus and degrades to BM25 rather than panicking.
- **Stale prebuilt index served a synthetic label as source.** A pre-enrichment
  `.ken/index.bin` could surface a fabricated `# func:` first line to the agent;
  the on-disk format version is bumped so such prebuilts are rejected + rebuilt.
- **Semantic ranking with a database configured.** In the staged-warmup window
  with `KEN_DB_DSN` set, `find_related` / semantic search could rank filesystem
  chunks by *database* vectors; now detected and downgraded to BM25.
- **Snapshots re-persist on a reconciled staged boot** (previously drift grew
  every restart until it forced the full rebuild snapshots exist to avoid).
- **Crash-durable writes.** Snapshot, prebuilt-index, rerank-cache, and
  model-download writes fsync the file before rename and the parent dir after.
- **Watch path.** Debounce busy-spin under slow flushes; a stray delete of an
  unindexed file no longer triggers a full rebuild + snapshot rewrite; a
  directory renamed during an in-flight flush no longer orphans its chunks;
  recovery from a dropped-event (inotify overflow) storm reconciles deletions
  against the authoritative in-memory corpus.
- **MCP.** Structural-index background builds are cancelled when their repo is
  evicted from the cache; `reindex_db` is registered only when a database is
  configured and logs the full error the sanitized message points to;
  outline/symbols responses signal truncation.
- **CLI.** `ken build-index` output is world-readable again (0644), so a
  prebuilt `.ken/index.bin` baked into a container image loads under a non-root
  uid instead of silently falling back to a full cold build.

### Changed

- Index serialization holds ~2× less peak memory on large corpora; token hashing
  on the watch path is zero-allocation.

## [1.3.0] — 2026-07-25 — cold-start campaign (snapshots + serve-before-warm)

Addresses the cold-start UX raised in [#61](https://github.com/townsendmerino/ken/issues/61)
(Trofimov's Cursor-MCP bench, 256.6 s to first query on a PHP/Yii monorepo):
**`ken-mcp` no longer rebuilds the index from scratch on every launch.** New
behavior is default-on and backward-compatible; the deeper deferral modes are
opt-in pending 4-core-x86 calibration. Design in
[ADR-039](docs/internal/DECISIONS.md#adr-039) + `docs/internal/cold-start-campaign.md`.

### Added

- **Persistent index snapshots + reconcile-on-boot — default on (ADR-039).**
  `ken-mcp` persists the built index to `<repo>/.ken/snapshot.{bin,manifest}`
  and, on restart, loads it + drift-scans (config-key ⊕ per-file mtime/size)
  instead of rebuilding when the repo is unchanged. A restart after a few edits
  **reconciles only the changed files** (falls back to full rebuild past 50 %
  drift). Any missing/corrupt/mismatched/drifted state degrades silently to a
  live build; both loaders are **fuzzed** (untrusted input). `KEN_MCP_SNAPSHOT=0`
  disables; local-path repos only; `.ken/` is a cache (gitignore it). Distinct
  from the ADR-024 operator prebuilt (`.ken/index.bin`, frozen), which still wins.
- **Staged readiness — `KEN_MCP_STAGED` (opt-in).** On a true-cold hybrid build,
  serve **BM25 lexical instantly**, then enrich + embed in the background and
  upgrade to hybrid. Tool responses carry `"semantic":"warming"` until ready.
- **Lazy/async enrichment — `KEN_MCP_LAZY_ENRICH` (opt-in).** Defers the Arm B
  tree-sitter parse off the cold path (serve raw, enrich in background).
- **Content-hash embedding cache — `KEN_MCP_EMBED_CACHE` (opt-in).** Persistent
  `sha256(chunk)→vector` cache at `<repo>/.ken/embed.db` so a full rebuild
  re-embeds only never-seen text (`KEN_MCP_EMBED_CACHE_MAX` bounds it). The
  SQLite impl is isolated in `internal/embedcache` so the `mcp` package stays
  DB-driver-free (v0.6.0 binary-size contract).
- **`ken index --write-snapshot`** — build once + persist for CI prewarming
  (shares the writer with `ken-mcp`).
- **Lazy structural symbol-index build.** `ken-mcp` defers `structural.Build`
  to the first structural-tool call, removing a redundant full-corpus parse
  pass from every cold start.
- **Per-file parse budget — `KEN_ENRICH_FILE_BUDGET_MS`** (ken-mcp default
  500 ms; off in the CLI/library). Skips + logs + counts a file whose
  tree-sitter parse exceeds the budget, guarding against pathological
  template-like files the size cap misses.

### Performance

First query on the yii2 PHP corpus (~12 k chunks), hybrid, M1 Pro, median of 3.
**Speedups are M1 Pro; absolute times will differ on a 4-core i5** — the
opt-in modes stay off until that's measured.

| scenario | first-servable | vs cold |
|---|---:|---:|
| cold full build (baseline / fully-warm) | 2.39 s | 1× |
| M1 everyday-cold — restart, repo unchanged *(default)* | 573 ms | **4.2×** |
| M1 reconcile — restart after a 1-file edit *(default)* | 746 ms | **3.2×** |
| M4 staged — true cold, first query *(opt-in)* | 564 ms | **4.2×** |
| M2 lazy enrich — true cold, first query *(opt-in)* | 1.24 s | 1.9× |

Dual-number honesty: for M2/M4 the fully-warm hybrid index (≈ the 2.39 s
baseline) lands in the background shortly after first-servable.

### Notes

- **Why the deferral matters (M0(a)):** the gotreesitter 0.20.5 → 0.47.0 bump
  shipped in 1.1.1 (a correctness fix) *regressed* the PHP tree-sitter parse
  ~2.7× — and the parse is ~50 % of cold index time. So the campaign takes the
  parse **off the cold path** rather than trying to speed it up. Also filed a
  ratchet data point upstream (`docs/internal/gotreesitter-php-datapoint.md`).
- Index throughput and warm-search latency are unchanged (the opt-in modes are
  off by default; the default index path is untouched).

## [1.2.1] — 2026-07-24 — x/text CVE fix

A security fast-follow to 1.2.0, same day. No feature or behavior changes.

### Security

- **Bumped `golang.org/x/text` v0.37.0 → v0.39.0 to fix `GO-2026-5970`** — an
  infinite loop on invalid input in `x/text`. The `govulncheck` gate flagged it
  as **reachable** via the Postgres connect path (pgx → Unicode normalization)
  and the embedder's normalization. The advisory landed in the vuln database
  after 1.2.0 was tagged, so 1.2.0's binaries shipped with the vulnerable
  version; upgrade to 1.2.1. No source changes.

## [1.2.0] — 2026-07-24 — memory campaign + security/correctness hardening

A large hardening release with **no breaking changes** (new public API and env
vars are additive; every public 1.0 signature is unchanged). Three strands: a
memory campaign that fixes the biggest lever on index size / RSS, a full
security & correctness code review (two process-kill fixes plus seven majors),
and bounded graceful shutdown. Upgrading is a drop-in.

### Added

- **`.kenignore` / `.sembleignore` ignore-file support (ADR-038).** ken now
  honors a `.kenignore` file (gitignore syntax, nested per-directory) to
  exclude committed-but-not-worth-searching files — built bundles, generated
  migrations, vendored code — from the index. Applied at index time by both
  `ken index` and `ken-mcp`'s live watch. Semantics: **union with
  `.gitignore`** (excluded if either matches), evaluated as independent
  families so a `!negation` in one can't re-include what the other excluded.
  `.sembleignore` is honored as a fallback for drop-in migration from semble
  (`.kenignore` wins if both exist; existence, not rule count, decides).
  Default-on and inert without the files. On committed-artifact monorepos this
  is the biggest lever on index size, cold-start time, and memory (motivated by
  an external bench where ken indexed ~2× the files of ignore-parity tools).
- **`KEN_MAX_FILES`** admission cap (default 1,000,000, `0` = unlimited) — a
  repo above it is rejected with `ErrTooManyFiles` rather than risking OOM on a
  hostile "millions of tiny files" input. The Linux kernel is ~80k files;
  lower it to harden a server against untrusted remote clones.
- **`output: "json"` now honored on every error/edge response**, not just
  success paths — a json-mode agent that parses every tool result no longer
  breaks on "no repo", "symbol required", index-failure, or git-error paths.
- **`KEN_MCP_SHUTDOWN_GRACE`** (default `5s`) and the new public
  `search.NewWatchedIndexWithContext` — bounded, cancellable shutdown (see
  Changed).

### Changed

- **Build-path memory + minified-file skip (memory campaign M3).** The per-file
  size cap (2 MiB) is now tunable via **`KEN_MAX_FILE_BYTES`** (byte count or
  `512KiB`/`1MiB` suffix), and ken **skips minified/generated files** — those
  whose sampled head averages more than **`KEN_MAX_AVG_LINE_BYTES`** (default
  1000) bytes/line (built JS/CSS bundles, single-line JSON). Both apply to
  `ken index` and `ken-mcp`'s walk + watch; `KEN_MAX_AVG_LINE_BYTES=0` disables
  the heuristic. (Shared byte-size parsing extracted to `internal/bytesize`.)
- **GC hygiene for the long-lived `ken-mcp` server (memory campaign M2).**
  `ken-mcp` now defaults `GOGC=50` (unless `GOGC` is set), accepts
  `KEN_MEMLIMIT` (`1GiB`/`512MiB`/byte count → `debug.SetMemoryLimit`,
  overriding `GOMEMLIMIT`), and calls `debug.FreeOSMemory()` after the initial
  build and each watch flush so idle RSS settles near the live index size. All
  binary-layer only — the library and CLI stay untuned. New
  `scripts/rss_bench.sh` mirrors the external `/proc/<pid>` harness.
- **Bounded, cancellable graceful shutdown.** In-flight tool calls already
  drained on shutdown (the SDK's jsonrpc2 layer idle-waits); now the drain is
  **bounded by `KEN_MCP_SHUTDOWN_GRACE`** so a slow in-flight request can't hang
  shutdown, a **second signal force-quits**, and a large in-flight index build
  **honors cancellation** — the shutdown context threads through the build
  worker loop, which returns promptly and publishes no partial index.
- **Model download integrity verification.** `ken download-model` /
  auto-fetch now verify each file as it streams: **SHA-256 against HF's git-lfs
  ETag** (the safetensors file), and the **byte count against Content-Length /
  X-Linked-Size** — catching a truncated, empty, or swapped download before it
  lands (previously only a coarse size floor). Concurrent fetches use a
  per-process temp file so they can't corrupt each other's download.

### Security

- **Unbounded `top_k` could OOM-crash the whole server (C1).** `search` /
  `find_related` reached `make([]Result, 0, k)` and a `top_k*10` over-fetch
  with no upper bound, so one client (or a prompt-injected agent) could OOM the
  long-lived process or overflow the multiply into a panic. `top_k` is now
  clamped to `MaxTopK` (1000) before either.
- **A single pathological source file could fatal-stack-overflow the server
  (C2/M7).** `structural.Build` parsed every walked file (up to 2 MiB) with none
  of the guards `ExtractFile` applies — no 64 KiB size ceiling (gotreesitter's
  GLR parser can *uncatchably* overflow the goroutine stack on such files) and
  no parse-acceptance check. Both paths now share one guarded parse.
- **DB DSN parse errors no longer leak the password (M5).** A malformed
  `mysql://` / `postgres://` URL (bad port, stray `%`) previously echoed the
  full DSN — password included — up to a "log and continue" caller. Errors are
  now generic; the MySQL path builds a structured `mysql.Config` (also fixing
  passwords containing `/`, `@`, `?`).
- **Symlink escape on the watch path (M6).** The incremental `Matcher`
  followed symlinks (`os.Stat`) while the batch walk skipped them, so a symlink
  added mid-watch could index an out-of-root file's contents. Now uses
  `os.Lstat`, matching the walk.

### Fixed

- **Shutdown cleanup ran only on SIGINT/SIGTERM, skipping the common stdin-EOF
  disconnect (M1)** — temp clones leaked and the warm-start rerank cache was
  never saved. Cleanup now runs synchronously on every exit path.
- **LRU eviction / `Purge` / `Close` ran blocking `Index.Close()` + `rm -rf`
  under the global cache mutex (M2)** — evicting one large remote clone stalled
  every concurrent tool call. The blocking reap now happens outside the lock.
- **The incremental watch re-index dropped Arm B enrichment (M3)** — every file
  edited during a session was re-indexed without the `func:/calls:/raises:`
  label, degrading the index as edits accumulated. `appendFile` now applies the
  same enrichment as the initial build.
- **`SetReranker` mutated the published index in place, racing lock-free
  readers (M4).** It now republishes via the same atomic snapshot swap
  everything else uses.
- Hybrid mode now over-fetches by the tombstone count like the other modes; the
  rerank blend sort got a deterministic tie-break; the sqlite/mysql sample-row
  loops check `rows.Err()`; a Postgres NOTIFY listener re-checks for a
  late-installed trigger instead of parking forever; and the minified sniff
  window widened so a banner-then-giant-line bundle is still caught.
- Builtin-shadow renames, dead-code removal, and two `//go:build ignore`
  scripts that no longer compiled.

## [1.1.1] — 2026-07-16 — crypto/tls CVE fix + dependency updates

A patch release: a reachable standard-library TLS CVE closed by a toolchain
bump, plus routine dependency updates. No public-API, wire-format, or default
changes from 1.1.0.

### Security

- **Bumped the toolchain go 1.26.4 → 1.26.5 to fix `GO-2026-5856`** — an
  Encrypted Client Hello privacy leak in the standard library's `crypto/tls`,
  fixed in go1.26.5. The `govulncheck` gate (added in 1.1.0) flagged it as
  **reachable**, with real call paths through the MySQL introspection TLS
  handshake and the model-fetch HTTPS client. Bumping the single `go`
  directive in `go.mod` clears it across all CI (every workflow reads
  `go-version-file: go.mod`); `govulncheck ./...` now reports 0 affecting
  vulnerabilities. No source changes.

### Changed

- **Dependency updates** (no ken API changes; full suite + `govulncheck`
  green on the combined tree):
  - `github.com/townsendmerino/aikit` v1.5.0 → **v1.9.0** — the extracted
    algorithm packages (BM25 / embed / ann / encoder / chunk / fuse / topk).
  - `modernc.org/sqlite` v1.52.0 → v1.53.0 — the pure-Go SQLite driver
    (Tier-2 DB indexing).
  - `github.com/odvcencio/gotreesitter` v0.20.2 → v0.20.5 — the pure-Go
    tree-sitter backing the treesitter chunker + Arm B enrichment.
  - `actions/checkout` v6 → v7 (CI).

## [1.1.0] — 2026-06-11 — security hardening + int8 reranker by default

A feature-and-hardening release: the int8 reranker becomes the default (now
that aikit v1.5.0 makes it free), `output: "json"` reaches the last tool, the
remote-clone path closes its two known SSRF limitations, and a `govulncheck`
CI gate joins the suite. No breaking changes — `mcp.Run` / `mcp.NewServer` /
`chunk.Chunker` and the wire format are unchanged from 1.0; the int8 default
and the new `KEN_MAX_CLONE_BYTES` knob are both backward-compatible.

### Added

- **`recently_changed` now supports `output: "json"`** — the one tool that
  was markdown-only. Returns a typed `RecentlyChangedResponse` (considered
  count + per-commit hash / short_hash / subject / author / RFC3339 when /
  changed_files), built from the same rows the markdown render uses so the
  two can't drift. All nine MCP tools now accept `output: "json"`.
- **Contributor + adopter docs and tooling.** Top-level `CONTRIBUTING.md` and
  `SECURITY.md`; a `Makefile` (build/test/vet/fmt/check/clean targets); a
  "Compared to other agent code-search tools" table in the README; a
  "Personally-namespaced dependencies" section in `DEVELOPERS.md` documenting
  the `gotreesitter` dependency delta + the `go.work` local-aikit workflow.

### Security

- **Clone SSRF guard hardened + a clone byte cap.** `ken-mcp`'s remote-repo
  clone now (1) routes go-git through a guarded transport that re-validates
  the IP at **connect time** and dials it literally (TLS still verifies the
  hostname via SNI) — closing the DNS-rebinding TOCTOU the pre-flight check
  couldn't, and covering redirects to internal hosts; and (2) **byte-caps the
  clone stream** (`KEN_MAX_CLONE_BYTES`, default 2 GiB) so a hostile server
  can't stream an unbounded/pathological pack (aborts + cleans up). Both the
  pre-flight and dial-time checks honor `KEN_ALLOW_PRIVATE_CLONE_TARGETS=1`.
  Resolves the two documented SSRF-guard limitations in `clone.go`.
- **`govulncheck` CI gate + the 9 CVEs it surfaced, fixed.** A new workflow
  runs Go's symbol-level vulnerability scanner on every push; bringing it green
  required bumping `golang.org/x/crypto` to v0.52.0 and the toolchain to
  go 1.26.4 (the go-directive floor doubles as the toolchain floor). The gate
  now blocks any reachable-CVE regression from landing.

### Fixed

- **Data race in the definition-pattern cache.** `internal/search`'s
  `defPatternCache` (the per-query compiled-regex memo behind the `definition`
  tool) was read and written without synchronization; concurrent queries could
  race it. Now guarded by an `RWMutex`, with a race-detector regression test.

### Changed

- **Bumped `aikit` v1.4.0 → v1.5.0 and made the int8 reranker the default.**
  aikit v1.5.0 fixes the q8 reranker (pooled scratch + dequant-once-then-SIMD
  matmul — the pre-fix path re-widened int8→f32 inside the GEMM and allocated
  4.4 GiB of scratch). On ken's rerank path int8 now reaches **f32 latency
  parity** (50-doc cold: 7.35 s vs 7.75 s, arm64) at **~21× less runtime
  memory** (18 MiB vs 379 MiB) and ¼ the weight storage (~140 MB resident vs
  ~547 MB), with cosine 0.997 vs f32 unchanged. `KEN_MCP_RERANK_QUANT` and the
  `--rerank-quant` CLI flag now default to `int8`; pass `f32` for the
  full-precision path. (Reverses the 1.0.1-era "int8 slower on Apple Silicon"
  note — that was the pre-fix aikit q8 path.) No re-download needed: `LoadQ8`
  quantizes the existing CodeRankEmbed snapshot in-process.

## [1.0.1] — 2026-06-11 — faster hybrid search

A patch release: same retrieval quality, **~3× faster hybrid search** from an
`aikit` bump, plus deserializer fuzzing, a model-download fix, and a docs
accuracy sweep. No API changes — `mcp.Run` / `mcp.NewServer` / `chunk.Chunker`
and the wire format are unchanged from 1.0.0.

### Changed

- **Bumped `aikit` v1.0.0 → v1.4.0 — ~3× faster hybrid search, no quality
  change.** Non-breaking for ken (no surface ken imports changed; the only
  breaking change in the range — `linalg.Workspace` — is transitive-only).
  The `ann.Flat` cosine retriever moved from a scalar-f64 loop to a SIMD-f32
  dot kernel + 8-vectors-per-pass streaming: **`Flat.Query` 11.7× faster** in
  isolation, and end-to-end **hybrid `search` p50 −66 % (4.58 ms → 1.56 ms** on
  a ~13 k-chunk corpus; the scan is O(N), so the win grows with corpus size).
  (The `encoder` reranker also gained vectorized `scores·V`/`forward_q8`, but
  that targets the int8 path — ken's default f32 reranker is unchanged: a
  50-doc cold rerank measured 7.40 s → 7.53 s, p=0.31.) **recall@10
  re-verified identical** (NL 0.969 /
  symbol 0.995) and embedding parity preserved (golden cosine ≥ 1 − 1e-5 vs the
  Python reference). Plus robustness hardening on exactly the paths ken runs: a
  safetensors mmap-lifetime guardrail, two fuzz-fixed untrusted-tensor crashes
  in `embed`, and `bm25`/`chunk` indexing-pipeline fuzzing.
  `chunk/treesitter` stays at its own v1.0.0.

### Added

- **Fuzz coverage for the KEN1 + KNRC binary deserializers**
  (`internal/search`). `FuzzDeserializeIndex` (the untrusted-input parser —
  ken-mcp auto-loads `<repo>/.ken/index.bin` from shallow-cloned remote repos)
  and `FuzzDecodeRerankCache`, validating the hand-written adversarial-input
  defenses. 2.6M executions, zero crashers.

### Fixed

- **`ken download-model` now replaces stub/pointer files instead of skipping
  them.** The "already present" check was existence-only, so a leftover
  Git-LFS / HF-hub pointer stub (~130 B), a broken symlink, an empty file, or a
  truncated run was reported as present — silently leaving a model that fails
  to load. A per-file size floor now re-downloads any present-but-implausibly-
  small artifact (real files clear the floor by orders of magnitude; no real
  file is ever rejected).

## [1.0.0] — 2026-06-06 — ken 1.0

**ken 1.0.** The public API surface — `mcp.Run`, `mcp.NewServer`,
`mcp.NewCache`, `FormatResults`, the `chunk.Chunker` interface, and the
typed JSON-output structs — is frozen and 1.0-stable. The retrieval axis
is at its measured ceiling (default hybrid **~0.97 recall@10** — 0.967 NL
/ 0.995 symbol at ~46× fewer agent tokens than grep+Read); 13 languages;
structural navigation; database-schema indexing; first-run model
auto-fetch; and macOS / Linux / Windows binaries via direct download,
Homebrew, and Scoop.

### Changed

- **Pinned aikit at its 1.0**: `aikit v0.4.1 → v1.0.0` and
  `aikit/chunk/treesitter v0.4.1 → v1.0.0`, so the algorithm-package
  stability tiers compose with ken's own. The ken-imported surface is
  byte-identical — validated: full `go test ./...`, `build_parity`, and
  the `grammar_subset` drift guard all green; encoder cosine parity stays
  1.000000 on aikit's side — so retrieval output is unchanged.

Everything from v0.10.0 (C#, model auto-fetch, Windows binaries) and
v0.10.1 (Homebrew + Scoop) is part of the 1.0 release.

## [0.10.1] — 2026-06-06 — Homebrew cask + Scoop manifest

### Added

- **`brew install --cask townsendmerino/tap/ken` / `scoop install ken`** —
  GoReleaser now publishes a Homebrew cask (macOS/Linux) + Scoop manifest
  (Windows) to `townsendmerino/homebrew-tap` and
  `townsendmerino/scoop-bucket` on each release; both install `ken` +
  `ken-mcp`. (Also: a `windows-latest` CI smoke job — build · slim · run ·
  core tests — guards the Windows surface at PR time.)

## [0.10.0] — 2026-06-06 — C# + auto-fetch onboarding + Windows binaries

### Added — Windows binaries (amd64 + arm64)

- **Release binaries now ship for Windows** (`.zip`) alongside macOS/Linux.
  The code already cross-compiled (`sighup_windows.go` no-ops the Unix-only
  SIGHUP path; the aikit v0.4.1 Windows build fix landed earlier) — this
  enables `windows/amd64`+`arm64` in `.goreleaser.yml` with `.zip`
  archives. Re-opens the previously deferred Windows item. Still open: a
  scoop manifest (needs a bucket repo) + a Windows CI smoke job.

### Added — ken-mcp auto-fetches the embedding model on first run (onboarding)

- **`ken-mcp` now fetches `potion-code-16M` (~60 MB) in the background on
  first run** when a model-needing mode is requested and no model is
  present (`KEN_MCP_AUTO_FETCH`, default on). It serves bm25 immediately,
  downloads the model, then purges the per-repo cache so the next query
  rebuilds with embeddings and search upgrades to hybrid automatically
  (the handler reads `ix.Mode()` per query). This is the doc face of the
  recall decomposition: a fresh install now lands on the ~0.97 hybrid path
  instead of silently sitting on the ~0.84 BM25-only fallback. Also:
  `KEN_MCP_MODEL_DIR` defaults to `~/.ken/model` when unset, so a user who
  ran `ken download-model` gets hybrid without setting the env. Progress
  stays on stderr (the JSON-RPC contract is unchanged); the DB-Tier-2 case
  logs a restart prompt rather than a live swap; `KEN_MCP_AUTO_FETCH=0`
  reverts to downgrade-and-warn. New `Cache.Purge()` (evict-all, keep-open).
  See [ADR-037](docs/internal/DECISIONS.md#adr-037-ken-mcp-auto-fetches-the-embedding-model-on-first-run-background-default-on).

### Added — C# language support (13th language)

- **C# (`.cs`) un-parked and shipped** now that gotreesitter **v0.20.2**
  bounded the C# namespace-recovery sub-parses (#98/#106) whose unbounded
  recursion previously OOM'd ken's indexer (1.7+ GB RSS → SIGKILL on real
  C#; v0.20.0-rc3 retest hit 93+ GB). Re-verified: Dapper's 156 `.cs`
  files parse in ~3s at 89% clean root with no OOM; the former minimal
  OOM reproducer now parses in ~5ms. Coordinated the same three wirepoints
  as the Dart add: aikit `chunk/treesitter` `KenToTreeSitter`
  (`csharp → c_sharp`, bumped to `v0.4.1`), the `.goreleaser.yml`
  `grammar_subset_c_sharp` slim-release tag (drift-guard green), and the
  structural extractor (`extract_csharp.go`, build tag dropped; `.cs →
  c_sharp` in `kenLangToTSLang`, `c_sharp → extractCsharp` in
  `langExtractor`). New regression test exercises the former OOM trigger.
  gotreesitter bumped `v0.20.1 → v0.20.2` (also carries Go/JS/TS/Python
  grammar fixes #100–#103). **Swift stays parked** — v0.20.2's
  license-header fix lifted Alamofire 0%→35% clean but ~65% of real Swift
  still fails and ~20% takes 2–6s/parse.

### Added — Phase 0 of the structural call-graph plan (substrate for function-level edges)

- **`FuncDef.StartLine` / `FuncDef.EndLine` + `ClassDef.StartLine` /
  `ClassDef.EndLine`** — 1-based line spans on every function / method /
  class / interface / mixin / record / enum across all 10 shipping
  languages. Zero values mean "not recorded" (no extractor produces
  them as of this commit). Free at parse time — `nodeText` was already
  reading the bytes; we just record the spans. The immediate
  user-visible effect lives in [`docs/internal/structural-call-graph-plan.md`](docs/internal/structural-call-graph-plan.md)'s
  Phase 0 entry: future `references` / `definition` output gains line
  numbers without further extractor work.
- **`structural.CallRef` + `FileStruct.CallRefs`** — replaces the
  pre-Phase-0 file-scoped `FileStruct.Calls []string` with per-call-site
  records carrying `Callee` (leaf name), `Receiver` (the `obj` text from
  `obj.bar()`; empty for bare calls; retained for Phase 3 type
  resolution), `Line` (1-based source line), and `EnclosingSymbol` (the
  qualified `Type.method` or `func` the call lives inside; empty at file
  top level). NOT deduped — the Phase 0 substrate captures every call
  site in AST order. This is the seam Phase 1+ resolution writes
  against; nothing in v0.9.x consumes it as a typed structure yet.
- **`(*FileStruct).CalleeNames()` accessor** — returns the
  deduped first-appearance-order leaf-name list the pre-Phase-0
  `FileStruct.Calls []string` field used to expose. Arm B enrichment
  (ADR-035) and the corpus-wide `callers` map both call through this
  accessor; `TestEnrich_ArmBBaseline_FormatStability` confirms the
  enrichment output is byte-identical to v0.9.1. This is a hard
  invariant: Phase 0 is a strict *superset* of pre-Phase-0 facts, not
  a reshape of the enrichment input.
- **`enclosingSymbol` threading through every `walk*`** —
  `extract_python.go` / `extract_go.go` / etc. now compute
  `qualifySymbol(enclosingClass, fn.Name)` on each function/method
  entry and thread it through nested recursion so child `CallRef`
  records attribute correctly. Centralized in
  `internal/structural/index.go` as `qualifySymbol` + the `fillSpan`
  receiver methods + the `nodeStartLine` / `nodeEndLine` /
  `appendCall` helpers, so the 10 extractors stay symmetric.
- **Memory budget gate cleared.** Measured on three real corpora:
  jekyll (167 Ruby files, 9350 CallRefs, +29 MiB HeapAlloc), express
  (141 JS files, 10855 CallRefs, +25 MiB), ripgrep (101 Rust files,
  4484 CallRefs, +309 MiB — dominated by gotreesitter parser arenas,
  not Phase 0 data). The CallRef substrate itself adds ~500 KiB on
  each corpus — well inside the plan's ≤2× envelope.
- **Plan doc updated** with Phase 0 SHIPPED status and the Plan-agent
  independent review feedback: Phases 1+4 should ship BUNDLED behind
  one `KEN_STRUCTURAL_GRAPH=on` flag (so the headline `impact` tool
  rides the same flag as function-level `callers`); validation-
  harness scope is now called out as a separately-budgeted
  deliverable on the order of Stage 8 Gate 2 itself; silent
  wrong-answer risk from missed watch-mode invalidation moved to the
  top of the risk register. Trigger to start Phases 1+4: MCP log
  evidence that the agent's current 2-step `callers` → `outline` →
  re-query pattern is in practice 3+ steps in a measurable fraction
  of invocations.

This is a substrate-only ship: no API additions to the MCP tool
surface, no new MCP tools, no behavior change for `callers` /
`references` / `outline` / `symbols` callers (they still return
file-level shapes). The new `CallRef` field is public on `FileStruct`
but unused by any consumer; same for the new `StartLine` / `EndLine`
fields on `FuncDef` / `ClassDef`. Phase 1's tool upgrades will
consume them.

## [0.9.1] — 2026-06-03 — language coverage + upstream-bug diagnostics

Two new structural-extractor languages ship (Kotlin · Dart, taking total coverage to twelve); two languages that were in scope (C# · Swift) get parked behind diagnostic memos ready to file upstream at `gotreesitter`. A new `docs/internal/add-a-language.md` walkthrough captures the end-to-end process for future contributors. Same Stage 8 architecture as v0.9.0 — no API changes, no behavior changes for existing languages.

### Added — Kotlin structural extractor

- **`extract_kotlin.go`** lights up the structural index on `.kt` and `.kts` files. Tree-sitter-kotlin doesn't expose useful field names (`FieldNameForChild` returns `""` on most nodes), so the walker uses positional + `Type()` access — the same fallback pattern documented in [`docs/internal/add-a-language.md`](docs/internal/add-a-language.md) and used by `extract_rust.go`. The grammar lumps `class` / `interface` / `data class` under one `class_declaration` node; `object_declaration` handles singletons. `jump_expression` covers BOTH `return` and `throw`, discriminated via the node's source-text prefix.
- **Dogfood validation against [square/okhttp](https://github.com/square/okhttp):** 537 files indexed in ~1.0 s; 5,017 functions (4,816 methods) + 716 classes. Top calls are real okhttp-builder vocabulary (`build` / `Builder` / `newCall` / `execute` / `url` / `assertThat`); imports correctly bound to rightmost-segment names (`IOException` / `OkHttpClient` / `Request`); raises are real exception types — no noise leakage.

### Added — Dart structural extractor

- **`extract_dart.go`** lights up the structural index on `.dart` files. Notable shape difference from every other language ken covers: there is **no `call_expression` node**. Calls are flat sibling sequences at the parent level — `identifier + selector + selector(argument_part)` — so the extractor's `detectDartCalls` walks each container's children left-to-right, tracks the most-recent identifier candidate, and records a call when an `argument_part` selector follows. Handles bare and dotted calls uniformly. `mixin_declaration` is a top-level class-like declaration treated as a class for outline purposes. Nameless `function_signature` (closures, anonymous functions) is filtered to keep the symbol map clean.
- **Three coupling points wired** (drift guard stays green): `aikit/chunk/treesitter` adds `.dart → dart` to `KenToTreeSitter`; `.goreleaser.yml` adds `grammar_subset_dart` so release binaries embed the Dart grammar; `internal/structural/index.go` registers `.dart → dart` and `dart → extractDart`. The `TestSubsetTagsMatchKenToTreeSitter` drift guard catches any future drift.
- **Cross-corpus parse-health survey** (`scripts/dart_survey.go`) before shipping: 74% / 94% / 72% clean root on [dart-lang/web](https://github.com/dart-lang/web) / [dart-lang/dart_style](https://github.com/dart-lang/dart_style) / [flutter/samples](https://github.com/flutter/samples) — usable across both vanilla Dart and Flutter.
- **Dogfood validation:**
  - **dart_style** (80 files): 1,565 functions (823 methods), 143 classes, build time 2.7 s. Top calls are domain vocabulary (`format` / `pushIndent` / `popIndent` / `space` / `State`); imports correctly bound (`piece` / `code_writer` / `profile`); raises are real exception types (`ArgumentError` / `FormatException` / `StateError`).
  - **flutter/samples** (483 files): top calls are real Flutter widget vocabulary — `Text` / `Center` / `Scaffold` / `AppBar` / `Padding` / `Column` / `MaterialApp` / `pumpWidget` / `runApp`. Imports resolve correctly to package names (`material` / `cupertino` / `flutter_test` / `go_router` / `provider`).

### Documented — C# OOM root cause (upstream-ready memo)

- **`docs/internal/csharp-oom-root-cause.md`** — full diagnostic of the gotreesitter C# grammar's unbounded recursion in its post-parse namespace recovery pass. The 65-byte minimal reproducer (`namespace N { class C { void M(string n) { F(n, E.A | E.B); } } }`) allocates 9M+ objects / 3 GB Go heap in ~3 s before OOM. Root cause: `parser_result_csharp.go`'s `normalizeCSharpRecoveredNamespaces` triggers `parseWithSnippetParser` on a sub-range, which re-enters the same recovery pass with a fresh `recoveryCount = 0`. The `csharpMaxNamespaceRecoveries = 32` cap bounds breadth within one frame, but not depth across frames. Memo includes the captured goroutine stack showing 5 nested recursions on the same 65-byte source range, an `alloc_objects` pprof profile dominated by `NewParser → buildSmallLookup` (>94%), three suggested fix directions (depth counter via `parseWithSnippetParser` opts; range-progress guard; pool-acquisition depth cap), and a test that would have caught it.
- **Three reproducer scripts** in tree under public gotreesitter APIs so upstream can re-run them: [`scripts/csharp_oom_diag.go`](scripts/csharp_oom_diag.go) (`--mode=leak / --mode=per-file / --mode=single`), [`scripts/csharp_bisect.go`](scripts/csharp_bisect.go) (fork-and-budget bisection), [`scripts/csharp_pprof.go`](scripts/csharp_pprof.go) (in-process pprof dump when heap crosses 1.5 GB; HTTP pprof can't be used because the parse goroutine starves the scheduler).
- **`extract_csharp.go`** stays in tree behind a `csharp` build tag (compiles only with `go build -tags=csharp`), so re-enabling C# is a two-line registration change once the upstream fix lands. `kenLangToTSLang` and `langExtractor` map entries are commented out with the rationale inline.

### Documented — Swift parse misbehavior (upstream-ready memo)

- **`docs/internal/swift-parse-root-cause.md`** — diagnostic of the gotreesitter Swift grammar's lexer misbehavior on real-world Swift. The line-comment lexer fails to recognize `//` followed by common English words like "and" / "software" / "associated" / "Permission" — a 35-byte file `//\n//  software\n\nclass Foo {}` already parses to `root=ERROR`. Cross-corpus survey (`scripts/swift_survey.go`) measured **0% / 2% / 8% / 35% clean-parse rates** on Alamofire / swift-nio / swift-collections / Defaults respectively — universally broken on shipping code because every MIT-license-headered file fails. Different failure mode from C# (this one finishes promptly but produces garbage trees), same downstream effect (extractor returns zero useful data).
- **`extract_swift.go`** parked behind a `swift` build tag (the chunker layer keeps the Swift grammar via the slim subset — it still produces some boundaries even from ERROR roots — but the structural extractor needs a clean AST). Memo includes the minimal reproducer, the per-trigger-word list, the cross-corpus failure rates, and a test that would have caught it. Re-enabling is a two-line registration change once upstream fixes the lexer.
- **DESIGN.md §10 risk register** updated with the Swift entry alongside the existing C# and bash entries. The chunker still embeds the Swift grammar in slim binaries (it produces *some* chunks from ERROR roots, which is better than the line-chunker fallback for retrieval); only the structural extractor is gated off.

### Added — `docs/internal/add-a-language.md` walkthrough

- Step-by-step guide for adding a new language to ken's structural index: AST probing via `KEN_DEBUG_AST=1 KEN_DEBUG_LANG=<grammar> go test -run TestDebug_ASTShape` (with `KEN_DEBUG_AST_DEPTH` knob added in this release), writing the extractor, registering in `kenLangToTSLang` + `langExtractor`, fixture tests, dogfood validation, precision-sample check, lint / commit. Documents the field-name-dropping quirk (Rust / Kotlin / Dart fallback pattern), common patterns (method receivers, generic-type instantiation, import binding), and what to do when the dogfood pass kills the language (the C# and Swift parks are the worked examples).
- **DEVELOPERS.md "Adding a structural extractor"** entry now links to the walkthrough instead of carrying the inline summary.

### Changed — gotreesitter v0.20.0-rc2 → v0.20.0-rc3

- Cross-checked the C# OOM against rc3 (which targeted GLR fork-reduction on the C grammar, not C#); rc3 still OOMs the same way. The bump is captured in ken's `go.mod` and aikit's `go.mod` (the sister aikit commit also bumps aikit from v0.19.1 to align). `KEN_DEBUG_LANG=csharp` aliasing added to `debug_ast_test.go::debugLangGrammar` so the alias resolves to gotreesitter's `c_sharp` grammar name.

### Notes — backwards compatibility

- **No behavior change for any existing language.** The Kotlin + Dart additions are pure adds; no other extractor was touched. C# and Swift never shipped in v0.9.0's `kenLangToTSLang` to begin with (C# was already in `chunk/treesitter` only); the build-tag parks in this release codify the existing OFF state with clear re-enable paths.
- **No API additions or removals.** No new tools, no new MCP surface, no new library functions. The structural extractor surface for new languages is the same (`extract_<lang>.go` + two map rows) as documented since v0.9.0.
- **Drift guard stays green.** `internal/buildchecks/subset_test.go::TestSubsetTagsMatchKenToTreeSitter` passes — the three Dart wirepoints (`KenToTreeSitter` / `.goreleaser.yml` slim tag / structural extractor) are in sync.

## [0.9.0] — 2026-06-03 — 1.0 release candidate

The feature-complete 1.0-RC: Stage 8 closes (structural-navigation tools shipped across 10 languages + Arm B enrichment wired into production); the seven-item 1.0 ship-list closes (every tool an agent needs + JSON output mode + status / recently_changed surfaces + first-class USERS / DEVELOPERS docs); the startup + query-latency perf campaign closes (cold-start budget down 55–79% across corpora). Detail below, grouped by theme.

### Added — Stage 8 Track 2 structural-navigation tools across 10 languages

- **Five MCP tools** for tree-sitter-grade, name-resolved (NOT type-resolved) structural navigation:
  - `definition(symbol)` — locate every site where a function / class / method is defined. Bare `symbol` returns top-level AND every method on any type; qualified `Type.method` pins one.
  - `references(symbol)` — every file where a name appears in a recognized syntactic context (call site, import, raise).
  - `callers(symbol)` — files containing a call to the named function. File-level granularity. **Stage 8 Gate 2 precision sample: 100% on 400 edges across 8 languages.**
  - `outline(path)` — top-level functions, classes, methods (with parameter names) per file or directory.
  - `symbols([path])` — every top-level symbol defined in the repo, optionally filtered by directory prefix.
- **Ten languages** via dedicated gotreesitter-backed extractors: Python · Go · TypeScript · JavaScript · Java · Rust · C · C++ · PHP · Ruby. Per-language identifier-resolution rules + noise-filter calibrated against eight popular dogfood repos (excalidraw, express, spring-petclinic, ripgrep, leveldb, redis, laravel, jekyll).
- **Two extractor refinements found via the dogfood pass**: `#include <foo.h>` surfaces as a C/C++ import (basename, sans dir + ext); Node CommonJS `require('mod')` calls are routed to `fs.Imports` instead of leaking `require` into `fs.Calls`.

### Added — Arm B chunk-level enrichment (ADR-035)

- **Deterministic per-file label** (`# func: NAME | calls: A, B | raises: X\n`) prepended to every chunk's text before BM25 tokenization + embedding. Pure-Go, no extra model. Default-on; opt out via `KEN_ENRICH=off` or `FSOptions.DisableEnrichment=true`. **+0.0208 NDCG@10 hybrid on csn-python-nl-stripped (N=500); +0.0321 on CoSQA dev** — both within 0.002 of the validated Gate-1 numbers on the production code path.
- **Single source of truth**: `structural.EnrichFromFileStruct` (per-file, index-free) and `(Index).Enrich` (with optional cross-file callers) both delegate to `enrichCore`. Future bench materializers route through the same function; the Python bench materializer remains as a drift cross-check reference.
- **Closes Stage 8**, with the two validation gates published in `docs/internal/results/stage8-gate-1-cosqa-armb-results.md` and `docs/internal/results/stage8-gate-2-call-edge-precision.md`. Track 1 (callers-as-chunk-enrichment) closed negative under M0e; query-time graph expansion explored separately, closed negative (`docs/internal/results/stage8-qgraph-expansion-results.md`); ColBERT MaxSim probe explored, parked (`docs/internal/results/stage8-maxsim-probe-parked.md`).

### Added — 1.0 ship-list user-facing surfaces

- **`callers(name)` MCP tool** — Stage 8 Gate 2 recommendation; described above.
- **Search filters on `search`**: `languages` / `path_contains` / `exclude_path_contains`. Over-fetch (10× top_k, capped at 200) + post-filter + ratio-in-header response. Candid empty-after-filter message names the cause rather than silently returning fewer than top_k.
- **`ken status` CLI + MCP tool** — build identity, model availability, Arm B enrichment state, token-savings summary (today / 7d / all-time, with chars + ~tokens at chars/4), and (when `repo` is passed via the MCP variant) live index + structural + cache stats. Markdown default; `--json` / `output:"json"` for machine-readable.
- **`recently_changed(n)` MCP tool** — git-aware (go-git PlainOpen on the working tree); returns the last N commits with the files each touched. Args: `n` (default 10, max 100), `repo` (local path), `path` prefix filter. Local repos only; URL repos get a friendly "clone first" error.
- **JSON output mode** on `search` / `find_related` / `definition` / `references` / `callers` / `outline` / `symbols` / `status`. Each tool gains an `Output` arg; `output:"json"` returns a typed response struct (response shapes defined in `mcp/json_responses.go` — 1.0-stable surface). Unknown values return a friendly error rather than silent fallback.
- **First-class user-facing docs**: [`docs/USERS.md`](docs/USERS.md) (install per agent, ken-vs-grep, the 9 tools, common config, troubleshooting) and [`docs/DEVELOPERS.md`](docs/DEVELOPERS.md) (mcp.Run library, prebuilt indices, public API stability table, custom chunkers, tuning rerank, performance expectations).

### Changed — perf-startup-query campaign (ADR-036)

- **M2 — Lazy rerank model load.** New `internal/search/LazyReranker` defers `encoder.Load` + persistent cache hydration until the first hybrid+rerank query. **−491 ms on ken-mcp startup when `KEN_MCP_RERANK=on`** — rerank-on startup is now indistinguishable from unset (~30 ms median). For users who don't immediately issue a rerank query, the load is never paid at startup.
- **M4 — Parallel `structural.Build`.** Refactored Pass 1 of structural.Build to `runtime.NumCPU()` workers using the per-file pattern from ADR-030. Determinism preserved by writing per-file results into idx-aligned slots + merging in lexical order before Pass 2. **3.5× on jekyll (−1,127 ms), 4.5× on ken itself (−360 ms).**
- **Cumulative cold-start budget reduction**: tiny 627 ms → 134 ms (−79%); medium (ken) 1,405 ms → 555 ms (−60%); large (jekyll) 2,927 ms → 1,309 ms (−55%). Warm-search p50 unchanged (already sub-millisecond at M0; H4 confirmed).
- **M1, M3, M5 killed**: M2 superseded M1 (Q8 rerank default); H2 refuted M3 (warm-up Encode penalty <0.3 ms); H4 confirmed M5 (query-path already sub-ms).
- **Campaign closure** in [ADR-036](docs/internal/DECISIONS.md#adr-036-close-the-startup--query-latency-perf-campaign). Out-of-band trigger: real user latency report against a hot path none of M0's measurements touched.

### Changed — extracted reusable packages into separate `aikit` module (ADR-034)

- **New module [`github.com/townsendmerino/aikit`](https://github.com/townsendmerino/aikit) at v0.1.0** (now pinned at `v0.1.1`). ken's reusable algorithm packages — `topk`, `ann`, `bm25`, `embed`, `coderank` (renamed `encoder`), and `chunk` (+ `regex` / `markdown` / `treesitter`) — moved out of `internal/` (and out of public `chunk/`) into a second module that any project can import. ken now consumes them via `require github.com/townsendmerino/aikit`. Closes the "reusable by another project" path that `internal/` foreclosed. See [ADR-034](docs/internal/DECISIONS.md#adr-034-extract-reusable-algorithm-packages-into-a-separate-aikit-module).
- **`coderank` renamed to `encoder`** on the move. The package is a transformer encoder, not a PageRank-style ranker; the old name misled. The rename ripples through error prefixes, the env var (`KEN_MCP_RERANK_QUANT` and friends unchanged — those name the operator-facing knob), `testdata/coderank-model` → `testdata/encoder-model`, scripts (`scripts/pin_coderank.py` → `scripts/pin_encoder.py`, etc.), and ken's `.gitignore`. HuggingFace model name (`nomic-ai/CodeRankEmbed`) and on-disk cache scope key are unchanged.
- **Breaking change for the public `chunk` path**: was `github.com/townsendmerino/ken/chunk` (added in ADR-032 two days prior, never tagged in a release); now `github.com/townsendmerino/aikit/chunk`. GitHub code search returns zero downstream consumers — hard break, no shim.

**Calibration:** numerically bit-identical. `aikit/encoder` golden cosine = 1.000000 preserved on all 18 fixtures. `TestForwardBatch_matchesSingle` exact. `TestMatmulBT_blockedMatchesNaive` exact on all 8 shapes. v0.6.0 binary-size contract still satisfied.

### Changed — slim release binaries via gotreesitter `grammar_subset` (ADR-033)

- **gotreesitter `v0.19.1` → `v0.20.0-rc2`**, and ken's release binaries (`ken`, `ken-mcp`) now build **slim** — embedding only the 17 tree-sitter grammars `chunk/treesitter` actually dispatches (per `kenToTreeSitter`) instead of all 206 — via the `grammar_subset` build tags in `.goreleaser.yml`. **Measured: `ken-mcp` 52.3 → 38.3 MB, `ken` 36.0 → 22.0 MB** (M1 Pro / `CGO_ENABLED=0`). The C-only `ken-demo-postgres` similarly drops ~16 MB of download. Resolves the embed-layer limitation [ADR-023](docs/internal/DECISIONS.md#adr-023) flagged in v0.8.2.
- **Library `go build` / `mcp.Run` is unaffected** — build tags are set by whoever compiles, not by importers; external embedded-corpus authors who don't pass the tags still get all 206 grammars. Slim is opt-in to ken's own release pipeline.
- **Drift guard**: `chunk/treesitter`'s `TestSubsetTagsMatchKenToTreeSitter` asserts the `.goreleaser.yml` subset tag set equals `kenToTreeSitter` (both directions); a CI compile-smoke builds the slim binaries on every PR.

### Changed — public `chunk` package (ADR-032)

- **`internal/chunk` → `chunk` (public)** — and then to `aikit/chunk` two days later under ADR-034. The `Chunker` interface is the **hard, 1.0-committed** seam; concrete chunkers (especially `treesitter`, backed by pre-1.0 `gotreesitter`) are **best-effort**: valid contiguous byte-faithful chunks guaranteed, exact boundaries not (~0.1% wobble under load, [#35](https://github.com/townsendmerino/ken/issues/35)).

### Added — ken-mcp prebuilt-index auto-load (#32, ADR-024 close)

- **`ken-mcp` auto-loads `<repo>/.ken/index.bin`** when present, matching the convention `mcp.Run` already did. Cold start drops from full live walk+chunk+embed to ~1-2 s index hydration. Mode/chunker mismatch is a hard startup failure (exit 1); corrupt / format-version / missing-model fall back to a live build with a stderr warning.
- **Eager startup validation for the default repo** (`KEN_MCP_DEFAULT_REPO`): index loaded + validated at startup so the first query is instant.

### Added — treesitter per-reason fallback counters (#31)

- `chunk/treesitter` reports per-reason fallback counts via `Stats()`; `ken perf index` JSON surface exposes them under `treesitter` when `--chunker=treesitter`. **Observability only**; ADR-010's silent-fallback semantics are preserved (no behavior change, no stderr noise).

### Changed — public API discipline

- **Un-deprecated `search.FromPath` and `repo.Walk`** for 1.0. Both are thin wrappers around the `fs.FS` variants and are useful at ~10 call sites in our test/bench/script code. The deprecation marker was dropped after the 1.0 audit confirmed both signatures stable. Doc-comments now describe them as "1.0-stable" with rationale (string path vs fs.FS choice).
- **Best-effort markers added** to `CloneShallow`, `NormalizeKey`, `ValidateEnum` — useful for custom Cache `Builder` implementations but signature/semantics may evolve. Hard-1.0 surfaces enumerated in [DEVELOPERS.md → Public API surface](docs/DEVELOPERS.md#public-api-surface).
- **Stale doc-comments fixed**: language coverage claims now accurately list ten languages (was "Stage 8 v0 supports Python only"); MCP tool descriptions audit confirmed consistent in voice and accurate against the implementation.

### Other

- **MaxSim probe parked** with a closing memo and reopen-trigger list (`docs/internal/results/stage8-maxsim-probe-parked.md`). Slim N=25 sample shows MaxSim consistently underperforms CLS-pool on CodeRankEmbed's token vectors; the cheap-reuse path for ColBERT is killed.
- **Windows binary deferred until pressure** — pure-Go cross-compile is technically trivial but the support surface (CRLF, path separators, MCP quirks) isn't free; re-opens on real user reports.
- **CI Docker-pulls-Postgres flake documented** with mitigation (`gh run rerun --failed`) and the permanent-fix path (mirror service images to ghcr.io). Deferred until load-bearing.
- **Aikit alignment**: ken's CHANGELOG notes that ken 1.0 requires aikit at a tagged 1.0 (or clearly within a 1.0-RC window) for the stability promises to compose. Coordination point, not a blocker.

## [0.8.8] — 2026-05-27

**DB introspection sample-loop parallelism + treesitter fallback counters + ken-mcp prebuilt-index auto-load.** Not separately changelogged in detail at the time; covered in retrospect under [0.9.0] above (the #31 / #32 / ADR-031 entries). Tag exists at commit 7efdbde with corresponding GitHub release artifacts.

## [0.8.7] — 2026-05-27

**Parallel index build — per-file workers for chunk + embed.** [ADR-030](docs/internal/DECISIONS.md#adr-030-indexing-pipeline-parallelism--phase-a-per-file-workers-for-chunk--embed-v087): hybrid INDEX wall 165.3 s → 45.4 s (3.64× speedup); GC share on hybrid 38% → 8%; bm25 1.15×. N=20 determinism stress confirmed bit-identical (one unique SHA per mode). NDCG@10 exact-match all three modes. Tag exists at commit b3ec110 with corresponding GitHub release artifacts. (Calibration retrospectively documented in `outputs/project-v087.md`-equivalent memory entry; not separately changelogged at the time.)

## [0.8.3] — 2026-05-26

**Cold-start optimization for the v0.6.0 embedded-corpus build pattern.** Narrative: "v0.6.0 shipped embedded corpora; v0.8.3 makes their cold start fast." [ADR-024](docs/internal/DECISIONS.md#adr-024-pre-built-embedded-indices-for-mcprun-v083) closes the optimization gap [ADR-016](docs/internal/DECISIONS.md#adr-016-embedded-corpus-mcp-build-pattern-via-mcprun-library-function) left open. SDK authors using `mcp.Run` can now pre-build their search index at `go generate` / build time and ship it inside their `//go:embed` corpus; `mcp.Run` auto-loads it at startup and skips the per-launch walk + chunk + embed pass. Closes [#10](https://github.com/townsendmerino/ken/issues/10).

The v0.6.0 single-static-binary contract is preserved: pre-built indices live inside the SDK author's `//go:embed corpus`, not as sidecar assets. Lazy fallback on any load failure (corrupt bytes, format-version mismatch, mode/chunker mismatch, missing file) keeps the optimization opt-in to the upside, not opt-in to the failure mode — a stale or corrupt pre-built file produces a slower-but-still-working binary with a stderr warning naming the reason, not a deployment outage.

**Calibration discipline.** Cold-start time is the specific gap closed. This is **NOT** a retrieval-quality improvement, **NOT** a recall improvement, **NOT** a search-ranking change. `docs/BENCH.md`'s hybrid-retrieval recall@10 numbers measure a different system and are unaffected by this work. Same calibration shape as v0.8.1's "Tier-1 SQL chunk fidelity, NOT recall" framing and v0.8.2's "investigation outcome, NOT feature ship" framing, applied here to "cold-start optimization, NOT search-quality change."

### Added (ADR-024; closes #10)

- **`search.BuildAndSerializeIndex(fsys fs.FS, opts BuildOptions) ([]byte, error)`** — library function. Builds the full `*search.Index` from `fsys` and returns the serialized bytes ready to embed via `//go:embed` or write to disk. SDK authors who script the build call this directly; the `ken build-index` subcommand below is a thin operator-facing wrapper around it.
- **`search.LoadSerializedIndex(data []byte, opts LoadOptions) (*Index, error)`** — library function. Reconstructs a fully-usable `*Index` from serialized bytes (verifies header + CRC32, decodes chunks + embedding matrix, calls existing `BuildIndex` to re-tokenize for BM25 + wire up `ann.Flat`). Returns typed errors `ErrCorrupt` / `ErrFormatVersion` / `ErrModeMismatch` / `ErrChunkerMismatch` / `ErrModelRequired` so callers can decide whether to fall back or hard-fail.
- **`search.BuildOptions` + `search.LoadOptions`** — public option structs. `BuildOptions` mirrors `FromFSWithModel`'s argument shape (Mode, Chunker, Model). `LoadOptions.ExpectedMode` / `ExpectedChunker` are sanity checks against the on-disk header; `LoadOptions.Model` is required for semantic / hybrid mode (the loaded `*Index` carries it, so `WithExtraChunks` works on loaded indices the same way it works on freshly-built ones).
- **`ken build-index <corpus_dir> -o <output_path> [--mode ...] [--chunker ...] [--model DIR]`** — new CLI subcommand of the existing `ken` binary. Model resolution priority order matches `ken index` / `ken search`: `--model` flag → `KEN_MODEL_DIR` → `~/.ken/model` → `./testdata/model`. Writes atomically (`<output>.tmp` + `os.Rename`); auto-creates the parent directory (typical case: `.ken/` inside the corpus on first run).
- **`mcp.Options.PrebuiltIndex []byte`** — optional explicit override. When non-nil, `mcp.Run` loads the supplied bytes instead of consulting the corpus FS for the conventional path. For SDK authors using a non-conventional layout (pre-built bytes in a sibling `embed.FS`, downloaded at runtime, etc.).
- **`mcp.Run` convention-over-configuration auto-discovery.** When `Options.PrebuiltIndex` is nil, `mcp.Run` reads `corpus/.ken/index.bin` from the supplied `fs.FS`. SDK authors who follow the convention (`ken build-index ./corpus -o ./corpus/.ken/index.bin` before `go build`) get the cold-start improvement with zero `main.go` changes from v0.6.0.
- **Walker `.ken/` prune.** `internal/repo`'s walker (both `WalkFS` and `Matcher.ShouldIndex`) skips `.ken/` directories analogously to the existing `.git/` prune. Without this, the pre-built index file would be re-chunked into the corpus on the lazy-fallback build path. No env var; convention.
- **Binary format spec.** Custom binary with `"KEN1"` magic + uint32 format-version gate + informational ken-version string + len-prefixed chunks/vecs sections + CRC32 IEEE corruption trailer. Format reference lives at the top of `internal/search/index_serialize.go`. Internal-only — not a public API; ken's own serialization for its own use.
- **11 serialization unit tests** in `internal/search/index_serialize_test.go` covering full roundtrip for BM25 / Semantic / Hybrid modes, each typed error (magic / format-version / mode / chunker / CRC mismatch + missing-model), forward-compat of the ken-version field, and the determinism regression guard (two builds of the same corpus produce byte-identical bytes).
- **5 CLI subcommand tests** in `cmd/ken/build_index_test.go` covering happy path (build + load + search), `.ken/` auto-creation (and double-build to verify the walker prune), missing corpus error, invalid mode error, missing `-o` error.
- **6 `mcp.Run` integration tests** in `mcp/run_prebuilt_test.go` covering the no-prebuilt baseline (silent fallback), valid auto-discovered pre-built (info log + functional index), explicit override via `Options.PrebuiltIndex`, corrupt pre-built (warn + fallback + index still works), mode downgrade interaction, and chunker mismatch.

### Notes (backwards compatibility)

- **`mcp.Run` is byte-identical for v0.6.0 callers who don't opt in.** SDK authors who don't ship a pre-built index see no behavior change — the same v0.6.0 build-from-corpus pass runs. The only addition is a debug-level log entry naming the missing `.ken/index.bin` path (suppressed unless `LogLevel=debug`).
- **`*search.Index` API unchanged.** `Search` / `FindRelated` / `ResolveChunk` / `WithExtraChunks` / `Len` / `Chunks` all behave the same on loaded-from-serialized indices as on freshly-built ones. The model-reference handling threading is internal to the load path.
- **Stdout-cleanliness invariants unchanged.** All seven stdout-clean variants (stock / Postgres / SQLite / MySQL / LISTEN/NOTIFY / reindex_db / MariaDB) remain in the test suite. The stock + SQLite variants run on every checkout's `go test ./cmd/ken-mcp/` and continue to pass byte-identically there. The other five require service containers via the `test-db-integration` job and run CI-only — `KEN_DB_TEST_DSN` / `KEN_DB_MYSQL_TEST_DSN` / `KEN_DB_MARIADB_TEST_DSN` gate them locally, so "byte-identical" applies on the CI runner that actually executes them, not on a local checkout that skips them. `mcp.Run` reads from the supplied `fs.FS`; no new stdout-clean variant is required because no new daemon-path component was added.
- **Existing dep tree unchanged.** Custom binary serialization uses `encoding/binary`, `hash/crc32`, and the existing `io/fs` plumbing. No new third-party deps.
- **v0.6.0 single-static-binary contract preserved.** Pre-built indices live inside the SDK author's `//go:embed corpus`, not as sidecar assets. The `cmd/ken-mcp-docs` worked example continues to be a single 74 MB binary.

### Calibration amendment (post-v0.8.3 audit; supersedes the v0.8.2 entry below)

A post-v0.8.3 re-measurement against `gotreesitter` v0.18.0 (cross-checked against v0.19.1) found that the v0.8.2 stale-claim entry below got one figure wrong. **The v0.8.2 line "DESIGN.md §1's '19 MB' grammar-bundle size updated to '~26 MB'" conflated two distinct quantities.** The actual figures, with units of measurement made explicit:

- **On-disk grammar bundle: ~19 MB** (20,011,313 bytes; 206 `*.bin` files in `gotreesitter/grammars/grammar_blobs/`). Stable across v0.18.0 and v0.19.1 — did NOT grow from ~19 MB to ~26 MB despite the grammar count growth from 17 to ~206.
- **Linked-binary cost when treesitter is imported: ~26 MB** (`cmd/ken-mcp` darwin/arm64: 55,712,704 B with the blank import vs 28,726,752 B without — delta 26,985,952 B). Includes the embed payload + parser runtime + symbol bookkeeping.

v0.8.2's amendment merged both into one number. The v0.8.3 sweep corrected the three in-code comments (`cmd/ken-mcp/main.go`, `cmd/ken-mcp-docs/main.go`, `internal/search/index.go`), DESIGN.md §1, and added the [calibration-amendment block to ADR-023](docs/internal/DECISIONS.md#calibration-amendment-post-v083-audit). This CHANGELOG note completes the sweep by amending the v0.8.2 entry (the original source of the conflation) without overwriting its body — same amend-don't-overwrite discipline that v0.8.2 itself applied to v0.6.0.

**Canonical figures going forward**: ~19 MB on-disk grammar bundle, ~26 MB binary cost when treesitter is imported. See ADR-023's calibration amendment for the full audit trail.

## [0.8.2] — 2026-05-25

**Investigation outcome release.** v0.8.2 ships no new features. v0.8.x's calibration-release discipline applied to [#16](https://github.com/townsendmerino/ken/issues/16) (selective tree-sitter grammar embedding for smaller binaries): we investigated whether `gotreesitter`'s package shape permits per-language binary-size reduction via source-file build tags, found that the embed layer's monolithic `//go:embed grammar_blobs/*.bin` glob defeats the approach at the v0.18.0 layout, documented the finding candidly, named the specific upstream change that would unblock the feature, and closed #16 as wontfix-without-upstream-cooperation. The 74 MB `cmd/ken-mcp-docs` binary measured in [ADR-016](docs/internal/DECISIONS.md#adr-016-embedded-corpus-mcp-build-pattern-via-mcprun-library-function) stays 74 MB after v0.8.2.

This release is the kind of outcome v0.8.x's calibration framing makes legitimate: when an investigation closes a door, ship the candid answer instead of pretending the work is more than it is. Same calibration discipline v0.8.1 Part C applied to Tier-1 SQL chunk fidelity vs retrieval recall, and v0.8.1 Part B applied to chunk-rendering consistency vs search-ranking improvement, now applied to "the answer is no, here's why, here's what would change it."

### Documented (ADR-023; closes #16)

- **`gotreesitter` v0.18.0 package-shape investigation finding** ([ADR-023](docs/internal/DECISIONS.md#adr-023-gotreesitter-grammar_subset-machinery--binary-size-reduction-outcome-v082-investigation-outcome)). Registration layer is per-language-gateable via the existing `grammar_subset` + `grammar_subset_<lang>` tag pair (cooperative). Embed layer is monolithic via a single `//go:embed grammar_blobs/*.bin` glob in `blob_source_embedded.go` (uncooperative — the per-language source split needed to make build-tag gating actually shrink the binary does not exist upstream at v0.18.0). The `grammar_blobs_external` runtime-load tag exists but breaks ken's single-static-binary value proposition by requiring operators to ship grammar blobs as sidecar assets. ADR-023 documents the finding + the concrete upstream-PR proposal that would change the answer (split `blob_source_embedded.go` into per-language source files, each with `//go:embed grammar_blobs/<lang>.bin` + `//go:build !grammar_blobs_external && grammar_subset_<lang>`).
- **[ADR-016](docs/internal/DECISIONS.md#adr-016-embedded-corpus-mcp-build-pattern-via-mcprun-library-function) amended** with the v0.8.2 source-tag-layer finding — the original linker-DCE rejection of per-language tree-sitter sub-packages stands as written for v0.5.0; the amendment adds the parallel rejection at the source-file-build-tag layer under the same alternative. Both layers fail for the same fundamental reason at the current `gotreesitter` layout: the `embed.FS` payload is shared, so neither package-import-level nor source-file-tag-level mechanisms can drop unreferenced grammar bytes.
- **Vendor + patch stop-gap documented as available, not pursued.** ADR-023's alternatives section names the maintenance-cost analysis (one-patch maintenance vs ongoing upstream-tracking against an actively-developed dependency) for when (if) size pain becomes acute enough to justify a vendor fork. The trigger is concrete: an SDK author or operator filing an issue with measured size pain from a use case that needs the treesitter chunker AND a smaller binary AND cannot use sidecar assets.

### Documented (stale-claim correction)

- **[`docs/DESIGN.md`](docs/DESIGN.md) §2 / Option A** previously claimed `gotreesitter`'s `grammar_blobs_external` build tag is "used by `ken-mcp` releases — see §8." Audit confirmed `grammar_blobs_external` is not referenced in `.goreleaser.yml`, `.github/workflows/`, or any build script, and ADR-016's alternatives section already rejected the tag for breaking the single-static-binary contract. The DESIGN.md claim was stale aspirational text from earlier in the project's life that survived ADR-016's settlement. v0.8.2 corrects it to "available upstream but NOT used by ken's releases" with a cross-reference to ADR-023.
- **DESIGN.md §1's "19 MB" `gotreesitter/grammars` bundle size** updated to "~26 MB" to reflect `gotreesitter` v0.18.0's growth from 17 to ~206 grammars between v0.6.0 (ADR-016's original measurement) and v0.8.2 (Phase 1's measurement). The chunker-registration refactor that keeps the bundle out of `cmd/ken-mcp-docs` continues to work as documented; only the bundle's absolute size has grown.
- **README "Choosing a chunker"** gets a tight cross-reference to ADR-023 so readers curious why grammars are linked into every build land on the investigation outcome.

### Notes (framing discipline)

- **No new features.** ken's binary size is unchanged. Tree-sitter chunker behavior is unchanged. The `--chunker=treesitter` flag continues to opt operators into tree-sitter parsing; the default regex chunker continues to be the lighter-weight path. No env vars, no flags, no test surface, no exposed API surface changes.
- **v0.8.2 is what shipping an investigation outcome looks like.** When the Phase 1 investigation closed the door, ken's release process named the door (this CHANGELOG, ADR-023), named the specific change that would open it (the upstream embed-split PR proposal in ADR-023's alternatives), and closed the issue candidly (#16 wontfix-without-upstream-cooperation, with the proposal as the closing comment's reopening trigger). Future investigation-outcome releases follow this shape: name the actual gap, name the upstream / external trigger that would change the answer, document the stop-gap that's available if pain becomes acute, close the issue with the trigger as the reopening condition.
- **#16 closes with a concrete reopening trigger.** If the upstream `gotreesitter` PR proposed in ADR-023's alternatives lands (whether sent by ken's team or anyone else), ken can ship build-tag-gated grammars in a future v0.8.x+ release without forking. The closing comment on #16 names the specific upstream change so the path is unambiguous; the issue's reopening trigger is "upstream merged the embed-split," not "we should look at this again someday."

### Notes (backwards compatibility)

- **No code changes.** No new dependencies; no new env vars; no new build tags consumed by ken's own build; no test invariants regressed. `go build`, `go test`, `go vet`, and `gofmt` produce identical output to v0.8.1 modulo the documentation-only diffs in [`docs/internal/DECISIONS.md`](docs/internal/DECISIONS.md), [`docs/DESIGN.md`](docs/DESIGN.md), and [README.md](README.md).
- **Stdout-cleanliness invariants unchanged.** All seven stdout-clean variants (stock / Postgres / SQLite / MySQL / LISTEN/NOTIFY / reindex_db / MariaDB) continue to pass byte-identically to v0.8.1.

## [0.8.1] — 2026-05-25

**The calibration release.** Three Parts that each close a gap between something ken claimed and what ken actually delivered. The through-line is calibration credibility: when a doc, an instruction string, or an ADR says ken does X, ken should *load-bearing-do* X — and when ken can't, the docs should name the gap candidly. v0.8.1 walks three of those gaps and closes them.

- **Part A — Cleanup pass + agent-instruction polish.** ADR-018-era `mcp/server.go` default instructions told agent planners ken is suitable for code search, with a hardcoded "82–91% recall at K=10" line steering them toward grep for exhaustive enumeration. Hardcoded numbers date the planner-visible guidance the moment ken's pipeline improves — an agent reading stale instructions over-defers to grep. Part A replaces the line with qualitative framing ("ken is relevance-optimized; fall back to your native grep / file-search tool for refactors, renames, or any operation that must be exhaustive — grep gives 100% recall on literal matches") and adds a regression-guard test that asserts the banned hardcoded numbers don't sneak back in. Part A also lands two pure refactors (`internal/repo/walk.go` → sibling `ignore.go`; `internal/sql/fold.go` → sibling `migrations.go`) that reduce mental load when reading + give Part C's rename-map work a clean dedicated file to land in.

- **Part B — MariaDB first-class engine** ([ADR-021](docs/internal/DECISIONS.md#adr-021-mariadb-first-class-engine-support-v081-part-b)). [ADR-019](docs/internal/DECISIONS.md#adr-019-mysql-engine--schema-filtering-for-multi-schema-dev-databases) documented MariaDB as "compatible-but-not-CI-tested" in v0.7.2. v0.8.1 Part B makes that load-bearing-tested via a `mariadb:11-jammy` service container in the existing `test-db-integration` job + a divergence audit + targeted normalization of the one substantive INFORMATION_SCHEMA divergence the audit found (integer display widths: MariaDB 11.x still emits the legacy `bigint(20)` / `int(11)` syntax MySQL 8.0 deprecated; ken now strips `(N)` from integer-family types unconditionally so cross-engine chunks are byte-identical). ADR-021 documents the Tier 2 (DEFAULT-expression quote-stripping + function-name normalization) and Tier 3 (view-body parenthesization) divergences as deliberately-non-normalized cosmetic differences — quote-stripping carries mangling risk on escaped values, view bodies need a SQL parser. No operator-visible config changes; `KEN_DB_DSN` continues to route both engines identically.

- **Part C — RENAME COLUMN + RENAME CONSTRAINT folding** ([ADR-022](docs/internal/DECISIONS.md#adr-022-rename-column--rename-constraint-folding-via-eager-application-v081-part-c), closes [#14](https://github.com/townsendmerino/ken/issues/14)). [ADR-018](docs/internal/DECISIONS.md#adr-018-sqlite-engine--migration-history-folding-via-lightweight-alter-replay) listed RENAME as out-of-scope for v0.7.1's Tier-1 migration-folding pass. The BOTH-chunks fallback preserved correctness, but folded chunks showed pre-rename column names while the live database (via Tier 2) had post-rename names — "fold gives current schema shape" wasn't quite true for RENAME-heavy migration histories. v0.8.1 Part C closes that gap via eager application: `applyColumnRename` mutates the in-flight `foldedTable` directly so subsequent ALTERs see the post-rename state, and `renameInFirstParens` rewrites this-table column references inside constraint strings via a word-boundary regex scoped to the first parenthesized group (FK source-side rewritten; FK target-side `REFERENCES other(remote)` left verbatim per the per-table scope ADR-022 documents). 13 new tests cover the chain (A→B→C), the cycle round-trip (A→B→A → A), the rename-then-re-add interaction, drop-then-re-add-then-rename, cross-table FK source-side-rewritten / target-untouched, multi-column constraint participation, the word-boundary regex regression guard, the named-constraint rename, the anonymous-constraint BOTH-chunks fallback, the missing-source BOTH-chunks fallback, the idempotence regression guard, SQLite syntax variant, and the MySQL `CHANGE` BOTH-chunks fallback.

  **Framing discipline (load-bearing for the calibration narrative).** RENAME folding is a **Tier-1 SQL chunk-content fidelity** improvement. It is **NOT** a recall / search-ranking improvement — `docs/BENCH.md`'s hybrid-retrieval recall@10 numbers (82–91%) measure a completely different system. v0.8.1 Part C closes the chunk-content gap; the retrieval-pipeline numbers are unchanged.

**All three Parts shipped on branch `v0.8.1-cleanup`; v0.8.1 ready to tag.**

### Added (Part A: cleanup + instructions polish)

- **`internal/repo/walk.go` → `ignore.go` split.** Pure refactor; gitignore-rule plumbing (rule, gitignore, scopedGitignore, loadGitignoreFS, parseGitignore, pruneScopes, matchScopes, relToScope, collectGitignores, compileRule) moves into a sibling file in the same package. Zero behavior change.
- **`internal/sql/fold.go` → `migrations.go` split.** Pure refactor; migration-directory detection (migrationPatterns, classifyMigrationName, minMigrationFiles, IsMigrationDir) moves into a sibling file. Load-bearing for Part C — the RENAME helpers land in `migrations.go`. Zero behavior change.
- **`mcp/server.go` default instructions polish.** Hardcoded "82–91% recall at K=10" line removed; replaced with qualitative framing that won't date when ken's pipeline improves. The polished text steers agent planners toward grep for refactors / renames / exhaustive operations while keeping ken for conceptual queries + locating definitions + surface explorations.
- **`TestDefaultInstructions_ContainsRecallGuidance`** — sanity test that the polished default-instructions text contains the load-bearing tokens ("ken", "grep", "100% recall", "isn't designed for exhaustive enumeration") AND that the banned hardcoded numbers ("82", "91%", "K=10") are absent. If a future commit reintroduces them, this test catches the regression.

### Added (Part B: MariaDB first-class engine; ADR-021)

- **`mariadb:11-jammy` service container** in the `test-db-integration` job, alongside `postgres:16-alpine` + `mysql:8`. The existing `internal/db/mysql_integration_test.go` suite is parameterized over both engines (5 tests × 2 engines = 10 subtests); same fixture, same assertions, byte-identical chunks across engines.
- **`KEN_DB_MARIADB_TEST_DSN`** — CI / development-only env var for the integration suite to run against a live MariaDB container in parallel with `KEN_DB_MYSQL_TEST_DSN`. End users continue using `KEN_DB_DSN`; no operator-visible config change.
- **`TestBinary_StdoutIsCleanJSONRPC_WithMariaDB`** — seventh sibling of the stdout-cleanliness contract suite (stock / Postgres / SQLite / MySQL / LISTEN/NOTIFY / reindex_db / MariaDB). Spawns the real `ken-mcp` binary via `sdk.CommandTransport`, drives a search call against the live MariaDB service, asserts stdout stays JSON-RPC-clean and stderr proves "Tier 2: indexed" ran.
- **`normalizeMySQLIntType`** — strips legacy `(N)` integer-family display widths (`bigint(20)` → `bigint`, `int(11)` → `int`). Applied unconditionally at three read sites in `mysqlListTablesAndColumns` + `mysqlListRoutines` (column types, function return types, parameter types). Idempotent on MySQL 8.x output; corrective on MariaDB output. Modifiers downstream preserved (`bigint(20) unsigned` → `bigint unsigned`); non-integer families left alone (their `(N)` is semantic — `varchar(255)`, `decimal(10,2)`, etc.).
- **18-case `TestNormalizeMySQLIntType`** pins the regex on every integer family + modifier preservation + non-integer families untouched + idempotence on MySQL 8.x form.

### Added (Part C: RENAME COLUMN + RENAME CONSTRAINT folding; ADR-022; closes #14)

- **`applyColumnRename(t *foldedTable, oldName, newName string) bool`** in `internal/sql/migrations.go`. Mutates `columnDef.name` in place AND rewrites this-table column references inside constraint strings via `renameInFirstParens` (word-boundary regex scoped to the first parenthesized group). Returns false iff source column not found — caller emits the BOTH-chunks fallback.
- **`applyConstraintRename(t *foldedTable, oldName, newName string) bool`** in `internal/sql/migrations.go`. Walks constraint strings, finds one with a leading `CONSTRAINT <name>` prefix matching `oldName`, rewrites name in place. Anonymous constraints (no leading name) return false → BOTH-chunks fallback.
- **`renameInFirstParens(s, oldName, newName string) string`** — replaces word-boundary occurrences of `oldName` with `newName` inside the FIRST parenthesized group of `s`. Nested parens handled via `matchingParen`. `\b` anchors via Go regex; QuoteMeta'd `oldName` so identifiers with regex metachars don't break the replace.
- **New RENAME branch in `applyOneAction`** (`internal/sql/fold.go`). Dispatches to `applyRename` → `applyColumnRename` / `applyConstraintRename`. Handles `RENAME COLUMN old TO new` and `RENAME CONSTRAINT old TO new` (canonical convergent syntax across Postgres, MySQL, SQLite ≥3.25.0, MariaDB). `RENAME TO` (table rename) and MySQL `CHANGE` syntax fall through to BOTH-chunks fallback; ADR-022 documents both as known deferrals.
- **13 new tests in `internal/sql/fold_test.go`** covering all 8 enumerated edge cases from #14 + engine-syntax variants (SQLite, MySQL CHANGE) + the idempotence regression guard. The existing `TestFold15_RenameColumnOutOfScope` is renamed to `TestFold15_RenameColumnFolds` and updated to assert the new "post-rename name shows in folded chunk, no warn" behavior.

### Notes (calibration discipline)

- **Tier-1 SQL chunk fidelity vs retrieval-pipeline recall.** Part C's RENAME folding makes Tier-1 chunks contain post-RENAME column names. It does NOT improve `docs/BENCH.md`'s hybrid-retrieval recall@10 numbers (82–91%) — that's a completely different system measuring a completely different thing. Candid framing: "Tier-1 chunks now reflect post-RENAME schema names; partial fold preserved when RENAME source is missing." This framing discipline is upheld across CHANGELOG / README / ADR / DESIGN.md / commit messages.
- **Part B Tier 2 + Tier 3 deliberately not normalized.** DEFAULT-expression rendering (`'guest'` vs `guest`, `current_timestamp()` vs `CURRENT_TIMESTAMP`) and view-body parenthesization (`on((cond))` vs `on(cond)`) are documented in ADR-021 as known cosmetic differences ken doesn't normalize today. Quote-stripping risks mangling escaped values; view-body parenthesization needs a SQL parser. v0.8.x+ can extend if signal arrives.
- **Cross-table FK target-side column renames remain out of scope** for Part C's per-table rename machinery. ADR-022 documents the rationale (full migration-DAG analysis needed) + the real-world-frequency observation (FK targets are typically primary keys, rarely renamed) that makes this an acceptable v0.8.1 scope ceiling.
- **The probe-and-branch mechanism stays available as future-extension** for Part B-style engine divergences that genuinely need engine-specific code paths. v0.8.1 didn't need it (unconditional normalization was engine-agnostic-safe); future divergences in v0.9.0+ can land it then with ADR-021 as the precedent.

### Notes (backwards compatibility)

- **No new env vars for end users.** `KEN_DB_MARIADB_TEST_DSN` is CI / development-only. The polished default instructions, the integer-width normalization, and the RENAME folding all apply transparently — operators see no required config change.
- **Existing fold behavior unchanged for ADD / DROP / ALTER COLUMN TYPE / ADD / DROP CONSTRAINT.** Only the RENAME branch in `applyOneAction` changes from BOTH-chunks-fallback to fold-eagerly. Operators who relied on the v0.7.1 RENAME-as-per-file-chunk behavior (none expected; the fallback is for failure modes, not success) see the folded chunk now contains the post-rename name; the rename action is no longer emitted as a separate ALTER chunk on the happy path.
- **`KEN_SQL_NO_AUTO_MIGRATIONS=1` continues to fully disable Tier-1 migration folding.** Operators who maintain a canonical `schema/current.sql` and don't want any migration-history-folded chunks (with or without RENAME folding) set this and get v0.7.0 per-file behavior.
- **Stdout-cleanliness invariants unchanged.** All seven variants pass (stock / Postgres / SQLite / MySQL / LISTEN/NOTIFY / reindex_db / MariaDB). The pgx-tracer-must-stay-nil discipline (feedback_pgx_tracer memory) extends identically to the MariaDB code path — same driver as MySQL, same audit applies.

## [0.8.0] — 2026-05-25

The operator-control-loop release. Three features round out the database-integration story started in v0.7.0 — push-based schema change detection, agent-initiated reindex, and DB support in `mcp.Run`. **All three parts shipped; v0.8.0 ready to tag.**

**Engine scope (Part 1):** Postgres only. MySQL and SQLite log debug + no-op; their operators should continue using `KEN_DB_REINDEX_INTERVAL`.

### Added (Part 1: LISTEN/NOTIFY push notifications)

- **Postgres LISTEN/NOTIFY push-based schema change detection** (operator-provided event trigger; ken does NOT modify your database without explicit consent — run the script once). Activate with `KEN_DB_LISTEN=1` after the one-time setup: `ken-mcp print-listen-script | psql $KEN_DB_DSN`. Schema changes now propagate to ken's index within ~100ms instead of waiting for the next `KEN_DB_REINDEX_INTERVAL` tick. Closes Part 1 of [#12](https://github.com/townsendmerino/ken/issues/12). ([ADR-020](docs/internal/DECISIONS.md#adr-020-listennotify-push-based-schema-change-detection-v080-part-1))
- **`KEN_DB_LISTEN`** env var (`1` / `true` / `yes` activates; default off). Validated via the existing `envBool` helper. Non-Postgres DSNs log debug and silently no-op — MySQL and SQLite have no equivalent push mechanism; interval polling continues to work for them.
- **`ken-mcp print-listen-script`** CLI subcommand — emits the SQL setup script to stdout, embedded into the binary via `//go:embed` (so it's versioned with the release). Script installs a single schema-level event trigger (`ken_schema_changed_trigger`) that fires `pg_notify('ken_schema_changed', ...)` on tracked DDL (`CREATE / ALTER / DROP` for `TABLE`, `INDEX`, `VIEW`, `MATERIALIZED VIEW`, `FUNCTION`, `TRIGGER`, `TYPE`). Idempotent (`DROP IF EXISTS` + `CREATE`); safe to re-run.
- **`internal/db.Listener` type** — dedicated `pgx.Conn` separate from the introspection pool (so a long `WaitForNotification` call doesn't tie up the connection introspection needs). Exponential-backoff reconnect (100ms → 30s cap), reset on each successful re-LISTEN. Debounced notification handling (50ms window coalesces bursts into one refresh). Trigger-existence check on every (re)connect; missing trigger logs a clear warn naming the fix command and idles until the next reconnect.
- **`internal/db.ErrListenNotSupported`** — sentinel error returned by `NewListener` for non-Postgres DSNs; `cmd/ken-mcp` distinguishes this from real connection failures (debug-and-skip vs warn-and-retry).
- **`TestBinary_StdoutIsCleanJSONRPC_WithListen`** — fifth stdout-cleanliness variant (sibling of stock / Postgres / SQLite / MySQL). Confirms the listener's dedicated pgx connection doesn't leak to stdout.
- **`TestBinary_PrintListenScript_StdoutIsScript`** — confirms the subcommand short-circuits cleanly before the MCP server starts and emits only the SQL script (no startup chatter, no stderr leakage).
- **`internal/db/listen_integration_test.go`** (dbintegration build tag) — four scenarios against live Postgres: happy path (DDL → notification within ~200ms), debounce (multi-statement transaction → exactly one onNotify call), missing trigger (warn lines + no panic + idle), reconnect (backend killed → exponential backoff → re-LISTEN → fresh DDL observed).
- **CI extension.** The `test-db-integration` job now installs the event trigger via `psql -f` before running Postgres integration tests, and adds a `cmd/ken-mcp stdout audit with LISTEN/NOTIFY` step that pins the fifth stdout-cleanliness variant.

### Notes (Part 1)

- LISTEN/NOTIFY **supplements** `KEN_DB_REINDEX_INTERVAL` rather than replacing it. Both can be active; interval polling continues as defense-in-depth backstop in case the NOTIFY connection drops silently (network partition, brief reconnect window). The `Refresher`'s internal mutex serializes — a NOTIFY arriving mid-tick collapses cleanly.
- **Engine scope: Postgres only.** MySQL has no native push notifications; SQLite is in-process by design. `KEN_DB_LISTEN=1` with a non-Postgres DSN logs debug + no-op, consistent with the v0.7.2 "SQLite ignores schema filtering" pattern.
- **Setup is mandatory.** Without running the script, the listener logs a clear warn (`event trigger "ken_schema_changed_trigger" is not installed. Run: ken-mcp print-listen-script | psql $KEN_DB_DSN`) and idles. `KEN_DB_REINDEX_INTERVAL` continues to work; the listener will catch up on the next reconnect once the operator runs the script.
- **Backwards compatibility:** stock `cmd/ken-mcp` with `KEN_DB_LISTEN` unset behaves byte-identically to v0.7.2. All five stdout-cleanliness variants pass after every commit. Parts 2 and 3 (forthcoming) add additive surface only; no v0.7.x or v0.8.0 Part 1 behavior changes.

**Engine scope (Part 2):** all three engines (Postgres, MySQL, SQLite). The `reindex_db` tool is engine-agnostic — it's a thin wrapper around `Refresher.TryRefresh`. Available whenever `KEN_DB_DSN` is configured.

### Added (Part 2: `reindex_db` MCP tool)

- **`reindex_db` MCP tool** (operator-zero-config; the tool registers automatically when `KEN_DB_DSN` is set). Agents call it to refresh ken's view of the database schema mid-conversation — typically after running a migration through psql, an ORM CLI, or a separate MCP server. Returns `Reindexed in Nms.` on success, `Reindex already in progress; nothing to do.` if another refresh holds the Refresher mutex (interval ticker, SIGHUP, LISTEN/NOTIFY listener, or a prior `reindex_db` call), or `Reindex failed: <err>` on connection / introspection failure. Closes Part 2 of [#12](https://github.com/townsendmerino/ken/issues/12). ([ADR-020 Part 2](docs/internal/DECISIONS.md#part-2-agent-callable-reindex-via-reindex_db-mcp-tool-v080-part-2))
- **`internal/db.Refresher.TryRefresh`** + **`internal/db.ErrReindexInProgress`** sentinel — the fail-fast variant of `Refresh`. Uses `sync.Mutex.TryLock` so a concurrent caller sees the in-flight signal immediately instead of queuing. The existing four trigger sources (startup / `KEN_DB_REINDEX_INTERVAL` ticker / SIGHUP / LISTEN/NOTIFY listener) keep using `Refresh` — their semantics genuinely want to serialize, not skip. `TryRefresh` is specifically the fifth, agent-callable path. `Refresh` and `TryRefresh` share an internal `doRefresh` body so the introspection + swap semantics stay exactly 1:1.
- **`mcp.ReindexFunc` + `mcp.ReindexResult`** — callback shape `NewServer` uses to register `reindex_db`. Returns `ReindexResult{InProgress, Elapsed, Err}`. The result-struct shape (rather than an error sentinel) keeps the `mcp` package free of `internal/db` imports — `cmd/ken-mcp` bridges `db.ErrReindexInProgress` into `ReindexResult{InProgress: true}` via a small closure. The same callback shape will be the seam for Part 3's `mcp.Run` DBSource path.
- **`cmd/ken-mcp` rearrangement.** `wireDBTier2` now runs BEFORE `NewServer` and returns the `*db.Refresher` so the tool can be registered with the configured Reindexer. When `wireDBTier2` returns nil (no DSN, http(s) default repo, connect failure, etc.), `reindexCallback` returns nil too and `NewServer` skips `reindex_db` registration entirely — tools/list stays candid for FS-only deployments.
- **`mcp.ReindexDBArgs`** — argument-free struct (the tool takes no parameters in v0.8.0 by design). Future v0.8.x+ refinements (async return, per-engine selectors, repo selector) can extend this struct without breaking the wire format.
- **5 new unit/tool tests + 2 integration tests + sixth stdout-cleanliness variant.**
  - `TestRefresher_TryRefresh_NoContention` / `_InFlightReturnsError` / `_ReleasesOnError` (internal/db unit tests, no DB needed — use an empty SQLite temp file).
  - `TestReindexDBTool_Registered` / `_NoDB` / `_Success` / `_InProgress` / `_Error` (mcp package tool tests with caller-supplied `ReindexFunc`).
  - `TestReindexDB_IntegrationE2E` + `TestReindexDB_IntegrationInProgress` (live Postgres via `dbintegration` build tag — CREATE → reindex → assert chunk present, then ALTER → reindex → assert new column present; in-flight test fires a concurrent TryRefresh against a slow Refresh).
  - `TestBinary_StdoutIsCleanJSONRPC_WithReindexDB` (sixth sibling of the stdout-cleanliness suite — drives a `reindex_db` tool call through `sdk.CommandTransport` to catch any tool-registration-related stdout leak the existing five tests miss).

### Notes (Part 2)

- **Fail-fast on contention, not queueing.** A concurrent `reindex_db` call during an in-flight refresh (interval tick, LISTEN burst, SIGHUP, prior tool call) returns `Reindex already in progress; nothing to do.` immediately — the agent decides whether to retry, back off, or proceed with stale data. No time-based cooldown env vars; the natural cost of one in-flight refresh IS the rate limit. See ADR-020 Part 2 for the alternatives rejected (cooldown / queue / async-return / per-tool-disable env var / auto-call-from-search heuristic).
- **No new env vars.** The tool is registered whenever `KEN_DB_DSN` is set; not registered otherwise. Operators who want to disable the tool unset `KEN_DB_DSN` (no DB tier at all) or run a separate ken-mcp process for agents that need reindex separate from agents that shouldn't have it.
- **Five trigger sources now converge on `Refresher`.** Startup (once via `wireDBTier2`), `KEN_DB_REINDEX_INTERVAL` ticker, SIGHUP, LISTEN/NOTIFY listener (Part 1), and `reindex_db` tool. The first four call `Refresh(ctx)` (blocking on mutex); the fifth calls `TryRefresh(ctx)` (mutex.TryLock; returns `ErrReindexInProgress` on contention). Internal serialization is unchanged from v0.7.0.
- **`mcp.Run` does not yet support live DB.** Embedded-corpus binaries built via `mcp.Run` (v0.6.0) get no `reindex_db` tool — Part 3 of v0.8.0 lifts this by adding `mcp.Options.DBSource`.
- **Backwards compatibility:** stock `cmd/ken-mcp` with `KEN_DB_DSN` unset behaves byte-identically to v0.7.2 + v0.8.0 Part 1. `reindex_db` simply isn't in the tools list. All six stdout-cleanliness variants pass.

**Engine scope (Part 3):** SDK authors using `mcp.Run` (the v0.6.0 embedded-corpus entrypoint). All three engines (Postgres, MySQL, SQLite) supported via the same `Config.DSN` scheme routing as `cmd/ken-mcp`.

### Added (Part 3: opt-in `mcp/db` package for SDK authors)

- **`mcp/db` opt-in package** — SDK authors using `mcp.Run` can now wire Tier 2 DB support via `mcpdb.Setup(ctx, mcpdb.Config{DSN: ..., EnableListen: true, ReindexInterval: 5 * time.Minute, ...})`, which returns a `*mcpdb.Refresher` (satisfies the new `mcp.DBIntegration` interface) to pass as `opts.DB`. Activates schema introspection + LISTEN/NOTIFY (Part 1) + interval reindex + `reindex_db` MCP tool (Part 2) **AND chunk integration into the embedded search results** — DB chunks become searchable in the next `search`/`find_related` call after a successful refresh. **v0.6.0 binary-size contract preserved** — SDK authors who don't import `mcp/db` get a binary identical in dep tree to v0.7.2's `mcp.Run` use case. DB driver tree (pgx + sqlite + mysql + internal/db) is opt-in by import. Closes Part 3 of [#12](https://github.com/townsendmerino/ken/issues/12). ([ADR-020 Part 3](docs/internal/DECISIONS.md#part-3-opt-in-mcpdb-package-preserving-v060-binary-size-contract-v080-part-3))
- **`mcp.DBIntegration` interface** — the new public seam that bundles tool invocation (`TryRefresh`) and chunk integration (`Start(ctx, onExtras)`) into one interface. `*mcpdb.Refresher` implements it; mock impls in tests. Replaces Part 2's `mcp.ReindexFunc` (unreleased-branch API churn: ReindexFunc shipped to branch `v0.8.0-listen` but not to tagged main).
- **`mcp.Options.DB DBIntegration` + `mcp.Config.DB DBIntegration`** — replace Part 2's `Reindex ReindexFunc` field on both embedded-corpus (`mcp.Run`) and cache-backed (`mcp.NewServer`) paths. Conditional `reindex_db` tool registration switches from "Reindex != nil" to "DB != nil"; same wire behavior.
- **`*search.Index.WithExtraChunks([]chunk.Chunk) *Index`** — the new primitive that powers `mcp.Run`'s chunk integration. Returns a freshly-built immutable Index containing original ∪ extras chunks; receiver is unchanged. `*Index` now retains a vecs `[][]float32` field alongside the existing `model *embed.StaticModel` so the rebuild path can re-embed extras under hybrid/semantic mode without re-encoding the original corpus. `WatchedIndex.SetExtraChunks` (cmd/ken-mcp's fsnotify-rooted in-place mutation path) is unaffected — the asymmetry (`Set` on `WatchedIndex`, `With` on `Index`) reflects the different mutation models.
- **`internal/db.SetupTier2`** — pure-Tier-2-mechanics lifecycle orchestration extracted into `internal/db`. Both `cmd/ken-mcp`'s `wireDBTier2` (env-var-driven CLI wiring) and `mcp/db.Setup` (config-struct-driven SDK author wiring) now share one implementation: same initial IndexSchema + Refresher + interval-ticker + LISTEN/NOTIFY listener lifecycle, different swap-target wiring. CLI-specific concerns (env vars, SIGHUP, WatchedIndex pre-warm) stay in `cmd/ken-mcp`; SDK-specific concerns (Config validation, log-only swap target) stay in `mcp/db`. One implementation, two surfaces.
- **`mcpdb.ListenNotifyScript`** — re-export of `internal/db.ListenNotifyScript` (the embedded SQL setup script for v0.8.0 Part 1 LISTEN/NOTIFY) so SDK authors building their own CLI can expose a `print-listen-script` subcommand without depending on `internal/db` directly.
- **Binary-size invariant tests** — `TestBinary_MCPPackageStaysDBFree` shells out to `go list -deps` and asserts the `mcp` package's transitive import set is free of pgx / modernc.org/sqlite / go-sql-driver/mysql / `internal/db`. Sibling test `TestBinary_MCPDBPackageBringsExpectedDeps` confirms the opt-in `mcp/db` package does bring those deps in. The pair enforces the v0.6.0 contract at CI time — a future commit accidentally adding a DB import to `mcp/` fails CI before merging.
- **9 new unit/integration tests across `internal/db`, `mcp/db`, and `mcp`:**
  - `internal/db/setup_test.go` (6 tests) — `SetupTier2` happy path, DSN-required, onSwap-required, IndexSchema-failure-returns-error, non-Postgres-with-enableListen-no-ops, interval-goroutine-exits-on-ctx-cancel.
  - `mcp/db/setup_test.go` (7 tests) — empty-DSN-nil-nil-nil, invalid-DSN-errors, happy path with v0.9.0 deferral log, non-Postgres-with-EnableListen, both-schema-lists-allow-list-wins, ListenNotifyScript re-export consistency, cleanup-exits-on-ctx-cancel.
  - `mcp/db/run_integration_test.go` (2 tests) — full SDK-author binary path via `sdk.CommandTransport`: with DSN → 3 tools + reindex_db round-trip; without DSN → 2 tools.
  - `mcp/binary_contract_test.go` (2 tests) — the v0.6.0 contract guards.

### Notes (Part 3)

- **Chunk integration is now end-to-end.** `mcp/db.Setup` runs introspection on each refresh (initial introspection on `Refresher.Start`, then interval ticks, LISTEN/NOTIFY pushes, and agent-callable `reindex_db` invocations). The chunks captured land in `mcp.Run`'s embedded `*search.Index` via the new `*search.Index.WithExtraChunks` rebuild path; `mcp.Run` holds an `atomic.Pointer[search.Index]` so search handlers see the latest snapshot on their next `.Load()`. An agent calling `reindex_db` and then `search` in the same conversation sees the post-introspection schema in the search results. (v0.8.0 Part 3's initial ship deferred this to v0.9.0; the addendum closed the gap before v0.8.0 tagged.)
- **v0.6.0 binary-size contract preserved.** SDK authors building docs-only embedded-corpus binaries continue to get the v0.6.0 small-binary dep posture — `mcp` package's import set is unchanged across v0.6.0 → v0.8.0. The contract is enforced by the `TestBinary_MCPPackageStaysDBFree` test (`go list -deps` grep on the `mcp` package's transitive set); a future commit accidentally adding a DB import to `mcp/` fails CI before merging.
- **All three v0.8.0 parts converge on one implementation.** The same `Refresher` + `TryRefresh` + `reindex_db` tool + LISTEN/NOTIFY path serves both `cmd/ken-mcp` (env-var-driven) and `mcp.Run` SDK authors (config-struct-driven). The `internal/db.SetupTier2` extraction makes the convergence load-bearing: one source of truth for the Tier-2 lifecycle, two thin wrappers (`cmd/ken-mcp/wireDBTier2` and `mcp/db.Setup`) for the surface-specific concerns.
- **`cmd/ken-mcp` refactored to use `SetupTier2`.** The `wireDBTier2` function shrunk by ~50 lines as the interval-ticker + listener wiring moved into `SetupTier2`. SIGHUP wiring stays in `cmd/ken-mcp` (it's a CLI concern, not an SDK concern).
- **Backwards compatibility:** stock `cmd/ken-mcp` behaves byte-identically to v0.8.0 Part 2 — same env vars, same log lines (the refactor preserved the `Tier 2: indexed N DB chunks into %q` line by composing it via the caller's `onSwap` wrapper). `mcp.Run` with `opts.DB == nil` (the v0.6.0 → v0.7.2 default) behaves byte-identically to v0.7.2's `mcp.Run` — same two tools (search + find_related), same dep tree. All seven stdout-cleanliness variants pass (the six from Parts 1 + 2, plus the new `mcp/db` integration binary tests which implicitly audit stdout via the JSON-RPC round-trip).

## [0.7.2] — 2026-05-25

The "complete the v0.7.x Tier-2 polish" release. MySQL engine + `KEN_DB_SCHEMAS` / `KEN_DB_EXCLUDE_SCHEMAS` schema filtering, paired in one ship because both are Tier-2 ergonomic improvements that close out the engine-completion track started in v0.7.0. After v0.7.2 the v0.7.x track is done: Postgres + SQLite + MySQL all supported, schema filtering available for the engines that need it, migration folding for Tier 1. v0.8.0 becomes the next-features release (LISTEN/NOTIFY + agent `reindex_db` tool + `mcp.Run` DB support) without engine-completion overhang.

- **Added: MySQL engine in Tier 2.** New file `internal/db/mysql.go` (sibling to `introspect.go` / `sqlite.go`). Pure Go via `github.com/go-sql-driver/mysql` — no cgo, single static binary preserved. Engine routing inside `internal/db.IndexSchema` dispatches on the DSN scheme (or the `@tcp(` / `@unix(` substring for the native go-sql-driver form). Three accepted DSN forms:
  - URL: `KEN_DB_DSN=mysql://user:pass@host:3306/db?parseTime=true`
  - native TCP: `KEN_DB_DSN=user:pass@tcp(host:3306)/db?parseTime=true`
  - native Unix socket: `KEN_DB_DSN=user:pass@unix(/var/run/mysqld/mysqld.sock)/db`

  Compatible with MySQL 5.7+, MySQL 8.x, and MariaDB 10.x+ (MariaDB documented compatible, not first-class CI-tested). `parseTime=true` is force-set internally so DATE/DATETIME/TIMESTAMP columns render cleanly in row samples; VARCHAR / CHAR / TEXT cells (which the driver returns as `[]byte` by default, unlike pgx) are converted to strings at the scan boundary. Same chunk shape as Postgres + SQLite; same `Refresher` / `SetExtraChunks` / SIGHUP machinery. Closes the engine half of [#11](https://github.com/townsendmerino/ken/issues/11). ([ADR-019](docs/internal/DECISIONS.md#adr-019-mysql-engine--schema-filtering-for-multi-schema-dev-databases))
- **Added: `KEN_DB_SCHEMAS` allow-list + `KEN_DB_EXCLUDE_SCHEMAS` deny-list.** Comma-separated schema names for Postgres + MySQL filtering. Default exclusions (`pg_catalog`, `information_schema`, `mysql`, `performance_schema`, `sys`) always apply; user's deny-list extends, doesn't replace. Both env vars set → stderr warn and allow-list wins; deny-list ignored. SQLite ignores the env vars with a debug-level log (single-schema engine). The canonical filter source is `internal/db.filterSchema`, applied per-row in each engine's introspection path. Closes the filtering half of [#11](https://github.com/townsendmerino/ken/issues/11).
- **Added: `db.Options.IncludeSchemas` + `db.Options.ExcludeSchemas`.** Library-level threading for the new env vars. Empty defaults; behavior matches v0.7.1 byte-for-byte when both empty.
- **Added: `envCommaList` helper** in `cmd/ken-mcp/env.go`. Whitespace-trimming around comma-separated env values. Used by `KEN_DB_SCHEMAS` + `KEN_DB_EXCLUDE_SCHEMAS`; would extend cleanly to any future comma-list env var.
- **Added: `TestBinary_StdoutIsCleanJSONRPC_WithMySQL`** confirms the MySQL code path keeps stdout clean for the JSON-RPC contract. Third sibling of the Postgres + SQLite variants (4 total stdout-cleanliness tests after v0.7.2). Skipped when `KEN_DB_MYSQL_TEST_DSN` is unset; CI sets it via the `mysql:8` service container.
- **Added: CI's `test-db-integration` job extended with a `mysql:8` service container** alongside the existing `postgres:16-alpine`. The job runs all three engines' integration suites (`dbintegration` build tag); SQLite still needs no container. Renamed to `ubuntu / DB integration (Postgres + SQLite + MySQL)`.
- **Changed: `envDSN` accepted-scheme allow-list.** Now `postgres://`, `postgresql://`, `sqlite://`, `sqlite3://`, `mysql://`, plus the native MySQL `user:pass@tcp(...)/db` or `user:pass@unix(/sock)/db` form (detected by `@tcp(` / `@unix(` substring on a string without a `://` prefix). Other inputs log the existing warn-and-fallback message and disable Tier 2.
- **Changed: `internal/db.IndexSchema`'s engine-dispatch helper.** New `dsnEngine(dsn)` returns `"postgres"` / `"sqlite"` / `"mysql"` / `""` — handles both URL-scheme dispatch (v0.7.1's `schemeOf` shape) AND the native-form substring detection introduced for MySQL. `schemeOf` retained for diagnostic logging on the unknown-engine error path.
- **Note: Default-exclusion schemas are inviolable in BOTH directions.** `KEN_DB_EXCLUDE_SCHEMAS=public` does NOT remove `pg_catalog` from the always-excluded list (deny-list extends, doesn't replace); `KEN_DB_SCHEMAS=pg_catalog` does NOT add `pg_catalog` back to the index (allow-list filter runs after default exclusions). Same for `mysql`, `information_schema`, `performance_schema`, `sys`. Operators who genuinely need to index system schemas should not point ken at the DB.
- **Note: SQLite Tier 2 + Postgres Tier 2 + Tier 1 migration folding (v0.7.1) are byte-identical when the new env vars are unset.** Stock `cmd/ken-mcp` with no DB env vars behaves byte-identically to v0.7.1.
- **Note: `mcp.Run` (v0.6.0 embedded-corpus library API) is unaffected.** No new `mcp.Options` fields. Live DB support there remains v0.8.0+.
- **Note: Wildcards in schema filtering (e.g. `tenant_*`) are deferred.** Multi-tenant SaaS operators can fall back to explicit `KEN_DB_SCHEMAS=tenant_001,tenant_002,...` until field signal calls for wildcard syntax. See ADR-019's alternatives audit for the rationale.

### New dependencies

- **`github.com/go-sql-driver/mysql` v1.10.0** — standard pure-Go MySQL driver (no cgo). Package-level logger writes to stderr by audit (`log.New(os.Stderr, "[mysql] ", ...)`); no protocol logging to stdout. Audited via `TestBinary_StdoutIsCleanJSONRPC_WithMySQL`. The pgx-tracer-must-stay-nil discipline extends identically: any future wiring of `mysql.SetLogger` routes through `Options.LogWriter` (stderr), never stdout.

Backwards compatibility: stock `cmd/ken-mcp` with no DB env vars behaves byte-identically to v0.7.1. All four `TestBinary_StdoutIsCleanJSONRPC*` variants (stock, Postgres, SQLite, MySQL) pass after every commit. The `envDSN` allow-list extension is additive — every v0.7.1 valid DSN continues to parse.

## [0.7.1] — 2026-05-25

The "make SQLite-based dev workflows great" release. SQLite support in Tier 2 + migration-history folding in Tier 1, paired in one ship because the migration-driven workflows on SQLite are exactly where the v0.7.0 per-file chunk explosion hurt most.

- **Added: SQLite engine in Tier 2.** New file `internal/db/sqlite.go` (sibling to `introspect.go`). Pure Go via `modernc.org/sqlite` — no cgo, single static binary preserved. Engine routing inside `internal/db.IndexSchema` dispatches on the DSN scheme. `KEN_DB_DSN=sqlite:///abs/path.db` or `KEN_DB_DSN=sqlite://./rel/path.db` (relative to `KEN_MCP_DEFAULT_REPO`) activates introspection. Both `sqlite://` and `sqlite3://` schemes accepted. Same chunk shape as Postgres; same `Refresher` / `SetExtraChunks` / SIGHUP machinery. Closes the engine half of [#9](https://github.com/townsendmerino/ken/issues/9). ([ADR-018](docs/internal/DECISIONS.md#adr-018-sqlite-engine--migration-history-folding-via-lightweight-alter-replay))
- **Added: Tier-1 migration-history folding.** New `internal/sql.FoldMigrations` + `internal/sql.IsMigrationDir`. When `internal/search`'s walker detects a directory of numbered `.sql` files (Goose / dbmate / Rails-4 `\d+_*.sql`, Flyway `V\d+__*.sql`, Rails-5 / Alembic `\d{14}_*.sql`), it folds CREATE TABLE + later ALTER TABLE statements into a single "current state" chunk per table. Covers `ADD COLUMN`, `DROP COLUMN`, `ALTER COLUMN ... TYPE`, `ADD CONSTRAINT`, `DROP CONSTRAINT`. Closes the folding half of [#9](https://github.com/townsendmerino/ken/issues/9).
- **Added: `KEN_SQL_NO_AUTO_MIGRATIONS`** env var (`1` / `true` / `yes` to disable). Restores v0.7.0 per-file behavior for operators who maintain a canonical `schema/current.sql` and don't want migration history surfaced separately. Default: folding enabled.
- **Added: `search.FSOptions` + `search.FromFSWithOptions` + `search.NewWatchedIndexWithOptions`.** Threading point for the migration-folding opt-out plus a logger writer for fold-skip diagnostics. The zero value matches the v0.7.0 default exactly, so existing `FromFS` / `FromPath` / `NewWatchedIndex` callers (including all the bench harnesses and CLI sub-commands) get folding transparently without source changes.
- **Added: `TestBinary_StdoutIsCleanJSONRPC_WithSQLite`** confirms the SQLite code path keeps stdout clean for the JSON-RPC contract. Sibling of v0.7.0's `_WithDB`; runs in the default `go test ./...` (no service container, fixture .db materialized at test runtime).
- **Added: CI matrix.** The `test-db-integration` job now runs SQLite tests alongside Postgres (same `dbintegration` build tag, no new service container needed). Renamed to `ubuntu / DB integration (Postgres + SQLite)`.
- **Changed: `envDSN` accepted-scheme allow-list.** Now `postgres://`, `postgresql://`, `sqlite://`, `sqlite3://`. Other schemes log the existing warn-and-fallback message and disable Tier 2. Pattern extends cleanly for MySQL in v0.7.2.
- **Changed: `db.Options` gains `DefaultRepoPath`.** Used by the SQLite engine to anchor relative DSN paths (`sqlite://./dev.db` → join(defaultRepo, "dev.db")). Postgres ignores it.
- **Note: Partial-fold failures emit BOTH chunks.** When an ALTER can't be applied cleanly (unknown column, type conflict, missing CREATE TABLE for the referenced ALTER), ken keeps the original per-file ALTER chunk in the output AND emits a folded chunk for what could be resolved. Net: the agent sees the union; never less than v0.7.0.
- **Note: `mcp.Run` (v0.6.0 embedded-corpus library API) is unaffected.** No DB code added. Tier 1's migration folding DOES benefit `mcp.Run` if embedded `.sql` files happen to be in a migration directory — filesystem-based, not DB-based.

### New dependencies

- **`modernc.org/sqlite` v1.50.1** — pure-Go SQLite driver (cgo-free, transpiled from C). Default behavior is silent — no protocol logging to stdout. Audited via `TestBinary_StdoutIsCleanJSONRPC_WithSQLite`.

Backwards compatibility: stock `cmd/ken-mcp` with no DB env vars and no migration directories behaves byte-identically to v0.7.0. `TestBinary_StdoutIsCleanJSONRPC` (Postgres + the v0.7.0 stock variant) continues to pass.

## [0.7.0] — 2026-05-25

The database-schema indexing release. Two tiers, both shipping together:

1. **Tier 1 — Static SQL parsing.** ken now parses `.sql` files in the
   corpus (`CREATE TABLE` / `INDEX` / `VIEW`, `ALTER TABLE`) and emits
   one denormalized "for retrieval" chunk per database object. Activates
   automatically when `.sql` files are present. No opt-in, no new env
   var; the structural chunks are additive to the regular file
   chunking, so existing BM25 hits on raw SQL still work.
2. **Tier 2 — Live Postgres introspection.** When `KEN_DB_DSN` is set,
   ken introspects via `information_schema` / `pg_catalog` and emits
   one chunk per table / view / index / function. Every chunk carries
   a freshness header (`-- indexed at <UTC> from postgres@<host>`); no
   credentials in chunk text. Postgres only for v0.7.0; MySQL +
   SQLite are planned. Closes [#8](https://github.com/townsendmerino/ken/issues/8).

Design rationale, alternatives considered (column-exclusion DSL,
per-call introspection, LISTEN/NOTIFY, agent-triggerable reindex tool),
and the PII stance are in
[ADR-017](docs/internal/DECISIONS.md#adr-017-database-schema-indexing--two-tier-static-sql--live-postgres-with-documented-pii-stance).

### Added

- **`internal/sql` package** — pure-Go parser for the DDL subset above.
  Statement splitter is aware of line/block/nested comments,
  single/double quotes, Postgres dollar-quoting (`$$ ... $$` and
  `$tag$ ... $tag$`), and paren depth. Wired into `internal/search`'s
  chunk dispatch so the build-once path (`FromFS`) and the watch path
  (`WatchedIndex.appendFile`) both emit structural SQL chunks for
  `.sql` files. 14 unit-test scenarios pin every shape including
  malformed statements, dollar-quoting, multi-comma column lists, and
  empty/DML-only files. Exports `IsSQLFile(path) bool` and
  `ParseFile(path, content, logger) ([]chunk.Chunk, error)`.

- **`internal/db` package** — Postgres introspection via
  `github.com/jackc/pgx/v5`. `IndexSchema(ctx, opts) ([]chunk.Chunk, error)`
  is the build-once entry; `Refresher` (with `Run(ctx)` periodic + `Refresh(ctx)`
  manual) orchestrates the three reindex layers. Internal serialization
  via mutex makes concurrent triggers safe to spam. Chunk emission
  shares the denormalized "for retrieval" shape with Tier 1 (header
  line + `TABLE name` + columns + indexes + `FK referenced by:` reverse
  navigation + optional sample rows). Three integration tests gated
  by build tag `dbintegration` and `KEN_DB_TEST_DSN` env var.

- **`WatchedIndex.SetExtraChunks(chunks)`** in `internal/search` — the
  composition seam Tier 2 uses to inject DB chunks into the published
  Index without disturbing the FS chunks the fsnotify watch path
  manages. The published snapshot is always FS-chunks ∪ extras; both
  sources update it via the same ADR-012 atomic-swap path. Calling
  with `nil` clears the extras ("DB unreachable, keep serving FS").

- **`KEN_DB_DSN`** env var — Postgres connection string. Empty (default)
  keeps Tier 2 off. Format must be parseable URL (`postgres://` or
  `postgresql://`). Invalid scheme / missing host / unparseable form
  logs a stderr warning and disables Tier 2 rather than crashing.

- **`KEN_DB_SAMPLE_ROWS`** env var — rows-per-table to sample (default
  0 = schema only). When > 0, ken pulls N rows per table deterministically
  (`ORDER BY` first PK column; fallback `ORDER BY 1`) and appends them
  to the table's chunk. Long cells truncated at 80 chars with `…`.

  > Intended for development databases. Do not point this at production
  > data — sample rows are sent to the agent as part of search results
  > and thus to your LLM provider. See the README and ADR-017 for the
  > PII stance.

- **`KEN_DB_REINDEX_INTERVAL`** env var — Go duration string (e.g.
  `5m`, `1h`) for periodic DB refresh. Empty/zero (default) means no
  periodic polling — refresh only at startup or via `SIGHUP`. Tick-time
  failures log a warn and don't kill the goroutine.

- **`SIGHUP` handler** in `cmd/ken-mcp` (unix-only; no-op on Windows).
  Each `SIGHUP` triggers `Refresher.Refresh`, which rebuilds the DB
  chunks and atomically swaps them in. Standard `migrate-up` ergonomics:
  ```
  migrate-up:
      psql -f migrations/$$NEXT.sql
      kill -HUP $$(pgrep ken-mcp)
  ```

- **New env helpers** in `cmd/ken-mcp/env.go`: `envDuration` (parses Go
  duration strings) and `envDSN` (validates `postgres://` URL form
  without logging the raw DSN). Both follow the existing ADR-009
  warn-and-fallback pattern; 17 new env-helper subtests pin the
  behavior.

- **CI Postgres service container** — a new `test-db-integration` job
  on `ubuntu-latest` spins up `postgres:16-alpine` and runs the
  dbintegration tests plus `TestBinary_StdoutIsCleanJSONRPC_WithDB`
  against it. macos-latest runs the default `go test ./...` which
  skips the dbintegration tests cleanly via the build tag.

### Changed

- **`internal/search/index.go`** and **`internal/search/watch.go`** now
  route every `.sql` file through `sql.ParseFile` in addition to the
  configured chunker via the new `chunkOneFile` helper. The structural
  chunks join the index alongside the line-chunked file bytes; both
  forms are queryable.

- **`internal/search/WatchedIndex`** gains an `extraChunks` slot
  alongside `chunks` for orchestrator-injected non-FS chunks. The
  published Index is built from `chunks ∪ extraChunks` on every flush;
  `compactCorpus` only touches `chunks` so DB extras survive
  fsnotify-driven snapshot republishes.

- **`cmd/ken-mcp` startup** gains the conditional `wireDBTier2` block.
  Behavior with no `KEN_DB_DSN` set is byte-identical to v0.6.0; the
  existing `TestBinary_StdoutIsCleanJSONRPC` test confirms this and a
  new `TestBinary_StdoutIsCleanJSONRPC_WithDB` test confirms the full
  Tier-2 code path (DSN parse → connect → IndexSchema → SetExtraChunks
  → Refresher → SIGHUP handler) doesn't leak anything to stdout when
  enabled.

### Dependencies

- **`github.com/jackc/pgx/v5` v5.9.2** — pure-Go Postgres driver. Default
  `Tracer` is nil; no protocol logging to stdout.

### Notes

- **`mcp.Run` (v0.6.0 embedded-corpus library API) is unaffected.** DB
  support there is planned for v0.8.0+ via `mcp.Options.DBSource` or
  similar; no `mcp.Options` changes in v0.7.0. Tier 1's static SQL
  parsing DOES benefit `mcp.Run` because it lives at the
  `internal/search` layer — filesystem-based, not DB-based.
- **PII stance is documentation + sane defaults.** Schema-only is the
  default. The opt-in sampling env var is unambiguous. Freshness
  metadata in every chunk surfaces provenance. No engineered redaction
  controls — operators who need those should not point ken at the DB.
- **DB chunks attach to the default repo only.** `KEN_DB_DSN` requires
  `KEN_MCP_DEFAULT_REPO` (and that the default repo is a local path,
  not an http(s) URL). When unset, Tier 2 logs a warn and stays off.
- **Migration-history folding is out of scope** for v0.7.0. CREATE
  TABLE + later ALTER TABLE statements across files emit separate
  chunks; agents see the union of historical state. Documented in
  ADR-017 alternatives as a future refinement.

## [0.6.0] — 2026-05-24

The embedded-corpus release. The library form of ken-mcp lands: SDK
authors can `//go:embed` their docs + the Model2Vec model and ship a
single static MCP server binary with high-quality local retrieval, no
backend, no per-query network egress, and structural agent sandboxing
(no path resolution → no path-traversal escape). Closes
[#7](https://github.com/townsendmerino/ken/issues/7); design rationale
in [ADR-016](docs/internal/DECISIONS.md#adr-016-embedded-corpus-mcp-build-pattern-via-mcprun-library-function).

The stock `cmd/ken-mcp` binary is **unchanged**: same env vars, same
tool surface, same watch mode, same multi-repo path/URL resolution.
v0.6.0 is purely additive — the new pattern coexists with the existing one
rather than replacing it.

### Added

- **`github.com/townsendmerino/ken/mcp.Run(ctx, fsys, opts) error`** —
  public library API for the embedded-corpus build pattern. Serves
  `search` and `find_related` over a single fixed `fs.FS` corpus,
  blocking until ctx is canceled or the client closes the transport.
  Tool wire format and arg schemas are identical to `cmd/ken-mcp`'s,
  so agents trained against semble's or ken's MCP server work
  unchanged. `Options.ModelFS` lets the Model2Vec snapshot live in an
  `fs.FS` (typically `//go:embed model/*`) rather than on disk;
  `Options.ModelDir` is the path-based alternative. Typoed enum
  values (`Mode`, `ChunkerName`, `LogLevel`) log a stderr warning and
  fall back to documented defaults — same ADR-009 contract `cmd/ken-mcp`
  uses for env vars.
- **`cmd/ken-mcp-docs`** — worked example: a 20-line `main.go` baking
  ken's own `docs/*.md` and the Model2Vec model into a single static
  74 MB binary. Builds via `scripts/build-docs-mcp.sh` (which stages
  the model + docs into the package's directory then runs `go build
  -tags=embed_corpus`). Gated by the `embed_corpus` build tag so a
  fresh clone — where the embed dirs don't yet exist — still builds
  cleanly via `go build ./...`.
- **`internal/chunk/markdown` chunker** — heading-aware boundaries
  (ATX + setext), atomic fenced-code / tables / lists, frontmatter
  handling (YAML `---` and TOML `+++`), byte-fidelity preserved.
  Registers as `"markdown"` in the chunker registry. Auto-falls back
  to the line chunker for non-markdown files in mixed-content corpora.
  No new third-party deps — handwritten pure-Go scanner.
- **`embed.LoadFromFS(fs.FS, dir) (*StaticModel, error)`** — canonical
  entry point for loading a Model2Vec snapshot from any `fs.FS`. Same
  for the helpers it composes: `LoadTokenizerFromFS` and
  `OpenSafetensorsFromFS`. The disk-path counterparts (`Load`,
  `LoadTokenizer`, `OpenSafetensors`) become thin wrappers — `Load`
  is now formally deprecated, the others remain useful for callers
  reading individual files.
- **`internal/search.FromFSWithModel(fsys, mode, chunkerName, model)`** —
  index-build entry point that takes a pre-loaded model (rather than
  resolving a `modelDir` internally). Used by `mcp.Run` so the model
  can come from `Options.ModelFS` instead of a path.
- **`mcp.Logger`, `mcp.LogLevel`, `mcp.ParseLogLevel`, `mcp.LogLevelNames`,
  `mcp.ValidateEnum`** — the leveled logger and validation helper
  moved out of `cmd/ken-mcp` into the `mcp` package so both the
  Cache-backed server and `mcp.Run` share one logger type. Stdout is
  never written from any of these — the JSON-RPC contract is enforced.

### Changed

- **Side-effect chunker imports moved to binaries.** Previously
  `internal/search/index.go` blank-imported both `regex` and
  `treesitter`, which meant any program transitively importing
  `search` pulled in `gotreesitter/grammars` and its 19 MB
  `//go:embed grammar_blobs/*.bin` payload — the Go linker cannot
  dead-code-eliminate `embed.FS` contents. `internal/search` now only
  blank-imports `regex` (the universal default); `cmd/ken` and
  `cmd/ken-mcp` add `treesitter` and `markdown` explicitly. The stock
  binaries' chunker availability is unchanged. `cmd/ken-mcp-docs`
  imports only `markdown`, which is how the 19 MB grammar bundle
  stays out of it.
- **`cmd/ken-mcp` uses `mcp.Logger`** instead of its old internal
  `leveledLogger`. Visible log format is unchanged. `env.go`'s
  `envEnum` is now a thin wrapper around `mcp.ValidateEnum` so the
  validation message format stays consistent between env-var and
  Options-field validation.

### Deprecated

- **`embed.Load(modelDir)`** — use `LoadFromFS(os.DirFS(modelDir), ".")`
  instead. The wrapper still works; will be removed in a future minor
  release (pre-1.0 semver permits this).

### Binary sizes (built 2026-05-24, darwin/arm64)

| Binary | Size | Notes |
|---|---|---|
| `bin/ken` | 36 MB | CLI; includes all chunkers |
| `bin/ken-mcp` | 42 MB | Stock MCP server; includes all chunkers + 19 MB grammar bundle |
| `bin/ken-mcp-docs` | 74 MB | Demo embedded-corpus server; no grammar bundle but +62 MB embedded model + 144 KB embedded docs |

## [0.5.0] — 2026-05-25

The library-API + monorepo-correctness release. Two changes bundled
into one tag:

1. **`fs.FS` is the canonical walker/indexer surface** — ken can now
   index any `fs.FS` (`embed.FS`, `fstest.MapFS`, tarball-backed, git
   tree object, in-memory snapshot) — not just a directory on disk.
   Unlocks agent sandboxing (`ken-mcp` over a chroot-y `fs.FS` view,
   no syscall-level escape) and offline analysis (index a tarball
   without unpacking). Prompted by an r/golang commenter on the v0.4
   release post; tracked in [#6](https://github.com/townsendmerino/ken/issues/6).

2. **Nested `.gitignore` support** — the walker now reads `.gitignore`
   files in every directory, not just the root, matching git's
   behavior. Field-driven: a gobe monorepo user reported `node_modules/`
   polluting their results because their exclusion was in per-package
   `.gitignore` files. Tracked in [#5](https://github.com/townsendmerino/ken/issues/5).

(Date is a placeholder — set on tag day.)

### Added

- **`repo.WalkFS(fs.FS, Options)` and `search.FromFS(fs.FS, Mode, …)`** —
  the canonical filesystem surface as of this release. Either one
  accepts any `fs.FS` implementation. Parity tests (`Walk` vs `WalkFS`,
  `FromPath` vs `FromFS`) pin that the `os.DirFS`-wrapped behavior
  matches the historical real-FS implementation byte-for-byte. Zero
  new deps; `fs` and `testing/fstest` are stdlib. Closes [#6](https://github.com/townsendmerino/ken/issues/6).

- **Nested `.gitignore` support.** The walker now respects `.gitignore`
  files in every directory, not just the root, matching git's behavior:
  outer scopes evaluate first, inner scopes last, last-match-wins
  across the union; inner scopes can both add new ignores and
  re-include via `!pattern`. Implemented as a per-directory scope
  stack on top of the existing handwritten rule engine — no new
  dependency, no swap to `github.com/sabhiram/go-gitignore` (kept as
  a documented future option for edge-case pathspec parity inside the
  rule engine itself; see [ADR-015](docs/internal/DECISIONS.md#adr-015-nested-gitignore-support-via-scope-stack-on-existing-rule-engine)).
  `Matcher` (the watch-path seam) gains the same nested awareness via
  a one-shot tree walk at construction. Closes [#5](https://github.com/townsendmerino/ken/issues/5).

### Deprecated

- **`repo.Walk(opts)` and `search.FromPath(root, …)`** are now thin
  one-line wrappers around their `FS` siblings (`WalkFS(os.DirFS(opts.Root), opts)` /
  `FromFS(os.DirFS(root), …)`). They remain functional and tested but
  are marked `// Deprecated:` in source; removal is scheduled for a
  future minor release. Pre-1.0 semver permits this.

### Fixed

- **`Matcher.ShouldIndex` now performs an ancestor walk** so directory-prune
  rules (like `build/`) correctly exclude files inside them. Surfaced while
  wiring nested `.gitignore` through the watch path: `WalkFS` had always
  gotten this right via `fs.SkipDir`, but `Matcher` (used by `--watch`)
  answered paths directly with no walk, so a `build/` rule was silently
  failing to exclude `build/x.txt` when queried. Anyone running
  `ken index --watch` against a repo with dir-only ignore rules may have
  been bitten by this without noticing — the watcher would re-add files
  inside ignored directories on every event.

### Note

- **`--watch` (fsnotify) remains real-FS-only by construction**, so
  `fs.FS`-backed indexes are build-once. fsnotify itself doesn't
  abstract over `fs.FS` (the kernel APIs it wraps are real-FS-only),
  and neither sandboxing nor offline analysis needs incremental
  reindex. Same goes for `repo.Matcher` (used only by the watch path).
- **`ken-mcp` env-var config stays path-based for v0.5.0.** An
  MCP-side `fs.FS` integration (sandboxed-FS-only mode, exposed via
  new config) is a future change tracked separately.
- **`.gitignore` freshness during watch.** `Matcher` collects every
  `.gitignore` once at construction. Files added, modified, or removed
  after the watcher starts are NOT picked up — a full re-index
  (restart `ken index`) is required. Tracked for a future release.

See [ADR-014](docs/internal/DECISIONS.md#adr-014-fsfs-as-canonical-walkerindexer-surface)
and [ADR-015](docs/internal/DECISIONS.md#adr-015-nested-gitignore-support-via-scope-stack-on-existing-rule-engine)
for the alternatives considered and the full consequences lists.

## [0.4.0] — 2026-05-21

The release that closes the gap between ken's pure-Go claim and its
actual end-user experience. A user can now `go install` ken, run
`ken download-model`, and reach hybrid retrieval without ever
touching a Python interpreter — the "single static binary"
positioning is finally 100% true end-to-end, not 80%-with-Python-
bootstrap. Agent-side routing also gets candid: the MCP tool
instructions now name the recall/token tradeoff explicitly so AI
agents know to fall back to grep for exhaustive enumeration. Plus
incremental-indexing memory hygiene (tombstone compaction) and the
disciplined close of ADR-013 after the validation precondition
caught a misread of the CSN-Python benchmark.

### Added

- **`ken download-model`** — pure-Go fetch of the three Model2Vec files
  (`model.safetensors`, `tokenizer.json`, `config.json`) directly from
  HuggingFace's CDN. Closes the gap between ken's "single static binary"
  claim and the previous Quickstart's `huggingface-cli` dependency.
  Defaults to `minishlab/potion-code-16M` into `~/.ken/model`; pass
  `--model ORG/NAME` / `--to DIR` to override; `--force` re-downloads
  files already on disk. Public models only — gated/private models
  still need `huggingface-cli`. Atomic-rename writes so a cancelled
  download leaves no partial files.

### Changed

- **Model directory resolution.** The CLI now searches a priority list
  for the Model2Vec snapshot — `--model <DIR>` → `$KEN_MODEL_DIR` →
  `~/.ken/model` (canonical end-user location) → `./testdata/model`
  (repo-developer fallback) — instead of defaulting to a single
  repo-relative `testdata/model` path. A user who `go install`ed ken
  and ran `ken download-model` now gets working hybrid/semantic search
  out of the box; repo developers can either follow the same public
  convention or pass `--model testdata/model` for local-only iteration.
  The "model not found" error continues to point at whichever path
  was tried and includes the exact `ken download-model --to <path>`
  command to resolve it.

- **ken-mcp tool instructions surface the recall/token tradeoff.** The
  `Instructions` string every MCP agent reads on startup gained a
  sentence directing exhaustive-enumeration tasks (every callsite,
  pre-rename audits) at grep instead of ken — ken caps at ~82–91%
  recall at K=10 and isn't built for that. Mirrors the "candid
  tradeoff" framing already in `README.md`, grounded in the
  token-budget bench's measured ceilings. Closes the gap where agents
  were told "prefer ken over grep" without naming the exception.

- **Tombstone compaction.** Watched indexes now drop tombstoned chunks
  during every debounced snapshot rebuild instead of accumulating
  them. Memory plateaus at live-chunk working-set size; multi-day
  agent sessions on actively-edited corpora no longer grow unbounded.
  No user-visible behavior change; query results, `ResolveChunk`, and
  `FindRelated` are unchanged. The `OnFlush` message format gains an
  optional `(compacted N tombstones)` suffix that's emitted only when
  N > 0, so pure-write flushes keep the v0.3.0 format. Closes the
  v0.3.x compaction trigger named in
  [`docs/internal/DECISIONS.md` ADR-012](docs/internal/DECISIONS.md#adr-012-incremental-indexing-via-fsnotify--atomic-snapshot-swap).

### Documentation

- ADR-013 closed as **Deprecated** (Proposed → Deprecated). Prompt 22's
  precondition inspection of the CoIR-CSN-Python dataset revealed the
  motivating empirical anchor was misread: CSN queries are full Python
  function sources, not English docstrings; documents are docstrings
  extracted from those same functions, so BM25's win on this benchmark
  is a substring-leak artifact of dataset reframing, not a query-class
  signal an α-routing lever could exploit. `docs/BENCH.md`,
  `docs/DESIGN.md`, `docs/internal/DECISIONS.md`, and `README.md` corrected
  correspondingly. The CSN-Python NDCG and token-budget numbers
  themselves are unchanged; only the causal explanation shifts. See
  [`docs/internal/DECISIONS.md` ADR-013](docs/internal/DECISIONS.md#adr-013-corpus-adaptive-α--adding-a-third-query-class-branch).

## [0.3.0] — 2026-05-21

Two stories: incremental indexing, and the first measurement of ken's
agent-input-cost claim. `ken-mcp` now watches the indexed repo and
re-publishes a snapshot 2s after any edit, so an agent editing files
mid-session sees its own edits without a restart; `ken index` defaults
to the same watch mode. Separately, a new token-budget benchmark
quantifies how many agent-input tokens ken needs to recall the target
chunk vs the grep+Read baseline — the headline ratios are in the
README; methodology and per-query-class numbers are in
[`docs/BENCH.md`](docs/BENCH.md#token-budget-recall--agent-side-efficiency).

### Added

- **Incremental indexing.** `WatchedIndex`
  ([`internal/search/watch.go`](internal/search/watch.go)) wraps the
  immutable `Index` with an fsnotify watcher, a 2s edit-burst debounce,
  and an `atomic.Pointer[Index]` snapshot swap. Reader path is one
  atomic load per query and never blocks; deletes are tombstones (no
  compaction in v0.3, monotonic-growth is bounded by edit volume).
  Design rationale in [`docs/internal/DECISIONS.md` ADR-012](docs/internal/DECISIONS.md#adr-012-incremental-indexing-via-fsnotify--atomic-snapshot-swap).
- `ken index --watch` / `--no-watch` flags. `--watch` is the default in
  v0.3+; `--no-watch` restores the v0.2 build-once-and-exit behavior for
  batch / CI / huge-corpus scenarios.
- `ken-mcp` always watches the indexed repo; cache entries refresh on
  file change. No env var to disable in v0.3.
- `WatchedIndex.SetOnFlush(func(msg string))` — per-flush callback so
  `ken index --watch` can emit interactive "re-indexed N files" lines
  on stderr without `internal/search` taking a dependency on a logger.
- **External-reference NDCG benchmark** on
  [CoIR-CSN-Python](https://github.com/CoIR-team/coir). 1000-query
  subsample, regex chunker: BM25 0.8743 / hybrid 0.7839 / semantic
  0.7405. Independent of semble's bench; published code-IR baselines
  give readers a comparable anchor.
  [`docs/BENCH.md`](docs/BENCH.md#external-benchmark--coir-csn-python).
- **Token-budget recall benchmark** (`bench/tokens/`, build tag
  `bench`). First measurement of agent-input token cost at fixed
  recall@10 vs a grep+Read baseline. cl100k_base tokenization via
  `pkoukk/tiktoken-go` as a universal LLM-input-cost proxy. The
  `bench` tag keeps the tiktoken-go dep out of released binaries.
  [`docs/BENCH.md`](docs/BENCH.md#token-budget-recall--agent-side-efficiency).
- `mcp.FormatResults` exported so the token-budget bench measures
  tokens against the same wire format ken-mcp emits, not a separate
  formatter.

### Changed

- README opening reframed: the two-axis value claim (runtime properties
  + measured agent-input efficiency) replaces the previous "runtime
  properties, not retrieval quality" framing now that the
  token-budget bench quantifies the agent-side win.
- [`internal/ann/flat.go`](internal/ann/flat.go) package comment
  updated to reflect the atomic-snapshot pattern (Flat stays immutable;
  new Flats are built per snapshot under v0.3 incremental indexing)
  instead of the previous "would require a lock" caveat.

### Fixed

- `THIRD_PARTY_LICENSES.md` regenerated to include `fsnotify v1.10.1`
  (BSD-3-Clause, new v0.3 dep) and `gotreesitter v0.18.0` (MIT, v0.2
  dep that was previously missing). Attribution chain now matches the
  binaries actually shipped.
- Doc-currency sweep ahead of the tag: `KEN_MCP_CHUNKER` enum in
  `docs/DESIGN.md` now correctly lists `regex/treesitter/line` (was
  `regex/line`); incremental-indexing subsection re-tensed to past
  with ADR-012 cross-reference; `internal/search/watch.go` added to
  the project layout; Sources updated (wazero relabeled "superseded by
  gotreesitter per ADR-010").
- `CLAUDE.md` parity-harness claim updated: the 11,447-input
  `transformers.AutoTokenizer` parity test is done with zero drift;
  `CLAUDE.md` previously said it was "still owed."

### Dependencies

- Added: `github.com/fsnotify/fsnotify v1.10.1` (runtime, BSD-3-Clause).
- Added: `github.com/pkoukk/tiktoken-go` (bench-only, MIT).

## [0.2.0] — 2026-05-20

Tree-sitter chunker lands (opt-in), the BM25 tokenizer is rewritten as
a verbatim port of semble's `tokens.py`, and every `KEN_MCP_*` env var
is validated at startup instead of silently falling through. The
chunker default stays `regex` — the per-language NDCG swap between
regex and tree-sitter is within bench noise overall, with wins on
Kotlin/Zig/TypeScript/Java/PHP and losses on Python/C/Rust/Lua/Scala.

### Added

- **Tree-sitter chunker** via [`gotreesitter`](https://github.com/odvcencio/gotreesitter)
  ([`internal/chunk/treesitter/`](internal/chunk/treesitter/)), opt-in
  via `--chunker=treesitter` or `KEN_MCP_CHUNKER=treesitter`. Runs cAST
  split-then-merge from [arXiv 2506.15655](https://arxiv.org/html/2506.15655).
  206 grammars embedded. [`docs/internal/DECISIONS.md` ADR-010](docs/internal/DECISIONS.md#adr-010-pure-go-tree-sitter-via-gotreesitter).
- "Choosing a chunker" subsection in the README — per-language
  recommendation table based on the full 63-repo bench.
- "How this was built" notice on the README — frames the human/AI
  division of labor candidly up-front so readers aren't left guessing.
- "Tuning ken's routing for your repo" README subsection — guidance
  for agents on when to prefer ken vs grep.
- 11,447-input tokenizer parity harness (`scripts/parity_dump.py` +
  `internal/embed/parity_test.go` under `-tags=parity`). Zero drift
  across normalize / pre_tokenize / wordpiece / other on first run;
  surfaced and fixed three real tokenizer bugs the 18-case golden
  fixture had missed.
- `KEN_MCP_*` env-var validation: every typoed enum / non-integer /
  bad path now logs a stderr warning and falls back to the documented
  default, replacing the silent-fallthrough mode where `Atoi("of")`
  returned 0 and disabled the cache. [`docs/internal/DECISIONS.md` ADR-009](docs/internal/DECISIONS.md#adr-009-env-var-validation-instead-of-silent-fallthrough).
- `regen_golden.sh` — idempotent helper that bootstraps `.venv/`,
  pip-installs the Python reference deps, regenerates the embedding
  golden fixture, prints a sanity summary.
- Dependabot config covering Go modules and GitHub Actions.

### Changed

- **BM25 tokenizer** rewritten as a verbatim port of semble's
  `tokens.py` — snake-case compound preservation, ASCII-only run
  extraction matching `_TOKEN_RE`, compound-first emission order.
  Moved hybrid NDCG +0.002 and BM25-raw +0.002 on semble's bench.
  [`docs/internal/DECISIONS.md` ADR-008](docs/internal/DECISIONS.md#adr-008-bm25-tokenizer-as-verbatim-port-of-sembles-tokenspy).
- C# and bash grammars in the tree-sitter chunker route through the
  line chunker (C# OOMs on real-world files at ~1.7 GB RSS; bash is
  pathologically slow on real bash-it content). Auto-fallback;
  documented in the README "Choosing a chunker" notes.

### Decided (no code change)

- **Default chunker stays `regex` in v0.2.0**; tree-sitter is opt-in.
  Net NDCG difference is within bench noise (0.838 vs 0.842, Δ −0.004);
  per-language wins on Kotlin/Zig/TypeScript/Java/PHP, losses on
  Python/C/Rust/Lua/Scala. [`docs/internal/DECISIONS.md` ADR-011](docs/internal/DECISIONS.md#adr-011-default-chunker-stays-regex-in-v020-treesitter-is-opt-in).

### Dependencies

- Added: `github.com/odvcencio/gotreesitter v0.18.0` (MIT).

## [0.1.0] — 2026-05-19

Initial public release. End-to-end pure-Go, no-cgo port of semble's
hybrid code-retrieval pipeline — walk → chunk → BM25 + Model2Vec
semantic → α-weighted RRF fusion → rerank → penalties — with an MCP
server speaking the same `search` / `find_related` schema and wire
format as semble's, so existing semble-trained agents work unchanged.

### Added

- Pure-Go, no-cgo port of semble's hybrid retrieval pipeline. Single
  static binary; `GOOS`/`GOARCH` cross-compiles for free.
  [`docs/internal/DECISIONS.md` ADR-001](docs/internal/DECISIONS.md#adr-001-pure-go-no-cgo).
- [`internal/repo/walk.go`](internal/repo/walk.go) — gitignore-respecting
  filesystem walk (common-subset matcher), with binary-file (NUL sniff)
  and oversized-file skips.
- [`internal/chunk/`](internal/chunk/) — `Chunker` interface (registry
  via `database/sql`-style blank imports to avoid an import cycle).
  Line chunker (50-line / 5-overlap) and per-language regex chunkers
  for Python / Go / TypeScript / Java / Rust (JavaScript routes through
  TypeScript). [`docs/internal/DECISIONS.md` ADR-005](docs/internal/DECISIONS.md#adr-005-regex-chunkers-as-stage-2-default).
- [`internal/bm25/`](internal/bm25/) — Lucene-variant BM25 (`k1=1.5`,
  `b=0.75`, non-negative IDF; ATIRE TF formula — rank-equivalent
  cosmetic divergence vs Lucene). [`docs/internal/DECISIONS.md` ADR-006](docs/internal/DECISIONS.md#adr-006-bm25-formula-choice-lucene-variant).
- [`internal/embed/`](internal/embed/) — Model2Vec inference: hand-rolled
  WordPiece tokenizer ([ADR-003](docs/internal/DECISIONS.md#adr-003-hand-rolled-wordpiece-tokenizer)),
  hand-rolled safetensors mmap reader ([ADR-004](docs/internal/DECISIONS.md#adr-004-hand-rolled-safetensors-reader)),
  three-tensor pooling (`Σ embeddings[mapping[id]]·weights[id] / Σ
  weights[id]`) with float64 accumulators (float32 silently fails ≥1−1e-5
  cosine on longer inputs).
- [`internal/ann/flat.go`](internal/ann/flat.go) — exact brute-force
  cosine retriever over the dense embedding matrix.
- [`internal/search/`](internal/search/) — orchestration: α-weighted
  RRF fusion + file-coherence / definition / embedded-symbol /
  stem-match boosts + three-tier path penalties + file-saturation
  decay. Ported verbatim from semble's `search.py` +
  `ranking/{boosting,penalties,weighting}.py` + `tokens.py`.
  [`docs/internal/DECISIONS.md` ADR-002](docs/internal/DECISIONS.md#adr-002-retrieval-algorithm-verbatim-from-semble).
- [`cmd/ken`](cmd/ken/) — CLI subcommands `index` / `search` / `bench`.
- [`cmd/ken-mcp`](cmd/ken-mcp/) — MCP server speaking JSON-RPC over
  stdio. Two tools (`search`, `find_related`) with arg shapes ported
  verbatim from `/tmp/semble/src/semble/mcp.py`. Same markdown-string
  return format as semble's `_format_results`, so existing
  semble-trained agents work unchanged.
  [`docs/internal/DECISIONS.md` ADR-007](docs/internal/DECISIONS.md#adr-007-mcp-server-as-drop-in-replacement-for-semble).
- Per-process repo→Index cache in [`mcp/`](mcp/) (LRU + singleflight
  dedup); `http(s)://` URLs shallow-clone via `go-git` to
  `$TMPDIR/ken-mcp/<sha256>/`.
- 18-case embedding golden fixture (`testdata/golden.json`, generated
  by `scripts/pin_inference.py`). Asserts ≥1−1e-5 cosine parity against
  `StaticModel.encode()` on non-degenerate inputs; zero-vector
  contract on empty / all-`[UNK]` inputs.
- First NDCG measurement against semble's bench: 0.842 hybrid (gap
  0.012 vs published 0.854), 0.624 BM25-raw, 0.647 semantic-raw
  (within 0.003 of semble's 0.650 — algorithm port validated).
  [`docs/BENCH.md`](docs/BENCH.md#empirical-findings-v010).

### Dependencies (runtime)

- `github.com/go-git/go-git/v5` (Apache-2.0; MCP shallow-clone).
- `github.com/modelcontextprotocol/go-sdk` (Apache-2.0).
- `golang.org/x/sync` (singleflight for the MCP cache).
- `golang.org/x/text` (Unicode normalization for the embed tokenizer).
