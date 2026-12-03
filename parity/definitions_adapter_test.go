package parity

// Plan 006, criterio 7 (v3): un searchindex.Definitions armado con el Context de
// fhirpkg (SearchParameters, Conflicts, Resolve, Binding), solo en este test:
// searchindex ya no necesita su propia regla de colisiones (ADR-009 absorbida
// por la ADR-003 §2 de fhirpkg). Con las guías CARIN BB 2.0.0 y US Core 3.1.1 y
// la selección de sus CapabilityStatement, el Extractor indexa lo que decide la
// precedencia y reporta como Unsupported solo lo que quedó sin resolver.

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofhir/fhirpkg"
	"github.com/gofhir/searchindex"
)

type ctxDefs struct {
	c    *fhirpkg.Context
	m    *fhirpkg.Model
	all  []searchindex.SearchParameter
	byTy map[string][]searchindex.SearchParameter
	url  map[string]searchindex.SearchParameter
}

func toSI(sp fhirpkg.SearchParameter) searchindex.SearchParameter {
	var raw struct {
		Type       string   `json:"type"`
		Expression string   `json:"expression"`
		Target     []string `json:"target"`
		Component  []struct {
			Definition string `json:"definition"`
			Expression string `json:"expression"`
		} `json:"component"`
	}
	_ = json.Unmarshal(sp.Raw, &raw)
	out := searchindex.SearchParameter{URL: sp.URL, Version: sp.Version, Code: sp.Code, Type: raw.Type, Expression: raw.Expression, Base: sp.Base, Targets: raw.Target}
	for _, c := range raw.Component {
		out.Components = append(out.Components, searchindex.Component{Definition: c.Definition, Expression: c.Expression})
	}
	return out
}

func newCtxDefs(c *fhirpkg.Context) *ctxDefs {
	d := &ctxDefs{c: c, m: c.Model(), byTy: map[string][]searchindex.SearchParameter{}, url: map[string]searchindex.SearchParameter{}}
	seen := map[string]bool{}
	for _, rt := range c.ResourceTypes() {
		for _, sp := range c.SearchParameters(rt) {
			s := toSI(sp)
			d.byTy[rt] = append(d.byTy[rt], s)
			if !seen[sp.URL] {
				seen[sp.URL] = true
				d.all = append(d.all, s)
			}
		}
	}
	// Los perdedores siguen resolviéndose por URL (los componentes de un composite).
	for _, cf := range c.Conflicts() {
		if cf.Kind != fhirpkg.KindSearchParameter {
			continue
		}
		for _, cd := range cf.Candidates {
			if seen[cd.URL] {
				continue
			}
			r, err := c.Resolve("SearchParameter", cd.URL)
			if err != nil {
				continue
			}
			var sp searchindex.SearchParameter
			if json.Unmarshal(r.Resource.Raw, &sp) == nil {
				seen[cd.URL] = true
				d.all = append(d.all, sp)
			}
		}
	}
	for _, s := range d.all {
		d.url[s.URL] = s
	}
	return d
}

func (d *ctxDefs) FHIRVersion() string { return d.c.Model().FHIRVersion() }
func (d *ctxDefs) SearchParameters(rt string) []searchindex.SearchParameter {
	return d.byTy[rt]
}
func (d *ctxDefs) AllSearchParameters() []searchindex.SearchParameter { return d.all }
func (d *ctxDefs) SearchParameterByURL(u string) (searchindex.SearchParameter, bool) {
	base, ver, _ := strings.Cut(u, "|")
	s, ok := d.url[base]
	if ok && ver != "" && s.Version != ver {
		return searchindex.SearchParameter{}, false
	}
	return s, ok
}
func (d *ctxDefs) IsArrayElement(rt, path string) bool {
	_, maxC, ok := d.m.Cardinality(path)
	return ok && maxC != 1 && maxC != 0
}
func (d *ctxDefs) BindingSystem(path string) (string, bool) {
	strength, vs, ok := d.m.Binding(path)
	if !ok || strength != "required" {
		return "", false
	}
	url, _, _ := strings.Cut(vs, "|")
	r, err := d.c.Resolve("ValueSet", url)
	if err != nil {
		return "", false
	}
	var v struct {
		Compose struct {
			Include []struct {
				System   string   `json:"system"`
				ValueSet []string `json:"valueSet"`
			} `json:"include"`
		} `json:"compose"`
	}
	if json.Unmarshal(r.Resource.Raw, &v) != nil {
		return "", false
	}
	system := ""
	for _, inc := range v.Compose.Include {
		if inc.System == "" || len(inc.ValueSet) > 0 || (system != "" && inc.System != system) {
			return "", false
		}
		system = inc.System
	}
	return system, system != ""
}
func (d *ctxDefs) Conflicts() []searchindex.Conflict {
	var out []searchindex.Conflict
	for _, cf := range d.c.Conflicts() {
		if cf.Kind != fhirpkg.KindSearchParameter {
			continue
		}
		x := searchindex.Conflict{ResourceType: cf.ResourceType, Code: cf.Key, Rule: string(cf.DecidedBy)}
		for _, cd := range cf.Candidates {
			x.URLs = append(x.URLs, cd.URL)
		}
		slices.Sort(x.URLs)
		if cf.Winner >= 0 {
			x.Winner = cf.Candidates[cf.Winner].URL
		}
		out = append(out, x)
	}
	return out
}

