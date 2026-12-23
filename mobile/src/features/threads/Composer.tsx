// The composer: a message to the chat, with pictures attached, or Stop while
// its turn runs; above it, what runs the chat (a lead's AI tool and account,
// the model and context window) and the reasoning effort, as the desktop's
// composer has them (desktop/src/renderer/components/chat/Composer.tsx,
// RunnerPicker.tsx). Sending and the pickers need the phone's "chat" scope;
// a phone that may only read is told where to allow it.
//
// In a project's chat, a To: chip above it chooses who the message goes to:
// the lead, or one of the project's agents, the session's own first; and
// "@agent-31 " at the start of a message sends that one to the agent
// (desktop/src/shared/messageTarget.ts). Each session remembers its target
// while the app runs. A mic button dictates into the input (useDictation).
//
// Typing "/" or "$" lists the project's skills over the input (SkillMenu).
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Image } from 'expo-image';
import { ChevronDown, PencilRuler } from '../../ui/lucide.tsx';
import { useCallback, useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from 'react';
import { Alert, Platform, Pressable, ScrollView, StyleSheet, Text, TextInput, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import type * as T from '../../shared/api.ts';
import { api, sessionRef } from '../../connection/api.ts';
import { can, useSession } from '../../connection/session.ts';
import { useT } from '../../lib/i18n.tsx';
import { Sheet, SheetHeading, SheetRow } from '../../ui/Sheet.tsx';
import { colors } from '../../ui/theme.ts';
import { maxImages, room, uploads, type PendingImage } from './attachments.ts';
import { clipboardHasImage, Denied, fromCamera, fromClipboard, fromLibrary } from './images.ts';
import { aiLabel, choiceName, isRecommended, pickers, planning, runnerChoices, setupText, valueName, type RunnerChoice } from './setup.ts';
import { atTarget, liveTarget, targetsOf } from '../../shared/messageTarget.ts';
import { chatKey } from './thread.ts';
import { draftOf, moveDraft, onDraft, send as sendMessage, setDraft } from './outbox.ts';
import { SkillMenu } from './SkillMenu.tsx';
import { triggerAt, withPicked } from './skillMenu.ts';
import { useDictation } from './useDictation.ts';
import { useHold } from '../updates/hold.ts';

// The target each session's composer sends to, by its chat's ref.
const targets = new Map<string, string>();
const listeners = new Set<() => void>();
const chooseTarget = (ref: string, agent: string | undefined) => {
  if (agent) targets.set(ref, agent);
  else targets.delete(ref);
  for (const l of listeners) l();
};
const useTarget = (ref: string) =>
  useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => targets.get(ref),
  );

const message = (err: unknown) => (err instanceof Error ? err.message : String(err));

export function Composer({
  chatRef,
  name,
  running,
  starts,
  chat,
  tool,
  project,
  lead,
}: {
  chatRef: string;
  name: string;
  running: boolean;
  // starts says the chat never ran: its first message starts it.
  starts?: boolean;
  // chat is the session, when the chat has one: its menus and whether its
  // tool reads pictures.
  chat?: T.ChatSession;
  // tool is the chat's AI tool before a session says so.
  tool: string;
  // project is set for a lead's chat, which switches AI tool at its next
  // message; an agent's switches at once.
  project?: string;
  // lead is set in a project's chat: who a message can go to.
  lead?: { project: string; session: string; sessions: T.LeadSession[] };
}) {
  const t = useT();
  const insets = useSafeAreaInsets();
  const session = useSession();
  const [text, setTyped] = useState(() => draftOf(chatRef));
  // What is typed is kept with its chat: leaving it, or Android ending the
  // app, doesn't lose it.
  const setText = useCallback(
    (next: string) => {
      setTyped(next);
      setDraft(chatRef, next);
    },
    [chatRef],
  );
  // Another session of the project's chat has a draft of its own. One that
  // took this chat's place by itself, its session gone from the list just
  // read, takes over what was being typed.
  const typedIn = useRef(chatRef);
  const open = lead?.sessions;
  useEffect(() => {
    const before = typedIn.current;
    typedIn.current = chatRef;
    if (before !== chatRef && open && !open.some((s) => sessionRef(s.project, s.id) === before)) moveDraft(before, chatRef);
    setTyped(draftOf(chatRef));
    // oxlint-disable-next-line react/exhaustive-deps -- as the list was when the chat changed
  }, [chatRef]);
  // An edit that came too late for its message is put here (EditSheet.tsx).
  useEffect(() => onDraft((ref) => ref === chatRef && setTyped(draftOf(chatRef))), [chatRef]);
  const input = useRef<TextInput>(null);
  const [cursor, setCursor] = useState(0);
  const trigger = triggerAt(text, cursor);
  // Ask / Tell / Auto for a message sent while the agent works (the side
  // responder): Ask is answered by AgentBox without interrupting it.
  const [intent, setIntent] = useState<Intent>('auto');
  const [images, setImages] = useState<PendingImage[]>([]);
  const [attaching, setAttaching] = useState(false);
  const [picking, setPicking] = useState(false);
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents, enabled: !!lead });
  const choices = targetsOf(lead ? (agents.data ?? []) : [], lead?.project ?? '', lead?.session);
  const target = liveTarget(useTarget(chatRef), choices);
  const at = lead ? atTarget(text, [...choices.own, ...choices.others].map((a) => a.name)) : undefined;
  const sendTo = at?.to ?? target;
  // The message goes to the chat's outbox, which shows it at once, sends it
  // when there is a connection and keeps it until the chat has it (outbox.ts).
  const send = (m: { text: string; images: PendingImage[]; to?: string; intent?: Intent }) => {
    sendMessage({ ref: chatRef, text: m.text, ...uploads(m.images, !chat?.noImages), to: m.to, intent: m.intent && m.intent !== 'auto' ? m.intent : undefined, start: starts && !m.to });
    setText('');
    setIntent('auto');
    setImages([]);
  };
  const dictation = useDictation(text, setText);
  // An update never restarts the app over these; the text itself is kept.
  useHold(dictation.listening || attaching || images.length > 0);
  const submit = () => {
    if (!sendTo) return send({ text: text.trim(), images, intent: running ? intent : 'auto' });
    const body = at ? at.text : text.trim();
    if (!body && images.length === 0) return;
    send({ text: body, images, to: sendTo });
  };
  const option = (agent: T.Agent | undefined) => {
    const on = (agent?.name ?? undefined) === sendTo;
    return (
      <Pressable
        key={agent?.name ?? ''}
        accessibilityRole="button"
        accessibilityState={{ selected: on }}
        onPress={() => {
          chooseTarget(chatRef, agent?.name);
          setPicking(false);
        }}
        style={[styles.option, on && styles.optionOn]}
      >
        <Text style={[styles.optionText, on && styles.optionTextOn]} numberOfLines={1}>
          {agent ? agent.name : t('chat.target.lead')}
        </Text>
      </Pressable>
    );
  };
  const stop = useMutation({ mutationFn: () => api.cancelChat(chatRef), onError: (err) => Alert.alert(message(err)) });

  if (!can(session, 'chat')) {
    return (
      <View style={[styles.bar, { paddingBottom: insets.bottom + 10 }]}>
        <Text style={styles.cant}>{t('mobile.chat.cantChat')}</Text>
      </View>
    );
  }
  const attach = async (from: () => Promise<PendingImage[]>) => {
    setAttaching(true);
    try {
      const got = await from();
      setImages((now) => [...now, ...got].slice(0, maxImages));
    } catch (err) {
      Alert.alert(err instanceof Denied ? message(err) : t('mobile.chat.couldntAttach', { error: message(err) }));
    } finally {
      setAttaching(false);
    }
  };
  const empty = !text.trim() && images.length === 0;
  const bar = (
    <View>
      {dictation.notice ? <Text style={styles.notice}>{dictation.notice}</Text> : null}
      {trigger && (
        <SkillMenu
          project={chatRef.split('/')[0]}
          trigger={trigger}
          commands={chat?.commands}
          onPick={(item) => {
            setText(withPicked(text, trigger, item));
            // A browser takes the focus to what was tapped.
            input.current?.focus();
          }}
        />
      )}
    <View style={[styles.bar, { paddingBottom: insets.bottom + 8 }]}>
      {running && (
        <View style={styles.intents} accessibilityRole="radiogroup" accessibilityLabel={t('chat.composer.intent.label')}>
          {intents.map((it) => (
            <Pressable
              key={it.value}
              accessibilityRole="radio"
              accessibilityState={{ checked: intent === it.value }}
              accessibilityHint={t(it.tip, { tool: name })}
              onPress={() => setIntent(it.value)}
              style={[styles.intent, intent === it.value && styles.intentOn]}
            >
              <Text style={[styles.intentText, intent === it.value && styles.intentTextOn]}>{t(it.label)}</Text>
            </Pressable>
          ))}
        </View>
      )}
      {images.length > 0 && (
        <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={styles.thumbs}>
          {images.map((img) => (
            <View key={img.key} style={styles.thumb}>
              <Image source={{ uri: `data:${img.mimeType};base64,${img.data}` }} style={styles.thumbImage} contentFit="cover" />
              <Pressable
                accessibilityRole="button"
                accessibilityLabel={t('mobile.chat.removeImage')}
                hitSlop={8}
                onPress={() => setImages((now) => now.filter((x) => x.key !== img.key))}
                style={styles.remove}
              >
                <Text style={styles.removeX}>×</Text>
              </Pressable>
            </View>
          ))}
        </ScrollView>
      )}
      <Setup chatRef={chatRef} chat={chat} tool={tool} project={project} />
      <View style={styles.row}>
        <AttachButton busy={attaching} left={room(images)} onPick={(from) => void attach(from)} />
        <TextInput
          ref={input}
          value={text}
          onChangeText={setText}
          onSelectionChange={(ev) => setCursor(ev.nativeEvent.selection.end)}
          placeholder={t('mobile.chat.placeholder', { name: sendTo ?? name })}
          placeholderTextColor={colors.faint}
          style={styles.input}
          multiline
          accessibilityLabel={t('mobile.chat.placeholder', { name: sendTo ?? name })}
        />
        {dictation.supported ? (
          <Pressable
            accessibilityRole="button"
            accessibilityLabel={t(dictation.listening ? 'mobile.chat.dictateStop' : 'mobile.chat.dictate')}
            accessibilityState={{ selected: dictation.listening }}
            onPress={dictation.toggle}
            style={[styles.send, styles.stop, dictation.listening && styles.listening]}
          >
            <MicIcon active={dictation.listening} />
          </Pressable>
        ) : null}
        {running && empty ? (
          <Pressable accessibilityRole="button" accessibilityLabel={t('mobile.chat.stop')} onPress={() => stop.mutate()} disabled={stop.isPending} hitSlop={2} accessibilityState={{ disabled: stop.isPending }} style={[styles.send, styles.stop]}>
            <View style={styles.stopSquare} accessibilityElementsHidden importantForAccessibility="no-hide-descendants" />
          </Pressable>
        ) : (
          <Pressable
            accessibilityRole="button"
            accessibilityLabel={t('mobile.chat.send')}
            onPress={submit}
            disabled={empty || attaching}
            hitSlop={2}
            accessibilityState={{ disabled: empty || attaching }}
            style={[styles.send, (empty || attaching) && { opacity: 0.4 }]}
          >
            <Text style={styles.arrow} accessibilityElementsHidden importantForAccessibility="no-hide-descendants">↑</Text>
          </Pressable>
        )}
      </View>
    </View>
    </View>
  );
  if (!lead) return bar;
  return (
    <View>
      {picking && (
        <ScrollView horizontal showsHorizontalScrollIndicator={false} style={styles.options} contentContainerStyle={styles.optionsRow} keyboardShouldPersistTaps="handled">
          {option(undefined)}
          {choices.own.map(option)}
          {choices.others.length > 0 && choices.own.length > 0 && <View style={styles.divider} />}
          {choices.others.map(option)}
        </ScrollView>
      )}
      <View style={styles.toRow}>
        <Pressable accessibilityRole="button" accessibilityLabel={t('chat.target.label', { target: sendTo ?? t('chat.target.lead') })} onPress={() => setPicking((p) => !p)} style={[styles.toChip, sendTo && styles.toChipOn]}>
          <Text style={styles.chipTo}>{t('chat.target.to')}</Text>
          <Text style={[styles.toChipText, sendTo && styles.toChipTextOn]} numberOfLines={1}>
            {sendTo ?? t('chat.target.lead')}
          </Text>
          <ChevronDown size={12} color={colors.muted} />
        </Pressable>
      </View>
      {bar}
    </View>
  );
}

