import { useMutation, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, ChevronsUpDown, Cloud, Unplug, Laptop, LoaderCircle, LogIn, LogOut, Monitor, MonitorSmartphone, Plus, Server, Settings2, ShieldCheck } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { toast } from 'sonner';
import type { EnvironmentTarget, HubAccount } from '../../preload';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { currentComputer, hostOf, listComputers, showComputers, type Computer } from '../lib/computers';
import { formatDate, t, useT } from '../lib/i18n';
import { hubRows } from '../lib/placement';
import type { SettingGroup } from '../lib/settingsSearch';
import { cn, errorMessage } from '../lib/utils';
import { appsGroups } from './AppsSettings';
import { ConfirmDialog } from './ConfirmDialog';
import { ConnectAccount, ConnectApproval, openHubSignIn, useConnect } from './ConnectSettings';
import { ApproveDeviceDialog, DevicesDialog } from './HubDialogs';
import { PairedPhones, PhoneChat, PhoneTunnel } from './PhoneSettings';
import { ConnectPool, PoolDescriptor, PoolUsers } from './PoolSettings';
import { openSettingsSection } from './SettingsPage';
import { SharePair, ShareSelf } from './ShareSettings';
import { Button } from './ui/button';
import { Tip } from './ui/tooltip';
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from './ui/menu';
import { SettingNote, SettingRow } from './ui/settings';

// Settings → Places' sections, and the computers in its list (Places.tsx):
// every AgentBox computer this app reaches (lib/computers.ts), how it is
// opened, and the ways to add one.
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

// The Connect machine this computer is, kept from the last time this window
// managed it: on a Connect computer, the account's list has this one in it,
// and the "this" row stands for it.
const thisMachineKey = 'agentbox.connect.thisMachine';

// useComputers reads every source the list is made of. Connect's computers
// and this computer's name come from this computer's daemon, so only while
// this window manages it; on a Connect computer, the account's computers come
// from that one's daemon (the same account).
export function useComputers(): { computers: Computer[]; hubs: HubAccount[]; reached: Record<string, boolean | undefined>; thisMachineId?: string; loading: boolean } {
  const web = useWeb();
  const target = useTarget();
  const local = !web && target?.kind === 'local';
  const onConnect = !web && target?.kind === 'connect';
  const hubs = useQuery({ queryKey: ['hubs'], queryFn: () => window.agentbox.hubs.list(), staleTime: Infinity });
  const environments = useQueries({
    queries: (hubs.data ?? []).map((hub) => ({
      queryKey: ['hub-environments', hub.url],
      queryFn: () => window.agentbox.hubs.environments(hub.url),
      refetchInterval: 10_000,
    })),
  });
  const connect = useQuery({ queryKey: ['connect'], queryFn: api.connect, enabled: local || onConnect });
  const machines = useQuery({ queryKey: ['connect-machines'], queryFn: api.connectMachines, enabled: (local || onConnect) && !!connect.data?.linked, refetchInterval: 30_000 });
  const share = useQuery({ queryKey: ['share'], queryFn: api.share, enabled: local, staleTime: 60_000 });
  const thisMachine = local ? connect.data?.machineId : onConnect ? (localStorage.getItem(thisMachineKey) ?? undefined) : undefined;
  useEffect(() => {
    if (local && connect.data?.machineId) localStorage.setItem(thisMachineKey, connect.data.machineId);
  }, [local, connect.data?.machineId]);
  const computers = listComputers({
    web,
    target,
    thisName: share.data?.name,
    connect: local || onConnect ? connect.data : undefined,
    connectMachines: machines.data?.machines,
    thisMachineId: thisMachine,
    hubs: (hubs.data ?? []).map((hub, i) => ({ url: hub.url, environments: environments[i]?.data })),
  });
  // reached: whether each hub answered the last time it was asked.
  const reached = Object.fromEntries((hubs.data ?? []).map((hub, i) => [hub.url, environments[i]?.isError ? false : environments[i]?.data ? true : undefined]));
  return { computers, hubs: hubs.data ?? [], reached, thisMachineId: thisMachine, loading: !target || hubs.isPending };
}

// useShowComputers: whether there is another computer than this one to show
// (showComputers), for the switcher and the "on <computer>" badges.
export function useShowComputers(): boolean {
  return showComputers(useComputers().computers);
}

// useOpenComputer moves this window to another computer: one reached through
// a hub, or one of the Connect account's, reached through this computer's
// daemon (main/connection.ts), once that daemon has opened it. A Connect
// computer that requires approval answers with a code; it is asked again
// every few seconds until someone approves it there.
export function useOpenComputer() {
  const t = useT();
  const target = useTarget();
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
      await window.agentbox.target.set({ kind: 'connect', machineId: c.connectId, environmentName: c.name });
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
    // Only this computer's daemon opens a Connect computer: from another one,
    // the window comes back here first.
    if (c.kind === 'connect') return void (target?.kind === 'local' ? openConnect(c) : window.agentbox.target.set({ kind: 'local' }).then(() => openConnect(c)));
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

// switcherLine is routeLine for the switcher's narrow rows: a Connect computer's
// address is long and says nothing the row doesn't (it is in the tooltip), so
// it is "Through Connect", or "Offline" when it isn't there.
export function switcherLine(c: Computer, tr: typeof t = t): string {
  if (c.route !== 'connect') return routeLine(c, tr);
  return c.online === false ? tr('computers.route.offline') : tr('computers.route.throughConnect');
}

// routeTitle is the tooltip on that line: the full address.
export function routeTitle(c: Computer, tr: typeof t = t): string {
  return routeLine(c, tr);
}

export function statusLine(c: Computer, tr: typeof t): string {
  if (c.online) return tr('shell.env.online');
  if (c.online === undefined) return tr('computers.unknown');
  return c.lastSeen ? tr('connect.machineSeen', { date: formatDate(c.lastSeen) }) : tr('shell.env.offline');
}

// computersGroups is Settings → Places. local: the window manages this
// computer, so what belongs to it (its name, phones, Connect, apps) is here;
// on another computer, only the list and the hubs are.
// server: the window is on an AgentBox server, whose phones pair through its
// hub: the phone entries are there, without a tunnel to run.
export function computersGroups(local: boolean, server = false): SettingGroup[] {
  const phones = local || server;
  const list: SettingGroup = {
    id: 'computers',
    title: t('places.title'),
    entries: [
      {
        id: 'computers-list',
        label: t('places.listLabel'),
        description: t('places.listDescription'),
        keywords: t('computers.listKeywords'),
        render: () => <PlaceList />,
      },
    ],
  };
  const add: SettingGroup = {
    id: 'computers-add',
    title: t('places.addTitle'),
    description: t('places.addDescription'),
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
        id: 'computers-token-hub',
        label: t('computers.tokenTitle'),
        description: t('computers.tokenDescription'),
        keywords: t('computers.tokenKeywords'),
        render: () => <ConnectHub />,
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
