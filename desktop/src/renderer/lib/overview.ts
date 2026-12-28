// What the app asks each project for as it starts, and again when it reads
// everything: its chat, its sessions, its questions, its icon and its fleet. The views ask
// for each on their own, as ever (lib/api.ts), and those asked for together go
// as one request (GET /v1/overview), which answers each as it has it.
import type { ApiResponse } from '../../preload';
import type * as T from '../../shared/api.ts';

export interface OverviewSource {
  // lines sends the request, and gives the answer's lines as they come.
  // undefined where there is none to send (a browser's page).
  lines: () => ((path: string, onLines: (lines: string[]) => void) => Promise<ApiResponse>) | undefined;
  // failure is the error of an answer that is one, as any request's.
  failure: (res: ApiResponse) => Promise<Error>;
}

interface Ask {
  part: string;
  project: string;
  // alone asks for it by its own route.
  alone: () => Promise<unknown>;
  resolve: (value: unknown) => void;
  reject: (err: unknown) => void;
}

// Fewer than this are asked for by their own routes, whose answers windows
// share for a moment (main/windows.ts).
const fewest = 4;

// What a daemon that has no overview, doesn't offer it here or doesn't know a
// part of it answers, and a proxy on the way that finds the address too long.
const refusals = new Set([400, 403, 404, 405, 414, 431, 501]);

export class Overview {
  private readonly source: OverviewSource;
  private waiting: Ask[] = [];
  private refused = false;

  constructor(source: OverviewSource) {
    this.source = source;
  }

  // forget has the next daemon asked: another may offer what this one didn't.
  forget(): void {
    this.refused = false;
  }

  // read is one part of one project. What is asked for in the same turn goes
  // together.
  read<R>(part: string, project: string, alone: () => Promise<R>): Promise<R> {
    if (this.refused || !this.source.lines()) return alone();
    return new Promise<R>((resolve, reject) => {
      this.waiting.push({ part, project, alone, resolve: resolve as Ask['resolve'], reject });
      if (this.waiting.length === 1) setTimeout(() => void this.send(), 0);
    });
  }

  private async send(): Promise<void> {
    const asks = new Map<string, Ask[]>();
    for (const ask of this.waiting) {
      const key = `${ask.part} ${ask.project}`;
      asks.set(key, [...(asks.get(key) ?? []), ask]);
    }
    this.waiting = [];
    // Asked for alone, two that ask for the same thing share its answer.
    const alone = (list: Ask[]) => {
      list[0].alone().then(
        (value) => list.forEach((ask) => ask.resolve(value)),
        (err: unknown) => list.forEach((ask) => ask.reject(err)),
      );
    };
    const lines = this.refused ? undefined : this.source.lines();
    if (!lines || asks.size < fewest) {
      asks.forEach(alone);
      return;
    }
    const query = new URLSearchParams();
    for (const [{ part, project }] of asks.values()) query.append(part, project);
    let end: ApiResponse;
    try {
      end = await lines(`/v1/overview?${query}`, (got) => {
        for (const line of got) {
          const item = JSON.parse(line) as T.OverviewItem;
          const key = `${item.part} ${item.project}`;
          const list = asks.get(key);
          if (!list) continue;
          asks.delete(key);
          if (item.late) alone(list);
          else if (item.status < 400) for (const ask of list) ask.resolve(item.body);
          else void this.source.failure({ status: item.status, body: JSON.stringify(item.body ?? {}), contentType: 'application/json' }).then((err) => list.forEach((ask) => ask.reject(err)));
        }
      });
    } catch (err) {
      for (const list of asks.values()) for (const ask of list) ask.reject(err);
      return;
    }
    if (asks.size === 0) return;
    if (refusals.has(end.status)) this.refused = true;
    else if (end.status >= 400) {
      const err = await this.source.failure(end);
      for (const list of asks.values()) for (const ask of list) ask.reject(err);
      return;
    }
    asks.forEach(alone);
  }
}
