// The pure parts of speech in the app (the daemon runs the models,
// internal/speech): turning what the microphone heard into the 16 kHz WAV the
// daemon takes, deciding what the composer's mic button does, and cutting a
// message into the plain text read aloud speaks, a paragraph at a time.
import type * as T from '../../shared/api.ts';

// The rate the daemon's models listen at: recording at it keeps uploads small.
export const SPEECH_RATE = 16000;

// downsample takes the microphone's rate (44.1 or 48 kHz) down to rate by
// averaging each output sample's span: a box filter, enough for speech.
export function downsample(samples: Float32Array, from: number, to = SPEECH_RATE): Float32Array {
  if (from <= to || samples.length === 0) return samples;
  const ratio = from / to;
  const out = new Float32Array(Math.floor(samples.length / ratio));
  for (let i = 0; i < out.length; i++) {
    const start = Math.floor(i * ratio);
    const end = Math.min(samples.length, Math.floor((i + 1) * ratio));
    let sum = 0;
    for (let j = start; j < end; j++) sum += samples[j];
    out[i] = end > start ? sum / (end - start) : 0;
  }
  return out;
}

// joinChunks puts a recording's buffers end to end.
export function joinChunks(chunks: Float32Array[]): Float32Array {
  const out = new Float32Array(chunks.reduce((n, c) => n + c.length, 0));
  let at = 0;
  for (const c of chunks) {
    out.set(c, at);
    at += c.length;
  }
  return out;
}

// encodeWav writes 16-bit mono PCM WAV.
export function encodeWav(samples: Float32Array, rate = SPEECH_RATE): Uint8Array {
  const out = new Uint8Array(44 + samples.length * 2);
  const v = new DataView(out.buffer);
  const ascii = (at: number, s: string) => {
    for (let i = 0; i < s.length; i++) out[at + i] = s.charCodeAt(i);
  };
  ascii(0, 'RIFF');
  v.setUint32(4, 36 + samples.length * 2, true);
  ascii(8, 'WAVEfmt ');
  v.setUint32(16, 16, true);
  v.setUint16(20, 1, true);
  v.setUint16(22, 1, true);
  v.setUint32(24, rate, true);
  v.setUint32(28, rate * 2, true);
  v.setUint16(32, 2, true);
  v.setUint16(34, 16, true);
  ascii(36, 'data');
  v.setUint32(40, samples.length * 2, true);
  for (let i = 0; i < samples.length; i++) {
    const s = Math.max(-1, Math.min(1, samples[i]));
    v.setInt16(44 + i * 2, Math.round(s * 32767), true);
  }
  return out;
}

export function toBase64(bytes: Uint8Array): string {
  let s = '';
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(s);
}

export function fromBase64(b64: string): Uint8Array {
  const s = atob(b64);
  const out = new Uint8Array(s.length);
  for (let i = 0; i < s.length; i++) out[i] = s.charCodeAt(i);
  return out;
}

// level is a buffer's loudness, 0 to 1, for the mic button's meter.
export function level(samples: Float32Array): number {
  let sum = 0;
  for (let i = 0; i < samples.length; i++) sum += samples[i] * samples[i];
  return Math.min(1, Math.sqrt(sum / Math.max(1, samples.length)) * 4);
}

// What the composer's mic button does:
// - 'daemon': record, and the daemon transcribes (a model or a cloud key is ready);
// - 'browser': the browser's own recogniser, on the phone, where the daemon
//   has nothing to transcribe with yet;
// - 'setup': nothing can transcribe yet; the button says where to set it up;
// - 'insecure': the page may not use the microphone (plain http);
// - 'off': no button.
export type DictationMode = 'daemon' | 'browser' | 'setup' | 'insecure' | 'off';

export function dictationMode(o: {
  status: T.SpeechStatus | undefined;
  // browser is the Web Speech support (dictation.ts), mic whether the page
  // may record at all.
  browser: 'missing' | 'insecure' | 'ready';
  mic: boolean;
  secure: boolean;
  phone: boolean;
}): DictationMode {
  if (!o.secure) return o.phone ? 'insecure' : 'off';
  if (o.status?.dictation && o.mic) return 'daemon';
  if (o.phone && o.browser === 'ready') return 'browser';
  if (!o.status || !o.mic) return 'off';
  return 'setup';
}

