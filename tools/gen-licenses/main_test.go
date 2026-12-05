package main

import (
	"testing"

	"github.com/townsendmerino/ken/internal/devtools"
)

// The release ships windows binaries: a module linked only into them must
// be listed whatever OS the generator runs on. go-winio reaches the windows
// ken-mcp through go-git's ssh agent support and no other build.
func TestRuntimeModulePaths_UnionOverReleaseTargets(t *testing.T) {
	root, err := devtools.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, goos := range []string{"linux", "darwin"} {
		t.Setenv("GOOS", goos)
		if !runtimeModulePaths(root)["github.com/Microsoft/go-winio"] {
			t.Errorf("GOOS=%s: module set omits github.com/Microsoft/go-winio, linked into the windows ken-mcp", goos)
		}
	}
}
