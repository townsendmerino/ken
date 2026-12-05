package search

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// scopeBoostCorpus has a file outside the beta/ scope whose stem matches a
// symbol defined in it (alpha/parser.go defines Parser), the shape the
// definition boosts inject from beyond the candidate set.
func scopeBoostCorpus(t *testing.T) string {
	t.Helper()
	root := scopeCorpus(t)
	for rel, body := range map[string]string{
		"alpha/parser.go": "package alpha\n\n// Parser parses.\nfunc Parser() int { return 1 }\n",
		"beta/use.go":     "package beta\n\nfunc UseIt() int { return Parser() + 1 }\n",
		"beta/other.go":   "package beta\n\nfunc Other() string { return \"unrelated\" }\n",
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// scopeBoostQueries include a symbol query and an NL query with an embedded
// camelCase name: both reach the boosts that scan non-candidate chunks.
var scopeBoostQueries = []string{"Parser", "where is Parser called", "parseConfig handler", "score", "cache buffer stream"}

// A scoped hybrid search returns in-scope chunks only: the definition and
// embedded-symbol boosts scan the scope, not the whole corpus.
func TestScope_HybridBoostsStayInScope(t *testing.T) {
	model := modelDirOrSkip(t)
	ix, err := FromPath(scopeBoostCorpus(t), ModeHybrid, "regex", model)
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range append(scopeCases(), scopeCase{"beta-only", func(f string) bool { return strings.HasPrefix(f, "beta/") }}) {
		allow, _, inScope := ix.ScopeOfFiles(sc.keep)
		for _, q := range scopeBoostQueries {
			for _, k := range []int{1, 10, 1000} {
				got, _ := ix.SearchModeAblatedScoped(q, k, ModeHybrid, AdaptiveAlphas, RankAblation{}, allow)
				for _, r := range got {
					if !sc.keep(r.Chunk.File) {
						t.Fatalf("scope=%s q=%q k=%d: out-of-scope result %s", sc.name, q, k, r.Chunk.File)
					}
				}
				if want := min(k, inScope); len(got) != want {
					t.Fatalf("scope=%s q=%q k=%d: %d results, want %d", sc.name, q, k, len(got), want)
				}
			}
		}
	}
}

// unscopedHybridDigest is the digest of every unscoped hybrid result (file,
// lines, exact score bits) for scopeBoostCorpus and scopeBoostQueries, taken
// on the code before scoped boosts were confined to the scope. Unscoped
// search must not move: if this changes, the ranking changed.
const unscopedHybridDigest = "3e788423628cf9d936b87b328732885aa9ed5b3420010ca5ad06c31bda51d1fc"

func TestScope_UnscopedHybridUnchanged(t *testing.T) {
	model := modelDirOrSkip(t)
	ix, err := FromPath(scopeBoostCorpus(t), ModeHybrid, "regex", model)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	for _, q := range scopeBoostQueries {
		for _, k := range []int{1, 10, 50} {
			got, _ := ix.SearchModeAblatedScoped(q, k, ModeHybrid, AdaptiveAlphas, RankAblation{}, nil)
			for _, r := range got {
				fmt.Fprintf(h, "%s|%d|%d|%x\n", r.Chunk.File, r.Chunk.StartLine, r.Chunk.EndLine, r.Score)
			}
			fmt.Fprintf(h, "--\n")
		}
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != unscopedHybridDigest {
		t.Fatalf("unscoped hybrid results changed: digest %s, want %s", got, unscopedHybridDigest)
	}
}
