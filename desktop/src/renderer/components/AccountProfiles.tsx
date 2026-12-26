import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { Copy, FolderGit2, Plus, Trash2, X } from 'lucide-react';
import { useMemo, useState, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import {
  applyPatch,
  effectiveDefault,
  isAllowed,
  allowedList,
  togglePatch,
  defaultPatch,
  throughProfile,
  toolOf,
  type AccountKey,
  type AccountsPatch,
  type Choices,
  type MatrixAccount,
} from '../lib/accountMatrix';
import { useT } from '../lib/i18n';
import { fiveHour } from '../lib/leadRunner';
import { projectLabel } from '../lib/projectName';
import { cn, errorMessage } from '../lib/utils';
import { ChoiceChip } from './ChoiceChip';
import { PlaceChips } from './PlaceChips';
import { ServerNote, useServer } from './ServerOff';
import { openSettingsSection } from './SettingsPage';
import { aiLabel } from './state';
import { accountKind } from './ToolAccounts';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Input } from './ui/input';
import { Select, SelectOption } from './ui/select';
import { SettingNote, SettingRow } from './ui/settings';

// Account profiles (internal/state/accountprofiles.go): a named set of
// account choices across every AI tool, and the places its projects' agents may
// run (T.ProfilePlaces), which each project uses instead of choosing them
// itself. Settings → Profiles makes and edits them (AccountProfiles) and says
// which project uses which (ProjectProfiles); a project's Settings shows and changes its own
// (ProjectProfileRow), and can choose one tool's accounts itself.
//
// Every change shows at once (optimistic): the query's data is changed
// first, the save goes out, and only a failed save puts it back, with the
// reason. Nothing waits on the projects list being read again, which reads
// every project's repository.

type Column = MatrixAccount & { detail?: string; expired?: boolean; reading?: T.ClaudeLimit };
type Table = { key: AccountKey; title: string; accounts: Column[] };

const profilesKey = ['accountProfiles'];

function tables(auth: T.AuthStatus | undefined, limits: Record<string, T.ClaudeLimit[] | undefined>, t: ReturnType<typeof useT>): Table[] {
  if (!auth) return [];
  const reading = (tool: string, name: string) => limits[tool]?.find((l) => l.account === name);
  const out: Table[] = [];
  if (auth.claudeAccounts.length > 0) {
    out.push({
      key: 'claude',
      title: aiLabel('claude'),
      accounts: auth.claudeAccounts.map((a) => ({ name: a.name, default: a.default, expired: a.valid === 'rejected', reading: reading('claude', a.name) })),
    });
  }
  const tool = (key: string, accounts: T.ToolAccount[]) => {
    if (accounts.length === 0) return;
    out.push({
      key,
      title: aiLabel(key),
      accounts: accounts.map((a) => ({ name: a.name, default: a.default, detail: accountKind(t, a), expired: a.expired, reading: reading(key, a.name) })),
    });
  };
  tool('codex', auth.codexAccounts ?? []);
  tool('cursor', auth.cursorAccounts ?? []);
  tool('gemini', auth.geminiAccounts ?? []);
  tool('copilot', auth.copilotAccounts ?? []);
  const providers = [...new Set((auth.openCodeAccounts ?? []).map((a) => a.provider ?? ''))].sort();
  for (const provider of providers) {
    const accounts = (auth.openCodeAccounts ?? []).filter((a) => (a.provider ?? '') === provider);
    out.push({
      key: `opencode/${provider}`,
      title: `${aiLabel('opencode')} · ${provider}`,
      accounts: accounts.map((a) => ({ name: a.name, default: a.default, detail: accountKind(t, a), expired: a.expired })),
    });
  }
  return out;
}

