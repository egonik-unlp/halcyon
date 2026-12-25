// The Dashboard tab: board, applications, candidates and matches, ported from project-cover-letter's
// dashboard (its local server and the companion share this page). Plain DOM, no build step. Everything
// shown comes from GET /api/dashboard; edit controls exist only when state.editable is true, and they
// POST to /api/edit/*. Nothing here starts a model run.
//
// It renders inside a shadow root that links the app's base.css (tokens arrive by inheritance, so the
// app's theme switch restyles it too) and its own dashboard.css. It routes with "#/board",
// "#/applications", "#/stats", "#/candidates", "#/inbox" and "#/app/<id>/<tab>"; the app's margin links
// to them, and other hashes belong to the app's other pages. The Stats view lives in stats.js.
import { icon } from "./icons.js";
import { renderStats } from "./stats.js";

const host = document.getElementById("dashboard-root");
const shadow = host.attachShadow({ mode: "open" });
shadow.innerHTML = `
  <link rel="stylesheet" href="/base.css">
  <link rel="stylesheet" href="/dashboard.css">
  <header class="top">
    <nav class="seg views" aria-label="Show the applications as">
      <a class="seg-btn" href="#/board" data-view="board"><span data-icon="board"></span>Board</a>
      <a class="seg-btn" href="#/applications" data-view="applications"><span data-icon="list"></span>List</a>
    </nav>
    <div class="jump" role="search">
      <label class="sr-only" for="jump">Go to a company</label>
      <input id="jump" type="search" placeholder="Go to a company" autocomplete="off" spellcheck="false"
        role="combobox" aria-expanded="false" aria-controls="jump-list" aria-autocomplete="list" aria-describedby="jump-hint">
      <kbd class="jump-key" aria-hidden="true">/</kbd>
      <span id="jump-hint" class="sr-only">Type a company or role; arrow keys move, Enter opens. Press slash to come back here.</span>
      <ul id="jump-list" class="jump-list" role="listbox" aria-label="Companies" hidden></ul>
    </div>
    <p class="meta" id="meta"></p>
  </header>
  <p class="stale" id="stale" hidden></p>
  <div id="status" class="sr-only" role="status" aria-live="polite"></div>
  <main id="main" tabindex="-1"><p class="placeholder">Loading…</p></main>`;
const $ = (sel, root = shadow) => root.querySelector(sel);
for (const slot of shadow.querySelectorAll("[data-icon]")) slot.prepend(icon(slot.dataset.icon));
const ours = () => location.hash.startsWith("#/") || location.hash === "#dashboard";

const PIPELINE = ["submitted", "acknowledged", "assessment", "interview", "offer"];
const CLOSED = ["rejected", "no-reply", "withdrawn"];
const NOT_SENT = ["draft", "submit-blocked"];
const STAGE_NAMES = {
  submitted: "Submitted", acknowledged: "Acknowledged", assessment: "Assessment", interview: "Interview", offer: "Offer",
  rejected: "Rejected", "no-reply": "No reply", withdrawn: "Withdrawn", draft: "Draft", "submit-blocked": "Submit blocked",
};
const TABS = [["package", "Package"], ["timeline", "Timeline"], ["letter", "Letter"], ["cv", "CV"], ["posting", "Posting"], ["emails", "Emails"]];
const STALE_MS = 24 * 3600 * 1000;

const ui = {
  data: null,
  error: null,
  lang: null,
  lists: {}, // view -> { q, sel, sort, group }: the filters of each listing
  visible: {}, // view -> ids in the order shown, for focus after a decision
  // A phone opens a listing on its results, with the filters folded under one line.
  facetsOpen: !matchMedia("(max-width: 820px)").matches,
  boardStage: null, // the stage a phone's board shows (it shows one at a time)
  local: new Map(), // appId -> { research, citations } (local backend only)
  focusAfter: null, // selector to focus after the next render
};

// ---------- helpers ----------

function esc(text) {
  return String(text ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
}

function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "html") el.innerHTML = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  // Infinity: a child may be a list of lists (each section of a list gives a <dt> and a <dd>).
  for (const c of children.flat(Infinity)) if (c !== null && c !== undefined && c !== false) el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  return el;
}

function safeUrl(url) {
  try {
    const u = new URL(url);
    return u.protocol === "https:" || u.protocol === "http:" ? u.href : null;
  } catch {
    return null;
  }
}

/** Inline markdown on already-escaped text: links, bare URLs, bold, italics, code. */
function inline(escaped) {
  return escaped
    .replace(/`([^`]+)`/g, "<code>$1</code>")
    .replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, (_, t, u) => `<a href="${u}" target="_blank" rel="noreferrer">${t}</a>`)
    .replace(/(^|[\s(])(https?:\/\/[^\s<)]+)/g, (_, pre, u) => `${pre}<a href="${u}" target="_blank" rel="noreferrer">${u}</a>`)
    .replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>")
    .replace(/(^|[^*])\*([^*\s][^*]*)\*/g, "$1<em>$2</em>");
}

/** A small markdown renderer: headings, lists, paragraphs. Input is escaped first. */
function markdown(text) {
  const out = [];
  let para = [];
  let list = null;
  const flushPara = () => {
    if (para.length) out.push(`<p>${inline(para.join(" "))}</p>`);
    para = [];
  };
  const flushList = () => {
    if (list) out.push(`<${list.tag}>${list.items.map((i) => `<li>${inline(i)}</li>`).join("")}</${list.tag}>`);
    list = null;
  };
  for (const raw of esc(text).split("\n")) {
    const line = raw.trimEnd();
    const head = /^(#{1,4})\s+(.*)$/.exec(line);
    const bullet = /^\s*[-*•]\s+(.*)$/.exec(line);
    const num = /^\s*\d+[.)]\s+(.*)$/.exec(line);
    if (head) {
      flushPara(); flushList();
      const n = Math.min(head[1].length + 2, 5);
      out.push(`<h${n}>${inline(head[2])}</h${n}>`);
    } else if (bullet || num) {
      flushPara();
      const tag = bullet ? "ul" : "ol";
      if (!list || list.tag !== tag) { flushList(); list = { tag, items: [] }; }
      list.items.push((bullet ?? num)[1]);
    } else if (!line.trim()) {
      flushPara(); flushList();
    } else {
      flushList();
      para.push(line.trim());
    }
  }
  flushPara(); flushList();
  return out.join("\n");
}

const today = () => new Date().toISOString().slice(0, 10);

function fullDate(iso) {
  const d = new Date(`${iso}T12:00:00`);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleDateString("en-GB", { day: "numeric", month: "long", year: "numeric" });
}

/** A date as text, with the full date for screen readers; "date unknown" spelled out. */
function dateText(iso, known = true) {
  if (!known) return h("span", { class: "unknown" }, "date unknown");
  if (!iso) return h("span", { class: "unknown" }, "—");
  return h("time", { datetime: iso, "aria-label": fullDate(iso) }, iso);
}

function daysSince(iso) {
  if (!iso) return null;
  return Math.max(0, Math.round((Date.parse(today()) - Date.parse(iso)) / 86400000));
}

function ago(iso) {
  const mins = Math.round((Date.now() - Date.parse(iso)) / 60000);
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins} min ago`;
  const hours = Math.round(mins / 60);
  if (hours < 48) return `${hours} h ago`;
  return `${Math.round(hours / 24)} days ago`;
}

function stageChip(stage) {
  return h("span", { class: `chip ring stage-${stage}` }, h("span", { class: "sr-only" }, "stage: "), STAGE_NAMES[stage] ?? stage);
}

function sourceChip(source) {
  const label = source.kind === "email" ? `email ${source.inbox ?? ""}`.trim() : source.kind;
  return h("span", { class: `chip src src-${source.kind}` }, h("span", { class: "sr-only" }, "source: "), label);
}

function siteChip(source) {
  const url = safeUrl(source.url);
  return url
    ? h("a", { class: "chip src", href: url, target: "_blank", rel: "noreferrer" }, source.site, h("span", { class: "sr-only" }, " (opens the posting)"))
    : h("span", { class: "chip src" }, source.site);
}

function fileUrl(appId, name) {
  return `/api/app/${encodeURIComponent(appId)}/file/${encodeURIComponent(name)}`;
}

function announce(text) {
  const el = $("#status");
  el.textContent = "";
  // a fresh text node so the same message is announced twice in a row
  requestAnimationFrame(() => { el.textContent = text; });
}

async function api(path, init) {
  const res = await fetch(path, init);
  let body = null;
  try { body = await res.json(); } catch { /* not JSON */ }
  if (!res.ok) throw new Error(body?.error ?? `${res.status} ${res.statusText}`);
  return body;
}

async function edit(kind, payload) {
  return api(`/api/edit/${kind}`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(payload) });
}

const editable = () => ui.data?.editable === true;
const findApp = (id) => ui.data.applications.find((a) => a.id === id);

// ---------- routing ----------

