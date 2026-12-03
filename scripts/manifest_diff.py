#!/usr/bin/env python3
"""Compara dos corridas del manifiesto efectivo (plan 006, criterio 7).

Cada carpeta tiene un <escenario>.tsv por escenario, con una fila
(tipo, code, URL, versión, package) por SearchParameter de cada tipo, en el orden
de Context.SearchParameters (TestWriteEffectiveManifest y
TestWriteEffectiveManifestWithSelections las escriben). El diff de las filas es la
lista completa de cambios de ganador, de orden y de aparición o desaparición.

Uso: python3 -I scripts/manifest_diff.py ANTES DESPUES [-o reporte.md]
     python3 -I scripts/manifest_diff.py ANTES DESPUES --pair a.tsv=b.tsv ...

Sin --pair compara los archivos con el mismo nombre. Con --pair compara dos
archivos de nombre distinto (p. ej. un escenario con y sin selecciones).
"""
import argparse
import os
import sys


def rows(path):
    with open(path) as f:
        return [l.rstrip("\n") for l in f if l.strip()]


def compare(a, b):
    """Filas (tipo, code) que cambian: de qué fila a qué fila; y si cambia el orden.

    El orden se compara sobre las claves (tipo, code) presentes en las dos
    corridas, aunque otras filas cambien o aparezcan.
    """
    ka = [tuple(r.split("\t")[:2]) for r in a]
    kb = [tuple(r.split("\t")[:2]) for r in b]
    ma = {k: r.split("\t") for k, r in zip(ka, a)}
    mb = {k: r.split("\t") for k, r in zip(kb, b)}
    changes = []
    for k in sorted(set(ma) | set(mb)):
        ra, rb = ma.get(k), mb.get(k)
        if ra == rb:
            continue
        changes.append((k, ra, rb))
    common = set(ma) & set(mb)
    reordered = [k for k in ka if k in common] != [k for k in kb if k in common]
    return changes, reordered


def url_version(r):
    """La URL y la versión completas: un cambio solo de versión se ve."""
    return "%s|%s" % (r[2], r[3])


def scenarios(before, after, pairs):
    """Los escenarios a comparar; sale con error si falta alguno en una corrida."""
    if pairs:
        return [(x, y, y) for x, y in (p.split("=") for p in pairs)]
    ta = {n for n in os.listdir(before) if n.endswith(".tsv")}
    tb = {n for n in os.listdir(after) if n.endswith(".tsv")}
    if ta != tb:
        missing = ["%s (falta en la corrida DESPUES)" % n for n in sorted(ta - tb)]
        missing += ["%s (falta en la corrida ANTES)" % n for n in sorted(tb - ta)]
        sys.exit("manifest_diff: los escenarios no coinciden: " + "; ".join(missing))
    return [(n, n, n) for n in sorted(ta | tb)]


def main(argv=None):
    ap = argparse.ArgumentParser()
    ap.add_argument("before")
    ap.add_argument("after")
    ap.add_argument("--pair", nargs="*", default=[])
    ap.add_argument("-o")
    args = ap.parse_args(argv)
    out = []
    total = 0
    for x, y, label in scenarios(args.before, args.after, args.pair):
        a = rows(os.path.join(args.before, x))
        b = rows(os.path.join(args.after, y))
        changes, reordered = compare(a, b)
        total += len(changes)
        out.append("## %s\n" % (label if x == y else "%s -> %s" % (x, y)))
        out.append("%d filas antes, %d después, %d (tipo, code) cambian%s.\n" % (len(a), len(b), len(changes), "; cambia el orden de las comunes" if reordered else ""))
        if changes:
            out.append("| tipo | code | antes | después |\n| --- | --- | --- | --- |")
            for (t, c), ra, rb in changes:
                f = lambda r: "(ninguno)" if r is None else "%s `%s`" % (r[4], url_version(r))
                out.append("| %s | %s | %s | %s |" % (t, c, f(ra), f(rb)))
            out.append("")
    text = "\n".join(out)
    if args.o:
        open(args.o, "w").write(text + "\n")
    else:
        print(text)
    print("total de cambios: %d" % total, file=sys.stderr)


if __name__ == "__main__":
    main()
