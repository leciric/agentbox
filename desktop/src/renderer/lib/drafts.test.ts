// Run with `npm test` (node's own test runner, which strips the types).
//
// There is no localStorage outside a browser, so this exercises the module's
// in-memory cache: load() and scheduleWrite() both swallow the ReferenceError
// and fall back silently, which is the same thing a browser that refuses
// storage does.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { PendingImage } from './chatImages.ts';
import { chatGone, composed, draftAttachmentsLoaded, draftProjects, getDraft, getDraftAttachments, leadProject, projectsWithDraft, pruneDrafts, setAttachmentStore, setDraft, setDraftAttachments, type AttachmentStore, type KnownChats, type StoredAttachments } from './drafts.ts';

test('a ref with nothing typed has an empty draft', () => {
  assert.equal(getDraft('agent-never-seen'), '');
});

test('setDraft is read back by getDraft', () => {
  setDraft('agent-01', 'hello there');
  assert.equal(getDraft('agent-01'), 'hello there');
});

test('setting an empty draft clears it', () => {
  setDraft('agent-02', 'something');
  assert.equal(getDraft('agent-02'), 'something');
  setDraft('agent-02', '');
  assert.equal(getDraft('agent-02'), '');
});

test('text composed into a chat goes before what was typed there, not over it', () => {
  assert.equal(composed('Ask @pawly’s lead ', ''), 'Ask @pawly’s lead ');
  assert.equal(composed('Ask @pawly’s lead ', '  about the release notes'), 'Ask @pawly’s lead about the release notes');
});

const picture = (key: string): PendingImage => ({ key, name: 'image.png', mimeType: 'image/png', size: 3, data: 'iVBO' });

test('a draft maps to its project only for a lead chat, and whitespace or nothing does not count', () => {
  assert.equal(leadProject('pawly'), 'pawly');
  assert.equal(leadProject('pawly/lead'), 'pawly');
  assert.equal(leadProject('pawly/lead.second'), 'pawly');
  assert.equal(leadProject('pawly/agent-01'), undefined);
  const out = projectsWithDraft([
    ['a/lead', 'hello'],
    ['b/lead', '  \n '],
    ['c/agent-01', 'for an agent'],
    ['d', ''],
    ['e', 'bare project ref'],
  ]);
  assert.deepEqual([...out].sort(), ['a', 'e']);
});

test('an attachment alone is a draft', () => {
  assert.deepEqual([...projectsWithDraft([['a/lead', '']], new Map([['a/lead', 1], ['b/lead', 0], ['c/agent-01', 2]]))], ['a']);
});

test('draftProjects follows typing, clearing and attaching, and is stable between changes', () => {
  setDraft('live/lead', 'hi');
  const first = draftProjects();
  assert.ok(first.has('live'));
  assert.equal(draftProjects(), first);
  setDraft('live/lead', 'hi there');
  assert.equal(draftProjects(), first);
  setDraft('live/lead', '   ');
  assert.ok(!draftProjects().has('live'));
  setDraftAttachments('live/lead', [picture('img-live')]);
  assert.ok(draftProjects().has('live'));
  setDraftAttachments('live/lead', []);
  assert.ok(!draftProjects().has('live'));
});

test("a draft's attachments come back with it, apart from its text", () => {
  assert.deepEqual(getDraftAttachments('p/lead.a'), []);
  setDraft('p/lead.a', 'see this');
  setDraftAttachments('p/lead.a', [picture('img-1')]);
  // Another session's draft doesn't touch it.
  setDraftAttachments('p/lead.b', [picture('img-2')]);
  assert.deepEqual(getDraftAttachments('p/lead.a').map((p) => p.key), ['img-1']);
  assert.equal(getDraft('p/lead.a'), 'see this');
  // Sent, or every one taken off: nothing waits.
  setDraftAttachments('p/lead.a', []);
  assert.deepEqual(getDraftAttachments('p/lead.a'), []);
  assert.deepEqual(getDraftAttachments('p/lead.b').map((p) => p.key), ['img-2']);
});

test('attachments are written through to the store, and read back from it after a restart', async () => {
  const kept: Record<string, StoredAttachments> = { 'q/lead': { items: [picture('img-old')], updatedAt: 1 }, 'q/agent-01': { items: [picture('img-mine')], updatedAt: 1 } };
  const store: AttachmentStore = {
    load: async () => structuredClone(kept),
    put: async (ref, draft) => void (kept[ref] = draft),
    delete: async (ref) => void delete kept[ref],
  };
  // Attached before the store was read back: what is new wins.
  setDraftAttachments('q/agent-01', [picture('img-new')]);
  await setAttachmentStore(store);
  await draftAttachmentsLoaded();
  assert.deepEqual(getDraftAttachments('q/lead').map((p) => p.key), ['img-old']);
  assert.deepEqual(getDraftAttachments('q/agent-01').map((p) => p.key), ['img-new']);
  setDraftAttachments('q/lead.x', [picture('img-3')]);
  assert.deepEqual(kept['q/lead.x'].items.map((p) => p.key), ['img-3']);
  setDraftAttachments('q/lead', []);
  assert.equal(kept['q/lead'], undefined);
  await setAttachmentStore(null);
});

