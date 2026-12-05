package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// scripted answers initialize, reads the initialized notification, then does what after says with the rest of the
// stream.
type scripted struct {
	in   *io.PipeReader
	inW  *io.PipeWriter
	out  *io.PipeReader
	outW *io.PipeWriter
}

func newScripted(after func(s *scripted, r *bufio.Reader)) *scripted {
	s := &scripted{}
	s.in, s.inW = io.Pipe()
	s.out, s.outW = io.Pipe()
	go func() {
		r := bufio.NewReader(s.in)
		frame := func() []byte {
			n := 0
			for {
				ln, err := r.ReadString('\n')
				if err != nil {
					return nil
				}
				if ln = strings.TrimSpace(ln); ln == "" {
					break
				}
				if v, ok := strings.CutPrefix(ln, "Content-Length:"); ok {
					n, _ = strconv.Atoi(strings.TrimSpace(v))
				}
			}
			buf := make([]byte, n)
			if _, err := io.ReadFull(r, buf); err != nil {
				return nil
			}
			return buf
		}
		buf := frame()
		var m struct{ ID json.RawMessage }
		_ = json.Unmarshal(buf, &m)
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{}}`, m.ID)
		_, _ = fmt.Fprintf(s.outW, "Content-Length: %d\r\n\r\n%s", len(body), body)
		_ = frame() // initialized
		after(s, r)
	}()
	return s
}

func (s *scripted) Read(b []byte) (int, error)  { return s.out.Read(b) }
func (s *scripted) Write(b []byte) (int, error) { return s.inW.Write(b) }
func (s *scripted) Pid() int                    { return 0 }
func (s *scripted) Stderr() string              { return "" }
func (s *scripted) Close() error {
	_ = s.in.Close()
	_ = s.outW.Close()
	return nil
}

func startScripted(t *testing.T, srv *scripted) (*Session, error) {
	t.Helper()
	return Start(context.Background(), Options{Name: "srv", Argv: []string{"srv"}, Root: t.TempDir(), Timeout: 5 * time.Second,
		Spawn: func(context.Context, string, []string, []string) (Proc, error) { return srv, nil }})
}

// A Content-Length that is not a usable size ends the session with an error. It used to panic the read loop, and
// with it the whole process.
func TestSession_anUnusableContentLengthEndsTheSession(t *testing.T) {
	for _, header := range []string{
		"Content-Length: 99999999999999999999\r\n\r\n", // too large for an int
		"Content-Length: 1099511627776\r\n\r\n",        // a TiB
		"Content-Length: x\r\n\r\n",
		strings.Repeat("y", 2<<20), // a header line with no end
	} {
		srv := newScripted(func(s *scripted, r *bufio.Reader) {
			go func() { _, _ = io.Copy(io.Discard, r) }()
			_, _ = io.WriteString(s.outW, header)
		})
		s, err := startScripted(t, srv)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, err = s.Call(ctx, "x", map[string]any{})
			cancel()
			s.Close()
		}
		if !errors.Is(err, ErrClosed) {
			t.Errorf("header %.40q: err = %v, want the session ended", header, err)
		}
		_ = srv.Close()
	}
}

// A server that stops reading its standard input: a Call with a deadline returns at the deadline, and Close
// returns, ending the server.
func TestSession_aServerThatStopsReadingDoesNotHoldACallOrClose(t *testing.T) {
	srv := newScripted(func(*scripted, *bufio.Reader) {}) // reads nothing more
	defer func() { _ = srv.Close() }()
	s, err := startScripted(t, srv)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_, err := s.Call(ctx, "x", map[string]any{"big": strings.Repeat("x", 1<<16)})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the deadline", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Call with a 100ms deadline has not returned after 5s")
	}
	// a notification waiting behind the stuck write gives up when Close begins
	notified := make(chan struct{})
	go func() { s.Notify("n", map[string]any{}); close(notified) }()
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	for name, ch := range map[string]chan struct{}{"Close": closed, "Notify": notified} {
		select {
		case <-ch:
		case <-time.After(8 * time.Second):
			t.Errorf("%s has not returned after 8s", name)
		}
	}
	if s.Alive() {
		t.Error("the server is still taken as alive after Close")
	}
}

// Close ends a server and returns, also when a process the server started keeps the server's standard error open.
func TestSpawnExec_closeDoesNotWaitForAChildHoldingStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	// the child prints its pid, so the test can stop it
	p, err := SpawnExec(context.Background(), t.TempDir(), os.Environ(), []string{"sh", "-c", "sleep 20 & echo $!; exec sleep 20"})
	if err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(p).ReadString('\n')
	if pid, err := strconv.Atoi(strings.TrimSpace(line)); err == nil {
		defer func() {
			if child, err := os.FindProcess(pid); err == nil {
				_ = child.Kill()
			}
		}()
	}
	closed := make(chan struct{})
	go func() { _ = p.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(12 * time.Second):
		t.Error("Close has not returned 12s later: it waits for a child of the server")
	}
}
