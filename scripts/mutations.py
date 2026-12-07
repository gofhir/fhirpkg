#!/usr/bin/env python3
# Corre las mutaciones de los oráculos (carta §10, «Los oráculos se prueban con
# mutaciones»; plan 001 §4): cada una inyecta un defecto en una copia del repo
# y exige que algún test lo detecte. Una mutación cuyo texto no aparece
# exactamente una vez, o que no compila, es un error del script, no una
# detección. Escribe docs/evidence/<fecha>-<hora>-mutations.md y termina con
# error si alguna mutación no la detecta ningún test.
#
# Una mutación ya detectada no se vuelve a correr si no cambió nada de lo que la
# puede afectar (clave: la mutación, los .go, testdata/ y scripts/packages.sha256).
# MUTATION_FRESH=1 ignora la caché (cierre de un incremento). MUTATION_WORKERS
# fija los workers (por defecto 3).
#
# Uso: python3 -I scripts/mutations.py [prefijo ...]   (p. ej. M01 M07)
import concurrent.futures, datetime, hashlib, json, os, re, shutil, signal, subprocess, sys, tempfile, time

R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
CACHE = os.path.join(R, ".cache", "mutations.json")
CACHE_VERSION = 1

def moved_excluded_block():
    # Mueve la verificación de los excluidos de antes del bucle principal a
    # después (el texto se lee de open.go para no duplicarlo).
    src = open(os.path.join(R, "open.go")).read()
    a = src.index("\tfor _, lp := range lock.Packages {\n\t\tif !lp.Excluded {")
    b = src.index("\ts := &Set{lock: lock")
    block = src[a:b]
    return [("open.go", block, ""), ("open.go", "\treturn s, nil\n}\n\n// readLocked", block + "\treturn s, nil\n}\n\n// readLocked")]

