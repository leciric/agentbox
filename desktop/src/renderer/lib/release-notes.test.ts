// scripts/release-notes.mjs, which writes the notes What's new bundles:
// CHANGELOG.md and, for a nightly, each nightly's own changes from git.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { nightlyNotes, nightlyRanges, notesBody } from '../../../scripts/release-notes.mjs';
import { parseChangelog } from './changelog.ts';

test('notesBody groups PR titles as the changelog does, leaving out test, ci, docs and chore', () => {
  const body = notesBody([
    'feat: a new thing (#12)',
    'fix(hub): a broken thing (#13)',
    'perf: a faster thing',
    'refactor!: a moved thing (#14)',
    'chore(main): release 0.19.1',
    'docs: a page',
    'test: a test',
    'ci: a job',
    'Merge branch main',
    '',
  ]);
  assert.equal(
    body,
    [
      '### Added',
      '',
      '* a new thing ([#12](https://github.com/leciric/agentbox/issues/12))',
      '',
      '### Fixed',
      '',
      '* **hub:** a broken thing ([#13](https://github.com/leciric/agentbox/issues/13))',
      '* a faster thing',
      '',
      '### Changed',
      '',
      '* a moved thing ([#14](https://github.com/leciric/agentbox/issues/14))',
    ].join('\n'),
  );
  assert.equal(notesBody(['chore: nothing', 'ci: nothing either']), '');
});

test('nightlyRanges runs from the last release through each nightly since it, to HEAD', () => {
  const ranges = nightlyRanges(
    'v0.19.0',
    [
      'v0.19.0-nightly.20261208.245', // before 0.19.0: not since it
      'v0.19.1-nightly.20261210.250',
      'v0.19.1-nightly.20261209.246',
      'v0.19.1-nightly.20261211.260', // the one being built, rebuilt
      'v0.19.1-nightly.20261212.270', // newer than the one being built
      'v0.18.0',
    ],
    '0.19.1-nightly.20261211.260',
  );
  assert.deepEqual(ranges, [
    { version: '0.19.1-nightly.20261211.260', from: 'v0.19.1-nightly.20261210.250', to: 'HEAD' },
    { version: '0.19.1-nightly.20261210.250', from: 'v0.19.1-nightly.20261209.246', to: 'v0.19.1-nightly.20261210.250' },
    { version: '0.19.1-nightly.20261209.246', from: 'v0.19.0', to: 'v0.19.1-nightly.20261209.246' },
  ]);
  assert.deepEqual(nightlyRanges('v0.19.0', [], '0.19.1-nightly.20261209.1'), [{ version: '0.19.1-nightly.20261209.1', from: 'v0.19.0', to: 'HEAD' }]);
  assert.deepEqual(nightlyRanges('v0.19.0', [], '0.19.1'), []);
});

function repo(): { dir: string; git: (...args: string[]) => string; commit: (subject: string) => void } {
  const dir = mkdtempSync(join(tmpdir(), 'release-notes-'));
  const git = (...args: string[]) =>
    execFileSync('git', ['-C', dir, '-c', 'user.name=t', '-c', 'user.email=t@t', '-c', 'commit.gpgsign=false', '-c', 'tag.gpgsign=false', ...args], { encoding: 'utf8' });
  git('init', '-q');
  let n = 0;
  const commit = (subject: string) => {
    writeFileSync(join(dir, 'f'), String(n++));
    git('add', 'f');
    git('commit', '-q', '-m', subject);
  };
  return { dir, git, commit };
}

test('nightlyNotes writes a section per nightly since the release, each with only its own changes', (t) => {
  const { dir, git, commit } = repo();
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  commit('feat: old work (#1)');
  git('tag', 'v0.19.0');
  commit('fix: first fix (#2)');
  // A nightly of the release PR: tagged on release-please's commit, off main.
  git('checkout', '-q', '-b', 'release');
  commit('chore(main): release 0.19.1');
  git('tag', 'v0.19.1-nightly.20261209.1');
  git('checkout', '-q', '-');
  commit('feat: second thing (#3)');
  commit('docs: a page (#4)');

  const sections = parseChangelog(nightlyNotes(dir, '0.19.1-nightly.20261210.2'));
  assert.deepEqual(
    sections.map((s) => s.version),
    ['0.19.1-nightly.20261210.2', '0.19.1-nightly.20261209.1'],
  );
  assert.match(sections[0].body, /### Added\n\n\* second thing/);
  assert.doesNotMatch(sections[0].body, /first fix|old work|a page|release/);
  assert.match(sections[1].body, /### Fixed\n\n\* first fix/);
  assert.doesNotMatch(sections[1].body, /old work/);
});

test('nightlyNotes is empty for a release or dev build, and when git has no release tag', (t) => {
  const { dir, commit } = repo();
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  commit('feat: something (#1)');
  assert.equal(nightlyNotes(dir, '0.19.1-nightly.20261210.2'), '');
  assert.equal(nightlyNotes(dir, '0.19.1'), '');
  assert.equal(nightlyNotes(dir, 'dev'), '');
  assert.equal(nightlyNotes(join(dir, 'missing'), '0.19.1-nightly.20261210.2'), '');
});
