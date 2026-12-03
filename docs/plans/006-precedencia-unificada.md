# Plan 006 — Precedencia unificada de SearchParameter, selección y bindings

**Estado:** v3, aprobado por el usuario el 02-12-2026 (§6.4). Implementado (§6.5); falta la revisión de código.

**Por qué ahora:** el plan 009 de `gofhir/searchindex` busca que `searchindex` use `fhirpkg` en lugar de su cargador propio (D-1.1b, primer paso de la tajada 3). Su ronda adversarial (searchindex plan 009 §6.1) mostró que a `fhirpkg` le faltan cuatro cosas y que las dos ADR de precedencia no coinciden. La regla 10 prohíbe rodear esas diferencias en `searchindex`.

**Decisiones del usuario (02-12-2026):**
- **Una sola precedencia, en `fhirpkg`:** la selección del llamador, después el no experimental en todos los niveles, después el nivel más cercano y después el del núcleo. Si ninguno decide, queda sin resolver.
- Este incremento va antes que el 009 de `searchindex`.

**Fuentes:**
- `NUCLEO.md` §10, y `LINEAMIENTOS.md` §4.4 y §6 (D-1.1b).
- ADR-003 de este repo y ADR-009 de `searchindex` (`go-searchindex/docs/adr/009-colisiones-de-codigo.md`).
- R4, R4B y R5: `SearchParameter.experimental` y `CapabilityStatement.rest.resource.searchParam.definition`; `ElementDefinition.binding` (`strength` y `valueSet`).

## 1. Revisión previa

**Lo que hace hoy la ADR-003 §2 (`searchparameters.go`):**
- **Unidad:** el par `base:code`. `decideBaseCode` elige primero el no experimental y después el del núcleo del lock. `assembleSearchParameters` recorre la cadena de herencia del tipo, del nivel más cercano al más lejano, y en cada código se queda con el primer nivel que lo tiene.
- **Consecuencia:**
  - el nivel más cercano decide **antes** que `experimental`;
  - un `base:code` sin resolver bloquea ese código en los ancestros;
  - `Conflicts()` informa por `base:code`, no por tipo concreto.

**Lo que hace la ADR-009 de `searchindex` (`definitions/conflicts.go`):**
- **Unidad:** el `(tipo concreto, código)`. Las candidatas son todas las URL que aplican al tipo por su `base` o por herencia, cada una contada una vez, en su nivel más cercano.
- **Precedencia:** primero la selección, después R1 (no experimental, contra todas), después R0 (el nivel más cercano) y, si nada decide, sin resolver.
- **Selección:** las inválidas no hacen fallar la carga. Quedan registradas con uno de tres diagnósticos: no existe, no aplica al tipo, u otra selección para el mismo código.
- **Verificación:**
  - casos sintéticos para cada regla (`conflicts_synth_test.go`);
  - packages reales: US Core 6.1.0 con y sin la selección de su CapabilityStatement, CARIN BB 2.0.0, mCODE 4.0.0 y `uv.extensions.r5`;
  - un oráculo independiente en Python, `scripts/oracle_conflicts.py`.

**Diferencias medidas** (sonda del 02-12-2026 y prueba adversarial `TestAdversarial009Inheritance`):
1. `Patient-x` experimental contra `Resource-x` no experimental: `fhirpkg` da `Patient-x` y la ADR-009 da `Resource-x`.
2. En R5, `CodeSystem.effective` y `ValueSet.effective` (dos candidatas del mismo nivel): `fhirpkg` las resuelve con el paso del núcleo y `searchindex` las deja sin resolver.
3. `fhirpkg` no tiene selección.
4. El `Model` no expone `ElementDefinition.binding`, que `searchindex` necesita para el sistema único de un binding required (su plan 003, D2).

**`gofhir/server` (congelado):** el último que se carga gana, salvo que uno experimental no pisa a uno que no lo es. Se descarta: depende del orden de carga.

## 2. Diseño

