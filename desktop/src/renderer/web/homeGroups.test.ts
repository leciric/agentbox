import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { homeGroups, type HomeInput } from './homeGroups.ts';
import { foldOf } from './phoneFolders.ts';

const p = (name: string, section = '', over: Partial<T.Project> = {}) => ({ name, section, createdAt: '2026-01-01T00:00:00Z', ...over }) as T.Project;
const s = (id: string, name: string) => ({ id, name, color: '' }) as T.Section;
const sections = [s('s1', 'One'), s('s2', 'Two'), s('s3', 'Empty')];
const read = (input: Partial<HomeInput> & Pick<HomeInput, 'projects'>) => homeGroups({ sections, hidden: [], active: new Set(), ...input }).map((g) => [g.id, g.projects.map((x) => x.name)]);

test("the sections in their order, the rest in the daemon's, no empty list", () => {
  assert.deepEqual(read({ projects: [p('a', 's2'), p('z'), p('b', 's1'), p('c'), p('d', 's1')] }), [
    ['s:s1', ['b', 'd']],
    ['s:s2', ['a']],
    ['rest', ['z', 'c']],
  ]);
});

test('hidden projects go last, out of their section, unless something is going on in them', () => {
  const projects = [p('a', 's1'), p('b', 's1'), p('c'), p('d')];
  assert.deepEqual(read({ projects, hidden: ['b', 'c', 'd'], active: new Set(['d']) }), [
    ['s:s1', ['a']],
    ['rest', ['d']],
    ['hidden', ['c', 'b']],
  ]);
});

test('pins lead in their own order, out of their section, and are never hidden', () => {
  assert.deepEqual(read({ projects: [p('a', 's1'), p('b', 's1'), p('c')], pins: ['c', 'a'], hidden: ['a'] }), [
    ['pinned', ['c', 'a']],
    ['s:s1', ['b']],
  ]);
});

test('Idle is there only when the idle are grouped, and leaves the sections be', () => {
  const projects = [p('a', 's1'), p('busy'), p('quiet')];
  const active = new Set(['busy']);
  assert.deepEqual(read({ projects, active }), [['s:s1', ['a']], ['rest', ['busy', 'quiet']]]);
  assert.deepEqual(read({ projects, active, groupIdle: true }), [['s:s1', ['a']], ['rest', ['busy']], ['idle', ['quiet']]]);
});

test("another AgentBox's projects are a list of their own", () => {
  assert.deepEqual(read({ projects: [p('far', '', { remote: { owner: 'x' } as T.Project['remote'] }), p('near')] }), [['rest', ['near']], ['remote', ['far']]]);
});

test('Hidden starts folded and a section open, until tapped', () => {
  const hidden = { id: 'hidden', folded: true };
  const section = { id: 's:s1', folded: false };
  const none = new Set<string>();
  assert.deepEqual(foldOf(none, hidden), { folded: true, key: 'open:hidden' });
  assert.deepEqual(foldOf(none, section), { folded: false, key: 's:s1' });
  const tapped = new Set(['open:hidden', 's:s1']);
  assert.equal(foldOf(tapped, hidden).folded, false);
  assert.equal(foldOf(tapped, section).folded, true);
});
