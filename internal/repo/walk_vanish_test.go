package repo

import (
	"errors"
	"io/fs"
	"slices"
	"testing"
	"testing/fstest"
)

// vanishFS makes one file's Info fail with ErrNotExist, as when a file is
// deleted between the directory read and the stat (an editor's swap file).
type vanishFS struct {
	fstest.MapFS
	gone string
}

type vanishEntry struct {
	fs.DirEntry
}

func (vanishEntry) Info() (fs.FileInfo, error) { return nil, fs.ErrNotExist }

func (v vanishFS) ReadDir(name string) ([]fs.DirEntry, error) {
	ents, err := v.MapFS.ReadDir(name)
	if err != nil {
		return nil, err
	}
	for i, e := range ents {
		p := e.Name()
		if name != "." {
			p = name + "/" + p
		}
		if p == v.gone {
			ents[i] = vanishEntry{e}
		}
	}
	return ents, nil
}

func TestWalkFS_FileVanishedMidWalkIsSkipped(t *testing.T) {
	fsys := vanishFS{
		MapFS: fstest.MapFS{
			"a.go":      {Data: []byte("package a\n")},
			".a.go.swp": {Data: []byte("swap\n")},
		},
		gone: ".a.go.swp",
	}
	files, err := WalkFS(fsys, Options{})
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("WalkFS failed the whole walk over one vanished file: %v", err)
		}
		t.Fatal(err)
	}
	if !slices.Equal(files, []string{"a.go"}) {
		t.Fatalf("WalkFS = %v, want [a.go]", files)
	}
}
