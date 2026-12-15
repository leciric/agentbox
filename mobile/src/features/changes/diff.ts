// What the Changes screen works out from what the daemon sends: an agent's
// changed files (its diff's numstat) or a pull request's (GitHub's), as one
// list; a file's patch split into the lines a narrow screen shows; and where
// each screen is. After the desktop's lib/pulls.ts (parsePatch) and
// lib/reviewNotes.ts (parseNumstat, splitGitDiff), which import what the
// phone doesn't have (Shiki, mdast). Kept apart from the screen so it can be
// tested.
import type * as T from '../../shared/api.ts';

// Where the changes come from: an agent's diff against its base, read live
// from its worktree, or a pull request's, read from GitHub.
export type Source = { project: string; agent: string } | { project: string; pr: number };

export const isPull = (s: Source): s is { project: string; pr: number } => 'pr' in s;

// A changed file as the list shows it. noDiff is a file with no patch to
// show: binary, or (a pull request's) too big for GitHub to send.
export interface ChangedFile {
  path: string;
  previousPath?: string;
  added: number;
  removed: number;
  binary: boolean;
  noDiff: boolean;
}

// parseNumstat reads the daemon's "added<TAB>removed<TAB>path" lines, or
// undefined when the text isn't that (a daemon from before ?files=true sends
// the whole diff).
export function parseNumstat(text: string): ChangedFile[] | undefined {
  const out: ChangedFile[] = [];
  for (const line of text.split('\n')) {
    if (!line) continue;
    const m = /^(\d+|-)\t(\d+|-)\t(.+)$/.exec(line);
    if (!m) return undefined;
    const binary = m[1] === '-';
    out.push({ path: m[3], added: binary ? 0 : Number(m[1]), removed: m[2] === '-' ? 0 : Number(m[2]), binary, noDiff: binary });
  }
  return out;
}

// fromPullFiles is a pull request's files as the list shows them.
export function fromPullFiles(files: T.PullFile[]): ChangedFile[] {
  return files.map((f) => ({
    path: f.path,
    previousPath: f.previousPath || undefined,
    added: f.additions,
    removed: f.deletions,
    binary: !f.hasDiff && f.additions + f.deletions === 0 && f.status !== 'renamed',
    noDiff: !f.hasDiff,
  }));
}

// patchOf is one file's `git diff` from its first hunk, without the headers
// (diff --git, index, ---, +++) parsePatch would read as lines.
export function patchOf(gitDiff: string): string {
  const lines = gitDiff.split('\n');
  const at = lines.findIndex((l) => l.startsWith('@@'));
  return at < 0 ? '' : lines.slice(at).join('\n').replace(/\n+$/, '');
}

// A line of a unified diff: one it adds, one it removes, one around them, a
// hunk's header, or git's note ("No newline at end of file"). Old and new are
// its numbers on each side.
export type DiffLine =
  | { kind: 'hunk'; text: string }
  | { kind: 'add' | 'del' | 'context'; text: string; old?: number; new?: number }
  | { kind: 'note'; text: string };

export function parsePatch(patch: string): DiffLine[] {
  const out: DiffLine[] = [];
  let oldLine = 0;
  let newLine = 0;
  for (const line of patch.split('\n')) {
    const hunk = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line);
    if (hunk) {
      oldLine = Number(hunk[1]);
      newLine = Number(hunk[2]);
      out.push({ kind: 'hunk', text: line });
    } else if (line.startsWith('+')) out.push({ kind: 'add', text: line.slice(1), new: newLine++ });
    else if (line.startsWith('-')) out.push({ kind: 'del', text: line.slice(1), old: oldLine++ });
    else if (line.startsWith('\\')) out.push({ kind: 'note', text: line.slice(1).trim() });
    else if (out.length > 0) out.push({ kind: 'context', text: line.slice(1), old: oldLine++, new: newLine++ });
  }
  return out;
}

// lineNumber is the one number a narrow screen shows beside a line: the
// line's in the new file, or for a removed line, in the old one.
export const lineNumber = (l: DiffLine): number | undefined => (l.kind === 'add' || l.kind === 'context' ? l.new : l.kind === 'del' ? l.old : undefined);

// gutterDigits is how wide the line numbers' column is, in digits.
export function gutterDigits(lines: DiffLine[]): number {
  let max = 0;
  for (const l of lines) max = Math.max(max, lineNumber(l) ?? 0);
  return Math.max(2, String(max).length);
}

// shown is a line's code as the phone shows it: tabs as two spaces, which a
// narrow screen can't spare eight of, and no carriage return.
export const shown = (text: string) => text.replace(/\t/g, '  ').replace(/\r$/, '');

// longest is the most characters any line shows, for how wide the diff is
// when lines don't wrap.
export function longest(lines: DiffLine[]): number {
  let max = 0;
  for (const l of lines) max = Math.max(max, shown(l.text).length);
  return max;
}

// splitPath is a path's folder, with its slash, and its name.
export function splitPath(path: string): { dir: string; name: string } {
  const slash = path.lastIndexOf('/');
  return { dir: path.slice(0, slash + 1), name: path.slice(slash + 1) };
}

// around is where a file sits in the list, and the files before and after it.
export function around(files: ChangedFile[], path: string): { index: number; prev?: ChangedFile; next?: ChangedFile } {
  const index = files.findIndex((f) => f.path === path);
  if (index < 0) return { index };
  return { index, prev: files[index - 1], next: files[index + 1] };
}

export function totals(files: ChangedFile[]): { added: number; removed: number } {
  return files.reduce((t, f) => ({ added: t.added + f.added, removed: t.removed + f.removed }), { added: 0, removed: 0 });
}

// changesHref is the Changes screen for a source: its list of files, or with
// path, that file's diff.
export function changesHref(source: Source, path?: string): string {
  const q = new URLSearchParams();
  if (isPull(source)) q.set('pr', String(source.pr));
  else q.set('agent', source.agent);
  if (path) q.set('path', path);
  return `/changes/${encodeURIComponent(source.project)}?${q.toString()}`;
}

// sourceOf is the source a Changes screen's route names, or undefined when it
// names none that makes sense.
export function sourceOf(params: { project?: string | string[]; agent?: string | string[]; pr?: string | string[] }): Source | undefined {
  const one = (v?: string | string[]) => (Array.isArray(v) ? v[0] : v) || undefined;
  const project = one(params.project);
  if (!project) return undefined;
  const pr = one(params.pr);
  if (pr !== undefined) return /^[1-9][0-9]*$/.test(pr) ? { project, pr: Number(pr) } : undefined;
  const agent = one(params.agent);
  return agent ? { project, agent } : undefined;
}

// sourceKey keys a source's queries.
export const sourceKey = (s: Source) => (isPull(s) ? `${s.project}#${s.pr}` : `${s.project}/${s.agent}`);
