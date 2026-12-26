import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { menuItems, triggerAt, withPicked } from './skillMenu.ts';

const skill = (name: string, more: Partial<T.Skill> = {}) => ({ name, description: `${name} it`, active: true, userInvocable: true, ...more }) as T.Skill;
const skills = [skill('review-pr'), skill('deploy'), skill('off', { active: false }), skill('auto', { userInvocable: false })];
const commands = [{ name: 'compact', description: 'Compact' }, { name: 'deploy', description: 'Same as the skill' }];
const names = (text: string, cursor = text.length) => {
  const at = triggerAt(text, cursor);
  return at && menuItems(at, skills, commands).map((i) => `${i.kind}:${i.name}`);
};

test('"/" lists the skills the chat may use, then the other commands, each once', () => {
  assert.deepEqual(names('/'), ['skill:deploy', 'skill:review-pr', 'command:compact']);
  assert.deepEqual(names('/rev'), ['skill:review-pr']);
  assert.deepEqual(names('/comp'), ['command:compact']);
  assert.deepEqual(names('/home/me'), []);
});

test('only at the start of the message, and until a space', () => {
  assert.equal(names('look at /rev'), undefined);
  assert.equal(names('/review-pr 12'), undefined);
  assert.equal(names(''), undefined);
});

test('"$" lists the skills anywhere, by where the cursor is', () => {
  assert.deepEqual(names('please $de'), ['skill:deploy']);
  assert.equal(names('please $de now'), undefined);
  assert.deepEqual(names('please $de now', 10), ['skill:deploy']);
  assert.equal(names('costs5$de'), undefined);
});

test('a skill goes in as $name and a command as /name, in place of what was typed', () => {
  const pick = (text: string, cursor = text.length, i = 0) => {
    const at = triggerAt(text, cursor)!;
    return withPicked(text, at, menuItems(at, skills, commands)[i]);
  };
  assert.equal(pick('/rev'), '$review-pr ');
  assert.equal(pick('/comp'), '/compact ');
  assert.equal(pick('please $de now', 10), 'please $deploy now');
});

test('skills not read yet leave the commands', () => {
  assert.deepEqual(menuItems(triggerAt('/', 1)!, undefined, commands).map((i) => i.name), ['compact', 'deploy']);
});
