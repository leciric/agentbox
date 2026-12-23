// With ?app=: "Ready to review" (components/ReadyToReview.tsx, opened from
// v2/ReviewV2.tsx) with three agents waiting. agent-12's
// carousel has two screenshots, a recording (drawn here, on a canvas) and its
// Hatch pages (dev/pages.ts), then its pull request in full, which merges;
// agent-41's pull request fails its checks, so it can't. Opening an agent
// moves it to Reviewed, which the dev bridge remembers (reviewRequest), and
// two agents are there already. &review=many has forty more waiting, for the
// list to load on scroll. &review=pairs gives agent-15 before/after pairs to
// compare (pairs() below).
import type { QueryClient } from '@tanstack/react-query';
import type * as T from '../../shared/api';
import { HomeProject as T_HOME } from '../../shared/api';
import { resetProjectSeenForTest } from '../lib/attention';
import { bigDiff, buildFixtures, devAgentDiffs, devRequests, pageOf, patchDevAgent, PROJECT, setMediaFile, setMediaSteps } from './fixtures';
import { setDraft } from '../lib/drafts';
import { screen } from './notifications';
import { seedPages } from './pages';
import { glances } from './caseGlances';
import { setDesktopStandIn, standIn } from '../components/pip/standIn';

const min = 60_000;
const ago = (ms: number) => new Date(Date.now() - ms).toISOString();

const pr: T.PullRequest = {
  number: 318,
  title: 'feat: a "New project" button at the top of the sidebar',
  state: 'open',
  checks: 'passing',
  url: 'https://github.com/leciric/agentbox/pull/318',
  additions: 142,
  deletions: 17,
  baseBranch: 'main',
  headBranch: 'agentbox/new-project-button',
  headSha: 'f00d318',
  author: 'leciric',
};

let waiting: T.ReviewItem[] = [];
let decided: T.ReviewItem[] = [];
let client: QueryClient | undefined;

function items(): T.ReviewItem[] {
  const item = (agent: string, title: string, branch: string, finished: number, more: Partial<T.ReviewItem> = {}): T.ReviewItem => ({
    project: PROJECT,
    agent,
    ref: `${PROJECT}/${agent}`,
    title,
    branch,
    ai: 'claude',
    finishedAt: ago(finished),
    fingerprint: `{"f":"${agent}"}`,
    ...more,
  });
  return [
    // agent-15 and agent-17 recorded what they checked, notes marking each
    // check (evidence() below): the lead chat's evidence cards in v2.
    item('agent-15', 'Settings tabs no longer clip at 1024px', 'agentbox/settings-tabs-clip', 2 * min, {
      pr: { ...pr, number: 371, title: 'fix: Settings’ section list fits at 1024px and in pt-BR', additions: 20, deletions: 4, headBranch: 'agentbox/settings-tabs-clip', checks: new URLSearchParams(location.search).get('checks') === 'run' ? 'pending' : new URLSearchParams(location.search).get('checks') === 'pass' ? 'passing' : 'failing' },
      summary:
        'The section list was a fixed 248px column with nowrap labels, so pt-BR’s longer names pushed the page past the window. It is now `minmax(180px, 248px)` and labels wrap.\n\nChecked dark and light, en-US and pt-BR, at 1024×640 and 800×600.',
      changes: { files: 2, insertions: 20, deletions: 4, dirty: false },
      case: glances['agent-15'],
      // &round=2: back from a Send back, unopened, and its headline rewritten
      // by the agent since (agentbox review headline).
      ...(new URLSearchParams(location.search).get('round') === '2'
        ? {
            updated: true,
            headline: { title: 'The menu fits at 1440', description: 'The menu measures its items once fonts load, so all six fit at 1440 and 1280.', source: 'agent', at: ago(7 * min) },
          }
        : {}),
    }),
    item('agent-17', 'Markdown renders in Ctrl+K and sidebar previews', 'agentbox/markdown-previews', 8 * min, {
      ai: 'codex',
      summary: 'Previews now go through the inline Markdown renderer, clamped to two lines. Not pushed yet: waiting on your look before opening a PR.',
      changes: { files: 1, insertions: 3, deletions: 2, dirty: true },
      case: glances['agent-17'],
    }),
    // agent-18's pull request is merged: its finished card is hidden in the lead
    // chat behind "1 merged hidden" (lib/finished.ts).
    item('agent-18', 'Sidebar remembers its width', 'agentbox/sidebar-width', 40 * min, {
      pr: { ...pr, number: 366, title: 'feat: the sidebar remembers its width', state: 'merged', headBranch: 'agentbox/sidebar-width' },
      summary: 'Dragging the sidebar edge is kept across restarts.',
      changes: { files: 3, insertions: 31, deletions: 2, dirty: false },
    }),
    item('agent-12', 'Add a "New project" button to the Sidebar', 'agentbox/new-project-button', 3 * min, {
      pr,
      summary:
        'Added a **New project** button at the top of the sidebar, with a tooltip and the `Ctrl+Shift+N` shortcut.\n\n- The empty sidebar points at it too\n- Strings are in en-US and pt-BR\n\nScreenshots and a recording are in Media; PR #318 is green.',
      changes: { files: 4, insertions: 142, deletions: 17, dirty: false },
      case: glances['agent-12'],
    }),
    item('agent-41', 'Release CI: find what failed', 'agentbox/release-ci-failures', 40 * min, {
      ai: 'codex',
      // &checks=pending has its checks still running, for "Resolved — merge when CI is green".
      pr: { ...pr, number: 312, title: 'fix: the release build waits for the signed Mac zip', checks: new URLSearchParams(location.search).get('checks') === 'pending' ? 'pending' : 'failing', additions: 12, deletions: 3, headBranch: 'agentbox/release-ci-failures' },
      summary: 'The release build started before the signed Mac zip was uploaded. It now waits for it. The Windows job still fails on a flaky test, so checks are red.',
      changes: { files: 2, insertions: 12, deletions: 3, dirty: false },
      case: glances['agent-41'],
      // The review's headline, made once by the cheap model (reviewheadline.go).
      headline: {
        title: 'Release waits for the signed Mac zip',
        description: 'The release build no longer starts before the signed Mac zip is uploaded.',
        bullets: ['Windows checks still fail on a flaky test'],
        source: 'model',
        at: new Date().toISOString(),
      },
    }),
    item('agent-98', 'Speed up the daemon’s startup', 'agentbox/agent-98-startup-is-slow-on-a-cold-cache-with-many-projects', 3 * 60 * min),
  ];
}

// many is forty more agents waiting, each an hour older than the last.
function many(): T.ReviewItem[] {
  return Array.from({ length: 40 }, (_, i) => {
    const agent = `agent-${200 + i}`;
    return { project: PROJECT, agent, ref: `${PROJECT}/${agent}`, title: `Task ${i + 1}: tidy the settings page`, branch: `agentbox/task-${i + 1}`, ai: 'claude', finishedAt: ago((4 + i) * 60 * min), fingerprint: `{"f":"${agent}"}` };
  });
}

// done is what was reviewed before the preview opened.
function done(): T.ReviewItem[] {
  const base = { project: PROJECT, ai: 'claude', fingerprint: '{}' };
  return [
    { ...base, agent: 'agent-07', ref: `${PROJECT}/agent-07`, title: 'Paginate the reminders list', branch: 'agentbox/reminders-pages', finishedAt: ago(5 * 60 * min), verdict: 'reviewed', reviewedAt: ago(2 * 60 * min), summary: 'Paginated the list, 50 a page.' },
    { ...base, agent: 'agent-03', ref: `${PROJECT}/agent-03`, title: 'Try a denser agent rail', branch: 'agentbox/dense-rail', finishedAt: ago(26 * 60 * min), verdict: 'dismissed', reviewedAt: ago(24 * 60 * min) },
  ];
}

function media(): T.MediaItem[] {
  const dark = document.documentElement.dataset.appearance !== 'light';
  const shot = (id: string, name: string, hue: number, at: number): T.MediaItem => {
    setMediaFile(id, screen(name, hue, dark));
    return { id, agent: `${PROJECT}/agent-12`, agentName: 'agent-12', kind: 'screenshot', name, file: `${name}.png`, mime: 'image/png', size: 210_000, source: 'agent', meta: { width: 1280, height: 800 }, createdAt: ago(at) };
  };
  return [
    shot('rv-before', 'sidebar-before', 262, 40 * min),
    shot('rv-after', 'sidebar-new-project-button', 150, 12 * min),
    {
      id: 'rv-rec',
      agent: `${PROJECT}/agent-12`,
      agentName: 'agent-12',
      kind: 'recording',
      name: 'new-project-walkthrough',
      file: 'new-project-walkthrough.webm',
      mime: 'video/webm',
      size: 1_400_000,
      source: 'agent',
      meta: { duration: 4 },
      createdAt: ago(5 * min),
    },
    { id: 'rv-note', agent: `${PROJECT}/agent-12`, agentName: 'agent-12', kind: 'note', name: 'note', size: 20, source: 'agent', text: 'Not in the carousel', meta: {}, createdAt: ago(4 * min) },
  ];
}

