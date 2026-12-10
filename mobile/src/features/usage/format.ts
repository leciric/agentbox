// Numbers for the usage screen, as the desktop's Tokens tab says them
// (renderer/lib/tokens.ts, which Metro doesn't watch, so these are copies).
import { formatNumber } from '../../shared/i18n.ts';

const fixed = (n: number, digits: number) => formatNumber(n, { minimumFractionDigits: digits, maximumFractionDigits: digits, useGrouping: false });

export function humanTokens(n: number): string {
  if (n >= 1e9) return `${fixed(n / 1e9, 2)}B`;
  if (n >= 1e6) return `${fixed(n / 1e6, 1)}M`;
  if (n >= 1e3) return `${fixed(n / 1e3, 1)}K`;
  return String(n);
}

// usd is the AI tool's estimate at API prices, a way to compare, never a bill.
export function usd(v: number): string {
  if (!v) return '—';
  if (v < 0.01) return '<$0.01';
  if (v >= 1000) return `$${fixed(v / 1000, 1)}K`;
  return `$${fixed(v, 2)}`;
}

// share is a fraction as a percentage, never "0%" for something that happened.
export function share(part: number, whole: number): string {
  if (!whole || !part) return '0%';
  const pct = (part / whole) * 100;
  if (pct < 1) return '<1%';
  if (pct > 99 && pct < 100) return `${formatNumber(Math.floor(pct * 10) / 10)}%`;
  return `${Math.round(pct)}%`;
}

// windowNow is a limit window as it stands: its share used, or null once it
// has reset since the reading.
export function windowNow(w: { utilization: number; resetsAt: string }, now = Date.now()): number | null {
  const resets = Date.parse(w.resetsAt);
  if (Number.isFinite(resets) && resets > 0 && resets <= now) return null;
  return w.utilization;
}

export function limitTone(fraction: number | null): 'ok' | 'warn' | 'high' {
  if (fraction === null) return 'ok';
  if (fraction > 0.85) return 'high';
  if (fraction > 0.65) return 'warn';
  return 'ok';
}

export const periods = [
  { id: '5h', label: 'vm.tokens.period.5h', since: '5h' },
  { id: '24h', label: 'vm.tokens.period.24h', since: '24h' },
  { id: '7d', label: 'vm.tokens.period.7d', since: '7d' },
  { id: '30d', label: 'vm.tokens.period.30d', since: '30d' },
] as const;
