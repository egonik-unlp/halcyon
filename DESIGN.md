---
name: halcyon
description: The owner's bench notebook for a job search, served locally by `halcyon ui`.
colors:
  ground: "#eef2f3"
  sheet: "#f8fafa"
  sunk: "#e3e9eb"
  rule: "#ccd6db"
  rule-strong: "#a8b8c0"
  ink: "#1d2a3a"
  ink-2: "#44505e"
  ink-3: "#56606b"
  teal: "#1f6f8b"
  teal-soft: "#dcebef"
  on-teal: "#ffffff"
  margin: "rgb(31 111 139 / 0.55)"
  sienna: "#a04814"
  sienna-soft: "#f6e5d8"
  on-sienna: "#ffffff"
  red: "#a9362a"
  red-soft: "#f8e4df"
  on-red: "#ffffff"
  ok: "#2c6542"
  ok-soft: "#e1ede4"
  warn: "#835207"
  warn-soft: "#f6ead3"
  info: "#24426a"
  info-soft: "#e1e8f1"
  st-submitted: "#4a5a69"
  st-acknowledged: "#1f6f8b"
  st-assessment: "#715600"
  st-interview: "#286a3d"
  st-offer: "#a04814"
  st-rejected: "#9f3d2c"
  st-no-reply: "#685a3a"
  st-withdrawn: "#63557a"
  st-draft: "#5a5955"
  st-submit-blocked: "#91450a"
  ground-night: "#121a24"
  sheet-night: "#18222e"
  sunk-night: "#0d141c"
  rule-night: "#2a3848"
  rule-strong-night: "#3d5064"
  ink-night: "#ece6d8"
  ink-2-night: "#c3bdb0"
  ink-3-night: "#9ea4ad"
  teal-night: "#6cc3d9"
  teal-soft-night: "#173340"
  on-teal-night: "#0f1a24"
  margin-night: "rgb(108 195 217 / 0.45)"
  gold-night: "#f2c46d"
  gold-soft-night: "#33280f"
  on-gold-night: "#121a24"
  red-night: "#f0907c"
  red-soft-night: "#3a201b"
  on-red-night: "#121a24"
  ok-night: "#7fc79b"
  ok-soft-night: "#1a3024"
  warn-night: "#e8b464"
  warn-soft-night: "#362a17"
  info-night: "#9cbbe0"
  info-soft-night: "#1a2a3c"
  st-submitted-night: "#a9b8c6"
  st-acknowledged-night: "#95bce6"
  st-assessment-night: "#e0c068"
  st-interview-night: "#7fcf9d"
  st-offer-night: "#f2c46d"
  st-rejected-night: "#ef9a89"
  st-no-reply-night: "#d2bf86"
  st-withdrawn-night: "#c2b7d4"
  st-draft-night: "#a7a59f"
  st-submit-blocked-night: "#f0a860"
  paper: "#ffffff"
