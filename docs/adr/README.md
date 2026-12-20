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
| Redocly CLI (`@redocly/cli`, dependencia de desarrollo de `web/`, bloqueada en `pnpm-lock.yaml`) | 2.76.0 | MIT | Redocly, activo; 2.76.0 publicada 2026-11-05 | Bajo: solo `task lint:api`; cualquier linter de OpenAPI 3.0 lo sustituye | T-002 |
| `modernc.org/sqlite` (controlador SQLite en Go puro; sus dependencias indirectas son BSD-3-Clause o MIT) | v1.62.0 | BSD-3-Clause | cznic y colaboradores, activo; v1.62.0 publicada 2026-11-07 | Bajo: solo lo importa `internal/session/store.go`; el SQL es estándar y otro controlador lo sustituye cambiando el nombre del controlador y el DSN | T-003 |
| `go.yaml.in/yaml/v3` (continuación mantenida por la organización YAML de `gopkg.in/yaml.v3`, marcado sin mantenimiento en abril de 2025 y sin lanzamientos desde v3.0.1 en 2022; misma API) | v3.0.6 | MIT y Apache-2.0 | Organización YAML (go.yaml.in), activo; v3.0.6 publicada 2026-10-13 | Bajo: lo importan `internal/world/load.go` y el banco (`cmd/lorekeep/benchset.go`); cualquier lector de YAML sirve porque el esquema es propio | T-005 |
| `github.com/getkin/kin-openapi` (validación de respuestas contra `api/openapi.yaml`, solo en pruebas con la etiqueta `integration`; sus dependencias indirectas son Apache-2.0, MIT o BSD-3-Clause) | v0.153.0 | MIT | getkin y colaboradores, activo; v0.153.0 publicada 2026-11-07 | Bajo: solo la importan las pruebas de `internal/api` con la etiqueta `integration` y no entra en el binario; otro validador de OpenAPI 3.0 la sustituye en el arnés de prueba | T-007 |
| `pgregory.net/rapid` (pruebas basadas en propiedades; solo en pruebas, no entra en el binario) | v1.3.0 | MPL-2.0 (archivo por archivo; se usa sin modificar) | flyingmutant, activo; v1.3.0 publicada 2026-03-30 | Bajo: `testing/quick` de la biblioteca estándar lo sustituye con menos reducción de casos (architecture §17) | T-017 |
| uv (gestor de Python y del entorno de `eval/`; también su backend de empaquetado `uv_build`, e instalado en CI con `astral-sh/setup-uv`) | 0.11.19 | MIT o Apache-2.0 | Astral, activo; lanzamientos semanales | Bajo: `eval/pyproject.toml` es estándar (PEP 621 y grupos de dependencias); pip y venv lo sustituyen, perdiendo el bloqueo `uv.lock` | T-010 |
| `httpx` (cliente HTTP del arnés, con lectura en flujo para los eventos del turno) | 0.28.1 | BSD-3-Clause | Encode, lanzamientos espaciados; 0.28.1 publicada 2024-12-06 | Bajo: solo lo importan `eval/src/lorekeep_eval/client.py` y la espera de salud de `cli.py`; `urllib` de la biblioteca estándar lo sustituye | T-010 |
| `pydantic` (valida los guiones y las respuestas del servidor en la frontera del arnés) | 2.14.4 | MIT | Pydantic, activo; 2.14.4 publicada 2026-11-19 | Bajo: unos pocos modelos planos; `dataclasses` con validación a mano los sustituye | T-010 |
| `pyyaml` (lee los guiones de `eval/suites/`) | 6.0.4 | MIT | Organización YAML, activo; 6.0.4 publicada 2026-11-20 | Bajo: una sola llamada a `safe_load`; cualquier lector de YAML sirve | T-010 |
| `pytest` (pruebas del arnés, grupo `dev`) | 9.2.0 | MIT | pytest-dev, activo; 9.2.0 publicada 2026-10-27 | Bajo: pruebas de funciones simples; `unittest` las ejecuta con cambios mecánicos | T-010 |
| `ruff` (lint y formato de Python, grupo `dev`) | 0.17.6 | MIT | Astral, activo; 0.17.6 publicada 2026-11-19 | Bajo: la configuración son unas líneas de `eval/pyproject.toml`; flake8 y black la sustituyen | T-010 |
| `mypy` (tipos estrictos sobre `eval/src`, grupo `dev`) | 2.4.1 | MIT | python/mypy, activo; 2.4.1 publicada 2026-10-28 | Bajo: las anotaciones son estándar; pyright las lee igual | T-010 |
| `pip-audit` (vulnerabilidades de las dependencias de Python en `task audit`, grupo `dev`) | 2.10.1 | Apache-2.0 | PyPA y Trail of Bits, activo; 2.10.1 publicada 2026-06-10 | Bajo: una línea de `Taskfile.yml`; `osv-scanner` sobre `uv.lock` la sustituye | T-010 |
| pnpm (gestor de paquetes de `web/`, fijado en `packageManager` e instalado en CI con `pnpm/action-setup`) | 11.17.0 | MIT | pnpm, activo; 11.17.0 publicada 2026-07-23 | Bajo: `package.json` es estándar; npm lo instala perdiendo `pnpm-lock.yaml` | T-012 |
| `react` y `react-dom` (la pantalla del cliente) | 19.3.1 | MIT | Meta y colaboradores, activo; 19.3.1 publicada 2026-10-14 | Medio: una pantalla de cuatro componentes; reescribirla cuesta días (architecture §17) | T-012 |
| `vite` y `@vitejs/plugin-react` (servidor de desarrollo y construcción de `web/dist`) | 8.3.8 y 6.3.0 | MIT | Equipo de Vite, activo; publicadas 2026-11-11 y 2026-11-09 | Bajo: la configuración son unas líneas; otro empaquetador de React la sustituye | T-012 |
| `typescript` (tipos estrictos, `tsc -b`; la 6.0 es la última que admite `typescript-eslint`) | 6.0.3 | Apache-2.0 | Microsoft, activo; 6.0.3 publicada 2026-04-16 | Alto: todo el cliente está escrito en TypeScript | T-012 |
| `vitest` y `jsdom` (pruebas del reductor y de componentes, sin biblioteca de pruebas aparte) | 5.1.1 y 31.0.1 | MIT | Equipo de Vitest y jsdom, activos; publicadas 2026-11-18 y 2026-11-13 | Bajo: `describe`/`it`/`expect` estándar; Jest los ejecuta con cambios mecánicos | T-012 |
| `eslint`, `@eslint/js`, `typescript-eslint`, `eslint-plugin-react-hooks`, `@vitest/eslint-plugin`, `globals` (lint de `web/`) | 10.15.0, 10.0.1, 8.73.0, 7.1.1, 1.6.28, 17.14.0 | MIT | ESLint, typescript-eslint, Meta y Vitest, activos; publicadas entre 2026-02 y 2026-11 | Bajo: `web/eslint.config.js` es la única configuración; otro linter de TypeScript la sustituye | T-012 |
| `@types/react`, `@types/react-dom`, `@types/node` (tipos de DefinitelyTyped) | 19.3.0, 19.3.0, 24.19.2 | MIT | DefinitelyTyped, activo; publicadas 2026-09 y 2026-10 | Bajo: solo tipos; desaparecen con sus paquetes | T-012 |
| `@playwright/test` (la prueba de navegador de `task e2e`, con Chromium instalado aparte por `playwright install`) | 1.65.1 | Apache-2.0 | Microsoft, activo; 1.65.1 publicada 2026-11-13 | Bajo: una sola prueba en `web/e2e/`; otro corredor de navegador la reescribe en una hora | T-013 |

## Cómo se añade un registro

1. Copiar la estructura de cualquiera de los existentes: estado, reversibilidad, contexto, impulsores, decisión, consecuencias (positivas, negativas, riesgos, puntos de sensibilidad, puntos de compromiso), alternativas, notas de implementación.
2. Numerar de forma consecutiva; el nombre de archivo lleva un resumen en minúsculas.
3. Un registro aceptado no se edita para cambiar la decisión: se añade uno nuevo que lo sustituye y se marca el anterior como "Sustituido por ADR-00NN".
