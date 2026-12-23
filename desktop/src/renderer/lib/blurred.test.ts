// Run with `npm test`.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

const css = readFileSync(new URL('../styles.css', import.meta.url), 'utf8').replaceAll(/\/\*[\s\S]*?\*\//g, '');

// The selectors of a rule, :is() written out and conditions ([data-x], :hover) left out.
function selectorsOf(rule: string): string[] {
  return rule.split(/,(?![^(]*\))/).flatMap((selector) => {
    const list = /:is\(([^)]*)\)/.exec(selector);
    const each = list ? list[1].split(',').map((one) => selector.replace(list[0], one.trim())) : [selector];
    return each.map((one) => one.replaceAll(/\[[^\]]*\]|(?<!:):(?!:)[\w-]+(\([^)]*\))?/g, '').trim());
  });
}

// holds reports whether the rule for held is about what animated selects: the
// same element or pseudo-element, or what is in it (.ab-monitor *), whose parts
// are named after it.
function holds(held: string, animated: string): boolean {
  if (!held.endsWith(' *')) return animated === held || animated.endsWith(` ${held}`);
  const parts = animated.split(/[\s>]+/);
  const of = held.slice(0, -2);
  return !animated.includes('::') && (parts.slice(0, -1).includes(of) || (parts.at(-1) ?? '').startsWith(`${of}-`));
}

// Endless animations hold still in a window out of focus, whatever they cost:
// one alone has it drawn at the display's refresh rate.
test('every endless animation is held while the window is out of focus', () => {
  const rules = [...css.matchAll(/([^{};]+)\{([^{}]*)\}/g)].map((m) => ({ selector: m[1].trim(), body: m[2] }));
  const blurred = 'html[data-blurred] ';
  const held = rules
    .filter((r) => r.body.includes('animation-play-state: paused'))
    .flatMap((r) => r.selector.split(/,(?![^(]*\))/))
    .filter((selector) => selector.trim().startsWith(blurred))
    .flatMap((selector) => selectorsOf(selector.trim().slice(blurred.length)));
  const endless = rules.filter((r) => /animation:[^;]*\binfinite\b/.test(r.body)).flatMap((r) => selectorsOf(r.selector));
  assert.ok(endless.length > 10, `found only ${endless.length}`);
  // Tailwind's --animate-x is the class animate-x. The shimmer is .skeleton's.
  const utilities = [...css.matchAll(/--(animate-[\w-]+):[^;]*\binfinite\b/g)].map((m) => `.${m[1]}`).filter((name) => name !== '.animate-shimmer' && name !== '.animate-glow');
  assert.deepEqual(
    [...endless, ...utilities].filter((selector) => !held.some((h) => holds(h, selector))),
    [],
  );
});
