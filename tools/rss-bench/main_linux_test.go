//go:build linux

package main

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestReadStatus_LiveProcess(t *testing.T) {
	rss, hwm, ok := readStatus(os.Getpid())
	if !ok || rss <= 0 || hwm < rss {
		t.Fatalf("readStatus(self) = %d, %d, %v", rss, hwm, ok)
	}
}

// rss-bench reaps the server only at exit, so a crashed server lingers as
// a zombie: its status file still exists but has no VmRSS/VmHWM lines. That
// was read as a live process using 0 MiB instead of as a crash.
func TestReadStatus_ExitedUnreapedChildIsGone(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Wait() }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rss, hwm, ok := readStatus(cmd.Process.Pid)
		if !ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("exited child still read as live: rss=%d hwm=%d", rss, hwm)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
