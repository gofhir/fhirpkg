package fhirpkg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWriteEffectiveManifestWithSelections escribe, en MANIFEST_OUT, el manifiesto
// efectivo de los escenarios de manifest_test.go con las selecciones de los
// CapabilityStatement de servidor de sus guías (plan 006, criterio 7). Solo
// existe después del plan 006: no hay «antes» con selecciones. Se omite sin
// MANIFEST_OUT.
func TestWriteEffectiveManifestWithSelections(t *testing.T) {
	out := os.Getenv("MANIFEST_OUT")
	if out == "" {
		t.Skip("MANIFEST_OUT is not set (scripts/manifest_diff.py)")
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	usCore := func() []Selection {
		return serverSelections(t, "hl7.fhir.us.core-6.1.0.tgz", "CapabilityStatement-us-core-server.json")
	}
	carin := func() []Selection {
		return serverSelections(t, "hl7.fhir.us.carin-bb-2.0.0.tgz", "CapabilityStatement-c4bb.json")
	}
	usCore311 := func() []Selection {
		return serverSelections(t, "hl7.fhir.us.core-3.1.1.tgz", "CapabilityStatement-us-core-server.json")
	}
	byName := map[string][]Selection{
		"r4-us-core-6.1.0":       usCore(),
		"r4-carin-bb":            append(carin(), usCore311()...),
		"r4-us-core-carin-mcode": append(usCore(), carin()...),
	}
	for _, sc := range mfScenarios {
		sels, ok := byName[sc.name]
		if !ok {
			continue
		}
		c, err := NewContext(mfOpenSet(t, sc), WithSelection(sels))
		if err != nil {
			t.Fatalf("%s: %v", sc.name, err)
		}
		body := strings.Join(mfRows(c), "\n") + "\n"
		if err := os.WriteFile(filepath.Join(out, sc.name+"+selection.tsv"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
