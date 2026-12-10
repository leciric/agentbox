// What a paired phone does to one agent, on its screen: pause, resume or start
// it, stop it, retire it, and set, change or clear its goal. A port of the web
// phone app's PhoneAgentActions.tsx. The daemon lets a phone with the "chat"
// scope do these and nothing beside them (lanWrites in internal/daemon/lan.go):
// retiring is stopping one named agent, never destroying it, and a goal's
// command checks are the computer's to add (lanRetireRefusal, lanGoalRefusal).
//
// One Modal holds every view (the menu, the goal form, each confirmation), as
// a Modal opened over a Modal is unreliable on iOS.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Ellipsis, Moon, Pause, Play, Square, Target, X, type LucideIcon } from 'lucide-react-native';
import { useState } from 'react';
import { ActivityIndicator, KeyboardAvoidingView, Modal, Pressable, ScrollView, StyleSheet, Switch, Text, TextInput, View } from 'react-native';
import type * as T from '../../shared/api.ts';
import { api } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import { Button, Note } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { lifecycleActions, type LifecycleAction } from './agentActions.ts';
import { budgetOK, draftOf, GoalMaxBudget, specOf, type GoalDraft } from './goal.ts';
import { canConfirmRetire, retireCheck } from './retireCheck.ts';

type View_ = 'menu' | 'goal' | 'stop' | 'clearGoal' | 'retire';

const liveGoal = (agent: T.Agent) => (agent.goal && agent.goal.status !== 'cleared' ? agent.goal : undefined);
const errorText = (err: unknown) => (err instanceof Error ? err.message : String(err));

const lifecycleIcon: Record<LifecycleAction, LucideIcon> = { pause: Pause, resume: Play, start: Play, stop: Square };
const lifecycleLabel = { pause: 'agent.action.pause', resume: 'agent.action.resume', start: 'common.start', stop: 'common.stop' } as const;
const lifecycleHint = { pause: 'web.phone.agent.pauseHint', resume: 'web.phone.agent.resumeHint', start: 'web.phone.agent.startHint', stop: 'web.phone.agent.stopHint' } as const;

// AgentActionsButton is the ⋯ in the agent screen's header, and the sheet it opens.
export function AgentActionsButton({ agent }: { agent: T.Agent }) {
  const t = useT();
  const [view, setView] = useState<View_ | null>(null);
  const name = agent.title || agent.name;
  return (
    <>
      <Pressable accessibilityRole="button" accessibilityLabel={t('web.phone.agent.actions', { name })} onPress={() => setView('menu')} style={styles.more} hitSlop={8}>
        <Ellipsis size={22} color={colors.secondary} />
      </Pressable>
      <Modal visible={view !== null} transparent animationType="fade" onRequestClose={() => setView(null)}>
        <KeyboardAvoidingView behavior="padding" style={styles.backdrop}>
          <Pressable style={styles.flex} onPress={() => setView(null)} accessibilityLabel={t('common.cancel')} />
          <View style={styles.sheet}>
            {view === 'menu' && <Menu agent={agent} name={name} go={setView} close={() => setView(null)} />}
            {view === 'goal' && <GoalForm agent={agent} name={name} back={() => setView('menu')} close={() => setView(null)} />}
            {view === 'stop' && <StopConfirm agent={agent} name={name} back={() => setView('menu')} close={() => setView(null)} />}
            {view === 'clearGoal' && <ClearGoalConfirm agent={agent} name={name} back={() => setView('menu')} close={() => setView(null)} />}
            {view === 'retire' && <RetireConfirm agent={agent} name={name} back={() => setView('menu')} close={() => setView(null)} />}
          </View>
        </KeyboardAvoidingView>
      </Modal>
    </>
  );
}

type Props = { agent: T.Agent; name: string; back: () => void; close: () => void };

// keepGoal puts the goal the daemon answered with on the agent in the list.
function useKeepGoal(agent: T.Agent) {
  const queryClient = useQueryClient();
  return (goal: T.AgentGoal) => {
    queryClient.setQueryData<T.Agent[]>(['agents'], (list) => list?.map((a) => (a.ref === agent.ref ? { ...a, goal } : a)));
    void queryClient.invalidateQueries({ queryKey: ['agents'] });
  };
}

