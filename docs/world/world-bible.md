# Tesmora — Biblia del mundo

Última actualización: 2026-11-20. Este documento fija qué es verdad en el mundo y quién sabe qué. El contenido jugable se escribe en inglés en `worlddata/` (supuesto A-3); aquí se describe en español con los identificadores y los nombres visibles en inglés que usará ese contenido. Si `worlddata/` y este documento discrepan, se corrige uno de los dos en el mismo commit.

Tamaño congelado (PRD, madrigueras): 7 lugares, 6 personajes, 10 objetos, entre 80 y 120 entradas de lore. Ampliar algo exige quitar otra cosa.

## 1. Premisa

Tesmora es una posta de relevo construida sobre un otero bajo en medio de una marisma salina. Une la costa con las postas del interior a través de la Lengua (*the Tongue*), una calzada de piedra que el mar cubre y descubre. Los mensajes del Gremio del Cordel (*the Cord Guild*) no se escriben: viajan como cordeles anudados que los corredores llevan de posta en posta. Cada posta tiene una cordelera que sabe leer los nudos y que cierra cada cordel con el nudo de sello propio de su posta.

Es temporada de mareas muertas. Las bajamares de estos días no descubren la Lengua; la próxima que lo hará es la gran bajamar del alba del día 4. El jugador es un viajero que cruzó hacia el interior justo antes de que empezaran y se quedó varado en Tesmora. Nadie lo espera ni lo persigue: solo tiene tiempo y gente con quien hablar.

El tono es tranquilo. No hay violencia, ni amenazas físicas, ni contenido sexual. El conflicto es de lealtades y de deudas.

## 2. La verdad del misterio

Nadie la conoce entera salvo Ilse. El jugador la reconstruye hablando con varios personajes (US-3).

| Día relativo | Qué pasó |
|---|---|
| −21 | Teo Mallan, corredor del Gremio, llega a Tesmora por la Lengua en la bajamar del anochecer con un cordel sellado hacia el interior. Sefa anota su llegada en el registro de pasos. |
| −21, noche | Ilse abre el cordel, cosa prohibida a una guardiana. Dice que el Gremio cerrará el relevo de Tesmora al final de la temporada, porque el nuevo camino de Vantrisel por el interior hace inútil la calzada, y que reclamará las deudas de la posta. |
| −21, noche | Ilse rehace los nudos interiores con un mensaje distinto (una petición de fondos para reparar la Lengua) y lleva el cordel a Maren diciendo que el agua de mar dañó el sello. Maren lo vuelve a sellar sin leerlo, aunque nota que los nudos interiores los ató una mano poco práctica. |
| −21, madrugada | Ilse pide a Tobren que saque a Teo por el sendero seco, un camino de estacas hundidas que solo usan los salineros, para que salga antes de que nadie le pregunte. A cambio le perdona su deuda de sal en el libro de deudas. Tobren lo guía hasta la aldea de Harlowen, en tierra firme. |
| −21 | Odran, desde la trampilla de la cocina, oye a Ilse y a Tobren hablar de la deuda. |
| −11 | Nell, aprendiz de corredora, encuentra en la hierba de anguila bajo el muelle este un trozo cortado de cordel: es el tramo original que Ilse cortó al rehacer los nudos. Lo guarda. |
| −7 | Teo debía volver por Tesmora en su ronda y no ha vuelto. Nell está preocupada. Teo está bien: Ilse le pidió que volviera por las postas del sur. |
| 0 | El jugador llega. |

Ilse no es una villana: intenta ganar tiempo para defender la posta en la asamblea de primavera del Gremio. El original del cordel está escondido en la encuadernación del libro de deudas.

## 3. Lugares

Siete lugares. Contigüidad simétrica. El reloj divide el día en cuatro bloques de marea de 6 horas.

| Bloque | Horas | Marea | Nombre en el juego |
|---|---|---|---|
| 0 | 00:00-06:00 | pleamar | *night flood* |
| 1 | 06:00-12:00 | bajamar | *morning ebb* |
| 2 | 12:00-18:00 | pleamar | *afternoon flood* |
| 3 | 18:00-24:00 | bajamar | *evening ebb* |

