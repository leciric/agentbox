import assert from 'node:assert/strict';
import { test } from 'node:test';
import { setLanguage } from '../../shared/i18n.ts';
import { active, progressContent, progressOf, progressURL, projectUpdate, statusLabels } from './progress.ts';

test('a push carries where its project stands', () => {
  const u = projectUpdate({ kind: 'needs_you', ref: 'web/agent-3', status: '{"working":2,"needYou":1}', projectTitle: 'Web shop', line: '1 needs you · 2 working' });
  assert.deepEqual(u, { project: 'web', title: 'Web shop', line: '1 needs you · 2 working', status: { working: 2, needYou: 1 } });
  // an older daemon's, or the test notification: nothing
  assert.equal(projectUpdate({ kind: 'needs_you', ref: 'web/agent-3' }), undefined);
  assert.equal(projectUpdate({ ref: 'web', status: 'not json' }), undefined);
  assert.equal(projectUpdate({ ref: 'web', status: '[1]' }), undefined);
  assert.equal(projectUpdate({ status: '{}' }), undefined);
  // what isn't a count is dropped; no name is the project's
  assert.deepEqual(projectUpdate({ ref: 'web', status: '{"working":"2","finished":1,"failed":-1}' }), { project: 'web', title: 'web', line: '', status: { finished: 1 } });
});

test('a project is in progress while an agent works or waits on you', () => {
  assert.equal(active({ working: 1 }), true);
  assert.equal(active({ needYou: 1, finished: 3 }), true);
  assert.equal(active({ finished: 3, toReview: 2, checksRed: 1 }), false);
  assert.equal(active({}), false);
});

test('progress is the todos while some are open, else the agents done', () => {
  assert.deepEqual(progressOf({ working: 2, finished: 1, todosDone: 3, todosTotal: 8 }), { done: 3, total: 8, unit: 'todos' });
  assert.deepEqual(progressOf({ working: 2, needYou: 1, finished: 1, failed: 1, todosDone: 8, todosTotal: 8 }), { done: 2, total: 5, unit: 'agents' });
  assert.deepEqual(progressOf({}), { done: 0, total: 0, unit: 'agents' });
});

test('the progress notification reads in the app language', () => {
  const u = { project: 'web', title: 'Web shop', line: '2 working', status: { working: 2, finished: 1 } };
  setLanguage('en-US');
  assert.deepEqual(progressContent(u), { title: 'Web shop', text: '2 working', subText: '1 of 3 agents done', done: 1, total: 3 });
  setLanguage('pt-BR');
  assert.equal(progressContent({ ...u, status: { working: 1, todosDone: 2, todosTotal: 5 } }).subText, '2 de 5 tarefas concluídas');
  setLanguage('en-US');
  assert.equal(progressURL('my app'), 'agentbox://chat/my%20app');
});

test("the phone sends its catalog's words for the daemon to fill", () => {
  setLanguage('pt-BR');
  const pt = statusLabels();
  assert.equal(pt.needYou, '{count, plural, one {# precisa de você} other {# precisam de você}}');
  assert.equal(pt.todos, 'Tarefas {done}/{total}');
  setLanguage('en-US');
  assert.equal(statusLabels().working, '{count} working');
  assert.equal(Object.keys(statusLabels()).length, 7);
});
