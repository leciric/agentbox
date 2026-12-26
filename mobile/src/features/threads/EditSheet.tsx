// Editing a message that hasn't reached the AI tool: one still on the phone,
// which waits meanwhile, or one AgentBox has and the tool doesn't
// (waiting.ts). Should the tool take it first, the sheet says so and what was
// written goes to the message box. The desktop edits it in place
// (chat/WaitingMessage.tsx); here the keyboard would cover it.
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { KeyboardAvoidingView, Modal, Pressable, StyleSheet, Text, TextInput, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import type * as T from '../../shared/api.ts';
import { api, ApiError } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import { Button, Note } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { useHold } from '../updates/hold.ts';
import { addToDraft, edit, hold, release } from './outbox.ts';
import type { Outgoing } from './outboxRules.ts';
import { chatKey, withChanged } from './thread.ts';
import { editState, hasEdit } from './waiting.ts';

// Editing is the message being edited: its chat, and its text as it was. here
// says it is still on the phone.
export interface Editing {
  ref: string;
  id: string;
  text: string;
  here: boolean;
}

// item is the message as its chat has it now, message as the outbox does.
export function EditSheet({ editing, item, message, onClose }: { editing: Editing; item?: T.ChatItem; message?: Outgoing; onClose: () => void }) {
  const t = useT();
  const insets = useSafeAreaInsets();
  const queryClient = useQueryClient();
  const { ref, id, here } = editing;
  const [text, setText] = useState(editing.text);
  // The cursor starts after the text, and is the user's from then on.
  const [cursor, setCursor] = useState<{ start: number; end: number } | undefined>({ start: editing.text.length, end: editing.text.length });
  useHold(true, true);
  useEffect(() => {
    if (!here) return;
    hold(id);
    return () => release(id);
  }, [here, id]);
  const save = useMutation({
    mutationFn: (to: string) => api.editMessage(ref, id, to),
    onSuccess: (now) => {
      queryClient.setQueryData<T.ChatThread>(chatKey(ref), (th) => (th ? withChanged(th, now) : th));
      onClose();
    },
  });
  const failed = save.error ? (save.error instanceof ApiError ? save.error.status : 0) : undefined;
  const { state, kept } = editState({ was: editing.text, text, item, message, here, saving: save.isPending, failed });
  useEffect(() => {
    if (state === 'done') onClose();
  }, [state, onClose]);
  const late = state === 'late';
  // Taken back meanwhile, on the computer say, rather than taken by the tool.
  const why = t(item?.delivery === 'withdrawn' ? 'chat.delivery.withdrawn' : 'chat.waiting.tooLate');
  const written = text.trim();
  const close = () => {
    if (late && kept) addToDraft(ref, written);
    onClose();
  };
  const submit = () => {
    if (!hasEdit(editing.text, text, message)) return onClose();
    if (!here) return save.mutate(written);
    // Gone from the phone this instant: the sheet draws again, late.
    if (edit(id, written)) onClose();
  };
  const attached = here ? !!(message?.images?.length || message?.files?.length) : !!(item?.images?.length || item?.files?.length);
  return (
    <Modal visible transparent animationType="slide" onRequestClose={close} statusBarTranslucent accessibilityLabel={t('chat.waiting.editLabel')}>
      <KeyboardAvoidingView behavior="padding" style={styles.flex}>
        <Pressable style={styles.backdrop} onPress={close} accessibilityRole="button" accessibilityLabel={t('common.close')} />
        <View style={[styles.sheet, { paddingBottom: insets.bottom + 14 }]} testID="edit-message">
          <View style={styles.grip} />
          <Text style={styles.title}>{t('chat.waiting.editLabel')}</Text>
          <TextInput value={text} onChangeText={setText} selection={cursor} onSelectionChange={() => setCursor(undefined)} autoFocus multiline style={styles.input} accessibilityLabel={t('chat.waiting.editLabel')} />
          {late ? (
            <Note tone="warning">{kept ? `${why}${why.endsWith('.') ? '' : '.'} ${t('mobile.chat.editKept')}` : why}</Note>
          ) : save.error ? (
            <Note tone="error">{t('mobile.chat.editFailed', { error: save.error.message })}</Note>
          ) : null}
          {late ? (
            <Button label={t(kept ? 'mobile.chat.editToBox' : 'common.close')} onPress={close} />
          ) : (
            <View style={styles.buttons}>
              <Button kind="secondary" label={t('chat.waiting.cancel')} onPress={close} style={styles.flex} />
              <Button label={t(message?.state === 'failed' ? 'mobile.chat.saveAndSend' : 'chat.waiting.save')} onPress={submit} busy={save.isPending} disabled={!written && !attached} style={styles.flex} />
            </View>
          )}
        </View>
      </KeyboardAvoidingView>
    </Modal>
  );
}

const styles = StyleSheet.create({
  flex: { flex: 1 },
  backdrop: { flex: 1, backgroundColor: 'rgba(0,0,0,0.5)' },
  sheet: { gap: 12, backgroundColor: '#18181b', borderTopLeftRadius: 18, borderTopRightRadius: 18, borderTopWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, paddingTop: 8, paddingHorizontal: 16 },
  grip: { alignSelf: 'center', width: 36, height: 4, borderRadius: 2, backgroundColor: colors.faint },
  title: { color: colors.title, fontSize: 15, fontWeight: '600' },
  input: { minHeight: 88, maxHeight: 220, color: colors.primary, backgroundColor: colors.surface, borderRadius: 14, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, paddingHorizontal: 14, paddingVertical: 10, fontSize: 15, lineHeight: 21, textAlignVertical: 'top' },
  buttons: { flexDirection: 'row', gap: 10 },
});
