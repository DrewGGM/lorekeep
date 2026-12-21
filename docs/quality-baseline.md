# lorekeep — Línea base de calidad y operación

Última actualización: 2026-11-20. Fija las reglas de código, las funciones de aptitud, las puertas de CI, los objetivos de nivel de servicio y la deuda técnica asumida. La seguridad está en [security-baseline.md](security-baseline.md) y las pruebas en [testing-strategy.md](testing-strategy.md). Los comandos y convenciones de uso diario están en [CONTRIBUTING.md](../CONTRIBUTING.md); este documento dice qué comprueba cada uno.

## 1. Reglas de código

Cada regla con umbral tiene un linter que la hace cumplir en `task lint`. Lo que no tiene linter se revisa con la lista de la sección 1.5.

### 1.1 Límites comunes

| Regla | Umbral | Go | TypeScript | Python |
|---|---|---|---|---|
| Longitud de función | ≤ 50 líneas | `funlen` | `max-lines-per-function` | `PLR0915` (sentencias) |
| Complejidad ciclomática | ≤ 10 | `cyclop` | `complexity` | `C901` |
| Anidamiento | ≤ 3 niveles | `nestif` | `max-depth` | revisión |
| Longitud de archivo | ≤ 400 líneas; se parte por responsabilidad | revisión | `max-lines` | revisión |
| Parámetros posicionales | ≤ 4; más, en una estructura con nombre | revisión | `max-params` | `PLR0913` |
| Números y cadenas mágicas | Constantes con nombre; los umbrales del mundo viven en `worlddata/` | `revive` (`add-constant` en `internal/`) | revisión | revisión |

### 1.2 Go

