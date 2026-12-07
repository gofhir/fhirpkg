#!/usr/bin/env python3
"""Oráculo independiente de la precedencia de SearchParameter (plan 006, criterio 4).

No usa fhirpkg ni searchindex: lee los .tgz de los packages FHIR y calcula, desde
la regla escrita en la ADR-003 §2 y en el plan 006 §2 (P1 y P3):

  - la herencia de los tipos de recurso por identidad canónica: la baseDefinition
    de cada StructureDefinition se resuelve al StructureDefinition de esa URL (con
    la cascada mínima de canónicos), no por el sufijo de la URL;
  - la equivalencia de candidatos (plan 007, ADR-003 §1), escrita desde
    narrative.html y domainresource.html: dos candidatos del mismo canónico son
    equivalentes si sus JSON son iguales (el orden de las claves no cuenta; el de
    los arrays, sí), o si lo son sin el elemento text de la raíz y en cada uno
    ese text está ausente o es una narrativa con status generated que solo lleva
    status y div (y solo para los tipos cuyo snapshot en el núcleo declara
    Tipo.text). Los equivalentes forman una clase que pasa por la cascada con la
    procedencia de todos sus miembros (es copia solo si todos lo son), y el
    representante se elige después: el miembro del núcleo, si está; si no, uno
    que no sea copia; si no, el primero en el orden del lock (el de los argumentos) y por archivo;
  - la cascada mínima de canónicos para una URL repetida: serie FHIR, estado,
    publicador, versión (SemVer estricto o fecha) y lastUpdated (ADR-003 §1);
  - la unidad (tipo concreto, code): candidatas, selección, no experimental,
    nivel más cercano, núcleo y sin resolver;
  - el bloqueo por un canónico sin resolver, y la selección contra él;
  - la validez de cada selección, con su contradicción y su ambigüedad.

Uso:
  python3 -I scripts/oracle_conflicts.py --fhir-version V --core NAME#VERSION \\
      [--select selecciones.json] [--canonicals] paquete.tgz...

Los packages se pasan en cualquier orden; --core es el núcleo del conjunto
(NAME#VERSION) y --fhir-version su versión FHIR. --select es un JSON con una lista
de {"Type", "URL", "Source"}. --canonicals lee todos los tipos de recurso (no solo
SearchParameter y StructureDefinition) y agrega "canonicals": cada canónico con más
de un candidato, con su ganador (package|archivo del representante) y el paso.

Salida (JSON): {"manifest": [[tipo, code, url, versión]...], "conflicts": [...],
"selections": [...], "canonicals": [...]}. El manifiesto va por tipo, y dentro del tipo por nivel del
ganador y code; los conflictos, por tipo concreto y code.
"""
import json
import os
import re
import sys
import tarfile
from datetime import datetime, timezone
from urllib.parse import urlparse

ACTIVE, DRAFT, RETIRED = "active", "draft", "retired"


def read_package(path):
    """El manifiesto y los recursos de primer nivel con resourceType y url."""
    with tarfile.open(path) as t:
        manifest = None
        resources = []
        for m in t.getmembers():
            if not m.isfile() or os.path.dirname(m.name) != "package" or not m.name.endswith(".json"):
                continue
            base = os.path.basename(m.name)
            raw = t.extractfile(m).read()
            try:
                d = json.loads(raw)
            except ValueError:
                continue
            if base == "package.json":
                manifest = d
            elif isinstance(d, dict) and d.get("resourceType") and d.get("url"):
                # Solo se guardan los bytes: el recurso se lee de nuevo si compite.
                resources.append((base, d["resourceType"], d["url"], raw))
    pid = "%s#%s" % (manifest["name"], manifest["version"])
    return {"id": pid, "manifest": manifest, "resources": resources}


def series(v):
    m = re.match(r"^(\d+)\.(\d+)\.(\d+)", v or "")
    return "%s.%s" % (m.group(1), m.group(2)) if m else None


def host(url):
    try:
        return (urlparse(url).netloc or "").lower()
    except ValueError:
        return ""


SEMVER = re.compile(r"^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$")


