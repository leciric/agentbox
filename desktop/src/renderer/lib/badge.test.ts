// Run with `npm test`.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { QueryClient, QueryObserver } from '@tanstack/react-query';
import type * as T from '../../shared/api';

Object.assign(globalThis, { window: globalThis, agentbox: {}, localStorage: { getItem: () => null, setItem: () => undefined } });
const { followBadge } = await import('./useSessionAlerts.ts');

const waiting = (n: number) => Array.from({ length: n }, (_, i) => ({ id: `s${i}`, chat: 'waiting', needsYou: 1 }) as unknown as T.LeadSession);

test('the badge counts again only when a sessions list moves', () => {
  const client = new QueryClient();
  const cache = client.getQueryCache();
  client.setQueryData(['leadSessions', 'a'], waiting(1));
  const shown: number[] = [];
  let counted = 0;
  const findAll = cache.findAll.bind(cache);
  cache.findAll = (filters) => (counted++, findAll(filters));
  const stop = followBadge(client, (n) => shown.push(n));
  assert.deepEqual(shown, [1]);

  counted = 0;
  for (let i = 0; i < 20; i++) client.setQueryData(['fleet', `p${i}`], i);
  for (const queryKey of [['agents'], ['leadSessions', 'a']]) new QueryObserver(client, { queryKey, enabled: false }).subscribe(() => undefined)();
  client.setQueryData(['leadSessions', 'a', 'past'], waiting(9));
  assert.equal(counted, 0);

  client.setQueryData(['leadSessions', 'b'], waiting(2));
  assert.deepEqual(shown, [1, 3]);
  client.removeQueries({ queryKey: ['leadSessions', 'b'] });
  assert.deepEqual(shown, [1, 3, 1]);
  stop();
  client.setQueryData(['leadSessions', 'b'], waiting(2));
  assert.deepEqual(shown, [1, 3, 1]);
  client.clear();
});
