import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { Bot, Check, ChevronDown, ChevronRight, ChevronsUpDown, Cloud, Laptop, LoaderCircle, LogIn, LogOut, MonitorSmartphone, Plus, Server, Settings2, ShieldCheck, Unplug, UserRound } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { currentComputer, type Computer } from '../lib/computers';
import { t as translate, useT } from '../lib/i18n';
import { poolOf } from '../lib/placement';
import { hubsFromPools, listPlaces, profilesOf, showPlaces, usablePlaces, type ComputerPlace, type HubPlace, type PlaceItem } from '../lib/places';
import { cn } from '../lib/utils';
import { openAgent } from './chat/AgentPermissionCard';
import { ComputerIcon, OnlineDot, computerName, routeLine, routeTitle, statusLine, switcherLine, useComputers, useOpenComputer, useTarget } from './Computers';
import { ConfirmDialog } from './ConfirmDialog';
import { openHubSignIn, useConnect } from './ConnectSettings';
import { LastRead } from './LastRead';
import { ApproveDeviceDialog, DevicesDialog } from './HubDialogs';
import { usePlacesQuery } from './PlaceChips';
import { usePools } from './Placement';
import { PoolEncryption } from './PoolEncryption';
import { ConnectPool, PoolDescriptor, PoolUsers } from './PoolSettings';
import { openSettingsSection } from './SettingsPage';
import { StatusDot } from './state';
import { Button } from './ui/button';
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from './ui/menu';
import { SettingNote, SettingRow } from './ui/settings';
import { Tip } from './ui/tooltip';

// Places: anywhere agents can run, computers and hubs in one list
// (lib/places.ts). The list at the sidebar's foot (PlaceSwitcher) and
// Settings → Places (PlaceList) draw the same rows. A computer opens: this
// window moves there. A hub has no window, so it unfolds in Settings to what
// it has (HubView): its pools, your agents on them, and who may use it.

type Tr = typeof translate;
type Item = PlaceItem<T.Agent>;

// usePlaces merges the daemon's places with the computers and hubs this app
// knows. The pools stand in for a daemon from before GET /v1/places.
export function usePlaces(): Item[] {
  const { computers, hubs, reached, thisMachineId } = useComputers();
  const places = usePlacesQuery();
  const pools = usePools();
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  return listPlaces({ computers, accounts: hubs, places: places.data?.places ?? hubsFromPools(pools.data ?? []), agents: agents.data ?? [], reached, thisMachineId });
}

// useShowPlaces: whether there is another place than this computer to show.
export function useShowPlaces(): boolean {
  return showPlaces(usePlaces());
}

// useProfileCount: how many profiles there are, to say "every profile".
function useProfileCount(): number {
  return useQuery({ queryKey: ['accountProfiles'], queryFn: api.accountProfiles }).data?.length ?? 0;
}

function placeName(place: Item, tr: Tr): string {
  return place.kind === 'hub' ? place.name : computerName(place.computer, tr);
}

// loadLine is how busy a place is: the agents a computer runs, or a hub's
// pools, everyone's agents counted and out of the most they run.
function loadLine(place: Item, tr: Tr): string | undefined {
  const load = place.place?.load;
  if (!load) return undefined;
  if (place.kind === 'computer') return tr('places.running', { count: load.running });
  return load.max ? tr('pools.loadMax', { running: load.running, max: load.max, queued: load.queued }) : tr('pools.load', { running: load.running, queued: load.queued });
}

// profilesLine names the profiles that may use a place; undefined for a place
// the daemon said nothing of.
function profilesLine(item: { place?: T.Place }, count: number, tr: Tr): string | undefined {
  if (!item.place || (item.place.kind === 'hub' && item.place.pools.length === 0)) return undefined;
  return profileNames(profilesOf(item), count, tr);
}

function profileNames(using: T.PlaceProfile[], count: number, tr: Tr): string {
  if (using.length === 0) return tr('places.noProfile');
  if (count > 1 && using.length === count) return tr('places.everyProfile');
  return using.map((p) => p.name).join(', ');
}

