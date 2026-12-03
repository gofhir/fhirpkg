package fhirpkg

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Selection es la elección de un SearchParameter para un tipo de recurso: un
// par (tipo, url) como lo da la definición de un parámetro de búsqueda en la
// declaración de capacidades de un servidor. Leerla es del llamador (plan 006).
type Selection struct {
	// Type es el tipo de recurso concreto para el que se elige.
	Type string
	// URL es el canónico elegido. Sin |versión es el ganador de la cascada de su
	// canónico, si lo hay; con |versión, la definición con esa versión, si es
	// única (ADR-003 §1).
	URL string
	// Source dice de dónde sale la selección; solo sirve a los diagnósticos.
	Source string
}

// SelectionResult es el resultado de una Selection: si se aplicó y, si no, por
// qué. Una selección inválida no hace fallar NewContext.
type SelectionResult struct {
	Selection
	Applied bool
	// Diagnostic es vacío si se aplicó.
	Diagnostic string
}

// ContextOption cambia cómo NewContext construye el Context.
type ContextOption func(*contextOptions)

type contextOptions struct {
	selections []Selection
}

// WithSelection da las selecciones del llamador: ganan a todas las reglas de
// precedencia de un (tipo, código) con varias definiciones (ADR-003 §2).
func WithSelection(selections []Selection) ContextOption {
	return func(o *contextOptions) { o.selections = append(o.selections, selections...) }
}

// Selections devuelve el resultado de cada selección, ordenado por (Type, URL,
// Source): no depende del orden en que se pasaron.
func (c *Context) Selections() []SelectionResult { return slices.Clone(c.selections) }

// selChoice es lo elegido para un (tipo, código): una definición, o
// conflicting si dos selecciones eligen definiciones distintas.
type selChoice struct {
	entries     []*spEntry
	conflicting bool
}

func sourceOf(s Selection) string {
	if s.Source != "" {
		return s.Source
	}
	return s.URL
}

// validSelection es una selección que pasó las comprobaciones de su canónico,
// su tipo y su base.
type validSelection struct {
	i     int
	entry *spEntry
}

// resolveSelections valida las selecciones y devuelve el resultado de cada una
// y, por tipo y code, lo elegido. Una selección inválida no es error: queda con
// su diagnóstico y no cuenta.
func (c *Context) resolveSelections(sels []Selection, idx *spIndex, docs map[*cand]parsed) ([]SelectionResult, map[string]map[string]*selChoice) {
	results := make([]SelectionResult, len(sels))
	concrete := make(map[string]bool, len(c.concrete))
	for _, t := range c.concrete {
		concrete[t] = true
	}
	var valid []validSelection
	for i, x := range sels {
		results[i] = SelectionResult{Selection: x}
		e, diag := c.selectedEntry(x, idx, docs)
		switch {
		case diag != "":
			results[i].Diagnostic = diag
		case !concrete[x.Type]:
			results[i].Diagnostic = fmt.Sprintf("%q is not a concrete resource type of FHIR %s", x.Type, c.set.lock.FHIRVersion)
		case levelOf(c.chains[x.Type], e.doc) < 0:
			results[i].Diagnostic = fmt.Sprintf("search parameter does not apply to %s (base %s)", x.Type, strings.Join(e.doc.Base, ", "))
		default:
			valid = append(valid, validSelection{i, e})
		}
	}
	valid = c.dropContradictory(sels, results, valid)

	chosen := c.chooseSelections(sels, results, valid)
	sort.SliceStable(results, func(i, j int) bool {
		a, b := results[i].Selection, results[j].Selection
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		if a.URL != b.URL {
			return a.URL < b.URL
		}
		return a.Source < b.Source
	})
	return results, chosen
}

// chooseSelections agrupa las selecciones válidas por (tipo, code), anota en
// results cuáles se aplican y da el diagnóstico de las contrapuestas.
func (c *Context) chooseSelections(sels []Selection, results []SelectionResult, valid []validSelection) map[string]map[string]*selChoice {
	chosen := map[string]map[string]*selChoice{}
	byPair := map[[2]string][]validSelection{}
	for _, v := range valid {
		k := [2]string{sels[v.i].Type, v.entry.doc.Code}
		byPair[k] = append(byPair[k], v)
	}
	for k, vs := range byPair {
		ch := &selChoice{}
		for _, v := range vs {
			if !slices.ContainsFunc(ch.entries, func(e *spEntry) bool { return e.cand == v.entry.cand }) {
				ch.entries = append(ch.entries, v.entry)
			}
		}
		ch.conflicting = len(ch.entries) > 1
		if chosen[k[0]] == nil {
			chosen[k[0]] = map[string]*selChoice{}
		}
		chosen[k[0]][k[1]] = ch
		for _, v := range vs {
			if !ch.conflicting {
				results[v.i].Applied = true
				continue
			}
			var others []string
			for _, w := range vs {
				if w.entry.cand != v.entry.cand {
					others = append(others, sourceOf(sels[w.i]))
				}
			}
			sort.Strings(others)
			results[v.i].Diagnostic = fmt.Sprintf("another search parameter is selected for the same code %q of %s (%s): the code stays unresolved",
				k[1], k[0], strings.Join(slices.Compact(others), ", "))
		}
	}
	return chosen
}

// selectedEntry encuentra el SearchParameter que una selección nombra. Sin
// |versión es el ganador del canónico; con |versión, la definición con esa
// versión, solo si es única. Devuelve un diagnóstico si no hay ninguno.
func (c *Context) selectedEntry(x Selection, idx *spIndex, docs map[*cand]parsed) (*spEntry, string) {
	cn, err := ParseCanonical(x.URL)
	if err != nil || cn.URL == "" || cn.Fragment != "" {
		return nil, fmt.Sprintf("the selected canonical %q is not a url with an optional version", x.URL)
	}
	cd, err := c.pick(nil, typeSearchParameter, cn)
	switch {
	case errors.Is(err, ErrNotFound):
		return nil, "search parameter not found"
	case errors.Is(err, ErrUnresolved) && cn.Version != "":
		return nil, "the selected version is ambiguous: more than one definition declares it"
	case errors.Is(err, ErrUnresolved):
		return nil, "the selected canonical is unresolved: no step separates its definitions"
	case err != nil:
		return nil, err.Error()
	}
	if e, ok := idx.byCand[cd]; ok {
		return e, ""
	}
	return &spEntry{cand: cd, doc: docs[cd].sp}, ""
}

// dropContradictory quita las selecciones de un mismo tipo y canónico que
// eligen definiciones (versiones) distintas: ninguna se aplica. Dos selecciones
// idénticas cuentan como una.
func (c *Context) dropContradictory(sels []Selection, results []SelectionResult, valid []validSelection) []validSelection {
	byURL := map[[2]string][]validSelection{}
	for _, v := range valid {
		k := [2]string{sels[v.i].Type, v.entry.cand.res.URL}
		byURL[k] = append(byURL[k], v)
	}
	var out []validSelection
	for _, v := range valid {
		vs := byURL[[2]string{sels[v.i].Type, v.entry.cand.res.URL}]
		var others []string
		for _, w := range vs {
			if w.entry.cand != v.entry.cand {
				others = append(others, sourceOf(sels[w.i]))
			}
		}
		if len(others) == 0 {
			out = append(out, v)
			continue
		}
		sort.Strings(others)
		results[v.i].Diagnostic = fmt.Sprintf("another version of the same search parameter is selected for %s (%s): none of them is applied",
			sels[v.i].Type, strings.Join(slices.Compact(others), ", "))
	}
	return out
}