**P1. Unidad y precedencia (reemplazan la ADR-003 §2).**
- **Unidad:** el `(tipo concreto, código)`.
- **Candidatas:** los SearchParameter cuyo canónico se resolvió, con ese código y alguna `base` en la cadena de herencia del tipo. Cada uno cuenta una vez, en su nivel más cercano.
- **Orden:**
  1. **Selección:** si hay una válida para `(tipo, url)`, gana.
  2. **No experimental:** si alguna candidata no es experimental, las experimentales pierden. Un `experimental` ausente cuenta como no experimental: R5 lo dice en `meaningWhenMissing`, y en R4 y R4B se aplica lo mismo.
  3. **Nivel más cercano:** el tipo concreto, después sus ancestros en orden.
  4. **Núcleo:** la del núcleo del lock le gana a la de una IG.
  5. **Sin resolver:** el código sale de `SearchParameters(tipo)` y queda en `Conflicts()`.
- **Canónico sin resolver** (la misma URL en dos packages, sin ganador): cada candidato aporta sus propios pares, sin producto cruzado, como hoy. Cualquier `(tipo, código)` al que llegue queda **bloqueado**: sin una selección, no se decide entre los demás SearchParameter.
- **Selección contra bloqueo (v2, hallazgo 1).** La especificación no lo define, así que la decisión queda escrita aquí:
  - una selección válida de **otra** URL gana aunque el código esté bloqueado, porque esa URL no es ambigua; el canónico sin resolver pierde y queda en el `Trace`;
  - una selección del **mismo** canónico sin resolver, **sin** `|versión`, no se aplica, con el diagnóstico «the selected canonical is unresolved», y el código sigue bloqueado;
  - **con** `|versión`, la selección elige a ese candidato solo si la resolución exacta es **única** (ADR-003 §1). Si dos packages declaran la misma URL y la misma versión, la selección es inválida con el diagnóstico «the selected version is ambiguous» y el bloqueo se mantiene (v3, ronda 2 hallazgo 1).
- **Selección con `|versión` (v2, hallazgo 2).** Puede elegir una versión que no ganó la cascada de su canónico (ADR-003 §1 permite resolverla de forma exacta). Esa versión entra como candidata del `(tipo, código)` con su **propio** `code` y su propia `base`, y si no aplica al tipo, se registra el diagnóstico «does not apply».
  - Dos selecciones de la misma URL con versiones distintas para el mismo tipo: las dos son inválidas, con el diagnóstico de selección contrapuesta, que nombra las fuentes.
  - Dos selecciones idénticas cuentan como una sola.
- **Los perdedores** solo salen de `SearchParameters` del tipo donde pierden. `Resolve` los sigue encontrando por URL, porque los composites resuelven sus componentes por URL.

**P2. `Conflict` por tipo.**
- `KindSearchParameter` pasa a `ResourceType = tipo` y `Key = code`.
- Se registran todos los `(tipo concreto, código)` con más de una candidata, ordenados por tipo y código, con su `Trace` por paso, el ganador y el paso que decidió. **También se registra todo par bloqueado por un canónico sin resolver, aunque tenga una sola candidata aplicable** (v3, ronda 2 hallazgo 2). La prueba de hoy «candidates that disagree» (`searchparameters_test.go:332`) se conserva con las claves nuevas.
- Los pasos nuevos son `StepSelected` y `StepClosestBase`. `StepNotExperimental` y `StepCore` se mantienen.
- `_filter`, `_text` y los demás heredados aparecen en cada tipo concreto.
- **Es incompatible:** la clave cambia de `base:code` a tipo y código.

**P3. Selección.**
- `NewContext(set, opts ...ContextOption)`, con `WithSelection([]Selection{{Type, URL, Source}})`. Los argumentos variádicos no rompen a los llamadores actuales.
- `Context.Selections()` devuelve el resultado de cada selección, ordenado por `(Type, URL, Source)`.
- **Una selección inválida no hace fallar la construcción.** Diagnósticos:
  - la URL no existe (o el `|versión` no coincide);
  - el tipo no es un tipo de recurso concreto;
  - el SearchParameter no aplica al tipo;
  - hay otra selección para el mismo código del mismo tipo, y el código queda sin resolver.
