# halcyon

A **career harness** for one person at a time: one Go binary over one SQLite store that holds every
source document about your career, reconciles them into a databank in the languages you write in (one or several), and builds CVs,
cover letters and complete job applications from it — plus the job search around them (candidates, a
fit gate, a Gmail sweep of replies).

It is designed to be driven by an AI agent (Claude Code, through MCP) for the judgment work — drafting,
researching, filling application forms — while halcyon stays the deterministic engine and the only door
to the data. The agent proposes; the human decides; halcyon records.

> **Status:** work in progress. Phases 0–6 (store, reconciliation, rendering, applications, MCP + Gmail,
> the local web UI, batch jobs and the companion) are implemented, tested and through their gates. Still
> open: a check that the Gmail token outlives 7 days, and the final validation.

## Why

CVs and cover letters drift. The same fact lives in a thesis, a LinkedIn export, an old CV and a letter,
each slightly different, in two languages. halcyon treats every document as evidence and every
disagreement as a question:

```
documents (immutable, content-addressed)
   └─▶ claims (one per record, field and language)
          └─▶ questions (conflict · flagged · missing translation · draft)
                 └─▶ decisions (fingerprinted against the candidates they answered)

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
- **Job search** — candidates with dedupe, approve/dismiss with a reason, a rule-based fit gate,
  standing answers for recurring form questions.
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

Clone the repository, open Claude Code in it, and run `/onboard`. It checks what the machine needs (Go, a
TeX engine, Chrome) and offers to install what is missing, builds halcyon and creates your store. Then it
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

### Migrating from the legacy repositories

halcyon grew out of two earlier TypeScript projects (`project-cv` and `project-cover-letter`). If you have
them, the importer reads them without changing anything; there is no default location:

```sh
HALCYON_PROJECT_CV=~/path/to/project-cv HALCYON_COVER_LETTER=~/path/to/project-cover-letter \
  halcyon migrate import
halcyon migrate verify                 # semantic diff against the legacy outputs
```

Golden tests that need those repositories skip when the variables are not set. To keep them set for one
checkout, put them in a `mise.local.toml` (gitignored):

```toml
[env]
HALCYON_PROJECT_CV = "/path/to/project-cv"
HALCYON_COVER_LETTER = "/path/to/project-cover-letter"
```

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
```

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
| `assets/icon/` | The kingfisher icon (SVG source and its PNG and favicon exports; `make icons`) |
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
