import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Eye, EyeOff, Globe, KeyRound, LoaderCircle, Lock, Plus, Settings2, Share2, X } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api, globalSecrets } from '../lib/api';
import { formatDateTime, t as tt, useT } from '../lib/i18n';
import { projectLabel } from '../lib/projectName';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { BrowserCookiesCard } from './BrowserCookies';
import { ConfirmDialog } from './ConfirmDialog';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Card, Code, Notice } from './ui/card';
import { Field, Input } from './ui/input';
import { Select, SelectOption } from './ui/select';
import { Switch } from './ui/switch';
import { Tip } from './ui/tooltip';
import { AIToolSecretWarning } from './ToolCredential';

// Secrets, a section of a project's or an agent's Settings tab, and of the
// app's Settings: API keys and tokens handed to every agent of every project
// (global), to a project's agents, or to one agent. A target is globalSecrets,
// "pawly" or "pawly/agent-01". Of secrets of one name, the narrower scope is
// what an agent gets (agent > project > shared > global): a global one a project or an
// agent overrides is still listed, marked overridden.
//
// The value field is write-only, and not because the app hides it: the daemon
// has no route that returns a value, so there is nothing here to reveal. What
// the page can show is a name, where it applies, when it was last set, and
// which agents have it.

// embedded drops the tab's own scrolling and margins, inside a Settings page.
export function SecretsTab({ target, embedded }: { target: string; embedded?: boolean }) {
  const t = useT();
  const queryClient = useQueryClient();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const forGlobal = target === globalSecrets;
  const forAgent = !forGlobal && target.includes('/');
  const scope: T.Secret['scope'] = forGlobal ? 'global' : forAgent ? 'agent' : 'project';
  const secrets = useQuery({ queryKey: ['secrets', target], queryFn: () => api.secrets(target) });
  const [deleting, setDeleting] = useState<T.Secret | null>(null);

  // A project's and an agent's lists carry the wider scopes' secrets too,
  // marked with their scope. They are shown above its own, read-only: they
  // belong to the project, or to every project.
  const mine = secrets.data?.filter((s) => s.scope === scope) ?? [];
  const fromGlobal = forGlobal ? [] : (secrets.data?.filter((s) => s.scope === 'global') ?? []);
  const shared = secrets.data?.filter((s) => s.scope === 'shared') ?? [];
  const inherited = forAgent ? (secrets.data?.filter((s) => s.scope === 'project') ?? []) : [];
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['secrets'] });

  return (
    <div className={cn(!embedded && 'h-full overflow-y-auto p-5')}>
      <div className={cn('mx-auto grid gap-4', !embedded && 'max-w-4xl')}>
        <SecretForm target={target} scope={scope} onSaved={refresh} />

        {fromGlobal.length > 0 && (
          <Card
            title={t('agent.secrets.fromGlobal', { count: fromGlobal.length })}
            icon={Globe}
            description={t('agent.secrets.fromGlobalDescription')}
          >
            <ul className="grid gap-2" aria-label={t('agent.secrets.globalList')}>
              {fromGlobal.map((secret) => (
                <SecretRow key={secret.name} secret={secret} />
              ))}
            </ul>
          </Card>
        )}

        {shared.length > 0 && (
          <Card title={t('agent.secrets.fromShared', { count: shared.length })} icon={Share2} description={t('agent.secrets.fromSharedDescription')}>
            <ul className="grid gap-2" aria-label={t('agent.secrets.sharedList')}>
              {shared.map((secret) => (
                <SecretRow key={secret.name} secret={secret} projects={projects.data} />
              ))}
            </ul>
          </Card>
        )}

        {inherited.length > 0 && (
          <Card
            title={t('agent.secrets.fromProject', { count: inherited.length })}
            icon={Lock}
            description={t('agent.secrets.fromProjectDescription')}
          >
            <ul className="grid gap-2" aria-label={t('agent.secrets.projectList')}>
              {inherited.map((secret) => (
                <SecretRow key={secret.name} secret={secret} />
              ))}
            </ul>
          </Card>
        )}

        <Card
          title={
            forGlobal
              ? t('agent.secrets.globalTitle', { count: mine.length })
              : forAgent
                ? t('agent.secrets.ownTitle', { count: mine.length })
                : t('agent.secrets.projectTitle', { count: mine.length })
          }
          icon={KeyRound}
          description={
            forGlobal
              ? t('agent.secrets.globalDescription')
              : forAgent
                ? t('agent.secrets.ownDescription')
                : t('agent.secrets.projectDescription')
          }
        >
          {secrets.error && <Notice>{errorMessage(secrets.error)}</Notice>}
          {secrets.isPending && <p className="py-3 text-sm text-subtle">{t('common.loading')}</p>}
          {!secrets.isPending && mine.length === 0 && (
            <p className="py-3 text-ui leading-relaxed text-subtle">
              {t.rich('agent.secrets.none', { code: (c) => <Code>{c}</Code> })}
            </p>
          )}
          <ul className="grid gap-2" aria-label={t('agent.secrets.list')}>
            {mine.map((secret) => (
              <SecretRow key={secret.name} secret={secret} projects={projects.data} target={target} onSaved={refresh} onDelete={() => setDeleting(secret)} onChanged={refresh} />
            ))}
          </ul>
        </Card>

        {scope === 'project' && <BrowserCookiesCard project={target} />}
      </div>

      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={t('agent.secrets.removeTitle', { name: deleting?.name ?? '' })}
        description={
          deleting?.scope === 'global'
            ? t('agent.secrets.removeGlobal', { name: deleting?.name ?? '' })
            : deleting?.scope === 'project'
              ? [
                  t('agent.secrets.removeProject', { project: projectLabel(deleting?.project ?? '', projects.data) }),
                  deleting?.sharedWith?.length ? t('agent.secrets.removeShared', { projects: labels(deleting.sharedWith, projects.data) }) : '',
                ]
                  .filter(Boolean)
                  .join(' ')
              : t('agent.secrets.removeAgent', { agent: deleting?.agent ?? '' })
        }
        confirmLabel={t('common.remove')}
        destructive
        onConfirm={async () => {
          await api.removeSecret(target, deleting!.name);
          toast(t('agent.secrets.removed', { name: deleting!.name }));
          await refresh();
        }}
      />
    </div>
  );
}

