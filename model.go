package fhirpkg

import (
	"sort"
	"strings"
)

// Model es el modelo de tipos de una versión de FHIR, construido desde los
// StructureDefinition ganadores del Context (plan 003). Es inmutable y seguro
// para uso concurrente. Implementa por tipado estructural las interfaces de
// gofhir/fhirpath (Model, VersionedModel, TypeRegistry, ElementOrder y
// FHIRTypes) sin importarlas.
//
// Los slices que devuelve son del modelo: el llamador no los modifica.
type Model struct {
	version   string
	types     map[string]typeInfo
	names     []string // los tipos, ordenados
	choices   map[string][]string
	pathType  map[string]string
	refs      map[string][]string
	elsewhere map[string]string
	children  map[string][]string
	fhirType  map[string]string
	card      map[string]cardinality
	summary   map[string]bool    // plan 005: los caminos con isSummary verdadero
	modifier  map[string]bool    // plan 005: los caminos con isModifier verdadero
	binding   map[string]Binding // plan 006: los caminos con binding
	norm      normState          // plan 004: la caché del normalizador
}

type typeInfo struct {
	parent    string
	resource  bool
	primitive bool
}

type cardinality struct{ min, max int32 }

// Unbounded es el max de Cardinality cuando el elemento no tiene tope («*»).
const Unbounded = -1

// FHIRVersion es el fhirVersion del núcleo del lock.
func (m *Model) FHIRVersion() string { return m.version }

// HasType informa si el nombre es un tipo que define algún StructureDefinition
// ganador (plan 003 §3.2, regla 1): primitivos, complejos, recursos y los
// abstractos de la herencia. Distingue mayúsculas.
func (m *Model) HasType(typeName string) bool {
	_, ok := m.types[typeName]
	return ok
}

// IsResource informa si el tipo es de kind resource y no es abstracto.
func (m *Model) IsResource(typeName string) bool { return m.types[typeName].resource }

// IsPrimitive informa si el tipo es un tipo primitivo de FHIR: el
// StructureDefinition es de kind primitive-type (plan 004, D6). Los tipos del
// sistema de FHIRPath (System.String...) no son tipos del modelo y dan false,
// igual que un nombre desconocido.
func (m *Model) IsPrimitive(typeName string) bool { return m.types[typeName].primitive }

// ParentType es el tipo del StructureDefinition de baseDefinition, o "" si el
// tipo no existe o no tiene base.
func (m *Model) ParentType(typeName string) string { return m.types[typeName].parent }

// IsSubtype informa si child es parent o desciende de él por baseDefinition.
func (m *Model) IsSubtype(child, parent string) bool {
	for cur := child; cur != ""; cur = m.types[cur].parent {
		if cur == parent {
			return true
		}
	}
	return false
}

// ChoiceTypes son los códigos de tipo de un elemento con varios tipos, dado su
// camino sin el sufijo ("Observation.value"), en el orden del snapshot. Es nil
// si el camino no es un elemento de ese tipo.
func (m *Model) ChoiceTypes(path string) []string { return m.choices[path] }

// TypeOf es el código de tipo único del elemento. Un elemento con varios tipos
// se pide por su variante ("Observation.valueQuantity"). Es "" si el camino no
// existe o el elemento tiene varios tipos sin variante.
func (m *Model) TypeOf(path string) string { return m.pathType[path] }

// ReferenceTargets son los tipos de destino de un elemento de referencia o
// canónico: el tipo del StructureDefinition de cada targetProfile, en orden y
// sin repetir. Para un elemento con varios tipos, se pide la variante.
func (m *Model) ReferenceTargets(path string) []string { return m.refs[path] }

// ResolvePath devuelve el camino al que apunta el contentReference del
// elemento, o el mismo camino si no redirige.
func (m *Model) ResolvePath(path string) string {
	if to, ok := m.elsewhere[path]; ok {
		return to
	}
	return path
}

// ChildElements son los nombres de los hijos de un tipo o de un elemento, en el
// orden del snapshot; un elemento con varios tipos conserva su sufijo. Es nil
// si el camino no tiene hijos conocidos.
func (m *Model) ChildElements(path string) []string { return m.children[path] }

// FHIRTypeOf es el tipo FHIR de un elemento cuyo código es un tipo del sistema
// de FHIRPath, según la extensión fhir-type; "" si no la tiene. El value de un
// primitivo no figura.
func (m *Model) FHIRTypeOf(path string) string { return m.fhirType[path] }

