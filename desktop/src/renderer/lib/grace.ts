// The hook over shared/grace.ts, which says what the grace is for.
import { useEffect, useMemo, useRef, useState } from 'react';
import { graceMs, hold } from '../../shared/grace.ts';

export { graceMs, hold };

// useGrace is names with a grace: one stays in for grace after it left, and
// the set is the same object while what it holds is.
export function useGrace(names: ReadonlySet<string>, grace = graceMs): ReadonlySet<string> {
  const seen = useRef(new Map<string, number>());
  const [, wake] = useState(0);
  const { held, until } = hold(seen.current, names, Date.now(), grace);
  useEffect(() => {
    if (until === undefined) return;
    const timer = setTimeout(() => wake((n) => n + 1), Math.max(0, until - Date.now()) + 10);
    return () => clearTimeout(timer);
  }, [until]);
  const key = [...held].sort().join('\n');
  return useMemo(() => new Set(key ? key.split('\n') : []), [key]);
}
