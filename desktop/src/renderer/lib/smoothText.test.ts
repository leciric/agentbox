import assert from 'node:assert/strict';
import { test } from 'node:test';
import { cutAt, drainMs, revealStep, splitBlocks } from './smoothText.ts';

const words = (n: number) => Array.from({ length: n }, (_, i) => `word${i}`).join(' ') + ' ';

// play feeds text in at a rate (characters a second, in 50ms batches as the
// daemon flushes them), revealing at 60fps, and returns how far behind the
// shown text was at each frame, in characters, and when the reveal caught up.
function play(text: string, rate: number, endAt = Infinity) {
  const frame = 1000 / 60;
  let shown = 0;
  const lags: number[] = [];
  for (let t = 0; t < 120_000; t += frame) {
    const arrived = text.slice(0, Math.min(text.length, Math.floor(Math.floor(t / 50) * 50 * (rate / 1000))));
    const streaming = arrived.length < text.length && t < endAt;
    const before = shown;
    shown = revealStep(arrived, shown, frame, streaming);
    assert.ok(shown >= before, 'never goes back');
    lags.push(arrived.length - shown);
    if (!streaming && shown === text.length) return { lags, caughtUp: t };
  }
  throw new Error('never caught up');
}

test('the reveal keeps the pace text arrives at, about drainMs behind it', () => {
  for (const rate of [60, 300, 2000]) {
    const { lags } = play(words(400), rate);
    const steady = lags.slice(60, -60);
    const worst = Math.max(...steady);
    // Behind by at most about drainMs' worth of text, plus a batch and a word.
    assert.ok(worst <= (rate * (drainMs + 50)) / 1000 + 16, `${rate}/s: ${worst} behind`);
  }
});

test('the reveal moves every frame, not in batches', () => {
  const text = words(200);
  let shown = 0;
  let still = 0;
  const arrived = text.slice(0, 600);
  for (let i = 0; i < 20; i++) {
    const next = revealStep(arrived, shown, 1000 / 60, true);
    if (next === shown) still++;
    shown = next;
  }
  assert.ok(still <= 2, `stood still for ${still} of 20 frames`);
  assert.ok(shown < 600, 'and does not show it all at once');
});

test('once the stream ends, the rest is caught up fast', () => {
  const text = words(300);
  let shown = 0;
  for (let t = 0; t < 1000 / 60; t += 1000 / 60) shown = revealStep(text, shown, 1000 / 60, true);
  let frames = 0;
  while (shown < text.length) {
    shown = revealStep(text, shown, 1000 / 60, false);
    frames++;
  }
  assert.ok(frames <= 40, `${frames} frames`);
  assert.ok(frames > 1, 'not snapped in');
});

test('a long frame (a hidden window) catches up', () => {
  const text = words(100);
  assert.equal(revealStep(text, 0, 2000, true), text.length);
});

test('the reveal stops at the end of a word', () => {
  const text = 'The quick brown fox jumps over the lazy dog and keeps running far away. ';
  let shown = 0;
  while (shown < text.length) {
    shown = revealStep(text, shown, 1000 / 60, true);
    assert.ok(shown === text.length || /\s/.test(text[shown]), `cut inside a word at ${shown}: ${JSON.stringify(text.slice(0, shown))}`);
  }
});

test('a word still arriving waits for its end while streaming', () => {
  assert.equal(revealStep('Hello wor', 5, 1000, true), 5);
  assert.equal(revealStep('Hello wor', 5, 1000, false), 9);
});

test('cutAt never splits a character', () => {
  const emoji = '👩🏽‍💻';
  const text = `${emoji}${emoji}${emoji}`;
  for (let at = 1; at < text.length; at++) assert.equal(cutAt(text, at) % emoji.length, 0, `at ${at}`);
  assert.equal(cutAt('cafés', 4), 5);
});

test('splitBlocks splits at blank lines and joins back to the text', () => {
  const text = '# Title\n\nFirst paragraph\nstill first.\n\nSecond.\n\n```go\nfunc a() {\n\n}\n```\n\nAfter the code.\n';
  const blocks = splitBlocks(text);
  assert.equal(blocks.join(''), text);
  assert.deepEqual(blocks, ['# Title\n\n', 'First paragraph\nstill first.\n\n', 'Second.\n\n', '```go\nfunc a() {\n\n}\n```\n\n', 'After the code.\n']);
});

test('splitBlocks keeps an open fence in the last block', () => {
  const text = 'Here:\n\n```ts\nconst a = 1;\n\nconst b = 2;\n';
  assert.deepEqual(splitBlocks(text), ['Here:\n\n', '```ts\nconst a = 1;\n\nconst b = 2;\n']);
});

test('splitBlocks keeps what markdown joins together', () => {
  // A loose list, an item's continuation, and the list's next item after it.
  for (const text of ['- one\n\n- two\n', '1. one\n\n2. two\n', '- one\n\n  more of one\n\n- two\n', '- one\n\n  ```sh\n  run\n  ```\n'])
    assert.deepEqual(splitBlocks(text), [text]);
  // Reference links: the definition may be in another block.
  const refs = 'See [the docs][d].\n\n[d]: https://example.com\n';
  assert.deepEqual(splitBlocks(refs), [refs]);
  // A list after a paragraph starts a block of its own.
  assert.deepEqual(splitBlocks('Intro.\n\n- a\n'), ['Intro.\n\n', '- a\n']);
});

test('splitBlocks: the growing block is the last, and finished blocks stay the same as text arrives', () => {
  const text = 'One.\n\nTwo two.\n\nThree three three.\n\n- a\n- b\n\nEnd.';
  let previous: string[] = [];
  for (let n = 1; n <= text.length; n++) {
    const blocks = splitBlocks(text.slice(0, n));
    assert.equal(blocks.join(''), text.slice(0, n));
    // What was finished before is still finished, and the same.
    for (let i = 0; i < previous.length - 1; i++) assert.equal(blocks[i], previous[i]);
    previous = blocks;
  }
  assert.equal(previous.length, 5);
});
