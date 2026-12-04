/**
 * Today: the page halcyon opens on. One dated page of the notebook for a short check-in.
 *
 *   1. Waits on you: what only the owner can do, ranked, most urgent first. Urgency is weight and size,
 *      never colour; the first entry carries the one primary action.
 *   2. Since your last look: application events newer than the last "Mark as read", dated rows.
 *   3. Where everything stands: every stage's count, each a link into the filtered list.
 *
 * It reads what the other pages read (GET /api/dashboard, /api/summary, and the open reconcile
 * questions from app.js) and adds no behaviour: every action is a link to the page that does it.
 */

import { openQuestionCount } from "./app.js";
import { icon } from "./icons.js";

const SEEN_KEY = "halcyon-last-look";
const PIPELINE = ["submitted", "acknowledged", "assessment", "interview", "offer"];
const CLOSED = ["rejected", "no-reply", "withdrawn"];
const NOT_SENT = ["draft", "submit-blocked"];
const STAGE_NAMES = {
  submitted: "Submitted", acknowledged: "Acknowledged", assessment: "Assessment", interview: "Interview", offer: "Offer",
  rejected: "Rejected", "no-reply": "No reply", withdrawn: "Withdrawn", draft: "Draft", "submit-blocked": "Submit blocked",
  approved: "Approved",
};
const LANG = { en: "EN", es: "ES" };

let dashboard = null;
let summary = null;
let failed = null;
let drawnOnce = false;
let pending = null;

const box = () => document.getElementById("today");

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
const localISO = (d = new Date()) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;

function longDate(d = new Date()) {
  return d.toLocaleDateString("en-GB", { weekday: "long", day: "numeric", month: "long" });
}

function shortDate(iso) {
  const d = new Date(`${iso}T12:00:00`);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleDateString("en-GB", { weekday: "short", day: "numeric", month: "short" });
}

function daysAgo(iso) {
  if (!iso) return null;
  const then = Date.parse(iso.length === 10 ? `${iso}T12:00:00` : iso);
  if (Number.isNaN(then)) return null;
  const days = Math.floor((Date.now() - then) / 86400000);
  return days <= 0 ? "today" : days === 1 ? "yesterday" : `${days} days ago`;
}

const appHref = (id, tab = "package") => `#/app/${encodeURIComponent(id)}/${tab}`;

/** What happened, as a coloured word: the ring is kept for the stage an application is in, not each event. */
function stamp(type) {
  return h("span", { class: `event-word st-${type}` }, STAGE_NAMES[type] ?? type);
}

/* ------------------------------------------------------------ waits on you -- */

/** Every entry the owner, and only the owner, can move on, in the order they matter. */
function waits() {
  const items = [];
  const apps = dashboard?.applications ?? [];

  const ready = apps
    .filter((a) => a.stage === "draft" && !a.approved && (Object.keys(a.letters ?? {}).length || Object.keys(a.cv ?? {}).length))
    .sort((x, y) => (y.createdAt ?? "").localeCompare(x.createdAt ?? ""));
  for (const a of ready.slice(0, 3)) {
    const parts = [];
    const letters = Object.keys(a.letters ?? {}).map((l) => LANG[l] ?? l);
    const cvs = Object.keys(a.cv ?? {}).map((l) => LANG[l] ?? l);
    if (letters.length) parts.push(`letter ${letters.join(" + ")}`);
    if (cvs.length) parts.push(`CV ${cvs.join(" + ")}`);
    const when = daysAgo(a.createdAt);
    if (when) parts.push(`prepared ${when}`);
    items.push({
      kind: "To sign", icon: "sign", href: appHref(a.id),
      title: a.company, role: a.role, sub: parts.join(" · "),
      action: "Review & sign",
    });
  }
  if (ready.length > 3) {
    items.push({
      kind: "To sign", icon: "sign", href: "#/applications?stage=draft",
      title: `${plural(ready.length - 3, "more package")} ready`, sub: "Prepared by Claude, waiting for your approval",
      action: "Open the list",
    });
  }

  const matches = dashboard?.sweep?.pending ?? [];
  if (matches.length) {
    const newest = [...matches].sort((x, y) => (y.date ?? "").localeCompare(x.date ?? ""))[0];
    items.push({
      kind: "Mail", icon: "matches", href: "#/inbox", n: matches.length,
      title: `${plural(matches.length, "mail")} matched to applications`,
      sub: newest ? `Newest: “${newest.subject}”, ${shortDate(newest.date)}` : "",
      action: "Confirm",
    });
  }

  if (summary?.inbox) {
    items.push({
      kind: "Proposals", icon: "inbox", href: "#inbox", n: summary.inbox,
      title: `${plural(summary.inbox, "proposal")} to decide`,
      sub: "Facts, hints and voice drafts from the other sessions",
      action: "Decide",
    });
  }

  const fresh = (dashboard?.candidates ?? []).filter((c) => c.state === "new");
  if (fresh.length) {
    const newest = [...fresh].sort((x, y) => (y.firstSeen ?? "").localeCompare(x.firstSeen ?? ""))[0];
    items.push({
      kind: "Candidates", icon: "candidates", href: "#/candidates?state=new", n: fresh.length,
      title: `${plural(fresh.length, "new candidate")} to approve or dismiss`,
      sub: newest ? `Newest: ${newest.company}${newest.role ? `, ${newest.role}` : ""}` : "",
      action: "Review",
    });
  }

  const blocked = apps.filter((a) => a.stage === "submit-blocked");
  if (blocked.length) {
    items.push({
      kind: "Blocked", icon: "lock", href: "#/applications?stage=submit-blocked", n: blocked.length,
      title: `${plural(blocked.length, "application")} stopped before submit`,
      sub: "Each waits for a sign-in, an account or terms only you can accept",
      action: "See why",
    });
  }

  const questions = openQuestionCount();
  if (questions) {
    items.push({
      kind: "Questions", icon: "reconcile", href: "#reconcile", n: questions,
      title: `${plural(questions, "open question")} in the databank`,
      sub: "Conflicts, flagged values and missing translations",
      action: "Answer",
    });
  }
  return items;
}

