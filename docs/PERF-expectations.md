# What ken should feel like

User-facing performance expectations. Concrete numbers per corpus
size + what counts as a regression. Anchored to a specific hardware
profile so "is ken slow?" has a checkable answer.

For the measurement *methodology* — the harness, the workloads, the
benchstat discipline that says when a number is publishable — see
[PERF.md](internal/PERF.md). This doc is the layer above: "if you run ken on
a typical laptop, here's roughly what you should see, and here's
what would be surprising."

## Hardware anchor

Numbers below are measured on **Apple M-series (M1 Pro, 8-core,
arm64 darwin, Go 1.26.3, native build)** unless otherwise noted.

- **x86_64 Linux on equivalent core count:** mostly within ±20%.
  No second-machine confirmation has been published yet (the
  rolling debt from ADR-026/027/028 was retired by stopping rather
  than spent, per ADR-029).
- **Rotational disk:** all bets off. ken's indexing reads every
  file once; if your storage can't keep up with sequential reads
  of your corpus, no in-process optimization recovers that.

## What you should feel

A "is this normal?" cheat sheet. All numbers are M-series M1 Pro
medians.

| Corpus | Files | ken-mcp cold start → first servable query | Warm `search` p50 | Cold rerank (N=50) | Warm rerank cache hit |
|---|---:|---:|---:|---:|---:|
| tiny (test fixture) | <50 | **~130 ms** | 0.27 ms | n/a (no rerank on tiny) | n/a |
| medium (ken itself) | ~250 | **~550 ms** | 0.78 ms | ~7 s | 110 ms |
| large (jekyll-class) | ~750 | **~1.3 s** | 0.92 ms | ~7 s | 110 ms |
| huge (semble bench) | ~80k repos × ~378k chunks | ~45 s (hybrid index) | TBD | not measured at this scale | not measured |

