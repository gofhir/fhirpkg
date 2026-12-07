.PHONY: check fmt vet test ci parity lint vuln

check: fmt vet test

# Se corren con go run para que coincidan con CI sin instalar nada. Mantener las
# versiones al día con GOLANGCI_VERSION y GOVULNCHECK_VERSION de
# .github/workflows/ci.yml. Lint cubre el módulo de la raíz y parity/, que es
# otro módulo (como conformance/ en fhirpath) y necesita ../go-searchindex.
GOLANGCI_VERSION := v2.15.0
GOVULNCHECK_VERSION := v1.7.0

GOLANGCI := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)

lint:
	$(GOLANGCI) run ./...
	cd parity && $(GOLANGCI) run ./...

vuln:
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

# Lo que corre CI: check más las pruebas con los packages oficiales.
ci: check check-packages

fmt:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

# Sin red ni packages: los tests con los packages oficiales se omiten (ver
# check-packages). Los semillas de los Fuzz* corren aquí, y el Context se prueba
# con -race (es inmutable y se usa desde varias goroutines).
test:
	go test ./...
	go test -race -count=1 -run 'TestContextIsConcurrent|TestModelIsConcurrent|TestNormalizeIsConcurrent|TestProjectIsConcurrent|TestEquivalenceIsConcurrent' .

# Descarga los packages oficiales (SHA-256 fijado en scripts/packages.sha256) a
# .cache/packages y corre los tests que los usan: los locks de testdata, el
# grafo real de R4B, el núcleo R4 con fhir-version-list, y (plan 002) la cascada
# de canónicos con su dorado y la herencia de SearchParameter contra searchindex.
.PHONY: fetch check-packages
fetch:
	scripts/fetch-packages.sh

# TestRealInheritanceMatchesSearchIndex compara con ../go-searchindex y se omite si
# falta; check-packages falla en ese caso (ALLOW_NO_SEARCHINDEX=1 lo permite, p. ej.
# en un CI sin el repo hermano).
check-packages: fetch
	@if [ ! -d ../go-searchindex/definitions/data ] && [ -z "$(ALLOW_NO_SEARCHINDEX)" ]; then \
		echo "check-packages: ../go-searchindex/definitions/data is missing, so the searchindex comparison would be skipped (ALLOW_NO_SEARCHINDEX=1 to allow)"; exit 1; fi
	FHIRPKG_PACKAGES=$(CURDIR)/.cache/packages go test -count=1 -v -run 'TestReal|TestNormalize' .
	python3 -I scripts/projection_oracle.py --self-test --packages $(CURDIR)/.cache/packages
	$(MAKE) parity PARITY_BENCH=0

# Paridad del modelo de tipos (plan 003) y del normalizador (plan 004), en el módulo
# parity/ (su propio go.mod:
# gofhir/models, gofhir/fhirpath y ../go-searchindex por replace). Compara las nueve
# tablas de models con las de Context.Model(), el diferencial de searchindex.Extract
# sobre los ejemplos oficiales, el de fhirpath (is, as, type(), children(),
# Analyze) y el benchmark con los dos modelos. Falla ante una diferencia sin
# clasificar en parity/testdata/differences.json. El normalizador (Context.Normalize)
# se compara con UnmarshalResource + Marshal de models sobre los ejemplos oficiales,
# Synthea R4 (scripts/fetch-synthea.sh, SHA-256 fijado, a .cache/synthea), los
# recursos generados de ../go-searchindex (TestWriteGeneratedCorpus, a
# .cache/generated) y entradas a mano; las clases y sus cuentas están en
# parity/testdata/normalizer.json, y el benchmark contra models va en el reporte. Escribe
# docs/evidence/<fecha>-parity.md y el bloque de cifras de
# docs/issues/models-fhirpath-model-gaps.md.
PARITY_BENCH ?= 1
parity: fetch
	scripts/fetch-packages.sh $(CURDIR)/scripts/examples.sha256 >/dev/null
	scripts/fetch-synthea.sh >/dev/null
	cd ../go-searchindex && scripts/fetch-packages.sh >/dev/null && scripts/fetch-packages.sh $$PWD/scripts/hl7-packages.sha256 >/dev/null && GEN_CORPUS_OUT=$(CURDIR)/.cache/generated \
		SEARCHINDEX_PACKAGES=$$PWD/.cache/packages go test -count=1 -run '^TestWriteGeneratedCorpus$$' .
	cd parity && FHIRPKG_PACKAGES=$(CURDIR)/.cache/packages EXAMPLES_PACKAGES=$(CURDIR)/.cache/packages \
		SYNTHEA_ZIP=$(CURDIR)/.cache/synthea/synthea_sample_data_fhir_r4_nov2021.zip GEN_CORPUS=$(CURDIR)/.cache/generated \
		PARITY_BENCH=$(PARITY_BENCH) PARITY_REPORT=$(CURDIR)/docs/evidence/$$(date +%Y-%m-%d)-parity.md PARITY_ISSUE=$(CURDIR)/docs/issues/models-fhirpath-model-gaps.md \
		go test -count=1 -timeout 20m -v ./...

