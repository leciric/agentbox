// Talks to the AgentBox daemon over its unix socket, and starts the daemon
// through the CLI when it isn't running.
import { execFile } from 'node:child_process';
import { readFileSync } from 'node:fs';
import type http from 'node:http';
import { agentboxBin, daemonVersion } from './cli';
import { currentTarget, isLocal, requestOptions, throughLocalDaemon, type Target } from './connection';
import { canUseIncus, noteDistroSeen, vmInitDone } from './hostsetup';
import { socketPath } from './paths';
import { lineReader } from './lines';
import { agent, laneFor } from './pool';
import { resendAfter } from './staleSocket';
import { DaemonTimeoutError, idleTimeout, timedOut } from './requesttimeout';
import { progressStep, startFailure } from './startfailure';
import { t } from '../shared/i18n/index.ts';
import { NotListeningError, onWindows, relayRefused, startRelay } from './relay';
import { linuxVM, vmState } from './vmmode';
import { notListening, probeOf, startDecision, type Probe } from './daemonprobe';

export { notListening };
import { wslStoppedByUser } from './vmpower';
import { isOutdated, type StaleDaemon, StaleTracker } from './staledaemon';

export { socketPath };

// The daemon this app starts, checks and stops is always this machine's,
// whichever environment the window in front manages.
const local: Target = { kind: 'local' };

export interface ApiResponse {
  status: number;
  body: string;
  contentType: string;
}

// request sends an API request to an environment: this machine's daemon, or
// one on a hub; the current one (the window in front's) when none is given.
// A read of this machine's daemon takes its turn (pool.ts).
export async function request(method: string, path: string, body?: unknown, target: Target = currentTarget()): Promise<ApiResponse> {
  const lane = throughLocalDaemon(target) ? laneFor(method, path) : undefined;
  if (!lane) return send(method, path, body, target);
  const leave = await lane.enter();
  try {
    return await send(method, path, body, target, agent);
  } finally {
    // Once the connection is back with the agent, for the next to use.
    setImmediate(leave);
  }
}

// requestLines sends a GET whose answer comes a line at a time (GET
// /v1/overview), and hands its lines on as they come. The answer it resolves
// to has none of them; an error's has its body, as any other's. It takes no
// lane (pool.ts): it stands for a hundred reads, and the daemon spreads them.
export function requestLines(path: string, target: Target, onLines: (lines: string[]) => void): Promise<ApiResponse> {
  return send('GET', path, undefined, target, throughLocalDaemon(target) ? agent : undefined, 1, onLines);
}

// answeredAt is when a daemon last answered anything.
let answeredAt = 0;

function send(method: string, path: string, body: unknown, target: Target, agent?: http.Agent, tries = 1, onLines?: (lines: string[]) => void): Promise<ApiResponse> {
  const payload = body === undefined ? undefined : JSON.stringify(body);
  const { module, options } = requestOptions(path, target);
  const headers: Record<string, string | number> = {
    ...(options.headers as Record<string, string>),
    ...(payload === undefined ? {} : { 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(payload) }),
  };
  return new Promise((resolve, reject) => {
    const req = module.request({ ...options, method, headers, agent }, (res) => {
      const chunks: Buffer[] = [];
      res.on('data', onLines && res.statusCode === 200 ? lineReader(onLines) : (chunk: Buffer) => chunks.push(chunk));
      res.on('error', reject);
      res.on('end', () => {
        // On Windows the relay answers for a daemon it couldn't reach.
        if (onWindows && throughLocalDaemon(target) && relayRefused(res.statusCode ?? 0, res.headers)) {
          let reason = "the AgentBox daemon isn't running";
          try {
            reason = JSON.parse(Buffer.concat(chunks).toString('utf8')).error ?? reason;
          } catch {
            // not JSON
          }
          return reject(new NotListeningError(reason));
        }
        answeredAt = Date.now();
        resolve({
          status: res.statusCode ?? 0,
          body: Buffer.concat(chunks).toString('utf8'),
          contentType: res.headers['content-type'] ?? '',
        });
      });
    });
    // Never left waiting for good (requesttimeout.ts).
    const idle = idleTimeout(method);
    req.setTimeout(idle, () => req.destroy(new DaemonTimeoutError(method, path, idle)));
    req.on('error', (err) => {
      const wait = resendAfter(method, err, req.reusedSocket, tries, Date.now() - answeredAt < 5_000);
      if (wait === undefined) reject(err);
      else setTimeout(() => resolve(send(method, path, body, target, agent, tries + 1, onLines)), wait);
    });
    req.end(payload);
  });
}

