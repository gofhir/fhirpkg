package fhirpkg

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Plan 006, criterio 6 (P4). Los escenarios sintéticos corren en R4, R4B y R5 y
// sus valores salen de elementdefinition.html (binding.strength y
// binding.valueSet, contentReference y eld-5), escritos a mano. Los casos con los
// núcleos reales citan el elemento de su StructureDefinition, y el oráculo
// independiente (scripts/binding_oracle.py) compara todos los caminos.

func bnd(strength, vs string) map[string]any {
	m := map[string]any{"strength": strength}
	if vs != "" {
		m["valueSet"] = vs
	}
	return m
}

// bindingTypes es un tipo sintético con un binding de cada forma que el contrato
// distingue: con versión, sin versión, sin valueSet, en un [x], en un elemento
// anidado que otro toma por contentReference y en una rebanada.
func bindingTypes(v modelVersion) []string {
	vsBase := "http://example.org/ValueSet/"
	return []string{
		tsd(v, "Bnd", "complex-type", "Element", false,
			el("Bnd", 0, "*"),
			with(el("Bnd.status", 1, "1", ty("code")), "binding", bnd("required", vsBase+"status|"+v.fhir)),
			// Una rebanada del elemento con otro binding no cambia el del elemento.
			with(el("Bnd.status", 1, "1", ty("code")), "id", "Bnd.status:other", "sliceName", "other", "binding", bnd("extensible", vsBase+"other")),
			with(el("Bnd.kind", 0, "1", ty("code")), "binding", bnd("extensible", vsBase+"kind")),
			with(el("Bnd.novs", 0, "1", ty("code")), "binding", bnd("example", "")),
			el("Bnd.plain", 0, "1", ty("code")),
			with(el("Bnd.value[x]", 0, "1", ty("Quantity"), ty("CodeableConcept"), ty("string")), "binding", bnd("preferred", vsBase+"value")),
			with(el("Bnd.coded", 0, "1", ty("CodeableConcept")), "binding", bnd("required", vsBase+"coded")),
			with(el("Bnd.again", 0, "1"), "contentReference", "#Bnd.coded"),
			el("Bnd.item", 0, "*", ty("BackboneElement")),
			with(el("Bnd.item.code", 0, "1", ty("code")), "binding", bnd("required", vsBase+"item-code|1.2.3")),
			with(el("Bnd.item.sub[x]", 0, "1", ty("string"), ty("integer")), "binding", bnd("example", vsBase+"sub")),
			el("Bnd.item.note", 0, "1", ty("string")),
			with(el("Bnd.item.item", 0, "*"), "contentReference", "#Bnd.item"),
			// Sintético (H7): la forma url#ruta de R5.
			with(el("Bnd.other", 0, "*"), "contentReference", sdBase+"Bnd#Bnd.item")),
	}
}

func TestModelBinding(t *testing.T) {
	const vs = "http://example.org/ValueSet/"
	for _, v := range modelVersions {
		t.Run(v.name, func(t *testing.T) {
			m := buildModelFixture(t, v, bindingTypes(v)...).Model()
			cases := []struct {
				path, strength, valueSet string
				ok                       bool
			}{
				// valueSet literal, con la versión que traiga.
				{"Bnd.status", "required", vs + "status|" + v.fhir, true},
				{"Bnd.kind", "extensible", vs + "kind", true},
				// Con binding y sin valueSet (es 0..1): ok y valueSet vacío.
				{"Bnd.novs", "example", "", true},
				// Sin binding: ok es false.
				{"Bnd.plain", "", "", false},
				{"Bnd.item", "", "", false},
				{"Bnd", "", "", false},
				{"Bnd.nope", "", "", false},
				{"Nope.x", "", "", false},
				// Un [x] se pide con [x]: la variante y el nombre sin sufijo no tienen.
				{"Bnd.value[x]", "preferred", vs + "value", true},
				{"Bnd.valueCodeableConcept", "", "", false},
				{"Bnd.valueQuantity", "", "", false},
				{"Bnd.value", "", "", false},
				// contentReference: el elemento trae el binding del referido...
				{"Bnd.again", "required", vs + "coded", true},
				// ...y sus descendientes, los del descendiente del referido, [x] incluido.
				{"Bnd.item.item", "", "", false},
				{"Bnd.item.item.code", "required", vs + "item-code|1.2.3", true},
				{"Bnd.item.item.sub[x]", "example", vs + "sub", true},
				{"Bnd.item.item.note", "", "", false},
				{"Bnd.item.item.sub", "", "", false},
				// A cualquier profundidad (1, 2 y 3 niveles de recursión).
				{"Bnd.item.item.item.code", "required", vs + "item-code|1.2.3", true},
				{"Bnd.item.item.item.item.code", "required", vs + "item-code|1.2.3", true},
				{"Bnd.item.item.item.item.item.sub[x]", "example", vs + "sub", true},
				{"Bnd.item.item.item.item.note", "", "", false},
				{"Bnd.item.item.item.item", "", "", false},
				// Un contentReference hacia un elemento de otra rama, también anidado.
				{"Bnd.other.item.code", "required", vs + "item-code|1.2.3", true},
				{"Bnd.other.item.item.item.sub[x]", "example", vs + "sub", true},
				{"Bnd.other.item.note", "", "", false},
				{"Bnd.other.code", "required", vs + "item-code|1.2.3", true},
				{"Bnd.other.sub[x]", "example", vs + "sub", true},
				// Los de un elemento no se pasan al contentReference de otro nivel.
				{"Bnd.item.code", "required", vs + "item-code|1.2.3", true},
			}
			for _, tc := range cases {
				s, set, ok := m.Binding(tc.path)
				if s != tc.strength || set != tc.valueSet || ok != tc.ok {
					t.Errorf("Binding(%q) = %q, %q, %v; want %q, %q, %v", tc.path, s, set, ok, tc.strength, tc.valueSet, tc.ok)
				}
			}
			// Una rebanada no es un elemento: su binding no reemplaza al del elemento
			// y no hay camino con «:».
			if _, set, _ := m.Binding("Bnd.status"); strings.Contains(set, "other") {
				t.Errorf("a slice replaced the binding of its element: %q", set)
			}
			if _, _, ok := m.Binding("Bnd.status:other"); ok {
				t.Error("a slice path has a binding")
			}
			// Los perfiles no entran: el del fixture (vitalsigns-patient) no cambia el
			// modelo de tipos base.
			if _, _, ok := m.Binding("Patient.name"); ok {
				t.Error("Patient.name has no binding in the base type")
			}
		})
	}
}

