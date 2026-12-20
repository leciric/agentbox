import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { Editor } from '../../preload';
import { fakeStorage, installStorage } from './localStore.testkit.ts';
import { chosenEditor, pickedEditor, setPickedEditor } from './editor.ts';

const ed = (id: string) => ({ id, name: id }) as Editor;

test('chosenEditor is the one picked while installed, else the first', () => {
  const list = [ed('code'), ed('zed')];
  assert.equal(chosenEditor(list, 'zed')?.id, 'zed');
  assert.equal(chosenEditor(list, 'gone')?.id, 'code');
  assert.equal(chosenEditor(list, '')?.id, 'code');
});

test('chosenEditor finds none when none is installed or listed yet', () => {
  assert.equal(chosenEditor([], 'zed'), undefined);
  assert.equal(chosenEditor(undefined, ''), undefined);
});

test('the picked editor is kept in localStorage and read back', () => {
  const s = fakeStorage();
  installStorage(s);
  setPickedEditor('zed');
  assert.equal(pickedEditor(), 'zed');
  assert.equal(s.data.get('agentbox.editor'), 'zed');
});

test('a blocked localStorage keeps the choice for this window', () => {
  installStorage(fakeStorage({}, { throws: true }));
  setPickedEditor('code');
  assert.equal(pickedEditor(), 'code');
});