function PlaceIcon({ place, className }: { place: Item; className?: string }) {
  return place.kind === 'hub' ? <Server className={className} /> : <ComputerIcon computer={place.computer} className={className} />;
}

// A hub opened from the sidebar's list is unfolded in Settings → Places, which
// may be open already or mount only then.
const openHubEvent = 'agentbox:open-hub';
let openedHub: string | undefined;
export function openHub(key: string): void {
  openedHub = key;
  window.dispatchEvent(new CustomEvent(openHubEvent, { detail: key }));
  openSettingsSection('computers', 'computers-list');
}

// PlaceSwitcher is the computer this window manages, opening to every place.
// compact is the sidebar's: one line.
export function PlaceSwitcher({ compact = false }: { compact?: boolean }) {
  const t = useT();
  const { computers } = useComputers();
  const places = usablePlaces(usePlaces());
  const profiles = useProfileCount();
  const { open, opening } = useOpenComputer();
  const current = currentComputer(computers);
  const web = 'web' in window.agentbox;
  return (
    <Menu>
      <MenuTrigger asChild>
        <button
          type="button"
          aria-label={t('places.title')}
          data-computer-switcher={current?.key ?? ''}
          className={cn(
            'flex w-full min-w-0 items-center gap-2.5 text-left transition',
            compact ? 'rounded-lg px-2 py-1.5 hover:bg-surface' : 'rounded-xl border border-line bg-surface-faint px-2.5 py-2 hover:border-line-vivid hover:bg-surface',
          )}
        >
          <span className={cn('flex shrink-0 items-center justify-center rounded-lg bg-surface text-tertiary ring-1 ring-inset ring-line', compact ? 'size-6' : 'size-7')}>
            {current ? <ComputerIcon computer={current} className="size-3.5" /> : <Laptop className="size-3.5" />}
          </span>
          <span className="min-w-0 flex-1">
            <span className="block truncate text-ui font-medium text-primary">{current ? computerName(current, t) : t('computers.thisComputer')}</span>
            <span className="block truncate text-caption text-subtle">{current ? switcherLine(current, t) : t('common.loading')}</span>
          </span>
          {current && current.kind !== 'this' && <OnlineDot online={current.online} />}
          <ChevronsUpDown className="size-3.5 shrink-0 text-subtle" />
        </button>
      </MenuTrigger>
      <MenuContent align="start" className="max-h-[70vh] w-[min(20rem,calc(100vw-1rem))] overflow-y-auto">
        <MenuLabel>{t('places.title')}</MenuLabel>
        {places.map((place) => {
          const c = place.kind === 'computer' ? place.computer : undefined;
          const used = profilesLine(place, profiles, t);
          return (
            <MenuItem
              key={place.key}
              data-computer-option={place.key}
              data-place-kind={place.kind}
              data-online={place.online}
              disabled={c && (opening === c.key || (place.kind === 'computer' && !place.openable))}
              onSelect={() => (c ? open(c) : openHub(place.key))}
              hint={
                place.current ? (
                  <Check className="size-3.5 text-brand-300" />
                ) : c && opening === c.key ? (
                  <LoaderCircle className="size-3.5 animate-spin" />
                ) : c ? undefined : (
                  <ChevronRight className="size-3.5" />
                )
              }
            >
              <span className="flex min-w-0 items-start gap-2.5">
                <PlaceIcon place={place} className="mt-0.5 size-4 shrink-0 text-subtle" />
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate">{placeName(place, t)}</span>
                  <Tip label={c ? routeTitle(c, t) : (place as HubPlace).url} side="right">
                    <span className="flex min-w-0 items-center gap-1.5 text-caption text-subtle" data-place-state>
                      <OnlineDot online={place.online} />
                      <span className="truncate">{[c ? switcherLine(c, t) : hubState(place as HubPlace<T.Agent>, t), loadLine(place, t)].filter(Boolean).join(' · ')}</span>
                    </span>
                  </Tip>
                  {used && <ProfilesUsing text={used} />}
                </span>
              </span>
            </MenuItem>
          );
        })}
        <MenuSeparator />
        {web ? (
          places.length === 0 && <div className="px-2.5 py-1.5 text-xs text-subtle">{t('places.none')}</div>
        ) : (
          <>
            <MenuItem icon={Plus} data-computer-add onSelect={() => openSettingsSection('computers', 'connect-account')}>
              {t('places.add')}
            </MenuItem>
            <MenuItem icon={Settings2} data-computer-manage onSelect={() => openSettingsSection('computers')}>
              {t('places.manage')}
            </MenuItem>
          </>
        )}
      </MenuContent>
    </Menu>
  );
}

