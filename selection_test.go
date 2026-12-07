package fhirpkg

import (
	"slices"
	"strings"
	"testing"
)

// Plan 006, criterio 2: la selección del llamador. Fixtures SINTÉTICOS en las
// tres versiones (baserules_test.go). El contrato de la selección, la de una
// versión y la de un canónico sin resolver, está escrito en el plan §2 (P1 y
// P3), y las fuentes de la regla de fondo, en la ADR-003 §2: la especificación
// no define qué hacer con dos SearchParameter del mismo code para un tipo; quien
// elige es el servidor, con CapabilityStatement.rest.resource.searchParam.definition
// (R4, R4B y R5).

func sel(typ, url string) Selection { return Selection{Type: typ, URL: url, Source: typ + " " + url} }

func selOpt(sels ...Selection) []ContextOption { return []ContextOption{WithSelection(sels)} }

// resultFor busca el resultado de una selección por tipo y URL.
func resultFor(t testing.TB, c *Context, typ, url string) SelectionResult {
	t.Helper()
	for _, r := range c.Selections() {
		if r.Type == typ && r.URL == url {
			return r
		}
	}
	t.Fatalf("no result for the selection (%s, %s) in %+v", typ, url, c.Selections())
	return SelectionResult{}
}

type selCase struct {
	name   string
	specs  []spSpec
	sels   []Selection // con los id; se completan con spBase
	winner string
	by     Step
	cands  []string
}

func TestSelectionBeatsTheOtherRules(t *testing.T) {
	u := func(id string) string { return spBase + id }
	cases := []selCase{
		{name: "over not-experimental", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bPatient, true, "")}, sels: []Selection{sel("Patient", u("b"))}, winner: "b", by: StepSelected, cands: []string{"a", "b"}},
		{name: "over closest-base", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bRes, nil, "")}, sels: []Selection{sel("Patient", u("b"))}, winner: "b", by: StepSelected, cands: []string{"a", "b"}},
		{name: "over the core step", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bPatient, nil, "a")}, sels: []Selection{sel("Patient", u("b"))}, winner: "b", by: StepSelected, cands: []string{"a", "b"}},
		{name: "over unresolved", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bPatient, nil, "")}, sels: []Selection{sel("Patient", u("a"))}, winner: "a", by: StepSelected, cands: []string{"a", "b"}},
		{name: "applies in one base of an SD with several", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", []string{"Observation", "Patient"}, nil, "")}, sels: []Selection{sel("Patient", u("b"))}, winner: "b", by: StepSelected, cands: []string{"a", "b"}},
		{name: "applies to an inherited SD", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bRes, nil, "")}, sels: []Selection{sel("Patient", u("b"))}, winner: "b", by: StepSelected, cands: []string{"a", "b"}},
		{name: "of another type does not decide this one", specs: []spSpec{spx("a", []string{"Patient", "Observation"}, nil, ""), spx("b", []string{"Patient", "Observation"}, true, "")}, sels: []Selection{sel("Observation", u("b"))}, winner: "a", by: StepNotExperimental, cands: []string{"a", "b"}},
		{name: "the same selection twice is one choice", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bPatient, nil, "")},
			sels: []Selection{{Type: "Patient", URL: u("a"), Source: "cs1"}, {Type: "Patient", URL: u("a"), Source: "cs2"}}, winner: "a", by: StepSelected, cands: []string{"a", "b"}},
		{name: "of an invalid URL is ignored", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bPatient, true, "")}, sels: []Selection{sel("Patient", u("nope"))}, winner: "a", by: StepNotExperimental, cands: []string{"a", "b"}},
		{name: "of a type the SD does not apply to is ignored", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bPatient, true, ""), {id: "c", code: "y", bases: []string{"Observation"}}},
			sels: []Selection{sel("Patient", u("c"))}, winner: "a", by: StepNotExperimental, cands: []string{"a", "b"}},
	}
	for _, v := range fxVersions {
		for _, va := range fxVariants {
			for _, tc := range cases {
				t.Run(v.name+"/"+va.name+"/"+tc.name, func(t *testing.T) {
					// Las URL de las selecciones siguen el renombrado de la variante.
					sels := slices.Clone(tc.sels)
					for i := range sels {
						if id, ok := strings.CutPrefix(sels[i].URL, spBase); ok {
							sels[i].URL = spBase + va.rename(id)
						}
					}
					c := fxBuild(t, v.ver, va, selOpt(sels...), tc.specs)
					cf, ok := findConflict(c, "Patient", "x")
					if !ok {
						t.Fatalf("no conflict for (Patient, x)")
					}
					gotWinner := ""
					if cf.Winner >= 0 {
						gotWinner = idOf(va, cf.Candidates[cf.Winner].URL)
					}
					if gotWinner != tc.winner || cf.DecidedBy != tc.by {
						t.Errorf("winner %q by %q, want %q by %q (trace %+v)", gotWinner, cf.DecidedBy, tc.winner, tc.by, cf.Trace)
					}
					if tc.by == StepSelected && !slices.Equal(cf.Trace, []StepTrace{{Step: StepSelected, In: len(tc.cands), Out: 1}}) {
						t.Errorf("trace %+v", cf.Trace)
					}
					if got := codeURL(c, "Patient", "x"); got != urlOf(va, tc.winner) {
						t.Errorf("SearchParameters(Patient) lists x as %q, want %s", got, tc.winner)
					}
				})
			}
		}
	}
}

