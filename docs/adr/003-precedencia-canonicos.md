# ADR-003 — Precedencia de canónicos repetidos y de código repetido por tipo

**Estado:** Propuesta (el paso 0, la equivalencia, es del plan 007: aprobado el 04-12-2026). Las reglas las decidió el usuario (02-11-2026, plan 002 §3 y §8); pasa a Aceptada cuando CI corra su verificación (`NUCLEO.md` §3: el repo aún no tiene CI) y termine el code review del plan 002. **Plan:** [002](../plans/002-canonicos-y-searchparameter.md). **Dorado:** [`testdata/golden/`](../../testdata/golden/).

## Contexto

El conjunto base de cada versión (ADR-002) trae el mismo canónico en más de un package: el núcleo R4 solapa `terminology.r4` en 1.349 canónicos y `uv.extensions.r4` en 451; en R4B hay además un segundo núcleo de otra serie (excluido por D1) y su IG de extensiones. 1.231 de 4.577 versiones del núcleo R4 no son semver (`2.9`: 840, fechas: 288, vacías: 12). Hace falta una regla única y explicable para elegir, y otra para dos SearchParameter con URL distinta y el mismo `base:code` (`LINEAMIENTOS.md` §4.2: «un IG no pisa un `base:code` del núcleo»).

## Decisión

### 1. Canónico sin versión: la cascada

La clave del índice es `(resourceType, url)`: dos tipos de recurso con la misma URL no compiten (A-M3). Entre los candidatos visibles para quien pregunta, cada paso conserva a los mejores; si deja uno solo, ese gana y el paso queda registrado.

| # | Paso | Regla |
| --- | --- | --- |
| 0 | `StepEquivalent` (plan 007) | Junta en una clase a los candidatos equivalentes (abajo). La clase pasa por los pasos 1 a 5 como un solo candidato. Solo figura en el rastro si juntó alguno (`In` candidatos, `Out` clases); si queda una sola clase, ese paso decide. Su valor en el código es `"merged-class"` |
| 1 | `StepSeries` | Solo para recursos que declaran su propio `fhirVersion` (cadena o lista). Pierde quien declara series (major.minor) y ninguna es la del núcleo del lock. Sin `fhirVersion`, o con un valor que no es una versión FHIR, no se descarta. Si todos perderían, no se descarta a nadie |
| 2 | `StepStatus` | `active` 3 > `draft` 2 > desconocido 1 (`unknown`, vacío, cualquier otro valor) > `retired` 0. Decide antes que la versión: un `retired` más nuevo no le gana a un `draft` (A-M2) |
| 3 | `StepPublisher` | Es copia el candidato cuyo package declara un `canonical` (`package.json`) con un host distinto del de la URL del recurso (sin distinguir mayúsculas). Las copias pierden ante quien no lo es. Si todos o ninguno son copias, no separa. Una URL sin host (`urn:`) o un package sin `canonical` no son copias |
| 4 | `StepVersion` | Un comparador para todo el conjunto (abajo). Si ninguno aplica, no separa |
| 5 | `StepLastUpdated` | `meta.lastUpdated` como instante RFC 3339. Si alguno falta o no se lee, no separa |
| 6 | `StepUnresolved` | Quedan varios: es un `Conflict` sin ganador |

**Comparador del paso 4**, en este orden, el primero que vale para todas las versiones del conjunto:

1. Si algún candidato declara `versionAlgorithmString` (una expresión FHIRPath, que aquí no se evalúa): ninguno, el paso no separa.
2. El algoritmo declarado en `versionAlgorithmCoding.code` (R5, con `system` `http://hl7.org/fhir/version-algorithm`), si todos declaran el mismo, es `semver`, `integer`, `alpha`, `date` o `natural` y todas las versiones lo cumplen.
3. SemVer 2.0.0 estricto (los metadatos de build no cuentan), si todas lo son.
4. Fecha FHIR (`YYYY`, `YYYY-MM`, `YYYY-MM-DD`), si todas lo son; se comparan por su inicio.

Lo que declara un algoritmo que sus versiones no cumplen no se descarta: se infiere. Los empates en un paso (varias versiones iguales en el máximo) pasan juntos al siguiente.

**Equivalencia (paso 0, plan 007).** Dos candidatos del mismo tipo, URL y versión son equivalentes en uno de estos dos casos:

