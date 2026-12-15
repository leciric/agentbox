import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CircleAlert, CircleCheck, FlaskConical, LoaderCircle, Pencil, Plus, Trash2 } from 'lucide-react';
import { useId, useState, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { HookAfterRetire, HookBeforeCreate } from '../../shared/api';
import { api, isLeadName } from '../lib/api';
import { formatDateTime, useT } from '../lib/i18n';
import { argumentsProblem, errorField, maxHookTimeout, timeoutProblem, type HookField } from '../lib/hookForm';
import { cn, errorMessage } from '../lib/utils';
import { ConfirmDialog } from './ConfirmDialog';
import { Button } from './ui/button';
import { Field, Input, Textarea } from './ui/input';
import { Select, SelectOption } from './ui/select';
import { SettingNote, SettingRow } from './ui/settings';
import { Switch } from './ui/switch';

// ProjectHooks is a project's agent lifecycle hooks (internal/daemon/hooks.go),
// each with its last run, and their editor: add one, change it, try it out on
// a sample agent, or delete it. The project's chat makes and changes them too,
// with its hooks tool; either one's change reaches the other through
// EventHooks.
export function ProjectHooks({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const hooks = useQuery({
    queryKey: ['hooks', project.name],
    queryFn: () => api.hooks(project.name),
  });
  const list = hooks.data ?? [];
  // editing is the hook whose form is open, by id, or 'new' for one being added.
  const [editing, setEditing] = useState<string | null>(null);
  const [removing, setRemoving] = useState<T.Hook | null>(null);
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['hooks', project.name] });
  return (
    <SettingRow
      label={t('defaults.project.hooksLabel')}
      data-project-hooks
      control={
        <Button size="sm" variant="outline" data-hook-add disabled={editing !== null} onClick={() => setEditing('new')}>
          <Plus />
          {t('defaults.project.hookAdd')}
        </Button>
      }
    >
      {hooks.isError && (
        <SettingNote tone="error">
          {t('defaults.project.hooksLoadFailed', {
            error: errorMessage(hooks.error),
          })}
        </SettingNote>
      )}
      {hooks.isSuccess && list.length === 0 && editing !== 'new' && <SettingNote>{t('defaults.project.hooksEmpty')}</SettingNote>}
      {(list.length > 0 || editing === 'new') && (
        <ul className="grid min-w-0 gap-2.5">
          {editing === 'new' && (
            <li className="min-w-0 rounded-lg border border-line-strong bg-surface-faint px-3.5 py-3" data-hook-form="new">
              <HookForm project={project} onDone={() => setEditing(null)} />
            </li>
          )}
          {list.map((hook) =>
            editing === hook.id ? (
              <li key={hook.id} className="min-w-0 rounded-lg border border-line-strong bg-surface-faint px-3.5 py-3" data-hook-form={hook.name}>
                <HookForm project={project} hook={hook} onDone={() => setEditing(null)} />
              </li>
            ) : (
              <HookCard key={hook.id} project={project} hook={hook} onEdit={() => setEditing(hook.id)} onRemove={() => setRemoving(hook)} />
            ),
          )}
        </ul>
      )}
      <ConfirmDialog
        open={removing !== null}
        onOpenChange={(open) => !open && setRemoving(null)}
        title={t('defaults.project.hookRemoveTitle', {
          name: removing?.name ?? '',
        })}
        description={t('defaults.project.hookRemoveDescription')}
        confirmLabel={t('common.delete')}
        destructive
        onConfirm={async () => {
          await api.removeHook(project.name, removing!.id);
          toast(t('defaults.project.hookRemoved', { name: removing!.name }));
          if (editing === removing!.id) setEditing(null);
          await refresh();
        }}
      />
    </SettingRow>
  );
}

