import { useMutation } from '@tanstack/react-query';
import { KeyRound, LoaderCircle, Lock, LockOpen, ShieldAlert } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { cn, errorMessage } from '../lib/utils';
import { Button } from './ui/button';
import { Notice } from './ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from './ui/dialog';
import { Field, Input } from './ui/input';

// Whether what goes between this computer and a pool's machines is encrypted
// end to end, past the hub (T.Pool.encryption). A daemon from before that
// doesn't say, and then nothing is drawn: no word is not "in the clear".
export type EncryptedPool = T.Pool & { encryption?: { state: string; reason?: string; fingerprint?: string } };

const looks = {
  encrypted: { icon: Lock, label: 'pools.encryption.encrypted', tone: 'text-emerald-300' },
  failing: { icon: ShieldAlert, label: 'pools.encryption.failing', tone: 'text-rose-300' },
  clear: { icon: LockOpen, label: 'pools.encryption.clear', tone: 'text-subtle' },
  'needs-key': { icon: KeyRound, label: 'pools.encryption.needsKey', tone: 'text-amber-300' },
} as const;

export function PoolEncryption({ pool, onChanged }: { pool?: EncryptedPool; onChanged: () => Promise<unknown> }) {
  const t = useT();
  const [asking, setAsking] = useState(false);
  const encryption = pool?.encryption;
  if (!pool || !encryption || !Object.hasOwn(looks, encryption.state)) return null;
  const look = looks[encryption.state as keyof typeof looks];
  const Icon = look.icon;
  return (
    <div className="grid min-w-0 basis-full gap-1" data-pool-encryption={encryption.state}>
      <p className={cn('flex min-w-0 flex-wrap items-center gap-x-1.5 text-caption', look.tone)}>
        <Icon className="size-3.5 shrink-0" />
        <span title={encryption.fingerprint && t('pools.encryption.fingerprint', { fingerprint: encryption.fingerprint })}>{t(look.label)}</span>
        {encryption.state === 'needs-key' && (
          <button type="button" className="text-brand-300 hover:underline" onClick={() => setAsking(true)} data-pool-enter-key>
            {t('pools.encryption.enterKey')}
          </button>
        )}
      </p>
      {encryption.reason && (encryption.state === 'failing' || encryption.state === 'needs-key') && <p className="min-w-0 break-words text-caption leading-snug text-secondary">{encryption.reason}</p>}
      <PoolKeyDialog pool={pool} open={asking} onOpenChange={setAsking} onChanged={onChanged} />
    </div>
  );
}

// PoolKeyDialog connects a pool again with its connect key (PUT
// /v1/pools/{name}). The pool token goes with it: the daemon keeps the one it
// has and never gives it back. One that came with a hub on the account has a
// token of its own, and takes the key alone (PUT /v1/pools/{name}/key).
function PoolKeyDialog({ pool, open, onOpenChange, onChanged }: { pool: T.Pool; open: boolean; onOpenChange: (open: boolean) => void; onChanged: () => Promise<unknown> }) {
  const t = useT();
  const [token, setToken] = useState('');
  const [key, setKey] = useState('');
  const save = useMutation({
    mutationFn: () => {
      if (pool.fromAccount) return api.setPoolKey(pool.name, key.trim());
      const req: T.PoolConnectRequest & { key: string } = { hub: pool.hub, hubPool: pool.hubPool, token: token.trim(), key: key.trim() };
      return api.connectPool(pool.name, req);
    },
    onSuccess: async () => {
      toast(t('pools.encryption.saved', { name: pool.name }));
      close(false);
      await onChanged();
    },
  });
  const close = (next: boolean) => {
    if (!next) {
      setToken('');
      setKey('');
      save.reset();
    }
    onOpenChange(next);
  };
  const ready = (pool.fromAccount || token.trim() !== '') && key.trim() !== '' && !save.isPending;
  const secret = (id: string, label: string, hint: string, placeholder: string, value: string, set: (v: string) => void) => (
    <Field label={label} htmlFor={id} hint={hint}>
      <Input id={id} type="password" className="font-mono text-ui" placeholder={placeholder} autoComplete="off" spellCheck={false} value={value} onChange={(e) => set(e.target.value)} />
    </Field>
  );
  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent className="max-w-md">
        <form
          className="contents"
          data-pool-key-form={pool.name}
          onSubmit={(e) => {
            e.preventDefault();
            if (ready) save.mutate();
          }}
        >
          <DialogHeader>
            <DialogTitle>{t('pools.encryption.dialogTitle', { name: pool.name })}</DialogTitle>
            <DialogDescription>{t('pools.encryption.dialogBody')}</DialogDescription>
          </DialogHeader>
          <div className="grid gap-4 py-4">
            {secret('pool-connect-key', t('pools.encryption.key'), t('pools.encryption.keyHint'), 'abx_ck_…', key, setKey)}
            {!pool.fromAccount && secret('pool-key-token', t('pools.connect.token'), t('pools.encryption.tokenHint'), 'abx_k_…', token, setToken)}
            {save.error && <Notice>{errorMessage(save.error)}</Notice>}
          </div>
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => close(false)}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" variant="primary" disabled={!ready}>
              {save.isPending ? <LoaderCircle className="animate-spin" /> : <KeyRound />}
              {t('pools.encryption.save')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