function route() {
  const [path, query = ""] = location.hash.replace(/^#\/?/, "").split("?");
  const hash = decodeURIComponent(path);
  const [view, id, tab] = hash.split("/");
  if (view === "app" && id) return { view: "app", id, tab: TABS.some(([k]) => k === tab) || tab === "research" ? tab : "package" };
  if (["board", "applications", "stats", "candidates", "inbox"].includes(view)) return { view, query };
  // a bare application id, as the old page linked
  if (hash && ui.data?.applications.some((a) => a.id === hash)) return { view: "app", id: hash, tab: "package" };
  return { view: "board" };
}

function go(hash) {
  if (location.hash === hash) render();
  else location.hash = hash;
}

// ---------- chrome ----------

function renderChrome(r) {
  const d = ui.data;
  host.dataset.view = r.view;
  // The head: the Board/List switch on those views, the company jump everywhere, and in the companion
  // which revision of the store it holds and when it arrived.
  for (const a of shadow.querySelectorAll("nav a[data-view]")) {
    const current = a.dataset.view === r.view;
    if (current) a.setAttribute("aria-current", "page");
    else a.removeAttribute("aria-current");
  }
  const stale = $("#stale");
  if (!d) {
    $("#meta").textContent = "";
    stale.hidden = true;
    return;
  }
  if (editable()) {
    $("#meta").textContent = "";
    stale.hidden = true;
  } else {
    const meta = $("#meta");
    meta.replaceChildren(
      "Read-only · ",
      d.revision ? h("span", { class: "rev" }, `rev ${d.revision}`) : null,
      d.revision ? " · " : null,
      `updated ${ago(d.generatedAt)}`);
    meta.title = `The store as of ${d.revision ? `revision ${d.revision}, ` : ""}pushed ${fullDate(d.generatedAt.slice(0, 10))}. `
      + "Changes are made on your machine and arrive with the next push; its margin shows the revision it is at.";
    // A push only goes out when something on these pages changed, so a quiet week is not stale data.
    const old = Date.now() - Date.parse(d.generatedAt) > STALE_MS;
    stale.hidden = !old;
    stale.textContent = old ? `Nothing new has arrived for ${ago(d.generatedAt).replace(/ ago$/, "")}. If you changed something since, compare the revision with your machine's.` : "";
  }
}

// ---------- jump to a company ----------
//
// The quickest way to one company: type part of its name (or the role) and Enter opens its
// application; a candidate not applied to opens the Candidates list on it. A name that starts with what
// was typed ranks above one that only contains it, so "sela" finds Sela before TeselaGen. "/" anywhere
// outside a text field comes back here.

const JUMP_MAX = 8;
const jump = { items: [], active: 0 };

function jumpMatches(text) {
  const q = fold(text).trim();
  if (!q || !ui.data) return [];
  const rank = (company, role) => {
    const c = fold(company);
    if (c === q) return 0;
    if (c.startsWith(q)) return 1;
    if (c.split(/[^a-z0-9]+/).some((w) => w.startsWith(q))) return 2;
    if (c.includes(q)) return 3;
    return fold(role).includes(q) ? 4 : -1;
  };
  const found = [];
  for (const a of ui.data.applications) {
    const r = rank(a.company, a.role);
    if (r >= 0) found.push({ r, kind: 0, when: a.lastEventDate ?? a.appliedOn ?? "", company: a.company, role: a.role, stage: a.stage, href: `#/app/${encodeURIComponent(a.id)}` });
  }
  for (const c of ui.data.candidates) {
    if (c.appId) continue; // its application is listed already
    const r = rank(c.company, c.role);
    if (r >= 0) found.push({ r, kind: 1, when: c.firstSeen ?? "", company: c.company, role: c.role, state: c.state, href: `#/candidates?q=${encodeURIComponent(c.company)}` });
  }
  return found.sort((x, y) => x.r - y.r || x.kind - y.kind || y.when.localeCompare(x.when)).slice(0, JUMP_MAX);
}

function jumpClose() {
  const input = $("#jump");
  $("#jump-list").hidden = true;
  input.setAttribute("aria-expanded", "false");
  input.removeAttribute("aria-activedescendant");
}

function jumpDraw() {
  const input = $("#jump"), list = $("#jump-list");
  jump.items = jumpMatches(input.value);
  jump.active = Math.min(jump.active, Math.max(0, jump.items.length - 1));
  if (!input.value.trim()) return jumpClose();
  list.replaceChildren(...(jump.items.length
    ? jump.items.map((m, i) => h("li", {
        id: `jump-${i}`, role: "option", class: "jump-item", "aria-selected": String(i === jump.active),
        onmousedown: (e) => e.preventDefault(), // keep the focus in the box until we go
        onclick: () => jumpGo(i),
      },
      h("span", { class: "jump-who" }, h("b", {}, m.company), m.role ? ` ${m.role}` : ""),
      m.kind === 0 ? stageChip(m.stage) : h("span", { class: `chip cstate cstate-${m.state}` }, `Candidate · ${CANDIDATE_STATES[m.state] ?? m.state}`)))
    : [h("li", { class: "jump-none", role: "option", "aria-disabled": "true" }, "No company or role matches")]));
  list.hidden = false;
  input.setAttribute("aria-expanded", "true");
  if (jump.items.length) input.setAttribute("aria-activedescendant", `jump-${jump.active}`);
  else input.removeAttribute("aria-activedescendant");
}

function jumpGo(i) {
  const m = jump.items[i];
  if (!m) return;
  const input = $("#jump");
  input.value = "";
  jumpClose();
  input.blur();
  go(m.href);
}

{
  const input = $("#jump");
  input.addEventListener("input", () => { jump.active = 0; jumpDraw(); });
  input.addEventListener("focus", () => { if (input.value.trim()) jumpDraw(); });
  input.addEventListener("blur", () => jumpClose());
  input.addEventListener("keydown", (e) => {
    const n = jump.items.length;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      if (!n) return;
      e.preventDefault();
      jump.active = (jump.active + (e.key === "ArrowDown" ? 1 : n - 1)) % n;
      jumpDraw();
      $(`#jump-${jump.active}`)?.scrollIntoView({ block: "nearest" });
    } else if (e.key === "Enter") {
      e.preventDefault();
      jumpGo(jump.active);
    } else if (e.key === "Escape") {
      if (input.value) { e.preventDefault(); input.value = ""; jumpClose(); }
      else input.blur();
    }
  });
  // "/" from anywhere on these pages, unless typing or holding a modifier (those are the browser's).
  document.addEventListener("keydown", (e) => {
    if (e.key !== "/" || !ours() || e.metaKey || e.ctrlKey || e.altKey) return;
    const origin = e.composedPath?.()[0] ?? e.target;
    if (origin.closest?.("textarea, input, select, [contenteditable]")) return;
    e.preventDefault();
    input.focus();
    input.select();
  });
}

// ---------- board ----------

function card(a) {
  const days = daysSince(a.lastEventDate);
  return h("li", {},
    h("a", { class: "card", href: `#/app/${encodeURIComponent(a.id)}` },
      h("span", { class: "company" }, a.company),
      h("span", { class: "role" }, a.role ?? "No role recorded"),
      h("span", { class: "card-meta" },
        a.channel ?? "channel not recorded",
        days === null ? "" : ` · ${days}d`,
        days === null ? null : h("span", { class: "sr-only" }, ` (${days} ${days === 1 ? "day" : "days"} since the last event)`)),
    ));
}

function column(stage, apps, extraClass = "") {
  const id = `col-${stage}`;
  const sorted = apps.filter((a) => a.stage === stage).sort((x, y) => (y.lastEventDate ?? "").localeCompare(x.lastEventDate ?? "") || x.company.localeCompare(y.company));
  const picked = stage === ui.boardStage ? " is-picked" : "";
  return h("section", { class: `column ${extraClass}${sorted.length ? "" : " is-empty"}${picked}`, id: `stage-${stage}`, "aria-labelledby": id },
    h("h2", { id, "aria-label": `${STAGE_NAMES[stage]}, ${sorted.length} application${sorted.length === 1 ? "" : "s"}` },
      STAGE_NAMES[stage], " ", h("span", { class: "count" }, sorted.length)),
    sorted.length ? h("ul", { class: "cards" }, sorted.map(card)) : h("p", { class: "none" }, "None"),
  );
}

/**
 * A phone has no room for seven columns side by side, and stacked they make one endless scroll. There the
 * board shows one stage at a time, picked from a strip of every stage and its count (hidden on a wide
 * screen, where every column shows). It opens on the furthest stage that holds anything.
 */
function stagePicker(stages, apps) {
  const count = (s) => apps.filter((a) => a.stage === s).length;
  if (!stages.includes(ui.boardStage)) {
    ui.boardStage = [...PIPELINE].reverse().find((s) => count(s) > 0) ?? stages.find((s) => count(s) > 0) ?? PIPELINE[0];
  }
  const groups = [["In progress", PIPELINE], ["Closed", CLOSED], ["Not sent", stages.filter((s) => NOT_SENT.includes(s))]];
  return h("div", { class: "stage-pick", role: "group", "aria-label": "Stage to show" },
    groups.filter(([, list]) => list.length).map(([title, list]) =>
      h("div", { class: "stage-pick-row" },
        h("span", { class: "stage-pick-title", "aria-hidden": "true" }, title),
        list.map((s) => h("button", {
          type: "button",
          class: `stage-btn stage-${s}${count(s) ? "" : " is-zero"}`,
          "aria-pressed": String(s === ui.boardStage),
          "aria-controls": `stage-${s}`,
          onclick: () => {
            ui.boardStage = s;
            ui.focusAfter = `.stage-btn.stage-${s}`;
            render();
          },
        }, h("span", { class: "n" }, count(s)), STAGE_NAMES[s])))));
}

