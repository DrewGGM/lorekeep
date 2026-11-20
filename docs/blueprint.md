# lorekeep — Índice del diseño

Estado: listo para implementar · Última actualización: 2026-11-20

Índice, no contenido: un párrafo y un enlace por parte. Para trabajar en una tarea basta con [CONTRIBUTING.md](../CONTRIBUTING.md) y [plan/tasks.md](plan/tasks.md).

## 1. Problema y usuarios → [prd.md](prd.md#resumen)

Los personajes movidos por un modelo de lenguaje olvidan en sesiones largas, revelan lo que no podrían saber y no son fiables con el estado. No hay cifras públicas de una arquitectura de memoria de esa familia corriendo en una GPU de consumo de 8 GB que midan a la vez recuerdo, fugas, acciones inválidas, latencia y tokens. Usuario primario: un revisor técnico que decide en diez minutos si hay criterio de ingeniería; secundario: quien juega la demo.

## 2. Especificación → [prd.md](prd.md)

Objetivo principal: una medición reproducible con líneas base. Métricas titulares: recuerdo a 150 turnos o más (SM-1) y tasa de fuga (SM-2), con contramétricas que impiden ganarlas haciendo trampa. 31 requisitos funcionales (FR-1 a FR-31), 13 criterios de aceptación, alcance congelado (7 lugares, 6 personajes, 80-120 entradas de lore), orden de recorte y supuestos A-1 a A-10.

## 3. Arquitectura → [architecture.md](architecture.md) · [adr/](adr/README.md)

Monolito modular en Go, autoritativo en el servidor; característica rectora: evaluabilidad (todo salvo el modelo es determinista y cada turno deja traza). Turno en dos llamadas cortas alrededor de un motor de reglas puro; un archivo SQLite por sesión con búsqueda vectorial exacta; límites de conocimiento impuestos en la recuperación; inferencia local primero con Ollama y un modelo alojado como comparación. Cinco ADR para las decisiones de un solo sentido; lo que deliberadamente no se construye está en la sección 16.

## 4. Seguridad → [security-baseline.md](security-baseline.md)

ASVS nivel 1, con rigor de nivel 2 en todo lo que toca al modelo y en el consumo. Diagrama de flujo con fronteras, análisis de flujo tóxico, 20 amenazas con disposición y prueba, 7 casos de abuso automatizables, cuatro capas de tope de gasto para la demo, riesgos aceptados con caducidad.

## 5. Calidad y operación → [quality-baseline.md](quality-baseline.md)

Reglas de código por lenguaje y su linter; 18 funciones de aptitud, una o más por característica; contrato de `Taskfile.yml` y trabajos de CI que bloquean la fusión; estabilidad por punto de integración; objetivos de nivel de servicio de latencia por turno (p95 ≤ 2,5 s al primer token, ≤ 7 s el turno) con su política de presupuesto de error; observabilidad; registro de deuda técnica.

## 6. Pruebas → [testing-strategy.md](testing-strategy.md)

Tipos de prueba por componente según las puertas TG0 a TG6; cobertura mínima por criticidad (90 % en `world` y `lore`); prueba primero obligatoria en el motor, la puntuación de memoria, el filtrado de lore, el validador del mundo, el armador de contexto y las métricas. Los cuatro niveles de validación:

```
L1  task lint
L2  task test
L3  task itest
L4  task e2e && task eval:smoke && task audit
```

## 7. Evaluación → [evaluation-plan.md](evaluation-plan.md)

Cuatro suites (`memory-core`, `leaks`, `actions`, `persona`) más humo y banco; sesiones guionadas generadas y congeladas, con turnos de relleno para que la distancia no cueste horas de GPU; métricas deterministas por testigos y dos jueces binarios validados contra 150 etiquetas; brazos de memoria, límites y formato de acción como líneas base; siete hipótesis registradas; comparación de cuatro modelos; informe generado, nunca editado a mano.

## 8. Mundo → [world/world-bible.md](world/world-bible.md)

Tesmora, una posta de relevo en una marisma salina donde los mensajes viajan como cordeles anudados. Seis personajes, cada uno con una pieza de un misterio sobre un cordel alterado; doce secretos con testigo y condición de revelación; tabla de quién sabe y quién no; confianza inicial; horarios por bloque de marea; reglas, banderas y comprobación de originalidad.

## 9. Plan → [plan/tasks.md](plan/tasks.md) · [plan/README.md](plan/README.md)

74 tareas en ocho hitos: M0 esqueleto andante (un turno atraviesa todos los componentes con el modelo simulado y CI completa), M1 el supuesto más riesgoso (modelo local en 8 GB), M2 cimientos bloqueantes, M3 a M5 una suite medida por hito, M6 comparación y análisis, M7 demo. Cada tarea con sus campos, archivos exactos y un Verify ejecutable; definición de terminado; comprobación de consistencia sin hallazgos críticos ni altos. La estimación supera el apetito en un 27 %; la decisión se toma al cerrar M0 (Q-1).

## 10. Riesgos y deuda

| Fuente | Dónde |
|---|---|
| Pre-mortem y riesgos R-1 a R-6 | [prd.md](prd.md#riesgos-del-pre-mortem) |
| Riesgos aceptados de seguridad AR-1 a AR-6 | [security-baseline.md](security-baseline.md#11-riesgos-aceptados) |
| Deuda técnica TD-1 a TD-11 | [quality-baseline.md](quality-baseline.md#9-registro-de-deuda-técnica) |
| Capacidad frente al apetito | [plan/README.md](plan/README.md#capacidad) |

## 11. Preguntas abiertas → [open-questions.md](open-questions.md)

## 12. Glosario → [prd.md](prd.md#glosario)

Correspondencia entre los términos del glosario y los identificadores del código: [quality-baseline.md](quality-baseline.md#15-nombres).
