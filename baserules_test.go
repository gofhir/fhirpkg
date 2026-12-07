package fhirpkg

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Plan 006, criterios 1, 2 y 5. Los packages de este archivo son FIXTURES
// SINTÉTICOS DE TEST, no packages publicados: cada caso corre en las tres
// versiones (R4, R4B y R5, con las diferencias de su jerarquía) y en cuatro
// variantes que no pueden cambiar el resultado (archivos en otro orden, URL
// renombradas para invertir su orden ASCII, packages en otro orden). El
// ganador y el paso esperados están escritos a mano desde la regla de la ADR-003
// §2: selección, no experimental, nivel más cercano, núcleo, sin resolver.
//
// Fuentes: SearchParameter.experimental (R4, R4B y R5: «authored for testing
// purposes ... not intended to be used for genuine usage»; R5 lo dice ausente
// en meaningWhenMissing: «treated as though it is not experimental», y R4 y R4B
// se tratan igual, ADR-003 §2); StructureDefinition.baseDefinition (la cadena de
// herencia).

var fxVersions = []struct{ name, ver string }{{"R4", "4.0.1"}, {"R4B", "4.3.0"}, {"R5", "5.0.0"}}

// fxTypes son los StructureDefinition de la fixture de una versión: Patient y
// Observation derivan de DomainResource y Bundle de Resource. En R4,
// MetadataResource es un modelo lógico y no un tipo de recurso, y R4B no lo trae;
// en R5, Resource deriva de Base (un tipo complejo) y hay tipos abstractos de
// canónicos y metadatos con un recurso concreto (Library).
func fxTypes(ver string) []string {
	var out []string
	switch ver {
	case "5.0.0":
		out = append(out,
			j("StructureDefinition", sdBase+"Base", "kind", "complex-type", "derivation", "specialization", "type", "Base", "abstract", true, "status", "active", "version", ver),
			sd("Resource", "Base", "abstract", true),
			sd("DomainResource", "Resource", "abstract", true),
			sd("CanonicalResource", "DomainResource", "abstract", true),
			sd("MetadataResource", "CanonicalResource", "abstract", true),
			sd("Library", "MetadataResource"))
	default:
		out = append(out, sd("Resource", "", "abstract", true), sd("DomainResource", "Resource", "abstract", true))
		if ver == "4.0.1" {
			out = append(out, j("StructureDefinition", sdBase+"MetadataResource", "kind", "logical", "derivation", "specialization",
				"type", "MetadataResource", "baseDefinition", sdBase+"DomainResource", "status", "active", "version", ver))
		}
	}
	return append(out, sd("Patient", "DomainResource"), sd("Observation", "DomainResource"), sd("Bundle", "Resource"))
}

func fxConcrete(ver string) []string {
	if ver == "5.0.0" {
		return []string{"Bundle", "Library", "Observation", "Patient"}
	}
	return []string{"Bundle", "Observation", "Patient"}
}

func fxAbstract(ver string) []string {
	if ver == "5.0.0" {
		return []string{"CanonicalResource", "DomainResource", "MetadataResource", "Resource"}
	}
	return []string{"DomainResource", "Resource"}
}

// spSpec es un SearchParameter de la fixture y el package que lo trae: "" es el
// núcleo; "a" y "b", dos IG.
type spSpec struct {
	id, code string
	bases    []string
	exp      any // nil: sin el campo
	in       string
	extra    []any
}

// fxVariant cambia lo que no puede cambiar el resultado.
type fxVariant struct {
	name         string
	rename       func(string) string // sobre los id de una letra; se invierte a sí misma
	reverseFiles bool
	reversePkgs  bool
}

func ident(s string) string { return s }

// flip invierte el orden ASCII de los id de una letra entre «a» y «e».
func flip(s string) string {
	if len(s) == 1 && s[0] >= 'a' && s[0] <= 'e' {
		return string(rune('a' + 'e' - s[0]))
	}
	return s
}

