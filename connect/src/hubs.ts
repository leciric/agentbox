// Calling a hub at the address a user gave. The service has no tunnel to a hub:
// it calls the hub's own URL, so every call goes through hubFetch, which
// refuses what isn't a public https address, follows no redirect, and gives up
// on a slow or a large answer. A hub's answer is only ever trusted for the
// signature on it.

import type { Env } from './env';

type Fetch = typeof fetch;

// What a hub serves (hubapi/connect.go).
export const HUB_INFO = '/v1/hub';
export const HUB_RELAY = '/connect/account/relay';
export const HUB_REDEEM = '/connect/account/redeem';
export const HUB_APPROVE = '/hub/account';

const HUB_TIMEOUT = 10_000;
const HUB_MAX_ANSWER = 32 * 1024;

export class HubURLError extends Error {}
export class HubOffline extends Error {}

// Names that never are on the internet.
const PRIVATE_SUFFIXES = ['localhost', 'local', 'internal', 'intranet', 'lan', 'home', 'corp', 'private', 'home.arpa', 'invalid', 'onion'];

// hubURL is the hub's address as it is kept: https, with no trailing slash.
export function hubURL(raw: string, env: Pick<Env, 'PUBLIC_URL' | 'MACHINE_DOMAIN'>): string {
  let u: URL;
  try {
    u = new URL(raw.trim());
  } catch {
    throw new HubURLError("That isn't a hub's address: use one like https://hub.example.com.");
  }
  if (u.protocol !== 'https:') throw new HubURLError('A hub on an account must be reached over https.');
  if (u.username || u.password || u.search || u.hash) throw new HubURLError("A hub's address has no user name, query or fragment.");
  if (raw.length > 300) throw new HubURLError('That address is too long.');
  const host = u.hostname.toLowerCase();
  // The URL parser writes every spelling of an IPv4 address (0x7f.1, 2130706433) as four numbers.
  if (host.startsWith('[') || /^[\d.]+$/.test(host)) throw new HubURLError("Use the hub's name, not an IP address.");
  if (host.endsWith('.') || !host.includes('.') || PRIVATE_SUFFIXES.some((s) => host.endsWith(`.${s}`))) {
    throw new HubURLError(`${host} isn't an address on the internet: AgentBox Connect has to reach the hub from outside your network.`);
  }
  const own = new URL(env.PUBLIC_URL).hostname.toLowerCase();
  const machines = env.MACHINE_DOMAIN.toLowerCase();
  if (host === own || host === machines || host.endsWith(`.${machines}`)) throw new HubURLError(`${host} is AgentBox Connect's own address, not a hub's.`);
  return `https://${u.host}${u.pathname.replace(/\/+$/, '')}`;
}

// privateIP: an address no hub on the internet has.
export function privateIP(ip: string): boolean {
  const v4 = ip.match(/^(\d+)\.(\d+)\.(\d+)\.(\d+)$/);
  if (v4) {
    const [a, b, c] = v4.slice(1).map(Number);
    return (
      a === 0 || a === 10 || a === 127 || a >= 224 ||
      (a === 100 && b >= 64 && b < 128) ||
      (a === 169 && b === 254) ||
      (a === 172 && b >= 16 && b < 32) ||
      (a === 192 && (b === 168 || (b === 0 && (c === 0 || c === 2)))) ||
      (a === 198 && (b === 18 || b === 19 || (b === 51 && c === 100))) ||
      (a === 203 && b === 0 && c === 113)
    );
  }
  // Only global unicast (2000::/3) is public, without what embeds an IPv4
  // address (6to4 2002::/16, Teredo 2001:0::/32) or is for documentation.
  const v6 = ip.toLowerCase();
  if (!/^[23][0-9a-f]{3}:/.test(v6)) return true;
  return v6.startsWith('2002:') || /^2001:(0{1,4})?:/.test(v6) || v6.startsWith('2001:db8:') || v6.startsWith('2001:0db8:');
}

// publicHost looks host up, and refuses a name that leads to a private
// address: a name is free to point anywhere, and to change.
async function publicHost(fetcher: Fetch, host: string): Promise<void> {
  const answers = await Promise.all(
    ['A', 'AAAA'].map(async (type) => {
      const res = await fetcher(`https://cloudflare-dns.com/dns-query?name=${encodeURIComponent(host)}&type=${type}`, {
        headers: { Accept: 'application/dns-json' },
        redirect: 'manual',
        signal: AbortSignal.timeout(HUB_TIMEOUT),
      });
      if (!res.ok) throw new Error(`DNS answered ${res.status}`);
      const body = JSON.parse(await limitedText(res)) as { Answer?: { type: number; data: string }[] };
      return (body.Answer ?? []).filter((a) => a.type === (type === 'A' ? 1 : 28)).map((a) => a.data);
    }),
  );
  const ips = answers.flat();
  if (ips.length === 0) throw new HubOffline('its name has no address');
  if (ips.some(privateIP)) throw new HubURLError(`${host} points at an address that isn't on the internet: AgentBox Connect has to reach the hub from outside your network.`);
}

export interface HubAnswer {
  status: number;
  text: string;
}

// hubFetch calls path on the hub at url: HubURLError for an address the service
// won't call, HubOffline when the hub doesn't answer.
export async function hubFetch(env: Env, fetcher: Fetch, url: string, path: string, init: RequestInit = {}): Promise<HubAnswer> {
  const base = hubURL(url, env);
  try {
    await publicHost(fetcher, new URL(base).hostname);
    const res = await fetcher(base + path, { ...init, redirect: 'manual', signal: AbortSignal.timeout(HUB_TIMEOUT) });
    return { status: res.status, text: await limitedText(res) };
  } catch (err) {
    if (err instanceof HubURLError) throw err;
    throw new HubOffline(err instanceof Error ? err.message : String(err));
  }
}

// limitedText reads an answer, giving up past HUB_MAX_ANSWER.
async function limitedText(res: Response): Promise<string> {
  if (!res.body) return '';
  const reader = res.body.getReader();
  const dec = new TextDecoder();
  let size = 0;
  let out = '';
  for (;;) {
    const { done, value } = await reader.read();
    if (done) return out + dec.decode();
    size += value.byteLength;
    if (size > HUB_MAX_ANSWER) {
      await reader.cancel().catch(() => {});
      throw new Error('the answer is too large');
    }
    out += dec.decode(value, { stream: true });
  }
}
