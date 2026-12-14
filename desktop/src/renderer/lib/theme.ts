// AgentBox wearing the theme of the desktop it runs on, and being light or
// dark.
//
// The daemon is the half that can read the desktop's theme — it runs on the
// host, beside the user's Omarchy configuration — so it reports one small
// palette over /v1/theme, along with the appearance setting, and publishes an
// event when either changes. Everything this file does is turn that into the
// custom properties styles.css reaches every colour through: the accent's four
// shades and its washes, and one attribute on <html> that says which way round
// the window is. Nothing else in the app knows a theme exists.
import { useQuery } from '@tanstack/react-query';
import { useEffect, useSyncExternalStore } from 'react';
import type * as T from '../../shared/api';
import { api } from './api.ts';
import { pageTheme, type PageTheme } from './rich.ts';

// The properties styles.css declares defaults for. Setting one here overrides
// that default for the whole window; clearing it puts AgentBox's own back.
const properties = ['--ab-brand-100', '--ab-brand-200', '--ab-brand-300', '--ab-brand-400', '--ab-brand-500', '--ab-brand-600', '--ab-brand-700', '--ab-on-brand', '--ab-ink', '--ab-wash-near', '--ab-wash-far', '--ab-selection', '--ab-brand-mid', '--ab-brand-deep', '--ab-brand-far'] as const;

type Rgb = [number, number, number];

function parse(hex: string): Rgb | null {
  const match = /^#([0-9a-f]{6})$/i.exec(hex.trim());
  if (!match) return null;
  const n = Number.parseInt(match[1], 16);
  return [(n >> 16) & 0xff, (n >> 8) & 0xff, n & 0xff];
}

const hex = ([r, g, b]: Rgb) => `#${[r, g, b].map((c) => Math.round(Math.min(255, Math.max(0, c))).toString(16).padStart(2, '0')).join('')}`;

// mix moves a colour towards another by amount, 0 to 1. The app needs four
// shades of one accent and a theme supplies one, so the other three are mixed
// here rather than asked of the theme: a palette small enough to be honest
// about is worth more than four colours a theme may not have thought about.
const mix = (from: Rgb, to: Rgb, amount: number): Rgb => [0, 1, 2].map((i) => from[i] + (to[i] - from[i]) * amount) as Rgb;

const alpha = ([r, g, b]: Rgb, a: number) => `rgb(${r} ${g} ${b} / ${a})`;

const white: Rgb = [255, 255, 255];
const black: Rgb = [0, 0, 0];
const nearBlack: Rgb = [9, 9, 11];