// eld-5: un elemento con contentReference no puede tener binding propio; un
// binding sin strength es incompleto (binding.strength es 1..1). Ninguno
// construye el modelo.
func TestModelBindingBrokenDefinitionsAreErrors(t *testing.T) {
	for _, v := range modelVersions {
		bad := func(elems ...map[string]any) string {
			return j("StructureDefinition", "http://example.org/fhir/StructureDefinition/Bad", "kind", "complex-type", "type", "Bad", "abstract", false,
				"derivation", "specialization", "baseDefinition", sdBase+"Element", "status", "active", "version", v.fhir,
				"snapshot", map[string]any{"element": elems})
		}
		root := el("Bad", 0, "*")
		cases := []struct {
			name, sd, want string
		}{
			{"a content reference with its own binding", bad(root, el("Bad.a", 0, "*", ty("BackboneElement")),
				with(el("Bad.b", 0, "*"), "contentReference", "#Bad.a", "binding", bnd("required", "http://example.org/vs"))), "eld-5"},
			{"a binding without strength", bad(root, with(el("Bad.a", 0, "1", ty("code")), "binding", map[string]any{"valueSet": "http://example.org/vs"})), "no strength"},
		}
		for _, tc := range cases {
			t.Run(v.name+"/"+tc.name, func(t *testing.T) {
				_, err := tryCtx(t, mcore(v, append(fixture(v), tc.sd)...))
				wantErr(t, err, tc.want, "Bad")
			})
		}
	}
}

// El Model no depende del orden de los recursos, también con binding: se
// compara el mismo dump que usa TestModelDoesNotDependOnOrder, que lleva el
// binding de cada camino.
func TestModelBindingDoesNotDependOnOrder(t *testing.T) {
	for _, v := range modelVersions {
		t.Run(v.name, func(t *testing.T) {
			rs := append(fixture(v), bindingTypes(v)...)
			want := dump(buildModelFixture(t, v, bindingTypes(v)...).Model())
			if !strings.Contains(want, "binding Bnd.item.code") {
				t.Fatal("the dump has no own binding")
			}
			rev := make([]string, len(rs))
			for i, r := range rs {
				rev[len(rs)-1-i] = r
			}
			c, err := tryCtx(t, mcore(v, rev...))
			if err != nil {
				t.Fatal(err)
			}
			if got := dump(c.Model()); got != want {
				t.Error("the model changed with the order of the resources")
			}
		})
	}
}