var fxVariants = []fxVariant{
	{"base", ident, false, false},
	{"files reversed", ident, true, false},
	{"urls renamed to invert their ASCII order", flip, false, false},
	{"packages reversed", ident, false, true},
}

func fileSetOrder(reverse bool, rs ...string) map[string]string {
	if reverse {
		rs = slices.Clone(rs)
		slices.Reverse(rs)
	}
	return fileSet(rs...)
}

// fxBuild arma el Context de una fixture. extraCore son recursos sueltos del
// núcleo (el resto de los SearchParameter va en specs).
func fxBuild(t testing.TB, ver string, va fxVariant, opts []ContextOption, specs []spSpec, extraCore ...string) *Context {
	t.Helper()
	c, err := fxTry(t, ver, va, opts, specs, extraCore...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func fxTry(t testing.TB, ver string, va fxVariant, opts []ContextOption, specs []spSpec, extraCore ...string) (*Context, error) {
	t.Helper()
	return fxAssemble(t, ver, va, opts, specs, nil, extraCore...)
}

// fxAssemble arma el Context; raw son recursos ya armados que se suman a los
// packages «a» y «b» (una IG con solo ellos también existe).
func fxAssemble(t testing.TB, ver string, va fxVariant, opts []ContextOption, specs []spSpec, raw map[string][]string, extraCore ...string) (*Context, error) {
	t.Helper()
	byPkg := map[string][]string{}
	for name, rs := range raw {
		byPkg[name] = append(byPkg[name], rs...)
	}
	for _, s := range specs {
		extra := slices.Clone(s.extra)
		if s.exp != nil {
			extra = append(extra, "experimental", s.exp)
		}
		byPkg[s.in] = append(byPkg[s.in], sp(va.rename(s.id), s.code, s.bases, extra...))
	}
	core := pkg{name: "core", version: ver, typ: "Core", fhirVersions: []string{ver}, canonical: hl7,
		files: fileSetOrder(va.reverseFiles, append(append(fxTypes(ver), byPkg[""]...), extraCore...)...)}
	pkgs := []pkg{core}
	for _, name := range []string{"a", "b"} {
		if rs, ok := byPkg[name]; ok {
			pkgs = append(pkgs, pkg{name: name, version: "1.0.0", typ: "IG", fhirVersions: []string{ver}, canonical: hl7,
				deps: map[string]string{"core": ver}, files: fileSetOrder(va.reverseFiles, rs...)})
		}
	}
	reg := newMem(t, pkgs...)
	var roots []string
	for _, p := range pkgs {
		roots = append(roots, p.id())
	}
	set, err := Open(mustResolve(t, roots, reg, Options{}), reg.writeDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if va.reversePkgs {
		s := *set
		s.packages = slices.Clone(set.packages)
		slices.Reverse(s.packages)
		set = &s
	}
	return NewContext(set, opts...)
}

var (
	bPatient = []string{"Patient"}
	bDomain  = []string{"DomainResource"}
	bRes     = []string{"Resource"}
)

// idOf es el id de un SearchParameter de la fixture, desde su URL.
func idOf(va fxVariant, url string) string { return va.rename(strings.TrimPrefix(url, spBase)) }

func urlOf(va fxVariant, id string) string { return spBase + va.rename(id) }

// findConflict busca el conflicto de un (tipo, code).
func findConflict(c *Context, typ, code string) (Conflict, bool) {
	for _, cf := range c.Conflicts() {
		if cf.Kind == KindSearchParameter && cf.ResourceType == typ && cf.Key == code {
			return cf, true
		}
	}
	return Conflict{}, false
}

// codeURL es la URL del SearchParameter con ese code para el tipo, o "".
func codeURL(c *Context, typ, code string) string {
	for _, s := range c.SearchParameters(typ) {
		if s.Code == code {
			return s.URL
		}
	}
	return ""
}

// ruleCase: un (Patient, x) con varias candidatas; winner "" es sin resolver.
type ruleCase struct {
	name   string
	specs  []spSpec
	winner string
	by     Step
	cands  []string // todas las candidatas, por id
	trace  []StepTrace
}

func spx(id string, bases []string, exp any, in string) spSpec {
	return spSpec{id: id, code: "x", bases: bases, exp: exp, in: in}
}

func ruleCases() []ruleCase {
	return []ruleCase{
		// No experimental (los 13 de searchindex, ADR-009, y sus variantes).
		{name: "experimental loses to an absent flag", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bPatient, true, "")}, winner: "a", by: StepNotExperimental, cands: []string{"a", "b"}},
		{name: "same, in the other ASCII order", specs: []spSpec{spx("b", bPatient, nil, ""), spx("a", bPatient, true, "")}, winner: "b", by: StepNotExperimental, cands: []string{"a", "b"}},
		{name: "an explicit false is not experimental", specs: []spSpec{spx("a", bPatient, true, ""), spx("b", bPatient, false, "")}, winner: "b", by: StepNotExperimental, cands: []string{"a", "b"}},
		{name: "not-experimental before closest-base: the type's experimental loses to the inherited one", specs: []spSpec{spx("a", bPatient, true, ""), spx("b", bRes, nil, "")}, winner: "b", by: StepNotExperimental, cands: []string{"a", "b"}},
		{name: "all experimental: not-experimental does not decide and closest-base does", specs: []spSpec{spx("a", bPatient, true, ""), spx("b", bRes, true, "")}, winner: "a", by: StepClosestBase, cands: []string{"a", "b"},
			trace: []StepTrace{{Step: StepNotExperimental, In: 2, Out: 2}, {Step: StepClosestBase, In: 2, Out: 1}}},
		{name: "all experimental at the same level: unresolved", specs: []spSpec{spx("a", bPatient, true, ""), spx("b", bPatient, true, "")}, winner: "", by: StepUnresolved, cands: []string{"a", "b"}},
		{name: "not-experimental narrows and closest-base decides", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bRes, nil, ""), spx("c", bPatient, true, "")}, winner: "a", by: StepClosestBase, cands: []string{"a", "b", "c"},
			trace: []StepTrace{{Step: StepNotExperimental, In: 3, Out: 2}, {Step: StepClosestBase, In: 2, Out: 1}}},
		{name: "not-experimental narrows to two at the same level: unresolved", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bPatient, nil, ""), spx("c", bRes, nil, "")}, winner: "", by: StepUnresolved, cands: []string{"a", "b", "c"}},
		// Nivel más cercano
		{name: "closest-base: DomainResource over Resource", specs: []spSpec{spx("a", bDomain, nil, ""), spx("b", bRes, nil, "")}, winner: "a", by: StepClosestBase, cands: []string{"a", "b"}},
		{name: "closest-base: the Resource one first in ASCII order does not win", specs: []spSpec{spx("a", bRes, nil, ""), spx("b", bDomain, nil, "")}, winner: "b", by: StepClosestBase, cands: []string{"a", "b"}},
		{name: "closest-base: the type, DomainResource and Resource", specs: []spSpec{spx("a", bRes, nil, ""), spx("b", bDomain, nil, ""), spx("c", bPatient, nil, "")}, winner: "c", by: StepClosestBase, cands: []string{"a", "b", "c"}},
		{name: "two at the same level in the core: unresolved", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bPatient, nil, "")}, winner: "", by: StepUnresolved, cands: []string{"a", "b"},
			trace: []StepTrace{{Step: StepNotExperimental, In: 2, Out: 2}, {Step: StepClosestBase, In: 2, Out: 2}, {Step: StepCore, In: 2, Out: 2}}},
		{name: "two at DomainResource and one at Patient: the one at Patient", specs: []spSpec{spx("a", bDomain, nil, ""), spx("b", bDomain, nil, ""), spx("c", bPatient, nil, "")}, winner: "c", by: StepClosestBase, cands: []string{"a", "b", "c"}},
		// Núcleo: después del nivel, antes de sin resolver
		{name: "core: the core beats an IG at the same level (the IG's id is first in ASCII order)", specs: []spSpec{spx("a", bPatient, nil, "a"), spx("b", bPatient, nil, "")}, winner: "b", by: StepCore, cands: []string{"a", "b"}},
		{name: "core: after the level, an IG at Patient beats the core at Resource", specs: []spSpec{spx("a", bRes, nil, ""), spx("b", bPatient, nil, "a")}, winner: "b", by: StepClosestBase, cands: []string{"a", "b"}},
		{name: "core: the core at Patient beats an IG at DomainResource by the level", specs: []spSpec{spx("a", bDomain, nil, "a"), spx("b", bPatient, nil, "")}, winner: "b", by: StepClosestBase, cands: []string{"a", "b"}},
		{name: "core: after not-experimental, an experimental core loses to an IG", specs: []spSpec{spx("a", bPatient, true, ""), spx("b", bPatient, nil, "a")}, winner: "b", by: StepNotExperimental, cands: []string{"a", "b"}},
		{name: "core: all experimental, the core beats the IG", specs: []spSpec{spx("a", bPatient, true, "a"), spx("b", bPatient, true, "")}, winner: "b", by: StepCore, cands: []string{"a", "b"},
			trace: []StepTrace{{Step: StepNotExperimental, In: 2, Out: 2}, {Step: StepClosestBase, In: 2, Out: 2}, {Step: StepCore, In: 2, Out: 1}}},
		{name: "core: two IGs at the same level and no core: unresolved", specs: []spSpec{spx("a", bPatient, nil, "a"), spx("b", bPatient, nil, "b")}, winner: "", by: StepUnresolved, cands: []string{"a", "b"}},
		{name: "core: two from the core and one from an IG at the same level: unresolved", specs: []spSpec{spx("a", bPatient, nil, ""), spx("b", bPatient, nil, ""), spx("c", bPatient, nil, "a")}, winner: "", by: StepUnresolved, cands: []string{"a", "b", "c"}},
		{name: "core: the level drops the core one at Resource, and two IGs at Patient stay unresolved", specs: []spSpec{spx("a", bPatient, nil, "a"), spx("b", bPatient, nil, "b"), spx("c", bRes, nil, "")}, winner: "", by: StepUnresolved, cands: []string{"a", "b", "c"}},
		// Una candidata cuenta una vez, en su nivel más cercano
		{name: "an SD with several bases counts once, at its closest level", specs: []spSpec{spx("a", []string{"Resource", "Patient"}, nil, ""), spx("b", bRes, nil, "")}, winner: "a", by: StepClosestBase, cands: []string{"a", "b"}},
		{name: "a repeated base counts once: two candidates, unresolved", specs: []spSpec{spx("a", []string{"Patient", "Patient"}, nil, ""), spx("b", bPatient, nil, "")}, winner: "", by: StepUnresolved, cands: []string{"a", "b"}},
		{name: "an SD that applies to other types too is a candidate here", specs: []spSpec{spx("a", []string{"Observation", "Patient"}, nil, ""), spx("b", bRes, true, "")}, winner: "a", by: StepNotExperimental, cands: []string{"a", "b"}},
	}
}

