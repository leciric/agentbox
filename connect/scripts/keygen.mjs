// Prints a new Ed25519 private key as a JWK, for the SIGNING_KEY secret:
//   node scripts/keygen.mjs | npx wrangler secret put SIGNING_KEY
// Machines linked after a change of key must link again, as they verify the
// service's requests with the key they were given when they linked.
const { privateKey } = await crypto.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify']);
const jwk = await crypto.subtle.exportKey('jwk', privateKey);
process.stdout.write(JSON.stringify({ kty: jwk.kty, crv: jwk.crv, x: jwk.x, d: jwk.d }));