// SecretForm stores a secret. The value box is masked, can be shown while you
// type it, and is cleared as soon as it is stored: there is nothing to come
// back to, since no page can read a stored value.
function SecretForm({ target, scope, onSaved }: { target: string; scope: T.Secret['scope']; onSaved: () => Promise<unknown> }) {
  const t = useT();
  const [name, setName] = useState('');
  const [value, setValue] = useState('');
  const [visible, setVisible] = useState(false);
  const save = useMutation({
    mutationFn: () => api.setSecret(target, name.trim(), value),
    onSuccess: async (secret) => {
      setName('');
      setValue('');
      setVisible(false);
      toast(t('agent.secrets.stored', { name: secret.name }), {
        description: !delivered(secret.delivery)
          ? t('agent.secrets.storedUndelivered')
          : secret.agents.length > 0
            ? t('agent.secrets.writtenInto', { agents: secret.agents.join(', ') })
            : t('agent.secrets.nextAgents'),
      });
      await onSaved();
    },
  });
  const ready = /^[A-Z_][A-Z0-9_]*$/.test(name.trim()) && value !== '';

  return (
    <Card
      title={scope === 'global' ? t('agent.secrets.giveGlobal') : scope === 'agent' ? t('agent.secrets.giveAgent') : t('agent.secrets.giveProject')}
      icon={Plus}
      description={
        scope === 'global'
          ? t('agent.secrets.giveGlobalDescription')
          : scope === 'agent'
            ? t('agent.secrets.giveAgentDescription')
            : t('agent.secrets.giveProjectDescription')
      }
    >
      <form
        className="grid gap-4"
        onSubmit={(event) => {
          event.preventDefault();
          if (ready) save.mutate();
        }}
      >
        <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)]">
          <Field label={t('agent.secrets.name')} htmlFor="secret-name" hint={t('agent.secrets.nameHint')}>
            <Input
              id="secret-name"
              className="font-mono text-ui"
              placeholder="OPENAI_API_KEY"
              autoComplete="off"
              spellCheck={false}
              value={name}
              onChange={(event) => setName(event.target.value.toUpperCase())}
            />
          </Field>
          <Field label={t('agent.secrets.value')} htmlFor="secret-value" hint={t('agent.secrets.valueHint')}>
            <div className="flex items-center gap-2">
              <Input
                id="secret-value"
                type={visible ? 'text' : 'password'}
                className="font-mono text-ui"
                placeholder={t('agent.secrets.valuePlaceholder')}
                autoComplete="off"
                spellCheck={false}
                value={value}
                onChange={(event) => setValue(event.target.value)}
              />
              <Tip label={visible ? t('agent.secrets.hide') : t('agent.secrets.showWhileTyping')}>
                <Button type="button" variant="ghost" size="icon" aria-label={visible ? t('agent.secrets.hideValue') : t('agent.secrets.showValue')} onClick={() => setVisible((v) => !v)}>
                  {visible ? <EyeOff /> : <Eye />}
                </Button>
              </Tip>
            </div>
          </Field>
        </div>
        <AIToolSecretWarning name={name} />
        {save.error && <Notice>{errorMessage(save.error)}</Notice>}
        <div className="flex items-center gap-3">
          <p className="text-xs leading-relaxed text-subtle">
            {t('agent.secrets.note')}
          </p>
          <Button type="submit" variant="primary" className="ml-auto" disabled={!ready || save.isPending}>
            {save.isPending ? <LoaderCircle className="animate-spin" /> : <KeyRound />}
            {t('agent.secrets.store')}
          </Button>
        </div>
      </form>
    </Card>
  );
}

