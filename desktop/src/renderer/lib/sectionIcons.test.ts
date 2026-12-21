// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { ICON_ACCEPT, iconDataURL, MAX_ICON_UPLOAD, uploadProblem } from './iconPick.ts';
import { iconChange, iconDraftOf, SECTION_ICON_SYMBOLS, sectionWithIcon } from './sectionIcons.ts';
import type * as T from '../../shared/api';

test('the symbols are exactly the ones the daemon accepts', () => {
  const go = readFileSync(new URL('../../../../internal/state/sectionicons.go', import.meta.url), 'utf8');
  const list = /var SectionIconSymbols = \[\]string\{([^}]*)\}/.exec(go)?.[1];
  assert.ok(list, 'SectionIconSymbols not found in sectionicons.go');
  const names = [...list.matchAll(/"([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual([...SECTION_ICON_SYMBOLS], names);
});

test('iconDraftOf reads the folder, an emoji, a symbol and an image', () => {
  assert.deepEqual(iconDraftOf({}), { kind: '', icon: '' });
  assert.deepEqual(iconDraftOf({ iconKind: 'emoji', icon: '🚀' }), { kind: 'emoji', icon: '🚀' });
  assert.deepEqual(iconDraftOf({ iconKind: 'symbol', icon: 'rocket' }), { kind: 'symbol', icon: 'rocket' });
  assert.deepEqual(iconDraftOf({ iconKind: 'image' }), { kind: 'image', icon: '' });
  // A kind from a newer daemon is drawn as the folder.
  assert.deepEqual(iconDraftOf({ iconKind: 'sticker', icon: 'x' }), { kind: '', icon: '' });
});

test('iconChange sends nothing when the icon is as it opened', () => {
  for (const d of [{ kind: '', icon: '' }, { kind: 'emoji', icon: '🚀' }, { kind: 'symbol', icon: 'star' }, { kind: 'image', icon: '' }] as const) {
    assert.equal(iconChange(d, { ...d }), undefined);
  }
});

test('iconChange sends a pick, an upload and a reset', () => {
  const folder = { kind: '', icon: '' } as const;
  assert.deepEqual(iconChange(folder, { kind: 'symbol', icon: 'rocket' }), { req: { symbol: 'rocket' } });
  assert.deepEqual(iconChange(folder, { kind: 'emoji', icon: ' 🦀 ' }), { req: { emoji: '🦀' } });
  assert.deepEqual(iconChange(folder, { kind: 'image', icon: '', image: 'data:image/png;base64,AA' }), { req: { image: 'data:image/png;base64,AA' } });
  assert.deepEqual(iconChange({ kind: 'image', icon: '' }, folder), { reset: true });
  assert.deepEqual(iconChange({ kind: 'emoji', icon: '🚀' }, { kind: 'emoji', icon: '🦀' }), { req: { emoji: '🦀' } });
  // An emoji box left empty changes nothing.
  assert.equal(iconChange(folder, { kind: 'emoji', icon: '  ' }), undefined);
});

test('sectionWithIcon draws a pick before the daemon answers', () => {
  const s = { id: 's1', name: 'Work', position: 1, collapsed: false, color: 'sky', description: '', createdAt: '', iconKind: 'image', iconVersion: 5 } as T.Section;
  assert.deepEqual(sectionWithIcon(s, { reset: true }), { ...s, iconKind: undefined, icon: undefined, iconVersion: undefined });
  assert.deepEqual(sectionWithIcon(s, { req: { symbol: 'star' } }), { ...s, iconKind: 'symbol', icon: 'star' });
  assert.equal(sectionWithIcon(s, { req: { image: 'data:' } }), s);
});

test('uploadProblem refuses a big file and a type the daemon would', () => {
  assert.equal(uploadProblem({ size: MAX_ICON_UPLOAD, type: 'image/png', name: 'a.png' }), undefined);
  assert.equal(uploadProblem({ size: MAX_ICON_UPLOAD + 1, type: 'image/png', name: 'a.png' }), 'tooBig');
  assert.equal(uploadProblem({ size: 10, type: 'application/pdf', name: 'a.pdf' }), 'type');
  assert.equal(uploadProblem({ size: 10, type: '', name: 'favicon.ico' }), undefined);
  assert.equal(uploadProblem({ size: 10, type: 'application/octet-stream', name: 'favicon.ICO' }), undefined);
  for (const t of ['image/png', 'image/svg+xml', 'image/webp']) assert.ok(ICON_ACCEPT.includes(t));
});

test('iconDataURL gives a typeless .ico the ico type, and leaves the rest', () => {
  assert.equal(iconDataURL('data:;base64,AAA', { name: 'a.ico' }), 'data:image/x-icon;base64,AAA');
  assert.equal(iconDataURL('data:application/octet-stream;base64,AAA', { name: 'A.ICO' }), 'data:image/x-icon;base64,AAA');
  assert.equal(iconDataURL('data:image/vnd.microsoft.icon;base64,AAA', { name: 'a.ico' }), 'data:image/vnd.microsoft.icon;base64,AAA');
  assert.equal(iconDataURL('data:application/octet-stream;base64,AAA', { name: 'a.bin' }), 'data:application/octet-stream;base64,AAA');
  assert.equal(iconDataURL('data:image/png;base64,AAA', { name: 'a.png' }), 'data:image/png;base64,AAA');
});