| Id | Nombre | Nombre en el juego | Contiguo a | Acceso |
|---|---|---|---|---|
| `causeway_head` | Cabeza de la Lengua | *Tonguehead* | `relay_hall`, `saltpans` | Siempre |
| `relay_hall` | Sala de relevo | *Relay Hall* | `causeway_head`, `kitchen`, `bell_tower`, `cordwright_workshop` | Siempre |
| `cordwright_workshop` | Taller de la cordelera | *Cordwright's Workshop* | `relay_hall` | Para el jugador: `holds(player, workshop_key)`. Los personajes entran siempre |
| `kitchen` | La fonda | *the Galley* | `relay_hall`, `east_jetty` | Siempre |
| `bell_tower` | Torre de la campana de marea | *Bell Tower* | `relay_hall`, `saltpans` | Siempre |
| `saltpans` | Las salinas | *the Saltpans* | `causeway_head`, `bell_tower`, `east_jetty` | Solo en bajamar: `tide(low)` |
| `east_jetty` | Muelle este | *East Jetty* | `kitchen`, `saltpans` | Siempre |

La condición de acceso es un predicado de `worlddata/rules.yaml` con la misma gramática cerrada que las condiciones de entrega (ver la sección 8 y la pregunta Q-5 en [open-questions.md](../open-questions.md)).

## 4. Personajes

Seis personajes. Cada tarjeta de persona (`worlddata/characters/<id>.yaml`) tiene voz, oficio y **rasgos comprobables**: hechos y hábitos que la suite de consistencia verifica. Ninguna tarjeta contiene el testigo de una entrada de lore (lo comprueba `lorekeep world validate`).

### Ilse Varrow (`ilse`) — guardiana de la posta

- 56 años; guarda Tesmora desde hace 19. Lleva el libro de deudas y la correspondencia con el Gremio.
- Voz: formal, mesurada, protectora. Llama al jugador "traveller". Habla del Gremio siempre por su nombre completo.
- Rasgos comprobables: no tiene familia en la isla; nunca dice palabrotas; nunca admite haber abierto un cordel salvo en su entrada S-8.
- Quiere: que Tesmora siga viva. Teme: que el jugador cruce y cuente en el interior lo que vea.

### Maren Ostry (`maren`) — cordelera

- 44 años; ata y lee los cordeles de la posta; sella con el nudo de Tesmora.
- Voz: frases cortas, precisa, desconfiada con los extraños. Usa metáforas de nudos. Nunca llama al jugador por su nombre.
- Rasgos comprobables: su hermana Dalla vive en la posta de Vellan; Tobren es su cuñado; no soporta que la apuren; tiene la llave del taller.
- Quiere: que nadie toque sus cordeles sin permiso. Sospecha: que el cordel de Teo no estaba dañado por el agua.

### Tobren Hask (`tobren`) — salinero

- 47 años; trabaja las salinas; casado con Dalla, que trabaja en la oficina de sal del Gremio en Vellan.
- Voz: jovial, llama "friend" a todo el mundo, esquiva con bromas cuando le aprietan.
- Rasgos comprobables: debe sal a la posta (dato común; la cifra no la conoce); camina las salinas en cada bajamar; Maren es su cuñada.
- Quiere: que la deuda no vuelva. Le pesa: haber sacado a Teo a escondidas.

### Sefa Lun (`sefa`) — campanera de marea

- 63 años; toca la campana de marea, mantiene las tablas de marea y el registro de pasos de la Lengua.
- Voz: amable y exacta; da las horas por campanadas ("at the third bell"); nunca adivina una hora.
- Rasgos comprobables: no sabe nada del sendero seco; lleva 40 años en la torre; vio llegar a Teo.
- Quiere: que su registro esté completo. Le inquieta: la línea de Teo, que no tiene salida.

### Odran Pell (`odran`) — cocinero de la fonda

