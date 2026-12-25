/**
 * Databank: every record halcyon holds, on one page, read-only.
 *
 * Edit works on one CV at a time and opens records one by one; this page answers the other question,
 * "what is in there at all?". Records are grouped by kind, each a ruled row with its dates, a line of
 * its text, which CVs show it, where it came from, and whether it is private or was edited by hand.
 * The search and the CV and source filters narrow every kind at once. "Edit" opens the record in the
 * Edit page; nothing here writes.
 *
 * It reads only what the CV pages already have (GET /api/state, through app.js), so it costs no request.
 */

import { state, t } from "./app.js";
import { titleOf, subtitleOf, openRecord } from "./edit.js";
import { icon } from "./icons.js";

/** Kinds in reading order, under the heading they sit in. Kinds this list doesn't know go to "Other". */
const SHELVES = [
  ["Who you are", ["profile", "summary", "contact", "links"]],
  ["Work", ["positions", "contributions", "projects", "skills", "certifications"]],
  ["Academic", ["education", "theses", "publications", "conferences", "appointments", "fellowships", "awards", "stays", "supervision", "courses"]],
  ["Other", ["metrics"]],
];
/** How a CV is arranged, not what it says: counted at the foot, not listed. */
const STRUCTURAL = ["views", "sections", "groups", "styles"];
/** Every CV prints these in its header, private contact details aside. */
const MASTHEAD = ["profile", "contact", "links"];
/** Fields whose text says what a record is about, tried in order for the row's excerpt. */
const PROSE = ["summary", "description", "text", "notes", "note", "abstract", "topic", "bullet", "headline"];

const filters = { q: "", cv: "", source: "" };

const box = () => document.getElementById("databank");

/* --------------------------------------------------------------- helpers -- */

function h(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === null || v === false) continue;
    if (k === "class") node.className = v;
    else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else node.setAttribute(k, v === true ? "" : v);
  }
  for (const child of children.flat()) {
    if (child === null || child === undefined || child === false) continue;
    node.append(child instanceof Node ? child : document.createTextNode(String(child)));
  }
  return node;
}