# Dorado de Conflicts() por versión (testdata/golden, plan 002): lo reescribe con
# los packages oficiales. Revisar siempre el diff.
.PHONY: golden
golden: fetch
	FHIRPKG_PACKAGES=$(CURDIR)/.cache/packages go test -count=1 -run '^(TestRealConflictsGolden|TestRealResourceTypesFile|TestRealModelTypesGolden|TestRealUSCoreLockBuilds)$$' . -update

# Fuzzing corto de los lectores y del canónico y las versiones (FUZZTIME por objetivo).
FUZZTIME ?= 30s
.PHONY: fuzz
fuzz:
	go test -run '^$$' -fuzz '^FuzzReadManifest$$' -fuzztime $(FUZZTIME) .
	go test -run '^$$' -fuzz '^FuzzReadTgz$$' -fuzztime $(FUZZTIME) .
	go test -run '^$$' -fuzz '^FuzzParseCanonical$$' -fuzztime $(FUZZTIME) .
	go test -run '^$$' -fuzz '^FuzzCompareVersions$$' -fuzztime $(FUZZTIME) .
	go test -run '^$$' -fuzz '^FuzzModelFromStructureDefinition$$' -fuzztime $(FUZZTIME) .
	go test -run '^$$' -fuzz '^FuzzNormalize$$' -fuzztime $(FUZZTIME) .
	go test -run '^$$' -fuzz '^FuzzScanner$$' -fuzztime $(FUZZTIME) .
	go test -run '^$$' -fuzz '^FuzzProject$$' -fuzztime $(FUZZTIME) .
	go test -run '^$$' -fuzz '^FuzzReadObject$$' -fuzztime $(FUZZTIME) .

# Reporte del grafo (plan 001, pieza F): para cada raíz candidata de
# scripts/graph-candidates.txt, el grafo, los núcleos ajenos, las versiones
# dobles y los solapes de URL. Escribe docs/evidence/<fecha>-graph.md. Con
# REGISTRY (carpeta o URL) distinto de .cache/packages usa ese registro; por
# defecto lee la caché ya descargada, sin red.
REGISTRY ?= $(CURDIR)/.cache/packages
.PHONY: graph
graph: fetch
	mkdir -p docs/evidence
	go run ./cmd/fhirpkg graph -registry $(REGISTRY) -candidates scripts/graph-candidates.txt -o docs/evidence/$$(date +%Y-%m-%d)-graph.md

# Reporte de evidencia fechado: commit, comandos, duración y RSS.
.PHONY: evidence
evidence:
	scripts/evidence.sh

# Mutaciones de los oráculos (carta §10): inyecta defectos en copias del repo y
# exige que algún test los detecte. Escribe docs/evidence/<fecha>-mutations.md.
# MUTATION_WORKERS (por defecto 3); MUTATION_FRESH=1 ignora la caché.
# Las copias del repo van a MUTATION_TMPDIR o, si no, a TMPDIR (en macOS, por defecto,
# /var/folders): `TMPDIR=/Volumes/dev/tmp make mutations`. MUTATION_TIMEOUT (900 s) es
# el plazo de cada go test; un plazo vencido da el estado `timeout`, que no cuenta como
# detección y hace fallar la corrida. MUTATION_LOG=<dir> guarda la salida de cada go test.
.PHONY: mutations
mutations:
	scripts/fetch-packages.sh >/dev/null
	python3 -I scripts/mutations.py