typography:
  display:
    fontFamily: "ui-sans-serif, system-ui, -apple-system, Segoe UI, Inter, Roboto, sans-serif"
    fontSize: "28px"
    fontWeight: 650
    lineHeight: 1.2
    letterSpacing: "-0.02em"
  headline:
    fontFamily: "ui-sans-serif, system-ui, -apple-system, Segoe UI, Inter, Roboto, sans-serif"
    fontSize: "22px"
    fontWeight: 650
    lineHeight: 1.2
    letterSpacing: "-0.015em"
  numeral:
    fontFamily: "ui-sans-serif, system-ui, -apple-system, Segoe UI, Inter, Roboto, sans-serif"
    fontSize: "34px"
    fontWeight: 300
    lineHeight: 1
    letterSpacing: "-0.02em"
    fontFeature: "tnum"
  title-urgent:
    fontFamily: "ui-sans-serif, system-ui, -apple-system, Segoe UI, Inter, Roboto, sans-serif"
    fontSize: "18px"
    fontWeight: 680
    letterSpacing: "-0.01em"
  title:
    fontFamily: "ui-sans-serif, system-ui, -apple-system, Segoe UI, Inter, Roboto, sans-serif"
    fontSize: "15px"
    fontWeight: 650
    letterSpacing: "-0.005em"
  body:
    fontFamily: "ui-sans-serif, system-ui, -apple-system, Segoe UI, Inter, Roboto, sans-serif"
    fontSize: "14.5px"
    fontWeight: 400
    lineHeight: 1.55
    fontFeature: "tnum"
  body-dense:
    fontFamily: "ui-sans-serif, system-ui, -apple-system, Segoe UI, Inter, Roboto, sans-serif"
    fontSize: "14px"
    fontWeight: 400
    lineHeight: 1.5
    fontFeature: "tnum"
  label:
    fontFamily: "ui-sans-serif, system-ui, -apple-system, Segoe UI, Inter, Roboto, sans-serif"
    fontSize: "12.5px"
    fontWeight: 600
  stamp:
    fontFamily: "ui-sans-serif, system-ui, -apple-system, Segoe UI, Inter, Roboto, sans-serif"
    fontSize: "11.5px"
    fontWeight: 650
    lineHeight: "18px"
    fontFeature: "tnum"
  mono:
    fontFamily: "ui-monospace, SF Mono, JetBrains Mono, Menlo, Consolas, monospace"
    fontSize: "11.5px"
    fontWeight: 400
  letter:
    fontFamily: "ui-serif, Georgia, Iowan Old Style, Times New Roman, serif"
    fontSize: "15.5px"
    fontWeight: 400
    lineHeight: 1.65
rounded:
  sheet: "2px"
  row: "4px"
  seg-inner: "5px"
  sm: "6px"
  md: "8px"
  capsule: "999px"
  ring: "50%"
spacing:
  hair: "4px"
  row-y: "12px"
  row-y-urgent: "16px"
  gutter: "18px"
  page-x: "32px"
  page-x-phone: "16px"
  section: "38px"
components:
  button-primary:
    backgroundColor: "{colors.teal}"
    textColor: "{colors.on-teal}"
    typography: "{typography.label}"
    rounded: "{rounded.md}"
    padding: "7px 14px"
    height: "34px"
  button-secondary:
    backgroundColor: "{colors.sheet}"
    textColor: "{colors.ink}"
    rounded: "{rounded.md}"
    padding: "7px 14px"
    height: "34px"
  button-ghost:
    backgroundColor: "transparent"
    textColor: "{colors.teal}"
    rounded: "{rounded.md}"
    padding: "7px 9px"
    height: "34px"
  button-ghost-hover:
    backgroundColor: "{colors.teal-soft}"
  button-quiet:
    backgroundColor: "{colors.sheet}"
    textColor: "{colors.ink-2}"
    rounded: "{rounded.md}"
    padding: "4px 10px"
    height: "28px"
  button-danger:
    backgroundColor: "{colors.red}"
    textColor: "{colors.on-red}"
    rounded: "{rounded.md}"
    padding: "7px 14px"
    height: "34px"
  button-icon:
    backgroundColor: "{colors.sheet}"
    textColor: "{colors.ink-2}"
    rounded: "{rounded.md}"
    size: "34px"
  input:
    backgroundColor: "{colors.sheet}"
    textColor: "{colors.ink}"
    rounded: "{rounded.sm}"
    padding: "6px 10px"
  segmented:
    backgroundColor: "{colors.sheet}"
    textColor: "{colors.ink-3}"
    rounded: "{rounded.md}"
    padding: "2px"
  segmented-active:
    backgroundColor: "{colors.ink}"
    textColor: "{colors.ground}"
    rounded: "{rounded.seg-inner}"
    padding: "3px 10px"
  chip-filter:
    backgroundColor: "transparent"
    textColor: "{colors.ink-2}"
    rounded: "{rounded.capsule}"
    padding: "2px 10px"
  chip-filter-on:
    backgroundColor: "{colors.ink}"
    textColor: "{colors.ground}"
    rounded: "{rounded.capsule}"
  stamp:
    backgroundColor: "transparent"
    textColor: "{colors.ink-2}"
    typography: "{typography.stamp}"
    rounded: "{rounded.ring}"
    padding: "2px 13px"
  count-badge:
    backgroundColor: "{colors.sienna}"
    textColor: "{colors.on-sienna}"
    rounded: "{rounded.capsule}"
    padding: "0 6px"
    height: "18px"
  rail-link-active:
    backgroundColor: "{colors.teal-soft}"
    textColor: "{colors.ink}"
    rounded: "{rounded.sm}"
    padding: "6px 10px"
  letter-sheet:
    backgroundColor: "{colors.sheet}"
    textColor: "{colors.ink}"
    typography: "{typography.letter}"
    rounded: "{rounded.sheet}"
    padding: "36px 44px"
  toast:
    backgroundColor: "{colors.ink}"
    textColor: "{colors.ground}"
    rounded: "{rounded.md}"
    padding: "9px 18px"