// Una selección sobre un código con una sola candidata no es un conflicto.
func TestSelectionOfTheOnlyCandidateIsNotAConflict(t *testing.T) {
	for _, v := range fxVersions {
		t.Run(v.name, func(t *testing.T) {
			c := fxBuild(t, v.ver, fxVariants[0], selOpt(sel("Patient", spBase+"a")), []spSpec{spx("a", bPatient, nil, "")})
			if _, ok := findConflict(c, "Patient", "x"); ok {
				t.Error("one candidate is not a conflict, with or without a selection")
			}
			if r := resultFor(t, c, "Patient", spBase+"a"); !r.Applied || r.Diagnostic != "" {
				t.Errorf("%+v", r)
			}
		})
	}
}

func TestSelectionDiagnostics(t *testing.T) {
	u := func(id string) string { return spBase + id }
	specs := []spSpec{
		spx("a", bPatient, nil, ""), spx("b", bPatient, true, ""),
		{id: "c", code: "y", bases: []string{"Observation"}},
		{id: "v", code: "x", bases: bPatient, in: "a", extra: []any{"version", "2.0"}},
	}
	cases := []struct {
		name string
		sel  Selection
		want string // subcadena del diagnóstico; "" si se aplica
	}{
		{"a URL that does not exist", sel("Patient", u("nope")), "search parameter not found"},
		{"a version that does not match", sel("Patient", u("v")+"|9.9"), "search parameter not found"},
		{"a DomainResource is an abstract type", sel("DomainResource", u("a")), "not a concrete resource type of FHIR"},
		{"Resource is an abstract type", sel("Resource", u("a")), "not a concrete resource type of FHIR"},
		{"a type that does not exist", sel("Nope", u("a")), "not a concrete resource type of FHIR"},
		{"an SD that applies to another type", sel("Patient", u("c")), "does not apply to Patient (base Observation)"},
		{"a canonical that is not a url", Selection{Type: "Patient", URL: "|1", Source: "s"}, "is not a url"},
		{"a fragment is not a selection", Selection{Type: "Patient", URL: u("a") + "#x", Source: "s"}, "is not a url"},
		{"an empty URL", Selection{Type: "Patient", URL: "", Source: "s"}, "is not a url"},
		{"a valid one", sel("Patient", u("a")), ""},
		{"a valid one with its version", sel("Patient", u("v")+"|2.0"), ""},
	}
	for _, v := range fxVersions {
		for _, tc := range cases {
			t.Run(v.name+"/"+tc.name, func(t *testing.T) {
				c, err := fxTry(t, v.ver, fxVariants[0], selOpt(tc.sel), specs)
				if err != nil {
					t.Fatalf("an invalid selection must not fail NewContext: %v", err)
				}
				rs := c.Selections()
				if len(rs) != 1 || rs[0].Selection != tc.sel {
					t.Fatalf("Selections = %+v", rs)
				}
				if tc.want == "" {
					if !rs[0].Applied || rs[0].Diagnostic != "" {
						t.Errorf("%+v, want it applied", rs[0])
					}
					return
				}
				if rs[0].Applied || !strings.Contains(rs[0].Diagnostic, tc.want) {
					t.Errorf("%+v, want a diagnostic with %q", rs[0], tc.want)
				}
			})
		}
	}
}