# nombre: [(archivo, texto exacto, reemplazo), ...]
muts = {
 "M01-sha-ignored": [("open.go", "if got := hex.EncodeToString(sum[:]); got != lp.SHA256 {", "if got := hex.EncodeToString(sum[:]); false && got != lp.SHA256 {")],
 "M02-missing-dependency-tolerated": [("graph.go", "import (\n\t\"context\"", "import (\n\t\"context\"\n\t\"errors\""),
   ("graph.go", "\t\t\treturn nil, fmt.Errorf(\"%s (requested by %s): %w\", id, orRoot(n.Requests[0].From), err)", "\t\t\tif errors.Is(err, ErrNotFound) {\n\t\t\t\tdelete(g.Nodes, id)\n\t\t\t\tcontinue\n\t\t\t}\n\t\t\treturn nil, fmt.Errorf(\"%s (requested by %s): %w\", id, orRoot(n.Requests[0].From), err)")],
 "M03-foreign-core-not-excluded": [("resolve.go", "\t\texcluded[id] = true\n\t}\n\tl := Lock{", "\t\t_ = id\n\t}\n\tl := Lock{")],
 "M04-double-version-picks-one": [("resolve.go", "if len(a.Doubles) > 0 {", "if false && len(a.Doubles) > 0 {")],
 "M05-legacy-version-list-ignored": [("manifest.go", "case len(raw.FHIRVersionList) > 0:", "case false && len(raw.FHIRVersionList) > 0:")],
 "M06-unsafe-tgz-accepted": [("tgz.go", "if err := checkEntryName(h.Name); err != nil {", "if err := checkEntryName(h.Name); false && err != nil {")],
 "M07-links-accepted": [("tgz.go", "case tar.TypeDir:\n\t\treturn true, nil", "case tar.TypeDir, tar.TypeSymlink, tar.TypeLink:\n\t\treturn true, nil")],
 "M08-entry-size-limit-ignored": [("tgz.go", "if h.Size < 0 || h.Size > s.lim.MaxEntry {", "if h.Size < 0 {")],
 "M09-total-size-limit-ignored": [("tgz.go", "if s.total > s.lim.MaxTotal {", "if false {")],
 "M10-duplicate-entry-accepted": [("tgz.go", "if s.seen[name] {", "if false {")],
 "M11-cycle-tolerated": [("resolve.go", "if len(a.Cycle) > 0 {", "if false && len(a.Cycle) > 0 {")],
 "M12-unused-exception-tolerated": [("resolve.go", "if len(unused) > 0 {", "if false {")],
 "M13-foreign-package-needs-no-exception": [("resolve.go", "if _, ok := exc[id]; ok {", "if true {")],
 "M14-wildcard-picks-lowest": [("version.go", "compareSemver(sv, best) > 0", "compareSemver(sv, best) < 0")],
 "M15-wildcard-takes-prerelease": [("version.go", "if !ok || sv.pre != \"\" || fmt.Sprintf(\"%d.%d\", sv.major, sv.minor) != v.prefix {", "if !ok || fmt.Sprintf(\"%d.%d\", sv.major, sv.minor) != v.prefix {")],
 "M16-open-skips-series-check": [("open.go", "!slices.Contains(m.Series(), coreSeries) && !excepted", "false")],
 "M17-open-skips-manifest-check": [("open.go", "if err := matchLocked(c.manifest, lp); err != nil {", "if err := matchLocked(c.manifest, lp); false && err != nil {")],
 "M18-subfolder-files-read": [("tgz.go", "if !ok || strings.Contains(rest, \"/\") {", "if !ok {")],
 "M19-root-order-matters": [("graph.go", "\tsort.Strings(sorted)\n\tx := &explorer", "\t_ = sort.Strings\n\tx := &explorer")],
 "M20-core-with-several-versions-accepted": [("graph.go", "if len(m.FHIRVersions) != 1 {", "if len(m.FHIRVersions) < 1 {")],
 "M21-lock-order-not-checked": [("lock.go", "if j, ok := pos[d]; ok && j >= i {", "if j, ok := pos[d]; ok && j >= i && false {")],
 "M22-version-range-accepted": [("version.go", "strings.ContainsAny(s, \" \\t\\n^~<>=|#/\")", "false")],
 "M23-fhir-core-type-not-recognized": [("manifest.go", "t == \"core\" || t == \"fhir.core\"", "t == \"core\"")],
 "M24-resources-not-sorted": [("tgz.go", "\tsort.Slice(out.resources, func(i, j int) bool { return out.resources[i].File < out.resources[j].File })", "\t_ = sort.Slice")],
 "M25-overlap-identical-always": [("overlap.go", "if ra.Hash == rb.Hash {", "if true {")],
 "M26-overlap-semver-always": [("overlap.go", "if sa && sb {", "if sa || sb || true {")],
 "M27-exceptions-not-kept-in-lock": [("resolve.go", "\tl.Exceptions = append(l.Exceptions, opts.Exceptions...)\n", "")],
 "M28-lock-unknown-fields-accepted": [("lock.go", "\tdec.DisallowUnknownFields()\n", "")],
 "M29-first-version-of-a-double-wins": [("graph.go", "\t\tif len(byName[name]) < 2 {", "\t\tif len(byName[name]) < 3 {")],
 "M30-via-not-recorded": [("graph.go", "n.Via = append(append([]string(nil), g.Nodes[from].Via...), from)", "n.Via = nil")],
 "M31-sha-of-excluded-core-checked-as-read": [("lock.go", "if !ok || p.Excluded {\n\t\t\treturn fmt.Errorf(\"invalid lock: order lists", "if !ok || p.Excluded && false {\n\t\t\treturn fmt.Errorf(\"invalid lock: order lists")],
 "M32-excluded-non-core-accepted": [("open.go", "\t\tif !m.IsCore() {\n\t\t\treturn nil, fmt.Errorf(\"%s: excluded, but", "\t\tif false {\n\t\t\treturn nil, fmt.Errorf(\"%s: excluded, but")],
 "M33-excluded-core-of-the-locks-series-accepted": [("open.go", "\t\tif len(m.Series()) == 0 || slices.Contains(m.Series(), coreSeries) {\n\t\t\treturn nil, fmt.Errorf(\"%s: excluded", "\t\tif false {\n\t\t\treturn nil, fmt.Errorf(\"%s: excluded")],
 "M34-excluded-packages-not-verified": [("open.go", "\t\tif !lp.Excluded {\n\t\t\tcontinue", "\t\tif true {\n\t\t\tcontinue")],
 "M35-lock-core-need-not-be-core": [("open.go", "if id == lockCore && !m.IsCore() {", "if false {")],
 "M36-excluded-root-accepted": [("lock.go", "\t\tif rp.Excluded {", "\t\tif false && rp.Excluded {")],
 "M37-undeclared-counts-cores": [("graph.go", "len(n.Manifest.FHIRVersions) == 0 && !n.Manifest.IsCore()", "len(n.Manifest.FHIRVersions) == 0")],
 "M38-lock-duplicate-dependency-accepted": [("lock.go", "if depNames[name] {", "if false {")],
 "M39-manifest-dependency-missing-from-lock-tolerated": [("open.go", "\t\tif !locked[name] {", "\t\tif false {")],
 "M40-excluded-core-without-series-accepted": [("open.go", "len(m.Series()) == 0 || slices.Contains(m.Series(), coreSeries)", "slices.Contains(m.Series(), coreSeries)")],
 "M41-scan-without-resources-stops-at-the-manifest": [("tgz.go", "\t\t\tmanifest = body\n\t\t\tcontinue", "\t\t\tmanifest = body\n\t\t\tif !withResources {\n\t\t\t\tbreak\n\t\t\t}\n\t\t\tcontinue")],
 "M42-excluded-verified-after-the-main-loop": moved_excluded_block(),
 "M44-gzip-trailer-not-verified": [("tgz.go", "\t\t\treturn fmt.Errorf(\"invalid gzip stream: %w\", err)", "\t\t\treturn nil")],
 "M44b-trailing-padding-unbounded": [("tgz.go", "if total > maxTrailingPadding {", "if false {")],
 "M44c-trailing-padding-may-be-data": [("tgz.go", "\t\t\tif c != 0 {", "\t\t\tif c != 0 && false {")],
 "M43-scan-without-resources-ignores-tar-errors": [("tgz.go", "\t\t\treturn nil, fmt.Errorf(\"invalid tar: %w\", err)", "\t\t\tif !withResources {\n\t\t\t\tbreak\n\t\t\t}\n\t\t\treturn nil, fmt.Errorf(\"invalid tar: %w\", err)")],
 # Plan 002: la cascada de canónicos, la regla de base:code y la herencia.
 "M45-series-step-off": [("cascade.go", "\t\tif !declaresOtherSeries(c.info.fhirVersions, coreSeries) {", "\t\tif true {")],
 "M46-series-step-inverted": [("cascade.go", "\t\tif !declaresOtherSeries(c.info.fhirVersions, coreSeries) {", "\t\tif declaresOtherSeries(c.info.fhirVersions, coreSeries) {")],
 "M47-series-applied-to-resources-without-fhirVersion": [("cascade.go", "\tdeclared := false\n\tfor _, v := range versions {", "\tdeclared := true\n\tfor _, v := range versions {")],
 "M48-series-all-losers-drops-everyone": [("cascade.go", "\tif len(keep) == 0 {\n\t\treturn cs, \"every candidate declares another series\"", "\tif false {\n\t\treturn cs, \"every candidate declares another series\"")],
 "M49-series-list-uses-only-the-first-version": [("cascade.go", "\t\tif s == coreSeries {\n\t\t\treturn false\n\t\t}", "\t\tif s == coreSeries {\n\t\t\treturn false\n\t\t}\n\t\tdeclared = true\n\t\tbreak")],
 "M50-status-step-off": [("cascade.go", "\t\tif statusRank(c.info.status) == best {", "\t\tif true {")],
 "M51-status-active-lowest": [("cascade.go", "\tcase statusActive:\n\t\treturn 3", "\tcase statusActive:\n\t\treturn -1")],
 "M52-status-retired-same-as-unknown": [("cascade.go", "\t\treturn 0\n\t}\n\treturn 1\n}", "\t\treturn 1\n\t}\n\treturn 1\n}")],
 "M53-status-unknown-same-as-draft": [("cascade.go", "\t\treturn 0\n\t}\n\treturn 1\n}", "\t\treturn 0\n\t}\n\treturn 2\n}")],
 "M54-publisher-step-off": [("cascade.go", "\t\tif !c.copy {", "\t\tif true {")],
 "M55-publisher-step-inverted": [("cascade.go", "\t\tif !c.copy {", "\t\tif c.copy {")],
 "M56-publisher-by-prefix-instead-of-host": [("cascade.go", "\treturn p != \"\" && r != \"\" && p != r", "\t_, _ = p, r\n\treturn pkgCanonical != \"\" && !strings.HasPrefix(resourceURL, pkgCanonical)")],
 "M57-publisher-host-case-sensitive": [("cascade.go", "\treturn strings.ToLower(u.Host)", "\treturn u.Host")],
 "M58-version-step-off": [("cascade.go", "\to, ok := chooseOrder(ds)\n\tif !ok {", "\to, ok := chooseOrder(ds)\n\tif true || !ok {")],
 "M59-version-step-inverted": [("cascade.go", "\t\tif o.cmp(c.res.Version, best.res.Version) > 0 {", "\t\tif o.cmp(c.res.Version, best.res.Version) < 0 {")],
 "M60-version-comparator-per-valid-subset": [("order.go", "\t\t\tif !o.valid(d.Version) {\n\t\t\t\treturn false\n\t\t\t}", "\t\t\tif !o.valid(d.Version) {\n\t\t\t\tcontinue\n\t\t\t}")],
 "M61-version-declared-algorithm-ignored": [("order.go", "\tif same {\n\t\tif o, ok := orderByName", "\tif false && same {\n\t\tif o, ok := orderByName")],
 "M62-version-expression-treated-as-comparable": [("order.go", "\t\tif d.Expression {\n\t\t\treturn versionOrder{}, false", "\t\tif false && d.Expression {\n\t\t\treturn versionOrder{}, false")],
 "M63-lastupdated-step-off": [("cascade.go", "\t\tif ts[i].Equal(best) {", "\t\tif true || ts[i].Equal(best) {")],
 "M64-lastupdated-step-inverted": [("cascade.go", "\t\tif t.After(best) {", "\t\tif t.Before(best) {")],
 "M65-lastupdated-compared-without-zone": [("cascade.go", "\t\tts[i] = t\n", "\t\tts[i] = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)\n")],
 "M66-lastupdated-missing-instant-tolerated": [("cascade.go", "\t\tif err != nil {\n\t\t\treturn cs, \"an instant is missing or unreadable\"", "\t\tif err != nil {\n\t\t\tt = time.Time{}\n\t\t}\n\t\tif false {\n\t\t\treturn cs, \"an instant is missing or unreadable\"")],
 "M67-tie-picks-the-first": [("cascade.go", "\td.by = StepUnresolved\n\treturn d", "\td.winner, d.by = cur[0], StepLastUpdated\n\treturn d")],
 "M68-publisher-and-version-steps-swapped": [("cascade.go", "\t\t{StepPublisher, stepPublisher},\n\t\t{StepVersion, stepVersion},", "\t\t{StepVersion, stepVersion},\n\t\t{StepPublisher, stepPublisher},")],
 "M69-status-and-series-steps-swapped": [("cascade.go", "\t\t{StepSeries, func(x []*cand) ([]*cand, string) { return stepSeries(x, c.coreSeries) }},\n\t\t{StepStatus, stepStatus},", "\t\t{StepStatus, stepStatus},\n\t\t{StepSeries, func(x []*cand) ([]*cand, string) { return stepSeries(x, c.coreSeries) }},")],
 "M70-key-by-url-only": [("context.go", "g := c.groups[key{r.ResourceType, r.URL}]\n", "g := c.groups[key{\"\", r.URL}]\n"), ("context.go", "c.groups[key{r.ResourceType, r.URL}] = g", "c.groups[key{\"\", r.URL}] = g")],
 "M71-experimental-wins": [("searchparameters.go", "return !x.e.doc.Experimental }},", "return x.e.doc.Experimental }},")],
 "M72-base-code-core-step-off": [("searchparameters.go", "return x.e.cand.pkgID == c.core }},", "return false }},")],
 "M73-base-code-ig-beats-core": [("searchparameters.go", "return x.e.cand.pkgID == c.core }},", "return x.e.cand.pkgID != c.core }},")],
 "M74-base-code-unresolved-picks-the-first": [("searchparameters.go", "\td.by = StepUnresolved\n\treturn d\n}", "\td.winner, d.by = &cur[0], StepCore\n\treturn d\n}")],
 "M75-base-code-unresolved-does-not-block-ancestors": [("searchparameters.go", "\tfor _, base := range chain {\n\t\tfor _, code := range idx.blockedCodes[base] {", "\tfor _, base := range chain[:1] {\n\t\tfor _, code := range idx.blockedCodes[base] {")],
 "M76-inheritance-cut-after-one-level": [("searchparameters.go", "\t\t\tchain = append(chain, p)\n\t\t\tt = p\n", "\t\t\tchain = append(chain, p)\n\t\t\tbreak\n")],
 "M77-inherited-wins-over-the-types-own": [("searchparameters.go", "near = min(near, y.level)", "near = max(near, y.level)")],
 "M78-profile-counts-as-resource-type": [("searchparameters.go", "d.Derivation != derivationConstraint", "true")],
 "M79-logical-model-counts-as-resource-type": [("searchparameters.go", "d != nil && d.Kind == kindResource &&", "d != nil &&")],
 "M80-resolvefrom-without-graph-restriction": [("context.go", "\treturn c.resolve(c.visible[i], resourceType, canonical)", "\t_ = i\n\treturn c.resolve(nil, resourceType, canonical)")],
 "M81-dependency-closure-not-transitive": [("context.go", "\t\t\tfor _, d := range deps[x] {\n\t\t\t\twalk(d)\n\t\t\t}", "\t\t\tfor _, d := range deps[x] {\n\t\t\t\tif j, ok := index[d]; ok {\n\t\t\t\t\tseen[j] = true\n\t\t\t\t}\n\t\t\t}")],
 "M82-fragment-ignored": [("context.go", "\tif cn.Fragment == \"\" {\n\t\treturn out, nil", "\tif true {\n\t\treturn out, nil")],
 "M83-version-ignored": [("context.go", "\tif cn.Version != \"\" {\n\t\tvar same []*cand", "\tif false && cn.Version != \"\" {\n\t\tvar same []*cand")],
 "M84-version-ambiguity-picks-the-first": [("context.go", "\t\tif classes := c.classes(rt, same); len(classes) == 1 {", "\t\tif classes := c.classes(rt, same); len(classes) >= 1 {")],
 "M85-type-ambiguity-tolerated": [("context.go", "\treturn \"\", fmt.Errorf(\"%w: %s is the url of %s: pass the type\", ErrAmbiguousType, url, strings.Join(found, \", \"))", "\treturn found[0], nil")],
 "M86-candidates-not-sorted": [("context.go", "\t\t\t\treturn x\n\t\t\t}\n\t\t\treturn strings.Compare(a.res.File, b.res.File)", "\t\t\t\treturn 0\n\t\t\t}\n\t\t\treturn 0")],
 "M87-conflicts-shares-its-data": [("context.go", "\t\tout[i] = cloneConflict(cf)", "\t\tout[i] = cf")],
 "M88-searchparameters-shares-its-data": [("context.go", "\tout := slices.Clone(sps)", "\tout := sps")],
 "M89-resolve-copies-the-bytes": [("context.go", "\tout := Resolved{Package: win.pkgID, Resource: *win.res}\n", "\tout := Resolved{Package: win.pkgID, Resource: *win.res}\n\tout.Resource.Raw = slices.Clone(out.Resource.Raw)\n")],
 "M90-fhir-name-outside-fhirnames": [("context.go", "func candidateList(cs []*cand) string {", "var leaked = \"status\"\n\nfunc candidateList(cs []*cand) string {")],
 "M91-json-tag-without-source": [("context.go", "\tCode string   `json:\"code\"`", "\tCode string   `json:\"codigo\"`")],
 "M92-canonical-empty-version-accepted": [("canonical.go", "if hasVersion && (version == \"\" || strings.Contains(version, \"|\")) {", "if hasVersion && strings.Contains(version, \"|\") {")],
 "M93-semver-release-below-prerelease": [("order.go", "\tcase len(a.pre) == 0:\n\t\treturn 1 // una versión sin prerelease es mayor", "\tcase len(a.pre) == 0:\n\t\treturn -1")],
 "M94-semver-numbers-compared-as-text": [("order.go", "\tif len(a) != len(b) {\n\t\tif len(a) < len(b) {", "\tif false {\n\t\tif len(a) < len(b) {")],
 "M95-date-accepts-impossible-day": [("order.go", "di > daysIn(yi, mi)", "di > daysIn(yi, 1)")],
 "M96-date-accepts-year-zero": [("order.go", " || y == \"0000\"", "")],
 "M97-natural-compares-digits-as-text": [("order.go", "\t\t\tif c := cmpDigits(ta, tb); c != 0 {", "\t\t\tif c := strings.Compare(ta, tb); c != 0 {")],
 "M98-searchparameter-without-base-is-an-error": [("searchparameters.go", "\t\tif len(d.Base) == 0 {\n\t\t\tcontinue\n\t\t}\n\t\tif d.Code == \"\" {\n\t\t\treturn nil, fmt.Errorf(\"%s: %s: search parameter %s has no code\", w.pkgID", "\t\tif len(d.Base) == 0 {\n\t\t\treturn nil, fmt.Errorf(\"no base\")\n\t\t}\n\t\tif d.Code == \"\" {\n\t\t\treturn nil, fmt.Errorf(\"%s: %s: search parameter %s has no code\", w.pkgID")],
 "M99-unresolved-sp-canonical-falls-back-to-the-first-candidate": [("searchparameters.go", "\t\t\tif err := collectUnresolved(k.url, c.groups[k].cands, docs, idx.blocked, idx.disagree); err != nil {\n\t\t\t\treturn nil, err\n\t\t\t}\n\t\t\tcontinue", "\t\t\t_ = collectUnresolved\n\t\t\tw = c.groups[k].cands[0]")],
 "M100-guard-bypass-strings-fields": [("context.go", "func candidateList(cs []*cand) string {", "var leaked = strings.Fields(\"ValueSet CodeSystem\")\n\nfunc candidateList(cs []*cand) string {")],
 "M101-guard-bypass-leading-space": [("context.go", "func candidateList(cs []*cand) string {", "var leaked = \" SearchParameter\"\n\nfunc candidateList(cs []*cand) string {")],
 "M102-guard-bypass-in-a-001-file": [("lock.go", "// LockSchema es la versión", "var leaked = \"lastUpdated\"\n\n// LockSchema es la versión")],
 "M103-guard-bypass-in-cmd": [("cmd/fhirpkg/main.go", "func usage() {", "var leaked = \"status\"\n\nfunc usage() {")],
 "M104-guard-bypass-verb-prefix": [("context.go", "func candidateList(cs []*cand) string {", "var leaked = \"%sstatus\"\n\nfunc candidateList(cs []*cand) string {")],
 "M105-version-algorithm-system-not-checked": [("context.go", "if d.AlgorithmCoding.System == systemVersionAlgorithm {", "if true {")],
 "M106-explain-single-candidate-without-status": [("context.go", "\t\tcf.Candidates[i].Status = head.Status\n", "\t\t_, _ = i, head\n")],
 "M107-abstract-types-listed": [("searchparameters.go", "\t\t} else {\n\t\t\tc.concrete = append(c.concrete, name)\n\t\t}", "\t\t}\n\t\tc.concrete = append(c.concrete, name)")],
 "M108-abstract-types-not-inherited": [("searchparameters.go", "\t\tparent[name] = bd.Type", "\t\tif !bd.Abstract {\n\t\t\tparent[name] = bd.Type\n\t\t}")],
 "M109-ambiguous-type-without-sentinel": [("context.go", "fmt.Errorf(\"%w: %s is the url of %s: pass the type\", ErrAmbiguousType, url,", "fmt.Errorf(\"%s: %s is the url of %s: pass the type\", \"ambiguous\", url,")],
 "M110-guard-bypass-camelcase-words": [("context.go", "func candidateList(cs []*cand) string {", "var leaked = strings.Fields(\"valueQuantity effectiveDateTime\")\n\nfunc candidateList(cs []*cand) string {")],
 "M111-guard-bypass-list-of-fields": [("context.go", "func candidateList(cs []*cand) string {", "var leaked = strings.Fields(\"url version status\")\n\nfunc candidateList(cs []*cand) string {")],
 "M112-guard-bypass-trim-suffix-verb": [("context.go", "func candidateList(cs []*cand) string {", "var leaked = strings.TrimSuffix(\"status %s\", \" %s\")\n\nfunc candidateList(cs []*cand) string {")],
 "M113-guard-bypass-abstract-type-name": [("context.go", "func candidateList(cs []*cand) string {", "var leaked = \"see DomainResource and Resource\"\n\nfunc candidateList(cs []*cand) string {")],
 "M114-unresolved-sp-candidate-without-code-tolerated": [("searchparameters.go", "\t\tif d.Code == \"\" {\n\t\t\treturn fmt.Errorf(\"%s: %s: search parameter %s has no code\", cd.pkgID, cd.res.File, url)\n\t\t}", "\t\t_ = url")],
 "M115-candidate-order-ignores-file": [("searchparameters.go", "\t\t\treturn strings.Compare(a.res.File, b.res.File)", "\t\t\treturn 0")],
 "R1-X1-resolvefrom-uses-global-decision": [("context.go", "\tif vis != nil {\n\t\td = c.decide(rt, cands)\n\t}", "\tif false {\n\t\td = c.decide(rt, cands)\n\t}")],
 "R1-X2-basecode-allfail-no-fallback": [("searchparameters.go", "\t\t\tnext = cur // todos pierden: el paso no separa", "\t\t\t_ = next")],
 "R1-X3-unresolved-resource-SD-tolerated": [("searchparameters.go", "\t\t\t\t\treturn fmt.Errorf(\"%s: the definition of resource type %q is unresolved (%s): no type can be taken from it\", k.url, d.Type, explainTrace(g.dec.trace))", "\t\t\t\t\t_ = d")],
 "R1-X4-duplicate-type-tolerated": [("searchparameters.go", "\t\t\treturn fmt.Errorf(\"resource type %q is defined by more than one structure definition (%s and %s)\", d.Type, prev.url, k.url)", "\t\t\t_ = prev")],
 "R1-X5-cycle-tolerated": [("searchparameters.go", "\t\t\t\treturn nil, fmt.Errorf(\"inheritance cycle through resource type %s: %s\", p, strings.Join(append(chain, p), \" -> \"))", "\t\t\t\tbreak")],
 "R1-X6-typefor-ignores-visibility": [("context.go", "\t\tif len(c.visibleCands(c.groups[key{t, url}], vis)) > 0 {", "\t\tif len(c.visibleCands(c.groups[key{t, url}], nil)) > 0 {")],
 "R1-X7-base-not-deduped": [("searchparameters.go", "\t\t\tif !seen[e] {", "\t\t\tif true {")],
 "R1-X8-empty-pkg-canonical-is-copy": [("cascade.go", "\treturn p != \"\" && r != \"\" && p != r", "\treturn r != \"\" && p != r")],
 "R1-X9-natural-number-after-text": [("order.go", "\t\tcase ad:\n\t\t\treturn -1", "\t\tcase ad:\n\t\t\treturn 1")],
 "R1-X10-integer-negative-not-inverted": [("order.go", "\tif a.neg {\n\t\treturn -c\n\t}", "\tif false {\n\t\treturn -c\n\t}")],
 "R1-X11-codes-unsorted-within-level": [("searchparameters.go", "\tsort.Strings(codes)\n\n\tvar winners", "\n\n\tvar winners")],
 "R1-X12-baseDefinition-nonresource-not-end": [("searchparameters.go", "\t\tif !isResourceType(bd) {\n\t\t\tcontinue // fin de la cadena (R5: Base)", "\t\tif bd == nil {\n\t\t\tcontinue // fin de la cadena (R5: Base)")],
 "R1-X13-sp-no-code-tolerated": [("searchparameters.go", "\t\t\treturn nil, fmt.Errorf(\"%s: %s: search parameter %s has no code\", w.pkgID, w.res.File, k.url)", "\t\t\tcontinue")],
 "R1-X14-series-uses-first-only": [("cascade.go", "\t\tif s == coreSeries {\n\t\t\treturn false\n\t\t}\n\t\tdeclared = true", "\t\treturn s != coreSeries")],
 "R1-X15-alpha-reversed": [("order.go", "return versionOrder{name, func(s string) bool { return s != \"\" }, strings.Compare}, true", "return versionOrder{name, func(s string) bool { return s != \"\" }, func(a, b string) int { return strings.Compare(b, a) }}, true")],
 "R1-X16-date-partial-padding": [("order.go", "\t\ty, m, d = s, \"01\", \"01\"", "\t\ty, m, d = s, \"12\", \"31\"")],
 "R1-X17-semver-build-counts": [("order.go", "\trest, build, hasBuild := strings.Cut(s, \"+\")", "\trest, build, hasBuild := s, \"\", false")],
 "R1-X18-conflict-winner-index-off": [("context.go", "\t\tif cd == d.winner {\n\t\t\tcf.Winner = i\n\t\t}\n\t}\n\treturn cf", "\t\tif cd == d.winner {\n\t\t\tcf.Winner = 0\n\t\t\t_ = i\n\t\t}\n\t}\n\treturn cf")],
 "R1-X19-fragment-wrong-match": [("context.go", "\t\tif head.ID == id {", "\t\tif head.ID == id || id != \"\" {")],
 "R1-Y1-codes-unsorted-within-level": [("searchparameters.go", "\tsort.Strings(codes)\n\n\tvar winners", "\tsort.Sort(sort.Reverse(sort.StringSlice(codes)))\n\n\tvar winners")],
 "R1-Y2-versioned-ignores-visibility": [("context.go", "\t\tfor _, cd := range cands {\n\t\t\tif cd.res.Version == cn.Version {", "\t\tfor _, cd := range g.cands {\n\t\t\tif cd.res.Version == cn.Version {")],
 "R1-Y3-no-date-inference": [("order.go", "\tfor _, name := range []string{algSemver, algDate} {", "\tfor _, name := range []string{algSemver} {")],
 "R1-Y4-series-nonversion-counts-as-declared": [("cascade.go", "\t\ts, ok := series(v)\n\t\tif !ok {\n\t\t\tcontinue\n\t\t}", "\t\ts, ok := series(v)\n\t\tif !ok {\n\t\t\tdeclared = true\n\t\t\tcontinue\n\t\t}")],
 "R1-Y5-conflicts-unsorted": [("context.go", "\t\tif a.Kind != b.Kind {\n\t\t\treturn a.Kind < b.Kind\n\t\t}", "\t\tif a.Kind != b.Kind {\n\t\t\treturn a.Kind > b.Kind\n\t\t}")],
 "R1-Y6-explain-unrestricted-type": [("context.go", "\trt, err := c.typeFor(resourceType, cn.URL, nil)\n\tif err != nil {\n\t\treturn Conflict{}, err\n\t}\n\tg := c.groups", "\trt := resourceType\n\tif rt == \"\" {\n\t\trt = c.typesOfURL[cn.URL][0]\n\t}\n\tg := c.groups")],
 "R1-Y7-canonical-space-in-url-accepted": [("canonical.go", "\tif strings.IndexFunc(url, unicode.IsSpace) >= 0 || strings.IndexFunc(frag, unicode.IsSpace) >= 0 {", "\tif false {")],
 "R1-Y8-contained-type-mismatch-allowed-fragment-on-version": [("context.go", "\tif cn.URL == \"\" {\n\t\treturn Resolved{}, fmt.Errorf(\"canonical %q is a fragment", "\tif cn.URL == \"x\" {\n\t\treturn Resolved{}, fmt.Errorf(\"canonical %q is a fragment")],
 "R1-Y9-unresolved-SD-tolerated": [("searchparameters.go", "\t\tif g.dec.winner == nil {\n\t\t\tfor _, cd := range g.cands {", "\t\tif g.dec.winner == nil {\n\t\t\tcontinue\n\t\t\tfor _, cd := range g.cands {")],
 "R1-Y10-sp-without-base-silently-and-code-check-first": [("searchparameters.go", "\t\tif d.Code == \"\" {\n\t\t\treturn nil, fmt.Errorf(\"%s: %s: search parameter %s has no code\", w.pkgID", "\t\tif d.Code == \"zz\" {\n\t\t\treturn nil, fmt.Errorf(\"%s: %s: search parameter %s has no code\", w.pkgID")],
 "R1-Y11-lastupdated-text-compare": [("cascade.go", "\t\tif t.After(best) {", "\t\tif t.String() > best.String() {")],
 # Plan 003: el modelo de tipos (reglas de §3.2, D4, H3 y H10). Los P-* corren solo
 # los oráculos de parity/ (el módulo aparte con models).
 "M116-type-rule-logical-accepted": [("modelbuild.go", "d != nil && d.Kind != kindLogical && d.Snapshot != nil &&", "d != nil && d.Snapshot != nil &&")],
 "M117-type-rule-snapshot-not-required": [("modelbuild.go", "d != nil && d.Kind != kindLogical && d.Snapshot != nil &&", "d != nil && d.Kind != kindLogical &&")],
 "M118-type-rule-constraint-accepted": [("modelbuild.go", "(d.Derivation == derivationSpecialization || (d.Derivation == \"\" && d.BaseDefinition == \"\"))", "true")],
 "M119-type-rule-root-without-derivation-rejected": [("modelbuild.go", "(d.Derivation == derivationSpecialization || (d.Derivation == \"\" && d.BaseDefinition == \"\"))", "d.Derivation == derivationSpecialization")],
 "M120-parent-by-last-url-segment": [("modelbuild.go", "\t\t\td.parent = docs[cd].sd.Type\n", "\t\t\t_ = cd\n\t\t\td.parent = d.doc.BaseDefinition[strings.LastIndex(d.doc.BaseDefinition, \"/\")+1:]\n")],
 "M121-parent-need-not-be-a-type": [("modelbuild.go", "\t\t\tif _, ok := defs[d.parent]; !ok {", "\t\t\tif false {")],
 "M122-issubtype-not-transitive": [("model.go", "for cur := child; cur != \"\"; cur = m.types[cur].parent {", "for cur := child; cur != \"\"; cur = \"\" {")],
 "M123-isresource-with-abstracts": [("modelbuild.go", "resource: d.doc.Kind == kindResource && !d.doc.Abstract,", "resource: d.doc.Kind == kindResource,")],
 "M124-isresource-without-kind": [("modelbuild.go", "resource: d.doc.Kind == kindResource && !d.doc.Abstract,", "resource: !d.doc.Abstract,")],
 "M125-slices-as-children": [("modelbuild.go", "\tif isSlice(e) {\n\t\treturn nil\n\t}\n\tif err := p.noteBinding(e); err != nil {", "\tif false {\n\t\treturn nil\n\t}\n\tif err := p.noteBinding(e); err != nil {")],
 "M126-choice-types-sorted": [("modelbuild.go", "\tm.choices[basePath] = codes\n", "\tm.choices[basePath] = slices.Sorted(slices.Values(codes))\n")],
 "M127-content-reference-hash-form-only": [("modelbuild.go", "from, to, ok := strings.Cut(e.ContentReference, \"#\")", "to, ok := strings.CutPrefix(e.ContentReference, \"#\")\n\t\t\tfrom := \"\"")],
 "M128-content-reference-keeps-the-url": [("modelbuild.go", "m.elsewhere[e.Path] = to\n", "m.elsewhere[e.Path] = e.ContentReference\n_ = to\n")],
 "M129-targets-not-deduplicated": [("modelbuild.go", "\t\t\tif !slices.Contains(out, tt) {", "\t\t\tif true {")],
 "M130-targets-by-url-segment": [("modelbuild.go", "\tb.targets[profile] = sd.Type\n\treturn sd.Type, nil", "\tt := profile[strings.LastIndex(profile, \"/\")+1:]\n\tb.targets[profile] = t\n\treturn t, nil")],
 "M131-typeof-takes-one-of-several": [("modelbuild.go", "\tif len(codes) == 1 {\n\t\tm.pathType[e.Path] = codes[0]", "\tif len(codes) >= 1 {\n\t\tm.pathType[e.Path] = codes[0]")],
 "M132-variant-without-capital": [("modelbuild.go", "variant := basePath + upperFirst(code)", "variant := basePath + code")],
 "M133-primitive-value-has-a-fhir-type": [("modelbuild.go", "\tif d.doc.Kind == kindPrimitive {\n\t\troot, _, _", "\tif false {\n\t\troot, _, _")],
 "M134-fhir-type-of-several-types": [("modelbuild.go", "\tif len(e.Type) == 1 {\n\t\tp.b.addFHIRType(p.d, e, e.Path)", "\tif len(e.Type) >= 1 {\n\t\tp.b.addFHIRType(p.d, e, e.Path)")],
 "M135-fhir-type-extension-url-not-checked": [("modelbuild.go", "if x.URL == urlFHIRTypeExtension && x.ValueURL != \"\" {", "if x.ValueURL != \"\" {")],
 "M136-primitive-own-elements-dropped": [("modelbuild.go", "\tparent, name := e.Path[:i], e.Path[i+1:]\n", "\tparent, name := e.Path[:i], e.Path[i+1:]\n\tif p.d.doc.Kind == kindPrimitive {\n\t\treturn nil\n\t}\n")],
 "M137-fhir-version-empty": [("modelbuild.go", "version:   c.set.lock.FHIRVersion,", "version:   \"\",")],
 "M138-cardinality-unbounded-as-one": [("modelbuild.go", "return int32(*e.Min), Unbounded, nil", "return int32(*e.Min), 1, nil")],
 "M139-cardinality-without-variants": [("modelbuild.go", "\t\tif err := p.claim(e, variant, lo, hi); err != nil {\n\t\t\treturn err\n\t\t}\n", "")],
 "M140-cardinality-without-choice-base": [("modelbuild.go", "\tif err := p.claim(e, basePath, lo, hi); err != nil {\n\t\treturn err\n\t}\n", "")],
 "M141-cardinality-min-max-swapped": [("modelbuild.go", "m.card[path] = cardinality{lo, hi}", "m.card[path] = cardinality{hi, lo}")],
 "M142-two-definitions-of-a-type-tolerated": [("modelbuild.go", "\t\t\treturn nil, fmt.Errorf(\"type %q is defined by more than one structure definition (%s and %s)\", d.Type, prev.url, k.url)", "\t\t\t_ = prev\n\t\t\tcontinue")],
 "M143-unresolved-type-definition-tolerated": [("modelbuild.go", "\t\t\t\t\treturn nil, fmt.Errorf(\"%s: the definition of type %q is unresolved (%s): no type can be taken from it\", k.url, d.Type, explainTrace(g.dec.trace))", "\t\t\t\t\t_ = d")],
 "M144-type-inheritance-cycle-tolerated": [("modelbuild.go", "\t\t\t\treturn fmt.Errorf(\"inheritance cycle through type %s: %s\", t, strings.Join(append(chain, t), \" -> \"))", "\t\t\t\tbreak")],
 "M145-path-outside-its-type-tolerated": [("modelbuild.go", "\tif top != p.typeName {", "\tif _ = top; false {")],
 "M146-repeated-path-tolerated": [("modelbuild.go", "\tif p.seen[e.Path] {", "\tif false {")],
 "M147-unresolved-base-definition-tolerated": [("modelbuild.go", "\t\t\t\treturn nil, fmt.Errorf(\"%s: type %s: base definition %s does not resolve: %w\", d.cand.pkgID, name, d.doc.BaseDefinition, err)", "\t\t\t\tcontinue")],
 "M148-content-reference-without-fragment-tolerated": [("modelbuild.go", "\tif !ok || to == \"\" {", "\tif false && (!ok || to == \"\") {")],
 "M149-max-not-a-count-tolerated": [("modelbuild.go", "\tif err != nil || n64 < 0 || n64 > 1<<30 {", "\tif false {")],
 "M150-min-out-of-range-tolerated": [("modelbuild.go", "\tif *e.Min < 0 || *e.Min > 1<<30 {", "\tif false {")],
 "M151-types-shares-its-slice": [("model.go", "return append([]string(nil), m.names...)", "return m.names")],
 "M152-unresolved-target-profile-tolerated": [("modelbuild.go", "\tcd, err := b.c.pick(nil, typeStructureDefinition, cn)\n\tif err != nil {\n\t\treturn \"\", err\n\t}\n\tsd := b.docs[cd].sd", "\tcd, err := b.c.pick(nil, typeStructureDefinition, cn)\n\tif err != nil {\n\t\treturn \"\", nil\n\t}\n\tsd := b.docs[cd].sd")],
 "M153-variant-targets-of-all-types": [("modelbuild.go", "rs, err := p.refsOf(e, func(x string) bool { return x == code })", "rs, err := p.refsOf(e, func(x string) bool { return true })")],
 "M154-choice-type-repeated": [("modelbuild.go", "\t\tif !slices.Contains(codes, t.Code) {", "\t\tif true {")],
 "M155-children-in-reverse-order": [("modelbuild.go", "m.children[parent] = append(m.children[parent], name)", "m.children[parent] = append([]string{name}, m.children[parent]...)")],
 "M156-type-without-code-tolerated": [("modelbuild.go", "\t\t\treturn nil, fmt.Errorf(\"%s: %q: a type has no code\", where, e.Path)", "\t\t\tcontinue")],
 "M157-model-guard-fhir-name-in-modelbuild": [("modelbuild.go", "// definesType informa si", "var leaked = \"SimpleQuantity\"\n\n// definesType informa si")],
 "M158-model-guard-json-tag-without-source": [("modelbuild.go", "Min              *int   `json:\"min\"`", "Min              *int   `json:\"minimum\"`")],
 # Plan 003, code review ronda 1: M1 (fallar cerrado ante snapshots incoherentes), B2
 # y M2 (el oráculo independiente scripts/model_oracle.py sobre los núcleos).
 "M159-content-reference-url-not-checked": [("modelbuild.go", "\tif from != \"\" {", "\tif false {")],
 "M160-content-reference-target-not-checked": [("modelbuild.go", "\tif !p.seen[to] {", "\tif false {")],
 "M161-type-code-not-checked": [("modelbuild.go", "if _, ok := b.defs[t.Code]; !ok && !b.system[t.Code] {", "if false {")],
 "M162-system-type-codes-rejected": [("modelbuild.go", "if _, ok := b.defs[t.Code]; !ok && !b.system[t.Code] {", "if _, ok := b.defs[t.Code]; !ok {")],
 "M163-choice-variant-collision-tolerated": [("modelbuild.go", "\t\tif p.seen[variant] {", "\t\tif false {")],
 "M164-element-without-type-tolerated": [("modelbuild.go", "\t\treturn fmt.Errorf(\"%s: %q has neither a type nor a content reference\", where, e.Path)", "\t\treturn nil")],
 "M165-choice-without-types-tolerated": [("modelbuild.go", "\t\t\treturn fmt.Errorf(\"%s: %q: the choice element has no types\", where, e.Path)", "\t\t\treturn nil")],
 "M166-absent-cardinality-tolerated": [("modelbuild.go", "\t\treturn 0, 0, errors.New(\"min or max is absent (sdf-3)\")", "\t\t_ = errors.New\n\t\treturn 0, 0, nil")],
 "M167-min-above-max-tolerated": [("modelbuild.go", "\tif *e.Min > n {", "\tif false {")],
 "M168-missing-root-tolerated": [("modelbuild.go", "\tif !p.seen[typeName] {", "\tif false {")],
 "M169-orphan-path-tolerated": [("modelbuild.go", "\tif !p.seen[parent] {", "\tif false {")],
 "M170-slice-cardinality-not-checked": [("modelbuild.go", "\tlo, hi, err := cardinalityOf(e)\n\tif err != nil {\n\t\treturn fmt.Errorf(\"%s: %q: %w\", where, e.Path, err)\n\t}\n\tif isSlice(e) {\n\t\treturn nil\n\t}\n", "\tif isSlice(e) {\n\t\treturn nil\n\t}\n\tlo, hi, err := cardinalityOf(e)\n\tif err != nil {\n\t\treturn fmt.Errorf(\"%s: %q: %w\", where, e.Path, err)\n\t}\n")],
 "M171-base-definition-without-derivation-is-a-type": [("modelbuild.go", "(d.Derivation == \"\" && d.BaseDefinition == \"\")", "d.Derivation == \"\"")],
 # M2: las que sobrevivían a la ronda 1 (D y E del revisor) y sus vecinas.
 "M172-reference-element-targets-reversed": [("modelbuild.go", "\tif len(rs) > 0 {\n\t\tm.refs[e.Path] = rs\n\t}", "\tif len(rs) > 0 {\n\t\tif strings.HasPrefix(codes[0], \"Codeable\") {\n\t\t\tslices.Reverse(rs)\n\t\t}\n\t\tm.refs[e.Path] = rs\n\t}")],
 "M173-abstract-type-unbounded-as-one": [("modelbuild.go", "\tif e.ContentReference != \"\" {\n\t\treturn p.addContentReference(e, lo, hi)", "\tif p.d.doc.Abstract && hi == Unbounded {\n\t\thi = 1\n\t}\n\tif e.ContentReference != \"\" {\n\t\treturn p.addContentReference(e, lo, hi)")],
 "M174-variant-targets-reversed": [("modelbuild.go", "\t\tif len(rs) > 0 {\n\t\t\tm.refs[variant] = rs\n\t\t}", "\t\tif len(rs) > 0 {\n\t\t\tslices.Reverse(rs)\n\t\t\tm.refs[variant] = rs\n\t\t}")],
 "M175-variant-targets-truncated": [("modelbuild.go", "\t\tif len(rs) > 0 {\n\t\t\tm.refs[variant] = rs\n\t\t}", "\t\tif len(rs) > 0 {\n\t\t\tm.refs[variant] = rs[:1]\n\t\t}")],
 "M176-element-targets-truncated": [("modelbuild.go", "\t\tm.refs[e.Path] = rs\n", "\t\tm.refs[e.Path] = rs[:1]\n")],
 "M177-fhir-type-of-abstract-types-dropped": [("modelbuild.go", "func (b *modelBuilder) addFHIRType(d *typeDef, e elementDoc, path string) {\n", "func (b *modelBuilder) addFHIRType(d *typeDef, e elementDoc, path string) {\n\tif d.doc.Abstract {\n\t\treturn\n\t}\n")],
 "M178-abstract-type-cardinality-dropped": [("modelbuild.go", "\tm.card[path] = cardinality{lo, hi}\n\tif e.IsSummary {", "\tif !p.d.doc.Abstract {\n\t\tm.card[path] = cardinality{lo, hi}\n\t}\n\tif e.IsSummary {")],
 "M179-element-without-id-tolerated": [("modelbuild.go", "\tif e.ID == \"\" {", "\tif false {")],
 "M180-slice-mark-in-path-tolerated": [("modelbuild.go", "\tif strings.Contains(e.Path, \":\") {", "\tif false {")],
 "M181-content-reference-with-type-tolerated": [("modelbuild.go", "\tif len(e.Type) > 0 {\n\t\treturn fmt.Errorf(\"%s: %q: the element has a content reference", "\tif false {\n\t\treturn fmt.Errorf(\"%s: %q: the element has a content reference")],
 "M182-content-reference-chain-tolerated": [("modelbuild.go", "\tif p.crs[to] {", "\tif false {")],
 "M183-element-and-its-choice-tolerated": [("modelbuild.go", "\tif p.seen[basePath] {", "\tif false {")],
 "M184-system-types-from-any-package": [("modelbuild.go", "if cd.pkgID != c.core {", "if false {")],
 "M185-system-types-from-any-kind": [("modelbuild.go", "if !definesType(d) || d.Kind != kindPrimitive {", "if !definesType(d) {")],
 "M186-content-reference-version-not-cut": [("modelbuild.go", "if u, _, _ := strings.Cut(from, \"|\"); u != p.d.url {", "if u := from; u != p.d.url {")],
 "M187-single-type-choice-fhir-type-on-base": [("modelbuild.go", "p.b.addFHIRType(p.d, e, basePath+upperFirst(codes[0]))", "p.b.addFHIRType(p.d, e, basePath)")],
 "M188-slice-detection-disabled": [("modelbuild.go", "func isSlice(e elementDoc) bool { return strings.Contains(e.ID, \":\") }", "func isSlice(e elementDoc) bool { return false }")],
 "M189-choice-path-collision-tolerated": [("modelbuild.go", "if from, dup := p.claimed[path]; dup {", "if from, dup := p.claimed[path]; false && dup {")],
 "M190-id-unrelated-to-path-tolerated": [("modelbuild.go", "if stripSliceNames(e.ID) != e.Path {", "if false {")],
 "M191-slice-without-base-tolerated": [("modelbuild.go", "if !p.ids[sliceParentID(e.ID)] {", "if false {")],
 "M192-slice-descendant-checked-against-base-path": [("modelbuild.go", "\t\treturn id[:last+end]\n", "\t\treturn id[:last]\n")],
 "M193-system-type-in-choice-or-several-tolerated": [("modelbuild.go", "!ok && (len(e.Type) > 1 || strings.HasSuffix(name, choiceSuffix)) {", "!ok && false {")],
 "M194-system-type-among-several-tolerated": [("modelbuild.go", "!ok && (len(e.Type) > 1 || strings.HasSuffix(name, choiceSuffix)) {", "!ok && strings.HasSuffix(name, choiceSuffix) {")],
 "M195-system-type-in-choice-tolerated": [("modelbuild.go", "!ok && (len(e.Type) > 1 || strings.HasSuffix(name, choiceSuffix)) {", "!ok && len(e.Type) > 1 {")],
 "M196-content-reference-children-tolerated": [("modelbuild.go", "if i >= 0 && p.crs[e.Path[:i]] {", "if false {")],
 "M197-overridden-core-primitive-tolerated": [("modelbuild.go", "if g.dec.winner != cd {", "if false {")],
 # Plan 004: el normalizador (reglas 1 a 9 de §3.1, D2, D6). Los P-07 a P-12 corren
 # además el oráculo de paridad con models (TestNormalizerParity).
 "M198-is-primitive-never": [("modelbuild.go", "primitive: d.doc.Kind == kindPrimitive}", "primitive: false}")],
 "M199-is-primitive-any-non-logical": [("modelbuild.go", "primitive: d.doc.Kind == kindPrimitive}", "primitive: d.doc.Kind != kindLogical}")],
 "M200-lone-low-surrogate-accepted": [("normscan.go", "\t\tcase r >= 0xDC00 && r <= 0xDFFF:", "\t\tcase false:")],
 "M201-lone-high-surrogate-accepted": [("normscan.go", "\t\t\ts.fail(KindSyntax, p-6, \"high surrogate without its low surrogate\")\n\t\t\treturn 0, false\n", "\t\t\treturn p, true\n")],
 "M202-invalid-utf8-accepted": [("normscan.go", "if r == utf8.RuneError && w <= 1 {", "if r == utf8.RuneError && w <= 1 && false {")],
 "M203-control-character-accepted": [("normscan.go", "\t\tcase c < 0x20:\n\t\t\ts.fail(KindSyntax, p, \"control character", "\t\tcase false:\n\t\t\ts.fail(KindSyntax, p, \"control character")],
 "M204-leading-zero-accepted": [("normscan.go", "\tcase p < len(d) && d[p] == '0':\n\t\tp++\n", "\tcase p < len(d) && d[p] == '0':\n\t\tfor p < len(d) && d[p] >= '0' && d[p] <= '9' {\n\t\t\tp++\n\t\t}\n")],
 "M205-trailing-data-accepted": [("normscan.go", "\tif s.pos != len(s.data) {", "\tif false {")],
 "M206-exponent-without-digits-accepted": [("normscan.go", "\t\tif p == q {\n\t\t\treturn p, \"invalid number: no digits in the exponent\"", "\t\tif p == q && false {\n\t\t\treturn p, \"invalid number: no digits in the exponent\"")],
 "M207-object-depth-off-by-one": [("normscan.go", "\tif depth > s.maxDepth {\n\t\treturn s.fail(KindTooDeep, start, \"nesting is deeper than %d\", s.maxDepth)\n\t}\n\ts.pos++\n\tn := s.newNode(kObject, start)", "\tif depth >= s.maxDepth {\n\t\treturn s.fail(KindTooDeep, start, \"nesting is deeper than %d\", s.maxDepth)\n\t}\n\ts.pos++\n\tn := s.newNode(kObject, start)")],
 "M208-array-depth-not-limited": [("normscan.go", "\tif depth > s.maxDepth {\n\t\treturn s.fail(KindTooDeep, start, \"nesting is deeper than %d\", s.maxDepth)\n\t}\n\ts.pos++\n\tn := s.newNode(kArray, start)", "\tif false {\n\t\treturn s.fail(KindTooDeep, start, \"nesting is deeper than %d\", s.maxDepth)\n\t}\n\ts.pos++\n\tn := s.newNode(kArray, start)")],
 "M209-syntax-path-keeps-popped-members": [("normscan.go", "\t\ts.stack = s.stack[:len(s.stack)-1]\n\t\ts.nodes[c].key, s.nodes[c].keyEnd", "\t\ts.nodes[c].key, s.nodes[c].keyEnd")],
 "M210-size-limit-off-by-one": [("normwalk.go", "if len(data) > lim.bytes {", "if len(data) >= lim.bytes {")],
 "M211-escaped-keys-compared-raw": [("normwalk.go", "\tif !nd.keyEsc {\n\t\treturn raw\n\t}", "\tif true {\n\t\treturn raw\n\t}")],
 "M212-strings-copied-without-rewriting": [("normwalk.go", "\t\tif !nd.dirt {", "\t\tif true {")],
 "M213-line-separators-not-escaped": [("normwalk.go", "\t\tcase r == 0x2028 || r == 0x2029:", "\t\tcase false:")],
 "M214-html-escaped": [("normwalk.go", "\t\tdefault:\n\t\t\tdst = utf8.AppendRune(dst, r)", "\t\tcase r == '<' || r == '>' || r == '&':\n\t\t\tdst = append(dst, '\\\\', 'u', '0', '0', '3', 'c')\n\t\tdefault:\n\t\t\tdst = utf8.AppendRune(dst, r)")],
 "M215-delete-escaped": [("normwalk.go", "\t\tcase r < 0x20:\n\t\t\tdst = append(dst,", "\t\tcase r < 0x20 || r == 0x7f:\n\t\t\tdst = append(dst,")],
 "M216-empty-string-accepted": [("normwalk.go", "\t\tif nd.end-nd.start == 2 {", "\t\tif false {")],
 "M217-numbers-truncated": [("normwalk.go", "\tcase kNumber, kTrue, kFalse:\n\t\tw.out = append(w.out, w.data[nd.start:nd.end]...)", "\tcase kNumber, kTrue, kFalse:\n\t\tw.out = append(w.out, w.data[nd.start:min(nd.end, nd.start+15)]...)")],
 "M218-resource-type-not-first": [("normwalk.go", "\tif rt != \"\" {\n\t\tw.out = append(w.out, '\"')", "\tif false {\n\t\tw.out = append(w.out, '\"')")],
 "M219-members-in-input-order": [("normwalk.go", "\t\tcase a.sk != b.sk:", "\t\tcase false:")],
 "M220-members-in-reverse-order": [("normwalk.go", "\t\t\tif a.sk < b.sk {\n\t\t\t\treturn -1\n\t\t\t}\n\t\t\treturn 1", "\t\t\tif a.sk > b.sk {\n\t\t\t\treturn -1\n\t\t\t}\n\t\t\treturn 1")],
 "M221-unknown-properties-in-input-order": [("normwalk.go", "string(w.keyBytes(b.n))); c != 0 {", "string(w.keyBytes(b.n))); false && c != 0 {")],
 "M222-underscore-without-prefix": [("normwalk.go", "\t\t\tw.writeKey(primitiveExtPrefix, v.key)\n\t\t\tif w.objectValue(um, ext) {", "\t\t\tw.writeKey(\"\", v.key)\n\t\t\tif w.objectValue(um, ext) {")],
 "M223-choice-conflict-tolerated": [("normwalk.go", "\t\tif x.ref.variant != g[0].ref.variant {", "\t\tif false {")],
 "M224-duplicate-property-tolerated": [("normwalk.go", "\t\tif *slot != 0 {", "\t\tif false {")],
 "M225-underscore-on-non-primitive-tolerated": [("normwalk.go", "\tif um != 0 && v.kind != vkPrimitive {", "\tif false {")],
 "M226-unknown-property-tolerated": [("normwalk.go", "\t\t\tw.report(KindUnknownProperty, ms[i].n, string(appendPropertyPath(nil, string(w.keyBytes(ms[i].n)))), \"the type has no such element\")", "\t\t\t_ = ms")],
 "M227-underscore-padding-omitted": [("normwalk.go", "\t\tfor ; c != 0; c = w.nodes[c].next {\n\t\t\tw.out = append(w.out, \",null\"...) // el error", "\t\tfor ; c != 0 && false; c = w.nodes[c].next {\n\t\t\tw.out = append(w.out, \",null\"...) // el error")],
 "M227d-suffix-null-reported-before-underscore-errors": [("normwalk.go", "\t\tfor ; c != 0; c = w.nodes[c].next {\n\t\t\tw.out = append(w.out, \",null\"...)", "\t\tfor ; c != 0; c = w.nodes[c].next {\n\t\t\tif w.nodes[c].kind == kNull {\n\t\t\t\tw.report(KindNull, c, \"\", \"x\")\n\t\t\t}\n\t\t\tw.out = append(w.out, \",null\"...)")],
 "M227b-value-padding-omitted": [("normwalk.go", "\t\tfor i := nu; i < nx && !w.trunc; i++ {", "\t\tfor i := nu; i < 0 && !w.trunc; i++ {")],
 "M227c-filtered-suffix-not-null": [("normwalk.go", "\t\tps[i].null = true // el sufijo inferido del valor más corto", "\t\t_ = i // el sufijo inferido del valor más corto")],
 "M228-array-not-required-for-repeating": [("normwalk.go", "\tif nd.kind != kArray {\n\t\tw.report(KindWrongShape, n, \"\", \"the element repeats: an array is expected\")", "\tif false {\n\t\tw.report(KindWrongShape, n, \"\", \"the element repeats: an array is expected\")")],
 "M229-empty-array-tolerated": [("normwalk.go", "\tif nd.first == 0 {\n\t\tw.report(KindEmpty, n, \"\", \"an empty array is not allowed\")", "\tif false {\n\t\tw.report(KindEmpty, n, \"\", \"an empty array is not allowed\")")],
 "M230-empty-object-tolerated": [("normwalk.go", "\tcase nd.first == 0:\n\t\tw.report(KindEmpty, n, \"\", \"an empty object is not allowed\")", "\tcase false:\n\t\tw.report(KindEmpty, n, \"\", \"an empty object is not allowed\")")],
 "M231-null-object-is-a-shape-error": [("normwalk.go", "\tcase nd.kind == kNull:\n\t\tw.report(KindNull, n, \"\", \"null is not allowed here\")\n\tcase nd.kind != kObject:", "\tcase false:\n\t\tw.report(KindNull, n, \"\", \"null is not allowed here\")\n\tcase nd.kind != kObject:")],
 "M232-null-without-underscore-partner-tolerated": [("normwalk.go", "\t\t}\n\t\tw.setIdx(i)\n\t\tif w.nodes[c].kind == kNull {\n\t\t\tif p == 0 || w.nodes[p].kind == kNull {", "\t\t}\n\t\tw.setIdx(i)\n\t\tif w.nodes[c].kind == kNull {\n\t\t\tif false {")],
 "M233-null-without-value-partner-tolerated": [("normwalk.go", "\t\t\tif xm == 0 || i >= nx {\n\t\t\t\tw.report(KindNull, c, \"\", \"null needs a value in the value array at the same position\")\n\t\t\t} else {", "\t\t\tif false {\n\t\t\t\tw.report(KindNull, c, \"\", \"null needs a value in the value array at the same position\")\n\t\t\t} else {")],
 "M234-root-path-missing": [("normwalk.go", "\t\tw.push(rt)\n\t\tdefer w.pop()\n\t}", "\t\t_ = rt\n\t}")],
 "M235-array-index-not-in-the-path": [("normwalk.go", "\t\tw.setIdx(i)\n\t\tif w.occurrence(v, c, mand) {", "\t\t_ = i\n\t\tif w.occurrence(v, c, mand) {")],
 "M236-any-type-is-a-resource": [("normwalk.go", "!w.m.IsResource(rt) || (slot != \"\" && !w.m.IsSubtype(rt, slot))", "false")],
 "M237-slot-type-not-checked": [("normwalk.go", "(slot != \"\" && !w.m.IsSubtype(rt, slot))", "false")],
 "M238-missing-resource-type-tolerated": [("normwalk.go", "\tcase count == 0:\n\t\tw.report(KindMissingResourceType", "\tcase false:\n\t\tw.report(KindMissingResourceType")],
 "M239-duplicate-resource-type-tolerated": [("normwalk.go", "\tcase count > 1:", "\tcase false:")],
 "M240-slot-types-from-every-type": [("normspec.go", "ancestors(func(i typeInfo) bool { return i.resource })", "ancestors(func(i typeInfo) bool { return !i.primitive })")],
 "M241-slot-types-keep-the-shared-root": [("normspec.go", "\t\t\tdelete(res, t)", "\t\t\t_ = t")],
 "M242-underscore-object-takes-the-value": [("normspec.go", "return !slices.Contains(inherited, name) })", "return !slices.Contains(inherited, name) && false })")],
 "M243-underscore-object-from-the-wrong-base": [("normspec.go", "inherited := m.ChildElements(base)", "inherited := m.ChildElements(prim)")],
 "M244-max-zero-element-allowed": [("normspec.go", "ok && hi == 0 {", "ok && hi == 0 && false {")],
 "M245-unbounded-does-not-repeat": [("normspec.go", "v.repeat = hi == Unbounded || hi > 1", "v.repeat = hi > 1")],
 "M246-content-reference-not-followed": [("normspec.go", "\trp := m.ResolvePath(path)", "\trp := path")],
 "M247-inline-children-ignored": [("normspec.go", "\tcase len(m.ChildElements(rp)) > 0:", "\tcase false:")],
 "M248-primitives-as-objects": [("normspec.go", "\tcase m.IsPrimitive(t):", "\tcase false:")],
 "M249-system-types-as-objects": [("normspec.go", "\tcase !m.HasType(t):", "\tcase false:")],
 "M250-underscore-key-not-registered": [("normspec.go", "\t\t\tsp.keys[primitiveExtPrefix+v.key] = keyRef{field: fi, variant: uint16(vi), under: true}\n", "")],
 "M251-error-limit-off-by-one": [("normwalk.go", "\tif len(w.errs) >= w.max {", "\tif len(w.errs) > w.max {")],
 "M252-truncation-not-reported": [("normwalk.go", "\t\tw.trunc = true\n\t\treturn", "\t\treturn")],
 "M253-limits-not-validated": [("normalize.go", "\tif lim.depth < 1 || lim.bytes < 1 || lim.errs < 1 {", "\tif false {")],
 "M254-options-ignored": [("normalize.go", "\tfor _, o := range opts {\n\t\to(&lim)\n\t}", "\t_ = opts")],
 "M255-guard-bypass-resource-type-in-the-walker": [("normwalk.go", "const unknownSK = math.MaxUint32", "const unknownSK = math.MaxUint32\n\nvar leaked = \"resourceType\"")],
 "M256-guard-bypass-resource-name-in-the-walker": [("normwalk.go", "const unknownSK = math.MaxUint32", "const unknownSK = math.MaxUint32\n\nvar leaked = \"see Patient and Bundle\"")],
 "M257-guard-bypass-element-name-in-the-spec": [("normspec.go", "type valueKind uint8", "var leaked = strings.Fields(\"deceased multipleBirth\")\n\ntype valueKind uint8")],
 "M258-error-is-not-an-error-list": [("normwalk.go", "return nil, &ErrorList{Errors: w.errs, Truncated: w.trunc}", "return nil, w.errs[0]")],
 "M259-normalize-output-not-copied-on-error": [("normwalk.go", "\tif len(w.errs) > 0 {\n\t\treturn nil, &ErrorList", "\tif len(w.errs) > 0 {\n\t\treturn w.out, &ErrorList")],
 # Plan 004, code review ronda 1 (H1, M1, M2 y las bajas).
 "M260-underscore-children-from-the-primitive-base": [("normspec.go", "\tfor m.IsPrimitive(base) {\n\t\tbase = m.ParentType(base)\n\t}\n", "")],
 "M261-raw-line-separators-not-rewritten": [("normscan.go", "\t\t\tif c == 0xE2 {", "\t\t\tif c == 0xE2 && false {")],
 "M262-scanner-path-without-the-root-type": [("normscan.go", "\tif len(s.nodes) < 2 || s.nodes[1].kind != kObject {\n\t\treturn rootFallback\n\t}", "\tif true {\n\t\treturn rootFallback\n\t}")],
 "M263-scanner-path-with-raw-keys": [("normscan.go", "\t\tif g.esc {\n\t\t\traw = appendUnescaped(nil, raw)\n\t\t}", "")],
 "M264-scanner-path-root-is-empty": [("fhirnames.go", "rootFallback = \"Resource\"", "rootFallback = \"\"")],
 "M265-property-name-never-delimited": [("normwalk.go", "\tplain := name != \"\"\n", "\tplain := true\n")],
 "M266-unknown-properties-sorted-by-raw-key": [("normwalk.go", "strings.Compare(string(w.keyBytes(a.n)), string(w.keyBytes(b.n)))", "strings.Compare(string(w.data[w.nodes[a.n].key:w.nodes[a.n].keyEnd]), string(w.data[w.nodes[b.n].key:w.nodes[b.n].keyEnd]))")],
 "M267-output-keeps-the-capacity-of-the-input": [("normwalk.go", "\tif out := w.out; cap(out)-len(out) > len(out)/8 {", "\tif out := w.out; cap(out)-len(out) > len(out)/8 && false {")],
 "M268-delimited-name-not-escaped": [("normwalk.go", "\t\tcase r == '`' || r == '\\\\':\n\t\t\tb = append(b, '\\\\', byte(r))\n", "")],
 "M269-property-path-keeps-the-underscore": [("normwalk.go", "return appendPathName(b, strings.TrimPrefix(key, primitiveExtPrefix))", "return appendPathName(b, key)")],
 "M270-scanner-root-type-not-checked-as-identifier": [("normscan.go", "if string(appendPathName(nil, t)) != t {", "if false {")],
 "M271-scanner-path-ignores-the-underscore-rule": [("normscan.go", "b = appendPropertyPath(b, string(raw))", "b = appendPathName(b, string(raw))")],
 "M272-walker-unknown-path-ignores-the-underscore-rule": [("normwalk.go", "string(appendPropertyPath(nil, string(w.keyBytes(ms[i].n))))", "string(appendPathName(nil, string(w.keyBytes(ms[i].n))))")],
 "P-23-delimited-name-cr-not-escaped": [("normwalk.go", "\t\tcase r == '\\r':\n\t\t\tb = append(b, '\\\\', 'r')\n", "")],
 "P-24-delimited-name-ff-not-escaped": [("normwalk.go", "\t\tcase r == '\\f':\n\t\t\tb = append(b, '\\\\', 'f')\n", "")],
 "P-25-delimited-name-control-not-escaped": [("normwalk.go", "\t\tcase r < 0x20:\n\t\t\tb = append(b, '\\\\', 'u', '0', '0', hexDigits[r>>4], hexDigits[r&0xF])\n", "")],
 "P-22-oracle-covered-compares-the-literal-path": [("parity/normparity_test.go", "e.Path == \"\" || d.Elem == e.Path ||", "e.Path == \"\" || d.Path == e.Path ||")],
 "P-18-underscore-children-from-the-primitive-base": [("normspec.go", "\tfor m.IsPrimitive(base) {\n\t\tbase = m.ParentType(base)\n\t}\n", "")],
 "P-19-raw-line-separators-not-rewritten": [("normscan.go", "\t\t\tif c == 0xE2 {", "\t\t\tif c == 0xE2 && false {")],
 "P-20-oracle-does-not-strip-the-underscore-of-the-element-path": [("parity/normparity_test.go", "p, e := join(path, pathName(k)), join(elem, pathName(strings.TrimPrefix(k, \"_\")))", "p, e := join(path, pathName(k)), join(elem, pathName(k))")],
 "P-21-oracle-does-not-delimit-path-names": [("parity/normparity_test.go", "\tplain := name != \"\"\n\tfor i := 0; i < len(name) && plain; i++ {\n\t\tc := name[i]\n\t\tplain = c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9'\n\t}\n\tif plain {", "\tplain := true\n\tif plain {")],
 "P-07-depth-default-below-the-measured-maximum": [("normalize.go", "DefaultMaxDepth = 64", "DefaultMaxDepth = 40")],
 "P-08-members-in-reverse-order": [("normwalk.go", "\t\t\tif a.sk < b.sk {\n\t\t\t\treturn -1\n\t\t\t}\n\t\t\treturn 1", "\t\t\tif a.sk > b.sk {\n\t\t\t\treturn -1\n\t\t\t}\n\t\t\treturn 1")],
 "P-09-strings-copied-without-rewriting": [("normwalk.go", "\t\tif !nd.dirt {", "\t\tif true {")],
 "P-10-unknown-property-tolerated": [("normwalk.go", "\t\t\tw.report(KindUnknownProperty, ms[i].n, string(appendPropertyPath(nil, string(w.keyBytes(ms[i].n)))), \"the type has no such element\")", "\t\t\t_ = ms")],
 "P-11-numbers-truncated": [("normwalk.go", "\tcase kNumber, kTrue, kFalse:\n\t\tw.out = append(w.out, w.data[nd.start:nd.end]...)", "\tcase kNumber, kTrue, kFalse:\n\t\tw.out = append(w.out, w.data[nd.start:min(nd.end, nd.start+15)]...)")],
 "P-12-underscore-without-prefix": [("normwalk.go", "\t\t\tw.writeKey(primitiveExtPrefix, v.key)\n\t\t\tif w.objectValue(um, ext) {", "\t\t\tw.writeKey(\"\", v.key)\n\t\t\tif w.objectValue(um, ext) {")],
 "P-13-oracle-covers-only-ancestors": [("parity/normparity_test.go", "if e.Path == \"\" || d.Elem == e.Path || strings.HasPrefix(d.Elem, e.Path+\".\")", "if e.Path == \"\" || strings.HasPrefix(d.Elem, e.Path+\".\")")],
 "P-14-oracle-calls-every-accepted-resource-unchanged": [("parity/normparity_test.go", "\tcase err == nil && bytes.Equal(out, mr.out):", "\tcase err == nil:")],
 "P-15-oracle-ignores-models-failures": [("parity/normparity_test.go", "\tcase mr.err != nil:\n\t\trule := \"normalize accepts\"", "\tcase false:\n\t\trule := \"normalize accepts\"")],
 "P-16-oracle-does-not-detect-repaired-text": [("parity/normparity_test.go", "\t\tif bytes.Contains(mr.out, []byte(\"\\ufffd\")) {", "\t\tif false {")],
 "P-17-oracle-counts-no-unknown-resource": [("parity/normparity_test.go", "\tcase hasKind(list, fhirpkg.KindUnknownResourceType):", "\tcase false:")],
 "P-01-classified-difference-disappears": [("modelbuild.go", "\t\t\tif !slices.Contains(out, tt) {", "\t\t\tif true {")],
 "P-02-children-order-differs-from-models": [("modelbuild.go", "m.children[parent] = append(m.children[parent], name)", "m.children[parent] = append([]string{name}, m.children[parent]...)")],
 "P-03-fhir-type-always-id": [("modelbuild.go", "\t\t\tb.m.fhirType[path] = x.ValueURL\n", "\t\t\tb.m.fhirType[path] = \"id\"\n")],
 "P-04-abstract-type-elements-dropped": [("modelbuild.go", "\tparent, name := e.Path[:i], e.Path[i+1:]\n", "\tparent, name := e.Path[:i], e.Path[i+1:]\n\tif p.d.doc.Abstract {\n\t\treturn nil\n\t}\n")],
 "P-05-choice-variants-lose-their-targets": [("modelbuild.go", "\t\tif len(rs) > 0 {\n\t\t\tm.refs[variant] = rs\n\t\t}", "\t\t_ = rs")],
 "P-06-nested-backbone-typed-like-models": [("modelbuild.go", "\t\tm.pathType[e.Path] = codes[0]\n", "\t\tm.pathType[e.Path] = codes[0]\n\t\tif codes[0] == \"Element\" {\n\t\t\tm.pathType[e.Path] = \"BackboneElement\"\n\t\t}\n")],

 # Proyección (plan 005, §5.6)
 "PR-01-summary-ignored-below-the-root": [("projection.go", "if summaryKeeps(m, path) {", "if root && m.IsSummary(path) || mandatory(m, path) || m.IsModifier(path) {")],
 "PR-02-summary-true-skips-min1": [("projection.go", "return m.IsSummary(path) || mandatory(m, path) || m.IsModifier(path)\n", "return m.IsSummary(path) || m.IsModifier(path)\n")],
 "PR-03-summary-true-skips-modifiers": [("projection.go", "return m.IsSummary(path) || mandatory(m, path) || m.IsModifier(path)\n", "return m.IsSummary(path) || mandatory(m, path)\n")],
 "PR-04-elements-skip-min1": [("projection.go", "\t\tmandatory(m, path) || m.IsModifier(path)\n}", "\t\tm.IsModifier(path)\n}")],
 "PR-05-elements-skip-modifiers": [("projection.go", "\t\tmandatory(m, path) || m.IsModifier(path)\n}", "\t\tmandatory(m, path)\n}")],
 "PR-06-elements-skip-id-meta": [("projection.go", "p.mode == SummaryFalse && (fs.name == elemID || fs.name == elemMeta) ||", "")],
 "PR-07-text-skips-text": [("projection.go", "(fs.name == elemText || fs.name == elemID || fs.name == elemMeta)", "(fs.name == elemID || fs.name == elemMeta)")],
 "PR-08-extension-not-copied-whole": [("projection.go", "v.kind == vkObject && v.scope == typeExtension {", "v.kind == vkObject && v.scope == typeExtension && false {")],
 "PR-09-data-keeps-text-of-contained": [("projection.go", "if resLevel && fs.name == elemText {", "if resLevel && root && fs.name == elemText {")],
 "PR-10-data-drops-text-below-the-resource": [("projection.go", "if resLevel && fs.name == elemText {", "if fs.name == elemText {")],
 "PR-11-underscore-array-not-filtered": [("normwalk.go", "um != 0 && w.p.filtersUnderscore() {", "um != 0 && w.p.filtersUnderscore() && false {")],
 "PR-12-underscore-array-dropped": [("normwalk.go", "\tif keptExt > 0 {", "\tif keptExt > 0 && false {")],
 "PR-13-null-position-kept": [("normwalk.go", "if p.null && p.ext == nil {", "if false {")],
 "PR-14-empty-container-kept": [("normwalk.go", "if w.object(n, sp, \"\") > 0 {", "if w.object(n, sp, \"\") >= 0 {")],
 "PR-15-dropped-element-not-counted-as-loss": [("projection.go", "\tw.out, *first = w.out[:mark], wasFirst\n\tw.loss()\n\treturn false\n}", "\tw.out, *first = w.out[:mark], wasFirst\n\treturn false\n}")],
 "PR-16-referenced-contained-dropped": [("projection.go", "\t\t\tkept[i] = true\n\t\t\tfor r := range fr.cl[i].refs {", "\t\t\tkept[i] = false\n\t\t\tfor r := range fr.cl[i].refs {")],
 "PR-17-contained-not-transitive": [("projection.go", "for r := range fr.cl[i].refs {", "for r := range map[string]bool{} {")],
 "PR-18-unreferenced-contained-kept": [("projection.go", "case !kept[i]:\n\t\t\tfr.lost = true", "case !kept[i] && false:\n\t\t\tfr.lost = true")],
 "PR-19-tag-always": [("projection.go", "if fr.lost {\n\t\tw.addTag(fr)", "if true {\n\t\tw.addTag(fr)")],
 "PR-20-tag-never": [("projection.go", "if fr.lost {\n\t\tw.addTag(fr)", "if false {\n\t\tw.addTag(fr)")],
 "PR-21-tag-duplicated": [("projection.go", "if sys == systemSubsetted && code == codeSubsetted {\n\t\t\treturn true", "if sys == systemSubsetted && code == codeSubsetted && false {\n\t\t\treturn true")],
 "PR-22-tag-only-at-the-root": [("projection.go", "if fr.lost {\n\t\tw.addTag(fr)", "if fr.lost && fr.parent == nil {\n\t\tw.addTag(fr)")],
 "PR-23-tag-replaces-the-others": [("projection.go", "w.out = slices.Insert(w.out, fr.metaStart+int(s.nodes[arr].end)-1, append([]byte{','}, tag...)...)", "w.out = slices.Insert(w.out, fr.metaStart+int(s.nodes[arr].end)-1, append([]byte{}, tag...)...)")],
 "PR-24-modifier-always-false": [("model.go", "func (m *Model) IsModifier(path string) bool { return m.modifier[path] }", "func (m *Model) IsModifier(path string) bool { return false }")],
 "PR-25-summary-ignores-choice-variants": [("modelbuild.go", "\tif e.IsSummary {\n\t\tm.summary[path] = true", "\tif e.IsSummary && !strings.Contains(e.Path, \"[x]\") {\n\t\tm.summary[path] = true")],
 "PR-28-mandatory-primitive-underscore-filtered": [("normwalk.go", "um != 0 && w.copy == 0 && mandatory(w.m, sp.scope+\".\"+fs.name) {", "um != 0 && w.copy == 0 && mandatory(w.m, sp.scope+\".\"+fs.name) && false {")],
 "PR-36-mandatory-fallback-per-field": [("normwalk.go", "\tif !mand {\n\t\treturn w.element(v, n)", "\tif !mand || w.path[len(w.path)-1].idx >= 0 {\n\t\treturn w.element(v, n)")],
 "PR-31-emptied-mandatory-removed": [("normwalk.go", "\tif !mand {\n\t\treturn w.element(v, n)", "\tif !mand || true {\n\t\treturn w.element(v, n)")],
 "PR-32-canonical-local-not-collected": [("normwalk.go", "(sp.scope == typeReference && v.key == elemReference || v.prim == typeCanonical) {", "(sp.scope == typeReference && v.key == elemReference) {")],
 "PR-33-contained-closure-ignores-nested-refs": [("projection.go", "\t\t\tfor r := range fr.cl[i].refs {\n\t\t\t\tif !fr.refs[r] {", "\t\t\tfor r := range fr.cl[i].refs {\n\t\t\t\tif !fr.refs[r] && false {")],
 "PR-35-null-underscore-kept": [("normwalk.go", "um != 0 && w.p.filtersUnderscore() {", "um != 0 && w.p.filtersUnderscore() && !(w.nodes[um].kind == kArray && w.nodes[w.nodes[um].first].kind == kNull) {")],
 'O-R1-data-keeps-text': [('scripts/projection_oracle.py', '            if root and k == N_TEXT:\n                lost = True', '            if False and root and k == N_TEXT:\n                lost = True')],
 "PR-37-walker-rewrites-one-number-lexeme": [("normwalk.go", "\tcase kNumber, kTrue, kFalse:\n\t\tw.out = append(w.out, w.data[nd.start:nd.end]...)", "\tcase kNumber, kTrue, kFalse:\n\t\tif string(w.data[nd.start:nd.end]) == \"1.50\" {\n\t\t\tw.out = append(w.out, \"1.5\"...)\n\t\t} else {\n\t\t\tw.out = append(w.out, w.data[nd.start:nd.end]...)\n\t\t}")],
 'O-R10-structuredefinition-last-wins': [('scripts/projection_oracle.py', 'win = cascade(cands, core_series, "StructureDefinition " + url).res', 'win = cands[-1].res')],
 'O-R10-structuredefinition-first-wins': [('scripts/projection_oracle.py', 'win = cascade(cands, core_series, "StructureDefinition " + url).res', 'win = cands[0].res')],
 'O-R10-structuredefinition-filename-filter': [('scripts/projection_oracle.py', '                        elif _root_json(mem):\n                            raw = tf.extractfile(mem).read()\n                            if not _may_be_sd(raw):', '                        elif _root_json(mem) and mem.name.startswith("package/StructureDefinition-"):\n                            raw = tf.extractfile(mem).read()\n                            if not _may_be_sd(raw):')],
 'O-R1-false-filters': [('scripts/projection_oracle.py', '        if eff == "false":\n            return resource_obj', '        if eff == "false":\n            eff, names = "elements", set()')],
 'O-R2-summary-ignored': [('scripts/projection_oracle.py', '            if kid.summary:\n                return True, "summary"', '            if False:\n                return True, "summary"')],
 'O-R2-required-dropped-in-true': [('scripts/projection_oracle.py', '            if kid.min > 0:\n                return True, "required"\n            if kid.summary', '            if kid.summary')],
 'O-R2-modifier-dropped-in-true': [('scripts/projection_oracle.py', '            if kid.modifier:\n                return True, "modifier"\n            return False, None\n        # text', '            return False, None\n        # text')],
 'O-R2-text-without-meta': [('scripts/projection_oracle.py', 'kid.elname in (N_TEXT, N_ID, N_META):', 'kid.elname in (N_TEXT, N_ID):')],
 'O-R2-elements-without-id': [('scripts/projection_oracle.py', 'kid.elname in names or kid.elname in (N_ID, N_META)', 'kid.elname in names or kid.elname in (N_META,)')],
 'O-R2-text-modifier-dropped': [('scripts/projection_oracle.py', '        if kid.min > 0:\n            return True, "required"\n        if kid.modifier:\n            return True, "modifier"\n        return False, None\n\n    def level', '        if kid.min > 0:\n            return True, "required"\n        return False, None\n\n    def level')],
 'O-R3-extension-altered': [('scripts/projection_oracle.py', '                self.hit("R3.extension_whole")\n                out[k] = v', '                self.hit("R3.extension_whole")\n                out[k] = [{kk: vv for kk, vv in o.items() if kk != "url"} if type(o) is dict else o for o in (v if type(v) is list else [v])]')],
 'O-D1-extension-filtered-as-complex': [('scripts/projection_oracle.py', '            elif kind == "ext":', '            elif False:')],
 'O-R4-underscore-unfiltered': [('scripts/projection_oracle.py', 'fe, l = self.level(ei, self.element_node, "true", None, False)', 'fe, l = ei, False')],
 'O-D8-mandatory-pair-not-whole': [('scripts/projection_oracle.py', '        if kid.min > 0:\n            self.hit("R4.mandatory_pair_whole")', '        if False:\n            self.hit("R4.mandatory_pair_whole")')],
 'O-R4-null-only-array-kept': [('scripts/projection_oracle.py', '            return kx, (ke if has_e else MISS), lost', '            return kx, (ke if ev is not MISS else MISS), lost')],
 'O-R5-empty-object-kept': [('scripts/projection_oracle.py', '                    if not r:\n                        if kid.min > 0:', '                    if False:\n                        if kid.min > 0:')],
 'O-D8-occurrence-not-whole': [('scripts/projection_oracle.py', '                        if kid.min > 0:\n                            self.hit("R5.mandatory_occurrence_whole")', '                        if False:\n                            self.hit("R5.mandatory_occurrence_whole")')],
 'O-R5-empty-primitive-kept': [('scripts/projection_oracle.py', '            if xi is None and fe is None:\n                lost = True', '            if False:\n                lost = True')],
 'O-R6-nested-not-projected-true': [('scripts/projection_oracle.py', '                    self.hit("R6.nested_projected")\n                    r, l = self.resource(o, "true", None)', '                    self.hit("R6.nested_projected")\n                    r, l = o, False')],
 'O-R6-nested-not-projected-data': [('scripts/projection_oracle.py', 'r, l = self.resource(o, "data", None)', 'r, l = o, False')],
 'O-D9-closure-not-transitive': [('scripts/projection_oracle.py', '                todo.extend(sub)', '                pass')],
 'O-D9-canonical-ignored': [('scripts/projection_oracle.py', 'kid.tname == T_CANONICAL or (node.key[0] == T_REFERENCE', '(node.key[0] == T_REFERENCE')],
 'O-D9-all-contained-kept': [('scripts/projection_oracle.py', '        refs = set()\n        self.scan(out, node, refs)', '        refs = set(by_id)')],
 'O-D9-contained-kept-unprojected': [('scripts/projection_oracle.py', '                    proj, l = self.resource(c, "true", None)', '                    proj, l = c, False')],
 'O-D9-contained-in-wrong-position': [('scripts/projection_oracle.py', '            if not placed:\n                items.append((N_CONTAINED, res))', '            if True:\n                items = [i for i in items if i[0] != N_CONTAINED]\n                items.append((N_CONTAINED, res))')],
 'O-D9-reference-in-extension-ignored': [('scripts/projection_oracle.py', '            elif kid.kind in ("cx", "ext"):\n                child = self.model.nodes[kid.nkey]\n                for o in (v if type(v) is list else [v]):\n                    if type(o) is dict:\n                        self.scan(o, child, refs)', '            elif kid.kind in ("cx",):\n                child = self.model.nodes[kid.nkey]\n                for o in (v if type(v) is list else [v]):\n                    if type(o) is dict:\n                        self.scan(o, child, refs)')],
 'O-R8-tag-duplicated': [('scripts/projection_oracle.py', 't.get("code") == SUBSETTED_CODE)', 't.get("code") == "x")')],
 'O-R8-tag-without-display': [('scripts/projection_oracle.py', '        if self.display is not None:\n            coding', '        if False:\n            coding')],
 'O-R8-no-tag-on-loss': [('scripts/projection_oracle.py', '        if lost:\n            out = self.add_tag(out, node)', '        if False:\n            out = self.add_tag(out, node)')],
 'O-R8-nested-loss-ignored': [('scripts/projection_oracle.py', '                    res.append(r)\n                    lost = lost or l\n                if res:', '                    res.append(r)\n                if res:')],
 'O-R9-duplicate-key-accepted': [('scripts/projection_oracle.py', '        if k in d:\n            raise OracleError("duplicate key %r" % k)', '        if False:\n            raise OracleError("duplicate key %r" % k)')],
 'O-R9-non-json-constant-accepted': [('scripts/projection_oracle.py', '    raise OracleError("non-JSON constant %s" % c)', '    return 0')],
 "P06-level-before-experimental": [("searchparameters.go", "\t\t{StepNotExperimental, func(x typeCand, _ []typeCand) bool { return !x.e.doc.Experimental }},\n", ""), ("searchparameters.go", "\t\t{StepCore, func(x typeCand, _ []typeCand) bool {", "\t\t{StepNotExperimental, func(x typeCand, _ []typeCand) bool { return !x.e.doc.Experimental }},\n\t\t{StepCore, func(x typeCand, _ []typeCand) bool {")],
 "P06-experimental-decides-only-at-the-closest-level": [("searchparameters.go", "return !x.e.doc.Experimental }},", "return !x.e.doc.Experimental || x.level > 0 }},")],
 "P06-selection-ignored": [("searchparameters.go", "\tif sel != nil {\n\t\t// La selección gana", "\tif false && sel != nil {\n\t\t// La selección gana")],
 "P06-two-selections-resolved-by-the-first": [("searchparameters.go", "\tif sel != nil && sel.conflicting {", "\tif false && sel != nil && sel.conflicting {")],
 "P06-invalid-selection-fails-NewContext": [("searchparameters.go", "\tc.selections = results\n", "\tc.selections = results\n\tfor _, r := range results {\n\t\tif !r.Applied {\n\t\t\treturn fmt.Errorf(\"selection: %s\", r.Diagnostic)\n\t\t}\n\t}\n")],
 "P06-selection-ignores-the-types-base": [("selection.go", "\t\tcase levelOf(c.chains[x.Type], e.doc) < 0:", "\t\tcase false:")],
 "P06-selection-of-an-abstract-type-accepted": [("selection.go", "\t\tcase !concrete[x.Type]:", "\t\tcase false:")],
 "P06-selections-unsorted": [("selection.go", "\t\t\treturn a.Type < b.Type", "\t\t\treturn a.Type > b.Type")],
 "P06-conflicts-recorded-for-abstract-types": [("searchparameters.go", "\t\tif concrete[t] {\n\t\t\tc.conflicts = append(c.conflicts, conflicts...)", "\t\tif true {\n\t\t\tc.conflicts = append(c.conflicts, conflicts...)")],
 "P06-conflicts-not-recorded": [("searchparameters.go", "\t\tif concrete[t] {\n\t\t\tc.conflicts = append(c.conflicts, conflicts...)", "\t\tif false {\n\t\t\tc.conflicts = append(c.conflicts, conflicts...)")],
 "P06-candidate-counted-at-every-base": [("searchparameters.go", "\t\t\tif !seen[e] {\n\t\t\t\tseen[e] = true\n\t\t\t\tbyCode", "\t\t\tif true {\n\t\t\t\tseen[e] = true\n\t\t\t\tbyCode")],
 "P06-unresolved-canonical-does-not-block": [("searchparameters.go", "\tif len(bl) > 0 {\n\t\tdetail :=", "\tif false && len(bl) > 0 {\n\t\tdetail :=")],
 "P06-unresolved-candidates-cross-product": [("searchparameters.go", "\t\tps := map[baseCode]bool{}\n\t\tfor _, b := range d.Base {\n\t\t\tps[baseCode{b, d.Code}] = true\n\t\t}", "\t\tps := map[baseCode]bool{}\n\t\tfor _, b := range d.Base {\n\t\t\tfor _, o := range cs {\n\t\t\t\tps[baseCode{b, docs[o].sp.Code}] = true\n\t\t\t}\n\t\t}")],
 "P06-unresolved-disagreement-not-reported": [("searchparameters.go", "\t\tif !maps.Equal(pairs[0], pairs[i]) {", "\t\tif false && !maps.Equal(pairs[0], pairs[i]) {")],
 "P06-selected-loser-stays-in-the-list": [("searchparameters.go", "\tsort.SliceStable(winners, func(i, j int) bool { return winners[i].level < winners[j].level })", "\tsort.SliceStable(winners, func(i, j int) bool { return winners[i].level > winners[j].level })")],
 "P06-binding-not-inherited-through-content-reference": [("model.go", "b, ok := m.binding[m.redirect(path)]", "b, ok := m.binding[path]")],
 "P06-binding-content-reference-one-level-only": [("model.go", "\t\tif to, ok := m.elsewhere[acc]; ok {", "\t\tif to, ok := m.elsewhere[acc]; ok && i >= strings.Count(path, \".\")-1 {")],
 "P06-binding-eld5-tolerated": [("modelbuild.go", "\tif e.ContentReference != \"\" {\n\t\treturn fmt.Errorf(\"%s: %q: the element has a content reference and a binding (eld-5)\", p.where, e.Path)\n\t}", "\t_ = e.ContentReference")],
 "P06-binding-without-strength-tolerated": [("modelbuild.go", "\tif e.Binding.Strength == \"\" {", "\tif false {")],
 "P06-binding-of-another-element": [("model.go", "\tb, ok := m.binding[m.redirect(path)]\n", "\tb, ok := m.binding[m.redirect(path)]\n\tok = ok || len(m.children[path]) > 0\n")],
 "P06-binding-value-set-version-stripped": [("modelbuild.go", "ValueSet: e.Binding.ValueSet}\n\treturn nil", "ValueSet: strings.Split(e.Binding.ValueSet, \"|\")[0]}\n\treturn nil")],
 # Plan 007: la equivalencia de candidatos (clases, procedencia, representante) y la
 # cardinalidad de la raíz.
 "P07-equivalence-ignores-another-element": [("equivalence.go", "\t\tif skip == \"\" || k != skip {\n\t\t\tkeys = append(keys, k)", "\t\tif k != skip && k != \"meta\" {\n\t\t\tkeys = append(keys, k)")],
 "P07-equivalence-accepts-additional": [("equivalence.go", "\treturn st == narrativeGenerated\n", "\treturn st == narrativeGenerated || st == \"additional\"\n")],
 "P07-equivalence-accepts-any-status": [("equivalence.go", "\treturn st == narrativeGenerated\n", "\treturn true\n")],
 "P07-equivalence-strips-text-recursively": [("equivalence.go", "sameObjects(oa, ob, narrativeText) && c.carriesText(rt)", "sameJSON(stripAllText(a.res.Raw), stripAllText(b.res.Raw)) && c.carriesText(rt)"),
   ("equivalence.go", "// isCopyClass dice si", "func stripAllText(raw []byte) []byte {\n\tv, _ := decodeExact(raw)\n\tvar walk func(any) any\n\twalk = func(x any) any {\n\t\tswitch y := x.(type) {\n\t\tcase map[string]any:\n\t\t\tdelete(y, narrativeText)\n\t\t\tfor k, e := range y {\n\t\t\t\ty[k] = walk(e)\n\t\t\t}\n\t\tcase []any:\n\t\t\tfor i, e := range y {\n\t\t\t\ty[i] = walk(e)\n\t\t\t}\n\t\t}\n\t\treturn x\n\t}\n\tb, _ := json.Marshal(walk(v))\n\treturn b\n}\n\n// isCopyClass dice si")],
 "P07-equivalence-ignores-narrative-id-and-extension": [("equivalence.go", "\t\tif k != narrativeStatus && k != narrativeDiv {\n\t\t\treturn false\n\t\t}", "\t\tif false && k != narrativeStatus && k != narrativeDiv {\n\t\t\treturn false\n\t\t}")],
 "P07-equivalence-absent-narrative-is-not-generated": [("equivalence.go", "\traw, ok := o[narrativeText]\n\tif !ok {\n\t\treturn true\n\t}", "\traw, ok := o[narrativeText]\n\tif !ok {\n\t\treturn false\n\t}")],
 "P07-equivalence-applies-to-every-type": [("equivalence.go", "sameObjects(oa, ob, narrativeText) && c.carriesText(rt)", "sameObjects(oa, ob, narrativeText)")],
 "P07-equivalence-without-identity": [("equivalence.go", "\tif sameObjects(oa, ob, \"\") {\n\t\treturn true\n\t}", "")],
 "P07-equivalence-decimal-precision-ignored": [("equivalence.go", "\tdec.UseNumber()\n", "")],
 "P07-representative-from-load-order": [("equivalence.go", "\tfor _, cd := range class[1:] {\n\t\tif r, br := rank(cd), rank(best); r < br || r == br && lessCand(cd, best) {", "\tfor _, cd := range class[1:] {\n\t\tif r, br := rank(cd), rank(best); false && (r < br || r == br && lessCand(cd, best)) {")],
 "P07-representative-prefers-non-copy-to-core": [("equivalence.go", "\t\tcase cd.pkgID == c.core:\n\t\t\treturn 0\n\t\tcase !cd.copy:\n\t\t\treturn 1", "\t\tcase cd.pkgID == c.core:\n\t\t\treturn 1\n\t\tcase !cd.copy:\n\t\t\treturn 0")],
 "P07-representative-ties-by-last-file": [("equivalence.go", "\treturn a.res.File < b.res.File\n", "\treturn a.res.File > b.res.File\n")],
 "P07-class-is-a-copy-if-any-member-is": [("equivalence.go", "\treturn !slices.ContainsFunc(class, func(cd *cand) bool { return !cd.copy })", "\treturn slices.ContainsFunc(class, func(cd *cand) bool { return cd.copy })")],
 "P07-class-copy-from-the-first-member": [("cascade.go", "\t\t\thead.copy = isCopyClass(cl)", "\t\t\thead.copy = cl[0].copy")],
 "P07-exact-version-without-equivalence": [("context.go", "\t\tif classes := c.classes(rt, same); len(classes) == 1 {\n\t\t\treturn c.representative(classes[0]), nil\n\t\t}", "\t\tif len(same) == 1 {\n\t\t\treturn same[0], nil\n\t\t}")],
 "P07-resolvefrom-classes-before-visibility": [("context.go", "\t\td = c.decide(rt, cands)\n", "\t\td = c.decide(rt, cands)\n\t\tif d.winner != nil {\n\t\t\tfor _, cl := range c.classes(rt, g.cands) {\n\t\t\t\tif slices.Contains(cl, d.winner) {\n\t\t\t\t\td.winner = c.representative(cl)\n\t\t\t\t}\n\t\t\t}\n\t\t}\n")],
 "P07-equivalence-step-skipped": [("cascade.go", "\tif classes := c.classes(rt, cs); len(classes) < len(cs) {", "\tif classes := c.classes(rt, cs); false && len(classes) < len(cs) {")],
 "P07-equivalence-trace-counts-candidates": [("cascade.go", "In: len(cs), Out: len(classes)}", "In: len(cs), Out: len(cs)}")],
 "P07-equivalence-winner-is-the-class-head": [("cascade.go", "\t\treturn c.representative(members[h])", "\t\treturn h")],
 "P07-representative-ties-alphabetically-by-package": [("equivalence.go", "\tif a.pkg != b.pkg {\n\t\treturn a.pkg < b.pkg\n\t}", "\tif x := strings.Compare(a.pkgID, b.pkgID); x != 0 {\n\t\treturn x < 0\n\t}")],
 "P07-equivalence-skips-the-empty-key-always": [("equivalence.go", "\t\tif skip == \"\" || k != skip {\n\t\t\tkeys = append(keys, k)", "\t\tif k != skip {\n\t\t\tkeys = append(keys, k)")],
 "P07-equivalence-normalizes-numbers": [("equivalence.go", "\tif bytes.Equal(a, b) {\n\t\treturn true\n\t}\n\tva, ok := decodeExact(a)", "\tif bytes.Equal(bytes.ReplaceAll(bytes.ToLower(a), []byte(\"+\"), nil), bytes.ReplaceAll(bytes.ToLower(b), []byte(\"+\"), nil)) {\n\t\treturn true\n\t}\n\tva, ok := decodeExact(a)")],
 "P07-root-has-no-cardinality": [("modelbuild.go", "\t\tm.card[e.Path] = cardinality{lo, hi}\n\t\treturn nil\n\t}\n\tparent, name", "\t\t_, _ = lo, hi\n\t\treturn nil\n\t}\n\tparent, name")],
 "P07-root-cardinality-constant": [("modelbuild.go", "\t\tm.card[e.Path] = cardinality{lo, hi}\n\t\treturn nil\n\t}\n\tparent, name", "\t\tm.card[e.Path] = cardinality{0, Unbounded}\n\t\treturn nil\n\t}\n\tparent, name")],
 "P07-root-cardinality-of-another-element": [("modelbuild.go", "\tfor path, b := range p.binding {\n\t\tp.b.m.binding[path] = b", "\tif n := len(elements); n > 1 {\n\t\tp.b.m.card[typeName] = p.b.m.card[elements[n-1].Path]\n\t}\n\tfor path, b := range p.binding {\n\t\tp.b.m.binding[path] = b")],
 "P07-root-is-summary": [("modelbuild.go", "\t\tm.card[e.Path] = cardinality{lo, hi}\n\t\treturn nil\n\t}\n\tparent, name", "\t\tm.card[e.Path] = cardinality{lo, hi}\n\t\tif e.IsSummary {\n\t\t\tm.summary[e.Path] = true\n\t\t}\n\t\treturn nil\n\t}\n\tparent, name")],
}

