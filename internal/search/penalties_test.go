package search

import (
	"testing"

	"github.com/townsendmerino/aikit/v2/chunk"
)

func TestFilePathPenalty(t *testing.T) {
	cases := map[string]float64{
		"pkg/auth.go":        1.0,                             // clean
		"foo_test.go":        strongPenalty,                   // test file
		"pkg/tests/x.go":     strongPenalty,                   // test dir
		"a/__init__.py":      moderatePenalty,                 // re-export barrel
		"compat/x.go":        strongPenalty,                   // compat dir
		"legacy/y.go":        strongPenalty,                   // legacy dir
		"examples/z.go":      strongPenalty,                   // examples dir
		"types/foo.d.ts":     mildPenalty,                     // .d.ts stub
		"tests/foo_test.go":  strongPenalty,                   // test file AND dir → single 0.3
		"legacy/__init__.py": strongPenalty * moderatePenalty, // 0.3 * 0.5
		"x.d.ts":             mildPenalty,
	}
	for p, want := range cases {
		if got := filePathPenalty(p); !approx(got, want) {
			t.Errorf("filePathPenalty(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestRerankTopK_SaturationDecay(t *testing.T) {
	chunks := []chunk.Chunk{
		mkChunk("a.go", "x"), mkChunk("a.go", "y"), mkChunk("a.go", "z"),
	}
	chunks[1].StartLine, chunks[1].EndLine = 2, 2
	chunks[2].StartLine, chunks[2].EndLine = 3, 3
	got := rerankTopK(map[int]float64{0: 1.0, 1: 1.0, 2: 1.0}, chunks, 5, false, fileSaturationThresh, fileSaturationDecay)
	// Same file: 1st keeps 1.0, 2nd ×0.5, 3rd ×0.25.
	want := []float64{1.0, 0.5, 0.25}
	if len(got) != 3 {
		t.Fatalf("got %d items, want 3", len(got))
	}
	for i, w := range want {
		if !approx(got[i].score, w) {
			t.Errorf("rank %d score = %v, want %v", i, got[i].score, w)
		}
	}
}

func TestRerankTopK_PenaltyGatingAndTopK(t *testing.T) {
	chunks := []chunk.Chunk{mkChunk("svc_test.go", "x"), mkChunk("svc.go", "y")}
	chunks[1].StartLine, chunks[1].EndLine = 2, 2

	// penalise on: test file drops to 0.3, so svc.go (1.0) ranks first.
	on := rerankTopK(map[int]float64{0: 1.0, 1: 1.0}, chunks, 5, true, fileSaturationThresh, fileSaturationDecay)
	if on[0].idx != 1 {
		t.Errorf("with penalties, top idx = %d, want 1 (test file penalised)", on[0].idx)
	}
	if !approx(on[1].score, strongPenalty) {
		t.Errorf("penalised test-file score = %v, want %v", on[1].score, strongPenalty)
	}
	// penalise off: tie, deterministic order by start line ⇒ idx 0 first.
	off := rerankTopK(map[int]float64{0: 1.0, 1: 1.0}, chunks, 5, false, fileSaturationThresh, fileSaturationDecay)
	if off[0].score != 1.0 || off[1].score != 1.0 {
		t.Errorf("penalties not gated off: %+v", off)
	}
	// topK truncation.
	if k := rerankTopK(map[int]float64{0: 1.0, 1: 1.0}, chunks, 1, false, fileSaturationThresh, fileSaturationDecay); len(k) != 1 {
		t.Errorf("topK=1 returned %d items", len(k))
	}
}

func TestRerankTopK_SaturationAblation(t *testing.T) {
	chunks := []chunk.Chunk{mkChunk("a.go", "x"), mkChunk("a.go", "y"), mkChunk("a.go", "z")}
	chunks[1].StartLine, chunks[1].EndLine = 2, 2
	chunks[2].StartLine, chunks[2].EndLine = 3, 3
	scores := map[int]float64{0: 1.0, 1: 1.0, 2: 1.0}

	// Shipped: a file's second chunk decays by fileSaturationDecay, the third by its square.
	on := rerankTopK(scores, chunks, 5, false, fileSaturationThresh, fileSaturationDecay)
	if !approx(on[1].score, fileSaturationDecay) || !approx(on[2].score, fileSaturationDecay*fileSaturationDecay) {
		t.Errorf("saturation on: scores %v, %v; want %v, %v", on[1].score, on[2].score, fileSaturationDecay, fileSaturationDecay*fileSaturationDecay)
	}
	// Ablated: no decay.
	off := rerankTopK(scores, chunks, 5, false, 0, fileSaturationDecay)
	for i, it := range off {
		if it.score != 1.0 {
			t.Errorf("saturation off: rank %d score = %v, want 1.0", i, it.score)
		}
	}
}

func TestRerankTopK_SaturationThreshold2(t *testing.T) {
	chunks := []chunk.Chunk{mkChunk("a.go", "x"), mkChunk("a.go", "y"), mkChunk("a.go", "z")}
	chunks[1].StartLine, chunks[1].EndLine = 2, 2
	chunks[2].StartLine, chunks[2].EndLine = 3, 3
	got := rerankTopK(map[int]float64{0: 1.0, 1: 1.0, 2: 1.0}, chunks, 5, false, 2, fileSaturationDecay)
	// First two chunks of a.go keep their score; the third decays once.
	if got[0].score != 1.0 || got[1].score != 1.0 || !approx(got[2].score, fileSaturationDecay) {
		t.Errorf("threshold 2: scores %v %v %v, want 1, 1, %v", got[0].score, got[1].score, got[2].score, fileSaturationDecay)
	}
	if (RankAblation{}).saturationThreshold() != fileSaturationThresh || (RankAblation{SaturationThreshold: 2}).saturationThreshold() != 2 ||
		(RankAblation{NoFileSaturation: true, SaturationThreshold: 2}).saturationThreshold() != 0 {
		t.Error("RankAblation.saturationThreshold resolution wrong")
	}
}

func TestRerankTopK_SaturationDecayOverride(t *testing.T) {
	chunks := []chunk.Chunk{mkChunk("a.go", "x"), mkChunk("a.go", "y"), mkChunk("a.go", "z")}
	chunks[1].StartLine, chunks[1].EndLine = 2, 2
	chunks[2].StartLine, chunks[2].EndLine = 3, 3
	abl := RankAblation{SaturationDecay: 0.8}
	got := rerankTopK(map[int]float64{0: 1.0, 1: 1.0, 2: 1.0}, chunks, 5, false, abl.saturationThreshold(), abl.saturationDecay())
	// Threshold 1 (shipped): the second chunk decays once, the third twice, by 0.8.
	if got[0].score != 1.0 || !approx(got[1].score, 0.8) || !approx(got[2].score, 0.64) {
		t.Errorf("decay 0.8: scores %v %v %v, want 1, 0.8, 0.64", got[0].score, got[1].score, got[2].score)
	}
	if (RankAblation{}).saturationDecay() != fileSaturationDecay {
		t.Error("zero RankAblation must use the shipped fileSaturationDecay")
	}
}
