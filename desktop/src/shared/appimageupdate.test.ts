// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { isPrerelease, releaseFeed } from './appimageupdate.ts';

test("a release's feed is the directory its assets download from", () => {
  assert.equal(
    releaseFeed('https://github.com/leciric/agentbox/releases/tag/v0.12.0'),
    'https://github.com/leciric/agentbox/releases/download/v0.12.0/',
  );
  assert.equal(
    releaseFeed('https://github.com/leciric/agentbox/releases/tag/v0.12.0-nightly.20261001.3?x=1#notes'),
    'https://github.com/leciric/agentbox/releases/download/v0.12.0-nightly.20261001.3/',
  );
  // A daemon from before the move to GitHub reports R2's page.
  assert.equal(releaseFeed('https://downloads.useagentbox.dev/releases/v0.12.0/index.html'), 'https://downloads.useagentbox.dev/releases/v0.12.0/');
  assert.equal(
    releaseFeed('https://downloads.useagentbox.dev/releases/v0.12.0-nightly.20261001.3/index.html'),
    'https://downloads.useagentbox.dev/releases/v0.12.0-nightly.20261001.3/',
  );
  assert.equal(releaseFeed('http://localhost:8080/releases/v1.0.0/index.html?x=1'), 'http://localhost:8080/releases/v1.0.0/');
});

test('anything but a release page has no feed', () => {
  for (const page of [
    '',
    'not a url',
    'https://downloads.useagentbox.dev/releases.json',
    'https://downloads.useagentbox.dev/releases/index.html',
    'https://downloads.useagentbox.dev/releases/v1.0.0/',
    'https://github.com/leciric/agentbox/releases',
    'https://github.com/leciric/agentbox/releases/tag/',
    'https://github.com/leciric/agentbox/releases/v1.0.0/index.html',
    'http://github.com/leciric/agentbox/releases/tag/v1.0.0',
    'https://github.com.example/leciric/agentbox/releases/tag/v1.0.0',
    'file:///releases/v1.0.0/index.html',
  ]) {
    assert.equal(releaseFeed(page), undefined, page);
  }
});

test('a nightly is a prerelease', () => {
  assert.equal(isPrerelease('0.12.0-nightly.20261001.3'), true);
  assert.equal(isPrerelease('v0.12.0-nightly.20261001.3'), true);
  assert.equal(isPrerelease('0.12.0'), false);
});
