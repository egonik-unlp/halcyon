/**
 * Design mode: how a CV looks, rather than what it says.
 *
 * Every control here writes one field of the `styles` record belonging to the
 * view in focus — an ordinary `__custom__` decision at `styles/<key>/<field>`,
 * exactly like any edit in the Edit tab, revertable the same way. So a look is
 * data in the databank, not a setting hidden in a config file, and each CV can
 * be set differently without disturbing the others.
 *
 * Three things show the same style: the **paper**, an approximation rendered by
 * the same CV renderer the Preview tab uses; the **LaTeX** the export writes;
 * and the **PDF**, if a TeX engine is installed. The paper is for iterating —
 * it redraws on every keystroke — and the PDF is the truth.
 */

import {
  api,
  currentView,
  el,
  lang,
  render,
  renderCV,
  setState,
  state,
  t,
  toast,
} from "./app.js";
import { icon } from "./icons.js";

/* -------------------------------------------------------------- the panel -- */

let mode = "paper";
/** The last generated source, so "Copy .tex" needs no round trip. */
let source = "";
let sourceFor = null;
let pending;

const $ = (sel) => document.querySelector(sel);

/** The style record of the view in focus, or null if it has none yet. */
function styleOf() {
  return (state?.styles ?? []).find((s) => s.view === currentView) ?? null;
}

/** Style with the defaults filled in — what the paper and LaTeX actually use. */
function effectiveStyle() {
  return { ...(state?.defaultStyle ?? {}), ...(styleOf() ?? {}) };
}

/* ------------------------------------------------------------ the controls -- */

/**
 * How the rail is divided, and how each field is best asked about.
 *
 * The field *names* and their legal values come from the schema
 * (`state.spec.styles`); this only decides grouping, wording and which control
 * suits which question. A field in the schema but missing here still appears,
 * under "More" — nothing can hide by being forgotten.
 */
const GROUPS = [
  {
    title: "Page",
    note: "The sheet, and how much air the document gets on it.",
    fields: [
      { name: "paper" },
      { name: "margin", control: "slider", unit: "mm", step: 1 },
      { name: "baseFontSize", label: "Body size" },
      { name: "density", help: "Spacing between entries, sections and bands." },
      { name: "justify", label: "Justify body text" },
      { name: "pageNumbers", label: "Page numbers" },
      {
        name: "footerNote",
        label: "Footer note",
        control: "text",
        placeholder: "Nothing",
        help: "Small print at the foot of the first page.",
      },
    ],
  },
  {
    title: "Typography",
    note: "One body face, and how far the headings depart from it.",
    fields: [
      { name: "typeface", control: "typeface" },
      { name: "headingTypeface", label: "Headings in" },
      { name: "entryTitleStyle", label: "Entry titles" },
    ],
  },
  {
    title: "Colour",
    note: "Two colours: the ink, and one accent everything else is drawn from.",
    fields: [
      { name: "accentColor", control: "color", label: "Accent" },
      { name: "inkColor", control: "color", label: "Ink" },
      { name: "colorHeadings", label: "Headings in the accent" },
      { name: "colorLinks", label: "Links in the accent" },
    ],
  },
  {
    title: "Masthead",
    note: "The name block at the top.",
    fields: [
      { name: "mastheadAlign", label: "Alignment" },
      { name: "nameSize", label: "Name size" },
      { name: "nameCase", label: "Name case" },
      { name: "showHeadline", label: "Show the headline" },
      { name: "contactLayout", label: "Contact details" },
      { name: "mastheadRule", label: "Rule underneath" },
    ],
  },
  {
    title: "Headings",
    note: "Section titles, and the bands the view groups them into.",
    fields: [
      { name: "sectionCase", label: "Case" },
      { name: "sectionRule", label: "Decoration" },
      { name: "sectionAlign", label: "Alignment" },
      { name: "showGroupBands", label: "Print group bands" },
      {
        name: "pageBreakBeforeGroups",
        label: "Each band on a new page",
        when: (s) => s.showGroupBands,
      },
    ],
  },
  {
    title: "Entries",
    note: "Every dated record — jobs, appointments, degrees, courses.",
    fields: [
      { name: "entryLayout", label: "Dates", control: "stack" },
      {
        name: "dateColumnWidth",
        label: "Column width",
        control: "slider",
        unit: "mm",
        step: 1,
        when: (s) => s.entryLayout === "date-column",
      },
      { name: "dateFormat", label: "Date format" },
      { name: "entryBullets", label: "Bullets" },
      { name: "technologies", label: "Technology lists" },
    ],
  },
  {
    title: "Publications",
    fields: [
      {
        name: "publicationOrder",
        label: "Order",
        control: "stack",
        help:
          "“As arranged” keeps the order the section itself sets — which is how a " +
          "hand-picked list of three stays hand-picked. The others sort by year.",
      },
      {
        name: "publicationNumbering",
        label: "Numbering",
        control: "stack",
        help:
          "Counting down pairs with “newest first”, which is what gives the newest " +
          "work the highest number; counting up pairs with “oldest first”.",
      },
      { name: "publicationTitleStyle", label: "Titles" },
      { name: "emphasizeSelf", label: "Your name in bold" },
    ],
  },
  {
    title: "Skills",
    fields: [{ name: "skillsLayout", label: "Layout" }],
  },
  {
    title: "Organisation",
    note: "What print does with what the screen folds away.",
    fields: [
      {
        name: "collapsedSections",
        label: "Folded sections",
        control: "stack",
        help: "Sections the view marks collapsed — long, repetitive blocks.",
      },
      {
        name: "sectionNotes",
        label: "Section ledes",
        help: "The line under a heading, where a section has one.",
      },
    ],
  },
];

