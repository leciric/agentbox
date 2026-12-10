// Dictation into the composer with the phone's own speech recognition
// (expo-speech-recognition): on the device when it can, no audio kept or sent.
// Tap to start, tap to stop; the interim transcript goes into the field after
// whatever was there, and nothing is sent.
import { useCallback, useRef, useState } from 'react';
import { getLocales } from 'expo-localization';
import { ExpoSpeechRecognitionModule, useSpeechRecognitionEvent } from 'expo-speech-recognition';
import { languages } from '../../shared/i18n.ts';
import { useT, type MessageKey } from '../../lib/i18n.tsx';
import { recognitionLocale, withTranscript } from './dictation.ts';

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

// Errors that are only the user (or silence) ending it, not worth a message.
const quiet = new Set(['aborted', 'no-speech']);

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

  useSpeechRecognitionEvent('result', (event) => {
    const spoken = event.results[0]?.transcript ?? '';
    setText(withTranscript(base.current, spoken));
  });
  useSpeechRecognitionEvent('end', () => setListening(false));
  useSpeechRecognitionEvent('error', (event) => {
    setListening(false);
    if (quiet.has(event.error)) return;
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
        base.current = latest.current;
        ExpoSpeechRecognitionModule.start({
          lang: recognitionLocale(t.lang, known, getLocales()[0]?.languageTag),
          interimResults: true,
          requiresOnDeviceRecognition: ExpoSpeechRecognitionModule.supportsOnDeviceRecognition(),
          addsPunctuation: true,
        });
        setListening(true);
      } catch {
        setNotice('mobile.chat.dictationUnavailable');
        setAvailable(false);
      }
    })();
  }, [listening, t.lang]);

  return { supported: available, listening, notice: notice ? t(notice) : null, toggle };
}