function renderBoard() {
  const apps = ui.data.applications;
  if (!apps.length) return h("p", { class: "placeholder" }, "No applications yet.");
  const notSent = NOT_SENT.filter((s) => ui.data.stages[s] > 0);
  const picker = stagePicker([...PIPELINE, ...CLOSED, ...notSent], apps);
  return h("div", { class: "board-wrap" },
    h("h2", { class: "sr-only" }, "Board"),
    picker,
    h("div", { class: "board" },
      h("div", { class: "lane" }, PIPELINE.map((s) => column(s, apps))),
      h("div", { class: "lane closed", role: "group", "aria-label": "Closed" }, h("p", { class: "lane-title", "aria-hidden": "true" }, "Closed"), CLOSED.map((s) => column(s, apps, "muted"))),
      notSent.length ? h("div", { class: "lane closed", role: "group", "aria-label": "Not sent" }, h("p", { class: "lane-title", "aria-hidden": "true" }, "Not sent"), notSent.map((s) => column(s, apps, "muted"))) : null,
    ),
  );
}

// ---------- applications list ----------

// ---------- listings: search, facets, sort and grouping (Applications and Candidates) ----------
//
// A listing spec describes how to search, filter, sort and group one kind of item. The filters live in
// ui.lists[view] and in the URL (#/candidates?state=new&mode=remote&q=python), so a filtered view can be
// bookmarked, and coming back to the view keeps the last filters.

const fold = (s) => String(s ?? "").normalize("NFKD").replace(/[̀-ͯ]/g, "").toLowerCase();
const searchText = new WeakMap();

function bucketDays(iso, edges) {
  const d = daysSince(iso);
  if (d === null) return "unknown";
  return edges.find(([max]) => d <= max)[1];
}

function listState(spec, query) {
  const fresh = () => ({ q: "", sel: Object.fromEntries(spec.facets.map((f) => [f.key, new Set(spec.defaults.facets?.[f.key] ?? [])])), sort: spec.defaults.sort, group: spec.defaults.group ?? "none" });
  if (query) {
    const st = fresh();
    for (const f of spec.facets) st.sel[f.key].clear();
    for (const part of query.split("&")) {
      const [k, v = ""] = part.split("=");
      const vals = v.split(",").filter(Boolean).map(decodeURIComponent);
      if (k === "q") st.q = vals.join(",");
      else if (k === "sort" && spec.sorts.some((s) => s.key === vals[0])) st.sort = vals[0];
      else if (k === "group" && (vals[0] === "none" || spec.groups.some((g) => g.key === vals[0]))) st.group = vals[0];
      else if (st.sel[k]) for (const x of vals) st.sel[k].add(x);
    }
    ui.lists[spec.view] = st;
  }
  ui.lists[spec.view] ??= fresh();
  return ui.lists[spec.view];
}

function listQuery(spec, st) {
  const parts = [];
  if (st.q.trim()) parts.push(`q=${encodeURIComponent(st.q.trim())}`);
  for (const f of spec.facets) if (st.sel[f.key].size) parts.push(`${f.key}=${[...st.sel[f.key]].map(encodeURIComponent).join(",")}`);
  if (st.sort !== spec.defaults.sort) parts.push(`sort=${st.sort}`);
  if (st.group !== (spec.defaults.group ?? "none")) parts.push(`group=${st.group}`);
  return parts.join("&");
}

function facetMatch(item, f, set) {
  if (!set.size) return true;
  const vals = f.values(item);
  return f.all ? [...set].every((v) => vals.includes(v)) : vals.some((v) => set.has(v));
}

function textMatch(spec, item, words) {
  if (!words.length) return true;
  let text = searchText.get(item);
  if (text === undefined) searchText.set(item, (text = fold(spec.text(item))));
  return words.every((w) => text.includes(w));
}

/** Items passing the search and every facet except `skip` (for that facet's own counts). */
function passing(spec, st, items, skip) {
  const words = fold(st.q).split(/\s+/).filter(Boolean);
  return items.filter((it) => textMatch(spec, it, words) && spec.facets.every((f) => f.key === skip || facetMatch(it, f, st.sel[f.key])));
}

function tally(spec, f, items) {
  const counts = new Map();
  for (const it of items) for (const v of new Set(f.values(it))) counts.set(v, (counts.get(v) ?? 0) + 1);
  return counts;
}

function ordered(f, counts) {
  const order = f.order ?? [];
  return [...counts.keys()].sort((a, b) => {
    const ia = order.indexOf(a), ib = order.indexOf(b);
    if (ia !== -1 || ib !== -1) return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
    return counts.get(b) - counts.get(a) || a.localeCompare(b);
  });
}

const valueName = (f, v) => f.names?.[v] ?? v;

/**
 * The whole listing: toolbar (search, sort, group, clear), facet chips with live counts, and the results.
 * spec.renderRows(rows, group) returns the result nodes; spec.empty is the no-match text.
 */
function renderListing(spec, r) {
  const all = spec.items();
  const st = listState(spec, r.query);
  const results = h("div", { id: `${spec.view}-results`, tabindex: "-1" });
  const shown = h("span", { class: "shown", role: "status" });
  const activeNote = h("span", { class: "active-count" });
  const facetNodes = [];

  const sync = () => {
    const q = listQuery(spec, st);
    history.replaceState(null, "", `#/${spec.view}${q ? `?${q}` : ""}`);
  };

  const update = () => {
    const rows = passing(spec, st, all).sort(spec.sorts.find((s) => s.key === st.sort).cmp);
    ui.visible[spec.view] = rows.map((x) => x.id);
    shown.textContent = rows.length === all.length ? `${all.length} shown` : `${rows.length} of ${all.length} shown`;
    const active = spec.facets.reduce((n, f) => n + st.sel[f.key].size, 0) + (st.q.trim() ? 1 : 0);
    activeNote.textContent = active ? ` · ${active} active` : "";
    clear.disabled = listQuery(spec, st) === "";
    for (const { f, buttons } of facetNodes) {
      const counts = tally(spec, f, passing(spec, st, all, f.key));
      for (const [v, btn] of buttons) {
        const n = counts.get(v) ?? 0;
        const on = st.sel[f.key].has(v);
        btn.setAttribute("aria-pressed", String(on));
        btn.querySelector(".n").textContent = String(n);
        btn.classList.toggle("zero", n === 0 && !on);
      }
    }
    if (!rows.length) {
      results.replaceChildren(h("p", { class: "placeholder" }, spec.empty));
    } else if (st.group === "none") {
      results.replaceChildren(spec.renderRows(rows, null));
    } else {
      const g = spec.groups.find((x) => x.key === st.group);
      const byKey = new Map();
      for (const it of rows) {
        const k = g.of(it);
        if (!byKey.has(k)) byKey.set(k, []);
        byKey.get(k).push(it);
      }
      const keys = [...byKey.keys()].sort((a, b) => {
        const o = g.order ?? [];
        const ia = o.indexOf(a), ib = o.indexOf(b);
        if (ia !== -1 || ib !== -1) return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
        return g.desc ? b.localeCompare(a) : a.localeCompare(b);
      });
      results.replaceChildren(...keys.map((k, i) =>
        h("section", { class: "group", "aria-labelledby": `${spec.view}-g${i}` },
          h("h3", { id: `${spec.view}-g${i}`, tabindex: "-1" }, g.names?.[k] ?? k, " ", h("span", { class: "count" }, byKey.get(k).length)),
          spec.renderRows(byKey.get(k), g))));
    }
  };

  const changed = () => { sync(); update(); };

  const facets = spec.facets.map((f) => {
    const counts = tally(spec, f, all);
    // A facet with a single value overall can't narrow anything: leave it out (unless it's selected).
    if (counts.size < 2 && !st.sel[f.key].size) return null;
    const values = ordered(f, counts);
    for (const v of st.sel[f.key]) if (!values.includes(v)) values.push(v);
    const buttons = new Map();
    const chip = (v) => {
      const b = h("button", {
        type: "button", class: "fchip", "aria-pressed": "false",
        onclick: () => {
          const set = st.sel[f.key];
          set.has(v) ? set.delete(v) : set.add(v);
          changed();
        },
      }, valueName(f, v), " ", h("span", { class: "n" }, ""));
      buttons.set(v, b);
      return b;
    };
    // Long facets collapse past a dozen values, so no facet becomes a wall of buttons.
    const limit = f.limit ?? 12;
    const head = values.slice(0, limit), rest = values.slice(limit);
    facetNodes.push({ f, buttons });
    return h("fieldset", { class: "facet" },
      h("legend", {}, f.label, f.all ? h("span", { class: "hint" }, " (all of)") : null),
      h("div", { class: "chips" }, head.map(chip),
        rest.length ? h("details", { class: "more" }, h("summary", {}, `${rest.length} more`), h("div", { class: "chips" }, rest.map(chip))) : null));
  });

  const search = h("input", {
    type: "search", value: st.q, placeholder: spec.placeholder, "aria-label": spec.placeholder,
    oninput: (e) => { st.q = e.target.value; changed(); },
  });
  const select = (label, value, options, onPick) =>
    h("label", { class: "pick" }, `${label} `,
      h("select", { onchange: (e) => { onPick(e.target.value); changed(); } },
        options.map(([k, name]) => h("option", { value: k, selected: k === value }, name))));
  const clear = h("button", {
    type: "button",
    onclick: () => {
      st.q = "";
      search.value = "";
      for (const f of spec.facets) st.sel[f.key].clear();
      changed();
      search.focus();
    },
  }, "Clear filters");

  const toolbar = h("div", { class: "filters" },
    search,
    select("Sort", st.sort, spec.sorts.map((s) => [s.key, s.label]), (v) => { st.sort = v; }),
    select("Group", st.group, [["none", "No grouping"], ...spec.groups.map((g) => [g.key, g.label])], (v) => { st.group = v; }),
    clear);
  const facetBox = h("details", { class: "facets", open: ui.facetsOpen },
    h("summary", {}, "Filters", activeNote),
    h("div", { class: "facet-grid" }, facets));
  facetBox.addEventListener("toggle", () => { ui.facetsOpen = facetBox.open; });

  sync();
  update();
  return h("section", { class: "panel listing", "aria-labelledby": `${spec.view}-h` },
    h("div", { class: "list-head" }, h("h2", { id: `${spec.view}-h`, class: "view-title" }, spec.title), shown),
    toolbar, facetBox, results);
}

