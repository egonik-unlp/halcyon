/**
 * Reconcile + preview, in one page.
 *
 * The server owns all state: every answer POSTs and gets a fresh snapshot back,
 * so the preview is always the document a build would actually write.
 */

// First: it wraps fetch, so every module's requests report the store revision they saw.
import { startRevisionWatch } from "./revision.js";
import { initEdit, renderEdit } from "./edit.js";
import { initDesign, renderDesign } from "./design.js";
import { initInbox, loadInbox } from "./inbox.js";
import { initTopBar } from "./topbar.js";
import { hydrateIcons, icon } from "./icons.js";
import { initToday } from "./today.js";
import { initDatabank } from "./databank.js";

const CUSTOM = "__custom__";
const OMIT = "__omit__";

const KINDS = [
  { id: "conflict", label: "Conflicts" },
  { id: "flagged", label: "Needs review" },
  { id: "translation", label: "Translations" },
  { id: "draft", label: "Drafted" },
];

export let state = null;
/** Question paths hidden for this session only — the "skip" button. */
const skipped = new Set();
let active = null;
// Translations are on by default: the site's `Text` needs both languages, so a
// gap is build-blocking rather than cosmetic.
const enabledKinds = new Set(["conflict", "flagged", "translation"]);
/** The language every tab renders in. `setLanguage` is the only way to change it. */
export let lang = "en";
/** The view being looked at. The databank is the same either way. */
export let currentView = null;

/** Sections and groups of the view in focus. */
export function viewStructure() {
  const doc = state.full ?? state.cv;
  return {
    sections: (doc.sections ?? []).filter((s) => s.view === currentView).sort((a, b) => a.order - b.order),
    groups: (doc.groups ?? []).filter((g) => g.view === currentView).sort((a, b) => a.order - b.order),
  };
}

export const $ = (sel) => document.querySelector(sel);

/** Replace the snapshot. Only this module may reassign it. */
export function setState(next) {
  state = next;
}

/* ------------------------------------------------------------------ data -- */

