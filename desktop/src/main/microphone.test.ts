import assert from 'node:assert/strict';
import { test } from 'node:test';
import { microphoneOnly } from './microphone.ts';

test('the app may have the microphone, never the camera or the screen', () => {
  assert.equal(microphoneOnly(['audio']), true);
  assert.equal(microphoneOnly(['audio', 'video']), false);
  assert.equal(microphoneOnly(['video']), false);
  assert.equal(microphoneOnly([]), false);
  assert.equal(microphoneOnly(undefined), false);
});