function MicIcon({ active }: { active: boolean }) {
  const color = active ? colors.title : colors.primary;
  return (
    <View style={{ alignItems: 'center' }}>
      <View style={{ width: 8, height: 13, borderRadius: 4, backgroundColor: color }} />
      <View style={{ width: 14, height: 6, borderBottomLeftRadius: 7, borderBottomRightRadius: 7, borderWidth: 1.5, borderTopWidth: 0, borderColor: color, marginTop: 1 }} />
    </View>
  );
}

// AttachButton opens the menu of where a picture comes from: the camera, the
// photo library or the clipboard, which offers its picture only when it has
// one (asked as the menu opens, on a phone).
function AttachButton({ busy, left, onPick }: { busy: boolean; left: number; onPick: (from: () => Promise<PendingImage[]>) => void }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const [pasteable, setPasteable] = useState(false);
  const show = () => {
    if (left === 0) {
      Alert.alert(t('mobile.chat.imagesFull', { max: maxImages }));
      return;
    }
    setOpen(true);
    // A browser asks the user before a page reads the clipboard, so the web
    // build offers Paste and finds out when it's tapped; a phone asks only
    // whether there is a picture, reading nothing.
    if (Platform.OS === 'web') setPasteable(true);
    else void clipboardHasImage().then(setPasteable);
  };
  const pick = (from: () => Promise<PendingImage[]>) => {
    setOpen(false);
    onPick(from);
  };
  return (
    <>
      <Pressable accessibilityRole="button" accessibilityLabel={t('mobile.chat.attach')} onPress={show} disabled={busy} style={[styles.attach, busy && { opacity: 0.4 }]} testID="composer-attach">
        <Text style={styles.plus}>+</Text>
      </Pressable>
      <Sheet open={open} onClose={() => setOpen(false)} label={t('mobile.chat.attach')} title={t('mobile.chat.attach')}>
        <SheetRow icon={<Text style={styles.rowIcon}>◉</Text>} label={t('mobile.chat.camera')} onPress={() => pick(fromCamera)} />
        <SheetRow icon={<Text style={styles.rowIcon}>▦</Text>} label={t('mobile.chat.library')} onPress={() => pick(() => fromLibrary(left))} />
        <SheetRow icon={<Text style={styles.rowIcon}>⎘</Text>} label={t('mobile.chat.paste')} disabled={!pasteable} note={pasteable ? undefined : t('mobile.chat.noClipboardImage')} onPress={() => pick(fromClipboard)} />
      </Sheet>
    </>
  );
}

