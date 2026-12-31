// This phone: the computers it reaches (the one it's on, and the AgentBox
// Connect account's others to switch to, as the desktop app's Settings →
// Computers lists them), what its scopes let it do (set on the computer,
// under Settings → Computers), its notifications, and unpairing, which
// revokes it in AgentBox too.
import { ArrowLeftRight, Check, LogOut, Minus, Monitor, Unplug } from '../../ui/lucide.tsx';
import { Alert, ScrollView, StyleSheet, Text, View } from 'react-native';
import { isPlainHTTP } from '../../connection/pairing.ts';
import { signOut } from '../../connection/connectSession.ts';
import { leave, unpair, useSession, type Session } from '../../connection/session.ts';
import { ConnectMachines } from '../pairing/ConnectMachines.tsx';
import { useT } from '../../lib/i18n.tsx';
import { Button, Note, ScreenHeader } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { UpdateSettings } from '../updates/UpdateSettings.tsx';
import { PrivacyLink } from './PrivacyLink.tsx';
import { PushSettings } from './PushSettings.tsx';

const scopes = ['read', 'chat', 'answer', 'todos', 'merge', 'agents'] as const;

export function SettingsScreen() {
  const t = useT();
  const session = useSession();
  if (!session) return null;
  return (
    <View style={styles.root}>
      <ScreenHeader title={t('mobile.settings.title')} />
      <ScrollView contentContainerStyle={styles.content}>
        <Text style={styles.body}>{t.rich('web.phone.pairedAs', { name: <Text style={{ color: colors.secondary }}>{session.phone.name}</Text> })}</Text>
        <Text style={styles.label}>{t('computers.title')}</Text>
        <CurrentComputer session={session} />
        {session.route && isPlainHTTP(session.route.url) && <Note>{t('web.pair.plainHTTP')}</Note>}
        {/* The account's other computers, each a tap away; signed out, the
            way to add them. */}
        <ConnectMachines current={session.connect?.machine} />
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
        <Text style={styles.label}>{t('mobile.updates.title')}</Text>
        <UpdateSettings />
        <PrivacyLink />
        {session.connect && (
          <Button kind="secondary" label={t('mobile.computers.pair')} icon={ArrowLeftRight} style={{ marginTop: 16 }} onPress={() => void leave()} />
        )}
        {/* Through Connect, unpairing one computer would only last until
            the next list of computers connects to it again: the way out is
            signing out of the account, which removes the phone from all. */}
        <Button
          kind="danger"
          label={session.connect ? t('mobile.connect.signOut') : t('web.phone.unpair')}
          icon={session.connect ? LogOut : Unplug}
          style={{ marginTop: 16 }}
          onPress={() =>
            Alert.alert(session.connect ? t('mobile.connect.signOut') : t('web.phone.unpair'), session.connect ? t('mobile.connect.signOutBody') : t('mobile.settings.unpairBody'), [
              { text: t('common.cancel'), style: 'cancel' },
              {
                text: session.connect ? t('mobile.connect.signOut') : t('web.phone.unpair'),
                style: 'destructive',
                onPress: () => void (session.connect ? signOut().then(leave) : unpair()),
              },
            ])
          }
        />
      </ScrollView>
    </View>
  );
}

function hostOf(origin: string): string {
  try {
    return new URL(origin).host;
  } catch {
    return origin;
  }
}

// CurrentComputer is the computer this phone is on: its name, and the route
// its supervisor picked, only as a detail (the route is the app's to pick).
function CurrentComputer({ session }: { session: Session }) {
  const t = useT();
  return (
    <View style={styles.computer} testID="current-computer">
      <Monitor size={18} color={session.route ? colors.emerald : colors.subtle} />
      <View style={styles.computerText}>
        <Text style={styles.computerName} numberOfLines={1}>
          {session.name || hostOf(session.origin)}
        </Text>
        <Text style={styles.small} numberOfLines={1} testID="settings-route">
          {session.route
            ? t('computers.reachedOver', { route: t(`computers.route.${session.route.kind}`), host: hostOf(session.route.url) })
            : t('computers.lookingForRoute', { name: session.name })}
        </Text>
      </View>
      <Text style={styles.badge}>{t('mobile.computers.current')}</Text>
    </View>
  );
}

const styles = StyleSheet.create({
  computer: { flexDirection: 'row', alignItems: 'center', gap: 12, padding: 14, borderRadius: 14, backgroundColor: colors.surface, borderColor: colors.lineStrong, borderWidth: StyleSheet.hairlineWidth },
  computerText: { flex: 1, minWidth: 0, gap: 2 },
  computerName: { color: colors.title, fontSize: 15, fontWeight: '600' },
  badge: { color: colors.subtle, fontSize: 11, fontWeight: '600' },
  root: { flex: 1, backgroundColor: colors.bg },
  content: { padding: 18, gap: 10 },
  body: { color: colors.muted, fontSize: 14 },
  label: { color: colors.faint, fontSize: 11, fontWeight: '700', textTransform: 'uppercase', letterSpacing: 1.3, marginTop: 14 },
  scope: { flexDirection: 'row', gap: 10, alignItems: 'center' },
  scopeText: { color: colors.primary, fontSize: 14 },
  small: { color: colors.subtle, fontSize: 12.5, lineHeight: 18 },
});