export async function api(path, method = "GET", body) {
  const res = await fetch(path, {
    method,
    headers: body ? { "content-type": "application/json" } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json();
  if (!res.ok) throw new Error(data.error ?? `${res.status}`);
  return data;
}

async function load() {
  state = await api("/api/state");
  renderLanguageSwitches();
  if (!currentView || !state.views?.some((v) => v.key === currentView)) {
    currentView = (state.views?.find((v) => v.isDefault) ?? state.views?.[0])?.key ?? null;
  }
  if (active && !state.questions.some((q) => q.path === active)) active = null;
  render();
  if (currentPage === "voice") requestAnimationFrame(scrollToVoice);
  dispatchEvent(new CustomEvent("cv:loaded"));
}

/* --------------------------------------------------------------- helpers -- */

/** The language of a text field's path ("…/role.de" → "de"), when it ends in a configured one. */
export function pathLang(path) {
  const code = path.match(/\.([a-z]{2})$/)?.[1];
  return code && (state?.languages ?? []).includes(code) ? code : null;
}

/** A language's English name, as the interface names it ("German"). */
export function langName(code) {
  return state?.languageNames?.[code] ?? code ?? "";
}

function visibleQuestions() {
  return state.questions.filter((q) => enabledKinds.has(q.kind) && !skipped.has(q.path));
}

/** Open reconcile questions, as the status pill counts them (Today and the margin show it too). */
export function openQuestionCount() {
  return state ? visibleQuestions().length : null;
}

/**
 * collection name -> where it sits in the CV, from `cv.sections` / `cv.groups`.
 *
 * Both tabs read this, so the reconciliation queue and the rendered CV are
 * divided the same way. Nothing here is hard-coded: reorder or rename a block
 * in `sources/00-sections.json` and both follow.
 */
function sectionIndex() {
  const structure = viewStructure();
  const groups = new Map(structure.groups.map((g) => [g.key, g]));
  const index = new Map();

  for (const section of structure.sections) {
    const group = section.group ? groups.get(section.group) : null;
    for (const name of section.contains ?? []) {
      index.set(name, {
        key: section.key,
        label: section.label,
        group,
        // Ungrouped sections sit above the first band.
        rank: [group ? group.order : 0, section.order],
      });
    }
  }
  return index;
}

/** The bucket a question belongs to — its CV section, or a standing bucket. */
function bucketFor(path, index) {
  const collection = path.slice(0, path.indexOf("/"));

  if (collection === "sections" || collection === "groups" || collection === "views") {
    return { key: "__structure", label: "Views & structure", rank: [98, 0] };
  }
  const found = index.get(collection);
  if (found) return found;
  return {
    key: "__masthead",
    label: "Header & contact",
    rank: [99, 0],
  };
}

function sourceOf(id) {
  return state.sources.find((s) => s.id === id);
}

function sourceLabel(id) {
  if (id === "derived") return "computed from the records in this repository";
  return sourceOf(id)?.label ?? id;
}

function isTextual(value) {
  return typeof value === "string" || typeof value === "number" || typeof value === "boolean";
}

function show(value) {
  return isTextual(value) ? String(value) : JSON.stringify(value, null, 2);
}

/**
 * Read a typed value out of the editor.
 *
 * The field's own type decides how, taken from whatever the sources claim for
 * it. Typing `8` into a numeric field used to store the *string* `"8"`, which
 * the editor accepted happily and the build then rejected as
 * `expected number, received string`.
 */
function coerce(text, q) {
  if (q.kind === "translation") return text;
  const sample = q.candidates.find((c) => c.value !== null && c.value !== undefined)?.value;

  switch (typeof sample) {
    case "number": {
      const n = Number(text);
      if (!Number.isFinite(n)) throw new Error(`"${text}" is not a number`);
      return n;
    }
    case "boolean": {
      if (/^(true|false)$/i.test(text)) return /^true$/i.test(text);
      throw new Error("expected true or false");
    }
    case "string":
    case "undefined":
      return text;
    default:
      try {
        return JSON.parse(text);
      } catch (error) {
        throw new Error(`not valid JSON — ${error.message}`);
      }
  }
}

/** What the editor expects, in words, for the hint under it. */
function expected(q) {
  if (q.kind === "translation") return "Plain text.";
  const sample = q.candidates.find((c) => c.value !== null && c.value !== undefined)?.value;
  switch (typeof sample) {
    case "number":
      return "A number.";
    case "boolean":
      return "true or false.";
    case "string":
    case "undefined":
      return "Plain text.";
    default:
      return "JSON — it must match the shape above.";
  }
}

export function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

export function toast(message) {
  const node = $("#toast");
  node.textContent = message;
  node.hidden = false;
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => (node.hidden = true), 2600);
}

/* ---------------------------------------------------------------- render -- */

export function render() {
  renderViewPicker();
  renderStatus();
  renderFilters();
  renderQueue();
  renderWork();
  const blank = renderEmptyStates();
  if (!blank.edit) renderEdit();
  if (!blank.preview) renderPreview();
  if (!blank.design) renderDesign();
}

/**
 * What Edit, Design and Preview say when there is nothing for them yet: no languages, a databank that
 * does not validate, no CV view. Each names what is missing and points to /onboard in Claude Code;
 * the UI never builds a databank itself (it runs no model). Returns which panels are blank.
 */
function renderEmptyStates() {
  const doc = state.full ?? state.cv;
  const hasRecords = Object.entries(doc ?? {}).some(
    ([k, v]) => !["schemaVersion", "generatedAt"].includes(k) && (Array.isArray(v) ? v.length : v && Object.keys(v).length),
  );
  let reason = null;
  if (!(state.languages ?? []).length) {
    reason = {
      title: "No languages chosen yet.",
      body: "halcyon keeps every piece of CV text in each language you write in, so it needs to know them first.",
    };
  } else if (!hasRecords) {
    reason = { title: "Your databank is empty.", body: "It is built from your own documents and answers." };
  }
  // A databank with records that does not validate yet stays editable: Edit is where the gaps get filled,
  // and Preview lists them. Design and Preview still need a view to show.
  const noViews = !(doc?.views ?? []).length;
  const blank = {};
  for (const page of ["edit", "design", "preview"]) {
    const panel = document.querySelector(`#panel-${page}`);
    if (!panel) continue;
    let why = reason;
    if (!why && noViews && page !== "edit") {
      why = {
        title: "There are no CV views yet.",
        body:
          "Views are built from your own records." +
          (state.valid ? "" : ` Your databank does not validate yet: it still lacks ${state.issues.map((i) => i.path).join(", ")}.`),
      };
    }
    blank[page] = Boolean(why);
    panel.classList.toggle("is-blank", blank[page]);
    let box = panel.querySelector(":scope > .empty-state");
    if (!why) {
      box?.remove();
      continue;
    }
    if (!box) {
      box = el("div", "empty-state");
      panel.prepend(box);
    }
    const run = el("p", "");
    run.append(
      document.createTextNode("Run "),
      el("code", "", "/onboard"),
      document.createTextNode(
        page === "edit"
          ? " in Claude Code: it adds your career from your documents or a short interview."
          : " in Claude Code to add your career and propose a first CV.",
      ),
    );
    box.replaceChildren(el("h2", "empty-state-title", why.title), el("p", "", why.body), run);
  }
  return blank;
}

function renderStatus() {
  const open = visibleQuestions().length;
  const errors = state.warnings.filter((w) => w.severity === "error").length;
  const pill = $("#status");
  const bits = [`${open} open`];
  if (errors) bits.push(`${errors} error${errors === 1 ? "" : "s"}`);
  if (!state.valid) bits.push("invalid");

  pill.replaceChildren(el("span", "pill-dot"), el("span", "", bits.join(" · ")));
  // Three states, because they mean different things: the export is blocked or has reported errors
  // (red pencil), it waits on the owner's answers (sienna), or it is clean.
  const level = !state.valid || errors ? "is-error" : open ? "is-warn" : "is-clear";
  pill.classList.remove("is-error", "is-warn", "is-clear");
  pill.classList.add(level);
  pill.title = `${!state.valid
    ? "The data does not satisfy the schema, so nothing can be exported yet."
    : errors || open
      ? "The export works, but there are unanswered questions or reported problems."
      : "Everything is answered and every check passes."} Opens Reconcile.`;
}

function renderFilters() {
  const box = $("#filters");
  box.replaceChildren();
  for (const kind of KINDS) {
    const n = state.questions.filter((q) => q.kind === kind.id && !skipped.has(q.path)).length;
    const chip = el("button", `chip${enabledKinds.has(kind.id) ? " is-on" : ""}`, `${kind.label} ${n}`);
    chip.onclick = () => {
      enabledKinds.has(kind.id) ? enabledKinds.delete(kind.id) : enabledKinds.add(kind.id);
      render();
    };
    box.append(chip);
  }
}

function renderQueue() {
  const list = $("#queue");
  list.replaceChildren();
  const items = visibleQuestions();

  if (items.length === 0) {
    list.append(el("div", "queue-empty", "Nothing open in the selected filters."));
    return;
  }
  if (!active) active = items[0].path;

  // Group the queue the way the CV is divided, so answering questions follows
  // the document instead of an alphabetical path list.
  const index = sectionIndex();
  const buckets = new Map();
  for (const q of items) {
    const bucket = bucketFor(q.path, index);
    const entry = buckets.get(bucket.key) ?? { ...bucket, questions: [] };
    entry.questions.push(q);
    buckets.set(bucket.key, entry);
  }

  const ordered = [...buckets.values()].sort(
    (a, b) => a.rank[0] - b.rank[0] || a.rank[1] - b.rank[1],
  );

  let lastGroup;
  for (const bucket of ordered) {
    const groupKey = bucket.group?.key ?? null;
    if (groupKey !== lastGroup) {
      lastGroup = groupKey;
      if (bucket.group) {
        list.append(el("li", "queue-band", t(bucket.group.label)));
      }
    }

    const head = el("li", "queue-head");
    head.append(el("span", "", t(bucket.label)));
    head.append(el("span", "queue-count", String(bucket.questions.length)));
    list.append(head);

    for (const q of bucket.questions) {
      const li = document.createElement("li");
      const btn = el("button", `qitem${q.path === active ? " is-active" : ""}`);
      // The collection is already in the section header above.
      btn.append(el("span", "qitem-path", q.path.slice(q.path.indexOf("/") + 1)));
      const meta = el("div", "qitem-meta");
      meta.append(el("span", `badge ${q.kind}`, q.kind));
      meta.append(
        el("span", "", `${q.candidates.length} value${q.candidates.length === 1 ? "" : "s"}`),
      );
      btn.append(meta);
      btn.onclick = () => {
        active = q.path;
        render();
      };
      li.append(btn);
      list.append(li);
    }
  }
}

function renderWork() {
  const work = $("#work");
  work.replaceChildren();

  const items = visibleQuestions();
  const q = items.find((x) => x.path === active);

  if (!q) {
    const done = el("div", "done-state");
    done.append(el("h2", "", "Nothing left in this filter"));
    done.append(
      el(
        "p",
        "",
        state.questions.length === 0
          ? "Every field is either agreed on or already decided."
          : "Turn on another filter above, or switch to Preview.",
      ),
    );
    work.append(done);
    return;
  }

  const inner = el("div", "work-inner");
  const decided = state.decisions[q.path];

  // Which block of the CV this field belongs to, so a bare path like
  // `jtp-2/period` is never context-free.
  const bucket = bucketFor(q.path, sectionIndex());
  const crumb = el("div", "q-crumb");
  if (bucket.group) {
    crumb.append(el("span", "", t(bucket.group.label)));
    crumb.append(el("span", "q-crumb-sep", "›"));
  }
  crumb.append(el("span", "", t(bucket.label)));
  inner.append(crumb);

  const head = el("div", "q-head");
  head.append(el("span", "q-path", q.path));
  head.append(el("span", `badge ${q.kind}`, q.kind));
  head.append(el("span", "q-progress", `${items.indexOf(q) + 1} of ${items.length}`));
  inner.append(head);
  inner.append(el("p", "q-reason", q.reason));

  if (state.notes[q.path]) inner.append(el("p", "q-note", state.notes[q.path]));

  /* candidates */
  const cands = el("div", "cands");
  q.candidates.forEach((c, i) => {
    // Translation questions show the other language for reference only —
    // there is nothing to pick, the answer has to be typed.
    const readonly = q.kind === "translation";
    const btn = el("button", `cand${readonly ? " is-readonly" : ""}`);
    if (!readonly) btn.append(el("div", "cand-key", String(i + 1)));

    const body = el("div");
    const value = el("div", `cand-value${isTextual(c.value) ? "" : " mono"}`, show(c.value));
    // A text field's candidates are in its language; a translation shows the original it is made from.
    const fieldLang = pathLang(q.path);
    if (readonly && q.original) value.lang = q.original;
    else if (fieldLang) value.lang = fieldLang;
    body.append(value);

    const src = el("div", "cand-src");
    if (readonly && q.original) src.append(el("span", "tag", `${langName(q.original)} original · ${q.original.toUpperCase()}`));
    src.append(el("span", "tag", c.sourceId));
    src.append(document.createTextNode(sourceLabel(c.sourceId)));
    body.append(src);
    btn.append(body);

    if (!readonly) {
      const chosen = decided?.source === c.sourceId;
      btn.setAttribute("aria-pressed", String(chosen));
      if (chosen) {
        btn.classList.add("is-chosen");
        const mark = el("div", "cand-chosen", "your answer");
        mark.prepend(icon("check", { cls: "icon-sm" }));
        body.append(mark);
      }
      btn.onclick = () => decide(q, c.sourceId);
    }
    cands.append(btn);
  });
  inner.append(cands);

  /* hand-written answer */
  const custom = el("div", "custom");
  custom.append(
    el(
      "h3",
      "",
      q.kind === "translation" ? `Write the ${langName(pathLang(q.path))} text` : "Or write your own",
    ),
  );
  const area = document.createElement("textarea");
  const answerLang = pathLang(q.path);
  if (answerLang) area.lang = answerLang;
  area.spellcheck = q.kind === "translation";
  area.value =
    decided?.source === CUSTOM
      ? show(decided.value)
      : q.kind === "translation"
        ? ""
        : show(q.candidates[0]?.value ?? "");
  // Tall enough to show the whole value without scrolling, within reason.
  area.rows = Math.min(16, Math.max(3, area.value.split("\n").length + 1));
  // Prose is written in the reading face; only a structured (JSON) value is typed in mono.
  const sample = decided?.source === CUSTOM ? decided.value : q.candidates[0]?.value;
  if (sample !== undefined && sample !== null && typeof sample !== "string") area.classList.add("mono");
  custom.append(area);

  const actions = el("div", "custom-actions");
  const saveBtn = el("button", "btn btn-primary", "Save this value");
  saveBtn.onclick = () => {
    const text = area.value.trim();
    if (!text) {
      toast("Type something first");
      return;
    }
    let value;
    try {
      value = coerce(text, q);
    } catch (error) {
      toast(error.message);
      return;
    }
    decide(q, CUSTOM, value);
  };
  area.setAttribute(
    "aria-label",
    q.kind === "translation" ? `${langName(pathLang(q.path))} text` : "Your own value",
  );
  area.onkeydown = (event) => {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      saveBtn.onclick();
    }
  };
  actions.append(saveBtn);
  actions.append(el("span", "custom-hint", expected(q)));
  custom.append(actions);
  inner.append(custom);

  /* row actions */
  const row = el("div", "q-actions");
  const skipBtn = el("button", "btn", "Skip for now");
  skipBtn.onclick = () => {
    skipped.add(q.path);
    active = null;
    render();
  };
  const omitBtn = el("button", "btn", "Omit the field");
  // The schema decides whether a field can be dropped. Offering it on a
  // required field means the build fails later, with an error that never
  // mentions the choice that caused it.
  if (state.required?.[q.path]) {
    omitBtn.disabled = true;
    omitBtn.title = "The schema requires this field — omitting it would fail the build.";
  } else {
    omitBtn.onclick = () => decide(q, OMIT);
  }
  row.append(skipBtn, omitBtn);
  row.append(el("span", "grow"));
  const keys = el("span", "custom-hint");
  keys.append(el("span", "kbd", "1"), document.createTextNode("–"), el("span", "kbd", "9"));
  keys.append(document.createTextNode(" pick · "));
  keys.append(el("span", "kbd", "s"));
  keys.append(document.createTextNode(" skip · "));
  keys.append(el("span", "kbd", "j"), el("span", "kbd", "k"));
  keys.append(document.createTextNode(" move"));
  row.append(keys);
  inner.append(row);

  /* already answered */
  if (decided) {
    const done = el("div", "answered");
    done.append(
      el(
        "span",
        "",
        decided.source === CUSTOM
          ? "Answered with your own value."
          : decided.source === OMIT
            ? "This field is omitted from the export."
            : `Answered — using ${decided.source}.`,
      ),
    );
    if (decided.note) done.append(el("span", "answered-note", decided.note));
    done.append(el("span", "grow"));
    const undo = el("button", "btn btn-ghost", "Undo");
    undo.onclick = async () => {
      await api("/api/decision", "DELETE", { path: q.path });
      await load();
      toast("Answer removed");
    };
    done.append(undo);
    inner.append(done);
  }

  work.append(inner);
}

