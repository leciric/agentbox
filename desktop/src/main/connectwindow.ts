// One of the AgentBox Connect account's other computers, opened from Settings
// → Connect: a window on that computer's own phone page
// (https://ab-<id>.useagentbox.dev/), the app a signed-in phone uses, with
// the session the daemon got there (internal/daemon/connectpeers.go). The
// page is the other computer's, so this window shares nothing with the app's:
// its own in-memory session, no preload, and every request to that address
// carries the token as "Authorization: Bearer", which the page's own fetches
// and event stream take for a phone's cookie. Links elsewhere open in the
// browser.
import { BrowserWindow, session, shell } from 'electron';
import { isSafeExternalUrl } from './externalurl';

const windows = new Map<string, BrowserWindow>();
const tokens = new Map<string, string>();

// connectWindowOrigin is the computer's address the window may load: https
// only, nothing but an origin.
export function connectWindowOrigin(raw: string): URL | null {
  try {
    const u = new URL(raw);
    if (u.protocol !== 'https:' || u.username || u.password || !u.hostname) return null;
    return new URL(u.origin);
  } catch {
    return null;
  }
}

export function openConnectWindow(rawURL: string, token: string, title: string): void {
  const origin = connectWindowOrigin(rawURL);
  if (!origin || !token) throw new Error(`${rawURL} isn't a computer's address`);
  const host = origin.host;
  tokens.set(host, token);
  const open = windows.get(host);
  if (open && !open.isDestroyed()) {
    if (open.isMinimized()) open.restore();
    open.focus();
    return;
  }
  const partition = `connect-${host}`;
  const ses = session.fromPartition(partition);
  ses.webRequest.onBeforeSendHeaders({ urls: [`https://${host}/*`] }, (details, callback) => {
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
  windows.set(host, win);
  win.on('closed', () => windows.delete(host));
  // The page names itself; the window keeps the computer's name.
  win.on('page-title-updated', (e) => e.preventDefault());
  const outside = (url: string) => {
    try {
      return new URL(url).host !== host;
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
}