# Compara el grafo de cada lock con los packages que validator_cli dice cargar
# (plan 001 §4). Necesita Java y el jar de scripts/validator.sha256 en
# .cache/hl7 (scripts/fetch-hl7.sh lo descarga; VALIDATOR_JAR usa otro, con el
# mismo SHA-256). Un solo JVM a la vez. Escribe docs/evidence/<fecha>-validator-graph.md.
.PHONY: validator-graph
validator-graph:
	scripts/fetch-packages.sh >/dev/null
	scripts/fetch-hl7.sh >/dev/null
	python3 -I scripts/validator_graph.py

# Evidencia de la ADR-004 (D1 a D3): qué nombres de tipo acepta el validador de
# HL7 en `as(T)`. Necesita Java y el jar de scripts/validator.sha256; un solo JVM.
.PHONY: validator-types
validator-types:
	scripts/fetch-packages.sh >/dev/null
	scripts/fetch-hl7.sh >/dev/null
	python3 -I scripts/validator_types.py

# Validez de la proyección (plan 005 §5.3). Con Java: escribe la muestra
# determinista (TestWriteProjectionSample: la entrada y su proyección en cada modo)
# y la juzga con validator_cli (a lo sumo 2 JVM; veredictos en caché por SHA-256).
# Los veredictos quedan en testdata/projection-hl7/, y make check-packages
# los verifica sin Java (TestProjectionHL7Verdicts).
.PHONY: hl7-projection
hl7-projection:
	scripts/fetch-packages.sh >/dev/null
	scripts/fetch-packages.sh $(CURDIR)/scripts/examples.sha256 >/dev/null
	scripts/fetch-hl7.sh >/dev/null
	rm -rf .cache/projection-sample
	cd parity && FHIRPKG_PACKAGES=$(CURDIR)/.cache/packages EXAMPLES_PACKAGES=$(CURDIR)/.cache/packages \
		PROJECTION_SAMPLE_OUT=$(CURDIR)/.cache/projection-sample go test -count=1 -run '^TestWriteProjectionSample$$' .
	python3 -I scripts/validator_projection.py $(CURDIR)/.cache/projection-sample

# Oráculo HAPI (plan 005, D7), no bloqueante y fuera de make check: HAPI 8.10.0
# (hapi-fhir-structures de Maven Central, SHA-256 en scripts/hapi.sha256) proyecta los
# ejemplos oficiales con su parser y TestHAPIParity compara qué elementos conserva
# cada uno; las cuentas por clase están en parity/testdata/hapi-projection.json
# (PARITY_UPDATE=1 las reescribe). Necesita Java; una JVM por versión, de a una.
.PHONY: hapi-projection
hapi-projection:
	scripts/fetch-packages.sh >/dev/null
	scripts/fetch-packages.sh $(CURDIR)/scripts/examples.sha256 >/dev/null
	scripts/fetch-hapi.sh
	rm -rf .cache/hapi-out
	cd parity && FHIRPKG_PACKAGES=$(CURDIR)/.cache/packages EXAMPLES_PACKAGES=$(CURDIR)/.cache/packages \
		HAPI_OUT=$(CURDIR)/.cache/hapi-out go test -count=1 -run '^TestWriteHAPIJobs$$' .
	for v in R4 R4B R5; do \
		l=$$(echo $$v | tr 'A-Z' 'a-z'); cp=.cache/hapi/hapi-fhir-structures-$$l-8.10.0.jar:.cache/hl7/validator_cli.jar; \
		mkdir -p .cache/hapi-out/classes/$$v && javac -cp $$cp -d .cache/hapi-out/classes/$$v scripts/hapi/Projection.java && \
		java -Xmx2g -cp .cache/hapi-out/classes/$$v:$$cp Projection $$v .cache/hapi-out/$$v/jobs.tsv || exit 1; \
	done
	cd parity && FHIRPKG_PACKAGES=$(CURDIR)/.cache/packages EXAMPLES_PACKAGES=$(CURDIR)/.cache/packages \
		HAPI_OUT=$(CURDIR)/.cache/hapi-out go test -count=1 -run '^TestHAPIParity$$' .
