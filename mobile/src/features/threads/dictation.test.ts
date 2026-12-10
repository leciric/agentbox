import assert from 'node:assert/strict';
import { test } from 'node:test';
import { recognitionLocale, withTranscript } from './dictation.ts';

test('the transcript goes after what was typed, with one space', () => {
  assert.equal(withTranscript('', 'hello there'), 'hello there');
  assert.equal(withTranscript('fix the bug', ' and add a test '), 'fix the bug and add a test');
  assert.equal(withTranscript('line one\n', 'line two'), 'line one\nline two');
  assert.equal(withTranscript('keep me', '  '), 'keep me');
});

test('recognition hears the app\'s language, else the phone\'s', () => {
  const known = ['en-US', 'pt-BR'];
  assert.equal(recognitionLocale('pt-BR', known, 'en-GB'), 'pt-BR');
  assert.equal(recognitionLocale('de-DE', known, 'fr-FR'), 'fr-FR');
  assert.equal(recognitionLocale('de-DE', known, null), 'en-US');
});
