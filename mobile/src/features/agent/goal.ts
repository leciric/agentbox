import type * as T from '../../shared/api.ts';

// An agent's goal as the app edits it (components/GoalEditor.tsx).

// A goal as its fields edit it (internal/api/goal.go's GoalSpec): the
// objective, commands that must exit 0 (one a line), and the budget ("" is
// the default, 10).
export interface GoalDraft {
  objective: string;
  commands: string;
  budget: string;
}

export const emptyGoal: GoalDraft = { objective: '', commands: '', budget: '' };

// GoalMaxBudget is api.MaxGoalBudget.
export const GoalMaxBudget = 50;

// draftOf is a goal's fields, from the goal an agent has: an AgentBox goal's
// checks and budget, a tool's only its objective.
export function draftOf(goal?: T.AgentGoal): GoalDraft {
  if (!goal || goal.status === 'cleared') return emptyGoal;
  const checks = goal.source === 'agentbox' ? (goal.checks ?? []) : [];
  return {
    objective: goal.objective,
    commands: checks.filter((c) => c.kind === 'command').map((c) => c.command ?? '').join('\n'),
    budget: goal.source === 'agentbox' && goal.budget ? String(goal.budget) : '',
  };
}

// specOf is the goal the API takes, or undefined with no objective.
export function specOf(d: GoalDraft): T.GoalSpec | undefined {
  const objective = d.objective.trim();
  if (!objective) return undefined;
  const checks: T.GoalCheck[] = [];
  for (const line of d.commands.split('\n')) {
    if (line.trim()) checks.push({ kind: 'command', command: line.trim() });
  }
  const budget = Number(d.budget);
  return { objective, checks: checks.length ? checks : undefined, budget: Number.isInteger(budget) && budget > 0 ? budget : undefined };
}

// commandChecks are a goal's checks AgentBox still runs: a goal's chat row
// kept from before pr_open and ci_green were removed may still list them.
export const commandChecks = (checks?: T.GoalCheck[]) => (checks ?? []).filter((c) => c.kind === 'command');

// budgetOK says whether the budget field holds what the daemon takes.
export const budgetOK = (d: GoalDraft) => d.budget.trim() === '' || (/^\d+$/.test(d.budget.trim()) && Number(d.budget) >= 1 && Number(d.budget) <= GoalMaxBudget);