> **aikit v1.4.0 speedup (measured 2026-06-11, M-series).** The bump moved
> the semantic-arm cosine scan (`aikit/ann.Flat.Query`) from a scalar-f64
> loop to a SIMD-f32 dot kernel: **11.7× faster** in isolation (micro-bench
> 2061 µs → 176 µs over 8 000×256). Because the scan is **O(N) in chunks**,
> the win is invisible at the sub-ms small-corpus scales in the table above
> but compounds with corpus size — on laravel-framework (~13 k chunks)
> end-to-end hybrid `search` p50 dropped **4.58 ms → 1.56 ms (−66 %, ≈3×)**,
> allocations unchanged, **recall@10 re-verified identical**. Index time is
> unchanged (the bump didn't touch the index path).
>
> **aikit v1.5.0 — int8 reranker is now the default.** The q8 reranker path
> had an allocation + matmul bug (4.4 GiB scratch + `matmulBTQ8` re-widening
> int8→f32 inside the GEMM) that made it ~5× slower than f32. aikit v1.5.0
> fixes both (pooled scratch + dequant-once-then-SIMD), so on ken's rerank
> path int8 now reaches **f32 latency parity** (50-doc cold: 7.35 s vs 7.75 s,
> arm64) at **~21× less runtime memory** (18 MiB vs 379 MiB) and ¼ the weight
> storage (~140 MB resident vs ~547 MB), cosine 0.997 vs f32 unchanged. So
> `KEN_MCP_RERANK_QUANT` / `--rerank-quant` now default to `int8`; pass `f32`
> for the full-precision path. (This reverses the v1.4.0-era note that int8
> was slower on Apple Silicon — that was the pre-fix aikit q8 path.)

**Cold start is the budget cmd/ken-mcp pays before any tool can
return.** It splits into four pieces — embed model load (~53 ms,
fixed), rerank model load (~491 ms; **lazy as of v0.9.0 / ADR-036
M2**, paid on the first hybrid+rerank query rather than at
startup), `search.FromFS` (linear in chunks), and
`structural.Build` (linear in files, parallel as of v0.9.0 /
ADR-036 M4). Per ADR-036's cumulative numbers: tiny dropped 79 %,
medium 60 %, large 55 % from pre-campaign baselines.

> **Everyday cold (ken-mcp restart, repo unchanged) — M1 snapshots (ADR-039).**
> The cold-start column above is the **first** index of a repo. As of the
> cold-start M1 work, ken-mcp persists the built index to `<repo>/.ken/` and, on
> restart, **loads it + drift-scans** (config-key + per-file mtime/size) instead
> of rebuilding — so an IDE restart on an unchanged repo costs a fraction of that
> first-cold number. Measured on a yii2 PHP corpus (~12 k chunks, M1 Pro, median
> of 3): clean-load **bm25 532 ms vs 1.72 s cold build (3.2×)**, **hybrid 575 ms
> vs 2.40 s (4.2×)**. Editing a handful of files then restarting reconciles only
> those (edit-1-file: bm25 **3.1×**, hybrid **3.3×**); the incremental win grows
> with corpus size (the embedding skip). Only the first index of a repo — or one
> after a mode/chunker/model/enrich change — pays the full cold build.
> `KEN_MCP_SNAPSHOT=0` disables. Local-path repos only.

**Warm search is sub-millisecond by design.** If you see >5 ms p50
on a medium corpus, something is wrong — that's the regression
threshold below.

**Rerank cache hit is 65× faster than rerank cold.** This is
ken-side measured in
[`internal/search/neural_rerank_bench_test.go`](../internal/search/neural_rerank_bench_test.go);
the on-disk cache (ADR-024 / KNRC format) means once the same docs
get scored once, future rerank passes over the same docs are 110 ms
instead of 7 s.

## Indexing throughput

What `ken index <corpus>` should feel like, by mode.

| Corpus | bm25 only | hybrid (M2V semantic) | hybrid+treesitter chunker |
|---|---:|---:|---:|
| medium (~378k chunks) | ~25 s | **~45 s** (post-ADR-030 parallel) | ~37 min — see caveat |
| large (Linux kernel v6.10, 84,892 files / 826k chunks) | **~7.9 min** (6.1 GB peak RSS) | **~8.4 min** (7.0 GB peak RSS) | not recommended at this scale (see caveat) |

**Caveat on the treesitter chunker at scale.** Per ADR-029's
investigation, the gotreesitter arena cost is super-linear — 6.4×
growth in per-chunk allocation from small to medium corpora. On
huge corpora it's tractable but expensive. The regex chunker
remains the default; treesitter is opt-in
(`--chunker=treesitter` / `KEN_MCP_CHUNKER=treesitter`).

**Measured Linux-kernel numbers (2026-07, was extrapolated).** The row
above is now a real measurement, not a guess — the earlier "~5 M
chunks / ~10–30 min" extrapolation was well off (the regex chunker
yields **826k** chunks over the whole tree, not 5 M). Full-tree pass,
`linux v6.10`, on the reference box:

| mode | index | search p50 | search p95 | peak RSS |
|---|---:|---:|---:|---:|
| bm25 | 471.9 s | 5.84 ms | 9.25 ms | 6.14 GB |
| hybrid | 501.9 s | 65.7 ms | 134.2 ms | 7.00 GB |

Two headline findings: (1) **whole-kernel hybrid fits in 7 GB** — only
0.86 GB of vectors over bm25 (~1 KB/chunk), so the embedded in-process
demo does *not* balloon on a 16 GB machine; (2) hybrid search p50 is
**linear in chunk count** (~0.08 ms per 1k chunks, holding across
12k→826k chunks) — the O(N) `aikit.ann.Flat` brute-force cosine scan,
still interactive at 66 ms/query but now the measured empirical case
for the HNSW work on the risk register. bm25 stays sub-10 ms.

