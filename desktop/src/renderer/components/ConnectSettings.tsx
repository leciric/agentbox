import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ExternalLink, Globe, KeyRound, LogIn, LogOut, Monitor, Plus } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { formatDate, t, useT } from '../lib/i18n';
import type { SettingGroup } from '../lib/settingsSearch';
import { errorMessage } from '../lib/utils';
import { ConfirmDialog } from './ConfirmDialog';
import { Button } from './ui/button';
import { Input } from './ui/input';
import { Select, SelectOption } from './ui/select';
import { SettingNote, SettingRow } from './ui/settings';
import { Switch } from './ui/switch';

// AgentBox Connect (internal/daemon/connect.go): this computer signed in to
// an account on connect.useagentbox.dev, or on a team's own hub, which speaks
// the same API at its URL followed by /connect, so the account's phones and
// computers reach it from anywhere, at an address of its own.

const defaultService = 'https://connect.useagentbox.dev';

// serviceLabel names a service: AgentBox's own, or a hub by its host.
export function serviceLabel(service: string): string {
  if (service === defaultService) return t('connect.serviceDefault');
  try {
    return new URL(service).host;
  } catch {
    return service;
  }
}

export function connectGroups(): SettingGroup[] {
  return [
    {
      id: 'connect',
      title: t('connect.title'),
      entries: [
        {
          id: 'connect-account',
          label: t('connect.accountLabel'),
          keywords: t('connect.keywords'),
          render: () => <ConnectAccount />,
        },
        {
          id: 'connect-machines',
          label: t('connect.machinesLabel'),
          keywords: t('connect.machinesKeywords'),
          render: () => <ConnectMachines />,
        },
        {
          id: 'connect-approval',
          label: t('connect.approvalLabel'),
          keywords: t('connect.approvalKeywords'),
          render: () => <ConnectApproval />,
        },
      ],
    },
  ];
}

export function useConnect() {
  return useQuery({ queryKey: ['connect'], queryFn: api.connect });
}

function useSave() {
  const queryClient = useQueryClient();
  return (next: T.ConnectStatus) => queryClient.setQueryData(['connect'], next);
}

