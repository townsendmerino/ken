package search

import (
	"time"

	"github.com/townsendmerino/aikit/v2/bm25"
	"github.com/townsendmerino/aikit/v2/fuse"
)

// StageTrace is one retrieval stage's wall time and candidate counts.
// Absent stages are nil pointers on SearchTrace ("absent is not zero").
type StageTrace struct {
	Wall time.Duration `json:"wall_ns"`
	In   int           `json:"in"`
	Out  int           `json:"out"`
}

// SearchTrace records per-stage wall time, candidate counts, effective mode, and
// index generation for a single search query. Nil stages did not run.
type SearchTrace struct {
	Mode       Mode          `json:"mode"`
	Generation uint64        `json:"generation"`
	Total      time.Duration `json:"total_ns"`
	Lexical    *StageTrace   `json:"lexical,omitempty"`
	QueryEmbed *StageTrace   `json:"query_embed,omitempty"`
	Dense      *StageTrace   `json:"dense,omitempty"`
	Fusion     *StageTrace   `json:"fusion,omitempty"`
	Rerank     *StageTrace   `json:"rerank,omitempty"`
}

// SearchModeTracedScoped runs the same retrieval pipeline as SearchModeAblatedScoped
// and populates tr with per-stage wall times and candidate counts. When tr is nil,
// it delegates directly to SearchModeAblatedScoped with no timing overhead.
func (ix *Index) SearchModeTracedScoped(query string, k int, mode Mode, alphas AlphaPair, abl RankAblation, allow *ChunkSet, tr *SearchTrace) ([]Result, Mode) {
	if tr == nil {
		return ix.SearchModeAblatedScoped(query, k, mode, alphas, abl, allow)
	}
	t0 := time.Now()
	eff := ix.resolveMode(mode)
	*tr = SearchTrace{Mode: eff}

	if k <= 0 {
		tr.Total = time.Since(t0)
		return nil, eff
	}

	corpusN := len(ix.chunks)
	if allow != nil {
		corpusN = allow.Len()
	}

	var qVec []float32
	if eff != ModeBM25 {
		tEmbed := time.Now()
		qVec = ix.model.Encode(query)
		tr.QueryEmbed = &StageTrace{Wall: time.Since(tEmbed), In: 1, Out: 1}
	}

	k = min(k, len(ix.chunks))
	overFetch := k
	if allow == nil {
		overFetch += ix.tombstoneCount()
	}

	var results []Result
	switch eff {
	case ModeBM25:
		tLex := time.Now()
		hits := bm25TopK(ix.bm, bm25.Tokenize(query), overFetch, allow)
		results = ix.collectResults(len(hits), k, func(i int) (int, float64) { return hits[i].Doc, hits[i].Score })
		tr.Lexical = &StageTrace{Wall: time.Since(tLex), In: corpusN, Out: len(hits)}

	case ModeSemantic:
		tDense := time.Now()
		hits := queryDense(ix.flat, qVec, overFetch, allow)
		results = ix.collectResults(len(hits), k, func(i int) (int, float64) { return hits[i].Index, hits[i].Score })
		tr.Dense = &StageTrace{Wall: time.Since(tDense), In: corpusN, Out: len(hits)}

	case ModeHybrid:
		f := ix.fuseArmsTraced(query, qVec, overFetch, alphas, allow, corpusN, tr)
		tRank := time.Now()
		ranked := hybridRankFused(f, query, ix.chunks, overFetch, nil, abl)
		results = ix.collectResults(len(ranked), k, func(i int) (int, float64) { return ranked[i].idx, ranked[i].score })
		tr.Fusion.Wall += time.Since(tRank)
		tr.Fusion.Out = len(results)

	case ModeHybridRerank:
		fetch := max(ix.rerankCfg.rerankN, k)
		f := ix.fuseArmsTraced(query, qVec, fetch, alphas, allow, corpusN, tr)
		tRank := time.Now()
		ranked := hybridRankFused(f, query, ix.chunks, fetch, nil, abl)
		stage1 := ix.collectResults(len(ranked), len(ranked), func(i int) (int, float64) { return ranked[i].idx, ranked[i].score })
		tr.Fusion.Wall += time.Since(tRank)
		tr.Fusion.Out = len(stage1)

		tRerank := time.Now()
		results = applyReranker(ix.reranker, query, stage1, ix.rerankCfg)
		if len(results) > k {
			results = results[:k]
		}
		tr.Rerank = &StageTrace{Wall: time.Since(tRerank), In: len(stage1), Out: len(results)}
	}

	tr.Total = time.Since(t0)
	return results, eff
}

func (ix *Index) fuseArmsTraced(query string, qVec []float32, topK int, alphas AlphaPair, allow *ChunkSet, corpusN int, tr *SearchTrace) fusedArms {
	alpha := resolveAlpha(query, alphas)
	candidateCount := topK * candidateOverfetch

	tDense := time.Now()
	semHits := queryDense(ix.flat, qVec, candidateCount, allow)
	semOrder := make([]int, len(semHits))
	for i, h := range semHits {
		semOrder[i] = h.Index
	}
	tr.Dense = &StageTrace{Wall: time.Since(tDense), In: corpusN, Out: len(semOrder)}

	tLex := time.Now()
	bmHits := bm25TopK(ix.bm, bm25.Tokenize(query), candidateCount, allow)
	bmOrder := make([]int, 0, len(bmHits))
	for _, h := range bmHits {
		if h.Score > 0 {
			bmOrder = append(bmOrder, h.Doc)
		}
	}
	tr.Lexical = &StageTrace{Wall: time.Since(tLex), In: corpusN, Out: len(bmOrder)}

	tFuse := time.Now()
	weights := [2]float64{alpha, 1.0 - alpha}
	fused := fuse.RRFWeighted(fuse.DefaultK, weights[:], semOrder, bmOrder)
	combined := make(map[int]float64, len(fused))
	for _, r := range fused {
		combined[r.Key] = r.Score
	}
	tr.Fusion = &StageTrace{Wall: time.Since(tFuse), In: len(semOrder) + len(bmOrder), Out: len(combined)}

	return fusedArms{alpha: alpha, semOrder: semOrder, bmOrder: bmOrder, combined: combined}
}
