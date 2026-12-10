// Types for release-notes.mjs, for the tests that import it.
export function writeReleaseNotes(desktop: string): void;
export function nightlyNotes(repo: string, version: string): string;
export function nightlyRanges(stable: string, tags: string[], version: string): { version: string; from: string; to: string }[];
export function notesBody(subjects: string[]): string;
export function renderSections(sections: { version: string; body: string }[]): string;
