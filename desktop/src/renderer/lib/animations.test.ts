// Run with `npm test`.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

const css = readFileSync(new URL('../styles.css', import.meta.url), 'utf8').replaceAll(/\/\*[\s\S]*?\*\//g, '');

// What the compositor moves by itself. Anything else has the page paint again
// at the display's refresh rate, 165 times a second on some, for as long as
// the animation shows.
const composited = new Set(['transform', 'translate', 'scale', 'rotate', 'opacity', 'animation-timing-function']);

// Shown only while something loads.
const brief = new Set(['shimmer']);

test('what animates without end moves by transform and opacity only', () => {
  // Written in parts, an animation's name and its lack of an end are apart, and
  // this test wouldn't see it.
  assert.doesNotMatch(css, /animation-iteration-count\s*:/, 'use the animation shorthand');
  const frames = new Map<string, string>();
  for (const m of css.matchAll(/@keyframes\s+([\w-]+)\s*\{((?:[^{}]*\{[^{}]*\})*)/g)) frames.set(m[1], m[2]);
  const endless = [...css.matchAll(/(?:animation|--animate-[\w-]+):([^;]*\binfinite\b[^;]*);/g)].flatMap((m) =>
    m[1]
      .split(',')
      .filter((one) => /\binfinite\b/.test(one))
      .flatMap((one) => one.split(/\s+/).filter((word) => frames.has(word))),
  );
  assert.ok(endless.includes('chat-shine') && endless.includes('glow'), `found only ${endless.join(', ')}`);
  for (const name of new Set(endless.filter((one) => !brief.has(one)))) {
    const moved = [...(frames.get(name) ?? '').matchAll(/([\w-]+)\s*:/g)].map((m) => m[1]);
    assert.deepEqual(
      moved.filter((property) => !composited.has(property)),
      [],
      `@keyframes ${name}`,
    );
  }
});
