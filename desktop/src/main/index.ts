// The Electron main process. It holds no AgentBox logic: it proxies API calls,
// the event stream, WebSocket streams and media files between the renderer and
// the current environment (this machine's daemon, or one on a hub), signs in to
// hubs, installs the command-line tool, updates the app (updater.ts), and
// keeps the tray icon (tray.ts).
import { isSafeExternalUrl } from './externalurl';
import { app, BrowserWindow, clipboard, nativeImage, dialog, ipcMain, ClipboardItem, powerMonitor, powerSaveBlocker, shell, type IpcMainInvokeEvent } from 'electron';
import { writeFile } from 'node:fs/promises';
import { arch, homedir, hostname } from 'node:os';
import { join } from 'node:path';
import { AppLog, captureConsole, reportSections, type AppError } from './applog';
import { refreshIntegration } from './appimageintegration';
import { agentboxBin, cliStatus, installCli } from './cli';
import { currentTarget, isLocal, localSocket, throughLocalDaemon, savedHubs, saveHubs, type SavedHub, type Target } from './connection';
import {
  type ApiResponse,
  ensureDaemon,
  notListening,
  onStaleDaemon,
  request,
  requestLines,
  restartDaemon,
  restartIfStale,
  restartStaleDaemon,
  socketPath,
  staleDaemon,
  stopHostDaemon,
  stopStartingDaemon,
  unreachable,
} from './daemon';
import { fixWSL, followSetup, grantKVM, heardSetup, hostSetupStatus, lastSetup, onMac, restartWindows, runHostSetup, runVMMigration, startAutoSetup, stopVM, trackSetup, vmMigration, type HostSetupOptions } from './hostsetup';
import { startHomeHost, stopHomeHost } from './homehost';
import { handleMedia, registerMediaScheme } from './media';
import { registerBrowserKeys } from './browserkeys';
import { registerBrowserCookies } from './browsercookies';
import { installPhoneWeb } from './phoneweb';
import { onWindows, startRelay, stopRelay } from './relay';
import { guardStdio } from './stdio';
import { shared } from './shared';
import { setBadge, showNotice, type OSNotice } from './notify';
import { openChatFile } from './chatfiles';
import { pageThumb } from './pagethumbs';
import { registerRender } from './renders';
import { saveShare, showShare } from './share';
import { enableShortcutPortal, registerSnapShortcut, showForSnap } from './snap';
import { installAppUpdates, restartingForUpdate } from './updater';
import { learnMode, linuxVM } from './vmmode';
import { describeGone, goneReport, goneSignature, isSessionSigterm, offersReload, worthReporting, type GoneProcess } from './processgone';
import { ErrorReportSender, outcome, ReportQueue } from './reportqueue';
import type * as T from '../shared/api';
import { denyMedia } from './permissions';
import { keepAllOnClose, savedWindows } from './windowstate';
import { alertWindow, allWindows, broadcast, frontWindow, linkOf, newWindow, openWindow, retarget, setAppMenu, setCloseGuard, setHooks, setRoute, setWindowHook, startLinks, stopLinks, windowById, windowOf, type AppWindow } from './windows';
import { validRoute } from './windowlist';
import { listEditors, openInEditor } from './editors';
import { distro, linuxPath, windowsPath } from './wslpaths';
import { setLanguage, t } from '../shared/i18n/index.ts';

import type { HubAccount } from '../preload';
import './vmpower';
import './hostconnectors';
import { keepAwake } from './keepawake';
import { watchHostPower } from './hostpower';
import { AppTray } from './tray';
import { watchLoopLag } from './looplag';
import type { TrayTarget } from './traymodel';