def sha(*parts):
    h = hashlib.sha256()
    for p in parts:
        h.update(p if isinstance(p, bytes) else p.encode())
        h.update(b"\0")
    return h.hexdigest()

def tree_hash():
    items = []
    for root, dirs, files in os.walk(R):
        dirs[:] = sorted(d for d in dirs if d not in (".git", ".cache", "__pycache__", "docs"))
        for f in sorted(files):
            # Todo script de scripts/ puede ser un oráculo que ejecutan los tests.
            in_scripts = os.path.relpath(root, R) == "scripts" and f.endswith(".py")
            if f.endswith(".go") or in_scripts or "testdata" in os.path.relpath(root, R).split(os.sep) or f in ("packages.sha256", "go.mod"):
                p = os.path.join(root, f)
                items.append(os.path.relpath(p, R))
                items.append(open(p, "rb").read())
    return sha(*items)

def load_cache():
    try:
        c = json.load(open(CACHE))
        return c.get("entries", {}) if c.get("version") == CACHE_VERSION else {}
    except Exception:
        return {}

def save_cache(entries):
    os.makedirs(os.path.dirname(CACHE), exist_ok=True)
    json.dump({"version": CACHE_VERSION, "entries": entries}, open(CACHE, "w"), indent=1, sort_keys=True)

