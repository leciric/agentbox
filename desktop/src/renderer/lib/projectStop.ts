// "Stop project", in a project's sidebar menu: which of its agents it stops.
// Worked out here, apart from the component, so it can be tested without a DOM.
import { LeadName, type Agent, type Job, type StopAgentFailure, type StopAgentsResult } from '../../shared/api.ts';

// runningRefs are the refs of the project's agents whose machines are up now:
// running or paused, as the daemon's bulk stop takes them (a paused machine
// still holds its memory). Its lead chat is no agent of this list's: it runs
// on the host and stays.
export function runningRefs(agents: readonly Agent[], project: string): string[] {
  return agents.filter((a) => a.project === project && a.name !== LeadName && (a.state === 'running' || a.state === 'paused')).map((a) => a.ref);
}

// stopFailures are the agents a finished stop job left running, each with
// why. The job's result lists them when only some failed; when the job failed
// as a whole, with no list, every one of refs failed with the job's error.
export function stopFailures(job: Pick<Job, 'status' | 'error' | 'result'>, refs: readonly string[], fallback: string): StopAgentFailure[] {
  const result = job.result as StopAgentsResult | undefined;
  if (result?.failed?.length) return [...result.failed];
  if (job.status === 'succeeded') return [];
  return refs.map((ref) => ({ ref, error: job.error || fallback }));
}