func TestBaseCodeRules(t *testing.T) {
	for _, v := range fxVersions {
		for _, va := range fxVariants {
			for _, tc := range ruleCases() {
				t.Run(v.name+"/"+va.name+"/"+tc.name, func(t *testing.T) {
					c := fxBuild(t, v.ver, va, nil, tc.specs)
					cf, ok := findConflict(c, "Patient", "x")
					if !ok {
						t.Fatalf("no conflict for (Patient, x): %+v", c.Conflicts())
					}
					var gotCands []string
					for _, cd := range cf.Candidates {
						gotCands = append(gotCands, idOf(va, cd.URL))
					}
					wantCands := append([]string(nil), tc.cands...)
					slices.Sort(gotCands)
					slices.Sort(wantCands)
					if !slices.Equal(gotCands, wantCands) {
						t.Errorf("candidates %v, want %v", gotCands, wantCands)
					}
					gotWinner := ""
					if cf.Winner >= 0 {
						gotWinner = idOf(va, cf.Candidates[cf.Winner].URL)
					}
					if gotWinner != tc.winner || cf.DecidedBy != tc.by {
						t.Errorf("winner %q by %q, want %q by %q (trace %+v)", gotWinner, cf.DecidedBy, tc.winner, tc.by, cf.Trace)
					}
					if tc.trace != nil && !slices.Equal(cf.Trace, tc.trace) {
						t.Errorf("trace %+v, want %+v", cf.Trace, tc.trace)
					}
					// SearchParameters(Patient): el ganador, o ninguno si queda sin resolver.
					wantURL := ""
					if tc.winner != "" {
						wantURL = urlOf(va, tc.winner)
					}
					if got := codeURL(c, "Patient", "x"); got != wantURL {
						t.Errorf("SearchParameters(Patient) lists x as %q, want %q", got, wantURL)
					}
					// Los perdedores y los sin resolver siguen resolviéndose por URL
					// (los composites resuelven sus componentes por URL).
					for _, id := range tc.cands {
						if _, err := c.Resolve("SearchParameter", urlOf(va, id)); err != nil {
							t.Errorf("Resolve(%s): %v", id, err)
						}
					}
				})
			}
		}
	}
}

