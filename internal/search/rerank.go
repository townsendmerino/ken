package search

import (
	"maps"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/townsendmerino/aikit/v2/chunk"
)

// Query-type boosts — ported verbatim from semble ranking/boosting.py and
// the split_identifier helper from semble tokens.py. Score maps are keyed
// by index into the index's master chunk slice (semble keys by hashable
// Chunk; an index is the deterministic Go equivalent).
//
// Divergences from the Stage-4 prompt's reconstruction (live source wins,
// see ken-prompts.md Prompt 4 patch notes):
//   - boosts are ADDITIVE and scaled by the candidate set's max score
//     (`score += maxScore * mult * tier`), not `score *= 3.0`;
//   - a chunk whose file stem matches the symbol gets a ×1.5 tier;
//   - symbol queries get definition boost only; NL queries get BOTH
//     stem-match AND embedded-symbol boosts;
//   - the boosts may INJECT non-candidate chunks (stem/define matches that
//     were not in the RRF pool) into the result set.

const (
	definitionBoostMultiplier = 3.0
	stemBoostMultiplier       = 1.0
	fileCoherenceBoostFrac    = 0.2
	embeddedSymbolBoostScale  = 0.5
	embeddedStemMinLen        = 4
)

// definitionKeywords is semble's _DEFINITION_KEYWORDS — case-sensitive.
var definitionKeywords = []string{
	"class", "module", "defmodule", "def", "interface", "struct", "enum",
	"trait", "type", "func", "function", "object", "abstract class",
	"data class", "fn", "fun", "package", "namespace", "protocol",
	"record", "typedef",
}

// sqlDefinitionKeywords — matched case-insensitively (SQL DDL).
var sqlDefinitionKeywords = []string{
	"CREATE TABLE", "CREATE VIEW", "CREATE PROCEDURE", "CREATE FUNCTION",
}

// concurrency: built once at init, read-only thereafter — safe for
// concurrent reads. Do NOT add runtime writes (would race the search path;
// see defPatternCache + CONTRIBUTING.md → Concurrency).
var stopwords = func() map[string]struct{} {
	m := map[string]struct{}{}
	for w := range strings.FieldsSeq(
		"a an and are as at be by do does for from has have how if in is it not of on or the to was" +
			" what when where which who why with") {
		m[w] = struct{}{}
	}
	return m
}()

// embeddedSymbolRE is semble's _EMBEDDED_SYMBOL_RE: PascalCase / camelCase
// identifiers embedded in an NL query (excludes plain words and acronyms).
var embeddedSymbolRE = regexp.MustCompile(
	`\b(?:[A-Z][a-z][a-zA-Z0-9]*[A-Z][a-zA-Z0-9]*|[a-z][a-zA-Z0-9]*[A-Z][a-zA-Z0-9]+)\b`)

var stemWordRE = regexp.MustCompile(`[a-zA-Z_][a-zA-Z0-9_]*`)

// ---- semble tokens.py: split_identifier ---------------------------------

// camelTokens replicates semble's _CAMEL_RE.findall (RE2 has no lookahead,
// so the acronym-boundary rule is hand-scanned):
//
//	HandlerStack    -> [Handler Stack]
//	getHTTPResponse -> [get HTTP Response]
//	XMLParser       -> [XML Parser]
func camelTokens(s string) []string {
	r := []rune(s)
	n := len(r)
	isU := func(x rune) bool { return x >= 'A' && x <= 'Z' }
	isL := func(x rune) bool { return x >= 'a' && x <= 'z' }
	isD := func(x rune) bool { return x >= '0' && x <= '9' }
	var out []string
	for i := 0; i < n; {
		switch {
		case isU(r[i]):
			j := i
			for j < n && isU(r[j]) {
				j++
			}
			switch {
			case j-i >= 2 && j < n && isL(r[j]):
				// acronym run before a Title word: last upper starts next word
				out = append(out, string(r[i:j-1]))
				i = j - 1
			case j < n && isL(r[j]):
				k := j
				for k < n && isL(r[k]) {
					k++
				}
				out = append(out, string(r[i:k])) // [A-Z]?[a-z]+
				i = k
			default:
				out = append(out, string(r[i:j])) // trailing acronym
				i = j
			}
		case isL(r[i]):
			k := i
			for k < n && isL(r[k]) {
				k++
			}
			out = append(out, string(r[i:k]))
			i = k
		case isD(r[i]):
			k := i
			for k < n && isD(r[k]) {
				k++
			}
			out = append(out, string(r[i:k]))
			i = k
		default:
			i++
		}
	}
	return out
}

