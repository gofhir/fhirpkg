package fhirpkg

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"
)

// Plan 007: el lector de objetos de equivalence.go se prueba contra encoding/json
// (el oráculo de la sintaxis, json.html) y contra variantes del mismo documento
// con otro orden de claves y otros espacios, y contra otros con un valor
// cambiado.

func TestReadObjectCases(t *testing.T) {
	for _, tc := range []struct {
		in   string
		keys map[string]string // clave -> valor sin espacios
		ok   bool
	}{
		{`{}`, map[string]string{}, true},
		{` { } `, map[string]string{}, true},
		{`{"a":1}`, map[string]string{"a": "1"}, true},
		{"{ \"a\" : 1 ,\n\"b\":\t[1, 2] }", map[string]string{"a": "1", "b": "[1,2]"}, true},
		{`{"a\"b":"x}y","c":"{[","d":{"e":[{"f":"]}"}]}}`, map[string]string{`a"b`: `"x}y"`, "c": `"{["`, "d": `{"e":[{"f":"]}"}]}`}, true},
		{`{"é":"\\","\u0041":true,"n":null,"x":-1.5e+3}`, map[string]string{"é": `"\\"`, "A": "true", "n": "null", "x": "-1.5e+3"}, true},
		{`{"a":1,}`, nil, false},
		{`{"a" 1}`, nil, false},
		{`{"a":}`, nil, false},
		{`{"a":1`, nil, false},
		{`{"a":"x`, nil, false},
		{`{a:1}`, nil, false},
		{`[1]`, nil, false},
		{`{"a":1} x`, nil, false},
		{``, nil, false},
	} {
		o, ok := readObject([]byte(tc.in))
		if ok != tc.ok {
			t.Errorf("readObject(%q) ok = %v, want %v", tc.in, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		got := map[string]string{}
		for k, v := range o {
			var b bytes.Buffer
			if err := json.Compact(&b, v); err != nil {
				t.Errorf("readObject(%q): the value of %q is not JSON: %q", tc.in, k, v)
			}
			got[k] = b.String()
		}
		if !reflect.DeepEqual(got, tc.keys) {
			t.Errorf("readObject(%q) = %v, want %v", tc.in, got, tc.keys)
		}
	}
}

// Para todo documento válido, readObject y json.Unmarshal ven los mismos miembros.
func FuzzReadObject(f *testing.F) {
	for _, s := range []string{`{}`, `{"a":1,"b":[true,null,"x"]}`, `{"a\\":"{}","b":{"c":[[]]}}`, ` {"a" : "\u00e9" } `, `{"a":1,}`, `[`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		if !utf8.ValidString(in) {
			return // json.html: el JSON es UTF-8; encoding/json lo repara y el lector no
		}
		var want map[string]json.RawMessage
		wantErr := json.Unmarshal([]byte(in), &want) != nil || want == nil
		got, ok := readObject([]byte(in))
		if wantErr {
			// Lo que json rechaza no tiene por qué rechazarlo el lector, que solo se usa
			// sobre recursos ya leídos; pero lo que acepta no puede tener otros miembros.
			return
		}
		if !ok {
			t.Fatalf("readObject rejects the valid object %q", in)
		}
		if len(got) != len(want) {
			t.Fatalf("%q: %d members, json has %d", in, len(got), len(want))
		}
		for k, v := range want {
			var a, b bytes.Buffer
			if json.Compact(&a, v) != nil || json.Compact(&b, got[k]) != nil || a.String() != b.String() {
				t.Fatalf("%q: member %q = %q, json says %q", in, k, got[k], v)
			}
		}
	})
}

// randomValue arma un valor JSON aleatorio con claves de varios tipos.
func randomValue(r *rand.Rand, depth int) any {
	switch n := r.Intn(8); {
	case n == 0 || depth == 0:
		return fmt.Sprintf("s%d \"q\" {x} \\ é", r.Intn(50))
	case n == 1:
		return json.Number(fmt.Sprintf("%d.%d", r.Intn(9), r.Intn(100)))
	case n == 2:
		return json.Number(fmt.Sprint(r.Intn(1000)))
	case n == 3:
		return r.Intn(2) == 0
	case n == 4:
		return nil
	case n == 5 || n == 6:
		out := make([]any, r.Intn(4))
		for i := range out {
			out[i] = randomValue(r, depth-1)
		}
		return out
	}
	m := map[string]any{}
	for i := r.Intn(5); i >= 0; i-- {
		m[fmt.Sprintf("k%d", r.Intn(8))] = randomValue(r, depth-1)
	}
	return m
}

// render serializa un valor con las claves en un orden aleatorio y espacios
// aleatorios: el mismo documento escrito de otra forma.
func render(r *rand.Rand, v any) string {
	sp := func() string { return strings.Repeat(" ", r.Intn(3)) + []string{"", "\n", "\t"}[r.Intn(3)] }
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		r.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
		parts := make([]string, len(keys))
		for i, k := range keys {
			kb, _ := json.Marshal(k)
			parts[i] = sp() + string(kb) + sp() + ":" + sp() + render(r, x[k])
		}
		return "{" + strings.Join(parts, ",") + sp() + "}"
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = sp() + render(r, e)
		}
		return "[" + strings.Join(parts, ",") + sp() + "]"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// Metamórfico: el mismo documento con otro orden de claves y otros espacios es
// igual; con un valor distinto, no; con un array reordenado, no.
func TestSameObjectsMetamorphic(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	equal, different := 0, 0
	for i := 0; i < 600; i++ {
		doc := map[string]any{"resourceType": "ValueSet", "url": "http://x/" + fmt.Sprint(i)}
		for j := r.Intn(8); j >= 0; j-- {
			doc[fmt.Sprintf("e%d", r.Intn(10))] = randomValue(r, 3)
		}
		a, b := []byte(render(r, doc)), []byte(render(r, doc))
		oa, ok1 := readObject(a)
		ob, ok2 := readObject(b)
		if !ok1 || !ok2 {
			t.Fatalf("not read: %s / %s", a, b)
		}
		if !sameObjects(oa, ob, "") {
			t.Fatalf("the same document written twice differs:\n%s\n%s", a, b)
		}
		equal++
		// Otra clave con otro valor.
		mut := map[string]any{}
		for k, v := range doc {
			mut[k] = v
		}
		mut["zz"] = "changed"
		oc, _ := readObject([]byte(render(r, mut)))
		if sameObjects(oa, oc, "") || sameObjects(oc, oa, "") {
			t.Fatalf("an extra member is equal:\n%s", a)
		}
		// Una clave vacía es una clave: ni se ignora sola ni distingue de más.
		ea, _ := readObject([]byte(`{"":"a"}`))
		eb, _ := readObject([]byte(`{"":"b"}`))
		if sameObjects(ea, eb, "") || sameObjects(eb, ea, "") || sameObjects(ea, eb, "x") || !sameObjects(ea, ea, "") {
			t.Fatal("members named \"\" with different values are equal")
		}
		// Se ignora solo la clave pedida.
		if !sameObjects(oa, oc, "zz") || !sameObjects(oc, oa, "zz") {
			t.Fatalf("skipping the extra member does not make them equal:\n%s", a)
		}
		different++
		// Un valor escalar cambiado.
		mut = map[string]any{}
		for k, v := range doc {
			mut[k] = v
		}
		mut["url"] = "http://x/other"
		od, _ := readObject([]byte(render(r, mut)))
		if sameObjects(oa, od, "") {
			t.Fatalf("a changed url is equal:\n%s", a)
		}
		// La precisión de un decimal cuenta (json.html).
		if !sameJSON(json.RawMessage(`{"a":1.0,"b":[1,2]}`), json.RawMessage(`{"b":[1,2],"a":1.0}`)) ||
			sameJSON(json.RawMessage(`{"a":1.0}`), json.RawMessage(`{"a":1.00}`)) ||
			sameJSON(json.RawMessage(`[1,2]`), json.RawMessage(`[2,1]`)) {
			t.Fatal("sameJSON")
		}
	}
	t.Logf("%d equal and %d different pairs", equal, different)
}