function useTables(): { tables: Table[]; pending: boolean } {
  const t = useT();
  const auth = useQuery({ queryKey: ['auth'], queryFn: api.auth });
  const claudeLimits = useQuery({ queryKey: ['claudeLimits'], queryFn: api.claudeLimits, refetchInterval: 60_000 });
  const codexLimits = useQuery({ queryKey: ['codexLimits'], queryFn: api.codexLimits, refetchInterval: 60_000 });
  return { tables: tables(auth.data, { claude: claudeLimits.data, codex: codexLimits.data }, t), pending: auth.isPending };
}

// AccountChips is one tool's accounts for a profile or a project: a tick
// allows an account, the star makes it the one new agents and the chat
// start on.
function AccountChips({ choices, table, onPatch, who, titled = true }: { choices: Choices; table: Table; onPatch: (patch: AccountsPatch) => void; who: string; titled?: boolean }) {
  const t = useT();
  const def = effectiveDefault(choices, table.key, table.accounts);
  const limited = allowedList(choices, table.key).length > 0;
  return (
    <div className="grid min-w-0 gap-1.5 border-b border-line-faint py-2.5 last:border-b-0 sm:grid-cols-[10rem_minmax(0,1fr)] sm:gap-3" data-account-table={table.key}>
      <div className="min-w-0 pt-1">
        {titled && <div className="truncate text-ui font-medium text-title">{table.title}</div>}
        {!limited && <div className="text-caption text-subtle">{t('accounts.matrix.every')}</div>}
      </div>
      <div className="flex min-w-0 flex-wrap gap-1.5">
        {table.accounts.map((a) => {
          const on = isAllowed(choices, table.key, a.name);
          const toggle = togglePatch(choices, table.key, table.accounts, a.name);
          const isDefault = on && a.name === def;
          return (
            <ChoiceChip
              key={a.name}
              id={a.name}
              name={a.name}
              on={on}
              isDefault={isDefault}
              allowLabel={t('accounts.matrix.allow', { project: who, account: a.name })}
              defaultLabel={t('accounts.matrix.makeDefault', { project: who, account: a.name })}
              defaultTip={isDefault ? t('accounts.matrix.isDefault') : t('accounts.matrix.makeDefaultShort')}
              lastOne={t('accounts.matrix.lastOne')}
              onToggle={toggle ? () => onPatch(toggle) : undefined}
              onDefault={() => onPatch(defaultPatch(choices, table.key, a.name))}
            >
              {a.default && <Badge variant="brand">{t('accounts.matrix.machineDefault')}</Badge>}
              {a.expired && <Badge variant="danger">{t('settings.toolAccounts.expired')}</Badge>}
              <Usage reading={a.reading} />
            </ChoiceChip>
          );
        })}
      </div>
    </div>
  );
}

// Usage is an account's five-hour window, when its tool reports one.
function Usage({ reading }: { reading?: T.ClaudeLimit }) {
  const t = useT();
  const now = fiveHour(reading);
  if (now === null) return null;
  return (
    <span className="ml-1 flex items-center gap-1 text-caption text-subtle" data-usage title={t('accounts.matrix.usage', { pct: Math.round(now * 100) })}>
      <span className="h-1 w-8 overflow-hidden rounded-full bg-surface-strong" aria-hidden>
        <span className={cn('block h-full rounded-full', now >= 0.9 ? 'bg-rose-400' : now >= 0.7 ? 'bg-amber-400' : 'bg-brand-400')} style={{ width: `${Math.max(now * 100, 2)}%` }} />
      </span>
      {Math.round(now * 100)}%
    </span>
  );
}

// optimistic changes one query's data at once and returns how to put it
// back: what a mutation's onMutate does before its save goes out.
async function optimistic<D>(queryClient: QueryClient, key: readonly unknown[], change: (data: D) => D): Promise<() => void> {
  await queryClient.cancelQueries({ queryKey: key });
  const before = queryClient.getQueryData<D>(key);
  if (before !== undefined) queryClient.setQueryData<D>(key, change(before));
  return () => queryClient.setQueryData(key, before);
}

