// The app's version, in Settings: what the phone runs, when it last asked for
// an update, and how that went.
import { StyleSheet, Text, View } from 'react-native';
import * as Application from 'expo-application';
import { formatDateTime, useT } from '../../lib/i18n.tsx';
import { RotateCw } from '../../ui/lucide.tsx';
import { Button, Note } from '../../ui/parts.tsx';
import { colors, mono } from '../../ui/theme.ts';
import { check, restart, running, updatesOn, useUpdates } from './updates.ts';

export function UpdateSettings() {
  const t = useT();
  const { phase, ready, problem, lastChecked } = useUpdates();
  const version = `${Application.nativeApplicationVersion ?? '?'} (${Application.nativeBuildVersion ?? '?'})`;
  return (
    <View style={styles.box} testID="update-settings">
      <Row label={t('mobile.updates.version')} value={version} />
      {updatesOn && (
        <>
          <Row label={t('mobile.updates.update')} value={running.embedded ? t('mobile.updates.embedded') : running.updateId.slice(0, 8)} code={!running.embedded} />
          <Row label={t('mobile.updates.date')} value={formatDateTime(running.createdAt)} />
          {running.channel !== 'production' && <Row label={t('mobile.updates.channel')} value={running.channel} />}
          <Text style={styles.small} testID="update-checked">
            {ready ? t('mobile.updates.readyBody') : lastChecked ? t(problem ? 'mobile.updates.checkedAt' : 'mobile.updates.upToDate', { time: formatDateTime(new Date(lastChecked).toISOString()) }) : t('mobile.updates.notChecked')}
          </Text>
          {problem && (
            <Note tone={problem.kind === 'crashed' ? 'warning' : 'error'}>
              {t(`mobile.updates.problem.${problem.kind}`)}
              {problem.detail ? <Text style={mono}>{`\n${problem.detail}`}</Text> : null}
            </Note>
          )}
          {ready ? (
            <Button label={t('mobile.updates.restartNow')} icon={RotateCw} busy={phase === 'restarting'} onPress={() => void restart()} />
          ) : (
            <Button label={t('mobile.updates.check')} icon={RotateCw} kind="secondary" busy={phase !== 'idle'} onPress={() => void check(true)} />
          )}
        </>
      )}
    </View>
  );
}

const Row = ({ label, value, code }: { label: string; value: string; code?: boolean }) => (
  <View style={styles.row} accessible accessibilityLabel={`${label}: ${value}`}>
    <Text style={styles.label}>{label}</Text>
    <Text style={[styles.value, code && mono]}>{value}</Text>
  </View>
);

const styles = StyleSheet.create({
  box: { gap: 10 },
  row: { flexDirection: 'row', justifyContent: 'space-between', gap: 12 },
  label: { color: colors.muted, fontSize: 14 },
  value: { flexShrink: 1, color: colors.primary, fontSize: 14, textAlign: 'right' },
  small: { color: colors.subtle, fontSize: 12.5, lineHeight: 18 },
});
