// The Stats view of the dashboard ("#/stats"): how the job search is going, counted from the same
// GET /api/dashboard the board reads, so the companion shows it too. Nothing here is stored or sent:
// every number is worked out in the browser from the applications and candidates.
//
// What the words mean, once, so every figure and chart counts the same way:
// - Sent: an application past the draft, at any stage from submitted on (rejected and withdrawn too).
//   Its date is its first dated "submitted" event, else the day it was recorded as sent (appliedOn).
// - Not sent: a draft, or a submission that was blocked (an account to make, an essay to write…).
// - Heard back: a sent application with any reply event: an acknowledgement, a test, an interview, an
//   offer or a rejection.
// - Answered: a reply past the automatic acknowledgement: a test, an interview, an offer or a rejection.
// - Waiting: sent, still at "submitted" or "acknowledged", and no news for more than 14 days.
//
// The charts are plain HTML (bars are sized boxes), so they follow the app's tokens and theme. Every chart
// has a table twin behind its "Table" button; a bar shows its value on hover and on keyboard focus.

const PIPELINE = ["submitted", "acknowledged", "assessment", "interview", "offer"];
const CLOSED = ["rejected", "no-reply", "withdrawn"];
const NOT_SENT = ["draft", "submit-blocked"];
const SENT = new Set([...PIPELINE, ...CLOSED]);
const REPLY = new Set(["acknowledged", "assessment", "interview", "offer", "rejected"]);
const ANSWER = new Set(["assessment", "interview", "offer", "rejected"]);
const FURTHER = new Set(["assessment", "interview", "offer"]);
const WAITING_DAYS = 14;
const DAY = 86400000;

export const RANGES = [
  ["all", "All time", null],
  ["30", "Last 30 days", 30],
  ["7", "Last 7 days", 7],
];

// Why a submission stopped, read from the note on its submit-blocked event. The notes are free text,
// so this sorts by words in them; the table view shows each note as written.
const BLOCK_REASONS = [
  ["account", "An account or sign-in needed", /account|log ?in|sign(ed)? ?(in|out|up)|registr|password/i],
  ["bot", "A CAPTCHA or bot check", /captcha|turnstile|bot check/i],
  ["writing", "Essays, questions or a video", /essay|free.?text|questions?\b|loom|video|recorded interview|AI-recorded/i],
  ["form", "No form, or the form refused it", /no application form|not found|no open|redirect|duplicate|already applied|ya te postulaste|reached the limit|did not proceed/i],
  ["fit", "Requirements not met", /fit gate|knockout|requisit|requires \d|visa|relocat|citizen|eligib/i],
];

// ---------- dates ----------

const isoDay = (ms) => new Date(ms).toISOString().slice(0, 10);
const dayMs = (iso) => Date.parse(`${iso}T00:00:00Z`);
const daysBetween = (from, to) => Math.round((dayMs(to) - dayMs(from)) / DAY);

/** Monday of the ISO week holding `iso`. */
function weekStart(iso) {
  const d = new Date(`${iso}T00:00:00Z`);
  const back = (d.getUTCDay() + 6) % 7;
  return isoDay(d.getTime() - back * DAY);
}

function shortDate(iso) {
  const d = new Date(`${iso}T12:00:00Z`);
  return d.toLocaleDateString("en-GB", { day: "numeric", month: "short", timeZone: "UTC" });
}

function monthName(ym) {
  const d = new Date(`${ym}-15T12:00:00Z`);
  return d.toLocaleDateString("en-GB", { month: "short", year: "numeric", timeZone: "UTC" });
}

const num = (n) => n.toLocaleString("en-GB");
const pct = (part, whole) => (whole ? `${Math.round((100 * part) / whole)}%` : "–");
const plural = (n, one, many = `${one}s`) => `${num(n)} ${n === 1 ? one : many}`;

// ---------- the numbers ----------

function firstEvent(a, types) {
  let best = null;
  for (const e of a.events) {
    if (!types.has(e.type) || !e.date || e.dateKnown === false) continue;
    if (best === null || e.date < best) best = e.date;
  }
  return best;
}

/** The day an application went out: its first dated submission, else the day recorded. */
export function sentOn(a) {
  return firstEvent(a, new Set(["submitted"])) ?? a.appliedOn;
}

function blockReason(a) {
  const blocks = a.events.filter((e) => e.type === "submit-blocked");
  const note = blocks.length ? blocks[blocks.length - 1].note ?? "" : "";
  const hit = BLOCK_REASONS.find(([, , re]) => re.test(note));
  return { key: hit ? hit[0] : "other", name: hit ? hit[1] : "Something else", note };
}

/**
 * Everything the page shows, for one range of days ending `today` (an ISO date). Sent applications fall in
 * the range by the day they went out, the rest by the day they were recorded, candidates by the day they
 * were first seen. Pure: no DOM, so it can be checked on its own.
 */
