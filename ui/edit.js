/**
 * Edit mode: the whole CV, field by field.
 *
 * Every control is built from `state.spec` — the field descriptors derived from
 * src/schema.ts — so there are no hand-written forms to keep in sync. Editing a
 * field writes a `__custom__` decision at its path, which is the same mechanism
 * the Reconcile tab uses; an edit and a resolved conflict are the same kind of
 * thing, and both can be reverted back to the source value.
 *
 * Saving deliberately does NOT re-render the sheet. A full redraw on every blur
 * would take the caret with it, so a save patches only the row's own status and
 * lets the Preview tab catch up.
 */

import { api, currentView, el, setState, state, t, toast, viewStructure } from "./app.js";
import { loadVoice, voiceBlock } from "./voice.js";
import { icon } from "./icons.js";

let filter = "";
/** Records opened in the sheet, as "collection/key". */
const opened = new Set();

/* ------------------------------------------------------------------ model -- */

/**
 * The document the editor works on: everything, private records included.
 * `state.cv` is the public export and is what Preview renders; editing that
 * would hide the DNI, address and phone records behind a privacy filter meant
 * for the website, not for you.
 */
const doc = () => state.full ?? state.cv;

/** Records of one collection, in export order, as {key, data}. */
function recordsOf(name) {
  const spec = state.spec[name];
  if (!spec) return [];
  if (spec.singleton) return [{ key: "main", data: doc()[name] ?? {} }];
  return (doc()[name] ?? []).map((data) => ({ key: data.key, data }));
}

/** "certifications" -> "Certifications", "summary" -> "Summary". */
function humanize(name) {
  return name.replace(/([a-z])([A-Z])/g, "$1 $2").replace(/^./, (c) => c.toUpperCase());
}

/** A synthetic band for blocks that no section owns. */
const band = (label) => ({ key: `__${label}`, label });

/**
 * The blocks of the sheet, in document order: masthead, then the CV's own
 * sections, then the structure records that describe those sections.
 *
 * A section holding more than one collection yields one block each, titled by
 * collection — otherwise `Education` would appear twice with no way to tell
 * degrees from theses.
 */
function outline() {
  const structure = viewStructure();
  const groups = new Map(structure.groups.map((g) => [g.key, g]));
  const blocks = [];
  const seen = new Set();

  const add = (collection, id, title, group, section, shown) => {
    if (!state.spec[collection] || seen.has(collection)) return;
    seen.add(collection);
    blocks.push({ id, collection, title, group, section, shown });
  };

  const MASTHEAD = { profile: "Identity", contact: "Contact", links: "Links" };
  for (const [name, title] of Object.entries(MASTHEAD)) {
    add(name, `masthead:${name}`, title, band("Header"), null, true);
  }

  // What this view shows, in its own order.
  const push = (section) => {
    const many = section.contains.filter((n) => state.spec[n]).length > 1;
    for (const name of section.contains) {
      add(
        name,
        `${section.key}:${name}`,
        many ? humanize(name) : t(section.label),
        section.group ? groups.get(section.group) : null,
        section,
        true,
      );
    }
  };
  const visible = structure.sections.filter((s) => s.visibility === "public");
  for (const s of visible.filter((x) => !x.group)) push(s);
  for (const g of [...groups.values()].sort((a, b) => a.order - b.order)) {
    for (const s of visible.filter((x) => x.group === g.key)) push(s);
  }

  // Everything else in the databank, off by default but one switch away.
  // Styling belongs to a view, not to a CV's contents — it has its own tab, and
  // is listed here only so every record in the databank stays reachable.
  const STRUCTURAL = ["views", "sections", "groups", "styles"];
  for (const name of Object.keys(state.spec)) {
    if (STRUCTURAL.includes(name)) continue;
    add(name, `off:${name}`, humanize(name), band("Not on this CV"), null, false);
  }

  for (const name of STRUCTURAL) {
    add(name, `structure:${name}`, humanize(name), band("Views & structure"), null, true);
  }
  return blocks;
}

