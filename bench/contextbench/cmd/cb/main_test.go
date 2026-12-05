//go:build bench

package main

import (
	"testing"

	"github.com/townsendmerino/ken/bench/contextbench"
)

// With arms holding different task sets (a -resume run), the Tasks column
// used to be the count of whichever arm map iteration visited first.
func TestGroupTaskCounts_UnionAcrossArms(t *testing.T) {
	r := func(arm, id, lang string, budget int) contextbench.TaskResult {
		return contextbench.TaskResult{Arm: arm, InstanceID: id, Language: lang, Budget: budget}
	}
	results := []contextbench.TaskResult{
		r("A", "t1", "go", contextbench.Budget8K),
		r("A", "t2", "go", contextbench.Budget8K),
		r("A", "t3", "go", contextbench.Budget8K),
		r("B", "t1", "go", contextbench.Budget8K),
		r("B", "t4", "python", contextbench.Budget8K),
		r("B", "t9", "go", contextbench.Budget8K+1),
	}
	got := groupTaskCounts(results, func(r contextbench.TaskResult) string { return r.Language })
	if got["go"] != 3 || got["python"] != 1 || len(got) != 2 {
		t.Fatalf("got %v, want go=3 python=1", got)
	}
}