// plainText is what read aloud says of a message's Markdown: the words, with
// code blocks named rather than spelled out, links as their text, and no
// marks.
export function plainText(markdown: string, codeBlock: string): string {
  return (
    markdown
      .replace(/```[\s\S]*?(```|$)/g, `\n\n${codeBlock}\n\n`)
      .replace(/<[^>\n]+>/g, '')
      .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
      .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
      .replace(/`([^`]*)`/g, '$1')
      .replace(/^\s{0,3}#{1,6}\s+/gm, '')
      .replace(/^\s{0,3}>\s?/gm, '')
      .replace(/^[ \t]*[-*+][ \t]+/gm, '')
      .replace(/^[ \t]*\|?[-:| ]+\|[-:| ]*$/gm, '')
      .replace(/\|/g, ', ')
      .replace(/(\*\*|__|~~)(.*?)\1/g, '$2')
      .replace(/(^|[^\w*])[*_]([^*_\n]+)[*_](?=[^\w*]|$)/g, '$1$2')
      .replace(/https?:\/\/\S+/g, '')
      .replace(/[ \t]+/g, ' ')
      .replace(/\n{3,}/g, '\n\n')
      .trim()
  );
}

// chunks cuts text into the pieces read aloud asks the daemon for one at a
// time: its paragraphs, and a long one at its sentences, so the first is
// heard while the next is made.
export function chunks(text: string, max = 400): string[] {
  const out: string[] = [];
  for (const para of text.split(/\n\s*\n/)) {
    const p = para.replace(/\s*\n\s*/g, ' ').trim();
    if (!p) continue;
    if (p.length <= max) {
      out.push(p);
      continue;
    }
    let cur = '';
    for (const sentence of p.match(/[^.!?…]+[.!?…]*["')\]]*\s*/g) ?? [p]) {
      if (cur && cur.length + sentence.length > max) {
        out.push(cur.trim());
        cur = '';
      }
      cur += sentence;
      while (cur.length > max) {
        const cut = cur.lastIndexOf(' ', max) > 0 ? cur.lastIndexOf(' ', max) : max;
        out.push(cur.slice(0, cut).trim());
        cur = cur.slice(cut);
      }
    }
    if (cur.trim()) out.push(cur.trim());
  }
  return out;
}

// systemVoice picks the browser voice read aloud uses: the one chosen when
// it's there, else the first for the language, else none (the default).
export function systemVoice<V extends { voiceURI: string; lang: string; default?: boolean }>(voices: V[], chosen: string, language: string): V | undefined {
  if (chosen) {
    const v = voices.find((x) => x.voiceURI === chosen);
    if (v) return v;
  }
  const norm = (l: string) => l.toLowerCase().replace('_', '-');
  const lang = norm(language);
  const base = lang.split('-')[0];
  return (
    voices.find((v) => norm(v.lang) === lang && v.default) ??
    voices.find((v) => norm(v.lang) === lang) ??
    voices.find((v) => norm(v.lang).split('-')[0] === base)
  );
}

// localVoices lists the downloaded voices, as "<model>/<voice>" refs.
export function localVoices(status: T.SpeechStatus | undefined): { ref: string; name: string; language: string; model: string }[] {
  const out: { ref: string; name: string; language: string; model: string }[] = [];
  for (const m of status?.models ?? []) {
    if (m.kind !== 'voice' || m.state !== 'ready') continue;
    for (const v of m.voices) out.push({ ref: `${m.id}/${v.id}`, name: v.name, language: v.language, model: m.name });
  }
  return out;
}

// formatBytes shows a model's size.
export function formatBytes(n: number): string {
  if (n >= 1e9) return `${(n / 1e9).toFixed(1)} GB`;
  if (n >= 1e6) return `${Math.round(n / 1e6)} MB`;
  return `${Math.max(1, Math.round(n / 1e3))} kB`;
}

// isNoVoiceError is whether a speechSynthesis error means the computer has no
// system voice to speak with (Linux without speech-dispatcher).
export function isNoVoiceError(error: string): boolean {
  return error === 'synthesis-failed' || error === 'synthesis-unavailable';
}

// waitForVoices is the browser's voices, waiting up to timeoutMs for them to
// arrive when there are none yet.
export function waitForVoices(
  synth: Pick<SpeechSynthesis, 'getVoices' | 'addEventListener' | 'removeEventListener'>,
  timeoutMs = 1000,
  schedule: (fn: () => void, ms: number) => unknown = setTimeout,
  cancel: (handle: unknown) => void = (h) => clearTimeout(h as ReturnType<typeof setTimeout>),
): Promise<SpeechSynthesisVoice[]> {
  const now = synth.getVoices();
  if (now.length > 0) return Promise.resolve(now);
  return new Promise((resolve) => {
    const done = () => {
      cancel(timer);
      synth.removeEventListener('voiceschanged', changed);
      resolve(synth.getVoices());
    };
    // An empty list on voiceschanged keeps waiting for the timer.
    const changed = () => synth.getVoices().length > 0 && done();
    const timer = schedule(done, timeoutMs);
    synth.addEventListener('voiceschanged', changed);
  });
}
