// A project's schedules on the phone (#/sc/<project>), under More: each with
// when it runs next and how its last run went, and the project's recent runs,
// which open the agent they went to. With the "agents" scope a schedule's ⋯
// runs, edits, pauses and deletes it, and New schedule makes one
// (PhoneScheduleSheet.tsx); without it, the screen says where to allow that.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlarmClock, CircleAlert, Pause, Pencil, Play, Plus, RotateCw, Trash2 } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { projectLabel } from '../lib/projectName';
import { runLabel, whenLabel } from '../../shared/schedules';
import { cn, errorMessage, timeAgo, timeUntil } from '../lib/utils';
import type { Nav } from './nav';
import { ScopeNote } from './PhoneFields';
import { Missing } from './PhoneHeader';
import { PhoneScheduleSheet } from './PhoneScheduleSheet';
import { MoreButton, SheetButton, SheetMenu, type SheetItem } from './PhoneSheet';

type Opened = { what: 'new' } | { what: 'actions' | 'edit' | 'delete'; schedule: T.Schedule };

export function PhoneSchedulesScreen({ project, can, header, onOpen }: { project: string; can: boolean; header: (subtitle: string) => ReactNode; onOpen: Nav['open'] }) {
  const t = useT();
  const queryClient = useQueryClient();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const schedules = useQuery({ queryKey: ['schedules', project], queryFn: () => api.schedules(project) });
  const runs = useQuery({ queryKey: ['scheduleRuns', project], queryFn: () => api.scheduleRuns(project) });
  const [opened, setOpened] = useState<Opened | null>(null);
  const refresh = () =>
    Promise.all([queryClient.invalidateQueries({ queryKey: ['schedules', project] }), queryClient.invalidateQueries({ queryKey: ['scheduleRuns', project] })]);
  const onError = (err: unknown) => toast.error(errorMessage(err));
  const pause = useMutation({ mutationFn: (s: T.Schedule) => api.updateSchedule(project, s.id, { paused: !s.paused }), onSuccess: refresh, onError });
  const run = useMutation({
    mutationFn: (s: T.Schedule) => api.runSchedule(project, s.id),
    onSuccess: (r, s) => {
      void refresh();
      if (r.outcome === 'failed' || r.outcome === 'skipped') toast.error(`${s.title}: ${r.error ?? runLabel(r, t)}`);
      else toast.success(t(r.outcome === 'running' ? 'schedules.started' : 'schedules.ran', { title: s.title }));
    },
    onError,
  });
  const schedule = opened && 'schedule' in opened ? opened.schedule : undefined;
  const shut = (open: boolean) => !open && setOpened(null);
  const items = (s: T.Schedule): SheetItem[] => [
    { id: 'run', icon: Play, label: t('schedules.runNow'), onSelect: () => run.mutate(s) },
    { id: 'edit', icon: Pencil, label: t('schedules.edit'), onSelect: () => setOpened({ what: 'edit', schedule: s }) },
    { id: 'pause', icon: s.paused ? RotateCw : Pause, label: t(s.paused ? 'web.phone.schedule.resume' : 'web.phone.schedule.pause'), onSelect: () => pause.mutate(s) },
    { id: 'delete', icon: Trash2, label: t('schedules.delete'), onSelect: () => setOpened({ what: 'delete', schedule: s }) },
  ];
  const history = (runs.data ?? []).slice(0, 20);
  return (
    <>
      {header(projectLabel(project, projects.data))}
      {!schedules.data ? (
        <Missing loading={schedules.isPending} message={schedules.error ? errorMessage(schedules.error) : ''} />
      ) : (
        <div className="grid min-h-0 flex-1 grid-cols-[minmax(0,1fr)] content-start gap-3 overflow-y-auto px-3 pb-6 pt-2" data-phone-schedules={project}>
          {can ? (
            <div className="flex">
              <SheetButton icon={<Plus className="size-4" />} onClick={() => setOpened({ what: 'new' })} data-phone-schedule-new>
                {t('schedules.new')}
              </SheetButton>
            </div>
          ) : (
            <ScopeNote data-phone-create-off>{t('web.phone.changesOff')}</ScopeNote>
          )}
          {schedules.data.length === 0 && (
            <p className="flex flex-col items-center gap-2 px-6 py-10 text-center text-sm text-subtle">
              <AlarmClock className="size-5" />
              {t('web.phone.schedule.empty')}
            </p>
          )}
          <ul className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-2">
            {schedules.data.map((s) => (
              <ScheduleRow key={s.id} schedule={s} running={run.isPending && run.variables?.id === s.id} onActions={can ? () => setOpened({ what: 'actions', schedule: s }) : undefined} />
            ))}
          </ul>
          {history.length > 0 && (
            <section className="grid min-w-0 grid-cols-[minmax(0,1fr)]" data-phone-schedule-runs>
              <h2 className="flex min-h-9 items-center px-1 text-caption font-medium text-subtle">{t('schedules.history.recent')}</h2>
              <ul className="grid min-w-0 grid-cols-[minmax(0,1fr)]">
                {history.map((r) => (
                  <RunRow key={r.id} run={r} onOpen={r.agent ? () => onOpen({ kind: 'agent', ref: `${project}/${r.agent}` }) : r.chatItem ? () => onOpen({ kind: 'project', project }) : undefined} />
                ))}
              </ul>
            </section>
          )}
        </div>
      )}
      <SheetMenu open={opened?.what === 'actions'} onOpenChange={shut} title={schedule?.title ?? ''} items={schedule ? items(schedule) : []} data-phone-schedule-sheet />
      <PhoneScheduleSheet
        project={project}
        schedule={opened?.what === 'edit' ? schedule : undefined}
        open={opened?.what === 'new' || opened?.what === 'edit'}
        onOpenChange={shut}
        onSaved={(s) => {
          void refresh();
          setOpened(null);
          toast.success(t('schedules.saved', { title: s.title }));
        }}
      />
      <ConfirmDialog
        open={opened?.what === 'delete'}
        onOpenChange={shut}
        title={t('schedules.deleteTitle', { title: schedule?.title ?? '' })}
        description={t('schedules.deleteBody')}
        confirmLabel={t('schedules.delete')}
        destructive
        onConfirm={async () => {
          await api.removeSchedule(project, schedule!.id);
          await refresh();
        }}
      />
    </>
  );
}

