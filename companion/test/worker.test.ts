import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { describe, it } from "node:test";
import { type Env, handle } from "../src/app.ts";
import { cookieOf, env, invite, KEY, pdf, pdfSha, post, PASSWORD, pushDashboard, req, seeded, setAccount, signup, split, state, TOKEN } from "./harness.ts";

const putJSON = (e: Env, path: string, body: string, token: string | undefined = TOKEN) =>
  handle(req(path, { method: "PUT", token, body, headers: { "content-type": "application/json" } }), e);

describe("worker push", () => {
  it("accepts a push with the right bearer and serves it to an unlocked browser", async () => {
    const e = await seeded();
    const cookie = await signup(e);
    const res = await handle(req("/api/state", { cookie }), e);
    assert.equal(res.status, 200);
    const body = (await res.json()) as typeof state;
    assert.equal(body.editable, false);
    assert.equal(body.applications[0].id, "2026-11-26-acme");
    const file = await handle(req("/api/app/2026-11-26-acme/file/letter.en.pdf", { cookie }), e);
    assert.equal(file.status, 200);
    assert.equal(file.headers.get("content-type"), "application/pdf");
  });

  it("rejects a wrong or missing token and keeps the previous state", async () => {
    const e = await seeded();
    const before = e.STATE.data.get("manifest");
    const { manifest, parts } = split({ ...state, applications: [] });
    const [sha, body] = [...parts][0] ?? ["0".repeat(64), "[]"];
    for (const token of ["", "wrong".padEnd(64, "x")]) {
      assert.equal((await putJSON(e, "/api/push/state", JSON.stringify(manifest), token)).status, 401);
      assert.equal((await putJSON(e, `/api/push/part/${sha}?of=candidates`, body, token)).status, 401);
    }
    assert.equal(e.STATE.data.get("manifest"), before);
  });

  it("rejects a file whose content doesn't match its hash, and a part naming a missing file", async () => {
    const e = env();
    const bad = await handle(req(`/api/push/file/${"0".repeat(64)}`, { method: "PUT", token: TOKEN, body: pdf, headers: { "content-type": "application/pdf" } }), e);
    assert.equal(bad.status, 400);
    const missing = await pushDashboard(e, state);
    assert.equal(missing.status, 409);
    assert.match(((await missing.json()) as { error: string }).error, new RegExp(`missing file ${pdfSha}`));
    assert.equal(e.STATE.data.has("manifest"), false);
  });

  it("refuses an editable state", async () => {
    const e = env();
    const res = await pushDashboard(e, { ...state, applications: [], editable: true });
    assert.equal(res.status, 400);
    assert.match(((await res.json()) as { error: string }).error, /editable must be false/);
  });
});

