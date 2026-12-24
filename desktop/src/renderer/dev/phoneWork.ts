// The to-dos, schedules and new agents of the phone's preview (dev/phone.tsx):
// a made-up daemon for them, which keeps what the phone does and tells it so
// with the daemon's events. A new agent takes a moment to be made; one whose
// task says "fail" can't be.
import * as T from '../../shared/api';

type Host = {
  project: string;
  agents: T.Agent[];
  agentOf: (name: string, project: string, over: Partial<T.Agent>) => T.Agent;
  emit: (type: string, data: unknown) => void;
};
type Json = Record<string, unknown>;

const at = (ago: number) => new Date(Date.now() - ago).toISOString();
const minute = 60_000;
const hour = 60 * minute;

export const phoneSettings = { claudeModelChoices: [
    { value: 'default', name: 'Default (recommended)' },
    { value: 'opus', name: 'Opus' },
    { value: 'sonnet', name: 'Sonnet' },
    { value: 'haiku', name: 'Haiku' },
  ], claudeModels: [] };

export function phoneWork({ project, agents, agentOf, emit }: Host) {
  let next = 40;
  const todo = (id: string, text: string, over: Partial<T.Todo> = {}): T.Todo => ({ id, project, text, done: false, position: 0, createdBy: 'user', createdAt: at(hour), updatedAt: at(hour), ...over });
  let todos = [
    todo('t1', 'Show the agent’s branch in the pull request card'),
    todo('t2', 'Reminders page with tests', { agent: 'agent-12' }),
    todo('t3', 'Look into why the upload test in web/src/features/reminders/upload-attachments-integration.test.tsx fails about once in twenty runs on CI', { createdBy: 'lead' }),
    todo('t4', 'Write the release notes for 0.21'),
    todo('t5', 'Bump Go to 1.27', { done: true }),
    todo('t6', 'Remove the old onboarding', { done: true }),
  ];
  const run = (id: string, schedule: string, title: string, over: Partial<T.ScheduleRun>): T.ScheduleRun => ({ id, schedule, title, trigger: 'schedule', ranAt: at(hour), outcome: 'agent', ...over });
  let runs = [
    run('r4', 's4', 'Hourly CI check', { outcome: 'nothing', ranAt: at(hour / 2) }),
    run('r1', 's1', 'Nightly dependency audit', { agent: 'agent-20', ranAt: at(9 * hour) }),
    run('r2', 's3', 'Fix CI on main', { trigger: 'event', ranAt: at(26 * hour), outcome: 'failed', error: 'this project already runs 6 agents, and 4 are waiting' }),
    run('r3', 's2', 'Release checks', { outcome: 'sent', chatItem: 'x', ranAt: at(4 * 24 * hour) }),
  ];
  const schedule = (id: string, over: Partial<T.Schedule>): T.Schedule => ({ id, project, title: '', task: '', kind: 'cron', timezone: 'UTC', describe: '', target: 'agent', paused: false, runs: 0, createdBy: 'user', createdAt: at(hour), updatedAt: at(hour), ...over });
  let schedules = [
    schedule('s1', { title: 'Nightly dependency audit', task: 'Check the dependencies for known vulnerabilities and open a pull request with the fixes.', cron: '0 3 * * *', nextRun: at(-15 * hour), precheck: 'test -f package-lock.json' }),
    schedule('s4', { title: 'Hourly CI check', task: 'Watch CI on main and tell me what failed.', kind: 'every', everyMinutes: 60, target: 'lead', quietIfNothing: true, nextRun: at(-hour / 2) }),
    schedule('s2', { title: 'Release checks', task: 'Run the release checks.', cron: '0 10 * * 5', target: 'lead', paused: true }),
    schedule('s3', { title: 'Fix CI on main', task: 'Find out why CI failed and fix it.', kind: 'event', event: 'ci_failed' }),
  ];
  const shown = () => schedules.map((s) => ({ ...s, lastRun: runs.find((r) => r.schedule === s.id), runs: runs.filter((r) => r.schedule === s.id).length }));
  const changed = (type: string) => emit(type, { project });
  const create = (task: string, title: string, made: (name: string) => void): T.Job => {
    const job: T.Job = { id: `job${++next}`, kind: 'create', target: project, status: T.JobRunning, createdAt: at(0) };
    setTimeout(() => {
      const name = `agent-${next}`;
      if (/\bfail\b/i.test(task)) return emit('job', { ...job, status: T.JobFailed, error: 'the disk is full' });
      agents.unshift(agentOf(name, project, { title: title || task.split('\n')[0].slice(0, 60), chat: 'running', createdAt: at(0) }));
      made(name);
      emit('job', { ...job, status: T.JobSucceeded, result: { name } });
    }, 2_500);
    return job;
  };
  const kindOf = (req: Json): Partial<T.Schedule> => {
    if (req.cron) return { kind: 'cron', cron: String(req.cron), nextRun: at(-8 * hour) };
    if (req.at) return { kind: 'once', at: String(req.at), nextRun: String(req.at) };
    if (req.every) return { kind: 'every', everyMinutes: parseInt(String(req.every)) * ({ m: 1, h: 60, d: 1440 }[String(req.every).slice(-1)] ?? 1), nextRun: at(-hour) };
    if (req.on) return { kind: 'event', event: String(req.on), eventLabel: String(req.label ?? '') };
    return {};
  };
  const said = (req: Json) => Object.fromEntries(['title', 'task', 'target', 'session', 'model', 'effort', 'paused', 'timezone', 'graceMinutes', 'quietIfNothing'].flatMap((k) => (k in req ? [[k, req[k]]] : [])));

  // answer is what a route here answers with: [status, body], or undefined
  // when it isn't one of these.
  return (method: string, route: string, req: Json): [number, unknown] | undefined => {
    if (method === 'POST' && route === '/v1/agents') return [202, create(String(req.task), String(req.title ?? ''), () => {})];
    const m = /^\/v1\/projects\/([^/]+)\/(todos|schedules)(?:\/([^/]+))?(?:\/(start|run))?$/.exec(route);
    if (!m) return undefined;
    const [, of, what, id, act] = m;
    if (decodeURIComponent(of) !== project) return method === 'GET' ? [200, []] : [404, { error: 'not found' }];
    if (what === 'todos') {
      if (method === 'GET') return [200, todos];
      if (id === 'order') {
        todos = (req.ids as string[]).map((x, i) => ({ ...todos.find((y) => y.id === x)!, position: i + 1 }));
        return [200, todos];
      }
      const one = todos.find((x) => x.id === id);
      if (act === 'start' && one) {
        const job = create(String(req.task ?? one.text), one.text, (name) => {
          todos = todos.map((x) => (x.id === id ? { ...x, agent: name } : x));
          changed('todo');
        });
        todos = todos.map((x) => (x.id === id ? { ...x, job: job.id } : x));
        return [202, { todo: { ...one, job: job.id }, job }];
      }
      if (method === 'POST') {
        const made = todo(`t${++next}`, String(req.text));
        todos = [...todos, made];
        return [201, made];
      }
      if (method === 'PATCH') todos = todos.map((x) => (x.id === id ? { ...x, ...req } : x));
      if (method === 'DELETE') todos = todos.filter((x) => x.id !== id);
      return [200, todos.find((x) => x.id === id) ?? null];
    }
    if (method === 'GET') return [200, id === 'runs' ? runs : shown()];
    const one = schedules.find((x) => x.id === id);
    if (act === 'run' && one) {
      const ran = run(`r${++next}`, one.id, one.title, { trigger: 'manual', ranAt: at(0), ...(one.target === 'agent' ? { agent: 'agent-12' } : { outcome: 'sent', chatItem: 'x' }) });
      runs = [ran, ...runs];
      return [200, ran];
    }
    if (method === 'POST') {
      const made = schedule(`s${++next}`, { ...said(req), ...kindOf(req), title: String(req.title || req.task) });
      schedules = [...schedules, made];
      return [201, made];
    }
    if (method === 'PATCH') schedules = schedules.map((x) => (x.id === id ? { ...x, ...said(req), ...kindOf(req) } : x));
    if (method === 'DELETE') schedules = schedules.filter((x) => x.id !== id);
    return [200, schedules.find((x) => x.id === id) ?? null];
  };
}
