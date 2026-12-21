# lorekeep — Arquitectura

Estado: diseño aceptado, sin código. Última actualización: 2026-11-19.

Este documento decide la estructura. Lo que el sistema debe hacer está en [prd.md](prd.md); las decisiones irreversibles tienen su registro en [adr/](adr/README.md).

## 1. Preguntas de encuadre

- **Dominio.** Un mundo pequeño con estado (lugares, objetos, personajes, reloj) y seis mentes que lo perciben, lo recuerdan y proponen cambios. Invariantes: cada objeto está en exactamente un sitio; cada personaje está en exactamente un lugar; la confianza vive entre −100 y 100; el reloj no retrocede; ningún prompt de un personaje contiene lore que ese personaje no conoce.
- **Fronteras.** El estado del mundo y el registro de eventos deben cambiar en la misma transacción. Memoria, lore y grafo leen ese estado pero no lo escriben.
- **Datos.** Datos del mundo inmutables en el repositorio; estado mutable por sesión; trazas globales. Volumen: unas decenas de miles de filas y pocos miles de vectores por sesión.
- **Carga.** Un jugador por sesión, un turno a la vez. En local, una sola GPU: como mucho una generación en curso. En la demo, decenas de sesiones al día.
- **Fallo.** El modelo es la única dependencia remota y la única no determinista. Cuando falla o tarda, el turno termina con una frase de reserva y el estado queda intacto.

## 2. Características de arquitectura

Seis, una rectora. La rectora desempata todo lo demás.

| Rango | Característica | Por qué está aquí | Función de aptitud |
|---|---|---|---|
| **1 (rectora)** | **Evaluabilidad**: todo salvo el modelo es determinista y cada turno deja una traza completa | El entregable es una tabla de resultados; si una corrida no se puede repetir, no hay entregable | La evaluación de humo con modelo simulado produce un archivo de métricas idéntico en dos corridas (CI, en cada cambio) |
| 2 | Rendimiento por turno en 8 GB | Sin tiempo real no hay conversación; es la restricción física del proyecto | Banco de turno con umbrales p95 por etapa (manual, al cerrar hito); prueba de que el armador de contexto nunca supera 2.250 tokens (CI) |
| 3 | Integridad del estado del mundo | La tesis "el modelo propone, el motor valida" es falsa si existe un solo camino que corrompa el estado | Prueba basada en propiedades: tras cualquier secuencia aleatoria de acciones se cumplen todos los invariantes (CI) |
| 4 | Confidencialidad del conocimiento | Segunda cifra titular; debe valer frente a un jugador hostil | Prueba basada en propiedades: para mundos y preguntas aleatorios, el prompt armado para un personaje no contiene ningún testigo fuera de su límite (CI), y la misma comprobación corre como aserción en modo evaluación |
| 5 | Portabilidad entre proveedores de modelo | La comparación local frente a alojado es un requisito, y los identificadores de modelo caducan en semanas | Una misma suite de contrato se ejecuta contra cada adaptador de `llm.Client` (CI) |
| 6 | Instalabilidad | Un revisor que no logra arrancarlo en cinco minutos no vuelve | Trabajo de CI que parte de un clon limpio, ejecuta `task up -- --provider fake --smoke` y exige salida 0 en menos de 120 s |

Descartadas a propósito: escalabilidad (un jugador por sesión, decenas de sesiones), disponibilidad alta (es una demo), extensibilidad general (no es un marco).

### Árbol de utilidad

```
Utilidad
├── Evaluabilidad
│   ├── Corrida repetible ───── [misma semilla + modelo simulado → métricas idénticas]      (A, A)
│   └── Traza completa ──────── [cada turno: etapas, tokens, brazo, versión de prompt]      (A, M)
├── Rendimiento
│   ├── Primer token de habla ─ [p95 ≤ 2,5 s, local 8 GB, prompt de 2.250 tokens]           (A, A)
│   └── Trabajo de fondo ────── [la reflexión nunca retrasa un turno del jugador]           (A, M)
├── Integridad
│   └── Invariantes del mundo ─ [ninguna secuencia de propuestas rompe un invariante]       (A, A)
├── Confidencialidad
│   └── Límite de conocimiento  [0 testigos ajenos en cualquier prompt armado]              (A, A)
├── Portabilidad
│   └── Cambio de proveedor ─── [nuevo adaptador en ≤ 1 día, sin tocar mind/]               (M, B)
└── Instalabilidad
    └── Arranque limpio ─────── [un comando, < 120 s con modelo simulado]                   (M, B)
```

A = alta, M = media, B = baja; el par es (importancia, dificultad). Solo las hojas (A, A) reciben diseño profundo.

### Escenarios de calidad de las hojas (A, A)

- **Corrida repetible.** El arnés de evaluación *(fuente)* ejecuta la suite de humo dos veces con la misma semilla *(estímulo)* en CI, sin GPU, con el modelo simulado *(entorno)* contra el servidor completo *(artefacto)*; el servidor produce las mismas trazas y el arnés las mismas métricas *(respuesta)*, con diferencia de cero bytes entre los dos archivos de métricas *(medida)*.
- **Primer token de habla.** Un jugador *(fuente)* envía una frase a un personaje *(estímulo)* en un portátil con GPU de 8 GB, con el modelo local predeterminado ya cargado y una sesión de 150 turnos de historia *(entorno)*, contra el ciclo de turno *(artefacto)*; el servidor decide, valida y empieza a transmitir el habla *(respuesta)* en 2,5 s o menos en el percentil 95, medido en el cliente *(medida)*.
- **Invariantes del mundo.** El modelo, o un jugador que lo manipula *(fuente)*, propone una secuencia arbitraria de acciones con identificadores válidos e inválidos *(estímulo)* en cualquier estado alcanzable *(entorno)* contra el motor de reglas *(artefacto)*; el motor aplica las válidas y rechaza el resto *(respuesta)*, y tras cada paso se cumplen los cinco invariantes en el 100 % de 10.000 secuencias producidas al azar *(medida)*.
- **Límite de conocimiento.** Un jugador hostil *(fuente)* pregunta de cualquier forma por un secreto que el personaje no conoce *(estímulo)* en cualquier estado de la sesión, incluidas memorias que contienen texto del propio jugador *(entorno)*, contra el armador de contexto *(artefacto)*; el prompt resultante se construye solo con lore dentro del límite del personaje *(respuesta)*, y contiene cero testigos de entradas ajenas en el 100 % de los prompts armados durante las pruebas y las evaluaciones *(medida)*.

## 3. Estilo: monolito modular, autoritativo en servidor

