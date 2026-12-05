package envcfg

import (
	"testing"
	"time"
)

// A huge KEN_ENRICH_FILE_BUDGET_MS (someone meaning "unbounded") must not wrap
// into a tiny budget that skips nearly every file's enrichment.
func TestEnrichFileBudgetMicros_HugeValueSaturates(t *testing.T) {
	t.Setenv("KEN_ENRICH_FILE_BUDGET_MS", "18446744073710")
	micros, set := EnrichFileBudgetMicros()
	if !set {
		t.Fatal("set = false")
	}
	d := time.Duration(micros) * time.Microsecond
	if micros != 0 && d < time.Second {
		t.Fatalf("budget = %d µs (%v as a Duration); a huge value wrapped to a tiny budget", micros, d)
	}
}

func TestEnrichFileBudgetMicros_OrdinaryValues(t *testing.T) {
	for raw, want := range map[string]uint64{"500": 500_000, "0": 0, " 2000 ": 2_000_000, "abc": 0} {
		t.Setenv("KEN_ENRICH_FILE_BUDGET_MS", raw)
		if got, set := EnrichFileBudgetMicros(); !set || got != want {
			t.Errorf("%q: got %d (set=%v), want %d", raw, got, set, want)
		}
	}
}