function ScheduleRow({ schedule: s, running, onActions }: { schedule: T.Schedule; running: boolean; onActions?: () => void }) {
  const t = useT();
  const bad = s.lastRun?.outcome === 'failed' || s.lastRun?.outcome === 'skipped';
  return (
    <li className="flex min-w-0 items-start gap-1 rounded-2xl border border-line bg-surface-faint py-2 pl-3 pr-1" data-phone-schedule={s.id} data-phone-schedule-paused={s.paused || undefined}>
      <div className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)] gap-0.5 py-1">
        <p className="break-words text-body font-medium text-primary [overflow-wrap:anywhere]">{s.title}</p>
        <p className="break-words text-caption text-tertiary">
          {whenLabel(s, t)} · {t(s.target !== 'agent' ? 'schedules.target.lead' : s.session === 'reuse' ? 'schedules.target.reuse' : 'schedules.target.agent')}
          {s.quietIfNothing && ` · ${t('schedules.quietBadge')}`}
        </p>
        <p className={cn('text-caption', s.paused ? 'text-amber-300' : 'text-subtle')} data-phone-schedule-next>
          {s.paused ? t('schedules.paused') : s.kind === 'event' ? t('schedules.watching') : s.nextRun ? t('schedules.next', { when: timeUntil(s.nextRun) }) : t('schedules.noNext')}
        </p>
        {(running || s.lastRun) && (
          <p className={cn('break-words text-caption', bad && !running ? 'text-rose-300' : 'text-subtle')} data-phone-schedule-last>
            {running ? t('schedules.run.running') : t('web.phone.schedule.last', { outcome: runLabel(s.lastRun!, t), when: timeAgo(s.lastRun!.ranAt) })}
          </p>
        )}
      </div>
      {onActions && <MoreButton label={t('web.phone.schedule.actions', { title: s.title })} onClick={onActions} data-phone-schedule-actions={s.id} />}
    </li>
  );
}

function RunRow({ run, onOpen }: { run: T.ScheduleRun; onOpen?: () => void }) {
  const t = useT();
  const bad = run.outcome === 'failed' || run.outcome === 'skipped';
  const text = (
    <span className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)]">
      <span className="truncate text-body text-primary">{run.title}</span>
      <span className={cn('flex min-w-0 items-center gap-1 text-caption', bad ? 'text-rose-300' : onOpen ? 'text-brand-300' : 'text-subtle')}>
        {bad && <CircleAlert className="size-3 shrink-0" />}
        <span className="truncate">
          {runLabel(run, t)} · {timeAgo(run.ranAt)}
        </span>
      </span>
      {run.error && <span className="line-clamp-2 break-words text-caption text-subtle [overflow-wrap:anywhere]">{run.error}</span>}
    </span>
  );
  const look = 'flex min-h-14 w-full min-w-0 items-center rounded-xl px-1 py-1.5 text-left';
  return (
    <li className="min-w-0 border-b border-line-faint" data-phone-schedule-run={run.id}>
      {onOpen ? (
        <button type="button" onClick={onOpen} className={cn(look, 'active:bg-surface-raised')}>
          {text}
        </button>
      ) : (
        <div className={look}>{text}</div>
      )}
    </li>
  );
}
