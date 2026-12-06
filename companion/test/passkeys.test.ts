// Passkeys in the Worker (task 6.7, spec companion-site "Invite then passkey" and "Password fallback is
// rate-limited"): the browser's side is the software passkey in authenticator.ts, the server's is the
// Worker as deployed.
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { describe, it } from "node:test";
import { type Env, handle } from "../src/app.ts";
import { SoftPasskey } from "./authenticator.ts";
import { cookieOf, env, type FakeKV, invite, PASSWORD, post, req, seeded, setAccount } from "./harness.ts";

const ORIGIN = "https://dash.example";
type E = Env & { STATE: FakeKV };

async function json<T = Record<string, unknown>>(res: Response): Promise<T> {
  return (await res.json()) as T;
}

/** The invite page's passkey button: options, the authenticator, then the account. */
async function registerPasskey(e: E, key: SoftPasskey, opts: { username?: string; password?: string; code?: string } = {}) {
  const code = opts.code ?? (await invite(e));
  const username = opts.username ?? "owner";
  const options = await handle(post("/api/passkey/register/options", { code, username }), e);
  assert.equal(options.status, 200, await options.clone().text());
  const response = await key.register(await json(options));
  return handle(post("/api/passkey/register", { code, username, password: opts.password, response }), e);
}

/** The sign-in page's passkey button. */
async function passkeyLogin(e: E, key: SoftPasskey) {
  const options = await handle(post("/api/passkey/login/options", {}), e);
  assert.equal(options.status, 200);
  return handle(post("/api/passkey/login", { response: await key.authenticate(await json(options)) }), e);
}

const account = (e: E, user = "owner") => JSON.parse(e.STATE.data.get(`user:${user}`)!.value as string);
const opens = async (e: E, res: Response) => (await handle(req("/api/dashboard", { cookie: cookieOf(res.headers.get("set-cookie") ?? "") }), e)).status;

