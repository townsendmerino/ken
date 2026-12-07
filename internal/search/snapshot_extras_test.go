package search

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/townsendmerino/aikit/v2/chunk"
	"github.com/townsendmerino/ken/internal/repo"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

var dbExtra = []chunk.Chunk{{File: "db://pg@h/public/t", Text: "CREATE TABLE zzqq (id int)", StartLine: 1, EndLine: 1}}

func countDB(rs []Result) int {
	n := 0
	for _, r := range rs {
		if strings.HasPrefix(r.Chunk.File, "db://") {
			n++
		}
	}
	return n
}

// A snapshot persists the file corpus only. Extras (the DB tier-2 chunks) are
// re-injected by their source on every boot; persisted, they were seeded into
// the next boot's FILE corpus and served twice, and no file event ever
// tombstoned them.
func TestSnapshot_ExtrasNotPersisted(t *testing.T) {
	for _, mode := range []Mode{ModeBM25, ModeHybrid} {
		t.Run(ModeNames()[mode], func(t *testing.T) {
			modelDir := ""
			if mode != ModeBM25 {
				modelDir = modelDirOrSkip(t)
			}
			root := t.TempDir()
			writeFiles(t, root, map[string]string{"a.go": "package a\n\nfunc A() {}\n", "b.go": "package a\n\nfunc B() {}\n"})
			wi, err := NewWatchedIndexWithOptions(root, mode, "regex", modelDir, false, FSOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = wi.Close() }()
			wi.SetExtraChunks(dbExtra)
			if err := WriteSnapshot(root, wi, "key"); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(SnapshotBinPath(root))
			if err != nil {
				t.Fatal(err)
			}
			// Read the raw corpus (no load-time filtering) to see what was written.
			chunks, vecs, _, _, err := deserializeCorpus(data, LoadOptions{ExpectedMode: ModeNames()[mode], ExpectedChunker: "regex", Model: wi.EmbedModel()})
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range chunks {
				if strings.HasPrefix(c.File, "db://") {
					t.Fatalf("snapshot holds extra chunk %s", c.File)
				}
			}
			if mode != ModeBM25 {
				// Rows are the file chunks' own: each equals the published index's
				// row for the same chunk.
				if len(vecs) != len(chunks) {
					t.Fatalf("%d vecs for %d chunks", len(vecs), len(chunks))
				}
				pub := wi.Load()
				for i, c := range chunks {
					want := pub.Vecs()[i]
					if pub.Chunks()[i].File != c.File || len(want) != len(vecs[i]) || want[0] != vecs[i][0] {
						t.Fatalf("row %d (%s) differs from the published index's", i, c.File)
					}
				}
			}

			// Next boot: seed from the snapshot, then the source injects the
			// extras again — one copy is served.
			lc, lv, err := LoadSerializedCorpus(data, LoadOptions{ExpectedMode: ModeNames()[mode], ExpectedChunker: "regex", Model: wi.EmbedModel()})
			if err != nil {
				t.Fatal(err)
			}
			wi2, err := NewWatchedIndexFromSnapshot(root, mode, "regex", modelDir, wi.EmbedModel(), lc, lv, false, FSOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = wi2.Close() }()
			wi2.SetExtraChunks(dbExtra)
			if n := countDB(wi2.Search("zzqq", 10)); n != 1 {
				t.Fatalf("after a snapshot round trip the DB chunk is served %d times, want 1", n)
			}
		})
	}
}

// A snapshot written before extras were left out holds DB chunks in its file
// corpus; loading it drops them (with their rows) so they are neither served
// twice nor kept after the table is gone.
func TestSnapshot_LoadDropsPersistedDBChunks(t *testing.T) {
	chunks := []chunk.Chunk{
		{File: "a.go", Text: "package a", StartLine: 1, EndLine: 1},
		dbExtra[0],
		{File: "b.go", Text: "package b", StartLine: 1, EndLine: 1},
	}
	// The public load path, over a written snapshot.
	data, err := serializeIndex(chunks, nil, ModeBM25, "regex")
	if err != nil {
		t.Fatal(err)
	}
	gotC, _, err := LoadSerializedCorpus(data, LoadOptions{ExpectedMode: "bm25"})
	if err != nil {
		t.Fatal(err)
	}
	if len(gotC) != 2 || gotC[0].File != "a.go" || gotC[1].File != "b.go" {
		t.Fatalf("chunks after load = %v, want a.go, b.go", gotC)
	}
	// The vectors stay parallel to the chunks kept.
	vecs := [][]float32{{1, 0}, {0, 1}, {0.5, 0.5}}
	keptC, keptV := dropDBChunks(chunks, vecs)
	if len(keptC) != 2 || len(keptV) != 2 || keptV[0][0] != 1 || keptV[1][0] != 0.5 {
		t.Fatalf("dropDBChunks = %v / %v, want the file chunks with their own rows", keptC, keptV)
	}
}

// File stamps taken before the build read the files (what engine.Open does
// on a cold build) record an edit made after that read as drift, so the next
// load re-reads the file instead of serving the indexed content as current.
func TestSnapshot_StampedBeforeReadShowsLaterEditAsDrift(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	stamps, err := CurrentManifest(root, "key", repo.Options{})
	if err != nil {
		t.Fatal(err)
	}
	wi, err := NewWatchedIndexWithOptions(root, ModeBM25, "regex", "", false, FSOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = wi.Close() }()
	// The edit lands after the build read a.go, before the snapshot is written.
	writeFiles(t, root, map[string]string{"a.go": "package a\n\nfunc A() {}\n\nfunc Zzqq() {}\n"})
	if err := WriteSnapshotStamped(root, wi, stamps); err != nil {
		t.Fatal(err)
	}
	mdata, err := os.ReadFile(SnapshotManifestPath(root))
	if err != nil {
		t.Fatal(err)
	}
	stored, err := DecodeManifest(mdata)
	if err != nil {
		t.Fatal(err)
	}
	cur, err := CurrentManifest(root, "key", repo.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if changed, _ := stored.Diff(cur); len(changed) != 1 || changed[0] != "a.go" {
		t.Fatalf("drift on next load = %v, want [a.go]: the indexed content is stale", changed)
	}
}
