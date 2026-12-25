// UI v2's right-hand panel (components/v2/RightPanel.tsx): what is pure about
// it, and its state.
//
// It is always there beside a chat, as the old rail of agents was: its home is
// the project's agents (the list), which folds to a strip of their avatars
// (one header button, or ⌘D) but never closes. Where it doesn't fit beside
// the chat, the strip stays and the rest opens over the chat as a drawer.
// The lead's panel switches between the list, the project's Pull requests,
// the repository's Files and Evidence, and the Schedules (setLeadTab); an
// agent's has a switch of the same look with every view it has (viewsOf):
// Desktop, Terminal, Browser, Android (an Android project's), iOS (on a
// Mac), Files,
// Evidence (its media and Hatch pages, newest first), Timeline and
// Schedules, with ✕ back to the list. The project's Settings (from the
// panel's header) go over it. It remembers the view each
// agent was last shown in, and the agent each project's lead last looked at.
import { useSyncExternalStore } from 'react';
import type * as T from '../../shared/api.ts';
import { isLeadRef } from './pages.ts';
import type { RichKind } from './rich.ts';
import type { ProjectSection } from './tabs.ts';

export type PanelView = 'desktop' | 'terminal' | 'files' | 'evidence' | 'browser' | 'android' | 'ios' | 'timeline' | 'resources' | 'pulls' | 'issues' | 'todos' | 'schedules' | 'settings';
export const panelViews: PanelView[] = ['desktop', 'terminal', 'files', 'evidence', 'browser', 'android', 'ios', 'timeline', 'resources', 'pulls', 'issues', 'todos', 'schedules', 'settings'];
// The switch's views, in this order: the machine's first, then what the
// work left, ending as the lead's does, Files, Evidence, then Schedules. The
// project's Pull requests, Issues and Settings are off it: tabs of the
// lead's panel, and on its header.
export const switchViews: PanelView[] = ['desktop', 'terminal', 'browser', 'android', 'ios', 'files', 'evidence', 'timeline', 'resources', 'schedules'];
// The agent's machine bar under its chat's header (AgentMachineBar): four.
export const machineBarViews: PanelView[] = ['desktop', 'terminal', 'files', 'evidence'];

// The project's own views: its pull requests, its GitHub issues, its
// todo list, its scheduled tasks and its settings, the same whoever is picked.
export type WideView = 'pulls' | 'issues' | 'todos' | 'schedules' | 'settings';
export const projectWide = (view: PanelView): view is WideView => view === 'pulls' || view === 'issues' || view === 'todos' || view === 'schedules' || view === 'settings';

// The views that show a machine: an agent's display, its shell, its dev
// server, its Android emulator, what it uses (Resources).
export const needsMachine = (view: PanelView) => view === 'desktop' || view === 'terminal' || view === 'browser' || view === 'android' || view === 'resources';

// The views only an agent has: the lead does no work of its own to show as a
// timeline (its project's day is the Today page).
export const agentsOnly = (view: PanelView) => view === 'timeline';

// A past agent (its machine was removed) is picked as "past:<ref>": what it
// left is read from its branch, its pages and its media.
const pastPrefix = 'past:';
export const pastRef = (ref: string) => `${pastPrefix}${ref}`;
export const isPastRef = (ref: string) => ref.startsWith(pastPrefix);
export const unPast = (ref: string) => (isPastRef(ref) ? ref.slice(pastPrefix.length) : ref);

// Machine is what an agent's machine is: up (or on its way), asleep (stopped
// or paused, its disk kept), or freed (a past agent's, given back).
export type Machine = 'running' | 'asleep' | 'freed';
export function machineOf(agent: Pick<T.Agent, 'state'> | undefined): Machine {
  if (!agent) return 'freed';
  return agent.state === 'stopped' || agent.state === 'paused' ? 'asleep' : 'running';
}

// Who the panel shows: the project's lead (its repository, on this computer,
// with no machine), a live agent, or a past one.
export type Whose = { kind: 'lead'; ref: string } | { kind: 'agent'; agent: T.Agent } | { kind: 'past'; past: T.ArchivedAgent };

export const whoseRef = (w: Whose) => (w.kind === 'lead' ? w.ref : w.kind === 'agent' ? w.agent.ref : pastRef(w.past.ref));
export const leadOf = (project: string) => `${project}/lead`;
export const projectOf = (ref: string) => unPast(ref).split('/')[0];

// hasView says whether whose has the view: the lead and a past agent have no
// machine, so no desktop, terminal or browser, and the lead no timeline;
// everyone has files and evidence, and the project's own views.
export function hasView(w: Whose, view: PanelView): boolean {
  if (projectWide(view)) return true;
  if (w.kind === 'lead') return !needsMachine(view) && !agentsOnly(view);
  return w.kind === 'agent' || !needsMachine(view);
}

// hasAndroid is whether an agent of project gets the Android view, as v1's
// tab (AgentView): only an Android project's, unless an emulator was started
// anyway.
export const hasAndroid = (project: Pick<T.Project, 'android'> | undefined, status: Pick<T.AndroidStatus, 'running'> | undefined) => project?.android === true || status?.running === true;

// hasIOS is whether an agent of project gets the iOS view: only where the
// app runs on a Mac, whose iOS Simulator it drives (internal/iossim), and
// there when the Mac has Xcode, or for an iOS project, whose view then says
// what's missing.
export const hasIOS = (platform: string | undefined, project: Pick<T.Project, 'ios'> | undefined, status: Pick<T.IOSStatus, 'available'> | undefined) =>
  platform === 'darwin' && (status?.available === true || project?.ios === true);

// viewsOf is whose's switch: the views it has, in switchViews' order, with
// Android and iOS only for a live agent that has them.
export const viewsOf = (w: Whose, android: boolean, ios = false): PanelView[] =>
  switchViews.filter((v) => hasView(w, v) && (v !== 'android' || (w.kind === 'agent' && android)) && (v !== 'ios' || (w.kind === 'agent' && ios)));

// defaultView is what whose opens on before it was shown in any: an agent's
// desktop, the repository's files, and what a past agent left.
export const defaultView = (w: Whose): PanelView => (w.kind === 'agent' ? 'desktop' : w.kind === 'lead' ? 'files' : 'evidence');

// Desk is what an agent's computer is doing, in one word, for the glyph on
// its sidebar row, its page and its hover card: live (its desktop driven in
// the last minutes), on, or asleep (stopped or paused: it finished, and its
// machine sleeps until it is reviewed).
export type Desk = 'live' | 'on' | 'asleep';
export const deskOf = (agent: Pick<T.Agent, 'state'>, inUse: boolean): Desk => (machineOf(agent) === 'asleep' ? 'asleep' : inUse ? 'live' : 'on');

// resolveWhose finds ref among the project's agents and past agents; the
// lead for its own ref, and undefined when it is gone.
export function resolveWhose(ref: string, project: string, agents: T.Agent[], past: T.ArchivedAgent[]): Whose | undefined {
  if (ref === leadOf(project) || ref === project) return { kind: 'lead', ref: leadOf(project) };
  if (isPastRef(ref)) {
    const p = past.find((a) => a.ref === unPast(ref));
    return p && { kind: 'past', past: p };
  }
  const a = agents.find((x) => x.ref === ref);
  if (a) return { kind: 'agent', agent: a };
  // An agent retired while it was picked is a past agent now.
  const p = past.find((x) => x.ref === ref);
  return p && { kind: 'past', past: p };
}

// pickable is the agents the picker lists for a project, under its
// repository: those with a machine, newest first.
export function pickable(project: string, agents: T.Agent[]): T.Agent[] {
  return agents.filter((a) => a.project === project && a.name !== 'lead').toSorted((a, b) => b.createdAt.localeCompare(a.createdAt));
}

// panelBox is how wide the panel is, and whether it sits beside the chat or
// over it as a drawer: beside from besideMin of window up, while the chat
// keeps chatMin; a drawer otherwise. At 1024px beside, the sidebar and the
// panel left the chat about 280px (UX test, finding 8), so below xl the
// sidebar gives way to the panel (App) and a portrait monitor (1080px) keeps
// the chat and the panel side by side.
export const besideMin = 900;
export const chatMin = 440;
export const panelMin = 340;
export const panelDefault = 560;
// The panel's width while it shows the list of agents: narrow, one line or
// two per agent, dragged from listMin up and remembered; folded, a strip of
// their avatars, so the chat keeps the room.
export const listDefault = 352;
export const listMin = 220;
export const listStrip = 48;
// listBox is panelBox's twin for the list: as wide as dragged while the chat
// keeps chatMin, a drawer below besideMin as the panel is.
export function listBox(state: Pick<PanelState, 'listWidth' | 'listFolded'>, room: number, windowWidth: number): { width: number; drawer: boolean } {
  if (state.listFolded) return { width: listStrip, drawer: windowWidth < besideMin };
  const want = Math.max(listMin, state.listWidth ?? listDefault);
  if (windowWidth < besideMin || room - chatMin < listMin) return { width: Math.round(Math.min(Math.max(want, 300), windowWidth - 24)), drawer: true };
  return { width: Math.round(Math.min(want, room - chatMin)), drawer: false };
}
// panelWant is how wide chat's panel would be: the one width beside a lead's
// chat; beside an agent's own, its desktop is what you came for, so half the
// room until you drag it, while its file tree, which has less to show, is as
// narrow as the list.
export const panelWant = (state: Pick<PanelState, 'width' | 'agentWidth'>, chat: string, room: number, view?: PanelView): number => {
  if (isLeadRef(chat)) return state.width;
  if (state.agentWidth !== undefined) return state.agentWidth;
  return view === 'files' ? listDefault : Math.round(room / 2);
};
export function panelBox(want: number, room: number, windowWidth: number): { width: number; drawer: boolean } {
  if (windowWidth < besideMin || room - chatMin < panelMin) return { width: Math.round(Math.min(windowWidth * 0.92, Math.max(want, 420), windowWidth - 24)), drawer: true };
  return { width: Math.round(Math.max(panelMin, Math.min(want, room - chatMin))), drawer: false };
}

// A chat's panel: its drawer open or not, where it doesn't fit beside the
// chat; whose it shows when that was picked in this chat (an agent's chat
// shows its own agent until another is picked; the lead's shows the
// project's last); and the project's own view over it while one is open
// (Pull requests, Settings, Schedules). focus is a media item to show first in Evidence,
// for this session only.
export interface ChatPanel {
  open: boolean;
  target?: string;
  wide?: WideView;
  focus?: string;
  preview?: RichPreview;
}

// RichPreview is a chat's rich block (lib/rich.ts) opened beside it, over
// whatever the panel showed until its ✕ or back arrow: for this session
// only, like wide and focus.
export interface RichPreview {
  kind: RichKind;
  code: string;
  network: boolean;
}
const closedPanel: ChatPanel = { open: false };

// The panel's state, all remembered but the chats' wide and focus: each chat's own panel, keyed
// by its ref, the view each agent (by ref) was last shown in, the agent each
// project's panel last showed, its width beside a lead's chat and beside an
// agent's (unset: half the room), and the Settings view's section.
export interface PanelState {
  width: number;
  agentWidth?: number;
  listWidth?: number;
  listFolded?: boolean;
  section: ProjectSection;
  chats: Record<string, ChatPanel>;
  views: Record<string, PanelView>;
  last: Record<string, string>;
}

const storageKey = 'agentbox.ui.v2.panel';
const listeners = new Set<() => void>();
let current: PanelState | undefined;

const isView = (v: unknown): v is PanelView => panelViews.includes(v as PanelView);
const strings = (x: unknown): Record<string, string> => Object.fromEntries(Object.entries(x && typeof x === 'object' ? x : {}).filter(([, v]) => typeof v === 'string'));

function load(): PanelState {
  const base: PanelState = { width: panelDefault, section: 'general', chats: {}, views: {}, last: {} };
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey) ?? '{}') as Partial<PanelState>;
    const chats: Record<string, ChatPanel> = {};
    for (const [chat, p] of Object.entries(saved.chats ?? {})) {
      // A panel saved with tabs, before the switch, opens again on its own.
      chats[chat] = { open: p?.open === true, ...(typeof p?.target === 'string' ? { target: p.target } : {}) };
    }
    const views = Object.fromEntries(Object.entries(saved.views ?? {}).filter(([, v]) => isView(v)));
    return {
      ...base,
      ...(typeof saved.width === 'number' ? { width: saved.width } : {}),
      ...(typeof saved.agentWidth === 'number' ? { agentWidth: saved.agentWidth } : {}),
      ...(typeof saved.listWidth === 'number' ? { listWidth: saved.listWidth } : {}),
      ...(saved.listFolded === true ? { listFolded: true } : {}),
      chats,
      views,
      last: strings(saved.last),
    };
  } catch {
    return base;
  }
}

export function panelState(): PanelState {
  current ??= load();
  return current;
}

export function setPanel(change: Partial<PanelState>): void {
  current = { ...panelState(), ...change };
  try {
    const { width, agentWidth, listWidth, listFolded, views, last } = current;
    const chats = Object.fromEntries(Object.entries(current.chats).map(([k, p]) => [k, bare(p)]));
    localStorage.setItem(storageKey, JSON.stringify({ width, agentWidth, listWidth, listFolded, chats, views, last }));
  } catch {
    // Kept for this session, if not for the next.
  }
  for (const l of listeners) l();
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

export function usePanel(): PanelState {
  return useSyncExternalStore(subscribe, panelState);
}

// chatPanel is chat's panel: closed until it is opened.
export const chatPanel = (state: PanelState, chat: string): ChatPanel => state.chats[chat] ?? closedPanel;

export function useChatPanel(chat: string): ChatPanel {
  return chatPanel(usePanel(), chat);
}

// panelTarget is whose chat's panel shows, as a ref, before it is checked
// against the agents there are (RightPanel shows the list for one gone): in
// the lead's, the agent the project's panel last showed; in an agent's, the
// one picked there, else the agent itself. listTarget, or none, is the list.
export const listTarget = 'list';
export function panelTarget(state: PanelState, chat: string): string | undefined {
  const target = isLeadRef(chat) ? state.last[projectOf(chat)] : (state.chats[chat]?.target ?? chat);
  return target === listTarget ? undefined : target;
}

// viewOf is the view whose ref is shown in.
export const viewOf = (state: PanelState, w: Whose): PanelView => {
  const v = state.views[whoseRef(w)];
  return v && hasView(w, v) ? v : defaultView(w);
};

// bare is a chat's panel without the project's own view, the item Evidence
// was opened on, or a rich block: what picking whose, or a view, leaves of it.
const bare = ({ open, target }: ChatPanel): ChatPanel => ({ open, ...(target ? { target } : {}) });

function update(chat: string, change: (p: ChatPanel) => ChatPanel, more: Partial<PanelState> = {}): void {
  const state = panelState();
  const before = chatPanel(state, chat);
  const after = change(before);
  if (after !== before || Object.keys(more).length) setPanel({ ...more, chats: { ...state.chats, [chat]: after } });
}

// setPanelOpen opens or closes chat's panel where it doesn't fit beside the
// chat, a drawer over its strip; beside the chat it is always open.
export function setPanelOpen(chat: string, open: boolean): void {
  update(chat, (p) => (p.open === open ? p : { ...p, open }));
}

// pickTarget shows ref in chat's panel, leaving the project's own view: in
// the lead's, as the project's last, what its panel shows again later.
export function pickTarget(chat: string, ref: string): void {
  const state = panelState();
  if (isLeadRef(chat)) update(chat, (p) => ({ ...bare(p), open: true }), { last: { ...state.last, [projectOf(chat)]: ref } });
  else update(chat, (p) => ({ ...bare(p), open: true, target: ref }));
}

// setView shows ref in view, remembered for it, in chat's panel: the
// switch. A project's own view (Schedules, on the switch too) isn't
// whose: it goes over whoever is shown until another view is picked.
export function setView(chat: string, ref: string, view: PanelView, focus?: string): void {
  const state = panelState();
  if (projectWide(view)) {
    update(chat, (p) => ({ ...p, open: true, wide: view }));
    return;
  }
  update(chat, (p) => ({ ...bare(p), open: true, ...(focus ? { focus } : {}) }), { views: { ...state.views, [ref]: view } });
}

// panelBack is the panel's back arrow: from the project's own view to whose
// it went over, else to the list.
export function panelBack(chat: string): void {
  const state = panelState();
  if (chatPanel(state, chat).wide || chatPanel(state, chat).preview) return update(chat, bare);
  if (isLeadRef(chat)) update(chat, bare, { last: { ...state.last, [projectOf(chat)]: listTarget } });
  else update(chat, (p) => ({ ...bare(p), target: listTarget }));
}

// panelClose is the panel's ✕, there only while it shows something besides
// its list (the repository, an agent, Pull requests or Settings): back to the
// list, as it was before; from a rich block, back to what it went over.
export function panelClose(chat: string): void {
  const state = panelState();
  if (chatPanel(state, chat).preview) return update(chat, bare);
  if (isLeadRef(chat)) update(chat, bare, { last: { ...state.last, [projectOf(chat)]: listTarget } });
  else update(chat, (p) => ({ ...bare(p), target: listTarget }));
}

// The lead's panel is five tabs on a switch at its top: Agents, the list;
// Pull requests, the project's, over whoever it showed as the project's own
// view; Files, the repository's tree; Evidence, its media and pages; Todos,
// its todo list and quota planner (a project-wide view too); and Schedules, the project's scheduled tasks (also a project-wide view). The
// repository is the lead picked as whose, so which of Agents, Files and
// Evidence is on is remembered per project in last and views, with whoever
// else it showed; Pull requests and Schedules, for this session only.
export type LeadTab = 'agents' | 'pulls' | 'issues' | 'files' | 'evidence' | 'todos' | 'schedules';
export const leadTabs: LeadTab[] = ['agents', 'pulls', 'issues', 'files', 'evidence', 'todos', 'schedules'];
export function leadTab(state: PanelState, project: string): LeadTab {
  const lead = leadOf(project);
  const wide = chatPanel(state, lead).wide;
  if (wide === 'pulls' || wide === 'issues' || wide === 'todos' || wide === 'schedules') return wide;
  if (state.last[project] !== lead) return 'agents';
  return state.views[lead] === 'evidence' ? 'evidence' : 'files';
}
export function setLeadTab(project: string, tab: LeadTab): void {
  const lead = leadOf(project);
  const state = panelState();
  if (tab === 'pulls') return setView(lead, lead, 'pulls');
  if (tab === 'issues') return setView(lead, '', 'issues');
  if (tab === 'todos') return setView(lead, '', 'todos');
  if (tab === 'schedules') return setView(lead, '', 'schedules');
  if (tab === 'agents') return update(lead, (p) => ({ ...bare(p), open: true }), { last: { ...state.last, [project]: listTarget } });
  update(lead, (p) => ({ ...bare(p), open: true }), { last: { ...state.last, [project]: lead }, views: { ...state.views, [lead]: tab } });
}

// onList is whether chat's panel shows its list.
export const onList = (state: PanelState, chat: string) => !panelTarget(state, chat) && !chatPanel(state, chat).wide && !chatPanel(state, chat).preview;

// openPreview opens a chat's rich block beside it, in its panel.
export function openPreview(chat: string, preview: RichPreview): void {
  update(chat, (p) => ({ ...bare(p), open: true, preview }));
}

// panelToggle is the header's panel button and ⌘D. Beside the chat it folds
// the list to its strip and back, from whatever the panel shows by way of the
// list; where it doesn't fit, it opens and closes the drawer over the strip.
export function panelToggle(chat: string): void {
  const state = panelState();
  if (!fitsBeside()) return setPanelOpen(chat, !chatPanel(state, chat).open);
  if (!onList(state, chat)) return panelClose(chat);
  setPanel({ listFolded: !state.listFolded });
}

// settingsOpen is whether chat's panel shows the project's Settings.
export const settingsOpen = (state: PanelState, chat: string) => chatPanel(state, chat).wide === 'settings';

// toggleSettings is a project's gear: it opens chat's Settings, and while they
// are open (and chat is where the user is, `here`) closes them, back to whoever
// the panel showed under them.
export function toggleSettings(chat: string, here: boolean): boolean {
  if (here && settingsOpen(panelState(), chat)) {
    panelBack(chat);
    return false;
  }
  openPanelOn(chat, 'settings');
  return true;
}

// openPanelOn opens chat's panel on view, of target when given (then picked
// there), else of whoever it shows: the project's own views need none.
export function openPanelOn(chat: string, view: PanelView, target?: string): void {
  if (target) pickTarget(chat, target);
  const ref = target ?? panelTarget(panelState(), chat);
  if (ref || projectWide(view)) setView(chat, ref ?? '', view);
  else setPanelOpen(chat, true);
}

// showProjectView opens a view of the project's own (its issues, say) in the
// panel on the page, for something that isn't told whose chat it is beside: a
// link in a terminal. False with no panel to open it in.
const viewListeners = new Set<(view: WideView) => void>();
export function onShowProjectView(listener: (view: WideView) => void): () => void {
  viewListeners.add(listener);
  return () => viewListeners.delete(listener);
}
export function showProjectView(view: WideView): boolean {
  for (const l of viewListeners) l(view);
  return viewListeners.size > 0;
}

// fitsBeside is whether the panel would sit beside the chat now, kept by
// RightPanelHost: opening an agent's chat opens its panel only then, rather
// than as a drawer over the chat you came to read.
let beside = true;
export const setFitsBeside = (fits: boolean) => void (beside = fits);
export const fitsBeside = () => beside;

// openAgentChat is opening an agent's chat: its panel opens on it, where
// there is room for it beside the chat; where there isn't, the strip stays as
// it is, rather than a drawer over the chat you came to read. The panel shows
// its Desktop only when the agent is using it (usingDesktop): an idle display
// is a blank screen, so then it shows the view last picked, Timeline at first.
// The lead's panel keeps what it showed, its list most often, for coming back.
export function openAgentChat(ref: string, usingDesktop = true): void {
  if (!beside) return;
  const state = panelState();
  const shown = state.views[ref];
  const view: PanelView = usingDesktop ? 'desktop' : shown && shown !== 'desktop' ? shown : 'timeline';
  update(ref, () => ({ open: true, target: ref }), { views: { ...state.views, [ref]: view } });
}

// chaptersOf is a recording's chapters: the titled steps of its agent's
// timeline it shows, the one under way as it started at 0:00, each at its
// second of the recording. One isn't chapters: none then.
export function chaptersOf(item: Pick<T.MediaItem, 'createdAt' | 'meta'>, steps: Pick<T.TimelineStep, 'title' | 'start' | 'end'>[]): { at: number; title: string }[] {
  const from = new Date(item.createdAt).getTime();
  const to = from + (item.meta?.duration ?? 0) * 1000;
  const out = steps.flatMap((s) => {
    const start = new Date(s.start).getTime();
    return s.title && start < to && new Date(s.end).getTime() > from ? [{ at: Math.max(0, start - from) / 1000, title: s.title }] : [];
  });
  return out.length > 1 ? out : [];
}

// browserPorts is the ports of the agent's own machine its Chromium has pages
// open on (localhost:5173/…), one each, for the Browser tab to offer.
export interface BrowserPort {
  port: string;
  path: string;
  title: string;
  url: string;
}
export function browserPorts(pages: Pick<T.BrowserPage, 'url' | 'title'>[]): BrowserPort[] {
  const out: BrowserPort[] = [];
  for (const page of pages) {
    let u: URL;
    try {
      u = new URL(page.url);
    } catch {
      continue;
    }
    if (!/^https?:$/.test(u.protocol) || !['localhost', '127.0.0.1', '0.0.0.0', '[::1]'].includes(u.hostname)) continue;
    const port = u.port || (u.protocol === 'https:' ? '443' : '80');
    if (out.some((p) => p.port === port)) continue;
    out.push({ port, path: `${u.pathname}${u.search}${u.hash}`, title: page.title, url: page.url });
  }
  return out;
}

// previewUrl is a port of an agent's machine through the daemon's preview
// proxy at addr (host:port), as OverviewTab's PreviewLink makes it.
export function previewUrl(agent: Pick<T.Agent, 'name' | 'project'>, port: string, addr: string, path = '/'): string {
  return `http://${port}.${agent.name}.${agent.project}.localhost:${addr.split(':').pop()}${path.startsWith('/') ? path : `/${path}`}`;
}

