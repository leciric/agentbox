// A window's navigation history: the pages it has shown, for back and forward
// (mouse side buttons, Alt+←/→, ⌘[ ⌘], a trackpad swipe). Pure: App keeps the
// state in a ref and feeds it each page change.

export const NAV_CAP = 50;

export interface NavHistory<T> {
  back: T[];
  present: T;
  forward: T[];
}

export const startHistory = <T>(present: T): NavHistory<T> => ({ back: [], present, forward: [] });

// visit records a page change: the page left goes on the back stack and forward
// is cleared. The same page (per same) only replaces the present, so a change
// that stays out of the history (an inner tab) isn't a step.
export function visit<T>(h: NavHistory<T>, next: T, same: (a: T, b: T) => boolean = (a, b) => a === b, cap = NAV_CAP): NavHistory<T> {
  if (same(h.present, next)) return h.present === next ? h : { ...h, present: next };
  return { back: [...h.back, h.present].slice(-cap), present: next, forward: [] };
}

export const canBack = <T>(h: NavHistory<T>) => h.back.length > 0;
export const canForward = <T>(h: NavHistory<T>) => h.forward.length > 0;

// goBack moves to the previous page without pushing; at the start it returns h.
export function goBack<T>(h: NavHistory<T>, cap = NAV_CAP): NavHistory<T> {
  if (!h.back.length) return h;
  return { back: h.back.slice(0, -1), present: h.back[h.back.length - 1], forward: [h.present, ...h.forward].slice(0, cap) };
}

// goForward is goBack's way back; at the end it returns h.
export function goForward<T>(h: NavHistory<T>, cap = NAV_CAP): NavHistory<T> {
  if (!h.forward.length) return h;
  return { back: [...h.back, h.present].slice(-cap), present: h.forward[0], forward: h.forward.slice(1) };
}

// sameStructure compares plain data by value, whatever order its keys are in;
// a key holding undefined is the same as a missing one. ignore names top-level
// keys to leave out (a view's inner tab).
export function sameStructure(a: unknown, b: unknown, ignore: readonly string[] = []): boolean {
  if (a === b) return true;
  if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null) return false;
  if (Array.isArray(a) || Array.isArray(b)) {
    return Array.isArray(a) && Array.isArray(b) && a.length === b.length && a.every((x, i) => sameStructure(x, b[i]));
  }
  const keys = (o: object) => Object.entries(o).filter(([k, v]) => v !== undefined && !ignore.includes(k)).map(([k]) => k);
  const ka = keys(a);
  if (ka.length !== keys(b).length) return false;
  return ka.every((k) => k in b && sameStructure((a as Record<string, unknown>)[k], (b as Record<string, unknown>)[k]));
}