const plural = (n, one, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;
const humanize = (name) => name.replace(/([a-z])([A-Z])/g, "$1 $2").replace(/^./, (c) => c.toUpperCase());
const fold = (s) => String(s ?? "").normalize("NFKD").replace(/[̀-ͯ]/g, "").toLowerCase();
const doc = () => state.full ?? state.cv ?? {};

/** The kinds that hold content, in reading order. */
function kinds() {
  const known = SHELVES.flatMap(([, names]) => names);
  const all = Object.keys(state.spec ?? {}).filter((n) => !STRUCTURAL.includes(n));
  const shelves = SHELVES.map(([title, names]) => [title, names.filter((n) => all.includes(n))]);
  const rest = all.filter((n) => !known.includes(n)).sort();
  shelves[shelves.length - 1][1].push(...rest);
  return shelves.filter(([, names]) => names.length);
}

/** Records of one kind as {collection, key, data}; a singleton is one record keyed "main". */
function recordsOf(collection) {
  const spec = state.spec[collection];
  const value = doc()[collection];
  if (spec?.singleton) {
    return value && Object.keys(value).length ? [{ collection, key: "main", data: value }] : [];
  }
  return (value ?? []).map((data) => ({ collection, key: data.key, data }));
}

function rowTitle(r) {
  const { collection, data } = r;
  if (collection === "profile") return data.fullName || [data.givenName, data.familyName].filter(Boolean).join(" ") || "Profile";
  if (state.spec[collection]?.singleton && !state.spec[collection]?.titleField) return humanize(collection);
  const text = titleOf(collection, data);
  // A summary's title field is its whole text: the excerpt line shows it instead.
  return collection === "summary" ? data.key : text;
}

/** One line of what the record says, in the language on screen. */
function excerpt(r) {
  const { collection, data } = r;
  if (collection === "profile") return t(data.headline);
  if (collection === "contact") return data.visibility === "private" ? null : data.value;
  if (collection === "links") return data.url;
  if (collection === "metrics") {
    return Object.entries(data).filter(([, v]) => typeof v === "number").map(([k, v]) => `${humanize(k).toLowerCase()} ${v}`).join(" · ");
  }
  for (const name of PROSE) {
    const v = data[name];
    if (v && (typeof v === "string" || typeof v === "object") && !Array.isArray(v)) {
      const text = typeof v === "string" ? v : t(v);
      if (text && text !== rowTitle(r)) return text;
    }
  }
  return null;
}

/** What a record is made with: technologies, methods, languages, techniques, skill names. At most eight. */
const TAGS = ["technologies", "languages", "methods", "techniques", "items"];
function tags(r) {
  const out = [];
  for (const name of TAGS) {
    for (const item of Array.isArray(r.data[name]) ? r.data[name] : []) {
      if (typeof item === "string") out.push(item);
      else if (item && typeof item.name === "string") out.push(item.name);
    }
  }
  return out;
}

/** Sources that gave this record any field, from the provenance map ("collection/key/field" -> source). */
function sourcesOf(r) {
  const prefix = r.key === "main" && state.spec[r.collection]?.singleton ? `${r.collection}/` : `${r.collection}/${r.key}/`;
  const found = new Set();
  for (const [path, source] of Object.entries(state.provenance ?? {})) {
    if (path.startsWith(prefix) && source !== "__custom__" && source !== "derived") found.add(source);
  }
  return [...found];
}

function editedByHand(r) {
  const prefix = state.spec[r.collection]?.singleton ? `${r.collection}/` : `${r.collection}/${r.key}/`;
  return Object.values(state.decisions ?? {}).some((d) => d.source === "__custom__" && d.path.startsWith(prefix));
}

const isPrivate = (r) => r.data.visibility === "private";

/** The CVs (views) that print this record: a public section of the view takes its kind and doesn't leave it out. */
function shownOn(r) {
  const views = state.views ?? [];
  if (isPrivate(r)) return [];
  if (MASTHEAD.includes(r.collection)) return views.map((v) => v.key);
  const sections = doc().sections ?? [];
  return views
    .filter((v) =>
      sections.some(
        (s) =>
          s.view === v.key &&
          s.visibility === "public" &&
          s.contains?.includes(r.collection) &&
          (state.spec[r.collection]?.singleton ||
            (s.include?.length ? s.include.includes(r.key) : !(s.exclude ?? []).includes(r.key))),
      ),
    )
    .map((v) => v.key);
}

const viewName = (key) => t(state.views?.find((v) => v.key === key)?.label) || key;
const sourceLabel = (id) => state.sources?.find((s) => s.id === id)?.label ?? id;

/** Everything about a row the filters and the page need, computed once per render. */
function describe(r) {
  const on = shownOn(r);
  const sources = sourcesOf(r);
  return {
    ...r,
    title: rowTitle(r),
    sub: subtitleOf(r.data),
    excerpt: excerpt(r),
    tags: tags(r),
    on,
    sources,
    private: isPrivate(r),
    edited: editedByHand(r),
    disputed: r.data.confidence === "disputed",
    hay: fold(`${r.collection} ${r.key} ${JSON.stringify(r.data)}`),
  };
}

function passes(row) {
  if (filters.cv === "__none" && row.on.length) return false;
  if (filters.cv && filters.cv !== "__none" && !row.on.includes(filters.cv)) return false;
  if (filters.source && !row.sources.includes(filters.source)) return false;
  const words = fold(filters.q).split(/\s+/).filter(Boolean);
  return words.every((w) => row.hay.includes(w));
}

/* ---------------------------------------------------------------- render -- */

function recordRow(row) {
  const marks = [];
  if (row.private) marks.push(h("span", { class: "stamp is-quiet" }, icon("lock"), "private"));
  if (row.disputed) marks.push(h("span", { class: "stamp is-sienna" }, "disputed"));
  if (row.edited) marks.push(h("span", { class: "stamp is-teal" }, "edited"));

  const views = state.views ?? [];
  const onText = row.private
    ? "Private: on no CV"
    : !row.on.length
      ? "On no CV"
      : row.on.length === views.length && views.length > 1
        ? "On every CV"
        : `On ${row.on.map(viewName).join(", ")}`;

  const edit = h("button", {
    type: "button",
    class: "btn btn-quiet db-edit",
    "aria-label": `Edit ${row.title}`,
    onclick: () => openRecord(row.collection, row.key),
  }, icon("edit"), "Edit");

  return h("li", { class: `db-row${row.on.length ? "" : " is-off"}` },
    h("div", { class: "db-main" },
      h("p", { class: "db-title" }, h("span", { class: "db-name" }, row.title), row.sub ? h("span", { class: "db-sub" }, row.sub) : null),
      row.excerpt ? h("p", { class: "db-excerpt" }, row.excerpt) : null,
      row.tags.length
        ? h("p", { class: "db-tags" }, row.tags.slice(0, 8).join(" · "), row.tags.length > 8 ? ` · +${row.tags.length - 8}` : "")
        : null,
      h("p", { class: "db-meta" },
        h("span", { class: row.on.length ? "db-on" : "db-on is-none" }, onText),
        row.sources.length
          ? h("span", { class: "db-src", title: row.sources.map(sourceLabel).join("\n") },
              `from ${row.sources.slice(0, 3).join(", ")}${row.sources.length > 3 ? ` +${row.sources.length - 3}` : ""}`)
          : null,
        h("code", { class: "db-key" }, row.key)),
    ),
    h("div", { class: "db-side" }, marks, edit));
}

function select(label, value, options, onPick) {
  const s = h("select", { class: "input", "aria-label": label, onchange: (e) => onPick(e.target.value) },
    options.map(([k, name]) => h("option", { value: k, selected: k === value ? true : null }, name)));
  return h("div", { class: "select-wrap select-wrap-sm" }, s);
}

export function renderDatabank() {
  const root = box();
  if (!root || !state) return;

  const shelves = kinds().map(([title, names]) => [title, names.map((c) => [c, recordsOf(c).map(describe)])]);
  const all = shelves.flatMap(([, list]) => list.flatMap(([, rows]) => rows));
  if (!all.length) {
    root.replaceChildren(h("div", { class: "empty-state" },
      h("h2", { class: "empty-state-title" }, "Your databank is empty."),
      h("p", {}, "It is built from your own documents and answers. Run ", h("code", {}, "/onboard"), " in Claude Code to start it.")));
    return;
  }

  const views = state.views ?? [];
  const usedSources = [...new Set(all.flatMap((r) => r.sources))];
  const kindCount = shelves.reduce((n, [, list]) => n + list.filter(([, rows]) => rows.length).length, 0);
  const edited = all.filter((r) => r.edited).length;
  const off = all.filter((r) => !r.on.length).length;

  const lead = h("p", { class: "db-lead" },
    `${plural(all.length, "record")} in ${plural(kindCount, "kind")}, from ${plural(usedSources.length, "source")}. `,
    `${plural(views.length, "CV")} draw on it; ${off} ${off === 1 ? "record is" : "records are"} on none of them`,
    edited ? `, and ${edited} ${edited === 1 ? "was" : "were"} edited by hand.` : ".");

  // The contents: every kind and its count, a jump to its rows.
  const contents = h("nav", { class: "db-contents", "aria-label": "Kinds of record" },
    shelves.map(([title, list]) =>
      h("div", { class: "db-shelf" },
        h("p", { class: "db-shelf-title" }, title),
        h("ul", {}, list.map(([c, rows]) =>
          h("li", { class: rows.length ? "" : "is-zero" },
            h("button", {
              type: "button",
              class: "db-jump",
              "data-kind": c,
              onclick: () => {
                const target = document.getElementById(`db-${c}`);
                target?.scrollIntoView({ behavior: "smooth", block: "start" });
                target?.focus({ preventScroll: true });
              },
            }, h("span", { class: "n" }, rows.length), h("span", { class: "label" }, humanize(c)))))))));

  const results = h("div", { class: "db-results" });
  const shown = h("p", { class: "db-shown", role: "status" });

  const draw = () => {
    let n = 0;
    const parts = [];
    for (const [title, list] of shelves) {
      const sections = [];
      for (const [c, rows] of list) {
        const pass = rows.filter(passes);
        n += pass.length;
        if (!pass.length && (filters.q || filters.cv || filters.source || !rows.length)) continue;
        sections.push(h("section", { class: "db-kind", "aria-labelledby": `db-${c}` },
          h("h3", { class: "ruled-title", id: `db-${c}`, tabindex: "-1" }, humanize(c),
            h("span", { class: "aside" }, pass.length === rows.length ? rows.length : `${pass.length} of ${rows.length}`)),
          h("ul", { class: "ledger db-list" }, pass.map(recordRow))));
      }
      if (sections.length) parts.push(h("section", { class: "db-group", "aria-label": title }, h("h2", { class: "db-group-title" }, title), sections));
    }
    shown.textContent = n === all.length ? "" : `${n} of ${all.length} records shown`;
    for (const b of root.querySelectorAll(".db-jump")) {
      const c = b.dataset.kind;
      const rows = shelves.flatMap(([, list]) => list).find(([k]) => k === c)?.[1] ?? [];
      b.querySelector(".n").textContent = String(rows.filter(passes).length);
    }
    results.replaceChildren(...(parts.length ? parts : [h("p", { class: "empty" }, "No record matches these filters.")]));
  };

  const search = h("input", {
    type: "search",
    class: "input",
    value: filters.q,
    placeholder: "Search every record…",
    "aria-label": "Search every record",
    autocomplete: "off",
    oninput: (e) => { filters.q = e.target.value; draw(); },
  });
  const cvPick = select("Which CV", filters.cv, [["", "Any CV or none"], ...views.map((v) => [v.key, `On ${viewName(v.key)}`]), ["__none", "On no CV"]],
    (v) => { filters.cv = v; draw(); });
  const sourcePick = select("Source", filters.source,
    [["", "Any source"], ...usedSources.map((id) => [id, sourceLabel(id).length > 60 ? `${sourceLabel(id).slice(0, 58)}…` : sourceLabel(id)])],
    (v) => { filters.source = v; draw(); });
  const clear = h("button", {
    type: "button",
    class: "btn btn-quiet",
    onclick: () => {
      Object.assign(filters, { q: "", cv: "", source: "" });
      renderDatabank();
      box()?.querySelector("input[type=search]")?.focus();
    },
  }, "Clear");

  // Which CVs exist and how much of the databank each prints.
  const cvs = views.length
    ? h("section", { class: "db-cvs", "aria-labelledby": "db-cvs-title" },
        h("h2", { class: "ruled-title", id: "db-cvs-title" }, "The CVs that draw on it"),
        h("ul", { class: "ledger" }, views.map((v) => {
          const n = all.filter((r) => r.on.includes(v.key)).length;
          return h("li", { class: "db-cv" },
            h("span", { class: "db-name" }, viewName(v.key), v.isDefault ? h("span", { class: "db-sub" }, "default") : null),
            h("span", { class: "db-cv-n" }, `${n} of ${all.length} records`),
            h("button", {
              type: "button",
              class: "linkish",
              onclick: () => { filters.cv = v.key; renderDatabank(); document.getElementById("panel-databank")?.scrollTo({ top: 0 }); },
            }, "Show only these"));
        })))
    : null;

  root.replaceChildren(
    h("div", { class: "db-body" },
      lead,
      contents,
      h("div", { class: "db-tools" }, search, cvPick, sourcePick, clear, shown),
      results,
      cvs));
  draw();
}


export function initDatabank() {
  // Drawn when it's shown, and again when the snapshot changes while it is.
  addEventListener("halcyon:page", (e) => { if (e.detail.page === "databank") renderDatabank(); });
  addEventListener("cv:loaded", () => { if (document.body.dataset.page === "databank") renderDatabank(); });
}
