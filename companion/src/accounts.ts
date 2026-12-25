// Accounts, sessions, invites and the password fallback.
//
// No Cloudflare Access (it needs a card on file). `halcyon invite` makes a random code and sends only its
// SHA-256 here; the code itself goes to whoever ran it, as `/invite#<code>`. Opening it lets them pick a
// username and register a passkey (passkeys.ts), with a password as an optional fallback, or set only a
// password on a browser that can't make passkeys. The account (`user:<name>` in KV) lasts ACCOUNT_DAYS;
// a new invite renews it, and a renewal replaces the passkeys and the password: the invite is also how
// you lock out a lost device.
//
// The cookie is `<name>.<exp>.<HMAC(SESSION_KEY, name, account version, exp)>`, checked against the
// stored account on every request, so a renewal or an expiry ends old sessions.

import type { Env } from "./env.ts";
import { asText, DAY, error, hexBytes, hmacKey, json, keyUsable, nowSeconds, randomHex, readJson, sameOrigin, secretMatches, sha256Hex, toHex } from "./http.ts";

const COOKIE = "hc";
export const ACCOUNT_DAYS = 30;
export const INVITE_DAYS = 7;
/** PBKDF2 rounds. Workers Free allows 10 ms of CPU a request; this stays well inside it. The hash only
 *  matters if KV leaks, which takes the Cloudflare account; online guessing is capped by MAX_FAILS. */
const PBKDF2_ROUNDS = 20_000;
const MAX_FAILS = 5;
const LOCK_SECONDS = 3600;
export const USERNAME = /^[a-z0-9_-]{3,32}$/;
export const MIN_PASSWORD = 12;
const MAX_PASSWORD = 256;
const SHA256 = /^[0-9a-f]{64}$/;

export interface Passkey {
  /** The credential id, base64url. */
  id: string;
  /** The COSE public key, base64url. */
  publicKey: string;
  counter: number;
  transports?: string[];
  /** Synced by the platform (iCloud Keychain, Google Password Manager…) rather than bound to one device. */
  backedUp?: boolean;
  createdAt: string;
}

export interface Account {
  /** The password fallback; all three are absent when the account has passkeys only. */
  salt?: string;
  hash?: string;
  rounds?: number;
  passkeys?: Passkey[];
  /** Changes on every renewal, so earlier cookies stop working. */
  version: string;
  createdAt: string;
  /** Unix seconds. */
  expiresAt: number;
}

const sessionMessage = (user: string, version: string, exp: number) => new TextEncoder().encode(`halcyon:v1:${COOKIE}:${user}:${version}:${exp}`);

export async function readAccount(env: Env, user: string): Promise<Account | null> {
  return USERNAME.test(user) ? await env.STATE.get<Account>(`user:${user}`, "json") : null;
}

/** Kept a further ACCOUNT_DAYS after it lapses, so sign-in can say "expired" instead of "wrong". */
export async function writeAccount(env: Env, user: string, account: Account): Promise<void> {
  await env.STATE.put(`user:${user}`, JSON.stringify(account), { expiration: account.expiresAt + ACCOUNT_DAYS * DAY });
}

export async function sessionCookie(env: Env, user: string, account: Account): Promise<string> {
  const exp = account.expiresAt;
  const sig = new Uint8Array(await crypto.subtle.sign("HMAC", await hmacKey(env.SESSION_KEY!), sessionMessage(user, account.version, exp)));
  return `${COOKIE}=${user}.${exp}.${toHex(sig)}; Max-Age=${Math.max(0, exp - nowSeconds())}; Path=/; HttpOnly; Secure; SameSite=Lax`;
}

/** The answer to a successful sign-in or sign-up: the session cookie, and when the account ends. */
export async function signedIn(env: Env, user: string, account: Account): Promise<Response> {
  return json(200, { ok: true, username: user, expiresAt: new Date(account.expiresAt * 1000).toISOString() }, { "set-cookie": await sessionCookie(env, user, account) });
}

/** The signed-in username, or null. Needs SESSION_KEY, an unexpired cookie, and the same live account. */
export async function verifySession(request: Request, env: Env): Promise<string | null> {
  if (!keyUsable(env.SESSION_KEY)) return null;
  const raw = (request.headers.get("cookie") ?? "").split(/;\s*/).find((c) => c.startsWith(`${COOKIE}=`));
  const m = raw && /^([a-z0-9_-]{3,32})\.(\d{1,12})\.([0-9a-f]{64})$/.exec(raw.slice(COOKIE.length + 1));
  if (!m) return null;
  const [, user, expText, sigHex] = m;
  const exp = Number(expText);
  if (exp <= nowSeconds()) return null;
  const account = await readAccount(env, user);
  if (!account || account.expiresAt <= nowSeconds() || account.expiresAt !== exp) return null;
  try {
    const ok = await crypto.subtle.verify("HMAC", await hmacKey(env.SESSION_KEY), hexBytes(sigHex)!, sessionMessage(user, account.version, exp));
    return ok ? user : null;
  } catch {
    return null;
  }
}

export const expiredMessage = (account: Account) =>
  `this account expired on ${new Date(account.expiresAt * 1000).toISOString().slice(0, 10)}; open a new invite link to renew it`;

// ── passwords ───────────────────────────────────────────────────────────────

async function passwordHash(password: string, saltHex: string, rounds: number): Promise<string> {
  const material = await crypto.subtle.importKey("raw", new TextEncoder().encode(password), "PBKDF2", false, ["deriveBits"]);
  const bits = await crypto.subtle.deriveBits({ name: "PBKDF2", hash: "SHA-256", salt: hexBytes(saltHex)!, iterations: rounds }, material, 256);
  return toHex(new Uint8Array(bits));
}

