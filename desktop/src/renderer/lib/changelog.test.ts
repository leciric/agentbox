// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { arrowMove, compareVersions, isNightly, movePage, parseChangelog, releasedSections, startIndex, whatsNewPages, withNightlies } from './changelog.ts';

const sample = `# Changelog

## Unreleased

### Added

- Something not released yet.

## 0.4.0

### Added

- A thing 0.4.0 added.

## 0.3.0

### Fixed

- A bug 0.3.0 fixed.
`;

test('parseChangelog splits on version headings, dropping the title before the first one', () => {
  const sections = parseChangelog(sample);
  assert.deepEqual(
    sections.map((s) => s.version),
    ['Unreleased', '0.4.0', '0.3.0'],
  );
  assert.match(sections[1].body, /A thing 0.4.0 added/);
});

test('releasedSections skips Unreleased and keeps the order', () => {
  assert.deepEqual(
    releasedSections(parseChangelog(sample)).map((s) => s.version),
    ['0.4.0', '0.3.0'],
  );
});

test('startIndex opens at the running version, else the newest', () => {
  const released = releasedSections(parseChangelog(sample));
  assert.equal(startIndex(released, '0.3.0'), 1);
  assert.equal(startIndex(released, '0.4.0'), 0);
  assert.equal(startIndex(released, '9.9.9'), 0);
  assert.equal(startIndex([], '1.0.0'), 0);
});

test('parseChangelog reads release-please\'s heading, a linked version followed by a date', () => {
  const releasePlease = `# Changelog

## [0.6.0](https://github.com/leciric/agentbox/compare/v0.5.0...v0.6.0) (2026-09-27)

### Added

- A thing 0.6.0 added.

## 0.5.0

### Added

- A thing 0.5.0 added.
`;
  const sections = parseChangelog(releasePlease);
  assert.deepEqual(
    sections.map((s) => s.version),
    ['0.6.0', '0.5.0'],
  );
  assert.match(sections[0].body, /A thing 0.6.0 added/);
});

const sec = (version: string) => ({ version, body: `- ${version}` });
const versions = (page: { version: string }[]) => page.map((s) => s.version);

test('compareVersions orders nightlies before their release, and by date and run', () => {
  assert.equal(compareVersions('0.19.1-nightly.20261209.246', '0.19.1'), -1);
  assert.equal(compareVersions('0.19.1-nightly.20261209.246', '0.19.0'), 1);
  assert.equal(compareVersions('0.19.1-nightly.20261210.250', '0.19.1-nightly.20261209.246'), 1);
  assert.equal(compareVersions('0.19.1-nightly.20261209.9', '0.19.1-nightly.20261209.10'), -1);
  assert.equal(compareVersions('0.10.0', '0.9.1'), 1);
  assert.equal(compareVersions('0.19.0', '0.19.0'), 0);
  assert.equal(compareVersions('dev', '0.19.0'), undefined);
  assert.equal(compareVersions('0.19.0', 'preview'), undefined);
});

test('withNightlies puts the nightlies first, without repeating a version', () => {
  const all = withNightlies([sec('0.20.0-nightly.20261210.2'), sec('0.20.0-nightly.20261209.1')], [sec('0.19.0'), sec('0.18.0')]);
  assert.deepEqual(versions(all), ['0.20.0-nightly.20261210.2', '0.20.0-nightly.20261209.1', '0.19.0', '0.18.0']);
  assert.deepEqual(versions(withNightlies([], [sec('0.19.0')])), ['0.19.0']);
});

const notes = [sec('0.20.0-nightly.20261212.4'), sec('0.20.0-nightly.20261211.3'), sec('0.20.0-nightly.20261210.2'), sec('0.20.0-nightly.20261209.1'), sec('0.19.0'), sec('0.18.0')];

test('whatsNewPages opens on the running version, one version a page', () => {
  const { pages, start } = whatsNewPages(notes, '0.20.0-nightly.20261211.3');
  assert.equal(pages.length, notes.length);
  assert.equal(start, 1);
  assert.deepEqual(versions(pages[start]), ['0.20.0-nightly.20261211.3']);
});

test('whatsNewPages after skipping nightlies opens on all of them, since the one seen last', () => {
  const { pages, start } = whatsNewPages(notes, '0.20.0-nightly.20261212.4', '0.20.0-nightly.20261209.1');
  assert.equal(start, 0);
  assert.deepEqual(versions(pages[0]), ['0.20.0-nightly.20261212.4', '0.20.0-nightly.20261211.3', '0.20.0-nightly.20261210.2']);
  assert.deepEqual(pages.slice(1).map(versions), [['0.20.0-nightly.20261209.1'], ['0.19.0'], ['0.18.0']]);
});

test('whatsNewPages since a version no longer listed (an old nightly) still stops at it', () => {
  const { pages } = whatsNewPages(notes, '0.20.0-nightly.20261212.4', '0.20.0-nightly.20261201.1');
  assert.deepEqual(versions(pages[0]), ['0.20.0-nightly.20261212.4', '0.20.0-nightly.20261211.3', '0.20.0-nightly.20261210.2', '0.20.0-nightly.20261209.1']);
  // From a release before it: every nightly since, and that release's successor.
  assert.deepEqual(versions(whatsNewPages(notes, '0.20.0-nightly.20261212.4', '0.18.0').pages[0]), versions(notes.slice(0, 5)));
});

test('whatsNewPages on a stable build keeps one version a page, even after an update', () => {
  const stable = [sec('0.19.0'), sec('0.18.1'), sec('0.18.0'), sec('0.17.0')];
  const { pages, start } = whatsNewPages(stable, '0.19.0', '0.18.0');
  assert.equal(start, 0);
  assert.deepEqual(pages.map(versions), [['0.19.0'], ['0.18.1'], ['0.18.0'], ['0.17.0']]);
  // Coming from a nightly to the release now out: just the release.
  assert.deepEqual(versions(whatsNewPages(stable, '0.19.0', '0.19.0-nightly.20261208.245').pages[0]), ['0.19.0']);
  assert.equal(isNightly('0.19.0'), false);
  assert.equal(isNightly('0.19.1-nightly.20261209.246'), true);
});

test('whatsNewPages keeps one version a page for a downgrade, a dev build, or nothing to compare', () => {
  assert.deepEqual(versions(whatsNewPages(notes, '0.19.0', '0.20.0-nightly.20261212.4').pages[4]), ['0.19.0']);
  assert.equal(whatsNewPages(notes, '0.19.0', '0.20.0-nightly.20261212.4').start, 4);
  assert.equal(whatsNewPages(notes, 'dev', 'dev-old').pages.length, notes.length);
  assert.equal(whatsNewPages(notes, 'dev').start, 0);
  assert.deepEqual(whatsNewPages([], '0.19.0', '0.18.0'), { pages: [], start: 0 });
});

test('the pager: page 1 is the newest, → and Older count up, ← and Newer count down, within bounds', () => {
  assert.equal(arrowMove('ArrowRight'), 'older');
  assert.equal(arrowMove('ArrowLeft'), 'newer');
  assert.equal(arrowMove('Enter'), undefined);
  assert.equal(movePage(0, 3, 'older'), 1);
  assert.equal(movePage(1, 3, 'older'), 2);
  assert.equal(movePage(2, 3, 'older'), 2);
  assert.equal(movePage(2, 3, 'newer'), 1);
  assert.equal(movePage(0, 3, 'newer'), 0);
  assert.equal(movePage(0, 0, 'older'), 0);
});