function HookCard({ project, hook, onEdit, onRemove }: { project: T.Project; hook: T.Hook; onEdit: () => void; onRemove: () => void }) {
  const t = useT();
  const run = hook.lastRun;
  const [testing, setTesting] = useState(false);
  return (
    <li data-hook={hook.name} className="min-w-0 rounded-lg border border-line bg-surface-faint px-3.5 py-3 text-caption">
      <div className="flex min-w-0 items-start gap-2">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
          <span className="min-w-0 truncate font-mono text-ui font-medium text-primary">{hook.name}</span>
          <Badge>{hook.event === HookBeforeCreate ? t('defaults.project.hookBeforeCreate') : t('defaults.project.hookAfterRetire')}</Badge>
          {hook.required && <Badge tone="warning">{t('defaults.project.hookRequired')}</Badge>}
        </div>
        <div className="-my-1 -mr-1.5 flex shrink-0 items-center">
          <Button
            size="icon-sm"
            variant="ghost"
            data-hook-test
            aria-pressed={testing}
            title={t('defaults.project.hookTest')}
            aria-label={t('defaults.project.hookTest')}
            onClick={() => setTesting((open) => !open)}
          >
            <FlaskConical />
          </Button>
          <Button size="icon-sm" variant="ghost" data-hook-edit title={t('defaults.project.hookEdit')} aria-label={t('defaults.project.hookEdit')} onClick={onEdit}>
            <Pencil />
          </Button>
          <Button size="icon-sm" variant="danger" data-hook-remove title={t('common.delete')} aria-label={t('common.delete')} onClick={onRemove}>
            <Trash2 />
          </Button>
        </div>
      </div>
      <p className="mt-1 min-w-0 break-words text-subtle">
        {t('defaults.project.hookCalls', {
          tool: hook.tool,
          connector: hook.connector,
          seconds: hook.timeoutSeconds,
        })}
      </p>
      <Labelled label={t('defaults.project.hookArguments')}>{hook.arguments}</Labelled>
      {hook.when && <Labelled label={t('defaults.project.hookWhen')}>{hook.when}</Labelled>}
      <div className="mt-2 grid min-w-0 gap-1">
        {run ? (
          <>
            <p className={cn('flex min-w-0 items-start gap-1.5', run.ok ? 'text-subtle' : 'text-rose-300')} data-hook-last={run.ok ? 'ok' : 'failed'}>
              {run.ok ? <CircleCheck className="mt-px size-3.5 shrink-0 text-emerald-400" /> : <CircleAlert className="mt-px size-3.5 shrink-0" />}
              <span className="min-w-0 break-words">
                {t(run.ok ? 'defaults.project.hookLastOK' : 'defaults.project.hookLastFailed', { when: formatDateTime(run.at), agent: run.agent ?? '—' })}
                {run.test && <> {t('defaults.project.hookLastTest')}</>}
                {!run.ok && run.error && <>: {run.error}</>}
              </span>
            </p>
            {run.result && <Labelled label={t('defaults.project.hookResult')}>{run.result}</Labelled>}
          </>
        ) : (
          <p className="text-tertiary">{t('defaults.project.hookNeverRan')}</p>
        )}
        {hook.runs > 0 && (
          <p className="text-tertiary">
            {t('defaults.project.hookRuns', {
              runs: hook.runs,
              failed: hook.failed,
            })}
          </p>
        )}
      </div>
      {testing && <HookTest project={project} hook={hook} />}
    </li>
  );
}

