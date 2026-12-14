// A pool agent's machine is a runner pod on a Kubernetes node, not a container
// in this computer's VM: its figures come from its runner (internal/runner's
// usage sampler), measured against what the pod was given — its request and
// its limit, or the node's allocatable when it has none — never the VM's.
import type * as T from '../../shared/api';
import { useT } from '../lib/i18n';
import { humanBytes } from '../lib/utils';

export function cores(n: number): string {
  return n >= 10 || Number.isInteger(n) ? n.toFixed(0) : n.toFixed(n < 1 ? 2 : 1);
}

// podCPUMax is the most CPU the pod may use, 100 to a core, for a scale.
export function podCPUMax(pod: T.PodResources): number | undefined {
  return pod.cpuLimit > 0 ? pod.cpuLimit * 100 : undefined;
}

// PodLimits is what the pod was given, one line for CPU and one for memory.
export function PodLimits({ pod }: { pod: T.PodResources }) {
  const t = useT();
  const cpu = [
    pod.cpuRequest > 0 ? t('pod.requested', { value: t('pod.cores', { count: cores(pod.cpuRequest) }) }) : '',
    pod.cpuLimit > 0 ? t(pod.cpuLimited ? 'pod.limit' : 'pod.node', { value: t('pod.cores', { count: cores(pod.cpuLimit) }) }) : '',
  ].filter(Boolean);
  const memory = [
    pod.memoryRequest > 0 ? t('pod.requested', { value: humanBytes(pod.memoryRequest) }) : '',
    pod.memoryLimit > 0 ? t(pod.memoryLimited ? 'pod.limit' : 'pod.node', { value: humanBytes(pod.memoryLimit) }) : '',
  ].filter(Boolean);
  return (
    <dl className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5 text-caption" data-pod-limits>
      <dt className="text-subtle">{t('resources.cpu')}</dt>
      <dd className="truncate font-mono tabular-nums text-secondary" data-pod-cpu>
        {`${pod.cpu.toFixed(0)}%`}
        {cpu.length > 0 && <span className="text-muted">{` · ${cpu.join(' · ')}`}</span>}
      </dd>
      <dt className="text-subtle">{t('resources.memory')}</dt>
      <dd className="truncate font-mono tabular-nums text-secondary" data-pod-memory>
        {humanBytes(pod.memory)}
        <span className="text-muted">{` · ${t('pod.peak', { size: humanBytes(pod.memoryPeak) })}${memory.length > 0 ? ` · ${memory.join(' · ')}` : ''}`}</span>
      </dd>
      <dt className="text-subtle">{t('pod.disk')}</dt>
      <dd className="truncate font-mono tabular-nums text-secondary" data-pod-disk>
        {t('pod.workspace', { size: humanBytes(pod.workspace) })}
        {pod.docker > 0 && <span>{` · ${t('pod.docker', { size: humanBytes(pod.docker) })}`}</span>}
      </dd>
    </dl>
  );
}

// PodCard heads a pool agent's Resources view: which pod, on which node, and
// what it was given, so nobody reads its figures as this computer's.
export function PodCard({ pod }: { pod: T.PodResources }) {
  const t = useT();
  return (
    <section className="grid min-w-0 gap-1.5 rounded-xl border border-sky-400/30 bg-sky-400/5 px-3 py-2.5" data-resource="pod">
      <div className="flex min-w-0 items-baseline gap-2">
        <span className="text-ui font-medium text-title">{t('pod.title')}</span>
        {pod.pod && <span className="ml-auto min-w-0 truncate font-mono text-caption text-muted" title={pod.node}>{pod.node ? t('pod.on', { pod: pod.pod, node: pod.node }) : pod.pod}</span>}
      </div>
      <PodLimits pod={pod} />
      <p className="text-caption text-subtle">{t('pod.note')}</p>
    </section>
  );
}

// PodTop is a pod's busiest processes, which What's running shows in place of
// a local machine's trees: they can be seen, not stopped from here.
export function PodTop({ pod }: { pod: T.PodResources }) {
  const t = useT();
  const biggest = Math.max(1, ...pod.top.map((p) => p.memory));
  return (
    <div className="grid min-w-0 gap-1" data-pod-top>
      {pod.top.map((p) => (
        <div key={p.pid} className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 rounded-md px-1 py-0.5" title={p.command} data-pod-process={p.pid}>
          <span className="min-w-0 truncate font-mono text-caption text-secondary">{p.command || p.name}</span>
          <span className="font-mono text-caption tabular-nums text-muted">{`${p.cpu.toFixed(0)}% · ${humanBytes(p.memory)}`}</span>
          <span className="col-span-2 h-0.5 rounded-full bg-line">
            <span className="block h-full rounded-full bg-sky-400/60" style={{ width: `${(p.memory / biggest) * 100}%` }} />
          </span>
        </div>
      ))}
      <span className="px-1 text-caption text-subtle">{t('pod.topNote')}</span>
    </div>
  );
}
