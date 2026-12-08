/**
 * The Inbox tab: proposals other repositories dropped in inbox/, reviewed here.
 *
 * Proposals arrive one file at a time, and a newer one often replaces an older one
 * (another repository may not edit a file it already dropped). Read one by one, they
 * are hard to follow, so this tab groups them into topics: proposals that replace,
 * follow or overlap each other land together. Each topic says what to do, in order:
 * answer the open questions, accept the current proposal, reject the replaced ones.
 *
 * Accept turns a facts proposal into a source and rebuilds (the server keeps it only if
 * the build still passes; its conflicts become questions in Reconcile), or makes a hint
 * proposal's hints citable; reject sets it aside with its reason. Either way it stays in
 * the queue with its decision. A topic of its own holds what a voice compile drafted.
 *
 * Ported from project-cv's inbox tab; in halcyon the proposals live in the store, and their
 * relations are typed (replaces, replaces part, after) instead of guessed from the notes.
 */

import { $, el, state, toast, typing } from "./app.js";
import { loadVoiceDrafts, voiceDraftCount, voiceDraftCounts, voiceDraftsPane } from "./inbox_voice.js";

/** The topic id of the voice drafts (never a proposal id: those start with a date). */
const VOICE = "voice-drafts";

const WAITING = new Set(["pending", "needs-answer"]);

let items = [];
/** file → derived facts: replacements, ordering, recommendation. */
let info = new Map();
let topics = [];
let activeTopic = null;
let busy = false;
/** file → Set of `collection/key` the reviewer chose to leave out on accept. */
const excluded = new Map();
/** file → draft answers, so a re-render does not lose what was typed. */
const drafts = new Map();
/** file whose reject reason box is open. */
let rejecting = null;
let confirmBulk = false;

async function call(path, method = "GET", body) {
  let res;
  try {
    res = await fetch(path, {
      method,
      headers: body ? { "content-type": "application/json" } : undefined,
      body: body ? JSON.stringify(body) : undefined,
    });
  } catch {
    throw new Error("The halcyon server is not responding, so nothing was saved. Start it again (halcyon ui) and retry.");
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const error = new Error(data.error ?? `${res.status}`);
    error.status = res.status;
    error.details = data.details;
    throw error;
  }
  return data;
}

const byFile = (file) => items.find((i) => i.file === file);
const statusOf = (item) => (item.ok ? item.proposal.inbox.status : "invalid");
const isWaiting = (item) => !item.ok || WAITING.has(statusOf(item));
const keyOf = (r) => `${r.collection}/${r.key}`;
const labelOf = (file) => byFile(file)?.proposal?.label ?? file;
const shortDate = (item) => item.proposal?.inbox.received ?? "";
const isHints = (item) => item.kind === "hints";

/* ---------------------------------------------------------------- derive -- */

/**
 * What each proposal's relations mean now. A claim to replace another proposal
 * counts while its author is not rejected; "reject" in the notes replaces the whole
 * target, "replaces"/"supersedes" only the records both carry.
 */
function derive() {
  info = new Map();
  for (const item of items) {
    info.set(item.file, {
      keys: item.ok ? item.proposal.records.map(keyOf) : [],
      replacedBy: [],
      after: [],
      related: [],
      replacedKeys: new Set(),
      full: false,
    });
  }
  for (const item of items) {
    if (!item.ok) continue;
    const mine = info.get(item.file);
    for (const r of item.relations ?? []) {
      const other = info.get(r.target);
      if (!other) continue;
      if (r.type === "replaces" || r.type === "replaces-part") {
        if (statusOf(item) === "rejected") continue;
        const whole = r.type === "replaces";
        other.replacedBy.push({ file: item.file, whole, keys: whole ? other.keys : r.shared, quote: r.quote });
      } else if (r.type === "after") {
        mine.after.push({ file: r.target, quote: r.quote });
      } else {
        mine.related.push({ file: r.target, quote: r.quote });
        other.related.push({ file: item.file, quote: r.quote });
      }
    }
  }
  for (const [file, d] of info) {
    for (const by of d.replacedBy) for (const k of by.keys) d.replacedKeys.add(k);
    d.full = d.replacedBy.some((b) => b.whole) || (d.keys.length > 0 && d.keys.every((k) => d.replacedKeys.has(k)));
    // Records another proposal replaces start out excluded; the reviewer can put them back.
    if (!excluded.has(file)) {
      excluded.set(file, new Set(d.full ? [] : [...d.replacedKeys].filter((k) => d.keys.includes(k))));
    }
  }
  for (const [file, d] of info) {
    const item = byFile(file);
    d.waitsFor = d.after.filter((a) => {
      const other = byFile(a.file);
      return other && isWaiting(other) && !info.get(a.file).full;
    });
    d.action = recommend(item, d);
  }
  topics = groupTopics();
  const voice = voiceDraftCount();
  if (voice) {
    topics.unshift({ id: VOICE, title: "Voice drafts", keys: [], members: [], counts: {}, waiting: voice, newest: "", voice: true });
  }
  if (activeTopic && !topics.some((t) => t.id === activeTopic)) activeTopic = null;
  if (!activeTopic) activeTopic = topics.find((t) => t.waiting > 0)?.id ?? topics[0]?.id ?? null;
}