// pawly: agent-01 is there, agent-02 was retired; its lead has session s2 open
// and s1 closed. quill's sessions haven't been read, shared's is another
// AgentBox's.
const known = (over: Partial<KnownChats> = {}): KnownChats => ({
  local: new Set(['pawly', 'quill']),
  agents: new Set(['pawly/agent-01']),
  sessions: new Map([['pawly', new Set(['pawly/lead', 'pawly/lead.s2'])]]),
  ...over,
});

test('a chat is gone when its agent was retired or its session closed, and only then', () => {
  assert.equal(chatGone('pawly/agent-01', known()), false);
  assert.equal(chatGone('pawly/agent-02', known()), true);
  assert.equal(chatGone('pawly/lead.s2', known()), false);
  assert.equal(chatGone('pawly/lead.s1', known()), true);
  // The lead's own chat is always there, listed or not.
  assert.equal(chatGone('pawly/lead', known({ sessions: new Map([['pawly', new Set<string>()]]) })), false);
  // Not read yet, so not gone: the agents, or a project's sessions.
  assert.equal(chatGone('pawly/agent-02', known({ agents: undefined })), false);
  assert.equal(chatGone('quill/lead.s1', known()), false);
  // Not this AgentBox's to judge: a shared project, one not listed, something that is no chat's ref.
  assert.equal(chatGone('shared/agent-01', known()), false);
  assert.equal(chatGone('shared/lead.s1', known({ sessions: new Map([['shared', new Set<string>()]]) })), false);
  assert.equal(chatGone('pawly', known()), false);
  assert.equal(chatGone('pawly/agent-02/extra', known()), false);
});

test('pruning lets go of the drafts, text and attachments, of chats that are gone, and the project stops showing one', async () => {
  setDraft('pawly/agent-01', 'to a live agent');
  setDraft('pawly/agent-02', 'to a retired agent');
  setDraft('pawly/lead.s2', 'in an open session');
  setDraft('pawly/lead.s1', 'in a closed session');
  setDraft('quill/lead.s1', 'unread sessions');
  setDraftAttachments('pawly/lead.s1', [picture('img-closed')]);
  setDraftAttachments('pawly/agent-02', [picture('img-retired')]);
  assert.ok(draftProjects().has('pawly'));
  assert.deepEqual((await pruneDrafts(known)).sort(), ['pawly/agent-02', 'pawly/lead.s1']);
  assert.equal(getDraft('pawly/agent-02'), '');
  assert.equal(getDraft('pawly/lead.s1'), '');
  assert.deepEqual(getDraftAttachments('pawly/lead.s1'), []);
  assert.deepEqual(getDraftAttachments('pawly/agent-02'), []);
  assert.equal(getDraft('pawly/agent-01'), 'to a live agent');
  assert.equal(getDraft('pawly/lead.s2'), 'in an open session');
  assert.equal(getDraft('quill/lead.s1'), 'unread sessions');
  // pawly still has its open session's draft, and quill's sessions weren't read; once pawly's is sent it stops showing.
  assert.deepEqual([...draftProjects()].filter((p) => p === 'pawly' || p === 'quill').sort(), ['pawly', 'quill']);
  setDraft('pawly/lead.s2', '');
  assert.ok(!draftProjects().has('pawly'));
  // Nothing more to let go of.
  assert.deepEqual(await pruneDrafts(known), []);
});

test('a failed read of the agents prunes nothing', async () => {
  setDraft('pawly/agent-07', 'kept until the agents are read');
  assert.deepEqual(await pruneDrafts(() => known({ agents: undefined })), []);
  assert.equal(getDraft('pawly/agent-07'), 'kept until the agents are read');
  assert.deepEqual(await pruneDrafts(known), ['pawly/agent-07']);
});

test('a pass judges by what is known when it gets to it, not when it started', async () => {
  setDraft('pawly/lead.s3', 'in a session the next read lists');
  let now = known({ sessions: new Map([['pawly', new Set(['pawly/lead'])]]) });
  const pass = pruneDrafts(() => now);
  // The read that lists the session comes in while the pass waits on the attachments.
  now = known({ sessions: new Map([['pawly', new Set(['pawly/lead', 'pawly/lead.s3'])]]) });
  assert.deepEqual(await pass, []);
  assert.equal(getDraft('pawly/lead.s3'), 'in a session the next read lists');
  setDraft('pawly/lead.s3', '');
});
