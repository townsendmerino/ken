package engine_test

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/townsendmerino/ken/engine"
)

// openDir opens dir with opts and closes it when the test ends.
func openDir(t *testing.T, dir string, opts engine.Options) *engine.Workspace {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ws, err := engine.Open(ctx, dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	return ws
}

// k <= 0 asks for nothing; a huge k is bounded by the corpus. Neither may
// panic (a negative k used to reach make([]Result, 0, k)).
func TestSearch_KOutOfRange(t *testing.T) {
	opts := []engine.Options{{Mode: "bm25"}}
	if md := modelDirIfPresent(); md != "" {
		opts = append(opts, engine.Options{Mode: "hybrid", ModelDir: md}, engine.Options{Mode: "semantic", ModelDir: md})
	} else {
		t.Log("testdata/model absent: dense modes and FindRelated not checked")
	}
	ctx := context.Background()
	for _, o := range opts {
		ws := openDir(t, writeTestRepo(t), o)
		for _, k := range []int{-1, math.MinInt, 0} {
			hits, err := ws.Search(ctx, "Foo", k)
			if err != nil || len(hits) != 0 {
				t.Fatalf("mode %s: Search(k=%d) = %d hits, %v; want 0, nil", o.Mode, k, len(hits), err)
			}
			if o.Mode != "bm25" {
				hits, err := ws.FindRelated(ctx, "sample.go", 4, k)
				if err != nil || len(hits) != 0 {
					t.Fatalf("mode %s: FindRelated(k=%d) = %d hits, %v; want 0, nil", o.Mode, k, len(hits), err)
				}
			}
		}
		hits, err := ws.Search(ctx, "Foo", math.MaxInt)
		if err != nil || len(hits) == 0 {
			t.Fatalf("mode %s: Search(k=MaxInt) = %d hits, %v", o.Mode, len(hits), err)
		}
		if o.Mode != "bm25" {
			if _, err := ws.FindRelated(ctx, "sample.go", 4, math.MaxInt); err != nil {
				t.Fatalf("mode %s: FindRelated(k=MaxInt): %v", o.Mode, err)
			}
		}
	}
}

// modelDirIfPresent is testdata/model when it holds a model, else "".
func modelDirIfPresent() string {
	if md := filepath.Join("..", "testdata", "model"); fileExists(filepath.Join(md, "model.safetensors")) {
		return md
	}
	return ""
}
