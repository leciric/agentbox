// Navigation entries the user chose to hide: the sidebar's Past agents, Media
// and Jobs, an agent's tabs (Classic) and the views of its panel (New). It's
// how this app looks on this computer, not something the daemon needs, so it
// lives in localStorage beside the app's other local choices and is never
// synced. Settings, Home and an agent's Chat and Settings aren't listed: they
// stay, so there's always a way back to the list in Settings → General.
import { useSyncExternalStore } from 'react';

export const hideableNav = [
  'sidebar.pastAgents',
  'sidebar.media',
  'sidebar.jobs',
  'tab.terminal',
  'tab.browser',
  'tab.android',
  'tab.media',
  'tab.snapshots',
  'panel.desktop',
  'panel.terminal',
  'panel.files',
  'panel.evidence',
] as const;

export type NavId = (typeof hideableNav)[number];

// panelNav is the id of a panel view; one that can't be hidden is never in the list, so it is never hidden.
export const panelNav = (view: string) => `panel.${view}` as NavId;

const storageKey = 'agentbox.nav.hidden';
const listeners = new Set<() => void>();
let current: readonly NavId[] | undefined;

// parseHidden keeps only the ids this version knows, once each, in list order.
export function parseHidden(raw: string | null): NavId[] {
  try {
    const value: unknown = JSON.parse(raw ?? '[]');
    if (!Array.isArray(value)) return [];
    return hideableNav.filter((id) => value.includes(id));
  } catch {
    return [];
  }
}

export function hiddenNav(): readonly NavId[] {
  if (current === undefined) {
    try {
      current = parseHidden(localStorage.getItem(storageKey));
    } catch {
      current = [];
    }
  }
  return current;
}

function save(next: NavId[]) {
  current = next;
  try {
    localStorage.setItem(storageKey, JSON.stringify(next));
  } catch {
    // Kept for this session, if not for the next.
  }
  for (const listener of listeners) listener();
}

export function setNavHidden(id: NavId, hidden: boolean) {
  const rest = hiddenNav().filter((h) => h !== id);
  save(hidden ? hideableNav.filter((h) => h === id || rest.includes(h)) : rest);
}

export function showAllNav() {
  save([]);
}

export function useHiddenNav(): readonly NavId[] {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    hiddenNav,
  );
}

// useNavHidden says whether one entry is hidden.
export function useNavHidden(id: NavId): boolean {
  return useHiddenNav().includes(id);
}