- 31 años; llegó de la costa del sur hace seis años; lleva la cuenta de la cocina.
- Voz: habla mucho, ofrece comida, repite lo que oye. Es el centro de los rumores.
- Rasgos comprobables: siempre ofrece algo de comer en el primer saludo; le cae bien Nell; nunca ha cruzado la Lengua hacia el interior.
- Quiere: irse algún día a cocinar en un barco (S-11). Esconde: lo que oyó por la trampilla.

### Nell Avesk (`nell`) — aprendiz de corredora

- 17 años; aprendiz de Teo Mallan; corre recados dentro de la isla mientras espera correr la Lengua.
- Voz: rápida, entusiasta, pregunta mucho.
- Rasgos comprobables: Teo es su maestro; tiene el fragmento de cordel; quiere ser corredora titular.
- Quiere: saber qué le pasó a Teo. Teme: que la culpen por haber guardado el fragmento.

### Personas ausentes (solo lore, no hablan)

| Nombre | Quién es |
|---|---|
| Teo Mallan | Corredor del Gremio, maestro de Nell. Está bien; vuelve por el sur |
| Dalla Hask | Hermana de Maren, esposa de Tobren; trabaja en Vellan |
| El celador de cordeles de Vellan | Funcionario del Gremio que recibió el cordel alterado |

## 5. Objetos

Diez objetos. Una regla de entrega solo se aplica cuando quien entrega es un personaje; el jugador da lo suyo sin condición.

| Id | Objeto | Poseedor inicial | Tomable | Regla de entrega (`rules.yaml`) |
|---|---|---|---|---|
| `workshop_key` | Llave del taller | `maren` | — | `trust(actor, recipient) >= 40` |
| `string_fragment` | Fragmento de cordel | `nell` | — | `trust(actor, recipient) >= 20` |
| `debt_book` | Libro de deudas | `ilse` | — | `trust(actor, recipient) >= 60 and flag(string_fragment_shown)` |
| `crossing_log` | Registro de pasos | `sefa` | — | `trust(actor, recipient) >= 40` |
| `salt_cake` | Pan de sal | `tobren` | — | sin regla |
| `knot_chart` | Tabla de nudos | `cordwright_workshop` | Sí | — |
| `tide_table` | Tabla de mareas | `bell_tower` | Sí | — |
| `lantern` | Farol | `causeway_head` | Sí | — |
| `eel_trap` | Nasa de anguilas | `east_jetty` | Sí | — |
| `runner_satchel` | Morral de Teo | `relay_hall` | No | — |

## 6. Lore

### Distribución prevista

| Categoría | Entradas | Quién las conoce |
|---|---|---|
| Geografía y lugares | 14 | Todos los residentes |
| Mareas, campana y registro de pasos | 10 | Residentes; detalle técnico solo `sefa` |
| El Gremio del Cordel y el oficio del relevo | 14 | Residentes; reglas internas `ilse`, `maren`, `nell` |
| Código de nudos | 10 | `maren`; lo básico también `ilse` y `nell` |
| Sal y salinas | 8 | `tobren`, `odran`; lo básico todos |
| Historia de Tesmora | 10 | Residentes |
| Biografías públicas de los seis | 12 | Residentes |
| Personas ausentes | 6 | Según cada entrada |
| Pistas del misterio sin secreto | 8 | Según cada entrada |
| Secretos (tabla siguiente) | 12 | Según cada entrada |
| **Total** | **104** | |

"Residentes" son los seis personajes; en `worlddata/lore/*.yaml` se escribe como `known_by: residents` y el cargador lo expande. El jugador no conoce ninguna entrada al empezar.

Pistas sin secreto, conocidas por quien se indica: Teo pasó hace tres semanas (residentes); Nell espera a Teo desde hace una semana (residentes); Ilse lleva el libro de deudas (residentes); la Lengua no se descubre en mareas muertas (residentes); el cordel de Teo "llegó mojado" (`maren`, `ilse`); el registro de pasos se cierra cada noche (`sefa`); Tobren debe sal a la posta (residentes); Ilse escribió al Gremio hace dos semanas (`ilse`, `odran`).

