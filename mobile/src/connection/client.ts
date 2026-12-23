// The open computer's queries: one QueryClient for each computer, whatever
// route reaches it, with what the phone kept of it (cache/). It lives outside
// React so that nothing drawn, a drop or a change of route included, can
// throw it away: only another computer does, or unpairing this one.
import { QueryClient } from '@tanstack/react-query';
import { Image } from 'expo-image';
import { AppState } from 'react-native';
import { ComputerCache, folderOf, sweep } from '../cache/cache.ts';
import { files } from '../cache/disk.ts';
import { persist, restore, type Persisted } from '../cache/persist.ts';
import { flushOutbox, joinUnsent, openOutbox } from '../features/threads/outbox.ts';
import { store, whenLoaded } from './computers.ts';

interface Open {
  computer: string | undefined;
  queryClient: QueryClient;
  cache?: ComputerCache;
  persisted?: Persisted;
}

const day = 24 * 60 * 60_000;

function newClient(): QueryClient {
  // What was read stays in memory while the app runs: five minutes after a
  // chat was closed it was read from nothing again.
  const c = new QueryClient({ defaultOptions: { queries: { retry: 1, staleTime: 5_000, refetchOnWindowFocus: false, gcTime: day } } });
  // Except what is big and quick to ask for again.
  for (const key of ['chatItem', 'changes', 'mediaPages', 'mediaCounts', 'mediaText']) c.setQueryDefaults([key], { gcTime: 5 * 60_000 });
  return c;
}

let open: Open | undefined;

// follow keeps up with a computer that turned out to be one also paired
// another way (ComputerStore's aliases): the same computer, which keeps its
// queries and all that was kept of it.
function follow(): void {
  const became = open?.computer ? store.get(open.computer)?.key : undefined;
  if (!open || !became || (became === open.computer && (!open.cache || open.cache.at() === folderOf(became)))) return;
  flushOutbox();
  open.persisted?.flush();
  // One that can't be moved now is used where it is, and moved later.
  open.cache?.moveTo(became, joinUnsent);
  open.computer = became;
  openOutbox(became, open.queryClient, open.cache);
}

// clientFor is the computer's QueryClient, the same one while that computer
// is open.
export function clientFor(computer: string | undefined): QueryClient {
  follow();
  if (open && open.computer === computer) return open.queryClient;
  open?.persisted?.stop();
  const queryClient = newClient();
  open = { computer, queryClient };
  if (computer && files) {
    const cache = new ComputerCache(files, computer);
    restore(queryClient, cache);
    open.cache = cache;
    open.persisted = persist(queryClient, cache);
  }
  openOutbox(computer, queryClient, open.cache);
  return queryClient;
}

// openCache is what is kept of the open computer.
export const openCache = (): ComputerCache | undefined => open?.cache;

// flushKept writes now what waits on a timer, before the app may be gone. It
// says whether what the user wrote is kept; the rest the computer has.
export function flushKept(): boolean {
  const written = flushOutbox();
  open?.persisted?.flush();
  return written;
}

// Android may end an app in the background at any moment.
AppState.addEventListener('change', (state) => {
  if (state === 'background') flushKept();
});

// What is kept of a computer goes when its pairing does, whichever way:
// unpaired here, on the computer, or signed out of Connect.
whenLoaded(() => {
  let had = store.list().length;
  const clean = () => {
    const now = store.list();
    follow();
    if (open?.computer && !store.get(open.computer)) {
      // Before the folder goes, so that nothing writes it again.
      open.cache?.close();
      open.persisted?.stop();
      open = undefined;
    }
    if (files) sweep(files, now.map((c) => c.key), open?.cache?.at());
    // Pictures aren't kept by computer: the others' are read again.
    if (now.length < had) {
      void Image.clearDiskCache().catch(() => false);
      void Image.clearMemoryCache().catch(() => false);
    }
    had = now.length;
  };
  clean();
  let keys = store.list().map((c) => c.key).join('\n');
  store.subscribe(() => {
    const next = store.list().map((c) => c.key).join('\n');
    if (next === keys) return;
    keys = next;
    clean();
  });
});
