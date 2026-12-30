// Signing in to AgentBox Connect (connection/connectSession.ts), above
// pairing with a QR code: one button, then the account's computers, each
// connected by itself. A computer that asks for new devices to be approved
// shows the code to approve there; one that's off says so.
import { useRouter } from 'expo-router';
import { useEffect, useState } from 'react';
import { Pressable, StyleSheet, Text, TextInput, View } from 'react-native';
import { connectTo, deleteAccount, knownServices, refresh, service as defaultService, signIn, signOut, useConnect, type MachineState } from '../../connection/connectSession.ts';
import type { Machine } from '../../connection/connect.ts';
import { leave, openMachine, phoneName } from '../../connection/session.ts';
import { useT } from '../../lib/i18n.tsx';
import { ChevronRight, LogIn, LogOut, Monitor, RotateCw, Server, Trash2 } from '../../ui/lucide.tsx';
import { Button, Note } from '../../ui/parts.tsx';
import { colors, mono } from '../../ui/theme.ts';
import { useTextHold } from '../updates/hold.ts';

// current: the computer the phone is on (Settings lists it above), left out.
export function ConnectMachines({ current }: { current?: string } = {}) {
  const { account } = useConnect();
  return account ? <Machines current={current} /> : <SignIn />;
}

// A hub is an AgentBox Connect service too, at the hub's own address: the
// phone signs in to it with the hub's sign-ins (Microsoft, GitHub), and lists
// and reaches the computers signed in to it the same way.
function SignIn() {
  const t = useT();
  const { error: viewError, deleted } = useConnect();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [hub, setHub] = useState('');
  useTextHold(hub);
  const [hubs, setHubs] = useState<string[]>([]);
  useEffect(() => {
    void knownServices().then((list) => setHubs(list.filter((s) => s !== defaultService)));
  }, []);
  const go = async (at?: string) => {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      await signIn(phoneName(), at);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <View style={styles.gap} testID="connect-sign-in">
      <Text style={styles.label}>{t('mobile.connect.title')}</Text>
      {deleted && <Note>{t('connect.deleted')}</Note>}
      <Text style={styles.body}>{t('mobile.connect.body')}</Text>
      <Button label={t('mobile.connect.signIn')} icon={LogIn} busy={busy} onPress={() => void go()} />
      {hubs.map((h) => (
        <Button key={h} kind="secondary" label={t('mobile.connect.signInTo', { host: hostOf(h) })} icon={Server} disabled={busy} onPress={() => void go(h)} />
      ))}
      <Text style={styles.small}>{t('mobile.connect.hubBody')}</Text>
      <View style={styles.row}>
        <TextInput
          value={hub}
          onChangeText={setHub}
          placeholder="https://hub.example.com"
          placeholderTextColor={colors.faint}
          autoCapitalize="none"
          autoCorrect={false}
          keyboardType="url"
          style={styles.input}
          testID="connect-hub-url"
          onSubmitEditing={() => hub.trim() && void go(hub.trim())}
        />
        <Button kind="secondary" label={t('mobile.connect.hubSignIn')} disabled={busy || !hub.trim()} onPress={() => void go(hub.trim())} />
      </View>
      {(error || viewError) && <Note tone="error">{error || viewError}</Note>}
    </View>
  );
}

function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

function Machines({ current }: { current?: string }) {
  const t = useT();
  const router = useRouter();
  const { account, machines: all, states, error } = useConnect();
  const machines = current ? all?.filter((m) => m.id !== current) : all;
  useEffect(() => {
    void refresh();
    const id = setInterval(() => void refresh(), 15_000);
    return () => clearInterval(id);
  }, []);
  if (!account) return null;
  const open = async (m: Machine, s: MachineState | undefined) => {
    if (s?.state === 'connected') {
      await openMachine(m, s.session);
      router.replace('/');
    } else if (s?.state !== 'connecting' && s?.state !== 'approval') {
      void connectTo(m);
    }
  };
  return (
    <View style={styles.gap} testID="connect-machines">
      <Text style={styles.label}>{t('mobile.connect.machines')}</Text>
      <Text style={styles.body}>{t('mobile.connect.signedInAs', { account: account.account.email || account.account.name || account.account.id })}</Text>
      {account.service !== defaultService && <Text style={styles.small}>{t('mobile.connect.onHub', { host: hostOf(account.service) })}</Text>}
      {machines === undefined && !error && <Text style={styles.small}>{t('mobile.connect.loading')}</Text>}
      {error && <Note tone="error">{error}</Note>}
      {machines?.length === 0 && <Note>{t('mobile.connect.none')}</Note>}
      {machines?.map((m) => {
        const s = states[m.id];
        return (
          <Pressable
            key={m.id}
            accessibilityRole="button"
            accessibilityLabel={m.name}
            onPress={() => void open(m, s)}
            style={({ pressed }) => [styles.machine, pressed && { opacity: 0.6 }]}
          >
            <Monitor size={18} color={s?.state === 'connected' ? colors.emerald : s?.state === 'error' ? colors.rose : colors.subtle} />
            <View style={styles.machineText}>
              <Text style={styles.machineName} numberOfLines={1}>
                {m.name}
              </Text>
              <MachineLine s={s} />
            </View>
            {s?.state === 'connected' ? <ChevronRight size={18} color={colors.subtle} /> : s?.state === 'error' || s?.state === 'offline' ? <RotateCw size={16} color={colors.subtle} /> : null}
          </Pressable>
        );
      })}
      <Button kind="secondary" label={t('mobile.connect.signOut')} icon={LogOut} onPress={() => void signOut()} />
      <DeleteAccount
        account={account.account.email || account.account.name || account.account.id}
        hub={account.service === defaultService ? undefined : hostOf(account.service)}
        onDeleted={() => void (current && leave())}
      />
    </View>
  );
}