// Dos selecciones distintas para el mismo (tipo, code): ninguna se aplica, cada
// diagnóstico nombra la fuente de la otra y el código queda sin resolver.
func TestTwoDifferentSelectionsLeaveTheCodeUnresolved(t *testing.T) {
	for _, v := range fxVersions {
		t.Run(v.name, func(t *testing.T) {
			c := fxBuild(t, v.ver, fxVariants[0],
				selOpt(Selection{Type: "Patient", URL: spBase + "a", Source: "cs-one"}, Selection{Type: "Patient", URL: spBase + "b", Source: "cs-two"}),
				[]spSpec{spx("a", bPatient, nil, ""), spx("b", bPatient, true, "")})
			ra, rb := resultFor(t, c, "Patient", spBase+"a"), resultFor(t, c, "Patient", spBase+"b")
			for _, tc := range []struct {
				r     SelectionResult
				other string
			}{{ra, "cs-two"}, {rb, "cs-one"}} {
				if tc.r.Applied || !strings.Contains(tc.r.Diagnostic, "another search parameter is selected for the same code") || !strings.Contains(tc.r.Diagnostic, tc.other) {
					t.Errorf("%+v", tc.r)
				}
			}
			cf, ok := findConflict(c, "Patient", "x")
			if !ok || cf.Winner != -1 || cf.DecidedBy != StepUnresolved {
				t.Errorf("%+v", cf)
			}
			if got := codeURL(c, "Patient", "x"); got != "" {
				t.Errorf("Patient lists x (%s)", got)
			}
		})
	}
}

// Una selección con |versión puede elegir la versión que perdió la cascada de su
// canónico (ADR-003 §1); entra como candidata con su propio code y su propia base.
func TestSelectionWithAVersion(t *testing.T) {
	const u = spBase + "u"
	// El núcleo trae la versión 1 (active) y la IG a, la 2 (draft): la cascada
	// elige la 1 (el estado decide antes que la versión).
	mk := func(codeOfV2 string, basesOfV2 []string) []spSpec {
		return []spSpec{
			{id: "u", code: "x", bases: bPatient, extra: []any{"version", "1", "status", "active"}},
			{id: "u", code: codeOfV2, bases: basesOfV2, in: "a", extra: []any{"version", "2", "status", "draft"}},
			spx("r", bPatient, nil, ""),
		}
	}
	for _, v := range fxVersions {
		t.Run(v.name+"/the version that lost the cascade wins by selection", func(t *testing.T) {
			c := fxBuild(t, v.ver, fxVariants[0], selOpt(sel("Patient", u+"|2")), mk("x", bPatient))
			cf, _ := findConflict(c, "Patient", "x")
			if cf.Winner < 0 || cf.DecidedBy != StepSelected || cf.Candidates[cf.Winner].Package != "a#1.0.0" || cf.Candidates[cf.Winner].Version != "2" {
				t.Errorf("%+v", cf)
			}
			if len(cf.Candidates) != 2 {
				t.Errorf("the URL counts once: %+v", cf.Candidates)
			}
			var got SearchParameter
			for _, s := range c.SearchParameters("Patient") {
				if s.Code == "x" {
					got = s
				}
			}
			if got.Version != "2" || got.Package != "a#1.0.0" {
				t.Errorf("SearchParameters(Patient) lists %+v", got)
			}
			// Resolve sigue dando el ganador de la cascada.
			if r, err := c.Resolve("SearchParameter", u); err != nil || r.Package != "core#"+v.ver {
				t.Errorf("Resolve(u) = %q, %v", r.Package, err)
			}
			if r := resultFor(t, c, "Patient", u+"|2"); !r.Applied {
				t.Errorf("%+v", r)
			}
		})
		t.Run(v.name+"/without a version the cascade winner is the selection", func(t *testing.T) {
			c := fxBuild(t, v.ver, fxVariants[0], selOpt(sel("Patient", u)), mk("x", bPatient))
			cf, _ := findConflict(c, "Patient", "x")
			if cf.Winner < 0 || cf.DecidedBy != StepSelected || cf.Candidates[cf.Winner].Version != "1" {
				t.Errorf("%+v", cf)
			}
		})
		t.Run(v.name+"/with its own code", func(t *testing.T) {
			// La versión 2 declara otro code: entra en (Patient, y), y (Patient, x)
			// sigue con la versión 1 de la cascada contra r, del mismo nivel y del
			// núcleo los dos: sin resolver.
			c := fxBuild(t, v.ver, fxVariants[0], selOpt(sel("Patient", u+"|2")), mk("y", bPatient))
			versions := map[string]string{}
			for _, s := range c.SearchParameters("Patient") {
				if s.URL == u {
					versions[s.Code] = s.Version
				}
			}
			if versions["y"] != "2" || versions["x"] != "" {
				t.Errorf("the selected version enters with its own code: %v", versions)
			}
			if cf, ok := findConflict(c, "Patient", "x"); !ok || cf.DecidedBy != StepUnresolved {
				t.Errorf("(Patient, x): %+v", cf)
			}
		})
		t.Run(v.name+"/a version whose base does not apply", func(t *testing.T) {
			c := fxBuild(t, v.ver, fxVariants[0], selOpt(sel("Patient", u+"|2")), mk("x", []string{"Observation"}))
			r := resultFor(t, c, "Patient", u+"|2")
			if r.Applied || !strings.Contains(r.Diagnostic, "does not apply to Patient (base Observation)") {
				t.Errorf("%+v", r)
			}
			if cf, _ := findConflict(c, "Patient", "x"); cf.DecidedBy == StepSelected {
				t.Errorf("an invalid selection decided: %+v", cf)
			}
		})
		t.Run(v.name+"/a version that does not exist", func(t *testing.T) {
			c := fxBuild(t, v.ver, fxVariants[0], selOpt(sel("Patient", u+"|3")), mk("x", bPatient))
			if r := resultFor(t, c, "Patient", u+"|3"); r.Applied || !strings.Contains(r.Diagnostic, "not found") {
				t.Errorf("%+v", r)
			}
		})
		t.Run(v.name+"/two versions of the same URL selected for the same type: neither applies", func(t *testing.T) {
			c := fxBuild(t, v.ver, fxVariants[0],
				selOpt(Selection{Type: "Patient", URL: u + "|1", Source: "cs-one"}, Selection{Type: "Patient", URL: u + "|2", Source: "cs-two"}),
				mk("x", bPatient))
			for url, other := range map[string]string{u + "|1": "cs-two", u + "|2": "cs-one"} {
				r := resultFor(t, c, "Patient", url)
				if r.Applied || !strings.Contains(r.Diagnostic, "another version of the same search parameter") || !strings.Contains(r.Diagnostic, other) {
					t.Errorf("%+v", r)
				}
			}
			if cf, _ := findConflict(c, "Patient", "x"); cf.DecidedBy == StepSelected {
				t.Errorf("a contradictory selection decided: %+v", cf)
			}
		})
		t.Run(v.name+"/the same version twice is one selection", func(t *testing.T) {
			c := fxBuild(t, v.ver, fxVariants[0],
				selOpt(Selection{Type: "Patient", URL: u + "|2", Source: "cs-one"}, Selection{Type: "Patient", URL: u + "|2", Source: "cs-two"}),
				mk("x", bPatient))
			cf, _ := findConflict(c, "Patient", "x")
			if cf.DecidedBy != StepSelected || cf.Candidates[cf.Winner].Version != "2" {
				t.Errorf("%+v", cf)
			}
		})
	}
}

