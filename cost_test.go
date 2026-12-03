package fhirpkg

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
)

// TestCostScenario mide, en este proceso, Open y NewContext de un escenario de
// manifest_test.go (COST_SCENARIO), para correrlo en un proceso nuevo con
// /usr/bin/time -l (plan 006, criterio 9; scripts/cost.sh). Se omite sin
// COST_SCENARIO. Usa solo lo que existía antes del plan 006.
func TestCostScenario(t *testing.T) {
	name := os.Getenv("COST_SCENARIO")
	if name == "" {
		t.Skip("COST_SCENARIO is not set (scripts/cost.sh)")
	}
	for _, sc := range mfScenarios {
		if sc.name != name {
			continue
		}
		t0 := time.Now()
		set := mfOpenSet(t, sc)
		open := time.Since(t0)
		t0 = time.Now()
		ctx, err := NewContext(set)
		if err != nil {
			t.Fatal(err)
		}
		build := time.Since(t0)
		fmt.Printf("COST %s open_ms=%d newcontext_ms=%d heap_kb=%d\n", name, open.Milliseconds(), build.Milliseconds(), retainedHeapKB())
		runtime.KeepAlive(ctx)
		runtime.KeepAlive(set)
		return
	}
	t.Fatalf("unknown scenario %q", name)
}

// retainedHeapKB: el heap vivo después de un GC completo, con lo construido
// todavía alcanzable (el llamador lo mantiene con runtime.KeepAlive).
func retainedHeapKB() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc / 1024
}
