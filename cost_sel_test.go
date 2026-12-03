package fhirpkg

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
)

// TestCostWithSelections: como TestCostScenario, con las selecciones de los
// CapabilityStatement de servidor de la IG (solo existe desde el plan 006).
func TestCostWithSelections(t *testing.T) {
	name := os.Getenv("COST_SCENARIO")
	if name == "" {
		t.Skip("COST_SCENARIO is not set (scripts/cost.sh)")
	}
	var sels []Selection
	switch name {
	case "r4-us-core-6.1.0":
		sels = serverSelections(t, "hl7.fhir.us.core-6.1.0.tgz", "CapabilityStatement-us-core-server.json")
	case "r4-carin-bb":
		sels = append(serverSelections(t, "hl7.fhir.us.carin-bb-2.0.0.tgz", "CapabilityStatement-c4bb.json"), serverSelections(t, "hl7.fhir.us.core-3.1.1.tgz", "CapabilityStatement-us-core-server.json")...)
	default:
		t.Skip("no selections for this scenario")
	}
	for _, sc := range mfScenarios {
		if sc.name != name {
			continue
		}
		set := mfOpenSet(t, sc)
		t0 := time.Now()
		ctx, err := NewContext(set, WithSelection(sels))
		if err != nil {
			t.Fatal(err)
		}
		build := time.Since(t0)
		fmt.Printf("COST %s+selection newcontext_ms=%d heap_kb=%d\n", name, build.Milliseconds(), retainedHeapKB())
		runtime.KeepAlive(ctx)
		runtime.KeepAlive(set)
	}
}
