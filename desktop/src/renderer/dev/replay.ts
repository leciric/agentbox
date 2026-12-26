// Replays for the preview (components/replay): what the daemon's GET
// …/replay (internal/timeline/replay.go) would answer for the ?replay=
// scenarios, a morning's work on a button with its pictures, a question and a
// failed test, or, with &long=1, the 7,000 moments of an agent that worked
// for days, to scrub and play at that size.
import type * as T from '../../shared/api';
import { openReplay } from '../lib/replay';
import { devRequests, PROJECT, setMediaFile } from './fixtures';
import { screen } from './notifications';

const min = 60_000;
const start = Date.parse('2026-12-24T09:12:00Z');
type Moment = Omit<T.ReplayMoment, 'item' | 'kind'>;

const files = ['desktop/src/renderer/components/NewProjectButton.tsx', 'desktop/src/shared/i18n/en-US.ts', 'desktop/src/shared/i18n/pt-BR.ts', 'desktop/src/renderer/components/v2/a-folder-with-a-long-name/SidebarProjectsSectionHeader.test.ts'];
const edit = (file: number, lines: string[]): Moment => ({ paths: [files[file]!], command: `Edit ${files[file]}`, lines: [`--- ${files[file]}`, ...lines] });

const story: [number, string, Moment][] = [
  [0, 'task', { text: 'The **New project** button is hard to find. Put it at the top of the sidebar, and give it a shortcut.\n\n- both languages\n- light and dark' }],
  [0.3, 'message', { text: 'I’ll look at how the sidebar lays out its header first, then move the button.' }],
  [0.5, 'read', { command: 'Read SidebarV2.tsx', paths: ['desktop/src/renderer/components/v2/SidebarV2.tsx'] }],
  [1.2, 'run', { command: "rg -n 'newProject' desktop/src/renderer | head", output: 'components/HomeView.tsx:88:  onClick={newProject}\ncomponents/v2/SidebarV2.tsx:412:  {t(\'project.new\')}', took: 300 }],
  [3, 'edit', edit(0, ['-export function NewProjectButton() {', '+export function NewProjectButton({ shortcut }: { shortcut?: string }) {', '+  const t = useT();'])],
  [4, 'edit', edit(1, ["+  'project.new.shortcut': 'New project ({keys})',"])],
  [4.2, 'edit', edit(2, ["+  'project.new.shortcut': 'Novo projeto ({keys})',"])],
  [5, 'test', { command: 'node --test src/renderer/components/v2', output: '✖ the header keeps its height\n  expected 40, got 44\n\nℹ pass 11\nℹ fail 1', status: 'failed', took: 4_200 }],
  [6, 'message', { text: 'The header grew by 4 px: the button’s own padding. `h-8` keeps it at 40.' }],
  [6.4, 'edit', edit(3, ['-  assert.equal(height, 44);', '+  assert.equal(height, 40);'])],
  [7, 'test', { command: 'node --test src/renderer/components/v2', output: 'ℹ pass 12\nℹ fail 0', status: 'passed', took: 3_900 }],
  [8, 'desktop', { command: 'agentbox media screenshot --target display --name sidebar', output: 'Saved sidebar.png', took: 900 }],
  [9, 'run', { command: "git commit -am 'feat: New project is at the top of the sidebar'", output: '[agentbox/new-project 4be1c09] feat: New project is at the top of the sidebar\n 4 files changed, 6 insertions(+), 2 deletions(-)', took: 200 }],
  [9.5, 'run', { command: 'agentbox ask "Ctrl+N or Ctrl+Shift+N?"', output: 'Ctrl+Shift+N: Ctrl+N is New task.', took: 64 * min }],
  [75, 'message', { text: 'Ctrl+Shift+N it is.' }],
  [76, 'edit', edit(0, ["+  useShortcut('mod+shift+n', open);"])],
  [78, 'desktop', { text: 'Record pressing the shortcut in the real app, then the light theme.' }],
  [81, 'pr', { command: "agentbox pr create --title 'feat: New project is at the top of the sidebar'", output: 'https://github.com/leciric/agentbox/pull/1234', took: 2_100 }],
  [82, 'message', { text: 'Done: the button is at the top of the sidebar and **Ctrl+Shift+N** opens it. PR [#1234](https://github.com/leciric/agentbox/pull/1234).' }],
];

function shot(id: string, name: string, hue: number, at: number, dark: boolean): T.MediaItem {
  setMediaFile(id, screen(name, hue, dark));
  return { id, agent: `${PROJECT}/agent-12`, kind: 'screenshot', name, size: 210_000, source: 'agent', meta: { width: 1280, height: 800 }, createdAt: new Date(start + at * min).toISOString() };
}