// saveFailed rolls back and says why, then reads the truth again.
function saveFailed(queryClient: QueryClient, err: unknown, rollbacks: (() => void)[] | undefined, keys: string[][]) {
  for (const undo of [...(rollbacks ?? [])].reverse()) undo();
  toast.error(errorMessage(err));
  for (const key of keys) void queryClient.invalidateQueries({ queryKey: key });
}

// useProfileSave changes a profile's accounts: shown at once, saved behind.
// The projects using it read through it again when the daemon says they
// changed (EventProject), without anything waiting for that.
function useProfileSave() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationKey: ['saveAccountProfile'],
    mutationFn: ({ id, patch }: { id: number; patch: T.UpdateAccountProfileRequest }) => api.updateAccountProfile(id, patch),
    onMutate: async ({ id, patch }) => {
      const undoProfiles = await optimistic<T.AccountProfile[]>(queryClient, profilesKey, (list) =>
        list.map((p) => (p.id === id ? { ...applyPatch(p, patch), name: patch.name ?? p.name, places: { ...p.places, ...patch.places } } : p)),
      );
      const profile = queryClient.getQueryData<T.AccountProfile[]>(profilesKey)?.find((p) => p.id === id);
      const undoProjects = profile
        ? await optimistic<T.Project[]>(queryClient, ['projects'], (list) => list.map((p) => (p.accountProfile === id ? throughProfile(p, profile) : p)))
        : () => {};
      return [undoProfiles, undoProjects];
    },
    onError: (err, _vars, rollbacks) => saveFailed(queryClient, err, rollbacks, [profilesKey, ['projects']]),
    // Which profiles use a place is read with the places.
    onSuccess: (_saved, { patch }) => void (patch.places && queryClient.invalidateQueries({ queryKey: ['places'] })),
  });
}

// useAssign makes projects use a profile, at once.
export function useAssignProfile() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationKey: ['assignAccountProfile'],
    mutationFn: ({ id, projects }: { id: number; projects: string[] }) => api.assignAccountProfile(id, projects),
    onMutate: async ({ id, projects }) => {
      const profile = queryClient.getQueryData<T.AccountProfile[]>(profilesKey)?.find((p) => p.id === id);
      const undoProjects = profile
        ? await optimistic<T.Project[]>(queryClient, ['projects'], (list) => list.map((p) => (projects.includes(p.name) ? throughProfile(p, profile) : p)))
        : () => {};
      const undoProfiles = await optimistic<T.AccountProfile[]>(queryClient, profilesKey, (list) =>
        list.map((p) => ({ ...p, projects: p.id === id ? [...new Set([...p.projects, ...projects])].sort() : p.projects.filter((n) => !projects.includes(n)) })),
      );
      return [undoProjects, undoProfiles];
    },
    onError: (err, _vars, rollbacks) => saveFailed(queryClient, err, rollbacks, [profilesKey, ['projects']]),
  });
}

