// What AgentBox is using, on the phone's web app (#/u, or #/u/<project> for
// one project's ledger), read only: the VM's memory and CPU now, by agent,
// then the desktop's Tokens tab itself (components/TokensPanel), which starts
// with each Claude account's usage limits. The daemon lets a phone read these
// and nothing else of usage (lanReads in internal/daemon/lan.go): no
// trimming the disk, no diagnostics, nothing of an account but its name.
import { useQuery } from '@tanstack/react-query';
import { Cpu } from 'lucide-react';
import type { ReactNode } from 'react';
import type * as T from '../../shared/api';
import { MemoryBreakdown } from '../components/MachineStatus';
import { TokensPanel } from '../components/TokensPanel';
import { ServerNote, useServer } from '../components/ServerOff';
import { Card, Notice } from '../components/ui/card';
import { api } from '../lib/api';
import { formatNumber, useT } from '../lib/i18n';
import { projectLabel } from '../lib/projectName';
import { cn, errorMessage, humanBytes } from '../lib/utils';
import { Chip, Chips } from './PhoneMedia';

export function PhoneUsageScreen({
  project,
  header,
  onProject,
  onOpenAgent,
}: {
  project?: string;
  header: (subtitle?: string) => ReactNode;
  onProject: (project?: string) => void;
  onOpenAgent: (ref: string) => void;
}) {
  const t = useT();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  return (
    <>
      {header(project ? projectLabel(project, projects.data) : t('web.phone.usageAllProjects'))}
      <div className="min-h-0 flex-1 overflow-y-auto" data-phone-usage={project ?? ''}>
        <div className="grid grid-cols-[minmax(0,1fr)] gap-4 p-3 pb-8">
          <MachineCard onOpenAgent={onOpenAgent} />
          <div className="-mx-3 grid gap-1.5">
            <span className="px-3 text-caption font-medium text-faint">{t('web.phone.usageTokensFor')}</span>
            <Chips label={t('web.phone.usageTokensFor')}>
              <Chip on={!project} onClick={() => onProject(undefined)}>
                {t('web.phone.usageAllProjects')}
              </Chip>
              {(projects.data ?? []).map((p) => (
                <Chip key={p.name} on={project === p.name} onClick={() => onProject(p.name)}>
                  {projectLabel(p)}
                </Chip>
              ))}
            </Chips>
          </div>
          {/* The desktop's Tokens tab: a project's own, or every project's. */}
          <TokensPanel key={project ?? ''} project={project} onOpenAgent={onOpenAgent} />
        </div>
      </div>
    </>
  );
}

// MachineCard is the VM's memory and CPU now, as the desktop's top bar
// popovers show them, and the agents holding the most, each opening its chat.
function MachineCard({ onOpenAgent }: { onOpenAgent: (ref: string) => void }) {
  const t = useT();
  // An AgentBox server has no VM: its agents' pods are the pool's to show.
  const server = useServer();
  const memory = useQuery({ queryKey: ['memoryUsage'], queryFn: api.memoryUsage, refetchInterval: 10_000, enabled: !server });
  const cpu = useQuery({ queryKey: ['cpuUsage'], queryFn: api.cpuUsage, refetchInterval: 10_000, enabled: !server });
  if (server) {
    return (
      <Card title={t('web.phone.usageMachine')} icon={Cpu}>
        <ServerNote server={server} />
      </Card>
    );
  }
  const error = memory.error ?? cpu.error;
  return (
    <Card title={t('web.phone.usageMachine')} icon={Cpu} description={t('web.phone.usageMachineDescription')}>
      <div className="grid gap-4" data-phone-machine>
        {error && <Notice>{errorMessage(error)}</Notice>}
        {memory.data && memory.data.hostTotal > 0 && (
          <Meter
            label={t('shell.machine.vmMemory')}
            value={t('shell.top.usedOf', { used: humanBytes(memory.data.used), size: humanBytes(memory.data.hostTotal) })}
            share={memory.data.used / memory.data.hostTotal}
          />
        )}
        {cpu.data && cpu.data.hostCores > 0 && (
          <Meter
            label={t('web.phone.usageCpu')}
            value={t('shell.top.cpuOf', { percent: formatNumber(cpu.data.hostCPU, { maximumFractionDigits: 0 }), count: cpu.data.hostCores })}
            share={cpu.data.hostCPU / 100}
          />
        )}
        {(memory.isPending || cpu.isPending) && !error && <p className="text-caption text-subtle">{t('shell.machine.measuringMemory')}</p>}
        {memory.data && <MemoryBreakdown usage={memory.data} />}
        {memory.data && <AgentRows memory={memory.data} cpu={cpu.data} onOpenAgent={onOpenAgent} />}
      </div>
    </Card>
  );
}

function Meter({ label, value, share }: { label: string; value: string; share: number }) {
  const tone = share >= 0.9 ? 'bg-rose-400' : share >= 0.75 ? 'bg-amber-400' : 'bg-brand-400';
  return (
    <div className="min-w-0">
      <div className="flex items-baseline justify-between gap-2 text-caption">
        <span className="text-muted">{label}</span>
        <span className="tabular-nums text-secondary">{value}</span>
      </div>
      <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-surface-strong" aria-hidden>
        <div className={cn('h-full rounded-full', tone)} style={{ width: `${Math.max(Math.min(share, 1) * 100, 2)}%` }} />
      </div>
    </div>
  );
}

// AgentRows is each running agent's memory and CPU, the most memory first.
function AgentRows({ memory, cpu, onOpenAgent }: { memory: T.MemoryUsage; cpu?: T.CPUUsage; onOpenAgent: (ref: string) => void }) {
  const t = useT();
  const cpuOf = new Map((cpu?.agents ?? []).map((a) => [a.ref, a.cpu]));
  const rows = [...memory.agents].filter((a) => a.memory > 0).sort((a, b) => b.memory - a.memory);
  if (!rows.length) return null;
  return (
    <div className="grid gap-0.5 border-t border-line-faint pt-2" data-phone-machine-agents>
      <span className="text-caption font-medium text-faint">{t('web.phone.usageByAgent')}</span>
      {rows.map((a) => {
        const load = cpuOf.get(a.ref);
        return (
          <button
            key={a.ref}
            type="button"
            onClick={() => onOpenAgent(a.ref)}
            className="-mx-2 flex min-h-11 min-w-0 items-center gap-3 rounded-lg px-2 text-left text-caption active:bg-surface-raised"
            data-phone-machine-agent={a.ref}
          >
            <span className="min-w-0 flex-1">
              <span className="block truncate text-secondary">{a.title || a.ref.split('/')[1]}</span>
              <span className="block truncate font-mono text-faint">
                {a.ref}
                {a.state === 'paused' && ` · ${t('shell.top.paused')}`}
              </span>
            </span>
            <span className="shrink-0 text-right font-mono tabular-nums text-muted">
              {humanBytes(a.memory)}
              {load !== undefined && <span className="block text-faint">{formatNumber(load, { maximumFractionDigits: 0 })}%</span>}
            </span>
          </button>
        );
      })}
      <div className="flex items-center justify-between gap-3 pt-1 text-caption text-muted">
        <span>{t('shell.machine.everythingElse')}</span>
        <span className="font-mono tabular-nums text-faint">{humanBytes(memory.otherUsed)}</span>
      </div>
    </div>
  );
}
