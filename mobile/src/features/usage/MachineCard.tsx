// The VM's memory and CPU now, where the memory goes, and the agents holding
// the most, each opening its chat: the paired phone's web page's MachineCard
// (desktop/src/renderer/web/PhoneUsage.tsx), read only. It measures again
// every ten seconds while the screen is open.
import { useQuery } from '@tanstack/react-query';
import { useIsFocused, useRouter } from 'expo-router';
import { ActivityIndicator, Pressable, StyleSheet, Text, View } from 'react-native';
import { api, onceRefused, refusedHere } from '../../connection/api.ts';
import { formatNumber, useT } from '../../lib/i18n.tsx';
import type * as T from '../../shared/api.ts';
import { humanBytes, memoryGoes, type MemoryRow } from '../../shared/machine.ts';
import { Note } from '../../ui/parts.tsx';
import { colors, mono, personColors } from '../../ui/theme.ts';
import { chatPath } from '../home/HomeScreen.tsx';
import { barWidth, loadTone, machineAgents } from './machine.ts';

const every = 10_000;
const tones = { ok: colors.brand400, warn: colors.amber, high: colors.rose } as const;
const swatches: Record<MemoryRow['key'], string> = { agents: colors.brand400, leads: personColors.sky, agentbox: personColors.mint, zram: colors.amber, kernel: colors.subtle };
const whole = (n: number) => formatNumber(n, { maximumFractionDigits: 0 });

export function MachineCard() {
  const t = useT();
  const watching = useIsFocused();
  // An AgentBox server has no VM: its agents' pods are the pool's to show.
  const version = useQuery({ queryKey: ['version'], queryFn: api.version, staleTime: Infinity, retry: onceRefused });
  const server = version.data?.server;
  const options = { enabled: !version.isPending && !server, retry: onceRefused, refetchInterval: (q: { state: { error: Error | null } }) => (watching && !refusedHere(q.state.error) ? every : false) };
  const memory = useQuery({ queryKey: ['memoryUsage'], queryFn: api.memoryUsage, ...options });
  const cpu = useQuery({ queryKey: ['cpuUsage'], queryFn: api.cpuUsage, ...options });
  const error = (!memory.data && memory.error) || (!cpu.data && cpu.error) || undefined;
  return (
    <View style={{ gap: 12 }} testID="machine">
      <Text style={styles.sectionTitle}>{t('web.phone.usageMachine')}</Text>
      {server ? (
        <Note>{t('server.reason', { pool: server.pool })}</Note>
      ) : error && refusedHere(error) ? (
        <Note>{t('mobile.tooOld')}</Note>
      ) : (
        <View style={styles.card}>
          {error && <Note tone="error">{error.message}</Note>}
          {!error && (!memory.data || !cpu.data) && <ActivityIndicator color={colors.muted} />}
          {memory.data && memory.data.hostTotal > 0 && (
            <Meter label={t('shell.machine.vmMemory')} value={t('shell.top.usedOf', { used: humanBytes(memory.data.used), size: humanBytes(memory.data.hostTotal) })} share={memory.data.used / memory.data.hostTotal} />
          )}
          {cpu.data && cpu.data.hostCores > 0 && <Meter label={t('web.phone.usageCpu')} value={t('shell.top.cpuOf', { percent: whole(cpu.data.hostCPU), count: cpu.data.hostCores })} share={cpu.data.hostCPU / 100} />}
          {memory.data && <MemoryGoes usage={memory.data} />}
          {memory.data && <Agents memory={memory.data} cpu={cpu.data} />}
        </View>
      )}
    </View>
  );
}

function Meter({ label, value, share }: { label: string; value: string; share: number }) {
  return (
    <View style={{ gap: 5 }} accessible accessibilityLabel={`${label}, ${value}`}>
      <View style={styles.between}>
        <Text style={styles.label}>{label}</Text>
        <Text style={styles.value}>{value}</Text>
      </View>
      <View style={styles.bar}>
        <View style={{ width: barWidth(share), height: '100%', borderRadius: 3, backgroundColor: tones[loadTone(share)] }} />
      </View>
    </View>
  );
}

