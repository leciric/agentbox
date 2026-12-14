import type { ElkExtendedEdge, ElkNode } from 'elkjs/lib/elk-api';
import * as T from '../../shared/api.ts';

// The Home Dashboard's Graph (components/dashboard/GraphView.tsx): the
// daemon's GET /v1/graph laid out by ELK and drawn by React Flow. These
// helpers are the part with no React in it: how big each node is, the ELK
// graph with every project a box holding its agents, sessions and groups,
// and React Flow's nodes and edges back out of ELK's positions.

// Placement is where an agent runs, as its colour says: this machine, a
// pool (name), or another machine (name).
export type Placement = { kind: 'local' | 'pool' | 'machine'; name: string };

export function placementOf(placement?: string): Placement {
  if (placement?.startsWith(T.GraphPoolPrefix)) return { kind: 'pool', name: placement.slice(T.GraphPoolPrefix.length) };
  if (placement?.startsWith(T.GraphMachinePrefix)) return { kind: 'machine', name: placement.slice(T.GraphMachinePrefix.length) };
  return { kind: 'local', name: '' };
}

// Node sizes, which ELK lays out with and the node components fill.
export const nodeSize: Record<string, { width: number; height: number }> = {
  [T.GraphAgent]: { width: 208, height: 54 },
  [T.GraphSession]: { width: 184, height: 38 },
  [T.GraphGroup]: { width: 168, height: 38 },
  // A project with nothing in it.
  [T.GraphProject]: { width: 208, height: 48 },
};

// projectPadding leaves the top of a project's box for its name.
export const projectPadding = '[top=44,left=16,bottom=16,right=16]';

// GraphFilter is what the dashboard shows of a graph: projects with nothing
// in them and nothing joining them can be left out.
export type GraphFilter = { emptyProjects: boolean; home?: boolean };

// visible is the graph without what the filter leaves out.
// With home false, the Home project's nodes and every edge touching them go.
export function visible(graph: T.Graph, filter: GraphFilter): T.Graph {
  if (filter.home === false) {
    const nodes = graph.nodes.filter((n) => n.project !== T.HomeProject);
    const ids = new Set(nodes.map((n) => n.id));
    graph = { ...graph, nodes, edges: graph.edges.filter((e) => ids.has(e.source) && ids.has(e.target)) };
  }
  if (filter.emptyProjects) return graph;
  const used = new Set<string>();
  for (const n of graph.nodes) if (n.kind !== T.GraphProject) used.add(n.project);
  for (const e of graph.edges) {
    if (e.kind === T.GraphMessages) {
      used.add(projectOfID(graph, e.source));
      used.add(projectOfID(graph, e.target));
    }
  }
  const nodes = graph.nodes.filter((n) => n.kind !== T.GraphProject || used.has(n.project));
  const ids = new Set(nodes.map((n) => n.id));
  return { ...graph, nodes, edges: graph.edges.filter((e) => ids.has(e.source) && ids.has(e.target)) };
}

function projectOfID(graph: T.Graph, id: string): string {
  return graph.nodes.find((n) => n.id === id)?.project ?? '';
}

// toElk is the graph as ELK takes it: a box per project, holding its other
// nodes, and every edge at the root (hierarchyHandling INCLUDE_CHILDREN lets
// ELK route edges in and out of the boxes).
export function toElk(graph: T.Graph): ElkNode {
  const boxes = new Map<string, ElkNode>();
  const root: ElkNode = {
    id: 'root',
    layoutOptions: {
      'elk.algorithm': 'layered',
      'elk.direction': 'RIGHT',
      'elk.hierarchyHandling': 'INCLUDE_CHILDREN',
      'elk.layered.spacing.nodeNodeBetweenLayers': '56',
      'elk.spacing.nodeNode': '20',
      'elk.spacing.componentComponent': '40',
      'elk.separateConnectedComponents': 'true',
      'elk.aspectRatio': '1.8',
    },
    children: [],
    edges: [],
  };
  for (const n of graph.nodes) {
    if (n.kind !== T.GraphProject) continue;
    const box: ElkNode = {
      id: n.id,
      ...nodeSize[T.GraphProject],
      layoutOptions: { 'elk.padding': projectPadding, 'elk.algorithm': 'layered', 'elk.direction': 'RIGHT' },
      children: [],
    };
    boxes.set(n.project, box);
    root.children!.push(box);
  }
  for (const n of graph.nodes) {
    if (n.kind === T.GraphProject) continue;
    const child: ElkNode = { id: n.id, ...(nodeSize[n.kind] ?? nodeSize[T.GraphAgent]) };
    const box = boxes.get(n.project);
    if (box) box.children!.push(child);
    else root.children!.push(child);
  }
  // An empty box keeps its own size; ELK sizes the others to what they hold.
  for (const box of boxes.values()) {
    if (box.children!.length > 0) {
      delete box.width;
      delete box.height;
    }
  }
  root.edges = graph.edges.map((e): ElkExtendedEdge => ({ id: e.id, sources: [e.source], targets: [e.target] }));
  return root;
}

