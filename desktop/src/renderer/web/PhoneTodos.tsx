// A project's to-dos on the phone: add, check off, edit, move up or down and
// delete them ("todos"), and start one, which hands it to a new agent
// ("agents"). A phone without a scope sees the list and where to allow it.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowDown, ArrowUp, Bot, Check, LoaderCircle, Pencil, Play, Plus, Trash2 } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import * as T from '../../shared/api';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { api } from '../lib/api';
import { formatDateTime, useT } from '../lib/i18n';
import { cn, errorMessage } from '../lib/utils';
import type { Nav } from './nav';
import { AreaField, ScopeNote, SheetForm } from './PhoneFields';
import { Fold } from './PhoneFold';
import { Missing } from './PhoneHeader';
import { NewAgentSheet } from './PhoneNewAgent';
import { BottomSheet, MoreButton, SheetMenu, type SheetItem } from './PhoneSheet';
import { movedAmongOpen, openTodos } from './todoList';

export function useTodos(project: string, enabled = true) {
  return useQuery({ queryKey: ['todos', project], queryFn: () => api.todos(project), enabled });
}

type Can = { todos: boolean; create: boolean };
// What a to-do's row opens, one at a time.
type Opened = { todo: T.Todo; what: 'actions' | 'edit' | 'start' | 'delete' };

export function PhoneTodos({ project, can, onOpen }: { project: string; can: Can; onOpen: Nav['open'] }) {
  const t = useT();
  const queryClient = useQueryClient();
  const key = ['todos', project];
  const todos = useTodos(project);
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const [opened, setOpened] = useState<Opened | null>(null);
  const [doneOpen, setDoneOpen] = useState(false);
  // change shows what a write will do at once, then what the daemon has.
  const change = useMutation({
    mutationFn: ({ write }: { write: () => Promise<unknown>; next?: T.Todo[] }) => write(),
    onMutate: async ({ next }) => {
      if (!next) return;
      await queryClient.cancelQueries({ queryKey: key });
      queryClient.setQueryData(key, next);
    },
    onError: (err) => toast.error(errorMessage(err)),
    onSettled: () => queryClient.invalidateQueries({ queryKey: key }),
  });
  if (!todos.data) return <Missing loading={todos.isPending} message={todos.error ? errorMessage(todos.error) : ''} />;
  const list = todos.data;
  const open = openTodos(list);
  const done = list.filter((x) => x.done);
  const check = (x: T.Todo) => change.mutate({ write: () => api.updateTodo(project, x.id, { done: !x.done }), next: list.map((y) => (y === x ? { ...x, done: !x.done } : y)) });
  const move = (next: T.Todo[]) => change.mutate({ write: () => api.orderTodos(project, next.map((x) => x.id)), next });
  // The agent a to-do was handed to, while there is one.
  const agentOf = (x: T.Todo) => (x.agent ? agents.data?.find((a) => a.ref === `${project}/${x.agent}`) : undefined);
  const show = (todo: T.Todo, what: Opened['what']) => setOpened({ todo, what });
  const shut = (isOpen: boolean) => !isOpen && setOpened(null);
  const items = (x: T.Todo): SheetItem[] => {
    const up = movedAmongOpen(list, x.id, -1);
    const down = movedAmongOpen(list, x.id, 1);
    return [
      { id: 'edit', icon: Pencil, label: t('web.phone.todo.edit'), onSelect: () => show(x, 'edit') },
      ...(up ? [{ id: 'up', icon: ArrowUp, label: t('mobile.todos.moveUp'), onSelect: () => move(up) }] : []),
      ...(down ? [{ id: 'down', icon: ArrowDown, label: t('mobile.todos.moveDown'), onSelect: () => move(down) }] : []),
      { id: 'delete', icon: Trash2, label: t('common.delete'), onSelect: () => show(x, 'delete') },
    ];
  };
  const row = (x: T.Todo) => (
    <TodoRow
      key={x.id}
      todo={x}
      agent={agentOf(x)}
      can={can}
      onCheck={() => check(x)}
      onStart={() => show(x, 'start')}
      onActions={() => show(x, 'actions')}
      onAgent={() => onOpen({ kind: 'agent', ref: `${project}/${x.agent}` })}
    />
  );
  const at = (what: Opened['what']) => opened?.what === what;
  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-3 pb-6 pt-2" data-phone-todos={project}>
      {can.todos ? <AddTodo project={project} /> : <ScopeNote data-phone-todos-off>{t('web.phone.changesOff')}</ScopeNote>}
      {!can.create && <ScopeNote data-phone-create-off>{t('web.phone.createOff')}</ScopeNote>}
      {open.length === 0 && <p className="px-3 py-10 text-center text-sm text-subtle">{t(done.length ? 'web.phone.todo.allDone' : 'mobile.todos.empty')}</p>}
      <ul className="grid min-w-0 grid-cols-[minmax(0,1fr)] pt-1">{open.map(row)}</ul>
      {done.length > 0 && (
        <>
          <Fold name={t('mobile.todos.done', { count: done.length })} folded={!doneOpen} summary="" onToggle={() => setDoneOpen(!doneOpen)} data-phone-fold="todos-done" />
          {doneOpen && <ul className="grid min-w-0 grid-cols-[minmax(0,1fr)]">{done.map(row)}</ul>}
        </>
      )}
      <SheetMenu open={at('actions')} onOpenChange={shut} title={opened?.todo.text ?? ''} items={opened ? items(opened.todo) : []} data-phone-todo-sheet />
      <BottomSheet open={at('edit')} onOpenChange={shut} title={t('web.phone.todo.edit')}>
        {opened && <EditTodo todo={opened.todo} onDone={() => setOpened(null)} />}
      </BottomSheet>
      <NewAgentSheet project={project} todo={opened?.todo} open={at('start')} onOpenChange={shut} onOpen={onOpen} />
      <ConfirmDialog
        open={at('delete')}
        onOpenChange={shut}
        title={t('mobile.todos.deleteAsk')}
        description={opened?.todo.text}
        confirmLabel={t('common.delete')}
        destructive
        onConfirm={async () => {
          await api.removeTodo(project, opened!.todo.id);
          await queryClient.invalidateQueries({ queryKey: key });
        }}
      />
    </div>
  );
}