def semver_key(v):
    """Clave de orden de SemVer 2.0.0 (§11), o None si no lo es."""
    m = SEMVER.match(v or "")
    if not m:
        return None
    core = tuple(int(m.group(i)) for i in (1, 2, 3))
    pre = m.group(4)
    if pre is None:
        return (core, 1, ())
    ids = []
    for p in pre.split("."):
        if p.isdigit():
            if len(p) > 1 and p[0] == "0":
                return None
            ids.append((0, int(p), ""))
        else:
            ids.append((1, 0, p))
    return (core, 0, tuple(ids))


def fhir_date_key(v):
    m = re.match(r"^(\d{4})(?:-(\d{2})(?:-(\d{2}))?)?$", v or "")
    return tuple(int(x) if x else 0 for x in m.groups()) if m else None


class Num:
    """Un número JSON con su texto: 1.0 y 1.00 son decimales distintos (json.html)."""

    def __init__(self, text):
        self.text = text

    def __eq__(self, other):
        return isinstance(other, Num) and self.text == other.text

    def __hash__(self):
        return hash(("num", self.text))


def load_exact(raw):
    return json.loads(raw, parse_float=Num, parse_int=Num)


def doc_of(c):
    if "doc" not in c:
        c["doc"] = load_exact(c["raw"])
    return c["doc"]


def freeze(v):
    """El valor JSON como algo comparable: las claves de un objeto sin orden, los
    elementos de un array en su orden."""
    if isinstance(v, dict):
        return ("o", frozenset((k, freeze(x)) for k, x in v.items()))
    if isinstance(v, list):
        return ("a", tuple(freeze(x) for x in v))
    if isinstance(v, bool):
        return ("b", v)
    return ("v", v)


def narrative_adds_nothing(d):
    """narrative.html: una narrativa `generated` es una vista del resto del recurso.
    Con extensions, additional o empty puede declarar algo más, y Narrative.id y
    Narrative.extension (Element) pueden llevar información propia: solo vale un
    text ausente o con status generated y nada más que status y div."""
    if "text" not in d:
        return True
    t = d["text"]
    return isinstance(t, dict) and set(t) <= {"status", "div"} and t.get("status") == "generated"


def text_types_of(groups, core_id):
    """Los tipos cuyo snapshot en el núcleo declara Tipo.text (DomainResource.text):
    un Bundle, un Binary o un Parameters no lo tienen."""
    out = set()
    for (rt, _url), cands in groups.items():
        if rt != "StructureDefinition":
            continue
        for c in cands:
            if c["pkg"] != core_id:
                continue
            d = doc_of(c)
            if d.get("derivation") == "constraint" or not d.get("type"):
                continue
            want = d["type"] + ".text"
            if any(e.get("path") == want for e in (d.get("snapshot") or {}).get("element", [])):
                out.add(d["type"])
    return out


def classes_of(rt, cands, text_types):
    """Agrupa los candidatos en clases de equivalencia, en el orden de su primer
    miembro."""
    out = {}
    order = []
    for c in cands:
        d = doc_of(c)
        if rt in text_types and narrative_adds_nothing(d):
            key = ("stripped", freeze({k: v for k, v in d.items() if k != "text"}))
        else:
            key = ("whole", freeze(d))
        if key not in out:
            out[key] = []
            order.append(key)
        out[key].append(c)
    return [out[k] for k in order]


def representative(members, core_id):
    def rank(c):
        return 0 if c["pkg"] == core_id else (1 if not c["copy"] else 2)
    # Desempata por la posición del package en el orden del lock (el de los
    # argumentos de la línea de comandos) y después por archivo.
    return min(members, key=lambda c: (rank(c), c["pos"], c["file"]))