TIMEOUT = int(os.environ.get("MUTATION_TIMEOUT", "900"))
GRACE = 120  # margen del arnés sobre el -timeout de go test

def run_cmd(cmd, cwd, env, timeout=None):
    """Como subprocess.run con salida capturada, pero en su propio grupo de procesos:
    al vencer el plazo se mata todo el grupo (el binario de prueba incluido), para no
    dejar procesos huérfanos que carguen la máquina y alarguen las demás mutaciones."""
    p = subprocess.Popen(cmd, cwd=cwd, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, start_new_session=True)
    try:
        out, err = p.communicate(timeout=timeout or TIMEOUT + GRACE)
    except subprocess.TimeoutExpired:
        os.killpg(p.pid, signal.SIGKILL)
        p.communicate()
        raise
    return subprocess.CompletedProcess(cmd, p.returncode, out, err)

def passed(cp):
    """Positive evidence that go test ran and passed: exit 0 and an `ok` line."""
    return cp.returncode == 0 and re.search(r"^ok\s", cp.stdout, re.M) is not None

def no_verdict(cp):
    # Sin un `ok` ni una prueba fallida con nombre (p. ej. el sistema mató a go test por
    # falta de memoria y no dejó salida) no se sabe si la mutación se vio: nunca es `undetected`.
    tail = (cp.stderr.strip().splitlines() or cp.stdout.strip().splitlines() or ["no output"])[-1]
    return "go test exited %d without a verdict: %s" % (cp.returncode, tail[:120])

