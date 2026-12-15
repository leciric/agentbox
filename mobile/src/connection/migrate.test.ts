import assert from 'node:assert/strict';
import { test } from 'node:test';
import { migrate } from './migrate.ts';

const phone = (id: string) => ({ id, name: 'Pixel', paired: '2026-01-01T00:00:00Z', scopes: ['read', 'chat'] });

test('a QR pairing becomes a saved computer, open as it was', () => {
  const m = migrate({ origin: 'http://192.168.1.20:7780', token: 'tok', phone: phone('p1') }, {});
  assert.equal(m.active, 0);
  assert.deepEqual(m.computers, [{ url: 'http://192.168.1.20:7780', credential: { token: 'tok', phone: 'p1' }, extra: { phones: { 'phone:p1': phone('p1') } } }]);
});

test('each Connect session becomes a computer, the open one staying open', () => {
  const m = migrate(
    { origin: 'https://ab-2.useagentbox.dev', token: 't2', phone: phone('p2'), connect: { machine: 'm2', name: 'laptop' } },
    {
      m1: { origin: 'https://ab-1.useagentbox.dev', token: 't1', phone: phone('p1') },
      m2: { origin: 'https://ab-2.useagentbox.dev', token: 't2', phone: phone('p2') },
      broken: { origin: 'https://x', token: '', phone: phone('p3') },
    },
    { m2: 'laptop' },
  );
  assert.deepEqual(
    m.computers.map((c) => [c.url, c.connect?.machine, c.name]),
    [
      ['https://ab-1.useagentbox.dev', 'm1', undefined],
      ['https://ab-2.useagentbox.dev', 'm2', 'laptop'],
    ],
  );
  assert.equal(m.active, 1);
});

test('nothing kept, nothing saved', () => {
  assert.deepEqual(migrate(null, {}), { computers: [], active: undefined });
});
