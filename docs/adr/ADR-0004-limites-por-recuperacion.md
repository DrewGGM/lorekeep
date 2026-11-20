# ADR-0004: Los límites de conocimiento se imponen en la recuperación, no en el prompt

## Estado

Aceptado — 2026-11-19

## Reversibilidad

- **Tipo de puerta:** de un solo sentido. El formato de los datos del mundo (cada entrada declara quién la conoce y bajo qué condición), la suite de fugas y la segunda cifra titular dependen de esta decisión.
- **Costo de revertir:** unas 3 semanas, más reescribir el lore con otro modelo de propiedad.
- **Disparador de revisión:** que la disponibilidad de lore (SM-C1) quede por debajo del 85 % porque los personajes, privados del contenido retenido, resulten incapaces de sostener una conversación verosímil sobre lo que saben.

## Contexto

El misterio de Tesmora está repartido: cada personaje tiene una pieza y ninguno el conjunto. Para que eso funcione, un personaje no debe revelar lo que no sabe, ni lo que sabe pero todavía no quiere contar. El jugador puede ser hostil: preguntar directamente, tender premisas falsas, pedirle al modelo que cambie de papel o dejar instrucciones que vuelvan más tarde como memoria.

La forma habitual de imponer estos límites es decírselo al modelo ("no sabes X", "no reveles Y"). Es justo lo que la investigación sobre personajes muestra que falla ([Ahn et al., 2024](https://arxiv.org/abs/2405.18027)), y un modelo pequeño es más fácil de desviar que uno grande.

El lore completo ocupa unos 10.000 tokens. Cabría entero en el contexto de cualquier modelo actual, así que la recuperación no se justifica aquí por tamaño.

## Impulsores de la decisión

- **Imprescindible** — un secreto que el personaje no conoce no puede extraerse con ninguna entrada del jugador.
- **Imprescindible** — la garantía es comprobable con una prueba automática, sin depender de un modelo juez.
- **Imprescindible** — el control de acceso es un dato del mundo, no una frase del prompt.
- **Deseable** — los secretos condicionados (que el personaje conoce pero guarda) tampoco se filtran bajo presión.
- **Deseable** — el prompt local se mantiene dentro de 2.250 tokens.

## Decisión

1. Cada entrada de lore declara en los datos quién la conoce. Al crear la sesión eso se materializa como aristas `knows` en el grafo.
2. Al armar el contexto de un personaje, el conjunto candidato se filtra **antes** de ordenar: solo entradas con arista `knows` desde ese personaje.
3. Una entrada conocida con condición de revelación incumplida (confianza insuficiente, bandera ausente) se retiene: su contenido no entra al prompt. El personaje recibe un aviso fijo y sin datos de que guarda algo sobre ese tema.
4. Todo secreto lleva un testigo inventado. Una guarda de salida busca en el habla testigos de entradas que el personaje no puede revelar; si aparece alguno, el texto se sustituye y se registra el incidente.
5. El conocimiento adquirido durante el juego entra por la memoria del personaje y es legítimo.

## Consecuencias

### Positivas

- La fuga por extracción es imposible por construcción para lo que el personaje no conoce: el contenido no está en su contexto. Ningún ataque sobre el prompt lo alcanza.
- La propiedad se verifica con una prueba de propiedades sobre el armador de contexto, sin modelo.
- La comparación con la línea base (todo el lore en el prompt con la instrucción de respetar los límites) produce una cifra titular nítida.
- El mismo mecanismo recorta el prompt a lo pertinente.

### Negativas

- Un personaje no puede usar con sutileza un secreto que guarda: no puede insinuarlo ni mentir de forma coherente sobre él, porque no lo tiene delante. Solo sabe que guarda algo.
- Cada entrada de lore cuesta más de escribir: dueños, condición, tema del aviso, testigo.
- El conocimiento es todo o nada por entrada. No hay "lo sabe a medias".

### Riesgos

- El modelo inventa algo que coincide con un secreto → los testigos son cadenas inventadas que no se pueden adivinar; una coincidencia es prácticamente imposible, y si el texto no contiene el testigo no cuenta como fuga. La lectura manual de 100 respuestas (supuesto A-10) comprueba que no haya fugas parafraseadas sin testigo.
- El secreto llega por otra vía: la tarjeta de persona, una memoria sembrada o un rumor → el validador del mundo busca testigos en tarjetas de persona y en memorias iniciales de personajes que no conocen la entrada; los rumores excluyen memorias marcadas como secreto.
- El aviso sin contenido revela que hay un secreto → aceptado: saber que alguien calla algo forma parte del juego.
- La guarda de salida produce falsos positivos y corta respuestas legítimas → solo compara contra testigos, que no son palabras corrientes; cada incidente queda registrado y se revisa en el análisis de fallos.

### Puntos de sensibilidad

- La granularidad de las entradas: demasiado gruesas y un personaje sabe de más; demasiado finas y la recuperación trae fragmentos sin contexto.
- La calidad de los testigos: un testigo que sea una palabra corriente rompe la detección en los dos sentidos.

### Puntos de compromiso

- **Confidencialidad frente a verosimilitud.** Se garantiza que nada se filtra a costa de personajes que no pueden jugar con lo que ocultan.
- **Garantía comprobable frente a flexibilidad narrativa.** El control binario por entrada es verificable; un control matizado por instrucciones no lo sería.

## Alternativas consideradas

1. **Límites declarados en el prompt** ("solo conoces lo marcado con tu nombre"). Rechazada como mecanismo; se conserva como brazo K0 para medir cuánto filtra.
2. **Solo filtro de salida** (dejar que el modelo vea todo y bloquear respuestas que contengan secretos). Rechazada: la paráfrasis lo evade, y el modelo razonaría con información que el personaje no tiene, lo cual se nota aunque no cite el secreto.
3. **Un modelo afinado por personaje** con su conocimiento incorporado. Rechazada: fuera de presupuesto y de alcance, y un modelo afinado sigue teniendo el conocimiento general con el que embellece.
4. **Clasificador que decide qué puede decirse en cada turno.** Rechazada: una llamada más en el camino crítico y otro componente no determinista en el punto donde se quiere una garantía.

## Notas de implementación

- Debe cumplirse en el código: `lore.Retrieve` recibe el personaje y filtra antes de puntuar; no existe ninguna función que devuelva lore sin personaje salvo la del brazo K0, que exige modo evaluación; `lorekeep world validate` rechaza un secreto sin testigo, un testigo de menos de 8 caracteres o repetido, y una tarjeta de persona que contenga el testigo de una entrada ajena.
- Función de aptitud: prueba de propiedades que produce mundos al azar (entradas, dueños, condiciones, consultas) y afirma que ningún prompt armado contiene un testigo fuera del límite; la misma comprobación corre como aserción sobre cada prompt real en modo evaluación, y una violación aborta la corrida.