def gotimeout():
    # El plazo del propio go test (si no, vale 10 min y su pánico se confunde con un fallo).
    return "-timeout=%ds" % TIMEOUT

def go_timed_out(out):
    # El pánico del plazo, o el SIGQUIT con que go test mata a un binario que no responde
    # (p. ej. dormido en un init, antes de que arranque el cronómetro de las pruebas).
    return "panic: test timed out" in out or "SIGQUIT: quit" in out

def timed_out(secs):
    # Un plazo vencido no dice nada de la mutación: una prueba correcta pero lenta (máquina
    # cargada) también lo vence. Por eso no cuenta como detección: queda sin resolver.
    return {"status": "timeout", "detail": "go test exceeded the %d s limit; the verdict is unknown (rerun with a longer MUTATION_TIMEOUT or less load)" % TIMEOUT, "secs": secs}

def load_hints():
    # Los oráculos que detectaron cada mutación la última vez (último reporte y caché):
    # se corren primero, con -failfast; solo si ninguno falla corre todo.
    hints = {}
    ev = os.path.join(R, "docs", "evidence")
    reports = sorted(f for f in os.listdir(ev) if f.endswith("-mutations.md")) if os.path.isdir(ev) else []
    for report in reports[-6:]:  # los más recientes pisan a los anteriores
        for line in open(os.path.join(ev, report)):
            cols = [c.strip() for c in line.split("|")]
            if len(cols) > 4 and cols[2].startswith("detected") and cols[3] and cols[3] != "timeout":
                names = [n for n in cols[3].replace("...", "").split(",") if re.fullmatch(r"\s*Test\w+\s*", n)]
                if names:
                    hints[cols[1]] = [n.strip() for n in names]
    for n, c in load_cache().items():
        by = [x for x in c["result"].get("by", []) if re.fullmatch(r"Test\w+", x)]
        if by:
            hints[n] = by
    return hints

