// changelog.md is copied from the repo root's CHANGELOG.md, and
// nightly-notes.md generated from git for a nightly build (empty otherwise),
// at build time (desktop/scripts/release-notes.mjs), and inlined here by
// Vite's `?raw` import: the What's new view has nothing to fetch, packaged or not.
import raw from '../changelog.md?raw';
import nightlyRaw from '../nightly-notes.md?raw';
import { parseChangelog, releasedSections, whatsNewPages, withNightlies, type ChangelogSection, type WhatsNewPage } from './changelog';

export type { ChangelogSection, WhatsNewPage };

// Every section, newest first: a nightly's own notes, then the releases'.
export const releaseNotes: ChangelogSection[] = withNightlies(parseChangelog(nightlyRaw), releasedSections(parseChangelog(raw)));

export function releaseNotesPages(version: string, since?: string): { pages: WhatsNewPage[]; start: number } {
  return whatsNewPages(releaseNotes, version, since);
}
// Where the version What's new was last shown for is remembered, so it can be
// shown automatically once after an update — never on the very first run,
// since nobody wants "what's new" the first time they open the app.
const seenKey = 'agentbox.whatsnew.lastSeenVersion';

export function shouldShowAutomatically(version: string): boolean {
  const seen = lastSeenVersion();
  return seen !== undefined && seen !== version;
}

// lastSeenVersion is the version What's new was last seen at, read before
// markSeen moves it on: after an update, What's new shows everything since.
export function lastSeenVersion(): string | undefined {
  try {
    return localStorage.getItem(seenKey) ?? undefined;
  } catch {
    return undefined;
  }
}

export function markSeen(version: string): void {
  try {
    localStorage.setItem(seenKey, version);
  } catch {
    // A browser that refuses storage: What's new just won't auto-show.
  }
}
