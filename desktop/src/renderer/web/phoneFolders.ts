// What the phone's list needs to group its projects like the desktop sidebar
// (D79): the folders in the sidebar's order, the projects in none after them,
// and the hidden ones apart; and which of those the user folded on this
// phone, kept in localStorage, per device.
import { useCallback, useState } from 'react';
import type * as T from '../../shared/api';
import { buildLists } from '../lib/sidebar.ts';

export type Folder = { section: T.Section; projects: T.Project[] };
export type Folders = { folders: Folder[]; loose: T.Project[]; hidden: T.Project[] };

// arrangeFolders is buildLists without the empty folders, and with the
// hidden projects (GET /v1/sidebar) apart, unless one is active (something
// needs you or is going on in it), which stays in its place as in the sidebar.
export function arrangeFolders(projects: T.Project[], sections: T.Section[], hiddenNames: readonly string[], active: ReadonlySet<string>): Folders {
  const hiddenSet = new Set(hiddenNames);
  const isHidden = (p: T.Project) => hiddenSet.has(p.name) && !active.has(p.name);
  const lists = buildLists(projects, sections);
  const folders = lists.flatMap((l) => {
    const ps = l.projects.filter((p) => !isHidden(p));
    return l.section && ps.length > 0 ? [{ section: l.section, projects: ps }] : [];
  });
  const loose = (lists.find((l) => !l.section)?.projects ?? []).filter((p) => !isHidden(p));
  return { folders, loose, hidden: projects.filter(isHidden) };
}

const KEY = 'agentbox.phone.collapsed';

function read(): Set<string> {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? '[]');
    return new Set(Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []);
  } catch {
    return new Set();
  }
}

// useCollapsed is the keys folded on this phone ('p:<project>', 's:<section>',
// 'hidden'), and toggle. Storage that fails leaves them folded for this visit only.
export function useCollapsed(): { has: (key: string) => boolean; toggle: (key: string) => void } {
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