---

# Design System: halcyon

## Overview

**Creative North Star: "The Bench Notebook"**

halcyon is the owner's engineering pad for a job search: dated entries, cited claims, and a signature before anything leaves. The ground is a plain mist blue with no paper texture; ink is graphite indigo; one hairline separates the margin from the page. Entries are ruled rows laid directly on the ground, not cards floating above it. Headings are words sitting on rules. Chrome is deleted wherever a rule or a heading can do the work, which is why the shell reads calm at the density of a full board of ~190 applications on one page.

The palette is spent by role, not by mood. Teal signs and selects; sienna (gold at night) appears only where something waits on the owner; red appears only for errors and destruction. Everything else is ink at three strengths. A small set of details comes from the cover of Orbital's second album, whose "Halcyon + On + On" named the program: the outlined ellipse around the wordmark and the stamps, the sienna/gold pair, and one faint pencil starburst on Today. These are signatures, and they stay rare.

Dark mode is the same notebook at night: indigo ground, chalk ink, the album's gold in sienna's place. Three theme states exist (system, light, dark); an explicit choice stamps `data-theme` on `<html>` and wins everywhere, including the dashboard's shadow root, because every token lives on `:root` and crosses the shadow boundary by inheritance.

**Key Characteristics:**
- A plain mist ground with no grid or paper texture; ruled rows, never cards.
- Teal for signing and primary action, sienna/gold only for what waits, red only for errors.
- The outlined ring is a signature reserved for four things; every other tag is a coloured word.
- Workhorse system sans with tabular figures; serif only for letters and the CV; mono only for ids, paths and JSON.
- Flat colour; depth is a hairline lift on floating things and nothing else.
- One 1.6-stroke line-icon family on a 24 grid, inheriting text colour.

## Colors

A cool paper-and-ink palette with three spent accents, each bound to a single meaning; both themes hold every text pair at 4.5:1 or better (the lowest is teal on the light recess, 4.62:1).

### Primary
- **Kingfisher Teal** (`teal`; `teal-night` after dark): primary and signing actions, links, selection, the active margin entry's icon, the focus ring, the tab underline, citations. Its soft tint (`teal-soft`) is the selected-row and active-rail ground.

### Secondary
- **Burnt Sienna / Album Gold** (`sienna` by day, `gold-night` by night): only for what waits on the owner: the wordmark's ring, the "Waits on you" count, the counts in the margin, the stale-store banner's icon and tint (`sienna-soft`), a new candidate, a conflict question, a proposal that needs an answer, and the Today starburst. The build darkened the contract's breast orange (#c2531c) to this sienna to hold 4.5:1 on every ground.

### Tertiary
- **Red Pencil** (`red`; `red-night`): errors, invalid fields, failed pushes, destructive buttons. Nothing decorative.

### Neutral
- **Mist Pad** (`ground`): the page, the margin rail, side columns and toolbars. **Indigo Night** (`ground-night`) in dark.
- **Laid Sheet** (`sheet`): inputs, popovers, hover ground of ledger rows, the CV preview and letters laid on the pad.
- **Recess** (`sunk`): tracks, code, quiet hover in the rail.
- **Graphite Ink** (`ink`, `ink-2`, `ink-3`): primary text and the 2px header rule; secondary text and roles; hints, dates, meta, and anything at rest or empty. Night inks are chalk (`ink-night` family).
- **Rules** (`rule`, `rule-strong`): hairlines between ledger rows; heading rules, side-column borders, bordered-button outlines.
- **Paper** (`paper`): the Design tab's print sheet, always white with the chosen ink regardless of theme.

