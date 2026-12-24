import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Activity, ChevronDown, Cloud, Eye, EyeOff, FolderGit2, ListChecks, LoaderCircle, Plug, Server, Unplug } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { hubHost, poolLoad, poolOf, poolTraits, poolUsers, poolsByHub } from '../lib/placement';
import { projectLabel } from '../lib/projectName';
import { cn, errorMessage } from '../lib/utils';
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
          <div className="grid gap-4" aria-label={t('settings.group.pools.title')}>
            {poolsByHub(list).map((group) => (
              <section key={group.host} className="grid gap-2" data-pool-hub={group.host}>
                <h4 className="flex items-center gap-1.5 text-caption font-medium text-muted" title={group.hub}>
                  <Server className="size-3.5 shrink-0" />
                  {t('pools.list.hub', { hub: group.host, count: group.pools.length })}
                </h4>
                <ul className="grid gap-2">
                  {group.pools.map((pool) => {
                    const running = (agents.data ?? []).filter((a) => poolOf(a.placement) === pool.name).length;
                    return (
                      <li key={pool.name} data-pool={pool.name} className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-xl border border-line-faint bg-surface-faint px-3 py-2.5 transition hover:border-line-strong">
                        <Cloud className="size-4 shrink-0 text-sky-300" />
                        <span className="flex min-w-0 flex-1 flex-col gap-1">
                          <span className="flex min-w-0 items-baseline gap-2">
                            <span className="truncate font-mono text-ui text-primary">{pool.name}</span>
                            <span className="truncate text-caption text-subtle">{pool.hubPool ? t('pools.list.hubPool', { name: pool.hubPool }) : t('pools.list.hubPoolDefault')}</span>
                          </span>
                          <PoolDescriptor pool={pool} />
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
              </section>
            ))}
          </div>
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

// PoolDescriptor is what a hub's pool's machines are, as tags (arch, Kata
// or runc, Spot, node size), and how busy it is; or why its hub didn't say.
export function PoolDescriptor({ pool }: { pool: Pick<T.Pool, 'info' | 'infoError'> }) {
  const t = useT();
  if (!pool.info) {
    return pool.infoError ? (
      <span className="truncate text-caption text-amber-300" title={pool.infoError} data-pool-info-error>
        {t('pools.infoError')}
      </span>
    ) : null;
  }
  return <HubPoolTags info={pool.info} />;
}

function HubPoolTags({ info }: { info: T.PoolInfo }) {
  const load = poolLoad(info);
  return (
    <span className="flex min-w-0 flex-wrap items-center gap-1" data-pool-traits>
      {poolTraits(info).map((trait) => (
        <span key={trait} className={cn('rounded-md border px-1.5 py-px text-caption', trait === info.nodeSize ? 'border-line-faint font-mono text-subtle' : 'border-line text-secondary')}>
          {trait}
        </span>
      ))}
      {load && (
        <span className="inline-flex items-center gap-1 text-caption text-subtle" data-pool-load>
          <Activity className="size-3" />
          {load}
        </span>
      )}
    </span>
  );
}

// A hub's pool as the connect form offers it: whether to add it, and the name
// it gets here.
interface Offer {
  info: T.PoolInfo;
  add: boolean;
  name: string;
}

const validName = (name: string) => /^[a-z][a-z0-9-]{0,39}$/.test(name);

// ConnectPool connects pools: the hub and the pool token its admin gave out
// first, then the hub's pools, of which the user adds one or more, each under
// a name of their own (like aks-kata) that maps to the hub and its pool. The
// daemon checks that the hub answers before it lists or saves anything. A hub
// that predates naming its pools offers its one pool, the default.
export function ConnectPool({ onConnected, title, description }: { onConnected: () => Promise<unknown>; title?: string; description?: string }) {
  const t = useT();
  const [hub, setHub] = useState('');
  const [token, setToken] = useState('');
  const [key, setKey] = useState('');
  const [visible, setVisible] = useState(false);
  const [offers, setOffers] = useState<Offer[] | null>(null);
  const pools = usePools();
  // The local pool a hub's pool is connected as already, if it is. The
  // daemon keeps the hub's default pool (hubapi.PoolDefault) as "".
  const connectedAs = (info: T.PoolInfo) => (pools.data ?? []).find((p) => hubHost(p.hub).toLowerCase() === hubHost(hub.trim()).toLowerCase() && (p.hubPool || 'default') === (info.name || 'default'))?.name;
  const reset = () => {
    setHub('');
    setToken('');
    setKey('');
    setVisible(false);
    setOffers(null);
  };
  const discover = useMutation({
    mutationFn: () => api.discoverPools({ hub: hub.trim(), token: token.trim() }),
    onSuccess: (found) => setOffers(found.pools.map((info) => ({ info, add: found.pools.length === 1 && !connectedAs(info), name: info.name || hubHost(hub.trim()).split('.')[0].toLowerCase().replace(/[^a-z0-9-]/g, '-') }))),
  });
  const connect = useMutation({
    mutationFn: async (chosen: Offer[]) => {
      const done: string[] = [];
      for (const o of chosen) {
        await api.connectPool(o.name, { hub: hub.trim(), token: token.trim(), hubPool: o.info.name || undefined, key: key.trim() || undefined });
        done.push(o.name);
      }
      return done;
    },
    onSuccess: async (done) => {
      toast(done.length === 1 ? t('pools.connect.done', { name: done[0] }) : t('pools.connect.doneMany', { count: done.length, names: done.join(', ') }));
      reset();
      await onConnected();
    },
    // Those added before one failed are kept: list them all again.
    onSettled: () => onConnected(),
  });
  const chosen = (offers ?? []).filter((o) => o.add);
  const names = chosen.map((o) => o.name);
  const ready = chosen.length > 0 && names.every(validName) && new Set(names).size === names.length;
  const asked = hub.trim() !== '' && token.trim() !== '';
  const change = (i: number, patch: Partial<Offer>) => setOffers((os) => os && os.map((o, j) => (j === i ? { ...o, ...patch } : o)));
  const error = discover.error ?? connect.error;
  return (
    <Card title={title ?? t('pools.connect.title')} icon={Plug} description={description ?? t('pools.connect.description')}>
      <form
        className="grid gap-4"
        data-pool-connect={offers ? 'choose' : 'hub'}
        onSubmit={(event) => {
          event.preventDefault();
          if (!offers && asked) discover.mutate();
          else if (offers && ready) connect.mutate(chosen);
        }}
      >
        <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
          <Field label={t('pools.connect.hub')} htmlFor="pool-hub" hint={t('pools.connect.hubHint')}>
            <Input id="pool-hub" className="font-mono text-ui" placeholder="https://hub.example.com" autoComplete="off" spellCheck={false} value={hub} disabled={!!offers} onChange={(e) => setHub(e.target.value)} />
          </Field>
          <Field label={t('pools.connect.token')} htmlFor="pool-token" hint={t('pools.connect.tokenHint')}>
            <div className="flex items-center gap-2">
              <Input id="pool-token" type={visible ? 'text' : 'password'} className="font-mono text-ui" placeholder="abx_k_…" autoComplete="off" spellCheck={false} value={token} disabled={!!offers} onChange={(e) => setToken(e.target.value)} />
              <Tip label={visible ? t('pools.connect.hideToken') : t('pools.connect.showToken')}>
                <Button type="button" variant="ghost" size="icon" aria-label={visible ? t('pools.connect.hideToken') : t('pools.connect.showToken')} onClick={() => setVisible((v) => !v)}>
                  {visible ? <EyeOff /> : <Eye />}
                </Button>
              </Tip>
            </div>
          </Field>
        </div>
        {/* Open still once the pools are listed: one that is encrypted says then that it needs it. */}
        <Field label={t('pools.connect.key')} htmlFor="pool-key" hint={t('pools.connect.keyHint')}>
          <Input id="pool-key" type={visible ? 'text' : 'password'} className="font-mono text-ui" placeholder="abx_ck_…" autoComplete="off" spellCheck={false} value={key} onChange={(e) => setKey(e.target.value)} />
        </Field>
        {offers && (
          <div className="grid gap-2" data-pool-offers={offers.length}>
            <span className="text-caption text-subtle">{t('pools.connect.choose', { count: offers.length, hub: hubHost(hub) })}</span>
            <ul className="grid gap-2">
              {offers.map((o, i) => {
                const id = `pool-offer-${i}`;
                const already = connectedAs(o.info);
                const bad = o.add && (!validName(o.name) || names.filter((n) => n === o.name).length > 1);
                return (
                  <li key={o.info.name || 'default'} className={cn('grid items-center gap-x-3 gap-y-1.5 rounded-xl border px-3 py-2.5 sm:grid-cols-[auto_minmax(0,1fr)_minmax(0,12rem)]', o.add ? 'border-line-strong bg-surface-faint' : 'border-line-faint')} data-pool-offer={o.info.name}>
                    <input id={id} type="checkbox" className="size-4 accent-brand-400" checked={o.add} disabled={!!already} onChange={(e) => change(i, { add: e.target.checked })} />
                    <label htmlFor={id} className="flex min-w-0 flex-col gap-1">
                      <span className="truncate font-mono text-ui text-primary">{o.info.name || t('pools.connect.defaultPool')}</span>
                      {o.info.description && <span className="truncate text-caption text-secondary">{o.info.description}</span>}
                      {o.info.name ? <HubPoolTags info={o.info} /> : <span className="text-caption text-subtle">{t('pools.connect.legacy')}</span>}
                    </label>
                    {already ? (
                      <span className="text-caption text-subtle" data-pool-offer-connected={already}>
                        {t('pools.connect.already', { name: already })}
                      </span>
                    ) : (
                      <Input
                        aria-label={t('pools.connect.localName', { pool: o.info.name || t('pools.connect.defaultPool') })}
                        className={cn('font-mono text-ui', bad && 'border-amber-400/60')}
                        placeholder={t('pools.connect.namePlaceholder')}
                        autoComplete="off"
                        spellCheck={false}
                        disabled={!o.add}
                        value={o.name}
                        onChange={(e) => change(i, { name: e.target.value.toLowerCase() })}
                        data-pool-offer-name
                      />
                    )}
                  </li>
                );
              })}
            </ul>
            <span className="text-caption text-subtle">{t('pools.connect.nameHint')}</span>
          </div>
        )}
        {error && <Notice>{errorMessage(error)}</Notice>}
        <div className="flex items-center justify-end gap-3">
          {(discover.isPending || connect.isPending) && <span className="text-caption text-subtle">{t('pools.connect.checking')}</span>}
          {offers && (
            <Button type="button" variant="ghost" onClick={() => setOffers(null)} disabled={connect.isPending} data-pool-connect-back>
              {t('pools.connect.back')}
            </Button>
          )}
          {offers ? (
            <Button type="submit" variant="primary" disabled={!ready || connect.isPending} data-pool-connect-submit>
              {connect.isPending ? <LoaderCircle className="animate-spin" /> : <Plug />}
              {t('pools.connect.add', { count: chosen.length })}
            </Button>
          ) : (
            <Button type="submit" variant="primary" disabled={!asked || discover.isPending} data-pool-connect-list>
              {discover.isPending ? <LoaderCircle className="animate-spin" /> : <ListChecks />}
              {t('pools.connect.list')}
            </Button>
          )}
        </div>
      </form>
    </Card>
  );
}
