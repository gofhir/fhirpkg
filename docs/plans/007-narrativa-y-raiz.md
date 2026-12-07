# Plan 007 — Canónicos que solo difieren en la narrativa generada, y cardinalidad de la raíz

**Estado:** cerrado el 04-12-2026. La ronda adversarial converge en la 2 (7 y 0 hallazgos). Aprobado por el usuario. Implementado. La revisión de código converge en la 2 (3 y 0 hallazgos; uno rechazado y fijado como contrato) (§5).

**Origen:** el plan 009 de `searchindex`, que adopta `fhirpkg`. El usuario decidió el 03-12-2026:
- arreglar `fhirpkg` antes de que el 009 use US Core 6.1.0 como escenario;
- que la carga sea dinámica, todo a partir de los `StructureDefinition`, siguiendo la especificación FHIR. Si el snapshot declara la cardinalidad de la raíz de un tipo, el modelo la expone.

## 1. Revisión previa

### 1.1 US Core 6.1.0 no construye un `Context`

**Reproducción con la API pública** (03-12-2026, `/Volumes/dev/tmp/fp007`):
1. `fhirpkg lock hl7.fhir.r4.core#4.0.1 hl7.fhir.us.core#6.1.0` da 11 packages y ninguna excepción. Entre ellos está `hl7.fhir.r4.examples#4.0.1` (tipo `fhir.examples`), que trae `hl7.fhir.uv.sdc#3.0.0`.
2. `fhirpkg context` falla con este error: `http://hl7.org/fhir/StructureDefinition/Account: the definition of resource type "Account" is unresolved (series 2->2, publication-status 2->2, publisher 2->2, version-order 2->2 (semver), last-updated 2->2)`.

**Medición** (sonda en Python sobre los dos `.tgz`):
- `hl7.fhir.r4.examples` repite **4576 de los 4577** recursos canónicos del núcleo, con la misma URL y la misma versión.
- 1768 son idénticos byte a byte y 1791 son iguales como JSON.
- **En los 2785 restantes, la única diferencia es `text`**, la narrativa. El núcleo nunca la trae. En `examples` (v2, corregido con la ronda 1, hallazgo 1):
  - 1915 la traen `generated`;
  - 853 la traen `additional` (429 ValueSet y 424 CodeSystem);
  - 17 la traen `extensions` (10 ValueSet y 7 CodeSystem).
- Fuera de `text`, los 4576 son iguales como JSON. Lo medí el 03-12-2026: las 4 combinaciones de estado dan `eq_wo = True`.

**La especificación** (`narrative.html`, igual en R4, R4B y R5):
- `Narrative.status = generated` significa que el contenido de la narrativa se generó por completo a partir de los elementos estructurados del recurso.
- Una narrativa generada no agrega información: es una vista del resto del recurso.
- Las otras formas (`extensions`, `additional` y `empty`) sí pueden agregar o declarar algo que no está en los datos estructurados.

**Conclusión:** con la narrativa ausente o `generated` son la misma definición. La cascada de la ADR-003 no lo reconoce, porque compara series, status, publisher, versión y `lastUpdated`, y todos empatan. Es un faltante de `fhirpkg`. Con `additional` o `extensions`, la narrativa puede llevar información que no está en los datos estructurados, así que el usuario decidió no tratarlos como equivalentes (§5.2). La simulación de la ronda 1 deja 58 canónicos sin resolver después de P1, ninguno `StructureDefinition` ni `SearchParameter`, así que `NewContext` debería construir. El criterio 1 lo verifica.

**Cómo lo resolvía `gofhir/server` (congelado):** el primero que se carga gana, sin comparar nada. **Se descarta.** `searchindex` tenía un paso «idénticos» (bytes iguales) en su cascada propia, que el plan 009 retira. Se toma la idea y se mejora: la equivalencia es semántica y sale de la especificación de `Narrative`, no de los bytes.

### 1.2 La cardinalidad de la raíz

- `Model.Cardinality("Patient")` da `ok = false`: el elemento raíz del snapshot (`Patient`, `0..*`) se salta al indexar (`modelbuild.go`, «la raíz del tipo»).
- `searchindex` guarda hoy la raíz en `ArrayPaths` desde el snapshot: 147 raíces en R4, 142 en R4B y 160 en R5.
- La regla del usuario es que todo sale de los `StructureDefinition`. Si el snapshot la declara, el modelo la expone.