// Cardinality son el min y el max del elemento; max es Unbounded si no tiene
// tope. Un elemento con varios tipos responde tanto por su camino sin sufijo
// como por cada variante. El nombre de un tipo del modelo responde con el min y el
// max del elemento raíz de su snapshot, tal como los declara (plan 007: 0..* en
// casi todos; R5 declara 1..1 en CanonicalResource y MetadataResource). Un perfil
// o un modelo lógico no son tipos del modelo y no responden. IsSummary e
// IsModifier no cambian: la raíz no los tiene. ok es false si el camino no tiene
// cardinalidad.
func (m *Model) Cardinality(path string) (minCard, maxCard int, ok bool) {
	c, ok := m.card[path]
	return int(c.min), int(c.max), ok
}

// IsSummary informa si el elemento tiene ElementDefinition.isSummary verdadero
// en el snapshot del tipo que lo define (plan 005): el de un hijo de un tipo de
// datos está en el tipo ("HumanName.family"), no en el elemento que lo usa. Un
// elemento con varios tipos responde por su camino sin sufijo y por cada
// variante, como Cardinality. Es false si el camino no existe.
func (m *Model) IsSummary(path string) bool { return m.summary[path] }

// IsModifier informa si el elemento tiene ElementDefinition.isModifier
// verdadero (plan 005); se lee igual que IsSummary.
func (m *Model) IsModifier(path string) bool { return m.modifier[path] }

// Binding es el binding de un elemento: la fuerza y el ValueSet tal como los
// declara el snapshot.
type Binding struct {
	// Strength es ElementDefinition.binding.strength (required, extensible,
	// preferred o example), tal como viene.
	Strength string
	// ValueSet es ElementDefinition.binding.valueSet literal, con |versión si la
	// trae; vacío si el binding no lo declara (es 0..1). El modelo no lo resuelve:
	// si existe o está resuelto lo decide quien lo usa con Context.Resolve.
	ValueSet string
}

// Binding devuelve la fuerza y el ValueSet del binding del elemento, por su
// camino tal como lo escribe el snapshot (plan 006, P4). ok es false si el
// elemento no tiene binding o el camino no es uno del snapshot: un elemento de
// varios tipos se pide con [x] ("UsageContext.value[x]"), y su variante
// ("UsageContext.valueCodeableConcept") o el nombre sin sufijo no tienen binding.
// Un elemento con contentReference trae el binding del elemento referido, y lo
// mismo sus descendientes a cualquier profundidad (elementdefinition.html: el
// destino aporta «all the rules ... including ... bindings»): el camino se
// normaliza segmento a segmento y cada prefijo con contentReference se cambia por
// su destino, de modo que "Questionnaire.item.item.item.type" es el de
// "Questionnaire.item.type". Los perfiles quedan fuera: el modelo es el de los
// tipos base.
func (m *Model) Binding(path string) (strength, valueSet string, ok bool) {
	b, ok := m.binding[m.redirect(path)]
	return b.Strength, b.ValueSet, ok
}

// redirect reemplaza cada prefijo del camino que tenga contentReference por su
// destino. Recorre los segmentos una sola vez, sin recursión: cada paso consume
// un segmento, así que termina aunque los destinos formen ciclos de tipos.
func (m *Model) redirect(path string) string {
	if len(m.elsewhere) == 0 {
		return path
	}
	var acc string
	for i, seg := range strings.Split(path, ".") {
		if i == 0 {
			acc = seg
			continue
		}
		acc += "." + seg
		if to, ok := m.elsewhere[acc]; ok {
			acc = to
		}
	}
	return acc
}

// Types son los nombres de los tipos, ordenados. Es una copia.
func (m *Model) Types() []string { return append([]string(nil), m.names...) }

// Paths son todos los caminos y nombres de tipo que el modelo conoce en alguna
// de sus tablas, ordenados. Sirve a las comparaciones, no a la evaluación.
func (m *Model) Paths() []string {
	seen := map[string]struct{}{}
	add := func(k string) { seen[k] = struct{}{} }
	for k := range m.types {
		add(k)
	}
	for k := range m.choices {
		add(k)
	}
	for k := range m.pathType {
		add(k)
	}
	for k := range m.refs {
		add(k)
	}
	for k := range m.elsewhere {
		add(k)
	}
	for k := range m.children {
		add(k)
	}
	for k := range m.fhirType {
		add(k)
	}
	for k := range m.card {
		add(k)
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Model devuelve el modelo de tipos del Set. Se construyó en NewContext.
func (c *Context) Model() *Model { return c.model }