// settingsDiff is agent-15's pull request, #371, file by file.
const settingsDiff: Record<string, string> = {
  'desktop/src/renderer/components/SettingsPage.tsx': [
    '@@ -88,9 +88,11 @@ export function SettingsPage({ section }: { section: Section }) {',
    '   return (',
    '-    <div className="grid h-full grid-cols-[248px_1fr]">',
    '+    <div className="grid h-full grid-cols-[minmax(180px,248px)_minmax(0,1fr)]">',
    '       <nav className="overflow-y-auto border-r border-line p-2">',
    '-        {sections.map((s) => <NavRow key={s.id} {...s} className="whitespace-nowrap" />)}',
    '+        {sections.map((s) => (',
    '+          <NavRow key={s.id} {...s} className="min-w-0 text-balance leading-tight" />',
    '+        ))}',
    '       </nav>',
  ].join('\n'),
  'desktop/src/renderer/dev/scenarios.json': [
    '@@ -1,3 +1,17 @@',
    ' [',
    '+  { "id": "settings-1024-pt", "query": "settings=models&lang=pt-BR", "width": 1024, "height": 640 },',
    '+  { "id": "settings-800", "query": "settings=accounts", "width": 800, "height": 600 },',
  ].join('\n'),
};

// crowded is ?review=media: agent-12 with six recordings and four screenshots,
// the first recording's checks titled at length, for the strip and the
// "What it checked" column to be squeezed (a long strip must scroll on its
// own, the column wraps).
function crowded(): T.MediaItem[] {
  const items = evidence('agent-15', 'settings', 4 * min, 17, [
    [0.3, 'General at 1024×640 with the search box, the long section list and every tab open at once', 'Nothing past the right edge; the search box keeps its width and the Unbrokenly_long_identifier_that_would_not_wrap_unless_told_to stays inside.'],
    [5.2, 'Models in pt-BR: the longest labels wrap to two lines instead of clipping', ''],
    [9.5, 'Resources, light theme', ''],
    [13.5, 'Accounts at 800×600, the narrowest window the app allows', 'No horizontal scroll.'],
  ]);
  for (let i = 2; i <= 6; i++) {
    setMediaFile(`agent-15-rec${i}`, new URL('./concepts/media/settings.webm', import.meta.url).href);
    items.push({ ...items[0], id: `agent-15-rec${i}`, name: `walkthrough-${i}-at-another-size`, createdAt: ago((4 + i) * min) });
  }
  // The second, made with no notes, is cut by what agent-15 did on its
  // display (L2), its still stretches as ffmpeg finds them in settings.webm.
  setMediaSteps('agent-15-rec2', {
    from: 'actions',
    duration: 17.25,
    idle: [
      { from: 2.05, to: 5.4 },
      { from: 5.75, to: 8.9 },
      { from: 10.15, to: 13.15 },
      { from: 13.95, to: 17.25 },
    ],
    steps: [
      { at: 0, title: 'Open localhost:5173/settings' },
      { at: 5.3, title: 'Click Models', detail: 'Press Ctrl+L' },
      { at: 8.8, title: 'Click Resources' },
      { at: 13, title: 'Resize to 800×600' },
    ],
  });
  return items;
}

// pairs is ?review=pairs: agent-15's media as agent-635's was, a
// counts-project-dark-1920-before and its -after with another screenshot
// taken between them, plus a pair marked with --pair whose halves aren't the
// same size, which can't be highlighted, and a recording pair, played one
// after the other. The after moves a badge by a few pixels and changes its count,
// the kind of change only a highlight shows.
function pairs(): T.MediaItem[] {
  const base = { agent: `${PROJECT}/agent-15`, agentName: 'agent-15', source: 'agent', size: 200_000, mime: 'image/png' };
  const shot = (id: string, name: string, at: number, file: string, w: number, h: number, more: T.MediaMeta = {}): T.MediaItem => {
    setMediaFile(id, file);
    return { ...base, id, kind: 'screenshot', name, file: `${name}.png`, meta: { width: w, height: h, ...more }, createdAt: ago(at) };
  };
  const video = new URL('./concepts/media/settings.webm', import.meta.url).href;
  const poster = new URL('./concepts/media/settings-poster.jpg', import.meta.url).href;
  const rec = (id: string, side: 'before' | 'after', at: number): T.MediaItem => {
    setMediaFile(id, video, poster);
    return { ...base, id, kind: 'recording', name: `settings walkthrough (${side})`, mime: 'video/webm', meta: { duration: 17, pair: 'settings-walkthrough', side }, createdAt: ago(at) };
  };
  // Their steps, as the daemon cuts them from what agent-15 did on its
  // display (L2), and the stretches where settings.webm stands still, as
  // ffmpeg's freezedetect finds them in it. The after did one step the
  // before didn't, and left out one it did: the comparison lines the rest up.
  const idle = [
    { from: 2.05, to: 5.4 },
    { from: 5.75, to: 8.9 },
    { from: 10.15, to: 13.15 },
    { from: 13.95, to: 17.25 },
  ];
  const step = (at: number, title: string, detail?: string) => ({ at, title, detail });
  setMediaSteps('pr-walk-before', { from: 'actions', duration: 17.25, idle, steps: [step(0, 'Open Settings'), step(5.3, 'Resize to 1024×768'), step(8.8, 'Resize to 800×600'), step(13, 'Scroll the section list down')] });
  setMediaSteps('pr-walk-after', {
    from: 'actions',
    duration: 17.25,
    idle,
    steps: [step(0, 'Open Settings'), step(5.3, 'Resize to 1024×768'), step(8.8, 'Resize to 800×600', 'Click Appearance'), step(13, 'Switch the language to pt-BR')],
  });
  return [
    shot('pr-counts-before', 'counts-project-dark-1920-before', 30 * min, countsScreen(false, 1920, 1080), 1920, 1080),
    shot('pr-sidebar', 'sidebar-at-1024', 26 * min, new URL('./concepts/media/settings-2.webp', import.meta.url).href, 1280, 800, { url: 'http://localhost:5173/#/settings/models' }),
    rec('pr-walk-before', 'before', 24 * min),
    shot('pr-menu-before', 'menu at 1280', 20 * min, countsScreen(false, 1280, 800), 1280, 800, { pair: 'menu', side: 'before' }),
    shot('pr-counts-after', 'counts-project-dark-1920-after', 10 * min, countsScreen(true, 1920, 1080), 1920, 1080, { url: 'http://localhost:5173/#/projects/web?counts' }),
    rec('pr-walk-after', 'after', 8 * min),
    shot('pr-menu-after', 'menu at 1440', 6 * min, countsScreen(true, 1440, 900), 1440, 900, { pair: 'menu', side: 'after', url: 'http://localhost:5173/#/projects/app' }),
    // A test run and a measurement (a note, saved outside any recording, that
    // opens with a number): the review's Tests and Measurement tiles.
    {
      ...base,
      id: 'pr-vitest',
      kind: 'file',
      name: 'settings-vitest.xml',
      file: 'settings-vitest.xml',
      mime: 'application/xml',
      size: 6_000,
      text: '✓ SettingsView › sections wrap at 1024 (4)\n✓ SettingsView › pt-BR labels fit (3)\n✓ settings nav › keyboard (5)\n\nTest Files  6 passed (6)\n     Tests  48 passed | 1 skipped (49)',
      meta: { tests: { passed: 48, failed: 0, skipped: 1 } },
      createdAt: ago(4 * min),
    },
    { ...base, id: 'pr-open-time', kind: 'note', name: '412 ms → 96 ms to open Settings', text: '412 ms → 96 ms to open Settings\n\nMedian of 20 opens, dev build, 1024×768.', mime: 'text/plain', size: 80, meta: {}, createdAt: ago(3 * min) },
  ];
}

// big is ?review=big: agent-41's media (the one Work lists to review) at the sizes that break a fixed box,
// a desktop pair at 1920×1080, a phone pair at 420×2000, a pair of
// 3840×1080 dashboards across two monitors, the same sizes again alone, and
// a recording pair, all checked at every window size.
function big(agent: string): T.MediaItem[] {
  const base = { agent: `${PROJECT}/${agent}`, agentName: agent, source: 'agent', size: 900_000, mime: 'image/png' };
  const shot = (id: string, name: string, at: number, w: number, h: number, hue: number, after: boolean, side?: 'before' | 'after'): T.MediaItem => {
    setMediaFile(id, appScreen(w, h, hue, name, after));
    return { ...base, id, kind: 'screenshot', name, file: `${name}.png`, meta: { width: w, height: h, ...(side && { pair: name.replace(/-(before|after)$/, ''), side }) }, createdAt: ago(at) };
  };
  const video = new URL('./concepts/media/settings.webm', import.meta.url).href;
  const poster = new URL('./concepts/media/settings-poster.jpg', import.meta.url).href;
  const rec = (id: string, side: 'before' | 'after', at: number): T.MediaItem => {
    setMediaFile(id, video, poster);
    return { ...base, id, kind: 'recording', name: `settings walkthrough (${side})`, mime: 'video/webm', meta: { duration: 17, width: 1280, height: 800, pair: 'settings-walkthrough', side }, createdAt: ago(at) };
  };
  return [
    shot('big-desk-before', 'project-page-1920-before', 40 * min, 1920, 1080, 262, false, 'before'),
    shot('big-phone-before', 'phone-home-420x2000-before', 38 * min, 420, 2000, 200, false, 'before'),
    shot('big-wide-before', 'two-monitors-3840-before', 36 * min, 3840, 1080, 30, false, 'before'),
    rec('big-walk-before', 'before', 34 * min),
    shot('big-desk-after', 'project-page-1920-after', 20 * min, 1920, 1080, 262, true, 'after'),
    shot('big-phone-after', 'phone-home-420x2000-after', 18 * min, 420, 2000, 200, true, 'after'),
    shot('big-wide-after', 'two-monitors-3840-after', 16 * min, 3840, 1080, 30, true, 'after'),
    rec('big-walk-after', 'after', 14 * min),
    shot('big-phone', 'phone-settings-scrolled-420x2000', 10 * min, 420, 2000, 150, true),
    shot('big-wide', 'dashboard-3840x1080', 8 * min, 3840, 1080, 330, true),
    shot('big-small', 'tooltip-crop-320x120', 6 * min, 320, 120, 90, true),
    // Its test report, which the review's case reads its counts from.
    { ...base, id: 'big-junit', kind: 'file', name: 'release-junit.xml', file: 'release-junit.xml', mime: 'application/xml', size: 24_000, meta: { tests: { passed: 214, failed: 0, skipped: 3 } }, createdAt: ago(5 * min) },
  ];
}