describe("passkey sign-up", () => {
  it("an invite registers a passkey once, stores no password and opens the dashboard", async () => {
    const e = await seeded();
    const code = await invite(e);
    const res = await registerPasskey(e, new SoftPasskey(ORIGIN, { synced: true }), { code });
    assert.equal(res.status, 200, await res.clone().text());
    assert.match(res.headers.get("set-cookie") ?? "", /^hc=owner\..*HttpOnly; Secure; SameSite=Lax$/);
    assert.equal(await opens(e, res), 200);
    const stored = account(e);
    assert.equal(stored.passkeys.length, 1);
    assert.equal(stored.passkeys[0].backedUp, true);
    assert.equal(stored.hash, undefined, "no password unless one was given");
    const again = await handle(post("/api/passkey/register/options", { code, username: "other" }), e);
    assert.equal(again.status, 401, "the invite is spent");
  });

  it("asking for options writes nothing and needs a live invite and a valid username", async () => {
    const e = await seeded();
    const code = await invite(e);
    const before = e.STATE.writes;
    assert.equal((await handle(post("/api/passkey/register/options", { code: "made-up", username: "owner" }), e)).status, 401);
    assert.equal((await handle(post("/api/passkey/register/options", { code, username: "no spaces" }), e)).status, 400);
    assert.equal((await handle(post("/api/passkey/register/options", { code, username: "owner" }), e)).status, 200);
    assert.equal((await handle(post("/api/passkey/login/options", {}), e)).status, 200);
    assert.equal(e.STATE.writes, before, "options are stateless: anyone can ask, so they can't cost KV writes");
    assert.equal((await handle(post("/api/passkey/register/options", { code, username: "owner" }, { origin: "https://evil.example" }), e)).status, 403);
  });

  it("can set a password as a fallback, which then signs in and is rate-limited", async () => {
    const e = await seeded();
    const res = await registerPasskey(e, new SoftPasskey(ORIGIN), { password: PASSWORD });
    assert.equal(res.status, 200);
    assert.doesNotMatch(e.STATE.data.get("user:owner")!.value as string, new RegExp(PASSWORD));
    assert.equal((await handle(post("/api/login", { username: "owner", password: PASSWORD }), e)).status, 200);
    for (let i = 0; i < 5; i++) assert.equal((await handle(post("/api/login", { username: "owner", password: "wrong password!!" }), e)).status, 401);
    assert.equal((await handle(post("/api/login", { username: "owner", password: PASSWORD }), e)).status, 429, "locked even with the right password");
  });

  it("refuses a short fallback password without spending the invite", async () => {
    const e = await seeded();
    const code = await invite(e);
    const res = await registerPasskey(e, new SoftPasskey(ORIGIN), { code, password: "short" });
    assert.equal(res.status, 400);
    assert.equal((await registerPasskey(e, new SoftPasskey(ORIGIN), { code })).status, 200);
  });

  it("refuses a passkey made for another site, for another username, or with an expired challenge", async () => {
    const e = await seeded();
    const code = await invite(e);
    assert.equal((await registerPasskey(e, new SoftPasskey("https://evil.example"), { code })).status, 400);

    // options asked for one username, the account claimed for another
    const options = await json(await handle(post("/api/passkey/register/options", { code, username: "owner" }), e));
    const response = await new SoftPasskey(ORIGIN).register(options as never);
    assert.equal((await handle(post("/api/passkey/register", { code, username: "intruder", response }), e)).status, 400);

    // a challenge from the sign-in options can't register
    const login = await json(await handle(post("/api/passkey/login/options", {}), e));
    const swapped = await new SoftPasskey(ORIGIN).register({ ...(options as object), challenge: login.challenge } as never);
    assert.equal((await handle(post("/api/passkey/register", { code, username: "owner", response: swapped }), e)).status, 400);

    const late = await new SoftPasskey(ORIGIN).register(options as never);
    const now = Date.now;
    Date.now = () => now() + 301_000;
    try {
      const res = await handle(post("/api/passkey/register", { code, username: "owner", response: late }), e);
      assert.equal(res.status, 400);
      assert.match((await json<{ error: string }>(res)).error, /^the passkey request expired/, "a sentence, not the library's message");
    } finally {
      Date.now = now;
    }
    assert.ok(e.STATE.data.has(`invite:${createHash("sha256").update(code).digest("hex")}`), "nothing spent the invite");
  });
});

