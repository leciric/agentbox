// The only surface the renderer gets: the daemon's API, events and WebSocket
// streams, relayed by the main process, plus the command-line tool, a folder
// picker, links and the clipboard.
import { contextBridge, ipcRenderer, type IpcRendererEvent } from 'electron';
import type * as T from '../shared/api';
import type { AppUpdateProgress, AppUpdateResult, AppUpdateSupport } from '../shared/appupdate';
import type { ExtractResult } from '../main/browsercookies';
import type { TraySettings } from '../main/tray';
import type { Editor, openInEditor } from '../main/editors';
import type { TrayTarget } from '../main/traymodel';

export interface ApiResponse {
  status: number;
  body: string;
  contentType: string;
}

export interface ConnectionState {
  state: 'connecting' | 'connected' | 'disconnected';
  error?: string;
  starting?: { since: number; step: string }; // the daemon is being started (main/daemon.ts StartProgress)
  slow?: boolean; // the daemon is there but not answering in time (main/events.ts)
  resumed?: boolean; // connected again, with every event since (main/events.ts)
}

export type { StaleDaemon } from '../main/staledaemon';
import type { StaleDaemon } from '../main/staledaemon';

export interface HostSetupStatus {
  pkexec: string | null;
  user: string;
  running: boolean;
  resizing: boolean; // `agentbox vm resize` is running
  // On a Mac, `agentbox vm krunkit --remake` is running: the VM is gone for
  // a while, which isn't a VM to set up.
  remaking?: boolean;
  // On a Mac, AgentBox runs in a Linux VM, and "host setup" is `agentbox vm
  // init`: what `agentbox vm status --json` says about that VM. null elsewhere.
  vm: VMStatus | null;
  // On Windows, AgentBox runs in a WSL distro of its own, and "host setup" is
  // `agentbox wsl init`: what `agentbox wsl status --json` says about that
  // distro. null elsewhere.
  wsl: WSLStatus | null;
  // On Windows, what this launch of the app has done about the distro, which
  // decides whether setting it up starts by itself (startsWSLSetup).
  wslLaunch?: WSLLaunch;
  // On Linux, where AgentBox runs: in a VM of its own (`agentbox vm init`),
  // or, on a machine set up before that, on the machine itself until it moves
  // (`agentbox vm migrate`); and whether it can run the VM. null elsewhere;
  // missing from the web app.
  linux?: LinuxSetup | null;
  // On Linux in VM mode, AgentBox's Cloud Hypervisor VM as `agentbox vm
  // status --json` says: its size, and what it can be resized to, with and
  // without a restart, or state "missing" before vm init made it. null
  // elsewhere; missing from the web app.
  chv?: T.VMStatus | null;
}

// VMMigration is `agentbox vm migrate --status --json`: on a Linux machine
// that runs AgentBox itself, what there is to move into AgentBox's VM, and how
// far a move got. main/hostsetup.ts has the same.
export interface VMMigration {
  state: 'none' | 'available' | 'started' | 'verified' | 'removed';
  projects?: string[];
  agents?: string[];
  oldMachines?: string[]; // what removing the old machines removes, once the move is checked
  backup?: string; // the state.db from before the move
  found?: string[]; // what the check found in the VM
}

export interface LinuxSetup {
  mode: 'host' | 'vm';
  kvm: boolean; // /dev/kvm is there for this user, which the VM needs
  // Why it isn't (main/kvm.ts): "denied" and "module" are what grantKVM
  // fixes, "novirt" is the firmware's. Missing when kvm is true.
  kvmProblem?: 'denied' | 'module' | 'novirt';
  cores: number; // the machine's, the most CPUs the VM can have
  memory: number; // bytes, the machine's
  // The size `agentbox vm init` gives the VM unless it's told otherwise.
  defaultCpus: number;
  defaultMemoryCap: number; // bytes
}

