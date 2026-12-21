# lorekeep — Hitos y capacidad

Última actualización: 2026-12-20. Las tareas están en [tasks.md](tasks.md); este archivo da la vista por hitos, la capacidad frente al apetito del [PRD](../prd.md#apetito) y el procedimiento de la comprobación de consistencia.

## Hitos

Orden por riesgo: esqueleto andante, supuesto más riesgoso, cimientos bloqueantes, historias medidas, pulido.

| Hito | Objetivo | Tareas | Fecha objetivo | Salida |
|---|---|---|---|---|
| M0 | Esqueleto andante | T-001 a T-013 | 2026-12-13 | Un turno con modelo simulado atraviesa cliente, API, mente, motor y base; traza; CI con L1 a L4 |
| M1 | Modelo local en 8 GB | T-014 a T-016 y T-075 | 2026-12-20 | Banco de 60 prompts; modelo predeterminado fijado o reencuadre registrado |
| M2 | Cimientos (bloqueante) | T-017 a T-033 | 2027-01-10 | Motor completo con propiedades, reloj, percepción, mundo y lore validados, embeddings, índice, grafo |
| M3 | Memoria medida | T-034 a T-048 | 2027-01-31 | `memory-core` con B0 a B4 y tres semillas en B4 |
| M4 | Límites medidos | T-049 a T-055 | 2027-02-21 | `leaks` con K0, K1, K2 |
| M5 | Acciones y persona | T-056 a T-062 | 2027-03-14 | `actions` y `persona`; planes al alba y rumores si no se recortaron |
| M6 | Comparación | T-063 a T-065 | 2027-03-21 | Tabla de cuatro modelos, informe generado, análisis de fallos |
| M7 | Demo pública | T-066 a T-074 | 2027-04-04 | Demo con topes, reproducción, README final |

## Dependencias entre hitos y camino crítico

```mermaid
flowchart LR
    M0[M0 esqueleto] --> M1[M1 modelo local]
    M0 --> M2[M2 cimientos]
    M1 --> M2
    M2 --> M3[M3 memoria]
    M3 --> M4[M4 límites]
    M3 --> M5[M5 acciones y persona]
    M4 --> M6[M6 comparación]
    M5 --> M6
    M6 --> M7[M7 demo]
```

M2 avanza con T-075 y T-016 abiertas, porque no depende del modelo; M1 no cerró en su fecha objetivo (Q-15).

Camino crítico dentro de los hitos (cada flecha es "depende de"):

```
T-001 → T-003 → T-006 → T-007 → T-009 → T-010 → T-013                 (M0)
T-014 → T-015 → T-075 → T-016                                          (M1)
T-020 → T-022 → T-025 → T-026 → T-027 → T-028 → T-029 → T-031 → T-036   (M2 → M3)
T-036 → T-038 → T-043 → T-044 → T-045 → T-046 → T-047 → T-048          (M3)
T-049 → T-051 → T-055                                                  (M4)
T-056 → T-057 → T-060 → T-063 → T-064 → T-065                          (M5 → M6)
T-066 → T-067 → T-072 → T-074                                          (M7)
```

Se pueden hacer en otro orden, una vez cumplidas sus dependencias, las marcadas `[P]` en tasks.md: T-004, T-008, T-023, T-030, T-032, T-037, T-041, T-052, T-068, T-070.

## Capacidad

Estimación por tamaño (XS 1 h, S 2 h, M 3 h, L 5 h; las de contenido, por su tiempo máximo) frente a 9 horas semanales.

| Lote | Hitos | Semanas | Horas disponibles | Horas estimadas | Diferencia |
|---|---|---|---|---|---|
| 1 | M0, M1, M2 | 7 (incluida la de margen) | 63 | 36 + 13 + 48 = 97 | +54 % |
| 2 | M3, M4 | 6 | 54 | 48 + 19 = 67 | +24 % |
| 3 | M5, M6, M7 | 6 | 54 | 22 + 8 + 27 = 57 | +6 % |
| **Total** | | **19** | **171** | **221** | **+29 %** |

El plan, tal como está descompuesto, no cabe en el apetito del PRD. Las estimaciones son mías y no están medidas; la primera medición real es M0.

Lo que ahorra el orden de recorte del PRD, aplicado entero: planes al alba y rumores (T-061, T-062: 6 h); comparación con dos modelos (≈ 1 h, casi todo es tiempo de máquina); demo solo de reproducción (T-066, T-067, T-068, T-073: 11 h); persona solo determinista (T-059: 3 h). Total ≈ 21 h, que deja el plan en ≈ 200 h, todavía un 17 % por encima.

### Regla de replanificación

1. Al cerrar M0 se anota en este archivo la duración real de cada tarea y la razón real/estimado.
2. Con esa razón se vuelve a proyectar el total. Si la proyección supera la capacidad en más de un 15 %, antes de empezar M1 se toma una de las decisiones de Q-1 en [open-questions.md](../open-questions.md) y se anota aquí.
3. Al cierre de cada lote se repite la proyección (cortacircuitos del PRD): el trabajo no se extiende solo.

| Tarea | Estimado (h) | Real (h) |
|---|---|---|
| (se rellena al cerrar M0) | | |

## Comprobación de consistencia

Pasada de solo lectura sobre `docs/prd.md`, `docs/architecture.md`, `docs/adr/`, `docs/security-baseline.md`, `docs/evaluation-plan.md`, `docs/world/world-bible.md` y `docs/plan/tasks.md`. Se rehace al cerrar cada hito; el resultado vigente está en [tasks.md](tasks.md#comprobación-de-consistencia-2026-11-20).

| Pasada | Busca |
|---|---|
| Huecos de cobertura | Un `FR-n` sin tarea; una tarea sin `FR-n` ni ADR; una entidad del modelo de datos que ninguna tarea crea; una ruta de la API sin prueba de integración |
| Inconsistencia | Una tarea que contradice un ADR aceptado; un ADR sustituido sin marcar; dos documentos que nombran lo mismo de forma distinta; identificadores de tarea citados que no existen |
| Duplicación | El mismo requisito dicho dos veces con palabras distintas |
| Ambigüedad | "Rápido", "seguro", "robusto" sin criterio medible; restos de marcadores sin rellenar |
| Subespecificación | Un criterio de aceptación para el que no se puede escribir una prueba; un Verify que no sale con código distinto de 0 al fallar |
| Principios | Algo que viola las reglas de arquitectura de `CONTRIBUTING.md` o un no objetivo del PRD que se está construyendo |

Severidad: CRITICAL (viola una regla de arquitectura o deja sin cubrir un requisito base) · HIGH (requisitos en conflicto, atributo de seguridad o rendimiento ambiguo, criterio imposible de probar) · MEDIUM (deriva de términos, hueco no funcional) · LOW (redacción). CRITICAL y HIGH se corrigen antes de seguir.