guardStdio();
// The app's log, for problem reports (applog.ts): console and every uncaught
// error. The monitor only watches: Electron still shows its dialog for an
// uncaught exception, and the window is told, to offer or send an error
// report (the renderer's lib/errorReports.ts).
const appLog = new AppLog(app.getPath('logs'));
captureConsole(appLog);
process.on('uncaughtExceptionMonitor', (err) => broadcast('app:error', appLog.error('main', err)));
process.on('exit', () => appLog.flushSync());
// A stall of this process stalls every window: logged, and sent with the
// window's own timing to the daemon's diagnostics (looplag.ts).
watchLoopLag((lag) => {
  appLog.write('LAG', `the main process's event loop stalled ${lag.maxMs} ms (p99 ${lag.p99Ms} ms) in ${lag.windowMs / 1000} s`);
  broadcast('app:mainLag', lag);
});
registerMediaScheme();
registerBrowserKeys();
registerBrowserCookies(ipcMain);
enableShortcutPortal();
// Chromium's speechSynthesis has no voices on Linux without this (and speech-dispatcher).
if (process.platform === 'linux') app.commandLine.appendSwitch('enable-speech-dispatcher');

// Each window is on a computer of its own (windows.ts); what a window asks is
// asked of its computer. A request from no window (there are none) goes to
// the window in front's.
const sender = (event: { sender: Electron.WebContents }): AppWindow | undefined => windowOf(event.sender);
const targetOf = (event: { sender: Electron.WebContents }): Target => sender(event)?.target ?? currentTarget();

// The link of the window in front: what the tray shows.
const frontLink = () => {
  const w = frontWindow();
  return w ? linkOf(w) : undefined;
};

setHooks({
  // A SnapShot brings forward the window that leads its computer's alerts.
  onEvent: (link, event) => {
    showForSnap(link.alerts?.win, event);
    if (link === frontLink()) tray.onEvent(event);
  },
  onConnection: (link, state) => {
    if (link === frontLink()) tray.onConnection();
    // Each time this machine's daemon is back, it may be one that hasn't the
    // web version phones are served (phoneweb.ts).
    // And error reports made while it was away go now (reportqueue.ts).
    if (isLocal(link.target) && state.state === 'connected') {
      // A daemon of another version (started by the command line, or one
      // that outlived a restart) is restarted, or shown as stale.
      void restartIfStale().catch(() => {});
      void installPhoneWeb(app.getVersion()).catch((err: unknown) => console.error('phones:', err));
      void errorReports.flush();
    }
  },
});

// The tray's place to open, kept until the window asks for it (tray:take)
// when the window had to be made again for it.
let trayTarget: TrayTarget | undefined;
const tray = new AppTray({
  // Sharing what the windows on that computer just read, as they do.
  call: (method, path, body) => {
    const ask = () => callDaemon(method, path, body);
    return frontLink()?.read(method, path, ask) ?? ask();
  },
  connected: () => frontLink()?.events.state.state === 'connected',
  computer: () => frontLink()?.key,
  showWindow,
  open: (target) => {
    const w = frontWindow();
    if (w && !w.win.isDestroyed()) {
      showWindow();
      w.win.webContents.send('tray:open', target);
      return;
    }
    trayTarget = target;
    showWindow();
  },
});
ipcMain.handle('tray:take', () => {
  const target = trayTarget;
  trayTarget = undefined;
  return target ?? null;
});
// With the tray keeping AgentBox running, launching it again shows the one
// already running instead of a second one with a second icon. The second
// one quits before it makes a window, and leaves a Mac's VM to the first.
const duplicate = tray.keepRunning && !app.requestSingleInstanceLock();
if (duplicate) app.quit();
app.on('second-instance', () => showWindow());