- Los textos se toman de `searchindex`, en inglés.

**P4. Binding en el `Model`.**
- `Model.Binding(path) (strength, valueSet string, ok bool)`, construido desde los snapshot ganadores, igual que `Cardinality`. Cubre los elementos de recursos y de tipos de datos.
- El cálculo del «sistema único» se queda en `searchindex`: es su regla, del plan 003 D2. `searchindex` resuelve el `ValueSet` con `Context.Resolve`.
- **Contrato (v2, hallazgos 3 y 4):**
  - **Ausencia:** sin elemento `binding`, `ok = false`. Con `binding` y sin `valueSet` (es `0..1`), `ok = true` y `valueSet` vacío.
  - **`|versión`:** `valueSet` se devuelve literal, con `|versión` si la trae. `Model.Binding` no resuelve el `ValueSet`: si existe o si está resuelto, lo decide el consumidor con `Context.Resolve`, que separa «no existe» de «sin resolver».
  - **`contentReference`:** según `ElementDefinition.contentReference` (R4, R4B y R5), trae «all the rules … including … bindings». La ruta redirigida y sus descendientes devuelven el binding del elemento referido. Un binding local junto a un `contentReference` viola `eld-5`: es un error de construcción y el modelo no se arma.
  - **Choices (v3, ronda 2 hallazgo 3):** `Binding` acepta las rutas del snapshot, con `[x]` (por ejemplo `UsageContext.value[x]`), y devuelve el binding declarado. Una ruta por variante (`UsageContext.valueCodeableConcept`) o el nombre sin sufijo dan `ok = false`: `ResolvePath` solo redirige `contentReference` y no se agrega otra normalización. Es el mismo formato de ruta que usa hoy `searchindex` en `BindingSystems`. Los tres casos tienen prueba.
  - **Perfiles:** no entran, porque el `Model` es de los tipos base. Se documenta como límite para los consumidores.

**P5. API para `searchindex`.**
- Se agrega `Context.AbstractResourceTypes()`, los tipos de recurso abstractos. Hoy solo se exponen los concretos (`ResourceTypes`) y `searchindex` necesita los dos.
- **Diferencias entre versiones (v2, hallazgo 5):**
  - en R4, `MetadataResource` es un modelo lógico y no un tipo de recurso;
  - R4B no lo trae;
  - en R5, `CanonicalResource` y `MetadataResource` son abstractos, y `Resource` deriva de `Base`, un tipo complejo.

  La herencia se corta por `kind` y `derivation`, sin listas de nombres. `SearchParameters` de un tipo abstracto se sigue respondiendo, como dice la ADR-003 §3.
- **Un `experimental` ausente cuenta como no experimental.** En R4 y R4B es una política deliberada, porque solo R5 declara `meaningWhenMissing`. Queda escrito así en la ADR.
- Ninguna URL de `StructureDefinition` se arma con un prefijo: todo sale de los ganadores del `Context` (hallazgo 5 de la ronda del 009).

**P6. ADR.**
- La ADR-003 §2 se reescribe con P1 y P2, más la selección, y registra que absorbe la ADR-009 de `searchindex`.
- La ADR-004 suma `Binding`.
- La ADR-009 de `searchindex` pasa a «Reemplazada» en el plan 009 de ese repo, no aquí.

## 3. Alcance

**Entra:** P1 a P6 en `fhirpkg`, con su release (incompatible: v0.2.0 por release-please).

**Queda fuera:**
- usar esto en `searchindex`: su plan 009 v2;
- leer los CapabilityStatement: lo hace el núcleo, que pasa los pares a `WithSelection`;
- los perfiles en el `Model`.

## 4. Criterio de salida y tests

