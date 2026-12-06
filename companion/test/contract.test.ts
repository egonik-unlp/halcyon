// The contract with halcyon (task 6.8, spec companion-site "One contract"): the Worker accepts only
// pushes that match the projection's schema, and serves them as they came.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";
import { handle } from "../src/app.ts";
import { firstProblem } from "../src/contract.ts";
import type { Dashboard } from "../src/dashboard.ts";
import { env, pdf, pdfSha, pushDashboard, req, seeded, signup, state, TOKEN } from "./harness.ts";

/** What halcyon's projection wrote for its seeded test store (internal/projection, `make schema`). */
const sample = JSON.parse(readFileSync(new URL("../schema/dashboard.sample.json", import.meta.url), "utf8")) as Dashboard;
/** What halcyon's push sends for that store, and what the Worker must then serve (internal/push, `make schema`). */
const pushSample = JSON.parse(readFileSync(new URL("../schema/push.sample.json", import.meta.url), "utf8")) as {
  files: Array<{ sha256: string; type: string; base64: string }>;
  parts: Array<{ of: string; sha256: string; body: string }>;
  manifest: unknown;
  dashboard: Dashboard;
};
const copy = <T>(v: T): T => structuredClone(v);

describe("the schema check", () => {
  it("accepts what halcyon's projection writes, and the test fixture", () => {
    assert.equal(firstProblem(sample), null);
    assert.equal(firstProblem(state), null);
  });

  it("names the first thing that breaks it", () => {
    const cases: Array<[string, (d: Record<string, any>) => void, RegExp]> = [
      ["unknown top-level member", (d) => (d.research = "notes"), /\$: unknown member research/],
      ["unknown nested member", (d) => (d.applications[0].notes = "private"), /\$\.applications\[0\]: unknown member notes/],
      ["missing member", (d) => delete d.candidates, /\$: missing candidates/],
      ["null array", (d) => (d.applications[0].events = null), /events: expected array, got null/],
      ["wrong type", (d) => (d.applications[0].approved = "yes"), /approved: expected boolean/],
      ["bad map value", (d) => (d.stages.submitted = 1.5), /stages\["submitted"\]: expected integer, got number/],
      ["null where not allowed", (d) => (d.applications[0].company = null), /company: expected string, got null/],
      ["unknown member in a $ref'd type", (d) => (d.applications[0].files["letter.en.pdf"].path = "/x"), /unknown member path/],
    ];
    for (const [name, change, want] of cases) {
      const d = copy(state) as unknown as Record<string, any>;
      change(d);
      assert.match(firstProblem(d) ?? "(accepted)", want, name);
    }
    const nullable = copy(state);
    nullable.applications[0].role = null;
    assert.equal(firstProblem(nullable), null, "a nullable member may be null");
  });
});

describe("pushes under the contract", () => {
  it("refuses a push that breaks the schema, says why, and keeps the previous one", async () => {
    const e = await seeded();
    const before = e.STATE.data.get("manifest");
    const bad = copy(state) as unknown as Record<string, any>;
    bad.applications[0].research = "private notes";
    const res = await pushDashboard(e, bad as Dashboard);
    assert.equal(res.status, 400);
    assert.match(((await res.json()) as { error: string }).error, /urn:halcyon:Dashboard\.schema\.json.*\$\[0\]: unknown member research/);
    const head = await pushDashboard(e, { ...copy(state), research: "notes" } as Dashboard);
    assert.match(((await head.json()) as { error: string }).error, /\$\.head: unknown member research/);
    assert.equal(e.STATE.data.get("manifest"), before);
  });

  it("refuses a file the Worker wouldn't serve", async () => {
    const e = await seeded();
    const bad = copy(state);
    bad.applications[0].files["letter.en.pdf"].type = "text/html";
    assert.equal((await pushDashboard(e, bad)).status, 400);
  });

  it("serves the items byte for byte as pushed, and files through the part that holds their application", async () => {
    const e = await seeded();
    const cookie = await signup(e);
    const res = await handle(req("/api/dashboard", { cookie }), e);
    assert.equal(res.headers.get("content-type"), "application/json; charset=utf-8");
    assert.equal(res.headers.get("x-content-type-options"), "nosniff");
    const text = await res.text();
    assert.ok(text.includes(`"applications":${JSON.stringify(state.applications)}`), "the items as pushed");
    assert.deepEqual(JSON.parse(text), state);
    const file = await handle(req(`/api/app/2026-11-26-acme/file/letter.en.pdf`, { cookie }), e);
    assert.deepEqual(new Uint8Array(await file.arrayBuffer()), pdf);
    for (const path of ["/api/app/__proto__/file/letter.en.pdf", "/api/app/2026-11-26-acme/file/constructor", "/api/app/nope/file/letter.en.pdf"]) {
      assert.equal((await handle(req(path, { cookie }), e)).status, 404, path);
    }
  });

  it("a later push decides which files are served: an application gone from it has none", async () => {
    const e = await seeded();
    const cookie = await signup(e);
    const without = copy(state);
    without.applications = [];
    assert.equal((await pushDashboard(e, without)).status, 200);
    assert.equal((await handle(req(`/api/app/2026-11-26-acme/file/letter.en.pdf`, { cookie }), e)).status, 404);
    assert.ok(e.STATE.data.has(`file:${pdfSha}`), "the file itself stays: a later push may name it again");
  });
});

describe("a push as halcyon sends it", () => {
  it("is taken piece by piece and served back as the dashboard halcyon built", async () => {
    const e = env();
    const put = (path: string, body: BodyInit, type: string) => handle(req(path, { method: "PUT", token: TOKEN, body, headers: { "content-type": type } }), e);
    for (const f of pushSample.files) {
      assert.equal((await put(`/api/push/file/${f.sha256}`, Buffer.from(f.base64, "base64"), f.type)).status, 200, f.sha256);
    }
    for (const p of pushSample.parts) {
      const res = await put(`/api/push/part/${p.sha256}?of=${p.of}`, p.body, "application/json");
      assert.equal(res.status, 200, await res.text());
    }
    const res = await put("/api/push/state", JSON.stringify(pushSample.manifest), "application/json");
    assert.equal(res.status, 200, await res.text());
    assert.equal(firstProblem(pushSample.dashboard), null);
    const cookie = await signup(e);
    const got = await (await handle(req("/api/dashboard", { cookie }), e)).json();
    assert.deepEqual(got, pushSample.dashboard);
    const app = pushSample.dashboard.applications.find((a) => Object.keys(a.files).length)!;
    const [name] = Object.keys(app.files);
    const file = await handle(req(`/api/app/${app.id}/file/${encodeURIComponent(name)}`, { cookie }), e);
    assert.equal(file.status, 200);
    assert.deepEqual(Buffer.from(await file.arrayBuffer()), Buffer.from(pushSample.files[0].base64, "base64"));
  });
});
