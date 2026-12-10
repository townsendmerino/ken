package search

import (
	"maps"
	"strings"

	"github.com/townsendmerino/aikit/v2/chunk"
)

// Test-only forms of the rerank helpers: production runs the in-place and
// whole-chunk paths.

// chunkDefinesSymbol reports whether content contains a definition of
// symbol. The general keyword set matches case-sensitively (as semble's
// non-(?i) pattern did); the SQL DDL set matches case-insensitively — so
// the captured-name comparison mirrors that: exact for general, EqualFold
// for SQL.
func chunkDefinesSymbol(content, symbol string) bool {
	for _, m := range defGeneralPattern.FindAllStringSubmatch(content, -1) {
		if lastIdentComponent(m[1]) == symbol {
			return true
		}
	}
	for _, m := range defSQLPattern.FindAllStringSubmatch(content, -1) {
		if strings.EqualFold(lastIdentComponent(m[1]), symbol) {
			return true
		}
	}
	return false
}

// applyQueryBoost is semble boosting.apply_query_boost. Returns a new map
// (may contain non-candidate chunk indices the scans injected).
//
// predicted, when non-empty, is the Stage-7a transform #2 vocab-gap
// expansion. Predicted identifiers participate in the embedded-symbol
// boost path at predictedSymbolBoostScale (== embeddedSymbolBoostScale
// in v0), letting a good prediction reward chunks whose stem/definition
// matches the predicted name. nil/empty is a no-op.
func applyQueryBoost(combined map[int]float64, query string, chunks []chunk.Chunk, predicted []string) map[int]float64 {
	if len(combined) == 0 {
		return combined
	}
	boosted := make(map[int]float64, len(combined))
	maps.Copy(boosted, combined)
	return applyQueryBoostInPlace(boosted, query, chunks, predicted)
}
