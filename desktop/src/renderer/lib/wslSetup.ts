import { useQueryClient, type QueryClient } from '@tanstack/react-query';
import { useEffect } from 'react';
import { toast } from 'sonner';
import type { ConnectionState, HostSetupStatus } from '../../preload';
import { t } from '../../shared/i18n/index.ts';
import { startMachine, useMachineRun } from './machineRun';
import { startsWSLSetup } from './setup';

// runWSLSetup runs `agentbox wsl init` in the background (lib/machineRun):
// the card's button, and useWSLAutoSetup by itself.
export function runWSLSetup(queryClient: QueryClient): void {
  void startMachine(undefined, () => {
    toast(t('vm.wsl.toast'), { description: t('vm.setup.toastDescription') });
    void queryClient.invalidateQueries();
  }).finally(() => void queryClient.invalidateQueries({ queryKey: ['host-setup'] }));
}

// useWSLAutoSetup starts it by itself when startsWSLSetup says so. It is the
// App's alone, whichever screen shows the card, and the main process lets one
// window do it once per launch (claimAuto).
export function useWSLAutoSetup(connection: ConnectionState, status: HostSetupStatus | undefined): void {
  const queryClient = useQueryClient();
  const run = useMachineRun();
  const start = startsWSLSetup(connection, status, run);
  useEffect(() => {
    if (!start) return;
    void window.agentbox.hostSetup.claimAuto().then((mine) => {
      if (mine) runWSLSetup(queryClient);
    });
  }, [start, queryClient]);
}