HINTS = {}

PARITY_RUN = "TestProjectionParity|TestComparisonRejects"

def parity_fast(dst, work, env):
    """Corre el módulo parity/ de la copia con el corpus rápido (oficiales y hand,
    sin Synthea ni generados), parando en el primer desacuerdo."""
    link = os.path.join(work, "go-searchindex")
    if not os.path.exists(link):
        os.symlink(os.path.join(os.path.dirname(R), "go-searchindex"), link)
    penv = dict(env, PARITY_CORPUS="fast", PARITY_ORACLES="2")
    start = time.time()
    try:
        cp = run_cmd(["go", "test", gotimeout(), "-failfast", "-count=1", "-run", PARITY_RUN, "./..."],
                     os.path.join(dst, "parity"), penv)
        out = cp.stdout
    except subprocess.TimeoutExpired:
        return [], TIMEOUT, "timeout"
    secs = round(time.time() - start, 1)
    if go_timed_out(out):
        return [], secs, "timeout"
    if "[build failed]" in out:
        return [], secs, "parity does not compile: " + out.strip().splitlines()[0][:150]
    if "ORACLE-PROTOCOL-FAILURE" in out:
        m = re.search(r"ORACLE-PROTOCOL-FAILURE: ([^\n]{0,120})", out)
        return [], secs, "oracle protocol failure (not a detection): " + (m.group(1) if m else "")
    by = sorted(set(re.findall(r"^--- FAIL: (\S+)", out, re.M)))
    if not by and not passed(cp):
        return [], secs, no_verdict(cp)
    return by, secs, None

