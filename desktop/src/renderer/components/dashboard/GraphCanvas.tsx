import '@xyflow/react/dist/base.css';
import {
  Background,
  BaseEdge,
  EdgeLabelRenderer,
  getBezierPath,
  getSmoothStepPath,
  Handle,
  MarkerType,
  Panel,
  Position,
  ReactFlow,
  ReactFlowProvider,
  useReactFlow,
  type Edge,
  type EdgeProps,
  type Node,
  type NodeProps,
} from '@xyflow/react';
import { Bot, FolderGit2, Maximize, MessagesSquare, Minus, Plus, Split } from 'lucide-react';
import { useEffect, useMemo, useState, type CSSProperties } from 'react';
import type { View } from '../../App';
import * as T from '../../../shared/api';
import { fromElk, placementOf, strokeWidth, targetOf, toElk, type FlowEdge, type FlowNode, type Placement } from '../../lib/graph';
import { requestReveal } from '../../lib/reveal';
import { useT, type MessageKey } from '../../lib/i18n';
import { cn } from '../../lib/utils';

// GraphCanvas draws the Home Dashboard's Graph: ELK lays it out (elkjs,
// already in the app for Mermaid's diagrams) and React Flow draws it, pans
// and zooms. Projects are boxes holding their agents, chat sessions and
// fan-outs; where an agent runs is its colour, never an edge.

type GraphData = { node: T.GraphNode; count?: number };
type FlowN = Node<GraphData>;
type FlowE = Edge<{ edge: T.GraphEdge }>;

// Where an agent runs, as a colour token.
const placementColor: Record<Placement['kind'], string> = {
  local: 'var(--ab-line-heavy)',
  pool: 'var(--ab-sky-400)',
  machine: 'var(--ab-violet-400)',
};

// Each edge kind's stroke.
const edgeStroke: Record<string, CSSProperties> = {
  [T.GraphStack]: { stroke: 'var(--ab-title)' },
  [T.GraphMade]: { stroke: 'var(--ab-line-vivid)', strokeDasharray: '5 4' },
  [T.GraphFanOut]: { stroke: 'var(--ab-amber-300)', strokeDasharray: '2 3' },
  [T.GraphMessages]: { stroke: 'var(--ab-emerald-300)' },
};

// An agent's or a session's state, as a dot.
function statusColor(status = ''): string {
  switch (status) {
    case 'running':
    case 'working':
    case 'open':
      return 'var(--ab-emerald-400)';
    case 'initializing':
    case 'creating':
    case 'queued':
    case 'asking':
      return 'var(--ab-amber-300)';
    case 'missing':
    case 'incomplete':
    case 'failed':
      return 'var(--ab-rose-400)';
    case 'done':
      return 'var(--ab-brand-300)';
    default:
      return 'var(--ab-faint)';
  }
}

const statusKey: Record<string, MessageKey> = {
  running: 'agent.state.running',
  paused: 'agent.state.paused',
  stopped: 'agent.state.stopped',
  initializing: 'agent.state.initializing',
  incomplete: 'agent.state.incomplete',
  missing: 'agent.state.missing',
  retired: 'dashboard.graph.status.retired',
  working: 'dashboard.graph.status.working',
  asking: 'dashboard.graph.status.asking',
  done: 'dashboard.graph.status.done',
  failed: 'dashboard.graph.status.failed',
  creating: 'dashboard.graph.status.creating',
  queued: 'dashboard.graph.status.queued',
  open: 'dashboard.graph.status.open',
  closed: 'dashboard.graph.status.closed',
  settled: 'dashboard.graph.status.settled',
};

function StatusText({ status }: { status?: string }) {
  const t = useT();
  if (!status) return null;
  return <>{statusKey[status] ? t(statusKey[status]) : status}</>;
}

const handles = (
  <>
    <Handle type="target" position={Position.Left} className="!size-1.5 !min-h-0 !min-w-0 !border-0 !bg-transparent" isConnectable={false} />
    <Handle type="source" position={Position.Right} className="!size-1.5 !min-h-0 !min-w-0 !border-0 !bg-transparent" isConnectable={false} />
  </>
);

function AgentNode({ data }: NodeProps<FlowN>) {
  const t = useT();
  const n = data.node;
  const where = placementOf(n.placement);
  return (
    <div
      className={cn(
        'flex h-full w-full cursor-pointer items-center gap-2.5 rounded-lg border border-line bg-surface-raised px-2.5 transition-colors hover:border-line-vivid',
        n.retired && 'opacity-60',
      )}
      style={{ borderLeft: `3px solid ${placementColor[where.kind]}` }}
      data-graph-node={n.id}
    >
      {handles}
      <Bot className="size-4 shrink-0 text-subtle" />
      <div className="min-w-0 flex-1">
        <div className="truncate text-ui font-medium text-title">{n.title || n.name}</div>
        <div className="flex min-w-0 items-center gap-1.5 text-caption text-muted">
          <span className="size-1.5 shrink-0 rounded-full" style={{ background: statusColor(n.status) }} />
          <span className="truncate">
            <StatusText status={n.status} />
            {where.kind === 'pool' && <> · {t('dashboard.graph.pool', { name: where.name })}</>}
            {where.kind === 'machine' && <> · {t('dashboard.graph.machine', { name: where.name })}</>}
            {n.title && n.title !== n.name && <> · {n.name}</>}
          </span>
        </div>
      </div>
    </div>
  );
}