// api:request answers a request the daemon never saw, because there was no
// daemon to reach, as the daemon would refuse it: a 503 saying why. That's an
// expected state, not an error, while the VM stops, starts or is paused (the
// forward to its daemon closes each connection then): the renderer shows it
// from the event stream's connection state, and a rejection here would be
// logged by Electron for every call.
const apiRequest = (target: Target, method: string, path: string, body?: unknown) => reach(target, () => request(method, path, body, target));
async function reach(target: Target, ask: () => Promise<ApiResponse>): Promise<ApiResponse> {
  try {
    return await ask();
  } catch (err) {
    if (!throughLocalDaemon(target) || !notListening(err)) return unreachable(err);
  }
  try {
    await ensureDaemon();
    return await ask();
  } catch (err) {
    return unreachable(err);
  }
}
ipcMain.handle('api:request', (event, method: string, path: string, body?: unknown): Promise<ApiResponse> => {
  const w = sender(event);
  if (!w) return apiRequest(currentTarget(), method, path, body);
  // Windows on one computer share its reads (windows.ts).
  return linkOf(w).read(method, path, () => apiRequest(w.target, method, path, body));
});
// api:lines is api:request for an overview, whose lines are sent on as they
// come, and then how it ended: on one channel, so that comes last.
ipcMain.on('api:lines', (event, id: string, path: string) => {
  const w = sender(event);
  const target = targetOf(event);
  const tell = (lines: string[], end?: ApiResponse) => {
    if (!event.sender.isDestroyed()) event.sender.send('api:lines', id, lines, end);
  };
  const ask = (onLines: (lines: string[]) => void) => reach(target, () => requestLines(path, target, onLines));
  if (!path.startsWith('/v1/overview?')) return tell([], { status: 400, body: JSON.stringify({ error: `not an overview: ${path}` }), contentType: 'application/json' });
  void (w ? linkOf(w).lines(path, tell, ask) : ask(tell)).then((end) => tell([], end));
});
// What the tray asks: of the computer of the window in front.
const callDaemon = (method: string, path: string, body?: unknown) => apiRequest(currentTarget(), method, path, body);
const setKeepAwake = keepAwake(powerSaveBlocker);
ipcMain.handle('keepawake:set', (event, on: boolean) => setKeepAwake(event.sender, on));
ipcMain.handle('daemon:connection', (event) => {
  const w = sender(event);
  return w ? linkOf(w).events.state : { state: 'connecting' };
});
// The computer's power, for the renderer's presence lease (main/hostpower.ts):
// powerMonitor answers only once the app is ready.
let hostPower: (() => T.HostPower) | undefined;
ipcMain.handle('power:get', (): T.HostPower => hostPower?.() ?? { onBattery: false });
ipcMain.handle('daemon:stale', () => staleDaemon());
ipcMain.handle('daemon:restartStale', () => restartStaleDaemon());
onStaleDaemon((stale) => broadcast('daemon:stale', stale));
ipcMain.handle('app:info', () => ({
  socket: onWindows ? localSocket() : socketPath,
  version: app.getVersion(),
  electron: process.versions.electron,
  packaged: app.isPackaged,
  platform: process.platform,
}));

// Problem reports: the app's own sections, which the daemon redacts and
// sends with its own (internal/daemon/report.go), and the window's uncaught
// errors, kept with the main process's.
const appReportSections = () =>
  reportSections(appLog, {
    version: app.getVersion(),
    electron: process.versions.electron,
    chrome: process.versions.chrome,
    platform: process.platform,
    arch: arch(),
    target: { local: 'this machine', hub: 'an environment on a hub', connect: 'another computer, through AgentBox Connect' }[currentTarget().kind],
    vmMode: linuxVM(),
  });
ipcMain.handle('report:sections', appReportSections);
// Automatic error reports, the window's and this process's own, go through
// here, to wait for a daemon that can't be reached (reportqueue.ts).
const errorReports = new ErrorReportSender(new ReportQueue(join(app.getPath('userData'), 'error-reports.json')), async (req) =>
  outcome(await callDaemon('POST', '/v1/reports', req)),
);
ipcMain.handle('report:send', (_event, req: T.ReportRequest) => {
  if (req?.kind !== 'error') throw new Error('only error reports are sent this way');
  return errorReports.send(req);
});
ipcMain.on('report:windowError', (_event, err: Pick<AppError, 'name' | 'message' | 'stack'>) => appLog.windowError(err));
ipcMain.handle('report:openLogs', () => shell.openPath(app.getPath('logs')));

// Each window's WebSockets are its own: they close with it.
ipcMain.handle('stream:open', (event, path: string) => {
  if (!path.startsWith('/v1/')) throw new Error(`not an API path: ${path}`);
  const w = sender(event);
  if (!w) throw new Error('no window');
  return w.streams.open(path, w.target);
});
ipcMain.on('stream:write', (event, id: number, data: Uint8Array | string) => sender(event)?.streams.write(id, data));
ipcMain.on('stream:close', (event, id: number) => sender(event)?.streams.close(id));

