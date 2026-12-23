// useGrace is names with a grace (shared/grace.ts): a hidden project that was
// at work stays out of Hidden for a while after, rather than coming and going
// between two turns. The desktop's hook, in renderer/lib/grace.ts.
import { useEffect, useMemo, useRef, useState } from 'react';
import { hold } from '../../shared/homeGroups.ts';

export function useGrace(names: ReadonlySet<string>): ReadonlySet<string> {
  const seen = useRef(new Map<string, number>());
  const [, wake] = useState(0);
  const { held, until } = hold(seen.current, names, Date.now());
  useEffect(() => {
    if (until === undefined) return;
    const timer = setTimeout(() => wake((n) => n + 1), Math.max(0, until - Date.now()) + 10);
    return () => clearTimeout(timer);
  }, [until]);
  const key = [...held].sort().join('\n');
  return useMemo(() => new Set(key ? key.split('\n') : []), [key]);
}