def cascade(rt, cands, core_series, core_id, text_types):
    """Elige entre las definiciones de un canónico: (ganador, paso). El ganador es
    None si queda sin resolver."""
    if len(cands) == 1:
        return cands[0], "single"
    classes = classes_of(rt, cands, text_types)
    # Cada clase pasa como un candidato: es copia solo si todos lo son.
    heads = []
    for members in classes:
        h = dict(members[0])
        h["copy"] = all(m["copy"] for m in members)
        h["members"] = members
        heads.append(h)

    def win(h):
        return representative(h["members"], core_id)

    cur = heads
    if len(cur) == 1:
        return win(cur[0]), "merged-class"
    # Serie: pierde quien declara otra serie FHIR y no la del núcleo.
    def other_series(c):
        vs = doc_of(c).get("fhirVersion")
        vs = [vs] if isinstance(vs, str) else (vs or [])
        declared = False
        for v in vs:
            s = series(v)
            if s is None:
                continue
            if s == core_series:
                return False
            declared = True
        return declared
    keep = [c for c in cur if not other_series(c)]
    cur = keep or cur
    if len(cur) == 1:
        return win(cur[0]), "series"
    # Estado: active > draft > desconocido > retired.
    def rank(c):
        s = doc_of(c).get("status")
        return {ACTIVE: 3, DRAFT: 2, RETIRED: 0}.get(s, 1)
    best = max(rank(c) for c in cur)
    cur = [c for c in cur if rank(c) == best]
    if len(cur) == 1:
        return win(cur[0]), "publication-status"
    # Publicador: pierden las copias (el package publica bajo otro host).
    keep = [c for c in cur if not c["copy"]]
    cur = keep or cur
    if len(cur) == 1:
        return win(cur[0]), "publisher"
    # Versión: solo si ninguna es una expresión y todas son SemVer o fechas.
    if not any(("versionAlgorithmString" in doc_of(c)) for c in cur):
        for keyf in (semver_key, fhir_date_key):
            keys = [keyf(c["res_version"]) for c in cur]
            if all(k is not None for k in keys):
                top = max(keys)
                cur = [c for c, k in zip(cur, keys) if k == top]
                break
    if len(cur) == 1:
        return win(cur[0]), "version-order"
    # lastUpdated: solo si todos se leen.
    stamps = []
    for c in cur:
        s = (doc_of(c).get("meta") or {}).get("lastUpdated")
        m = re.match(r"^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(\.\d+)?(Z|[+-]\d\d:\d\d)$", s or "")
        if not m:
            stamps = None
            break
        try:
            dt = datetime.fromisoformat(s.replace("Z", "+00:00"))
        except ValueError:
            stamps = None
            break
        stamps.append(dt.astimezone(timezone.utc))
    if stamps:
        top = max(stamps)
        cur = [c for c, s in zip(cur, stamps) if s == top]
    if len(cur) == 1:
        return win(cur[0]), "last-updated"
    return None, "unresolved"


def parse_canonical(s):
    """(url, version) de «url|versión», o None si no es una url con versión opcional."""
    if not s or "#" in s or s.count("|") > 1 or s.startswith("|"):
        return None
    url, _, version = s.partition("|")
    if "|" in s and not version:
        return None
    if re.search(r"\s", s):
        return None
    return url, version


