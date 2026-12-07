package fhirpkg

import "testing"

// Plan 007, P2 y criterio 5: la cardinalidad del elemento raíz del snapshot
// (elementdefinition.html: todo ElementDefinition declara min y max; el primero
// del snapshot es el del tipo mismo, structuredefinition.html «snapshot»). Los
// valores son los que escribe cada SD sintético; los tipos de recurso, de datos y
// abstractos responden igual. Cada caso corre en R4, R4B y R5.
func TestModelRootCardinality(t *testing.T) {
	for _, v := range modelVersions {
		t.Run(v.name, func(t *testing.T) {
			root := func(name, kind, parent string, abstract bool, lo int, hi string, kv ...any) string {
				return tsd(v, name, kind, parent, abstract, with(el(name, lo, hi), kv...))
			}
			c := buildModelFixture(t, v,
				root("RootMany", "resource", "DomainResource", false, 0, "*"),
				root("RootOpt", "resource", "DomainResource", false, 0, "1"),
				root("RootOne", "resource", "DomainResource", false, 1, "1", "isSummary", true, "isModifier", true),
				root("RootTwo", "complex-type", "Element", false, 2, "5"),
				root("RootAbstract", "complex-type", "Element", true, 1, "1"),
				root("RootPrim", "primitive-type", "Element", false, 0, "1"),
				// Un perfil: su type es RootOne, pero no define un tipo y su raíz no se lee.
				j("StructureDefinition", sdBase+"profile-of-root-one", "kind", "resource", "derivation", "constraint", "type", "RootOne",
					"baseDefinition", sdBase+"RootOne", "status", "active", "version", v.fhir,
					"snapshot", map[string]any{"element": []any{el("RootOne", 0, "3")}}),
				// Un modelo lógico no es un tipo.
				root("RootLogical", "logical", "Element", false, 1, "1"))
			m := c.Model()
			for _, tc := range []struct {
				path     string
				min, max int
			}{
				{"RootMany", 0, Unbounded}, {"RootOpt", 0, 1}, {"RootOne", 1, 1}, {"RootTwo", 2, 5}, {"RootAbstract", 1, 1}, {"RootPrim", 0, 1},
				// Los de la fixture, por tipo de recurso, de datos y abstracto.
				{"Patient", 0, Unbounded}, {"Observation", 0, Unbounded}, {"DomainResource", 0, Unbounded}, {"Resource", 0, Unbounded},
				{"Element", 0, Unbounded}, {"Quantity", 0, Unbounded}, {"date", 0, Unbounded},
			} {
				if min, max, ok := m.Cardinality(tc.path); !ok || min != tc.min || max != tc.max {
					t.Errorf("Cardinality(%s) = %d..%d %v, want %d..%d", tc.path, min, max, ok, tc.min, tc.max)
				}
			}
			// Lo que no es un tipo del modelo no responde, y el perfil no pisa a su tipo.
			for _, p := range []string{"RootLogical", "profile-of-root-one", "SimpleQuantity", "Nope"} {
				if _, _, ok := m.Cardinality(p); ok {
					t.Errorf("Cardinality(%s) is known", p)
				}
			}
			// IsSummary e IsModifier de la raíz no cambian: el modelo no los guarda.
			if m.IsSummary("RootOne") || m.IsModifier("RootOne") {
				t.Error("the root has isSummary or isModifier")
			}
			// Los elementos hijos siguen igual.
			if min, max, ok := m.Cardinality("Patient.name"); !ok || min != 0 || max != Unbounded {
				t.Errorf("Patient.name = %d..%d %v", min, max, ok)
			}
		})
	}
}
