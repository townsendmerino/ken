# potion-code-16M-v2 and blink-code-16M against the shipped potion-code-16M (2026-12-09)

**Question.** ken ships `minishlab/potion-code-16M` as its Model2Vec embedder. semble has since moved its default
twice: to `minishlab/potion-code-16M-v2` (the default by v0.7.3) and to `minishlab/blink-code-16M-int8` (v0.7.4,
2026-11-25). Should ken follow?

**Answer.** No. None of the three newer models improves hybrid search on semble's 63-repo set; every difference is
slightly negative with an interval that includes zero. The newer models' embedding arm is better only on the languages
blink was trained on, and fusion with BM25 absorbs that. The shipped model stays. No ranking change is proposed, and
none was made: this was a measurement. The reranker (`nomic-ai/CodeRankEmbed`) is unchanged upstream and was not part
of it.

## What was run

ken at `0a7eebf` with aikit v2.0.0 (`GOWORK=off`), semble checkout `4633ee7` for the benchmark data, M1 Pro,
2026-12-09. `bench/semble/run_ken.py --mode hybrid` and `--mode semantic` with `--dump-per-query`, each once per
model, with `--model` naming the model directory. 63 repos, 1,251 tasks, regex chunker, NDCG@10. Differences are
paired per repository against the shipped model, with a bootstrap 95 % interval (10,000 resamples of the 63 repos).

aikit cannot load the new files as published (below), so each was measured through a stand-in: the same
`model.safetensors` with the table cast to float32 and the `[UNK]` row set to zero. The casts are exact (float16 and
int8 values are representable in float32; the int8 values are what Python pools), and under L2 normalization a zero
`[UNK]` row gives what the Python library gives when it drops unknown tokens.

| Model | Files | Hybrid | against shipped | Semantic | against shipped |
|---|---|---|---|---|---|
| potion-code-16M (shipped) | 65.3 MB | **0.8432** | | 0.6406 | |
| potion-code-16M-v2 | 33.5 MB | 0.8418 | −0.0014 [−0.0062, +0.0034] | 0.6468 | +0.0062 [−0.0068, +0.0188] |
| blink-code-16M | 65.6 MB | 0.8399 | −0.0033 [−0.0085, +0.0019] | 0.6495 | +0.0089 [−0.0070, +0.0237] |
| blink-code-16M-int8 | 17.6 MB | 0.8386 | −0.0046 [−0.0101, +0.0007] | **0.6502** | +0.0096 [−0.0064, +0.0243] |

"Files" is `model.safetensors` plus `tokenizer.json` and `config.json`. All four models are 256-dimensional. The
shipped model's row is within 0.0004 of the figures recorded in `docs/BENCH.md` and in the November note (0.8436,
0.6402), so the harness is measuring what it measured before. Latency is not reported: another job was using the
machine.

Per repository, hybrid, better / worse / the same: v2 27 / 30 / 6, blink 25 / 31 / 7, blink-int8 21 / 35 / 7. The
share of tasks with any target in the top 10 goes from 0.9808 to 0.9800, 0.9776 and 0.9768.

By query category, hybrid, blink-int8: architecture −0.0148 (344 tasks), semantic +0.0012 (703), symbol −0.0067 (202).

blink-int8 against blink in float32: hybrid −0.0012 [−0.0031, +0.0006], semantic +0.0007 [−0.0014, +0.0029]. The
quantization costs nothing measurable.

## Where the embedding gain is

blink adds CoIR training data to CornStack, whose six languages are Go, Java, JavaScript, PHP, Python and Ruby. The
63 repos split into 24 in those languages (481 tasks) and 39 in the other thirteen (770 tasks).

| | Semantic, trained languages | Semantic, others | Hybrid, trained languages | Hybrid, others |
|---|---|---|---|---|
| v2 | +0.0064 [−0.0115, +0.0249] | +0.0060 [−0.0111, +0.0230] | −0.0003 [−0.0090, +0.0082] | −0.0021 [−0.0076, +0.0034] |
| blink | +0.0325 [+0.0143, +0.0508] | −0.0057 [−0.0275, +0.0144] | −0.0004 [−0.0080, +0.0071] | −0.0052 [−0.0123, +0.0016] |
| blink-int8 | +0.0310 [+0.0129, +0.0492] | −0.0036 [−0.0259, +0.0167] | −0.0024 [−0.0096, +0.0047] | −0.0059 [−0.0137, +0.0014] |

The only intervals that exclude zero are blink's semantic gains on its training languages. In hybrid, the same repos
show nothing. Per language, hybrid, blink-int8 is best on Go (+0.020) and Haskell (+0.014) and worst on C++ (−0.032),
Zig (−0.028) and TypeScript (−0.018); these are three repos each and individually noisy.

## Fusion weight

A model with a stronger embedding arm might want more weight on it, so `--alpha-sweep` was run for the shipped model
and for blink-int8: 11 weights per query class on 41 repos, the chosen pair scored on the other 22 (441 tasks).

