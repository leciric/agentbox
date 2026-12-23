// A project's todo list on the phone: the one the user and the project's chat
// keep (internal/daemon/todos.go, the lead's todos tool), in its order. Any
// paired phone reads it; one with the "todos" scope adds, checks off,
// reorders and deletes (lanWrites in internal/daemon/lan.go). Reorder mode
// moves a todo a place at a time, and deletes, so a stray tap in the list
// does neither. One with the "agents" scope hands a todo to a new agent
// (start/NewAgentSheet.tsx).
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useLocalSearchParams, useRouter } from 'expo-router';
import { ArrowDown, ArrowUp, Check, Circle, CircleCheck, Play, Plus, Trash2 } from '../../ui/lucide.tsx';
import { useState, type ReactNode } from 'react';
import { ActivityIndicator, Alert, Pressable, RefreshControl, ScrollView, StyleSheet, Text, TextInput, View } from 'react-native';
import * as T from '../../shared/api.ts';
import { api } from '../../connection/api.ts';
import { can, useSession } from '../../connection/session.ts';
import { chatPath } from '../../lib/chatPath.ts';
import { useT } from '../../lib/i18n.tsx';
import { ProjectIcon } from '../../ui/icons.tsx';
import { confirmThen } from '../../ui/confirm.ts';
import { Note, ScreenHeader } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { NewAgentSheet } from '../start/NewAgentSheet.tsx';
import { useMayStart } from '../start/start.ts';
import { useTextHold } from '../updates/hold.ts';
import { inOrder, moved, withAdded, withDone, without } from './todoList.ts';

