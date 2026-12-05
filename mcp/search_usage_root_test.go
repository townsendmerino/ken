package mcp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/townsendmerino/ken/engine"
)

type capRecorder struct{ fileChars, calls int }

func (r *capRecorder) Record(_ string, _, _, fileChars int) { r.calls++; r.fileChars += fileChars }

// For a repo given by URL, the files are in the clone directory; the usage
// record's file_chars (what the agent did not have to read) must come from
// there, not from paths joined onto the URL string.
func TestSearchUsage_URLRepoStatsCloneDir(t *testing.T) {
	dir := t.TempDir()
	body := []byte("package a\n\n// UniqueMarkerFunction does a thing.\nfunc UniqueMarkerFunction() int { return 1 }\n")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	ws, err := engine.Open(context.Background(), dir, engine.Options{Mode: "bm25", Chunker: "regex"})
	if err != nil {
		t.Fatal(err)
	}
	cache := NewCache(2, func(ctx context.Context, source string) (*RepoBundle, func(), error) {
		return &RepoBundle{Workspace: ws}, nil, nil // stands in for a CloneShallow'd repo
	})
	defer cache.Close()
	rec := &capRecorder{}
	cfg := &Config{Cache: cache, UsageRecorder: rec}
	if _, _, err := handleSearch(context.Background(), cfg, SearchArgs{Query: "UniqueMarkerFunction", Repo: "https://example.com/org/repo"}); err != nil {
		t.Fatal(err)
	}
	if rec.calls != 1 || rec.fileChars != len(body) {
		t.Fatalf("usage record: calls=%d file_chars=%d, want 1 and %d (size of a.go in the clone)", rec.calls, rec.fileChars, len(body))
	}
}
