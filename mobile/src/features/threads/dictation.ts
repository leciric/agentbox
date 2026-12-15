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