Provenance: M1 Pro / 16 GB, `go1.26.5`, aikit v1.11.0,
`CGO_ENABLED=0 -trimpath -ldflags='-s -w'`, `--chunker regex`,
reproduced via [`scripts/kernel_demo_bench.sh`](../scripts/kernel_demo_bench.sh)
(see [`docs/internal/kernel-run-plan.md`](internal/kernel-run-plan.md)).

**Per-file rule of thumb** for cold `structural.Build` (Go on
M-series):

- ~1.4 ms/file on tiny / small Go corpora
- ~2.3 ms/file on medium Go corpora
- ~9.4 ms/file on jekyll-class Ruby corpora (Ruby's gotreesitter
  grammar is heavier than Go's, plus jekyll has more lines per
  file)

If your `structural.Build` is significantly outside that range
for the language mix you're indexing, [ADR-036 M4 (parallel
structural.Build)](internal/DECISIONS.md#adr-036-close-the-startup--query-latency-perf-campaign) may not be active —
check that ken-mcp is reporting `runtime.NumCPU()` workers, not 1.

## Query latency

Warm-query targets (M-series, post-warmup, n=100):

- **p50:** sub-millisecond on every measured corpus (tiny / medium /
  large). The query path is genuinely fast and was never the
  campaign target.
- **p95:** ≤ 3.5 ms on medium; ≤ 1.1 ms on large.
- **p99:** typically a one-tail-event GC pause (~14 ms on medium
  was the worst seen).

Hybrid+rerank latency (the slow path, when the agent calls
`ModeHybridRerank` with N candidates):

- **N=50 cold (first query, no on-disk cache yet):** ~7 s.
- **N=50 warm-cache (cache hit on the same docs):** ~110 ms — 65×
  faster.

If you see warm `search` p50 ≥ 5 ms on a medium corpus, that's a
regression. ken's `search` is designed to be in the sub-ms band on
any laptop-scale corpus; the only knobs that move it materially
are rerank-on (which is its own latency budget per above) and
flat-vs-HNSW ANN (HNSW not shipped; see
[DESIGN.md §10's HNSW row](DESIGN.md#10-risk-register)).

## Memory & binary size

### Index memory composition (K16 harness, measured 2026-10-28)

Measured using `-tags=bench` harness (`internal/search/index_memory_bench_test.go`),
anchored on Apple M-series (darwin/arm64, Go 1.27.3). Every component is verified
as both an exact byte formula from live data structures (Tier 0) and measured heap delta
(`runtime.MemStats.HeapAlloc` after `runtime.GC()`) from building that component alone (Tier 1).

**Synthetic 10k-chunk calibration gate (Tier 0 vs Tier 1 within 5%):**
- Chunk text: Formula 3.62 MB, Measured 3.76 MB (diff: 3.78%)
- BM25: Formula 3.56 MB, Measured 3.58 MB (diff: 0.45%)
- Retained f32 vectors: Formula 10.48 MB, Measured 10.49 MB (diff: 0.06%)
- FlatI8: Formula 2.60 MB, Measured 2.61 MB (diff: 0.21%)
- FlatBinaryI8: Formula 2.92 MB, Measured 2.93 MB (diff: 0.45%)
- Structural index: Formula 304.8 KB, Measured 301.6 KB (diff: 1.04%)

**BM25 postings arena savings (`aikit v1.71.0+` arena vs simulated `v1.70.1` per-term slices):**
The `aikit v1.71.0` postings arena (already present in `ken` via `36575ba`; the `v1.71.0 → v1.74.0` pin bump in `6ff2098` did not modify `bm25`, `ann`, `embed`, or `chunk`) flattened per-term posting slices into a contiguous arena, eliminating per-term slice headers and append growth slack. The table below compares current `bm25.Build` (`FormulaBM25`) against a **simulated** `v1.70.1` layout (`simulateBM25V170` in `internal/search/index_memory_bench_test.go`, modeling per-term slice headers, `append` capacity slack, and term-map overhead rather than building against an `aikit v1.70.1` checkout):

| Corpus | Files | Chunks | BM25 pre-arena (`v1.70.1`, simulated) | BM25 arena (`v1.71.0+` / `v1.74.0`, formula) | BM25 Savings |
|---|---:|---:|---:|---:|---:|
| tack | 303 | 2,003 | 2.87 MB | 2.20 MB | **−23.5%** |
| ken | 465 | 4,276 | 6.11 MB | 4.73 MB | **−22.6%** |
| aikit | 1,104 | 8,582 | 11.84 MB | 9.28 MB | **−21.6%** |
| goinfer | 25,468 | 197,926 | 205.91 MB | 170.96 MB | **−17.0%** (−34.95 MB) |
| all 4 combined | 27,340 | 212,787 | 226.73 MB | 187.17 MB | **−17.4%** (−39.56 MB) |
| Linux kernel (584k) | — | — | *not measured* | *not measured* | *(skipped)* |

**Full component breakdown by corpus (aikit v1.74.0, hybrid mode with Flat):**

| Corpus | Chunks | Chunk Text (formula) | BM25 (formula) | Retained f32 vecs (formula) | FlatI8 (formula) | FlatBinaryI8 (formula) | Structural (formula) | Model2Vec (mmap heap) | Model2Vec (heap load) | Component Sum | Cumulative MaxRSS |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| tack | 2,003 | 2.27 MB | 2.20 MB | 2.00 MB | 0.50 MB | 0.56 MB | 2.15 MB | 3.90 MB | 3.87 MB | 12.51 MB | 606.92 MB |
| ken | 4,276 | 4.68 MB | 4.73 MB | 4.27 MB | 1.06 MB | 1.19 MB | 3.48 MB | 3.90 MB | 3.90 MB | 21.07 MB | 960.17 MB |
| aikit | 8,582 | 10.41 MB | 9.28 MB | 8.58 MB | 2.13 MB | 2.39 MB | 7.01 MB | 3.90 MB | 3.90 MB | 39.18 MB | 1,263.75 MB |
| goinfer | 197,926 | 300.48 MB | 170.96 MB | 197.82 MB | 49.08 MB | 55.12 MB | 107.13 MB | 3.87 MB | 3.90 MB | 780.25 MB | 4,236.20 MB |
| all 4 (1 proc) | 212,787 | 317.84 MB | 187.17 MB | 212.67 MB | 52.77 MB | 59.26 MB | 119.77 MB | 3.90 MB | 15.57 MB | 841.35 MB | 5,622.61 MB |

> **Measurement notes:**
> - **Formula vs measured columns:** On each corpus, `Chunk Text`, `BM25`, `Retained f32 vecs`, `FlatI8`, `FlatBinaryI8`, and `Structural` report the Tier-0 byte formulas (`FormulaChunkText`, `FormulaBM25`, `N × 1,048 B`, `FormulaFlatI8`, `FormulaFlatBinaryI8`, `FormulaStructural`), which are calibrated within 5% against single-component `HeapAlloc` deltas in `TestMemoryCompositionSynthetic` above.
> - **`Cumulative MaxRSS`:** Reported via `syscall.Getrusage(RUSAGE_SELF).Maxrss` inside a single sequential test process (`tack` → `ken` → `aikit` → `goinfer` → `all 4`), so each row reflects the process high-water mark up to that point (including temporary tree-sitter parser arenas during `structural.Build`), not an isolated per-corpus process RSS.
> - **Multi-workspace `MmapModel: true` (`tack` K7):** With `MmapModel: true` (ADR-045), `model.safetensors` (~60 MB) is memory-mapped rather than read onto the Go heap; only the ~3.90 MB tokenizer/mapping metadata lives in `HeapAlloc`, and the OS kernel shares the read-only file-backed physical pages across mappings in the process (OS page-cache sharing is a kernel virtual-memory property, not directly visible in `runtime.MemStats.HeapAlloc`).

### K17: Dropping retained f32 vectors from WatchedIndex (measured 2026-10-28)

Prior to K17, `WatchedIndex` retained `vecs [][]float32` (1,048 B/chunk) so that incremental flushes could append and compact.
When `KEN_ANN=flat-i8` was enabled, the quantized store was added *on top* of `vecs`, causing dense memory to cost 1,308 B/chunk (`1,048 B` retained `f32` + `260 B` `FlatI8`) instead of shrinking (ADR-043 guardrail).

With K17 (ADR-049), `WatchedIndex` holds only the active `denseStore` (`flatStore`, `flatI8Store`, or `flatBinaryI8Store`):
- Incremental appends quantize directly into the dense store; compactions drop rows in place.
- `(*WatchedIndex).SnapshotBytes()` streams rows directly from the active `denseStore` via `WriteRowF32` (exact `f32` rows for `Flat`; dequantized `int8 × scale` rows for `FlatI8`/`FlatBinaryI8`, which re-quantize to the identical `int8` codes and per-row scales within ≤1 ULP on snapshot reload) with **0 `model.Encode` calls** and no duplicate `[][]float32` allocation (`TestK17_SnapshotBytes_NoReEncode`).
- `(*Index).Vecs()` returns the stored `[][]float32` directly under `Flat` and recomputes exact `f32` vectors deterministically on demand from `Chunk.Text` via Model2Vec's bit-identical `f64` accumulation when called on a quantized index (`TestK17_Gate1_RecomputeBitIdentity`).
- Under `KEN_ANN=flat-binary-i8`, `flatBinaryI8Store.Append` and `Compact` retain the initial build's 1-bit centering vector (`pf.center`) so watcher flushes do not repack all `N` existing 1-bit rows; if a corpus shifts heavily across many flushes, 1-bit prefilter candidates can drift slightly relative to a fresh cold build until the next full cold rebuild (and on a snapshot reload, `pf.center` is recomputed from the persisted dequantized `int8 × scale` vectors, so borderline 1-bit codes can also differ slightly from a cold build while remaining bit-identical across subsequent reloads).

**Dense-side resident bytes per chunk on WatchedIndex (formula + Gate 4 `N=10,000` heap verification):**

| Config | Dense Representation | Pre-K17 Bytes/Chunk | Post-K17 Bytes/Chunk | Delta | Goinfer Savings (197,926 chunks, formula) |
|---|---|---:|---:|---:|---:|
| Default (`Flat`) | `ann.Flat` (`[][]float32`) | 1,048 B | 1,048 B | 0 B (0%) | 0 MB (single `[][]float32` in `ann.Flat`) |
| `KEN_ANN=flat-i8` | `ann.FlatI8` (`int8` + `f32` scales) | 1,308 B (`1,309.1 B` heap) | **260 B** (`260.6 B` heap) | **−1,048 B (−80.1%)** | **−207.4 MB** (−197.8 MiB) |
| `KEN_ANN=flat-binary-i8` | `ann.FlatBinaryI8` (1-bit + `int8`) | 1,340 B | **292 B** | **−1,048 B (−78.2%)** | **−207.4 MB** (−197.8 MiB) |

At 584,019-chunk Linux kernel scale, the per-chunk formula projects that selecting `KEN_ANN=flat-i8` on `WatchedIndex` drops dense-store memory from **~763.9 MB to ~151.8 MB** (saving **~612.1 MB** decimal / **~583.8 MiB**; formula projection from `584,019 × 1,308 B` vs `260 B`, not measured in a live kernel run during K16/K17).

**Resident memory at steady state** (after `Build` settles, before
queries):

| Corpus | structural.Index | Full ken-mcp process (approx) |
|---|---:|---:|
| jekyll (Ruby, 167 files) | ~29 MiB HeapAlloc | dominated by gotreesitter parser arenas above this |
| express (JS, 141 files) | ~25 MiB | same caveat |
| ripgrep (Rust, 101 files) | **~309 MiB** | gotreesitter arenas dominate — Rust grammar is heavy |

The structural-call-graph Phase 0 substrate (per-call-site
`CallRef` records, the 2026-06-03 ship) adds ~500 KiB on each
of those — well inside the plan's ≤2× memory envelope. See
[structural-call-graph-plan.md](internal/structural-call-graph-plan.md).

**Full-process RSS scales with indexed corpus size** — the in-RAM index
(chunk text + BM25 postings + per-chunk float32 vectors) plus gotreesitter
parser arenas. On a small–medium code repo that's tens to low-hundreds of
MiB. On a **large or artifact-heavy monorepo it can reach multiple GB**: an
external 2026-07 bench (Denis Trofimov) measured ken-mcp at ~2.1 GB idle /
~2.9 GB peak on a PHP/Yii ERP monorepo, vs sub-GB for ignore-parity tools.
The dominant cause was corpus size, not per-file overhead — ken was then
gitignore-only, so it indexed ~2× the files of the other tools, pulling in
committed built assets and generated migrations they excluded via their own
ignore files. Don't read the small-repo numbers above as a flat guarantee;
RSS tracks file/chunk count.

The levers, cheapest first:

- **`.kenignore`** (ADR-038) — exclude committed-but-unwanted paths. On
  artifact-heavy repos this is the biggest single reduction, roughly
  proportional to the files it removes.
- **`KEN_MAX_FILE_BYTES`** (default 2 MiB) and the **minified-file skip**
  (`KEN_MAX_AVG_LINE_BYTES`, default 1000) — drop oversized/built files
  automatically, even without a `.kenignore`.
- **`GOGC=50`** (the ken-mcp default), **`KEN_MEMLIMIT`**, and the
  post-build/post-flush `debug.FreeOSMemory()` — trim steady-state/idle RSS
  for the long-lived server.

Numbers are host- and corpus-dependent; measure yours with
[`tools/rss-bench`](../tools/rss-bench) (mirrors the external
harness so results are comparable).

**Binary size (slim release builds, ADR-033):**

- `ken-mcp`: **~38 MB** (was ~52 MB pre-slim).
- `ken`: **~22 MB** (was ~36 MB pre-slim).

Slim builds embed only the 19 tree-sitter grammars ken actually
dispatches (per `aikit/chunk/treesitter.KenToTreeSitter`). Fat
builds (no `grammar_subset` build tags) embed all ~206 grammars
gotreesitter ships — ~+15 MB. Slim is the release default;
external `mcp.Run` consumers who don't pass the tags get the fat
build.

## Watch-mode incremental rebuild

ken's `ken index --watch` (default) + ken-mcp's always-on watcher
use fsnotify with a **2-second debounce window** (ADR-012). What
you should feel:

- Save a file → ~2 s later the new index is published via an atomic
  pointer swap → next query reads the new state.
- Multiple saves within the 2 s window collapse into one re-publish.
- Reader queries during the re-publish see the OLD snapshot, never
  a partial one — atomic-snapshot invariant.

If you're seeing visible per-edit latency above the 2 s debounce
on a small corpus, the debouncer isn't the bottleneck — likely
either the rebuild itself is slow (large corpus, hybrid mode, no
prebuilt index) or fsnotify isn't seeing your edits at all.

## What counts as a regression

A red flag for any of these means run `scripts/perf_startup_m0.go`
on a known corpus and compare to the M0 baseline in
[`internal/results/perf-startup-m0-baselines.md`](internal/results/perf-startup-m0-baselines.md):

1. **`ken-mcp` cold start with `KEN_MCP_RERANK=on` is materially
   above 30 ms median.** ADR-036 M2 made rerank load lazy; if
   you see ~500 ms of cold-start cost with no first query yet,
   the LazyReranker wiring broke.
2. **`structural.Build` runs with one worker.** ADR-036 M4 made
   it parallel; check ken-mcp's startup log line. If `Build` is
   single-threaded, the speedup from M4 is gone and large
   corpora pay the pre-campaign cold-start time.
3. **Warm `search` p50 above 5 ms on a medium corpus.** The query
   path should be sub-ms; this means either ANN flat is being
   asked to do more work than it should (rerank-on while you
   meant rerank-off?) or the structural index isn't loading.
4. **Cold rerank pass over N=50 docs is materially above 10 s.**
   The neural rerank bench in
   [`internal/search/neural_rerank_bench_test.go`](../internal/search/neural_rerank_bench_test.go)
   establishes the ~7 s baseline; check with that bench before
   debugging upstream.
5. **Warm rerank cache hit is materially above 200 ms.** The
   on-disk KNRC cache should bring N=50 to ~110 ms; if cache hits
   are slow, suspect the on-disk file is corrupt or the encoder
   model changed (cache scope-keys on the quantization tier).
6. **NDCG@10 moved by more than ±0.005 on the semble bench
   corpus.** Per [PERF.md](internal/PERF.md) and
   [BENCH.md](BENCH.md): perf changes that regress retrieval
   quality don't ship without an explicit calibration-discipline
   ADR documenting the trade. Same threshold here for "user
   reports ken feels worse" — re-run the bench.

If none of the red flags fire but ken still feels slow on your
specific corpus, the next step is to run `scripts/perf_collect.sh
medium` per [PERF.md](internal/PERF.md) and benchstat against a stored
baseline. The PERF.md harness is the right tool for careful
investigation; this doc is the rule-of-thumb layer above it.

## How to check ken on your corpus

Two quick paths:

**Quick health check (single binary, ~30 s):**

```bash
go run scripts/perf_startup_m0.go /path/to/your/corpus
```

That prints the same record format
[`internal/results/perf-startup-m0-baselines.md`](internal/results/perf-startup-m0-baselines.md)
was built from. Compare embed-load + rerank-load + search.FromFS +
structural.Build to the table at the top of this doc.

**Full benchstat pass (see [PERF.md](internal/PERF.md) for the methodology):**

```bash
scripts/perf_collect.sh small      # ~30 s
scripts/perf_collect.sh medium     # ~5 min
scripts/perf_collect.sh large      # ~20-60 min
```

Per PERF.md's discipline, numbers from these are publishable only
after median-of-N + second-machine confirmation; for "is ken slow
on my workload right now" the quick health check above is the
right tool.

## What's NOT in this doc

- ~~A published Linux kernel measurement.~~ **Done (2026-07)** — the
  "Large" workload (v6.10) is measured; see the Indexing-throughput
  section above. This box was M1 Pro / 16 GB; an x86_64 confirmation
  is still open (next bullet).
- **A published x86_64 second-machine number.** Per ADR-029, the
  rolling debt from ADR-026/027/028 was retired by stopping; a
  fresh cross-architecture pass would need to land first before
  publishable headline numbers exist.
- **Memory at "huge" scale.** No published number for what
  `structural.Index` resident-memory looks like on a 100k-file
  monorepo. The Phase 0 substrate budget held on the three corpora
  tested (~500 KiB each); whether the ~2 % growth ratio extends to
  monorepo scale is the next thing to measure if/when Phase 1+4
  ship.

---

References:

- [PERF.md](internal/PERF.md) — measurement methodology, harness, workloads
- [BENCH.md](BENCH.md) — NDCG / quality methodology (companion to PERF.md)
- [DECISIONS.md ADR-026 → ADR-031](internal/DECISIONS.md) — the v0.8.x perf campaign trail
- [DECISIONS.md ADR-036](internal/DECISIONS.md#adr-036-close-the-startup--query-latency-perf-campaign) — startup + query latency campaign close (M2 + M4)
- [`internal/results/perf-startup-m0-baselines.md`](internal/results/perf-startup-m0-baselines.md) — M0 cold-start baselines
- [`internal/search/neural_rerank_bench_test.go`](../internal/search/neural_rerank_bench_test.go) — neural rerank bench (cold vs warm-cache)
- [`scripts/perf_startup_m0.go`](../scripts/perf_startup_m0.go) — quick health-check harness
