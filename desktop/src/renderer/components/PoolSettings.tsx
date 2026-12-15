import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronDown, Cloud, Eye, EyeOff, FolderGit2, LoaderCircle, Plug, Unplug } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { hubHost, poolOf, poolUsers } from '../lib/placement';
import { projectLabel } from '../lib/projectName';
import { errorMessage } from '../lib/utils';
import { ConfirmDialog } from './ConfirmDialog';
import { openSettingsSection } from './SettingsPage';
import { usePools } from './Placement';
import { Button } from './ui/button';
import { Card, Notice } from './ui/card';
import { Field, Input } from './ui/input';
import { Tip } from './ui/tooltip';

// PoolSettings is Settings → General → Pools: the Kubernetes clusters, each
// behind a hub, that this machine can place agents on (`agentbox pool
// connect|list|disconnect`). Connecting asks the hub first; the token is
// write-only, as the daemon never gives it back. Which projects a pool serves
// is each project's own setting (Placement.tsx); its card only lists them. A
// pool a project or an agent still uses can't be disconnected, and the daemon
// says which.
export function PoolSettings() {
  const t = useT();
  const queryClient = useQueryClient();
  const pools = usePools();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const [leaving, setLeaving] = useState<T.Pool | null>(null);
  const list = pools.data ?? [];
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['pools'] });

  return (
    <div className="grid gap-4" data-pool-settings>
      <ConnectPool onConnected={refresh} />
      <Card title={t('pools.list.title', { count: list.length })} icon={Cloud}>
        {pools.isPending ? (
          <LoaderCircle className="size-4 animate-spin text-subtle" />
        ) : list.length === 0 ? (
          <p className="text-ui text-subtle" data-pools-empty>
            {t('pools.list.empty')}
          </p>
        ) : (
          <ul className="grid gap-2" aria-label={t('settings.group.pools.title')}>
            {list.map((pool) => {
              const running = (agents.data ?? []).filter((a) => poolOf(a.placement) === pool.name).length;
              return (
                <li key={pool.name} data-pool={pool.name} className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-xl border border-line-faint bg-surface-faint px-3 py-2.5 transition hover:border-line-strong">
                  <Cloud className="size-4 shrink-0 text-sky-300" />
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="truncate font-mono text-ui text-primary">{pool.name}</span>
                    <span className="truncate text-caption text-subtle" title={pool.hub}>
                      {hubHost(pool.hub)}
                    </span>
                  </span>
                  <span className="text-caption text-subtle">
                    {running === 0 ? t('pools.list.idle') : t('pools.list.agents', { count: running })}
                  </span>
                  <Tip label={t('pools.disconnectLabel', { name: pool.name })}>
                    <Button variant="ghost" size="sm" aria-label={t('pools.disconnectLabel', { name: pool.name })} onClick={() => setLeaving(pool)} data-pool-disconnect>
                      <Unplug />
                      {t('pools.disconnect')}
                    </Button>
                  </Tip>
                  <PoolUsers pool={pool} projects={projects.data ?? []} />
                </li>
              );
            })}
          </ul>
        )}
      </Card>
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
          await refresh();
        }}
      />
    </div>
  );
}

// PoolUsers lists, read-only, the projects that use a pool. A project gets a
// pool by choosing it as its placement in its own settings (ProjectPlacement),
// so each name opens that project's settings at that row; there is nothing to
// tick here. A handful show at once and the rest unfold, for a pool shared by
// dozens of projects.
const shownUsers = 6;
export function PoolUsers({ pool, projects }: { pool: T.Pool; projects: T.Project[] }) {
  const t = useT();
  const [all, setAll] = useState(false);
  const users = poolUsers(pool, projects);
  if (users.length === 0) {
    return (
      <p className="basis-full text-caption leading-snug text-subtle" data-pool-users="0">
        {t('pools.users.none')}
      </p>
    );
  }
  const shown = all ? users : users.slice(0, shownUsers);
  return (
    <div className="grid min-w-0 basis-full gap-1.5" data-pool-users={users.length}>
      <span className="text-caption text-subtle">{t('pools.users.count', { count: users.length })}</span>
      <ul className={`flex min-w-0 flex-wrap gap-1.5 ${all ? 'max-h-48 overflow-y-auto' : ''}`} aria-label={t('pools.users.label', { name: pool.name })}>
        {shown.map((u) => {
          const p = projects.find((pr) => pr.name === u.name);
          const name = p ? projectLabel(p) : u.name;
          const label = u.inUse ? t('pools.users.open', { name }) : t('pools.users.openAccessOnly', { name });
          return (
            <li key={u.name} className="min-w-0 max-w-full">
              <button
                type="button"
                title={label}
                aria-label={label}
                onClick={() => openSettingsSection(`project:${u.name}`, 'placement')}
                className="inline-flex max-w-full items-center gap-1 rounded-md border border-line-faint px-2 py-0.5 text-caption text-secondary transition hover:border-line-strong hover:text-primary"
                data-pool-user={u.name}
                data-pool-user-access-only={u.inUse ? undefined : ''}
              >
                <FolderGit2 className="size-3 shrink-0 text-subtle" />
                <span className="min-w-0 truncate">{name}</span>
                {!u.inUse && <span className="shrink-0 text-subtle">· {t('pools.users.accessOnly')}</span>}
              </button>
            </li>
          );
        })}
      </ul>
      {users.length > shownUsers && (
        <button type="button" className="inline-flex items-center gap-1 justify-self-start text-caption text-brand-300 hover:underline" onClick={() => setAll((v) => !v)} aria-expanded={all} data-pool-users-more>
          <ChevronDown className={`size-3 transition ${all ? 'rotate-180' : ''}`} />
          {all ? t('pools.users.fewer') : t('pools.users.more', { count: users.length - shownUsers })}
        </button>
      )}
    </div>
  );
}

