import assert from 'node:assert/strict';
import { test } from 'node:test';
import { cleared, MAX_IDLE_RESTARTS, quietError, recognitionLocale, shouldRestart, transcriptOf, withTranscript } from './dictation.ts';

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

test('a continuous result joins its segments', () => {
  assert.equal(transcriptOf([{ transcript: 'hello there ' }, { transcript: ' and more' }]), 'hello there and more');
  assert.equal(transcriptOf([{ transcript: '' }, { transcript: 'ok' }]), 'ok');
  assert.equal(transcriptOf(undefined), '');
});

test('a restart builds on the text so far, without repeating it', () => {
  // First session heard "one two"; the restart rebases on the field.
  const field = withTranscript('note:', transcriptOf([{ transcript: 'one two' }]));
  assert.equal(field, 'note: one two');
  assert.equal(withTranscript(field, transcriptOf([{ transcript: 'three' }])), 'note: one two three');
});

test('silence restarts, a real error does not, and a loop of silence gives up', () => {
  assert.ok(quietError('no-speech') && quietError('aborted'));
  assert.ok(!quietError('network') && !quietError('not-allowed'));
  assert.ok(shouldRestart(true, 0));
  assert.ok(!shouldRestart(false, 0));
  assert.ok(!shouldRestart(true, MAX_IDLE_RESTARTS));
});

test('sending (emptying the field) is noticed', () => {
  assert.ok(cleared('hello', ''));
  assert.ok(!cleared('', ''));
  assert.ok(!cleared('hello', 'hello!'));
});