// FlowNode and FlowEdge are the parts of React Flow's Node and Edge built
// here, so these helpers need no React Flow.
export type FlowNode = {
  id: string;
  type: string;
  position: { x: number; y: number };
  data: { node: T.GraphNode; count?: number };
  parentId?: string;
  width?: number;
  height?: number;
  style?: { width: number; height: number };
  zIndex?: number;
};
export type FlowEdge = {
  id: string;
  source: string;
  target: string;
  type?: string;
  data: { edge: T.GraphEdge };
  zIndex?: number;
};

// fromElk turns ELK's layout back into React Flow's nodes, each project's
// before what it holds, as React Flow wants a parent first, with positions
// relative to it.
export function fromElk(graph: T.Graph, laid: ElkNode): { nodes: FlowNode[]; edges: FlowEdge[] } {
  const byID = new Map(graph.nodes.map((n) => [n.id, n]));
  const nodes: FlowNode[] = [];
  const add = (e: ElkNode, parentId?: string) => {
    const node = byID.get(e.id);
    if (!node) return;
    const width = e.width ?? nodeSize[node.kind]?.width ?? 0;
    const height = e.height ?? nodeSize[node.kind]?.height ?? 0;
    const flow: FlowNode = {
      id: e.id,
      type: node.kind,
      position: { x: e.x ?? 0, y: e.y ?? 0 },
      data: { node },
      width,
      height,
      ...(parentId ? { parentId } : {}),
    };
    if (node.kind === T.GraphProject) {
      flow.style = { width, height };
      flow.data.count = e.children?.length ?? 0;
      flow.zIndex = 0;
    } else {
      flow.zIndex = 1;
    }
    nodes.push(flow);
    for (const c of e.children ?? []) add(c, e.id);
  };
  for (const c of laid.children ?? []) add(c);
  const edges = graph.edges.map((edge): FlowEdge => ({
    id: edge.id,
    source: edge.source,
    target: edge.target,
    type: edge.kind,
    data: { edge },
    // Above the project boxes, so an edge between two shows over both.
    zIndex: 2,
  }));
  return { nodes, edges };
}

// strokeWidth is how thick a messages edge is: 1.5 for one message, up to 6
// for a lot of them, growing with the logarithm so a busy pair doesn't
// swallow the rest.
export function strokeWidth(edge: T.GraphEdge): number {
  if (edge.kind !== T.GraphMessages) return 1.5;
  return Math.min(6, 1.5 + Math.log2(Math.max(1, edge.weight)));
}

// counts is how many of each kind the graph has, for the dashboard's line
// above it.
export function counts(graph: T.Graph): { projects: number; agents: number; stacks: number } {
  let projects = 0;
  let agents = 0;
  for (const n of graph.nodes) {
    if (n.kind === T.GraphProject) projects++;
    else if (n.kind === T.GraphAgent) agents++;
  }
  return { projects, agents, stacks: graph.edges.filter((e) => e.kind === T.GraphStack).length };
}

// GraphTarget is where clicking a node goes: an agent's page, a past
// agent's, a project's (its chat, at a session), a group's comparison, or
// the Home chat.
export type GraphTarget =
  | { kind: 'agent'; ref: string }
  | { kind: 'pastAgents'; ref: string }
  | { kind: 'project'; project: string; session?: string }
  | { kind: 'group'; id: string }
  | { kind: 'homeChat' };

export function targetOf(node: T.GraphNode): GraphTarget {
  if (node.project === T.HomeProject) return { kind: 'homeChat' };
  switch (node.kind) {
    case T.GraphAgent:
      if (!node.ref) return { kind: 'project', project: node.project }; // on another machine
      return node.retired ? { kind: 'pastAgents', ref: node.ref } : { kind: 'agent', ref: node.ref };
    case T.GraphSession:
      return { kind: 'project', project: node.project, session: node.name };
    case T.GraphGroup:
      return { kind: 'group', id: node.name };
    default:
      return { kind: 'project', project: node.project };
  }
}