/** Wording for enum values, keyed `field.value`. Anything missing is humanised. */
const OPTION_LABELS = {
  "paper.a4": "A4",
  "paper.letter": "US Letter",
  "baseFontSize.10pt": "10 pt",
  "baseFontSize.11pt": "11 pt",
  "baseFontSize.12pt": "12 pt",
  "headingTypeface.match": "The body face",
  "headingTypeface.sans": "Sans, against it",
  "headingTypeface.serif": "Serif, against it",
  "pageNumbers.none": "None",
  "pageNumbers.plain": "Centred number",
  "pageNumbers.with-name": "Name and number",
  "nameCase.normal": "As written",
  "nameCase.smallcaps": "Small caps",
  "nameCase.uppercase": "UPPERCASE",
  "sectionCase.normal": "As written",
  "sectionCase.smallcaps": "Small caps",
  "sectionCase.uppercase": "UPPERCASE",
  "nameSize.modest": "Modest",
  "nameSize.large": "Large",
  "nameSize.display": "Display",
  "contactLayout.inline": "One line",
  "contactLayout.stacked": "One per line",
  "contactLayout.two-column": "Two columns",
  "mastheadRule.none": "None",
  "mastheadRule.thin": "Hairline",
  "mastheadRule.thick": "Heavy",
  "mastheadRule.accent": "Accent",
  "sectionRule.none": "None",
  "sectionRule.underline": "Accent underline",
  "sectionRule.rule": "Hairline",
  "sectionRule.band": "Filled band",
  "entryLayout.date-column": "Down a margin column",
  "entryLayout.date-right": "Right of the title",
  "entryLayout.date-inline": "In the subtitle",
  "dateFormat.month-year": "May 2024",
  "dateFormat.year": "2024",
  "dateFormat.numeric": "05/2024",
  "entryTitleStyle.bold": "Bold",
  "entryTitleStyle.smallcaps": "Small caps",
  "entryTitleStyle.italic": "Italic",
  "entryTitleStyle.plain": "Plain",
  "entryBullets.none": "None",
  "entryBullets.dot": "Dot",
  "entryBullets.dash": "Dash",
  "entryBullets.rule": "Hairline between",
  "technologies.inline": "Run into a line",
  "technologies.tagged": "As tags",
  "technologies.hidden": "Leave out",
  "publicationOrder.as-arranged": "As arranged",
  "publicationOrder.newest-first": "Newest first",
  "publicationOrder.oldest-first": "Oldest first",
  "publicationNumbering.none": "None",
  "publicationNumbering.numbered": "1, 2, 3 down the page",
  "publicationNumbering.reverse-numbered": "n … 1 down the page",
  "publicationTitleStyle.italic": "Italic",
  "publicationTitleStyle.quoted": "“Quoted”",
  "publicationTitleStyle.plain": "Plain",
  "skillsLayout.inline": "One line per group",
  "skillsLayout.columns": "Two columns",
  "skillsLayout.table": "Aligned table",
  "collapsedSections.expand": "Print in full",
  "collapsedSections.summarize": "Shrink to a count",
  "collapsedSections.omit": "Leave off this CV",
  "sectionNotes.print": "Print",
  "sectionNotes.omit": "Leave out",
  "mastheadAlign.left": "Left",
  "mastheadAlign.center": "Centred",
  "sectionAlign.left": "Left",
  "sectionAlign.center": "Centred",
  "density.compact": "Compact",
  "density.normal": "Normal",
  "density.airy": "Airy",
};

function optionLabel(field, value) {
  return OPTION_LABELS[`${field}.${value}`] ?? value.replace(/-/g, " ");
}

/** "dateColumnWidth" -> "Date column width" */
function humanize(name) {
  return name.replace(/([a-z])([A-Z])/g, "$1 $2").replace(/^./, (c) => c.toUpperCase());
}

/**
 * Whole looks, in one click.
 *
 * A preset is nothing but a batch of the same field writes the controls make —
 * a starting point to pull apart, not a mode the CV is locked into.
 */
