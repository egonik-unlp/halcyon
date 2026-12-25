# halcyon

**Español** · [English](#english)

Un **arnés de carrera** para una persona a la vez: un solo binario en Go sobre una sola base SQLite que
guarda todos los documentos fuente de tu carrera, los reconcilia en un databank en los idiomas en los que
escribís (uno o varios), y arma a partir de él CVs, cartas de presentación y postulaciones completas,
además de la búsqueda de trabajo que las rodea (candidatos, un filtro de encaje y un barrido de Gmail
para las respuestas).

Está pensado para que un agente de IA (Claude Code, vía MCP) haga el trabajo de criterio (redactar,
investigar, completar formularios de postulación) mientras halcyon sigue siendo el motor determinístico y
la única puerta a los datos. El agente propone, la persona decide y halcyon registra.

## Por qué

Los CVs y las cartas se desfasan. El mismo dato vive en una tesis, en una exportación de LinkedIn, en un
CV viejo y en una carta, cada vez un poco distinto, y en dos idiomas. halcyon trata cada documento como
evidencia y cada desacuerdo como una pregunta:

```
documentos (inmutables, direccionados por contenido)
   └─▶ afirmaciones (una por registro, campo e idioma)
          └─▶ preguntas (conflicto · marcada · falta traducción · borrador)
                 └─▶ decisiones (con la huella de los valores de las fuentes que respondieron)

databank = afirmaciones ⊕ decisiones     (se calcula, nunca se guarda)
```

Una decisión vale hasta que cambia la evidencia sobre la que se tomó; entonces la pregunta se reabre.
Cada edición a mano también es una decisión, así que cualquier cosa se puede revertir campo por campo.

## Qué hace

- **Databank y reconciliación**: incorporás fuentes y respondés las preguntas abiertas
  (`halcyon reconcile`). Cada texto está en cada idioma configurado (si falta una traducción, la
  generación falla).
- **Vistas de CV**: varios CVs (por ejemplo industria, académico, docente, corto) armados sobre el mismo
  databank, cada uno con su propio estilo. Un **CV a medida** es una vista derivada (una selección sobre
  una vista base).
- **Proyección de privacidad**: un solo paquete decide qué sale de la máquina: medios de contacto
  privados, clientes privados, niveles de divulgación y permisos por postulación. Los renderizadores y
  exportadores no pueden llegar a la base si no es a través de él (lo verifica una prueba sobre el grafo
  de imports).
- **Renderizado LaTeX**: vistas, CVs a medida (presupuesto de 2 páginas) y cartas (presupuesto de 1
  página) a PDF.
- **Postulaciones**: aviso, página de investigación, carta, CV a medida y respuestas del formulario por
  idioma; eventos tipados (enviada, acusada, entrevista, rechazada, …); la etapa se deduce de los
  eventos; y una aprobación explícita por postulación antes de enviar nada.
- **Controles**: citar o enmarcar: cada oración de una carta tiene que citar un registro del databank,
  una pista aceptada o una propuesta, o estar marcada como encuadre. Además, reglas `mustNotSay`, fugas
  de clientes privados y desfasajes (`lint`).
- **Búsqueda de trabajo**: un **candidato** es un aviso de trabajo que encontró una búsqueda y que
  espera tu decisión (no es una persona: la que se postula sos vos). Empieza como nuevo; vos lo aprobás
  o lo descartás con un motivo corto, del que la búsqueda aprende; y pasa a postulado cuando se crea una
  postulación a partir de él. Si el mismo aviso aparece dos veces (en otro sitio, o la misma empresa y
  el mismo puesto dentro de los últimos 60 días), se une en un solo candidato. Alrededor de eso: un
  filtro de encaje basado en reglas y respuestas fijas para las preguntas que se repiten en los
  formularios.
- **Barrido de Gmail**: descarga incremental por la API de Gmail (solo lectura, más etiquetas y
  filtros). El agente propone a qué postulación pertenece un mail y la persona lo confirma como evento.
- **Guía de voz**: reglas de estilo que escribís vos, observaciones compiladas a partir de tus propios
  textos, y comentarios que se registran solo cuando los das explícitamente.
- **Un arnés, no una app con un modelo adentro**: halcyon nunca llama a un modelo. El trabajo que lo
  necesita (escribir cartas, compilar tu voz, releer documentos) corre en Claude Code mediante comandos
  de barra y las herramientas MCP. halcyon controla lo que vuelve y lo guarda como propuestas o
  borradores hasta que lo aceptes.
- **Trabajos batch**: `lint-sweep` y `gmail-fetch` para correr con un horario, y la devolución de la
  compilación de voz. La base rechaza que un batch escriba hechos, decisiones o tus reglas de voz. Cada
  corrida queda registrada después de un volcado de seguridad.

## Arquitectura

```
                    ┌──────────────────────────── halcyon (Go, un binario) ───────────────────────────┐
 Claude Code ─MCP──▶│ mcp ─┐                                                                          │
 terminal ────CLI──▶│ cli ─┼─▶ servicios ─▶ base (SQLite) ◀─ migrate (lee los repos anteriores)       │
 navegador ──HTTP──▶│ ui  ─┘     reconcile · views · apps · search · sweep · voice · check · lint     │
                    │            ▼                                                                    │
                    │        projection (el único punto de control de privacidad)                     │
                    │            ├─▶ render (LaTeX → PDF)   ├─▶ export (JSON + JSON Schema)           │
                    │            └─▶ push ───────────────────────────────────────▶ companion (TS)     │
                    │ batch ─▶ solo propuestas / borradores   gmail ─▶ documentos (mail)              │
                    └─────────────────────────────────────────────────────────────────────────────────┘
```

- Cada escritura pasa por una transacción que incrementa la **revisión** de la base y agrega una fila
  al **log** con su punto de entrada (`cli`, `mcp`, `ui`, `batch`, `migration`).
- El servidor MCP corre exactamente los mismos comandos que la CLI (`halcyon --json …`), así que una
  herramienta y su equivalente en la CLI no pueden desfasarse; una prueba de paridad lo verifica.
- `halcyon dump` escribe toda la base como JSONL canónico y ordenado (estable byte a byte, comparable con
  diff); `halcyon restore` reconstruye una base vacía a partir de él.

## Requisitos

- **Go 1.27+** (Go puro: SQLite con `modernc.org/sqlite`, sin cgo).
- Un **motor TeX** para los PDFs, que se detecta en este orden: `tectonic`, `latexmk`, `pdflatex`,
  `xelatex`, `lualatex`. Sin ninguno, igual se escriben los archivos `.tex`.
- Opcional: **Claude Code** para los flujos con agente, con **Chrome** (Claude in Chrome) para `/search`
  y `/apply`; un **cliente OAuth de escritorio de Google Cloud** para Gmail; **Node 24** (ver
  `mise.toml`) y una cuenta gratuita de Cloudflare para el companion (`companion/`).

## Primeros pasos

### Arrancar desde cero

Para empezar alcanza con `git`, `make` y [Claude Code](https://claude.com/claude-code). De Go y del motor
TeX se encarga `/onboard`.

```sh
git clone https://github.com/egonik-unlp/halcyon.git
cd halcyon
claude
```

1. Claude Code pregunta si confiás en la carpeta y si habilitás el servidor MCP `halcyon`, que declara
   `.mcp.json`. Aceptá las dos cosas.
2. Corré `/onboard`.
3. Si Go todavía no estaba instalado, el servidor `halcyon` no puede arrancar (se compila con Go cada vez
   que arranca); es lo esperado. La primera fase de `/onboard` usa solo la terminal: si le decís que sí,
   instala Go en `~/.local/go` y te muestra la línea para agregar a tu perfil de shell,
   `export PATH="$HOME/.local/go/bin:$PATH"`. Agregala, abrí una terminal nueva, volvé a correr `claude`
   en la carpeta y después `/onboard`, que sigue desde donde quedó. Si las herramientas de halcyon siguen
   sin responder, corré `/mcp` y reconectá `halcyon`.

### Lo que hace `/onboard`

Revisa lo que necesita la máquina (Go, un motor TeX, Chrome) y ofrece instalar lo que falte, compila
halcyon y crea tu base. Después arma tu
databank con vos, a partir de los documentos que tengas (un CV, una exportación de perfil, certificados)
y de una entrevista corta, y te lleva hasta tu primer CV, tu perfil de búsqueda y una primera
postulación. Podés cortar en cualquier momento: corré `/onboard` de nuevo y sigue desde donde quedó.

### La CLI a mano

Los mismos pasos sin Claude Code, como referencia:

```sh
make build                            # compila bin/halcyon (`make help` lista todos los targets)
make install                          # lo copia a ~/.local/bin, que tiene que estar en tu PATH (o definí PREFIX)

halcyon init                          # crea .halcyon/halcyon.db
halcyon config languages es,en        # los idiomas de tu CV y tus cartas, el principal primero
halcyon config owner.name Ada         # cómo te nombran las páginas de investigación; `halcyon config` muestra el resto
halcyon ingest ruta/al/documento.md   # guarda un documento fuente (idempotente por sha256)
halcyon report                        # preguntas de reconciliación abiertas
halcyon reconcile                     # responderlas: 1-9 elegir fuente · e editar · o omitir · s saltear · q salir
halcyon pdf --view NOMBRE             # compone una vista de CV (`views` en el databank las lista)
halcyon status                        # lo que necesita atención
halcyon ui --open                     # la app web en http://127.0.0.1:4173
```

halcyon encuentra su raíz subiendo desde el directorio actual hasta el checkout de halcyon o una carpeta
con `.halcyon/`; `HALCYON_ROOT` o `--root` la apuntan a otro lado. La base es `.halcyon/halcyon.db`
dentro de esa raíz.

`halcyon help` lista todos los comandos; `halcyon help <comando>` muestra cómo se usa uno. Agregá
`--json` a cualquier comando para obtener una salida legible por máquina.

### Configuración

No hay nada de ninguna persona en particular compilado adentro. Lo tuyo vive en tu propia base:

| Clave | Qué hace |
|-------|----------|
| `languages` | Los idiomas en que están escritos tu CV, tus cartas y los textos del databank, el principal primero: cualquiera de `en`, `es`, `de`, `fr`, `pt`, `it` |
| `owner.name` | Cómo te nombran las páginas de investigación: lo que dijiste vos es un ítem marcado `(NOMBRE)` |
| `gmail.blockedDomains` | Dominios de mail, separados por coma, que nunca se leen (una cuenta del trabajo, por ejemplo) |
| `gmail.since` | `AAAA/MM/DD`: los filtros y la primera descarga ignoran el mail anterior a esa fecha (sin definir: el día de tu primera postulación en halcyon) |
| `export.schemaBase` | Prefijo del `$id` de los JSON Schema publicados (por defecto `urn:halcyon:`) |

```sh
halcyon config                                    # lista todo, con los valores por defecto
halcyon config gmail.blockedDomains trabajo.example
halcyon config gmail.blockedDomains --unset
```

### La interfaz web

`halcyon ui [--port 4173] [--open] [--no-push]` sirve la app web local solo en `127.0.0.1`. Usa los
mismos servicios que la CLI y el MCP, y un aviso te indica cuando otro punto de entrada cambió la base
mientras la tenías abierta. El margen lista todas las páginas:

| Página | Para qué sirve |
|--------|----------------|
| **Today** | Lo que espera por vos (lo más urgente primero), lo que pasó desde la última vez que miraste, y en qué estado está todo |
| **Applications** | El tablero por etapa y el paquete de cada postulación (aviso, carta, CV a medida, respuestas, eventos) |
| **Candidates** · **Mail matches** | Aprobar o descartar avisos; confirmar a qué postulación pertenece un mail |
| **Inbox** | La cola de revisión: propuestas, borradores de batch, propuestas de reglas de voz |
| **Reconcile** · **Edit** | Resolver conflictos entre fuentes; editar cualquier campo del databank (toda edición se puede revertir) |
| **Design** · **Preview** | Armar una vista de CV y su estilo; verla compuesta, en cada uno de tus idiomas |
| **Voice** | Tus reglas de estilo, las observaciones compiladas de tus textos y tus comentarios |

Claro, oscuro o según el sistema (el botón arriba a la derecha). Apretá `?` para ver los atajos de
teclado. La interfaz nunca lanza una corrida de modelo ni un trabajo batch: eso queda en Claude Code y en
la CLI. El sistema visual (tokens, componentes, reglas) está escrito en [`DESIGN.md`](DESIGN.md).

### Usarlo desde Claude Code

`.mcp.json` registra el servidor MCP `halcyon` mediante `make -s mcp`, que primero recompila
`bin/halcyon`, así que siempre corre el código actual. Los comandos de barra de
[`.claude/commands/`](.claude/commands) llevan adelante los flujos:

| Comando | Qué hace |
|---------|----------|
| `/onboard` | Prepara la máquina y la base, arma tu databank a partir de tus documentos y una entrevista, y te lleva hasta una primera postulación |
| `/search` | Busca avisos que encajen con tus objetivos y los convierte en candidatos para aprobar o descartar |
| `/apply` | Filtro de encaje → registro de la postulación → carta → CV a medida → aprobación de la persona → completar el formulario en Chrome |
| `/letter` | Escribe una carta a partir del databank, con tu voz y con citas |
| `/sweep` | Descarga el mail nuevo por la API de Gmail y lo asocia a postulaciones, para que lo confirmes |
| `/voice-compile` | Redacta notas sobre cómo escribís, solo a partir de tus textos, y reglas a partir de comentarios repetidos, para revisar en el Inbox |
| `/re-extract` | Vuelve a leer un documento guardado (PDF o texto) y propone lo que agrega al databank |
| `/debug` | Precisa los síntomas exactos de un bug antes de leer código o proponer un arreglo |
| `/opsx:*` | El flujo de OpenSpec: `explore`, `propose`, `apply`, `sync`, `archive` |

Los resguardos están en los comandos y en los servicios: no se envía nada sin una aprobación por
postulación, y el agente se detiene ante contraseñas, creación de cuentas, CAPTCHAs, pagos y términos que
no viste.

### Gmail

```sh
halcyon gmail client                   # guarda el cliente OAuth de escritorio (o definí HALCYON_GMAIL_CLIENT_ID/SECRET)
halcyon gmail auth u/0                 # consentimiento en el navegador, redirección local, PKCE (cualquier clave corta para la casilla)
halcyon gmail fetch                    # incremental por historyId, con respaldo por fecha
halcyon gmail sync                     # crea las etiquetas y los filtros de Job Search
halcyon app contact ID --name "Ana Pérez" --email ana@consultora.example --role recruiter
```

Los filtros se arman con las empresas a las que te postulaste y con los **contactos** de cada
postulación: las personas (una recruiter, quien te entrevista) que te escriben desde su propia
dirección, que ningún nombre de empresa reconoce. Cuando entra un remitente nuevo (un contacto, o una
empresa registrada por un envío), el siguiente `gmail fetch` lo busca hacia atrás desde el comienzo de
su postulación, así no se pierde el mail que llegó antes de los filtros; y `sweep list` marca cada mail
de un contacto con la postulación a la que pertenece (`contactOf`). Después de agregar un contacto,
`gmail sync`.

Los tokens viven en `.halcyon/secrets.json` (modo 0600), nunca en la base.

### Trabajos batch

```sh
halcyon batch jobs                        # qué trabajos hay
halcyon batch run lint-sweep              # registra los hallazgos de lint, marcando los nuevos
halcyon batch run gmail-fetch             # `gmail fetch`, para un cron o un timer de systemd
halcyon batch runs                        # corridas registradas; `batch show N` para ver una
```

La compilación de voz corre en Claude Code (`/voice-compile`): lee mediante `voice_compile_context` y
devuelve sus notas mediante `voice_compile_submit`, que descarta toda nota que cite algo que no sean tus
propios textos y toda regla que no se apoye en dos o más comentarios, y escribe el resto como borradores.
Para correrla con un horario, llamá a Claude Code sin interfaz (`claude -p "/voice-compile"`).

Antes de escribir, cada corrida vuelca la base a `.halcyon/backups/` (se guardan los 10 más nuevos) e
imprime cómo restaurarla. `batch run` funciona solo desde la línea de comandos: la interfaz web, el
companion y el MCP no pueden lanzar un trabajo.

### Companion

```sh
halcyon push setup https://<host del worker> # una vez: la URL y un token de push nuevo, en .halcyon/secrets.json
halcyon push                                 # envía lo que cambió (archivos, partes, manifiesto); nada si no cambió nada
halcyon push status                          # el último push, y si la base cambió desde entonces
halcyon invite                               # un enlace de un solo uso para crear o renovar una cuenta del companion
```

Después del primer push se mantiene al día solo:

- El hook Stop de Claude Code (`.claude/settings.json`) corre `halcyon push --if-changed` después de cada
  turno. Usa `bin/halcyon`, así que corré `make build` después de hacer pull.
- `halcyon ui` hace push unos 10 s después de que la base deja de cambiar (`--no-push` lo desactiva).
- Cada `halcyon batch run` hace push al terminar.

Cómo desplegar el Worker está en [`companion/README.md`](companion/README.md).

## Datos y privacidad

- `.halcyon/` (la base, los secretos, los respaldos y las salidas de trabajo) está **ignorado por git** y
  nunca se commitea.
- Los secretos nunca entran a la base, así que un `dump/` nunca contiene tokens ni claves. `.env` también
  está ignorado.
- Un `dump/` **sí** contiene datos personales (documentos de identidad, direcciones, teléfonos, nombres
  de clientes). Commitealo solo en un repositorio **privado**. `halcyon status` te lo recuerda cuando el
  repo tiene un remoto.
- Las salidas públicas (`out/`, los PDFs, el companion) solo reciben la proyección de privacidad.

## Organización del repositorio

| Ruta | Qué hay |
|------|---------|
| `cmd/halcyon/` | El binario |
| `internal/store/` | SQLite, migraciones, revisión, log, dump/restore |
| `internal/canonical/` | JSON canónico compatible con JS y huellas |
| `internal/reconcile/`, `internal/databank/` | Afirmaciones, preguntas, decisiones, ediciones |
| `internal/domain/` | Estructuras del dominio: la única fuente del JSON Schema |
| `internal/views/`, `internal/projection/` | Vistas, CVs a medida, el punto de control de privacidad |
| `internal/render/`, `templates/` | Plantillas LaTeX y detección del motor |
| `internal/export/` | Exportaciones JSON públicas y sus esquemas |
| `internal/apps/`, `internal/search/`, `internal/sweep/` | Postulaciones, candidatos, filtro de encaje, asociación de mails |
| `internal/hints/`, `internal/proposals/`, `internal/voice/`, `internal/pages/` | Pistas, la cola de revisión, la voz y las páginas wiki |
| `internal/check/` | Control de citar o enmarcar y lint |
| `internal/gmail/`, `internal/secrets/` | Cliente de la API de Gmail, OAuth, filtros; archivo de secretos |
| `internal/batch/` | Ejecutor de batch, los trabajos programados, los controles de la compilación de voz |
| `internal/mcp/` | Servidor MCP (una herramienta por comando) |
| `internal/ui/`, `ui/` | El servidor web local y su API JSON; el front end (HTML, CSS y módulos ES planos, embebidos en el binario) |
| `internal/push/` | Push al companion: basado en revisiones, archivos solo cuando faltan |
| `companion/` | El companion de solo lectura en Cloudflare Workers + KV, detrás de cuentas creadas por invitación; instalación en [`companion/README.md`](companion/README.md) |
| `internal/migrate/`, `internal/legacy/` | Importador desde los repositorios anteriores |
| `site/` | Página de inicio estática y política de privacidad que pide la pantalla de consentimiento OAuth de Google |
| `assets/icon/` | El ícono, un punto en órbita sobre el horizonte (fuente SVG y sus exportaciones PNG y favicon; `make icons`) |
| `DESIGN.md`, `PRODUCT.md` | El sistema de diseño de la interfaz web y el brief de producto al que responde |
| `.claude/`, `scripts/`, `.githooks/` | Comandos y skills de Claude Code y el hook Stop de push; scripts auxiliares; hooks de git versionados |

## Desarrollo

```sh
make check             # chequeo de gofmt, go vet y las pruebas: correlo antes de commitear
make companion-check   # chequeo de tipos y pruebas del Worker del companion (después de `npm install` en companion/)
make schema            # después de cambiar la proyección del dashboard: su JSON Schema y los tipos del companion
make icons             # después de editar assets/icon/halcyon.svg (necesita inkscape e ImageMagick)
make dev-mcp           # opcional: registra el servidor MCP del grafo de código de Graphify, solo para este checkout
git config core.hooksPath .githooks   # opcional: reconstruye el grafo de código de Graphify después de cada commit
```

El trabajo se planifica con [OpenSpec](https://github.com/Fission-AI/OpenSpec) en una carpeta local
`openspec/` (propuesta, especificaciones por capacidad, decisiones de diseño, lista de tareas por fases).
No es parte del repositorio: nada en la compilación ni en las pruebas la lee. Los comandos `/opsx:*` y las
referencias a las especificaciones en los comandos del agente suponen un checkout que la tenga.

El código y los identificadores están en inglés; los documentos de planificación, en español.

## Licencia

Todavía no se eligió una licencia; hasta que se agregue una, todos los derechos están reservados.

---

<a id="english"></a>

# halcyon (English)

[Español](#halcyon) · **English**

A **career harness** for one person at a time: one Go binary over one SQLite store that holds every
source document about your career, reconciles them into a databank in the languages you write in (one or several), and builds CVs,
cover letters and complete job applications from it — plus the job search around them (candidates, a
fit gate, a Gmail sweep of replies).

It is designed to be driven by an AI agent (Claude Code, through MCP) for the judgment work — drafting,
researching, filling application forms — while halcyon stays the deterministic engine and the only door
to the data. The agent proposes; the human decides; halcyon records.

## Why

CVs and cover letters drift. The same fact lives in a thesis, a LinkedIn export, an old CV and a letter,
each slightly different, in two languages. halcyon treats every document as evidence and every
disagreement as a question:

```
documents (immutable, content-addressed)
   └─▶ claims (one per record, field and language)
          └─▶ questions (conflict · flagged · missing translation · draft)
                 └─▶ decisions (fingerprinted against the source values they answered)

databank = claims ⊕ decisions          (computed, never stored)
```

A decision stays valid until the evidence it was made against changes; then the question reopens. Every
hand edit is a decision too, so anything can be reverted field by field.

## What it does

- **Databank & reconciliation** — ingest sources, answer open questions (`halcyon reconcile`), every text in
  each configured language (a missing translation fails the build).
- **CV views** — several CVs (e.g. industry, academic, teaching, short) arranged over the same databank,
  each with its own style; a **tailored CV** is a derived view (a selection over a base view).
- **Privacy projection** — one package decides what leaves the machine: private contact points, private
  clients, disclosure levels, per-application allowances. Renderers and exporters cannot reach the store
  except through it (enforced by an import-graph test).
- **LaTeX rendering** — views, tailored CVs (2-page budget) and cover letters (1-page budget) to PDF.
- **Applications** — posting, research page, letter, tailored CV and form answers per language, typed
  events (submitted, acknowledged, interview, rejected, …), the stage derived from events, and an explicit
  per-application approval before anything is sent.
- **Checks** — cite-or-frame: every sentence of a letter must cite a databank record, an accepted hint or
  a proposal, or be marked as framing; plus `mustNotSay` rules, private-client leaks and drift (`lint`).
- **Job search** — a **candidate** is a job posting a search found, waiting for your decision (not a
  person: you are the one applying). It starts as new; you approve it or dismiss it with a short reason
  the search learns from; and it becomes applied once an application is created from it. The same
  posting found twice (on another site, or the same company and role within the last 60 days) is merged
  into one candidate. Around them: a rule-based fit gate and standing answers for recurring form
  questions.
- **Gmail sweep** — incremental fetch through the Gmail API (read-only + labels/filters), the agent
  proposes which application a mail belongs to, the human confirms it into an event.
- **Voice guide** — style rules you write, observations compiled from your own writing, and feedback
  recorded only when you give it explicitly.
- **A harness, not an app with a model inside** — halcyon never calls a model. Work that needs one (writing
  letters, compiling your voice, re-reading documents) runs in Claude Code through slash commands and the
  MCP tools; halcyon checks what comes back and keeps it as proposals or drafts until you accept it.
- **Batch jobs** — `lint-sweep` and `gmail-fetch` for a schedule, and the voice compile's hand-back. The
  store refuses a batch write to facts, decisions or your voice rules; every run is recorded after a safety
  dump.

## Architecture

```
                    ┌──────────────────────────── halcyon (Go, one binary) ───────────────────────────┐
 Claude Code ─MCP──▶│ mcp ─┐                                                                          │
 terminal ────CLI──▶│ cli ─┼─▶ services ─▶ store (SQLite) ◀─ migrate (reads legacy repos)             │
 browser ─────HTTP─▶│ ui  ─┘     reconcile · views · apps · search · sweep · voice · check · lint     │
                    │            ▼                                                                    │
                    │        projection (the single privacy checkpoint)                               │
                    │            ├─▶ render (LaTeX → PDF)   ├─▶ export (JSON + JSON Schema)           │
                    │            └─▶ push ───────────────────────────────────────▶ companion (TS)     │
                    │ batch ─▶ proposals / drafts only       gmail ─▶ documents (mail)                │
                    └─────────────────────────────────────────────────────────────────────────────────┘
```

- Every write goes through one transaction that bumps a store **revision** and appends a **log** row
  tagged with its entry point (`cli`, `mcp`, `ui`, `batch`, `migration`).
- The MCP server runs the very same commands as the CLI (`halcyon --json …`), so a tool and its CLI
  equivalent cannot drift; a parity test checks it.
- `halcyon dump` writes the whole store as sorted, canonical JSONL (byte-stable, diffable);
  `halcyon restore` rebuilds an empty store from it.

## Requirements

- **Go 1.27+** (pure Go: SQLite via `modernc.org/sqlite`, no cgo).
- A **TeX engine** for PDFs, detected in order: `tectonic`, `latexmk`, `pdflatex`, `xelatex`, `lualatex`.
  Without one, `.tex` files are still written.
- Optional: **Claude Code** for the agent workflows, with **Chrome** (Claude in Chrome) for `/search` and
  `/apply`; a **Google Cloud OAuth desktop client** for Gmail;
  **Node 24** (see `mise.toml`) and a free Cloudflare account for the companion (`companion/`).

## Getting started

### Bootstrapping

To begin you only need `git`, `make` and [Claude Code](https://claude.com/claude-code). `/onboard` takes
care of Go and the TeX engine.

```sh
git clone https://github.com/egonik-unlp/halcyon.git
cd halcyon
claude
```

1. Claude Code asks whether you trust the folder and whether to enable the `halcyon` MCP server that
   `.mcp.json` declares. Accept both.
2. Run `/onboard`.
3. If Go was not installed yet, the `halcyon` server cannot start (it is compiled with Go each time it
   starts); that is expected. The first phase of `/onboard` uses only the terminal: if you say yes, it
   installs Go in `~/.local/go` and shows you the line to add to your shell profile,
   `export PATH="$HOME/.local/go/bin:$PATH"`. Add it, open a new terminal, run `claude` in the folder again
   and then `/onboard`, which picks up where it left off. If the halcyon tools still don't answer, run
   `/mcp` and reconnect `halcyon`.

### What `/onboard` does

It checks what the machine needs (Go, a TeX engine, Chrome) and offers to install what is missing, builds
halcyon and creates your store. Then it
builds your databank with you, from the documents you have (a CV, a profile export, certificates) and a short
interview, and takes you to your first CV, your search profile and a first application. You can stop at any
point; run `/onboard` again and it picks up where you left off.

### The CLI by hand

The same steps without Claude Code, for reference:

```sh
make build                            # compiles bin/halcyon (`make help` lists every target)
make install                          # copies it to ~/.local/bin, which must be on your PATH (or set PREFIX)

halcyon init                          # creates .halcyon/halcyon.db
halcyon config languages en,es        # the languages your CV and letters are written in, main one first
halcyon config owner.name Ada         # how research pages name you; see `halcyon config` for the rest
halcyon ingest path/to/document.md    # store a source document (idempotent by sha256)
halcyon report                        # open reconciliation questions
halcyon reconcile                     # answer them: 1-9 pick a source · e edit · o omit · s skip · q quit
halcyon pdf --view NAME               # typeset a CV view (the databank's `views` lists them)
halcyon status                        # what needs attention
halcyon ui --open                     # the web app on http://127.0.0.1:4173
```

halcyon finds its root by walking up from the current directory to the halcyon checkout or a folder with a
`.halcyon/`; `HALCYON_ROOT` or `--root` points it elsewhere. The store is `.halcyon/halcyon.db` there.

`halcyon help` lists every command; `halcyon help <command>` shows its usage. Add `--json` to any
command for machine-readable output.

### Settings

Nothing about any particular person is compiled in. What is yours lives in your own store:

| Setting | What it does |
|---------|--------------|
| `languages` | The languages your CV, letters and databank text are written in, main one first: any of `en`, `es`, `de`, `fr`, `pt`, `it` |
| `owner.name` | How research pages name you: what you said is an item marked `(NAME)` |
| `gmail.blockedDomains` | Comma-separated mail domains that are never read (a work account, say) |
| `gmail.since` | `YYYY/MM/DD`: mail before it is ignored by the filters and the first fetch (unset: the day of your first application in halcyon) |
| `export.schemaBase` | Prefix of the published JSON Schemas' `$id` (default `urn:halcyon:`) |

```sh
halcyon config                                    # list all, with defaults
halcyon config gmail.blockedDomains work.example
halcyon config gmail.blockedDomains --unset
```

### The web UI

`halcyon ui [--port 4173] [--open] [--no-push]` serves the local web app on `127.0.0.1` only. It works on
the same services as the CLI and MCP, and a banner tells you when another entry point changed the store
under you. The margin lists every page:

| Page | What it is for |
|------|----------------|
| **Today** | What waits on you (most urgent first), what happened since your last look, and where everything stands |
| **Applications** | The board by stage, each application's package (posting, letter, tailored CV, answers, events) |
| **Candidates** · **Mail matches** | Approve or dismiss postings; confirm which application a mail belongs to |
| **Inbox** | The review queue: proposals, batch drafts, voice rule proposals |
| **Reconcile** · **Edit** | Answer conflicts between sources; edit any databank field (every edit is revertible) |
| **Design** · **Preview** | Arrange a CV view and its style; see it typeset, in each of your languages |
| **Voice** | Your style rules, the observations compiled from your writing, and your feedback |

Light, dark or follow the system (the button at the top right). Press `?` for the keyboard shortcuts. The
UI never starts a model run or a batch job: those stay in Claude Code and the CLI. The visual system
(tokens, components, rules) is written down in [`DESIGN.md`](DESIGN.md).

### Using it from Claude Code

`.mcp.json` registers the `halcyon` MCP server through `make -s mcp`, which rebuilds `bin/halcyon` first,
so it always runs the current code. Slash
commands in [`.claude/commands/`](.claude/commands) drive the workflows:

| Command   | What it does |
|-----------|--------------|
| `/onboard` | Set up the machine and the store, build your databank from your documents and an interview, and get to a first application |
| `/search` | Find postings that fit the targets and turn them into candidates to approve or dismiss |
| `/apply`  | Fit gate → application record → letter → tailored CV → human approval → fill the form in Chrome |
| `/letter` | Write a cover letter from the databank, in your voice, with citations |
| `/sweep`  | Fetch new mail through the Gmail API and match it to applications for confirmation |
| `/voice-compile` | Draft notes on how you write, from your own writing only, and rules from recurring feedback, for review in the Inbox |
| `/re-extract` | Read a stored document (PDF or text) again and propose what it adds to the databank |
| `/debug` | Pin down a bug's exact symptoms before reading code or proposing a fix |
| `/opsx:*` | The OpenSpec workflow: `explore`, `propose`, `apply`, `sync`, `archive` |

Guardrails are built into the commands and the services: nothing is submitted without a per-application
approval, and the agent stops at passwords, account creation, CAPTCHAs, payments and unseen terms.

### Gmail

```sh
halcyon gmail client                   # store the OAuth desktop client (or set HALCYON_GMAIL_CLIENT_ID/SECRET)
halcyon gmail auth u/0                 # browser consent, loopback redirect, PKCE (any short inbox key)
halcyon gmail fetch                    # incremental by historyId, date-based fallback
halcyon gmail sync                     # create the Job Search labels and filters
halcyon app contact ID --name "Ana Pérez" --email ana@agency.example --role recruiter
```

The filters are built from the companies you applied to and from each application's **contacts**: the
people (a recruiter, an interviewer) who write from their own address, which no company name matches.
When a sender is new (a contact, or a company registered by a submission), the next `gmail fetch`
searches back for it from the start of its application, so mail that came before the filters isn't lost;
and `sweep list` marks each mail from a contact with the application it belongs to (`contactOf`). After
adding a contact, `gmail sync`.

Tokens live in `.halcyon/secrets.json` (mode 0600), never in the store.

### Batch jobs

```sh
halcyon batch jobs                        # what there is
halcyon batch run lint-sweep              # record lint findings, marking the new ones
halcyon batch run gmail-fetch             # `gmail fetch`, for a cron job or systemd timer
halcyon batch runs                        # recorded runs; `batch show N` for one
```

The voice compile runs in Claude Code (`/voice-compile`): it reads through `voice_compile_context` and
hands its notes back through `voice_compile_submit`, which drops any note that cites something other than
your own writing and any rule that doesn't rest on two or more pieces of feedback, then writes the rest as
drafts. To run it on a schedule, call Claude Code headless (`claude -p "/voice-compile"`).

Before writing, each run dumps the store to `.halcyon/backups/` (the newest 10 are kept) and prints how to
restore it. `batch run` works only from the command line: the web UI, the companion and MCP cannot start a
job.

### Companion

```sh
halcyon push setup https://<worker host>     # once: the URL and a new push token, in .halcyon/secrets.json
halcyon push                                 # send what changed (files, parts, manifest); nothing if nothing did
halcyon push status                          # last push, and whether the store moved since
halcyon invite                               # a one-time link to create or renew a companion account
```

After the first push it keeps itself current:

- Claude Code's Stop hook (`.claude/settings.json`) runs `halcyon push --if-changed` after each turn. It
  uses `bin/halcyon`, so run `make build` after pulling.
- `halcyon ui` pushes about 10 s after the store stops changing (`--no-push` turns it off).
- Each `halcyon batch run` pushes at its end.

Deploying the Worker is in [`companion/README.md`](companion/README.md).

## Data and privacy

- `.halcyon/` (the store, secrets, backups and working outputs) is **gitignored** and never committed.
- Secrets never enter the store, so a `dump/` never contains tokens or keys. `.env` is gitignored too.
- A `dump/` **does** contain personal data (identity documents, addresses, phone numbers, client names).
  Only commit it to a **private** repository. `halcyon status` reminds you when the repo has a remote.
- Public outputs (`out/`, PDFs, the companion) only ever receive the privacy projection.

## Repository layout

| Path | What |
|------|------|
| `cmd/halcyon/` | The binary |
| `internal/store/` | SQLite, migrations, revision, log, dump/restore |
| `internal/canonical/` | JS-compatible canonical JSON and fingerprints |
| `internal/reconcile/`, `internal/databank/` | Claims, questions, decisions, edits |
| `internal/domain/` | Domain structs — the single source of the JSON Schema |
| `internal/views/`, `internal/projection/` | Views, tailored CVs, the privacy checkpoint |
| `internal/render/`, `templates/` | LaTeX templates and engine detection |
| `internal/export/` | Public JSON exports and schemas |
| `internal/apps/`, `internal/search/`, `internal/sweep/` | Applications, candidates, fit gate, mail matches |
| `internal/hints/`, `internal/proposals/`, `internal/voice/`, `internal/pages/` | Hints, the review queue, voice and wiki pages |
| `internal/check/` | Cite-or-frame check and lint |
| `internal/gmail/`, `internal/secrets/` | Gmail API client, OAuth, filters; secrets file |
| `internal/batch/` | Batch runner, the scheduled jobs, the voice compile's checks |
| `internal/mcp/` | MCP server (one tool per command) |
| `internal/ui/`, `ui/` | The local web server and its JSON API; the front end (plain HTML, CSS and ES modules, embedded in the binary) |
| `internal/push/` | Push to the companion: revision-based, files only when missing |
| `companion/` | The read-only companion on Cloudflare Workers + KV, behind invite-made accounts; setup in [`companion/README.md`](companion/README.md) |
| `internal/migrate/`, `internal/legacy/` | Importer from the legacy repositories |
| `site/` | Static homepage and privacy policy required by the Google OAuth consent screen |
| `assets/icon/` | The icon, a point in orbit over a horizon (SVG source and its PNG and favicon exports; `make icons`) |
| `DESIGN.md`, `PRODUCT.md` | The web UI's design system and the product brief it serves |
| `.claude/`, `scripts/`, `.githooks/` | Claude Code commands, skills and the push Stop hook; helper scripts; versioned git hooks |

## Development

```sh
make check             # gofmt check, go vet and the tests: run it before committing
make companion-check   # the companion Worker's type check and tests (after `npm install` in companion/)
make schema            # after changing the dashboard projection: its JSON Schema and the companion's types
make icons             # after editing assets/icon/halcyon.svg (needs inkscape and ImageMagick)
make dev-mcp           # optional: register the Graphify code-graph MCP server, for this checkout only
git config core.hooksPath .githooks   # optional: rebuild the Graphify code graph after each commit
```

The work is planned with [OpenSpec](https://github.com/Fission-AI/OpenSpec) in a local `openspec/`
folder (proposal, per-capability specs, design decisions, phased task list). It is not part of the
repository: nothing in the build or the tests reads it. The `/opsx:*` commands and the agent commands'
references to the specs assume a checkout that has it.

Code and identifiers are in English; the planning documents are in Spanish.

## License

No license has been chosen yet; until one is added, all rights are reserved.
