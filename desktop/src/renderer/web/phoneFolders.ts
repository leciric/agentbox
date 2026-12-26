// Which of the phone's lists of projects (homeGroups.ts) and projects the
// user folded on this phone, kept in localStorage, per device.
import { useCallback, useState } from 'react';

const KEY = 'agentbox.phone.collapsed';

function read(): Set<string> {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? '[]');
    return new Set(Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []);
  } catch {
    return new Set();
  }
}

export type Collapsed = { has: (key: string) => boolean; toggle: (key: string) => void };

// useCollapsed is the keys folded on this phone ('p:<project>', 's:<section>',
// and 'open:<list>' for one that starts folded and was opened), and toggle.
// Storage that fails leaves them folded for this visit only.
export function useCollapsed(): Collapsed {
  const [set, setSet] = useState(read);
  const toggle = useCallback((key: string) => {
    setSet((prev) => {
      const next = new Set(prev);
      if (!next.delete(key)) next.add(key);
      try {
        localStorage.setItem(KEY, JSON.stringify([...next]));
      } catch {
        /* kept in memory */
      }
      return next;
    });
  }, []);
  return { has: (k) => set.has(k), toggle };
}
