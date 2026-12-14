// What a paired phone does to one agent (web/PhoneApp.tsx's agent screen):
// pause, resume or start it, stop it, retire it, and set, change or clear its
// goal. The daemon lets a phone with the "chat" scope do these and nothing
// beside them (internal/daemon/lan.go's lanWrites): retiring is stopping one
// named agent, never destroying it, and a goal's command checks are the
// computer's to add (lanRetireRefusal, lanGoalRefusal).
import * as DialogPrimitive from '@radix-ui/react-dialog';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Ellipsis, LoaderCircle, Moon, Pause, Play, Square, Target, X } from 'lucide-react';
import { useEffect, useId, useState, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { styleOf } from '../components/GoalChip';
import { Switch } from '../components/ui/switch';
import { lifecycleActions, type LifecycleAction } from '../lib/agentActions';
import { api } from '../lib/api';
import { draftOf, specOf, type GoalDraft } from '../lib/goal';
import { useT } from '../lib/i18n';
import { cn, errorMessage } from '../lib/utils';
import { canConfirmRetire, retireCheck } from './retireCheck';

// AgentActionsButton is the ⋯ in the agent screen's header, and the sheet
// it opens.
export function AgentActionsButton({ agent }: { agent: T.Agent }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const [retiring, setRetiring] = useState(false);
  return (
    <>
      <button
        type="button"
        aria-label={t('web.phone.agent.actions', { name: agent.title || agent.name })}
        aria-haspopup="dialog"
        onClick={() => setOpen(true)}
        className="flex size-11 shrink-0 items-center justify-center rounded-full text-secondary active:bg-surface-raised"
        data-phone-agent-actions
      >
        <Ellipsis className="size-5" />
      </button>
      <AgentActionsSheet
        agent={agent}
        open={open}
        onOpenChange={setOpen}
        onRetire={() => {
          setOpen(false);
          setRetiring(true);
        }}
      />
      <RetireDialog agent={agent} open={retiring} onOpenChange={setRetiring} />
    </>
  );
}

function AgentActionsSheet({ agent, open, onOpenChange, onRetire }: { agent: T.Agent; open: boolean; onOpenChange: (open: boolean) => void; onRetire: () => void }) {
  const t = useT();
  const [editing, setEditing] = useState(false);
  useEffect(() => {
    if (open) setEditing(false);
  }, [open]);
  const name = agent.title || agent.name;
  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-50 animate-fade-in bg-scrim backdrop-blur-[2px]" />
        <DialogPrimitive.Content
          aria-describedby={undefined}
          className="fixed inset-x-0 bottom-0 z-50 flex max-h-[85dvh] animate-sheet-up flex-col rounded-t-3xl border-t border-line-strong bg-modal pb-[env(safe-area-inset-bottom)] shadow-modal focus:outline-none"
          data-phone-agent-sheet
          onCloseAutoFocus={(e) => {
            e.preventDefault();
            document.querySelector<HTMLElement>('[data-phone-agent-actions]')?.focus();
          }}
        >
          <div className="mx-auto mt-2 h-1 w-10 shrink-0 rounded-full bg-line-strong" />
          <DialogPrimitive.Title className="shrink-0 truncate px-4 pb-1 pt-2 text-heading font-semibold text-title">
            {editing ? t(liveGoal(agent)?.status === 'active' && liveGoal(agent)?.source === 'agentbox' ? 'goal.edit.titleEdit' : 'goal.edit.title', { name }) : name}
          </DialogPrimitive.Title>
          <div className="grid min-h-0 grid-cols-[minmax(0,1fr)] content-start gap-4 overflow-y-auto overscroll-contain px-3 pb-4 pt-1">
            {editing ? (
              <GoalForm agent={agent} onDone={() => setEditing(false)} onSaved={() => onOpenChange(false)} />
            ) : (
              <>
                <GoalSection agent={agent} onEdit={() => setEditing(true)} />
                <MachineSection agent={agent} onDone={() => onOpenChange(false)} onRetire={onRetire} />
              </>
            )}
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}

const liveGoal = (agent: T.Agent) => (agent.goal && agent.goal.status !== 'cleared' ? agent.goal : undefined);

// keepGoal puts the goal the daemon answered with on the agent in the list.
function useKeepGoal(agent: T.Agent) {
  const queryClient = useQueryClient();
  return (goal: T.AgentGoal) => {
    queryClient.setQueryData<T.Agent[]>(['agents'], (list) => list?.map((a) => (a.ref === agent.ref ? { ...a, goal } : a)));
    void queryClient.invalidateQueries({ queryKey: ['agents'] });
  };
}

function GoalSection({ agent, onEdit }: { agent: T.Agent; onEdit: () => void }) {
  const t = useT();
  const keep = useKeepGoal(agent);
  const goal = liveGoal(agent);
  const clear = useMutation({
    mutationFn: () => api.clearGoal(agent.ref),
    onSuccess: (res) => {
      keep(res.goal);
      toast(t('goal.toast.cleared', { name: agent.title || agent.name }));
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const s = goal && styleOf(goal.status);
  const Icon = s?.icon ?? Target;
  // An active goal the AI tool keeps itself is the tool's to clear (/goal
  // clear in its chat), as on the computer.
  const toolActive = goal?.source === 'tool' && goal.status === 'active';
  return (
    <section className="grid gap-2" data-phone-agent-goal={goal?.status ?? 'none'}>
      <SectionLabel>{t('goal.edit.objective')}</SectionLabel>
      {goal && s ? (
        <div className={cn('flex min-w-0 items-start gap-2.5 rounded-2xl border px-3 py-2.5', s.className)}>
          <Icon className="mt-0.5 size-4 shrink-0" />
          <div className="min-w-0 flex-1">
            <p className="text-caption font-semibold">{t(s.label)}</p>
            <p className="break-words text-body text-primary">{goal.objective}</p>
          </div>
        </div>
      ) : (
        <p className="px-1 text-body text-subtle">{t('web.phone.agent.noGoal')}</p>
      )}
      <div className="flex gap-2">
        <SheetButton icon={<Target className="size-4" />} onClick={onEdit} data-phone-goal-edit>
          {t(goal?.status === 'active' ? 'goal.edit.saveEdit' : goal ? 'goal.bar.new' : 'goal.edit.save')}
        </SheetButton>
        {goal && !toolActive && (
          <SheetButton icon={clear.isPending ? <LoaderCircle className="size-4 animate-spin" /> : <X className="size-4" />} disabled={clear.isPending} onClick={() => clear.mutate()} data-phone-goal-clear>
            {t('goal.bar.clear')}
          </SheetButton>
        )}
      </div>
    </section>
  );
}

// GoalForm is a goal's objective and its two named checks. Command checks
// the goal already has are kept as they are, and shown; adding one is the
// computer's (the daemon refuses it from a phone).
function GoalForm({ agent, onDone, onSaved }: { agent: T.Agent; onDone: () => void; onSaved: () => void }) {
  const t = useT();
  const id = useId();
  const keep = useKeepGoal(agent);
  const [draft, setDraft] = useState<GoalDraft>(() => draftOf(liveGoal(agent)));
  const set = <K extends keyof GoalDraft>(key: K, v: GoalDraft[K]) => setDraft((d) => ({ ...d, [key]: v }));
  const spec = specOf(draft);
  const commands = draft.commands.split('\n').filter((c) => c.trim());
  const save = useMutation({
    mutationFn: (goal: T.GoalSpec) => api.setGoal(agent.ref, goal),
    onSuccess: (res) => {
      keep(res.goal);
      toast(t(res.told === 'aside' ? 'goal.toast.setWorking' : 'goal.toast.setIdle', { name: agent.title || agent.name }));
      onSaved();
    },
  });
  return (
    <form
      className="grid gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (spec) save.mutate(spec);
      }}
      data-phone-goal-form
    >
      <p className="px-1 text-caption text-subtle">{t('goal.edit.description')}</p>
      <label htmlFor={`${id}-objective`} className="grid gap-1.5">
        <SectionLabel>{t('goal.edit.objective')}</SectionLabel>
        <textarea
          id={`${id}-objective`}
          autoFocus
          rows={3}
          value={draft.objective}
          placeholder={t('goal.edit.objectivePlaceholder')}
          onChange={(e) => set('objective', e.target.value)}
          className="min-h-20 w-full resize-none rounded-2xl border border-line bg-surface-faint px-3 py-2.5 text-body text-primary placeholder:text-subtle focus:border-brand-500 focus:outline-none"
          data-phone-goal-objective
        />
      </label>
      <div className="grid gap-1">
        <SectionLabel>{t('goal.edit.checks')}</SectionLabel>
        {(['prOpen', 'ciGreen'] as const).map((key) => (
          <label key={key} className="flex min-h-11 items-center justify-between gap-3 px-1 text-body text-secondary">
            <span>{t(key === 'prOpen' ? 'goal.check.pr_open' : 'goal.check.ci_green')}</span>
            <Switch checked={draft[key]} onCheckedChange={(v) => set(key, v)} aria-label={t(key === 'prOpen' ? 'goal.check.pr_open' : 'goal.check.ci_green')} />
          </label>
        ))}
        {commands.map((c) => (
          <p key={c} className="truncate px-1 text-caption text-tertiary">
            {t('goal.check.command', { command: c })}
          </p>
        ))}
        <p className="px-1 text-caption text-subtle">{t(commands.length ? 'web.phone.agent.commandsKept' : 'web.phone.agent.commandsOnComputer')}</p>
      </div>
      {save.error && (
        <p className="rounded-2xl border border-rose-500/40 bg-rose-500/10 px-3 py-2 text-body text-rose-200" role="alert">
          {errorMessage(save.error)}
        </p>
      )}
      <div className="flex gap-2">
        <SheetButton onClick={onDone}>{t('common.cancel')}</SheetButton>
        <SheetButton type="submit" primary disabled={!spec || save.isPending} icon={save.isPending ? <LoaderCircle className="size-4 animate-spin" /> : undefined} data-phone-goal-save>
          {t(liveGoal(agent)?.status === 'active' && liveGoal(agent)?.source === 'agentbox' ? 'goal.edit.saveEdit' : 'goal.edit.save')}
        </SheetButton>
      </div>
    </form>
  );
}

const lifecycleIcon = { pause: Pause, resume: Play, start: Play, stop: Square };
const lifecycleLabel = { pause: 'agent.action.pause', resume: 'agent.action.resume', start: 'common.start', stop: 'common.stop' } as const;
const lifecycleDone = { pause: 'web.phone.agent.paused', resume: 'web.phone.agent.resumed', start: 'web.phone.agent.started', stop: 'web.phone.agent.stopped' } as const;

function MachineSection({ agent, onDone, onRetire }: { agent: T.Agent; onDone: () => void; onRetire: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const name = agent.title || agent.name;
  const action = useMutation({
    mutationFn: (a: LifecycleAction) => api.agentAction(agent.ref, a),
    onSuccess: (_, a) => {
      toast(t(lifecycleDone[a], { name }));
      void queryClient.invalidateQueries({ queryKey: ['agents'] });
      onDone();
    },
    onError: (err) => toast.error(t('web.phone.agent.failed', { name }), { description: errorMessage(err) }),
  });
  const actions = lifecycleActions(agent.state);
  // Retiring is stopping it for good, so it is offered while there is a
  // machine to stop, as on the computer.
  const canRetire = agent.state === 'running' || agent.state === 'paused';
  return (
    <section className="grid gap-2" data-phone-agent-machine={agent.state}>
      <SectionLabel>{t('web.phone.agent.machine')}</SectionLabel>
      <div className="grid gap-1.5">
        {actions.map((a) => {
          const Icon = lifecycleIcon[a];
          const pending = action.isPending && action.variables === a;
          return (
            <SheetRow key={a} icon={pending ? <LoaderCircle className="size-4 animate-spin" /> : <Icon className="size-4" />} disabled={action.isPending} onClick={() => action.mutate(a)} hint={t(`web.phone.agent.${a}Hint`)} data-phone-agent-action={a}>
              {t(lifecycleLabel[a])}
            </SheetRow>
          );
        })}
        {canRetire && (
          <SheetRow icon={<Moon className="size-4" />} disabled={action.isPending} onClick={onRetire} hint={t('web.phone.agent.retireHint')} data-phone-agent-action="retire">
            {t('web.phone.agent.retire')}
          </SheetRow>
        )}
        {actions.length === 0 && !canRetire && <p className="px-1 text-body text-subtle">{t('web.phone.agent.noMachineActions', { state: agent.state })}</p>}
      </div>
    </section>
  );
}

// RetireDialog asks before retiring, having asked the daemon what retiring
// would do (a dry run): an agent with uncommitted work is refused, which a
// phone can't override, and one whose branch has commits nowhere else is
// warned about. Retiring stops its machine and keeps its worktree and branch.
function RetireDialog({ agent, open, onOpenChange }: { agent: T.Agent; open: boolean; onOpenChange: (open: boolean) => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const name = agent.title || agent.name;
  const dry = useQuery({
    queryKey: ['phone-retire-dry', agent.ref],
    queryFn: () => api.retire(agent.project, { how: 'stop', agents: [agent.name], dryRun: true }),
    enabled: open,
    staleTime: 0,
    gcTime: 0,
  });
  const who = dry.data?.retired[0];
  const check = retireCheck(dry);
  const skipped = dry.data?.skipped[0];
  const branch = who?.branch || skipped?.branch || agent.branch;
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('web.phone.agent.retireTitle', { name })}
      description={t('web.phone.agent.retireDescription', { branch })}
      confirmLabel={t('web.phone.agent.retire')}
      destructive
      // Only once the check is back and found nothing the daemon would refuse:
      // not while it runs, nor when it failed.
      confirmDisabled={!canConfirmRetire(check)}
      onConfirm={async () => {
        const res = await api.retire(agent.project, { how: 'stop', agents: [agent.name] });
        if (res.retired.length === 0) throw new Error(t('web.phone.agent.retireRefused', { reason: res.skipped[0]?.reason ?? '' }));
        toast(t('web.phone.agent.retired', { name }));
        await queryClient.invalidateQueries({ queryKey: ['agents'] });
      }}
    >
      <div data-phone-retire-check={check}>
        {dry.isPending ? (
          <p className="flex items-center gap-2 text-body text-subtle">
            <LoaderCircle className="size-4 animate-spin" />
            {t('web.phone.agent.retireChecking')}
          </p>
        ) : check === 'failed' ? (
          // The check failed, or answered nothing about this agent (gone
          // from its project since): either way, say so and offer it again.
          <div className="grid gap-2">
            <Warning tone="rose">{t('web.phone.agent.retireCheckFailed', { error: dry.error ? errorMessage(dry.error) : t('web.phone.agent.retireCheckEmpty') })}</Warning>
            <SheetButton onClick={() => void dry.refetch()} disabled={dry.isFetching} icon={dry.isFetching ? <LoaderCircle className="size-4 animate-spin" /> : undefined} data-phone-retire-retry>
              {t('web.phone.agent.retireRetry')}
            </SheetButton>
          </div>
        ) : skipped ? (
          <Warning tone="rose">{t('web.phone.agent.retireRefused', { reason: skipped.reason ?? '' })}</Warning>
        ) : who?.unpushed ? (
          <Warning tone="amber">{t('web.phone.agent.retireUnpushed', { branch })}</Warning>
        ) : who?.unpushedUnknown ? (
          <Warning tone="amber">{t('web.phone.agent.retireUnpushedUnknown', { branch })}</Warning>
        ) : null}
      </div>
    </ConfirmDialog>
  );
}

function Warning({ tone, children }: { tone: 'rose' | 'amber'; children: ReactNode }) {
  return (
    <p
      role="alert"
      className={cn(
        'rounded-xl border px-3 py-2 text-body',
        tone === 'rose' ? 'border-rose-500/40 bg-rose-500/10 text-rose-200' : 'border-amber-500/40 bg-amber-500/10 text-amber-200',
      )}
    >
      {children}
    </p>
  );
}

function SectionLabel({ children }: { children: ReactNode }) {
  return <span className="px-1 text-caption font-medium text-tertiary">{children}</span>;
}

function SheetButton({
  icon,
  primary,
  children,
  type = 'button',
  ...rest
}: { icon?: ReactNode; primary?: boolean; children: ReactNode; type?: 'button' | 'submit' } & Omit<React.ButtonHTMLAttributes<HTMLButtonElement>, 'type'>) {
  return (
    <button
      type={type}
      {...rest}
      className={cn(
        'flex min-h-11 flex-1 items-center justify-center gap-2 rounded-full px-4 text-body font-medium disabled:opacity-50',
        primary ? 'bg-brand-500 text-on-brand active:bg-brand-600' : 'border border-line bg-surface-faint text-primary active:bg-surface-raised',
      )}
    >
      {icon}
      {children}
    </button>
  );
}

function SheetRow({ icon, hint, children, ...rest }: { icon: ReactNode; hint: string; children: ReactNode } & React.ButtonHTMLAttributes<HTMLButtonElement>) {
  return (
    <button type="button" {...rest} className="flex min-h-14 w-full items-center gap-3 rounded-2xl border border-line bg-surface-faint px-3 py-2 text-left active:bg-surface-raised disabled:opacity-50">
      <span className="flex size-8 shrink-0 items-center justify-center rounded-full bg-surface-raised text-secondary">{icon}</span>
      <span className="min-w-0 flex-1">
        <span className="block text-body font-medium text-primary">{children}</span>
        <span className="block text-caption text-subtle">{hint}</span>
      </span>
    </button>
  );
}
