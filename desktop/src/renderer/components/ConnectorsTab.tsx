import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Download, ExternalLink, Globe, LoaderCircle, Lock, Pencil, Play, Plug, Plus, ShieldCheck, Terminal, Unplug, X } from 'lucide-react';
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import * as A from '../../shared/api';
import { api } from '../lib/api';
import { formatDateTime, t as translate, useT } from '../lib/i18n';
import { projectLabel } from '../lib/projectName';
import {
  type ConnectorOverride,
  type ConnectorPreset,
  type FieldProblem,
  connectorFormProblems,
  connectorName,
  connectorPresets,
  connectorStatus,
  connectorURL,
  isWide,
  overrideOf,
  overrideRequest,
  secretNameFor,
  tokenLine,
} from '../lib/connectors';
import { useNow } from '../lib/useNow';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { ConfirmDialog } from './ConfirmDialog';
import { ApproveCommandDialog, ChangeCommandDialog, CommandError, CommandForm } from './ConnectorCommand';
import { ConnectorImportDialog } from './ConnectorImportDialog';
import { ConnectorRequestCards } from './ConnectorRequestCard';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Card, Code, Notice } from './ui/card';
import { Field, Input } from './ui/input';
import { Switch } from './ui/switch';
import { Tip } from './ui/tooltip';

// Connectors, a section of a project's or an agent's Settings tab, and of
// AgentBox's Settings: remote MCP servers — Notion, Linear, Figma… — that every
// project, a project's agents, or one agent, get as tools. A target is "pawly"
// or "pawly/agent-01", as under Secrets, or "" for the AgentBox-wide ones.
// A project's page lists the AgentBox-wide ones it gets with a three-way
// override; one of its own of the same name replaces one there.
//
// The user signs in here, in their own browser, and the daemon keeps the
// tokens: no page can read one, so what a row shows is the connector's state
// and when its token runs out, never the token.