/** A password from a request body: absent is fine when `optional`, too short never is. */
export function passwordField(body: Record<string, unknown> | null, optional: boolean): { password?: string; problem?: string } {
  const raw = body?.password;
  if ((raw === undefined || raw === null || raw === "") && optional) return {};
  const password = asText(raw, MAX_PASSWORD);
  if (!password || password.length < MIN_PASSWORD) return { problem: `password: at least ${MIN_PASSWORD} characters` };
  return { password };
}

// ── invites ─────────────────────────────────────────────────────────────────

/** `PUT /api/push/invite` from `halcyon invite`: store the code's hash for INVITE_DAYS. The code never comes here. */
export async function pushInvite(request: Request, env: Env): Promise<Response> {
  const hash = asText((await readJson(request))?.hash, 64);
  if (!hash || !SHA256.test(hash)) return error(400, 'send {"hash": "<sha256 of the code>"}');
  const expiresAt = nowSeconds() + INVITE_DAYS * DAY;
  await env.STATE.put(`invite:${hash}`, JSON.stringify({ createdAt: new Date().toISOString() }), { expiration: expiresAt });
  return json(200, { ok: true, expiresAt: new Date(expiresAt * 1000).toISOString() });
}

export interface InviteRequest {
  inviteKey: string;
  user: string;
  body: Record<string, unknown> | null;
}

/** The checks every invite route shares: origin, SESSION_KEY, a live invite and a valid username. The
 *  invite is only read here; `openAccount` spends it. */
export async function inviteRequest(request: Request, env: Env): Promise<InviteRequest | Response> {
  if (!sameOrigin(request)) return error(403, "wrong origin");
  if (!keyUsable(env.SESSION_KEY)) return error(503, "SESSION_KEY is not set");
  const body = await readJson(request);
  const code = asText(body?.code, 256)?.trim();
  const user = asText(body?.username, 64)?.trim().toLowerCase();
  if (!code) return error(400, "the invite code is missing");
  const inviteKey = `invite:${await sha256Hex(new TextEncoder().encode(code))}`;
  if (!(await env.STATE.get(inviteKey))) return error(401, "this invite is used, expired or wrong");
  if (!user || !USERNAME.test(user)) return error(400, "username: 3–32 characters, a–z, 0–9, _ or -");
  return { inviteKey, user, body };
}

/** Spend the invite and create the account, or renew it: new version, new credentials, ACCOUNT_DAYS more. */
export async function openAccount(env: Env, invite: InviteRequest, creds: { password?: string; passkey?: Passkey }): Promise<Response> {
  // Spend the invite first, so a failure below can't leave it reusable.
  await env.STATE.delete(invite.inviteKey);
  const account: Account = { version: randomHex(8), createdAt: new Date().toISOString(), expiresAt: nowSeconds() + ACCOUNT_DAYS * DAY };
  if (creds.password) {
    account.salt = randomHex(16);
    account.rounds = PBKDF2_ROUNDS;
    account.hash = await passwordHash(creds.password, account.salt, PBKDF2_ROUNDS);
  }
  if (creds.passkey) account.passkeys = [creds.passkey];
  await writeAccount(env, invite.user, account);
  await env.STATE.delete(`fail:${invite.user}`);
  return signedIn(env, invite.user, account);
}

/** `POST /api/signup`: an account with a password only, for a browser that can't make a passkey. */
export async function signup(request: Request, env: Env): Promise<Response> {
  const invite = await inviteRequest(request, env);
  if (invite instanceof Response) return invite;
  const { password, problem } = passwordField(invite.body, false);
  if (problem) return error(400, problem);
  return openAccount(env, invite, { password });
}

/** `POST /api/logout`: signs this browser out by expiring its cookie. The cookie is checked against the
 *  account on every request but not stored, so this ends this browser's session only; renewing the
 *  account with a new invite ends every session at once. */
export async function logout(request: Request): Promise<Response> {
  if (!sameOrigin(request)) return error(403, "wrong origin");
  return json(200, { ok: true }, { "set-cookie": `${COOKIE}=; Max-Age=0; Path=/; HttpOnly; Secure; SameSite=Lax` });
}

/** `POST /api/login`, the password fallback. Wrong tries are counted per account that has a password, and
 *  lock it for an hour after MAX_FAILS. */
export async function login(request: Request, env: Env): Promise<Response> {
  if (!sameOrigin(request)) return error(403, "wrong origin");
  if (!keyUsable(env.SESSION_KEY)) return error(503, "SESSION_KEY is not set");
  const body = await readJson(request);
  const user = asText(body?.username, 64)?.trim().toLowerCase() ?? "";
  const password = asText(body?.password, MAX_PASSWORD);
  const account = password ? await readAccount(env, user) : null;
  if (!account?.hash || !account.salt || !account.rounds || !password) return error(401, "wrong username or password");
  const fails = Number((await env.STATE.get(`fail:${user}`)) ?? 0);
  if (fails >= MAX_FAILS) return error(429, "too many wrong tries; wait an hour");
  if (!(await secretMatches(await passwordHash(password, account.salt, account.rounds), account.hash))) {
    await env.STATE.put(`fail:${user}`, String(fails + 1), { expirationTtl: LOCK_SECONDS });
    return error(401, "wrong username or password");
  }
  if (fails) await env.STATE.delete(`fail:${user}`);
  if (account.expiresAt <= nowSeconds()) return error(403, expiredMessage(account));
  return signedIn(env, user, account);
}
