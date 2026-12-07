package fhirpkg

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// El manifiesto efectivo (plan 006, criterio 7): para cada escenario, las filas
// (tipo, code, URL, versión) de SearchParameters de cada tipo, y los conflictos
// de SearchParameter. TestWriteEffectiveManifest lo escribe en MANIFEST_OUT
// (una carpeta) y scripts/manifest_diff.py compara dos corridas, la del commit
// anterior y la de ahora. Solo usa lo que existía antes del plan 006, para
// correr igual en las dos copias del código; los locks y los packages salen de
// MANIFEST_LOCKS (por defecto testdata) y FHIRPKG_PACKAGES. Se omite sin
// MANIFEST_OUT.

type mfScenario struct {
	name string
	lock string   // un lock de MANIFEST_LOCKS, o
	core string   // un núcleo y guías sin lock (la clausura de dependencias de
	igs  []string // estas guías no se puede fijar o no es construible)
}

var mfScenarios = []mfScenario{
	{name: "r4", lock: "r4.lock"},
	{name: "r4b", lock: "r4b.lock"},
	{name: "r5", lock: "r5.lock"},
	{name: "r4-carin-bb", lock: "r4-carin-bb.lock"},
	{name: "r4-us-core-6.1.0-lock", lock: "r4-us-core-6.1.0.lock"}, // plan 007: no construía antes
	{name: "r4-us-core-6.1.0", core: "hl7.fhir.r4.core-4.0.1.tgz", igs: []string{"hl7.fhir.us.core-6.1.0.tgz"}},
	{name: "r4-mcode-4.0.0", core: "hl7.fhir.r4.core-4.0.1.tgz", igs: []string{"hl7.fhir.us.mcode-4.0.0.tgz"}},
	{name: "r4-us-core-carin-mcode", core: "hl7.fhir.r4.core-4.0.1.tgz", igs: []string{"hl7.fhir.us.core-6.1.0.tgz", "hl7.fhir.us.carin-bb-2.0.0.tgz", "hl7.fhir.us.mcode-4.0.0.tgz"}},
}

// mfOpenSet abre el Set del escenario: con su lock, o armado de los .tgz.
func mfOpenSet(t *testing.T, sc mfScenario) *Set {
	t.Helper()
	dir := packagesDir(t)
	if sc.lock != "" {
		locks := os.Getenv("MANIFEST_LOCKS")
		if locks == "" {
			locks = "testdata"
		}
		l, err := ReadLockFile(filepath.Join(locks, sc.lock))
		if err != nil {
			t.Fatal(err)
		}
		set, err := Open(l, dir)
		if err != nil {
			t.Fatal(err)
		}
		return set
	}
	lock := Lock{Schema: 1}
	s := &Set{resources: map[string][]Resource{}}
	for i, f := range append([]string{sc.core}, sc.igs...) {
		data, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		ct, err := scanTgz(data, DefaultLimits, true)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		lp := LockedPackage{Name: ct.manifest.Name, Version: ct.manifest.Version, SHA256: hex.EncodeToString(sum[:]), FHIRVersions: ct.manifest.FHIRVersions, LegacyVersionList: ct.manifest.LegacyVersionList}
		if i == 0 {
			lock.Core, lock.FHIRVersion = lp.ID(), ct.manifest.FHIRVersions[0]
		} else {
			lp.Dependencies = []string{lock.Core}
		}
		lock.Packages = append(lock.Packages, lp)
		lock.Order = append(lock.Order, lp.ID())
		s.packages = append(s.packages, Package{ID: lp.ID(), Manifest: ct.manifest, SHA256: lp.SHA256})
		s.resources[lp.ID()] = ct.resources
	}
	s.lock = lock
	return s
}

// mfRows escribe el manifiesto efectivo de un Context: por tipo y, dentro del
// tipo, en el orden de SearchParameters (un cambio de orden también es un cambio).
func mfRows(c *Context) []string {
	var rows []string
	for _, typ := range c.types {
		for _, s := range c.SearchParameters(typ) {
			rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s\t%s", typ, s.Code, s.URL, s.Version, s.Package))
		}
	}
	return rows
}

func TestWriteEffectiveManifest(t *testing.T) {
	out := os.Getenv("MANIFEST_OUT")
	if out == "" {
		t.Skip("MANIFEST_OUT is not set (scripts/manifest_diff.py)")
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sc := range mfScenarios {
		c, err := NewContext(mfOpenSet(t, sc))
		if err != nil {
			t.Fatalf("%s: %v", sc.name, err)
		}
		body := strings.Join(mfRows(c), "\n") + "\n"
		if err := os.WriteFile(filepath.Join(out, sc.name+".tsv"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
