import type * as T from '../../shared/api';
import type { StreamState } from './device/session';

// The steps of an emulator's boot, as the panel shows them: AgentBox giving
// the agent's machine KVM and the SDK, the emulator starting its virtual
// machine, Android booting once adb reaches it, then its screen's stream.
export const bootSteps = ['prepare', 'emulator', 'android', 'screen'] as const;
export type BootStep = (typeof bootSteps)[number];

// bootStep is where a boot is, or null when nothing is booting. pending is a
// start request under way; watched, that this panel started it, so the
// screen's connecting is part of the boot rather than a reconnect.
export function bootStep({ pending, status, stream, watched }: { pending: boolean; status: Pick<T.AndroidStatus, 'running' | 'online' | 'booted'> | undefined; stream: StreamState['phase']; watched: boolean }): BootStep | null {
  if (status?.booted) return watched && stream === 'connecting' ? 'screen' : null;
  if (status?.online) return 'android';
  if (status?.running) return 'emulator';
  return pending ? 'prepare' : null;
}

// Where each step starts and ends on the progress bar: a boot takes about
// 20 seconds, most of it Android's own.
const span: Record<BootStep, [number, number]> = { prepare: [0, 0.1], emulator: [0.1, 0.3], android: [0.3, 0.92], screen: [0.92, 0.98] };
const typical = 22;

// bootProgress is how far along the bar is, 0 to 1: time since the start
// (elapsed seconds, null when it started elsewhere) moves it along within
// its step's span, never past it until the step is done.
export function bootProgress(step: BootStep, elapsed: number | null): number {
  const [from, to] = span[step];
  if (elapsed === null) return from;
  return Math.min(to, Math.max(from, elapsed / typical));
}