## 2. Diseño

**P1. Equivalencia de candidatos a un mismo canónico (ADR-003, paso nuevo, `StepEquivalent`).**

Dos candidatos con el mismo tipo, URL y versión son **equivalentes** en cualquiera de estos dos casos:
- **(a) Identidad (v2, hallazgo 3):** sus JSON son iguales. El orden de las claves no cuenta; el de los arrays sí. Vale sea cual sea su narrativa, porque no hay información distinta que proteger.
- **(b) Narrativa generada (v2, hallazgos 2 y 3; decisión del usuario):** sus JSON son iguales después de quitar el elemento `text` **de la raíz del recurso**, y en cada uno ese `text` cumple dos condiciones:
  - está ausente o tiene `status = generated`;
  - no lleva `id` ni `extension`: solo `status` y `div`.
  
  Además:
  - no se quita nada recursivamente por nombre: la narrativa de los `contained` y cualquier otro `text` cuentan para la igualdad;
  - los recursos que no son `DomainResource` (`Bundle`, `Binary` y `Parameters`) no tienen `text` en su snapshot (`DomainResource.text`), así que para ellos solo vale (a);
  - con `additional`, `extensions` o `empty` no son equivalentes, salvo por identidad. Es una decisión conservadora del usuario y queda registrada en la ADR.

**Cómo entra a la cascada (v2, hallazgo 4).** Los equivalentes forman una **clase**, que pasa por la cascada como un solo candidato y conserva la procedencia de todos sus miembros:
- `StepSeries`, `StepStatus`, `StepVersion` y `StepLastUpdated` leen contenido igual en toda la clase, salvo la narrativa;
- en `StepPublisher`, una clase es copia solo si todos sus miembros son copias. Si alguno es del publicador, la clase no es copia, igual que el candidato del publicador sin reducir. Así, reducir nunca cambia el ganador frente a un tercero.

El **representante** se elige después de la cascada, dentro de la clase ganadora: primero el miembro del núcleo del lock, si está; si no, uno que no sea copia; y si no, el primero en el orden del lock (la posición en `Lock.Order`, no el nombre del package). Si hay un empate dentro de un mismo package (dos archivos), gana el primero por nombre de archivo, que es determinista. `Resolved.Package` y `Raw` son los del representante.

**Números (ronda 1 del code review).** En la igualdad JSON los números se comparan por su texto, sin normalizar: `1e0` y `1E+0` no son equivalentes, ni `1.0` y `1.00`. Es la opción conservadora, acorde con la regla estricta: nunca une contenido escrito distinto y deja un conflicto visible.

**Resolución exacta y visibilidad (v2, hallazgo 5).** La equivalencia se aplica igual en estos casos:
- `Resolve(tipo, url|versión)`, que hoy cuenta los candidatos con esa versión sin pasar por `decide`: una sola clase con esa versión resuelve, y varias clases siguen siendo ambiguas;
- `ResolveFrom`, que recalcula sobre los candidatos visibles desde un package: las clases se forman **después** de filtrar la visibilidad;
- la selección versionada de `WithSelection` y la resolución con fragmento.

Los candidatos originales se conservan en `Conflict.Candidates`. El `StepTrace` de `StepEquivalent` dice cuántas clases quedaron.

**Costo:** solo se comparan los JSON de los candidatos que empatan en (tipo, URL y versión). La comparación es estructural, sin volver a serializar todo.

**P2. Cardinalidad de la raíz.**
- `Model.Cardinality(tipo)` devuelve el `min` y el `max` del elemento raíz del snapshot que el modelo ya usa para el tipo, tal como los declara.
- Medido por la ronda 1, en tipos de recurso, de datos y abstractos:
  - R4 y R4B: 209 y 206 tipos con raíz `0..*`;
  - R5: 229 con `0..*`, y `CanonicalResource` y `MetadataResource` con `1..1`.