async function decide(q, source, value) {
  state = await api("/api/decision", "POST", {
    path: q.path,
    source,
    value,
    fingerprint: q.fingerprint,
  });
  // Advance to whatever is next in the queue now that this one is answered.
  const remaining = visibleQuestions();
  active = remaining[0]?.path ?? null;
  render();
}

/* --------------------------------------------------------------- preview -- */

/** Text in the language on screen, else the main language, else whichever language has some. */
export function t(value) {
  if (!value || typeof value !== "object") return value ?? "";
  return value[lang] || value[state?.languages?.[0]] || Object.values(value).find((v) => v) || "";
}

/** The words the paper preview prints in the language on screen, from the server's catalog. */
function words() {
  return state?.words?.[lang] ?? state?.words?.[state?.languages?.[0]] ?? { months: [], words: {}, metrics: {} };
}

/** One of the renderer's fixed words ("present", "grade"…) in the language on screen. */
function word(key) {
  return words().words[key] ?? key;
}

function fmtDate(date) {
  if (!date) return "";
  const [y, m] = date.split("-");
  return m ? `${words().months[Number(m) - 1] ?? m} ${y}` : y;
}

function fmtPeriod(period) {
  if (!period) return "";
  const present = word("present");
  const end = period.ongoing || !period.end ? present : fmtDate(period.end);
  return `${fmtDate(period.start)} – ${end}`;
}