// Hubs and environments.

export interface EnvironmentTarget {
  kind: 'local' | 'hub' | 'connect';
  hub?: string;
  email?: string;
  environmentId?: string;
  environmentName?: string;
  // machineId: the Connect computer a 'connect' target is, reached through
  // this machine's daemon (connection.ts).
  machineId?: string;
}

function describe(t: Target): EnvironmentTarget {
  if (t.kind === 'local') return { kind: 'local' };
  if (t.kind === 'connect') return { kind: 'connect', machineId: t.machineId, environmentName: t.name };
  return { kind: 'hub', hub: t.hub.url, email: t.hub.email, environmentId: t.environmentId, environmentName: t.environmentName };
}

// hubCall calls a hub's own API, and throws its error message.
async function hubCall<T>(hub: string, method: string, path: string, token?: string, body?: unknown): Promise<T> {
  const res = await fetch(`${hub}${path}`, {
    method,
    headers: { ...(token ? { Authorization: `Bearer ${token}` } : {}), ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  if (!res.ok) {
    let message = text.trim() || `HTTP ${res.status}`;
    try {
      message = JSON.parse(text).error ?? message;
    } catch {
      // not JSON
    }
    throw new Error(message);
  }
  return (text ? JSON.parse(text) : undefined) as T;
}

function savedHub(url: string): SavedHub {
  const hub = savedHubs().find((h) => h.url === url);
  if (!hub) throw new Error(t('web.main.notSignedIn', { url }));
  return hub;
}

ipcMain.handle('hubs:list', () => savedHubs().map(({ url, email }) => ({ url, email })));

// What this app calls itself on a hub's list of devices.
function deviceLabel(): string {
  return `AgentBox app on ${hostname()}`;
}

// Accounts made on a hub before pairing still sign in with a password; the
// hub's web app does (web/SignIn.tsx).
ipcMain.handle('hubs:login', async (_event, url: string, email: string, password: string): Promise<HubAccount> => {
  url = url.trim().replace(/\/+$/, '');
  if (!/^https?:\/\/[^/]+$/.test(url)) throw new Error(t('web.main.notAHub', { url }));
  const session = await hubCall<T.HubSession>(url, 'POST', '/v1/auth/login', undefined, { email, password, label: deviceLabel() });
  saveHubs([{ url, email: session.user.email, token: session.token }, ...savedHubs().filter((h) => h.url !== url)]);
  return { url, email: session.user.email };
});
ipcMain.handle('hubs:logout', async (_event, url: string) => {
  const hub = savedHub(url);
  await hubCall(url, 'POST', '/v1/auth/logout', hub.token).catch(() => {});
  saveHubs(savedHubs().filter((h) => h.url !== url));
  // Every window on that hub's environments goes back to this machine.
  for (const w of allWindows()) if (w.target.kind === 'hub' && w.target.hub.url === url) switchTo(w, { kind: 'local' });
});
// Every window's switcher polls these, like host setup's status and the
// command-line tool's below: one call answers them all (shared.ts).

// Signing in to a hub from here (a setup link, a pairing code approved from
// another device, or a password) is gone: a hub signs computers in as
// AgentBox Connect does (Settings → Connect). Hubs signed in to before keep
// their token, listed and usable as they were, until they're signed out.

ipcMain.handle('hubs:pairing', (_event, url: string, code: string) => hubCall(url, 'GET', `/v1/pairings/${encodeURIComponent(code)}`, savedHub(url).token));
ipcMain.handle('hubs:decide', (_event, url: string, code: string, approve: boolean) =>
  hubCall(url, 'POST', `/v1/pairings/${encodeURIComponent(code)}/${approve ? 'approve' : 'deny'}`, savedHub(url).token),
);
ipcMain.handle('hubs:devices', (_event, url: string) => hubCall(url, 'GET', '/v1/devices', savedHub(url).token));
ipcMain.handle('hubs:revokeDevice', (_event, url: string, id: string) => hubCall(url, 'DELETE', `/v1/devices/${encodeURIComponent(id)}`, savedHub(url).token));
// Every window's switcher polls these, like host setup's status and the
// command-line tool's below: one call answers them all (shared.ts).
const hubEnvironments = shared((url: string) => hubCall(url, 'GET', '/v1/environments', savedHub(url).token));
ipcMain.handle('hubs:environments', (_event, url: string) => hubEnvironments(url));

// switchTo moves one window to another computer; the others stay where they are.
function switchTo(w: AppWindow, next: Target): void {
  retarget(w, next);
  if (!w.win.isDestroyed()) w.win.webContents.send('target:changed', describe(next));
}

ipcMain.handle('target:get', (event) => describe(targetOf(event)));
ipcMain.handle('target:set', (event, next: EnvironmentTarget) => {
  const w = sender(event);
  if (!w) throw new Error('no window');
  if (next.kind === 'local') switchTo(w, { kind: 'local' });
  else if (next.kind === 'connect') {
    if (typeof next.machineId !== 'string' || !next.machineId) throw new Error('no computer');
    switchTo(w, { kind: 'connect', machineId: next.machineId, name: String(next.environmentName ?? '') });
  } else switchTo(w, { kind: 'hub', hub: savedHub(next.hub ?? ''), environmentId: next.environmentId ?? '', environmentName: next.environmentName ?? '' });
  return describe(w.target);
});

// Windows: a new one, on the asking window's computer, on a route of its or
// that computer's Home; a window's route as it changes, kept for the next
// launch; and whether this window leads its computer's alerts.
ipcMain.on('window:new', (event, route?: unknown) => {
  newWindow(sender(event) ?? frontWindow(), validRoute(route));
});
ipcMain.on('window:route', (event, route: unknown) => {
  const w = sender(event);
  if (w) setRoute(w, route);
});
ipcMain.handle('window:alerts', (event) => {
  const w = sender(event);
  return w ? alertWindow(w) : true;
});

const sharedCliStatus = shared(async () => cliStatus());
ipcMain.handle('cli:status', () => sharedCliStatus());
ipcMain.handle('cli:install', () => installCli());

// Host setup runs the command-line tool as root through pkexec, not the
// daemon: the daemon runs as you, and root is the point. Its output goes to
// the Setup page as it comes, like a job's log.
const sharedHostSetup = shared(hostSetupStatus);
ipcMain.handle('hostsetup:status', () => sharedHostSetup());
// On Linux, { vm: true } runs AgentBox in a VM instead (vmmode.ts), after
// stopping the daemon this machine ran itself. On a Mac, { driver: 'vz' }
// makes the experimental vz driver's VM instead of Lima's.
ipcMain.handle('hostsetup:run', async (_event, options?: Pick<HostSetupOptions, 'vm' | 'cpus' | 'memoryCap' | 'driver' | 'krunkit'>) => {
  const chosen: HostSetupOptions = {
    vm: options?.vm === true,
    driver: options?.driver === 'vz' ? 'vz' : undefined,
    krunkit: options?.krunkit === true,
    cpus: typeof options?.cpus === 'number' ? options.cpus : undefined,
    memoryCap: typeof options?.memoryCap === 'string' ? options.memoryCap : undefined,
    before: stopHostDaemon,
  };
  return trackSetup(() => setUpHost(chosen));
});

async function setUpHost(options: HostSetupOptions): Promise<{ restarted: boolean }> {
  const heard = (text: string) => {
    heardSetup(text);
    broadcast('hostsetup:output', text);
  };
  await runHostSetup(heard, options);
  // A daemon that started before this ran found no Incus; the one started now
  // does, and the Setup page turns green without anyone logging out.
  const restarted = await restartDaemon().catch(() => false);
  return { restarted };
}

// On Linux, AgentBox's VM needs /dev/kvm: this gives it to the user, through
// the desktop's password dialog, without a new login.
ipcMain.handle('hostsetup:kvm', () => grantKVM((text) => broadcast('hostsetup:output', text)));
ipcMain.handle('hostsetup:auto-start', (event) => startAutoSetup(isLocal(targetOf(event)), () => setUpHost({})));
ipcMain.handle('hostsetup:last-run', (event) => (isLocal(targetOf(event)) ? lastSetup() : null));
ipcMain.handle('hostsetup:follow-run', () => followSetup());
ipcMain.handle('hostsetup:wsl-fix', () => fixWSL((text) => broadcast('hostsetup:output', text)));
ipcMain.handle('hostsetup:wsl-restart', (_e, firmware: unknown) => restartWindows(firmware === true, (text) => broadcast('hostsetup:output', text)));

// Moving this Linux machine's own AgentBox into AgentBox's VM (`agentbox vm
// migrate`), and removing its old machines afterwards: no password, like vm
// init. Every page's data is the VM's daemon's afterwards.
ipcMain.handle('vmmigrate:status', () => vmMigration());
ipcMain.handle('vmmigrate:run', (_event, removeOld?: boolean) =>
  runVMMigration((text) => broadcast('vmmigrate:output', text), removeOld === true),
);

// On Windows the daemon only knows the WSL distro's paths: the picker starts in
// the distro, where projects belong, and what it picks is given in Linux terms.
// A folder on a Windows drive becomes /mnt/<drive>/..., which Add project then
// offers to copy into the distro, since the daemon won't add it as it is.
// The renderer says which language it speaks, for the dialogs opened here.
ipcMain.on('app:language', (_event, tag: string) => {
  setLanguage(tag);
  setAppMenu();
});

ipcMain.handle('dialog:directory', async (event: IpcMainInvokeEvent) => {
  const win = sender(event)?.win;
  const options = {
    title: t('main.addProject'),
    properties: ['openDirectory' as const],
    ...(onWindows ? { defaultPath: `\\\\wsl.localhost\\${distro}\\home` } : {}),
  };
  const result = win ? await dialog.showOpenDialog(win, options) : await dialog.showOpenDialog(options);
  if (result.canceled) return null;
  const picked = result.filePaths[0];
  if (!onWindows) return picked;
  const path = linuxPath(picked);
  if (!path) throw new Error(t('main.notInDistro', { picked, distro }));
  return path;
});
// A file to import, or where to write an export: like the folder picker, in
// the distro's terms on Windows.
const daemonPath = (picked: string) => {
  if (!onWindows) return picked;
  const path = linuxPath(picked);
  if (!path) throw new Error(t('main.notInDistro', { picked, distro }));
  return path;
};
const inDistro = onWindows ? `\\\\wsl.localhost\\${distro}\\home` : undefined;
ipcMain.handle('dialog:file', async (event, title: string) => {
  const win = sender(event)?.win;
  const options = { title, properties: ['openFile' as const], ...(inDistro ? { defaultPath: inDistro } : {}) };
  const result = win ? await dialog.showOpenDialog(win, options) : await dialog.showOpenDialog(options);
  return result.canceled ? null : daemonPath(result.filePaths[0]);
});
ipcMain.handle('dialog:saveFile', async (event, title: string, name: string) => {
  const win = sender(event)?.win;
  const options = { title, defaultPath: inDistro ? `${inDistro}\\${name}` : name };
  const result = win ? await dialog.showSaveDialog(win, options) : await dialog.showSaveDialog(options);
  return result.canceled || !result.filePath ? null : daemonPath(result.filePath);
});
// The daemon's paths are the distro's; Explorer opens them through \\wsl.localhost.
const hostPath = (path: string) => (onWindows ? windowsPath(path) : path);
ipcMain.handle('shell:openPath', (_event, path: string) => shell.openPath(hostPath(path)));
ipcMain.handle('chatFile:open', (event, path: string, name: string) => openChatFile(path, name, targetOf(event)));
ipcMain.handle('share:save', (event, path: string, name: string) => saveShare(sender(event)?.win, String(path), String(name), targetOf(event)));
ipcMain.handle('share:show', (_event, file: string) => showShare(String(file)));
ipcMain.handle('shell:showItem', (_event, path: string) => shell.showItemInFolder(hostPath(path)));
// An agent's worktree in a code editor on this computer, inside the agent's
// machine over SSH (main/editors.ts): only the editors found here, by ID, at
// a URL or with a command made there from the agent's instance and path.
ipcMain.handle('editors:list', () => listEditors());
ipcMain.handle('editors:open', (_event, id: string, instance: string, worktree: string) =>
  openInEditor(String(id), String(instance), String(worktree), agentboxBin(), (url) => shell.openExternal(url)),
);
ipcMain.handle('shell:openExternal', async (_event, url: string) => {
  if (!isSafeExternalUrl(url)) throw new Error(t('web.main.notAWebAddress', { url }));
  await shell.openExternal(url);
});
ipcMain.handle('pageThumb:get', (event, path: string, key: string) => pageThumb(path, key, targetOf(event)));
ipcMain.handle('render:register', (_event, html: string, network: boolean) => registerRender(String(html), !!network));
// Only the window leading its computer's alerts shows an OS notification:
// every window on it was told the same thing.
ipcMain.handle('notify:show', (event, notice: OSNotice) => {
  const w = sender(event);
  if (!w || !alertWindow(w)) return false;
  return showNotice(w.win, notice, (id) => w.win.webContents.send('notify:click', id));
});
ipcMain.on('notify:badge', (_event, count: number) => setBadge(frontWindow()?.win, typeof count === 'number' ? count : 0));
ipcMain.on('clipboard:write', (_event, text: string) => clipboard.writeText(text));
ipcMain.handle('clipboard:read', () => clipboard.readText());
// A PNG the renderer drew (the weekly recap's share card): onto the clipboard,
// or into a file the user picks. Saving answers whether it was saved.
ipcMain.on('clipboard:writeImage', (_event, png: Uint8Array) => void clipboard.write([new ClipboardItem({ 'image/png': new Blob([Buffer.from(png)], { type: 'image/png' }) })]));
ipcMain.handle('image:save', async (event, name: string, png: Uint8Array) => {
  const win = sender(event)?.win;
  const options = { title: t('main.saveImage'), defaultPath: join(app.getPath('downloads'), name), filters: [{ name: 'PNG', extensions: ['png'] }] };
  const result = win ? await dialog.showSaveDialog(win, options) : await dialog.showSaveDialog(options);
  if (result.canceled || !result.filePath) return false;
  await writeFile(result.filePath, png);
  return true;
});
installAppUpdates(broadcast);

// Chromium's processes that die (processgone.ts): a window's renderer, the
// GPU process, the rest. Each is logged and reported once a run; a window
// whose page went, or that nothing may draw any more, is offered a reload.
let quitting = false;
app.on('before-quit', () => (quitting = true));
const goneSeen = new Set<string>();
let reloadAsked = false;
let lastSigtermAt: number | undefined; // a child lost to SIGTERM: the session is ending

function processGone(gone: GoneProcess, window?: BrowserWindow): void {
  if (isSessionSigterm(gone)) lastSigtermAt = Date.now();
  if (!worthReporting(gone, quitting, { lastSigtermAt })) return;
  appLog.processGone(describeGone(gone));
  if (!goneSeen.has(goneSignature(gone))) {
    goneSeen.add(goneSignature(gone));
    void errorReports.send(goneReport(gone, appReportSections().find((s) => s.id === 'app'))).catch(() => {});
  }
  if (window && offersReload(gone)) void offerReload(window, gone);
}

// offerReload asks whether to reload the window, one question at a time.
async function offerReload(window: BrowserWindow, gone: GoneProcess): Promise<void> {
  if (reloadAsked || window.isDestroyed()) return;
  reloadAsked = true;
  try {
    const { response } = await dialog.showMessageBox(window, {
      type: 'warning',
      title: 'AgentBox',
      message: gone.process === 'window' ? t('main.windowGone') : t('main.gpuGone'),
      detail: t('main.goneDetail', { reason: gone.reason, code: String(gone.exitCode) }),
      buttons: [t('main.reloadWindow'), t('main.notNow')],
      defaultId: 0,
      cancelId: 1,
    });
    if (response === 0 && !window.isDestroyed()) window.webContents.reload();
  } finally {
    reloadAsked = false;
  }
}

app.on('child-process-gone', (_event, details) =>
  processGone({ process: details.type, reason: details.reason, exitCode: details.exitCode, name: details.name ?? details.serviceName }, frontWindow()?.win),
);
setWindowHook((w) => {
  w.win.webContents.on('render-process-gone', (_event, details) => processGone({ process: 'window', reason: details.reason, exitCode: details.exitCode }, w.win));
});
// Kept running in the tray (tray.ts), closing the last window hides it: it
// keeps its pages, toasts and OS notifications, and comes back as it was.
setCloseGuard(() => !quitting && !restartingForUpdate() && tray.keepRunning);

// openSavedWindows opens the windows that were open when the app last
// closed, each on its route and computer, or one new window on Home.
function openSavedWindows(): void {
  const saved = savedWindows();
  for (const w of saved.length ? saved : [{}]) openWindow(w);
}

// showWindow brings the window in front forward, making one again if every
// window was closed.
function showWindow(): void {
  if (!app.isReady()) return;
  const w = frontWindow();
  if (!w || w.win.isDestroyed()) {
    openSavedWindows();
    return;
  }
  if (w.win.isMinimized()) w.win.restore();
  w.win.show();
  w.win.focus();
}

// A Mac's dock icon clicked while the window is hidden in the menu bar.
app.on('activate', () => showWindow());

void app.whenReady().then(async () => {
  hostPower = watchHostPower(powerMonitor, (power) => broadcast('power:change', power));
  if (duplicate) return;
  handleMedia((id) => windowById(id)?.target ?? currentTarget());
  denyMedia();
  setAppMenu();
  openSavedWindows();
  tray.start();
  registerSnapShortcut();
  // After an update the launcher still has the old icon: refresh what's there.
  void refreshIntegration(
    { appImage: process.env.APPIMAGE, appDir: process.env.APPDIR, home: homedir() },
    { resize: (png, size) => nativeImage.createFromBuffer(png).resize({ width: size, height: size, quality: 'best' }).toPNG() },
  ).catch(() => {});
  // The relay answers at once, whether or not WSL does: it only reaches into
  // the distro on the first request.
  if (onWindows) await startRelay(agentboxBin()).catch(() => {});
  void startHomeHost();
  await learnMode();
  await restartIfStale().catch(() => {});
  startLinks();
});

// On Linux, closing the app leaves the daemon and every agent running: they're
// this machine's own, and the command-line tool keeps using them. In VM mode
// that includes the VM: stopping it is the top bar's Free resources, not
// quitting (vmmode.ts).
app.on('window-all-closed', () => {
  stopLinks();
  stopHomeHost();
  stopRelay();
  app.quit();
});

// On a Mac they run in AgentBox's VM, and quitting the app, by closing its
// window or with Cmd+Q, stops the VM too. The quit waits for the stop, with the
// window hidden, but not for longer than vmStopTimeout: after that the app quits
// and the stop carries on without it. The next launch starts the VM again, the
// way it starts a daemon that isn't running (ensureDaemon). An app that starts
// no daemon (AGENTBOX_NO_AUTOSTART) never started the VM, and leaves it be.
const vmStopTimeout = 60_000;
let vmStop: 'pending' | 'stopping' | 'done' = onMac && !process.env.AGENTBOX_NO_AUTOSTART && !duplicate ? 'pending' : 'done';

app.on('before-quit', (event) => {
  // Every window closing from here on is kept, to open again next launch.
  keepAllOnClose();
  // Restarting into a new version (updater.ts): the VM stays up for it.
  if (vmStop === 'done' || restartingForUpdate()) return;
  event.preventDefault();
  if (vmStop === 'stopping') return;
  vmStop = 'stopping';
  stopLinks();
  stopHomeHost();
  for (const window of BrowserWindow.getAllWindows()) window.hide();
  const stopped = stopStartingDaemon().then(stopVM);
  const timedOut = new Promise<void>((resolve) => setTimeout(resolve, vmStopTimeout));
  void Promise.race([stopped, timedOut])
    .catch((err: unknown) => console.error("stopping AgentBox's VM:", err))
    .finally(() => {
      vmStop = 'done';
      app.quit();
    });
});
