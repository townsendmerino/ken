package structural

import (
	"slices"
	"testing"
)

// An import records the name it binds: a Kotlin alias, a Scala selector or
// rename; a wildcard or a hiding selector binds none.
func TestExtract_ImportBindsItsName(t *testing.T) {
	for file, c := range map[string]struct {
		src  string
		want []string
	}{
		"imports.kt":    {"import a.b.C as D\nimport e.f.*\nimport g.h.I\n", []string{"D", "I"}},
		"imports.scala": {"import a.b.{X, Y => Z}\nimport c.d._\nimport e.f.G\nimport h.{I => _}\nimport p.{Q as R}\nimport s.T as U\n", []string{"X", "Z", "G", "R", "U"}},
	} {
		if got := ExtractFile(file, []byte(c.src)).Imports; !slices.Equal(got, c.want) {
			t.Errorf("%s imports = %q, want %q", file, got, c.want)
		}
	}
}
