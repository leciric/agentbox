// Signatures and proofs, all with WebCrypto.
//
// These kinds of compact JWS travel between the service, machines, hubs and
// devices (a hub gets relay requests and answers them as a machine does). Each names its kind in the protected header's typ, which is
// signed, so one can never be passed off as another:
//
//   agentbox-relay+jwt          the service to a machine (Ed25519, SIGNING_KEY)
//   agentbox-machine-reply+jwt  a machine's answer to that (its Ed25519 key)
//   agentbox-machine-auth+jwt   a machine's own request to the service
//   agentbox-hub-auth+jwt       a registered hub's own request to the service
//   dpop+jwt                    a device's proof of its key (ES256, RFC 9449)
//
// internal/connect in the Go module implements the machine's side of the
// same formats; keep the two in step.

export const TYP_RELAY = 'agentbox-relay+jwt';
export const TYP_REPLY = 'agentbox-machine-reply+jwt';
export const TYP_MACHINE_AUTH = 'agentbox-machine-auth+jwt';
export const TYP_HUB_AUTH = 'agentbox-hub-auth+jwt';
export const TYP_DPOP = 'dpop+jwt';

// How far a proof's iat may be from the service's clock, in seconds.
export const CLOCK_SKEW = 60;
// The longest a relay request may live (exp - iat).
export const RELAY_TTL = 60;

const enc = new TextEncoder();
const dec = new TextDecoder();

