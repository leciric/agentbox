import { useMutation, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, ChevronsUpDown, Cloud, Laptop, LoaderCircle, LogIn, LogOut, MonitorSmartphone, Server, ShieldCheck } from 'lucide-react';
import { Fragment, useEffect, useState } from 'react';
import { toast } from 'sonner';
import type { EnvironmentTarget } from '../../preload';
import type { HubDevice, HubPairingInfo, RemoteStatus } from '../../shared/api';
import { api } from '../lib/api';
import { poolsOnHub } from '../lib/placement';
import { useT } from '../lib/i18n';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { openSettingsSection } from './SettingsPage';
import { Button } from './ui/button';
import { Notice } from './ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from './ui/dialog';
import { Field, Input } from './ui/input';
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from './ui/menu';

function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

function OnlineDot({ online }: { online?: boolean }) {
  const t = useT();
  return <span className={cn('size-2 shrink-0 rounded-full', online ? 'bg-emerald-400' : 'bg-faint')} aria-label={online ? t('shell.env.online') : t('shell.env.offline')} />;
}

// EnvironmentSwitcher picks what the app manages: this machine, or an
// environment on a hub this app is connected to. Connecting is pairing: the
// app asks the hub, and a device already connected approves it; a hub's
// setup link connects at once. From here the app approves other devices, lists
// and revokes them, and connects this machine's AgentBox to a hub in one click.
export function EnvironmentSwitcher() {
  const t = useT();
  // In a browser the hub serving the page is the only hub, and there's no machine of your own to manage.
  const web = 'web' in window.agentbox;
  const queryClient = useQueryClient();
  const target = useQuery({ queryKey: ['target'], queryFn: () => window.agentbox.target.get(), staleTime: Infinity });
  const hubs = useQuery({ queryKey: ['hubs'], queryFn: () => window.agentbox.hubs.list(), staleTime: Infinity });
  const environments = useQueries({
    queries: (hubs.data ?? []).map((hub) => ({
      queryKey: ['hub-environments', hub.url],
      queryFn: () => window.agentbox.hubs.environments(hub.url),
      refetchInterval: 10_000,
    })),
  });
  const [approving, setApproving] = useState<string | null>(null);
  const [listing, setListing] = useState<string | null>(null);

  useEffect(() => window.agentbox.target.onChange((t) => queryClient.setQueryData(['target'], t)), [queryClient]);

  const select = useMutation({
    mutationFn: (next: EnvironmentTarget) => window.agentbox.target.set(next),
    onError: (err) => toast(t('shell.env.switchFailed'), { description: errorMessage(err) }),
  });
  const logout = useMutation({
    mutationFn: (url: string) => window.agentbox.hubs.logout(url),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ['hubs'] }),
  });

  const current = target.data;
  const remote = current?.kind === 'hub';
  const hubIndex = remote ? (hubs.data ?? []).findIndex((h) => h.url === current.hub) : -1;
  const currentEnvironment = hubIndex >= 0 ? environments[hubIndex]?.data?.find((e) => e.id === current?.environmentId) : undefined;
  // This machine's own connection to a hub, which only the app managing it
  // can change.
  const local = !web && current?.kind === 'local';
  // A hub with no environment is often only a pool's (Settings → General →
  // Pools): it is listed as that, not as an AgentBox to manage.
  const pools = useQuery({ queryKey: ['pools'], queryFn: api.pools, enabled: !web && (hubs.data?.length ?? 0) > 0 });
  const remoteStatus = useQuery({ queryKey: ['remote-status'], queryFn: () => api.remote(), enabled: local && (hubs.data?.length ?? 0) > 0, refetchInterval: 10_000 });

  return (
    <>
      <Menu>
        <MenuTrigger asChild>
          <button
            data-environment-switcher={remote ? current.environmentName : 'local'}
            className="flex w-full items-center gap-2.5 rounded-xl border border-line bg-surface-faint px-2.5 py-2 text-left transition hover:border-line-vivid hover:bg-surface"
          >
            <span className="flex size-7 shrink-0 items-center justify-center rounded-lg bg-surface text-tertiary ring-1 ring-inset ring-line">
              {remote ? <Server className="size-3.5" /> : <Laptop className="size-3.5" />}
            </span>
            <span className="min-w-0 flex-1">
              <span className="block truncate text-ui font-medium text-primary">{remote ? current.environmentName : t('shell.env.thisMachine')}</span>
              <span className="block truncate text-caption text-subtle">{remote ? hostOf(current.hub ?? '') : t('shell.env.local')}</span>
            </span>
            {remote && <OnlineDot online={currentEnvironment?.online} />}
            <ChevronsUpDown className="size-3.5 shrink-0 text-subtle" />
          </button>
        </MenuTrigger>
        <MenuContent align="start" className="w-[256px]">
          <MenuLabel>{t('shell.env.environments')}</MenuLabel>
          {!web && (
            <MenuItem icon={Laptop} data-environment-option="local" onSelect={() => select.mutate({ kind: 'local' })} hint={!remote ? <Check className="size-3.5 text-brand-300" /> : t('shell.env.local')}>
              {t('shell.env.thisMachine')}
            </MenuItem>
          )}
          {hubs.data?.map((hub, i) => {
            const empty = environments[i]?.data?.length === 0;
            const onPools = poolsOnHub(hub.url, pools.data);
            if (empty) {
              // Nothing to manage on it: one line says what it is, and this
              // machine can still become its first environment.
              return (
                <Fragment key={hub.url}>
                  {(!web || i > 0) && <MenuSeparator />}
                  <MenuLabel>
                    <span className="flex min-w-0 items-center gap-1.5" data-hub-no-environments={onPools.length ? 'pool' : 'empty'}>
                      {onPools.length > 0 && <Cloud className="size-3 shrink-0" />}
                      <span className="truncate">{hostOf(hub.url)}</span>
                    </span>
                  </MenuLabel>
                  <div className="px-2.5 pb-1.5 text-xs leading-snug text-subtle">{onPools.length > 0 ? t('shell.env.poolHub', { pools: onPools.join(', '), count: onPools.length }) : t('shell.env.none')}</div>
                  {local && <ConnectThisItem hub={hub.url} status={remoteStatus.data} />}
                  <MenuItem icon={LogOut} onSelect={() => logout.mutate(hub.url)} hint={hub.email}>
                    {t('shell.env.signOut')}
                  </MenuItem>
                </Fragment>
              );
            }
            return (
            <Fragment key={hub.url}>
              {(!web || i > 0) && <MenuSeparator />}
              <MenuLabel>{hostOf(hub.url)}</MenuLabel>
              {environments[i]?.isPending && <div className="px-2.5 py-1.5 text-xs text-subtle">{t('common.loading')}</div>}
              {environments[i]?.error && <div className="px-2.5 py-1.5 text-xs text-rose-300">{errorMessage(environments[i].error)}</div>}
              {environments[i]?.data?.map((env) => {
                const selected = remote && current.hub === hub.url && current.environmentId === env.id;
                return (
                  <MenuItem
                    key={env.id}
                    icon={Server}
                    data-environment-option={env.name}
                    data-online={env.online}
                    onSelect={() => select.mutate({ kind: 'hub', hub: hub.url, environmentId: env.id, environmentName: env.name })}
                    hint={selected ? <Check className="size-3.5 text-brand-300" /> : <OnlineDot online={env.online} />}
                  >
                    <span className="flex flex-col">
                      <span>{env.name}</span>
                      <span className="text-caption text-subtle">{env.online ? `${t('shell.env.online')}${env.hostname ? ` · ${env.hostname}` : ''}` : t('shell.env.offline')}</span>
                    </span>
                  </MenuItem>
                );
              })}
              {local && <ConnectThisItem hub={hub.url} status={remoteStatus.data} />}
              <MenuItem icon={ShieldCheck} data-hub-approve onSelect={() => setApproving(hub.url)}>
                {t('shell.env.approve')}
              </MenuItem>
              <MenuItem icon={MonitorSmartphone} data-hub-devices onSelect={() => setListing(hub.url)}>
                {t('shell.env.devices')}
              </MenuItem>
              <MenuItem icon={LogOut} onSelect={() => logout.mutate(hub.url)} hint={hub.email}>
                {t('shell.env.signOut')}
              </MenuItem>
            </Fragment>
            );
          })}
          {!web && (
            <>
              <MenuSeparator />
              {/* A hub signs in as AgentBox Connect does: in Settings → Connect. */}
              <MenuItem icon={LogIn} data-hub-sign-in onSelect={() => openSettingsSection('connect')}>
                {t('shell.env.connect')}
              </MenuItem>
            </>
          )}
        </MenuContent>
      </Menu>
      <ApproveDeviceDialog hub={approving} onClose={() => setApproving(null)} />
      <DevicesDialog hub={listing} onClose={() => setListing(null)} />
    </>
  );
}

