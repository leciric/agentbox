// The chat's "Background work:" row (components/chat/BackgroundTasks.tsx):
// its chips wrapped, or collapsed into one line that scrolls sideways. Which
// is how this app looks on this computer (or phone), for every chat, so it
// lives in localStorage like the pages stack's mode (pageStackMode.ts).
import { useSyncExternalStore } from 'react';

const storageKey = 'agentbox.chat.backgroundCollapsed';
const listeners = new Set<() => void>();
let current: boolean | undefined;

export function backgroundCollapsed(): boolean {
  if (current === undefined) {
    try {
      current = localStorage.getItem(storageKey) === '1';
    } catch {
      current = false;
    }
  }
  return current;
}

export function setBackgroundCollapsed(collapsed: boolean) {
  current = collapsed;
  try {
    localStorage.setItem(storageKey, collapsed ? '1' : '0');
  } catch {
    // Kept for this session, if not for the next.
  }
  for (const listener of listeners) listener();
}

export function useBackgroundCollapsed(): boolean {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    backgroundCollapsed,
  );
}

// fitsOneLine says whether items of these widths, gap apart, go on a line of
// this width. A pixel is forgiven for the fractions layout rounds away.
export function fitsOneLine(available: number, widths: number[], gap: number): boolean {
  const needed = widths.reduce((sum, w) => sum + w, 0) + gap * Math.max(0, widths.length - 1);
  return needed <= available + 1;
}

// naturalWidth is a chip's width with its title whole: collapsed, a chip is
// capped and its title cut. Read the same way in either layout, so the answer
// to whether the chips fit doesn't depend on which one is showing.
export function naturalWidth(chip: number, title: number, wholeTitle: number): number {
  return chip - title + wholeTitle;
}

// hiddenEdges says which sides of a line scrolled sideways have more past them.
export function hiddenEdges(scrollLeft: number, clientWidth: number, scrollWidth: number) {
  return { start: scrollLeft > 1, end: scrollWidth - clientWidth - scrollLeft > 1 };
}
