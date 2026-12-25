# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

One person per store: the owner, running halcyon on their own machine during an active job search. They
use the local web UI (`halcyon ui`, bound to 127.0.0.1) next to Claude Code, which does the judgement and
browser work (`/apply`, `/search`, `/sweep`, `/letter`) through the same store. halcyon is built first for
Eduardo and is meant to be shared on GitHub; anyone else who installs it runs their own store.

A read-only companion site (Cloudflare Worker) shows the same dashboard to people the owner invites.

## Product Purpose

halcyon keeps a whole job search in one place: every source document about the owner, the reconciled
bilingual databank derived from them, CV views, cover letters, and complete job applications (posting,
research, letter, tailored CV, form answers, events), plus the search around them (candidates, fit gate,
Gmail sweep). Success is that the owner can see where every application stands, approve what Claude
prepared with confidence, and keep their CVs truthful and good-looking, without leaving the app.

## Positioning

Every sentence in a CV, letter or form answer traces back to a cited record in the owner's own databank,
and nothing reaches an employer without the owner's per-application approval. The UI is the owner's
control room over an agent that does the legwork; it never runs a model itself.

## Operating Context

The jobs the interface is built around, in the owner's order (confirmed 2026-12-04):
1. **Follow the job search:** applications by stage (submitted, acknowledged, assessment, interview, offer,
   closed, not sent), candidates to approve or dismiss, email matches from the Gmail sweep to confirm.
2. **Review and approve packages:** for one application, the letter, tailored CV, answers, accepted terms
   and check results, before Claude submits it.
3. **Shape the CVs:** choose what each CV view shows (Edit), how it looks (Design), and see the result
   (Preview), in English and Spanish.

Secondary, still required: deciding incoming proposals (Inbox: facts, hints, voice drafts with typed
relations) and answering reconcile questions; editing the voice guide.

Writes also happen from the CLI and MCP while the UI is open; the UI shows when the store's revision moved
under it.

## Capabilities and Constraints

- Go binary serving embedded plain HTML, CSS and ES modules; no framework, no build step, no network
  access beyond 127.0.0.1.
- Every capability in the UI exists in the CLI and MCP too (same services); the UI adds no behaviour of its
  own and never starts a model run.
- Interface language: English. CV and letter content is bilingual (EN/ES) and keeps a content-language
  toggle.
- Accessibility floor from the change's ui-ux.md: full ARIA tab pattern, keyboard shortcuts that never act
  inside inputs (`?` lists them), visible managed focus, state never by colour alone, `lang` per bilingual
  block.
- Light and dark themes, with an explicit choice that wins over the system setting everywhere.

## Brand Commitments

- Name: **halcyon**, lowercase. The mark is a point in orbit over a horizon of grey sky and white sea
  (`assets/icon/halcyon.svg`), beside the word in a black extended sans inside a ring. Its world comes from
  Orbital's "Halcyon + On + On", its second album's sleeve, and Opus III's "It's a Fine Day" under it:
  flat, daylight, concrete grey, black and white. The owner chose it in an icon explorer on 2026-12-10 after
  rejecting the kingfisher, glow and grain, and earthy palettes as reading machine-made.
- The owner asked for an icon set used throughout the interface (navigation, actions, states).
- The owner chose the button treatment of an earlier evaluation console of theirs as the reference:
  solid primary, bordered secondary, ghost, small, danger; brightness on hover, a half-pixel press.
- The old interfaces (the two legacy GUIs) are anti-references: the redo is a new program, not a merge.

## Evidence on Hand

The live store: about 190 applications across all stages, 35 approved candidates, 21 pending email
matches, proposals and hints, several CV views (industry, academic, teaching, short) in two languages.

## Product Principles

1. The owner decides; the interface makes each decision easy to see, check and undo.
2. One program: every surface shares the same structure, components and language.
3. Status at a glance: where each application stands and what waits on the owner is never more than one
   look away.
4. Truth over polish: provenance, citations and check results stay visible next to what they qualify.

## Accessibility & Inclusion

WCAG AA contrast in both themes; keyboard-complete; screen-reader announcements for counters and
validation (see the change's ui-ux.md).