// ---------- applications ----------

const STAGE_ORDER = [...PIPELINE, ...CLOSED, ...NOT_SENT];
// The languages halcyon can write in; the store's own, main first, come in the manifest (`languages`).
const LANG_NAMES = { en: "English", es: "Spanish", de: "German", fr: "French", pt: "Portuguese", it: "Italian" };
const storeLanguages = () => ui.data?.languages ?? [];
/** Codes in the store's order, then any other. */
const byStoreOrder = (codes) => {
  const order = storeLanguages();
  const rank = (c) => (order.includes(c) ? order.indexOf(c) : order.length);
  return [...codes].sort((x, y) => rank(x) - rank(y) || x.localeCompare(y));
};

const APPLICATIONS = {
  view: "applications",
  title: "Applications",
  placeholder: "Search company, role, channel, posting",
  empty: "No applications match these filters.",
  items: () => ui.data.applications,
  text: (a) => [a.company, a.role, a.id, a.channel, a.posting].join(" "),
  facets: [
    { key: "stage", label: "Stage", values: (a) => [a.stage], order: STAGE_ORDER, names: STAGE_NAMES },
    { key: "channel", label: "Channel", values: (a) => [a.channel ?? "not recorded"] },
    { key: "sent", label: "Sent", values: (a) => [bucketDays(a.appliedOn, [[7, "this week"], [30, "8–30 days ago"], [Infinity, "older"]])], order: ["this week", "8–30 days ago", "older"] },
    { key: "activity", label: "Last news", values: (a) => [daysSince(a.lastEventDate ?? a.appliedOn) > 14 ? "quiet 14+ days" : "within 14 days"], order: ["within 14 days", "quiet 14+ days"] },
    { key: "letter", label: "Letter", values: (a) => (Object.keys(a.letters).length ? Object.keys(a.letters) : ["none"]), names: { ...LANG_NAMES, none: "No letter" }, get order() { return [...storeLanguages(), "none"]; } },
    { key: "cv", label: "Tailored CV", values: (a) => (Object.keys(a.cv).length ? Object.keys(a.cv) : ["none"]), names: { ...LANG_NAMES, none: "No CV" }, get order() { return [...storeLanguages(), "none"]; } },
    { key: "emails", label: "Emails", values: (a) => [a.emails.length ? "some" : "none"], names: { some: "With emails", none: "No emails" } },
  ],
  sorts: [
    { key: "newest", label: "Newest sent", cmp: (x, y) => y.appliedOn.localeCompare(x.appliedOn) || x.company.localeCompare(y.company) },
    { key: "oldest", label: "Oldest sent", cmp: (x, y) => x.appliedOn.localeCompare(y.appliedOn) || x.company.localeCompare(y.company) },
    { key: "quiet", label: "Quiet longest", cmp: (x, y) => (x.lastEventDate ?? x.appliedOn).localeCompare(y.lastEventDate ?? y.appliedOn) },
    { key: "stage", label: "Stage", cmp: (x, y) => STAGE_ORDER.indexOf(x.stage) - STAGE_ORDER.indexOf(y.stage) || y.appliedOn.localeCompare(x.appliedOn) },
    { key: "company", label: "Company A–Z", cmp: (x, y) => fold(x.company).localeCompare(fold(y.company)) || y.appliedOn.localeCompare(x.appliedOn) },
  ],
  groups: [
    { key: "stage", label: "By stage", of: (a) => a.stage, order: STAGE_ORDER, names: STAGE_NAMES },
    { key: "channel", label: "By channel", of: (a) => a.channel ?? "not recorded" },
    { key: "month", label: "By month sent", of: (a) => a.appliedOn.slice(0, 7), desc: true },
    { key: "company", label: "By company", of: (a) => a.company },
  ],
  defaults: { sort: "newest", group: "none" },
  renderRows: (rows) =>
    h("div", { class: "table-wrap" }, h("table", { class: "apps" },
      h("thead", {}, h("tr", {}, ["Sent", "Company", "Role", "Stage", "Channel", "Letter", "Last news"].map((t) => h("th", { scope: "col" }, t)))),
      h("tbody", {}, rows.map((a) =>
        h("tr", {},
          h("td", { class: "date sent" }, dateText(a.appliedOn)),
          h("td", { class: "company" }, h("a", { href: `#/app/${encodeURIComponent(a.id)}` }, a.company)),
          h("td", { class: "role" }, a.role ?? "—"),
          h("td", { class: "stage" }, stageChip(a.stage)),
          h("td", { class: "channel" }, a.channel ?? "—"),
          h("td", { class: `langs${Object.keys(a.letters).length ? "" : " is-none"}` }, Object.keys(a.letters).join(" ") || "—"),
          h("td", { class: `date news${a.lastEventDate ? "" : " is-none"}` }, a.lastEventDate ? `${daysSince(a.lastEventDate)} d ago` : "—")))))),
};

function renderApplications(r) {
  if (!ui.data.applications.length) return h("p", { class: "placeholder" }, "No applications yet.");
  return renderListing(APPLICATIONS, r);
}


// ---------- application detail ----------

function renderDetail(r) {
  const a = findApp(r.id);
  if (!a) return h("p", { class: "placeholder" }, `No application ${r.id}. `, h("a", { href: "#/board" }, "Back to the board"));
  const url = safeUrl(a.url);
  const tabs = editable() ? [...TABS, ["research", "Research"]] : TABS;
  const current = tabs.some(([k]) => k === r.tab) ? r.tab : "package";

  const tabButtons = tabs.map(([key, label]) =>
    h("button", {
      type: "button", role: "tab", id: `tab-${key}`, "aria-controls": "tabpanel",
      "aria-selected": String(key === current), tabindex: key === current ? "0" : "-1",
      onclick: () => go(`#/app/${encodeURIComponent(a.id)}/${key}`),
      onkeydown: (e) => {
        const i = tabs.findIndex(([k]) => k === key);
        const next = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: tabs.length - 1 }[e.key];
        if (next === undefined) return;
        e.preventDefault();
        const k = tabs[(next + tabs.length) % tabs.length][0];
        ui.focusAfter = `#tab-${k}`;
        go(`#/app/${encodeURIComponent(a.id)}/${k}`);
      },
    }, label));

  const panel = { package: renderPackage, timeline: renderTimeline, letter: renderLetter, cv: renderCv, posting: renderPosting, emails: renderEmails, research: renderResearch }[current](a);

  return h("article", { class: "panel detail", "aria-labelledby": "detail-h" },
    h("p", { class: "back" }, h("a", { href: "#/board" }, icon("back", { cls: "icon-sm" }), "Board"), h("a", { href: "#/applications" }, icon("list", { cls: "icon-sm" }), "List")),
    h("header", { class: "detail-head" },
      h("h2", { id: "detail-h" }, a.company, a.role ? h("span", { class: "role" }, ` — ${a.role}`) : null),
      h("div", { class: "facts" },
        stageChip(a.stage),
        a.stageDate ? h("span", {}, "since ", dateText(a.stageDate, a.stageDateKnown)) : null,
        h("span", {}, a.channel ?? "channel not recorded"),
        url ? h("a", { href: url, target: "_blank", rel: "noreferrer" }, "posting ", icon("external", { cls: "icon-sm" }), h("span", { class: "sr-only" }, "(opens in a new tab)")) : null,
        h("code", {}, a.id)),
    ),
    h("div", { class: "tabs", role: "tablist", "aria-label": "Application detail" }, tabButtons),
    h("div", { id: "tabpanel", role: "tabpanel", "aria-labelledby": `tab-${current}`, tabindex: "0" }, panel),
  );
}

// ---------- the package: everything sent for one posting, at a glance ----------