// Casos de los núcleos con la cita del elemento de su StructureDefinition
// (package/StructureDefinition-*.json: el elemento, su binding.strength y su
// binding.valueSet, leídos del JSON con un script, no corriendo este código).
func TestRealBindingSpecCases(t *testing.T) {
	type bc struct{ path, strength, valueSet string }
	vsv := func(name, ver string) string { return "http://hl7.org/fhir/ValueSet/" + name + "|" + ver }
	for _, rc := range realCases {
		t.Run(rc.lock, func(t *testing.T) {
			c, _ := realContext(t, rc.lock)
			m := c.Model()
			fv := c.set.lock.FHIRVersion
			cases := []bc{
				// Money.currency: required, currencies|<versión> (Money, snapshot).
				{"Money.currency", "required", vsv("currencies", fv)},
				// Observation.status: required, observation-status|<versión>.
				{"Observation.status", "required", vsv("observation-status", fv)},
				// Observation.code: example, observation-codes (sin versión).
				{"Observation.code", "example", "http://hl7.org/fhir/ValueSet/observation-codes"},
				// UsageContext.value[x]: example, use-context; el [x] se pide con [x].
				{"UsageContext.value[x]", "example", "http://hl7.org/fhir/ValueSet/use-context"},
				{"Quantity.comparator", "required", vsv("quantity-comparator", fv)},
				// Questionnaire.item.type y, por el contentReference de
				// Questionnaire.item.item (#Questionnaire.item), el mismo binding.
				{"Questionnaire.item.type", "required", vsv("item-type", fv)},
				{"Questionnaire.item.item.type", "required", vsv("item-type", fv)},
				// P4: a cualquier profundidad.
				{"Questionnaire.item.item.item.type", "required", vsv("item-type", fv)},
				{"Questionnaire.item.item.item.item.type", "required", vsv("item-type", fv)},
			}
			for _, tc := range cases {
				s, vs, ok := m.Binding(tc.path)
				if !ok || s != tc.strength || vs != tc.valueSet {
					t.Errorf("Binding(%s) = %q, %q, %v; want %q, %q", tc.path, s, vs, ok, tc.strength, tc.valueSet)
				}
			}
			for _, p := range []string{"UsageContext.valueCodeableConcept", "UsageContext.value", "Observation.value[x]", "Observation.valueQuantity", "Observation.subject", "Nope.nope"} {
				if _, _, ok := m.Binding(p); ok {
					t.Errorf("Binding(%s) has a binding", p)
				}
			}
		})
	}
}

// Oráculo independiente (plan 006, criterio 6): scripts/binding_oracle.py lee el
// package del núcleo sin pasar por fhirpkg, recorre todos los elementos y aplica
// la regla de contentReference de forma independiente; el modelo debe coincidir
// exacto, en los dos sentidos.
func TestRealBindingOracle(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	dir := packagesDir(t)
	for _, rc := range realCases {
		t.Run(rc.lock, func(t *testing.T) {
			c, _ := realContext(t, rc.lock)
			m := c.Model()
			name, version, _ := strings.Cut(c.set.lock.Core, "#")
			out, err := exec.CommandContext(t.Context(), py, "-I", filepath.Join("scripts", "binding_oracle.py"), filepath.Join(dir, name+"-"+version+".tgz")).Output()
			if err != nil {
				t.Fatalf("binding_oracle.py: %v", err)
			}
			want := map[string]Binding{}
			expanded := map[string]Binding{}
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				f := strings.Split(line, "\t")
				if len(f) != 4 || (f[0] != "bind" && f[0] != "expand") {
					t.Fatalf("binding_oracle.py: unexpected line %q", line)
				}
				if f[0] == "bind" {
					want[f[1]] = Binding{Strength: f[2], ValueSet: f[3]}
				} else {
					expanded[f[1]] = Binding{Strength: f[2], ValueSet: f[3]}
				}
			}
			if len(want) < 1000 {
				t.Fatalf("the oracle lists only %d bindings", len(want))
			}
			for p, w := range want {
				if s, vs, ok := m.Binding(p); !ok || s != w.Strength || vs != w.ValueSet {
					t.Errorf("Binding(%s) = %q, %q, %v; the oracle says %+v", p, s, vs, ok, w)
				}
			}
			// Los binding propios coinciden en los dos sentidos.
			for p := range m.binding {
				if _, ok := want[p]; !ok {
					t.Errorf("the model has a binding at %s that the oracle lacks", p)
				}
			}
			// Los caminos expandidos por contentReference, hasta 3 niveles.
			if len(expanded) < 10 {
				t.Fatalf("the oracle lists only %d expanded paths", len(expanded))
			}
			deep := 0
			for p, w := range expanded {
				if s, vs, ok := m.Binding(p); !ok || s != w.Strength || vs != w.ValueSet {
					t.Errorf("Binding(%s) = %q, %q, %v; the oracle says %+v", p, s, vs, ok, w)
				}
				if strings.Count(p, ".item.item.item.") > 0 {
					deep++
				}
			}
			t.Logf("%s: %d bindings, %d expanded (%d with 3 levels of recursion)", rc.lock, len(want), len(expanded), deep)
		})
	}
}
