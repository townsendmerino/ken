package search

import (
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/townsendmerino/aikit/chunk"
)

// Regression guard for the query-encode goroutine that
// NeuralReranker.RerankWithTelemetry starts (the M8c pipeline). A
// local-model review reported that it leaks when the caller cancels.
// Rerank takes no context, so there is no cancellation to miss; the
// goroutine sends exactly once on a channel with buffer 1, and every
// return path after it starts receives from that channel. These tests
// pin that down for the normal path, both encode-error paths, and the
// all-cached path (no EncodeBatch call).
//
// The check is goleak-style, written by hand (no new deps): scan all
// goroutine stacks for the closure's frame rather than compare
// runtime.NumGoroutine before/after, which sees every goroutine in the
// process and needs slack larger than the one goroutine at stake.

// leakFakeEncoder is an encoder.Encoder whose Encode and EncodeBatch
// can be made slow, made to fail, or (Encode only) held on a gate.
type leakFakeEncoder struct {
	leakFakeConfig
	batchCalls atomic.Int32
}

// leakFakeConfig is leakFakeEncoder's behavior, split out so test
// tables can hold it by value (the atomic counter must not be copied).
type leakFakeConfig struct {
	encodeDelay time.Duration
	encodeErr   error
	encodeGate  chan struct{} // if non-nil, Encode blocks until closed
	batchDelay  time.Duration
	batchErr    error
}

func (e *leakFakeEncoder) Encode(s string, _ bool) ([]float32, error) {
	if e.encodeGate != nil {
		<-e.encodeGate
	}
	time.Sleep(e.encodeDelay)
	if e.encodeErr != nil {
		return nil, e.encodeErr
	}
	return []float32{1, float32(len(s)), 0.5}, nil
}

func (e *leakFakeEncoder) EncodeBatch(ss []string, _ []bool, _ int) ([][]float32, error) {
	e.batchCalls.Add(1)
	time.Sleep(e.batchDelay)
	if e.batchErr != nil {
		return nil, e.batchErr
	}
	out := make([][]float32, len(ss))
	for i, s := range ss {
		out[i] = []float32{float32(len(s)), 1, 2}
	}
	return out, nil
}

func (e *leakFakeEncoder) HiddenDim() int { return 3 }

// queryEncodeFrame is the stack frame of the goroutine under test: the
// anonymous func inside RerankWithTelemetry. The caller's own frame
// reads "RerankWithTelemetry(" and its "created by" line reads
// "RerankWithTelemetry in goroutine", so neither matches.
const queryEncodeFrame = "(*NeuralReranker).RerankWithTelemetry.func"

// queryEncodeGoroutines returns the stacks of live goroutines running
// the query-encode closure.
func queryEncodeGoroutines() []string {
	buf := make([]byte, 1<<16)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	var hits []string
	for g := range strings.SplitSeq(string(buf), "\n\n") {
		if strings.Contains(g, queryEncodeFrame) {
			hits = append(hits, g)
		}
	}
	return hits
}

// requireNoQueryEncodeGoroutines waits up to 2s for every query-encode
// goroutine to exit (the closure may still be in its epilogue right
// after Rerank returns) and fails with their stacks if any remain.
func requireNoQueryEncodeGoroutines(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		g := queryEncodeGoroutines()
		if len(g) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d query-encode goroutine(s) still running after Rerank returned:\n\n%s",
				len(g), strings.Join(g, "\n\n"))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func leakTestCands() []chunk.Chunk {
	return []chunk.Chunk{
		{File: "a.go", Text: "func alpha() {}"},
		{File: "b.go", Text: "func beta(x int) int { return x }"},
		{File: "c.go", Text: "type gamma struct{ n int }"},
	}
}

// TestNeuralRerank_LeakDetectorSeesQueryGoroutine proves the detector
// matches the real closure: with Encode held on a gate, the goroutine
// must be visible. Without this, a rename of the closure would make
// the leak test below pass while checking nothing.
func TestNeuralRerank_LeakDetectorSeesQueryGoroutine(t *testing.T) {
	requireNoQueryEncodeGoroutines(t)
	enc := &leakFakeEncoder{encodeGate: make(chan struct{})}
	r := NewNeuralReranker(enc)
	done := make(chan []float64, 1)
	go func() { done <- r.Rerank("q", leakTestCands()) }()

	deadline := time.Now().Add(2 * time.Second)
	for len(queryEncodeGoroutines()) == 0 {
		if time.Now().After(deadline) {
			close(enc.encodeGate)
			t.Fatalf("detector never saw the query-encode goroutine (frame %q); update queryEncodeFrame", queryEncodeFrame)
		}
		time.Sleep(time.Millisecond)
	}
	close(enc.encodeGate)
	if got := <-done; len(got) != 3 {
		t.Fatalf("Rerank returned %d scores, want 3", len(got))
	}
	requireNoQueryEncodeGoroutines(t)
}

