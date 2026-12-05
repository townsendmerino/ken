package mcp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/townsendmerino/ken/internal/testenv"
)

// recently_changed works on a linked git worktree (`git worktree add`) and
// on a subdirectory of a repository: both are directories ken indexes and
// searches, and both have history.
func TestRecentlyChanged_LinkedWorktreeAndSubdir(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir, repo := makeTempRepo(t)
	commitFile(t, dir, repo, "src/api/a.go", "package api\n", "add api", time.Now().Add(-time.Hour))
	wt := filepath.Join(t.TempDir(), "wt")
	cmd := testenv.Command(t, "git", "worktree", "add", "-q", "-b", "side", wt)
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, b)
	}
	if _, err := os.Stat(filepath.Join(wt, ".git")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, repo, file string }{
		{"linked worktree", wt, "src/api/a.go"},
		// Paths are reported relative to the directory the agent named.
		{"subdirectory", filepath.Join(dir, "src"), "api/a.go"},
	} {
		res, _, _ := handleRecentlyChanged(context.Background(), &Config{}, RecentlyChangedArgs{Repo: tc.repo})
		got := extractText(t, res)
		if !strings.Contains(got, "add api") || !strings.Contains(got, "`"+tc.file+"`") {
			t.Errorf("%s: recently_changed(%s) = %q, want the commit 'add api' touching %s", tc.name, tc.repo, got, tc.file)
		}
	}
}