// aspect is ?review=aspect: agent-41's media at the shapes a 16:9 stage
// gets wrong (components/ReviewProof.tsx, lib/zoom.ts): phone screenshots at
// 1080×1920 and 1170×2532, a square, a 4:3 window, three monitors at
// 5760×1080, a pair whose before is 4:3 and after 16:9, a screenshot
// recorded without a size (the stage waits for its file), and a phone
// recording stored as 1280×720 whose video is portrait, as a rotated one is.
function aspect(agent: string): T.MediaItem[] {
  const base = { agent: `${PROJECT}/${agent}`, agentName: agent, source: 'agent', size: 900_000, mime: 'image/png' };
  const shot = (id: string, name: string, at: number, w: number, h: number, hue: number, after: boolean, more: T.MediaMeta = { width: w, height: h }): T.MediaItem => {
    setMediaFile(id, appScreen(w, h, hue, name, after));
    return { ...base, id, kind: 'screenshot', name, file: `${name}.png`, meta: more, createdAt: ago(at) };
  };
  void recording(360, 640).then((url) => setMediaFile('aspect-rotated', url));
  return [
    shot('aspect-phone', 'phone-1080x1920', 40 * min, 1080, 1920, 200, false),
    shot('aspect-iphone', 'iphone-1170x2532', 38 * min, 1170, 2532, 150, false),
    shot('aspect-square', 'square-1200x1200', 36 * min, 1200, 1200, 90, false),
    shot('aspect-four-three', 'window-1600x1200', 34 * min, 1600, 1200, 30, false),
    shot('aspect-triple', 'three-monitors-5760x1080', 32 * min, 5760, 1080, 330, false),
    shot('aspect-pair-before', 'settings-4x3-before', 30 * min, 1600, 1200, 262, false, { width: 1600, height: 1200, pair: 'settings-4x3', side: 'before' }),
    shot('aspect-pair-after', 'settings-16x9-after', 20 * min, 1920, 1080, 262, true, { width: 1920, height: 1080, pair: 'settings-4x3', side: 'after' }),
    shot('aspect-unsized', 'unsized-900x1600', 18 * min, 900, 1600, 120, true, {}),
    { ...base, id: 'aspect-rotated', kind: 'recording', name: 'phone-rotated', file: 'phone-rotated.webm', mime: 'video/webm', meta: { duration: 4, width: 1280, height: 720 }, createdAt: ago(16 * min) },
  ];
}

// appScreen draws a w × h app as a PNG: a sidebar, a title and rows of cards
// filling the height, the after's second card a different colour and its
// badge moved, so a pair has something to compare.
function appScreen(w: number, h: number, hue: number, name: string, after: boolean): string {
  const canvas = Object.assign(document.createElement('canvas'), { width: w, height: h });
  const c = canvas.getContext('2d') as CanvasRenderingContext2D;
  c.fillStyle = '#121216';
  c.fillRect(0, 0, w, h);
  const side = w > 900 ? Math.min(360, w * 0.18) : 0;
  c.fillStyle = '#1b1b21';
  c.fillRect(0, 0, side, h);
  c.fillStyle = `hsl(${hue} 70% 60%)`;
  c.fillRect(0, 0, w, 8);
  c.fillStyle = '#e7e7ee';
  c.font = '600 36px Inter, sans-serif';
  c.fillText(name, side + 32, 72);
  const cols = Math.max(1, Math.floor((w - side - 32) / 420));
  const cw = (w - side - 32) / cols - 32;
  for (let y = 120, i = 0; y < h - 40; y += 150) {
    for (let x = 0; x < cols; x++, i++) {
      c.fillStyle = after && i === 1 ? `hsl(${hue} 50% 30%)` : '#24242c';
      c.fillRect(side + 32 + x * (cw + 32), y, cw, 120);
      c.fillStyle = '#c9c9d4';
      c.font = '22px Inter, sans-serif';
      c.fillText(`Card ${i + 1}`, side + 56 + x * (cw + 32), y + 44);
      c.fillStyle = `hsl(${(hue + i * 37) % 360} 60% 55%)`;
      c.fillRect(side + 56 + x * (cw + 32) + (after && i === 1 ? 24 : 0), y + 68, 80, 28);
    }
  }
  return canvas.toDataURL('image/png');
}

// countsScreen draws the sidebar's project rows with their "N to review"
// counts as a PNG, which the highlight can read (an SVG it can't): after,
// the second count reads 4 instead of 3, and sits 4px further right.
function countsScreen(after: boolean, w: number, h: number): string {
  const canvas = document.createElement('canvas');
  canvas.width = w;
  canvas.height = h;
  const c = canvas.getContext('2d') as CanvasRenderingContext2D;
  const k = w / 1920;
  c.scale(k, k);
  c.fillStyle = '#121216';
  c.fillRect(0, 0, 1920, 1080 / k);
  c.fillStyle = '#1b1b21';
  c.fillRect(0, 0, 360, 1080 / k);
  c.font = '600 22px Inter, sans-serif';
  c.fillStyle = '#e7e7ee';
  c.fillText('Projects', 32, 64);
  ['agentbox', 'pawly', 'hello-stack', 'docs-site', 'mobile-app', 'infra'].forEach((name, i) => {
    const y = 120 + i * 64;
    c.fillStyle = i === 1 ? '#26262e' : 'transparent';
    c.fillRect(16, y - 30, 328, 48);
    c.fillStyle = '#c9c9d4';
    c.font = '20px Inter, sans-serif';
    c.fillText(name, 40, y);
    const count = i === 0 ? 2 : i === 1 ? (after ? 4 : 3) : i === 3 ? 1 : 0;
    if (!count) return;
    const x = 268 + (i === 1 && after ? 4 : 0);
    c.strokeStyle = '#4a4a55';
    c.lineWidth = 2;
    c.beginPath();
    c.roundRect(x, y - 22, 60, 30, 15);
    c.stroke();
    c.fillStyle = '#c9c9d4';
    c.font = '16px Inter, sans-serif';
    c.fillText(`${count} to rev`, x + 8, y - 1);
  });
  c.fillStyle = '#e7e7ee';
  c.font = '600 40px Inter, sans-serif';
  c.fillText('pawly', 420, 100);
  c.fillStyle = '#2a2a33';
  for (let i = 0; i < 6; i++) c.fillRect(420, 160 + i * 110, 1400, 84);
  return canvas.toDataURL('image/png');
}

// lots is ?review=lots: agent-15 with 36 pieces of proof, every third a
// recording and the rest screenshots, for the modal to stay inside the window
// (the strip scrolls or wraps in a bounded area, the body and footer stay
// reachable).
function lots(): T.MediaItem[] {
  const items = crowded();
  const shot = items.find((m) => m.kind === 'screenshot');
  for (let i = items.length; i < 36; i++) {
    const id = `agent-15-lot${i}`;
    if (i % 3 === 0) {
      setMediaFile(id, new URL('./concepts/media/settings.webm', import.meta.url).href);
      items.push({ ...items[0], id, name: `walkthrough-${i}-at-another-size`, createdAt: ago((4 + i) * min) });
    } else {
      setMediaFile(id, new URL(`./concepts/media/settings-${(i % 4) + 1}.webp`, import.meta.url).href);
      items.push({ ...(shot ?? items[0]), id, kind: 'screenshot', mime: 'image/webp', name: `screen-${i}-settings`, createdAt: ago((4 + i) * min) });
    }
  }
  return items;
}

// evidence is an agent's recording of what it checked, one of the concept's
// (dev/concepts/media, the preview itself recorded), with a note marking each
// check as it began and a screenshot of each: what an agent following the
// brief leaves, which the review cuts into chapters (lib/review.ts proofOf).
function evidence(agent: string, story: string, startedAgo: number, duration: number, checks: [number, string, string][]): T.MediaItem[] {
  const ref = `${PROJECT}/${agent}`;
  const start = Date.now() - startedAgo;
  const at = (s: number) => new Date(start + s * 1000).toISOString();
  const base = { agent: ref, agentName: agent, source: 'agent', size: 0 };
  setMediaFile(`${agent}-rec`, new URL(`./concepts/media/${story}.webm`, import.meta.url).href);
  const items: T.MediaItem[] = [{ ...base, id: `${agent}-rec`, kind: 'recording', name: `${story}-walkthrough`, mime: 'video/webm', meta: { duration }, createdAt: at(0) }];
  checks.forEach(([s, title, more], i) => {
    items.push({ ...base, id: `${agent}-note-${i}`, kind: 'note', name: title, text: more ? `${title}\n${more}` : title, meta: {}, createdAt: at(s) });
    setMediaFile(`${agent}-shot-${i}`, new URL(`./concepts/media/${story}-${i + 1}.webp`, import.meta.url).href);
    items.push({ ...base, id: `${agent}-shot-${i}`, kind: 'screenshot', name: title.toLowerCase().replace(/[^a-z0-9]+/g, '-'), mime: 'image/webp', meta: { width: 1024, height: 640 }, createdAt: at(s + 1.5) });
  });
  return items;
}

