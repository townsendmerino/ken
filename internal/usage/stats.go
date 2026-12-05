// Package usage records per-call ken usage to an append-only jsonl
// file (~/.ken/savings.jsonl by default) and renders a "tokens saved"
// summary via the same shape semble uses.
//
// Privacy note: only timestamps, call type, result counts, and
// character counts are persisted. The query text, file paths, and
// chunk content are NEVER written. Opt out entirely by setting
// KEN_NO_USAGE_STATS=1 (cmd/ken-mcp) or --no-stats (cmd/ken search).
//
// Format: each line is a JSON object with the same field names as
// semble's savings.jsonl, so the renderer is portable across either
// tool's log:
//
//	{"ts":1717024800.12,"call":"search","results":5,"snippet_chars":2480,"file_chars":31200}
//
// Aggregation: ken savings reads the whole file (typically tens of
// MB for a heavy user — fast enough that lazy aggregation isn't worth
// the index complexity), buckets by Today / Last 7 days / All time,
// and renders a bar + percentage per bucket. Optional --verbose
// adds a breakdown by call type. saved_chars = max(0, file_chars -
// snippet_chars) per record; saved_tokens = saved_chars / 4 (the
// standard 4 chars/token approximation also used by semble).
package usage

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Record is one row of the savings.jsonl file. Field names match
// semble's stats.py exactly so a renderer on either tool's log
// produces the same output.
type Record struct {
	TS           float64 `json:"ts"`
	Call         string  `json:"call"`
	Results      int     `json:"results"`
	SnippetChars int     `json:"snippet_chars"`
	FileChars    int     `json:"file_chars"`
	// Outcome is set on the row of an edit check (go_check_edit, ts_check_edit, py_check_edit) and absent on every
	// other row: one of the Outcome constants. Results is then the number of new errors the check found. semble's
	// log has no such field; its renderer ignores it.
	Outcome string `json:"outcome,omitempty"`
}

// What an edit check came to. The log holds the word and never the edit, the file or the error text.
const (
	OutcomeClean      = "clean"      // checked, and the edit causes no new error
	OutcomeBreaks     = "breaks"     // the edit would cause errors: Results says how many
	OutcomeIncomplete = "incomplete" // no error found, but not everything could be checked
	OutcomeNoTool     = "no-tool"    // refused: the project has no compiler or checker to ask
	OutcomeOlderTool  = "older-tool" // refused: the project's compiler is older than the check needs
	OutcomeError      = "error"      // the edit could not be applied, or the check failed
)

// Recorder is an append-only writer for a savings.jsonl file. Safe
// for concurrent use across goroutines (a sync.Mutex serializes the
// write); cross-process safety relies on POSIX append being atomic
// for writes ≤ PIPE_BUF (4096 bytes on Linux; our records are
// ≤ 150 bytes).
//
// A nil Recorder is a no-op — every method silently does nothing.
// This lets callers use the pattern `r.Record(...)` without nil
// checking; passing nil disables tracking with no code change.
type Recorder struct {
	mu   sync.Mutex
	path string
	// file is the append handle, opened lazily on the first Record and
	// cached (audit §19): the old code re-ran MkdirAll + Open + Close on
	// every tool call. Nil until first successful open, or after a write
	// error / detected rotation resets it so the next call reopens.
	file *os.File
	// writesSinceCheck counts writes since the last rotation check. On
	// POSIX, rename(2)/unlink(2) do NOT invalidate an open fd, so a write
	// error never fires after `logrotate` moves the file — the handle keeps
	// appending to the rotated-away (or unlinked) inode. We periodically
	// os.SameFile the path against the fd to catch it (audit R10).
	writesSinceCheck int
}

// usageRotationCheckEvery bounds how often Record stats the path to detect
// rotation. ~120-byte appends; a check every few hundred is negligible. A
// var (not const) only so tests can force a check every write; production
// never reassigns it.
var usageRotationCheckEvery = 256

// sameFileAsHandle reports whether path still names the same inode f points
// at. A missing path (rotated/unlinked with nothing recreated) or any stat
// error returns false → the caller reopens the live path.
func sameFileAsHandle(f *os.File, path string) bool {
	fi1, err1 := f.Stat()
	fi2, err2 := os.Stat(path)
	if err1 != nil || err2 != nil {
		return false
	}
	return os.SameFile(fi1, fi2)
}

