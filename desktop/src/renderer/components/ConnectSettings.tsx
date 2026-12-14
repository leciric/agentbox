import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Globe, KeyRound, LogIn, LogOut } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { formatDate, t, useT } from '../lib/i18n';
import type { SettingGroup } from '../lib/settingsSearch';
import { errorMessage } from '../lib/utils';
import { ConfirmDialog } from './ConfirmDialog';
import { Button } from './ui/button';
import { SettingNote, SettingRow } from './ui/settings';
import { Switch } from './ui/switch';

// AgentBox Connect (internal/daemon/connect.go): this computer signed in to
// an account on connect.useagentbox.dev, so the account's phones and
// computers reach it from anywhere, at an address of its own.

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
  const link = useMutation({
    mutationFn: () => api.linkConnect({}),
    onSuccess: (next) => {
      save(next);
      if (next.link?.verificationUri) window.agentbox.openExternal(next.link.verificationUri);
    },
    onError: (err) => toast.error(t('connect.signInFailed'), { description: errorMessage(err) }),
  });
  const cancel = useMutation({ mutationFn: api.cancelConnectLink, onSettled: () => void q.refetch() });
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
            <Button size="sm" data-connect-signin disabled={!st || link.isPending} onClick={() => link.mutate()}>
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
      {st?.linked && st.account && (
        <div className="grid gap-2" data-connect-linked>
          <SettingNote>
            {t.rich('connect.signedInAs', {
              who: (c) => <span className="font-medium text-title">{c}</span>,
              account: st.account.name && st.account.name !== st.account.email ? `${st.account.name} (${st.account.email})` : st.account.email,
            })}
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
