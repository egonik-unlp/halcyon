/**
 * halcyon's companion: the read-only dashboard away from the machine (spec companion-site, design D15).
 *
 * - Writes from `halcyon push` and `halcyon invite`, authorised by the PUSH_TOKEN bearer:
 *   `PUT /api/push/file/<sha256>`, `PUT /api/push/part/<sha256>?of=applications|candidates`,
 *   `PUT /api/push/state` and `PUT /api/push/invite`. `GET /api/push/held` (same bearer) lists the files
 *   and parts already stored, so a push sends only what is new.
 * - `GET /invite#<code>`: a one-time invite code lets someone pick a username and create a passkey, with
 *   an optional password as fallback (passkeys.ts, accounts.ts). The account lasts 30 days; a new code
 *   renews it and replaces its passkeys and password.
 * - `GET /login`: sign in with the passkey, or the password, for a signed session cookie that ends when the
 *   account does. `POST /api/logout` expires that cookie in this browser.
 * - Everything else is read-only and needs that cookie. Without it, pages redirect to /login and `/api/*`
 *   answers 401 with no data. With SESSION_KEY unset, nobody gets in (fails closed).
 * - Any other write gets 405. Nothing here runs a model or a command.
 *
 * A push comes in pieces, because Workers Free gives a request 10 ms of CPU and parsing a whole store (a
 * couple of MB) takes more. halcyon splits the dashboard into parts, each a JSON array of some of the
 * applications or some of the candidates, and stores each under its content hash; only parts that
 * changed are sent. A small manifest then names the parts and carries the rest of the dashboard (the
 * head), and switches the dashboard to it in one write. Reading puts the stored bytes back together
 * without parsing them.
 */

import { login, logout, pushInvite, signup, verifySession } from "./accounts.ts";
import type { Env } from "./env.ts";
import { headProblem, PART_KINDS, type PartKind, partProblem, SCHEMA_ID } from "./contract.ts";
import type { DashApplication, Dashboard } from "./dashboard.ts";
import { error, json, secretMatches, SECURITY_HEADERS, sha256Hex } from "./http.ts";
import { INVITE_PAGE, LOGIN_PAGE, page } from "./pages.ts";
import { loginOptions, loginVerify, register, registerOptions } from "./passkeys.ts";

export type { Env } from "./env.ts";

/** A part is parsed and checked in one request: halcyon aims at ~128 KiB, this is the ceiling. */
export const MAX_PART_BYTES = 1024 * 1024;
const MAX_MANIFEST_BYTES = 1024 * 1024;
const MAX_FILE_BYTES = 20 * 1024 * 1024;
const FILE_TYPES = new Set(["application/pdf", "image/png", "image/jpeg", "image/webp", "text/plain; charset=utf-8"]);
const SHA256 = /^[0-9a-f]{64}$/;

async function bearerMatches(request: Request, token: string | undefined): Promise<boolean> {
  if (!token || token.length < 32) return false;
  const given = /^Bearer (.+)$/.exec(request.headers.get("authorization") ?? "")?.[1];
  if (!given) return false;
  return secretMatches(given, token);
}

// ── routes ──────────────────────────────────────────────────────────────────

/** Served without a session: the icon and halcyon's stylesheet, which the sign-in pages use. No data. */
const PUBLIC_ASSETS = new Set(["/favicon.ico", "/halcyon.svg", "/base.css"]);

/** Sign-up, sign-in and sign-out: POST only, no session needed (they make it, or end it). */
const ACCOUNT_ROUTES: Record<string, (request: Request, env: Env) => Promise<Response>> = {
  "/api/login": login,
  "/api/logout": logout,
  "/api/signup": signup,
  "/api/passkey/register/options": registerOptions,
  "/api/passkey/register": register,
  "/api/passkey/login/options": loginOptions,
  "/api/passkey/login": loginVerify,
};

// ── storage ─────────────────────────────────────────────────────────────────
// KV keys:
//   file:<sha256>  a file's bytes, with its type in the metadata;
//   part:<sha256>  a part's items: the pushed array without its brackets, so parts join with a comma;
//                  the metadata says which list it belongs to;
//   manifest       the last push: its head, its parts in order, and which part holds each application.

/** What `PUT /api/push/state` takes and the `manifest` key holds. */
export interface Manifest {
  head: Omit<Dashboard, PartKind>;
  applications: string[];
  candidates: string[];
  /** application id -> the part that holds it, for file requests. */
  appParts: Record<string, string>;
}

interface PartMeta {
  of: PartKind;
  count: number;
}