const PRESETS = [
  {
    label: "Scholar",
    note: "Palatino, dates in the margin, small caps, numbered publications.",
    fields: {
      typeface: "palatino",
      headingTypeface: "match",
      baseFontSize: "11pt",
      margin: 22,
      density: "compact",
      justify: true,
      accentColor: "#7a2230",
      colorHeadings: false,
      colorLinks: false,
      mastheadAlign: "center",
      nameCase: "smallcaps",
      nameSize: "large",
      mastheadRule: "thin",
      sectionCase: "smallcaps",
      sectionRule: "underline",
      entryLayout: "date-column",
      dateColumnWidth: 26,
      entryBullets: "none",
      technologies: "hidden",
      publicationNumbering: "reverse-numbered",
      publicationTitleStyle: "italic",
      skillsLayout: "table",
      pageNumbers: "with-name",
      collapsedSections: "expand",
    },
  },
  {
    label: "Modern",
    note: "Source Sans, accent rules, technologies as tags.",
    fields: {
      typeface: "source-sans",
      headingTypeface: "match",
      baseFontSize: "11pt",
      margin: 18,
      density: "normal",
      justify: false,
      accentColor: "#b03052",
      colorHeadings: true,
      colorLinks: true,
      mastheadAlign: "left",
      nameCase: "normal",
      nameSize: "large",
      mastheadRule: "accent",
      sectionCase: "uppercase",
      sectionRule: "rule",
      entryLayout: "date-right",
      entryBullets: "none",
      technologies: "tagged",
      publicationNumbering: "none",
      publicationTitleStyle: "italic",
      skillsLayout: "columns",
      pageNumbers: "none",
      collapsedSections: "summarize",
    },
  },
  {
    label: "Compact",
    note: "Everything tightened, folded sections left off — for one page.",
    fields: {
      typeface: "libertine",
      headingTypeface: "match",
      baseFontSize: "10pt",
      margin: 16,
      density: "compact",
      justify: false,
      nameSize: "modest",
      mastheadRule: "thin",
      sectionCase: "uppercase",
      sectionRule: "underline",
      entryLayout: "date-inline",
      dateFormat: "year",
      entryBullets: "dot",
      technologies: "inline",
      showGroupBands: false,
      publicationNumbering: "none",
      skillsLayout: "inline",
      pageNumbers: "none",
      collapsedSections: "omit",
    },
  },
  {
    label: "Official",
    note: "Times, banded headings, numeric dates — like a form.",
    fields: {
      typeface: "times",
      headingTypeface: "sans",
      baseFontSize: "10pt",
      margin: 18,
      density: "compact",
      justify: false,
      accentColor: "#2f4f6b",
      colorHeadings: true,
      colorLinks: false,
      nameCase: "uppercase",
      nameSize: "modest",
      showHeadline: false,
      contactLayout: "two-column",
      mastheadRule: "thick",
      sectionCase: "uppercase",
      sectionRule: "band",
      entryLayout: "date-column",
      dateColumnWidth: 30,
      dateFormat: "numeric",
      technologies: "hidden",
      publicationNumbering: "numbered",
      publicationTitleStyle: "plain",
      skillsLayout: "table",
      pageNumbers: "with-name",
      collapsedSections: "expand",
    },
  },
];

/* ------------------------------------------------------------------- save -- */

async function saveStyle(fields) {
  const style = styleOf();
  if (!style) return;
  const paths = Object.fromEntries(
    Object.entries(fields).map(([name, value]) => [`styles/${style.key}/${name}`, value]),
  );
  try {
    setState(await api("/api/fields", "PUT", { fields: paths }));
    refreshPaper();
    syncAvailability();
    queueSource();
  } catch (error) {
    toast(error.message);
  }
}

/* --------------------------------------------------------- the arrangement -- */

/**
 * The running order of the CV, and how much of each block it shows.
 *
 * This is the one part of the rail that edits the *view* rather than the style:
 * a section's `order`, its `limit`, and whether it is on this CV at all. It lives
 * here because reordering is a question you ask while looking at the document,
 * and the answer belongs to this CV alone — no other view moves.
 */
function structureOf() {
  const doc = state.full ?? state.cv;
  const sections = (doc.sections ?? [])
    .filter((s) => s.view === currentView)
    .sort((a, b) => a.order - b.order);
  const groups = (doc.groups ?? [])
    .filter((g) => g.view === currentView)
    .sort((a, b) => a.order - b.order);
  return { doc, sections, groups };
}

/**
 * How many records a section would draw, and how many it actually shows.
 *
 * `include` / `exclude` are the view's own choice of records and count as part of
 * the block; `limit` is what this panel adjusts, so it is reported separately.
 */
function countsFor(section, doc) {
  let available = 0;
  for (const name of section.contains ?? []) {
    const data = doc[name];
    if (data === undefined) continue;
    if (!Array.isArray(data)) {
      available += 1;
      continue;
    }
    let records = data;
    if (section.include?.length) {
      records = section.include.map((k) => data.find((r) => r.key === k)).filter(Boolean);
    }
    if (section.exclude?.length) {
      const out = new Set(section.exclude);
      records = records.filter((r) => !out.has(r.key));
    }
    available += records.length;
  }
  const shown = section.limit === undefined ? available : Math.min(section.limit, available);
  return { available, shown };
}

/** Renumber a list of records 1..n, writing only what moved. */
async function renumber(collection, keys) {
  const fields = {};
  keys.forEach((key, i) => {
    fields[`${collection}/${key}/order`] = i + 1;
  });
  try {
    setState(await api("/api/fields", "PUT", { fields }));
  } catch (error) {
    toast(error.message);
  }
}

/** Move one item within its own list of siblings. */
async function move(collection, siblings, key, delta) {
  const keys = siblings.map((s) => s.key);
  const at = keys.indexOf(key);
  const to = at + delta;
  if (at === -1 || to < 0 || to >= keys.length) return;
  keys.splice(to, 0, ...keys.splice(at, 1));
  await renumber(collection, keys);
  renderRail();
  refreshPaper();
  queueSource();
}

async function setLimit(section, limit) {
  const path = `sections/${section.key}/limit`;
  try {
    setState(
      await api(
        "/api/field",
        "PUT",
        limit === null ? { path, omit: true } : { path, value: limit },
      ),
    );
    renderRail();
    refreshPaper();
    queueSource();
  } catch (error) {
    toast(error.message);
  }
}

