// The folders folded on this phone, of the computer open now: kept in its
// cache (cache/cache.ts), which is read at once, so Home opens as it was left.
import { useCallback, useState } from 'react';
import { openCache } from '../../connection/client.ts';
import { useSession } from '../../connection/session.ts';
import { decodeFolds, toggleFold } from './homeRows.ts';

const read = () => decodeFolds(openCache()?.small('folds'));

export function useFolds(): { toggled: ReadonlySet<string>; toggle: (key: string) => void } {
  const computer = useSession()?.key;
  const [held, setHeld] = useState(() => ({ computer, toggled: read() }));
  // Another computer's folders are its own.
  if (held.computer !== computer) setHeld({ computer, toggled: read() });
  const toggle = useCallback((key: string) => {
    setHeld((h) => {
      const toggled = toggleFold(h.toggled, key);
      openCache()?.saveSmall('folds', [...toggled]);
      return { ...h, toggled };
    });
  }, []);
  return { toggled: held.toggled, toggle };
}
