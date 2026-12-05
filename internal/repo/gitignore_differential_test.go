package repo

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// gitignoreCase is one .gitignore layout and the files it is applied to.
// ignores maps a .gitignore path (relative to the repo root) to its body.
type gitignoreCase struct {
	name    string
	ignores map[string]string
	files   []string
}

// gitignoreDifferentialCases covers the subset the matcher documents as
// supported (walk.go): comments, plain names, dir-only "/" suffix, anchored
// "/", negation, "**", and nested .gitignore files.
var gitignoreDifferentialCases = []gitignoreCase{
	{"plain-name", map[string]string{".gitignore": "secret.txt\n"},
		[]string{"secret.txt", "sub/secret.txt", "secret.txt.bak", "a.txt"}},
	{"glob-ext", map[string]string{".gitignore": "*.log\n"},
		[]string{"a.log", "sub/b.log", "sub/deeper/c.log", "a.go", "log/x.go"}},
	{"comment-and-blank", map[string]string{".gitignore": "# a comment\n\n*.tmp\n"},
		[]string{"a.tmp", "# a comment", "b.go"}},
	{"dir-only", map[string]string{".gitignore": "build/\n"},
		[]string{"build/out.txt", "sub/build/x.txt", "build.go", "sub/build.txt"}},
	{"name-matches-dir", map[string]string{".gitignore": "vendor\n"},
		[]string{"vendor/a.go", "sub/vendor/b.go", "vendored.go"}},
	{"anchored-file", map[string]string{".gitignore": "/root.txt\n"},
		[]string{"root.txt", "sub/root.txt"}},
	{"anchored-dir", map[string]string{".gitignore": "/dist/\n"},
		[]string{"dist/a.js", "sub/dist/b.js", "dist.js"}},
	{"middle-slash-anchors", map[string]string{".gitignore": "docs/gen\n"},
		[]string{"docs/gen/a.md", "sub/docs/gen/b.md", "docs/general.md"}},
	{"negate-file", map[string]string{".gitignore": "*.log\n!keep.log\n"},
		[]string{"a.log", "keep.log", "sub/keep.log", "sub/a.log"}},
	{"negate-dir-keeps-glob", map[string]string{".gitignore": "*.log\n!/src\n"},
		[]string{"src/a.log", "src/a.go", "a.log"}},
	{"negate-unanchored-dir", map[string]string{".gitignore": "*.log\n!src\n"},
		[]string{"src/a.log", "src/a.go", "lib/src/b.log"}},
	{"allow-list-idiom", map[string]string{".gitignore": "/*\n!/src\n!.gitignore\n"},
		[]string{"src/a.go", "src/deep/b.go", "other.go", "lib/c.go"}},
	{"allow-list-nested", map[string]string{".gitignore": "/*\n!/src/\n!.gitignore\n/src/*\n!/src/keep/\n"},
		[]string{"src/keep/a.go", "src/drop/b.go", "src/top.go", "x.go"}},
	{"cannot-reinclude-under-excluded-dir", map[string]string{".gitignore": "build/\n!build/keep.txt\n"},
		[]string{"build/keep.txt", "build/other.txt"}},
	{"doublestar-prefix", map[string]string{".gitignore": "**/logs\n"},
		[]string{"logs/a.txt", "x/logs/b.txt", "x/y/logs/c.txt", "logsx/d.txt"}},
	{"doublestar-middle", map[string]string{".gitignore": "a/**/b\n"},
		[]string{"a/b/1.txt", "a/x/b/2.txt", "a/x/y/b/3.txt", "a/bb/4.txt"}},
	{"doublestar-suffix", map[string]string{".gitignore": "gen/**\n"},
		[]string{"gen/a.go", "gen/sub/b.go", "x/gen/c.go"}},
	{"doublestar-ext", map[string]string{".gitignore": "**/*.pb.go\n"},
		[]string{"a.pb.go", "x/y/b.pb.go", "c.go"}},
	{"question-mark", map[string]string{".gitignore": "file?.txt\n"},
		[]string{"file1.txt", "file12.txt", "sub/fileA.txt"}},
	{"nested-ignore", map[string]string{".gitignore": "*.log\n", "pkg/.gitignore": "local.txt\n!important.log\n"},
		[]string{"pkg/local.txt", "local.txt", "pkg/important.log", "pkg/other.log", "important.log"}},
	{"nested-anchored", map[string]string{"pkg/.gitignore": "/only-here.txt\n"},
		[]string{"pkg/only-here.txt", "pkg/sub/only-here.txt", "only-here.txt"}},
	{"nested-dir-only", map[string]string{"pkg/.gitignore": "tmp/\n"},
		[]string{"pkg/tmp/a.txt", "pkg/sub/tmp/b.txt", "tmp/c.txt"}},
	{"nested-negates-outer", map[string]string{".gitignore": "*.gen\n", "keep/.gitignore": "!*.gen\n"},
		[]string{"a.gen", "keep/b.gen", "keep/sub/c.gen"}},
	{"trailing-space-trimmed", map[string]string{".gitignore": "spaced.txt   \n"},
		[]string{"spaced.txt"}},
	{"crlf-line-endings", map[string]string{".gitignore": "*.bak\r\nout/\r\n"},
		[]string{"a.bak", "out/x.txt", "a.go"}},
}

// gitUntracked returns the files git would offer to add: untracked and not
// ignored (git ls-files --others --exclude-standard).
func gitUntracked(t *testing.T, root string) []string {
	t.Helper()
	cmd := exec.Command("git", "ls-files", "--others", "--exclude-standard", "-z")
	cmd.Dir = root
	cmd.Env = gitEnv()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	var files []string
	for f := range strings.SplitSeq(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	slices.Sort(files)
	return files
}

// TestGitignore_AgreesWithGit runs every case through WalkFS and the
// watcher's Matcher, and through git itself, and requires all three to agree
// on which files are indexed.
func TestGitignore_AgreesWithGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	for _, tc := range gitignoreDifferentialCases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			init := exec.Command("git", "init", "-q")
			init.Dir = root
			init.Env = gitEnv()
			if out, err := init.CombinedOutput(); err != nil {
				t.Fatalf("git init: %v\n%s", err, out)
			}
			for rel, body := range tc.ignores {
				write(t, root, rel, []byte(body))
			}
			for _, rel := range tc.files {
				write(t, root, rel, []byte("content of "+rel+"\n"))
			}

			want := gitUntracked(t, root)

			got, err := WalkFS(os.DirFS(root), Options{})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, want) {
				t.Errorf("WalkFS disagrees with git\n  ken: %q\n  git: %q", got, want)
			}

			m := NewMatcher(Options{Root: root})
			for _, rel := range append(slices.Clone(tc.files), keysOf(tc.ignores)...) {
				if gotIdx, wantIdx := m.ShouldIndex(rel), slices.Contains(want, rel); gotIdx != wantIdx {
					t.Errorf("Matcher.ShouldIndex(%q) = %v, git says indexed = %v", rel, gotIdx, wantIdx)
				}
			}
		})
	}
}

// gitEnv is the environment for the test's git commands: the process's,
// minus every inherited GIT_* variable (a git hook exports GIT_DIR and
// GIT_INDEX_FILE, which would point the commands at the enclosing repository
// instead of the temp one) and with no system or global config.
func gitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, filepath.ToSlash(k))
	}
	return out
}