// TestNeuralRerank_QueryEncodeGoroutineDoesNotLeak covers every return
// path after the goroutine starts, through both Rerank and
// RerankWithTelemetry. The delays order the two encodes so the
// goroutine is still in flight when the other path returns (or, in the
// slow-batch cases, finishes first and leaves its result in the buffer).
func TestNeuralRerank_QueryEncodeGoroutineDoesNotLeak(t *testing.T) {
	errEnc := errors.New("encode failed")
	errBatch := errors.New("encode batch failed")
	const slow = 30 * time.Millisecond

	cases := []struct {
		name       string
		enc        leakFakeConfig
		primeCache bool // run once with a healthy model first so every candidate is cached
		wantScores bool
		wantBatch  bool // whether the measured call reaches EncodeBatch
	}{
		{name: "normal, query slower", enc: leakFakeConfig{encodeDelay: slow}, wantScores: true, wantBatch: true},
		{name: "normal, batch slower", enc: leakFakeConfig{batchDelay: slow}, wantScores: true, wantBatch: true},
		{name: "EncodeBatch error, query in flight", enc: leakFakeConfig{encodeDelay: slow, batchErr: errBatch}, wantBatch: true},
		{name: "EncodeBatch error, query done first", enc: leakFakeConfig{batchDelay: slow, batchErr: errBatch}, wantBatch: true},
		{name: "Encode error, batch slower", enc: leakFakeConfig{encodeErr: errEnc, batchDelay: slow}, wantBatch: true},
		{name: "Encode error, query slower", enc: leakFakeConfig{encodeErr: errEnc, encodeDelay: slow}, wantBatch: true},
		{name: "both error", enc: leakFakeConfig{encodeErr: errEnc, encodeDelay: slow, batchErr: errBatch}, wantBatch: true},
		{name: "all cached", enc: leakFakeConfig{encodeDelay: slow}, primeCache: true, wantScores: true},
		{name: "all cached, Encode error", enc: leakFakeConfig{encodeErr: errEnc, encodeDelay: slow}, primeCache: true},
	}

	callers := []struct {
		name string
		call func(r *NeuralReranker, q string, c []chunk.Chunk) []float64
	}{
		{"Rerank", func(r *NeuralReranker, q string, c []chunk.Chunk) []float64 { return r.Rerank(q, c) }},
		{"RerankWithTelemetry", func(r *NeuralReranker, q string, c []chunk.Chunk) []float64 {
			return r.RerankWithTelemetry(q, c, &Telemetry{})
		}},
	}

	for _, tc := range cases {
		for _, caller := range callers {
			t.Run(tc.name+"/"+caller.name, func(t *testing.T) {
				requireNoQueryEncodeGoroutines(t)
				enc := &leakFakeEncoder{leakFakeConfig: tc.enc}
				r := NewNeuralReranker(enc)
				cands := leakTestCands()

				if tc.primeCache {
					// Prime with a healthy encoder sharing the same cache.
					warm := &NeuralReranker{model: &leakFakeEncoder{}, cache: r.cache}
					if got := warm.Rerank("prime", cands); len(got) != len(cands) {
						t.Fatalf("priming Rerank returned %d scores, want %d", len(got), len(cands))
					}
					requireNoQueryEncodeGoroutines(t)
				}

				got := caller.call(r, "query", cands)

				if tc.wantScores && len(got) != len(cands) {
					t.Errorf("got %d scores, want %d", len(got), len(cands))
				}
				if !tc.wantScores && got != nil {
					t.Errorf("got %v, want nil on encode error", got)
				}
				if calls := enc.batchCalls.Load(); (calls > 0) != tc.wantBatch {
					t.Errorf("EncodeBatch calls = %d, want called=%v", calls, tc.wantBatch)
				}
				requireNoQueryEncodeGoroutines(t)
			})
		}
	}
}