export interface VMStatus {
  // "vz" when the VM is run by Apple's Virtualization framework through
  // AgentBox itself, without Lima (experimental); missing for Lima's.
  driver?: 'vz';
  lima: string; // the limactl in use, "" when Lima isn't installed
  problem?: string; // why there's no VM to use, and what to run
  name: string;
  exists: boolean;
  status?: string; // Running, Stopped, Broken
  cpus?: number;
  memory?: number; // bytes
  disk?: number; // bytes
  limits?: VMLimits; // what `agentbox vm resize` takes on this Mac
  vmType?: string; // vz, krunkit
  // Whether `agentbox vm init` would make the VM with krunkit, which gives
  // memory back to the Mac and has a GPU for agents: on Apple Silicon, before
  // there's a VM and for one made without krunkit. brew: Homebrew can install
  // what's missing.
  krunkit?: { available: boolean; missing?: 'krunkit' | 'driver'; brew?: boolean };
  swap?: T.VMSwap; // the swapfile an earlier release made (size only)
}

// VMPower is AgentBox's VM in VM mode (the daemon, Incus and every agent in
// one Cloud Hypervisor VM on Linux): its state and its memory, as the host's
// command-line tool reports them (main/vmpower.ts).
export interface VMPower {
  state: VMPowerState;
  memoryUsed: number; // bytes in use inside the VM
  memoryGranted: number; // bytes the VM holds of the host's memory right now
  memoryCap: number; // bytes the VM may grow to at most
  // memoryResident is what the VM holds of the host's memory, its page cache
  // included, and memoryHostCache what the host caches of its disks besides.
  memoryResident?: number;
  memoryHostCache?: number;
  cpus: number;
  error?: string; // why the VM can't be reached or controlled, if it can't
  // pausedForDisk: the supervisor paused it because the host's disk that holds
  // its disk images is nearly full; hostFree is what that disk has free.
  pausedForDisk?: boolean;
  hostFree?: number;
  // disk is its disk images as the host sees them: what they take on the
  // host's disk (allocated) against the size the VM was given (size).
  disk?: T.VMDisk;
  // driver is 'wsl' for AgentBox's WSL distro on Windows (internal/hostwsl):
  // memoryGranted and memoryCap are both what WSL lets it have, and it can't
  // be paused.
  driver?: 'wsl';
}

// TrayOpenTarget is where a tray menu entry points (main/traymodel.ts),
// a pull request aside, which the main process opens in the browser itself.
export type TrayOpenTarget = Exclude<TrayTarget, { kind: 'url' }>;
export type { TraySettings };
export type { Editor };
export type EditorOpened = Awaited<ReturnType<typeof openInEditor>>;

export type VMPowerState = 'off' | 'starting' | 'running' | 'pausing' | 'paused' | 'resuming' | 'stopping';
export type VMPowerAction = 'start' | 'pause' | 'resume' | 'stop';

export interface VMLimits {
  minCpus: number;
  maxCpus: number;
  minMemory: number; // bytes
  maxMemory: number; // bytes
  hostMemory?: number; // bytes, the Mac's own
}

// WSLSetup is what stands between this computer and AgentBox's distro, step
// by step (hostwsl.Setup): `agentbox wsl status --json`'s "setup", there
// while there's no distro to use.
export interface WSLSetup {
  // The first step that fails, in the order they're checked; "" for none.
  step: '' | 'windows-old' | 'wsl-missing' | 'wsl-old' | 'features-off' | 'firmware-off' | 'nested-off' | 'restart' | 'wsl2-unavailable';
  fixable?: boolean; // `agentbox wsl fix` (one administrator prompt) deals with it
  restart?: boolean; // a restart of Windows is pending for the fix
  resume?: boolean; // setup was started before Windows restarted: carry on
  // Why the distro is AgentBox's to make: there's none, or one half set up.
  // Missing while that isn't known (wsl.exe failed).
  distro?: 'missing' | 'unfinished';
  manual?: boolean; // the user asked for it not to start by itself (`agentbox wsl auto-setup off`)
  wslFeature?: 'enabled' | 'disabled' | 'pending';
  vmpFeature?: 'enabled' | 'disabled' | 'pending';
  firmware?: 'on' | 'off'; // virtualization in the BIOS/UEFI; missing when unknown
  vm?: string; // the hypervisor this Windows runs under, when it's a VM
  cpu?: 'intel' | 'amd';
  firmwareSettings?: boolean; // Windows can restart into the BIOS/UEFI settings
  build?: number;
  message?: string; // the step, said in English (the CLI's)
}

