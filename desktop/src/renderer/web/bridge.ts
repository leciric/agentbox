// The app's bridge in a browser: the same surface as the desktop app's preload
// script, over HTTP with a cookie. Two things serve the app this way.
//
// A hub: its API with the session cookie. There's one hub (this page's
// origin); the environment you pick is remembered in this browser.
//
// A daemon, to a phone on its local network (internal/daemon/lan.go), which
// marks the page it serves with <meta name="agentbox-lan">: its API is under
// /api, for a phone paired with it, and there are no environments to pick.
//
// What needs your own machine (installing the command-line tool, its folder
// picker, opening local folders) isn't available either way.
import type { ApiResponse, Bridge, CliStatus, ConnectionState, EnvironmentTarget, HostSetupStatus, HubAccount, HubEnvironment } from '../../preload';
import * as T from '../../shared/api.ts';
import { maxErrorReportsPerRun } from '../../shared/errors.ts';
import { t, type MessageKey } from '../../shared/i18n/index.ts';
import { reconnector } from './reconnect.ts';
import { webStreams } from './streams.ts';

// lan says a daemon serves this page to a phone, not a hub.
export const lan = document.querySelector('meta[name="agentbox-lan"]') !== null;

// lanRoot is where the daemon serves a phone this page: / on its own port or
// tunnel, or a path of the hub that serves the daemon (/phone/ on an
// AgentBox server). The page is always at its root, as the app routes in the
// fragment, so /lan and /api are under it.
export const lanRoot = new URL('./', location.href).pathname;

const storageKey = 'agentbox.environment';

function loadTarget(): EnvironmentTarget {
  if (lan) return { kind: 'local' };
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey) ?? 'null') as EnvironmentTarget | null;
    if (saved?.kind === 'hub' && saved.environmentId) return { ...saved, hub: location.origin };
  } catch {
    // nothing saved
  }
  return { kind: 'hub', hub: location.origin };
}

let target = loadTarget();
const targetListeners = new Set<(t: EnvironmentTarget) => void>();
const apiBase = () => (lan ? `${lanRoot}api` : `/v1/environments/${encodeURIComponent(target.environmentId ?? '')}/api`);

async function hubCall<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: 'same-origin',
    headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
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

// The event stream of the current environment.
let connection: ConnectionState = { state: 'connecting' };
let source: EventSource | undefined;
const connectionListeners = new Set<(s: ConnectionState) => void>();
const eventListeners = new Set<(e: unknown) => void>();
const noticeClickListeners = new Set<(id: string) => void>();

function setConnection(next: ConnectionState) {
  connection = next;
  for (const fn of connectionListeners) fn(next);
}

// The stream is followed again from scratch, rather than trusted to
// EventSource's own retries, when those can't be relied on (reconnect.ts):
// an answer that isn't the stream (a tunnel's 502) ends its retries for
// good, and a phone that slept, or a tunnel that dropped without a word,
// leaves a stream that looks open and carries nothing. The phone's stream
// says it is alive every 15 seconds (?ping=1), which is how a silent one is
// told apart from a quiet one. Each time it opens again, lib/events.ts reads
// everything again, which is how nothing sent meanwhile is lost.
const reconnect = reconnector({
  follow: () => followEvents(),
  connected: () => connection.state === 'connected',
  // Only the phone's stream pings; the hub's relays the daemon's comments.
  silentAfter: () => (lan ? 45_000 : undefined),
});