// Setup is the row of chips over the input: what runs the chat, read as
// "Claude Code · Opus · 200k", and its effort. Each opens a sheet of its
// choices; its first sheet also has the AI tools and accounts the chat can run.
function Setup({ chatRef, chat, tool, project }: { chatRef: string; chat?: T.ChatSession; tool: string; project?: string }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [open, setOpen] = useState<'setup' | 'effort' | undefined>();
  const p = pickers(chat);
  const runners = useQuery({ queryKey: ['chatRunners', chatRef], queryFn: () => api.chatRunners(chatRef), refetchInterval: open === 'setup' ? 30_000 : false });
  const done = (s?: T.ChatSession) => {
    if (s) queryClient.setQueryData<T.ChatThread>(chatKey(chatRef), (th) => (th ? { ...th, session: s } : th));
    void queryClient.invalidateQueries({ queryKey: chatKey(chatRef) });
  };
  const failed = (err: unknown) => Alert.alert(t('mobile.chat.couldntChange', { error: message(err) }));
  const set = useMutation({ mutationFn: ({ id, value }: { id: string; value: string }) => api.setChatOption(chatRef, id, value), onSuccess: done, onError: failed });
  const choose = useMutation({
    mutationFn: (c: RunnerChoice) => api.setChatRunner(chatRef, { tool: c.tool, account: c.account }),
    onSuccess: (s) => {
      void queryClient.invalidateQueries({ queryKey: ['chatRunners', chatRef] });
      if (project) void queryClient.invalidateQueries({ queryKey: ['projectChat', project] });
      else void queryClient.invalidateQueries({ queryKey: ['agents'] });
      done(s);
    },
    onError: failed,
  });
  const current = chat?.tool || runners.data?.tool || tool;
  const next = chat?.nextTool || runners.data?.nextTool;
  const rows = runners.data ? runnerChoices(runners.data) : [];
  const several = (of: string) => rows.filter((r) => r.tool === of).length > 1;
  const setupOpens = rows.length > 0 || !!p.model || !!p.contextWindow || !!p.plan;
  const plans = planning(p);
  if (!setupOpens && !p.effort) return null;
  const pick = (option: T.ChatOption, value: string) => {
    if (value !== option.value) set.mutate({ id: option.id, value });
    setOpen(undefined);
  };
  const busy = set.isPending || choose.isPending;
  return (
    <View style={styles.chips}>
      <Chip
        label={setupText(current, p)}
        prefix={next && next !== current ? `→ ${aiLabel(next)}` : undefined}
        accessibilityLabel={t('chat.setup.label', { setup: setupText(current, p) })}
        onPress={setupOpens ? () => setOpen('setup') : undefined}
        busy={busy}
        testID="composer-setup"
      />
      {p.effort && (
        <Chip
          label={p.effort.value === 'default' ? t('chat.options.effort') : valueName(p.effort)}
          prefix="✻"
          accessibilityLabel={`${t('chat.options.effort')}: ${valueName(p.effort)}`}
          onPress={() => setOpen('effort')}
          busy={busy}
          testID="composer-effort"
        />
      )}
      {plans && (
        <Chip
          label={t('chat.options.plan')}
          icon={<PencilRuler size={13} color={colors.brand300} />}
          on
          accessibilityLabel={t('mobile.chat.planning')}
          onPress={() => setOpen('setup')}
          busy={busy}
          testID="composer-plan"
        />
      )}
      <Sheet open={open === 'setup'} onClose={() => setOpen(undefined)} label={t('chat.setup.label', { setup: setupText(current, p) })} footer={rows.length > 0 ? t(project ? 'chat.runner.applies' : 'chat.runner.appliesNow') : undefined}>
        {p.plan && (
          <SheetRow
            icon={<PencilRuler size={18} color={plans ? colors.brand300 : colors.muted} />}
            label={t('chat.options.plan')}
            note={t('mobile.chat.planHint')}
            selected={plans}
            onPress={() => pick(p.plan!, plans ? 'false' : 'true')}
            testID="setup-plan"
          />
        )}
        {(rows.length > 0 || runners.isPending || runners.isError) && (
          <>
            <SheetHeading>{t('chat.runner.title')}</SheetHeading>
            {runners.isPending && <Text style={styles.sheetNote}>{t('common.loading')}</Text>}
            {runners.isError && <Text style={[styles.sheetNote, { color: colors.rose }]}>{message(runners.error)}</Text>}
            {rows.map((r) => (
              <SheetRow
                key={`${r.tool}/${r.account}`}
                label={r.name}
                detail={several(r.tool) ? r.account : undefined}
                note={r.note}
                selected={r.current}
                disabled={!r.ready}
                onPress={() => {
                  if (!r.current) choose.mutate(r);
                  setOpen(undefined);
                }}
              />
            ))}
          </>
        )}
        {p.model && <OptionRows heading={t('mobile.chat.model')} option={p.model} onPick={pick} />}
        {p.contextWindow && <OptionRows heading={t('mobile.chat.contextWindow')} option={p.contextWindow} onPick={pick} />}
      </Sheet>
      {p.effort && (
        <Sheet open={open === 'effort'} onClose={() => setOpen(undefined)} label={t('chat.options.effort')}>
          <OptionRows heading={t('chat.options.effort')} option={p.effort} onPick={pick} />
        </Sheet>
      )}
    </View>
  );
}

