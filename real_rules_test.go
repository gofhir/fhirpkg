package fhirpkg

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Plan 006, criterios 3, 4 y 5: la precedencia con los packages oficiales (make
// check-packages) y contra el oráculo independiente scripts/oracle_conflicts.py.
// Los valores esperados a mano salen de los JSON de los packages (cada caso cita
// el archivo) y de la regla de la ADR-003 §2, leídos con un script, no
// corriendo este código.

const (
	hl7SP     = "http://hl7.org/fhir/SearchParameter/"
	usCoreSP  = "http://hl7.org/fhir/us/core/SearchParameter/"
	carinSP   = "http://hl7.org/fhir/us/carin-bb/SearchParameter/"
	mcodeSP   = "http://hl7.org/fhir/us/mcode/SearchParameter/"
	usCoreTgz = "hl7.fhir.us.core-6.1.0.tgz"
	// usCoreLock es el lock de R4 y US Core 6.1.0 (plan 007): con él NewContext
	// construye, porque los equivalentes de hl7.fhir.r4.examples son una clase.
	usCoreLock = "r4-us-core-6.1.0.lock"
	r4Core     = "hl7.fhir.r4.core-4.0.1.tgz"
)

// realLockContext abre el lock de testdata con los packages oficiales y el
// Context con las selecciones.
func realLockContext(t testing.TB, lock string, sels ...Selection) *Context {
	t.Helper()
	set := realSet(t, lock)
	c, err := NewContext(set, WithSelection(sels))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// partialSet arma un Set con el núcleo y las guías dadas, sin lock real: la
// clausura de dependencias de mCODE no se puede fijar (dos versiones de
// terminology y de extensions, D2) y la de US Core con CARIN BB tampoco (dos
// versiones de US Core). Las guías dependen solo del núcleo. Es una construcción
// de prueba: lo que se lee es lo mismo que con un lock (scanTgz, mismas
// validaciones).
func partialSet(t testing.TB, coreFile string, igFiles ...string) *Set {
	t.Helper()
	dir := packagesDir(t)
	lock := Lock{Schema: 1}
	s := &Set{resources: map[string][]Resource{}}
	for i, f := range append([]string{coreFile}, igFiles...) {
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

func partialContext(t testing.TB, coreFile string, sels []Selection, igFiles ...string) *Context {
	t.Helper()
	c, err := NewContext(partialSet(t, coreFile, igFiles...), WithSelection(sels))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// tgzJSON lee un archivo JSON de package/ de un .tgz.
func tgzJSON(t testing.TB, tgz, file string) map[string]any {
	t.Helper()
	f, err := os.Open(filepath.Join(packagesDir(t), tgz))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == "package/"+file {
			var m map[string]any
			if err := json.NewDecoder(tr).Decode(&m); err != nil {
				t.Fatal(err)
			}
			return m
		}
	}
	t.Fatalf("%s is not in %s", file, tgz)
	return nil
}

// serverSelections son los pares (tipo, definition) de un CapabilityStatement
// del package, como los juntaría el núcleo.
func serverSelections(t testing.TB, tgz, csFile string) []Selection {
	t.Helper()
	cs := tgzJSON(t, tgz, csFile)
	var out []Selection
	rests, _ := cs["rest"].([]any)
	for _, rest := range rests {
		resources, _ := rest.(map[string]any)["resource"].([]any)
		for _, r := range resources {
			res := r.(map[string]any)
			params, _ := res["searchParam"].([]any)
			for _, p := range params {
				if d, ok := p.(map[string]any)["definition"].(string); ok {
					out = append(out, Selection{Type: res["type"].(string), URL: d, Source: cs["id"].(string)})
				}
			}
		}
	}
	return out
}

func conflictOrFail(t testing.TB, c *Context, typ, code string) Conflict {
	t.Helper()
	cf, ok := findConflict(c, typ, code)
	if !ok {
		t.Fatalf("no conflict for (%s, %s)", typ, code)
	}
	return cf
}

func winnerURL(cf Conflict) string {
	if cf.Winner < 0 {
		return ""
	}
	return cf.Candidates[cf.Winner].URL
}

func candidateURLs(cf Conflict) []string {
	var out []string
	for _, cd := range cf.Candidates {
		out = append(out, cd.URL)
	}
	slices.Sort(out)
	return out
}

func wantRule(t testing.TB, c *Context, typ, code, winner string, by Step, cands ...string) {
	t.Helper()
	cf := conflictOrFail(t, c, typ, code)
	slices.Sort(cands)
	if winnerURL(cf) != winner || cf.DecidedBy != by || !slices.Equal(candidateURLs(cf), cands) {
		t.Errorf("(%s, %s): winner %q by %q among %v; want %q by %q among %v", typ, code, winnerURL(cf), cf.DecidedBy, candidateURLs(cf), winner, by, cands)
	}
	if got := codeURL(c, typ, code); got != winner {
		t.Errorf("SearchParameters(%s) lists %s as %q, want %q", typ, code, got, winner)
	}
}

// Los conflictos del núcleo en las tres versiones (SearchParameter-*.json de
// hl7.fhir.r4.core 4.0.1, r4b.core 4.3.0 y r5.core 5.0.0).
func TestRealCoreRules(t *testing.T) {
	for _, rc := range realCases {
		t.Run(rc.lock, func(t *testing.T) {
			c := realLockContext(t, rc.lock)
			r4 := rc.lock == "r4.lock"
			// SearchParameter-example-reference.json (code subject, base Condition,
			// experimental true) contra Condition-subject.json (sin experimental).
			wantRule(t, c, "Condition", "subject", hl7SP+"Condition-subject", StepNotExperimental, hl7SP+"Condition-subject", hl7SP+"example-reference")
			// SearchParameter-example.json (code _id, base Resource, experimental
			// true) contra Resource-id.json: en cada tipo concreto.
			for _, typ := range []string{"Patient", "Bundle", "Observation"} {
				wantRule(t, c, typ, "_id", hl7SP+"Resource-id", StepNotExperimental, hl7SP+"Resource-id", hl7SP+"example")
			}
			// _text: DomainResource-text y Resource-text (R4B y R5): para los tipos que
			// derivan de DomainResource decide el nivel más cercano. 138 en R4B y 155
			// en R5; R4 no trae Resource-text.
			text, filter := 0, 0
			for _, cf := range c.Conflicts() {
				switch {
				case cf.Kind == KindSearchParameter && cf.Key == "_text":
					text++
					if winnerURL(cf) != hl7SP+"DomainResource-text" || cf.DecidedBy != StepClosestBase || !slices.Equal(candidateURLs(cf), []string{hl7SP + "DomainResource-text", hl7SP + "Resource-text"}) {
						t.Errorf("%s _text: %+v", cf.ResourceType, cf)
					}
				case cf.Kind == KindSearchParameter && cf.Key == "_filter":
					filter++
					// filter y Resource-filter, los dos del núcleo, ninguno experimental y los
					// dos con base Resource: ni el nivel ni el núcleo deciden.
					if cf.Winner != -1 || cf.DecidedBy != StepUnresolved || !slices.Equal(candidateURLs(cf), []string{hl7SP + "Resource-filter", hl7SP + "filter"}) {
						t.Errorf("%s _filter: %+v", cf.ResourceType, cf)
					}
				}
			}
			wantText, wantFilter := 0, 0
			switch rc.lock {
			case "r4b.lock":
				wantText, wantFilter = 138, 141
			case "r5.lock":
				wantText, wantFilter = 155, 158
			}
			if text != wantText || filter != wantFilter {
				t.Errorf("%d types with a _text conflict and %d with an unresolved _filter, want %d and %d", text, filter, wantText, wantFilter)
			}
			if r4 {
				if got := codeURL(c, "Patient", "_filter"); got != hl7SP+"filter" {
					t.Errorf("R4 Patient _filter = %q, want the only definition", got)
				}
			} else {
				if got := codeURL(c, "Patient", "_filter"); got != "" {
					t.Errorf("Patient _filter = %q, want none: it is unresolved", got)
				}
				if got := codeURL(c, "Patient", "_text"); got != hl7SP+"DomainResource-text" {
					t.Errorf("Patient _text = %q", got)
				}
				// Bundle no hereda de DomainResource: Resource-text es su única candidata.
				if got := codeURL(c, "Bundle", "_text"); got != hl7SP+"Resource-text" {
					t.Errorf("Bundle _text = %q", got)
				}
				if _, ok := findConflict(c, "Bundle", "_text"); ok {
					t.Error("Bundle _text is not a conflict")
				}
			}
			// Los perdedores siguen resolviéndose por URL (los composites resuelven
			// sus componentes por URL).
			for _, u := range []string{hl7SP + "example-reference", hl7SP + "example", hl7SP + "Resource-filter"} {
				if r4 && u == hl7SP+"Resource-filter" {
					continue
				}
				if _, err := c.Resolve("SearchParameter", u); err != nil {
					t.Errorf("Resolve(%s): %v", u, err)
				}
			}
			// Los conflictos del núcleo de R5 suman los dos «effective» de la guía de
			// extensiones (abajo).
			codes := map[string]bool{}
			for _, cf := range c.Conflicts() {
				if cf.Kind == KindSearchParameter {
					codes[cf.Key] = true
				}
			}
			wantCodes := map[string]bool{"_id": true, "subject": true}
			if !r4 {
				wantCodes["_filter"], wantCodes["_text"] = true, true
			}
			if rc.lock == "r5.lock" {
				wantCodes["effective"] = true
			}
			if len(codes) != len(wantCodes) {
				t.Errorf("conflict codes %v, want %v", codes, wantCodes)
			}
			for code := range wantCodes {
				if !codes[code] {
					t.Errorf("no conflict for the code %s", code)
				}
			}
		})
	}
}

// R5 con hl7.fhir.uv.extensions.r5 5.2.0: codesystem-extensions-CodeSystem-effective
// y valueset-extensions-ValueSet-effective (base CodeSystem y ValueSet, active,
// sin experimental) contra MetadataResource-effective del núcleo (sin
// experimental): mismo nivel, y el núcleo del lock le gana a la guía. Es el
// cambio de comportamiento de P1: searchindex las dejaba sin resolver.
func TestRealR5ExtensionsEffectiveIsDecidedByTheCore(t *testing.T) {
	c := realLockContext(t, "r5.lock")
	for typ, ext := range map[string]string{"CodeSystem": "codesystem-extensions-CodeSystem-effective", "ValueSet": "valueset-extensions-ValueSet-effective"} {
		wantRule(t, c, typ, "effective", hl7SP+"MetadataResource-effective", StepCore, hl7SP+"MetadataResource-effective", hl7SP+ext)
		cf := conflictOrFail(t, c, typ, "effective")
		if cf.Candidates[cf.Winner].Package != c.set.lock.Core {
			t.Errorf("%s effective: the winner is %s, want the core", typ, cf.Candidates[cf.Winner].Package)
		}
		// Con la selección de la extensión, gana ella.
		cs := realLockContext(t, "r5.lock", Selection{Type: typ, URL: hl7SP + ext, Source: "test"})
		wantRule(t, cs, typ, "effective", hl7SP+ext, StepSelected, hl7SP+"MetadataResource-effective", hl7SP+ext)
	}
}

// US Core 6.1.0 sobre R4, por su lock (testdata/r4-us-core-6.1.0.lock, plan 007: la
// clausura de dependencias incluye hl7.fhir.r4.examples por hl7.fhir.uv.sdc 3.0.0,
// que repite los canónicos del núcleo y solo difiere en la narrativa generada)
// (SearchParameter-us-core-*.json, base Observation y Patient, sin experimental),
// sin y con la selección de su CapabilityStatement de servidor
// (CapabilityStatement-us-core-server.json: 103 searchParam.definition).
func TestRealUSCore(t *testing.T) {
	t.Run("without a selection", func(t *testing.T) {
		c := realLockContext(t, usCoreLock)
		// us-core-observation-{patient,code,date,status} contra clinical-patient,
		// clinical-code, clinical-date y Observation-status del núcleo: los dos
		// incluyen Observation en su base, ninguno es experimental y están en el mismo
		// nivel; decide el núcleo del lock.
		for code, core := range map[string]string{"patient": "clinical-patient", "code": "clinical-code", "date": "clinical-date", "status": "Observation-status"} {
			wantRule(t, c, "Observation", code, hl7SP+core, StepCore, hl7SP+core, usCoreSP+"us-core-observation-"+code)
		}
		// us-core-patient-id (base Patient, active, sin experimental) contra Resource-id
		// y example (base Resource): la experimental pierde y decide el nivel más cercano.
		wantRule(t, c, "Patient", "_id", usCoreSP+"us-core-patient-id", StepClosestBase, hl7SP+"Resource-id", hl7SP+"example", usCoreSP+"us-core-patient-id")
		if len(c.Selections()) != 0 {
			t.Error("Selections without a selection")
		}
	})
	t.Run("with its server CapabilityStatement", func(t *testing.T) {
		pairs := serverSelections(t, usCoreTgz, "CapabilityStatement-us-core-server.json")
		if len(pairs) != 103 {
			t.Fatalf("%d definitions in the CapabilityStatement, want 103", len(pairs))
		}
		c := realLockContext(t, usCoreLock, pairs...)
		if len(c.Selections()) != 103 {
			t.Errorf("%d selection results", len(c.Selections()))
		}
		for _, r := range c.Selections() {
			if !r.Applied || r.Diagnostic != "" {
				t.Errorf("selection %+v", r)
			}
		}
		for _, sel := range pairs {
			found := ""
			for _, sp := range c.SearchParameters(sel.Type) {
				if sp.URL == sel.URL {
					found = sp.Code
				}
			}
			if found == "" {
				t.Errorf("%s: %s is not in SearchParameters", sel.Type, sel.URL)
				continue
			}
			if cf, ok := findConflict(c, sel.Type, found); ok && (cf.DecidedBy != StepSelected || winnerURL(cf) != sel.URL) {
				t.Errorf("%s %s: %+v", sel.Type, found, cf)
			}
		}
		for code, u := range map[string]string{"patient": "us-core-observation-patient", "code": "us-core-observation-code", "date": "us-core-observation-date", "status": "us-core-observation-status", "category": "us-core-observation-category"} {
			if got := codeURL(c, "Observation", code); got != usCoreSP+u {
				t.Errorf("Observation %s = %s, want %s", code, got, u)
			}
		}
		// El servidor declara (Patient, _id) → us-core-patient-id: la selección coincide con el nivel.
		wantRule(t, c, "Patient", "_id", usCoreSP+"us-core-patient-id", StepSelected, hl7SP+"Resource-id", hl7SP+"example", usCoreSP+"us-core-patient-id")
	})
	t.Run("(Patient, Resource-id) selected beats us-core-patient-id", func(t *testing.T) {
		c := realLockContext(t, usCoreLock, Selection{Type: "Patient", URL: hl7SP + "Resource-id", Source: "test"})
		wantRule(t, c, "Patient", "_id", hl7SP+"Resource-id", StepSelected, hl7SP+"Resource-id", hl7SP+"example", usCoreSP+"us-core-patient-id")
	})
}

// CARIN BB 2.0.0 (con US Core 3.1.1, su dependencia) y mCODE 4.0.0.
func TestRealCARINBBAndMCODE(t *testing.T) {
	t.Run("CARIN BB", func(t *testing.T) {
		pairs := serverSelections(t, "hl7.fhir.us.carin-bb-2.0.0.tgz", "CapabilityStatement-c4bb.json")
		c := realLockContext(t, "r4-carin-bb.lock", pairs...)
		for _, r := range c.Selections() {
			if !r.Applied {
				t.Errorf("selection %+v", r)
			}
		}
		for code, u := range map[string]string{"patient": "explanationofbenefit-patient", "identifier": "explanationofbenefit-identifier"} {
			if got := codeURL(c, "ExplanationOfBenefit", code); got != carinSP+u {
				t.Errorf("ExplanationOfBenefit %s = %s, want %s", code, got, u)
			}
		}
		// Los seis códigos que su CapabilityStatement no declara: la guía y el núcleo
		// en el mismo nivel, ninguno experimental; decide el núcleo.
		for _, k := range [][2]string{{"Coverage", "payor"}, {"ExplanationOfBenefit", "care-team"}, {"ExplanationOfBenefit", "coverage"}, {"ExplanationOfBenefit", "provider"}, {"PractitionerRole", "organization"}, {"PractitionerRole", "practitioner"}} {
			cf := conflictOrFail(t, c, k[0], k[1])
			if cf.DecidedBy != StepCore || cf.Candidates[cf.Winner].Package != c.set.lock.Core {
				t.Errorf("(%s, %s): %+v", k[0], k[1], cf)
			}
		}
	})
	t.Run("mCODE without US Core", func(t *testing.T) {
		c := partialContext(t, r4Core, nil, "hl7.fhir.us.mcode-4.0.0.tgz")
		// SearchParameter-Condition-code.json (base Condition, experimental true) contra
		// clinical-code (sin experimental).
		wantRule(t, c, "Condition", "code", hl7SP+"clinical-code", StepNotExperimental, hl7SP+"clinical-code", mcodeSP+"Condition-code")
	})
}

// El resultado no depende del orden de los packages del Set: se invierte y se
// compara el manifiesto efectivo completo (plan 006, criterio 5).
func TestRealPackageOrderDoesNotChangeTheRules(t *testing.T) {
	scenarios := map[string]func(t *testing.T) *Set{
		"carin-bb": func(t *testing.T) *Set { return realSet(t, "r4-carin-bb.lock") },
		"r4":       func(t *testing.T) *Set { return realSet(t, "r4.lock") },
		"r5":       func(t *testing.T) *Set { return realSet(t, "r5.lock") },
		"us-core":  func(t *testing.T) *Set { return partialSet(t, r4Core, usCoreTgz) },
		"all-igs": func(t *testing.T) *Set {
			return partialSet(t, r4Core, "hl7.fhir.us.core-6.1.0.tgz", "hl7.fhir.us.carin-bb-2.0.0.tgz", "hl7.fhir.us.mcode-4.0.0.tgz")
		},
	}
	for name, mk := range scenarios {
		t.Run(name, func(t *testing.T) {
			set := mk(t)
			c, err := NewContext(set)
			if err != nil {
				t.Fatal(err)
			}
			rev := *set
			rev.packages = slices.Clone(set.packages)
			slices.Reverse(rev.packages)
			c2, err := NewContext(&rev)
			if err != nil {
				t.Fatal(err)
			}
			a, b := fullSummary(c), fullSummary(c2)
			if a != b {
				t.Errorf("reversing the packages changes the effective manifest or the conflicts")
			}
			if len(a) < 1000 {
				t.Errorf("the summary is only %d bytes", len(a))
			}
		})
	}
}

// fullSummary es el manifiesto efectivo (tipo, code, url, versión, package) y los
// conflictos (tipo, code, paso, ganador, candidatos).
func fullSummary(c *Context) string {
	var b strings.Builder
	for _, typ := range c.types {
		for _, s := range c.SearchParameters(typ) {
			fmt.Fprintf(&b, "%s %s %s %s %s\n", typ, s.Code, s.URL, s.Version, s.Package)
		}
	}
	for _, cf := range c.Conflicts() {
		fmt.Fprintf(&b, "%s %s %s %s %d", cf.Kind, cf.ResourceType, cf.Key, cf.DecidedBy, cf.Winner)
		for _, cd := range cf.Candidates {
			fmt.Fprintf(&b, " %s|%s|%s", cd.Package, cd.URL, cd.File)
		}
		fmt.Fprintf(&b, " %+v\n", cf.Trace)
	}
	return b.String()
}

type oracleResult struct {
	Manifest  [][4]string `json:"manifest"`
	Conflicts []struct {
		Type       string   `json:"type"`
		Code       string   `json:"code"`
		Candidates []string `json:"candidates"`
		Winner     string   `json:"winner"`
		By         string   `json:"by"`
	} `json:"conflicts"`
	Selections []struct {
		Type    string `json:"type"`
		URL     string `json:"url"`
		Source  string `json:"source"`
		Applied bool   `json:"applied"`
		Diag    string `json:"diag"`
	} `json:"selections"`
	// Canonicals: cada canónico con más de un candidato (plan 007).
	Canonicals []struct {
		Type       string   `json:"type"`
		URL        string   `json:"url"`
		Candidates []string `json:"candidates"`
		Winner     string   `json:"winner"`
		By         string   `json:"by"`
	} `json:"canonicals"`
}

// diagKind clasifica un diagnóstico de Selections() con las claves del oráculo.
func diagKind(d string) string {
	switch {
	case d == "":
		return ""
	case strings.Contains(d, "is not a url"):
		return "invalid"
	case strings.Contains(d, "not found"):
		return "notfound"
	case strings.Contains(d, "version is ambiguous"):
		return "ambiguous"
	case strings.Contains(d, "canonical is unresolved"):
		return "unresolved"
	case strings.Contains(d, "not a concrete resource type"):
		return "not-concrete"
	case strings.Contains(d, "does not apply"):
		return "does-not-apply"
	case strings.Contains(d, "another version of the same"):
		return "contradictory"
	case strings.Contains(d, "selected for the same code"):
		return "same-code"
	}
	return "?" + d
}

// compareWithOracle corre el oráculo sobre los .tgz del Set y compara todo.
func compareWithOracle(t *testing.T, c *Context, sels []Selection) {
	t.Helper()
	compareWithOracleIn(t, c, sels, packagesDir(t))
}

// compareWithOracleIn lo hace con los .tgz de dir.
func compareWithOracleIn(t *testing.T, c *Context, sels []Selection, dir string) {
	t.Helper()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	args := []string{"-I", filepath.Join("scripts", "oracle_conflicts.py"), "--fhir-version", c.set.lock.FHIRVersion, "--core", c.set.lock.Core, "--canonicals"}
	if len(sels) > 0 {
		f := filepath.Join(t.TempDir(), "selections.json")
		b, _ := json.Marshal(sels)
		if err := os.WriteFile(f, b, 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--select", f)
	}
	for _, p := range c.set.packages {
		name, version, _ := strings.Cut(p.ID, "#")
		args = append(args, filepath.Join(dir, PackageFile(name, version)))
	}
	out, err := exec.CommandContext(t.Context(), py, args...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("oracle_conflicts.py: %v: %s", err, ee.Stderr)
		}
		t.Fatalf("oracle_conflicts.py: %v", err)
	}
	var o oracleResult
	if err := json.Unmarshal(out, &o); err != nil {
		t.Fatal(err)
	}
	// Manifiesto efectivo, en orden.
	var got [][4]string
	for _, typ := range c.types {
		for _, s := range c.SearchParameters(typ) {
			got = append(got, [4]string{typ, s.Code, s.URL, s.Version})
		}
	}
	if len(got) != len(o.Manifest) {
		t.Errorf("the manifest has %d entries, the oracle has %d", len(got), len(o.Manifest))
	}
	for i := 0; i < min(len(got), len(o.Manifest)); i++ {
		if got[i] != o.Manifest[i] {
			t.Errorf("manifest[%d] = %v, the oracle says %v", i, got[i], o.Manifest[i])
			break
		}
	}
	// Conflictos de SearchParameter.
	var cfs []Conflict
	for _, cf := range c.Conflicts() {
		if cf.Kind == KindSearchParameter {
			cfs = append(cfs, cf)
		}
	}
	if len(cfs) != len(o.Conflicts) {
		t.Errorf("%d conflicts, the oracle has %d", len(cfs), len(o.Conflicts))
	}
	for i := 0; i < min(len(cfs), len(o.Conflicts)); i++ {
		cf, oc := cfs[i], o.Conflicts[i]
		var cands []string
		w := ""
		for j, cd := range cf.Candidates {
			s := cd.Package + "|" + cd.URL + "|" + cd.File
			cands = append(cands, s)
			if j == cf.Winner {
				w = s
			}
		}
		slices.Sort(cands)
		if cf.ResourceType != oc.Type || cf.Key != oc.Code || w != oc.Winner || string(cf.DecidedBy) != oc.By || !slices.Equal(cands, oc.Candidates) {
			t.Errorf("conflict %d: (%s, %s) winner %q by %q among %v; the oracle says (%s, %s) winner %q by %q among %v",
				i, cf.ResourceType, cf.Key, w, cf.DecidedBy, cands, oc.Type, oc.Code, oc.Winner, oc.By, oc.Candidates)
			break
		}
	}
	// Selecciones.
	rs := c.Selections()
	if len(rs) != len(o.Selections) {
		t.Fatalf("%d selection results, the oracle has %d", len(rs), len(o.Selections))
	}
	for i, r := range rs {
		osel := o.Selections[i]
		if r.Type != osel.Type || r.URL != osel.URL || r.Source != osel.Source || r.Applied != osel.Applied || diagKind(r.Diagnostic) != osel.Diag {
			t.Errorf("selection %d: %+v (%s), the oracle says %+v", i, r, diagKind(r.Diagnostic), osel)
		}
	}
	compareCanonicals(t, c, o)
	t.Logf("%d manifest entries, %d conflicts, %d selections, %d canonicals", len(got), len(cfs), len(rs), len(o.Canonicals))
}

// compareCanonicals compara los canónicos con más de un candidato (plan 007): con
// las clases de equivalencia, el representante y el paso que decidió.
func compareCanonicals(t *testing.T, c *Context, o oracleResult) {
	t.Helper()
	var cfs []Conflict
	for _, cf := range c.Conflicts() {
		if cf.Kind == KindCanonical {
			cfs = append(cfs, cf)
		}
	}
	if len(cfs) != len(o.Canonicals) {
		t.Errorf("%d canonical conflicts, the oracle has %d", len(cfs), len(o.Canonicals))
	}
	for i := 0; i < min(len(cfs), len(o.Canonicals)); i++ {
		cf, oc := cfs[i], o.Canonicals[i]
		var cands []string
		w := ""
		for j, cd := range cf.Candidates {
			s := cd.Package + "|" + cd.File
			cands = append(cands, s)
			if j == cf.Winner {
				w = s
			}
		}
		slices.Sort(cands)
		if cf.ResourceType != oc.Type || cf.Key != oc.URL || w != oc.Winner || string(cf.DecidedBy) != oc.By || !slices.Equal(cands, oc.Candidates) {
			t.Errorf("canonical %d: (%s, %s) winner %q by %q among %v; the oracle says (%s, %s) winner %q by %q among %v",
				i, cf.ResourceType, cf.Key, w, cf.DecidedBy, cands, oc.Type, oc.URL, oc.Winner, oc.By, oc.Candidates)
			break
		}
	}
}

// TestConflictsMatchIndependentOracle exige que Conflicts, SearchParameters y
// Selections coincidan con el oráculo independiente en el núcleo de las tres
// versiones, en las IG del criterio 3 y con las selecciones del CapabilityStatement
// de US Core y de CARIN BB.
func TestConflictsMatchIndependentOracle(t *testing.T) {
	for _, rc := range realCases {
		t.Run(rc.lock, func(t *testing.T) { compareWithOracle(t, realLockContext(t, rc.lock), nil) })
	}
	t.Run("R4 + US Core", func(t *testing.T) { compareWithOracle(t, realLockContext(t, usCoreLock), nil) })
	t.Run("R4 + US Core with its server CapabilityStatement", func(t *testing.T) {
		pairs := serverSelections(t, usCoreTgz, "CapabilityStatement-us-core-server.json")
		compareWithOracle(t, realLockContext(t, usCoreLock, pairs...), pairs)
	})
	t.Run("R4 + US Core with a selection that beats the guide", func(t *testing.T) {
		sels := []Selection{{Type: "Patient", URL: hl7SP + "Resource-id", Source: "x"}, {Type: "Observation", URL: "http://example.org/nope", Source: "y"}}
		compareWithOracle(t, realLockContext(t, usCoreLock, sels...), sels)
	})
	t.Run("R4 + CARIN BB with its CapabilityStatement", func(t *testing.T) {
		pairs := serverSelections(t, "hl7.fhir.us.carin-bb-2.0.0.tgz", "CapabilityStatement-c4bb.json")
		compareWithOracle(t, realLockContext(t, "r4-carin-bb.lock", pairs...), pairs)
	})
	t.Run("R4 + CARIN BB + US Core 3.1.1 with both CapabilityStatements", func(t *testing.T) {
		pairs := append(serverSelections(t, "hl7.fhir.us.carin-bb-2.0.0.tgz", "CapabilityStatement-c4bb.json"),
			serverSelections(t, "hl7.fhir.us.core-3.1.1.tgz", "CapabilityStatement-us-core-server.json")...)
		compareWithOracle(t, realLockContext(t, "r4-carin-bb.lock", pairs...), pairs)
	})
	t.Run("R4 + mCODE", func(t *testing.T) {
		compareWithOracle(t, partialContext(t, r4Core, nil, "hl7.fhir.us.mcode-4.0.0.tgz"), nil)
	})
	t.Run("R4 + US Core + CARIN BB + mCODE with the selections of the three", func(t *testing.T) {
		sels := append(serverSelections(t, usCoreTgz, "CapabilityStatement-us-core-server.json"),
			serverSelections(t, "hl7.fhir.us.carin-bb-2.0.0.tgz", "CapabilityStatement-c4bb.json")...)
		files := []string{"hl7.fhir.us.core-6.1.0.tgz", "hl7.fhir.us.carin-bb-2.0.0.tgz", "hl7.fhir.us.mcode-4.0.0.tgz"}
		compareWithOracle(t, partialContext(t, r4Core, sels, files...), sels)
	})
}
