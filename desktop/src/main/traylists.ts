// The lists the tray shows, as last read and as events moved them since. Apart
// from tray.ts, which imports electron and can't be loaded in a test.
import type * as T from '../shared/api';
import { applyToTray, movesTray, readings, trayParts, type TrayData, type TrayPart } from './traymodel.ts';

const pageSize = '50';

export interface TraySource {
  // get reads an API path of the computer in front, or throws.
  get: <V>(path: string) => Promise<V>;
  // computer is which one that is.
  computer: () => string | undefined;
  // reviewing is whether the user reviews finished agents.
  reviewing: () => boolean;
}

export class TrayLists {
  private readonly source: TraySource;
  private data?: TrayData;
  private dataOf?: string;
  // What an event or the minute's poll said to read again.
  private readonly moved = new Set<TrayPart>();
  // The events since the read under way began, while there is one. Its answers
  // may be from before them, and nothing else would say so again.
  private during?: unknown[];

  constructor(source: TraySource) {
    this.source = source;
  }

  // onEvent takes an event in, and says whether the tray has to look again.
  onEvent(event: unknown): boolean {
    this.during?.push(event);
    const { data } = this;
    const known = (ref: string) => !this.during && !!data?.agents?.some((a) => a.ref === ref);
    const parts = movesTray(event, known);
    this.stale(parts);
    const next = data && applyToTray(data, event);
    if (next) this.data = next;
    return !!next || parts.length > 0;
  }

  // stale has the next read ask for parts again.
  stale(parts: readonly TrayPart[]): void {
    for (const part of parts) this.moved.add(part);
  }

  forget(): void {
    this.data = undefined;
  }

  // read is the lists as they are now, asking only for those that moved. One
  // read at a time. undefined when nothing could be read.
  async read(): Promise<TrayData | undefined> {
    const computer = this.source.computer();
    const had = this.dataOf === computer ? this.data : undefined;
    const moved = new Set(had ? this.moved : trayParts);
    this.moved.clear();
    this.during = [];
    const unseen = new URLSearchParams({ limit: pageSize, unseen: '1' });
    const part = async <V>(name: TrayPart, held: V | undefined, path: string): Promise<V> => {
      if (held !== undefined && !moved.has(name)) return held;
      try {
        return await this.source.get<V>(path);
      } catch (err) {
        // Shown as it last was (readings), and asked for again the next time.
        this.moved.add(name);
        console.error('tray:', err instanceof Error ? err.message : err);
        throw err;
      }
    };
    try {
      const [agents, projects, questions, review] = await Promise.allSettled([
        part<T.Agent[]>('agents', had?.agents, '/v1/agents'),
        part<T.Project[]>('projects', had?.projects, '/v1/projects'),
        part<T.NotificationPage>('questions', had?.questions, `/v1/notifications?${unseen}`),
        this.source.reviewing() ? part<T.ReviewPage>('review', had?.review, `/v1/review?limit=${pageSize}`) : undefined,
      ]);
      const got = readings({ agents, projects, questions, review }, had);
      // Applied again, in the order they came: an answer already newer than one
      // is set right by the event that made it so, which follows.
      this.data = got && this.during.reduce<TrayData>((data, event) => applyToTray(data, event) ?? data, got);
      this.dataOf = computer;
      return this.data;
    } finally {
      this.during = undefined;
    }
  }
}
