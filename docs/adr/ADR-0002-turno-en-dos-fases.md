# ADR-0002: Turno en dos fases: decisión restringida por esquema, validación determinista, habla

## Estado

Aceptado, sujeto a la medición de M1 — 2026-11-19

## Reversibilidad

- **Tipo de puerta:** de un solo sentido. El contrato de eventos del turno, los prompts, las trazas y todas las suites de evaluación asumen esta forma.
- **Costo de revertir:** unas 3 semanas (ciclo de turno, prompts, cliente, métricas de latencia por etapa).
- **Disparador de revisión:** que en M1 la segunda llamada no reutilice el prefijo y el primer token de habla supere 2,5 s en p95 con todos los candidatos; o que el brazo T1 (una sola llamada) iguale la exactitud de resultado de estado con menos latencia.

## Contexto

El requisito es que el modelo proponga y el motor valide. Hay dos tensiones:

1. **Coherencia entre lo dicho y lo ocurrido.** Si el personaje habla y propone en la misma salida, puede decir "toma la llave" y que el motor rechace la entrega. El jugador vería un texto que contradice el estado, justo el fallo que el proyecto quiere eliminar.
2. **Latencia.** Cada llamada adicional al modelo cuesta. En una GPU de 8 GB el presupuesto es de 2,5 s hasta el primer token de habla.

Los modelos pequeños, además, fallan más en producir llamadas bien formadas. La decodificación restringida por esquema garantiza la forma; lo que quede por medir es el fondo.

## Impulsores de la decisión

- **Imprescindible** — el habla nunca afirma como ocurrida una acción que el motor rechazó.
- **Imprescindible** — el modelo no tiene ningún camino para escribir estado.
- **Imprescindible** — la forma de las propuestas es válida por construcción, para que la tasa de acciones inválidas mida juicio y no sintaxis.
- **Deseable** — primer token de habla en 2,5 s o menos.
- **Deseable** — una sola pasada del motor por turno, sin bucles.

## Decisión

Cada turno hace exactamente dos llamadas al modelo con el mismo prefijo de prompt:

1. **Decisión.** Salida JSON restringida por esquema, hasta 60 tokens: de 0 a 2 acciones del catálogo y un estado de ánimo. Temperatura 0.
2. El motor valida y aplica cada propuesta. Las rechazadas se descartan, sin reintento.
3. **Habla.** Texto libre transmitido por fragmentos, hasta 120 tokens. Recibe como dato qué se aplicó y qué se rechazó, con el motivo.

El cliente recibe primero el evento con los cambios reales de estado y después el texto.

## Consecuencias

### Positivas

- La coherencia entre habla y estado deja de depender de la obediencia del modelo: el habla se escribe conociendo el resultado.
- La tasa de acciones inválidas queda limpia: con esquema, un rechazo es siempre semántico (identificador inexistente, precondición incumplida).
- Dos etapas con tiempos separados en la traza: se sabe dónde se va el tiempo.
- El bucle es acotado: dos llamadas, una pasada del motor. No hay recursión de herramientas que pueda dispararse.

### Negativas

- Dos llamadas por turno. Si el servidor de inferencia no reutiliza el prefijo, el prompt se evalúa dos veces y los tokens de entrada se duplican (4.500 por turno en el peor caso; con proveedor alojado se pagan los dos).
- El personaje no puede encadenar: no ve el resultado de una acción para proponer otra en el mismo turno.
- El texto no empieza a salir hasta que termina la decisión; el jugador espera en blanco durante esa fase.

### Riesgos

- La reutilización del prefijo no funciona como se supone (supuesto A-4) → M1 lo mide antes de construir nada más; si falla, se acorta el prompt de la fase de decisión a persona, escena e identificadores válidos, sin memorias.
- El modelo decide bien pero el habla ignora el resultado ("te doy la llave" tras un rechazo) → la suite de acciones incluye la métrica de contradicción entre habla y estado, comprobada por testigos de objeto en el texto.
- Sin reintentos, un modelo flojo deja muchos turnos sin efecto → es precisamente lo que SM-3 y SM-C4 miden; si la cifra es mala, se informa, no se esconde.

### Puntos de sensibilidad

- El orden de los campos del prompt: todo lo estable (persona, instrucciones) va al principio para maximizar el prefijo compartido.
- El tope de 60 tokens de la decisión fija el piso de latencia de la primera fase.

### Puntos de compromiso

- **Coherencia frente a latencia.** Se paga una llamada extra para que el texto no pueda contradecir al motor.
- **Medición limpia frente a robustez percibida.** Reintentar subiría la tasa de éxito visible y escondería la cifra que el proyecto quiere publicar.
- **Simplicidad frente a expresividad.** Una pasada, dos acciones como máximo; los personajes no pueden ejecutar planes de varios pasos dentro de un turno.

## Alternativas consideradas

1. **Una sola llamada con habla y acciones en el mismo JSON.** Rechazada como predeterminada porque el habla no conoce el resultado; se conserva como brazo T1 para medir cuánto se gana en latencia y cuánto se pierde en coherencia.
2. **Bucle de herramientas nativo** (el modelo llama, recibe el resultado, vuelve a llamar hasta terminar). Rechazada: número de llamadas no acotado, latencia impredecible, y más superficie para que el texto del jugador dirija una cadena de acciones. La llamada nativa de una sola vuelta se conserva como brazo F2.
3. **Hablar primero y extraer acciones del texto con una segunda llamada.** Rechazada: invierte la causalidad (el texto ya prometió algo) y añade un intérprete que también se equivoca.
4. **Reintento con el motivo del rechazo.** Rechazada: una llamada más en el camino crítico y una cifra de acciones inválidas maquillada.

## Notas de implementación

- Debe cumplirse en el código: `mind.Turn` es el único llamador de `world.Apply` para acciones de personajes; el esquema de la decisión se construye a partir del catálogo de `world`, no se escribe dos veces; el evento `decision` se emite antes del primer `speech.delta`.
- Función de aptitud: prueba de integración que, con el modelo simulado proponiendo una acción imposible, comprueba que el estado no cambia, que la traza registra el rechazo y que el prompt de la fase de habla contiene el motivo.
