import assert from 'node:assert/strict';
import { test } from 'node:test';
import { lineReader, SharedLines } from './lines.ts';

test('lines are handed on whole, however they are cut', () => {
  const text = '{"a":"é"}\n{"b":2}\n\n{"c":"→"}\nrest';
  const bytes = Buffer.from(text);
  for (let size = 1; size <= bytes.length; size++) {
    const got: string[] = [];
    const feed = lineReader((lines) => got.push(...lines));
    for (let i = 0; i < bytes.length; i += size) feed(bytes.subarray(i, i + size));
    assert.deepEqual(got, ['{"a":"é"}', '{"b":2}', '{"c":"→"}'], `${size} bytes at a time`);
  }
});

test('windows asking for the same thing share one answer, a late one from its start', async () => {
  const shared = new SharedLines<string>();
  let asked = 0;
  let say!: (lines: string[]) => void;
  let finish!: (end: string) => void;
  const ask = (onLines: (lines: string[]) => void) => {
    asked++;
    say = onLines;
    return new Promise<string>((resolve) => (finish = resolve));
  };
  const [first, second, third]: string[][] = [[], [], []];
  const ends = [shared.read('a', (l) => first.push(...l), ask)];
  say(['1', '2']);
  ends.push(shared.read('a', (l) => second.push(...l), ask));
  say(['3']);
  finish('done');
  assert.deepEqual(await Promise.all(ends), ['done', 'done']);
  assert.deepEqual([first, second, asked], [['1', '2', '3'], ['1', '2', '3'], 1]);
  // It ended: the next asks again.
  void shared.read('a', () => {}, ask);
  assert.equal(asked, 2);
  // As does one after a change, and who reads the old one goes on.
  const old: string[] = [];
  void shared.read('a', (l) => old.push(...l), ask);
  const sayOld = say;
  shared.clear();
  void shared.read('a', (l) => third.push(...l), ask);
  assert.equal(asked, 3);
  sayOld(['x']);
  assert.deepEqual([old, third], [['x'], []]);
});