// SecretRow is one secret: its name, its scope, when it was last set, how it
// reaches its agents and where it is. No value, and no control that would ask
// for one. A row of the scope being edited (target) can change its delivery.
//
// A project secret's own row has the lead-managed switch: whether the project's
// lead may fulfil agents' requests for it with the stored value. Elsewhere
// (an agent's list of its project's secrets) it is only a badge. It also has
// who the secret is shared with, and the form that shares it.
function SecretRow({ secret, projects, target, onSaved, onDelete, onChanged }: { secret: T.Secret; projects?: T.Project[]; target?: string; onSaved?: () => Promise<unknown>; onDelete?: () => void; onChanged?: () => Promise<unknown> }) {
  const t = useT();
  const [editing, setEditing] = useState(false);
  const [sharing, setSharing] = useState(false);
  const leadManaged = useMutation({
    mutationFn: (managed: boolean) => api.setSecretLeadManaged(secret.project, secret.name, managed),
    onSuccess: async (changed) => {
      toast(changed.leadManaged ? t('agent.secrets.leadManagedOn', { name: changed.name }) : t('agent.secrets.leadManagedOff', { name: changed.name }));
      await onChanged?.();
    },
    onError: (error) => toast.error(errorMessage(error)),
  });
  const switchable = secret.scope === 'project' && onChanged !== undefined;
  return (
    <li
      data-secret={secret.name}
      data-secret-scope={secret.scope}
      data-secret-overridden={secret.overridden ? '' : undefined}
      className="rounded-xl border border-line-faint bg-surface-faint px-3 py-2.5 transition hover:border-line-strong"
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="font-mono text-ui text-primary">${secret.name}</span>
        <Badge variant={secret.scope === 'agent' ? 'brand' : 'info'}>
          {secret.scope === 'shared' ? t('agent.secrets.scopeShared', { project: projectLabel(secret.sharedFrom ?? '', projects) }) : secret.scope === 'global' ? t('agent.secrets.scopeGlobal') : secret.scope === 'project' ? t('agent.secrets.scopeProject') : t('agent.secrets.scopeAgent')}
        </Badge>
        {secret.overridden && (
          <Tip label={t('agent.secrets.overriddenTip', { name: secret.name })}>
            <Badge variant="warning">{t('agent.secrets.overridden')}</Badge>
          </Tip>
        )}
        <DeliveryBadges delivery={secret.delivery} />
        {(secret.sharedWith?.length ?? 0) > 0 && (
          <Badge variant="info" className="min-w-0 whitespace-normal break-words" data-secret-shared-with>
            <Share2 className="shrink-0" />
            {t('agent.secrets.sharedWith', { projects: labels(secret.sharedWith!, projects) })}
          </Badge>
        )}
        <span className="text-caption text-subtle" title={formatDateTime(secret.updatedAt)}>
          {t('agent.secrets.updated', { when: timeAgo(secret.updatedAt) })}
        </span>
        {!secret.overridden && <span className="text-caption text-subtle">{whereItIs(secret)}</span>}
        {secret.scope === 'global' && onDelete && (secret.overriddenBy?.length ?? 0) > 0 && (
          <span className="min-w-0 break-words text-caption text-subtle">{t('agent.secrets.overriddenBy', { scopes: secret.overriddenBy!.join(', ') })}</span>
        )}
        {secret.warning && (
          <Tip label={secret.warning}>
            <Badge variant="warning" data-secret-ai-tool-warning>{t('agent.secrets.forCodeOnly')}</Badge>
          </Tip>
        )}
        {secret.leadManaged && !switchable && <Badge variant="info">{t('agent.secrets.leadManaged')}</Badge>}
        <div className="ml-auto flex items-center gap-3">
          {switchable && (
            <Tip label={t('agent.secrets.leadManagedTip')}>
              <label className="flex items-center gap-2 text-caption text-subtle">
                {t('agent.secrets.leadManaged')}
                <Switch
                  aria-label={t('agent.secrets.leadManagedSwitch', { name: secret.name })}
                  data-secret-lead-managed
                  checked={secret.leadManaged}
                  disabled={leadManaged.isPending}
                  onCheckedChange={(managed) => leadManaged.mutate(managed)}
                />
              </label>
            </Tip>
          )}
          <div className="flex items-center gap-1">
            {switchable && (
              <Tip label={t('agent.secrets.share.open')}>
                <Button variant="ghost" size="icon-sm" aria-label={t('agent.secrets.share.openLabel', { name: secret.name })} aria-expanded={sharing} onClick={() => setSharing((v) => !v)}>
                  <Share2 />
                </Button>
              </Tip>
            )}
            {target && onSaved && (
              <Tip label={t('agent.secrets.delivery.edit')}>
                <Button variant="ghost" size="icon-sm" aria-label={t('agent.secrets.delivery.editLabel', { name: secret.name })} aria-expanded={editing} onClick={() => setEditing((v) => !v)}>
                  <Settings2 />
                </Button>
              </Tip>
            )}
            {onDelete && (
              <Tip label={t('common.remove')}>
                <Button variant="ghost" size="icon-sm" aria-label={t('agent.secrets.removeLabel', { name: secret.name })} onClick={onDelete}>
                  <X />
                </Button>
              </Tip>
            )}
          </div>
        </div>
      </div>
      {sharing && switchable && <ShareForm secret={secret} projects={projects ?? []} onChanged={onChanged!} />}
      {editing && target && onSaved && (
        <DeliveryForm
          secret={secret}
          target={target}
          onDone={async (saved) => {
            setEditing(false);
            if (saved) await onSaved();
          }}
        />
      )}
    </li>
  );
}