/** One of: fix, reject, answer, wait, accept, done. */
function recommend(item, d) {
  if (!item.ok) return "fix";
  if (!isWaiting(item)) return "done";
  if (d.full) return "reject";
  const inbox = item.proposal.inbox;
  if (inbox.questions.length || inbox.schemaGaps.length) return "answer";
  if (d.waitsFor.length) return "wait";
  return "accept";
}

/**
 * Topics: proposals still in play (waiting and not replaced, or accepted) join when
 * they refer to each other or carry the same record. Replaced and rejected ones then
 * join the topic of whichever proposal replaced or mentioned them.
 */
function groupTopics() {
  const parent = new Map(items.map((i) => [i.file, i.file]));
  const find = (f) => (parent.get(f) === f ? f : (parent.set(f, find(parent.get(f))), parent.get(f)));
  const union = (a, b) => parent.set(find(a), find(b));
  const core = (item) => item.ok && ((isWaiting(item) && !info.get(item.file).full) || statusOf(item) === "accepted");

  const neighbours = new Map(items.map((i) => [i.file, []]));
  for (const item of items) {
    for (const r of item.relations ?? []) {
      neighbours.get(item.file).push(r.target);
      neighbours.get(r.target)?.push(item.file);
    }
  }
  const cores = items.filter(core);
  for (const a of cores) {
    for (const b of cores) {
      if (a === b) continue;
      const shared = info.get(a.file).keys.some((k) => info.get(b.file).keys.includes(k));
      if (shared || neighbours.get(a.file).includes(b.file)) union(a.file, b.file);
    }
  }
  // Attach the rest, newest replacer first, until nothing moves.
  const placed = new Set(cores.map((c) => c.file));
  let moved = true;
  while (moved) {
    moved = false;
    for (const item of items) {
      if (placed.has(item.file)) continue;
      const d = info.get(item.file);
      const sharing = items.filter(
        (o) => o !== item && placed.has(o.file) && info.get(o.file).keys.some((k) => d.keys.includes(k)),
      );
      const candidates = [
        ...d.replacedBy.map((b) => b.file).sort((a, b) => b.localeCompare(a)),
        ...neighbours.get(item.file),
        ...sharing.map((o) => o.file),
      ];
      const home = candidates.find((f) => placed.has(f));
      if (home) {
        union(item.file, home);
        placed.add(item.file);
        moved = true;
      }
    }
  }

  const groups = new Map();
  for (const item of items) {
    const root = find(item.file);
    if (!groups.has(root)) groups.set(root, []);
    groups.get(root).push(item);
  }
  const list = [...groups.values()].map((members) => {
    members.sort((a, b) => shortDate(b).localeCompare(shortDate(a)) || b.file.localeCompare(a.file));
    const live = members.filter((m) => isWaiting(m) && !["reject", "fix"].includes(info.get(m.file).action));
    const lead = live[0] ?? members.find((m) => statusOf(m) === "accepted") ?? members[0];
    const counts = { accept: 0, reject: 0, answer: 0, wait: 0, fix: 0 };
    for (const m of members) {
      const a = info.get(m.file).action;
      if (a in counts) counts[a] += 1;
    }
    const keys = [...new Set(live.flatMap((m) => info.get(m.file).keys))];
    return {
      id: lead.file,
      title: lead.ok ? lead.proposal.label : lead.file,
      keys,
      members,
      counts,
      waiting: members.filter(isWaiting).length,
      newest: shortDate(members[0]),
    };
  });
  const rank = (t) => (t.waiting === 0 ? 3 : t.counts.accept || t.counts.reject ? 0 : t.counts.answer || t.counts.fix ? 1 : 2);
  return list.sort((a, b) => rank(a) - rank(b) || b.newest.localeCompare(a.newest) || a.id.localeCompare(b.id));
}

/* ----------------------------------------------------------------- badge -- */

function updateBadge() {
  const tab = document.querySelector('.rail-link[data-route="inbox"]');
  if (!tab) return;
  const n = items.filter(isWaiting).length + voiceDraftCount();
  const badge = tab.querySelector(".tab-badge");
  badge.textContent = n > 0 ? String(n) : "";
  badge.hidden = n === 0;
  tab.setAttribute("aria-label", n > 0 ? `Inbox, ${n} waiting` : "Inbox");
}

/* ------------------------------------------------------------------ rail -- */

function plural(n, one, many = `${one}s`) {
  return `${n} ${n === 1 ? one : many}`;
}

function countChips(t) {
  const chips = [];
  if (t.voice) {
    const c = voiceDraftCounts();
    if (c.rules) chips.push(["accept", plural(c.rules, "rule")]);
    if (c.observations) chips.push(["accept", plural(c.observations, "observation")]);
    return chips.map(([kind, text]) => el("span", `inbox-chip is-${kind}`, text));
  }
  if (t.counts.accept) chips.push(["accept", `${t.counts.accept} to accept`]);
  if (t.counts.answer) chips.push(["answer", `${t.counts.answer} need${t.counts.answer === 1 ? "s" : ""} answers`]);
  if (t.counts.wait) chips.push(["wait", `${t.counts.wait} waiting`]);
  if (t.counts.reject) chips.push(["reject", `${t.counts.reject} replaced`]);
  if (t.counts.fix) chips.push(["fix", `${t.counts.fix} broken`]);
  if (!chips.length) chips.push(["done", "done"]);
  return chips.map(([kind, text]) => el("span", `inbox-chip is-${kind}`, text));
}

