/**
 * Edit › Voice (spec voice-guide, ui-ux.md "Edit › Voz").
 *
 * Three blocks with distinct owners:
 *   Rules         the owner's, and edited only here (nothing else changes them);
 *   Observations  compiled from the owner's own writing, read-only, each with the samples it cites;
 *   Feedback      the owner's explicit comments on drafts, read-only.
 * What a compile proposes (draft observations, rules from recurring feedback) waits in the Inbox.
 */

import { api, el, state, toast } from "./app.js";
import { icon } from "./icons.js";

let voice = null;
let editing = null; // rule id being edited, or "new"
let armed = null; // rule id whose delete waits for a second press

const container = el("section", "block voice-page");
container.id = "page:voice";
container.setAttribute("aria-labelledby", "voice-title");

/** The block for the Edit sheet; it fills itself once /api/voice answers. */
export function voiceBlock() {
  draw();
  return container;
}

export async function loadVoice() {
  try {
    voice = await api("/api/voice");
  } catch (error) {
    toast(`Voice: ${error.message}`);
  }
  draw();
}

/** Text with `**bold**` spans, built as DOM nodes (never as HTML). */
function inline(tag, className, text) {
  const node = el(tag, className);
  String(text ?? "")
    .split(/(\*\*[^*]+\*\*)/)
    .forEach((part) => {
      if (/^\*\*[^*]+\*\*$/.test(part)) node.append(el("strong", "", part.slice(2, -2)));
      else if (part) node.append(document.createTextNode(part));
    });
  return node;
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

function draw() {
  const head = el("header", "block-head");
  const title = el("h2", "block-title", "Voice");
  title.id = "voice-title";
  head.append(title, el("code", "block-collection", "page voice"));
  container.replaceChildren(head);

  if (!voice) {
    container.append(el("p", "empty", "Loading the voice page…"));
    return;
  }

  const pending = voice.pending.observations + voice.pending.rules;
  if (pending) {
    const note = el("p", "voice-pending");
    note.append(
      document.createTextNode(
        `${voice.pending.observations} draft observation(s) and ${voice.pending.rules} proposed rule(s) wait for review. `,
      ),
    );
    const go = el("button", "linkish", "Open the Inbox");
    go.type = "button";
    go.onclick = () => document.querySelector('[data-tab="inbox"]')?.click();
    note.append(go);
    container.append(note);
  }

  const cols = el("div", "voice-cols");
  cols.append(rulesColumn(), observationsColumn(), feedbackColumn());
  container.append(cols);
}

/* ----------------------------------------------------------------- rules -- */

function rulesColumn() {
  const col = el("section", "voice-col");
  col.append(el("h3", "voice-col-title", "Rules (yours)"));
  col.append(el("p", "hint", "What every draft must follow. Only you change these."));

  const list = el("ul", "voice-list");
  let lastSection;
  for (const rule of voice.rules) {
    if (rule.section && rule.section !== lastSection) {
      lastSection = rule.section;
      list.append(el("li", "voice-section", rule.section));
    }
    list.append(editing === rule.id ? ruleForm(rule) : ruleItem(rule));
  }
  if (!voice.rules.length && editing !== "new") list.append(el("li", "empty", "No rules yet."));
  col.append(list);

  if (editing === "new") {
    col.append(ruleForm({ text: "", section: lastSection ?? "", lang: "" }));
  } else {
    const add = el("button", "btn btn-quiet", "+ rule");
    add.type = "button";
    add.onclick = () => {
      editing = "new";
      draw();
      container.querySelector(".voice-form textarea")?.focus();
    };
    col.append(add);
  }
  return col;
}

function ruleItem(rule) {
  const li = langAttr(el("li", "voice-rule"), rule.lang);
  li.append(inline("span", "voice-text", rule.text));
  if (rule.lang) li.append(el("span", "voice-tag", rule.lang.toUpperCase()));

  const edit = el("button", "btn btn-quiet btn-icon voice-act");
  edit.append(icon("edit"));
  edit.type = "button";
  edit.setAttribute("aria-label", `Edit rule: ${rule.text}`);
  edit.title = "Edit";
  edit.onclick = () => {
    editing = rule.id;
    armed = null;
    draw();
    container.querySelector(".voice-form textarea")?.focus();
  };

  const del = el("button", `btn btn-quiet btn-icon voice-act${armed === rule.id ? " is-armed" : ""}`);
  del.append(armed === rule.id ? "Delete?" : icon("x"));
  del.type = "button";
  del.setAttribute("aria-label", armed === rule.id ? `Confirm deleting rule: ${rule.text}` : `Delete rule: ${rule.text}`);
  del.title = armed === rule.id ? "Press again to delete" : "Delete";
  del.onclick = async () => {
    if (armed !== rule.id) {
      armed = rule.id;
      draw();
      container.querySelector(".voice-act.is-armed")?.focus();
      return;
    }
    armed = null;
    await save(`/api/voice/rules/${rule.id}`, "DELETE", undefined, "Rule deleted");
  };
  li.append(edit, del);
  return li;
}

function ruleForm(rule) {
  const form = el("form", "voice-form");
  form.noValidate = true; // the error below is announced; the browser's bubble is not
  const id = rule.id ?? "new";

  const textLabel = el("label", "field-label", "Rule");
  const text = el("textarea", "input");
  text.id = `voice-rule-${id}`;
  textLabel.htmlFor = text.id;
  text.rows = 3;
  text.required = true;
  text.value = rule.text;

  const sectionLabel = el("label", "field-label", "Section");
  const section = el("input", "input");
  section.id = `voice-section-${id}`;
  sectionLabel.htmlFor = section.id;
  section.value = rule.section ?? "";

  const langLabel = el("label", "field-label", "Language");
  const lang = el("select", "input");
  lang.id = `voice-lang-${id}`;
  langLabel.htmlFor = lang.id;
  for (const [value, label] of languageOptions()) {
    const o = el("option", "", label);
    o.value = value;
    o.selected = (rule.lang ?? "") === value;
    lang.append(o);
  }

  const err = el("p", "voice-error");
  err.id = `voice-err-${id}`;
  err.setAttribute("role", "alert");
  text.setAttribute("aria-describedby", err.id);

  const ok = el("button", "btn btn-primary", rule.id ? "Save" : "Add rule");
  ok.type = "submit";
  const cancel = el("button", "btn btn-quiet", "Cancel");
  cancel.type = "button";
  cancel.onclick = () => {
    editing = null;
    draw();
  };
  form.onkeydown = (event) => {
    if (event.key === "Escape") cancel.onclick();
  };
  form.onsubmit = async (event) => {
    event.preventDefault();
    if (!text.value.trim()) {
      err.textContent = "Write the rule first.";
      text.setAttribute("aria-invalid", "true");
      text.focus();
      return;
    }
    const payload = { text: text.value, section: section.value, lang: lang.value };
    const done = rule.id
      ? await save(`/api/voice/rules/${rule.id}`, "PUT", payload, "Rule saved")
      : await save("/api/voice/rules", "POST", payload, "Rule added");
    if (!done) err.textContent = "Not saved; see the message above.";
  };

  const row = el("div", "voice-form-row");
  row.append(el("div", "", ""), el("div", ""));
  row.firstChild.append(sectionLabel, section);
  row.lastChild.append(langLabel, lang);
  const actions = el("div", "voice-form-actions");
  actions.append(ok, cancel);
  form.append(textLabel, text, err, row, actions);
  return el("li", "voice-rule is-editing").appendChild(form).parentNode;
}

async function save(path, method, body, message) {
  try {
    voice = await api(path, method, body);
    editing = null;
    draw();
    toast(message);
    return true;
  } catch (error) {
    toast(error.message);
    return false;
  }
}

/* ---------------------------------------------------------- observations -- */

function observationsColumn() {
  const col = el("section", "voice-col");
  col.append(el("h3", "voice-col-title", "Observations"));
  col.append(el("p", "hint", "Compiled from your own writing only. Read-only."));
  const list = el("ul", "voice-list");
  for (const o of voice.observations) {
    const li = langAttr(el("li", "voice-obs"), o.lang);
    li.append(inline("span", "voice-text", o.text));
    if (o.cites?.length) {
      const cites = el("span", "voice-cites");
      cites.append(document.createTextNode("cites: "));
      o.cites.forEach((id, i) => {
        const c = voice.cites[id];
        const chip = el("span", "voice-cite", c?.label || id);
        chip.title = c ? `${id} · ${c.kind} · ${c.authorship}` : id;
        if (i) cites.append(document.createTextNode(", "));
        cites.append(chip);
      });
      li.append(cites);
    }
    list.append(li);
  }
  if (!voice.observations.length) {
    list.append(el("li", "empty", "No observations yet. A voice compile proposes them, and they show here once accepted."));
  }
  col.append(list);
  return col;
}

/* -------------------------------------------------------------- feedback -- */

function feedbackColumn() {
  const col = el("section", "voice-col");
  col.append(el("h3", "voice-col-title", "Feedback"));
  col.append(el("p", "hint", "Your explicit comments on drafts. Recorded only when you say so."));
  const list = el("ul", "voice-list");
  for (const f of [...voice.feedback].reverse()) {
    const li = langAttr(el("li", "voice-fb"), f.lang);
    const meta = el("span", "voice-meta", `${(f.createdAt ?? "").slice(0, 10)}${f.application ? ` · ${f.application}` : ""}`);
    const comment = el("q", "voice-text", f.comment);
    li.append(meta, comment);
    const details = el("details", "voice-draft");
    details.append(el("summary", "", "draft and edit"));
    details.append(el("p", "voice-was", f.draft));
    if (f.edited) details.append(el("p", "voice-now", f.edited));
    li.append(details);
    list.append(li);
  }
  if (!voice.feedback.length) list.append(el("li", "empty", "No feedback recorded yet."));
  col.append(list);
  return col;
}