// Un canónico sin resolver y la selección (plan 006, P1, «Selección contra
// bloqueo»).
func TestSelectionAgainstAnUnresolvedCanonical(t *testing.T) {
	const u = spBase + "dup"
	// Versiones 1 y 2 que no se pueden comparar (versionAlgorithm es una
	// expresión) y todo lo demás igual: la cascada no decide.
	dup := func(version string) string {
		return sp("dup", "x", bPatient, "url", u, "version", version, "versionAlgorithmString", "this")
	}
	same := func(version string) map[string][]string {
		// Contenido distinto en b: dos idénticos serían equivalentes (plan 007).
		return map[string][]string{"a": {dup(version)}, "b": {strings.Replace(dup(version), `"code":"x"`, `"code":"x","description":"b"`, 1)}}
	}
	diff := map[string][]string{"a": {dup("1")}, "b": {dup("2")}}
	rival := []spSpec{spx("r", bPatient, nil, "")}
	for _, v := range fxVersions {
		t.Run(v.name, func(t *testing.T) {
			build := func(raw map[string][]string, sels ...Selection) *Context {
				c, err := fxAssemble(t, v.ver, fxVariants[0], selOpt(sels...), rival, raw)
				if err != nil {
					t.Fatal(err)
				}
				if cf := conflictFor(t, c, KindCanonical, "SearchParameter", u); cf.Winner != -1 {
					t.Fatalf("the canonical is resolved: %+v", cf)
				}
				return c
			}
			// Sin selección, el par queda bloqueado.
			c := build(diff)
			if cf, ok := findConflict(c, "Patient", "x"); !ok || cf.Winner != -1 || cf.DecidedBy != StepUnresolved || len(cf.Candidates) != 3 {
				t.Errorf("without a selection: %+v", cf)
			}
			// Otra URL elegida gana aunque el par esté bloqueado, y el canónico sin
			// resolver pierde y queda en los candidatos.
			c = build(diff, sel("Patient", spBase+"r"))
			cf, _ := findConflict(c, "Patient", "x")
			if cf.DecidedBy != StepSelected || cf.Winner < 0 || cf.Candidates[cf.Winner].URL != spBase+"r" || len(cf.Candidates) != 3 {
				t.Errorf("selecting another URL: %+v", cf)
			}
			if got := codeURL(c, "Patient", "x"); got != spBase+"r" {
				t.Errorf("Patient x = %q", got)
			}
			// El mismo canónico sin versión no se aplica y el par sigue bloqueado.
			c = build(diff, sel("Patient", u))
			r := resultFor(t, c, "Patient", u)
			if r.Applied || !strings.Contains(r.Diagnostic, "the selected canonical is unresolved") {
				t.Errorf("%+v", r)
			}
			if cf, _ := findConflict(c, "Patient", "x"); cf.Winner != -1 || cf.DecidedBy != StepUnresolved {
				t.Errorf("the pair stays blocked: %+v", cf)
			}
			// Con |versión única elige a ese candidato.
			c = build(diff, sel("Patient", u+"|2"))
			cf, _ = findConflict(c, "Patient", "x")
			if r := resultFor(t, c, "Patient", u+"|2"); !r.Applied {
				t.Errorf("%+v", r)
			}
			if cf.DecidedBy != StepSelected || cf.Winner < 0 || cf.Candidates[cf.Winner].Package != "b#1.0.0" || len(cf.Candidates) != 3 {
				t.Errorf("selecting a unique version: %+v", cf)
			}
			// Con |versión que dos packages declaran: ambigua, no se aplica, y el
			// bloqueo se mantiene.
			c = build(same("1"), sel("Patient", u+"|1"))
			r = resultFor(t, c, "Patient", u+"|1")
			if r.Applied || !strings.Contains(r.Diagnostic, "the selected version is ambiguous") {
				t.Errorf("%+v", r)
			}
			if cf, _ := findConflict(c, "Patient", "x"); cf.Winner != -1 || cf.DecidedBy != StepUnresolved {
				t.Errorf("the pair stays blocked: %+v", cf)
			}
		})
	}
}

