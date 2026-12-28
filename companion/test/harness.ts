// Shared fixtures for the Worker tests: an in-memory KV, an Env, requests, and the push/invite/sign-up
// steps that halcyon and a browser would take.
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { type Env, handle, type Manifest } from "../src/app.ts";
import type { Dashboard } from "../src/dashboard.ts";

export const TOKEN = "p".repeat(64);
export const KEY = "k".repeat(64);
export const PASSWORD = "correct horse battery";

export class FakeKV {
  data = new Map<string, { value: string | ArrayBuffer; metadata?: unknown }>();
  /** puts and deletes: Workers Free allows 1,000 a day. */
  writes = 0;
  /** Keys put while this is set stay out of list(), as KV's list can lag a put by a minute. */
  listLags = false;
  unlisted = new Set<string>();
  async get(key: string, type?: string) {
    const v = this.data.get(key);
    if (!v) return null;
    if (type === "json") return JSON.parse(v.value as string);
    if (type === "stream") return new Blob([v.value]).stream();
    return v.value;
  }
  async getWithMetadata(key: string, type?: string) {
    return { value: await this.get(key, type), metadata: this.data.get(key)?.metadata ?? null };
  }
  async put(key: string, value: string | ArrayBuffer, opts?: { metadata?: unknown }) {
    this.writes++;
    if (this.listLags && !this.data.has(key)) this.unlisted.add(key);
    this.data.set(key, { value, metadata: opts?.metadata });
  }
  async delete(key: string) {
    this.writes++;
    this.data.delete(key);
  }
  async list({ prefix }: { prefix: string }) {
    const keys = [...this.data.entries()].filter(([k]) => k.startsWith(prefix) && !this.unlisted.has(k)).map(([name, v]) => ({ name, metadata: v.metadata }));
    return { keys, list_complete: true, cursor: "" };
  }
}

/** The `name=value` part of a Set-Cookie header, as a browser would send it back. */
export const cookieOf = (setCookie: string) => setCookie.split(";")[0];

export function env(): Env & { STATE: FakeKV } {
  return {
    STATE: new FakeKV() as never,
    ASSETS: { fetch: async (r: Request) => new Response(new URL(r.url).pathname === "/halcyon.svg" ? "<svg/>" : "<!doctype html>app", { headers: { "content-type": "text/html" } }) } as never,
    PUSH_TOKEN: TOKEN,
    SESSION_KEY: KEY,
  } as never;
}

export const req = (path: string, init: RequestInit & { token?: string; cookie?: string } = {}) => {
  const headers = new Headers(init.headers);
  if (init.token) headers.set("authorization", `Bearer ${init.token}`);
  if (init.cookie) headers.set("cookie", init.cookie);
  return new Request(`https://dash.example${path}`, { ...init, headers });
};

export const pdf = new TextEncoder().encode("%PDF fake");
export const pdfSha = createHash("sha256").update(pdf).digest("hex");
/** A small but complete dashboard projection, as halcyon writes it (schema/dashboard.schema.json). */
export const state: Dashboard = {
  generatedAt: "2026-11-26T00:00:00.000Z",
  revision: 42,
  editable: false,
  languages: ["en"],
  stages: { submitted: 1 },
  eventTypes: ["submitted"],
  applications: [
    {
      id: "2026-11-26-acme", company: "Acme", role: "Data Engineer", url: null, createdAt: "2026-11-26T10:00:00Z", appliedOn: "2026-11-26",
      channel: null, stage: "submitted", stageDate: "2026-11-26", stageDateKnown: true, lastEventDate: "2026-11-26", approved: true,
      events: [{ id: "e1", type: "submitted", date: "2026-11-26", dateKnown: true, source: { kind: "manual" } }],
      letters: { en: { markdown: "Dear Acme,", pdf: "letter.en.pdf" } }, cv: {}, posting: null, emails: [], contacts: [],
      files: { "letter.en.pdf": { sha256: pdfSha, size: pdf.length, type: "application/pdf" } },
    },
  ],
  candidates: [],
  sweep: { pending: [], lastSwept: {} },
};

const sha = (text: string) => createHash("sha256").update(text).digest("hex");
const put = (e: Env, path: string, body: string) => handle(req(path, { method: "PUT", token: TOKEN, body, headers: { "content-type": "application/json" } }), e);

export interface Pushed {
  manifest: Manifest;
  /** part hash -> its body */
  parts: Map<string, string>;
}

/** What `halcyon push` makes of a dashboard (internal/push): parts of at most `per` items, and the manifest. */
export function split(d: Dashboard, per = 1): Pushed {
  const { applications, candidates, ...head } = d;
  const parts = new Map<string, string>();
  const cut = <T>(items: T[]) => {
    const out: string[] = [];
    for (let i = 0; i < items.length; i += per) {
      const body = JSON.stringify(items.slice(i, i + per));
      parts.set(sha(body), body);
      out.push(sha(body));
    }
    return out;
  };
  const manifest: Manifest = { head, applications: cut(applications), candidates: cut(candidates), appParts: {} };
  applications.forEach((a, i) => (manifest.appParts[a.id] = manifest.applications[Math.floor(i / per)]));
  return { manifest, parts };
}

/** Sends a split dashboard the way halcyon does: parts, then the manifest. Returns the manifest's answer. */
export async function pushDashboard(e: Env, d: Dashboard, per = 1): Promise<Response> {
  const { manifest, parts } = split(d, per);
  for (const [kind, shas] of [["applications", manifest.applications], ["candidates", manifest.candidates]] as const) {
    for (const s of shas) {
      const res = await put(e, `/api/push/part/${s}?of=${kind}`, parts.get(s)!);
      if (res.status !== 200) return res;
    }
  }
  return put(e, "/api/push/state", JSON.stringify(manifest));
}

export async function seeded() {
  const e = env();
  assert.equal((await handle(req(`/api/push/file/${pdfSha}`, { method: "PUT", token: TOKEN, body: pdf, headers: { "content-type": "application/pdf" } }), e)).status, 200);
  assert.equal((await pushDashboard(e, state)).status, 200);
  return e;
}

export const post = (path: string, body: unknown, headers: Record<string, string> = {}) =>
  req(path, { method: "POST", body: JSON.stringify(body), headers: { "content-type": "application/json", ...headers } });

/** What `halcyon invite` does: a code whose hash goes to the Worker. */
export async function invite(e: Env): Promise<string> {
  const code = `code-${Math.random().toString(36).slice(2)}-${"x".repeat(20)}`;
  const hash = createHash("sha256").update(code).digest("hex");
  const res = await handle(req("/api/push/invite", { method: "PUT", token: TOKEN, body: JSON.stringify({ hash }), headers: { "content-type": "application/json" } }), e);
  assert.equal(res.status, 200);
  return code;
}

export async function signup(e: Env, username = "owner", password = PASSWORD): Promise<string> {
  const res = await handle(post("/api/signup", { code: await invite(e), username, password }), e);
  assert.equal(res.status, 200, await res.clone().text());
  return cookieOf(res.headers.get("set-cookie") ?? "");
}

export function setAccount(e: Env & { STATE: FakeKV }, user: string, change: Record<string, unknown>) {
  const entry = e.STATE.data.get(`user:${user}`)!;
  e.STATE.data.set(`user:${user}`, { value: JSON.stringify({ ...JSON.parse(entry.value as string), ...change }) });
}