function waitsSection() {
  const items = waits();
  const head = h("h2", { class: "ruled-title", id: "today-waits" },
    "Waits on you",
    items.length ? h("span", { class: "waits-n", "aria-label": plural(items.length, "entry", "entries") }, items.length) : null,
    h("span", { class: "aside" }, items.length ? "most urgent first" : ""));
  if (!items.length) {
    return h("section", { class: "today-sec", "aria-labelledby": "today-waits" }, head,
      h("p", { class: "today-calm" }, icon("check"), "Nothing waits on you. The sea is calm."));
  }
  const list = h("ol", { class: "ledger waits" }, items.map((x, i) =>
    h("li", { class: `waits-row u${Math.min(i + 1, 3)}` },
      h("span", { class: "gutter" }, icon(x.icon), x.kind),
      h("span", { class: "main" },
        h("a", { class: "title", href: x.href }, x.title, x.role ? h("span", { class: "role" }, ` · ${x.role}`) : null),
        x.sub ? h("span", { class: "sub" }, x.sub) : null),
      h("a", { class: `btn ${i === 0 ? "btn-primary" : "btn-quiet"}`, href: x.href, "aria-label": `${x.action}: ${x.title}` },
        x.action, i === 0 ? icon("arrow") : null),
    )));
  return h("section", { class: "today-sec", "aria-labelledby": "today-waits" }, head, list);
}

/* -------------------------------------------------------- since last look -- */

/** Mail notes arrive with HTML entities (&#39;, &amp;); show them as the characters they name. */
function plainText(text) {
  return new DOMParser().parseFromString(`<!doctype html><body>${String(text)}`, "text/html").body.textContent;
}

function sinceSection() {
  const seen = localStorage.getItem(SEEN_KEY);
  const weekAgo = localISO(new Date(Date.now() - 7 * 86400000));
  const from = seen ?? weekAgo;
  const events = [];
  for (const a of dashboard?.applications ?? []) {
    for (const e of a.events ?? []) {
      if (e.date && e.date > from) events.push({ a, e });
    }
  }
  events.sort((x, y) => y.e.date.localeCompare(x.e.date) || x.a.company.localeCompare(y.a.company));

  const markRead = h("button", {
    type: "button", class: "btn btn-quiet",
    onclick: () => {
      localStorage.setItem(SEEN_KEY, localISO());
      draw();
      document.getElementById("today-since")?.focus();
    },
  }, icon("check"), "Mark as read");

  const head = h("h2", { class: "ruled-title", id: "today-since", tabindex: "-1" },
    seen ? "Since your last look" : "This week",
    h("span", { class: "aside" }, seen ? `last look ${shortDate(seen)}` : "no last look yet"),
    events.length ? markRead : null);

  if (!events.length) {
    return h("section", { class: "today-sec", "aria-labelledby": "today-since" }, head,
      h("p", { class: "today-calm" }, icon("clock"), seen ? "No news since your last look." : "No news this week."));
  }
  const shown = events.slice(0, 12);
  const list = h("ol", { class: "ledger news" }, shown.map(({ a, e }) =>
    h("li", { class: "news-row" },
      h("time", { class: "when", datetime: e.date }, shortDate(e.date)),
      h("span", { class: "what" }, stamp(e.type)),
      h("span", { class: "main" },
        h("a", { class: "title", href: appHref(a.id, "timeline") }, a.company),
        a.role ? h("span", { class: "role" }, ` · ${a.role}`) : null,
        e.note ? h("span", { class: "sub" }, plainText(e.note)) : null),
      h("span", { class: "src" }, e.source?.kind === "email" ? icon("matches", { label: "from a mail" }) : null),
    )));
  const more = events.length > shown.length
    ? h("p", { class: "today-more" }, h("a", { href: "#/applications?sort=newest" }, `${plural(events.length - shown.length, "more event")} in the applications list`))
    : null;
  return h("section", { class: "today-sec", "aria-labelledby": "today-since" }, head, list, more);
}