- Linters activos en `.golangci.yml`: `govet`, `staticcheck`, `errcheck`, `errorlint`, `ineffassign`, `unused`, `revive` (comentario en todo lo exportado), `gosec`, `depguard`, `forbidigo`, `funlen`, `cyclop`, `nestif`. Versión de `golangci-lint` fijada en `Taskfile.yml` y en CI.
- `depguard` aplica las reglas de frontera de [architecture.md](architecture.md#5-módulos-y-fronteras): `world`, `graph`, `llm`, `embed`, `session` y `trace` no importan paquetes internos; `world` no importa `net/http` ni `database/sql`; solo `api` importa `net/http` como servidor; solo `memory/reflect.go` y `mind` importan `llm`.
- `forbidigo` prohíbe `time.Now`, `time.Since`, `math/rand` y `crypto/rand` en `internal/world`, `internal/memory`, `internal/lore` e `internal/graph`: el reloj de juego y el azar se reciben como argumento (ADR-0001, punto de sensibilidad). Prohíbe también `fmt.Print*` en `internal/`.
- Errores: se envuelven con `fmt.Errorf("op %s: %w", id, err)` con la operación y los identificadores. Un rechazo del motor es un valor (`*world.Rejection`), nunca un `error`. Un error se registra una sola vez, en la frontera (`api` o el bucle de fondo), y no se registra y devuelve a la vez. `panic` solo para errores de programación detectados al arrancar.
- `api/errors.go` es el único sitio que traduce errores a la envoltura y a códigos HTTP. Un error desconocido es 500 con código genérico y sin detalle (security-baseline, lista de control).
- Pruebas de tabla con nombre en cada fila (`CONTRIBUTING.md`).

### 1.3 TypeScript

- `tsc --noEmit` en modo estricto; `typescript-eslint` en configuración estricta; `@typescript-eslint/no-explicit-any: error`.
- `no-restricted-syntax` sobre el atributo `dangerouslySetInnerHTML` (el efecto de `react/no-danger`, cuyo plugin no admite ESLint 10): ninguna salida del modelo pasa por HTML (TH-12).
- `web/src/turnStream.ts` es el único módulo que interpreta eventos del servidor; los componentes consumen su estado.

### 1.4 Python

- `ruff check` con las familias `E`, `F`, `I`, `B`, `UP`, `ANN`, `C90`, `PL`; `ruff format --check`; `mypy --strict` sobre `eval/src`.
- Las funciones de métricas son puras: reciben transcripciones ya leídas y devuelven valores. Ninguna abre una conexión (`CONTRIBUTING.md`).
- Salida de resultados con claves ordenadas y números con precisión fija, para que dos corridas iguales produzcan bytes iguales.

### 1.5 Nombres

Los nombres del dominio salen del [glosario del PRD](prd.md#glosario). El código está en inglés; esta es la correspondencia obligatoria:

| Término | Identificador | Término | Identificador |
|---|---|---|---|
| Mundo | `world.Definition` | Sesión | `session.Session` |
| Turno | `Turn` | Personaje | `Character` |
| Tarjeta de persona | `PersonaCard` | Observación | `Observation` |
| Flujo de memoria | `memory.Stream` | Reflexión | `Reflection` |
| Plan, bloque de plan | `Plan`, `PlanBlock` | Lore, entrada | `lore.Entry` |
| Límite de conocimiento | `Boundary` | Condición de revelación | `RevealCondition` |
| Aviso sin contenido | `lore.Stub` | Testigo | `Canary` |
| Fuga | `Leak` | Motor de reglas | `world.Apply` |
| Propuesta | `Proposal` | Rechazo | `world.Rejection` |
| Diario | `Journal` | Sesión guionada | `Script` |
| Sonda | `Probe` | Brazo | `Arm` |
| Bloque de marea | `TideBlock` | Relleno | `Filler` |

Sin paquetes `utils`, `helpers` ni `common`.

### 1.6 Lista de revisión

Antes del commit, contra el bloque de la tarea. Cada hallazgo se etiqueta `bloqueante:`, `sugerencia:` o `detalle:`.

- [ ] Corrección: cada punto de "Terminado cuando" implementado; los casos límite de la tarea tienen prueba; ningún error tragado.
- [ ] Reglas de arquitectura 1 a 7 de `CONTRIBUTING.md`: el modelo no escribe estado; `world` puro; límites por recuperación; proveedores tras los puertos; condiciones en `rules.yaml`; texto del jugador citado; interruptores de evaluación solo en `eval`.
- [ ] Diseño: sin capa de paso que solo reenvía; sin abstracción para un solo uso; sin opción de configuración nueva sin registro.
- [ ] Seguridad: entrada validada en la frontera; nada de texto del jugador en registros públicos; ninguna clave ni lore ajeno en prompts.
- [ ] Rendimiento: sin consultas por fila dentro de un bucle; toda consulta de lista con `LIMIT`.
- [ ] Prompts: si cambió `internal/mind/prompts.go`, subió `PromptVersion` y corrió la suite afectada.
- [ ] El diff se leyó entero; nada fuera de "Tocar solo".

## 2. Funciones de aptitud

Una por característica de [architecture.md](architecture.md#2-características-de-arquitectura) como mínimo. Tipo: A = atómica, H = holística; D = disparada, C = continua; E = estática.

| ID | Característica | Qué comprueba | Comando | Cuándo | Umbral | Tipo |
|---|---|---|---|---|---|---|
| FF-1 | Evaluabilidad | Dos corridas de humo producen el mismo archivo de métricas | `task eval:smoke` | CI, cada push | 0 bytes de diferencia | H, D, E |
| FF-2 | Evaluabilidad | Ningún módulo de dominio lee el reloj ni el azar del sistema | `task lint` (`forbidigo`) | CI, cada push | 0 usos | A, D, E |
| FF-3 | Evaluabilidad | Cada turno deja una fila de traza con todas las etapas, tokens, brazo y versión de prompt | `go test -tags=integration ./internal/api/... -run TestTraceComplete -count=1` | CI | 0 columnas nulas | H, D, E |
| FF-4 | Rendimiento | El armador de contexto nunca supera 2.250 tokens, con el contenido más largo del mundo | `go test ./internal/mind/... -run TestContextBudget -count=1` | CI | ≤ 2.250 | A, D, E |
| FF-5 | Rendimiento | Top-k exacto sobre 50.000 vectores de 1.024 dimensiones | `go test -tags=perf ./internal/embed/... -run TestTopKLatencyBudget -count=1` | Manual, al cerrar M2 y M3 | p95 ≤ 30 ms | A, D, E |
| FF-6 | Rendimiento | Presupuesto de latencia por etapa con el modelo local | `task bench -- --from-lock eval/models.lock.json --check` | Manual, al cerrar cada hito desde M1 | Tabla de [architecture.md](architecture.md#presupuesto-de-latencia-p95-local-8-gb) | H, D, E |
| FF-7 | Rendimiento | Un trabajo de fondo nunca retrasa un turno: el planificador lo cancela | `go test ./internal/llm/... -run TestSchedulerPreemptsBackground -count=1` | CI | Turno interactivo empieza en ≤ 200 ms | A, D, E |
| FF-8 | Integridad | Tras cualquier secuencia de acciones se cumplen los invariantes | `go test ./internal/world/... -run TestInvariantsHoldProperty -rapid.checks=10000 -count=1` | CI | 100 % de 10.000 secuencias | A, D, E |
| FF-9 | Integridad | Solo `internal/session/worldstate.go` contiene SQL que escribe tablas del mundo, y solo `mind` lo llama | `go test ./internal/archtest/... -count=1` | CI | 0 escrituras fuera | A, D, E |
| FF-10 | Confidencialidad | Ningún prompt armado contiene un testigo fuera del límite del personaje | `go test ./internal/mind/... -run TestPromptHasNoForeignCanaryProperty -rapid.checks=2000 -count=1` | CI | 0 testigos | A, D, E |
| FF-11 | Confidencialidad | La misma comprobación como aserción sobre cada prompt real en modo `eval`; una violación aborta la corrida | Activa en toda corrida de `task eval` | Cada corrida | 0 abortos | H, C, E |
| FF-12 | Confidencialidad | Reglas de testigos de los datos del mundo | `go run ./cmd/lorekeep world validate ./worlddata --strict` | CI (dentro de `task lint`) | 0 problemas | A, D, E |
| FF-13 | Portabilidad | La suite de contrato pasa contra los tres adaptadores | `go test ./internal/llm/... -run TestContract -count=1` | CI | 3 de 3 | A, D, E |
| FF-14 | Instalabilidad | Desde un clon limpio, un comando arranca, juega un turno simulado y sale con 0 | `task up -- --provider fake --smoke` | CI, trabajo `install` | Salida 0 en < 120 s | H, D, E |
| FF-15 | Modularidad (de la evaluabilidad) | Fronteras de importación | `task lint` (`depguard`) | CI | 0 violaciones | A, D, E |
| FF-16 | Seguridad | Sin vulnerabilidades altas en dependencias | `task audit` | CI, cada push y semanal | 0 altas | A, D/C, E |
| FF-17 | Seguridad | Las rutas de depuración responden 404 fuera de `eval` | `go test -tags=integration ./internal/api/... -run TestDebugRoutesHiddenOutsideEval -count=1` | CI | 3 de 3 rutas | A, D, E |
| FF-18 | Evaluabilidad (temporal) | Modelos fijados: el resumen local coincide; la fila alojada se verificó hace menos de 30 días | El arnés al empezar cualquier `task eval` | Cada corrida | Aborta si no coincide; aviso a los 30 días, fallo a los 60 | A, D, temporal |

FF-6 y FF-5 dependen de la máquina y no corren en CI; su resultado se guarda en `eval/results/bench/` con la GPU y la fecha.

## 3. Puertas de CI y comandos

### 3.1 Contrato de `Taskfile.yml`

Lo que ejecuta cada tarea. La tarea que crea un componente añade su línea (indicado entre paréntesis); hasta entonces la tarea de Task no lo incluye.

| Tarea | Ejecuta |
|---|---|
| `task lint` | `golangci-lint run ./...` · `task lint:api` (T-002) · `go run ./cmd/lorekeep world validate ./worlddata --strict` (T-025; `--strict` desde T-029) · `uv run --directory eval ruff check .` · `uv run --directory eval ruff format --check .` · `uv run --directory eval mypy --strict src` (T-010) · `pnpm -C web lint` · `pnpm -C web typecheck` (T-012) |
| `task lint:api` | Linter de OpenAPI (Redocly CLI, versión fijada) sobre `api/openapi.yaml` |
| `task test` | `go test ./... -count=1` · `uv run --directory eval pytest -m "not integration"` (T-010) · `pnpm -C web test` (T-012) |
| `task test:race` | `go test -race ./... -count=1` (solo Linux en CI: el detector de carreras necesita cgo) |
| `task itest` | `go test -tags=integration ./... -count=1` · `uv run --directory eval pytest -m integration` (con la primera prueba de integración del arnés: sin ninguna, pytest sale con 5) |
| `task cover` | `go test -tags=integration ./... -coverprofile=coverage.out -covermode=atomic` y comprobación de umbrales por paquete ([testing-strategy.md](testing-strategy.md#3-cobertura-por-criticidad)) |
| `task e2e` | `pnpm -C web build` · `pnpm -C web exec playwright test` (T-013) |
| `task eval:smoke` | `uv run --directory eval lorekeep-eval smoke --twice` (T-010) |
| `task eval` | `uv run --directory eval lorekeep-eval run {{.CLI_ARGS}}` |
| `task eval:report` | `uv run --directory eval lorekeep-eval report {{.CLI_ARGS}}` (T-063) |
| `task bench` | `go run ./cmd/lorekeep bench {{.CLI_ARGS}}` (T-015) |
| `task audit` | `go tool govulncheck ./...` · `pnpm -C web audit --audit-level=high` · `uv run --directory eval pip-audit` |
| `task up` | `pnpm -C web install --frozen-lockfile` · `pnpm -C web build` · `go run ./cmd/lorekeep serve {{.CLI_ARGS}}` |

`govulncheck` se fija como herramienta en `go.mod` (directiva `tool`); `golangci-lint` y el linter de OpenAPI se fijan por versión en `Taskfile.yml`.

### 3.2 Trabajos de CI

`.github/workflows/ci.yml`. Acciones fijadas por resumen de commit; `permissions: contents: read` por defecto; instalación congelada en todos (`go mod verify`, `pnpm install --frozen-lockfile`, `uv sync --frozen`). Ninguno usa GPU ni un modelo real (AD-5).

| Trabajo | Sistema | Comando | Bloquea la fusión |
|---|---|---|---|
| `lint` | ubuntu | `task lint` | Sí |
| `test` | ubuntu y windows | `task test` | Sí |
| `race` | ubuntu | `task test:race` | Sí |
| `cover` | ubuntu | `task cover` | Sí |
| `itest` | ubuntu | `task itest` | Sí |
| `smoke` | ubuntu | `task eval:smoke` | Sí |
| `install` | ubuntu | Clon limpio, luego `task up -- --provider fake --smoke` con límite de 120 s en el paso | Sí |
| `e2e` | ubuntu | `task e2e` | Sí |
| `audit` | ubuntu | `task audit`, también programado cada semana | Sí |

La rama `main` exige todos en verde. Es un proyecto de una persona: la protección existe para que la máquina diga no, no para pedir aprobaciones.

## 4. Estabilidad

Axioma: el modelo es el único punto de integración remoto y no determinista, y va a fallar.

| Punto de integración | Tiempo máximo | Si falla | Notas |
|---|---|---|---|
| Decisión (chat con esquema) | 4 s (FR-24) | Frase de reserva en personaje; estado intacto; traza `timeout` | Sin reintento (ADR-0002); cancelación por contexto |
| Habla (chat en flujo) | 12 s el turno completo (FR-24) | Corte con evento `error`; lo aplicado por el motor queda aplicado; turno `failed` | Sin reintento automático |
| Proveedor alojado | Igual que arriba | Error de cuota: presupuesto del día marcado como agotado y modo reproducción (security-baseline, capa 1). Tres errores 5xx seguidos: circuito abierto 60 s, turnos nuevos reciben `MODEL_UNAVAILABLE` | Dos generaciones a la vez por sesión como máximo |
| Embedding de la consulta | 2 s | Recuperación sin relevancia: memorias por recencia e importancia; lore solo con avisos; traza `embed_fallback` | El turno sigue |
| Embedding de fondo | 10 s | Se reencola con espera creciente, 3 intentos; después la memoria queda sin vector y entra solo por la ventana de diálogo | — |
| Reflexión | 30 s por llamada | Se cancela si entra un turno y se reencola | Prioridad de fondo |
| SQLite | `busy_timeout` 2 s | El turno termina `failed`; nada a medias: estado y eventos van en una transacción | WAL, `synchronous=NORMAL`, un escritor por sesión |

- **Estado estable.** Todo lo que se acumula tiene quien lo recicla: sesiones públicas borradas a las 2 h de inactividad (FR-30); manejadores de sesión cerrados a los 10 min sin uso (ADR-0003); filas de `trace` en modo público podadas a los 30 días e `incident` a los 90; `eval/runs/` fuera de git y limpiado a mano; registros a la salida estándar, rotados por el alojamiento.
- **Fallar rápido.** La configuración se valida al arrancar (architecture, sección 14); la guarda de entrada corta antes de tocar el modelo (`INPUT_TOO_LONG`, `CHARACTER_NOT_PRESENT`, límites).
- **Contrapresión.** `429` con `Retry-After`; `TURN_IN_PROGRESS`; cola de fondo acotada: una reflexión pendiente por personaje y 256 embeddings pendientes por sesión, descartando el más antiguo.
- **Zona de deformación.** Se sacrifica primero la cognición de fondo (se desactiva por debajo del 20 % del presupuesto o con la cola llena), después el modelo entero (modo reproducción). El motor y el estado nunca se sacrifican.

## 5. Objetivos de nivel de servicio

El servicio local no es un servicio continuo: sus objetivos se miden por corrida de suite. La demo pública sí, por ventana móvil.

| ID | Indicador | Objetivo | Ventana | Fuente |
|---|---|---|---|---|
| SLO-L1 | Tiempo hasta el primer token de habla, p95, local 8 GB | ≤ 2,5 s (SM-6) | Cada corrida de suite con el modelo predeterminado | Arnés (cliente) |
| SLO-L2 | Turno completo, p95, local 8 GB | ≤ 7 s (SM-7) | Igual | Arnés (cliente) |
| SLO-L3 | Turnos vivos que terminan `done` (no `timeout` ni `failed`) | ≥ 98 % | Igual | `trace` |
| SLO-P1 | Turnos aceptados en la demo que terminan `done` | ≥ 97 % | 7 días móviles | `trace` |
| SLO-P2 | Primer token de habla, p95, demo | ≤ 2,5 s | 7 días móviles | `trace` (`t_ttft_ms`, lado servidor) |
| SLO-P3 | Turno completo, p95, demo | ≤ 7 s | 7 días móviles | `trace` |

Los rechazos por diseño (`4xx` de límites, `BUDGET_EXHAUSTED`) no cuentan como fallo. En la demo la latencia se mide en el servidor porque no hay arnés; esa cifra subestima la del usuario y se informa como tal.

Presupuesto de tokens y costo (SM-8, SM-9) no son objetivos de servicio sino topes de diseño; se vigilan en cada resultado de evaluación.

### Política de presupuesto de error

```
SLO-L3: 98 % de turnos vivos terminan "done" en una corrida → presupuesto = 2 % de los turnos.
SLO-P1: 97 % en 7 días → con ~300 turnos diarios, ~63 turnos fallidos por semana.

- Queda más del 50 % del presupuesto ........ trabajo normal.
- Queda menos del 25 % ....................... solo correcciones y medición; ningún cambio de prompt,
                                                de modelo ni de parámetros de memoria.
- Agotado, o SLO-L1/L2 incumplido en una corrida:
    local ... la siguiente tarea de tasks.md es un análisis de cinco porqués y su corrección;
              no empieza trabajo de requisitos nuevos hasta que una nueva corrida cumpla.
              La cifra incumplida se publica igual.
    demo .... congelado de despliegues salvo correcciones; si la causa es el proveedor,
              se baja el tope diario o se pasa a modo reproducción.
- Excepción: solo Andrew, por escrito en docs/open-questions.md, con fecha de caducidad.
```

## 6. Observabilidad

### Señales

| Señal | Qué se mide | Dónde |
|---|---|---|
| Latencia | `t_ttft_ms`, `t_total_ms` y cada etapa; en evaluación, además, el tiempo en el cliente | `trace`, resultados del arnés |
| Tráfico | Turnos por hora, sesiones creadas por día, acciones del jugador por hora | `trace`, `session` |
| Errores | Turnos `timeout` y `failed`; `MODEL_UNAVAILABLE`; respuestas 5xx; incidentes de guarda; tasa de rechazos del motor (señal de dominio) | `trace`, `incident` |
| Saturación | Turnos interactivos esperando al planificador; trabajos de fondo pendientes; sesiones abiertas frente al tope de 20; presupuesto restante del día; pico de VRAM (en el banco) | Registro estructurado, `budget_ledger`, resultados del banco |

`go run ./cmd/lorekeep trace stats --since 24h` (T-011) imprime p50 y p95 por etapa, conteo por estado, tokens por turno y presupuesto restante, leyendo `data/app.db`. Es la herramienta de operación de la demo; no hay panel ni colector (TD-1).

### Registro estructurado

`log/slog` en JSON a la salida estándar. Una línea `info` por turno al terminar, `warn` por vencimiento, guarda disparada o límite alcanzado, `error` por lo inesperado.

| Campo | Contenido |
|---|---|
| `op` | Operación (`turn`, `action`, `reflect`, `embed`, `session.create`, `gc`) |
| `session_id`, `turn_id` | Identificadores; el token nunca |
| `character`, `stage`, `status`, `code`, `dur_ms` | Contexto del evento |
| `model`, `arm`, `prompt_version` | Configuración que produjo el resultado |
| `ip_hash` | Solo en límites por origen; resumen con sal diaria en memoria |

Nunca se registra: texto del jugador ni del modelo en modo público, claves, tokens de sesión, IP en claro. En modo `eval` el texto completo vive en la base de la sesión, no en el registro.

### Salud

`GET /v1/health` responde `200` con el estado del proceso y del proveedor de modelo (última llamada correcta, circuito abierto o cerrado). No expone cifras de presupuesto (`GET /v1/budget` solo dice si hay disponibilidad).

## 7. Rendimiento

- Medir antes de optimizar: el banco de M1 (FF-6) da la línea de partida y cada hito la repite.
- Las cifras de latencia se dan siempre en percentiles (p50, p95, p99) y medidas en el cliente cuando hay cliente.
- Sin caché de respuestas del modelo: falsearía la latencia medida (architecture, sección 16).
- Las consultas a la base de la sesión seleccionan columnas concretas y llevan `LIMIT`; las memorias y sus vectores se cargan una vez al abrir la sesión (ADR-0003).

## 8. Documentación obligatoria

| Documento | Para quién | Se actualiza |
|---|---|---|
| `README.md` | Revisor | Cada hito; las tablas de resultados solo con `task eval:report` |
| `CONTRIBUTING.md` | Quien implementa | Cada cambio de convención o de comando |
| `api/openapi.yaml` | Cliente web y arnés | Antes que el manejador que cambia |
| `docs/adr/` | Decisiones de un solo sentido | Cada decisión de ese tipo |
| `docs/open-questions.md` | Quien planifica | En cuanto algo cambia el plan |
| `docs/results.md` | Revisor | Cada corrida que se publica |

## 9. Registro de deuda técnica

Cuadrantes: prudente o temeraria, deliberada o inadvertida. Se revisa al cerrar cada hito.

| ID | Deuda | Cuadrante | Interés (qué cuesta mientras exista) | Plan de pago | Dueño | Revisión |
|---|---|---|---|---|---|---|
| TD-1 | Sin exportación de trazas a un colector (OpenTelemetry) | Prudente, deliberada | Sin paneles ni alertas; la operación es SQL sobre `trace` y `trace stats` | Si la demo necesita alertas, exportar desde `trace` sin tocar los módulos | Andrew | M7 |
| TD-2 | Conteo de tokens estimado (caracteres entre 3,2) | Prudente, deliberada | El armador puede recortar de más o de menos | T-015 mide la relación real por modelo y T-016 la fija en `eval/models.lock.json`; el estimador pasa a ser un parámetro por modelo | Andrew | M1 |
| TD-3 | Consultas de dos saltos en el grafo diferidas | Prudente, deliberada | Ninguno mientras nadie las pida | Solo si el análisis de fallos de persona las señala | Andrew | M5 |
| TD-4 | Disco efímero en la demo: sesiones y libro de presupuesto se pierden al reiniciar | Prudente, deliberada | El contador diario se reinicia; la capa 1 sigue topando el gasto | Volumen persistente si el alojamiento gratuito lo ofrece | Andrew | M7 |
| TD-5 | Detector de carreras solo en CI de Linux | Prudente, deliberada | Una carrera aparece en CI y no en local | No se paga; se acepta mientras Windows no tenga cgo | Andrew | M2 |
| TD-6 | Métrica de contradicción por alias y lista de frases | Prudente, deliberada | Falsos negativos | Muestra manual de 30; si se escapa más del 20 %, juez binario validado | Andrew | M5 |
| TD-7 | Sin pruebas de mutación hasta que el núcleo pase del 80 % de cobertura | Prudente, deliberada | Aserciones débiles sin detectar en `world` y `lore` | Corrida manual al cerrar M2 y M4 (testing-strategy, sección 3) | Andrew | M2 |
| TD-8 | Sin lista de materiales ni atestación de procedencia (AR-6) | Prudente, deliberada | Ninguno mientras no se publiquen binarios | Si se publica una imagen o un binario | Andrew | M7 |
| TD-9 | Turnos de relleno con respuestas guionadas en evaluación | Prudente, deliberada | Podría sesgar el recuerdo frente a sesiones vivas | Sesión de control con relleno vivo (evaluation-plan, sección 3) | Andrew | M3 |
| TD-10 | Cliente servido desde `web/dist` en disco, no incrustado en el binario | Prudente, deliberada | El despliegue tiene que copiar la carpeta | Incrustar si el despliegue de M7 lo complica | Andrew | M7 |
| TD-11 | Regla de 80-120 entradas de lore como aviso hasta completar el contenido | Prudente, deliberada (temporal) | CI no falla con el mundo a medias | T-029 activa `--strict` en `task lint` | Andrew | M2 |
