import assert from 'node:assert/strict';
import { test } from 'node:test';
import { bootProgress, bootStep } from './androidBoot.ts';

const off = { running: false, online: false, booted: false };

test('a boot goes from the machine to the emulator, Android and its screen', () => {
  assert.equal(bootStep({ pending: false, status: off, stream: 'connecting', watched: false }), null);
  assert.equal(bootStep({ pending: true, status: off, stream: 'connecting', watched: true }), 'prepare');
  assert.equal(bootStep({ pending: true, status: undefined, stream: 'connecting', watched: true }), 'prepare');
  assert.equal(bootStep({ pending: true, status: { ...off, running: true }, stream: 'connecting', watched: true }), 'emulator');
  assert.equal(bootStep({ pending: true, status: { running: true, online: true, booted: false }, stream: 'connecting', watched: true }), 'android');
  assert.equal(bootStep({ pending: false, status: { running: true, online: true, booted: true }, stream: 'connecting', watched: true }), 'screen');
  assert.equal(bootStep({ pending: false, status: { running: true, online: true, booted: true }, stream: 'playing', watched: true }), null);
});

test('an emulator booting from elsewhere shows its step, and a reconnect is no boot', () => {
  assert.equal(bootStep({ pending: false, status: { ...off, running: true }, stream: 'connecting', watched: false }), 'emulator');
  assert.equal(bootStep({ pending: false, status: { running: true, online: true, booted: true }, stream: 'connecting', watched: false }), null);
});

test('the bar moves with time but stays within its step', () => {
  assert.equal(bootProgress('prepare', 0), 0);
  assert.equal(bootProgress('prepare', 60), 0.1);
  assert.equal(bootProgress('android', 1), 0.3);
  assert.ok(bootProgress('android', 11) > 0.3 && bootProgress('android', 11) < 0.92);
  assert.equal(bootProgress('android', null), 0.3);
  assert.equal(bootProgress('screen', 600), 0.98);
});
