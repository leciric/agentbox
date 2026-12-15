import { useMutation, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, ChevronsUpDown, Cloud, Laptop, Link2, LoaderCircle, LogIn, LogOut, Monitor, MonitorSmartphone, Plus, Server, Settings2, ShieldCheck } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { toast } from 'sonner';
import type { EnvironmentTarget, HubAccount } from '../../preload';
import { api } from '../lib/api';
import { currentComputer, hostOf, listComputers, type Computer } from '../lib/computers';
import { formatDate, t, useT } from '../lib/i18n';
import { poolsOnHub } from '../lib/placement';
import type { SettingGroup } from '../lib/settingsSearch';
import { cn, errorMessage } from '../lib/utils';
import { appsGroups } from './AppsSettings';
import { ConnectAccount, ConnectApproval, useConnect } from './ConnectSettings';
import { ApproveDeviceDialog, ConnectHubDialog, ConnectThisDialog, DevicesDialog } from './HubDialogs';
import { PairedPhones, PhoneChat, PhoneTunnel } from './PhoneSettings';
import { openSettingsSection } from './SettingsPage';
import { SharePair, ShareSelf } from './ShareSettings';
import { Button } from './ui/button';
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from './ui/menu';
import { SettingNote, SettingRow } from './ui/settings';

// Settings → Computers and the computer switcher: every AgentBox computer
// this app reaches, in one list (lib/computers.ts), and the ways to add one.
// It took the place of the Phone, Connect, Other apps and the pairing parts of
// Other AgentBoxes: a phone is a client of a computer, so pairing one is here
// too, and remote MCP's apps are clients of this computer, under it.

// isLocalApp: the desktop app (not a browser), managing this computer.
function useWeb() {
  return 'web' in window.agentbox;
}

export function useTarget() {
  const queryClient = useQueryClient();
  const target = useQuery({ queryKey: ['target'], queryFn: () => window.agentbox.target.get(), staleTime: Infinity });
  useEffect(() => window.agentbox.target.onChange((next) => queryClient.setQueryData(['target'], next)), [queryClient]);
  return target.data;
}

// useComputers reads every source the list is made of. Connect's computers
// and this computer's name come from this computer's daemon, so only while
// this window manages it.
export function useComputers(): { computers: Computer[]; hubs: HubAccount[]; loading: boolean } {
  const web = useWeb();
  const target = useTarget();
  const local = !web && target?.kind === 'local';
  const hubs = useQuery({ queryKey: ['hubs'], queryFn: () => window.agentbox.hubs.list(), staleTime: Infinity });
  const environments = useQueries({
    queries: (hubs.data ?? []).map((hub) => ({
      queryKey: ['hub-environments', hub.url],
      queryFn: () => window.agentbox.hubs.environments(hub.url),
      refetchInterval: 10_000,
    })),
  });
  const connect = useQuery({ queryKey: ['connect'], queryFn: api.connect, enabled: local });
  const machines = useQuery({ queryKey: ['connect-machines'], queryFn: api.connectMachines, enabled: local && !!connect.data?.linked, refetchInterval: 30_000 });
  const share = useQuery({ queryKey: ['share'], queryFn: api.share, enabled: local, staleTime: 60_000 });
  // The desktop app's saved computers and their routes; a browser has none.
  const saved = useQuery({ queryKey: ['saved-computers'], queryFn: () => window.agentbox.computers.list(), enabled: !web, refetchInterval: 5_000 });
  const computers = listComputers({
    web,
    target,
    thisName: share.data?.name,
    connect: local ? connect.data : undefined,
    connectMachines: machines.data?.machines,
    saved: saved.data,
    hubs: (hubs.data ?? []).map((hub, i) => ({ url: hub.url, environments: environments[i]?.data })),
  });
  return { computers, hubs: hubs.data ?? [], loading: !target || hubs.isPending };
}

