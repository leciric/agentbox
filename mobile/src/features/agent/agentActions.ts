// Which of an agent's lifecycle buttons apply to its current state, and
// whether it has a chat at all — the one rule AgentView's own buttons and the
// right-click menu (AgentContextMenu) both draw from, so the two never drift
// apart on what an agent's state allows.
import type * as T from '../../shared/api.ts';

export type LifecycleAction = 'pause' | 'resume' | 'start' | 'stop';

// pooled is an agent whose machine is a pool's pod, which can't be paused:
// a pod is there or it isn't. One starting, waiting for a runner, can be
// stopped, which takes it out of the pool's queue.
export function lifecycleActions(state: string, pooled = false): LifecycleAction[] {
  const actions: LifecycleAction[] = [];
  if (state === 'running' && !pooled) actions.push('pause');
  if (state === 'paused') actions.push('resume');
  if (state === 'stopped') actions.push('start');
  if (state === 'running' || state === 'paused' || state === 'starting') actions.push('stop');
  return actions;
}

// An agent you use through the chat opens on it; one you use from the terminal has no Chat tab.
export function usesChat(agent: Pick<T.Agent, 'ai' | 'interface'>): boolean {
  return agent.ai !== 'none' && agent.interface === 'chat';
}

// An agent's Desktop is its machine's display: there's one to open only while the machine runs.
export function canOpenDesktop(state: string): boolean {
  return state === 'running';
}