/** A check verdict as text and mark, never by colour alone. */
function checkMark(check) {
  if (!check?.result) return h("span", { class: "chip" }, "not checked");
  const r = check.result;
  const n = r.problems?.length ?? 0;
  const head = r.ok ? h("span", { class: "chip v-ok" }, icon("check", { cls: "icon-sm" }), "check passed") : h("span", { class: "chip v-bad" }, icon("x", { cls: "icon-sm" }), `check: ${n} problem${n === 1 ? "" : "s"}`);
  if (r.ok && !r.reviewReminders?.length) return head;
  return h("details", { class: "check-details" },
    h("summary", {}, head, r.checkedAt ? h("span", { class: "muted" }, ` ${r.checkedAt.slice(0, 10)}`) : null),
    n ? h("ul", {}, r.problems.map((p) => h("li", {}, h("code", {}, p.rule), " ", p.message))) : null,
    r.reviewReminders?.length
      ? h("div", {}, h("p", { class: "note" }, "To confirm when you review it:"),
          h("ul", {}, r.reviewReminders.map((m) => h("li", {}, h("code", {}, m.hint), " must not imply: ", (m.mustNotImply ?? []).join("; ")))))
      : null);
}

function renderPackage(a) {
  const box = h("div", { class: "package" });
  const terms = a.events.flatMap((e) => e.agreements ?? []);
  const link = (tab, text) => h("a", { href: `#/app/${encodeURIComponent(a.id)}/${tab}` }, text);
  const draw = (local) => {
    const langs = byStoreOrder(new Set([...Object.keys(a.letters), ...Object.keys(a.cv), ...(local?.answers ?? []).map((x) => x.lang)]));
    const checkOf = (kind, lang) => local?.checks?.find((c) => c.kind === kind && c.lang === lang);
    const review = [];
    if (a.approved) review.push(h("span", { class: "chip v-ok" }, icon("check", { cls: "icon-sm" }), "approved by you"));
    if (local) {
      review.push(local.readyBlocker
        ? h("span", { class: "chip v-bad" }, `not ready for review: ${local.readyBlocker}`)
        : h("span", { class: "chip v-ok" }, "ready for review"));
      if (!["draft", "submit-blocked"].includes(a.stage)) {
        // sent already: the gate no longer matters
      } else if (local.submitGate) {
        review.push(h("span", { class: "chip" }, `can't submit yet: ${local.submitGate}`));
      } else {
        review.push(h("span", { class: "chip v-ok" }, "cleared to submit"));
      }
    }
    const blocked = a.events.find((e) => e.type === "submit-blocked");
    const rows = langs.map((l) => {
      const letter = a.letters[l];
      const cv = a.cv[l];
      const answers = local?.answers?.filter((x) => x.lang === l) ?? [];
      return h("tr", { lang: l },
        h("th", { scope: "row" }, LANG_NAMES[l] ?? l.toUpperCase()),
        h("td", {}, cv
          ? h("div", {}, link("cv", "CV"), cv.pdf ? [" · ", h("a", { href: fileUrl(a.id, cv.pdf), target: "_blank" }, "PDF", icon("external", { cls: "icon-sm", label: "opens in a new tab" }))] : " · not rendered",
              cv.pages ? ` · ${cv.pages} p` : "", h("div", {}, checkMark(checkOf("cv", l))))
          : h("span", { class: "muted" }, "—")),
        h("td", {}, letter
          ? h("div", {}, link("letter", "Letter"), letter.pdf ? [" · ", h("a", { href: fileUrl(a.id, letter.pdf), target: "_blank" }, "PDF", icon("external", { cls: "icon-sm", label: "opens in a new tab" }))] : " · not rendered",
              h("div", {}, checkMark(checkOf("letter", l))))
          : h("span", { class: "muted" }, "—")),
        h("td", {}, answers.length
          ? h("div", {}, `${answers.length} set${answers.length === 1 ? "" : "s"}`, h("div", {}, checkMark(checkOf("answers", l))))
          : h("span", { class: "muted" }, "—")));
    });
    box.replaceChildren(
      h("div", { class: "facts" }, ...review, blocked ? h("span", { class: "chip v-bad" }, `submit blocked: ${blocked.note ?? "no reason recorded"}`) : null),
      h("h3", { class: "section-title" }, "What goes out"),
      langs.length
        ? h("table", { class: "claims package-table" },
            h("thead", {}, h("tr", {}, h("th", { scope: "col" }, "Language"), h("th", { scope: "col" }, "Tailored CV"), h("th", { scope: "col" }, "Letter"), h("th", { scope: "col" }, "Form answers"))),
            h("tbody", {}, rows))
        : h("p", { class: "placeholder" }, "No letter or tailored CV yet."),
      h("h3", { class: "section-title" }, "Inputs"),
      h("ul", {},
        h("li", {}, a.posting ? link("posting", "Posting saved") : "No posting text saved", a.url && safeUrl(a.url) ? [" · ", h("a", { href: safeUrl(a.url), target: "_blank", rel: "noreferrer" }, "original", icon("external", { cls: "icon-sm", label: "opens in a new tab" }))] : null),
        editable() ? h("li", {}, local?.research ? link("research", "Research notes (local only)") : "No research notes") : null),
      h("h3", { class: "section-title" }, `People (${a.contacts.length})`),
      contactList(a, { edit: editable() }),
      editable() ? addContactForm(a) : null,
      h("h3", { class: "section-title" }, `Terms (${terms.length})`),
      terms.length ? agreementList(terms) : h("p", { class: "placeholder" }, "No terms recorded with a submission."),
      ...(local?.answers ?? []).map((x) => h("details", { class: "answers", lang: x.lang },
        h("summary", {}, `Form answers, ${LANG_NAMES[x.lang] ?? x.lang}`),
        h("div", { class: "prose", html: markdown(x.body) }))),
      h("p", { class: "note" }, "Events: ", link("timeline", `${a.events.length} on the timeline`), a.emails.length ? [" · ", link("emails", `${a.emails.length} matched mail${a.emails.length === 1 ? "" : "s"}`)] : null),
    );
  };
  draw(null);
  if (editable()) loadLocal(a.id).then(draw).catch((e) => box.append(h("p", { class: "msg" }, `Could not load the local details: ${e.message}`)));
  return box;
}

function renderTimeline(a) {
  const list = a.events.length
    ? h("ol", { class: "timeline" }, a.events.map((e) => eventRow(a, e)))
    : h("p", { class: "placeholder" }, "No events yet.");
  return h("div", {}, h("h3", { class: "sr-only" }, "Timeline"), list, editable() ? addEventForm(a) : null);
}

/** The terms accepted or declined with an event: plain-words summary first, the form's wording on request. */
function agreementList(agreements) {
  if (!agreements?.length) return null;
  const accepted = agreements.filter((g) => g.accepted).length;
  const flagged = agreements.filter((g) => g.flags?.length).length;
  const head = `terms: ${accepted} accepted, ${agreements.length - accepted} declined${flagged ? `, ${flagged} flagged` : ""}`;
  return h("details", { class: "agreements" },
    h("summary", {}, head),
    h("ul", {}, agreements.map((g) => {
      const link = g.link && safeUrl(g.link);
      return h("li", { class: g.flags?.length ? "flagged" : null },
        h("strong", {}, g.label), " ",
        h("span", { class: "chip" }, g.accepted ? "accepted" : "declined"), " ",
        h("span", { class: "muted" }, `${g.required ? "required" : "optional"} · ${g.decidedBy === "standing-answer" ? "standing answer" : "your call"}`),
        h("p", {}, g.summary),
        g.flags?.length ? h("p", { class: "flags" }, "Flags: ", g.flags.join("; ")) : null,
        h("blockquote", {}, g.text),
        link ? h("a", { href: link, target: "_blank", rel: "noreferrer" }, "full terms", icon("external", { cls: "icon-sm", label: "opens in a new tab" })) : null);
    })));
}

function eventRow(a, e) {
  const evidence = e.evidence?.file && a.files[e.evidence.file]
    ? h("a", { href: fileUrl(a.id, e.evidence.file), target: "_blank" }, "evidence", icon("external", { cls: "icon-sm", label: "opens in a new tab" }))
    : null;
  const note = h("span", { class: "n" }, e.note ?? "");
  const row = h("li", { id: `event-${e.id}`, tabindex: "-1" },
    h("span", { class: "d" }, dateText(e.date, e.dateKnown)),
    h("span", {}, stageChip(e.type)),
    h("span", {}, sourceChip(e.source)),
    h("span", { class: "body" },
      note,
      e.documents?.length ? h("span", { class: "docs" }, `sent: ${e.documents.join(", ")}`) : null,
      e.evidence?.text ? h("q", { class: "evidence" }, e.evidence.text) : null,
      evidence,
      agreementList(e.agreements)),
  );
  if (editable()) {
    const btn = h("button", { type: "button", class: "link", "aria-label": `Edit note of the ${e.type} event, ${e.dateKnown ? e.date : "date unknown"}` }, e.note ? "Edit note" : "Add note");
    btn.addEventListener("click", () => {
      const input = h("input", { type: "text", value: e.note ?? "", maxlength: "1000", "aria-label": "Note" });
      const msg = h("span", { class: "msg", role: "alert" });
      const cancel = () => { form.replaceWith(note); row.append(btn); btn.focus(); };
      const form = h("form", {
        class: "inline",
        onsubmit: async (ev) => {
          ev.preventDefault();
          form.querySelectorAll("button, input").forEach((x) => { x.disabled = true; });
          try {
            await edit("note", { appId: a.id, eventId: e.id, note: input.value });
            ui.focusAfter = `#event-${e.id}`;
            await reload("Note saved");
          } catch (err) {
            form.querySelectorAll("button, input").forEach((x) => { x.disabled = false; });
            msg.textContent = err.message;
            input.focus();
          }
        },
        onkeydown: (ev) => { if (ev.key === "Escape") { ev.preventDefault(); cancel(); } },
      }, input, h("button", { type: "submit", class: "primary" }, "Save"), h("button", { type: "button", onclick: cancel }, "Cancel"), msg);
      note.replaceWith(form);
      btn.remove();
      input.focus();
    });
    // Its own last column, so the action sits in the same place on every row.
    row.append(btn);
  }
  return row;
}