// embedded drops the tab's own scrolling and margins, inside a Settings page
// that has them.
export function ConnectorsTab({ target, embedded }: { target: string; embedded?: boolean }) {
  const t = useT();
  const queryClient = useQueryClient();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const wide = target === '';
  const forAgent = target.includes('/');
  const connectors = useQuery({ queryKey: ['connectors', target], queryFn: () => api.connectors(target) });
  const [removing, setRemoving] = useState<T.Connector | null>(null);
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['connectors'] });
  const connect = useConnect(target);
  // Commands waiting for the user's approval, one after another: one just
  // added, or several an import added.
  const [approving, setApproving] = useState<T.Connector[]>([]);
  const [changing, setChanging] = useState<T.Connector | null>(null);
  const approve = (list: T.Connector[]) => setApproving((waiting) => [...waiting, ...list]);

  const scope = wide ? A.ConnectorWide : forAgent ? 'agent' : 'project';
  const mine = connectors.data?.filter((c) => c.scope === scope) ?? [];
  const inherited = forAgent ? (connectors.data?.filter((c) => c.scope !== 'agent') ?? []) : [];
  const fromAgentBox = !wide && !forAgent ? (connectors.data?.filter(isWide) ?? []) : [];
  const [project, agent] = target.split('/');

  return (
    <div className={cn(!embedded && 'h-full overflow-y-auto p-5')}>
      <div className={cn('mx-auto grid gap-4', !embedded && 'max-w-4xl')}>
        {!wide && <ConnectorRequestCards project={project} agent={agent} />}

        <Catalog target={target} scope={scope} have={connectors.data ?? []} onAdded={refresh} connect={connect.start} onCommands={approve} />

        {fromAgentBox.length > 0 && (
          <Card
            title={t('project.connectors.fromAgentBox', { count: fromAgentBox.length })}
            icon={Globe}
            description={t('project.connectors.fromAgentBoxDescription')}
          >
            <ul className="grid gap-2" aria-label={t('project.connectors.agentBoxAria')}>
              {fromAgentBox.map((c) => (
                <ConnectorRow
                  key={c.name}
                  connector={c}
                  control={c.command ? <CommandSwitch project={target} connector={c} /> : <OverrideControl project={target} connector={c} />}
                  onApprove={() => approve([c])}
                />
              ))}
            </ul>
          </Card>
        )}

        {inherited.length > 0 && (
          <Card
            title={t('project.connectors.fromProject', { count: inherited.length })}
            icon={Lock}
            description={t('project.connectors.fromProjectDescription')}
          >
            <ul className="grid gap-2" aria-label={t('project.connectors.projectAria')}>
              {inherited.map((c) => (
                <ConnectorRow key={c.name} connector={c} />
              ))}
            </ul>
          </Card>
        )}

        <Card
          title={
            wide
              ? t('project.connectors.wideOwn', { count: mine.length })
              : forAgent
                ? t('project.connectors.agentOwn', { count: mine.length })
                : t('project.connectors.projectOwn', { count: mine.length })
          }
          icon={Plug}
          description={
            wide
              ? t('project.connectors.wideOwnDescription')
              : forAgent
                ? t('project.connectors.agentOwnDescription')
                : t('project.connectors.projectOwnDescription')
          }
        >
          {connectors.error && <Notice>{errorMessage(connectors.error)}</Notice>}
          {connectors.isPending && <p className="py-3 text-sm text-subtle">{t('common.loading')}</p>}
          {!connectors.isPending && mine.length === 0 && (
            <p className="py-3 text-ui leading-relaxed text-subtle">
              {t.rich('project.connectors.none', { code: (c) => <Code>{c}</Code> })}
            </p>
          )}
          {connect.error && <Notice>{connect.error}</Notice>}
          <ul className="grid gap-2" aria-label={t('project.connectors.listAria')}>
            {mine.map((c) => (
              <ConnectorRow
                key={c.name}
                connector={c}
                target={target}
                connecting={connect.starting === c.name}
                onConnect={() => connect.start(c.name)}
                onReopen={connect.reopen(c.name)}
                onRemove={() => setRemoving(c)}
                onApprove={() => approve([c])}
                onChange={() => setChanging(c)}
              />
            ))}
          </ul>
        </Card>
      </div>

      {approving.length > 0 && <ApproveCommandDialog key={approving[0].command!.id} connector={approving[0]} onClose={() => setApproving((waiting) => waiting.slice(1))} />}
      {changing && (
        <ChangeCommandDialog
          connector={changing}
          onClose={() => setChanging(null)}
          onChanged={(c) => {
            setChanging(null);
            void refresh();
            if (c.status === A.ConnectorApproval) approve([c]);
          }}
        />
      )}
      <ConfirmDialog
        open={removing !== null}
        onOpenChange={(open) => !open && setRemoving(null)}
        title={t('project.connectors.removeTitle', { name: removing?.name ?? '' })}
        description={
          removing?.command
            ? t('project.connectors.command.removeDescription')
            : removing?.scope === A.ConnectorWide
            ? t('project.connectors.removeDescriptionWide')
            : removing?.scope === 'project'
              ? t('project.connectors.removeDescriptionProject', { project: projectLabel(removing.project ?? '', projects.data) })
              : t('project.connectors.removeDescriptionAgent', { agent: removing?.agent ?? '' })
        }
        confirmLabel={t('common.remove')}
        destructive
        onConfirm={async () => {
          await api.removeConnector(target, removing!.name);
          toast(t('project.connectors.removed', { name: removing!.name }));
          await refresh();
        }}
      />
    </div>
  );
}

// useConnect starts a sign-in: the daemon answers with the page to open, the
// user's own browser opens it, and the row turns connected when the daemon
// publishes the connector (lib/events.ts refetches the list). It says so
// when a sign-in it started finishes, one way or the other.
function useConnect(target: string) {
  const queryClient = useQueryClient();
  const [error, setError] = useState<string | undefined>();
  // starting is the connect call on its way; waiting, the sign-in after it,
  // until the connector stops waiting on the browser.
  const [starting, setStarting] = useState<string | undefined>();
  const [waiting, setWaiting] = useState<string | undefined>();
  const urls = useRef(new Map<string, string>());
  const connectors = useQuery({ queryKey: ['connectors', target], queryFn: () => api.connectors(target) });

  const start = async (name: string) => {
    setError(undefined);
    setStarting(name);
    try {
      const result = await api.connectConnector(target, name);
      urls.current.set(name, result.authorizationUrl);
      queryClient.setQueryData<T.Connector[]>(['connectors', target], (list) => list?.map((c) => (c.name === name ? result.connector : c)));
      setWaiting(name);
      await window.agentbox.openExternal(result.authorizationUrl);
    } catch (err) {
      setError(`${name}: ${errorMessage(err)}`);
    } finally {
      setStarting(undefined);
    }
  };

  const settled = waiting ? connectors.data?.find((c) => c.name === waiting && c.status !== A.ConnectorConnecting) : undefined;
  useEffect(() => {
    if (!settled) return;
    setWaiting(undefined);
    if (settled.status === A.ConnectorConnected) toast.success(translate('project.connectors.connected', { name: settled.name }), { description: translate('project.connectors.connectedDetail') });
    else if (settled.error) toast.error(translate('project.connectors.notConnected', { name: settled.name }), { description: settled.error });
  }, [settled]);

  const reopen = (name: string) => {
    const url = urls.current.get(name);
    return url ? () => void window.agentbox.openExternal(url) : undefined;
  };
  return { start, starting, error, reopen };
}

