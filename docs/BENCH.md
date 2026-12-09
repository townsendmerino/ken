# Reproducing ken's benchmark numbers

ken's retrieval pipeline is a verbatim port of [semble](https://github.com/MinishLab/semble)'s `search.py` + `ranking/*.py`. The expected verbatim-port outcome is that **ken's NDCG@10 matches semble's published 0.854 on semble's own benchmark within ± 0.005**. Anything outside that window is either an algorithmic divergence to find and fix, or a chunker/tokenizer measurement effect to characterize and document.

This file documents the procedure end-to-end.

## What it measures

semble publishes a single overall NDCG@10 (0.854) plus a per-language breakdown and a per-ablation breakdown (BM25 raw 0.675, +ranking 0.834; potion-code-16M raw 0.650, +ranking 0.821; combined 0.854). We reproduce all three views to localize any gap:

- **Overall NDCG@10** — single number; the headline.
- **Per-language NDCG@10** — for ken's 5 natively chunked languages (Python / Go / TypeScript / Java / Rust) we should match within ± 0.01; for the other 14 we expect divergence because ken's regex chunker falls through to the line chunker on them while semble uses tree-sitter via Chonkie everywhere.
- **Per-ablation NDCG@10** — running ken three times (`--mode bm25|semantic|hybrid`) and comparing each to the corresponding semble row narrows any gap to a specific subsystem.