func serverSelectionsOf(t testing.TB, tgz, file string) []fhirpkg.Selection {
	t.Helper()
	f, err := os.Open(filepath.Join(packagesDir(t), tgz))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if h.Name != "package/"+file {
			continue
		}
		var cs struct {
			ID   string `json:"id"`
			Rest []struct {
				Resource []struct {
					Type        string `json:"type"`
					SearchParam []struct {
						Definition string `json:"definition"`
					} `json:"searchParam"`
				} `json:"resource"`
			} `json:"rest"`
		}
		b, _ := io.ReadAll(tr)
		if err := json.Unmarshal(b, &cs); err != nil {
			t.Fatal(err)
		}
		var out []fhirpkg.Selection
		for _, r := range cs.Rest {
			for _, res := range r.Resource {
				for _, p := range res.SearchParam {
					if p.Definition != "" {
						out = append(out, fhirpkg.Selection{Type: res.Type, URL: p.Definition, Source: cs.ID})
					}
				}
			}
		}
		return out
	}
}

func obsJSON(extra string) []byte {
	return []byte(`{"resourceType":"Observation","id":"o1","status":"final","code":{"coding":[{"system":"http://loinc.org","code":"85354-9"}]},"subject":{"reference":"Patient/p1"}` + extra + `}`)
}

func TestSearchIndexWithContextDefinitions(t *testing.T) {
	dir := packagesDir(t)
	l, err := fhirpkg.ReadLockFile(filepath.Join("..", "testdata", "r4-carin-bb.lock"))
	if err != nil {
		t.Fatal(err)
	}
	set, err := fhirpkg.Open(l, dir)
	if err != nil {
		t.Fatal(err)
	}
	sels := serverSelectionsOf(t, "hl7.fhir.us.core-3.1.1.tgz", "CapabilityStatement-us-core-server.json")
	for name, ss := range map[string][]fhirpkg.Selection{"without selection": nil, "with the server CapabilityStatement": sels} {
		t.Run(name, func(t *testing.T) {
			c, err := fhirpkg.NewContext(set, fhirpkg.WithSelection(ss))
			if err != nil {
				t.Fatal(err)
			}
			e, err := searchindex.New(searchindex.Config{Definitions: newCtxDefs(c), Model: c.Model()})
			if err != nil {
				t.Fatal(err)
			}
			// Unsupported solo lleva lo que quedó sin resolver; Observation
			// patient/code/date/status ya los decide el núcleo (P1, paso core-first)
			// o la selección.
			for _, u := range e.Unsupported() {
				if slices.Contains(u.ResourceTypes, "Observation") && slices.Contains([]string{"patient", "code", "date", "status"}, u.Param) {
					t.Errorf("Observation %s is unresolved: %+v", u.Param, u)
				}
			}
			res, err := e.Extract("Observation", obsJSON(`,"valueQuantity":{"value":5,"system":"http://unitsofmeasure.org","code":"mm[Hg]"}`), time.UTC)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Index.Tokens["code"]) != 1 || res.Index.Tokens["code"][0].Code != "85354-9" {
				t.Errorf("code: %+v", res.Index.Tokens["code"])
			}
			if len(res.Index.Composites["code-value-quantity"]) != 1 {
				t.Errorf("code-value-quantity: %+v", res.Index.Composites["code-value-quantity"])
			}
			t.Logf("%d Unsupported entries", len(e.Unsupported()))
		})
	}
}