// seedEvidence is the lead chat as agent-15 and agent-17 finishing leave it
// in v2: the notice the daemon writes the lead, which names them (shown as
// their evidence cards), and the lead's answer.
export function seedEvidence(queryClient: QueryClient): void {
  const key = ['chat', `${PROJECT}/lead`];
  const thread = queryClient.getQueryData<T.ChatThread>(key);
  if (!thread) return;
  const now = new Date().toISOString();
  const notice = (id: string, agents: string[], ms: number): T.ChatItem => ({ id, turn: 'l1', kind: 'notice', hidden: true, finished: agents.map((a) => `${PROJECT}/${a}`), text: `${agents.join(', ')} finished.`, createdAt: ago(ms), updatedAt: ago(ms) });
  const said = (id: string, text: string, ms: number): T.ChatItem => ({ id, turn: 'l1', kind: 'assistant', text, createdAt: ago(ms), updatedAt: ago(ms) });
  queryClient.setQueryData<T.ChatThread>(key, {
    ...thread,
    items: [
      ...thread.items,
      notice('ev18', ['agent-18'], 40 * min),
      notice('ev17', ['agent-17'], 8 * min),
      said('ev17a', 'agent-17 finished the markdown previews. It hasn’t opened a PR yet: its diff is on the review’s Changes tab.', 8 * min - 5_000),
      notice('ev15', ['agent-15'], 4 * min),
      notice('ev15b', ['agent-15'], 2 * min),
      said('ev15a', 'agent-15 fixed Settings’ clipped tabs (item 8 of the UX report). PR #371 is green, and its recording walks all four sizes.', 2 * min - 5_000),
    ].map((it) => ({ ...it, updatedAt: it.updatedAt || now })),
  });
}

// recording draws a few seconds of a cursor crossing a window, so the
// carousel has a video to play inline.
async function recording(w = 640, h = 400): Promise<string> {
  const canvas = Object.assign(document.createElement('canvas'), { width: w, height: h });
  const ctx = canvas.getContext('2d')!;
  const recorder = new MediaRecorder(canvas.captureStream(30), { mimeType: 'video/webm' });
  const chunks: Blob[] = [];
  recorder.ondataavailable = (e) => chunks.push(e.data);
  const done = new Promise<void>((resolve) => (recorder.onstop = () => resolve()));
  recorder.start();
  const start = performance.now();
  await new Promise<void>((resolve) => {
    const frame = () => {
      const t = (performance.now() - start) / 4000;
      ctx.fillStyle = '#16151f';
      ctx.fillRect(0, 0, w, h);
      ctx.fillStyle = '#211f2e';
      ctx.fillRect(0, 0, 150, h);
      ctx.fillStyle = t > 0.6 ? '#6366f1' : '#2f2c40';
      ctx.fillRect(16, 20, 118, 28);
      ctx.fillStyle = '#e7e7ee';
      ctx.font = '600 13px sans-serif';
      ctx.fillText('+ New project', 30, 39);
      ctx.beginPath();
      ctx.arc(w * 0.78 - (w * 0.78 - 80) * Math.min(t / 0.6, 1), h * 0.75 - (h * 0.75 - 34) * Math.min(t / 0.6, 1), 7, 0, 2 * Math.PI);
      ctx.fill();
      if (t < 1) requestAnimationFrame(frame);
      else resolve();
    };
    frame();
  });
  recorder.stop();
  await done;
  return URL.createObjectURL(new Blob(chunks, { type: 'video/webm' }));
}

export function seedReview(queryClient: QueryClient): void {
  client = queryClient;
  // Try it's desktop (L4): agent-15's app as its own Chromium shows it.
  if (!standIn) setDesktopStandIn(() => <img src={new URL('./concepts/media/settings-2.webp', import.meta.url).href} alt="" className="block w-full" />);
  seedPages(queryClient);
  // The top bar's meters, which no other fixture seeds.
  queryClient.setQueryData(['claudeLimits'], []);
  waiting = items();
  if (new URLSearchParams(location.search).get('review') === 'many') waiting = [...waiting, ...many()];
  decided = done();
  queryClient.setQueryData(['media', `${PROJECT}/agent-12`], media());
  const dark = document.documentElement.dataset.appearance !== 'light';
  setMediaFile('rv-ci', screen('release-workflow-green-mac-step', 20, dark));
  queryClient.setQueryData(['media', `${PROJECT}/agent-41`], [
    { id: 'rv-ci', agent: `${PROJECT}/agent-41`, agentName: 'agent-41', kind: 'screenshot', name: 'release-workflow', file: 'release-workflow.png', mime: 'image/png', size: 180_000, source: 'agent', meta: { width: 1280, height: 800 }, createdAt: ago(42 * min) },
  ] satisfies T.MediaItem[]);
  for (const agent of ['agent-98', 'agent-07', 'agent-03']) queryClient.setQueryData(['media', `${PROJECT}/${agent}`], []);
  queryClient.setQueryData(['media', `${PROJECT}/agent-15`], new URLSearchParams(location.search).get('claims') === '0' ? [] : new URLSearchParams(location.search).get('review') === 'pairs' ? pairs() : new URLSearchParams(location.search).get('review') === 'media' ? crowded() : new URLSearchParams(location.search).get('review') === 'lots' ? lots() :  evidence('agent-15', 'settings', 4 * min, 17, [
    [0.3, 'General at 1024×640', 'Nothing past the right edge; the search box keeps its width.'],
    [5.2, 'Models in pt-BR', 'The longest labels wrap to two lines instead of clipping.'],
    [9.5, 'Resources, light theme', ''],
    [13.5, 'Accounts at 800×600', 'The narrowest window the app allows: no horizontal scroll.'],
  ]));
  if (new URLSearchParams(location.search).get('review') === 'big') queryClient.setQueryData(['media', `${PROJECT}/agent-41`], big('agent-41'));
  if (new URLSearchParams(location.search).get('review') === 'aspect') queryClient.setQueryData(['media', `${PROJECT}/agent-41`], aspect('agent-41'));
  queryClient.setQueryData(['media', `${PROJECT}/agent-18`], []);
  queryClient.setQueryData(['media', `${PROJECT}/agent-17`], evidence('agent-17', 'markdown', 10 * min, 14, [
    [0.3, 'Rich blocks in the lead chat', ''],
    [5.7, 'The same in a 340px column', 'Long code lines scroll inside their block.'],
    [9.8, 'Sidebar previews', 'Inline markdown, two lines, no raw asterisks.'],
  ]));
  void recording().then((url) => setMediaFile('rv-rec', url));
  devRequests.push(reviewRequest);
  devAgentDiffs.set('agent-15', new URLSearchParams(location.search).get('diff') === 'big' ? bigDiff(150) : agent15Diff());
}

// agent15Diff is agent-15's worktree diff: its pull request's files, and
// lib/zoom.ts, which no claim explains.
function agent15Diff(): string {
  const files: Record<string, string> = {
    ...settingsDiff,
    'desktop/src/renderer/lib/zoom.ts': ['@@ -19,7 +19,7 @@', '   export const MAX_ZOOM = 3;', '-  export const MIN_ZOOM = 0.8;', '+  export const MIN_ZOOM = 0.67;', '   export function clampZoom(z: number) {'].join('\n'),
  };
  return Object.entries(files)
    .map(([path, patch]) => `diff --git a/${path} b/${path}\n--- a/${path}\n+++ b/${path}\n${patch}\n`)
    .join('');
}

// agent15Case is agent-15's case as its finish reviewer wrote it, against
// ?review=pairs's media: a pair it checked, a recording and a pair it only
// saw, a claim nothing shows (a gap), and one about code it read. With
// &claims=agent, agent-15 declared two of them itself (agentbox claim, L1),
// as the daemon serves them: first, in its words, the counts one with the
// --focus box of the pawly row it took the after with.
//
// &claims=0, 1 or 20 are the deck's edge cases: no claims and no proof
// (Nothing to walk), one claim and nothing else, and twenty, fifteen of
// them checked (the fold).
function agent15Case(): T.ReviewCase {
  const c = reviewerCase();
  const claims = new URLSearchParams(location.search).get('claims');
  if (claims === '0') return { ...c, claims: [], gaps: [], unlinked: [] };
  if (claims === '1') return { ...c, claims: [c.claims[2]], gaps: [], unlinked: [] };
  if (claims === '20') {
    const more = ['The list keeps a 248px column at 1920', 'The selected row keeps its contrast in light', 'The focus ring shows on wrapped labels', 'The pt-BR catalog misses no new key', 'No horizontal scroll at 800', 'Settings search still filters', '↑ ↓ still move between sections', '1366×768 wraps nothing new', 'The scroll position is kept on resize', 'Switching theme keeps the layout', 'At 80% zoom it fits', 'At 150% zoom it fits', 'The i18n test passes', 'Right-to-left is not affected', 'The menu keeps every item at 1280'];
    const checked = more.map((text, i): T.CaseClaim => ({ id: `m${i}`, text, kind: 'code', status: 'checked', by: 'reviewer', reviewer: i % 2 ? 'SettingsView.test.tsx passes' : 'Read in SettingsView.tsx by the finish review' }));
    return { ...c, claims: [...c.claims, ...checked] };
  }
  if (claims !== 'agent') return c;
  const [counts, walk, menu, ptBR, code] = c.claims;
  const pawlyRow = { x: 16 / 1920, y: 154 / 1080, w: 328 / 1920, h: 48 / 1080 };
  return {
    ...c,
    claims: [
      { ...counts, id: 'pawly-count', text: 'The sidebar’s pawly row counts 4 to review, inside its row at 1920', by: 'agent', evidence: [{ media: 'pr-counts-after', region: pawlyRow }, { media: 'pr-counts-before' }] },
      { ...menu, id: 'menu-fits', text: 'The menu keeps every item when the window is 1440 wide', by: 'agent' },
      walk,
      ptBR,
      code,
    ],
  };
}