/** Every key under a prefix, without the prefix, with its metadata. */
async function keysUnder<M>(env: Env, prefix: string): Promise<Map<string, M | undefined>> {
  const found = new Map<string, M | undefined>();
  let cursor: string | undefined;
  do {
    const page = await env.STATE.list<M>({ prefix, cursor });
    for (const k of page.keys) found.set(k.name.slice(prefix.length), k.metadata);
    cursor = page.list_complete ? undefined : page.cursor;
  } while (cursor);
  return found;
}

/** Adds to `listed` (from keysUnder) those of `shas` that KV holds but does not list yet. A list can lag
 *  a put by a minute, and a push names what it stored seconds ago, so a key missing from the list is
 *  looked up by itself before it counts as missing. */
async function addUnlisted<M>(env: Env, prefix: string, listed: Map<string, M | undefined>, shas: Iterable<string>): Promise<void> {
  const unlisted = [...new Set(shas)].filter((sha) => !listed.has(sha));
  await Promise.all(
    unlisted.map(async (sha) => {
      // As a stream, so the value is never read into the isolate.
      const { value, metadata } = await env.STATE.getWithMetadata<M>(prefix + sha, "stream");
      if (!value) return;
      listed.set(sha, metadata ?? undefined);
      await value.cancel();
    }),
  );
}

const readManifest = (env: Env) => env.STATE.get<Manifest>("manifest", "json");

// ── push ────────────────────────────────────────────────────────────────────

/** `PUT /api/push/file/<sha256>`: one file, kept by content hash, of a type the Worker serves. */
async function pushFile(request: Request, env: Env, sha: string): Promise<Response> {
  const type = request.headers.get("content-type") ?? "";
  if (!FILE_TYPES.has(type)) return error(415, `unsupported file type ${type}`);
  const body = await request.arrayBuffer();
  if (body.byteLength > MAX_FILE_BYTES) return error(413, "file too large");
  if ((await sha256Hex(body)) !== sha) return error(400, "content does not match its hash");
  await env.STATE.put(`file:${sha}`, body, { metadata: { type } });
  return json(200, { ok: true });
}

/** `PUT /api/push/part/<sha256>?of=…`: some applications or candidates, checked against the contract.
 *  An application's files must already be here: `halcyon push` sends files first. */
async function pushPart(request: Request, env: Env, sha: string, of: string | null): Promise<Response> {
  if (!of || !Object.hasOwn(PART_KINDS, of)) return error(400, "say which list the part belongs to: ?of=applications or ?of=candidates");
  const kind = of as PartKind;
  const body = await request.arrayBuffer();
  if (body.byteLength > MAX_PART_BYTES) return error(413, `part too large: at most ${MAX_PART_BYTES} bytes`);
  if ((await sha256Hex(body)) !== sha) return error(400, "content does not match its hash");
  // The brackets are cut off on the way in and the items joined on the way out, so the array has to be
  // exactly what is between them.
  const bytes = new Uint8Array(body);
  if (bytes[0] !== 0x5b || bytes[bytes.length - 1] !== 0x5d) return error(400, "a part is a JSON array with nothing before or after it");
  let items: unknown;
  try {
    items = JSON.parse(new TextDecoder().decode(body));
  } catch {
    return error(400, "part must be JSON");
  }
  const problem = partProblem(kind, items);
  if (problem) return error(400, `not ${kind} of a dashboard (${SCHEMA_ID}): ${problem}`);
  const list = items as unknown[];
  if (list.length === 0) return error(400, "a part holds at least one item");
  if (kind === "applications") {
    const stored = await keysUnder(env, "file:");
    const named = (list as DashApplication[]).flatMap((app) => Object.values(app.files).map((ref) => ref.sha256));
    await addUnlisted(env, "file:", stored, named.filter((sha) => SHA256.test(sha)));
    for (const app of list as DashApplication[]) {
      for (const [name, ref] of Object.entries(app.files)) {
        if (!SHA256.test(ref.sha256) || !stored.has(ref.sha256)) return error(409, `missing file ${ref.sha256} for ${app.id}`);
        if (!FILE_TYPES.has(ref.type)) return error(400, `${app.id}/${name}: unsupported file type ${ref.type}`);
      }
    }
  }
  const meta: PartMeta = { of: kind, count: list.length };
  await env.STATE.put(`part:${sha}`, body.slice(1, -1), { metadata: meta });
  return json(200, { ok: true });
}