function SessionNode({ data }: NodeProps<FlowN>) {
  const t = useT();
  const n = data.node;
  return (
    <div
      className="flex h-full w-full cursor-pointer items-center gap-2 rounded-full border border-line bg-surface px-3 transition-colors hover:border-line-vivid"
      title={t('dashboard.graph.session')}
      data-graph-node={n.id}
    >
      {handles}
      <MessagesSquare className="size-3.5 shrink-0 text-subtle" />
      <span className="min-w-0 flex-1 truncate text-ui text-secondary">{n.title || n.name}</span>
      <span className="size-1.5 shrink-0 rounded-full" style={{ background: statusColor(n.status) }} />
    </div>
  );
}

function GroupNode({ data }: NodeProps<FlowN>) {
  const t = useT();
  const n = data.node;
  return (
    <div
      className="flex h-full w-full cursor-pointer items-center gap-2 rounded-md border border-dashed border-line-strong bg-surface-faint px-3 transition-colors hover:border-line-vivid"
      title={t('dashboard.graph.group')}
      data-graph-node={n.id}
    >
      {handles}
      <Split className="size-3.5 shrink-0 text-subtle" />
      <span className="min-w-0 flex-1 truncate text-ui text-secondary">{n.title || t('dashboard.graph.group')}</span>
    </div>
  );
}

function ProjectNode({ data }: NodeProps<FlowN>) {
  const t = useT();
  const n = data.node;
  const home = n.project === T.HomeProject;
  const where = placementOf(n.placement);
  return (
    <div className="h-full w-full rounded-xl border border-line bg-surface-faint" data-graph-node={n.id}>
      {handles}
      <div className="flex h-11 cursor-pointer items-center gap-2 px-4 hover:text-title">
        <FolderGit2 className="size-4 shrink-0 text-subtle" />
        <span className="min-w-0 truncate text-ui font-semibold text-title">{home ? t('dashboard.graph.home') : n.title || n.name}</span>
        {where.kind === 'pool' && <span className="shrink-0 text-caption text-muted">{t('dashboard.graph.pool', { name: where.name })}</span>}
        {!data.count && <span className="shrink-0 text-caption text-faint">{t('dashboard.graph.projectCount', { count: 0 })}</span>}
      </div>
    </div>
  );
}

const nodeTypes = { [T.GraphAgent]: AgentNode, [T.GraphSession]: SessionNode, [T.GraphGroup]: GroupNode, [T.GraphProject]: ProjectNode };

function GraphEdgeView({ id, sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition, data, markerEnd }: EdgeProps<FlowE>) {
  const t = useT();
  const edge = data!.edge;
  const messages = edge.kind === T.GraphMessages;
  const [path, labelX, labelY] = messages
    ? getBezierPath({ sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition })
    : getSmoothStepPath({ sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition, borderRadius: 8 });
  return (
    <>
      <BaseEdge id={id} path={path} markerEnd={markerEnd} style={{ ...edgeStroke[edge.kind], strokeWidth: strokeWidth(edge), opacity: messages ? 0.75 : 1 }} />
      {messages && (
        <EdgeLabelRenderer>
          <div
            className="nodrag nopan pointer-events-none absolute rounded-full border border-line bg-surface-raised px-2 py-0.5 text-caption text-secondary"
            style={{ transform: `translate(-50%, -50%) translate(${labelX}px, ${labelY}px)` }}
          >
            {t('dashboard.graph.messages', { count: edge.weight })}
          </div>
        </EdgeLabelRenderer>
      )}
    </>
  );
}

const edgeTypes = { graph: GraphEdgeView };

function toFlowEdge(e: FlowEdge): FlowE {
  return {
    ...e,
    type: 'graph',
    selectable: false,
    focusable: false,
    ...(e.data.edge.kind === T.GraphStack ? { markerEnd: { type: MarkerType.ArrowClosed, color: 'var(--ab-title)', width: 16, height: 16 } } : {}),
  };
}

// layoutOf lays a graph out with ELK, loaded with the canvas.
async function layoutOf(graph: T.Graph): Promise<{ nodes: FlowNode[]; edges: FlowEdge[] }> {
  const { default: ELK } = await import('elkjs/lib/elk.bundled.js');
  return fromElk(graph, await new ELK().layout(toElk(graph)));
}

