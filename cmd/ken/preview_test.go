package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// `ken search` prints previewLine of each hit; a line whose 100th byte falls
// inside a multi-byte rune (any non-ASCII comment or string) must still print
// as valid UTF-8.
func TestPreviewLine_KeepsRunesWhole(t *testing.T) {
	line := "// " + strings.Repeat("a", 96) + "日本語のコメント"
	got := previewLine(line)
	if !utf8.ValidString(got) {
		t.Fatalf("previewLine produced invalid UTF-8: %q", got)
	}
}
