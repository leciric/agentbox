// The signature on the update policy: RSASSA-PKCS1-v1_5 with SHA-256, the
// same key and the same expo-signature format as the updates themselves,
// which expo-updates checks in native code. Hermes has no WebCrypto, and
// checking one RSA signature is one modular power, so it is done here.
//
// It checks and never signs, so nothing in it is secret or needs constant time.
import { sha256 } from '@noble/hashes/sha2.js';

// A text and its signature, as the update server serves them.
export interface Signed {
  body: string;
  signature: string;
}

export const keyid = 'main';
export const alg = 'rsa-v1_5-sha256';

const hex = (bytes: Uint8Array) => Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');

// base64 in either alphabet; undefined when it isn't.
function base64(text: string): Uint8Array | undefined {
  const plain = text.replace(/-/g, '+').replace(/_/g, '/').replace(/=+$/, '');
  if (!/^[A-Za-z0-9+/]+$/.test(plain) || plain.length % 4 === 1) return undefined;
  const raw = atob(plain + '='.repeat((4 - (plain.length % 4)) % 4));
  return Uint8Array.from(raw, (c) => c.charCodeAt(0));
}

const exponent = 65537;

function power(base: bigint, modulus: bigint): bigint {
  let out = 1n;
  let square = base % modulus;
  for (let e = exponent; e > 0; e >>= 1) {
    if (e & 1) out = (out * square) % modulus;
    square = (square * square) % modulus;
  }
  return out;
}

// What precedes the hash in the padded message: SHA-256's DigestInfo.
const digestInfo = '3031300d060960864801650304020105000420';

// verified says whether signature is publicKey's (an RSA modulus, base64url;
// the exponent is always 65537) over body.
export function verified({ body, signature }: Signed, publicKey: string): boolean {
  const field = (name: string) => new RegExp(`(?:^|,)\\s*${name}="([^"]*)"`).exec(signature)?.[1];
  if (field('alg') !== alg || field('keyid') !== keyid) return false;
  const sig = base64(field('sig') ?? '');
  const n = base64(publicKey);
  // Shorter keys are nobody's here, and would be weak.
  if (!sig || !n || n.length < 256 || sig.length !== n.length) return false;
  const modulus = BigInt(`0x${hex(n)}`);
  const s = BigInt(`0x${hex(sig)}`);
  if (s >= modulus) return false;
  // The whole padded message is built and compared, rather than parsed out of
  // the signature: a parser that is lenient about the padding can be forged.
  const tail = `00${digestInfo}${hex(sha256(new TextEncoder().encode(body)))}`;
  const want = `0001${'f'.repeat(n.length * 2 - 4 - tail.length)}${tail}`;
  return power(s, modulus).toString(16).padStart(n.length * 2, '0') === want;
}