function short(dark: boolean): { run: T.Replay; moments: T.ReplayMoment[] } {
  const at = (m: number) => m * min;
  const moments = story.map(([, kind, m], i) => ({ item: `r${i}`, kind, ...m }));
  return {
    moments,
    run: {
      start: new Date(start).toISOString(), end: new Date(start + 82.5 * min).toISOString(),
      times: story.map(([m]) => at(m)), kinds: story.map(([, kind]) => kind), pageSize: 100, pages: ['a'], files,
      marks: [
        { kind: 'turn', at: 0, title: 'The New project button is hard to find. Put it at the top of the sidebar, and give it a shortcut.' },
        { kind: 'failed', at: at(5), title: 'node --test src/renderer/components/v2' },
        { kind: 'commit', at: at(9), title: 'feat: New project is at the top of the sidebar', ref: '4be1c09' },
        { kind: 'question', at: at(9.5), title: 'Ctrl+N or Ctrl+Shift+N?', text: 'Ctrl+N or Ctrl+Shift+N?' },
        { kind: 'answer', at: at(73.5), title: 'Ctrl+Shift+N: Ctrl+N is New task.', text: 'Ctrl+Shift+N: Ctrl+N is New task.' },
        { kind: 'pr', at: at(81), title: 'feat: New project is at the top of the sidebar', ref: '1234' },
      ],
      changes: [
        { at: at(3), file: 0, added: 2, removed: 1 }, { at: at(4), file: 1, added: 1 }, { at: at(4.2), file: 2, added: 1 },
        { at: at(6.4), file: 3, added: 1, removed: 1 }, { at: at(76), file: 0, added: 3, removed: 1 },
      ],
      media: [shot('rp-1', 'sidebar', 265, 8, dark), shot('rp-2', 'shortcut-light', 200, 79, dark)],
    },
  };
}

function long(): { run: T.Replay; moments: T.ReplayMoment[] } {
  const n = 7_000;
  const kinds = ['message', 'run', 'run', 'read', 'edit', 'run', 'test', 'run', 'read', 'edit'];
  const times: number[] = [];
  let now = 0;
  for (let i = 0; i < n; i++) times.push((now += i % 900 === 899 ? 9 * 60 * min : 2_000 + ((i * 7919) % 9_000)));
  const of = (i: number) => (i === 0 ? 'task' : kinds[i % 10]!);
  const moments = times.map((_, i): T.ReplayMoment => {
    const kind = of(i);
    if (kind === 'task' || kind === 'message') return { item: `l${i}`, kind, text: `Part **${i}**: the next piece of the work, and why it is next.` };
    if (kind === 'edit') return { item: `l${i}`, kind, ...edit(i % 4, [`-  const n = ${i - 1};`, `+  const n = ${i};`]) };
    return { item: `l${i}`, kind, command: `go test ./internal/pkg${i % 40}`, output: `ok  \tagentbox/internal/pkg${i % 40}\t${i % 9}.2s\n`.repeat(20), took: 1_500, status: i % 97 === 0 ? 'failed' : '' };
  });
  const paths = Array.from({ length: 400 }, (_, i) => `internal/pkg${i % 40}/file${i}.go`);
  return {
    moments,
    run: {
      start: new Date(start).toISOString(), end: new Date(start + now).toISOString(), times, kinds: times.map((_, i) => of(i)), pageSize: 100,
      pages: Array.from({ length: n / 100 }, (_, i) => `p${i}`), files: paths,
      marks: times.flatMap((at, i): T.ReplayMark[] => (i % 700 === 0 ? [{ kind: 'turn', at, title: `Message ${i / 700 + 1}` }] : i % 97 === 0 ? [{ kind: 'failed', at, title: `go test ./internal/pkg${i % 40}` }] : i % 233 === 0 ? [{ kind: 'commit', at, title: `feat: part ${i}`, ref: 'abc1234' }] : [])),
      changes: times.flatMap((at, i) => (of(i) === 'edit' ? [{ at, file: (i * 31) % 400, added: i % 50, removed: i % 13 }] : [])),
      media: [],
    },
  };
}

// seedReplay answers the replay routes for every agent and opens agent-12's.
export function seedReplay(isLong: boolean): void {
  const { run, moments } = isLong ? long() : short(document.documentElement.dataset.appearance !== 'light');
  devRequests.push((method, path) => {
    const m = method === 'GET' ? /^\/v1\/agents\/[^/]+\/[^/]+\/replay(?:\/moments\?page=(\d+))?$/.exec(path) : null;
    if (!m) return undefined;
    const page = Number(m[1]);
    const body = m[1] === undefined ? run : { page, moments: moments.slice(page * run.pageSize, (page + 1) * run.pageSize) };
    return { status: 200, body: JSON.stringify(body), contentType: 'application/json' };
  });
  openReplay({ ref: `${PROJECT}/agent-12`, title: 'New project at the top of the sidebar', past: false });
}