// HookForm adds a hook, or changes one. The daemon checks it as it saves —
// the name, the connector, the template's placeholders — and its refusal is
// shown under the field it is about.
function HookForm({ project, hook, onDone }: { project: T.Project; hook?: T.Hook; onDone: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const id = useId();
  const [name, setName] = useState(hook?.name ?? '');
  const [event, setEvent] = useState(hook?.event ?? HookBeforeCreate);
  const [connector, setConnector] = useState(hook?.connector ?? '');
  const [tool, setTool] = useState(hook?.tool ?? '');
  const [required, setRequired] = useState(hook?.required ?? false);
  const [timeout, setTimeoutText] = useState(String(hook?.timeoutSeconds || 30));
  const [when, setWhen] = useState(hook?.when ?? '');
  const [args, setArgs] = useState(hook?.arguments ?? '{}');
  const [serverError, setServerError] = useState<{
    field: HookField;
    message: string;
  } | null>(null);

  const connectors = useQuery({
    queryKey: ['connectors', project.name],
    queryFn: () => api.connectors(project.name),
  });
  const usable = (connectors.data ?? []).filter((c) => c.enabled && !c.removed);

  const seconds = Number(timeout);
  const timeoutBad = timeoutProblem(timeout);
  const argsProblem = argumentsProblem(args);
  const incomplete = !name.trim() || !connector || !tool.trim();

  const save = useMutation({
    mutationFn: () => {
      const req: T.HookRequest = {
        name: name.trim(),
        event,
        connector,
        tool: tool.trim(),
        arguments: args.trim() || '{}',
        required: event === HookBeforeCreate && required,
        when: when.trim(),
        timeoutSeconds: seconds,
      };
      return hook ? api.updateHook(project.name, hook.id, req) : api.addHook(project.name, req);
    },
    onMutate: () => setServerError(null),
    onSuccess: async (saved) => {
      toast(
        t(hook ? 'defaults.project.hookSaved' : 'defaults.project.hookAdded', {
          name: saved.name,
        }),
      );
      await queryClient.invalidateQueries({
        queryKey: ['hooks', project.name],
      });
      onDone();
    },
    onError: (err) => {
      const message = errorMessage(err);
      setServerError({ field: errorField(message), message });
    },
  });

  // The server's refusal stays under its field until that field changes.
  const clearing =
    (field: HookField) =>
    <V,>(set: (v: V) => void) =>
    (v: V) => {
      set(v);
      if (serverError?.field === field) setServerError(null);
    };
  const errorOf = (field: HookField) =>
    serverError?.field === field ? (
      <span className="text-rose-300" data-hook-error={field}>
        {serverError.message}
      </span>
    ) : undefined;

  return (
    <form
      className="grid min-w-0 gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        if (!incomplete && !timeoutBad && !argsProblem && !save.isPending) save.mutate();
      }}
    >
      <div className="text-ui font-medium text-primary">{hook ? t('defaults.project.hookEditTitle', { name: hook.name }) : t('defaults.project.hookNewTitle')}</div>
      <div className="grid min-w-0 gap-3 @lg:grid-cols-2">
        <Field label={t('defaults.project.hookName')} htmlFor={`${id}-name`} hint={errorOf('name') ?? t('defaults.project.hookNameHint')}>
          <Input id={`${id}-name`} value={name} autoFocus={!hook} data-hook-field="name" placeholder="linear-ticket" onChange={(e) => clearing('name')(setName)(e.target.value)} />
        </Field>
        <Field label={t('defaults.project.hookEvent')} htmlFor={`${id}-event`}>
          <Select id={`${id}-event`} value={event} data-hook-field="event" onChange={clearing('required')(setEvent)}>
            <SelectOption value={HookBeforeCreate}>{t('defaults.project.hookBeforeCreate')}</SelectOption>
            <SelectOption value={HookAfterRetire}>{t('defaults.project.hookAfterRetire')}</SelectOption>
          </Select>
        </Field>
        <Field
          label={t('defaults.project.hookConnector')}
          htmlFor={`${id}-connector`}
          hint={
            errorOf('connector') ??
            (connectors.isError
              ? t('defaults.project.hookConnectorsFailed', {
                  error: errorMessage(connectors.error),
                })
              : connectors.isSuccess && usable.length === 0
                ? t('defaults.project.hookNoConnectors')
                : undefined)
          }
        >
          <Select
            id={`${id}-connector`}
            value={connector}
            data-hook-field="connector"
            disabled={connectors.isLoading}
            placeholder={connectors.isLoading ? t('defaults.project.hookConnectorsLoading') : t('defaults.project.hookConnectorPick')}
            onChange={(v) => {
              clearing('connector')(setConnector)(v);
              if (v !== connector) setTool('');
            }}
          >
            {usable.map((c) => (
              <SelectOption key={c.name} value={c.name}>
                {c.name}
              </SelectOption>
            ))}
            {connector && !usable.some((c) => c.name === connector) && <SelectOption value={connector}>{connector}</SelectOption>}
          </Select>
        </Field>
        <ToolPicker project={project} connector={connector} id={`${id}-tool`} value={tool} onChange={clearing('tool')(setTool)} error={errorOf('tool')} />
        <Field
          label={t('defaults.project.hookTimeout')}
          htmlFor={`${id}-timeout`}
          hint={errorOf('timeout') ?? (timeoutBad ? <span className="text-rose-300">{t('defaults.project.hookTimeoutRange', { max: maxHookTimeout })}</span> : undefined)}
        >
          <Input
            id={`${id}-timeout`}
            type="number"
            min={1}
            max={maxHookTimeout}
            step={1}
            value={timeout}
            data-hook-field="timeout"
            aria-invalid={timeoutBad || undefined}
            onChange={(e) => clearing('timeout')(setTimeoutText)(e.target.value)}
          />
        </Field>
        <Field label={t('defaults.project.hookWhenField')} htmlFor={`${id}-when`} hint={errorOf('when') ?? t('defaults.project.hookWhenHint', { on: 'vars.<name>', off: '!vars.<name>' })}>
          <Input
            id={`${id}-when`}
            value={when}
            className="font-mono"
            data-hook-field="when"
            placeholder="vars.ticket"
            onChange={(e) => clearing('when')(setWhen)(e.target.value)}
          />
        </Field>
      </div>
      {event === HookBeforeCreate && (
        <label className="flex min-w-0 items-start gap-2.5" htmlFor={`${id}-required`}>
          <Switch id={`${id}-required`} checked={required} data-hook-field="required" onCheckedChange={clearing('required')(setRequired)} className="mt-0.5" />
          <span className="min-w-0">
            <span className="block text-ui text-primary">{t('defaults.project.hookRequiredField')}</span>
            <span className="block text-caption text-subtle">{errorOf('required') ?? t('defaults.project.hookRequiredHint')}</span>
          </span>
        </label>
      )}
      <Field
        label={t('defaults.project.hookArguments')}
        htmlFor={`${id}-arguments`}
        hint={
          errorOf('arguments') ??
          (argsProblem ? (
            <span className="text-rose-300" data-hook-error="arguments-local">
              {argsProblem === 'json'
                ? t('defaults.project.hookArgumentsNotJSON')
                : t('defaults.project.hookArgumentsNotObject', {
                    example: '{"title": "{{title}}"}',
                  })}
            </span>
          ) : (
            t('defaults.project.hookArgumentsHint', {
              examples: '{{title}}, {{agent}}, {{before.<hook>.json.<path>}}',
            })
          ))
        }
      >
        <Textarea
          id={`${id}-arguments`}
          value={args}
          spellCheck={false}
          data-hook-field="arguments"
          aria-invalid={Boolean(argsProblem || serverError?.field === 'arguments') || undefined}
          className={cn('min-h-28 font-mono text-caption', (argsProblem || serverError?.field === 'arguments') && 'border-rose-500/60')}
          onChange={(e) => clearing('arguments')(setArgs)(e.target.value)}
        />
      </Field>
      {serverError?.field === 'form' && <SettingNote tone="error">{serverError.message}</SettingNote>}
      <div className="flex flex-wrap items-center justify-end gap-2">
        <Button size="sm" variant="ghost" onClick={onDone}>
          {t('common.cancel')}
        </Button>
        <Button size="sm" variant="primary" type="submit" data-hook-save disabled={incomplete || timeoutBad || Boolean(argsProblem) || save.isPending}>
          {save.isPending && <LoaderCircle className="animate-spin" />}
          {save.isPending ? t('common.saving') : hook ? t('common.save') : t('defaults.project.hookAdd')}
        </Button>
      </div>
    </form>
  );
}