function OptionRows({ heading, option, onPick }: { heading: string; option: T.ChatOption; onPick: (option: T.ChatOption, value: string) => void }) {
  const t = useT();
  const offMenu = option.value && !option.choices.some((c) => c.value === option.value);
  return (
    <>
      <SheetHeading>{heading}</SheetHeading>
      {offMenu ? <SheetRow label={option.value} note={t('chat.options.offMenuHint')} selected disabled onPress={() => {}} /> : null}
      {option.choices.map((c) => (
        <SheetRow
          key={c.value}
          label={choiceName(c)}
          note={c.description}
          badge={isRecommended(c) ? t('chat.options.recommended') : undefined}
          selected={c.value === option.value}
          onPress={() => onPick(option, c.value)}
        />
      ))}
    </>
  );
}

function Chip({ label, prefix, icon, on, accessibilityLabel, onPress, busy, testID }: { label: string; prefix?: string; icon?: ReactNode; on?: boolean; accessibilityLabel: string; onPress?: () => void; busy?: boolean; testID?: string }) {
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={accessibilityLabel}
      disabled={!onPress || busy}
      onPress={onPress}
      testID={testID}
      style={({ pressed }) => [styles.chip, on && styles.chipOn, pressed && { backgroundColor: colors.raised }, busy && { opacity: 0.6 }]}
    >
      {icon}
      {prefix ? <Text style={styles.chipPrefix}>{prefix}</Text> : null}
      <Text style={[styles.chipText, on && { color: colors.title }]} numberOfLines={1}>
        {label}
      </Text>
      {onPress ? <Text style={styles.chevron}>▾</Text> : null}
    </Pressable>
  );
}