### Stage and state words
Each application stage has its own ink (`st-submitted` through `st-submit-blocked`, with night pairs); `st-offer` shares sienna and `st-acknowledged` shares teal. `ok`, `warn` and `info` (with soft grounds) colour verdict and confidence words. These colours only ever repeat a word; they never stand alone.

### Named Rules
**The One Meaning Per Accent Rule.** Teal acts, sienna waits, red fails. If a sienna element does not name something the owner must do, it is wrong.

**The Empty Drops To Ink-3 Rule.** A stage or count with nothing in it drops its label and number to `ink-3`, so a coloured count always means something is there.

**The Word Carries It Rule.** State is a word first; colour, ring and icon only repeat it.

## Typography

**Display Font:** system UI sans (`ui-sans-serif, system-ui, -apple-system, Segoe UI, Inter, Roboto`)
**Body Font:** the same system sans, tabular figures on throughout
**Label/Mono Font:** `ui-monospace, SF Mono, JetBrains Mono, Menlo, Consolas`; serif `ui-serif, Georgia, Iowan Old Style` for letters and the CV only

**Character:** a workhorse sans set in sentence case, with weight and size doing the hierarchy that colour does elsewhere. The book face appears only where the artifact is a document someone else will read.

### Hierarchy
- **Display** (650, 28px, 1.2, -0.02em): Today's dated header ("Friday 4 December"); 23px at phone width.
- **Headline** (650, 22px, 1.2): every other page title, over a hairline; 24px for one application's name; 19px at phone width.
- **Numeral** (300, 34px, 1): the large tabular counts in the stage strip and board column heads (32px on the board, 24-28px at phone width). Light weight so the numbers read as figures, not shouts.
- **Title** (650, 15px; 16px on Today): ruled section headings. **Title-urgent** (680, 18px) is the top of the urgency ramp.
- **Body** (400, 14.5px, 1.55): the app. The dashboard runs at 14px/1.5. Reading text caps at 68-78ch.
- **Label** (600, 12.5px): gutters, field labels, meta, rail group names, sentence case.
- **Stamp** (650, 11.5px, 18px line): stage and status words.
- **Mono** (11.5px; 12.5px in JSON textareas): store revision, record keys, field paths, citations, JSON diffs.
- **Letter** (serif 400, 15.5px, 1.65): a cover letter laid as a sheet.

### Named Rules
**The Urgency Ramp Rule.** Urgency is weight and size, never colour: the most urgent entry is 18px/680 with an ink gutter, the next 15px/600, the rest 14px/520 with the lowest stepping down to `ink-2`.

**The Three Faces Rule.** Sans for the instrument, serif only for letters and the CV document, mono only for ids, paths and JSON. A serif or mono anywhere else is a mistake.

## Layout

A fixed two-column frame: the margin rail (212px) on the left and the page on the right; only the page scrolls. The rail carries the kingfisher mark (52px, 34px in the phone strip) and ringed wordmark, icon-and-label entries in groups ("Search", "CVs"), counts as bare sienna numbers, and the store revision plus the shortcuts key at its foot. Its right edge is the frame's one vertical line: a 1px `rule` hairline. The contract specified 200px; the build settled at 212px.

The page ground is plain `ground`; views lay ruled content on it. The page head is a 68px strip closed by a 1px `rule` hairline, holding the title, Today's entry line (revision, last write), page tools and the theme toggle at the right. Page gutters are 32px (16px at phone width). Today's body caps at 880px with 38px between sections; reading views cap at 800px, one application at 1020px. Side columns for queues, topics, records and design controls sit at 248-340px with a `rule-strong` hairline on their right.

Ledger rows use 12px vertical padding (16px for the most urgent), separated by `rule` hairlines; Today's waits row has a 150px kind gutter, the news row a 104px date and 132px event column. The stage strip runs seven equal cells divided by hairlines.