function ProfilesUsing({ text }: { text: string }) {
  const t = useT();
  return (
    <span className="flex min-w-0 items-center gap-1.5 text-caption text-subtle" title={t('places.profiles')} data-place-profiles>
      <UserRound className="size-3 shrink-0" aria-label={t('places.profiles')} />
      <span className="truncate">{text}</span>
    </span>
  );
}

// hubState says whether the hub answers, and that it is a hub.
function hubState(place: HubPlace<T.Agent>, tr: Tr): string {
  if (place.gone) return tr('placement.gone');
  const state = place.online ? tr('shell.env.online') : place.online === false ? tr('places.hubAway') : tr('computers.unknown');
  return `${tr('places.hub')} · ${state}`;
}

// PlaceList is Settings → Places' list.
export function PlaceList() {
  const t = useT();
  const places = usePlaces();
  const { connectList } = useComputers();
  const profiles = useProfileCount();
  const connect = useConnect();
  const web = 'web' in window.agentbox;
  const opener = useOpenComputer();
  const errors = usePlacesQuery().data?.errors ?? [];
  const [unfolded, setUnfolded] = useState<Set<string>>(() => new Set(openedHub ? [openedHub] : []));
  useEffect(() => {
    openedHub = undefined;
    const onOpen = (e: Event) => {
      openedHub = undefined;
      setUnfolded((prev) => new Set(prev).add((e as CustomEvent<string>).detail));
    };
    window.addEventListener(openHubEvent, onOpen);
    return () => window.removeEventListener(openHubEvent, onOpen);
  }, []);
  const toggle = (key: string) =>
    setUnfolded((prev) => {
      const next = new Set(prev);
      if (!next.delete(key)) next.add(key);
      return next;
    });
  return (
    <SettingRow label={t('places.listLabel')} description={t('places.listDescription')}>
      <LastRead of={connectList} source="AgentBox Connect" className="mb-2" />
      <ul className="grid gap-2" data-computers>
        {places.map((place) =>
          place.kind === 'computer' ? (
            <ComputerRow key={place.key} place={place} profiles={profiles} opener={opener} />
          ) : (
            <HubRow key={place.key} place={place} profiles={profiles} opener={opener} open={unfolded.has(place.key)} onToggle={() => toggle(place.key)} />
          ),
        )}
      </ul>
      {errors.length > 0 && <SettingNote tone="warning">{t('places.unlisted', { errors: errors.join(' ') })}</SettingNote>}
      {!web && connect.data && !connect.data.linked && <SettingNote>{t('computers.connectHint')}</SettingNote>}
    </SettingRow>
  );
}

type Opener = ReturnType<typeof useOpenComputer>;

function CurrentTag() {
  const t = useT();
  return <span className="shrink-0 rounded-full bg-brand-500/15 px-1.5 py-px text-micro font-medium text-brand-300">{t('computers.current')}</span>;
}

function PlaceTile({ place }: { place: Item }) {
  return (
    <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-surface text-tertiary ring-1 ring-inset ring-line">
      <PlaceIcon place={place} className="size-4" />
    </span>
  );
}