async function setSectionShown(section, shown) {
  try {
    setState(
      await api("/api/field", "PUT", {
        path: `sections/${section.key}/visibility`,
        value: shown ? "public" : "private",
      }),
    );
    renderRail();
    refreshPaper();
    queueSource();
  } catch (error) {
    toast(error.message);
  }
}

function arrangementPanel() {
  const { doc, sections, groups } = structureOf();
  const box = el("section", "design-group");
  box.append(el("h3", "design-group-title", "Arrangement"));
  box.append(
    el(
      "p",
      "design-group-note",
      "The running order of this CV, and how many entries each block shows. " +
        "Only this CV is affected.",
    ),
  );

  const list = el("div", "arrange");
  const rows = (within, siblings) => {
    for (const section of siblings) {
      list.append(sectionRow(section, siblings, doc));
      if (section.contains?.includes("metrics")) list.append(metricsPicker(section, doc));
    }
    void within;
  };

  rows(null, sections.filter((s) => !s.group));

  for (const group of groups) {
    const mine = sections.filter((s) => s.group === group.key);
    list.append(groupRow(group, groups, mine.length));
    rows(group, mine);
  }

  if (!sections.length) {
    list.append(
      el("p", "empty", "This CV has no sections yet — the Edit tab turns categories on."),
    );
  }
  box.append(list);
  return box;
}

function moveButtons(collection, siblings, key) {
  const wrap = el("div", "arrange-move");
  const at = siblings.findIndex((s) => s.key === key);
  for (const [delta, glyph, title] of [
    [-1, "up", "Move up"],
    [1, "down", "Move down"],
  ]) {
    const btn = el("button", "arrange-btn");
    btn.append(icon(glyph, { cls: "icon-sm" }));
    btn.setAttribute("aria-label", title);
    btn.title = title;
    btn.disabled = delta === -1 ? at <= 0 : at === siblings.length - 1;
    btn.onclick = () => move(collection, siblings, key, delta);
    wrap.append(btn);
  }
  return wrap;
}

function groupRow(group, groups, count) {
  const row = el("div", "arrange-row is-band");
  row.append(moveButtons("groups", groups, group.key));
  const text = el("div", "arrange-text");
  text.append(el("span", "arrange-title", t(group.label)));
  text.append(el("span", "arrange-sub", `${count} section${count === 1 ? "" : "s"}`));
  row.append(text);
  return row;
}

function sectionRow(section, siblings, doc) {
  const hidden = section.visibility !== "public";
  const { available, shown } = countsFor(section, doc);

  const row = el("div", `arrange-row${hidden ? " is-off" : ""}${section.group ? " is-nested" : ""}`);
  row.append(moveButtons("sections", siblings, section.key));

  const text = el("div", "arrange-text");
  text.append(el("span", "arrange-title", t(section.label)));
  text.append(el("span", "arrange-sub", (section.contains ?? []).join(", ")));
  row.append(text);

  /* how many of them */
  const limit = el("div", "arrange-limit");
  const all = section.limit === undefined;
  const allBtn = el("button", `arrange-all${all ? " is-on" : ""}`, "All");
  allBtn.title = `Show every entry (${available})`;
  allBtn.onclick = () => setLimit(section, all ? Math.max(1, Math.min(3, available)) : null);
  limit.append(allBtn);

  if (!all) {
    const input = el("input", "input arrange-n");
    input.type = "number";
    input.min = "1";
    input.max = String(Math.max(available, 1));
    input.value = String(section.limit);
    input.title = `Show at most this many of ${available}`;
    input.onchange = () => {
      const n = Number(input.value);
      if (!Number.isInteger(n) || n < 1) {
        toast("A limit is a whole number of entries, or “All”");
        return;
      }
      setLimit(section, n);
    };
    limit.append(input);
  }
  limit.append(el("span", "arrange-count", all ? `${available}` : `of ${available}`));
  row.append(limit);

  /* on this CV at all */
  const eye = el("button", "arrange-btn arrange-eye");
  eye.append(icon(hidden ? "hidden" : "preview", { cls: "icon-sm" }));
  eye.setAttribute("aria-label", hidden ? "Off this CV: show it" : "On this CV: leave it out");
  eye.title = hidden ? "Off this CV — click to show" : "On this CV — click to leave it out";
  eye.onclick = () => setSectionShown(section, hidden);
  row.append(eye);

  void shown;
  return row;
}

/** The counts a metrics section shows without an `include` (the LaTeX export does the same). */
const DEFAULT_METRICS = ["journalPublications", "congressPresentations", "teachingYears", "researchYears"];

/**
 * A count's value and whether halcyon computed it: the databank's value when it has one (from a source,
 * or computed, as its provenance says), else what the records would give if the section asked for it.
 */
function metricValue(name, doc) {
  const derived = (state.derived ?? []).find((d) => d.name === name);
  const own = doc.metrics?.[name];
  if (typeof own === "number") {
    return { value: own, derived: state.provenance?.[`metrics/main/${name}`] === "derived" };
  }
  return derived ? { value: derived.value, derived: true } : { value: null, derived: false };
}

function metricLabel(name) {
  return state.words?.[lang]?.metrics?.[name] ?? humanize(name);
}