function quality(item) {
  if (!item.confidence) return null;
  return el("span", `q-flag ${item.confidence}`, item.confidence.replace("-", " "));
}

/** The counts a metrics section shows without an `include` (render.metrics does the same). */
const DEFAULT_METRICS = ["journalPublications", "congressPresentations", "teachingYears", "researchYears"];

function entry(item, { title, when, sub, body, bullets, tags }) {
  const node = el("div", `entry${item.confidence === "disputed" ? " is-disputed" : ""}`);
  const head = el("div", "entry-head");
  const h = el("h4", "entry-title", title);
  const flag = quality(item);
  if (flag) h.append(flag);
  head.append(h);
  if (when) head.append(el("span", "entry-when", when));
  node.append(head);
  if (sub) node.append(el("p", "entry-sub", sub));
  if (body) node.append(el("p", "entry-body", body));
  if (bullets?.length) {
    const list = el("ul", "entry-bullets");
    for (const b of bullets) list.append(el("li", "", b));
    node.append(list);
  }
  if (tags?.length) {
    const box = el("div", "tags");
    for (const tag of tags) box.append(el("span", "", tag));
    node.append(box);
  }
  return node;
}

/**
 * One renderer per collection, returning its nodes.
 *
 * No renderer knows its own heading, its position, or which block it belongs
 * to — `cv.sections` decides all three.
 */
