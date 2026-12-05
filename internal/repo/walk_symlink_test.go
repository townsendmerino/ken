package repo

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMatcher_SymlinkNotIndexed pins M6: the watch-path Matcher must reject
// symlinks the same way the batch WalkFS does, so a symlink added during an
// active watch (e.g. a branch checkout adding `link.go -> ../../etc/passwd`)
// can't get an out-of-root file's contents indexed.
func TestMatcher_SymlinkNotIndexed(t *testing.T) {
	tmp := t.TempDir()
	write(t, tmp, "main.go", []byte("package main\n"))

	// A target OUTSIDE the indexed root, reached via a symlink inside it.
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outside, []byte("out-of-root secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(tmp, "link.go")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unsupported on this platform: %v", err)
	}

	m := NewMatcher(Options{Root: tmp})
	if m.ShouldIndex("link.go") {
		t.Error("ShouldIndex(link.go) = true, want false (symlink to an out-of-root file must not be indexed)")
	}
	if !m.ShouldIndex("main.go") {
		t.Error("ShouldIndex(main.go) = false, want true (regular file)")
	}
}

// A regular file reached through a symlinked DIRECTORY is rejected too:
// Lstat checks only the last component and the OS follows a link above it,
// so "ext/secret.go" with ext -> a directory outside the root would read the
// target. WalkFS never descends such a directory; the Matcher (Refresh, the
// watcher, the flush's re-admission) must agree.
func TestMatcher_SymlinkedAncestorNotIndexed(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	write(t, outside, "secret.go", []byte("package s\n"))
	write(t, outside, "deep/inner.go", []byte("package d\n"))
	write(t, root, "real/ok.go", []byte("package r\n"))
	if err := os.Symlink(outside, filepath.Join(root, "ext")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "alias")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	m := NewMatcher(Options{Root: root})
	for _, rel := range []string{"ext/secret.go", "ext/deep/inner.go", "alias/ok.go"} {
		if m.ShouldIndex(rel) {
			t.Errorf("ShouldIndex(%q) = true through a symlinked directory", rel)
		}
	}
	if !m.ShouldIndex("real/ok.go") {
		t.Error("ShouldIndex(real/ok.go) = false, want true")
	}
	files, err := WalkFS(os.DirFS(root), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if m.ShouldIndex(f) != true {
			t.Errorf("WalkFS indexes %s but the Matcher rejects it", f)
		}
	}
}