// unreachable is the answer to a request that never reached a daemon: the
// error's message, as the daemon's own refusals give theirs.
export function unreachable(err: unknown): ApiResponse {
  if (err instanceof DaemonTimeoutError) return timedOut(err);
  const error = err instanceof Error ? err.message : String(err);
  return { status: 503, body: JSON.stringify({ error, code: 'daemon_unreachable' }), contentType: 'application/json' };
}

// reached is set once the app has talked to a daemon: from then on, in
// Linux VM mode, a VM that went off stays off until the user starts it.
let reached = false;

async function probe(): Promise<Probe> {
  let found: Probe;
  try {
    found = probeOf(await request('GET', '/v1/version', undefined, local));
  } catch (err) {
    found = probeOf(undefined, err);
  }
  reached ||= found === 'up';
  if (reached) noteDistroSeen();
  return found;
}

// daemonAnswers is whether this machine's daemon answers now.
export async function daemonAnswers(): Promise<boolean> {
  return (await probe()) === 'up';
}

// DaemonSlowError is a start that found the daemon the app had reached
// there but not answering: nothing to start, so the app says it's slow and
// tries again rather than saying it's starting AgentBox.
export class DaemonSlowError extends Error {
  readonly slow = true;
  constructor() {
    super(t('web.main.daemonSlow'));
    this.name = 'DaemonSlowError';
  }
}

let starting: Promise<void> | undefined;
let quitting = false;

// StartProgress is a `daemon start` under way: when it began, and the last
// thing it said it's doing (its stderr), for the app to show while it waits.
// A first start after an update can take minutes on Windows: booting the WSL
// distro, installing the new Linux agentbox in it and migrating the database
// (#433).
export interface StartProgress {
  since: number; // ms since the epoch
  step: string;
}

let progress: StartProgress | null = null;
const progressListeners = new Set<(p: StartProgress | null) => void>();

// onStartProgress calls fn with the start under way, now and whenever it
// changes, and with null once it's over. It answers how to stop.
export function onStartProgress(fn: (p: StartProgress | null) => void): () => void {
  progressListeners.add(fn);
  fn(progress);
  return () => progressListeners.delete(fn);
}

function setProgress(p: StartProgress | null): void {
  progress = p;
  for (const fn of progressListeners) fn(p);
}


// ensureDaemon starts the daemon unless one already answers. AGENTBOX_BIN picks
// the agentbox binary; AGENTBOX_NO_AUTOSTART turns this off.
export function ensureDaemon(): Promise<void> {
  // An environment on a hub runs its own daemon; there's nothing to start
  // here. A Connect computer is reached through this machine's daemon.
  if (!throughLocalDaemon()) return Promise.resolve();
  // Starting it now would boot a VM the app is about to stop.
  if (quitting) return Promise.reject(new Error(t('web.main.quitting')));
  starting ??= start().finally(() => {
    starting = undefined;
  });
  return starting;
}

// stopStartingDaemon is for when the app quits: it starts no daemon from then
// on, and settles once a start already under way has finished.
export async function stopStartingDaemon(): Promise<void> {
  quitting = true;
  await starting?.catch(() => {});
}

export type { StaleDaemon };

const staleListeners = new Set<(s: StaleDaemon | null) => void>();
let tracker: StaleTracker | undefined;
let trackerFor: string | undefined;

// stale tracks a daemon of another version than the one this packaged app
// starts (staledaemon.ts): its own, or the native app's newer tool, when
// that's the managed copy (cli.ts's daemonVersion). An app from a checkout
// has no version of its own.
function stale(): StaleTracker | undefined {
  const version = daemonVersion();
  if (version === undefined) return undefined;
  if (tracker && trackerFor !== version) {
    tracker.clear();
    tracker = undefined;
  }
  trackerFor = version;
  tracker ??= new StaleTracker(
    version,
    {
      version: async () => (JSON.parse((await request('GET', '/v1/version', undefined, local)).body) as { version?: string }).version,
      runningJobs,
      restart: async () => void (await restart(true)),
      publish: (s) => staleListeners.forEach((fn) => fn(s)),
      later: (fn, ms) => {
        const timer = setTimeout(fn, ms);
        return () => clearTimeout(timer);
      },
    },
    () => void restartIfStale().catch(() => {}),
  );
  return tracker;
}

