// Creating an agent from the phone, from a project's agents or from a todo:
// its task, a title and its model, and nothing else, which is all the daemon
// takes from a phone (lanBodies in internal/daemon/lan.go). After the web
// phone app's PhoneNewAgent.tsx. An opened sheet makes one agent at most
// (startRules.ts); it stays open to say how the agent is coming along.
import { useQuery, useQueryClient } from '@tanstack/react-query';
import * as Clipboard from 'expo-clipboard';
import { useRouter } from 'expo-router';
import { useState } from 'react';
import { ActivityIndicator, Alert, StyleSheet, Text, View } from 'react-native';
import * as T from '../../shared/api.ts';
import { agentModels } from '../../shared/agentModels.ts';
import { watchJob } from '../../shared/jobs.ts';
import { api } from '../../connection/api.ts';
import { chatPath } from '../../lib/chatPath.ts';
import { useT } from '../../lib/i18n.tsx';
import { FormSheet, SelectField, SheetBody, TextField } from '../../ui/FormSheet.tsx';
import { CircleCheck } from '../../ui/lucide.tsx';
import { Button, Note } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { choiceName } from '../threads/setup.ts';
import { useTextHold } from '../updates/hold.ts';
import { agentSays, newDraft, startOnce, useShown, type StartError } from './start.ts';
import { useMaking } from './useMaking.ts';

export function NewAgentSheet({ project, todo, onClose }: { project: string | undefined; todo?: T.Todo; onClose: () => void }) {
  return (
    <FormSheet open={project !== undefined} onClose={onClose}>
      {project !== undefined && <NewAgent project={project} todo={todo} onClose={onClose} />}
    </FormSheet>
  );
}

