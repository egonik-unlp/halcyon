// Passkeys (WebAuthn), spec companion-site "Invite then passkey", design D22 and the 6.6 spike.
//
// - `POST /api/passkey/register/options` {code, username} and `POST /api/passkey/register` {code, username,
//   password?, response}: with a live invite, create a passkey and open (or renew) the account.
// - `POST /api/passkey/login/options` {} and `POST /api/passkey/login` {response}: sign in with a
//   discoverable passkey, no username typed. The passkey's user handle is the username.
//
// Challenges are stateless: nonce ‖ expiry ‖ HMAC(SESSION_KEY, purpose, user, nonce, expiry). The options
// routes, which anyone can call, write nothing to KV, so they can't spend the free plan's daily writes.
// What stops reuse: at registration the invite is spent; at sign-in the challenge lasts CHALLENGE_SECONDS
// and a device-bound passkey's counter must go up. (Synced passkeys keep the counter at 0.)
//
// The library is imported statically on purpose: evaluating it costs ~70 ms of CPU, which counts toward
// the Worker's 1 s startup limit and not toward the 10 ms a request gets on Workers Free (6.6).

import {
  generateAuthenticationOptions,
  generateRegistrationOptions,
  verifyAuthenticationResponse,
  verifyRegistrationResponse,
  type AuthenticationResponseJSON,
  type RegistrationResponseJSON,
} from "@simplewebauthn/server";
import { type Account, expiredMessage, inviteRequest, openAccount, type Passkey, passwordField, readAccount, signedIn, USERNAME, writeAccount } from "./accounts.ts";
import type { Env } from "./env.ts";
import { b64url, error, fromB64url, hmacKey, json, keyUsable, nowSeconds, readJson, sameOrigin } from "./http.ts";

const CHALLENGE_SECONDS = 300;
/** ES256, Ed25519, RS256: what platform authenticators and security keys make. */
const ALGORITHMS = [-7, -8, -257];
const RP_NAME = "halcyon";

type Purpose = "register" | "login";

const challengeMessage = (purpose: Purpose, user: string, nonce: Uint8Array, exp: number) =>
  new TextEncoder().encode(`halcyon:v1:webauthn:${purpose}:${user}:${b64url(nonce)}:${exp}`);

async function makeChallenge(env: Env, purpose: Purpose, user: string): Promise<Uint8Array<ArrayBuffer>> {
  const nonce = crypto.getRandomValues(new Uint8Array(16));
  const exp = nowSeconds() + CHALLENGE_SECONDS;
  const mac = new Uint8Array(await crypto.subtle.sign("HMAC", await hmacKey(env.SESSION_KEY!), challengeMessage(purpose, user, nonce, exp)));
  const out = new Uint8Array(16 + 4 + mac.length);
  out.set(nonce, 0);
  new DataView(out.buffer).setUint32(16, exp);
  out.set(mac, 20);
  return out;
}

/** The check handed to the library as `expectedChallenge`: ours, for this purpose and user, not expired. */
function challengeCheck(env: Env, purpose: Purpose, user: string) {
  return async (challenge: string): Promise<boolean> => {
    const b = fromB64url(challenge);
    if (!b || b.length !== 52) return false;
    const exp = new DataView(b.buffer, b.byteOffset).getUint32(16);
    if (exp <= nowSeconds()) return false;
    return crypto.subtle.verify("HMAC", await hmacKey(env.SESSION_KEY!), b.slice(20), challengeMessage(purpose, user, b.slice(0, 16), exp));
  };
}

const rp = (request: Request) => {
  const url = new URL(request.url);
  return { rpID: url.hostname, origin: url.origin };
};

/** The library's reason, as the sign-in page should say it. */
function why(e: unknown): string {
  const m = e instanceof Error ? e.message : "";
  if (/challenge/i.test(m)) return "the passkey request expired or came from an old page; try again";
  if (/origin|RP ID/i.test(m)) return "that passkey belongs to another site";
  if (/counter/i.test(m)) return "that passkey signature was already used; try again";
  if (/user verification/i.test(m)) return "the passkey has to check it's you (fingerprint, face or PIN)";
  return "the passkey didn't check out";
}

function guard(request: Request, env: Env): Response | null {
  if (!sameOrigin(request)) return error(403, "wrong origin");
  if (!keyUsable(env.SESSION_KEY)) return error(503, "SESSION_KEY is not set");
  return null;
}

