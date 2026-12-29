import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { enUS } from '../../shared/i18n/en-US.ts';
import { ptBR } from '../../shared/i18n/pt-BR.ts';
import { agentRows, byWait, hasData, humanTime, parts, percentText, reasonText, sinceFor, stallRows, waited, waitedOn } from './resourceTime.ts';

const split = (model = 0, compute = 0, resourceWait = 0, waiting = 0, idle = 0, unmeasured = 0): T.ResourceSplit => ({
  modelMs: model,
  computeMs: compute,
  resourceWaitMs: resourceWait,
  waitingMs: waiting,
  idleMs: idle,
  measuredMs: model + compute + resourceWait + waiting + idle,
  unmeasuredMs: unmeasured,
});
const call = (over: Partial<T.ResourceCall>): T.ResourceCall => ({ project: 'p', agent: 'a', tool: 'Bash', at: '', ms: 10, waitMs: 0, cpuMs: 0, diskMs: 0, memoryMs: 0, ...over });
const time = (agent: string, wait: number, notMeasured?: string): T.AgentResourceTime => ({ project: 'p', agent, notMeasured, split: split(0, 0, wait), stalls: {} });

test('the percentages add up to 100 whatever the rounding', () => {
  for (const s of [split(1, 1, 1), split(1, 1, 1, 1, 1), split(333, 333, 334), split(1, 0, 0, 0, 999999), split(7, 11, 13, 17, 19), split(5)]) {
    assert.equal(parts(s).reduce((a, p) => a + p.percent, 0), 100);
  }
});

test('unmeasured time is no part of the bar', () => {
  assert.deepEqual(parts(split(1, 1, 0, 0, 0, 1000)).map((p) => p.percent), [50, 50, 0, 0, 0]);
  assert.deepEqual(parts(split(0, 0, 0, 0, 0, 1000)), []);
  assert.equal(hasData(split(0, 0, 0, 0, 0, 1000), {}, []), true);
  assert.equal(hasData(split(), {}, []), false);
  assert.equal(hasData(split(), {}, [], 0), true);
});

test('a share too small to round is not said as 0', () => {
  assert.equal(percentText(1, 0), '<1%');
  assert.equal(percentText(0, 0), '0%');
});

test('a missing resource is unknown, not zero', () => {
  const rows = stallRows({ cpu: { someMs: 50, fullMs: 0, measuredMs: 100 }, disk: { someMs: 0, fullMs: 0, measuredMs: 0 } });
  assert.deepEqual(rows[0].full, { ms: 0, percent: '0%' });
  assert.deepEqual(rows[0].some, { ms: 50, percent: '50%' });
  assert.deepEqual(rows[1], { resource: 'disk', full: null, some: null });
  assert.deepEqual(rows[2], { resource: 'memory', full: null, some: null });
});

test("a whole machine's CPU full stall is unknown", () => {
  const cpu = { someMs: 50, fullMs: 0, measuredMs: 100 };
  const [c, d] = stallRows({ cpu, disk: cpu }, true);
  assert.equal(c.full, null);
  assert.equal(c.some?.ms, 50);
  assert.equal(d.full?.ms, 0);
});

test('a call names what it waited for longest, and one that waited for nothing is left out', () => {
  assert.equal(waitedOn(call({ cpuMs: 1, diskMs: 5, memoryMs: 2 })), 'disk');
  assert.equal(waitedOn(call({ memoryMs: 2 })), 'memory');
  assert.equal(waitedOn(call({})), undefined);
  assert.equal(waited([call({}), call({ waitMs: 1 })]).length, 1);
});

test('agents go by resource wait, pool agents with nothing measured last', () => {
  const pool = "pool agents aren't measured";
  assert.deepEqual(byWait([time('a', 1), time('pool', 0, pool), time('b', 9), time('idle', 0)]).map((a) => a.agent), ['b', 'a', 'idle', 'pool']);
});

test('the known not-measured reasons are translated, an unknown one shown as it arrives', () => {
  for (const catalog of [enUS, ptBR]) {
    const t = (key: keyof typeof enUS) => catalog[key];
    assert.equal(reasonText("pool agents aren't measured", t), catalog['time.reason.pool']);
    assert.equal(reasonText("terminal agents aren't measured", t), catalog['time.reason.terminal']);
    assert.equal(reasonText('something else', t), 'something else');
    assert.equal(reasonText('toString', t), 'toString');
  }
  assert.notEqual(ptBR['time.reason.terminal'], enUS['time.reason.terminal']);
});

test('a removed agent is not linked, nor taken for the agent that has its name now', () => {
  const live = [{ ref: 'p/a', title: 'The new one' }];
  const rows = agentRows([{ ...time('a', 1), removed: true }, time('a', 2), { ...time('a', 0), removed: true }], live);
  assert.deepEqual(rows.map((r) => [r.name, r.open, !!r.time.removed]), [['The new one', 'p/a', false], ['a', undefined, true], ['a', undefined, true]]);
  assert.equal(new Set(rows.map((r) => r.key)).size, 3);
});

test('durations read in at most two units', () => {
  assert.deepEqual(
    [0, 200, 45_000, 200_000, 1_200_000, 3_599_999, 12_000_000, 3_600_000, 90_000_000, 172_800_000].map(humanTime),
    ['0 s', '<1 s', '45 s', '3 min 20 s', '20 min', '1 h', '3 h 20 min', '1 h', '1 d 1 h', '2 d'],
  );
});

test('a duration just under an hour is an hour, not 60 min', () => {
  assert.equal(humanTime(3_570_000), '1 h');
  assert.equal(humanTime(3_569_000), '59 min');
});

test('a range starts that long ago', () => {
  assert.equal(sinceFor('24h', Date.parse('2026-12-28T10:00:00Z')), '2026-12-27T10:00:00.000Z');
});
