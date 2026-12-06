/**
 * A software passkey for tests: an ES256 key pair that answers WebAuthn registration and authentication
 * options the way a platform authenticator does, with "none" attestation. It builds the same bytes a
 * browser would hand to `@simplewebauthn/browser` (clientDataJSON, authenticatorData, a CBOR attestation
 * object with a COSE key, a DER signature), so the server side runs unmodified. `synced` makes it behave
 * like a platform passkey (backed up, counter stays 0); without it, like a security key.
 */

const enc = new TextEncoder();

export const b64url = (bytes: Uint8Array) => Buffer.from(bytes).toString("base64url");
const fromB64url = (s: string) => new Uint8Array(Buffer.from(s, "base64url"));
const sha256 = async (data: Uint8Array) => new Uint8Array(await crypto.subtle.digest("SHA-256", data));
const concat = (...parts: Uint8Array[]) => {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let i = 0;
  for (const p of parts) {
    out.set(p, i);
    i += p.length;
  }
  return out;
};

// ── CBOR, only what an attestation object needs ─────────────────────────────

type Cbor = number | string | Uint8Array | Map<number | string, Cbor>;

function head(major: number, n: number): Uint8Array {
  if (n < 24) return Uint8Array.of((major << 5) | n);
  if (n < 0x100) return Uint8Array.of((major << 5) | 24, n);
  if (n < 0x10000) return Uint8Array.of((major << 5) | 25, n >> 8, n & 0xff);
  return Uint8Array.of((major << 5) | 26, n >>> 24, (n >> 16) & 0xff, (n >> 8) & 0xff, n & 0xff);
}

export function cbor(v: Cbor): Uint8Array {
  if (typeof v === "number") return v >= 0 ? head(0, v) : head(1, -1 - v);
  if (typeof v === "string") {
    const b = enc.encode(v);
    return concat(head(3, b.length), b);
  }
  if (v instanceof Uint8Array) return concat(head(2, v.length), v);
  const parts: Uint8Array[] = [head(5, v.size)];
  for (const [k, val] of v) parts.push(cbor(k), cbor(val));
  return concat(...parts);
}

// ── DER, for the ECDSA signature ────────────────────────────────────────────

function derInt(b: Uint8Array): Uint8Array {
  let i = 0;
  while (i < b.length - 1 && b[i] === 0) i++;
  let v = b.slice(i);
  if (v[0] & 0x80) v = concat(Uint8Array.of(0), v);
  return concat(Uint8Array.of(0x02, v.length), v);
}

/** WebCrypto signs ECDSA as r‖s; WebAuthn wants an ASN.1 DER sequence. */
function derSignature(raw: Uint8Array): Uint8Array {
  const body = concat(derInt(raw.slice(0, 32)), derInt(raw.slice(32)));
  return concat(Uint8Array.of(0x30, body.length), body);
}

// ── the authenticator ───────────────────────────────────────────────────────

const UP = 0x01, UV = 0x04, BE = 0x08, BS = 0x10, AT = 0x40;

interface RegistrationOptions {
  challenge: string;
  rp: { id?: string };
  user: { id: string };
}
interface AuthenticationOptions {
  challenge: string;
  rpId?: string;
}

export class SoftPasskey {
  readonly id = crypto.getRandomValues(new Uint8Array(16));
  counter = 0;
  userHandle = "";
  readonly origin: string;
  /** How much the signature counter moves per sign-in: 1 for a security key, 0 for a synced passkey. */
  readonly counterStep: number;
  private keys!: CryptoKeyPair;
  constructor(origin: string, opts: { synced?: boolean } = {}) {
    this.origin = origin;
    this.counterStep = opts.synced ? 0 : 1;
  }

  /** Backup eligible and backed up: what a synced passkey reports. */
  private backup(): number {
    return this.counterStep === 0 ? BE | BS : 0;
  }

  private async authData(rpId: string, flags: number, attested?: Uint8Array): Promise<Uint8Array> {
    const count = Uint8Array.of(this.counter >>> 24, (this.counter >> 16) & 0xff, (this.counter >> 8) & 0xff, this.counter & 0xff);
    return concat(await sha256(enc.encode(rpId)), Uint8Array.of(flags), count, attested ?? new Uint8Array());
  }

  private clientData(type: string, challenge: string): Uint8Array {
    return enc.encode(JSON.stringify({ type, challenge, origin: this.origin, crossOrigin: false }));
  }

  /** What `navigator.credentials.create()` returns, as JSON. */
  async register(options: RegistrationOptions) {
    this.keys = (await crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, true, ["sign", "verify"])) as CryptoKeyPair;
    const jwk = await crypto.subtle.exportKey("jwk", this.keys.publicKey);
    const cose = cbor(new Map<number, Cbor>([[1, 2], [3, -7], [-1, 1], [-2, fromB64url(jwk.x!)], [-3, fromB64url(jwk.y!)]]));
    const attested = concat(new Uint8Array(16), Uint8Array.of(0, this.id.length), this.id, cose);
    const rpId = options.rp.id ?? new URL(this.origin).hostname;
    const authData = await this.authData(rpId, UP | UV | this.backup() | AT, attested);
    this.userHandle = options.user.id;
    return {
      id: b64url(this.id),
      rawId: b64url(this.id),
      type: "public-key" as const,
      authenticatorAttachment: "platform" as const,
      clientExtensionResults: {},
      response: {
        clientDataJSON: b64url(this.clientData("webauthn.create", options.challenge)),
        attestationObject: b64url(cbor(new Map<string, Cbor>([["fmt", "none"], ["attStmt", new Map()], ["authData", authData]]))),
        transports: ["internal" as const],
      },
    };
  }

  /** What `navigator.credentials.get()` returns, as JSON. */
  async authenticate(options: AuthenticationOptions) {
    this.counter += this.counterStep;
    const rpId = options.rpId ?? new URL(this.origin).hostname;
    const authData = await this.authData(rpId, UP | UV | this.backup());
    const clientData = this.clientData("webauthn.get", options.challenge);
    const raw = new Uint8Array(await crypto.subtle.sign({ name: "ECDSA", hash: "SHA-256" }, this.keys.privateKey, concat(authData, await sha256(clientData))));
    return {
      id: b64url(this.id),
      rawId: b64url(this.id),
      type: "public-key" as const,
      authenticatorAttachment: "platform" as const,
      clientExtensionResults: {},
      response: {
        clientDataJSON: b64url(clientData),
        authenticatorData: b64url(authData),
        signature: b64url(derSignature(raw)),
        userHandle: this.userHandle,
      },
    };
  }
}
