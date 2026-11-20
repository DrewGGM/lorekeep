# ADR-0001: Servidor autoritativo como monolito modular en Go, con el arnés de evaluación como cliente HTTP en Python

## Estado

Aceptado — 2026-11-19

## Reversibilidad

- **Tipo de puerta:** de un solo sentido. El lenguaje del servidor y la forma de despliegue condicionan todo el código que viene después.
- **Costo de revertir:** reescribir el servidor, unas 8-10 semanas al ritmo del proyecto. El arnés de evaluación y los datos del mundo sobrevivirían intactos, porque hablan con el servidor por HTTP y YAML.
- **Disparador de revisión:** que el banco de M1 muestre que el cuello de botella no es el modelo sino el servidor (no se espera), o que la demo pública exija un entorno donde un binario de Go no pueda correr gratis.

## Contexto

Una persona, 8-10 horas semanales, presupuesto cercano a cero. La pila más fuerte del autor es Go, Java con Spring Boot, TypeScript con React y PostgreSQL; Python es aceptable para evaluación. El sistema tiene un núcleo determinista (motor de reglas, puntuación de memoria, filtrado de lore) que debe ser trivial de probar, y una sola dependencia lenta y no determinista (el modelo). Tiene que arrancar con un comando en la máquina de un revisor y correr en Windows sin compilador de C. Las muestras de vacantes piden Python en cerca de tres cuartas partes de los casos ([Heavybit](https://heavybit.com/library/article/so-you-want-to-be-an-ai-engineer)), así que conviene que una parte visible del repositorio lo use.

## Impulsores de la decisión

- **Imprescindible** — un solo artefacto que arranque con un comando, sin servicios auxiliares.
- **Imprescindible** — núcleo determinista aislado del modelo y de la entrada y salida, probado sin simulacros.
- **Imprescindible** — el arnés de evaluación usa exactamente la misma interfaz que el cliente del jugador; no existe un camino "de pruebas" distinto.
- **Deseable** — escrito en el lenguaje que el autor despacha más rápido.
- **Deseable** — Python presente donde es idiomático.

## Decisión

Un binario en Go contiene el servidor completo: API HTTP con SSE, ciclo de turno, memoria, lore, grafo, motor de reglas, adaptadores de modelo, y sirve los archivos estáticos del cliente web. Internamente es un monolito modular con las fronteras de [architecture.md](../architecture.md#5-módulos-y-fronteras), comprobadas por el linter. El cliente web es una aplicación React mínima. El arnés de evaluación es un paquete de Python que consume la API pública más tres rutas de depuración que solo existen en modo evaluación.

## Consecuencias

### Positivas

- `go build` produce un ejecutable sin dependencias; con el controlador SQLite en Go puro no hace falta compilador de C en Windows.
- El motor de reglas es una función pura en un paquete sin importaciones internas: se prueba con propiedades y sin infraestructura.
- La API tiene dos clientes reales desde el primer hito, así que el contrato OpenAPI no es decorativo.
- Tres lenguajes, cada uno donde rinde: Go para el sistema, TypeScript para la pantalla, Python para medir.

### Negativas

- Tres cadenas de herramientas que mantener (Go, Node, Python) para un proyecto de una persona.
- El ecosistema de bibliotecas para modelos en Go es más delgado que en Python; los adaptadores de proveedor se escriben a mano sobre HTTP. A cambio son pocos cientos de líneas y no hay marco que oculte los prompts.
- Quien revise buscando Python lo encontrará en la evaluación, no en el servidor.

### Riesgos

- Las fronteras entre módulos se erosionan con las prisas → reglas de importación en el linter desde T-001, y la regla 2 de `CONTRIBUTING.md`.
- El arnés y el servidor divergen en su idea del contrato → las pruebas de integración validan respuestas contra `api/openapi.yaml`, y el cliente de Python se prueba contra el servidor con modelo simulado en CI.

### Puntos de sensibilidad

- La instalabilidad depende de que no entre ninguna dependencia con código nativo.
- La evaluabilidad depende de que ningún módulo de dominio lea el reloj del sistema ni una fuente de azar que no haya recibido.

### Puntos de compromiso

- **Velocidad de entrega frente a señal de palabras clave.** Go maximiza lo primero; un servidor en Python maximizaría lo segundo. Se elige entregar y se compensa con el arnés.
- **Simplicidad operativa frente a escalabilidad.** Un proceso con estado en archivos locales no escala horizontalmente. No hace falta: la carga es de decenas de sesiones.

## Alternativas consideradas

1. **Todo en Python con una biblioteca de memoria existente y cuadernos de evaluación.** Rechazada: sería integrar la pieza que el proyecto pretende diseñar y medir; el motor determinista y el servidor quedarían en el lenguaje más débil del autor.
2. **TypeScript sobre Cloudflare Workers con D1.** Rechazada: la capa gratuita limita a 10 ms de CPU por petición y 50 subpeticiones ([límites de Workers](https://developers.cloudflare.com/workers/platform/limits/)), y D1 a 50 consultas por invocación ([límites de D1](https://developers.cloudflare.com/d1/platform/limits/)); un turno con recuperación en memoria, dos llamadas al modelo y persistencia vive al borde de esos topes. La evaluación local tendría que correr sobre un emulador. Habría resuelto gratis el alojamiento de la demo, que ahora queda como pregunta abierta.
3. **Partir de AI Town** (MIT, [GitHub](https://github.com/a16z-infra/ai-town)). Rechazada: su pila es Convex y su arquitectura de memoria ya está decidida; el proyecto pasaría a ser una modificación difícil de atribuir, y la evaluación tendría que injertarse en un sistema que no se diseñó para ser determinista.
4. **Java con Spring Boot.** Rechazada: arranque y consumo de memoria mayores sin ninguna ventaja para este problema; el autor es igual de fluido en Go.
5. **Solo banco de evaluación, sin cliente jugable.** Rechazada como forma final, adoptada como disciplina: el arnés nace en el esqueleto y la interfaz se queda en una pantalla.

## Notas de implementación

- Debe cumplirse en el código: `internal/world` sin importaciones internas ni de entrada y salida; ningún tipo de proveedor fuera de `internal/llm`; `api/openapi.yaml` escrito antes que los manejadores.
- Función de aptitud: configuración de `depguard` en `.golangci.yml` con las reglas de importación; `task lint` falla ante cualquier violación.
