import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { LoaderCircle } from 'lucide-react';
import { Fragment, useEffect, useState } from 'react';
import { toast } from 'sonner';
import type { HubDevice, HubPairingInfo } from '../../shared/api';
import { hostOf } from '../lib/computers';
import { useT } from '../lib/i18n';
import { errorMessage, timeAgo } from '../lib/utils';
import { Button } from './ui/button';
import { Notice } from './ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from './ui/dialog';
import { Field, Input } from './ui/input';

// The dialogs Settings → Computers (Computers.tsx) opens for a hub: approving a
// device there and its devices. Signing a computer in to a hub is Settings →
// Connect, as for AgentBox Connect.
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
export function ApproveDeviceDialog({ hub, onClose }: { hub: string | null; onClose: () => void }) {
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
export function DevicesDialog({ hub, onClose }: { hub: string | null; onClose: () => void }) {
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