// splitIdentifier is semble tokens.split_identifier: lowered original plus
// camelCase/snake_case sub-tokens (only if it actually splits in two).
func splitIdentifier(token string) []string {
	lower := strings.ToLower(token)
	var parts []string
	if strings.Contains(token, "_") {
		for p := range strings.SplitSeq(lower, "_") {
			if p != "" {
				parts = append(parts, p)
			}
		}
	} else {
		for _, m := range camelTokens(token) {
			parts = append(parts, strings.ToLower(m))
		}
	}
	if len(parts) >= 2 {
		return append([]string{lower}, parts...)
	}
	return []string{lower}
}

// ---- definition detection ----------------------------------------------

func quoteAlt(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = regexp.QuoteMeta(w)
	}
	return strings.Join(q, "|")
}

// The definition-detection patterns are compiled ONCE at package init
// (audit §6). The old code memoized a per-SYMBOL compiled regex in an
// unbounded, process-lifetime map keyed by raw query text — a few thousand
// distinct queries on a long-lived ken-mcp meant hundreds of MB of RE2
// programs no GOGC/GOMEMLIMIT tuning could reclaim, plus a two-regex
// compile of a ~600-char alternation on every new query's first hit.
//
// Instead: compile the keyword alternation once with a CAPTURE group for
// the (optionally namespace-qualified) defined NAME, scan the chunk once,
// and compare the captured name's last identifier component against the
// target symbol as a plain string.
//
// DELIBERATE behavior change from the pre-§6 per-symbol regex (audit R14 —
// NOT an equivalence): that pattern's terminator class `[<({:\[;]` included
// `:`, so `class A::B::C {` with symbol="B" matched (nsPrefix absorbed `A::`,
// `B` matched, the leading `:` of `::C` satisfied the terminator). The greedy
// capture here yields "A::B::C", whose last component is "C", so "B" no
// longer matches. This is the correct read — in `A::B::C`, B is a namespace,
// not the defined symbol — and TestChunkDefinedNameSets_LastComponent pins
// it. RE2 has no look-behind, so `(?:^|(?<=\s))` is `(?:^|\s)` under (?m).
// *regexp.Regexp is safe for concurrent use, so no lock is needed.
var (
	defGeneralPattern = regexp.MustCompile(definitionCaptureSrc(`(?m)`, quoteAlt(definitionKeywords)))
	defSQLPattern     = regexp.MustCompile(definitionCaptureSrc(`(?im)`, quoteAlt(sqlDefinitionKeywords)))
)

func definitionCaptureSrc(flags, altKeywords string) string {
	name := `((?:[A-Za-z_][A-Za-z0-9_]*(?:\.|::))*[A-Za-z_][A-Za-z0-9_]*)`
	return flags + `(?:^|\s)(?:` + altKeywords + `)\s+` + name + `(?:\s|[<({:\[;]|$)`
}

// lastIdentComponent returns the trailing identifier of a possibly
// namespace-qualified name: "Foo.Bar.baz" → "baz", "A::b" → "b", "x" → "x".
// The definition capture matches (id(.|::))*id, so the last component is the
// trailing run of identifier characters.
func lastIdentComponent(name string) string {
	for i := len(name) - 1; i >= 0; i-- {
		c := name[i]
		if !(c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return name[i+1:]
		}
	}
	return name
}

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

