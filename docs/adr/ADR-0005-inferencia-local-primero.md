# ADR-0005: Inferencia local primero con modelos abiertos fijados; el modelo alojado es brazo de comparación y motor de la demo

## Estado

Aceptado; el modelo predeterminado queda sujeto a M1 — 2026-11-19. Tras el primer banco (2026-12-20) el predeterminado provisional sigue siendo `qwen3:8b`, mientras T-075 y T-016 siguen abiertas ([Q-15 y Q-16](../open-questions.md))

## Reversibilidad

- **Tipo de puerta:** de un solo sentido en cuanto al presupuesto de diseño (2.250 tokens de prompt, contexto de 4.096, dos llamadas cortas): todo el sistema está dimensionado para una GPU de 8 GB. De dos sentidos en cuanto al proveedor concreto, que es configuración.
- **Costo de revertir:** cambiar a alojado como predeterminado es un cambio de configuración; rediseñar los presupuestos para aprovechar un modelo grande (prompts largos, más memorias, bucles) serían unas 2 semanas y obligaría a volver a medir todo.
- **Disparador de revisión:** que ningún candidato local supere los umbrales de M1.

## Contexto

Presupuesto cercano a cero y una GPU de portátil con 8 GB de VRAM. El proyecto debe demostrar personajes con memoria en hardware de consumo, que es donde un desarrollador independiente de juegos los querría, y aun así ofrecer una demo pública que un revisor abra sin instalar nada. Un modelo local no puede servir una demo pública sin una máquina encendida. Los identificadores y precios de los modelos alojados cambian en semanas: la página de precios de Gemini anuncia redirecciones de modelos para el 1 de diciembre de 2026 ([precios](https://aistudio.google.com/docs/pricing)).

Candidatos locales con etiqueta de herramientas y licencia permisiva, a noviembre de 2026: `qwen3:8b` (5,2 GB, Apache-2.0), `qwen3:4b` (2,5 GB) y las variantes pequeñas de `gemma4` (Apache-2.0); fuentes en [architecture.md](../architecture.md#13-modelos-e-inferencia). Ninguno está medido en este equipo.

## Impulsores de la decisión

- **Imprescindible** — desarrollo y evaluación sin costo por token.
- **Imprescindible** — licencia que permita usar el modelo y publicar resultados sin restricciones.
- **Imprescindible** — salida restringida por esquema en la fase de decisión.
- **Imprescindible** — cambiar de proveedor sin tocar el ciclo de turno.
- **Deseable** — demo pública sin máquina propia encendida.
- **Deseable** — resultados que no caduquen cuando un proveedor retire un modelo.

## Decisión

- El servidor habla con los modelos a través de dos puertos: `llm.Client` y `embed.Embedder`.
- Adaptador predeterminado: Ollama por su API nativa de chat con salida restringida por esquema y transmisión, y su API de embeddings.
- Segundo adaptador: formato de chat compatible con el más extendido, para proveedores alojados y para llama.cpp en modo servidor.
- Tercer adaptador: modelo simulado determinista, para pruebas y CI.
- El modelo de conversación predeterminado lo decide el banco de M1 entre los candidatos; hasta entonces la configuración apunta a `qwen3:8b`.
- Las etiquetas de modelo se fijan por resumen criptográfico en `eval/models.lock.json`; cada archivo de resultados registra modelo, resumen, proveedor y fecha.
- La demo pública usa un modelo alojado de capa gratuita con una clave sin facturación asociada. El modelo alojado es además una fila de la tabla comparativa.

## Consecuencias

### Positivas

- Iterar y evaluar cuesta electricidad, no tokens: se pueden correr suites de miles de turnos sin pensar en la factura.
- Los resultados locales son reproducibles por cualquiera con una GPU equivalente y no dependen de que un proveedor mantenga un modelo.
- El diseño queda dimensionado para el caso difícil; si funciona en 8 GB, funciona en cualquier otro sitio.
- La comparación local frente a alojado sale gratis del mismo puerto.

### Negativas

- Un modelo de 4 a 8 mil millones de parámetros decide peor y escribe peor que uno grande; algunas metas pueden no alcanzarse en local y habrá que publicarlo así.
- Prompts de 2.250 tokens obligan a recuperar muy poco: 8 memorias y 3 entradas de lore.
- La evaluación local es lenta: miles de turnos a varios segundos cada uno son horas.
- Dos adaptadores reales que mantener, cada uno con su dialecto de salida estructurada.

### Riesgos

- El modelo de conversación y el de embeddings no caben juntos en 8 GB → M1 mide el pico de memoria; plan B: embeddings en CPU (la consulta es una frase corta) o el modelo de 4 mil millones.
- El proveedor alojado no admite salida restringida por esquema con el modelo elegido → el adaptador degrada a JSON pedido en el prompt con validación posterior, y esa diferencia se anota en la tabla como brazo F0 para ese modelo.
- Los límites de la capa gratuita cambian o no alcanzan → la demo cae a modo reproducción, que no usa ningún modelo.
- La capa gratuita de un proveedor puede usar las entradas para mejorar sus modelos → el cliente lo avisa y pide no escribir datos personales; no verifiqué las condiciones de ningún proveedor.

### Puntos de sensibilidad

- El tamaño del contexto configurado en local: subirlo de 4.096 consume memoria de vídeo que el modelo necesita.
- La cuantización de la etiqueta predeterminada de cada modelo, que fija a la vez calidad y memoria.

### Puntos de compromiso

- **Costo y reproducibilidad frente a calidad.** Local es gratis y repetible; alojado es mejor.
- **Dimensionar para lo pequeño frente a aprovechar lo grande.** El mismo presupuesto de prompt se usa con el modelo alojado para que la comparación sea justa; eso deja capacidad sin usar en el modelo grande, salvo en el brazo B5.

## Alternativas consideradas

1. **Alojado primero, local como opción.** Rechazada: cada corrida de evaluación costaría o chocaría con límites de tasa, y el proyecto perdería su restricción más interesante.
2. **llama.cpp directamente como predeterminado.** Rechazada como predeterminado: exige que cada revisor descargue y sitúe archivos de pesos; Ollama resuelve la descarga con un comando. Sigue disponible a través del adaptador compatible.
3. **Solo local, sin modelo alojado.** Rechazada: sin demo pública jugable y sin fila de referencia en la tabla.
4. **Un marco de orquestación de modelos.** Rechazada: dos adaptadores sobre HTTP son pocas líneas, y un marco ocultaría los prompts y las respuestas que hay que inspeccionar.

## Notas de implementación

- Debe cumplirse en el código: ningún tipo de proveedor cruza `llm.Client`; el nombre del modelo, la URL y la clave vienen solo de configuración y nunca de una petición; `ChatResult` siempre trae tokens de entrada y salida y los dos tiempos (primer token, total).
- Función de aptitud: una suite de contrato (`internal/llm/llmtest`) que se ejecuta contra los tres adaptadores, con respuestas grabadas para los dos reales, y comprueba: transmisión por fragmentos, salida conforme al esquema, cancelación por contexto en menos de 200 ms, conteo de tokens presente.