// useOpenComputer moves this window to a computer reached through a hub, or
// opens a Connect computer in a window of its own (main/connectwindow.ts).
// A Connect computer that requires approval answers with a code; it is asked
// again every few seconds until someone approves it there.
export function useOpenComputer() {
  const t = useT();
  const [waiting, setWaiting] = useState<Record<string, string>>({});
  const [opening, setOpening] = useState<string>();
  const select = useMutation({
    mutationFn: (next: EnvironmentTarget) => window.agentbox.target.set(next),
    onError: (err) => toast(t('computers.switchFailed'), { description: errorMessage(err) }),
  });
  const pending = useRef<Record<string, Computer>>({});
  const openConnect = async (c: Computer, quiet = false) => {
    if (!c.connectId) return;
    if (!quiet) setOpening(c.key);
    try {
      const out = await api.openConnectMachine(c.connectId);
      if (out.approvalCode) {
        pending.current[c.key] = c;
        setWaiting((w) => ({ ...w, [c.key]: out.approvalCode! }));
        if (!quiet) toast(t('computers.approveFirst', { name: c.name, code: out.approvalCode }));
        return;
      }
      delete pending.current[c.key];
      setWaiting((w) => {
        const rest = { ...w };
        delete rest[c.key];
        return rest;
      });
      if (out.url && out.token) await window.agentbox.openConnectMachine(out.url, out.token, c.name, c.connectId);
    } catch (err) {
      if (!quiet) toast.error(t('connect.openFailed', { name: c.name }), { description: errorMessage(err) });
    } finally {
      if (!quiet) setOpening(undefined);
    }
  };
  const waitingKeys = Object.keys(waiting).join(',');
  useEffect(() => {
    if (!waitingKeys) return;
    const id = setInterval(() => {
      for (const c of Object.values(pending.current)) void openConnect(c, true);
    }, 4000);
    return () => clearInterval(id);
    // oxlint-disable-next-line react/exhaustive-deps -- openConnect reads fresh state each tick
  }, [waitingKeys]);
  const open = (c: Computer) => {
    if (c.current) return;
    if (c.kind === 'this') return select.mutate({ kind: 'local' });
    if (c.kind === 'connect') return void openConnect(c);
    if (c.hub && c.environmentId) select.mutate({ kind: 'hub', hub: c.hub, environmentId: c.environmentId, environmentName: c.name });
  };
  return { open, opening, waiting };
}

const kindIcon = { this: Laptop, connect: Monitor, hub: Server, server: Cloud } as const;

export function ComputerIcon({ computer, className }: { computer: Computer; className?: string }) {
  const Icon = kindIcon[computer.kind];
  return <Icon className={className} />;
}

export function OnlineDot({ online }: { online?: boolean }) {
  const t = useT();
  return (
    <span
      className={cn('size-2 shrink-0 rounded-full', online ? 'bg-emerald-400' : online === false ? 'bg-faint' : 'bg-line-strong')}
      aria-label={online ? t('shell.env.online') : t('shell.env.offline')}
    />
  );
}

export function computerName(c: Computer, tr: typeof t = t): string {
  if (c.kind === 'this') return c.name || tr('computers.thisComputer');
  return c.name;
}

// routeLine is the detail under a computer's name: how the app reaches it.
export function routeLine(c: Computer, tr: typeof t = t): string {
  switch (c.route) {
    case 'local':
      return tr('computers.route.local');
    case 'lan':
    case 'tunnel':
      return tr('computers.reachedOver', { route: tr(`computers.route.${c.route}`), host: c.via ?? '' });
    case 'connect':
      return c.via ? tr('computers.route.connectVia', { host: c.via }) : tr('computers.route.connect');
    case 'hub':
      return c.kind === 'server' ? tr('computers.route.serverVia', { host: c.via ?? '' }) : tr('computers.route.hubVia', { host: c.via ?? '' });
  }
}

function statusLine(c: Computer, tr: typeof t): string {
  if (c.online) return tr('shell.env.online');
  if (c.online === undefined) return tr('computers.unknown');
  return c.lastSeen ? tr('connect.machineSeen', { date: formatDate(c.lastSeen) }) : tr('shell.env.offline');
}

