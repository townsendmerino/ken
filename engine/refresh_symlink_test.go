package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/townsendmerino/ken/engine"
)

// Refresh never indexes a file reached through a symlinked directory: the
// initial walk doesn't follow one, and its target may be outside the root.
func TestRefresh_SymlinkedDirIsNotFollowed(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.go"), []byte("package s\n\n// zzsecret token\nfunc S() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := writeTestRepo(t)
	if err := os.Symlink(outside, filepath.Join(dir, "ext")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	ws := openDir(t, dir, engine.Options{Mode: "bm25"})
	ctx := context.Background()
	if err := ws.Refresh(ctx, []string{"ext/secret.go"}, nil); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	hits, err := ws.Search(ctx, "zzsecret", 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		if strings.HasPrefix(h.File, "ext/") {
			t.Fatalf("Refresh indexed %s through a symlinked directory", h.File)
		}
	}
	if defs, err := ws.Definition(ctx, "S"); err == nil {
		for _, d := range defs {
			if strings.HasPrefix(d.File, "ext/") {
				t.Fatalf("structural index took %s through a symlinked directory", d.File)
			}
		}
	}
}
