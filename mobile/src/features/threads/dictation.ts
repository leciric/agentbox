// Dictation's pure parts, kept apart from the native module so they can be
// tested: where the transcript goes in the field, and which language to hear.

// withTranscript puts the transcript after what was in the field when
// dictation began, with one space between them. An empty transcript leaves the
// field as it was.
export function withTranscript(base: string, transcript: string): string {
  const spoken = transcript.trim();
  if (!spoken) return base;
  if (!base || /\s$/.test(base)) return base + spoken;
  return `${base} ${spoken}`;
}

// recognitionLocale is the app's language when the app speaks it (a tag in
// `known`), else the phone's own, else en-US.
export function recognitionLocale(appLanguage: string, known: readonly string[], deviceTag?: string | null): string {
  if (known.includes(appLanguage)) return appLanguage;
  return deviceTag || 'en-US';
}

// transcriptOf joins a result's segments (a continuous session reports several)
// into one transcript, single-spaced.
export function transcriptOf(results: readonly { transcript?: string }[] | undefined): string {
  return (results ?? [])
    .map((r) => (r.transcript ?? '').trim())
    .filter(Boolean)
    .join(' ');
}

// cleared is true when the field was emptied since dictation last wrote to it
// (the message was sent): dictation stops rather than bring the words back.
export function cleared(shown: string, now: string): boolean {
  return shown !== '' && now === '';
}

// Recognisers end a session on their own at a pause (Android always does).
// While the person hasn't tapped stop we start another, but not forever: a
// session that ended having heard nothing counts as idle, and after this many
// in a row (a dead mic, a service refusing us quietly) we give up.
export const MAX_IDLE_RESTARTS = 5;

// quietError is an error code that is only silence or us stopping it, not
// worth a message nor an end to listening: an 'end' follows and decides.
export function quietError(error: string): boolean {
  return error === 'no-speech' || error === 'aborted';
}

// shouldRestart says whether a session that just ended should be followed by
// another: the person still wants to dictate and it isn't looping on silence.
export function shouldRestart(wanted: boolean, idleRestarts: number): boolean {
  return wanted && idleRestarts < MAX_IDLE_RESTARTS;
}