// Un código con una sola candidata para el tipo no es un conflicto, aunque otro
// tipo tenga varias, y el perdedor sale solo del tipo donde pierde.
func TestSingleCandidateIsNotAConflictAndLosersLeaveOnlyWhereTheyLose(t *testing.T) {
	for _, v := range fxVersions {
		t.Run(v.name, func(t *testing.T) {
			c := fxBuild(t, v.ver, fxVariants[0], nil, []spSpec{
				spx("a", []string{"Patient", "Observation"}, nil, ""),
				spx("b", bPatient, nil, ""),
				spx("c", []string{"Bundle"}, nil, ""),
			})
			if _, ok := findConflict(c, "Observation", "x"); ok {
				t.Error("(Observation, x) has one candidate")
			}
			if _, ok := findConflict(c, "Bundle", "x"); ok {
				t.Error("(Bundle, x) has one candidate")
			}
			if cf, ok := findConflict(c, "Patient", "x"); !ok || cf.Winner != -1 {
				t.Errorf("(Patient, x) is unresolved: %+v", cf)
			}
			if got := codeURL(c, "Observation", "x"); got != spBase+"a" {
				t.Errorf("Observation x = %q, want a (the only candidate there)", got)
			}
			if got := codeURL(c, "Bundle", "x"); got != spBase+"c" {
				t.Errorf("Bundle x = %q", got)
			}
			if got := codeURL(c, "Patient", "x"); got != "" {
				t.Errorf("Patient x = %q, want none", got)
			}
		})
	}
}