// labels is projects by what the user calls them, in one line.
function labels(slugs: string[], projects: T.Project[] | undefined): string {
  return slugs.map((slug) => projectLabel(slug, projects)).join(', ');
}

// ShareForm shares a project's secret with another project, or stops. The
// user is the one here, so nothing waits for an approval, as a lead's share
// does.
function ShareForm({ secret, projects, onChanged }: { secret: T.Secret; projects: T.Project[]; onChanged: () => Promise<unknown> }) {
  const t = useT();
  const [picked, setPicked] = useState('');
  const sharedWith = secret.sharedWith ?? [];
  const others = projects.filter((p) => p.name !== secret.project && !sharedWith.includes(p.name));
  const share = useMutation({
    mutationFn: (project: string) => api.shareSecret(secret.project, secret.name, project),
    onSuccess: async (_, project) => {
      setPicked('');
      toast(t('agent.secrets.share.done', { name: secret.name, project: projectLabel(project, projects) }));
      await onChanged();
    },
  });
  const stop = useMutation({
    mutationFn: (project: string) => api.unshareSecret(secret.project, secret.name, project),
    onSuccess: async (_, project) => {
      toast(t('agent.secrets.share.stopped', { name: secret.name, project: projectLabel(project, projects) }));
      await onChanged();
    },
  });
  const error = share.error ?? stop.error;
  return (
    <form
      className="mt-3 grid gap-3 border-t border-line-faint pt-3"
      aria-label={t('agent.secrets.share.openLabel', { name: secret.name })}
      onSubmit={(event) => {
        event.preventDefault();
        stop.reset();
        if (picked) share.mutate(picked);
      }}
    >
      <p className="text-xs leading-relaxed text-subtle">{t('agent.secrets.share.explain', { name: secret.name })}</p>
      {sharedWith.length > 0 && (
        <ul className="grid gap-1">
          {sharedWith.map((project) => (
            <li key={project} data-secret-share={project} className="flex items-center gap-3">
              <span className="min-w-0 flex-1 truncate text-ui text-primary">{projectLabel(project, projects)}</span>
              <Button
                type="button"
                variant="ghost"
                aria-label={t('agent.secrets.share.stopLabel', { name: secret.name, project: projectLabel(project, projects) })}
                disabled={stop.isPending}
                onClick={() => {
                  share.reset();
                  stop.mutate(project);
                }}
              >
                {t('agent.secrets.share.stop')}
              </Button>
            </li>
          ))}
        </ul>
      )}
      {others.length > 0 ? (
        <div className="flex items-center gap-2">
          <Select className="min-w-0 flex-1" aria-label={t('agent.secrets.share.pick')} placeholder={t('agent.secrets.share.pick')} value={picked} onChange={setPicked}>
            {others.map((p) => (
              <SelectOption key={p.name} value={p.name}>
                {projectLabel(p)}
              </SelectOption>
            ))}
          </Select>
          <Button type="submit" variant="primary" disabled={!picked || share.isPending}>
            {share.isPending ? <LoaderCircle className="animate-spin" /> : <Share2 />}
            {t('agent.secrets.share.share')}
          </Button>
        </div>
      ) : (
        sharedWith.length === 0 && <p className="text-xs text-subtle">{t('agent.secrets.share.noProjects')}</p>
      )}
      {error && <Notice>{errorMessage(error)}</Notice>}
    </form>
  );
}

