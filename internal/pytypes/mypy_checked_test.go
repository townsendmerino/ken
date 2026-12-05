package pytypes

import "testing"

// mypy's summary of a clean run says how many files it checked, as a run with errors does.
func TestParseMypy_aCleanRunCountsTheFilesChecked(t *testing.T) {
	for out, want := range map[string]int{
		"Success: no issues found in 3 source files\n":                                 3,
		"Success: no issues found in 1 source file\n":                                  1,
		"a.py:1: error: x  [misc]\nFound 1 error in 1 file (checked 4 source files)\n": 4,
	} {
		if got := parseMypy(t.TempDir(), []byte(out)).checked; got != want {
			t.Errorf("%q: checked = %d, want %d", out, got, want)
		}
	}
}
