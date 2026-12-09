import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { arrangeFolders } from './phoneFolders.ts';

const p = (name: string, section = '') => ({ name, section }) as T.Project;
const s = (id: string, name: string) => ({ id, name, color: '' }) as T.Section;

test('folders in order, loose after, empty folders dropped, hidden apart unless active', () => {
  const projects = [p('a', 's2'), p('b', 's1'), p('c'), p('d', 's1'), p('e')];
  const r = arrangeFolders(projects, [s('s1', 'One'), s('s2', 'Two'), s('s3', 'Empty')], ['d', 'e'], new Set(['e']));
  assert.deepEqual(r.folders.map((f) => [f.section.id, f.projects.map((x) => x.name)]), [['s1', ['b']], ['s2', ['a']]]);
  assert.deepEqual(r.loose.map((x) => x.name), ['c', 'e']);
  assert.deepEqual(r.hidden.map((x) => x.name), ['d']);
});