export function titleOf(collection, data) {
  const spec = state.spec[collection];
  const raw = spec?.titleField ? data[spec.titleField] : null;
  const text = raw && typeof raw === "object" ? t(raw) : raw;
  return text || data.key || "—";
}

export function subtitleOf(data) {
  const bits = [];
  if (data.period?.start) {
    bits.push(`${data.period.start} → ${data.period.ongoing ? "present" : data.period.end ?? "—"}`);
  } else if (data.year) bits.push(String(data.year));
  if (data.institution) bits.push(data.institution);
  else if (data.venue) bits.push(data.venue);
  else if (data.organization) bits.push(data.organization);
  return bits.join(" · ");
}

function matchesFilter(collection, key, data) {
  if (!filter) return true;
  const hay = `${collection} ${key} ${JSON.stringify(data)}`.toLowerCase();
  return hay.includes(filter.toLowerCase());
}

/* ------------------------------------------------------ shown in this CV -- */

/**
 * Nothing here deletes anything.
 *
 * Whether a record is on a CV is a property of the *view*, not of the record:
 * the databank keeps every record, and each view decides what it shows. Hiding
 * a record adds its key to the section's `exclude`; hiding a whole category
 * takes the section out of the view. Both are reversible, and neither touches
 * another view.
 */

/** Public sections of the current view that draw on this collection. */
function sectionsShowing(collection) {
  return viewStructure().sections.filter(
    (s) => s.visibility === "public" && s.contains.includes(collection),
  );
}

/** Any section of the view that mentions it, hidden ones included. */
function sectionsFor(collection) {
  return viewStructure().sections.filter((s) => s.contains.includes(collection));
}

function isCategoryShown(collection) {
  return sectionsShowing(collection).length > 0;
}

function isRecordShown(collection, key) {
  const sections = sectionsShowing(collection);
  if (!sections.length) return false;
  return sections.some((s) =>
    s.include?.length ? s.include.includes(key) : !(s.exclude ?? []).includes(key),
  );
}

async function setRecordShown(collection, key, shown) {
  let latest = null;
  for (const section of sectionsShowing(collection)) {
    // A section that names its records explicitly is edited through `include`;
    // otherwise it takes everything, and `exclude` is what carves records out.
    const path = section.include?.length
      ? `sections/${section.key}/include`
      : `sections/${section.key}/exclude`;
    const current = (section.include?.length ? section.include : section.exclude) ?? [];
    const next = section.include?.length
      ? shown
        ? [...new Set([...current, key])]
        : current.filter((k) => k !== key)
      : shown
        ? current.filter((k) => k !== key)
        : [...new Set([...current, key])];
    latest = await api("/api/field", "PUT", { path, value: next });
  }
  if (latest) setState(latest);
}

async function setCategoryShown(collection, shown) {
  const existing = sectionsFor(collection);
  let latest = null;

  if (existing.length) {
    for (const section of existing) {
      if (!shown && section.contains.length > 1) {
        // The section carries other collections too; drop just this one.
        latest = await api("/api/field", "PUT", {
          path: `sections/${section.key}/contains`,
          value: section.contains.filter((c) => c !== collection),
        });
      } else {
        latest = await api("/api/field", "PUT", {
          path: `sections/${section.key}/visibility`,
          value: shown ? "public" : "private",
        });
      }
    }
  } else if (shown) {
    // Nothing in this view covers it yet — give it a section of its own.
    const orders = viewStructure().sections.map((s) => s.order);
    const label = humanize(collection);
    latest = await api("/api/record", "POST", {
      collection: "sections",
      key: `${currentView}-${collection}`,
      fields: {
        view: currentView,
        ...Object.fromEntries((state.languages ?? []).map((code) => [`label.${code}`, label])),
        order: orders.length ? Math.max(...orders) + 1 : 1,
        contains: [collection],
        collapsed: false,
        visibility: "public",
      },
    });
  }
  if (latest) setState(latest);
}

/* ------------------------------------------------------------------- save -- */