// Catalog is the servers the app knows, and a custom address. Picking one
// opens its form under the tiles: a name and URL for a browser sign-in, a
// token for a server that takes one instead.
function Catalog({
  target,
  scope,
  have,
  onAdded,
  connect,
  onCommands,
}: {
  target: string;
  scope: string;
  have: T.Connector[];
  onAdded: () => Promise<unknown>;
  connect: (name: string) => Promise<void>;
  onCommands: (added: T.Connector[]) => void;
}) {
  const t = useT();
  const [picked, setPicked] = useState<ConnectorPreset | 'custom' | 'command' | null>(null);
  const [importing, setImporting] = useState(false);
  // An AgentBox-wide one doesn't take a project's tile: the project can add
  // its own, which replaces it there.
  const added = (p: ConnectorPreset) => have.find((c) => (scope === A.ConnectorWide || !isWide(c)) && (c.url === p.url || c.name === p.name));

  return (
    <Card
      title={
        scope === A.ConnectorWide
          ? t('project.connectors.giveWide')
          : scope === 'agent'
            ? t('project.connectors.giveAgent')
            : t('project.connectors.giveProject')
      }
      icon={Plus}
      action={
        // An agent's own connectors are added one at a time: an import goes
        // AgentBox-wide or to a project.
        scope !== 'agent' && (
          <Button size="sm" variant="secondary" onClick={() => setImporting(true)} data-connectors-import>
            <Download />
            {t('project.connectors.import')}
          </Button>
        )
      }
      description={
        scope === A.ConnectorWide
          ? t('project.connectors.giveWideDescription')
          : scope === 'agent'
            ? t('project.connectors.giveAgentDescription')
            : t('project.connectors.giveProjectDescription')
      }
    >
      <div className="grid grid-cols-2 gap-2 py-1 sm:grid-cols-3" role="list" aria-label={t('project.connectors.catalogAria')}>
        {connectorPresets.map((p) => {
          const existing = added(p);
          return (
            <Tile
              key={p.id}
              id={p.label}
              label={p.label}
              detail={existing ? t('project.connectors.addedAs', { name: existing.name }) : p.blurb}
              selected={typeof picked === 'object' && picked?.id === p.id}
              disabled={!!existing}
              mark={<PresetMark preset={p} />}
              onClick={() => setPicked(typeof picked === 'object' && picked?.id === p.id ? null : p)}
            />
          );
        })}
        <Tile
          id="Custom URL"
          label={t('project.connectors.customUrl')}
          detail={t('project.connectors.customDetail')}
          selected={picked === 'custom'}
          mark={<Globe className="size-4" />}
          onClick={() => setPicked(picked === 'custom' ? null : 'custom')}
        />
        {/* A program on this computer is added AgentBox-wide wherever it is
            added from, and an agent alone can't have one. */}
        {scope !== 'agent' && (
          <Tile
            id="Command"
            label={t('project.connectors.command.tile')}
            detail={t('project.connectors.command.tileDetail')}
            selected={picked === 'command'}
            mark={<Terminal className="size-4" />}
            onClick={() => setPicked(picked === 'command' ? null : 'command')}
          />
        )}
      </div>
      {picked === 'command' && (
        <CommandForm
          taken={have.filter(isWide).map((c) => c.name)}
          onDone={async (connector) => {
            setPicked(null);
            await onAdded();
            onCommands([connector]);
          }}
        />
      )}
      {picked && picked !== 'command' && (
        <ConnectorForm
          key={picked === 'custom' ? 'custom' : picked.id}
          target={target}
          preset={picked === 'custom' ? undefined : picked}
          taken={have.filter((c) => c.scope === scope).map((c) => c.name)}
          onDone={async (connector) => {
            setPicked(null);
            await onAdded();
            if (connector.auth === A.ConnectorOAuth) await connect(connector.name);
            else toast(t('project.connectors.added', { name: connector.name }), { description: connector.status === A.ConnectorConnected ? t('project.connectors.addedDetail') : undefined });
          }}
        />
      )}
      {importing && <ConnectorImportDialog project={scope === 'project' ? target : undefined} onClose={() => setImporting(false)} onCommands={onCommands} />}
    </Card>
  );
}

