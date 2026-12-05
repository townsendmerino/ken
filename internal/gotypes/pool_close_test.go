package gotypes

import (
	"context"
	"testing"
	"time"
)

// A pooled server that was still starting when the pool was closed is stopped too.
func TestPool_aServerStartedDuringCloseIsStopped(t *testing.T) {
	root := writeTree(t, lspTree)
	f := &lspFake{}
	pool := NewPool(2, time.Minute)
	entered, release := make(chan struct{}, 1), make(chan struct{})
	spawn := func(ctx context.Context, dir string, env, argv []string) (Proc, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return f.spawn(ctx, dir, env, argv)
	}
	r := &Runner{Repo: root, Config: Config{Configs: []BuildConfig{{Name: "one"}}}, Spawn: spawn, Engine: EngineLSP, Pool: pool}
	done := make(chan error, 1)
	go func() {
		_, err := r.References(context.Background(), "Hello")
		done <- err
	}()
	<-entered
	pool.Close()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		starts, _, exits, _ := f.snapshot()
		if starts > 0 && exits == starts {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d servers started, %d exited: a server started while the pool closed is left running", starts, exits)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
