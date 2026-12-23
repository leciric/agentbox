import assert from 'node:assert/strict';
import { test } from 'node:test';
import { QueryClient } from '@tanstack/react-query';
import type * as T from '../../shared/api.ts';
import { madeAgent, watchJob } from './jobs.ts';

const job = (id: string, status: string, over: Partial<T.Job> = {}): T.Job => ({ id, kind: 'create', target: 'p', status, createdAt: '', ...over });

test('a job is told once, when its events say it ended', () => {
  const client = new QueryClient();
  const ended: string[] = [];
  watchJob(client, job('j1', 'running'), (j) => ended.push(j.status));
  client.setQueryData(['job', 'j2'], job('j2', 'failed'));
  client.setQueryData(['job', 'j1'], job('j1', 'running'));
  assert.deepEqual(ended, []);
  client.setQueryData(['job', 'j1'], job('j1', 'failed'));
  client.setQueryData(['job', 'j1'], job('j1', 'failed', { error: 'again' }));
  assert.deepEqual(ended, ['failed']);
  client.clear();
});

test('one that ended before it was watched is told at once', () => {
  const client = new QueryClient();
  client.setQueryData(['job', 'j1'], job('j1', 'succeeded', { result: { name: 'agent-7' } }));
  let name: string | undefined;
  watchJob(client, job('j1', 'running'), (j) => (name = madeAgent(j)));
  assert.equal(name, 'agent-7');
  assert.equal(madeAgent(job('j', 'failed', { result: { name: 'x' } })), undefined);
  assert.equal(madeAgent(job('j', 'succeeded')), undefined);
  client.clear();
});
