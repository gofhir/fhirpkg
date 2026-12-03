#!/usr/bin/env python3
"""Oráculo independiente de Model.Binding (plan 006, criterio 6).

Lee el package del núcleo (package.tgz) directamente, sin pasar por fhirpkg, y
escribe el binding que la especificación da a cada camino de cada tipo.
TestRealBindingOracle compara esta salida, exacta y en los dos sentidos, con
Model.Binding.

Uso: python3 -I scripts/binding_oracle.py <núcleo.tgz>   (escribe a stdout)

Salida: una línea por camino con binding, separada por tabuladores:
  bind    <camino>  <strength>  <valueSet>   el binding propio del snapshot
  expand  <camino>  <strength>  <valueSet>   el de un camino que el contentReference
                                             de un elemento extiende (hasta 3 niveles)
  valueSet vacío si el binding no lo trae

Reglas, de la especificación (elementdefinition.html y structuredefinition.html):
- un StructureDefinition define un tipo si no es logical, tiene snapshot y es una
  especialización o una raíz (sin derivation ni baseDefinition); un perfil
  (derivation constraint) no cuenta;
- un elemento cuyo id lleva «:» es una rebanada y no cuenta;
- el camino es el del snapshot, con «[x]» en un elemento de varios tipos: la
  variante y el nombre sin sufijo no tienen binding;
- binding.strength y binding.valueSet se devuelven tal como vienen, con |versión;
- contentReference («#ruta», o «url#ruta» de este mismo StructureDefinition): el
  destino aporta «all the rules ... including ... bindings», así que el elemento
  toma el binding del destino y cada descendiente del elemento toma el del
  descendiente del destino. El oráculo lo expande por sustitución textual del
  prefijo (destino -> elemento) y, si el resultado vuelve a empezar por el
  destino, otra vez, hasta 3 niveles (Questionnaire.item.item.item.type);
- eld-5: un elemento con contentReference no puede tener binding propio (el
  oráculo lo comprueba y falla).
"""
import json
import sys
import tarfile

MAX_DEPTH = 3


def load(path):
    sds = []
    with tarfile.open(path, "r:gz") as tf:
        for m in tf:
            name = m.name
            if not m.isfile() or not name.startswith("package/StructureDefinition-"):
                continue
            if "/" in name[len("package/"):] or not name.endswith(".json"):
                continue
            sd = json.load(tf.extractfile(m))
            if sd.get("resourceType") == "StructureDefinition":
                sds.append(sd)
    return sds


def defines_type(sd):
    if sd.get("kind") == "logical" or "snapshot" not in sd:
        return False
    deriv = sd.get("derivation", "")
    return deriv == "specialization" or (deriv == "" and "baseDefinition" not in sd)


def bindings_of(sd):
    """Devuelve los binding propios y los expandidos por sustitución textual."""
    own = {}
    refs = {}
    for e in sd["snapshot"]["element"]:
        if ":" in e["id"]:
            continue
        cr = e.get("contentReference")
        b = e.get("binding")
        if cr:
            if b:
                sys.exit("oracle: eld-5: %s has a contentReference and a binding" % e["path"])
            refs[e["path"]] = cr.split("#", 1)[1]
        if b:
            own[e["path"]] = (b["strength"], b.get("valueSet", ""))
    expanded = {}
    for frm, to in refs.items():
        # Sustitución textual: el prefijo del destino se cambia por el del
        # elemento. Si el resultado vuelve a empezar por el destino (el elemento
        # cuelga del destino: contentReference recursivo), se repite, hasta 3
        # niveles de profundidad.
        frontier = dict(own)
        for _ in range(MAX_DEPTH):
            nxt = {}
            for p, b in frontier.items():
                if p == to or p.startswith(to + "."):
                    nxt[frm + p[len(to):]] = b
            expanded.update(nxt)
            frontier = nxt
    return own, expanded


def main(path):
    lines = []
    for sd in load(path):
        if not defines_type(sd):
            continue
        own, expanded = bindings_of(sd)
        for p, (strength, vs) in own.items():
            lines.append("bind\t%s\t%s\t%s" % (p, strength, vs))
        for p, (strength, vs) in expanded.items():
            lines.append("expand\t%s\t%s\t%s" % (p, strength, vs))
    print("\n".join(sorted(lines)))


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    main(sys.argv[1])
