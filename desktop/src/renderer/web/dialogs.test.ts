import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

// On the phone a dialog is a sheet across the bottom: styles.css takes off the
// translate that centres it on the desktop. The build's Lightning CSS drops a
// translate that a transform follows in the same rule, and every confirmation
// then opened half off the screen, in the built page only.
test('the phone sheet keeps its translate in the built page', () => {
  const css = readFileSync(new URL('../styles.css', import.meta.url), 'utf8');
  const at = css.indexOf(':root[data-phone] [role="dialog"]:not([data-phone-sheet], .max-lg');
  const rule = css.slice(at, css.indexOf('}', at)).replace(/\/\*[\s\S]*?\*\//g, '');
  assert.match(rule, /translate: none;/);
  assert.doesNotMatch(rule, /transform:/);
});
