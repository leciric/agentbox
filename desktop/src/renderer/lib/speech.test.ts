import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { chunks, dictationMode, downsample, encodeWav, formatBytes, fromBase64, isNoVoiceError, waitForVoices, joinChunks, level, localVoices, plainText, systemVoice, toBase64 } from './speech.ts';

test('a recording becomes 16 kHz mono 16-bit WAV', () => {
  const at48 = new Float32Array(48000).fill(0.5);
  const at16 = downsample(at48, 48000);
  assert.equal(at16.length, 16000);
  assert.ok(Math.abs(at16[100] - 0.5) < 1e-6);
  const wav = encodeWav(at16);
  assert.equal(wav.length, 44 + 32000);
  assert.equal(new TextDecoder().decode(wav.subarray(0, 4)), 'RIFF');
  const v = new DataView(wav.buffer);
  assert.equal(v.getUint32(24, true), 16000);
  assert.equal(v.getUint16(34, true), 16);
  assert.equal(v.getInt16(44, true), Math.round(0.5 * 32767));
  assert.deepEqual(fromBase64(toBase64(wav)), wav);
  assert.equal(joinChunks([new Float32Array(2), new Float32Array(3)]).length, 5);
  assert.equal(level(new Float32Array(10)), 0);
});

const status = (over: Partial<T.SpeechStatus> = {}): T.SpeechStatus => ({
  settings: { engine: 'local', model: '', language: '', voice: 'system', systemVoice: '' },
  local: true,
  runtime: { id: 'sherpa-onnx', kind: 'runtime', name: '', description: '', size: 1, languages: [], recommended: false, state: 'ready', downloaded: 1, voices: [] },
  models: [],
  cloud: [],
  model: '',
  dictation: false,
  readAloud: false,
  ...over,
});

test('the mic button records for the daemon, falls back to the browser on the phone, or says where to set up', () => {
  const base = { browser: 'ready' as const, mic: true, secure: true, phone: false };
  assert.equal(dictationMode({ ...base, status: status({ dictation: true }) }), 'daemon');
  assert.equal(dictationMode({ ...base, status: status() }), 'setup');
  assert.equal(dictationMode({ ...base, phone: true, status: status() }), 'browser');
  assert.equal(dictationMode({ ...base, phone: true, browser: 'missing', status: status() }), 'setup');
  assert.equal(dictationMode({ ...base, phone: true, secure: false, status: status({ dictation: true }) }), 'insecure');
  assert.equal(dictationMode({ ...base, secure: false, status: status({ dictation: true }) }), 'off');
  assert.equal(dictationMode({ ...base, status: undefined }), 'off');
  assert.equal(dictationMode({ ...base, mic: false, status: status({ dictation: true }) }), 'off');
});

test('read aloud says the words, not the Markdown', () => {
  const md = '# Done\n\nI changed **two** files, see [the PR](https://x.test/1) and `main.go`:\n\n```go\nfunc x() {}\n```\n\n- one\n- two';
  assert.equal(plainText(md, 'Code block.'), 'Done\n\nI changed two files, see the PR and main.go:\n\nCode block.\n\none\ntwo');
});

test('long text is read a paragraph, then a sentence run, at a time', () => {
  assert.deepEqual(chunks('One.\n\nTwo\nlines.'), ['One.', 'Two lines.']);
  const long = Array.from({ length: 30 }, (_, i) => `Sentence number ${i}.`).join(' ');
  const parts = chunks(long, 100);
  assert.ok(parts.length > 1);
  assert.ok(parts.every((p) => p.length <= 100));
  assert.equal(parts.join(' '), long);
  assert.ok(chunks('x'.repeat(250), 100).every((p) => p.length <= 100));
});

test('the system voice is the chosen one, else one for the language', () => {
  const voices = [
    { voiceURI: 'a', lang: 'en-US', default: true },
    { voiceURI: 'b', lang: 'pt-BR' },
    { voiceURI: 'c', lang: 'pt_PT' },
  ];
  assert.equal(systemVoice(voices, 'c', 'en-US')?.voiceURI, 'c');
  assert.equal(systemVoice(voices, '', 'pt-BR')?.voiceURI, 'b');
  assert.equal(systemVoice(voices, 'gone', 'pt-PT')?.voiceURI, 'c');
  assert.equal(systemVoice(voices, '', 'ja'), undefined);
});

test('only downloaded voices are offered', () => {
  const voice = (state: string): T.SpeechModel => ({ id: 'kokoro-v1.0', kind: 'voice', name: 'Kokoro', description: '', size: 1, languages: [], recommended: true, state, downloaded: 0, voices: [{ id: 'pf_dora', name: 'Dora', language: 'pt-BR' }] });
  assert.deepEqual(localVoices(status({ models: [voice('missing')] })), []);
  assert.deepEqual(localVoices(status({ models: [voice('ready')] })), [{ ref: 'kokoro-v1.0/pf_dora', name: 'Dora', language: 'pt-BR', model: 'Kokoro' }]);
  assert.equal(formatBytes(132353410), '132 MB');
  assert.equal(formatBytes(1_040_000_000), '1.0 GB');
});

test('isNoVoiceError flags the errors of a computer with no voice', () => {
  assert.equal(isNoVoiceError('synthesis-failed'), true);
  assert.equal(isNoVoiceError('synthesis-unavailable'), true);
  assert.equal(isNoVoiceError('network'), false);
});

test('waitForVoices returns at once with voices, and gives up when the injected timer fires without', async () => {
  const some = { getVoices: () => [{}] as SpeechSynthesisVoice[], addEventListener() {}, removeEventListener() {} };
  assert.equal((await waitForVoices(some)).length, 1);
  let fire = () => {};
  const none = { getVoices: () => [] as SpeechSynthesisVoice[], addEventListener() {}, removeEventListener() {} };
  const p = waitForVoices(none, 1000, (fn) => ((fire = fn), 1), () => {});
  fire();
  assert.equal((await p).length, 0);
});

test('waitForVoices resolves on voiceschanged, before the timer', async () => {
  let voices: SpeechSynthesisVoice[] = [];
  let changed = () => {};
  const synth = {
    getVoices: () => voices,
    addEventListener: ((_: string, fn: () => void) => void (changed = fn)) as SpeechSynthesis['addEventListener'],
    removeEventListener() {},
  };
  const p = waitForVoices(synth, 1000, () => 1, () => {});
  voices = [{} as SpeechSynthesisVoice];
  changed();
  assert.equal((await p).length, 1);
});