function Tile({
  id,
  label,
  detail,
  mark,
  selected,
  disabled,
  onClick,
}: {
  id: string;
  label: string;
  detail: string;
  mark: ReactNode;
  selected: boolean;
  disabled?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      role="listitem"
      disabled={disabled}
      aria-pressed={selected}
      data-connector-preset={id}
      onClick={onClick}
      className={cn(
        'flex min-w-0 flex-col items-start gap-1.5 rounded-xl border px-3 py-2.5 text-left transition',
        selected ? 'border-brand-400/60 bg-brand-500/10' : 'border-line-faint bg-surface-faint hover:border-line-strong',
        'disabled:cursor-default disabled:opacity-55 disabled:hover:border-line-faint',
      )}
    >
      <span className="flex items-center gap-2 text-ui font-medium text-primary">
        <span className="flex size-6 items-center justify-center rounded-md bg-surface text-secondary ring-1 ring-inset ring-line">{mark}</span>
        {label}
      </span>
      <span className="line-clamp-2 w-full text-caption leading-snug text-subtle">{detail}</span>
    </button>
  );
}

// PresetMark is a letter, not the company's logo: the app ships no one else's
// artwork. Hatch is the exception, being ours: an egg with a crack through it.
function PresetMark({ preset }: { preset: ConnectorPreset }) {
  if (preset.id === 'hatch') {
    return (
      <svg viewBox="0 0 16 16" className="size-4" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M8 1.8c2.6 0 4.6 3.4 4.6 6.4a4.6 4.6 0 0 1-9.2 0C3.4 5.2 5.4 1.8 8 1.8Z" />
        <path d="m4 8.4 1.8 1.4L8 7.8l2.2 2L12 8.4" />
      </svg>
    );
  }
  return <span className="text-caption font-semibold">{preset.label[0]}</span>;
}

type AuthChoice = typeof A.ConnectorOAuth | typeof A.ConnectorSecret | typeof A.ConnectorNone;

