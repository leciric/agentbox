import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, ChevronsUpDown, Cloud, Laptop, LoaderCircle, Monitor, Plus, X } from 'lucide-react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { computerPlaces, defaultPlaceOf, places, poolOf, withDefault, type Place, type PlaceKind } from '../lib/placement';
import { projectLabel } from '../lib/projectName';
import { cn, errorMessage } from '../lib/utils';
import { openSettingsSection } from './SettingsPage';
import { Button } from './ui/button';
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from './ui/menu';
import { selectTrigger } from './ui/select';
import { SettingRow } from './ui/settings';
import { ServerNote, useServer } from './ServerOff';

// Where agents run: this machine, or a pool connected in Settings → Agents →
// Pools (lib/placement.ts). The project's settings choose where its new agents
// go, and the new agent dialog where one goes.

const kindIcon: Record<PlaceKind, typeof Monitor> = { local: Monitor, computer: Laptop, pool: Cloud, agentbox: Laptop };

// usePools lists the pools this machine can place agents on.
export function usePools() {
  return useQuery({ queryKey: ['pools'], queryFn: api.pools });
}

// useComputers lists the user's other computers, on AgentBox Connect and on the
// hub account, as places for a project, each asked whether it has the project;
// none when this one is on neither, or no project is chosen yet.
export function useComputers(project: string | undefined, enabled = true) {
  const q = useQuery({
    queryKey: ['project-machines', project],
    queryFn: () => api.projectMachines(project ?? ''),
    enabled: enabled && !!project,
    retry: false,
    refetchInterval: 30_000,
  });
  return computerPlaces(q.data ?? []);
}

// PlacementPicker is a menu of places, grouped by kind: this machine, then
// the pools, under the hub each is behind, each
// with what it is and how busy (lib/placement.ts poolDetail), and a pool the
// project can't use greyed with the reason.
export function PlacementPicker({
  id,
  label,
  value,
  options,
  disabled,
  align = 'start',
  onChange,
}: {
  id?: string;
  label: string;
  value: string;
  options: Place[];
  disabled?: boolean;
  // Which edge of the trigger the menu hangs from: a settings row's control
  // sits at the right, so its menu grows leftwards.
  align?: 'start' | 'end';
  onChange: (value: string) => void;
}) {
  const t = useT();
  const current = options.find((o) => o.value === value) ?? options[0];
  const Icon = kindIcon[current.kind];
  const kinds = [...new Set(options.map((o) => o.kind))];
  return (
    <Menu>
      <MenuTrigger asChild>
        <button type="button" id={id} disabled={disabled} aria-label={label} className={selectTrigger} data-placement-picker={current.value}>
          <Icon className="size-3.5 shrink-0 text-subtle" />
          <span className="min-w-0 flex-1 truncate">{current.name}</span>
          <ChevronsUpDown className="size-3.5 shrink-0 text-subtle" />
        </button>
      </MenuTrigger>
      <MenuContent align={align} className="max-h-80 min-w-[max(var(--radix-popper-anchor-width),17rem)] max-w-[min(26rem,calc(100vw-2rem))] overflow-y-auto">
        {kinds.map((kind, i) => {
          const ofKind = options.filter((o) => o.kind === kind);
          const groups = [...new Set(ofKind.map((o) => o.group))];
          return (
            <div key={kind}>
              {i > 0 && <MenuSeparator />}
              {groups.map((group) => (
                <div key={group ?? ''} data-placement-group={group}>
                  {group && <MenuLabel>{t('placement.hubGroup', { hub: group })}</MenuLabel>}
                  {ofKind
                    .filter((o) => o.group === group)
                    .map((o) => (
                      <MenuItem
                        key={o.value}
                        icon={kindIcon[o.kind]}
                        disabled={!!o.unavailable}
                        onSelect={() => onChange(o.value)}
                        hint={o.value === value ? <Check className="size-3.5 text-brand-300" /> : undefined}
                        data-placement-option={o.value}
                        data-placement-unavailable={o.unavailable ? '' : undefined}
                      >
                        <span className="flex min-w-0 flex-col">
                          <span className="truncate text-primary">{o.name}</span>
                          {(o.unavailable || o.detail) && (
                            <span className={cn('text-caption leading-snug', o.unavailable ? 'text-amber-300' : 'text-subtle')} title={o.unavailable ?? o.detail}>
                              {o.unavailable ?? o.detail}
                            </span>
                          )}
                        </span>
                      </MenuItem>
                    ))}
                </div>
              ))}
            </div>
          );
        })}
      </MenuContent>
    </Menu>
  );
}