async function saveField(path, value, row) {
  row?.classList.remove("is-error");
  row?.classList.add("is-saving");
  try {
    setState(await api("/api/field", "PUT", { path, value }));
    row?.classList.remove("is-saving");
    flash(row);
    patchRowMeta(path, row);
  } catch (error) {
    row?.classList.remove("is-saving");
    row?.classList.add("is-error");
    toast(error.message);
  }
}

async function revertField(path, row) {
  try {
    setState(await api("/api/decision", "DELETE", { path }));
    // The source value comes back, so this row does need redrawing.
    renderEdit();
    toast("Reverted to the source value");
  } catch (error) {
    toast(error.message);
  }
  void row;
}

function flash(row) {
  if (!row) return;
  row.classList.add("is-saved");
  clearTimeout(row._flash);
  row._flash = setTimeout(() => row.classList.remove("is-saved"), 1100);
}

/** Refresh only the provenance chip, so the caret stays where it is. */
function patchRowMeta(path, row) {
  if (!row) return;
  const holder = row.querySelector(".field-meta");
  if (holder) holder.replaceChildren(...provenanceNodes(path));
}

function provenanceNodes(path) {
  const from = state.provenance?.[path];
  const edited = from === "manual";
  const nodes = [];
  if (!from) return nodes;

  const chip = el("span", `prov${edited ? " is-edited" : ""}`, edited ? "edited" : from);
  nodes.push(chip);

  if (edited && state.decisions?.[path]) {
    const revert = el("button", "linkish", "revert");
    revert.type = "button";
    revert.title = "Discard this edit and go back to the source value";
    revert.onclick = () => revertField(path, revert.closest(".field"));
    nodes.push(revert);
  }
  return nodes;
}

/* ---------------------------------------------------------------- controls -- */

/** One labelled control. `path` is where its value lives. */
function field(spec, path, value, opts = {}) {
  const row = el("div", "field");
  const head = el("div", "field-head");

  const label = el("label", "field-label", opts.label ?? spec.name);
  head.append(label);
  if (!spec.optional) head.append(el("span", "req", "required"));
  head.append(el("span", "grow"));
  head.append(el("span", "field-meta"));
  row.append(head);

  const control = buildControl(spec, path, value, row);
  row.append(control);

  row.querySelector(".field-meta").replaceChildren(...provenanceNodes(path));
  return row;
}

function buildControl(spec, path, value, row) {
  switch (spec.kind) {
    case "bilingual":
      return bilingualControl(spec, path, value, row);
    case "period":
      return periodControl(path, value, row);
    case "chips":
      return chipsControl(spec, path, value, row);
    case "enum":
      return enumControl(spec, path, value, row);
    case "boolean":
      return booleanControl(spec, path, value, row);
    case "number":
      return numberControl(spec, path, value, row);
    case "longtext":
      return textControl(spec, path, value, row, true);
    case "json":
      return jsonControl(spec, path, value, row);
    default:
      return textControl(spec, path, value, row, false);
  }
}

/** Commit on blur and on Enter; Escape puts the old value back. */
function commitOn(input, read, save) {
  const initial = input.value;
  input.addEventListener("blur", () => {
    if (input.value === input._last) return;
    input._last = input.value;
    save(read());
  });
  input.addEventListener("keydown", (event) => {
    if (event.key === "Enter" && input.tagName !== "TEXTAREA") {
      event.preventDefault();
      input.blur();
    }
    if (event.key === "Escape") {
      input.value = input._last ?? initial;
      input.blur();
    }
  });
  input._last = initial;
}

function textControl(spec, path, value, row, multiline) {
  const input = document.createElement(multiline ? "textarea" : "input");
  if (multiline) input.rows = Math.min(8, Math.max(2, String(value ?? "").length / 78 + 1));
  else input.type = spec.kind === "url" ? "url" : "text";
  input.className = "input";
  input.value = value ?? "";
  input.placeholder = spec.kind === "date" ? "YYYY, YYYY-MM or YYYY-MM-DD" : "";
  commitOn(input, () => input.value.trim(), (v) => saveField(path, v, row));
  return input;
}

