package fhirpkg

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
)

// buildTypes lee los tipos de recurso de los StructureDefinition y su herencia
// (baseDefinition), sin ningún nombre de recurso: un tipo es un
// StructureDefinition de kind resource que no es un perfil (derivation
// constraint). Un modelo lógico tampoco lo es. La cadena termina cuando el
// baseDefinition resuelve a algo que no es un tipo de recurso (en R5, Resource
// hereda de Base, un tipo complejo).
func (c *Context) buildTypes(keys []key, docs map[*cand]parsed) error {
	type def struct {
		url      string
		baseDef  string
		cand     *cand
		abstract bool
	}
	defs := map[string]def{}
	for _, k := range keys {
		if k.rt != typeStructureDefinition {
			continue
		}
		g := c.groups[k]
		if g.dec.winner == nil {
			for _, cd := range g.cands {
				if d := docs[cd].sd; isResourceType(d) {
					return fmt.Errorf("%s: the definition of resource type %q is unresolved (%s): no type can be taken from it", k.url, d.Type, explainTrace(g.dec.trace))
				}
			}
			continue
		}
		d := docs[g.dec.winner].sd
		if !isResourceType(d) {
			continue
		}
		if prev, ok := defs[d.Type]; ok {
			return fmt.Errorf("resource type %q is defined by more than one structure definition (%s and %s)", d.Type, prev.url, k.url)
		}
		defs[d.Type] = def{url: k.url, baseDef: d.BaseDefinition, cand: g.dec.winner, abstract: d.Abstract}
	}
	parent := map[string]string{}
	for name, d := range defs {
		c.types = append(c.types, name)
		if d.abstract {
			c.abstract = append(c.abstract, name)
		} else {
			c.concrete = append(c.concrete, name)
		}
		if d.baseDef == "" {
			continue
		}
		cn, err := ParseCanonical(d.baseDef)
		if err != nil {
			return fmt.Errorf("%s: %s: base definition: %w", d.cand.pkgID, name, err)
		}
		cd, err := c.pick(nil, typeStructureDefinition, cn)
		if err != nil {
			return fmt.Errorf("%s: resource type %s: base definition %s does not resolve: %w", d.cand.pkgID, name, d.baseDef, err)
		}
		bd := docs[cd].sd
		if !isResourceType(bd) {
			continue // fin de la cadena (R5: Base)
		}
		parent[name] = bd.Type
	}
	sort.Strings(c.types)
	sort.Strings(c.concrete)
	sort.Strings(c.abstract)
	chains, err := inheritanceChains(c.types, parent)
	if err != nil {
		return err
	}
	c.chains = chains
	return nil
}

// inheritanceChains arma, para cada tipo, su cadena de herencia (él mismo y sus
// ancestros, del más cercano al más lejano). Un ciclo es error.
func inheritanceChains(types []string, parent map[string]string) (map[string][]string, error) {
	chains := map[string][]string{}
	for _, name := range types {
		chain := []string{name}
		for t := name; ; {
			p, ok := parent[t]
			if !ok {
				break
			}
			if slices.Contains(chain, p) {
				return nil, fmt.Errorf("inheritance cycle through resource type %s: %s", p, strings.Join(append(chain, p), " -> "))
			}
			chain = append(chain, p)
			t = p
		}
		chains[name] = chain
	}
	return chains, nil
}

func isResourceType(d *sdDoc) bool {
	return d != nil && d.Kind == kindResource && d.Derivation != derivationConstraint && d.Type != ""
}

type baseCode struct{ base, code string }

// spEntry es un SearchParameter con los campos que se leyeron de él.
type spEntry struct {
	cand *cand
	doc  *spDoc
}

// spIndex agrupa los SearchParameter del Context para decidir cada
// (tipo, código).
type spIndex struct {
	// byBase son los SearchParameter de canónico resuelto (el ganador de cada
	// URL) por cada base que declaran, sin repetir una base por entrada.
	byBase map[string][]*spEntry
	// byCand indexa esas entradas por su candidato.
	byCand map[*cand]*spEntry
	// blocked son los candidatos de los SearchParameter cuyo canónico no se
	// resolvió, por cada par (base, code) que declaran: ese par queda
	// bloqueado, no se decide con otros SearchParameter. blockedCodes lista,
	// por base, los codes bloqueados, ordenados.
	blocked      map[baseCode][]*cand
	blockedCodes map[string][]string
	// disagree marca los pares de candidatos sin resolver que difieren en base o
	// en code entre sí.
	disagree map[baseCode]bool
}

