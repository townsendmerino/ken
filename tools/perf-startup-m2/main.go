// Command perf-startup-m2 measures ken-mcp's startup wall (process start to the
// "starting" log line) with KEN_MCP_RERANK off vs on. Pre-M2, the on-cell paid
// the ~491 ms encoder.Load before "starting"; post-M2 that's deferred to the
// first hybrid+rerank query, so the two cells should land within noise.
// Replaces scripts/perf_startup_m2.sh.
//
//	go run ./tools/perf-startup-m2 [iterations]   (default: 5 per cell)
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/townsendmerino/ken/internal/devtools"
)

func main() {
	n := 5
	if len(os.Args) > 1 {
		if v, err := strconv.Atoi(os.Args[1]); err == nil && v > 0 {
			n = v
		}
	}
	root, err := devtools.RepoRoot()
	if err != nil {
		fatal(err)
	}
	bin := filepath.Join(os.TempDir(), fmt.Sprintf("ken-mcp-perf-%d", os.Getpid()))
	defer func() { _ = os.Remove(bin) }()
	fmt.Printf("building %s...\n", bin)
	if err := devtools.Run(root, nil, "go", "build", "-o", bin, "./cmd/ken-mcp"); err != nil {
		fatal(err)
	}

	home, _ := os.UserHomeDir()
	fmt.Printf("\nken-mcp startup wall (n=%d per cell)\n\n", n)

	base := os.Environ()
	// Cell A: KEN_MCP_RERANK unset (baseline).
	summarize("KEN_MCP_RERANK unset (baseline)", sample(bin, cellEnv(base, false, home), n))

	// Cell B: KEN_MCP_RERANK=on with M2 (lazy load). The model dir is stat'd by
	// the resolver but not loaded, so it need only exist.
	summarize("KEN_MCP_RERANK=on  (M2 lazy)", sample(bin, cellEnv(base, true, home), n))

	fmt.Println("\nM0 prior measurement: encoder.Load(f32) = 491 ms in isolation.")
	fmt.Println("Pre-M2 the on-cell would have paid that ~491 ms before 'starting'.")
}

// cellEnv builds one cell's child environment from base. The timer waits
// for ken-mcp's "starting " line, which is logged at info level while
// KEN_MCP_LOG_LEVEL defaults to warn — so the level is pinned to info here
// (overriding whatever the caller's shell has). Without it every launch
// ran to the deadline. KEN_MCP_RERANK* is dropped from base and set only
// for the rerank-on cell.
func cellEnv(base []string, rerank bool, home string) []string {
	env := make([]string, 0, len(base)+3)
	for _, kv := range base {
		if strings.HasPrefix(kv, "KEN_MCP_RERANK=") || strings.HasPrefix(kv, "KEN_MCP_LOG_LEVEL=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "KEN_MCP_LOG_LEVEL=info")
	if rerank {
		env = append(env, "KEN_MCP_RERANK=on",
			"KEN_MCP_RERANK_MODEL_DIR="+filepath.Join(home, ".ken", "rerank-model"))
	}
	return env
}

// sample launches the binary n times with env and returns the per-launch
// startup wall in milliseconds (start → the "starting " stderr line).
func sample(bin string, env []string, n int) []float64 {
	out := make([]float64, 0, n)
	for range n {
		ms, err := timeStartup(bin, env)
		if err != nil {
			fatal(err)
		}
		out = append(out, ms)
	}
	return out
}

// startupDeadline bounds one launch; reaching it is an error, not a sample.
const startupDeadline = 30 * time.Second

// timeStartup launches bin, waits until its stderr contains "starting ", then
// kills it — returning the elapsed wall in ms. stderr goes to a temp file we
// poll every 5 ms (matches the shell harness; avoids pipe-drain races). A
// child that exits, or is still silent at the deadline, is an error: timing
// it would put the failure into the median as a startup sample.
func timeStartup(bin string, env []string) (float64, error) {
	f, err := os.CreateTemp("", "ken-mcp-perf-*.stderr")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.Remove(f.Name()) }()

	cmd := exec.Command(bin)
	cmd.Env = env
	cmd.Stderr = f
	// Stdin left nil (/dev/null): ken-mcp prints "starting" during init before
	// reading the JSON-RPC channel, so we catch it before an EOF-driven exit.
	start := time.Now()
	if err := cmd.Start(); err != nil {
		_ = f.Close()
		return 0, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	defer func() {
		_ = cmd.Process.Kill()
		<-exited
		_ = f.Close()
	}()
	deadline := start.Add(startupDeadline)
	for {
		if data, _ := os.ReadFile(f.Name()); strings.Contains(string(data), "starting ") {
			return float64(time.Since(start).Microseconds()) / 1000.0, nil
		}
		select {
		case werr := <-exited:
			exited <- werr // let the deferred cleanup's receive return
			data, _ := os.ReadFile(f.Name())
			if strings.Contains(string(data), "starting ") {
				return float64(time.Since(start).Microseconds()) / 1000.0, nil
			}
			return 0, fmt.Errorf("%s exited before logging \"starting\" (%v); stderr:\n%s", bin, werr, data)
		default:
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("%s did not log \"starting\" within %s (is KEN_MCP_LOG_LEVEL above info?)", bin, startupDeadline)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func summarize(label string, samples []float64) {
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	median := sorted[(len(sorted)-1)/2]
	fmt.Printf("  %-34s median=%7.2fms  min=%7.2fms  max=%7.2fms\n",
		label, median, sorted[0], sorted[len(sorted)-1])
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "perf-startup-m2:", err)
	os.Exit(1)
}