// ConnectorForm adds a connector. For a browser sign-in that is a name and a
// URL, and the sign-in starts as soon as it is added; for a token, the token
// is stored as a secret of the same target first and the connector sends it
// in a header, so it is kept, and shown, the way any other secret is. An
// AgentBox-wide connector's token goes with it instead, kept by AgentBox and
// given to no agent.
function ConnectorForm({
  target,
  preset,
  taken,
  onDone,
}: {
  target: string;
  preset?: ConnectorPreset;
  taken: string[];
  onDone: (connector: T.Connector) => Promise<void>;
}) {
  const t = useT();
  const [url, setUrl] = useState(preset?.url ?? '');
  const [name, setName] = useState(preset?.name ?? '');
  const [nameTouched, setNameTouched] = useState(!!preset);
  const [auth, setAuth] = useState<AuthChoice>(preset?.auth ?? A.ConnectorOAuth);
  // The secret's name follows the connector's, ACME_TOKEN for acme, until
  // the user types one of their own.
  const [secretName, setSecretName] = useState(preset?.secret?.name ?? '');
  const [secretTouched, setSecretTouched] = useState(!!preset?.secret);
  const [header, setHeader] = useState(preset?.secret?.header ?? 'Authorization');
  const [token, setToken] = useState('');
  const shownName = nameTouched ? name : connectorName(connectorURL(url));
  const shownSecret = secretTouched ? secretName : secretNameFor(shownName);

  const save = useMutation({
    mutationFn: async () => {
      const req: T.SetConnectorRequest = { url: connectorURL(url), auth };
      if (auth === A.ConnectorSecret) {
        if (target === '') req.secretValue = token;
        else await api.setSecret(target, shownSecret.trim(), token);
        req.secret = shownSecret.trim();
        req.header = header.trim();
        // A preset says what goes before the token; a custom header leaves it
        // to the daemon, which puts Bearer before one in Authorization.
        if (preset?.secret) req.scheme = preset.secret.scheme;
      }
      return api.setConnector(target, shownName, req);
    },
    onSuccess: async (connector) => {
      setToken('');
      await onDone(connector);
    },
  });

  // Every reason Add is greyed out is said under its field.
  const problems = connectorFormProblems({ name: shownName, url, auth, secret: shownSecret, header, token, taken });
  const ready = Object.keys(problems).length === 0;

  return (
    <form
      className="mt-3 grid gap-4 border-t border-line-faint pt-4"
      data-connector-form={preset?.id ?? 'custom'}
      onSubmit={(event) => {
        event.preventDefault();
        if (ready && !save.isPending) save.mutate();
      }}
    >
      {preset?.secret && <Notice tone="info">{preset.secret.why}</Notice>}
      <div className="grid gap-4 sm:grid-cols-[minmax(0,0.7fr)_minmax(0,1.6fr)]">
        <Field
          label={t('project.connectors.nameLabel')}
          htmlFor="connector-name"
          hint={problemHint(problems.name, t('project.connectors.nameHint'))}
        >
          <Input
            id="connector-name"
            className="font-mono text-ui"
            placeholder="acme"
            autoComplete="off"
            spellCheck={false}
            aria-invalid={isWrong(problems.name)}
            value={shownName}
            onChange={(event) => {
              setNameTouched(true);
              setName(event.target.value.toLowerCase());
            }}
          />
        </Field>
        <Field label={t('project.connectors.urlLabel')} htmlFor="connector-url" hint={problemHint(problems.url, t('project.connectors.urlHint'))}>
          <Input
            id="connector-url"
            className="font-mono text-ui"
            placeholder="https://mcp.example.com/mcp"
            autoComplete="off"
            spellCheck={false}
            aria-invalid={isWrong(problems.url)}
            value={url}
            onChange={(event) => setUrl(event.target.value)}
          />
        </Field>
      </div>

      {!preset && (
        <div className="flex flex-wrap gap-1.5" role="radiogroup" aria-label={t('project.connectors.signInAria')}>
          {(
            [
              [A.ConnectorOAuth, t('project.connectors.authOAuth')],
              [A.ConnectorSecret, t('project.connectors.authSecret')],
              [A.ConnectorNone, t('project.connectors.authNone')],
            ] as const
          ).map(([value, label]) => (
            <Button key={value} type="button" size="sm" variant={auth === value ? 'primary' : 'ghost'} role="radio" aria-checked={auth === value} onClick={() => setAuth(value)}>
              {label}
            </Button>
          ))}
        </div>
      )}

      {auth === A.ConnectorSecret && (
        <div className="grid gap-4 sm:grid-cols-3">
          <Field
            label={preset?.secret?.tokenLabel ?? t('project.connectors.tokenLabel')}
            htmlFor="connector-token"
            hint={problemHint(problems.token, target === '' ? t('project.connectors.tokenHintWide') : t('project.connectors.tokenHint'))}
          >
            <Input
              id="connector-token"
              type="password"
              className="font-mono text-ui"
              placeholder={t('project.connectors.tokenPlaceholder')}
              autoComplete="off"
              spellCheck={false}
              value={token}
              onChange={(event) => setToken(event.target.value)}
            />
          </Field>
          <Field label={t('project.connectors.secretLabel')} htmlFor="connector-secret" hint={problemHint(problems.secret)}>
            <Input
              id="connector-secret"
              className="font-mono text-ui"
              placeholder="ACME_TOKEN"
              autoComplete="off"
              spellCheck={false}
              aria-invalid={isWrong(problems.secret)}
              value={shownSecret}
              onChange={(event) => {
                setSecretTouched(true);
                setSecretName(event.target.value.toUpperCase());
              }}
            />
          </Field>
          <Field label={t('project.connectors.headerLabel')} htmlFor="connector-header" hint={problemHint(problems.header, header.trim().toLowerCase() === 'authorization' ? t('project.connectors.headerHint') : undefined)}>
            <Input
              id="connector-header"
              className="font-mono text-ui"
              autoComplete="off"
              spellCheck={false}
              aria-invalid={isWrong(problems.header)}
              value={header}
              onChange={(event) => setHeader(event.target.value)}
            />
          </Field>
        </div>
      )}

      {save.error && <Notice>{errorMessage(save.error)}</Notice>}
      <div className="flex items-center gap-3">
        {preset?.secret ? (
          <Button type="button" variant="ghost" size="sm" onClick={() => void window.agentbox.openExternal(preset.secret!.tokenUrl)}>
            <ExternalLink />
            {t('project.connectors.howToMake')}
          </Button>
        ) : (
          <p className="text-xs leading-relaxed text-subtle">
            {auth === A.ConnectorOAuth ? t('project.connectors.browserOpens') : ''}
          </p>
        )}
        <Button type="submit" variant="primary" className="ml-auto" disabled={!ready || save.isPending}>
          {save.isPending ? <LoaderCircle className="animate-spin" /> : <Plug />}
          {auth === A.ConnectorOAuth ? t('project.connectors.addAndConnect') : t('common.add')}
        </Button>
      </div>
    </form>
  );
}