function keysLine(keys) {
  if (!keys.length) return "";
  const shown = keys.slice(0, 3).map((k) => k.split("/")[1]);
  return keys.length > 3 ? `${shown.join(", ")} +${keys.length - 3}` : shown.join(", ");
}

function renderRail() {
  const replaced = items.filter((i) => info.get(i.file)?.action === "reject");
  const head = $("#inbox-rail-head");
  head.replaceChildren();
  const waiting = items.filter(isWaiting).length;
  const drafts = voiceDraftCount();
  const summary = el("p", "inbox-summary");
  summary.append(
    el(
      "strong",
      "",
      waiting || drafts
        ? [waiting && plural(waiting, "proposal"), drafts && plural(drafts, "voice draft")].filter(Boolean).join(" and ") + " waiting"
        : "Nothing waiting",
    ),
    document.createTextNode(waiting ? `, in ${plural(topics.filter((t) => t.waiting).length, "topic")}.` : "."),
  );
  head.append(summary);
  if (replaced.length) {
    const btn = el(
      "button",
      `btn btn-quiet inbox-bulk${confirmBulk ? " is-confirming" : ""}`,
      confirmBulk ? `Confirm: reject ${replaced.length}` : `Reject all ${replaced.length} replaced`,
    );
    btn.title = "Marks every proposal that a newer one replaces as rejected. Nothing reaches the databank.";
    btn.onclick = () => (confirmBulk ? rejectMany(replaced) : ((confirmBulk = true), renderRail()));
    head.append(btn);
    if (confirmBulk) {
      const cancel = el("button", "btn btn-ghost btn-quiet", "Cancel");
      cancel.onclick = () => ((confirmBulk = false), renderRail());
      head.append(cancel);
    }
  }

  const list = $("#inbox-list");
  list.replaceChildren();
  if (!topics.length) {
    const empty = el("li", "queue-empty", "Nothing to review.");
    empty.setAttribute("role", "option");
    empty.setAttribute("aria-disabled", "true");
    list.append(empty);
    return;
  }
  let band = null;
  for (const t of topics) {
    const name = t.waiting ? "To decide" : "Done";
    if (name !== band) {
      const li = el("li", "queue-band", name);
      li.setAttribute("aria-hidden", "true");
      list.append(li);
      band = name;
    }
    const li = el("li", `qitem inbox-item${t.id === activeTopic ? " is-active" : ""}`);
    li.setAttribute("role", "option");
    li.setAttribute("aria-selected", String(t.id === activeTopic));
    li.id = `inbox-opt-${t.id}`;
    li.tabIndex = t.id === activeTopic ? 0 : -1;
    const meta = el("span", "qitem-meta inbox-item-meta");
    meta.append(...countChips(t));
    li.append(el("span", "inbox-item-title", t.title), el("span", "inbox-item-keys inbox-mono", keysLine(t.keys)), meta);
    li.onclick = () => openTopic(t.id);
    list.append(li);
  }
  list.setAttribute("aria-activedescendant", activeTopic ? `inbox-opt-${activeTopic}` : "");
}

/* ----------------------------------------------------------- field diffs -- */

function stable(value) {
  if (Array.isArray(value)) return `[${value.map(stable).join(",")}]`;
  if (value && typeof value === "object") {
    return `{${Object.keys(value)
      .sort()
      .filter((k) => value[k] !== undefined && value[k] !== null)
      .map((k) => `${JSON.stringify(k)}:${stable(value[k])}`)
      .join(",")}}`;
  }
  return JSON.stringify(value ?? null);
}

/** The databank's current merged record, null when it has none, undefined if unknowable. */
function currentRecord(collection, key) {
  const doc = state?.full;
  if (!doc) return undefined;
  const coll = doc[collection];
  if (!Array.isArray(coll)) return undefined;
  return coll.find((r) => r.key === key) ?? null;
}

/** A text value: an object keyed by language codes ({en: …}, {de: …, en: …}). */
function isText(value) {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const keys = Object.keys(value);
  return keys.length > 0 && keys.every((k) => /^[a-z]{2}$/.test(k));
}

function fieldValue(value) {
  if (isText(value)) {
    const wrap = el("div", "inbox-bilingual");
    const langs = state?.languages ?? [];
    const codes = [...langs.filter((c) => c in value), ...Object.keys(value).filter((c) => !langs.includes(c)).sort()];
    for (const code of codes) {
      const row = el("div", "inbox-bilingual-row");
      const text = el("span", "inbox-lang-value", String(value[code]));
      text.lang = code;
      row.append(el("span", "inbox-lang-tag", code.toUpperCase()), text);
      wrap.append(row);
    }
    return wrap;
  }
  if (value && typeof value === "object" && !Array.isArray(value) && "start" in value) {
    return el("span", "", `${value.start} – ${value.ongoing ? "present" : value.end ?? "?"}`);
  }
  if (Array.isArray(value) && value.every((v) => typeof v === "string")) {
    return el("span", "", value.join(" · "));
  }
  if (Array.isArray(value) && value.every((v) => v && typeof v === "object" && "name" in v)) {
    return el("span", "", value.map((v) => (v.level ? `${v.name} (${v.level})` : v.name)).join(" · "));
  }
  if (value && typeof value === "object") return el("pre", "inbox-json", JSON.stringify(value, null, 2));
  return el("span", "", String(value));
}

