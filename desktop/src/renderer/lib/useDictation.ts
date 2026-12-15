// The hook behind the phone composer's mic button: it drives the browser's
// SpeechRecognition (see dictation.ts for the rules). Tap to start; it ends
// on a tap, not at a pause: when the browser ends a session by itself we start
// another, after the text so far. The
// interim guess goes to onText as it comes, so the composer shows it live;
// nothing is ever sent from here.
import { createContext, useContext, useEffect, useRef, useState } from 'react';
import { dictationSupport, draftAt, heard, micMissing, micRefused, quietError, recognitionLang, shouldRestart, speak, type Support } from './dictation';

// The composer is the phone's only where PhoneApp says so: the desktop app
// shares it and has no button.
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

export type Dictation = { support: Support | 'off'; listening: boolean; toggle: () => void; stop: () => void };

export function useDictation({
  language,
  current,
  onText,
  onRefused,
  onNoMic,
}: {
  language: string;
  // current is the composer's text and cursor (selection) right now.
  current: () => { text: string; start: number; end: number };
  onText: (text: string, cursor: number) => void;
  onRefused: () => void;
  onNoMic: () => void;
}): Dictation {
  const phone = useContext(PhoneMode);
  const [listening, setListening] = useState(false);
  const rec = useRef<Recognition | null>(null);
  const latest = useRef({ current, onText, onRefused, onNoMic });
  latest.current = { current, onText, onRefused, onNoMic };
  const support: Support = dictationSupport(window as unknown as Parameters<typeof dictationSupport>[0]);

  // Leaving the screen stops the mic.
  useEffect(
    () => () => {
      wanted.current = false;
      rec.current?.abort();
    },
    [],
  );

  // wanted: the person started and hasn't stopped, so an end we didn't ask for
  // is the browser's pause handling, and we listen again.
  const wanted = useRef(false);
  const idle = useRef(0);

  // stop ends the listening now and drops what it hasn't delivered: the
  // composer was sent or cleared, or the agent changed.
  const stop = () => {
    const r = rec.current;
    wanted.current = false;
    rec.current = null;
    r?.abort();
    setListening(false);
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

  return { support: phone ? support : 'off', listening, toggle, stop };
}