function delivered(d: T.SecretDelivery): boolean {
  return d.env || d.host !== '';
}

// DeliveryBadges says how a secret reaches its agents: added to requests to a
// host from outside their machines, in their environment, or not at all.
function DeliveryBadges({ delivery }: { delivery: T.SecretDelivery }) {
  const t = useT();
  return (
    <>
      {delivery.host && (
        <Tip label={t('agent.secrets.delivery.proxiedTip', { host: delivery.host, header: delivery.header })}>
          <Badge variant="success" data-secret-delivery="proxy">
            {t('agent.secrets.delivery.proxied', { host: delivery.host })}
          </Badge>
        </Tip>
      )}
      {delivery.env && (
        <Tip label={t('agent.secrets.delivery.envTip')}>
          <Badge variant="warning" data-secret-delivery="env">
            {t('agent.secrets.delivery.env')}
          </Badge>
        </Tip>
      )}
      {!delivered(delivery) && (
        <Tip label={t('agent.secrets.delivery.noneTip')}>
          <Badge data-secret-delivery="none">{t('agent.secrets.delivery.none')}</Badge>
        </Tip>
      )}
    </>
  );
}

// DeliveryForm maps a secret to a host and header, and turns the environment
// variable on or off. The daemon checks the host and header, and rewires the
// running agents as soon as it is saved.
function DeliveryForm({ secret, target, onDone }: { secret: T.Secret; target: string; onDone: (saved: boolean) => Promise<void> }) {
  const t = useT();
  const [host, setHost] = useState(secret.delivery.host);
  const [header, setHeader] = useState(secret.delivery.header || 'Authorization');
  const [prefix, setPrefix] = useState(secret.delivery.host ? secret.delivery.prefix : 'Bearer ');
  const [env, setEnv] = useState(secret.delivery.env);
  const id = `delivery-${secret.scope}-${secret.name}`;
  const mapped = host.trim() !== '';
  const save = useMutation({
    mutationFn: () =>
      api.setSecretDelivery(target, secret.name, mapped ? { host: host.trim(), header: header.trim(), prefix, env } : { host: '', header: '', prefix: '', env }),
    onSuccess: async (saved) => {
      toast(t('agent.secrets.delivery.saved', { name: saved.name }));
      await onDone(true);
    },
  });
  return (
    <form
      className="mt-3 grid gap-3 border-t border-line-faint pt-3"
      aria-label={t('agent.secrets.delivery.formLabel', { name: secret.name })}
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <p className="text-xs leading-relaxed text-subtle">{t('agent.secrets.delivery.explain')}</p>
      <div className="grid gap-3 sm:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_minmax(0,0.8fr)]">
        <Field label={t('agent.secrets.delivery.host')} htmlFor={`${id}-host`} hint={t('agent.secrets.delivery.hostHint')}>
          <Input id={`${id}-host`} className="font-mono text-[13px]" placeholder="api.openai.com" autoComplete="off" spellCheck={false} value={host} onChange={(e) => setHost(e.target.value)} />
        </Field>
        <Field label={t('agent.secrets.delivery.header')} htmlFor={`${id}-header`}>
          <Input id={`${id}-header`} className="font-mono text-[13px]" placeholder="Authorization" autoComplete="off" spellCheck={false} disabled={!mapped} value={header} onChange={(e) => setHeader(e.target.value)} />
        </Field>
        <Field label={t('agent.secrets.delivery.prefix')} htmlFor={`${id}-prefix`}>
          <Input id={`${id}-prefix`} className="font-mono text-[13px]" placeholder="Bearer " autoComplete="off" spellCheck={false} disabled={!mapped} value={prefix} onChange={(e) => setPrefix(e.target.value)} />
        </Field>
      </div>
      <div className="flex items-start gap-3 rounded-lg border border-line-faint px-3 py-2.5">
        <Switch id={`${id}-env`} checked={env} onCheckedChange={setEnv} className="mt-0.5" />
        <label htmlFor={`${id}-env`} className="grid gap-0.5">
          <span className="text-[13px] text-primary">{t('agent.secrets.delivery.envLabel', { name: secret.name })}</span>
          <span className="text-xs leading-relaxed text-subtle">{t('agent.secrets.delivery.envHint')}</span>
        </label>
      </div>
      {!mapped && !env && <Notice>{t('agent.secrets.delivery.nowhere')}</Notice>}
      {save.error && <Notice>{errorMessage(save.error)}</Notice>}
      <div className="flex items-center justify-end gap-2">
        <Button type="button" variant="ghost" onClick={() => void onDone(false)}>
          {t('common.cancel')}
        </Button>
        <Button type="submit" variant="primary" disabled={save.isPending}>
          {save.isPending && <LoaderCircle className="animate-spin" />}
          {t('common.save')}
        </Button>
      </div>
    </form>
  );
}

// whereItIs says which agents hold the secret now. A project secret in several
// agents is counted: the answer that matters is "all of them", and the list
// would push the name off the row.
function whereItIs(secret: T.Secret): string {
  if (secret.agents.length === 0) return tt('agent.secrets.inNone');
  if (secret.scope === 'agent') return tt('agent.secrets.inThis');
  if (secret.agents.length === 1) return tt('agent.secrets.inOne', { agent: secret.scope === 'global' ? secret.agents[0] : secret.agents[0].split('/')[1] });
  return tt('agent.secrets.inMany', { count: secret.agents.length });
}