const RENDERERS = {
  summary: (items) =>
    [...items]
      .sort((a, b) => a.order - b.order)
      .map((block) => el("p", "cv-para", t(block.text))),

  // The counts the section includes, in its order (or the default four), as the LaTeX export prints
  // them: a count with no value, or one the section excludes, is left out.
  metrics: (m, _source, section) => {
    const exclude = new Set(section?.exclude ?? []);
    let stats = (section?.include ?? DEFAULT_METRICS)
      .filter((name) => typeof m[name] === "number" && !exclude.has(name))
      .map((name) => [m[name], words().metrics[name] ?? name]);
    if (section?.limit) stats = stats.slice(0, section.limit);
    if (!stats.length) return [];
    const box = el("div", "stats");
    for (const [n, label] of stats) {
      const stat = el("div", "stat");
      stat.append(el("b", "", String(n)));
      stat.append(el("span", "", label));
      box.append(stat);
    }
    return [box];
  },

  // A position carries the contributions this view selected for it, as bullets
  // under its body — the same nesting the LaTeX export prints. `contributions`
  // has no renderer of its own.
  positions: (items, source) =>
    items.map((x) =>
      entry(x, {
        title: x.organization,
        when: fmtPeriod(x.period),
        sub: t(x.role),
        body: t(x.description),
        bullets: (source?.contributions ?? [])
          .filter((c) => c.position === x.key)
          .map((c) => t(c.bullet ?? c.title)),
        tags: x.technologies,
      }),
    ),

  appointments: (items) =>
    items.map((x) =>
      entry(x, {
        title: t(x.title),
        when: fmtPeriod(x.period),
        sub: [x.character, x.dedication].filter(Boolean).join(", "),
        body: t(x.notes),
      }),
    ),

  education: (items) =>
    items.map((x) =>
      entry(x, {
        title: t(x.degree),
        when: fmtPeriod(x.period),
        sub: [x.faculty, x.institution].filter(Boolean).join(" · "),
        body: [
          x.status === "in-progress" ? word("inProgress") : null,
          typeof x.gradeAverage === "number" ? `${word("grade")}: ${x.gradeAverage}` : null,
          t(x.note) || null,
        ]
          .filter(Boolean)
          .join(" · "),
      }),
    ),

  theses: (items) =>
    items.map((x) =>
      entry(x, {
        title: t(x.title),
        when: x.status === "in-progress" ? word("inProgress") : "",
        sub: x.institution,
        body: x.advisors?.length ? `${word("advisors")}: ${x.advisors.join(", ")}` : "",
      }),
    ),

  publications: (items) => {
    if (!items.length) return [];
    const list = el("ol", "pubs");
    for (const pub of items) {
      const li = el("li", `pub${pub.confidence === "disputed" ? " is-disputed" : ""}`);
      const title = el("div", "pub-title");
      title.append(el("span", "pub-title-text", pub.title));
      // Publication status is content, not a data-quality note — always shown.
      if (pub.status !== "published") {
        title.append(el("span", "status-flag", words().words[pub.status] ?? pub.status));
      }
      const flag = quality(pub);
      if (flag) title.append(flag);
      li.append(title);

      const authors = el("div", "pub-authors");
      pub.authors.forEach((a, i) => {
        if (i) authors.append(document.createTextNode("; "));
        authors.append(/^gonik/i.test(a) ? el("span", "me", a) : document.createTextNode(a));
      });
      li.append(authors);
      li.append(
        el(
          "div",
          "pub-venue",
          [pub.venue, pub.year, pub.volume && `vol. ${pub.volume}`, pub.pages]
            .filter(Boolean)
            .join(" · "),
        ),
      );
      list.append(li);
    }
    return [list];
  },

  conferences: (items) =>
    items.map((x) =>
      entry(x, {
        title: x.event,
        when: fmtPeriod(x.period),
        sub: [x.role.replace(/-/g, " "), x.place].filter(Boolean).join(" · "),
        body: x.contribution,
      }),
    ),

  fellowships: (items) =>
    items.map((x) =>
      entry(x, {
        title: t(x.name),
        when: fmtPeriod(x.period),
        sub: [x.grantor, x.host].filter(Boolean).join(" · "),
      }),
    ),

  courses: (items) =>
    items.map((x) =>
      entry(x, {
        title: t(x.title),
        when: fmtPeriod(x.period),
        sub: [x.institution, x.instructor].filter(Boolean).join(" · "),
        body: [
          x.hours ? `${x.hours} h` : null,
          typeof x.grade === "number" ? `${word("grade")}: ${x.grade}` : null,
        ]
          .filter(Boolean)
          .join(" · "),
      }),
    ),

  certifications: (items) =>
    items.map((x) =>
      entry(x, {
        title: x.name,
        when: fmtDate(x.date),
        sub: x.issuer,
        body: [x.grade && `Grade ${x.grade}`, x.cefrLevel, x.credentialId]
          .filter(Boolean)
          .join(" · "),
      }),
    ),

  awards: (items) =>
    items.map((x) => entry(x, { title: t(x.name), when: fmtDate(x.date), sub: x.organizer })),

  supervision: (items) =>
    items.map((x) =>
      entry(x, {
        title: x.student,
        when: String(x.year),
        sub: [x.role.replace(/-/g, " "), x.kind.replace(/-/g, " "), x.institution]
          .filter(Boolean)
          .join(" · "),
        body: t(x.topic),
      }),
    ),

  projects: (items) =>
    items.map((x) => {
      const node = entry(x, {
        title: x.name,
        when: [x.status, x.role !== "creator" ? x.role.replace(/-/g, " ") : null]
          .filter(Boolean)
          .join(" · "),
        body: t(x.summary),
        tags: x.languages,
      });
      // The repository, and somewhere it is running if there is such a place.
      const links = el("div", "entry-links");
      const add = (url, text) => {
        const a = document.createElement("a");
        a.href = url;
        a.target = "_blank";
        a.rel = "noreferrer";
        a.textContent = text;
        links.append(a);
      };
      if (x.repository) add(x.repository, x.repository.replace(/^https?:\/\//, ""));
      if (x.demo) add(x.demo, word("liveDemo"));
      // Under the title, where a subtitle would be.
      node.querySelector(".entry-head").after(links);
      return node;
    }),

  skills: (items) =>
    items.map((group) => {
      const box = el("div", "skill-group");
      box.append(el("h4", "skill-title", t(group.label)));
      const list = el("div", "skill-items");
      for (const item of group.items) list.append(el("span", `skill ${item.level}`, item.name));
      box.append(list);
      return box;
    }),
};

/**
 * Render one section: heading, optional lede, and its collections in order.
 *
 * `source` is the projection being shown, not the databank — a section that
 * selects three of seven publications must be handed those three.
 */
function renderSection(section, source) {
  const nodes = [];
  let count = 0;
  for (const name of section.contains) {
    const data = source[name];
    if (data === undefined) continue;
    const rendered = RENDERERS[name]?.(data, source, section) ?? [];
    count += Array.isArray(data) ? data.length : rendered.length;
    nodes.push(...rendered);
  }
  if (!nodes.length) return null;

  const block = el("section", "cv-section");
  const heading = el("h3", "cv-section-title", t(section.label));

  if (section.collapsed) {
    // Long, repetitive blocks fold away so the band above stays readable.
    const details = document.createElement("details");
    const summary = document.createElement("summary");
    summary.append(heading);
    summary.append(el("span", "cv-section-count", `${count} ${word("entries")}`));
    details.append(summary);
    if (section.note) details.append(el("p", "cv-section-note", t(section.note)));
    details.append(...nodes);
    block.append(details);
    return block;
  }

  block.append(heading);
  if (section.note) block.append(el("p", "cv-section-note", t(section.note)));
  block.append(...nodes);
  return block;
}

/**
 * Render one projection as a CV, into whichever element is given.
 *
 * The Preview tab and the Design tab's paper both call this: one CV renderer,
 * so a change to how a record is laid out cannot show up in one and not the
 * other. Everything aesthetic is CSS on the container — the Design tab sets its
 * own custom properties and data attributes and leaves the markup alone.
 */
export function renderCV(root, cv) {
  root.replaceChildren();
  const add = (node) => node && root.append(node);

  /* masthead */
  const p = cv.profile ?? {};
  const masthead = el("header", "cv-masthead");
  masthead.append(el("h1", "cv-name", p.fullName ?? ""));
  if (p.headline) masthead.append(el("p", "cv-headline", t(p.headline)));

  const meta = el("div", "cv-meta");
  if (p.location) {
    meta.append(el("span", "", [p.location.city, p.location.country].filter(Boolean).join(", ")));
  }
  for (const c of cv.contact ?? []) {
    if (c.kind !== "email" || !String(c.value ?? "").trim()) continue;
    const a = document.createElement("a");
    a.href = `mailto:${c.value}`;
    a.textContent = c.value;
    meta.append(a);
  }
  for (const link of cv.links ?? []) {
    const a = document.createElement("a");
    a.href = link.url;
    a.target = "_blank";
    a.rel = "noreferrer";
    a.textContent = link.platform;
    meta.append(a);
  }
  if (meta.children.length) masthead.append(meta);
  root.append(masthead);

  /* the document, exactly as cv.sections describes it */
  const sections = [...(cv.sections ?? [])].sort((a, b) => a.order - b.order);
  const groups = [...(cv.groups ?? [])].sort((a, b) => a.order - b.order);

  for (const section of sections.filter((s) => !s.group)) add(renderSection(section, cv));

  for (const group of groups) {
    const inner = sections
      .filter((s) => s.group === group.key)
      .map((s) => renderSection(s, cv))
      .filter(Boolean);
    if (!inner.length) continue;
    const band = el("section", "cv-band");
    band.append(el("h2", "cv-band-title", t(group.label)));
    band.append(...inner);
    root.append(band);
  }
}

function renderPreview() {
  const root = $("#cv");
  root.replaceChildren();
  root.lang = lang;
  // A projection: the databank read through the selected view.
  const cv = state.projections?.[currentView] ?? state.cv;
  const hint = $("#preview-hint");
  if (hint) {
    const view = state.views?.find((v) => v.key === currentView);
    hint.textContent = view
      ? `out/views/${view.key}.json — ${t(view.description ?? view.label)}`
      : "out/cv.json — private fields excluded.";
  }

  /* problems */
  const errors = state.warnings.filter((x) => x.severity === "error");
  if (errors.length || !state.valid) {
    const box = el("div", "problems");
    box.append(el("h2", "", `Problems in this data — ${errors.length + state.issues.length}`));
    const ul = document.createElement("ul");
    for (const issue of state.issues) {
      const li = document.createElement("li");
      li.append(el("code", "", issue.path), document.createTextNode(` — ${issue.message}`));
      ul.append(li);
    }
    for (const e of errors.slice(0, 12)) {
      const li = document.createElement("li");
      li.append(el("code", "", e.path), document.createTextNode(` — ${e.message}`));
      ul.append(li);
    }
    if (errors.length > 12) ul.append(el("li", "", `…and ${errors.length - 12} more.`));
    box.append(ul);
    root.append(box);
  }

  // The document itself, from the shared renderer. Appended after the problems
  // box rather than replacing it, so it renders into the same element.
  const document_ = el("div", "cv-doc");
  renderCV(document_, cv);
  root.append(document_);
}

/* ----------------------------------------------------------------- chrome -- */

/**
 * Pages live in the URL hash, so any page can be linked to and reloaded into. The margin links are
 * plain links (a <nav> with aria-current), and the Dashboard routes inside itself with "#/board",
 * "#/stats", "#/candidates", "#/inbox", "#/app/<id>/<tab>".
 */
const PAGES = {
  today: { panel: "today", title: "Today" },
  databank: { panel: "databank", title: "Databank" },
  reconcile: { panel: "reconcile", title: "Reconcile", cv: true },
  edit: { panel: "edit", title: "Edit", cv: true },
  design: { panel: "design", title: "Design", cv: true },
  preview: { panel: "preview", title: "Preview", cv: true },
  voice: { panel: "edit", title: "Voice", cv: true },
  inbox: { panel: "inbox", title: "Inbox" },
  applications: { panel: "dashboard", title: "Applications" },
  stats: { panel: "dashboard", title: "Stats" },
  candidates: { panel: "dashboard", title: "Candidates" },
  matches: { panel: "dashboard", title: "Mail matches" },
};

/** The page a hash names: "#edit" -> edit, "#/candidates?state=new" -> candidates. */
function pageOf(hash) {
  if (hash.startsWith("/")) {
    const view = hash.slice(1).split(/[/?]/)[0];
    if (view === "candidates") return "candidates";
    if (view === "stats") return "stats";
    if (view === "inbox") return "matches";
    return "applications";
  }
  if (hash === "dashboard") return "applications";
  return PAGES[hash] ? hash : "today";
}

let currentPage = null;

/** The voice page is a block of Edit's sheet; on its own page the sheet shows it alone (app.css). */
function scrollToVoice() {
  const sheet = document.getElementById("edit-sheet");
  if (sheet) sheet.scrollTop = 0;
}

function showTab(hash) {
  const page = pageOf(hash);
  const spec = PAGES[page];
  for (const link of railLinks) {
    if (link.dataset.route === page) link.setAttribute("aria-current", "page");
    else link.removeAttribute("aria-current");
  }
  $("#page-title").textContent = spec.title;
  document.title = page === "today" ? "halcyon" : `${spec.title} · halcyon`;
  $("#cv-tools").hidden = !spec.cv;
  document.body.dataset.page = page;
  if (spec.panel === "inbox" && typeof loadInbox === "function") loadInbox().catch(() => {});
  for (const panel of document.querySelectorAll(".panel")) {
    panel.classList.toggle("is-active", panel.id === `panel-${spec.panel}`);
  }
  // The voice page is a block of Edit's sheet, shown alone on its own page.
  if (page === "voice") requestAnimationFrame(scrollToVoice);
  const moved = currentPage !== null && currentPage !== page;
  currentPage = page;
  dispatchEvent(new CustomEvent("halcyon:page", { detail: { page } }));
  // Moving to another page puts focus on it, so a screen reader hears where it landed.
  if (moved && spec.panel !== "dashboard" && !document.activeElement?.closest?.(".panel.is-active")) $("#main").focus({ preventScroll: true });
}

const railLinks = [...document.querySelectorAll(".rail-link")];
for (const link of railLinks) {
  // The margin is one list for the keyboard: up and down move along it, Home and End jump.
  link.addEventListener("keydown", (event) => {
    const i = railLinks.indexOf(link);
    const next = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: railLinks.length - 1 }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    railLinks[(next + railLinks.length) % railLinks.length].focus();
  });
}
addEventListener("hashchange", () => showTab(location.hash.slice(1)));
hydrateIcons();
showTab(location.hash.slice(1));

function renderViewPicker() {
  const select = $("#view-select");
  if (!select) return;
  const views = state.views ?? [];
  select.replaceChildren();
  for (const view of views) {
    select.append(new Option(`${t(view.label)}${view.isDefault ? " (default)" : ""}`, view.key));
  }
  select.value = currentView ?? "";
  select.title = t(views.find((v) => v.key === currentView)?.description ?? "");
}

/**
 * Start another CV.
 *
 * A view is a handful of records, so this creates one and leaves it empty: the
 * Edit tab lists every category in the databank with a switch, and turning one
 * on gives it a section. Nothing is copied and nothing is duplicated.
 */
const newView = {
  button: $("#new-view"),
  form: $("#new-view-form"),
  input: $("#new-view-name"),
  error: $("#new-view-err"),
};

function openNewView(open) {
  newView.form.hidden = !open;
  newView.button.setAttribute("aria-expanded", String(open));
  newView.error.textContent = "";
  newView.input.removeAttribute("aria-invalid");
  if (open) {
    newView.input.value = "";
    newView.input.focus();
  } else {
    newView.button.focus();
  }
}

newView.button.onclick = () => openNewView(newView.form.hidden);
newView.form.querySelector("[data-cancel]").onclick = () => openNewView(false);
newView.form.addEventListener("keydown", (event) => {
  if (event.key === "Escape") {
    event.preventDefault();
    openNewView(false);
  }
});
newView.form.onsubmit = async (event) => {
  event.preventDefault();
  const fail = (message) => {
    newView.error.textContent = message;
    newView.input.setAttribute("aria-invalid", "true");
    newView.input.focus();
  };
  const name = newView.input.value.trim();
  if (!name) return fail("Give the new CV a name.");

  const key = name
    .toLowerCase()
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");
  if (!key) return fail("That name has no letters or digits in it.");

  try {
    const orders = (state.views ?? []).map((v) => v.order);
    setState(
      await api("/api/record", "POST", {
        collection: "views",
        key,
        fields: {
          ...Object.fromEntries((state.languages ?? []).map((code) => [`label.${code}`, name])),
          order: orders.length ? Math.max(...orders) + 1 : 1,
          language: "both",
          isDefault: false,
        },
      }),
    );
  } catch (error) {
    return fail(error.message);
  }
  newView.form.hidden = true;
  newView.button.setAttribute("aria-expanded", "false");
  currentView = key;
  render();
  location.hash = "edit";
  toast(`“${name}” created — switch on the categories it should show`);
};

$("#view-select").onchange = (event) => {
  currentView = event.target.value;
  // A view can declare the language it is meant to be read in.
  const view = state.views?.find((v) => v.key === currentView);
  if (view && view.language !== "both") syncLanguage(view.language);
  render();
};

/**
 * The whole app reads one language at a time.
 *
 * Preview and Design each have their own language control, and both come here: two
 * toggles that could disagree would be two answers to the same question.
 */
export function setLanguage(next) {
  langChosen = true;
  syncLanguage(next);
  if (!document.querySelector("#panel-preview")?.classList.contains("is-blank")) renderPreview();
  if (!document.querySelector("#panel-design")?.classList.contains("is-blank")) renderDesign();
}

/** Whether the owner picked a language; until then the main one is on screen. */
let langChosen = false;

/** The language on screen stays one of the store's; the main one when it was not. */
function syncLanguage(next) {
  const langs = state?.languages ?? [];
  lang = langs.includes(next) ? next : (langs[0] ?? "en");
  for (const btn of document.querySelectorAll("[data-lang]")) {
    btn.classList.toggle("is-active", btn.dataset.lang === lang);
    btn.setAttribute("aria-pressed", String(btn.dataset.lang === lang));
    btn.tabIndex = btn.dataset.lang === lang ? 0 : -1;
  }
}

/**
 * One segment per configured language, in the setting's order, labelled with its code; hidden with a
 * single language, since there is nothing to choose. Left and right arrows (Home, End) move along it.
 */
function renderLanguageSwitches() {
  const langs = state.languages ?? [];
  const codes = langs.join(",");
  for (const box of document.querySelectorAll("[data-lang-switch]")) {
    const hadFocus = box.contains(document.activeElement);
    box.hidden = langs.length < 2;
    if (box.dataset.codes !== codes) {
      box.dataset.codes = codes;
      box.replaceChildren(
        ...langs.map((code) => {
          const btn = el("button", "seg-btn", code.toUpperCase());
          btn.type = "button";
          btn.dataset.lang = code;
          btn.title = state.languageNames?.[code] ?? code;
          btn.setAttribute("aria-label", state.languageNames?.[code] ?? code);
          btn.onclick = () => setLanguage(code);
          return btn;
        }),
      );
      box.onkeydown = (e) => {
        const btns = [...box.querySelectorAll("[data-lang]")];
        const i = btns.indexOf(document.activeElement);
        if (i < 0) return;
        const to = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: btns.length - 1 }[e.key];
        if (to === undefined) return;
        e.preventDefault();
        const btn = btns[(to + btns.length) % btns.length];
        setLanguage(btn.dataset.lang);
        btn.focus();
      };
    }
    // A switch that disappears must not keep the focus on a button nobody can see.
    if (box.hidden && hadFocus) document.querySelector("#main")?.focus();
  }
  syncLanguage(langChosen ? lang : langs[0]);
}