function addEventForm(a) {
  const msg = h("p", { class: "msg", role: "alert" });
  const date = h("input", { type: "date", name: "date", value: today(), "aria-label": "Date" });
  const unknown = h("input", { type: "checkbox", name: "unknown", onchange: (e) => { date.disabled = e.target.checked; } });
  const form = h("form", {
    class: "add-event",
    "aria-labelledby": "add-event-h",
    onsubmit: async (ev) => {
      ev.preventDefault();
      const fd = new FormData(form);
      const payload = {
        appId: a.id,
        type: fd.get("type"),
        ...(unknown.checked ? { dateUnknown: true } : { date: date.value || undefined }),
        note: String(fd.get("note") ?? "").trim() || undefined,
      };
      const fields = form.querySelectorAll("input, select, button");
      fields.forEach((x) => { x.disabled = true; });
      msg.textContent = "";
      try {
        const res = await edit("event", payload);
        ui.focusAfter = `#event-${res.eventId}`;
        await reload(`${STAGE_NAMES[payload.type] ?? payload.type} event saved`);
      } catch (err) {
        fields.forEach((x) => { x.disabled = false; });
        date.disabled = unknown.checked;
        msg.textContent = err.message;
      }
    },
  },
    h("h3", { id: "add-event-h" }, icon("plus", { cls: "icon-sm" }), "Add event"),
    h("div", { class: "row" },
      h("label", {}, h("span", {}, "Type"),
        h("select", { name: "type" }, ui.data.eventTypes.map((t) => h("option", { value: t, selected: t === "interview" }, STAGE_NAMES[t] ?? t)))),
      h("label", {}, h("span", {}, "Date"), date),
      h("label", { class: "check" }, unknown, h("span", {}, "date unknown")),
      h("label", { class: "grow" }, h("span", {}, "Note"), h("input", { type: "text", name: "note", maxlength: "1000" })),
      h("button", { type: "submit", class: "primary" }, "Save")),
    msg);
  return form;
}

// One button per language the package has, in the store's order. A store with one language shows no
// switch at all: there is nothing to choose and nothing to tell apart.
function langSwitch(langs, onPick, extra) {
  const single = langs.length === 1 && storeLanguages().length <= 1;
  return h("div", { class: "lang-switch" },
    single
      ? null
      : langs.length > 1
        ? h("span", { role: "group", "aria-label": "Content language", class: "lang-buttons" },
            langs.map((l) => h("button", { type: "button", "aria-pressed": String(l === ui.lang), title: LANG_NAMES[l] ?? l, onclick: () => { ui.lang = l; onPick(); } }, l.toUpperCase())))
        : h("span", { class: "chip", title: LANG_NAMES[langs[0]] ?? langs[0] }, langs[0].toUpperCase()),
    h("span", { class: "spacer" }),
    extra);
}

function pickLang(langs) {
  if (!langs.includes(ui.lang)) ui.lang = langs[0];
  return ui.lang;
}

function renderLetter(a) {
  const langs = byStoreOrder(Object.keys(a.letters));
  if (!langs.length) return h("p", { class: "placeholder" }, "No letter: CV-only form, or none written yet.");
  const box = h("div");
  const draw = () => {
    const l = pickLang(langs);
    const cur = a.letters[l];
    box.replaceChildren(
      langSwitch(langs, draw, cur.pdf ? h("a", { href: fileUrl(a.id, cur.pdf), target: "_blank" }, "Open PDF", icon("external", { cls: "icon-sm", label: "opens in a new tab" })) : null),
      h("div", { class: "prose letter", lang: l, html: markdown(cur.markdown) }),
      editable() ? citations(a, l) : null);
  };
  draw();
  return box;
}

function citations(a, lang) {
  const holder = h("div", {}, h("h3", { class: "section-title" }, "Citations (local only)"));
  loadLocal(a.id).then((extra) => {
    const rows = extra.citations[lang] ?? [];
    holder.append(rows.length
      ? h("table", { class: "claims" }, h("tbody", {}, rows.map((c) =>
          h("tr", {},
            h("td", { class: c.framing ? "framing" : "" }, c.text),
            h("td", {}, c.framing ? h("span", { class: "framing" }, "framing") :
              c.cite.map((ref) => h("span", { class: "cite" }, ref.ref, ref.label ? h("small", {}, ref.label) : null)))))))
      : h("p", { class: "placeholder" }, "No claims file for this letter."));
  }).catch((e) => holder.append(h("p", { class: "msg" }, `Could not load citations: ${e.message}`)));
  return holder;
}

function renderCv(a) {
  const langs = byStoreOrder(Object.keys(a.cv));
  if (!langs.length) return h("p", { class: "placeholder" }, "No tailored CV yet.");
  const box = h("div");
  const draw = () => {
    const l = pickLang(langs);
    const cv = a.cv[l];
    box.replaceChildren(
      langSwitch(langs, draw, cv.pdf ? h("a", { href: fileUrl(a.id, cv.pdf), target: "_blank" }, "Open PDF", icon("external", { cls: "icon-sm", label: "opens in a new tab" })) : null),
      !cv.pdf
        ? h("p", { class: "placeholder" }, "The CV PDF hasn't been rendered.")
        : navigator.pdfViewerEnabled === false
          // The browser downloads PDFs instead of showing them (in Chrome: Settings › Privacy and
          // security › Site settings › PDF documents), so an embed could only show its fallback.
          ? h("p", { class: "placeholder" }, "This browser is set to download PDFs instead of showing them, so the CV can't be previewed here. ",
              h("a", { href: fileUrl(a.id, cv.pdf), target: "_blank" }, "Open it"))
          : h("object", { class: "pdf", data: fileUrl(a.id, cv.pdf), type: "application/pdf", "aria-label": `Tailored CV, ${l.toUpperCase()}` },
              h("p", { class: "placeholder" }, "The PDF can't be shown here. ", h("a", { href: fileUrl(a.id, cv.pdf), target: "_blank" }, "Open it"))),
      h("h3", { class: "section-title" }, "Selected records"),
      cv.sections.length
        ? h("dl", { class: "selection" }, cv.sections.map((s) => [h("dt", {}, s.section), h("dd", {}, s.keys.length ? h("ul", {}, s.keys.map((k) => h("li", {}, h("code", {}, k)))) : "—")]))
        : h("p", { class: "placeholder" }, "No selection file."));
  };
  draw();
  return box;
}

function renderPosting(a) {
  return a.posting ? h("div", { class: "prose", html: markdown(a.posting) }) : h("p", { class: "placeholder" }, "No posting text saved.");
}

function renderEmails(a) {
  // A mail's sender is shown by name; a contact is recognised by theirs.
  const people = new Set(a.contacts.map((c) => fold(c.name)).filter(Boolean));
  const list = a.emails.length
    ? h("ul", { class: "emails" }, a.emails.map((m) =>
        h("li", {},
          h("div", { class: "email-head" }, dateText(m.date, m.dateKnown), sourceChip({ kind: "email", inbox: m.inbox }), stageChip(m.type),
            m.subject ? h("b", {}, m.subject) : null, m.from ? h("span", { class: "from" }, m.from) : null,
            m.from && people.has(fold(m.from)) ? h("span", { class: "chip" }, "contact") : null),
          m.snippet ? h("p", { class: "snippet" }, m.snippet) : null)))
    : h("p", { class: "placeholder" }, "No emails matched to this application yet.");
  if (!a.contacts.length) return list;
  return h("div", {}, h("h3", { class: "section-title" }, "People"), contactList(a, {}), h("h3", { class: "section-title" }, "Mail"), list);
}

// ---------- people: the contacts of an application, whose mail the sweep follows ----------

function contactList(a, { edit: canEdit }) {
  if (!a.contacts.length) {
    return h("p", { class: "placeholder" }, canEdit
      ? "No one recorded. Add the people who write to you about this application: the sweep then follows their mail."
      : "No one recorded for this application.");
  }
  return h("ul", { class: "contacts" }, a.contacts.map((c) => {
    const who = c.name ?? c.email;
    const msg = h("span", { class: "msg", role: "alert" });
    return h("li", {},
      h("b", {}, who),
      c.role ? h("span", { class: "muted" }, ` · ${c.role}`) : null,
      c.email && c.name ? [" · ", h("a", { href: `mailto:${encodeURIComponent(c.email).replace(/%40/g, "@")}` }, c.email)] : null,
      c.note ? h("span", { class: "note" }, ` — ${c.note}`) : null,
      canEdit ? h("button", {
        type: "button", class: "link", "aria-label": `Remove ${who}`,
        onclick: async (ev) => {
          ev.target.disabled = true;
          try {
            await edit("contact", { appId: a.id, remove: c.email ?? c.name });
            await reload(`${who} removed`);
          } catch (err) {
            ev.target.disabled = false;
            msg.textContent = err.message;
          }
        },
      }, "Remove") : null,
      msg);
  }));
}

