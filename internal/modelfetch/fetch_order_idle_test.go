package modelfetch

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A fetch that fails part-way must not leave model.safetensors behind:
// every model-presence check in ken looks for that file alone, so a
// directory holding it without tokenizer.json looks ready but cannot load.
func TestFetch_FailureLeavesNoModelMarker(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/model.safetensors"):
			_, _ = w.Write([]byte(strings.Repeat("m", 2<<20)))
		case strings.HasSuffix(r.URL.Path, "/tokenizer.json"):
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			_, _ = w.Write([]byte(strings.Repeat("c", 2048)))
		}
	}))
	defer srv.Close()

	dest := t.TempDir()
	if _, err := Fetch(context.Background(), Options{
		Model: "org/m", Dest: dest, BaseURL: srv.URL, Progress: io.Discard,
	}); err == nil {
		t.Fatal("Fetch succeeded; want an error from tokenizer.json")
	}
	if _, err := os.Stat(filepath.Join(dest, "model.safetensors")); err == nil {
		t.Fatal("failed Fetch left model.safetensors: the directory looks ready to every presence check")
	}
}

// trickleServer serves size bytes of every file in pieces of piece bytes,
// pausing gap between pieces; stallAfter > 0 stops sending (holding the
// connection open) once that many bytes are out.
func trickleServer(t *testing.T, size, piece int, gap time.Duration, stallAfter int) *httptest.Server {
	t.Helper()
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", lenHeader(size))
		fl := w.(http.Flusher)
		buf := []byte(strings.Repeat("x", piece))
		for sent := 0; sent < size; sent += piece {
			if stallAfter > 0 && sent >= stallAfter {
				select {
				case <-r.Context().Done():
				case <-done:
				}
				return
			}
			_, _ = w.Write(buf[:min(piece, size-sent)])
			fl.Flush()
			time.Sleep(gap)
		}
	}))
	t.Cleanup(func() { close(done); srv.Close() })
	return srv
}

// A download that keeps making progress finishes even though it takes far
// longer than the idle deadline: no whole-request timeout applies.
func TestFetch_SlowButProgressingCompletes(t *testing.T) {
	// 3 files x 20 pieces x 25 ms ≈ 1.5 s total, idle deadline 200 ms.
	srv := trickleServer(t, 20*1024, 1024, 25*time.Millisecond, 0)
	dest := t.TempDir()
	start := time.Now()
	n, err := Fetch(context.Background(), Options{
		Model: "org/m", Dest: dest, BaseURL: srv.URL, Progress: io.Discard,
		IdleTimeout: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if n != 3 {
		t.Fatalf("downloaded %d files, want 3", n)
	}
	if el := time.Since(start); el < 400*time.Millisecond {
		t.Fatalf("fetch took %v; the test needs it to outlast the idle deadline", el)
	}
}

// A download that stops sending fails after the idle deadline, cleans up its
// temp file, and says why.
func TestFetch_StalledBodyFails(t *testing.T) {
	srv := trickleServer(t, 64*1024, 1024, time.Millisecond, 4096)
	dest := t.TempDir()
	start := time.Now()
	_, err := Fetch(context.Background(), Options{
		Model: "org/m", Dest: dest, BaseURL: srv.URL, Progress: io.Discard,
		IdleTimeout: 200 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("Fetch succeeded on a stalled body")
	}
	if !strings.Contains(err.Error(), "no data received") {
		t.Fatalf("error = %v, want the idle-deadline error", err)
	}
	if el := time.Since(start); el > 10*time.Second {
		t.Fatalf("stalled fetch took %v to fail", el)
	}
	entries, _ := os.ReadDir(dest)
	for _, e := range entries {
		t.Errorf("dest still contains %s after a stalled fetch", e.Name())
	}
}

// A server that never sends response headers fails after the idle deadline too.
func TestFetch_StalledHeadersFail(t *testing.T) {
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-done:
		}
	}))
	t.Cleanup(func() { close(done); srv.Close() })
	_, err := Fetch(context.Background(), Options{
		Model: "org/m", Dest: t.TempDir(), BaseURL: srv.URL, Progress: io.Discard,
		IdleTimeout: 200 * time.Millisecond,
	})
	if err == nil || !strings.Contains(err.Error(), "no data received") {
		t.Fatalf("error = %v, want the idle-deadline error", err)
	}
}
