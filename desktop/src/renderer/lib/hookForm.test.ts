// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { argumentsProblem, errorField, timeoutProblem } from './hookForm.ts';

// The daemon's refusals, as internal/daemon/hooks.go and internal/hooks word them.
test('a refusal goes under the field it is about', () => {
  const cases: [string, ReturnType<typeof errorField>][] = [
    ['{{ticket}} names no variable: use one of agent, title, or alternatives like {{a | b}}', 'arguments'],
    ['the arguments aren’t JSON: unexpected end of JSON input', 'arguments'],
    ['the arguments must be a JSON object, like {"title": "{{title}}"}', 'arguments'],
    ['{{pr.url}} only has a value after the agent is retired: a before_create hook can’t use it', 'arguments'],
    ['the timeout must be between 1 and 300 seconds; 0 is the default, 30', 'timeout'],
    ['when "x": use vars.<name> to run only when that variable isn’t empty, or !vars.<name> only when it is', 'when'],
    ['only a before_create hook can be required: an after_retire one runs once the agent is already retired', 'required'],
    ['name the connector’s tool to call', 'tool'],
    ['this project has no connector jira: it has linear, slack', 'connector'],
    ['the connector slack is turned off in this project', 'connector'],
    ['a hook named linear-ticket already exists', 'name'],
    ['unknown event "later": use before_create or after_retire', 'form'],
  ];
  for (const [message, field] of cases) assert.equal(errorField(message), field, message);
});

test('the arguments must be a JSON object', () => {
  assert.equal(argumentsProblem('{"title": "{{title}}"}'), null);
  assert.equal(argumentsProblem(''), null);
  assert.equal(argumentsProblem('{"title": '), 'json');
  assert.equal(argumentsProblem('["a"]'), 'object');
  assert.equal(argumentsProblem('"text"'), 'object');
  assert.equal(argumentsProblem('null'), 'object');
});

test('the timeout is a whole number of seconds from 1 to 300', () => {
  for (const ok of ['1', '30', '300']) assert.equal(timeoutProblem(ok), false, ok);
  for (const bad of ['', '0', '301', '2.5', 'ten', '-1']) assert.equal(timeoutProblem(bad), true, bad);
});
