import assert from 'node:assert/strict';
import { test } from 'node:test';
import { addFresh, noticeRoute } from './notices.ts';

test('a question opens the chat where it is answered', () => {
  assert.deepEqual(noticeRoute({ project: 'my app' }), { kind: 'project', project: 'my app' });
});

test('what was unseen as the list opened stays marked once it is seen', () => {
  const first = addFresh(new Set(), [{ id: 'a' }, { id: 'b', seen: true }]);
  assert.deepEqual([...first], ['a']);
  // Read again after they were marked seen: nothing new, and nothing lost.
  assert.equal(addFresh(first, [{ id: 'a', seen: true }, { id: 'b', seen: true }]), first);
  // One that arrives meanwhile is new too.
  assert.deepEqual([...addFresh(first, [{ id: 'c' }, { id: 'a', seen: true }])], ['a', 'c']);
});