- **Identidad.** Sus JSON son iguales: el orden de las claves de un objeto no cuenta, el de un array sí (`json.html`), y la precisión de un decimal cuenta (`1.0` y `1.00` son distintos). **Los números se comparan por su texto, sin normalizar:** `1e0` y `1E+0` son el mismo valor pero no son equivalentes (decisión del 04-12-2026, en la línea de la regla estricta: nunca se une contenido escrito distinto, y el conflicto queda visible). Vale sea cual sea su narrativa: no hay información distinta que proteger.
- **Narrativa generada.** Sus JSON son iguales después de quitar el elemento `text` **de la raíz**, y en cada uno ese `text` está ausente o es un `Narrative` con `status` `generated` que solo lleva `status` y `div`. Fuente: `narrative.html` (igual en R4, R4B y R5): una narrativa `generated` es «entirely generated from the core elements in the content», una vista del resto del recurso que no agrega información; con `extensions`, `additional` o `empty` puede declarar algo que los datos estructurados no tienen, y `Narrative.id` y `Narrative.extension` (de `Element`) pueden llevar información propia. No se quita nada recursivamente: el `text` de un recurso `contained` y cualquier otro cuentan. Solo vale para los tipos cuyo `StructureDefinition` en el núcleo del lock declara `Tipo.text` (`DomainResource.text`): un `Bundle`, un `Binary` o un `Parameters` solo son equivalentes por identidad.

**Decisión del usuario (03-12-2026): la regla es estricta.** Un `text` con `additional`, `extensions` o `empty` no es equivalente a otro distinto, aunque lo demás sea igual, y queda como conflicto sin ganador: puede llevar información que no está en los datos. Medido en US Core 6.1.0, son 58 canónicos de terminología e `ImplementationGuide` (`testdata/golden/r4-us-core-6.1.0-unresolved.tsv`); ningún `StructureDefinition` ni `SearchParameter`.

**Clases y procedencia.** Los equivalentes forman una clase, que pasa por la cascada como un solo candidato con la procedencia de todos sus miembros. Los pasos de serie, estado, versión y `lastUpdated` leen contenido igual en toda la clase (el `text` no los toca). En el paso del publicador, una clase es copia solo si **todos** sus miembros son copias: si alguno es del publicador, la clase no lo es, igual que el candidato del publicador sin reducir. Así reducir nunca cambia el ganador frente a un tercero. El **representante** se elige después de la cascada, dentro de la clase ganadora: el miembro del núcleo del lock, si está; si no, uno que no sea copia; si no, el primero en el orden del lock (la posición del package en `Lock.Order`, no su nombre) y, dentro de un package, por archivo. `Conflict.Candidates` sigue ordenado por package y archivo. `Resolved.Package` y `Raw` son los del representante, y `Conflict.Candidates` conserva todos los originales, con `Winner` apuntando al representante.

**Resolución.** `Resolve(tipo, canónico)` sin versión devuelve el ganador decidido al construir el `Context`; sin ganador, `ErrUnresolved` con los candidatos y los pasos. `url|version` devuelve la definición con esa versión si es única entre los visibles (los equivalentes cuentan como una: una sola clase con esa versión resuelve, y varias clases dan `ErrUnresolved`). `#fragmento` devuelve el recurso contenido con ese `id`. `ResolveFrom(pkg, ...)` aplica lo mismo sobre los candidatos del cierre de dependencias de `pkg` (él mismo y sus dependencias en el lock, transitivas; las clases de equivalencia se forman **después** de filtrar la visibilidad): una IG no ve las definiciones de otra de la que no depende, y un empate global puede resolverse desde un package que ve menos candidatos.

### 2. Código repetido en un tipo de recurso (SearchParameter; plan 006)

Absorbe la ADR-009 de `searchindex`: una sola precedencia, en este repo.

**Unidad.** El par (tipo de recurso concreto, `code`). Sus candidatas son los SearchParameter de canónico resuelto con ese `code` cuya `base` esté en la cadena de herencia del tipo (`baseDefinition`); cada uno cuenta una vez, en su nivel más cercano. Los tipos abstractos no tienen conflictos propios (`AbstractResourceTypes()`); `SearchParameters(abstracto)` los resuelve, pero `Conflicts()` solo informa por tipo concreto. `Conflict.ResourceType` es el tipo y `Conflict.Key` el `code`.

**Orden de precedencia** (cada paso se aplica solo si quedan varias):