Responsive: at 1180px side columns narrow and the stage strip wraps to four. At 820px the rail becomes a horizontal strip of icon-over-label links with a teal bottom rule, the wordmark and foot hide, every side column drops, rows collapse to one reading column, the stage strip becomes two columns and the board stacks its stages vertically. Coarse pointers raise controls to 40px (44px in the dashboard).

The EN/ES switch exists only in the Preview and Design toolbars; it switches CV content language. The interface itself is English.

### Named Rules
**The No Paper Texture Rule.** The owner rejected the notebook look (2026-12-04): no graph-paper grid, no double margin rule, no ruled-paper ground. Only the real documents (CV, letters, print preview) look like paper.

## Elevation & Depth

Flat by default. Depth is tonal (pad, sheet, recess) and structural (rules). The only shadow is a hairline lift on things that genuinely float above the page: the new-view popover, the toast and the shortcuts dialog. The Design tab's print paper carries a slightly deeper sheet shadow because it simulates a physical page on the desk; that exception stays inside the Design stage.

### Shadow Vocabulary
- **Hairline lift** (`box-shadow: 0 1px 0 rgb(29 42 58 / 0.08), 0 3px 8px rgb(29 42 58 / 0.08)`; night `0 1px 0 rgb(0 0 0 / 0.35), 0 3px 8px rgb(0 0 0 / 0.3)`): popovers, toast, dialog.
- **Paper sheet** (`box-shadow: 0 1px 2px rgb(0 0 0 / 0.12), 0 4px 12px rgb(0 0 0 / 0.1)`): the Design tab's print paper only.
- **Key cap** (`box-shadow: inset 0 -1px 0 var(--rule-strong)`): kbd.

### Named Rules
**The No Cards Rule.** Entries are ruled rows on the pad. Nothing in a list gets a border box, a fill, or a shadow at rest; hover lays `sheet` under the row.

## Shapes

Gently curved controls (8px) and fields (6px); rows hovered at 4px; sheets (CV, letters, posting text, embedded PDF) nearly square at 2px, like paper. Filter chips and the count badge are full capsules. The ring is a true ellipse (`border-radius: 50%`) with a 1.5px currentColor stroke (1.6px on the wordmark), and it is the system's one ornamental shape. Rules are 1px hairlines between rows, 1px `rule-strong` under headings, and 2px ink under the board column heads only; the page head closes with a 1px hairline.