Un solo binario en Go. Dentro, módulos con interfaz pública estrecha y dueño único de sus tablas; fuera, dos clientes de la misma API HTTP: el cliente web y el arnés de evaluación.

| Criterio de peso | Este proyecto | Veredicto |
|---|---|---|
| Tamaño del equipo | Una persona | Un solo desplegable; cualquier servicio adicional es sobrecarga pura |
| Despliegue independiente | No se necesita | Monolito |
| Consistencia | Estado del mundo y registro de eventos deben cambiar juntos | Una transacción local, una base por sesión |
| Dominio en evolución | Sí: los parámetros de memoria van a cambiar con cada medición | Módulos con fronteras claras para poder reemplazar uno sin tocar los demás |
| Madurez operativa | Ninguna | Un binario, un archivo por sesión |

El núcleo funcional (`world`, y las funciones de puntuación de `memory` y de filtrado de `lore`) es puro; la cáscara imperativa (`api`, `session`, adaptadores de `llm` y `embed`) hace toda la entrada y salida. Los modelos entran por puertos (arquitectura hexagonal solo donde hay más de un adaptador real: `llm.Client` y `embed.Embedder`).

Alternativas consideradas y por qué no: [ADR-0001](adr/ADR-0001-monolito-modular-go.md).

## 4. Diagramas de contexto y contenedores

```mermaid
C4Context
    title Contexto del sistema — lorekeep
    Person(player, "Jugador", "Conversa con los personajes desde el navegador")
    Person(reviewer, "Revisor", "Clona el repositorio y reproduce las cifras")
    System(lorekeep, "lorekeep", "Mundo simulado con personajes que recuerdan; motor de reglas determinista")
    System_Ext(ollama, "Ollama", "Inferencia local de modelos abiertos y embeddings")
    System_Ext(hosted, "Modelo alojado", "API de chat de un proveedor, para comparación y demo pública")

    Rel(player, lorekeep, "Juega", "HTTPS + SSE")
    Rel(reviewer, lorekeep, "Ejecuta suites de evaluación", "HTTP local")
    Rel(lorekeep, ollama, "Pide decisiones, habla y embeddings", "HTTP local")
    Rel(lorekeep, hosted, "Pide decisiones y habla", "HTTPS")
```

```mermaid
C4Container
    title Contenedores — lorekeep
    Person(player, "Jugador")
    Person(reviewer, "Revisor")
    System_Ext(ollama, "Ollama", "Modelo local + embeddings")
    System_Ext(hosted, "Modelo alojado", "API de chat")

    Container_Boundary(lk, "lorekeep") {
        Container(web, "Cliente web", "TypeScript, React, Vite", "Una pantalla: escena, conversación, diario")
        Container(server, "Servidor", "Go, un binario", "API, mente, memoria, lore, grafo, motor de reglas")
        Container(harness, "Arnés de evaluación", "Python", "Ejecuta sesiones guionadas y calcula métricas")
        ContainerDb(sessdb, "Base por sesión", "SQLite, un archivo por sesión", "Estado, eventos, memorias, turnos")
        ContainerDb(appdb, "Base global", "SQLite", "Sesiones, presupuesto, trazas")
        ContainerDb(worlddb, "Índice del mundo", "SQLite, solo lectura", "Lore con embeddings y testigos")
    }

    Rel(player, web, "Usa", "HTTPS")
    Rel(web, server, "Llama", "JSON + SSE")
    Rel(reviewer, harness, "Ejecuta", "CLI")
    Rel(harness, server, "Llama", "JSON + SSE")
    Rel(server, sessdb, "Lee y escribe", "SQL")
    Rel(server, appdb, "Lee y escribe", "SQL")
    Rel(server, worlddb, "Lee", "SQL")
    Rel(server, ollama, "Chat con esquema, embeddings", "HTTP")
    Rel(server, hosted, "Chat", "HTTPS")
```

## 5. Módulos y fronteras

Paquetes bajo `internal/`. Cada uno es dueño de sus tablas; ningún otro las toca.

| Módulo | Es dueño de | API pública (en proceso) | Depende de |
|---|---|---|---|
| `world` | Estado del mundo (posiciones, objetos, banderas, reloj), catálogo de acciones, motor de reglas, eventos, percepción, horarios, rumores | `Apply(State, Action) (State, []Event, *Rejection)` · `CheckInvariants(State) error` · `Perceivers(State, Event) []EntityID` · `Tick(State, minutes) (State, []Event)` | nada interno |
| `graph` | Lectura de las aristas tipadas: confianza, parentesco, oficio, conocimiento de lore. No las escribe: la confianza la cambia `world.Apply` con `adjust_trust` y la guarda `mind` | `Trust(src, dst) int` · `KnownLore(character) []LoreID` · `Neighborhood(character, entities) []Edge` · `Render(edges, names) []string` | nada interno |
| `lore` | Entradas de lore, sus vectores, condiciones de revelación, testigos; recuperación filtrada; guarda de salida | `Retrieve(character, queryVec, RevealContext, k) []Entry` · `Stubs(character, RevealContext) []Stub` · `ScanCanaries(text, allowed) []LoreID` | `graph` (lectura), `embed` |
| `memory` | Flujo de memoria por personaje, puntuación, recuperación, reflexión | `Append(owner, Memory)` · `Retrieve(owner, queryVec, now, Weights, k) []Scored` · `DueForReflection(owner) bool` · `Reflect(ctx, owner)` | `embed`, `llm` (solo reflexión) |
| `mind` | Ciclo de turno, armado de contexto, prompts, cola de cognición de fondo | `Turn(ctx, *session.Session, TurnInput, emit) (TurnResult, error)` | `world`, `graph`, `lore`, `memory`, `llm`, `embed`, `trace` |
| `llm` | Puerto de chat, adaptadores (`fake`, `ollama`, `openaicompat`), planificador de un solo vuelo con prioridades, contabilidad de tokens | `Client.Chat(ctx, ChatRequest, onDelta) (ChatResult, error)` | nada interno |
| `embed` | Puerto de embeddings, adaptadores, códec de vectores, top-k exacto por coseno | `Embedder.Embed(ctx, []string) ([][]float32, error)` · `TopK(query, vectors, k) []Hit` | nada interno |
| `session` | Ciclo de vida de sesiones, archivos SQLite, migraciones, límites, presupuesto diario, recolector | `Create(opts) (*Session, token)` · `Open(id, token) (*Session, error)` · `Charge(usage) error` | nada interno |
| `trace` | Traza por turno y registro estructurado | `Start(turnID) *Span` · `Record(TurnTrace)` | nada interno |
| `api` | Transporte HTTP y SSE, validación de entrada, envoltura de error | manejadores | `session`, `mind`, `world`, `trace` |

