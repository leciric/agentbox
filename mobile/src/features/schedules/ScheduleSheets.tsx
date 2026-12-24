// What a phone with the "agents" scope does to a project's schedules: a
// schedule's ⋯ (run now, edit, pause, delete, which asks first) and the form
// that makes or edits one. After the web phone app's PhoneSchedules.tsx and
// PhoneScheduleSheet.tsx, whose form it shares (shared/scheduleForm.ts),
// without its precheck: a shell command, which only the computer sets.
import { useMutation } from '@tanstack/react-query';
import { useState } from 'react';
import { Alert, Pressable, StyleSheet, Switch, Text, View } from 'react-native';
import type * as T from '../../shared/api.ts';
import { initialForm, phoneScheduleRequest, scheduleModes, type ScheduleForm, type Unit } from '../../shared/scheduleForm.ts';
import { dayName, scheduleEvents, templates } from '../../shared/schedules.ts';
import { api } from '../../connection/api.ts';
import { formatDateTime, useT } from '../../lib/i18n.tsx';
import { Chip, ChipField, Field, FormSheet, SelectField, SheetBody, TextField } from '../../ui/FormSheet.tsx';
import { ChevronLeft, ChevronRight, Pause, Pencil, Play, RotateCw, Trash2, type LucideIcon } from '../../ui/lucide.tsx';
import { Button, Note } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { ModelField } from '../start/NewAgentSheet.tsx';
import { change, newDraft, scheduleSays, startOnce, useShown, type StartError } from '../start/start.ts';
import { useHold } from '../updates/hold.ts';
import { dateOf, dayText, monthDays, ready, timeOf, typedTime } from './formRules.ts';

export type Opened = { what: 'new' } | { what: 'actions' | 'edit' | 'delete'; schedule: T.Schedule };

export function ScheduleSheets({ project, opened, setOpened, onRun, onPause, onChanged }: { project: string; opened: Opened | null; setOpened: (o: Opened | null) => void; onRun: (s: T.Schedule, draft: string) => void; onPause: (s: T.Schedule) => void; onChanged: () => void }) {
  const close = () => setOpened(null);
  return (
    <FormSheet open={opened !== null} onClose={close}>
      {opened?.what === 'actions' && <Actions schedule={opened.schedule} go={setOpened} close={close} onRun={onRun} onPause={onPause} />}
      {opened?.what === 'delete' && <DeleteConfirm project={project} schedule={opened.schedule} close={close} onChanged={onChanged} />}
      {opened?.what === 'edit' && <ScheduleEditor project={project} schedule={opened.schedule} close={close} onChanged={onChanged} />}
      {opened?.what === 'new' && <ScheduleEditor project={project} close={close} onChanged={onChanged} />}
    </FormSheet>
  );
}

function Actions({ schedule: s, go, close, onRun, onPause }: { schedule: T.Schedule; go: (o: Opened) => void; close: () => void; onRun: (s: T.Schedule, draft: string) => void; onPause: (s: T.Schedule) => void }) {
  const t = useT();
  // One opening of this menu runs it once, however often Run now is tapped.
  const [draft] = useState(newDraft);
  return (
    <SheetBody title={s.title}>
      <View>
        <Action
          icon={Play}
          label={t('schedules.runNow')}
          onPress={() => {
            onRun(s, draft);
            close();
          }}
        />
        <Action icon={Pencil} label={t('schedules.edit')} onPress={() => go({ what: 'edit', schedule: s })} />
        <Action
          icon={s.paused ? RotateCw : Pause}
          label={t(s.paused ? 'web.phone.schedule.resume' : 'web.phone.schedule.pause')}
          onPress={() => {
            onPause(s);
            close();
          }}
        />
        <Action icon={Trash2} label={t('schedules.delete')} danger onPress={() => go({ what: 'delete', schedule: s })} />
      </View>
    </SheetBody>
  );
}

function Action({ icon: Icon, label, danger, onPress }: { icon: LucideIcon; label: string; danger?: boolean; onPress: () => void }) {
  return (
    <Pressable accessibilityRole="button" onPress={onPress} style={({ pressed }) => [styles.action, pressed && { backgroundColor: colors.raised }]}>
      <Icon size={19} color={danger ? colors.rose : colors.secondary} />
      <Text style={[styles.actionText, danger && { color: colors.rose }]}>{label}</Text>
    </Pressable>
  );
}

