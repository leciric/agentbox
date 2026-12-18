// The hook behind the composer's mic button. The daemon transcribes
// (internal/speech): the button records the microphone, and on the second tap
// sends the recording and puts the text at the cursor. Where the daemon has
// nothing to transcribe with yet (no model downloaded, no cloud key), the
// phone falls back to the browser's own SpeechRecognition (see dictation.ts
// for its rules): tap to start, it ends on a tap, not at a pause, and its
// interim guess goes to onText as it comes. Nothing is ever sent from here.
import { createContext, useContext, useEffect, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { api } from './api.ts';
import { dictationSupport, draftAt, heard, micMissing, micRefused, quietError, recognitionLang, shouldRestart, speak, spoken } from './dictation';
import { canRecord, micError, Recorder } from './recorder.ts';
import { dictationMode, encodeWav, toBase64, type DictationMode } from './speech.ts';

// PhoneMode says the composer is the phone's (PhoneApp), where the browser's
// recogniser is the fallback; the desktop app's has only the daemon's.
export const PhoneMode = createContext(false);

type Recognition = {
  lang: string;
  interimResults: boolean;
  continuous: boolean;
  onresult: ((e: { results: ArrayLike<{ isFinal: boolean; [i: number]: { transcript: string } }> }) => void) | null;
  onerror: ((e: { error: string }) => void) | null;
  onend: (() => void) | null;
  start(): void;
  stop(): void;
  abort(): void;
};

export type Dictation = {
  mode: DictationMode;
  listening: boolean;
  // transcribing is the daemon working on a recording.
  transcribing: boolean;
  // level is the microphone's loudness while recording, 0 to 1.
  level: number;
  toggle: () => void;
  stop: () => void;
};

export function useDictation({
  language,
  current,
  onText,
  onRefused,
  onNoMic,
  onSetup,
  onFailed,
}: {
  language: string;
  // current is the composer's text and cursor (selection) right now.
  current: () => { text: string; start: number; end: number };
  onText: (text: string, cursor: number) => void;
  onRefused: () => void;
  onNoMic: () => void;
  // onSetup is a tap with nothing to transcribe with: Settings → Speech.
  onSetup?: () => void;
  // onFailed is a transcription the daemon couldn't make.
  onFailed?: (message: string) => void;
}): Dictation {
  const phone = useContext(PhoneMode);
  const [listening, setListening] = useState(false);
  const rec = useRef<Recognition | null>(null);
  // wanted: the person started and hasn't stopped, so an end we didn't ask for
  // is the browser's pause handling, and we listen again.
  const wanted = useRef(false);
  const idle = useRef(0);
  const latest = useRef({ current, onText, onRefused, onNoMic, onSetup, onFailed });
  latest.current = { current, onText, onRefused, onNoMic, onSetup, onFailed };
  const browser = dictationSupport(window as unknown as Parameters<typeof dictationSupport>[0]);
  const status = useQuery({ queryKey: ['speech'], queryFn: api.speech, staleTime: 30_000, retry: false });
  const mode = dictationMode({ status: status.data, browser, mic: canRecord(), secure: window.isSecureContext !== false, phone });
  const recorder = useRef<Recorder | null>(null);
  const starting = useRef(false);
  const [transcribing, setTranscribing] = useState(false);
  const [level, setLevel] = useState(0);
  // A recording's draft: where its text goes, and the composer's text then.
  const recordedInto = useRef<{ draft: ReturnType<typeof draftAt>; text: string } | null>(null);
  // generation drops the answer to a recording stopped by stop().
  const generation = useRef(0);

  // Leaving the screen stops the mic.
  useEffect(
    () => () => {
      wanted.current = false;
      rec.current?.abort();
      recorder.current?.cancel();
    },
    [],
  );

  // stop ends the listening now and drops what it hasn't delivered: the
  // composer was sent or cleared, or the agent changed.
  const stop = () => {
    const r = rec.current;
    wanted.current = false;
    rec.current = null;
    r?.abort();
    recorder.current?.cancel();
    recorder.current = null;
    generation.current++;
    setTranscribing(false);
    setLevel(0);
    setListening(false);
  };

  // record starts the microphone for the daemon.
  const record = async () => {
    if (starting.current) return;
    starting.current = true;
    const here = latest.current.current();
    recordedInto.current = { draft: draftAt(here.text, here.start, here.end), text: here.text };
    try {
      recorder.current = await Recorder.start((l) => setLevel(l));
      setListening(true);
    } catch (err) {
      const why = micError(err);
      if (why === 'refused') latest.current.onRefused();
      else latest.current.onNoMic();
    } finally {
      starting.current = false;
    }
  };

  // finish stops the microphone and has the daemon transcribe what it heard.
  const finish = async () => {
    const r = recorder.current;
    recorder.current = null;
    setListening(false);
    setLevel(0);
    if (!r) return;
    const samples = r.stop();
    if (samples.length < 1600) return; // under a tenth of a second: a slip
    const mine = ++generation.current;
    setTranscribing(true);
    try {
      const { text } = await api.transcribe({ audio: toBase64(encodeWav(samples)) });
      if (generation.current !== mine || !text.trim()) return;
      const into = recordedInto.current;
      const now = latest.current.current().text;
      // Typed since? The text goes at the end instead of where the cursor was.
      const next = into && into.text === now ? spoken(into.draft, text) : spoken(draftAt(now, now.length), text);
      latest.current.onText(next.text, next.cursor);
    } catch (err) {
      if (generation.current === mine) latest.current.onFailed?.(err instanceof Error ? err.message : String(err));
    } finally {
      if (generation.current === mine) setTranscribing(false);
    }
  };

  // begin starts one session, dictating after the composer's text as it is now
  // (so what an earlier session put there stays, once).
  const begin = (): boolean => {
    const w = window as unknown as { SpeechRecognition?: new () => Recognition; webkitSpeechRecognition?: new () => Recognition };
    const Ctor = w.SpeechRecognition ?? w.webkitSpeechRecognition;
    if (!Ctor) return false;
    const here = latest.current.current();
    const draft = draftAt(here.text, here.start, here.end);
    let shown = here.text;
    const r = new Ctor();
    r.lang = recognitionLang(language);
    r.interimResults = true;
    r.continuous = true;
    r.onresult = (e) => {
      if (rec.current !== r) return;
      const { final, interim } = heard(e.results);
      if (final + interim) idle.current = 0;
      const next = speak(draft, shown, latest.current.current().text, final + interim);
      if (!next) return stop();
      shown = next.text;
      latest.current.onText(next.text, next.cursor);
    };
    r.onerror = (e) => {
      if (rec.current !== r || quietError(e.error)) return;
      // A real error: stop for good (the end that follows won't restart).
      wanted.current = false;
      if (micRefused(e.error)) latest.current.onRefused();
      else if (micMissing(e.error)) latest.current.onNoMic();
    };
    r.onend = () => {
      if (rec.current !== r) return;
      rec.current = null;
      if (shouldRestart(wanted.current, idle.current)) {
        idle.current += 1;
        try {
          if (begin()) return;
        } catch {
          // fall through: stop
        }
      }
      wanted.current = false;
      setListening(false);
    };
    rec.current = r;
    try {
      r.start();
    } catch {
      rec.current = null;
      return false;
    }
    return true;
  };

  const toggle = () => {
    if (mode === 'setup') {
      latest.current.onSetup?.();
      return;
    }
    if (mode === 'daemon') {
      if (transcribing) return;
      if (recorder.current) void finish();
      else void record();
      return;
    }
    if (rec.current) {
      wanted.current = false;
      rec.current.stop();
      return;
    }
    wanted.current = true;
    idle.current = 0;
    if (begin()) setListening(true);
    else wanted.current = false;
  };

  return { mode, listening, transcribing, level, toggle, stop };
}