Icons are one family on a 24-unit grid, 1.6 stroke, round caps and joins, no fill except where a shape is the meaning (the theme's half disc). They render at 18px, 16px in buttons, 15px small, and inherit the text colour.

## Components

### Buttons
Solid primary, bordered secondary, ghost, quiet, danger: the owner's earlier evaluation console, kept.
- **Shape:** gently curved (8px), 34px tall, 13px/600 label, 7px gap to a 16px icon.
- **Primary:** teal fill, `on-teal` text. Used once per decision, on the most urgent entry's "Review & sign".
- **Secondary (default):** `sheet` fill with a `rule-strong` border and ink text.
- **Ghost:** transparent, teal text, `teal-soft` ground on hover. **Quiet:** 28px, 12px text, `ink-2` on a `rule` border, for row actions. **Danger:** red fill. **Icon:** 34px square, `ink-2`.
- **Hover / Active:** border steps to `ink-3` and brightness to 0.985 (primary and danger brighten to 1.08); press drops to 0.95 brightness and a 0.5px downward nudge, both in 130ms. No transform under reduced motion. Disabled at 50% opacity.

### Chips
- **Filter chip:** a capsule with a `rule` border and `ink-2` text; on, it fills with ink, flips text to `ground`, and goes to 600 weight, so "on" reads by fill and weight. Facet chips carry a count in `ink-3` and fade to 45% at zero.
- **Tags:** a tag is a coloured word at 11.5px/650 with no border and no fill (stage events on Today, question kinds, proposal states, candidate states, verdicts).

### Stamps (signature)
The album ring: an outlined ellipse in currentColor, 1.5px, 2px 13px padding, the word inside. It is reserved for exactly four things: the wordmark, the "Waits on you" count, an application's stage stamp (a draft stage uses a dotted ring), and the CV status pill. Long verdict sentences drop the ring and read as a line of coloured text.

### Count badge
A sienna capsule (gold at night), 18px tall, 11px/700 tabular. In the margin it sheds the fill and becomes a bare sienna number.

### Cards / Containers
There are none in the list sense. Sheets are the container: `sheet` ground, 1px `rule` border, 2px corners, generous padding (CV 48px 56px; letters 36px 44px), used for documents laid on the pad.

### Inputs / Fields
- **Style:** `sheet` ground, 1px border of `ink-3` mixed 70% into `sheet` (3.3:1 light, 4.1:1 dark: a field's edge must hold 3:1, so `rule` stays for dividers; hover goes to full `ink-3`), 6px corners, 13.5px text, 6px 10px padding. Selects keep a drawn chevron so they never read as text fields.
- **Focus:** border turns teal; keyboard focus everywhere is a 2px teal outline at 2px offset.
- **Error / Disabled:** `aria-invalid` turns the border red; disabled at 50%.
- **Citations** sit next to the value they qualify, in teal mono.

### Segmented control
A 2px-padded track on `sheet` with a `rule` border; the active segment fills ink with `ground` text. Used for Board/List, Paper/LaTeX/PDF and the CV-content EN/ES switch.

### Navigation
The margin rail: 14px/520 `ink-2` entries with `ink-3` icons; hover lays `sunk`; the current page lays `teal-soft`, goes to 650 and turns its icon teal. Tabs inside one application are text with a 2px teal underline when selected. At phone width the rail becomes a top strip.

### Ruled title
A heading is a word on a rule: 15px/650 ink over a 1px `rule-strong` line, an optional right-aligned aside in 12.5px `ink-3`. No label above it, no box around it.

### Starburst (signature)
A few faint pencil strokes after the album cover's star, drawn in sienna (gold at night) at 16% opacity (12% at night), in the empty margin right of Today's ledger. Shown only at 1400px and wider so it never sits behind text. It draws itself arm by arm once per session (the `halcyon-star` sessionStorage key) over 1100ms with 160ms staggers; under reduced motion it is static. It is the one decoration.

### The Breathing Mark
The rail's kingfisher is the only thing that moves at rest: the bird rides a slow swell and tips a couple of degrees (6s), the three mist bands drift against each other (11 to 13s), the water glints slide and fade (9s) and the sun swells and dims (11s), each three to five pixels of travel at 52px. It is visible when you look and never pulls at the eye. Under reduced motion it does not animate at all (an infinite loop must not be sped up to 1ms, which would flicker). The favicon (`favicon.svg`, `favicon.ico`) and the 180px `apple-touch-icon.png` are the same drawing, still.

## Do's and Don'ts

### Do:
- **Do** lay entries as ruled rows with `rule` hairlines and headings as words on a `rule-strong` line.
- **Do** spend teal on signing, primary action, selection and focus; sienna (gold at night) only on what waits on the owner; red only on errors and destructive actions.
- **Do** drop empty stages and zero counts to `ink-3`.
- **Do** show state as a word; let colour, ring or icon repeat it.
- **Do** express urgency through weight and size (18px/680, 15px/600, 14px/520).
- **Do** keep every token on `:root` so one `data-theme` toggle restyles the app and the dashboard shadow root together; keep base.css free of `url()` and `@import`, since a companion site serves it publicly.
- **Do** draw new icons in the one family: 24 grid, 1.6 stroke, round caps, currentColor.
- **Do** hold every text pair at 4.5:1 or better in both themes.

### Don't:
- **Don't** put the ring on anything beyond the wordmark, the waits count, an application's stage stamp and the CV status pill.
- **Don't** build cards, KPI tiles, kanban cards or filled badges; the board is a ruled ledger.
- **Don't** use sienna or gold for decoration, emphasis or brand colour.
- **Don't** set UI text in serif or mono outside letters, the CV document, ids, paths and JSON.
- **Don't** bring back a grid, graph-paper or ruled-paper texture on any ground.
- **Don't** add gradients, glows or shadows beyond the hairline lift on floating layers.
- **Don't** add motion beyond state transitions, the once-per-session starburst and the breathing mark.
- **Don't** put a language switch anywhere except the Preview and Design toolbars.
