package gotypes

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/townsendmerino/ken/internal/testenv"
)

var linuxOnly = Config{Configs: []BuildConfig{
	{Name: "linux", Env: map[string]string{"GOWORK": "off", "GOFLAGS": "-mod=mod", "GOOS": "linux", "GOARCH": "amd64", "CGO_ENABLED": "0", "GOPROXY": "off"}},
}}

// The errors there before an edit are placed on the lines they are on before the edit, also when the edit moves
// lines in that file.
func TestCheckEdit_existingErrorsAreOnTheirLinesBeforeTheEdit(t *testing.T) {
	needGo(t)
	root := writeTree(t, ed)
	r := &Runner{Repo: root, Config: edConfigs, SkipVet: true}
	res, err := r.CheckEdit(context.Background(), []FileEdit{{File: "c/c.go", OldString: "package c\n", NewString: "// " + strings.Repeat("x", 60) + "\npackage c\n"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("errors: %+v", res.Errors)
	}
	// "var Broken int = ..." is line 3 before the edit (and line 4 after it)
	if len(res.Existing) != 1 || res.Existing[0].File != "c/c.go" || res.Existing[0].Line != 3 {
		t.Errorf("Existing = %+v, want the error on c/c.go:3 (before the edit)", res.Existing)
	}
}

// Moving a file reports none of the go vet problems it already had.
func TestCheckEdit_aMoveKeepsTheVetProblemsAFileHad(t *testing.T) {
	needGo(t)
	root := writeTree(t, map[string]string{
		"go.mod":  "module example.com/mv\n\ngo 1.21\n",
		"a/a.go":  "package a\n\nimport \"fmt\"\n\nfunc F() { fmt.Printf(\"%d\\n\", \"s\") }\n",
		"a/b2.go": "package a\n\nfunc G() {}\n",
	})
	r := &Runner{Repo: root, Config: linuxOnly}
	res, err := r.CheckEdit(context.Background(), []FileEdit{{File: "a/a.go", MoveTo: "a/b.go"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("errors: %+v", res.Errors)
	}
	if !res.Vetted {
		t.Fatalf("not vetted: %+v", res)
	}
	if len(res.Vet) != 0 || !res.Clean {
		t.Errorf("a pure move reports vet problems as new: %+v (clean %v)", res.Vet, res.Clean)
	}
}

// A rename in files with no final newline gives a patch git applies: the name on the last line, within the context of
// the end, and far from it. A rename keeps each file's final newline as it is, so the two sides of a patch agree on it.
func TestRenamePlan_aFileWithNoFinalNewline(t *testing.T) {
	needGo(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	files := map[string]string{
		"go.mod": "module example.com/nl\n\ngo 1.21\n",
		"a/a.go": "package a\n\nfunc Hello() int { return 1 }",                                             // last line
		"b/b.go": "package b\n\nimport \"example.com/nl/a\"\n\nvar X = a.Hello()\n\nvar Y = 2",             // two lines before the end
		"c/c.go": "package c\n\nimport \"example.com/nl/a\"\n\nvar Z = a.Hello()\n\n\n\n\n\n\n\nvar W = 3", // far from the end
	}
	root := writeTree(t, files)
	r := &Runner{Repo: root, Config: linuxOnly}
	plan, err := r.RenamePlan(context.Background(), "Hello", "Hi")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Patch == "" || !plan.Verified {
		t.Fatalf("verified %v, conflicts %v", plan.Verified, plan.Conflicts)
	}
	if err := os.WriteFile(filepath.Join(root, "p.diff"), []byte(plan.Patch), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"apply", "--check", "p.diff"}, {"apply", "p.diff"}} {
		cmd := testenv.Command(t, "git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s\npatch:\n%s", strings.Join(args, " "), err, out, plan.Patch)
		}
	}
	for _, f := range []string{"a/a.go", "b/b.go", "c/c.go"} {
		if b, _ := os.ReadFile(filepath.Join(root, f)); string(b) != strings.ReplaceAll(files[f], "Hello", "Hi") {
			t.Errorf("%s after git apply = %q", f, b)
		}
	}
	if strings.Count(plan.Patch, "\\ No newline at end of file") != 3 {
		t.Errorf("want the marker after both sides of a/a.go's last line and after b/b.go's last context line, and none in c/c.go's hunk:\n%s", plan.Patch)
	}
}

// A repository reached through a symlink is searched.
func TestFindDecls_aSymlinkedRoot(t *testing.T) {
	real := writeTree(t, map[string]string{"go.mod": "module example.com/s\n\ngo 1.21\n", "a.go": "package s\n\nfunc Foo() {}\n"})
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	ds, err := FindDecls(link, "Foo")
	if err != nil || len(ds) != 1 {
		t.Errorf("FindDecls through a symlinked root = %+v, %v; want one declaration", ds, err)
	}
}

// A directory that cannot be read does not stop the search.
func TestFindDecls_skipsAnUnreadableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	root := writeTree(t, map[string]string{"go.mod": "module example.com/u\n\ngo 1.21\n", "a.go": "package u\n\nfunc Foo() {}\n"})
	locked := filepath.Join(root, "pgdata")
	if err := os.Mkdir(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	ds, err := FindDecls(root, "Foo")
	if err != nil || len(ds) != 1 {
		t.Errorf("FindDecls with an unreadable directory = %+v, %v; want one declaration", ds, err)
	}
}

// A //line directive does not move the line a declaration is reported, and asked, at.
func TestFindDecls_aLineDirective(t *testing.T) {
	root := writeTree(t, map[string]string{"go.mod": "module example.com/l\n\ngo 1.21\n", "a.go": "package l\n\n//line other.y:100\nfunc Foo() {}\n"})
	ds, err := FindDecls(root, "Foo")
	if err != nil || len(ds) != 1 || ds[0].Line != 4 || ds[0].File != "a.go" {
		t.Errorf("FindDecls = %+v, %v; want a.go:4", ds, err)
	}
}

// References follows a //line directive no further than the file it is in.
func TestReferences_aLineDirective(t *testing.T) {
	needGo(t)
	root := writeTree(t, map[string]string{
		"go.mod": "module example.com/l\n\ngo 1.21\n",
		"a.go":   "package l\n\n//line other.y:100\nfunc Foo() {}\n\nfunc Bar() { Foo() }\n",
	})
	r := &Runner{Repo: root, Config: linuxOnly}
	res, err := r.References(context.Background(), "Foo")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 1 || res.Hits[0].File != "a.go" || res.Hits[0].Line != 6 || len(res.Decls) != 1 || res.Decls[0].Line != 4 {
		t.Errorf("References = %+v %+v, want the declaration at a.go:4 and the call at a.go:6", res.Decls, res.Hits)
	}
}

// android satisfies linux, ios darwin and illumos solaris, as the go command has it; not the other way round.
func TestCompiles_androidIOSIllumos(t *testing.T) {
	if !(BuildConfig{Env: map[string]string{"GOOS": "android"}}).Compiles("x_linux.go", "") {
		t.Error("GOOS=android: x_linux.go is compiled by the go command")
	}
	if !(BuildConfig{Env: map[string]string{"GOOS": "android"}}).Compiles("x.go", "linux") {
		t.Error("GOOS=android: //go:build linux is satisfied")
	}
	if !(BuildConfig{Env: map[string]string{"GOOS": "ios"}}).Compiles("x_darwin.go", "") {
		t.Error("GOOS=ios: x_darwin.go is compiled by the go command")
	}
	if !(BuildConfig{Env: map[string]string{"GOOS": "illumos", "GOARCH": "amd64"}}).Compiles("x_solaris_amd64.go", "solaris") {
		t.Error("GOOS=illumos: x_solaris_amd64.go with //go:build solaris is compiled by the go command")
	}
	if (BuildConfig{Env: map[string]string{"GOOS": "linux"}}).Compiles("x_android.go", "") {
		t.Error("GOOS=linux: x_android.go is not compiled")
	}
}

// The answer cache tells an exact (gopls's lines) answer from the default one.
func TestCache_anExactAnswerIsNotTheDefaultOne(t *testing.T) {
	needGo(t)
	root := writeTree(t, map[string]string{
		"go.mod": "module example.com/gx\n\ngo 1.21\n",
		"g/g.go": "package g\n\ntype Box[T any] struct{ V T }\n",
		"u/u.go": "package u\n\nimport \"example.com/gx/g\"\n\nfunc F(b g.Box[int]) int { return b.V }\n",
	})
	ctx := context.Background()
	exact, err := (&Runner{Repo: root, Config: linuxOnly, GoplsExact: true}).References(ctx, "g.Box.V")
	if err != nil {
		t.Fatal(err)
	}
	loose, err := (&Runner{Repo: root, Config: linuxOnly}).References(ctx, "g.Box.V")
	if err != nil {
		t.Fatal(err)
	}
	if len(exact.Hits) == len(loose.Hits) {
		t.Skipf("no difference between exact and default here (%d hits)", len(exact.Hits))
	}
	c := NewCache(1 << 20)
	if _, err := (&Runner{Repo: root, Config: linuxOnly, Cache: c}).References(ctx, "g.Box.V"); err != nil {
		t.Fatal(err)
	}
	got, err := (&Runner{Repo: root, Config: linuxOnly, Cache: c, GoplsExact: true}).References(ctx, "g.Box.V")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Hits) != len(exact.Hits) {
		t.Errorf("exact answer through a cache holding the default one: %d hits, want %d", len(got.Hits), len(exact.Hits))
	}
}

// References through a repository path that is a symlink: the answer, spelled relative to the repository.
func TestReferences_aSymlinkedRoot(t *testing.T) {
	needGo(t)
	real := writeTree(t, map[string]string{
		"go.mod": "module example.com/sl\n\ngo 1.21\n",
		"a/a.go": "package a\n\nfunc Foo() {}\n",
		"b/b.go": "package b\n\nimport \"example.com/sl/a\"\n\nfunc Bar() { a.Foo() }\n",
	})
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	r := &Runner{Repo: link, Config: linuxOnly, Cache: NewCache(1 << 20)}
	res, err := r.References(context.Background(), "Foo")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range res.Hits {
		got = append(got, h.File)
	}
	t.Logf("decls %+v hits %v", res.Decls, got)
	if len(res.Decls) != 1 || res.Decls[0].File != "a/a.go" || strings.Join(got, ",") != "b/b.go" {
		t.Errorf("decls %+v hits %v, want a/a.go and b/b.go", res.Decls, got)
	}
	// an edit through the link is seen: the cached answer is not reused
	if err := os.WriteFile(filepath.Join(real, "b", "c.go"), []byte("package b\n\nimport \"example.com/sl/a\"\n\nfunc Baz() { a.Foo() }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = r.References(context.Background(), "Foo")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 2 {
		t.Errorf("after adding b/c.go: %d hits (cached %v), want 2", len(res.Hits), res.Cached)
	}
}