function Menu({ agent, name, go, close }: { agent: T.Agent; name: string; go: (v: View_) => void; close: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const goal = liveGoal(agent);
  // An active goal the AI tool keeps itself is the tool's to clear (/goal
  // clear in its chat), as on the computer.
  const toolActive = goal?.source === 'tool' && goal.status === 'active';
  const [error, setError] = useState('');
  const action = useMutation({
    mutationFn: (a: LifecycleAction) => api.agentAction(agent.ref, a),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['agents'] });
      close();
    },
    onError: (err) => setError(`${t('web.phone.agent.failed', { name })}: ${errorText(err)}`),
  });
  const actions = lifecycleActions(agent.state);
  // Retiring is stopping it for good, so it is offered while there is a machine to stop.
  const canRetire = agent.state === 'running' || agent.state === 'paused';
  return (
    <>
      <Text style={styles.title} numberOfLines={1}>
        {name}
      </Text>
      <ScrollView contentContainerStyle={styles.body}>
        <Text style={styles.label}>{t('goal.edit.objective')}</Text>
        {goal ? (
          <View style={styles.goalBox}>
            <Text style={styles.goalText}>{goal.objective}</Text>
            <Text style={styles.hint}>{t(`goal.status.${goal.status as 'active' | 'met' | 'blocked'}`)}</Text>
            {goal.lastUnmet ? <Text style={styles.hint}>{t('goal.lastUnmet', { why: goal.lastUnmet })}</Text> : null}
          </View>
        ) : (
          <Text style={styles.hint}>{t('web.phone.agent.noGoal')}</Text>
        )}
        <Button kind="secondary" icon={Target} label={t(goal?.status === 'active' ? 'goal.edit.saveEdit' : goal ? 'goal.bar.new' : 'goal.edit.save')} onPress={() => go('goal')} />
        {goal && !toolActive && <Button kind="secondary" icon={X} label={t('goal.bar.clear')} onPress={() => go('clearGoal')} />}

        <Text style={styles.label}>{t('web.phone.agent.machine')}</Text>
        {actions.length === 0 && !canRetire && <Text style={styles.hint}>{t('web.phone.agent.noMachineActions', { state: agent.state })}</Text>}
        {actions.map((a) => (
          <View key={a} style={styles.row}>
            <Button
              kind={a === 'stop' ? 'danger' : 'secondary'}
              icon={lifecycleIcon[a]}
              label={t(lifecycleLabel[a])}
              busy={action.isPending && action.variables === a}
              disabled={action.isPending}
              // Stopping ends its turn, so it asks first; the rest are undone as easily.
              onPress={() => (a === 'stop' ? go('stop') : action.mutate(a))}
            />
            <Text style={styles.hint}>{t(lifecycleHint[a])}</Text>
          </View>
        ))}
        {canRetire && (
          <View style={styles.row}>
            <Button kind="danger" icon={Moon} label={t('web.phone.agent.retire')} onPress={() => go('retire')} />
            <Text style={styles.hint}>{t('web.phone.agent.retireHint')}</Text>
          </View>
        )}
        {error ? <Note tone="error">{error}</Note> : null}
      </ScrollView>
    </>
  );
}