// WSLRun is the latest run of the distro's setup since the app opened, with
// what it printed so far (main/wslLaunch.ts).
export interface WSLRun {
  state: 'running' | 'failed' | 'done';
  since: number; // ms, when it started
  output: string;
}

export interface WSLLaunch {
  // Its setup was started since the app opened, by itself or by a click: it
  // never starts by itself twice, whatever became of it.
  attempted: boolean;
  // The distro was there, or its daemon answered, since the app opened: one
  // missing now was removed, on purpose, and doesn't come back by itself.
  seen: boolean;
  fixing: boolean; // `agentbox wsl fix` is running
}

export interface WSLStatus {
  wsl: string; // WSL's version, "" when there's no WSL that will do
  problem?: string; // why there's no distro to use, and what to do
  name: string;
  user: string;
  exists: boolean;
  state?: string; // Running, Stopped
  version?: number; // 1 or 2
  setup?: WSLSetup;
}

export interface CliStatus {
  linkPath: string;
  linked: boolean;
  path: string | null;
  version: string | null;
  onPath: boolean;
  bundled: boolean;
  binary: string | null;
}

// The environment the app talks to: this machine, one on a hub, or another
// computer of the AgentBox Connect account (by machineId, its name in
// environmentName), reached through this machine's daemon.
export interface EnvironmentTarget {
  kind: 'local' | 'hub' | 'connect';
  hub?: string;
  email?: string;
  environmentId?: string;
  environmentName?: string;
  machineId?: string;
}

export interface HubAccount {
  url: string;
  email: string;
}

export interface HubEnvironment {
  id: string;
  name: string;
  online: boolean;
  connectedAt?: string;
  lastSeenAt?: string;
  version?: string;
  hostname?: string;
  createdAt: string;
  // Where its devices reach it directly, when the hub gave it an address
  // (hubapi.HubEnvironment); an AgentBox server the hub runs itself has none.
  transport?: string;
  address?: string;
}

function listen<A extends unknown[]>(channel: string, fn: (...args: A) => void): () => void {
  const listener = (_event: IpcRendererEvent, ...args: unknown[]) => fn(...(args as A));
  ipcRenderer.on(channel, listener);
  return () => ipcRenderer.removeListener(channel, listener);
}

// Each overview's id, which no other load of this window has: what one asked
// for before it reloaded may still be on its way.
const page = crypto.randomUUID();
let overviews = 0;

// The app's windows (main/windows.ts). Each window is loaded with its id and
// the route it opens on in its address (?window=<id>&route=<View as JSON>).
const query = new URLSearchParams(location.search);
const windowId = query.get('window');
// This window's media URLs name it, so they come from its computer (main/media.ts).
const windowHost = windowId && /^\d+$/.test(windowId) ? `w${windowId}.` : '';

const windows = {
  // initialRoute is the page this window opens on: where it was when the app
  // last closed, or what was opened in a new window; null for Home.
  initialRoute: (): unknown => {
    try {
      return JSON.parse(query.get('route') ?? 'null');
    } catch {
      return null;
    }
  },
  // open opens a new window on this window's computer, on route or Home.
  open: (route?: unknown) => ipcRenderer.send('window:new', route),
  // setRoute tells the main process the page this window shows, to open on next launch.
  setRoute: (route: unknown) => ipcRenderer.send('window:route', route),
  // leadsAlerts is whether this window is the one, of those on its computer,
  // that sounds and shows OS notifications: the one last in front.
  leadsAlerts: (): Promise<boolean> => ipcRenderer.invoke('window:alerts'),
  onLeadsAlerts: (fn: (leads: boolean) => void) => listen('window:alerts', fn),
};
export type WindowsBridge = typeof windows;