async function setInclude(section, names) {
  const path = `sections/${section.key}/include`;
  try {
    setState(await api("/api/field", "PUT", names.length ? { path, value: names } : { path, omit: true }));
    renderRail();
    refreshPaper();
    queueSource();
  } catch (error) {
    toast(error.message);
  }
}

/**
 * Which counts a metrics section shows, and in what order: its `include`, chosen like any section's.
 * Each count says its value and, when halcyon computed it from the records, "derived" in words.
 */
function metricsPicker(section, doc) {
  const box = el("div", "arrange-metrics");
  const chosen = section.include ?? [];
  box.append(el("span", "arrange-sub", "Counts shown"));

  const describe = (name) => {
    const { value, derived } = metricValue(name, doc);
    const bits = [value === null ? "no value: not printed" : String(value)];
    if (derived && value !== null) bits.push("derived");
    return bits.join(" · ");
  };

  if (!chosen.length) {
    const shown = DEFAULT_METRICS.filter((n) => metricValue(n, doc).value !== null && typeof doc.metrics?.[n] === "number");
    box.append(
      el(
        "p",
        "design-group-note",
        "No counts chosen: this section prints the standard ones that have a value" +
          (shown.length ? ` (${shown.map(metricLabel).join(", ")})` : " (none yet)") +
          ". Add counts to choose which, and in what order.",
      ),
    );
  }

  const list = el("ol", "metrics-list");
  chosen.forEach((name, i) => {
    const item = el("li", "metrics-item");
    const text = el("span", "metrics-text");
    text.append(el("span", "arrange-title", metricLabel(name)), el("span", "arrange-sub", describe(name)));
    item.append(text);
    for (const [delta, glyph, title] of [
      [-1, "up", "Move up"],
      [1, "down", "Move down"],
    ]) {
      const btn = el("button", "arrange-btn");
      btn.append(icon(glyph, { cls: "icon-sm" }));
      btn.setAttribute("aria-label", `${title}: ${metricLabel(name)}`);
      btn.title = title;
      btn.disabled = delta === -1 ? i === 0 : i === chosen.length - 1;
      btn.onclick = () => {
        const next = [...chosen];
        next.splice(i + delta, 0, ...next.splice(i, 1));
        setInclude(section, next);
      };
      item.append(btn);
    }
    const remove = el("button", "arrange-btn");
    remove.append(icon("x", { cls: "icon-sm" }));
    remove.setAttribute("aria-label", `Remove ${metricLabel(name)}`);
    remove.title = "Remove";
    remove.onclick = () => setInclude(section, chosen.filter((n) => n !== name));
    item.append(remove);
    list.append(item);
  });
  if (chosen.length) box.append(list);

  const left = (state.metrics ?? []).filter((n) => !chosen.includes(n));
  if (left.length) {
    const select = el("select", "input");
    select.setAttribute("aria-label", "Add a count to this section");
    select.append(new Option("Add a count…", ""));
    for (const name of left) select.append(new Option(`${metricLabel(name)} (${describe(name)})`, name));
    select.onchange = () => {
      if (select.value) setInclude(section, [...chosen, select.value]);
    };
    box.append(select);
  }
  return box;
}

/* ---------------------------------------------------------------- the rail -- */

function renderRail() {
  const box = $("#design-controls");
  const scope = $("#design-scope");
  if (!box) return;
  box.replaceChildren();

  const view = state.views?.find((v) => v.key === currentView);
  const style = styleOf();
  if (scope) {
    scope.textContent = view
      ? style
        ? `${t(view.label)} — styles/${style.key}`
        : `${t(view.label)} — using the defaults`
      : "";
  }

  // The arrangement belongs to the view, so it is here whether or not this CV
  // has styling of its own.
  box.append(arrangementPanel());

  if (!style) {
    // Nothing is styled until it is asked for: a view with no record of its own
    // still prints, with DEFAULT_STYLE.
    const empty = el("div", "design-empty");
    empty.append(el("h3", "", "This CV has no styling of its own"));
    empty.append(
      el(
        "p",
        "",
        "It prints with the default look. Give it a style record and every control " +
          "below becomes editable — no other CV is affected.",
      ),
    );
    const btn = el("button", "btn btn-primary", "Create styling");
    btn.onclick = async () => {
      try {
        setState(await api("/api/style", "POST", { view: currentView }));
        render();
        toast("Styling created — it starts from the defaults");
      } catch (error) {
        toast(error.message);
      }
    };
    empty.append(btn);
    box.append(empty);
    return;
  }

  /* presets */
  const presets = el("div", "design-group");
  presets.append(el("h3", "design-group-title", "Presets"));
  const chips = el("div", "preset-row");
  for (const preset of PRESETS) {
    const chip = el("button", "preset", preset.label);
    chip.title = preset.note;
    chip.onclick = async () => {
      await saveStyle(preset.fields);
      renderRail();
      toast(`“${preset.label}” applied — every field is still yours to change`);
    };
    chips.append(chip);
  }
  presets.append(chips);
  box.append(presets);

  /* the groups */
  const spec = state.spec?.styles;
  const byName = new Map((spec?.fields ?? []).map((f) => [f.name, f]));
  const placed = new Set(["view"]);

  for (const group of GROUPS) {
    const rows = group.fields.filter((f) => byName.has(f.name));
    if (!rows.length) continue;

    const section = el("section", "design-group");
    section.append(el("h3", "design-group-title", group.title));
    if (group.note) section.append(el("p", "design-group-note", group.note));
    for (const row of rows) {
      placed.add(row.name);
      section.append(control(byName.get(row.name), row, style));
    }
    box.append(section);
  }

  // A field added to the schema but not to GROUPS still has to be reachable.
  const rest = (spec?.fields ?? []).filter((f) => !placed.has(f.name));
  if (rest.length) {
    const section = el("section", "design-group");
    section.append(el("h3", "design-group-title", "More"));
    section.append(
      el("p", "design-group-note", "In the schema, not yet given a home on this screen."),
    );
    for (const f of rest) section.append(control(f, { name: f.name }, style));
    box.append(section);
  }

  syncAvailability();
}