type Intent = 'auto' | 'ask' | 'tell';

const intents = [
  { value: 'auto', label: 'chat.composer.intent.auto', tip: 'chat.composer.intent.autoTip' },
  { value: 'ask', label: 'chat.composer.intent.ask', tip: 'chat.composer.intent.askTip' },
  { value: 'tell', label: 'chat.composer.intent.tell', tip: 'chat.composer.intent.tellTip' },
] as const;

const styles = StyleSheet.create({
  intents: { flexDirection: 'row', gap: 6 },
  intent: { paddingHorizontal: 12, paddingVertical: 5, borderRadius: 14, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong },
  intentOn: { backgroundColor: colors.brandSoft, borderColor: colors.brand400 },
  intentText: { color: colors.subtle, fontSize: 12.5 },
  intentTextOn: { color: colors.title },
  bar: { gap: 6, paddingHorizontal: 10, paddingTop: 8, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: colors.lineStrong, backgroundColor: colors.overlay },
  row: { flexDirection: 'row', alignItems: 'flex-end', gap: 8 },
  input: { flex: 1, maxHeight: 140, minHeight: 40, color: colors.primary, backgroundColor: colors.surface, borderRadius: 20, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, paddingHorizontal: 14, paddingTop: 10, paddingBottom: 10, fontSize: 15 },
  send: { minWidth: 40, minHeight: 40, borderRadius: 20, backgroundColor: colors.brand500, alignItems: 'center', justifyContent: 'center' },
  arrow: { color: colors.title, fontSize: 20, fontWeight: '700', marginTop: -2 },
  stop: { backgroundColor: colors.raised, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong },
  stopSquare: { width: 12, height: 12, borderRadius: 2, backgroundColor: colors.primary },
  attach: { width: 40, height: 40, borderRadius: 20, backgroundColor: colors.surface, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, alignItems: 'center', justifyContent: 'center' },
  plus: { color: colors.muted, fontSize: 24, lineHeight: 26, marginTop: -2 },
  listening: { backgroundColor: colors.brand500, borderColor: colors.brand500 },
  notice: { color: colors.subtle, fontSize: 12.5, lineHeight: 18, paddingHorizontal: 14, paddingTop: 6, backgroundColor: colors.overlay },
  toRow: { flexDirection: 'row', paddingHorizontal: 10, paddingTop: 6, backgroundColor: colors.overlay, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: colors.lineStrong },
  toChip: { flexDirection: 'row', alignItems: 'center', gap: 4, maxWidth: 220, borderRadius: 12, paddingHorizontal: 10, paddingVertical: 4, backgroundColor: colors.surface },
  toChipOn: { backgroundColor: colors.brandSoft },
  chipTo: { color: colors.faint, fontSize: 12 },
  toChipText: { color: colors.muted, fontSize: 12.5, fontWeight: '600', flexShrink: 1 },
  toChipTextOn: { color: colors.title },
  options: { flexGrow: 0, backgroundColor: colors.overlay, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: colors.lineStrong },
  optionsRow: { flexDirection: 'row', alignItems: 'center', gap: 6, paddingHorizontal: 10, paddingVertical: 8 },
  option: { borderRadius: 14, paddingHorizontal: 12, paddingVertical: 6, backgroundColor: colors.surface },
  optionOn: { backgroundColor: colors.brandSoft },
  optionText: { color: colors.muted, fontSize: 13 },
  optionTextOn: { color: colors.title, fontWeight: '600' },
  divider: { width: StyleSheet.hairlineWidth, height: 20, backgroundColor: colors.lineStrong, marginHorizontal: 4 },
  cant: { flex: 1, color: colors.subtle, fontSize: 12.5, lineHeight: 18, paddingVertical: 4 },
  thumbs: { gap: 8, paddingVertical: 2 },
  thumb: { width: 64, height: 64 },
  thumbImage: { width: 64, height: 64, borderRadius: 10, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong },
  remove: { position: 'absolute', top: -4, right: -4, width: 20, height: 20, borderRadius: 10, backgroundColor: '#27272a', borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, alignItems: 'center', justifyContent: 'center' },
  removeX: { color: colors.primary, fontSize: 14, lineHeight: 16 },
  chips: { flexDirection: 'row', alignItems: 'center', gap: 6, flexWrap: 'wrap' },
  chip: { flexDirection: 'row', alignItems: 'center', gap: 5, maxWidth: '100%', height: 28, paddingHorizontal: 10, borderRadius: 14, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, backgroundColor: colors.surface },
  chipOn: { backgroundColor: colors.brandSoft, borderColor: colors.brand400 },
  chipPrefix: { color: colors.brand300, fontSize: 12 },
  chipText: { flexShrink: 1, color: colors.muted, fontSize: 12.5 },
  chevron: { color: colors.faint, fontSize: 10 },
  rowIcon: { color: colors.muted, fontSize: 17 },
  sheetNote: { color: colors.subtle, fontSize: 13, paddingHorizontal: 18, paddingVertical: 8 },
});