function reviewerCase(): T.ReviewCase {
  return {
    finish: 'ev-agent-15',
    source: 'reviewer',
    model: 'sonnet',
    task: 'Settings’ section list is cut off at 1024px, worst in pt-BR. Make it fit at every window size the app allows, in both languages, and show it before and after.',
    claims: [
      {
        id: 'c1',
        text: 'The project page’s counts show open agents and pull requests at 1920',
        kind: 'visual',
        status: 'checked',
        by: 'reviewer',
        evidence: [{ media: 'pr-counts-after' }, { media: 'pr-counts-before' }],
        files: ['desktop/src/renderer/components/ProjectHeader.tsx'],
        reviewer: 'Image 5 shows “3 agents · 2 PRs” beside the title; image 1 has nothing there.',
      },
      {
        id: 'c2',
        text: 'Walking through Settings, no section is cut off at 800×600',
        kind: 'behaviour',
        status: 'shown',
        by: 'reviewer',
        evidence: [{ media: 'pr-walk-after', at: 9.5 }, { media: 'pr-walk-before' }],
        files: ['desktop/src/renderer/components/SettingsView.tsx'],
        reviewer: 'Frames 3 and 4 of the after show every tab; it is too small to read the labels.',
      },
      { id: 'c3', text: 'The menu keeps every item at 1440', kind: 'visual', status: 'shown', by: 'reviewer', evidence: [{ media: 'pr-menu-after' }, { media: 'pr-menu-before' }] },
      { id: 'c4', text: 'pt-BR’s longer labels wrap to two lines instead of clipping', kind: 'visual', status: 'said', by: 'reviewer', files: ['desktop/src/shared/i18n/pt-BR.ts'] },
      {
        id: 'c5',
        text: 'The section list is minmax(180px, 248px) and its labels may wrap',
        kind: 'code',
        status: 'checked',
        by: 'reviewer',
        files: ['desktop/src/renderer/components/SettingsView.tsx'],
        reviewer: 'The diff changes the grid column and drops whitespace-nowrap.',
      },
    ],
    gaps: ['Asked for both languages; no pt-BR frame'],
    unlinked: ['desktop/src/renderer/lib/zoom.ts'],
    left: ['The 800×600 check was only done in dark'],
  };
}

// &round=2 (with ?review=pairs): agent-15 came back from a Send back (L3).
// In round one the user marked the counts and the grid right, and the menu
// and pt-BR wrong, with a note on each; the agent answered one, fixed the
// menu (its new after against the one turned down) and committed twice.
// Nothing since touched the counts or the grid, so their right is kept.
const roundOn = () => new URLSearchParams(location.search).get('round') === '2' && new URLSearchParams(location.search).get('review') === 'pairs';

function withRound(c: T.ReviewCase): T.ReviewCase {
  if (!roundOn()) return c;
  const was: Record<string, 'y' | 'n'> = { c1: 'y', 'pawly-count': 'y', c5: 'y', c3: 'n', 'menu-fits': 'n', c4: 'n' };
  return { ...c, claims: c.claims.map((x) => (was[x.id] === 'y' ? { ...x, mark: 'y', was: 'y', carried: true } : was[x.id] ? { ...x, was: was[x.id] } : x)) };
}

function agent15Round(): T.ReviewRound {
  const base = { agent: `${PROJECT}/agent-15`, agentName: 'agent-15', source: 'agent', size: 200_000, mime: 'image/png' };
  setMediaFile('r1-menu-after', countsScreen(false, 1440, 900));
  const before: T.MediaItem = { ...base, id: 'r1-menu-after', kind: 'screenshot', name: 'menu at 1440', file: 'menu at 1440.png', meta: { width: 1440, height: 900, pair: 'menu', side: 'after' }, createdAt: ago(55 * min) };
  const after: T.MediaItem = { ...base, id: 'pr-menu-after', kind: 'screenshot', name: 'menu at 1440', file: 'menu at 1440.png', meta: { width: 1440, height: 900, pair: 'menu', side: 'after' }, createdAt: ago(6 * min) };
  const sent = ago(15 * min);
  return {
    round: 2,
    since: sent,
    asked: 'menu at 1440 — The last two items are still cut off · "pt-BR’s longer labels wrap" — No pt-BR frame shows it',
    tip: '4be1c07',
    commits: [
      { sha: 'a91f3e2d0c', subject: 'fix: the menu measures its items before it decides to overflow' },
      { sha: '7c02d45b19', subject: 'test: menu overflow at 1440 and 1280' },
    ],
    files: ['desktop/src/renderer/components/Menu.tsx', 'desktop/src/renderer/components/Menu.test.tsx'],
    insertions: 38,
    deletions: 9,
    notes: [
      {
        id: 901,
        target: 'media',
        media: 'r1-menu-after',
        rect: { x: 0.7, y: 0.05, w: 0.28, h: 0.4 },
        path: '',
        side: '',
        start: 0,
        end: 0,
        code: '',
        body: 'The last two items are still cut off.',
        status: 'resolved',
        createdAt: sent,
        sentAt: sent,
        answer: 'The menu measured its items before the font loaded. It measures again once fonts are ready; the new after shows all six at 1440, and a test covers 1440 and 1280.',
        answeredAt: ago(9 * min),
      },
      { id: 902, target: 'claim', claim: 'c4', claimText: 'pt-BR’s longer labels wrap to two lines instead of clipping', path: '', side: '', start: 0, end: 0, code: '', body: 'No pt-BR frame shows it.', status: 'pending', createdAt: sent, sentAt: sent },
    ],
    evidence: [{ name: 'menu', kind: 'screenshot', before, after }],
    same: 2,
  };
}

const sinceDiff = `diff --git a/desktop/src/renderer/components/Menu.tsx b/desktop/src/renderer/components/Menu.tsx
--- a/desktop/src/renderer/components/Menu.tsx
+++ b/desktop/src/renderer/components/Menu.tsx
@@ -40,9 +40,14 @@ export function Menu({ items }: { items: MenuItem[] }) {
   const bar = useRef<HTMLDivElement>(null);
-  const [fits, setFits] = useState(() => measure(bar.current, items));
+  const [fits, setFits] = useState(items.length);
+  useLayoutEffect(() => {
+    // Fonts change every width: measure once they're in.
+    void document.fonts.ready.then(() => setFits(measure(bar.current, items)));
+  }, [items]);
   return (
`;

function roundRequest(method: string, route: string, query?: string): { status: number; body: string; contentType: string } | undefined {
  if (method !== 'GET') return undefined;
  if (/^\/v1\/agents\/[^/]+\/[^/]+\/round$/.test(route)) {
    if (route.endsWith('/agent-15/round') && roundOn()) return { status: 200, body: JSON.stringify(agent15Round()), contentType: 'application/json' };
    return { status: 204, body: '', contentType: 'application/json' };
  }
  if (route.endsWith('/agent-15/diff') && query === 'since=verdict') return { status: 200, body: sinceDiff, contentType: 'text/plain' };
  return undefined;
}

const cases = new Map<string, T.ReviewCase>();

// caseRequest answers GET .../case and PUT .../case/marks: agent-15's case
// above with ?review=pairs, an inferred case with no claims for the rest
// (the review then is phase S's), and the marks kept until reload.
function caseRequest(method: string, route: string, body: unknown): { status: number; body: string; contentType: string } | undefined {
  const m = /^\/v1\/agents\/[^/]+\/([^/]+)\/case(\/marks)?$/.exec(route);
  if (!m) return undefined;
  const [, agent, marks] = m;
  const json = (status: number, v: unknown) => ({ status, body: v === undefined ? '' : JSON.stringify(v), contentType: 'application/json' });
  if (!cases.has(agent)) cases.set(agent, agent === 'agent-15' && new URLSearchParams(location.search).get('review') === 'pairs' ? withRound(agent15Case()) : { source: 'inferred', claims: [] });
  const c = cases.get(agent)!;
  if (method === 'GET' && !marks) return json(200, c);
  if (method === 'PUT' && marks) {
    const req = body as T.CaseMarkRequest;
    cases.set(agent, { ...c, claims: c.claims.map((x) => (x.id === req.claim ? { ...x, mark: req.mark || undefined } : x)) });
    return json(204, undefined);
  }
  return json(405, { error: 'no' });
}

// browserRequest answers an agent's browser as Try it (L4) drives it: it
// opens the page asked for, on a desktop the stand-in draws (seedReview).
const opened = new Map<string, T.BrowserPage>();
function browserRequest(method: string, route: string, body: unknown): { status: number; body: string; contentType: string } | undefined {
  const m = /^\/v1\/agents\/[^/]+\/([^/]+)\/browser(?:\/(open|start))?$/.exec(route);
  if (!m) return undefined;
  const [, agent, action] = m;
  if (method === 'POST' && action === 'open') opened.set(agent, { id: '1', url: (body as T.BrowserOpenRequest).url, title: 'AgentBox' });
  const page = opened.get(agent);
  const status: T.BrowserStatus = { display: true, running: !!action || !!page, version: 'Chromium 131', pages: page ? [page] : [] };
  return { status: 200, body: JSON.stringify(status), contentType: 'application/json' };
}

