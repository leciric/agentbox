// Read aloud: one message at a time, for the whole window. With a local voice
// the daemon speaks (POST /v1/speech/synthesize) a paragraph at a time, the
// next made while this one plays, through Web Audio (no media URL for the
// Content-Security-Policy to allow); with the system voice the browser's
// speechSynthesis reads it, which needs nothing from the daemon.
import { useSyncExternalStore } from 'react';
import { api } from './api.ts';
import { chunks, fromBase64, isNoVoiceError, plainText, systemVoice, waitForVoices } from './speech.ts';
import type * as T from '../../shared/api.ts';

// What is reading: the message's id, its paragraph and how many there are.
export type Reading = { id: string; part: number; parts: number; loading: boolean } | null;

let reading: Reading = null;
const listeners = new Set<() => void>();
let stopCurrent: (() => void) | null = null;

function set(next: Reading) {
  reading = next;
  for (const fn of listeners) fn();
}

export function useReading(): Reading {
  return useSyncExternalStore(
    (fn) => {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    () => reading,
  );
}

// stopReading stops whatever is reading.
export function stopReading(): void {
  const stop = stopCurrent;
  stopCurrent = null;
  stop?.();
  set(null);
}

export type ReadOptions = {
  settings: T.SpeechSettings | undefined;
  // language is the app's, for the system voice.
  language: string;
  codeBlock: string;
  // noVoice is the translated message for a computer with no system voice.
  noVoice: string;
  onError: (message: string) => void;
};

// readAloud reads a message's Markdown, stopping anything else reading.
export function readAloud(id: string, markdown: string, o: ReadOptions): void {
  stopReading();
  const parts = chunks(plainText(markdown, o.codeBlock));
  if (parts.length === 0) return;
  const voice = o.settings?.voice ?? 'system';
  if (voice === 'system' || typeof AudioContext === 'undefined') readWithSystem(id, parts, o);
  else void readWithDaemon(id, parts, voice, o);
}

function readWithSystem(id: string, parts: string[], o: ReadOptions) {
  const synth = window.speechSynthesis;
  if (!synth) {
    o.onError('speechSynthesis');
    return;
  }
  let stopped = false;
  stopCurrent = () => {
    stopped = true;
    synth.cancel();
  };
  set({ id, part: 0, parts: parts.length, loading: true });
  void waitForVoices(synth).then((voices) => {
    if (stopped) return;
    if (voices.length === 0) {
      stopReading();
      o.onError(o.noVoice);
      return;
    }
    speakParts(synth, voices, id, parts, o, () => stopped);
  });
}

function speakParts(synth: SpeechSynthesis, voices: SpeechSynthesisVoice[], id: string, parts: string[], o: ReadOptions, isStopped: () => boolean) {
  const v = systemVoice(voices, o.settings?.systemVoice ?? '', o.language);
  parts.forEach((text, i) => {
    const u = new SpeechSynthesisUtterance(text);
    if (v) u.voice = v;
    u.lang = v?.lang ?? o.language;
    u.onstart = () => !isStopped() && set({ id, part: i, parts: parts.length, loading: false });
    u.onend = () => {
      if (!isStopped() && i === parts.length - 1) {
        stopCurrent = null;
        set(null);
      }
    };
    u.onerror = (e) => {
      if (isStopped() || e.error === 'interrupted' || e.error === 'canceled') return;
      stopReading();
      o.onError(isNoVoiceError(e.error) ? o.noVoice : e.error);
    };
    synth.speak(u);
  });
}

async function readWithDaemon(id: string, parts: string[], voice: string, o: ReadOptions) {
  const ctx = new AudioContext();
  let stopped = false;
  let source: AudioBufferSourceNode | null = null;
  stopCurrent = () => {
    stopped = true;
    try {
      source?.stop();
    } catch {
      // not started
    }
    void ctx.close().catch(() => {});
  };
  const make = async (text: string): Promise<AudioBuffer> => {
    const { audio } = await api.synthesize({ text, voice });
    const bytes = fromBase64(audio);
    return ctx.decodeAudioData(bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer);
  };
  set({ id, part: 0, parts: parts.length, loading: true });
  try {
    let next = make(parts[0]);
    for (let i = 0; i < parts.length; i++) {
      const buffer = await next;
      if (stopped) return;
      if (i + 1 < parts.length) next = make(parts[i + 1]);
      // A failed prefetch is reported when its turn comes, not as unhandled.
      next.catch(() => {});
      set({ id, part: i, parts: parts.length, loading: false });
      await new Promise<void>((resolve) => {
        const s = ctx.createBufferSource();
        s.buffer = buffer;
        s.connect(ctx.destination);
        s.onended = () => resolve();
        source = s;
        s.start();
      });
      if (stopped) return;
    }
    stopCurrent = null;
    void ctx.close().catch(() => {});
    set(null);
  } catch (err) {
    if (stopped) return;
    stopReading();
    o.onError(err instanceof Error ? err.message : String(err));
  }
}
