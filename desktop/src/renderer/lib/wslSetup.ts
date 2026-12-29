import { useQueryClient, type QueryClient } from '@tanstack/react-query';
import { useEffect } from 'react';
import { toast } from 'sonner';
import type { ConnectionState, HostSetupStatus } from '../../preload';
import { t } from '../../shared/i18n/index.ts';
import { machineRun, resumeMachine, startAutoMachine, startMachine, useMachineRun } from './machineRun';
import { resumesWSLSetup, startsWSLSetup } from './setup';

// runWSLSetup runs `agentbox wsl init` in the background (lib/machineRun):
// the card's button.
export function runWSLSetup(queryClient: QueryClient): void {
  void startMachine(undefined, () => ready(queryClient)).finally(() => ended(queryClient));
}

// ready settles once the host's status has been read again.
function ready(queryClient: QueryClient): Promise<unknown> {
  toast(t('vm.wsl.toast'), { description: t('vm.setup.toastDescription') });
  void queryClient.invalidateQueries();
  return queryClient.invalidateQueries({ queryKey: ['host-setup'] });
}

function ended(queryClient: QueryClient): void {
  if (machineRun().state !== 'done') void queryClient.invalidateQueries({ queryKey: ['host-setup'] });
}

// useWSLAutoSetup starts it by itself when startsWSLSetup says so. It is the
// App's alone, whichever screen shows the card, and the main process starts it
// once per launch, for one window (startAuto). It also picks up a run this
// window isn't following, as after a reload (resumesWSLSetup).
export function useWSLAutoSetup(connection: ConnectionState, status: HostSetupStatus | undefined): void {
  const queryClient = useQueryClient();
  const run = useMachineRun();
  const start = startsWSLSetup(connection, status, run);
  useEffect(() => {
    if (!start) return;
    void startAutoMachine(() => ready(queryClient)).finally(() => ended(queryClient));
  }, [start, queryClient]);
  const resume = resumesWSLSetup(connection, status, run);
  useEffect(() => {
    if (!resume) return;
    void resumeMachine(() => ready(queryClient)).finally(() => ended(queryClient));
  }, [resume, queryClient]);
}
