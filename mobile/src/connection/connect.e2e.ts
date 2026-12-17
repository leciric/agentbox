// The phone's own AgentBox Connect code (connect.ts), run by the daemon's
// TestConnectPhoneRedeemsWithItsOwnClient against a real daemon and a
// stand-in for the service: it asks the service for a credential for one
// computer (bootstrap) and redeems it with that computer, exactly as
// connectSession.ts's connectTo does. Addresses come from the environment:
// SERVICE, the service; MACHINE, the computer's id; ORIGIN, where the
// computer's Connect tunnel listener really is; and ADDR, the phone's
// address, which cloudflared would say in Cf-Connecting-IP. It prints what
// happened as one line of JSON.
import { randomBytes } from 'node:crypto';
import { Client, ConnectError, newDeviceKey, originOf, redeem, thumbprint } from './connect.ts';

const env = (k: string) => process.env[k] ?? '';
const jti = () => randomBytes(16).toString('base64url');

// tunnel is the platform's fetch, but a request for the computer's public
// address goes to its tunnel listener, as cloudflared would carry it.
const tunnel: typeof fetch = (input, init) => {
  const url = String(input);
  const u = new URL(url);
  if (u.origin === env('SERVICE')) return fetch(url, init);
  const headers = new Headers(init?.headers);
  headers.set('Cf-Connecting-IP', env('ADDR'));
  return fetch(env('ORIGIN') + u.pathname + u.search, { ...init, headers });
};

const key = newDeviceKey(new Uint8Array(randomBytes(48)));
const client = new Client(env('SERVICE'), key, 'the-phones-token', jti, tunnel);
try {
  const b = await client.bootstrap(env('MACHINE'));
  const out = await redeem(key, b.redeemUrl, b.credential, jti(), tunnel);
  console.log(JSON.stringify({ ok: true, jkt: thumbprint(key), origin: originOf(b.redeemUrl), phone: out.phone.name, token: out.token !== '' }));
} catch (err) {
  const e = err as ConnectError;
  console.log(JSON.stringify({ ok: false, status: e.status ?? 0, error: e.message }));
}
