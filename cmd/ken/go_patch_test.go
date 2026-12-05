package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A refused rename plan has no patch: the file --patch names keeps what it held.
func TestCmdGo_aRefusedRenamePlanLeavesThePatchFile(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list: skipped under -short")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH")
	}
	t.Setenv("KEN_NO_USAGE_STATS", "1")
	dir := t.TempDir()
	for name, src := range map[string]string{
		"go.mod": "module example.com/rp\n\ngo 1.21\n",
		"a.go":   "package rp\n\nfunc Foo() {}\n\nfunc Bar() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p := filepath.Join(t.TempDir(), "p.diff")
	if err := os.WriteFile(p, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Foo -> Bar collides with the Bar already declared
	code := cmdGo([]string{"rename-plan", dir, "Foo", "Bar", "--patch", p})
	if b, _ := os.ReadFile(p); string(b) != "keep" {
		t.Errorf("exit %d; the patch file now holds %q", code, b)
	}
	if code == 0 {
		t.Error("a refused plan exited 0")
	}
}