// contrast is WCAG's contrast ratio between two colours, 1 to 21.
export function contrast(a: Rgb, b: Rgb): number {
  const lum = (c: Rgb) => {
    const [r, g, b] = c.map((v) => {
      const s = v / 255;
      return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

// readable is c moved towards toward until it reads 4.5:1 on background, the
// bar styles.css holds every text role to: a theme's accent is whatever its
// author liked, and the shades of it the app sets text in have to be legible
// on the window whatever it is.
function readable(c: Rgb, background: Rgb, toward: Rgb): Rgb {
  for (let amount = 0; amount < 1; amount += 0.05) {
    const next = mix(c, toward, amount);
    if (contrast(next, background) >= 4.5) return next;
  }
  return toward;
}

// Mode is which way round the window is painted. It is not the same question
// as which theme the accent comes from: the app can be light while following a
// light Omarchy theme, or light because someone said so and the desktop is
// dark.
export type Mode = 'dark' | 'light';

// A host palette carries its own mode. Without one, Follow desktop listens
// to the operating system. Explicit choices always win.
export function modeOf(theme: T.Theme | undefined, system: Mode = 'dark'): Mode {
  if (theme?.appearance === 'follow' && !theme.available) return system;
  if (theme?.appearance === 'light' || theme?.appearance === 'dark') return theme.appearance;
  return worn(theme) && theme?.mode === 'light' ? 'light' : 'dark';
}

// Look is the mode, or a theme AgentBox carries itself and colours more of the
// window for than an accent: Dracula and Deep Ocean (Material Theme's high
// contrast one), whose other hues styles.css keys on data-appearance="dracula"
// and "deep-ocean". The parts built in JavaScript (code blocks, the terminal)
// pick their colours by look, since each is dark but not AgentBox's dark.
type Carried = 'dracula' | 'deep-ocean';
export type Look = Mode | Carried;

const carried = (appearance: string | undefined): appearance is Carried => appearance === 'dracula' || appearance === 'deep-ocean';

export function lookOf(theme: T.Theme | undefined, system?: Mode): Look {
  const appearance = theme?.appearance;
  return carried(appearance) ? appearance : modeOf(theme, system);
}

// worn says the palette the daemon reported is what the app should wear: the
// host's, when the setting is "follow" and there is a theme to follow, or a
// carried theme's (Dracula, Deep Ocean), which the daemon reports in its place
// when that is chosen.
const worn = (theme: T.Theme | undefined): boolean => carried(theme?.appearance) || (theme?.appearance === 'follow' && theme.available === true);

// palette is the properties a theme resolves to, or null when it resolves to
// nothing usable — an accent that isn't a colour, or a theme that isn't being
// worn. A null is AgentBox's own accent, which is what the stylesheet has,
// in whichever mode the window is in.
export function palette(theme: T.Theme | undefined): Record<string, string> | null {
  if (!worn(theme) || !theme) return null;
  const accent = parse(theme.accent);
  if (!accent) return null;

  // The window's own background, a shade further from the text than the theme
  // puts it so panels still lift off it — deeper under a dark theme, paler
  // under a light one.
  const light = theme.mode === 'light';
  const background = parse(theme.background);
  const ground = background ? mix(background, light ? white : black, 0.35) : null;
  const ink = ground ? hex(ground) : null;

  // The shades text is set in run towards the text's own end — paler on a
  // dark window, deeper on a light one — and then as far again as legibility
  // needs. Styles.css's own window stands in when the theme gives none.
  const behind = ground ?? (light ? ([0xff, 0xff, 0xff] as Rgb) : ([0x0e, 0x0e, 0x10] as Rgb));
  const text = light ? black : white;
  const shade = (amount: number) => hex(readable(mix(accent, text, amount), behind, text));

  return {
    '--ab-brand-100': shade(0.7),
    '--ab-brand-200': shade(0.5),
    '--ab-brand-300': shade(0.35),
    '--ab-brand-400': shade(0.18),
    '--ab-brand-500': hex(accent),
    '--ab-brand-600': hex(mix(accent, black, 0.18)),
    '--ab-brand-700': hex(mix(accent, black, 0.32)),
    // White on the accent when it reads there, else whichever of white and
    // the near-black of a bright fill reads better.
    '--ab-on-brand': contrast(white, accent) >= 4.5 || contrast(white, accent) >= contrast(nearBlack, accent) ? '#ffffff' : hex(nearBlack),
    ...(ink ? { '--ab-ink': ink } : {}),
    '--ab-wash-near': alpha(accent, light ? 0.06 : 0.08),
    '--ab-wash-far': alpha(mix(accent, light ? black : white, 0.3), light ? 0.04 : 0.035),
    '--ab-selection': alpha(accent, light ? 0.28 : 0.35),
    // The companion hues AgentBox's gradients run through — its wordmark, its
    // primary button, the tiles. A theme names one accent, and a gradient
    // left running through two unrelated hues would be AgentBox's palette
    // wearing a theme's badge, so these are shades of the accent too.
    '--ab-brand-mid': hex(mix(accent, black, 0.28)),
    '--ab-brand-deep': hex(mix(accent, black, 0.42)),
    '--ab-brand-far': hex(mix(accent, white, 0.4)),
  };
}

// Where the mode is remembered between windows. The daemon owns the setting,
// but the app has to paint before it can ask: without this the window opens
// dark and turns over a moment later, and in a browser the sign-in page — which
// runs before there is an environment to ask at all — would always be dark.
const remembered = 'agentbox.appearance';

// restoreMode paints the window in the look it was last in, before anything
// renders. Call it once, from the entry point, above createRoot.
export function restoreMode(): void {
  try {
    const last = localStorage.getItem(remembered) ?? undefined;
    if (last === 'light' || carried(last)) setLook(last);
  } catch {
    // A browser that refuses storage: the window opens dark, as it always did.
  }
}

// setLook is the one place the window turns over: the attribute styles.css
// keys its light, Dracula and Deep Ocean blocks on, the colour the phone paints
// its chrome in, and the listeners below for the parts built in JavaScript rather than in
// CSS.
function setLook(next: Look): void {
  const root = document.documentElement;
  if (next === 'dark') root.removeAttribute('data-appearance');
  else root.setAttribute('data-appearance', next);
  // The web app is installable, and the browser paints its chrome from this.
  // index.html has no such tag; web.html does.
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute('content', getComputedStyle(root).getPropertyValue('--ab-ink').trim());
  if (next === look) return;
  look = next;
  mode = next === 'light' ? 'light' : 'dark';
  for (const listener of listeners) listener();
}

// The mode is not only a class of CSS: the terminal is a canvas and the chat's
// syntax highlighting is a set of inline colours, and both are built in
// JavaScript from a palette rather than from a utility. They subscribe here
// and rebuild themselves when the window turns over, which includes going from
// dark to Dracula or Deep Ocean.
const listeners = new Set<() => void>();
let mode: Mode = 'dark';
let look: Look = 'dark';

// currentMode is which way round the window is right now, for the code that
// picks a colour rather than a class.
export const currentMode = (): Mode => mode;

// currentLook is the look right now, for the code that picks a palette by it.
export const currentLook = (): Look => look;

// onMode runs fn whenever the window turns over, and returns the unsubscribe.
export function onMode(fn: () => void): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

// applyTheme puts a theme on the window, or takes the last one off, and says
// which way round the window is. The mode is an attribute rather than more
// properties because that is what styles.css keys its light block on: one
// attribute flips every role at once, and nothing here has to know what any of
// them are.
export function applyTheme(theme: T.Theme | undefined, system?: Mode): void {
  const accent = palette(theme);
  const style = document.documentElement.style;
  for (const property of properties) {
    const value = accent?.[property];
    if (value) style.setProperty(property, value);
    else style.removeProperty(property);
  }

  const next = lookOf(theme, system);
  setLook(next);
  painted++;
  for (const listener of paintListeners) listener();
  if (theme) {
    try {
      localStorage.setItem(remembered, next);
    } catch {
      // A browser that refuses storage: the next window opens dark.
    }
  }
}

// useMode is the mode, for a component that has to re-render when it changes
// rather than let CSS do the work.
export function useMode(): Mode {
  return useSyncExternalStore(onMode, currentMode);
}

// useLook is the look, for a component that builds colours in JavaScript.
export function useLook(): Look {
  return useSyncExternalStore(onMode, currentLook);
}

// The window's look changes with its mode and with the accent a theme brings,
// which only the code that copies the look elsewhere (a chat's framed pages,
// lib/rich.ts PageTheme) needs to hear of.
const paintListeners = new Set<() => void>();
let painted = 0;
let pageThemeCache: { key: string; theme: PageTheme } | undefined;

function onPaint(fn: () => void): () => void {
  const off = onMode(fn);
  paintListeners.add(fn);
  return () => {
    off();
    paintListeners.delete(fn);
  };
}

// repaint tells what copies the window's colours that they changed without
// the theme changing: the user's customization (lib/customization.ts) was put
// on or taken off.
export function repaint(): void {
  painted++;
  for (const listener of paintListeners) listener();
}

function currentPageTheme(): PageTheme {
  const key = `${look}\0${painted}`;
  if (pageThemeCache?.key !== key) {
    const style = getComputedStyle(document.documentElement);
    pageThemeCache = { key, theme: pageTheme(mode, (p) => style.getPropertyValue(p)) };
  }
  return pageThemeCache.theme;
}

// usePageTheme is the theme a chat's framed page is told of: the window's
// mode and colours, as they change.
export function usePageTheme(): PageTheme {
  return useSyncExternalStore(onPaint, currentPageTheme);
}

// useHostTheme keeps the window in step with the desktop around it. The query
// is the daemon's answer; the event stream writes straight into it (events.ts)
// so a theme change on the host lands here without a poll, and the settings
// control writes into it too, for the same reason.
export function useHostTheme(): T.Theme | undefined {
  const theme = useQuery({ queryKey: ['theme'], queryFn: api.theme });
  useEffect(() => {
    const current = theme.data;
    if (!current) return; // Keep the remembered look until the daemon answers.
    if (current.appearance !== 'follow' || current.available) return applyTheme(current);
    const light = window.matchMedia('(prefers-color-scheme: light)');
    const sync = () => applyTheme(current, light.matches ? 'light' : 'dark');
    sync();
    light.addEventListener('change', sync);
    return () => light.removeEventListener('change', sync);
  }, [theme.data]);
  return theme.data;
}
