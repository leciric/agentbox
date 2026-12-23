import assert from 'node:assert/strict';
import { test } from 'node:test';
import { isEditable, keyDirection, mouseDirection, type NavKey } from './navInput.ts';

const key = (k: string, o: Partial<NavKey> = {}): NavKey => ({ key: k, altKey: false, metaKey: false, ctrlKey: false, shiftKey: false, ...o });

test('mouse buttons 3 and 4 are back and forward; others are ignored', () => {
  assert.equal(mouseDirection(3), 'back');
  assert.equal(mouseDirection(4), 'forward');
  for (const b of [0, 1, 2, 5]) assert.equal(mouseDirection(b), undefined);
});

test('Alt+arrows on Linux and Windows', () => {
  for (const p of ['linux', 'win32']) {
    assert.equal(keyDirection(key('ArrowLeft', { altKey: true }), p), 'back');
    assert.equal(keyDirection(key('ArrowRight', { altKey: true }), p), 'forward');
    assert.equal(keyDirection(key('ArrowLeft'), p), undefined);
    assert.equal(keyDirection(key('ArrowLeft', { altKey: true, ctrlKey: true }), p), undefined);
    assert.equal(keyDirection(key('[', { metaKey: true }), p), undefined);
  }
});

test('⌘[ and ⌘] on a Mac', () => {
  assert.equal(keyDirection(key('[', { metaKey: true }), 'darwin'), 'back');
  assert.equal(keyDirection(key(']', { metaKey: true }), 'darwin'), 'forward');
  assert.equal(keyDirection(key('['), 'darwin'), undefined);
  assert.equal(keyDirection(key('ArrowLeft', { altKey: true }), 'darwin'), undefined);
});

test('keys are ignored while typing', () => {
  for (const target of [{ tagName: 'INPUT' }, { tagName: 'textarea' }, { tagName: 'DIV', isContentEditable: true }, { tagName: 'DIV', closest: () => ({}) }]) {
    assert.equal(keyDirection(key('ArrowLeft', { altKey: true, target }), 'linux'), undefined);
    assert.equal(keyDirection(key('[', { metaKey: true, target }), 'darwin'), undefined);
  }
  assert.equal(keyDirection(key('ArrowLeft', { altKey: true, target: { tagName: 'DIV', closest: () => null } }), 'linux'), 'back');
});

test('isEditable', () => {
  assert.equal(isEditable(null), false);
  assert.equal(isEditable({ tagName: 'BUTTON' }), false);
});
