# ADR-0003: Un archivo SQLite por sesión y búsqueda vectorial exacta en proceso

## Estado

Aceptado — 2026-11-19

## Reversibilidad

- **Tipo de puerta:** de un solo sentido para el esquema y el modelo de aislamiento; de dos sentidos para el motor de almacenamiento, porque el SQL usado es estándar.
- **Costo de revertir:** unas 2 semanas para pasar a una base compartida con columna de sesión, más revisar cada consulta para que filtre por sesión.
- **Disparador de revisión:** más de 50.000 vectores en una sesión; recuperación por encima de 30 ms en p95; o necesidad real de consultar entre sesiones en línea.

## Contexto

Cada jugador tiene su propio mundo. Volumen por sesión: seis personajes, unas pocas miles de memorias en la sesión más larga prevista (400 turnos), 80-120 entradas de lore, vectores de 1.024 dimensiones. El autor domina PostgreSQL y pgvector, que además tienen una capa gratuita generosa (1 GB por proyecto, con suspensión forzosa a los cinco minutos de inactividad, según [la página de precios de Neon](https://neon.com/pricing)). Pero el proyecto tiene que arrancar con un comando, sin servicios, y la evaluación necesita copiar, archivar y descartar sesiones enteras con facilidad.

## Impulsores de la decisión

- **Imprescindible** — arranque sin ningún servicio externo.
- **Imprescindible** — una sesión no puede leer datos de otra, y esa garantía no debe depender de recordar un filtro en cada consulta.
- **Imprescindible** — borrar una sesión es una operación atómica y verificable.
- **Deseable** — la recuperación no introduce una fuente propia de error (recuerdo aproximado) en una evaluación de memoria.
- **Deseable** — una sesión de evaluación se archiva como un único archivo.

## Decisión

- Cada sesión es un archivo SQLite propio en `data/sessions/<id>.db`, creado desde migraciones embebidas en el binario. Un único escritor por sesión, serializado por el servidor.
- Una base global `data/app.db` guarda el registro de sesiones, el libro de presupuesto y las trazas.
- El lore vive en `data/world.db`, de solo lectura, construido por un comando a partir de `worlddata/`.
- Los vectores se guardan como BLOB de `float32`. Al abrir una sesión se cargan en memoria los de cada personaje; la búsqueda es coseno exacto sobre todos los candidatos, escrito a mano.
- Controlador SQLite en Go puro.

## Consecuencias

### Positivas

- Aislamiento estructural: no existe consulta capaz de cruzar sesiones, así que no hay fuga entre visitantes por un `WHERE` olvidado.
- El borrado por inactividad es eliminar un archivo; la prueba es que el archivo no existe.
- El arnés archiva una corrida copiando el archivo, y cualquiera puede abrirlo con las herramientas de SQLite para el análisis de fallos.
- Recuerdo de recuperación del 100 % por construcción: si una memoria no aparece, la causa está en la puntuación o en el embedding, no en el índice.
- Cero infraestructura, cero costo.

### Negativas

- No hay consultas entre sesiones en línea; el análisis agregado se hace fuera, sobre las trazas de la base global o recorriendo archivos.
- Se renuncia a mostrar pgvector, que es una palabra clave reconocible.
- Los vectores viven en memoria por sesión abierta: unos 4 KB por memoria con 1.024 dimensiones; 3.000 memorias son unos 12 MB por sesión.
- En un alojamiento con disco efímero las sesiones se pierden al reiniciar la instancia.

### Riesgos

- Muchas sesiones abiertas a la vez agotan memoria o descriptores → tope de sesiones concurrentes en modo público y cierre de las inactivas tras 10 minutos (se reabren bajo demanda).
- El libro de presupuesto se pierde si el disco es efímero y la instancia se reinicia, lo que reiniciaría el contador del día → el tope duro no es este libro sino la clave del proveedor sin facturación asociada; el libro es la segunda línea (ver [security-baseline.md](../security-baseline.md)).
- Corrupción por cierre abrupto → modo WAL y `synchronous=NORMAL`; una sesión corrupta se descarta, no se repara.

### Puntos de sensibilidad

- El tamaño del vector: pasar de 1.024 a 4.096 dimensiones cuadruplica memoria y tiempo de búsqueda.
- La decisión de cargar todos los vectores al abrir fija el techo práctico de memorias por sesión.

### Puntos de compromiso

- **Instalabilidad y aislamiento frente a capacidad de consulta.** Se gana arranque trivial y aislamiento estructural; se pierde SQL sobre el conjunto de sesiones.
- **Exactitud frente a escala.** La búsqueda exacta no escala a millones de vectores, y aquí no hace falta.
- **Señal de portafolio frente a adecuación.** Se elige la herramienta que el problema pide, no la que luce más.

## Alternativas consideradas

1. **PostgreSQL con pgvector** (local en contenedor, alojado en una capa gratuita). Rechazada: exige un servicio para arrancar; el aislamiento pasa a depender de filtrar por sesión en cada consulta; el índice aproximado añade una variable a la evaluación; el arranque en frío de la capa gratuita cae sobre el primer turno de un visitante.
2. **Base vectorial dedicada.** Rechazada: otro servicio, para unos pocos miles de vectores.
3. **Un solo archivo SQLite con columna de sesión.** Rechazada: pierde el aislamiento estructural y el borrado atómico, y concentra a todos los escritores en un archivo.
4. **Todo en memoria, sin persistencia.** Rechazada: la evaluación necesita archivar sesiones y reabrirlas para el análisis de fallos; el contrato de idempotencia necesita un almacén durable dentro de la sesión.
5. **Cloudflare D1.** Rechazada junto con Workers en ADR-0001.

## Notas de implementación

- Debe cumplirse en el código: solo `internal/session` abre archivos de base de datos; las migraciones son archivos SQL numerados y embebidos; ninguna migración renombra en sitio.
- Función de aptitud: prueba que crea dos sesiones, escribe en una y verifica que el archivo de la otra no cambió de tamaño ni de suma de comprobación; prueba de que tras borrar una sesión no queda ningún archivo con su identificador.
