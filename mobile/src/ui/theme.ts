// The desktop app's dark palette (desktop/src/renderer/styles.css, --ab-*),
// which the phone shares. The phone is dark only for now.
import type { StatusTone } from '../features/threads/activity.ts';
import type { PersonColor } from '../shared/people.ts';

export const colors = {
  bg: '#0b0b10',
  // The terminal's background (--ab-term-background), an agent's monitor's screen.
  screen: '#0a0a0f',
  overlay: 'rgba(24,24,27,0.95)',
  surface: 'rgba(255,255,255,0.05)',
  raised: 'rgba(255,255,255,0.065)',
  line: 'rgba(255,255,255,0.065)',
  lineStrong: 'rgba(255,255,255,0.1)',
  title: '#fafafa',
  primary: '#f4f4f5',
  secondary: '#e4e4e7',
  muted: '#a1a1aa',
  subtle: '#71717a',
  faint: '#52525b',
  brand300: '#c4b5fd',
  brand400: '#a78bfa',
  brand500: '#8b5cf6',
  brandSoft: 'rgba(139,92,246,0.15)',
  amber: '#fcd34d',
  amberSoft: 'rgba(245,158,11,0.12)',
  rose: '#fda4af',
  roseSoft: 'rgba(244,63,94,0.12)',
  emerald: '#6ee7b7',
  emeraldSoft: 'rgba(16,185,129,0.15)',
};

// A person of a shared project takes one of the session hues, by name (shared/people.ts):
// the desktop's --ab-session-* (dark) that its [data-person-color] rules use, and --ab-on-bright
// for the initials on them.
export const personColors: Record<PersonColor, string> = {
  rose: '#d58a9c',
  sky: '#7fb0d9',
  mint: '#84c4a0',
  lilac: '#b7a0dc',
  peach: '#dcaa86',
};
export const onBright = '#09090b';

// folderColor is a sidebar folder's colour: a session hue, or one of the
// names from before those, which the desktop's styles.css reads as the
// nearest; undefined for none.
const olderHues: Record<string, PersonColor> = { teal: 'sky', lemon: 'peach', lime: 'mint' };
export const folderColor = (name: string): string | undefined => (personColors as Record<string, string | undefined>)[olderHues[name] ?? name];

export const toneText: Record<StatusTone, string> = {
  urgent: colors.amber,
  error: colors.rose,
  warning: 'rgba(252,211,77,0.8)',
  live: colors.emerald,
  muted: colors.subtle,
};

export const toneDot: Record<StatusTone, string> = {
  urgent: '#fbbf24',
  error: '#fb7185',
  warning: 'rgba(252,211,77,0.8)',
  live: '#34d399',
  muted: colors.faint,
};

export const mono = { fontFamily: 'Menlo, ui-monospace, monospace' };