// Una base repetida en un mismo SearchParameter no lo vuelve dos candidatas
// (la base es un arreglo, no un conjunto): un solo SearchParameter no es un conflicto.
func TestRepeatedBaseIsOneCandidate(t *testing.T) {
	for _, v := range fxVersions {
		t.Run(v.name, func(t *testing.T) {
			c := fxBuild(t, v.ver, fxVariants[0], nil, []spSpec{spx("a", []string{"Patient", "Patient"}, nil, "")})
			if cf, ok := findConflict(c, "Patient", "x"); ok {
				t.Errorf("one search parameter is not a conflict: %+v", cf)
			}
			if got := codeURL(c, "Patient", "x"); got != spBase+"a" {
				t.Errorf("Patient x = %q, want a", got)
			}
		})
	}
}

// El conflicto se registra por cada tipo concreto y no por los abstractos; un
// código sin resolver en Resource sale de todos los tipos que lo heredan.
func TestConflictsAreRecordedPerConcreteType(t *testing.T) {
	for _, v := range fxVersions {
		t.Run(v.name, func(t *testing.T) {
			c := fxBuild(t, v.ver, fxVariants[0], nil, []spSpec{spx("a", bRes, nil, ""), spx("b", bRes, nil, "")})
			var types []string
			for _, cf := range c.Conflicts() {
				if cf.Kind == KindSearchParameter && cf.Key == "x" {
					types = append(types, cf.ResourceType)
					if cf.Winner != -1 || cf.DecidedBy != StepUnresolved || len(cf.Candidates) != 2 {
						t.Errorf("%s: %+v", cf.ResourceType, cf)
					}
				}
			}
			if !slices.Equal(types, fxConcrete(v.ver)) {
				t.Errorf("conflicts for %v, want one per concrete type %v", types, fxConcrete(v.ver))
			}
			for _, typ := range append(fxConcrete(v.ver), fxAbstract(v.ver)...) {
				if got := codeURL(c, typ, "x"); got != "" {
					t.Errorf("%s lists the unresolved code x (%s)", typ, got)
				}
			}
			// Conflicts sale ordenado por tipo y clave.
			cs := c.Conflicts()
			if !slices.IsSortedFunc(cs, func(a, b Conflict) int {
				if x := strings.Compare(string(a.Kind), string(b.Kind)); x != 0 {
					return x
				}
				if x := strings.Compare(a.ResourceType, b.ResourceType); x != 0 {
					return x
				}
				return strings.Compare(a.Key, b.Key)
			}) {
				t.Error("Conflicts is not sorted by kind, type and key")
			}
		})
	}
}