// NewRecorder returns a Recorder that appends to path. path is NOT
// opened until the first Record call (so a Recorder for a path that
// doesn't exist yet doesn't crash construction).
//
// An empty path returns nil, which the caller can pass around
// safely — nil Recorder is the documented no-op state. Errors during
// Record are silently swallowed (tracking failures must never break
// the user-facing tool surface; that's the semble convention too).
func NewRecorder(path string) *Recorder {
	if path == "" {
		return nil
	}
	return &Recorder{path: path}
}

// DefaultPath returns the canonical savings.jsonl path
// (~/.ken/savings.jsonl) or "" if HOME is unset.
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".ken", "savings.jsonl")
}

// Record appends a usage row. snippetChars is the total length of
// returned chunk text; fileChars is the total size of all unique
// files that contributed those chunks (so saved_chars =
// max(0, fileChars - snippetChars) approximates how much the agent
// didn't have to read).
//
// callType is a free-form string ("search", "find_related",
// "reindex_db" today; future tools should add their own). No
// validation — semble does the same.
//
// Errors are swallowed silently. Best-effort persistence is the
// contract (the alternative — surfacing errors to the agent — would
// add noise to every tool call for a feature that's strictly
// informational).
func (r *Recorder) Record(callType string, results, snippetChars, fileChars int) {
	r.write(Record{Call: callType, Results: results, SnippetChars: snippetChars, FileChars: fileChars})
}

// RecordCheck appends the row of one edit check: which tool, what it came to (an Outcome constant) and how many new
// errors it found. Best-effort, as Record is.
func (r *Recorder) RecordCheck(callType, outcome string, findings int) {
	r.write(Record{Call: callType, Results: findings, Outcome: outcome})
}

func (r *Recorder) write(rec Record) {
	if r == nil {
		return
	}
	rec.TS = float64(time.Now().UnixNano()) / 1e9
	line, err := json.Marshal(rec)
	if err != nil {
		return // shouldn't happen for fixed-shape struct, but defensive
	}
	line = append(line, '\n')

	r.mu.Lock()
	defer r.mu.Unlock()
	// Amortized rotation check (audit R10): every N writes, verify the cached
	// handle still names the live path; if `logrotate` moved/removed it, drop
	// the handle so the open below reopens (recreating the file).
	if r.file != nil {
		r.writesSinceCheck++
		if r.writesSinceCheck >= usageRotationCheckEvery {
			r.writesSinceCheck = 0
			if !sameFileAsHandle(r.file, r.path) {
				_ = r.file.Close()
				r.file = nil
			}
		}
	}
	if r.file == nil {
		// First call (or reopening after a write error / rotation). O_APPEND
		// keeps sub-PIPE_BUF writes atomic across processes on a persistent
		// fd just as well as reopening did — closing between writes bought
		// nothing.
		if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
			return
		}
		f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return // retried on the next call
		}
		r.file = f
		r.writesSinceCheck = 0
	}
	if _, err := r.file.Write(line); err != nil {
		// Drop the handle so the next call reopens (e.g. a transient write
		// error, or a stat-check gap where the file was moved).
		_ = r.file.Close()
		r.file = nil
	}
}

// Close releases the cached append handle. Safe on a nil Recorder and
// idempotent. cmd/ken-mcp calls it from its shutdown cleanup; a Recorder
// that's never Closed still has its fd reclaimed at process exit.
func (r *Recorder) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		err := r.file.Close()
		r.file = nil
		return err
	}
	return nil
}

// ── Aggregation + rendering (port of semble's stats.py) ─────────────

// Bucket aggregates Record counts for one time window (today /
// last 7 days / all time). saved_chars accumulates as the
// per-record max(0, fileChars - snippetChars) so a record where the
// agent received MORE text than the source file (degenerate edge:
// duplicate-chunk corpus) contributes 0 rather than negative.
type Bucket struct {
	Calls        int
	SnippetChars int
	FileChars    int
	SavedChars   int
}

func (b *Bucket) add(rec Record) {
	b.Calls++
	b.SnippetChars += rec.SnippetChars
	b.FileChars += rec.FileChars
	if d := rec.FileChars - rec.SnippetChars; d > 0 {
		b.SavedChars += d
	}
}

// Summary is the output of BuildSummary: three time-window buckets
// plus the per-call-type counter that powers `--verbose`'s usage
// breakdown.
type Summary struct {
	Today          Bucket
	Last7Days      Bucket
	AllTime        Bucket
	CallTypeCounts map[string]int
	// Checks counts the edit checks by tool, then by outcome. They are not calls of the savings table: a check
	// returns no code, so it saves no reading.
	Checks map[string]map[string]int
	// CheckFindings is the number of new errors the checks of a tool found, in total.
	CheckFindings map[string]int
}