// AccountProfiles makes, renames, duplicates and removes profiles, and edits
// everything each one is on one page: its accounts per tool, its places, and
// the projects that use it.
export function AccountProfiles() {
  const t = useT();
  const queryClient = useQueryClient();
  const profiles = useQuery({ queryKey: profilesKey, queryFn: api.accountProfiles });
  const { tables: all, pending } = useTables();
  const [selected, setSelected] = useState<number | null>(null);
  const server = useServer();
  const save = useProfileSave();
  const refresh = () => Promise.all([profilesKey, ['projects']].map((key) => queryClient.invalidateQueries({ queryKey: key })));
  const create = useMutation({
    mutationFn: (req: T.CreateAccountProfileRequest) => api.createAccountProfile(req),
    onSuccess: (made) => {
      queryClient.setQueryData<T.AccountProfile[]>(profilesKey, (list) => [...(list ?? []), made]);
      setSelected(made.id);
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const remove = useMutation({
    mutationFn: (id: number) => api.deleteAccountProfile(id),
    onMutate: async (id) => {
      setSelected(null);
      return [await optimistic<T.AccountProfile[]>(queryClient, profilesKey, (list) => list.filter((p) => p.id !== id))];
    },
    onError: (err, _id, rollbacks) => saveFailed(queryClient, err, rollbacks, [profilesKey]),
    onSettled: () => void refresh(),
  });

  if (profiles.isPending || pending) return <p className="px-5 py-4 text-ui text-muted">{t('common.loading')}</p>;
  const list = profiles.data ?? [];
  const current = list.find((p) => p.id === selected) ?? list[0];
  const freeName = (base: string) => {
    const taken = new Set(list.map((p) => p.name.toLowerCase()));
    if (!taken.has(base.toLowerCase())) return base;
    for (let n = 2; ; n++) if (!taken.has(`${base} ${n}`.toLowerCase())) return `${base} ${n}`;
  };

  return (
    <div className="grid min-w-0 gap-4 px-5 py-4" data-account-profiles>
      <div className="flex min-w-0 flex-wrap items-center gap-1.5" role="tablist" aria-label={t('accounts.profiles.label')}>
        {list.map((p) => (
          <button
            key={p.id}
            type="button"
            role="tab"
            aria-selected={p.id === current?.id}
            onClick={() => setSelected(p.id)}
            data-profile-tab={p.name}
            className={cn(
              'flex min-w-0 max-w-56 items-center gap-1.5 rounded-lg border px-2.5 py-1 text-ui transition',
              p.id === current?.id ? 'border-line-strong bg-surface-strong text-title' : 'border-line-faint text-secondary hover:bg-surface',
            )}
          >
            <span className="truncate">{p.name}</span>
            <span className="text-caption text-subtle">{p.projects.length}</span>
          </button>
        ))}
        <Button size="sm" variant="ghost" disabled={create.isPending} onClick={() => create.mutate({ name: freeName(t('accounts.profiles.newName')) })} data-new-profile>
          <Plus />
          {t('accounts.profiles.new')}
        </Button>
      </div>
      {current && (
        <section className="grid min-w-0 gap-2 rounded-xl border border-line px-4 py-3" data-profile-editor={current.name}>
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <ProfileName key={current.id} profile={current} onRename={(name) => save.mutate({ id: current.id, patch: { name } })} />
            {current.default && <Badge variant="brand">{t('accounts.profiles.forNew')}</Badge>}
            <span className="text-caption text-subtle">{t('accounts.profiles.usedBy', { count: current.projects.length })}</span>
            <div className="ml-auto flex items-center gap-1">
              <Button size="sm" variant="ghost" disabled={create.isPending} onClick={() => create.mutate({ name: freeName(t('accounts.profiles.copyName', { name: current.name })), from: current.id })} data-duplicate-profile>
                <Copy />
                {t('accounts.profiles.duplicate')}
              </Button>
              <DeleteProfile profile={current} onDelete={() => remove.mutate(current.id)} />
            </div>
          </div>
          <ProfilePart id="accounts" title={t('accounts.profiles.accounts')} hint={t('accounts.profiles.accountsHint')}>
            {all.length === 0 ? (
              <p className="text-ui text-muted">{t('accounts.matrix.noAccounts')}</p>
            ) : (
              all.map((table) => <AccountChips key={table.key} choices={current} table={table} who={current.name} onPatch={(patch) => save.mutate({ id: current.id, patch })} />)
            )}
          </ProfilePart>
          {current.places && (
            <ProfilePart id="places" title={t('accounts.profiles.places')} hint={server ? undefined : t('accounts.profiles.placesHint')}>
              {/* A server has one place, its pool, and refuses choosing any. */}
              {server ? <ServerNote server={server} className="py-2" /> : <PlaceChips choices={current.places} who={current.name} onPatch={(places) => save.mutate({ id: current.id, patch: { places } })} />}
            </ProfilePart>
          )}
          <ProfilePart id="projects" title={t('accounts.profiles.projects')}>
            <ProfileProjects profile={current} fallback={list.find((p) => p.default)} />
          </ProfilePart>
        </section>
      )}
      <p className="text-caption leading-relaxed text-subtle">{t('accounts.profiles.note')}</p>
    </div>
  );
}

function ProfilePart({ id, title, hint, children }: { id: string; title: string; hint?: string; children: ReactNode }) {
  return (
    <section className="grid min-w-0 gap-0.5 border-t border-line-faint pt-3" data-profile-part={id}>
      <h3 className="text-ui font-medium text-title">{title}</h3>
      {hint && <p className="text-caption text-subtle">{hint}</p>}
      <div className="min-w-0">{children}</div>
    </section>
  );
}

// ProfileProjects is the projects that use a profile. Every project uses one,
// so one taken off goes to the profile new projects get, and that profile's
// own only leave it by joining another.
const shownProjects = 12;
function ProfileProjects({ profile, fallback }: { profile: T.AccountProfile; fallback?: T.AccountProfile }) {
  const t = useT();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const assign = useAssignProfile();
  const [all, setAll] = useState(false);
  const list = (projects.data ?? []).filter((p) => p.name !== '');
  const using = list.filter((p) => p.accountProfile === profile.id);
  const others = list.filter((p) => p.accountProfile !== profile.id);
  const shown = all ? using : using.slice(0, shownProjects);
  return (
    <div className="grid min-w-0 gap-2 py-2" data-profile-projects={using.length}>
      {using.length === 0 && <p className="text-caption text-subtle">{t('accounts.profiles.noProjects')}</p>}
      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
        {shown.map((p) => {
          const own = ownParts(t, p);
          return (
            <span key={p.name} className="inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-lg border border-line-faint px-2 py-1 text-ui text-secondary" data-profile-project={p.name}>
              <FolderGit2 className="size-3.5 shrink-0 text-subtle" />
              <button type="button" className="min-w-0 truncate hover:text-primary hover:underline" onClick={() => openSettingsSection(`project:${p.name}`, 'ai-accounts')}>
                {projectLabel(p)}
              </button>
              {own && <span className="shrink-0 text-caption text-subtle">{t('accounts.profiles.overrides', { tools: own })}</span>}
              {fallback && !profile.default && (
                <button
                  type="button"
                  aria-label={t('accounts.profiles.moveTo', { project: projectLabel(p), profile: fallback.name })}
                  title={t('accounts.profiles.moveTo', { project: projectLabel(p), profile: fallback.name })}
                  className="shrink-0 rounded text-faint hover:text-primary"
                  onClick={() => assign.mutate({ id: fallback.id, projects: [p.name] })}
                >
                  <X className="size-3.5" />
                </button>
              )}
            </span>
          );
        })}
        {using.length > shownProjects && (
          <button type="button" className="text-caption text-brand-300 hover:underline" aria-expanded={all} onClick={() => setAll((v) => !v)}>
            {all ? t('pools.users.fewer') : t('pools.users.more', { count: using.length - shownProjects })}
          </button>
        )}
      </div>
      {others.length > 0 && (
        <div className="w-56 max-w-full">
          <Select value="" placeholder={t('accounts.profiles.addProject')} aria-label={t('accounts.profiles.addProject')} onChange={(name) => assign.mutate({ id: profile.id, projects: [name] })}>
            {others.map((p) => (
              <SelectOption key={p.name} value={p.name}>
                {projectLabel(p)}
              </SelectOption>
            ))}
          </Select>
        </div>
      )}
    </div>
  );
}

// ownParts names what a project chooses itself instead of taking it from its
// profile; undefined when that is nothing.
function ownParts(t: ReturnType<typeof useT>, project: T.Project): string | undefined {
  const parts = (project.accountOverrides ?? []).map(aiLabel);
  if (project.places?.ownAllowed || project.places?.ownDefault) parts.push(t('accounts.profiles.ownPlaces'));
  return parts.length ? parts.join(', ') : undefined;
}

function ProfileName({ profile, onRename }: { profile: T.AccountProfile; onRename: (name: string) => void }) {
  const t = useT();
  const [name, setName] = useState(profile.name);
  const commit = () => {
    const next = name.trim();
    if (next && next !== profile.name) onRename(next);
    else setName(profile.name);
  };
  return (
    <Input
      value={name}
      aria-label={t('accounts.profiles.name')}
      onChange={(e) => setName(e.target.value)}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.key === 'Enter') e.currentTarget.blur();
        if (e.key === 'Escape') setName(profile.name);
      }}
      className="h-8 w-56 max-w-full font-medium"
      data-profile-name
    />
  );
}