The harness re-uses semble's annotations, semble's metric (`benchmarks.metrics.ndcg_at_k` + `target_rank` from [MinishLab/semble](https://github.com/MinishLab/semble)), and semble's repo manifest. No re-implementation of the eval, no chance of metric drift between ken's reported number and semble's published number.

## Prerequisites

- **A semble checkout** with its `benchmarks/` directory. `git clone https://github.com/MinishLab/semble /tmp/semble` is the path the scripts assume; pass `--semble-checkout PATH` (or set `SEMBLE_CHECKOUT`) to override.
- **The model**, for semantic and hybrid modes: a `minishlab/potion-code-16M` snapshot at `~/.ken/model` (or pass `--model PATH`):
  ```bash
  ken download-model                # pure-Go fetch, no Python required
  # Equivalent fallback if you prefer the HF tooling:
  # huggingface-cli download minishlab/potion-code-16M \
  #     tokenizer.json config.json model.safetensors --local-dir ~/.ken/model
  ```
- **`ken` on `$PATH`** (or pass `--ken /path/to/ken`):
  ```bash
  go install github.com/townsendmerino/ken/cmd/ken@latest
  ```
- **Python 3.11+** with semble installed locally so its `benchmarks.data` and `benchmarks.metrics` modules import. From the semble checkout:
  ```bash
  cd /tmp/semble
  uv sync                   # or: pip install -e .
  ```

## Bootstrap the corpus

semble's `sync_repos.py` shallow-clones every benchmark repo at its pinned revision into `~/.cache/semble-bench/`. Run it once:

```bash
cd /tmp/semble
python benchmarks/sync_repos.py
```

This takes a few minutes and uses a few hundred MB of disk. Re-runs are no-ops unless `repos.json` changes upstream.

## Run the benchmark

From the ken repo, one invocation per mode:

```bash
python bench/semble/run_ken.py --mode bm25
python bench/semble/run_ken.py --mode semantic
python bench/semble/run_ken.py --mode hybrid
```

Each invocation:
1. Loads tasks from semble's `benchmarks/annotations/*.json`.
2. For each repo: spawns `ken bench <repo> --mode MODE …`, sends every task's query 5× over stdin (warm-index median-of-5 latency, matching semble), parses one JSON record per query, applies semble's `target_rank` + `ndcg_at_k`.
3. Reports overall + per-language averages to stderr, writes the full JSON to `bench/semble/results/ken-<mode>.json`.

Expected wall time on an M-series Mac: roughly 30–90s per mode for a fresh full-corpus run (indexing dominates; once the corpus is in OS page cache, repeat runs are faster).

### Repeatability: hybrid runs depend on the parse budget

Two identical `run_ken.py --mode hybrid` runs can differ by one repo (found
2026-11-10 at ken `b6d8ae5`: vapor moved −0.0185 between two runs of the same
command, 0.8439 against 0.8436 overall). The cause is the CLI's default
per-file parse budget (`KEN_ENRICH_FILE_BUDGET_MS`, 2000 ms for `ken bench`),
which is wall-clock, not unstable tie-breaking: with the budget off, or at
60 s, every run is identical.

A file whose tree-sitter parse takes about as long as the budget has three
outcomes, chosen by how busy the machine is. vapor's
`HTTP/Server/HTTPServer.swift` takes over a second:

1. The parse and its error-recovery passes finish: the full label.
2. The first parse finishes but the recovery passes run out of time.
   gotreesitter then returns the best tree it has and reports success, so ken
   logs no skip, and the label differs (here it loses one call, `set`). At
   2000 ms on a quiet machine this is what happened in every run measured
   (gotreesitter v0.56.0 uses the timeout as a deadline across its retry
   passes, `parser_retry.go`).
3. The first parse itself runs out of time: ken skips the file's label and
   logs it. Under CPU load, or at a 1000 ms budget, this is what happened.

Each outcome changes that file's chunks, and through BM25 statistics the
scores of a few queries.

**What is done about it.**

- `run_ken.py` now sets `KEN_ENRICH_FILE_BUDGET_MS=0` unless you set the
  variable yourself, so its runs repeat exactly; the recall harnesses in
  `internal/search` already ran without a budget. The repeatable hybrid
  headline at ken `b6d8ae5` is **0.8436** NDCG@10 (the 0.8439 above was a
  budgeted run that happened to get outcome 2 for vapor). A budget-off run
  measures a slightly different index from the CLI default on a repo with a
  slow file, so say which one a figure is.
- Outcome 2 is no longer silent. ken times each parse, and an accepted parse
  that ran up to the budget is counted and logged as "budget reached", beside
  the budget skips: a stderr line from `ken`, a warning from `ken-mcp`, and a
  "Parse budget" block (`skipped` / `reached`) in the `status` tool. The tree
  is used exactly as before, so no ranking changes.
- Upstream: gotreesitter is asked to report when its retry passes hit the
  deadline ([gotreesitter#1600](https://github.com/odvcencio/gotreesitter/issues/1600)), so ken could treat that case like a
  timeout instead of inferring it from the clock.

**Open item (deferred).** The budget is still wall-clock, so outcomes 2 and 3
still depend on machine load for any user who keeps the default. Removing
that needs a work-based budget (parse steps or nodes rather than
milliseconds), which changes which files get labelled and therefore ranking
output; it has not been designed or measured.

## Acceptance thresholds

ken's three modes map to semble's **raw retrieval** rows, not the "+ ranking" rows — `--mode bm25` and `--mode semantic` return retrieval scores directly without the rerank pipeline. Only `--mode hybrid` runs the full ranker. Compare like-for-like:

| Row | semble published | ken target | ken mode |
|---|---:|---:|---|
| BM25 raw | 0.675 | ± 0.05 | `--mode bm25` |
| potion-code-16M raw | 0.650 | ± 0.01 | `--mode semantic` |
| **Combined (hybrid + full ranker)** | **0.854** | **within ~0.02** | `--mode hybrid` — the headline |

The semantic-raw ± 0.01 target is the tight one: it isolates the embedding/tokenizer/pooling/normalizer port from chunker effects (chunker only shifts which spans get embedded, not how the math works), so a miss here points squarely at `aikit/embed` or `aikit/ann`. The BM25-raw and hybrid windows are looser because both depend on the chunker, and ken's regex chunker is not a tree-sitter replacement — see "Interpreting divergence" below.

Per-language for ken's 5 natively-chunked languages: each within ± 0.02 of semble's published per-language number on hybrid. Python typically lands within ± 0.005; go/rust/typescript/java may drift further because the regex chunker is a coarser approximation of tree-sitter for those grammars. The gap is measurement (a chunker dependency tradeoff), not a port regression.

## Filters for quick smoke runs

```bash
# One repo, one mode, verbose per-query output:
python bench/semble/run_ken.py --mode bm25 --repo cobra --verbose

# All Python repos, hybrid:
python bench/semble/run_ken.py --mode hybrid --language python

# Custom semble checkout / model location:
SEMBLE_CHECKOUT=$HOME/src/semble KEN_MODEL_DIR=/data/ken/model python bench/semble/run_ken.py
```

## Interpreting divergence

The three modes triangulate where any gap is coming from:

1. **Per-ablation table is the first diagnostic.** Compare each row:
   - **ken-semantic vs semble's raw potion (0.650)** — this is the tight one. The semantic mode skips the ranker entirely (just cosine over embeddings), so divergence here is unambiguously a port bug in `aikit/embed`, `aikit/ann`, or the BPE tokenizer. Expect ± 0.01.
   - **ken-bm25 vs semble's raw BM25 (0.675)** — divergence here points at the BM25 tokenizer (identifier splitting), Lucene-variant constants, or chunker (different spans ⇒ different docs ⇒ different scores). Looser window (± 0.05) because chunker effects compound here.
   - **ken-hybrid vs semble combined (0.854)** — after both raw modes match, divergence here isolates to α-fusion / RRF math / rerank pipeline (`internal/search/hybrid.go`, `rerank.go`, `penalties.go`).
2. **Per-language table narrows it further.** A consistent loss across all languages points at the retrieval/ranker; a loss isolated to specific languages points at chunker rules. ken's regex chunker covers 5 languages (Python / Go / TypeScript / Java / Rust); the other 14 fall through to the line chunker and a per-language gap there is expected, not a regression. Within the 5: Python typically tracks semble closely; go/rust/typescript/java may diverge more because semble's tree-sitter chunker (via Chonkie) draws different chunk boundaries on those grammars.
3. **Per-category drift** (architecture / semantic / symbol — surfaced in the per-repo `by_category` field of the result JSON) localizes to a boost type: low symbol-query NDCG ⇒ definition-boost issue, low architecture-query NDCG ⇒ embedding/semantic issue.

Don't tune ken's constants to match the benchmark — the constants are ported verbatim from semble's source and any divergence is a port bug to find, not a hyperparameter to twist. (Since [ADR-050](internal/DECISIONS.md#adr-050-ranking-may-diverge-from-the-verbatim-semble-port), 2026-10-30, ken's shipped ranking may diverge from semble under a measured gate; this rule still governs the semble reference comparison, which runs at semble's values.) The known and documented expected divergence is the regex-vs-tree-sitter chunker mismatch; that gap is a dependency tradeoff (pure-Go, no cgo) called out in `docs/DESIGN.md` §2, not a regression.

## Empirical findings (v0.1.0)

Recorded so future readers don't relitigate the obvious paths:

- **The BM25 tokenizer divergence is not the dominant cause.** Bringing `aikit/bm25/tokenize.go` to verbatim parity with semble's `tokens.py` (snake-case compound preservation, ASCII-only run extraction matching `_TOKEN_RE`, compound-first emission order matching `split_identifier`) moved hybrid by **only +0.002** (0.840 → 0.842) and BM25-raw by **only +0.002** (0.622 → 0.624). The per-repo deltas were directionally mixed (e.g. nlohmann-json +0.039, aiohttp −0.018) which is consistent with reshuffling rather than systematic improvement. Conclusion: the tokenizer fix is still the right change (the design contract is verbatim parity), but the residual gap is **chunker-bound**, not tokenizer-bound.
- **The BM25 TF formula divergence is cosmetic, not load-bearing.** aikit's `bm25/query.go` currently uses the ATIRE TF formula `(tf*(k1+1)) / (tf + k1*(1-b+b*l_d/l_avg))` while semble's `bm25s` default is Lucene `tf / (k1*(1-b+b*l_d/l_avg) + tf)`. These differ by a constant `(k1+1) = 2.5` factor at fixed `k1`, which preserves ranking exactly. After RRF rank normalization in hybrid, even absolute scores are discarded. Fixing it would be a one-line cleanup for fidelity but cannot change NDCG.
- **The chunker is the lever.** With the tokenizer at verbatim parity, the remaining gap distributes per-language as expected for a chunker mismatch: Python (which our regex chunker handles best) at +0.003 vs semble, while go/rust/zig sit at ~−0.05. The path forward is the WASM tree-sitter chunker (Option A per `docs/DESIGN.md` §2), not further tuning of BM25 or the rerank pipeline.

## Empirical findings (v0.2.0: the tree-sitter chunker)

v0.2.0 landed the tree-sitter chunker via [`gotreesitter`](https://github.com/odvcencio/gotreesitter), running the cAST split-then-merge algorithm. Three iterations on the full benchmark produced a clean negative result for the "AST chunking closes the gap" hypothesis:

| Config | Hybrid NDCG | Δ vs regex (0.842) |
|---|---:|---:|
| treesitter v1 (all 19 langs, default chunkSize=1500) | 0.831 | −0.011 |
| treesitter v2 (skip bash + csharp, chunkSize floored at 3000) | 0.834 | −0.008 |
| **treesitter v3 (skip bash + csharp, chunkSize=1500)** | **0.838** | **−0.004** |

What we learned:

- **AST chunking is not a clear win at this granularity.** The hypothesis going in: regex chunkers draw bad boundaries on languages we didn't hand-tune (go/rust/zig at −0.05 per-language vs semble in v0.1.0). The data: treesitter trades wins on some languages for losses on others, netting essentially zero (Δ −0.004 — within bench noise). Conclusion: **the v0.1.0 gap vs semble is not primarily a chunker-quality issue at the algorithm level**, even though the per-language signature looked like it could be.
- **chunkSize is in bytes, not tokens.** The cAST paper uses tokens; Chonkie uses tokens. ken uses bytes (consistent with the rest of ken's pipeline). Increasing chunkSize from 1500 → 3000 bytes (≈ Chonkie's token budget) *hurt* NDCG by 0.004 on non-bash languages — bigger chunks dilute BM25 IDF and average out Model2Vec embeddings without preserving more structural signal. ken's existing 1500-byte budget is the right value for both chunkers.
- **Two grammars failed badly enough to disable entirely (at the time).** The gotreesitter v0.18.0 **C# grammar** OOMed (1.7+ GB RSS) on real C# files. The **bash grammar** is pathologically slow (~39% of files timeout at 1 s per parse). Both were absent from the treesitter chunker's supported-languages list and routed through the line chunker. **(Update: C# was re-enabled 2026-06-06 — gotreesitter v0.20.2 fixed the OOM, and C# is now a first-class treesitter language; the v0.2.0 C# rows below reflect the old fallback behavior. Bash remains line-chunked.)**
- **The wins are real but narrow.** Kotlin +0.011, Zig +0.013, TypeScript +0.009, Java +0.006, PHP +0.005. Users who index those languages heavily should prefer `--chunker=treesitter`. Everyone else should stay on the default `regex` — losses on Python (−0.009), C (−0.017), Rust (−0.013), Lua (−0.022), Scala (−0.022) outweigh the wins on the average corpus.
- **Net decision: ship treesitter as opt-in.** See [`docs/internal/DECISIONS.md` ADR-011](internal/DECISIONS.md#adr-011-default-chunker-stays-regex-in-v020-treesitter-is-opt-in) for the full rationale; the full per-language recommendation table is just below.

### Per-language chunker recommendation (full table)

Moved here from the README. The NDCG@10 difference is small (overall hybrid: treesitter 0.838 vs regex 0.842 — Δ −0.004, within bench noise), but it's not uniform per-language. From the v0.2.0 measurement on semble's 63-repo benchmark:

| Language | regex | treesitter | Recommendation |
|---|---:|---:|---|
| Kotlin | 0.806 | **0.817** | **`treesitter`** *(+0.011)* |
| Zig | 0.867 | **0.880** | **`treesitter`** *(+0.013)* |
| TypeScript | 0.676 | **0.685** | **`treesitter`** *(+0.009)* |
| Java | 0.829 | **0.835** | **`treesitter`** *(+0.006)* |
| PHP | 0.860 | **0.865** | **`treesitter`** *(+0.005)* |
| Python | **0.870** | 0.861 | `regex` *(−0.009)* |
| C | **0.748** | 0.731 | `regex` *(−0.017)* |
| C++ | **0.896** | 0.884 | `regex` *(−0.012)* |
| Rust | **0.806** | 0.793 | `regex` *(−0.013)* |
| Lua | **0.838** | 0.816 | `regex` *(−0.022)* |
| Scala | **0.905** | 0.883 | `regex` *(−0.022)* |
| Go | **0.849** | 0.846 | either *(tied within ±0.005)* |
| JavaScript | 0.917 | 0.912 | either |
| Ruby | 0.903 | 0.903 | either |
| Swift | 0.846 | 0.841 | either |
| Elixir | 0.911 | 0.907 | either |
| Haskell | 0.738 | 0.739 | either |
| C# | 0.859 | 0.859 | either *(treesitter auto-falls-back to line)* |
| Bash | 0.821 | 0.821 | either *(treesitter auto-falls-back to line)* |

Notes on the auto-fallback rows:
- **C#** — the gotreesitter v0.18.0 C# grammar OOMs on real-world C# files (1.7+ GB RSS during indexing). The treesitter chunker detects unsupported languages and routes them through the line chunker, so C# behaves identically under both selections.
- **Bash** — the bash grammar is pathologically slow on real bash-it content (~39% of files timeout). Same auto-fallback behavior.


## External benchmark — CoIR-CSN-Python

In addition to semble's own benchmark (the verbatim-port confirmation above), ken is evaluated against [CoIR](https://github.com/CoIR-team/coir)'s `CodeSearchNet-python` task — a modern, public, externally reproducible benchmark cited by recent code-retrieval papers. Single sub-task by design; gives ken one externally-comparable headline number independent of semble's internal bench.

### Result (v0.2.0, chunker=regex, 1000-query subsample)

| Mode      | NDCG@10 |
|-----------|--------:|
| bm25      |  0.8743 |
| semantic  |  0.7405 |
| **hybrid** | **0.7839** |

A separate full-corpus run (14,918 queries) gave **bm25 0.8443**; the 1000-query subsample is within standard error and produced 3 modes in ~13 minutes (the full run would have taken ~80 minutes and timed out semantic mid-queries on a single M-series Mac).

### Why BM25 beats hybrid on CSN-Python

This is the opposite of what semble's bench shows, where hybrid edges BM25 by roughly 0.05. The reversal is structural, not a ken bug — but the structural cause is sharper than initially documented. CSN-Python's queries (as CoIR re-hosts the dataset) are full **Python function sources**, and the relevant document for each query is the **docstring extracted from that same function**. Because the docstring lives inside the function source as a literal substring (the docstring is the function's own `"""..."""` triple-quoted block), any lexical retriever with identifier-aware tokenization is effectively doing substring-match — BM25 has the answer string as input. ken's α=0.5 RRF fusion then averages the weaker semantic ranking into the hybrid score and drags it down by ~0.09 NDCG. This is a structural artifact of how CoIR reframed CodeSearchNet for retrieval (queries = code, docs = docstrings), not a property of natural NL-to-code query distributions; ken's hybrid retrieval has no path to beat "the answer is already in the query." The finding says nothing about hybrid retrieval being broken in ken, and ken's hybrid still wins by ~0.05 on semble's diverse-query benchmark. ADR-013 investigated whether this finding pointed at an α-routing lever and closed as Deprecated (Proposed → Deprecated, 2026-05-21) when inspection revealed the substring-leak mechanic; see [`DECISIONS.md` ADR-013](internal/DECISIONS.md#adr-013-corpus-adaptive-α--adding-a-third-query-class-branch).

### Reproduce

```bash
python scripts/bench_coir.py                      # ~45 s, ~140 MB download + ~1 GB on disk
go test -tags=bench ./bench/ndcg/ -run TestCoIR -v -timeout 30m
# Subsample for a clean 3-mode run in ~13 minutes:
KEN_COIR_QUERY_LIMIT=1000 go test -tags=bench ./bench/ndcg/ -run TestCoIR -v
# Use the v0.2.0 tree-sitter chunker instead of the regex default:
KEN_CHUNKER_TREESITTER=1 KEN_COIR_QUERY_LIMIT=1000 go test -tags=bench ./bench/ndcg/ -run TestCoIR -v
```

### Empirical findings — surprises worth recording

- **BM25 outperforms hybrid by 0.09 on CSN-Python.** Backwards from semble's bench, where hybrid > bm25 by ~0.05 on average. Not a ken bug, but the mechanic is a dataset artifact rather than a query-class signal: CoIR's CSN-Python reframing makes queries full Python function sources and documents the docstrings extracted from those same functions, so the docstring lives inside the query as a literal substring. Any lexical retriever with identifier-aware tokenization wins because BM25 has the answer string as input; ken's α=0.5 RRF fusion then weights the weaker semantic score equally and drags the hybrid number down. This says something real about how CoIR reframed CodeSearchNet for retrieval — it does *not* generalize to natural NL-to-code query distributions, where hybrid wins (cf. semble's bench).
- **Semantic-raw 0.7405 isn't directly comparable to potion-code-16M's published 0.4299.** MinishLab's [potion-code-16M HF model card](https://huggingface.co/minishlab/potion-code-16M) publishes a 0.4299 raw-semantic score under MTEB's `COIRCodeSearchNet` column, but that's the **6-language aggregate** (Python/Java/JS/Go/PHP/Ruby) — five additional language corpora's worth of distractors per query. Our Python-only run draws from a 6× smaller corpus, so a higher number is the expected baseline shift, not a parity win. Treat our 0.7405 as ken's Python-only-CSN reference point; no claim about beating the published aggregate.
- **The subsample is deterministic.** Queries are sorted by `query_id`, then the first `KEN_COIR_QUERY_LIMIT` are kept. Reruns are bit-identical.

### Bars vs prompt expectations

| Bar | Expected | Got | Status |
|---|---|---|---|
| #1: semantic ≈ published baseline | within ±0.005 of potion-code-16M's published Python-only NDCG | no published Python-only number; aggregate not comparable | **N/A — new baseline** |
| #2: hybrid > bm25 + 0.05 | +0.05 | −0.0904 | ❌ **fails** (informative, not a bug) |
| #3: hybrid absolute | report | 0.7839 | ✅ |

## Optional second-stage neural rerank (M4 / `hybrid-rerank` mode)

ken can layer a [CodeRankEmbed](https://huggingface.co/nomic-ai/CodeRankEmbed) neural reranker on top of the hybrid stage-1 ranker. Pure-Go forward pass (137M params, ~547 MB resident, no cgo), per-call latency multi-second so the mode is opt-in (`--mode=hybrid-rerank` on the CLI, `KEN_MCP_RERANK=on` for the MCP server). See [`ken-rerank-plan.md`](internal/results/ken-rerank-plan.md) for the design. The M0–M5 results memos (ceiling validation and implementation chain) were not retained in the repo (`internal/results/README.md`): their load-bearing numbers live inline in this section and in code comments, and only the M0e structural-enrichment memo, [`m0e-results.md`](internal/results/m0e-results.md), was promoted.

### Reference NDCG@10 lift from M0 (Python sentence-transformers, full corpus)

The M0 ceiling experiment ran the REAL `nomic-ai/CodeRankEmbed` over ken's actual stage-1 hybrid shortlist (zero Go transformer code) on full corpora. Numbers below are **what the Go port reproduces** via the bit-identical cosine pinned by aikit's `encoder/golden_cosine_test.go` (the reranker was extracted to `github.com/townsendmerino/aikit/encoder` — formerly `internal/coderank` — in ADR-034; M2 cosine = 1.000000 on all 20 cases).

| Benchmark | Tasks | Stage-1 hybrid NDCG@10 | Best reranked NDCG@10 | Δ | Best config |
|---|---:|---:|---:|---:|---|
| CoIR-CSN-Python | 1000 | 0.7839 | **0.9492** | **+0.165** | β=1.0, rerankN=100 |
| semble bench | 1251 | 0.8436 | **0.8524** | **+0.009** | β=0.25 (M5 default), rerankN=100 |

Why two different β recommendations: CoIR's gold targets are single-chunk docstrings (chunk-level rerank wins outright with β=1), while semble's gold targets are often file-level (a chunk-level reranker discards ken's file-coherence boost, so pure replacement regresses NDCG by 10 points; a light blend recovers a small lift). (Source: the M0 results memo, not retained in the repo.)

### Production-pipeline verification (M6, in-tree run)

Subsample runs to verify the M4 production pipeline (`Index.SetReranker` → `ModeHybridRerank` → `NeuralReranker.Rerank` → M3's `Model.EncodeBatch`) is correctly wired end-to-end. Full-corpus reproduction is deferred — bit-identical cosine from M2 + matching direction on these subsamples is sufficient proof.

**CoIR-CSN-Python (15-query subsample, KEN_RERANK_TOP_N=25, β=1.0):**

| Mode                | NDCG@10 | Index wall (s) |
|---------------------|--------:|---------------:|
| bm25                |  0.6345 |           41.5 |
| semantic            |  0.2307 |           50.8 |
| hybrid              |  0.5392 |           47.4 |
| **hybrid-rerank**   | **0.6087** |       1106.4 |

Lift +0.0695 over hybrid on the 15-query slice. Absolute numbers don't match M0's because the 15-query subsample (first 15 by query_id) is much harder than the first 1000 (hybrid 0.5392 here vs 0.7839 over 1000) and rerankN=25 vs M0's 100. The DIRECTION matches — chunk-sized targets reward the rerank.

**semble cobra (20 tasks, --rerank-top-n=50, --rerank-beta=1.0):**

| Mode | NDCG@10 | architecture | semantic | symbol |
|---|---:|---:|---:|---:|
| hybrid | 0.9082 | 1.0000 | 0.8331 | 1.0000 |
| **hybrid-rerank β=1.0** | **0.6434** | **0.5132** | **0.6172** | **1.0000** |
| **Δ** | **-0.265** | **-0.487** | **-0.216** | **0.000** |

This is the exact M0 cobra-β=1 pattern: pure replacement destroys file-level architecture and hurts semantic, but is neutral on symbol — chunk-level rerank loses ken's file-coherence boost. This is the M0 finding that motivated the β=0.25 production default (plan §9.3 is in [`ken-rerank-plan.md`](internal/results/ken-rerank-plan.md); the M4 results memo that recorded the amendment was not retained). The big-negative Δ at β=1 is **unmistakable evidence** the rerank is firing through the production pipeline — no other code path produces this NDCG signature.

### Reproduce

```bash
# 1) One-time setup: fetch both models (pure-Go; no Python tooling).
ken download-model            # potion-code-16M  → ~/.ken/model           (~60 MB)
ken download-model --rerank   # CodeRankEmbed    → ~/.ken/rerank-model    (~547 MB)

# CoIR with hybrid-rerank (opt-in via KEN_RERANK=1).
# Defaults: KEN_RERANK_TOP_N=100, KEN_RERANK_BETA=1.0  (M0 CoIR config).
KEN_RERANK=1 KEN_RERANK_MODEL_DIR=$PWD/testdata/encoder-model \
KEN_COIR_QUERY_LIMIT=15 KEN_RERANK_TOP_N=25 \
  go test -tags=bench ./bench/ndcg/ -run TestCoIR_CSNPython -v -timeout 60m

# semble with hybrid-rerank — passes through to `ken bench`.
python bench/semble/run_ken.py --mode hybrid-rerank \
  --rerank-model ~/.ken/rerank-model \
  --rerank-top-n 50 --rerank-beta 0.25 \
  --repo cobra --latency-runs 1
```

### Latency caveat

CodeRankEmbed in pure Go costs **~30 s/query** on cobra (NL queries, rerankN=50, M-series Mac) and **~70 s/query** on CoIR (full Python function-source queries up to 512 tokens). M3 (matmul backend) + M4 (parallel `EncodeBatch`) reduced this by ~40× over the M2 naive baseline; M7 (batched single-GEMM-per-layer) + M8 (int8 quant) were the further levers named then; int8 has since shipped and is now the default (`--rerank-quant` / `KEN_MCP_RERANK_QUANT`, aikit v1.5.0, with 50-doc cold rerank near 7 s on arm64, see [PERF-expectations.md](PERF-expectations.md)); the ~30 s and ~70 s figures above are the pre-int8 measurements. The M3 results memo was not retained in the repo; its verdict was ("opt-in / batch tolerable; not yet interactive without M7/M8").

## Structural enrichment (Arm B) — default-on, ADR-035

ken's indexer prepends a deterministic per-file label line
(`# func: NAME | calls: A, B | raises: X`) to every chunk from a file whose
extension has a registered gotreesitter extractor, before BM25 tokenization
and embedding. It surfaces structurally-related identifiers into the indexed
text. This is **default-on** (ADR-035, Stage 8 close), so it's part of the
numbers above — recorded here because BENCH.md is the canonical numbers doc.

In-process bench (the production `structural.EnrichFromFileStruct` path):

| Benchmark | Δ NDCG@10 (hybrid) |
|---|---:|
| csn-python-nl-stripped (N=500) | **+0.0208** |
| CoSQA dev | **+0.0321** |

(Reproduces the validated Gate-1 numbers within 0.002 on the production code
path.) Files with no registered extractor pass through unchanged.

- **Ablation switch:** `KEN_ENRICH=off` (or `FSOptions.DisableEnrichment=true`)
  disables it for an A/B.
- **Oversized-file skip:** files above 64 KiB skip enrichment
  (`maxEnrichBytes` in `internal/structural/extract_file.go`) — a guard
  against a gotreesitter GLR stack overflow on huge table-driven files; they
  pass through unenriched, the same graceful no-op as an unregistered
  extension. BM25 recall@10 is unchanged with/without it on the semble corpus.
- **Full design + rationale:** [ADR-035](internal/DECISIONS.md#adr-035-ship-arm-b-structural-enrichment-in-the-production-indexer-stage-8-close).

## Token-budget recall — agent-side efficiency

### Why this exists

The NDCG sections above measure **retrieval quality**: did the system rank the right chunk at the right position? This section measures something different and complementary: **agent-input cost at fixed recall**. An agent that takes 200,000 tokens to find the same answer ken finds in 4,000 tokens is paying for those tokens whether or not the ranking was technically "correct." The CLAUDE.md routing advice ken-mcp emits ("prefer ken for code-related questions over grep") makes an implicit claim about token efficiency vs the grep+Read fallback; this section quantifies that.

### Methodology

For each (query, qrel) pair in two bench corpora:

- **ken side:** build the index once per repo, call `Search(query, K)` at K ∈ {1, 3, 5, 10}, format the top-K via `mcp.FormatResults` (the exact wire format ken-mcp emits over MCP, so we're counting what an agent actually sees), count cl100k_base BPE tokens on that string. Recall@K is true iff any returned chunk's file matches the qrel target (suffix-aware path matching, mirroring semble's [`benchmarks/data.py:path_matches`](https://github.com/MinishLab/semble/blob/main/benchmarks/data.py)).
- **grep baseline:** identifier-tokenize the query (same tokenizer ken's BM25 uses, so the comparison is "an agent who knows how to grep code well" vs ken — not a strawman regex-on-NL grep), take the union of corpus files containing any token, sum cl100k_base tokens per file capped at 20,000 per file (an agent Reading a 50 MB minified blob isn't realistic). For symbol queries we also report a literal-grep variant — the realistic best case for identifier lookups.
- Token counting via [`pkoukk/tiktoken-go`](https://github.com/pkoukk/tiktoken-go) (pure-Go, MIT, behind `//go:build bench` so it never enters the released binaries — verify via `go list -deps ./cmd/ken ./cmd/ken-mcp | grep -E 'tiktoken|regexp2|uuid'` returning empty). cl100k_base is GPT-4's encoder used as a universal proxy; Anthropic doesn't publish a local Claude tokenizer, and Claude tokens typically differ ~10–20% — see Caveats.

### Results

> **The `ken recall@K` columns below are BM25-ONLY.** This harness builds
> the index in `ModeBM25` (no model required), so the recall here is ken's
> *lexical-only floor*, not the shipped default. ken's default **hybrid**
> mode reaches **0.970 NL / 0.995 symbol / 0.974 overall** recall@10 on
> this same corpus (ken `b6d8ae5`) — the semantic arm adds +0.13. See
> [Default-mode (hybrid) recall](#default-mode-hybrid-recall--the-number-that-matters)
> for the full decomposition. The token counts are mode-independent (K
> formatted chunks either way), so the cost-vs-grep story is unchanged;
> only the recall column understates the default.

#### semble bench (63 repos, 1072 queries — 158 symbol, 914 NL)

| Class  | K  | ken med tokens | ken recall@K | grep med tokens | grep recall | grep variant |
|--------|----|---------------:|-------------:|----------------:|------------:|:-------------|
| symbol |  1 |            356 |        0.468 |          56,752 |       0.994 | literal      |
| symbol |  3 |          1,049 |        0.677 |          56,752 |       0.994 | literal      |
| symbol |  5 |          1,766 |        0.772 |          56,752 |       0.994 | literal      |
| symbol | 10 |          3,478 |        0.867 |          56,752 |       0.994 | literal      |
| nl     |  1 |            431 |        0.418 |         189,591 |       0.999 | tokenized    |
| nl     |  3 |          1,285 |        0.629 |         189,591 |       0.999 | tokenized    |
| nl     |  5 |          2,145 |        0.730 |         189,591 |       0.999 | tokenized    |
| nl     | 10 |          4,269 |        0.822 |         189,591 |       0.999 | tokenized    |

#### CoIR-CSN-Python (280k-file corpus, 200-query subsample, NL-only)

| Class | K  | ken med tokens | ken recall@K | grep med tokens | grep recall | grep variant |
|-------|----|---------------:|-------------:|----------------:|------------:|:-------------|
| nl    |  1 |            220 |        0.795 |      16,055,428 |       1.000 | tokenized    |
| nl    |  3 |            454 |        0.875 |      16,055,428 |       1.000 | tokenized    |
| nl    |  5 |            695 |        0.895 |      16,055,428 |       1.000 | tokenized    |
| nl    | 10 |          1,296 |        0.915 |      16,055,428 |       1.000 | tokenized    |

(CoIR's queries are docstrings, all classified as NL; no symbol-class column.)

### Headline finding

On semble's diverse-query benchmark, **at K=10 ken (BM25-only here) catches 84% of NL queries' qrel target in 4,269 median tokens; tokenized grep+Read catches 99.9% but in 189,591 tokens — for the queries ken covers, agents pay ~44× fewer tokens going through ken than running grep+Read.** Symbol queries are a closer fight (16× cheaper at 89%/99% recall) because literal grep on a unique identifier is already pretty efficient. **In the default hybrid mode those recall figures rise to 0.967 NL / 0.995 symbol** (next section) — the token-cost ratios hold, the coverage gap to grep nearly closes.

The CoIR-CSN-Python numbers amplify the same pattern at corpus scale: on a 280K-file repo, any NL query's tokens match thousands of files; grep+Read sums to **16M tokens** (well past any agent context window) for 100% recall, while ken finds the target chunk in 1,296 tokens at 91% recall — a >10,000× token reduction for a 9 percentage-point recall trade.

Important nuance: **grep wins on recall completeness**. If an agent's task absolutely must enumerate every match (pre-rename audits, exhaustive refactors), grep+Read is the right tool — that's exactly what ken-mcp's CLAUDE.md routing advice says. If the task is "find me the chunk that answers this" — which is most of what code-search-using agents do — ken's default-mode recall around 0.97 covers the typical case at 1-2 orders of magnitude lower token cost.

### Default-mode (hybrid) recall — the number that matters

The recall columns in the tables above are BM25-only, because the
token-budget harness builds `ModeBM25` by default (pass
`KEN_TOKENS_MODE=hybrid` for the hybrid run below). ken's shipped
default — for both `ken search` and `ken-mcp` — is **hybrid**, and on the
same semble corpus (1251 tasks; reproduced by
`internal/search/recall_decomp_test.go`, build-tag `bench`) the semantic
arm lifts recall@10 by **+0.13**:

| recall@10 | bm25-only | **hybrid (default)** | measured at |
|---|---:|---:|---|
| NL      | 0.831 | **0.970** | ken `b6d8ae5`, 2026-11-10 |
| symbol  | 0.892 | **0.995** | ken `b6d8ae5`, 2026-11-10 |
| overall | 0.840 | **0.974** | ken `b6d8ae5`, 2026-11-10 |

These are the shipped defaults: enrichment on, the regex chunker, exact
`flat` store, no parse budget (the harness leaves it off, so the figures
repeat exactly). The same commit with `KEN_ENRICH=off`:

| recall@10, `KEN_ENRICH=off` | bm25-only | hybrid | measured at |
|---|---:|---:|---|
| NL      | 0.833 | 0.968 | ken `b6d8ae5`, 2026-11-10 |
| symbol  | 0.892 | 0.990 | ken `b6d8ae5`, 2026-11-10 |
| overall | 0.842 | 0.971 | ken `b6d8ae5`, 2026-11-10 |

So enrichment costs BM25-only 0.002 recall@10 overall and gains hybrid 0.003
(0.005 on symbol queries).

**Correction (2026-11-10).** This table used to read 0.832 / 0.892 / 0.841
(bm25-only) and 0.967 / 0.995 / 0.971 (hybrid). Those figures were measured
on 2026-06-05 with `KEN_ENRICH=off`, and they describe that day's ken:
commit `1fa4139`, where the harness was added, still reproduces the bm25
column exactly on today's corpus, with enrichment on or off. Today's code
does not, so the difference is ken's own changes since June, not the corpus
(which changes has not been traced). The old text also said enrichment shifts BM25
recall@10 by less than 0.001; that was true in June and is 0.002 now.

**Token cost in hybrid mode.** Running the same token-budget harness in
hybrid (`KEN_TOKENS_MODE=hybrid go test -tags=bench ./bench/tokens/ -run
TestTokens_Semble`) confirms the cost story holds at the higher recall:
at K=10 (measured 2026-06, not re-measured with the table below), NL queries cost a median **4,120 tokens at 0.967 recall** (vs
tokenized grep+Read's 189,773 — **~46× cheaper**); symbol queries **3,647
tokens at 0.994 recall** (vs 57,291 — ~16×). Formatted output is K fenced
chunks regardless of mode, so the medians track the BM25-only table
closely; the recall is what rises.

Decomposing the residual NL miss (1 − 0.970 = 0.030, ken `b6d8ae5`) localizes where any
further recall would have to come from — and which lever fixes it:

| component of the miss | value | recoverable by |
|---|---:|---|
| candidate-generation loss (target never in the 50/arm fused pool) | 0.010 | wider retrieval / HyDE / a better embedder |
| ranking loss (in pool, ranked 11–50) | 0.020 | rerank / fusion tuning |
| — of which path penalties *cost* | −0.004 | nothing: penalties net-**help** recall@10 (they clear test/example noise) |
| hard ceiling at N=500, depth 100 | (recall 0.999) | only 0.1% is genuinely unreachable |

Two product consequences:

1. **The agent-facing "82% recall" framing is a BM25-only artifact.** Users
   on the default hybrid mode (model present) get ~0.97; the miss rate is
   ~1 in 30 NL queries, ~1 in 200 symbol — not 1 in 5.
2. **Recall and first-run footprint are the same lever.** Because `ken-mcp`
   downgrades to BM25 when the model dir is missing, a fresh install with
   no model *is* on the 0.84 path. Getting that install onto hybrid (bundle
   / auto-fetch the model) moves recall@10 from ~0.84 to ~0.97 with zero
   algorithm change — a higher-leverage 1.0 item than any reranker work.

The June figures were measured with `KEN_ENRICH=off`, because a few
oversized table-driven test files then overflowed gotreesitter's parser.
That was fixed upstream (gotreesitter v0.20.6), so the table above is now
measured with enrichment on, as shipped. Enrichment shifts BM25-only
recall@10 by 0.002 on this corpus (0.840 on, 0.842 off) and hybrid by 0.003
the other way (0.974 on, 0.971 off).

**What moved the BM25-only column since June** (bisected 2026-11-10 with
enrichment off): the default-on minified-file skip took overall recall@10
from 0.841 to 0.840 (`9c3a512`, 2026-07-19, ADR-055), and routing markdown
files to the markdown chunker took it from 0.840 to 0.842 (`6756a74`,
2026-09-17, ADR-056).

**Open item: the hybrid column's moves since June are not traced.** With
enrichment off, hybrid recall@10 went from the recorded 0.971 / 0.967 /
0.995 (overall / NL / symbol) to 0.971 / 0.968 / 0.990, so symbol recall
fell by 0.005 between June and `b6d8ae5`. The June hybrid figures were not
re-run at the June commit either, so they have not been confirmed to
reproduce there. Nothing has been bisected.

### Reproduce

```bash
# semble bench (~45 seconds, needs /tmp/semble + ~/.cache/semble-bench):
go test -tags=bench ./bench/tokens/ -run TestTokens_Semble -v -timeout 30m

# CoIR-CSN-Python bench (~14 min, needs scripts/bench_coir.py output):
KEN_COIR_QUERY_LIMIT=200 go test -tags=bench ./bench/tokens/ -run TestTokens_CoIR -v -timeout 60m

# Render the markdown tables from results JSON:
python scripts/plot_token_budget.py

# Default-mode (hybrid) recall decomposition — the table just above
# (~3 min with enrichment on, ~90s with KEN_ENRICH=off; needs the model at
# ~/.ken/model):
go test -tags=bench ./internal/search/ -run TestRecallDecomp$ -v -timeout 40m

# The BM25-only column (a few seconds; reproduces 0.831 NL):
go test -tags=bench ./internal/search/ -run TestRecallDecomp_BM25Baseline -v

# Either with KEN_ENRICH=off for the second table.

# Optional slow neural-rerank arm (opt-in; ~30s/query cold before the M9 cache warms):
KEN_RERANK=1 go test -tags=bench ./internal/search/ -run TestRecallDecomp_Rerank -v -timeout 60m
```

The bench writes `bench/tokens/results/{semble,coir}-tokens.json` — gitignored, regenerate at will.

### Caveats

- **cl100k_base is a proxy for Claude tokens.** Anthropic doesn't publish a local tokenizer. Empirically Claude's tokens run ~10–20% different from cl100k_base on prose; for code-heavy chunks the divergence may be larger. For *ratios* between ken and grep on the same query the choice of encoder doesn't matter much; absolute numbers are advisory not authoritative.
- **Recall@K is the fixed-bar evaluation.** An agent might still wring value from a chunk surfaced at K=10 even when the "correct" answer was at K=1; this benchmark doesn't capture downstream agent behavior. The agent-loop measurement (run an actual model against ken vs grep, see who answers the user's question with fewer tokens) is a separate tier-2 follow-up.
- **grep baseline assumes "Read whole matched files."** An agent with a smarter heuristic (`grep -C 5` for context windows, or `head -N` for sampling) would burn fewer tokens. The deliberate choice here is the realistic agent-fallback path, not the theoretical optimum.
- **CoIR-CSN-Python warning.** The substring-leak artifact that makes BM25 beat hybrid on this corpus (see ["Why BM25 beats hybrid on CSN-Python"](#why-bm25-beats-hybrid-on-csn-python) above) also makes grep more competitive on recall — but not on tokens, because the corpus size makes any grep result set ridiculous. The headline number is semble's bench; CoIR confirms the direction on a different distribution but isn't the cleanest demonstration of ken's value on its own.
- **Suffix-aware qrel matching.** Recall is computed via the same `path_matches` semble uses (`norm_file == target OR file.endswith("/"+target) OR target.endswith("/"+file)`) — handles the common case where semble's annotations are repo-rooted (`aiohttp/client.py`) but ken's chunk.File is benchmark-root-relative (`client.py`).

## Temporal stability — does retrieval survive the codebase moving?

Every number above scores one frozen snapshot. But a coding agent edits the repo mid-session and watch mode re-indexes behind it, so the question the [r/Rag thread](internal/rag-thread-followups.md) raised is whether quality survives renames, moved functions and split files at all — something a static benchmark cannot see.

`bench/temporal` measures it by mutation. Each repo is copied to a scratch directory and mutated there (the synced corpus is never written to), and **every query is scored twice — once against the pristine copy, once against the mutated one** — so the result is a delta on identical inputs rather than two runs that might differ for unrelated reasons. Mutation targets are chosen from the *queries*: mutating code nothing asks about would measure nothing.

### Recall under drift (14 repos)

Survival = found after the mutation, among queries that found their target before it. A query that never worked can say nothing about drift, so it isn't in the denominator.

| mutation | bm25 survival | hybrid survival | gap |
|---|---:|---:|---:|
| move a function to another file | 1.00 (67/67) | 1.00 (73/73) | — |
| split a file in half | 0.95 (72/76) | **0.99** (83/84) | +0.04 |
| **rename the queried symbol** | **0.84** (46/55) | **0.95** (56/59) | **+0.11** |

**Move and split are nearly free.** Both preserve the text; only its location changes, and suffix-aware qrel matching plus a mutation-aware remap follow it. Split costs bm25 a little because halving a file changes term-frequency normalization.

**Rename is where the arms separate, and it is the direct measurement of what the semantic lift is for.** Renaming the exact identifier a symbol query searches for destroys the lexical arm's exact match — there is no term left to match. BM25 alone loses 16% of the answers it previously found; hybrid loses 5%. That **+0.11** gap is the semantic arm catching queries whose lexical anchor no longer exists, and it sits close to the +0.13 static recall lift reported [above](#default-mode-hybrid-recall--the-number-that-matters) — now measured on the case that lift exists for, rather than on a frozen corpus.

> **A methodology trap worth recording.** The first version renamed `getUser` → `RenamedgetUser` and reported 0.96 bm25 survival, which looked like "renames are harmless". They aren't — the *rename* was. ken's identifier-aware tokenizer splits both names, `[getuser get user]` versus `[renamedgetuser renamedget user]`, so the token `user` survived and BM25 kept its anchor. The measurement was an artifact of the mutation, not a property of retrieval. `DisjointRename` now derives a letters-only name from a hash of the symbol (digits tokenize separately, so they'd leak too), and a unit test asserts the replacement shares no BM25 token with the original — including a check that the naive prefix is still *detected* as sharing.

### Staleness — the window where the index is behind

Watch mode re-indexes 2 s after a change ([ADR-012](internal/DECISIONS.md)), so there is a window in which a query sees the old world.

| measurement | value |
|---|---|
| query issued immediately after a write | stale — returns the pre-edit result |
| time to converge on the new content | **2.01 s** |

The debounce exists so a burst of edits triggers one rebuild rather than one per keystroke, so a stale read immediately after a write is correct behavior, not a defect. What would be a defect is never converging, or converging so late that an agent editing a file keeps getting the old version — the harness fails if convergence exceeds 15 s. Companion tests cover the drift shapes a real editor rename produces: a new path becoming searchable, a deleted path's content disappearing (tombstones applied), and an untouched file surviving both.

### Reproduce

```bash
# Phase A: mutations + recall under drift (~2 min, needs a model for the hybrid arm).
go test -tags=bench ./bench/temporal/ -run TestTemporal_RecallUnderDrift -v -timeout 90m

# Staleness: synthetic repo, bm25, no model needed (~6 s).
go test -tags=bench ./bench/temporal/ -run TestTemporal_Watch -v
```

Phase B of the plan — replaying real git history and measuring rank churn — stays a stretch goal. It was to be cut if Phase A came back clean; Phase A instead produced the rename result above, which is the finding worth reporting, so Phase B is deferred rather than abandoned.

## Where the chunkers disagree — traceability vs ranking

[ADR-011](internal/DECISIONS.md) keeps the regex chunker as the default because treesitter's aggregate NDCG delta on the semble bench is inside noise. The [r/Rag thread](internal/rag-thread-followups.md) pushed back: an average over 1,251 queries can hide a real win, and "does a retrieved span map cleanly to one symbol?" is not something NDCG measures at all.

Both halves of that were tested. The short answer: **the objection is right that aggregate NDCG hides something, and wrong about what.**

### Ranking: no hidden slice

`ken bench --dump-per-query` records each query's target ranks and hit list, and `scripts/chunker_disagreement.py` pairs two runs on `(repo, query)`. A disagreement is the thread's own definition — one chunker found the target and the other missed it, or one ranked it ≥5 positions better. (The margin exists because 1–2 positions of churn between two near-identical fused scores is jitter, not a chunking difference.)

| | regex | treesitter |
|---|---:|---:|
| NDCG@10 (63 repos, 1,251 queries) | 0.8434 | 0.8403 |

- **98.6% of queries agree** (1,232 of 1,249 shared). Only **17** disagree at all.
- Of those, regex wins 12 and treesitter 5. At n=17 that is not significant (binomial p≈0.14), so the supportable claim is "no slice favours treesitter", not "regex is better".
- By category: architecture ties 5–5; semantic goes 7–0 to regex.
- **Zero symbol-class disagreements**, across all 194 symbol queries. That is a direct answer to the thread's cross-file-symbol question: chunker choice does not move identifier lookups. The lexical arm's exact match dominates, which is independently consistent with the flat α_symbol curve in the [α-sensitivity section](#α-sensitivity--is-03-05-actually-the-right-pair).

### Traceability: a 3.2× difference NDCG cannot see

`bench/chunkdiff` measures two query-independent properties by joining chunk spans against the definition spans `structural.ExtractFile` already extracts:

- **SPLIT** — a definition no single chunk fully contains. Retrieval can still surface it, but no one result shows the whole thing; the agent gets half a function. Measured over **leaf** definitions (functions + methods).
- **MIXED** — a chunk containing the start of ≥2 definitions, so the span doesn't map to one symbol. Measured over **top-level** definitions only (top-level functions + classes), deliberately: a chunk holding a whole class with five methods *does* map to one symbol, and counting its five method starts as mixing would penalize the outcome the metric exists to reward.

Over all 63 repos — 32,060 files, 293,507 definitions:

| chunker | files | chunks | defs | split | split rate | mixed rate |
|---|---:|---:|---:|---:|---:|---:|
| regex | 32,060 | 143,605 | 293,507 | 23,601 | 0.080 | 0.489 |
| treesitter | 32,060 | 157,800 | 293,507 | 7,453 | **0.025** | 0.490 |

**treesitter cuts the definition-split rate by 3.2×**, and it holds in all 13 languages with enough definitions to read:

| language | files | regex split | treesitter split | Δ |
|---|---:|---:|---:|---:|
| swift | 398 | 0.152 | 0.050 | −0.103 |
| kotlin | 3,872 | 0.139 | 0.040 | −0.099 |
| php | 2,901 | 0.117 | 0.022 | −0.094 |
| cpp | 964 | 0.128 | 0.048 | −0.080 |
| java | 2,032 | 0.100 | 0.026 | −0.074 |
| elixir | 354 | 0.059 | 0.010 | −0.049 |
| ruby | 3,443 | 0.055 | 0.008 | −0.047 |
| python | 1,825 | 0.097 | 0.051 | −0.046 |
| typescript | 2,095 | 0.098 | 0.057 | −0.041 |
| scala | 1,662 | 0.051 | 0.012 | −0.039 |
| c | 11,006 | 0.055 | 0.018 | −0.037 |
| rust | 1,303 | 0.062 | 0.034 | −0.028 |
| go | 203 | 0.051 | 0.048 | −0.004 |

The **mixed** rate is flat (0.489 vs 0.490), so this is specifically about keeping definitions whole, not about chunk composition generally.

A definition counts as top-level for MIXED only when no other definition's span contains it: a nested `class Meta:` or a function defined inside a function is part of its enclosing symbol. Counting those as top-level too, the same tree and corpus give 0.553 (regex) and 0.557 (treesitter); the split columns do not depend on it.

### Why both results are true at once

A split definition costs the **agent** a follow-up read; it does not cost the **ranker** a position. NDCG asks whether the right file surfaced, and it did either way — so the metric is blind to the difference by construction. The cost lands in the token economy instead, which is why the [token-budget bench](#token-budget-recall--agent-side-efficiency) is where this would show up, and why it does not appear here.

**ADR-011 stands on ranking grounds.** There is now a measured argument on the other side that did not exist before, but it is an argument about span quality, not retrieval quality, and acting on it would need the token-budget number to move.

### Reproduce

```bash
# Two benchmark runs, ~10 min each; they write to separate result files.
python3 bench/semble/run_ken.py --ken /tmp/ken --mode hybrid --chunker regex      --dump-per-query
python3 bench/semble/run_ken.py --ken /tmp/ken --mode hybrid --chunker treesitter --dump-per-query
python3 scripts/chunker_disagreement.py     bench/semble/results/ken-hybrid.json bench/semble/results/ken-hybrid-treesitter.json

# Traceability over the same corpus (~11 min on an Intel i5-8257U; KEN_TRACE_REPO_LIMIT=N for a quick look).
go test -tags=bench ./bench/chunkdiff/ -run TestTraceability_SembleCorpus -v -timeout 90m
```

The traceability harness parses every file without a time limit on the structural side unless `KEN_ENRICH_FILE_BUDGET_MS` is set (set it if a pathological file stalls the sweep; files over the budget are then left out of both chunkers' counts). It registers the treesitter chunker with a 30 s per-file parse timeout instead of the default 1 s, so the treesitter chunk and split counts do not depend on machine load.

## α sensitivity — is (0.3, 0.5) actually the right pair?

ken inherits semble's two adaptive fusion weights verbatim: **α_symbol = 0.3** (identifier-shaped queries lean BM25) and **α_NL = 0.5** (natural-language queries balance the two arms). α is the semantic arm's weight in the RRF fuse; BM25 gets 1 − α. The [r/Rag thread](internal/rag-thread-followups.md) asked the fair question — were those ever swept, or just inherited?

They were inherited. This section sweeps them, and the point of the design is that **the sweep is not allowed to report on the data it tuned on**.

### Method

- **Split by repo, not by query.** Every query from one repo is answered from that repo's index, so a per-query split would put queries from the same corpus on both sides of the boundary and let corpus statistics leak into the "held-out" half. The split is deterministic (`md5(repo_name)` ordering — not Python's `hash()`, which is salted per process), **stratified by language**, at a 60/40 tune/holdout ratio. Language is the stratum because query class correlates with it and it is knowable before any run; the realized symbol/NL balance of both halves is printed next to the split so a bad draw is visible rather than silent.
- **Two 1-D sweeps, not a 2-D grid.** The classes use separate constants and `isSymbolQuery` picks per query, so α_symbol and α_NL never interact. A single run pinned at (a, a) therefore yields *both* curve points at a — its symbol queries score the symbol curve, its NL queries the NL curve. That's 11 evaluations over the tune half instead of 22.
- **One index build for the whole grid.** α participates only in the fusion — it changes nothing about walking, chunking, or embedding — so `ken bench --alpha-pairs` scores every α against a single build (`--alpha-pairs adaptive,0.0:0.0,…,1.0:1.0`). The earlier shape, one `ken bench` process per α, rebuilt 41 identical indexes eleven times: query time is ~0.4 ms, so essentially the entire run was rebuilding an index that didn't change. Two passes over the corpus, not thirteen — and every curve point sees the byte-identical index, so a curve can't pick up drift between two builds. Verified against the slow path: identical curves and holdout numbers.
- **Then one holdout evaluation.** Take the per-class argmax from the tune half, run that one pair on the holdout half, and compare against the shipped pair on the same half. The baseline arm runs α **unpinned**, exercising the shipped adaptive path itself, so the comparison can't be corrupted by the pinning plumbing.
- **Ties go to the shipped constant.** The symbol curve saturates outright on some splits (every grid point identical to 4dp). Without this rule, an every-point-equal curve hands the argmax to whichever extreme the sort visited first, and the report claims α=0.0 was "tuned" on the strength of no evidence at all.

### Reading the result honestly

ken's retrieval is deterministic — the same corpus at the same α reproduces the same ranking, so there is **no run-to-run jitter to average away**. The uncertainty is sampling: which repos landed in the holdout and which queries they carry. Two separate bars therefore apply:

1. **Materiality** — is the delta big enough to care about? The threshold used is ±0.005 NDCG, the tightest agreement band reported anywhere in this document (per-language Python vs semble).
2. **Distinguishability** — is it separable from zero at all? Both arms score the *same* queries, so the right statistic is the **paired** per-query difference and its standard error. This matters more than it sounds: queries differ enormously in difficulty and α moves only a small minority of them, so an unpaired comparison drowns the effect in between-query variance.

The harness reports Δ, its paired SE, the t statistic, and — the number that makes a small mean interpretable — **how many queries α moved at all**. A delta that clears bar 1 but not bar 2 is reported as indistinguishable from zero, not as a finding.

### The parity constraint

**α = (0.3, 0.5) remains the reference the ken-vs-semble comparison is run at**, per this document's "don't tune ken's constants" rule, and it remains what ships. Any tuned pair is a labelled experiment. Changing the shipped default would mean amending the verbatim-port framing itself, which needs its own ADR — a favorable holdout number would be the *start* of that argument, not the end of it. `ken search` deliberately has no α flag for the same reason; the pinning surface exists only on `ken bench`.

### Reproduce

```bash
# One-time: semble checkout + the 63-repo corpus (see "Bootstrap the corpus").
go build -o /tmp/ken ./cmd/ken

# Full experiment: one pass over the tune half (all 11 α against one
# index build) + one over the holdout (both arms, likewise).
python3 bench/semble/run_ken.py --ken /tmp/ken --mode hybrid --alpha-sweep

# Re-evaluate a known pair on the same deterministic holdout — skips the tune pass.
python3 bench/semble/run_ken.py --ken /tmp/ken --mode hybrid --alpha-sweep --alpha-argmax 0.3,0.4

# A single pinned run, scored like any other benchmark run.
python3 bench/semble/run_ken.py --ken /tmp/ken --mode hybrid --alpha-nl 0.4
```

Writes `bench/semble/results/alpha-sweep-<mode>.json`: the tune curves, the argmax, the holdout means, the paired per-query differences, the per-query rows for both holdout arms (so a different slice or significance bar can be computed offline without re-running), and a [provenance block](#result-provenance).

Aggregation note: the sweep averages **per query** within a half, not per repo then across repos the way the headline table does — the class slices have very uneven per-repo counts, and a 3-query repo shouldn't weigh as much as a 40-query one. Sweep numbers are comparable within the sweep, not against the published per-language table.

### Results (2026-08-24, `--mode hybrid`, regex chunker, 63 repos / 1,251 queries)

**Tune-half curves** (default 60/40 split: 41 repos, 810 queries — 131 symbol, 679 NL):

| α | symbol NDCG@10 | NL NDCG@10 |
|---:|---:|---:|
| 0.0 | 0.9636 | 0.8096 |
| 0.1 | 0.9667 | 0.8208 |
| 0.2 | 0.9667 | 0.8263 |
| **0.3** | **0.9669** ← shipped, and the argmax | 0.8312 |
| 0.4 | 0.9668 | 0.8370 |
| **0.5** | 0.9635 | **0.8404** ← shipped |
| 0.6 | 0.9642 | **0.8412** ← argmax |
| 0.7 | 0.9640 | 0.8377 |
| 0.8 | 0.9637 | 0.8337 |
| 0.9 | 0.9595 | 0.8282 |
| 1.0 | 0.9550 | 0.7985 |

**α_symbol: flat, and 0.3 is never meaningfully beaten.** Across three splits the tune argmax lands on 0.3, 0.3, and 0.4 — but the top three grid points are separated by ≤0.0005 NDCG in every case, so which one "wins" is decided in the fourth decimal. That is what a flat objective looks like, not a preference. α barely matters for identifier queries, which is what you'd expect when the lexical arm already has an exact match to anchor on.

A useful side effect: on the two splits whose argmax *was* 0.3, pinning it reproduced the adaptive holdout result **exactly**, with 0 of 63 and 0 of 116 symbol queries moving. Since the baseline arm runs α unpinned, that is an end-to-end check that the pinning plumbing resolves to the same weights the shipped path does.

**α_NL = 0.5 sits at the lower edge of a broad plateau.** The tune argmax is 0.6 on all three splits. Whether that beats 0.5 out of sample depends on the split:

| split | tune / holdout | tune argmax | holdout Δ NDCG@10 | t | queries moved | verdict |
|---|---|---|---:|---:|---:|---|
| A — 60/40, default | 41 / 22 repos | (0.3, 0.6) | **+0.0095 ±0.0036** | 2.66 | 59 / 441 | clears both bars |
| B — 40/60, *nested re-cut of A* | 22 / 41 repos | (0.3, 0.6) | +0.0044 ±0.0023 | 1.92 | 88 / 819 | flat |
| C — 60/40, `--split-seed s2` | 41 / 22 repos | (0.4, 0.6) | +0.0042 ±0.0032 | 1.33 | 47 / 431 | flat |

Only split A clears both the materiality and distinguishability bars. B is a **nested re-cut**, not a replication — splits differing only in `--tune-fraction` move the cut point within one `md5(repo_name)` ordering, so B's tune set is a strict subset of A's. C is the genuine resampling check (`--split-seed` salts the ordering; C shares 23 of 41 tune repos and only 4 of 22 holdout repos with A), and it comes back **flat**.

Three checks were run on split A's result before it was written down:

1. **Is it a chunker artifact?** ken's regex chunker natively covers Python/Go/TypeScript/Java/Rust; everything else falls back to the line chunker, and the holdout is heavy with fallback languages. If ragged chunk boundaries were what made extra semantic weight pay, the effect would concentrate there. It doesn't: natively-chunked NL queries gained **+0.0133 ±0.0074** (n=147) versus **+0.0096 ±0.0049** (n=231) for fallback languages — indistinguishable, and native is if anything larger. Per-language the signs go both ways across 19 languages with 1–6 queries moved each: a broad weak effect, not a subgroup artifact.
2. **Did the curve move, or did the sweep find the right α?** The descriptive holdout curve (full grid, scored but never fed to an argmax) peaks at **0.8**, not 0.6, with a 0.6–0.8 plateau at ~0.799–0.800 against 0.7888 for shipped 0.5. The tune half's plateau is 0.4–0.7. The halves agree 0.5 is at or below the plateau's edge but **disagree on where the peak is**, and 0.6 beat 0.5 by only +0.0008 on the tune half versus +0.0110 on the holdout — a 14× gap. The *direction* replicates; the value 0.6 does not.
3. **Does it survive resampling?** No — see split C above.

**Verdict: the shipped pair stays, and "flat around the middle" essentially held.** α_symbol is flat outright. α_NL = 0.5 is defensible but marginally conservative: the held-out gain from 0.6 runs +0.004 to +0.010 across splits, clears materiality on only one of three, and rests on an argmax that moves between halves. That is nowhere near enough to amend a verbatim-port constant — and per the parity constraint above it would need its own ADR even if it were.

The more interesting residue is the instability itself: the optimum drifts with the corpus (the harder half wants more semantic weight), which is the corpus-adaptive-α idea [ADR-013](internal/DECISIONS.md) deprecated. Re-opening it would need a mechanism that predicts α from the corpus *without* peeking at the labels — which this experiment neither provides nor attempted.

## Result provenance

Every result file a bench harness writes carries a `provenance` block: the commit, the chunker, the mode, the α pair, the model's content digest, the corpus revisions, and the `KEN_*` environment. Without it a published number can't be reproduced once the tree moves — six months later a regression and a config change look identical, and there is no way to tell which commit produced which figure. (Raised in the [r/Rag thread follow-ups](internal/rag-thread-followups.md), item 4.)

The block looks like this — trimmed, with the semble bench's 63 corpus entries collapsed to one:

```json
{
  "harness": "bench/semble/run_ken.py",
  "captured_at": "2026-08-24T15:43:35Z",
  "ken": {
    "version": "v1.5.1-0.20260824152625-b03cac12d625",
    "commit": "b03cac12d625faf5588ea6baac6ab6cd1324e8b8",
    "dirty": false,
    "go_version": "go1.27.0",
    "goos": "linux", "goarch": "amd64", "gomaxprocs": 16,
    "deps": {
      "github.com/townsendmerino/aikit": "v1.24.0",
      "github.com/odvcencio/gotreesitter": "v0.51.0"
    }
  },
  "corpora": [
    { "name": "aiohttp", "path": "…/aiohttp", "repo": "…/aiohttp",
      "revision": "3ca0e2…", "dirty": false }
  ],
  "config": {
    "mode": "hybrid", "chunker": "regex",
    "alpha_symbol": 0.3, "alpha_nl": 0.5, "alpha_override": null,
    "top_k": 10, "query_count": 1251,
    "model": { "dir": "~/.ken/model", "sha256": "…", "size_bytes": 33554688 },
    "rerank_model": { "dir": "", "sha256": "", "size_bytes": 0 },
    "extra": { "latency_runs": "5" }
  },
  "env": { "KEN_ENRICH": "on" }
}
```

Four details worth knowing when reading one:

- **`config.alpha_*` is read from the code, not written down.** `search.DefaultAlphas()` supplies the pair, so a result can't claim an α the fusion didn't apply. `alpha_override` is `null` for the shipped adaptive behavior and a number when a harness pins a single α — `null` and `0.0` are different states, which matters for the α sweep.
- **Models are identified by content.** Two machines' `~/.ken/model` can hold different weights at the same path, and that difference moves every semantic number, so the digest is the identity and the path is context. An all-zero block means no model was involved (a bm25 run), not that the field was forgotten.
- **`corpora[].repo` is recorded next to `revision`.** A *generated* corpus (`testdata/bench/coir-csn-python/`, materialized by `scripts/bench_coir.py`) sits inside the ken checkout, so its `revision` is ken's HEAD rather than an upstream pin — only `repo` makes that visible.
- **Credential-shaped env values are redacted.** `KEN_MCP_AUTH_TOKEN` and anything matching `TOKEN`/`SECRET`/`PASSWORD`/`API_KEY` become `[redacted]`, so a result file is safe to paste into an issue.

The Go harnesses share `bench/internal/provenance` (build tag `bench`). `bench/semble/run_ken.py` is Python permanently by design — it reuses semble's own NDCG implementation, see [`bench/semble/README.md`](../bench/semble/README.md) — so it hand-builds the same block, and `bench/internal/provenance/schema_test.go` reflects over the Go struct and fails if the two field sets disagree. `make vet-bench` (also a CI step) runs that check along with `go vet -tags=bench ./bench/...`, so the bench tree can't quietly stop compiling either.

Adding a field means editing both `bench/internal/provenance/provenance.go` and `_PROVENANCE_SCHEMA` in `run_ken.py`; the schema test names whichever side is behind.

## Files

semble bench (this doc's primary reference):

- `bench/semble/run_ken.py` — Python adapter; drives `ken bench` over stdin per repo.
- `bench/semble/results/ken-<mode>.json` — written per run. Gitignored; regenerate at will.
- `bench/semble/results/alpha-sweep-<mode>.json` — the [α-sensitivity](#α-sensitivity--is-03-05-actually-the-right-pair) experiment's curves, holdout comparison, and per-query rows. Gitignored.
- `cmd/ken/main.go` — `ken bench` subcommand that the adapter drives.

CoIR-CSN-Python external bench:

- `scripts/bench_coir.py` — downloads corpus + queries + qrels into `testdata/bench/coir-csn-python/`.
- `bench/ndcg/ndcg.go` + `ndcg_test.go` — pure-Go NDCG@10 helper, unit-tested against the Wikipedia worked example.
- `bench/ndcg/coir_test.go` (build tag `bench`) — the harness.
- `bench/ndcg/results/coir-<chunker>.json` — per-mode NDCG rows + provenance, written per run. Gitignored.
- `testdata/bench/coir-csn-python/` — corpus (280k `.py` files), `queries.jsonl`, `qrels.jsonl`, `summary.json`. Gitignored; ~1 GB on disk.

Token-budget bench (agent-side efficiency vs grep):

- `bench/tokens/tokens.go` + `tokens_test.go` (build tag `bench`) — cl100k_base counter wrapping `pkoukk/tiktoken-go`. Encoder dep is bench-tag-only; never reaches the released binary dep graph.
- `bench/tokens/budget.go` (build tag `bench`) — ken side: per-query, per-K formatted-output token counts + suffix-aware recall.
- `bench/tokens/grep_baseline.go` (build tag `bench`) — `CorpusCache` pre-tokenizes the corpus once; per-query in-memory grep scan, 20K-token per-file cap.
- `bench/tokens/coir_test.go` + `semble_test.go` (build tag `bench`) — per-bench harnesses.
- `bench/tokens/results/{semble,coir}-tokens.json` — written per run. Gitignored.
- `scripts/plot_token_budget.py` — read JSON, emit the markdown tables in this section (plus a one-line provenance footer; it also still reads pre-provenance result files, which were a bare JSON array).

Provenance (all harnesses):

- `bench/internal/provenance/` (build tag `bench`) — the shared block builder; `schema_test.go` pins `run_ken.py`'s copy to it.
- `make vet-bench` — vets the bench tree and runs the provenance + schema tests. A CI step.

## ContextBench CB1 benchmark (agent context retrieval)

[ContextBench](https://github.com/anonymousUser2026/ContextBench) (Li et al., 2026, [arXiv 2602.05892](https://arxiv.org/abs/2602.05892)) measures context retrieval for coding agents across issue-resolution tasks with human-annotated gold context line spans. **CB1** is the pure retrieval-only track: evaluating how well code-search engines retrieve relevant context without an LLM in the loop, under fixed token budgets (2,048, 8,192 primary, 16,384 tokens counted via `cl100k_base`).

The harness (`bench/contextbench/`, `//go:build bench`) implements:
- **`G`**: Tokenized grep baseline (extracts identifiers from issue statement, ranks files by distinct matches, files packed top-down).
- **`B`**: ken BM25 mode (regex chunker).
- **`K`**: ken default hybrid search (`Flat` ANN + Model2Vec + BM25, regex chunker).
- **`KT`**: ken hybrid with the tree-sitter chunker.
- External adapters for LEANN (`L1`, `L2`).

### S53 results (53 SWE-bench Pro tasks committed in LEANN benchmark)

The `S53` subset comprises the 53 SWE-bench Pro issue-resolution tasks across 7 repositories (`ansible/ansible`, `internetarchive/openlibrary`, `qutebrowser/qutebrowser`, `flipt-io/flipt`, `NodeBB/NodeBB`, `element-hq/element-web`, `future-architect/vuls`) and 3 languages (Python, Go, JavaScript/TypeScript).

Evaluated with ContextBench's official `evaluate.py` via `bench/contextbench/cmd/cb -slice=S53`:

| Arm | Budget | Line Coverage | Symbol Coverage | File Coverage | Line Precision | Tokens to Gold Line | Build Time (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|
| **G** (grep) | 2,048 | 0.0067 | 0.0000 | 0.0244 | 0.0007 | 0.0 | 0.0 |
| **G** (grep) | 8,192 | 0.0071 | 0.0000 | 0.0251 | 0.0010 | 898.6 | 0.0 |
| **G** (grep) | 16,384 | 0.0200 | 0.0087 | 0.0400 | 0.0053 | 5,140.5 | 0.0 |
| **B** (bm25) | 2,048 | 0.0780 | 0.0967 | 0.2152 | 0.1244 | 537.6 | 1,231.3 |
| **B** (bm25) | 8,192 | 0.1406 | 0.1565 | 0.2853 | 0.0649 | 1,603.2 | 1,231.3 |
| **B** (bm25) | 16,384 | 0.1863 | 0.1996 | 0.3400 | 0.0443 | 2,541.8 | 1,231.3 |
| **K** (hybrid) | 2,048 | 0.0892 | 0.1262 | 0.2890 | 0.1337 | 487.6 | 1,497.8 |
| **K** (hybrid) | 8,192 | **0.1686** | **0.2124** | **0.5209** | **0.0700** | **960.8** | 1,497.8 |
| **K** (hybrid) | 16,384 | 0.2305 | 0.2833 | 0.6186 | 0.0467 | 1,797.5 | 1,497.8 |
| **KT** (treesitter) | 2,048 | 0.0881 | 0.1545 | 0.2823 | 0.1319 | 408.0 | 2,977.9 |
| **KT** (treesitter) | 8,192 | **0.1653** | **0.2539** | **0.5153** | **0.0691** | **924.6** | 2,977.9 |
| **KT** (treesitter) | 16,384 | 0.2054 | 0.2958 | 0.5925 | 0.0437 | 1,144.3 | 2,977.9 |

> **Metric notes:**
> - **`Tokens to Gold Line` is conditional on retrieving a gold line:** it averages `TokensToFirstGoldLine` over tasks where at least one gold line was packed within the budget (`TokensToFirstGoldLine >= 0`; `cmd/cb` prints `GoldFound` `found/N` beside `TokensToGold`). Because an arm that retrieves gold on more tasks includes harder, deeper-ranked hits in its average (while `G` at 2,048 tokens matched a gold line on only 1 of 53 tasks at offset `0.0`), always read `Tokens to Gold Line` alongside `Line Coverage` / `File Coverage`.
> - **`AUCCov` in CB1 JSONL output:** because CB1 is single-turn retrieval (each task emits one `traj_data` step containing the budget-packed chunks), `evaluate.py`'s trajectory `auc_line` equals final `line_coverage`.
> - **`PeakFootprintBytes` in JSONL output:** reports `syscall.Getrusage(RUSAGE_SELF).Maxrss`, which is the process-wide cumulative high-water mark across tasks/arms in the batch run rather than per-task isolated RSS.

### Paired bootstrap differences (Primary budget: 8,192 tokens, 10,000 resamples, seed 42)

| Comparison | Metric | Budget | Mean Delta (A − B) | 95% Bootstrap CI | N Tasks |
|---|---|---:|---:|---|---:|
| K − B | line_coverage | 8192 | +0.0280 | [-0.0225, +0.0782] | 53 |
| KT − K | line_coverage | 8192 | -0.0033 | [-0.0198, +0.0113] | 53 |
| K − G | line_coverage | 8192 | +0.1615 | [+0.1182, +0.2074] | 53 |

### Breakdown by language at 8,192 tokens

| Language | Tasks | Arm G (Line / File / Sym) | Arm B (Line / File / Sym) | Arm K (Line / File / Sym) | Arm KT (Line / File / Sym) |
|---|---:|---|---|---|---|
| **Go** | 6 | 0.0060 / 0.0198 / 0.0000 | 0.0879 / 0.1109 / 0.0784 | **0.3036** / **0.5578** / 0.4472 | **0.3125** / 0.5568 / **0.5096** |
| **JavaScript** | 4 | 0.0012 / 0.0139 / 0.0000 | 0.0030 / 0.0723 / 0.0000 | **0.0990** / **0.3088** / 0.0639 | **0.1061** / 0.2861 / **0.1164** |
| **Python** | 43 | 0.0078 / 0.0269 / 0.0000 | 0.1607 / 0.3295 / 0.1819 | 0.1562 / **0.5354** / 0.1935 | 0.1503 / 0.5309 / **0.2310** |

### Key takeaways

1. **File Coverage & Recall Advantage**: At 8,192 tokens, default hybrid `K` achieves **52.1% file coverage** vs **28.5% for BM25** (an 83% relative increase in retrieving the relevant files). Among tasks where a gold line was retrieved, the first gold line is reached in **960.8 tokens** on average for `K` vs **1,603.2 tokens** for BM25.
2. **Structural Chunking**: Tree-sitter chunking (`KT`) substantially improves **symbol/block coverage** (+4.15% overall, +6.24% in Go, +5.25% in JS, +3.75% in Python), while line coverage is essentially indistinguishable from regex chunking (−0.33%).
3. **Grep Baseline**: Whole-file grep severely exhausts token budgets on multi-thousand line files, resulting in only 0.71% line coverage at 8k tokens.

### Provenance block

```json
{
  "harness": "bench/contextbench",
  "captured_at": "2026-10-29T00:56:25Z",
  "ken": {
    "version": "v1.12.0",
    "commit": "574b7d9121d7fceb702d8058809a3189fe8dfe75",
    "go_version": "go1.27.3",
    "goos": "darwin",
    "goarch": "arm64",
    "gomaxprocs": 8,
    "deps": {
      "github.com/odvcencio/gotreesitter": "v0.56.0",
      "github.com/pkoukk/tiktoken-go": "v0.1.8",
      "github.com/townsendmerino/aikit": "v1.74.0",
      "github.com/townsendmerino/aikit/chunk/treesitter": "v1.2.0"
    }
  },
  "corpora": [],
  "config": {
    "alpha_symbol": 0.3,
    "alpha_nl": 0.5
  }
}
```

### Lite registration (committed before the run, 2026-10-29)

Registered on branch `cb1-lite` before any Lite task ran, per the CB1 design (tack `docs/research/contextbench-leann-2026-10-28.md` §4.2, §8.1).

- **Slice.** ContextBench-Lite: all 500 rows of `Context-Bench/data/contextbench_verified.parquet` at ContextBench commit `cd5f62e4f3a426ed2a497ad7d1584e1c4b219058` (58 repositories; Python 266, TypeScript 66, JavaScript 60, Go 40, C 23, Rust 20, Java 15, C++ 10; Verified 174, Multi 156, Poly 116, Pro 54). Gold from the same file.
- **Arms.** `G`, `B`, `K`, `KT` as above, paired on every task. Budgets 2,048, 8,192 (primary) and 16,384 cl100k tokens. No LEANN arm on Lite (L100 is a separate slice).
- **Decided here: `K` against `B`**, line coverage at 8,192 tokens, mean paired difference over the 500 tasks, 95% paired bootstrap interval (10,000 resamples, seed 42, as S53).
- **Margin `m = 0.028`** line coverage. From the 5-task pilot's paired standard deviation of `K − B` at 8,192 tokens (0.1935): with n = 500, SE = 0.0087 and the interval's half-width is 0.0170; `m = (1.96 + 1.28) × SE` gives an equal pair of arms an 80% chance of landing inside ±m, and the "K ahead" rule 80% power at a true difference of `m + 2.80 × SE = 0.052`. The pilot is 5 Go tasks; if Lite's own SD differs, the run reports what m it implies, but m stays 0.028.
- **Outcomes.**
  - lower bound above +0.028: **K ahead of B** — ken's semantic arm adds line coverage on human-annotated gold at this budget;
  - upper bound below −0.028: **B ahead of K** — recorded; a retrieval investigation becomes an owner decision (ken treats retrieval as closed for 1.0);
  - interval inside ±0.028: **no measured difference at n = 500**;
  - anything else (the interval crosses +m or −m): **not settled at n = 500**; no claim either way.
- **Reported, not decided:** `KT − K` and `K − G` with intervals; symbol and file coverage, line precision, tokens to the first gold line; every metric by language, source and repository.
- **Validity.** The run counts only if every one of the 500 tasks scores on all four arms and three budgets (6,000 records); a task that fails is retried, never dropped. G, B, K and KT must stay bit-reproducible: one Lite task re-run must match its records byte for byte (timings and provenance aside).
- **Amendment (before the run, 2026-10-29): enrichment parse budget.** A 6-task timing sample found three matplotlib C++ files (`src/ft2font_wrapper.cpp`, `src/_backend_agg_wrapper.cpp`, `src/tri/_tri_wrapper.cpp`) whose Arm B enrichment parse does not finish within 60 s (the gotreesitter slowdown family of [gotreesitter#1100](https://github.com/odvcencio/gotreesitter/issues/1100)); every other C/C++ file in that tree parses in ≤ 191 ms. The harness's `engine.Open` path leaves the budget off, so a matplotlib task would take tens of minutes per arm. Lite therefore runs with `KEN_ENRICH_FILE_BUDGET_MS=2000`, ken's shipped CLI default ([ADR-044](internal/DECISIONS.md#adr-044-cli-default-enrichment-parse-budget-build-index-excepted)); each record carries `parse_budget_skips` and the run log names each skipped file. A skip is wall-clock and so load-dependent; it reproduces only while the skipped file stays far past 2 s, which the 191 ms / >60 s gap supports. The 5-task pilot is byte-identical with and without the budget (no flipt file approaches it), so this does not change S53-style results where nothing is skipped. (`KT`'s chunker already runs gotreesitter with aikit's default 1 s parse timeout, as in S53.)
- **Amendment 2 (2026-10-29 16:45, after a first launch was stopped at 92/500, before any result was read).** On a shared box (another session's builds pushed load to ~7), `src/_backend_agg.h` in some matplotlib trees crossed the 2 s budget on some arms and not others, which the per-record skip counts exposed; a parse that takes ≤ 0.2 s alone took over 2 s under that load. The budget is raised to **10 s**: under load the slowest legitimate C/C++ file measured 1.6 s and the three pathological files still exceed 60 s, and one matplotlib task then re-ran byte-identical under load (the same three files skipped on every arm). The 92 tasks of the stopped launch are discarded; Lite restarts from task 1.
- **Launch 2 stopped at 6/500 (17:15), cause found.** mbp2's CPU is pinned at 400 MHz (of 3.9 GHz): the battery reads 3% and "Not charging" with AC online and `charge_control_end_threshold=0`, and the SMC holds the clock at minimum. Builds ran 3–10× slower from task 1. This throttling most likely also caused launch 1's slowdown and the header crossing the budget from about 15:20 on (amendment 2 above attributed it to another session's load; both were present). A 10× slower clock makes even a 10 s budget borderline, so no record made while throttled is used. Lite resumes from task 1 once the clock is back at full speed; the six throttled tasks are discarded.
- **KT is not bit-reproducible on this box.** Over seven pilot runs (quiet and loaded, budgets off, 2 s and 10 s, KT chunker timeout 1 s and 10 s), `G`, `B` and `K` produced identical records every time; `KT` produced three different outputs, each differing from the others on one task's 8,192 / 16,384 records. A 10 s chunker timeout did not remove the variation, so it is not only aikit's 1 s per-parse timeout (which S53 also ran under). KT stays at aikit's default, as in S53, is reported only, and its flip rate is measured in the reproducibility check below. The validity rule's byte-for-byte condition applies to `G`, `B` and `K`.
- **Run.** On mbp2 (Linux x86_64, 8 cores), serially, holding goinfer's timing lock (build times are reported, not decided on; other sessions' unlocked builds can still load the box, so build times are indicative only). Estimated wall time about 6 hours (15 s + 0.95 s per MB of base tree; Lite's trees total 13.8 GB; matplotlib's tasks add about 40 s each for the budget skips).
  `KEN_ENRICH_FILE_BUDGET_MS=10000 cb -tasks …/contextbench_verified.parquet -gold …/contextbench_verified.parquet -slice Lite -arms G,B,K,KT -resume -evaluator-checkout -out cb1_lite.jsonl`

### Lite results (N = 500, mbp2, 2026-10-29/30)

Run of the registration above: launch 3, started 18:29 PDT on 2026-10-29, finished 03:45 PDT on 2026-10-30, with three resumes after power stops (charger and throttling on mbp2; a power watcher stopped the run and it resumed from the last completed task). All 500 tasks scored on all four arms and three budgets (6,000 records, 0 evaluator errors). One task (#15) was dropped and re-run because its window touched a 400 MHz clock sample.

**Validity checks (registered before the run).**
- *Parse-budget skips.* Every record's skips are files that do not parse within 60 s alone at full clock (3.8 GHz): the three matplotlib C++ wrappers (17 tasks), `include/nlohmann/detail/json_pointer.hpp` and `include/nlohmann/detail/meta/type_traits.hpp` (2 nlohmann/json tasks), `benchmark/bench_dom_api.cpp` (2 simdjson tasks). The same files were skipped on B, K and KT for each task. So no G/B/K record depends on the clock speed during the run.
- *Byte-for-byte re-run.* Nine tasks (one per language, plus a matplotlib, a django and an nlohmann/json task) re-run after the Lite run: all 108 records identical to the run's (timings and provenance aside), KT included. KT flipped in pilot runs on a loaded box (above); on this sample it did not.

**Headline (8,192 tokens, mean over 500 tasks).**

| Arm | Budget | Line Coverage | Symbol Coverage | File Coverage | Line Precision | Tokens to Gold Line | Gold reached | Build Time (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| **G** (grep) | 2,048 | 0.0387 | 0.0577 | 0.0341 | 0.0044 | 0.0 | 44/500 | 0 |
| **G** (grep) | 8,192 | 0.0461 | 0.0647 | 0.0412 | 0.0041 | 910.7 | 51/500 | 0 |
| **G** (grep) | 16,384 | 0.0612 | 0.0822 | 0.0580 | 0.0037 | 3,332.9 | 64/500 | 0 |
| **B** (bm25) | 2,048 | 0.1011 | 0.1472 | 0.2305 | 0.0569 | 459.0 | 141/500 | 6,117 |
| **B** (bm25) | 8,192 | **0.1852** | 0.2383 | 0.3530 | **0.0299** | 1,966.3 | 217/500 | 6,117 |
| **B** (bm25) | 16,384 | **0.2489** | 0.3060 | 0.4466 | 0.0210 | 3,959.0 | 268/500 | 6,117 |
| **K** (hybrid) | 2,048 | 0.1029 | **0.1772** | **0.3573** | 0.0520 | 448.9 | 185/500 | 7,724 |
| **K** (hybrid) | 8,192 | 0.1588 | 0.2421 | **0.5061** | 0.0244 | 1,490.8 | 252/500 | 7,724 |
| **K** (hybrid) | 16,384 | 0.2012 | 0.2972 | **0.5987** | 0.0166 | 2,865.0 | 291/500 | 7,724 |
| **KT** (treesitter) | 2,048 | 0.0953 | 0.1749 | 0.3425 | 0.0455 | 463.9 | 181/500 | 18,431 |
| **KT** (treesitter) | 8,192 | 0.1577 | **0.2486** | 0.5070 | 0.0238 | 1,858.5 | 264/500 | 18,431 |
| **KT** (treesitter) | 16,384 | 0.1843 | 0.2898 | 0.5903 | 0.0155 | 2,863.6 | 290/500 | 18,431 |

Build times are on mbp2 with other sessions sharing the box and with throttling stops; indicative only. `G` keeps its top whole file even past the budget (the registered "top chunk is always kept" rule), so its 8,192-token records used 54,791 tokens on average.

**Decided: `K − B`, line coverage at 8,192 tokens** (harness bootstrap, 10,000 resamples, seed 42):

| Comparison | Metric | Budget | Mean Delta (A − B) | 95% Bootstrap CI | N Tasks |
|---|---|---:|---:|---|---:|
| K − B | line_coverage | 8192 | −0.0263 | [−0.0473, −0.0056] | 500 |
| KT − K | line_coverage | 8192 | −0.0011 | [−0.0136, +0.0112] | 500 |
| K − G | line_coverage | 8192 | +0.1127 | [+0.0866, +0.1391] | 500 |

**Outcome under the registered rule: not settled at n = 500.** The interval [−0.0473, −0.0056] crosses −m (−0.028): it is neither inside ±m nor wholly below −m. It does exclude zero on B's side: at this budget BM25 retrieves slightly more gold lines than ken's hybrid, by about 0.026 line coverage. Lite's own paired SD (0.237, against the pilot's 0.194) implies m = 0.034, which gives the same reading.

**Reported (not decided): the rest of the K − B picture** (Python bootstrap, numpy, 10,000 resamples, seed 42; win/tie/loss over tasks):

| K − B | 2,048 | 8,192 | 16,384 |
|---|---|---|---|
| line coverage | +0.0018 [−0.017, +0.021], 98/319/83 | −0.0263 [−0.047, −0.006], 103/276/121 | −0.0477 [−0.071, −0.024], 110/237/153 |
| file coverage | +0.1268 [+0.093, +0.160], 153/312/35 | **+0.1532 [+0.124, +0.183], 174/305/21** | +0.1521 [+0.125, +0.180], 174/307/19 |
| symbol coverage | +0.0300 [+0.008, +0.052] | +0.0038 [−0.019, +0.026] | −0.0087 [−0.034, +0.016] |
| line precision | −0.0049 [−0.014, +0.004] | −0.0055 [−0.009, −0.002] | −0.0045 [−0.007, −0.002] |

ken's hybrid finds the right files far more often than BM25 (file coverage +0.15 at every budget ≥ 8,192, winning 174 tasks to 21) and reaches a gold line within budget on more tasks (252 against 217 at 8,192), but fills the budget with fewer gold lines once the files are found. The deficit is concentrated in Python (−0.065 [−0.095, −0.036], 266 tasks) and in SWE-bench Verified (−0.061 [−0.098, −0.025], 174 tasks); ken is ahead on JavaScript (+0.052 [+0.011, +0.109]) and TypeScript (+0.055 [+0.008, +0.109]); Go, Rust, Java, C and C++ intervals include zero. Why ken trades line coverage for file coverage is not measured here; a likely candidate is the ranker's file-saturation decay and file-coherence boosts (DESIGN §7), which spread a budget across files, but CB1 records do not carry per-chunk hits, so this is a hypothesis, not a finding.

`KT − K` (the chunker) is flat at 8,192 (−0.001 [−0.014, +0.011]) and slightly negative at 16,384 (−0.017 [−0.031, −0.003]); C is the one language leaning against tree-sitter (−0.044 [−0.118, +0.006], 23 tasks). Both ken arms and BM25 are far ahead of grep at every budget (`K − G` +0.113 [+0.087, +0.139] at 8,192).

**By language at 8,192 tokens (Line / File / Sym)**

| Language | Tasks | G | B | K | KT |
|---|---:|---|---|---|---|
| c | 23 | 0.0000 / 0.0000 / 0.0435 | 0.0829 / 0.2362 / 0.2040 | 0.1236 / 0.5073 / 0.1905 | 0.0793 / 0.4291 / 0.1591 |
| cpp | 10 | 0.0609 / 0.0333 / 0.1000 | 0.2044 / 0.4095 / 0.3838 | 0.1965 / 0.6810 / 0.3971 | 0.1677 / 0.6083 / 0.3035 |
| go | 40 | 0.1868 / 0.1618 / 0.1695 | 0.2804 / 0.5601 / 0.2641 | 0.2219 / 0.6687 / 0.2555 | 0.2249 / 0.6904 / 0.3084 |
| java | 15 | 0.0641 / 0.0667 / 0.0926 | 0.1646 / 0.3513 / 0.2258 | 0.1298 / 0.5474 / 0.2247 | 0.1372 / 0.5379 / 0.2365 |
| javascript | 60 | 0.0023 / 0.0122 / 0.0000 | 0.0877 / 0.1304 / 0.0995 | 0.1402 / 0.2568 / 0.1586 | 0.1451 / 0.2854 / 0.1693 |
| python | 266 | 0.0378 / 0.0335 / 0.0360 | 0.2270 / 0.4216 / 0.2755 | 0.1618 / 0.5694 / 0.2598 | 0.1624 / 0.5675 / 0.2604 |
| rust | 20 | 0.1757 / 0.1332 / 0.2480 | 0.1922 / 0.4508 / 0.2514 | 0.1622 / 0.7047 / 0.2401 | 0.1611 / 0.7011 / 0.2375 |
| typescript | 66 | 0.0047 / 0.0076 / 0.1162 | 0.0827 / 0.1559 / 0.1879 | 0.1376 / 0.2828 / 0.2376 | 0.1394 / 0.2998 / 0.2659 |

**By source at 8,192 tokens (Line / File / Sym)**

| Source | Tasks | G | B | K | KT |
|---|---:|---|---|---|---|
| Multi | 156 | 0.0801 / 0.0662 / 0.1355 | 0.1690 / 0.3459 / 0.2533 | 0.1719 / 0.5254 / 0.2560 | 0.1712 / 0.5166 / 0.2737 |
| Poly | 116 | 0.0339 / 0.0356 / 0.0397 | 0.1410 / 0.2377 / 0.1628 | 0.1147 / 0.3582 / 0.1985 | 0.1209 / 0.3698 / 0.2019 |
| Pro | 54 | 0.0097 / 0.0209 / 0.0040 | 0.1452 / 0.2650 / 0.1409 | 0.1469 / 0.4457 / 0.1634 | 0.1465 / 0.4481 / 0.1949 |
| Verified | 174 | 0.0350 / 0.0289 / 0.0369 | 0.2415 / 0.4634 / 0.3054 | 0.1803 / 0.6063 / 0.2832 | 0.1738 / 0.6082 / 0.2740 |

`K − B` line coverage at 8,192 by source: Multi +0.003 [−0.035, +0.041], Poly −0.026 [−0.069, +0.015], Pro +0.002 [−0.049, +0.050], Verified −0.061 [−0.098, −0.025]. The largest single-repository contributions to the deficit are django/django (80 tasks; B 0.320, K 0.291), sympy/sympy (29; B 0.264, K 0.104) and huggingface/transformers (34; B 0.185, K 0.066); per-repository means for all 58 repositories are in `cmd/cb -breakdown` output.

**Relation to S53.** On S53 (53 SWE-bench Pro tasks), `K − B` was +0.0280 [−0.0225, +0.0782]; on Lite's 54 Pro tasks it is +0.0017 [−0.049, +0.050]. Neither contradicts the other; the Lite shortfall comes from the SWE-bench Verified Python repositories, which S53 does not contain.

**Reproduce.** The evaluator lives outside the tree (ContextBench has no license): ContextBench at `cd5f62e4`, Python 3.10.19 with `tree-sitter==0.20.4`, `tree-sitter-languages==1.10.2`, `pandas==2.3.3`, `pyarrow==25.0.1`, `unidiff==1.0.1`, `datasets==4.8.4`, `tqdm==4.67.3`; model potion-code-16M (`model.safetensors` sha256 `ca6159081a6e96cebe4ad878e5e8437bfccc761e8db16223370149cd2faa6c0b`); `contextbench_verified.parquet` sha256 `e9dcfd504cbfb849ac815a79040c793d0d92f94eecc9b5a4ee3e1445a2f8a791`. Harness at ken `3ba12e2` (branch `cb1-lite`), built with `go build -tags bench ./bench/contextbench/cmd/cb`, run as in the registration with `-cache`, `-python`, `-cb-dir` and `-model-dir` pointing at that environment, `-evaluator-checkout` filling the cache, and `-breakdown` for the tables. Records: `cb1_lite.jsonl` (6,000 lines) and the run, power and re-run logs are kept outside the repository on mbp2 (`~/cb/lite/`).

### Lite diagnostic registration: does ken's ranking pipeline spread the budget? (committed before the run, 2026-10-30)

Follow-up chosen by Francis (2026-10-30 05:58) to the Lite result above (K − B not settled; K ahead on file coverage, behind on line coverage). A diagnostic, not a decision about ken's ranking: nothing here changes ken's ranking, and any change it might suggest is an owner decision (ken treats retrieval as closed for 1.0).

- **Question.** `--mode bm25` (arm B) is raw BM25 with no rerank; arm K adds both the semantic arm and ken's rerank pipeline (file-coherence boost, query boosts, path penalties, file-saturation decay with threshold 1 and decay 0.5). Does the rerank pipeline spread a budget across more files at the cost of depth within the gold files, and does that account for K's line-coverage deficit against B?
- **Arms.** `B` (as Lite), `K` (as Lite), and **`BR`**: BM25 candidates through ken's full hybrid pipeline with the semantic weight pinned to 0 (`search.Index.SearchModeAlphas` with α = {0, 0}, the existing α-sensitivity seam; bench-only arm). Seam check before registering: the same code path with the shipped α (`KA`) reproduced Lite's `K` records byte for byte on two tasks. So `BR − B` is the pipeline's effect over BM25 alone, and `K − BR` is the semantic arm's effect inside the pipeline.
- **Tasks.** 50 of Lite's 174 SWE-bench Verified Python tasks: `numpy.random.default_rng(42).choice(sorted ids, 50, replace=False)` (list sha256 `09d06f0b…26de7`; django 22, sympy 8, scikit-learn 5, matplotlib 5, sphinx 4, xarray 4, pylint 1, pytest 1). Budgets 2,048, 8,192 (primary) and 16,384; per-chunk packed hits saved (`cmd/cb -save-hits`).
- **Metrics per task (8,192 primary).** `LC` line coverage (official evaluator); `NF` distinct files in the packed hits; `GF` gold files touched; `CPG` packed chunks per touched gold file; `DEPTH` gold lines covered ÷ gold lines in the touched gold files (tasks where both arms touch at least one gold file). Paired differences with 95% bootstrap intervals (numpy, 10,000 resamples, seed 42).
- **Outcomes.**
  - **Pipeline spreads:** `BR − B` has `NF` lower bound > 0 and `DEPTH` upper bound < 0, with mean `LC` < 0. It *accounts for most of K's deficit* if mean `BR − B` LC is at least half of mean `K − B` LC on these 50 tasks (same sign); the ratio is reported with its interval.
  - **Semantic arm, not the pipeline:** `BR − B` fails the first condition (NF interval includes 0, or mean LC ≥ 0) while `K − BR` LC has upper bound < 0.
  - **Mixed or neither:** anything else, reported as such.
- **Validity.** All 50 tasks × 3 arms × 3 budgets scored; the B and K records must match Lite's byte for byte (a second reproducibility check); budget skips only on the known >60 s files. Run serially on mbp2 under goinfer's timing lock, `KEN_ENRICH_FILE_BUDGET_MS=10000`, estimated 40 minutes.

### Lite diagnostic results (2026-10-30)

Run of the registration above on mbp2, 07:29–07:53 PDT under goinfer's timing lock: 450 records (50 tasks × B, BR, K × 3 budgets), 0 errors, budget skips only on the three known matplotlib C++ files. Validity: the B and K records match Lite's byte for byte (300 of 300).

**Means at 8,192 tokens (50 tasks).** `NF` distinct files in the packed result, `GF` gold files touched, `CPG` packed chunks per touched gold file, `DEPTH` gold lines covered ÷ gold lines in the touched gold files, `GTOK` share of packed tokens in gold files.

| Arm | LC | NF | GF | CPG | DEPTH | GTOK |
|---|---:|---:|---:|---:|---:|---:|
| B (raw BM25) | 0.2077 | 13.96 | 0.68 | 2.64 | 0.457 | 0.083 |
| BR (BM25 + ken pipeline) | 0.1787 | 19.46 | 0.98 | 1.19 | 0.253 | 0.048 |
| K (hybrid + ken pipeline) | 0.1954 | 21.26 | 1.00 | 1.28 | 0.275 | 0.052 |

**Paired differences at 8,192** (numpy bootstrap, 10,000 resamples, seed 42; `CPG`/`DEPTH` over tasks where both arms touch a gold file):

| | LC | NF | GF | CPG | DEPTH |
|---|---|---|---|---|---|
| BR − B (pipeline) | −0.029 [−0.098, +0.040] | **+5.50 [+4.20, +6.66]** | +0.30 [+0.14, +0.48] | **−1.36 [−2.22, −0.59]** (n=23) | **−0.109 [−0.217, −0.011]** (n=23) |
| K − BR (semantic arm) | +0.017 [−0.017, +0.060] | +1.80 [+1.22, +2.40] | +0.02 [−0.10, +0.14] | +0.09 [+0.02, +0.18] (n=35) | +0.007 [−0.025, +0.039] (n=35) |
| K − B | −0.012 [−0.086, +0.064] | +7.30 [+6.14, +8.44] | +0.32 [+0.12, +0.52] | −1.26 [−2.14, −0.50] (n=23) | −0.134 [−0.242, −0.038] (n=23) |

The same pattern holds at 2,048 (BR − B: NF +0.94 [+0.62, +1.26], DEPTH −0.141 [−0.292, −0.002]) and 16,384 (NF +11.8 [+9.6, +13.8], DEPTH −0.083 [−0.150, −0.013]).

**Outcome under the registration: "pipeline spreads".** With BM25 held fixed, ken's rerank pipeline packs 5.5 more files into 8,192 tokens, about one chunk per gold file instead of 2.6, and covers less of each gold file it touches (DEPTH −0.11). In exchange it touches more gold files (+0.30). The semantic arm does not cause the trade: inside the pipeline it adds files but leaves depth and line coverage unchanged within noise.

The second clause ("accounts for most of K's deficit") is met by the letter of the rule (BR − B LC −0.029 against K − B LC −0.012, same sign, ratio 2.36) but **is not informative**: on this 50-task sample K − B is near zero (−0.012 [−0.086, +0.064], against −0.061 over all 174 Verified Python tasks), so the ratio's interval is [−8.1, +9.3]. What the sample does show is direction. Line coverage drops when the pipeline is added (−0.029) and partly comes back when the semantic arm is added (+0.017). So the semantic arm offsets some of the pipeline's line cost and is not its source.

**Reading.** The +file / −line trade on Lite comes from ken's rerank pipeline, whose file-saturation decay (threshold 1, decay 0.5: a file's second chunk counts half, its third a quarter) and file-coherence boost spread a ranked list across files. That suits ranked search (semble's design target: one good chunk per file in the top 10) and gets an agent to more of the right files. A single budget-filling call rewards stacking chunks from one file, which raw BM25 does. Which component (saturation, coherence boost, path penalties, query boosts) carries the effect is not separated here; that would need ablating ken's constants, which this diagnostic did not do.

### Lite ablation registration: which rerank stage spreads the budget? (committed before the run, 2026-10-30)

Chosen by Francis (2026-10-30 08:23, option C) after the diagnostic above. Bench-only: ken's shipped ranking is unchanged ([ADR-050](internal/DECISIONS.md#adr-050-ranking-may-diverge-from-the-verbatim-semble-port) now allows a divergence, but none is made here; any proposal goes to Francis as a decision).

- **Question.** The diagnostic showed ken's rerank pipeline spreads a budget across files. Which stage does it: the file-saturation decay (threshold 1, decay 0.5) or the file-coherence boost (`boostMultiChunkFiles`, +0.2 × max score scaled by the file's share)? And does switching one off recover line coverage, at what cost in file coverage?
- **Seam.** `search.RankAblation{NoFileSaturation, NoCoherenceBoost}` through `Index.SearchModeAblated`; the zero value is the shipped pipeline. Checks before registering: unit tests (saturation off leaves same-file scores undecayed; coherence off lowers the boosted chunk), and arm `KA` (zero ablation through the new path) reproduced Lite's `K` records byte for byte on two tasks.
- **Arms.** `KNS` = K with saturation off; `KNC` = K with the coherence boost off. Each separately, both against `K` (records reused from the diagnostic run, which matched Lite's byte for byte), with `B` reported for reference.
- **Tasks and metrics.** The diagnostic's 50 Verified Python tasks (same list, sha256 `09d06f0b…26de7`), budgets 2,048 / 8,192 (primary) / 16,384, hits saved; `LC`, `NF`, `GF`, `CPG`, `DEPTH` as in the diagnostic, plus the evaluator's file coverage `FC`. Paired bootstrap 95% intervals (numpy, 10,000 resamples, seed 42).
- **Outcomes, per stage X (X-off − K at 8,192).**
  - **X carries the spread:** `NF` upper bound < 0 and `DEPTH` lower bound > 0.
  - **X costs lines:** `LC` lower bound > 0 (switching X off recovers line coverage). At n = 50 this needs about +0.04; a smaller gain shows as an interval including 0 and is reported as such.
  - **X earns files:** `FC` upper bound < 0 (switching X off loses file coverage).
- **What each would mean (for the proposal that follows, not decided here).** X carries the spread and costs lines without earning files → X is a candidate for a ranking divergence, gated on full Lite plus semble's NDCG check. X carries the spread and earns files → a trade that makes a budget-packing mode the candidate, not a default change. Neither stage carries it alone → the spread comes from their interaction or from the path penalties or query boosts, and no single-stage change is proposed.
- **Run.** Serially on mbp2 under goinfer's timing lock, `KEN_ENRICH_FILE_BUDGET_MS=10000`, about 30 minutes.

### Lite ablation results (2026-10-30)

Run of the registration above on mbp2, 08:27–08:44 PDT under goinfer's timing lock: 300 records (50 tasks × KNS, KNC × 3 budgets), 0 errors, budget skips only on the three known matplotlib C++ files. `K` and `B` records are the diagnostic's (byte-identical to Lite).

**Means at 8,192 tokens (50 tasks; `FC` = evaluator file coverage).**

| Arm | LC | FC | NF | GF | CPG | DEPTH |
|---|---:|---:|---:|---:|---:|---:|
| B (raw BM25) | 0.2077 | 0.3970 | 13.96 | 0.68 | 2.64 | 0.457 |
| K (shipped) | 0.1954 | 0.5803 | 21.26 | 1.00 | 1.28 | 0.275 |
| KNS (K, no file saturation) | **0.2544** | 0.5603 | 14.12 | 0.98 | 2.55 | 0.368 |
| KNC (K, no coherence boost) | 0.1954 | 0.5803 | 21.24 | 1.00 | 1.28 | 0.275 |

**Paired differences** (numpy bootstrap, 10,000 resamples, seed 42; `DEPTH` over tasks where both arms touch a gold file):

| | Budget | LC | FC | NF | DEPTH |
|---|---:|---|---|---|---|
| KNS − K | 2,048 | +0.002 [−0.044, +0.041] | −0.048 [−0.115, +0.003] | −1.24 [−1.68, −0.80] | +0.086 [+0.005, +0.181] |
| KNS − K | **8,192** | **+0.059 [+0.021, +0.106]** | −0.020 [−0.060, 0.000] | −7.14 [−8.04, −6.24] | +0.085 [+0.033, +0.149] |
| KNS − K | 16,384 | +0.039 [+0.007, +0.075] | −0.060 [−0.117, −0.016] | −15.34 [−16.70, −13.84] | +0.069 [+0.026, +0.117] |
| KNC − K | 2,048 | −0.023 [−0.065, 0.000] | −0.033 [−0.087, +0.004] | −0.12 [−0.36, +0.10] | −0.005 [−0.015, 0.000] |
| KNC − K | **8,192** | 0.000 [0.000, 0.000] | 0.000 [0.000, 0.000] | −0.02 [−0.42, +0.36] | 0.000 [0.000, 0.000] |
| KNC − K | 16,384 | +0.001 [−0.008, +0.010] | −0.007 [−0.020, 0.000] | −0.12 [−0.56, +0.32] | +0.001 [−0.010, +0.013] |
| KNS − B | 8,192 | +0.047 [−0.015, +0.114] | +0.163 [+0.038, +0.291] | +0.16 [−1.08, +1.34] | −0.001 [−0.044, +0.043] |

**Outcomes under the registration (8,192).**
- **File saturation carries the spread** (NF upper bound < 0, DEPTH lower bound > 0) **and costs lines** (LC +0.059, lower bound > 0). **It earns files only at the margin**: FC −0.020 with an upper bound of exactly 0.000, so "X earns files" is not met at 8,192; it is met at 16,384 (−0.060 [−0.117, −0.016]) and nearly at 2,048.
- **The coherence boost carries nothing at 8,192**: K and KNC pack the same chunks on every task but one. At 2,048 it helps a little (switching it off costs −0.023 LC, interval touching 0).

**Reading.** The file-saturation decay (a file's second chunk counts half, its third a quarter) is the stage that spreads a budget. Without it ken packs about as many files as raw BM25 (KNS − B NF +0.16) but chooses better ones: KNS keeps most of ken's file-coverage advantage over BM25 (+0.163 [+0.038, +0.291]) and recovers BM25's line coverage (+0.047 [−0.015, +0.114] over B; +0.059 over K). The price is 0.02–0.06 file coverage depending on budget. These are 50 Verified Python tasks; any change to ken's ranking needs its own gate on full Lite and semble's NDCG check (ADR-050), which this run does not provide.

### Budget-packing gate registration (committed before the run, 2026-10-30)

Francis chose a budget-packing mode with the default unchanged (2026-10-30 08:56). Under [ADR-050](internal/DECISIONS.md#adr-050-ranking-may-diverge-from-the-verbatim-semble-port), the mode needs a registered gate before it ships. Nothing ships until this gate is read; the read and any release go to Francis.

- **The change.** `engine.SearchOptions{BudgetPacking: true}` on `Workspace.SearchWith`: the hybrid rerank pipeline runs with the file-saturation decay off (`search.RankAblation{NoFileSaturation: true}`). The zero value of `SearchOptions` is `SearchMode` exactly (tested), so `ken search`, ken-mcp and every existing engine call are unchanged. Arm `KP` in `bench/contextbench` uses this engine path; on two tasks it reproduced the ablation arm `KNS` byte for byte.
- **Slice and pairing.** All 500 Lite tasks, `KP` against Lite's `K` records (paired per task); `B` reported for reference. Budgets 2,048, 8,192 (primary), 16,384.
- **Primary rule (8,192 tokens, paired bootstrap 95%, numpy, 10,000 resamples, seed 42).**
  - **Line-coverage gain:** `KP − K` line coverage lower bound > **+0.01**.
  - **File-coverage floor:** `KP − K` file coverage lower bound > **−0.04** (the mode may give up at most about a quarter of ken's +0.153 file-coverage lead over BM25 on Lite).
- **Power (from the ablation's paired SDs, 0.156 lines and 0.141 files, n = 500).** The gain rule has 80% power at a true gain of 0.030; the floor passes with about 89% probability at a true file loss of −0.020 (the ablation's estimate).
- **Outcomes.**
  - both met → **pass**: propose shipping `BudgetPacking` as an opt-in to Francis;
  - gain upper bound < +0.01 → **no gain**: do not ship;
  - floor not met (file lower bound ≤ −0.04) → **file cost too high under the rule**: shipping becomes Francis's call on the trade;
  - otherwise → **not settled at n = 500**.
- **Reported, not gated.** All metrics by budget, language and source; `KP − B`; semble's NDCG@10 on its 63-repo benchmark for `--mode hybrid` with and without `ken bench --budget-packing` (since renamed `--no-file-saturation`) (a ranked-search view of a budget mode, so a drop is expected and is reported to inform the read, with any drop over 0.02 called out).
- **Validity.** All 500 tasks scored for `KP` (1,500 records); budget skips only on files that exceed 60 s alone at full clock (any new one re-timed); a re-run of the nine reproducibility tasks must match `KP` byte for byte. Run serially on mbp2 under goinfer's timing lock with `KEN_ENRICH_FILE_BUDGET_MS=10000`; power stops resume from the last completed task.

### Budget-packing gate results (2026-10-30)

Run of the registration above on mbp2, 09:00–10:57 PDT under goinfer's timing lock: `KP` on all 500 Lite tasks, 1,500 records, 0 errors. Budget skips only on files known to exceed 60 s alone (the six from the Lite run). The nine reproducibility tasks re-ran byte-identical (27 of 27 records). `K` and `B` are Lite's records.

**Means at 8,192 tokens (500 tasks).**

| Arm | Line Coverage | File Coverage | Symbol Coverage | Line Precision | Gold reached |
|---|---:|---:|---:|---:|---:|
| B (raw BM25) | 0.1852 | 0.3530 | 0.2383 | 0.0299 | 217/500 |
| K (shipped) | 0.1588 | **0.5061** | 0.2421 | 0.0244 | 252/500 |
| KP (BudgetPacking) | **0.2299** | 0.4433 | **0.2860** | **0.0355** | 255/500 |

**Paired differences** (numpy bootstrap, 10,000 resamples, seed 42; win/tie/loss over tasks):

| | Budget | Line coverage | File coverage | Symbol coverage | Line precision |
|---|---:|---|---|---|---|
| KP − K | 2,048 | +0.027 [+0.016, +0.038], 70/409/21 | −0.029 [−0.043, −0.017] | +0.019 [+0.008, +0.030] | +0.016 [+0.010, +0.022] |
| KP − K | **8,192** | **+0.071 [+0.054, +0.089]**, 138/321/41 | **−0.063 [−0.080, −0.047]**, 1/422/77 | +0.044 [+0.026, +0.062] | +0.011 [+0.008, +0.015] |
| KP − K | 16,384 | +0.086 [+0.066, +0.107] | −0.085 [−0.104, −0.067] | +0.051 [+0.031, +0.073] | +0.008 [+0.006, +0.011] |
| KP − B | 8,192 | +0.045 [+0.027, +0.063] | +0.090 [+0.063, +0.119] | +0.048 [+0.028, +0.067] | +0.006 [+0.002, +0.009] |

**Gate read under the registration (8,192): gain met, floor not met.** Line coverage gains +0.071 with lower bound +0.054 (> +0.01). File coverage loses −0.063 with lower bound −0.080 (≤ −0.04). The registered outcome is **"file cost too high under the rule"**: shipping `BudgetPacking` is Francis's call on the trade. The file cost on all of Lite is three times the ablation sample's (−0.020 on 50 Verified Python tasks), and it is concentrated outside Python:

| KP − K at 8,192 | Tasks | Line coverage | File coverage |
|---|---:|---|---|
| python | 266 | +0.096 [+0.071, +0.122] | −0.051 [−0.072, −0.032] |
| go | 40 | +0.179 [+0.096, +0.272] | −0.026 [−0.050, −0.007] |
| typescript | 66 | +0.025 [−0.008, +0.062] | −0.012 [−0.027, 0.000] |
| javascript | 60 | −0.016 [−0.060, +0.020] | −0.071 [−0.121, −0.029] |
| java | 15 | +0.057 [−0.006, +0.146] | −0.099 [−0.215, −0.017] |
| c | 23 | +0.033 [−0.007, +0.084] | −0.162 [−0.315, −0.042] |
| cpp | 10 | +0.014 [−0.064, +0.091] | −0.241 [−0.457, −0.067] |
| rust | 20 | +0.023 [−0.014, +0.064] | −0.206 [−0.372, −0.067] |

By source: Verified +0.096 lines / −0.047 files, Multi +0.065 / −0.091, Poly +0.056 / −0.029, Pro +0.044 / −0.105.

**Reading.** With file saturation off, ken beats raw BM25 on every measure at every budget. Against shipped ken it trades files for lines: +0.07 lines, +0.04 symbols and +0.01 precision against −0.06 files at 8,192, a cost larger than the registered floor allowed. Where files matter most (C, C++, Rust; Multi-SWE-bench and SWE-bench Pro), the cost reaches −0.10 to −0.24. Semble NDCG@10 for the mode is reported below when run.

**Semble NDCG@10 for the mode (reported, not gated).** semble checkout `4633ee75` (2026-10-29), 63 repos, 1,251 queries, ken `878031e` regex chunker, `bench/semble/run_ken.py --mode hybrid` with and without `--budget-packing` (since renamed `--no-file-saturation`); run by the coordinator session on mbp2 at 11:05–11:08 under the timing lock (Francis approved running semble's benchmark code, 09:12).

| ken hybrid | NDCG@10 | p50 latency |
|---|---:|---:|
| shipped (`SearchMode`) | 0.844 | 3.3 ms |
| `BudgetPacking` | 0.821 | 3.4 ms |

Paired over repositories: −0.023 [−0.027, −0.018] (numpy bootstrap over the 63 repos, seed 42); 58 repos worse, 4 the same, 1 better. **This exceeds the 0.02 the registration said to call out.** It is the expected direction: semble's queries each have a few target locations across files, and a ranked top 10 without file saturation fills with neighboring chunks of the best file. It is why the mode is opt-in for budget fills and not a default change. The shipped number also confirms the port on this newer semble checkout (0.844 against the 0.842 recorded at v0.1.0).

### Milder-saturation gate registration (committed before the run, 2026-10-30)

Francis (2026-10-30 11:52): "try a milder setting but also can you investigate other approaches". One setting, fixed here before any run: **file-saturation threshold 2** (a file's first two chunks keep their scores; decay 0.5 applies from the third), arm `KS2` (`search.RankAblation{SaturationThreshold: 2}`, bench-only; unit-tested; the refactored seam still reproduces Lite's `K` and the gate's `KP` byte for byte on two tasks).

- **Rules (same as the packing gate):** all 500 Lite tasks, `KS2 − K` at 8,192 tokens, paired bootstrap 95% (numpy, 10,000 resamples, seed 42): line-coverage lower bound > **+0.01** and file-coverage lower bound > **−0.04**. Outcomes as registered for `KP`.
- **Reported:** all budgets, by language and source, `KS2 − KP`, semble NDCG@10 (63 repos) for the setting.
- **Validity:** 1,500 records, known parse skips only, nine-task re-run byte-identical.
- **Not decided here:** how a passing setting would be exposed (an engine option value); that goes to Francis with the read.
- **A second look at the same benchmark.** This is the second setting gated on Lite, so a pass is weaker evidence than the first gate's would have been. That is why exactly one setting is registered, chosen before running. Further variants go through the options note (`docs/internal/budget-packing-options-2026-10-30.md`) and a held-out split registered there first.
- **Run:** serially on mbp2 under goinfer's timing lock, `KEN_ENRICH_FILE_BUDGET_MS=10000`, about 2 hours. A second run afterward saves `KP`'s full ranked lists (`cmd/cb -save-ranked`) for offline screening of the options note's ideas; it decides nothing.

### Milder-saturation gate results (2026-10-30)

Run of the registration above on mbp2, 12:01–14:01 PDT under goinfer's timing lock: `KS2` on all 500 Lite tasks, 1,500 records, 0 errors, budget skips only on the six known files.

**Means at 8,192 tokens.** B 0.1852 lines / 0.3530 files; K 0.1588 / 0.5061; **KS2 0.1870 / 0.4766**; KP 0.2299 / 0.4433. Symbol coverage: K 0.2421, KS2 0.2649, KP 0.2860.

| Paired (bootstrap, seed 42) | Budget | Line coverage | File coverage | Symbol coverage |
|---|---:|---|---|---|
| KS2 − K | 2,048 | +0.017 [+0.008, +0.027] | −0.027 [−0.040, −0.016] | +0.010 [+0.000, +0.019] |
| KS2 − K | **8,192** | **+0.028 [+0.018, +0.039]** | **−0.030 [−0.041, −0.019]** | +0.023 [+0.012, +0.035] |
| KS2 − K | 16,384 | +0.026 [+0.017, +0.036] | −0.038 [−0.051, −0.026] | +0.023 [+0.012, +0.036] |
| KS2 − KP | 8,192 | −0.043 [−0.058, −0.029] | +0.033 [+0.021, +0.046] | −0.021 [−0.036, −0.006] |
| KS2 − B | 8,192 | +0.002 [−0.018, +0.022] | +0.124 [+0.095, +0.152] | +0.027 [+0.005, +0.049] |

**Gate read (8,192): gain met, floor missed by 0.001.** Line coverage +0.028 with lower bound +0.018 (> +0.01). File coverage −0.030 with lower bound −0.0413, just past the −0.04 floor. Under the registration that is again **"file cost too high under the rule"**, by the narrowest margin. KS2 roughly halves both of KP's effects (lines +0.028 against +0.071, files −0.030 against −0.063); it ties raw BM25 on lines and keeps 81% of ken's file-coverage lead over it. By language, the file cost now sits in C (−0.095) and C++ (−0.162, 10 tasks), with Go, Rust and TypeScript near zero; by source, Pro −0.044 and Multi −0.039. The nine reproducibility tasks re-ran byte-identical (27 of 27 records).

**Semble NDCG@10 for KS2 (reported).** Same setup as for `KP` (semble `4633ee75`, 63 repos, 1,251 queries), ken `fe3aca2` with `ken bench --saturation-threshold 2`. The run was made by the coordinator session at 14:35 under the timing lock. **0.832** against the default's 0.844: paired over repositories −0.012 [−0.014, −0.009] (57 worse, 4 same, 2 better), about half of `KP`'s −0.023.

**Shipped as opt-in on Francis's call (2026-10-30).** Threshold 2 met the line-coverage gain (+0.028 [+0.018, +0.039]) and **missed the registered file-coverage floor by 0.001** (lower bound −0.041 against −0.04; point −0.030). Under the registration the gate did not pass. Francis chose (14:25) to ship it as the opt-in `engine.SearchOptions{BudgetPacking}` anyway, on condition that semble NDCG@10 dropped no more than the first setting's 0.023; it dropped 0.012. Recorded in [ADR-051](internal/DECISIONS.md#adr-051-opt-in-budgetpacking-search-option-saturation-threshold-2). The default is unchanged everywhere: `SearchMode`, `ken search`, ken-mcp. Engine arm `KBP` (the shipped path) reproduces `KS2` byte for byte. If a later approach (`docs/internal/budget-packing-options-2026-10-30.md`) beats threshold 2 on the held-out split, it replaces this setting under the same option.

### Gentler-decay gate registration (committed before the run, 2026-10-30)

Option 1 of [`docs/internal/budget-packing-options-2026-10-30.md`](internal/budget-packing-options-2026-10-30.md), run on the coordinator's call. If it passes, replacing the shipped threshold-2 setting inside `BudgetPacking` is Francis's decision (a ranking change); it would replace threshold 2, not add a path.

- **The setting.** File-saturation threshold 1 (shipped) with **decay 0.8** instead of 0.5: a file's second chunk scores 0.8×, its third 0.64×. Arm `KD8` (`search.RankAblation{SaturationDecay: 0.8}`, bench-only seam; red-first unit test; after the refactor, the zero ablation still reproduces Lite's `K` and `KS2` reproduces its gate records byte for byte on two tasks). Chosen from a decay sweep on the tuning half (options note).
- **Tasks: the held-out half only.** The 250 Lite tasks split off by `numpy.random.default_rng(20261030).permutation` before any screen (sha256 `2b30d101…`); none was used to choose the setting. `K` and `KS2` records for these tasks come from the Lite and threshold-2 runs.
- **Rule (8,192 tokens, paired bootstrap 95%, numpy, 10,000 resamples, seed 42), same as the earlier gates:** `KD8 − K` line-coverage lower bound > **+0.01** and file-coverage lower bound > **−0.04**. Outcomes as registered for `KP`.
- **Reported beside it:** `KS2 − K` and `KD8 − KS2` on the same 250 tasks (the comparison Francis's decision turns on); all budgets; by language and source; semble NDCG@10 (63 repos) for decay 0.8 with `ken bench --saturation-decay 0.8`.
- **Power.** At n = 250 the intervals are about √2 wider than a 500-task gate's. From the threshold-2 gate's paired SDs, the line rule has 80% power at a true gain of about 0.03, and the file floor holds with high probability at a true loss of −0.02 (the screen's estimate).
- **Validity.** 750 records (250 × 3 budgets), budget skips only on files known to exceed 60 s, nine-task re-run byte-identical. Serially on mbp2 under goinfer's timing lock, `KEN_ENRICH_FILE_BUDGET_MS=10000`, about 1 hour.

### Gentler-decay gate results (2026-10-30)

Run of the registration above on mbp2, 16:26–17:25 PDT under goinfer's timing lock: `KD8` on the 250 held-out Lite tasks, 750 records, 0 errors, budget skips only on files known to exceed 60 s. Nine held-out tasks re-ran byte-identical (27 of 27; the Lite run's nine reproducibility tasks include only two held-out ones, so seven more were drawn from the held-out half with seed 7).

**Means at 8,192 tokens (held-out half, 250 tasks).**

| Arm | Line Coverage | File Coverage | Symbol Coverage | Line Precision |
|---|---:|---:|---:|---:|
| B (raw BM25) | 0.1577 | 0.3185 | 0.2205 | 0.0278 |
| K (shipped default) | 0.1409 | **0.4735** | 0.2377 | 0.0231 |
| KS2 (threshold 2, shipped `BudgetPacking`) | 0.1622 | 0.4546 | 0.2507 | 0.0278 |
| **KD8 (threshold 1, decay 0.8)** | **0.1672** | 0.4616 | **0.2533** | 0.0276 |

**Paired differences (numpy bootstrap, 10,000 resamples, seed 42).**

| | Budget | Line coverage | File coverage | Symbol coverage |
|---|---:|---|---|---|
| KD8 − K | 2,048 | +0.004 [+0.001, +0.010] | −0.005 [−0.012, −0.000] | +0.000 [−0.007, +0.006] |
| **KD8 − K** | **8,192** | **+0.026 [+0.014, +0.040]** | **−0.012 [−0.020, −0.005]** | +0.016 [+0.007, +0.025] |
| KD8 − K | 16,384 | +0.047 [+0.029, +0.067] | −0.041 [−0.060, −0.025] | +0.029 [+0.015, +0.044] |
| KS2 − K | 8,192 | +0.021 [+0.011, +0.033] | −0.019 [−0.032, −0.009] | +0.013 [−0.000, +0.025] |
| KS2 − K | 16,384 | +0.025 [+0.012, +0.040] | −0.050 [−0.071, −0.032] | +0.023 [+0.008, +0.038] |
| KD8 − KS2 | 8,192 | +0.005 [−0.002, +0.014] | +0.007 [−0.001, +0.018] | +0.003 [−0.007, +0.014] |
| KD8 − KS2 | 16,384 | +0.021 [+0.007, +0.037] | +0.009 [+0.000, +0.021] | +0.007 [−0.004, +0.017] |
| KD8 − B | 8,192 | +0.010 [−0.016, +0.035] | +0.143 [+0.103, +0.186] | +0.033 [+0.004, +0.062] |

**Gate read (8,192): passes.** Line-coverage lower bound +0.014 (> +0.01) and file-coverage lower bound −0.020 (> −0.04). Against the shipped threshold-2 setting on the same 250 tasks, decay 0.8 is ahead on both lines and files at 8,192. Both intervals touch zero there (lines +0.005 [−0.002, +0.014], files +0.007 [−0.001, +0.018]). At 16,384 it is clearly ahead on lines (+0.021 [+0.007, +0.037]) and not worse on files (+0.009 [+0.000, +0.021]). By source at 8,192, the file cost relative to `K` is smaller than threshold 2's on Pro (−0.016 against −0.040) and Verified (−0.019 against −0.031), and equal on Multi and Poly. Note that threshold 2 would also have cleared the file floor on this half (lower bound −0.032): its full-Lite miss was by 0.001.

**Semble NDCG@10 for decay 0.8 (reported).** Same setup as the earlier semble runs, ken `f2b0dd0` with `ken bench --saturation-decay 0.8`; run by the coordinator session at 17:31 under the timing lock. **0.840** against the default's 0.844: paired over repositories −0.004 [−0.006, −0.002] (35 worse, 25 same, 3 better). Threshold 2 dropped −0.012, the no-saturation setting −0.023.

**Shipped (Francis, 2026-10-30 17:33): decay 0.8 replaces threshold 2 inside the opt-in `BudgetPacking`** ([ADR-052](internal/DECISIONS.md#adr-052-budgetpacking-uses-a-gentler-decay-08-instead-of-threshold-2), superseding ADR-051's setting). This gate passed on held-out data that threshold 2's selection never saw. The default is unchanged everywhere. The engine path (`KBP`) reproduces the gated `KD8` records byte for byte on the nine re-run tasks.