function followEvents() {
  source?.close();
  source = undefined;
  if (!lan && !target.environmentId) return;
  reconnect.started();
  // Only a first attempt is news: retrying stays "disconnected" until one
  // gets through, as the desktop's EventStream does.
  if (connection.state !== 'disconnected') setConnection({ state: 'connecting' });
  const es = new EventSource(`${apiBase()}/v1/events${lan ? '?ping=1' : ''}`, { withCredentials: true });
  source = es;
  es.onopen = () => {
    reconnect.opened();
    setConnection({ state: 'connected' });
  };
  es.addEventListener('ping', () => reconnect.heard());
  es.onerror = () => {
    if (source !== es) return;
    // Retried by EventSource itself while it is CONNECTING; once it has
    // given up (CLOSED), by us, a little later each time.
    if (es.readyState === EventSource.CLOSED) reconnect.failed();
    if (lan) {
      // A phone that was unpaired meanwhile is sent back to pairing.
      setConnection({ state: 'disconnected', error: t('web.phone.unreachable') });
      void fetch(`${lanRoot}lan/session`, { credentials: 'same-origin' })
        .then((res) => {
          if (res.status === 401) location.reload();
        })
        .catch(() => {});
      return;
    }
    // EventSource retries by itself; say why when the hub can tell.
    setConnection({ state: 'disconnected', error: target.environmentName ? t('web.bridge.envUnreachable', { name: target.environmentName }) : t('web.bridge.theEnvUnreachable') });
    void hubCall<HubEnvironment[]>('GET', '/v1/environments')
      .then((envs) => {
        const env = envs.find((e) => e.id === target.environmentId);
        if (env && !env.online && source === es) setConnection({ state: 'disconnected', error: t('web.bridge.envOffline', { name: env.name }) });
      })
      .catch(() => {});
  };
  const deliver = (message: MessageEvent<string>) => {
    reconnect.heard();
    try {
      const event = JSON.parse(message.data);
      for (const fn of eventListeners) fn(event);
    } catch {
      // not an event we understand
    }
  };
  const types = [T.EventJob, T.EventJobLog, T.EventAgent, T.EventUsage, T.EventProject, T.EventMedia, T.EventPulls, T.EventTheme, T.EventUpdate, T.EventLAN, T.EventChat, T.EventChatCache, T.EventLeadSessions, T.EventQuestion, T.EventAgentEvent];
  for (const type of types) es.addEventListener(type, deliver as EventListener);
}

function listen<F>(set: Set<F>, fn: F): () => void {
  set.add(fn);
  return () => {
    set.delete(fn);
  };
}

// WebSocket streams: terminals, and the browser and Android views.
const { stream, closeAll: closeStreams } = webStreams(
  (path) => `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}${apiBase()}${path}`,
);

let errorReportsSent = 0;

const unavailable = (message: MessageKey) => () => Promise.reject(new Error(t(message)));

