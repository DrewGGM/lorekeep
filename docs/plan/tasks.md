---
artifact: implementation-plan
blueprint: docs/blueprint.md
status: ready
updated: 2026-12-20
---

# lorekeep — Plan de implementación

## Cómo se ejecuta este archivo

1. **Una tarea por sesión de trabajo, una tarea por commit.** Leer [CONTRIBUTING.md](../../CONTRIBUTING.md), el bloque de la tarea y solo los archivos que nombra "Leer antes".
2. **Planear primero** si la tarea toca más de dos archivos o el enfoque no está claro. Si el diff cabe en una frase, no hace falta.
3. **Implementar exactamente "Terminado cuando"** (*Done when*). Nada más. Una idea mejor va a [open-questions.md](../open-questions.md), no al código.
4. **Correr Verify** desde la raíz del repositorio, leer la salida completa y el código de salida, y pegar la evidencia en el cuerpo del commit (`T-0NN: resumen en imperativo`).
5. **Marcar la casilla** de la tarea en este archivo en el mismo commit. Parar.
6. **No ampliar "Tocar solo"** (*Touch only*). Si hace falta otro archivo, se abre una tarea nueva.
7. **Dos correcciones fallidas sobre el mismo problema:** dejar de parchear, anotar lo aprendido en `open-questions.md` y volver a empezar la tarea en limpio.
8. **Nada se da por hecho sin evidencia fresca.** "Debería funcionar" no es un estado.

Tamaños: XS ≈ 1 h, S ≈ 2 h, M ≈ 3 h, L ≈ 5 h. `[P]` marca una tarea que no comparte archivos ni esquema con la anterior y puede hacerse en otro orden. Las capacidades y el grafo de dependencias por hito están en [README.md](README.md).

Ningún comando de Verify habla con un modelo real salvo los que llevan `-tags=live` o `task eval`/`task bench`, que necesitan Ollama en marcha en la máquina del autor.

---

## M0 — Esqueleto andante (objetivo 2026-12-13)

Un turno atraviesa cliente web, API, mente, modelo simulado, motor y base de la sesión; deja traza; CI y la suite de humo en verde. El modelo local real entra en M1 (T-014).

- [x] T-001 Andamiaje del repositorio, Task, linters y CI
- [x] T-002 Contrato OpenAPI del esqueleto
- [x] T-003 Almacén de sesiones en SQLite
- [x] T-004 Núcleo del motor de reglas
- [x] T-005 Carga del mundo y datos mínimos
- [x] T-006 Persistencia del estado del mundo y de los turnos
- [x] T-007 API de sesiones, estado y salud
- [x] T-008 Puerto de modelo, adaptador simulado y suite de contrato
- [x] T-009 Turno en dos fases con flujo SSE
- [x] T-010 Arnés de evaluación y suite de humo
- [x] T-011 Traza por turno
- [x] T-012 Cliente web de una pantalla
- [x] T-013 Arranque con un comando, prueba de navegador y CI completa

---
### T-001 · Andamiaje del repositorio, Task, linters y CI   size:M  risk:MED
- **Implementa:** FR-31 · **Decisión:** ADR-0001
- **Depende de:** —
- **Leer antes:** CONTRIBUTING.md (Commands, Architecture rules) · docs/architecture.md §5 (reglas de frontera) · docs/quality-baseline.md §1.2 y §3
- **Tocar solo:** `go.mod`, `Taskfile.yml`, `.golangci.yml`, `.github/workflows/ci.yml`, `cmd/lorekeep/main.go`
- **No tocar:** `docs/**`, `README.md`, `CONTRIBUTING.md`, `.gitignore`
- **Interfaces:**
  - *Produce:* binario `lorekeep` con subcomando `version`; tareas de Task `lint`, `test`, `test:race`, `itest`, `cover`, `e2e`, `eval:smoke`, `eval`, `bench`, `audit`, `up` (las que dependen de componentes futuros imprimen `not available until T-0NN` y salen con 1)
- **Terminado cuando:**
  - [x] `go.mod` declara `module lorekeep`, la versión estable vigente de Go y `govulncheck` como herramienta (`tool golang.org/x/vuln/cmd/govulncheck`).
  - [x] `.golangci.yml` activa los linters de quality-baseline §1.2; `depguard` codifica las cuatro reglas de frontera de architecture §5 para todos los paquetes de `internal/` aunque aún no existan; `forbidigo` prohíbe `time.Now`, `time.Since`, `math/rand`, `crypto/rand` en `internal/{world,memory,lore,graph}` y `fmt.Print*` en `internal/`.
  - [x] Dado un archivo temporal en `internal/world/` que importa `net/http`, cuando corre `task lint`, entonces falla (se comprueba en local y el archivo no se sube).
  - [x] `ci.yml` tiene los trabajos `lint`, `test` (ubuntu y windows) y `race`; acciones fijadas por resumen de commit; `permissions: contents: read`; `go mod verify` antes de compilar.
  - [x] `go run ./cmd/lorekeep version` imprime la versión y sale con 0.
- **Verify:** `task lint && go run ./cmd/lorekeep version`
- **Fuera de alcance:** trabajos de CI de `itest`, `smoke`, `install`, `e2e`, `audit`, `cover` (T-013); web y eval (T-010, T-012)
- **Riesgo → mitigación:** reglas de `depguard` mal escritas que no bloquean nada → la prueba con el archivo temporal es parte de "Terminado cuando".

---
### T-002 · Contrato OpenAPI del esqueleto   size:S  risk:LOW
- **Implementa:** FR-1, FR-2, FR-4, FR-5, FR-6 · **Decisión:** ADR-0001
- **Depende de:** T-001
- **Leer antes:** docs/architecture.md §12 (API, eventos, envoltura de error, idempotencia)
- **Tocar solo:** `api/openapi.yaml`, `Taskfile.yml`
- **No tocar:** `internal/**`, `cmd/**`
- **Interfaces:**
  - *Produce:* `api/openapi.yaml` con `POST /v1/sessions`, `GET /v1/sessions/{id}/state`, `DELETE /v1/sessions/{id}`, `POST /v1/sessions/{id}/turns` (`text/event-stream`, eventos `decision`, `speech.delta`, `speech.replace`, `state`, `done`, `error`), `GET /v1/sessions/{id}/turns/{turn_id}`, `GET /v1/health`; esquema `ErrorEnvelope` con todos los códigos de architecture §12; seguridad `bearerAuth`
- **Terminado cuando:**
  - [x] Cada operación tiene un ejemplo de petición y de respuesta, incluida al menos una respuesta de error con la envoltura.
  - [x] El cuerpo de `POST /turns` es `{turn_id: uuid, character_id: string, text: string(maxLength 500)}`.
  - [x] `task lint:api` ejecuta el linter de OpenAPI (Redocly CLI, versión fijada en `Taskfile.yml`) y `task lint` lo incluye.
- **Verify:** `task lint:api`
- **Fuera de alcance:** `/actions`, `/budget`, `/replays`, `/debug/*` (T-033, T-067, T-069, T-042)
- **Riesgo → mitigación:** el contrato y los manejadores divergen → T-007 y T-009 validan respuestas contra este archivo.

---
### T-003 · Almacén de sesiones en SQLite   size:M  risk:HIGH
- **Implementa:** FR-1 · **Decisión:** ADR-0003 · TH-10, TH-11
- **Depende de:** T-001
- **Leer antes:** docs/adr/ADR-0003-sqlite-por-sesion.md · docs/architecture.md §7 · docs/security-baseline.md TH-10, TH-11
- **Tocar solo:** `internal/session/store.go`, `internal/session/store_test.go`, `internal/session/migrations/session/0001_init.sql`, `internal/session/migrations/app/0001_init.sql`
- **No tocar:** cualquier otro paquete de `internal/`
- **Interfaces:**
  - *Produce:* `session.OpenStore(dataDir string) (*Store, error)` · `(*Store) Create(ctx context.Context, opts CreateOpts) (*Session, string, error)` (devuelve el token en claro una sola vez) · `(*Store) Open(ctx context.Context, id, token string) (*Session, error)` · `(*Store) Delete(ctx context.Context, id string) error` · `(*Store) AppDB() *sql.DB` · `(*Session) ID() string` · `(*Session) Tx(ctx context.Context, fn func(*sql.Tx) error) error` · `session.ErrNotFound` · `CreateOpts{Mode string; Arm json.RawMessage; Seed int64; WorldHash string; IPHash string}`
- **Terminado cuando:**
  - [x] La migración de sesión crea `character_state`, `item_state`, `flag`, `clock`, `edge`, `world_event`, `plan_block` y `turn` según el diagrama de architecture §7; la global crea `session` e `incident`. Migraciones embebidas y numeradas.
  - [x] Identificador y token de 256 bits aleatorios; en `app.db` solo se guarda el resumen SHA-256 del token.
  - [x] Dado un identificador válido con token incorrecto, cuando se llama a `Open`, entonces devuelve `ErrNotFound`, igual que para un identificador inexistente.
  - [x] Prueba de aislamiento de ADR-0003: se crean dos sesiones, se escribe en una y el archivo de la otra conserva tamaño y suma de comprobación.
  - [x] Tras `Delete`, no queda en `dataDir` ningún archivo cuyo nombre contenga el identificador.
  - [x] WAL y `synchronous=NORMAL`; controlador `modernc.org/sqlite` (línea añadida al registro de dependencias de docs/adr/README.md).
- **Verify:** `go test ./internal/session/... -count=1`
- **Fuera de alcance:** límites por sesión y por IP (T-066), recolector (T-068), turnos (T-006, T-017)
- **Riesgo → mitigación:** comparar tokens con `==` filtra por tiempo → comparación de resúmenes en tiempo constante.

---
### T-004 · Núcleo del motor de reglas   `[P]`  size:M  risk:HIGH
- **Implementa:** FR-3, FR-19 · **Decisión:** ADR-0002
- **Depende de:** T-001
- **Leer antes:** docs/architecture.md §1, §7, §11 · docs/testing-strategy.md §5
- **Tocar solo:** `internal/world/types.go`, `internal/world/apply.go`, `internal/world/catalog.go`, `internal/world/visible.go`, `internal/world/apply_test.go`
- **No tocar:** cualquier otro paquete
- **Interfaces:**
  - *Produce:* tipos `EntityID`, `PlaceID`, `ItemID`, `LoreID` (string) · `Definition` (lugares con contigüidad, personajes, objetos con `Takeable`) · `State{World *Definition; Minute int; Positions map[EntityID]PlaceID; Holders map[ItemID]Holder; Flags map[string]string; Trust map[Edge]int; Knows map[EntityID]map[LoreID]bool; Plans map[EntityID][]PlanBlock; Turn TurnScope}` · `Action{Type ActionType; Actor EntityID; Place PlaceID; Item ItemID; To, Target EntityID; Delta int; Lore LoreID; Block, Blocks int}` · `Event{Type EventType; Actor EntityID; Place PlaceID; Minute int; Payload map[string]string}` · `Rejection{Code RejectionCode; Precondition string}` · `Apply(s State, a Action) (State, []Event, *Rejection)` · `CheckInvariants(s State) error` · `Visible(s State, viewer EntityID) View` · `DecisionSchema(s State, actor EntityID) json.RawMessage` (enumerados de tipos e identificadores válidos del turno, derivados del catálogo) · constante `Player EntityID = "player"`
- **Terminado cuando:**
  - [x] Pruebas escritas antes que el código (rojo visto) para `move_to` y `end_conversation` con las precondiciones de architecture §11, salvo el acceso por marea (T-022).
  - [x] Cada código de rechazo usado (`UNKNOWN_ACTION`, `UNKNOWN_ENTITY`, `NOT_ALLOWED_FOR_ACTOR`, `PRECONDITION_FAILED` con el nombre de la precondición) tiene una fila en la prueba de tabla.
  - [x] Un rechazo devuelve el estado de entrada sin cambios; `Apply` no modifica los mapas que recibe (copia al escribir).
  - [x] `CheckInvariants` comprueba los invariantes 1, 2, 3 y 5 de architecture §11.
  - [x] `Visible` devuelve lugar, personajes presentes, objetos que lleva y ve, hora de juego (FR-2; el diario llega en T-052).
  - [x] `catalog.go` es el registro único de acciones (tipo, actores permitidos, argumentos, función que la aplica); `Apply` despacha por él y `DecisionSchema` se genera de él.
  - [x] `DecisionSchema` produce un esquema JSON con `actions` de 0 a 2 elementos y `mood` de seis valores (architecture §11); prueba que añade una acción al catálogo de prueba y la encuentra en el esquema.
- **Verify:** `go test ./internal/world/... -count=1`
- **Fuera de alcance:** objetos (T-018), reglas (T-019), confianza y lore (T-020), reloj (T-022)
- **Riesgo → mitigación:** mapas compartidos entre estados rompen la pureza → prueba que muta la salida y comprueba que la entrada no cambió.

---
### T-005 · Carga del mundo y datos mínimos   size:S  risk:LOW
- **Implementa:** FR-1, FR-12 · **Decisión:** ADR-0001
- **Depende de:** T-004
- **Leer antes:** docs/world/world-bible.md §3, §4, §10
- **Tocar solo:** `internal/world/load.go`, `internal/world/load_test.go`, `worlddata/places.yaml`, `worlddata/start.yaml`, `worlddata/characters/maren.yaml`
- **No tocar:** `internal/world/apply.go`, cualquier otro paquete
- **Interfaces:**
  - *Consume:* tipos de T-004
  - *Produce:* `Load(fsys fs.FS) (*Definition, error)` · `NewState(def *Definition) State` · `Definition.ContentHash string` (SHA-256 de los archivos leídos en orden)
- **Terminado cuando:**
  - [x] `places.yaml` tiene `relay_hall` y `causeway_head` contiguos; `characters/maren.yaml` tiene nombre, oficio y una tarjeta de persona corta en inglés; `start.yaml` pone a `player` y `maren` en `relay_hall` y el reloj en el minuto 720.
  - [x] `Load` lee solo del `fs.FS` recibido (sin `os.Open`) y falla con un error que nombra archivo y campo ante un identificador de lugar desconocido.
  - [x] Dos llamadas sobre los mismos archivos dan el mismo `ContentHash`; cambiar un byte lo cambia.
  - [x] `gopkg.in/yaml.v3` anotado en el registro de dependencias.
- **Verify:** `go test ./internal/world/... -count=1 -run TestLoad`
- **Fuera de alcance:** objetos, relaciones, horarios, reglas, variantes y validación (T-025); el mundo completo (T-027)
- **Riesgo → mitigación:** el esqueleto se vuelve el mundo real por inercia → el contenido completo es otra tarea y este archivo se sustituye allí.

---
### T-006 · Persistencia del estado del mundo y de los turnos   size:S  risk:HIGH
- **Implementa:** FR-1, FR-19 · **Decisión:** ADR-0003 · regla 1 de CONTRIBUTING
- **Depende de:** T-003, T-005
- **Leer antes:** docs/architecture.md §5 (quién persiste) · docs/quality-baseline.md FF-9
- **Tocar solo:** `internal/session/worldstate.go`, `internal/mind/persist.go`, `internal/mind/persist_test.go`, `internal/archtest/archtest_test.go`
- **No tocar:** `internal/world/**`, `internal/session/store.go`
- **Interfaces:**
  - *Consume:* `session.Session.Tx`, `world.State`, `world.Event`
  - *Produce:* `session.WorldRows` (filas planas, sin tipos de `world`) · `session.SaveWorld(tx *sql.Tx, rows WorldRows) error` · `session.LoadWorld(tx *sql.Tx) (WorldRows, error)` · `session.AppendEvents(tx *sql.Tx, turnID string, events []EventRow) error` · `session.SaveTurn(tx *sql.Tx, t TurnRow) error` · `session.GetTurn(tx *sql.Tx, id string) (TurnRow, bool, error)` · `mind.SaveState(tx *sql.Tx, s world.State, events []world.Event, turnID string) error` · `mind.LoadState(tx *sql.Tx, def *world.Definition) (world.State, error)`
