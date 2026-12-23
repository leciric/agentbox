import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { agentModels } from './agentModels.ts';

const settings = {
  claudeModelChoices: [{ value: 'default', name: 'Default (recommended)' }, { value: 'opus', name: 'Opus' }],
  claudeModels: [],
  codexModelChoices: [{ value: '', name: 'Auto' }, { value: 'gpt-5', name: 'GPT-5' }],
} as unknown as T.Settings;
const values = (list: T.ChatOptionChoice[]) => list.map((c) => c.value);

test("the picker has the models of the project's tool, without the tool's own default", () => {
  assert.deepEqual(values(agentModels({ agentTool: '' }, settings)), ['opus']);
  assert.deepEqual(values(agentModels({ agentTool: 'codex' }, settings)), ['gpt-5']);
  assert.deepEqual(values(agentModels(undefined, undefined)), []);
});

test('a model already chosen stays, once', () => {
  assert.deepEqual(values(agentModels({ agentTool: '' }, settings, 'gone-1')), ['opus', 'gone-1']);
  assert.deepEqual(values(agentModels({ agentTool: '' }, settings, 'opus')), ['opus']);
});
