# A calibration constant for ApproxTokens: tested, not shipped

Measured 2026-12-03 on an **Apple M1 Pro (darwin/arm64)**, ken at `90bc1dd` with aikit v1.86.0 (the working tree's uncommitted pin), goinfer at `617e9f917`, tack at `bdfafc9`, Go 1.27.4. Nothing in ken changed. This follows up M2 in [`mbp2-ken-measure-2026-11-18.md`](mbp2-ken-measure-2026-11-18.md), which found the token-budget estimate 12 to 25 % high on current tokenizers and named a calibration constant ("dividing the estimate by about 1.15") as the first thing to try.

## Verdict

**No constant ships. `ApproxTokens` and `applyTokenBudget` stay as they are.** Decided by Francis on 2026-12-03, on these numbers.

- Dividing by 1.15 is safe only on Qwen2.5-Coder and cl100k_base, where it recovers 43 to 58 % of what exact counting would gain. On Gemma 4 it undercounts 55.5 % of chunks and puts 8 to 25 of 80 queries over budget.
- The only value with a nearly clean record on Gemma 4 is 1.05, and it fits 3 to 6 % more chunks. That is not worth a change.
- The right constant depends on the tokenizer: aggregate estimate/real runs from 1.02 (Phi-3-mini) to 1.28 (cl100k_base). ken does not know its caller's model, which is the same objection as to exact BPE counting.
- **No Claude tokenizer was measured**, and Claude is `ken-mcp`'s main caller. None is available locally, and counting through an API would have sent goinfer and tack source to an external service.

## What was run

`engine.Open` (hybrid, regex chunker, model `~/.ken/model`, no snapshot, no watch) on `~/tmcode/goinfer` and `~/tmcode/tack`, **40 queries each (80 total)**, `Search(q, 50)`, keeping each hit's `File` and `Text`. 4,000 hits, **2,290 unique chunks**. The November query sets were not kept, so these 80 are new, written before any result was seen; they are listed at the end.

Tokenizers, all from files already on disk:

| tokenizer | source |
|---|---|
| Qwen2.5-Coder | `~/models/qwen2.5-coder-0.5b-instruct-q4_k_m.gguf` (goinfer `tokenizer.LoadGGUF`) |
| Gemma 4 | `~/models/gemma-4-e2b-gguf/gemma-4-E2B_q4_0-it.gguf` (the E2B checkpoint; November used the 26B one) |
| Phi-3-mini | `~/models/phi3-mini-4k-gguf/Phi-3-mini-4k-instruct-q4.gguf` |
| cl100k_base | `tiktoken-go`'s cached vocabulary, as `bench/tokens` uses (new in this run) |

**Not measured:** Qwen3.5 (not on this machine), Qwen3, gpt-oss / o200k, any Claude tokenizer.

Packing follows `applyTokenBudget`: greedy over the ranked hits, always keeping the first. The calibrated cost of a hit is `round((ApproxTokens(text) + ApproxTokens(file)) / c) + 8`; the real cost is the tokenizer's count of text and path plus the same 8. "Over budget" counts queries where the set the estimate kept has a real total above the budget, leaving out a lone top hit that is over on its own (kept by design). November counted those too, which changes nothing at these budgets but is a difference in definition.

The baseline (constant 1.00) reproduces November: Qwen2.5-Coder median estimate/real 1.275 (then 1.253), Gemma 4 1.133 (1.121), Phi-3-mini 1.032 (1.016), 4.33 chunks per query at 2k (4.29).

## Chunks kept per query

The same for every tokenizer, since the estimate does not know the tokenizer.

| constant | 2k | 4k | 8k |
|--:|--:|--:|--:|
| 1.00 (shipped) | 4.33 | 8.88 | 17.75 |
| 1.05 | 4.47 | 9.44 | 18.71 |
| 1.10 | 4.72 | 9.86 | 19.62 |
| 1.15 | 4.91 | 10.29 | 20.52 |
| 1.20 | 5.19 | 10.69 | 21.39 |

## Per tokenizer

"Of exact gain captured" is the share of the chunks exact counting would add that the constant adds; above 100 % means the constant packs more than fits. "real/budget" is the real token total of the kept set over the budget.

### Qwen2.5-Coder

per chunk estimate/real: median 1.275  p10 1.092  p90 1.408  aggregate 1.240
share of chunks undercounted at each constant:  /1.00: 3.9%  /1.05: 7.1%  /1.10: 10.4%  /1.15: 17.1%  /1.20: 26.1%

| budget | const | packs/query | exact packs/query | of exact gain captured | real/budget median | p90 | max | over budget (of 80) | over by >5% |
|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|
| 2k | 1.00 | 4.33 | 5.62 | 0% | 0.68 | 0.78 | 0.82 | 0 | 0 |
| 2k | 1.05 | 4.47 | 5.62 | 12% | 0.71 | 0.81 | 0.93 | 0 | 0 |
| 2k | 1.10 | 4.72 | 5.62 | 31% | 0.77 | 0.84 | 0.93 | 0 | 0 |
| 2k | 1.15 | 4.91 | 5.62 | 45% | 0.79 | 0.87 | 1.05 | 1 | 0 |
| 2k | 1.20 | 5.19 | 5.62 | 66% | 0.82 | 0.96 | 1.06 | 4 | 1 |
| 4k | 1.00 | 8.88 | 11.41 | 0% | 0.74 | 0.81 | 0.84 | 0 | 0 |
| 4k | 1.05 | 9.44 | 11.41 | 22% | 0.78 | 0.83 | 0.92 | 0 | 0 |
| 4k | 1.10 | 9.86 | 11.41 | 39% | 0.81 | 0.89 | 0.94 | 0 | 0 |
| 4k | 1.15 | 10.29 | 11.41 | 56% | 0.84 | 0.92 | 1.02 | 1 | 0 |
| 4k | 1.20 | 10.69 | 11.41 | 71% | 0.88 | 0.94 | 1.06 | 3 | 1 |
| 8k | 1.00 | 17.75 | 22.51 | 0% | 0.75 | 0.82 | 0.97 | 0 | 0 |
| 8k | 1.05 | 18.71 | 22.51 | 20% | 0.79 | 0.86 | 0.98 | 0 | 0 |
| 8k | 1.10 | 19.62 | 22.51 | 39% | 0.83 | 0.91 | 1.09 | 1 | 1 |
| 8k | 1.15 | 20.52 | 22.51 | 58% | 0.88 | 0.95 | 1.09 | 2 | 2 |
| 8k | 1.20 | 21.39 | 22.51 | 76% | 0.91 | 1.01 | 1.20 | 11 | 2 |

### Gemma 4 (E2B)

per chunk estimate/real: median 1.133  p10 0.998  p90 1.291  aggregate 1.120
share of chunks undercounted at each constant:  /1.00: 10.4%  /1.05: 20.3%  /1.10: 36.0%  /1.15: 55.5%  /1.20: 71.8%

| budget | const | packs/query | exact packs/query | of exact gain captured | real/budget median | p90 | max | over budget (of 80) | over by >5% |
|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|
| 2k | 1.00 | 4.33 | 4.95 | 0% | 0.78 | 0.87 | 0.94 | 0 | 0 |
| 2k | 1.05 | 4.47 | 4.95 | 24% | 0.80 | 0.90 | 1.08 | 2 | 1 |
| 2k | 1.10 | 4.72 | 4.95 | 64% | 0.85 | 0.95 | 1.08 | 2 | 1 |
| 2k | 1.15 | 4.91 | 4.95 | 94% | 0.89 | 0.99 | 1.12 | 8 | 2 |
| 2k | 1.20 | 5.19 | 4.95 | 138% | 0.94 | 1.04 | 1.20 | 18 | 7 |
| 4k | 1.00 | 8.88 | 10.34 | 0% | 0.81 | 0.88 | 0.96 | 0 | 0 |
| 4k | 1.05 | 9.44 | 10.34 | 38% | 0.87 | 0.93 | 1.00 | 0 | 0 |
| 4k | 1.10 | 9.86 | 10.34 | 68% | 0.89 | 0.97 | 1.11 | 4 | 1 |
| 4k | 1.15 | 10.29 | 10.34 | 97% | 0.94 | 1.01 | 1.11 | 10 | 2 |
| 4k | 1.20 | 10.69 | 10.34 | 124% | 0.98 | 1.05 | 1.26 | 29 | 9 |
| 8k | 1.00 | 17.75 | 20.31 | 0% | 0.84 | 0.90 | 1.02 | 1 | 0 |
| 8k | 1.05 | 18.71 | 20.31 | 38% | 0.88 | 0.96 | 1.04 | 2 | 0 |
| 8k | 1.10 | 19.62 | 20.31 | 73% | 0.93 | 1.01 | 1.10 | 9 | 3 |
| 8k | 1.15 | 20.52 | 20.31 | 108% | 0.98 | 1.04 | 1.14 | 25 | 6 |
| 8k | 1.20 | 21.39 | 20.31 | 142% | 1.02 | 1.10 | 1.22 | 48 | 22 |

### Phi-3-mini

per chunk estimate/real: median 1.032  p10 0.887  p90 1.171  aggregate 1.016
share of chunks undercounted at each constant:  /1.00: 38.1%  /1.05: 57.0%  /1.10: 74.9%  /1.15: 86.0%  /1.20: 93.7%

| budget | const | packs/query | exact packs/query | of exact gain captured | real/budget median | p90 | max | over budget (of 80) | over by >5% |
|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|
| 2k | 1.00 | 4.33 | 4.51 | 0% | 0.86 | 0.96 | 1.08 | 4 | 1 |
| 2k | 1.05 | 4.47 | 4.51 | 80% | 0.88 | 1.00 | 1.19 | 8 | 5 |
| 2k | 1.10 | 4.72 | 4.51 | 213% | 0.94 | 1.06 | 1.19 | 21 | 10 |
| 2k | 1.15 | 4.91 | 4.51 | 313% | 0.97 | 1.10 | 1.25 | 30 | 17 |
| 2k | 1.20 | 5.19 | 4.51 | 460% | 1.02 | 1.16 | 1.33 | 47 | 31 |
| 4k | 1.00 | 8.88 | 9.44 | 0% | 0.90 | 0.98 | 1.07 | 5 | 3 |
| 4k | 1.05 | 9.44 | 9.44 | 100% | 0.96 | 1.05 | 1.10 | 16 | 7 |
| 4k | 1.10 | 9.86 | 9.44 | 176% | 0.98 | 1.07 | 1.23 | 31 | 14 |
| 4k | 1.15 | 10.29 | 9.44 | 251% | 1.03 | 1.12 | 1.23 | 51 | 29 |
| 4k | 1.20 | 10.69 | 9.44 | 322% | 1.07 | 1.19 | 1.39 | 63 | 50 |
| 8k | 1.00 | 17.75 | 18.43 | 0% | 0.92 | 1.01 | 1.13 | 10 | 2 |
| 8k | 1.05 | 18.71 | 18.43 | 143% | 0.98 | 1.06 | 1.14 | 25 | 10 |
| 8k | 1.10 | 19.62 | 18.43 | 278% | 1.02 | 1.12 | 1.22 | 51 | 26 |
| 8k | 1.15 | 20.52 | 18.43 | 411% | 1.07 | 1.16 | 1.26 | 75 | 52 |
| 8k | 1.20 | 21.39 | 18.43 | 539% | 1.12 | 1.22 | 1.33 | 78 | 73 |

### cl100k_base

per chunk estimate/real: median 1.292  p10 1.148  p90 1.420  aggregate 1.278
share of chunks undercounted at each constant:  /1.00: 1.7%  /1.05: 3.1%  /1.10: 5.6%  /1.15: 10.2%  /1.20: 18.9%

| budget | const | packs/query | exact packs/query | of exact gain captured | real/budget median | p90 | max | over budget (of 80) | over by >5% |
|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|
| 2k | 1.00 | 4.33 | 5.70 | 0% | 0.68 | 0.76 | 0.81 | 0 | 0 |
| 2k | 1.05 | 4.47 | 5.70 | 11% | 0.71 | 0.80 | 0.89 | 0 | 0 |
| 2k | 1.10 | 4.72 | 5.70 | 29% | 0.76 | 0.82 | 0.89 | 0 | 0 |
| 2k | 1.15 | 4.91 | 5.70 | 43% | 0.77 | 0.86 | 1.02 | 1 | 0 |
| 2k | 1.20 | 5.19 | 5.70 | 63% | 0.81 | 0.94 | 1.03 | 2 | 0 |
| 4k | 1.00 | 8.88 | 11.65 | 0% | 0.73 | 0.79 | 0.83 | 0 | 0 |
| 4k | 1.05 | 9.44 | 11.65 | 20% | 0.76 | 0.82 | 0.89 | 0 | 0 |
| 4k | 1.10 | 9.86 | 11.65 | 36% | 0.79 | 0.87 | 0.89 | 0 | 0 |
| 4k | 1.15 | 10.29 | 11.65 | 51% | 0.82 | 0.89 | 0.99 | 0 | 0 |
| 4k | 1.20 | 10.69 | 11.65 | 65% | 0.86 | 0.93 | 1.00 | 0 | 0 |
| 8k | 1.00 | 17.75 | 23.00 | 0% | 0.74 | 0.80 | 0.86 | 0 | 0 |
| 8k | 1.05 | 18.71 | 23.00 | 18% | 0.78 | 0.83 | 0.93 | 0 | 0 |
| 8k | 1.10 | 19.62 | 23.00 | 36% | 0.82 | 0.88 | 0.94 | 0 | 0 |
| 8k | 1.15 | 20.52 | 23.00 | 53% | 0.86 | 0.92 | 1.02 | 1 | 0 |
| 8k | 1.20 | 21.39 | 23.00 | 69% | 0.89 | 0.97 | 1.05 | 3 | 0 |

## Reproducing

The harness (about 290 lines of Go, one module outside the repositories with `replace` directives for ken and goinfer) is not committed: it depends on goinfer's `tokenizer` package and on model files. Two commands, `collect` (index and search, about 60 s, nearly all of it indexing goinfer) and `sweep` (under 5 s).

Queries, goinfer:

`where do we handle stop sequences`; `rope scaling`; `decoder options`; `how is the KV cache grown during decode`; `load a GGUF tokenizer from metadata`; `chat template jinja rendering`; `sampling temperature top-p top-k`; `attention prefill kernel`; `metal backend buffer allocation`; `CUDA device selection`; `how are safetensors weights memory mapped`; `int4 quantization of linear weights`; `repetition penalty`; `grammar constrained decoding JSON schema`; `OpenAI compatible chat completions endpoint`; `streaming server sent events`; `byte level BPE merges`; `sentencepiece unigram scores`; `detokenize partial UTF-8 while streaming`; `vision encoder image preprocessing`; `embedding model pooling and normalization`; `model download and cache directory`; `rms norm layer`; `softmax over logits`; `mixture of experts router`; `how does the pager evict weights under memory pressure`; `logprobs top alternatives`; `tool call parsing`; `context window overflow handling`; `LoadGGUF`; `EncodeSegments`; `NewDecoder`; `prompt cache reuse across requests`; `timing lock for benchmarks`; `layer norm vs group norm`; `batch size for prefill`; `rerank cross encoder scoring`; `sliding window attention mask`; `command line flags for the serve command`; `error when the model file is truncated`

Queries, tack:

`how does the agent loop decide to stop`; `permission prompt before running a shell command`; `sandbox profile for subprocesses`; `context window compaction`; `ken search integration`; `token usage accounting`; `terminal UI rendering of a diff`; `snapshot and restore of the workspace`; `config file loading and defaults`; `model registry and provider selection`; `tool definition for editing a file`; `read file tool line ranges`; `daemon startup and socket`; `ACP protocol session handling`; `trust decision for a new directory`; `halt on repeated failures`; `streaming model output to the TUI`; `how are tool results truncated`; `store conversation history on disk`; `process group kill on cancel`; `eval harness scoring`; `system prompt assembly`; `budget packing of search results into context`; `retry with backoff on provider errors`; `apply patch tool`; `grep tool implementation`; `shell command timeout`; `render markdown in the terminal`; `keyboard shortcuts`; `server HTTP handlers`; `proto message definitions`; `window management of messages`; `NewLoop`; `kenrun`; `Perms`; `usage report per session`; `how are secrets redacted from output`; `resume a previous session`; `parallel tool calls`; `error returned when the model is not found`
