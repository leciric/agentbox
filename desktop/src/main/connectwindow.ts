// One of the AgentBox Connect account's other computers, opened from Settings
// → Connect: a window on that computer's own phone page, the app a signed-in
// phone uses, with the session the daemon got there
// (internal/daemon/connectpeers.go). The page is the other computer's, so
// this window shares nothing with the app's: its own in-memory session, no
// preload, and every request to the computer's addresses carries the token as
// "Authorization: Bearer", which the page's own fetches and event stream take
// for a phone's cookie. Links elsewhere open in the browser.
//
// The computer is saved (computers.ts) with every route it reports, and its
// connection supervisor picks the route: the window opens on the Connect
// address the daemon got, and moves to the local network when that answers
// as the same computer, and back when it stops. The title says which route,
// as a detail.
import { BrowserWindow, powerMonitor, session, shell } from 'electron';
import type { ConnectionState, Route, SavedComputer } from '../shared/computers/index.ts';
import { t } from '../shared/i18n/index.ts';
import { registry, saveConnectComputer, store } from './computers';
import { isSafeExternalUrl } from './externalurl';

interface Open {
  win: BrowserWindow;
  // The computer's hosts the window may load, each with its token.
  tokens: Map<string, string>;
  origin: string;
  off: () => void;
}

const windows = new Map<string, Open>();

// connectWindowOrigin is the computer's address the window first loads: https
// only, nothing but an origin. Later routes are the supervisor's, proved to
// be the same computer before the window goes there.
export function connectWindowOrigin(raw: string): URL | null {
  try {
    const u = new URL(raw);
    if (u.protocol !== 'https:' || u.username || u.password || !u.hostname) return null;
    return new URL(u.origin);
  } catch {
    return null;
  }
}

// routeTitle is the window's title on route r: the computer's name, and the
// route as a detail.
export const routeTitle = (name: string, r: Route | undefined) => (r ? `${name} · ${t(`computers.route.${r.kind}`)}` : name);

let watching = false;
function watchWakeups() {
  if (watching) return;
  watching = true;
  // Back from sleep, the routes may have changed under it.
  powerMonitor.on('resume', () => registry.wakeup('resume'));
}

export async function openConnectWindow(rawURL: string, token: string, title: string, machine?: string): Promise<void> {
  const origin = connectWindowOrigin(rawURL);
  if (!origin || !token) throw new Error(`${rawURL} isn't a computer's address`);
  let c: SavedComputer | undefined;
  try {
    c = await saveConnectComputer(origin.origin, token, title, machine);
  } catch {
    // Its session couldn't be read: open it as it is, on this route only.
  }
  const key = c?.key ?? `host:${origin.host}`;
  const open = windows.get(key);
  if (open && !open.win.isDestroyed()) {
    open.tokens.set(origin.host, token);
    if (open.win.isMinimized()) open.win.restore();
    open.win.focus();
    return;
  }
  const tokens = new Map([[origin.host, token]]);
  const partition = `connect-${key}`;
  const ses = session.fromPartition(partition);
  ses.webRequest.onBeforeSendHeaders((details, callback) => {
    let host = '';
    try {
      host = new URL(details.url).host;
    } catch {
      // not a URL with a host
    }
    const tok = tokens.get(host);
    if (tok) details.requestHeaders.Authorization = `Bearer ${tok}`;
    callback({ requestHeaders: details.requestHeaders });
  });
  ses.setPermissionRequestHandler((_wc, permission, callback) => callback(permission === 'notifications' || permission === 'clipboard-sanitized-write'));
  const win = new BrowserWindow({
    width: 460,
    height: 880,
    minWidth: 360,
    title,
    backgroundColor: '#0b0b0f',
    autoHideMenuBar: true,
    webPreferences: { partition, sandbox: true, contextIsolation: true, nodeIntegration: false },
  });
  const entry: Open = { win, tokens, origin: origin.origin, off: () => {} };
  windows.set(key, entry);
  // The page names itself; the window keeps the computer's name.
  win.on('page-title-updated', (e) => e.preventDefault());
  const outside = (url: string) => {
    try {
      return !tokens.has(new URL(url).host);
    } catch {
      return true;
    }
  };
  win.webContents.setWindowOpenHandler(({ url }) => {
    if (isSafeExternalUrl(url)) void shell.openExternal(url);
    return { action: 'deny' };
  });
  win.webContents.on('will-navigate', (e, url) => {
    if (!outside(url)) return;
    e.preventDefault();
    if (isSafeExternalUrl(url)) void shell.openExternal(url);
  });
  void win.loadURL(`${origin.origin}/`);
  if (!c) {
    win.on('closed', () => windows.delete(key));
    return;
  }

  // From here the supervisor picks the route.
  watchWakeups();
  const sup = registry.supervisor(c.key);
  const follow = (st: ConnectionState) => {
    if (win.isDestroyed()) return;
    const saved = store.get(key);
    const name = saved?.name || title;
    if (st.phase !== 'connected') {
      win.setTitle(name);
      return;
    }
    win.setTitle(routeTitle(name, st.route));
    if (st.route.url === entry.origin) return;
    const cred = saved?.credentials[st.route.credential];
    if (!cred) return;
    // Proved the same computer (hello.ts): the window moves there, on the
    // page it was on.
    const host = new URL(st.route.url).host;
    tokens.set(host, cred.token);
    let path = '/';
    try {
      const u = new URL(win.webContents.getURL());
      path = u.pathname + u.search + u.hash;
    } catch {
      // nothing loaded yet
    }
    entry.origin = st.route.url;
    void win.loadURL(`${st.route.url}${path}`);
  };
  entry.off = sup.subscribe(follow);
  win.on('focus', () => sup.wakeup('foreground'));
  win.on('closed', () => {
    entry.off();
    registry.release(key);
    windows.delete(key);
  });
  sup.start();
  follow(sup.current);
}