function addContactForm(a) {
  const msg = h("p", { class: "msg", role: "alert" });
  const form = h("form", {
    class: "add-event add-contact",
    "aria-labelledby": "add-contact-h",
    onsubmit: async (ev) => {
      ev.preventDefault();
      const fd = new FormData(form);
      const field = (k) => String(fd.get(k) ?? "").trim() || undefined;
      const payload = { appId: a.id, name: field("name"), email: field("email"), role: field("role") };
      if (!payload.name && !payload.email) { msg.textContent = "Give a name or an email."; return; }
      const fields = form.querySelectorAll("input, button");
      fields.forEach((x) => { x.disabled = true; });
      msg.textContent = "";
      try {
        await edit("contact", payload);
        await reload(`${payload.name ?? payload.email} added; sync the Gmail filters to follow their mail`);
      } catch (err) {
        fields.forEach((x) => { x.disabled = false; });
        msg.textContent = err.message;
      }
    },
  },
    h("h3", { id: "add-contact-h" }, icon("plus", { cls: "icon-sm" }), "Add person"),
    h("div", { class: "row" },
      h("label", {}, h("span", {}, "Name"), h("input", { type: "text", name: "name", maxlength: "200", autocomplete: "off" })),
      h("label", { class: "grow" }, h("span", {}, "Email"), h("input", { type: "email", name: "email", maxlength: "320", autocomplete: "off" })),
      h("label", {}, h("span", {}, "Role"), h("input", { type: "text", name: "role", maxlength: "200", placeholder: "recruiter", autocomplete: "off" })),
      h("button", { type: "submit", class: "primary" }, "Add")),
    msg);
  return form;
}

function renderResearch(a) {
  const holder = h("div", {}, h("p", { class: "placeholder" }, "Loading…"));
  loadLocal(a.id)
    .then((extra) => holder.replaceChildren(extra.research
      ? h("div", {}, h("p", { class: "note" }, "Local only: research notes never leave this machine."), h("div", { class: "prose", html: markdown(extra.research) }))
      : h("p", { class: "placeholder" }, "No research notes.")))
    .catch((e) => holder.replaceChildren(h("p", { class: "msg" }, `Could not load research: ${e.message}`)));
  return holder;
}

async function loadLocal(id) {
  if (!ui.local.has(id)) ui.local.set(id, api(`/api/local/app/${encodeURIComponent(id)}`));
  return ui.local.get(id);
}


// ---------- candidates ----------

const CANDIDATE_STATES = { new: "New", approved: "Approved", dismissed: "Dismissed", applied: "Applied" };
const SUGGESTION = { apply: "Suggest: apply", maybe: "Suggest: maybe", skip: "Suggest: skip" };
const READ_NAMES = { apply: "Apply", maybe: "Maybe", skip: "Skip", unrated: "Read, no suggestion", unread: "Not read yet" };
const READ_ORDER = ["apply", "maybe", "skip", "unrated", "unread"];
const isRead = (c) => Boolean(c.readOn && c.summary);
const readKey = (c) => (isRead(c) ? c.suggestion ?? "unrated" : "unread");

/** Best first: apply, maybe, skip, read without a suggestion, unread; then newest. */
function candidateOrder(x, y) {
  return READ_ORDER.indexOf(readKey(x)) - READ_ORDER.indexOf(readKey(y)) || y.firstSeen.localeCompare(x.firstSeen) || x.company.localeCompare(y.company);
}

const CANDIDATES = {
  view: "candidates",
  title: "Candidates",
  placeholder: "Search company, role, stack, summary, posting",
  empty: "No candidates match these filters.",
  items: () => ui.data.candidates,
  text: (c) => [c.company, c.role, c.location, c.summary, c.seniority, c.salary, c.stack.join(" "), c.requirements.join(" "), c.matches.join(" "), c.concerns.join(" "), c.fitNote, c.reason, c.postingText].join(" "),
  facets: [
    { key: "state", label: "Status", values: (c) => [c.state], order: Object.keys(CANDIDATE_STATES), names: CANDIDATE_STATES },
    { key: "read", label: "Suggestion", values: (c) => [readKey(c)], order: READ_ORDER, names: READ_NAMES },
    { key: "mode", label: "Work mode", values: (c) => [c.workMode], order: ["remote", "hybrid", "onsite", "unknown"], names: { onsite: "on-site", unknown: "not stated" } },
    { key: "site", label: "Found on", values: (c) => c.sources.map((s) => s.site) },
    { key: "seniority", label: "Seniority", values: (c) => [c.seniority ?? "not stated"] },
    { key: "stack", label: "Stack", all: true, limit: 16, values: (c) => c.stack },
    { key: "salary", label: "Salary", values: (c) => [c.salary ? "posted" : "not posted"], names: { posted: "Posted", "not posted": "Not posted" } },
    { key: "fit", label: "Fit note", values: (c) => [/^no flags$/i.test(c.fitNote) ? "clean" : "flagged"], names: { clean: "No flags", flagged: "Flagged" } },
    { key: "seen", label: "First seen", values: (c) => [bucketDays(c.firstSeen, [[0, "today"], [7, "this week"], [30, "this month"], [Infinity, "older"]])], order: ["today", "this week", "this month", "older"] },
  ],
  sorts: [
    { key: "best", label: "Best first", cmp: candidateOrder },
    { key: "newest", label: "Newest", cmp: (x, y) => y.firstSeen.localeCompare(x.firstSeen) || x.company.localeCompare(y.company) },
    { key: "oldest", label: "Oldest", cmp: (x, y) => x.firstSeen.localeCompare(y.firstSeen) || x.company.localeCompare(y.company) },
    { key: "company", label: "Company A–Z", cmp: (x, y) => fold(x.company).localeCompare(fold(y.company)) || x.role.localeCompare(y.role) },
  ],
  groups: [
    { key: "state", label: "By status", of: (c) => c.state, order: Object.keys(CANDIDATE_STATES), names: CANDIDATE_STATES },
    { key: "read", label: "By suggestion", of: readKey, order: READ_ORDER, names: READ_NAMES },
    { key: "mode", label: "By work mode", of: (c) => c.workMode, order: ["remote", "hybrid", "onsite", "unknown"] },
    { key: "site", label: "By site", of: (c) => c.sources[0].site },
    { key: "company", label: "By company", of: (c) => c.company },
  ],
  defaults: { facets: { state: ["new"] }, sort: "best", group: "none" },
  renderRows: (rows) => h("ul", { class: "candidates" }, rows.map(candidateRow)),
};

function renderCandidates(r) {
  if (!ui.data.candidates.length) return h("section", { class: "panel" }, h("h2", { class: "view-title" }, "Candidates"), h("p", { class: "placeholder" }, "No candidates. Run /search in Claude Code."));
  return renderListing(CANDIDATES, r);
}

function bulletList(title, items, cls) {
  if (!items.length) return null;
  return h("div", { class: `points ${cls}` }, h("h4", {}, title), h("ul", {}, items.map((t) => h("li", {}, t))));
}

function candidateRow(c) {
  const read = Boolean(c.readOn && c.summary);
  const facts = [c.location || "location not given", c.workMode, c.seniority, c.salary ?? (read ? "salary not posted" : null)].filter(Boolean).join(" · ");
  const flagged = !/^no flags$/i.test(c.fitNote);
  const longText = c.postingText && c.postingText.length > (c.summary?.length ?? 0) + 40;
  // The candidate's own state stops at "applied"; the application carries on from there.
  const app = c.appId ? findApp(c.appId) : null;
  const row = h("li", { id: `cand-${c.id}`, class: "candidate" },
    h("div", { class: "head" },
      h("div", { class: "who" }, h("b", {}, c.company), " ", h("span", {}, c.role)),
      h("span", { class: "tags" },
        read && c.suggestion ? h("span", { class: `chip sug sug-${c.suggestion}` }, SUGGESTION[c.suggestion]) : null,
        h("span", { class: `chip cstate cstate-${c.state}` }, CANDIDATE_STATES[c.state]),
        app ? stageChip(app.stage) : null)),
    h("div", { class: "where" }, facts),
    read
      ? h("p", { class: "summary" }, c.summary)
      : h("p", { class: "unread" }, "Only the search result was seen; the posting itself hasn't been read. Open it below, or run ", h("code", {}, "/search details"), " to fill this in."),
    c.stack.length ? h("div", { class: "stack", "aria-label": "Stack" }, c.stack.map((t) => h("span", { class: "chip" }, t))) : null,
    (c.matches.length || c.concerns.length || flagged)
      ? h("div", { class: "fitcols" },
          bulletList("Fits", c.matches, "pro"),
          bulletList("Against", c.concerns.length ? c.concerns : flagged ? [c.fitNote] : [], "con"))
      : h("div", { class: "fit" }, c.fitNote),
    c.requirements.length ? h("details", {}, h("summary", {}, `Requirements (${c.requirements.length})`), h("ul", {}, c.requirements.map((t) => h("li", {}, t)))) : null,
    longText ? h("details", {}, h("summary", {}, "Posting text"), h("div", { class: "posting-text" }, c.postingText)) : null,
    h("div", { class: "foot" },
      h("span", { class: "sources" }, "Posting: ", c.sources.map(siteChip)),
      h("span", { class: "seen" }, "first seen ", dateText(c.firstSeen), c.readOn ? ` · read ${c.readOn}` : "")),
    c.state === "dismissed" && c.reason ? h("div", { class: "reason" }, "Dismissed: ", h("q", {}, c.reason)) : null,
    c.appId ? h("div", { class: "app-link" }, h("a", { href: `#/app/${encodeURIComponent(c.appId)}` },
      app ? `The application: ${STAGE_NAMES[app.stage] ?? app.stage}` : "The application",
      app?.lastEventDate ? [", last news ", dateText(app.lastEventDate)] : null,
      icon("arrow", { cls: "icon-sm" }))) : null,
  );
  if (editable() && c.state !== "applied") row.append(candidateControls(c, row));
  return row;
}

