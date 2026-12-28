import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, LoaderCircle, Plus, ShieldCheck, Terminal, X } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import * as A from '../../shared/api';
import { api } from '../lib/api';
import { commandFormProblems, commandRequest, type CommandVariable } from '../lib/connectors';
import { useT } from '../lib/i18n';
import { cn, errorMessage } from '../lib/utils';
import { Button } from './ui/button';
import { Code, Notice } from './ui/card';
import { Dialog, DialogContent, DialogDescription, DialogTitle } from './ui/dialog';
import { Field, Input, Textarea } from './ui/input';

// Connectors that run a command on the user's own computer: a stdio MCP
// server, like Roblox Studio's. Such a connector is always AgentBox-wide and
// off; the user approves the exact command on the computer (HostConnector, the
// computer's own answer, not the daemon's), and turns it on for a project.

// CommandForm adds one, or with connector changes what it runs, after which it
// needs approving again.
export function CommandForm({
  connector,
  taken,
  onDone,
}: {
  connector?: T.Connector;
  taken: string[];
  onDone: (connector: T.Connector) => Promise<void> | void;
}) {
  const t = useT();
  const [name, setName] = useState(connector?.name ?? '');
  const [command, setCommand] = useState(connector?.command?.command ?? '');
  const [args, setArgs] = useState((connector?.command?.args ?? []).join('\n'));
  const [env, setEnv] = useState<CommandVariable[]>((connector?.command?.env ?? []).map((n) => ({ name: n, value: '', kept: true })));
  const save = useMutation({
    mutationFn: () => api.setConnector('', name, { url: '', command: commandRequest(command, args, env) }),
    onSuccess: onDone,
  });
  const problems = commandFormProblems({ name, command, env, taken: connector ? [] : taken });
  const ready = Object.keys(problems).length === 0;
  const change = (i: number, v: Partial<CommandVariable>) => setEnv((all) => all.map((e, j) => (j === i ? { ...e, ...v } : e)));

  return (
    <form
      className="mt-3 grid gap-4 border-t border-line-faint pt-4"
      data-connector-form="command"
      onSubmit={(event) => {
        event.preventDefault();
        if (ready && !save.isPending) save.mutate();
      }}
    >
      <Notice tone="warning">{t('project.connectors.command.warning')}</Notice>
      <div className="grid gap-4 sm:grid-cols-[minmax(0,0.7fr)_minmax(0,1.6fr)]">
        <Field label={t('project.connectors.nameLabel')} htmlFor="command-name" hint={hint(problems.name, t('project.connectors.nameHint'))}>
          <Input
            id="command-name"
            className="font-mono text-ui"
            placeholder="roblox"
            autoComplete="off"
            spellCheck={false}
            disabled={!!connector}
            value={name}
            onChange={(event) => setName(event.target.value.toLowerCase())}
          />
        </Field>
        <Field label={t('project.connectors.command.program')} htmlFor="command-program" hint={hint(problems.command, t('project.connectors.command.programHint'))}>
          <Input
            id="command-program"
            className="font-mono text-ui"
            placeholder="~/.local/bin/roblox-studio-mcp"
            autoComplete="off"
            spellCheck={false}
            value={command}
            onChange={(event) => setCommand(event.target.value)}
          />
        </Field>
      </div>
      <Field label={t('project.connectors.command.args')} htmlFor="command-args" hint={t('project.connectors.command.argsHint')}>
        <Textarea
          id="command-args"
          rows={Math.min(8, Math.max(2, args.split('\n').length))}
          className="font-mono text-ui"
          autoComplete="off"
          spellCheck={false}
          value={args}
          onChange={(event) => setArgs(event.target.value)}
        />
      </Field>
      <div className="grid gap-2">
        <span className="text-ui font-medium text-secondary">{t('project.connectors.command.env')}</span>
        {env.map((e, i) => (
          <div key={i} className="flex min-w-0 items-center gap-2">
            <Input
              className="min-w-0 flex-1 font-mono text-ui"
              aria-label={t('project.connectors.command.envName')}
              placeholder="API_KEY"
              autoComplete="off"
              spellCheck={false}
              value={e.name}
              onChange={(event) => change(i, { name: event.target.value, kept: false })}
            />
            <Input
              type="password"
              className="min-w-0 flex-1 font-mono text-ui"
              aria-label={t('project.connectors.command.envValue', { name: e.name })}
              placeholder={e.kept ? t('project.connectors.command.envKept') : t('project.connectors.command.envValuePlaceholder')}
              autoComplete="off"
              spellCheck={false}
              value={e.value}
              onChange={(event) => change(i, { value: event.target.value })}
            />
            <Button type="button" variant="ghost" size="icon-sm" aria-label={t('project.connectors.command.envRemove', { name: e.name })} onClick={() => setEnv((all) => all.filter((_, j) => j !== i))}>
              <X />
            </Button>
          </div>
        ))}
        <p className={cn('text-xs leading-relaxed', problems.env && !problems.env.empty ? 'text-rose-300' : 'text-subtle')}>{problems.env?.message ?? t('project.connectors.command.envHint')}</p>
        <div>
          <Button type="button" size="sm" variant="ghost" onClick={() => setEnv((all) => [...all, { name: '', value: '' }])}>
            <Plus />
            {t('project.connectors.command.envAdd')}
          </Button>
        </div>
      </div>
      {save.error && <Notice>{errorMessage(save.error)}</Notice>}
      <div className="flex items-center gap-3">
        <p className="text-xs leading-relaxed text-subtle">{t('project.connectors.command.next')}</p>
        <Button type="submit" variant="primary" className="ml-auto" disabled={!ready || save.isPending}>
          {save.isPending ? <LoaderCircle className="animate-spin" /> : <Terminal />}
          {connector ? t('common.save') : t('project.connectors.command.add')}
        </Button>
      </div>
    </form>
  );
}