/**
 * Theme, in three states.
 *
 * "System" is the default and stamps nothing, leaving the media query in charge;
 * the other two stamp `data-theme` and win over it. The choice is remembered
 * because being asked twice for the same preference is a bug.
 */
const THEMES = [
  { id: "system", icon: "theme", label: "Theme: follow the system" },
  { id: "light", icon: "sun", label: "Theme: light" },
  { id: "dark", icon: "moon", label: "Theme: dark" },
];

function applyTheme(id) {
  const theme = THEMES.find((x) => x.id === id) ?? THEMES[0];
  if (theme.id === "system") delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = theme.id;
  localStorage.setItem("cv-theme", theme.id);
  const btn = $("#theme");
  btn.replaceChildren(icon(theme.icon));
  btn.title = `${theme.label}. Click to change`;
  btn.setAttribute("aria-label", `${theme.label}. Click to change`);
  btn.dataset.theme = theme.id;
}

applyTheme(localStorage.getItem("cv-theme") ?? "system");

$("#theme").onclick = () => {
  const at = THEMES.findIndex((x) => x.id === ($("#theme").dataset.theme ?? "system"));
  applyTheme(THEMES[(at + 1) % THEMES.length].id);
};

$("[data-shortcuts]").onclick = () => $("#shortcuts").showModal();