function ConnectAccount() {
  const t = useT();
  const q = useConnect();
  const save = useSave();
  const st = q.data;
  const [confirming, setConfirming] = useState(false);
  const [service, setService] = useState('');
  const [adding, setAdding] = useState(false);
  const [hubURL, setHubURL] = useState('');
  const services = st?.services ?? [defaultService];
  const chosen = services.includes(service) ? service : services[0];
  const link = useMutation({
    mutationFn: (to: string) => api.linkConnect({ service: to }),
    onSuccess: (next) => {
      save(next);
      if (next.link?.verificationUri) window.agentbox.openExternal(next.link.verificationUri);
    },
    onError: (err) => toast.error(t('connect.signInFailed'), { description: errorMessage(err) }),
  });
  const cancel = useMutation({ mutationFn: api.cancelConnectLink, onSettled: () => void q.refetch() });
  // Adding a hub signs in to it straight away: the daemon finds its service
  // from the hub's address and adds it to the list.
  const addHub = () => {
    let url = hubURL.trim().replace(/\/+$/, '');
    if (url && !/^[a-z][a-z0-9+.-]*:\/\//i.test(url)) url = `https://${url}`;
    if (!/^https?:\/\/[^/]+/.test(url)) return;
    setAdding(false);
    setHubURL('');
    link.mutate(url);
  };
  const unlink = useMutation({
    mutationFn: api.unlinkConnect,
    onSuccess: save,
    onError: (err) => toast.error(errorMessage(err)),
  });
  const pending = st?.link && !st.link.error ? st.link : undefined;
  return (
    <SettingRow
      label={t('connect.accountLabel')}
      description={t('connect.accountDescription')}
      details={t('connect.accountDetails')}
      control={
        st?.linked ? (
          <Button size="sm" variant="secondary" data-connect-signout disabled={unlink.isPending} onClick={() => setConfirming(true)}>
            <LogOut className="size-3.5" /> {t('connect.signOut')}
          </Button>
        ) : (
          !pending && (
            <Button size="sm" data-connect-signin disabled={!st || link.isPending} onClick={() => link.mutate(chosen)}>
              <LogIn className="size-3.5" /> {t('connect.signIn')}
            </Button>
          )
        )
      }
    >
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={t('connect.signOutTitle')}
        description={t('connect.signOutDescription')}
        confirmLabel={t('connect.signOut')}
        onConfirm={() => unlink.mutateAsync()}
      />
      {st && !st.linked && !pending && (
        <div className="grid gap-2" data-connect-services>
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="text-[13px] text-muted">{t('connect.serviceLabel')}</span>
            <Select className="w-auto min-w-0 flex-1" value={chosen} onChange={setService} aria-label={t('connect.serviceLabel')} data-connect-service>
              {services.map((s) => (
                <SelectOption key={s} value={s}>
                  {serviceLabel(s)}
                </SelectOption>
              ))}
            </Select>
            {!adding && (
              <Button size="sm" variant="ghost" data-connect-add-hub onClick={() => setAdding(true)}>
                <Plus className="size-3.5" /> {t('connect.addHub')}
              </Button>
            )}
          </div>
          {adding && (
            <form
              className="flex min-w-0 flex-wrap items-center gap-2"
              onSubmit={(e) => {
                e.preventDefault();
                addHub();
              }}
            >
              <Input
                autoFocus
                className="min-w-0 flex-1 font-mono"
                value={hubURL}
                onChange={(e) => setHubURL(e.target.value)}
                placeholder="https://hub.example.com"
                aria-label={t('connect.hubURL')}
                data-connect-hub-url
              />
              <Button size="sm" type="submit" disabled={link.isPending}>
                <LogIn className="size-3.5" /> {t('connect.signInToHub')}
              </Button>
              <Button size="sm" variant="ghost" type="button" onClick={() => setAdding(false)}>
                {t('connect.cancel')}
              </Button>
            </form>
          )}
          {adding && <SettingNote>{t('connect.hubHint')}</SettingNote>}
        </div>
      )}
      {st?.linked && st.account && (
        <div className="grid gap-2" data-connect-linked>
          <SettingNote>
            {t.rich('connect.signedInAs', {
              who: (c) => <span className="font-medium text-title">{c}</span>,
              account: st.account.name && st.account.name !== st.account.email ? `${st.account.name} (${st.account.email})` : st.account.email,
            })}{' '}
            {st.service !== defaultService && t('connect.onHub', { host: serviceLabel(st.service) })}
          </SettingNote>
          {st.tunnel === 'running' ? (
            <SettingNote>
              <Globe className="mr-1 inline size-3.5 align-[-2px]" />
              {t.rich('connect.reachableAt', {
                url: (c) => <span className="break-all font-mono text-primary">{c}</span>,
                address: st.url ?? '',
              })}
            </SettingNote>
          ) : (
            <SettingNote tone={st.tunnel === 'failed' ? 'error' : 'muted'}>{st.tunnelError || t('connect.starting')}</SettingNote>
          )}
        </div>
      )}
      {pending && (
        <div className="grid gap-3 rounded-lg border border-border p-3" data-connect-link>
          <p className="text-[13px] text-muted">{t('connect.approveHint')}</p>
          <p className="text-center font-mono text-2xl font-semibold tracking-[0.15em] text-title" data-connect-code>
            {pending.userCode}
          </p>
          <p className="break-all text-center font-mono text-[12px] text-muted">{pending.verificationUri}</p>
          <div className="flex flex-wrap justify-center gap-2">
            <Button size="sm" onClick={() => window.agentbox.openExternal(pending.verificationUri)}>
              {t('connect.openPage')}
            </Button>
            <Button size="sm" variant="ghost" disabled={cancel.isPending} onClick={() => cancel.mutate()}>
              {t('connect.cancel')}
            </Button>
          </div>
        </div>
      )}
      {st?.link?.error && (
        <SettingNote tone="error">{st.link.error}</SettingNote>
      )}
      {st?.error && <SettingNote tone="warning">{st.error}</SettingNote>}
    </SettingRow>
  );
}

function ConnectApproval() {
  const t = useT();
  const q = useConnect();
  const save = useSave();
  const st = q.data;
  const update = useMutation({
    mutationFn: (requireApproval: boolean) => api.updateConnect({ requireApproval }),
    onSuccess: save,
    onError: (err) => toast.error(errorMessage(err)),
  });
  const approve = useMutation({
    mutationFn: (code: string) => api.approveConnect(code),
    onSuccess: save,
    onError: (err) => toast.error(errorMessage(err)),
  });
  const forget = useMutation({
    mutationFn: (key: string) => api.removeConnectDevice(key),
    onSettled: () => void q.refetch(),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t('connect.approvalLabel')}
      description={t('connect.approvalDescription')}
      control={
        <Switch
          data-connect-approval
          aria-label={t('connect.approvalLabel')}
          disabled={!st || update.isPending}
          checked={!!st?.requireApproval}
          onCheckedChange={(next) => update.mutate(next)}
        />
      }
    >
      {st && st.pending.length > 0 && (
        <ul className="grid gap-2" data-connect-pending>
          {st.pending.map((p) => (
            <li key={p.code} className="flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-border p-2.5">
              <div className="min-w-0">
                <p className="truncate text-[13px] font-medium text-title">{p.name}</p>
                <p className="font-mono text-[12px] text-muted">{p.code}</p>
              </div>
              <Button size="sm" disabled={approve.isPending} onClick={() => approve.mutate(p.code)}>
                {t('connect.approve')}
              </Button>
            </li>
          ))}
        </ul>
      )}
      {st && st.approved.length > 0 && (
        <ul className="grid gap-1.5" data-connect-approved>
          {st.approved.map((d) => (
            <li key={d.key} className="flex min-w-0 items-center justify-between gap-2 text-[13px]">
              <span className="min-w-0 truncate">
                <KeyRound className="mr-1 inline size-3.5 align-[-2px] text-muted" />
                {t('connect.approvedOn', { name: d.name, date: formatDate(d.approved) })}
              </span>
              <Button size="sm" variant="ghost" disabled={forget.isPending} onClick={() => forget.mutate(d.key)}>
                {t('connect.forget')}
              </Button>
            </li>
          ))}
        </ul>
      )}
    </SettingRow>
  );
}

// The account's other computers (internal/daemon/connectpeers.go), each
// opened in a window of its own on its phone page, as a signed-in phone
// opens it (main/connectwindow.ts). One that asks for new devices to be
// approved shows its code here until someone there approves this computer.
function ConnectMachines() {
  const t = useT();
  const st = useConnect().data;
  const linked = !!st?.linked;
  const q = useQuery({ queryKey: ['connect-machines'], queryFn: api.connectMachines, enabled: linked, refetchInterval: 30_000 });
  const [waiting, setWaiting] = useState<Record<string, string>>({});
  const [opening, setOpening] = useState<string>();
  const open = async (m: T.ConnectMachine) => {
    setOpening(m.id);
    try {
      const out = await api.openConnectMachine(m.id);
      if (out.approvalCode) {
        setWaiting((w) => ({ ...w, [m.id]: out.approvalCode! }));
        return;
      }
      setWaiting((w) => {
        const rest = { ...w };
        delete rest[m.id];
        return rest;
      });
      if (out.url && out.token) await window.agentbox.openConnectMachine(out.url, out.token, m.name);
    } catch (err) {
      toast.error(t('connect.openFailed', { name: m.name }), { description: errorMessage(err) });
    } finally {
      setOpening(undefined);
    }
  };
  // While one waits for approval there, ask again every few seconds: it
  // opens as soon as someone approves it.
  const waitingIds = Object.keys(waiting).join(',');
  useEffect(() => {
    if (!waitingIds) return;
    const id = setInterval(() => {
      for (const m of q.data?.machines ?? []) if (waitingIds.split(',').includes(m.id)) void open(m);
    }, 4000);
    return () => clearInterval(id);
    // oxlint-disable-next-line react/exhaustive-deps -- open reads fresh state each tick
  }, [waitingIds, q.data]);
  return (
    <SettingRow label={t('connect.machinesLabel')} description={t('connect.machinesDescription')}>
      {!linked && <SettingNote>{t('connect.machinesSignIn')}</SettingNote>}
      {linked && q.isPending && <SettingNote>{t('connect.machinesLoading')}</SettingNote>}
      {linked && q.error && <SettingNote tone="error">{errorMessage(q.error)}</SettingNote>}
      {linked && q.data?.machines.length === 0 && <SettingNote>{t('connect.machinesNone')}</SettingNote>}
      {linked && !!q.data?.machines.length && (
        <ul className="grid gap-2" data-connect-machines>
          {q.data.machines.map((m) => {
            const code = waiting[m.id] || m.approvalCode;
            return (
              <li key={m.id} className="flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-border p-2.5" data-connect-machine={m.id}>
                <div className="flex min-w-0 items-center gap-2.5">
                  <Monitor className={`size-4 shrink-0 ${m.connected ? 'text-emerald-400' : 'text-muted'}`} />
                  <div className="min-w-0">
                    <p className="truncate text-[13px] font-medium text-title">{m.name}</p>
                    {code ? (
                      <p className="text-[12px] text-amber-300">
                        {t.rich('connect.machineApprove', { code: (c) => <span className="font-mono font-semibold text-title">{c}</span>, value: code })}
                      </p>
                    ) : (
                      <p className="truncate text-[12px] text-muted">
                        {m.lastSeen ? t('connect.machineSeen', { date: formatDate(m.lastSeen) }) : t('connect.machineNeverSeen')}
                      </p>
                    )}
                  </div>
                </div>
                <Button size="sm" variant="secondary" disabled={opening === m.id} onClick={() => void open(m)}>
                  <ExternalLink className="size-3.5" /> {t('connect.machineOpen')}
                </Button>
              </li>
            );
          })}
        </ul>
      )}
    </SettingRow>
  );
}