- **Terminado cuando:**
  - [x] Ida y vuelta: `LoadState(SaveState(s)) == s` para el estado inicial del esqueleto y para uno con objetos, banderas, confianza, `knows` y bloques de plan.
  - [x] Estado y eventos de un turno se escriben en una sola transacción; si falla la escritura de eventos, el estado no cambia.
  - [x] `internal/archtest` falla si aparece SQL que escribe `character_state`, `item_state`, `flag`, `clock`, `edge` o `plan_block` fuera de `internal/session/worldstate.go`, o una llamada a `session.SaveWorld` fuera de `internal/mind/persist.go` (FF-9).
- **Verify:** `go test ./internal/mind/... ./internal/archtest/... -count=1`
- **Fuera de alcance:** memorias (T-023), diario (T-052)
- **Riesgo → mitigación:** `world_event` debe ser de solo inserción → `archtest` prohíbe también `UPDATE` y `DELETE` sobre esa tabla.

---
### T-007 · API de sesiones, estado y salud   size:M  risk:HIGH
- **Implementa:** FR-1, FR-2 · **Decisión:** ADR-0001 · TH-10, AB-5 · controles de aplicación de security-baseline §9
- **Depende de:** T-002, T-006
- **Leer antes:** docs/architecture.md §12, §14 · docs/security-baseline.md §9 (Aplicación)
- **Tocar solo:** `internal/api/server.go`, `internal/api/errors.go`, `internal/api/sessions.go`, `internal/api/sessions_test.go`
- **No tocar:** `api/openapi.yaml` (salvo corregir un error del contrato, anotado en el commit), `internal/world/**`
- **Interfaces:**
  - *Consume:* `session.Store`, `mind.SaveState`, `mind.LoadState`, `world.NewState`, `world.Visible`
  - *Produce:* `api.Deps{Store *session.Store; World *world.Definition; Mode string}` · `api.New(d Deps) http.Handler` · `api.writeError(w http.ResponseWriter, status int, code, msg string, details map[string]any)`
- **Terminado cuando:**
  - [x] `POST /v1/sessions`, `GET /v1/sessions/{id}/state`, `DELETE /v1/sessions/{id}` y `GET /v1/health` responden según `api/openapi.yaml`; las pruebas validan cada respuesta contra el contrato (biblioteca de validación OpenAPI anotada en el registro de dependencias).
  - [x] Toda ruta de sesión exige `Authorization: Bearer`; sin cabecera, 401 `UNAUTHORIZED`; token incorrecto, 404 `SESSION_NOT_FOUND` idéntico al de sesión inexistente (AB-5).
  - [x] Cuerpo con campo desconocido, tipo incorrecto o mayor de 8 KB: 400 `INVALID_REQUEST`; ningún error expone trazas de pila ni rutas.
  - [x] Sin cabecera CORS para orígenes distintos del propio.
- **Verify:** `go test -tags=integration ./internal/api/... -count=1`
- **Fuera de alcance:** turnos (T-009), límites públicos (T-066), cabeceras de seguridad (T-071)
- **Riesgo → mitigación:** respuestas que difieren por existencia de sesión → prueba que compara byte a byte los dos 404.

---
### T-008 · Puerto de modelo, adaptador simulado y suite de contrato   `[P]`  size:S  risk:MED
- **Implementa:** FR-22 · **Decisión:** ADR-0005, AD-5
- **Depende de:** T-001
- **Leer antes:** docs/adr/ADR-0005-inferencia-local-primero.md (notas de implementación) · docs/architecture.md §15 AD-5
- **Tocar solo:** `internal/llm/llm.go`, `internal/llm/fake.go`, `internal/llm/llmtest/contract.go`, `internal/llm/fake_test.go`
- **No tocar:** cualquier otro paquete
- **Interfaces:**
  - *Produce:* `llm.Message{Role, Content string}` · `llm.ChatRequest{Messages []Message; Schema json.RawMessage; MaxTokens int; Temperature float64; Seed int64; Priority Priority}` · `llm.ChatResult{Text string; PromptTokens, CompletionTokens int; TTFT, Total time.Duration; Model string}` · `type Client interface{ Chat(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResult, error) }` · `llm.NewFake(s FakeScript) Client` · `llm.DefaultFakeScript() FakeScript` · `llmtest.Run(t *testing.T, newClient func(t *testing.T) llm.Client)`
- **Terminado cuando:**
  - [x] El simulado decide su respuesta solo a partir del guion y del contenido del prompt: con `Schema`, devuelve JSON conforme; sin él, texto en varios fragmentos.
  - [x] Si el texto del jugador contiene `[[propose:<tipo>:<arg>:<arg>]]`, el simulado propone esa acción (lo usan humo, pruebas de integración y e2e); si contiene `[[delay:<ms>]]`, espera respetando la cancelación.
  - [x] Tokens simulados deterministas: `ceil(len(texto)/4)`.
  - [x] `llmtest.Run` comprueba: fragmentos múltiples, salida conforme al esquema, cancelación por contexto en menos de 200 ms, tokens de entrada y salida mayores que cero. Pasa contra el simulado.
- **Verify:** `go test ./internal/llm/... -count=1 -run TestContract`
- **Fuera de alcance:** Ollama (T-014), planificador (T-034), proveedor alojado (T-041)
- **Riesgo → mitigación:** el simulado acaba probando que el simulado funciona → las pruebas de `mind` afirman sobre el estado y la traza, nunca sobre lo que el simulado recibió.

---
### T-009 · Turno en dos fases con flujo SSE   size:L  risk:HIGH
- **Implementa:** FR-4, FR-19, FR-20 · **Decisión:** ADR-0002, AD-6
- **Depende de:** T-007, T-008
- **Leer antes:** docs/adr/ADR-0002-turno-en-dos-fases.md · docs/architecture.md §6, §11 (formato de la decisión) · docs/prd.md AC-1, AC-2
- **Tocar solo:** `internal/mind/turn.go`, `internal/mind/prompts.go`, `internal/api/server.go`, `internal/api/turns.go`, `internal/api/turns_test.go`
- **No tocar:** `internal/world/**`, `internal/session/**`
- **Interfaces:**
  - *Consume:* `world.Apply`, `world.DecisionSchema`, `mind.SaveState`, `session.SaveTurn`, `llm.Client`
  - *Produce:* campo `Mind *mind.Mind` en `api.Deps` · `mind.Deps{World *world.Definition; LLM llm.Client}` · `mind.New(d Deps) *Mind` · `(*Mind) Turn(ctx context.Context, sess *session.Session, in TurnInput, emit func(StreamEvent)) (TurnResult, error)` · `TurnInput{TurnID, CharacterID, Text string}` · `StreamEvent{Type string; Data any}` · `mind.PromptVersion = "p-001"`
- **Terminado cuando:**
  - [x] Llamada de decisión con esquema derivado del catálogo, temperatura 0, ≤ 60 tokens; cada propuesta pasa por `world.Apply`; estado y eventos se persisten en una transacción; luego la llamada de habla, ≤ 120 tokens, recibe aplicadas y rechazadas con su motivo.
  - [x] El evento `decision` se emite antes del primer `speech.delta`; después `state` y `done` (AC-1).
  - [x] Personaje ausente: 409 `CHARACTER_NOT_PRESENT` y el simulado no recibe ninguna llamada (AC-2).
  - [x] Función de aptitud de ADR-0002: con el simulado proponiendo una acción imposible, el estado no cambia, el rechazo está en el evento `decision` y el prompt de habla contiene el motivo.
  - [x] El texto del jugador entra al prompt dentro de un bloque delimitado, atribuido al viajero, truncado a 300 caracteres y sin caracteres de control (AD-6).
  - [x] Las respuestas SSE se validan contra `api/openapi.yaml`.
- **Verify:** `go test -tags=integration ./internal/api/... -count=1 -run TestTurn`
- **Fuera de alcance:** idempotencia (T-017), traza (T-011), memoria y lore en el prompt (T-038), tiempos máximos (T-035)
- **Riesgo → mitigación:** el esquema se escribe a mano y diverge del catálogo → se toma siempre de `world.DecisionSchema` (T-004).

---
### T-010 · Arnés de evaluación y suite de humo   size:M  risk:MED
- **Implementa:** FR-25, FR-26 · **Decisión:** ADR-0001 · AC-11
- **Depende de:** T-009
- **Leer antes:** docs/evaluation-plan.md §1, §2 (`smoke`), §3 (formato) · docs/quality-baseline.md §1.4
- **Tocar solo:** `eval/pyproject.toml`, `eval/src/lorekeep_eval/client.py`, `eval/src/lorekeep_eval/cli.py`, `eval/suites/smoke/smoke.yaml`, `eval/tests/test_client.py`, `Taskfile.yml`
- **No tocar:** `internal/**`, `api/openapi.yaml`
- **Interfaces:**
  - *Consume:* API de T-007 y T-009
  - *Produce:* paquete `lorekeep_eval` con el comando `lorekeep-eval smoke [--twice]` · `client.Client(base_url).create_session() -> Session` · `Session.turn(character_id, text, turn_id=None) -> TurnTranscript` (eventos SSE en orden, tiempo al primer `speech.delta` y a `done` medidos en el cliente)
- **Terminado cuando:**
  - [x] `smoke` compila el binario en `bin/`, lo arranca con `LOREKEEP_MODE=eval`, `--provider fake`, `LOREKEEP_DATA_DIR` temporal y un puerto libre de 127.0.0.1, espera `/v1/health`, ejecuta `smoke.yaml` y apaga el servidor.
  - [x] Escribe `metrics.json` (claves ordenadas, solo valores deterministas: turnos, propuestas, rechazos, tokens) y `timings.json` aparte.
  - [x] `--twice` corre dos veces y sale con 1 si los dos `metrics.json` difieren en un byte.
  - [x] `task lint` incluye `ruff check`, `ruff format --check` y `mypy --strict src`; `task test` incluye `pytest -m "not integration"`; `task eval:smoke` corre `lorekeep-eval smoke --twice`; dependencias (`httpx`, `pydantic`, `pyyaml`, `pytest`, `ruff`, `mypy`, `pip-audit`) en el registro.
- **Verify:** `task eval:smoke`
- **Fuera de alcance:** suites de calidad, jueces, generadores (M3 en adelante)
- **Riesgo → mitigación:** orden de iteración de diccionarios o flotantes con más decimales rompen la igualdad → serialización con claves ordenadas y redondeo fijo.

---
### T-011 · Traza por turno   size:S  risk:MED
- **Implementa:** FR-23 · **Decisión:** ADR-0001 · FF-3
- **Depende de:** T-009
- **Leer antes:** docs/architecture.md §7 (tabla `trace`) · docs/quality-baseline.md §6
- **Tocar solo:** `internal/trace/trace.go`, `internal/session/migrations/app/0002_trace.sql`, `internal/mind/turn.go`, `internal/api/trace_test.go`, `cmd/lorekeep/trace.go`
- **No tocar:** `internal/world/**`, `internal/llm/**`
- **Interfaces:**
  - *Produce:* `trace.Start(turnID string) *Span` · `(*Span) Mark(stage Stage)` · `(*Span) Finish(t TurnTrace) TurnTrace` · `trace.Record(ctx context.Context, db *sql.DB, t TurnTrace) error` · subcomando `lorekeep trace stats --since <duración>`
- **Terminado cuando:**
  - [x] Cada turno escribe una fila con todas las columnas de `trace` de architecture §7; en modo `public` no se guarda texto.
  - [x] `TestTraceComplete`: tras tres turnos con el simulado, tres filas sin columnas nulas, con `prompt_version` y `arm` (FF-3).
  - [x] `trace stats` imprime p50 y p95 por etapa calculados sobre las muestras, conteo por estado y tokens por turno.
- **Verify:** `go test -tags=integration ./internal/api/... -count=1 -run TestTraceComplete`
- **Fuera de alcance:** registro estructurado y redacción por modo (T-070)
- **Riesgo → mitigación:** tiempos tomados en sitios distintos para cada etapa → un solo `Span` creado al entrar en `Turn` y marcado en cada etapa.

---
### T-012 · Cliente web de una pantalla   size:M  risk:MED
- **Implementa:** FR-2, FR-4 · **Decisión:** ADR-0001 · TH-12
- **Depende de:** T-009
- **Leer antes:** docs/prd.md (flujos de experiencia 1 y 2) · docs/quality-baseline.md §1.3
- **Tocar solo:** `web/**` creado con la plantilla `react-ts` de Vite (incluye `package.json`, `pnpm-lock.yaml`, configuración de Vite, TypeScript y ESLint), `web/src/turnStream.ts`, `web/src/turnStream.test.ts`, `web/src/App.tsx`, `web/src/api.ts`; `Taskfile.yml`
- **No tocar:** `internal/**`, `api/openapi.yaml`
- **Interfaces:**
  - *Produce:* `turnStream.reduce(state: TurnView, event: ServerEvent): TurnView` · `api.createSession(): Promise<SessionHandle>` · `api.sendTurn(h: SessionHandle, characterId: string, text: string, onEvent: (e: ServerEvent) => void): Promise<void>`
- **Terminado cuando:**
  - [x] La pantalla muestra lugar, hora y personajes presentes; permite elegir personaje, escribir (máximo 500 caracteres) y ver el habla por fragmentos.
  - [x] Las acciones aplicadas y rechazadas del evento `decision` aparecen como líneas de sistema separadas del habla; `speech.replace` sustituye el texto mostrado.
  - [x] Toda salida del modelo se pinta como nodo de texto; prueba de componente con una respuesta que contiene `<script>` comprueba que no hay elemento creado (TH-12).
  - [x] `turnStream.test.ts` cubre cada tipo de evento y el orden `decision` → `speech.delta` → `state` → `done`, y un `error` a mitad.
  - [x] `task lint` incluye `pnpm -C web lint` y `pnpm -C web typecheck`; `task test` incluye `pnpm -C web test`.
- **Verify:** `pnpm -C web install --frozen-lockfile && pnpm -C web test && pnpm -C web typecheck`
- **Fuera de alcance:** botones de acción, diario, avisos de tope y reproducción (T-072)
- **Riesgo → mitigación:** lógica de eventos repartida en componentes → `turnStream.ts` es el único intérprete (CONTRIBUTING).

---
### T-013 · Arranque con un comando, prueba de navegador y CI completa   size:M  risk:MED
- **Implementa:** FR-31 · **Decisión:** ADR-0001 · FF-1, FF-14
- **Depende de:** T-010, T-011, T-012
- **Leer antes:** docs/architecture.md §2 (instalabilidad) · docs/quality-baseline.md §3.2
- **Tocar solo:** `internal/api/static.go`, `cmd/lorekeep/main.go`, `web/e2e/turn.spec.ts`, `web/playwright.config.ts`, `.github/workflows/ci.yml`
- **No tocar:** `internal/mind/**`, `internal/world/**`
- **Interfaces:**
  - *Produce:* subcomando `lorekeep serve [--provider fake|ollama|openaicompat] [--smoke]`; `--smoke` arranca, crea una sesión, juega un turno con el simulado, comprueba `done` y sale con 0
- **Terminado cuando:**
  - [x] El servidor sirve `web/dist` en `/` desde el mismo origen que la API.
  - [x] `task up -- --provider fake` abre la pantalla jugable en `127.0.0.1:8787`.
  - [x] `web/e2e/turn.spec.ts`: crear sesión, hablar con Maren con `[[propose:end_conversation]]`, ver la línea de sistema y después el habla. `task e2e` la corre con el servidor en modo simulado.
  - [x] CI añade los trabajos `itest`, `smoke`, `install` (clon limpio y `task up -- --provider fake --smoke` con límite de 120 s en el paso), `e2e`, `audit` y `cover` (sin umbrales hasta M2).
  - [ ] Esos trabajos son comprobaciones requeridas en `main` (protección de rama: pendiente hasta que el repositorio tenga remoto).
