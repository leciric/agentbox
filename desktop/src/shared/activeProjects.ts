// Which projects have something going on, and where each agent stands, as the
// desktop's sidebar reads them (renderer/lib/leadFirst.ts) and both phone
// apps group their projects by (homeGroups.ts).
import type * as T from './api.ts';

// AgentSt is where an agent stands in the sidebar: it asks you something
// (a question, a credential, a permission), stopped on an error, is ready
// for you to review, is working, or is done (settled, reviewed, asleep).
export type AgentSt = 'needs' | 'error' | 'review' | 'working' | 'done';

export type StContext = {
  // Agents ready to review (T.ReviewItem refs).
  review: ReadonlySet<string>;
  // Agents with a question or a credential request waiting on the user.
  asking: ReadonlySet<string>;
};

// changesPending is whether the agent is still on changes the user asked
// for from the review (T.Agent.changesRequested): set until its turn ends.
export function changesPending(a: Pick<T.Agent, 'changesRequested' | 'chat'>): boolean {
  return !!a.changesRequested && (a.chat === 'running' || a.chat === 'starting' || a.chat === 'waiting');
}

// stOf is agentSt from the tone the app's own chatLabel gives the agent.
export function stOf(a: T.Agent, tone: string, ctx: StContext): AgentSt {
  if (tone === 'urgent' || ctx.asking.has(a.ref)) return 'needs';
  if (changesPending(a)) return 'working';
  // Paused on a usage limit: it resumes by itself, so nobody has to look.
  if (a.outcome === 'limited' && a.chat !== 'running') return 'working';
  // One that failed and finished is in review, with its outcome.
  if (ctx.review.has(a.ref)) return 'review';
  if (tone === 'error') return 'error';
  // Held back by the VM's memory (tone 'warning', agentStatus.memoryHold) is
  // mid-run: it was read as done, and the daemon's memory pressure flipping
  // it in and out of the hold made its project blink in and out of the list.
  if (tone === 'live' || tone === 'warning' || a.chat === 'starting') return 'working';
  // Queued (its project runs as many agents as it may) is quiet, but in line
  // to work: it starts by itself, so it sits with the working ones, not
  // folded away with the done.
  if (a.state === 'queued') return 'working';
  return 'done';
}

// live is whether an agent belongs in the sidebar: at work, asking, stopped
// on an error or ready to review. A finished one is in Past agents (#296).
export const live = (st: AgentSt) => st !== 'done';

// leadBusy is whether a lead's chat is mid-turn: thinking, running tools or
// answering.
export const leadBusy = (chat: string | undefined) => chat === 'running';

// foldLeads is each project's lead state with its sessions folded in, so a
// session that isn't the one the chat shows still counts: any waiting on a
// permission makes it 'waiting', else any running or starting makes it
// 'running', else the chat's own. sessions go by names, one list each.
export function foldLeads(leads: ReadonlyMap<string, string | undefined>, names: readonly string[], sessions: readonly (readonly { chat?: string }[] | undefined)[]): Map<string, string | undefined> {
  const out = new Map(leads);
  names.forEach((name, i) => {
    const mine = sessions[i] ?? [];
    if (mine.some((s) => s.chat === 'waiting')) out.set(name, 'waiting');
    else if (mine.some((s) => s.chat === 'running' || s.chat === 'starting')) out.set(name, 'running');
  });
  return out;
}

// activeProjects is the projects with something going on, which the sidebar
// lists above the Idle list: a lead mid-turn or waiting on the user's
// permission, a live agent (at work, asking, failed or to review), or a
// question to the user from an agent that still exists (asks, by ref): one
// from a destroyed agent can never be answered.
export function activeProjects(rows: readonly { agent: Pick<T.Agent, 'project' | 'name'>; st: AgentSt }[], leads: ReadonlyMap<string, string | undefined>, asks: Iterable<string>): Set<string> {
  const out = new Set<string>();
  for (const [project, chat] of leads) if (leadBusy(chat) || chat === 'waiting') out.add(project);
  for (const r of rows) if (live(r.st)) out.add(r.agent.project);
  const refs = new Set(rows.map((r) => `${r.agent.project}/${r.agent.name}`));
  for (const ref of asks) if (refs.has(ref)) out.add(ref.split('/')[0]);
  return out;
}
