package mcp

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// A first caller that gives up (client cancel, tool-call timeout) while its
// repo is building must not fail a second, still-live caller that joined the
// same build: the live caller builds again under its own context.
func TestCache_CancelledFirstCallerDoesNotFailJoinedCaller(t *testing.T) {
	started := make(chan struct{})
	var builds atomic.Int32
	build := func(ctx context.Context, source string) (*RepoBundle, func(), error) {
		if builds.Add(1) == 1 {
			close(started)
		}
		select {
		case <-ctx.Done(): // a real build (clone, walk, embed) honors ctx
			return nil, nil, ctx.Err()
		case <-time.After(300 * time.Millisecond):
			return &RepoBundle{}, nil, nil
		}
	}
	c := NewCache(4, build)
	defer c.Close()
	src := t.TempDir()

	ctx1, cancel1 := context.WithCancel(context.Background())
	errA := make(chan error, 1)
	go func() {
		_, err := c.GetBundle(ctx1, src)
		errA <- err
	}()
	<-started

	errB := make(chan error, 1)
	go func() {
		_, err := c.GetBundle(context.Background(), src) // never cancelled
		errB <- err
	}()
	time.Sleep(50 * time.Millisecond) // let B join the in-flight build
	cancel1()

	if err := <-errA; !errors.Is(err, context.Canceled) {
		t.Errorf("caller A: err = %v, want context.Canceled", err)
	}
	if err := <-errB; err != nil {
		t.Fatalf("caller B (context never cancelled) failed because caller A cancelled: %v", err)
	}
	if n := builds.Load(); n != 2 {
		t.Errorf("builds = %d, want 2 (A's cancelled build, then B's own)", n)
	}
}

// A caller waiting on a build another caller started returns as soon as its
// own context ends, and the build still lands in the cache for later calls.
func TestCache_WaiterReturnsWhenOwnContextEnds(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	var builds atomic.Int32
	c := NewCache(4, func(ctx context.Context, source string) (*RepoBundle, func(), error) {
		if builds.Add(1) == 1 {
			close(started)
		}
		<-release
		return &RepoBundle{}, nil, nil
	})
	defer c.Close()
	src := t.TempDir()

	go func() { _, _ = c.GetBundle(context.Background(), src) }()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	if _, err := c.GetBundle(ctx, src); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiter err = %v, want context.DeadlineExceeded", err)
	}
	if d := time.Since(t0); d > 2*time.Second {
		t.Fatalf("waiter returned after %v; it should not wait for the shared build", d)
	}
	close(release)
	if _, err := c.GetBundle(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if n := builds.Load(); n != 1 {
		t.Errorf("builds = %d, want 1 (the shared build is cached)", n)
	}
}

// A build that fails with a context error of its own (an internal timeout),
// while the caller's context is live, is reported, not retried.
func TestCache_BuildsOwnTimeoutIsNotRetried(t *testing.T) {
	var builds atomic.Int32
	c := NewCache(4, func(ctx context.Context, source string) (*RepoBundle, func(), error) {
		builds.Add(1)
		return nil, nil, context.DeadlineExceeded
	})
	defer c.Close()
	if _, err := c.GetBundle(context.Background(), t.TempDir()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if n := builds.Load(); n != 1 {
		t.Errorf("builds = %d, want 1", n)
	}
}
