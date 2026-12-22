// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { choiceName, claudeChoices, currentFirst, groupChoices, isRecommended, losesFullWindow, matchesQuery, unavailableValue } from './modelChoices.ts';

const choice = (value: string, name: string, group?: string, description?: string): T.ChatOptionChoice => ({ value, name, group, description });

test('groupChoices keeps ungrouped choices in one unnamed group', () => {
  const groups = groupChoices([choice('a', 'A'), choice('b', 'B')]);
  assert.deepEqual(
    groups.map((g) => g.name),
    [''],
  );
  assert.equal(groups[0].choices.length, 2);
});

test('groupChoices starts a new group only when the heading changes', () => {
  const groups = groupChoices([choice('a', 'A', 'X'), choice('b', 'B', 'X'), choice('c', 'C', 'Y'), choice('d', 'D', 'X')]);
  assert.deepEqual(
    groups.map((g) => g.name),
    ['X', 'Y', 'X'],
  );
  assert.equal(groups[0].choices.length, 2);
});

test('isRecommended marks the "default" value or a name that says recommended', () => {
  assert.equal(isRecommended(choice('default', 'Default (recommended)')), true);
  assert.equal(isRecommended(choice('opus', 'Opus, recommended for hard tasks')), true);
  assert.equal(isRecommended(choice('sonnet', 'Sonnet')), false);
});

test('choiceName strips a trailing "(recommended)"', () => {
  assert.equal(choiceName(choice('default', 'Default (recommended)')), 'Default');
  assert.equal(choiceName(choice('sonnet', 'Sonnet')), 'Sonnet');
});

test('matchesQuery checks the name, description and value', () => {
  const c = choice('claude-opus', 'Opus', undefined, 'Best for hard problems');
  assert.equal(matchesQuery(c, ''), true);
  assert.equal(matchesQuery(c, 'opus'), true);
  assert.equal(matchesQuery(c, 'HARD'), true);
  assert.equal(matchesQuery(c, 'claude-opus'), true);
  assert.equal(matchesQuery(c, 'haiku'), false);
});

test('unavailableValue is undefined for no choice, or one still on the menu', () => {
  const choices = [choice('a', 'A'), choice('b', 'B')];
  assert.equal(unavailableValue(choices, ''), undefined);
  assert.equal(unavailableValue(choices, 'a'), undefined);
  assert.equal(unavailableValue(choices, 'gone'), 'gone');
});

test('currentFirst puts the chosen model at the top of the menu', () => {
  const groups = currentFirst(groupChoices([choice('default', 'Default'), choice('sonnet', 'Sonnet'), choice('opus', 'Opus')]), 'opus');
  assert.deepEqual(
    groups[0].choices.map((c) => c.value),
    ['opus', 'default', 'sonnet'],
  );
  assert.equal(currentFirst(groupChoices([choice('a', 'A')]), 'missing').length, 1);
});

test('claudeChoices: a hidden model in use keeps its name, and no other comes back', () => {
  const settings = {
    claudeModelChoices: [{ value: 'default', name: 'Default' }, { value: 'opus', name: 'Opus 5.6' }],
    claudeModels: [
      { value: 'default', name: 'Default' },
      { value: 'opus', name: 'Opus 5.6' },
      { value: 'haiku', name: 'Haiku 5.5', hidden: true },
      { value: 'claude-next-9', name: 'Next 9', added: true, hidden: true },
    ],
  } as unknown as T.Settings;
  const values = (...inUse: string[]) => claudeChoices(settings, ...inUse).map((c) => c.value);
  assert.deepEqual(values(''), ['default', 'opus']);
  assert.deepEqual(values('opus'), ['default', 'opus']);
  assert.deepEqual(values('claude-next-9', ''), ['default', 'opus', 'claude-next-9']);
  assert.equal(claudeChoices(settings, 'haiku').at(-1)?.name, 'Haiku 5.5');
  assert.deepEqual(claudeChoices(undefined, 'opus'), []);
});

test('losesFullWindow: only a 1M default on a model without that window', () => {
  const settings = { claudeContextWindows: { default: [200_000, 1_000_000], opus: [200_000, 1_000_000], haiku: [200_000] } } as unknown as T.Settings;
  assert.equal(losesFullWindow(settings, '1000000', 'opus'), false);
  assert.equal(losesFullWindow(settings, '1000000', 'haiku'), true);
  assert.equal(losesFullWindow(settings, '1000000', 'claude-next-9'), true);
  assert.equal(losesFullWindow(settings, '', 'haiku'), false);
});