/** Lists of named items (skills): what is added, dropped or re-levelled. */
function namedListDiff(now, next) {
  const byName = (list) => new Map(list.map((v) => [v.name, v]));
  const a = byName(now);
  const b = byName(next);
  const ul = el("ul", "inbox-itemdiff");
  for (const [name, v] of b) {
    const old = a.get(name);
    if (!old) ul.append(el("li", "is-added", `+ ${name}${v.level ? ` (${v.level})` : ""}`));
    else if (stable(old) !== stable(v)) {
      ul.append(el("li", "is-changed", `~ ${name}: ${old.level ?? "?"} → ${v.level ?? "?"}`));
    } else ul.append(el("li", "is-same", `  ${name}${v.level ? ` (${v.level})` : ""}`));
  }
  for (const [name, v] of a) {
    if (!b.has(name)) ul.append(el("li", "is-removed", `− ${name}${v.level ? ` (${v.level})` : ""}`));
  }
  return ul;
}

function isNamedList(value) {
  return Array.isArray(value) && value.length > 0 && value.every((v) => v && typeof v === "object" && "name" in v);
}

function recordCard(item, record, selectable) {
  const key = keyOf(record);
  const d = info.get(item.file);
  const off = excluded.get(item.file)?.has(key);
  const card = el("article", `inbox-record${off ? " is-off" : ""}`);
  const head = el("header", "inbox-record-head");
  const current = currentRecord(record.collection, record.key);

  if (selectable) {
    const label = el("label", "inbox-include");
    const box = el("input");
    box.type = "checkbox";
    box.checked = !off;
    box.onchange = () => {
      const set = excluded.get(item.file);
      if (box.checked) set.delete(key);
      else set.add(key);
      renderDetail();
    };
    label.append(box, el("span", "inbox-mono", `${record.collection} › ${record.key}`));
    head.append(label);
  } else {
    head.append(el("span", "inbox-record-title inbox-mono", `${record.collection} › ${record.key}`));
  }
  const kind =
    current === undefined ? null : current === null ? ["new", "new record"] : ["update", "changes an existing record"];
  if (kind) head.append(el("span", `inbox-chip is-${kind[0]}`, kind[1]));
  if (d.replacedKeys.has(key) && !d.full) {
    const by = d.replacedBy.find((b) => b.keys.includes(key));
    head.append(el("span", "inbox-chip is-reject", `replaced by ${byFile(by.file)?.proposal?.id ?? by.file}`));
  }
  card.append(head);

  const dl = el("dl", "inbox-fields");
  const same = el("dl", "inbox-fields");
  let sameCount = 0;
  for (const [name, value] of Object.entries(record.fields ?? {})) {
    const before = current ? current[name] : undefined;
    const has = before !== undefined && before !== null;
    const status = !current ? "plain" : !has ? "added" : stable(before) === stable(value) ? "same" : "changed";
    const target = status === "same" ? same : dl;
    if (status === "same") sameCount += 1;
    const dt = el("dt", "", name);
    if (status === "added" || status === "changed") dt.append(el("span", `inbox-diff-tag is-${status}`, status === "added" ? "new" : "changed"));
    const dd = el("dd");
    if (status === "changed" && isNamedList(before) && isNamedList(value)) {
      dd.append(namedListDiff(before, value));
    } else if (status === "changed") {
      const now = el("div", "inbox-was");
      now.append(el("span", "inbox-was-tag", "now"), fieldValue(before));
      const next = el("div", "inbox-will");
      next.append(el("span", "inbox-was-tag", "proposed"), fieldValue(value));
      dd.append(now, next);
    } else {
      dd.append(fieldValue(value));
    }
    const flag = record.flags?.[name];
    if (flag) {
      const f = el("p", "inbox-flag");
      f.append(el("span", "inbox-flag-mark", "⚑ Flag: "), document.createTextNode(flag));
      dd.append(f);
    }
    target.append(dt, dd);
  }
  if (dl.childElementCount) card.append(dl);
  if (sameCount) {
    const det = el("details", "inbox-same");
    det.append(el("summary", "", `${plural(sameCount, "field")} already the same in the databank`), same);
    card.append(det);
  }
  if (!dl.childElementCount && !sameCount) card.append(el("p", "inbox-note", "No fields."));
  if (record.note) card.append(el("p", "inbox-note", record.note));
  return card;
}

/* ---------------------------------------------------------------- detail -- */

function say(text) {
  const status = $("#inbox-status");
  status.textContent = "";
  setTimeout(() => (status.textContent = text), 50);
}

function errorBox(error) {
  const box = el("div", "inbox-live");
  box.append(el("p", "inbox-error-title", error.message));
  const details = Array.isArray(error.details) ? error.details : [];
  if (details.length) {
    const ul = el("ul", "inbox-lines is-error");
    for (const line of details) ul.append(el("li", "", String(line)));
    box.append(ul);
  }
  say(error.message);
  return box;
}