function TodoRow({ todo, agent, can, onCheck, onStart, onActions, onAgent }: { todo: T.Todo; agent?: T.Agent; can: Can; onCheck: () => void; onStart: () => void; onActions: () => void; onAgent: () => void }) {
  const t = useT();
  // How the job making its agent goes, as the event stream says (jobs.ts).
  const job = useQuery<T.Job>({ queryKey: ['job', todo.job], queryFn: () => Promise.reject(new Error()), enabled: false }).data;
  const making = !!todo.job && !todo.agent && job?.status === T.JobRunning;
  const box = cn('flex size-5 items-center justify-center rounded-md border', todo.done ? 'border-brand-400 bg-brand-500 text-on-brand' : 'border-line-vivid');
  const mark = <span className={box}>{todo.done && <Check className="size-3.5" />}</span>;
  return (
    <li className="flex min-w-0 items-start border-b border-line-faint py-1" data-phone-todo={todo.id} data-phone-todo-done={todo.done || undefined}>
      {can.todos ? (
        <button type="button" role="checkbox" aria-checked={todo.done} aria-label={`${t(todo.done ? 'mobile.todos.uncheck' : 'mobile.todos.check')}: ${todo.text}`} onClick={onCheck} className="flex size-11 shrink-0 items-center justify-center rounded-full active:bg-surface-raised" data-phone-todo-check>
          {mark}
        </button>
      ) : (
        <span role="img" aria-label={t(todo.done ? 'mobile.todos.check' : 'mobile.todos.uncheck')} className="flex size-11 shrink-0 items-center justify-center opacity-60">
          {mark}
        </span>
      )}
      <div className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)] py-2.5">
        <p className={cn('line-clamp-4 whitespace-pre-wrap break-words text-body [overflow-wrap:anywhere]', todo.done ? 'text-subtle line-through' : 'text-primary')}>{todo.text}</p>
        {todo.createdBy === 'lead' && <p className="text-caption text-faint">{t('mobile.todos.byLead')}</p>}
        {todo.spare && !todo.done && <p className="text-caption text-brand-300" data-phone-todo-spare>{t('quota.badge')}</p>}
        {todo.spareAt && <p className="text-caption text-faint">{t('quota.startedAt', { when: formatDateTime(todo.spareAt) })}</p>}
        {making && (
          <p className="flex items-center gap-1.5 pt-0.5 text-caption text-subtle" data-phone-todo-making>
            <LoaderCircle className="size-3 animate-spin" /> {t('web.phone.todo.creating')}
          </p>
        )}
        {agent && (
          <button type="button" onClick={onAgent} className="flex min-h-11 min-w-0 items-center gap-1.5 text-left text-caption font-medium text-brand-300" data-phone-todo-agent={agent.name}>
            <Bot className="size-3.5 shrink-0" />
            <span className="truncate">{agent.title || agent.name}</span>
          </button>
        )}
      </div>
      {can.create && !todo.done && !agent && !making && (
        <button type="button" aria-label={`${t('web.phone.todo.start')}: ${todo.text}`} aria-haspopup="dialog" onClick={onStart} className="flex min-h-11 shrink-0 items-center gap-1 rounded-full px-2.5 text-caption font-medium text-brand-300 active:bg-surface-raised" data-phone-todo-start>
          <Play className="size-3.5" />
          {t('common.start')}
        </button>
      )}
      {can.todos && <MoreButton label={t('web.phone.todo.actions', { text: todo.text })} onClick={onActions} data-phone-todo-actions={todo.id} />}
    </li>
  );
}

