// Follows one environment's event stream (server-sent events). When the
// stream drops, it reconnects with backoff, starting this machine's daemon again
// if needed. Every window on that environment shares the one stream (windows.ts).
import type http from 'node:http';
import { isLocal, requestOptions, throughLocalDaemon, type Target } from './connection';
import { daemonAnswers, DaemonSlowError, ensureDaemon, onStartProgress, type StartProgress } from './daemon';
import { noteDistroSeen } from './hostsetup';
import { onWindows } from './relay';
import { parseEvents } from './sse';
import { waitUntil } from './waituntil';
import { t } from '../shared/i18n/index.ts';

export interface ConnectionState {
  state: 'connecting' | 'connected' | 'disconnected';
  error?: string;
  // The daemon is being started: shown instead of the last error until the
  // start answers or fails.
  starting?: StartProgress;
  // The daemon the app had is there but not answering in time (a VM short
  // of memory): still connecting, and not to be shown as starting.
  slow?: boolean;
  // Connected again with every event since it broke: nothing was missed. It is
  // told once, as it happens, and isn't in the state kept: a window that comes
  // later saw none of them.
  resumed?: boolean;
}

export class EventStream {
  state: ConnectionState = { state: 'connecting' };
  private req?: http.ClientRequest;
  private stopped = false;
  // Each connection has a generation, so a stream that was replaced can't retry.
  private generation = 0;
  // The last event seen, to go on from. A daemon that can't, or doesn't know
  // of it, says nothing, and everything is read again.
  private last?: string;

  constructor(
    private readonly target: Target,
    private readonly onEvent: (event: unknown) => void,
    private readonly onState: (state: ConnectionState) => void,
  ) {}

  start(): void {
    this.stopped = false;
    void this.connect(0);
  }

  stop(): void {
    this.stopped = true;
    this.generation++;
    this.req?.destroy();
  }

  private setState(state: ConnectionState): void {
    this.state = state;
    this.onState(state);
  }

  private async connect(failures: number): Promise<void> {
    if (this.stopped) return;
    const generation = ++this.generation;
    let done = false;
    let refused = false;
    const retry = (err: Error) => {
      if (done || this.stopped || generation !== this.generation) return;
      done = true;
      this.req?.destroy();
      this.setState(err instanceof DaemonSlowError ? { state: 'connecting', slow: true, error: err.message } : { state: 'disconnected', error: err.message });
      const over = () => this.stopped || generation !== this.generation;
      // Only for this machine's own daemon, when it couldn't be reached: one
      // that answers and refuses, or whose Connect computer is away, answers
      // the look too. On Windows each would go through wsl.exe.
      const up = !refused && isLocal(this.target) && !onWindows ? daemonAnswers : () => Promise.resolve(false);
      void waitUntil(Math.min(500 * 2 ** failures, 5000), up, over).then(() => {
        if (!over()) void this.connect(failures + 1);
      });
    };

    // Only a first attempt is news. Once one has failed, the next ones stay
    // "disconnected", with the last error, until one gets through: flipping to
    // "connecting" and back on every retry blinked everything that shows the
    // connection, and on Windows before the WSL distro is set up, where each
    // retry fails after a round trip through wsl.exe, that was the setup card.
    // A slow daemon stays slow until it answers, for the same reason.
    if (this.state.state !== 'disconnected' && !this.state.slow) this.setState({ state: 'connecting' });
    const off = onStartProgress((starting) => {
      if (generation !== this.generation || this.state.state === 'connected') return;
      const { starting: _, ...rest } = this.state;
      this.setState(starting ? { ...rest, starting } : rest);
    });
    try {
      if (throughLocalDaemon(this.target)) await ensureDaemon();
    } catch (err) {
      return retry(err as Error);
    } finally {
      off();
    }
    if (generation !== this.generation) return;
    const { module, options } = requestOptions('/v1/events?resume=1', this.target);
    const req = module.request({ ...options, headers: { ...(options.headers as Record<string, string>), Accept: 'text/event-stream', ...(this.last ? { 'Last-Event-ID': this.last } : {}) } }, (res) => {
      if (res.statusCode !== 200) {
        refused = true;
        let body = '';
        res.setEncoding('utf8');
        res.on('data', (chunk: string) => (body += chunk));
        res.on('end', () => {
          let reason = t('web.main.eventStreamHTTP', { status: res.statusCode ?? 0 });
          try {
            reason = JSON.parse(body).error ?? reason;
          } catch {
            // not JSON
          }
          retry(new Error(reason));
        });
        return;
      }
      failures = 0;
      const resumed = this.last !== undefined && res.headers['agentbox-events-resumed'] === '1';
      if (!resumed) this.last = undefined;
      if (isLocal(this.target)) noteDistroSeen();
      this.state = { state: 'connected' };
      this.onState(resumed ? { state: 'connected', resumed } : this.state);
      let buf = '';
      res.setEncoding('utf8');
      res.on('data', (chunk: string) => {
        if (generation !== this.generation) return;
        const { events, rest } = parseEvents(buf + chunk);
        buf = rest;
        for (const { data, id } of events) {
          try {
            if (data !== undefined) this.onEvent(JSON.parse(data));
          } catch {
            // not an event we understand
          }
          if (id) this.last = id;
        }
      });
      res.on('end', () => retry(new Error(t('web.main.eventStreamClosed'))));
      res.on('error', retry);
    });
    req.on('error', retry);
    req.end();
    this.req = req;
  }
}