def main(argv):
    fhir_version = core_id = None
    select_file = None
    canonicals = False
    paths = []
    i = 0
    while i < len(argv):
        if argv[i] == "--fhir-version":
            fhir_version = argv[i + 1]
            i += 2
        elif argv[i] == "--core":
            core_id = argv[i + 1]
            i += 2
        elif argv[i] == "--select":
            select_file = argv[i + 1]
            i += 2
        elif argv[i] == "--canonicals":
            canonicals = True
            i += 1
        else:
            paths.append(argv[i])
            i += 1
    if not (fhir_version and core_id and paths):
        sys.exit(__doc__)
    core_series = series(fhir_version)
    sels = json.load(open(select_file)) if select_file else []

    # Candidatos por (resourceType, url), en el orden (package, archivo).
    groups = {}
    pkgs = [read_package(x) for x in paths]
    pos = {p["id"]: i for i, p in enumerate(pkgs)}
    for p in sorted(pkgs, key=lambda p: p["id"]):
        canonical = p["manifest"].get("canonical", "")
        for fname, rtype, url, raw in sorted(p["resources"], key=lambda r: r[0]):
            if not canonicals and rtype not in ("SearchParameter", "StructureDefinition"):
                continue
            c = {"pkg": p["id"], "pos": pos[p["id"]], "file": fname, "raw": raw, "url": url,
                 "copy": bool(host(canonical)) and bool(host(url)) and host(canonical) != host(url)}
            groups.setdefault((rtype, url), []).append(c)
    # Solo se leen los recursos que compiten, los SearchParameter y los
    # StructureDefinition; el resto de los singletons no hace falta.
    for (rt, _url), cands in groups.items():
        if len(cands) > 1 or rt in ("SearchParameter", "StructureDefinition"):
            for c in cands:
                c["res_version"] = doc_of(c).get("version", "")
    text_types = text_types_of(groups, core_id)
    winner, step_of = {}, {}
    for k, v in groups.items():
        winner[k], step_of[k] = cascade(k[0], v, core_series, core_id, text_types) if len(v) > 1 else (v[0], "single")

    def exact(rt, canonical):
        """Resolución del canónico: ('ok', c) o ('notfound'|'unresolved'|'ambiguous', None)."""
        pc = parse_canonical(canonical)
        if pc is None:
            return "invalid", None
        url, version = pc
        cands = groups.get((rt, url))
        if not cands:
            return "notfound", None
        if version:
            same = [c for c in cands if c["res_version"] == version]
            if not same:
                return "notfound", None
            # Los equivalentes son una definición: una sola clase con esa versión resuelve.
            classes = classes_of(rt, same, text_types)
            return ("ok", representative(classes[0], core_id)) if len(classes) == 1 else ("ambiguous", None)
        w = winner[(rt, url)]
        return ("ok", w) if w else ("unresolved", None)

    # Tipos de recurso y su herencia por identidad canónica.
    types = {}
    for (rt, url), cands in groups.items():
        if rt != "StructureDefinition":
            continue
        w = winner[(rt, url)]
        for c in ([w] if w else cands):
            d = c["doc"]
            if d.get("kind") == "resource" and d.get("derivation") != "constraint" and d.get("type"):
                if w is None:
                    sys.exit("oracle: the definition of the resource type %s is unresolved" % d["type"])
                if d["type"] in types:
                    sys.exit("oracle: resource type %s is defined twice" % d["type"])
                types[d["type"]] = c
    parent = {}
    for name, c in types.items():
        bd = c["doc"].get("baseDefinition")
        if not bd:
            continue
        st, base = exact("StructureDefinition", bd)
        if st != "ok":
            sys.exit("oracle: the base definition %s of %s does not resolve (%s)" % (bd, name, st))
        d = base["doc"]
        if d.get("kind") == "resource" and d.get("derivation") != "constraint" and d.get("type"):
            parent[name] = d["type"]

    def chain(t):
        out = [t]
        while out[-1] in parent:
            if parent[out[-1]] in out:
                sys.exit("oracle: inheritance cycle")
            out.append(parent[out[-1]])
        return out

    concrete = sorted(n for n, c in types.items() if not c["doc"].get("abstract"))
    all_types = sorted(types)

    # SearchParameter resueltos y bloqueos.
    resolved = []  # candidatos ganadores con base
    pairs_blocked = {}  # (base, code) -> [c]
    for (rt, url), cands in sorted(groups.items()):
        if rt != "SearchParameter":
            continue
        w = winner[(rt, url)]
        if w is not None:
            d = w["doc"]
            if d.get("base"):
                if not d.get("code"):
                    sys.exit("oracle: search parameter %s has no code" % url)
                resolved.append(w)
            continue
        for c in cands:
            d = c["doc"]
            if not d.get("base"):
                continue
            if not d.get("code"):
                sys.exit("oracle: search parameter %s has no code" % url)
            for b in set(d["base"]):
                pairs_blocked.setdefault((b, d["code"]), []).append(c)

    def level_of(t, c):
        bases = c["doc"].get("base", [])
        ls = [i for i, x in enumerate(chain(t)) if x in bases]
        return min(ls) if ls else -1

    # Selecciones.
    results = []
    valid = []
    for idx, s in enumerate(sels):
        r = {"type": s["Type"], "url": s["URL"], "source": s.get("Source", ""), "applied": False, "diag": ""}
        results.append(r)
        st, c = exact("SearchParameter", s["URL"])
        if st != "ok":
            r["diag"] = st
        elif s["Type"] not in concrete:
            r["diag"] = "not-concrete"
        elif level_of(s["Type"], c) < 0:
            r["diag"] = "does-not-apply"
        else:
            valid.append((idx, c))
    # Dos selecciones del mismo tipo y URL con definiciones distintas: ninguna.
    contradict = set()
    for a, ca in valid:
        for b, cb in valid:
            if sels[a]["Type"] == sels[b]["Type"] and ca["url"] == cb["url"] and ca is not cb:
                contradict.add(a)
    for a in contradict:
        results[a]["diag"] = "contradictory"
    valid = [(i, c) for i, c in valid if i not in contradict]
    chosen = {}  # (tipo, code) -> {url -> c}
    for i, c in valid:
        chosen.setdefault((sels[i]["Type"], c["doc"]["code"]), {})[c["url"]] = c
    for i, c in valid:
        k = (sels[i]["Type"], c["doc"]["code"])
        if len(chosen[k]) == 1:
            results[i]["applied"] = True
        else:
            results[i]["diag"] = "same-code"
    results.sort(key=lambda r: (r["type"], r["url"], r["source"]))

    # Por cada tipo: candidatas, bloqueos y decisión.
    manifest = []
    conflicts = []
    for t in all_types:
        ch = chain(t)
        by_code = {}
        for c in resolved:
            lv = level_of(t, c)
            if lv >= 0:
                by_code.setdefault(c["doc"]["code"], []).append((c, lv))
        blockers = {}
        for (b, code), cs in pairs_blocked.items():
            if b in ch:
                for c in cs:
                    if c not in blockers.setdefault(code, []):
                        blockers[code].append(c)
        # La selección entra como candidata (puede ser otra versión del canónico).
        sel_for = {code: v for (typ, code), v in chosen.items() if typ == t}
        for code, urls in sel_for.items():
            for url, c in urls.items():
                cs = by_code.setdefault(code, [])
                if any(x is c for x, _ in cs):
                    continue
                cs[:] = [(x, lv) for x, lv in cs if x["url"] != url]
                cs.append((c, level_of(t, c)))
        winners = []
        for code in sorted(set(by_code) | set(blockers)):
            cs = by_code.get(code, [])
            bl = [b for b in blockers.get(code, []) if not any(b is x for x, _ in cs)]
            total = len(cs) + len(bl)
            win, by, record = None, None, False
            sel = sel_for.get(code)
            if sel is not None and len(sel) > 1:
                by, record = "unresolved", True
            elif sel is not None:
                (sc,) = sel.values()
                win = next((x for x in cs if x[0] is sc), None)
                if total == 1:
                    by, record = "single", False
                else:
                    by, record = "selected", True
            elif bl:
                by, record = "unresolved", True
            elif len(cs) == 1:
                win, by = cs[0], "single"
            elif len(cs) > 1:
                record = True
                cur = list(cs)
                for step in ("not-experimental", "closest-base", "core-first"):
                    if step == "not-experimental":
                        nxt = [x for x in cur if not x[0]["doc"].get("experimental", False)]
                    elif step == "closest-base":
                        near = min(lv for _, lv in cur)
                        nxt = [x for x in cur if x[1] == near]
                    else:
                        nxt = [x for x in cur if x[0]["pkg"] == core_id]
                    cur = nxt or cur
                    if len(cur) == 1:
                        win, by = cur[0], step
                        break
                else:
                    by = "unresolved"
            if win is not None:
                winners.append((win[1], code, win[0]))
            if record and t in concrete:
                cands = sorted("%s|%s|%s" % (c["pkg"], c["url"], c["file"]) for c in [x for x, _ in cs] + bl)
                conflicts.append({"type": t, "code": code, "candidates": cands,
                                  "winner": ("%s|%s|%s" % (win[0]["pkg"], win[0]["url"], win[0]["file"])) if win else "",
                                  "by": by})
        for lv, code, c in sorted(winners, key=lambda w: (w[0], w[1])):
            manifest.append([t, code, c["url"], c["res_version"]])
    conflicts.sort(key=lambda c: (c["type"], c["code"]))
    out = {"manifest": manifest, "conflicts": conflicts, "selections": results}
    if canonicals:
        out["canonicals"] = [
            {"type": rt, "url": url,
             "candidates": sorted("%s|%s" % (c["pkg"], c["file"]) for c in cands),
             "winner": ("%s|%s" % (winner[(rt, url)]["pkg"], winner[(rt, url)]["file"])) if winner[(rt, url)] else "",
             "by": step_of[(rt, url)]}
            for (rt, url), cands in sorted(groups.items()) if len(cands) > 1]
    json.dump(out, sys.stdout)


if __name__ == "__main__":
    main(sys.argv[1:])
