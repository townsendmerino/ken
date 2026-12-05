package usage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One corrupt line over the scanner's 1 MiB cap (a NUL-filled tail left by a
// crash) must not stop the scan: the valid rows before and after it count.
func TestBuildSummary_SkipsOverlongCorruptLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "savings.jsonl")
	row := `{"ts":1,"call":"search","results":1,"snippet_chars":10,"file_chars":100}` + "\n"
	body := row + strings.Repeat("\x00", 2<<20) + "\n" + row
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := BuildSummary(path)
	if err != nil {
		t.Fatalf("BuildSummary: %v", err)
	}
	if s.AllTime.Calls != 2 {
		t.Fatalf("AllTime.Calls = %d, want 2", s.AllTime.Calls)
	}
}

// The line reader keeps bufio.ScanLines' behavior for ordinary input: CRLF
// endings, a final row with no newline, blank lines, and a valid row longer
// than the reader's buffer all count.
func TestBuildSummary_LineEndings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "savings.jsonl")
	row := `{"ts":1,"call":"search","results":1,"snippet_chars":10,"file_chars":100}`
	long := `{"ts":1,"call":"search","results":1,"snippet_chars":10,"file_chars":100,"pad":"` + strings.Repeat("p", 200*1024) + `"}`
	body := row + "\r\n" + "\n" + long + "\n" + row + "\n" + row // last row unterminated
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := BuildSummary(path)
	if err != nil {
		t.Fatalf("BuildSummary: %v", err)
	}
	if s.AllTime.Calls != 4 {
		t.Fatalf("AllTime.Calls = %d, want 4", s.AllTime.Calls)
	}
}