function AddTodo({ project }: { project: string }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [text, setText] = useState('');
  const add = useMutation({
    mutationFn: (value: string) => api.addTodo(project, value),
    onSuccess: (_, value) => {
      // What was typed meanwhile stays.
      setText((now) => (now.trim() === value ? '' : now));
      return queryClient.invalidateQueries({ queryKey: ['todos', project] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <form
      className="flex min-w-0 gap-2 pb-1"
      onSubmit={(e) => {
        e.preventDefault();
        if (text.trim() && !add.isPending) add.mutate(text.trim());
      }}
    >
      <input
        value={text}
        maxLength={4000}
        enterKeyHint="done"
        aria-label={t('mobile.todos.placeholder')}
        placeholder={t('mobile.todos.placeholder')}
        onChange={(e) => setText(e.target.value)}
        className="h-11 min-w-0 flex-1 rounded-2xl border border-line bg-surface-faint px-3 text-primary placeholder:text-subtle focus:border-focus focus:outline-none"
        data-phone-field
        data-phone-todo-new
      />
      <button type="submit" aria-label={t('common.add')} disabled={!text.trim() || add.isPending} className="flex size-11 shrink-0 items-center justify-center rounded-full bg-brand-500 text-on-brand active:bg-brand-600 disabled:opacity-50" data-phone-todo-add>
        {add.isPending ? <LoaderCircle className="size-4 animate-spin" /> : <Plus className="size-5" />}
      </button>
    </form>
  );
}

function EditTodo({ todo, onDone }: { todo: T.Todo; onDone: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [text, setText] = useState(todo.text);
  const save = useMutation({
    mutationFn: () => api.updateTodo(todo.project, todo.id, { text: text.trim() }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['todos', todo.project] });
      onDone();
    },
  });
  return (
    <SheetForm action={t('common.save')} disabled={!text.trim()} pending={save.isPending} error={save.error} onSubmit={() => save.mutate()} onCancel={onDone}>
      <AreaField label={t('web.phone.todo.text')} value={text} maxLength={4000} onChange={(e) => setText(e.target.value)} data-phone-todo-text />
    </SheetForm>
  );
}