export function TodosScreen() {
  const t = useT();
  const { project } = useLocalSearchParams<{ project: string }>();
  const queryClient = useQueryClient();
  const session = useSession();
  const mayEdit = can(session, 'todos');
  const mayStart = useMayStart();
  const router = useRouter();
  const [starting, setStarting] = useState<T.Todo>();
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  // The agent a todo was handed to, while there is one.
  const agentOf = (todo: T.Todo) => (todo.agent ? agents.data?.find((a) => a.ref === `${project}/${todo.agent}`) : undefined);
  const key = ['todos', project];
  const todos = useQuery({ queryKey: key, queryFn: () => api.todos(project) });
  const p = useQuery({ queryKey: ['projects'], queryFn: api.projects }).data?.find((x) => x.name === project);
  const [refreshing, setRefreshing] = useState(false);
  const [text, setText] = useState('');
  useTextHold(text);
  const [reordering, setReordering] = useState(false);
  const list = todos.data ?? [];
  const done = list.filter((x) => x.done).length;

  // Every change shows at once; the daemon's answer, or a read of the list
  // when it refused (a reorder from a list that changed since, say), puts
  // it right.
  const optimistic = (change: (list: T.Todo[]) => T.Todo[]) => {
    void queryClient.cancelQueries({ queryKey: key });
    queryClient.setQueryData<T.Todo[]>(key, (held) => change(held ?? []));
  };
  const failed = (err: Error) => Alert.alert(err.message);
  const settled = () => {
    void queryClient.invalidateQueries({ queryKey: key });
    void queryClient.invalidateQueries({ queryKey: ['todoCounts'] });
  };
  const add = useMutation({
    mutationFn: (text: string) => api.addTodo(project, text),
    onSuccess: (todo) => {
      setText('');
      queryClient.setQueryData<T.Todo[]>(key, (held) => withAdded(held ?? [], todo));
    },
    onError: failed,
    onSettled: settled,
  });
  const check = useMutation({
    mutationFn: ({ id, done }: { id: string; done: boolean }) => api.updateTodo(project, id, { done }),
    onMutate: ({ id, done }) => optimistic((l) => withDone(l, id, done)),
    onError: failed,
    onSettled: settled,
  });
  const order = useMutation({
    mutationFn: (ids: string[]) => api.reorderTodos(project, ids),
    onMutate: (ids) => optimistic((l) => inOrder(l, ids)),
    onSuccess: (list) => queryClient.setQueryData(key, list),
    onError: failed,
    onSettled: settled,
  });
  const remove = useMutation({
    mutationFn: (id: string) => api.removeTodo(project, id),
    onMutate: (id) => optimistic((l) => without(l, id)),
    onError: failed,
    onSettled: settled,
  });
  const submit = () => {
    const trimmed = text.trim();
    if (trimmed && !add.isPending) add.mutate(trimmed);
  };
  const move = (id: string, by: number) => {
    const ids = moved(list, id, by);
    if (ids) order.mutate(ids);
  };
  const askRemove = (todo: T.Todo) => confirmThen(t('mobile.todos.deleteAsk'), todo.text, t('common.delete'), t('common.cancel'), () => remove.mutate(todo.id), true);

  return (
    <View style={styles.root}>
      <ScreenHeader
        title={t('mobile.todos.title')}
        subtitle={p?.displayName || project}
        icon={p && <ProjectIcon project={p} size={28} />}
        right={
          mayEdit && list.length > 0 ? (
            <Pressable accessibilityRole="button" onPress={() => setReordering(!reordering)} hitSlop={8} style={[styles.modeChip, reordering && { backgroundColor: colors.brand500 }]} testID="todos-reorder">
              <Text style={styles.modeText}>{reordering ? t('common.done') : t('mobile.todos.reorder')}</Text>
            </Pressable>
          ) : undefined
        }
      />
      <ScrollView
        contentContainerStyle={styles.content}
        keyboardShouldPersistTaps="handled"
        refreshControl={
          <RefreshControl
            refreshing={refreshing}
            tintColor={colors.muted}
            onRefresh={() => {
              setRefreshing(true);
              void queryClient.invalidateQueries({ queryKey: key }).finally(() => setRefreshing(false));
            }}
          />
        }
      >
        {!mayEdit && <Note>{t('mobile.todos.noScope')}</Note>}
        {!mayStart && <Note>{t('mobile.start.agentsOff')}</Note>}
        {mayEdit && !reordering && (
          <View style={styles.addRow}>
            <TextInput
              value={text}
              onChangeText={setText}
              placeholder={t('mobile.todos.placeholder')}
              placeholderTextColor={colors.subtle}
              style={styles.input}
              returnKeyType="done"
              submitBehavior="submit"
              onSubmitEditing={submit}
              maxLength={4000}
              testID="todos-input"
            />
            <Pressable accessibilityRole="button" accessibilityLabel={t('common.add')} onPress={submit} disabled={!text.trim() || add.isPending} style={[styles.addButton, (!text.trim() || add.isPending) && { opacity: 0.5 }]} testID="todos-add">
              {add.isPending ? <ActivityIndicator size="small" color={colors.title} /> : <Plus size={20} color={colors.title} strokeWidth={2.4} />}
            </Pressable>
          </View>
        )}
        {todos.isPending && <ActivityIndicator color={colors.muted} />}
        {todos.error && !todos.data && <Note tone="error">{todos.error.message}</Note>}
        {todos.data && list.length === 0 && <Text style={styles.empty}>{t('mobile.todos.empty')}</Text>}
        {list.length > 0 && (
          <View style={styles.list}>
            {list.map((todo, i) => (
              <TodoRow
                key={todo.id}
                todo={todo}
                mayEdit={mayEdit}
                // One handed over already waits for the agents to be read, which say whether that one is still there.
                mayStart={mayStart && (!todo.agent || !!agents.data)}
                agent={agentOf(todo)}
                onStart={() => setStarting(todo)}
                onAgent={() => router.push(chatPath(`${project}/${todo.agent}`))}
                reordering={reordering}
                first={i === 0}
                last={i === list.length - 1}
                onCheck={() => check.mutate({ id: todo.id, done: !todo.done })}
                onMove={(by) => move(todo.id, by)}
                onRemove={() => askRemove(todo)}
              />
            ))}
          </View>
        )}
        {done > 0 && <Text style={styles.count}>{t('mobile.todos.done', { count: done })}</Text>}
      </ScrollView>
      <NewAgentSheet project={starting && project} todo={starting} onClose={() => setStarting(undefined)} />
    </View>
  );
}