export function computeStats(data, rangeKey = "all", today = isoDay(Date.now())) {
  const days = RANGES.find(([k]) => k === rangeKey)?.[2] ?? null;
  const from = days ? isoDay(dayMs(today) - (days - 1) * DAY) : null;
  const inRange = (iso) => !from || (iso && iso >= from && iso <= today);

  const apps = data.applications.map((a) => ({ a, sent: SENT.has(a.stage), on: SENT.has(a.stage) ? sentOn(a) : (a.createdAt ?? "").slice(0, 10) || a.appliedOn }));
  const scoped = apps.filter((x) => inRange(x.on));
  const sent = scoped.filter((x) => x.sent);
  const notSent = scoped.filter((x) => !x.sent);
  const has = (x, set) => x.a.events.some((e) => set.has(e.type));
  const heard = sent.filter((x) => has(x, REPLY));
  const answered = sent.filter((x) => has(x, ANSWER));
  const further = sent.filter((x) => has(x, FURTHER));
  const interviews = sent.filter((x) => has(x, new Set(["interview", "offer"])));
  const offers = sent.filter((x) => has(x, new Set(["offer"])));
  const waiting = sent.filter((x) => ["submitted", "acknowledged"].includes(x.a.stage)
    && daysBetween(x.a.lastEventDate ?? x.on, today) > WAITING_DAYS);

  // Sent over time: by week, or by day for a short range, or by month past half a year of weeks.
  const timeline = [];
  if (sent.length) {
    const first = days ? from : sent.reduce((m, x) => (x.on < m ? x.on : m), today);
    const weeks = Math.ceil(daysBetween(weekStart(first), today) / 7) + 1;
    const unit = days ? "day" : weeks > 26 ? "month" : "week";
    const keyOf = (iso) => (unit === "day" ? iso : unit === "week" ? weekStart(iso) : iso.slice(0, 7));
    const counts = new Map();
    for (const x of sent) counts.set(keyOf(x.on), (counts.get(keyOf(x.on)) ?? 0) + 1);
    let cur = keyOf(first);
    const last = keyOf(today);
    for (let guard = 0; guard < 400; guard++) {
      timeline.push({ key: cur, unit, count: counts.get(cur) ?? 0 });
      if (cur >= last) break;
      if (unit === "day") cur = isoDay(dayMs(cur) + DAY);
      else if (unit === "week") cur = isoDay(dayMs(cur) + 7 * DAY);
      else {
        const [y, m] = cur.split("-").map(Number);
        cur = m === 12 ? `${y + 1}-01` : `${y}-${String(m + 1).padStart(2, "0")}`;
      }
    }
  }

  // Running totals, day by day: applications sent so far, and how many of them had heard back (or had an
  // answer) by that day. Counted within the range, so the last day matches the figures above.
  const cumulative = [];
  if (sent.length) {
    const first = days ? from : sent.reduce((m, x) => (x.on < m ? x.on : m), today);
    const bump = (map, iso) => map.set(iso, (map.get(iso) ?? 0) + 1);
    const sentBy = new Map(), heardBy = new Map(), answeredBy = new Map();
    for (const x of sent) {
      bump(sentBy, x.on);
      // A reply dated before the application went out is a recording slip: count it on the day it went out.
      const r = firstEvent(x.a, REPLY);
      if (r && r <= today) bump(heardBy, r < x.on ? x.on : r);
      const an = firstEvent(x.a, ANSWER);
      if (an && an <= today) bump(answeredBy, an < x.on ? x.on : an);
    }
    let total = 0, heardSoFar = 0, answeredSoFar = 0;
    for (let d = first, guard = 0; d <= today && guard < 4000; d = isoDay(dayMs(d) + DAY), guard++) {
      total += sentBy.get(d) ?? 0;
      heardSoFar += heardBy.get(d) ?? 0;
      answeredSoFar += answeredBy.get(d) ?? 0;
      cumulative.push({ day: d, sent: total, heard: heardSoFar, answered: answeredSoFar });
    }
  }

  // Days from going out to the first answer past the acknowledgement.
  const waits = [];
  for (const x of answered) {
    const d = firstEvent(x.a, ANSWER);
    if (d && d >= x.on) waits.push({ x, days: daysBetween(x.on, d) });
  }
  const BUCKETS = [["Same day", 0, 0], ["1 day", 1, 1], ["2–3", 2, 3], ["4–7", 4, 7], ["8–14", 8, 14], ["15–30", 15, 30], ["31+", 31, Infinity]];
  const waitBuckets = BUCKETS.map(([label, lo, hi]) => ({ label, lo, hi, count: waits.filter((w) => w.days >= lo && w.days <= hi).length }));
  const sortedWaits = waits.map((w) => w.days).sort((p, q) => p - q);
  const median = sortedWaits.length ? sortedWaits[Math.floor((sortedWaits.length - 1) / 2)] : null;

  // By channel: what came back from each, the strongest reply an application got.
  const outcome = (x) => (has(x, ANSWER) ? "answered" : has(x, REPLY) ? "acknowledged" : "none");
  const byChannel = new Map();
  for (const x of sent) {
    const name = x.a.channel ?? "Not recorded";
    if (!byChannel.has(name)) byChannel.set(name, { name, answered: 0, acknowledged: 0, none: 0, total: 0, apps: [] });
    const row = byChannel.get(name);
    row[outcome(x)]++;
    row.total++;
    row.apps.push(x);
  }
  let channels = [...byChannel.values()];
  const small = channels.filter((c) => c.total < 3 && c.name !== "Not recorded");
  if (small.length > 1) {
    channels = channels.filter((c) => !small.includes(c));
    const other = { name: `Other (${small.length} channels)`, answered: 0, acknowledged: 0, none: 0, total: 0, apps: [], folded: small.map((c) => c.name) };
    for (const c of small) for (const k of ["answered", "acknowledged", "none", "total"]) other[k] += c[k];
    channels.push(other);
  }
  const tail = (c) => (c.name === "Not recorded" ? 2 : c.folded ? 1 : 0);
  channels.sort((p, q) => tail(p) - tail(q) || q.total - p.total || p.name.localeCompare(q.name));

  // Why submissions stopped.
  const blocked = notSent.filter((x) => x.a.stage === "submit-blocked").map((x) => ({ x, ...blockReason(x.a) }));
  const reasons = [...BLOCK_REASONS.map(([key, name]) => ({ key, name })), { key: "other", name: "Something else" }]
    .map((r) => ({ ...r, items: blocked.filter((b) => b.key === r.key) }))
    .filter((r) => r.items.length)
    .sort((p, q) => (p.key === "other") - (q.key === "other") || q.items.length - p.items.length);
  const drafts = notSent.filter((x) => x.a.stage === "draft");
  const oldestDraft = drafts.reduce((m, x) => Math.max(m, daysBetween(x.on, today)), 0);

  // Stages of every record in range.
  const stages = [...PIPELINE, ...CLOSED, ...NOT_SENT].map((s) => ({ stage: s, count: scoped.filter((x) => x.a.stage === s).length }));

  // Candidates: what became of the postings found, and where they were found.
  const cands = data.candidates.filter((c) => inRange(c.firstSeen));
  const CSTATES = [["applied", "Applied"], ["approved", "Approved, not applied yet"], ["new", "Not reviewed yet"], ["dismissed", "Dismissed"]];
  const candStates = CSTATES.map(([state, name]) => ({ state, name, count: cands.filter((c) => c.state === state).length }));
  const siteCounts = new Map();
  for (const c of cands) {
    const site = c.sources[0]?.site ?? "unknown";
    siteCounts.set(site, (siteCounts.get(site) ?? 0) + 1);
  }
  let sites = [...siteCounts].map(([name, count]) => ({ name, count })).sort((p, q) => q.count - p.count || p.name.localeCompare(q.name));
  if (sites.length > 7) {
    const rest = sites.slice(6);
    sites = [...sites.slice(0, 6), { name: `Other (${rest.length} sites)`, count: rest.reduce((n, s) => n + s.count, 0) }];
  }

  return {
    range: rangeKey, from, today,
    records: scoped.length, totalRecords: data.applications.length,
    sent, notSent, heard, answered, further, interviews, offers, waiting, drafts, oldestDraft, blocked,
    timeline, cumulative, waits, waitBuckets, median, channels, reasons, stages, cands, candStates, sites,
  };
}