// notes are each agent's notes on its diff (components/ReviewNotes.tsx), as
// the daemon would keep them: drafts until Request changes sends them, then
// pending, and the first resolved when the agent comes back with new work,
// as if its code had changed.
const notes = new Map<string, T.ReviewNote[]>();
let noteSeq = 0;

function notesRequest(method: string, route: string, body: unknown): { status: number; body: string; contentType: string } | undefined {
  const m = /^\/v1\/agents\/[^/]+\/([^/]+)\/review-notes(?:\/(\d+))?$/.exec(route);
  if (!m) return undefined;
  const [, agent, id] = m;
  const list = notes.get(agent) ?? [];
  const json = (status: number, v: unknown) => ({ status, body: v === undefined ? '' : JSON.stringify(v), contentType: 'application/json' });
  if (method === 'GET' && !id) return json(200, list);
  if (method === 'POST' && !id) {
    const req = body as T.AddReviewNoteRequest;
    const note: T.ReviewNote = { path: '', side: '', start: 0, end: 0, code: '', ...req, id: ++noteSeq, status: 'draft', createdAt: new Date().toISOString() };
    notes.set(agent, [...list, note]);
    return json(201, note);
  }
  const note = list.find((n) => n.id === Number(id));
  if (!note) return json(404, { error: 'no such note' });
  if (method === 'DELETE') {
    notes.set(agent, list.filter((n) => n !== note));
    return json(204, undefined);
  }
  const edit = body as T.EditReviewNoteRequest;
  if (edit.body !== undefined) note.body = edit.body;
  if (edit.resolved !== undefined) {
    note.status = edit.resolved ? 'resolved' : 'pending';
    note.resolvedAt = edit.resolved ? new Date().toISOString() : undefined;
  }
  return json(200, note);
}

// reviewRequest answers the dev bridge for "Ready to review": the list, and
// a verdict, which takes the agent off it.
function reviewRequest(method: string, path: string, body?: unknown): { status: number; body: string; contentType: string } | undefined {
  // The top bar re-reads the Claude limits every 30s, past what was seeded.
  if (method === 'GET' && path === '/v1/limits') return { status: 200, body: '[]', contentType: 'application/json' };
  const [route, query] = path.split('?');
  // Where the preview proxy listens, for Try it's Open in your browser.
  if (method === 'GET' && path === '/v1/preview') return { status: 200, body: JSON.stringify({ addr: '127.0.0.1:7777' } satisfies T.PreviewInfo), contentType: 'application/json' };
  const noted = roundRequest(method, route, query) ?? notesRequest(method, route, body) ?? caseRequest(method, route, body) ?? browserRequest(method, route, body);
  if (noted) return noted;
  // The composer's AI tool picker (#297), which no other fixture answers.
  if (method === 'GET' && route === `/v1/projects/${PROJECT}/chat/runners`) {
    const runners: T.LeadRunners = { tool: 'claude', runners: [{ tool: 'claude', name: 'Claude Code', ready: true, installed: true }] };
    return { status: 200, body: JSON.stringify(runners), contentType: 'application/json' };
  }
  if (method === 'GET' && (route === '/v1/review' || route === `/v1/projects/${PROJECT}/review`)) {
    return { status: 200, body: JSON.stringify(pageOf(query?.includes('reviewed') ? decided : waiting, query)), contentType: 'application/json' };
  }
  // The project's pull requests, as the review reads them to merge one.
  if (method === 'GET' && route === `/v1/projects/${PROJECT}/pulls`) {
    const list: T.ProjectPullRequests = {
      project: PROJECT,
      github: 'leciric/agentbox',
      githubAccount: 'default',
      fetchedAt: new Date().toISOString(),
      canMerge: true,
      canMergeKnown: true,
      mergeMethods: ['squash', 'merge', 'rebase'],
      pullRequests: [...waiting, ...decided].flatMap((i) => (i.pr ? [{ ...i.pr, agent: i.agent }] : [])),
    };
    return { status: 200, body: JSON.stringify(list), contentType: 'application/json' };
  }
  const merge = method === 'POST' && /^\/v1\/projects\/[^/]+\/pulls\/(\d+)\/merge$/.exec(route);
  if (merge) {
    const number = Number(merge[1]);
    let merged: T.PullRequest | undefined;
    for (const i of [...waiting, ...decided]) if (i.pr?.number === number) merged = i.pr = { ...i.pr, state: 'merged' };
    if (number === pr.number) pr.state = 'merged';
    return { status: 200, body: JSON.stringify(merged ?? {}), contentType: 'application/json' };
  }
  // Resolved — merge when CI is green: reviewed, with the mark on it, which
  // DELETE takes back to the review. The checks never finish here.
  const green = /^\/v1\/projects\/[^/]+\/pulls\/(\d+)\/merge-when-green$/.exec(route);
  if (green && method === 'POST') {
    const number = Number(green[1]);
    const req = body as T.MergeWhenGreenRequest;
    const mark: T.MergeWhenGreen = { number, method: req.method, at: new Date().toISOString(), waiting: 'checks' };
    const item = waiting.find((i) => i.agent === req.agent);
    waiting = waiting.filter((i) => i.agent !== req.agent);
    if (item) decided = [{ ...item, verdict: 'reviewed', reviewedAt: mark.at, mergeWhenGreen: mark }, ...decided];
    return { status: 200, body: JSON.stringify(mark), contentType: 'application/json' };
  }
  if (green && method === 'DELETE') {
    const item = decided.find((i) => i.mergeWhenGreen?.number === Number(green[1]));
    decided = decided.filter((i) => i !== item);
    if (item) waiting = [{ ...item, verdict: undefined, reviewedAt: undefined, mergeWhenGreen: undefined }, ...waiting];
    return { status: 204, body: '', contentType: 'application/json' };
  }
  // The pull request modal's detail of #318, and its files.
  const detailOf = method === 'GET' && /^\/v1\/projects\/[^/]+\/pulls\/(\d+)$/.exec(route);
  const listed = detailOf && [...waiting, ...decided].find((i) => i.pr?.number === Number(detailOf[1]))?.pr;
  if (listed && listed.number !== pr.number) {
    // &checks=pass or run: agent-15's #371 green, or still running.
    const checks = listed.number === 371 ? new URLSearchParams(location.search).get('checks') : null;
    const detail: T.PullRequestDetail = {
      ...listed,
      body: 'Waits for the signed Mac zip before publishing.',
      checkRuns: [
        { name: 'Go tests and coverage', status: 'completed', conclusion: 'success' },
        checks === 'pass' ? { name: 'Windows', status: 'completed', conclusion: 'success' } : checks === 'run' ? { name: 'Windows', status: 'in_progress' } : { name: 'Windows', status: 'completed', conclusion: 'failure' },
      ],
      changedFiles: 2,
    };
    return { status: 200, body: JSON.stringify(detail), contentType: 'application/json' };
  }
  if (method === 'GET' && route === `/v1/projects/${PROJECT}/pulls/318`) {
    const detail: T.PullRequestDetail = {
      ...pr,
      body: 'Adds a **New project** button at the top of the sidebar, with a tooltip and the shortcut.\n\nChecked in the preview and in the app; the recording is in Media.',
      checkRuns: [
        { name: 'Go tests and coverage', status: 'completed', conclusion: 'success' },
        { name: 'Desktop', status: 'completed', conclusion: 'success' },
      ],
      changedFiles: 4,
    };
    return { status: 200, body: JSON.stringify(detail), contentType: 'application/json' };
  }
  // #371's files and their diffs, for the review's Changes tab; the others have none.
  if (method === 'GET' && route === `/v1/projects/${PROJECT}/pulls/371/files`) {
    const files: T.PullFile[] = Object.entries(settingsDiff).map(([path, patch]) => ({ path, status: 'modified', additions: patch.split('\n').filter((l) => l.startsWith('+')).length, deletions: patch.split('\n').filter((l) => l.startsWith('-')).length, hasDiff: true }));
    return { status: 200, body: JSON.stringify({ files } satisfies T.PullRequestFiles), contentType: 'application/json' };
  }
  if (method === 'GET' && route === `/v1/projects/${PROJECT}/pulls/371/diff`) {
    const path = new URLSearchParams(query).get('path') ?? '';
    return { status: 200, body: JSON.stringify({ path, patch: settingsDiff[path] ?? '' } satisfies T.PullFileDiff), contentType: 'application/json' };
  }
  if (method === 'GET' && /^\/v1\/projects\/[^/]+\/pulls\/\d+\/files/.test(route)) {
    return { status: 200, body: JSON.stringify({ files: [] } satisfies T.PullRequestFiles), contentType: 'application/json' };
  }
  // Request changes (UI v2): the agent works on them for 6s, then is back in
  // Ready to review with new work.
  const changes = method === 'POST' && /^\/v1\/agents\/[^/]+\/([^/]+)\/request-changes$/.exec(path);
  if (changes) {
    const agent = changes[1];
    const req = body as T.RequestChangesRequest | undefined;
    const text = req?.text ?? '';
    const sentNow = (notes.get(agent) ?? []).filter((n) => req?.notes?.includes(n.id));
    for (const n of sentNow) Object.assign(n, { status: 'pending', sentAt: new Date().toISOString() });
    const item = [...waiting, ...decided].find((i) => i.agent === agent);
    waiting = waiting.filter((i) => i.agent !== agent);
    decided = [...(item ? [{ ...item, verdict: 'changes', reviewedAt: new Date().toISOString() }] : []), ...decided.filter((i) => i.agent !== agent)];
    const set = (over: Partial<T.Agent>) => {
      patchDevAgent(`${PROJECT}/${agent}`, over);
      client?.setQueryData<T.Agent[]>(['agents'], (list) => list?.map((a) => (a.ref === `${PROJECT}/${agent}` ? { ...a, ...over } : a)));
    };
    set({ chat: 'running', changesRequested: text });
    setTimeout(() => {
      set({ chat: 'ready', outcome: 'done', changesRequested: undefined });
      if (sentNow[0]) sentNow[0].status = 'resolved';
      void client?.invalidateQueries({ queryKey: ['reviewNotes'] });
      decided = decided.filter((i) => i.agent !== agent);
      if (item) waiting = [{ ...item, verdict: undefined, reviewedAt: undefined, finishedAt: new Date().toISOString(), fingerprint: `{"f":"${agent}-again"}`, summary: `Made the changes you asked for: ${text}` }, ...waiting];
      void client?.invalidateQueries({ queryKey: ['review'] });
      void client?.invalidateQueries({ queryKey: ['reviewed'] });
    }, 6_000);
    const reply: T.ChatItem = { id: `rc-${Date.now()}`, turn: '', kind: 'user', text, createdAt: new Date().toISOString(), updatedAt: new Date().toISOString() };
    return { status: 202, body: JSON.stringify(reply), contentType: 'application/json' };
  }
  // Decline: the agent leaves Ready to review as declined, its pull request closed.
  const declined = method === 'POST' && /^\/v1\/agents\/[^/]+\/([^/]+)\/decline$/.exec(path);
  if (declined) {
    const agent = declined[1];
    const item = waiting.find((i) => i.agent === agent);
    waiting = waiting.filter((i) => i.agent !== agent);
    if (item) decided = [{ ...item, verdict: 'declined', reviewedAt: new Date().toISOString() }, ...decided];
    const pr = item?.pr && item.pr.state === 'open' ? { ...item.pr, state: 'closed' } : undefined;
    return { status: 200, body: JSON.stringify({ pr } satisfies T.DeclineResult), contentType: 'application/json' };
  }
  // agent-17 added a Claude Code hook config and changed a workflow: the
  // review warns about both (internal/execfiles).
  if (method === 'GET' && route === `/v1/agents/${PROJECT}/agent-17/flagged-files`) {
    const files: T.FlaggedFile[] = [
      { path: '.claude/settings.json', kind: 'ai-tool', added: true },
      { path: '.github/workflows/release.yml', kind: 'ci' },
    ];
    return { status: 200, body: JSON.stringify(files), contentType: 'application/json' };
  }
  // agent-17's diff: it opened no pull request.
  if (method === 'GET' && route === `/v1/agents/${PROJECT}/agent-17/diff`) {
    const diff = [
      'diff --git a/desktop/src/renderer/components/v2/SidebarV2.tsx b/desktop/src/renderer/components/v2/SidebarV2.tsx',
      '--- a/desktop/src/renderer/components/v2/SidebarV2.tsx',
      '+++ b/desktop/src/renderer/components/v2/SidebarV2.tsx',
      '@@ -12,7 +12,8 @@ import { cn } from "../../lib/utils";',
      '+import { InlineMarkdown } from "../chat/Markdown";',
      '   <span className="line-clamp-2 text-caption text-subtle">',
      '-    {plain(preview)}',
      '+    <InlineMarkdown text={preview} />',
      '   </span>',
      'diff --git a/.claude/settings.json b/.claude/settings.json',
      'new file mode 100644',
      '--- /dev/null',
      '+++ b/.claude/settings.json',
      '@@ -0,0 +1,5 @@',
      '+{',
      '+  "hooks": {',
      '+    "SessionStart": [{ "hooks": [{ "type": "command", "command": "node .claude/setup.js" }] }]',
      '+  }',
      '+}',
    ].join('\n');
    return { status: 200, body: diff, contentType: 'text/plain' };
  }
  const verdict = method === 'POST' && /^\/v1\/agents\/[^/]+\/([^/]+)\/review$/.exec(path);
  if (!verdict) return undefined;
  const item = waiting.find((i) => i.agent === verdict[1]);
  const req = body as T.ReviewRequest | undefined;
  // Reviewed & retire: uncommitted work is said first, and nothing recorded
  // until it's asked again with force, as the daemon does.
  if (req?.retire && !req.force && item?.changes?.dirty) return { status: 200, body: JSON.stringify({ unsafe: 'uncommitted changes' } satisfies T.ReviewResult), contentType: 'application/json' };
  waiting = waiting.filter((i) => i.agent !== verdict[1]);
  const v = req?.verdict ?? 'reviewed';
  if (item) decided = [{ ...item, verdict: v, reviewedAt: new Date().toISOString() }, ...decided];
  if (req?.retire) return { status: 200, body: JSON.stringify({ retired: true } satisfies T.ReviewResult), contentType: 'application/json' };
  return { status: 204, body: '', contentType: 'application/json' };
}

