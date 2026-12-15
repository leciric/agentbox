import { useMutation, useQueryClient } from '@tanstack/react-query';
import { LoaderCircle } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { formatNumber, useT } from '../lib/i18n';
import { errorMessage } from '../lib/utils';
import { appendOutput, SetupLog } from './SettingsView';
import { Button } from './ui/button';
import { Notice, Panel } from './ui/card';

const GiB = 1024 ** 3;
// How much of the swapfile in use counts as memory being out
// (pressure.DiskSwapTolerance).
const diskSwapTolerance = 256 * 1024 ** 2;

// gibText is a size in GiB for the screen, with the language's decimal mark.
function gibText(bytes: number): string {
  return formatNumber(Math.round((bytes / GiB) * 10) / 10);
}

// hasVMSwap says whether AgentBox's VM has swap worth showing: AgentBox's VM
// has none, but one made by an earlier release may still have the swapfile
// `agentbox vm swap on` made.
export function hasVMSwap(swap?: T.VMSwap): boolean {
  return (swap?.size ?? 0) > 0 || (swap?.total ?? 0) > 0;
}

// VMSwap is the way out of a swapfile an earlier release gave the VM: it
// turns it off and takes it away (`agentbox vm swap off`, run by the main
// process) while every agent keeps running. While the VM is off there's
// nothing to change it in.
export function VMSwap({ swap, running }: { swap?: T.VMSwap; running: boolean }) {
  const t = useT();
  const queryClient = useQueryClient();
  const size = swap?.size ?? 0;
  const [lines, setLines] = useState<string[]>([]);
  useEffect(() => window.agentbox.vm.onSwapOutput((text) => setLines((prev) => appendOutput(prev, text))), []);

  const turnOff = useMutation({
    mutationFn: () => window.agentbox.vm.swapOff(),
    onMutate: () => setLines([]),
    onSuccess: async () => {
      toast(t('vm.swap.toastOff'), { description: t('vm.swap.toastDescription') });
      await queryClient.invalidateQueries({ queryKey: ['host-setup'] });
    },
  });

  const busy = turnOff.isPending;
  const diskUsed = swap?.diskUsed ?? 0;
  const inUse = swap && swap.total > 0 ? t('vm.swap.inUse', { used: gibText(swap.used), total: gibText(swap.total) }) : null;

  return (
    <Panel className="mt-3 grid gap-3 p-4" data-vm-swap>
      <div className="flex items-start gap-4">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
            <div className="text-ui font-medium text-primary">{t('vm.swap.label')}</div>
            <div className="text-caption text-subtle" data-vm-swap-current>
              {size > 0 ? t('vm.swap.current', { size: gibText(size) }) : t('common.off')}
              {running && inUse ? ` · ${inUse}` : ''}
            </div>
          </div>
          <p className="mt-0.5 text-caption leading-relaxed text-subtle">{t('vm.swap.description')}</p>
        </div>
        <Button variant="primary" size="sm" disabled={busy || !running} onClick={() => turnOff.mutate()} data-vm-swap-off>
          {busy && <LoaderCircle className="animate-spin" />}
          {t('vm.swap.turnOff')}
        </Button>
      </div>

      {running && diskUsed >= diskSwapTolerance && (
        <Notice tone="warning">{t('vm.swap.inUseWarning', { used: gibText(diskUsed) })}</Notice>
      )}

      {!running && <p className="text-caption text-subtle">{t('vm.swap.vmOff')}</p>}

      {(lines.length > 0 || busy) && <SetupLog lines={lines} label={t('vm.swap.log')} />}
      {turnOff.error && <Notice>{errorMessage(turnOff.error)}</Notice>}
    </Panel>
  );
}