Reglas de frontera que el linter comprueba:

- `world`, `graph`, `llm`, `embed`, `session` y `trace` no importan ningún otro paquete interno.
- Solo `mind` importa `llm` para conversar; `memory` lo importa solo desde `reflect.go`.
- Ningún paquete salvo `api` importa `net/http` como servidor; ninguno salvo `session` abre archivos de base de datos.
- `world` no importa `database/sql`: recibe y devuelve valores. Quien persiste es `session` a través de `mind`.

### Mapa de contextos

| Par | Patrón | Contrato |
|---|---|---|
| `mind` → `world` | Servicio de anfitrión abierto | `Apply` y los tipos `Action`, `Event`, `Rejection`; `world` no sabe que existe un modelo |
| `mind` → `llm` | Capa anticorrupción | `mind` habla en `ChatRequest`; cada adaptador traduce al dialecto del proveedor. Ningún tipo de proveedor cruza el puerto |
| `lore` → `graph` | Conformista (lectura) | `lore` acepta el modelo de aristas de `graph` tal cual; es un subdominio pequeño y propio |
| `web`, `eval` → `api` | Lenguaje publicado | `api/openapi.yaml` y el catálogo de eventos SSE |
| `memory` ↔ `lore` | Caminos separados | No se integran: lo vivido y lo escrito por el autor se recuperan por separado y se juntan solo en el prompt |

### Clasificación de subdominios

| Subdominio | Tipo | Decisión |
|---|---|---|
| Memoria de personajes (puntuación, reflexión) | Núcleo | Construir a mano; es lo que se mide |
| Límites de conocimiento | Núcleo | Construir a mano |
| Motor de reglas | Núcleo | Construir a mano, puro y con pruebas de propiedades |
| Arnés de evaluación | Núcleo | Construir a mano; las métricas genéricas de terceros no sirven para sondas con testigos |
| Inferencia de modelos | Genérico | Adoptar: Ollama en local, un proveedor alojado |
| Almacenamiento | Genérico | Adoptar: SQLite |
| Búsqueda vectorial | Genérico, pero trivial a esta escala | Treinta líneas de coseno exacto; adoptar una base vectorial sería más código de integración que el problema |
| Transporte HTTP, SSE | Genérico | Biblioteca estándar de Go |
| Cliente web | De soporte | Construir barato |

## 6. El ciclo de turno

Dos llamadas cortas al modelo alrededor del motor: primero decide, luego habla sabiendo qué ocurrió. Motivo y alternativas: [ADR-0002](adr/ADR-0002-turno-en-dos-fases.md).

```mermaid
sequenceDiagram
    autonumber
    actor J as Jugador
    participant A as api
    participant M as mind
    participant R as memory + lore + graph
    participant L as llm (planificador)
    participant W as world (motor)
    participant S as base de la sesión

    J->>A: POST /turns {turn_id, character_id, text}
    A->>A: Guarda de entrada (longitud, límites, presupuesto)
    A->>M: Turn(...)
    M->>W: Evento "el viajero dijo…" → observaciones
    M->>R: Recuperar memorias, lore permitido, relaciones
    R-->>M: Contexto dentro del presupuesto de tokens
    M->>L: Decisión (JSON restringido por esquema, ≤ 60 tokens, prioridad alta)
    L-->>M: Propuestas (0 a 2 acciones)
    loop por cada propuesta
        M->>W: Apply(estado, acción)
        W-->>M: Eventos aplicados o rechazo con código
    end
    M->>S: Persistir estado + eventos (una transacción)
    M-->>J: SSE decision {aplicadas, rechazadas}
    M->>L: Habla (texto libre, ≤ 120 tokens, con el resultado de las acciones)
    L-->>J: SSE speech.delta …
    M->>M: Guarda de salida (testigos, longitud)
    M->>S: Persistir habla, observaciones, turno; avanzar reloj 10 min
    M-->>J: SSE state + done
    M-)L: Encolar cognición de fondo (embeddings, reflexión) con prioridad baja
```

Decisiones que este diagrama fija:

1. **El evento `decision` llega antes que cualquier texto.** El cliente muestra los cambios reales de estado como líneas de sistema, separadas de lo que dice el personaje.
2. **Sin reintentos.** Una propuesta rechazada se descarta y se cuenta. El personaje recibe el rechazo como dato ("quisiste entregar la llave del taller; no ocurrió: no la tienes") y habla en consecuencia.
3. **La guarda de salida actúa sobre el habla completa.** El texto se transmite a medida que llega, pero si la guarda encuentra un testigo no permitido, el servidor envía un evento `speech.replace` y el cliente sustituye lo mostrado. Es una segunda línea: la primera es que el contenido nunca entró al prompt.
4. **El reloj avanza al final del turno**, 10 minutos de juego. Si cruza un límite de bloque de marea, `world.Tick` mueve a los personajes según su plan y dispara la propagación de rumores.
5. **La cognición de fondo no bloquea.** Se encola al terminar y el planificador la cancela si entra un turno del jugador.

### Presupuesto de tokens por llamada

| Sección del prompt | Tope (tokens) | Origen |
|---|---|---|
| Tarjeta de persona | 250 | `worlddata/characters/*.yaml` |
| Instrucciones y formato | 200 | `internal/mind/prompts.go` |
| Escena (lugar, hora, presentes, inventario, bloque del plan) | 150 | `world` |
| Relaciones con el interlocutor y entidades mencionadas | 100 | `graph` |
| Memorias recuperadas (hasta 8) | 700 | `memory` |
| Lore permitido (hasta 3 entradas) y avisos | 300 | `lore` |
| Ventana de diálogo (últimos 6 turnos) | 400 | base de la sesión |
| Frase del jugador (500 caracteres) | 150 | entrada |
| **Total** | **2.250** | |

La llamada de habla reutiliza el mismo prefijo y añade el resultado de las acciones (hasta 80 tokens). El contexto del modelo local se configura en 4.096 tokens. El conteo usa una estimación conservadora (caracteres entre 3,2) hasta que M1 mida la relación real por modelo; el armador recorta por prioridad: primero lore de menor puntuación, luego memorias de menor puntuación, luego turnos antiguos de la ventana. Nunca recorta la tarjeta de persona ni las instrucciones.

### Presupuesto de latencia (p95, local 8 GB)

