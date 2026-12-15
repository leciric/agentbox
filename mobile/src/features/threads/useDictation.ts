// Dictation into the composer with the phone's own speech recognition
// (expo-speech-recognition): on the device when it can, no audio kept or sent.
// Tap to start, tap to stop (it keeps listening through pauses, restarting the
// phone's recogniser when it ends by itself); the interim transcript goes into the field after
// whatever was there, and nothing is sent.
import { useCallback, useEffect, useRef, useState } from 'react';
import { getLocales } from 'expo-localization';
import { ExpoSpeechRecognitionModule, useSpeechRecognitionEvent } from 'expo-speech-recognition';
import { languages } from '../../shared/i18n.ts';
import { useT, type MessageKey } from '../../lib/i18n.tsx';
import { cleared, quietError, recognitionLocale, shouldRestart, transcriptOf, withTranscript } from './dictation.ts';

export type Dictation = {
  // supported is false when the phone has no speech recognition, or the user
  // refused the permission for good: the button is then hidden.
  supported: boolean;
  listening: boolean;
  // notice is a short message about why dictation isn't working, if it isn't.
  notice: string | null;
  toggle: () => void;
};

const known = languages.map((l) => l.tag);

export function useDictation(text: string, setText: (next: string) => void): Dictation {
  const t = useT();
  const [available, setAvailable] = useState(() => {
    try {
      return ExpoSpeechRecognitionModule.isRecognitionAvailable();
    } catch {
      return false;
    }
  });
  const [listening, setListening] = useState(false);
  const [notice, setNotice] = useState<MessageKey | null>(null);
  // The field's text when listening began: the transcript is rebuilt on it
  // each time, so interim results replace each other instead of piling up.
  const base = useRef('');
  const latest = useRef(text);
  latest.current = text;
  // wanted: the user started and hasn't stopped, so an 'end' we didn't ask for
  // is the recogniser giving up at a pause, and we start it again.
  const wanted = useRef(false);
  const idle = useRef(0);
  const shown = useRef('');
  const lang = useRef('en-US');
  lang.current = recognitionLocale(t.lang, known, getLocales()[0]?.languageTag);

  const begin = useCallback(() => {
    // Earlier words stay: the new session's transcript goes after the text now.
    base.current = latest.current;
    shown.current = latest.current;
    ExpoSpeechRecognitionModule.start({
      lang: lang.current,
      interimResults: true,
      continuous: true,
      requiresOnDeviceRecognition: ExpoSpeechRecognitionModule.supportsOnDeviceRecognition(),
      addsPunctuation: true,
    });
  }, []);

  const halt = useCallback(() => {
    wanted.current = false;
    setListening(false);
  }, []);

  // Leaving the screen stops the mic.
  useEffect(
    () => () => {
      if (wanted.current) ExpoSpeechRecognitionModule.abort();
      wanted.current = false;
    },
    [],
  );
  // Sending clears the field: stop for good.
  useEffect(() => {
    if (wanted.current && cleared(shown.current, text)) {
      ExpoSpeechRecognitionModule.abort();
      halt();
    }
  }, [text, halt]);

  useSpeechRecognitionEvent('result', (event) => {
    if (!wanted.current) return;
    const spoken = transcriptOf(event.results);
    if (spoken) idle.current = 0;
    const next = withTranscript(base.current, spoken);
    shown.current = next;
    setText(next);
  });
  useSpeechRecognitionEvent('end', () => {
    if (!wanted.current) return setListening(false);
    if (!shouldRestart(true, idle.current)) return halt();
    idle.current += 1;
    try {
      begin();
    } catch {
      halt();
      setNotice('mobile.chat.dictationFailed');
    }
  });
  useSpeechRecognitionEvent('error', (event) => {
    // Silence: the 'end' that follows restarts it.
    if (quietError(event.error)) return;
    halt();
    if (event.error === 'not-allowed') {
      setNotice('mobile.chat.dictationDenied');
      setAvailable(false);
    } else if (event.error === 'service-not-allowed' || event.error === 'language-not-supported') {
      setNotice('mobile.chat.dictationUnavailable');
      setAvailable(false);
    } else {
      setNotice('mobile.chat.dictationFailed');
    }
  });

  const toggle = useCallback(() => {
    if (listening) {
      wanted.current = false;
      ExpoSpeechRecognitionModule.stop();
      return;
    }
    void (async () => {
      setNotice(null);
      try {
        const granted = await ExpoSpeechRecognitionModule.requestPermissionsAsync();
        if (!granted.granted) {
          setNotice('mobile.chat.dictationDenied');
          // Only a refusal the system won't ask about again removes the button.
          if (!granted.canAskAgain) setAvailable(false);
          return;
        }
        wanted.current = true;
        idle.current = 0;
        begin();
        setListening(true);
      } catch {
        wanted.current = false;
        setNotice('mobile.chat.dictationUnavailable');
        setAvailable(false);
      }
    })();
  }, [listening, begin]);

  return { supported: available, listening, notice: notice ? t(notice) : null, toggle };
}