/** After a decision, focus the next visible candidate (or the previous one), else the results. */
function nextFocusAfter(c) {
  const ids = ui.visible.candidates ?? [];
  const i = ids.indexOf(c.id);
  const next = ids[i + 1] ?? ids[i - 1];
  return next ? `#cand-${CSS.escape(next)} button` : "#candidates-results";
}

function candidateControls(c, row) {
  const msg = h("span", { class: "msg", role: "alert" });
  const decide = async (payload, done) => {
    row.setAttribute("aria-busy", "true");
    row.querySelectorAll("button, input").forEach((x) => { x.disabled = true; });
    try {
      await edit("candidate", payload);
      ui.focusAfter = nextFocusAfter(c);
      await reload(done);
    } catch (err) {
      row.removeAttribute("aria-busy");
      row.querySelectorAll("button, input").forEach((x) => { x.disabled = false; });
      msg.textContent = err.message;
    }
  };
  const approve = c.state === "approved" ? null : h("button", { type: "button", class: "primary", "aria-label": `Approve ${c.company}, ${c.role}`, onclick: () => decide({ id: c.id, decision: "approve" }, `Approved ${c.company}`) }, icon("check"), "Approve");
  const dismiss = c.state === "dismissed" ? null : h("button", { type: "button", "aria-label": `Dismiss ${c.company}, ${c.role}`, "aria-expanded": "false" }, icon("x"), "Dismiss");
  const box = h("div", { class: "decide" }, approve, dismiss, msg);
  dismiss?.addEventListener("click", () => {
    const input = h("input", { type: "text", required: true, maxlength: "200", placeholder: "Reason, e.g. relocation", "aria-label": `Reason for dismissing ${c.company}` });
    const cancel = () => { form.remove(); dismiss.hidden = false; dismiss.setAttribute("aria-expanded", "false"); dismiss.focus(); };
    const form = h("form", {
      class: "inline",
      onsubmit: (ev) => {
        ev.preventDefault();
        const reason = input.value.trim();
        if (!reason) { msg.textContent = "A reason is required."; input.focus(); return; }
        decide({ id: c.id, decision: "dismiss", reason }, `Dismissed ${c.company}: ${reason}`);
      },
      onkeydown: (ev) => { if (ev.key === "Escape") { ev.preventDefault(); cancel(); } },
    }, input, h("button", { type: "submit" }, "Dismiss"), h("button", { type: "button", onclick: cancel }, "Cancel"));
    dismiss.hidden = true;
    dismiss.setAttribute("aria-expanded", "true");
    box.insertBefore(form, msg);
    input.focus();
  });
  return box;
}

// ---------- inbox matches (local only) ----------

function renderInbox() {
  if (!editable()) return h("p", { class: "placeholder" }, "Matches are only on the local dashboard.");
  const pending = ui.data.sweep.pending;
  const swept = Object.entries(ui.data.sweep.lastSwept).map(([inbox, d]) => `${inbox} swept ${d}`).join(" · ");
  return h("section", { class: "panel", "aria-labelledby": "inbox-h" },
    h("h2", { id: "inbox-h", class: "view-title", tabindex: "-1" }, "Waiting for your confirmation ", h("span", { class: "count" }, pending.length)),
    swept ? h("p", { class: "note" }, swept) : null,
    pending.length ? h("ul", { class: "matches" }, pending.map((m, i) => matchRow(m, pending[i + 1]))) : h("p", { class: "placeholder" }, "No pending matches."));
}

function matchRow(m, next) {
  const p = m.proposal;
  const apps = ui.data.applications;
  const options = p?.candidates.length ? p.candidates : apps.map((a) => a.id);
  const appSel = h("select", { "aria-label": "Application" },
    h("option", { value: "" }, "Pick an application"),
    options.map((id) => {
      const a = findApp(id);
      return h("option", { value: id, selected: id === p?.appId }, a ? `${a.company} — ${a.role ?? "?"} (${a.appliedOn})` : id);
    }));
  const typeSel = h("select", { "aria-label": "Event type" }, ui.data.eventTypes.map((t) => h("option", { value: t, selected: t === p?.type }, STAGE_NAMES[t] ?? t)));
  const msg = h("span", { class: "msg", role: "alert" });
  const id = `match-${m.key.replace(/[^A-Za-z0-9_-]/g, "_")}`;
  const row = h("li", { id, class: "match" },
    h("div", { class: "email-head" }, dateText(m.date, !!m.date), sourceChip({ kind: "email", inbox: m.inbox }), m.subject ? h("b", {}, m.subject) : null, m.from ? h("span", { class: "from" }, m.from) : null),
    m.snippet ? h("p", { class: "snippet" }, m.snippet) : null,
    p ? h("p", { class: "note" }, `Proposed: ${p.type}, ${p.confidence} confidence${p.newApplication ? ` · no record yet for ${p.newApplication.company}` : ""}`) : null);
  const act = async (payload, done) => {
    row.setAttribute("aria-busy", "true");
    row.querySelectorAll("button, select").forEach((x) => { x.disabled = true; });
    try {
      await edit("match", payload);
      ui.focusAfter = next ? `#match-${next.key.replace(/[^A-Za-z0-9_-]/g, "_")} select` : "#inbox-h";
      await reload(done);
    } catch (err) {
      row.removeAttribute("aria-busy");
      row.querySelectorAll("button, select").forEach((x) => { x.disabled = false; });
      msg.textContent = err.message;
    }
  };
  row.append(h("div", { class: "decide" }, appSel, typeSel,
    h("button", {
      type: "button", class: "primary",
      onclick: () => {
        if (!appSel.value) { msg.textContent = "Pick the application first."; appSel.focus(); return; }
        act({ key: m.key, action: "confirm", appId: appSel.value, type: typeSel.value }, "Match confirmed");
      },
    }, icon("check"), "Confirm"),
    h("button", { type: "button", onclick: () => act({ key: m.key, action: "unrelated" }, "Marked unrelated") }, icon("x"), "Mark unrelated"),
    msg));
  return row;
}

// ---------- stats (stats.js) ----------

function renderStatsView(r) {
  return renderStats(ui.data, r.query, { h, stageChip, stageNames: STAGE_NAMES });
}

// ---------- render loop ----------

function render() {
  const r = route();
  renderChrome(r);
  const main = $("#main");
  if (ui.error) {
    main.replaceChildren(h("p", { class: "placeholder" }, `Could not load: ${ui.error} `, h("button", { type: "button", onclick: () => reload() }, "Retry")));
    return;
  }
  if (!ui.data) {
    main.replaceChildren(h("p", { class: "placeholder" }, "Loading…"));
    return;
  }
  const view = { board: renderBoard, applications: renderApplications, stats: renderStatsView, candidates: renderCandidates, inbox: renderInbox, app: renderDetail }[r.view];
  main.replaceChildren(view(r));
  if (ui.focusAfter) {
    const target = shadow.querySelector(ui.focusAfter);
    ui.focusAfter = null;
    target?.focus();
  }
}

async function reload(message) {
  try {
    ui.data = await api("/api/dashboard");
    ui.error = null;
    ui.local.clear();
  } catch (e) {
    ui.error = e.message;
  }
  render();
  if (message) announce(message);
}

// A write from the CLI, the agent or another tab: the revision banner's Reload fetches it again.
addEventListener("halcyon:reload", () => reload());

let lastView = null;
window.addEventListener("hashchange", () => {
  if (!ours()) return;
  const r = route();
  const key = r.view === "app" ? `app/${r.id}` : r.view;
  const focusPlanned = ui.focusAfter !== null;
  render();
  // moving to another view (not another tab of the same application): put focus on the content
  if (key !== lastView && !focusPlanned) $("#main").focus({ preventScroll: true });
  lastView = key;
});

reload().then(() => {
  const r = route();
  lastView = r.view === "app" ? `app/${r.id}` : r.view;
});
setInterval(() => { if (ui.data && !editable()) renderChrome(route()); }, 60_000);
