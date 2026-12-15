import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, Star } from 'lucide-react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { allowedList, effectiveDefault, isAllowed, togglePatch, defaultPatch, type AccountKey, type MatrixAccount } from '../lib/accountMatrix';
import { useT } from '../lib/i18n';
import { fiveHour } from '../lib/leadRunner';
import { projectLabel } from '../lib/projectName';
import { cn, errorMessage } from '../lib/utils';
import { aiLabel } from './state';
import { accountKind } from './ToolAccounts';
import { Badge } from './ui/badge';
import { SettingNote } from './ui/settings';

// AccountsByProject is the one place that says which accounts each project's
// agents and chat may use, and which one they start on: a table per AI tool
// (OpenCode's per provider), a row per project and a column per account.
// A tick allows the account; the star makes it the project's default. The
// accounts themselves are signed in, renamed and removed in the cards above.

type Column = MatrixAccount & { detail?: string; expired?: boolean; reading?: T.ClaudeLimit };
type Table = { key: AccountKey; title: string; accounts: Column[] };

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

export function AccountsByProject() {
  const t = useT();
  const queryClient = useQueryClient();
  const auth = useQuery({ queryKey: ['auth'], queryFn: api.auth });
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const claudeLimits = useQuery({ queryKey: ['claudeLimits'], queryFn: api.claudeLimits, refetchInterval: 60_000 });
  const codexLimits = useQuery({ queryKey: ['codexLimits'], queryFn: api.codexLimits, refetchInterval: 60_000 });
  const save = useMutation({
    mutationFn: ({ project, patch }: { project: string; patch: T.UpdateProjectRequest }) => api.updateProject(project, patch),
    onSettled: async () => {
      await Promise.all(['projects', 'chatRunners'].map((k) => queryClient.invalidateQueries({ queryKey: [k] })));
    },
  });
  const all = tables(auth.data, { claude: claudeLimits.data, codex: codexLimits.data }, t);
  const list = (projects.data ?? []).filter((p) => p.name !== '');

  if (auth.isPending || projects.isPending) return <p className="px-5 py-4 text-ui text-muted">{t('common.loading')}</p>;
  if (all.length === 0) return <p className="px-5 py-4 text-ui text-muted">{t('accounts.matrix.noAccounts')}</p>;
  if (list.length === 0) return <p className="px-5 py-4 text-ui text-muted">{t('accounts.matrix.noProjects')}</p>;

  return (
    <div className="grid min-w-0 gap-5 px-5 py-4" data-accounts-matrix>
      {all.map((table) => (
        <section key={table.key} className="grid min-w-0 gap-2" data-account-table={table.key}>
          <h4 className="text-ui font-medium text-title">{table.title}</h4>
          <div className="min-w-0 overflow-x-auto rounded-xl border border-line">
            <table className="w-full border-collapse text-ui">
              <thead>
                <tr className="border-b border-line-faint bg-surface-faint text-left">
                  <th scope="col" className="px-3 py-2 font-normal text-subtle">
                    {t('accounts.matrix.project')}
                  </th>
                  {table.accounts.map((a) => (
                    <th key={a.name} scope="col" className="min-w-28 px-3 py-2 align-bottom font-normal" data-account-column={a.name}>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="font-mono text-secondary">{a.name}</span>
                        {a.default && <Badge variant="brand">{t('accounts.matrix.machineDefault')}</Badge>}
                        {a.expired && <Badge variant="danger">{t('settings.toolAccounts.expired')}</Badge>}
                      </div>
                      {a.detail && <div className="truncate text-caption text-subtle">{a.detail}</div>}
                      <Usage reading={a.reading} />
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {list.map((p) => {
                  const def = effectiveDefault(p, table.key, table.accounts);
                  const limited = allowedList(p, table.key).length > 0;
                  return (
                    <tr key={p.name} className="border-b border-line-faint last:border-b-0" data-project-row={p.name}>
                      <th scope="row" className="max-w-48 truncate px-3 py-2 text-left font-normal text-secondary">
                        {projectLabel(p)}
                        {!limited && <div className="text-caption text-subtle">{t('accounts.matrix.every')}</div>}
                      </th>
                      {table.accounts.map((a) => {
                        const on = isAllowed(p, table.key, a.name);
                        const toggle = togglePatch(p, table.key, table.accounts, a.name);
                        const isDefault = on && a.name === def;
                        const busy = save.isPending && save.variables?.project === p.name;
                        return (
                          <td key={a.name} className="px-3 py-2">
                            <div className="flex items-center gap-1">
                              <button
                                type="button"
                                aria-pressed={on}
                                aria-label={t('accounts.matrix.allow', { project: projectLabel(p), account: a.name })}
                                title={toggle ? undefined : t('accounts.matrix.lastOne')}
                                disabled={busy || !toggle}
                                onClick={() => toggle && save.mutate({ project: p.name, patch: toggle })}
                                data-allow={`${p.name}/${a.name}`}
                                className={cn(
                                  'flex size-6 items-center justify-center rounded-md border border-line text-muted transition hover:bg-surface disabled:cursor-default disabled:opacity-60',
                                  on && 'border-transparent bg-surface-strong text-title',
                                )}
                              >
                                {on && <Check className="size-3.5" />}
                              </button>
                              {on && (
                                <button
                                  type="button"
                                  role="radio"
                                  aria-checked={isDefault}
                                  aria-label={t('accounts.matrix.makeDefault', { project: projectLabel(p), account: a.name })}
                                  title={isDefault ? t('accounts.matrix.isDefault') : t('accounts.matrix.makeDefaultShort')}
                                  disabled={busy || isDefault}
                                  onClick={() => save.mutate({ project: p.name, patch: defaultPatch(p, table.key, a.name) })}
                                  data-default={`${p.name}/${a.name}`}
                                  className={cn(
                                    'flex size-6 items-center justify-center rounded-md text-faint transition hover:bg-surface hover:text-secondary disabled:cursor-default',
                                    isDefault && 'text-brand-400',
                                  )}
                                >
                                  <Star className={cn('size-3.5', isDefault && 'fill-current')} />
                                </button>
                              )}
                            </div>
                          </td>
                        );
                      })}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </section>
      ))}
      <p className="text-caption leading-relaxed text-subtle">{t('accounts.matrix.note')}</p>
      {save.error && <SettingNote tone="error">{errorMessage(save.error)}</SettingNote>}
    </div>
  );
}

// Usage is an account's five-hour window, when its tool reports one.
function Usage({ reading }: { reading?: T.ClaudeLimit }) {
  const t = useT();
  const now = fiveHour(reading);
  if (now === null) return null;
  return (
    <div className="mt-1 flex items-center gap-1.5 text-caption text-subtle" data-usage>
      <div className="h-1 w-12 overflow-hidden rounded-full bg-surface-strong" aria-hidden>
        <div className={cn('h-full rounded-full', now >= 0.9 ? 'bg-rose-400' : now >= 0.7 ? 'bg-amber-400' : 'bg-brand-400')} style={{ width: `${Math.max(now * 100, 2)}%` }} />
      </div>
      {t('accounts.matrix.usage', { pct: Math.round(now * 100) })}
    </div>
  );
}