function GoalForm({ agent, name, back, close }: Props) {
  const t = useT();
  const keep = useKeepGoal(agent);
  const [draft, setDraft] = useState<GoalDraft>(() => draftOf(liveGoal(agent)));
  const set = <K extends keyof GoalDraft>(key: K, v: GoalDraft[K]) => setDraft((d) => ({ ...d, [key]: v }));
  const spec = specOf(draft);
  const commands = draft.commands.split('\n').filter((c) => c.trim());
  const editing = liveGoal(agent)?.status === 'active' && liveGoal(agent)?.source === 'agentbox';
  const save = useMutation({
    mutationFn: (goal: T.GoalSpec) => api.setGoal(agent.ref, goal),
    onSuccess: (res) => {
      keep(res.goal);
      close();
    },
  });
  return (
    <>
      <Text style={styles.title} numberOfLines={1}>
        {t(editing ? 'goal.edit.titleEdit' : 'goal.edit.title', { name })}
      </Text>
      <ScrollView contentContainerStyle={styles.body} keyboardShouldPersistTaps="handled">
        <Text style={styles.label}>{t('goal.edit.objective')}</Text>
        <TextInput
          value={draft.objective}
          onChangeText={(v) => set('objective', v)}
          placeholder={t('goal.edit.objectivePlaceholder')}
          placeholderTextColor={colors.faint}
          style={styles.input}
          multiline
          autoFocus
          accessibilityLabel={t('goal.edit.objective')}
        />
        <Text style={styles.hint}>{t('goal.edit.objectiveHint')}</Text>
        <Text style={styles.label}>{t('goal.edit.checks')}</Text>
        {(['prOpen', 'ciGreen'] as const).map((key) => {
          const label = t(key === 'prOpen' ? 'goal.check.pr_open' : 'goal.check.ci_green');
          return (
            <View key={key} style={styles.switchRow}>
              <Text style={styles.goalText}>{label}</Text>
              <Switch value={draft[key]} onValueChange={(v) => set(key, v)} accessibilityLabel={label} trackColor={{ true: colors.brand500 }} />
            </View>
          );
        })}
        {/* Command checks the goal already has are kept and shown; adding one is the computer's. */}
        {commands.map((c) => (
          <Text key={c} style={styles.hint}>
            {t('goal.check.command', { command: c })}
          </Text>
        ))}
        <Text style={styles.hint}>{t(commands.length ? 'web.phone.agent.commandsKept' : 'web.phone.agent.commandsOnComputer')}</Text>
        <Text style={styles.label}>{t('goal.edit.budget')}</Text>
        <TextInput
          value={draft.budget}
          onChangeText={(v) => set('budget', v)}
          keyboardType="number-pad"
          placeholder="10"
          placeholderTextColor={colors.faint}
          style={[styles.input, styles.budget]}
          accessibilityLabel={t('goal.edit.budget')}
        />
        <Text style={styles.hint}>{t(budgetOK(draft) ? 'goal.edit.budgetHint' : 'goal.edit.budgetBad', { max: GoalMaxBudget })}</Text>
        {save.error ? <Note tone="error">{errorText(save.error)}</Note> : null}
        <Button label={t(editing ? 'goal.edit.saveEdit' : 'goal.edit.save')} busy={save.isPending} disabled={!spec || !budgetOK(draft)} onPress={() => spec && save.mutate(spec)} />
        <Button kind="secondary" label={t('common.cancel')} disabled={save.isPending} onPress={back} />
      </ScrollView>
    </>
  );
}

// Confirm is the body of every confirmation: a title, what it does, and its buttons.
function Confirm({ title, children, label, busy, disabled, onConfirm, back }: { title: string; children?: React.ReactNode; label: string; busy: boolean; disabled?: boolean; onConfirm: () => void; back: () => void }) {
  const t = useT();
  return (
    <>
      <Text style={styles.title}>{title}</Text>
      <View style={styles.body}>
        {children}
        <Button kind="danger" label={label} busy={busy} disabled={disabled} onPress={onConfirm} />
        <Button kind="secondary" label={t('common.cancel')} disabled={busy} onPress={back} />
      </View>
    </>
  );
}

function StopConfirm({ agent, name, back, close }: Props) {
  const t = useT();
  const queryClient = useQueryClient();
  const stop = useMutation({
    mutationFn: () => api.agentAction(agent.ref, 'stop'),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['agents'] });
      close();
    },
  });
  return (
    <Confirm title={t('mobile.agent.stopTitle', { name })} label={t('common.stop')} busy={stop.isPending} onConfirm={() => stop.mutate()} back={back}>
      <Text style={styles.hint}>{t('web.phone.agent.stopHint')}</Text>
      {stop.error ? <Note tone="error">{`${t('web.phone.agent.failed', { name })}: ${errorText(stop.error)}`}</Note> : null}
    </Confirm>
  );
}

function ClearGoalConfirm({ agent, name, back, close }: Props) {
  const t = useT();
  const keep = useKeepGoal(agent);
  const clear = useMutation({
    mutationFn: () => api.clearGoal(agent.ref),
    onSuccess: (res) => {
      keep(res.goal);
      close();
    },
  });
  return (
    <Confirm title={t('mobile.agent.clearGoalTitle', { name })} label={t('goal.bar.clear')} busy={clear.isPending} onConfirm={() => clear.mutate()} back={back}>
      <Text style={styles.hint}>{t('mobile.agent.clearGoalHint')}</Text>
      {clear.error ? <Note tone="error">{errorText(clear.error)}</Note> : null}
    </Confirm>
  );
}