1. **`TestBaseCodeRules`**, con casos sintéticos, marcados como tales, uno por regla y por orden entre reglas. Se toman los 13 de `searchindex` (R1, R0, R1 antes que R0, todas experimentales, el mismo nivel), se agregan los del paso del núcleo (antes y después del nivel) y los de un canónico sin resolver en cualquier nivel. El resultado esperado sale de la regla escrita, no del código.
2. **`TestSelection`:** cada diagnóstico; la selección le gana a las demás reglas; una selección en una sola `base` de un SearchParameter con varias; dos selecciones para el mismo código; el orden de `Selections()` no depende del orden de entrada.
3. **Packages reales** (`make check-packages`): el núcleo de las tres versiones; R4 con US Core 6.1.0, con y sin la selección de su CapabilityStatement de servidor; CARIN BB 2.0.0; mCODE 4.0.0; y R5 con `uv.extensions.r5`. Se fijan los resultados que hoy verifica `searchindex`: `_id`, `Condition:subject`, `_text` en 138 y 155 tipos, `_filter` sin resolver en 141 y 158, y `(Patient, Resource-id)` seleccionado.
   - **Cambio de comportamiento:** los dos casos `effective` de R5 los resuelve ahora el paso del núcleo. Lo decidió el usuario y queda registrado en la ADR.
4. **Oráculo independiente (v2, hallazgo 6):** `scripts/oracle_conflicts.py`, reescrito para leer los `.tgz` sin `fhirpkg`. El de `searchindex` no alcanza: se detiene ante una URL repetida y deduce el padre por el sufijo de la URL.
   - El oráculo nuevo implementa su propia cascada de canónicos (ADR-003 §1, lo mínimo para estos packages), el bloqueo, la selección y la herencia por identidad canónica (`baseDefinition` resuelto a su `StructureDefinition`).
   - Fixtures sintéticos con URL fuera del patrón de HL7, para que deducir por sufijo falle.
   - `TestConflictsMatchIndependentOracle` exige igualdad en el núcleo de las tres versiones, en las IG del punto 3 y con las selecciones del CapabilityStatement de US Core.
   - Para `Binding`, otro oráculo lee el snapshot sin `fhirpkg`, recorre todos los elementos y aplica la regla de `contentReference` de forma independiente.
5. **Metamórficos:** el orden de los packages y de los archivos, y las URL renombradas para invertir su orden ASCII, no cambian el resultado.
6. **`Model.Binding`:** casos a mano con la cita del elemento en cada versión (`Money.currency` y `Observation.status`, entre otros), y un oráculo independiente que lee el snapshot sin `fhirpkg` y compara todas las rutas.
7. **Dorados:** se regeneran `testdata/golden/*-conflicts.tsv` y se revisa el diff entero. Solo pueden cambiar los conflictos de SearchParameter (por tipo, en lugar de por `base:code`), y cada cambio de ganador se explica con P1.
   - **v2 (hallazgo 7):** los dorados solo cubren los tres locks base. Se agrega un **manifiesto efectivo** `(tipo, código, URL, versión)`, antes y después, con las IG del punto 3 y con las selecciones de US Core. Su diff es la lista completa de cambios.
   - En `parity/`, `searchindex` comparte definiciones entre los dos extractores. Se corre `make parity` y se revisa que `Unsupported` y los composites (perdedores alcanzables por `Resolve`) no cambien, salvo lo que explica P1.
   - Casos específicos: un núcleo experimental contra una IG normativa, y un núcleo lejano contra una IG cercana.
   - **v3 (ronda 2 hallazgo 4):** `make parity` alimenta los dos extractores con las definiciones actuales, así que no ejercita las nuevas. Se agrega en `parity/` un adaptador de prueba que arma un `searchindex.Definitions` desde el `Context` nuevo (`SearchParameters`, `Conflicts`, `Resolve` y `Binding`) y corre `searchindex.New` y `Extract`. Con US Core y su selección, comprueba `Unsupported` y un composite cuyo componente perdió. Es el borrador del adaptador que el plan 009 de `searchindex` va a llevar a producción.
8. **`make check`, `make lint`, `make check-packages`, `make parity` y `make mutations` sin ninguna mutación sin detectar.** Mutaciones nuevas:
   - nivel antes que experimental;
   - sin el paso del núcleo;
   - selección ignorada o aplicada solo en la primera `base`;
   - diagnóstico convertido en error;
   - conflicto por base y no por tipo;
   - canónico sin resolver que no bloquea;
   - binding de otro elemento;
   - el perdedor desaparece de `Resolve`.
