import assert from 'node:assert/strict';
import { test } from 'node:test';
import * as T from '../shared/api.ts';
import { agentStatus, isWaiting, leadStatus, liveStatus, rank } from '../features/threads/activity.ts';
import { advance } from '../features/threads/thread.ts';
import { timelineRows } from '../features/threads/timeline.ts';
import * as P from './parse.ts';

// The daemon's answers as Go writes them: a nil slice is null and an
// omitempty field is absent (json.Marshal of the internal/api types), which
// shared/api.ts's types don't say.
const at = '2026-10-21T09:12:03.123456789Z';
const daemon = {
  projects: `[
    {"name":"home","displayName":"","envFiles":null,"claudeAccounts":null,"openCodeAccounts":null,"createdAt":"${at}"},
    {"name":"web","displayName":"Web app","envFiles":null,"claudeAccounts":null,"openCodeAccounts":null,"createdAt":"${at}"},
    {"name":"empty","displayName":"","envFiles":null,"claudeAccounts":null,"openCodeAccounts":null,"createdAt":"${at}"}
  ]`,
  agents: `[
    {"ref":"web/agent-1","project":"web","name":"agent-1","title":"Fix login","state":"running","chat":"running","createdAt":"${at}"},
    {"ref":"web/agent-2","project":"web","name":"agent-2","title":"","state":"running","outcome":"limited","outcomeUntil":"${at}","createdAt":"${at}"},
    {"ref":"web/agent-3","project":"web","name":"agent-3","title":"","state":"stopped","createdAt":"${at}"}
  ]`,
  lead: `{"project":"web","ref":"web/lead","started":true,"chat":"ready"}`,
  leadOff: `{"project":"empty","ref":"empty/lead","started":false,"chat":"off"}`,
  thread: `{"agent":"web/agent-1","seq":4,"session":{"state":"running","tool":"claude","options":null,"commands":null,"turnStartedAt":"${at}"},"items":[
    {"id":"u1","turn":"u1","kind":"user","text":"go","createdAt":"${at}","updatedAt":"${at}"},
    {"id":"t2","turn":"u1","kind":"tool","tool":{"callId":"c1","title":"ls","kind":"execute","status":"in_progress"},"createdAt":"${at}","updatedAt":"${at}"},
    {"id":"p3","turn":"u1","kind":"permission","permission":{"callId":"c2","title":"Write file","options":null},"createdAt":"${at}","updatedAt":"${at}"}
  ]}`,
  emptyThread: `{"agent":"web/lead","seq":0,"session":{"state":"","tool":"","options":null,"commands":null},"items":null}`,
  questions: `null`,
  review: `{"items":null,"total":0}`,
  pulls: `{"project":"web","pullRequests":null}`,
  media: `[{"id":"m1","agent":"web/agent-1","kind":"recording","name":"login-after","size":10,"source":"desktop","meta":{},"createdAt":"${at}"},{"id":"m2","kind":"gpu-report"}]`,
};
const read = (name: keyof typeof daemon) => JSON.parse(daemon[name]) as unknown;

test("the daemon's answers, nulls and all, give the screens lists they can read", () => {
  const projects = P.projects(read('projects'));
  assert.deepEqual(
    projects.map((p) => p.name),
    ['home', 'web', 'empty'],
  );
  const thread = P.chatThread(read('emptyThread'));
  assert.deepEqual(thread.items, []);
  assert.deepEqual(thread.session.options, []);
  assert.deepEqual(P.questions(read('questions')), []);
  assert.deepEqual(P.reviewPage(read('review')), { items: [], total: 0 });
  assert.deepEqual(P.pulls(read('pulls')).pullRequests, []);
  assert.deepEqual(
    P.media(read('media')).map((m) => [m.id, m.kind, m.name]),
    [
      ['m1', 'recording', 'login-after'],
      ['m2', 'gpu-report', ''],
    ],
  );
  const live = P.chatThread(read('thread'));
  assert.deepEqual(live.items.find((it) => it.kind === 'permission')?.permission?.options, []);
});

// What the home screen does with them, for every project, an agentless one
// included: none of it may throw.
test('the home screen sums up every project and agent the daemon sends', () => {
  const projects = P.projects(read('projects')).filter((p) => p.name !== T.HomeProject);
  const agents = P.agents(read('agents'));
  const thread = P.chatThread(read('thread'));
  for (const p of projects) {
    const lead = P.projectChat(read(p.name === 'web' ? 'lead' : 'leadOff'));
    const status = leadStatus(lead.chat, lead.started ? P.chatThread(read('emptyThread')) : undefined);
    assert.ok(status.text);
    const own = agents.filter((a) => a.project === p.name).map((a) => ({ a, status: agentStatus(a, a.ref === thread.agent ? thread : undefined) }));
    own.sort((x, y) => rank(x.a) - rank(y.a) || x.a.name.localeCompare(y.a.name));
    for (const { status } of own) assert.ok(status.text);
    assert.equal(P.questions(read('questions')).filter(isWaiting).length, 0);
  }
  // A permission with no options is still a permission to give.
  assert.equal(liveStatus(thread)?.tone, 'urgent');
  assert.ok(timelineRows(thread).length > 0);
});

