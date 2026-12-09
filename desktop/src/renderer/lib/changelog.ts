// Parses CHANGELOG.md's Keep a Changelog shape, so the What's new view can
// render it. Kept apart from the file it actually reads (lib/whatsnew.ts,
// which imports the bundled changelog.md) so this can be unit tested without
// Vite's `?raw` import.

export interface ChangelogSection {
  version: string;
  body: string;
}

// A version heading is either hand-written, `## 0.5.0`, or release-please's
// own shape, `## [0.6.0](https://.../compare/v0.5.0...v0.6.0) (2026-09-26)`:
// a markdown link in place of the plain version, followed by a date in
// parentheses. Either way, only the version itself is kept.
const heading = /^## (?:\[([^\]]+)\]\([^)]*\)|(\S+))/;

export function parseChangelog(raw: string): ChangelogSection[] {
  const sections: ChangelogSection[] = [];
  let current: ChangelogSection | undefined;
  for (const line of raw.split('\n')) {
    const match = heading.exec(line);
    if (match) {
      const version = match[1] ?? match[2];
      current = { version, body: '' };
      sections.push(current);
      continue;
    }
    if (current) current.body += line + '\n';
  }
  for (const section of sections) section.body = section.body.trim();
  return sections;
}

// releasedSections drops Unreleased, leaving the versions newest first.
export function releasedSections(sections: ChangelogSection[]): ChangelogSection[] {
  return sections.filter((s) => s.version !== 'Unreleased');
}

// startIndex is where What's new opens in `released` (newest first): the
// running version's section, or the newest one when it isn't in the changelog
// (a development build, or one cut before its own release notes landed).
export function startIndex(released: ChangelogSection[], version: string): number {
  return Math.max(0, released.findIndex((s) => s.version === version));
}
