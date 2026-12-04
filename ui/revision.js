/**
 * Store revision tracking: the "changed elsewhere" banner.
 *
 * Every API reply carries the store revision after the request (X-Halcyon-Revision). This module
 * wraps fetch once, so every module's own requests keep `known` up to date. A poller asks
 * /api/revision every few seconds without recording it; when the store has moved past what this
 * page last saw, the change came from somewhere else (the CLI, the agent, another tab), and a banner
 * offers to reload. Reloading dispatches `halcyon:reload`; each tab refetches its own data. Every
 * newer revision seen, ours or not, is announced as `halcyon:revision`.
 */

const POLL_MS = 3000;
const nativeFetch = window.fetch.bind(window);

let known = 0;
let inflight = 0;
let shown = false;
let lastPolled = 0;

/** Tell the page a newer revision exists (the top bar recounts on it). */
function announce(revision) {
  dispatchEvent(new CustomEvent("halcyon:revision", { detail: { revision } }));
}

function note(res) {
  const rev = Number(res.headers.get("x-halcyon-revision"));
  if (Number.isFinite(rev) && rev > known) {
    known = rev;
    announce(rev);
  }
}

window.fetch = async (...args) => {
  inflight++;
  try {
    const res = await nativeFetch(...args);
    note(res);
    return res;
  } finally {
    inflight--;
  }
};

function banner() {
  return document.getElementById("stale-banner");
}

function show(info) {
  const box = banner();
  if (!box) return;
  const who = info.actor ? `${info.actor}${info.op ? `: ${info.op}` : ""}` : "another entry point";
  box.querySelector("[data-what]").textContent = `The store changed from ${who} (revision ${info.revision}).`;
  box.hidden = false;
  shown = true;
}

export function hideBanner() {
  const box = banner();
  if (box) box.hidden = true;
  shown = false;
}

/** Refetch everything: each tab listens for `halcyon:reload`. */
export function reloadAll() {
  hideBanner();
  dispatchEvent(new CustomEvent("halcyon:reload"));
}

/** The revision this page last saw from its own requests. */
export function knownRevision() {
  return known;
}

async function poll() {
  if (inflight > 0 || document.hidden) return;
  try {
    const res = await nativeFetch("/api/revision", { cache: "no-store" });
    if (!res.ok) return;
    const info = await res.json();
    // A request of ours may have started meanwhile; its reply decides.
    if (inflight > 0) return;
    if (info.revision > known && known > 0 && !shown) show(info);
    if (known === 0) known = info.revision;
    if (info.revision !== lastPolled) {
      lastPolled = info.revision;
      announce(info.revision);
    }
  } catch {
    /* the server is gone; the next request will say so */
  }
}

export function startRevisionWatch() {
  const box = banner();
  box?.querySelector("[data-reload]")?.addEventListener("click", reloadAll);
  setInterval(poll, POLL_MS);
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) poll();
  });
}
