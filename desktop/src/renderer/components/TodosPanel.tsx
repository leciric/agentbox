import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowDown, ArrowUp, Bot, Check, Hourglass, ListTodo, LoaderCircle, Pencil, Play, Plus, Trash2 } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import * as T from '../../shared/api';
import type { View } from '../App';
import { api } from '../lib/api';
import { formatDateTime, useT } from '../lib/i18n';
import { cn, errorMessage } from '../lib/utils';
import { movedAmongOpen, openTodos } from '../web/todoList';
import { ConfirmDialog } from './ConfirmDialog';
import { QuotaPlanner } from './QuotaPlanner';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Input, Textarea } from './ui/input';
import { Tip } from './ui/tooltip';

// TodosPanel is a project's todo list, in the right panel beside its lead's
// chat (internal/daemon/todos.go): the list the project's chat and the phone
// keep too. Each open todo can be started by hand, or marked to start by
// itself when there is quota to spare, which the planner at the top decides.
export function TodosPanel({ project, onSelect }: { project: string; onSelect: (view: View) => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const todos = useQuery({ queryKey: ['todos', project], queryFn: () => api.todos(project) });
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const [text, setText] = useState('');
  const [deleting, setDeleting] = useState<T.Todo | null>(null);
  const change = useMutation({
    mutationFn: (write: () => Promise<unknown>) => write(),
    onError: (err) => toast.error(errorMessage(err)),
    onSettled: () =>
      Promise.all([queryClient.invalidateQueries({ queryKey: ['todos', project] }), queryClient.invalidateQueries({ queryKey: ['quotaPlan', project] })]),
  });
  const list = todos.data ?? [];
  const open = openTodos(list);
  const done = list.filter((x) => x.done);
  const add = () => {
    const value = text.trim();
    if (!value || change.isPending) return;
    change.mutate(() => api.addTodo(project, value), { onSuccess: () => setText('') });
  };
  const row = (x: T.Todo) => (
    <TodoRow
      key={x.id}
      todo={x}
      agent={x.agent ? agents.data?.find((a) => a.ref === `${project}/${x.agent}`) : undefined}
      busy={change.isPending}
      up={movedAmongOpen(list, x.id, -1)}
      down={movedAmongOpen(list, x.id, 1)}
      onUpdate={(req) => change.mutate(() => api.updateTodo(project, x.id, req))}
      onMove={(next) => change.mutate(() => api.orderTodos(project, next.map((y) => y.id)))}
      onStart={() => change.mutate(() => api.startTodo(project, x.id, {}))}
      onDelete={() => setDeleting(x)}
      onAgent={(ref) => onSelect({ kind: 'agent', ref })}
    />
  );
  return (
    <div className="grid min-w-0 gap-4" data-todos={project}>
      <QuotaPlanner project={project} />
      <form
        className="flex min-w-0 gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          add();
        }}
      >
        <Input value={text} maxLength={4000} onChange={(e) => setText(e.target.value)} placeholder={t('mobile.todos.placeholder')} aria-label={t('mobile.todos.placeholder')} className="min-w-0 flex-1" data-todo-new />
        <Button type="submit" variant="primary" disabled={!text.trim() || change.isPending} data-todo-add>
          <Plus /> {t('common.add')}
        </Button>
      </form>
      {todos.error && <p className="text-ui text-subtle">{errorMessage(todos.error)}</p>}
      {todos.isSuccess && open.length === 0 && (
        <p className="flex items-center gap-2 rounded-xl border border-dashed border-line px-4 py-5 text-ui text-subtle" data-todos-empty>
          <ListTodo className="size-4 shrink-0" /> {t(done.length ? 'web.phone.todo.allDone' : 'mobile.todos.empty')}
        </p>
      )}
      <ul className="grid min-w-0 gap-2">{open.map(row)}</ul>
      {done.length > 0 && (
        <details className="min-w-0" data-todos-done>
          <summary className="cursor-pointer text-caption font-medium text-faint">{t('mobile.todos.done', { count: done.length })}</summary>
          <ul className="mt-2 grid min-w-0 gap-2">{done.map(row)}</ul>
        </details>
      )}
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(next) => !next && setDeleting(null)}
        title={t('mobile.todos.deleteAsk')}
        description={deleting?.text}
        confirmLabel={t('common.delete')}
        destructive
        onConfirm={async () => {
          if (deleting) await change.mutateAsync(() => api.removeTodo(project, deleting.id));
          setDeleting(null);
        }}
      />
    </div>
  );
}