- Los perfiles y los modelos lógicos no entran al modelo (`modelbuild.go:56`), así que no responden.
- `IsSummary` y `IsModifier` de la raíz no cambian, y se documenta.
- El comentario de `Cardinality` y la ADR-004 se actualizan.

**P3. Lo que no entra:**
- ignorar otras diferencias (`meta`, `date`, `publisher` y demás);
- equivalencias por `additional`, `extensions` o `empty`;
- tratar en especial al tipo de package `fhir.examples`;
- clasificar los 58 canónicos de terminología que quedan sin resolver en US Core 6.1.0. Se listan en la evidencia como conflictos sin ganador, que es lo que la ADR-003 ya hace.

## 3. Criterio de salida y tests

1. **US Core 6.1.0 por la API pública:**
   - el lock que resuelve `lock`, versionado en `testdata/r4-us-core-6.1.0.lock`, construye un `Context` con `Open` y `NewContext`;
   - `TestRealUSCore` usa ese lock en lugar del `partialContext`, con las mismas aserciones, sin y con la selección de su `CapabilityStatement`;
   - los packages nuevos entran en `scripts/packages.sha256`;
   - la construcción del contexto se verifica por separado de la resolución completa: los canónicos que quedan sin resolver se listan en un dorado (`testdata/golden/r4-us-core-6.1.0-unresolved.tsv`) con su tipo y la causa. Se espera que sean terminología con narrativa `additional` o `extensions`, o diferencias reales como `definition` en `ImplementationGuide`; si aparece otra causa, se analiza antes de seguir.
2. **Tests sintéticos de P1, en R4, R4B y R5:**
   - narrativa ausente contra `generated`, y `generated` contra `generated` con otro `div`: equivalentes;
   - los cuatro estados (`generated`, `extensions`, `additional` y `empty`) contra ausente: solo `generated` es equivalente;
   - JSON idéntico con cada uno de los cuatro estados: equivalentes por identidad;
   - `text` con `id` o con `extension`: no equivalentes;
   - una diferencia en la narrativa de un `contained`: no equivalentes;
   - un `Bundle` o `Binary` con una diferencia: no equivalentes;
   - una diferencia fuera de `text`: no equivalentes;
   - claves en otro orden: equivalentes;
   - arrays en otro orden: no equivalentes.
   
   **Procedencia (hallazgo 4):**
   - el contraejemplo A, B y C: A del núcleo y B del publicador, equivalentes entre sí, y C distinto. El ganador es el mismo que sin reducir;
   - casos sin núcleo;
   - un empate dentro de un mismo package;
   - el representante no cambia con el orden de los packages.
   
   **Resolución:** `Resolve` con `url|versión`, `ResolveFrom` con visibilidad parcial, la selección versionada y los fragmentos, por la API pública.
3. **Oráculo independiente:** `scripts/oracle_conflicts.py` aplica la equivalencia, escrita desde `narrative.html` y `DomainResource.text`, con clases y procedencia, y coincide con `Conflicts()` en US Core 6.1.0 y en los escenarios que ya cubre.
4. **Dorados:** `testdata/golden/*-conflicts.tsv` de los núcleos no cambian, o cada cambio queda explicado.
5. **P2:**
   - `Cardinality` de la raíz es igual al snapshot en todos los tipos de R4, R4B y R5, contra `scripts/model_oracle.py`. Se quita del oráculo la exclusión de la raíz (`scripts/model_oracle.py:134–135`), que reflejaba el comportamiento actual, y se prueba con mutaciones;
   - casos fijos: `Patient` `0..*` en las tres versiones, y `CanonicalResource` y `MetadataResource` `1..1` en R5;
   - tipos sintéticos con raíces `1..1`, `0..1` y `0..*`;
   - negativos: un perfil y un modelo lógico no responden.
6. **`make check`, `make lint`, `make check-packages`, `make parity` y `make mutations` completo, sin ninguna sin detectar.** Mutaciones nuevas:
   - la equivalencia ignora también otro elemento;
   - acepta `additional`;
   - quita `text` recursivamente;
   - ignora el `id` o la `extension` de `text`;
   - el representante sale del orden de carga;
   - una clase es copia si alguno de sus miembros lo es;
   - la resolución exacta no aplica la equivalencia;
   - `ResolveFrom` forma las clases antes de filtrar;
   - se salta el paso;
   - la raíz devuelve `ok = false`;
   - la raíz devuelve una constante;
   - la raíz devuelve la cardinalidad de otro elemento.