// Selections() no depende del orden de entrada, va ordenado por (tipo, URL,
// fuente) y es una copia; WithSelection se puede repetir.
func TestSelectionsAreSortedAndIndependentOfInputOrder(t *testing.T) {
	in := []Selection{
		{Type: "Patient", URL: spBase + "b", Source: "z"},
		{Type: "Observation", URL: spBase + "c", Source: "y"},
		{Type: "Patient", URL: spBase + "a", Source: "z"},
		{Type: "Patient", URL: spBase + "a", Source: "b"},
		{Type: "Bundle", URL: spBase + "nope", Source: "a"},
	}
	want := []Selection{in[4], in[1], in[3], in[2], in[0]}
	specs := []spSpec{spx("a", bPatient, nil, ""), spx("b", bPatient, nil, ""), {id: "c", code: "y", bases: []string{"Observation"}}}
	for _, v := range fxVersions {
		t.Run(v.name, func(t *testing.T) {
			perms := [][]int{{0, 1, 2, 3, 4}, {4, 3, 2, 1, 0}, {2, 4, 0, 3, 1}, {1, 0, 3, 4, 2}}
			var first []SelectionResult
			for _, p := range perms {
				var sels []Selection
				for _, i := range p {
					sels = append(sels, in[i])
				}
				c := fxBuild(t, v.ver, fxVariants[0], selOpt(sels...), specs)
				got := c.Selections()
				ref := slices.Clone(got)
				var gotSel []Selection
				for _, r := range got {
					gotSel = append(gotSel, r.Selection)
				}
				if !slices.Equal(gotSel, want) {
					t.Errorf("order %v: %+v, want %+v", p, gotSel, want)
				}
				if first == nil {
					first = ref
				} else if !slices.Equal(first, ref) {
					t.Errorf("order %v changes the results:\n%+v\n%+v", p, ref, first)
				}
				got[0].Applied = !got[0].Applied
				if c.Selections()[0] == got[0] {
					t.Error("Selections returns the Context's own slice")
				}
			}
			c := fxBuild(t, v.ver, fxVariants[0], append(selOpt(in[:2]...), selOpt(in[2:]...)...), specs)
			if len(c.Selections()) != len(in) {
				t.Errorf("WithSelection twice: %d results, want %d", len(c.Selections()), len(in))
			}
			if got := fxBuild(t, v.ver, fxVariants[0], nil, specs).Selections(); len(got) != 0 {
				t.Errorf("no selections: %+v", got)
			}
		})
	}
}
