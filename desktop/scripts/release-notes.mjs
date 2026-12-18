// The release notes What's new renders, written into src/renderer/ before Vite
// runs so they're inlined into the renderer's JS (lib/whatsnew.ts imports
// both with `?raw`), with nothing fetched or read from git at runtime:
//
//   - changelog.md, a copy of the repo's CHANGELOG.md. release-please writes
//     it, for stable releases only.
//   - nightly-notes.md, for a nightly build only (its desktop/package.json is
//     stamped X.Y.Z-nightly.YYYYMMDD.N by scripts/release-build.sh): one
//     section per nightly since the last stable release, from the
//     conventional-commit PR titles between consecutive nightly tags, grouped
//     as release-please groups CHANGELOG.md. Empty for any other build, and
//     whenever git can't tell (no tags in a shallow checkout, no git at all).
import { execFileSync } from 'node:child_process';
import { copyFileSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const repoURL = 'https://github.com/leciric/agentbox';

// The same grouping as .github/release-please-config.json's changelog-sections:
// test, ci, docs and chore (and anything else) are left out.
const groups = [
  ['Added', ['feat']],
  ['Fixed', ['fix', 'perf']],
  ['Changed', ['refactor']],
];

const nightlyVersion = /^(\d+)\.(\d+)\.(\d+)-nightly\.(\d{8})\.(\d+)$/;

export function writeReleaseNotes(desktop) {
  copyFileSync(join(desktop, '../CHANGELOG.md'), join(desktop, 'src/renderer/changelog.md'));
  const { version } = JSON.parse(readFileSync(join(desktop, 'package.json'), 'utf8'));
  writeFileSync(join(desktop, 'src/renderer/nightly-notes.md'), nightlyNotes(join(desktop, '..'), version));
}

export function nightlyNotes(repo, version) {
  if (!nightlyVersion.test(version)) return '';
  const git = (...args) => execFileSync('git', ['-C', repo, ...args], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
  try {
    // The newest stable release this commit contains: v-tags without a
    // prerelease part (vmdisk-* and nightly tags don't match).
    const stable = git('describe', '--tags', '--abbrev=0', '--match', 'v[0-9]*', '--exclude', 'v*-*', 'HEAD');
    // Every nightly tag; nightlyRanges keeps those since `stable`. They're
    // picked by version, not by `--merged HEAD`: a nightly of the release PR
    // is tagged on release-please's own commit, which main never contains.
    // Its parent is on main, so `<tag>..HEAD` is still exactly what came after.
    const tags = git('tag', '--list', 'v*-nightly.*').split('\n').filter(Boolean);
    const sections = nightlyRanges(stable, tags, version).map((r) => {
      const subjects = git('log', '--no-merges', '--format=%s', `${r.from}..${r.to}`).split('\n');
      return { version: r.version, body: notesBody(subjects) };
    });
    return renderSections(sections);
  } catch {
    return '';
  }
}

// nightlyRanges pairs each nightly since `stable` (a tag, vX.Y.Z) with the
// commits it added: from the nightly (or stable release) before it to its own
// tag, and for the one being built, whose tag doesn't exist yet (or is being
// rebuilt), to HEAD. A nightly is since `stable` when it leads up to a later
// release, and the newest 10 are all the nightly workflow keeps. Newest first.
export function nightlyRanges(stable, tags, version) {
  const own = parseNightly(version);
  const base = /^v(\d+)\.(\d+)\.(\d+)$/.exec(stable)?.slice(1).map(Number);
  if (!own || !base) return [];
  const earlier = tags
    .map((tag) => ({ tag, v: parseNightly(tag.replace(/^v/, '')) }))
    .filter((t) => t.v && compareNightly(t.v.slice(0, 3), base) > 0 && compareNightly(t.v, own) < 0)
    .sort((a, b) => compareNightly(a.v, b.v));
  const ranges = [];
  let from = stable;
  for (const t of earlier) {
    ranges.push({ version: t.tag.replace(/^v/, ''), from, to: t.tag });
    from = t.tag;
  }
  ranges.push({ version, from, to: 'HEAD' });
  return ranges.reverse();
}

function parseNightly(version) {
  const m = nightlyVersion.exec(version);
  return m ? m.slice(1).map(Number) : undefined;
}

function compareNightly(a, b) {
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return a[i] - b[i];
  return 0;
}

const conventional = /^(\w+)(?:\(([^)]*)\))?!?:\s*(.+)$/;

// notesBody groups conventional-commit subjects into Keep a Changelog
// sections, each line as release-please writes it: the scope in bold, and
// the PR number linked.
export function notesBody(subjects) {
  const byGroup = new Map(groups.map(([name]) => [name, []]));
  for (const subject of subjects) {
    const m = conventional.exec(subject.trim());
    if (!m) continue;
    const [, type, scope, text] = m;
    const group = groups.find(([, types]) => types.includes(type));
    if (!group) continue;
    const linked = text.replace(/\(#(\d+)\)\s*$/, `([#$1](${repoURL}/issues/$1))`);
    byGroup.get(group[0]).push(`* ${scope ? `**${scope}:** ` : ''}${linked}`);
  }
  return [...byGroup]
    .filter(([, lines]) => lines.length > 0)
    .map(([name, lines]) => `### ${name}\n\n${lines.join('\n')}`)
    .join('\n\n');
}

export function renderSections(sections) {
  return sections.map((s) => `## ${s.version}\n\n${s.body}`.trim() + '\n').join('\n');
}