7. **Costo (v2, hallazgo 7):** antes contra después con `scripts/cost.sh`, que ahora comprueba el código de salida del test y que haya una línea `COST` (si no, falla). Se miden RSS y asignaciones en R4, R4B, R5, CARIN BB y US Core 6.1.0; este último solo después, porque antes no construía, y se informa por separado.
8. **Versión:** es una característica nueva compatible (`feat:`), que da v0.3.0 con `bump-minor-pre-major`.

## 4. Riesgos

- **Esconder una diferencia real.** Lo acota la regla estricta: solo `text` de la raíz, solo con `generated` o ausente, y sin `id` ni `extension`. Lo cubren el criterio 2 y las mutaciones.
- **Cambio de comportamiento en locks existentes.** Lo cubren los dorados (criterio 4). Hoy ningún lock del repo trae `examples`. Además, la regla de identidad (a) puede resolver duplicados idénticos que antes quedaban sin resolver, y el criterio 4 lo mostraría.

## 5. Registro

### 5.1 Ronda adversarial 1 (Codex, 03-12-2026)

Siete hallazgos, todos aceptados. Confirmé el 1 con mi propia sonda: 1915 `generated`, 853 `additional`, 17 `extensions` y 1791 sin narrativa en los dos packages; fuera de `text` todos son iguales.

1. **Alta.** La premisa era falsa: no todas las narrativas son `generated`, y quedan 58 canónicos sin resolver. Corregidas las cifras; el criterio 1 separa la construcción de la resolución completa.
2. **Alta.** Quitar todo `text` borraba `Narrative.id` y `extension`, y no limitaba la regla a la raíz. Corregido en P1 (b).
3. **Media.** La identidad completa no contaba como equivalencia. Agregada como P1 (a).
4. **Alta.** El representante cambiaba la cascada frente a terceros (contraejemplo A, B y C). Ahora la clase conserva la procedencia y el representante se elige después.
5. **Alta.** Faltaba aplicar la equivalencia en `url|versión`, `ResolveFrom` y las selecciones. Agregado.
6. **Media.** P2 no discriminaba versiones ni alcance. Agregados casos y negativos, y se quita la exclusión del oráculo.
7. **Media.** `cost.sh` podía ocultar fallos. Ahora comprueba el código de salida y la línea `COST`.

Codex no pudo probar P1 en una rama porque el sandbox no le dejó escribir.

### 5.2 Decisión del usuario (03-12-2026)

Regla **estricta**: solo la narrativa ausente o `generated`, más la identidad completa. Los 870 de terminología con `additional` o `extensions` no son equivalentes y quedan como conflictos sin ganador.

### 5.3 Ronda adversarial 2 (Codex, 03-12-2026)

**Sin hallazgos de severidad media o mayor. Converge.** Los cambios de la v2 resuelven los 7 hallazgos. Codex simuló P1 en Python (el sandbox no le dejó ejecutar Go):
- en el lock de US Core 6.1.0 quedan 58 canónicos sin resolver: 29 CodeSystem (27 por narrativa protegida, y DCM y SNOMED con diferencias estructurales frente a terminología), 26 ValueSet (narrativa protegida) y 3 ImplementationGuide (Bulk Data, SDC e IHE FormatCode, que difieren en `definition`);
- ningún `StructureDefinition` ni `SearchParameter` queda sin resolver, y se aplican las 103 selecciones;
- en `r4.lock`, `r4b.lock` y `r5.lock` no cambia ningún ganador.

Que `NewContext` construya es todavía una hipótesis: la verifica el criterio 1 en la implementación. `cost.sh` todavía no comprueba el código de salida; es parte de la implementación (criterio 7).


### 5.4 Implementación (04-12-2026)

