#!/bin/sh
# Costo de Open y NewContext por escenario (plan 006, criterio 9): cada medición
# en un proceso nuevo del binario de prueba, con el RSS máximo de /usr/bin/time -l.
# Uso: scripts/cost.sh <rondas> [escenario ...]   (en la raíz del repo, o en una
# copia del commit anterior con cost_test.go y manifest_test.go copiados).
# FHIRPKG_PACKAGES, MANIFEST_LOCKS y COST_TEST (patrón de -run) los fija el llamador.
# COST_BIN es un binario de prueba ya compilado (para probar este script).
#
# Falla cerrado (plan 007, criterio 7): si el binario sale con error (un escenario
# que no construye, un test que falla) o no imprime una línea COST (el test se
# omitió o no corrió), el script sale con error y no escribe nada que parezca una
# medición.
set -eu
rounds=${1:-5}; shift || true
scenarios=${*:-"r4 r4b r5 r4-carin-bb r4-us-core-6.1.0 r4-us-core-6.1.0-lock"}
if [ -n "${COST_BIN:-}" ]; then
  bin=$COST_BIN
else
  bin=$(mktemp -d "${TMPDIR:-/tmp}/cost.XXXXXX")/fhirpkg.test
  go test -c -o "$bin" .
fi
out=$(mktemp "${TMPDIR:-/tmp}/cost-out.XXXXXX")
trap 'rm -f "$out"' EXIT
for sc in $scenarios; do
  i=0
  while [ "$i" -lt "$rounds" ]; do
    if ! COST_SCENARIO=$sc /usr/bin/time -l "$bin" -test.run "${COST_TEST:-^TestCostScenario$}" -test.count=1 >"$out" 2>&1; then
      cat "$out" >&2
      echo "cost.sh: the measurement of $sc failed (exit status of the test binary)" >&2
      exit 1
    fi
    if ! grep -q '^COST ' "$out"; then
      cat "$out" >&2
      echo "cost.sh: the measurement of $sc printed no COST line (the test was skipped or did not run)" >&2
      exit 1
    fi
    awk -v sc="$sc" '/^COST /{line=$0} /maximum resident set size/{rss=$1} END{print line, "rss_kb=" int(rss/1024)}' "$out"
    i=$((i+1))
  done
done