function manifestProblem(m: unknown): string | null {
  if (!m || typeof m !== "object" || Array.isArray(m)) return "expected an object";
  const o = m as Record<string, unknown>;
  for (const k of Object.keys(o)) if (!["head", "applications", "candidates", "appParts"].includes(k)) return `unknown member ${k}`;
  for (const kind of Object.keys(PART_KINDS)) {
    const list = o[kind];
    if (!Array.isArray(list) || !list.every((s) => typeof s === "string" && SHA256.test(s))) return `${kind}: expected a list of part hashes`;
    if (new Set(list).size !== list.length) return `${kind}: a part is named twice`;
  }
  const where = o.appParts;
  if (!where || typeof where !== "object" || Array.isArray(where)) return "appParts: expected an object";
  const apps = new Set(o.applications as string[]);
  for (const [id, sha] of Object.entries(where)) if (typeof sha !== "string" || !apps.has(sha)) return `appParts[${JSON.stringify(id)}]: not one of the application parts`;
  const head = headProblem(o.head);
  if (head) return head.replace(/^\$/, "$.head");
  return null;
}

/** `PUT /api/push/state`: the manifest. Every part it names must be here, in the list it is named for.
 *  It replaces the previous one in a single write, so readers see the old dashboard or the new one. */
async function pushState(request: Request, env: Env): Promise<Response> {
  const body = await request.arrayBuffer();
  if (body.byteLength > MAX_MANIFEST_BYTES) return error(413, "manifest too large");
  const text = new TextDecoder().decode(body);
  let manifest: Manifest;
  try {
    manifest = JSON.parse(text);
  } catch {
    return error(400, "the manifest must be JSON");
  }
  const problem = manifestProblem(manifest);
  if (problem) return error(400, `not a dashboard manifest (${SCHEMA_ID}): ${problem}`);
  if (manifest.head.editable !== false) return error(400, "not a dashboard state: editable must be false");
  const parts = await keysUnder<PartMeta>(env, "part:");
  await addUnlisted(env, "part:", parts, [...manifest.applications, ...manifest.candidates]);
  for (const kind of Object.keys(PART_KINDS) as PartKind[]) {
    for (const sha of manifest[kind]) if (parts.get(sha)?.of !== kind) return error(409, `missing part ${sha} of ${kind}`);
  }
  const previous = await readManifest(env);
  await env.STATE.put("manifest", text);
  // A reader may still hold the previous manifest, so its parts stay one push longer; older ones go.
  // (Deletes have their own daily allowance in KV, apart from writes.)
  const keep = new Set([...manifest.applications, ...manifest.candidates, ...(previous?.applications ?? []), ...(previous?.candidates ?? [])]);
  const stale = [...parts.keys()].filter((sha) => !keep.has(sha));
  for (const sha of stale) await env.STATE.delete(`part:${sha}`);
  return json(200, { ok: true, dropped: stale.length });
}

// ── read ────────────────────────────────────────────────────────────────────

const enc = new TextEncoder();

/** `GET /api/dashboard`: the head with the parts' items spliced into its two lists, byte for byte as
 *  they were pushed. Only the small manifest is parsed, and the parts go from KV to the response as
 *  streams: holding ~2 MB of parts in the isolate and copying them into one buffer cost 8–15 ms of CPU
 *  on the deployed Worker, over the free plan's 10 ms (6.11). */
async function serveDashboard(env: Env): Promise<Response> {
  const m = await readManifest(env);
  if (!m) return error(404, "nothing pushed yet");
  const shas = [...m.applications, ...m.candidates];
  const parts = await Promise.all(shas.map((sha) => env.STATE.get(`part:${sha}`, "stream")));
  if (parts.some((p) => p === null)) {
    await Promise.all(parts.map((p) => p?.cancel()));
    return error(503, "the dashboard is being updated: reload in a moment");
  }
  const head = JSON.stringify(m.head); // checked on push: an object with members, so it ends in "}"
  // What goes out, in order: separators as bytes, parts as the streams KV gave.
  const pieces: (Uint8Array | ReadableStream)[] = [enc.encode(`${head.slice(0, -1)},"applications":[`)];
  parts.forEach((p, i) => {
    if (i === m.applications.length) pieces.push(enc.encode('],"candidates":['));
    else if (i > 0) pieces.push(enc.encode(","));
    pieces.push(p!);
  });
  if (m.applications.length === parts.length) pieces.push(enc.encode('],"candidates":['));
  pieces.push(enc.encode("]}"));
  // In the Workers runtime an IdentityTransformStream moves the bytes without running JS per chunk.
  const pipe = typeof IdentityTransformStream === "function" ? new IdentityTransformStream() : new TransformStream<Uint8Array, Uint8Array>();
  const pump = async () => {
    for (const piece of pieces) {
      if (piece instanceof Uint8Array) {
        const w = pipe.writable.getWriter();
        await w.write(piece);
        w.releaseLock();
      } else {
        await piece.pipeTo(pipe.writable, { preventClose: true });
      }
    }
    await pipe.writable.close();
  };
  pump().catch(async (e) => {
    await pipe.writable.abort(e).catch(() => {});
    for (const piece of pieces) if (!(piece instanceof Uint8Array)) await piece.cancel().catch(() => {});
  });
  return new Response(pipe.readable, { headers: { "content-type": "application/json; charset=utf-8", ...SECURITY_HEADERS } });
}