function DeleteConfirm({ project, schedule: s, close, onChanged }: { project: string; schedule: T.Schedule; close: () => void; onChanged: () => void }) {
  const t = useT();
  const shown = useShown();
  const remove = useMutation({
    networkMode: 'always',
    mutationFn: () => change(() => api.removeSchedule(project, s.id)),
    onSuccess: () => {
      onChanged();
      // Closed meanwhile, another sheet may be open.
      if (shown.current) close();
    },
    onError: (err) => {
      onChanged();
      if (!shown.current) Alert.alert(s.title, err.message);
    },
  });
  return (
    <SheetBody
      title={t('schedules.deleteTitle', { title: s.title })}
      footer={
        <>
          <Button kind="secondary" label={t('common.cancel')} style={styles.button} onPress={close} />
          <Button kind="danger" label={t('schedules.delete')} style={styles.button} busy={remove.isPending} onPress={() => remove.mutate()} />
        </>
      }
    >
      <Text style={styles.body}>{t('schedules.deleteBody')}</Text>
      {remove.error && <Note tone="error">{remove.error.message}</Note>}
    </SheetBody>
  );
}

function ScheduleEditor({ project, schedule, close, onChanged }: { project: string; schedule?: T.Schedule; close: () => void; onChanged: () => void }) {
  const t = useT();
  const [draft] = useState(newDraft);
  const [start] = useState(() => initialForm(schedule, undefined, t));
  const [form, setForm] = useState<ScheduleForm>(start);
  const [saving, setSaving] = useState(false);
  const shown = useShown();
  const [error, setError] = useState<StartError>();
  const set = <K extends keyof ScheduleForm>(key: K, value: ScheduleForm[K]) => setForm((f) => ({ ...f, [key]: value }));
  useHold(form !== start, true);
  // One made may be there already when nothing answered; an edit sent twice
  // is the same edit.
  const unsure = !schedule && error?.why === 'unsure';
  const save = async () => {
    setSaving(true);
    setError(undefined);
    try {
      const req = phoneScheduleRequest(form, start, schedule);
      if (schedule) await change(() => api.updateSchedule(project, schedule.id, req));
      else if (!(await startOnce(draft, `schedule ${project} ${JSON.stringify(req)}`, scheduleSays('mobile.start.unsureSchedule'), () => api.addSchedule(project, req)))) return;
      onChanged();
      // Closed meanwhile, another sheet may be open.
      if (shown.current) close();
    } catch (err) {
      if (!shown.current) Alert.alert(form.title.trim() || t(schedule ? 'schedules.dialog.edit' : 'schedules.dialog.new'), (err as Error).message);
      setError(err as StartError);
      onChanged();
    }
    setSaving(false);
  };
  return (
    <SheetBody
      title={t(schedule ? 'schedules.dialog.edit' : 'schedules.dialog.new')}
      footer={
        <>
          <Button kind="secondary" label={t(unsure ? 'common.close' : 'common.cancel')} style={styles.button} onPress={close} />
          {!unsure && <Button label={t(schedule ? 'schedules.save' : 'schedules.create')} style={styles.button} busy={saving} disabled={!ready(form)} onPress={() => void save()} />}
        </>
      }
    >
      {error && <Note tone={unsure ? 'warning' : 'error'}>{error.message}</Note>}
      {!schedule && (
        <Field label={t('schedules.dialog.templates')}>
          <View style={styles.templates}>
            {/* One with a precheck is the computer's to make. */}
            {templates
              .filter((tpl) => !tpl.precheck)
              .map((tpl) => (
                <Chip key={tpl.id} label={t(tpl.title)} onPress={() => setForm(initialForm(undefined, tpl, t))} />
              ))}
          </View>
        </Field>
      )}
      <TextField label={t('schedules.field.title')} placeholder={t('schedules.field.titlePlaceholder')} value={form.title} onChangeText={(v) => set('title', v)} testID="schedule-title" />
      <TextField label={t('schedules.field.task')} hint={t('schedules.field.taskHint')} value={form.task} onChangeText={(v) => set('task', v)} multiline testID="schedule-task" />
      <ChipField label={t('schedules.field.when')} value={form.mode} onChange={(v) => set('mode', v)} options={scheduleModes.map((m) => ({ value: m, label: t(`schedules.mode.${m}`) }))} />
      <Timing form={form} set={set} />
      <ChipField
        label={t('schedules.field.target')}
        value={form.target}
        onChange={(v) => set('target', v)}
        options={[
          { value: 'lead', label: t('schedules.target.lead') },
          { value: 'agent', label: t('schedules.target.agent') },
        ]}
      />
      {form.target === 'lead' && (
        <Field label={t('schedules.field.quiet')} hint={t('schedules.field.quietHint')}>
          <Switch
            value={form.quiet}
            onValueChange={(on) => set('quiet', on)}
            accessibilityLabel={t('schedules.field.quiet')}
            trackColor={{ true: colors.brand500, false: colors.lineStrong }}
            thumbColor={colors.title}
            style={styles.switch}
            testID="schedule-quiet"
          />
        </Field>
      )}
      {form.target === 'agent' && (
        <>
          <SelectField
            label={t('schedules.field.session')}
            value={form.session}
            onChange={(v) => set('session', v)}
            options={[
              { value: 'fresh', label: t('schedules.session.fresh') },
              { value: 'reuse', label: t('schedules.session.reuse') },
            ]}
          />
          <ModelField project={project} value={form.model} onChange={(v) => set('model', v)} />
          <TextField label={t('schedules.field.effort')} placeholder={t('schedules.field.defaultPlaceholder')} autoCapitalize="none" autoCorrect={false} value={form.effort} onChangeText={(v) => set('effort', v)} />
        </>
      )}
      {form.mode !== 'event' && <TextField label={t('schedules.field.grace')} hint={t('schedules.field.graceHint')} keyboardType="number-pad" value={form.grace} onChangeText={(v) => set('grace', v)} />}
      {schedule?.precheck ? <Note>{t('web.phone.schedule.precheckKept')}</Note> : null}
    </SheetBody>
  );
}

