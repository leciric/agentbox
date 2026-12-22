// Work a restart would cut off: a message being sent, dictation, a picture
// being read, text typed where nothing keeps it. While anything holds, the
// app never restarts itself, and a forced update waits.
import { useEffect, useSyncExternalStore } from 'react';

let holds = 0;
// Those of them that are text in a field.
let texts = 0;
const listeners = new Set<() => void>();
const changed = (by: 1 | -1, text: boolean) => {
  holds += by;
  if (text) texts += by;
  for (const fn of listeners) fn();
};

export function onHold(fn: () => void): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

export const held = (): boolean => holds > 0;

// useTyping says whether a field that isn't kept has text in it.
export const useTyping = (): boolean => useSyncExternalStore(onHold, typing, typing);
const typing = () => texts > 0;

// useHold holds restarts back while on is true and its screen is there.
export function useHold(on: boolean, text = false): void {
  useEffect(() => {
    if (!on) return;
    changed(1, text);
    return () => changed(-1, text);
  }, [on, text]);
}

// useTextHold is useHold for a field whose text nothing keeps.
export const useTextHold = (text: string | null): void => useHold(!!text, true);

// free waits until nothing holds. It lets the last screen settle first: a
// message's text is cleared before its sending is seen to start.
export async function free(settle = 400): Promise<void> {
  for (;;) {
    if (held()) {
      await new Promise<void>((done) => {
        const off = onHold(() => {
          if (held()) return;
          off();
          done();
        });
      });
    }
    await new Promise((done) => setTimeout(done, settle));
    if (!held()) return;
  }
}
