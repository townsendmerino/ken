//go:build bench

package contextbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeParquetReader writes an executable standing in for the python
// interpreter LoadTasks runs on a .parquet path. It ignores its arguments
// and runs body.
func fakeParquetReader(t *testing.T, body string) string {
	t.Helper()
	py := filepath.Join(t.TempDir(), "python")
	if err := os.WriteFile(py, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return py
}

// The parquet reader writes rows as it converts them, so a failure part-way
// leaves a valid prefix on stdout. That prefix used to come back as the
// whole task list with a nil error, and a slice silently scored fewer tasks.
func TestLoadTasks_ParquetReaderFailureIsAnError(t *testing.T) {
	py := fakeParquetReader(t, "echo '{\"instance_id\":\"a\"}'\n"+
		"echo 'TypeError: Object of type ndarray is not JSON serializable' >&2\nexit 1\n")
	tasks, err := LoadTasks(filepath.Join(t.TempDir(), "tasks.parquet"), "all", py)
	if err == nil {
		t.Fatalf("got %d tasks and no error after the reader exited 1", len(tasks))
	}
	if !strings.Contains(err.Error(), "not JSON serializable") {
		t.Errorf("error should carry the reader's stderr: %v", err)
	}
}

func TestLoadTasks_ParquetReaderSuccess(t *testing.T) {
	py := fakeParquetReader(t, "echo '{\"instance_id\":\"a\"}'\necho '{\"instance_id\":\"b\"}'\n")
	tasks, err := LoadTasks(filepath.Join(t.TempDir(), "tasks.parquet"), "all", py)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 || tasks[0].InstanceID != "a" || tasks[1].InstanceID != "b" {
		t.Fatalf("tasks = %+v", tasks)
	}
}

// A parse error stops reading early; the reader must be stopped, not left
// blocked on a full pipe with LoadTasks waiting for it.
func TestLoadTasks_ParquetParseErrorDoesNotHang(t *testing.T) {
	py := fakeParquetReader(t, "echo 'not json'\nyes '{\"instance_id\":\"x\"}'\n")
	if _, err := LoadTasks(filepath.Join(t.TempDir(), "tasks.parquet"), "all", py); err == nil {
		t.Fatal("want parse error")
	}
}
