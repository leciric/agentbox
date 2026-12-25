import type { DefaultOptions } from '@tanstack/react-query';
import { retryRead } from './retry.ts';

// The app's QueryClient defaults (main.tsx). The desktop app reaches its daemon
// over a local socket, so losing the network must not pause its queries and
// mutations, as TanStack does by default. refetchOnReconnect is then off unless
// asked for, and what comes from the internet (pull requests, issues) is read
// again when it returns. The app in a browser (web.tsx) reaches its daemon over
// the network, and keeps TanStack's pausing.
export function queryDefaults(web: boolean): DefaultOptions {
  const networkMode = web ? 'online' : 'always';
  return {
    queries: { networkMode, refetchOnReconnect: true, retry: retryRead, refetchOnWindowFocus: false, staleTime: 5_000 },
    mutations: { networkMode },
  };
}