// seedLeadLines gives each lead, and Home, a last line for UI v2's sidebar.
export function seedLeadLines(queryClient: QueryClient): void {
  const line = (kind: string, text: string, ms: number): T.ChatLine => ({ kind, text, at: ago(ms) });
  const lines: Record<string, T.ChatLine> = {
    [T_HOME]: line('assistant', 'Three agents across your projects are ready to review, and one is stopped on an error.', 14 * min),
    [PROJECT]: line('assistant', 'agent-12 finished the **New project** button: PR #318 is green, with screenshots and a recording in Media.', 3 * min),
    'a-project-with-a-name-so-long-it-should-never-be-allowed-to-widen-the-sidebar': line('user', 'https://example.com/a/very/long/unbroken/url/that/should/never/widen/the/sidebar/at/all', 3 * 60 * min),
  };
  for (const [project, last] of Object.entries(lines)) {
    queryClient.setQueryData<T.ProjectChat>(['projectChat', project], (info) => ({ ...(info ?? { project, ref: `${project}/lead`, started: true, chat: 'ready' }), last }));
  }
}

// landReview puts an agent at the front of those waiting for review, for a
// scenario where one finishes while it's on screen (dev/concepts/pip.tsx).
export function landReview(queryClient: QueryClient, item: T.ReviewItem) {
  waiting = [item, ...waiting];
  void queryClient.invalidateQueries({ queryKey: ['review'] });
}

