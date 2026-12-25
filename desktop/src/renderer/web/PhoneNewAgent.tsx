// Creating an agent from the phone, from the Agents tab or from a to-do: its
// task, a title and its model, and nothing else, which is all the daemon
// takes from a phone (lanBodies in internal/daemon/lan.go), with the "agents"
// scope.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Plus } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { choiceName } from '../lib/modelChoices';
import { agentModels } from '../../shared/agentModels';
import { madeAgent, watchJob } from '../../shared/jobs';
import type { Nav } from './nav';
import { AreaField, ScopeNote, SelectField, SheetForm, TextField } from './PhoneFields';
import { BottomSheet, SheetButton } from './PhoneSheet';

// NewAgentBar is "+ Agent" over the Agents tab's list, or where to allow it.
export function NewAgentBar({ project, can, onOpen }: { project: string; can: boolean; onOpen: Nav['open'] }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  return (
    <div className="flex shrink-0 px-3 pt-2" data-phone-new-agent-bar>
      {can ? (
        <SheetButton icon={<Plus className="size-4" />} onClick={() => setOpen(true)} data-phone-new-agent>
          {t('web.phone.newAgent')}
        </SheetButton>
      ) : (
        <ScopeNote data-phone-create-off>{t('web.phone.createOff')}</ScopeNote>
      )}
      <NewAgentSheet project={project} open={open} onOpenChange={setOpen} onOpen={onOpen} />
    </div>
  );
}

// NewAgentSheet makes an agent, or hands todo to one.
export function NewAgentSheet({ project, todo, open, onOpenChange, onOpen }: { project: string; todo?: T.Todo; open: boolean; onOpenChange: (open: boolean) => void; onOpen: Nav['open'] }) {
  const t = useT();
  return (
    <BottomSheet open={open} onOpenChange={onOpenChange} title={t(todo ? 'web.phone.todo.startTitle' : 'web.phone.newAgent')} data-phone-new-agent-sheet>
      <NewAgentForm project={project} todo={todo} onDone={() => onOpenChange(false)} onOpen={onOpen} />
    </BottomSheet>
  );
}

function NewAgentForm({ project, todo, onDone, onOpen }: { project: string; todo?: T.Todo; onDone: () => void; onOpen: Nav['open'] }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [task, setTask] = useState(todo?.text ?? '');
  const [title, setTitle] = useState('');
  const [model, setModel] = useState('');
  const create = useMutation({
    mutationFn: async () => {
      const chosen = model ? { model } : {};
      if (!todo) return api.createAgentFromPhone({ project, task: task.trim(), ...(title.trim() ? { title: title.trim() } : {}), ...chosen });
      return (await api.startTodo(project, todo.id, { ...(task.trim() !== todo.text ? { task: task.trim() } : {}), ...chosen })).job;
    },
    onSuccess: (job) => {
      onDone();
      void queryClient.invalidateQueries({ queryKey: ['todos', project] });
      if (job.machine) {
        // Another computer's job, which can't be followed here.
        toast.success(t('web.phone.newAgent.elsewhere'), { description: t('project.newAgent.onComputerDetail') });
        return;
      }
      toast(t('web.phone.newAgent.creating'));
      watchJob(queryClient, job, (ended) => {
        const name = madeAgent(ended);
        if (name) toast.success(t('web.phone.newAgent.created', { name }), { action: { label: t('web.phone.newAgent.open'), onClick: () => onOpen({ kind: 'agent', ref: `${project}/${name}` }) } });
        else if (ended.error) toast.error(t('web.phone.newAgent.failed'), { description: ended.error });
      });
    },
  });
  return (
    <SheetForm action={t('web.phone.newAgent.create')} disabled={!task.trim()} pending={create.isPending} error={create.error} onSubmit={() => create.mutate()} onCancel={onDone}>
      <AreaField
        label={t('web.phone.newAgent.task')}
        hint={todo && t('web.phone.todo.startHint')}
        placeholder={t('web.phone.newAgent.taskPlaceholder')}
        rows={5}
        value={task}
        maxLength={todo ? 4000 : undefined}
        onChange={(e) => setTask(e.target.value)}
        data-phone-agent-task
      />
      {!todo && <TextField label={t('web.phone.newAgent.title')} placeholder={t('web.phone.newAgent.titlePlaceholder')} value={title} onChange={(e) => setTitle(e.target.value)} data-phone-agent-title />}
      <ModelField project={project} value={model} onChange={setModel} />
    </SheetForm>
  );
}

// ModelField is the models of the project's AI tool, on its default until one
// is chosen.
export function ModelField({ project, value, onChange }: { project: string; value: string; onChange: (model: string) => void }) {
  const t = useT();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const models = agentModels(projects.data?.find((p) => p.name === project), settings.data, value);
  return (
    <SelectField label={t('web.phone.newAgent.model')} value={value} onChange={(e) => onChange(e.target.value)} data-phone-agent-model>
      <option value="">{t('web.phone.newAgent.modelDefault')}</option>
      {models.map((c) => (
        <option key={c.value} value={c.value}>
          {choiceName(c)}
        </option>
      ))}
    </SelectField>
  );
}