type Set = <K extends keyof ScheduleForm>(key: K, value: ScheduleForm[K]) => void;

// Timing is when it runs, by the kind of schedule it is.
function Timing({ form, set }: { form: ScheduleForm; set: Set }) {
  const t = useT();
  const zone = <TextField label={t('schedules.field.timezone')} autoCapitalize="none" autoCorrect={false} value={form.timezone} onChangeText={(v) => set('timezone', v)} />;
  switch (form.mode) {
    case 'once':
      return (
        <Field label={t('schedules.field.at')}>
          <Calendar value={dateOf(form.at)} onChange={(day) => set('at', `${day}T${timeOf(form.at)}`)} />
          <TextField label={t('schedules.field.time')} keyboardType="number-pad" placeholder="09:00" value={timeOf(form.at)} onChangeText={(v) => set('at', `${dateOf(form.at)}T${typedTime(v)}`)} testID="schedule-time" />
        </Field>
      );
    case 'weekly':
      return (
        <>
          <Field label={t('schedules.field.days')}>
            <View style={styles.days}>
              {[1, 2, 3, 4, 5, 6, 0].map((d) => (
                <Chip key={d} wide role="checkbox" label={dayName(d)} on={form.days.includes(d)} onPress={() => set('days', form.days.includes(d) ? form.days.filter((x) => x !== d) : [...form.days, d])} />
              ))}
            </View>
          </Field>
          <TextField label={t('schedules.field.time')} keyboardType="number-pad" placeholder="09:00" value={form.time} onChangeText={(v) => set('time', typedTime(v))} testID="schedule-time" />
          {zone}
        </>
      );
    case 'every':
      return (
        <>
          <TextField label={t('schedules.field.every')} keyboardType="number-pad" value={form.everyN} onChangeText={(v) => set('everyN', v)} />
          <View style={styles.days}>
            {(['m', 'h', 'd'] as Unit[]).map((u) => (
              <Chip key={u} wide role="radio" label={t(u === 'm' ? 'schedules.unit.minutes' : u === 'h' ? 'schedules.unit.hours' : 'schedules.unit.days')} on={form.everyUnit === u} onPress={() => set('everyUnit', u)} />
            ))}
          </View>
          {zone}
        </>
      );
    case 'cron':
      return (
        <>
          <TextField label={t('schedules.field.cron')} hint={t('schedules.field.cronHint')} autoCapitalize="none" autoCorrect={false} value={form.cron} onChangeText={(v) => set('cron', v)} />
          {zone}
        </>
      );
    case 'event':
      return (
        <>
          <SelectField label={t('schedules.field.event')} hint={t('schedules.field.eventHint')} value={form.event} onChange={(v) => set('event', v)} options={scheduleEvents.map((e) => ({ value: e, label: t(`schedules.event.${e}`) }))} />
          {form.event === 'issue_labeled' && <TextField label={t('schedules.field.label')} placeholder="bug" autoCapitalize="none" value={form.label} onChangeText={(v) => set('label', v)} />}
        </>
      );
  }
}