/** file → last error shown under its card. */
const errors = new Map();

const ACTION_TEXT = {
  accept: "Ready to accept",
  answer: "Needs your answers",
  wait: "Accept another one first",
  reject: "Replaced: reject",
  fix: "Broken file",
  done: "Decided",
};

function link(file) {
  const a = el("a", "inbox-link", labelOf(file));
  a.href = `#inbox-card-${file}`;
  a.onclick = (event) => {
    event.preventDefault();
    const topic = topics.find((t) => t.members.some((m) => m.file === file));
    if (topic && topic.id !== activeTopic) openTopic(topic.id);
    requestAnimationFrame(() => document.getElementById(`inbox-card-${file}`)?.scrollIntoView({ block: "start", behavior: "smooth" }));
  };
  return a;
}

function relationLine(prefix, file, quote, extra) {
  const li = el("li");
  li.append(el("span", "inbox-rel-kind", prefix), link(file));
  const other = byFile(file);
  if (other) li.append(el("span", `inbox-chip is-${statusOf(other) === "accepted" ? "done" : info.get(file).action}`, statusOf(other) === "accepted" ? "accepted" : statusOf(other) === "rejected" ? "rejected" : ACTION_TEXT[info.get(file).action].toLowerCase()));
  if (extra) li.append(el("span", "inbox-rel-extra", extra));
  if (quote) li.append(el("q", "inbox-quote", quote));
  return li;
}

function questionBlock(item, kind, text) {
  const block = el("div", "inbox-question");
  block.append(el("p", "inbox-question-text", text));
  const draftKey = `${kind}:${text}`;
  const fileDrafts = drafts.get(item.file) ?? new Map();
  drafts.set(item.file, fileDrafts);
  if (kind === "question") {
    const area = el("textarea", "input inbox-answer");
    area.rows = 2;
    area.placeholder = "Your answer…";
    area.value = fileDrafts.get(draftKey) ?? "";
    area.setAttribute("aria-label", `Answer: ${text}`);
    area.oninput = () => fileDrafts.set(draftKey, area.value);
    const save = el("button", "btn btn-quiet", "Save answer");
    save.onclick = () => answer(item, kind, text, area.value);
    area.onkeydown = (event) => {
      if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) save.onclick();
    };
    const row = el("div", "inbox-answer-row");
    row.append(area, save);
    block.append(row);
  } else {
    const row = el("div", "inbox-answer-row");
    const input = el("input", "input inbox-answer");
    input.type = "text";
    input.placeholder = "Comment (optional)";
    input.value = fileDrafts.get(draftKey) ?? "";
    input.setAttribute("aria-label", `Comment on schema gap: ${text}`);
    input.oninput = () => fileDrafts.set(draftKey, input.value);
    const keep = el("button", "btn btn-quiet", "Keep in the note");
    keep.title = "Leave the schema as it is; the information stays in the record's note.";
    keep.onclick = () => answer(item, kind, text, input.value);
    row.append(input, keep);
    block.append(
      row,
      el("p", "inbox-hint", "Or extend the schema (internal/domain) so the fields exist, and have the proposal sent again using them."),
    );
  }
  return block;
}

function proposalCard(item, compact) {
  const d = info.get(item.file);
  const status = statusOf(item);
  const card = el("article", `inbox-card is-${d.action}${compact ? " is-compact" : ""}`);
  card.id = `inbox-card-${item.file}`;

  const head = el("header", "inbox-card-head");
  const title = el("h3", "inbox-card-title", item.ok ? item.proposal.label : item.file);
  const chips = el("div", "inbox-card-chips");
  chips.append(el("span", `inbox-chip is-${d.action}`, ACTION_TEXT[d.action]));
  head.append(title, chips);
  card.append(head);

  const meta = el("p", "inbox-card-meta");
  meta.append(
    el("span", "", item.ok ? `Received ${item.proposal.inbox.received}` : ""),
    el("span", "", item.ok ? item.proposal.inbox.from : ""),
    el("span", "inbox-mono", item.file),
  );
  card.append(meta);

  if (!item.ok) {
    const ul = el("ul", "inbox-lines is-error");
    for (const e of item.errors ?? []) ul.append(el("li", "", e));
    card.append(ul);
    return card;
  }
  const p = item.proposal;

  if (status === "accepted") {
    const x = p.inbox.excludedRecords?.length ? ` (left out: ${p.inbox.excludedRecords.join(", ")})` : "";
    card.append(el("p", "inbox-decided is-accepted", `Accepted ${(p.inbox.decidedAt ?? "").slice(0, 10)}${p.inbox.acceptedAs ? ` as source ${p.inbox.acceptedAs}` : ""}${x}`));
  }
  if (status === "rejected") {
    card.append(el("p", "inbox-decided is-rejected", `Rejected ${(p.inbox.decidedAt ?? "").slice(0, 10)}${p.inbox.reason ? `: ${p.inbox.reason}` : ""}`));
  }

  // How it relates to the others: the reason the tab recommends what it does.
  const rel = el("ul", "inbox-relations");
  for (const by of d.replacedBy) {
    const extra = by.whole ? "replaces all of it" : `replaces ${by.keys.map((k) => k.split("/")[1]).join(", ")}`;
    rel.append(relationLine("Replaced by", by.file, by.quote, extra));
  }
  for (const a of d.after) rel.append(relationLine("Accept after", a.file, a.quote));
  for (const r of d.related) rel.append(relationLine("Overlaps with", r.file, r.quote));
  if (rel.childElementCount && isWaiting(item)) card.append(rel);

  if (compact) {
    const det = el("details", "inbox-more");
    det.append(el("summary", "", isHints(item) ? `Show ${plural(p.hints?.length ?? 0, "hint")} and notes` : `Show ${plural(p.records.length, "record")} and notes`));
    det.append(...recordsAndNotes(item, false));
    card.append(det);
  } else {
    if (p.inbox.questions.length || p.inbox.schemaGaps.length) {
      const qs = el("section", "inbox-questions");
      qs.append(el("h4", "inbox-section-title", "Answer before accepting"));
      for (const q of p.inbox.questions) qs.append(questionBlock(item, "question", q));
      for (const g of p.inbox.schemaGaps) qs.append(questionBlock(item, "gap", g));
      qs.append(
        el(
          "p",
          "inbox-hint",
          "Answers are saved to the proposal. If an answer means a record should not go in, untick it below; if a value should change, accept and then fix it in the Edit tab.",
        ),
      );
      card.append(qs);
    }
    card.append(...recordsAndNotes(item, isWaiting(item) && p.records.length > 1));
  }

  if (errors.has(item.file)) card.append(errorBox(errors.get(item.file)));
  if (isWaiting(item)) card.append(actions(item, d));
  return card;
}