describe("passkey sign-in", () => {
  it("signs in with no username typed, and a synced passkey costs no KV write", async () => {
    const e = await seeded();
    const key = new SoftPasskey(ORIGIN, { synced: true });
    await registerPasskey(e, key);
    const before = e.STATE.writes;
    const res = await passkeyLogin(e, key);
    assert.equal(res.status, 200, await res.clone().text());
    assert.equal(await opens(e, res), 200);
    assert.equal(e.STATE.writes, before);
  });

  it("keeps a security key's counter, and refuses the same assertion twice", async () => {
    const e = await seeded();
    const key = new SoftPasskey(ORIGIN);
    await registerPasskey(e, key);
    const options = await json(await handle(post("/api/passkey/login/options", {}), e));
    const response = await key.authenticate(options as never);
    assert.equal((await handle(post("/api/passkey/login", { response }), e)).status, 200);
    assert.equal(account(e).passkeys[0].counter, 1);
    assert.equal((await handle(post("/api/passkey/login", { response }), e)).status, 401, "a replay doesn't move the counter");
  });

  it("refuses an unknown passkey, a forged signature and a made-up challenge", async () => {
    const e = await seeded();
    const key = new SoftPasskey(ORIGIN, { synced: true });
    await registerPasskey(e, key);
    const stranger = new SoftPasskey(ORIGIN, { synced: true });
    await stranger.register({ challenge: "AAAA", rp: { id: "dash.example" }, user: { id: Buffer.from("owner").toString("base64url") } });
    const res = await passkeyLogin(e, stranger);
    assert.equal(res.status, 401);
    assert.match((await json<{ error: string }>(res)).error, /isn't one of this site's/);

    const options = await json(await handle(post("/api/passkey/login/options", {}), e));
    const forged = await key.authenticate(options as never);
    forged.response.signature = forged.response.signature.slice(0, -4) + "AAAA";
    assert.equal((await handle(post("/api/passkey/login", { response: forged }), e)).status, 401);

    const madeUp = await key.authenticate({ challenge: Buffer.alloc(52, 7).toString("base64url") });
    assert.equal((await handle(post("/api/passkey/login", { response: madeUp }), e)).status, 401);
  });

  it("an expired account can't sign in with its passkey, and a renewal replaces passkeys and password", async () => {
    const e = await seeded();
    const old = new SoftPasskey(ORIGIN, { synced: true });
    const first = await registerPasskey(e, old, { password: PASSWORD });
    setAccount(e, "owner", { expiresAt: Math.floor(Date.now() / 1000) - 1 });
    const expired = await passkeyLogin(e, old);
    assert.equal(expired.status, 403);
    assert.match((await json<{ error: string }>(expired)).error, /expired.*new invite/);

    const fresh = new SoftPasskey(ORIGIN, { synced: true });
    const renewed = await registerPasskey(e, fresh);
    assert.equal(renewed.status, 200);
    assert.equal(await opens(e, first), 401, "sessions from before end");
    assert.equal((await passkeyLogin(e, old)).status, 401, "the old passkey is gone");
    assert.equal((await handle(post("/api/login", { username: "owner", password: PASSWORD }), e)).status, 401, "so is the old password");
    assert.equal((await passkeyLogin(e, fresh)).status, 200);
  });

  it("a password sign-in on a passkey-only account is refused like a wrong one, and counts nothing", async () => {
    const e = await seeded();
    await registerPasskey(e, new SoftPasskey(ORIGIN));
    const res = await handle(post("/api/login", { username: "owner", password: PASSWORD }), e);
    assert.equal(res.status, 401);
    assert.equal(e.STATE.data.has("fail:owner"), false);
  });

  it("the passkey routes are POST only and fail closed without SESSION_KEY", async () => {
    const e = await seeded();
    for (const path of ["/api/passkey/register/options", "/api/passkey/register", "/api/passkey/login/options", "/api/passkey/login"]) {
      assert.equal((await handle(req(path), e)).status, 405, path);
    }
    const bare = env();
    bare.SESSION_KEY = undefined;
    assert.equal((await handle(post("/api/passkey/login/options", {}), bare)).status, 503);
    assert.equal((await handle(post("/api/passkey/register/options", { code: await invite(bare), username: "owner" }), bare)).status, 503);
  });
});

describe("sign-in pages", () => {
  it("offer the passkey first, keep the password, and announce what happens", async () => {
    const e = env();
    const login = await (await handle(req("/login"), e)).text();
    assert.match(login, /Sign in with a passkey/);
    assert.match(login, /autocomplete="current-password"/);
    const inv = await (await handle(req("/invite"), e)).text();
    for (const html of [login, inv]) {
      // Progress is polite, errors are an alert; both regions exist before anything is said.
      assert.match(html, /<p id="s" role="status" aria-live="polite"><\/p>\s*<p id="e" role="alert"><\/p>/);
      // The browser's validation bubbles are off: every check ends as a sentence in the alert.
      assert.match(html, /<form id="f" novalidate>/);
      // A busy button is aria-disabled, so it keeps the focus.
      assert.doesNotMatch(html, /(?<!aria-)disabled=|\.disabled=/);
      assert.doesNotMatch(html, /reportValidity/);
    }
    assert.match(inv, /Create a passkey/);
    assert.match(inv, /Use only a password/);
    assert.match(inv, /Password \(optional\)/);
  });
});