// ConnectThisItem says the AgentBox this app manages is connected to the hub
// as an environment, as it was before hubs signed computers in through
// AgentBox Connect (Settings → Connect), which replaced connecting it here.
function ConnectThisItem({ hub, status }: { hub: string; status?: RemoteStatus }) {
  const t = useT();
  if (status?.configured && status.hub === hub) {
    return (
      <MenuItem icon={Laptop} disabled data-hub-connected-this hint={<OnlineDot online={status.connected} />}>
        {t('shell.env.thisConnected')}
      </MenuItem>
    );
  }
  return null;
}


// PairingDetails says what a pairing would connect, for whoever approves it.
function PairingDetails({ info }: { info: HubPairingInfo }) {
  const t = useT();
  const environment = info.kind === 'environment';
  const rows: [string, string][] = [
    [t('shell.env.code'), info.code],
    [t('shell.env.what'), environment ? t('shell.env.whatEnvironment', { name: info.name ?? '' }) : t('shell.env.whatDevice', { label: info.label })],
  ];
  if (info.hostname) rows.push([t('shell.env.machine'), info.hostname]);
  if (info.version) rows.push([t('shell.env.agentboxVersion'), info.version]);
  if (info.address) rows.push([t('shell.env.from'), info.address]);
  return (
    <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1.5 rounded-xl border border-line bg-surface-faint px-4 py-3 text-ui" data-hub-pairing-info>
      {rows.map(([k, v]) => (
        <Fragment key={k}>
          <dt className="text-subtle">{k}</dt>
          <dd className="min-w-0 break-words text-primary">{v}</dd>
        </Fragment>
      ))}
    </dl>
  );
}

