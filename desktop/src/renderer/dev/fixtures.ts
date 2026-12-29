// Fixture data for src/renderer/dev/preview.tsx: a project's worth of agents,
// events and questions, deliberately carrying the content that breaks narrow
// fixed-width columns — a long absolute path, an unbroken URL, a long branch
// name, a stack trace, a code block, an unbroken error string, a compressed
// JSON payload. Kept separate from preview.tsx so a future scenario (a new
// component, a new kind of wide content) can reuse it without copying it.
import { fixtureGraph } from './graph.ts';
import type { QueryClient } from '@tanstack/react-query';
import type { HostSetupStatus, VMMigration, VMPower, VMPowerAction, VMPowerState } from '../../preload';
import * as T from '../../shared/api';
import type { FreeRun } from '../components/ResourceControls';
import { renderPolicy } from '../../shared/renderPolicy.ts';
import { freeTargets } from '../lib/freeResources';
import { injectHead } from '../lib/rich';
import { inScope, type MediaScope } from '../lib/mediaPages';
import { pagePageUrl, pageRequest, pageThumbUrl } from './pages';
import { pastRequest } from './pastAgents';
import { recapRequest } from './recap';
import { SESSION_COLORS, sessionsSettled, sortTabs } from '../lib/sessions';
import { withGroup } from '../../shared/tabGroups';
import { devEnvironments, devHubs, devServerInfo, devTarget, serverPlaced, serverRequest } from './server';

export const PROJECT = 'agentbox';

// fixtureVMGPU is Settings' vmGPU for ?gpu=.
function fixtureVMGPU(gpu: string | null): T.VMGPU {
  const krunkit = "the VM's kernel has no GPU driver yet: turning GPU for agents on installs one";
  switch (gpu) {
    case 'none':
      return { kind: '', node: '', setup: '', reason: "WSL gives AgentBox's distro no GPU (no /dev/dxg): it needs Windows 10 21H2 or later, a current WSL (wsl --update) and a GPU driver with WSL support" };
    case 'vm':
      // What a Linux (Cloud Hypervisor) VM said before it could have the GPU.
      return { kind: '', node: '', setup: '', reason: "AgentBox's VM has no GPU to give agents" };
    case 'vz':
      // A Mac's VM made without krunkit (hostvm's gpuReason).
      return { kind: '', node: '', setup: '', reason: "AgentBox's VM runs on Apple's Virtualization framework (vz), which gives it no 3D. A VM made with krunkit has a GPU: install krunkit (brew tap slp/krun && brew trust slp/krun && brew install krunkit), then agentbox vm delete --yes (it removes the agents' machines) and agentbox vm init" };
    case 'host':
      return { kind: 'host', node: '/dev/dri/renderD129', setup: '', reason: '' };
    case 'old':
      // An old VM: the host's GPU, with no node known until it restarts.
      return { kind: 'host', node: '', setup: '', reason: 'started by an older AgentBox' };
    case 'hostrestart':
      return { kind: 'host', node: '/dev/dri/renderD129', setup: '', reason: 'the VM gets this GPU when it next starts: restart AgentBox\'s VM for agents to get it (agentbox vm stop, then agentbox vm start; agents stop with it).' };
    case 'nvidia':
      return { kind: '', node: '', setup: '', reason: "NVIDIA's proprietary driver can't share its memory with the VM (no dma-buf export in its Vulkan driver), which the VM's GPU needs: Venus and virgl run on AMD and Intel GPUs, and on NVIDIA's with nouveau" };
    case 'krunkit':
      return { kind: '', node: '', setup: 'available', reason: krunkit };
    case 'running':
    case 'restart':
      return { kind: '', node: '', setup: gpu, reason: krunkit };
    case 'failed':
      return { kind: '', node: '', setup: 'failed', reason: "GPU: Debian's generic kernel (6.12.48+deb13-arm64) didn't boot, so the VM went back to its cloud kernel" };
    case 'updating':
      // A krunkit VM with a driver, building a newer one.
      return { kind: 'render', node: '/dev/dri/renderD128', setup: 'running', reason: '' };
    case 'updatefailed':
      // A krunkit VM with a driver whose newer build failed.
      return { kind: 'render', node: '/dev/dri/renderD128', setup: 'failed', reason: '2. curl:arm64=8.21.0-2~bpo13+1 Depends libcurl4t64 (= 8.21.0-2~bpo13+1)' };
  }
  return { kind: 'dxg', node: '/dev/dxg', setup: '', reason: '' };
}

export const WIDE = {
  longPath: '/home/user/.local/share/agentbox/worktrees/agentbox/agent-96/desktop/src/renderer/components/chat/Markdown.tsx',
  longUrl: 'https://github.com/leciric/agentbox/pull/78/files#diff-1a2b3c4d5e6f7890abcdef1234567890abcdef1234567890abcdef1234567890',
  branchName: 'agentbox/agent-104-fix-the-context-budget-warning-that-never-clears-after-consolidation-runs',
  stackTrace: `TypeError: Cannot read properties of undefined (reading 'ref')
    at AgentRow (/home/user/.local/share/agentbox/worktrees/agentbox/agent-96/desktop/src/renderer/components/AgentRail.tsx:214:19)
    at renderWithHooks (react-dom-client.development.js:4204:20)
    at updateFunctionComponent (react-dom-client.development.js:6639:19)`,
  longErrorString:
    'ECONNREFUSED_1234567890abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0987654321_connect_to_daemon_socket_failed_no_such_file_or_directory_agentbox_daemon_sock',
  jsonBlob:
    '{"ref":"agentbox/agent-96","project":"agentbox","state":"running","limits":{"cpu":"2","allowance":"400%","memory":"4Gi"},"branch":"agentbox/agent-96-fix-the-agent-rail-overflowing-on-wide-text"}',
  longLogin: 'a-github-login-long-enough-to-be-a-problem-for-a-narrow-pull-request-row',
};

const codeSummary = `Found the cause: \`overflow-y-auto\` with no \`overflow-x\` handling.

Here is the fix:

\`\`\`tsx
function VeryLongFunctionNameThatDescribesExactlyWhatItDoesInGreatDetail(argumentWithALongNameToo: SomeVeryLongGenericTypeParameterName<AnotherType>): void {
  return doTheThing(argumentWithALongNameToo);
}
\`\`\`

And the path: ${WIDE.longPath}

And a URL: ${WIDE.longUrl}

\`${WIDE.longErrorString}\`
`;

const agent12Task = `In desktop/src/renderer/components/Sidebar.tsx, add a "+" button in the Projects header that calls onAddProject (the same action as the "Add your first project" button), next to "New section". Take before and after screenshots, commit on agentbox/agent-12, push it and open a pull request against main.`;

const agent12Done = `The code change is done: a Plus "New project" button in the Sidebar's Projects header calls onAddProject, next to "New section", whose icon is now FolderTree so the two don't both read as "add". Checked with \`npx tsc --noEmit\` and the preview harness, before and after screenshots in /tmp/pr-shots/.

Pushing failed: origin is git@github.com:leciric/agentbox-hub.git, SSH host key verification fails for github.com from this machine, and the GH_TOKEN here (leciric-work) can't see the repository over HTTPS ("Repository not found"), so there's no branch on GitHub and no pull request yet.`;

const agent12Stuck = `I don't have a request_credential tool: the memory server here lists search_memory and report only, so I can't ask for a GitHub account the way the brief says. The branch is committed and unchanged; it still needs a push from an account that can reach leciric/agentbox-hub, and the pull request after it.`;

function agent(overrides: Partial<T.Agent> & { ref: string }): T.Agent {
  return {
    project: PROJECT,
    name: overrides.ref.split('/')[1],
    title: '',
    instance: '',
    ai: 'claude',
    autonomous: true,
    branch: WIDE.branchName,
    baseRef: 'main',
    baseCommit: 'abc123',
    worktree: WIDE.longPath,
    source: 'main',
    claudeAccount: '',
    githubAccount: '',
    codexAccount: '',
    openCodeAccounts: {},
    cursorAccount: '',
    geminiAccount: '',
    copilotAccount: '',
    interface: 'claude',
    state: 'running',
    ip: '',
    createdAt: new Date().toISOString(),
    ...overrides,
  };
}

// richChat is a project chat whose answer draws each kind of rich block
// (lib/rich.ts): a sequence diagram and a pie chart from mermaid, an SVG,
// a page run in its frame, and a plain ```html block that stays code; then a
// chart drawn in the theme's properties, and a page that reaches for the
// network it doesn't have.
// audioChat is a message sent with audio files (and one that isn't), for the
// card that plays them in place (?chat=audio).
export function audioChat(): T.ChatThread {
  const at = new Date().toISOString();
  const files: T.ChatFile[] = [
    { id: '0000000000000001', name: 'standup-recording-with-a-very-long-name-2026-11-27.mp3', mimeType: 'audio/mpeg', size: 4_300_000 },
    { id: '0000000000000002', name: 'voice-note.m4a', mimeType: 'audio/mp4', size: 182_000 },
    { id: '0000000000000003', name: 'notes.pdf', mimeType: 'application/pdf', size: 52_000 },
  ];
  return {
    agent: `${PROJECT}/lead`,
    seq: 1,
    session: { state: 'idle', tool: 'claude', options: [], commands: [] },
    items: [{ id: 'a1', turn: 'a1', kind: 'user', text: 'Transcribe these.', files, createdAt: at, updatedAt: at }],
  };
}

// toneUrl is a two-second WAV tone as a data URL: audio the preview can play.
export function toneUrl(): string {
  const rate = 8000;
  const n = rate * 2;
  const buf = new Uint8Array(44 + n);
  const v = new DataView(buf.buffer);
  const str = (o: number, x: string) => [...x].forEach((c, i) => v.setUint8(o + i, c.charCodeAt(0)));
  str(0, 'RIFF'); v.setUint32(4, 36 + n, true); str(8, 'WAVEfmt '); v.setUint32(16, 16, true); v.setUint16(20, 1, true);
  v.setUint16(22, 1, true); v.setUint32(24, rate, true); v.setUint32(28, rate, true); v.setUint16(32, 1, true); v.setUint16(34, 8, true);
  str(36, 'data'); v.setUint32(40, n, true);
  for (let i = 0; i < n; i++) buf[44 + i] = 128 + Math.round(40 * Math.sin((i / rate) * 2 * Math.PI * 440));
  let bin = '';
  for (const b of buf) bin += String.fromCharCode(b);
  return `data:audio/wav;base64,${btoa(bin)}`;
}

export function richChat(): T.ChatThread {
  const at = (ago: number) => new Date(Date.now() - ago).toISOString();
  const fence = '```';
  const text = [
    'A chat item goes from the AI tool to this timeline like this:',
    '',
    `${fence}mermaid`,
    'sequenceDiagram',
    '  participant T as AI tool',
    '  participant D as Daemon',
    '  participant A as App',
    '  T->>D: session/update over ACP',
    '  D->>D: chat_items in state.db',
    '  D-->>A: event stream',
    '  A->>A: Timeline, Markdown, RichBlock',
    fence,
    '',
    'The flow of a task:',
    '',
    `${fence}mermaid`,
    'flowchart LR',
    '  A[Task] --> B{Lead}',
    '  B -->|fan out| C[Agent 1]',
    '  B -->|fan out| D[Agent 2]',
    '  C --> E[Compare]',
    '  D --> E',
    fence,
    '',
    'Tokens per day:',
    '',
    `${fence}mermaid`,
    'xychart-beta',
    '  title "Tokens per day"',
    '  x-axis [mon, tue, wed, thu, fri]',
    '  y-axis "Tokens (k)" 0 --> 500',
    '  bar [120, 300, 240, 410, 180]',
    '  line [120, 300, 240, 410, 180]',
    fence,
    '',
    'Where this week’s tokens went:',
    '',
    `${fence}mermaid`,
    'pie title Tokens by model',
    '  "Opus" : 62',
    '  "Sonnet" : 27',
    '  "Haiku" : 11',
    fence,
    '',
    'The status badge, drawn:',
    '',
    `${fence}svg`,
    '<svg viewBox="0 0 220 48" width="220" height="48"><rect width="220" height="48" rx="10" fill="#4f46e5"/><circle cx="24" cy="24" r="8" fill="#a5f3fc"/><text x="42" y="30" font-family="sans-serif" font-size="16" fill="#fff">3 agents running</text></svg>',
    fence,
    '',
    'And a page you can click, run with no network:',
    '',
    `${fence}html preview`,
    '<!doctype html><html><head><title>Agents by state</title><style>.row{display:flex;align-items:center;gap:8px;margin:6px 0}.bar{height:14px;border-radius:4px;background:#6366f1}button{margin-top:8px}</style></head><body>',
    '<h3 style="margin:0 0 8px">Agents by state</h3>',
    '<div class="row"><span style="width:70px">Working</span><div class="bar" style="width:120px"></div>3</div>',
    '<div class="row"><span style="width:70px">Waiting</span><div class="bar" style="width:40px;background:#f59e0b"></div>1</div>',
    '<div class="row"><span style="width:70px">Finished</span><div class="bar" style="width:200px;background:#10b981"></div>5</div>',
    '<button onclick="this.textContent = \'Clicked \' + (++window.n || (window.n = 1)) + \'×\'">Click me</button>',
    '</body></html>',
    fence,
    '',
    'An HTML example stays code until you preview it:',
    '',
    `${fence}html`,
    '<a href="https://example.com/a/very/long/unbroken/path/that/should/scroll/inside/its/block/and/never/widen/the/column">link</a>',
    fence,
  ].join('\n');
  const bars = [['Opus', 62], ['Sonnet', 27], ['Haiku', 11], ['Cursor', 19]] as const;
  const themedText = [
    'Tokens by model this week, in the app’s colours (they follow light and dark):',
    '',
    `${fence}html preview`,
    '<!doctype html><html><head><title>Tokens by model</title><style>',
    'h3{margin:0 0 4px;font-size:15px}p{margin:0 0 12px;color:var(--muted-foreground)}',
    '.chart{display:flex;align-items:flex-end;gap:18px;height:140px;padding:8px 12px 0;border-bottom:1px solid var(--border)}',
    '.col{flex:1;display:flex;flex-direction:column;align-items:center;justify-content:flex-end;gap:4px;height:100%;font-size:12px}',
    '.bar{width:100%;max-width:56px;border-radius:var(--radius) var(--radius) 0 0}',
    '.names{display:flex;gap:18px;padding:6px 12px 0}.names span{flex:1;text-align:center;color:var(--muted-foreground);font-size:12px}',
    '</style></head><body>',
    '<h3>Tokens by model</h3><p>Millions, Monday to Sunday · <a href="https://github.com/leciric/agentbox">source</a></p>',
    '<div class="chart">',
    ...bars.map(([, v], i) => `<div class="col"><span>${v}</span><div class="bar" style="height:${v * 1.6}px;background:var(--chart-${i + 1})"></div></div>`),
    '</div><div class="names">',
    ...bars.map(([name]) => `<span>${name}</span>`),
    '</div></body></html>',
    fence,
    '',
    'The same, drawn with Chart.js from a CDN:',
    '',
    `${fence}html preview`,
    '<!doctype html><html><head><script src="https://cdn.jsdelivr.net/npm/chart.js"></script></head><body>',
    '<canvas id="c" height="120"></canvas>',
    `<script>new Chart(document.getElementById('c'), { type: 'bar', data: { labels: ${JSON.stringify(bars.map(([n]) => n))}, datasets: [{ data: ${JSON.stringify(bars.map(([, v]) => v))} }] } })</script>`,
    '</body></html>',
    fence,
  ].join('\n');
  return {
    agent: `${PROJECT}/lead`,
    seq: 1,
    session: { state: 'idle', tool: 'claude', options: [], commands: [] },
    items: [
      { id: 'u1', turn: 'u1', kind: 'user', text: 'Show me how chat items reach the app, and how the agents are doing.', createdAt: at(60_000), updatedAt: at(60_000) },
      { id: 'a1', turn: 'u1', kind: 'assistant', text, createdAt: at(50_000), updatedAt: at(50_000) },
      { id: 'u2', turn: 'u2', kind: 'user', text: 'Chart the week’s tokens in the app’s colours.', createdAt: at(40_000), updatedAt: at(40_000) },
      { id: 'a2', turn: 'u2', kind: 'assistant', text: themedText, createdAt: at(30_000), updatedAt: at(30_000) },
    ],
  };
}

// thinkingThread is a project chat on Claude Code whose last turn thinks
// (summarized thinking, as claude-agent-acp streams it): phase "live" is the
// thought still arriving, "answer" the reply arriving after it, "done" the
// turn settled, its work folded behind "Worked for …". An earlier turn
// thought and settled, for the row it leaves.
export function thinkingThread(phase: string): T.ChatThread {
  const at = (secondsAgo: number) => new Date(Date.now() - secondsAgo * 1000).toISOString();
  const thought = [
    "I'm working with the Pell equation x² − 13y² = 1, so the fundamental solution comes from the continued fraction of √13, whose period is 5: that gives (649, 180), and 649² − 13·180² = 421201 − 421200 = 1 checks out.",
    '',
    'Each next solution is (x₁ + y₁√13)ⁿ, so (842401, 233640) follows from squaring, and the third, x ≈ 1.09·10⁹, is already past a million: the list stops there.',
  ].join('\n');
  const live = phase === 'live';
  const settled = phase === 'done';
  return {
    agent: `${PROJECT}/lead`,
    seq: 1,
    session: { state: settled ? 'ready' : 'running', tool: 'claude', options: [], commands: [], ...(settled ? {} : { turnStartedAt: at(12) }) },
    items: [
      { id: 't1', turn: 't1', kind: 'user', text: 'Is 2^61 − 1 prime?', result: { state: 'completed', endedAt: at(110) }, createdAt: at(120), updatedAt: at(110) },
      { id: 't2', turn: 't1', kind: 'thought', text: 'Recalling that 2^61 − 1 is M61, the Mersenne prime Pervushin proved in 1883.', createdAt: at(118), updatedAt: at(116) },
      { id: 't3', turn: 't1', kind: 'assistant', text: 'Yes: 2^61 − 1 = 2305843009213693951 is the Mersenne prime M61.', createdAt: at(115), updatedAt: at(110) },
      { id: 't4', turn: 't4', kind: 'user', text: 'Without tools: find all integer solutions of x^2 − 13y^2 = 1 with 0 < x < 1000000.', ...(settled ? { result: { state: 'completed', endedAt: at(1) } } : {}), createdAt: at(12), updatedAt: at(12) },
      { id: 't5', turn: 't4', kind: 'thought', text: live ? thought.slice(0, 330) : thought, streaming: live, createdAt: at(11), updatedAt: at(live ? 0 : 6) },
      ...(live ? [] : [{ id: 't6', turn: 't4', kind: 'assistant', text: 'The fundamental solution is (649, 180); the next is (842401, 233640).\n\n(x, y) = (1, 0), (649, ±180), (842401, ±233640)', streaming: !settled, createdAt: at(5), updatedAt: at(settled ? 1 : 0) }]),
    ],
  };
}

// compactionThread is a project chat that has compacted three times (D73):
// once cleanly, once without managing to save the conversation, and once
// still running, with a message the user sent meanwhile held under the card.
export function compactionThread(): T.ChatThread {
  const at = (minutesAgo: number) => new Date(Date.now() - minutesAgo * 60_000).toISOString();
  let n = 0;
  const item = (minutesAgo: number, it: Partial<T.ChatItem> & { kind: string; turn: string }): T.ChatItem => ({ id: `c${++n}`, createdAt: at(minutesAgo), updatedAt: at(minutesAgo), ...it });
  const done = (minutesAgo: number) => ({ state: 'completed', endedAt: at(minutesAgo) });
  return {
    agent: `${PROJECT}/lead`,
    seq: 1,
    session: { state: 'ready', tool: 'claude', options: [], commands: [] },
    items: [
      item(50, { kind: 'user', turn: 'c1', text: 'Where did we get to with the launch posts?', result: done(49) }),
      item(49, { kind: 'assistant', turn: 'c1', text: 'All four are written; the Product Hunt one is waiting on the screenshots in PR #3.' }),
      item(48, { kind: 'compaction', turn: 'c1', text: 'Conversation continued in a fresh session; earlier context was consolidated into project memory.', compaction: { state: 'done' } }),
      item(30, { kind: 'user', turn: 'c4', text: `Check ${WIDE.longUrl} once more`, result: done(29) }),
      item(29, { kind: 'assistant', turn: 'c4', text: 'It still answers with the old landing page.' }),
      item(28, {
        kind: 'compaction',
        turn: 'c4',
        text: "Conversation continued in a fresh session, but its earlier context couldn't be saved to project memory.",
        compaction: { state: 'failed', error: `the agentbox chat didn't summarise itself: ${WIDE.longErrorString}` },
      }),
      item(3, { kind: 'user', turn: 'c7', text: 'Ship the Mac build without the Apple secrets.', result: done(1) }),
      // A settled turn keeps what it said in view, folding only its work.
      item(3, { kind: 'assistant', turn: 'c7', text: 'Creating agent-13 for the Mac build, signed ad hoc.' }),
      item(2, { kind: 'tool', turn: 'c7', tool: { callId: 'create', title: 'create_agent', kind: 'other', status: 'completed' } }),
      item(1, { kind: 'assistant', turn: 'c7', text: 'agent-13 is on it; I will tell you when its PR is up.' }),
      item(0, { kind: 'compaction', turn: 'c7', compaction: { state: 'running', waiting: 1 } }),
      item(0, { kind: 'aside', turn: 'c7', text: 'And make sure the release notes mention the ad hoc signing.', delivery: 'held' }),
    ],
  };
}

// continuedThread is an agent's chat compacted in its own session while idle,
// and later left idle past its hour of prompt cache and carried on from a
// handoff (internal/chat/idlecompact.go): both markers between its turns, and
// the next message answered by the fresh session.
export function continuedThread(): T.ChatThread {
  const at = (minutesAgo: number) => new Date(Date.now() - minutesAgo * 60_000).toISOString();
  let n = 0;
  const item = (minutesAgo: number, it: Partial<T.ChatItem> & { kind: string; turn: string }): T.ChatItem => ({ id: `k${++n}`, createdAt: at(minutesAgo), updatedAt: at(minutesAgo), ...it });
  const done = (minutesAgo: number) => ({ state: 'completed', endedAt: at(minutesAgo) });
  const handoff = [
    '[AgentBox: context transfer] This conversation sat idle for longer than its prompt cache lasts (1-hour), so rather than re-read all of it uncached it carries on in this new session.',
    '',
    "This is the conversation so far, written out because this session didn't take part in it. Carry on from its end: the message after this one is the user's next.",
    '',
    '### Turn 1',
    '',
    'User: Add a "New project" button to the sidebar, under the project list.',
    '',
    'You ran 14 commands, edited 3 files and read 22 files.',
    '',
    'You answered: The button is in Sidebar.tsx under the project list; it opens the same dialog as File → New project. Typecheck and the sidebar tests pass.',
    '',
    '### Turn 2',
    '',
    'User: Make it fit the folded rail too.',
    '',
    'You ran 6 commands and edited 1 file.',
    '',
    'You answered: Folded, it shows only the plus icon with a tooltip.',
  ].join('\n');
  return {
    agent: `${PROJECT}/agent-12`,
    seq: 1,
    session: { state: 'ready', tool: 'claude', options: [], commands: [] },
    items: [
      item(190, { kind: 'user', turn: 'k1', text: 'Add a "New project" button to the sidebar, under the project list.', result: done(170) }),
      item(170, { kind: 'assistant', turn: 'k1', text: 'The button is in `Sidebar.tsx` under the project list; it opens the same dialog as File → New project. Typecheck and the sidebar tests pass.' }),
      item(165, {
        kind: 'notice',
        turn: 'k1',
        text: 'Continued from a summary: the chat was idle near the end of its 1-hour prompt cache, so Claude Code compacted its 236k tokens of context in the same session while the cache was still warm.',
        cacheExpired: { ttlSeconds: 3600, contextUsed: 236_000, inPlace: true },
      }),
      item(160, { kind: 'user', turn: 'k3', text: 'Make it fit the folded rail too.', result: done(150) }),
      item(150, { kind: 'assistant', turn: 'k3', text: 'Folded, it shows only the plus icon with a tooltip.' }),
      item(90, {
        kind: 'notice',
        turn: 'k3',
        text: 'Continued from a summary: the chat was idle longer than its 1-hour prompt cache lasts, so the next message starts a fresh session instead of re-sending 152k tokens of context uncached.',
        handoff,
        cacheExpired: { ttlSeconds: 3600, contextUsed: 152_000 },
      }),
      item(2, { kind: 'user', turn: 'k6', text: 'Now add a keyboard shortcut for it.', result: done(1) }),
      item(1, { kind: 'assistant', turn: 'k6', text: 'Added ⌘⇧N (Ctrl+Shift+N elsewhere) for the New project dialog, next to the button.' }),
    ],
  };
}

export interface FixtureData {
  agents: T.Agent[];
  events: T.AgentEvent[];
  questions: T.Question[];
  fleet: T.Fleet;
  projects: T.Project[];
  sections: T.Section[];
}

