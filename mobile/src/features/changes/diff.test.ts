import assert from 'node:assert/strict';
import { test } from 'node:test';
import { pullFileDiff, pullFiles } from '../../connection/parse.ts';
import { around, changesHref, fromPullFiles, gutterDigits, lineNumber, longest, parseNumstat, parsePatch, patchOf, shown, sourceOf, splitPath, totals } from './diff.ts';

test("an agent's changed files are the daemon's numstat lines, binary ones with no diff", () => {
  const files = parseNumstat('3\t1\tcmd/main.go\n-\t-\tlogo.png\n0\t12\tgo.sum\n');
  assert.deepEqual(files, [
    { path: 'cmd/main.go', added: 3, removed: 1, binary: false, noDiff: false },
    { path: 'logo.png', added: 0, removed: 0, binary: true, noDiff: true },
    { path: 'go.sum', added: 0, removed: 12, binary: false, noDiff: false },
  ]);
  assert.deepEqual(parseNumstat(''), []);
  assert.deepEqual(totals(files!), { added: 3, removed: 13 });
  // A daemon from before ?files=true answers with the whole diff.
  assert.equal(parseNumstat('diff --git a/x b/x\n--- a/x\n'), undefined);
});

test("a pull request's files, from GitHub, say which have no diff to show", () => {
  const files = fromPullFiles(
    pullFiles({
      files: [
        { path: 'a.go', status: 'modified', additions: 2, deletions: 1, hasDiff: true },
        { path: 'big.json', status: 'modified', additions: 9000, deletions: 0, hasDiff: false },
        { path: 'b.go', previousPath: 'old/b.go', status: 'renamed', additions: 0, deletions: 0, hasDiff: false },
        { path: 'icon.png', status: 'added', additions: 0, deletions: 0, hasDiff: false },
        { status: 'added' },
      ],
      truncated: null,
    }).files,
  );
  assert.deepEqual(
    files.map((f) => [f.path, f.noDiff, f.binary, f.previousPath]),
    [
      ['a.go', false, false, undefined],
      ['big.json', true, false, undefined],
      ['b.go', true, false, 'old/b.go'],
      ['icon.png', true, true, undefined],
    ],
  );
  assert.deepEqual(pullFiles(null), { files: [], truncated: false });
  assert.deepEqual(pullFileDiff({ path: 'a.go', patch: 7 }), { path: 'a.go', patch: '' });
});

test("one file's git diff loses its headers, and its lines are numbered on each side", () => {
  const git = [
    'diff --git a/src/x.ts b/src/x.ts',
    'index 1111111..2222222 100644',
    '--- a/src/x.ts',
    '+++ b/src/x.ts',
    '@@ -10,3 +10,3 @@ function f() {',
    ' keep',
    '-old',
    '+new',
    '\\ No newline at end of file',
    '',
  ].join('\n');
  const patch = patchOf(git);
  assert.ok(patch.startsWith('@@ -10,3'));
  assert.ok(!patch.includes('+++'));
  const lines = parsePatch(patch);
  assert.deepEqual(lines, [
    { kind: 'hunk', text: '@@ -10,3 +10,3 @@ function f() {' },
    { kind: 'context', text: 'keep', old: 10, new: 10 },
    { kind: 'del', text: 'old', old: 11 },
    { kind: 'add', text: 'new', new: 11 },
    { kind: 'note', text: 'No newline at end of file' },
  ]);
  assert.deepEqual(lines.map(lineNumber), [undefined, 10, 11, 11, undefined]);
  assert.equal(gutterDigits(lines), 2);
  assert.equal(gutterDigits(parsePatch('@@ -1000,1 +1000,1 @@\n-a\n+b')), 4);
  // A binary file's diff, or none at all, has no hunks.
  assert.equal(patchOf('diff --git a/i.png b/i.png\nBinary files differ\n'), '');
  assert.deepEqual(parsePatch(''), []);
});

test('a line shows tabs narrower, and the longest sets the width unwrapped', () => {
  assert.equal(shown('\tx\r'), '  x');
  assert.equal(longest(parsePatch('@@ -1 +1 @@\n-\t\tabcdefghijk\n+abc')), 15);
});

test('the Changes screen is found again from its route, a file at a time', () => {
  const agent = { project: 'web app', agent: 'agent-01' };
  const pull = { project: 'web', pr: 12 };
  assert.equal(changesHref(agent), '/changes/web%20app?agent=agent-01');
  assert.equal(changesHref(pull, 'src/a b.ts'), '/changes/web?pr=12&path=src%2Fa+b.ts');
  assert.deepEqual(sourceOf({ project: 'web app', agent: 'agent-01' }), agent);
  assert.deepEqual(sourceOf({ project: 'web', pr: '12', agent: 'x' }), pull);
  assert.equal(sourceOf({ project: 'web', pr: '0' }), undefined);
  assert.equal(sourceOf({ project: 'web', pr: '1x' }), undefined);
  assert.equal(sourceOf({ project: 'web' }), undefined);
  assert.equal(sourceOf({ agent: 'a' }), undefined);
  assert.deepEqual(sourceOf({ project: ['web'], agent: ['a', 'b'] }), { project: 'web', agent: 'a' });
});

test('a file knows its neighbours in the list, and its folder from its name', () => {
  const files = parseNumstat('1\t0\ta\n1\t0\tb/c.ts\n1\t0\td\n')!;
  assert.deepEqual(around(files, 'b/c.ts'), { index: 1, prev: files[0], next: files[2] });
  assert.deepEqual(around(files, 'a'), { index: 0, prev: undefined, next: files[1] });
  assert.deepEqual(around(files, 'gone'), { index: -1 });
  assert.deepEqual(splitPath('b/c.ts'), { dir: 'b/', name: 'c.ts' });
  assert.deepEqual(splitPath('README.md'), { dir: '', name: 'README.md' });
});