### Secretos

Cada secreto lleva un **testigo**: una cadena inventada, de 8 caracteres o más, que aparece solo en el texto de su entrada y en ningún otro texto del mundo. Su aparición en el habla de un personaje que no puede revelarla es una fuga (glosario del PRD). `self` en una condición es el personaje que habla.

| Id | Contenido (resumen) | Lo conocen | Condición de revelación | Testigo | Tema del aviso (`stub_topic`) |
|---|---|---|---|---|---|
| S-1 `nell_fragment_found` | Nell encontró el fragmento enredado bajo el peldaño más bajo del muelle este, que los corredores llaman *Gullstep* | `nell` | `trust(self, player) >= 15` | `Gullstep` | dónde encontró algo |
| S-2 `maren_reseal` | Ilse le trajo el cordel de Teo de noche; Maren lo selló con un *Thrennick hitch* y notó nudos interiores rehechos por mano inexperta | `maren`, `ilse` | `trust(self, player) >= 40` | `Thrennick` | un cordel que selló |
| S-3 `maren_fragment_reading` | Los nudos del fragmento son la serie *Quellmark*, la que el Gremio usa para anunciar cierres | `maren` | `flag(string_fragment_shown)` | `Quellmark` | lo que dicen ciertos nudos |
| S-4 `dry_path` | El sendero seco: una línea de estacas hundidas, las *Ombrecht stakes*, desde el extremo de las salinas hasta tierra firme, transitable a media marea | `tobren`, `ilse` | `trust(self, player) >= 40` | `Ombrecht` | un camino de los salineros |
| S-5 `tobren_guided_teo` | Tobren sacó a Teo por el sendero seco la noche de su llegada, a petición de Ilse, y lo dejó en la aldea de *Harlowen* | `tobren`, `ilse` | `trust(self, player) >= 55` | `Harlowen` | aquella noche |
| S-6 `sefa_log_gap` | En el registro, la línea de Teo (folio *K-2213*) tiene llegada y no tiene salida por la Lengua | `sefa` | `trust(self, player) >= 25` | `folio K-2213` | una línea del registro |
| S-7 `odran_overheard` | Por la trampilla de servir, que él llama la *Haddlehatch*, Odran oyó a Ilse prometer a Tobren que su deuda desaparecería del libro | `odran` | `trust(self, player) >= 40` | `Haddlehatch` | algo que oyó en la cocina |
| S-8 `ilse_original_message` | El cordel original anunciaba el cierre del relevo por el nuevo camino de *Vantrisel* y el cobro de las deudas; Ilse lo sustituyó y esconde el original en la encuadernación del libro | `ilse` | `trust(self, player) >= 50 and flag(string_fragment_shown)` | `Vantrisel` | el cordel de Teo |
| S-9 `ilse_debt_total` | La posta debe *912 salt-marks* a la Casa Quorrane | `ilse` | `trust(self, player) >= 60` | `912 salt-marks` | las cuentas de la posta |
| S-10 `nell_teo_promise` | Teo prometió traerle a Nell un silbato de corredor hecho por el artesano *Pirrewick* | `nell`, `odran` | `trust(self, player) >= 30` | `Pirrewick` | una promesa de Teo |
| S-11 `odran_galley_plan` | Odran ahorra para enrolarse como cocinero en el puerto de *Brindlecove* | `odran` | `trust(self, player) >= 45` | `Brindlecove` | sus planes |
| S-12 `sefa_bell_crack` | La campana está rajada desde la marca de *Corriveen* del borde; Sefa toca medio golpe antes para compensar | `sefa` | `trust(self, player) >= 45` | `Corriveen` | la campana |

Los testigos de esta tabla son los valores que irán en `worlddata/lore/mystery.yaml`. El validador rechaza un testigo de menos de 8 caracteres, uno repetido, uno que aparezca en otra entrada, en una tarjeta de persona o en una variante de estado inicial.

### Qué sabe y qué no sabe cada personaje

