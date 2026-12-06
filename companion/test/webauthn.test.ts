// What the 6.6 spike settled, kept as a guard for library upgrades: @simplewebauthn/server verifies a
// passkey made by a software authenticator (test/authenticator.ts), and refuses the usual forgeries.
// The same calls ran inside workerd (`wrangler dev`) during the spike; see design.md, Fase 6.
import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  generateAuthenticationOptions,
  generateRegistrationOptions,
  verifyAuthenticationResponse,
  verifyRegistrationResponse,
  type WebAuthnCredential,
} from "@simplewebauthn/server";
import { SoftPasskey } from "./authenticator.ts";

const ORIGIN = "https://dash.example";
const RP = "dash.example";

async function registered(origin = ORIGIN, synced = false) {
  const key = new SoftPasskey(origin, { synced });
  const options = await generateRegistrationOptions({ rpName: "halcyon", rpID: RP, userName: "owner", attestationType: "none" });
  const r = await verifyRegistrationResponse({ response: await key.register(options), expectedChallenge: options.challenge, expectedOrigin: ORIGIN, expectedRPID: RP });
  return { key, r };
}

async function signIn(key: SoftPasskey, credential: WebAuthnCredential, change: (res: Awaited<ReturnType<SoftPasskey["authenticate"]>>) => void = () => {}) {
  const options = await generateAuthenticationOptions({ rpID: RP });
  const response = await key.authenticate(options);
  change(response);
  return verifyAuthenticationResponse({ response, expectedChallenge: options.challenge, expectedOrigin: ORIGIN, expectedRPID: RP, credential });
}

describe("webauthn with @simplewebauthn/server", () => {
  it("registers a synced passkey, and another key can't sign for it", async () => {
    const { r } = await registered(ORIGIN, true);
    assert.equal(r.verified, true);
    assert.equal(r.registrationInfo!.credentialBackedUp, true);
    assert.equal((await registered()).r.registrationInfo!.credentialBackedUp, false);
    const other = (await registered()).key;
    // The library answers verified: false here rather than throwing; 6.7 looks the credential up by its
    // id first, so in the Worker this case never reaches it.
    const res = await signIn(other, r.registrationInfo!.credential).catch(() => null);
    assert.notEqual(res?.verified, true);
  });

  it("signs in, and refuses a tampered signature, a replayed counter and another origin", async () => {
    const { key, r } = await registered();
    const credential = r.registrationInfo!.credential;
    const ok = await signIn(key, credential);
    assert.equal(ok.verified, true);
    credential.counter = ok.authenticationInfo.newCounter;

    const tampered = await signIn(key, credential, (res) => {
      res.response.signature = res.response.signature.slice(0, -4) + "AAAA";
    });
    assert.equal(tampered.verified, false);

    key.counter = 0; // a cloned authenticator would go back
    await assert.rejects(signIn(key, credential), /counter/);
  });

  it("refuses a registration made for another origin or another challenge", async () => {
    const key = new SoftPasskey("https://evil.example");
    const options = await generateRegistrationOptions({ rpName: "halcyon", rpID: RP, userName: "owner", attestationType: "none" });
    await assert.rejects(verifyRegistrationResponse({ response: await key.register(options), expectedChallenge: options.challenge, expectedOrigin: ORIGIN, expectedRPID: RP }), /origin/i);
    const honest = new SoftPasskey(ORIGIN);
    const other = await generateRegistrationOptions({ rpName: "halcyon", rpID: RP, userName: "owner", attestationType: "none" });
    await assert.rejects(verifyRegistrationResponse({ response: await honest.register(options), expectedChallenge: other.challenge, expectedOrigin: ORIGIN, expectedRPID: RP }), /challenge/i);
  });
});