// R4: MetadataResource es un modelo lógico; R4B no lo trae; R5 tiene los
// abstractos de canónicos y metadatos. La herencia se corta por kind y
// derivation, y los abstractos se piden aparte (plan 006, P5).
func TestAbstractAndConcreteResourceTypesPerVersion(t *testing.T) {
	for _, v := range fxVersions {
		t.Run(v.name, func(t *testing.T) {
			c := fxBuild(t, v.ver, fxVariants[0], nil, []spSpec{spx("a", bRes, nil, ""), spx("b", []string{"DomainResource"}, nil, "")})
			if got := c.ResourceTypes(); !slices.Equal(got, fxConcrete(v.ver)) {
				t.Errorf("ResourceTypes = %v, want %v", got, fxConcrete(v.ver))
			}
			if got := c.AbstractResourceTypes(); !slices.Equal(got, fxAbstract(v.ver)) {
				t.Errorf("AbstractResourceTypes = %v, want %v", got, fxAbstract(v.ver))
			}
			got := c.AbstractResourceTypes()
			got[0] = "changed"
			if c.AbstractResourceTypes()[0] == "changed" {
				t.Error("AbstractResourceTypes returns the Context's own slice")
			}
			// Un tipo abstracto responde SearchParameters: el de DomainResource le
			// gana al de Resource, y Resource solo ve el suyo.
			if got := codeURL(c, "DomainResource", "x"); got != spBase+"b" {
				t.Errorf("DomainResource x = %q, want b", got)
			}
			if got := codeURL(c, "Resource", "x"); got != spBase+"a" {
				t.Errorf("Resource x = %q, want a", got)
			}
			if got := c.SearchParameters("MetadataResource"); v.ver != "5.0.0" && got != nil {
				t.Errorf("MetadataResource is not a resource type in %s: %v", v.name, got)
			}
			if v.ver == "5.0.0" {
				if got := codeURL(c, "Library", "x"); got != spBase+"b" {
					t.Errorf("Library x = %q: it inherits DomainResource through the abstract types", got)
				}
			}
			// Base (R5) no es un tipo de recurso: nadie hereda de él.
			if c.SearchParameters("Base") != nil {
				t.Error("Base has search parameters")
			}
		})
	}
}

// Un canónico sin resolver (la misma URL en dos IG, sin ganador): cada candidato
// aporta sus pares y cualquier (tipo, code) al que llegue queda bloqueado.
type blockCase struct {
	name       string
	dup        []string // bases del SearchParameter repetido
	rivals     []spSpec // otros SearchParameter con el mismo code x
	blocked    []string // tipos concretos bloqueados
	notBlocked map[string]string
	// cuántas candidatas lista el conflicto de cada tipo bloqueado
	cands map[string]int
}

