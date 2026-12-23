// The jobs this phone started: a phone may not read a job (lanRefused in
// internal/daemon/lan.go), but its event stream says how each goes, which
// lib/events.ts keeps under ['job', id].
import type { QueryClient } from '@tanstack/react-query';
import * as T from '../../shared/api.ts';

// watchJob calls done once, when job ends, which it may have already: its
// events can come before the answer that named it.
export function watchJob(queryClient: QueryClient, job: T.Job, done: (ended: T.Job) => void): void {
  const key = ['job', job.id];
  if (!queryClient.getQueryData<T.Job>(key)) queryClient.setQueryData(key, job);
  let stop: (() => void) | undefined;
  let over = false;
  const check = () => {
    const now = queryClient.getQueryData<T.Job>(key);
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
