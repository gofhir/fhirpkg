#!/bin/sh
# Costo de Open y NewContext por escenario (plan 006, criterio 9): cada medición
# en un proceso nuevo del binario de prueba, con el RSS máximo de /usr/bin/time -l.
# Uso: scripts/cost.sh <rondas> [escenario ...]   (en la raíz del repo, o en una
# copia del commit anterior con cost_test.go y manifest_test.go copiados).
# FHIRPKG_PACKAGES, MANIFEST_LOCKS y COST_TEST (patrón de -run) los fija el llamador.
set -eu
rounds=${1:-5}; shift || true
scenarios=${*:-"r4 r4b r5 r4-carin-bb r4-us-core-6.1.0"}
bin=$(mktemp -d "${TMPDIR:-/tmp}/cost.XXXXXX")/fhirpkg.test
go test -c -o "$bin" .
for sc in $scenarios; do
  i=0
  while [ "$i" -lt "$rounds" ]; do
    COST_SCENARIO=$sc /usr/bin/time -l "$bin" -test.run "${COST_TEST:-^TestCostScenario$}" -test.count=1 2>&1 |
      awk -v sc="$sc" '/^COST /{line=$0} /maximum resident set size/{rss=$1} END{print line, "rss_kb=" int(rss/1024)}'
    i=$((i+1))
  done
done