1. `StepSelected`: la selección del llamador (`WithSelection`, abajo) para esa URL y ese tipo.
2. `StepNotExperimental`: las experimentales pierden contra cualquier no experimental, en todos los niveles. Un `experimental` ausente cuenta como no experimental (R5 `meaningWhenMissing`; en R4 y R4B no hay otra lectura).
3. `StepClosestBase`: el nivel más cercano en la cadena (el tipo, después sus ancestros).
4. `StepCore`: la del núcleo del lock le gana a la de una IG.
5. `StepUnresolved`: el `code` sale de `SearchParameters(tipo)` y queda en `Conflicts()`.

Cambios de comportamiento frente a la ADR-003 anterior (por `base:code`, nivel antes que `experimental`): un `Patient-x` experimental pierde contra un `Resource-x` no experimental; R5 `CodeSystem.effective` y `ValueSet.effective` pasan a decidirse por el núcleo (`StepCore`), no a quedar sin resolver; `_text` en R4B y R5 lo gana `DomainResource-text` por nivel; `_filter` queda sin resolver en cada tipo concreto (141 en R4B, 158 en R5), no una vez por `Resource`; con IG, `us-core-observation-{patient,code,date,status}` y los seis códigos de CARIN BB sin selección los decide el núcleo.

**Canónico sin resolver** (misma URL en dos packages, sin ganador). Cada candidato aporta sus propios pares (base por `code`, sin producto cruzado) y **bloquea** todo (tipo, `code`) al que llega, también en los ancestros: no se cae a otra definición sin saberlo. Si los candidatos difieren en `base` o `code`, todos los pares de su unión quedan sin resolver y el `Trace` lo dice. Un candidato sin `base` no aporta; con `base` y sin `code` es un error.

**Selección.** `WithSelection(...Selection{Type, URL, Source})` es una opción de `NewContext`; `Context.Selections()` devuelve un `SelectionResult` por selección, en orden estable (no depende del orden de entrada). Una selección inválida **nunca** hace fallar `NewContext`: queda con `Applied` falso y un `Diagnostic`: la URL no es un canónico con versión opcional, no existe, es de un canónico sin resolver, es ambigua por versión, el tipo no es concreto, no aplica al tipo, otra selección para el mismo `code` (el código queda sin resolver), u otra versión de la misma URL para el mismo tipo (ninguna se aplica). Una selección válida de otra URL gana aunque el código esté bloqueado; la del mismo canónico sin resolver sin `|versión` no se aplica. Con `|versión` elige a ese candidato solo si la resolución exacta es única (dos definiciones equivalentes de esa versión son una). Una selección de la única candidata no es un conflicto.

### 3. Tipos de recurso y herencia

Un tipo de recurso es un `StructureDefinition` de `kind` `resource` que no es un perfil (`derivation` distinto de `constraint`). `ResourceTypes()` lista solo los concretos (`abstract` distinto de true); los abstractos cuentan para la herencia y se pueden pedir a `SearchParameters` (ronda 1, B2). Un `Coding` de `versionAlgorithmCoding` solo declara el algoritmo si su `system` es el CodeSystem `version-algorithm` (B4). Una URL usada por varios tipos visibles, sin tipo en la llamada, da `ErrAmbiguousType` (B3). La herencia sigue `baseDefinition`; la cadena termina cuando este no resuelve a un tipo de recurso. Si un `baseDefinition` no resuelve, hay un ciclo, o dos definiciones reclaman el mismo `type`, `NewContext` falla.

## Excepciones a la regla 5 (plan 002 §7)

- El orden de los pasos y de `status` no está en la especificación: es esta decisión, con sus tests.
- `SearchParameter` y `StructureDefinition` se nombran en `fhirnames.go`: son la materia del módulo y no hay otro modo de encontrarlos.
- `kind` `resource`, `derivation` `constraint`, los códigos de `PublicationStatus` y de `version-algorithm`, y los nombres de campo JSON (`jsonFieldSources`, con su fuente) también viven allí. `TestFHIRNamesOnlyInFHIRNames` (AST) falla si otro archivo nuevo trae un literal de una palabra que no esté en su lista de formato, o una etiqueta `json` sin fuente.

## Lo que gana en cada caso medido (plan 002 §8.3; dorado en `testdata/golden/`)