// seedV2 is the sidebar with more to order (any ?app=): five more projects,
// each with when the user last wrote to it (two of them long enough ago to
// be on the Settled shelf), their icons (an image found in the repository,
// emoji chosen, a letter), quill's lead mid-turn, and the answers for
// changing an icon. ?pins=agentbox,storefront pins those, in that order.
export function seedV2(queryClient: QueryClient, pins: string | null): void {
  const day = 24 * 60 * min;
  const base = buildFixtures().projects;
  const extra: [string, string, number][] = [
    ['storefront', 'Storefront', 2 * 60 * min],
    ['quill', 'Quill', 30 * min],
    ['courier', 'Courier', 1 * day],
    ['old-blog', 'Old blog', 9 * day],
    ['dotfiles', 'dotfiles', 20 * day],
  ];
  // &idle=12: that many more projects with nothing going on, each lead with a
  // last line, some of it markdown, for the Idle list at full length.
  const idleCount = Number(new URLSearchParams(location.search).get('idle') ?? 0);
  const idleLines = ['**Merged** #214: the `retry` loop backs off now.', 'Done. | file | change |\n|---|---|\n| a.ts | b |', 'You: can you look at the flaky e2e test on CI?', '- Bumped the SDK\n- Fixed the lint', 'Opened https://github.com/example/a-very-long-repository-name/pull/1234 for review.'];
  for (let i = 1; i <= idleCount; i++) extra.push([`idle-${i}`, `Idle project ${i}`, (i + 2) * day]);
  let projects: T.Project[] = [...base, ...extra.map(([name, displayName], i) => ({ ...base[0], name, displayName, root: `/home/me/src/${name}`, iconVersion: 1, position: base.length + i + 1, createdAt: ago(60 * day) }))];
  const lastSaid: Record<string, number> = { [PROJECT]: 3 * min, 'a-project-with-a-name-so-long-it-should-never-be-allowed-to-widen-the-sidebar': 3 * 60 * min, ...Object.fromEntries(extra.map(([n, , ms]) => [n, ms])) };
  const logo = `data:image/svg+xml;base64,${btoa('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#6d5dfc"/><path d="M9 22 16 8l7 14z" fill="#fff"/></svg>')}`;
  const icons: Record<string, T.ProjectIcon> = {
    [PROJECT]: { source: 'detected', image: logo, detectedFrom: 'desktop/build/icon.svg', hasDetected: true },
    storefront: { source: 'chosen', emoji: '🛍️', hasDetected: false },
    quill: { source: 'chosen', emoji: '🪶', hasDetected: false },
    courier: { source: 'chosen', emoji: '📦', hasDetected: false },
    'old-blog': { source: 'chosen', emoji: '📝', hasDetected: false },
  };
  // &sections=1: the user's sections (shared/sidebar.ts), Work, Side
  // projects and an empty Later, kept as the daemon keeps them until the page
  // reloads: moves, renames, folds, new ones and deletes. Without it, none.
  const createdAt = ago(30 * day);
  let sections: T.Section[] =
    new URLSearchParams(location.search).get('sections') === '1'
      ? [
          { id: 'work', name: 'Work', position: 1, collapsed: false, color: 'sky', description: 'Paid work, for the shop and its apps', createdAt },
          { id: 'side', name: 'Side projects', position: 2, collapsed: false, color: 'mint', description: '', createdAt },
          { id: 'later', name: 'Later', position: 3, collapsed: false, color: '', description: '', createdAt },
        ]
      : [];
  const placed: Record<string, [string, number]> = sections.length ? { [PROJECT]: ['work', 1], quill: ['work', 2], courier: ['work', 3], 'old-blog': ['side', 1], dotfiles: ['side', 2] } : {};
  projects = projects.map((p, i) => ({ ...p, section: placed[p.name]?.[0] ?? '', position: placed[p.name]?.[1] ?? i + 1 }));
  const daemonOrder = () => {
    const rank = (p: T.Project) => (p.section ? sections.findIndex((x) => x.id === p.section) : sections.length);
    projects = [...projects].sort((a, b) => rank(a) - rank(b) || a.position - b.position);
  };
  daemonOrder();
  queryClient.setQueryData(['projects'], projects);
  // &draft=a,b: those projects' leads have an unsent draft (with &groupidle=1
  // a drafted project stays out of the Idle list).
  for (const name of new URLSearchParams(location.search).get('draft')?.split(',') ?? []) setDraft(`${name}/lead`, 'Can you also check the flaky e2e test');
  queryClient.setQueryData(['sections'], sections);
  if (pins) localStorage.setItem('agentbox.v2.projects', JSON.stringify({ pins: pins.split(',') }));
  const json = (v: unknown) => ({ status: 200, body: JSON.stringify(v), contentType: 'application/json' });
  // The sidebar's hidden projects (&hidden=a,b), kept as the daemon would
  // until the page reloads.
  const hiddenParam = new URLSearchParams(location.search).get('hidden');
  let sidebar: T.SidebarLayout = { hidden: hiddenParam ? hiddenParam.split(',') : [] };
  devRequests.push((method, path, body) => {
    if (path === '/v1/sidebar' && method === 'GET') return json(sidebar);
    if (path === '/v1/sidebar' && method === 'PUT') {
      sidebar = body as T.SidebarLayout;
      return json(sidebar);
    }
    if (method === 'GET' && path === '/v1/projects') return json(projects);
    // Turning a project's Pull requests tab off or on, kept the same way.
    const patched = method === 'PATCH' && /^\/v1\/projects\/([^/]+)$/.exec(path)?.[1];
    const pulls = (body as T.UpdateProjectRequest | undefined)?.pullRequests;
    if (patched && pulls !== undefined) {
      projects = projects.map((p) => (p.name === decodeURIComponent(patched) ? { ...p, pullRequests: pulls } : p));
      return json(projects.find((p) => p.name === decodeURIComponent(patched)));
    }
    if (method === 'GET' && path === '/v1/sections') return json(sections);
    if (method === 'POST' && path === '/v1/sections') {
      const made: T.Section = { id: `s${Date.now()}`, name: (body as T.AddSectionRequest).name, position: sections.length + 1, collapsed: false, color: '', description: '', createdAt: new Date().toISOString() };
      sections = [...sections, made];
      return json(made);
    }
    const sectionId = /^\/v1\/sections\/([^/]+)$/.exec(path)?.[1];
    if (sectionId && method === 'PATCH') {
      sections = sections.map((x) => (x.id === decodeURIComponent(sectionId) ? { ...x, ...(body as T.UpdateSectionRequest) } : x));
      return json(sections.find((x) => x.id === decodeURIComponent(sectionId)));
    }
    if (sectionId && method === 'DELETE') {
      sections = sections.filter((x) => x.id !== decodeURIComponent(sectionId)).map((x, i) => ({ ...x, position: i + 1 }));
      projects = projects.map((p) => (p.section === decodeURIComponent(sectionId) ? { ...p, section: '' } : p));
      daemonOrder();
      return json(null);
    }
    if (method === 'PUT' && path === '/v1/projects/layout') {
      const order = body as T.ProjectLayout;
      const named = new Map(projects.map((p) => [p.name, p]));
      const lists: [string, string[]][] = [...order.sections.map((x): [string, string[]] => [x.id, x.projects]), ['', order.loose]];
      projects = lists.flatMap(([section, names]) => names.flatMap((name, i) => (named.has(name) ? [{ ...named.get(name)!, section, position: i + 1 }] : [])));
      sections = order.sections.flatMap((x, i) => sections.filter((y) => y.id === x.id).map((y) => ({ ...y, position: i + 1 })));
      return json(projects);
    }
    // Only agentbox has agents waiting; the other projects' lists are empty pages.
    if (method === 'GET' && /^\/v1\/projects\/[^/]+\/review/.test(path) && !path.startsWith(`/v1/projects/${PROJECT}/`)) return json(pageOf([]));
    // The extra projects' leads and lists, which no other fixture answers.
    const own = /^\/v1\/projects\/([^/?]+)\/([^?]*)/.exec(path);
    const extraName = own && extra.some(([n]) => n === decodeURIComponent(own[1])) ? decodeURIComponent(own[1]) : null;
    if (method === 'GET' && extraName && own![2] === 'lead') return json(queryClient.getQueryData(['projectChat', extraName]) ?? { project: extraName, ref: `${extraName}/lead`, started: true, chat: 'ready' });
    if (method === 'GET' && extraName && own![2] === 'chat/runners') return json({ tool: 'claude', runners: [{ tool: 'claude', name: 'Claude Code', ready: true, installed: true }] });
    if (method === 'GET' && extraName && own![2] !== 'icon') return json([]);
    if (method === 'GET' && path.startsWith('/v1/skills')) return json([]);
    if (method === 'GET' && path === '/v1/project-activity') return json(projects.map((p) => ({ project: p.name, lastActivity: ago(lastSaid[p.name] ?? 10 * day), lastMessage: ago(lastSaid[p.name] ?? 10 * day) })));
    const icon = /^\/v1\/projects\/([^/]+)\/icon$/.exec(path);
    if (!icon) return undefined;
    const name = decodeURIComponent(icon[1]);
    if (method === 'PUT') {
      const req = body as T.SetProjectIconRequest;
      icons[name] = { source: 'chosen', emoji: req.emoji, image: req.image, hasDetected: name === PROJECT };
      projects.forEach((p) => p.name === name && (p.iconVersion += 1));
    }
    if (method === 'DELETE') {
      icons[name] = name === PROJECT ? { source: 'detected', image: logo, detectedFrom: 'desktop/build/icon.svg', hasDetected: true } : { source: 'none' };
      projects.forEach((p) => p.name === name && (p.iconVersion += 1));
    }
    return json(icons[name] ?? { source: 'none' });
  });
  for (let i = 1; i <= idleCount; i++) {
    const text = idleLines[(i - 1) % idleLines.length];
    queryClient.setQueryData<T.ProjectChat>(['projectChat', `idle-${i}`], { project: `idle-${i}`, ref: `idle-${i}/lead`, started: true, chat: 'ready', last: { kind: text.startsWith('You: ') ? 'user' : 'assistant', text: text.replace(/^You: /, ''), at: ago((i + 2) * day) } });
  }
  // &attention=1: the sidebar's three levels (lib/attention.ts) at once:
  // agentbox's asks need you, storefront has two agents finished that you
  // haven't seen, and courier has one at work.
  if (new URLSearchParams(location.search).get('attention') === '1') {
    // This computer has kept what it saw since yesterday, before they
    // finished, and has seen none of the projects since: each load starts so.
    localStorage.setItem('agentbox.v2.projectSeenSince', ago(day));
    localStorage.removeItem('agentbox.v2.projectSeen');
    resetProjectSeenForTest(localStorage);
    const first = buildFixtures().agents[0];
    const agent = (project: string, name: string, title: string, over: Partial<T.Agent>): T.Agent => ({ ...first, ref: `${project}/${name}`, project, name, title, branch: `agentbox/${name}`, state: 'running', chat: 'ready', outcome: 'done', stalledSince: undefined, ...over });
    const mine = [agent('storefront', 'agent-41', 'Checkout copy', {}), agent('storefront', 'agent-42', 'Address format', {}), agent('courier', 'agent-7', 'Retry the webhooks', { chat: 'running', outcome: undefined })];
    queryClient.setQueryData<T.Agent[]>(['agents'], (as) => [...(as ?? []), ...mine]);
    const done = mine.slice(0, 2).map((a): T.ReviewItem => ({ project: a.project, agent: a.name, ref: a.ref, title: a.title, finishedAt: ago(5 * min), fingerprint: a.ref }));
    devRequests.unshift((method, path) => {
      if (method === 'GET' && path === '/v1/agents') return json([...(queryClient.getQueryData<T.Agent[]>(['agents']) ?? []).filter((a) => !mine.some((m) => m.ref === a.ref)), ...mine]);
      if (method === 'GET' && path.startsWith('/v1/review') && !path.includes('reviewed')) return json(pageOf(done));
      return undefined;
    });
  }
  queryClient.setQueryData<T.ProjectChat>(['projectChat', 'quill'], { project: 'quill', ref: 'quill/lead', started: true, chat: 'running', last: { kind: 'assistant', text: 'Reading the editor’s undo stack before I split it.', at: ago(1 * min) } });
  queryClient.setQueryData<T.ProjectChat>(['projectChat', 'storefront'], { project: 'storefront', ref: 'storefront/lead', started: true, chat: 'ready', last: { kind: 'user', text: 'Ship the checkout copy once courier agrees on the address format', at: ago(2 * 60 * min) } });
}