describe("worker push in parts", () => {
  it("serves the dashboard put back together from its parts, however it was cut", async () => {
    const big = structuredClone(state);
    for (let i = 2; i <= 5; i++) big.applications.push({ ...structuredClone(state.applications[0]), id: `2026-11-2${i}-co${i}`, company: `Co ${i}` });
    big.candidates = [1, 2, 3].map((i) => ({
      id: `c${i}`, state: "new", sources: [], company: `Hooli ${i}`, role: "Backend", location: "", workMode: "", postingText: "Go.", fitNote: "",
      reason: null, appId: null, firstSeen: "2026-11-20", summary: null, seniority: null, salary: null, stack: [], requirements: [], matches: [],
      concerns: [], suggestion: null, readOn: null,
    }));
    for (const per of [1, 2, 10]) {
      const e = await seeded();
      assert.equal((await pushDashboard(e, big, per)).status, 200);
      const cookie = await signup(e);
      const got = (await (await handle(req("/api/dashboard", { cookie }), e)).json()) as typeof state;
      assert.deepEqual(got, big, `parts of ${per}`);
      assert.equal((await handle(req("/api/app/2026-11-24-co4/file/letter.en.pdf", { cookie }), e)).status, 200, `parts of ${per}`);
    }
  });

  it("an empty dashboard has no parts and still reads as a dashboard", async () => {
    const e = env();
    assert.equal((await pushDashboard(e, { ...state, applications: [] })).status, 200);
    const got = await (await handle(req("/api/dashboard", { cookie: await signup(e) }), e)).json();
    assert.deepEqual(got, { ...state, applications: [] });
  });

  it("checks each part against its list's type, and refuses what it couldn't serve as is", async () => {
    const e = await seeded();
    const part = (body: string, of = "applications") => {
      const sha = createHash("sha256").update(body).digest("hex");
      return putJSON(e, `/api/push/part/${sha}?of=${of}`, body);
    };
    const app = JSON.stringify([state.applications[0]]);
    const wrong = await part(app, "candidates");
    assert.equal(wrong.status, 400);
    assert.match(((await wrong.json()) as { error: string }).error, /candidates.*\$\[0\]: missing state/);
    assert.equal((await part(JSON.stringify([{ ...state.applications[0], notes: "private" }]))).status, 400);
    assert.equal((await part(` ${app}`)).status, 400, "something before the array");
    assert.equal((await part(`${app}\n`)).status, 400, "something after it");
    assert.equal((await part("[]")).status, 400, "an empty part");
    assert.equal((await part(app, "sweep")).status, 400, "not a list that comes in parts");
    assert.equal((await part("x".repeat(1024 * 1024 + 1))).status, 413);
    const sha = createHash("sha256").update(app).digest("hex");
    assert.equal((await putJSON(e, `/api/push/part/${"0".repeat(64)}?of=applications`, app)).status, 400, "hash mismatch");
    assert.equal((await part(app)).status, 200);
    assert.equal(e.STATE.data.get(`part:${sha}`)!.value instanceof ArrayBuffer, true);
  });

  it("refuses a manifest naming a part it doesn't hold, or holds for the other list", async () => {
    const e = await seeded();
    const { manifest } = split(state);
    const before = e.STATE.data.get("manifest");
    const send = (m: unknown) => putJSON(e, "/api/push/state", JSON.stringify(m));
    assert.equal((await send({ ...manifest, applications: ["1".repeat(64)], appParts: {} })).status, 409);
    assert.equal((await send({ ...manifest, applications: [], candidates: manifest.applications, appParts: {} })).status, 409);
    for (const bad of [
      { ...manifest, extra: 1 },
      { ...manifest, applications: "x" },
      { ...manifest, applications: [...manifest.applications, ...manifest.applications] },
      { ...manifest, appParts: { other: "2".repeat(64) } },
      { ...manifest, head: { ...manifest.head, research: "notes" } },
      { ...manifest, head: { ...manifest.head, applications: [] } },
    ]) {
      assert.equal((await send(bad)).status, 400, JSON.stringify(Object.keys(bad)));
    }
    assert.equal(e.STATE.data.get("manifest"), before);
  });

  it("takes files and parts KV holds but does not list yet, and still refuses what it lacks", async () => {
    const e = env();
    e.STATE.listLags = true;
    const file = await handle(req(`/api/push/file/${pdfSha}`, { method: "PUT", token: TOKEN, body: pdf, headers: { "content-type": "application/pdf" } }), e);
    assert.equal(file.status, 200);
    assert.equal((await pushDashboard(e, state)).status, 200);
    assert.deepEqual((await e.STATE.list({ prefix: "" })).keys, [], "nothing is listed yet");
    const { manifest } = split(state);
    const send = (m: unknown) => putJSON(e, "/api/push/state", JSON.stringify(m));
    assert.equal((await send({ ...manifest, candidates: ["1".repeat(64)] })).status, 409);
    assert.equal((await send({ ...manifest, applications: [], candidates: manifest.applications, appParts: {} })).status, 409, "held for the other list");
  });

  it("keeps the previous push's parts for readers in flight, and drops older ones", async () => {
    const e = await seeded();
    const parts = () => [...e.STATE.data.keys()].filter((k) => k.startsWith("part:")).sort();
    const first = parts();
    const second = structuredClone(state);
    second.applications[0].company = "Acme 2";
    assert.equal((await pushDashboard(e, second)).status, 200);
    assert.equal(parts().length, 2, "the first push's part stays one push longer");
    const third = structuredClone(state);
    third.applications[0].company = "Acme 3";
    assert.equal((await pushDashboard(e, third)).status, 200);
    assert.equal(parts().length, 2);
    assert.ok(!parts().includes(first[0]), "the first push's part is gone");
  });

  it("a push that changes one application writes its part and the manifest, nothing else", async () => {
    const e = await seeded();
    const two = structuredClone(state);
    two.applications.push({ ...structuredClone(state.applications[0]), id: "2026-11-27-b", company: "B" });
    assert.equal((await pushDashboard(e, two)).status, 200);
    const writes = e.STATE.writes;
    two.applications[1].company = "B2";
    const { manifest, parts } = split(two);
    const changed = manifest.applications[1];
    assert.equal((await putJSON(e, `/api/push/part/${changed}?of=applications`, parts.get(changed)!)).status, 200);
    assert.equal((await putJSON(e, "/api/push/state", JSON.stringify(manifest))).status, 200);
    assert.equal(e.STATE.writes - writes, 2);
  });
});

