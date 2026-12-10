package tstypes

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/townsendmerino/ken/internal/testenv"

	"github.com/townsendmerino/ken/internal/lsp"
)

// flaky wraps the fake server and refuses one diagnostic request for one file (the nth asked for it), the way a
// server that is still loading answers ServerCancelled or ContentModified once.
type flaky struct {
	*fakeServer
	file  string
	nth   int
	mu    sync.Mutex
	buf   []byte
	asked int
}

func (w *flaky) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, b...)
	for {
		i := bytes.Index(w.buf, []byte("\r\n\r\n"))
		if i < 0 {
			return len(b), nil
		}
		v, _ := strings.CutPrefix(string(w.buf[:i]), "Content-Length: ")
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		if len(w.buf) < i+4+n {
			return len(b), nil
		}
		frame := append([]byte(nil), w.buf[:i+4+n]...)
		body := frame[i+4:]
		w.buf = w.buf[i+4+n:]
		var m struct {
			ID     json.RawMessage
			Method string
			Params struct{ TextDocument struct{ URI string } }
		}
		_ = json.Unmarshal(body, &m)
		path, _ := lsp.URIToPath(m.Params.TextDocument.URI)
		if m.Method == "textDocument/diagnostic" && filepath.Base(path) == w.file {
			w.asked++
		}
		if m.Method == "textDocument/diagnostic" && filepath.Base(path) == w.file && w.asked == w.nth {
			w.fakeServer.mu.Lock()
			w.reply(m.ID, nil, "server cancelled the request")
			w.fakeServer.mu.Unlock()
			continue
		}
		if _, err := w.fakeServer.Write(frame); err != nil {
			return 0, err
		}
	}
}

// A file the server refuses in one of the two passes has no before-and-after to compare: its errors are neither new
// (refused before the edit) nor fixed (refused after it), and the answer says the file was not asked about.
func TestCheckEdit_aFileRefusedInEitherPassIsLeftOut(t *testing.T) {
	for _, tc := range []struct {
		name string
		nth  int
	}{{"before the edit", 1}, {"after the edit", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			root := writeTree(t, map[string]string{"a.ts": "ok\n", "flaky.ts": "BAD\n"})
			srv := &flaky{fakeServer: newFake(root), file: "flaky.ts", nth: tc.nth}
			r := &Runner{Repo: root, Tsc: "fake-tsc", Spawn: func(context.Context, string, []string, []string) (lsp.Proc, error) {
				return srv, nil
			}}
			res, err := r.CheckEdit(context.Background(), []FileEdit{{File: "a.ts", Content: str("fine\n")}})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Errors) != 0 || res.Fixed != 0 {
				t.Errorf("errors %s, fixed %d: an error flaky.ts already had is counted", findings(res), res.Fixed)
			}
			if !res.Incomplete || res.Clean || strings.Join(res.Unasked, ",") != "flaky.ts" || res.UnaskedWhy != "server cancelled the request" || res.Checked != 1 {
				t.Errorf("incomplete %v clean %v unasked %v (%q) checked %d", res.Incomplete, res.Clean, res.Unasked, res.UnaskedWhy, res.Checked)
			}
		})
	}
}

// A rename near the end of a file with no final newline gives a patch git can apply.
func TestRenamePlan_aFileWithNoFinalNewline(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	tree := map[string]string{"a.ts": "def foo", "b.ts": "use foo\nok"}
	root := writeTree(t, tree)
	p, err := (&Runner{Repo: root, Tsc: "fake-tsc", Spawn: func(context.Context, string, []string, []string) (lsp.Proc, error) {
		return newFake(root), nil
	}}).RenamePlan(context.Background(), "b.ts", 1, "foo", "bar")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Verified || p.Patch == "" {
		t.Fatalf("verified %v patch %q conflicts %v", p.Verified, p.Patch, p.Conflicts)
	}
	if err := os.WriteFile(filepath.Join(root, "p.diff"), []byte(p.Patch), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := testenv.Command(t, "git", "apply", "p.diff")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply: %v\n%s\npatch:\n%s", err, out, p.Patch)
	}
	for name, want := range map[string]string{"a.ts": "def bar", "b.ts": "use bar\nok"} {
		if b, _ := os.ReadFile(filepath.Join(root, name)); string(b) != want {
			t.Errorf("%s after git apply = %q, want %q", name, b, want)
		}
	}
}