/** One labelled row. `spec` comes from the schema, `row` from GROUPS. */
function control(spec, row, style) {
  const wrap = el("div", "design-row");
  wrap.dataset.field = spec.name;

  const value = style[spec.name] ?? state.defaultStyle?.[spec.name];
  const kind = row.control ?? (spec.kind === "boolean" ? "switch" : spec.kind);

  // A switch carries its own label, so it does not get a second one.
  if (kind !== "switch") {
    const head = el("div", "design-row-head");
    head.append(el("label", "design-label", row.label ?? humanize(spec.name)));
    if (row.unit) head.append(el("span", "design-value", `${value}${row.unit}`));
    wrap.append(head);
  }

  const commit = (next) => saveStyle({ [spec.name]: next });

  switch (kind) {
    case "switch":
      wrap.append(switchControl(row.label ?? humanize(spec.name), Boolean(value), commit));
      break;
    case "slider":
      wrap.append(sliderControl(spec, row, value, wrap, commit));
      break;
    case "color":
      wrap.append(colorControl(spec.name, value, commit));
      break;
    case "text":
      wrap.append(textControl(value, row, commit));
      break;
    case "stack":
      wrap.append(stackControl(spec, value, commit));
      break;
    case "typeface":
      wrap.append(typefaceControl(value, commit));
      break;
    case "enum":
      // Two or three short options read better as one row of buttons than as a
      // select you have to open to see what the choices even are.
      wrap.append(
        (spec.options ?? []).length <= 3 && shortOptions(spec)
          ? choiceControl(spec, value, commit)
          : selectControl(spec, value, commit),
      );
      break;
    default:
      wrap.append(textControl(value, row, commit));
  }

  if (row.help) wrap.append(el("p", "design-help", row.help));
  return wrap;
}

function shortOptions(spec) {
  return (spec.options ?? []).every((o) => optionLabel(spec.name, o).length <= 12);
}

function switchControl(label, on, commit) {
  const wrap = el("label", "switch switch-inline");
  const input = document.createElement("input");
  input.type = "checkbox";
  input.checked = on;
  input.onchange = () => commit(input.checked);
  input.setAttribute("role", "switch");
  wrap.append(input, el("span", "switch-track"), el("span", "switch-label", label));
  return wrap;
}

function sliderControl(spec, row, value, wrap, commit) {
  const input = el("input", "range");
  input.type = "range";
  input.min = String(spec.min ?? 0);
  input.max = String(spec.max ?? 100);
  input.step = String(row.step ?? 1);
  input.value = String(value ?? spec.min ?? 0);

  const readout = () => {
    const label = wrap.querySelector(".design-value");
    if (label) label.textContent = `${input.value}${row.unit ?? ""}`;
  };
  // Dragging redraws the paper as it goes, but only writes on release: one
  // decision per adjustment, not one per pixel.
  input.oninput = () => {
    readout();
    previewOverride(spec.name, Number(input.value));
  };
  input.onchange = () => commit(Number(input.value));
  return input;
}

function colorControl(field, value, commit) {
  const box = el("div", "color-row");
  const picker = document.createElement("input");
  picker.type = "color";
  picker.className = "color-swatch";
  picker.value = value ?? "#000000";

  const hex = el("input", "input input-hex");
  hex.type = "text";
  hex.spellcheck = false;
  hex.value = value ?? "";

  // The paper follows the picker as it moves; only the final colour is written.
  picker.oninput = () => {
    hex.value = picker.value;
    previewOverride(field, picker.value);
  };
  picker.onchange = () => commit(picker.value);
  hex.onchange = () => {
    const next = hex.value.trim();
    if (!/^#[0-9a-fA-F]{6}$/.test(next)) {
      toast("A colour is six hex digits, like #b03052");
      hex.value = picker.value;
      return;
    }
    picker.value = next;
    commit(next);
  };
  box.append(picker, hex);
  return box;
}

function textControl(value, row, commit) {
  const input = el("input", "input");
  input.type = "text";
  input.value = value ?? "";
  if (row.placeholder) input.placeholder = row.placeholder;
  input.onchange = () => commit(input.value.trim());
  return input;
}

function selectControl(spec, value, commit) {
  const wrap = el("div", "select-wrap");
  const select = el("select", "input");
  for (const option of spec.options ?? []) {
    select.append(new Option(optionLabel(spec.name, option), option));
  }
  select.value = value ?? "";
  select.onchange = () => commit(select.value);
  wrap.append(select);
  return wrap;
}

/** Options side by side — for two or three short ones. */
function choiceControl(spec, value, commit) {
  const box = el("div", "choices");
  for (const option of spec.options ?? []) {
    const btn = el("button", `choice${option === value ? " is-on" : ""}`, optionLabel(spec.name, option));
    btn.onclick = () => {
      for (const other of box.children) other.classList.toggle("is-on", other === btn);
      commit(option);
    };
    box.append(btn);
  }
  return box;
}