export function staleDaemon(): StaleDaemon | null {
  return tracker?.current ?? null;
}

// onStaleDaemon calls fn whenever the stale daemon changes, null once the
// daemon is the app's version. It answers how to stop.
export function onStaleDaemon(fn: (s: StaleDaemon | null) => void): () => void {
  staleListeners.add(fn);
  return () => staleListeners.delete(fn);
}

// restartStaleDaemon restarts a stale daemon now, cutting its jobs short.
export async function restartStaleDaemon(): Promise<void> {
  if (isLocal()) await stale()?.restartNow();
}

// restartIfStale restarts a running daemon when this app would start a
// different one: a daemon that started before you joined incus-admin or kvm
// (a process keeps the groups it started with, and host setup adds them), one
// that started when this machine had no Incus to reach, or one of another
// version, after the app was updated. A daemon running jobs is left alone;
// one of another version is shown as stale and looked at again until they're
// done (staledaemon.ts). It runs as the app starts and whenever it reconnects
// to its daemon, one check at a time.
export function restartIfStale(): Promise<void> {
  checking ??= checkStale().finally(() => {
    checking = undefined;
  });
  return checking;
}

let checking: Promise<void> | undefined;

async function checkStale(): Promise<void> {
  if (!isLocal()) return tracker?.clear();
  let info: { version?: string; groups?: number[]; incus?: boolean };
  try {
    info = JSON.parse((await request('GET', '/v1/version', undefined, local)).body);
  } catch {
    return; // not running: the first request starts the current one
  }
  const mine = new Set(process.getgroups?.() ?? []);
  // In Linux VM mode the daemon's groups and Incus are the VM's, not this
  // machine's: nothing here says whether it's stale.
  const vm = linuxVM();
  const missing = info.groups && !vm ? neededGroups().filter((g) => mine.has(g.gid) && !info.groups!.includes(g.gid)) : [];
  // Host setup's ACL on the Incus socket reaches processes already running, so
  // a daemon that still says no found nothing when it started, and a restart
  // is what it takes. A daemon too old to report this is left alone.
  const blind = info.incus === false && !vm && canUseIncus();
  const tracking = stale();
  if (tracking && isOutdated(info.version, trackerFor)) return tracking.handle(info.version!);
  tracking?.clear();
  if (missing.length === 0 && !blind) return;
  await restart();
}

// restartDaemon restarts the daemon whatever it reports, for after host setup:
// the setup it ran is exactly what a daemon started earlier can't see. It
// answers false when the daemon is busy with jobs, which are left alone.
export async function restartDaemon(): Promise<boolean> {
  if (!isLocal()) return false;
  if (!(await daemonAnswers())) {
    await ensureDaemon();
    return true;
  }
  return restart();
}

// stopHostDaemon stops this Linux machine's own daemon, for `agentbox vm init`
// to switch the machine to a VM: the VM's daemon answers on the same socket,
// and vm init won't switch while this one does. A daemon running jobs is left
// alone, and the switch waits.
export async function stopHostDaemon(onOutput: (text: string) => void): Promise<void> {
  if (!(await daemonAnswers())) return;
  const jobs = JSON.parse((await request('GET', '/v1/jobs', undefined, local)).body) as { status: string }[];
  if (jobs.some((job) => job.status === 'running')) {
    throw new Error(t('web.main.daemonRunningJobs'));
  }
  onOutput("$ agentbox daemon stop    # this machine's own daemon, for the VM's\n");
  await request('POST', '/v1/shutdown', undefined, local);
  for (let i = 0; i < 300 && (await daemonAnswers()); i++) await new Promise((resolve) => setTimeout(resolve, 100));
  if (await daemonAnswers()) throw new Error(t('web.main.daemonDidntStop'));
}

