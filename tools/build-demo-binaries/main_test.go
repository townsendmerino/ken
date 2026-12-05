package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// `go build -o` runs in the repo root while the tool creates and reads the
// output directory from its own working directory; a relative argument
// must therefore be resolved here, against the caller's directory.
func TestOutputDir_RelativeArgumentIsAbsolute(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got, err := outputDir([]string{"out"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(wd, "out"); got != want {
		t.Fatalf("outputDir(out) = %q, want %q", got, want)
	}
	def, err := outputDir(nil, time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(def) || filepath.Base(def) != "ken-demo-binaries-20261205" {
		t.Fatalf("default output dir = %q", def)
	}
}