/** Options stacked, for wordier ones that need the room. */
function stackControl(spec, value, commit) {
  const box = el("div", "stack");
  for (const option of spec.options ?? []) {
    const btn = el("button", `stack-item${option === value ? " is-on" : ""}`);
    btn.append(el("span", "stack-dot"));
    btn.append(el("span", "", optionLabel(spec.name, option)));
    btn.onclick = () => {
      for (const other of box.children) other.classList.toggle("is-on", other === btn);
      commit(option);
    };
    box.append(btn);
  }
  return box;
}

/** Each face shown in itself, with a sample set in it. */
function typefaceControl(value, commit) {
  const faces = state.typefaces ?? {};
  const box = el("div", "faces");
  for (const [key, face] of Object.entries(faces)) {
    const btn = el("button", `face${key === value ? " is-on" : ""}`);
    btn.style.fontFamily = face.css;
    btn.append(el("span", "face-name", face.label));
    btn.append(el("span", "face-sample", "Aa Bb — 2024"));
    btn.onclick = () => {
      for (const other of box.children) other.classList.toggle("is-on", other === btn);
      commit(key);
    };
    box.append(btn);
  }
  return box;
}

/** Dim the rows a current choice makes irrelevant, rather than hiding them. */
function syncAvailability() {
  const style = effectiveStyle();
  for (const group of GROUPS) {
    for (const row of group.fields) {
      if (!row.when) continue;
      const node = document.querySelector(`.design-row[data-field="${row.name}"]`);
      if (!node) continue;
      const on = Boolean(row.when(style));
      node.classList.toggle("is-dim", !on);
      for (const input of node.querySelectorAll("input, button, select")) input.disabled = !on;
    }
  }
}

/* ------------------------------------------------------------- the paper -- */

/** Millimetres, so the sheet on screen is the sheet that comes out. */
const PAPER = { a4: { w: 210, h: 297 }, letter: { w: 216, h: 279 } };
const HEAD_FONT = {
  sans: 'ui-sans-serif, "Helvetica Neue", Arial, sans-serif',
  serif: 'ui-serif, Georgia, "Times New Roman", serif',
};
const NAME_SIZE = { modest: "1.6em", large: "2.1em", display: "2.7em" };
const DENSITY = {
  compact: { entry: "0.5em", section: "1.1em", band: "1.7em", line: "1.34" },
  normal: { entry: "0.85em", section: "1.6em", band: "2.4em", line: "1.42" },
  airy: { entry: "1.2em", section: "2.2em", band: "3.1em", line: "1.5" },
};

/** Live values while a slider is being dragged, before anything is written. */
let overrides = {};

function previewOverride(field, value) {
  if (field) overrides = { ...overrides, [field]: value };
  refreshPaper();
}

/**
 * Draw the paper.
 *
 * An approximation on purpose — a browser is not TeX. Everything structural is
 * faithful (what is on the CV, in what order, in what language, dates where the
 * style puts them); the line breaking is not, and neither is hyphenation. The
 * PDF is next to it for exactly that reason.
 */
function refreshPaper() {
  const paper = $("#design-paper");
  if (!paper) return;
  const cv = state.projections?.[currentView] ?? state.cv;
  if (!cv) return;

  const s = { ...effectiveStyle(), ...overrides };
  renderCV(paper, cv);

  const set = (name, value) => paper.style.setProperty(name, value);
  const sheet = PAPER[s.paper] ?? PAPER.a4;
  const body = state.typefaces?.[s.typeface]?.css ?? "serif";
  set("--paper-w", `${sheet.w}mm`);
  set("--paper-h", `${sheet.h}mm`);
  set("--paper-pad", `${s.margin}mm`);
  set("--paper-font", body);
  set("--cv-head-font", HEAD_FONT[s.headingTypeface] ?? body);
  set("--paper-size", s.baseFontSize);
  set("--accent", s.accentColor);
  set("--ink", s.inkColor);
  set("--ink-2", `color-mix(in srgb, ${s.inkColor} 78%, #ffffff)`);
  set("--ink-3", `color-mix(in srgb, ${s.inkColor} 55%, #ffffff)`);
  set("--hairline", `color-mix(in srgb, ${s.inkColor} 22%, #ffffff)`);
  set("--band", `color-mix(in srgb, ${s.accentColor} 9%, #ffffff)`);
  set("--cv-name-size", NAME_SIZE[s.nameSize] ?? "2.1em");
  set("--date-w", `${s.dateColumnWidth}mm`);

  const density = DENSITY[s.density] ?? DENSITY.normal;
  set("--gap-entry", density.entry);
  set("--gap-section", density.section);
  set("--gap-band", density.band);
  set("--paper-line", density.line);

  Object.assign(paper.dataset, {
    align: s.mastheadAlign,
    nameCase: s.nameCase,
    sectionCase: s.sectionCase,
    sectionRule: s.sectionRule,
    sectionAlign: s.sectionAlign,
    mastheadRule: s.mastheadRule,
    entry: s.entryLayout,
    bullets: s.entryBullets,
    tech: s.technologies,
    skills: s.skillsLayout,
    pubs: s.publicationNumbering,
    pubTitle: s.publicationTitleStyle,
    self: s.emphasizeSelf ? "bold" : "plain",
    titleStyle: s.entryTitleStyle,
    notes: s.sectionNotes,
    headline: s.showHeadline ? "on" : "off",
    bands: s.showGroupBands ? "on" : "off",
    justify: s.justify ? "on" : "off",
    headings: s.colorHeadings ? "accent" : "ink",
    links: s.colorLinks ? "accent" : "ink",
    contact: s.contactLayout,
  });

  decorate(paper, s);
}

