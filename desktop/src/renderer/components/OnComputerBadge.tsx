// OnComputerBadge marks an agent or a lead session mounted from another
// computer of the AgentBox Connect account (T.OnComputer): "on laptop", dimmed
// while that computer is offline. Hidden while this app knows no computer but
// this one (useShowComputers).
import { Monitor } from 'lucide-react';
import type * as T from '../../shared/api';
import { useT } from '../lib/i18n';
import { cn } from '../lib/utils';
import { useShowComputers } from './Computers';
import { Tip } from './ui/tooltip';

export function OnComputerBadge({ computer, className }: { computer: T.OnComputer; className?: string }) {
  const t = useT();
  const show = useShowComputers();
  if (!show) return null;
  const label = t('agent.onComputer', { computer: computer.name || computer.id });
  return (
    <Tip label={computer.online ? label : t('agent.computerOfflineShort', { computer: computer.name || computer.id })}>
      <span
        className={cn('relative z-10 inline-flex min-w-0 shrink items-center gap-0.5 rounded bg-surface-strong px-1 py-px text-micro', computer.online ? 'text-secondary' : 'text-faint', className)}
        data-on-computer={computer.id}
        data-on-computer-online={computer.online}
      >
        <Monitor className="size-3 shrink-0" />
        <span className="min-w-0 truncate">{label}</span>
      </span>
    </Tip>
  );
}
