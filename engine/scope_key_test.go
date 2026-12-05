package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/townsendmerino/ken/engine"
)

// Different scopes never share a compiled set. Languages ["go,py"] (one
// extension ".go,py", matching nothing) and ["go","py"] used to collide in the
// scope cache, and whichever ran first answered for both.
func TestScopeCache_DistinctScopesDoNotCollide(t *testing.T) {
	dir := writeTestRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "x.py"), []byte("def foo():\n    return 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	open := func() *engine.Workspace {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ws, err := engine.Open(ctx, dir, engine.Options{Mode: "bm25"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ws.Close() })
		return ws
	}
	// truth is a scope's size on a Workspace whose cache has seen nothing else.
	truth := func(s engine.Scope) int {
		_, n := open().ScopeSize(s)
		return n
	}
	pairs := [][2]engine.Scope{
		{{Languages: []string{"go,py"}}, {Languages: []string{"go", "py"}}},
		{{PathContains: "sample", ExcludePathContains: ".go"}, {PathContains: "sample.go", ExcludePathContains: ""}},
	}
	for _, p := range pairs {
		for _, order := range [][2]engine.Scope{p, {p[1], p[0]}} {
			ws := open()
			for _, s := range order {
				if _, got := ws.ScopeSize(s); got != truth(s) {
					t.Fatalf("after %+v, ScopeSize(%+v) = %d, want %d", order[0], s, got, truth(s))
				}
			}
		}
	}
	if n := truth(engine.Scope{Languages: []string{"go", "py"}}); n == 0 {
		t.Fatal("fixture: no chunks in scope go+py")
	}
	// Equivalent spellings agree (and may share a cache entry).
	ws := open()
	_, a := ws.ScopeSize(engine.Scope{Languages: []string{"Go", ".PY", " go "}})
	_, b := ws.ScopeSize(engine.Scope{Languages: []string{"py", "go"}})
	if a != b {
		t.Fatalf("equivalent Languages differ: %d vs %d", a, b)
	}
}