// DeleteProfile asks once, inline: its projects move to the default profile.
function DeleteProfile({ profile, onDelete }: { profile: T.AccountProfile; onDelete: () => void }) {
  const t = useT();
  const [asking, setAsking] = useState(false);
  if (profile.default) {
    return (
      <Button size="sm" variant="ghost" disabled title={t('accounts.profiles.cantDelete')}>
        <Trash2 />
        {t('accounts.profiles.delete')}
      </Button>
    );
  }
  if (!asking) {
    return (
      <Button size="sm" variant="danger" onClick={() => setAsking(true)} data-delete-profile>
        <Trash2 />
        {t('accounts.profiles.delete')}
      </Button>
    );
  }
  return (
    <span className="flex items-center gap-1 text-caption text-subtle">
      {t('accounts.profiles.deleteQuestion', { count: profile.projects.length })}
      <Button size="sm" variant="destructive" onClick={onDelete} data-confirm-delete-profile>
        {t('accounts.profiles.delete')}
      </Button>
      <Button size="sm" variant="ghost" onClick={() => setAsking(false)}>
        {t('common.cancel')}
      </Button>
    </span>
  );
}

// ProjectProfiles is every project with the profile it uses, one select
// each, and several at once: tick them, pick a profile.
export function ProjectProfiles() {
  const t = useT();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const profiles = useQuery({ queryKey: profilesKey, queryFn: api.accountProfiles });
  const assign = useAssignProfile();
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [filter, setFilter] = useState('');
  const list = useMemo(() => (projects.data ?? []).filter((p) => p.name !== ''), [projects.data]);
  const shown = list.filter((p) => !filter.trim() || projectLabel(p).toLowerCase().includes(filter.trim().toLowerCase()));

  if (projects.isPending || profiles.isPending) return <p className="px-5 py-4 text-ui text-muted">{t('common.loading')}</p>;
  if (list.length === 0) return <p className="px-5 py-4 text-ui text-muted">{t('accounts.matrix.noProjects')}</p>;
  const all = profiles.data ?? [];
  const allShownPicked = shown.length > 0 && shown.every((p) => picked.has(p.name));
  const toggle = (name: string) =>
    setPicked((prev) => {
      const next = new Set(prev);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return next;
    });

  return (
    <div className="grid min-w-0 gap-3 px-5 py-4" data-project-profiles>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <Input value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={t('accounts.profiles.filter')} aria-label={t('accounts.profiles.filter')} className="h-8 w-56 max-w-full" />
        {picked.size > 0 && (
          <div className="flex min-w-0 flex-wrap items-center gap-2" data-bulk-assign>
            <span className="text-ui text-secondary">{t('accounts.profiles.picked', { count: picked.size })}</span>
            <Select
              value=""
              placeholder={t('accounts.profiles.assignTo')}
              aria-label={t('accounts.profiles.assignTo')}
              onChange={(id) => {
                assign.mutate({ id: Number(id), projects: [...picked] });
                setPicked(new Set());
              }}
            >
              {all.map((p) => (
                <SelectOption key={p.id} value={String(p.id)}>
                  {p.name}
                </SelectOption>
              ))}
            </Select>
            <Button size="sm" variant="ghost" onClick={() => setPicked(new Set())}>
              {t('common.cancel')}
            </Button>
          </div>
        )}
      </div>
      <div className="min-w-0 overflow-x-auto rounded-xl border border-line">
        <table className="w-full border-collapse text-ui">
          <thead>
            <tr className="border-b border-line-faint bg-surface-faint text-left">
              <th scope="col" className="w-8 px-3 py-2">
                <input
                  type="checkbox"
                  aria-label={t('accounts.profiles.pickAll')}
                  checked={allShownPicked}
                  onChange={() => setPicked(allShownPicked ? new Set() : new Set(shown.map((p) => p.name)))}
                  className="accent-brand-500"
                />
              </th>
              <th scope="col" className="px-3 py-2 font-normal text-subtle">
                {t('accounts.matrix.project')}
              </th>
              <th scope="col" className="px-3 py-2 font-normal text-subtle">
                {t('accounts.profiles.profile')}
              </th>
            </tr>
          </thead>
          <tbody>
            {shown.map((p) => (
              <tr key={p.name} className="border-b border-line-faint last:border-b-0" data-project-row={p.name}>
                <td className="px-3 py-1.5">
                  <input type="checkbox" aria-label={projectLabel(p)} checked={picked.has(p.name)} onChange={() => toggle(p.name)} className="accent-brand-500" data-pick={p.name} />
                </td>
                <th scope="row" className="max-w-64 truncate px-3 py-1.5 text-left font-normal text-secondary">
                  {projectLabel(p)}
                  {ownParts(t, p) && <div className="truncate text-caption text-subtle">{t('accounts.profiles.overrides', { tools: ownParts(t, p)! })}</div>}
                </th>
                <td className="px-3 py-1.5">
                  <ProfileSelect project={p} profiles={all} onChange={(id) => assign.mutate({ id, projects: [p.name] })} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function ProfileSelect({ project, profiles, onChange, id }: { project: T.Project; profiles: T.AccountProfile[]; onChange: (id: number) => void; id?: string }) {
  const t = useT();
  return (
    <Select id={id} value={String(project.accountProfile)} aria-label={t('accounts.profiles.profileOf', { project: projectLabel(project) })} onChange={(v) => onChange(Number(v))}>
      {profiles.map((p) => (
        <SelectOption key={p.id} value={String(p.id)}>
          {p.name}
        </SelectOption>
      ))}
    </Select>
  );
}

// useProjectAccountsSave changes a project's own accounts for a tool it
// overrides, or which tools it overrides: shown at once, saved behind.
function useProjectAccountsSave(project: T.Project) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (patch: T.UpdateProjectRequest) => api.updateProject(project.name, patch),
    onMutate: async (patch) => {
      const profile = queryClient.getQueryData<T.AccountProfile[]>(profilesKey)?.find((p) => p.id === project.accountProfile);
      return [
        await optimistic<T.Project[]>(queryClient, ['projects'], (list) =>
          list.map((p) => {
            if (p.name !== project.name) return p;
            if (patch.accountOverrides) {
              const next = { ...p, accountOverrides: patch.accountOverrides };
              return profile ? throughProfile(next, profile) : next;
            }
            const touched = new Set([
              ...Object.keys(patch.allowedAccounts ?? {}).map(toolOf),
              ...(['claude', 'codex', 'cursor', 'gemini', 'copilot'] as const).filter((tool) => patch[`${tool}Account`] !== undefined),
              ...(patch.openCodeAccounts ? ['opencode'] : []),
            ]);
            return { ...applyPatch(p, patch), accountOverrides: [...new Set([...(p.accountOverrides ?? []), ...touched])].sort() };
          }),
        ),
      ];
    },
    onSuccess: (saved) => queryClient.setQueryData<T.Project[]>(['projects'], (list) => list?.map((p) => (p.name === saved.name ? { ...p, ...saved } : p))),
    onError: (err, _patch, rollbacks) => saveFailed(queryClient, err, rollbacks, [['projects']]),
  });
}

// ProjectProfileRow is a project's profile in its own Settings: which one it
// uses, a way to the profiles, and each tool's accounts as the project gets
// them, any of which it can choose itself instead.
export function ProjectProfileRow({ project }: { project: T.Project }) {
  const t = useT();
  const profiles = useQuery({ queryKey: profilesKey, queryFn: api.accountProfiles });
  const assign = useAssignProfile();
  const save = useProjectAccountsSave(project);
  const { tables: all } = useTables();
  const overrides = project.accountOverrides ?? [];
  const tools = [...new Set(all.map((table) => toolOf(table.key)))];
  const setOverride = (tool: string, on: boolean) =>
    save.mutate({ accountOverrides: on ? [...new Set([...overrides, tool])].sort() : overrides.filter((x) => x !== tool) });

  return (
    <div className="grid min-w-0 gap-2" data-project-profile>
      <SettingRow htmlFor="project-account-profile" label={t('accounts.profiles.profile')} description={t('accounts.profiles.projectDescription', { name: projectLabel(project) })}>
        <div className="flex flex-wrap items-center gap-2">
          {profiles.data && <ProfileSelect id="project-account-profile" project={project} profiles={profiles.data} onChange={(id) => assign.mutate({ id, projects: [project.name] })} />}
          <Button size="sm" variant="ghost" onClick={() => openSettingsSection('profiles', 'account-profiles')} data-open-ai-accounts>
            {t('accounts.profiles.edit')}
          </Button>
        </div>
      </SettingRow>
      {tools.length > 0 && (
        <div className="grid min-w-0 gap-1" data-project-tools>
          {tools.map((tool) => {
            const own = overrides.includes(tool);
            const keys = all.filter((table) => toolOf(table.key) === tool);
            return (
              <div key={tool} className="grid min-w-0 gap-1 rounded-lg border border-line-faint px-3 py-2" data-project-tool={tool}>
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <span className="text-ui font-medium text-title">{aiLabel(tool)}</span>
                  {!own && <span className="min-w-0 truncate text-caption text-subtle">{summary(t, project, keys)}</span>}
                  {own && <Badge variant="info">{t('accounts.profiles.ownChoice')}</Badge>}
                  <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setOverride(tool, !own)} data-override={tool}>
                    {own ? t('accounts.profiles.useProfile', { profile: project.accountProfileName }) : t('accounts.profiles.chooseHere')}
                  </Button>
                </div>
                {own && keys.map((table) => <AccountChips key={table.key} choices={project} table={table} titled={keys.length > 1} who={projectLabel(project)} onPatch={(patch) => save.mutate(patch)} />)}
              </div>
            );
          })}
        </div>
      )}
      {(save.error || assign.error) && <SettingNote tone="error">{errorMessage(save.error ?? assign.error)}</SettingNote>}
    </div>
  );
}

// summary says what a tool's accounts are for a project through its profile:
// the default it starts on, and what else it may use.
function summary(t: ReturnType<typeof useT>, project: T.Project, keys: Table[]): string {
  return keys
    .map((table) => {
      const def = effectiveDefault(project, table.key, table.accounts) ?? '';
      const allowed = table.accounts.filter((a) => isAllowed(project, table.key, a.name)).map((a) => a.name);
      const rest = allowed.filter((n) => n !== def);
      const what = allowed.length === table.accounts.length && table.accounts.length > 1 ? t('accounts.profiles.summaryEvery', { account: def }) : rest.length ? t('accounts.profiles.summaryAlso', { account: def, others: rest.join(', ') }) : def;
      return keys.length > 1 ? `${table.title.split(' · ')[1] ?? table.title}: ${what}` : what;
    })
    .join(' · ');
}
