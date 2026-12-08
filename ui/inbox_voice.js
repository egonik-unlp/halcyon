/**
 * Inbox › Voice drafts (spec voice-guide): what a voice compile left for review. Draft observations
 * become part of the voice page only when accepted; a rule proposed from recurring feedback enters the
 * rules only when the owner accepts it, in their own wording if they rewrite it here.
 */

import { el, state, toast } from "./app.js";

let drafts = { observations: [], rules: [], cites: {}, runs: {} };
let busy = false;

export async function loadVoiceDrafts() {
  const res = await fetch("/api/inbox/voice");
  if (!res.ok) throw new Error(`voice drafts: ${res.status}`);
  drafts = await res.json();
}

export function voiceDraftCount() {
  return drafts.observations.length + drafts.rules.length;
}

export function voiceDraftCounts() {
  return { observations: drafts.observations.length, rules: drafts.rules.length };
}

async function decide(path, body, message, onChange) {
  if (busy) return;
  busy = true;
  try {
    const res = await fetch(path, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(body),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error ?? `${res.status}`);
    drafts = data;
    dispatchEvent(new CustomEvent("voice:changed"));
    toast(message);
    onChange(message);
  } catch (error) {
    toast(error.message);
  }
  busy = false;
}

/** Where a draft came from: the batch run, its model and prompt version (spec batch-jobs). */
function provenance(runId) {
  if (!runId) return null;
  const run = drafts.runs?.[runId];
  const text = run
    ? `Drafted by run ${run.id} (${run.job}) · ${run.model || "no model"} · prompt ${run.promptVersion || "none"} · ${run.startedAt.slice(0, 10)}`
    : `Drafted by run ${runId}`;
  const p = el("p", "inbox-card-meta", text);
  p.title = `halcyon batch show ${runId}`;
  return p;
}

/** The rule-language choices: every language, or one of the store's. */
function languageOptions() {
  const langs = state?.languages ?? [];
  return [["", "All languages"], ...langs.map((code) => [code, state.languageNames?.[code] ?? code])];
}

function langAttr(node, lang) {
  if (/^[a-z]{2}$/.test(lang ?? "")) node.lang = lang;
  return node;
}

/** The detail pane for the voice topic; onChange(message) redraws the Inbox after a decision. */
export function voiceDraftsPane(onChange) {
  const inner = el("div", "work-inner");
  const heading = el("h2", "inbox-title", "Voice drafts");
  heading.id = "inbox-detail-title";
  inner.append(
    heading,
    el("p", "inbox-hint", "What a voice compile proposed. Nothing here changes your voice page until you accept it."),
  );

  if (!voiceDraftCount()) {
    inner.append(el("p", "inbox-plan-done", "Nothing from the voice compile waits for review."));
    return inner;
  }

  if (drafts.rules.length) {
    const sec = el("section", "inbox-group");
    sec.append(el("h3", "inbox-group-title", `Proposed rules (${drafts.rules.length})`));
    for (const r of drafts.rules) sec.append(ruleCard(r, onChange));
    inner.append(sec);
  }
  if (drafts.observations.length) {
    const sec = el("section", "inbox-group");
    sec.append(el("h3", "inbox-group-title", `Draft observations (${drafts.observations.length})`));
    for (const o of drafts.observations) sec.append(observationCard(o, onChange));
    inner.append(sec);
  }
  return inner;
}

function ruleCard(rule, onChange) {
  const card = el("article", "inbox-card is-accept");
  const form = el("form", "voice-form");
  form.noValidate = true;
  const id = `vdr-${rule.id}`;

  const textLabel = el("label", "field-label", "Rule (edit before accepting if you want other words)");
  const text = el("textarea", "input");
  text.id = `${id}-text`;
  textLabel.htmlFor = text.id;
  text.rows = 3;
  text.value = rule.text;

  const sectionLabel = el("label", "field-label", "Section");
  const section = el("input", "input");
  section.id = `${id}-section`;
  sectionLabel.htmlFor = section.id;

  const langLabel = el("label", "field-label", "Language");
  const lang = el("select", "input");
  lang.id = `${id}-lang`;
  langLabel.htmlFor = lang.id;
  for (const [value, label] of languageOptions()) {
    const o = el("option", "", label);
    o.value = value;
    lang.append(o);
  }

  const row = el("div", "voice-form-row");
  const a = el("div");
  a.append(sectionLabel, section);
  const b = el("div");
  b.append(langLabel, lang);
  row.append(a, b);

  const why = rule.rationale ? el("p", "inbox-notes", rule.rationale) : null;
  const cites = rule.cites?.length ? el("p", "inbox-card-meta", `From feedback ${rule.cites.join(", ")}`) : null;

  const accept = el("button", "btn btn-primary", "Accept rule");
  accept.type = "submit";
  const reject = el("button", "btn", "Reject");
  reject.type = "button";
  reject.onclick = () => decide(`/api/inbox/voice/rules/${rule.id}`, { action: "reject" }, "Rule proposal rejected", onChange);
  form.onsubmit = (event) => {
    event.preventDefault();
    if (!text.value.trim()) {
      toast("Write the rule first.");
      text.focus();
      return;
    }
    decide(
      `/api/inbox/voice/rules/${rule.id}`,
      { action: "accept", text: text.value, section: section.value, lang: lang.value },
      "Rule added to your voice page",
      onChange,
    );
  };
  const actions = el("div", "inbox-actions");
  actions.append(el("span", "grow"), reject, accept);

  form.append(textLabel, text, row, actions);
  card.append(...[why, cites, provenance(rule.runId)].filter(Boolean), form);
  return card;
}

function observationCard(o, onChange) {
  const card = langAttr(el("article", "inbox-card is-accept"), o.lang);
  card.append(el("p", "voice-text", o.text));
  if (o.cites?.length) {
    const c = el("p", "inbox-card-meta");
    c.append(document.createTextNode("cites: "));
    o.cites.forEach((id, i) => {
      const info = drafts.cites[id];
      const chip = el("span", "voice-cite", info?.label || id);
      chip.title = info ? `${id} · ${info.kind} · ${info.authorship}` : id;
      if (i) c.append(document.createTextNode(", "));
      c.append(chip);
    });
    card.append(c);
  }
  const from = provenance(o.runId);
  if (from) card.append(from);
  const actions = el("div", "inbox-actions");
  const reject = el("button", "btn", "Drop");
  reject.onclick = () => decide(`/api/inbox/voice/observations/${o.id}`, { action: "reject" }, "Observation dropped", onChange);
  const accept = el("button", "btn btn-primary", "Accept");
  accept.onclick = () => decide(`/api/inbox/voice/observations/${o.id}`, { action: "accept" }, "Observation added", onChange);
  actions.append(el("span", "grow"), reject, accept);
  card.append(actions);
  return card;
}