describe("worker invites and accounts", () => {
  it("only the push token can create an invite, and only its hash is stored", async () => {
    const e = env();
    const hash = "a".repeat(64);
    assert.equal((await handle(req("/api/push/invite", { method: "PUT", body: JSON.stringify({ hash }) }), e)).status, 401);
    assert.equal((await handle(req("/api/push/invite", { method: "PUT", token: TOKEN, body: JSON.stringify({ hash: "nope" }) }), e)).status, 400);
    const code = await invite(e);
    const keys = [...e.STATE.data.keys()];
    assert.equal(keys.length, 1);
    assert.ok(keys[0].startsWith("invite:"));
    assert.ok(!keys.some((k) => k.includes(code)));
  });

  it("an invite creates an account once, with a secure cookie that opens the dashboard", async () => {
    const e = await seeded();
    const code = await invite(e);
    const res = await handle(post("/api/signup", { code, username: "Owner", password: PASSWORD }), e);
    assert.equal(res.status, 200);
    const set = res.headers.get("set-cookie") ?? "";
    for (const flag of [/HttpOnly/, /Secure/, /SameSite=Lax/, /^hc=owner\./]) assert.match(set, flag);
    assert.doesNotMatch(set, new RegExp(PASSWORD));
    const stored = e.STATE.data.get("user:owner")!.value as string;
    assert.doesNotMatch(stored, new RegExp(PASSWORD), "the password is stored hashed");
    assert.equal((await handle(req("/api/state", { cookie: cookieOf(set) }), e)).status, 200);
    const again = await handle(post("/api/signup", { code, username: "other", password: PASSWORD }), e);
    assert.equal(again.status, 401, "an invite works once");
    assert.equal(e.STATE.data.has("user:other"), false);
  });

  it("refuses a wrong invite, a bad username or a short password, without spending the invite", async () => {
    const e = await seeded();
    assert.equal((await handle(post("/api/signup", { code: "made-up", username: "owner", password: PASSWORD }), e)).status, 401);
    const code = await invite(e);
    for (const [username, password] of [["a", PASSWORD], ["has space", PASSWORD], ["dot.ted", PASSWORD], ["owner", "short"], ["owner", 42]]) {
      assert.equal((await handle(post("/api/signup", { code, username, password }), e)).status, 400, `${username}/${password}`);
    }
    assert.equal((await handle(post("/api/signup", { code, username: "owner", password: PASSWORD }), e)).status, 200);
    assert.equal((await handle(post("/api/signup", { code: await invite(e), username: "owner", password: PASSWORD }, { origin: "https://evil.example" }), e)).status, 403);
  });

  it("logs in with the right password, and locks an account after five wrong ones", async () => {
    const e = await seeded();
    await signup(e);
    const ok = await handle(post("/api/login", { username: "owner", password: PASSWORD }), e);
    assert.equal(ok.status, 200);
    assert.equal((await handle(req("/api/state", { cookie: cookieOf(ok.headers.get("set-cookie") ?? "") }), e)).status, 200);
    const nobody = await handle(post("/api/login", { username: "nobody", password: PASSWORD }), e);
    assert.equal(nobody.status, 401);
    assert.equal(e.STATE.data.has("fail:nobody"), false, "no KV write for an unknown user");
    for (let i = 0; i < 5; i++) assert.equal((await handle(post("/api/login", { username: "owner", password: "wrong password!!" }), e)).status, 401);
    assert.equal((await handle(post("/api/login", { username: "owner", password: PASSWORD }), e)).status, 429);
  });

  it("an expired account can't read or log in, and a new invite renews it", async () => {
    const e = await seeded();
    const cookie = await signup(e);
    setAccount(e, "owner", { expiresAt: Math.floor(Date.now() / 1000) - 1 });
    assert.equal((await handle(req("/api/state", { cookie }), e)).status, 401);
    const login = await handle(post("/api/login", { username: "owner", password: PASSWORD }), e);
    assert.equal(login.status, 403);
    assert.match(((await login.json()) as { error: string }).error, /expired.*new invite/);
    const renewed = await signup(e, "owner", "a brand new password");
    assert.equal((await handle(req("/api/state", { cookie: renewed }), e)).status, 200);
    assert.equal((await handle(post("/api/login", { username: "owner", password: PASSWORD }), e)).status, 401, "the old password is gone");
  });

  it("renewing ends the sessions from before", async () => {
    const e = await seeded();
    const before = await signup(e);
    const after = await signup(e, "owner", "a brand new password");
    assert.equal((await handle(req("/api/state", { cookie: before }), e)).status, 401);
    assert.equal((await handle(req("/api/state", { cookie: after }), e)).status, 200);
  });

  it("serves the login and invite pages without a cookie, and they hold no data", async () => {
    const e = await seeded();
    for (const path of ["/login", "/invite"]) {
      const res = await handle(req(path), e);
      assert.equal(res.status, 200);
      assert.doesNotMatch(await res.text(), /acme/);
    }
    const old = await handle(req("/unlock"), e);
    assert.equal(old.status, 302);
    assert.equal(old.headers.get("location"), "/login");
  });
});

