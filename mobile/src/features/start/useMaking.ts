// How the making of an agent goes, from its job's events and, for what the
// stream missed while it was down, the agents (startRules.ts's wayOf).
import { useQuery } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import type * as T from '../../shared/api.ts';
import { madeAgent } from '../../shared/jobs.ts';
import { api } from '../../connection/api.ts';
import { streamOpenedAt, useConnection } from '../../connection/events.ts';
import { wayOf } from './startRules.ts';

export type Making = { way: 'making' } | { way: 'made'; name: string; waiting: boolean } | { way: 'failed'; error?: string } | { way: 'lost' };

// useMaking follows the job id; undefined when the phone was told of no such job.
export function useMaking(id: string | undefined): Making | undefined {
  // The stream opening again is what may have left it behind.
  useConnection();
  const heard = useQuery<T.Job>({ queryKey: ['job', id], queryFn: () => Promise.reject(new Error()), enabled: false });
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  // The agent it is making, once the list says which.
  const making = id ? agents.data?.find((a) => a.createJob === id)?.ref : undefined;
  const [ref, setRef] = useState<string>();
  useEffect(() => {
    if (making) setRef(making);
  }, [making]);
  const job = heard.data;
  if (!id || !job) return undefined;
  const way = wayOf({ job, at: heard.dataUpdatedAt, opened: streamOpenedAt(), agents: agents.data, read: agents.dataUpdatedAt, reading: agents.isFetching });
  if (way === 'making') return { way };
  const name = madeAgent(job);
  const agent = agents.data?.find((a) => (name ? a.ref === `${job.target}/${name}` : a.ref === ref));
  if (way === 'lost') return agent ? { way: 'made', name: agent.name, waiting: agent.state === 'queued' } : { way };
  return name ? { way: 'made', name, waiting: agent?.state === 'queued' } : { way: 'failed', error: job.error };
}
