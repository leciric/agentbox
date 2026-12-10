import type * as T from '../../shared/api';

// The AI tools a project's agents can run, in the order its settings list them.
export const agentTools = ['claude', 'codex', 'opencode', 'cursor', 'gemini', 'copilot'] as const;
export type AgentTool = (typeof agentTools)[number];

// usedTools is the AI tools a project uses: the one its new agents run (Claude
// Code when it names none), and any of its agents run now. The project's
// Accounts settings show a row for each and fold the others away. The lead
// chat's own tool isn't known here; its account row is one click away under
// Other tools.
export function usedTools(project: Pick<T.Project, 'name' | 'agentTool'>, agents?: Pick<T.Agent, 'project' | 'ai'>[]): Set<AgentTool> {
  const used = new Set<AgentTool>([(project.agentTool || 'claude') as AgentTool]);
  for (const agent of agents ?? []) {
    if (agent.project === project.name && (agentTools as readonly string[]).includes(agent.ai)) used.add(agent.ai as AgentTool);
  }
  return used;
}
