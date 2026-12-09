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

// A version as AgentBox numbers them: X.Y.Z for a release, and
// X.Y.Z-nightly.YYYYMMDD.N for a nightly leading up to X.Y.Z, which is older
// than X.Y.Z itself. Anything else (a development build's "dev") is undefined.
function versionKey(version: string): number[] | undefined {
  const m = /^(\d+)\.(\d+)\.(\d+)(?:-nightly\.(\d{8})\.(\d+))?$/.exec(version);
  if (!m) return undefined;
  const [, major, minor, patch, date, run] = m;
  // A release sorts after every nightly of it.
  return [major, minor, patch].map(Number).concat(date ? [Number(date), Number(run)] : [Infinity, Infinity]);
}

export function isNightly(version: string): boolean {
  return /-nightly\.\d{8}\.\d+$/.test(version);
}

// compareVersions orders two versions (negative when a is older), or is
// undefined when either isn't one AgentBox would number.
export function compareVersions(a: string, b: string): number | undefined {
  const ka = versionKey(a);
  const kb = versionKey(b);
  if (!ka || !kb) return undefined;
  for (let i = 0; i < ka.length; i++) if (ka[i] !== kb[i]) return ka[i] < kb[i] ? -1 : 1;
  return 0;
}

// withNightlies puts a nightly's own notes (newest first) ahead of the
// changelog's released sections, dropping any version both have.
export function withNightlies(nightly: ChangelogSection[], released: ChangelogSection[]): ChangelogSection[] {
  const seen = new Set(nightly.map((s) => s.version));
  return [...nightly, ...released.filter((s) => !seen.has(s.version))];
}

// A page of What's new: usually one version's notes, but after an update,
// every version since the one seen last, together.
export type WhatsNewPage = ChangelogSection[];

// whatsNewPages splits `sections` (newest first) into pages and says which
// one opens: the running version's. On a nightly, given `since`, the version
// What's new was last seen at, the opening page holds every section after it
// up to the running one, so skipping several nightlies shows all of them at
// once. A stable build (or a development one, a downgrade, or no `since`)
// keeps every version a page of its own, as What's new always has.
export function whatsNewPages(sections: ChangelogSection[], version: string, since?: string): { pages: WhatsNewPage[]; start: number } {
  const at = startIndex(sections, version);
  let end = at + 1;
  if (since && isNightly(version) && sections[at] && (compareVersions(sections[at].version, since) ?? 0) > 0) {
    while (end < sections.length && (compareVersions(sections[end].version, since) ?? 0) > 0) end++;
  }
  const pages = [...sections.slice(0, at).map((s) => [s]), sections.slice(at, end), ...sections.slice(end).map((s) => [s])].filter((p) => p.length > 0);
  return { pages, start: Math.min(at, Math.max(0, pages.length - 1)) };
}

// The pager: page 1 is the newest, so Newer (on the left, and ←) steps back
// toward 1 and Older (on the right, and →) counts up, newer to older.
export type PageMove = 'newer' | 'older';

export function movePage(index: number, count: number, move: PageMove): number {
  return Math.max(0, Math.min(count - 1, index + (move === 'older' ? 1 : -1)));
}

export function arrowMove(key: string): PageMove | undefined {
  return key === 'ArrowLeft' ? 'newer' : key === 'ArrowRight' ? 'older' : undefined;
}