function numberControl(spec, path, value, row) {
  const input = el("input", "input input-narrow");
  input.type = "number";
  if (spec.integer) input.step = "1";
  if (spec.min !== undefined) input.min = String(spec.min);
  if (spec.max !== undefined) input.max = String(spec.max);
  input.value = value ?? "";
  commitOn(input, () => Number(input.value), (v) => {
    if (!Number.isFinite(v)) {
      toast("That is not a number");
      return;
    }
    saveField(path, v, row);
  });
  return input;
}

function booleanControl(spec, path, value, row) {
  const wrap = el("label", "switch");
  const input = document.createElement("input");
  input.type = "checkbox";
  input.checked = Boolean(value);
  input.onchange = () => saveField(path, input.checked, row);
  input.setAttribute("role", "switch");
  wrap.append(input, el("span", "switch-track"), el("span", "switch-label", spec.name));
  return wrap;
}

function enumControl(spec, path, value, row) {
  const wrap = el("div", "select-wrap");
  const select = el("select", "input");
  if (spec.optional) select.append(new Option("—", ""));
  for (const option of spec.options ?? []) select.append(new Option(option, option));
  select.value = value ?? "";
  select.onchange = () => saveField(path, select.value, row);
  wrap.append(select);
  return wrap;
}

/**
 * One input per configured language, side by side and in the setting's order: every language is
 * required, so every one is shown. Each is labelled with its code (none with a single language), named
 * for screen readers as "Role, German", and an empty one says it is missing in words, not only colour.
 */
function bilingualControl(spec, path, value, row) {
  const box = el("div", "bilingual");
  const langs = state.languages ?? [];
  const fieldName = row.querySelector(".field-label")?.textContent ?? spec.name;
  const anyText = langs.some((code) => (value?.[code] ?? "").trim());
  for (const code of langs) {
    const name = state.languageNames?.[code] ?? code;
    const cell = el("div", "bilingual-cell");
    if (langs.length > 1) cell.append(el("span", "bilingual-tag", code.toUpperCase()));
    const input = document.createElement("textarea");
    input.className = "input";
    const text = value?.[code] ?? "";
    input.rows = Math.min(6, Math.max(2, text.length / 60 + 1));
    input.value = text;
    input.lang = code;
    input.setAttribute("aria-label", langs.length > 1 ? `${fieldName}, ${name}` : fieldName);
    if (!text.trim() && (anyText || !spec.optional)) {
      const note = el("span", "missing-mark", anyText ? "missing: needs translation" : "missing");
      note.id = `missing-${path.replaceAll("/", "-")}-${code}`;
      note.prepend(icon("alert", { cls: "icon-sm" }));
      input.setAttribute("aria-describedby", note.id);
      cell.append(note);
    }
    // Each language is its own path, so one can be edited without the other.
    commitOn(input, () => input.value.trim(), (v) => saveField(`${path}.${code}`, v, row));
    cell.append(input);
    const meta = el("div", "bilingual-meta");
    meta.append(...provenanceNodes(`${path}.${code}`));
    cell.append(meta);
    box.append(cell);
  }
  return box;
}

/** start / end / ongoing, saved as one object so the three stay consistent. */
function periodControl(path, value, row) {
  const period = { start: "", end: null, ongoing: false, ...(value ?? {}) };
  const box = el("div", "period");

  const commit = () => saveField(path, { ...period }, row);

  const start = el("input", "input input-date");
  start.value = period.start ?? "";
  start.placeholder = "YYYY-MM";
  commitOn(start, () => start.value.trim(), (v) => {
    period.start = v;
    commit();
  });

  const end = el("input", "input input-date");
  end.value = period.end ?? "";
  end.placeholder = "YYYY-MM";
  end.disabled = period.ongoing;
  commitOn(end, () => end.value.trim(), (v) => {
    period.end = v || null;
    commit();
  });

  const ongoing = el("label", "switch");
  const box2 = document.createElement("input");
  box2.type = "checkbox";
  box2.setAttribute("role", "switch");
  box2.checked = Boolean(period.ongoing);
  box2.onchange = () => {
    period.ongoing = box2.checked;
    if (period.ongoing) {
      period.end = null;
      end.value = "";
    }
    end.disabled = period.ongoing;
    commit();
  };
  ongoing.append(box2, el("span", "switch-track"), el("span", "switch-label", "ongoing"));

  box.append(labelled("from", start), labelled("to", end), ongoing);
  return box;
}

