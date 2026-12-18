// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { cascade, cascadeStep, maxWindows, parseWindows, validRoute, validTarget } from './windowlist.ts';

const bounds = { x: 10, y: 20, width: 1200, height: 800 };

test('windows.json gives back each window: place, zoom, route and computer', () => {
  const file = {
    windows: [
      { bounds, maximized: true, zoom: 1, route: { kind: 'agent', ref: 'shop/agent-3', tab: 'chat' }, target: { kind: 'local' } },
      { bounds: { ...bounds, x: 40 }, route: { kind: 'project', project: 'shop' }, target: { kind: 'hub', hub: 'https://hub.example', environmentId: 'e1', environmentName: 'Team' } },
    ],
  };
  assert.deepEqual(parseWindows(file), file.windows);
});

test('a launch from before several windows reopens window.json\'s one', () => {
  assert.deepEqual(parseWindows(undefined, { bounds, maximized: false, zoom: 0 }), [{ bounds, zoom: 0 }]);
  assert.deepEqual(parseWindows(undefined, undefined), []);
  // A windows.json, even an empty one, is the newer word.
  assert.deepEqual(parseWindows({ windows: [] }, { bounds }), []);
});

test('what isn\'t a window\'s is dropped, not the window', () => {
  const [w] = parseWindows({ windows: [{ bounds: { x: 'a' }, zoom: 99, route: { kind: 'nowhere' }, target: { kind: 'hub' } }] });
  // Zoom is clamped to what Chromium's menu reaches; the rest goes.
  assert.deepEqual(w, { zoom: 3 });
  assert.equal(parseWindows({ windows: Array.from({ length: 40 }, () => ({})) }).length, maxWindows);
});

test('a route is a known page with string fields, and short', () => {
  assert.deepEqual(validRoute({ kind: 'home' }), { kind: 'home' });
  assert.equal(validRoute({ kind: 'home', extra: { nested: true } }), undefined);
  assert.equal(validRoute({ kind: 'project', project: 'x'.repeat(5000) }), undefined);
  assert.equal(validRoute(['home']), undefined);
  assert.equal(validRoute(null), undefined);
});

test('a computer is kept without its hub session\'s token', () => {
  assert.deepEqual(validTarget({ kind: 'hub', hub: 'https://h', environmentId: 'e', token: 'secret' }), { kind: 'hub', hub: 'https://h', environmentId: 'e', environmentName: '' });
  assert.equal(validTarget({ kind: 'hub', hub: 'https://h' }), undefined);
  assert.deepEqual(validTarget({ kind: 'connect', machineId: 'm2', name: 'laptop' }), { kind: 'connect', machineId: 'm2', name: 'laptop' });
  assert.equal(validTarget({ kind: 'connect' }), undefined);
});

test('a new window cascades from the one it was opened from, within the work area', () => {
  const area = { x: 0, y: 0, width: 1920, height: 1040 };
  assert.deepEqual(cascade(bounds, area), { x: 10 + cascadeStep, y: 20 + cascadeStep, width: 1200, height: 800 });
  // At the area's edge it starts again from the corner, the same size.
  assert.deepEqual(cascade({ x: 700, y: 230, width: 1200, height: 800 }, area), { x: 0, y: 0, width: 1200, height: 800 });
});