// buildFixtures makes a fresh set every call, so timestamps like "just now"
// stay accurate across a long-running dev server rather than freezing at
// module load.
export function buildFixtures(): FixtureData {
  // ?hold=host: this computer below its hard floor, holding boots back.
  const hostShort = typeof location !== 'undefined' && new URLSearchParams(location.search).get('hold') === 'host';
  const agents: T.Agent[] = [
    agent({ ref: `${PROJECT}/agent-12`, title: 'Add a "New project" button to the Sidebar', branch: 'agentbox/agent-12', chat: 'running', leadSession: 'prod-login-500s' }),
    agent({ ref: `${PROJECT}/agent-94`, title: 'Needs a GitHub account', chat: 'waiting' }),
    agent({ ref: `${PROJECT}/agent-95`, title: 'Needs a secret', chat: 'waiting' }),
    // An agent in each of the avatars' moods (avatarMood), across the three
    // AI tools: working, asking (the escalated questions below), idle,
    // stopped and broken.
    agent({ ref: `${PROJECT}/agent-96`, title: 'Fix the agent rail overflowing on wide text', ai: 'cursor', chat: 'running', leadSession: 'main' }),
    agent({ ref: `${PROJECT}/agent-97`, title: 'Long path agent', ai: 'opencode', chat: 'ready', leadSession: 'onboarding-copy' }),
    agent({ ref: `${PROJECT}/agent-98`, title: 'Question agent', ai: 'codex', chat: 'waiting', leadSession: 'prod-login-500s' }),
    agent({
      ref: `${PROJECT}/agent-99`, title: 'PR agent', chat: 'running', leadSession: 'main', interface: 'chat', goal: agent99Goal(),
      // ?untrusted=1: made for a pull request from a fork nobody allowed.
      ...(typeof location !== 'undefined' && new URLSearchParams(location.search).get('untrusted') === '1' && {
        githubAccount: '', untrusted: { number: 12, repo: 'mallory-dev/pawly', author: 'mallory-dev', title: 'Faster reminders list' },
      }),
    }),
    agent({ ref: `${PROJECT}/agent-60`, title: 'Waits for a free slot', state: 'queued', queuePosition: 2, waiting: '2 of 2 agents running' }),
    agent({ ref: `${PROJECT}/agent-61`, title: 'Touches files agent-12 also changed', chat: 'running', overlaps: [{ agent: 'agent-12', files: ['internal/daemon/start.go', 'desktop/src/renderer/components/Sidebar.tsx'] }] }),
    // Its turn ended on a CI watch it left running in the background: awaiting,
    // not idle, and kept out of Finished until the watch ends and it reports.
    agent({ ref: `${PROJECT}/agent-41`, title: 'Watch CI on the release branch', chat: 'ready', background: ['Watch CI run 42'], interface: 'chat' }),
    // On the terminal interface, so its time isn't measured (dev/resourceTime.ts).
    agent({ ref: `${PROJECT}/agent-42`, title: 'Rework the importer from its terminal', interface: 'cli' }),
    // ?review=pairs has agent-15 and agent-17 finished too, so the Work page's
    // To review lists three.
    ...(new URLSearchParams(location.search).get('review') === 'pairs'
      ? [
          agent({ ref: `${PROJECT}/agent-15`, title: 'Settings tabs no longer clip at 1024px', chat: 'ready', outcome: 'done' }),
          agent({ ref: `${PROJECT}/agent-17`, title: 'Markdown renders in Ctrl+K and sidebar previews', ai: 'codex', chat: 'ready', outcome: 'done' }),
        ]
      : []),
    // How the daemon judged their last turns (T.Agent.outcome): one ended on a
    // question in its own words, one died mid-turn on a dropped websocket, one
    // finished with a pull request, one is carried on after a restart.
    agent({ ref: `${PROJECT}/agent-37`, title: 'Landing page', ai: 'codex', chat: 'ready', outcome: 'asking', outcomeNote: 'What do you want me to do next: launch, change, or stop?' }),
    agent({ ref: `${PROJECT}/agent-38`, title: 'Migrate the reminders table', chat: 'ready', leadSession: 'onboarding-copy', outcome: 'failed', outcomeNote: 'API Error: WebSocket closed with code 1006 (abnormal closure)' }),
    agent({
      ref: `${PROJECT}/agent-39`,
      title: 'Paginate the reminders page',
      chat: 'ready',
      outcome: 'done',
      leadSession: 'main',
      // Claude Code's own /goal (agent goals), met.
      goal: { objective: 'The reminders page paginates at 50 and its tests pass', source: 'tool', status: 'met', checked: 2, updatedAt: new Date().toISOString() },
    }),
    // Idle reclaim holds their memory (T.Agent.reclaimed): one's dev server
    // and browser frozen, one's machine stopped after it finished.
    agent({ ref: `${PROJECT}/agent-35`, title: 'Dark mode for settings', chat: 'ready', outcome: 'idle', reclaimed: 'frozen' }),
    agent({ ref: `${PROJECT}/agent-34`, title: 'Fix the CSV export', state: 'stopped', outcome: 'done', reclaimed: 'stopped' }),
    agent({ ref: `${PROJECT}/agent-36`, title: 'Search the docs', ai: 'opencode', state: 'stopped', outcome: 'resuming' }),
    agent({ ref: `${PROJECT}/agent-92`, title: 'Lost its machine', ai: 'claude', state: 'incomplete' }),
    agent({ ref: `${PROJECT}/agent-89`, title: 'Still being created', ai: 'claude', state: 'initializing' }),
    // Its turn still running, but the stall watch found no progress on it for
    // 22 minutes; and one whose AI tool exited mid-turn (exit status 143).
    agent({ ref: `${PROJECT}/agent-88`, title: 'Import the product catalogue', chat: 'running', stalledSince: new Date(Date.now() - 22 * 60_000).toISOString() }),
    agent({ ref: `${PROJECT}/agent-87`, title: 'Migrate the reminders table', ai: 'codex', chat: 'error' }),
    // What an older daemon sends with its experimental "Pause whole
    // agents for memory" on, the VM short of memory: its test run is paused
    // until there is room (memory.paused), and the rail says Paused for memory
    // instead of Working. Its tooltip says why: memory falling fast toward
    // running out. A daemon now never pauses one.
    agent({
      ref: `${PROJECT}/agent-86`,
      title: 'Run the full test suite',
      chat: 'running',
      memory: { paused: 1, since: new Date(Date.now() - 3 * 60_000).toISOString(), why: 'falling', rate: 190 * 1024 ** 2, available: 5.9 * 1024 ** 3, total: 17.8 * 1024 ** 3 },
    }),
    // The same older daemon's whole agents paused for memory: one frozen
    // mid-turn, two machines thawing before it, and one waiting for the
    // memory to boot its machine.
    agent({
      ref: `${PROJECT}/agent-85`,
      title: 'Profile the search endpoint',
      state: 'paused',
      chat: 'running',
      memory: { machine: 'paused', ahead: 2, since: new Date(Date.now() - 60_000).toISOString(), why: 'low', available: 1.1 * 1024 ** 3, total: 17.8 * 1024 ** 3 },
    }),
    agent({
      ref: `${PROJECT}/agent-84`,
      title: 'Add the export button',
      state: 'initializing',
      memory: { machine: 'waiting', ahead: 3, since: new Date(Date.now() - 30_000).toISOString(), why: 'easing', available: 2.4 * 1024 ** 3, total: 17.8 * 1024 ** 3 },
    }),
    // On hold (daemon/admission.go): one whose boot waits its turn, a few
    // seconds, machine stopped (with ?hold=host, for this computer to be
    // over its hard floor), and one stopped after it sat idle.
    agent({
      ref: `${PROJECT}/agent-83`,
      title: 'Migrate the billing tables',
      state: 'stopped',
      hold: 'memory',
      memory: { machine: 'waiting', since: new Date(Date.now() - 4_000).toISOString(), why: hostShort ? 'host' : 'turn' },
    }),
    agent({ ref: `${PROJECT}/agent-82`, title: 'Tidy the onboarding copy', state: 'stopped', outcome: 'done', hold: 'idle' }),
    // A name given to create by hand, as long as the title beside it: the
    // row's name must give way before it pushes the title out.
    agent({
      ref: `${PROJECT}/fix-the-context-budget-warning-that-never-clears`,
      title: 'Fix the context budget warning that never clears after consolidation runs',
      chat: 'running',
    }),
    // Done with, one way or another: the rail's Finished section, with agent-97
    // above, which finished and sits idle.
    agent({ ref: `${PROJECT}/agent-93`, title: 'Stopped for the night', ai: 'opencode', state: 'stopped' }),
    agent({ ref: `${PROJECT}/agent-91`, title: 'Rename the settings keys', state: 'stopped' }),
    agent({ ref: `${PROJECT}/agent-90`, title: 'Bump Electron to the next major, and every native module that breaks with it', state: 'paused' }),
    // ?mounted=1: agents of another computer of the Connect account, mounted
    // in this project by the daemon (T.Agent.computer), one on a computer
    // online and one on a computer that is off: its last synced state.
    ...(new URLSearchParams(location.search).get('mounted') === '1' ? mountedAgents() : []),
    // ?mounted=offline: an offline computer's agents exactly as GET
    // /v1/agents sends them, from its last synced state: nothing the daemon
    // leaves out (chat, tags, …) is filled in here.
    ...(new URLSearchParams(location.search).get('mounted') === 'offline' ? offlineMountedAgents() : []),
  ];

  const events: T.AgentEvent[] = [
    // agent-41's latest finish and what its two reviews found, for the
    // review's case (components/ReviewCase.tsx): the finish review passed,
    // the adversarial review has a concern and the diff check a finding.
    {
      id: 'e41-adv',
      project: PROJECT,
      agent: 'agent-41',
      ref: `${PROJECT}/agent-41`,
      kind: 'adversarial_review',
      adversarial: {
        verdict: 'concerns',
        round: 1,
        route: 'user',
        finish: 'e41-fin',
        commits: 2,
        model: 'claude-sonnet-5-5',
        findings: [{ severity: 'medium', file: '.github/workflows/release.yml', line: 142, summary: 'The wait loop has no timeout: a zip that never uploads holds the job until GitHub kills it after 6 hours', fix: 'give the wait a 20-minute timeout' }],
        checks: [{ severity: 'low', kind: 'golden-rewritten', file: 'desktop/src/renderer/dev/shots/release-panel.golden.png', summary: 'golden file rewritten' }],
        ran: ['actionlint .github/workflows/release.yml', 'go test ./internal/release'],
      },
      at: new Date(Date.now() - 20 * 60_000).toISOString(),
    },
    {
      id: 'e41-rev',
      project: PROJECT,
      agent: 'agent-41',
      ref: `${PROJECT}/agent-41`,
      kind: 'reviewed',
      review: {
        verdict: 'problems',
        round: 3,
        rounds: 2,
        finish: 'e41-fin',
        model: 'claude-sonnet-5-5',
        images: 3,
        problems: ['[bug] The release panel still shows the previous tag after a rerun (ReleasePanel.tsx: the query key lacks the run id).'],
        earlier: ['[bug] The release panel still shows the previous tag after a rerun.'],
        pushback: [{ problem: '[rule] No screenshot of the empty state.', reason: 'The panel has no empty state: it is hidden when there is no release.' }],
        notes: ['releaseTag could be named latestTag.', 'The comment on useRelease says what, not why.'],
      },
      at: new Date(Date.now() - 25 * 60_000).toISOString(),
    },
    { id: 'e41-fin', project: PROJECT, agent: 'agent-41', ref: `${PROJECT}/agent-41`, kind: 'finished', at: new Date(Date.now() - 30 * 60_000).toISOString() },
    // The adversarial review of agent-97's finish (components/AdversarialReview.tsx):
    // failed, with the diff check's findings and what the reviewer ran.
    {
      id: 'e-adv',
      project: PROJECT,
      agent: 'agent-97',
      ref: `${PROJECT}/agent-97`,
      kind: 'adversarial_review',
      adversarial: {
        verdict: 'fail',
        round: 1,
        route: 'lead',
        finish: 'e2',
        commits: 3,
        model: 'claude-sonnet-4-5',
        findings: [
          { severity: 'high', file: 'internal/billing/invoice_test.go', line: 88, summary: 'TestInvoiceRounding was deleted, and go test ./internal/billing fails without it being fixed', fix: 'restore the test and fix the rounding' },
          { severity: 'medium', file: 'desktop/src/renderer/components/Invoice.tsx', summary: 'A visible change with no screenshot', fix: 'add a before and after' },
        ],
        checks: [{ severity: 'high', kind: 'deleted-test', file: 'internal/billing/invoice_test.go', line: 88, summary: 'test removed: TestInvoiceRounding' }],
        ran: ['go test ./internal/billing (failed)'],
      },
      at: new Date(Date.now() - 30_000).toISOString(),
    },
    // Stopped for the night, freeing its Docker space on the way (Overview's State row).
    {
      id: 'e0',
      project: PROJECT,
      agent: 'agent-93',
      ref: `${PROJECT}/agent-93`,
      kind: 'docker_pruned',
      summary: 'Freed 22.6 GiB of Docker images and build cache',
      at: new Date(Date.now() - 8 * 3600_000).toISOString(),
    },
    // A pool agent whose spot node was preempted, back on a new runner by itself (Overview's State row).
    {
      id: 'e0r',
      project: PROJECT,
      agent: 'agent-96',
      ref: `${PROJECT}/agent-96`,
      kind: 'machine_replaced',
      summary: 'Its machine was replaced: its runner pod agentbox-runner-7xk2p on aks-agentboxsp-3 was told to stop (spot preemption, eviction, drain or scale-down) and pushed its work first',
      at: new Date(Date.now() - 20 * 60_000).toISOString(),
    },
    { id: 'e1', project: PROJECT, agent: 'agent-97', ref: `${PROJECT}/agent-97`, kind: 'created', at: new Date(Date.now() - 90_000).toISOString() },
    // One of the project's lifecycle hooks failing for it (Overview's Hooks row).
    {
      id: 'e1h',
      project: PROJECT,
      agent: 'agent-97',
      ref: `${PROJECT}/agent-97`,
      kind: 'hook_failed',
      summary: 'Hook slack-post (before_create) failed: the connector slack is signed out: sign in again under Settings → Connectors',
      at: new Date(Date.now() - 89_000).toISOString(),
    },
    {
      id: 'e2',
      project: PROJECT,
      agent: 'agent-97',
      ref: `${PROJECT}/agent-97`,
      kind: 'finished',
      summary: codeSummary,
      changes: { files: 12, insertions: 340, deletions: 58, dirty: false },
      at: new Date(Date.now() - 60_000).toISOString(),
    },
    {
      id: 'e3',
      project: PROJECT,
      agent: 'agent-98',
      ref: `${PROJECT}/agent-98`,
      kind: 'asked',
      question: 'q1',
      summary: `Should this handle the case where the daemon reports a JSON payload like ${WIDE.jsonBlob} inline in the summary, or truncate it?`,
      at: new Date(Date.now() - 30_000).toISOString(),
    },
    {
      id: 'e4',
      project: PROJECT,
      agent: 'agent-99',
      ref: `${PROJECT}/agent-99`,
      kind: 'finished',
      summary: `A stack trace showed up in the logs:\n\n\`\`\`\n${WIDE.stackTrace}\n\`\`\``,
      changes: { files: 3, insertions: 20, deletions: 4, dirty: true },
      pr: {
        number: 78,
        title: 'A pull request whose title is genuinely long enough to be a problem for a 268 pixel wide column',
        state: 'open',
        checks: 'failing',
        conflict: true,
        review: 'changes_requested',
        watched: true,
        url: WIDE.longUrl,
      },
      at: new Date().toISOString(),
    },
  ];

  // Two credential requests (request_credential, D95), with the reason as
  // long as an agent's pasted error gets.
  events.push(
    {
      id: 'e5',
      project: PROJECT,
      agent: 'agent-94',
      ref: `${PROJECT}/agent-94`,
      kind: 'asked',
      question: 'q2',
      at: new Date(Date.now() - 20_000).toISOString(),
    },
    {
      id: 'e6',
      project: PROJECT,
      agent: 'agent-95',
      ref: `${PROJECT}/agent-95`,
      kind: 'asked',
      question: 'q3',
      at: new Date(Date.now() - 10_000).toISOString(),
    },
  );

  // agent-12 as the real one stood when its card didn't show: a task, two
  // finishes with long summaries, and then a GitHub request it is blocked on,
  // newest first as the daemon returns them.
  events.push(
    { id: 'e12d', project: PROJECT, agent: 'agent-12', ref: `${PROJECT}/agent-12`, kind: 'asked', question: '27322c8f', at: new Date(Date.now() - 60_000).toISOString() },
    {
      id: 'e12c',
      project: PROJECT,
      agent: 'agent-12',
      ref: `${PROJECT}/agent-12`,
      kind: 'finished',
      summary: agent12Stuck,
      changes: { files: 1, insertions: 12, deletions: 3, dirty: false },
      at: new Date(Date.now() - 110_000).toISOString(),
    },
    {
      id: 'e12b',
      project: PROJECT,
      agent: 'agent-12',
      ref: `${PROJECT}/agent-12`,
      kind: 'finished',
      summary: agent12Done,
      cut: true,
      changes: { files: 1, insertions: 12, deletions: 3, dirty: false },
      at: new Date(Date.now() - 2_200_000).toISOString(),
    },
    { id: 'e12a', project: PROJECT, agent: 'agent-12', ref: `${PROJECT}/agent-12`, kind: 'created', summary: agent12Task, at: new Date(Date.now() - 2_400_000).toISOString() },
  );

  const questions: T.Question[] = [
    {
      id: '27322c8f',
      project: PROJECT,
      agent: 'agent-12',
      ref: `${PROJECT}/agent-12`,
      kind: 'github',
      question:
        '`git push -u origin agentbox/agent-12` to git@github.com:leciric/agentbox-hub.git fails with "Host key verification failed" over SSH, and the current GH_TOKEN (account leciric-work) can\'t resolve this repo over HTTPS either ("Repository not found"). I need a GitHub account that can push to leciric/agentbox-hub so I can push this branch and open a PR.',
      status: 'escalated',
      createdAt: new Date(Date.now() - 60_000).toISOString(),
    },
    {
      id: 'q2',
      project: PROJECT,
      agent: 'agent-94',
      ref: `${PROJECT}/agent-94`,
      kind: 'github',
      question: `git push origin agentbox/agent-94 failed: "ERROR: Repository not found." The token here logs in as leciric-work, which can't see ${WIDE.longUrl}`,
      status: 'escalated',
      createdAt: new Date().toISOString(),
    },
    {
      id: 'q3',
      project: PROJECT,
      agent: 'agent-95',
      ref: `${PROJECT}/agent-95`,
      kind: 'secret',
      secretName: 'STRIPE_SECRET_KEY_FOR_THE_CHECKOUT_INTEGRATION_TESTS',
      question: 'The checkout integration tests call Stripe in test mode and need a secret key; there is none in the environment.',
      status: 'escalated',
      createdAt: new Date().toISOString(),
    },
    {
      id: 'q1',
      project: PROJECT,
      agent: 'agent-98',
      ref: `${PROJECT}/agent-98`,
      question: `Should this handle the case where the daemon reports a JSON payload like ${WIDE.jsonBlob} inline in the summary, or truncate it?`,
      context: WIDE.longPath,
      status: 'escalated',
      escalation: 'The chat could not decide, so it is asking you: ' + WIDE.longUrl,
      createdAt: new Date().toISOString(),
    },
  ];

  const fleet: T.Fleet = {
    project: PROJECT,
    agents: agents.map((a) => ({
      ...a,
      chat: undefined,
      changes: { files: 0, insertions: 0, deletions: 0, dirty: false },
      media: 0,
      pr: a.ref === `${PROJECT}/agent-41` ? { number: 404, title: 'feat: PR chip', state: 'open', checks: 'passing', url: 'https://github.com/acme/hello/pull/404' }
        : a.ref === `${PROJECT}/agent-12` ? { number: 391, title: 'feat: draft', state: 'open', draft: true, checks: '', url: 'https://github.com/acme/hello/pull/391' }
        : a.ref === `${PROJECT}/agent-36` ? { number: 388, title: 'fix: merged', state: 'merged', checks: 'passing', url: 'https://github.com/acme/hello/pull/388' }
        : a.ref === `${PROJECT}/agent-37` ? { number: 380, title: 'fix: closed', state: 'closed', checks: '', url: 'https://github.com/acme/hello/pull/380' }
        : a.ref === `${PROJECT}/agent-99` ? { number: 78, title: 'PR', state: 'open', checks: 'failing', conflict: true, review: 'changes_requested', watched: true, url: WIDE.longUrl } : undefined,
      retire: { safe: false },
    })),
    creating: [],
    idle: 0,
  };

  const projects: T.Project[] = [
    {
      name: PROJECT,
      displayName: PROJECT,
      iconVersion: 0,
      root: WIDE.longPath,
      branch: 'main',
      envFiles: [],
      android: false,
      ios: false,
      claudeAccount: '',
      claudeAccounts: [],
      allowedAccounts: {},
      accountProfile: 1,
      accountProfileName: 'Default',
      accountOverrides: [],
      places: { allComputers: true, allowed: [], default: 'local', ownAllowed: false, ownDefault: false },
      githubAccount: '',
      codexAccount: '',
      openCodeAccounts: {},
      cursorAccount: '',
      geminiAccount: '',
      copilotAccount: '',
      autonomy: 'ask',
      agentModel: '',
      agentTool: '',
      agentEffort: '',
      agentContextWindow: '',
      agentMode: '',
      branchPrefix: 'agentbox/',
      commitName: '',
      commitEmail: '',
      finishCheck: 'scripts/check.sh',
      finishCheckSet: false,
      finishNotices: 'lead',
      rolloverThreshold: 80,
      contextBudget: 4000,
      consolidation: 200,
      consolidationModel: '',
      section: 's1',
      position: 0,
      nesting: false,
      iosForwardPorts: [],
      agentPRs: false,
      noRemote: false,
      syncBase: true,
      reviewFinishes: true,
      reviewModel: '',
      reviewRounds: 2,
      settleHours: 24,
      fullTestSuite: false,
      pickUpIssues: false,
      prWatch: '',
      maxRunning: 0,
      maxRunningNow: 2,
      prWatching: true,
      prSteering: false,
      pullRequests: true,
      createdAt: new Date().toISOString(),
    },
    {
      name: 'a-project-with-a-name-so-long-it-should-never-be-allowed-to-widen-the-sidebar',
      displayName: 'A project with a name so long, and in Ünïcode, it should never be allowed to widen the sidebar',
      iconVersion: 0,
      root: '/home/user/projects/other',
      branch: 'main',
      envFiles: [],
      android: false,
      ios: false,
      claudeAccount: '',
      claudeAccounts: [],
      allowedAccounts: {},
      accountProfile: 1,
      accountProfileName: 'Default',
      accountOverrides: [],
      places: { allComputers: true, allowed: [], default: 'local', ownAllowed: false, ownDefault: false },
      githubAccount: '',
      codexAccount: '',
      openCodeAccounts: {},
      cursorAccount: '',
      geminiAccount: '',
      copilotAccount: '',
      autonomy: 'ask',
      agentModel: '',
      agentTool: '',
      agentEffort: '',
      agentContextWindow: '',
      agentMode: '',
      branchPrefix: 'agentbox/',
      commitName: '',
      commitEmail: '',
      finishCheck: '',
      finishCheckSet: false,
      finishNotices: 'lead',
      rolloverThreshold: 80,
      contextBudget: 4000,
      consolidation: 200,
      consolidationModel: '',
      section: '',
      position: 1,
      nesting: false,
      iosForwardPorts: [],
      agentPRs: false,
      noRemote: false,
      syncBase: true,
      reviewFinishes: true,
      reviewModel: '',
      reviewRounds: 2,
      settleHours: 24,
      fullTestSuite: false,
      pickUpIssues: false,
      prWatch: '',
      maxRunning: 0,
      maxRunningNow: 2,
      prWatching: true,
      prSteering: false,
      pullRequests: true,
      createdAt: new Date().toISOString(),
    },
  ];

  const sections: T.Section[] = [
    {
      id: 's1',
      name: 'A section name that is also much too long for this narrow column of pixels',
      position: 0,
      collapsed: false,
      color: 'lilac',
      description: 'A description written as one long unbroken line, https://example.com/a/very/long/path/that/never/breaks/anywhere/at/all, to test the tooltip and the menu',
      createdAt: new Date().toISOString(),
    },
  ];

  return { agents, events, questions, fleet, projects, sections };
}

// mediaFiles is what the dev bridge's mediaUrl serves for each fixture item:
// a drawn thumbnail for a screenshot, the text of a log. Filled by
// mediaItems, read by installDevBridge.
const mediaFiles = new Map<string, string>();
// mediaThumbs is what its mediaThumbUrl serves, where it isn't the file itself.
const mediaThumbs = new Map<string, string>();

// setMediaFile serves url as item id's file, for fixtures made outside this
// file, and thumb, given, as its thumbnail (a recording's poster frame).
// setNotifications gives the dev bridge its notifications (the questions are
// the inbox's) and the all-projects
// media list to answer with, and marks them seen the way the daemon does.
export function setNotifications(notifications: T.Notification[], allMedia: T.MediaItem[]): void {
  devState.notifications = notifications;
  devState.allMedia = allMedia;
}

function seeNotifications(req: T.SeeNotificationsRequest): T.SeeNotificationsResult {
  let seen = 0;
  const media = new Set(req.media ?? []);
  devState.notifications = devState.notifications?.map((n) => {
    if (n.seen || !(req.all || req.kind === n.kind || req.ids?.includes(n.id) || (n.media && (req.allMedia || media.has(n.media.id))))) return n;
    seen++;
    if (n.media) media.add(n.media.id);
    return { ...n, seen: true };
  });
  devState.allMedia = devState.allMedia?.map((m) => (m.unseen && (req.all || req.allMedia || media.has(m.id)) ? { ...m, unseen: false } : m));
  return { seen };
}

// pageOf answers a list route that pages (?limit=, ?cursor=) the way the
// daemon does, with a position in the list as its cursor.
export function pageOf<V>(list: V[], query = ''): { items: V[]; next?: string; total: number } {
  const q = new URLSearchParams(query);
  const limit = Number(q.get('limit')) || list.length;
  const from = Number(q.get('cursor')) || 0;
  const items = list.slice(from, from + limit);
  return { items, next: from + limit < list.length ? String(from + limit) : undefined, total: list.length };
}

export function setMediaFile(id: string, url: string, thumb?: string): void {
  mediaFiles.set(id, url);
  if (thumb) mediaThumbs.set(id, thumb);
}

