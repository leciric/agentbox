// Signing in through the hub (connection/hub.ts), above pairing with a QR
// code: the hub's address and the in-app browser, then a list of the
// account's machines to reach. Nothing here is special to a demo account: App
// Review's signs in the same way, and its list has one machine.
import { useQuery } from '@tanstack/react-query';
import { useRouter } from 'expo-router';
import { ChevronRight, LogIn, LogOut, Monitor } from '../../ui/lucide.tsx';
import { useState } from 'react';
import { Pressable, StyleSheet, Text, TextInput, View } from 'react-native';
import { lastHub, machines, signIn, signOut, useHub } from '../../connection/hubSession.ts';
import { connectThroughHub } from '../../connection/session.ts';
import type { Machine } from '../../connection/hub.ts';
import { useT } from '../../lib/i18n.tsx';
import { Button, Note } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';

export function HubConnect() {
  const hub = useHub();
  return hub ? <Machines /> : <HubSignIn />;
}

function HubSignIn() {
  const t = useT();
  const [address, setAddress] = useState(lastHub());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const go = async () => {
    if (busy || !address.trim()) return;
    setBusy(true);
    setError(undefined);
    try {
      await signIn(address);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <View style={styles.gap} testID="hub-sign-in">
      <Text style={styles.label}>{t('mobile.hub.title')}</Text>
      <Text style={styles.body}>{t('mobile.hub.body')}</Text>
      <TextInput
        value={address}
        onChangeText={(text) => {
          setAddress(text);
          setError(undefined);
        }}
        placeholder="hub.example.com"
        placeholderTextColor={colors.faint}
        autoCapitalize="none"
        autoCorrect={false}
        keyboardType="url"
        style={styles.input}
        onSubmitEditing={() => void go()}
        accessibilityLabel={t('mobile.hub.address')}
      />
      <Button label={t('mobile.hub.signIn')} icon={LogIn} busy={busy} disabled={!address.trim()} onPress={() => void go()} />
      {error && <Note tone="error">{error}</Note>}
    </View>
  );
}

function Machines() {
  const t = useT();
  const router = useRouter();
  const hub = useHub();
  const list = useQuery({ queryKey: ['hub-machines', hub?.url, hub?.token], queryFn: machines, retry: false, refetchInterval: 10_000 });
  const [opening, setOpening] = useState<string>();
  const [error, setError] = useState<string>();
  if (!hub) return null;
  const open = async (m: Machine) => {
    setOpening(m.id);
    setError(undefined);
    try {
      await connectThroughHub(hub, m);
      router.replace('/');
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setOpening(undefined);
    }
  };
  const host = new URL(hub.url).host;
  return (
    <View style={styles.gap} testID="hub-machines">
      <Text style={styles.label}>{t('mobile.hub.machines')}</Text>
      <Text style={styles.body}>{t('mobile.hub.signedInAs', { account: hub.user.email || hub.user.name || hub.user.id, host })}</Text>
      {list.isPending && <Text style={styles.small}>{t('mobile.hub.loading')}</Text>}
      {list.error && <Note tone="error">{list.error.message}</Note>}
      {list.data?.length === 0 && <Note>{t('mobile.hub.none', { host })}</Note>}
      {list.data?.map((m) => (
        <Pressable
          key={m.id}
          accessibilityRole="button"
          accessibilityLabel={m.name}
          disabled={!!opening}
          onPress={() => void open(m)}
          style={({ pressed }) => [styles.machine, (pressed || opening === m.id) && { opacity: 0.6 }]}
        >
          <Monitor size={18} color={m.online ? colors.emerald : colors.subtle} />
          <View style={styles.machineText}>
            <Text style={styles.machineName} numberOfLines={1}>
              {m.name}
            </Text>
            <Text style={styles.small} numberOfLines={1}>
              {m.online ? t('mobile.hub.online') : t('mobile.hub.offline')}
              {m.hostname ? ` · ${m.hostname}` : ''}
            </Text>
          </View>
          <ChevronRight size={18} color={colors.subtle} />
        </Pressable>
      ))}
      {error && <Note tone="error">{error}</Note>}
      <Button kind="secondary" label={t('mobile.hub.signOut')} icon={LogOut} onPress={() => void signOut()} />
    </View>
  );
}

const styles = StyleSheet.create({
  gap: { gap: 10 },
  label: { color: colors.subtle, fontSize: 12, fontWeight: '600', textTransform: 'uppercase', letterSpacing: 1 },
  body: { color: colors.muted, fontSize: 14, lineHeight: 21 },
  small: { color: colors.subtle, fontSize: 12, lineHeight: 17 },
  input: { color: colors.primary, backgroundColor: colors.surface, borderColor: colors.lineStrong, borderWidth: StyleSheet.hairlineWidth, borderRadius: 12, paddingHorizontal: 12, paddingVertical: 10, fontSize: 14 },
  machine: { flexDirection: 'row', alignItems: 'center', gap: 12, padding: 14, borderRadius: 14, backgroundColor: colors.surface, borderColor: colors.lineStrong, borderWidth: StyleSheet.hairlineWidth },
  machineText: { flex: 1, minWidth: 0, gap: 2 },
  machineName: { color: colors.title, fontSize: 15, fontWeight: '600' },
});