async function runningJobs(): Promise<number> {
  const jobs = JSON.parse((await request('GET', '/v1/jobs', undefined, local)).body) as { status: string }[];
  return jobs.filter((job) => job.status === 'running').length;
}

// restart stops the running daemon and starts this app's own, unless it has
// jobs going and isn't forced to.
async function restart(force = false): Promise<boolean> {
  if (!force && (await runningJobs()) > 0) return false;
  await request('POST', '/v1/shutdown', undefined, local);
  for (let i = 0; i < 300 && (await daemonAnswers()); i++) await new Promise((resolve) => setTimeout(resolve, 100));
  await ensureDaemon();
  return true;
}

function neededGroups(): { name: string; gid: number }[] {
  try {
    return readFileSync('/etc/group', 'utf8')
      .split('\n')
      .map((line) => line.split(':'))
      .filter((fields) => ['incus-admin', 'incus', 'kvm'].includes(fields[0]))
      .map((fields) => ({ name: fields[0], gid: Number(fields[2]) }));
  } catch {
    return [];
  }
}

// start runs `agentbox daemon start`, which starts the daemon in its own session
// without this process's file descriptors. A daemon started straight from here
// would inherit Chromium's pipes and keep the app from exiting.
//
// On a Mac, and on Linux in VM mode (vmmode.ts), that command is the front end
// of AgentBox's Linux VM: it boots the VM when it's stopped and brings the
// VM's agentbox up to date first, which takes longer than starting a daemon
// does. On Linux, a VM the user stopped or paused once the app had reached
// its daemon is left so: the error says why there's no daemon.
async function start(): Promise<void> {
  // `agentbox vm init` from the Setup page stopped this machine's own daemon
  // to switch it to a VM, or makes a Mac's VM, as the remake with krunkit
  // does: the daemon to start is the new VM's, when it's done.
  await vmInitDone();
  const bin = agentboxBin();
  if (onWindows) await startRelay(bin);
  const decision = startDecision(await probe(), reached);
  if (decision === 'done') return;
  if (decision === 'slow') throw new DaemonSlowError();
  if (process.env.AGENTBOX_NO_AUTOSTART) {
    throw new Error(t('web.main.daemonNotRunning', { socket: socketPath }));
  }
  // Free resources stopped AgentBox's WSL distro: only the user starts it
  // again, from the top bar, or the app's next launch does.
  if (wslStoppedByUser()) throw new Error(t('web.main.wslStopped'));
  const vm = linuxVM();
  if (vm) {
    const state = await vmState();
    if (state === 'paused') throw new Error(t('web.main.vmPaused'));
    // Once the app has had a daemon, only the user brings the VM back: a VM
    // on its way down (Free resources, `agentbox vm stop`) is stopping, not
    // off, and `daemon start` would boot it again the moment it's off.
    if (reached && state !== 'running' && state !== 'starting') {
      throw new Error(t('web.main.vmNotRunning', { state }));
    }
  }
  // On Windows, agentbox.exe starts the daemon in AgentBox's WSL distro, which
  // may have to boot first, systemd and Incus with it.
  setProgress({ since: Date.now(), step: '' });
  try {
    await runStart(bin);
  } finally {
    setProgress(null);
  }
}

function runStart(bin: string): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    // A first start after an update takes minutes on Windows, and
    // agentbox.exe gives up by itself, saying why, on a WSL that's stuck
    // (hostwsl's listTimeout and execTimeout) or a daemon that doesn't
    // answer (daemonStartWait): this only catches what's left. Elsewhere
    // `daemon start` gives up ten seconds after the daemon last said what it's
    // busy with, and copying a large database before an update takes minutes
    // on a slow disk.
    const timeout = 15 * 60_000;
    const child = execFile(bin, ['daemon', 'start'], { timeout, windowsHide: true }, (err, stdout, stderr) => {
      if (!err) return resolve();
      reject(new Error(startFailure(err, stdout, stderr, bin, timeout)));
    });
    let said = '';
    child.stderr?.on('data', (chunk: Buffer | string) => {
      said = (said + chunk.toString()).slice(-4_000);
      const step = progressStep(said);
      if (step && progress && step !== progress.step) setProgress({ ...progress, step });
    });
  });
}