9. **Costo (v2, hallazgo 8):** antes y después, en R4, R4B y R5, con y sin IG y selecciones. Se mide por separado `Open` y `NewContext` (hoy `fhirpkg context` mide después de `Open`), con el RSS máximo (`/usr/bin/time -l`) y el heap retenido. Cada medición corre en un proceso nuevo, con 5 repeticiones, mediana y rango, y el entorno queda anotado en el reporte.

## 5. Riesgos

- **Cambio de ganador en silencio para los consumidores:** `paitoserver` usa `fhirpkg` y todavía no indexa. El diff de los dorados (criterio 7) es la lista completa de cambios.
- **Más conflictos registrados:** pasar de `base:code` a tipo y código multiplica las entradas (`_filter`: de 1 a 141 y 158). Se mide el tamaño y el costo (criterio 9).
- **Dependencias:** ninguna. `fhirpkg` sigue solo con la biblioteca estándar.

## 6. Registro

### 6.1 Ronda adversarial 1 (Codex, `task-mx67qwtn-ru8rq9`, 02-12-2026)

Respuesta completa en `/Volumes/dev/tmp/codex-fp006-adv1.md`. Los 8 hallazgos se aceptan y cada cambio quedó en el plan marcado como «v2».
1. **Alta.** La selección y el bloqueo se contradecían. Se aclara en P1.
2. **Alta.** La selección con `|versión` no tenía contrato. Se define en P1.
3. **Alta, confirmado.** El texto de `ElementDefinition.contentReference` (R4) dice que trae los bindings, y `eld-5` prohíbe un binding propio. Se resuelve en P4.
4. **Media.** No se distinguían la ausencia de binding, el binding sin `valueSet` y la resolución del `ValueSet`. Se aclara en P4.
5. **Media.** Las diferencias de jerarquía entre versiones y el `experimental` ausente en R4 y R4B. Se cubren en P5.
6. **Alta, confirmado.** El oráculo de `searchindex` se detiene ante una URL repetida (`oracle_conflicts.py:48`) y deduce el padre por el sufijo (`:54`). Se escribe un oráculo nuevo (criterio 4).
7. **Alta.** Los dorados no listan todos los cambios. Se agregan el manifiesto efectivo y `parity/` (criterio 7).
8. **Media.** La medición no separaba la carga de la construcción. Se corrige en el criterio 9.

### 6.2 Ronda adversarial 2 (Codex, `task-mx67vcyp-bgu19r`, 02-12-2026)

Respuesta completa en `/Volumes/dev/tmp/codex-fp006-adv2.md`. Los hallazgos 3, 5, 6 y 8 de la ronda 1 quedaron resueltos. Los 4 nuevos son medios, se aceptan y cada cambio quedó en el plan marcado como «v3».
1. Una selección con `|versión` puede seguir siendo ambigua (`context.go:491–504`). Se exige resolución única y se agrega su diagnóstico.
2. Los pares bloqueados con una sola candidata no se registraban. Se registran, y se conserva la prueba «candidates that disagree».
3. **Confirmado:** `ResolvePath` solo redirige `contentReference` (`model.go:90`). Se define el contrato de ruta de `Binding`.
4. La verificación de consumidores no ejercitaba las definiciones nuevas. Se agrega el adaptador de prueba en `parity/`.

### 6.3 Ronda adversarial 3 (Codex, `task-mx67zb32-inoiu4`, 02-12-2026)

Respuesta en `/Volumes/dev/tmp/codex-fp006-adv3.md`: «sin hallazgos de severidad media o mayor». Codex verificó los cuatro cambios v3 contra el código y los snapshots de R4, R4B y R5. **Converge.**

### 6.4 Aprobación (02-12-2026)

El usuario aprobó el plan v3 y su implementación, incluidos los dos cambios de comportamiento de P1 y el salto incompatible a v0.2.0. Sin commits hasta que lo pida.

### 6.5 Implementación (02-12-2026)