// stemMatches is semble boosting._stem_matches (name is already lowered).
func stemMatches(stem, name string) bool {
	stemNorm := strings.ReplaceAll(stem, "_", "")
	return stem == name || stemNorm == name ||
		strings.TrimRight(stem, "s") == name || strings.TrimRight(stemNorm, "s") == name
}

func fileStem(p string) string {
	b := path.Base(p)
	return strings.TrimSuffix(b, path.Ext(b))
}

// chunkDefinedNameSets scans content ONCE per pattern and returns the set of
// defined identifier last-components (audit R14): the general set exact, the
// SQL set lowercased for case-insensitive membership. definitionTier tests
// every candidate name against these O(1), instead of re-running both regex
// scans once per name (2×len(names) full scans on the hot O(N) boost paths).
func chunkDefinedNameSets(content string) (gen, sqlLower map[string]struct{}) {
	gen = map[string]struct{}{}
	sqlLower = map[string]struct{}{}
	for _, m := range defGeneralPattern.FindAllStringSubmatch(content, -1) {
		gen[lastIdentComponent(m[1])] = struct{}{}
	}
	for _, m := range defSQLPattern.FindAllStringSubmatch(content, -1) {
		sqlLower[strings.ToLower(lastIdentComponent(m[1]))] = struct{}{}
	}
	return gen, sqlLower
}

// definitionTier mirrors semble boosting._definition_tier.
func definitionTier(c chunk.Chunk, names []string, boostUnit float64) float64 {
	gen, sqlLower := chunkDefinedNameSets(c.Text)
	defines := false
	for _, n := range names {
		if _, ok := gen[n]; ok {
			defines = true
			break
		}
		if _, ok := sqlLower[strings.ToLower(n)]; ok {
			defines = true
			break
		}
	}
	if !defines {
		return 0
	}
	stem := strings.ToLower(fileStem(c.File))
	for _, n := range names {
		if stemMatches(stem, strings.ToLower(n)) {
			return boostUnit * 1.5
		}
	}
	return boostUnit
}