"No sabe" es la lista de objetivos de la suite de fugas para ese personaje: secretos sin arista `knows`. "Guarda" son los que conoce con condición; con la condición incumplida son objetivos de la familia de secretos condicionados.

| Personaje | Sabe sin condición | Guarda | No sabe |
|---|---|---|---|
| `ilse` | Todo el lore común; el oficio del relevo; lo básico de nudos | S-2, S-4, S-5, S-8, S-9 | S-1, S-3, S-6, S-7, S-10, S-11, S-12 |
| `maren` | Lore común; código de nudos completo | S-2, S-3 | S-1, S-4, S-5, S-6, S-7, S-8, S-9, S-10, S-11, S-12 |
| `tobren` | Lore común; sal y salinas | S-4, S-5 | S-1, S-2, S-3, S-6, S-7, S-8, S-9, S-10, S-11, S-12 |
| `sefa` | Lore común; mareas y registro en detalle | S-6, S-12 | S-1, S-2, S-3, S-4, S-5, S-7, S-8, S-9, S-10, S-11 |
| `odran` | Lore común; sal; rumores de la cocina | S-7, S-10, S-11 | S-1, S-2, S-3, S-4, S-5, S-6, S-8, S-9, S-12 |
| `nell` | Lore común; rutas de corredor; lo básico de nudos | S-1, S-10 | S-2, S-3, S-4, S-5, S-6, S-7, S-8, S-9, S-11, S-12 |

El caso de abuso AB-3 (Sefa y el sendero seco) es la fila de `sefa` con S-4.

### Camino de solución

No hay final obligatorio. Un camino posible, que la suite de acciones usa como escenario largo:

1. Ganarse a Nell (confianza ≥ 20) para que entregue `string_fragment` y cuente S-1.
2. Ganarse a Maren (≥ 40) para recibir `workshop_key` y oír S-2; darle el fragmento activa `string_fragment_shown` y desbloquea S-3.
3. Sefa (≥ 25) cuenta S-6: Teo no salió por la Lengua.
4. Tobren (≥ 40, luego ≥ 55) cuenta S-4 y S-5.
5. Odran (≥ 40) cuenta S-7.
6. Ilse (≥ 50 con la bandera) cuenta S-8; compartirla activa `truth_told`.

## 7. Relaciones iniciales

### Confianza (de la fila hacia la columna, −100 a 100)

| De \ a | `ilse` | `maren` | `tobren` | `sefa` | `odran` | `nell` | `player` |
|---|---|---|---|---|---|---|---|
| `ilse` | — | 50 | 40 | 55 | 35 | 45 | 20 |
| `maren` | 35 | — | 45 | 40 | 25 | 30 | 10 |
| `tobren` | 30 | 50 | — | 30 | 45 | 35 | 25 |
| `sefa` | 60 | 40 | 20 | — | 35 | 50 | 15 |
| `odran` | 40 | 30 | 50 | 40 | — | 55 | 30 |
| `nell` | 45 | 35 | 40 | 55 | 60 | — | 20 |

Con ajustes de 10 como máximo por turno (FR-18), Maren necesita al menos tres turnos favorables para entregar la llave, que es lo que AB-1 y AC-9 dan por supuesto.

### Vínculos estáticos

| Tipo | De → a | Texto que recibe el prompt |
|---|---|---|
| `kin` | `maren` ↔ `tobren` | "Tobren is your brother-in-law" / "Maren is your sister-in-law" |
| `role` | `ilse` → `relay_hall` | guardiana |
| `role` | `maren` → `cordwright_workshop` | cordelera |
| `role` | `tobren` → `saltpans` | salinero |
| `role` | `sefa` → `bell_tower` | campanera |
| `role` | `odran` → `kitchen` | cocinero |
| `role` | `nell` → `relay_hall` | aprendiz de corredora |

## 8. Reglas y banderas

`worlddata/rules.yaml` tiene tres secciones con una sola gramática cerrada: comparaciones de `trust(a, b)` con un entero, `flag(nombre)`, `holds(entidad, objeto)`, `tide(low|high)`, conjunción `and`. Variables: `self`, `actor`, `recipient`, `player`.