test('items that make no sense are dropped, and wrong types become zero values', () => {
  const agents = P.agents([null, 'web/x', { ref: 'web/a' }, { ref: 'web/b', project: 'web', name: 'b', state: 7, title: null, background: ['x', 3] }]);
  assert.equal(agents.length, 1);
  assert.equal(agents[0].state, '');
  assert.equal(agents[0].title, '');
  assert.deepEqual(agents[0].background, ['x']);
  assert.doesNotThrow(() => agentStatus(agents[0], undefined));
  assert.deepEqual(P.agents({ error: 'nope' }), []);
  assert.deepEqual(P.projects(null), []);
  // A lead that says it started but names no chat isn't read.
  assert.equal(P.projectChat({ started: true }).started, false);
  const thread = P.chatThread({ items: [{ id: 'a', kind: 'tool', tool: { kind: 'read', status: 'in_progress', paths: null } }, { kind: 'user' }], session: null });
  assert.equal(thread.items.length, 1);
  assert.equal(thread.session.state, '');
  assert.doesNotThrow(() => timelineRows(thread));
  const page = P.reviewPage({ items: [{ ref: 'web/a', project: 'web', pr: { title: 'no number' }, changes: { files: '2' } }] });
  assert.equal(page.total, 1);
  assert.equal(page.items[0].pr, undefined);
  assert.equal(page.items[0].changes?.files, 0);
  assert.equal(page.items[0].risk, undefined);
  assert.equal(page.order, undefined);
  const ranked = P.reviewPage({ order: 'risk', items: [{ ref: 'web/a', project: 'web', risk: { score: '9', reasons: [{ code: 'large', count: 2 }, { count: 1 }, null] } }] });
  assert.equal(ranked.order, 'risk');
  assert.deepEqual(ranked.items[0].risk, { score: 0, reasons: [{ code: 'large', count: 2, unknown: undefined }] });
});

test('chat and agent events are checked before they reach the queries', () => {
  assert.equal(P.chatEvent({ seq: 1 }), undefined);
  assert.equal(P.chatEvent({ agent: 'web/lead' }), undefined);
  const ev = P.chatEvent({ agent: 'web/lead', seq: 1, item: { id: 'a1', kind: 'assistant', text: 'hi', images: null } });
  assert.ok(ev);
  const next = advance(P.chatThread(read('emptyThread')), [ev]);
  assert.notEqual(next, 'gap');
  if (next !== 'gap') assert.equal(next.items[0].text, 'hi');
  // An item without an id is no item: the event changes nothing but its seq.
  assert.equal(P.chatEvent({ agent: 'web/lead', seq: 2, item: { kind: 'user' } })?.item, undefined);
  assert.equal(P.agentChange({ state: 'running' }), undefined);
  assert.deepEqual(P.agentChange({ ref: 'web/a', state: null }), { ref: 'web/a', state: '', removed: false, queuePosition: undefined, waiting: undefined });
});

test('skills are safe to list, and one without a name is dropped', () => {
  assert.deepEqual(P.skills(null), []);
  const [one, ...rest] = P.skills([{ name: 'review-pr', description: null, active: true }, { description: 'nameless' }]);
  assert.deepEqual([one.name, one.description, one.active, one.userInvocable, rest], ['review-pr', '', true, false, []]);
});

test('a project chat’s sessions keep only the ones with an id and a ref', () => {
  const got = P.leadSessions([{ id: 'main', ref: 'web/lead', topic: 'Chat', agents: 2 }, { id: 'x' }, null, { id: 'prod', ref: 'web/lead.prod', agents: 'two' }]);
  assert.deepEqual(got.map((s) => [s.id, s.agents, s.topic]), [['main', 2, 'Chat'], ['prod', 0, '']]);
  assert.deepEqual(P.leadSessions(null), []);
});

test('a session output keeps the agents that have a ref, and pull requests with a number', () => {
  const got = P.sessionOutput({
    agents: [{ ref: 'web/agent-01', name: 'agent-01', working: true, pr: { number: 7, state: 'merged', checks: 'passing' } }, { name: 'nobody' }, { ref: 'web/agent-02', archived: true, pr: { state: 'open' } }],
  });
  assert.equal(got.length, 2);
  assert.equal(got[0].working, true);
  assert.equal(got[0].pr?.number, 7);
  assert.equal(got[1].archived, true);
  assert.equal(got[1].pr, undefined);
  assert.deepEqual(P.sessionOutput(null), []);
});

