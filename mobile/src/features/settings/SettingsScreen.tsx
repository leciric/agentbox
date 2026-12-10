// This phone: the AgentBox it's paired with, what its scopes let it do (set
// on the computer, under Settings, Phone), its notifications, and
// unpairing, which revokes it in AgentBox too.
import { ArrowLeftRight, Check, Minus, Unplug } from '../../ui/lucide.tsx';
import { Alert, ScrollView, StyleSheet, Text, View } from 'react-native';
import { isPlainHTTP } from '../../connection/pairing.ts';
import { forget, unpair, useSession } from '../../connection/session.ts';
import { useT } from '../../lib/i18n.tsx';
import { Button, Note, ScreenHeader } from '../../ui/parts.tsx';
import { colors, mono } from '../../ui/theme.ts';
import { PushSettings } from './PushSettings.tsx';

const scopes = ['read', 'chat', 'answer', 'todos', 'merge'] as const;

export function SettingsScreen() {
  const t = useT();
  const session = useSession();
  if (!session) return null;
  return (
    <View style={styles.root}>
      <ScreenHeader title={t('mobile.settings.title')} />
      <ScrollView contentContainerStyle={styles.content}>
        <Text style={styles.body}>{t.rich('web.phone.pairedAs', { name: <Text style={{ color: colors.secondary }}>{session.phone.name}</Text> })}</Text>
        {session.hub ? (
          <Text style={styles.body}>{t('mobile.hub.through', { name: session.hub.name, host: new URL(session.hub.url).host })}</Text>
        ) : (
          <Text style={[mono, styles.origin]}>{session.origin}</Text>
        )}
        {isPlainHTTP(session.origin) && <Note>{t('web.pair.plainHTTP')}</Note>}
        <Text style={styles.label}>{t('mobile.settings.scopes')}</Text>
        {scopes.map((scope) => {
          const on = !!session.phone.scopes?.includes(scope);
          return (
            <View key={scope} style={styles.scope} accessible accessibilityLabel={`${t(`mobile.scope.${scope}`)}: ${t(on ? 'mobile.a11y.scopeOn' : 'mobile.a11y.scopeOff')}`}>
              {on ? <Check size={16} color={colors.emerald} strokeWidth={2.4} /> : <Minus size={16} color={colors.faint} />}
              <Text style={[styles.scopeText, !on && { color: colors.subtle }]}>{t(`mobile.scope.${scope}`)}</Text>
            </View>
          );
        })}
        <Text style={styles.small}>{t('mobile.settings.scopesHint')}</Text>
        <Text style={styles.label}>{t('mobile.settings.notifications')}</Text>
        <PushSettings />
        {session.hub && (
          <Button kind="secondary" label={t('mobile.hub.switch')} icon={ArrowLeftRight} style={{ marginTop: 16 }} onPress={() => void forget()} />
        )}
        <Button
          kind="danger"
          label={session.hub ? t('mobile.hub.signOutHere') : t('web.phone.unpair')}
          icon={Unplug}
          style={{ marginTop: 16 }}
          onPress={() =>
            Alert.alert(session.hub ? t('mobile.hub.signOutHere') : t('web.phone.unpair'), session.hub ? t('mobile.hub.signOutBody', { name: session.hub.name }) : t('mobile.settings.unpairBody'), [
              { text: t('common.cancel'), style: 'cancel' },
              { text: session.hub ? t('mobile.hub.signOutHere') : t('web.phone.unpair'), style: 'destructive', onPress: () => void unpair() },
            ])
          }
        />
      </ScrollView>
    </View>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: colors.bg },
  content: { padding: 18, gap: 10 },
  body: { color: colors.muted, fontSize: 14 },
  origin: { color: colors.subtle, fontSize: 12 },
  label: { color: colors.faint, fontSize: 11, fontWeight: '700', textTransform: 'uppercase', letterSpacing: 1.3, marginTop: 14 },
  scope: { flexDirection: 'row', gap: 10, alignItems: 'center' },
  scopeText: { color: colors.primary, fontSize: 14 },
  small: { color: colors.subtle, fontSize: 12.5, lineHeight: 18 },
});