- Shipped model: the tune half picks 0.2 (symbol) and 0.5 (natural language); on the holdout that is the same as the
  shipped 0.3 and 0.5 to four places.
- blink-int8: the tune half picks 0.1 and 0.4, a lower embedding weight, not a higher one. On the holdout, against the
  shipped model at shipped weights, blink-int8 is −0.0066 [−0.0181, +0.0027] at shipped weights and −0.0112 [−0.0218,
  −0.0020] at its own tuned weights.
- Over all 63 repos, on natural-language queries (1,057), blink-int8 is ahead of the shipped model only at weights 0.9
  and 1.0 (+0.0025, +0.0058), where both are below their peaks (shipped 0.8243 at 0.6, blink-int8 0.8194 at 0.8).

Retuning the weight does not turn the result around.

## Natural-language queries for Python functions

The two local sets closest to blink's training data, through `bench/ndcg`'s `TestCoIR_CSNPython`. One run each,
totals only, so no intervals. BM25 alone scores 0.6897 and 0.5180.

| Model | CSN-Python, docstrings stripped (3,000 queries) | | CoSQA Python (313 queries) | |
|---|---|---|---|---|
| | Semantic | Hybrid | Semantic | Hybrid |
| potion-code-16M (shipped) | 0.6458 | 0.6685 | 0.7171 | 0.6033 |
| potion-code-16M-v2 | 0.6781 | 0.6783 | 0.7799 | 0.6359 |
| blink-code-16M | 0.7142 | 0.6803 | 0.8187 | 0.6321 |
| blink-code-16M-int8 | 0.7128 | 0.6810 | 0.8188 | 0.6310 |

This is the best case for the new models: +0.07 and +0.10 in semantic mode, +0.013 and +0.028 in hybrid.

## What it means

- The embedding arm did get better where it was trained. ken's default is hybrid across 19 languages, and there the
  gate shows no gain and a small, unresolved loss.
- upstream's own tables agree: their hybrid score went from 0.855 to 0.850 when they changed embedder (v0.7.3 to
  v0.7.4), and came back to 0.856 only when Shimmer replaced BM25 (v0.9.0).
- The one clear benefit of blink-int8 is size, 17.6 MB against 65.3 MB. That does not need a new model. An int8 copy
  of the shipped model's table (63.3 MB to 15.8 MB) scores hybrid 0.8424, −0.0008 [−0.0023, +0.0006] (17 tasks
  change), and semantic 0.6410, +0.0004 [−0.0008, +0.0016]. It would need a hosted file and int8 loading in aikit.
- A switch would cost: loading float16 and int8 tables in aikit, the `[UNK]` fix below, a migration for installs that
  already have `~/.ken/model` (ken fetches a model only when that directory is empty), and the fixtures and documents
  pinned to the current model.

## Found on the way

**aikit pools `[UNK]`; the Python library drops it.** aikit v2.0.0's `encodeIDs` (`embed/model.go`) pools every
in-range id, and returns the zero vector only when the weight sum is zero. model2vec removes ids equal to the unknown
token's before pooling. For the shipped model, `weights[UNK]` is 0.0032 against a median of 0.97, so a text with known
tokens barely moves (cosine 0.9999988 for a five-token text with one unknown), but a text of unknown tokens only, such
as "🙂", comes back as a unit vector where Python gives zero. `CLAUDE.md` says all-`[UNK]` input is a zero vector. With
`weights[UNK]` forced to zero in a copy of the shipped model, the gate is identical task by task in both modes. For
models without weights it matters more: 31 of 6,156 sampled chunks fell below cosine 1−1e-5 on v2, 8 on blink.

**aikit loads only float32 tables.** `embed` rejects an `embedding_dtype` other than float32; v2 is float16 and
blink-int8 is int8.

**Python batch encodes are not what ken reproduces.** The `tokenizer.json` of potion-code-16M and v2 asks for
truncation at 512 tokens and padding to the longest text in a batch. model2vec 0.8.1 (the version in ken's `.venv`)
applies both to batches, so a short text encoded beside a long one pools `[PAD]`: cosine 0.954 against the same text
encoded alone on the shipped model, 0.990 on v2. blink's file has no padding and an 8,192-token limit. aikit does
neither, which matches its golden fixture (18 single texts, 21 tokens at most). semble embeds chunks in batches. Only
model2vec 0.8.1 was checked, not the 0.10 and later versions semble requires.

## Not measured

- Shimmer as ken's lexical arm. It is the only upstream change with a gain in their tables (lexical arm alone 0.687
  to 0.731, hybrid +0.006) and needs a Go port of the sparse encoder.
- Latency and index time.
- The 280k-document CoIR CSN-Python set, and any language other than Python for natural-language queries.
- Reranking after any of these embedders (`hybrid-rerank`).

The per-task result files and the scripts that made the stand-ins were kept outside the repository and are not
committed. The commands above reproduce the runs from the three model directories on Hugging Face
(`minishlab/potion-code-16M-v2`, `minishlab/blink-code-16M`, `minishlab/blink-code-16M-int8`), each with its table cast
to float32 and its `[UNK]` row zeroed.
