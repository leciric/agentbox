import assert from 'node:assert/strict';
import { test } from 'node:test';
import { MutationObserver, onlineManager, QueryClient, QueryObserver } from '@tanstack/react-query';
import { queryDefaults } from './queryDefaults.ts';

const settle = () => new Promise((resolve) => setImmediate(resolve));

test('offline, the desktop app still runs queries and mutations, and reads again once back', async (t) => {
  const client = new QueryClient({ defaultOptions: queryDefaults(false) });
  client.mount();
  onlineManager.setOnline(false);
  t.after(() => {
    onlineManager.setOnline(true);
    client.unmount();
    client.clear();
  });

  let fetches = 0;
  let mutations = 0;
  const query = new QueryObserver(client, { queryKey: ['pulls'], queryFn: async () => ++fetches });
  t.after(query.subscribe(() => {}));
  void new MutationObserver(client, { mutationFn: async () => ++mutations }).mutate();
  await settle();
  assert.equal(fetches, 1);
  assert.equal(mutations, 1);

  // Past staleTime, as after any real time offline.
  await client.invalidateQueries({ queryKey: ['pulls'], refetchType: 'none' });
  onlineManager.setOnline(true);
  await settle();
  assert.equal(fetches, 2);
});

test('in a browser, offline work waits for the network', async (t) => {
  const client = new QueryClient({ defaultOptions: queryDefaults(true) });
  onlineManager.setOnline(false);
  t.after(() => {
    onlineManager.setOnline(true);
    client.clear();
  });

  let fetches = 0;
  const query = new QueryObserver(client, { queryKey: ['pulls'], queryFn: async () => ++fetches });
  t.after(query.subscribe(() => {}));
  await settle();
  assert.equal(fetches, 0);
  assert.equal(query.getCurrentResult().fetchStatus, 'paused');
});