$("#show-quality").onchange = (event) => {
  document.body.classList.toggle("show-quality", event.target.checked);
};

$("#export").onclick = async () => {
  try {
    const { written } = await api("/api/export", "POST", { includePrivate: false });
    toast(`Wrote ${written.length} files to out/`);
  } catch (error) {
    toast(error.message);
  }
};

/** Shortcuts never act while typing, nor with a modifier held (those belong to the browser). */
export function typing(event) {
  // composedPath: inside the Dashboard's shadow root, event.target is only the host.
  const origin = event.composedPath?.()[0] ?? event.target;
  return Boolean(origin.closest?.("textarea, input, select, [contenteditable]")) || event.metaKey || event.ctrlKey || event.altKey;
}

document.addEventListener("keydown", (event) => {
  if (typing(event)) return;
  if (event.key === "?") {
    const dialog = $("#shortcuts");
    if (!dialog.open) {
      event.preventDefault();
      dialog.showModal();
    }
    return;
  }
  if (!$("#panel-reconcile").classList.contains("is-active")) return;

  const items = visibleQuestions();
  const q = items.find((x) => x.path === active);
  if (!q) return;

  if (/^[1-9]$/.test(event.key) && q.kind !== "translation") {
    const candidate = q.candidates[Number(event.key) - 1];
    if (candidate) decide(q, candidate.sourceId);
    return;
  }
  if (event.key === "s") {
    skipped.add(q.path);
    active = null;
    render();
    return;
  }
  if (event.key === "j" || event.key === "k") {
    const i = items.indexOf(q);
    const next = items[event.key === "j" ? i + 1 : i - 1];
    if (next) {
      active = next.path;
      render();
    }
  }
});

initEdit();
initDesign();
initInbox();
// The Inbox tab asks for a fresh snapshot after an accept, so Reconcile shows new conflicts.
addEventListener("cv:reload", () => load().catch((error) => toast(error.message)));
// The store changed from the CLI, the agent or another tab, and the banner's Reload was pressed.
addEventListener("halcyon:reload", () => load().catch((error) => toast(error.message)));
startRevisionWatch();
initTopBar();
initToday();
initDatabank();

load().catch((error) => {
  document.body.append(el("pre", "", `Failed to load: ${error.message}`));
});
