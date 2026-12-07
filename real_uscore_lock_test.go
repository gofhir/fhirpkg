package fhirpkg

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Plan 007, criterio 1: US Core 6.1.0 por la API pública. Su lock trae
// hl7.fhir.r4.examples (por hl7.fhir.uv.sdc 3.0.0), que repite los canónicos del
// núcleo con la narrativa generada. Con la equivalencia, Open y NewContext
// construyen; los canónicos que quedan sin resolver son terminología con una
// narrativa que no es generada, o diferencias reales, y se fijan en un dorado con
// su tipo y su causa (regla estricta, plan §5.2).

const usCoreUnresolvedGolden = "r4-us-core-6.1.0-unresolved.tsv"

// unresolvedCause explica por qué difieren los candidatos de un canónico sin
// resolver, leyendo sus JSON sin pasar por el código de producción: los elementos
// de la raíz que no coinciden con los del primero y, para el text, el status de
// la narrativa de cada uno.
func unresolvedCause(t testing.TB, cf Conflict, raws [][]byte) string {
	t.Helper()
	docs := make([]map[string]json.RawMessage, len(raws))
	for i, r := range raws {
		if err := json.Unmarshal(r, &docs[i]); err != nil {
			t.Fatal(err)
		}
	}
	differ := map[string]bool{}
	for _, d := range docs[1:] {
		for k := range docs[0] {
			if !sameJSON(docs[0][k], d[k]) {
				differ[k] = true
			}
		}
		for k := range d {
			if _, ok := docs[0][k]; !ok {
				differ[k] = true
			}
		}
	}
	keys := make([]string, 0, len(differ))
	for k := range differ {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	cause := "differs in " + strings.Join(keys, ",")
	if differ["text"] {
		var sts []string
		for _, d := range docs {
			var n struct {
				Status string `json:"status"`
			}
			if raw, ok := d["text"]; ok {
				_ = json.Unmarshal(raw, &n)
			}
			if n.Status == "" {
				n.Status = "absent"
			}
			sts = append(sts, n.Status)
		}
		cause += " (text: " + strings.Join(sts, ",") + ")"
	}
	return cause
}

// formatUnresolved lista los canónicos sin resolver con su tipo, su causa y sus
// candidatos.
func formatUnresolved(t testing.TB, c *Context) (string, map[string]int) {
	t.Helper()
	var b strings.Builder
	b.WriteString("# resourceType\turl\tcause\tcandidates (package file)\n")
	byType := map[string]int{}
	for _, cf := range c.Conflicts() {
		if cf.Kind != KindCanonical || cf.Winner >= 0 {
			continue
		}
		byType[cf.ResourceType]++
		var raws [][]byte
		var cands []string
		for _, cd := range c.groups[key{cf.ResourceType, cf.Key}].cands {
			raws = append(raws, cd.res.Raw)
			cands = append(cands, cd.pkgID+" "+cd.res.File)
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\n", cf.ResourceType, cf.Key, unresolvedCause(t, cf, raws), strings.Join(cands, " | "))
	}
	return b.String(), byType
}

func TestRealUSCoreLockBuilds(t *testing.T) {
	set := realSet(t, usCoreLock)
	c, err := NewContext(set)
	if err != nil {
		t.Fatalf("NewContext(US Core 6.1.0): %v", err)
	}
	if got := c.Model().FHIRVersion(); got != "4.0.1" {
		t.Errorf("FHIR version %q", got)
	}
	// Por la API pública: ningún StructureDefinition ni SearchParameter queda sin
	// resolver, así que los tipos y los parámetros de búsqueda se pueden dar.
	for _, cf := range c.Conflicts() {
		if cf.Kind == KindCanonical && cf.Winner < 0 && (cf.ResourceType == typeStructureDefinition || cf.ResourceType == typeSearchParameter) {
			t.Errorf("%s %s is unresolved: %+v", cf.ResourceType, cf.Key, cf)
		}
	}
	if sps := c.SearchParameters("Patient"); len(sps) == 0 {
		t.Error("no search parameters for Patient")
	}
	if _, err := c.Resolve("StructureDefinition", "http://hl7.org/fhir/StructureDefinition/Account"); err != nil {
		t.Errorf("Account is not resolved: %v", err)
	}
	// El dorado: los canónicos sin resolver, por tipo y causa.
	got, byType := formatUnresolved(t, c)
	if want := map[string]int{"CodeSystem": 29, "ValueSet": 26, "ImplementationGuide": 3}; fmt.Sprint(byType) != fmt.Sprint(want) {
		t.Errorf("unresolved by type = %v, the plan (§5.3, Codex's simulation) says %v", byType, want)
	}
	path := filepath.Join("testdata", "golden", usCoreUnresolvedGolden)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (make golden)", err)
	}
	if got != string(want) {
		gl, wl := strings.Split(got, "\n"), strings.Split(string(want), "\n")
		for i := 0; i < len(gl) && i < len(wl); i++ {
			if gl[i] != wl[i] {
				t.Errorf("differs from %s at line %d:\n got %s\nwant %s\n(make golden, review the diff)", usCoreUnresolvedGolden, i+1, gl[i], wl[i])
				break
			}
		}
		if len(gl) != len(wl) {
			t.Errorf("%d lines, the golden has %d", len(gl), len(wl))
		}
	}
}