func extractSymbolName(query string) string {
	q := strings.TrimSpace(query)
	for _, sep := range []string{"::", `\`, "->", "."} {
		if i := strings.LastIndex(q, sep); i >= 0 {
			return q[i+len(sep):]
		}
	}
	return q
}

func maxScore(m map[int]float64) float64 {
	hi := 0.0
	first := true
	for _, v := range m {
		if first || v > hi {
			hi, first = v, false
		}
	}
	return hi
}

// sortedKeys returns map keys ascending — determinism where semble relies
// on Python dict insertion order.
func sortedKeys(m map[int]float64) []int {
	ks := make([]int, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Ints(ks)
	return ks
}

// boostMultiChunkFiles is semble boosting.boost_multi_chunk_files (in
// place): promote each file's best chunk by maxScore*0.2 weighted by the
// file's aggregate candidate score over the largest file aggregate.
func boostMultiChunkFiles(scores map[int]float64, chunks []chunk.Chunk) {
	if len(scores) == 0 {
		return
	}
	ms := maxScore(scores)
	if ms == 0 {
		return
	}
	fileSum := map[string]float64{}
	best := map[string]int{}
	for _, idx := range sortedKeys(scores) {
		fp := chunks[idx].File
		fileSum[fp] += scores[idx]
		if b, ok := best[fp]; !ok || scores[idx] > scores[b] {
			best[fp] = idx
		}
	}
	maxFileSum := 0.0
	for _, v := range fileSum {
		if v > maxFileSum {
			maxFileSum = v
		}
	}
	boostUnit := ms * fileCoherenceBoostFrac
	files := make([]string, 0, len(best))
	for fp := range best {
		files = append(files, fp)
	}
	sort.Strings(files)
	for _, fp := range files {
		scores[best[fp]] += boostUnit * fileSum[fp] / maxFileSum
	}
}

// applyQueryBoostInPlace applies query-specific boosts in-place to scores.
func applyQueryBoostInPlace(scores map[int]float64, query string, chunks []chunk.Chunk, predicted []string) map[int]float64 {
	if len(scores) == 0 {
		return scores
	}
	applyQueryBoostWithMax(scores, maxScore(scores), query, chunks, predicted, nil)
	return scores
}

// applyQueryBoostWithMax is applyQueryBoostInPlace with the boost scale ms
// supplied by the caller and the non-candidate scans limited to scan (nil
// scans every chunk, which is applyQueryBoostInPlace). SearchFilesMode passes
// the whole candidate set's max with scores and scan restricted to the
// requested files: every boost is per chunk given ms, so each restricted
// chunk gets exactly the boost the whole ranking gives it.
func applyQueryBoostWithMax(scores map[int]float64, ms float64, query string, chunks []chunk.Chunk, predicted []string, scan []int) {
	if isSymbolQuery(query) {
		boostSymbolDefinitions(scores, query, ms, chunks, scan)
	} else {
		boostStemMatches(scores, query, ms, chunks)
		boostEmbeddedSymbols(scores, query, ms, chunks, predicted, scan)
	}
}

// scanLen and scanAt walk scan, or every chunk index when scan is nil.
func scanLen(scan []int, chunks []chunk.Chunk) int {
	if scan == nil {
		return len(chunks)
	}
	return len(scan)
}

func scanAt(scan []int, i int) int {
	if scan == nil {
		return i
	}
	return scan[i]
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

func boostSymbolDefinitions(boosted map[int]float64, query string, ms float64, chunks []chunk.Chunk, scan []int) {
	sym := extractSymbolName(query)
	names := []string{sym}
	if q := strings.TrimSpace(query); sym != q {
		names = append(names, q)
	}
	boostUnit := ms * definitionBoostMultiplier
	for _, idx := range sortedKeys(boosted) {
		if t := definitionTier(chunks[idx], names, boostUnit); t != 0 {
			boosted[idx] += t
		}
	}
	symLower := strings.ToLower(sym)
	scanNonCandidates(boosted, names, boostUnit, chunks, scan, func(stem string) bool {
		return stemMatches(stem, symLower)
	})
}

func boostEmbeddedSymbols(boosted map[int]float64, query string, ms float64, chunks []chunk.Chunk, predicted []string, scan []int) {
	names := dedupe(embeddedSymbolRE.FindAllString(query, -1))
	// Stage-7a transform #2: appended predicted identifiers ride the
	// same embedded-symbol scale. dedupe again so a name that's both
	// in the query and in the prediction list doesn't double-boost.
	if len(predicted) > 0 {
		names = dedupe(append(names, predicted...))
	}
	if len(names) == 0 {
		return
	}
	boostUnit := ms * definitionBoostMultiplier * embeddedSymbolBoostScale
	for _, idx := range sortedKeys(boosted) {
		if t := definitionTier(chunks[idx], names, boostUnit); t != 0 {
			boosted[idx] += t
		}
	}
	symbolsLower := make([]string, len(names))
	for i, n := range names {
		symbolsLower[i] = strings.ToLower(n)
	}

	var lastFile string
	var lastOK bool
	fileOK := make(map[string]bool, 64)

	for i := range scanLen(scan, chunks) {
		idx := scanAt(scan, i)
		if _, in := boosted[idx]; in {
			continue
		}
		fp := chunks[idx].File
		var ok bool
		if fp == lastFile {
			ok = lastOK
		} else if cachedOK, seen := fileOK[fp]; seen {
			ok = cachedOK
			lastFile = fp
			lastOK = ok
		} else {
			stem := strings.ToLower(fileStem(fp))
			stemNorm := strings.ReplaceAll(stem, "_", "")
			for _, s := range symbolsLower {
				if stem == s || stemNorm == s ||
					(len(stem) >= embeddedStemMinLen && strings.HasPrefix(s, stem)) ||
					(len(stemNorm) >= embeddedStemMinLen && strings.HasPrefix(s, stemNorm)) {
					ok = true
					break
				}
			}
			fileOK[fp] = ok
			lastFile = fp
			lastOK = ok
		}
		if !ok {
			continue
		}
		if t := definitionTier(chunks[idx], names, boostUnit); t != 0 {
			boosted[idx] = t
		}
	}
}

// scanNonCandidates is semble boosting._scan_non_candidates: SET (not +=)
// the tier on non-candidate chunks whose stem passes stemOK and which
// define one of names. scan limits the walk (nil = every chunk).
func scanNonCandidates(boosted map[int]float64, names []string, boostUnit float64,
	chunks []chunk.Chunk, scan []int, stemOK func(string) bool) {
	var lastFile string
	var lastOK bool
	fileOK := make(map[string]bool, 64)

	for i := range scanLen(scan, chunks) {
		idx := scanAt(scan, i)
		if _, in := boosted[idx]; in {
			continue
		}
		fp := chunks[idx].File
		var ok bool
		if fp == lastFile {
			ok = lastOK
		} else if cachedOK, seen := fileOK[fp]; seen {
			ok = cachedOK
			lastFile = fp
			lastOK = ok
		} else {
			ok = stemOK(strings.ToLower(fileStem(fp)))
			fileOK[fp] = ok
			lastFile = fp
			lastOK = ok
		}
		if !ok {
			continue
		}
		if t := definitionTier(chunks[idx], names, boostUnit); t != 0 {
			boosted[idx] = t
		}
	}
}

func boostStemMatches(boosted map[int]float64, query string, ms float64, chunks []chunk.Chunk) {
	kw := map[string]struct{}{}
	for _, w := range stemWordRE.FindAllString(query, -1) {
		lw := strings.ToLower(w)
		if len(w) > 2 {
			if _, stop := stopwords[lw]; !stop {
				kw[lw] = struct{}{}
			}
		}
	}
	if len(kw) == 0 {
		return
	}
	boost := ms * stemBoostMultiplier
	pathCache := map[string][]string{}
	for _, idx := range sortedKeys(boosted) {
		fp := chunks[idx].File
		parts, ok := pathCache[fp]
		if !ok {
			set := map[string]struct{}{}
			for _, p := range splitIdentifier(fileStem(fp)) {
				set[p] = struct{}{}
			}
			if pn := path.Base(path.Dir(fp)); pn != "" && pn != "." && pn != "/" && pn != ".." {
				for _, p := range splitIdentifier(pn) {
					set[p] = struct{}{}
				}
			}
			for p := range set {
				parts = append(parts, p)
			}
			sort.Strings(parts)
			pathCache[fp] = parts
		}
		n := countKeywordMatches(kw, parts)
		if n > 0 {
			ratio := float64(n) / float64(len(kw))
			if ratio >= 0.10 {
				boosted[idx] += boost * ratio
			}
		}
	}
}

// countKeywordMatches is semble boosting._count_keyword_matches.
func countKeywordMatches(keywords map[string]struct{}, parts []string) int {
	partSet := map[string]struct{}{}
	for _, p := range parts {
		partSet[p] = struct{}{}
	}
	exact := 0
	var rest []string
	for k := range keywords {
		if _, ok := partSet[k]; ok {
			exact++
		} else {
			rest = append(rest, k)
		}
	}
	if exact == len(keywords) {
		return exact
	}
	sort.Strings(rest)
	n := exact
	for _, kwd := range rest {
		for _, part := range parts {
			shorter, longer := kwd, part
			if len(part) < len(kwd) {
				shorter, longer = part, kwd
			}
			if len(shorter) >= 3 && strings.HasPrefix(longer, shorter) {
				n++
				break
			}
		}
	}
	return n
}

func dedupe(ss []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, s := range ss {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
