/**
 * halcyon's icon set: one family, drawn on a 24-unit grid with a 1.6 stroke, round caps and joins,
 * no fills except where a shape is the meaning (the theme's half disc). Icons inherit the text colour,
 * so state is never carried by an icon's colour alone; the word next to it says it.
 *
 * `icon(name)` returns an <svg>; `hydrateIcons(root)` fills every empty `[data-icon]` element in
 * static markup. Both the app and the dashboard's shadow root use them.
 */

const NS = "http://www.w3.org/2000/svg";

/** name -> SVG body (paths in a 0 0 24 24 box). */
const PATHS = {
  today:
    '<circle cx="12" cy="12" r="4"/><path d="M12 2.8v2.4M12 18.8v2.4M2.8 12h2.4M18.8 12h2.4M5.5 5.5l1.7 1.7M16.8 16.8l1.7 1.7M5.5 18.5l1.7-1.7M16.8 7.2l1.7-1.7"/>',
  applications:
    '<path d="M8 3.5h9.5A1.5 1.5 0 0 1 19 5v13.5"/><rect x="5" y="6.5" width="11" height="14" rx="1.5"/><path d="M8 11h5M8 14h5M8 17h3"/>',
  board: '<rect x="3.5" y="4" width="17" height="16" rx="1.5"/><path d="M9.2 4v16M14.8 4v16M5.6 8h1.6M11.2 8h1.6M16.8 8h1.6"/>',
  stats: '<path d="M3.5 20.5h17"/><rect x="5.5" y="11" width="3.2" height="6.5" rx=".8"/><rect x="10.4" y="5" width="3.2" height="12.5" rx=".8"/><rect x="15.3" y="13.5" width="3.2" height="4" rx=".8"/>',
  list: '<path d="M8.5 6.5h12M8.5 12h12M8.5 17.5h12"/><path d="M3.5 6.5h1.5M3.5 12h1.5M3.5 17.5h1.5"/>',
  candidates: '<circle cx="10.5" cy="10.5" r="5.8"/><path d="M14.8 14.8 20.5 20.5"/>',
  matches: '<rect x="3" y="5.5" width="18" height="13" rx="1.5"/><path d="m3.6 6.6 8.4 6.4 8.4-6.4"/>',
  inbox:
    '<path d="M3 13.2h5l1.6 2.6h4.8l1.6-2.6h5"/><path d="M5.6 5h12.8l2.6 8.2v5.3a1.5 1.5 0 0 1-1.5 1.5H4.5A1.5 1.5 0 0 1 3 18.5v-5.3z"/>',
  cv: '<path d="M7 3h7.2L18.5 7.3V20a1 1 0 0 1-1 1H7a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1z"/><path d="M14 3v4.5h4.5M9 12h6.5M9 15.5h6.5M9 9h2.5"/>',
  reconcile:
    '<circle cx="6.5" cy="5.5" r="2"/><circle cx="17.5" cy="5.5" r="2"/><circle cx="12" cy="19" r="2"/><path d="M6.5 7.5v1a4.5 4.5 0 0 0 4.5 4.5h2a4.5 4.5 0 0 0 4.5-4.5v-1M12 13v4"/>',
  databank:
    '<ellipse cx="12" cy="6" rx="7.5" ry="2.8"/><path d="M4.5 6v12c0 1.55 3.36 2.8 7.5 2.8s7.5-1.25 7.5-2.8V6"/><path d="M4.5 12c0 1.55 3.36 2.8 7.5 2.8s7.5-1.25 7.5-2.8"/>',
  edit: '<path d="M15.2 4.3 19.7 8.8 8.9 19.6H4.4v-4.5z"/><path d="m13 6.5 4.5 4.5"/>',
  design: '<path d="M4 20V4.5L19.5 20z"/><path d="M8 16v-4l4 4zM4 8h2M4 12h1.5"/>',
  preview: '<path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z"/><circle cx="12" cy="12" r="2.8"/>',
  voice: '<path d="M7 12.5 12 3l5 9.5-5 8.5z"/><circle cx="12" cy="12.3" r="1.6"/><path d="M12 3v7.7"/>',
  sign: '<path d="M3 16.5c2.6 0 3.6-8.5 6.1-8.5 2.3 0 .8 7 3.4 7 1.7 0 1.9-3 3.8-3 1.6 0 1.9 2 4.7 2"/><path d="M3 20.5h18"/>',
  theme: '<circle cx="12" cy="12" r="8"/><path d="M12 4a8 8 0 0 1 0 16z" fill="currentColor" stroke="none"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2.8v2.4M12 18.8v2.4M2.8 12h2.4M18.8 12h2.4M5.5 5.5l1.7 1.7M16.8 16.8l1.7 1.7M5.5 18.5l1.7-1.7M16.8 7.2l1.7-1.7"/>',
  moon: '<path d="M19.5 14.6A8 8 0 1 1 9.4 4.5a6.4 6.4 0 0 0 10.1 10.1z"/>',
  export: '<path d="M12 3.5v11M7.5 8 12 3.5 16.5 8"/><path d="M5 13v6a1.5 1.5 0 0 0 1.5 1.5h11A1.5 1.5 0 0 0 19 19v-6"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  check: '<path d="m5 12.5 4.5 4.5L19 7.5"/>',
  x: '<path d="M6.5 6.5l11 11M17.5 6.5l-11 11"/>',
  arrow: '<path d="M4.5 12h15M13.5 6l6 6-6 6"/>',
  back: '<path d="M19.5 12h-15M10.5 6l-6 6 6 6"/>',
  chevron: '<path d="m6.5 9.5 5.5 5.5 5.5-5.5"/>',
  up: '<path d="m6.5 14.5 5.5-5.5 5.5 5.5"/>',
  down: '<path d="m6.5 9.5 5.5 5.5 5.5-5.5"/>',
  hidden:
    '<path d="M3.5 12S6.8 6 12 6c1.7 0 3.2.6 4.4 1.4M20.5 12S17.2 18 12 18c-1.7 0-3.2-.6-4.4-1.4"/><path d="M4.5 19.5l15-15"/>',
  external: '<path d="M14 4h6v6M20 4l-8.5 8.5"/><path d="M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5"/>',
  refresh: '<path d="M19.5 11.5A7.5 7.5 0 1 0 17.3 17"/><path d="M19.5 4.5v7h-7"/>',
  lock: '<rect x="5" y="10.5" width="14" height="10" rx="1.5"/><path d="M8.2 10.5V8a3.8 3.8 0 0 1 7.6 0v2.5"/>',
  question:
    '<circle cx="12" cy="12" r="8.8"/><path d="M9.6 9.6a2.5 2.5 0 1 1 3.6 2.2c-.7.4-1.2.9-1.2 1.7v.5"/><path d="M12 17.1v.1"/>',
  clock: '<circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/>',
  keyboard: '<rect x="2.5" y="6" width="19" height="12" rx="1.5"/><path d="M6.5 10h1M10.5 10h1M14.5 10h1M8 14h8"/>',
  undo: '<path d="M9 14 4.5 9.5 9 5"/><path d="M4.5 9.5h10a5 5 0 0 1 0 10h-3"/>',
  alert: '<path d="M12 4 21 19.5H3z"/><path d="M12 10v4.2M12 17v.1"/>',
  search: '<circle cx="10.5" cy="10.5" r="5.8"/><path d="M14.8 14.8 20.5 20.5"/>',
  pdf: '<path d="M7 3h7.2L18.5 7.3V20a1 1 0 0 1-1 1H7a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1z"/><path d="M14 3v4.5h4.5M9 16.5l3 3 3-3M12 11v8.5"/>',
  copy: '<rect x="8" y="8" width="12" height="12" rx="1.5"/><path d="M16 8V5.5A1.5 1.5 0 0 0 14.5 4h-9A1.5 1.5 0 0 0 4 5.5v9A1.5 1.5 0 0 0 5.5 16H8"/>',
};

export const ICON_NAMES = Object.keys(PATHS);

/** An inline SVG for `name`, decorative unless `label` is given. */
export function icon(name, { label, cls = "" } = {}) {
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("class", `icon${cls ? ` ${cls}` : ""}`);
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.6");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  if (label) {
    svg.setAttribute("role", "img");
    svg.setAttribute("aria-label", label);
  } else {
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("focusable", "false");
  }
  svg.innerHTML = PATHS[name] ?? PATHS.question;
  return svg;
}

/** Put the named icon inside every empty `[data-icon]` under `root`. */
export function hydrateIcons(root = document) {
  for (const host of root.querySelectorAll("[data-icon]")) {
    if (host.firstElementChild?.matches?.("svg.icon")) continue;
    host.prepend(icon(host.dataset.icon));
  }
}