def run_oracle_mutation(name, dst, work, env, pk):
    """Mutación de scripts/projection_oracle.py en una copia: la ve el --self-test
    (barato) o, si no, la comparación exacta del módulo parity/. Solo cuenta como
    detección una falla identificable del --self-test (la línea `FAILED n` en su
    salida con código 1); un oráculo que no compila o no arranca es un error de la
    mutación, no una detección (code review o1, hallazgo 4)."""
    start = time.time()
    script = os.path.join("scripts", "projection_oracle.py")
    pc = run_cmd(["python3", "-I", "-m", "py_compile", script], dst, env, 300)
    if pc.returncode != 0:
        return {"status": "error", "detail": "the mutated oracle does not compile: " + (pc.stderr.strip().splitlines() or ["?"])[-1][:150]}
    st = run_cmd(["python3", "-I", script, "--self-test", "--packages", pk], dst, env)
    secs = round(time.time() - start, 1)
    if st.returncode == 0:
        pass
    elif st.returncode == 1 and re.search(r"^FAILED \d+$", st.stdout, re.M) and re.search(r"^FAIL ", st.stderr, re.M):
        return {"status": "detected", "by": ["--self-test"], "secs": secs}
    else:
        tail = (st.stderr.strip().splitlines() or st.stdout.strip().splitlines() or ["?"])[-1]
        return {"status": "error", "detail": "the mutated oracle failed without a self-test assertion: " + tail[:150]}
    pby, psecs, perr = parity_fast(dst, work, env)
    if perr == "timeout":
        return timed_out(round(secs + psecs, 1))
    if perr:
        return {"status": "error", "detail": perr}
    if pby:
        return {"status": "detected", "by": pby, "secs": round(secs + psecs, 1)}
    return {"status": "undetected", "secs": round(secs + psecs, 1)}

