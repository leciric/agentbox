import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { candidates, failed, good, settled, timed } from './prefetchRules.ts';

const lead = (project: string, chat: string, at?: string, started = true) => ({ project, ref: `${project}/lead`, started, chat, last: at ? { kind: 'assistant', at } : undefined }) as unknown as T.ProjectChat;
const agent = (ref: string, chat: string, state = 'running') => ({ ref, project: 'web', name: ref, state, chat }) as unknown as T.Agent;

test('what waits on you is read ahead first, then what works, then the latest to speak', () => {
  const got = candidates(
    [lead('old', 'ready', '2026-12-01T00:00:00Z'), lead('new', 'ready', '2026-12-20T00:00:00Z'), lead('busy', 'running'), lead('asks', 'waiting'), lead('never', 'off', undefined, false)],
    [agent('web/works', 'running'), agent('web/asks', 'waiting'), agent('web/idle', 'ready'), agent('web/making', 'ready', 'initializing')],
    (ref) => (ref === 'web/idle' ? Date.parse('2026-12-19T00:00:00Z') : 0),
  );
  assert.deepEqual(got.map((c) => c.ref), ['asks/lead', 'web/asks', 'busy/lead', 'web/works', 'new/lead', 'old/lead', 'web/idle']);
  assert.deepEqual(got.map(settled), [false, false, false, false, true, true, true]);
});

test('nothing is read ahead on a slow connection, a failing one, or one not known yet', () => {
  assert.equal(good({}, 0), false);
  let p = timed({}, 400, 2_000);
  assert.equal(good(p, 0), true);
  assert.equal(good(timed({}, 5_000, 2_000), 0), false);
  assert.equal(timed(p, 9_000, 900_000), p, 'a big answer says little of the connection');
  p = failed(p, 1_000);
  assert.equal(good(p, 5_000), false);
  assert.equal(good(p, 60_000), true);
});
