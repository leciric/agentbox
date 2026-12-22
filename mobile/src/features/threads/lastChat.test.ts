import assert from 'node:assert/strict';
import { test } from 'node:test';
import { backWithin, decodeLastChat, reopens } from './lastChat.ts';

test('the chat left a while ago opens again, over the list only', () => {
  const last = decodeLastChat({ ref: 'web/a', at: 1_000 });
  assert.equal(reopens(last, '/', 2_000), 'web/a');
  assert.equal(reopens(last, '/chat/web/b', 2_000), undefined);
  assert.equal(reopens(last, '/', 1_000 + backWithin), undefined);
  assert.equal(reopens(last, '/', 0), undefined, 'a clock set back says nothing');
  for (const bad of [undefined, null, 'x', {}, { ref: '', at: 1 }, { ref: 'web/a' }]) assert.equal(decodeLastChat(bad), undefined);
});
