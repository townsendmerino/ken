package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// -reps 0 (or negative) used to reach the timing loop with no samples and
// panic indexing the empty slice of durations, after editing the file it
// was asked to Refresh. It is now a usage error before anything runs.
func TestReps_NonPositiveIsAUsageError(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the tool")
	}
	repo := t.TempDir()
	src := "package a\n\nfunc A() {}\n"
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", ".", "-reps", "0", "-refresh", "a.go", repo)
	cmd.Env = append(os.Environ(), "GOWORK=off", "HOME="+t.TempDir(), "KEN_NO_USAGE_STATS=1",
		"GOCACHE="+goEnv(t, "GOCACHE"), "GOMODCACHE="+goEnv(t, "GOMODCACHE"), "GOPATH="+goEnv(t, "GOPATH"))
	out, err := cmd.CombinedOutput()
	if strings.Contains(string(out), "panic:") {
		t.Fatalf("-reps 0 panicked:\n%s", out)
	}
	if err == nil || !strings.Contains(string(out), "-reps") {
		t.Fatalf("want a usage error naming -reps, got err=%v:\n%s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "a.go")); string(got) != src {
		t.Fatalf("the refresh file was left edited:\n%s", got)
	}
}

func goEnv(t *testing.T, key string) string {
	t.Helper()
	out, err := exec.Command("go", "env", key).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}
