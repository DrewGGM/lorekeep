# Registros de decisión

Solo las decisiones de un solo sentido (caras de revertir) tienen registro aquí. Las reversibles están en la espina de decisiones de [architecture.md](../architecture.md#15-espina-de-decisiones).

| ID | Título | Estado | Fecha |
|---|---|---|---|
| [ADR-0001](ADR-0001-monolito-modular-go.md) | Servidor autoritativo como monolito modular en Go, con el arnés de evaluación como cliente HTTP en Python | Aceptado | 2026-11-19 |
| [ADR-0002](ADR-0002-turno-en-dos-fases.md) | Turno en dos fases: decisión restringida por esquema, validación determinista, habla | Aceptado; sujeto a la medición de M1 | 2026-11-19 |
| [ADR-0003](ADR-0003-sqlite-por-sesion.md) | Un archivo SQLite por sesión y búsqueda vectorial exacta en proceso | Aceptado | 2026-11-19 |
| [ADR-0004](ADR-0004-limites-por-recuperacion.md) | Los límites de conocimiento se imponen en la recuperación, no en el prompt | Aceptado | 2026-11-19 |
| [ADR-0005](ADR-0005-inferencia-local-primero.md) | Inferencia local primero con modelos abiertos fijados; el modelo alojado es brazo de comparación y motor de la demo | Aceptado; modelo predeterminado sujeto a M1 | 2026-11-19 |

## Registro de dependencias

Cada dependencia nueva añade una línea aquí en el mismo commit que la introduce. Hasta la tarea T-001 la tabla está vacía a propósito: las candidatas están en [architecture.md](../architecture.md#17-dependencias-previstas) y sus datos se confirman al añadirlas.

| Dependencia | Versión fijada | Licencia | Mantenimiento (último lanzamiento, mantenedores) | Costo de salida | Introducida en |
|---|---|---|---|---|---|
| `golang.org/x/vuln` (`govulncheck`, directiva `tool` de `go.mod`) | v1.9.0 | BSD-3-Clause | Equipo de Go; v1.9.0 publicada 2026-10-11 | Bajo: solo la usa `task audit`; se cambia por el binario instalado a mano | T-001 |
| `golangci-lint` (vía `go run` en `Taskfile.yml`) | v2.15.0 | GPL-3.0 (herramienta, no se enlaza) | golangci, activo; v2.15.0 publicada 2026-10-16 | Medio: `.golangci.yml` se traduce a `go vet`, `staticcheck` y revisión | T-001 |
| Task (`go-task`, instalado en CI con `go install`) | v3.54.0 | MIT | go-task, activo; v3.54.0 publicada 2026-10-01 | Bajo: los comandos subyacentes están en `CONTRIBUTING.md` | T-001 |
| Redocly CLI (`@redocly/cli`, vía `npx` en `Taskfile.yml`) | 2.76.0 | MIT | Redocly, activo; 2.76.0 publicada 2026-11-05 | Bajo: solo `task lint:api`; cualquier linter de OpenAPI 3.0 lo sustituye | T-002 |
| `modernc.org/sqlite` (controlador SQLite en Go puro; sus dependencias indirectas son BSD-3-Clause o MIT) | v1.62.0 | BSD-3-Clause | cznic y colaboradores, activo; v1.62.0 publicada 2026-11-07 | Bajo: solo lo importa `internal/session/store.go`; el SQL es estándar y otro controlador lo sustituye cambiando el nombre del controlador y el DSN | T-003 |
| `go.yaml.in/yaml/v3` (continuación mantenida por la organización YAML de `gopkg.in/yaml.v3`, marcado sin mantenimiento en abril de 2025 y sin lanzamientos desde v3.0.1 en 2022; misma API) | v3.0.6 | MIT y Apache-2.0 | Organización YAML (go.yaml.in), activo; v3.0.6 publicada 2026-10-13 | Bajo: solo lo importa `internal/world/load.go`; cualquier lector de YAML sirve porque el esquema es propio | T-005 |
| `github.com/getkin/kin-openapi` (validación de respuestas contra `api/openapi.yaml`, solo en pruebas con la etiqueta `integration`; sus dependencias indirectas son Apache-2.0, MIT o BSD-3-Clause) | v0.153.0 | MIT | getkin y colaboradores, activo; v0.153.0 publicada 2026-11-07 | Bajo: solo la importan las pruebas de `internal/api` con la etiqueta `integration` y no entra en el binario; otro validador de OpenAPI 3.0 la sustituye en el arnés de prueba | T-007 |

## Cómo se añade un registro

1. Copiar la estructura de cualquiera de los existentes: estado, reversibilidad, contexto, impulsores, decisión, consecuencias (positivas, negativas, riesgos, puntos de sensibilidad, puntos de compromiso), alternativas, notas de implementación.
2. Numerar de forma consecutiva; el nombre de archivo lleva un resumen en minúsculas.
3. Un registro aceptado no se edita para cambiar la decisión: se añade uno nuevo que lo sustituye y se marca el anterior como "Sustituido por ADR-00NN".
