// Signing in to a hub account on the phone, and reaching that account's
// machines through the hub (hubapi/phone.go): the pure part, which the tests
// run without React Native. hubSession.ts drives it with the in-app browser.
//
// The app opens the hub's /hub/phone page with a PKCE challenge and a redirect
// to agentbox://hub-connect; the hub signs the browser in however it signs
// browsers in, asks whether to let the phone in, and sends the browser back
// with a one-time code, which the app trades with its verifier for a session
// of its own. A machine is then reached at machineOrigin, which the app uses
// as the address it would otherwise have paired with: /api/…, /lan/session,
// /lan/push and /lan/unpair below it, held to the phone's scopes by the
// machine, as on the local network.

export const phonePage = '/hub/phone';
export const phoneTokenPath = '/v1/phone/token';
export const environmentsPath = '/v1/environments';
export const logoutPath = '/v1/auth/logout';

// normalizeHubURL reads what the user typed as a hub's address: https:// when
// no scheme is given, without a trailing slash or path. null when it isn't one.
export function normalizeHubURL(raw: string): string | null {
  let text = raw.trim();
  if (!text) return null;
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(text)) text = `https://${text}`;
  let url: URL;
  try {
    url = new URL(text);
  } catch {
    return null;
  }
  if (url.protocol !== 'https:' && url.protocol !== 'http:') return null;
  if (!url.hostname) return null;
  return url.origin;
}

// base64url without padding, as PKCE spells its verifier and challenge.
export function base64url(bytes: Uint8Array): string {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_';
  let out = '';
  let i = 0;
  for (; i + 2 < bytes.length; i += 3) {
    const n = (bytes[i] << 16) | (bytes[i + 1] << 8) | bytes[i + 2];
    out += alphabet[(n >> 18) & 63] + alphabet[(n >> 12) & 63] + alphabet[(n >> 6) & 63] + alphabet[n & 63];
  }
  if (i < bytes.length) {
    const n = (bytes[i] << 16) | ((bytes[i + 1] ?? 0) << 8);
    out += alphabet[(n >> 18) & 63] + alphabet[(n >> 12) & 63];
    if (i + 1 < bytes.length) out += alphabet[(n >> 6) & 63];
  }
  return out;
}

export interface Authorize {
  redirect: string;
  state: string;
  challenge: string;
  label: string;
}

// authorizeURL is the hub's page the in-app browser opens.
export function authorizeURL(hub: string, a: Authorize): string {
  const q = new URLSearchParams({ redirect_uri: a.redirect, state: a.state, code_challenge: a.challenge, code_challenge_method: 'S256', label: a.label });
  return `${hub}${phonePage}?${q.toString()}`;
}

export type Redirect = { code: string } | { error: string };

// parseRedirect reads where the hub sent the browser back to: the code, or why
// not. A redirect for another sign-in (its state differs) is refused.
export function parseRedirect(raw: string, state: string): Redirect {
  const q = raw.indexOf('?');
  const params = new URLSearchParams(q < 0 ? '' : raw.slice(q + 1).split('#')[0]);
  if (params.get('state') !== state) return { error: 'state' };
  const error = params.get('error');
  if (error) return { error };
  const code = params.get('code');
  return code ? { code } : { error: 'no code' };
}

// machineOrigin is where the phone reaches one of the account's machines
// through the hub (hubapi.PhoneAPI).
export function machineOrigin(hub: string, environmentID: string): string {
  return `${hub}${environmentsPath}/${encodeURIComponent(environmentID)}/phone`;
}

export interface Machine {
  id: string;
  name: string;
  online: boolean;
  hostname?: string;
  lastSeenAt?: string;
}

// machines orders the account's machines for the picker: online first, then
// by name.
export function sortMachines(list: Machine[]): Machine[] {
  return [...list].sort((a, b) => Number(b.online) - Number(a.online) || a.name.localeCompare(b.name));
}
