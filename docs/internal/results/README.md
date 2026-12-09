# results — measurement & gate memos

Point-in-time measurement memos that shipped claims elsewhere in the docs
cite as evidence. Moved here — tracked **deliberately** — from the gitignored
`outputs/` scratch dir, where they'd been committed before the ignore rule
(roadmap #11).

- **`perf-startup-m{0,1,2,4}-*.md`** — the v0.9.0 / ADR-036 startup +
  query-latency perf campaign: M0 cold-start baselines, then the M1/M2/M4
  milestone results. Cited by [docs/PERF-expectations.md](../../PERF-expectations.md),
  [docs/DEVELOPERS.md](../../DEVELOPERS.md), [road-to-1.0.md](../road-to-1.0.md),
  and [DECISIONS.md](../DECISIONS.md) (ADR-036).
- **`stage8-*.md`** — Stage 8 gate results: the Arm B CoSQA NDCG gate
  (gate-1), the `callers` call-edge precision sample (gate-2), the parked
  ColBERT/MaxSim probe, and query-graph expansion.
- **`ken-rerank-plan.md`** + **`m0e-results.md`** — the Stage 6/7 neural-rerank
  work: the design plan (the `§8`/`§9.3`/`§12` sections code comments cite) and
  the M0e structural-enrichment bake-off (the negative result that kept Arm B to
  func/calls/raises only). Cited by `internal/search` and `internal/structural`.
  The other rerank M-series memos stay in gitignored `outputs/`: their
  cross-references point at the `coderank` package, which moved to
  [aikit](https://github.com/townsendmerino/aikit)'s `encoder` (ADR-034), so
  they don't promote cleanly — the load-bearing numbers already live inline in
  the code comments that used to cite them.

- **`mbp2-ken-measure-2026-11-18.md`** — two read-only measurements on Linux
  amd64: the Go typed tier's resident memory (goinfer, tack) and
  `ApproxTokens` against real tokenizers.

- **`approx-tokens-calibration-2026-12-03.md`** — the follow-up to M2 above:
  a calibration constant for the token-budget estimate, swept from 1.05 to
  1.20 against four tokenizers. Tested, not shipped.

- **`gotyped-resident-2026-11-13.md`**, **`gotyped-inprocess-2026-11-13.md`**,
  **`gotyped-rename-2026-11-13.md`** — the Go typed tier's measurements on a large
  Go repository: latency and memory by candidate (ADR-060), in-process `go/types`
  against gopls (ADR-061), and rename plans checked by making them (ADR-062).
- **`typescript-lsp-phase0-2026-11.md`**, **`python-lsp-phase0-2026-11.md`** —
  the Phase 0 measurements of language servers for the TypeScript and Python edit
  checks (ADR-064, ADR-065).
- **`embedder-comparison-2026-11.md`** — `potion-retrieval-32M` against the
  shipped `potion-code-16M`.

These are **archival** — they record what was measured at the time and are not
updated. `outputs/` itself stays gitignored for live scratch work; only these
load-bearing memos are promoted into version control.