// BuildSummary reads the jsonl file at path and aggregates by the
// three time windows. Missing file returns an empty Summary (zero
// values), NOT an error — the renderer surfaces "no stats yet."
// Malformed JSON lines are skipped silently.
//
// "Today" and "Last 7 days" use the system's local timezone so
// boundaries match the user's expectation (semble does the same
// with UTC; we honor local since interactive users live in their
// own tz).
func BuildSummary(path string) (Summary, error) {
	s := Summary{CallTypeCounts: map[string]int{}, Checks: map[string]map[string]int{}, CheckFindings: map[string]int{}}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return s, err
	}
	defer f.Close()

	now := time.Now()
	// Local-midnight boundary (audit §9): time.Truncate rounds relative to
	// the zero time in UTC, so it silently bucketed by UTC day despite the
	// doc promising local. Build midnight in the receiver's location.
	y, mo, d := now.Date()
	today := time.Date(y, mo, d, 0, 0, 0, 0, now.Location())
	sevenDaysAgo := today.AddDate(0, 0, -6) // include today + previous 6 days

	add := func(line []byte) {
		var rec Record
		if err := json.Unmarshal(line, &rec); err != nil {
			return
		}
		if rec.Outcome != "" {
			if s.Checks[rec.Call] == nil {
				s.Checks[rec.Call] = map[string]int{}
			}
			s.Checks[rec.Call][rec.Outcome]++
			if rec.Outcome == OutcomeBreaks {
				s.CheckFindings[rec.Call] += rec.Results
			}
			return
		}
		s.CallTypeCounts[rec.Call]++
		s.AllTime.add(rec)
		ts := time.Unix(0, int64(rec.TS*1e9))
		if ts.After(sevenDaysAgo) || ts.Equal(sevenDaysAgo) {
			s.Last7Days.add(rec)
		}
		if ts.After(today) || ts.Equal(today) {
			s.Today.add(rec)
		}
	}

	// A row is ~150 bytes. A line longer than maxLine is corrupt (a crash
	// can leave a long NUL-filled run) and is skipped whole, so the rows
	// after it still count; bufio.Scanner would end the scan there instead.
	const maxLine = 1 << 20
	rd := bufio.NewReaderSize(f, 64*1024)
	for {
		line, tooLong, err := readLine(rd, maxLine)
		if !tooLong && len(line) > 0 {
			add(line)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return s, err
		}
	}
	return s, nil
}

// readLine returns the next line from rd without its line ending (\n or
// \r\n, as bufio.ScanLines drops). A line longer
// than max is consumed to its end and reported as tooLong, with no bytes. At
// the end of the input it returns the last unterminated line (if any) with
// io.EOF.
func readLine(rd *bufio.Reader, max int) (line []byte, tooLong bool, err error) {
	var buf []byte
	for {
		frag, ferr := rd.ReadSlice('\n')
		if !tooLong {
			if len(buf)+len(frag) > max+1 { // +1: the newline itself
				tooLong, buf = true, nil
			} else {
				buf = append(buf, frag...)
			}
		}
		if ferr == bufio.ErrBufferFull {
			continue
		}
		if tooLong {
			return nil, true, ferr
		}
		buf = bytes.TrimSuffix(buf, []byte("\n"))
		return bytes.TrimSuffix(buf, []byte("\r")), false, ferr
	}
}

