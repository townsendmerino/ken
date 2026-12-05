package server

import (
	"context"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/townsendmerino/ken/engine"
	"github.com/townsendmerino/ken/internal/search"

	"github.com/townsendmerino/ken/internal/testenv"
)

// servedRepo commits files into a fresh repository and serves it over smart
// HTTP (git http-backend behind net/http/cgi); returns the clone URL.
func servedRepo(t *testing.T, files map[string][]byte) string {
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
	run := func(args ...string) {
		t.Helper()
		cmd := testenv.Command(t, gitBin, args...)
		cmd.Dir = repo
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
	}
	for name, body := range files {
		p := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "main")
	run("add", "-A")
	run("commit", "-q", "-m", "init")
	srv := httptest.NewServer(&cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}})
	t.Cleanup(srv.Close)
	return srv.URL + "/r"
}

// A repository fetched by URL is untrusted input; a .ken/index.bin it
// happens to carry was not placed by this server's operator. It must neither
// stop the repository from being indexed nor stand in for its files.
func TestRepoBuilder_ClonedRepoIgnoresItsPrebuiltIndex(t *testing.T) {
	decoy := fstest.MapFS{"decoy.go": {Data: []byte("package d\n\nfunc Decoy() {}\n")}}
	real := []byte("package a\n\nfunc RealFunction() int { return 1 }\n")
	for _, tc := range []struct{ name, chunker string }{
		{"other chunker", "line"},
		{"same settings", "regex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, err := engine.BuildIndexBytes(decoy, engine.BuildIndexOptions{Mode: engine.ModeBM25, Chunker: tc.chunker})
			if err != nil {
				t.Fatal(err)
			}
			url := servedRepo(t, map[string][]byte{"a.go": real, ".ken/index.bin": bin})
			t.Setenv("KEN_ALLOW_PRIVATE_CLONE_TARGETS", "1")
			t.Setenv("TMPDIR", t.TempDir())
			rb := &repoBuilder{
				logger:   quietLogger(),
				bs:       &buildState{mode: search.ModeBM25, modeStr: "bm25"},
				chunker:  "regex",
				dbExtras: &dbExtras{},
			}
			bundle, cleanup, err := rb.Build(context.Background(), url)
			if err != nil {
				t.Fatalf("Build(%s) failed because of the clone's own .ken/index.bin: %v", url, err)
			}
			defer cleanup()
			defer func() { _ = bundle.Workspace.Close() }()
			hits, _ := bundle.Workspace.Search(context.Background(), "RealFunction", 5)
			files := []string{}
			for _, h := range hits {
				files = append(files, h.File)
			}
			if len(hits) == 0 || hits[0].File != "a.go" {
				t.Fatalf("search over the clone returned %v, want a.go (the repo's file), not the shipped index's contents", files)
			}
		})
	}
}
