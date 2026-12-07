// How the review compares a before/after pair (components/ReviewCompare.tsx):
// Change, the after with what changed outlined and the before under Space;
// side by side; or a slider over the two. A pair opens on Change, or side by
// side when its halves aren't the same size (startMode); Q moves on from
// there for that pair. Whether it marks the pixels that changed is
// remembered on this computer, on until turned off, so it lives in
// localStorage, as pageStackMode.ts's choice does.
import { useSyncExternalStore } from 'react';
import { regionsOf, type Box } from './regions.ts';

export type CompareMode = 'change' | 'side' | 'slider';
export const compareModes: CompareMode[] = ['change', 'side', 'slider'];

export interface ComparePrefs {
  highlight: boolean;
}

// startMode is the mode a pair opens in: Change, which shows the after at
// the stage's full size with the before one key away in the same place; or
// side by side for halves of different sizes (a phone beside a desktop),
// which can't sit in the same place.
export function startMode(before: { w: number; h: number } | undefined, after: { w: number; h: number } | undefined): CompareMode {
  return before && after && (before.w !== after.w || before.h !== after.h) ? 'side' : 'change';
}

const storageKey = 'agentbox.review.compare';
const listeners = new Set<() => void>();
let current: ComparePrefs | undefined;

export function parseComparePrefs(v: string | null): ComparePrefs {
  try {
    const p = JSON.parse(v ?? '') as Partial<ComparePrefs>;
    return { highlight: p.highlight !== false };
  } catch {
    return { highlight: true };
  }
}

export function comparePrefs(): ComparePrefs {
  if (current === undefined) {
    try {
      current = parseComparePrefs(localStorage.getItem(storageKey));
    } catch {
      current = parseComparePrefs(null);
    }
  }
  return current;
}

export function setComparePrefs(change: Partial<ComparePrefs>) {
  current = { ...comparePrefs(), ...change };
  try {
    localStorage.setItem(storageKey, JSON.stringify(current));
  } catch {
    // Kept for this session, if not for the next.
  }
  for (const listener of listeners) listener();
}

export function useComparePrefs(): ComparePrefs {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    comparePrefs,
  );
}

// nextMode is the mode after mode, Q's cycle.
export const nextMode = (mode: CompareMode): CompareMode => compareModes[(compareModes.indexOf(mode) + 1) % compareModes.length];

// A difference is what highlighting found between two pictures of the same
// size: an overlay of the same size (RGBA), the pixels that changed in solid
// magenta and the 16px cells around them tinted, so a change of a pixel or
// two still shows; how many pixels changed; and where, as a few boxes,
// largest first (lib/regions.ts), which Change outlines and frames.
export interface Difference {
  overlay: Uint8ClampedArray<ArrayBuffer>;
  changed: number;
  total: number;
  regions: Box[];
}

const cell = 16;

// pixelDiff compares two RGBA pictures of width × height: a pixel changed
// when any channel moved by more than threshold, which leaves alone the
// noise of compression and anti-aliasing.
export function pixelDiff(a: Uint8ClampedArray, b: Uint8ClampedArray, width: number, height: number, threshold = 24): Difference {
  const total = width * height;
  const overlay = new Uint8ClampedArray(total * 4);
  const cols = Math.ceil(width / cell);
  const cells = new Uint8Array(cols * Math.ceil(height / cell));
  const hit = new Uint8Array(total);
  let changed = 0;
  for (let i = 0, p = 0; p < total; p++, i += 4) {
    const d = Math.max(Math.abs(a[i] - b[i]), Math.abs(a[i + 1] - b[i + 1]), Math.abs(a[i + 2] - b[i + 2]), Math.abs(a[i + 3] - b[i + 3]));
    if (d <= threshold) continue;
    hit[p] = 1;
    changed++;
    cells[Math.floor(p / width / cell) * cols + Math.floor((p % width) / cell)] = 1;
  }
  if (!changed) return { overlay, changed, total, regions: [] };
  for (let p = 0, i = 0; p < total; p++, i += 4) {
    const solid = hit[p] === 1;
    if (!solid && !cells[Math.floor(p / width / cell) * cols + Math.floor((p % width) / cell)]) continue;
    overlay[i] = 255;
    overlay[i + 1] = 0;
    overlay[i + 2] = 170;
    overlay[i + 3] = solid ? 230 : 60;
  }
  return { overlay, changed, total, regions: regionsOf(cells, cols, Math.ceil(height / cell), cell, width, height) };
}