const bridge = {
  // Holds the system awake (not the display) while on: agents are at work.
  keepAwake: (on: boolean): Promise<void> => ipcRenderer.invoke('keepawake:set', on),
  // The tray icon (main/tray.ts): whether closing the window keeps AgentBox
  // running there (null where there's no tray, the web app), and whether
  // this computer reviews finished agents, which its count leaves out when
  // not. onOpen gets where a tray menu entry points, including one clicked
  // before this window was made.
  tray: {
    settings: (): Promise<TraySettings | null> => ipcRenderer.invoke('tray:settings'),
    set: (next: Partial<TraySettings>): Promise<TraySettings> => ipcRenderer.invoke('tray:set', next),
    reviewing: (on: boolean) => ipcRenderer.send('tray:reviewing', on),
    onOpen: (fn: (target: TrayOpenTarget) => void) => {
      const off = listen('tray:open', fn);
      void ipcRenderer.invoke('tray:take').then((target: TrayOpenTarget | null) => target && fn(target));
      return off;
    },
  },
  request: (method: string, path: string, body?: unknown): Promise<ApiResponse> =>
    ipcRenderer.invoke('api:request', method, path, body),
  // overview asks for one (GET /v1/overview), and gives its lines as they come,
  // then how it ended. Undefined in a browser, whose pages ask for each project
  // on its own (web/bridge.ts).
  overview: ((path, onLines) => {
    const id = `${page} ${++overviews}`;
    return new Promise<ApiResponse>((resolve) => {
      const stop = listen('api:lines', (of: string, lines: string[], end?: ApiResponse) => {
        if (of !== id) return;
        if (lines.length > 0) onLines(lines);
        if (!end) return;
        stop();
        resolve(end);
      });
      ipcRenderer.send('api:lines', id, path);
    });
  }) as ((path: string, onLines: (lines: string[]) => void) => Promise<ApiResponse>) | undefined,
  connection: (): Promise<ConnectionState> => ipcRenderer.invoke('daemon:connection'),
  onConnection: (fn: (state: ConnectionState) => void) => listen('daemon:connection', fn),
  onEvent: (fn: (event: unknown) => void) => listen('daemon:event', fn),
  // The computer's power (main/hostpower.ts), for the presence lease
  // (lib/presence.ts): on battery, and its thermal state on a Mac.
  hostPower: (): Promise<T.HostPower> => ipcRenderer.invoke('power:get'),
  onHostPower: (fn: (power: T.HostPower) => void) => listen('power:change', fn),
  // A daemon of another version than this app, still running after an update
  // (main/daemon.ts StaleDaemon); null when it's the app's.
  staleDaemon: (): Promise<StaleDaemon | null> => ipcRenderer.invoke('daemon:stale'),
  onStaleDaemon: (fn: (stale: StaleDaemon | null) => void) => listen('daemon:stale', fn),
  restartStaleDaemon: (): Promise<void> => ipcRenderer.invoke('daemon:restartStale'),
  info: (): Promise<{ socket: string; version: string; electron: string; packaged: boolean; platform: string }> => ipcRenderer.invoke('app:info'),
  // WebSocket endpoints of the API: bytes go as binary messages, strings as text messages.
  stream: {
    open: (path: string): Promise<number> => ipcRenderer.invoke('stream:open', path),
    write: (id: number, data: Uint8Array | string) => ipcRenderer.send('stream:write', id, data),
    close: (id: number) => ipcRenderer.send('stream:close', id),
    onOpened: (fn: (id: number) => void) => listen('stream:opened', fn),
    onData: (fn: (id: number, data: Uint8Array) => void) => listen('stream:data', fn),
    onExited: (fn: (id: number, reason: string) => void) => listen('stream:exited', fn),
  },
  cli: {
    status: (): Promise<CliStatus> => ipcRenderer.invoke('cli:status'),
    install: (): Promise<CliStatus> => ipcRenderer.invoke('cli:install'),
  },
  // `agentbox host setup` as root, through the desktop's own password dialog;
  // on a Mac, `agentbox vm init`, which needs no password. run resolves when
  // the setup succeeded; its output arrives on onOutput as it is printed.
  hostSetup: {
    status: (): Promise<HostSetupStatus> => ipcRenderer.invoke('hostsetup:status'),
    // { vm: true } runs AgentBox in a VM instead, on a Linux machine (`agentbox
    // vm init`, no password), stopping the daemon it ran itself first; cpus
    // and memoryCap (like 12GiB) size it. On a Mac, { driver: 'vz' } makes the
    // experimental vz driver's VM instead of Lima's, and { krunkit: true }
    // installs krunkit with Homebrew first, so the VM is made with it.
    run: (options?: { vm?: boolean; cpus?: number; memoryCap?: string; driver?: 'vz'; krunkit?: boolean }): Promise<{ restarted: boolean }> =>
      ipcRenderer.invoke('hostsetup:run', options),
    // On Linux, /dev/kvm for this user, which AgentBox's VM needs: `agentbox
    // host kvm` through the password dialog, with no new login. Its output
    // arrives on onOutput too.
    grantKVM: (): Promise<void> => ipcRenderer.invoke('hostsetup:kvm'),
    // On Windows, WSL itself and what WSL 2 needs of Windows: `agentbox wsl
    // fix`, behind Windows' own administrator prompt. restart is Windows
    // having to restart to finish; manual is what's left being the user's,
    // in the BIOS/UEFI or a VM's host (status' setup says which).
    fixWSL: (): Promise<{ restart: boolean; manual: boolean }> => ipcRenderer.invoke('hostsetup:wsl-fix'),
    // Windows restarted to finish setting up (`agentbox wsl restart`), into
    // the BIOS/UEFI settings with firmware. Setup carries on after it.
    restartWindows: (firmware: boolean): Promise<void> => ipcRenderer.invoke('hostsetup:wsl-restart', firmware),
    // On Windows, starts the distro's setup by itself: true when it did, once
    // per launch of the app, and never for a window that shows another
    // computer's AgentBox.
    startAuto: (): Promise<boolean> => ipcRenderer.invoke('hostsetup:auto-start'),
    // The latest run of that setup, whoever started it: null for none, or for
    // a window that shows another computer's. followRun settles as it does,
    // and starts nothing. A window reloaded meanwhile picks it up with them.
    lastRun: (): Promise<WSLRun | null> => ipcRenderer.invoke('hostsetup:last-run'),
    followRun: (): Promise<void> => ipcRenderer.invoke('hostsetup:follow-run'),
    onOutput: (fn: (text: string) => void) => listen('hostsetup:output', fn),
  },
  // On Linux, `agentbox vm migrate`: this machine's own AgentBox moved into
  // AgentBox's VM, and afterwards its old machines removed from its Incus.
  // status is null where there's nothing to say; run resolves when it's done,
  // and its output arrives on onOutput as it is printed.
  vmMigrate: {
    status: (): Promise<VMMigration | null> => ipcRenderer.invoke('vmmigrate:status'),
    run: (): Promise<void> => ipcRenderer.invoke('vmmigrate:run', false),
    removeOld: (): Promise<void> => ipcRenderer.invoke('vmmigrate:run', true),
    onOutput: (fn: (text: string) => void) => listen('vmmigrate:output', fn),
  },
  // `agentbox vm resize`: new CPUs and memory (like 12GiB) for AgentBox's VM.
  // On a Mac that restarts it and stops every agent; on Linux memory is the
  // memory cap, and the VM changes while it runs when it can (chv.live), or
  // restarts with restart; disk (like 200GiB), on Linux, grows its disk. resize
  // resolves when the VM has its new size; its output arrives on onOutput as
  // it is printed.
  vm: {
    resize: (cpus: number, memory: string, restart?: boolean, disk?: string): Promise<void> =>
      ipcRenderer.invoke('vm:resize', cpus, memory, restart, disk),
    // `agentbox vm swap off`: takes away the swapfile an earlier release made
    // in the running VM. Every agent keeps running; its output arrives on
    // onSwapOutput, apart from a resize's.
    swapOff: (): Promise<void> => ipcRenderer.invoke('vm:swap-off'),
    onSwapOutput: (fn: (text: string) => void) => listen('vm:swap-output', fn),
    onOutput: (fn: (text: string) => void) => listen('vm:output', fn),
    // In VM mode, the VM's power and memory; null when AgentBox isn't in VM
    // mode. act resolves once the VM is in its new state, and after start or
    // resume, once the daemon inside answers.
    power: (): Promise<VMPower | null> => ipcRenderer.invoke('vm:power'),
    act: (action: VMPowerAction): Promise<VMPower> => ipcRenderer.invoke('vm:act', action),
    // What the worktrees and media in the host's home take on its disk,
    // outside the VM's disk images; null when AgentBox isn't in VM mode. It
    // walks both, so it's asked for on demand rather than polled.
    disk: (): Promise<T.VMHomeDisk | null> => ipcRenderer.invoke('vm:disk'),
    // On a Mac whose VM wasn't made with krunkit, `agentbox vm krunkit
    // --remake --yes`: krunkit installed with Homebrew, then the VM deleted,
    // agents' machines and all, and made again with it. Its output arrives on
    // onKrunkitOutput.
    remakeWithKrunkit: (): Promise<void> => ipcRenderer.invoke('vm:krunkit'),
    onKrunkitOutput: (fn: (text: string) => void) => listen('vm:krunkit-output', fn),
  },
  // What a connector's command would run on this computer, as the computer has
  // it, and the user's approval of exactly that (main/hostconnectors.ts).
  hostConnector: {
    show: (id: string): Promise<T.HostConnector> => ipcRenderer.invoke('connector:host', id),
    approve: (id: string, shown: T.ApproveHostConnectorRequest): Promise<T.HostConnector> => ipcRenderer.invoke('connector:approve', id, shown),
  },
  // Hubs this app is connected to, their environments and devices.
  hubs: {
    list: (): Promise<HubAccount[]> => ipcRenderer.invoke('hubs:list'),
    // A password, for accounts made on a hub before pairing: the hub's web
    // app signs in with it (web/SignIn.tsx).
    login: (url: string, email: string, password: string): Promise<HubAccount> => ipcRenderer.invoke('hubs:login', url, email, password),
    logout: (url: string): Promise<void> => ipcRenderer.invoke('hubs:logout', url),
    environments: (url: string): Promise<HubEnvironment[]> => ipcRenderer.invoke('hubs:environments', url),
    // A pairing another device or an environment asked for, to approve it.
    pairing: (url: string, code: string): Promise<T.HubPairingInfo> => ipcRenderer.invoke('hubs:pairing', url, code),
    decide: (url: string, code: string, approve: boolean): Promise<T.HubPairingInfo> => ipcRenderer.invoke('hubs:decide', url, code, approve),
    devices: (url: string): Promise<T.HubDevice[]> => ipcRenderer.invoke('hubs:devices', url),
    revokeDevice: (url: string, id: string): Promise<void> => ipcRenderer.invoke('hubs:revokeDevice', url, id),
  },
  // The OS this window runs on (process.platform), for keys that differ per OS.
  platform: process.platform as string,
  // Back or forward asked of this window by a gesture only main sees (main/navcommand.ts).
  nav: {
    onGo: (fn: (direction: 'back' | 'forward') => void) => listen('nav:go', fn),
  },
  target: {
    get: (): Promise<EnvironmentTarget> => ipcRenderer.invoke('target:get'),
    set: (target: EnvironmentTarget): Promise<EnvironmentTarget> => ipcRenderer.invoke('target:set', target),
    onChange: (fn: (target: EnvironmentTarget) => void) => listen('target:changed', fn),
  },
  // mediaUrl is where the renderer loads a media item's file from; main/media.ts
  // serves it, from this window's computer.
  mediaUrl: (id: string, path?: string): string =>
    `agentbox-media://${windowHost}media/${encodeURIComponent(id)}${path ? '/' + path.split('/').map(encodeURIComponent).join('/') : ''}`,
  // mediaThumbUrl is a screenshot's or recording's thumbnail, for a gallery's card.
  mediaThumbUrl: (id: string): string => `agentbox-media://${windowHost}thumb/${encodeURIComponent(id)}`,
  // Updating the app in place (main/updater.ts): whether this install can,
  // and the update itself, which restarts the app when it succeeds.
  appUpdate: {
    support: (): Promise<AppUpdateSupport> => ipcRenderer.invoke('appUpdate:support'),
    start: (): Promise<AppUpdateResult> => ipcRenderer.invoke('appUpdate:start'),
    onProgress: (fn: (progress: AppUpdateProgress) => void) => listen('appUpdate:progress', fn),
  },
  // chatImageUrl is where the renderer loads a picture sent in a chat, given
  // its daemon path (.../chat/images/<id>), or frames a Hatch page
  // (.../artifacts/<id>/page); main/media.ts serves it too.
  chatImageUrl: (path: string): string => `agentbox-media://${windowHost}api${path}`,
  // pageThumb is a Hatch page's thumbnail as a data: URL, drawn offscreen from
  // its daemon path and kept by key (<id>@<version>), or null when its HTML
  // can't be had (main/pagethumbs.ts).
  pageThumb: (path: string, key: string): Promise<string | null> => ipcRenderer.invoke('pageThumb:get', path, key),
  // renderUrl is where to frame a page a chat rendered from (main/renders.ts),
  // served with a policy of its own, with or without network.
  renderUrl: (html: string, network: boolean): Promise<string | null> => ipcRenderer.invoke('render:register', html, network),
  // Problem reports: the app's own sections of one (main/applog.ts), a
  // window's uncaught error to keep with them, the main process's uncaught
  // errors as they happen, and the folder the app's logs are in.
  report: {
    sections: (): Promise<T.ReportSection[]> => ipcRenderer.invoke('report:sections'),
    windowError: (err: { name: string; message: string; stack?: string }) => ipcRenderer.send('report:windowError', err),
    onAppError: (fn: (err: { at: string; where: 'main' | 'window'; name: string; message: string; stack?: string }) => void) => listen('app:error', fn),
    // onMainLag is told each time the main process's event loop stalled
    // (main/looplag.ts).
    onMainLag: (fn: (lag: { at: string; maxMs: number; p99Ms: number; windowMs: number }) => void) => listen('app:mainLag', fn),
    openLogs: (): Promise<string> => ipcRenderer.invoke('report:openLogs'),
    // send sends an automatic error report through the main process, which
    // keeps it for later when the daemon can't be reached (main/reportqueue.ts).
    send: (req: T.ReportRequest): Promise<'sent' | 'refused' | 'unreachable' | 'capped'> => ipcRenderer.invoke('report:send', req),
  },
  pickDirectory: (): Promise<string | null> => ipcRenderer.invoke('dialog:directory'),
  // pickFile and pickSaveFile choose a file to open, or where to write one
  // (Settings → Export / Import), as the daemon names it; null when cancelled.
  pickFile: (title: string): Promise<string | null> => ipcRenderer.invoke('dialog:file', title),
  pickSaveFile: (title: string, name: string): Promise<string | null> => ipcRenderer.invoke('dialog:saveFile', title, name),
  openPath: (path: string): Promise<string> => ipcRenderer.invoke('shell:openPath', path),
  // openChatFile opens a file sent in a chat, given its daemon path
  // (.../chat/files/<id>), with the system's default app: main/chatfiles.ts
  // copies it out of the daemon first. It answers an error, or ''.
  openChatFile: (path: string, name: string): Promise<string> => ipcRenderer.invoke('chatFile:open', path, name),
  // saveShare saves an agent's run as one page (.../share), where the user
  // picks: main/share.ts. It answers where, or '' when they didn't pick.
  // showShare shows a page saved there in the file manager.
  saveShare: (path: string, name: string): Promise<string> => ipcRenderer.invoke('share:save', path, name),
  showShare: (file: string): Promise<void> => ipcRenderer.invoke('share:show', file),
  showItem: (path: string): Promise<void> => ipcRenderer.invoke('shell:showItem', path),
  // The code editors on this computer (main/editors.ts), and opening an
  // agent's worktree (its path in the agent's machine, whose Incus instance
  // is instance) in one over SSH, by its ID, or the first found when it's gone.
  editors: {
    list: (): Promise<Editor[]> => ipcRenderer.invoke('editors:list'),
    open: (id: string, instance: string, worktree: string): Promise<EditorOpened> => ipcRenderer.invoke('editors:open', id, instance, worktree),
  },
  openExternal: (url: string): Promise<void> => ipcRenderer.invoke('shell:openExternal', url),
  // An OS notification, shown only while the window isn't in front (main/notify.ts);
  // onNotificationClick gets its ID when it's clicked.
  notify: (notice: { id: string; title: string; body: string }): Promise<boolean> => ipcRenderer.invoke('notify:show', notice),
  onNotificationClick: (fn: (id: string) => void) => listen('notify:click', fn),
  // The count on the dock or launcher icon: what waits on you (main/notify.ts).
  badge: (count: number) => ipcRenderer.send('notify:badge', count),
  // The passphrase a Chromium browser seals its cookies with, read from the
  // host's keyring (main/browserkeys.ts) for a browser-cookie import, since
  // the daemon in the VM can't reach the keyring. '' when there's none to
  // fetch. The value is passed straight to the import and never kept.
  browserKeyringSecret: (keyring: string): Promise<string> => ipcRenderer.invoke('browserkeys:get', keyring),
  // Reads a Windows browser's cookies on the host by launching the browser
  // itself (main/browsercookies.ts), for a Chrome/Edge/Brave profile the
  // daemon in the VM can't open (app-bound encryption). Returns the decrypted
  // cookies, or an error code; the cookies go straight to the import.
  extractBrowserCookies: (browser: string, profileDir: string): Promise<ExtractResult> =>
    ipcRenderer.invoke('browsercookies:extract', browser, profileDir),
  copyText: (text: string) => ipcRenderer.send('clipboard:write', text),
  // setLanguage tells the main process the app's language, for its dialogs.
  setLanguage: (tag: string) => ipcRenderer.send('app:language', tag),
  readText: (): Promise<string> => ipcRenderer.invoke('clipboard:read'),
  windows,
  // copyImage puts a PNG on the clipboard; saveImage asks where to save one,
  // named name, and answers whether it was saved.
  copyImage: (png: Uint8Array) => ipcRenderer.send('clipboard:writeImage', png),
  saveImage: (name: string, png: Uint8Array): Promise<boolean> => ipcRenderer.invoke('image:save', name, png),
};

contextBridge.exposeInMainWorld('agentbox', bridge);

// The web app has one page, no windows: it leaves windows out.
export type Bridge = Omit<typeof bridge, 'windows'> & { windows?: WindowsBridge };
