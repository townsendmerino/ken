package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/townsendmerino/ken/engine"
)

func TestSearchWith_TraceBM25(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"alpha.go": "package p\n\n// AlphaBeta computes the alpha beta sum.\nfunc AlphaBeta(x int) int { return x + 1 }\n",
		"gamma.go": "package p\n\n// GammaDelta computes gamma delta.\nfunc GammaDelta(x int) int { return x * 2 }\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	ws, err := engine.Open(ctx, dir, engine.Options{Mode: "bm25"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = ws.Close() }()

	var tr engine.SearchTrace
	hits, eff, err := ws.SearchWith(ctx, "AlphaBeta", 5, engine.ModeBM25, engine.SearchOptions{Trace: &tr})
	if err != nil {
		t.Fatalf("SearchWith: %v", err)
	}
	if eff != engine.ModeBM25 || tr.Mode != engine.ModeBM25 {
		t.Fatalf("mode = %v / trace.Mode = %v, want bm25", eff, tr.Mode)
	}
	if len(hits) == 0 {
		t.Fatal("expected at least one hit")
	}
	if tr.Generation != ws.Status().Generation {
		t.Errorf("trace.Generation = %d, want %d", tr.Generation, ws.Status().Generation)
	}
	if tr.Lexical == nil {
		t.Fatal("bm25 trace missing Lexical stage")
	}
	if tr.Lexical.In == 0 || tr.Lexical.Out == 0 {
		t.Errorf("unexpected lexical counts: %+v", tr.Lexical)
	}
	// Absent is not zero: a bm25 workspace reports no dense, query-embed, fusion, or rerank stage.
	if tr.QueryEmbed != nil || tr.Dense != nil || tr.Fusion != nil || tr.Rerank != nil {
		t.Errorf("bm25 trace populated non-bm25 stages: %+v", tr)
	}
	var sum time.Duration
	for _, st := range []*engine.StageTrace{tr.Lexical, tr.QueryEmbed, tr.Dense, tr.Fusion, tr.Rerank} {
		if st != nil {
			sum += st.Wall
		}
	}
	if sum > tr.Total {
		t.Errorf("stage times (%v) exceed total (%v)", sum, tr.Total)
	}

	// Ranking must be identical to SearchWith(Trace: nil).
	base, _, err := ws.SearchWith(ctx, "AlphaBeta", 5, engine.ModeBM25, engine.SearchOptions{})
	if err != nil {
		t.Fatalf("baseline SearchWith: %v", err)
	}
	if len(base) != len(hits) {
		t.Fatalf("hit count mismatch: traced=%d baseline=%d", len(hits), len(base))
	}
	for i := range hits {
		if hits[i].File != base[i].File || hits[i].StartLine != base[i].StartLine || hits[i].Score != base[i].Score {
			t.Errorf("hit %d differs: traced=%+v baseline=%+v", i, hits[i], base[i])
		}
	}
}