// ConnectPool connects a pool: a name of the user's choosing, the hub it is
// behind, and the pool token its admin gave out. The daemon checks that the
// hub answers before it saves anything.
export function ConnectPool({ onConnected, title, description }: { onConnected: () => Promise<unknown>; title?: string; description?: string }) {
  const t = useT();
  const [name, setName] = useState('');
  const [hub, setHub] = useState('');
  const [token, setToken] = useState('');
  const [visible, setVisible] = useState(false);
  const connect = useMutation({
    mutationFn: () => api.connectPool(name.trim(), { hub: hub.trim(), token: token.trim() }),
    onSuccess: async (pool) => {
      toast(t('pools.connect.done', { name: pool.name }));
      setName('');
      setHub('');
      setToken('');
      setVisible(false);
      await onConnected();
    },
  });
  const ready = /^[a-z0-9][a-z0-9-]*$/.test(name.trim()) && hub.trim() !== '' && token.trim() !== '';
  return (
    <Card title={title ?? t('pools.connect.title')} icon={Plug} description={description ?? t('pools.connect.description')}>
      <form
        className="grid gap-4"
        data-pool-connect
        onSubmit={(event) => {
          event.preventDefault();
          if (ready) connect.mutate();
        }}
      >
        <div className="grid gap-4 sm:grid-cols-[minmax(0,0.7fr)_minmax(0,1.3fr)]">
          <Field label={t('pools.connect.name')} htmlFor="pool-name" hint={t('pools.connect.nameHint')}>
            <Input id="pool-name" className="font-mono text-ui" placeholder="team" autoComplete="off" spellCheck={false} value={name} onChange={(e) => setName(e.target.value.toLowerCase())} />
          </Field>
          <Field label={t('pools.connect.hub')} htmlFor="pool-hub" hint={t('pools.connect.hubHint')}>
            <Input id="pool-hub" className="font-mono text-ui" placeholder="https://hub.example.com" autoComplete="off" spellCheck={false} value={hub} onChange={(e) => setHub(e.target.value)} />
          </Field>
        </div>
        <Field label={t('pools.connect.token')} htmlFor="pool-token" hint={t('pools.connect.tokenHint')}>
          <div className="flex items-center gap-2">
            <Input id="pool-token" type={visible ? 'text' : 'password'} className="font-mono text-ui" placeholder="abx_k_…" autoComplete="off" spellCheck={false} value={token} onChange={(e) => setToken(e.target.value)} />
            <Tip label={visible ? t('pools.connect.hideToken') : t('pools.connect.showToken')}>
              <Button type="button" variant="ghost" size="icon" aria-label={visible ? t('pools.connect.hideToken') : t('pools.connect.showToken')} onClick={() => setVisible((v) => !v)}>
                {visible ? <EyeOff /> : <Eye />}
              </Button>
            </Tip>
          </div>
        </Field>
        {connect.error && <Notice>{errorMessage(connect.error)}</Notice>}
        <div className="flex items-center justify-end gap-3">
          {connect.isPending && <span className="text-caption text-subtle">{t('pools.connect.checking')}</span>}
          <Button type="submit" variant="primary" disabled={!ready || connect.isPending} data-pool-connect-submit>
            {connect.isPending ? <LoaderCircle className="animate-spin" /> : <Plug />}
            {t('pools.connect.submit')}
          </Button>
        </div>
      </form>
    </Card>
  );
}