// ToolPicker picks a hook's tool from its connector's, listed through the
// daemon with the project's credentials. When they can't be listed — the
// connector is signed out, or its server is down — the name is typed instead.
function ToolPicker({
  project,
  connector,
  id,
  value,
  onChange,
  error,
}: {
  project: T.Project;
  connector: string;
  id: string;
  value: string;
  onChange: (v: string) => void;
  error?: ReactNode;
}) {
  const t = useT();
  const tools = useQuery({
    queryKey: ['connector-tools', project.name, connector],
    queryFn: () => api.connectorTools(project.name, connector),
    enabled: connector !== '',
    retry: false,
    staleTime: 60_000,
  });
  const list = tools.data ?? [];
  const typed = tools.isError || (tools.isSuccess && list.length === 0);
  const hint =
    error ??
    (tools.isError
      ? t('defaults.project.hookToolsFailed', {
          error: errorMessage(tools.error),
        })
      : tools.isSuccess && list.length === 0
        ? t('defaults.project.hookNoTools')
        : undefined);
  return (
    <Field label={t('defaults.project.hookTool')} htmlFor={id} hint={hint}>
      {typed ? (
        <Input id={id} value={value} className="font-mono" data-hook-field="tool" placeholder="create_issue" onChange={(e) => onChange(e.target.value)} />
      ) : (
        <Select
          id={id}
          value={value}
          data-hook-field="tool"
          disabled={!connector || tools.isLoading}
          placeholder={!connector ? t('defaults.project.hookToolNeedsConnector') : tools.isLoading ? t('defaults.project.hookToolsLoading') : t('defaults.project.hookToolPick')}
          onChange={onChange}
        >
          {list.map((tool) => (
            <SelectOption key={tool.name} value={tool.name}>
              {tool.title && tool.title !== tool.name ? `${tool.name} — ${tool.title}` : tool.name}
            </SelectOption>
          ))}
          {value && !list.some((tool) => tool.name === value) && <SelectOption value={value}>{value}</SelectOption>}
        </Select>
      )}
    </Field>
  );
}

// sampleAgent is the Test's choice of a made-up agent rather than one of the
// project's.
const sampleAgent = '';

