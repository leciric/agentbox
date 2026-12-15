import { useQuery } from '@tanstack/react-query';
import { Cloud, Server } from 'lucide-react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useConnection } from '../lib/events';
import { useT } from '../lib/i18n';
import { cn } from '../lib/utils';
import { Tip } from './ui/tooltip';

// The daemon's version, which says whether it is an AgentBox server
// (lib/server.ts). Switching environments clears the query cache (App's
// target.onChange), so the next environment's answer replaces it without a
// reload.
export const versionKey = ['version'] as const;

// useServer is the AgentBox server the app is talking to, or undefined for
// any other daemon, and until its version is known: what a server hides only
// goes once it has said it is one.
export function useServer(): T.ServerInfo | undefined {
  return useQuery({ queryKey: versionKey, queryFn: api.version, staleTime: Infinity }).data?.server ?? undefined;
}

// ServerNote is the one line that says why something isn't there on a
// server, where it would have been.
export function ServerNote({ server, className }: { server: T.ServerInfo; className?: string }) {
  const t = useT();
  return (
    <p className={cn('flex items-start gap-1.5 text-caption leading-snug text-subtle', className)} data-server-note={server.pool}>
      <Server className="mt-px size-3.5 shrink-0" />
      <span className="min-w-0">{t('server.reason', { pool: server.pool })}</span>
    </p>
  );
}

// ServerChip stands in the top bar for MachineStatus on a server, which has
// no VM whose memory, CPU and disk to show or free: the pool its agents run
// on, whether the app reaches it, and why there is nothing more.
export function ServerChip({ server }: { server: T.ServerInfo }) {
  const t = useT();
  const connection = useConnection();
  const state = t('shell.machine.connectionState', { state: connection.state });
  return (
    <Tip label={`${t('server.chip', { pool: server.pool })} · ${state}. ${t('server.reason', { pool: server.pool })}`}>
      <span
        tabIndex={0}
        aria-label={`${t('server.chip', { pool: server.pool })} · ${state}`}
        className="flex min-w-0 items-center gap-2 rounded-full bg-surface-raised px-2.5 py-1 text-caption text-secondary outline-none focus-visible:ring-2 focus-visible:ring-focus"
        data-server-chip={server.pool} data-connection={connection.state}>
        <span className={cn('size-2 shrink-0 rounded-full', connection.state === 'connected' ? 'bg-emerald-400' : connection.state === 'connecting' ? 'bg-amber-400' : 'bg-rose-400')} />
        <Cloud className="size-3.5 shrink-0 text-subtle" />
        <span className="hidden truncate whitespace-nowrap sm:inline">{t('server.chip', { pool: server.pool })}</span>
      </span>
    </Tip>
  );
}