function NewAgent({ project, todo, onClose }: { project: string; todo?: T.Todo; onClose: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState(newDraft);
  const [task, setTask] = useState(todo?.text ?? '');
  const [title, setTitle] = useState('');
  const [model, setModel] = useState('');
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<StartError>();
  const [job, setJob] = useState<T.Job>();
  const shown = useShown();
  const words = task.trim();
  useTextHold(job || words === (todo?.text ?? '') ? null : words);

  const create = async () => {
    const chosen = model ? { model } : {};
    setSending(true);
    setError(undefined);
    try {
      const made = await startOnce(draft, todo ? `todo ${project} ${todo.id}` : `agent ${project} ${words}`, agentSays(!!todo), () =>
        todo
          ? api.startTodo(project, todo.id, { ...(words !== todo.text ? { task: words } : {}), ...chosen }).then((s) => s.job)
          : api.createAgent({ project, task: words, ...(title.trim() ? { title: title.trim() } : {}), ...chosen }),
      );
      if (!made) return;
      if (made.machine) {
        // Another computer's job, which can't be followed here.
        setSending(false);
        Alert.alert(t('web.phone.newAgent.elsewhere'), t('project.newAgent.onComputerDetail'));
        void queryClient.invalidateQueries({ queryKey: ['agents'] });
        onClose();
        return;
      }
      setJob(made);
      setSending(false);
      watchJob(queryClient, made, (ended) => {
        void queryClient.invalidateQueries({ queryKey: ['agents'] });
        // Said in the sheet while it is open; closed, only a failure is.
        if (!shown.current && ended.status !== T.JobSucceeded) Alert.alert(t('web.phone.newAgent.failed'), ended.error);
      });
    } catch (err) {
      // Closed meanwhile: said all the same, or it would pass for made.
      if (!shown.current) Alert.alert(t('web.phone.newAgent'), (err as Error).message);
      setError(err as StartError);
      setSending(false);
    }
    void queryClient.invalidateQueries({ queryKey: ['todos', project] });
    void queryClient.invalidateQueries({ queryKey: ['agents'] });
  };

  if (job) {
    return (
      <Making
        project={project}
        job={job}
        onClose={onClose}
        // It ended without an agent: what was written can go again.
        onAgain={() => {
          setDraft(newDraft());
          setJob(undefined);
        }}
      />
    );
  }
  // It may have arrived: this sheet never sends it again, and what was
  // written can be kept.
  const unsure = error?.why === 'unsure';
  return (
    <SheetBody
      title={t(todo ? 'web.phone.todo.startTitle' : 'web.phone.newAgent')}
      footer={
        <>
          <Button kind="secondary" label={t(unsure ? 'common.close' : 'common.cancel')} style={styles.button} onPress={onClose} />
          {unsure ? <Button kind="secondary" label={t('mobile.start.copyTask')} style={styles.button} onPress={() => void Clipboard.setStringAsync(words)} /> : <Button label={t('web.phone.newAgent.create')} style={styles.button} busy={sending} disabled={!words} onPress={() => void create()} />}
        </>
      }
    >
      <TextField
        label={t('web.phone.newAgent.task')}
        hint={todo && t('web.phone.todo.startHint')}
        placeholder={t('web.phone.newAgent.taskPlaceholder')}
        value={task}
        onChangeText={setTask}
        editable={!sending && !unsure}
        maxLength={todo ? 4000 : undefined}
        multiline
        autoFocus={!todo}
        testID="new-agent-task"
      />
      {!todo && <TextField label={t('web.phone.newAgent.title')} placeholder={t('web.phone.newAgent.titlePlaceholder')} value={title} onChangeText={setTitle} editable={!sending && !unsure} testID="new-agent-title" />}
      <ModelField project={project} value={model} onChange={setModel} />
      {error && <Note tone={unsure ? 'warning' : 'error'}>{error.message}</Note>}
    </SheetBody>
  );
}

// Making is the agent on its way, as the event stream tells of its job.
function Making({ project, job, onClose, onAgain }: { project: string; job: T.Job; onClose: () => void; onAgain: () => void }) {
  const t = useT();
  const router = useRouter();
  const now = useMaking(job.id) ?? { way: 'making' };
  const name = now.way === 'made' ? now.name : undefined;
  return (
    <SheetBody
      title={t('web.phone.newAgent')}
      footer={
        <>
          <Button kind="secondary" label={t('common.close')} style={styles.button} onPress={onClose} />
          {now.way === 'failed' && <Button label={t('crash.retry')} style={styles.button} onPress={onAgain} />}
          {name && (
            <Button
              label={t('web.phone.newAgent.open')}
              style={styles.button}
              onPress={() => {
                onClose();
                router.push(chatPath(`${project}/${name}`));
              }}
            />
          )}
        </>
      }
    >
      {now.way === 'failed' ? (
        <Note tone="error">{[t('web.phone.newAgent.failed'), now.error].filter(Boolean).join(': ')}</Note>
      ) : now.way === 'lost' ? (
        <Note tone="warning">{t('mobile.start.lost')}</Note>
      ) : (
        <View style={styles.making} accessibilityLiveRegion="polite">
          {name ? <CircleCheck size={20} color={colors.emerald} /> : <ActivityIndicator color={colors.muted} />}
          <View style={styles.makingText}>
            <Text style={styles.makingLine}>{name ? t(now.way === 'made' && now.waiting ? 'mobile.start.queued' : 'web.phone.newAgent.created', { name }) : t('web.phone.newAgent.creating')}</Text>
            {!name && <Text style={styles.makingHint}>{t('mobile.start.creatingHint')}</Text>}
          </View>
        </View>
      )}
    </SheetBody>
  );
}

// ModelField is the models of the project's AI tool, on its default until one
// is chosen.
export function ModelField({ project, value, onChange }: { project: string; value: string; onChange: (model: string) => void }) {
  const t = useT();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const models = agentModels(projects.data?.find((p) => p.name === project), settings.data, value);
  return <SelectField label={t('web.phone.newAgent.model')} value={value} onChange={onChange} options={[{ value: '', label: t('web.phone.newAgent.modelDefault') }, ...models.map((c) => ({ value: c.value, label: choiceName(c) }))]} testID="model" />;
}

const styles = StyleSheet.create({
  button: { flex: 1 },
  making: { flexDirection: 'row', gap: 12, alignItems: 'flex-start', paddingVertical: 6 },
  makingText: { flex: 1, gap: 4 },
  makingLine: { color: colors.primary, fontSize: 15, lineHeight: 20 },
  makingHint: { color: colors.subtle, fontSize: 13, lineHeight: 18 },
});
