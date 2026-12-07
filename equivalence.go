package fhirpkg

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// Equivalencia de candidatos a un mismo canónico (plan 007, ADR-003 paso 2).
// Dos candidatos del mismo tipo, URL y versión son equivalentes en dos casos:
//
//   - identidad: sus JSON son iguales. El orden de las claves de un objeto no
//     cuenta (json.html); el de un array sí. Vale sea cual sea la narrativa, porque
//     no hay información distinta que proteger.
//   - narrativa generada: sus JSON son iguales después de quitar el elemento text
//     de la raíz, y en cada uno ese text está ausente o es un Narrative con status
//     generated que solo lleva status y div. narrative.html: una narrativa
//     generada lo es «entirely generated from the core elements in the content»,
//     es una vista del resto del recurso y no agrega información; las otras formas
//     (extensions, additional, empty) sí pueden agregarla, y Narrative.id y
//     Narrative.extension (Element) pueden llevar información propia. No se quita
//     nada recursivamente: el text de un recurso contenido o de otro elemento
//     cuenta. Solo los tipos que declaran DomainResource.text en el núcleo (un
//     Bundle, un Binary o un Parameters no lo tienen) usan este segundo caso.
//
// La equivalencia es una relación de equivalencia: forma clases.

// jsonObject es un objeto JSON de primer nivel: cada valor es un trozo del texto
// original, sin leer ni copiar.
type jsonObject map[string]json.RawMessage

// readObject parte un objeto JSON válido en sus miembros sin reservar memoria para
// los valores: se llama sobre recursos enteros (hasta varios MB), y casi siempre
// basta comparar los trozos byte a byte.
func readObject(raw []byte) (jsonObject, bool) {
	i := skipSpace(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return nil, false
	}
	i = skipSpace(raw, i+1)
	o := jsonObject{}
	if i < len(raw) && raw[i] == '}' {
		return o, skipSpace(raw, i+1) == len(raw)
	}
	for {
		k, v, next, ok := readMember(raw, i)
		if !ok {
			return nil, false
		}
		o[k] = v
		i = skipSpace(raw, next)
		if i >= len(raw) {
			return nil, false
		}
		switch raw[i] {
		case ',':
			i = skipSpace(raw, i+1)
		case '}':
			return o, skipSpace(raw, i+1) == len(raw)
		default:
			return nil, false
		}
	}
}

// readMember lee la clave y el valor que empiezan en i, y devuelve el índice que
// sigue al valor.
func readMember(raw []byte, i int) (key string, value []byte, next int, ok bool) {
	if i >= len(raw) || raw[i] != '"' {
		return "", nil, 0, false
	}
	end, ok := skipString(raw, i)
	if !ok {
		return "", nil, 0, false
	}
	if q := raw[i:end]; bytes.IndexByte(q, '\\') < 0 {
		key = string(q[1 : len(q)-1])
	} else if json.Unmarshal(q, &key) != nil {
		return "", nil, 0, false
	}
	i = skipSpace(raw, end)
	if i >= len(raw) || raw[i] != ':' {
		return "", nil, 0, false
	}
	i = skipSpace(raw, i+1)
	vend, ok := skipValue(raw, i)
	if !ok {
		return "", nil, 0, false
	}
	return key, raw[i:vend], vend, true
}

func skipSpace(raw []byte, i int) int {
	for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
		i++
	}
	return i
}

// skipString devuelve el índice que sigue a la cadena que empieza en i.
func skipString(raw []byte, i int) (int, bool) {
	for j := i + 1; j < len(raw); j++ {
		switch raw[j] {
		case '\\':
			j++
		case '"':
			return j + 1, true
		}
	}
	return 0, false
}

// skipValue devuelve el índice que sigue al valor que empieza en i.
func skipValue(raw []byte, i int) (int, bool) {
	if i >= len(raw) {
		return 0, false
	}
	switch raw[i] {
	case '"':
		return skipString(raw, i)
	case '{', '[':
		depth := 0
		for j := i; j < len(raw); j++ {
			switch raw[j] {
			case '"':
				end, ok := skipString(raw, j)
				if !ok {
					return 0, false
				}
				j = end - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return j + 1, true
				}
			}
		}
		return 0, false
	}
	j := i
	for j < len(raw) && !strings.ContainsRune(",}] \t\n\r", rune(raw[j])) {
		j++
	}
	return j, j > i
}

// sameJSON dice si dos valores JSON son iguales: sin importar el orden de las
// claves ni los espacios, y con el orden de los arrays y la precisión de los
// números (json.html: «1.0» y «1.00» son decimales distintos).
func sameJSON(a, b json.RawMessage) bool {
	if bytes.Equal(a, b) {
		return true
	}
	va, ok := decodeExact(a)
	if !ok {
		return false
	}
	vb, ok := decodeExact(b)
	return ok && reflect.DeepEqual(va, vb)
}

func decodeExact(raw []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	return v, true
}