// ComputerSwitcher picks the computer this window manages, from the same list
// Settings → Computers shows. compact is the sidebar's: one line.
export function ComputerSwitcher({ compact = false }: { compact?: boolean }) {
  const t = useT();
  const { computers, hubs } = useComputers();
  const { open, opening } = useOpenComputer();
  const current = currentComputer(computers);
  const [connecting, setConnecting] = useState(false);
  const web = useWeb();
  return (
    <>
      <Menu>
        <MenuTrigger asChild>
          <button
            type="button"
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
              <span className="block truncate text-caption text-subtle">{current ? routeLine(current, t) : t('common.loading')}</span>
            </span>
            {current && current.kind !== 'this' && <OnlineDot online={current.online} />}
            <ChevronsUpDown className="size-3.5 shrink-0 text-subtle" />
          </button>
        </MenuTrigger>
        <MenuContent align="start" className="w-[280px]">
          <MenuLabel>{t('computers.title')}</MenuLabel>
          {computers.map((c) => (
            <MenuItem
              key={c.key}
              icon={kindIcon[c.kind]}
              data-computer-option={c.key}
              data-online={c.online}
              disabled={opening === c.key}
              onSelect={() => open(c)}
              hint={c.current ? <Check className="size-3.5 text-brand-300" /> : opening === c.key ? <LoaderCircle className="size-3.5 animate-spin" /> : <OnlineDot online={c.online} />}
            >
              <span className="flex min-w-0 flex-col">
                <span className="truncate">{computerName(c, t)}</span>
                <span className="truncate text-caption text-subtle">{routeLine(c, t)}</span>
              </span>
            </MenuItem>
          ))}
          <MenuSeparator />
          {web ? (
            hubs.length === 0 && <div className="px-2.5 py-1.5 text-xs text-subtle">{t('computers.none')}</div>
          ) : (
            <>
              <MenuItem icon={Plus} data-computer-add onSelect={() => openSettingsSection('computers')}>
                {t('computers.add')}
              </MenuItem>
              <MenuItem icon={LogIn} onSelect={() => setConnecting(true)}>
                {t('shell.env.connect')}
              </MenuItem>
              <MenuItem icon={Settings2} data-computer-manage onSelect={() => openSettingsSection('computers')}>
                {t('computers.manage')}
              </MenuItem>
            </>
          )}
        </MenuContent>
      </Menu>
      <ConnectHubDialog open={connecting} onOpenChange={setConnecting} />
    </>
  );
}

// ComputerList is Settings → Computers' list: each computer with its state,
// its route, and the button that opens it.
function ComputerList() {
  const t = useT();
  const { computers } = useComputers();
  const { open, opening, waiting } = useOpenComputer();
  const connect = useConnect();
  const web = useWeb();
  return (
    <SettingRow label={t('computers.listLabel')} description={t('computers.listDescription')}>
      <ul className="grid gap-2" data-computers>
        {computers.map((c) => {
          const code = waiting[c.key] || c.approvalCode;
          return (
            <li key={c.key} className="flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-line p-2.5" data-computer={c.key} data-computer-kind={c.kind}>
              <div className="flex min-w-0 flex-1 items-center gap-2.5">
                <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-surface text-tertiary ring-1 ring-inset ring-line">
                  <ComputerIcon computer={c} className="size-4" />
                </span>
                <div className="min-w-0">
                  <p className="flex min-w-0 items-center gap-2 text-ui font-medium text-title">
                    <span className="truncate">{computerName(c, t)}</span>
                    {c.current && <span className="shrink-0 rounded-full bg-brand-500/15 px-1.5 py-px text-micro font-medium text-brand-300">{t('computers.current')}</span>}
                    {c.kind === 'server' && c.name !== t('computers.server') && <span className="shrink-0 rounded-full bg-surface-strong px-1.5 py-px text-micro text-tertiary">{t('computers.server')}</span>}
                  </p>
                  {code ? (
                    <p className="text-caption text-amber-300">
                      {t.rich('computers.approve', { code: (v) => <span className="font-mono font-semibold text-title">{v}</span>, value: code })}
                    </p>
                  ) : (
                    <p className="flex min-w-0 items-center gap-1.5 text-caption text-subtle">
                      <OnlineDot online={c.online} />
                      <span className="truncate">
                        {statusLine(c, t)} · {routeLine(c, t)}
                      </span>
                    </p>
                  )}
                </div>
              </div>
              {!c.current && (
                <Button size="sm" variant="secondary" disabled={opening === c.key} onClick={() => open(c)} data-computer-open={c.key}>
                  {opening === c.key && <LoaderCircle className="size-3.5 animate-spin" />}
                  {c.kind === 'connect' ? t('connect.machineOpen') : t('computers.switch')}
                </Button>
              )}
            </li>
          );
        })}
      </ul>
      {!web && connect.data && !connect.data.linked && <SettingNote>{t('computers.connectHint')}</SettingNote>}
    </SettingRow>
  );
}