Sin commits. Código en `selection.go` (selección), `searchparameters.go` (precedencia y conflictos por tipo), `modelbuild.go` y `model.go` (`Model.Binding`), `context.go` y `cascade.go`; los nombres de FHIR nuevos, solo en `fhirnames.go`. Tests: `baserules_test.go`, `selection_test.go`, `binding_test.go`, `real_rules_test.go` (US Core, CARIN BB, mCODE y los núcleos), `manifest_test.go` y `manifest_sel_test.go` con `scripts/manifest_diff.py`, y el adaptador de `parity/definitions_adapter_test.go` (`TestSearchIndexWithContextDefinitions`). Oráculos independientes: `scripts/oracle_conflicts.py` y `scripts/binding_oracle.py`. Dorados `testdata/golden/*-conflicts.tsv` regenerados.

**Verificación** (`TMPDIR=/Volumes/dev/tmp GOWORK=off`):
- `make check` y `make lint` (raíz y `parity/`, 0 issues) sin errores. Los `TestReal*` que arman un `Set` dentro de un subtest toman el `t` del subtest, para que se omitan sin `FHIRPKG_PACKAGES`.
- `make check-packages` y `make parity` completos, sin fallos.
- **Costo (criterio 9):** [`2026-12-02-cost-006.md`](../evidence/2026-12-02-cost-006.md), con `scripts/cost.sh 5`. El heap retenido y los escenarios con `WithSelection` se midieron en una segunda corrida (mismo reporte).
- **Mutaciones (criterio 8):** [`2026-12-02-1258-mutations.md`](../evidence/2026-12-02-1258-mutations.md) (después de la ronda 1 de revisión: [`2026-12-02-2107-mutations.md`](../evidence/2026-12-02-2107-mutations.md), 418), sin ninguna mutación sin detectar ni inválida. Una mutación quedó sin detectar en la primera corrida, `R1-X7-base-not-deduped`: era equivalente, porque `candidatesOf` ya cuenta cada entrada una vez y la deduplicación del índice por base era redundante. Se quitó la redundante, se agregó `TestRepeatedBaseIsOneCandidate` y la mutación apunta ahora a la deduplicación de `candidatesOf`.

**Desviaciones del plan:**
- **US Core 6.1.0** se prueba con un `partialSet`, sin lock: su cierre trae `hl7.fhir.r4.examples` y `NewContext` falla cerrado ante ese package. La selección de su CapabilityStatement se pasa igual a `WithSelection`.
- **mCODE** no se puede fijar con un lock (D2), así que también va por `partialSet`.
- **Sin cambio de ganador con IG** (corregido el 02-12-2026, ver §6.6). Los cuatro códigos `us-core-observation-{patient,code,date,status}` y los seis de CARIN BB, sin selección, pasan a decidirse en el paso del núcleo (P1, paso 4), pero el ganador ya era el del núcleo antes. `scripts/manifest_diff.py` entre 4931b33 y el árbol de trabajo da 0 cambios de (tipo, code) en los 7 escenarios. Cambia el paso que registra `Conflicts()`, no el `SearchParameters()` efectivo.


### 6.6 Revisión de código, ronda 1 (Codex, 02-12-2026)