// HookTest tries a hook on a sample agent: by default it only renders the
// arguments; the real call, which the tool acts on, is opted into.
function HookTest({ project, hook }: { project: T.Project; hook: T.Hook }) {
  const t = useT();
  const id = useId();
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const mine = (agents.data ?? []).filter((a) => a.project === project.name && !isLeadName(a.name));
  const [agent, setAgent] = useState(sampleAgent);
  const [call, setCall] = useState(false);
  const test = useMutation({
    mutationFn: () => api.testHook(project.name, hook.id, { agent: agent || undefined, call }),
  });
  const run = test.data;
  return (
    <div className="mt-3 grid min-w-0 gap-3 border-t border-line-faint pt-3" data-hook-testing>
      <div className="grid min-w-0 gap-3 @lg:grid-cols-[minmax(0,1fr)_auto] @lg:items-end">
        <Field label={t('defaults.project.hookTestAgent')} htmlFor={`${id}-agent`}>
          <Select id={`${id}-agent`} value={agent} data-hook-test-agent onChange={setAgent}>
            <SelectOption value={sampleAgent}>{t('defaults.project.hookTestSample')}</SelectOption>
            {mine.map((a) => (
              <SelectOption key={a.name} value={a.name}>
                {a.title ? `${a.name} — ${a.title}` : a.name}
              </SelectOption>
            ))}
          </Select>
        </Field>
        <Button size="sm" variant={call ? 'primary' : 'secondary'} data-hook-test-run disabled={test.isPending} onClick={() => test.mutate()}>
          {test.isPending ? <LoaderCircle className="animate-spin" /> : <FlaskConical />}
          {call ? t('defaults.project.hookTestCall', { tool: hook.tool }) : t('defaults.project.hookTestRender')}
        </Button>
      </div>
      <label className="flex min-w-0 items-start gap-2.5" htmlFor={`${id}-call`}>
        <Switch id={`${id}-call`} checked={call} data-hook-test-call onCheckedChange={setCall} className="mt-0.5" />
        <span className="min-w-0">
          <span className="block text-ui text-primary">{t('defaults.project.hookTestCallLabel')}</span>
          <span className="block text-caption text-subtle">
            {t('defaults.project.hookTestCallHint', {
              tool: hook.tool,
              connector: hook.connector,
            })}
          </span>
        </span>
      </label>
      {test.isError && (
        <SettingNote tone="error">
          {t('defaults.project.hookTestFailed', {
            error: errorMessage(test.error),
          })}
        </SettingNote>
      )}
      {run && (
        <div className="grid min-w-0 gap-1" data-hook-test-result={run.skipped ? 'skipped' : run.ok ? 'ok' : 'failed'}>
          <p className={cn('flex min-w-0 items-start gap-1.5', run.ok ? 'text-subtle' : 'text-rose-300')}>
            {run.ok ? <CircleCheck className="mt-px size-3.5 shrink-0 text-emerald-400" /> : <CircleAlert className="mt-px size-3.5 shrink-0" />}
            <span className="min-w-0 break-words">
              {run.skipped
                ? t('defaults.project.hookTestSkipped', {
                    agent: run.agent ?? '—',
                  })
                : run.dryRun
                  ? run.ok
                    ? t('defaults.project.hookTestRendered', {
                        agent: run.agent ?? '—',
                      })
                    : t('defaults.project.hookTestRenderFailed', {
                        error: run.error ?? '',
                      })
                  : run.ok
                    ? t('defaults.project.hookTestCalled', {
                        agent: run.agent ?? '—',
                        ms: run.durationMs,
                      })
                    : t('defaults.project.hookTestCallFailed', {
                        error: run.error ?? '',
                        ms: run.durationMs,
                      })}
            </span>
          </p>
          {run.arguments && <Labelled label={t('defaults.project.hookTestArguments')}>{run.arguments}</Labelled>}
          {run.result && <Labelled label={t('defaults.project.hookResult')}>{run.result}</Labelled>}
        </div>
      )}
    </div>
  );
}

function Badge({ tone, children }: { tone?: 'warning'; children: ReactNode }) {
  return (
    <span
      className={cn(
        'shrink-0 rounded-full border px-1.5 py-px text-micro leading-4',
        tone === 'warning' ? 'border-amber-500/40 text-amber-300' : 'border-line-strong text-tertiary',
      )}
    >
      {children}
    </span>
  );
}

// Labelled is a block of JSON or text: wrapped, never wider than the card,
// and cut to a few lines so a long result doesn't take the page.
function Labelled({ label, children }: { label: string; children: string }) {
  return (
    <div className="mt-2 min-w-0">
      <div className="text-micro uppercase tracking-wide text-tertiary">{label}</div>
      <pre className="mt-0.5 max-h-24 min-w-0 overflow-y-auto whitespace-pre-wrap [overflow-wrap:anywhere] rounded bg-surface px-2 py-1.5 font-mono text-micro text-secondary">
        {children}
      </pre>
    </div>
  );
}