// RetireConfirm asks before retiring, having asked the daemon what retiring
// would do (a dry run): an agent with uncommitted work is refused, which a
// phone can't override, and one whose branch has commits nowhere else is
// warned about. Retiring stops its machine and keeps its worktree and branch.
function RetireConfirm({ agent, name, back, close }: Props) {
  const t = useT();
  const queryClient = useQueryClient();
  const dry = useQuery({
    queryKey: ['phone-retire-dry', agent.ref],
    queryFn: () => api.retire(agent.project, { how: 'stop', agents: [agent.name], dryRun: true }),
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
  const who = dry.data?.retired[0];
  const skipped = dry.data?.skipped[0];
  const check = retireCheck(dry);
  const branch = who?.branch || skipped?.branch || agent.branch || '';
  const retire = useMutation({
    mutationFn: async () => {
      const res = await api.retire(agent.project, { how: 'stop', agents: [agent.name] });
      if (res.retired.length === 0) throw new Error(t('web.phone.agent.retireRefused', { reason: res.skipped[0]?.reason ?? '' }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['agents'] });
      close();
    },
  });
  return (
    <Confirm title={t('web.phone.agent.retireTitle', { name })} label={t('web.phone.agent.retire')} busy={retire.isPending} disabled={!canConfirmRetire(check)} onConfirm={() => retire.mutate()} back={back}>
      <Text style={styles.hint}>{t('web.phone.agent.retireDescription', { branch })}</Text>
      {dry.isPending ? (
        <View style={styles.checking}>
          <ActivityIndicator size="small" color={colors.muted} />
          <Text style={styles.hint}>{t('web.phone.agent.retireChecking')}</Text>
        </View>
      ) : check === 'failed' ? (
        // The check failed, or answered nothing about this agent (gone from
        // its project since): say so and offer it again.
        <>
          <Note tone="error">{t('web.phone.agent.retireCheckFailed', { error: dry.error ? errorText(dry.error) : t('web.phone.agent.retireCheckEmpty') })}</Note>
          <Button kind="secondary" label={t('web.phone.agent.retireRetry')} busy={dry.isFetching} onPress={() => void dry.refetch()} />
        </>
      ) : check === 'refused' ? (
        <Note tone="error">{t('web.phone.agent.retireRefused', { reason: skipped?.reason ?? '' })}</Note>
      ) : check === 'unpushed' ? (
        <Note tone="warning">{t('web.phone.agent.retireUnpushed', { branch })}</Note>
      ) : check === 'unknown' ? (
        <Note tone="warning">{t('web.phone.agent.retireUnpushedUnknown', { branch })}</Note>
      ) : null}
      {retire.error ? <Note tone="error">{errorText(retire.error)}</Note> : null}
    </Confirm>
  );
}

const styles = StyleSheet.create({
  more: { width: 40, height: 40, alignItems: 'center', justifyContent: 'center', borderRadius: 20 },
  flex: { flex: 1 },
  backdrop: { flex: 1, backgroundColor: 'rgba(0,0,0,0.6)', justifyContent: 'flex-end' },
  sheet: { backgroundColor: colors.overlay, borderTopLeftRadius: 20, borderTopRightRadius: 20, padding: 16, paddingBottom: 32, gap: 10, maxHeight: '85%' },
  title: { color: colors.title, fontSize: 16, fontWeight: '600' },
  body: { gap: 10 },
  label: { color: colors.faint, fontSize: 11, fontWeight: '700', textTransform: 'uppercase', letterSpacing: 1.3, marginTop: 4 },
  hint: { color: colors.subtle, fontSize: 12.5, lineHeight: 17 },
  row: { gap: 4 },
  goalBox: { borderRadius: 12, backgroundColor: colors.surface, padding: 12, gap: 4 },
  goalText: { color: colors.primary, fontSize: 14, lineHeight: 19, flexShrink: 1 },
  switchRow: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', gap: 12 },
  input: { minHeight: 90, maxHeight: 200, borderRadius: 12, backgroundColor: colors.raised, color: colors.primary, padding: 12, fontSize: 15, textAlignVertical: 'top' },
  budget: { minHeight: 44 },
  checking: { flexDirection: 'row', alignItems: 'center', gap: 8 },
});
