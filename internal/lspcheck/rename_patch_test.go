package lspcheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/townsendmerino/ken/internal/testenv"
)

// gitApplies checks a patch with git apply --check, applies it, and returns the file it leaves.
func gitApplies(t *testing.T, before, patch string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "p.diff"), []byte(patch), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"apply", "--check", "p.diff"}, {"apply", "p.diff"}} {
		cmd := testenv.Command(t, "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s\npatch:\n%s", strings.Join(args, " "), err, out, patch)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A file without a final newline, on either side of the patch or both, gives a patch git applies.
func TestWriteUnified_finalNewlines(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	for _, tc := range []struct{ name, before, after string }{
		{"both without, last line renamed", "a\nb\nfoo", "a\nb\nbar"},
		{"both without, renamed within the context of the end", "foo\nb\nc", "bar\nb\nc"},
		{"both without, renamed far from the end", "foo\n2\n3\n4\n5\n6\n7\n8\n9", "bar\n2\n3\n4\n5\n6\n7\n8\n9"},
		{"both without, a line added", "x\nfoo\ny", "x\nbar\nbaz\ny"},
		{"both without, a line added at the end", "x\ny", "x\ny\nz"},
		{"old without, new with", "a\nb\nfoo", "a\nb\nbar\n"},
		{"old with, new without", "a\nb\nfoo\n", "a\nb\nbar"},
		{"only the newline changes", "a\nb\nc", "a\nb\nc\n"},
		{"both with", "a\nfoo\nb\n", "a\nbar\nb\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			writeUnified(&b, "f.txt", strings.Split(tc.before, "\n"), strings.Split(tc.after, "\n"))
			if got := gitApplies(t, tc.before, b.String()); got != tc.after {
				t.Errorf("after git apply: %q, want %q\npatch:\n%s", got, tc.after, b.String())
			}
		})
	}
}
