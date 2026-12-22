# ken — 30-second terminal demo (local hybrid code search + Go type queries)
#
# Render from the repo root (with `ken` on PATH and ~/.ken/model populated via `ken download-model`):
#   ken doctor > /dev/null     # warm macOS exec verification once
#   vhs demo/demo.tape         -> docs/assets/demo.gif + docs/assets/demo.mp4
#   (needs `vhs`, `ttyd`, and `ffmpeg` on PATH)

Output docs/assets/demo.gif
Output docs/assets/demo.mp4

Set Shell "bash"
Set FontSize 21
Set Width 1100
Set Height 660
Set Padding 20
Set TypingSpeed 35ms

Hide
Type 'test -n "$KEN_DEMO_STAGE" && cd "$KEN_DEMO_STAGE"; export PS1="$ "; clear' Enter
Sleep 800ms
Show

# --- 1. Health check: one static Go binary, in-process 16M Model2Vec ---
Type "ken doctor" Sleep 400ms Enter
Sleep 2.2s

# --- 2. Natural-language hybrid search (BM25 + semantic embeddings + RRF) ---
Type 'ken search . "prevent SSRF when cloning private or loopback git URLs" -k 3' Sleep 500ms Enter
Sleep 4.5s

# --- 3. Type-checked Go reference query across packages ---
Type "ken go refs . FormatResults" Sleep 500ms Enter
Sleep 4.8s
