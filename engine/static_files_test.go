package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/townsendmerino/ken/engine"
)

// An OpenFS Workspace has no root directory: HeadingPath, Sections and
// TextRefs read the indexed corpus, never a same-named file in the process's
// working directory.
func TestOpenFS_ReadsCorpusNotWorkingDir(t *testing.T) {
	fsys := fstest.MapFS{
		"README.md":     {Data: []byte("# Alpha\n\nzzqq marker text\n")},
		"main.go":       {Data: []byte("package main\n\nvar cfg = \"conf/app.yaml\"\n")},
		"conf/app.yaml": {Data: []byte("x: 1\n")},
	}
	ws, err := engine.OpenFS(context.Background(), fsys, engine.StaticOptions{Mode: engine.ModeBM25, Chunker: "regex"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()

	cwd := t.TempDir()
	for rel, body := range map[string]string{
		"README.md": "# Unrelated\n\nzzqq marker text\n",
		"main.go":   "package main\n",
	} {
		if err := os.WriteFile(filepath.Join(cwd, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(cwd)
	ctx := context.Background()

	hits, err := ws.Search(ctx, "zzqq", 5)
	if err != nil || len(hits) == 0 {
		t.Fatalf("Search: %d hits, %v", len(hits), err)
	}
	if got := strings.Join(hits[0].HeadingPath, "/"); got != "Alpha" {
		t.Fatalf("HeadingPath = %q, want %q", got, "Alpha")
	}
	secs, err := ws.Sections(ctx, "README.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(secs) == 0 || strings.Join(secs[len(secs)-1].HeadingPath, "/") != "Alpha" {
		t.Fatalf("Sections = %+v, want the corpus's Alpha section", secs)
	}
	refs, err := ws.TextRefs(ctx, "conf/app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].File != "main.go" || refs[0].Line != 3 {
		t.Fatalf("TextRefs = %+v, want the literal in the corpus's main.go line 3", refs)
	}
}

// An out-of-range StaticOptions.Mode is an error, not an index panic.
func TestOpenFS_InvalidMode(t *testing.T) {
	for _, prebuilt := range [][]byte{nil, []byte("x")} {
		if _, err := engine.OpenFS(context.Background(), fstest.MapFS{}, engine.StaticOptions{Mode: engine.Mode(42), Prebuilt: prebuilt}); err == nil {
			t.Fatalf("OpenFS(Mode 42, prebuilt=%v) = nil error", prebuilt != nil)
		}
	}
}