describe("worker push, halcyon additions", () => {
  it("lists the stored files and parts to the push token only, so a push sends only what is missing", async () => {
    const e = await seeded();
    assert.equal((await handle(req("/api/push/held"), e)).status, 401);
    assert.equal((await handle(req("/api/push/held", { cookie: await signup(e) }), e)).status, 401, "a session is not the push token");
    const res = await handle(req("/api/push/held", { token: TOKEN }), e);
    assert.equal(res.status, 200);
    const held = (await res.json()) as { files: string[]; parts: string[] };
    assert.deepEqual(held.files, [pdfSha]);
    assert.deepEqual(held.parts, split(state).manifest.applications);
    assert.equal((await handle(req("/api/push/held", { method: "PUT", token: TOKEN, body: "{}" }), e)).status, 405);
  });

  it("keeps a file pushed twice once, by its hash", async () => {
    const e = await seeded();
    const again = await handle(req(`/api/push/file/${pdfSha}`, { method: "PUT", token: TOKEN, body: pdf, headers: { "content-type": "application/pdf" } }), e);
    assert.equal(again.status, 200);
    assert.equal([...e.STATE.data.keys()].filter((k) => k.startsWith("file:")).length, 1);
  });

  it("refuses a file type the dashboard doesn't open", async () => {
    const e = env();
    const html = new TextEncoder().encode("<script>");
    const sha = createHash("sha256").update(html).digest("hex");
    const res = await handle(req(`/api/push/file/${sha}`, { method: "PUT", token: TOKEN, body: html, headers: { "content-type": "text/html" } }), e);
    assert.equal(res.status, 415);
  });
});