export const webBridge: Bridge & { web: true; lan: boolean } = {
  web: true,
  lan,
  hostPower: async () => ({ onBattery: false }),
  onHostPower: () => () => {},
  keepAwake: async () => {},
  // A browser has no tray.
  tray: { settings: async () => null, set: unavailable('web.bridge.tray'), reviewing: () => {}, onOpen: () => () => {} },
  request: async (method: string, path: string, body?: unknown): Promise<ApiResponse> => {
    const res = await fetch(apiBase() + path, {
      method,
      credentials: 'same-origin',
      headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    return { status: res.status, body: await res.text(), contentType: res.headers.get('content-type') ?? '' };
  },
  connection: () => Promise.resolve(connection),
  onConnection: (fn) => listen(connectionListeners, fn),
  onEvent: (fn) => listen(eventListeners, fn),
  // The web app is served by the daemon itself, so they're the same version.
  staleDaemon: () => Promise.resolve(null),
  onStaleDaemon: () => () => {},
  restartStaleDaemon: () => Promise.resolve(),
  info: () => Promise.resolve({ socket: location.origin, version: 'web', electron: '', packaged: false, platform: 'web' }),
  stream,
  cli: {
    status: () =>
      Promise.resolve<CliStatus>({ linkPath: '', linked: false, path: null, version: null, onPath: false, bundled: false, binary: null }),
    install: unavailable('web.bridge.installCli'),
  },
  hostSetup: {
    status: () => Promise.resolve<HostSetupStatus>({ pkexec: null, user: '', running: false, resizing: false, vm: null, wsl: null }),
    run: unavailable('web.bridge.hostSetup'),
    grantKVM: unavailable('web.bridge.hostSetup'),
    fixWSL: unavailable('web.bridge.hostSetup'),
    restartWindows: unavailable('web.bridge.hostSetup'),
    onOutput: () => () => {},
  },
  // A phone has no app to update.
  appUpdate: {
    support: () => Promise.resolve({ inPlace: false, reason: 'unknown' }),
    start: () => Promise.resolve({ ok: false, code: 'unsupported', detail: 'unknown' }),
    onProgress: () => () => {},
  },
  vmMigrate: {
    status: () => Promise.resolve(null),
    run: unavailable('web.bridge.vmMigrate'),
    removeOld: unavailable('web.bridge.vmRemoveOld'),
    onOutput: () => () => {},
  },
  vm: {
    resize: unavailable('web.bridge.vmResize'),
    swapOff: unavailable('web.bridge.vmSwap'),
    onSwapOutput: () => () => {},
    onOutput: () => () => {},
    power: () => Promise.resolve(null),
    act: unavailable('web.bridge.vmPower'),
    disk: () => Promise.resolve(null),
    remakeWithKrunkit: unavailable('web.bridge.vmKrunkit'),
    onKrunkitOutput: () => () => {},
  },
  hubs: {
    list: async () => {
      if (lan) return [];
      const me = await hubCall<{ email: string }>('GET', '/v1/me');
      return [{ url: location.origin, email: me.email }] satisfies HubAccount[];
    },
    login: async (_url, email, password) => {
      const session = await hubCall<{ user: { email: string } }>('POST', '/v1/auth/login', { email, password, label: 'browser' });
      return { url: location.origin, email: session.user.email };
    },
    logout: async () => {
      await hubCall('POST', '/v1/auth/logout').catch(() => {});
      localStorage.removeItem(storageKey);
      location.reload();
    },
    environments: () => hubCall<HubEnvironment[]>('GET', '/v1/environments'),
    // A browser connects itself on the hub's own page (/hub/connect).
    connect: unavailable('web.bridge.hubConnect'),
    pairWait: unavailable('web.bridge.hubConnect'),
    pairCancel: () => Promise.resolve(),
    pairing: (_url, code) => hubCall<T.HubPairingInfo>('GET', `/v1/pairings/${encodeURIComponent(code)}`),
    decide: (_url, code, approve) => hubCall<T.HubPairingInfo>('POST', `/v1/pairings/${encodeURIComponent(code)}/${approve ? 'approve' : 'deny'}`),
    devices: () => hubCall<T.HubDevice[]>('GET', '/v1/devices'),
    revokeDevice: async (_url, id) => {
      await hubCall('DELETE', `/v1/devices/${encodeURIComponent(id)}`);
    },
  },
  target: {
    get: () => Promise.resolve(target),
    set: (next) => {
      target = { kind: 'hub', hub: location.origin, environmentId: next.environmentId, environmentName: next.environmentName };
      localStorage.setItem(storageKey, JSON.stringify(target));
      closeStreams();
      followEvents();
      for (const fn of targetListeners) fn(target);
      return Promise.resolve(target);
    },
    onChange: (fn) => listen(targetListeners, fn),
  },
  mediaUrl: (id: string, path?: string) =>
    `${apiBase()}/v1/media/${encodeURIComponent(id)}/file${path ? `?path=${encodeURIComponent(path)}` : ''}`,
  mediaThumbUrl: (id: string) => `${apiBase()}/v1/media/${encodeURIComponent(id)}/thumb`,
  chatImageUrl: (path: string) => `${apiBase()}${path}`,
  // No offscreen window to draw a page in: its tile is drawn from its title.
  // The phone has no render host: a chat's page is its frame's srcdoc, under
  // the app's policy, so its scripts don't run.
  renderUrl: () => Promise.resolve(null),
  pageThumb: () => Promise.resolve(null),
  // The web app has no main process: a report carries only the daemon's
  // sections and the page's own errors, and an error report the daemon can't
  // be reached for is dropped, with no disk to keep it on.
  report: {
    sections: () => Promise.resolve([]),
    windowError: () => {},
    onAppError: () => () => {},
    onMainLag: () => () => {},
    openLogs: unavailable('web.bridge.openLogs'),
    send: async (req) => {
      if (errorReportsSent >= maxErrorReportsPerRun) return 'capped';
      errorReportsSent++;
      const res = await webBridge.request('POST', '/v1/reports', req).catch(() => undefined);
      if (!res) return 'unreachable';
      return res.status < 300 ? 'sent' : 'refused';
    },
  },
  pickDirectory: () => Promise.resolve(null),
  pickFile: () => Promise.resolve(null),
  pickSaveFile: () => Promise.resolve(null),
  setLanguage: () => {},
  openPath: unavailable('web.bridge.openPath'),
  // A browser saves a file sent in a chat, for the phone to open as it opens downloads.
  openChatFile: (path: string, name: string) => {
    const link = document.createElement('a');
    link.href = `${apiBase()}${path}`;
    link.download = name;
    link.click();
    return Promise.resolve('');
  },
  // A browser downloads the page, where it puts downloads.
  saveShare: (path: string, name: string) => {
    const link = document.createElement('a');
    link.href = `${apiBase()}${path}`;
    link.download = name;
    link.click();
    return Promise.resolve('');
  },
  showShare: () => Promise.resolve(),
  showItem: unavailable('web.bridge.showItem'),
  // The editor runs where the files are: on the machine itself.
  editors: { list: async () => [], open: unavailable('web.bridge.openPath') },
  openConnectMachine: unavailable('web.bridge.openConnectMachine'),
  // A browser saves no computers of its own (main/computers.ts).
  computers: { list: async () => [] },
  openExternal: (url) => {
    window.open(url, '_blank', 'noopener');
    return Promise.resolve();
  },
  // The browser's own notifications, while the tab is hidden, once it's
  // allowed them (lib/notifications.ts asks on the first one).
  notify: async (notice) => {
    if (typeof Notification === 'undefined' || document.visibilityState === 'visible') return false;
    if (Notification.permission === 'default') await Notification.requestPermission();
    if (Notification.permission !== 'granted') return false;
    const n = new Notification(notice.title, { body: notice.body, tag: notice.id });
    n.onclick = () => {
      window.focus();
      n.close();
      for (const fn of noticeClickListeners) fn(notice.id);
    };
    return true;
  },
  onNotificationClick: (fn) => listen(noticeClickListeners, fn),
  // A browser tab has no dock icon to count on.
  badge: () => {},
  copyText: (text) => void navigator.clipboard?.writeText(text),
  readText: () => navigator.clipboard?.readText() ?? Promise.resolve(''),
  copyImage: (png) => void navigator.clipboard?.write([new ClipboardItem({ 'image/png': new Blob([png as BlobPart], { type: 'image/png' }) })]).catch(() => {}),
  // A browser downloads it, with no say in where.
  saveImage: (name, png) => {
    const url = URL.createObjectURL(new Blob([png as BlobPart], { type: 'image/png' }));
    const link = document.createElement('a');
    link.href = url;
    link.download = name;
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    return Promise.resolve(true);
  },
  // The phone web app can't reach a host keyring, so browser-cookie import
  // from an installed browser isn't offered there; this is never called.
  browserKeyringSecret: () => Promise.resolve(''),
  // Nor can it launch a browser on the host to read an app-bound profile.
  extractBrowserCookies: () => Promise.resolve({ error: 'failed' as const }),
};

// installWebBridge makes the bridge the app uses, and follows the chosen
// environment's events; a phone's once it's paired (followPhoneEvents).
export function installWebBridge(): void {
  (window as unknown as { agentbox: typeof webBridge }).agentbox = webBridge;
  if (!lan) followEvents();
}

// reconnectNow follows the event stream again at once, rather than at its
// next try (the phone's "Retry now").
export function reconnectNow(): void {
  reconnect.now();
}

export function followPhoneEvents(): void {
  followEvents();
}

export function currentWebTarget(): EnvironmentTarget {
  return target;
}