// HubAccounts: the hubs this app signed in to, each with what can be done
// there: approve a device, list the devices, connect this computer to it, sign
// out. Signing in to another one adds its computers to the list.
function HubAccounts() {
  const t = useT();
  const queryClient = useQueryClient();
  const target = useTarget();
  const local = target?.kind === 'local';
  const hubs = useQuery({ queryKey: ['hubs'], queryFn: () => window.agentbox.hubs.list(), staleTime: Infinity });
  const pools = useQuery({ queryKey: ['pools'], queryFn: api.pools, enabled: (hubs.data?.length ?? 0) > 0 });
  const remote = useQuery({ queryKey: ['remote-status'], queryFn: () => api.remote(), enabled: local && (hubs.data?.length ?? 0) > 0, refetchInterval: 10_000 });
  const [connecting, setConnecting] = useState(false);
  const [approving, setApproving] = useState<string | null>(null);
  const [listing, setListing] = useState<string | null>(null);
  const [connectingThis, setConnectingThis] = useState<string | null>(null);
  const logout = useMutation({
    mutationFn: (url: string) => window.agentbox.hubs.logout(url),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ['hubs'] }),
  });
  return (
    <SettingRow
      label={t('computers.hubLabel')}
      description={t('computers.hubDescription')}
      control={
        <Button size="sm" variant="secondary" onClick={() => setConnecting(true)} data-computers-hub-signin>
          <LogIn className="size-3.5" /> {t('computers.hubSignIn')}
        </Button>
      }
    >
      {!!hubs.data?.length && (
        <ul className="grid gap-2" data-computers-hubs>
          {hubs.data.map((hub) => {
            const onPools = poolsOnHub(hub.url, pools.data);
            const joined = remote.data?.configured && remote.data.hub === hub.url;
            return (
              <li key={hub.url} className="grid gap-2 rounded-lg border border-line p-2.5" data-computers-hub={hub.url}>
                <div className="flex min-w-0 items-center gap-2.5">
                  <Server className="size-4 shrink-0 text-tertiary" />
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-ui font-medium text-title">{hostOf(hub.url)}</p>
                    <p className="truncate text-caption text-subtle">
                      {hub.email}
                      {onPools.length > 0 && ` · ${t('computers.hubPools', { pools: onPools.join(', '), count: onPools.length })}`}
                    </p>
                  </div>
                </div>
                <div className="flex flex-wrap gap-1.5">
                  {local &&
                    (joined ? (
                      <span className="inline-flex items-center gap-1.5 px-1 text-caption text-subtle">
                        <OnlineDot online={remote.data?.connected} /> {t('shell.env.thisConnected')}
                      </span>
                    ) : (
                      <Button size="sm" variant="ghost" onClick={() => setConnectingThis(hub.url)}>
                        <Link2 className="size-3.5" /> {t('shell.env.connectThis')}
                      </Button>
                    ))}
                  <Button size="sm" variant="ghost" onClick={() => setApproving(hub.url)}>
                    <ShieldCheck className="size-3.5" /> {t('shell.env.approve')}
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setListing(hub.url)}>
                    <MonitorSmartphone className="size-3.5" /> {t('shell.env.devices')}
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => logout.mutate(hub.url)}>
                    <LogOut className="size-3.5" /> {t('shell.env.signOut')}
                  </Button>
                </div>
              </li>
            );
          })}
        </ul>
      )}
      <ConnectHubDialog open={connecting} onOpenChange={setConnecting} />
      <ApproveDeviceDialog hub={approving} onClose={() => setApproving(null)} />
      <DevicesDialog hub={listing} onClose={() => setListing(null)} />
      <ConnectThisDialog hub={connectingThis} onClose={() => setConnectingThis(null)} />
    </SettingRow>
  );
}