export function b64url(bytes: ArrayBuffer | Uint8Array): string {
  const b = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  let s = '';
  for (const c of b) s += String.fromCharCode(c);
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

export function fromB64url(s: string): Uint8Array {
  if (!/^[A-Za-z0-9_-]*$/.test(s)) throw new Error('not base64url');
  const pad = s.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((s.length + 3) % 4);
  const bin = atob(pad);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

export function randomToken(bytes = 32): string {
  return b64url(crypto.getRandomValues(new Uint8Array(bytes)));
}

// randomId is lower-case letters and digits, for ids that go in hostnames.
export function randomId(len = 10): string {
  const alphabet = 'abcdefghijkmnpqrstuvwxyz23456789';
  const b = crypto.getRandomValues(new Uint8Array(len));
  return Array.from(b, (x) => alphabet[x % alphabet.length]).join('');
}

// userCode is what a person compares between their terminal and the page:
// eight letters with no 0/O or 1/I, as ABCD-EFGH.
export function userCode(): string {
  const alphabet = 'BCDFGHJKLMNPQRSTVWXZ23456789';
  const b = crypto.getRandomValues(new Uint8Array(8));
  const s = Array.from(b, (x) => alphabet[x % alphabet.length]).join('');
  return `${s.slice(0, 4)}-${s.slice(4)}`;
}

export async function sha256(s: string): Promise<string> {
  return b64url(await crypto.subtle.digest('SHA-256', enc.encode(s)));
}

// pkceS256 is the code_challenge of a verifier (RFC 7636).
export const pkceS256 = sha256;

export function timingSafeEqual(a: string, b: string): boolean {
  if (a.length !== b.length) return false;
  let d = 0;
  for (let i = 0; i < a.length; i++) d |= a.charCodeAt(i) ^ b.charCodeAt(i);
  return d === 0;
}

export interface JWS {
  header: Record<string, unknown>;
  payload: Record<string, unknown>;
  signingInput: Uint8Array;
  signature: Uint8Array;
}

export function parseJWS(compact: string): JWS {
  const parts = compact.trim().split('.');
  if (parts.length !== 3) throw new Error('not a compact JWS');
  const header = JSON.parse(dec.decode(fromB64url(parts[0])));
  const payload = JSON.parse(dec.decode(fromB64url(parts[1])));
  if (typeof header !== 'object' || !header || typeof payload !== 'object' || !payload) throw new Error('not a JWS');
  return { header, payload, signingInput: enc.encode(`${parts[0]}.${parts[1]}`), signature: fromB64url(parts[2]) };
}

// The service's own Ed25519 key, from SIGNING_KEY: a private JWK
// (scripts/keygen.mjs makes one).
export async function signingKey(jwkJSON: string): Promise<{ key: CryptoKey; publicKey: string }> {
  const jwk = JSON.parse(jwkJSON) as JsonWebKey;
  if (jwk.kty !== 'OKP' || jwk.crv !== 'Ed25519' || !jwk.d || !jwk.x) throw new Error('SIGNING_KEY must be an Ed25519 private JWK');
  const key = await crypto.subtle.importKey('jwk', jwk, { name: 'Ed25519' }, false, ['sign']);
  return { key, publicKey: jwk.x };
}

export async function signEd25519(key: CryptoKey, typ: string, payload: Record<string, unknown>): Promise<string> {
  const h = b64url(enc.encode(JSON.stringify({ alg: 'EdDSA', typ })));
  const p = b64url(enc.encode(JSON.stringify(payload)));
  const sig = await crypto.subtle.sign({ name: 'Ed25519' }, key, enc.encode(`${h}.${p}`));
  return `${h}.${p}.${b64url(sig)}`;
}

export async function ed25519PublicKey(raw: string): Promise<CryptoKey> {
  const bytes = fromB64url(raw);
  if (bytes.length !== 32) throw new Error('an Ed25519 public key is 32 bytes');
  return crypto.subtle.importKey('raw', bytes, { name: 'Ed25519' }, false, ['verify']);
}

// verifyEd25519 checks a JWS of kind typ signed by publicKey (raw,
// base64url) and returns its payload.
export async function verifyEd25519(compact: string, typ: string, publicKey: string): Promise<Record<string, unknown>> {
  const jws = parseJWS(compact);
  if (jws.header.alg !== 'EdDSA' || jws.header.typ !== typ) throw new Error(`expected a ${typ}`);
  const key = await ed25519PublicKey(publicKey);
  if (!(await crypto.subtle.verify({ name: 'Ed25519' }, key, jws.signature, jws.signingInput))) throw new Error('bad signature');
  return jws.payload;
}

// jwkThumbprint is RFC 7638's thumbprint of a P-256 public key.
export async function jwkThumbprint(jwk: { kty?: unknown; crv?: unknown; x?: unknown; y?: unknown }): Promise<string> {
  if (jwk.kty !== 'EC' || jwk.crv !== 'P-256' || typeof jwk.x !== 'string' || typeof jwk.y !== 'string') {
    throw new Error('a DPoP key must be an EC P-256 public key');
  }
  return sha256(`{"crv":"P-256","kty":"EC","x":"${jwk.x}","y":"${jwk.y}"}`);
}

export interface DPoPProof {
  jkt: string;
  jti: string;
  iat: number;
}

// verifyDPoP checks a device's DPoP proof (RFC 9449) for this request, and
// returns its key's thumbprint and its jti, which the caller must record
// against replay. accessToken, when there is one, must match the proof's ath.
export async function verifyDPoP(proof: string | null, method: string, url: string, now: number, accessToken?: string): Promise<DPoPProof> {
  if (!proof) throw new Error('this request needs a DPoP proof');
  const jws = parseJWS(proof);
  const { header, payload } = jws;
  if (header.typ !== TYP_DPOP || header.alg !== 'ES256') throw new Error('a DPoP proof is a dpop+jwt signed with ES256');
  const jwk = header.jwk as JsonWebKey | undefined;
  if (!jwk || typeof jwk !== 'object' || 'd' in jwk) throw new Error("a DPoP proof carries its public key, and only that");
  const jkt = await jwkThumbprint(jwk);
  const key = await crypto.subtle.importKey('jwk', { kty: 'EC', crv: 'P-256', x: jwk.x, y: jwk.y }, { name: 'ECDSA', namedCurve: 'P-256' }, false, ['verify']);
  if (!(await crypto.subtle.verify({ name: 'ECDSA', hash: 'SHA-256' }, key, jws.signature, jws.signingInput))) {
    throw new Error("the DPoP proof's signature is wrong");
  }
  if (payload.htm !== method) throw new Error("the DPoP proof is for another method");
  if (typeof payload.htu !== 'string' || stripQuery(payload.htu) !== stripQuery(url)) throw new Error('the DPoP proof is for another address');
  const iat = payload.iat;
  if (typeof iat !== 'number' || Math.abs(now - iat) > CLOCK_SKEW) throw new Error('the DPoP proof is too old, or the clock is wrong');
  if (typeof payload.jti !== 'string' || payload.jti.length < 8 || payload.jti.length > 128) throw new Error('the DPoP proof needs a jti');
  if (accessToken !== undefined && payload.ath !== (await sha256(accessToken))) throw new Error("the DPoP proof isn't for this token");
  return { jkt, jti: payload.jti, iat };
}

function stripQuery(u: string): string {
  try {
    const x = new URL(u);
    return `${x.protocol}//${x.host}${x.pathname}`;
  } catch {
    return '';
  }
}
