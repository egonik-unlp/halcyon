---
version: 1
slug: "ui-index-html"
primary_target: "ui/index.html"
related_targets: ["ui/app.css","ui/dashboard.css"]
---

# Surface brief: halcyon local web UI

Scope: the whole local app served by `halcyon ui` (ui/): Today (new home), Applications (board, list,
one application's package), Candidates, Inbox, Databank (every record, read-only), CVs (Reconcile, Edit,
Design, Preview), Voice.
Mode: Operate. Many short check-ins a day; must keep the calm. English UI, bilingual content.
Task first: what waits on the owner, then where every application stands, then the CVs.
Constraints: plain HTML/CSS/ES modules embedded in Go; behaviour, ARIA, keyboard shortcuts and hash
routes kept; WCAG AA in light and dark; explicit theme choice wins everywhere (the Dashboard shadow root
included); another session edits ui/inbox_voice.js, ui/topbar.js and internal/ui handlers.

## Direction contract

THESIS: halcyon is the owner's bench notebook for a job search: dated entries, cited claims, and a
signature before anything leaves. It refuses the SaaS shell of KPI tiles, kanban cards and badges.

OWN-WORLD: engineering-pad paper in the icon's mist blue (#eef2f3) with a faint 24px grid only on the page
ground; graphite/indigo ink (#1d2a3a); one ruled margin line in kingfisher teal separating the margin rail
from the page; entries are ruled rows, not cards; status as outlined rubber stamps; teal (#1f6f8b) for
signing and primary actions, breast orange (#c2531c) only for what waits on the owner, red pencil
(#b0392a) only for errors. Workhorse system sans, tabular figures; mono only for ids. 1.6px line icons
in the margin and on actions. Flat colour, no gradients, glows or shadows beyond a hairline lift. Dark:
the same notebook at night, indigo ground (#121a24), chalk ink.
Raises: one fixed urgency ramp (weight and size, not colour) from Star Atlas; density courage (the whole
board on one page, looked-at entries marked) from the Convention Catalog; chrome deleted, rules and
headings do the work, from Metro; flat unmodulated colour from the Garden Map.

STORY: the owner opens halcyon, sees today's dated page, reads what waits on them ranked by urgency,
signs or confirms in place, glances at what changed since the last look, and leaves in under a minute;
for longer sessions the margin leads to the board, the inbox and the CV bench.

FIRST VIEWPORT: margin rail (200px) left with the kingfisher mark, icon+label entries and the store
revision at its foot; the page: a dated header ("Thursday, 4 December", entry and revision at right) over
a 2px ink rule; "Waits on you" ruled entries with a 150px kind gutter, title weight by urgency, the
primary "Review & sign" on the most urgent; "Since your last look" dated rows with stamps; "Where
everything stands" as a ruled stage strip with large tabular counts. EN/ES and theme sit top-right.

FORM: The Bench Notebook, position 4 of my ordered list; seed key 0992ae9e.

FINISH: unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance
