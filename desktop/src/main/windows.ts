// The app's windows. Each has its own route (the page it shows) and its own
// computer (this machine, or an environment on a hub), and they share the rest
// of the main process: the socket relay, hub sessions, the update state, and
// one link per computer (Link), whatever the number of windows on it.
//
// A link holds the computer's event stream, one server-sent-events connection
// for every window on it, and coalesces their reads: two windows asking the
// same GET at once, as they do when an event invalidates what both show, send
// one request. Each window keeps its own WebSockets (terminals, desktops), so
// closing the window or switching its computer closes them.
//
// One window per computer leads its alerts (alertWindow): the one last in
// front. Each window still shows its toasts, but only that one sounds a chime,
// shows an OS notification or comes forward for a SnapShot, so two windows
// don't say the same thing twice.
import { BrowserWindow, Menu, type MenuItemConstructorOptions, type WebContents } from 'electron';
import { join } from 'node:path';
import { savedHubs, setTarget, type Target } from './connection';
import { type ApiResponse } from './daemon';
import { EventStream, type ConnectionState } from './events';
import { SharedLines } from './lines';
import { Streams } from './streams';
import { appCommandDirection, swipeDirection } from './navcommand';
import { trackWindow, updateWindow, windowOptions } from './windowstate';
import { validRoute, type Route, type SavedTarget, type SavedWindow } from './windowlist';
import { t } from '../shared/i18n/index.ts';

export interface AppWindow {
  id: number;
  win: BrowserWindow;
  target: Target;
  streams: Streams;
}

export function targetKey(target: Target): string {
  if (target.kind === 'local') return 'local';
  if (target.kind === 'connect') return `connect:${target.machineId}`;
  return `hub:${target.hub.url}#${target.environmentId}`;
}

export function savedTarget(target: Target): SavedTarget {
  if (target.kind === 'local') return { kind: 'local' };
  if (target.kind === 'connect') return { kind: 'connect', machineId: target.machineId, name: target.name };
  return { kind: 'hub', hub: target.hub.url, environmentId: target.environmentId, environmentName: target.environmentName };
}

// liveTarget is a saved computer with its hub's session, or this machine when
// that hub was signed out of since. A Connect computer needs nothing saved:
// this machine's daemon reaches it.
function liveTarget(saved: SavedTarget | undefined): Target {
  if (!saved || saved.kind === 'local') return { kind: 'local' };
  if (saved.kind === 'connect') return { kind: 'connect', machineId: saved.machineId, name: saved.name };
  const hub = savedHubs().find((h) => h.url === saved.hub);
  return hub ? { kind: 'hub', hub, environmentId: saved.environmentId, environmentName: saved.environmentName } : { kind: 'local' };
}

// How long a GET's answer is shared with a window asking the same a moment
// later; any event or write on the link drops it at once.
const sharedReadMs = 1_000;

class Link {
  readonly windows = new Set<AppWindow>();
  readonly events: EventStream;
  alerts?: AppWindow;
  private reads = new Map<string, { at: number; answer: Promise<ApiResponse> }>();
  private readonly overviews = new SharedLines<ApiResponse>();

  constructor(
    readonly key: string,
    readonly target: Target,
    hooks: Hooks,
  ) {
    this.events = new EventStream(
      target,
      (event) => {
        this.forget();
        for (const w of this.windows) send(w, 'daemon:event', event);
        hooks.onEvent(this, event);
      },
      (state) => {
        // What was asked for over a link that broke may never be answered:
        // who asks again now isn't to wait for it.
        if (state.state === 'connected') this.forget();
        for (const w of this.windows) send(w, 'daemon:connection', state);
        hooks.onConnection(this, state);
      },
    );
  }

  // lines is read for an answer that comes a line at a time (main/lines.ts).
  lines(path: string, onLines: (lines: string[]) => void, ask: (onLines: (lines: string[]) => void) => Promise<ApiResponse>): Promise<ApiResponse> {
    return this.overviews.read(path, onLines, ask);
  }

  // forget drops what was read, or asked for, before something changed.
  private forget(): void {
    this.reads.clear();
    this.overviews.clear();
  }

  // read answers a request, sharing a GET's answer with every window that
  // asks for it while it's on its way or just came back.
  read(method: string, path: string, ask: () => Promise<ApiResponse>): Promise<ApiResponse> {
    if (method !== 'GET') {
      this.forget();
      return ask();
    }
    const known = this.reads.get(path);
    if (known && Date.now() - known.at < sharedReadMs) return known.answer;
    const answer = ask();
    const entry = { at: Infinity, answer };
    this.reads.set(path, entry);
    // Shared from when it comes back, not from when it was asked.
    void answer.then(
      () => (entry.at = Date.now()),
      () => this.reads.get(path) === entry && this.reads.delete(path),
    );
    return answer;
  }
}

export interface Hooks {
  onEvent: (link: Link, event: unknown) => void;
  onConnection: (link: Link, state: ConnectionState) => void;
}

const windows = new Map<number, AppWindow>();
const byContents = new Map<number, AppWindow>();
const links = new Map<string, Link>();
let nextId = 1;
let started = false;
let hooks: Hooks = { onEvent: () => {}, onConnection: () => {} };
// The window last in front, the default for what no window asked.
let front: AppWindow | undefined;

function send(w: AppWindow, channel: string, ...args: unknown[]): void {
  if (!w.win.isDestroyed()) w.win.webContents.send(channel, ...args);
}

// broadcast tells every window: what's the app's or the machine's, not one
// computer's (the update, host setup's output, an error in the main process).
export function broadcast(channel: string, ...args: unknown[]): void {
  for (const w of windows.values()) send(w, channel, ...args);
}

export function setHooks(next: Hooks): void {
  hooks = next;
}

// setWindowHook is called with each window as it's made, for what the main
// process watches on every one (a renderer that went).
let windowHook: (w: AppWindow) => void = () => {};
export function setWindowHook(fn: (w: AppWindow) => void): void {
  windowHook = fn;
}

// setCloseGuard says when closing the last window only hides it (kept
// running in the tray): the window and its pages stay, to come back as they were.
let closeGuard: () => boolean = () => false;
export function setCloseGuard(fn: () => boolean): void {
  closeGuard = fn;
}

export function windowOf(contents: WebContents): AppWindow | undefined {
  return byContents.get(contents.id);
}

export function windowById(id: number | undefined): AppWindow | undefined {
  return id === undefined ? undefined : windows.get(id);
}

export function frontWindow(): AppWindow | undefined {
  return front && windows.has(front.id) ? front : windows.values().next().value;
}

export function allWindows(): AppWindow[] {
  return [...windows.values()];
}

export function linkOf(w: AppWindow): Link {
  return links.get(targetKey(w.target))!;
}

export function alertWindow(w: AppWindow): boolean {
  return linkOf(w)?.alerts === w;
}

function leadAlerts(link: Link, w: AppWindow | undefined): void {
  const before = link.alerts;
  link.alerts = w;
  if (before === w) return;
  if (before && link.windows.has(before)) send(before, 'window:alerts', false);
  if (w) send(w, 'window:alerts', true);
}

function attach(w: AppWindow): void {
  const key = targetKey(w.target);
  let link = links.get(key);
  if (!link) {
    link = new Link(key, w.target, hooks);
    links.set(key, link);
    if (started) link.events.start();
  }
  link.windows.add(w);
  if (!link.alerts) leadAlerts(link, w);
}

function detach(w: AppWindow): void {
  const link = links.get(targetKey(w.target));
  if (!link) return;
  link.windows.delete(w);
  if (link.windows.size === 0) {
    link.events.stop();
    links.delete(link.key);
  } else if (link.alerts === w) {
    leadAlerts(link, [...link.windows].at(-1));
  }
}

// startLinks starts the event streams, once the app knows how to reach this
// machine's daemon; links made afterwards start as they're made.
export function startLinks(): void {
  started = true;
  for (const link of links.values()) link.events.start();
}

export function stopLinks(): void {
  started = false;
  for (const link of links.values()) link.events.stop();
}

// retarget moves a window to another computer: its WebSockets close, and it
// joins that computer's link, which starts if no window was on it.
export function retarget(w: AppWindow, next: Target): void {
  w.streams.closeAll();
  detach(w);
  w.target = next;
  attach(w);
  if (front === w) {
    setTarget(next);
    leadAlerts(linkOf(w), w);
  }
  updateWindow(w.id, { target: savedTarget(next) });
}

export function setRoute(w: AppWindow, route: unknown): void {
  const valid = validRoute(route);
  if (valid) updateWindow(w.id, { route: valid });
}

// openWindow opens a window as saved, or, from another window, on that one's
// computer, cascaded from it (windowstate.ts).
export function openWindow(saved: SavedWindow, from?: AppWindow): AppWindow {
  const id = nextId++;
  const target = saved.target ? liveTarget(saved.target) : from ? from.target : { kind: 'local' as const };
  const win = new BrowserWindow({
    ...windowOptions(saved, from?.win),
    title: 'AgentBox',
    backgroundColor: '#07070b',
    autoHideMenuBar: true,
    webPreferences: {
      preload: join(__dirname, '../preload/index.cjs'),
      contextIsolation: true,
      sandbox: true,
    },
  });
  const w: AppWindow = { id, win, target, streams: new Streams((channel, ...args) => send(w, channel, ...args)) };
  windows.set(id, w);
  byContents.set(win.webContents.id, w);
  attach(w);
  const zoom = saved.zoom ?? (from && !from.win.isDestroyed() ? from.win.webContents.getZoomLevel() : undefined);
  trackWindow(id, win, { ...saved, target: savedTarget(target), ...(zoom ? { zoom } : {}) });
  win.on('focus', () => {
    front = w;
    setTarget(w.target);
    leadAlerts(linkOf(w), w);
  });
  const contentsId = win.webContents.id;
  windowHook(w);
  // Back and forward from the window itself: Windows' app-command and a Mac's swipe.
  win.on('app-command', (_event, command) => {
    const d = appCommandDirection(command);
    if (d) send(w, 'nav:go', d);
  });
  win.on('swipe', (_event, direction) => {
    const d = swipeDirection(direction);
    if (d) send(w, 'nav:go', d);
  });
  win.on('close', (event) => {
    if (windows.size !== 1 || !closeGuard()) return;
    event.preventDefault();
    win.hide();
  });
  win.on('closed', () => {
    w.streams.closeAll();
    detach(w);
    windows.delete(id);
    byContents.delete(contentsId);
    if (front === w) front = undefined;
  });
  // The window's id and its first page: preload makes its media URLs with
  // the one (media.ts), and the renderer opens on the other.
  const route = validRoute(saved.route);
  void win.loadFile(join(__dirname, '../renderer/index.html'), { query: { window: String(id), ...(route ? { route: JSON.stringify(route) } : {}) } });
  if (!front) front = w;
  return w;
}

// newWindow opens another window, from the one in front: on its computer, on
// route or that computer's Home.
export function newWindow(from = frontWindow(), route?: Route): AppWindow {
  const w = openWindow(route ? { route } : {}, from);
  w.win.once('ready-to-show', () => w.win.focus());
  return w;
}

// setAppMenu is the app's menu: File has New window (Ctrl/Cmd+Shift+N, which
// works with the menu bar hidden too), the rest is Electron's own. Set again
// when the app's language changes.
export function setAppMenu(): void {
  const mac = process.platform === 'darwin';
  const file: MenuItemConstructorOptions = {
    label: t('main.menu.file'),
    submenu: [
      { label: t('main.menu.newWindow'), accelerator: 'CmdOrCtrl+Shift+N', click: () => newWindow() },
      { type: 'separator' },
      mac ? { role: 'close' } : { role: 'quit' },
    ],
  };
  const template: MenuItemConstructorOptions[] = [
    ...(mac ? [{ role: 'appMenu' as const }] : []),
    file,
    { role: 'editMenu' },
    { role: 'viewMenu' },
    { role: 'windowMenu' },
  ];
  Menu.setApplicationMenu(Menu.buildFromTemplate(template));
}