const isWrong = (problem?: FieldProblem) => (problem && !problem.empty ? true : undefined);

// problemHint is what a field says under it: what is wrong with it, in red;
// what it still needs, in the hint's grey; or its usual hint.
function problemHint(problem?: FieldProblem, hint?: string): ReactNode {
  if (!problem) return hint;
  return (
    <span data-connector-problem={problem.empty ? 'empty' : 'wrong'} className={cn(!problem.empty && 'text-rose-300')}>
      {problem.message}
    </span>
  );
}

// ConnectorRow is one connector: its name and server, where it stands, how
// long its sign-in holds, and — when it is this target's own — what can be
// done about it. A project connector on an agent's tab shows only; an
// AgentBox-wide one on a project's has control, its override.
function ConnectorRow({
  connector: c,
  target,
  control,
  connecting,
  onConnect,
  onReopen,
  onRemove,
  onApprove,
  onChange,
}: {
  connector: T.Connector;
  target?: string;
  control?: ReactNode;
  connecting?: boolean;
  onConnect?: () => void;
  onReopen?: () => void;
  onRemove?: () => void;
  onApprove?: () => void;
  onChange?: () => void;
}) {
  const t = useT();
  const queryClient = useQueryClient();
  const now = useNow(30_000);
  const status = connectorStatus(c);
  const token = tokenLine(c, now);
  const change = useMutation({
    mutationFn: (fn: () => Promise<T.Connector>) => fn(),
    onSuccess: (updated) => {
      queryClient.setQueryData<T.Connector[]>(['connectors', target], (list) => list?.map((x) => (x.name === updated.name && x.scope === updated.scope ? updated : x)));
    },
  });
  const oauth = c.auth === A.ConnectorOAuth;
  const waiting = c.status === A.ConnectorConnecting;
  const command = c.command ? [c.command.command, ...c.command.args].join(' ') : undefined;
  const check = useMutation({
    mutationFn: () => api.checkConnector(c.name),
    onSuccess: (now) => {
      if (now.status === A.ConnectorConnected) toast.success(t('project.connectors.command.works', { name: now.name, count: now.command?.tools ?? 0 }));
      // Its row says the rest, but not why it takes this long.
      else if (now.command?.state === A.CommandStarting) toast.warning(t('project.connectors.command.stillStarting', { name: now.name }), { description: now.error });
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['connectors'] }),
  });

  return (
    <li
      data-connector={c.name}
      data-connector-status={c.status}
      className="grid gap-1.5 rounded-xl border border-line-faint bg-surface-faint px-3 py-2.5 transition hover:border-line-strong"
    >
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <span className="font-mono text-ui text-primary">{c.name}</span>
        <Badge variant={status.tone}>
          {waiting && <LoaderCircle className="animate-spin" />}
          {status.label}
        </Badge>
        {!c.enabled && !(command && (target !== undefined || control)) && <Badge>{t('project.connectors.off')}</Badge>}
        {isWide(c) && target === undefined && !control && <Badge variant="brand">{t('project.connectors.wideBadge')}</Badge>}
        <span className="min-w-0 truncate font-mono text-caption text-subtle" title={command ?? c.url}>
          {command ?? c.url}
        </span>
        {control && <div className="ml-auto flex shrink-0 items-center">{control}</div>}
        {target !== undefined && (
          <div className="ml-auto flex shrink-0 items-center gap-1">
            {command !== undefined && c.status !== A.ConnectorApproval && (
              <Button size="sm" variant="ghost" disabled={check.isPending} onClick={() => check.mutate()}>
                {check.isPending ? <LoaderCircle className="animate-spin" /> : <Play />}
                {t('project.connectors.command.try')}
              </Button>
            )}
            {command !== undefined && onChange && (
              <Tip label={t('project.connectors.command.change')}>
                <Button variant="ghost" size="icon-sm" aria-label={t('project.connectors.command.changeTitle', { name: c.name })} onClick={onChange}>
                  <Pencil />
                </Button>
              </Tip>
            )}
            {command === undefined && (
              <Tip label={c.enabled ? t('project.connectors.given') : t('project.connectors.leftOut')}>
                <span className="flex items-center">
                  <Switch
                    aria-label={t('project.connectors.giveSwitch', { name: c.name })}
                    checked={c.enabled}
                    disabled={change.isPending}
                    onCheckedChange={(enabled) => change.mutate(() => api.setConnector(target, c.name, sameConnector(c, enabled)))}
                  />
                </span>
              </Tip>
            )}
            {oauth && waiting && onReopen && (
              <Button size="sm" variant="ghost" onClick={onReopen}>
                <ExternalLink />
                {t('project.connectors.reopen')}
              </Button>
            )}
            {oauth && !waiting && c.status !== A.ConnectorConnected && (
              <Button size="sm" variant="primary" disabled={connecting} onClick={onConnect}>
                {connecting ? <LoaderCircle className="animate-spin" /> : <Plug />}
                {c.status === A.ConnectorError ? t('project.connectors.connectAgain') : t('project.connectors.connect')}
              </Button>
            )}
            {oauth && (c.status === A.ConnectorConnected || waiting) && (
              <Button size="sm" variant="ghost" disabled={change.isPending} onClick={() => change.mutate(() => api.disconnectConnector(target, c.name))}>
                <Unplug />
                {waiting ? t('common.cancel') : t('project.connectors.disconnect')}
              </Button>
            )}
            {onRemove && (
              <Tip label={t('common.remove')}>
                <Button variant="ghost" size="icon-sm" aria-label={t('project.connectors.removeAria', { name: c.name })} onClick={onRemove}>
                  <X />
                </Button>
              </Tip>
            )}
          </div>
        )}
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 text-caption text-subtle">
        {token && <span data-connector-token>{token}</span>}
        {c.issuer && <span className="min-w-0 truncate">{t('project.connectors.signedInWith', { host: hostOf(c.issuer) })}</span>}
        {c.connectedAt && c.status === A.ConnectorConnected && <span title={formatDateTime(c.connectedAt)}>{t('project.connectors.since', { when: timeAgo(c.connectedAt, now) })}</span>}
        {c.command && <span>{t('project.connectors.command.onComputer')}</span>}
        {c.command && c.command.tools >= 0 && <span>{t('project.connectors.command.tools', { count: c.command.tools })}</span>}
        {c.command && c.command.env.length > 0 && <span className="min-w-0 truncate">{t('project.connectors.command.given', { names: c.command.env.join(', ') })}</span>}
        {!c.command && c.auth === A.ConnectorNone && <span>{t('project.connectors.publicServer')}</span>}
        <span>{c.command && target === '' ? commandProjects(c) : whereItIs(c)}</span>
        {!c.command && c.overrides && Object.keys(c.overrides).length > 0 && (
          <Tip label={Object.entries(c.overrides).map(([p, on]) => `${p}: ${on ? t('skills.on') : t('skills.off')}`).join(' · ')}>
            <span>{t('project.connectors.overridden', { count: Object.keys(c.overrides).length })}</span>
          </Tip>
        )}
      </div>
      {c.command && c.status === A.ConnectorApproval && onApprove && (
        <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5">
          <p className="min-w-0 flex-1 text-caption text-muted">{t('project.connectors.command.waitsForApproval')}</p>
          <Button size="sm" variant="primary" onClick={onApprove}>
            <ShieldCheck />
            {t('project.connectors.command.review')}
          </Button>
        </div>
      )}
      {c.command && c.status === A.ConnectorError && c.error && <CommandError>{c.error}</CommandError>}
      {check.error && <p className="break-words text-caption text-rose-300">{errorMessage(check.error)}</p>}
      {!c.command && c.status === A.ConnectorError && c.error && <p className="break-words text-caption text-rose-300">{c.error}</p>}
      {change.error && <p className="break-words text-caption text-rose-300">{errorMessage(change.error)}</p>}
    </li>
  );
}

