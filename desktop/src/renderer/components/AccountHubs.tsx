import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ExternalLink, LoaderCircle, Plus, Server, Trash2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { hubAddress } from '../lib/places';
import { hubHost } from '../lib/placement';
import { errorMessage } from '../lib/utils';
import { OnlineDot } from './Computers';
import { ConfirmDialog } from './ConfirmDialog';
import { Button } from './ui/button';
import { Input } from './ui/input';
import { SettingNote, SettingRow } from './ui/settings';

// The hubs on the AgentBox Connect account this computer is signed in to
// (internal/daemon/accounthubs.go): a hub of the user's, whose pools every
// computer on the account can place agents on, with no pool token to paste. One
// of its admins allows it on a page of the hub, which this opens.

export function useAccountHubs(enabled = true) {
  return useQuery({ queryKey: ['connect-hubs'], queryFn: api.connectHubs, enabled, refetchInterval: (q) => (q.state.data?.adding && !q.state.data.adding.error ? 3_000 : 30_000), retry: false });
}

export function AccountHubs() {
  const t = useT();
  const queryClient = useQueryClient();
  const q = useAccountHubs();
  const st = q.data;
  const [url, setURL] = useState('');
  const [name, setName] = useState('');
  const [removing, setRemoving] = useState<T.ConnectHub | null>(null);
  const save = (next: T.ConnectHubs) => {
    queryClient.setQueryData(['connect-hubs'], next);
    for (const queryKey of [['places'], ['pools']]) void queryClient.invalidateQueries({ queryKey });
  };
  // Its pools are places from the moment it is on the account.
  const on = st?.hubs.map((h) => `${h.id} ${h.pools.join(' ')}`).join('\n');
  useEffect(() => {
    if (on === undefined) return;
    for (const queryKey of [['places'], ['pools']]) void queryClient.invalidateQueries({ queryKey });
  }, [on, queryClient]);
  const add = useMutation({
    mutationFn: () => api.addConnectHub({ url: hubAddress(url), name: name.trim() || undefined }),
    onSuccess: (next) => {
      save(next);
      setURL('');
      setName('');
      if (next.adding) window.agentbox.openExternal(next.adding.approveUrl);
    },
  });
  const cancel = useMutation({ mutationFn: api.cancelConnectHub, onSettled: () => void q.refetch() });
  const adding = st?.adding;
  const waiting = adding && !adding.error;
  return (
    <SettingRow label={t('accountHubs.label')} description={t('accountHubs.description')} details={t('accountHubs.details')}>
      {st && st.hubs.length > 0 && (
        <ul className="grid gap-2" data-account-hubs={st.hubs.length}>
          {st.hubs.map((h) => (
            <li key={h.id} className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5 rounded-lg border border-line p-2.5" data-account-hub={h.name}>
              <Server className="size-4 shrink-0 text-subtle" />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-ui font-medium text-title">{h.name}</span>
                <span className="flex min-w-0 items-center gap-1.5 text-caption text-subtle">
                  <OnlineDot online={h.online} />
                  <span className="truncate" title={h.url}>
                    {[hubHost(h.url), h.online ? undefined : t('places.hubAway'), h.pools.length > 0 && h.pools.join(', ')].filter(Boolean).join(' · ')}
                  </span>
                </span>
              </span>
              <Button size="sm" variant="ghost" aria-label={t('accountHubs.removeLabel', { name: h.name })} onClick={() => setRemoving(h)} data-account-hub-remove>
                <Trash2 className="size-3.5" /> {t('accountHubs.remove')}
              </Button>
              {h.error && <p className="min-w-0 basis-full break-words text-caption text-amber-300">{h.error}</p>}
            </li>
          ))}
        </ul>
      )}
      {st?.unsupported ? (
        <SettingNote>{st.unsupported}</SettingNote>
      ) : waiting ? (
        <div className="grid min-w-0 gap-3 rounded-lg border border-line p-3" data-account-hub-adding={adding.name}>
          <p className="text-ui text-secondary">{t('accountHubs.waiting', { name: adding.name })}</p>
          <p className="min-w-0 break-all font-mono text-caption text-subtle">{adding.approveUrl}</p>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" onClick={() => window.agentbox.openExternal(adding.approveUrl)}>
              <ExternalLink className="size-3.5" /> {t('accountHubs.openPage')}
            </Button>
            <Button size="sm" variant="ghost" disabled={cancel.isPending} onClick={() => cancel.mutate()}>
              {t('connect.cancel')}
            </Button>
          </div>
        </div>
      ) : (
        st && (
          <form
            className="flex min-w-0 flex-wrap items-center gap-2"
            data-account-hub-form
            onSubmit={(e) => {
              e.preventDefault();
              if (url.trim()) add.mutate();
            }}
          >
            <Input className="min-w-0 flex-[2_1_14rem] font-mono" value={url} onChange={(e) => setURL(e.target.value)} placeholder="https://hub.example.com" aria-label={t('connect.hubURL')} spellCheck={false} autoComplete="off" data-account-hub-url />
            <Input className="min-w-0 flex-[1_1_9rem]" value={name} onChange={(e) => setName(e.target.value)} placeholder={t('accountHubs.name')} aria-label={t('accountHubs.name')} maxLength={64} data-account-hub-name />
            <Button size="sm" type="submit" disabled={!url.trim() || add.isPending} data-account-hub-add>
              {add.isPending ? <LoaderCircle className="size-3.5 animate-spin" /> : <Plus className="size-3.5" />} {t('accountHubs.add')}
            </Button>
          </form>
        )
      )}
      {add.error && <SettingNote tone="error">{errorMessage(add.error)}</SettingNote>}
      {adding?.error && <SettingNote tone="error">{adding.error}</SettingNote>}
      {st?.error && <SettingNote tone="warning">{st.error}</SettingNote>}
      {q.error && <SettingNote tone="error">{errorMessage(q.error)}</SettingNote>}
      <ConfirmDialog
        open={removing !== null}
        onOpenChange={(open) => !open && setRemoving(null)}
        title={t('accountHubs.removeTitle', { name: removing?.name ?? '' })}
        description={t('accountHubs.removeBody')}
        confirmLabel={t('accountHubs.remove')}
        destructive
        onConfirm={async () => {
          if (!removing) return;
          save(await api.removeConnectHub(removing.id));
          toast(t('accountHubs.removed', { name: removing.name }));
        }}
      />
    </SettingRow>
  );
}