Informe en `/Volumes/dev/tmp/codex-fp006-cr1.md`. Los 3 hallazgos son medios y los tres quedaron confirmados.
1. **`Model.Binding` y `contentReference` a cualquier profundidad.** P4 exige que la ruta redirigida y sus descendientes devuelvan el binding del elemento referido, y `inheritBindings` copiaba un solo nivel: `Questionnaire.item.item.item.type` daba ok=false en R4, R4B y R5. Cambió: se quitó `inheritBindings` (y `snapshotPass.crTo`, que quedó sin lectores); `m.binding` guarda solo los binding propios de cada snapshot, y `Binding` normaliza la ruta con `Model.redirect`, segmento a segmento y sin recursión (un prefijo con `contentReference` se cambia por su destino; termina porque cada paso consume un segmento). El error de construcción por `eld-5` y el contrato de `[x]` y variantes no cambian; `Cardinality` y los demás métodos, tampoco. Documentado en el comentario de `Binding` y en `docs/adr/004-tipos-del-modelo.md` (D5). Tests: casos sintéticos de 1, 2 y 3 niveles de recursión y un `contentReference` hacia un elemento de otra rama (`TestModelBinding`), y `Questionnaire.item.item.item(.item).type` en los núcleos reales. El oráculo `scripts/binding_oracle.py` sigue independiente: emite `bind` (propios) y `expand` (por sustitución textual del prefijo destino -> elemento, hasta 3 niveles), y `TestRealBindingOracle` compara los propios en los dos sentidos y consulta los expandidos (291, 386 y 475 en R4, R4B y R5). Mutaciones: `P06-binding-content-reference-one-level-only` (vuelve a un nivel; comprobada a mano: `TestModelBinding` falla) y `P06-binding-not-inherited-through-content-reference` y `P06-binding-of-another-element` reancladas al código nuevo.
2. **`scripts/manifest_diff.py`.** Comparaba solo los escenarios comunes, calculaba `reordered` solo con filas idénticas y la tabla ocultaba la URL completa y la versión. Cambió: toma la unión de escenarios y sale con código distinto de 0 y un mensaje si falta alguno (con `--pair` se eligen los pares a mano); `reordered` compara el orden de las claves (tipo, code) comunes aunque otras filas cambien; la tabla muestra URL\|versión completas. Verificación: `python3 -I scripts/manifest_diff_test.py` (escenario faltante, orden con otras filas cambiadas, cambio solo de versión): `ok`. **Reporte del manifiesto:** ninguno de `docs/evidence` salió de este script, así que no hay nada que regenerar. Reejecutado con un worktree temporal de 4931b33 (borrado), los 7 escenarios sin selección dan 0 cambios de (tipo, code), y US Core con selección contra sin ella, 91; esto no coincidía con la desviación de §6.5 sobre un cambio de ganador sin selección. Lo verifiqué con otra corrida independiente (0 cambios; `Observation` `patient`, `code`, `date` y `status` ganaba el núcleo antes y después) y corregí §6.5: cambia el paso que decide, no el ganador.
3. **Huella de la caché de mutaciones.** `tree_hash` solo incluía `model_oracle.py` y `projection_oracle.py`. Cambió: entra todo `scripts/*.py`. Comprobado en memoria que modificar `oracle_conflicts.py`, `binding_oracle.py`, `model_oracle.py`, `projection_oracle.py` y `manifest_diff.py` cambia la huella.

**Verificación** (`GOWORK=off TMPDIR=/Volumes/dev/tmp`): `TestModelBinding*` y `TestRealBinding*`, `make check`, `make lint` (0 issues), `make check-packages` y `make parity`, sin fallos. `make mutations`: [`2026-12-02-2107-mutations.md`](../evidence/2026-12-02-2107-mutations.md), 418 mutaciones, 0 sin detectar y 0 inválidas (reemplaza como referencia al reporte de §6.5). Sin commits.

### 6.7 Revisión de código, ronda 2, y cierre (02-12-2026)

Codex trabajó sobre una copia, con `TMPDIR` dentro de ella, y no dejó **hallazgos de severidad media o mayor**. Verificó las tres correcciones de la ronda 1 con mutaciones a mano, que después restauró:
- Con un solo nivel de `contentReference`, fallan `TestModelBinding` y `TestRealBindingOracle` en R4, R4B y R5.
- Si `manifest_diff.py` omite un escenario, reordena filas u oculta la versión, el comparador falla.
- Si la huella deja fuera `scripts/*.py`, la comprobación de la huella falla.

**Converge en la ronda 2.**

**Estado al cerrar:**
- `make check` y `make lint` pasaron después de la última edición de código, y los dos los corrí yo.
- `make check-packages`, `make parity` y `make mutations` pasaron (418 de 418 detectadas, [`2026-12-02-2107-mutations.md`](../evidence/2026-12-02-2107-mutations.md)).
- El costo está en [`2026-12-02-cost-006.md`](../evidence/2026-12-02-cost-006.md).

Sin commits. El commit, el PR y la release `v0.2.0` quedan a pedido del usuario.