function hintsSection(item) {
  const sec = el("section", "inbox-records");
  const list = item.proposal.hints ?? [];
  sec.append(el("h4", "inbox-section-title", `Hints (${list.length}): letter-only material, never on a CV`));
  for (const h of list) {
    const card = el("article", "inbox-record");
    const head = el("header", "inbox-record-head");
    head.append(el("span", "inbox-record-title inbox-mono", `${h.file} › ${h.key}`), el("span", `inbox-chip is-${h.confidence === "confirmed" ? "done" : "wait"}`, h.confidence));
    card.append(head);
    const dl = el("dl", "inbox-fields");
    const row = (name, value) => {
      if (!value || (Array.isArray(value) && !value.length)) return;
      dl.append(el("dt", "", name), el("dd", "", Array.isArray(value) ? value.join(" · ") : value));
    };
    row("Fact", h.fact);
    row("Can say", h.canSay);
    row("Must not say", h.mustNotSay);
    row("Must not imply", h.mustNotImply);
    row("Fits when", h.fitsWhen);
    row("Evidence", h.evidence);
    row("Why not on the CV", h.whyNotOnCv);
    card.append(dl);
    sec.append(card);
  }
  return sec;
}

function recordsAndNotes(item, selectable) {
  const p = item.proposal;
  const out = [];
  if (isHints(item)) {
    out.push(hintsSection(item));
    return out.concat(notesAndAnswers(p));
  }
  const recs = el("section", "inbox-records");
  const off = excluded.get(item.file)?.size ?? 0;
  recs.append(
    el(
      "h4",
      "inbox-section-title",
      selectable && off ? `Records (${p.records.length - off} of ${p.records.length} will go in)` : `Records (${p.records.length})`,
    ),
  );
  for (const r of p.records) recs.append(recordCard(item, r, selectable));
  out.push(recs);
  return out.concat(notesAndAnswers(p));
}

function notesAndAnswers(p) {
  const out = [];
  if (p.notes) {
    const det = el("details", "inbox-more");
    det.append(el("summary", "", "Notes from the proposer"), el("p", "inbox-notes", p.notes));
    out.push(det);
  }
  if (p.inbox.answered?.length) {
    const det = el("details", "inbox-more");
    det.append(el("summary", "", `Already answered (${p.inbox.answered.length})`));
    const ul = el("ul", "inbox-lines");
    for (const a of p.inbox.answered) ul.append(el("li", "", a));
    det.append(ul);
    out.push(det);
  }
  return out;
}

function actions(item, d) {
  const bar = el("div", "inbox-actions");
  if (rejecting === item.file) {
    const input = el("input", "input inbox-reason");
    input.type = "text";
    input.setAttribute("aria-label", "Reason for rejecting (optional)");
    input.placeholder = "Reason (optional)";
    input.value = d.full ? replacedReason(d) : "";
    const confirm = el("button", "btn", "Confirm reject");
    const cancel = el("button", "btn btn-ghost", "Cancel");
    confirm.onclick = () => reject(item, input.value);
    cancel.onclick = () => ((rejecting = null), renderDetail());
    input.onkeydown = (event) => {
      if (event.key === "Enter") confirm.onclick();
      if (event.key === "Escape") cancel.onclick();
    };
    bar.append(input, confirm, cancel);
    queueMicrotask(() => input.focus());
    return bar;
  }

  const why = blockerText(item, d);
  if (why) bar.append(el("span", "inbox-blocker", why));
  bar.append(el("span", "grow"));

  const rejectBtn = el("button", `btn${d.action === "reject" ? " btn-primary" : ""}`, "Reject…");
  rejectBtn.onclick = () => ((rejecting = item.file), renderDetail());
  bar.append(rejectBtn);

  if (d.action !== "reject") {
    const total = item.proposal.records.length;
    const off = excluded.get(item.file)?.size ?? 0;
    const label = busy ? "Accepting…" : isHints(item) ? "Accept hints" : off ? `Accept ${total - off} of ${total} records` : "Accept";
    const acceptBtn = el("button", `btn${d.action === "accept" ? " btn-primary" : ""}`, label);
    const blocked = Boolean(item.blocker) || busy || (!isHints(item) && off >= total) || d.waitsFor.length > 0;
    if (blocked) {
      acceptBtn.setAttribute("aria-disabled", "true");
      acceptBtn.classList.add("is-disabled");
    }
    acceptBtn.onclick = () => {
      if (!blocked) accept(item);
    };
    bar.append(acceptBtn);
  }
  return bar;
}