function hint(problem: { message: string; empty?: boolean } | undefined, usual: string) {
  if (!problem) return usual;
  return <span className={cn(!problem.empty && 'text-rose-300')}>{problem.message}</span>;
}

// ChangeCommandDialog is the form on a connector there already.
export function ChangeCommandDialog({ connector, onClose, onChanged }: { connector: T.Connector; onClose: () => void; onChanged: (c: T.Connector) => void }) {
  const t = useT();
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[85vh] max-w-2xl overflow-y-auto">
        <DialogTitle>{t('project.connectors.command.changeTitle', { name: connector.name })}</DialogTitle>
        <DialogDescription>{t('project.connectors.command.changeDescription')}</DialogDescription>
        <CommandForm connector={connector} taken={[]} onDone={onChanged} />
      </DialogContent>
    </Dialog>
  );
}

// ApproveCommandDialog shows what this computer would run, as the computer
// itself says, and approves exactly that. Once it may, it is tried, so what is
// wrong shows here rather than in an agent's first call.
export function ApproveCommandDialog({ connector, onClose }: { connector: T.Connector; onClose: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const id = connector.command!.id;
  const shown = useQuery({ queryKey: ['hostConnector', id], queryFn: () => window.agentbox.hostConnector.show(id), retry: false, staleTime: 0, gcTime: 0 });
  const approve = useMutation({
    mutationFn: async () => {
      await window.agentbox.hostConnector.approve(id, { fingerprint: shown.data!.fingerprint, path: shown.data!.path });
      return tryCommand(connector.name);
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['connectors'] }),
    onSuccess: (now) => {
      if (now.status === A.ConnectorConnected) {
        toast.success(t('project.connectors.command.works', { name: now.name, count: now.command?.tools ?? 0 }), { description: t('project.connectors.command.turnOnNext') });
      } else {
        const why = now.command?.state === A.CommandStarting ? 'project.connectors.command.stillStarting' : 'project.connectors.command.approvedNotWorking';
        toast.warning(t(why, { name: now.name }), { description: now.error });
      }
      onClose();
    },
  });
  const c = shown.data;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[85vh] max-w-xl overflow-y-auto" data-connector-approve={connector.name}>
        <DialogTitle>{t('project.connectors.command.approveTitle', { name: connector.name })}</DialogTitle>
        <DialogDescription>{t('project.connectors.command.approveDescription')}</DialogDescription>
        {shown.isPending && (
          <p className="flex items-center gap-2 py-4 text-ui text-subtle">
            <LoaderCircle className="size-4 animate-spin" /> {t('project.connectors.command.asking')}
          </p>
        )}
        {shown.error && (
          <div className="mt-3 grid gap-2">
            <Notice>{errorMessage(shown.error)}</Notice>
            <p className="text-caption text-subtle">{t.rich('project.connectors.command.approveInTerminal', { code: () => <Code>{`agentbox connector approve ${connector.name}`}</Code> })}</p>
          </div>
        )}
        {c && (
          <div className="mt-3 grid min-w-0 gap-3">
            <pre className="min-w-0 whitespace-pre-wrap break-all rounded-xl border border-line-faint bg-sunken px-3 py-2.5 font-mono text-ui text-primary" data-connector-line>
              {c.line}
            </pre>
            <dl className="grid gap-1 text-caption text-subtle">
              {c.path !== c.command && (
                <div className="flex min-w-0 gap-2">
                  <dt className="shrink-0">{t('project.connectors.command.programIs')}</dt>
                  <dd className="min-w-0 break-all font-mono text-secondary">{c.path}</dd>
                </div>
              )}
              <div className="flex min-w-0 gap-2">
                <dt className="shrink-0">{t('project.connectors.command.variables')}</dt>
                <dd className="min-w-0 break-all font-mono text-secondary">{c.env.length > 0 ? c.env.join(', ') : t('project.connectors.command.noVariables')}</dd>
              </div>
            </dl>
            <Notice tone="warning">{t('project.connectors.command.approveWarning')}</Notice>
          </div>
        )}
        {approve.error && <Notice>{errorMessage(approve.error)}</Notice>}
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>
            {t('project.connectors.command.notNow')}
          </Button>
          <Button variant="primary" disabled={!c || approve.isPending} onClick={() => approve.mutate()}>
            {approve.isPending ? <LoaderCircle className="animate-spin" /> : <ShieldCheck />}
            {t('project.connectors.command.approve')}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

// tryCommand starts a connector's command, once the daemon has heard that it
// may: the approval reaches it from the computer, not from here.
async function tryCommand(name: string): Promise<T.Connector> {
  for (let i = 0; ; i++) {
    const c = await api.checkConnector(name);
    if (c.status !== A.ConnectorApproval || i === 10) return c;
    await new Promise((resolve) => setTimeout(resolve, 200));
  }
}

// CommandError is why a command doesn't work, with what it last wrote.
export function CommandError({ children }: { children: string }) {
  return (
    <p className="flex min-w-0 items-start gap-1.5 text-caption text-rose-300" data-connector-command-error>
      <AlertTriangle className="mt-0.5 size-3.5 shrink-0" />
      <span className="min-w-0 whitespace-pre-wrap break-words">{children}</span>
    </p>
  );
}