// indexSearchParameters recorre los SearchParameter y arma el índice. Un
// SearchParameter sin base no aplica a ningún tipo y no aporta (hl7.fhir.r4.core
// y hl7.fhir.r4b.core traen 10 así, codesystem-extensions-*, draft): no es
// error. Uno con base y sin code sí lo es.
func (c *Context) indexSearchParameters(keys []key, docs map[*cand]parsed) (*spIndex, error) {
	idx := &spIndex{
		byBase: map[string][]*spEntry{}, byCand: map[*cand]*spEntry{},
		blocked: map[baseCode][]*cand{}, blockedCodes: map[string][]string{}, disagree: map[baseCode]bool{},
	}
	for _, k := range keys {
		if k.rt != typeSearchParameter {
			continue
		}
		w := c.groups[k].dec.winner
		if w == nil {
			if err := collectUnresolved(k.url, c.groups[k].cands, docs, idx.blocked, idx.disagree); err != nil {
				return nil, err
			}
			continue
		}
		d := docs[w].sp
		if len(d.Base) == 0 {
			continue
		}
		if d.Code == "" {
			return nil, fmt.Errorf("%s: %s: search parameter %s has no code", w.pkgID, w.res.File, k.url)
		}
		e := &spEntry{cand: w, doc: d}
		idx.byCand[w] = e
		// Una base repetida en d.Base entra dos veces: candidatesOf cuenta cada
		// entrada una vez.
		for _, b := range d.Base {
			idx.byBase[b] = append(idx.byBase[b], e)
		}
	}
	for bc := range idx.blocked {
		idx.blockedCodes[bc.base] = append(idx.blockedCodes[bc.base], bc.code)
	}
	for _, codes := range idx.blockedCodes {
		sort.Strings(codes)
	}
	return idx, nil
}

// typeCand es un SearchParameter candidato de un (tipo, código) y su nivel en
// la cadena de herencia del tipo (0: el tipo mismo).
type typeCand struct {
	e     *spEntry
	level int
}

// levelOf es el nivel más cercano de la cadena en el que el SearchParameter
// declara su base.
func levelOf(chain []string, d *spDoc) int {
	for i, t := range chain {
		if slices.Contains(d.Base, t) {
			return i
		}
	}
	return -1
}

// buildSearchParameters aplica la regla de ADR-003 §2 (plan 006): la unidad es
// el (tipo, código), con la selección del llamador, el no experimental, el
// nivel más cercano y el núcleo, en ese orden.
func (c *Context) buildSearchParameters(keys []key, docs map[*cand]parsed, sels []Selection) error {
	idx, err := c.indexSearchParameters(keys, docs)
	if err != nil {
		return err
	}
	results, chosen := c.resolveSelections(sels, idx, docs)
	c.selections = results
	concrete := make(map[string]bool, len(c.concrete))
	for _, t := range c.concrete {
		concrete[t] = true
	}
	c.spByType = make(map[string][]SearchParameter, len(c.types))
	for _, t := range c.types {
		params, conflicts := c.resolveType(t, idx, chosen[t])
		c.spByType[t] = params
		if concrete[t] {
			c.conflicts = append(c.conflicts, conflicts...)
		}
	}
	return nil
}

// candidatesOf junta las candidatas de cada código del tipo: los
// SearchParameter de canónico resuelto cuya base está en la cadena, cada uno
// una vez, en su nivel más cercano; más las elegidas por la selección (que
// pueden ser otra versión del canónico, con su propio code y su propia base).
func candidatesOf(chain []string, idx *spIndex, sel map[string]*selChoice) map[string][]typeCand {
	byCode := map[string][]typeCand{}
	seen := map[*spEntry]bool{}
	for level, base := range chain {
		for _, e := range idx.byBase[base] {
			if !seen[e] {
				seen[e] = true
				byCode[e.doc.Code] = append(byCode[e.doc.Code], typeCand{e, level})
			}
		}
	}
	for code, s := range sel {
		for _, e := range s.entries {
			cs := byCode[code]
			if slices.ContainsFunc(cs, func(x typeCand) bool { return x.e.cand == e.cand }) {
				continue
			}
			// La misma URL cuenta una vez: la versión elegida reemplaza a la
			// que la cascada dejó como definición de ese canónico.
			cs = slices.DeleteFunc(cs, func(x typeCand) bool { return x.e.cand.res.URL == e.cand.res.URL })
			byCode[code] = append(cs, typeCand{e, levelOf(chain, e.doc)})
		}
	}
	return byCode
}