describe("worker reads", () => {
  it("answers /api/dashboard, the path the dashboard page reads, like /api/state", async () => {
    const e = await seeded();
    const cookie = await signup(e);
    const res = await handle(req("/api/dashboard", { cookie }), e);
    assert.equal(res.status, 200);
    const body = (await res.json()) as typeof state;
    assert.equal(body.editable, false);
    assert.deepEqual(body.sweep, state.sweep);
    assert.equal((await handle(req("/api/dashboard"), e)).status, 401);
  });

  it("serves the icon and halcyon's stylesheet without a session, and nothing else", async () => {
    const e = await seeded();
    const icon = await handle(req("/halcyon.svg"), e);
    assert.equal(icon.status, 200);
    assert.equal(icon.headers.get("x-content-type-options"), "nosniff");
    assert.equal((await handle(req("/base.css"), e)).status, 200);
    for (const path of ["/", "/index.html", "/dashboard.js", "/stats.js", "/dashboard.css", "/icons.js", "/companion.css"]) {
      const res = await handle(req(path), e);
      assert.equal(res.status, 302, path);
    }
  });

  it("the sign-in pages use halcyon's stylesheet and name no person", async () => {
    const e = env();
    for (const path of ["/login", "/invite"]) {
      const text = await (await handle(req(path), e)).text();
      assert.match(text, /<link rel="stylesheet" href="\/base.css">/);
      assert.doesNotMatch(text, /#[0-9a-f]{6}/i, "no colour of its own: they come from base.css");
      assert.match(text, /<title>halcyon · /);
      assert.doesNotMatch(text, /Eduardo|Job search/);
    }
    assert.match(await (await handle(req("/login"), e)).text(), /Run <code>halcyon invite<\/code>/);
  });

  it("gives no data without a valid session cookie", async () => {
    const e = await seeded();
    const good = await signup(e);
    const [user, exp, sig] = good.slice("hc=".length).split(".");
    const otherKey = await signup({ ...e, SESSION_KEY: "o".repeat(64) } as Env, "other");
    const forgedExp = `hc=${user}.${Number(exp) + 86400}.${sig}`;
    const forgedUser = `hc=other.${exp}.${sig}`;
    for (const cookie of [undefined, "hc=", "hc=garbage", `hc=${KEY}`, otherKey, forgedExp, forgedUser]) {
      for (const path of ["/api/state", "/api/app/2026-11-26-acme/file/letter.en.pdf"]) {
        const res = await handle(req(path, { cookie }), e);
        assert.equal(res.status, 401, `${path} with ${String(cookie).slice(0, 24)}`);
        assert.doesNotMatch(await res.text(), /acme/);
      }
      const page = await handle(req("/", { cookie }), e);
      assert.equal(page.status, 302);
      assert.equal(page.headers.get("location"), "/login");
    }
  });

  it("fails closed when SESSION_KEY isn't set, even with an old cookie", async () => {
    const e = await seeded();
    const cookie = await signup(e);
    e.SESSION_KEY = undefined;
    assert.equal((await handle(req("/api/state", { cookie }), e)).status, 401);
    assert.equal((await handle(post("/api/login", { username: "owner", password: PASSWORD }), e)).status, 503);
  });

  it("signing out expires the cookie in this browser, and refuses another site", async () => {
    const e = await seeded();
    const cookie = await signup(e);
    const res = await handle(post("/api/logout", {}, { cookie }), e);
    assert.equal(res.status, 200);
    const set = res.headers.get("set-cookie") ?? "";
    for (const flag of [/^hc=;/, /Max-Age=0/, /Path=\//, /HttpOnly/, /Secure/]) assert.match(set, flag);
    assert.equal((await handle(req("/api/dashboard", { cookie: cookieOf(set) }), e)).status, 401, "the cleared cookie opens nothing");
    assert.equal((await handle(post("/api/logout", {}, { origin: "https://evil.example" }), e)).status, 403);
    assert.equal((await handle(req("/api/logout", { cookie }), e)).status, 405);
  });

  it("is read-only: every other write gets 405, and there are no edit endpoints", async () => {
    const e = await seeded();
    const cookie = await signup(e);
    for (const [method, path] of [
      ["POST", "/api/state"],
      ["PUT", "/api/state"],
      ["DELETE", "/api/state"],
      ["POST", "/api/edit/event"],
      ["POST", "/api/app/2026-11-26-acme/outcome"],
      ["POST", "/api/push/state"],
      ["GET", "/api/push/state"],
      ["GET", "/api/push/invite"],
      ["GET", "/api/login"],
      ["GET", "/api/signup"],
      ["POST", "/login"],
      ["POST", "/invite"],
    ]) {
      const res = await handle(req(path, { method, token: TOKEN, cookie, body: method === "GET" ? undefined : "{}" }), e);
      assert.equal(res.status, 405, `${method} ${path}`);
    }
    assert.equal((await handle(req("/api/edit/event", { cookie }), e)).status, 404);
  });

  it("serves the app shell to a signed-in visitor, with the security headers", async () => {
    const e = await seeded();
    const res = await handle(req("/", { cookie: await signup(e) }), e);
    assert.equal(res.status, 200);
    assert.equal(res.headers.get("x-frame-options"), "DENY");
    assert.equal(res.headers.get("cache-control"), "no-store");
    assert.match(await res.text(), /app/);
  });
});