test('a session status event carries the project and its sessions as they stand', () => {
  const change = P.leadSessionStatus({ project: 'web', sessions: [{ id: 'prod', ref: 'web/lead.prod', status: 'needsYou', needsYou: 2, unread: 'yes' }, { id: 'broken' }] });
  assert.equal(change?.project, 'web');
  assert.equal(change?.sessions.length, 1, 'a session with no ref is dropped');
  assert.equal(change?.sessions[0].status, 'needsYou');
  assert.equal(change?.sessions[0].needsYou, 2);
  assert.equal(change?.sessions[0].unread, false, 'only true is unread');
  assert.equal(P.leadSessionStatus({ sessions: [] }), undefined);
});

test('a message from another person of a shared project keeps who wrote it', () => {
  const thread = P.chatThread({
    agent: 'shared/lead',
    seq: 3,
    items: [
      { id: 'u1', kind: 'user', text: 'mine' },
      { id: 'u2', kind: 'user', text: 'hers', author: { id: 'peer-ana', name: 'Ana' } },
      { id: 'n3', kind: 'notice', to: 'agent-12', text: 'told', author: { id: 'peer-ana', name: 'Ana', extra: 1 } },
      { id: 'u4', kind: 'user', text: 'odd', author: { id: 7, name: null } },
      { id: 'u5', kind: 'user', text: 'not a person', author: 'Ana' },
    ],
  });
  const author = (id: string) => thread.items.find((it) => it.id === id)?.author;
  assert.equal(author('u1'), undefined, 'this AgentBox’s own messages carry no author: they stay on the right');
  assert.deepEqual(author('u2'), { id: 'peer-ana', name: 'Ana' });
  assert.equal(author('n3')?.name, 'Ana');
  assert.deepEqual(author('u4'), { id: '', name: '' }, 'wrong types are zero values');
  assert.equal(author('u5'), undefined, 'an author that is no object is none');
  // The same through an event.
  const ev = P.chatEvent({ agent: 'shared/lead', seq: 4, item: { id: 'u6', kind: 'user', author: { id: 'peer-bruno', name: 'Bruno' } } });
  assert.equal(ev?.item?.author?.name, 'Bruno');
});

test('who is in the projects, as GET /v1/here and EventHere say it', () => {
  const at = '2026-11-25T09:00:00Z';
  const all = P.projectsHere([
    { project: 'shared', people: [{ id: 'peer-ana', name: 'Ana', project: 'shared', agent: 'agent-12', tab: 'desktop', since: at }, { id: '', name: 'Leo', project: 'shared', since: at }] },
    // Go writes a nil slice as null.
    { project: 'web', people: null },
    { people: [] },
    null,
  ]);
  assert.deepEqual(all.map((h) => h.project), ['shared', 'web']);
  assert.deepEqual(all[0].people.map((p) => [p.id, p.name, p.agent, p.tab, p.typing]), [['peer-ana', 'Ana', 'agent-12', 'desktop', false], ['', 'Leo', undefined, undefined, false]]);
  assert.deepEqual(all[1].people, []);
  assert.deepEqual(P.projectsHere({ error: 'nope' }), []);
  assert.deepEqual(P.projectsHere(null), []);
  // An event is one project's people; one that names none says nothing.
  assert.deepEqual(P.hereEvent({ project: 'shared', people: [{ id: 'peer-bruno', name: 'Bruno', project: 'shared', session: 'main', typing: true }, { name: 'no id' }, 7] })?.people.map((p) => [p.name, p.session, p.typing]), [['Bruno', 'main', true], ['no id', undefined, false]]);
  assert.equal(P.hereEvent({ people: [] }), undefined);
  assert.equal(P.hereEvent('here'), undefined);
});

test('a case keeps its claims with an id, and is empty from a daemon without one', () => {
  const c = P.reviewCase({ finish: 'f1', source: 'reviewer', claims: [{ id: 'c1', text: 'Tabs wrap', status: 'shown', evidence: [{ media: 'm1' }, { at: 2 }], mark: 'y' }, { text: 'no id' }], gaps: null });
  assert.equal(c.claims.length, 1);
  assert.deepEqual(c.claims[0].evidence, [{ media: 'm1' }]);
  assert.equal(c.claims[0].mark, 'y');
  assert.deepEqual(c.gaps, []);
  assert.deepEqual(P.reviewCase(null).claims, []);
});

