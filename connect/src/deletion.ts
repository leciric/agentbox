// Deleting an account: everything the service keeps of it goes in one
// transaction, so a failure leaves either the whole account, to try again, or
// none of it. The Cloudflare Tunnels can't be part of that: their ids move to
// tunnel_teardowns, with nothing of whose they were, until Cloudflare has
// removed them (retryTeardowns, every hour).

import { deleteTunnel } from './cloudflare';
import type { Env } from './env';

type Fetch = typeof fetch;

// How recent the sign-in must be to delete the account.
export const DELETE_FRESH = 10 * 60;
// How many tunnels one run of the cron takes on: each is three requests, and
// a Worker is allowed 50 on Cloudflare's free plan.
const TEARDOWN_BATCH = 10;

export interface TunnelIds {
  tunnel_id: string;
  dns_record_id: string;
}

// nonceOf deletes the nonces of a scope: by substr, not LIKE, as ids have _ in them.
const nonceOf = (scope: string, from: string) =>
  `DELETE FROM nonces WHERE EXISTS (SELECT 1 FROM ${from} x WHERE x.account_id = ?1 AND substr(nonces.jti, 1, length(${scope})) = ${scope})`;

// deleteAccountRows removes the account and every row tied to it. A table
// that comes to hold something of an account goes here too: deletion.test.ts
// looks through all of them for what is left.
export async function deleteAccountRows(db: D1Database, accountId: string): Promise<void> {
  await db.batch(
    [
      "INSERT OR IGNORE INTO tunnel_teardowns (tunnel_id, dns_record_id) SELECT tunnel_id, dns_record_id FROM machines WHERE account_id = ?1 AND tunnel_id != ''",
      nonceOf("'machine:' || x.id || ':'", 'machines'),
      nonceOf("'dpop:' || x.client_jkt || ':'", "(SELECT * FROM machines WHERE client_jkt != '')"),
      nonceOf("'dpop:' || x.jkt || ':'", 'devices'),
      nonceOf("'hub:' || x.id || ':'", 'hubs'),
      nonceOf("'hub:' || x.public_key || ':'", 'hubs'),
      // The link requests of its computers, by key too: one still pending.
      'DELETE FROM link_requests WHERE account_id = ?1 OR public_key IN (SELECT public_key FROM machines WHERE account_id = ?1)',
      'DELETE FROM hub_links WHERE account_id = ?1',
      'DELETE FROM hubs WHERE account_id = ?1',
      'DELETE FROM auth_codes WHERE account_id = ?1',
      'DELETE FROM devices WHERE account_id = ?1',
      'DELETE FROM machines WHERE account_id = ?1',
      'DELETE FROM web_sessions WHERE account_id = ?1',
      'DELETE FROM identities WHERE account_id = ?1',
      'DELETE FROM accounts WHERE id = ?1',
    ].map((q) => db.prepare(q).bind(accountId)),
  );
}

export const queueTeardown = (db: D1Database, t: TunnelIds) =>
  db.prepare("INSERT OR IGNORE INTO tunnel_teardowns (tunnel_id, dns_record_id) SELECT ?1, ?2 WHERE ?1 != ''").bind(t.tunnel_id, t.dns_record_id);

// teardown removes a queued tunnel at Cloudflare, or leaves it for the next
// try. It never throws.
export async function teardown(env: Env, fetcher: Fetch, t: TunnelIds): Promise<void> {
  if (!t.tunnel_id) return;
  try {
    await deleteTunnel(env, fetcher, { tunnelId: t.tunnel_id, dnsRecordId: t.dns_record_id });
    await env.DB.prepare('DELETE FROM tunnel_teardowns WHERE tunnel_id = ?').bind(t.tunnel_id).run();
  } catch (err) {
    console.error('connect: removing a tunnel, which is tried again within the hour:', err instanceof Error ? err.message : err);
  }
}

// retryTeardowns takes on the tunnels still there, those tried longest ago first.
export async function retryTeardowns(env: Env, fetcher: Fetch, t: number): Promise<void> {
  const rows = (await env.DB.prepare('SELECT tunnel_id, dns_record_id FROM tunnel_teardowns ORDER BY tried_at LIMIT ?').bind(TEARDOWN_BATCH).all<TunnelIds>()).results;
  for (const r of rows) {
    await env.DB.prepare('UPDATE tunnel_teardowns SET tried_at = ? WHERE tunnel_id = ?').bind(t, r.tunnel_id).run();
    await teardown(env, fetcher, r);
  }
}