// FormatReport renders a Summary as the human-readable table semble
// emits. Width-matched to semble's so an operator who uses both tools
// gets visually identical output (modulo the "Ken" / "Semble" label).
//
// verbose adds a "Usage Breakdown" section listing each call type's
// count. Matches semble's --verbose flag semantics.
//
// Empty summaries (no records yet) return "No stats yet. Run a
// search first." — same string semble uses.
func FormatReport(s Summary, verbose bool) string {
	if s.AllTime.Calls == 0 {
		if len(s.Checks) == 0 {
			return "No stats yet. Run a search first."
		}
		return "\n" + formatChecks(s) + "\n"
	}
	const barWidth = 16
	heavy := "  " + strings.Repeat("═", 64)
	light := "  " + strings.Repeat("─", 64)

	var b strings.Builder
	b.WriteString("\n")
	b.WriteString("  Ken Token Savings\n")
	b.WriteString(heavy + "\n")
	fmt.Fprintf(&b, "  %-12s  %-6s  Savings\n", "Period", "Calls")
	b.WriteString(light + "\n")

	for _, row := range []struct {
		label  string
		bucket Bucket
	}{
		{"Today", s.Today},
		{"Last 7 days", s.Last7Days},
		{"All time", s.AllTime},
	} {
		savedTokens := row.bucket.SavedChars / 4
		var savedStr string
		switch {
		case savedTokens >= 1_000_000:
			savedStr = fmt.Sprintf("~%.1fM", float64(savedTokens)/1_000_000)
		case savedTokens >= 1000:
			savedStr = fmt.Sprintf("~%.1fk", float64(savedTokens)/1000)
		default:
			savedStr = fmt.Sprintf("~%d", savedTokens)
		}
		var callsStr string
		if row.bucket.Calls >= 1000 {
			callsStr = fmt.Sprintf("%.1fk", float64(row.bucket.Calls)/1000)
		} else {
			callsStr = fmt.Sprintf("%d", row.bucket.Calls)
		}
		if row.bucket.FileChars > 0 {
			ratio := float64(row.bucket.SavedChars) / float64(row.bucket.FileChars)
			filled := int(ratio*float64(barWidth) + 0.5)
			if filled < 0 {
				filled = 0
			} else if filled > barWidth {
				filled = barWidth
			}
			bar := strings.Repeat("█", filled) + strings.Repeat("░", barWidth-filled)
			pct := int(ratio*100 + 0.5)
			fmt.Fprintf(&b, "  %-12s  %-6s  [%s]  %s tokens (%d%%)\n",
				row.label, callsStr, bar, savedStr, pct)
		} else {
			bar := strings.Repeat("░", barWidth)
			fmt.Fprintf(&b, "  %-12s  %-6s  [%s]  %s tokens\n",
				row.label, callsStr, bar, savedStr)
		}
	}

	if verbose && len(s.CallTypeCounts) > 0 {
		b.WriteString("\n")
		b.WriteString("  Usage Breakdown\n")
		b.WriteString(light + "\n")
		fmt.Fprintf(&b, "  %-16s  Calls\n", "Call type")
		// Stable order for deterministic output (tests + diff-friendly).
		keys := make([]string, 0, len(s.CallTypeCounts))
		for k := range s.CallTypeCounts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			n := s.CallTypeCounts[k]
			var nStr string
			if n >= 1000 {
				nStr = fmt.Sprintf("%.1fk", float64(n)/1000)
			} else {
				nStr = fmt.Sprintf("%d", n)
			}
			fmt.Fprintf(&b, "  %-16s  %s\n", k, nStr)
		}
		b.WriteString(heavy + "\n")
	}
	if len(s.Checks) > 0 {
		b.WriteString("\n" + formatChecks(s))
	}
	b.WriteString("\n")
	return b.String()
}

// formatChecks renders the edit checks: per tool, how many ran to an answer, how many of those would have broken
// the build, and how many were refused and why.
func formatChecks(s Summary) string {
	light := "  " + strings.Repeat("─", 64)
	var b strings.Builder
	b.WriteString("  Edit Checks (all time)\n")
	b.WriteString(light + "\n")
	fmt.Fprintf(&b, "  %-14s  %-7s  %-12s  %s\n", "Tool", "Checked", "Would break", "Not checked")
	tools := make([]string, 0, len(s.Checks))
	for t := range s.Checks {
		tools = append(tools, t)
	}
	sort.Strings(tools)
	for _, t := range tools {
		c := s.Checks[t]
		checked := c[OutcomeClean] + c[OutcomeBreaks] + c[OutcomeIncomplete]
		breaks := fmt.Sprintf("%d", c[OutcomeBreaks])
		if n := s.CheckFindings[t]; n > 0 {
			breaks += fmt.Sprintf(" (%d errors)", n)
		}
		var not []string
		for _, o := range []struct{ key, label string }{
			{OutcomeIncomplete, "incomplete"}, {OutcomeNoTool, "no compiler or checker"}, {OutcomeOlderTool, "compiler too old"}, {OutcomeError, "failed"},
		} {
			if c[o.key] > 0 {
				not = append(not, fmt.Sprintf("%d %s", c[o.key], o.label))
			}
		}
		rest := "-"
		if len(not) > 0 {
			rest = strings.Join(not, ", ")
		}
		fmt.Fprintf(&b, "  %-14s  %-7d  %-12s  %s\n", t, checked, breaks, rest)
	}
	return b.String()
}