- **Equivalencia (P1):** `equivalence.go` y `StepEquivalent` (`"merged-class"`) en `cascade.go`; clases con procedencia, representante después de la cascada, resolución exacta, `ResolveFrom` (clases después de la visibilidad), selecciones y fragmentos. Regla estricta, como decidió el usuario: solo `generated` sin `id` ni `extension`, y solo en tipos con `T.text` en el núcleo.
- **Raíz (P2):** `modelbuild.go` guarda la cardinalidad de la raíz; `scripts/model_oracle.py` ya no la excluye.
- **US Core 6.1.0:** lock en `testdata/r4-us-core-6.1.0.lock`, 8 packages más en `scripts/packages.sha256`, dorado `testdata/golden/r4-us-core-6.1.0-unresolved.tsv` con los 58 esperados (29 `CodeSystem`, 26 `ValueSet`, 3 `ImplementationGuide`), `TestRealUSCoreLockBuilds` y `TestRealUSCore`.
- **Oráculo:** `scripts/oracle_conflicts.py --canonicals`, con clases y procedencia.
- **`cost.sh`:** falla cerrado (`TestCostScriptFailsClosed`). Costo: [`2026-12-04-cost-007.md`](../evidence/2026-12-04-cost-007.md), sin cambio en los escenarios que ya construían.
- **Mutaciones:** 444 de 444 detectadas, 0 sobrevivientes, después de la ronda 1 del code review ([reporte](../evidence/2026-12-04-1154-mutations.md)); 24 nuevas `P07-*` y 3 anclas corregidas (M69, M84, R1-X1).
- **Fuzz y carrera:** `FuzzReadObject` en `make fuzz`; `TestEquivalenceIsConcurrent` en `make check`.
- **Evidencia:** [parity](../evidence/2026-12-04-parity.md), [projection parity](../evidence/2026-12-04-projection-parity.md). `make check`, `make lint`, `make check-packages` y `make parity` en verde.

### 5.5 Revisión de código, ronda 1 (Codex, 04-12-2026)

Tres hallazgos, verificados con sus tests de reproducción, y corregidos en la misma rama.

1. **Representante.** `lessCand` desempataba por nombre de package; el contrato (§2) es el orden del lock. Ahora desempata por la posición en `Lock.Order` y después por archivo (`equivalence.go`, y el oráculo por la posición de sus argumentos). ADR-003 corregida. Test `TestEquivalenceRepresentativeFollowsTheLockOrder` (lock [core, z, a], gana z, también por `url|versión`, con el oráculo) y mutación `P07-representative-ties-alphabetically-by-package`.
2. **Clave vacía.** `sameObjects` ignoraba la clave `""` aunque `skip` fuera «ninguna». Ahora `skip == "" || k != skip`. Tests `TestEquivalenceEmptyPropertyName` (`"":"a"` contra `"":"b"`, con el oráculo) y el caso en `TestSameObjectsMetamorphic`; mutación `P07-equivalence-skips-the-empty-key-always`.
3. **Números.** `1e0` contra `1E+0`: decisión del orquestador, **se fija como contrato y no se cambia el comparador.** Los números se comparan por su texto, sin normalizar; es la opción conservadora, acorde con la regla estricta del usuario. Escrito en ADR-003 (P1 (a)) y en §2. Test `TestEquivalenceNumbersAreComparedByText` (con el oráculo) y mutación `P07-equivalence-normalizes-numbers`.

### 5.6 Revisión de código, ronda 2, y cierre (04-12-2026)

Codex no dejó **hallazgos de severidad media o mayor: converge en la ronda 2**. Revisó las tres correcciones de §5.5 contra el código, el contrato, el oráculo y los tests, y probó el oráculo con mutaciones en memoria. El sandbox no le dejó ejecutar Go, así que lo ejecuté yo:
- los tests dirigidos (`TestEquivalence*`, `TestCandidateOrderDoesNotChangeTheResult` y `TestRealUSCore*`) pasan;
- también pasan `make check` y `make lint`;
- cada corrección tiene su test y su mutación detectada en [`2026-12-04-1154-mutations.md`](../evidence/2026-12-04-1154-mutations.md), con 444 de 444 detectadas: `P07-representative-ties-alphabetically-by-package`, `P07-equivalence-skips-the-empty-key-always` y `P07-equivalence-normalizes-numbers`.

Sin commits. El commit, el PR y la release `v0.3.0` quedan a pedido del usuario.