function TodoRow({ todo, agent, busy, up, down, onUpdate, onMove, onStart, onDelete, onAgent }: {
  todo: T.Todo;
  agent?: T.Agent;
  busy: boolean;
  up?: T.Todo[];
  down?: T.Todo[];
  onUpdate: (req: T.TodoRequest) => void;
  onMove: (next: T.Todo[]) => void;
  onStart: () => void;
  onDelete: () => void;
  onAgent: (ref: string) => void;
}) {
  const t = useT();
  const [editing, setEditing] = useState<string | null>(null);
  // How the job making its agent goes, as the event stream says (jobs.ts).
  const job = useQuery<T.Job>({ queryKey: ['job', todo.job], queryFn: () => Promise.reject(new Error()), enabled: false }).data;
  const making = !!todo.job && !todo.agent && job?.status === T.JobRunning;
  const free = !todo.done && !agent && !making;
  const save = () => {
    const text = editing?.trim();
    if (text && text !== todo.text) onUpdate({ text });
    setEditing(null);
  };
  return (
    <li className="flex min-w-0 items-start gap-2.5 rounded-xl border border-line bg-surface px-3 py-2.5" data-todo={todo.id} data-todo-spare={todo.spare || undefined}>
      <button
        type="button"
        role="checkbox"
        aria-checked={todo.done}
        aria-label={`${t(todo.done ? 'mobile.todos.uncheck' : 'mobile.todos.check')}: ${todo.text}`}
        onClick={() => onUpdate({ done: !todo.done })}
        className={cn('mt-0.5 flex size-4 shrink-0 items-center justify-center rounded border', todo.done ? 'border-brand-400 bg-brand-500 text-on-brand' : 'border-line-vivid hover:border-brand-400')}
        data-todo-check
      >
        {todo.done && <Check className="size-3" />}
      </button>
      <div className="grid min-w-0 flex-1 gap-1">
        {editing === null ? (
          <p className={cn('line-clamp-4 whitespace-pre-wrap text-body [overflow-wrap:anywhere]', todo.done ? 'text-subtle line-through' : 'text-primary')}>{todo.text}</p>
        ) : (
          <div className="grid gap-1.5">
            <Textarea value={editing} rows={3} maxLength={4000} autoFocus aria-label={t('web.phone.todo.text')} onChange={(e) => setEditing(e.target.value)} />
            <div className="flex gap-1.5">
              <Button size="sm" variant="primary" disabled={!editing.trim()} onClick={save}>{t('common.save')}</Button>
              <Button size="sm" variant="ghost" onClick={() => setEditing(null)}>{t('common.cancel')}</Button>
            </div>
          </div>
        )}
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-caption text-faint empty:hidden">
          {todo.spare && !todo.done && (
            <Badge variant="brand" data-todo-spare-badge>
              <Hourglass /> {t('quota.badge')}
            </Badge>
          )}
          {todo.spareAt && <span data-todo-spare-at>{t('quota.startedAt', { when: formatDateTime(todo.spareAt) })}</span>}
          {todo.createdBy === 'lead' && <span>{t('mobile.todos.byLead')}</span>}
          {making && (
            <span className="inline-flex items-center gap-1">
              <LoaderCircle className="size-3 animate-spin" /> {t('web.phone.todo.creating')}
            </span>
          )}
          {agent && (
            <button type="button" onClick={() => onAgent(agent.ref)} className="inline-flex min-w-0 items-center gap-1 text-brand-300 hover:underline" data-todo-agent={agent.name}>
              <Bot className="size-3 shrink-0" /> <span className="truncate">{agent.title || agent.name}</span>
            </button>
          )}
        </div>
        {editing === null && (
          <div className="-ml-2 flex flex-wrap items-center">
            {free && (
              <>
                <Button size="sm" variant="ghost" disabled={busy} onClick={onStart} data-todo-start>
                  <Play /> {t('common.start')}
                </Button>
                <Tip label={t('quota.mark.tip')}>
                  <Button size="sm" variant="ghost" disabled={busy} aria-pressed={!!todo.spare} onClick={() => onUpdate({ spare: !todo.spare })} data-todo-mark>
                    <Hourglass /> {t(todo.spare ? 'quota.unmark' : 'quota.mark')}
                  </Button>
                </Tip>
              </>
            )}
            <span className="ml-auto flex items-center">
              {up && <IconButton label={t('mobile.todos.moveUp')} icon={<ArrowUp />} disabled={busy} onClick={() => onMove(up)} />}
              {down && <IconButton label={t('mobile.todos.moveDown')} icon={<ArrowDown />} disabled={busy} onClick={() => onMove(down)} />}
              <IconButton label={t('web.phone.todo.edit')} icon={<Pencil />} disabled={busy} onClick={() => setEditing(todo.text)} />
              <IconButton label={t('common.delete')} icon={<Trash2 />} disabled={busy} onClick={onDelete} />
            </span>
          </div>
        )}
      </div>
    </li>
  );
}

function IconButton({ label, icon, disabled, onClick }: { label: string; icon: React.ReactNode; disabled: boolean; onClick: () => void }) {
  return (
    <Tip label={label}>
      <Button size="sm" variant="ghost" className="px-1.5" aria-label={label} disabled={disabled} onClick={onClick}>
        {icon}
      </Button>
    </Tip>
  );
}
