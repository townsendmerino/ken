package repo

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel string, data []byte) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWalk_GitignoreBinarySizeAndGitDir(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".gitignore", []byte("*.log\n!keep.log\nbuild/\nnode_modules/\n"))
	write(t, root, "a.go", []byte("package main\n"))
	write(t, root, "sub/b.py", []byte("print('hi')\n"))
	write(t, root, "ignored.log", []byte("noise\n"))
	write(t, root, "keep.log", []byte("kept by negation\n"))
	write(t, root, "build/out.txt", []byte("artifact\n"))
	write(t, root, "node_modules/dep/x.js", []byte("module\n"))
	write(t, root, ".git/config", []byte("[core]\n"))
	write(t, root, "bin.dat", []byte{'a', 0x00, 'b'})           // NUL ⇒ binary
	write(t, root, "big.txt", []byte(strings.Repeat("x", 200))) // over the cap

	got, err := Walk(Options{Root: root, MaxFileBytes: 64})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	sort.Strings(got)
	want := []string{".gitignore", "a.go", "keep.log", "sub/b.py"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Walk = %v, want %v", got, want)
	}
}

func TestWalk_NestedGitEntryPruned(t *testing.T) {
	root := t.TempDir()
	write(t, root, "main.go", []byte("package main\n"))
	write(t, root, ".git/HEAD", []byte("ref: refs/heads/main\n"))
	write(t, root, "sub/keep.go", []byte("package sub\n"))
	write(t, root, "nested-clone/.git/HEAD", []byte("ref: refs/heads/main\n"))
	write(t, root, "nested-clone/dup.go", []byte("package main\n"))
	write(t, root, "worktree/.git", []byte("gitdir: ../.git/worktrees/worktree\n"))
	write(t, root, "worktree/dup.go", []byte("package main\n"))
	write(t, root, "a/b/keep.go", []byte("package b\n"))
	write(t, root, "a/b/wt/.git", []byte("gitdir: ../../../../.git/worktrees/wt\n"))
	write(t, root, "a/b/wt/dup.go", []byte("package main\n"))
	write(t, root, "a/b/clone/.git/HEAD", []byte("ref: refs/heads/main\n"))
	write(t, root, "a/b/clone/.gitignore", []byte("*.go\n"))
	write(t, root, "a/b/clone/dup.go", []byte("package main\n"))

	got, err := Walk(Options{Root: root})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	sort.Strings(got)
	want := []string{"a/b/keep.go", "main.go", "sub/keep.go"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Walk = %v, want %v (nested .git dir/file subtrees pruned)", got, want)
	}

	m := NewMatcher(Options{Root: root})
	if !m.ShouldDescend("sub") || !m.ShouldIndex("sub/keep.go") {
		t.Errorf("Matcher should include ordinary subdirectory files")
	}
	if !m.ShouldDescend("a") || !m.ShouldDescend("a/b") || !m.ShouldIndex("a/b/keep.go") {
		t.Errorf("Matcher should include ordinary deep subdirectories")
	}
	if m.ShouldDescend("nested-clone") || m.ShouldDescend("worktree") ||
		m.ShouldDescend("a/b/wt") || m.ShouldDescend("a/b/clone") {
		t.Errorf("Matcher should not descend into nested git dirs/worktrees")
	}
	if m.ShouldIndex("nested-clone/dup.go") || m.ShouldIndex("worktree/dup.go") ||
		m.ShouldIndex("a/b/wt/dup.go") || m.ShouldIndex("a/b/clone/dup.go") {
		t.Errorf("Matcher should not index files under nested git dirs/worktrees")
	}
}

func TestWalk_PlainFolderIndexesNestedRepos(t *testing.T) {
	root := t.TempDir()
	write(t, root, "svc-a/.git/HEAD", []byte("ref: refs/heads/main\n"))
	write(t, root, "svc-a/z.go", []byte("package a\n"))
	write(t, root, "svc-b/.git/HEAD", []byte("ref: refs/heads/main\n"))
	write(t, root, "svc-b/z.go", []byte("package b\n"))

	got, err := Walk(Options{Root: root})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	sort.Strings(got)
	want := []string{"svc-a/z.go", "svc-b/z.go"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Walk = %v, want %v (plain multi-repo folder indexes each repo)", got, want)
	}

	m := NewMatcher(Options{Root: root})
	for _, rel := range []string{"svc-a", "svc-b"} {
		if !m.ShouldDescend(rel) {
			t.Errorf("Matcher should descend into nested repo %s in a plain folder", rel)
		}
	}
	for _, rel := range []string{"svc-a/z.go", "svc-b/z.go"} {
		if !m.ShouldIndex(rel) {
			t.Errorf("Matcher should index %s in a plain folder", rel)
		}
	}
}

func TestWalk_RootGitFileStillIndexesRoot(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".git", []byte("gitdir: ../.git/worktrees/root\n"))
	write(t, root, "main.go", []byte("package main\n"))
	write(t, root, "nested/.git", []byte("gitdir: ../.git/worktrees/nested\n"))
	write(t, root, "nested/dup.go", []byte("package main\n"))

	got, err := Walk(Options{Root: root})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	foundMain := false
	for _, p := range got {
		if p == "main.go" {
			foundMain = true
		}
		if p == "nested/dup.go" {
			t.Errorf("Walk indexed file under nested worktree: %v", got)
		}
	}
	if !foundMain {
		t.Errorf("Walk = %v, want root main.go indexed when root has .git file", got)
	}

	m := NewMatcher(Options{Root: root})
	if !m.ShouldIndex("main.go") {
		t.Errorf("Matcher should index root file when root has .git file")
	}
	if m.ShouldDescend("nested") || m.ShouldIndex("nested/dup.go") {
		t.Errorf("Matcher should prune nested worktree below a root .git file")
	}
}

func TestWalk_NoGitignore(t *testing.T) {
	root := t.TempDir()
	write(t, root, "main.go", []byte("package main\n"))
	write(t, root, ".git/HEAD", []byte("ref: refs/heads/main\n"))

	got, err := Walk(Options{Root: root})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"main.go"}) {
		t.Errorf("Walk = %v, want [main.go] (.git always pruned)", got)
	}
}