def harness_self_check(tmp_root):
    """Un oráculo roto de sintaxis debe dar status error, nunca detected."""
    # Sin salida útil (go test muerto por el sistema, sin `ok`) no hay veredicto: nunca `undetected`.
    cp = lambda rc, out: subprocess.CompletedProcess([], rc, out, "")
    if passed(cp(-9, "")) or passed(cp(1, "ok  \tpkg\t1s\n")) or passed(cp(0, "?   \tpkg\t[no test files]\n")) or not passed(cp(0, "ok  \tpkg\t1s\n")):
        sys.exit("harness self-check failed: the pass verdict needs exit 0 and an ok line")
    work = tempfile.mkdtemp(prefix="mut-check-", dir=tmp_root)
    try:
        r = run_mutation("O-selfcheck-syntax", [("scripts/projection_oracle.py", "import argparse", "import (")], tmp_root)
        if r["status"] != "error":
            sys.exit("harness self-check failed: a syntax-broken oracle was reported as %r" % r["status"])
        # Compila y pasa el --self-test, pero se cae en el modo interactivo (code review o2, hallazgo 2).
        r = run_mutation("O-selfcheck-interactive", [("scripts/projection_oracle.py", "proj = load_projector(a.lock, a.packages, counts)", "proj = load_projector(a.lcok, a.packages, counts)")], tmp_root)
        if r["status"] != "error":
            sys.exit("harness self-check failed: an oracle that only crashes in interactive mode was reported as %r" % r["status"])
        # Code review o3: una respuesta que no es un sobre válido (`{}`) y un oráculo que
        # contesta `error` a toda entrada (run_line con proj=None) no son detecciones.
        anchor = "out.write(run_line(proj, line) + \"\\n\")"
        for nm, repl in (("envelope", "out.write(\"{}\\n\")"), ("error-reply", "out.write(run_line(None, line) + \"\\n\")")):
            r = run_mutation("O-selfcheck-" + nm, [("scripts/projection_oracle.py", anchor, repl)], tmp_root)
            if r["status"] != "error":
                sys.exit("harness self-check failed: an oracle with a %s reply was reported as %r" % (nm, r["status"]))
        # Una mutación correcta pero lenta (solo duerme) vence el plazo: debe dar
        # timeout, nunca detected (el plazo se acorta solo para esta comprobación).
        global TIMEOUT, GRACE
        saved, TIMEOUT, GRACE = (TIMEOUT, GRACE), 5, 3
        try:
            r = run_mutation("S-selfcheck-slow-but-correct", [("fhirnames.go", "package fhirpkg\n", "package fhirpkg\n\nimport \"time\"\n\nfunc init() { time.Sleep(time.Minute) }\n")], tmp_root)
        finally:
            TIMEOUT, GRACE = saved
        if r["status"] != "timeout":
            sys.exit("harness self-check failed: a slow but correct run was reported as %r" % r["status"])
    finally:
        shutil.rmtree(work, ignore_errors=True)

def log_output(name, cp):
    # MUTATION_LOG=<dir> guarda la salida completa de cada `go test` para diagnosticar.
    d = os.environ.get("MUTATION_LOG")
    if d:
        os.makedirs(d, exist_ok=True)
        with open(os.path.join(d, name + ".log"), "w") as f:
            f.write("exit %d\n--- stdout\n%s\n--- stderr\n%s\n" % (cp.returncode, cp.stdout, cp.stderr))

def run_mutation(name, pairs, tmp_root):
    work = tempfile.mkdtemp(prefix="mut-", dir=tmp_root)
    try:
        dst = os.path.join(work, "repo")
        shutil.copytree(R, dst, ignore=shutil.ignore_patterns(".git", ".cache", "__pycache__", "docs"))
        for f, old, new in pairs:
            p = os.path.join(dst, f)
            s = open(p).read()
            if s.count(old) != 1:
                return {"status": "error", "detail": "%s: the text appears %d times, want 1: %r" % (f, s.count(old), old[:70])}
            open(p, "w").write(s.replace(old, new))
        pk = os.path.join(R, ".cache", "packages")
        env = dict(os.environ, FHIRPKG_PACKAGES=pk, EXAMPLES_PACKAGES=pk)
        cmd, cwd = ["go", "test", gotimeout(), "-vet=off", "-failfast", "-count=1", "./..."], dst
        if name.startswith("P-"):
            # Solo los oráculos de parity/ (otro módulo, con replace a ../../go-searchindex).
            os.symlink(os.path.join(os.path.dirname(R), "go-searchindex"), os.path.join(work, "go-searchindex"))
            cmd = ["go", "test", gotimeout(), "-short", "-count=1", "-run", "TestParityWithModels|TestSearchIndexDifferential|TestFHIRPathAnalyzeDifferential|TestKnownLoss|TestNormalizerParity|TestPathNameAgreesWithTheLibrary|TestProjectionParity|TestComparisonRejects", "./..."]
            cwd = os.path.join(dst, "parity")
        if name.startswith("O-"):
            try:
                return run_oracle_mutation(name, dst, work, env, pk)
            except subprocess.TimeoutExpired:
                return timed_out(TIMEOUT)
        start = time.time()
        hint = HINTS.get(name)
        if hint and name[:2] not in ("P-", "O-"):
            try:
                hout = run_cmd(["go", "test", gotimeout(), "-vet=off", "-failfast", "-count=1", "-run", "^(" + "|".join(hint) + ")$", "./..."],
                               cwd, env).stdout
            except subprocess.TimeoutExpired:
                hout = ""
            hby = sorted(set(re.findall(r"^--- FAIL: (\S+)", hout, re.M)))
            if hby and not name.startswith("PR-"):
                return {"status": "detected", "by": hby, "secs": round(time.time() - start, 1)}
        try:
            cp = run_cmd(cmd, cwd, env)
            out = cp.stdout
            log_output(name, cp)
            if go_timed_out(out):
                return timed_out(round(time.time() - start, 1))
        except subprocess.TimeoutExpired:
            return timed_out(TIMEOUT)
        secs = round(time.time() - start, 1)
        if "[build failed]" in out or "\n# " in "\n" + out and "cannot" in out and "--- FAIL" not in out:
            return {"status": "error", "detail": "does not compile: " + out.strip().splitlines()[0][:150]}
        by = sorted(set(re.findall(r"^--- FAIL: (\S+)", out, re.M)))
        if not by and not passed(cp):
            return {"status": "error", "detail": no_verdict(cp)}
        if by and not (name.startswith("PR-") and os.environ.get("MUTATION_PARITY_ALSO") == "1"):
            return {"status": "detected", "by": by, "secs": secs}
        if name.startswith("PR-"):
            # Plan 005 §13.4: lo que no ve el módulo raíz (o todo, con MUTATION_PARITY_ALSO=1)
            # lo debe ver la comparación exacta con el oráculo, sobre el corpus rápido.
            pby, psecs, perr = parity_fast(dst, work, env)
            if perr == "timeout":
                return timed_out(round(secs + psecs, 1))
            if perr:
                return {"status": "error", "detail": perr}
            if pby or by:
                return {"status": "detected", "by": sorted(set(by + pby)), "secs": secs, "parity_secs": psecs, "parity_sees": bool(pby)}
            return {"status": "undetected", "secs": secs, "parity_secs": psecs}
        if by:
            return {"status": "detected", "by": by, "secs": secs}
        if re.search(r"^FAIL", out, re.M):
            return {"status": "error", "detail": "FAIL without a test name: " + out.strip().splitlines()[-1][:150]}
        return {"status": "undetected", "secs": secs}
    finally:
        shutil.rmtree(work, ignore_errors=True)

def main():
    # Las copias del repo se crean en MUTATION_TMPDIR, o en TMPDIR, o en el directorio
    # temporal del sistema (/var/folders en macOS): `TMPDIR=/Volumes/dev/tmp make mutations`.
    tmp_root = os.environ.get("MUTATION_TMPDIR") or os.environ.get("TMPDIR") or tempfile.gettempdir()
    print("mutation copies under", tmp_root, flush=True)
    harness_self_check(tmp_root)
    if "--self-check" in sys.argv:
        print("harness self-check: ok")
        return
    prefixes = sys.argv[1:]
    HINTS.update(load_hints())
    names = [n for n in muts if not prefixes or any(n.startswith(p) for p in prefixes)]
    if not names:
        sys.exit("no mutation matches")
    workers = int(os.environ.get("MUTATION_WORKERS", "3"))
    fresh = os.environ.get("MUTATION_FRESH") == "1"
    base = tree_hash()
    cache = {} if fresh else load_cache()
    keys = {n: sha(base, json.dumps(muts[n]), subprocess.run(["go", "version"], capture_output=True, text=True).stdout) for n in names}
    results = {}
    todo = []
    for n in names:
        c = cache.get(n)
        if c and c["key"] == keys[n] and c["result"]["status"] == "detected":
            results[n] = dict(c["result"], cached=True)
        else:
            todo.append(n)
    t0 = time.time()
    with concurrent.futures.ThreadPoolExecutor(max_workers=workers) as ex:
        futs = {ex.submit(run_mutation, n, muts[n], tmp_root): n for n in todo}
        for f in concurrent.futures.as_completed(futs):
            n = futs[f]
            results[n] = f.result()
            print("%-48s %s" % (n, results[n]["status"]), flush=True)
    entries = load_cache() if not fresh else {}
    entries.update({n: {"key": keys[n], "result": results[n]} for n in names if results[n]["status"] == "detected"})
    save_cache(entries)

    stamp = datetime.datetime.now().strftime("%Y-%m-%d-%H%M")
    os.makedirs(os.path.join(R, "docs", "evidence"), exist_ok=True)
    path = os.path.join(R, "docs", "evidence", stamp + "-mutations.md")
    bad = [n for n in names if results[n]["status"] != "detected"]
    with open(path, "w") as f:
        f.write("# Mutations %s\n\nGenerated by `make mutations` with %s; %d mutations, %d workers, %d s (%d reused from the cache).\n\n" % (
            stamp, subprocess.run(["go", "env", "GOVERSION"], capture_output=True, text=True).stdout.strip(), len(names), workers, round(time.time() - t0), sum(1 for n in names if results[n].get("cached"))))
        f.write("| Mutation | Result | Detected by | s |\n|---|---|---|---|\n")
        for n in names:
            r = results[n]
            by = ", ".join(r.get("by", [])[:4]) + (" ..." if len(r.get("by", [])) > 4 else "")
            ps = ("; parity %s s%s" % (r["parity_secs"], "" if r.get("parity_sees", True) else ", parity does not see it")) if "parity_secs" in r else ""
            f.write("| %s | %s%s | %s | %s%s |\n" % (n, r["status"], " (cached)" if r.get("cached") else "", by or r.get("detail", ""), r.get("secs", ""), ps))
        counts = {}
        for n in names:
            counts[results[n]["status"]] = counts.get(results[n]["status"], 0) + 1
        f.write("\nBy status: %s.\n" % ", ".join("%s %d" % (k, counts[k]) for k in sorted(counts)))
        f.write("\n%s\n" % ("All mutations detected." if not bad else "**Unresolved (not detected, invalid or timed out): %s**" % ", ".join(bad)))
    print(path)
    if bad:
        sys.exit("unresolved (not detected, invalid or timed out): " + ", ".join(bad))

main()