// computersGroups is Settings → Computers. local: the window manages this
// computer, so what belongs to it (its name, phones, Connect, apps) is here;
// on another computer, only the list and the hubs are.
// server: the window is on an AgentBox server, whose phones pair through its
// hub: the phone entries are there, without a tunnel to run.
export function computersGroups(local: boolean, server = false): SettingGroup[] {
  const phones = local || server;
  const list: SettingGroup = {
    id: 'computers',
    title: t('computers.title'),
    entries: [
      {
        id: 'computers-list',
        label: t('computers.listLabel'),
        description: t('computers.listDescription'),
        keywords: t('computers.listKeywords'),
        render: () => <ComputerList />,
      },
    ],
  };
  const add: SettingGroup = {
    id: 'computers-add',
    title: t('computers.addTitle'),
    description: t('computers.addDescription'),
    entries: [
      ...(local
        ? [
            {
              id: 'connect-account',
              label: t('connect.accountLabel'),
              keywords: t('connect.keywords'),
              render: () => <ConnectAccount />,
            },
          ]
        : []),
      {
        id: 'computers-hubs',
        label: t('computers.hubLabel'),
        description: t('computers.hubDescription'),
        keywords: t('computers.hubKeywords'),
        render: () => <HubAccounts />,
      },
      ...(phones
        ? [
            {
              id: 'phone-chat',
              label: t('defaults.phone.chatLabel'),
              description: server ? t('defaults.phone.serverChatDescription') : undefined,
              keywords: t('defaults.phone.chatKeywords'),
              render: () => <PhoneChat server={server} />,
            },
          ]
        : []),
      ...(local
        ? [
            {
              id: 'share-pair',
              label: t('share.pair.title'),
              description: t('share.pair.giveText'),
              keywords: t('peers.peersKeywords'),
              render: () => <SharePair />,
            },
          ]
        : []),
    ],
  };
  if (!local) {
    if (!server) return [list, add];
    const paired: SettingGroup = {
      id: 'computers-this',
      title: t('computers.thisTitle'),
      description: t('computers.thisDescription'),
      entries: [
        {
          id: 'phones',
          label: t('defaults.phone.pairedLabel'),
          keywords: t('defaults.phone.pairedKeywords'),
          render: () => <PairedPhones />,
        },
      ],
    };
    return [list, add, paired];
  }
  const self: SettingGroup = {
    id: 'computers-this',
    title: t('computers.thisTitle'),
    description: t('computers.thisDescription'),
    entries: [
      {
        id: 'share-self',
        label: t('share.self.heading'),
        description: t('peers.slotsDetails'),
        keywords: t('share.self.keywords'),
        render: () => <ShareSelf />,
      },
      {
        id: 'connect-approval',
        label: t('connect.approvalLabel'),
        keywords: t('connect.approvalKeywords'),
        render: () => <ConnectApproval />,
      },
      {
        id: 'phone-tunnel',
        label: t('defaults.phone.tunnelLabel'),
        keywords: t('defaults.phone.tunnelKeywords'),
        render: () => <PhoneTunnel />,
      },
      {
        id: 'phones',
        label: t('defaults.phone.pairedLabel'),
        keywords: t('defaults.phone.pairedKeywords'),
        render: () => <PairedPhones />,
      },
    ],
  };
  return [list, add, self, ...appsGroups()];
}
