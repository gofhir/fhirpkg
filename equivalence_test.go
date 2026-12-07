package fhirpkg

import (
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Plan 007, P1 y criterio 2: la equivalencia de candidatos a un mismo canónico.
// Los casos corren en R4, R4B y R5 con packages sintéticos y los valores
// esperados escritos a mano desde la especificación:
//   - narrative.html: Narrative.status `generated` es «contents of the narrative
//     are entirely generated from the core elements in the content»;
//     `extensions`, `additional` y `empty` pueden llevar algo que los datos
//     estructurados no tienen. Narrative.id y Narrative.extension son de Element.
//   - domainresource.html: DomainResource.text; Bundle, Binary y Parameters
//     derivan de Resource y no tienen `text`.
//   - json.html: el orden de las claves de un objeto no cuenta, el de un array sí.
//
// Los packages son FIXTURES SINTÉTICOS DE TEST, no packages publicados.

// eqTypes son los StructureDefinition que el núcleo sintético agrega a la
// fixture del modelo: ValueSet y CodeSystem (DomainResource, con `text`), y
// Bundle y Binary (Resource, sin `text`).
func eqTypes(v modelVersion) []string {
	var out []string
	for _, n := range []string{"ValueSet", "CodeSystem", "SearchParameter"} {
		out = append(out, tsd(v, n, "resource", "DomainResource", false, el(n, 0, "*"), el(n+".text", 0, "1", ty("Narrative"))))
	}
	for _, n := range []string{"Bundle", "Binary"} {
		out = append(out, tsd(v, n, "resource", "Resource", false, el(n, 0, "*")))
	}
	return out
}

func eqCore(v modelVersion, rs ...string) pkg {
	return mcore(v, append(append(fixture(v), eqTypes(v)...), rs...)...)
}

func eqIG(v modelVersion, name string, rs ...string) pkg {
	return pkg{name: name, version: "1.0.0", typ: "IG", fhirVersions: []string{v.fhir}, canonical: hl7,
		deps: map[string]string{"core": v.fhir}, files: fileSet(rs...)}
}

func eqCoreID(v modelVersion) string { return "core#" + v.fhir }

func eqBuild(t testing.TB, v modelVersion, pkgs ...pkg) *Context {
	t.Helper()
	c, err := tryCtx(t, pkgs...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const eqURL = "http://hl7.org/fhir/ValueSet/eq"

// nar arma una narrativa; extra son pares clave-valor que se suman.
func nar(status string, extra ...any) map[string]any {
	m := map[string]any{"status": status, "div": "<div xmlns=\"http://www.w3.org/1999/xhtml\">generated</div>"}
	for i := 0; i+1 < len(extra); i += 2 {
		m[extra[i].(string)] = extra[i+1]
	}
	return m
}

// eqVS es un ValueSet de la fixture: version 1.0.0 y activo, con los pares
// extra y, si text no es nil, su narrativa.
func eqVS(text any, extra ...any) string { return eqRes("ValueSet", eqURL, text, extra...) }

func eqRes(rt, url string, text any, extra ...any) string {
	kv := []any{"status", "active", "version", "1.0.0"}
	if text != nil {
		kv = append(kv, "text", text)
	}
	return j(rt, url, append(kv, extra...)...)
}

// wantEquivalence arma el recurso a en el núcleo y el b en una IG, y lo repite
// con los papeles cambiados. Equivalentes: un solo ganador por StepEquivalent, el
// del núcleo. Si no, sin resolver y sin el paso.
func wantEquivalence(t *testing.T, name, rt, url, a, b string, equivalent bool) {
	t.Helper()
	for _, v := range modelVersions {
		for _, swap := range []bool{false, true} {
			x, y := a, b
			if swap {
				x, y = y, x
			}
			t.Run(fmt.Sprintf("%s/%s/swap=%v", name, v.name, swap), func(t *testing.T) {
				c := eqBuild(t, v, eqCore(v, x), eqIG(v, "a", y))
				cf := conflictFor(t, c, KindCanonical, rt, url)
				r, err := c.Resolve(rt, url)
				if !equivalent {
					if cf.DecidedBy != StepUnresolved || winnerOf(cf) != "" || !errors.Is(err, ErrUnresolved) {
						t.Errorf("decided by %q, winner %q, Resolve %v: want unresolved (trace %+v)", cf.DecidedBy, winnerOf(cf), err, cf.Trace)
					}
					for _, st := range cf.Trace {
						if st.Step == StepEquivalent {
							t.Errorf("trace has the equivalence step: %+v", cf.Trace)
						}
					}
					return
				}
				want := []StepTrace{{Step: StepEquivalent, In: 2, Out: 1}}
				if cf.DecidedBy != StepEquivalent || winnerOf(cf) != eqCoreID(v) || err != nil || r.Package != eqCoreID(v) || !slices.Equal(cf.Trace, want) {
					t.Errorf("decided by %q, winner %q, Resolve %q %v, trace %+v: want the core by %q with %+v", cf.DecidedBy, winnerOf(cf), r.Package, err, cf.Trace, StepEquivalent, want)
				}
				if len(cf.Candidates) != 2 {
					t.Errorf("Candidates has %d entries, want the 2 originals", len(cf.Candidates))
				}
			})
		}
	}
}

// El criterio 2: la narrativa generada o ausente no separa.
func TestEquivalenceGeneratedNarrative(t *testing.T) {
	gen := nar("generated")
	wantEquivalence(t, "absent against generated", "ValueSet", eqURL, eqVS(nil), eqVS(gen), true)
	wantEquivalence(t, "generated against another generated div", "ValueSet", eqURL, eqVS(gen), eqVS(nar("generated", "div", "<div xmlns=\"http://www.w3.org/1999/xhtml\">other</div>")), true)
	wantEquivalence(t, "absent against absent", "ValueSet", eqURL, eqVS(nil), eqVS(nil), true)
}

// narrative.html: solo `generated` no agrega información.
func TestEquivalenceOnlyGeneratedIsEquivalentToAbsent(t *testing.T) {
	for _, st := range []string{"generated", "extensions", "additional", "empty"} {
		wantEquivalence(t, "absent against "+st, "ValueSet", eqURL, eqVS(nil), eqVS(nar(st)), st == "generated")
		wantEquivalence(t, st+" against generated", "ValueSet", eqURL, eqVS(nar(st)), eqVS(nar("generated")), st == "generated")
	}
}

// La identidad completa cuenta sea cual sea la narrativa: no hay nada distinto
// que proteger.
func TestEquivalenceIdenticalJSONWithAnyNarrative(t *testing.T) {
	for _, st := range []string{"generated", "extensions", "additional", "empty"} {
		wantEquivalence(t, "identical "+st, "ValueSet", eqURL, eqVS(nar(st)), eqVS(nar(st)), true)
	}
	wantEquivalence(t, "identical with a narrative id", "ValueSet", eqURL, eqVS(nar("generated", "id", "n1")), eqVS(nar("generated", "id", "n1")), true)
}

// narrative.html, Narrative: id (Element.id) y extension (Element.extension)
// pueden llevar información que no es la del contenido generado.
func TestEquivalenceNarrativeWithIdOrExtensionIsProtected(t *testing.T) {
	ext := []any{map[string]any{"url": "http://example.org/x", "valueString": "y"}}
	wantEquivalence(t, "id", "ValueSet", eqURL, eqVS(nil), eqVS(nar("generated", "id", "n1")), false)
	wantEquivalence(t, "extension", "ValueSet", eqURL, eqVS(nil), eqVS(nar("generated", "extension", ext)), false)
	wantEquivalence(t, "extension against generated", "ValueSet", eqURL, eqVS(nar("generated")), eqVS(nar("generated", "extension", ext)), false)
	wantEquivalence(t, "another element", "ValueSet", eqURL, eqVS(nil), eqVS(nar("generated", "other", "z")), false)
}

// Solo el text de la raíz: el de un recurso contenido y cualquier otro cuentan.
func TestEquivalenceOnlyStripsTheRootNarrative(t *testing.T) {
	contained := func(text any) []any {
		c := map[string]any{"resourceType": "ValueSet", "id": "c1", "status": "active"}
		if text != nil {
			c["text"] = text
		}
		return []any{c}
	}
	wantEquivalence(t, "contained narrative differs", "ValueSet", eqURL,
		eqVS(nil, "contained", contained(nil)), eqVS(nil, "contained", contained(nar("generated"))), false)
	wantEquivalence(t, "contained generated narrative differs", "ValueSet", eqURL,
		eqVS(nil, "contained", contained(nar("generated"))), eqVS(nil, "contained", contained(nar("generated", "div", "<div xmlns=\"http://www.w3.org/1999/xhtml\">o</div>"))), false)
	wantEquivalence(t, "contained identical, root narrative differs", "ValueSet", eqURL,
		eqVS(nil, "contained", contained(nil)), eqVS(nar("generated"), "contained", contained(nil)), true)
	// Un text anidado que no es el de la raíz.
	wantEquivalence(t, "nested text differs", "ValueSet", eqURL,
		eqVS(nil, "compose", map[string]any{"include": []any{map[string]any{"system": "http://s", "text": "a"}}}),
		eqVS(nil, "compose", map[string]any{"include": []any{map[string]any{"system": "http://s", "text": "b"}}}), false)
}

// Un Bundle o un Binary no tienen DomainResource.text: solo vale la identidad. Un
// tipo que el núcleo no define tampoco.
func TestEquivalenceNonDomainResourcesOnlyByIdentity(t *testing.T) {
	const bu, bi, nt = "http://hl7.org/fhir/Bundle/eq", "http://hl7.org/fhir/Binary/eq", "http://hl7.org/fhir/Unknown/eq"
	for rt, url := range map[string]string{"Bundle": bu, "Binary": bi, "Unknown": nt} {
		wantEquivalence(t, rt+" absent against generated", rt, url, eqRes(rt, url, nil), eqRes(rt, url, nar("generated")), false)
		wantEquivalence(t, rt+" generated against generated", rt, url, eqRes(rt, url, nar("generated")), eqRes(rt, url, nar("generated", "div", "<div xmlns=\"http://www.w3.org/1999/xhtml\">o</div>")), false)
		wantEquivalence(t, rt+" identical", rt, url, eqRes(rt, url, nar("additional")), eqRes(rt, url, nar("additional")), true)
		wantEquivalence(t, rt+" another element", rt, url, eqRes(rt, url, nil), eqRes(rt, url, nil, "extra", "x"), false)
	}
}

// Una diferencia fuera de text no es equivalencia.
func TestEquivalenceAnyOtherDifference(t *testing.T) {
	wantEquivalence(t, "description", "ValueSet", eqURL, eqVS(nil, "description", "a"), eqVS(nil, "description", "b"), false)
	wantEquivalence(t, "description with generated narrative", "ValueSet", eqURL, eqVS(nar("generated"), "description", "a"), eqVS(nar("generated"), "description", "b"), false)
	wantEquivalence(t, "meta", "ValueSet", eqURL, eqVS(nil, "meta", map[string]any{"source": "a"}), eqVS(nil, "meta", map[string]any{"source": "b"}), false)
	wantEquivalence(t, "an element that is only in one", "ValueSet", eqURL, eqVS(nil), eqVS(nil, "publisher", "p"), false)
	// json.html: 1.0 y 1.00 son decimales distintos (la precisión cuenta).
	wantEquivalence(t, "decimal precision", "ValueSet", eqURL, `{"resourceType":"ValueSet","url":"`+eqURL+`","status":"active","version":"1.0.0","n":1.0}`,
		`{"resourceType":"ValueSet","url":"`+eqURL+`","status":"active","version":"1.0.0","n":1.00}`, false)
}

// json.html: el orden de las claves no cuenta; el de un array, sí.
func TestEquivalenceKeyOrderAndArrayOrder(t *testing.T) {
	a := `{"resourceType":"ValueSet","url":"` + eqURL + `","status":"active","version":"1.0.0","compose":{"include":[{"system":"http://s","version":"1"}],"inactive":false}}`
	b := `{"compose":{"inactive":false,"include":[{"version":"1","system":"http://s"}]},"version":"1.0.0","status":"active","url":"` + eqURL + `","resourceType":"ValueSet"}`
	wantEquivalence(t, "keys in another order", "ValueSet", eqURL, a, b, true)
	wantEquivalence(t, "keys in another order, generated narrative", "ValueSet", eqURL, a,
		strings.Replace(b, `"version":"1.0.0",`, `"version":"1.0.0","text":{"div":"<div xmlns=\"http://www.w3.org/1999/xhtml\">x</div>","status":"generated"},`, 1), true)
	// La identidad vale con cualquier narrativa, también con las claves en otro orden.
	prot := `{"resourceType":"ValueSet","url":"` + eqURL + `","status":"active","version":"1.0.0","text":{"status":"additional","div":"<div xmlns=\"http://www.w3.org/1999/xhtml\">x</div>"},"description":"d"}`
	protRev := `{"description":"d","text":{"div":"<div xmlns=\"http://www.w3.org/1999/xhtml\">x</div>","status":"additional"},"version":"1.0.0","status":"active","url":"` + eqURL + `","resourceType":"ValueSet"}`
	wantEquivalence(t, "additional narrative, keys in another order", "ValueSet", eqURL, prot, protRev, true)
	two := func(first, second string) string {
		return eqVS(nil, "identifier", []any{map[string]any{"value": first}, map[string]any{"value": second}})
	}
	wantEquivalence(t, "arrays in another order", "ValueSet", eqURL, two("1", "2"), two("2", "1"), false)
	wantEquivalence(t, "same arrays", "ValueSet", eqURL, two("1", "2"), two("1", "2"), true)
}

// Cuenta de la clase y trazado: tres candidatos, dos clases.
func TestEquivalenceTraceCountsTheClasses(t *testing.T) {
	for _, v := range modelVersions {
		t.Run(v.name, func(t *testing.T) {
			c := eqBuild(t, v, eqCore(v, eqVS(nil, "description", "x")), eqIG(v, "a", eqVS(nar("generated"), "description", "x")), eqIG(v, "b", eqVS(nil, "description", "y")))
			cf := conflictFor(t, c, KindCanonical, "ValueSet", eqURL)
			if cf.DecidedBy != StepUnresolved || len(cf.Candidates) != 3 || cf.Winner != -1 {
				t.Fatalf("%+v", cf)
			}
			if len(cf.Trace) == 0 || cf.Trace[0] != (StepTrace{Step: StepEquivalent, In: 3, Out: 2}) {
				t.Errorf("trace %+v: want the first step %v 3->2", cf.Trace, StepEquivalent)
			}
			// Los pasos siguientes cuentan clases, no candidatos.
			for _, st := range cf.Trace[1:] {
				if st.In != 2 {
					t.Errorf("step %+v: in is not the number of classes", st)
				}
			}
			_, err := c.Resolve("ValueSet", eqURL)
			if !errors.Is(err, ErrUnresolved) || !strings.Contains(err.Error(), "merged-class 3->2") {
				t.Errorf("Resolve: %v", err)
			}
			ex, err := c.Explain("ValueSet", eqURL)
			if err != nil || ex.Trace[0].Step != StepEquivalent {
				t.Errorf("Explain: %+v, %v", ex, err)
			}
		})
	}
}

// Procedencia (hallazgo 4): una clase conserva la de todos sus miembros.
func TestEquivalenceKeepsTheProvenanceOfTheClass(t *testing.T) {
	const tx = "http://terminology.hl7.org/CodeSystem/eq"
	cs := func(text any, extra ...any) string { return eqRes("CodeSystem", tx, text, extra...) }
	for _, v := range modelVersions {
		// El contraejemplo del hallazgo 4: A (núcleo, copia: publica bajo hl7.org) y B
		// (el publicador, terminology.hl7.org) son equivalentes; C (una copia) es
		// distinto. Sin reducir, el paso del publicador deja a B; con la clase, la clase
		// no es copia porque B no lo es, y gana frente a C.
		t.Run(v.name+"/A, B and C", func(t *testing.T) {
			pub := eqIG(v, "b", cs(nar("generated"), "description", "x"))
			pub.canonical = "http://terminology.hl7.org"
			c := eqBuild(t, v, eqCore(v, cs(nil, "description", "x")), eqIG(v, "a", cs(nil, "description", "other")), pub)
			cf := conflictFor(t, c, KindCanonical, "CodeSystem", tx)
			if cf.DecidedBy != StepPublisher || winnerOf(cf) != eqCoreID(v) {
				t.Errorf("decided by %q, winner %q (trace %+v): want the class of A and B, represented by the core, by publisher", cf.DecidedBy, winnerOf(cf), cf.Trace)
			}
			// Sin la equivalencia (la narrativa protegida), gana B solo, por el mismo paso.
			prot := eqIG(v, "b", cs(nar("additional"), "description", "x"))
			prot.canonical = "http://terminology.hl7.org"
			c = eqBuild(t, v, eqCore(v, cs(nil, "description", "x")), eqIG(v, "a", cs(nil, "description", "other")), prot)
			cf = conflictFor(t, c, KindCanonical, "CodeSystem", tx)
			if cf.DecidedBy != StepPublisher || winnerOf(cf) != "b#1.0.0" {
				t.Errorf("without equivalence: decided by %q, winner %q", cf.DecidedBy, winnerOf(cf))
			}
		})
		// Una clase de copias solo es copia si todos lo son: aquí A y B son copias, C es
		// el publicador y distinto. C gana por el publicador.
		t.Run(v.name+"/a class of copies loses to the publisher", func(t *testing.T) {
			pub := eqIG(v, "c", cs(nil, "description", "other"))
			pub.canonical = "http://terminology.hl7.org"
			c := eqBuild(t, v, eqCore(v, cs(nil, "description", "x")), eqIG(v, "a", cs(nar("generated"), "description", "x")), pub)
			cf := conflictFor(t, c, KindCanonical, "CodeSystem", tx)
			if cf.DecidedBy != StepPublisher || winnerOf(cf) != "c#1.0.0" {
				t.Errorf("decided by %q, winner %q (trace %+v)", cf.DecidedBy, winnerOf(cf), cf.Trace)
			}
		})
	}
}

// Sin núcleo en la clase: el representante es uno que no sea copia, y si no, el
// primero.
func TestEquivalenceRepresentativeWithoutTheCore(t *testing.T) {
	const tx = "http://terminology.hl7.org/CodeSystem/eq"
	cs := func(text any) string { return eqRes("CodeSystem", tx, text, "description", "x") }
	for _, v := range modelVersions {
		t.Run(v.name+"/a member that is not a copy", func(t *testing.T) {
			// El núcleo trae otra cosa; a (copia) y b (publicador) son equivalentes.
			a := eqIG(v, "a", cs(nil))
			a.canonical = "http://example.org"
			b := eqIG(v, "b", cs(nar("generated")))
			b.canonical = "http://terminology.hl7.org"
			c := eqBuild(t, v, eqCore(v, eqRes("CodeSystem", tx, nil, "description", "y", "status", "retired")), a, b)
			cf := conflictFor(t, c, KindCanonical, "CodeSystem", tx)
			if winnerOf(cf) != "b#1.0.0" {
				t.Errorf("winner %q (decided by %q), want b#1.0.0", winnerOf(cf), cf.DecidedBy)
			}
		})
		t.Run(v.name+"/every member is a copy: the first", func(t *testing.T) {
			a := eqIG(v, "a", cs(nil))
			a.canonical = "http://example.org"
			b := eqIG(v, "b", cs(nar("generated")))
			b.canonical = "http://example.org"
			c := eqBuild(t, v, eqCore(v), a, b)
			cf := conflictFor(t, c, KindCanonical, "CodeSystem", tx)
			if winnerOf(cf) != "a#1.0.0" || cf.DecidedBy != StepEquivalent {
				t.Errorf("winner %q by %q, want a#1.0.0 by merged-class", winnerOf(cf), cf.DecidedBy)
			}
		})
		t.Run(v.name+"/two IG, neither is the core", func(t *testing.T) {
			// A y B equivalentes, C distinto: sin ganador (clases 2), el paso lo dice.
			c := eqBuild(t, v, eqCore(v), eqIG(v, "a", cs(nil)), eqIG(v, "b", cs(nar("generated"))), eqIG(v, "c", eqRes("CodeSystem", tx, nil, "description", "y")))
			cf := conflictFor(t, c, KindCanonical, "CodeSystem", tx)
			if cf.DecidedBy != StepUnresolved || cf.Trace[0] != (StepTrace{Step: StepEquivalent, In: 3, Out: 2}) {
				t.Errorf("%+v", cf)
			}
		})
		t.Run(v.name+"/a tie inside one package: the first file", func(t *testing.T) {
			// Dos archivos del mismo package, equivalentes: r00.json y r01.json.
			c := eqBuild(t, v, eqCore(v), eqIG(v, "a", cs(nar("generated")), cs(nil)))
			cf := conflictFor(t, c, KindCanonical, "CodeSystem", tx)
			if cf.DecidedBy != StepEquivalent || cf.Candidates[cf.Winner].File != "r00.json" {
				t.Errorf("%+v", cf)
			}
			r, err := c.Resolve("CodeSystem", tx)
			if err != nil || r.Resource.File != "r00.json" || !strings.Contains(string(r.Resource.Raw), `"generated"`) {
				t.Errorf("Resolve = %q %v", r.Resource.File, err)
			}
		})
	}
}

// El representante y el resultado no dependen del orden de los packages ni de
// los archivos.
func TestEquivalenceDoesNotDependOnOrder(t *testing.T) {
	const tx = "http://terminology.hl7.org/CodeSystem/eq"
	for _, v := range modelVersions {
		t.Run(v.name, func(t *testing.T) {
			cs := func(text any, extra ...any) string {
				return eqRes("CodeSystem", tx, text, append([]any{"description", "x"}, extra...)...)
			}
			pub := eqIG(v, "b", cs(nar("generated")))
			pub.canonical = "http://terminology.hl7.org"
			cp := eqIG(v, "a", cs(nil))
			cp.canonical = "http://example.org"
			d := eqIG(v, "d", cs(nil), cs(nar("generated")))
			e := eqIG(v, "e", eqRes("CodeSystem", tx, nil, "description", "other"))
			c0 := eqBuild(t, v, eqCore(v, cs(nar("generated"))), cp, pub, d, e)
			set := c0.set
			base, err := NewContext(set)
			if err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprint(base.Conflicts())
			ids := make([]string, 0, len(set.packages))
			for _, p := range set.packages {
				ids = append(ids, p.ID)
			}
			byID := map[string]Package{}
			for _, p := range set.packages {
				byID[p.ID] = p
			}
			n := 0
			permute(ids, func(order []string) {
				n++
				if n%7 != 0 { // 720 permutaciones: una de cada siete basta para cubrir las posiciones
					return
				}
				perm := &Set{lock: set.lock, resources: set.resources}
				for _, id := range order {
					perm.packages = append(perm.packages, byID[id])
				}
				c, err := NewContext(perm)
				if err != nil {
					t.Fatal(err)
				}
				if got := fmt.Sprint(c.Conflicts()); got != want {
					t.Fatalf("order %v changes Conflicts():\n%s\nwant\n%s", order, got, want)
				}
				r1, _ := base.Resolve("CodeSystem", tx)
				r2, _ := c.Resolve("CodeSystem", tx)
				if r1.Package != r2.Package || r1.Resource.File != r2.Resource.File {
					t.Fatalf("order %v changes the representative: %s %s against %s %s", order, r1.Package, r1.Resource.File, r2.Package, r2.Resource.File)
				}
			})
		})
	}
}

// Resolución exacta (hallazgo 5): una sola clase con esa versión resuelve;
// varias clases siguen siendo ambiguas.
func TestEquivalenceExactVersion(t *testing.T) {
	for _, v := range modelVersions {
		t.Run(v.name, func(t *testing.T) {
			c := eqBuild(t, v, eqCore(v, eqVS(nil)), eqIG(v, "a", eqVS(nar("generated"))))
			r, err := c.Resolve("ValueSet", eqURL+"|1.0.0")
			if err != nil || r.Package != eqCoreID(v) {
				t.Errorf("Resolve(url|1.0.0) = %q, %v: want the core", r.Package, err)
			}
			if _, err := c.Resolve("ValueSet", eqURL+"|2.0.0"); !errors.Is(err, ErrNotFound) {
				t.Errorf("Resolve(url|2.0.0): %v", err)
			}
			// Una clase protegida y otra no: dos clases con la misma versión.
			c = eqBuild(t, v, eqCore(v, eqVS(nil)), eqIG(v, "a", eqVS(nar("additional"))))
			if _, err := c.Resolve("ValueSet", eqURL+"|1.0.0"); !errors.Is(err, ErrUnresolved) {
				t.Errorf("Resolve(url|1.0.0) with two classes: %v", err)
			}
			// Tres con una versión: dos equivalentes y uno distinto son dos clases.
			c = eqBuild(t, v, eqCore(v, eqVS(nil)), eqIG(v, "a", eqVS(nar("generated"))), eqIG(v, "b", eqVS(nil, "description", "z")))
			if _, err := c.Resolve("ValueSet", eqURL+"|1.0.0"); !errors.Is(err, ErrUnresolved) {
				t.Errorf("two classes of three: %v", err)
			}
			// Con otra versión de otra clase, la versión pedida elige una sola clase.
			c = eqBuild(t, v, eqCore(v, eqVS(nil)), eqIG(v, "a", eqVS(nar("generated"))), eqIG(v, "b", j("ValueSet", eqURL, "status", "active", "version", "2.0.0")))
			r, err = c.Resolve("ValueSet", eqURL+"|1.0.0")
			if err != nil || r.Package != eqCoreID(v) {
				t.Errorf("Resolve(url|1.0.0) = %q, %v", r.Package, err)
			}
		})
	}
}

// ResolveFrom (hallazgo 5): las clases se forman después de filtrar la
// visibilidad.
func TestEquivalenceResolveFromFormsTheClassesAfterTheVisibility(t *testing.T) {
	const tx = "http://terminology.hl7.org/CodeSystem/eq"
	cs := func(text any) string { return eqRes("CodeSystem", tx, text, "description", "x") }
	for _, v := range modelVersions {
		t.Run(v.name, func(t *testing.T) {
			// x (copia) e y (publicador) son equivalentes y no se ven entre sí: desde x se
			// resuelve x, aunque en la clase global el representante sería y.
			x := eqIG(v, "x", cs(nil))
			x.canonical = "http://example.org"
			y := eqIG(v, "y", cs(nar("generated")))
			y.canonical = "http://terminology.hl7.org"
			c := eqBuild(t, v, eqCore(v), x, y)
			if cf := conflictFor(t, c, KindCanonical, "CodeSystem", tx); winnerOf(cf) != "y#1.0.0" {
				t.Fatalf("global winner %q", winnerOf(cf))
			}
			for _, from := range []string{"x#1.0.0", "y#1.0.0"} {
				r, err := c.ResolveFrom(from, "CodeSystem", tx)
				if err != nil || r.Package != from {
					t.Errorf("ResolveFrom(%s) = %q, %v: want the package itself", from, r.Package, err)
				}
				r, err = c.ResolveFrom(from, "CodeSystem", tx+"|1.0.0")
				if err != nil || r.Package != from {
					t.Errorf("ResolveFrom(%s, |1.0.0) = %q, %v: want the package itself", from, r.Package, err)
				}
			}
			// z depende de x e y: ve la clase entera y elige al que no es copia.
			z := eqIG(v, "z", eqRes("CodeSystem", "http://hl7.org/fhir/CodeSystem/z", nil))
			z.deps = map[string]string{"core": v.fhir, "x": "1.0.0", "y": "1.0.0"}
			c = eqBuild(t, v, eqCore(v), x, y, z)
			r, err := c.ResolveFrom("z#1.0.0", "CodeSystem", tx)
			if err != nil || r.Package != "y#1.0.0" {
				t.Errorf("ResolveFrom(z) = %q, %v", r.Package, err)
			}
			// El mismo lock con un distinto desde una IG que ve a un tercero: dos clases.
			w := eqIG(v, "w", eqRes("CodeSystem", tx, nil, "description", "other"))
			w.deps = map[string]string{"core": v.fhir, "x": "1.0.0"}
			c = eqBuild(t, v, eqCore(v), x, w)
			if _, err := c.ResolveFrom("w#1.0.0", "CodeSystem", tx); !errors.Is(err, ErrUnresolved) {
				t.Errorf("ResolveFrom(w): %v", err)
			}
		})
	}
}

// Fragmentos: #id resuelve el recurso contenido del representante, y un
// contenido distinto separa las clases.
func TestEquivalenceFragment(t *testing.T) {
	cont := func(div string) []any {
		return []any{map[string]any{"resourceType": "ValueSet", "id": "c1", "status": "active", "description": div}}
	}
	for _, v := range modelVersions {
		t.Run(v.name, func(t *testing.T) {
			c := eqBuild(t, v, eqCore(v, eqVS(nil, "contained", cont("one"))), eqIG(v, "a", eqVS(nar("generated"), "contained", cont("one"))))
			r, err := c.Resolve("ValueSet", eqURL+"#c1")
			if err != nil || r.Package != eqCoreID(v) || r.Fragment != "c1" || !strings.Contains(string(r.Resource.Raw), `"one"`) {
				t.Errorf("Resolve(url#c1) = %+v, %v", r, err)
			}
			r, err = c.Resolve("ValueSet", eqURL+"|1.0.0#c1")
			if err != nil || r.Package != eqCoreID(v) || r.Fragment != "c1" {
				t.Errorf("Resolve(url|1.0.0#c1) = %+v, %v", r, err)
			}
			c = eqBuild(t, v, eqCore(v, eqVS(nil, "contained", cont("one"))), eqIG(v, "a", eqVS(nar("generated"), "contained", cont("two"))))
			if _, err := c.Resolve("ValueSet", eqURL+"#c1"); !errors.Is(err, ErrUnresolved) {
				t.Errorf("Resolve(url#c1) with different contained resources: %v", err)
			}
		})
	}
}

// La selección con |versión (hallazgo 5): dos definiciones equivalentes de la
// misma versión son una sola y la selección se aplica.
func TestEquivalenceVersionedSelection(t *testing.T) {
	const x, y = "http://hl7.org/fhir/SearchParameter/eq-x", "http://hl7.org/fhir/SearchParameter/eq-y"
	spRes := func(url string, text any) string {
		return eqRes("SearchParameter", url, text, "code", "q", "base", []string{"Patient"}, "type", "token", "experimental", false)
	}
	for _, v := range modelVersions {
		t.Run(v.name, func(t *testing.T) {
			core := eqCore(v, spRes(y, nil))
			a := eqIG(v, "a", spRes(x, nil))
			b := eqIG(v, "b", spRes(x, nar("generated")))
			set := func(sel string) *Context {
				reg := newMem(t, core, a, b)
				l := mustResolve(t, []string{core.id(), a.id(), b.id()}, reg, Options{})
				s, err := Open(l, reg.writeDir(t))
				if err != nil {
					t.Fatal(err)
				}
				c, err := NewContext(s, WithSelection([]Selection{{Type: "Patient", URL: sel, Source: "test"}}))
				if err != nil {
					t.Fatal(err)
				}
				return c
			}
			for _, sel := range []string{x, x + "|1.0.0"} {
				c := set(sel)
				rs := c.Selections()
				if len(rs) != 1 || !rs[0].Applied || rs[0].Diagnostic != "" {
					t.Fatalf("selection %q: %+v", sel, rs)
				}
				if got := codeURL(c, "Patient", "q"); got != x {
					t.Errorf("selection %q: (Patient, q) = %q, want %q", sel, got, x)
				}
				cf, ok := findConflict(c, "Patient", "q")
				if !ok || cf.DecidedBy != StepSelected {
					t.Errorf("selection %q: %+v", sel, cf)
				}
			}
			// La versión que no existe no se aplica.
			if rs := set(x + "|9").Selections(); len(rs) != 1 || rs[0].Applied {
				t.Errorf("selection of a missing version: %+v", rs)
			}
		})
	}
}

// eqContextIn arma el Context de los packages y devuelve la carpeta con sus .tgz.
func eqContextIn(t testing.TB, pkgs ...pkg) (*Context, string) {
	t.Helper()
	reg := newMem(t, pkgs...)
	var ids []string
	for _, p := range pkgs {
		ids = append(ids, p.id())
	}
	dir := reg.writeDir(t)
	set, err := Open(mustResolve(t, ids, reg, Options{}), dir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewContext(set)
	if err != nil {
		t.Fatal(err)
	}
	return c, dir
}

// Criterio 3: el oráculo independiente (scripts/oracle_conflicts.py, escrito desde
// narrative.html y domainresource.html, con clases y procedencia) coincide con
// Conflicts() en cientos de canónicos sintéticos: narrativas de los cuatro estados,
// con id, otros contenidos, estados, versiones y packages (el núcleo, dos IG, un
// publicador y una copia), en R4, R4B y R5.
func TestEquivalenceMatchesIndependentOracle(t *testing.T) {
	narratives := []any{
		nil, nil, nil, nar("generated"), nar("generated"), nar("generated"), nar("generated", "div", "<div xmlns=\"http://www.w3.org/1999/xhtml\">other</div>"),
		nar("extensions"), nar("additional"), nar("empty"), nar("generated", "id", "n1"),
		nar("generated", "extension", []any{map[string]any{"url": "http://example.org/x", "valueString": "y"}}),
	}
	hosts := []string{"http://hl7.org/fhir/", "http://terminology.hl7.org/"}
	for _, v := range modelVersions {
		t.Run(v.name, func(t *testing.T) {
			r := rand.New(rand.NewSource(int64(v.fhir[0])*131 + int64(v.fhir[2])))
			// Los packages: el núcleo, dos IG, un publicador (terminology.hl7.org) y una copia.
			files := make([][]string, 5)
			cases := 0
			for i := 0; i < 400; i++ {
				rt := []string{"ValueSet", "ValueSet", "CodeSystem", "Bundle"}[r.Intn(4)]
				url := fmt.Sprintf("%s%s/eq%d", hosts[r.Intn(2)], rt, i)
				k := 2 + r.Intn(3)
				for _, pi := range r.Perm(5)[:k] {
					status := []string{"active", "active", "active", "active", "active", "active", "active", "active", "active", "draft"}[r.Intn(10)]
					version := []string{"1", "1", "1", "1", "1", "1", "1", "1", "1", "2"}[r.Intn(10)]
					kv := []any{"status", status, "version", version, "description", []string{"x", "x", "x", "x", "x", "x", "x", "x", "x", "y"}[r.Intn(10)]}
					if tx := narratives[r.Intn(len(narratives))]; tx != nil {
						kv = append(kv, "text", tx)
					}
					files[pi] = append(files[pi], j(rt, url, kv...))
					if r.Intn(8) == 0 { // dos archivos del mismo package
						files[pi] = append(files[pi], j(rt, url, kv...))
					}
				}
				cases++
			}
			pub := eqIG(v, "pub", files[3]...)
			pub.canonical = "http://terminology.hl7.org"
			cp := eqIG(v, "cp", files[4]...)
			cp.canonical = "http://example.org"
			c, dir := eqContextIn(t, eqCore(v, files[0]...), eqIG(v, "a", files[1]...), eqIG(v, "b", files[2]...), pub, cp)
			by := map[Step]int{}
			for _, cf := range c.Conflicts() {
				if cf.Kind == KindCanonical {
					by[cf.DecidedBy]++
				}
			}
			t.Logf("%d canonicals; decided by %v", cases, by)
			// Que el escenario ejerza la equivalencia y no solo el resto de la cascada.
			if by[StepEquivalent] < 20 || by[StepUnresolved] < 20 || by[StepPublisher] < 5 {
				t.Errorf("the scenario is too narrow: %v", by)
			}
			compareWithOracleIn(t, c, nil, dir)
		})
	}
}

// El Context sigue siendo seguro para uso concurrente: ResolveFrom decide con las
// clases de lo visible, y el núcleo se lee una sola vez (go test -race).
func TestEquivalenceIsConcurrent(t *testing.T) {
	v := modelVersions[0]
	c := eqBuild(t, v, eqCore(v, eqVS(nil)), eqIG(v, "a", eqVS(nar("generated"))), eqIG(v, "b", eqVS(nil, "description", "z")))
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, from := range []string{"a#1.0.0", "b#1.0.0", eqCoreID(v)} {
				// b ve al núcleo y es distinto: dos clases; las otras ven una.
				if _, err := c.ResolveFrom(from, "ValueSet", eqURL); (err != nil) != (from == "b#1.0.0") {
					t.Errorf("ResolveFrom(%s): %v", from, err)
				}
				if _, err := c.Resolve("ValueSet", eqURL+"|1.0.0"); !errors.Is(err, ErrUnresolved) {
					t.Errorf("Resolve(url|1.0.0): %v", err)
				}
			}
		}()
	}
	wg.Wait()
}

// Revisión de código, ronda 1 (plan 007 §5): a falta del núcleo y de un miembro que
// no sea copia, el representante es el primero en el orden del lock, no el primero
// por nombre. Lock [core, z, a] (a depende de z): gana z, también por url|versión.
func TestEquivalenceRepresentativeFollowsTheLockOrder(t *testing.T) {
	const u = "http://terminology.hl7.org/CodeSystem/eq"
	for _, v := range modelVersions {
		t.Run(v.name, func(t *testing.T) {
			z := eqIG(v, "z", eqRes("CodeSystem", u, nil))
			z.canonical = "http://example.org"
			a := eqIG(v, "a", eqRes("CodeSystem", u, nar("generated")))
			a.canonical = "http://example.org"
			a.deps["z"] = "1.0.0"
			c := eqBuild(t, v, eqCore(v), a, z)
			if got := c.set.lock.Order; len(got) != 3 || got[1] != "z#1.0.0" || got[2] != "a#1.0.0" {
				t.Fatalf("lock order %v, want [core z a]", got)
			}
			for _, suffix := range []string{"", "|1.0.0"} {
				r, err := c.Resolve("CodeSystem", u+suffix)
				if err != nil || r.Package != "z#1.0.0" {
					t.Errorf("Resolve(%q): %q, %v; want z#1.0.0", suffix, r.Package, err)
				}
			}
			cf := conflictFor(t, c, KindCanonical, "CodeSystem", u)
			if winnerOf(cf) != "z#1.0.0" || len(cf.Candidates) != 2 {
				t.Errorf("winner %q with %d candidates, want z#1.0.0 and 2", winnerOf(cf), len(cf.Candidates))
			}
			_, _ = eqContextIn(t, eqCore(v), a, z)
		})
	}
}

// Una propiedad de nombre vacío es una propiedad: "" contra "" con otro valor no son
// equivalentes (el paso que ignora text no debe ignorar también la clave vacía).
func TestEquivalenceEmptyPropertyName(t *testing.T) {
	wantEquivalence(t, "empty property name", "ValueSet", eqURL, eqVS(nil, "", "a"), eqVS(nil, "", "b"), false)
	wantEquivalence(t, "same empty property name", "ValueSet", eqURL, eqVS(nil, "", "a"), eqVS(nil, "", "a"), true)
	wantEquivalence(t, "empty property name next to a narrative", "ValueSet", eqURL, eqVS(nil, "", "a"), eqVS(nar("generated"), "", "b"), false)
	for _, v := range modelVersions {
		_, _ = eqContextIn(t, eqCore(v, eqVS(nil, "", "a")), eqIG(v, "a", eqVS(nil, "", "b")))
	}
}

// Contrato (decisión del 04-12-2026, ADR-003 P1 (a)): los números se comparan por su
// texto, sin normalizar. 1e0 y 1E+0 son el mismo valor pero no son equivalentes: la
// regla estricta nunca une contenido que se escribe distinto y deja un conflicto
// visible. El oráculo escribe lo mismo.
func TestEquivalenceNumbersAreComparedByText(t *testing.T) {
	num := func(s string) string {
		return `{"resourceType":"ValueSet","url":"` + eqURL + `","version":"1.0.0","status":"active","extension":[{"url":"http://example.org/d","valueDecimal":` + s + `}]}`
	}
	for _, tc := range []struct {
		a, b  string
		equal bool
	}{
		{"1e0", "1E+0", false},
		{"1.0", "1.00", false},
		{"1", "1.0", false},
		{"10", "1e1", false},
		{"1e0", "1e0", true},
		{"0.10", "0.10", true},
	} {
		wantEquivalence(t, "number "+tc.a+" "+tc.b, "ValueSet", eqURL, num(tc.a), num(tc.b), tc.equal)
	}
	for _, v := range modelVersions {
		_, _ = eqContextIn(t, eqCore(v, num("1e0")), eqIG(v, "a", num("1E+0")))
	}
}

// El oráculo independiente escribe lo mismo que Conflicts() en los tres casos de la
// ronda 1 del code review: el representante por el orden del lock (sus argumentos),
// la clave vacía y los números por su texto.
func TestEquivalenceReviewCasesMatchTheOracle(t *testing.T) {
	const u = "http://terminology.hl7.org/CodeSystem/eq"
	num := func(s string) string {
		return `{"resourceType":"ValueSet","url":"` + eqURL + `","version":"1.0.0","status":"active","extension":[{"url":"http://example.org/d","valueDecimal":` + s + `}]}`
	}
	for _, v := range modelVersions {
		z := eqIG(v, "z", eqRes("CodeSystem", u, nil))
		z.canonical = "http://example.org"
		a := eqIG(v, "a", eqRes("CodeSystem", u, nar("generated")))
		a.canonical = "http://example.org"
		a.deps["z"] = "1.0.0"
		for name, pkgs := range map[string][]pkg{
			"lock order":  {eqCore(v), a, z},
			"empty key":   {eqCore(v, eqVS(nil, "", "a")), eqIG(v, "a", eqVS(nil, "", "b"))},
			"number text": {eqCore(v, num("1e0")), eqIG(v, "a", num("1E+0"))},
		} {
			t.Run(v.name+"/"+name, func(t *testing.T) {
				c, dir := eqContextIn(t, pkgs...)
				compareWithOracleIn(t, c, nil, dir)
			})
		}
	}
}