/* ------------------------------------------------------------- where it is -- */

function standsSection() {
  const stages = dashboard?.stages ?? {};
  const cell = (label, n, href, cls = "") =>
    h("li", { class: `stand ${cls}${n ? "" : " is-zero"}` },
      h("a", { href, "aria-label": `${label}: ${n}` },
        h("span", { class: "n" }, n),
        h("span", { class: "label" }, label)));
  const sum = (list) => list.reduce((s, k) => s + (stages[k] ?? 0), 0);
  const strip = h("ol", { class: "stands" },
    PIPELINE.map((s) => cell(STAGE_NAMES[s], stages[s] ?? 0, `#/applications?stage=${s}`, `st-${s}`)),
    cell("Closed", sum(CLOSED), `#/applications?stage=${CLOSED.join(",")}`, "is-closed"),
    cell("Not sent", sum(NOT_SENT), `#/applications?stage=${NOT_SENT.join(",")}`, "is-closed"));

  const cands = dashboard?.candidates ?? [];
  const by = (state) => cands.filter((c) => c.state === state).length;
  const line = h("p", { class: "stands-cands" },
    icon("candidates"),
    h("span", {}, h("a", { href: "#/candidates" }, "Candidates"),
    `: ${by("new")} new · ${by("approved")} approved · ${by("applied")} applied · ${by("dismissed")} dismissed`));

  const total = (dashboard?.applications ?? []).length;
  return h("section", { class: "today-sec", "aria-labelledby": "today-stands" },
    h("h2", { class: "ruled-title", id: "today-stands" }, "Where everything stands",
      h("span", { class: "aside" }, h("a", { href: "#/board" }, `${plural(total, "application")} on the board`))),
    strip, line);
}

/* --------------------------------------------------------------- starburst -- */
/* The one decoration: the scribbled star from the cover of Orbital's second album, drawn as bands of
   thin pencil lines in sienna (gold at night), very faint, behind the page's top right. Deterministic,
   so it is the same star on every visit; it draws itself once per session. */

function seeded(seed) {
  let s = seed >>> 0;
  return () => {
    s = (s * 1664525 + 1013904223) >>> 0;
    return s / 4294967296;
  };
}

function starburst() {
  const NS = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("viewBox", "0 0 400 400");
  svg.setAttribute("class", "starburst");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("focusable", "false");
  const rnd = seeded(0x992ae9e);
  // Four arms through one centre, each a loose band of a few slightly bowed pencil strokes: a nod
  // to the cover's scribbled star, drawn as what it is (pencil on the notebook), not imitation brush.
  const arms = [[14, 92], [63, 74], [104, 86], [151, 66]];
  arms.forEach(([deg, band], arm) => {
    const g = document.createElementNS(NS, "g");
    g.style.setProperty("--arm", arm);
    const a = (deg * Math.PI) / 180;
    const [dx, dy] = [Math.cos(a), Math.sin(a)];
    const [nx, ny] = [-dy, dx];
    const lines = 9;
    for (let i = 0; i < lines; i++) {
      const t = i / (lines - 1) - 0.5;
      const off = t * band + (rnd() - 0.5) * 14;
      // strokes near the band's edges are shorter, so each arm tapers to ragged ends
      const reach = (1 - Math.abs(t) * 0.9) * (140 + rnd() * 60);
      const start = -reach * (0.75 + rnd() * 0.35);
      const end = reach * (0.75 + rnd() * 0.35);
      const cx = 200 + (rnd() - 0.5) * 10;
      const cy = 200 + (rnd() - 0.5) * 10;
      const spread = 0.35 + rnd() * 0.5; // bands fan out a little away from the centre
      const x1 = cx + dx * start + nx * off * spread;
      const y1 = cy + dy * start + ny * off * spread;
      const x2 = cx + dx * end + nx * off * (1.25 - spread * 0.4);
      const y2 = cy + dy * end + ny * off * (1.25 - spread * 0.4);
      const bow = (rnd() - 0.5) * 26;
      const qx = cx + nx * (off + bow) + dx * (rnd() - 0.5) * 40;
      const qy = cy + ny * (off + bow) + dy * (rnd() - 0.5) * 40;
      const p = document.createElementNS(NS, "path");
      p.setAttribute("d", `M${x1.toFixed(1)} ${y1.toFixed(1)}Q${qx.toFixed(1)} ${qy.toFixed(1)} ${x2.toFixed(1)} ${y2.toFixed(1)}`);
      p.setAttribute("stroke-width", (0.7 + rnd() * 0.9).toFixed(2));
      p.setAttribute("stroke-opacity", (0.45 + rnd() * 0.55).toFixed(2));
      p.setAttribute("pathLength", "1");
      g.append(p);
    }
    svg.append(g);
  });
  return svg;
}