/** A file of one application, found through the part that holds the application: only files the
 *  current dashboard names are served. */
async function serveFile(env: Env, id: string, name: string): Promise<Response> {
  const m = await readManifest(env);
  const sha = m && Object.hasOwn(m.appParts, id) ? m.appParts[id] : undefined;
  const part = sha ? await env.STATE.get(`part:${sha}`, "arrayBuffer") : null;
  if (!part) return error(404, "no such file");
  const app = (JSON.parse(`[${new TextDecoder().decode(part)}]`) as DashApplication[]).find((a) => a.id === id);
  const ref = app && Object.hasOwn(app.files, name) ? app.files[name] : undefined;
  if (!ref) return error(404, "no such file");
  const { value, metadata } = await env.STATE.getWithMetadata<{ type: string }>(`file:${ref.sha256}`, "arrayBuffer");
  if (!value) return error(404, "no such file");
  return new Response(value, {
    headers: {
      "content-type": metadata?.type ?? ref.type,
      "content-disposition": `inline; filename="${name.replace(/[^A-Za-z0-9._-]/g, "_")}"`,
      ...SECURITY_HEADERS,
      "cache-control": "private, no-store",
      // The CV tab embeds the PDF from this same origin.
      "x-frame-options": "SAMEORIGIN",
    },
  });
}

export async function handle(request: Request, env: Env): Promise<Response> {
  const url = new URL(request.url);
  const path = url.pathname;
  const method = request.method;

  if (path.startsWith("/api/push/")) {
    // The one read here: which files and parts are already stored, so a push sends only what is new.
    if (path === "/api/push/held") {
      if (method !== "GET") return error(405, "method not allowed", { allow: "GET" });
      if (!(await bearerMatches(request, env.PUSH_TOKEN))) return error(401, "bad push token");
      const [files, parts] = await Promise.all([keysUnder(env, "file:"), keysUnder(env, "part:")]);
      return json(200, { ok: true, files: [...files.keys()].sort(), parts: [...parts.keys()].sort() });
    }
    if (method !== "PUT") return error(405, "method not allowed", { allow: "PUT" });
    if (!(await bearerMatches(request, env.PUSH_TOKEN))) return error(401, "bad push token");
    if (path === "/api/push/state") return pushState(request, env);
    if (path === "/api/push/invite") return pushInvite(request, env);
    const file = /^\/api\/push\/file\/([0-9a-f]{64})$/.exec(path);
    if (file) return pushFile(request, env, file[1]);
    const part = /^\/api\/push\/part\/([0-9a-f]{64})$/.exec(path);
    if (part) return pushPart(request, env, part[1], url.searchParams.get("of"));
    return error(404, "not found");
  }

  const account = ACCOUNT_ROUTES[path];
  if (account) {
    if (method !== "POST") return error(405, "method not allowed", { allow: "POST" });
    return account(request, env);
  }

  // The dashboard is read-only: no other write exists here.
  if (method !== "GET" && method !== "HEAD") return error(405, "the dashboard is read-only", { allow: "GET, HEAD" });
  if (path === "/unlock") return new Response(null, { status: 302, headers: { location: "/login", ...SECURITY_HEADERS } });
  if (path === "/login") return page(LOGIN_PAGE);
  if (path === "/invite") return page(INVITE_PAGE);
  if (PUBLIC_ASSETS.has(path)) return asset(request, env);
  if (!(await verifySession(request, env))) {
    if (path.startsWith("/api/")) return error(401, "signed out: open /login");
    return new Response(null, { status: 302, headers: { location: "/login", ...SECURITY_HEADERS } });
  }

  // /api/dashboard is what the dashboard page reads (the local server answers it too); /api/state stays
  // for anything written against the legacy companion.
  if (path === "/api/dashboard" || path === "/api/state") return serveDashboard(env);
  const file = /^\/api\/app\/([^/]+)\/file\/([^/]+)$/.exec(path);
  if (file) {
    const [id, name] = [file[1], file[2]].map((s) => {
      try {
        return decodeURIComponent(s);
      } catch {
        return null; // a stray "%": no such file
      }
    });
    return id === null || name === null ? error(404, "no such file") : serveFile(env, id, name);
  }
  if (path.startsWith("/api/")) return error(404, "not found");
  return asset(request, env);
}

/** A file from public/, with the same headers as everything else here: the page is behind the session. */
async function asset(request: Request, env: Env): Promise<Response> {
  const res = await env.ASSETS.fetch(request);
  const out = new Response(res.body, res);
  for (const [k, v] of Object.entries(SECURITY_HEADERS)) out.headers.set(k, v);
  return out;
}
