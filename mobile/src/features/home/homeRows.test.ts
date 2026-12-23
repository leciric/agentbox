import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { decodeFolds, homeRows, needYou, standing, toggleFold, type HomeRowsInput, type StandingInput } from './homeRows.ts';

const p = (name: string, section = '') => ({ name, displayName: '', section, createdAt: '2026-01-01T00:00:00Z' }) as T.Project;
const s = (id: string, name: string) => ({ id, name, color: '' }) as T.Section;
const projects = [p('a', 's1'), p('b', 's1'), p('c', 's2'), p('d'), p('e')];
const sections = [s('s1', 'Work'), s('s2', 'Side'), s('s3', 'Empty')];
// rows reads as "> folder", "v folder" when open, the project, and "! project" when brief.
const rows = (input: Partial<HomeRowsInput>) =>
  homeRows({ projects, sections, hidden: [], active: new Set(), needs: new Set(), shown: (input.projects ?? projects).map((x) => x.name), searching: false, sidebarOrder: true, toggled: new Set(), ...input }).map((r) =>
    r.kind === 'folder' ? `${r.folded ? '>' : 'v'} ${r.group.id}` : `${r.brief ? '! ' : ''}${r.project.name}`,
  );

test("projects are under the user's folders, then the rest, then Hidden, folded", () => {
  assert.deepEqual(rows({ hidden: ['e'] }), ['v s:s1', 'a', 'b', 'v s:s2', 'c', 'v rest', 'd', '> hidden']);
  assert.deepEqual(rows({ hidden: ['e'], toggled: new Set(['open:hidden', 's:s1']) }), ['> s:s1', 'v s:s2', 'c', 'v rest', 'd', 'v hidden', 'e']);
});

test('a computer that refuses the folders still has every project listed, with no heading', () => {
  assert.deepEqual(rows({ sections: undefined, hidden: undefined }), ['a', 'b', 'c', 'd', 'e']);
  // Only one of the two refused.
  assert.deepEqual(rows({ sections: undefined, hidden: ['e'] }), ['a', 'b', 'c', 'd', '> hidden']);
  // Folders read as none, though the projects name some.
  assert.deepEqual(rows({ sections: [], hidden: [] }), ['a', 'b', 'c', 'd', 'e']);
});

test('what needs the user stays in view when its folder is folded', () => {
  const toggled = new Set(['s:s1', 's:s2']);
  assert.deepEqual(rows({ toggled, needs: new Set(['b']) }), ['> s:s1', '! b', '> s:s2', 'v rest', 'd', 'e']);
  const [folder] = homeRows({ projects, sections, hidden: [], active: new Set(), needs: new Set(['b']), shown: ['a', 'b'], searching: false, sidebarOrder: true, toggled });
  assert.deepEqual(folder.kind === 'folder' && [folder.count, folder.needs, folder.toggle], [2, 1, 's:s1']);
  // A hidden one with something going on is back in its own place.
  assert.deepEqual(rows({ hidden: ['b', 'e'], needs: new Set(['b']), active: new Set(['b']) }), ['v s:s1', 'a', 'b', 'v s:s2', 'c', 'v rest', 'd', '> hidden']);
});

test('a search shows what it finds in every folder, folded or hidden, and folds none', () => {
  const found = homeRows({ projects, sections, hidden: ['e'], active: new Set(), needs: new Set(), shown: ['b', 'e'], searching: true, sidebarOrder: true, toggled: new Set(['s:s1']) });
  assert.deepEqual(found.map((r) => (r.kind === 'folder' ? [r.group.id, r.folded, r.toggle] : r.project.name)), [['s:s1', false, undefined], 'b', ['hidden', false, undefined], 'e']);
});

test('recent first orders the projects within each folder, and the folders stay', () => {
  const shown = ['e', 'c', 'b', 'd', 'a'];
  assert.deepEqual(rows({ shown, sidebarOrder: false }), ['v s:s1', 'b', 'a', 'v s:s2', 'c', 'v rest', 'e', 'd']);
  assert.deepEqual(rows({ shown }), ['v s:s1', 'a', 'b', 'v s:s2', 'c', 'v rest', 'd', 'e']);
});

test('every row has a key of its own, a project named as a folder included', () => {
  const list = homeRows({ projects: [p('rest'), p('hidden', 's1')], sections, hidden: [], active: new Set(), needs: new Set(), shown: ['rest', 'hidden'], searching: false, sidebarOrder: true, toggled: new Set() });
  assert.equal(new Set(list.map((r) => r.key)).size, list.length);
});

const agent = (ref: string, more: Partial<T.Agent> = {}) => ({ ref, project: ref.split('/')[0], name: ref.split('/')[1], state: 'stopped', ...more }) as T.Agent;
const ask = (ref: string, status: string, kind?: string) => ({ ref, project: ref.split('/')[0], status, kind }) as T.Question;
const stands = (input: Partial<StandingInput>) => {
  const { active, needs } = standing({ agents: [], questions: [], review: [], names: [], chats: [], sessions: [], ...input });
  return { active: [...active].sort(), needs: [...needs].sort() };
};

test('an agent that asks or failed needs the user; one at work or to review is only active', () => {
  const agents = [
    agent('asks/a', { state: 'running', chat: 'waiting' }),
    agent('failed/a', { state: 'running', chat: 'error' }),
    agent('works/a', { state: 'running', chat: 'running' }),
    agent('review/a', { state: 'running', chat: 'ready', outcome: 'done' }),
    agent('quiet/a'),
  ];
  assert.deepEqual(stands({ agents, review: [{ ref: 'review/a' }] }), { active: ['asks', 'failed', 'review', 'works'], needs: ['asks', 'failed'] });
});

test("a question passed on, a credential request, and any of a chat's sessions waiting need the user", () => {
  const agents = ['q', 'cred', 'lead'].map((x) => agent(`${x}/a`));
  assert.deepEqual(stands({ agents, questions: [ask('q/a', 'escalated'), ask('cred/a', 'pending', 'github'), ask('lead/a', 'pending')] }).needs, ['cred', 'q'], "one its lead still answers isn't the user's");
  assert.deepEqual(stands({ names: ['one', 'two', 'three'], chats: ['ready', 'running', 'error'], sessions: [[{ chat: 'ready' }, { chat: 'waiting' }], undefined, []] }), { active: ['one', 'three', 'two'], needs: ['one', 'three'] });
});

test('what the phone kept of the folds is read whatever it is, and a tap turns one over', () => {
  assert.deepEqual([...decodeFolds(['a', 3, 'b'])], ['a', 'b']);
  assert.equal(decodeFolds({}).size + decodeFolds(undefined).size, 0);
  const once = toggleFold(new Set(['x']), 's:s1');
  assert.deepEqual([[...once], [...toggleFold(once, 's:s1')]], [['x', 's:s1'], ['x']]);
});

test('an agent that asks is counted once, beside its question', () => {
  assert.equal(needYou(['web/a'], [ask('web/a', 'escalated')]), 1);
  assert.equal(needYou(['web/a', 'web/b'], [ask('web/a', 'escalated'), ask('web/a', 'escalated')]), 3);
  assert.equal(needYou([], []), 0);
});

test('a credential request counts as its agent’s row says it needs you; a question its lead still answers does not', () => {
  assert.equal(needYou([], [ask('web/a', 'pending', 'github')]), 1);
  assert.equal(needYou(['web/a'], [ask('web/a', 'pending', 'secret'), ask('web/b', 'pending')]), 1);
  assert.equal(needYou([], [ask('web/a', 'answered', 'github')]), 0);
});