// DeleteAccount deletes the whole account, not only this phone's sign-in: it
// says what goes and what stays, then hands over to the service's page, which
// has the person sign in anew and confirm. A hub's accounts are its admin's.
function DeleteAccount({ account, hub, onDeleted }: { account: string; hub?: string; onDeleted: () => void }) {
  const t = useT();
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  if (hub) return <Text style={styles.small}>{t('connect.deleteOnHub', { host: hub })}</Text>;
  if (!asking) return <Button kind="danger" label={t('connect.delete')} icon={Trash2} onPress={() => setAsking(true)} />;
  const go = async () => {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const out = await deleteAccount();
      if (out === 'deleted') onDeleted();
      if (out === 'unsupported') setError(t('connect.deleteOld'));
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <View style={styles.confirm} testID="connect-delete">
      <Text style={styles.machineName}>{t('connect.deleteTitle')}</Text>
      <Text style={styles.body}>{t('connect.deleteBody', { account })}</Text>
      <Text style={styles.label}>{t('connect.deleteGone')}</Text>
      <Text style={styles.body}>{t('connect.deleteGoneBody')}</Text>
      <Text style={styles.label}>{t('connect.deleteStays')}</Text>
      <Text style={styles.body}>{t('connect.deleteStaysBody')}</Text>
      <Text style={styles.body}>{t('connect.deleteNext')}</Text>
      {error && <Note tone="error">{error}</Note>}
      <Button kind="danger" label={t('connect.deleteContinue')} icon={Trash2} busy={busy} onPress={() => void go()} />
      <Button kind="secondary" label={t('common.cancel')} disabled={busy} onPress={() => setAsking(false)} />
    </View>
  );
}

function MachineLine({ s }: { s: MachineState | undefined }) {
  const t = useT();
  switch (s?.state) {
    case 'connected':
      return <Text style={styles.small}>{t('mobile.connect.connected')}</Text>;
    case 'approval':
      return (
        <Text style={[styles.small, { color: colors.amber }]}>
          {t.rich('mobile.connect.approve', { code: <Text style={[mono, { color: colors.title, fontSize: 13 }]}>{s.code}</Text> })}
        </Text>
      );
    case 'offline':
      return <Text style={styles.small}>{t('mobile.connect.offline')}</Text>;
    case 'error':
      return (
        <Text style={[styles.small, { color: colors.rose }]} numberOfLines={3}>
          {s.message}
        </Text>
      );
    default:
      return <Text style={styles.small}>{t('mobile.connect.connecting')}</Text>;
  }
}

const styles = StyleSheet.create({
  gap: { gap: 10 },
  confirm: { gap: 10, padding: 14, borderRadius: 14, backgroundColor: colors.surface, borderColor: colors.lineStrong, borderWidth: StyleSheet.hairlineWidth },
  label: { color: colors.subtle, fontSize: 12, fontWeight: '600', textTransform: 'uppercase', letterSpacing: 1 },
  body: { color: colors.muted, fontSize: 14, lineHeight: 21 },
  small: { color: colors.subtle, fontSize: 12, lineHeight: 17 },
  machine: { flexDirection: 'row', alignItems: 'center', gap: 12, padding: 14, borderRadius: 14, backgroundColor: colors.surface, borderColor: colors.lineStrong, borderWidth: StyleSheet.hairlineWidth },
  machineText: { flex: 1, minWidth: 0, gap: 2 },
  machineName: { color: colors.title, fontSize: 15, fontWeight: '600' },
  row: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  input: { flex: 1, minWidth: 0, color: colors.primary, backgroundColor: colors.surface, borderColor: colors.lineStrong, borderWidth: StyleSheet.hairlineWidth, borderRadius: 12, paddingHorizontal: 12, paddingVertical: 10, fontSize: 14 },
});
