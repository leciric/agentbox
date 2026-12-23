// An agent that waits in its project's queue: why, and, when it waits for
// files another agent is changing, starting it without waiting for them.
// Other reasons, like the number running at once, aren't let past here.
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Alert, StyleSheet, Text, View } from 'react-native';
import type * as T from '../../shared/api.ts';
import { api, ApiError } from '../../connection/api.ts';
import { can, useSession } from '../../connection/session.ts';
import { useT } from '../../lib/i18n.tsx';
import { Button } from '../../ui/parts.tsx';
import { Play } from '../../ui/lucide.tsx';
import { colors } from '../../ui/theme.ts';
import { waitsForFiles } from './waiting.ts';

export function QueuedBar({ agent }: { agent: T.Agent }) {
  const t = useT();
  const session = useSession();
  const queryClient = useQueryClient();
  const start = useMutation({
    mutationFn: () => api.startQueued(agent.ref),
    onSuccess: (now) => {
      // One already on its way answers with little more than its name.
      if (now?.state) queryClient.setQueryData<T.Agent[]>(['agents'], (all) => all?.map((a) => (a.ref === now.ref ? now : a)));
    },
    onError: (err) => {
      // It left the queue by itself meanwhile, which the list will say.
      if (!(err instanceof ApiError && err.status === 404)) Alert.alert(t('web.phone.couldntStart', { agent: agent.title || agent.name }), err.message);
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['agents'] }),
  });
  return (
    <View style={styles.bar} testID="queued">
      <View style={styles.what}>
        <Text style={styles.title}>{t('agent.status.queued', { n: agent.queuePosition || 1 })}</Text>
        {agent.waiting ? <Text style={styles.why}>{agent.waiting}</Text> : null}
      </View>
      {waitsForFiles(agent) && can(session, 'chat') && <Button label={t('mobile.chat.startNow')} icon={Play} kind="secondary" busy={start.isPending} onPress={() => start.mutate()} />}
    </View>
  );
}

const styles = StyleSheet.create({
  bar: { flexDirection: 'row', alignItems: 'center', gap: 10, padding: 12, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: colors.lineStrong, backgroundColor: colors.overlay },
  what: { flex: 1, minWidth: 0, gap: 2 },
  title: { color: colors.secondary, fontSize: 13, fontWeight: '600' },
  why: { color: colors.muted, fontSize: 13, lineHeight: 18 },
});