// sameObjects compara dos objetos sin mirar la clave skip (vacía: ninguna). Mira
// primero los valores más cortos: lo normal es que dos recursos distintos difieran
// en un campo corto (version, date), y no hace falta leer sus listas largas.
func sameObjects(a, b jsonObject, skip string) bool {
	if countWithout(a, skip) != countWithout(b, skip) {
		return false
	}
	keys := make([]string, 0, len(a))
	for k := range a {
		if skip == "" || k != skip {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(x, y string) int {
		if d := len(a[x]) - len(a[y]); d != 0 {
			return d
		}
		return strings.Compare(x, y)
	})
	for _, k := range keys {
		vb, ok := b[k]
		if !ok || !sameJSON(a[k], vb) {
			return false
		}
	}
	return true
}

func countWithout(o jsonObject, skip string) int {
	n := len(o)
	if _, ok := o[skip]; ok && skip != "" {
		n--
	}
	return n
}

// narrativeAddsNothing dice si el text de la raíz de o no agrega nada a los datos:
// está ausente, o es un Narrative con status generated que solo lleva status y div.
func narrativeAddsNothing(o jsonObject) bool {
	raw, ok := o[narrativeText]
	if !ok {
		return true
	}
	n, ok := readObject(raw)
	if !ok {
		return false
	}
	for k := range n {
		if k != narrativeStatus && k != narrativeDiv {
			return false
		}
	}
	var st string
	if err := json.Unmarshal(n[narrativeStatus], &st); err != nil {
		return false
	}
	return st == narrativeGenerated
}

// carriesText dice si el núcleo del lock define el tipo con DomainResource.text:
// su StructureDefinition (que no es un perfil) trae el elemento Tipo.text. Se lee
// una vez, la primera vez que hace falta.
func (c *Context) carriesText(rt string) bool {
	c.textOnce.Do(func() {
		c.textTypes = map[string]bool{}
		for i := range c.set.resources[c.core] {
			r := &c.set.resources[c.core][i]
			if r.ResourceType != typeStructureDefinition {
				continue
			}
			var d struct {
				Type       string `json:"type"`
				Derivation string `json:"derivation"`
				Snapshot   struct {
					Element []struct {
						Path string `json:"path"`
					} `json:"element"`
				} `json:"snapshot"`
			}
			if err := json.Unmarshal(r.Raw, &d); err != nil || d.Type == "" || d.Derivation == derivationConstraint {
				continue
			}
			want := d.Type + "." + narrativeText
			for _, e := range d.Snapshot.Element {
				if e.Path == want {
					c.textTypes[d.Type] = true
					break
				}
			}
		}
	})
	return c.textTypes[rt]
}

// classes agrupa los candidatos en clases de equivalencia, en el orden de su
// primer miembro; dentro de una clase conservan el orden de cs.
func (c *Context) classes(rt string, cs []*cand) [][]*cand {
	objs := make([]jsonObject, len(cs))
	read := make([]bool, len(cs))
	object := func(i int) jsonObject {
		if !read[i] {
			objs[i], _ = readObject(cs[i].res.Raw)
			read[i] = true
		}
		return objs[i]
	}
	var classes [][]*cand
	var heads []int // índice en cs del primer miembro de cada clase
	for i, cd := range cs {
		placed := false
		for k, h := range heads {
			if c.equivalent(rt, cs[h], cd, func() (jsonObject, jsonObject) { return object(h), object(i) }) {
				classes[k] = append(classes[k], cd)
				placed = true
				break
			}
		}
		if !placed {
			classes = append(classes, []*cand{cd})
			heads = append(heads, i)
		}
	}
	return classes
}

func (c *Context) equivalent(rt string, a, b *cand, objects func() (jsonObject, jsonObject)) bool {
	if bytes.Equal(a.res.Raw, b.res.Raw) {
		return true
	}
	// Los campos que la cascada ya leyó deben coincidir en cualquier equivalente (el
	// text no los toca): descarta sin leer los dos recursos enteros.
	if a.res.Version != b.res.Version || a.info != nil && b.info != nil &&
		(a.info.status != b.info.status || a.info.lastUpdated != b.info.lastUpdated) {
		return false
	}
	oa, ob := objects()
	if oa == nil || ob == nil {
		return false
	}
	if sameObjects(oa, ob, "") {
		return true
	}
	// Lo más barato primero: el núcleo solo se lee si todo lo demás coincide.
	return narrativeAddsNothing(oa) && narrativeAddsNothing(ob) && sameObjects(oa, ob, narrativeText) && c.carriesText(rt)
}

// representative elige el miembro de una clase que representa a la clase: el del
// núcleo del lock, si está; si no, uno que no sea copia; y si no, el primero. Los
// empates se resuelven por la posición del package en el orden del lock y después
// por archivo, así que no depende del orden de entrada ni del nombre del package.
func (c *Context) representative(class []*cand) *cand {
	best := class[0]
	rank := func(cd *cand) int {
		switch {
		case cd.pkgID == c.core:
			return 0
		case !cd.copy:
			return 1
		}
		return 2
	}
	for _, cd := range class[1:] {
		if r, br := rank(cd), rank(best); r < br || r == br && lessCand(cd, best) {
			best = cd
		}
	}
	return best
}

// lessCand ordena los candidatos por posición del package en el lock y archivo.
func lessCand(a, b *cand) bool {
	if a.pkg != b.pkg {
		return a.pkg < b.pkg
	}
	return a.res.File < b.res.File
}

// isCopyClass dice si toda la clase son copias (paso del publicador): si algún
// miembro es del publicador, la clase no lo es.
func isCopyClass(class []*cand) bool {
	return !slices.ContainsFunc(class, func(cd *cand) bool { return !cd.copy })
}