function blockerText(item, d) {
  const inbox = item.proposal.inbox;
  const parts = [];
  if (inbox.questions.length) parts.push(plural(inbox.questions.length, "question"));
  if (inbox.schemaGaps.length) parts.push(plural(inbox.schemaGaps.length, "schema gap"));
  if (parts.length) return `Answer ${parts.join(" and ")} first.`;
  if (d.waitsFor.length) return `Accept ${d.waitsFor.map((w) => `“${labelOf(w.file)}”`).join(", ")} first: this one builds on it.`;
  if (d.full) return "A newer proposal replaces this one.";
  const total = item.proposal.records.length;
  if (!isHints(item) && (excluded.get(item.file)?.size ?? 0) >= total) return "Every record is unticked: reject instead.";
  return item.blocker ? `Not yet: ${item.blocker}.` : "";
}

function replacedReason(d) {
  const ids = [...new Set(d.replacedBy.map((b) => byFile(b.file)?.proposal?.id ?? b.file))];
  return `Replaced by ${ids.join(", ")}`;
}

/** Proposals to decide in the order to decide them: what others wait on comes first. */
const ORDER = { accept: 0, answer: 1, fix: 2, wait: 3, reject: 4, done: 5 };
function inOrder(members) {
  return [...members].sort((a, b) => ORDER[info.get(a.file).action] - ORDER[info.get(b.file).action]);
}

function planBox(topic) {
  const steps = [];
  for (const m of inOrder(topic.members)) {
    const d = info.get(m.file);
    const name = m.ok ? m.proposal.id : m.file;
    if (d.action === "answer") {
      const inbox = m.proposal.inbox;
      const n = inbox.questions.length + inbox.schemaGaps.length;
      steps.push(["answer", `Answer ${plural(n, "open point")} in “${name}”, then accept it.`, m.file]);
    } else if (d.action === "wait") {
      steps.push(["wait", `Accept “${name}” after ${d.waitsFor.map((w) => `“${byFile(w.file).proposal.id}”`).join(", ")}.`, m.file]);
    } else if (d.action === "accept") {
      const off = excluded.get(m.file)?.size ?? 0;
      steps.push(["accept", off ? `Accept “${name}” (${off} replaced record${off === 1 ? "" : "s"} left out).` : `Accept “${name}”.`, m.file]);
    } else if (d.action === "fix") {
      steps.push(["fix", `Fix or delete the broken file ${m.file}.`, m.file]);
    }
  }
  const replaced = topic.members.filter((m) => info.get(m.file).action === "reject");
  if (replaced.length) steps.push(["reject", `Reject ${plural(replaced.length, "replaced proposal")}.`, null]);

  const box = el("section", "inbox-plan");
  if (!steps.length) {
    box.append(el("p", "inbox-plan-done", "Everything in this topic is decided."));
    return box;
  }
  box.append(el("h3", "inbox-section-title", "What to do here"));
  const ol = el("ol", "inbox-steps");
  for (const [kind, text, file] of steps) {
    const li = el("li", `is-${kind}`);
    if (file) {
      const a = el("a", "inbox-link", text);
      a.href = `#inbox-card-${file}`;
      a.onclick = (event) => {
        event.preventDefault();
        document.getElementById(`inbox-card-${file}`)?.scrollIntoView({ block: "start", behavior: "smooth" });
      };
      li.append(a);
    } else {
      li.append(document.createTextNode(text + " "));
      const btn = el("button", "btn btn-quiet", `Reject ${replaced.length} now`);
      btn.onclick = () => rejectMany(replaced);
      li.append(btn);
    }
    ol.append(li);
  }
  box.append(ol);
  return box;
}

function renderDetail() {
  const pane = $("#inbox-detail");
  const scroll = pane.scrollTop;
  pane.replaceChildren();
  const topic = topics.find((t) => t.id === activeTopic);
  if (!topic) {
    pane.append(el("p", "inbox-empty", items.length ? "Choose a topic on the left." : "Nothing to review."));
    return;
  }
  if (topic.voice) {
    pane.setAttribute("aria-labelledby", "inbox-detail-title");
    pane.append(
      voiceDraftsPane((message) => {
        say(message);
        render();
      }),
    );
    return;
  }
  const inner = el("div", "work-inner");
  const heading = el("h2", "inbox-title", topic.title);
  heading.id = "inbox-detail-title";
  pane.setAttribute("aria-labelledby", heading.id);
  inner.append(heading);
  if (topic.keys.length) inner.append(el("p", "inbox-topic-keys inbox-mono", topic.keys.join(" · ")));
  inner.append(planBox(topic));

  const groups = [
    ["Proposals to decide", inOrder(topic.members).filter((m) => isWaiting(m) && !["reject"].includes(info.get(m.file).action)), false],
    ["Replaced by a newer proposal", topic.members.filter((m) => info.get(m.file).action === "reject"), true],
    ["Already decided", topic.members.filter((m) => !isWaiting(m)), true],
  ];
  for (const [label, members, compact] of groups) {
    if (!members.length) continue;
    const sec = el("section", "inbox-group");
    sec.append(el("h3", "inbox-group-title", `${label} (${members.length})`));
    for (const m of members) sec.append(proposalCard(m, compact));
    inner.append(sec);
  }
  pane.append(inner);
  pane.scrollTop = scroll;
}