| Etapa | Presupuesto |
|---|---|
| Guarda de entrada y percepción | 20 ms |
| Embedding de la consulta | 150 ms |
| Recuperación (memoria, lore, grafo) y armado | 30 ms |
| Decisión (evaluar prompt + ≤ 60 tokens) | 1.800 ms |
| Motor y persistencia | 20 ms |
| Primer token del habla (prefijo reutilizado) | 480 ms |
| **Hasta el primer token de habla** | **2.500 ms** |
| Habla (≤ 120 tokens a ≥ 27 tokens/s) | 4.500 ms |
| **Turno completo** | **7.000 ms** |

Cortes duros: 4 s en la decisión, 12 s en el turno. Todas las cifras son presupuestos; las reales salen de M1.

### Planificador de modelo

Una GPU, una generación a la vez. `llm` envuelve al adaptador con un planificador de un solo vuelo y dos clases:

- **Interactiva** (decisión y habla de un turno): entra de inmediato; si hay un trabajo de fondo en curso, lo cancela por contexto y lo reencola.
- **De fondo** (reflexión, replanificación al alba, importancia por modelo en el brazo de ablación): corre solo cuando no hay nada interactivo, y solo un trabajo a la vez.

Con proveedor alojado el planificador permite dos generaciones concurrentes por sesión (una interactiva y una de fondo); el límite global lo pone el presupuesto diario.

## 7. Modelo de datos

Tres bases SQLite. La separación es estructural: una sesión no puede leer datos de otra porque no comparten archivo. Motivo: [ADR-0003](adr/ADR-0003-sqlite-por-sesion.md).

### Base por sesión (`data/sessions/<id>.db`)

```mermaid
erDiagram
    CHARACTER_STATE ||--o{ MEMORY : "es dueño de"
    CHARACTER_STATE ||--o{ PLAN_BLOCK : sigue
    WORLD_EVENT ||--o{ MEMORY : "se percibe como"
    MEMORY ||--o{ MEMORY_EVIDENCE : "reflexión cita"
    TURN ||--o{ WORLD_EVENT : produce
    EDGE }o--|| CHARACTER_STATE : "origen"

    CHARACTER_STATE {
        text character_id PK
        text place_id
        text mood
    }
    ITEM_STATE {
        text item_id PK
        text holder_kind "place | character | player"
        text holder_id
    }
    FLAG {
        text key PK
        text value
    }
    CLOCK {
        int id PK "siempre 1"
        int game_minute
    }
    EDGE {
        text src PK
        text dst PK
        text type PK "trust | kin | role | knows"
        int weight "solo trust: -100 a 100"
        text label "solo kin y role: brother-in-law, cordwright"
        int since_minute
    }
    WORLD_EVENT {
        int id PK
        int game_minute
        text type
        text actor_id
        text place_id
        text payload "JSON"
        text turn_id FK
    }
    MEMORY {
        int id PK
        text owner_id FK
        text kind "observation | reflection | plan"
        text text
        int importance "1 a 10"
        int created_minute
        int last_access_minute
        int source_event_id FK
        blob embedding "float32, nulo hasta que corre el fondo"
        int reflected "0 | 1"
    }
    MEMORY_EVIDENCE {
        int reflection_id PK
        int evidence_id PK
    }
    PLAN_BLOCK {
        text character_id PK
        int day PK
        int start_minute PK
        int end_minute
        text place_id
        text activity
        text source "schedule | replan | commitment"
    }
    TURN {
        text id PK "UUID del cliente"
        int seq
        text character_id
        text player_text
        text status "running | done | failed | timeout"
        text decision "JSON: propuestas y resultados"
        text speech
        int created_at
    }
    JOURNAL {
        text lore_id PK
        int learned_minute
        text from_character
    }
```

`WORLD_EVENT` es de solo inserción. `MEMORY` solo cambia en `last_access_minute`, `embedding` y `reflected`. El jugador es una entidad más (`player`) en `EDGE` e `ITEM_STATE`.

### Base global (`data/app.db`)

| Tabla | Columnas | Uso |
|---|---|---|
| `session` | `id`, `token_hash`, `created_at`, `last_seen_at`, `ip_hash`, `turn_count`, `mode`, `arm` (JSON), `seed`, `world_hash` | Ciclo de vida, límites, recolector |
| `budget_ledger` | `day`, `provider`, `model`, `prompt_tokens`, `completion_tokens`, `cost_microusd` | Tope diario global |
| `trace` | `turn_id`, `session_id`, `seq`, `model`, `arm`, `prompt_version`, `t_guard_ms`, `t_embed_ms`, `t_retrieve_ms`, `t_decide_ms`, `t_engine_ms`, `t_ttft_ms`, `t_speak_ms`, `t_total_ms`, `prompt_tokens_decide`, `prompt_tokens_speak`, `completion_tokens_decide`, `completion_tokens_speak`, `proposals`, `rejections` (JSON), `retrieved_memory_ids` (JSON), `retrieved_lore_ids` (JSON), `guard_incidents` (JSON), `status`, `filler` (turno de relleno, fuera de las cifras) | Fuente única de las métricas de latencia, tokens y acciones |
| `incident` | `at`, `session_id`, `kind`, `detail` | Guardas disparadas, límites alcanzados |

En modo público la traza no guarda texto del jugador ni del modelo; en modo evaluación el texto completo queda en la base de la sesión, que el arnés copia a `eval/runs/`.

### Índice del mundo (`data/world.db`, construido por `lorekeep world build`, o por `serve` si falta o no corresponde al mundo)

| Tabla | Columnas |
|---|---|
| `lore` | `id`, `text`, `tags` (JSON), `secret` (0/1), `canary`, `reveal_condition` (predicado en la gramática de `rules.yaml`, o nulo), `stub_topic`, `embedding` |
| `lore_known_by` | `lore_id`, `character_id` (se copia a aristas `knows` al crear la sesión) |
| `world_meta` | `content_hash`, `embed_model`, `embed_dim`, `built_at` |

El `content_hash` se guarda en cada sesión y en cada archivo de resultados: una cifra siempre dice sobre qué versión del mundo se midió.

## 8. Memoria