func TestUnresolvedCanonicalBlocksTheCode(t *testing.T) {
	cases := []blockCase{
		{name: "blocked at the type, with a rival from the core", dup: bPatient, rivals: []spSpec{spx("a", bPatient, nil, "")}, blocked: []string{"Patient"}, cands: map[string]int{"Patient": 3}},
		{name: "blocked at Resource, with a rival at Patient", dup: bRes, rivals: []spSpec{spx("a", bPatient, nil, "")}, blocked: []string{"Bundle", "Observation", "Patient"}, cands: map[string]int{"Patient": 3, "Bundle": 2, "Observation": 2}},
		{name: "blocked at Patient, with a rival at Resource", dup: bPatient, rivals: []spSpec{spx("a", bRes, nil, "")}, blocked: []string{"Patient"}, notBlocked: map[string]string{"Observation": "a", "Bundle": "a"}, cands: map[string]int{"Patient": 3}},
		{name: "blocked at Observation does not block Patient", dup: []string{"Observation"}, rivals: []spSpec{spx("a", bPatient, nil, "")}, blocked: []string{"Observation"}, notBlocked: map[string]string{"Patient": "a"}, cands: map[string]int{"Observation": 2}},
		{name: "one candidate and the blocked pair: recorded all the same", dup: bPatient, blocked: []string{"Patient"}, cands: map[string]int{"Patient": 2}},
		{name: "several bases: both types are blocked", dup: []string{"Patient", "Observation"}, blocked: []string{"Observation", "Patient"}, notBlocked: map[string]string{"Bundle": ""}, cands: map[string]int{"Patient": 2, "Observation": 2}},
		{name: "experimental rivals do not unblock it", dup: bPatient, rivals: []spSpec{spx("a", bPatient, true, ""), spx("b", bRes, false, "")}, blocked: []string{"Patient"}, cands: map[string]int{"Patient": 4}},
	}
	for _, v := range fxVersions {
		for _, va := range fxVariants {
			for _, tc := range cases {
				t.Run(v.name+"/"+va.name+"/"+tc.name, func(t *testing.T) {
					dupSP := sp("dup", "x", tc.dup, "url", spBase+"dup")
					// Misma URL en dos IG, mismo estado y versión, y contenido distinto (si fueran
					// idénticos serían equivalentes, plan 007): sin ganador.
					dupSP2 := sp("dup", "x", tc.dup, "url", spBase+"dup", "description", "other")
					c, err := fxAssemble(t, v.ver, va, nil, tc.rivals, map[string][]string{"a": {dupSP}, "b": {dupSP2}})
					if err != nil {
						t.Fatal(err)
					}
					if cf := conflictFor(t, c, KindCanonical, "SearchParameter", spBase+"dup"); cf.Winner != -1 {
						t.Fatalf("the canonical is resolved: %+v", cf)
					}
					for _, typ := range tc.blocked {
						cf, ok := findConflict(c, typ, "x")
						if !ok {
							t.Fatalf("(%s, x) is not recorded", typ)
						}
						if cf.Winner != -1 || cf.DecidedBy != StepUnresolved || len(cf.Candidates) != tc.cands[typ] {
							t.Errorf("(%s, x): %+v, want unresolved with %d candidates", typ, cf, tc.cands[typ])
						}
						if got := codeURL(c, typ, "x"); got != "" {
							t.Errorf("%s still lists x (%s)", typ, got)
						}
					}
					for typ, want := range tc.notBlocked {
						if want == "" {
							if _, ok := findConflict(c, typ, "x"); ok {
								t.Errorf("(%s, x) is recorded", typ)
							}
							continue
						}
						if got := codeURL(c, typ, "x"); got != urlOf(va, want) {
							t.Errorf("%s x = %q, want %s", typ, got, want)
						}
					}
					// El canónico sin resolver se sigue informando como tal por URL.
					if _, err := c.Resolve("SearchParameter", spBase+"dup"); !errors.Is(err, ErrUnresolved) {
						t.Errorf("Resolve(dup) = %v, want ErrUnresolved", err)
					}
				})
			}
		}
	}
}