// blockersOf junta, por código, los candidatos de canónico sin resolver cuyo
// par (base, code) cae en la cadena del tipo, y los códigos donde sus
// candidatos discrepan.
func blockersOf(chain []string, idx *spIndex) (map[string][]*cand, map[string]bool) {
	blockers := map[string][]*cand{}
	disagree := map[string]bool{}
	for _, base := range chain {
		for _, code := range idx.blockedCodes[base] {
			bc := baseCode{base, code}
			for _, cd := range idx.blocked[bc] {
				if !slices.Contains(blockers[code], cd) {
					blockers[code] = append(blockers[code], cd)
				}
			}
			if idx.disagree[bc] {
				disagree[code] = true
			}
		}
	}
	return blockers, disagree
}

// resolveType calcula los SearchParameter de un tipo y sus conflictos. Los
// parámetros salen por nivel del ganador, del tipo hacia la raíz, y por code
// dentro del nivel.
func (c *Context) resolveType(t string, idx *spIndex, sel map[string]*selChoice) ([]SearchParameter, []Conflict) {
	chain := c.chains[t]
	byCode := candidatesOf(chain, idx, sel)
	blockers, disagree := blockersOf(chain, idx)
	codes := make([]string, 0, len(byCode)+len(blockers))
	for code := range byCode {
		codes = append(codes, code)
	}
	for code := range blockers {
		if _, ok := byCode[code]; !ok {
			codes = append(codes, code)
		}
	}
	sort.Strings(codes)

	var winners []typeCand
	var conflicts []Conflict
	for _, code := range codes {
		cs, bl := byCode[code], blockers[code]
		// Un candidato elegido de un canónico sin resolver ya está en cs.
		bl = slices.DeleteFunc(slices.Clone(bl), func(cd *cand) bool {
			return slices.ContainsFunc(cs, func(x typeCand) bool { return x.e.cand == cd })
		})
		d := c.decideCode(cs, bl, disagree[code], sel[code])
		if d.record {
			cf := Conflict{Kind: KindSearchParameter, ResourceType: t, Key: code, Winner: -1, DecidedBy: d.by, Trace: d.trace}
			all := make([]*cand, 0, len(cs)+len(bl))
			for _, x := range cs {
				all = append(all, x.e.cand)
			}
			all = append(all, bl...)
			slices.SortFunc(all, func(a, b *cand) int {
				if x := strings.Compare(a.pkgID, b.pkgID); x != 0 {
					return x
				}
				if x := strings.Compare(a.res.URL, b.res.URL); x != 0 {
					return x
				}
				return strings.Compare(a.res.File, b.res.File)
			})
			for i, cd := range all {
				cf.Candidates = append(cf.Candidates, candidateOf(cd))
				if d.winner != nil && cd == d.winner.e.cand {
					cf.Winner = i
				}
			}
			conflicts = append(conflicts, cf)
		}
		if d.winner != nil {
			winners = append(winners, *d.winner)
		}
	}
	sort.SliceStable(winners, func(i, j int) bool { return winners[i].level < winners[j].level })
	out := make([]SearchParameter, 0, len(winners))
	for _, w := range winners {
		d := w.e.doc
		out = append(out, SearchParameter{
			URL: w.e.cand.res.URL, Version: w.e.cand.res.Version, Code: d.Code, Status: d.Status, Experimental: d.Experimental,
			Base: slices.Clone(d.Base), Package: w.e.cand.pkgID, Raw: w.e.cand.res.Raw,
		})
	}
	return out, conflicts
}

// codeDecision es el resultado de decidir un (tipo, código).
type codeDecision struct {
	winner *typeCand // nil: sin resolver (o sin candidatas)
	by     Step
	trace  []StepTrace
	record bool // se registra en Conflicts
}