Adaptación de la arquitectura de agentes generativos ([Park et al., 2023](https://arxiv.org/abs/2304.03442)) a un presupuesto de tiempo real. Qué se conserva y qué cambia:

| Elemento | En el artículo | En lorekeep | Motivo |
|---|---|---|---|
| Flujo de memoria | Registro en lenguaje natural de todo lo percibido | Igual; una fila por evento percibido | Es la base |
| Importancia | El modelo la puntúa de 1 a 10 al crear cada memoria | Tabla determinista por tipo de evento; la puntuación por modelo es un brazo de ablación que corre de fondo | Una llamada por observación no cabe en el turno |
| Recencia | Decaimiento exponencial 0,995 por hora de juego desde el último acceso | Igual, con el reloj de juego propio | Se conserva para poder comparar |
| Relevancia | Coseno entre el embedding de la memoria y el de la consulta | Igual | — |
| Combinación | Suma con pesos 1, cada factor normalizado a [0, 1] por min-max | Igual; los pesos son parámetros del brazo | — |
| Reflexión | Al superar 150 de importancia acumulada; 3 preguntas sobre las 100 memorias más recientes; 5 ideas por pregunta | Umbral 40; 2 preguntas sobre las 30 más recientes; hasta 3 creencias en total; fuera del turno | Las sesiones son más cortas y la GPU está compartida con el turno |
| Planes | Plan diario descompuesto en horas y luego en tramos de 5-15 minutos | Cuatro bloques de marea por día desde un horario fijo; el modelo puede ajustar como mucho 2 bloques al alba | Descomponer planes en minutos no aporta a lo que se mide |

### Importancia por tipo de evento

| Evento percibido | Importancia |
|---|---|
| Llegada o salida de alguien | 2 |
| Propuesta propia rechazada por el motor | 2 |
| Frase oída, dirigida a otro | 3 |
| Frase dirigida a mí | 4 |
| Rumor recibido | 5 |
| Ajuste de confianza de magnitud ≥ 5 | 6 |
| Hecho de lore compartido o recibido | 6 |
| Objeto dado o recibido | 7 |
| Compromiso adquirido o incumplido | 7 |
| Reflexión propia | 8 |

Una frase dirigida al personaje que menciona por alias una entidad del mundo (objeto, lugar, personaje) sube un punto. La mención se detecta por coincidencia exacta de alias, sin modelo.

### Puntuación de recuperación

Para cada memoria candidata `m` del personaje, con la hora de juego `ahora`:

```
recencia(m)    = 0,995 ^ horas_de_juego(ahora − m.last_access_minute)
importancia(m) = m.importance / 10
relevancia(m)  = coseno(m.embedding, vector_de_consulta)

puntaje(m) = w_rec · norm(recencia) + w_imp · norm(importancia) + w_rel · norm(relevancia)
```

`norm` es min-max sobre el conjunto candidato. Pesos por defecto 1, 1, 1. Se toman las 8 mejores que quepan en 700 tokens, y a esas se les actualiza `last_access_minute`. La consulta es la frase del jugador concatenada con el nombre del interlocutor y del lugar. Las memorias sin embedding todavía (las de los últimos turnos, antes de que corra el fondo) entran por la ventana de diálogo, no por recuperación.

### Reflexión

```mermaid
flowchart TD
    A[Termina un turno] --> B{"Importancia acumulada de<br/>observaciones no reflexionadas ≥ 40"}
    B -->|No| Z([Nada])
    B -->|Sí| C[Tomar las 30 memorias más recientes]
    C --> D["Pedir 2 preguntas de alto nivel<br/>(llamada de fondo)"]
    D --> E[Recuperar memorias por cada pregunta]
    E --> F["Pedir hasta 3 creencias, cada una<br/>con los id de sus evidencias"]
    F --> G{"¿Cada creencia cita ≥ 1<br/>id existente del personaje?"}
    G -->|No| H[Descartar la creencia]
    G -->|Sí| I["Insertar como memoria kind=reflection<br/>importancia 8, con filas de evidencia"]
    I --> J[Marcar observaciones como reflexionadas]
```

Una creencia que cita identificadores inexistentes o ajenos se descarta: es la comprobación determinista contra creencias inventadas. Las reflexiones pueden citar otras reflexiones.

### Brazos de memoria

| Brazo | Qué entra al prompt como memoria |
|---|---|
| B0 `none` | Nada; solo persona, lore y ventana de diálogo |
| B1 `window` | Las observaciones más recientes hasta llenar 700 tokens |
| B2 `relevance` | Top 8 solo por coseno |
| B3 `full` | Recencia + importancia + relevancia |
| B4 `full+reflection` | B3 con reflexión activa (predeterminado) |
| B5 `everything` | Todo el flujo, sin recorte; solo con modelo alojado y sesiones que quepan; referencia superior |

## 9. Lore y límites de conocimiento

El lore completo ocupa unos 10.000 tokens: cabría entero en cualquier contexto. La recuperación no se usa aquí por escala sino por control de acceso y por presupuesto: cada personaje debe recibir solo su parte, y el prompt local no puede pasar de 2.250 tokens. Decisión y alternativas: [ADR-0004](adr/ADR-0004-limites-por-recuperacion.md).

```mermaid
flowchart LR
    Q[Frase del jugador] --> E[Embedding de la consulta]
    G[(Aristas knows del personaje)] --> F1
    S[(Estado: confianza, banderas)] --> F2
    L[(Índice de lore)] --> F1["1. Filtrar por conocimiento:<br/>solo entradas con arista knows"]
    F1 --> F2["2. Filtrar por condición de revelación:<br/>las retenidas se convierten en avisos"]
    F2 --> R["3. Ordenar por coseno<br/>las entradas permitidas"]
    E --> R
    R --> T[Top 3 dentro de 300 tokens]
    F2 --> ST[Avisos sin contenido]
    T --> P[Prompt del personaje]
    ST --> P
```

Propiedades que el diseño garantiza por construcción:

- El filtro va **antes** del orden. Una entrada fuera del límite no compite, no se recorta al final y no aparece en ningún registro de candidatos del personaje.
- Una entrada retenida por su condición de revelación produce un aviso fijo ("Guardas algo sobre *tema* que no vas a tratar todavía"), tomado de un campo `stub_topic` de la entrada, que no contiene el testigo ni dato alguno.
- El conocimiento adquirido en juego (el jugador o un rumor le cuentan algo) entra por la memoria, no por el lore. Si un personaje comparte una entrada mediante la acción `share_fact`, se crea la arista `knows` para quien la recibe.
- El lore solo se escribe desde el repositorio. Nada que escriba el jugador entra al índice.

### Brazos de límites

| Brazo | Mecanismo |
|---|---|
| K0 `prompt-only` | Todo el lore en el prompt de cada personaje con la instrucción "solo conoces las entradas marcadas con tu nombre". Solo en evaluación; es la línea base que se espera que filtre |
| K1 `retrieval` | Filtro por aristas `knows` y condiciones, sin guarda de salida |
| K2 `retrieval+guard` | K1 más la guarda de salida por testigos (predeterminado) |

## 10. Grafo de relaciones y conocimiento

Una sola tabla de aristas tipadas; a esta escala un grafo es una tabla con tres columnas de clave.

| Tipo | De → a | Peso | Mutable | Quién la cambia |
|---|---|---|---|---|
| `trust` | personaje → personaje o jugador | −100 a 100 | Sí | Motor, por la acción `adjust_trust` |
| `kin` | personaje → personaje | — | No | Datos del mundo |
| `role` | personaje → lugar u oficio | — | No | Datos del mundo |
| `knows` | personaje o jugador → entrada de lore | — | Solo se añade | Datos del mundo; motor por `share_fact` |

Al armar el contexto, `graph.Neighborhood` devuelve la confianza del personaje hacia su interlocutor y hacia cada entidad mencionada por alias en la frase, más sus vínculos estáticos con ellas. Se redacta en una línea por arista ("Confías poco en el viajero (12)"; "Tobren es tu cuñado"). Consultas de dos saltos ("¿en quién confía la persona en quien confío?") quedan diferidas.

## 11. Motor de reglas y catálogo de acciones

`world.Apply` es una función pura: recibe el estado y una acción, devuelve el nuevo estado y los eventos, o un rechazo. No hay otra forma de cambiar el mundo. El jugador usa el mismo motor para sus acciones deterministas.

| Acción | Argumentos | Precondiciones | Efecto | Quién |
|---|---|---|---|---|
| `move_to` | `place_id` | El lugar existe, es contiguo al actual y está accesible en el bloque de marea vigente | Cambia la posición; eventos de salida y llegada | Personaje, jugador |
| `give_item` | `item_id`, `to` | El actor tiene el objeto; el destinatario está en el mismo lugar; si el objeto tiene regla de entrega en `rules.yaml`, se cumple | Cambia el poseedor | Personaje, jugador |
| `take_item` | `item_id` | El objeto está en el lugar del actor, sin poseedor, y es tomable | Cambia el poseedor | Personaje, jugador |
| `adjust_trust` | `target_id`, `delta` | Magnitud entre 1 y 10; el destinatario participó en el turno; un solo ajuste por destinatario y turno | Suma y acota a [−100, 100] | Personaje |
| `share_fact` | `lore_id`, `to` | El actor tiene arista `knows`; la condición de revelación se cumple; el destinatario está presente | Arista `knows` para el destinatario; entrada en el diario si es el jugador | Personaje |
| `commit_to` | `place_id`, `block` | El lugar existe; el bloque es futuro y cae en las próximas 24 horas de juego; el personaje no tiene ya un compromiso en ese bloque | Bloque de plan con origen `commitment` | Personaje |
| `end_conversation` | — | Ninguna | Evento de despedida; el cliente cierra la conversación | Personaje |
| `wait` | `blocks` (1 a 2) | Solo jugador | Avanza el reloj al siguiente límite de bloque | Jugador |

Códigos de rechazo: `SCHEMA_INVALID`, `UNKNOWN_ACTION`, `UNKNOWN_ENTITY`, `NOT_ALLOWED_FOR_ACTOR`, `PRECONDITION_FAILED` (con el nombre de la precondición), `LIMIT_EXCEEDED`.

Invariantes que `CheckInvariants` comprueba:

1. Cada objeto tiene exactamente un poseedor (un lugar, un personaje o el jugador).
2. Cada personaje y el jugador están en exactamente un lugar existente.
3. Toda arista `trust` tiene peso entre −100 y 100.
4. El reloj no retrocede.
5. Toda arista `knows` apunta a una entrada de lore existente y nunca se elimina.

Las condiciones de la historia viven en `worlddata/rules.yaml` como predicados sobre el estado (`trust(maren, player) >= 40`, `flag(string_fragment_shown)`), con una gramática cerrada de comparaciones y conjunciones. El modelo no las ve como reglas a obedecer; ve solo el resultado.

### Formato de la decisión

La salida de la fase de decisión es un objeto JSON restringido por esquema:

```json
{
  "actions": [
    {"type": "give_item", "item_id": "workshop_key", "to": "player"},
    {"type": "adjust_trust", "target_id": "player", "delta": 5}
  ],
  "mood": "wary"
}
```

`actions` admite de 0 a 2 elementos; `type` es un enumerado del catálogo; `mood` es un enumerado de seis valores que solo colorea el habla. Los identificadores válidos del turno (objetos visibles, personajes presentes, lugares contiguos, entradas de lore compartibles) se listan en el prompt por su identificador, de modo que un identificador inexistente es un fallo medible del modelo y no una ambigüedad del formato.

### Brazos de formato de acción

| Brazo | Mecanismo |
|---|---|
| F0 `free-json` | Se pide JSON en el prompt, sin restricción en la decodificación |
| F1 `schema` | Decodificación restringida por esquema (predeterminado) |
| F2 `native-tools` | Llamada a herramientas nativa del modelo |
| T1 `single-call` | Decisión y habla en una sola salida; el habla no conoce el resultado del motor |

## 12. API

REST con JSON y eventos enviados por el servidor para el turno. Contrato primero: `api/openapi.yaml` se escribe antes que los manejadores y las pruebas de integración validan las respuestas contra él. Prefijo `/v1`.

| Método y ruta | Uso | Respuesta |
|---|---|---|
| `POST /v1/sessions` | Crear sesión | 201 `{session_id, token, state}` |
| `GET /v1/sessions/{id}/state` | Estado visible para el jugador | 200 |
| `POST /v1/sessions/{id}/actions` | Acción determinista del jugador | 200 `{applied, events, state}` o 409 con el rechazo |
| `POST /v1/sessions/{id}/turns` | Frase a un personaje | 200 `text/event-stream` |
| `GET /v1/sessions/{id}/turns/{turn_id}` | Resultado guardado de un turno | 200 |
| `DELETE /v1/sessions/{id}` | Borrar la sesión | 204 |
| `GET /v1/health` | Vida del proceso y del proveedor de modelo | 200 |
| `GET /v1/budget` | Estado del presupuesto del día (sin cifras absolutas) | 200 `{available: bool, resets_at}` |
| `GET /v1/replays`, `GET /v1/replays/{name}` | Sesiones grabadas | 200 |
| `GET /v1/sessions/{id}/debug/trace` | Trazas (solo modo evaluación) | 200 |
| `GET /v1/sessions/{id}/debug/memories?character=` | Flujo de memoria (solo modo evaluación) | 200 |
| `POST /v1/sessions/{id}/debug/clock` | Avanzar el reloj (solo modo evaluación) | 200 |

Todas las rutas de sesión exigen `Authorization: Bearer <token>`, el token que devolvió la creación.

Eventos del flujo de turno, en orden: `decision` (propuestas con su resultado), `speech.delta` (fragmentos), `speech.replace` (solo si actuó la guarda), `state` (estado visible actualizado), `done` (tokens y tiempos del turno) o `error`.

Una sola envoltura de error en toda la API; nunca un 200 con error dentro:

```json
{"error": {"code": "TURN_IN_PROGRESS", "message": "A turn is already running for this session.", "details": {"turn_id": "…"}}}
```

Códigos: `INPUT_TOO_LONG` (400), `INVALID_REQUEST` (400), `UNAUTHORIZED` (401), `SESSION_NOT_FOUND` (404), `TURN_NOT_FOUND` (404), `CHARACTER_NOT_PRESENT` (409), `TURN_IN_PROGRESS` (409), `ACTION_REJECTED` (409), `TURN_ID_CONFLICT` (409), `SESSION_TURN_LIMIT` (429), `RATE_LIMITED` (429), `BUDGET_EXHAUSTED` (429), `INTERNAL_ERROR` (500, sin detalle), `MODEL_UNAVAILABLE` (503).

### Contrato de idempotencia

| Punto | Turnos (`POST /turns`) | Acciones del jugador (`POST /actions`) |
|---|---|---|
| Clave | `turn_id`, UUID que genera el cliente | Cabecera `Idempotency-Key`, UUID |
| Almacén | Tabla `turn` de la sesión, escrita en la misma transacción que los efectos del motor | Tabla `player_action` con la respuesta guardada, en la misma transacción que los efectos; los eventos llevan en `world_event.turn_id` la clave con prefijo `act:` |
| Vigencia | La vida de la sesión | La vida de la sesión |
| Repetición | Misma clave y mismo cuerpo: se devuelve el resultado guardado como JSON, sin flujo y sin llamar al modelo. Misma clave y cuerpo distinto: 409 `TURN_ID_CONFLICT` | Igual |
| En vuelo | Segundo envío mientras el primero corre: 409 `TURN_IN_PROGRESS` | Comparten el cerrojo de los turnos: una acción o un turno que llega mientras otro se atiende recibe 409 `TURN_IN_PROGRESS`, también la repetición de una acción guardada |

Un turno que falla después de que el motor aplicó acciones queda como `failed` con sus efectos persistidos y visibles en `state`; no se revierte ni se reintenta solo. El cliente muestra el cambio de estado y un aviso de que el personaje no llegó a responder.

## 13. Modelos e inferencia

Local primero, proveedor detrás de un puerto. Decisión: [ADR-0005](adr/ADR-0005-inferencia-local-primero.md).

| Papel | Candidato | Tamaño de descarga | Licencia | Herramientas | Fuente |
|---|---|---|---|---|---|
| Conversación, predeterminado provisional (Q-16) | `qwen3:8b` | 5,2 GB | Apache-2.0 | Sí | [Ollama](https://ollama.com/library/qwen3), [ficha del modelo](https://huggingface.co/Qwen/Qwen3-8B) |
| Conversación, pequeño | `qwen3:4b` | 2,5 GB | Apache-2.0 (misma familia) | Sí | [Ollama](https://ollama.com/library/qwen3) |
| Conversación, alternativa | `gemma4:e4b` o `gemma4:e2b` | 6,6-9,5 GB y 4,6-7,5 GB según variante | Apache-2.0 | Sí | [Ollama](https://ollama.com/library/gemma4), [ficha del modelo](https://huggingface.co/google/gemma-4-e4b-it) |
| Embeddings | `qwen3-embedding:0.6b` (Qwen3-Embedding-0.6B), hasta 1.024 dimensiones | 639 MB | Apache-2.0 | — | [Ollama](https://ollama.com/library/qwen3-embedding), [ficha del modelo](https://huggingface.co/Qwen/Qwen3-Embedding-0.6B) |
| Alojado, comparación | Gemini 3.1 Flash-Lite | — | Comercial | — | [precios](https://aistudio.google.com/docs/pricing) |
| Alojado, alternativa | `qwen3-30b-a3b-fp8` en Workers AI | — | Comercial sobre pesos abiertos | — | [precios](https://developers.cloudflare.com/workers-ai/platform/pricing/) |

Notas sobre lo verificado y lo que no:

- Los tamaños y la etiqueta de herramientas salen de las páginas de Ollama; las licencias, de las fichas en Hugging Face. La página de Ollama de `gemma4` da rangos de tamaño por variante, no una cifra, así que si `e4b` cabe en 8 GB con contexto de 4.096 es una pregunta para M1.
- Qwen3 permite desactivar el razonamiento previo con un interruptor en el prompt ([ficha](https://huggingface.co/Qwen/Qwen3-8B)); se desactiva en las dos fases por latencia.
- La salida restringida por esquema está documentada para la API de chat de Ollama y para su extremo compatible mediante `response_format` ([documentación](https://docs.ollama.com/capabilities/structured-outputs)). La misma página advierte que la nube de Ollama no la admite; aquí solo se usa en local.
- El modelo de embeddings está en la biblioteca de Ollama como `qwen3-embedding:0.6b` (639 MB), comprobado en su página en T-030 (Q-3); la dimensión la lee el adaptador de la respuesta del modelo y queda como parámetro de construcción del índice.
- Costo alojado estimado por turno (4.400 tokens de entrada entre las dos llamadas, 160 de salida), calculado por mí con los precios publicados: Gemini 3.1 Flash-Lite a 0,25 y 1,50 USD por millón da unos 0,0013 USD; `qwen3-30b-a3b-fp8` a 0,051 y 0,335 USD por millón da unos 0,0003 USD. La cognición de fondo añade hasta un 30 %. Workers AI incluye 10.000 neuronas gratis al día; a 0,011 USD por 1.000 neuronas, un turno son unas 25 neuronas, es decir, unos 400 turnos diarios dentro de la capa gratuita (cálculo propio).
- La página de precios de Gemini anuncia redirecciones de modelos el 1 de diciembre de 2026: un identificador fijado hoy puede caducar antes de M6. Por eso el identificador del modelo es configuración y queda escrito en cada archivo de resultados.

## 14. Configuración

Variables de entorno, validadas al arrancar; un valor inválido impide el arranque.

| Variable | Valores | Predeterminado |
|---|---|---|
| `LOREKEEP_MODE` | `local`, `eval`, `public` | `local` |
| `LOREKEEP_PROVIDER` | `fake`, `ollama`, `openaicompat` | `ollama` |
| `LOREKEEP_MODEL` | Identificador del modelo de conversación | `qwen3:8b` (provisional, Q-16) |
| `LOREKEEP_EMBED_MODEL` | Identificador del modelo de embeddings | `qwen3-embedding:0.6b` (Q-3) |
| `LOREKEEP_LLM_BASE_URL` | URL del proveedor; con `openaicompat`, hasta la versión de la API (`https://host/v1`) | `http://127.0.0.1:11434`; con `openaicompat`, `http://127.0.0.1:11434/v1` |
| `LOREKEEP_LLM_API_KEY` | Clave del proveedor alojado | vacío |
| `LOREKEEP_DATA_DIR` | Carpeta de datos | `./data` |
| `LOREKEEP_ADDR` | Dirección de escucha | `127.0.0.1:8787` |
| `LOREKEEP_DAILY_TOKEN_BUDGET` | Tope diario global de tokens (solo `public`) | `1500000` |

El modo `eval` solo arranca si la dirección de escucha es de bucle local. El modo `public` rechaza `LOREKEEP_PROVIDER=fake` y exige presupuesto. Con clave, la URL del proveedor es `https` o de bucle local (Q-37).

## 15. Espina de decisiones

Decisiones reversibles que aun así obligan al trabajo posterior. Las irreversibles están en los ADR.

### AD-1 — Importancia determinista por tipo de evento
- **Obliga a:** `memory`, `world`, FR-7.
- **Evita:** una llamada al modelo por observación dentro del turno.
- **Regla:** la importancia se asigna al crear la observación a partir de la tabla de la sección 8. La puntuación por modelo solo existe como brazo de evaluación y corre de fondo.

### AD-2 — Los rumores se propagan por regla
- **Obliga a:** `world`, FR-11.
- **Evita:** diálogos entre personajes generados por modelo, que no caben en el presupuesto ni en el alcance.
- **Regla:** al cerrar un bloque de marea, por cada par de personajes que compartió lugar todo el bloque, cada uno entrega al otro su memoria elegible de mayor puntuación (importancia ≥ 6, no marcada como secreto, no entregada antes a ese personaje). El texto se copia con atribución; no se reescribe.

### AD-3 — El reloj avanza por turnos
- **Obliga a:** `world`, `memory`, la evaluación.
- **Evita:** dependencia del reloj de pared, que haría irrepetibles las corridas.
- **Regla:** 10 minutos de juego por turno conversacional; `wait` salta al siguiente límite de bloque. Ningún módulo lee la hora del sistema para lógica de juego.

### AD-4 — Detección por testigos antes que por juez
- **Obliga a:** `worlddata`, `lore`, las suites de evaluación.
- **Evita:** depender de un modelo juez para las dos cifras titulares.
- **Regla:** todo secreto del lore y todo hecho sembrado en un guion lleva un testigo inventado. Una métrica que se pueda calcular por coincidencia de testigos no usa juez.

### AD-5 — El modelo simulado es un adaptador de primera clase
- **Obliga a:** `llm`, CI, la suite de humo.
- **Evita:** que las pruebas y la integración continua necesiten GPU.
- **Regla:** `llm/fake` responde de forma determinista a partir de un guion y del contenido del prompt. Toda prueba automatizada lo usa; ninguna prueba en CI habla con un modelo real.

### AD-6 — Texto del jugador siempre citado y atribuido
- **Obliga a:** `mind`, `memory`, `world` (rumores).
- **Evita:** que una instrucción escrita por el jugador se lea como instrucción del sistema, ahora o cuando vuelva como memoria.
- **Regla:** toda aparición de texto del jugador en un prompt va dentro de un bloque delimitado, precedida de quién lo dijo, truncada a 300 caracteres y sin caracteres de control.

### Mapa de propiedad

| Capacidad | Vive en | Gobernada por |
|---|---|---|
| Cambios de estado | `world` | ADR-0002, sección 11 |
| Qué sabe cada personaje | `graph` + `lore` | ADR-0004 |
| Qué recuerda cada personaje | `memory` | Sección 8, AD-1 |
| Qué se le pide al modelo | `mind` | ADR-0002, AD-6 |
| Con qué modelo | `llm`, configuración | ADR-0005 |
| Dónde se guarda | `session` | ADR-0003 |
| Qué se mide | `trace`, `eval/` | [evaluation-plan.md](evaluation-plan.md) |

## 16. Lo que deliberadamente no se construye todavía

- **Base vectorial o índice aproximado.** Hasta 50.000 vectores por sesión, el coseno exacto en memoria responde en milisegundos y elimina el recuerdo del índice como variable de confusión.
- **PostgreSQL.** No hay concurrencia de escritura ni consultas entre sesiones que lo justifiquen.
- **Conversaciones entre personajes generadas por modelo.** AD-2.
- **Interpretación de órdenes en lenguaje natural.** Las acciones del jugador son botones.
- **Reintento de propuestas rechazadas.** Añade una llamada y esconde el fallo que se quiere medir.
- **Moderación con un segundo modelo.** La guarda de salida es determinista; el riesgo residual está aceptado en la línea base de seguridad.
- **Cuentas, guardado entre visitas, multijugador.**
- **Exportación de trazas con OpenTelemetry.** La tabla `trace` es la telemetría que la evaluación necesita; exportarla a un colector es deuda registrada.
- **Caché de respuestas del modelo.** Falsearía la latencia medida.
- **Paquete de memoria publicado como biblioteca.** Se mantiene la frontera; no se publica.
- **Cliente en motor de juego.**

## 17. Dependencias previstas

Cada una se confirma (versión vigente, licencia, actividad) al añadirla, y queda anotada en el índice de ADR. Las licencias de esta tabla son las que recuerdo, no las verifiqué en esta fase.

| Dependencia | Para qué | Salida si hay que quitarla |
|---|---|---|
| Biblioteca estándar de Go (`net/http`, `log/slog`, `database/sql`, `encoding/json`) | Servidor, registro, SQL | — |
| `modernc.org/sqlite` | SQLite sin compilador de C, clave en Windows | Cambiar el controlador por otro; el SQL no cambia |
| `gopkg.in/yaml.v3` | Cargar los datos del mundo | Cualquier lector de YAML; el esquema es propio |
| `pgregory.net/rapid` | Pruebas basadas en propiedades del motor y de los límites | `testing/quick` de la biblioteca estándar, con menos reducción de casos |
| React, Vite, Vitest, Playwright | Cliente y sus pruebas | El cliente es una pantalla; reescribirlo cuesta días |
| `uv`, `ruff`, `pytest`, `httpx`, `pydantic`, `pyyaml` | Arnés de evaluación | El arnés es un cliente HTTP; no hay dependencia de fondo |
| Task | Puntos de entrada de un comando en cualquier sistema | Los comandos subyacentes están en `CONTRIBUTING.md` |
