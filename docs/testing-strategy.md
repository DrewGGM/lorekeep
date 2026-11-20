# lorekeep — Estrategia de pruebas

Última actualización: 2026-11-20. Qué tipo de prueba lleva cada componente, cuánta cobertura se exige según su criticidad, dónde es obligatorio escribir la prueba primero y cuáles son los cuatro niveles de validación. Las puertas de CI que ejecutan todo esto están en [quality-baseline.md](quality-baseline.md#3-puertas-de-ci-y-comandos). La evaluación de calidad del modelo (suites con modelo real) es otra cosa y está en [evaluation-plan.md](evaluation-plan.md); aquí solo entra la suite de humo, que corre en CI.

## 1. Criterios

Escala de criticidad: `NONE` (documentos, código generado) · `LOW` (herramientas internas) · `MEDIUM` (soporte, interfaz no crítica) · `MEDIUM-HIGH` (caminos críticos, API pública, flujos del turno) · `HIGH` (integridad del estado, confidencialidad del conocimiento, aislamiento entre sesiones, topes de gasto, las funciones que producen las cifras publicadas).

Puertas de tipo de prueba, en orden: TG0 omitir todo (solo criticidad `NONE`) · TG1 unitaria (hay lógica) · TG2 integración (se cruza una frontera: HTTP, SQLite, sistema de archivos) · TG3 de punta a punta (interfaz en un camino crítico) · TG4 contrato (API con dos o más clientes) · TG5 humo (superficie desplegable con CI) · TG6 basada en propiedades (dominio de entrada grande con invariantes estables y criticidad ≥ `MEDIUM-HIGH`).

Dependencias en las pruebas, de más a menos realista: SQLite real en un directorio temporal > adaptador simulado propio con semántica simple (`llm/fake`, embeddings simulados) > respuestas HTTP grabadas de un proveedor real. Ninguna prueba de CI habla con un modelo real (AD-5). El motor no se simula nunca: es puro y barato.

## 2. Pruebas por componente

| Componente | Criticidad | TG1 | TG2 | TG3 | TG4 | TG5 | TG6 | Prueba primero |
|---|---|---|---|---|---|---|---|---|
| `world`: `Apply`, catálogo, invariantes | HIGH | Sí | No: es puro | No | No | No | Sí | Obligatoria |
| `world`: gramática de reglas y disparadores | HIGH | Sí | No | No | No | No | Sí (ida y vuelta) | Obligatoria |
| `world`: `Tick`, horarios, percepción | HIGH | Sí | No | No | No | No | Sí (reloj monótono) | Obligatoria |
| `world` y `lore`: validador de `worlddata/` | HIGH | Sí, de tabla | No | No | No | No | No: dominio finito | Obligatoria |
| `lore`: filtro por límite, avisos, guarda de salida | HIGH | Sí | Sí (índice construido) | No | No | No | Sí | Obligatoria |
| `memory`: importancia y puntuación | HIGH | Sí | No | No | No | No | Sí | Obligatoria |
| `memory`: flujo y reflexión | MEDIUM-HIGH | Sí | Sí (SQLite + modelo simulado) | No | No | No | No | Recomendada |
| `graph` | MEDIUM-HIGH | Sí | Sí (SQLite) | No | No | No | No | Recomendada |
| `mind`: armador de contexto | MEDIUM-HIGH | Sí | No | No | No | No | Sí (presupuesto, testigos) | Obligatoria |
| `mind`: ciclo de turno, cognición de fondo | MEDIUM-HIGH | No | Sí (modelo simulado, SQLite real) | No | No | No | No | Recomendada |
| `llm`: adaptadores | MEDIUM-HIGH | No | Sí (respuestas grabadas) | No | Sí (suite `llmtest`) | No | No | — |
| `llm`: planificador | MEDIUM-HIGH | Sí | No | No | No | No | No | Recomendada |
| `embed` | MEDIUM | Sí | Sí (respuestas grabadas) | No | Sí (misma suite de contrato) | No | Sí (códec, top-k) | — |
| `session`: archivos, idempotencia, límites, presupuesto, recolector | HIGH | Sí | Sí (archivos reales) | No | No | No | Sí (idempotencia) | Obligatoria en límites y presupuesto |
| `trace` | MEDIUM | No | Sí | No | No | No | No | — |
| `api` | MEDIUM-HIGH | No | Sí (`httptest` + servidor completo con modelo simulado) | No | Conformidad con `api/openapi.yaml` | Sí (`--smoke`) | No | El contrato antes que el manejador |
| `cmd/lorekeep` | LOW | No | Cubierto por `install` y `smoke` | No | No | Sí | No | — |
| `web/src/turnStream.ts` | MEDIUM-HIGH | Sí | No | No | No | No | No | Recomendada |
| `web`: pantalla | MEDIUM | Sí (componentes) | No | Sí, un recorrido | No | No | No | — |
| `eval`: métricas y estadística | HIGH | Sí, con transcripciones de referencia | No | No | No | No | No | Obligatoria |
| `eval`: cliente, ejecutor, generadores | MEDIUM-HIGH | Sí | Sí (contra el servidor con modelo simulado) | No | Conformidad con `api/openapi.yaml` | Sí (`eval:smoke`) | No | — |
| `worlddata/` (contenido) | MEDIUM | El validador, en L1 | No | No | No | No | No | — |
| `internal/mind/prompts.go` | MEDIUM-HIGH | Prueba del armador | Humo | No | No | No | No | La suite afectada tras cada cambio |
| `docs/` | NONE | TG0 | | | | | | |

Notas:

- **TG3.** La pantalla es `MEDIUM`, pero el recorrido "crear sesión, hablar con un personaje, ver la línea de sistema y el habla" es el camino crítico de US-6. Lleva una sola prueba de Playwright con el modelo simulado; nada más de punta a punta.
- **TG4.** El cliente web y el arnés se despliegan juntos con el servidor, así que no hay pruebas de contrato dirigidas por el consumidor. Lo que sí hay, porque ADR-0001 lo exige, es conformidad: las pruebas de integración de `api` validan cada respuesta contra `api/openapi.yaml`, y las del arnés también. Para los proveedores de modelo, la suite `internal/llm/llmtest` es el contrato que exige ADR-0005.
- **Pruebas en vivo.** Las que necesitan Ollama llevan la etiqueta `live` (`go test -tags=live …`), nunca corren en CI y se usan solo como Verify de las tareas que tocan un adaptador real.
- **Rendimiento.** Las que miden tiempo llevan la etiqueta `perf` y corren a mano (FF-5).

### Pruebas basadas en propiedades

Con `pgregory.net/rapid`. Cada semilla que falle se convierte en una fila de una prueba de tabla.

| Propiedad | Paquete | Generador | Afirma |
|---|---|---|---|
| Invariantes del mundo | `world` | Secuencias de 1 a 50 acciones con identificadores válidos e inválidos sobre estados alcanzables | Tras cada paso se cumplen los invariantes 1, 2, 3 y 5; el reloj no retrocede |
| Rechazo sin efecto | `world` | Igual | Si `Apply` devuelve un rechazo, el estado devuelto es igual al de entrada |
| Determinismo | `world` | Igual | Misma entrada, misma salida, bytes iguales |
| Ida y vuelta de la gramática | `world` | Predicados al azar de la gramática cerrada | `Parse(Print(p))` equivale a `p` |
| Sin testigo ajeno (FF-10) | `mind` | Mundos al azar (entradas, dueños, condiciones, testigos), memorias con texto del jugador, consultas | Ningún prompt armado contiene un testigo fuera del límite del personaje |
| Filtro antes que orden | `lore` | Igual | Ninguna entrada fuera del límite aparece entre los candidatos ni en los avisos |
| Presupuesto del prompt (FF-4) | `mind` | Tamaños de sección al azar, hasta el máximo del mundo | Total ≤ 2.250 tokens estimados; persona e instrucciones nunca se recortan |
| Puntuación | `memory` | Conjuntos candidatos al azar | Cada puntaje en [0, 3]; subir la importancia de una memoria, con lo demás igual, nunca baja su posición |
| Códec y top-k | `embed` | Vectores al azar | `Decode(Encode(v)) == v`; `TopK` coincide con ordenar todo por coseno |
| Idempotencia de turnos | `session` | Secuencias de envíos con identificadores repetidos y cuerpos iguales o distintos | Un identificador procesado nunca se ejecuta dos veces; cuerpo distinto devuelve `TURN_ID_CONFLICT` |

## 3. Cobertura por criticidad

La cobertura es un cable trampa, no una meta. Go solo mide sentencias; para el núcleo `HIGH` la fuerza de las aserciones la mide la prueba de mutación, no un porcentaje más alto.

| Unidad | Criticidad | Mínimo | Medida | Mutación |
|---|---|---|---|---|
| `internal/world` | HIGH | 90 % | Sentencias | Sí, al cerrar M2 y M4; puntuación ≥ 75 % |
| `internal/lore` | HIGH | 90 % | Sentencias | Sí, al cerrar M4; ≥ 75 % |
| `internal/memory` | HIGH | 85 % | Sentencias | No |
| `internal/session` | HIGH | 85 % | Sentencias | No |
| `internal/mind`, `internal/graph`, `internal/llm`, `internal/api` | MEDIUM-HIGH | 80 % | Sentencias | No |
| `internal/embed`, `internal/trace` | MEDIUM | 70 % | Sentencias | No |
| `cmd/lorekeep` | LOW | Sin umbral (cubierto por `install` y `smoke`) | — | No |
| `web/src/turnStream.ts` | MEDIUM-HIGH | 90 % | Ramas | No |
| Resto de `web/src` | MEDIUM | 60 % | Líneas | No |
| `eval/src/lorekeep_eval/metrics`, `stats.py` | HIGH | 90 % | Ramas | No |
| Resto de `eval/src` | MEDIUM-HIGH | 70 % | Ramas | No |

- `task cover` corre `go test -tags=integration ./... -coverprofile=coverage.out -covermode=atomic` (las pruebas de integración cuentan) y comprueba los umbrales por paquete con una herramienta de umbrales configurada en `.testcoverage.yml`, que se registra como dependencia al añadirla. Vitest y `pytest --cov --cov-branch` aplican los suyos.
- Regla de delta: ningún paquete baja más de 2 puntos respecto a `main`, aunque siga por encima del mínimo.
- Un archivo excluido de la medida lleva el motivo en la configuración. Pruebas sin aserción, solo de instantánea o con puntos de entrada exclusivos para pruebas no cuentan.
- Prueba de mutación: herramienta candidata para Go, por confirmar en el registro de dependencias cuando se añada (TD-7). Se corre a mano y su resultado va al commit de cierre del hito.

## 4. Los cuatro niveles de validación

Los mismos de [CONTRIBUTING.md](../CONTRIBUTING.md#commands), en el orden en que se corren. Son la fuente de la línea Verify de cada tarea.

```
L1  task lint
L2  task test
L3  task itest
L4  task e2e && task eval:smoke && task audit
```

| Nivel | Qué prueba | Cuándo | Qué ejecuta |
|---|---|---|---|
| L1 | Forma y estilo: linters de Go, TypeScript y Python; fronteras de importación; reloj y azar prohibidos en el dominio; contrato OpenAPI; datos del mundo válidos | Tras cada cambio; cero errores antes de seguir | `task lint`, desglosado en [quality-baseline.md](quality-baseline.md#31-contrato-de-taskfileyml) |
| L2 | La lógica por separado: unitarias y de propiedades | Tras cada unidad de trabajo | `task test` |
| L3 | Las piezas juntas: el servidor arranca, la API responde conforme al contrato, SQLite real, modelo simulado, arnés contra servidor | Antes de dar una tarea por terminada | `task itest` |
| L4 | Funciona de verdad: recorrido en el navegador, dos corridas de humo idénticas, vulnerabilidades | Antes de cerrar un hito | `task e2e && task eval:smoke && task audit` |

Además del L4, al cerrar un hito desde M1 se corren a mano FF-5 y FF-6 (rendimiento) y, si el hito lo marca, la suite viva correspondiente con `task eval`.

## 5. Prueba primero

Obligatoria donde la tabla de la sección 2 dice "Obligatoria", que coincide con lo que `CONTRIBUTING.md` nombra: `internal/world`, la puntuación de `internal/memory` y el filtrado de `internal/lore`, más el validador del mundo, el armador de contexto, los límites y el presupuesto de `session` y las métricas del arnés.

Ciclo:

1. Rojo: una prueba mínima, de un comportamiento, con nombre que lo describe.
2. Comprobar el rojo: falla por la razón esperada (falta el comportamiento), no por un error de compilación ajeno.
3. Verde: el código más simple que la pasa.
4. Comprobar el verde: pasa, las demás siguen pasando, la salida está limpia.
5. Refactorizar en verde, sin añadir comportamiento.

En una tarea que toca la API el orden es: contrato en `api/openapi.yaml` → prueba de integración que falla → implementación. La prueba que falla es la línea Verify de la tarea.

Corrección de errores: primero una prueba que reproduce el fallo; después la corrección. Un fallo encontrado por una suite de evaluación se reproduce, cuando se puede, con el modelo simulado y un guion mínimo.

## 6. Datos de prueba

| Qué | Dónde |
|---|---|
| Mundos mínimos para el motor | `internal/world/testdata/` |
| Guiones del modelo simulado | `internal/llm/testdata/fake/` |
| Respuestas grabadas de Ollama y del proveedor alojado | `internal/llm/testdata/`, `internal/embed/testdata/` |
| Lore de prueba con testigos | `internal/lore/testdata/` |
| Transcripciones de referencia para las métricas | `eval/tests/fixtures/` |
| Guiones de la suite de humo | `eval/suites/smoke/` |

Las respuestas grabadas se regeneran con una prueba `live` y se revisan en el diff; nunca se editan a mano.

## 7. Prohibido

- Esperas fijas (`time.Sleep`, `setTimeout` en pruebas) con más de dos cifras de milisegundos; el reloj de juego es un valor y el del sistema se inyecta.
- Pruebas sin aserción, con cuerpo vacío o con marcadores de foco (`it.only`, `test.only`): `vitest/no-focused-tests` y revisión.
- Nombres con "y": una prueba que comprueba dos cosas se parte en dos.
- Simular `world`, simular `session` o simular SQLite.
- Afirmar sobre el comportamiento de un doble en lugar de sobre el resultado.
- Una prueba de CI que dependa de la red, de una GPU o de un modelo real.