function OpenButton({ computer, opener, label }: { computer: Computer; opener: Opener; label: string }) {
  const busy = opener.opening === computer.key;
  return (
    <Button size="sm" variant="secondary" disabled={busy} onClick={() => opener.open(computer)} data-computer-open={computer.key}>
      {busy && <LoaderCircle className="size-3.5 animate-spin" />}
      {label}
    </Button>
  );
}

function ComputerRow({ place, profiles, opener }: { place: ComputerPlace<T.Agent>; profiles: number; opener: Opener }) {
  const t = useT();
  const c = place.computer;
  const code = opener.waiting[c.key] || c.approvalCode;
  const used = profilesLine(place, profiles, t);
  return (
    <li className="flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-line p-2.5" data-computer={c.key} data-computer-kind={c.kind}>
      <div className="flex min-w-0 flex-1 items-center gap-2.5">
        <PlaceTile place={place} />
        <div className="min-w-0">
          <p className="flex min-w-0 items-center gap-2 text-ui font-medium text-title">
            <span className="truncate">{computerName(c, t)}</span>
            {c.current && <CurrentTag />}
            {c.kind === 'server' && c.name !== t('computers.server') && <span className="shrink-0 rounded-full bg-surface-strong px-1.5 py-px text-micro text-tertiary">{t('computers.server')}</span>}
          </p>
          {code ? (
            <p className="text-caption text-amber-300">{t.rich('computers.approve', { code: (v) => <span className="font-mono font-semibold text-title">{v}</span>, value: code })}</p>
          ) : (
            <p className="flex min-w-0 items-center gap-1.5 text-caption text-subtle">
              <OnlineDot online={c.online} />
              <span className="truncate">{(place.gone ? [t('placement.gone')] : [statusLine(c, t), routeLine(c, t), loadLine(place, t)]).filter(Boolean).join(' · ')}</span>
            </p>
          )}
          {used && <ProfilesUsing text={used} />}
        </div>
      </div>
      {!c.current && place.openable && <OpenButton computer={c} opener={opener} label={t('computers.switch')} />}
    </li>
  );
}

function HubRow({ place, profiles, opener, open, onToggle }: { place: HubPlace<T.Agent>; profiles: number; opener: Opener; open: boolean; onToggle: () => void }) {
  const t = useT();
  const used = profilesLine(place, profiles, t);
  const load = loadLine(place, t);
  return (
    <li className="min-w-0 rounded-lg border border-line" data-computers-hub={place.url} data-computers-hub-signed-in={place.account ? '' : undefined}>
      <div className="flex min-w-0 flex-wrap items-center gap-2 p-2.5">
        <button type="button" aria-expanded={open} onClick={onToggle} className="flex min-w-0 flex-1 items-center gap-2.5 text-left" data-place-hub-toggle>
          <PlaceTile place={place} />
          <span className="min-w-0 flex-1">
            <span className="flex min-w-0 items-center gap-2 text-ui font-medium text-title">
              <span className="truncate">{place.name}</span>
              {place.current && <CurrentTag />}
            </span>
            <span className="flex min-w-0 items-center gap-1.5 text-caption text-subtle">
              <OnlineDot online={place.online} />
              <span className="truncate">{[hubState(place, t), !place.gone && place.pools.length > 0 && t('places.pools', { count: place.pools.length }), load].filter(Boolean).join(' · ')}</span>
            </span>
            {used && <ProfilesUsing text={used} />}
          </span>
          <ChevronDown className={cn('size-4 shrink-0 text-subtle transition', open && 'rotate-180')} />
        </button>
        {place.server && !place.server.current && <OpenButton computer={place.server} opener={opener} label={t('places.openServer')} />}
      </div>
      {open && <HubView place={place} />}
    </li>
  );
}

function HubPart({ icon: Icon, title, children }: { icon: typeof Cloud; title: string; children: React.ReactNode }) {
  return (
    <section className="grid min-w-0 gap-1.5">
      <h4 className="flex items-center gap-1.5 text-caption font-medium text-muted">
        <Icon className="size-3.5 shrink-0" />
        {title}
      </h4>
      {children}
    </section>
  );
}

