// What became of a message sent while the chat was busy, under it, and while
// the AI tool doesn't have it, Edit and Withdraw (waiting.ts).
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import type * as T from '../../shared/api.ts';
import { api, ApiError } from '../../connection/api.ts';
import { can, useSession } from '../../connection/session.ts';
import { useT } from '../../lib/i18n.tsx';
import { colors } from '../../ui/theme.ts';
import { chatKey, withChanged } from './thread.ts';
import { canEdit, canWithdraw, deliveryOf } from './waiting.ts';

export function WaitingFoot({ item, chatRef, onEdit }: { item: T.ChatItem; chatRef: string; onEdit: (item: T.ChatItem) => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const allowed = can(useSession(), 'chat');
  const withdraw = useMutation({
    mutationFn: () => api.withdrawMessage(chatRef, item.id),
    onSuccess: (now) => queryClient.setQueryData<T.ChatThread>(chatKey(chatRef), (th) => (th ? withChanged(th, now) : th)),
  });
  const delivery = deliveryOf(item);
  if (!delivery) return null;
  const { error } = withdraw;
  const late = error instanceof ApiError && error.status === 409;
  return (
    <View style={styles.foot}>
      <Text style={[styles.text, delivery.tone === 'warning' && { color: colors.amber }, delivery.tone === 'error' && { color: colors.rose }]}>{t(delivery.label)}</Text>
      {allowed && canEdit(item) && <Action label={t('chat.waiting.edit')} onPress={() => onEdit(item)} />}
      {allowed && canWithdraw(item) && <Action label={t('chat.waiting.withdraw')} onPress={() => withdraw.mutate()} disabled={withdraw.isPending} />}
      {error && (
        <Text style={[styles.text, styles.error, { color: late ? colors.amber : colors.rose }]} accessibilityRole="alert">
          {late ? t('chat.waiting.tooLate') : t('mobile.chat.withdrawFailed', { error: error.message })}
        </Text>
      )}
    </View>
  );
}

export function Action({ label, onPress, disabled }: { label: string; onPress: () => void; disabled?: boolean }) {
  return (
    <Pressable accessibilityRole="button" accessibilityState={{ disabled: !!disabled }} onPress={onPress} disabled={disabled} hitSlop={10}>
      <Text style={[styles.action, disabled && { opacity: 0.5 }]}>{label}</Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  foot: { flexDirection: 'row', flexWrap: 'wrap', justifyContent: 'flex-end', columnGap: 16, rowGap: 6, marginTop: 4, marginRight: 4, maxWidth: '85%' },
  text: { color: colors.subtle, fontSize: 12 },
  error: { width: '100%', textAlign: 'right' },
  action: { color: colors.secondary, fontSize: 12, fontWeight: '600', textDecorationLine: 'underline' },
});