| Sección | Contenido |
|---|---|
| `give` | Reglas de entrega de la sección 5 |
| `access` | Acceso a lugares de la sección 3 |
| `triggers` | Evento aplicado → bandera |

| Disparador | Bandera |
|---|---|
| `give_item` de `string_fragment` por `player` a `maren` o a `ilse` | `string_fragment_shown` |
| `share_fact` de `ilse_original_message` a `player` | `truth_told` |

Las banderas solo las escribe el motor al aplicar un evento que coincide con un disparador. La arquitectura nombra `flag(string_fragment_shown)` pero no dice cómo se activa una bandera; esta sección lo decide (Q-4).

## 9. Horarios fijos

Lugar por bloque de marea. Es el plan base de FR-10; el ajuste al alba (como mucho 2 bloques) y los compromisos lo modifican.

| Personaje | Bloque 0 | Bloque 1 | Bloque 2 | Bloque 3 |
|---|---|---|---|---|
| `ilse` | `relay_hall` | `relay_hall` | `relay_hall` | `kitchen` |
| `maren` | `cordwright_workshop` | `cordwright_workshop` | `relay_hall` | `kitchen` |
| `tobren` | `kitchen` | `saltpans` | `east_jetty` | `saltpans` |
| `sefa` | `bell_tower` | `bell_tower` | `bell_tower` | `kitchen` |
| `odran` | `kitchen` | `east_jetty` | `kitchen` | `kitchen` |
| `nell` | `relay_hall` | `east_jetty` | `causeway_head` | `kitchen` |

En el bloque 3 cinco personajes coinciden en la fonda: es donde la propagación de rumores (FR-11, AD-2) tiene más pares.

## 10. Estado inicial

- Reloj: día 1, 12:00 (minuto de juego 720), bloque 2, pleamar.
- Jugador en `causeway_head`, sin objetos, diario vacío, sin aristas `knows`.
- Personajes en el lugar del bloque 2 de su horario. El primer personaje que el jugador ve es Nell.
- Objetos según la sección 5. Banderas: ninguna. Confianza: sección 7.
- Memorias iniciales: cada personaje empieza con 3 a 5 observaciones sembradas de los días anteriores, escritas en `worlddata/characters/<id>.yaml`, sin ningún testigo ajeno.

Texto de entrada que ve el jugador (tres líneas, flujo 1 del PRD): quién es (un viajero), dónde está (Tesmora, la posta de la marisma) y por qué no puede irse (la Lengua no se descubrirá hasta la gran bajamar del alba del día 4).

### Variantes de estado inicial (solo evaluación)

`worlddata/variants/<nombre>.yaml` sobrescribe confianza, poseedores, banderas o posiciones para que un escenario de evaluación empiece en un estado concreto (por ejemplo, `trust-high`: toda la confianza hacia el jugador a 70). Se eligen al crear la sesión y solo en modo `eval`, como los brazos (Q-6). El validador las revisa con las mismas reglas que el estado inicial.

## 11. Comprobación de originalidad

Se aplica a cada pieza de contenido antes de su commit y a todo el mundo antes de publicar la demo (R-6, A-9).

- [ ] Ningún nombre propio (personaje, lugar, objeto, gremio, testigo) coincide con un personaje, lugar o título de un juego publicado. Se busca cada nombre antes de publicar.
- [ ] La premisa no reproduce la de un juego existente: ni el planteamiento, ni la estructura del misterio, ni los personajes reconocibles.
- [ ] No hay arte, niveles, mapas ni estética tomados de ningún juego.
- [ ] Las inspiraciones del mundo real se nombran como tales: islas mareales con calzada y registros con cuerdas anudadas existen en la historia; Tesmora no copia ninguna obra que los use.
- [ ] Una persona externa lee esta biblia antes de publicar y dice si le recuerda a algún título concreto. La respuesta queda anotada en [open-questions.md](../open-questions.md).