/* -------------------------------------------------------------------- draw -- */

function draw() {
  const root = box();
  if (!root) return;
  const onToday = document.body.dataset.page === "today";
  if (onToday) document.getElementById("page-title").textContent = longDate();
  entryLine(onToday);
  badges();
  if (failed && !dashboard) {
    root.replaceChildren(h("p", { class: "today-calm is-error" }, icon("alert"), `Could not load the search: ${failed}. `,
      h("button", { type: "button", class: "btn btn-quiet", onclick: refresh }, icon("refresh"), "Try again")));
    return;
  }
  if (!dashboard) {
    root.replaceChildren(h("p", { class: "today-calm" }, "Opening today’s page…"));
    return;
  }
  const art = starburst();
  if (!drawnOnce && !sessionStorage.getItem("halcyon-star")) {
    art.classList.add("is-drawing");
    sessionStorage.setItem("halcyon-star", "1");
  }
  drawnOnce = true;
  root.replaceChildren(art, h("div", { class: "today-body" }, waitsSection(), sinceSection(), standsSection()));
}

/** The dated header's right side, on Today only: "rev 8180 · last write cli (config), 3 min ago". */
function entryLine(show) {
  const line = document.getElementById("page-meta");
  if (!line) return;
  line.hidden = !show || !summary;
  if (!show || !summary) return;
  const when = summary.at ? daysAgo(summary.at) : null;
  const minutes = summary.at ? Math.round((Date.now() - Date.parse(summary.at)) / 60000) : null;
  const ago = minutes === null ? "" : minutes < 1 ? "just now" : minutes < 60 ? `${minutes} min ago` : minutes < 48 * 60 ? `${Math.round(minutes / 60)} h ago` : when;
  line.replaceChildren(
    h("span", { class: "mono" }, `rev ${summary.revision}`),
    summary.actor ? ` · last write ${summary.actor}${summary.op ? ` (${summary.op})` : ""}${ago ? `, ${ago}` : ""}` : " · no write yet");
}

/** The margin's counters for what waits: candidates, mail matches, open questions. */
function badges() {
  const set = (key, n, label) => {
    const badge = document.querySelector(`[data-count="${key}"]`);
    if (!badge) return;
    badge.textContent = n ? String(n) : "";
    badge.hidden = !n;
    badge.closest("a")?.setAttribute("aria-label", n ? `${label}, ${n} waiting` : label);
  };
  set("candidates", (dashboard?.candidates ?? []).filter((c) => c.state === "new").length, "Candidates");
  set("matches", dashboard?.sweep?.pending?.length ?? 0, "Mail matches");
  set("questions", openQuestionCount() ?? 0, "Reconcile");
}

export async function refresh() {
  try {
    const [d, s] = await Promise.all([
      fetch("/api/dashboard", { cache: "no-store" }).then((r) => (r.ok ? r.json() : Promise.reject(new Error(`${r.status}`)))),
      fetch("/api/summary", { cache: "no-store" }).then((r) => (r.ok ? r.json() : null)),
    ]);
    dashboard = d;
    summary = s;
    failed = null;
  } catch (error) {
    failed = error.message;
  }
  draw();
}

export function initToday() {
  addEventListener("halcyon:revision", () => {
    clearTimeout(pending);
    pending = setTimeout(refresh, 200);
  });
  addEventListener("halcyon:reload", refresh);
  addEventListener("cv:loaded", draw);
  addEventListener("halcyon:page", (event) => {
    if (event.detail.page === "today") draw();
    else entryLine(false);
  });
  refresh();
}
