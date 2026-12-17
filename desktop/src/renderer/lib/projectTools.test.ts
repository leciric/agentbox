import assert from 'node:assert/strict';
import test from 'node:test';
import { usedTools } from './projectTools.ts';

test('a project uses its own tool, Claude Code when it names none', () => {
  assert.deepEqual([...usedTools({ name: 'shop', agentTool: '' })], ['claude']);
  assert.deepEqual([...usedTools({ name: 'shop', agentTool: 'codex' })], ['codex']);
});

test('a project uses the tools its own agents run, and no shell or other project’s', () => {
  const agents = [
    { project: 'shop', ai: 'cursor' },
    { project: 'shop', ai: '' },
    { project: 'shop', ai: 'claude' },
    { project: 'blog', ai: 'gemini' },
  ];
  assert.deepEqual([...usedTools({ name: 'shop', agentTool: 'codex' }, agents)].sort(), ['claude', 'codex', 'cursor']);
});
