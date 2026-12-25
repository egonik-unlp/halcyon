/**
 * The top bar's right-hand counters (ui-ux.md "Barra superior"): the store revision, the revision the
 * companion shows and the last push to it (once push exists), and what waits for the owner elsewhere: the Inbox and the sweep's
 * matches. The CV's own open questions are the status pill, which links to Reconcile.
 *
 * Counts come from /api/summary, a few count queries, fetched again whenever a newer revision is seen
 * (our own writes and the poller's both announce it as `halcyon:revision`).
 */

const box = () => document.getElementById("bar-counts");
let pending = null;

function plural(n, one, many = `${one}s`) {
  return `${n} ${n === 1 ? one : many}`;
}

function ago(iso) {
  const mins = Math.round((Date.now() - Date.parse(iso)) / 60000);
  if (!Number.isFinite(mins)) return "";
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins} min ago`;
  const hours = Math.round(mins / 60);
  return hours < 48 ? `${hours} h ago` : `${Math.round(hours / 24)} days ago`;
}

function counter(href, n, text, title) {
  const a = document.createElement("a");
  a.className = `bar-count${n ? " has-items" : ""}`;
  a.href = href;
  a.textContent = text;
  a.title = title;
  return a;
}

function draw(s) {
  const el = box();
  if (!el) return;
  const parts = [];
  const rev = document.createElement("span");
  rev.className = "bar-rev";
  rev.textContent = `rev ${s.revision}`;
  rev.title = s.actor ? `Last write: ${s.actor}${s.op ? ` (${s.op})` : ""}${s.at ? `, ${ago(s.at)}` : ""}` : "No write yet";
  parts.push(rev);
  if (s.push) {
    // The companion's own revision, the one its page names, to compare with the phone. It can trail
    // the store's and still be current: a push goes out only when the pages it shows changed.
    const shown = s.push.shown;
    if (shown) {
      const c = document.createElement("span");
      c.className = `bar-companion${s.push.current ? "" : " is-behind"}`;
      const rev = document.createElement("span");
      rev.className = "bar-rev";
      rev.textContent = `rev ${shown}`;
      c.append("companion ", rev, s.push.current ? " · current" : " · behind");
      c.title = s.push.current
        ? `The companion shows revision ${shown} and holds everything up to ${s.revision}: the writes since changed nothing it shows.`
        : `The companion shows revision ${shown}; this store is at ${s.revision}. A push follows a few seconds after the store settles.`;
      parts.push(c);
    }
    const p = document.createElement("span");
    p.className = `bar-push${s.push.error ? " is-error" : ""}`;
    // Not by colour alone: a failed push says so.
    p.textContent = s.push.error ? `push failed ${ago(s.push.at)}` : `pushed ${ago(s.push.at)}`;
    if (s.push.error) p.title = s.push.error;
    parts.push(p);
  }
  parts.push(
    counter("#inbox", s.inbox, `${s.inbox} in inbox`, "Proposals and voice drafts waiting for review"),
    counter("#/inbox", s.matches, plural(s.matches, "match", "matches"), "Mails the sweep matched, waiting for your confirmation"),
  );
  el.replaceChildren(...parts);
}

export async function refreshCounts() {
  try {
    const res = await fetch("/api/summary", { cache: "no-store" });
    if (res.ok) draw(await res.json());
  } catch {
    /* the server is gone; the banner and the next request say so */
  }
}

export function initTopBar() {
  // Several revisions can arrive at once (a write, then the poll): count once for the burst.
  addEventListener("halcyon:revision", () => {
    clearTimeout(pending);
    pending = setTimeout(refreshCounts, 150);
  });
  addEventListener("halcyon:reload", refreshCounts);
  refreshCounts();
}
