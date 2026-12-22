package repo

import (
	"reflect"
	"sort"
	"testing"
	"testing/fstest"
)

// TestWalkFS_MapFS exercises WalkFS directly against an in-memory
// fstest.MapFS — no real filesystem involved. Mirrors the coverage in
// TestWalk_GitignoreBinarySizeAndGitDir: gitignore (anchored + dir-only
// + negation), .git/ prune, binary (NUL-byte) skip, and the size cap.
func TestWalkFS_MapFS(t *testing.T) {
	fsys := fstest.MapFS{
		".gitignore":            {Data: []byte("*.log\n!keep.log\nbuild/\nnode_modules/\n")},
		"a.go":                  {Data: []byte("package main\n")},
		"sub/b.py":              {Data: []byte("print('hi')\n")},
		"ignored.log":           {Data: []byte("noise\n")},
		"keep.log":              {Data: []byte("kept by negation\n")},
		"build/out.txt":         {Data: []byte("artifact\n")},
		"node_modules/dep/x.js": {Data: []byte("module\n")},
		".git/config":           {Data: []byte("[core]\n")},
		"bin.dat":               {Data: []byte{'a', 0x00, 'b'}}, // NUL ⇒ binary
		"big.txt":               {Data: make([]byte, 200)},      // over the cap
	}

	got, err := WalkFS(fsys, Options{MaxFileBytes: 64})
	if err != nil {
		t.Fatalf("WalkFS: %v", err)
	}
	sort.Strings(got)
	want := []string{".gitignore", "a.go", "keep.log", "sub/b.py"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WalkFS = %v, want %v", got, want)
	}
}

func TestWalkFS_NestedGitEntryPruned(t *testing.T) {
	fsys := fstest.MapFS{
		"main.go":                {Data: []byte("package main\n")},
		".git/config":            {Data: []byte("[core]\n")},
		"sub/keep.go":            {Data: []byte("package sub\n")},
		"nested-clone/.git/HEAD": {Data: []byte("ref: refs/heads/main\n")},
		"nested-clone/dup.go":    {Data: []byte("package main\n")},
		"worktree/.git":          {Data: []byte("gitdir: ../.git/worktrees/worktree\n")},
		"worktree/dup.go":        {Data: []byte("package main\n")},
	}

	got, err := WalkFS(fsys, Options{})
	if err != nil {
		t.Fatalf("WalkFS: %v", err)
	}
	sort.Strings(got)
	want := []string{"main.go", "sub/keep.go"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WalkFS = %v, want %v (nested .git dir/file subtrees pruned)", got, want)
	}
}

func TestWalkFS_NestedGitIgnoreScopesPruned(t *testing.T) {
	fsys := fstest.MapFS{
		".git/config":          {Data: []byte("[core]\n")},
		"main.go":              {Data: []byte("package main\n")},
		"a/b/keep.go":          {Data: []byte("package b\n")},
		"a/b/clone/.git/HEAD":  {Data: []byte("ref: refs/heads/main\n")},
		"a/b/clone/.gitignore": {Data: []byte("*.go\n")},
		"a/b/clone/dup.go":     {Data: []byte("package main\n")},
		"a/b/wt/.git":          {Data: []byte("gitdir: ../../../.git/worktrees/wt\n")},
		"a/b/wt/dup.go":        {Data: []byte("package main\n")},
	}

	scopes := collectGitignores(fsys)
	for _, scope := range scopes {
		if scope.dir != "" {
			t.Errorf("collectGitignores collected scope from nested repo: %q", scope.dir)
		}
	}

	got, err := WalkFS(fsys, Options{})
	if err != nil {
		t.Fatalf("WalkFS: %v", err)
	}
	sort.Strings(got)
	want := []string{"a/b/keep.go", "main.go"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WalkFS = %v, want %v (deep nested git dir/file subtrees pruned)", got, want)
	}
}

func TestWalkFS_PlainFolderIndexesNestedRepos(t *testing.T) {
	fsys := fstest.MapFS{
		"svc-a/.git/HEAD": {Data: []byte("ref: refs/heads/main\n")},
		"svc-a/z.go":      {Data: []byte("package a\n")},
		"svc-b/.git/HEAD": {Data: []byte("ref: refs/heads/main\n")},
		"svc-b/z.go":      {Data: []byte("package b\n")},
	}

	got, err := WalkFS(fsys, Options{})
	if err != nil {
		t.Fatalf("WalkFS: %v", err)
	}
	sort.Strings(got)
	want := []string{"svc-a/z.go", "svc-b/z.go"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WalkFS = %v, want %v (plain multi-repo MapFS indexes each repo)", got, want)
	}
}

// TestWalkFS_NoGitignore confirms the .git/ prune still fires without
// a root .gitignore (mirrors TestWalk_NoGitignore).
func TestWalkFS_NoGitignore(t *testing.T) {
	fsys := fstest.MapFS{
		"main.go":   {Data: []byte("package main\n")},
		".git/HEAD": {Data: []byte("ref: refs/heads/main\n")},
	}

	got, err := WalkFS(fsys, Options{})
	if err != nil {
		t.Fatalf("WalkFS: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"main.go"}) {
		t.Errorf("WalkFS = %v, want [main.go] (.git always pruned)", got)
	}
}