| Caso | Gana | Paso | Test |
| --- | --- | --- | --- |
| `_id` (por tipo) y `Condition:subject`, R4, R4B y R5 | `Resource-id` y `Condition-subject` (normativos) sobre `example` y `example-reference` (experimentales) | `not-experimental` | `TestRealMeasuredCases` |
| `_filter` en cada tipo concreto (141 en R4B, 158 en R5) | Nadie; se excluye (`Resource-filter` y `filter`, ambos del núcleo, ninguno experimental). No ocurre en R4 | `unresolved` | `TestRealMeasuredCases` |
| R5 `CodeSystem.effective` y `ValueSet.effective` | `MetadataResource-effective` (núcleo) sobre la IG (A-I1) | `core-first` | `TestRealMeasuredCases` |
| R4, los 13 SearchParameter repetidos con `uv.extensions.r4` | La IG (`active`) sobre el núcleo (`draft`) | `publication-status` | `TestRealMeasuredCases` |
| R4B `valueset-extensions-ValueSet-workflow` | `uv.extensions.r4` (`active`) sobre `uv.extensions.r4b` (`retired`) y `r4b.core` (`draft`) | `publication-status` | `TestRealMeasuredCases` |
| R4B `valueset-trusted-expansion` (una extensión) | `r4b.core` | `publication-status` | `TestRealMeasuredCases` |
| R4B, 240 canónicos | 239 a `uv.extensions.r4b` sobre `uv.extensions.r4` y 1 a `r4b.core` | `series` | `TestRealR4BSeriesStep` |
| Terminología copiada en el núcleo | Su publicador (`terminology.hl7.org` contra `hl7.org`) | `publisher` | `TestCascadePublisher` |
| IG de extensiones contra el núcleo (mismo host `hl7.org`) | El de mayor versión; el publicador no separa (A-M1) | `version-order` | `TestCascadePublisher` |
| `2.9` contra `3.0` | Nadie por versión: no son comparables | `unresolved` o `last-updated` | `TestCascadeVersion` |
| Mismo `urn:uuid` en `CapabilityStatement` y `TerminologyCapabilities` | No compiten (A-M3) | — | `TestKeyIsTypeAndURL` |

Las cuentas por paso de los tres conjuntos (R4: status 645, publicador 1.151, versión 6; R4B: serie 240, status 584, publicador 11, versión 102; R5: status 1, publicador 2, versión 1; cero sin resolver) las fija `TestRealCascadeCounts` y el dorado.

## Hallazgos de la implementación

- **La raíz de la herencia no declara `derivation` en R4 y R4B**, y en R5 hereda de `Base`, un tipo complejo. El plan decía «`kind` resource y `derivation` specialization»; la regla es «`kind` resource y no `constraint`», y la cadena termina en un `baseDefinition` que no es un tipo de recurso.
- **`hl7.fhir.r4.core` y `hl7.fhir.r4b.core` traen 10 SearchParameter sin `base` cada uno** (`codesystem-extensions-*`, `draft`, `experimental`; medido en los `.tgz`): la especificación pide `base` 1..*. No se indexan y no son error. (Los 13 SearchParameter repetidos entre el núcleo R4 y `uv.extensions.r4` son otro conjunto.) `R5` no tiene ninguno.
- `valueset-trusted-expansion` (plan §8.3) es un `StructureDefinition` (una extensión), no un SearchParameter.
- **Diferencia deliberada con `searchindex`:** para el núcleo solo, la lista de `code` por tipo es idéntica en R4, R4B y R5, salvo `_filter` en R4B y R5, que aquí se excluye por quedar sin resolver y que `searchindex` conserva con una de las dos definiciones (`TestRealInheritanceMatchesSearchIndex`).
- `Resolve` y `ResolveFrom` llevan el tipo de recurso (vacío si la URL no la usan dos tipos): el plan decía `Resolve(canónico)`, pero la clave `(resourceType, url)` (A-M3) hace ambigua una URL sin tipo.

## Verificación