const shownAgents = 8;

// HubView is what a hub has: its pools with the projects on each, the user's
// agents there, the profiles that may use it, and the account on it.
function HubView({ place }: { place: HubPlace<T.Agent> }) {
  const t = useT();
  const queryClient = useQueryClient();
  const target = useTarget();
  const local = target?.kind === 'local';
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  // Its pools' encryption is said by GET /v1/pools.
  const pools = usePools();
  const remote = useQuery({ queryKey: ['remote-status'], queryFn: () => api.remote(), enabled: local && !!place.account, refetchInterval: 10_000 });
  const [approving, setApproving] = useState<string | null>(null);
  const [listing, setListing] = useState<string | null>(null);
  const [leaving, setLeaving] = useState<T.PlacePool | null>(null);
  const [all, setAll] = useState(false);
  const logout = useMutation({
    mutationFn: (url: string) => window.agentbox.hubs.logout(url),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ['hubs'] }),
  });
  const account = place.account;
  const joined = account && remote.data?.configured && remote.data.hub === account.url;
  const agents = all ? place.agents : place.agents.slice(0, shownAgents);
  return (
    <div className="grid min-w-0 gap-4 border-t border-line-faint p-3" data-hub-view={place.name}>
      <HubPart icon={Cloud} title={t('places.hubPools')}>
        {place.pools.length === 0 && <p className="min-w-0 break-words text-caption text-subtle">{place.place?.accountHub ? place.place.error || t('places.hubNoPoolsYet') : t('places.hubNoPools')}</p>}
        {place.pools.map((pool) => {
          return (
            <div key={pool.name} className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5 rounded-md bg-surface-faint px-2.5 py-2" data-computers-hub-pool={pool.name}>
              <span className="flex min-w-0 flex-1 flex-col gap-1">
                <span className="flex min-w-0 items-baseline gap-2">
                  <span className="truncate font-mono text-ui text-primary">{pool.name}</span>
                  <span className="truncate text-caption text-subtle">{place.gone ? t('placement.gone') : pool.hubPool ? t('pools.list.hubPool', { name: pool.hubPool }) : t('pools.list.hubPoolDefault')}</span>
                </span>
                <PoolDescriptor pool={pool} />
              </span>
              {pool.fromAccount && !place.gone && <span className="shrink-0 text-caption text-subtle" data-pool-from-account>{t('accountHubs.fromAccount')}</span>}
              {!place.gone && !pool.fromAccount && (
                <Button size="sm" variant="ghost" aria-label={t('pools.disconnectLabel', { name: pool.name })} onClick={() => setLeaving(pool)} data-pool-disconnect>
                  <Unplug className="size-3.5" /> {t('pools.disconnect')}
                </Button>
              )}
              <PoolEncryption pool={pools.data?.find((p) => p.name === pool.name)} onChanged={() => poolsChanged(queryClient)} />
              {place.place && (
                <p className="flex min-w-0 basis-full flex-wrap items-center gap-x-2 text-caption text-subtle" data-pool-profiles={pool.profiles.length}>
                  <span className="min-w-0 truncate">
                    {pool.profiles.length === 0 ? t('places.noProfile') : t('places.usedByProfiles', { names: pool.profiles.map((p) => (p.default ? t('places.defaultFor', { name: p.name }) : p.name)).join(', ') })}
                  </span>
                  <button type="button" className="shrink-0 text-brand-300 hover:underline" onClick={() => openSettingsSection('profiles', 'account-profiles')}>
                    {t('places.choose')}
                  </button>
                </p>
              )}
              <PoolUsers pool={pool} projects={projects.data ?? []} />
            </div>
          );
        })}
      </HubPart>
      <HubPart icon={Bot} title={t('places.yourAgents', { count: place.agents.length })}>
        {place.agents.length === 0 ? (
          <p className="text-caption text-subtle">{t('places.noAgents')}</p>
        ) : (
          <ul className="grid min-w-0 gap-0.5" data-hub-agents={place.agents.length}>
            {agents.map((a) => (
              <li key={a.ref} className="min-w-0">
                <button type="button" onClick={() => openAgent(a.ref)} className="flex w-full min-w-0 items-center gap-2 rounded-md px-2 py-1 text-left text-ui text-secondary transition hover:bg-surface hover:text-primary" data-hub-agent={a.ref}>
                  <StatusDot state={a.state} />
                  <span className="min-w-0 flex-1 truncate">{a.title || a.name}</span>
                  <span className="max-w-[45%] shrink-0 truncate text-caption text-subtle">
                    {a.project} · {poolOf(a.placement)}
                  </span>
                </button>
              </li>
            ))}
          </ul>
        )}
        {place.agents.length > shownAgents && (
          <button type="button" className="justify-self-start text-caption text-brand-300 hover:underline" onClick={() => setAll((v) => !v)} aria-expanded={all}>
            {all ? t('pools.users.fewer') : t('pools.users.more', { count: place.agents.length - shownAgents })}
          </button>
        )}
      </HubPart>
      {!place.gone && <div className="flex min-w-0 flex-wrap items-center gap-1.5 border-t border-line-faint pt-2">
        <span className="mr-auto min-w-0 truncate px-1 text-caption text-subtle">{account ? t('places.signedInAs', { email: account.email }) : place.place?.accountHub ? t('accountHubs.onAccount', { name: place.place.accountName ?? place.name }) : t('computers.hubNotSignedIn')}</span>
        {local && place.place?.accountHub && (
          <Button size="sm" variant="ghost" onClick={() => openSettingsSection('computers', 'account-hubs')} data-hub-account-manage>
            <Settings2 className="size-3.5" /> {t('accountHubs.manage')}
          </Button>
        )}
        {local && joined && (
          <span className="inline-flex items-center gap-1.5 px-1 text-caption text-subtle">
            <OnlineDot online={remote.data?.connected} /> {t('shell.env.thisConnected')}
          </span>
        )}
        {account ? (
          <>
            <Button size="sm" variant="ghost" onClick={() => setApproving(account.url)}>
              <ShieldCheck className="size-3.5" /> {t('shell.env.approve')}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setListing(account.url)}>
              <MonitorSmartphone className="size-3.5" /> {t('shell.env.devices')}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => logout.mutate(account.url)}>
              <LogOut className="size-3.5" /> {t('shell.env.signOut')}
            </Button>
          </>
        ) : (
          <Button size="sm" variant="ghost" onClick={() => openHubSignIn(place.url)} data-computers-hub-signin-row>
            <LogIn className="size-3.5" /> {t('computers.hubSignInRow')}
          </Button>
        )}
      </div>}
      <ApproveDeviceDialog hub={approving} onClose={() => setApproving(null)} />
      <DevicesDialog hub={listing} onClose={() => setListing(null)} />
      <ConfirmDialog
        open={leaving !== null}
        onOpenChange={(open) => !open && setLeaving(null)}
        title={t('pools.disconnect.title', { name: leaving?.name ?? '' })}
        description={t('pools.disconnect.body')}
        confirmLabel={t('pools.disconnect')}
        destructive
        onConfirm={async () => {
          if (!leaving) return;
          await api.disconnectPool(leaving.name);
          toast(t('pools.disconnect.done', { name: leaving.name }));
          await poolsChanged(queryClient);
        }}
      />
    </div>
  );
}

// poolsChanged reads the pools again, and the places they are part of.
function poolsChanged(queryClient: QueryClient) {
  return Promise.all([['pools'], ['places']].map((queryKey) => queryClient.invalidateQueries({ queryKey })));
}

// ConnectHub connects a hub with a pool token and no sign-in, as `agentbox
// pool connect <name> <hub URL> --token` does; disconnecting is in the hub's
// view.
export function ConnectHub() {
  const queryClient = useQueryClient();
  return <ConnectPool onConnected={() => poolsChanged(queryClient)} />;
}