function TodoRow({
  todo,
  agent,
  mayEdit,
  mayStart,
  reordering,
  first,
  last,
  onCheck,
  onMove,
  onRemove,
  onStart,
  onAgent,
}: {
  todo: T.Todo;
  agent?: T.Agent;
  mayEdit: boolean;
  mayStart: boolean;
  reordering: boolean;
  first: boolean;
  last: boolean;
  onCheck: () => void;
  onMove: (by: number) => void;
  onRemove: () => void;
  onStart: () => void;
  onAgent: () => void;
}) {
  const t = useT();
  // How the job making its agent goes, as the event stream says (shared/jobs.ts).
  const job = useQuery<T.Job>({ queryKey: ['job', todo.job], queryFn: () => Promise.reject(new Error()), enabled: false }).data;
  const making = !!todo.job && !todo.agent && job?.status === T.JobRunning;
  const meta = [todo.createdBy === 'lead' ? t('mobile.todos.byLead') : '', making ? t('web.phone.todo.creating') : '', todo.agent && !agent ? t('mobile.todos.givenTo', { agent: todo.agent }) : ''].filter(Boolean).join(' · ');
  const Box = todo.done ? CircleCheck : Circle;
  return (
    <View style={styles.row} testID={`todo-${todo.id}`}>
      {!reordering && (
        <Pressable
          accessibilityRole="checkbox"
          accessibilityState={{ checked: todo.done, disabled: !mayEdit }}
          accessibilityLabel={todo.done ? t('mobile.todos.uncheck') : t('mobile.todos.check')}
          disabled={!mayEdit}
          onPress={onCheck}
          hitSlop={10}
          style={styles.box}
        >
          <Box size={22} color={todo.done ? colors.emerald : colors.muted} strokeWidth={2} />
        </Pressable>
      )}
      <View style={styles.rowText}>
        <Text style={[styles.text, todo.done && styles.textDone]}>{todo.text}</Text>
        {meta ? <Text style={styles.meta}>{meta}</Text> : null}
        {agent && (
          <Pressable accessibilityRole="link" onPress={onAgent} hitSlop={8}>
            <Text style={styles.agent} numberOfLines={1}>
              {t('mobile.todos.givenTo', { agent: agent.title || agent.name })}
            </Text>
          </Pressable>
        )}
      </View>
      {mayStart && !reordering && !todo.done && !agent && !making && (
        <Pressable accessibilityRole="button" accessibilityLabel={`${t('web.phone.todo.start')}: ${todo.text}`} onPress={onStart} hitSlop={6} style={({ pressed }) => [styles.start, pressed && { opacity: 0.7 }]} testID={`todo-start-${todo.id}`}>
          <Play size={14} color={colors.brand300} />
          <Text style={styles.startText}>{t('common.start')}</Text>
        </Pressable>
      )}
      {reordering && (
        <View style={styles.tools}>
          <Tool label={t('mobile.todos.moveUp')} disabled={first} onPress={() => onMove(-1)} icon={<ArrowUp size={18} color={first ? colors.faint : colors.secondary} />} />
          <Tool label={t('mobile.todos.moveDown')} disabled={last} onPress={() => onMove(1)} icon={<ArrowDown size={18} color={last ? colors.faint : colors.secondary} />} />
          <Tool label={t('common.delete')} onPress={onRemove} icon={<Trash2 size={18} color={colors.rose} />} />
        </View>
      )}
      {!reordering && todo.done && !mayEdit ? <Check size={14} color={colors.faint} /> : null}
    </View>
  );
}

function Tool({ label, icon, disabled, onPress }: { label: string; icon: ReactNode; disabled?: boolean; onPress: () => void }) {
  return (
    <Pressable accessibilityRole="button" accessibilityLabel={label} disabled={disabled} onPress={onPress} hitSlop={4} style={({ pressed }) => [styles.tool, pressed && { backgroundColor: colors.raised }]}>
      {icon}
    </Pressable>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: colors.bg },
  content: { padding: 12, gap: 12, paddingBottom: 40 },
  modeChip: { borderRadius: 999, paddingHorizontal: 12, paddingVertical: 6, marginRight: 6, backgroundColor: colors.raised },
  modeText: { color: colors.title, fontSize: 13, fontWeight: '600' },
  addRow: { flexDirection: 'row', gap: 8, alignItems: 'center' },
  input: { flex: 1, minWidth: 0, minHeight: 44, borderRadius: 12, paddingHorizontal: 12, backgroundColor: colors.raised, color: colors.primary, fontSize: 15 },
  addButton: { width: 44, height: 44, borderRadius: 12, alignItems: 'center', justifyContent: 'center', backgroundColor: colors.brand500 },
  empty: { color: colors.subtle, fontSize: 14, textAlign: 'center', padding: 24 },
  list: { borderRadius: 16, backgroundColor: colors.surface, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.line, overflow: 'hidden' },
  row: { flexDirection: 'row', alignItems: 'center', gap: 12, minHeight: 52, paddingHorizontal: 12, paddingVertical: 10, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: colors.line },
  box: { width: 26, alignItems: 'center' },
  rowText: { flex: 1, minWidth: 0, gap: 2 },
  text: { color: colors.primary, fontSize: 15, lineHeight: 20 },
  textDone: { color: colors.subtle, textDecorationLine: 'line-through' },
  meta: { color: colors.subtle, fontSize: 12 },
  agent: { color: colors.brand300, fontSize: 12, fontWeight: '500' },
  start: { flexDirection: 'row', alignItems: 'center', gap: 5, minHeight: 36, paddingHorizontal: 12, borderRadius: 18, backgroundColor: colors.brandSoft },
  startText: { color: colors.brand300, fontSize: 13, fontWeight: '600' },
  tools: { flexDirection: 'row', gap: 2 },
  tool: { width: 36, height: 36, borderRadius: 10, alignItems: 'center', justifyContent: 'center' },
  count: { color: colors.faint, fontSize: 12, paddingHorizontal: 4 },
});
