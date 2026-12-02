// "Stop project", in a project's sidebar menu: which of its agents it stops.
// Worked out here, apart from the component, so it can be tested without a DOM.
import { LeadName, type Agent } from '../../shared/api.ts';

// runningRefs are the refs of the project's agents that are running now. Its
// lead chat is no agent of this list's: it runs on the host and stays.
export function runningRefs(agents: readonly Agent[], project: string): string[] {
  return agents.filter((a) => a.project === project && a.name !== LeadName && a.state === 'running').map((a) => a.ref);
}
