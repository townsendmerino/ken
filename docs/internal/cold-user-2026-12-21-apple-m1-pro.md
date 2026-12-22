# Cold-user run: ken v1.20.1, Apple M1 Pro (macOS darwin/arm64), 2026-12-21

Measurement record of a first-five-minute cold-user check against the latest published release, following the sibling cold-user protocol (`goinfer/docs/measurements/cold-user-protocol.md`). All times Pacific (PST).

## Contamination note

- **Who ran this:** an AI coding session started from the maintainer side while preparing Wave 1 public-face hygiene across the repositories. Not an uninitiated stranger.
- **Prior knowledge carried in:** that `ken` is a pure-Go (`CGO_ENABLED=0`) hybrid code-search CLI and stdio/HTTP MCP server using in-process Model2Vec (`minishlab/potion-code-16M`), and that `ken download-model` and `ken doctor` exist. Commands executed in the cold run were restricted to those printed in `README.md` and `--help`.
- **Cold-start isolation:** every command ran with `HOME`, `XDG_CACHE_HOME`, and `XDG_CONFIG_HOME` pointed at a fresh empty directory outside all repository checkouts, using only the published `v1.20.1` GitHub release archive (`ken_1.20.1_darwin_arm64.tar.gz`) discovered at runtime from `api.github.com/repos/townsendmerino/ken/releases/latest`. Nothing from `~/.ken` was reused.
- **Hardware:** MacBook Pro (Apple M1 Pro, 16 GB unified memory), macOS `darwin/arm64`.

## Release and package-manager verification

- **Latest release tag (`releases/latest`):** `v1.20.1` (published `2026-11-26T05:24:41Z`), 7 release assets (`darwin`/`linux` `amd64`+`arm64` `.tar.gz`, `windows` `amd64`+`arm64` `.zip`, `checksums.txt`).
- **Archive & SHA-256:** `ken_1.20.1_darwin_arm64.tar.gz` (`27,746,628` bytes), SHA-256 `246f1482b33141c389977c484df4a7c119b7c796c1ba55422984f5d6c34ecd00` — exact match against both `checksums.txt` and `townsendmerino/homebrew-tap` (`Casks/ken.rb`, `version "1.20.1"`). `townsendmerino/scoop-bucket` (`bucket/`) is also live.
- **Version identity (`ken status`):**
  - `ken`: `v1.20.1+dirty`, commit `50205b028aee (dirty)`, `aikit v1.80.0`, `gotreesitter v0.57.0`, `go1.27.4`.
  - Note: `--version` and `version` are not implemented on either `ken` or `ken-mcp` (see Friction F1–F2 below).

## Summary against the five-minute target

| Leg | Reached | Wall time | Result |
| --- | --- | ---: | --- |
| Release discovery + archive download + SHA-256 verify | yes | 2.93 s | 27.7 MB archive downloaded in 2.42 s; SHA-256 matched |
| `ken doctor` (cold `HOME`, before model fetch) | yes | 0.01 s | Clear warning: no `model.safetensors`, prints `→ ken download-model` |
| `ken download-model` (`potion-code-16M` from HuggingFace) | yes | 4.12 s | 61.3 MB downloaded cleanly with pure-Go fetcher (no Python) |
| `ken doctor` (after model fetch) | yes | 0.01 s | Healthy; embedding model detected |
| CLI hybrid search (`ken search <repo> "<NL query>"`) | yes | 0.81 s | Top hits resolved expected functions & docs on `refforward` |
| CLI lexical search (`ken search <repo> LoadSafetensors --mode bm25`) | yes | 0.67 s | Ranked `LoadEncoder` / `Load` / `LoadModel2Vec` first |
| `ken-mcp` stdio (`initialize` + `tools/list`, 16 tools) | yes | 0.02 s | Clean JSON-RPC on stdout; zero stray stdout bytes |
| `ken-mcp` `search` #1 (cold index + snapshot write) | yes | 1.00 s | Top hit `safetensors/reader.go:43-86` (`DecodeFloat64`) |
| `ken-mcp` `search` #2 (warm index) | yes | 0.0007 s | Sub-millisecond (`0.7 ms`) hybrid answer; RSS ~523 MB, no swap |
| `ken-mcp` `go_references` (`OpenDir`, cold type-check) | yes | 9.24 s | `30 lines in 26 files, declared: safetensors/reader.go` |

**End-to-end cold-install + model download + first CLI hybrid answer:** **~8 seconds** (excluding cloning a sample repository to search; **18.99 s** including sample `git clone` and three CLI searches) — well inside the 5-minute quickstart target.

## Friction log (findings)

1. **F1 — `Error` / `Wanted and absent` (22:27:03): Neither `ken` nor `ken-mcp` accepts `--version` or `version`.**
   - `ken --version` and `ken version` exit `2` and print full usage stderr (`ken status` is the command that prints build metadata).
   - `ken-mcp --version` and `ken-mcp version` ignore CLI flags, start the stdio MCP server, emit `SECURITY: KEN_MCP_ALLOWED_REPO_ROOTS is not set` on stderr, and block on stdin until EOF. A user or packaging check running `ken-mcp --version` in a terminal hangs waiting for JSON-RPC input.
2. **F2 — `Error` (22:27:17): Official `v1.20.1` release binary reports `v1.20.1+dirty` in `ken status` and `version: "0"` in MCP `initialize`.**
   - `.goreleaser.yml` passes `-ldflags "-X main.version={{.Version}} -X main.commit={{.Commit}}"`, which sets unreferenced `main.*` symbols while `internal/status` reads `debug.ReadBuildInfo()` (`vcs.modified=true`, triggered after `.goreleaser.yml`'s `before.hooks: [go mod tidy]` or archive staging), and `mcp`'s `Implementation.Version` reports `"0"`.
3. **F3 — `Guessed` (22:27:15): `README.md` Quickstart passes `--model ~/.ken/model` explicitly even though `~/.ken/model` is already the default.**
   - Line 58 shows `ken search /path/to/myrepo "save model to disk" --model ~/.ken/model` right after `ken download-model` wrote to `~/.ken/model`; omitting `--model` worked identically (`0.81 s`).
4. **F4 — `Error` (doc drift, 22:27:50): `README.md` § "Tools" states `ken-mcp` exposes 2 core + "seven structural tools", whereas `tools/list` now exposes 16 tools.**
   - The typed Go tools (`go_references`, `go_implementations`, `go_rename_plan`, `go_uses`, `go_check_edit`) plus `tests_for` and `text_refs` shipped after that sentence was written.
5. **F5 — Minor stderr note on deep `$HOME` paths (22:27:49):**
   - When `$HOME` exceeds ~80 characters, `~/.ken/run/mcp-<pid>.sock` exceeds macOS's 104-byte `sun_path` limit; `ken-mcp` degrades gracefully and logs a clear explanation on stderr. Normal `/Users/<name>` home paths stay well below 104 bytes.
