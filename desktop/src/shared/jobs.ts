// The jobs this phone started: a phone may not read a job (lanRefused in
// internal/daemon/lan.go), but its event stream says how each goes, which
// lib/events.ts (and the phone app's connection/events.ts) keeps under
// ['job', id].
import * as T from './api.ts';

// Queries is what this needs of react-query's QueryClient, which nothing in
// shared/ may import: the phone app has its own.
interface Queries {
  getQueryData: (key: readonly unknown[]) => unknown;
  setQueryData: (key: readonly unknown[], data: T.Job) => unknown;
  getQueryCache: () => { subscribe: (fn: (event: { type: string; query: { queryKey: readonly unknown[] } }) => void) => () => void };
}

// watchJob calls done once, when job ends, which it may have already: its
// events can come before the answer that named it.
export function watchJob(queryClient: Queries, job: T.Job, done: (ended: T.Job) => void): void {
  const key = ['job', job.id];
  if (!queryClient.getQueryData(key)) queryClient.setQueryData(key, job);
  let stop: (() => void) | undefined;
  let over = false;
  const check = () => {
    const now = queryClient.getQueryData(key) as T.Job | undefined;
    if (over || !now || now.status === T.JobRunning) return;
    over = true;
    stop?.();
    done(now);
  };
  check();
  if (!over) stop = queryClient.getQueryCache().subscribe((event) => event.type === 'updated' && event.query.queryKey[1] === job.id && event.query.queryKey[0] === 'job' && check());
}

// madeAgent is the name of the agent a job made, if it made one.
export function madeAgent(job: T.Job): string | undefined {
  const name = (job.result as { name?: unknown } | null | undefined)?.name;
  return job.status === T.JobSucceeded && typeof name === 'string' && name ? name : undefined;
}