function labelled(text, control) {
  const cell = el("div", "period-cell");
  cell.append(el("span", "period-tag", text));
  cell.append(control);
  return cell;
}

/** A list of short strings — technologies, authors, advisors. */
function chipsControl(spec, path, value, row) {
  const items = [...(value ?? [])];
  const box = el("div", "chips");

  const commit = () => saveField(path, [...items], row);

  const redraw = () => {
    box.replaceChildren();
    items.forEach((item, i) => {
      const chip = el("span", "chip-item");
      chip.append(el("span", "", item));
      const remove = el("button", "chip-x");
      remove.append(icon("x", { cls: "icon-sm" }));
      remove.setAttribute("aria-label", `Remove ${item}`);
      remove.type = "button";
      remove.title = `Remove ${item}`;
      remove.onclick = () => {
        items.splice(i, 1);
        redraw();
        commit();
      };
      chip.append(remove);
      box.append(chip);
    });

    const input = el("input", "chip-input");
    input.placeholder = items.length ? "Add…" : "Add an item…";
    input.onkeydown = (event) => {
      if (event.key !== "Enter" && event.key !== ",") return;
      event.preventDefault();
      const text = input.value.trim();
      if (!text) return;
      items.push(text);
      redraw();
      commit();
      box.querySelector(".chip-input").focus();
    };
    box.append(input);
  };

  redraw();
  void spec;
  return box;
}

function jsonControl(spec, path, value, row) {
  const input = document.createElement("textarea");
  input.className = "input mono";
  const text = value === undefined ? "" : JSON.stringify(value, null, 2);
  input.rows = Math.min(14, Math.max(3, text.split("\n").length + 1));
  input.value = text;
  commitOn(input, () => input.value.trim(), (raw) => {
    if (!raw) return;
    let parsed;
    try {
      parsed = JSON.parse(raw);
    } catch (error) {
      row.classList.add("is-error");
      toast(`Not valid JSON — ${error.message}`);
      return;
    }
    saveField(path, parsed, row);
  });
  void spec;
  return input;
}

/* ----------------------------------------------------------------- render -- */

export function renderEdit() {
  const nav = document.querySelector("#edit-nav");
  const sheet = document.querySelector("#edit-sheet");
  if (!nav || !sheet) return;
  nav.replaceChildren();
  sheet.replaceChildren();

  let lastGroup;
  for (const block of outline()) {
    const records = recordsOf(block.collection).filter((r) =>
      matchesFilter(block.collection, r.key, r.data),
    );
    if (filter && records.length === 0) continue;

    /* rail */
    if (block.group?.key !== lastGroup) {
      lastGroup = block.group?.key;
      if (block.group) nav.append(el("div", "nav-band", t(block.group.label)));
    }
    const link = el("a", "nav-item");
    link.href = `#${block.id}`;
    link.onclick = (event) => {
      event.preventDefault();
      document.getElementById(block.id)?.scrollIntoView({ behavior: "smooth", block: "start" });
    };
    link.append(el("span", "", block.title));
    link.append(el("span", "nav-count", String(records.length)));
    nav.append(link);

    /* sheet */
    sheet.append(renderBlock(block, records));
  }

  // Pages: the voice page (rules, observations, feedback), apart from the databank records.
  if (!filter || "voice rules observations feedback".includes(filter.toLowerCase())) {
    nav.append(el("div", "nav-band", "Pages"));
    const link = el("a", "nav-item");
    link.href = "#page:voice";
    link.onclick = (event) => {
      event.preventDefault();
      document.getElementById("page:voice")?.scrollIntoView({ behavior: "smooth", block: "start" });
    };
    link.append(el("span", "", "Voice"));
    nav.append(link);
    sheet.append(voiceBlock());
  }

  if (!sheet.children.length) {
    sheet.append(
      el("p", "empty", filter ? `Nothing matches “${filter}”.` : "Nothing to edit yet."),
    );
  }
}