function render() {
  derive();
  updateBadge();
  renderRail();
  renderDetail();
}

/* --------------------------------------------------------------- actions -- */

function openTopic(id) {
  activeTopic = id;
  rejecting = null;
  confirmBulk = false;
  renderRail();
  renderDetail();
  $("#inbox-detail").scrollTop = 0;
}

function staleOr(error) {
  if (error.status === 409 && error.details?.stale) {
    return Object.assign(new Error("This proposal changed on disk since it was shown. It has been reloaded; check it again."), {});
  }
  return error;
}

async function answer(item, kind, text, value) {
  if (busy) return;
  if (kind === "question" && !value.trim()) {
    toast("Write an answer first.");
    return;
  }
  busy = true;
  errors.delete(item.file);
  try {
    await call(`/api/inbox/${encodeURIComponent(item.file)}/answer`, "POST", {
      mtimeMs: item.mtimeMs,
      kind,
      expected: text,
      text: value,
    });
    drafts.get(item.file)?.delete(`${kind}:${text}`);
    toast(kind === "question" ? "Answer saved" : "Gap settled");
    say(kind === "question" ? "Answer saved" : "Gap settled");
  } catch (error) {
    errors.set(item.file, staleOr(error));
  }
  busy = false;
  await reload();
}

async function accept(item) {
  if (busy) return;
  busy = true;
  errors.delete(item.file);
  renderDetail();
  try {
    const result = await call(`/api/inbox/${encodeURIComponent(item.file)}/accept`, "POST", {
      mtimeMs: item.mtimeMs,
      exclude: [...(excluded.get(item.file) ?? [])],
    });
    const what = result.kind === "hints" ? "Accepted: its hints can be cited now" : `Accepted as source ${result.acceptedAs}`;
    const message = result.newQuestions > 0 ? `${what}. ${result.newQuestions} new question(s) in Reconcile.` : what;
    toast(message);
    say(message);
    dispatchEvent(new CustomEvent("cv:reload"));
  } catch (error) {
    errors.set(item.file, staleOr(error));
  }
  busy = false;
  await reload();
}

async function reject(item, reason) {
  if (busy) return;
  busy = true;
  errors.delete(item.file);
  try {
    await call(`/api/inbox/${encodeURIComponent(item.file)}/reject`, "POST", { mtimeMs: item.mtimeMs, reason });
    toast("Rejected");
    say("Rejected");
  } catch (error) {
    errors.set(item.file, staleOr(error));
  }
  busy = false;
  rejecting = null;
  await reload();
}

async function rejectMany(list) {
  if (busy) return;
  busy = true;
  confirmBulk = false;
  let done = 0;
  for (const item of list) {
    try {
      await call(`/api/inbox/${encodeURIComponent(item.file)}/reject`, "POST", {
        mtimeMs: item.mtimeMs,
        reason: replacedReason(info.get(item.file)),
      });
      done += 1;
    } catch (error) {
      errors.set(item.file, staleOr(error));
    }
  }
  busy = false;
  const message = done === list.length ? `Rejected ${plural(done, "replaced proposal")}` : `Rejected ${done} of ${list.length}; see the errors`;
  toast(message);
  say(message);
  await reload();
}

/* --------------------------------------------------------------- loading -- */

export async function loadInbox() {
  [items] = await Promise.all([call("/api/inbox"), loadVoiceDrafts()]);
  render();
}

/** Reload after an action; if that fails too, still redraw so the action's error shows. */
async function reload() {
  try {
    await loadInbox();
  } catch (error) {
    render();
    toast(error.message);
  }
}

function panelActive() {
  return $("#panel-inbox")?.classList.contains("is-active");
}

export function initInbox() {
  document.addEventListener("keydown", (event) => {
    if (!panelActive()) return;
    if (typing(event)) return;
    if (event.key === "j" || event.key === "k") {
      const i = topics.findIndex((t) => t.id === activeTopic);
      const next = topics[event.key === "j" ? i + 1 : Math.max(0, i - 1)];
      if (next) {
        event.preventDefault();
        openTopic(next.id);
        document.getElementById(`inbox-opt-${next.id}`)?.focus();
      }
    }
  });
  // Diffs read the databank; redraw them once a rebuild lands.
  addEventListener("cv:loaded", () => {
    if (items.length) renderDetail();
  });
  addEventListener("halcyon:reload", () => reload());
  loadInbox().catch((error) => toast(`Inbox: ${error.message}`));
}