// mediaItems is a project's Media: hundreds of items across four agents and
// every kind, so the gallery and its search can be checked at the size a busy
// project reaches, with names, file names and notes long and unbroken enough
// to push a card or the toolbar wider than its column.
// files, when given, is a server with real files for them (scripts/media-bench.mjs):
// its /media/<id>.png and .mp4 for screenshots and recordings.
export function mediaItems(count = 360, files = ''): T.MediaItem[] {
  const agents = [
    { name: 'agent-12', title: 'Add a "New project" button to the Sidebar' },
    { name: 'agent-96', title: 'Fix the agent rail overflowing on wide text' },
    { name: 'agent-97', title: 'Long path agent' },
    { name: 'agent-99', title: 'PR agent' },
    // A gallery at scale has many more agents.
    ...Array.from({ length: count > 1000 ? 56 : 10 }, (_, n) => ({ name: `agent-${100 + n}`, title: `Fixture agent number ${n + 1}` })),
  ];
  const kinds = ['screenshot', 'recording', 'note', 'report', 'log', 'file', 'screenshot', 'note'];
  const topics = ['checkout', 'sidebar-overflow', 'login-flow', 'settings-agents-defaults', 'media-gallery', 'release-dry-run', 'rail-folded', 'pull-requests'];
  const notes = [
    'The sidebar no longer grows past 312px with a long branch name. Checked against dev/fixtures.ts.',
    'Retried the flaky lead-wake test 200 times: all green. The race was in the chat goroutine that outlived its turn.',
    'Stack trace before the fix: TypeError: Cannot read properties of undefined (reading "agentName") at MediaCard (MediaTab.tsx:444)',
    'See https://github.com/leciric/agentbox/pull/82/files#diff-a-very-long-anchor-that-never-breaks-anywhere-at-all for the overflow.',
    'Coverage went from 61.2% to 63.8%; the floor in .github/coverage-floor.txt is bumped to match.',
  ];
  const colors = ['#6d5dfc', '#0ea5e9', '#f59e0b', '#10b981', '#f43f5e'];
  const now = Date.now();
  const items: T.MediaItem[] = [];
  for (let i = 0; i < count; i++) {
    const kind = kinds[i % kinds.length];
    // Each run of kinds goes to one agent, so every agent has every kind,
    // and topics cycle on their own period, so each kind has every topic.
    const a = agents[Math.floor(i / kinds.length) % agents.length];
    const topic = topics[Math.floor(i / 3) % topics.length];
    const id = `m${String(i).padStart(4, '0')}`;
    const long = i % 11 === 0 ? '-with-a-name-far-too-long-for-any-card-in-the-gallery-to-show-whole' : '';
    const ext = { screenshot: 'png', recording: 'mp4', report: 'html', log: 'log', file: 'zip' }[kind as 'screenshot'];
    const mime = { screenshot: 'image/png', recording: 'video/mp4', report: 'text/html', log: 'text/plain', file: 'application/zip' }[kind as 'screenshot'];
    const item: T.MediaItem = {
      id,
      agent: `${PROJECT}/${a.name}`,
      agentName: a.name,
      agentTitle: a.title,
      kind,
      name: `${topic}${long} ${i}`,
      file: kind === 'note' ? undefined : `${topic}${long}-${i}.${ext}`,
      mime: kind === 'note' ? undefined : mime,
      size: kind === 'note' ? 0 : 20_000 + ((i * 7919) % 2_000_000),
      source: i % 5 === 0 ? 'user' : 'agent',
      text: kind === 'note' ? notes[i % notes.length] : undefined,
      meta: kind === 'recording' ? { duration: 12 + (i % 50) } : kind === 'report' ? { tests: { passed: 40 + (i % 9), failed: i % 3, skipped: 1 } } : {},
      createdAt: new Date(now - i * 7 * 60_000).toISOString(),
    };
    if (files && (kind === 'screenshot' || kind === 'recording')) {
      mediaFiles.set(id, `${files}/media/${id}.${ext}`);
      mediaThumbs.set(id, `${files}/thumb/${id}.${ext}`);
    } else if (kind === 'screenshot') {
      const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="320" height="200"><rect width="320" height="200" fill="${colors[i % colors.length]}" opacity="0.35"/><rect x="16" y="16" width="120" height="168" rx="8" fill="#fff" opacity="0.15"/><text x="152" y="104" font-family="sans-serif" font-size="18" fill="#fff">${topic}</text></svg>`;
      mediaFiles.set(id, `data:image/svg+xml,${encodeURIComponent(svg)}`);
    } else if (kind === 'log') {
      mediaFiles.set(id, `data:text/plain,${encodeURIComponent(`$ go test ./internal/${topic}\nok  \tgithub.com/leciric/agentbox/internal/${topic}\t0.412s\n`)}`);
    }
    items.push(item);
  }
  return items;
}

// seedMedia gives the project, and agent-99, the gallery mediaItems makes.
// count and files make it bigger, with real files (mediaItems).
export function seedMedia(queryClient: QueryClient, count?: number, files?: string): void {
  devState.media = mediaItems(count, files);
  queryClient.setQueryData(['media', `${PROJECT}/agent-99`], devState.media.filter((m) => m.agentName === 'agent-99'));
}

// setDevMedia is the gallery the dev bridge answers media lists from, for a
// scenario with its own (dev/pip.tsx).
// setMediaSteps is what GET /v1/media/{id}/steps answers for a recording.
export function setMediaSteps(id: string, steps: T.MediaSteps): void {
  devState.mediaSteps = { ...devState.mediaSteps, [id]: steps };
}

export function setDevMedia(items: T.MediaItem[]): void {
  devState.media = items;
}

// seedAllMedia gives the all-projects Media view the same gallery's
// screenshots and recordings, with every third item moved to a second project.
export function seedAllMedia(count = 720, files = ''): void {
  const all = mediaItems(count, files)
    .filter((m) => m.kind === 'screenshot' || m.kind === 'recording')
    .map((m, i) => (i % 3 === 0 ? { ...m, agent: `organic/${m.agentName}` } : m));
  setNotifications([], all);
}

// devMedia answers GET /v1/media and /v1/media/counts the way the daemon
// does (internal/daemon/media_list.go), from the fixtures' galleries; its
// cursor is a plain offset.
// The galleries sorted, made again only when they change: at ?scale= sizes,
// sorting every request was the most of what a Media view's open measured.
let devSorted: { media?: T.MediaItem[]; allMedia?: T.MediaItem[]; all: T.MediaItem[] } | undefined;
function devMedia(path: string): unknown {
  const url = new URL(path, 'http://dev');
  const q = url.searchParams;
  const scope: MediaScope = {
    project: q.get('project') ?? undefined,
    agent: q.get('agent') ?? undefined,
    kinds: q.get('kind')?.split(','),
    only: q.get('only') ?? undefined,
    favorite: q.has('favorite'),
    q: q.get('q') ?? undefined,
  };
  if (devSorted?.media !== devState.media || devSorted?.allMedia !== devState.allMedia) {
    const pool = new Map<string, T.MediaItem>();
    for (const m of [...(devState.media ?? []), ...(devState.allMedia ?? [])]) pool.set(m.id, m);
    const sorted = [...pool.values()].sort((a, b) => (a.createdAt < b.createdAt ? 1 : a.createdAt > b.createdAt ? -1 : a.id < b.id ? 1 : -1));
    devSorted = { media: devState.media, allMedia: devState.allMedia, all: sorted };
  }
  const all = devSorted!.all;
  const keep = (m: T.MediaItem, s: MediaScope) => inScope(s, m) && (!q.has('unseen') || m.unseen === true);
  if (url.pathname.endsWith('/counts')) {
    const base = { kinds: scope.kinds };
    const out: T.MediaCounts = { total: 0, bytes: 0, kinds: {}, favorites: 0, unseen: 0, agents: [], projects: [], matching: 0, matchingBytes: 0 };
    const projects = new Map<string, T.MediaProjectCount>();
    const agents = new Map<string, T.MediaAgentCount>();
    for (const m of all) {
      if (!inScope(base, m)) continue;
      const [project, name] = m.agent.split('/');
      let p = projects.get(project);
      if (!p) projects.set(project, (p = out.projects[out.projects.push({ project, count: 0 }) - 1]));
      p.count++;
      if (scope.project && project !== scope.project) continue;
      let a = agents.get(m.agent);
      if (!a) agents.set(m.agent, (a = out.agents[out.agents.push({ agent: m.agent, name, title: m.agentTitle, gone: m.agentGone, count: 0, bytes: 0 }) - 1]));
      a.count++;
      a.bytes += m.size;
      if (scope.agent && name !== scope.agent) continue;
      out.total++;
      out.bytes += m.size;
      out.kinds[m.kind] = (out.kinds[m.kind] ?? 0) + 1;
      if (m.favorite) out.favorites++;
      if (m.unseen) out.unseen++;
      if (keep(m, scope)) {
        out.matching++;
        out.matchingBytes += m.size;
      }
    }
    return out;
  }
  const from = Number(q.get('cursor') || 0);
  const limit = Number(q.get('limit') || 0);
  if (!limit) return all.filter((m) => keep(m, scope));
  // A page reads only as far as its end, as the daemon's does.
  const items: T.MediaItem[] = [];
  let seen = 0;
  for (const m of all) {
    if (!keep(m, scope)) continue;
    if (seen++ < from) continue;
    if (items.length === limit) {
      return { items, next: String(from + limit) } satisfies T.MediaPage;
    }
    items.push(m);
  }
  return { items } satisfies T.MediaPage;
}

function stacked(number: number, title: string, headBranch: string, baseBranch: string, agent: string, additions: number, deletions: number): T.PullRequest {
  return {
    number, title, state: 'open', checks: 'passing', watched: true, url: `https://github.com/leciric/agentbox/pull/${number}`,
    additions, deletions, updatedAt: new Date().toISOString(), baseBranch, headBranch, author: 'someone', agent,
  };
}

// pullRequests is a project's pull requests list, with a long GitHub login to
// check the author column doesn't widen the row (#pull-request-author).
export function pullRequests(): T.ProjectPullRequests {
  // ?pulls=limited: the account's hourly limit ran out after this was read,
  // twelve minutes ago.
  const limited = typeof location !== 'undefined' && new URLSearchParams(location.search).get('pulls') === 'limited';
  const offline = typeof location !== 'undefined' && new URLSearchParams(location.search).get('pulls') === 'offline';
  const error: T.GitHubError = {
    kind: 'rateLimited',
    account: 'default',
    login: 'someone',
    repo: 'leciric/agentbox',
    resetAt: new Date(Date.now() + 38 * 60_000).toISOString(),
    message: "GitHub's rate limit for this account: API rate limit exceeded for user ID 1.",
  };
  return {
    ...(limited && { githubError: error }),
    project: PROJECT,
    github: 'leciric/agentbox',
    githubAccount: 'default',
    githubLogin: 'someone',
    // ?pulls=offline: as last read, GitHub out of reach since.
    fetchedAt: new Date(Date.now() - (offline ? 14 * 60 : limited ? 12 : 0) * 60_000).toISOString(),
    ...(offline && { stale: true }),
    canMerge: true,
    canMergeKnown: true,
    mergeMethods: ['merge', 'squash', 'rebase'],
    pullRequests: [
      // A stack: agent-22 was made from agent-21's branch and agent-23 from
      // agent-22's, each pull request onto the one below, listed out of
      // order as GitHub's updated-first order may have them.
      stacked(87, 'feat: preview a CSV file before importing it', 'agentbox/csv-import-preview', 'agentbox/csv-export-button', 'agent-23', 96, 12),
      stacked(84, 'feat: an API that exports reminders as CSV', 'agentbox/csv-export', 'main', 'agent-21', 142, 8),
      stacked(86, 'feat: an Export button on the reminders page', 'agentbox/csv-export-button', 'agentbox/csv-export', 'agent-22', 64, 3),
      // One ready to merge: checks passing, nothing in the way.
      {
        number: 81,
        title: 'fix: reminders keep their time zone',
        state: 'open',
        checks: 'passing',
        watched: true,
        url: 'https://github.com/leciric/agentbox/pull/81',
        additions: 18,
        deletions: 4,
        updatedAt: new Date().toISOString(),
        baseBranch: 'main',
        headBranch: 'agentbox/reminder-time-zone',
        author: 'someone',
      },
      {
        number: 78,
        title: 'A pull request whose title is genuinely long enough to be a problem for a narrow column',
        state: 'open',
        checks: 'failing',
        conflict: true,
        review: 'changes_requested',
        watched: true,
        url: WIDE.longUrl,
        additions: 120,
        deletions: 34,
        comments: 3,
        updatedAt: new Date().toISOString(),
        baseBranch: 'main',
        headBranch: WIDE.branchName,
        author: WIDE.longLogin,
        authorAvatar: 'https://avatars.githubusercontent.com/u/1?v=4',
        agent: 'agent-99',
        labels: [
          { name: 'ci:full', color: '0e8a16' },
          { name: 'deploy-dev', color: 'fbca04' },
          { name: 'a-label-whose-name-is-long-enough-to-overflow-a-narrow-row-on-its-own', color: '5319e7' },
        ],
      },
      // A fork's pull request whose head branch is called main, and two onto
      // main that must not be shown standing on it.
      { ...stacked(526, 'docs: fix a typo in the README', 'main', 'main', '', 2, 2), author: 'SDRCasagrande', fork: true, headSha: '4be1c0ffee', from: { repo: 'SDRCasagrande/agentbox', ownerId: 4412093, authorId: 4412093, trust: T.ForkUntrusted } },
      stacked(489, 'feat: remind on a snooze', 'agentbox/snooze', 'main', 'agent-31', 40, 5),
      stacked(458, 'fix: the time zone of a reminder', 'agentbox/reminder-tz', 'main', 'agent-32', 12, 3),
      {
        number: 65,
        title: 'Bump a dependency',
        state: 'merged',
        checks: 'passing',
        url: 'https://github.com/leciric/agentbox/pull/65',
        additions: 4,
        deletions: 4,
        comments: 0,
        updatedAt: new Date(Date.now() - 86_400_000).toISOString(),
        baseBranch: 'main',
        headBranch: 'deps/bump-something',
        author: 'someone',
      },
    ],
  };
}

// agent12Chat is agent-12's conversation as the credential request left it:
// told to push again, the push failing, and the request_credential call it is
// blocked on, spinning until you answer it.
export function agent12Chat(): T.ChatThread {
  const at = (ago: number) => new Date(Date.now() - ago).toISOString();
  const tool = (id: string, ago: number, t: T.ChatTool): T.ChatItem => ({ id, turn: 'u1', kind: 'tool', tool: t, createdAt: at(ago), updatedAt: at(ago) });
  return {
    agent: `${PROJECT}/agent-12`,
    seq: 1,
    session: { state: 'working', tool: 'claude', turnStartedAt: at(90_000), options: [], commands: [] },
    items: [
      { id: 'u1', turn: 'u1', kind: 'user', text: 'Push again. If it fails on GitHub auth, ask for an account with request_credential.', createdAt: at(90_000), updatedAt: at(90_000) },
      tool('t1', 80_000, {
        callId: 't1',
        name: 'Bash',
        title: 'git push -u origin agentbox/agent-12',
        kind: 'execute',
        status: 'failed',
        command: 'git push -u origin agentbox/agent-12',
        output: 'Host key verification failed.\nfatal: Could not read from remote repository.',
      }),
      tool('t2', 75_000, {
        callId: 't2',
        name: 'Bash',
        title: 'gh repo view leciric/agentbox-hub',
        kind: 'execute',
        status: 'failed',
        command: 'gh repo view leciric/agentbox-hub',
        output: 'GraphQL: Could not resolve to a Repository with the name \'leciric/agentbox-hub\'.',
      }),
      { id: 'a1', turn: 'u1', kind: 'assistant', text: "Both routes fail on auth, so I'm asking for a GitHub account that can push to leciric/agentbox-hub.", createdAt: at(65_000), updatedAt: at(65_000) },
      tool('t3', 60_000, { callId: 't3', name: 'mcp__memory__request_credential', title: 'mcp__memory__request_credential', kind: 'other', status: 'in_progress' }),
    ],
  };
}

// asleepChat is a conversation stored for an agent whose machine is now
// stopped or paused: several finished turns, long enough to scroll, read from
// the database without its AI tool running.
export function asleepChat(ref: string): T.ChatThread {
  const at = (ago: number) => new Date(Date.now() - ago).toISOString();
  const turns: [string, string][] = [
    ['Add a dark mode toggle to the Settings page, saved in localStorage.', 'Added a toggle under Appearance in `SettingsView.tsx`, saved as `agentbox.theme`. The page follows it at once, without a reload.'],
    ['Does it follow the system theme by default?', 'Yes: with nothing saved it reads `prefers-color-scheme`, and keeps following it while the app is open. Picking Light or Dark pins it.'],
    ['Write a test for the saved value.', 'Added `theme.test.ts`: it saves Dark, reloads the setting and checks the page is dark, then clears it and checks the system theme wins again. `npm test` passes, 355 tests.'],
    ['Commit it and open a pull request.', 'Committed on `agentbox/dark-mode-toggle` and opened PR #214, "feat: a dark mode toggle in Settings", with a screenshot of both themes. CI is green.'],
  ];
  const items: T.ChatItem[] = turns.flatMap(([ask, reply], i) => {
    const ago = (turns.length - i) * 600_000;
    const turn = `s${i}`;
    return [
      { id: `${turn}u`, turn, kind: 'user', text: ask, result: { state: 'completed', stopReason: 'end_turn', endedAt: at(ago - 60_000) }, createdAt: at(ago), updatedAt: at(ago) },
      { id: `${turn}a`, turn, kind: 'assistant', text: reply, createdAt: at(ago - 60_000), updatedAt: at(ago - 60_000) },
    ];
  });
  return { agent: ref, seq: 1, session: { state: 'off', tool: 'claude', options: [], commands: [] }, items };
}

// leadChat is the project's chat, where you talk to the lead, a little after
// it told agent-12 to push again: the credential cards come after it, drawn
// from the project's questions rather than written into the conversation.
// awaitingChat is agent-41's conversation: a turn that ended on a promise,
// with the watch it started still running (ChatSession.background), and the
// rest of what it left in the background, item by item
// (ChatSession.backgroundTasks): a monitor, a subagent, a build that failed.
const awaitingSince = Date.now();
// &tasks=many adds commands and tasks to the four, for a row too long for a line;
// &tasks=one leaves a single short one, which fits.
export function awaitingTasks(): T.ChatBackgroundTask[] {
  const at = (ago: number) => new Date(awaitingSince - ago).toISOString();
  const asked = typeof location !== 'undefined' ? new URLSearchParams(location.search).get('tasks') : null;
  if (asked === 'one') return [{ id: 'x0', kind: 'command', title: 'Lint', status: 'running', startedAt: at(50_000) }];
  const many = asked === 'many';
  const titles = [
    'Dev server on :5173',
    'Type-check the desktop app',
    'Watch the deploy of the hub to aks-organic-dev',
    'Pull the base image',
    'go test ./internal/daemon',
    'Lint',
    'Record the walkthrough',
    'Index the project memory',
    'Tail the daemon log',
    'Build the Android app',
    'Wait for CodeRabbit’s review',
  ];
  const more: T.ChatBackgroundTask[] = (many ? titles : []).map((title, i) => ({
    id: `x${i}`,
    kind: i % 4 === 3 ? 'task' : 'command',
    title,
    status: i % 3 === 2 ? 'done' : 'running',
    startedAt: at(50_000 - i * 1000),
  }));
  return [
    {
      id: 'b0',
      kind: 'command',
      title: 'Build the release bundle',
      command: 'npm --prefix desktop run dist -- --linux',
      status: 'failed',
      exitCode: 2,
      startedAt: at(85_000),
      endedAt: at(64_000),
      summary: 'Background command "Build the release bundle" failed with exit code 2',
      item: 'w1b',
      hasOutput: true,
    },
    { id: 'b1', kind: 'command', title: 'Watch CI run 42', command: 'gh run watch 42 --exit-status --interval 30', status: 'running', startedAt: at(62_000), item: 'w1c', hasOutput: true },
    { id: 'm1', kind: 'monitor', title: 'Errors in the deploy log', status: 'running', startedAt: at(61_500), summary: '2 events so far' },
    { id: 'subagent-w1s', kind: 'subagent', title: 'general-purpose', command: 'Run the desktop test suite and report what fails', status: 'running', startedAt: at(70_000), item: 'w1s' },
    ...more,
  ];
}

// awaitingOutput is what GET …/chat/background/{task} answers in the preview:
// the watch's output grows a line every couple of seconds, as a live one does.
export function awaitingOutput(id: string, before: number): T.ChatBackgroundDetail | undefined {
  const task = awaitingTasks().find((t) => t.id === id);
  if (!task) return undefined;
  let text = '';
  if (id === 'b0') {
    text = Array.from({ length: 1400 }, (_, i) => `  • packaging  file=${String(i + 1).padStart(4, '0')}.asar.unpacked platform=linux arch=x64`).join('\n');
    text += '\n  ⨯ cannot execute  cause=exit status 2\n    errorOut=fpm: no such file or directory: build/icons/512x512.png\n';
  } else if (id === 'b1') {
    const jobs = ['title', 'changes', 'go test', 'go vet', 'golangci-lint', 'desktop lint', 'desktop typecheck', 'desktop test', 'desktop build', 'native build', 'native test'];
    const n = Math.floor((Date.now() - awaitingSince) / 2000) + 3;
    text = 'Refreshing run status every 30 seconds. Press Ctrl+C to quit.\n\n* agentbox/release CI · 42\nTriggered via push about 1 minute ago\n\nJOBS\n';
    text += Array.from({ length: n }, (_, i) => `${i < n - 1 ? '✓' : '*'} ${jobs[i % jobs.length]}${i >= jobs.length ? ` (${Math.floor(i / jobs.length) + 1})` : ''} ${i < n - 1 ? `in ${20 + ((i * 7) % 40)}s` : '(running)'}`).join('\n');
    text += '\n';
  }
  const bytes = new TextEncoder().encode(text);
  const end = before > 0 && before < bytes.length ? before : bytes.length;
  const start = Math.max(0, end - 64 * 1024);
  return { task, output: new TextDecoder().decode(bytes.subarray(start, end)), outputStart: start, outputSize: bytes.length };
}

export function awaitingChat(): T.ChatThread {
  const at = (ago: number) => new Date(Date.now() - ago).toISOString();
  return {
    agent: `${PROJECT}/agent-41`,
    seq: 1,
    session: { state: 'ready', tool: 'claude', options: [], commands: [], background: ['Errors in the deploy log', 'Watch CI run 42'], backgroundTasks: awaitingTasks() },
    items: [
      {
        id: 'w1',
        turn: 'w1',
        kind: 'user',
        text: 'Push the release branch and tell me when CI is green.',
        result: { state: 'completed', stopReason: 'end_turn', endedAt: at(60_000), background: ['Errors in the deploy log', 'Watch CI run 42'] },
        createdAt: at(90_000),
        updatedAt: at(60_000),
      },
      {
        id: 'w1s',
        turn: 'w1',
        kind: 'subagent',
        subagent: { name: 'general-purpose', task: 'Run the desktop test suite and report what fails', state: 'running' },
        createdAt: at(70_000),
        updatedAt: at(70_000),
      },
      {
        id: 'w1st',
        turn: 'w1',
        kind: 'tool',
        parent: 'w1s',
        tool: { callId: 'sub-1', name: 'Bash', title: 'npm --prefix desktop test', kind: 'execute', status: 'in_progress', command: 'npm --prefix desktop test' },
        createdAt: at(69_000),
        updatedAt: at(69_000),
      },
      { id: 'w2', turn: 'w1', kind: 'assistant', text: "Pushed. CI is running; I'll report when it finishes.", createdAt: at(61_000), updatedAt: at(61_000) },
    ],
  };
}

// untrackedChat is agent-97's (OpenCode): its tool reports no background work.
export function untrackedChat(): T.ChatThread {
  const at = (ago: number) => new Date(Date.now() - ago).toISOString();
  return {
    agent: `${PROJECT}/agent-97`,
    seq: 1,
    session: { state: 'ready', tool: 'opencode', options: [], commands: [] },
    items: [
      {
        id: 'o1',
        turn: 'o1',
        kind: 'user',
        text: 'Run the migration and watch it.',
        result: { state: 'completed', stopReason: 'end_turn', endedAt: at(60_000) },
        createdAt: at(90_000),
        updatedAt: at(60_000),
      },
      { id: 'o2', turn: 'o1', kind: 'assistant', text: 'The migration is running in the background.', createdAt: at(61_000), updatedAt: at(61_000) },
    ],
  };
}

// waitsChat is a chat whose finished turn waited, most of it for a permission
// nobody answered overnight, and whose running one the model has left without
// an answer.
export function waitsChat(ref: string): T.ChatThread {
  const at = (ago: number) => new Date(Date.now() - ago).toISOString();
  const night = 9 * 3600_000;
  return {
    agent: ref,
    seq: 6,
    session: { state: 'running', tool: 'claude', options: [], commands: [], turnStartedAt: at(8 * 60_000), quietSince: at(6 * 60_000) },
    items: [
      { id: 'n1', turn: 'n1', kind: 'user', text: 'Restart the dev server and check the page.', createdAt: at(night), updatedAt: at(night),
        result: { state: 'completed', stopReason: 'end_turn', endedAt: at(night - 28_999_000), waits: [{ part: 'permission', ms: 28_666_000 }, { part: 'silent', ms: 312_000 }] } },
      { id: 'n2', turn: 'n1', kind: 'tool', tool: { callId: 'n2', name: 'Bash', title: 'pgrep -f vite | xargs -r kill', kind: 'execute', status: 'completed', command: 'pgrep -f vite | xargs -r kill' }, createdAt: at(night - 4_000), updatedAt: at(night - 28_670_000) },
      { id: 'n3', turn: 'n1', kind: 'assistant', text: 'The dev server is running again, and the page loads.', createdAt: at(night - 28_999_000), updatedAt: at(night - 28_999_000) },
      { id: 'n4', turn: 'n4', kind: 'user', text: 'Now run the tests.', createdAt: at(8 * 60_000), updatedAt: at(8 * 60_000) },
      { id: 'n5', turn: 'n4', kind: 'tool', tool: { callId: 'n5', name: 'Bash', title: 'npm test', kind: 'execute', status: 'completed', command: 'npm test' }, createdAt: at(7 * 60_000), updatedAt: at(6 * 60_000) },
    ],
  };
}

// leadOptions are what Claude Code's adapter offers a lead's chat, for the
// composer's setup chip ("Claude Code · Opus"), its menus and the mode chip.
export function leadOptions(): T.ChatOption[] {
  return [
    { id: 'model', name: 'Model', category: 'model', type: 'select', value: 'opus', choices: [{ value: 'opus', name: 'Opus' }, { value: 'sonnet', name: 'Sonnet' }, { value: 'haiku', name: 'Haiku' }] },
    { id: 'context_window', name: 'Context window', category: 'context_window', type: 'select', value: '200k', choices: [{ value: '200k', name: '200k' }, { value: '1m', name: '1M' }] },
    { id: 'effort', name: 'Effort', category: 'thought_level', type: 'select', value: 'high', choices: [{ value: 'medium', name: 'Medium' }, { value: 'high', name: 'High' }] },
    { id: 'mode', name: 'Mode', category: 'mode', type: 'select', value: 'bypassPermissions', default: 'bypassPermissions', choices: [{ value: 'default', name: 'Ask before edits', kind: 'standard' }, { value: 'acceptEdits', name: 'Accept edits' }, { value: 'bypassPermissions', name: 'Bypass Permissions', kind: 'full_access' }] },
    // AgentBox's own toggle beside the mode (internal/chat/plan.go).
    { id: 'plan', name: 'Plan', category: 'plan', type: 'boolean', value: 'true', choices: [] },
  ];
}

// composerChat is a thread whose composer is in the states ?composer= lists:
// busy (a turn running, its context part used), plan, ask (the mode that
// asks, in place of Bypass Permissions, the chat's default), told (a message
// sent to agent-98 ends it). Without plan or ask, everything is as it is by
// default.
export function composerChat(thread: T.ChatThread, states: string[]): T.ChatThread {
  const options = leadOptions().map((o) => (o.id === 'plan' ? { ...o, value: String(states.includes('plan')) } : o.id === 'mode' && states.includes('ask') ? { ...o, value: 'default' } : o));
  const at = new Date(Date.now() - 60_000).toISOString();
  const told: T.ChatItem = { id: 'told-1', turn: '', kind: 'notice', to: 'agent-98', text: 'Use the new reminders table', createdAt: at, updatedAt: at };
  return {
    ...thread,
    items: states.includes('told') ? [...thread.items, told] : thread.items,
    session: { ...thread.session, options, contextUsed: 84_000, contextSize: 200_000, state: states.includes('busy') ? 'working' : 'ready', turnStartedAt: states.includes('busy') ? new Date(Date.now() - 90_000).toISOString() : undefined },
  };
}

function leadPermissionCard(at: string, outcome = ''): T.ChatItem {
  return {
    id: 'l3',
    turn: 'l1',
    kind: 'notice',
    text: 'agent-94 asks permission to Run the tests: npm test',
    agentPermission: {
      agent: 'agent-94',
      ref: `${PROJECT}/agent-94`,
      ai: 'claude',
      item: 'p94',
      permission: {
        callId: 't1',
        title: 'Run the tests',
        options: [
          { id: 'allow', name: 'Yes', kind: 'allow_once' },
          { id: 'reject', name: 'No', kind: 'reject_once' },
        ],
        ...(outcome ? { outcome } : {}),
      },
      tool: { callId: 't1', kind: 'execute', title: 'Run the tests', status: 'pending', command: 'npm test' },
      ...(outcome ? { dismissed: true } : {}),
    },
    createdAt: at,
    updatedAt: at,
  };
}

// The lead chat's events go on from its thread's seq (1): a gap reloads it.
let devChatSeq = 1;

export function leadChat(): T.ChatThread {
  const at = (ago: number) => new Date(Date.now() - ago).toISOString();
  return {
    agent: `${PROJECT}/lead`,
    seq: 1,
    session: { state: 'idle', tool: 'claude', options: leadOptions(), commands: [] },
    items: [
      {
        id: 'l1',
        turn: 'l1',
        kind: 'user',
        text: 'agent-12 still has its branch unpushed. Get it pushed.',
        result: { state: 'completed', stopReason: 'end_turn', endedAt: at(100_000) },
        createdAt: at(120_000),
        updatedAt: at(120_000),
      },
      {
        id: 'l2',
        turn: 'l1',
        kind: 'assistant',
        text: 'I told agent-12 to push again. If the push fails on GitHub auth it asks you for an account with `request_credential`, and the card shows up here.',
        createdAt: at(110_000),
        updatedAt: at(110_000),
      },
      // An agent's permission request the lead's chat shows as a card, still
      // waiting: what its Dismiss settles (internal/chat/leadpermission.go).
      leadPermissionCard(at(90_000)),
    ],
  };
}

// homeAskChats is the Home chat asking this project's lead something with
// tell_lead, and the lead's answer, as each chat shows them: the question and
// its answer are cards on both sides (a thread from T.HomeProject).
// With byLead, it is the other way round: the lead asks the Home chat to run
// something on the user's computer (message_project send to home), and the
// Home chat answers.
export function homeAskChats(byLead = false): { lead: T.ChatItem[]; home: T.ChatItem[] } {
  const at = (ago: number) => new Date(Date.now() - ago).toISOString();
  const question = byLead
    ? 'Can you run `adb devices` on the user’s computer? agent-12 needs to know whether the phone is attached before it installs the build.'
    : 'Is the fix for the login 500s deployed yet? The user wants to tell the support team.';
  const answer = byLead
    ? 'Ran `adb devices` (you approved it): one device, `R58M12345  device`, a Galaxy S23 over USB. No emulator running.'
    : 'Not yet: agent-12’s PR #81 is green and waiting for review. Once merged it deploys in about 10 minutes.';
  const card = (id: string, project: string, direction: string, kind: string, hop: number, text: string, ago: number): T.ChatItem => ({
    id,
    turn: id,
    kind: 'notice',
    text,
    projectMessage: { project, direction, thread: 'th-home-1', kind, expectsReply: hop === 0, hop },
    createdAt: at(ago),
    updatedAt: at(ago),
  });
  const [ask, hear] = byLead ? (['out', 'in'] as const) : (['in', 'out'] as const);
  const [homeAsk, homeHear] = byLead ? (['in', 'out'] as const) : (['out', 'in'] as const);
  return {
    lead: [card('hq1', '_home', ask, 'sent', 0, question, 60_000), card('hq2', '_home', hear, 'reply', 1, answer, 30_000)],
    home: [card('hh1', PROJECT, homeAsk, 'sent', 0, question, 60_000), card('hh2', PROJECT, homeHear, 'reply', 1, answer, 30_000)],
  };
}

// pairedLeadChats is the project's lead talking with a lead on a paired
// AgentBox (Settings → Other AgentBoxes): Ana's web asks, this lead answers. shareStatus
// is Settings → Other AgentBoxes with Alice's AgentBox paired, whose leads may message
// this project's.
export function pairedLeadChats(): T.ChatItem[] {
  const at = (ago: number) => new Date(Date.now() - ago).toISOString();
  const card = (id: string, direction: string, kind: string, hop: number, text: string, ago: number): T.ChatItem => ({
    id,
    turn: id,
    kind: 'notice',
    text,
    projectMessage: { project: 'peer_3f9a01~web', machine: 'Ana', direction, thread: 'th-paired-1', kind, expectsReply: hop === 0, hop },
    createdAt: at(ago),
    updatedAt: at(ago),
  });
  return [
    card('pl1', 'in', 'message', 0, 'Which date format does `/v1/events` return? web parses it for the activity feed.', 60_000),
    card('pl2', 'out', 'reply', 1, 'RFC 3339 in UTC, e.g. `2026-12-03T14:05:00Z`. It won’t change.', 30_000),
  ];
}

export function pairedShareStatus(): T.ShareStatus {
  const paired = new Date(Date.now() - 5 * 86_400_000).toISOString();
  return {
    name: 'Ana',
    slots: 2,
    ready: true,
    peers: [],
    remotes: [{ id: 'r1a2b3', name: 'Alice', url: 'https://alice-box.trycloudflare.com', paired, projects: 2, machine: true, leadProjects: [PROJECT] }],
  };
}

// agent99Chat is agent-99's session as its info card reads it (model, effort,
// context): nothing it says, since only session.options is read there.
// agent99Goal is a goal AgentBox drives (agent goals), sent back twice so far:
// its typecheck passes, its tests don't yet.
export function agent99Goal(status: string = 'active'): T.AgentGoal {
  return {
    objective: 'The settings page saves, with its tests passing',
    source: 'agentbox',
    status,
    checks: [
      { kind: 'command', command: 'npm --prefix desktop run typecheck', met: true, detail: 'exited 0' },
      { kind: 'command', command: 'npm --prefix desktop test', met: false, detail: 'failed (exit status 1): 2 tests failed' },
    ],
    checked: 2,
    lastUnmet: '`npm --prefix desktop test` exits 0 in your worktree: failed (exit status 1): 2 tests failed',
    budget: 10,
    continuations: 2,
    updatedAt: new Date().toISOString(),
  };
}

export function agent99Chat(): T.ChatThread {
  const at = (ago: number) => new Date(Date.now() - ago * 60_000).toISOString();
  const goal = agent99Goal();
  const fresh: T.AgentGoal = { ...goal, checks: goal.checks!.map((c) => ({ kind: c.kind, command: c.command })), checked: 0, continuations: 0, lastUnmet: undefined };
  return {
    agent: `${PROJECT}/agent-99`,
    seq: 1,
    session: {
      state: 'working',
      tool: 'claude',
      options: [
        { id: 'model', name: 'Model', category: 'model', type: 'select', value: 'claude-sonnet-5', choices: [{ value: 'claude-sonnet-5', name: 'Sonnet' }] },
        { id: 'effort', name: 'Effort', category: 'thought_level', type: 'select', value: 'high', choices: [{ value: 'high', name: 'High' }] },
      ],
      commands: [],
      contextUsed: 84_000,
      contextSize: 200_000,
    },
    items: [
      { id: 'g1', turn: '', kind: 'goal', text: `Goal set: ${goal.objective}`, goal: fresh, createdAt: at(30), updatedAt: at(30) },
      { id: 'u1', turn: 'u1', kind: 'user', text: 'Open a PR that fixes the flaky settings test, and get its CI green.', result: { state: 'completed', endedAt: at(21) }, createdAt: at(30), updatedAt: at(21) },
      { id: 'a1', turn: 'u1', kind: 'assistant', text: 'Opened #78 with the fix. CI is running.', createdAt: at(21), updatedAt: at(21) },
      { id: 'g2', turn: 'u1', kind: 'goal', text: `Goal not met yet: ${goal.lastUnmet}`, goal, createdAt: at(20), updatedAt: at(4) },
      { id: 'u2', turn: 'u2', kind: 'user', hidden: true, text: "[AgentBox: your goal isn't met yet…]", createdAt: at(4), updatedAt: at(4) },
      { id: 'a2', turn: 'u2', kind: 'assistant', text: 'The e2e job fails on a timezone assumption; fixing it now.', streaming: true, createdAt: at(3), updatedAt: at(1) },
    ],
  };
}

// figures is the four token counters a report, an agent or a model carries,
// plus their total and the AI tool's cost estimate — every ledger fixture
// below is built from these, with its own avgTPS beside them (T.TokenCounts
// itself has no avgTPS: each container that embeds it adds its own).
function figures(input: number, output: number, cacheRead: number, cacheWrite: number, costUSD: number) {
  return { input, output, cacheRead, cacheWrite, total: input + output + cacheRead + cacheWrite, costUSD };
}

// sumModels adds a set of models' figures together, for the agent (or
// report) row that carries all of them: cost and tokens add up; avgTPS is
// weighted by each model's own output, the way summing output-over-seconds
// and only then dividing would come out.
function sumModels(models: (T.ModelTokens | T.AgentTokens)[]) {
  const totals = models.reduce(
    (sum, m) => ({ input: sum.input + m.input, output: sum.output + m.output, cacheRead: sum.cacheRead + m.cacheRead, cacheWrite: sum.cacheWrite + m.cacheWrite, costUSD: sum.costUSD + m.costUSD }),
    { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, costUSD: 0 },
  );
  const outputSum = models.reduce((sum, m) => sum + m.output, 0) || 1;
  const avgTPS = models.reduce((sum, m) => sum + (m.avgTPS ?? 0) * m.output, 0) / outputSum;
  return { ...figures(totals.input, totals.output, totals.cacheRead, totals.cacheWrite, totals.costUSD), avgTPS };
}

// agent99Models and agent04Models are what each agent spent, split by model:
// a subagent on a cheaper model shows up as its own line (Claude Code bills it
// to the turn that started it), each with its own average tokens per second.
const agent99Models: T.ModelTokens[] = [
  { model: 'claude-sonnet-5', avgTPS: 68.2, ...figures(40_000, 180_000, 3_200_000, 120_000, 11.4) },
  { model: 'claude-haiku-4-5', avgTPS: 142.1, ...figures(5_000, 20_000, 150_000, 8_000, 0.4) },
];
const agent04Models: T.ModelTokens[] = [{ model: 'claude-opus-5', avgTPS: 31.5, ...figures(22_000, 60_000, 900_000, 30_000, 6.9) }];

// agentTokens builds one agent's row of a report from its models, the way
// the daemon sums the ledger's rows into internal/api.AgentTokens.
function agentTokens(agent: string, title: string, turns: number, maxContext: number, lastAgo: number, models: T.ModelTokens[]): T.AgentTokens {
  return { project: PROJECT, agent, ref: `${PROJECT}/${agent}`, ai: 'claude', title, exists: true, turns, maxContext, lastAt: new Date(Date.now() - lastAgo).toISOString(), ...sumModels(models), models };
}

// agent99Tokens is agent-99's line of the ledger alone, for its info card's
// average TPS and spend so far (?open=agent-99, its Settings → AI tool).
export function agent99Tokens(): T.TokenReport {
  const agent = agentTokens('agent-99', 'PR agent', 42, 3_540_000, 90_000, agent99Models);
  return { until: new Date().toISOString(), ...sumModels([agent]), agents: [agent], buckets: [], bucketSeconds: 3600 };
}

// tokenBuckets makes n buckets, step seconds apart ending now, each ramping
// output up and cost with it, and a slower turn or two (lower avgTPS) midway —
// enough shape for the spend-over-time chart's bars and tooltips to differ,
// without claiming to be a real trace.
function tokenBuckets(n: number, step: number): T.TokenBucket[] {
  // slots() (TokensPanel.tsx) looks a bucket up by its start floored to a
  // step-sized boundary since the epoch, the way the daemon's own bucketing
  // does it (at / w) * w: a start off that grid, however close, is one
  // slots() never finds, and the chart draws every column empty.
  const stepMs = step * 1000;
  const lastStart = Math.floor(Date.now() / stepMs) * stepMs;
  return Array.from({ length: n }, (_, i) => {
    const output = 6_000 + i * 2_400 + (i % 3 === 0 ? 3_000 : 0);
    const total = Math.round(output * 4.6);
    const avgTPS = i === 3 || i === 4 ? 28 : 55 + i * 4;
    return { start: new Date(lastStart - (n - 1 - i) * stepMs).toISOString(), avgTPS, ...figures(Math.round(total * 0.02), output, Math.round(total * 0.87), Math.round(total * 0.08), total * 0.0000038) };
  });
}

// projectTokenReport is the project's whole ledger (?tokens=1, the project's
// Settings → Tokens): two agents on different models, each with its own average
// TPS, and buckets across a five-hour window for the chart.
export function projectTokenReport(): T.TokenReport {
  const agents = [agentTokens('agent-99', 'PR agent', 42, 3_540_000, 90_000, agent99Models), agentTokens('agent-04', 'Fix the agent rail overflowing on wide content', 18, 1_012_000, 40 * 60_000, agent04Models)];
  const buckets = tokenBuckets(8, 2_250); // 8 columns, 37.5 minutes apart: a five-hour window
  const since = new Date(Date.now() - 5 * 3_600_000).toISOString();
  return { until: new Date().toISOString(), since, ...sumModels(agents), agents, buckets, bucketSeconds: 2_250 };
}

// agent99Turns is agent-99's ledger itself, newest first, for the recent-turns
// table under its info's "By model": a mix of turns and one background
// result (no duration, so no TPS of its own).
function agent99Turns(): T.TokenTurn[] {
  const at = (ago: number) => new Date(Date.now() - ago).toISOString();
  const turn = (ago: number, model: string, output: number, generationMS: number, context: number): T.TokenTurn => ({
    project: PROJECT,
    agent: 'agent-99',
    ai: 'claude',
    kind: 'turn',
    model,
    at: at(ago),
    context,
    generationMS,
    ...figures(4_000, output, 380_000, 12_000, output * 0.00002),
  });
  return [
    turn(2 * 60_000, 'claude-sonnet-5', 6_200, 88_000, 950_000),
    turn(9 * 60_000, 'claude-haiku-4-5', 3_100, 22_000, 940_000),
    { ...turn(18 * 60_000, 'claude-sonnet-5', 0, 0, 900_000), kind: 'background', output: 0, input: 0, cacheRead: 0, cacheWrite: 0, total: 0, generationMS: 0 },
    turn(34 * 60_000, 'claude-sonnet-5', 5_400, 79_000, 880_000),
  ];
}

// devState is what the dev bridge serves for the projects and the stored
// accounts, and what picking a project's GitHub account or renaming one
// changes, so a scenario that refetches them after a change (?github=1) sees
// what the daemon would have answered.
// patchDevAgent changes an agent as the dev bridge answers it, for a
// preview that plays out what the daemon would do (dev/review.tsx).
export function patchDevAgent(ref: string, over: Partial<T.Agent>): void {
  devState.agents = devState.agents?.map((a) => (a.ref === ref ? { ...a, ...over } : a));
}

// addDevAgent adds an agent to what the dev bridge answers, as a create does
// (dev/issues.ts's hand-off).
export function addDevAgent(agent: T.Agent): void {
  devState.agents = [agent, ...(devState.agents ?? [])];
}

// dropDevAgent removes an agent from what the dev bridge answers, as a
// destroy does (preview.tsx's &destroy=).
export function dropDevAgent(ref: string): void {
  devState.agents = devState.agents?.filter((a) => a.ref !== ref);
}

const devState: {
  projects: T.Project[];
  // Settings → AI accounts' profiles (AccountProfiles).
  accountProfiles?: T.AccountProfile[];
  media?: T.MediaItem[];
  // Recordings' steps and idle stretches, by media ID, as the daemon cuts
  // them (GET /v1/media/{id}/steps); one with none answers 404, as an older
  // daemon does.
  mediaSteps?: Record<string, T.MediaSteps>;
  // The ?notify= scenarios' bell history and all-projects media (notifications.tsx).
  notifications?: T.Notification[];
  allMedia?: T.MediaItem[];
  auth?: T.AuthStatus;
  jobLog?: string;
  job?: T.Job;
  // The AI tools in AgentBox's machine (GET /v1/tools/installs): every one
  // installed unless a first run before its login says otherwise.
  toolInstalls?: T.ToolInstall[];
  setup?: T.SetupStatus;
  cli?: unknown;
  memoryUsage?: T.MemoryUsage;
  cpuUsage?: T.CPUUsage;
  diskUsage?: T.DiskUsage;
  homeDisk?: T.VMHomeDisk;
  agents?: T.Agent[];
  vmPower?: VMPower | null;
  hostSetup?: HostSetupStatus;
  migration?: VMMigration;
  update?: T.UpdateStatus;
  appVersion?: string;
  staleDaemon?: { daemon: string; app: string; jobs: number };
  restartHold?: T.RestartHold;
} = { projects: [] };

// seedQueryClient primes every query AgentRail and Sidebar read, at
// staleTime: Infinity (set by the caller's QueryClient), so nothing refetches
// through the stub bridge below.
export function seedQueryClient(queryClient: QueryClient, data: FixtureData): void {
  seeded = queryClient;
  devState.projects = structuredClone(data.projects);
  queryClient.setQueryData(['agents'], data.agents);
  devState.agents = data.agents;
  queryClient.setQueryData(['usage'], { host: { cpu: 0, cores: 1, memUsed: 0, memTotal: 0, poolUsed: 0, poolTotal: 0, diskRead: 0, diskWrite: 0 }, agents: [] });
  queryClient.setQueryData(['fleet', PROJECT], data.fleet);
  queryClient.setQueryData(['agentEvents', PROJECT], data.events);
  queryClient.setQueryData(['questions', PROJECT], data.questions);
  queryClient.setQueryData(['chat', `${PROJECT}/lead`], leadChat());
  // What the session's own agents said last, for their cards above the
  // composer (components/chat/SessionAgents.tsx).
  for (const [name, said, state] of [
    ['agent-39', 'Paginated the reminders page: 25 a page, with the cursor in the URL. PR #402 is green.', 'ready'],
    ['agent-96', 'The rail wraps long branch names now; checking the 480px preview next.', 'running'],
    ['agent-99', 'Opened #405. Waiting on CI before asking for review.', 'running'],
  ] as const) {
    const at = new Date(Date.now() - 90_000).toISOString();
    queryClient.setQueryData<T.ChatThread>(['chat', `${PROJECT}/${name}`], {
      agent: `${PROJECT}/${name}`,
      seq: 1,
      session: { state, tool: 'claude', options: [], commands: [] } as unknown as T.ChatSession,
      items: [
        { id: `${name}-u`, turn: `${name}-u`, kind: 'user', text: 'Carry on with the task.', createdAt: at, updatedAt: at, ...(state === 'ready' && { result: { state: 'completed', stopReason: 'end_turn', endedAt: at } }) },
        { id: `${name}-a`, turn: `${name}-u`, kind: 'assistant', text: said, createdAt: at, updatedAt: at },
      ],
    });
  }
  // The composer's slash menu reads them; the dev bridge's {} isn't a list.
  queryClient.setQueryData(['skills', PROJECT], []);
  queryClient.setQueryData(['chat', `${PROJECT}/agent-99`], agent99Chat());
  queryClient.setQueryData(['chat', `${PROJECT}/agent-41`], awaitingChat());
  queryClient.setQueryData(['chat', `${PROJECT}/agent-97`], untrackedChat());
  queryClient.setQueryData(['tokens', PROJECT, 'agent-99', 'all'], agent99Tokens());
  // Every agent's disk, as the info card asks for it: the machine's root disk
  // and the worktree, apart from agent-92, whose machine is gone, so Incus has
  // no volume to measure.
  data.agents.forEach((a, i) => {
    const machine = a.ref === `${PROJECT}/agent-92` ? undefined : (3.2 + i * 0.7) * 1024 ** 3;
    queryClient.setQueryData(['agentDisk', a.ref], { machine, worktree: (180 + i * 37) * 1024 ** 2, measuredAt: new Date().toISOString() } satisfies T.AgentDisk);
  });
  // What each agent's AI tool runs on, read from its process: Claude Code on the
  // work account, except agent-99, which a project ANTHROPIC_API_KEY reached
  // (as before this fix), Codex and OpenCode on their own sign-in, and the
  // stopped ones not running.
  const credentials = data.agents
    .filter((a) => a.ai === 'claude' || a.ai === 'codex' || a.ai === 'opencode')
    .map((a): T.ToolCredential => {
      const running = a.state === 'running';
      if (!running) return { agent: a.ref, tool: a.ai, running };
      if (a.ref === `${PROJECT}/agent-99`) return { agent: a.ref, tool: a.ai, running, variable: 'ANTHROPIC_API_KEY', account: 'work', others: ['ANTHROPIC_BASE_URL'] };
      if (a.ai === 'claude') return { agent: a.ref, tool: a.ai, running, variable: 'CLAUDE_CODE_OAUTH_TOKEN', account: 'work' };
      return { agent: a.ref, tool: a.ai, running };
    });
  credentials.forEach((c) => queryClient.setQueryData(['toolCredential', c.agent], c));
  queryClient.setQueryData(['toolCredentials', PROJECT], credentials);
  const agent99Recent = agentTokens('agent-99', 'PR agent', 6, 3_540_000, 90_000, [{ model: 'claude-sonnet-5', avgTPS: 71.8, ...figures(6_000, 26_000, 480_000, 18_000, 1.6) }]);
  queryClient.setQueryData(['tokens', PROJECT, 'agent-99', '5h'], { until: new Date().toISOString(), since: new Date(Date.now() - 5 * 3_600_000).toISOString(), ...sumModels([agent99Recent]), agents: [agent99Recent], buckets: [], bucketSeconds: 600 } satisfies T.TokenReport);
  queryClient.setQueryData(['tokens', PROJECT, '5h'], projectTokenReport());
  queryClient.setQueryData(['tokenTurns', PROJECT, 'agent-99', '', 15], agent99Turns());
  queryClient.setQueryData(['projectChat', PROJECT], { project: PROJECT, ref: `${PROJECT}/lead`, started: true, chat: 'running' } satisfies T.ProjectChat);
  // Its chat's sessions (lib/sessions.ts): the one it always had, and one
  // opened on an incident, which has said something since it was last seen.
  queryClient.setQueryData(['leadSessions', PROJECT], devSessions(PROJECT));
  queryClient.setQueryData(['projectChat', PROJECT, 'main'], { project: PROJECT, session: 'main', ref: `${PROJECT}/lead`, started: true, chat: 'running' } satisfies T.ProjectChat);
  queryClient.setQueryData(['projectChat', PROJECT, 'prod-login-500s'], { project: PROJECT, session: 'prod-login-500s', ref: `${PROJECT}/lead.prod-login-500s`, started: true, chat: 'ready' } satisfies T.ProjectChat);
  // The closed session's conversation, read in History.
  {
    const ref = `${PROJECT}/lead.release-notes`;
    const at = new Date(Date.now() - 3 * 86_400_000).toISOString();
    const said = (id: string, kind: T.ChatItem['kind'], text: string): T.ChatItem => ({ id, turn: 't1', kind, text, createdAt: at, updatedAt: at });
    queryClient.setQueryData(['chat', ref], {
      ...leadChat(),
      agent: ref,
      session: { ...leadChat().session, state: 'off' },
      items: [said('rn-1', 'user', 'Draft the release notes for v0.17.'), said('rn-2', 'assistant', 'The changelog leads with the session cookie fix.')],
    } satisfies T.ChatThread);
  }
  queryClient.setQueryData(['projects'], data.projects);
  queryClient.setQueryData(['sections'], data.sections);
  queryClient.setQueryData(['jobs'], []);
  queryClient.setQueryData(['setup'], { ready: true });
  queryClient.setQueryData(['target'], { kind: 'local' });
  queryClient.setQueryData(['hubs'], []);
  // ?server=team: the server's own view of them, every one on its pool, and
  // the environment the switcher starts on (dev/server.ts).
  if (devHubs.length > 0) queryClient.removeQueries({ queryKey: ['hubs'] });
  if (devServerInfo) {
    queryClient.removeQueries({ queryKey: ['target'] });
    queryClient.removeQueries({ queryKey: ['hubs'] });
    queryClient.removeQueries({ queryKey: ['setup'] });
    queryClient.setQueryData(['projects'], data.projects.map(serverPlaced));
    queryClient.setQueryData(['agents'], (data.agents ?? []).map(serverPlaced));
  }
  devState.auth = {
    claude: true,
    codex: true,
    opencode: false,
    cursor: false,
    gemini: false,
    copilot: false,
    claudeAccounts: [],
    codexAccounts: [],
    openCodeAccounts: [],
    cursorAccounts: [],
    geminiAccounts: [],
    copilotAccounts: [],
    github: true,
    gitlabHosts: [{ host: "gitlab.com", login: "leciric", savedAt: "2026-12-16T10:00:00Z" }],
    githubAccounts: [
      { name: 'default', default: true, savedAt: new Date().toISOString(), login: 'leciric-work' },
      { name: 'personal-account-with-a-long-name', default: false, savedAt: new Date().toISOString(), login: 'a-github-login-that-is-long-too' },
    ],
  } satisfies T.AuthStatus;
  queryClient.setQueryData(['auth'], devState.auth);
}

// What each running agent holds and uses, for the stop-agents job's result:
// a made-up figure per agent, largest for the ones working.
function agentFootprint(a: T.Agent, i: number): { memory: number; cpu: number } {
  const GiB = 1024 ** 3;
  if (a.state === 'paused') return { memory: 5.5 * GiB, cpu: 0 };
  return a.chat === 'running' ? { memory: (2.4 + (i % 3) * 0.9) * GiB, cpu: 60 + (i % 4) * 35 } : { memory: (0.9 + (i % 2) * 0.4) * GiB, cpu: 3 };
}

// stopAgentsResult is what the daemon's stop-agents job would answer for
// refs, out of agents as they were before it.
export function stopAgentsResult(agents: T.Agent[], refs: string[]): T.StopAgentsResult {
  const GiB = 1024 ** 3;
  const stopped = agents
    .map((a, i) => ({ a, ...agentFootprint(a, i) }))
    .filter(({ a }) => refs.includes(a.ref))
    .map(({ a, memory, cpu }): T.StoppedAgent => ({ ref: a.ref, title: a.title, memory, cpu, working: a.chat === 'running' }))
    .sort((x, y) => y.memory - x.memory);
  const freedMemory = stopped.reduce((n, a) => n + a.memory, 0);
  const freedCPU = stopped.reduce((n, a) => n + a.cpu, 0);
  return { stopped, freedMemory, freedCPU, hostMemoryBefore: 9 * GiB + freedMemory, hostMemoryAfter: 9.4 * GiB };
}

// stopAgents plays the daemon's stop-agents job: a job whose agents stop one
// after another, then its result, so the preview's Free resources runs
// start to finish against it.
function stopAgents(refs: string[]) {
  const before = devState.agents ?? [];
  const job: T.Job = { id: 'stop-agents-1', kind: 'stop-agents', target: `${refs.length} agents`, status: 'running', createdAt: new Date().toISOString() };
  devState.job = job;
  devState.jobLog = '';
  refs.forEach((ref, i) => {
    setTimeout(() => {
      devState.agents = (devState.agents ?? []).map((a) => (a.ref === ref ? { ...a, state: 'stopped', chat: 'off' } : a));
      devState.jobLog += `Stopped ${ref}\n`;
    }, 600 * (i + 1));
  });
  setTimeout(
    () => {
      devState.job = { ...job, status: 'succeeded', result: stopAgentsResult(before, refs), finishedAt: new Date().toISOString() };
    },
    600 * (refs.length + 1),
  );
  return { status: 202, body: JSON.stringify(job), contentType: 'application/json' };
}

// seedPower is the top bar's resource controls (?power=): in host mode with
// agents running (host) or with every one stopped by Free resources and
// Start to bring them back (host-start); or in VM mode with the VM in a
// state: running, paused, off, starting or stopping; or on Windows with
// AgentBox's WSL distro running or stopped (wsl-running, wsl-off). tight puts
// the VM's memory (or the host's) past the top bar's 85%; near puts the Claude
// account's five-hour window at 92%.
export function seedPower(queryClient: QueryClient, power: string, { tight = false, near = false } = {}): void {
  const GiB = 1024 ** 3;
  queryClient.setQueryData(['usage'], { host: { cpu: 38, cores: 16, memUsed: (tight ? 29 : 21) * GiB, memTotal: 32 * GiB, poolUsed: 0, poolTotal: 0, diskRead: 0, diskWrite: 0 }, agents: [] });
  queryClient.setQueryData(['claudeLimits'], claudeLimits(near));
  localStorage.removeItem('agentbox.freed');
  if (power === 'host') {
    devState.vmPower = null;
    return;
  }
  if (power === 'host-start') {
    devState.vmPower = null;
    const agents = (devState.agents ?? []).map((a) => (a.state === 'running' || a.state === 'paused' ? { ...a, state: 'stopped', chat: 'off' } : a));
    localStorage.setItem('agentbox.freed', JSON.stringify(freeTargets(devState.agents ?? []).map((t) => t.ref)));
    devState.agents = agents;
    queryClient.setQueryData(['agents'], agents);
    return;
  }
  const wsl = power.startsWith('wsl-');
  const state = power.replace(/^wsl-/, '') as VMPowerState;
  const up = state !== 'off' && state !== 'starting';
  const pool = { size: 100 * GiB, allocated: Math.round(18.4 * GiB) };
  const root = { size: 20 * GiB, allocated: Math.round(5.8 * GiB) };
  const disk: T.VMDisk = { size: pool.size + root.size, allocated: pool.allocated + root.allocated, pool, root, hostFree: 310 * GiB };
  devState.vmPower = wsl
    ? { state, memoryUsed: up ? (tight ? 14.5 : 6.5) * GiB : 0, memoryGranted: up ? 16 * GiB : 0, memoryCap: up ? 16 * GiB : 0, cpus: up ? 8 : 0, driver: 'wsl' }
    : {
        state,
        memoryUsed: up ? (tight ? 21.9 : 11.3) * GiB : 0,
        memoryGranted: up ? (tight ? 23 : 16) * GiB : 0,
        memoryResident: up ? (tight ? 22.8 : 15.3) * GiB : 0,
        memoryHostCache: up ? 1.4 * GiB : 0,
        memoryCap: 24 * GiB,
        cpus: 12,
        ...(up ? { disk, hostFree: disk.hostFree } : {}),
      };
  if (state === 'off') {
    const agents = (devState.agents ?? []).map((a) => (a.state === 'running' || a.state === 'paused' ? { ...a, state: 'stopped', chat: 'off' } : a));
    localStorage.setItem('agentbox.freed', JSON.stringify(freeTargets(devState.agents ?? []).map((t) => t.ref)));
    devState.agents = agents;
    queryClient.setQueryData(['agents'], agents);
  }
  queryClient.setQueryData(['vmPower'], devState.vmPower);
}

// seedAccountUsage is Settings → AI accounts with an account of every tool
// and their usage (?accounts=1): Claude's personal and work with readings
// (claudeLimits) and a new one with none yet, Codex's openai at 81% of its
// five hours and a second one no chat has used, and OpenCode and Cursor,
// which report no limits.
export function seedAccountUsage(queryClient: QueryClient): void {
  const at = (minutes: number) => new Date(Date.now() + minutes * 60_000).toISOString();
  const tool = (tool: string, name: string, isDefault: boolean, extra: Partial<T.ToolAccount> = {}): T.ToolAccount => ({ tool, name, default: isDefault, savedAt: at(-3 * 24 * 60), ...extra });
  devState.auth = {
    ...devState.auth!,
    claude: true,
    codex: true,
    opencode: true,
    cursor: true,
    claudeAccounts: [
      { name: 'personal', default: true, savedAt: at(-30 * 24 * 60), valid: 'valid' },
      { name: 'work', default: false, savedAt: at(-9 * 24 * 60), valid: 'valid' },
      { name: 'new-laptop', default: false, savedAt: at(-20) },
    ],
    codexAccounts: [tool('codex', 'openai', true, { kind: 'chatgpt', email: 'dev@example.com' }), tool('codex', 'api', false, { kind: 'apikey' })],
    openCodeAccounts: [tool('opencode', 'default', true, { provider: 'anthropic', kind: 'apikey' })],
    cursorAccounts: [tool('cursor', 'default', true, { kind: 'apikey' })],
  };
  queryClient.setQueryData(['auth'], devState.auth);
  queryClient.setQueryData(['claudeLimits'], claudeLimits());
  queryClient.setQueryData<T.ClaudeLimit[]>(['codexLimits'], [
    {
      tool: 'codex',
      account: 'openai',
      default: true,
      at: at(-12),
      status: 'allowed',
      windows: [
        { name: 'five_hour', label: '5-hour', utilization: 0.81, resetsAt: at(58) },
        { name: 'seven_day', label: 'Weekly', utilization: 0.34, resetsAt: at(4 * 24 * 60) },
      ],
    },
  ]);
}

// claudeLimits is two Claude accounts' latest readings: the default
// "personal", its five-hour window a third used (near: 92%, 47 minutes to
// go) and its week a fifth; and "work".
export function claudeLimits(near = false): T.ClaudeLimit[] {
  const at = (minutes: number) => new Date(Date.now() + minutes * 60_000).toISOString();
  return [
    {
      account: 'personal',
      default: true,
      at: at(-2),
      status: 'allowed',
      windows: [
        { name: 'five_hour', label: '5-hour', utilization: near ? 0.92 : 0.38, resetsAt: at(near ? 47 : 192) },
        { name: 'seven_day', label: 'Weekly', utilization: near ? 0.71 : 0.22, resetsAt: at(near ? 27 * 60 : 102 * 60) },
      ],
    },
    {
      account: 'work',
      default: false,
      at: at(-40),
      status: 'allowed',
      windows: [
        { name: 'five_hour', label: '5-hour', utilization: 0.12, resetsAt: at(130) },
        { name: 'seven_day', label: 'Weekly', utilization: 0.4, resetsAt: at(50 * 60) },
      ],
    },
  ];
}

// freeRun is a Free resources in one of its phases (?free=), against the
// fixtures' agents: part-way through stopping them, or done — in VM mode
// once the VM is off too.
export function freeRun(queryClient: QueryClient, phase: string): FreeRun {
  const agents = devState.agents ?? [];
  const targets = freeTargets(agents);
  const vmBefore = devState.vmPower ?? null;
  if (phase === 'progress') {
    const done = new Set(targets.slice(0, 5).map((t) => t.ref));
    devState.agents = agents.map((a) => (done.has(a.ref) ? { ...a, state: 'stopped' } : a));
    queryClient.setQueryData(['agents'], devState.agents);
    return { phase: 'stopping', targets, vmBefore };
  }
  if (phase === 'error') return { phase: 'error', targets, vmBefore, error: "Couldn't reach the daemon: connect ENOENT /home/you/.local/share/agentbox/run/agentbox.sock" };
  const result = stopAgentsResult(
    agents,
    targets.map((t) => t.ref),
  );
  if (phase === 'partial') {
    const [failed, ...rest] = result.stopped;
    return {
      phase: 'done',
      targets,
      vmBefore: null,
      result: {
        ...result,
        stopped: rest,
        freedMemory: result.freedMemory - failed.memory,
        failed: [{ ref: failed.ref, title: failed.title, error: 'Failed to stop instance: the instance is busy (operation 4f1c… is still running)' }],
      },
    };
  }
  return { phase: 'done', targets, vmBefore, result, vmStopped: !!vmBefore };
}

// fakeVM prints what `agentbox vm resize` prints, a line at a time, so the
// preview shows a resize in progress and after.
function fakeVM() {
  const listeners = new Set<(text: string) => void>();
  const swapListeners = new Set<(text: string) => void>();
  const krunkitListeners = new Set<(text: string) => void>();
  return {
    onSwapOutput: (fn: (text: string) => void) => {
      swapListeners.add(fn);
      return () => swapListeners.delete(fn);
    },
    onOutput: (fn: (text: string) => void) => {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    // `agentbox vm krunkit --remake --yes` against ?mac='s VM: Homebrew, the
    // delete and the new VM, a line at a time, ending with a krunkit VM.
    onKrunkitOutput: (fn: (text: string) => void) => {
      krunkitListeners.add(fn);
      return () => krunkitListeners.delete(fn);
    },
    remakeWithKrunkit: async () => {
      const vm = devState.hostSetup?.vm;
      if (!vm) throw new Error('krunkit runs only on a Mac');
      const brew = vm.krunkit?.brew ? (vm.krunkit.missing === 'driver' ? ['$ brew upgrade lima\n', '==> Upgrading lima 1.2.0 -> 2.2.1\n'] : ['$ brew tap slp/krun\n', '$ brew trust slp/krun\n', '$ brew install krunkit\n', '==> Pouring krunkit--1.3.2.arm64_tahoe.bottle.tar.gz\n']) : [];
      const lines = [
        '$ agentbox vm krunkit --remake --yes\n',
        ...brew,
        '==> krunkit is installed: a VM made now is made with it\n',
        "==> Deleting the VM (Apple's Virtualization framework), and every agent's machine in it\n",
        '==> Making the VM with krunkit, so it gives the memory it stops using back to your Mac, and has a GPU for agents\n',
        '==> Setting AgentBox up in the VM\n',
      ];
      for (const line of lines) {
        await new Promise((resolve) => setTimeout(resolve, 500));
        for (const fn of krunkitListeners) fn(line);
      }
      devState.hostSetup = { ...devState.hostSetup!, vm: { ...vm, vmType: 'krunkit', krunkit: undefined } };
      defaultsSettings = { ...defaultsSettings, vmGPU: { kind: '', node: '', setup: 'available', reason: "the VM's kernel has no GPU driver yet: turning GPU for agents on installs one" } };
    },
    resize: async (cpus: number, memory: string, restart?: boolean, disk?: string) => {
      // On Linux (?chv=), the Cloud Hypervisor VM changes while it runs.
      const chv = devState.hostSetup?.chv;
      if (chv) {
        const GiB = 1024 ** 3;
        const pool = disk ? parseFloat(disk) * GiB : chv.disk.pool.size;
        const size = `${cpus} CPUs, a memory cap of ${memory} and a ${pool / GiB}GiB disk`;
        const flags = `--cpus ${cpus} --memory-cap ${memory}${disk ? ` --disk ${disk}` : ''}`;
        const lines = restart
          ? [
              `$ agentbox vm resize ${flags} --restart\n`,
              `==> Restarting AgentBox's VM to give it ${size}: every agent in it stops\n`,
              "AgentBox's VM is off (1.6s).\n",
              "AgentBox's VM is up (6.3s).\n",
              '==> Starting the daemon\n',
              `AgentBox's VM has ${size} now.\n`,
            ]
          : [
              `$ agentbox vm resize ${flags}\n`,
              `==> Giving AgentBox's VM ${size}, while it runs\n`,
              '==> Starting the daemon\n',
              `AgentBox's VM has ${size} now, and every agent kept running.\n`,
            ];
        for (const line of lines) {
          await new Promise((resolve) => setTimeout(resolve, 350));
          for (const fn of listeners) fn(line);
        }
        const room = { minCpus: 1, maxCpus: 16, minMemory: 4 * GiB, maxMemory: 32 * GiB, minDisk: pool, maxDisk: 16384 * GiB };
        devState.hostSetup = {
          ...devState.hostSetup!,
          chv: {
            ...chv,
            cpus,
            memory: { ...chv.memory, cap: parseFloat(memory) * GiB },
            disk: {
              ...chv.disk,
              pool: { ...chv.disk.pool, size: pool },
              size: chv.disk.size - chv.disk.pool.size + pool,
            },
            limits: { ...chv.limits!, minDisk: pool },
            live: room,
          },
        };
        return;
      }
      const lines = [
        `$ agentbox vm resize --cpus ${cpus} --memory ${memory}\n`,
        '==> Stopping AgentBox\'s VM, and every agent in it\n',
        'INFO[0000] Sending SIGINT to hostagent process\n',
        'INFO[0004] [hostagent] Shutting down VZ\n',
        `==> Giving the VM ${cpus} CPUs and ${memory} of memory\n`,
        'INFO[0000] Instance `agentbox` configuration edited\n',
        "==> Starting AgentBox's VM (agentbox)\n",
        'INFO[0012] READY. Run `limactl shell agentbox` to open the shell.\n',
        '==> Starting the daemon\n',
        'agentbox daemon started (pid 812)\n',
      ];
      for (const line of lines) {
        await new Promise((resolve) => setTimeout(resolve, 450));
        for (const fn of listeners) fn(line);
      }
    },
    // `agentbox vm swap off`, against ?chv='s VM: an earlier release's
    // swapfile taken away in a moment, while it runs.
    swapOff: async () => {
      const chv = devState.hostSetup?.chv;
      if (!chv) throw new Error('AgentBox is not in VM mode');
      if (chv.state !== 'running') throw new Error("AgentBox's VM is off: start it (agentbox vm start), then change its swap");
      for (const line of ['$ agentbox vm swap off\n', "==> Turning AgentBox's VM's swap off\n", '    (took 0.4s)\n', "AgentBox's VM has no swap now.\n"]) {
        await new Promise((resolve) => setTimeout(resolve, 300));
        for (const fn of swapListeners) fn(line);
      }
      devState.hostSetup = { ...devState.hostSetup!, chv: { ...chv, swap: { size: 0, total: 0, used: 0 } } };
    },
    // The ?power= scenarios' VM (seedPower): each action takes a moment in
    // its transition, the way `agentbox vm start` and friends do.
    power: async () => devState.vmPower ?? null,
    disk: async () => (devState.vmPower ? (devState.homeDisk ?? null) : null),
    act: async (action: VMPowerAction) => {
      const vm = devState.vmPower;
      if (!vm) throw new Error('AgentBox is not in VM mode');
      const transition = { start: 'starting', pause: 'pausing', resume: 'resuming', stop: 'stopping' } as const;
      devState.vmPower = { ...vm, state: transition[action] };
      await new Promise((resolve) => setTimeout(resolve, action === 'pause' || action === 'resume' ? 700 : 1800));
      const GiB = 1024 ** 3;
      devState.vmPower =
        action === 'stop'
          ? { ...vm, state: 'off', memoryUsed: 0, memoryGranted: 0 }
          : action === 'pause'
            ? { ...vm, state: 'paused' }
            : vm.driver === 'wsl'
              ? { ...vm, state: 'running', memoryGranted: 16 * GiB, memoryCap: 16 * GiB, memoryUsed: 2.4 * GiB, cpus: 8 }
              : { ...vm, state: 'running', memoryGranted: vm.memoryGranted || 8 * GiB, memoryUsed: vm.memoryUsed || 3.1 * GiB };
      // The restarted VM has its GPU (?gpu=old|hostrestart|restart).
      if (action === 'start' && defaultsSettings.vmGPU.setup !== 'failed' && (defaultsSettings.vmGPU.kind === 'host' || defaultsSettings.vmGPU.setup === 'restart')) {
        defaultsSettings = { ...defaultsSettings, vmGPU: { kind: 'render', node: '/dev/dri/renderD128', setup: '', reason: '' } };
      }
      return devState.vmPower;
    },
  };
}

// defaultsSettings are Settings for the ?defaults=1 scenario: an account whose
// menu has Opus, Sonnet and Haiku, agents on Sonnet at 1M and the lead left on
// Claude Code's own default. The dev bridge answers PATCH /v1/settings against
// it, refusing Haiku at 1M the way the daemon does.
let defaultsSettings = {
  defaultClaudeModel: 'sonnet',
  defaultAgentContextWindow: '1000000',
  enforceAgentDefaults: false,
  defaultLeadModel: '',
  defaultLeadContextWindow: '',
  cloneFolder: '/home/you/src',
  defaultLeadEffort: '',
  defaultLeadMode: '',
  language: new URLSearchParams(location.search).get('lang') ?? 'en-US',
  timezone: 'Europe/Lisbon',
  mediaRetention: '1d',
  claudeModelChoices: [
    { value: 'default', name: 'Default (recommended)', description: 'Opus 5.5 with 1M context' },
    { value: 'sonnet', name: 'Sonnet', description: 'Sonnet 5 for everyday tasks' },
    { value: 'haiku', name: 'Haiku', description: 'Haiku 4.5 for quick answers' },
  ],
  claudeModels: [
    { value: 'default', name: 'Default (recommended)', description: 'Opus 5.5 with 1M context' },
    { value: 'sonnet', name: 'Sonnet', description: 'Sonnet 5 for everyday tasks' },
    { value: 'haiku', name: 'Haiku', description: 'Haiku 4.5 for quick answers' },
  ] as T.ClaudeModel[],
  newClaudeModels: [] as T.NewClaudeModel[],
  claudeContextWindows: { default: [200_000, 1_000_000], opus: [200_000, 1_000_000], sonnet: [200_000, 1_000_000], haiku: [200_000] },
  claudeMenuKnown: true,
  defaultClaudeEffort: '',
  claudeEffortChoices: [],
  claudeModeChoices: [
    { value: 'default', name: 'Ask before edits' },
    { value: 'acceptEdits', name: 'Accept edits' },
    { value: 'bypassPermissions', name: 'Bypass permissions' },
  ],
  openCodeModelChoices: [],
  openCodeReady: false,
  openCodeVersion: "1",
  cursorModelChoices: [],
  cursorReady: false,
  defaultCursorModel: '',
  defaultCursorEffort: '',
  geminiModelChoices: [],
  geminiReady: false,
  defaultGeminiModel: '',
  copilotModelChoices: [],
  // Codex's catalog as `codex debug models` names it (agent.CodexModels).
  codexModelChoices: [
    { value: 'gpt-6.3-astra', name: 'GPT-6.3-Astra', efforts: ['low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent'] },
    { value: 'gpt-6.2-sol', name: 'GPT-6.2-Sol', efforts: ['low', 'medium', 'high', 'xhigh', 'max', 'ultra'] },
    { value: 'gpt-6-luna', name: 'GPT-6-Luna', efforts: ['low', 'medium', 'high', 'xhigh', 'max'] },
    { value: 'gpt-5.5', name: 'GPT-5.5', efforts: ['low', 'medium', 'high', 'xhigh'] },
  ],
  codexReady: true,
  copilotReady: false,
  defaultCopilotModel: '',
  lastAgentPick: { ai: '', model: '', effort: '' },
  firstRun: false,
  resumeAfterLimit: true,
  continueAfterRestart: true,
  compactIdleChats: true,
  fewerWorkersForMemory: true,
  slowHeavyWriters: true,
  creditAITool: false,
  forgeGitLab: false,
  builtWithBadge: false,
  builtWithBadgeOffer: typeof location !== 'undefined' && new URLSearchParams(location.search).get('badge') === 'offer',
  seenFeatures: [],
  claudeCompactWindow: 200_000,
  updateCheck: true,
  usageStats: true,
  agentGPU: false,
  blockFullSuite: false,
  cockpitMode: false,
  quietLead: false,
  chatReadMarker: false,
  adversarialReview: false,
  adversarialReviewRoute: 'lead',
  adversarialReviewModel: '',
  autoApproveBypass: false,
  autoApproveAgents: true,
  autoApproveLeads: false,
  autoApproveExcluded: [],
  // WSL's GPU, or ?gpu=none for a VM with none, or ?gpu=krunkit|running|restart|failed
  // for a Mac's krunkit VM whose GPU isn't ready; ?gpu=host for a Linux host's GPU the VM
  // gets at its next start, ?gpu=hostrestart for one turned on, waiting, ?gpu=nvidia for
  // one it can't have, ?gpu=vm for a Linux VM with none, ?gpu=vz for a Mac's VM made
  // without krunkit.
  vmGPU: fixtureVMGPU(typeof location !== 'undefined' ? new URLSearchParams(location.search).get('gpu') : null),
  errorReports: true,
  prWatch: true,
  maxRunning: 2,
  agentQueue: false,
  // &green=off starts with "Resolved — merge when CI is green" off, as it ships.
  mergeWhenGreen: typeof location === 'undefined' || new URLSearchParams(location.search).get('green') !== 'off',
  defaultClaudeCompactWindow: 500_000,
  diskFloorMin: 10 * 1024 ** 3,
  diskFloorPercent: 5,
  agentMemoryShare: 50,
  defaultAgentMemoryShare: 50,
  minAgentMemoryShare: 10,
  maxAgentMemoryShare: 90,
  agentMemoryLimit: 12 * 1024 ** 3,
  vmMemory: 24 * 1024 ** 3,
  autoStopIdle: false,
  removeStopped: false,
  removeStoppedDays: 7,
  dockerPruneOnStop: true,
  idleTimeSeconds: 2 * 60 * 60,
  idleReclaim: true,
  autoCleanup: true,
  autoCleanupIdleSeconds: 3600,
  restoreSnapshotDays: 30,
  idleFreezeSeconds: 30 * 60,
  idleStopSeconds: 60 * 60,
  leadRecheck: false,
  leadRecheckMinutes: 20,
  leadSleep: true,
  leadSleepMinutes: 15,
  imageCache: true,
  imageCacheMaxBytes: 20 * 1024 ** 3,
  defaultImageCacheMaxBytes: 20 * 1024 ** 3,
  imageCacheBytes: 7.4 * 1024 ** 3,
  packageCache: true,
  packageCacheMaxBytes: 20 * 1024 ** 3,
  defaultPackageCacheMaxBytes: 20 * 1024 ** 3,
  packageCacheBytes: 3.1 * 1024 ** 3,
  localNodeModules: true,
  claudeCodeUpdate: { on: false, installed: '2.1.280', pinned: '2.1.280', latest: '', checking: false, leads: '2.1.280' },
  codexUpdate: { on: false, installed: '0.177.4', pinned: '0.177.4', latest: '', checking: false, leads: '2.14.1' },
} as T.Settings;

// fixtureStoppedMachines is every stopped agent, each holding a machine of a
// few GB, stopped some days apart (stoppedDaysAgo); with ?check=1, those
// stopped longer than the setting's days can go and the rest are kept, as
// "remove stopped agents' machines" would judge.
function fixtureStoppedMachines(path: string): T.StoppedMachines {
  const query = new URLSearchParams(path.split('?')[1] ?? '');
  const project = query.get('project');
  const check = query.get('check') === '1';
  const days = defaultsSettings.removeStoppedDays;
  const stopped = (devState.agents ?? []).filter((a) => a.state === 'stopped' && (!project || a.project === project));
  const machines = stopped.map((a, i): T.StoppedMachine => {
    const ago = stoppedDaysAgo[a.name] ?? 1;
    const verdict = !check ? {} : ago >= days ? { remove: 'it changed nothing' } : { keep: `stopped for less than ${days} days` };
    return { ref: a.ref, project: a.project, name: a.name, title: a.title, branch: a.branch, stoppedSince: new Date(Date.now() - ago * 86_400_000).toISOString(), machine: (5.2 + i * 2.3) * 1024 ** 3, ...verdict };
  });
  return { days, machines };
}

const stoppedDaysAgo: Record<string, number> = { 'agent-34': 25, 'agent-36': 12, 'agent-93': 3, 'agent-91': 1 };

function removeFixtureStopped(refs: string[]): T.RemoveStoppedResult {
  const gone = new Set(refs);
  devState.agents = (devState.agents ?? []).filter((a) => !gone.has(a.ref));
  return { removed: refs, kept: [] };
}

function patchDefaults(req: T.UpdateSettingsRequest): { status: number; body: string; contentType: string } {
  const next = { ...defaultsSettings };
  const window = (v: string) => (/^1m$|^1000000$/i.test(v) ? '1000000' : '');
  if (req.openCodeVersion !== undefined) next.openCodeVersion = req.openCodeVersion;
  if (req.lastAgentPick !== undefined) next.lastAgentPick = req.lastAgentPick;
  if (req.mergeWhenGreen !== undefined) next.mergeWhenGreen = req.mergeWhenGreen;
  if (req.firstRunDone) next.firstRun = false;
  if (req.cockpitMode !== undefined) next.cockpitMode = req.cockpitMode;
  if (req.quietLead !== undefined) next.quietLead = req.quietLead;
  if (req.chatReadMarker !== undefined) next.chatReadMarker = req.chatReadMarker;
  if (req.adversarialReview !== undefined) next.adversarialReview = req.adversarialReview;
  if (req.adversarialReviewRoute !== undefined) next.adversarialReviewRoute = req.adversarialReviewRoute;
  if (req.adversarialReviewModel !== undefined) next.adversarialReviewModel = req.adversarialReviewModel;
  if (req.autoApproveBypass !== undefined) next.autoApproveBypass = req.autoApproveBypass;
  if (req.autoApproveAgents !== undefined) next.autoApproveAgents = req.autoApproveAgents;
  if (req.autoApproveLeads !== undefined) next.autoApproveLeads = req.autoApproveLeads;
  if (req.autoApproveExcluded !== undefined) next.autoApproveExcluded = req.autoApproveExcluded;
  if (req.defaultClaudeModel !== undefined) next.defaultClaudeModel = req.defaultClaudeModel;
  if (req.defaultLeadModel !== undefined) next.defaultLeadModel = req.defaultLeadModel;
  if (req.defaultLeadEffort !== undefined) next.defaultLeadEffort = req.defaultLeadEffort;
  if (req.defaultLeadMode !== undefined) next.defaultLeadMode = req.defaultLeadMode;
  if (req.defaultAgentContextWindow !== undefined) next.defaultAgentContextWindow = window(req.defaultAgentContextWindow);
  if (req.enforceAgentDefaults !== undefined) next.enforceAgentDefaults = req.enforceAgentDefaults;
  if (req.language !== undefined) next.language = req.language || 'en-US';
  if (req.defaultLeadContextWindow !== undefined) next.defaultLeadContextWindow = window(req.defaultLeadContextWindow);
  if (req.diskFloorMin !== undefined) next.diskFloorMin = req.diskFloorMin || 10 * 1024 ** 3;
  if (req.diskFloorPercent !== undefined) next.diskFloorPercent = req.diskFloorPercent < 0 ? 5 : req.diskFloorPercent;
  if (req.agentMemoryShare !== undefined) {
    next.agentMemoryShare = req.agentMemoryShare || 50;
    next.agentMemoryLimit = Math.floor((next.vmMemory / 100) * next.agentMemoryShare);
  }
  if (req.autoStopIdle !== undefined) next.autoStopIdle = req.autoStopIdle;
  if (req.removeStopped !== undefined) next.removeStopped = req.removeStopped;
  if (req.removeStoppedDays !== undefined) next.removeStoppedDays = req.removeStoppedDays;
  if (req.idleTimeSeconds !== undefined) next.idleTimeSeconds = req.idleTimeSeconds;
  if (req.idleReclaim !== undefined) next.idleReclaim = req.idleReclaim;
  if (req.autoCleanup !== undefined) next.autoCleanup = req.autoCleanup;
  if (req.autoCleanupIdleSeconds !== undefined) next.autoCleanupIdleSeconds = req.autoCleanupIdleSeconds;
  if (req.restoreSnapshotDays !== undefined) next.restoreSnapshotDays = req.restoreSnapshotDays;
  if (req.idleFreezeSeconds !== undefined) next.idleFreezeSeconds = req.idleFreezeSeconds;
  if (req.idleStopSeconds !== undefined) next.idleStopSeconds = req.idleStopSeconds;
  if (req.imageCache !== undefined) next.imageCache = req.imageCache;
  if (req.imageCacheMaxBytes !== undefined) next.imageCacheMaxBytes = req.imageCacheMaxBytes || next.defaultImageCacheMaxBytes;
  if (req.clearImageCache) next.imageCacheBytes = 0;
  if (req.packageCache !== undefined) next.packageCache = req.packageCache;
  if (req.packageCacheMaxBytes !== undefined) next.packageCacheMaxBytes = req.packageCacheMaxBytes || next.defaultPackageCacheMaxBytes;
  if (req.clearPackageCache) next.packageCacheBytes = 0;
  if (req.localNodeModules !== undefined) next.localNodeModules = req.localNodeModules;
  if (req.claudeCodeAutoUpdate !== undefined || req.checkClaudeCode) {
    const on = req.claudeCodeAutoUpdate ?? next.claudeCodeUpdate.on;
    next.claudeCodeUpdate = on
      ? { ...next.claudeCodeUpdate, on, installed: '2.1.302', latest: '2.1.302', leads: '2.1.302', checkedAt: new Date().toISOString() }
      : { ...next.claudeCodeUpdate, on, installed: next.claudeCodeUpdate.pinned, latest: '', leads: next.claudeCodeUpdate.pinned, checkedAt: undefined };
  }
  if (req.codexAutoUpdate !== undefined || req.checkCodex) {
    const on = req.codexAutoUpdate ?? next.codexUpdate.on;
    next.codexUpdate = on
      ? { ...next.codexUpdate, on, installed: '0.178.0', latest: '0.178.0', leads: '2.15.0', checkedAt: new Date().toISOString() }
      : { ...next.codexUpdate, on, installed: next.codexUpdate.pinned, latest: '', leads: '2.14.1', checkedAt: undefined };
  }
  // Either answer, or dismissing, closes the one-time offer of the badge.
  if (req.builtWithBadge !== undefined || req.dismissBuiltWithBadgeOffer) next.builtWithBadgeOffer = false;
  if (req.seeFeature && !next.seenFeatures.includes(req.seeFeature)) next.seenFeatures = [...next.seenFeatures, req.seeFeature];
  // The channel changes what the update check offers (seedNightly).
  if (req.updateChannel !== undefined && devState.update) devState.update = nightlyStatus(devState.update.current, req.updateChannel);
  // The rest are stored as they are sent, the way the daemon stores them.
  for (const key of [
    'defaultClaudeEffort',
    'resumeAfterLimit',
    'continueAfterRestart',
    'compactIdleChats',
    'fewerWorkersForMemory',
    'slowHeavyWriters',
    'creditAITool',
    'builtWithBadge',
    'claudeCompactWindow',
    'updateCheck',
    'usageStats',
    'agentGPU',
    'errorReports',
    'prWatch',
    'dockerPruneOnStop',
    'mediaRetention',
    'leadRecheck',
    'leadRecheckMinutes',
    'leadSleep',
    'leadSleepMinutes',
  ] as const) {
    if (req[key] !== undefined) (next as Record<string, unknown>)[key] = req[key];
  }
  for (const [model, win] of [
    [next.defaultClaudeModel || 'opus', next.defaultAgentContextWindow],
    [next.defaultLeadModel || 'default', next.defaultLeadContextWindow],
  ]) {
    if (win && !(next.claudeContextWindows[model] ?? []).includes(1_000_000))
      return { status: 400, body: JSON.stringify({ error: `${model} has no 1M context window: it only has 200k` }), contentType: 'application/json' };
  }
  // A new object each time, as a real response is: React Query ignores data
  // that is the same object it already holds.
  defaultsSettings = next;
  return { status: 200, body: JSON.stringify(defaultsSettings), contentType: 'application/json' };
}

// setCockpitMode turns cockpit mode on or off in the fixture's settings
// (?app=cockpit, &cockpit=1).
export function setCockpitMode(on: boolean): void {
  defaultsSettings = { ...defaultsSettings, cockpitMode: on };
}

// seedDefaults puts defaultsSettings where the Settings components read them.
export function seedDefaults(queryClient: QueryClient): void {
  queryClient.setQueryData(['settings'], defaultsSettings);
}

// seedImageUpdate is Setup while the daemon updates the base image's agent
// tools in place (?setup=updating): every check ready but the image's, which
// is updating, with the job doing it and its log.
const imageToolsJob = 'job-image-tools';
const imageToolsLog = `==> Copying agentbox-base/ready to agentbox-base-next
==> Installing claude@2.1.280
mise claude@2.1.280 ✓ installed
==> Checking every tool
`;
export function seedImageUpdate(queryClient: QueryClient): void {
  const ok = (id: string, title: string, detail: string, required = true): T.SetupCheck => ({ id, title, detail, required, status: 'ok' });
  const none: T.ImageComponents = { android: false, codex: false, opencode: false, devCaches: false, incus: false };
  const setup = {
    ready: true,
    checks: [
      ok('incus', 'Incus', 'installed, and you can use it'),
      {
        id: 'image',
        title: 'Base image',
        required: true,
        status: 'updating',
        job: imageToolsJob,
        fix: 'agentbox image build',
        detail: "Updating agent tools… (installing claude@2.1.280). Agents keep using the current image until it's done",
      },
      ok('claude', 'Claude Code', 'signed in as default', false),
      ok('github', 'GitHub', 'signed in as leciric', false),
    ],
    image: { version: '2026.09.25.1', components: none, installed: none, downloads: [], hint: '' },
  } as T.SetupStatus;
  // Setup and the command-line tool's status are polled, so the bridge answers
  // with them too.
  devState.setup = setup;
  devState.cli = { linkPath: '~/.local/bin/agentbox', linked: true, path: '~/.local/bin/agentbox', version: 'preview', onPath: true, bundled: true, binary: null };
  queryClient.setQueryData(['setup'], setup);
  queryClient.setQueryData(['cli'], devState.cli);
  devState.job = {
    id: imageToolsJob,
    kind: 'image-tools',
    target: 'agentbox-base/ready',
    status: 'running',
    createdAt: new Date(Date.now() - 42_000).toISOString(),
  };
  devState.jobLog = imageToolsLog;
  queryClient.setQueryData(['job', imageToolsJob], devState.job);
}

// seedSignedIn gives Claude Code a login, so a chat's composer sends.
export function seedSignedIn(queryClient: QueryClient): void {
  devState.auth = { ...devState.auth!, claudeAccounts: [{ name: 'default', default: true, savedAt: new Date().toISOString() }] };
  queryClient.setQueryData(['auth'], devState.auth);
}

// toolInstallRows is GET /v1/tools/installs' six tools, installed as said.
function toolInstallRows(installed: (tool: string) => boolean): T.ToolInstall[] {
  const names: Record<string, string> = { claude: 'Claude Code', codex: 'Codex', opencode: 'OpenCode', cursor: 'Cursor', gemini: 'Gemini CLI', copilot: 'GitHub Copilot CLI' };
  return Object.entries(names).map(([tool, name]) => ({ tool, name, installed: installed(tool) }));
}

// seedFirstRun is a new installation's first run (?firstrun=<step>), with the
// daemon up and as far along as the step: tool (nothing chosen yet), image
// (the base image downloading), login (Claude Code not signed in), github, project
// (a GitHub account and its repositories to clone) and check (the doctor,
// with a failure only the Home chat can look into). Before the daemon, the
// VM steps are ?linux=setup, ?vm=create and ?wsl=create.
export function seedFirstRun(queryClient: QueryClient, step: string): void {
  const at = ['tool', 'image', 'login', 'github', 'project', 'check'].indexOf(step);
  const check = (id: string, title: string, status: string, detail: string, required = true, fix?: string, job?: string): T.SetupCheck => ({ id, title, status, detail, required, fix, job });
  const none: T.ImageComponents = { android: false, codex: false, opencode: false, devCaches: false, incus: false };
  const imageJob = 'job-first-image';
  const setup = {
    ready: at > 1,
    checks: [
      check('incus', 'Incus', 'ok', 'installed, and you can use it'),
      check('host', 'User mapping', 'ok', "your files in agents' worktrees are yours"),
      at === 1
        ? check('image', 'Base image', 'building', 'Downloading the published image (2026.10.28.1)…', true, 'agentbox image build', imageJob)
        : check('image', 'Base image', at < 1 ? 'missing' : 'ok', at < 1 ? 'not built yet' : 'agentbox-base 2026.10.28.1', true, 'agentbox image build'),
      check('storage', 'Storage', 'ok', 'btrfs: agents are created with an instant snapshot', false),
      at > 2 ? check('claude', 'Claude Code', 'ok', 'signed in as default', false) : check('claude', 'Claude Code login', 'missing', "agents can't run Claude Code yet", false, 'agentbox auth claude'),
      check('codex', 'Codex login', 'optional', "optional: agents can't run Codex yet", false, 'agentbox auth codex'),
      check('opencode', 'OpenCode login', 'optional', "optional: agents can't run OpenCode yet", false, 'agentbox auth opencode'),
      check('cursor', 'Cursor sign-in', 'optional', "optional: agents can't run Cursor yet", false, 'agentbox auth cursor'),
      check('gemini', 'Gemini CLI sign-in', 'optional', "optional: agents can't run Gemini CLI yet", false, 'agentbox auth gemini'),
      check('copilot', 'GitHub Copilot CLI sign-in', 'optional', "optional: agents can't run GitHub Copilot CLI yet", false, 'agentbox auth copilot'),
    ],
    image: { version: '2026.10.28.1', components: none, installed: none, downloads: [], hint: '' },
  } as T.SetupStatus;
  devState.setup = setup;
  devState.cli = { linkPath: '~/.local/bin/agentbox', linked: true, path: '~/.local/bin/agentbox', version: 'preview', onPath: true, bundled: true, binary: null };
  // A new installation has no AI tool yet: the login step offers to install the chosen one.
  devState.toolInstalls = toolInstallRows(() => at > 2);
  const github = at > 3;
  devState.auth = {
    ...devState.auth!,
    claude: at > 2,
    claudeAccounts: at > 2 ? [{ name: 'default', default: true, savedAt: '2026-10-30T10:00:00Z', valid: 'valid' }] : [],
    github,
    githubUser: github ? 'leciric' : undefined,
    githubAccounts: github ? [{ name: 'default', default: true, savedAt: '2026-10-30T10:02:00Z', login: 'leciric' }] : [],
  };
  devState.projects = at > 4 ? devState.projects.slice(0, 1) : [];
  if (at === 1) {
    devState.job = { id: imageJob, kind: 'image-build', target: 'agentbox-base', status: 'running', createdAt: new Date(Date.now() - 95_000).toISOString() };
    devState.jobLog = [
      'Downloading the published base image 2026.10.28.1 (1.4 GB, 11 parts)',
      'part 1 of 11: done',
      'part 2 of 11: done',
      'part 3 of 11: done',
      'part 4 of 11: 61 of 128 MiB',
      'part 5 of 11: 48 of 128 MiB',
    ].join('\n');
    queryClient.setQueryData(['job', imageJob], devState.job);
  }
  defaultsSettings = { ...defaultsSettings, firstRun: true, lastAgentPick: { ai: at > 0 ? 'claude' : '', model: '', effort: '' } };
  queryClient.setQueryData(['settings'], defaultsSettings);
  queryClient.setQueryData(['setup'], setup);
  queryClient.setQueryData(['cli'], devState.cli);
  queryClient.setQueryData(['auth'], devState.auth);
  queryClient.setQueryData(['projects'], devState.projects);
  queryClient.setQueryData(['jobs'], at === 1 ? [devState.job] : []);
  firstRunDoctor = {
    version: 'preview',
    checks: [
      { id: 'daemon', title: 'Daemon', status: 'ok', message: 'running AgentBox preview' },
      { id: 'image', title: 'Base image', status: 'ok', message: 'agentbox-base 2026.10.28.1' },
      { id: 'disk', title: 'Disk space', status: 'ok', message: '212 GB free' },
      { id: 'network-github', title: 'GitHub', status: 'fail', message: "can't reach api.github.com: the connection was reset", fix: "check this machine's connection to GitHub" },
      { id: 'gh', title: 'GitHub CLI', status: 'warn', message: "not installed yet: a chat's first message installs it", fix: 'agentbox doctor --fix', autoFix: true },
    ],
  };
  queryClient.setQueryData(['doctor'], firstRunDoctor);
}

// The GitHub account's repositories RepoPicker finds one in, as the dev bridge
// answers them; ?repos= says what is wrong with them (preview.tsx).
const repoOf = (fullName: string, hours: number, description = '', more: Partial<T.GitHubRepo> = {}): T.GitHubRepo => ({
  fullName,
  description,
  private: false,
  pushedAt: new Date(Date.now() - hours * 3600_000).toISOString(),
  cloneUrl: `https://github.com/${fullName}.git`,
  ...more,
});
const previewRepos: T.GitHubRepo[] = [
  repoOf('leciric/pawly', 2, 'Reminders for pet care: vet visits, walks and meds', { private: true }),
  repoOf('leciric/agentbox', 5, 'Run several AI coding agents against one project at once'),
  repoOf('linting/site', 72, 'linting.dev'),
  repoOf('linting/hatch', 216, 'Publish HTML pages and get a link', { private: true }),
  repoOf('friend/pawly-widgets', 400, 'Home screen widgets for Pawly', { readOnly: true }),
  repoOf('leciric/dotfiles', 960),
  repoOf('acme-corporation-international/a-repository-with-a-very-long-name-that-does-not-fit', 1200, 'A description that is also far longer than the row it is shown in, so it has to be cut short somewhere', { private: true }),
  repoOf('leciric/pawly-2019', 60_000, 'The first Pawly, before the rewrite', { archived: true, readOnly: true }),
  ...Array.from({ length: 60 }, (_, i) => repoOf(`linting/service-${i + 1}`, 61_000 + i * 24)),
];

function repoSearch(path: string): T.GitHubRepoSearch {
  const asked = new URLSearchParams(path.split('?')[1]);
  const wrong = new URLSearchParams(location.search).get('repos');
  const account = asked.get('account') || 'default';
  if (wrong === 'expired') return { account, repos: [], matches: 0, read: 0, error: { kind: T.GitHubBadToken, account, login: 'leciric' } };
  const words = (asked.get('q') ?? '').toLowerCase().split(/\s+/).filter(Boolean);
  const matched = previewRepos.filter((r) => words.every((w) => `${r.fullName} ${r.description}`.toLowerCase().includes(w)));
  return {
    account,
    login: 'leciric',
    repos: matched.slice(0, 50),
    matches: matched.length,
    read: previewRepos.length,
    accessUrl: 'https://github.com/settings/connections/applications/preview',
    ...(wrong === 'reading' ? { reading: true } : {}),
    ...(wrong === 'sso' ? { ssoOrgs: ['acme'], ssoUnnamed: 1 } : {}),
    ...(wrong === 'limited' ? { error: { kind: T.GitHubRateLimited, account, login: 'leciric', resetAt: new Date(Date.now() + 20 * 60_000).toISOString() } } : {}),
  };
}

// seedNoGitHub is a machine with no GitHub account (?repos=signed-out).
export function seedNoGitHub(queryClient: QueryClient): void {
  devState.auth = { ...devState.auth!, github: false, githubUser: undefined, githubAccounts: [] };
  queryClient.setQueryData(['auth'], devState.auth);
}

// What the dev bridge answers the first run with (seedFirstRun).
let firstRunDoctor: T.DoctorReport | undefined;

// seedSignedOut is Claude Code with no login: the composer's banner, and Send
// saying why it won't. The dev bridge answers the same, so the refetch keeps it.
export function seedSignedOut(queryClient: QueryClient): void {
  devState.auth = { ...devState.auth!, claudeAccounts: [] };
  queryClient.setQueryData(['auth'], devState.auth);
}

// seedSettings is the whole Settings page on a machine that is set up
// (?settings=<section>): every check the daemon makes, most of them ready, one
// that wants a look and the optional ones skipped; two Claude Code accounts,
// the Omarchy theme followed, and the defaults above, which the dev bridge
// saves.
export function seedSettings(queryClient: QueryClient): void {
  const check = (id: string, title: string, status: string, detail: string, required = true, fix?: string): T.SetupCheck => ({ id, title, status, detail, required, fix });
  const none: T.ImageComponents = { android: false, codex: false, opencode: false, devCaches: false, incus: false };
  const setup = {
    ready: true,
    checks: [
      check('incus', 'Incus', 'ok', 'installed, and you can use it'),
      check('host', 'User mapping', 'ok', 'your files in agents\' worktrees are yours'),
      check('image', 'Base image', 'ok', 'agentbox-base 2026.09.25.1, with its agent tools up to date', true, 'agentbox image build'),
      check('storage', 'Storage', 'warn', 'dir: every new agent is a full copy of the base image (about 6 GB)', false),
      check('claude', 'Claude Code', 'ok', 'signed in as default', false),
      check('codex', 'Codex', 'optional', 'not signed in', false, 'agentbox auth codex'),
      check('cursor', 'Cursor sign-in', 'optional', 'not signed in', false, 'agentbox auth cursor'),
      check('gemini', 'Gemini CLI sign-in', 'optional', 'not signed in', false, 'agentbox auth gemini'),
      check('copilot', 'GitHub Copilot CLI sign-in', 'optional', 'not signed in', false, 'agentbox auth copilot'),
      check('opencode', 'OpenCode', 'optional', 'not in the base image', false, 'agentbox image build --opencode'),
      check('android', 'Android', 'optional', 'no Android SDK found', false),
      check('preview', 'Preview proxy', 'ok', 'http://<port>.<agent>.agentbox.localhost:7777', false),
    ],
    image: { version: '2026.09.25.1', components: { ...none, incus: true }, installed: { ...none, incus: true }, downloads: [], hint: '' },
  } as T.SetupStatus;
  devState.setup = setup;
  devState.cli = { linkPath: '~/.local/bin/agentbox', linked: true, path: '~/.local/bin/agentbox', version: 'preview', onPath: true, bundled: true, binary: null };
  devState.auth = {
    ...devState.auth!,
    claude: true,
    claudeAccounts: [
      { name: 'default', default: true, savedAt: '2026-08-01T10:00:00Z', valid: 'valid' },
      { name: 'work', default: false, savedAt: '2026-09-12T10:00:00Z' },
    ],
    // Two Codex accounts and an OpenCode provider's, for Settings → AI
    // accounts' projects × accounts tables.
    codex: true,
    codexAccounts: [
      { tool: 'codex', name: 'default', default: true, savedAt: '2026-08-01T10:00:00Z', kind: 'chatgpt', email: 'me@example.com' },
      { tool: 'codex', name: 'work', default: false, savedAt: '2026-09-12T10:00:00Z', kind: 'apikey' },
    ],
    openCodeAccounts: [{ tool: 'opencode', provider: 'anthropic', name: 'default', default: true, savedAt: '2026-08-01T10:00:00Z', kind: 'apikey' }],
  };
  // Three profiles, as a migration from per-project choices would leave
  // them, and a dozen more projects to give them to: the first project uses
  // Work, which may use only the work Codex account, and chooses its own
  // Claude Code account.
  const profile = (id: number, name: string, p: Partial<T.AccountProfile>): T.AccountProfile => ({
    id, name, default: id === 1, claudeAccount: '', codexAccount: '', cursorAccount: '', geminiAccount: '', copilotAccount: '', openCodeAccounts: {}, allowedAccounts: {}, places: { allComputers: true, allowed: [], default: 'local' }, projects: [], ...p,
  });
  devState.accountProfiles = [
    profile(1, 'Default', {}),
    profile(2, 'Work', { claudeAccount: 'work', codexAccount: 'work', allowedAccounts: { codex: ['work'], claude: ['work'] } }),
    profile(3, 'Personal', { claudeAccount: 'default', allowedAccounts: { claude: ['default'] } }),
  ];
  if (devState.projects[0]) {
    const extra = ['billing-api', 'checkout-web', 'design-system', 'docs-site', 'infra', 'mobile-app', 'notebooks', 'side-project', 'blog', 'dotfiles', 'game-jam', 'recipes'];
    devState.projects.push(...extra.map((name) => ({ ...devState.projects[0], name, displayName: name, root: `/home/me/src/${name}` })));
    devState.projects.forEach((p, i) => {
      const id = i === 0 || i % 3 === 1 ? 2 : i % 3 === 2 ? 3 : 1;
      Object.assign(p, { accountProfile: id, accountProfileName: devState.accountProfiles![id - 1].name, accountOverrides: [] });
      const prof = devState.accountProfiles![id - 1];
      Object.assign(p, { claudeAccount: prof.claudeAccount, codexAccount: prof.codexAccount, allowedAccounts: { ...prof.allowedAccounts }, claudeAccounts: prof.allowedAccounts.claude ?? [] });
      prof.projects.push(p.name);
    });
    Object.assign(devState.projects[0], { accountOverrides: ['claude'], claudeAccount: 'default', allowedAccounts: { codex: ['work'] }, claudeAccounts: [] });
    queryClient.setQueryData(['projects'], devState.projects.map(serverPlaced));
  }
  queryClient.setQueryData(['accountProfiles'], devState.accountProfiles);
  queryClient.setQueryData(['setup'], setup);
  queryClient.setQueryData(['cli'], devState.cli);
  queryClient.setQueryData(['auth'], devState.auth);
  queryClient.setQueryData(['settings'], defaultsSettings);
  queryClient.setQueryData(['update'], devState.update ?? ({ current: '0.7.0', enabled: true, channel: 'stable' } satisfies T.UpdateStatus));
  const asked = new URLSearchParams(location.search).get('theme');
  if (asked === 'dracula') {
    queryClient.setQueryData(['theme'], {
      appearance: 'dracula',
      available: true,
      name: 'Dracula',
      mode: 'dark',
      background: '#282a36',
      surface: '#44475a',
      foreground: '#f8f8f2',
      muted: '#6272a4',
      accent: '#bd93f9',
    } satisfies T.Theme);
    queryClient.setQueryData(['host-setup'], {});
    return;
  }
  if (asked === 'deep-ocean') {
    queryClient.setQueryData(['theme'], {
      appearance: 'deep-ocean',
      available: true,
      name: 'Deep Ocean',
      mode: 'dark',
      background: '#0f111a',
      surface: '#1f2233',
      foreground: '#babed8',
      muted: '#464b5d',
      accent: '#80cbc4',
    } satisfies T.Theme);
    queryClient.setQueryData(['host-setup'], {});
    return;
  }
  // AgentBox's own palette, pinned to the mode asked for. ?palette=tokyo
  // follows Tokyo Night instead, in the mode the page asks for: a light page
  // given the dark palette's background would paint the window's ink mid-grey.
  const light = asked === 'light';
  queryClient.setQueryData(['theme'], {
    appearance: new URLSearchParams(location.search).get('palette') === 'tokyo' ? 'follow' : light ? 'light' : 'dark',
    available: true,
    name: light ? 'Tokyo Night Day' : 'Tokyo Night',
    mode: light ? 'light' : 'dark',
    background: light ? '#e1e2e7' : '#1a1b26',
    surface: light ? '#d5d6db' : '#24283b',
    foreground: light ? '#3760bf' : '#c0caf5',
    muted: light ? '#848cb5' : '#565f89',
    accent: light ? '#2e7de9' : '#7aa2f7',
  } satisfies T.Theme);
  queryClient.setQueryData(['host-setup'], {});
}

// seedLinuxHost is a Linux machine that runs AgentBox itself (?linux=move),
// set up before AgentBox ran in a VM on Linux (seedSettings), with /dev/kvm or
// without: the app prompts it to move into the VM, with its projects and
// agents to move.
export function seedLinuxHost(queryClient: QueryClient, kvm: boolean): void {
  seedSettings(queryClient);
  devState.hostSetup = { pkexec: '/usr/bin/pkexec', user: 'leandro', running: false, resizing: false, vm: null, wsl: null, linux: { mode: 'host', kvm, cores: 16, memory: 32 * 1024 ** 3, defaultCpus: 8, defaultMemoryCap: 24 * 1024 ** 3 }, chv: null };
  queryClient.setQueryData(['host-setup'], devState.hostSetup);
  devState.migration = { state: 'available', projects: [PROJECT, 'organic'], agents: [`${PROJECT}/agent-01`, `${PROJECT}/agent-12`, `${PROJECT}/agent-99`, 'organic/agent-3'] };
  queryClient.setQueryData(['vm-migration'], devState.migration);
}

// seedMacVZ is Settings on a Mac whose VM was made with Apple's
// Virtualization framework (?gpu=vz&mac=…), at its Agents section, where GPU
// for agents offers to make it again with krunkit: Homebrew installs krunkit
// (brew) or a Lima with its driver (driver), there's no Homebrew (manual) or a
// Lima Homebrew can't upgrade (nodriver), or krunkit is installed already
// (ready). Its remake streams made-up output and ends with a krunkit VM.
export function seedMacVZ(queryClient: QueryClient, kind: string): void {
  seedSettings(queryClient);
  const GiB = 1024 ** 3;
  const krunkit =
    kind === 'ready'
      ? { available: true }
      : kind === 'driver'
        ? { available: false, missing: 'driver' as const, brew: true }
        : kind === 'nodriver'
          ? { available: false, missing: 'driver' as const }
          : { available: false, missing: 'krunkit' as const, brew: kind !== 'manual' };
  devState.hostSetup = {
    pkexec: null,
    user: 'leandro',
    running: false,
    resizing: false,
    vm: { lima: '/opt/homebrew/bin/limactl', name: 'agentbox', exists: true, status: 'Running', cpus: 6, memory: 12 * GiB, disk: 200 * GiB, vmType: 'vz', krunkit },
    wsl: null,
    linux: null,
    chv: null,
  };
  queryClient.setQueryData(['host-setup'], devState.hostSetup);
}

// seedLinuxVM is Settings on a Linux machine in VM mode (?chv=…), at its
// Resources section, whose VM size card sizes the Cloud Hypervisor VM:
// running with room to grow (live), started by an older AgentBox with none
// (old), or off. A 32 GiB machine keeps 8 GiB for itself, so the cap goes to
// 24 GiB, but the older AgentBox says neither.
export function seedLinuxVM(queryClient: QueryClient, kind: string): void {
  seedSettings(queryClient);
  const GiB = 1024 ** 3;
  const old = kind === 'old';
  const room = { minCpus: 1, maxCpus: 16, minMemory: 4 * GiB, maxMemory: (old ? 32 : 24) * GiB, minDisk: 100 * GiB, maxDisk: 16384 * GiB };
  const chv: T.VMStatus = {
    mode: 'vm',
    driver: 'cloud-hypervisor',
    name: 'agentbox',
    state: kind === 'off' ? 'off' : 'running',
    since: new Date(Date.now() - 3_600_000).toISOString(),
    cpus: 8,
    memory: {
      min: 4 * GiB,
      cap: 24 * GiB,
      granted: kind === 'off' ? 0 : 9 * GiB,
      hostReserve: old ? undefined : 8 * GiB,
      hostTotal: old ? undefined : 32 * GiB,
      used: 6.2 * GiB,
      resident: 0,
      hostCache: 0,
    },
    disk: { size: 120 * GiB, allocated: 14 * GiB, pool: { size: 100 * GiB, allocated: 10 * GiB }, root: { size: 20 * GiB, allocated: 4 * GiB } },
    limits: room,
    live: kind === 'live' ? room : undefined,
    swap: kind === 'live' ? { size: 8 * GiB, total: 8 * GiB, used: 1.3 * GiB } : { size: 0, total: 0, used: 0 },
  };
  devState.hostSetup = {
    pkexec: '/usr/bin/pkexec',
    user: 'leandro',
    running: false,
    resizing: false,
    vm: null,
    wsl: null,
    linux: { mode: 'vm', kvm: true, cores: 16, memory: 32 * GiB, defaultCpus: 8, defaultMemoryCap: 24 * GiB },
    chv,
  };
  queryClient.setQueryData(['host-setup'], devState.hostSetup);
}

// seedMeterUsage is the top bar's CPU and disk popovers (?meters=cpu|disk) against three
// agents: one paused but still holding RAM and zram swap, and two running —
// so the popover has a largest-first list worth a screenshot,
// without a daemon or Incus to ask for one.
export function seedMeterUsage(queryClient: QueryClient): void {
  const GiB = 1024 ** 3;
  const memoryUsage: T.MemoryUsage = {
    // The user's VM, measured on 2026-10-23: 16.8 of 17.8 GiB used.
    hostTotal: 17.8 * GiB,
    agentsUsed: 11.4 * GiB,
    otherUsed: 5.4 * GiB,
    used: 16.8 * GiB,
    fileCache: 2.6 * GiB,
    leads: 1.5 * GiB,
    agentbox: 2 * GiB,
    kernel: 0.8 * GiB,
    swapTotal: 20 * GiB,
    swapUsed: 17.5 * GiB,
    agentsSwap: 17.5 * GiB,
    zram: { swapBytes: 17.5 * GiB, realBytes: 1.1 * GiB },
    agents: [
      { ref: `${PROJECT}/agent-90`, title: 'Bump Electron to the next major, and every native module that breaks with it', state: 'paused', memory: 3.4 * GiB, swap: 17.5 * GiB },
      { ref: `${PROJECT}/agent-99`, title: 'PR agent', state: 'running', memory: 6 * GiB, swap: 0 },
      { ref: `${PROJECT}/agent-12`, title: 'Add a "New project" button to the Sidebar', state: 'running', memory: 2 * GiB, swap: 0 },
    ],
  };
  const cpuUsage: T.CPUUsage = {
    hostCPU: 62,
    hostCores: 8,
    otherCPU: 9,
    agents: [
      { ref: `${PROJECT}/agent-99`, title: 'PR agent', state: 'running', cpu: 41 },
      { ref: `${PROJECT}/agent-12`, title: 'Add a "New project" button to the Sidebar', state: 'running', cpu: 12 },
      { ref: `${PROJECT}/agent-90`, title: 'Bump Electron to the next major, and every native module that breaks with it', state: 'paused', cpu: 0 },
    ],
  };
  // The pool's machines and bases add up to the 15.5 GiB in use inside the
  // user's VM, measured on 2026-10-01.
  const diskUsage: T.DiskUsage = {
    total: 25.4 * GiB,
    trim: { at: new Date(Date.now() - 2 * 3600_000).toISOString(), bytes: 6.3 * GiB },
    categories: [
      {
        kind: 'machines',
        label: 'Agent machines',
        bytes: 9.8 * GiB,
        items: [
          { label: `${PROJECT}/agent-99`, bytes: 5.9 * GiB },
          { label: `${PROJECT}/agent-12`, bytes: 2.6 * GiB },
          { label: `${PROJECT}/agent-90`, bytes: 1.3 * GiB },
        ],
      },
      { kind: 'bases', label: 'Base images and saved bases', bytes: 5.7 * GiB, items: [{ label: 'Base image', bytes: 3.9 * GiB, kind: 'base-image' }, { label: `${PROJECT} base`, bytes: 1.8 * GiB, kind: 'project-base', name: PROJECT }] },
      { kind: 'worktrees', label: 'Worktrees', bytes: 5.1 * GiB, items: [{ label: `${PROJECT}/agent-99`, bytes: 2.6 * GiB, buildOutput: 1.9 * GiB }, { label: `${PROJECT}/agent-12`, bytes: 2.5 * GiB, buildOutput: 0.4 * GiB }] },
      {
        kind: 'caches',
        label: 'Shared caches',
        bytes: 4.2 * GiB,
        items: [
          { label: 'Package cache: pnpm', bytes: 1.9 * GiB, kind: 'package-cache', name: 'pnpm' },
          { label: 'Package cache: go', bytes: 1.1 * GiB, kind: 'package-cache', name: 'go' },
          { label: 'Docker images', bytes: 1.2 * GiB, kind: 'docker-images' },
        ],
      },
      { kind: 'media', label: 'Media', bytes: 0.5 * GiB, items: [{ label: PROJECT, bytes: 0.5 * GiB }] },
      { kind: 'state', label: 'state.db and logs', bytes: 0.1 * GiB, items: [{ label: 'state.db', bytes: 0.1 * GiB, kind: 'state-db' }] },
    ],
  };
  devState.memoryUsage = memoryUsage;
  devState.cpuUsage = cpuUsage;
  devState.diskUsage = diskUsage;
  devState.homeDisk = { worktrees: 5.1 * GiB, media: 0.5 * GiB };
  queryClient.setQueryData(['memoryUsage'], memoryUsage);
  queryClient.setQueryData(['cpuUsage'], cpuUsage);
}

// seedVMDisk is the top bar's disk meter in VM mode (?meters=disk), with the
// numbers measured on the user's Cloud Hypervisor VM on 2026-10-01: pool.raw
// is 100 GiB taking 18.4 GiB of the host's disk, with 15.5 GiB in use inside;
// root.raw is 20 GiB taking 5.8 GiB. The meter reads 24 / 120 GiB. Unmeasured
// (?meters=disk-unmeasured), nothing is allocated, as a supervisor from before
// #161 made it: the meter reads — / 120 GiB.
export function seedVMDisk(queryClient: QueryClient, unmeasured = false): void {
  const GiB = 1024 ** 3;
  const pool = { size: 100 * GiB, allocated: unmeasured ? 0 : Math.round(18.4 * GiB) };
  const root = { size: 20 * GiB, allocated: unmeasured ? 0 : Math.round(5.8 * GiB) };
  const disk: T.VMDisk = { size: pool.size + root.size, allocated: pool.allocated + root.allocated, pool, root, hostFree: 310 * GiB };
  devState.vmPower = { state: 'running', memoryUsed: 11.3 * GiB, memoryGranted: 16 * GiB, memoryCap: 24 * GiB, cpus: 12, hostFree: disk.hostFree, disk };
  queryClient.setQueryData(['vmPower'], devState.vmPower);
}

// devRequests are more answers for the dev bridge, added by a scenario's
// own file (dev/review.tsx), which can't be imported here without a cycle.
export const devRequests: ((method: string, path: string, body?: unknown) => { status: number; body: string; contentType: string } | undefined)[] = [];

// ?mounted=offline: the offline computer's chats as a daemon before this fix
// answered them (connectview.go's toMount): an agent with a synced record gets
// its last synced items and a session that is off, whose options and commands
// came as null; one with none (the title-named row) is refused.
if (new URLSearchParams(location.search).get('mounted') === 'offline') {
  devRequests.push((method, path) => {
    const m = /^\/v1\/agents\/([^/]+)\/([^/?]+)\/chat(?:\?|$)/.exec(path);
    const name = m ? decodeURIComponent(m[2]) : '';
    if (method !== 'GET' || !m || !name.endsWith(`@${offlineComputer.id}`)) return undefined;
    const json = (status: number, body: unknown) => ({ status, body: JSON.stringify(body), contentType: 'application/json' });
    if (!/^agent-\d+@/.test(name)) return json(503, { error: `${offlineComputer.name} is offline: what it last synced shows, read-only, until it is back` });
    return json(200, {
      agent: `${decodeURIComponent(m[1])}/${name}`,
      seq: 0,
      session: { state: 'off', tool: '', options: null, commands: null },
      items: [{ id: 'i1', kind: 'assistant', text: 'Pushed the work in progress and stopped for the night.', createdAt: '2026-12-15T23:40:00-03:00' }],
      older: true,
    });
  });
}

// filesRequest answers the file panel beside a chat (components/files) with a
// small worktree, the same for every chat, so Files opens in the preview.
const devTree: Record<string, [string, boolean][]> = {
  '': [['desktop', true], ['internal', true], ['AGENTS.md', false], ['go.mod', false], ['README.md', false]],
  desktop: [['src', true], ['package.json', false]],
  internal: [['daemon', true], ['chat', true]],
};
function filesRequest(method: string, path: string) {
  if (method !== 'GET') return undefined;
  const json = (body: unknown) => ({ status: 200, body: JSON.stringify(body), contentType: 'application/json' });
  const url = new URL(path, 'http://dev');
  const at = url.pathname.match(/\/files(\/list|\/status|\/read)?$/);
  // A pull request's files are its own (dev/review.tsx).
  if (!at || url.pathname.includes('/pulls/')) return undefined;
  const dir = url.searchParams.get('path') ?? '';
  if (at[1] === '/list') {
    const entries = (devTree[dir] ?? []).map(([name, isDir]) => ({ name, path: dir ? `${dir}/${name}` : name, dir: isDir }));
    return json({ path: dir, entries, truncated: false } satisfies T.FileList);
  }
  if (at[1] === '/status') return json({ base: 'main', changes: { 'desktop/package.json': 'M' }, truncated: false } satisfies T.FileStatus);
  if (at[1] === '/read') return json({ path: dir, text: '# AgentBox\n', size: 11 });
  return json({ files: ['AGENTS.md', 'README.md', 'go.mod', 'desktop/package.json'], truncated: false } satisfies T.WorktreeFiles);
}

// pullsRequest answers the ?pulls=1 and ?app=pulls list's pull requests:
// each opens as its row with a short description and no files, and a merge is
// answered after a few seconds, longer than GitHub's own, so what the app
// shows while it waits can be seen. The list read after it has it merged.
const devMerged = new Set<number>();
// devPullDelay is devDelay for a scenario's own pull requests (the review's,
// dev/review.tsx), which pullsRequest doesn't list.
const devMergedElsewhere = new Set<string>();
async function devPullDelay(method: string, path: string) {
  const at = /^\/v1\/projects\/[^/]+\/pulls\/(\d+)(\/merge)?$/.exec(path);
  if (!at) return;
  if (method === 'POST' && at[2]) {
    await new Promise((done) => setTimeout(done, devDelay('mergeMs', 0)));
    devMergedElsewhere.add(at[1]);
  } else if (method === 'GET' && !at[2] && devMergedElsewhere.has(at[1])) await new Promise((done) => setTimeout(done, devDelay('detailMs', 0)));
}

// devDelay is how long the fake daemon takes to answer, from ?mergeMs= (the
// merge) and ?detailMs= (a merged pull request's detail), to time Merge in
// the app against the daemon's measured answers (TestMergeTiming).
function devDelay(name: string, otherwise: number): number {
  const ms = Number(new URLSearchParams(location.search).get(name));
  return Number.isFinite(ms) && ms > 0 ? ms : otherwise;
}
async function pullsRequest(method: string, path: string) {
  const query = new URLSearchParams(location.search);
  if (query.get('pulls') !== '1' && query.get('pulls') !== 'limited' && query.get('pulls') !== 'offline' && query.get('app') !== 'pulls') return undefined;
  const json = (body: unknown) => ({ status: 200, body: JSON.stringify(body), contentType: 'application/json' });
  const list = pullRequests();
  list.pullRequests = list.pullRequests.map((p) => (devMerged.has(p.number) ? { ...p, state: 'merged' } : p));
  // What stood on a merged one is retargeted to where it merged, as the
  // daemon's restack does (internal/daemon/stack.go).
  for (let moved = true; moved; ) {
    moved = false;
    list.pullRequests = list.pullRequests.map((p) => {
      const under = list.pullRequests.find((m) => m.state === 'merged' && m.headBranch === p.baseBranch);
      if (!under || p.state !== 'open') return p;
      moved = true;
      return { ...p, baseBranch: under.baseBranch };
    });
  }
  if (method === 'GET' && path === `/v1/projects/${PROJECT}/pulls`) return json(list);
  const at = /^\/v1\/projects\/[^/]+\/pulls\/(\d+)(\/files|\/merge)?$/.exec(path);
  const row = at && list.pullRequests.find((p) => p.number === Number(at[1]));
  if (!at || !row) return undefined;
  if (method === 'POST' && at[2] === '/merge') {
    await new Promise((done) => setTimeout(done, devDelay('mergeMs', 5000)));
    devMerged.add(row.number);
    return json({ ...row, state: 'merged' });
  }
  if (method !== 'GET') return undefined;
  if (at[2] === '/files') return json({ files: [], truncated: false } satisfies T.PullRequestFiles);
  // A merged one's detail is read from GitHub again: the daemon drops it.
  if (devMerged.has(row.number)) await new Promise((done) => setTimeout(done, devDelay('detailMs', 0)));
  return json({ ...row, body: 'What it changes, and how it was checked.', changedFiles: 0, checkRuns: [] } satisfies T.PullRequestDetail);
}

// usageStatsPending is Settings' "See what's sent": an error event, and the
// VM's health apart (a real one, from an agent's machine), as the daemon
// would post them.
const usageEventsBody = {
  "install": "2b5c0b0e-1111-4c3b-9f1e-0123456789ab",
  "version": "0.16.0",
  "os": "linux",
  "arch": "amd64",
  "events": [
    {
      "id": "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d",
      "day": "2026-10-23",
      "name": "error",
      "props": {
        "code": "create_failed",
        "tool": "claude",
        "class": "network",
        "reason": "dial tcp: connection refused",
        "utc_offset": "-3"
      }
    }
  ]
};
const usageHealthBody = {
  "install": "2b5c0b0e-1111-4c3b-9f1e-0123456789ab",
  "version": "0.16.0",
  "os": "linux",
  "arch": "amd64",
  "events": [
    {
      "id": "6f1d2c9a-3b4e-4f5a-8b6c-7d8e9f0a1b2c",
      "day": "2026-10-23",
      "name": "health",
      "props": {
        "agents_busy": 0,
        "agents_idle": 0,
        "daemon_peak_mib": 42,
        "daemon_rss_mib": 42,
        "episode_max_s": 0,
        "episode_s": 0,
        "episodes": 0,
        "err_acp_closed": 0,
        "err_auth": 0,
        "err_database_locked": 0,
        "err_git_credential": 1,
        "err_git_lock": 0,
        "err_incus_down": 0,
        "err_killed": 0,
        "err_network": 0,
        "err_no_space": 0,
        "err_not_found": 0,
        "err_other": 0,
        "err_out_of_memory": 0,
        "err_permission": 0,
        "err_timeout": 0,
        "err_too_many_files": 1,
        "front_end": "host",
        "idle_freezes": 0,
        "idle_stops": 0,
        "mem_anon_pct": 3,
        "mem_available_pct": 97,
        "mem_file_pct": 9,
        "mem_kernel_pct": 0,
        "oom_kills": 0,
        "period": "lt_1m",
        "swap_size_pct": 108,
        "swap_used_pct": 1,
        "trigger": "daily",
        "vm_memory": "8_16g",
        "vm_uptime": "5m_30m",
        "zram_ratio_pct": 428,
        "zram_size_pct": 57,
        "utc_offset": "-3"
      }
    }
  ]
};
const usageSetupBody = {
  "install": "2b5c0b0e-1111-4c3b-9f1e-0123456789ab",
  "version": "0.16.0",
  "os": "linux",
  "arch": "amd64",
  "events": [
    {
      "id": "0c7e1f4a-9d2b-4e6f-a1b3-5c7d9e1f3a5b",
      "day": "2026-10-26",
      "name": "setup",
      "props": {
        "duration_s": 312,
        "error_class": "none",
        "front_end": "chv",
        "image_source": "downloaded",
        "outcome": "ok",
        "since": "5m_30m",
        "since_s": 540,
        "step": "image_ready",
        "tool": "none",
        "utc_offset": "-3"
      }
    }
  ]
};
const usageStatsPending: T.UsageStatsPending = {
  on: true,
  usageUrl: 'https://useagentbox.dev/api/v1/usage',
  usage: '',
  eventsUrl: 'https://useagentbox.dev/api/v1/events',
  events: JSON.stringify(usageEventsBody, null, 2),
  eventsWaiting: 2,
  health: JSON.stringify(usageHealthBody, null, 2),
  setup: JSON.stringify(usageSetupBody, null, 2),
};

// installDevBridge stubs window.agentbox: every query above is pre-seeded
// and staleTime: Infinity keeps them from refetching, so nothing here needs
// to do real work — it only has to exist so components that call it don't
// throw outside Electron's preload.
export function installDevBridge(): void {
  (window as unknown as { agentbox: unknown }).agentbox = {
    request: async (method: string, path: string, body?: unknown) => {
      // ?server=team: an AgentBox server's answers (dev/server.ts).
      const server = serverRequest(method, path);
      if (server) return server;
      // ?mergeDelay=<ms> makes GitHub slow to answer a merge, and ?mergeFail=1
      // makes it refuse: the review should have moved on either way.
      if (method === 'POST' && /\/pulls\/\d+\/merge$/.test(path)) {
        const q = new URLSearchParams(location.search);
        await new Promise((resolve) => setTimeout(resolve, Number(q.get('mergeDelay') ?? 0)));
        if (q.get('mergeFail')) return { status: 409, body: JSON.stringify({ error: 'GitHub says the base branch was modified' }), contentType: 'application/json' };
      }
      // ?busy=daemon: the daemon answers the top bar's disk check nothing
      // for a minute, as one stuck behind a loaded VM
      // (components/BusyMarks.tsx).
      const busy = new URLSearchParams(location.search).get('busy') ?? '';
      if (busy.includes('daemon') && path === '/v1/disk') await new Promise((r) => setTimeout(r, 60_000));
      if (method === 'GET' && path === '/v1/pressure') {
        return { status: 200, body: JSON.stringify({ some: 0, full: 0, runs: [] }), contentType: 'application/json' };
      }
      if (method === 'PATCH' && path === '/v1/settings') return patchDefaults(body as T.UpdateSettingsRequest);
      // The app's look, as nobody customized it (lib/customization.ts): the
      // sidebar reads it, and the whole-app scenarios rendered blank without it.
      if (method === 'GET' && path === '/v1/customization') {
        const status: T.CustomizationStatus = { customization: { version: 1, theme: { dark: {}, light: {} }, fonts: {}, sidebar: {} }, path: '/home/dev/.config/agentbox/customization.json' };
        return { status: 200, body: JSON.stringify(status), contentType: 'application/json' };
      }
      if (method === 'GET' && path.startsWith('/v1/graph')) return { status: 200, body: JSON.stringify(fixtureGraph(path)), contentType: 'application/json' };
      if (method === 'GET' && path === '/v1/usage-stats/pending') return { status: 200, body: JSON.stringify(usageStatsPending), contentType: 'application/json' };
      if (method === 'GET' && path.startsWith('/v1/stopped-machines')) return { status: 200, body: JSON.stringify(fixtureStoppedMachines(path)), contentType: 'application/json' };
      if (method === 'POST' && path === '/v1/stopped-machines/remove') return { status: 200, body: JSON.stringify(removeFixtureStopped((body as T.RemoveStoppedRequest).agents)), contentType: 'application/json' };
      if (method === 'GET' && path.startsWith('/v1/github/repos/search')) return { status: 200, body: JSON.stringify(repoSearch(path)), contentType: 'application/json' };
      if (method === 'GET' && path === '/v1/doctor' && firstRunDoctor) return { status: 200, body: JSON.stringify(firstRunDoctor), contentType: 'application/json' };
      if (method === 'GET' && path === '/v1/settings' && (defaultsSettings.claudeCodeUpdate || defaultsSettings.cockpitMode || defaultsSettings.adversarialReview || defaultsSettings.autoApproveBypass)) return { status: 200, body: JSON.stringify(defaultsSettings), contentType: 'application/json' };
      const page = pageRequest(method, path);
      if (page) return page;
      const sessions = sessionsRequest(method, path, body);
      if (sessions) return sessions;
      // No project has a saved base: Settings' Repository says so.
      if (method === 'GET' && /^\/v1\/projects\/[^/]+\/base$/.test(path)) return { status: 404, body: JSON.stringify({ error: 'no base' }), contentType: 'application/json' };
      // Files first: a past agent's are under /v1/archived-agents too.
      const files = filesRequest(method, path);
      if (files) return files;
      const past = pastRequest(method, path, body);
      if (past) return past;
      const recap = recapRequest(method, path);
      if (recap) return recap;
      const answer = await pullsRequest(method, path);
      if (answer) return answer;
      await devPullDelay(method, path);
      for (const answer of devRequests) {
        const res = answer(method, path, body);
        if (res) return res;
      }
      // Renaming a Claude account answers with what it carried over (the
      // ?accounts=1 scenario), and refuses a name one of the fixtures has.
      const rename = method === 'POST' ? /^\/v1\/auth\/claude\/([^/]+)\/rename$/.exec(path) : null;
      if (rename) {
        const name = (body as { name: string }).name;
        if (['default', 'work'].includes(name))
          return { status: 400, body: JSON.stringify({ error: `there is already a Claude Code account named "${name}": remove it first, or pick another name` }), contentType: 'application/json' };
        const got = { old: decodeURIComponent(rename[1]), name, projects: [PROJECT], agents: [`${PROJECT}/agent-01`, `${PROJECT}/lead`] };
        return { status: 200, body: JSON.stringify(got), contentType: 'application/json' };
      }
      // A merge (?app=pulls) is answered after a few seconds, longer than
      // GitHub's own, so what the app shows while it waits can be seen.
      if (method === 'GET' && devState.update && path === '/v1/update') return { status: 200, body: JSON.stringify(devState.update), contentType: 'application/json' };
      if (method === 'GET' && devState.setup && path === '/v1/setup') return { status: 200, body: JSON.stringify(devState.setup), contentType: 'application/json' };
      if (method === 'GET' && devState.memoryUsage && path === '/v1/usage/memory') return { status: 200, body: JSON.stringify(devState.memoryUsage), contentType: 'application/json' };
      // The disk guard with room everywhere, so DiskGuardPill shows nothing
      // rather than reading the catch-all's answer as a guard.
      // A chat's AI tools for its composer's picker: Claude Code, ready.
      // One of agent-41's background tasks, with its output (?chat=awaiting).
      const bg = method === 'GET' ? /\/chat\/background\/([^/?]+)(?:\?before=(\d+))?$/.exec(path) : null;
      if (bg) {
        const detail = awaitingOutput(decodeURIComponent(bg[1]), Number(bg[2] ?? 0));
        return detail ? { status: 200, body: JSON.stringify(detail), contentType: 'application/json' } : { status: 404, body: '{"error":"no such task"}', contentType: 'application/json' };
      }
      if (method === 'GET' && /^\/v1\/projects\/[^/]+\/chat\/runners$/.test(path)) {
        const runners: T.LeadRunners = { tool: 'claude', account: 'default', runners: [{ tool: 'claude', name: 'Claude Code', ready: true, installed: true }] };
        return { status: 200, body: JSON.stringify(runners), contentType: 'application/json' };
      }
      // The app's lists nothing here fills, empty: the catch-all's answer is
      // an object, and a view that maps over one takes the whole preview down.
      if (method === 'GET' && ['/v1/project-activity', '/v1/groups', '/v1/sections', '/v1/jobs', '/v1/limits'].includes(path)) {
        return { status: 200, body: '[]', contentType: 'application/json' };
      }
      if (method === 'GET' && path === '/v1/snaps') return { status: 200, body: '[]', contentType: 'application/json' };
      // Nobody shared with: a project's Settings → Sharing reads its peers.
      if (method === 'GET' && path === '/v1/share') {
        const share: T.ShareStatus = { name: 'preview', slots: 0, ready: true, peers: [], remotes: [] };
        return { status: 200, body: JSON.stringify(share), contentType: 'application/json' };
      }
      // Nothing running, for the sidebar's What's running count, which
      // reads the catch-all's object as a list without agents.
      if (method === 'GET' && (path === '/v1/processes' || path.startsWith('/v1/processes?'))) {
        const none: T.ProcessList = { agents: [], at: new Date().toISOString() };
        return { status: 200, body: JSON.stringify(none), contentType: 'application/json' };
      }
      // The search palette's answer, from the fixtures' projects and agents,
      // so its content rows can be seen beside the actions and settings.
      if (method === 'GET' && path.startsWith('/v1/search?')) {
        const q = (new URLSearchParams(path.slice(path.indexOf('?') + 1)).get('q') ?? '').toLowerCase();
        const has = (...texts: (string | undefined)[]) => q !== '' && texts.some((x) => x?.toLowerCase().includes(q));
        const projects = devState.projects.filter((p) => has(p.name, p.displayName)).map((p): T.SearchHit => ({ id: p.name, title: p.displayName || p.name, project: p.name }));
        const agents = (devState.agents ?? [])
          .filter((a) => has(a.title, a.name))
          .slice(0, 5)
          .map((a): T.SearchHit => ({ id: a.ref, title: a.title || a.name, project: a.project, agent: a.name }));
        const scope = new URLSearchParams(path.slice(path.indexOf('?') + 1)).get('project');
        const sessions = devSessionHits(q, scope);
        const results: T.SearchResults = {
          query: q,
          groups: [
            { kind: 'projects', hits: scope ? [] : projects, total: scope ? 0 : projects.length },
            { kind: 'sessions', hits: sessions, total: sessions.length },
            { kind: 'agents', hits: agents, total: agents.length },
          ],
        };
        return { status: 200, body: JSON.stringify(results), contentType: 'application/json' };
      }
      if (method === 'GET' && path === '/v1/restart-hold') {
        return { status: 200, body: JSON.stringify(devState.restartHold ?? { agents: [], chats: [] }), contentType: 'application/json' };
      }
      if (method === 'POST' && path === '/v1/restart-hold/resume') {
        // Resume all: every agent held goes back in line, as the daemon's does.
        const held: T.RestartHold = devState.restartHold ?? { agents: [], chats: [] };
        const res: T.ResumeAllResult = { agents: held.agents.length, chats: held.chats.length };
        for (const ref of held.agents) patchDevAgent(ref, { hold: undefined, state: 'running', chat: 'running', outcome: 'resuming' });
        devState.restartHold = { agents: [], chats: [] };
        seeded?.setQueryData(['agents'], devState.agents);
        seeded?.setQueryData<T.Fleet>(['fleet', PROJECT], (f) => f && { ...f, agents: f.agents.map((a) => (held.agents.includes(a.ref) ? { ...a, hold: undefined, state: 'running', chat: 'running', outcome: 'resuming' } : a)) });
        return { status: 200, body: JSON.stringify(res), contentType: 'application/json' };
      }
      if (method === 'GET' && path === '/v1/disk') return { status: 200, body: JSON.stringify({ level: 'ok', disks: [], paused: [], since: '', message: '' }), contentType: 'application/json' };
      if (method === 'POST' && path === '/v1/usage/disk/trim') {
        const trim = { at: new Date().toISOString(), bytes: 2.4 * 1024 ** 3 };
        if (devState.diskUsage) devState.diskUsage = { ...devState.diskUsage, trim };
        return { status: 200, body: JSON.stringify(trim), contentType: 'application/json' };
      }
      if (method === 'GET' && path === '/v1/usage/disk/database') {
        const space: T.DatabaseSpace = { bytes: 1423 * 1024 ** 2, free: 268 * 1024 ** 2, needed: 2566 * 1024 ** 2, available: 41 * 1024 ** 3, compressed: 912, toCompress: 238 };
        return { status: 200, body: JSON.stringify(space), contentType: 'application/json' };
      }
      if (method === 'POST' && path === '/v1/usage/disk/database/reclaim') {
        return { status: 200, body: JSON.stringify({ before: 1423 * 1024 ** 2, after: 911 * 1024 ** 2 } satisfies T.DatabaseReclaimed), contentType: 'application/json' };
      }
      if (method === 'GET' && path === '/v1/usage/disk/reclaim') {
        const day = 86400_000;
        const items: T.ReclaimItem[] = [
          { id: 'agentless:/w/agent-41', kind: 'agentless', project: PROJECT, path: `/home/dev/.local/share/agentbox/worktrees/${PROJECT}/agent-41`, bytes: 1.4 * 1024 ** 3 },
          { id: 'build:agent-99/node_modules', kind: 'build-output', project: PROJECT, agent: 'agent-99', path: 'node_modules', bytes: 1.2 * 1024 ** 3 },
          { id: 'build:agent-99/target', kind: 'build-output', project: PROJECT, agent: 'agent-99', path: 'native/target', bytes: 0.7 * 1024 ** 3 },
          { id: 'snapshot:agent-07', kind: 'snapshot', project: PROJECT, agent: 'agent-07', bytes: 0, at: new Date(Date.now() - 45 * day).toISOString() },
        ];
        const plan: T.ReclaimPlan = { items, bytes: items.reduce((n, it) => n + it.bytes, 0), kept: [{ project: PROJECT, path: `/home/dev/.local/share/agentbox/worktrees/${PROJECT}/agent-38`, reason: 'it has changes that are in no commit' }] };
        return { status: 200, body: JSON.stringify(plan), contentType: 'application/json' };
      }
      if (method === 'POST' && path === '/v1/usage/disk/reclaim') {
        return { status: 200, body: JSON.stringify({ removed: 4, bytes: 3.3 * 1024 ** 3 } satisfies T.ReclaimResult), contentType: 'application/json' };
      }
      if (method === 'GET' && devState.diskUsage && path === '/v1/usage/disk') return { status: 200, body: JSON.stringify(devState.diskUsage), contentType: 'application/json' };
      if (method === 'GET' && devState.cpuUsage && path.startsWith('/v1/usage/cpu')) return { status: 200, body: JSON.stringify(devState.cpuUsage), contentType: 'application/json' };
      if (method === 'GET' && path === '/v1/tools/installs') {
        const tools = devState.toolInstalls ?? toolInstallRows(() => true);
        return { status: 200, body: JSON.stringify({ tools } satisfies T.ToolInstalls), contentType: 'application/json' };
      }
      // A Claude Code login that starts and waits there: no page to approve in
      // the preview (the first run's login step, right after installing).
      if (method === 'POST' && path === '/v1/auth/claude/login') {
        const job: T.Job = { id: 'job-claude-login', kind: 'claude-login', target: 'default', status: 'running', createdAt: new Date().toISOString() };
        return { status: 202, body: JSON.stringify(job), contentType: 'application/json' };
      }
      if (method === 'GET' && path === '/v1/auth/claude/login/job-claude-login') {
        return { status: 200, body: JSON.stringify({ job: 'job-claude-login', account: 'default', status: 'running' } satisfies T.ClaudeLogin), contentType: 'application/json' };
      }
      const installing = method === 'POST' ? /^\/v1\/tools\/([^/]+)\/install$/.exec(path) : null;
      if (installing) {
        // An install that prints a few lines and is done a few seconds later,
        // as the daemon's would be on a fast connection.
        const tool = installing[1];
        const rows = devState.toolInstalls ?? toolInstallRows(() => true);
        const name = rows.find((r) => r.tool === tool)?.name ?? tool;
        const job: T.Job = { id: `job-install-${tool}`, kind: 'tool-install', target: tool, status: 'running', createdAt: new Date().toISOString() };
        devState.job = job;
        devState.jobLog = `==> Installing ${name} in AgentBox's machine\n==> Downloading ${name} with its official installer\n`;
        devState.toolInstalls = rows.map((r) => (r.tool === tool ? { ...r, job: job.id } : r));
        setTimeout(() => {
          devState.job = { ...job, status: 'succeeded', finishedAt: new Date().toISOString() };
          devState.jobLog += `==> ${name} is installed (6s)\n`;
          devState.toolInstalls = (devState.toolInstalls ?? []).map((r) => (r.tool === tool ? { ...r, installed: true, job: undefined } : r));
        }, 6_000);
        return { status: 202, body: JSON.stringify(job), contentType: 'application/json' };
      }
      if (method === 'GET' && devState.job && path === `/v1/jobs/${devState.job.id}`) return { status: 200, body: JSON.stringify(devState.job), contentType: 'application/json' };
      if (method === 'GET' && /^\/v1\/jobs\/[^/]+\/log$/.test(path)) return { status: 200, body: devState.jobLog ?? '', contentType: 'text/plain' };
      const stepsOf = method === 'GET' ? path.match(/^\/v1\/media\/([^/?]+)\/steps$/) : null;
      if (stepsOf) {
        const s = devState.mediaSteps?.[decodeURIComponent(stepsOf[1])];
        return s ? { status: 200, body: JSON.stringify(s), contentType: 'application/json' } : { status: 404, body: JSON.stringify({ error: 'not found' }), contentType: 'application/json' };
      }
      // The galleries read a page at a time, and their counts.
      if (method === 'GET' && (devState.media || devState.allMedia) && /^\/v1\/media(\/counts)?(\?|$)/.test(path))
        return { status: 200, body: JSON.stringify(devMedia(path)), contentType: 'application/json' };
      // A project's and an agent's lists and counts, paged and filtered as
      // GET /v1/media is: answering the whole gallery here drew every item
      // of a ?scale= gallery at once.
      const scoped = method === 'GET' && devState.media ? path.match(/^\/v1\/(?:projects\/([^/?]+)|agents\/([^/?]+)\/([^/?]+))\/media(\/counts)?(?:\?(.*))?$/) : null;
      if (scoped) {
        const q = new URLSearchParams(scoped[5] ?? '');
        q.set('project', decodeURIComponent(scoped[1] ?? scoped[2]));
        if (scoped[3]) q.set('agent', decodeURIComponent(scoped[3]));
        return { status: 200, body: JSON.stringify(devMedia(`/v1/media${scoped[4] ?? ''}?${q}`)), contentType: 'application/json' };
      }
      // Nothing is ready to review unless a scenario says so (dev/review.tsx).
      if (method === 'GET' && path.startsWith('/v1/review')) return { status: 200, body: JSON.stringify(pageOf([])), contentType: 'application/json' };
      // Outside the ?notify= scenarios the inbox has no questions: what fell
      // through to here instead wasn't a page.
      if (method === 'GET' && path.startsWith('/v1/notifications')) {
        const [, query = ''] = path.split('?');
        const asked = (devState.notifications ?? []).filter((n) => n.kind === 'question' && (!query.includes('unseen=1') || !n.seen));
        return { status: 200, body: JSON.stringify(pageOf(asked, query)), contentType: 'application/json' };
      }
      if (method === 'POST' && devState.notifications && path === '/v1/notifications/seen')
        return { status: 200, body: JSON.stringify(seeNotifications(body as T.SeeNotificationsRequest)), contentType: 'application/json' };
      if (method === 'POST' && path === '/v1/agents/stop') return stopAgents((body as T.StopAgentsRequest).refs ?? []);
      const started = method === 'POST' ? /^\/v1\/agents\/([^/]+)\/([^/]+)\/start$/.exec(path) : null;
      if (started && devState.agents) {
        const ref = `${decodeURIComponent(started[1])}/${decodeURIComponent(started[2])}`;
        devState.agents = devState.agents.map((a) => (a.ref === ref ? { ...a, state: 'running', chat: 'ready' } : a));
        return { status: 200, body: JSON.stringify(devState.agents.find((a) => a.ref === ref)), contentType: 'application/json' };
      }
      // The project's lifecycle hooks, in its Settings, and their editor.
      const hooked = hooksRequest(method, path, body);
      if (hooked) return hooked;
      // An agent's goal set or cleared (internal/daemon/goals.go): kept on
      // the agent, as the daemon's next agents list would have it.
      const goalOf = method === 'PUT' || method === 'DELETE' ? /^\/v1\/agents\/([^/]+)\/([^/]+)\/goal$/.exec(path) : null;
      if (goalOf && devState.agents) {
        const ref = `${decodeURIComponent(goalOf[1])}/${decodeURIComponent(goalOf[2])}`;
        const had = devState.agents.find((a) => a.ref === ref)?.goal;
        const spec = (typeof body === 'string' ? JSON.parse(body) : body) as T.GoalSpec | undefined;
        const goal: T.AgentGoal =
          method === 'PUT' && spec
            ? { objective: spec.objective.trim(), source: 'agentbox', status: 'active', checks: spec.checks, checked: 0, budget: spec.budget ?? 10, continuations: 0, updatedAt: new Date().toISOString() }
            : { ...had!, status: 'cleared', updatedAt: new Date().toISOString() };
        devState.agents = devState.agents.map((a) => (a.ref === ref ? { ...a, goal } : a));
        const res: T.GoalResult = { goal, told: method === 'PUT' ? 'turn' : undefined };
        return { status: 200, body: JSON.stringify(res), contentType: 'application/json' };
      }
      // No checkpoints: Timeline filters what it gets, and {} isn't a list.
      if (method === 'GET' && path.endsWith('/checkpoints')) return { status: 200, body: '[]', contentType: 'application/json' };
      if (method === 'GET' && path === '/v1/agents' && devState.agents) return { status: 200, body: JSON.stringify(devState.agents.map(serverPlaced)), contentType: 'application/json' };
      if (method === 'GET' && path === '/v1/projects') return { status: 200, body: JSON.stringify(devState.projects.map(serverPlaced)), contentType: 'application/json' };
      if (method === 'GET' && path === '/v1/auth') return { status: 200, body: JSON.stringify(devState.auth), contentType: 'application/json' };
      // Account profiles, kept as the daemon would (internal/daemon/accountprofiles.go).
      if (devState.accountProfiles && path.startsWith('/v1/auth/account-profiles')) {
        const json = (status: number, v: unknown) => ({ status, body: v === undefined ? '' : JSON.stringify(v), contentType: 'application/json' });
        const req = (typeof body === 'string' ? JSON.parse(body || '{}') : (body ?? {})) as Record<string, unknown>;
        const m = /^\/v1\/auth\/account-profiles(?:\/(\d+))?(\/projects)?$/.exec(path);
        const id = m?.[1] ? Number(m[1]) : 0;
        const list = devState.accountProfiles;
        if (method === 'GET' && !id) return json(200, list);
        if (method === 'POST' && !id) {
          const from = list.find((p) => p.id === req.from);
          const made: T.AccountProfile = { ...(from ?? list[0]), ...(from ? {} : { claudeAccount: '', codexAccount: '', allowedAccounts: {}, openCodeAccounts: {} }), id: Math.max(...list.map((p) => p.id)) + 1, name: String(req.name), default: false, projects: [] };
          list.push(made);
          return json(201, made);
        }
        const prof = list.find((p) => p.id === id);
        if (!prof) return json(404, { error: 'no such profile' });
        if (method === 'DELETE') {
          devState.accountProfiles = list.filter((p) => p !== prof);
          for (const p of devState.projects) if (p.accountProfile === id) Object.assign(p, { accountProfile: 1, accountProfileName: list[0].name });
          list[0].projects.push(...prof.projects);
          return json(204, undefined);
        }
        if (method === 'POST' && m?.[2]) {
          const names = (req.projects as string[]) ?? [];
          for (const p of list) p.projects = p.id === id ? [...new Set([...p.projects, ...names])] : p.projects.filter((n) => !names.includes(n));
          for (const p of devState.projects) if (names.includes(p.name)) Object.assign(p, { accountProfile: id, accountProfileName: prof.name });
          return json(204, undefined);
        }
        if (method === 'PATCH') {
          if (typeof req.name === 'string') prof.name = req.name;
          for (const k of ['claudeAccount', 'codexAccount', 'cursorAccount', 'geminiAccount', 'copilotAccount'] as const) if (typeof req[k] === 'string') prof[k] = req[k] as string;
          if (req.places) prof.places = { ...prof.places, ...(req.places as T.UpdateProfilePlaces) };
          prof.allowedAccounts = { ...prof.allowedAccounts };
          for (const [key, l] of Object.entries((req.allowedAccounts as Record<string, string[]>) ?? {})) {
            if (l.length > 0) prof.allowedAccounts[key] = l;
            else delete prof.allowedAccounts[key];
          }
          return json(200, prof);
        }
      }
      // Picking a project's GitHub account, and renaming one (?github=1),
      // change what the two above answer, the way the daemon's would.
      const patched = method === 'PATCH' ? /^\/v1\/projects\/([^/]+)$/.exec(path) : null;
      const req = body as Partial<T.UpdateProjectRequest> | undefined;
      if (patched && req?.githubAccount !== undefined) {
        const project = devState.projects.find((p) => p.name === decodeURIComponent(patched[1]))!;
        project.githubAccount = req.githubAccount;
        return { status: 200, body: JSON.stringify(project), contentType: 'application/json' };
      }
      if (patched && req?.places) {
        const project = devState.projects.find((p) => p.name === decodeURIComponent(patched[1]))!;
        const change = req.places;
        const from = devState.accountProfiles?.find((p) => p.id === project.accountProfile)?.places ?? project.places;
        const own = { ownAllowed: change.ownAllowed ?? (change.allowed || change.allComputers !== undefined ? true : project.places.ownAllowed), ownDefault: change.ownDefault ?? (change.default ? true : project.places.ownDefault) };
        project.places = { ...project.places, ...change, ...(own.ownAllowed ? {} : { allComputers: from.allComputers, allowed: from.allowed }), ...(own.ownDefault ? {} : { default: from.default }), ...own };
        return { status: 200, body: JSON.stringify(project), contentType: 'application/json' };
      }
      // And the tool its agents run and what they start on with it, which a
      // new tool clears unless it is given too (SetProjectAgentDefaults).
      if (patched && (req?.agentTool !== undefined || req?.agentModel !== undefined || req?.agentEffort !== undefined || req?.agentContextWindow !== undefined || req?.agentMode !== undefined)) {
        const project = devState.projects.find((p) => p.name === decodeURIComponent(patched[1]))!;
        if (req.agentTool !== undefined && req.agentTool !== project.agentTool) {
          Object.assign(project, { agentTool: req.agentTool, agentModel: '', agentEffort: '', agentContextWindow: '', agentMode: '' });
        }
        for (const key of ['agentModel', 'agentEffort', 'agentContextWindow', 'agentMode'] as const) {
          if (req[key] !== undefined) project[key] = req[key]!;
        }
        return { status: 200, body: JSON.stringify(project), contentType: 'application/json' };
      }
      // A project choosing a tool's accounts itself, or going back to its
      // profile's (ProjectProfileRow).
      if (patched && req?.accountOverrides !== undefined) {
        const project = devState.projects.find((p) => p.name === decodeURIComponent(patched[1]))!;
        project.accountOverrides = req.accountOverrides;
        return { status: 200, body: JSON.stringify(project), contentType: 'application/json' };
      }
      // And a project's own ticks and stars for a tool it overrides (ProjectProfileRow).
      if (patched && (req?.allowedAccounts !== undefined || req?.codexAccount !== undefined || req?.claudeAccount !== undefined || req?.openCodeAccounts !== undefined)) {
        const project = devState.projects.find((p) => p.name === decodeURIComponent(patched[1]))!;
        project.allowedAccounts = { ...project.allowedAccounts };
        for (const [key, list] of Object.entries(req.allowedAccounts ?? {})) {
          if (list.length > 0) project.allowedAccounts[key] = list;
          else delete project.allowedAccounts[key];
        }
        project.claudeAccounts = project.allowedAccounts.claude ?? [];
        if (req.claudeAccount !== undefined) project.claudeAccount = req.claudeAccount;
        if (req.codexAccount !== undefined) project.codexAccount = req.codexAccount;
        if (req.openCodeAccounts !== undefined) project.openCodeAccounts = req.openCodeAccounts;
        return { status: 200, body: JSON.stringify(project), contentType: 'application/json' };
      }
      // And so does turning the project's Pull requests tab off or on.
      if (patched && req?.pullRequests !== undefined) {
        const project = devState.projects.find((p) => p.name === decodeURIComponent(patched[1]))!;
        project.pullRequests = req.pullRequests;
        return { status: 200, body: JSON.stringify(project), contentType: 'application/json' };
      }
      const renameGitHub = method === 'POST' ? /^\/v1\/auth\/github\/([^/]+)\/rename$/.exec(path) : null;
      if (renameGitHub && devState.auth) {
        const old = decodeURIComponent(renameGitHub[1]);
        const name = (body as { name: string }).name;
        const accounts = devState.auth.githubAccounts;
        if (accounts.some((a) => a.name === name))
          return { status: 400, body: JSON.stringify({ error: `there is already a GitHub account named "${name}": remove it first, or pick another name` }), contentType: 'application/json' };
        devState.auth = { ...devState.auth, githubAccounts: accounts.map((a) => (a.name === old ? { ...a, name } : a)).sort((a, b) => a.name.localeCompare(b.name)) };
        const projects = devState.projects.filter((p) => p.githubAccount === old);
        for (const p of projects) p.githubAccount = name;
        const got = { old, name, projects: projects.map((p) => p.name), agents: [`${PROJECT}/agent-01`] };
        return { status: 200, body: JSON.stringify(got), contentType: 'application/json' };
      }
      // Dismissing the lead's permission card, or marking a question resolved,
      // settles it the way the daemon does: the card through the chat's event.
      const dismissedCard = method === 'POST' && /\/chat\/agent-permissions\/([^/]+)\/dismiss$/.exec(path);
      if (dismissedCard) {
        const item = leadPermissionCard(new Date().toISOString(), 'cancelled');
        setTimeout(() => devEmit('chat', { agent: `${PROJECT}/lead`, seq: ++devChatSeq, item } satisfies T.ChatEvent), 50);
        return { status: 200, body: JSON.stringify(item), contentType: 'application/json' };
      }
      const resolved = method === 'POST' && /\/questions\/([^/]+)\/dismiss$/.exec(path);
      const closing = resolved && buildFixtures().questions.find((q) => q.id === decodeURIComponent(resolved[1]));
      if (closing) {
        return { status: 200, body: JSON.stringify({ ...closing, status: 'cancelled', answer: 'resolved in chat' }), contentType: 'application/json' };
      }
      // Answering a credential request gives back the question, answered, the
      // way the daemon does, so the rail and the chat can both be seen to
      // settle.
      const answered = method === 'POST' && /\/questions\/([^/]+)\/credential$/.exec(path);
      const question = answered && buildFixtures().questions.find((q) => q.id === decodeURIComponent(answered[1]));
      const reply = question ? { ...question, status: 'answered', answeredBy: 'user', answer: 'You have the GitHub account "default" now.' } : {};
      return { status: 200, body: JSON.stringify(reply), contentType: 'application/json' };
    },
    connection: async () => ({ state: 'connected' }),
    onConnection: () => () => {},
    onEvent: (fn: (event: unknown) => void) => {
      devEventListeners.add(fn);
      return () => devEventListeners.delete(fn);
    },
    staleDaemon: async () => devState.staleDaemon ?? null,
    onStaleDaemon: () => () => {},
    restartStaleDaemon: async () => {},
    // The mouse's side buttons and trackpad swipes, which only main sees.
    nav: { onGo: () => () => undefined },
    info: async () => ({ socket: '/run/user/1000/agentbox.sock', version: devState.appVersion ?? 'preview', electron: '38.1.0', packaged: false, platform: 'darwin' }),
    stream: { open: async () => 0, write: () => {}, close: () => {}, onOpened: () => () => {}, onData: () => () => {}, onExited: () => () => {} },
    cli: { status: async () => devState.cli ?? {}, install: async () => ({}) },
    hostSetup: { status: async () => devState.hostSetup ?? {}, run: async () => ({ restarted: false }), onOutput: () => () => {}, budget: async () => {} },
    appUpdate: { support: async () => ({ inPlace: true, kind: 'mac' }), start: async () => ({ ok: true }), onProgress: () => () => {} },
    vmMigrate: { status: async () => devState.migration ?? null, run: async () => {}, removeOld: async () => {}, onOutput: () => () => {} },
    vm: fakeVM(),
    hubs: {
      list: async () => devHubs,
      login: async () => ({}),
      logout: async () => {},
      environments: devEnvironments,
      pairing: async () => ({}),
      decide: async () => ({}),
      devices: async () => [],
      revokeDevice: async () => {},
    },
    target: devServerInfo ? devTarget : { get: async () => ({ kind: 'local' }), set: async (t: unknown) => t, onChange: () => () => {} },
    mediaUrl: (id: string) => mediaFiles.get(id) ?? '',
    mediaThumbUrl: (id: string) => mediaThumbs.get(id) ?? mediaFiles.get(id) ?? '',
    chatImageUrl: (path: string) => (path.includes('/chat/files/') ? toneUrl() : (pagePageUrl(path) ?? '')),
    pageThumb: (path: string) => pageThumbUrl(path),
    // No render host here: a chat's page is its frame's srcdoc (RichBlock).
    // A page as main/renders.ts serves it: its own opaque origin and policy,
    // here a blob with the policy in a <meta> (where sandbox can't go; the
    // frame's own attribute sandboxes it).
    renderUrl: async (html: string, network: boolean) => {
      const policy = renderPolicy(network).replace(/; sandbox [^;]*$/, '');
      return URL.createObjectURL(new Blob([injectHead(html, `<meta http-equiv="Content-Security-Policy" content="${policy}">`)], { type: 'text/html' }));
    },
    report: { sections: async () => [], windowError: () => {}, onAppError: () => () => {}, onMainLag: () => () => {}, openLogs: async () => '', send: async () => 'sent' as const },
    pickDirectory: async () => null,
    pickFile: async () => null,
    pickSaveFile: async () => null,
    setLanguage: () => {},
    openPath: async () => '',
    openChatFile: async () => '',
    // As if saved where the dialog offers, for the toast Share shows.
    saveShare: async (_path: string, name: string) => `/home/you/Downloads/${name}`,
    showShare: async () => {},
    showItem: async () => {},
    editors: {
      list: async () => [
        { id: 'vscode', name: 'VS Code' },
        { id: 'zed', name: 'Zed' },
      ],
      open: async () => ({ name: 'VS Code' }),
    },
    openExternal: async () => {},
    notify: async () => false,
    hostPower: async () => ({ onBattery: false }),
    onHostPower: () => () => {},
    keepAwake: async () => {},
    tray: { settings: async () => ({ keepRunning: false }), set: async (next: { keepRunning?: boolean }) => ({ keepRunning: false, ...next }), reviewing: () => {}, onOpen: () => () => {} },
    onNotificationClick: () => () => {},
    badge: () => {},
    copyText: () => {},
    readText: async () => '',
    copyImage: () => {},
    saveImage: async () => false,
  };
}

// seedNightly is the ?nightly=1 scenario: the app a nightly build, on the
// nightly channel with a newer nightly out, so the sidebar wears its sky and
// badge and Settings shows the channel. Switching to Stable in Settings offers
// the latest stable, lower than this nightly, the way internal/update's Offer
// does.
const nightlyVersion = '0.11.0-nightly.20260929.12';
function nightlyStatus(current: string, channel: string): T.UpdateStatus {
  const available =
    channel === 'nightly'
      ? { version: '0.11.0-nightly.20260930.13', url: 'https://github.com/leciric/agentbox/releases/tag/v0.11.0-nightly.20260930.13' }
      : { version: '0.10.0', url: 'https://github.com/leciric/agentbox/releases/tag/v0.10.0' };
  return { current, enabled: true, channel, nightly: true, available, checkedAt: new Date().toISOString() };
}
export function seedNightly(queryClient: QueryClient): void {
  devState.appVersion = nightlyVersion;
  devState.update = nightlyStatus(nightlyVersion, 'nightly');
  queryClient.setQueryData(['update'], devState.update);
  queryClient.setQueryData(['app-info'], { socket: '/run/user/1000/agentbox.sock', version: nightlyVersion, electron: '38.1.0', packaged: true, platform: 'linux' });
}

// seedRestartHold is the ?restarthold=1 scenario: AgentBox stopped
// unexpectedly (the VM went down with it running), so the project's two
// oldest agents and its chat wait for you instead of resuming at once
// (daemon/restart.go), On hold, with Resume all over the page.
export function seedRestartHold(queryClient: QueryClient): void {
  const held = (devState.agents ?? []).filter((a) => a.project === PROJECT).slice(-2).map((a) => a.ref);
  const over = { hold: 'restart', state: 'stopped', chat: 'ready', outcome: undefined } as const;
  for (const ref of held) patchDevAgent(ref, over);
  queryClient.setQueryData(['agents'], devState.agents);
  queryClient.setQueryData<T.Fleet>(['fleet', PROJECT], (f) => f && { ...f, agents: f.agents.map((a) => (held.includes(a.ref) ? { ...a, ...over } : a)) });
  devState.restartHold = {
    unexpected: true,
    why: 'the VM went down 6 times in 34 minutes',
    since: new Date(Date.now() - 4 * 60_000).toISOString(),
    agents: held,
    chats: [`${PROJECT}/lead`],
  };
}

// seedStaleDaemon is the ?olddaemon=1 scenario: the app updated to a nightly while
// a job ran, and the daemon still the release before it (main/daemon.ts).
export function seedStaleDaemon(): void {
  devState.staleDaemon = { daemon: '0.15.0', app: nightlyVersion, jobs: 2 };
}

// richStreamText is an answer caught mid-stream ('open': a page's fence not
// yet closed) or with a closed page taller than its frame ('tall').
export function richStreamText(which: 'open' | 'tall'): string {
  const fence = '```';
  const rows = Array.from({ length: which === 'tall' ? 40 : 6 }, (_, i) => `<div style="padding:6px 0;border-bottom:1px solid #8884">Row ${i + 1}</div>`);
  return ['Here is the page:', '', `${fence}html preview`, '<!doctype html><html><body><h3>Tall page</h3>', ...rows, ...(which === 'tall' ? ['</body></html>', fence, '', 'And that was all.'] : [])].join('\n');
}

// statusChat is an agent in the middle of a turn, asked how it's going: with
// side, the side responder answered it (a status item, the agent untouched);
// without, the question went to the agent as an aside, as before it.
export function statusChat(ref: string, side: boolean): T.ChatThread {
  const at = (ago: number) => new Date(Date.now() - ago).toISOString();
  const tool = (id: string, ago: number, t: Omit<T.ChatTool, 'callId'>): T.ChatItem => ({ id, turn: 'u1', kind: 'tool', tool: { callId: id, ...t }, createdAt: at(ago), updatedAt: at(ago) });
  const question = 'did the tests pass?';
  return {
    agent: ref,
    seq: 1,
    session: { state: 'running', tool: 'claude', turnStartedAt: at(14 * 60_000), options: [], commands: [] },
    items: [
      { id: 'u1', turn: 'u1', kind: 'user', text: 'Add retries with backoff to the webhook sender, with tests.', createdAt: at(14 * 60_000), updatedAt: at(14 * 60_000) },
      {
        id: 'p1',
        turn: 'u1',
        kind: 'plan',
        plan: [
          { content: 'Add a retry policy to the sender', status: 'completed' },
          { content: 'Cover it with tests', status: 'completed' },
          { content: 'Open the pull request', status: 'in_progress' },
        ],
        createdAt: at(12 * 60_000),
        updatedAt: at(3 * 60_000),
      },
      tool('t1', 9 * 60_000, { name: 'Edit', title: 'Edit internal/webhook/sender.go', kind: 'edit', status: 'completed', paths: ['internal/webhook/sender.go'] }),
      tool('t2', 6 * 60_000, { name: 'Bash', title: 'go test ./internal/webhook/...', kind: 'execute', status: 'completed', command: 'go test ./internal/webhook/...', output: 'ok  \tagentbox/internal/webhook\t1.84s' }),
      { id: 'a1', turn: 'u1', kind: 'assistant', text: 'The retry tests pass. Pushing the branch and opening the pull request next.', createdAt: at(4 * 60_000), updatedAt: at(4 * 60_000) },
      tool('t3', 2 * 60_000, { name: 'Bash', title: 'git push -u origin agentbox/webhook-retries', kind: 'execute', status: 'in_progress', command: 'git push -u origin agentbox/webhook-retries' }),
      side
        ? {
            id: 's1',
            turn: 'u1',
            kind: 'status',
            text: question,
            status: {
              state: 'answered',
              asked: true,
              model: 'haiku',
              asOf: at(2 * 60_000),
              answer:
                'Yes — `go test ./internal/webhook/...` passed 6 minutes ago (`ok agentbox/internal/webhook 1.84s`). It has finished the retry policy and its tests, and is pushing the branch to open the pull request (as of 2 minutes ago).',
            },
            createdAt: at(20_000),
            updatedAt: at(15_000),
          }
        : { id: 's1', turn: 'u1', kind: 'aside', text: question, delivery: 'sent', createdAt: at(20_000), updatedAt: at(19_000) },
    ],
  };
}

// hooksRequest answers the hook editor (components/ProjectHooks.tsx) the
// way internal/daemon/hooks.go would, on a list kept for the page's life:
// ?hooks=empty starts it empty, and ?hookError=1 makes every save refused
// with the daemon's error for a placeholder that names no variable. The
// project's connectors are Linear and Slack, signed in, and a signed-out
// GitHub whose tools can't be listed.
let devHooks: T.Hook[] | undefined;
function hooksRequest(method: string, path: string, body: unknown): { status: number; body: string; contentType: string } | undefined {
  const json = (status: number, value: unknown) => ({ status, body: JSON.stringify(value), contentType: 'application/json' });
  const q = new URLSearchParams(location.search);
  devHooks ??= q.get('hooks') === 'empty' ? [] : hookFixtures();
  if ((method === 'GET' || method === 'PUT') && /^\/v1\/projects\/[^/]+\/sync$/.test(path)) return json(200, projectSyncFixture());
  if (method === 'GET' && /^\/v1\/projects\/[^/]+\/connectors$/.test(path)) return json(200, hookConnectorFixtures());
  const tools = method === 'GET' ? /^\/v1\/projects\/[^/]+\/connectors\/([^/]+)\/tools$/.exec(path) : null;
  if (tools) {
    const list = hookToolFixtures[decodeURIComponent(tools[1])];
    return list ? json(200, list) : json(400, { error: 'github: the connector is signed out: sign in again under Settings → Connectors' });
  }
  if (method === 'GET' && /^\/v1\/projects\/[^/]+\/hooks$/.test(path)) return json(200, devHooks);
  const req = (typeof body === 'string' ? JSON.parse(body) : body) as T.HookRequest & T.HookTestRequest;
  const refused = () => json(400, { error: '{{ticket}} names no variable: use one of agent, title, task, branch, model, ai, project, how, pr.url, pr.number, vars.<name>, or alternatives like {{a | b}}' });
  if (method === 'POST' && /^\/v1\/projects\/[^/]+\/hooks$/.test(path)) {
    if (q.get('hookError')) return refused();
    const now = new Date().toISOString();
    const hook: T.Hook = {
      id: `h${devHooks.length + 10}`,
      project: PROJECT,
      name: req.name ?? '',
      event: req.event ?? 'before_create',
      connector: req.connector ?? '',
      tool: req.tool ?? '',
      arguments: req.arguments ?? '{}',
      required: req.required,
      when: req.when || undefined,
      timeoutSeconds: req.timeoutSeconds || 30,
      runs: 0,
      failed: 0,
      createdBy: 'user',
      createdAt: now,
      updatedAt: now,
    };
    devHooks = [...devHooks, hook];
    return json(201, hook);
  }
  const one = /^\/v1\/projects\/[^/]+\/hooks\/([^/]+)(\/test)?$/.exec(path);
  const hook = one && devHooks.find((h) => h.id === decodeURIComponent(one[1]));
  if (!one || !hook) return undefined;
  if (method === 'PATCH') {
    if (q.get('hookError')) return refused();
    const changed: T.Hook = { ...hook, ...req, when: req.when || undefined, updatedAt: new Date().toISOString() };
    devHooks = devHooks.map((h) => (h.id === hook.id ? changed : h));
    return json(200, changed);
  }
  if (method === 'DELETE') {
    devHooks = devHooks.filter((h) => h.id !== hook.id);
    return { status: 204, body: '', contentType: 'application/json' };
  }
  if (method === 'POST' && one[2]) {
    const agent = req.agent || 'agent-sample';
    const title = req.agent ? 'Reminders page' : 'Sample agent';
    const args = hook.arguments.replaceAll('{{title}}', title).replaceAll('{{agent}}', agent).replaceAll('{{task}}', 'The task the agent would be given.').replaceAll('{{branch}}', `agentbox/${agent}`);
    const run: T.HookRun = { hook: hook.id, name: hook.name, event: hook.event, agent, test: true, dryRun: !req.call, ok: true, arguments: args, at: new Date().toISOString(), durationMs: req.call ? 912 : 3 };
    if (req.call) run.result = '{"issue":{"id":"AGB-1302","url":"https://linear.app/acme/issue/AGB-1302/sample-agent","state":"Todo"}}';
    return json(200, run);
  }
  return undefined;
}

function hookConnectorFixtures(): T.Connector[] {
  const at = new Date(Date.now() - 86_400_000).toISOString();
  const base = { scope: 'project', project: PROJECT, auth: 'oauth', enabled: true, status: 'connected', updatedAt: at, agents: [] };
  return [
    { ...base, name: 'linear', url: 'https://mcp.linear.app/mcp' },
    { ...base, name: 'slack', url: 'https://mcp.slack.com/mcp' },
    { ...base, name: 'github', url: 'https://api.githubcopilot.com/mcp/', status: 'signed_out' },
  ];
}

const hookToolFixtures: Record<string, T.ConnectorTool[]> = {
  linear: [
    { name: 'create_issue', title: 'Create issue', description: 'Create an issue in a team' },
    { name: 'update_issue', title: 'Update issue', description: 'Change an issue’s state, title or description' },
    { name: 'create_comment', title: 'Comment on issue' },
    { name: 'list_teams' },
  ],
  slack: [{ name: 'post_message', title: 'Post a message' }, { name: 'add_reaction' }],
};

// hookFixtures are a project's lifecycle hooks: a ticket opened for every
// agent, a required one that last failed, and the ticket closed with the
// pull request, its arguments as long as a real template gets.
export function hookFixtures(): T.Hook[] {
  const at = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
  const base = { project: PROJECT, createdBy: 'lead', createdAt: at(3000), updatedAt: at(3000), timeoutSeconds: 30 };
  return [
    {
      ...base,
      id: 'h1',
      name: 'linear-ticket',
      event: 'before_create',
      connector: 'linear',
      tool: 'create_issue',
      arguments: '{"team":"AGB","title":"{{title}}","description":"{{task}}\\n\\nAgent {{agent}} on {{branch}}","labels":["agentbox"]}',
      required: true,
      when: '!vars.ticket',
      runs: 42,
      failed: 1,
      lastRun: {
        hook: 'h1',
        name: 'linear-ticket',
        event: 'before_create',
        agent: 'agent-97',
        ok: true,
        arguments: '{"team":"AGB","title":"Reminders page","description":"Build the reminders page with a list and an editor"}',
        result: '{"issue":{"id":"AGB-1288","url":"https://linear.app/acme/issue/AGB-1288/reminders-page","state":"Todo"}}',
        at: at(2),
        durationMs: 840,
      },
    },
    {
      ...base,
      id: 'h2',
      name: 'slack-post',
      event: 'before_create',
      connector: 'slack',
      tool: 'post_message',
      arguments: '{"channel":"#agents","text":"{{agent}} started: {{title}}"}',
      runs: 40,
      failed: 3,
      lastRun: {
        hook: 'h2',
        name: 'slack-post',
        event: 'before_create',
        agent: 'agent-97',
        ok: false,
        error: 'the connector slack is signed out: sign in again under Settings → Connectors',
        arguments: '{"channel":"#agents","text":"agent-97 started: Reminders page"}',
        at: at(2),
        durationMs: 120,
      },
    },
    {
      ...base,
      id: 'h3',
      name: 'close-ticket',
      event: 'after_retire',
      connector: 'linear',
      tool: 'update_issue',
      arguments: '{"id":"{{before.linear-ticket.json.issue.id}}","state":"Done","comment":"{{how}}: {{pr.url}}"}',
      timeoutSeconds: 60,
      runs: 0,
      failed: 0,
    },
  ];
}
// The Connect account's computers that ?mounted=1 mounts agents and a lead
// session of: the ones /v1/connect/machines lists with ?connect=linked.
export const studioMac: T.OnComputer = { id: 'k3d9x2m1pq', name: 'Studio Mac', online: true };
export const buildBox: T.OnComputer = { id: 'h5c1v7l9ds', name: 'build-box', online: false };

// mountedAgents are the agents ?mounted=1 adds: named `<name>@<computer>`, as
// the daemon names them, so their refs never clash with this computer's.
export function mountedAgents(): T.Agent[] {
  return [
    agent({ ref: `${PROJECT}/agent-07@${studioMac.id}`, title: 'Profile the slow dashboard query', chat: 'running', interface: 'chat', branch: 'agentbox/agent-07', computer: studioMac }),
    agent({ ref: `${PROJECT}/agent-08@${buildBox.id}`, title: 'Nightly build cache', chat: 'ready', interface: 'chat', branch: 'agentbox/agent-08', computer: buildBox }),
  ];
}

// offlineComputer is the Connect computer that is off in ?mounted=offline.
const offlineComputer: T.OnComputer = { id: 'phxdcq3ufs', name: 'ab-desktop-3lkg3ki', online: false };

// offlineMountedAgents are the rows GET /v1/agents gave for a Connect
// computer that is off (connectview.go's syncedAgents), as JSON has them: the
// empty strings, the -03:00 times, and the row a failed create's notice once
// made of an agent's title.
export function offlineMountedAgents(): T.Agent[] {
  const computer = offlineComputer;
  const row = (name: string, title: string, more: Partial<T.Agent>): T.Agent =>
    ({
      ref: `${PROJECT}/${name}@${computer.id}`, project: PROJECT, name: `${name}@${computer.id}`, title,
      instance: '', ai: 'claude', autonomous: false, branch: `agentbox/${name}`, baseRef: 'main', baseCommit: '', worktree: '',
      source: '', claudeAccount: '', githubAccount: '', interface: 'chat', state: 'stopped', ip: '',
      createdAt: '2026-12-15T21:04:11-03:00', computer, ...more,
    }) as T.Agent;
  return [
    row('agent-116', 'Map the Oath cards', {}),
    row('agent-117', 'Deck import from text', { state: 'running', createdAt: '2026-12-16T09:12:40.118-03:00' }),
    row('agent-118', 'Rune cost curve', { createdAt: '2026-12-16T10:01:02Z' }),
    row('agent-119', 'Battlefield layout', {}),
    row('agent-120', 'Card search by keyword', { createdAt: '2026-12-16T11:30:00-03:00' }),
    row('Lampwright third Oath', 'Lampwright third Oath', { ai: '', interface: '', branch: '', baseRef: '' }),
  ];
}

// remoteAgents are agents the lead runs on the user's other machines, one of
// each status the rail tells apart, one with a long title on a machine with a
// long name, for the rail's width, and one on a paired AgentBox's computer.
export function remoteAgents(): T.RemoteAgent[] {
  const at = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
  return [
    { machine: 'Laptop', machineId: 'connect:m2laptop', name: 'agent-05', title: 'Sync fixtures', status: 'working', reach: T.ReachOnline, updatedAt: at(3), synced: true },
    { machine: 'vps', machineId: 'env_2', name: 'agent-03', title: 'Reminders page', branch: 'agentbox/reminders', status: 'working', reach: T.ReachOnline, updatedAt: at(2) },
    { machine: 'vps', machineId: 'env_2', name: 'agent-04', title: 'Paginate the API', status: 'asking', summary: 'Should the reminders page paginate, or load them all?', reach: T.ReachOnline, updatedAt: at(5) },
    { machine: 'home-workstation-with-gpu', machineId: 'env_3', name: 'agent-01', title: 'Move every scheduled reminder to the new background queue without losing the ones already due', status: 'done', summary: 'Opened #412', prUrl: 'https://github.com/acme/hello/pull/412', reach: T.ReachOnline, updatedAt: at(40) },
    { machine: 'vps', machineId: 'env_2', name: 'agent-02', title: 'CSV export', branch: 'agentbox/csv-export', status: 'failed', summary: 'The export tests time out', reach: T.ReachOnline, updatedAt: at(90) },
    // A paired AgentBox's computer (sharemachines.go): Bob's, and in Bob's
    // view of the project his own.
    { machine: 'Bob', machineId: 'share:peer_1', name: 'agent-02', title: 'Dark mode', status: 'working', shared: true, here: true, reach: T.ReachOnline, updatedAt: at(1) },
  ];
}

// awayAgents are the fleet's agents on computers that are off (?away=1):
// offlineComputer's, one of them waiting for review, one whose title is long,
// one its project isn't synced for, and a hub machine's.
export function awayAgents(): T.RemoteAgent[] {
  const at = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString();
  const there = { machine: offlineComputer.name, machineId: `connect:${offlineComputer.id}`, reach: T.ReachOffline };
  return [
    { ...there, name: 'agent-131', title: 'Lampwright: third Oath card', branch: 'agentbox/agent-131', status: 'done', synced: true, review: true, updatedAt: at(5) },
    { ...there, name: 'agent-117', title: 'Deck import from text, with the errors of every line that can’t be read shown beside it', branch: 'agentbox/agent-117', status: 'working', synced: true, updatedAt: at(6) },
    { ...there, name: 'agent-120', title: 'Card search by keyword', branch: 'agentbox/agent-120', status: 'failed', updatedAt: at(30) },
    { machine: 'vps', machineId: 'env_2', name: 'agent-03', title: 'Reminders page', branch: 'agentbox/reminders', status: 'asking', reach: T.ReachOffline, updatedAt: at(50) },
  ];
}

// syncedAgents is GET …/synced-agents: remoteAgents' synced one, on the
// laptop, which Continue here carries on here.
export function syncedAgents(): T.SyncedAgent[] {
  const at = new Date(Date.now() - 3 * 60_000).toISOString();
  return [
    { id: 'agt_7f3a', name: 'agent-05', title: 'Sync fixtures', ai: 'claude', branch: 'agentbox/sync-fixtures', status: 'ready', activity: 'working', computer: 'm2laptop', computerName: 'Laptop', updatedAt: at, syncedAt: at, wip: '3e1f0c2d9a7b' },
    { id: 'agt_131', name: 'agent-131', title: 'Lampwright: third Oath card', ai: 'claude', branch: 'agentbox/agent-131', status: 'ready', activity: 'done', computer: offlineComputer.id, computerName: offlineComputer.name, updatedAt: at, syncedAt: at, wip: '9b1f0c2d9a7b' },
  ];
}

// The chats' sessions, by project, as the dev bridge keeps them: the
// fixtures' project has the one it always had, an incident's and a quiet
// one's, each in its colour; any other has its chat alone. A session opened here joins them.
const sessionsByProject = new Map<string, T.LeadSession[]>();
function devSessions(project: string): T.LeadSession[] {
  let list = sessionsByProject.get(project);
  if (!list) {
    const at = (ago: number) => new Date(Date.now() - ago).toISOString();
    list =
      project === PROJECT
        ? [
            { project, id: 'main', ref: `${project}/lead`, topic: 'Chat', color: 'lilac', chat: 'running', status: 'working', agents: 3, createdAt: at(86_400_000), activeAt: at(60_000) },
            { project, id: 'prod-login-500s', ref: `${project}/lead.prod-login-500s`, topic: 'Prod: login 500s', color: 'peach', chat: 'ready', status: 'needsYou', needsYou: 2, agents: 2, createdAt: at(3_600_000), activeAt: at(120_000), last: { kind: 'assistant', text: 'agent-41 found it: the session cookie.', at: at(120_000) } },
            { project, id: 'onboarding-copy', ref: `${project}/lead.onboarding-copy`, topic: 'Onboarding copy', color: 'mint', chat: 'ready', status: 'idle', agents: 2, createdAt: at(1_800_000), activeAt: at(900_000), last: { kind: 'assistant', text: 'Drafted the three welcome screens.', at: at(900_000) } },
          ]
        : [{ project, id: 'main', ref: `${project}/lead`, topic: 'Chat', color: 'sky', chat: 'ready', agents: 0, createdAt: at(3_600_000), activeAt: at(3_600_000) }];
    // ?tabgroups=1: eleven sessions, two pinned, three tab groups (devGroups)
    // and one loose, as the mockups had them; you are in Desktop UI's "Chat".
    // ?tabgroups=flat: the same sessions in no group, as the row was before groups.
    const tabgroups = new URLSearchParams(location.search).get('tabgroups');
    if (project === PROJECT && (tabgroups === '1' || tabgroups === 'flat')) {
      const at = (ago: number) => new Date(Date.now() - ago).toISOString();
      const old = { createdAt: at(7_200_000), activeAt: at(600_000) };
      const s = (id: string, topic: string, color: string, more: Partial<T.LeadSession> = {}): T.LeadSession => ({
        project, id, ref: id === 'main' ? `${project}/lead` : `${project}/lead.${id}`, topic, color, chat: 'ready', status: 'idle', agents: 0, ...old, ...more,
      });
      list = [
        s('release', 'Release 0.17', 'rose', { pinned: true, status: 'needsYou', needsYou: 2, agents: 1 }),
        s('inbox', 'Inbox triage', 'lilac', { pinned: true }),
        s('main', 'Session tab groups', 'sky', { group: 'ui', status: 'working', chat: 'running', agents: 2 }),
        s('sidebar', 'Sidebar drag order', 'mint', { group: 'ui', agents: 1, unread: true, last: { kind: 'assistant', text: 'Done.', at: at(60_000) } }),
        s('light', 'Light theme contrast pass', 'peach', { group: 'ui' }),
        s('wsl', 'WSL install flow', 'rose', { group: 'win', status: 'failed', chat: 'error', agents: 1 }),
        s('nsis', 'Native installer (NSIS)', 'sky', { group: 'win', status: 'needsYou', needsYou: 1, agents: 1 }),
        s('pipe', 'Named pipe relay', 'lilac', { group: 'win', status: 'working', chat: 'running', agents: 3 }),
        s('agents-md', 'AGENTS.md rewrite', 'mint', { group: 'docs' }),
        s('changelog', 'Changelog cleanup', 'peach', { group: 'docs', unread: true, last: { kind: 'assistant', text: 'Rewrote six lines.', at: at(120_000) } }),
        s('oauth', 'OAuth expiry asks to log in', 'lilac', { agents: 1 }),
      ];
      if (tabgroups === 'flat') list = list.map((x) => ({ ...x, group: undefined }));
    }
    // ?mounted=1: a lead session of another Connect computer, mounted here
    // (T.LeadSession.computer), and one of a computer that is off.
    if (project === PROJECT && new URLSearchParams(location.search).get('mounted') === '1') {
      list = [
        ...list,
        { project, id: `perf@${studioMac.id}`, ref: `${project}/lead.perf@${studioMac.id}`, topic: 'Dashboard performance', color: 'sky', chat: 'ready', status: 'idle', agents: 1, createdAt: at(7_200_000), activeAt: at(300_000), computer: studioMac },
        { project, id: `builds@${buildBox.id}`, ref: `${project}/lead.builds@${buildBox.id}`, topic: 'Build cache', color: 'rose', chat: 'ready', status: 'idle', agents: 1, createdAt: at(9_200_000), activeAt: at(3_600_000), computer: buildBox },
      ];
    }
    // ?mounted=offline: the offline computer's synced lead session, as
    // connectview.go's syncedSessions sends it: no colour, no status.
    if (project === PROJECT && new URLSearchParams(location.search).get('mounted') === 'offline') {
      const computer = offlineComputer;
      list = [
        ...list,
        { project, id: `main@${computer.id}`, ref: `${project}/lead.main@${computer.id}`, topic: 'main', color: '', chat: 'off', agents: 0, createdAt: '2026-12-16T10:02:11-03:00', activeAt: '2026-12-16T10:02:11-03:00', computer },
      ];
    }
    // ?sessions=1: the project has only the one open, which shows no colour.
    if (new URLSearchParams(location.search).get('sessions') === '1') list = list.slice(0, 1);
    // ?sessionStatus=live: every session starts quiet, then moves through
    // liveSessionSteps as the daemon's status events would say.
    if (project === PROJECT && new URLSearchParams(location.search).get('sessionStatus') === 'live') {
      list = list.map((s) => ({ ...s, status: s.id === 'main' ? 'working' : 'idle', needsYou: 0, chat: s.id === 'main' ? 'running' : 'ready', last: undefined }));
      startLiveSessions(project);
    }
    sessionsByProject.set(project, list);
  }
  return list;
}

// The chats' tab groups, by project: ?tabgroups=1 gives the fixtures'
// project three; any other has none until one is made.
const groupsByProject = new Map<string, T.LeadSessionGroup[]>();
function devGroups(project: string): T.LeadSessionGroup[] {
  let list = groupsByProject.get(project);
  if (!list) {
    const g = (id: string, name: string, color: string, position: number): T.LeadSessionGroup => ({ project, id, name, color, collapsed: true, position });
    list = project === PROJECT && new URLSearchParams(location.search).get('tabgroups') === '1' ? [g('ui', 'Desktop UI', 'sky', 1), g('win', 'Windows', 'peach', 2), g('docs', 'Docs', 'mint', 3)] : [];
    groupsByProject.set(project, list);
  }
  return list;
}

// The dev bridge's event stream: what devEmit sends goes through the app's own
// handling (lib/events.ts), as the daemon's events do.
const devEventListeners = new Set<(event: unknown) => void>();
function devEmit(type: string, data: unknown): void {
  for (const fn of devEventListeners) fn({ type, time: new Date().toISOString(), data });
}

// liveSessionSteps is ?sessionStatus=live's script, a step every 5 seconds:
// a permission waits in a session you aren't on (toast), another, the main
// session's turn ends with its agents done (toast), one stops on an error,
// and the waiting is answered.
const liveSessionSteps: { id: string; set: Partial<T.LeadSession> }[] = [
  { id: 'prod-login-500s', set: { status: 'needsYou', needsYou: 1 } },
  { id: 'onboarding-copy', set: { status: 'working', chat: 'running' } },
  { id: 'prod-login-500s', set: { needsYou: 2 } },
  { id: 'main', set: { status: 'idle', chat: 'ready', agentsWorking: 0 } },
  { id: 'onboarding-copy', set: { status: 'failed', chat: 'error' } },
  { id: 'prod-login-500s', set: { status: 'idle', needsYou: 0, last: { kind: 'assistant', text: 'Allowed: agent-41 pushed the fix.', at: '' } } },
];
function startLiveSessions(project: string): void {
  let step = 0;
  const timer = setInterval(() => {
    const next = liveSessionSteps[step++];
    if (!next) return clearInterval(timer);
    const now = new Date().toISOString();
    const set = next.set.last ? { ...next.set, last: { ...next.set.last, at: now } } : next.set;
    const list = devSessions(project).map((s) => (s.id === next.id ? { ...s, ...set } : s));
    sessionsByProject.set(project, list);
    devEmit('lead.session.status', { project, sessions: list } satisfies T.LeadSessionStatusChange);
  }, 5000);
}

// seeded is the preview's query client, which a message sent from the
// project's chat to an agent joins as the daemon's notice would.
let seeded: QueryClient | undefined;

// closedByProject is the preview's chat histories, which closing, settling
// and reopening move sessions into and out of.
const closedByProject = new Map<string, T.LeadSession[]>();
const closedOf = (project: string): T.LeadSession[] => {
  if (!closedByProject.has(project)) closedByProject.set(project, seedClosed(project));
  return closedByProject.get(project) ?? [];
};

// devOutput is what each of the incident project's sessions made, for its
// header (chat/SessionHeader.tsx): onboarding-copy's work is all in, so it is
// the one ?settle=demo settles.
function devOutput(project: string, id: string): T.SessionOutput {
  const pr = (number: number, state: string, checks: string, title: string): T.PullRequest => ({ number, title, state, checks, url: `https://github.com/acme/web/pull/${number}` });
  const live = (name: string, title: string, working: boolean, p?: T.PullRequest): T.SessionAgent => ({ ref: `${project}/${name}`, name, title, branch: `agentbox/${name}`, working, pr: p });
  const retired = (name: string, title: string, p: T.PullRequest): T.SessionAgent => ({ ref: `${project}/${name}`, name, title, branch: `agentbox/${name}`, archived: true, pr: p });
  const byId: Record<string, T.SessionAgent[]> = {
    main: [live('agent-99', 'PR agent', true, pr(412, 'open', 'passing', 'Show the PR agent’s work')), live('agent-96', 'Fix the agent rail overflowing on wide text', true, pr(398, 'open', 'pending', 'Wrap the rail')), live('agent-39', 'Paginate the reminders page', false, pr(377, 'merged', 'passing', 'Paginate reminders'))],
    'prod-login-500s': [live('agent-12', 'Add a "New project" button to the Sidebar', true, pr(405, 'open', 'failing', 'Fix the session cookie')), live('agent-98', 'Question agent', false), retired('agent-41', 'Find the 500s', pr(401, 'merged', 'passing', 'Log the login 500s'))],
    'onboarding-copy': [live('agent-97', 'Long path agent', false, pr(390, 'merged', 'passing', 'Rewrite the welcome copy')), live('agent-38', 'Migrate the reminders table', false, pr(389, 'closed', '', 'Migrate reminders'))],
  };
  return { project, session: id, agents: project === PROJECT ? (byId[id] ?? []) : [] };
}

// devAgentDiffs are agents' diffs a scenario gives them (dev/review.tsx's
// agent-15), in place of devDiff's.
export const devAgentDiffs = new Map<string, string>();

// numstatOf is a diff's files as the daemon's ?files=true lists them.
const numstatOf = (diff: string) =>
  diff
    .split(/^(?=diff --git )/m)
    .filter((f) => f.startsWith('diff --git '))
    .map((f) => {
      const path = /^diff --git a\/.+? b\/(.+)$/m.exec(f)?.[1] ?? '';
      const body = f.split('\n').filter((l) => !/^(\+\+\+|---)/.test(l));
      return `${body.filter((l) => l.startsWith('+')).length}\t${body.filter((l) => l.startsWith('-')).length}\t${path}\n`;
    })
    .join('');

// bigDiff is a change of n files, for a review's diff that must stay quick.
export const bigDiff = (n: number) =>
  Array.from({ length: n }, (_, i) => {
    const name = `src/module${String(i).padStart(3, '0')}/handler${i}`;
    return `diff --git a/${name}.ts b/${name}.ts
--- a/${name}.ts
+++ b/${name}.ts
@@ -1,4 +1,${6 + (i % 7)} @@
 export function handler(req: Request) {
-  return legacy(req);
${Array.from({ length: 2 + (i % 7) }, (_, k) => `+  const step${k} = read${k}(req, ${i});`).join('\n')}
+  return fresh(req);
 }
`;
  }).join('');

const devDiff = (name: string) => `diff --git a/src/${name}.ts b/src/${name}.ts
--- a/src/${name}.ts
+++ b/src/${name}.ts
@@ -1,4 +1,6 @@
 export function handler(req: Request) {
-  return legacy(req);
+  // ${name}: read the session from its cookie first
+  const session = readCookie(req, 'session');
+  return session ? fresh(req, session) : legacy(req);
 }
`;

// settleDemo, with ?settle=demo, settles onboarding-copy a few seconds in, as
// the daemon's sweep would (daemon/sessionsettle.go), toast and all.
export function settleDemo(queryClient: QueryClient): void {
  if (new URLSearchParams(location.search).get('settle') !== 'demo') return;
  setTimeout(() => {
    const open = devSessions(PROJECT);
    const s = open.find((x) => x.id === 'onboarding-copy');
    if (!s) return;
    const settled: T.LeadSession = { ...s, closedAt: new Date().toISOString(), settled: true, chat: 'off' };
    sessionsByProject.set(PROJECT, open.filter((x) => x.id !== s.id));
    closedByProject.set(PROJECT, [settled, ...(closedOf(PROJECT))]);
    void queryClient.invalidateQueries({ queryKey: ['leadSessions', PROJECT] });
    sessionsSettled({ project: PROJECT, sessions: [settled] });
  }, 4000);
}

// The fixtures' project's history: one closed session.
const seedClosed = (project: string): T.LeadSession[] => {
  const at = (ago: number) => new Date(Date.now() - ago).toISOString();
  return project === PROJECT
    ? [{ project, id: 'release-notes', ref: `${project}/lead.release-notes`, topic: 'Release notes for v0.17', color: 'sky', chat: 'off', agents: 1, createdAt: at(5 * 86_400_000), activeAt: at(3 * 86_400_000), closedAt: at(3 * 86_400_000), last: { kind: 'assistant', text: 'The changelog leads with the session cookie fix.', at: at(3 * 86_400_000) } }]
    : [];
};

// What each fixture session said, for the search palette's sessions group.
const devSaid: Record<string, string> = {
  main: 'Ask agent-12 to retry the flaky upload test',
  'prod-login-500s': 'agent-41 found it: the session cookie expires before the redirect.',
  'onboarding-copy': 'The welcome screen should mention the cookie banner once.',
  'release-notes': 'The changelog leads with the session cookie fix.',
};

// devSessionHits is the sessions group of a search: by topic or by what was
// said, open and closed, the fixtures' project's only.
function devSessionHits(q: string, scope: string | null): T.SearchHit[] {
  if (!q || (scope && scope !== PROJECT)) return [];
  return [...devSessions(PROJECT), ...closedOf(PROJECT)].flatMap((s): T.SearchHit[] => {
    const said = devSaid[s.id] ?? '';
    const byTopic = s.topic.toLowerCase().includes(q);
    if (!byTopic && !said.toLowerCase().includes(q)) return [];
    return [{ id: s.id, title: s.topic, detail: said || undefined, project: PROJECT, session: s.id, archived: !!s.closedAt || undefined, at: s.activeAt }];
  });
}

function sessionsRequest(method: string, path: string, body: unknown) {
  const json = (v: unknown) => ({ status: 200, body: JSON.stringify(v), contentType: 'application/json' });
  const history = /^\/v1\/projects\/([^/]+)\/sessions\?closed=true$/.exec(path);
  if (history && method === 'GET') return json(closedOf(decodeURIComponent(history[1])));
  const output = /^\/v1\/projects\/([^/]+)\/sessions\/([^/]+)\/output$/.exec(path);
  if (output && method === 'GET') return json(devOutput(decodeURIComponent(output[1]), decodeURIComponent(output[2])));
  const diff = /^\/v1\/(?:archived-)?agents\/[^/]+\/([^/?]+)\/diff(?:\?(.*))?$/.exec(path);
  if (diff && method === 'GET') {
    const q = new URLSearchParams(diff[2] ?? '');
    const whole = devAgentDiffs.get(decodeURIComponent(diff[1])) ?? devDiff(decodeURIComponent(diff[1]));
    if (q.get('files') === 'true') return { status: 200, body: numstatOf(whole), contentType: 'text/plain' };
    const only = q.get('path');
    return { status: 200, body: only ? whole.split(/^(?=diff --git )/m).filter((f) => f.startsWith(`diff --git a/${only} `)).join('') : whole, contentType: 'text/plain' };
  }
  const act = /^\/v1\/projects\/([^/]+)\/sessions\/([^/]+)\/(snooze|close|reopen)$/.exec(path);
  if (act && method === 'POST') {
    const [project, id, verb] = [decodeURIComponent(act[1]), decodeURIComponent(act[2]), act[3]];
    const open = devSessions(project);
    const closed = closedOf(project);
    if (verb === 'reopen') {
      const s = closed.find((x) => x.id === id);
      if (!s) return { status: 409, body: JSON.stringify({ error: 'open' }), contentType: 'application/json' };
      const back: T.LeadSession = { ...s, closedAt: undefined, settled: undefined };
      closedByProject.set(project, closed.filter((x) => x.id !== id));
      sessionsByProject.set(project, [...open, back]);
      return json(back);
    }
    const s = open.find((x) => x.id === id);
    if (!s) return { status: 409, body: JSON.stringify({ error: 'closed' }), contentType: 'application/json' };
    if (verb === 'close') {
      const gone: T.LeadSession = { ...s, closedAt: new Date().toISOString(), snoozedUntil: undefined };
      sessionsByProject.set(project, open.filter((x) => x.id !== id));
      closedByProject.set(project, [gone, ...closed]);
      return json(gone);
    }
    const until = (body as T.LeadSessionSnooze).until;
    const next: T.LeadSession = { ...s, snoozedUntil: until };
    sessionsByProject.set(project, open.map((x) => (x.id === id ? next : x)));
    return json(next);
  }
  // As the daemon sorts the tabs (state.SortTabs), and keeps the groups.
  const tabsOrder = (list: T.LeadSession[], project = PROJECT) => sortTabs(list, devGroups(project));
  const dropEmptyGroups = (project: string) => {
    const used = new Set([...devSessions(project), ...closedOf(project)].map((x) => x.group));
    groupsByProject.set(project, devGroups(project).filter((g) => used.has(g.id)));
  };
  const groupsOrder = /^\/v1\/projects\/([^/]+)\/session-groups\/order$/.exec(path);
  if (groupsOrder && method === 'PUT') {
    const project = decodeURIComponent(groupsOrder[1]);
    const ids = (body as T.LeadSessionGroupOrder).ids;
    const had = devGroups(project);
    const next = [...ids.flatMap((id) => had.filter((g) => g.id === id)), ...had.filter((g) => !ids.includes(g.id))].map((g, i) => ({ ...g, position: i + 1 }));
    groupsByProject.set(project, next);
    sessionsByProject.set(project, tabsOrder(devSessions(project), project));
    return json(next);
  }
  const groupsList = /^\/v1\/projects\/([^/]+)\/session-groups$/.exec(path);
  if (groupsList && method === 'GET') return json(devGroups(decodeURIComponent(groupsList[1])));
  if (groupsList && method === 'POST') {
    const project = decodeURIComponent(groupsList[1]);
    const req = body as T.NewLeadSessionGroup;
    const had = devGroups(project);
    const used = new Set(had.map((g) => g.color));
    const g: T.LeadSessionGroup = { project, id: `g${Date.now().toString(36)}`, name: req.name ?? '', color: req.color || (SESSION_COLORS.find((c) => !used.has(c)) ?? 'sky'), collapsed: true, position: had.length + 1 };
    groupsByProject.set(project, [...had, g]);
    sessionsByProject.set(project, tabsOrder(devSessions(project).map((x) => (req.sessions.includes(x.id) ? { ...x, group: g.id } : x)), project));
    dropEmptyGroups(project);
    return json(g);
  }
  const groupOne = /^\/v1\/projects\/([^/]+)\/session-groups\/([^/]+)$/.exec(path);
  if (groupOne && (method === 'PATCH' || method === 'DELETE')) {
    const [project, id] = [decodeURIComponent(groupOne[1]), decodeURIComponent(groupOne[2])];
    if (method === 'DELETE') {
      groupsByProject.set(project, devGroups(project).filter((g) => g.id !== id));
      sessionsByProject.set(project, tabsOrder(devSessions(project).map((x) => (x.group === id ? { ...x, group: undefined } : x)), project));
      // The closed ones leave it too, so the history doesn't name it.
      closedByProject.set(project, closedOf(project).map((x) => (x.group === id ? { ...x, group: undefined } : x)));
      return { status: 204, body: '', contentType: 'application/json' };
    }
    const patch = body as T.LeadSessionGroupPatch;
    const next = devGroups(project).map((g) => (g.id === id ? { ...g, ...patch } : g));
    groupsByProject.set(project, next);
    return json(next.find((g) => g.id === id));
  }
  const order = /^\/v1\/projects\/([^/]+)\/sessions\/order$/.exec(path);
  if (order && method === 'PUT') {
    const project = decodeURIComponent(order[1]);
    const ids = (body as T.LeadSessionOrder).ids;
    const had = devSessions(project);
    const next = tabsOrder([...ids.flatMap((id) => had.filter((x) => x.id === id)), ...had.filter((x) => !ids.includes(x.id))], project);
    sessionsByProject.set(project, next);
    return json(next);
  }
  const one = /^\/v1\/projects\/([^/]+)\/sessions\/([^/?]+)$/.exec(path);
  if (one && method === 'PATCH') {
    const [project, id] = [decodeURIComponent(one[1]), decodeURIComponent(one[2])];
    const { topic, pinned, group } = body as T.LeadSessionPatch;
    const changed = tabsOrder(
      devSessions(project).map((x) =>
        x.id === id
          ? {
              ...x,
              ...(topic ? { topic, untitled: false } : {}),
              ...(pinned !== undefined ? { pinned, group: pinned ? undefined : x.group } : {}),
            }
          : x,
      ),
      project,
    );
    // Moved into a group or out of one, it goes last of its new lot, as the
    // daemon puts it (shared/tabGroups withGroup).
    const next = group !== undefined && changed.find((x) => x.id === id)?.group !== (group || undefined) ? withGroup(changed, id, group, devGroups(project)) : changed;
    sessionsByProject.set(project, next);
    dropEmptyGroups(project);
    return json(next.find((x) => x.id === id));
  }
  const list = /^\/v1\/projects\/([^/]+)\/sessions$/.exec(path);
  if (list && method === 'GET') return json(devSessions(decodeURIComponent(list[1])));
  if (list && method === 'POST') {
    const project = decodeURIComponent(list[1]);
    const { topic, group } = body as T.NewLeadSessionRequest;
    const base = topic?.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'session';
    const taken = new Set(devSessions(project).map((x) => x.id));
    let id = base;
    for (let n = 2; taken.has(id); n++) id = `${base}-${n}`;
    const now = new Date().toISOString();
    const used = new Set(devSessions(project).map((x) => x.color));
    const color = SESSION_COLORS.find((c) => !used.has(c)) ?? 'rose';
    const s: T.LeadSession = { project, id, ref: `${project}/lead.${id}`, topic: topic || 'New session', untitled: !topic, color, chat: 'starting', agents: 0, createdAt: now, activeAt: now, group: group || undefined };
    sessionsByProject.set(project, tabsOrder([...devSessions(project), s], project));
    return json(s);
  }
  const seen = /^\/v1\/projects\/([^/]+)\/sessions\/([^/]+)\/seen$/.exec(path);
  if (seen && method === 'POST') {
    const [project, id] = [decodeURIComponent(seen[1]), decodeURIComponent(seen[2])];
    const at = (body as T.SeeLeadSessionRequest | undefined)?.at ?? new Date().toISOString();
    const list = devSessions(project).map((s) => (s.id === id ? { ...s, seenAt: at, unread: false } : s));
    sessionsByProject.set(project, list);
    return json(list.find((s) => s.id === id) ?? {});
  }
  const lead = /^\/v1\/projects\/([^/]+)\/sessions\/([^/]+)\/lead$/.exec(path);
  if (lead && method === 'GET') {
    const [project, id] = [decodeURIComponent(lead[1]), decodeURIComponent(lead[2])];
    const s = devSessions(project).find((x) => x.id === id);
    return json({ project, session: id, ref: s?.ref ?? `${project}/lead`, started: true, chat: s?.chat ?? 'ready' } satisfies T.ProjectChat);
  }
  const send = /^\/v1\/projects\/([^/]+)\/sessions\/([^/]+)\/chat\/messages$/.exec(path);
  if (send && method === 'POST') {
    const now = new Date().toISOString();
    const { text, to } = body as T.ChatMessageRequest;
    // In the turn the thread ends in: the fixtures add to an older one.
    if (to) {
      const id = decodeURIComponent(send[2]);
      const ref = `${decodeURIComponent(send[1])}/${id === 'main' ? 'lead' : `lead.${id}`}`;
      const told: T.ChatItem = { id: `n-${Date.now()}`, turn: '', kind: 'notice', to, text, createdAt: now, updatedAt: now };
      seeded?.setQueryData<T.ChatThread>(['chat', ref], (thread) => thread && { ...thread, items: [...thread.items, { ...told, turn: thread.items.at(-1)?.turn ?? '' }] });
      return json(told);
    }
    return json({ id: `u-${Date.now()}`, turn: '', kind: 'user', text: (body as T.ChatMessageRequest).text, createdAt: now, updatedAt: now } satisfies T.ChatItem);
  }
  return undefined;
}

// seedCacheCard leaves the incident's session idle to within a minute of its
// prompt cache's expiry, shown, with its card up (?cache=due).
export function seedCacheCard(queryClient: QueryClient): void {
  const ref = `${PROJECT}/lead.prod-login-500s`;
  const now = Date.now();
  const iso = (ms: number) => new Date(ms).toISOString();
  queryClient.setQueryData(['chatCache', ref], {
    project: PROJECT, session: 'prod-login-500s', idleSince: iso(now - 56 * 60_000), ttlSeconds: 3600, ttlSource: 'subscription',
    dueAt: iso(now - 60_000), expiresAt: iso(now + 4 * 60_000), contextUsed: 184_000, due: true,
  } satisfies T.ChatCache);
  queryClient.setQueryData(['chat', ref], { ...leadChat(), agent: ref, session: { ...leadChat().session, state: 'ready' } });
}

// projectSyncFixture is a project's "Sync with my computers" turned on, with
// one computer that answered, one that never did and one waiting for approval.
export function projectSyncFixture(): T.ProjectSync {
  const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
  return {
    enabled: true,
    linked: true,
    ownerHere: false,
    owner: { id: 'm2laptop', name: 'Laptop' },
    computers: [
      { id: 'm2laptop', name: 'Laptop', lastSynced: ago(4), lastTry: ago(1) },
      { id: 'm3desktop', name: 'Home workstation with a very long name', lastTry: ago(2), error: 'Could not reach it' },
      { id: 'm4vps', name: 'vps', approvalCode: 'BCDF-GHJK' },
    ],
  };
}