// MemoryGoes is where the VM's used memory goes, and the agents' file cache
// after it, apart: it isn't counted as used.
function MemoryGoes({ usage }: { usage: T.MemoryUsage }) {
  const t = useT();
  const rows = memoryGoes(usage);
  if (!rows.length) return null;
  return (
    <View style={{ gap: 7 }}>
      <Text style={styles.heading}>{t('shell.machine.memoryGoes')}</Text>
      <View style={[styles.bar, { flexDirection: 'row' }]}>
        {rows.map((r) => (
          <View key={r.key} style={{ flexGrow: Math.max(r.bytes, 0), flexBasis: 0, backgroundColor: swatches[r.key] }} />
        ))}
      </View>
      {rows.map((r) => (
        <View key={r.key} style={styles.goes}>
          <View style={[styles.swatch, { backgroundColor: swatches[r.key] }]} />
          <Text style={[styles.label, { flex: 1 }]} numberOfLines={1}>
            {t(r.label)}
          </Text>
          <Text style={styles.bytes}>{humanBytes(r.bytes)}</Text>
        </View>
      ))}
      <View style={styles.goes}>
        <Text style={[styles.label, { flex: 1 }]} numberOfLines={1}>
          + {t('shell.machine.memoryGoesCache')}
        </Text>
        <Text style={styles.bytes}>{humanBytes(usage.fileCache)}</Text>
      </View>
    </View>
  );
}

function Agents({ memory, cpu }: { memory: T.MemoryUsage; cpu: T.CPUUsage | undefined }) {
  const t = useT();
  const router = useRouter();
  const rows = machineAgents(memory, cpu);
  if (!rows.length) return null;
  return (
    <View style={styles.agents}>
      <Text style={styles.heading}>{t('web.phone.usageByAgent')}</Text>
      {rows.map((a) => (
        <Pressable key={a.ref} onPress={() => router.push(chatPath(a.ref))} accessibilityRole="button" style={({ pressed }) => [styles.agent, pressed && { backgroundColor: colors.raised }]}>
          <View style={styles.agentText}>
            <Text numberOfLines={1} style={styles.agentName}>
              {a.title}
            </Text>
            <Text numberOfLines={1} style={styles.agentSub}>
              {a.ref}
              {a.paused ? ` · ${t('shell.top.paused')}` : ''}
            </Text>
          </View>
          <View style={{ alignItems: 'flex-end' }}>
            <Text style={styles.value}>{humanBytes(a.memory)}</Text>
            {a.cpu !== undefined && <Text style={styles.bytes}>{whole(a.cpu)}%</Text>}
          </View>
        </Pressable>
      ))}
      <View style={styles.between}>
        <Text style={styles.label}>{t('shell.machine.everythingElse')}</Text>
        <Text style={styles.bytes}>{humanBytes(memory.otherUsed)}</Text>
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  sectionTitle: { color: colors.faint, fontSize: 11, fontWeight: '700', textTransform: 'uppercase', letterSpacing: 1.3 },
  card: { gap: 16, borderRadius: 16, padding: 14, backgroundColor: colors.surface },
  between: { flexDirection: 'row', justifyContent: 'space-between', gap: 8 },
  heading: { color: colors.subtle, fontSize: 12, fontWeight: '600' },
  label: { color: colors.muted, fontSize: 12 },
  value: { color: colors.secondary, fontSize: 12, fontVariant: ['tabular-nums'] },
  bytes: { color: colors.subtle, fontSize: 12, fontVariant: ['tabular-nums'] },
  bar: { height: 6, borderRadius: 3, overflow: 'hidden', backgroundColor: colors.raised },
  goes: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  swatch: { width: 7, height: 7, borderRadius: 4 },
  agents: { gap: 4, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: colors.line, paddingTop: 12 },
  agent: { flexDirection: 'row', alignItems: 'center', gap: 12, minHeight: 44, borderRadius: 10, marginHorizontal: -6, paddingHorizontal: 6, paddingVertical: 4 },
  agentText: { flex: 1, minWidth: 0, gap: 1 },
  agentName: { color: colors.primary, fontSize: 14 },
  agentSub: { ...mono, color: colors.subtle, fontSize: 11 },
});