// Calendar picks a day, from today on. The system's own is a native module,
// which an update over the air can't bring.
function Calendar({ value, onChange }: { value: string; onChange: (day: string) => void }) {
  const t = useT();
  const today = dayText(new Date());
  const [year, monthOf] = (value || today).split('-').map(Number);
  const [shown, setShown] = useState({ year, month: monthOf - 1 });
  const turn = (by: number) => {
    const d = new Date(shown.year, shown.month + by, 1, 12);
    setShown({ year: d.getFullYear(), month: d.getMonth() });
  };
  const first = new Date(shown.year, shown.month, 1, 12);
  const past = dayText(first).slice(0, 7) <= today.slice(0, 7);
  return (
    <View style={styles.calendar}>
      <View style={styles.month}>
        <Pressable accessibilityRole="button" accessibilityLabel={t('mobile.schedules.monthBefore')} disabled={past} onPress={() => turn(-1)} style={[styles.turn, past && { opacity: 0.3 }]}>
          <ChevronLeft size={20} color={colors.secondary} />
        </Pressable>
        <Text style={styles.monthName}>{formatDateTime(first, { month: 'long', year: 'numeric' })}</Text>
        <Pressable accessibilityRole="button" accessibilityLabel={t('mobile.schedules.monthAfter')} onPress={() => turn(1)} style={styles.turn}>
          <ChevronRight size={20} color={colors.secondary} />
        </Pressable>
      </View>
      <View style={styles.week}>
        {[1, 2, 3, 4, 5, 6, 0].map((d) => (
          <Text key={d} style={styles.weekday} numberOfLines={1}>
            {dayName(d)}
          </Text>
        ))}
        {monthDays(shown.year, shown.month).map((day, i) =>
          day ? (
            <Pressable
              key={day}
              accessibilityRole="radio"
              accessibilityState={{ checked: day === value, disabled: day < today }}
              accessibilityLabel={formatDateTime(new Date(`${day}T12:00`), { dateStyle: 'full' })}
              disabled={day < today}
              onPress={() => onChange(day)}
              style={styles.day}
            >
              <View style={[styles.dayDot, day === value && { backgroundColor: colors.brand500 }]}>
                <Text style={[styles.dayText, day < today && { color: colors.faint }, day === today && day !== value && { color: colors.brand300 }]}>{Number(day.slice(8))}</Text>
              </View>
            </Pressable>
          ) : (
            <View key={i} style={styles.day} />
          ),
        )}
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  button: { flex: 1 },
  body: { color: colors.muted, fontSize: 14, lineHeight: 20 },
  switch: { alignSelf: 'flex-start' },
  action: { flexDirection: 'row', alignItems: 'center', gap: 14, minHeight: 50, borderRadius: 12, paddingHorizontal: 8 },
  actionText: { color: colors.primary, fontSize: 15 },
  templates: { flexDirection: 'row', flexWrap: 'wrap', gap: 8 },
  days: { flexDirection: 'row', gap: 5 },
  calendar: { borderRadius: 12, backgroundColor: colors.raised, padding: 8 },
  month: { flexDirection: 'row', alignItems: 'center' },
  monthName: { flex: 1, textAlign: 'center', color: colors.primary, fontSize: 14.5, fontWeight: '500' },
  turn: { width: 44, height: 40, alignItems: 'center', justifyContent: 'center' },
  week: { flexDirection: 'row', flexWrap: 'wrap' },
  weekday: { width: '14.28%', textAlign: 'center', color: colors.subtle, fontSize: 11, paddingVertical: 4 },
  day: { width: '14.28%', height: 42, alignItems: 'center', justifyContent: 'center' },
  dayDot: { width: 36, height: 36, borderRadius: 18, alignItems: 'center', justifyContent: 'center' },
  dayText: { color: colors.secondary, fontSize: 14 },
});