// ApproveDeviceDialog approves a device or an environment asking to connect
// to a hub, by the code it shows.
function ApproveDeviceDialog({ hub, onClose }: { hub: string | null; onClose: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [code, setCode] = useState('');
  const lookup = useMutation({ mutationFn: () => window.agentbox.hubs.pairing(hub ?? '', code.trim()) });
  const decide = useMutation({
    mutationFn: (approve: boolean) => window.agentbox.hubs.decide(hub ?? '', lookup.data?.code ?? '', approve),
    onSuccess: (info, approve) => {
      void queryClient.invalidateQueries({ queryKey: ['hub-environments', hub] });
      toast(approve ? t('shell.env.approved', { what: info.kind === 'environment' ? (info.name ?? '') : info.label }) : t('shell.env.denied'));
      onClose();
    },
  });

  useEffect(() => {
    if (hub === null) return;
    setCode('');
    lookup.reset();
    decide.reset();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hub]);

  const error = lookup.error ?? decide.error;
  return (
    <Dialog open={hub !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('shell.env.approveTitle')}</DialogTitle>
          <DialogDescription>{lookup.data ? t('shell.env.approveCheck') : t('shell.env.approveBody', { host: hostOf(hub ?? '') })}</DialogDescription>
        </DialogHeader>
        {!lookup.data ? (
          <form
            className="grid gap-4"
            onSubmit={(event) => {
              event.preventDefault();
              lookup.mutate();
            }}
          >
            <Field label={t('shell.env.code')} htmlFor="pairing-code">
              <Input
                id="pairing-code"
                autoFocus
                autoComplete="off"
                spellCheck={false}
                className="font-mono text-heading"
                placeholder="BCDF-GHJK"
                value={code}
                onChange={(event) => setCode(event.target.value)}
              />
            </Field>
            {error && <Notice>{errorMessage(error)}</Notice>}
            <DialogFooter>
              <Button variant="ghost" onClick={onClose}>
                {t('common.cancel')}
              </Button>
              <Button type="submit" variant="primary" disabled={code.replace(/[^a-z]/gi, '').length !== 8 || lookup.isPending}>
                {lookup.isPending && <LoaderCircle className="animate-spin" />}
                {t('shell.env.continue')}
              </Button>
            </DialogFooter>
          </form>
        ) : (
          <div className="grid gap-4">
            <PairingDetails info={lookup.data} />
            <Notice tone="warning">{t('shell.env.approveWarning')}</Notice>
            {error && <Notice>{errorMessage(error)}</Notice>}
            <DialogFooter>
              <Button variant="ghost" disabled={decide.isPending} onClick={() => decide.mutate(false)}>
                {t('shell.env.deny')}
              </Button>
              <Button variant="primary" disabled={decide.isPending} onClick={() => decide.mutate(true)} data-hub-approve-button>
                {decide.isPending && <LoaderCircle className="animate-spin" />}
                {t('shell.env.approveButton')}
              </Button>
            </DialogFooter>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

// DevicesDialog lists what's signed in to a hub, and revokes it.
function DevicesDialog({ hub, onClose }: { hub: string | null; onClose: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const devices = useQuery({ queryKey: ['hub-devices', hub], queryFn: () => window.agentbox.hubs.devices(hub ?? ''), enabled: hub !== null });
  const [confirming, setConfirming] = useState<string | null>(null);
  const revoke = useMutation({
    mutationFn: (d: HubDevice) => window.agentbox.hubs.revokeDevice(hub ?? '', d.id),
    onSuccess: (_, d) => {
      toast(t('shell.env.revoked', { label: d.label }));
      setConfirming(null);
      void queryClient.invalidateQueries({ queryKey: ['hub-devices', hub] });
    },
    onError: (err) => toast.error(t('shell.env.revokeFailed'), { description: errorMessage(err) }),
  });

  useEffect(() => setConfirming(null), [hub]);

  return (
    <Dialog open={hub !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('shell.env.devicesTitle')}</DialogTitle>
          <DialogDescription>{t('shell.env.devicesBody', { host: hostOf(hub ?? '') })}</DialogDescription>
        </DialogHeader>
        {devices.error && <Notice>{errorMessage(devices.error)}</Notice>}
        {devices.isPending && <div className="text-ui text-subtle">{t('common.loading')}</div>}
        <ul className="grid divide-y divide-line rounded-xl border border-line" data-hub-device-list>
          {devices.data?.map((d) => (
            <li key={d.id} className="flex items-center gap-3 px-3.5 py-2.5" data-hub-device={d.label}>
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2 text-ui text-primary">
                  <span className="truncate">{d.label}</span>
                  {d.current && <span className="shrink-0 rounded-full px-1.5 text-caption text-brand-300 bg-surface-raised">{t('shell.env.thisApp')}</span>}
                </div>
                <div className="truncate text-caption text-subtle">
                  {t('shell.env.deviceSeen', { connected: timeAgo(d.createdAt), seen: d.lastSeenAt ? timeAgo(d.lastSeenAt) : t('shell.env.never') })}
                </div>
              </div>
              {!d.current && (
                <Button
                  size="sm"
                  variant={confirming === d.id ? 'destructive' : 'danger'}
                  disabled={revoke.isPending}
                  onClick={() => (confirming === d.id ? revoke.mutate(d) : setConfirming(d.id))}
                  data-hub-revoke={d.label}
                >
                  {confirming === d.id ? t('shell.env.revokeConfirm') : t('shell.env.revoke')}
                </Button>
              )}
            </li>
          ))}
        </ul>
        <DialogFooter>
          <Button variant="primary" onClick={onClose}>
            {t('common.done')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