export function GraphCanvas(props: { graph: T.Graph; onSelect: (view: View) => void }) {
  return (
    <ReactFlowProvider>
      <Canvas {...props} />
    </ReactFlowProvider>
  );
}

function Canvas({ graph, onSelect }: { graph: T.Graph; onSelect: (view: View) => void }) {
  const t = useT();
  const flow = useReactFlow();
  const [laid, setLaid] = useState<{ nodes: FlowN[]; edges: FlowE[] }>();
  // A layout that failed is thrown in render, for DashboardPanel's boundary.
  const [failed, setFailed] = useState<unknown>();
  if (failed) throw failed;
  // The shape of the graph, so a refetch that changes only a status keeps
  // the layout and fits the view only when something came or went.
  const shape = useMemo(() => graph.nodes.map((n) => n.id).join('|') + '#' + graph.edges.map((e) => e.id).join('|'), [graph]);
  useEffect(() => {
    let live = true;
    void layoutOf(graph).then((l) => {
      if (!live) return;
      setLaid({ nodes: l.nodes as FlowN[], edges: l.edges.map(toFlowEdge) });
    }, (err: unknown) => live && setFailed(err ?? new Error('layout failed')));
    return () => {
      live = false;
    };
  }, [graph]);
  useEffect(() => {
    if (laid) requestAnimationFrame(() => void flow.fitView({ padding: 0.12, duration: 200 }));
    // Only when the shape changes, not on every status.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shape, !!laid]);

  const open = (node: T.GraphNode) => {
    const to = targetOf(node);
    if (to.kind === 'project') {
      if (to.session) {
        requestReveal({ session: { project: to.project, id: to.session } });
        onSelect({ kind: 'project', project: to.project, tab: 'chat' });
      } else onSelect({ kind: 'project', project: to.project });
    } else onSelect(to);
  };

  return (
    <ReactFlow
      nodes={laid?.nodes ?? []}
      edges={laid?.edges ?? []}
      nodeTypes={nodeTypes}
      edgeTypes={edgeTypes}
      onNodeClick={(_, n) => open(n.data.node)}
      nodesDraggable={false}
      nodesConnectable={false}
      elementsSelectable={false}
      minZoom={0.1}
      maxZoom={2}
      proOptions={{ hideAttribution: true }}
      className="text-primary"
    >
      <Background gap={24} size={1} color="var(--ab-line-faint)" />
      <Panel position="top-right" className="flex gap-1">
        <CanvasButton label={t('dashboard.graph.zoomIn')} onClick={() => void flow.zoomIn({ duration: 150 })}>
          <Plus />
        </CanvasButton>
        <CanvasButton label={t('dashboard.graph.zoomOut')} onClick={() => void flow.zoomOut({ duration: 150 })}>
          <Minus />
        </CanvasButton>
        <CanvasButton label={t('dashboard.graph.fit')} onClick={() => void flow.fitView({ padding: 0.12, duration: 200 })}>
          <Maximize />
        </CanvasButton>
      </Panel>
      <Panel position="bottom-left">
        <Legend />
      </Panel>
    </ReactFlow>
  );
}

function CanvasButton({ label, onClick, children }: { label: string; onClick: () => void; children: React.ReactNode }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      onClick={onClick}
      className="flex size-7 items-center justify-center rounded-md border border-line bg-surface-raised text-secondary hover:text-title [&_svg]:size-3.5"
    >
      {children}
    </button>
  );
}

function Legend() {
  const t = useT();
  const swatch = (color: string) => <span className="h-3 w-[3px] shrink-0 rounded-full" style={{ background: color }} />;
  const line = (style: CSSProperties) => (
    <svg width="22" height="6" className="shrink-0" aria-hidden>
      <line x1="1" y1="3" x2="21" y2="3" style={{ ...style, strokeWidth: 2 }} />
    </svg>
  );
  const item = 'flex items-center gap-1.5';
  return (
    <div className="flex max-w-[calc(100vw-4rem)] flex-wrap gap-x-4 gap-y-1 rounded-lg border border-line-faint bg-surface-raised px-3 py-2 text-caption text-muted">
      <span className={item}>{swatch(placementColor.local)}{t('dashboard.graph.legend.local')}</span>
      <span className={item}>{swatch(placementColor.pool)}{t('dashboard.graph.legend.pool')}</span>
      <span className={item}>{swatch(placementColor.machine)}{t('dashboard.graph.legend.machine')}</span>
      <span className={item}>{line(edgeStroke[T.GraphStack])}{t('dashboard.graph.legend.stack')}</span>
      <span className={item}>{line(edgeStroke[T.GraphMade])}{t('dashboard.graph.legend.made')}</span>
      <span className={item}>{line(edgeStroke[T.GraphFanOut])}{t('dashboard.graph.legend.fanOut')}</span>
      <span className={item}>{line(edgeStroke[T.GraphMessages])}{t('dashboard.graph.legend.messages')}</span>
    </div>
  );
}