function renderBlock(block, records) {
  const spec = state.spec[block.collection];
  // `sections`, `groups` and `styles` belong to one view; show the one in focus.
  if (["sections", "groups", "styles"].includes(block.collection)) {
    records = records.filter((r) => r.data.view === currentView);
  }

  const structural = ["views", "sections", "groups", "styles"].includes(block.collection);
  const masthead = ["profile", "contact", "links"].includes(block.collection);
  const togglable = !structural && !masthead;

  const wrap = el("section", `block${togglable && !block.shown ? " is-off" : ""}`);
  wrap.id = block.id;

  const head = el("header", "block-head");
  head.append(el("h2", "block-title", block.title));
  head.append(el("code", "block-collection", block.collection));
  head.append(el("span", "grow"));

  if (togglable) {
    head.append(
      toggle(block.shown, "On this CV", async (next) => {
        await setCategoryShown(block.collection, next);
        renderEdit();
        toast(
          next
            ? `“${block.title}” now appears on this CV`
            : `“${block.title}” is off this CV — the records are untouched`,
        );
      }),
    );
  }

  if (!spec.singleton) {
    const addBtn = el("button", "btn btn-quiet", "Add record");
    addBtn.type = "button";
    addBtn.onclick = () => addRecord(block.collection);
    head.append(addBtn);
  }
  wrap.append(head);

  if (spec.singleton) {
    wrap.append(renderFields(block.collection, "main", records[0]?.data ?? {}));
    return wrap;
  }

  if (!records.length) {
    wrap.append(el("p", "empty", "No records yet — “Add record” creates one."));
    return wrap;
  }

  const list = el("div", "records");
  for (const { key, data } of records) {
    list.append(renderRecord(block, key, data, togglable));
  }
  wrap.append(list);
  return wrap;
}

/** A labelled switch. `onChange` receives the new state. */
function toggle(on, label, onChange) {
  const wrap = el("label", "switch switch-inline");
  const input = document.createElement("input");
  input.type = "checkbox";
  input.checked = on;
  input.onchange = () => onChange(input.checked);
  input.setAttribute("role", "switch");
  wrap.append(input, el("span", "switch-track"), el("span", "switch-label", label));
  return wrap;
}

function renderRecord(block, key, data, togglable) {
  const masthead = ["profile", "contact", "links"].includes(block.collection);
  const collection = block.collection;
  const id = `${collection}/${key}`;
  const shown = togglable ? isRecordShown(collection, key) : true;

  const item = el("article", `record${shown ? "" : " is-hidden"}`);
  item.id = `record:${id}`;
  if (data.confidence === "disputed") item.classList.add("is-disputed");

  // The head carries a switch, so it cannot itself be a button.
  const head = el("div", "record-head");

  const opener = el("button", "record-open");
  opener.type = "button";
  opener.setAttribute("aria-expanded", String(opened.has(id)));
  opener.append(icon("chevron", { cls: "record-chevron" }));

  const text = el("div", "record-text");
  text.append(el("span", "record-title", titleOf(collection, data)));
  const sub = subtitleOf(data);
  if (sub) text.append(el("span", "record-sub", sub));
  opener.append(text);
  head.append(opener);

  if (data.confidence) {
    head.append(el("span", `conf conf-${data.confidence}`, data.confidence.replace("-", " ")));
  }
  head.append(el("code", "record-key", key));

  if (togglable) {
    head.append(
      toggle(shown, shown ? "shown" : "hidden", async (next) => {
        if (!block.shown) {
          toast("Turn this category on first");
          renderEdit();
          return;
        }
        await setRecordShown(collection, key, next);
        renderEdit();
      }),
    );
  }

  const body = el("div", "record-body");
  const fill = () => {
    if (body.dataset.filled) return;
    body.dataset.filled = "1";
    body.append(renderFields(collection, key, data));

    const footer = el("div", "record-actions");
    if (togglable) {
      // Content is never deleted from a CV, only left off it.
      footer.append(
        el(
          "span",
          "record-hint",
          shown
            ? "On this CV. Switch it off above to leave it out — it stays in the databank for other CVs."
            : "In the databank, but not on this CV.",
        ),
      );
    } else if (masthead) {
      // Nothing is deleted from the Edit tab but structure (spec web-ui).
      footer.append(
        el("span", "record-hint", "Records are never deleted here. Set its visibility to private to keep it off public CVs."),
      );
    } else {
      const del = el("button", "btn btn-danger", "Delete record");
      del.type = "button";
      del.onclick = () => deleteRecord(collection, key, titleOf(collection, data));
      footer.append(del);
    }
    body.append(footer);
  };

  opener.onclick = () => {
    const open = !opened.has(id);
    if (open) {
      opened.add(id);
      fill();
    } else {
      opened.delete(id);
    }
    item.classList.toggle("is-open", open);
    opener.setAttribute("aria-expanded", String(open));
  };

  if (opened.has(id)) {
    item.classList.add("is-open");
    fill();
  }

  item.append(head, body);
  return item;
}

