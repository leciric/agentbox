// Run with `npm test`.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

const css = readFileSync(new URL('../styles.css', import.meta.url), 'utf8').replaceAll(/\/\*[\s\S]*?\*\//g, '');

// The classes a rule's selector ends in: .a .b > svg is about .b.
const classes = (selector: string) => [...selector.matchAll(/\.([a-z][\w-]*)/g)].map((m) => m[1]);

// Endless animations hold still in a window out of focus, whatever they cost:
// one alone has it drawn at the display's refresh rate.
test('every endless animation is held while the window is out of focus', () => {
  const rules = [...css.matchAll(/([^{};]+)\{([^{}]*)\}/g)].map((m) => ({ selector: m[1].trim(), body: m[2] }));
  // Each selector of a list by itself, its :is() whole: some rules hold what is off screen too.
  const paused = rules.filter((r) => r.body.includes('animation-play-state: paused')).flatMap((r) => r.selector.split(/,(?![^(]*\))/));
  const held = new Set(paused.filter((selector) => selector.trim().startsWith('html[data-blurred] ')).flatMap(classes));
  const endless = rules.filter((r) => /animation:[^;]*\binfinite\b/.test(r.body)).map((r) => r.selector);
  assert.ok(endless.length > 10, `found only ${endless.length}`);
  // An ancestor's class holds what is in it (.ab-monitor *), and its parts are named after it.
  const isHeld = (name: string) => held.has(name) || [...held].some((h) => name.startsWith(`${h}-`));
  assert.deepEqual(
    endless.filter((selector) => !classes(selector).some(isHeld)),
    [],
  );
  // Tailwind's --animate-x is the class animate-x. The shimmer is .skeleton's.
  const utilities = [...css.matchAll(/--(animate-[\w-]+):[^;]*\binfinite\b/g)].map((m) => m[1]).filter((name) => name !== 'animate-shimmer');
  assert.deepEqual(
    utilities.filter((name) => !held.has(name)),
    [],
  );
});