// commandProjects says which projects a command's connector is on in: it is on
// nowhere until one turns it on.
function commandProjects(c: T.Connector): string {
  const on = Object.entries(c.overrides ?? {}).filter(([, v]) => v).map(([p]) => p);
  return on.length === 0 ? translate('project.connectors.command.onNowhere') : translate('project.connectors.command.onIn', { projects: on.join(', ') });
}

// CommandSwitch turns a command's connector on for one project, once the user
// was told what that gives its agents.
function CommandSwitch({ project, connector: c }: { project: string; connector: T.Connector }) {
  const t = useT();
  const queryClient = useQueryClient();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const [asking, setAsking] = useState(false);
  const set = async (on: boolean) => {
    await api.setConnectorOverride(project, c.name, on ? 'on' : '');
    await queryClient.invalidateQueries({ queryKey: ['connectors'] });
  };
  const off = useMutation({ mutationFn: () => set(false), onError: (err) => toast.error(errorMessage(err)) });
  const label = projectLabel(project, projects.data);
  return (
    <>
      <Switch
        aria-label={t('project.connectors.command.switch', { name: c.name, project: label })}
        checked={c.enabled}
        disabled={off.isPending}
        onCheckedChange={(on) => (on ? setAsking(true) : off.mutate())}
      />
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={t('project.connectors.command.turnOnTitle', { name: c.name, project: label })}
        description={t('project.connectors.command.turnOnDescription', { name: c.name })}
        confirmLabel={t('project.connectors.command.turnOn')}
        onConfirm={() => set(true)}
      />
    </>
  );
}

