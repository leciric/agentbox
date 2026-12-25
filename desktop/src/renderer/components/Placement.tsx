import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, ChevronsUpDown, Cloud, Laptop, LoaderCircle, Monitor, Plus, X } from 'lucide-react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { computerPlaces, places, poolOf, projectPlace, type Place, type PlaceKind } from '../lib/placement';
import { projectLabel } from '../lib/projectName';
import { cn, errorMessage } from '../lib/utils';
import { openSettingsSection } from './SettingsPage';
import { PlaceChips, placesSummary, usePlaceList } from './PlaceChips';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from './ui/menu';
import { selectTrigger } from './ui/select';
import { SettingNote, SettingRow } from './ui/settings';
import { ServerNote, useServer } from './ServerOff';

// Where agents run: this computer, another one, or a hub's pool, all in
// Settings → Places (lib/placement.ts). The project's settings choose where its
// new agents go, and the new agent dialog where one goes.

const kindIcon: Record<PlaceKind, typeof Monitor> = { local: Laptop, computer: Monitor, pool: Cloud, agentbox: Monitor };

// usePools lists the pools this computer can place agents on.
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

// PlacementPicker is a menu of places, grouped by kind: this computer, the
// others, then the pools, under the hub each is behind, each with what it is
// and how busy (lib/placement.ts poolDetail). Those that can't be picked follow
// under "Not offered", greyed, each with its reason.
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
  const offered = options.filter((o) => !o.unavailable);
  const others = options.filter((o) => o.unavailable);
  const kinds = [...new Set(offered.map((o) => o.kind))];
  const item = (o: Place) => (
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
  );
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
          const ofKind = offered.filter((o) => o.kind === kind);
          const groups = [...new Set(ofKind.map((o) => o.group))];
          return (
            <div key={kind}>
              {i > 0 && <MenuSeparator />}
              {groups.map((group) => (
                <div key={group ?? ''} data-placement-group={group}>
                  {group && <MenuLabel>{t('placement.hubGroup', { hub: group })}</MenuLabel>}
                  {ofKind.filter((o) => o.group === group).map(item)}
                </div>
              ))}
            </div>
          );
        })}
        {others.length > 0 && (
          <div data-placement-not-offered={others.length}>
            {offered.length > 0 && <MenuSeparator />}
            <MenuLabel>{t('placement.notOffered')}</MenuLabel>
            {others.map(item)}
          </div>
        )}
      </MenuContent>
    </Menu>
  );
}

// ProjectPlacement is where a project's agents may run and where its new ones
// go: its profile's places (T.ProjectPlaces), either part of which it can
// choose itself instead. The menu offers the places it may use and says why it
// leaves out the others.
export function ProjectPlacement({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const pools = usePools();
  const computers = useComputers(project.name);
  // A server's projects all run on its pool, the one place it offers.
  const server = useServer();
  const options = places(project, pools.data ?? [], server, computers);
  const all = usePlaceList();
  const own = project.places;
  const profile = project.accountProfileName;
  const save = useMutation({
    mutationFn: (patch: T.UpdateProjectPlaces) => api.updateProject(project.name, { places: patch }),
    onSuccess: async (updated, patch) => {
      queryClient.setQueryData<T.Project[]>(['projects'], (list) => list?.map((p) => (p.name === updated.name ? { ...p, ...updated } : p)));
      if (patch.default) {
        const name = options.find((o) => o.value === patch.default)?.name ?? patch.default;
        toast(patch.default === 'local' ? t('placement.savedLocal', { name: projectLabel(updated) }) : t('placement.savedPool', { name: projectLabel(updated), pool: name }));
      }
      await Promise.all([['projects'], ['places'], ['pools']].map((queryKey) => queryClient.invalidateQueries({ queryKey })));
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const value = save.variables?.default && save.isPending ? save.variables.default : projectPlace(project);
  const label = t('placement.label');
  return (
    <SettingRow
      label={label}
      htmlFor="project-placement"
      description={t('placement.description')}
      control={
        <div className="grid w-full gap-1.5" data-project-placement>
          <PlacementPicker id="project-placement" label={label} value={server ? options[0].value : value} options={options} disabled={save.isPending || !!server} align="end" onChange={(place) => place !== value && save.mutate({ default: place })} />
          {server && <ServerNote server={server} />}
          {!server && own && (
            <OwnOrProfile own={own.ownDefault} profile={profile} disabled={save.isPending} onProfile={() => save.mutate({ ownDefault: false })} />
          )}
          {!server && options.length === 1 && (
            <button type="button" className="inline-flex items-center gap-1 justify-self-start text-caption text-brand-300 hover:underline" onClick={() => openSettingsSection('computers')} data-placement-connect>
              <Plus className="size-3" />
              {t('placement.connectPool')}
            </button>
          )}
        </div>
      }
    >
      {own?.problem && <SettingNote tone="warning">{own.problem}</SettingNote>}
      {!server && own && all.length > 1 && (
        <div className="grid min-w-0 gap-2 rounded-lg border border-line-faint px-3 py-2" data-project-places={own.ownAllowed ? 'own' : 'profile'}>
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="text-ui font-medium text-title">{t('placement.allowed')}</span>
            {own.ownAllowed ? (
              <Badge variant="info">{t('accounts.profiles.ownChoice')}</Badge>
            ) : (
              <span className="min-w-0 truncate text-caption text-subtle">{placesSummary(own, all, t)}</span>
            )}
            <Button size="sm" variant="ghost" className="ml-auto" disabled={save.isPending} onClick={() => save.mutate({ ownAllowed: !own.ownAllowed })} data-override="places">
              {own.ownAllowed ? t('accounts.profiles.useProfile', { profile }) : t('accounts.profiles.chooseHere')}
            </Button>
          </div>
          {own.ownAllowed && <PlaceChips choices={own} who={projectLabel(project)} onPatch={(patch) => save.mutate(patch)} />}
          {!project.githubRepo && <p className="text-caption leading-snug text-amber-300">{t('placement.needsGitHub')}</p>}
        </div>
      )}
    </SettingRow>
  );
}

// OwnOrProfile says whether a project's choice is its own or its profile's,
// and gives an own one back to the profile.
function OwnOrProfile({ own, profile, disabled, onProfile }: { own: boolean; profile: string; disabled: boolean; onProfile: () => void }) {
  const t = useT();
  if (!own) return <span className="truncate text-caption text-subtle">{t('placement.fromProfile', { profile })}</span>;
  return (
    <span className="flex min-w-0 flex-wrap items-center gap-2">
      <Badge variant="info">{t('accounts.profiles.ownChoice')}</Badge>
      <button type="button" disabled={disabled} className="min-w-0 truncate text-caption text-brand-300 hover:underline" onClick={onProfile} data-placement-use-profile>
        {t('accounts.profiles.useProfile', { profile })}
      </button>
    </span>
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