// decideCode aplica la precedencia de ADR-003 §2 a las candidatas de un
// (tipo, código): la selección, el no experimental, el nivel más cercano, el
// núcleo y, si ninguno decide, sin resolver. bl son los candidatos de un
// canónico sin resolver que llegan al par: sin una selección, ninguna otra
// definición lo decide.
func (c *Context) decideCode(cs []typeCand, bl []*cand, disagree bool, sel *selChoice) codeDecision {
	total := len(cs) + len(bl)
	if sel != nil && sel.conflicting {
		// Dos selecciones distintas para el mismo par: nadie lo decide.
		return codeDecision{by: StepUnresolved, trace: []StepTrace{{Step: StepUnresolved, In: total, Out: total, Detail: "more than one candidate is selected for the same code"}}, record: true}
	}
	if sel != nil {
		// La selección gana aunque el par esté bloqueado: la URL elegida no es
		// ambigua, y el canónico sin resolver pierde.
		for i := range cs {
			if cs[i].e.cand == sel.entries[0].cand {
				if total == 1 {
					return codeDecision{winner: &cs[i], by: StepSingle}
				}
				return codeDecision{winner: &cs[i], by: StepSelected, trace: []StepTrace{{Step: StepSelected, In: total, Out: 1}}, record: true}
			}
		}
	}
	if len(bl) > 0 {
		detail := "a search parameter canonical is unresolved: its code cannot be decided with the others for this type"
		if disagree {
			detail += "; its candidates disagree on base or code, so every pair of their union is unresolved"
		}
		return codeDecision{by: StepUnresolved, trace: []StepTrace{{Step: StepUnresolved, In: total, Out: total, Detail: detail}}, record: true}
	}
	if len(cs) == 0 {
		return codeDecision{}
	}
	if len(cs) == 1 {
		return codeDecision{winner: &cs[0], by: StepSingle}
	}
	return c.narrow(cs)
}

// narrow aplica los pasos de la precedencia (no experimental, nivel más
// cercano, núcleo) a las candidatas de un par con más de una.
func (c *Context) narrow(cs []typeCand) codeDecision {
	d := codeDecision{record: true}
	cur := cs
	steps := []struct {
		step Step
		keep func(typeCand, []typeCand) bool
	}{
		{StepNotExperimental, func(x typeCand, _ []typeCand) bool { return !x.e.doc.Experimental }},
		{StepClosestBase, func(x typeCand, all []typeCand) bool {
			near := all[0].level
			for _, y := range all {
				near = min(near, y.level)
			}
			return x.level == near
		}},
		{StepCore, func(x typeCand, _ []typeCand) bool { return x.e.cand.pkgID == c.core }},
	}
	for _, s := range steps {
		var next []typeCand
		for _, x := range cur {
			if s.keep(x, cur) {
				next = append(next, x)
			}
		}
		if len(next) == 0 {
			next = cur // todos pierden: el paso no separa
		}
		d.trace = append(d.trace, StepTrace{Step: s.step, In: len(cur), Out: len(next)})
		cur = next
		if len(cur) == 1 {
			d.winner, d.by = &cur[0], s.step
			return d
		}
	}
	d.by = StepUnresolved
	return d
}

// collectUnresolved agrega los candidatos de un SearchParameter sin resolver a
// cada base:code que declaran. Un candidato sin base no aplica a ningún tipo y no
// aporta, como uno resuelto; uno con base y sin code es un error, como uno
// resuelto. Cada candidato aporta sus propios pares (base × code), sin producto
// cruzado entre candidatos; si sus pares difieren, se marcan como discrepantes.
func collectUnresolved(url string, cs []*cand, docs map[*cand]parsed, into map[baseCode][]*cand, disagree map[baseCode]bool) error {
	var withBase []*cand
	var pairs []map[baseCode]bool
	for _, cd := range cs {
		d := docs[cd].sp
		if len(d.Base) == 0 {
			continue
		}
		if d.Code == "" {
			return fmt.Errorf("%s: %s: search parameter %s has no code", cd.pkgID, cd.res.File, url)
		}
		ps := map[baseCode]bool{}
		for _, b := range d.Base {
			ps[baseCode{b, d.Code}] = true
		}
		withBase = append(withBase, cd)
		pairs = append(pairs, ps)
	}
	for i, ps := range pairs {
		for bc := range ps {
			into[bc] = append(into[bc], withBase[i])
		}
	}
	for i := 1; i < len(pairs); i++ {
		if !maps.Equal(pairs[0], pairs[i]) {
			for _, ps := range pairs {
				for bc := range ps {
					disagree[bc] = true
				}
			}
			break
		}
	}
	return nil
}