/** `POST /api/passkey/register/options`: the options for `navigator.credentials.create()`. */
export async function registerOptions(request: Request, env: Env): Promise<Response> {
  const invite = await inviteRequest(request, env);
  if (invite instanceof Response) return invite;
  const options = await generateRegistrationOptions({
    rpName: RP_NAME,
    rpID: rp(request).rpID,
    userName: invite.user,
    userID: Uint8Array.from(new TextEncoder().encode(invite.user)),
    challenge: await makeChallenge(env, "register", invite.user),
    timeout: CHALLENGE_SECONDS * 1000,
    attestationType: "none",
    supportedAlgorithmIDs: ALGORITHMS,
    authenticatorSelection: { residentKey: "required", userVerification: "required" },
  });
  return json(200, options);
}

/** `POST /api/passkey/register`: check the new passkey, spend the invite, open the account. */
export async function register(request: Request, env: Env): Promise<Response> {
  const invite = await inviteRequest(request, env);
  if (invite instanceof Response) return invite;
  const { password, problem } = passwordField(invite.body, true);
  if (problem) return error(400, problem);
  const response = invite.body?.response as RegistrationResponseJSON | undefined;
  if (!response || typeof response !== "object") return error(400, "the passkey response is missing");
  const { rpID, origin } = rp(request);
  let verified;
  try {
    verified = await verifyRegistrationResponse({
      response,
      expectedChallenge: challengeCheck(env, "register", invite.user),
      expectedOrigin: origin,
      expectedRPID: rpID,
      requireUserVerification: true,
      supportedAlgorithmIDs: ALGORITHMS,
    });
  } catch (e) {
    return error(400, why(e));
  }
  if (!verified.verified || !verified.registrationInfo) return error(400, "the passkey didn't check out");
  const { credential, credentialBackedUp } = verified.registrationInfo;
  const passkey: Passkey = {
    id: credential.id,
    publicKey: b64url(credential.publicKey),
    counter: credential.counter,
    transports: credential.transports,
    backedUp: credentialBackedUp,
    createdAt: new Date().toISOString(),
  };
  return openAccount(env, invite, { password, passkey });
}

/** `POST /api/passkey/login/options`: the options for `navigator.credentials.get()`, any passkey of ours. */
export async function loginOptions(request: Request, env: Env): Promise<Response> {
  const refused = guard(request, env);
  if (refused) return refused;
  const options = await generateAuthenticationOptions({
    rpID: rp(request).rpID,
    challenge: await makeChallenge(env, "login", ""),
    timeout: CHALLENGE_SECONDS * 1000,
    userVerification: "required",
  });
  return json(200, options);
}

/** `POST /api/passkey/login`: find the account by the passkey's user handle, check the signature. */
export async function loginVerify(request: Request, env: Env): Promise<Response> {
  const refused = guard(request, env);
  if (refused) return refused;
  const response = (await readJson(request))?.response as AuthenticationResponseJSON | undefined;
  const handle = typeof response?.response?.userHandle === "string" ? fromB64url(response.response.userHandle) : null;
  const user = handle ? new TextDecoder().decode(handle) : "";
  const unknown = "this passkey isn't one of this site's; if you renewed the account, use the passkey made then";
  if (!response || typeof response.id !== "string" || !USERNAME.test(user)) return error(401, unknown);
  const account = await readAccount(env, user);
  // Look the credential up by its id first: the library would verify any key it's handed.
  const passkey = account?.passkeys?.find((p) => p.id === response.id);
  if (!account || !passkey) return error(401, unknown);
  const { rpID, origin } = rp(request);
  let result;
  try {
    result = await verifyAuthenticationResponse({
      response,
      expectedChallenge: challengeCheck(env, "login", ""),
      expectedOrigin: origin,
      expectedRPID: rpID,
      requireUserVerification: true,
      credential: { id: passkey.id, publicKey: fromB64url(passkey.publicKey)!, counter: passkey.counter, transports: passkey.transports as never },
    });
  } catch (e) {
    return error(401, why(e));
  }
  if (!result.verified) return error(401, "the passkey didn't check out");
  if (account.expiresAt <= nowSeconds()) return error(403, expiredMessage(account));
  // Only a device-bound passkey moves its counter; a synced one stays at 0 and costs no KV write.
  if (result.authenticationInfo.newCounter > passkey.counter) {
    passkey.counter = result.authenticationInfo.newCounter;
    await writeAccount(env, user, account satisfies Account);
  }
  return signedIn(env, user, account);
}
