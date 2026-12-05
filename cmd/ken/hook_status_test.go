package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/townsendmerino/ken/internal/hooksock"
)

// Claude Code takes a hook's exit status 2 as a decision: it refuses the edit on PreToolUse and holds the turn open
// on Stop. A misconfigured hook must not do either.
func TestCmdHook_aUsageErrorExitsZero(t *testing.T) {
	for _, args := range [][]string{
		{"check-edit", "--bogus"},
		{"check-edit", "--timeout", "0"},
		{"check-edit", "--max", "-1"},
		{"check-edit", "--max"},
		{"stop", "--newer-flag"},
		{"check-edits"},
	} {
		if got := cmdHook(args); got != 0 {
			t.Errorf("ken hook %s: exit %d, want 0", strings.Join(args, " "), got)
		}
	}
}

// The errors there at the end of the turn come back capped, with a last item (no file, "… and N more") counting the
// rest. An error kept during the turn that is not among those listed may be one of the rest: it is handed over as it
// was kept, not taken as mended. A finding that merely has no file is not that item: it does not keep a mended
// error alive.
func TestHookStop_aKeptErrorPastTheCapIsHandedOver(t *testing.T) {
	for _, tc := range []struct {
		name string
		last hooksock.Item
		want bool // the kept error is handed over
	}{
		{"the list is capped", hooksock.Item{Kind: "error", Message: "… and 1 more"}, true},
		{"an error with no file", hooksock.Item{Kind: "error", Message: "import cycle not allowed"}, false},
		{"an error with no file that only starts like the cap", hooksock.Item{Kind: "error", Message: "… and then some more"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sockDir, err := os.MkdirTemp("", "khs") // short: a socket path has a length limit
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.RemoveAll(sockDir) }()
			stop, _, err := hooksock.Serve(sockDir, func(context.Context, hooksock.Request) hooksock.Reply {
				var ex []hooksock.Item
				for i := range 200 {
					ex = append(ex, hooksock.Item{Kind: "error", File: "a/a.go", Line: i + 1, Message: fmt.Sprintf("e%d", i)})
				}
				return hooksock.Reply{Existing: append(ex, tc.last)}
			})
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			repo := t.TempDir()
			if err := os.MkdirAll(filepath.Join(repo, "z"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(repo, "z", "z.go"), []byte("package z\n\nvar _ = X\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			state := t.TempDir()
			if err := keepReport(state, "s1", hookReport{repo, "z/z.go", []hooksock.Item{{Kind: "error", File: "z/z.go", Line: 3, Message: "undefined: X"}}}); err != nil {
				t.Fatal(err)
			}
			o := defaultHookOptions()
			o.stateDir, o.sockDir, o.timeout = state, sockDir, 5*time.Second
			say := hookStop(context.Background(), hookInput{SessionID: "s1"}, o)
			if got := strings.Contains(say, "ERROR: z/z.go:3: undefined: X"); got != tc.want {
				t.Errorf("kept error handed over = %v, want %v; said:\n%s", got, tc.want, say)
			}
		})
	}
}
