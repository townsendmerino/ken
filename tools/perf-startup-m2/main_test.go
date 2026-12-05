package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// ken-mcp logs "starting " at info, and KEN_MCP_LOG_LEVEL defaults to warn:
// unless the child's level is pinned, every launch ran to the deadline and
// was recorded as a ~30 s startup.
func TestCellEnv_PinsInfoLogLevel(t *testing.T) {
	base := []string{"PATH=/bin", "KEN_MCP_LOG_LEVEL=error", "KEN_MCP_RERANK=on"}
	for _, rerank := range []bool{false, true} {
		env := cellEnv(base, rerank, "/home/u")
		var levels []string
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, "KEN_MCP_LOG_LEVEL="); ok {
				levels = append(levels, v)
			}
		}
		if !slices.Equal(levels, []string{"info"}) {
			t.Errorf("rerank=%v: KEN_MCP_LOG_LEVEL values %v, want [info]", rerank, levels)
		}
		if got := slices.Contains(env, "KEN_MCP_RERANK=on"); got != rerank {
			t.Errorf("rerank=%v: KEN_MCP_RERANK=on present = %v", rerank, got)
		}
		if !slices.Contains(env, "PATH=/bin") {
			t.Errorf("rerank=%v: base entry dropped", rerank)
		}
	}
}

func writeStub(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ken-mcp")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// A child that exits without logging "starting " was timed until the 30 s
// deadline and returned as a startup sample.
func TestTimeStartup_ChildExitIsAnError(t *testing.T) {
	stub := writeStub(t, "echo 'level=error bad config' >&2\nexit 1\n")
	start := time.Now()
	ms, err := timeStartup(stub, os.Environ())
	if err == nil {
		t.Fatalf("got a %.0f ms sample for a child that exited without starting", ms)
	}
	if !strings.Contains(err.Error(), "bad config") {
		t.Errorf("error should include the child's stderr: %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("exit detected only after %s", time.Since(start))
	}
}

func TestTimeStartup_MeasuresStartingLine(t *testing.T) {
	stub := writeStub(t, "echo 'level=info starting (mode=bm25)' >&2\nexec sleep 30\n")
	ms, err := timeStartup(stub, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if ms <= 0 || ms > 10_000 {
		t.Fatalf("startup = %.1f ms", ms)
	}
}