// La unión de los pares de dos candidatos que discrepan se bloquea, sin
// producto cruzado, y el rastro lo dice.
func TestUnresolvedCanonicalWithCandidatesThatDisagree(t *testing.T) {
	for _, v := range fxVersions {
		t.Run(v.name, func(t *testing.T) {
			c, err := fxAssemble(t, v.ver, fxVariants[0], nil, nil, map[string][]string{
				"a": {sp("dup", "x", []string{"Observation"}, "url", spBase+"dup")},
				"b": {sp("dup", "y", []string{"Patient"}, "url", spBase+"dup")}})
			if err != nil {
				t.Fatal(err)
			}
			for _, k := range [][2]string{{"Observation", "x"}, {"Patient", "y"}} {
				cf, ok := findConflict(c, k[0], k[1])
				if !ok || cf.Winner != -1 || !strings.Contains(explainTrace(cf.Trace), "disagree") || len(cf.Candidates) != 1 {
					t.Errorf("(%s, %s): %+v", k[0], k[1], cf)
				}
			}
			for _, k := range [][2]string{{"Observation", "y"}, {"Patient", "x"}} {
				if _, ok := findConflict(c, k[0], k[1]); ok {
					t.Errorf("cross product pair (%s, %s)", k[0], k[1])
				}
			}
		})
	}
}

// El resultado no depende del orden de los packages ni de los archivos, ni del
// orden ASCII de las URL: se compara el manifiesto efectivo de cada variante
// (tipo, code, id, rastro) para todos los casos juntos.
func TestRulesDoNotDependOnOrderOrURLs(t *testing.T) {
	var all []spSpec
	i := 0
	for _, tc := range ruleCases() {
		for _, s := range tc.specs {
			// Un code por caso: los casos no se pisan entre sí.
			s.code = fmt.Sprintf("x%02d", i)
			all = append(all, s)
		}
		i++
	}
	// Los id se repiten entre casos (a, b, c): se vuelven únicos con un
	// sufijo, de modo que el renombrado de una letra siga invirtiendo el orden.
	seen := map[string]int{}
	for k := range all {
		seen[all[k].id]++
		if seen[all[k].id] > 1 {
			all[k].id = fmt.Sprintf("%s-%d", all[k].id, seen[all[k].id])
		}
	}
	for _, v := range fxVersions {
		t.Run(v.name, func(t *testing.T) {
			var want string
			for _, va := range fxVariants {
				c := fxBuild(t, v.ver, va, nil, all)
				got := effectiveSummary(c, func(url string) string { return idOf(va, url) })
				if want == "" {
					want = got
					continue
				}
				if got != want {
					t.Errorf("variant %q changes the result:\n%s\nwant\n%s", va.name, got, want)
				}
			}
		})
	}
}

// effectiveSummary es el manifiesto efectivo (tipo, code, id) y los conflictos
// (tipo, code, paso, ganador), con los id normalizados.
func effectiveSummary(c *Context, id func(string) string) string {
	var b strings.Builder
	for _, typ := range append(c.ResourceTypes(), c.AbstractResourceTypes()...) {
		for _, s := range c.SearchParameters(typ) {
			if strings.HasPrefix(s.Code, "x") {
				fmt.Fprintf(&b, "%s %s %s\n", typ, s.Code, id(s.URL))
			}
		}
	}
	for _, cf := range c.Conflicts() {
		if cf.Kind != KindSearchParameter || !strings.HasPrefix(cf.Key, "x") {
			continue
		}
		w := "-"
		var cands []string
		for i, cd := range cf.Candidates {
			cands = append(cands, id(cd.URL))
			if i == cf.Winner {
				w = id(cd.URL)
			}
		}
		slices.Sort(cands)
		fmt.Fprintf(&b, "conflict %s %s by %s winner %s %v\n", cf.ResourceType, cf.Key, cf.DecidedBy, w, cands)
	}
	return b.String()
}