// ---------- drawing ----------

/** Rounded axis ticks: 0 and up to four clean steps past the largest value. */
function ticks(max) {
  if (max <= 0) return [0, 1];
  const raw = max / 4;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 5, 10].map((m) => m * mag).find((s) => s >= raw && s >= 1) ?? Math.max(1, Math.ceil(raw));
  const out = [];
  for (let v = 0; v <= max + step - 1e-9 && out.length < 7; v += step) out.push(Math.round(v));
  return out;
}

export function renderStats(data, query, { h, stageChip, stageNames }) {
  const params = new URLSearchParams(query ?? "");
  const rangeKey = RANGES.some(([k]) => k === params.get("range")) ? params.get("range") : "all";
  const s = computeStats(data, rangeKey);
  const tip = h("div", { class: "viz-tip", role: "presentation", hidden: true });
  const rangeName = RANGES.find(([k]) => k === rangeKey)[1].toLowerCase();
  const inRange = rangeKey === "all" ? "" : ` in the ${rangeName}`;

  // ---- the tooltip: one for the page, on hover and on keyboard focus ----
  const placeTip = (nodes, px, py) => {
    tip.replaceChildren(...nodes);
    tip.hidden = false;
    const w = tip.offsetWidth, hgt = tip.offsetHeight;
    tip.style.left = `${Math.max(8, Math.min(innerWidth - w - 8, px - w / 2))}px`;
    tip.style.top = `${py - hgt - 10 < 8 ? py + 18 : py - hgt - 10}px`;
  };
  const showTip = (mark, x, y) => {
    const r = mark.getBoundingClientRect();
    placeTip([h("strong", {}, mark.dataset.tipValue), h("span", {}, mark.dataset.tipLabel),
      ...(mark.dataset.tipMore ? [h("span", { class: "more" }, mark.dataset.tipMore)] : [])],
    x ?? r.left + r.width / 2, y ?? r.top);
  };
  const hideTip = () => { tip.hidden = true; };

  /** A mark answers hover and focus with its tooltip; the plot moves focus between marks with the arrows. */
  const mark = (el, value, label, more) => {
    el.dataset.tipValue = value;
    el.dataset.tipLabel = label;
    if (more) el.dataset.tipMore = more;
    el.setAttribute("aria-label", `${label}: ${value}${more ? `. ${more}` : ""}`);
    el.tabIndex = -1;
    el.addEventListener("pointermove", (e) => showTip(el, e.clientX, e.clientY));
    el.addEventListener("pointerleave", hideTip);
    el.addEventListener("focus", () => showTip(el));
    el.addEventListener("blur", hideTip);
    return el;
  };
  const roving = (plot) => {
    const marks = [...plot.querySelectorAll("[data-tip-value]")];
    if (!marks.length) return plot;
    marks[0].tabIndex = 0;
    plot.addEventListener("keydown", (e) => {
      const i = marks.indexOf(e.target);
      if (i < 0) return;
      const next = { ArrowRight: i + 1, ArrowDown: i + 1, ArrowLeft: i - 1, ArrowUp: i - 1, Home: 0, End: marks.length - 1 }[e.key];
      if (next === undefined) return;
      e.preventDefault();
      const to = marks[Math.max(0, Math.min(marks.length - 1, next))];
      marks.forEach((m) => { m.tabIndex = m === to ? 0 : -1; });
      to.focus();
    });
    return plot;
  };

  /** A chart with its title, an optional note, and its table twin behind a toggle. */
  const figure = (id, title, chart, table, note, wide) => {
    const tableBox = h("div", { class: "viz-table", hidden: true }, table);
    const chartBox = h("div", { class: "viz-chart" }, chart);
    const toggle = h("button", {
      type: "button", class: "viz-toggle", "aria-pressed": "false", "aria-controls": `${id}-body`,
      onclick: () => {
        const on = toggle.getAttribute("aria-pressed") !== "true";
        toggle.setAttribute("aria-pressed", String(on));
        tableBox.hidden = !on;
        chartBox.hidden = on;
        hideTip();
      },
    }, "Table");
    return h("figure", { class: `viz${wide ? " is-wide" : ""}`, "aria-labelledby": `${id}-h` },
      h("div", { class: "viz-head" }, h("h3", { id: `${id}-h` }, title), toggle),
      h("div", { id: `${id}-body` }, chartBox, tableBox),
      note ? h("figcaption", { class: "viz-note" }, note) : null);
  };

  const table = (head, rows) => h("table", { class: "viz-data" },
    h("thead", {}, h("tr", {}, head.map((t, i) => h("th", { scope: "col", class: i ? "n" : null }, t)))),
    h("tbody", {}, rows.map((r) => h("tr", {}, r.map((c, i) => (i ? h("td", { class: typeof c === "number" ? "n" : null }, typeof c === "number" ? num(c) : c) : h("th", { scope: "row" }, c)))))));

  /** Columns over an x axis: one series, so no legend; the peak and the last are labelled. */
  const columns = (items, labelOf, tipLabel, axisName) => {
    const max = Math.max(...items.map((i) => i.count), 0);
    const tk = ticks(max);
    const top = tk[tk.length - 1];
    const peak = items.reduce((b, i, n) => (i.count > items[b].count ? n : b), 0);
    const every = Math.max(1, Math.ceil(items.length / 8));
    const plot = h("div", { class: "cols", style: `--n:${items.length}`, role: "group", "aria-label": axisName },
      h("div", { class: "cols-grid", "aria-hidden": "true" },
        tk.map((t) => h("span", { class: "tick", style: `--at:${t / top}` }, h("span", {}, num(t))))),
      h("div", { class: "cols-plot" }, items.map((it, n) => {
        const label = n === peak && it.count > 0 ? num(it.count) : n === items.length - 1 && it.count > 0 && items.length > 1 ? num(it.count) : null;
        return mark(h("div", { class: `col${it.count ? "" : " is-zero"}` },
          h("span", { class: "col-bar", style: `--f:${it.count / top}` },
            label ? h("span", { class: "col-val", "aria-hidden": "true" }, label) : null)),
        num(it.count), tipLabel(it));
      })),
      h("div", { class: "cols-x", "aria-hidden": "true" }, items.map((it, n) =>
        // Every n-th column is labelled, and the last; a regular label too close to the last one gives way.
        h("span", {}, n === items.length - 1 || (n % every === 0 && items.length - 1 - n >= Math.ceil(every * 0.75)) ? labelOf(it) : ""))));
    return roving(plot);
  };

  /**
   * Running totals as lines on one axis (no second scale). A crosshair snaps to the nearest day under the
   * pointer, or moves with the arrow keys when the plot has focus, and the tooltip lists every series at
   * that day. Each line ends in a dot with its last value; the legend names them.
   */
  const lines = (points, series, axisName, dayName) => {
    const n = points.length;
    const max = Math.max(0, ...points.flatMap((p) => series.map((sr) => p[sr.key])));
    const tk = ticks(max);
    const top = tk[tk.length - 1];
    const X = (i) => (n === 1 ? 50 : (i / (n - 1)) * 100);
    const Y = (v) => (v / top) * 100; // up from the baseline
    const NS = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(NS, "svg");
    svg.setAttribute("viewBox", "0 0 100 100");
    svg.setAttribute("preserveAspectRatio", "none");
    svg.setAttribute("class", "line-svg");
    svg.setAttribute("aria-hidden", "true");
    const path = (d, cls) => {
      const el = document.createElementNS(NS, "path");
      el.setAttribute("d", d);
      el.setAttribute("class", cls);
      el.setAttribute("vector-effect", "non-scaling-stroke");
      return el;
    };
    for (const sr of series) {
      const d = points.map((p, i) => `${i ? "L" : "M"}${X(i).toFixed(3)},${(100 - Y(p[sr.key])).toFixed(3)}`).join("");
      if (sr.area) svg.append(path(`${d}L${X(n - 1).toFixed(3)},100L${X(0).toFixed(3)},100Z`, `line-area line-${sr.key}`));
      svg.append(path(d, `line line-${sr.key}`));
    }
    const last = points[n - 1];
    // End labels: one number each; a label too close to the one above it gives way (the tooltip and the
    // table still carry it).
    const ends = [];
    let prevY = null;
    for (const sr of [...series].sort((p, q) => last[q.key] - last[p.key])) {
      const y = Y(last[sr.key]);
      const room = prevY === null || prevY - y >= 9;
      ends.push(h("span", { class: `line-dot line-${sr.key} is-end`, style: `left:${X(n - 1)}%;bottom:${y}%`, "aria-hidden": "true" }));
      if (room) ends.push(h("span", { class: "line-endlabel", style: `bottom:${y}%`, "aria-hidden": "true" }, num(last[sr.key])));
      if (room) prevY = y;
    }
    const cross = h("span", { class: "line-cross", hidden: true, "aria-hidden": "true" });
    const dots = series.map((sr) => h("span", { class: `line-dot line-${sr.key}`, hidden: true, "aria-hidden": "true" }));
    const live = h("span", { class: "sr-only", "aria-live": "polite" });
    const plot = h("div", {
      class: "lines-plot", tabindex: "0", role: "group",
      "aria-label": `${axisName}. ${series.map((sr) => `${sr.name}: ${num(last[sr.key])}`).join(", ")} by ${dayName(last.day)}. Arrow keys move along the days.`,
    }, svg, ...ends, cross, ...dots, live);
    let at = n - 1;
    const set = (i, announce) => {
      at = Math.max(0, Math.min(n - 1, i));
      const p = points[at];
      cross.hidden = false;
      cross.style.left = `${X(at)}%`;
      dots.forEach((dot, k) => { dot.hidden = false; dot.style.left = `${X(at)}%`; dot.style.bottom = `${Y(p[series[k].key])}%`; });
      const r = plot.getBoundingClientRect();
      const highest = Math.max(...series.map((sr) => p[sr.key]));
      placeTip([h("span", { class: "tip-head" }, dayName(p.day)),
        ...series.map((sr) => h("span", { class: "tip-row" }, h("i", { class: `tip-key line-${sr.key}` }), h("b", {}, num(p[sr.key])), ` ${sr.name.toLowerCase()}`)),
        ...(p.answered !== undefined ? [h("span", { class: "more" }, `${num(p.answered)} answered past the acknowledgement`)] : [])],
      r.left + (X(at) / 100) * r.width, r.top + (1 - Y(highest) / 100) * r.height);
      if (announce) live.textContent = `${dayName(p.day)}: ${series.map((sr) => `${num(p[sr.key])} ${sr.name.toLowerCase()}`).join(", ")}`;
    };
    const clear = () => { cross.hidden = true; dots.forEach((d) => { d.hidden = true; }); hideTip(); };
    plot.addEventListener("pointermove", (e) => {
      const r = plot.getBoundingClientRect();
      set(Math.round(((e.clientX - r.left) / r.width) * (n - 1)), false);
    });
    // Leaving with the pointer hides the crosshair, unless the keyboard is using it (the page renders in a
    // shadow root, so the plot's own root says what has focus).
    plot.addEventListener("pointerleave", () => { if (plot.getRootNode().activeElement !== plot) clear(); });
    plot.addEventListener("focus", () => set(at, true));
    plot.addEventListener("blur", clear);
    plot.addEventListener("keydown", (e) => {
      const step = { ArrowRight: 1, ArrowUp: 1, ArrowLeft: -1, ArrowDown: -1, PageUp: 7, PageDown: -7 }[e.key];
      if (step !== undefined) { e.preventDefault(); set(at + step, true); } else if (e.key === "Home") { e.preventDefault(); set(0, true); } else if (e.key === "End") { e.preventDefault(); set(n - 1, true); }
    });
    // Five dates under the line (first, middle and last on a phone: dashboard.css hides the other two).
    const labels = Math.min(n, 5);
    const xs = [...new Set(Array.from({ length: labels }, (_, k) => (labels === 1 ? 0 : Math.round((k * (n - 1)) / (labels - 1)))))];
    return h("div", {},
      h("ul", { class: "viz-legend", "aria-hidden": "true" }, series.map((sr) => h("li", {}, h("span", { class: `lk line-${sr.key}` }), sr.name))),
      h("div", { class: "lines" },
        h("div", { class: "cols-grid", "aria-hidden": "true" }, tk.map((t) => h("span", { class: "tick", style: `--at:${t / top}` }, h("span", {}, num(t))))),
        plot,
        h("div", { class: "lines-x", "aria-hidden": "true" }, xs.map((i) => h("span", { style: `left:${X(i)}%`, class: i === 0 ? "is-first" : i === n - 1 ? "is-last" : null }, shortDate(points[i].day))))));
  };

  /** Horizontal bars on one baseline, one value at each tip. */
  const bars = (rows, { max, label } = {}) => {
    const top = max ?? Math.max(...rows.filter((r) => !r.group).map((r) => r.count), 1);
    const plot = h("div", { class: "hbars", role: "group", "aria-label": label },
      rows.map((r) => r.group
        ? h("p", { class: "hb-group", "aria-hidden": "true" }, r.group)
        : h("div", { class: `hb${r.count ? "" : " is-zero"}` },
            h("div", { class: "hb-label" }, r.name, r.sub ? h("span", { class: "hb-sub" }, r.sub) : null),
            // The whole row is the target, so a bar of one is as easy to hover as the longest.
            mark(h("div", { class: "hb-track" },
              h("span", { class: "hb-bar", style: `--f:${r.count / top}` }),
              h("span", { class: "hb-val", "aria-hidden": "true" }, num(r.count))),
            num(r.count), r.tipLabel ?? (typeof r.name === "string" ? r.name : r.key), r.more))));
    return roving(plot);
  };

  const sentCount = s.sent.length;
  const parts = [];

  // ---- the head: the range, and what is being counted ----
  parts.push(h("div", { class: "list-head stats-head" },
    h("h2", { class: "view-title", id: "stats-h" }, "Stats"),
    h("nav", { class: "seg stats-range", "aria-label": "Days counted" },
      RANGES.map(([k, name]) => h("a", { class: "seg-btn", href: k === "all" ? "#/stats" : `#/stats?range=${k}`, "aria-current": k === rangeKey ? "page" : null }, name))),
    h("span", { class: "shown" }, rangeKey === "all"
      ? `${plural(s.totalRecords, "application record")} and ${plural(data.candidates.length, "candidate")}`
      : `${shortDate(s.from)} to ${shortDate(s.today)}`)));

  // ---- the figures: the counts the page leads with ----
  const figureCell = (value, label, note, hero) =>
    h("div", { class: `fig${hero ? " is-hero" : ""}${value ? "" : " is-zero"}` },
      h("span", { class: "fig-n" }, num(value)),
      h("span", { class: "fig-label" }, label),
      note ? h("span", { class: "fig-note" }, note) : null);
  const blockedCount = s.notSent.length - s.drafts.length;
  parts.push(h("div", { class: "figs", role: "list", "aria-label": "Totals" },
    [figureCell(sentCount, "Sent", rangeKey === "all" ? `of ${plural(s.records, "record")}` : `went out${inRange}`, true),
      figureCell(s.notSent.length, "Not sent", `${plural(s.drafts.length, "draft")} · ${num(blockedCount)} blocked`),
      figureCell(s.heard.length, "Heard back", `${pct(s.heard.length, sentCount)} of sent`),
      figureCell(s.answered.length, "Answered", `${pct(s.answered.length, sentCount)} of sent, past the auto-reply`),
      figureCell(s.further.length, "Test or interview", s.offers.length ? `${plural(s.offers.length, "offer")}` : `${plural(s.interviews.length, "interview")}`),
      figureCell(s.waiting.length, "Waiting", `no news for ${WAITING_DAYS}+ days`),
    ].map((c) => { c.setAttribute("role", "listitem"); return c; })));

  if (!s.records && !s.cands.length) {
    parts.push(h("p", { class: "placeholder" }, `Nothing was sent, recorded or found${inRange}.`));
    return h("section", { class: "panel stats", "aria-labelledby": "stats-h" }, ...parts, tip);
  }

  const grid = h("div", { class: "viz-grid" });
  parts.push(grid);
  const none = (text) => h("p", { class: "placeholder" }, text);

  // ---- sent over time ----
  if (s.timeline.length) {
    const unit = s.timeline[0].unit;
    const name = (it) => (unit === "month" ? monthName(it.key) : shortDate(it.key));
    const tipLabel = (it) => (unit === "day" ? shortDate(it.key) : unit === "week" ? `Week of ${shortDate(it.key)}` : monthName(it.key));
    const peak = s.timeline.reduce((b, it) => (it.count > b.count ? it : b), s.timeline[0]);
    grid.append(figure("sent-time", `Sent, by ${unit}`,
      columns(s.timeline, name, tipLabel, `Applications sent per ${unit}`),
      table([unit === "week" ? "Week of" : unit === "day" ? "Day" : "Month", "Sent"], s.timeline.map((it) => [tipLabel(it).replace(/^Week of /, ""), it.count])),
      `The busiest ${unit}: ${tipLabel(peak).replace(/^Week of /, "the week of ")}, with ${plural(peak.count, "application")}.`, true));
  }

  // ---- running totals ----
  if (s.cumulative.length) {
    const byDay = new Map(s.cumulative.map((p) => [p.day, p]));
    const unit = s.timeline[0]?.unit ?? "day";
    const endOf = (key) => {
      if (unit === "day") return key;
      if (unit === "week") return isoDay(dayMs(key) + 6 * DAY);
      const [y, m] = key.split("-").map(Number);
      return isoDay(Date.UTC(y, m, 0));
    };
    const rows = s.timeline.map((it) => {
      const end = endOf(it.key) > s.today ? s.today : endOf(it.key);
      const p = byDay.get(end) ?? s.cumulative[s.cumulative.length - 1];
      return [end === s.today ? `${shortDate(end)} (today)` : shortDate(end), p.sent, p.heard, p.answered];
    });
    const last = s.cumulative[s.cumulative.length - 1];
    const fullDay = (iso) => new Date(`${iso}T12:00:00Z`).toLocaleDateString("en-GB", { weekday: "short", day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });
    grid.append(figure("sent-total", "Sent and heard back, in total",
      lines(s.cumulative, [{ key: "sent", name: "Sent", area: true }, { key: "heard", name: "Heard back" }], "Running totals of applications sent and heard back", fullDay),
      table([unit === "day" ? "Day" : `By the end of the ${unit}`, "Sent so far", "Heard back so far", "Answered so far"], rows),
      `Counted from ${shortDate(s.cumulative[0].day)}: ${plural(last.sent, "application")} sent, ${num(last.heard)} of them heard back by today (${pct(last.heard, last.sent)}). A line counts an application on the day its first reply came.`, true));
  }

  // ---- from sent to an answer ----
  {
    const steps = [
      { name: "Sent", count: sentCount },
      { name: "Heard back", count: s.heard.length, sub: `${pct(s.heard.length, sentCount)} of sent` },
      { name: "Answered", count: s.answered.length, sub: `${pct(s.answered.length, sentCount)} of sent` },
      { name: "Test or interview", count: s.further.length, sub: `${pct(s.further.length, sentCount)} of sent` },
      { name: "Offer", count: s.offers.length, sub: `${pct(s.offers.length, sentCount)} of sent` },
    ];
    for (const st of steps) st.more = st.sub;
    grid.append(figure("funnel", "From sent to an answer",
      sentCount ? bars(steps, { max: sentCount, label: "Sent applications by how far they got" }) : none(`Nothing went out${inRange}.`),
      table(["Step", "Applications", "Of sent"], steps.map((st) => [st.name, st.count, pct(st.count, sentCount)])),
      "Heard back counts any reply, the automatic acknowledgement too. Answered leaves acknowledgements out: a rejection, a test, an interview or an offer."));
  }

  // ---- where every record stands ----
  {
    const groups = [["In progress", PIPELINE], ["Closed", CLOSED], ["Not sent", NOT_SENT]];
    const rows = [];
    for (const [title, list] of groups) {
      rows.push({ group: title });
      for (const st of s.stages.filter((x) => list.includes(x.stage))) {
        rows.push({ key: st.stage, name: stageChip(st.stage), tipLabel: stageNames[st.stage] ?? st.stage, count: st.count, more: `${pct(st.count, s.records)} of the records` });
      }
    }
    grid.append(figure("stages", "Where every record stands",
      s.records ? bars(rows, { label: "Applications by their current stage" }) : none(`No application recorded${inRange}.`),
      table(["Stage", "Applications"], s.stages.map((x) => [stageNames[x.stage] ?? x.stage, x.count])),
      null));
  }

  // ---- days until an answer ----
  {
    const items = s.waitBuckets.map((b) => ({ ...b, key: b.label }));
    grid.append(figure("waits", "Days until an answer",
      s.waits.length
        ? columns(items, (it) => it.label, (it) => (it.lo === 0 ? "Answered the same day" : it.label === "1 day" ? "Answered the next day" : `Answered after ${it.label} days`), "Answers by the days they took")
        : none(`No answer past the acknowledgement${inRange} yet.`),
      table(["Days", "Answers"], items.map((it) => [it.label, it.count])),
      s.waits.length ? `From the day an application went out to its first answer past the acknowledgement. Half came within ${plural(s.median, "day")} (from ${plural(s.waits.length, "answer")}).` : null));
  }

  // ---- not sent ----
  {
    const rows = s.reasons.map((r) => ({ name: r.name, count: r.items.length, more: r.items.slice(0, 3).map((b) => b.x.a.company).join(", ") + (r.items.length > 3 ? "…" : "") }));
    const note = [
      s.blocked.length ? "Sorted by the words in each blocked submission's note; the table shows every note." : null,
      s.drafts.length ? `${plural(s.drafts.length, "draft")} never went out; the oldest was started ${plural(s.oldestDraft, "day")} ago.` : null,
    ].filter(Boolean).join(" ");
    grid.append(figure("blocked", "Why submissions stopped",
      s.blocked.length ? bars(rows, { label: "Blocked submissions by reason" }) : none(`No submission was blocked${inRange}.`),
      table(["Application", "Reason", "Note"], s.blocked.map((b) => [h("a", { href: `#/app/${encodeURIComponent(b.x.a.id)}` }, b.x.a.company), b.name, b.note || "—"])),
      note || null));
  }

  // ---- by channel ----
  {
    const SEGS = [["answered", "Answered"], ["acknowledged", "Acknowledged only"], ["none", "No reply"]];
    const top = Math.max(...s.channels.map((c) => c.total), 1);
    const legend = h("ul", { class: "viz-legend", "aria-hidden": "true" }, SEGS.map(([k, name]) => h("li", {}, h("span", { class: `sw seg-${k}` }), name)));
    const plot = h("div", { class: "hbars stacked", role: "group", "aria-label": "Sent applications by channel and the reply each got" },
      s.channels.map((c) => h("div", { class: "hb" },
        h("div", { class: "hb-label", title: c.folded ? c.folded.join(", ") : null }, c.name),
        h("div", { class: "hb-track" },
          h("span", { class: "hb-stack", style: `--f:${c.total / top}` },
            SEGS.filter(([k]) => c[k] > 0).map(([k, name]) =>
              mark(h("span", { class: `hb-seg seg-${k}`, style: `flex-grow:${c[k]}` }), num(c[k]), `${c.name}: ${name.toLowerCase()}`, `${pct(c[k], c.total)} of ${plural(c.total, "application")} sent`))),
          h("span", { class: "hb-val", "aria-hidden": "true" }, num(c.total))))));
    grid.append(figure("channels", "Replies, by channel",
      sentCount ? h("div", {}, legend, roving(plot)) : none(`Nothing went out${inRange}.`),
      table(["Channel", "Sent", "Answered", "Acknowledged only", "No reply", "Heard back"],
        s.channels.map((c) => [c.name, c.total, c.answered, c.acknowledged, c.none, pct(c.answered + c.acknowledged, c.total)])),
      "Each application counts once, by the furthest reply it got. Channels with fewer than three applications are folded into Other.", true));
  }

  // ---- candidates ----
  {
    const total = s.cands.length;
    const rows = s.candStates.map((c) => ({ name: c.name, count: c.count, more: `${pct(c.count, total)} of ${plural(total, "posting")} found` }));
    grid.append(figure("cands", "What became of the postings found",
      total ? bars(rows, { label: "Candidates by what became of them" }) : none(`No posting was found${inRange}.`),
      table(["Status", "Candidates"], s.candStates.map((c) => [c.name, c.count])),
      total ? `${plural(total, "posting")} found by searches${inRange}.` : null));
    const siteRows = s.sites.map((x) => ({ name: x.name, count: x.count, more: `${pct(x.count, total)} of the postings found` }));
    grid.append(figure("sites", "Where the postings were found",
      total ? bars(siteRows, { label: "Candidates by the site they were found on" }) : none(`No posting was found${inRange}.`),
      table(["Site", "Candidates"], s.sites.map((x) => [x.name, x.count])),
      "Each posting counts once, on the site it was first found."));
  }

  return h("section", { class: "panel stats", "aria-labelledby": "stats-h" }, ...parts, tip);
}
