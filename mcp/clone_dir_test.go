package mcp

import (
	"context"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/townsendmerino/ken/internal/testenv"
)

// gitHTTPServer serves one git repository over smart HTTP (git http-backend
// behind net/http/cgi) and returns its clone URL. Skips without git.
func gitHTTPServer(t *testing.T) string {
	t.Helper()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	out, err := testenv.Command(t, gitBin, "--exec-path").Output()
	if err != nil {
		t.Skipf("git --exec-path: %v", err)
	}
	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("no git-http-backend: %v", err)
	}
	root := t.TempDir()
	repo := filepath.Join(root, "r")
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := testenv.Command(t, gitBin, args...)
		cmd.Dir = dir
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run(repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(repo, "add", "a.go")
	run(repo, "commit", "-q", "-m", "init")
	h := &cgi.Handler{
		Path: backend,
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL + "/r"
}

// Two clones of the same URL (two ken-mcp processes on one machine, or a
// rebuild after a purge/eviction while the old bundle is still being reaped)
// must not share a working tree: one's cleanup must not delete the other's.
func TestCloneShallow_SameURLClonesDoNotShareDir(t *testing.T) {
	url := gitHTTPServer(t)
	t.Setenv(envAllowPrivateClone, "1")
	t.Setenv("TMPDIR", t.TempDir())

	dirA, cleanA, err := CloneShallow(context.Background(), url)
	if err != nil {
		t.Fatalf("clone A: %v", err)
	}
	defer cleanA()
	dirB, cleanB, err := CloneShallow(context.Background(), url)
	if err != nil {
		t.Fatalf("clone B: %v", err)
	}
	defer cleanB()

	// The first owner is done with its clone (evicted / process exits).
	cleanA()

	if _, err := os.Stat(filepath.Join(dirB, "a.go")); err != nil {
		t.Fatalf("clone B's working tree was deleted by clone A's cleanup (dirA=%s dirB=%s): %v", dirA, dirB, err)
	}
}