function renderFields(collection, key, data) {
  const spec = state.spec[collection];
  const grid = el("div", "fields");
  for (const f of spec.fields) {
    grid.append(field(f, `${collection}/${key}/${f.name}`, data[f.name]));
  }
  return grid;
}

/* ---------------------------------------------------------------- mutation -- */

async function addRecord(collection) {
  const suggestion = `new-${collection.replace(/s$/, "")}`;
  const key = prompt(`New ${collection} record — key (lower-case, dashes):`, suggestion);
  if (!key) return;
  try {
    setState(await api("/api/record", "POST", { collection, key: key.trim(), fields: {} }));
    opened.add(`${collection}/${key.trim()}`);
    renderEdit();
    toast(`Added ${collection}/${key.trim()} — fill in its required fields`);
  } catch (error) {
    toast(error.message);
  }
}

async function deleteRecord(collection, key, title) {
  if (!confirm(`Delete “${title}”?\n\nIts source records stay on file; the export drops it. You can undo this from the same place.`)) {
    return;
  }
  try {
    setState(await api("/api/record", "DELETE", { collection, key }));
    opened.delete(`${collection}/${key}`);
    renderEdit();
    toast(`Deleted ${collection}/${key}`);
  } catch (error) {
    toast(error.message);
  }
}

/**
 * Open one record in the sheet and bring it into view: the Databank page's "Edit". A filter that would
 * hide it is cleared first.
 */
export function openRecord(collection, key) {
  const id = `${collection}/${key}`;
  opened.add(id);
  const search = document.querySelector("#edit-filter");
  if (filter && !matchesFilter(collection, key, recordsOf(collection).find((r) => r.key === key)?.data ?? {})) {
    filter = "";
    if (search) search.value = "";
  }
  renderEdit();
  const reveal = () => {
    const item = document.getElementById(`record:${id}`);
    item?.scrollIntoView({ block: "start" });
    item?.querySelector(".record-open")?.focus({ preventScroll: true });
  };
  if (document.body.dataset.page === "edit") return reveal();
  // The sheet is hidden until the hash change shows the Edit page; scroll once it is there.
  addEventListener("halcyon:page", function shown(event) {
    if (event.detail.page !== "edit") return;
    removeEventListener("halcyon:page", shown);
    requestAnimationFrame(reveal);
  });
  location.hash = "edit";
}

/* ------------------------------------------------------------------ chrome -- */

export function initEdit() {
  loadVoice();
  addEventListener("halcyon:reload", () => loadVoice());
  // A rule or observation accepted in the Inbox changes the voice page too.
  addEventListener("voice:changed", () => loadVoice());
  const search = document.querySelector("#edit-filter");
  if (!search) return;
  let timer;
  search.oninput = () => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      filter = search.value.trim();
      renderEdit();
    }, 140);
  };
}