/**
 * The parts CSS cannot express on its own.
 *
 * Publication numbers, because a reverse-numbered list counts down; and folded
 * sections, because "print in full" has to open what the screen leaves closed.
 */
function decorate(paper, style) {
  const pubs = [...paper.querySelectorAll(".pubs > .pub")];
  pubs.forEach((li, i) => {
    const n = style.publicationNumbering === "reverse-numbered" ? pubs.length - i : i + 1;
    li.dataset.n = `${n}.`;
  });

  for (const details of paper.querySelectorAll(".cv-section > details")) {
    details.open = style.collapsedSections === "expand";
    if (style.collapsedSections === "omit") details.closest(".cv-section").hidden = true;
  }

  const footer = paper.querySelector(".paper-footer");
  if (footer) footer.remove();
  if (style.footerNote) paper.append(el("p", "paper-footer", style.footerNote));
}

/* -------------------------------------------------------- LaTeX and PDF -- */

function setMode(next) {
  mode = next;
  for (const btn of document.querySelectorAll("#design-mode .seg-btn")) {
    btn.classList.toggle("is-active", btn.dataset.mode === next);
  }
  const stage = $("#design-stage");
  if (stage) stage.dataset.mode = next;
  if (next === "source") queueSource(true);
}

/** Fetch the source, coalescing the bursts a slider produces. */
function queueSource(now = false) {
  sourceFor = null;
  clearTimeout(pending);
  if (mode !== "source" && !now) return;
  pending = setTimeout(loadSource, now ? 0 : 260);
}

async function loadSource() {
  const pre = $("#design-source");
  if (!pre || sourceFor === `${currentView}:${lang}`) return;
  try {
    const data = await api(`/api/latex?view=${encodeURIComponent(currentView)}&lang=${lang}`);
    source = data.tex;
    sourceFor = `${currentView}:${lang}`;
    pre.textContent = source;
  } catch (error) {
    pre.textContent = `Could not generate the source:\n\n${error.message}`;
  }
}

async function compile() {
  const button = $("#design-compile");
  const stage = $("#design-pdf");
  if (!button || !stage) return;

  button.disabled = true;
  button.textContent = "Compiling…";
  setMode("pdf");
  stage.replaceChildren(el("p", "pdf-note", "Running the engine…"));

  try {
    const result = await api("/api/latex", "POST", {
      view: currentView,
      lang,
      compile: true,
    });
    source = result.source ?? source;
    sourceFor = `${currentView}:${lang}`;
    const pre = $("#design-source");
    if (pre) pre.textContent = source;

    if (result.pdf) {
      const frame = document.createElement("iframe");
      frame.className = "pdf-frame";
      frame.title = "The compiled CV";
      // Cache-busted: the file name never changes, only its contents.
      frame.src = `/pdf/${currentView}.pdf?t=${Date.now()}`;
      stage.replaceChildren(frame);
      toast(`Compiled with ${result.engine} — ${result.pdf}`);
    } else {
      stage.replaceChildren(el("pre", "pdf-error", result.log));
    }
  } catch (error) {
    stage.replaceChildren(el("pre", "pdf-error", error.message));
  } finally {
    button.disabled = false;
    button.textContent = "Compile PDF";
  }
}

/* ----------------------------------------------------------------- chrome -- */

export function renderDesign() {
  if (!state || !document.querySelector("#panel-design")) return;
  overrides = {};
  renderRail();
  refreshPaper();

  const hint = $("#design-hint");
  const engines = state.engines ?? [];
  const compileBtn = $("#design-compile");
  if (compileBtn) {
    compileBtn.disabled = engines.length === 0;
    compileBtn.title = engines.length
      ? `Runs ${engines[0]} over out/latex/${currentView}.tex`
      : "No TeX engine found. Install tectonic, latexmk or a TeX distribution to compile here.";
  }
  if (hint) {
    hint.textContent =
      mode === "paper"
        ? "An approximation — the PDF is the real thing"
        : mode === "source"
          ? `out/latex/${currentView}.tex`
          : engines.length
            ? `compiled with ${engines[0]}`
            : "no TeX engine installed";
  }
  if (mode === "source") queueSource(true);
}

export function initDesign() {
  for (const btn of document.querySelectorAll("#design-mode .seg-btn")) {
    btn.onclick = () => {
      setMode(btn.dataset.mode);
      renderDesign();
    };
  }

  const compileBtn = $("#design-compile");
  if (compileBtn) compileBtn.onclick = compile;

  const copy = $("#design-copy");
  if (copy) {
    copy.onclick = async () => {
      if (!source) await loadSource();
      try {
        await navigator.clipboard.writeText(source);
        toast("LaTeX source copied");
      } catch {
        // Clipboard access can be refused; showing the source is the fallback.
        setMode("source");
        renderDesign();
        toast("Could not reach the clipboard — the source is on screen");
      }
    };
  }

  setMode("paper");
}