- Reglas sintéticas, en R4, R4B y R5 y con cuatro variantes de orden y de URL: `TestBaseCodeRules`, `TestSingleCandidateIsNotAConflictAndLosersLeaveOnlyWhereTheyLose`, `TestConflictsAreRecordedPerConcreteType`, `TestAbstractAndConcreteResourceTypesPerVersion`, `TestUnresolvedCanonicalBlocksTheCode`, `TestUnresolvedCanonicalWithCandidatesThatDisagree`, `TestRulesDoNotDependOnOrderOrURLs`.
- Selección: `TestSelectionBeatsTheOtherRules`, `TestSelectionOfTheOnlyCandidateIsNotAConflict`, `TestSelectionDiagnostics`, `TestTwoDifferentSelectionsLeaveTheCodeUnresolved`, `TestSelectionWithAVersion`, `TestSelectionAgainstAnUnresolvedCanonical`, `TestSelectionsAreSortedAndIndependentOfInputOrder`.
- Packages reales (`make check-packages`): `TestRealCoreRules`, `TestRealR5ExtensionsEffectiveIsDecidedByTheCore`, `TestRealUSCore`, `TestRealCARINBBAndMCODE`, `TestRealPackageOrderDoesNotChangeTheRules`, y el oráculo independiente `scripts/oracle_conflicts.py` (sin fhirpkg, lee los `.tgz`) en `TestConflictsMatchIndependentOracle`.
- Dorado de `Conflicts()`: `testdata/golden/*-conflicts.tsv` (`make golden`). Con la equivalencia (plan 007) los de los tres núcleos no cambian.
- Equivalencia (plan 007), en R4, R4B y R5: `TestEquivalenceGeneratedNarrative`, `TestEquivalenceOnlyGeneratedIsEquivalentToAbsent`, `TestEquivalenceIdenticalJSONWithAnyNarrative`, `TestEquivalenceNarrativeWithIdOrExtensionIsProtected`, `TestEquivalenceOnlyStripsTheRootNarrative`, `TestEquivalenceNonDomainResourcesOnlyByIdentity`, `TestEquivalenceAnyOtherDifference`, `TestEquivalenceKeyOrderAndArrayOrder`, `TestEquivalenceTraceCountsTheClasses`; la procedencia: `TestEquivalenceKeepsTheProvenanceOfTheClass`, `TestEquivalenceRepresentativeWithoutTheCore`, `TestEquivalenceDoesNotDependOnOrder`; la resolución: `TestEquivalenceExactVersion`, `TestEquivalenceResolveFromFormsTheClassesAfterTheVisibility`, `TestEquivalenceFragment`, `TestEquivalenceVersionedSelection`; el lector sin copias: `TestReadObjectCases`, `FuzzReadObject`, `TestSameObjectsMetamorphic`.
- Equivalencia con packages reales (`make check-packages`): `TestRealUSCoreLockBuilds` (US Core 6.1.0 construye un `Context`; dorado `testdata/golden/r4-us-core-6.1.0-unresolved.tsv`: 29 `CodeSystem`, 26 `ValueSet` y 3 `ImplementationGuide`), `TestRealUSCore` sobre `testdata/r4-us-core-6.1.0.lock`, y el oráculo independiente con clases y procedencia (`scripts/oracle_conflicts.py --canonicals`) en `TestConflictsMatchIndependentOracle` y `TestEquivalenceMatchesIndependentOracle` (1.200 canónicos sintéticos).
- Manifiesto efectivo antes y después: `TestWriteEffectiveManifest` y `scripts/manifest_diff.py`.
- Con `searchindex`: `TestSearchIndexWithContextDefinitions` (`make parity`).
- Mutaciones: `make mutations`.

## Consecuencias

- `Conflicts()` informa por (tipo concreto, `code`), no por `base:code`; el dorado cambió en consecuencia.
- Un canónico sin resolver no es error de `Open` ni de `NewContext`: queda en `Conflicts()` y falla `Resolve`.
- Dos definiciones idénticas, o que solo difieren en una narrativa generada, ya no son un empate (plan 007): `hl7.fhir.r4.examples`, que repite 4.576 canónicos del núcleo, deja de impedir construir un `Context` (US Core 6.1.0).
- Cambiar una regla cambia el dorado: `make golden` y revisar el diff.
- `searchindex` adopta esta precedencia (y deja su ADR-009) con su plan 009.

## Alternativas descartadas

- **Orden de instalación como último recurso** (`server`): esconde una elección; un empate es un `Conflict`.
- **Publicador por prefijo más largo:** daba ganador al núcleo en las extensiones, que publican bajo `http://hl7.org/fhir/` aunque su `canonical` sea `http://hl7.org/fhir/extensions` (A-M1).
- **Serie aplicada a todo recurso:** le quita 178 canónicos de terminología a `r4b.core`, porque `terminology.r4` declara 4.0.1 (A-H2b).
- **Quitar todo `text`, a cualquier profundidad y con cualquier estado** (primera versión del plan 007): borraba `Narrative.id`, `Narrative.extension` y la narrativa de los `contained`, y trataba como iguales los `additional` y `extensions`, que pueden agregar información.
- **Reducir los equivalentes al del núcleo antes de la cascada:** cambiaba el ganador frente a un tercero (A del núcleo y B del publicador, equivalentes, y C distinto); por eso la clase conserva la procedencia y el representante se elige después.
- **Tratar en especial el tipo de package `fhir.examples`:** la causa no es el tipo del package, es la narrativa.
- **Parser de semver permisivo** (Masterminds): lee `2013-11` como `2013.0.0-11`.
