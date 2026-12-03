import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, ChevronsUpDown, Cloud, Eye, EyeOff, FolderGit2, LoaderCircle, Plug, Unplug } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { hubHost, poolOf } from '../lib/placement';
import { projectLabel } from '../lib/projectName';
import { errorMessage } from '../lib/utils';
import { ConfirmDialog } from './ConfirmDialog';
import { usePools } from './Placement';
import { Button } from './ui/button';
import { Card, Notice } from './ui/card';
import { Menu, MenuContent, MenuItem, MenuLabel, MenuTrigger } from './ui/menu';
import { selectTrigger } from './ui/select';
import { Field, Input } from './ui/input';
import { Tip } from './ui/tooltip';

// PoolSettings is Settings → General → Pools: the Kubernetes clusters, each
// behind a hub, that this machine can place agents on (`agentbox pool
// connect|list|disconnect`). Connecting asks the hub first; the token is
// write-only, as the daemon never gives it back. A pool a project or an agent
// still uses can't be disconnected, and the daemon says which.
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
              const usedBy = (projects.data ?? []).filter((p) => poolOf(p.placement) === pool.name).length;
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
                    {usedBy === 0 && running === 0
                      ? t('pools.list.idle')
                      : [usedBy > 0 && t('pools.list.projects', { count: usedBy }), running > 0 && t('pools.list.agents', { count: running })].filter(Boolean).join(' · ')}
                  </span>
                  <PoolProjects pool={pool} projects={projects.data ?? []} onChanged={refresh} />
                  <Tip label={t('pools.disconnectLabel', { name: pool.name })}>
                    <Button variant="ghost" size="sm" aria-label={t('pools.disconnectLabel', { name: pool.name })} onClick={() => setLeaving(pool)} data-pool-disconnect>
                      <Unplug />
                      {t('pools.disconnect')}
                    </Button>
                  </Tip>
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

// PoolProjects chooses the projects a pool serves: a pool serves none until
// some are chosen, and the daemon refuses to place any other project's agents
// on it. Taking a project off leaves its agents already there running.
function PoolProjects({ pool, projects, onChanged }: { pool: T.Pool; projects: T.Project[]; onChanged: () => Promise<unknown> }) {
  const t = useT();
  const queryClient = useQueryClient();
  const served = pool.projects ?? [];
  const toggle = useMutation({
    mutationFn: (project: string) => (served.includes(project) ? api.disallowPoolProject(pool.name, project) : api.allowPoolProject(pool.name, project)),
    onSuccess: async (updated) => {
      queryClient.setQueryData<T.Pool[]>(['pools'], (old) => old?.map((p) => (p.name === updated.name ? updated : p)));
      await onChanged();
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const names = served.map((name) => {
    const p = projects.find((pr) => pr.name === name);
    return p ? projectLabel(p) : name;
  });
  const label = t('pools.projects.label', { name: pool.name });
  return (
    <Menu>
      <MenuTrigger asChild>
        <button type="button" aria-label={label} title={label} className={`${selectTrigger} w-full sm:w-56`} data-pool-projects={pool.name}>
          <FolderGit2 className="size-3.5 shrink-0 text-subtle" />
          <span className={`min-w-0 flex-1 truncate ${served.length === 0 ? 'text-amber-300' : ''}`}>{served.length === 0 ? t('pools.projects.none') : names.join(', ')}</span>
          <ChevronsUpDown className="size-3.5 shrink-0 text-subtle" />
        </button>
      </MenuTrigger>
      <MenuContent align="end" className="max-h-80 min-w-[max(var(--radix-popper-anchor-width),15rem)] max-w-[min(24rem,calc(100vw-2rem))] overflow-y-auto">
        <MenuLabel>{t('pools.projects.heading', { name: pool.name })}</MenuLabel>
        {projects.length === 0 && <p className="px-2 py-1.5 text-caption text-subtle">{t('pools.projects.empty')}</p>}
        {projects.map((p) => {
          const on = served.includes(p.name);
          return (
            <MenuItem
              key={p.name}
              icon={FolderGit2}
              onSelect={(event) => {
                event.preventDefault();
                toggle.mutate(p.name);
              }}
              disabled={toggle.isPending}
              hint={on ? <Check className="size-3.5 text-brand-300" /> : undefined}
              data-pool-project={p.name}
              data-pool-project-on={on ? '' : undefined}
            >
              <span className="truncate text-primary">{projectLabel(p)}</span>
            </MenuItem>
          );
        })}
      </MenuContent>
    </Menu>
  );
}

// ConnectPool connects a pool: a name of the user's choosing, the hub it is
// behind, and the pool token its admin gave out. The daemon checks that the
// hub answers before it saves anything.
function ConnectPool({ onConnected }: { onConnected: () => Promise<unknown> }) {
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
    <Card title={t('pools.connect.title')} icon={Plug} description={t('pools.connect.description')}>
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