// ProjectPlacement chooses where a project's new agents run, its default; a
// new agent can still be put elsewhere. It is also the one place a project is
// given a pool: choosing one lets the project's agents onto it, in the same
// save (state.SetProjectPlacement), so every connected pool is offered and one
// sentence says what choosing it means. With no pool connected yet, it says
// where to connect one.
export function ProjectPlacement({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const pools = usePools();
  // A server's projects all run on its pool, the one place it offers.
  const server = useServer();
  const fallback = defaultPlaceOf(project);
  // Another computer shows only as the default it already is.
  const computers = useComputers(project.name, !server && fallback.startsWith('machine:')).filter((c) => c.value === fallback);
  const listed = places(project, pools.data ?? [], true, server, computers);
  const options = server ? listed : withDefault(listed, project);
  const save = useMutation({
    mutationFn: (placement: string) => api.updateProject(project.name, { placement }),
    onSuccess: async (updated) => {
      const pool = poolOf(updated.placement);
      toast(pool ? t('placement.savedPool', { name: projectLabel(updated), pool }) : t('placement.savedLocal', { name: projectLabel(updated) }));
      // Choosing a pool gave the project access to it (T.Pool.projects).
      await Promise.all([queryClient.invalidateQueries({ queryKey: ['projects'] }), queryClient.invalidateQueries({ queryKey: ['pools'] })]);
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const value = save.isPending ? save.variables : fallback;
  const hasPools = options.some((o) => o.kind === 'pool');
  return (
    <SettingRow
      label={t('placement.label')}
      htmlFor="project-placement"
      description={t('placement.description')}
      control={
        <div className="grid w-full gap-1.5" data-project-placement>
          <PlacementPicker id="project-placement" label={t('placement.label')} value={server ? options[0].value : value} options={options} disabled={save.isPending || !!server} align="end" onChange={(placement) => placement !== value && save.mutate(placement)} />
          {server && <ServerNote server={server} />}
          {hasPools && !server && (
            <p className={cn('text-caption leading-snug', project.githubRepo ? 'text-subtle' : 'text-amber-300')} data-placement-pool-means>
              {t('placement.poolMeans')}
            </p>
          )}
          {!server && pools.isSuccess && (pools.data?.length ?? 0) === 0 && (
            <button type="button" className="inline-flex items-center gap-1 justify-self-start text-caption text-brand-300 hover:underline" onClick={() => openSettingsSection('general')} data-placement-connect>
              <Plus className="size-3" />
              {t('placement.connectPool')}
            </button>
          )}
        </div>
      }
    />
  );
}

// PoolWait is what a pool agent waiting for a runner shows under its header:
// where it is in the pool's queue, then that the pool waits for a machine in
// the cluster (T.Agent.poolQueue). Cancelling stops the create job making it,
// which takes it out of the queue and removes it; one started again leaves the
// queue by being stopped.
export function PoolWait({ agent }: { agent: T.Agent }) {
  const t = useT();
  const queryClient = useQueryClient();
  const pool = poolOf(agent.placement) ?? '';
  const q = agent.poolQueue;
  const cancel = useMutation({
    mutationFn: async () => {
      if (agent.createJob) await api.cancelJob(agent.createJob);
      else await api.agentAction(agent.ref, 'stop');
    },
    onSuccess: async () => {
      toast(agent.createJob ? t('agent.poolWait.cancelled', { name: agent.name }) : t('agent.poolWait.stopped', { name: agent.name }));
      await queryClient.invalidateQueries({ queryKey: ['agents'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  if (!q) return null;
  return (
    <div className="mx-2 mb-2 flex items-start gap-3 rounded-xl border border-sky-400/25 bg-sky-400/[0.06] px-4 py-3 md:mx-6" data-pool-wait={q.waiting ? 'waiting' : String(q.position ?? 0)}>
      <LoaderCircle className="mt-0.5 size-4 shrink-0 animate-spin text-sky-300" />
      <div className="grid min-w-0 flex-1 gap-0.5">
        <span className="text-ui font-medium text-title">{t('agent.poolWait.title', { pool })}</span>
        <span className="text-caption leading-relaxed text-secondary">
          {q.waiting ? t('agent.poolWait.waiting') : t('agent.poolWait.queued', { name: agent.name, position: q.position ?? 0 })}
        </span>
      </div>
      <Button
        size="sm"
        variant="secondary"
        className="shrink-0"
        disabled={cancel.isPending}
        title={agent.createJob ? t('agent.poolWait.cancelCreate', { name: agent.name }) : t('agent.poolWait.cancelStart', { name: agent.name })}
        onClick={() => cancel.mutate()}
        data-pool-wait-cancel
      >
        {cancel.isPending ? <LoaderCircle className="animate-spin" /> : <X />}
        {t('agent.poolWait.cancel')}
      </Button>
    </div>
  );
}