// OverrideControl is a project's say on an AgentBox-wide connector: off, on,
// or inherit, which follows the switch in AgentBox's Settings.
function OverrideControl({ project, connector: c }: { project: string; connector: T.Connector }) {
  const t = useT();
  const queryClient = useQueryClient();
  const set = useMutation({
    mutationFn: (o: ConnectorOverride) => api.setConnectorOverride(project, c.name, overrideRequest(o)),
    onSuccess: (updated) => {
      queryClient.setQueryData<T.Connector[]>(['connectors', project], (list) => list?.map((x) => (x.name === updated.name && x.scope === updated.scope ? updated : x)));
      void queryClient.invalidateQueries({ queryKey: ['connectors'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const current = set.isPending && set.variables ? set.variables : overrideOf(c);
  const options: [ConnectorOverride, string][] = [
    ['off', t('project.connectors.overrideOff')],
    ['inherit', t('project.connectors.overrideInherit')],
    ['on', t('project.connectors.overrideOn')],
  ];
  return (
    <div
      className="flex items-center rounded-lg border border-line-faint bg-surface p-0.5"
      role="radiogroup"
      aria-label={t('project.connectors.overrideAria', { name: c.name })}
      data-connector-override={current}
    >
      {options.map(([value, label]) => (
        <button
          key={value}
          type="button"
          role="radio"
          aria-checked={current === value}
          disabled={set.isPending}
          onClick={() => current !== value && set.mutate(value)}
          className={cn(
            'rounded-md px-2.5 py-1 text-caption font-medium transition',
            current === value ? 'bg-brand-500/15 text-primary ring-1 ring-inset ring-brand-400/50' : 'text-subtle hover:text-primary',
          )}
        >
          {label}
        </button>
      ))}
    </div>
  );
}

// sameConnector is the request that changes only whether it is given to
// agents: a PUT that left out how it signs in would default to OAuth, and
// changing that forgets the sign-in.
function sameConnector(c: T.Connector, enabled: boolean): T.SetConnectorRequest {
  return { url: c.url, auth: c.auth, secret: c.secret, header: c.header, scheme: c.scheme, enabled };
}

function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

// whereItIs says which agents get the connector, the way Secrets says
// which hold a secret.
function whereItIs(c: T.Connector): string {
  const agents = c.agents ?? [];
  if (agents.length === 0) return translate('project.connectors.inNone');
  if (isWide(c) && c.project === '' && agents.length > 1) {
    const projects = new Set(agents.map((ref) => ref.split('/')[0])).size;
    if (projects > 1) return translate('project.connectors.inManyProjects', { count: agents.length, projects });
  }
  if (c.scope === 'agent') return translate('project.connectors.inThisAgent');
  if (agents.length === 1) return translate('project.connectors.inOne', { agent: agents[0].split('/')[1] });
  return translate('project.connectors.inMany', { count: agents.length });
}