test("a chat item read whole keeps its tool's output and diffs, made safe", () => {
  const it = P.chatItemWhole({ id: 't1', kind: 'tool', tool: { callId: 'c', output: 'ok\n', diffs: [{ path: 'a.go', newText: 'x', created: true }, { oldText: 'no path' }] } });
  assert.equal(it.tool?.output, 'ok\n');
  assert.deepEqual(it.tool?.diffs, [{ path: 'a.go', oldText: '', newText: 'x', created: true, truncated: false }]);
  assert.equal(P.chatItem({ id: 't2', kind: 'tool', tool: { callId: 'c' } })?.tool?.diffs, undefined);
  assert.throws(() => P.chatItemWhole({ kind: 'tool' }));
  assert.throws(() => P.chatItemWhole('<html>'));
});

test("a chat's sessions and tab groups are safe to order, whatever sent them", () => {
  const [s, ...rest] = P.leadSessions([{ id: 'a', ref: 'web/lead.a', pinned: 'yes', group: 4, snoozedUntil: null, closedAt: 1, computer: { id: 'mac', name: 'Mac' } }, { id: 'b' }, null]);
  assert.deepEqual([s.pinned, s.group, s.snoozedUntil, s.closedAt, s.computer], [false, undefined, undefined, undefined, { id: 'mac', name: 'Mac', online: false }]);
  assert.equal(rest.length, 0, 'one without its ref is dropped');
  assert.deepEqual(P.leadSessions([{ id: 'a', ref: 'web/lead.a', pinned: true, group: 'g1' }]).map((x) => [x.pinned, x.group, x.computer]), [[true, 'g1', undefined]]);
  assert.deepEqual(P.leadSessionGroups(null), []);
  assert.deepEqual(P.leadSessionGroups([{ id: 'g1', project: 'web', name: null, color: 'mint', collapsed: true, position: 2 }, { name: 'no id' }]), [{ id: 'g1', project: 'web', name: '', color: 'mint', collapsed: true, position: 2 }]);
});

test('a job told of by the event stream is kept when it can be told apart', () => {
  assert.equal(P.job({ id: 'j1', status: 'failed', error: 'the disk is full' })?.error, 'the disk is full');
  assert.equal(P.job({ id: 'j1', status: 'running', error: 3 })?.error, undefined);
  for (const bad of [null, 'j1', {}, { id: 'j1' }, { status: 'running' }]) assert.equal(P.job(bad), undefined);
});

test("the sidebar's folders and hidden projects are safe to group by, whatever sent them", () => {
  assert.deepEqual(P.sections(null), []);
  const [s, ...rest] = P.sections([{ id: 's1', name: null, color: 3, iconKind: 'image', iconVersion: 'x' }, { name: 'no id' }]);
  assert.deepEqual([s.name, s.color, s.iconKind, s.iconVersion, rest.length], ['', '', 'image', undefined, 0]);
  assert.deepEqual(P.sidebarLayout({ hidden: ['a', 4, null] }), { hidden: ['a'] });
  assert.deepEqual([P.sidebarLayout(null), P.sidebarLayout('<html>')], [{ hidden: [] }, { hidden: [] }]);
  assert.equal(P.projects([{ name: 'web' }])[0].section, '', 'a project of a computer with no folders');
});

test("a project's media is a page, or the plain list an older computer answers", () => {
  const m = { id: 'm1', kind: 'log', name: 'x', meta: null, size: null };
  assert.deepEqual([P.mediaPage({ items: [m, { kind: 'no id' }], next: 'c' }).items.length, P.mediaPage({ items: [m], next: '' }).next], [1, undefined]);
  assert.deepEqual([P.mediaPage([m]).items[0].meta, P.mediaPage([m]).items[0].size, P.mediaPage(null).items], [{}, 0, []]);
  const counts = P.mediaCounts({ total: 2, kinds: { log: 2, note: 'x' }, agents: [{ agent: 'web/a', name: 'a', count: 2 }, { name: 'b' }] });
  assert.deepEqual([counts.kinds, counts.agents.length, P.mediaCounts(null).kinds], [{ log: 2, note: 0 }, 1, {}]);
});

test("the VM's load is safe to measure by", () => {
  const m = P.memoryUsage({ hostTotal: 8, used: null, agents: null, zram: null });
  assert.deepEqual([m.hostTotal, m.used, m.agents, m.zram], [8, 0, [], undefined]);
  assert.deepEqual(P.cpuUsage(null).agents, []);
  assert.equal(P.version({ version: '1' }).server, undefined);
  assert.equal(P.version({ version: '1', server: { pool: 'aks' } }).server?.pool, 'aks');
});
