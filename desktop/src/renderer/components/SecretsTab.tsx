import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Eye, EyeOff, KeyRound, LoaderCircle, Lock, Plus, Settings2, X } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { formatDateTime, t as tt, useT } from '../lib/i18n';
import { projectLabel } from '../lib/projectName';
import { errorMessage, timeAgo } from '../lib/utils';
import { BrowserCookiesCard } from './BrowserCookies';
import { ConfirmDialog } from './ConfirmDialog';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Card, Code, Notice } from './ui/card';
import { Field, Input } from './ui/input';
import { Switch } from './ui/switch';
import { Tip } from './ui/tooltip';
import { AIToolSecretWarning } from './ToolCredential';

// Secrets, a section of a project's or an agent's Settings tab: API keys and tokens handed to a project's agents, or to one
// agent. A target is "pawly" or "pawly/agent-01".
//
// The value field is write-only, and not because the app hides it: the daemon
// has no route that returns a value, so there is nothing here to reveal. What
// the page can show is a name, where it applies, when it was last set, and
// which agents have it.

export function SecretsTab({ target }: { target: string }) {
  const t = useT();
  const queryClient = useQueryClient();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const forAgent = target.includes('/');
  const secrets = useQuery({ queryKey: ['secrets', target], queryFn: () => api.secrets(target) });
  const [deleting, setDeleting] = useState<T.Secret | null>(null);

  // An agent's list carries its project's secrets too, marked with their
  // scope. They are shown above its own, read-only: they belong to the project.
  const mine = secrets.data?.filter((s) => (forAgent ? s.scope === 'agent' : s.scope === 'project')) ?? [];
  const inherited = forAgent ? (secrets.data?.filter((s) => s.scope === 'project') ?? []) : [];
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['secrets'] });

  return (
    <div className="h-full overflow-y-auto p-5">
      <div className="mx-auto grid max-w-4xl gap-4">
        <SecretForm target={target} forAgent={forAgent} onSaved={refresh} />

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
          title={forAgent ? t('agent.secrets.ownTitle', { count: mine.length }) : t('agent.secrets.projectTitle', { count: mine.length })}
          icon={KeyRound}
          description={
            forAgent
              ? t('agent.secrets.ownDescription')
              : t('agent.secrets.projectDescription')
          }
        >
          {secrets.error && <Notice>{errorMessage(secrets.error)}</Notice>}
          {secrets.isPending && <p className="py-3 text-sm text-subtle">{t('common.loading')}</p>}
          {!secrets.isPending && mine.length === 0 && (
            <p className="py-3 text-[13px] leading-relaxed text-subtle">
              {t.rich('agent.secrets.none', { code: (c) => <Code>{c}</Code> })}
            </p>
          )}
          <ul className="grid gap-2" aria-label={t('agent.secrets.list')}>
            {mine.map((secret) => (
              <SecretRow key={secret.name} secret={secret} target={target} onSaved={refresh} onDelete={() => setDeleting(secret)} />
            ))}
          </ul>
        </Card>

        {!forAgent && <BrowserCookiesCard project={target} />}
      </div>

      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={t('agent.secrets.removeTitle', { name: deleting?.name ?? '' })}
        description={
          deleting?.scope === 'project'
            ? t('agent.secrets.removeProject', { project: projectLabel(deleting?.project ?? '', projects.data) })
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
function SecretForm({ target, forAgent, onSaved }: { target: string; forAgent: boolean; onSaved: () => Promise<unknown> }) {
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
      title={forAgent ? t('agent.secrets.giveAgent') : t('agent.secrets.giveProject')}
      icon={Plus}
      description={
        forAgent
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
              className="font-mono text-[13px]"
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
                className="font-mono text-[13px]"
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
function SecretRow({ secret, target, onSaved, onDelete }: { secret: T.Secret; target?: string; onSaved?: () => Promise<unknown>; onDelete?: () => void }) {
  const t = useT();
  const [editing, setEditing] = useState(false);
  return (
    <li
      data-secret={secret.name}
      data-secret-scope={secret.scope}
      className="rounded-xl border border-line-faint bg-surface-faint px-3 py-2.5 transition hover:border-line-strong"
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="font-mono text-[13px] text-primary">${secret.name}</span>
        <Badge variant={secret.scope === 'project' ? 'info' : 'brand'}>{secret.scope === 'project' ? t('agent.secrets.scopeProject') : t('agent.secrets.scopeAgent')}</Badge>
        <DeliveryBadges delivery={secret.delivery} />
        <span className="text-[11.5px] text-subtle" title={formatDateTime(secret.updatedAt)}>
          {t('agent.secrets.updated', { when: timeAgo(secret.updatedAt) })}
        </span>
        <span className="text-[11.5px] text-subtle">{whereItIs(secret)}</span>
        {secret.warning && (
          <Tip label={secret.warning}>
            <Badge variant="warning" data-secret-ai-tool-warning>{t('agent.secrets.forCodeOnly')}</Badge>
          </Tip>
        )}
        <div className="ml-auto flex items-center gap-1">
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
  if (secret.agents.length === 1) return tt('agent.secrets.inOne', { agent: secret.agents[0].split('/')[1] });
  return tt('agent.secrets.inMany', { count: secret.agents.length });
}