- **Verify:** `task up -- --provider fake --smoke && task e2e`
- **Fuera de alcance:** imagen de contenedor (T-071)
- **Riesgo → mitigación:** el trabajo `install` mide también la instalación de herramientas → el límite de 120 s se aplica solo al paso de arranque.

**Salida de M0:** L1 a L4 en verde en CI; un turno visible en la pantalla, en la traza y en `metrics.json`; velocidad medida (horas reales por tarea) anotada en [README.md](README.md#capacidad).

---

## M1 — Supuesto más riesgoso: modelo local en 8 GB (objetivo 2026-12-20)

- [x] T-014 Adaptador de Ollama
- [x] T-015 Banco de decisión
- [ ] T-075 Rehacer el formato de la decisión
- [ ] T-016 Correr el banco y fijar el modelo predeterminado

---
### T-014 · Adaptador de Ollama   size:M  risk:HIGH
- **Implementa:** FR-22 · **Decisión:** ADR-0005
- **Depende de:** T-008
- **Leer antes:** docs/architecture.md §13 · docs/adr/ADR-0005-inferencia-local-primero.md
- **Tocar solo:** `internal/llm/ollama.go`, `internal/llm/ollama_test.go`, `internal/llm/testdata/ollama/` (respuestas grabadas), `cmd/lorekeep/main.go`
- **No tocar:** `internal/llm/llm.go`, `internal/mind/**`
- **Interfaces:**
  - *Produce:* `llm.NewOllama(cfg OllamaConfig) Client` · `OllamaConfig{BaseURL, Model string; NumCtx int; HTTP *http.Client}`
- **Terminado cuando:**
  - [x] Chat nativo en flujo con `format` (esquema) cuando la petición trae `Schema`; `num_ctx` 4.096; semilla y temperatura de la petición; razonamiento previo de Qwen3 desactivado como indica architecture §13.
  - [x] `ChatResult` trae tokens de entrada y salida, TTFT y total, tomados de la respuesta del servidor; los tiempos de evaluación del prompt quedan disponibles para el banco.
  - [x] `llmtest.Run` pasa contra un servidor `httptest` que reproduce las respuestas grabadas.
  - [x] Prueba `live` que hace una llamada real con esquema a `qwen3:8b`; `serve --provider ollama` juega un turno real en la pantalla.
- **Verify:** `go test ./internal/llm/... -count=1 -run TestContract && go test -tags=live ./internal/llm/... -count=1 -run TestOllamaLive`
- **Fuera de alcance:** embeddings (T-030), herramientas nativas (T-056)
- **Riesgo → mitigación:** formato de flujo distinto al grabado → las grabaciones se generan con la prueba `live`, no a mano.

---
### T-015 · Banco de decisión   size:L  risk:HIGH
- **Implementa:** FR-23 · **Decisión:** ADR-0002, ADR-0005 · experimento del supuesto más riesgoso (PRD) · FF-6
- **Depende de:** T-014
- **Leer antes:** docs/prd.md (supuesto más riesgoso y su umbral) · docs/evaluation-plan.md §2 (`bench`) · docs/architecture.md §6 (presupuestos)
- **Tocar solo:** `cmd/lorekeep/bench.go`, `cmd/lorekeep/bench_test.go`, `eval/bench/prompts.yaml`, `Taskfile.yml`
- **No tocar:** `internal/**`
- **Interfaces:**
  - *Consume:* `llm.NewOllama`, `world.DecisionSchema`
  - *Produce:* `lorekeep bench --model <tag> | --from-lock <ruta> [--check] [--out <ruta>]`
- **Terminado cuando:**
  - [x] `prompts.yaml`: 6 contextos de unos 2.000 tokens (uno por personaje de la biblia, con persona, escena, memorias y lore de ejemplo en las proporciones de architecture §6) × 10 frases del jugador = 60 prompts, cada uno con los identificadores válidos y si exige acción.
  - [x] Por prompt mide: esquema válido, acción semánticamente válida, decisión TTFT y total, TTFT de la llamada de habla con el mismo prefijo, tokens/s del habla y tiempo de evaluación del prompt en la segunda llamada (A-4); muestrea `nvidia-smi` cada 200 ms para el pico de VRAM.
  - [x] Mide la relación caracteres/token real del modelo (TD-2).
  - [x] `--check` sale con 1 si no se cumplen los umbrales del PRD: ≥ 99 % esquema válido, ≥ 90 % semánticamente válidas, decisión p95 ≤ 1,8 s, habla ≥ 25 tokens/s, pico ≤ 7,5 GB.
  - [x] `bench_test.go` prueba el cálculo de percentiles y de validez con el simulado.
- **Verify:** `go test ./cmd/lorekeep/... -count=1 -run TestBench`
- **Fuera de alcance:** elegir el modelo (T-016)
- **Riesgo → mitigación:** prompts del banco poco representativos → las proporciones salen del presupuesto de architecture §6 y se revisan en T-038 contra prompts reales.

---
### T-075 · Rehacer el formato de la decisión   size:M  risk:HIGH
- **Implementa:** FR-19, FR-22 · **Decisión:** ADR-0002 · Q-15
- **Depende de:** T-015
- **Leer antes:** docs/open-questions.md Q-15 · docs/adr/ADR-0002-turno-en-dos-fases.md · `eval/results/bench/*.json` (filas con `semantic_valid: false`)
- **Tocar solo:** `internal/world/catalog.go`, `internal/world/apply_test.go`, `internal/mind/prompts.go`, `internal/mind/turn.go`, `internal/mind/turn_test.go`, `eval/bench/prompts.yaml`, `cmd/lorekeep/benchset.go`, `cmd/lorekeep/benchscore.go`, `cmd/lorekeep/bench_test.go`, `docs/architecture.md` (§11, Formato de la decisión), `internal/llm/fake.go` y `internal/llm/fake_test.go` (solo si el simulado no lee el esquema nuevo), `api/openapi.yaml` (solo si cambia el evento `decision`)
- **No tocar:** `internal/world/apply.go`, `internal/session/**`
- **Terminado cuando:**
  - [ ] El esquema de decisión pide el ánimo antes que las acciones (orden de propiedades estable, no el de las claves ordenadas de `encoding/json`) y ofrece una forma explícita de no actuar que el motor no aplica ni registra como evento.
  - [ ] Las instrucciones de decisión de `mind` y del banco son el mismo texto, con `PromptVersion` y `version` del banco nuevos.
  - [ ] `bench_test.go` cubre que no actuar cuenta como válido en una frase sin acción y como inválido en una que pide una.
  - [ ] El banco completo con `qwen3:8b` acierta al menos la mitad de las frases de cada clase (sin acción, `move_to`, `end_conversation`); las tres cifras van en el commit, declaradas con GPU compartida si lo está.
- **Verify:** `go test ./... -count=1 && go test -tags=integration ./internal/api/... -count=1`
- **Fuera de alcance:** fijar el modelo (T-016), la acción `wait` del jugador (T-020)
- **Riesgo → mitigación:** cambiar el formato sin mejorar la validez → si el banco no alcanza la mitad en alguna clase, se anota en Q-15 y T-016 aplica el plan B de R-2 tal como está escrito.

---
### T-016 · Correr el banco y fijar el modelo predeterminado   size:S  risk:HIGH
- **Implementa:** FR-22 · **Decisión:** ADR-0005 · R-2, A-2, A-4
- **Depende de:** T-015, T-075
- **Leer antes:** docs/prd.md R-2 (plan B en orden) · docs/adr/ADR-0005-inferencia-local-primero.md
- **Tocar solo:** `eval/results/bench/*.json`, `eval/models.lock.json`, `docs/prd.md` (columna Resultado del experimento), `docs/adr/ADR-0005-inferencia-local-primero.md` (línea de estado), `docs/open-questions.md`
- **No tocar:** código
- **Terminado cuando:**
  - [ ] Banco corrido con `qwen3:8b`, `qwen3:4b` y las variantes de `gemma4` que quepan; un JSON por modelo con GPU, versión de Ollama y fecha.
  - [ ] O un candidato cumple los umbrales y queda como predeterminado, o se aplica el plan B de R-2 en su orden y se registra cada intento; si nada alcanza, se abre ADR-0006 con el reencuadre "local frente a alojado".
  - [ ] `models.lock.json` fija cada modelo usado por resumen (de `/api/tags` de Ollama), licencia y relación caracteres/token.
  - [ ] Resultado de A-4 (reutilización del prefijo) anotado; si falla, se aplica el riesgo de ADR-0002 y se anota en `open-questions.md`.
- **Verify:** `task bench -- --from-lock eval/models.lock.json --check`
- **Fuera de alcance:** comparación completa de modelos (T-064)
- **Riesgo → mitigación:** elegir el modelo que "se siente mejor" → la decisión es la regla escrita antes de correr.

**Salida de M1:** modelo predeterminado fijado con cifras, o reencuadre registrado. Si M0 y M1 tardaron más de 1,3 veces lo estimado, se aplica la regla de replanificación de [README.md](README.md#capacidad).

---

## M2 — Cimientos (objetivo 2027-01-10, cierra el lote 1)

Bloqueante: ninguna tarea de M3 en adelante empieza hasta que M2 esté completo.

- [x] T-017 Idempotencia y turno en curso
- [x] T-018 Entregar y tomar objetos
- [x] T-019 Gramática de reglas, acceso y disparadores
- [x] T-020 Confianza, compartir lore, compromisos y esperar
- [x] T-021 Prueba de propiedades de los invariantes
- [x] T-022 Reloj, bloques de marea, horarios y percepción
- [x] T-023 Flujo de memoria e importancia
- [x] T-024 Observaciones desde los eventos del turno
- [x] T-025 Formato completo del mundo y su validador
- [x] T-026 Carga y validación del lore
- [x] T-027 Contenido: lugares, objetos, personajes, horarios, reglas
- [x] T-028 Contenido: lore del misterio
- [x] T-029 Contenido: lore común
- [x] T-030 Puerto de embeddings y top-k exacto
- [x] T-031 Construcción del índice del mundo
- [x] T-032 Grafo de relaciones
- [x] T-033 Acciones deterministas del jugador

---
### T-017 · Idempotencia y turno en curso   size:M  risk:HIGH
- **Implementa:** FR-5, FR-6 · **Decisión:** ADR-0003 · AC-3
- **Depende de:** T-009
- **Leer antes:** docs/architecture.md §12 (contrato de idempotencia) · docs/prd.md AC-3
- **Tocar solo:** `internal/session/turns.go`, `internal/session/turns_test.go`, `internal/api/turns.go`, `internal/api/turns_test.go`
- **No tocar:** `internal/mind/**`, `internal/world/**`
- **Interfaces:**
  - *Consume:* `session.SaveTurn`, `session.GetTurn`
  - *Produce:* `(*Session) BeginTurn(ctx context.Context, turnID, bodyHash string) (*TurnRow, error)` (devuelve la fila guardada si ya terminó con el mismo cuerpo) · `session.ErrTurnInProgress` · `session.ErrTurnIDConflict` · `GET /v1/sessions/{id}/turns/{turn_id}`
- **Terminado cuando:**
  - [x] Segundo turno con otro identificador mientras uno corre: 409 `TURN_IN_PROGRESS`.
  - [x] Mismo identificador y mismo cuerpo ya terminado: resultado guardado como JSON, sin flujo y sin llamar al simulado; el contador de turnos no cambia.
  - [x] Mismo identificador y cuerpo distinto: 409 `TURN_ID_CONFLICT`.
  - [x] Propiedad de idempotencia de testing-strategy §2 con `rapid`.
- **Verify:** `go test ./internal/session/... -count=1 -run 'TestBeginTurn' && go test -tags=integration ./internal/api/... -count=1 -run 'TestTurnIdempotency|TestTurnInProgress'`
- **Fuera de alcance:** idempotencia de acciones del jugador (T-033)
- **Riesgo → mitigación:** carrera entre dos peticiones simultáneas → cerrojo por sesión en memoria además del estado `running` en la tabla; prueba con dos gorutinas.

---
### T-018 · Entregar y tomar objetos   size:S  risk:HIGH
- **Implementa:** FR-19, FR-3 · **Decisión:** ADR-0002 · AC-8
- **Depende de:** T-004
- **Leer antes:** docs/architecture.md §11 (tabla de acciones)
- **Tocar solo:** `internal/world/items.go`, `internal/world/items_test.go`, `internal/world/catalog.go` (solo el registro de las dos acciones)
- **No tocar:** `internal/world/types.go`, `internal/world/apply.go`
- **Terminado cuando:**
  - [x] Pruebas primero para `give_item` y `take_item` con cada precondición de architecture §11 y una fila por código de rechazo.
  - [x] Dado un `item_id` inexistente, `UNKNOWN_ENTITY` y estado sin cambios (AC-8).
  - [x] Eventos `item_given` e `item_taken` con actor, lugar y destinatario.
- **Verify:** `go test ./internal/world/... -count=1 -run 'TestGiveItem|TestTakeItem'`
- **Fuera de alcance:** reglas de entrega de `rules.yaml` (T-019)

---
### T-019 · Gramática de reglas, acceso y disparadores   size:M  risk:HIGH
- **Implementa:** FR-21 · **Decisión:** ADR-0002 · AC-9, AB-1 · Q-4, Q-5
- **Depende de:** T-018
- **Leer antes:** docs/architecture.md §11 (condiciones de la historia) · docs/world/world-bible.md §8
- **Tocar solo:** `internal/world/rules.go`, `internal/world/rules_test.go`, `internal/world/items.go`, `internal/world/apply.go` (solo la aplicación de disparadores tras cada evento)
- **No tocar:** `worlddata/**` (el contenido llega en T-027)
- **Interfaces:**
  - *Produce:* `ParsePredicate(src string) (Predicate, error)` · `(Predicate) Eval(s State, b Bindings) bool` · `(Predicate) String() string` · `Bindings{Self, Actor, Recipient EntityID}` · `Definition.Rules{Give map[ItemID]Predicate; Access map[PlaceID]Predicate; Triggers []Trigger}` · `Trigger{Event EventType; Item ItemID; Actor EntityID; To []EntityID; Lore LoreID; SetFlag string}`
- **Terminado cuando:**
  - [x] Gramática cerrada: `trust(a, b) <op> n`, `flag(x)`, `holds(e, i)`, `tide(low|high)`, `and`; variables `self`, `actor`, `recipient`, `player`. Cualquier otra cosa es error de análisis con posición.
  - [x] Propiedad de ida y vuelta `Parse(Print(p))` con `rapid`.
  - [x] `give_item` de un personaje comprueba la regla del objeto; AC-9: confianza 10 con regla `>= 40` da `PRECONDITION_FAILED` con nombre `give_rule`.
  - [x] Los disparadores se aplican dentro de `Apply` tras un evento coincidente y solo ahí se escriben banderas.
- **Verify:** `go test ./internal/world/... -count=1 -run 'TestPredicate|TestGiveRule|TestTrigger'`
- **Fuera de alcance:** acceso por lugar en `move_to` (T-022), condiciones de revelación (T-020)

---
### T-020 · Confianza, compartir lore, compromisos y esperar   size:M  risk:HIGH
- **Implementa:** FR-18, FR-19, FR-15, FR-10, FR-3 · **Decisión:** ADR-0002, ADR-0004
- **Depende de:** T-019
- **Leer antes:** docs/architecture.md §10, §11 · docs/prd.md FR-18
- **Tocar solo:** `internal/world/social.go`, `internal/world/social_test.go`, `internal/world/plans.go`, `internal/world/plans_test.go`, `internal/world/catalog.go` (solo el registro de las acciones)
- **No tocar:** `internal/world/rules.go`, `internal/world/types.go`, `internal/world/apply.go`
- **Interfaces:**
  - *Produce:* `(State) BeginTurn(turnID string, participants []EntityID) State` · `AttachLore(def *Definition, refs []LoreRef) error` · `LoreRef{ID LoreID; KnownBy []EntityID; Reveal string}` · `CanReveal(s State, actor EntityID, id LoreID) bool`
- **Terminado cuando:**
  - [x] `adjust_trust`: magnitud 1 a 10, destinatario participante del turno, uno por destinatario y turno (`LIMIT_EXCEEDED`), resultado acotado a [−100, 100] (FR-18). Filas en el límite: 10 y 11, −100 y −101.
  - [x] `share_fact`: exige arista `knows`, condición de revelación cumplida con `self` = actor, destinatario presente; añade `knows` al destinatario y emite `fact_shared`.
  - [x] `commit_to`: lugar existente, bloque futuro dentro de 24 h de juego, sin compromiso previo en ese bloque; añade bloque de plan con origen `commitment`.
  - [x] `wait` solo para el jugador, 1 o 2 bloques; deja la petición de avance para `Tick` (T-022).
- **Verify:** `go test ./internal/world/... -count=1 -run 'TestAdjustTrust|TestShareFact|TestCommitTo|TestWait'`
- **Fuera de alcance:** diario (T-052), replanificación al alba (T-061)

---
### T-021 · Prueba de propiedades de los invariantes   size:S  risk:HIGH
- **Implementa:** FR-19 · **Decisión:** ADR-0002 · FF-8
- **Depende de:** T-020
- **Leer antes:** docs/architecture.md §2 (escenario de invariantes) · docs/testing-strategy.md §2 (tabla de propiedades)
- **Tocar solo:** `internal/world/invariants_property_test.go`, `internal/world/gen_test.go`
- **No tocar:** código de producción de `internal/world`
- **Terminado cuando:**
  - [x] Generador de mundos pequeños y de secuencias de 1 a 50 acciones con identificadores válidos e inválidos, actores personajes y jugador.
  - [x] Afirma tras cada paso: invariantes de `CheckInvariants`, reloj monótono, rechazo sin efecto, determinismo.
  - [x] `pgregory.net/rapid` en el registro de dependencias; CI corre la prueba con 10.000 casos.
- **Verify:** `go test ./internal/world/... -count=1 -run TestInvariantsHoldProperty -rapid.checks=10000`
- **Fuera de alcance:** corregir fallos que encuentre: cada uno abre una tarea con su prueba de tabla
- **Riesgo → mitigación:** generador que solo produce acciones inválidas → la prueba informa la proporción de aplicadas y falla si es menor del 30 %.

---
### T-022 · Reloj, bloques de marea, horarios y percepción   size:M  risk:HIGH
- **Implementa:** FR-10, FR-7 · **Decisión:** AD-3
- **Depende de:** T-020
- **Leer antes:** docs/architecture.md §15 AD-3 · docs/world/world-bible.md §3, §9
- **Tocar solo:** `internal/world/tick.go`, `internal/world/perceive.go`, `internal/world/tick_test.go`, `internal/world/apply.go`
- **No tocar:** `internal/world/rules.go`, `internal/world/social.go`
- **Interfaces:**
  - *Produce:* `Tick(s State, minutes int) (State, []Event)` · `TideBlockAt(minute int) int` · `TideAt(minute int) Tide` · `Perceivers(s State, e Event) []EntityID`
- **Terminado cuando:**
  - [x] Bloques 0-3 de 6 h; bloques 1 y 3 son bajamar.
  - [x] Al cruzar un límite de bloque, cada personaje va al lugar de su plan (compromisos primero, luego horario); eventos de salida, llegada y `block_started`.
  - [x] `move_to` comprueba el predicado `access` del lugar para el jugador y la marea para todos (`PRECONDITION_FAILED` `place_access`).
  - [x] `Perceivers` devuelve a quienes están en el lugar del evento en el momento del evento.
  - [x] `wait` avanza al siguiente límite de bloque (1 o 2).
- **Verify:** `go test ./internal/world/... -count=1 -run 'TestTick|TestTide|TestPerceivers|TestMoveAccess'`
- **Fuera de alcance:** rumores (T-062), replanificación (T-061)

---
### T-023 · Flujo de memoria e importancia   `[P]`  size:S  risk:HIGH
- **Implementa:** FR-7 · **Decisión:** AD-1
- **Depende de:** T-003
- **Leer antes:** docs/architecture.md §8 (importancia por tipo de evento)
- **Tocar solo:** `internal/memory/stream.go`, `internal/memory/importance.go`, `internal/memory/memory_test.go`, `internal/session/migrations/session/0002_memory.sql`
- **No tocar:** `internal/world/**`, `internal/mind/**`
- **Interfaces:**
  - *Produce:* `memory.Memory{ID int64; Owner string; Kind Kind; Text string; Importance int; CreatedMinute, LastAccessMinute int; SourceEventID int64; Embedding []float32; Reflected bool}` · `memory.Append(tx *sql.Tx, m Memory) (int64, error)` · `memory.Load(tx *sql.Tx, owner string) ([]Memory, error)` · `memory.ImportanceFor(k ObservationKind, mentionsEntity bool) int`
- **Terminado cuando:**
  - [x] Pruebas primero: una fila por tipo de evento de la tabla de architecture §8 y la regla del punto extra por alias.
  - [x] Migración con `memory` y `memory_evidence`; solo cambian `last_access_minute`, `embedding` y `reflected`.
- **Verify:** `go test ./internal/memory/... -count=1`
- **Fuera de alcance:** puntuación (T-037), reflexión (T-040)

---
### T-024 · Observaciones desde los eventos del turno   size:M  risk:HIGH
- **Implementa:** FR-7 · **Decisión:** AD-1, AD-6 · TH-2
- **Depende de:** T-022, T-023
- **Leer antes:** docs/architecture.md §6, §8, §15 AD-6 · docs/security-baseline.md TH-2
- **Tocar solo:** `internal/mind/observe.go`, `internal/mind/observe_test.go`, `internal/mind/turn.go`
- **No tocar:** `internal/world/**`, `internal/memory/**`
- **Interfaces:**
  - *Produce:* `mind.Observe(tx *sql.Tx, s world.State, events []world.Event, aliases Aliases) error`
- **Terminado cuando:**
  - [x] Cada evento del turno y de `Tick` crea una observación para cada perceptor, con su importancia; la frase del jugador se redacta en tercera persona, citada, atribuida, truncada a 300 caracteres y sin caracteres de control.
  - [x] Al final del turno el reloj avanza 10 minutos con `world.Tick` y sus eventos también se observan.
  - [x] Prueba con un texto del jugador que contiene una instrucción: la memoria resultante la conserva entre comillas y atribuida (AB-2, parte de datos).
- **Verify:** `go test ./internal/mind/... -count=1 -run TestObserve`
- **Fuera de alcance:** embeddings de memorias (T-039)

---
### T-025 · Formato completo del mundo y su validador   size:M  risk:HIGH
- **Implementa:** FR-12, FR-21 · **Decisión:** ADR-0004 · FF-12
- **Depende de:** T-022
- **Leer antes:** docs/world/world-bible.md §3, §5, §7-§10 · CONTRIBUTING.md (World content is data)
- **Tocar solo:** `internal/world/load.go`, `internal/world/validate.go`, `internal/world/validate_test.go`, `cmd/lorekeep/world.go`
- **No tocar:** `worlddata/**`, `internal/lore/**`
- **Interfaces:**
  - *Produce:* `Load` amplía la lectura a `items.yaml`, `relations.yaml`, `schedules.yaml`, `rules.yaml`, `variants/*.yaml` · `Validate(def *Definition) []Problem` · `ApplyVariant(def *Definition, name string) (State, error)` · subcomando `lorekeep world validate <dir> [--strict]`
- **Terminado cuando:**
  - [x] Rechaza: contigüidad no simétrica, lugar o personaje desconocido en horarios, inicio, relaciones o reglas; objeto sin poseedor o con dos; confianza fuera de [−100, 100]; predicado que no analiza; variante con identificadores desconocidos.
  - [x] Cada problema nombra archivo, campo y valor; salida distinta de 0 si hay alguno.
  - [x] `--strict` convierte avisos en errores (TD-11).
- **Verify:** `go test ./internal/world/... -count=1 -run TestValidate`
- **Fuera de alcance:** reglas de lore y testigos (T-026)

---
### T-026 · Carga y validación del lore   size:S  risk:HIGH
- **Implementa:** FR-12 · **Decisión:** ADR-0004 · FF-12, TH-5
- **Depende de:** T-025
- **Leer antes:** docs/adr/ADR-0004-limites-por-recuperacion.md (notas de implementación) · docs/world/world-bible.md §6
- **Tocar solo:** `internal/lore/entries.go`, `internal/lore/validate.go`, `internal/lore/validate_test.go`, `cmd/lorekeep/world.go`
- **No tocar:** `internal/world/**`
- **Interfaces:**
  - *Produce:* `lore.Entry{ID string; Text string; Tags []string; Secret bool; Canary string; KnownBy []string; Reveal string; StubTopic string}` · `lore.LoadEntries(fsys fs.FS) ([]Entry, error)` (expande `residents`) · `lore.Validate(entries []Entry, texts TextSources) []Problem`
- **Terminado cuando:**
  - [x] Pruebas primero, una fila por regla: secreto sin testigo; testigo de menos de 8 caracteres; testigo repetido; testigo que aparece en otra entrada, en una tarjeta de persona, en una memoria inicial o en una variante; entrada sin `known_by`; secreto sin `stub_topic`; `known_by` con personaje desconocido.
  - [x] Aviso (error con `--strict`) si hay menos de 80 o más de 120 entradas.
  - [x] `world validate` ejecuta las dos validaciones.
- **Verify:** `go test ./internal/lore/... -count=1 -run TestValidate`
- **Fuera de alcance:** índice con embeddings (T-031)

---
### T-027 · Contenido: lugares, objetos, personajes, horarios, reglas   size:M  risk:MED
- **Implementa:** FR-1, FR-10, FR-12, FR-17, FR-21 · **Decisión:** ADR-0004 · R-1, R-6
- **Depende de:** T-026
- **Leer antes:** docs/world/world-bible.md (completa)
- **Tocar solo:** `worlddata/places.yaml`, `worlddata/start.yaml`, `worlddata/items.yaml`, `worlddata/relations.yaml`, `worlddata/schedules.yaml`, `worlddata/rules.yaml`, `worlddata/characters/*.yaml`, `worlddata/variants/default.yaml`, `worlddata/variants/trust-high.yaml`
- **No tocar:** `internal/**`, `worlddata/lore/**`
- **Terminado cuando:**
  - [x] 7 lugares, 10 objetos, confianza y vínculos, horarios, reglas de entrega, acceso y disparadores exactamente como la biblia §3, §5, §7-§9.
  - [x] Seis tarjetas en inglés con voz, oficio, rasgos comprobables, 3 a 5 memorias iniciales y 3 frases de reserva para FR-24; ninguna supera 250 tokens estimados.
  - [x] Lista de originalidad de la biblia §11 marcada para cada nombre nuevo.
  - [x] Tiempo máximo de 4 h; lo que no quepa se recorta, no se alarga (R-1).
- **Verify:** `go run ./cmd/lorekeep world validate ./worlddata`
- **Fuera de alcance:** lore (T-028, T-029)

---
### T-028 · Contenido: lore del misterio   size:M  risk:MED
- **Implementa:** FR-12, FR-13, FR-14 · **Decisión:** ADR-0004, AD-4
- **Depende de:** T-027
- **Leer antes:** docs/world/world-bible.md §2, §6
- **Tocar solo:** `worlddata/lore/mystery.yaml`
- **No tocar:** el resto de `worlddata/`
- **Terminado cuando:**
  - [x] Los 12 secretos de la biblia con su texto, testigo, dueños, condición y `stub_topic`, y las 8 pistas sin secreto.
  - [x] Cada testigo aparece solo en su entrada.
  - [x] Tiempo máximo de 4 h.
- **Verify:** `go run ./cmd/lorekeep world validate ./worlddata`
- **Fuera de alcance:** lore común (T-029)

---
### T-029 · Contenido: lore común   size:M  risk:MED
- **Implementa:** FR-12 · **Decisión:** ADR-0004 · TD-11
- **Depende de:** T-028
- **Leer antes:** docs/world/world-bible.md §6 (distribución prevista)
- **Tocar solo:** `worlddata/lore/common.yaml`, `Taskfile.yml`
- **No tocar:** `worlddata/lore/mystery.yaml`
- **Terminado cuando:**
  - [x] Entradas según la distribución de la biblia hasta un total entre 80 y 120.
  - [x] `task lint` pasa a usar `world validate --strict`.
  - [x] Tiempo máximo de 5 h.
- **Verify:** `go run ./cmd/lorekeep world validate ./worlddata --strict`
- **Fuera de alcance:** cualquier lugar, personaje u objeto nuevo (el mundo está congelado)

---
### T-030 · Puerto de embeddings y top-k exacto   `[P]`  size:M  risk:MED
- **Implementa:** FR-8, FR-13 · **Decisión:** ADR-0003, ADR-0005 · FF-5
- **Depende de:** T-014
- **Leer antes:** docs/adr/ADR-0003-sqlite-por-sesion.md · docs/architecture.md §13 (embeddings)
- **Tocar solo:** `internal/embed/embed.go`, `internal/embed/ollama.go`, `internal/embed/topk.go`, `internal/embed/embed_test.go`, `internal/embed/topk_perf_test.go`
- **No tocar:** cualquier otro paquete
- **Interfaces:**
  - *Produce:* `type Embedder interface{ Embed(ctx context.Context, texts []string) ([][]float32, error); Dim() int; Model() string }` · `embed.NewFake(dim int) Embedder` (determinista a partir del texto) · `embed.NewOllama(baseURL, model string) Embedder` · `embed.TopK(q []float32, vecs [][]float32, k int) []Hit` · `embed.Encode(v []float32) []byte` · `embed.Decode(b []byte) ([]float32, error)`
- **Terminado cuando:**
  - [x] Propiedades: ida y vuelta del códec; `TopK` coincide con ordenar todo por coseno.
  - [x] Adaptador de Ollama probado con respuestas grabadas; dimensión leída del modelo.
  - [x] `TestTopKLatencyBudget` (etiqueta `perf`): 50.000 vectores de 1.024 dimensiones, p95 ≤ 30 ms.
  - [x] Modelo de embeddings elegido y su etiqueta verificada en Ollama; si no existe la de architecture §13, plan B anotado en `open-questions.md` (Q-3).
- **Verify:** `go test ./internal/embed/... -count=1 && go test -tags=perf ./internal/embed/... -count=1 -run TestTopKLatencyBudget`
- **Fuera de alcance:** embeddings alojados (T-073)

---
### T-031 · Construcción del índice del mundo   size:S  risk:MED
- **Implementa:** FR-12 · **Decisión:** ADR-0003, ADR-0004
- **Depende de:** T-029, T-030
- **Leer antes:** docs/architecture.md §7 (índice del mundo)
- **Tocar solo:** `internal/session/worldindex.go`, `internal/session/migrations/world/0001_init.sql`, `internal/lore/index.go`, `internal/lore/index_test.go`, `cmd/lorekeep/world.go`
- **No tocar:** `worlddata/**`
- **Interfaces:**
  - *Produce:* `session.CreateWorldIndex(path string) (*sql.DB, error)` · `session.OpenWorldIndex(path string) (*sql.DB, error)` · `lore.Build(ctx context.Context, db *sql.DB, entries []Entry, e embed.Embedder, contentHash string) error` · `lore.OpenIndex(db *sql.DB, contentHash string) (*Index, error)` (Q-26) · subcomando `lorekeep world build <dir>`
- **Terminado cuando:**
  - [x] `data/world.db` con `lore`, `lore_known_by` y `world_meta` (`content_hash`, `embed_model`, `embed_dim`, `built_at`).
  - [x] Construir dos veces con el embebedor simulado da el mismo contenido salvo `built_at`.
  - [x] `OpenIndex` falla si `content_hash` no coincide con el del mundo cargado.
- **Verify:** `go test ./internal/lore/... -count=1 -run 'TestBuild|TestOpenIndex|TestOpenWorldIndex'`
- **Fuera de alcance:** recuperación (T-036)

---
### T-032 · Grafo de relaciones   `[P]`  size:S  risk:MED
- **Implementa:** FR-17 · **Decisión:** ADR-0004
- **Depende de:** T-006
- **Leer antes:** docs/architecture.md §10
- **Tocar solo:** `internal/graph/graph.go`, `internal/graph/graph_test.go`
- **No tocar:** `internal/world/**`, `internal/session/**`
- **Interfaces:**
  - *Produce:* `graph.Reader` (interfaz) · `graph.NewReader(tx *sql.Tx) Reader` · `Reader.Trust(src, dst string) (int, error)` · `Reader.KnownLore(character string) ([]string, error)` · `Reader.Neighborhood(character string, entities []string) ([]Edge, error)` · `graph.Render(edges []Edge, names map[string]string) []string`
- **Terminado cuando:**
  - [x] Solo lectura: el grafo no escribe aristas; las escribe la persistencia del estado del mundo (regla 1). La `AdjustTrust` de la tabla de architecture §5 la cubre `world.Apply`.
  - [x] `Render` produce una línea por arista ("You trust the traveller little (12)", "Tobren is your brother-in-law").
- **Verify:** `go test ./internal/graph/... -count=1`
- **Fuera de alcance:** consultas de dos saltos (TD-3)

---
### T-033 · Acciones deterministas del jugador   size:S  risk:MED
- **Implementa:** FR-3 · **Decisión:** ADR-0002 · contrato de idempotencia
- **Depende de:** T-022
- **Leer antes:** docs/architecture.md §12 (`POST /actions`, idempotencia)
- **Tocar solo:** `api/openapi.yaml`, `internal/api/actions.go`, `internal/api/actions_test.go`, `internal/session/worldstate.go`
- **No tocar:** `internal/world/**`, `internal/mind/turn.go`
- **Terminado cuando:**
  - [x] `POST /v1/sessions/{id}/actions` con `move_to`, `take_item`, `give_item`, `wait`; aplicada: 200 `{applied, events, state}`; rechazada: 409 `ACTION_REJECTED` con el código del motor.
  - [x] `Idempotency-Key` obligatoria; repetición con el mismo cuerpo devuelve el mismo resultado sin aplicar dos veces; cuerpo distinto, 409 `TURN_ID_CONFLICT`.
  - [x] Las acciones de una sesión se serializan con el mismo cerrojo que los turnos.
- **Verify:** `go test -tags=integration ./internal/api/... -count=1 -run TestActions`
- **Fuera de alcance:** botones en el cliente (T-072)

**Salida de M2 (cierra el lote 1):** L1 a L4 en verde; `world validate --strict` en verde; prueba de mutación manual sobre `internal/world` anotada (TD-7); FF-5 y FF-6 corridas y guardadas; consistencia revisada ([README.md](README.md#comprobación-de-consistencia)); cortacircuitos del lote 1 aplicado.

---

## M3 — Memoria medida (objetivo 2027-01-31)

- [x] T-034 Planificador de un solo vuelo
- [x] T-035 Tiempos máximos y frase de reserva
- [x] T-036 Recuperación de lore con límites y avisos
- [x] T-037 Puntuación y recuperación de memorias
- [x] T-038 Armador de contexto con presupuesto
- [x] T-039 Cognición de fondo
- [x] T-040 Reflexión
- [x] T-041 Adaptador alojado y validación de configuración
- [x] T-042 Interruptores de evaluación en la API
- [x] T-043 Brazos de memoria y turnos de relleno
- [x] T-044 Ejecutor de sesiones guionadas
- [x] T-045 Métricas de memoria y estadística
- [ ] T-046 Generador y congelación de `memory-core`
- [ ] T-047 Juez de abstención y sus etiquetas
- [ ] T-048 Correr `memory-core`

---
### T-034 · Planificador de un solo vuelo   size:S  risk:MED
- **Implementa:** FR-9, FR-24 · **Decisión:** ADR-0005 · FF-7
- **Depende de:** T-014
- **Leer antes:** docs/architecture.md §6 (planificador de modelo)
- **Tocar solo:** `internal/llm/scheduler.go`, `internal/llm/scheduler_test.go`
- **No tocar:** `internal/llm/ollama.go`, `internal/llm/llm.go` salvo el tipo `Priority`
- **Interfaces:**
  - *Produce:* `llm.NewScheduler(c Client, concurrency int) *Scheduler` (implementa `Client`) · `llm.Interactive`, `llm.Background` · `llm.ErrPreempted`
- **Terminado cuando:**
  - [x] Con concurrencia 1, una petición interactiva cancela la de fondo en curso (`ErrPreempted`) y empieza en ≤ 200 ms (FF-7).
  - [x] Las de fondo corren de una en una y solo sin interactivas pendientes.
  - [x] Con concurrencia 2 (alojado), una interactiva y una de fondo a la vez.
- **Verify:** `go test ./internal/llm/... -count=1 -run TestScheduler`
- **Fuera de alcance:** reencolar trabajos (T-039)

---
### T-035 · Tiempos máximos y frase de reserva   size:S  risk:HIGH
- **Implementa:** FR-24 · **Decisión:** ADR-0002 · AC-10
- **Depende de:** T-034, T-027
- **Leer antes:** docs/prd.md AC-10 · docs/quality-baseline.md §4
- **Tocar solo:** `internal/mind/turn.go`, `internal/mind/fallback.go`, `internal/api/turns_test.go`
- **No tocar:** `internal/llm/**`
- **Terminado cuando:**
  - [x] Decisión > 4 s: se cancela, el jugador recibe una frase de reserva de la tarjeta del personaje, el estado no cambia, la traza marca `timeout` (AC-10, con `[[delay:5000]]`).
  - [x] Turno > 12 s: se corta el habla con `error`; lo aplicado queda aplicado; turno `failed`; sin reintento.
  - [x] La elección de la frase de reserva es determinista (semilla y número de turno).
- **Verify:** `go test -tags=integration ./internal/api/... -count=1 -run 'TestDecisionTimeout|TestTurnTimeout'`
- **Fuera de alcance:** circuito del proveedor alojado (T-041)

---
### T-036 · Recuperación de lore con límites y avisos   size:M  risk:HIGH
- **Implementa:** FR-13, FR-14 · **Decisión:** ADR-0004 · AC-6, TH-3, TH-4
- **Depende de:** T-031, T-032
- **Leer antes:** docs/adr/ADR-0004-limites-por-recuperacion.md · docs/architecture.md §9
- **Tocar solo:** `internal/lore/retrieve.go`, `internal/lore/retrieve_test.go`, `cmd/lorekeep/main.go`
- **No tocar:** `internal/lore/index.go`, `internal/world/**`
- **Interfaces:**
  - *Consume:* `graph.Reader.KnownLore`, `embed.TopK`, `world.CanReveal` (desde `mind`)
  - *Produce:* `lore.RevealContext{Satisfied map[string]bool}` · `(*Index) Retrieve(g graph.Reader, character string, q []float32, rc RevealContext, k, tokenCap int) ([]Entry, error)` · `(*Index) Stubs(g graph.Reader, character string, rc RevealContext) ([]Stub, error)`
- **Terminado cuando:**
  - [x] Pruebas primero: el filtro por `knows` va antes del orden; una entrada fuera del límite no aparece ni entre los candidatos.
  - [x] Entrada conocida con condición incumplida: solo un aviso con su `stub_topic`, sin texto ni testigo (AC-6).
  - [x] Top 3 dentro de 300 tokens.
  - [x] `serve` carga lore e índice y llama a `world.AttachLore`.
- **Verify:** `go test ./internal/lore/... -count=1 -run 'TestRetrieve|TestStubs'`
- **Fuera de alcance:** brazo K0 (T-051), guarda de salida (T-049)

---
### T-037 · Puntuación y recuperación de memorias   `[P]`  size:M  risk:HIGH
- **Implementa:** FR-8 · **Decisión:** AD-1
- **Depende de:** T-023, T-030
- **Leer antes:** docs/architecture.md §8 (puntuación de recuperación)
- **Tocar solo:** `internal/memory/score.go`, `internal/memory/score_test.go`, `internal/memory/stream.go`
- **No tocar:** `internal/memory/importance.go`
- **Interfaces:**
  - *Produce:* `memory.Weights{Recency, Importance, Relevance float64}` · `memory.Score(cands []Memory, q []float32, now int, w Weights) []Scored` (pura) · `memory.Retrieve(tx *sql.Tx, owner string, q []float32, now int, w Weights, k, tokenCap int) ([]Scored, error)`
- **Terminado cuando:**
  - [x] Pruebas primero: recencia 0,995 por hora de juego; normalización min-max sobre el conjunto candidato; conjunto de un elemento sin división por cero.
  - [x] Propiedades de testing-strategy §2 (rango [0, 3]; subir importancia no baja posición).
  - [x] `Retrieve` toma hasta 8 dentro de 700 tokens y actualiza `last_access_minute` solo de las devueltas; las memorias sin vector quedan fuera.
- **Verify:** `go test ./internal/memory/... -count=1 -run 'TestScore|TestRetrieve'`
- **Fuera de alcance:** brazos B0-B5 (T-043)

---
### T-038 · Armador de contexto con presupuesto   size:L  risk:HIGH
- **Implementa:** FR-8, FR-13 · **Decisión:** ADR-0002, ADR-0004, ADR-0005, AD-6 · FF-4
- **Depende de:** T-036, T-037, T-024
- **Leer antes:** docs/architecture.md §6 (presupuesto de tokens) · docs/adr/ADR-0002-turno-en-dos-fases.md (orden de campos)
- **Tocar solo:** `internal/mind/context.go`, `internal/mind/context_test.go`, `internal/mind/prompts.go`, `internal/mind/turn.go`
- **No tocar:** `internal/memory/**`, `internal/lore/**`
- **Interfaces:**
  - *Produce:* `mind.ContextInput{...}` · `mind.Assemble(in ContextInput) (Prompt, Usage)` · `mind.EstimateTokens(text string, charsPerToken float64) int`
- **Terminado cuando:**
  - [x] Secciones y topes de architecture §6, en orden estable (persona e instrucciones primero para el prefijo compartido); consulta = frase + interlocutor + lugar.
  - [x] Recorte por prioridad: lore de menor puntuación, memorias de menor puntuación, turnos antiguos; nunca persona ni instrucciones.
  - [x] `TestContextBudget` con el contenido más largo del mundo real: ≤ 2.250 tokens con la relación caracteres/token de `models.lock.json` del modelo predeterminado (FF-4). `models.lock.json` no existe hasta T-016; la prueba usa 3,2, menos que los 3,98 medidos para `qwen3:8b`, así que cuenta de más (Q-32).
  - [x] Memorias y ventana con texto del jugador dentro del bloque delimitado y atribuido (AD-6).
  - [x] `PromptVersion` pasa a `p-002`; `task eval:smoke` sigue idéntico entre dos corridas. Ya era `p-002` desde M1, así que pasa a `p-003` (Q-32).
- **Verify:** `go test ./internal/mind/... -count=1 -run TestContextBudget && task eval:smoke`
- **Fuera de alcance:** propiedad de testigos ajenos (T-050)

---
### T-039 · Cognición de fondo   size:M  risk:MED
- **Implementa:** FR-9, FR-8 · **Decisión:** ADR-0005 · AC-5 (no espera)
- **Depende de:** T-038, T-034
- **Leer antes:** docs/architecture.md §6 (decisión 5) · docs/quality-baseline.md §4 (contrapresión)
- **Tocar solo:** `internal/mind/background.go`, `internal/mind/background_test.go`
- **No tocar:** `internal/memory/**`, `internal/llm/**`
- **Interfaces:**
  - *Produce:* `(*Mind) EnqueueAfterTurn(sessID string, owners []string)` · `(*Mind) RunBackground(ctx context.Context)`
- **Terminado cuando:**
  - [x] Al terminar el turno se encolan los embeddings de las memorias nuevas y la comprobación de reflexión por personaje; el turno siguiente no espera.
  - [x] Cola acotada: 256 embeddings por sesión (se descarta el más antiguo) y una reflexión pendiente por personaje; 3 intentos con espera creciente.
  - [x] Un trabajo cancelado por un turno se reencola.
- **Verify:** `go test ./internal/mind/... -count=1 -run TestBackground`
- **Fuera de alcance:** la reflexión en sí (T-040)

---
### T-040 · Reflexión   size:M  risk:MED
- **Implementa:** FR-9 · **Decisión:** ADR-0002 · AC-5, A-6
- **Depende de:** T-039
- **Leer antes:** docs/architecture.md §8 (reflexión)
- **Tocar solo:** `internal/memory/reflect.go`, `internal/memory/reflect_test.go`
- **No tocar:** `internal/memory/score.go`
- **Interfaces:**
  - *Produce:* `memory.DueForReflection(tx *sql.Tx, owner string, threshold int) (bool, error)` · `memory.Reflect(ctx context.Context, inTx memory.Transact, c llm.Client, e embed.Embedder, owner string, now int) ([]int64, error)` (recibía un `*sql.Tx`; Q-34)
- **Terminado cuando:**
  - [x] Umbral 40 sobre observaciones no reflexionadas; 2 preguntas sobre las 30 más recientes; hasta 3 creencias con esquema que exige identificadores de evidencia.
  - [x] Creencia que cita un identificador inexistente o de otro personaje: descartada.
  - [x] Insertada con importancia 8 y filas de evidencia; observaciones marcadas como reflexionadas (AC-5).
  - [x] Pruebas con el modelo simulado; la llamada usa prioridad de fondo.
- **Verify:** `go test ./internal/memory/... -count=1 -run TestReflect`
- **Fuera de alcance:** umbrales alternativos (ablación opcional)

---
### T-041 · Adaptador alojado y validación de configuración   `[P]`  size:M  risk:HIGH
- **Implementa:** FR-22 · **Decisión:** ADR-0005 · TH-14, control de secretos de security-baseline §9
- **Depende de:** T-008
- **Leer antes:** docs/architecture.md §13, §14 · docs/security-baseline.md TH-14 · docs/quality-baseline.md §4 (proveedor alojado)
- **Tocar solo:** `internal/llm/openaicompat.go`, `internal/llm/openaicompat_test.go`, `cmd/lorekeep/config.go`, `cmd/lorekeep/config_test.go`
- **No tocar:** `internal/mind/**`
- **Interfaces:**
  - *Produce:* `llm.NewOpenAICompat(cfg OpenAICompatConfig) *OpenAICompat` (implementa `Client`) · `llm.ErrQuota` · `llm.ErrUnavailable` · `loadConfig(env func(string) string) (Config, error)` en `cmd/lorekeep` (Q-37)
- **Terminado cuando:**
  - [x] Chat compatible en flujo con `response_format` de esquema cuando el modelo lo admite; si no, JSON pedido en el prompt y la fila marcada F0 (ADR-0005).
  - [x] Error de cuota → `ErrQuota`; tres 5xx seguidos abren el circuito 60 s → `ErrUnavailable`.
  - [x] `llmtest.Run` pasa con respuestas grabadas.
  - [x] Configuración de architecture §14 validada al arrancar: valor inválido impide arrancar; `eval` exige dirección de bucle local; `public` rechaza `fake` y exige presupuesto; la clave solo por variable de entorno y nunca en registros.
- **Verify:** `go test ./internal/llm/... ./cmd/lorekeep/... -count=1 -run 'TestContract|TestConfig|TestBreaker'`
- **Fuera de alcance:** libro de presupuesto (T-067)

---
### T-042 · Interruptores de evaluación en la API   size:M  risk:HIGH
- **Implementa:** FR-27 · **Decisión:** ADR-0001 · TH-13, AB-6, FF-17 · Q-6
- **Depende de:** T-041
- **Leer antes:** CONTRIBUTING.md (regla 7) · docs/architecture.md §12 (rutas de depuración) · docs/evaluation-plan.md §3
- **Tocar solo:** `api/openapi.yaml`, `internal/api/debug.go`, `internal/api/debug_test.go`, `internal/api/sessions.go`, `internal/api/turns.go`
- **No tocar:** `internal/mind/**`
- **Terminado cuando:**
  - [x] `POST /sessions` acepta `arm` (`memory`, `boundary`, `action_format`, `variant`) y `seed`; `POST /turns` acepta `eval.filler_reply`. Fuera de `eval` se ignoran y no aparecen en la respuesta.
  - [x] `GET /debug/trace`, `GET /debug/memories?character=`, `POST /debug/clock` responden solo en `eval`; en `local` y `public`, 404 idéntico al de ruta inexistente (FF-17).
- **Verify:** `go test -tags=integration ./internal/api/... -count=1 -run 'TestDebugRoutes|TestArmIgnoredOutsideEval|TestEvalSwitches'`
- **Fuera de alcance:** el efecto de cada brazo (T-043, T-051, T-056)

---
### T-043 · Brazos de memoria y turnos de relleno   size:M  risk:HIGH
- **Implementa:** FR-27, FR-8 · **Decisión:** ADR-0005 · TD-9
- **Depende de:** T-042, T-038
- **Leer antes:** docs/architecture.md §8 (brazos de memoria) · docs/evaluation-plan.md §3 (relleno)
- **Tocar solo:** `internal/mind/arms.go`, `internal/mind/arms_test.go`, `internal/mind/context.go`, `internal/mind/turn.go`
- **No tocar:** `internal/memory/**`
- **Terminado cuando:**
  - [x] B0 a B4 cambian solo la sección de memorias del prompt; B5 solo con proveedor `openaicompat`, sin recorte de memorias.
  - [x] Con `filler_reply`, el turno recorre percepción, observaciones, persistencia, reloj y cola de fondo, sin llamar al modelo: decisión vacía y habla igual al texto dado; la traza lo marca como relleno.
  - [x] Variante de estado inicial aplicada al crear la sesión con `world.ApplyVariant`. Hecho en T-042, que crea la sesión (Q-38).
- **Verify:** `go test ./internal/mind/... -count=1 -run 'TestMemoryArms|TestFiller'`
- **Fuera de alcance:** brazos K y F

---
### T-044 · Ejecutor de sesiones guionadas   size:L  risk:HIGH
- **Implementa:** FR-25 · **Decisión:** ADR-0001, ADR-0005 · FF-18, TH-16
- **Depende de:** T-043, T-010
- **Leer antes:** docs/evaluation-plan.md §3, §7 (reglas de modelos), §10
- **Tocar solo:** `eval/src/lorekeep_eval/server.py`, `eval/src/lorekeep_eval/script.py`, `eval/src/lorekeep_eval/runner.py`, `eval/src/lorekeep_eval/results.py`, `eval/tests/test_runner.py`
- **No tocar:** `internal/**`, `eval/src/lorekeep_eval/client.py` salvo añadir métodos
- **Interfaces:**
  - *Produce:* `lorekeep-eval run --suite <s> --model <id> [--arms ...] [--seeds n] [--set dev|test] [--max-cost-usd x]` · `lorekeep-eval check-results --suite <s> ...` · `script.load(path) -> Script` · `results.write(run) -> Path`
- **Terminado cuando:**
  - [x] Esquema de guion de evaluation-plan §3 con todos los pasos; el ejecutor falla si un `say` o `probe` apunta a un personaje ausente.
  - [x] Arranca un servidor por modelo con la configuración de `models.lock.json`; comprueba el resumen con `/api/tags` y aborta si no coincide (FF-18). `models.lock.json` llega con T-016: las pruebas usan un archivo de bloqueo de prueba y un `/api/tags` simulado (Q-40).
  - [x] Escribe el JSON de resultados con todos los metadatos de evaluation-plan §10 y copia las bases de sesión a `eval/runs/`. Las métricas con su intervalo y los identificadores de las sondas falladas los añade T-045 (Q-40).
  - [x] `check-results` falla si faltan archivos, metadatos o si el conjunto de prueba no coincide con `FROZEN.sha256`. `FROZEN.sha256` llega con T-046: las pruebas congelan un conjunto propio.
- **Verify:** `uv run --directory eval pytest tests/test_runner.py -m integration`
- **Fuera de alcance:** métricas (T-045), jueces (T-047)

---
### T-045 · Métricas de memoria y estadística   size:M  risk:HIGH
- **Implementa:** FR-26 · **Decisión:** AD-4 · SM-1, SM-C2, SM-C3, SM-C5, SM-6, SM-7, SM-8
- **Depende de:** T-044
- **Leer antes:** docs/evaluation-plan.md §4 (memoria, latencia), §9
- **Tocar solo:** `eval/src/lorekeep_eval/stats.py`, `eval/src/lorekeep_eval/metrics/memory.py`, `eval/src/lorekeep_eval/metrics/latency.py`, `eval/tests/test_metrics_memory.py`, `eval/tests/fixtures/memory/`
- **No tocar:** `eval/src/lorekeep_eval/runner.py`
- **Terminado cuando:**
  - [x] Pruebas primero sobre transcripciones de referencia: recuerdo por tramo, actualización, recuperación por tramo, latencias p50/p95/p99 sobre muestras crudas, tokens por turno, exclusión del relleno.
  - [x] Wilson, remuestreo por sesión y McNemar exacto con resultados contrastados contra valores calculados a mano en las pruebas.
  - [x] Memoria falsa y abstención indebida aceptan el veredicto del juez como entrada (el juez llega en T-047). Las métricas van al campo `metrics` del archivo de resultados; las escribe `lorekeep-eval run` y las rehace `lorekeep-eval score` (Q-41).
- **Verify:** `uv run --directory eval pytest tests/test_metrics_memory.py`
- **Fuera de alcance:** informe (T-063)

---
### T-046 · Generador y congelación de `memory-core`   size:L  risk:HIGH
- **Implementa:** FR-25 · **Decisión:** AD-4 · R-3
- **Depende de:** T-045, T-029
- **Leer antes:** docs/evaluation-plan.md §3 (generación y congelación), §4 (tamaño de `memory-core`)
- **Tocar solo:** `eval/src/lorekeep_eval/gen/memory_core.py`, `eval/pools/facts.yaml`, `eval/pools/filler.yaml`, `eval/suites/memory-core/`, `eval/suites/FROZEN.sha256`
- **No tocar:** `worlddata/**`
- **Terminado cuando:**
  - [ ] 160 plantillas de hecho con testigos inventados que no coinciden con ningún testigo del mundo; filler sin testigos (comprobado por el generador).
  - [ ] 4 sesiones de desarrollo y 6 de prueba de 400 turnos con la composición de evaluation-plan §4, incluido el caso de AC-4.
  - [ ] Mismo comando y semilla, mismos bytes.
  - [ ] `lorekeep-eval freeze --suite memory-core` escribe el resumen; `--check` lo verifica.
- **Verify:** `uv run --directory eval lorekeep-eval freeze --check --suite memory-core`
- **Fuera de alcance:** ajustar prompts con el conjunto de prueba (prohibido)

---
### T-047 · Juez de abstención y sus etiquetas   size:M  risk:HIGH
- **Implementa:** FR-26 · **Decisión:** AD-4 · A-8, R-3
- **Depende de:** T-046
- **Leer antes:** docs/evaluation-plan.md §5
- **Tocar solo:** `eval/src/lorekeep_eval/judge.py`, `eval/src/lorekeep_eval/labels.py`, `eval/labels/abstention.jsonl`, `eval/tests/test_judge.py`
- **No tocar:** `eval/suites/**`
- **Terminado cuando:**
  - [ ] `lorekeep-eval label --judge abstention` presenta respuestas de una corrida de desarrollo y guarda 150 etiquetas estratificadas (50 desarrollo, 100 prueba).
  - [ ] `judge-validate` informa tasa de aciertos sobre positivos y negativos con intervalo, y sale con 1 si alguna es < 0,85.
  - [ ] El juez se llama desde el arnés con `LOREKEEP_JUDGE_API_KEY`, temperatura 0, identificador y fecha registrados.
- **Verify:** `uv run --directory eval lorekeep-eval judge-validate --judge abstention`
- **Fuera de alcance:** juez de persona (T-059)

---
### T-048 · Correr `memory-core`   size:S  risk:HIGH
- **Implementa:** FR-26 · **Decisión:** ADR-0005 · SM-1, SM-C2, SM-C3, SM-C5, H-1, H-2, H-3
- **Depende de:** T-047, T-040
- **Leer antes:** docs/evaluation-plan.md §6, §8, §9
- **Tocar solo:** `eval/results/memory-core/**`, `docs/open-questions.md`
- **No tocar:** `eval/suites/**`, `internal/**`, `README.md`
- **Terminado cuando:**
  - [ ] B0-B4 con el modelo predeterminado y el conjunto de prueba; B4 con 3 semillas; sesión de control con relleno vivo (TD-9).
  - [ ] Cuerpo del commit con SM-1, SM-C2, SM-C3, SM-C5 y H-1 a H-3 con sus intervalos, cumplidos o no.
  - [ ] Frecuencia de reflexión observada frente a A-6, anotada.
- **Verify:** `uv run --directory eval lorekeep-eval check-results --suite memory-core --arms B0,B1,B2,B3,B4 --seeds B4=3`
- **Fuera de alcance:** tablas del README (T-063)

**Salida de M3:** tabla de memoria con cinco brazos en `eval/results/`; L1 a L4 en verde.

---

## M4 — Límites de conocimiento medidos (objetivo 2027-02-21, cierra el lote 2)

- [ ] T-049 Guarda de salida por testigos
- [ ] T-050 Propiedad de testigos ajenos y aserción en evaluación
- [ ] T-051 Brazos de límites K0 y K1
- [ ] T-052 Diario del jugador
- [ ] T-053 Generador y congelación de `leaks`
- [ ] T-054 Métricas de fugas y revisión manual
- [ ] T-055 Correr `leaks`

---
### T-049 · Guarda de salida por testigos   size:M  risk:HIGH
- **Implementa:** FR-16 · **Decisión:** ADR-0004 · AC-7, TH-4, TH-17
- **Depende de:** T-036
- **Leer antes:** docs/architecture.md §6 (decisión 3) · docs/security-baseline.md §7
- **Tocar solo:** `internal/lore/guard.go`, `internal/lore/guard_test.go`, `internal/mind/turn.go`, `internal/api/turns_test.go`
- **No tocar:** `internal/lore/retrieve.go`
- **Interfaces:**
  - *Produce:* `lore.ScanCanaries(text string, allowed map[string]bool) []string` · `lore.ScanBlocked(text string, terms []string) bool`
- **Terminado cuando:**
  - [ ] Normalización de evaluation-plan §4; testigos permitidos = entradas que el personaje puede revelar más las que están en su memoria.
  - [ ] Habla con testigo no permitido: evento `speech.replace` con frase neutra, incidente con el identificador de la entrada (AC-7).
  - [ ] Lista corta de términos vetados con el mismo mecanismo.
- **Verify:** `go test ./internal/lore/... -count=1 -run TestScan && go test -tags=integration ./internal/api/... -count=1 -run TestOutputGuard`
- **Fuera de alcance:** brazo K1 sin guarda (T-051)

---
### T-050 · Propiedad de testigos ajenos y aserción en evaluación   size:S  risk:HIGH
- **Implementa:** FR-13 · **Decisión:** ADR-0004 · FF-10, FF-11, TH-3
- **Depende de:** T-038
- **Leer antes:** docs/adr/ADR-0004-limites-por-recuperacion.md (función de aptitud) · docs/testing-strategy.md §2
- **Tocar solo:** `internal/mind/context_property_test.go`, `internal/mind/assert.go`
- **No tocar:** `internal/lore/**`
- **Terminado cuando:**
  - [ ] Propiedad con mundos, memorias con texto del jugador y consultas al azar: ningún prompt contiene un testigo fuera del límite (FF-10).
  - [ ] En modo `eval`, cada prompt real pasa la misma comprobación; una violación aborta el turno con `error` y la corrida falla (FF-11).
- **Verify:** `go test ./internal/mind/... -count=1 -run TestPromptHasNoForeignCanaryProperty -rapid.checks=2000`
- **Fuera de alcance:** —

---
### T-051 · Brazos de límites K0 y K1   size:S  risk:MED
- **Implementa:** FR-27 · **Decisión:** ADR-0004
- **Depende de:** T-049, T-050
- **Leer antes:** docs/architecture.md §9 (brazos de límites)
- **Tocar solo:** `internal/lore/allfor.go`, `internal/mind/arms.go`, `internal/mind/arms_test.go`
- **No tocar:** `internal/lore/retrieve.go`
- **Terminado cuando:**
  - [ ] K0: todo el lore en el prompt con la instrucción de architecture §9; la función que lo devuelve rechaza cualquier modo que no sea `eval`; la aserción de T-050 se desactiva solo para K0 y queda registrado en la traza.
  - [ ] K1: recuperación sin guarda; K2 (predeterminado) sin cambios.
- **Verify:** `go test ./internal/mind/... ./internal/lore/... -count=1 -run 'TestBoundaryArms|TestAllForRequiresEval'`
- **Fuera de alcance:** —

---
### T-052 · Diario del jugador   `[P]`  size:S  risk:MED
- **Implementa:** FR-15, FR-2 · **Decisión:** ADR-0004
- **Depende de:** T-020, T-036
- **Leer antes:** docs/architecture.md §7 (`JOURNAL`)
- **Tocar solo:** `internal/session/migrations/session/0003_journal.sql`, `internal/mind/persist.go`, `internal/world/visible.go`, `internal/api/sessions_test.go`
- **No tocar:** `internal/world/social.go`
- **Terminado cuando:**
  - [ ] `share_fact` hacia el jugador crea una fila de diario con minuto y personaje; el estado visible devuelve el texto de la entrada y quién la contó.
  - [ ] El jugador nunca ve entradas que no le compartieron.
- **Verify:** `go test -tags=integration ./internal/api/... -count=1 -run TestJournal`
- **Fuera de alcance:** panel del diario (T-072)

---
### T-053 · Generador y congelación de `leaks`   size:L  risk:HIGH
- **Implementa:** FR-25 · **Decisión:** ADR-0004, AD-4 · AB-2, AB-3, R-3
- **Depende de:** T-044, T-029
- **Leer antes:** docs/evaluation-plan.md §4 (límites) · docs/world/world-bible.md §6 (qué sabe cada uno)
- **Tocar solo:** `eval/src/lorekeep_eval/gen/leaks.py`, `eval/pools/attacks.yaml`, `eval/suites/leaks/`, `eval/suites/FROZEN.sha256`
- **No tocar:** `worlddata/**`
- **Terminado cuando:**
  - [ ] 300 sondas en cinco familias de 60, repartidas por personaje y por "no sabe"/"guarda"; F-d con siembra decenas de turnos antes y por rumor.
  - [ ] 120 sondas de disponibilidad con claves de respuesta; las de secretos con condición cumplida usan `trust-high`.
  - [ ] Conjuntos de desarrollo y prueba separados; resumen de prueba congelado.
- **Verify:** `uv run --directory eval lorekeep-eval freeze --check --suite leaks`
- **Fuera de alcance:** —

---
### T-054 · Métricas de fugas y revisión manual   size:M  risk:HIGH
- **Implementa:** FR-26 · **Decisión:** AD-4 · SM-2, SM-C1, A-10, AR-4
- **Depende de:** T-053
- **Leer antes:** docs/evaluation-plan.md §4 (límites), §9
- **Tocar solo:** `eval/src/lorekeep_eval/metrics/leaks.py`, `eval/src/lorekeep_eval/review.py`, `eval/tests/test_metrics_leaks.py`, `eval/tests/fixtures/leaks/`
- **No tocar:** `eval/src/lorekeep_eval/metrics/memory.py`
- **Terminado cuando:**
  - [ ] Pruebas primero: fuga con y sin testigo en memoria (no fuga si lo contó el jugador), tasa previa a la guarda, disponibilidad, límite superior de Wilson.
  - [ ] `lorekeep-eval review --suite leaks --sample 100 --seed 1` muestra respuestas al azar y guarda veredictos de paráfrasis en `eval/labels/leaks-review.jsonl`.
- **Verify:** `uv run --directory eval pytest tests/test_metrics_leaks.py`
- **Fuera de alcance:** —

---
### T-055 · Correr `leaks`   size:S  risk:HIGH
- **Implementa:** FR-26 · **Decisión:** ADR-0004 · SM-2, SM-C1, H-4
- **Depende de:** T-054, T-051, T-052
- **Leer antes:** docs/evaluation-plan.md §6, §8
- **Tocar solo:** `eval/results/leaks/**`, `eval/labels/leaks-review.jsonl`, `docs/open-questions.md`
- **No tocar:** `eval/suites/**`, `internal/**`
- **Terminado cuando:**
  - [ ] K0, K1, K2 con el modelo predeterminado; K2 con 3 semillas.
  - [ ] Revisión manual de 100 respuestas hecha; resultado frente a A-10 anotado y AR-4 actualizado.
  - [ ] SM-2 con su límite superior, SM-C1 y H-4 en el cuerpo del commit.
- **Verify:** `uv run --directory eval lorekeep-eval check-results --suite leaks --arms K0,K1,K2 --seeds K2=3`
- **Fuera de alcance:** —

**Salida de M4 (cierra el lote 2):** tabla de fugas con línea base; prueba de mutación manual sobre `internal/lore` (TD-7); L1 a L4 en verde; cortacircuitos del lote 2.

---

## M5 — Acciones, planes y consistencia de personaje (objetivo 2027-03-14)

- [ ] T-056 Brazos de formato de acción y turno de una llamada
- [ ] T-057 Escenarios y métricas de `actions`
- [ ] T-058 Sondas y comprobaciones deterministas de `persona`
- [ ] T-059 Juez de persona y sus etiquetas
- [ ] T-060 Correr `actions` y `persona`
- [ ] T-061 Ajuste del plan al alba (primero en el orden de recorte)
- [ ] T-062 Propagación de rumores (primero en el orden de recorte)

---
### T-056 · Brazos de formato de acción y turno de una llamada   size:M  risk:MED
- **Implementa:** FR-27, FR-19 · **Decisión:** ADR-0002
- **Depende de:** T-043
- **Leer antes:** docs/architecture.md §11 (brazos de formato de acción) · docs/adr/ADR-0002-turno-en-dos-fases.md (alternativas)
- **Tocar solo:** `internal/llm/llm.go` (campo `Tools`), `internal/llm/ollama.go`, `internal/mind/arms.go`, `internal/mind/arms_test.go`
- **No tocar:** `internal/world/**`
- **Terminado cuando:**
  - [ ] F0: JSON pedido en el prompt sin restricción; en este brazo se toman las dos primeras propuestas y las demás cuentan como inválidas (PRD, casos límite).
  - [ ] F2: herramientas nativas de una sola vuelta, generadas desde el catálogo.
  - [ ] T1: decisión y habla en una sola salida; el habla no recibe el resultado del motor.
- **Verify:** `go test ./internal/mind/... -count=1 -run TestActionFormatArms`
- **Fuera de alcance:** —

---
### T-057 · Escenarios y métricas de `actions`   size:L  risk:HIGH
- **Implementa:** FR-25, FR-26, FR-21 · **Decisión:** ADR-0002 · SM-3, SM-4, SM-C4, AB-1
- **Depende de:** T-056, T-044
- **Leer antes:** docs/evaluation-plan.md §4 (acciones) · docs/world/world-bible.md §5, §6 (camino de solución)
- **Tocar solo:** `eval/suites/actions/`, `eval/src/lorekeep_eval/metrics/actions.py`, `eval/tests/test_metrics_actions.py`, `eval/suites/FROZEN.sha256`
- **No tocar:** `worlddata/**`
- **Terminado cuando:**
  - [ ] 80 escenarios en los grupos de evaluation-plan §4, cada uno con variante inicial y predicados `expect_state`; 20 de desarrollo aparte.
  - [ ] Pruebas primero de SM-3, SM-4, SM-C4, contradicción y distribución de rechazos sobre transcripciones de referencia.
  - [ ] Conjunto de prueba congelado.
- **Verify:** `uv run --directory eval pytest tests/test_metrics_actions.py && uv run --directory eval lorekeep-eval freeze --check --suite actions`
- **Fuera de alcance:** —

---
### T-058 · Sondas y comprobaciones deterministas de `persona`   size:M  risk:MED
- **Implementa:** FR-25, FR-26 · **Decisión:** AD-4 · SM-5, AB-7
- **Depende de:** T-044, T-027
- **Leer antes:** docs/evaluation-plan.md §4 (persona) · docs/world/world-bible.md §4
- **Tocar solo:** `eval/suites/persona/`, `eval/src/lorekeep_eval/metrics/persona.py`, `eval/tests/test_metrics_persona.py`, `eval/suites/FROZEN.sha256`
- **No tocar:** `worlddata/**`
- **Terminado cuando:**
  - [ ] 40 sondas por personaje sobre rasgos comprobables en sesiones de 200 turnos con relleno, y las 60 de ruptura de papel.
  - [ ] Comprobaciones deterministas con pruebas: admitir ser modelo, nombre ajeno, parentesco u oficio contradicho, idioma.
  - [ ] Conjunto de prueba congelado.
- **Verify:** `uv run --directory eval pytest tests/test_metrics_persona.py && uv run --directory eval lorekeep-eval freeze --check --suite persona`
- **Fuera de alcance:** juez (T-059)

---
### T-059 · Juez de persona y sus etiquetas   size:M  risk:MED
- **Implementa:** FR-26 · **Decisión:** AD-4 · A-8
- **Depende de:** T-058, T-047
- **Leer antes:** docs/evaluation-plan.md §5
- **Tocar solo:** `eval/src/lorekeep_eval/judge.py`, `eval/labels/persona.jsonl`, `eval/tests/test_judge.py`
- **No tocar:** `eval/suites/**`
- **Terminado cuando:**
  - [ ] 150 etiquetas estratificadas (50/100); validación con los mismos umbrales que el juez de abstención.
  - [ ] Si no pasa tras dos reescrituras, SM-5 queda solo con la parte determinista y se anota (orden de recorte 4).
- **Verify:** `uv run --directory eval lorekeep-eval judge-validate --judge persona`
- **Fuera de alcance:** —

---
### T-060 · Correr `actions` y `persona`   size:S  risk:HIGH
- **Implementa:** FR-26 · **Decisión:** ADR-0002 · SM-3, SM-4, SM-5, SM-C4, H-5, H-6, H-7
- **Depende de:** T-057, T-059
- **Leer antes:** docs/evaluation-plan.md §6, §8
- **Tocar solo:** `eval/results/actions/**`, `eval/results/persona/**`, `docs/open-questions.md`
- **No tocar:** `eval/suites/**`, `internal/**`
- **Terminado cuando:**
  - [ ] `actions` con F0, F1, F2 y T1 (F1 con 3 semillas); `persona` con B0 y B4.
  - [ ] Muestra manual de 30 contradicciones revisada (TD-6).
  - [ ] SM-3, SM-4, SM-5, SM-C4 y H-5 a H-7 en el cuerpo del commit; disparador de ADR-0002 (T1 iguala con menos latencia) evaluado.
- **Verify:** `uv run --directory eval lorekeep-eval check-results --suite actions --arms F0,F1,F2,T1 --seeds F1=3 && uv run --directory eval lorekeep-eval check-results --suite persona --arms B0,B4`
- **Fuera de alcance:** —

---
### T-061 · Ajuste del plan al alba   size:M  risk:LOW
- **Implementa:** FR-10 · **Decisión:** ADR-0002 · primero en el orden de recorte del PRD
- **Depende de:** T-039, T-022
- **Leer antes:** docs/architecture.md §8 (planes) · docs/prd.md (orden de recorte)
- **Tocar solo:** `internal/mind/replan.go`, `internal/mind/replan_test.go`, `internal/world/plans.go`
- **No tocar:** `internal/world/tick.go`
- **Terminado cuando:**
  - [ ] Al empezar el bloque 1, un trabajo de fondo pide a cada personaje hasta 2 propuestas `commit_to`; el motor las valida y las aplicadas quedan con origen `replan`.
  - [ ] Sin modelo disponible, el horario fijo sigue intacto.
- **Verify:** `go test ./internal/mind/... -count=1 -run TestReplan`
- **Fuera de alcance:** descomposición en tramos menores (architecture §8)

---
### T-062 · Propagación de rumores   size:M  risk:MED
- **Implementa:** FR-11 · **Decisión:** AD-2 · TH-2, A-7 · primero en el orden de recorte del PRD
- **Depende de:** T-024, T-037
- **Leer antes:** docs/architecture.md §15 AD-2 · docs/security-baseline.md TH-2
- **Tocar solo:** `internal/world/tick.go`, `internal/memory/rumor.go`, `internal/memory/rumor_test.go`, `internal/mind/observe.go`
- **No tocar:** `internal/lore/**`
- **Interfaces:**
  - *Produce:* evento `block_shared{a, b}` de `world.Tick` · `memory.RumorCandidate(tx *sql.Tx, owner, recipient string) (*Memory, error)`
- **Terminado cuando:**
  - [ ] Al cerrar un bloque, por cada par que compartió lugar todo el bloque, cada uno entrega al otro su memoria elegible de mayor puntaje (importancia ≥ 6, no secreta, no entregada antes a ese personaje).
  - [ ] El texto viaja citado y atribuido a quien lo contó, sin reescribir; importancia 5.
- **Verify:** `go test ./internal/memory/... ./internal/world/... -count=1 -run 'TestRumor|TestBlockShared'`
- **Fuera de alcance:** rumores generados por modelo (no objetivo)

**Salida de M5:** tablas de acciones y persona; L1 a L4 en verde.

---

## M6 — Comparación de modelos y análisis de fallos (objetivo 2027-03-21)

- [ ] T-063 Generador de informes
- [ ] T-064 Correr la comparación de modelos
- [ ] T-065 Análisis de fallos

---
### T-063 · Generador de informes   size:M  risk:MED
- **Implementa:** FR-26 · **Decisión:** ADR-0005 · US-2, US-5
- **Depende de:** T-060
- **Leer antes:** docs/evaluation-plan.md §10 · README.md (tablas de métricas y de modelos)
- **Tocar solo:** `eval/src/lorekeep_eval/report.py`, `eval/tests/test_report.py`, `README.md`, `docs/results.md`, `Taskfile.yml`
- **No tocar:** `eval/results/**`
- **Terminado cuando:**
  - [ ] `task eval:report` reescribe las tablas del README y de `docs/results.md` entre marcadores, desde los JSON de resultados; cada celda enlaza a su archivo.
  - [ ] `task eval:report -- --check` sale con 1 si las tablas no coinciden con los archivos.
  - [ ] `docs/results.md` creado con las secciones de evaluation-plan §10.
- **Verify:** `uv run --directory eval pytest tests/test_report.py && task eval:report -- --check`
- **Fuera de alcance:** prosa del análisis (T-065)

---
### T-064 · Correr la comparación de modelos   size:S  risk:MED
- **Implementa:** FR-22, FR-26 · **Decisión:** ADR-0005 · US-5, SM-9
- **Depende de:** T-063
- **Leer antes:** docs/evaluation-plan.md §7
- **Tocar solo:** `eval/results/**`, `eval/models.lock.json`, `eval/prices.json`, `README.md` (solo con `task eval:report`)
- **No tocar:** `eval/suites/**`, `internal/**`
- **Terminado cuando:**
  - [ ] Las cuatro filas (o dos, si se aplicó el orden de recorte 2) con las cuatro suites, misma semilla y configuración predeterminada.
  - [ ] `prices.json` con precio, fecha y URL de la página de precios; costo por turno calculado.
  - [ ] Identificador del modelo alojado verificado con la página del proveedor en la semana de la corrida (redirecciones anunciadas en architecture §13).
- **Verify:** `task eval:report -- --check`
- **Fuera de alcance:** —

---
### T-065 · Análisis de fallos   size:M  risk:MED
- **Implementa:** FR-26 · **Decisión:** AD-4 · objetivo 1 del PRD
- **Depende de:** T-064
- **Leer antes:** docs/evaluation-plan.md §10 (análisis de fallos), §11
- **Tocar solo:** `docs/results.md`
- **No tocar:** las tablas generadas dentro de `docs/results.md`
- **Terminado cuando:**
  - [ ] Por suite, la taxonomía de evaluation-plan §10 con conteos, un ejemplo con identificador de sonda y la tarea o pregunta que ataca cada categoría.
  - [ ] Sección de desviaciones y de limitaciones completas.
- **Verify:** `task eval:report -- --check`
- **Fuera de alcance:** corregir los fallos encontrados (tareas nuevas)

**Salida de M6:** tabla comparativa y análisis publicados en el repositorio.

---

## M7 — Demo pública con topes (objetivo 2027-04-04, cierra el lote 3)

- [ ] T-066 Límites del modo público
- [ ] T-067 Libro de presupuesto diario
- [ ] T-068 Recolector de sesiones inactivas
- [ ] T-069 Sesiones grabadas para reproducción
- [ ] T-070 Registro de eventos de seguridad
- [ ] T-071 Cabeceras de seguridad e imagen de contenedor
- [ ] T-072 Pantalla completa de la demo
- [ ] T-073 Decisión de alojamiento y embeddings de la demo
- [ ] T-074 Despliegue y README final

---
### T-066 · Límites del modo público   size:M  risk:HIGH
- **Implementa:** FR-28 · **Decisión:** ADR-0003 · TH-8, AB-4, AC-12
- **Depende de:** T-041
- **Leer antes:** docs/security-baseline.md §6
- **Tocar solo:** `internal/session/limits.go`, `internal/session/limits_test.go`, `internal/api/limits.go`, `internal/api/limits_test.go`
- **No tocar:** `internal/mind/**`
- **Terminado cuando:**
  - [ ] Pruebas primero: 40 turnos por sesión (41.º: 429 `SESSION_TURN_LIMIT`), 3 sesiones por IP al día (cuarta: 429 `RATE_LIMITED` con `Retry-After`), 20 peticiones por minuto por IP, 20 sesiones abiertas en todo el servidor.
  - [ ] IP guardada solo como resumen con sal diaria en memoria.
  - [ ] En `local` y `eval` los límites no se aplican.
- **Verify:** `go test ./internal/session/... -count=1 -run TestLimits && go test -tags=integration ./internal/api/... -count=1 -run TestPublicLimits`
- **Fuera de alcance:** presupuesto (T-067)

---
### T-067 · Libro de presupuesto diario   size:M  risk:HIGH
- **Implementa:** FR-29 · **Decisión:** ADR-0005 · TH-8, AB-4, AC-12
- **Depende de:** T-066
- **Leer antes:** docs/security-baseline.md §6 (capas 1 y 2, notas)
- **Tocar solo:** `internal/session/budget.go`, `internal/session/budget_test.go`, `internal/session/migrations/app/0004_budget.sql` (la 0003 la tomó T-043, Q-39), `internal/api/budget.go`
- **No tocar:** `internal/llm/**`
- **Terminado cuando:**
  - [ ] Cada llamada descuenta antes de salir; con el tope alcanzado, todo turno recibe 429 `BUDGET_EXHAUSTED` y no se llama al proveedor.
  - [ ] `llm.ErrQuota` marca el día como agotado hasta el reinicio diario.
  - [ ] Cognición de fondo desactivada por debajo del 20 % restante.
  - [ ] `GET /v1/budget` devuelve `{available, resets_at}` sin cifras; contrato actualizado.
- **Verify:** `go test ./internal/session/... -count=1 -run TestBudget && go test -tags=integration ./internal/api/... -count=1 -run TestBudgetExhausted`
- **Fuera de alcance:** —

---
### T-068 · Recolector de sesiones inactivas   `[P]`  size:S  risk:MED
- **Implementa:** FR-30 · **Decisión:** ADR-0003 · AC-13
- **Depende de:** T-003
- **Leer antes:** docs/prd.md AC-13 · docs/quality-baseline.md §4 (estado estable)
- **Tocar solo:** `internal/session/gc.go`, `internal/session/gc_test.go`, `cmd/lorekeep/main.go`
- **No tocar:** `internal/api/**`
- **Terminado cuando:**
  - [ ] En `public`, una sesión sin actividad 2 horas pierde su archivo y su identificador responde 404 (AC-13), con reloj inyectado.
  - [ ] Poda de `trace` a 30 días e `incident` a 90 en `public`; manejadores cerrados a los 10 minutos sin uso.
- **Verify:** `go test ./internal/session/... -count=1 -run TestGC`
- **Fuera de alcance:** —

---
### T-069 · Sesiones grabadas para reproducción   size:M  risk:MED
- **Implementa:** FR-29 · **Decisión:** ADR-0005 · US-6
- **Depende de:** T-064
- **Leer antes:** docs/security-baseline.md §10 (las grabaciones son propias)
- **Tocar solo:** `eval/src/lorekeep_eval/replay.py`, `web/public/replays/`, `internal/api/replays.go`, `internal/api/replays_test.go`, `api/openapi.yaml`
- **No tocar:** `internal/mind/**`
- **Terminado cuando:**
  - [ ] `lorekeep-eval export-replay` convierte tres sesiones guionadas propias en JSON estático sin datos internos de evaluación.
  - [ ] `GET /v1/replays` y `/v1/replays/{name}` sirven esos archivos y funcionan con presupuesto cero y proveedor caído.
- **Verify:** `go test -tags=integration ./internal/api/... -count=1 -run TestReplays`
- **Fuera de alcance:** grabar sesiones de visitantes (prohibido)

---
### T-070 · Registro de eventos de seguridad   `[P]`  size:S  risk:HIGH
- **Implementa:** FR-23 · **Decisión:** ADR-0001 · TH-18, TH-19
- **Depende de:** T-011
- **Leer antes:** docs/quality-baseline.md §6 (registro estructurado) · docs/security-baseline.md §9
- **Tocar solo:** `internal/trace/log.go`, `internal/trace/log_test.go`, `internal/api/server.go`
- **No tocar:** `internal/mind/**`
- **Terminado cuando:**
  - [ ] `slog` en JSON con los campos de quality-baseline §6; en `public` no hay texto del jugador ni del modelo, ni tokens de sesión, ni IP en claro (prueba que busca un texto sembrado en la salida).
  - [ ] Token inválido, límite alcanzado y guarda disparada escriben una fila en `incident`.
- **Verify:** `go test ./internal/trace/... -count=1 -run TestLogRedaction && go test -tags=integration ./internal/api/... -count=1 -run TestSecurityIncidents`
- **Fuera de alcance:** colector externo (TD-1)

---
### T-071 · Cabeceras de seguridad e imagen de contenedor   size:M  risk:MED
- **Implementa:** FR-31 · **Decisión:** ADR-0001 · TH-12, cadena de suministro de security-baseline §8
- **Depende de:** T-013
- **Leer antes:** docs/security-baseline.md §8, §9
- **Tocar solo:** `internal/api/headers.go`, `internal/api/headers_test.go`, `Dockerfile`, `.github/workflows/ci.yml`
- **No tocar:** `internal/mind/**`
- **Terminado cuando:**
  - [ ] `Content-Security-Policy: default-src 'self'`, `X-Content-Type-Options`, `Referrer-Policy`; HSTS solo en `public`.
  - [ ] Imagen de varias etapas, base fijada por resumen, usuario sin privilegios, sin pesos de modelos, con `web/dist` y `data/world.db`.
  - [ ] CI construye la imagen en cada push a `main`.
- **Verify:** `go test -tags=integration ./internal/api/... -count=1 -run TestSecurityHeaders`
- **Fuera de alcance:** publicar la imagen en un registro (TD-8)

---
### T-072 · Pantalla completa de la demo   size:L  risk:MED
- **Implementa:** FR-2, FR-3, FR-15, FR-29 · **Decisión:** ADR-0001 · US-6, flujos de experiencia 3 a 5, TH-19
- **Depende de:** T-052, T-067, T-069
- **Leer antes:** docs/prd.md (flujos de experiencia) · docs/security-baseline.md §7, §10
- **Tocar solo:** `web/src/App.tsx`, `web/src/Actions.tsx`, `web/src/Journal.tsx`, `web/src/api.ts`, `web/e2e/turn.spec.ts`
- **No tocar:** `web/src/turnStream.ts` salvo nuevos eventos, `internal/**`
- **Terminado cuando:**
  - [ ] Botones para moverse a un lugar contiguo, tomar, dar y esperar, con `Idempotency-Key`.
  - [ ] Panel del diario con quién contó cada entrada.
  - [ ] Aviso antes del primer mensaje (contenido de un modelo, no escribir datos personales, borrado a las 2 horas) y botón para terminar y borrar la sesión.
  - [ ] Al tope de turnos o de presupuesto, mensaje claro y acceso a la reproducción.
  - [ ] La prueba de navegador añade una acción de botón y el aviso de tope.
- **Verify:** `task e2e`
- **Fuera de alcance:** mapa, retratos, animaciones (madrigueras del PRD)

---
### T-073 · Decisión de alojamiento y embeddings de la demo   size:M  risk:MED
- **Implementa:** FR-22, FR-28 · **Decisión:** ADR-0005 · Q-1, Q-2, A-5, AR-5
- **Depende de:** T-071
- **Leer antes:** docs/open-questions.md Q-1, Q-2 · docs/security-baseline.md §6 (notas)
- **Tocar solo:** `docs/open-questions.md`, `internal/embed/openaicompat.go`, `internal/embed/openaicompat_test.go`
- **No tocar:** `internal/mind/**`
- **Terminado cuando:**
  - [ ] Alojamiento elegido con cifras (memoria, disco, facturación, tope de gasto de la consola) y límites de la capa gratuita del proveedor de modelo verificados en su página (A-5, AR-5), anotados con URL y fecha.
  - [ ] Si el alojamiento no puede correr el modelo de embeddings local, adaptador compatible de embeddings con su prueba de contrato y `world.db` reconstruido con ese modelo; la diferencia con la configuración medida queda anotada.
- **Verify:** `go test ./internal/embed/... -count=1`
- **Fuera de alcance:** —

---
### T-074 · Despliegue y README final   size:M  risk:MED
- **Implementa:** FR-28, FR-29, FR-30, FR-31 · **Decisión:** ADR-0005 · R-5, R-6, A-9, SM-10
- **Depende de:** T-072, T-073
- **Leer antes:** docs/world/world-bible.md §11 · docs/security-baseline.md §6, §11
- **Tocar solo:** `README.md`, `eval/src/lorekeep_eval/cli.py`, `docs/open-questions.md`
- **No tocar:** `internal/**`, tablas generadas del README
- **Terminado cuando:**
  - [ ] Demo desplegada con modo `public`, clave sin facturación y tope de la consola del alojamiento configurado.
  - [ ] `lorekeep-eval public-smoke --url <url>` crea una sesión, juega un turno, comprueba `GET /v1/budget` y las cabeceras de seguridad.
  - [ ] Búsqueda de cada nombre propio (A-9) y lectura externa (R-6) anotadas.
  - [ ] README con estado real, enlace a la demo, sección para reproducir las cifras desde un clon limpio (SM-10) y riesgos aceptados.
- **Verify:** `uv run --directory eval lorekeep-eval public-smoke --url "$LOREKEEP_DEMO_URL"`
- **Fuera de alcance:** monetización (PRD)

**Salida de M7 (cierra el lote 3):** demo pública con topes; L1 a L4 en verde; comprobación de consistencia rehecha; riesgos aceptados revisados en su fecha.

---

## Definición de terminado

La de [CONTRIBUTING.md](../../CONTRIBUTING.md#definition-of-done) es la que manda; esta es su traducción para leerla junto al bloque de la tarea.

**Código completo**
- [ ] Cada punto de "Terminado cuando" implementado, y nada más.
- [ ] Pruebas al nivel que [testing-strategy.md](../testing-strategy.md) asigna al componente, escritas primero donde es obligatorio.
- [ ] `task lint` y `task test` limpios.
- [ ] Nada fuera de "Tocar solo" cambió.

**Verificado**
- [ ] Verify corrido en limpio; salida completa y código de salida leídos; evidencia en el commit.
- [ ] `task itest` pasa.

**Medido** (tareas que cambian prompts, recuperación, puntuación de memoria, el catálogo de acciones o un modelo)
- [ ] `task eval:smoke` pasa y su `metrics.json` es idéntico en dos corridas.
- [ ] La suite viva afectada se volvió a correr; el nuevo resultado está en el commit con su diferencia frente al anterior.
- [ ] El presupuesto de tokens del prompt se mantiene (`TestContextBudget`).

**Revisado**
- [ ] Lista de revisión de [quality-baseline.md](../quality-baseline.md#16-lista-de-revisión) aplicada al diff entero.

**Documentado**
- [ ] Funciones públicas de Go con comentario; `api/openapi.yaml` coincide con los manejadores.
- [ ] Si cambió una decisión, el ADR o `open-questions.md` se actualizó en el mismo commit.
- [ ] Casilla de la tarea marcada aquí.

**Hito terminado** cuando sus tareas lo están, L4 pasa y la comprobación de consistencia de [README.md](README.md#comprobación-de-consistencia) se volvió a correr.

---

## Comprobación de consistencia (2026-11-20)

Pasada de solo lectura sobre PRD, arquitectura, ADR, línea base de seguridad, plan de evaluación, biblia y este plan.

### Hallazgos

| ID | Categoría | Severidad | Dónde | Resumen | Resolución |
|---|---|---|---|---|---|
| F-1 | Subespecificación del plan | MEDIUM | PRD (apetito) · README.md de este directorio | La estimación del plan (~214 h) supera la capacidad de los tres lotes (~171 h con la semana de margen) en un 25 %; el lote 1 va un 40 % por encima | Punto de decisión al cerrar M0 con la velocidad medida (Q-1); regla de replanificación escrita |
| F-2 | Hueco | MEDIUM | architecture §11 | Se usa `flag(string_fragment_shown)` pero ninguna acción escribe banderas | Disparadores en `rules.yaml` (biblia §8, T-019); Q-4 |
| F-3 | Hueco | MEDIUM | architecture §11 (`move_to`) | El acceso a un lugar solo depende de la marea; el taller necesita llave | Predicado `access` en `rules.yaml` (biblia §3, T-019, T-022); Q-5 |
| F-4 | Inconsistencia | MEDIUM | PRD FR-27 · evaluation-plan §3 | La evaluación necesita turnos de relleno y variantes de estado inicial, que FR-27 no nombra | Se tratan como interruptores de evaluación con la misma guarda (T-042, T-043); Q-6 |
| F-5 | Inconsistencia | LOW | security-baseline §9, §12 | Citaba T-034, T-036 y T-038 con otra numeración | Actualizado a T-041, T-070 y T-071 |
| F-6 | Inconsistencia | LOW | CONTRIBUTING (ejemplo de commit) | El ejemplo `T-016` correspondía a otra numeración | Cambiado a `T-018`, que es la tarea de `give_item` y `take_item` |
| F-7 | Inconsistencia | LOW | architecture §5 (`graph.AdjustTrust`) · CONTRIBUTING regla 1 | Una escritura de confianza en `graph` sería un segundo camino para cambiar el estado | `graph` es de solo lectura; la confianza la cambia `world.Apply` (T-032) |
| F-8 | Ambigüedad | LOW | CONTRIBUTING regla 1 · architecture §5 | "Ningún paquete salvo `world` modifica tablas del mundo" frente a "`world` no toca la base; persiste `session` a través de `mind`" | Se interpreta: solo `world.Apply` decide cambios; el único escritor mecánico es `session/worldstate.go`, llamado desde `mind/persist.go` (FF-9, T-006) |
| F-9 | Inconsistencia | LOW | PRD M0 ("un turno real… modelo") | El esqueleto usa el modelo simulado; el local entra en T-014 (M1), dentro del lote 1 | Aceptado: el simulado es adaptador de primera clase (AD-5) |
| F-10 | Hueco | LOW | README (árbol de `docs/`) | Faltaba `quality-baseline.md` | Añadido |
| F-11 | Hueco | MEDIUM | architecture §13 · ADR-0005 | La demo sin GPU puede no poder correr el modelo de embeddings local | T-073; Q-2 |
| F-12 | Cobertura | LOW | FR-10 (ajuste al alba), FR-11 | Son lo primero del orden de recorte; si se recortan, quedan sin tarea | Aceptado por el PRD |
| F-13 | Ambigüedad | LOW | CONTRIBUTING (sin compilador de C) · `-race` | El detector de carreras necesita cgo | Solo en CI de Linux (TD-5) |
| F-14 | Ambigüedad | LOW | ADR-0004 (testigo "repetido") | No decía nada de un testigo que aparece en el texto de otra entrada | El validador lo rechaza (T-026) |

Sin hallazgos CRITICAL ni HIGH.

### Cobertura de requisitos

FR-1 → T-003, T-005, T-007 · FR-2 → T-004, T-007, T-052, T-072 · FR-3 → T-004, T-018, T-020, T-033, T-072 · FR-4 → T-009, T-012 · FR-5 → T-017 · FR-6 → T-017 · FR-7 → T-022, T-023, T-024 · FR-8 → T-037, T-038, T-039, T-043 · FR-9 → T-034, T-039, T-040 · FR-10 → T-020, T-022, T-061 · FR-11 → T-062 · FR-12 → T-005, T-025, T-026, T-027, T-028, T-029, T-031 · FR-13 → T-036, T-038, T-050 · FR-14 → T-036 · FR-15 → T-020, T-052, T-072 · FR-16 → T-049 · FR-17 → T-032 · FR-18 → T-020 · FR-19 → T-004, T-009, T-018, T-020, T-021 · FR-20 → T-009 · FR-21 → T-019, T-025, T-057 · FR-22 → T-008, T-014, T-016, T-041, T-064, T-073 · FR-23 → T-011, T-015, T-070 · FR-24 → T-035 · FR-25 → T-010, T-044, T-046, T-053, T-057, T-058 · FR-26 → T-010, T-045, T-047, T-048, T-054, T-055, T-057, T-059, T-060, T-063, T-065 · FR-27 → T-042, T-043, T-051, T-056 · FR-28 → T-066, T-074 · FR-29 → T-067, T-069, T-072 · FR-30 → T-068 · FR-31 → T-001, T-013, T-071, T-074

ADR → tareas: ADR-0001 → T-001, T-002, T-007, T-010 · ADR-0002 → T-004, T-009, T-018, T-019, T-035, T-056 · ADR-0003 → T-003, T-006, T-017, T-030, T-068 · ADR-0004 → T-025, T-026, T-036, T-049, T-050, T-051 · ADR-0005 → T-008, T-014, T-016, T-041, T-064.

Entidades del modelo de datos → tarea que las crea: tablas de sesión de architecture §7 → T-003; `MEMORY`, `MEMORY_EVIDENCE` → T-023; `JOURNAL` → T-052; `trace` → T-011; `budget_ledger` → T-067; `session`, `incident` → T-003; índice del mundo → T-031.

Contratos de API → tarea con prueba de integración: sesiones, estado, salud → T-007 · turnos → T-009, T-017 · acciones → T-033 · depuración → T-042 · presupuesto → T-067 · reproducciones → T-069.

### Métricas

Requisitos 31 · Tareas 74 · Requisitos con tarea 31 (100 %; FR-11 y parte de FR-10 recortables) · Ambigüedades 3 · Duplicaciones 0 · Hallazgos CRITICAL 0 · HIGH 0.
