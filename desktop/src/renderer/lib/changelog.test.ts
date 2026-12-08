// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { parseChangelog, releasedSections, startIndex } from './changelog.ts';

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
