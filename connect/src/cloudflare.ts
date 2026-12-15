// Each machine's Cloudflare Tunnel and DNS record, made and removed through
// Cloudflare's API with CF_API_TOKEN (Account: Cloudflare Tunnel Edit, Zone:
// DNS Edit on the machine domain's zone).
//
// The tunnel is remotely managed (config_src "cloudflare"): its one ingress
// rule, set here, sends ab-<id>.<domain> to the daemon's loopback port and
// nothing else, so a machine can't be made to expose any other origin. The
// machine only ever gets the tunnel's token, which runs cloudflared.

import type { Env } from './env';

export interface Tunnel {
  tunnelId: string;
  dnsRecordId: string;
  token: string;
}

type Fetch = typeof fetch;

async function cfRequest<T>(env: Env, fetcher: Fetch, method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetcher(`${env.CF_API_URL || 'https://api.cloudflare.com/client/v4'}${path}`, {
    method,
    headers: { Authorization: `Bearer ${env.CF_API_TOKEN}`, 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
    redirect: 'manual',
  });
  const json = (await res.json().catch(() => null)) as { success?: boolean; result?: T; errors?: { code: number; message: string }[] } | null;
  if (!res.ok || !json?.success) {
    const why = json?.errors?.map((e) => `${e.code} ${e.message}`).join('; ') || `HTTP ${res.status}`;
    throw new CloudflareError(`Cloudflare ${method} ${path.replace(/[0-9a-f-]{32,36}/g, '…')}: ${why}`, res.status);
  }
  return json.result as T;
}

export class CloudflareError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

// createTunnel makes machine id's tunnel, its ingress and its DNS record,
// and returns them with the token. A failure part way removes what was made.
export async function createTunnel(env: Env, fetcher: Fetch, id: string, hostname: string): Promise<Tunnel> {
  const acct = env.CF_ACCOUNT_ID;
  // Cloudflare wants standard base64 (+ / =), not base64url: '-' is a 1030 parse error.
  const secret = btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32))));
  const t = await cfRequest<{ id: string }>(env, fetcher, 'POST', `/accounts/${acct}/cfd_tunnel`, {
    name: `agentbox-connect-${id}`,
    config_src: 'cloudflare',
    tunnel_secret: secret,
  });
  const made: Tunnel = { tunnelId: t.id, dnsRecordId: '', token: '' };
  try {
    await cfRequest(env, fetcher, 'PUT', `/accounts/${acct}/cfd_tunnel/${t.id}/configurations`, {
      config: {
        ingress: [
          { hostname, service: `http://127.0.0.1:${env.ORIGIN_PORT}`, originRequest: { httpHostHeader: hostname } },
          { service: 'http_status:404' },
        ],
      },
    });
    const rec = await cfRequest<{ id: string }>(env, fetcher, 'POST', `/zones/${env.CF_ZONE_ID}/dns_records`, {
      type: 'CNAME',
      name: hostname,
      content: `${t.id}.cfargotunnel.com`,
      proxied: true,
      comment: `AgentBox Connect machine ${id}`,
    });
    made.dnsRecordId = rec.id;
    made.token = await tunnelToken(env, fetcher, t.id);
    return made;
  } catch (err) {
    await deleteTunnel(env, fetcher, made).catch(() => {});
    throw err;
  }
}

export function tunnelToken(env: Env, fetcher: Fetch, tunnelId: string): Promise<string> {
  return cfRequest<string>(env, fetcher, 'GET', `/accounts/${env.CF_ACCOUNT_ID}/cfd_tunnel/${tunnelId}/token`);
}

// deleteTunnel removes a machine's DNS record and tunnel; what is already
// gone is not an error.
export async function deleteTunnel(env: Env, fetcher: Fetch, t: { tunnelId: string; dnsRecordId: string }): Promise<void> {
  const gone = (err: unknown) => {
    if (err instanceof CloudflareError && err.status === 404) return;
    throw err;
  };
  if (t.dnsRecordId) {
    await cfRequest(env, fetcher, 'DELETE', `/zones/${env.CF_ZONE_ID}/dns_records/${t.dnsRecordId}`).catch(gone);
  }
  if (t.tunnelId) {
    const acct = env.CF_ACCOUNT_ID;
    // A tunnel with live connections can't be deleted: cut them first.
    await cfRequest(env, fetcher, 'DELETE', `/accounts/${acct}/cfd_tunnel/${t.tunnelId}/connections`).catch(gone);
    await cfRequest(env, fetcher, 'DELETE', `/accounts/${acct}/cfd_tunnel/${t.tunnelId}`).catch(gone);
  }
}
