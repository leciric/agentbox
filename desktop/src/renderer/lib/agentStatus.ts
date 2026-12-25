// The vocabulary for what an agent (or a project's agents, taken together) is
// up to right now. The rail, the sidebar, and anything else that summarizes
// agent activity should read from here rather than inventing their own words
// for the same states, so a glance at one means the same thing as a glance
// at the other.
import { useQuery } from '@tanstack/react-query';
import type * as T from '../../shared/api';
import { formatNumber, formatTime, t, type MessageKey } from '../../shared/i18n/index.ts';
import { api } from './api.ts';
import { humanBytes } from './utils.ts';
import { poolQueueLabel } from './placement.ts';

export type StatusTone = 'urgent' | 'error' | 'warning' | 'live' | 'muted';

export function chatLabel(agent: T.Agent): { text: string; tone: StatusTone } {
  // Being made comes before anything its chat says: nothing can need you yet.
  // A pool agent waits for a runner in its pool's queue first.
  const queued = poolQueueLabel(agent);
  if (queued) return { text: queued, tone: 'live' };
  if (agent.state === 'initializing' && agent.waitingForImage) return { text: t('agent.status.waitingForImage'), tone: 'live' };
  // Its whole machine paused for memory, or waiting for the memory to boot
  // (Settings → Experimental): before anything its chat says, which waits too.
  const machine = machineHold(agent);
  if (machine) return { text: machine.text, tone: 'warning' };
  const hold = onHold(agent);
  if (hold) return { text: hold.text, tone: agent.hold === 'idle' ? 'muted' : 'warning' };
  // Waiting in the project's queue (agents running at once): its place in line.
  if (agent.state === 'queued') return { text: t('agent.status.queued', { n: agent.queuePosition ?? 1 }), tone: 'muted' };
  if (agent.state === 'initializing') return { text: t('agent.status.initializing'), tone: 'live' };
  // Its pool's hub can't be reached: what follows is only what it last was.
  if (agent.unreachable) return { text: t('agent.status.unreachable'), tone: 'warning' };
  // Its machine on its way up: a pool's pod its runner is connecting.
  if (agent.state === 'starting') return { text: t('agent.status.starting'), tone: 'live' };
  if (agent.chat === 'waiting') return { text: t('agent.status.needsYou'), tone: 'urgent' };
  if (agent.state === 'incomplete') return { text: t('agent.status.needsAttention'), tone: 'error' };
  if (agent.state === 'missing') return { text: t('agent.status.missing'), tone: 'error' };
  // A stalled turn still says running: the daemon's stall watch found no
  // progress on it for long enough that it is stuck, not working.
  if (agent.chat === 'running' && agent.stalledSince) return { text: t('agent.status.stalled'), tone: 'error' };
  // The VM is short of memory and the agent's tests or builds are held back
  // (T.Agent.memory): paused mid-run, or not yet started.
  const held = memoryHold(agent);
  if (held) return { text: held.text, tone: 'warning' };
  if (agent.chat === 'running') return { text: t('agent.status.working'), tone: 'live' };
  // Its turn ended on work it left running — a background command, a
  // monitor, a watcher — whose end wakes it to carry on. Not idle, and not
  // finished: live, so the rail keeps it out of Finished.
  if (awaiting(agent)) return { text: t('agent.status.awaiting'), tone: 'live' };
  // The AI tool exited, mid-turn or not: nothing runs until somebody sends
  // it a message, which isn't the same as idle.
  if (agent.state === 'running' && agent.chat === 'error') return { text: t('agent.status.chatStopped'), tone: 'error' };
  // A turn AgentBox's restart cut short, being carried on: its machine may
  // still be starting.
  if (agent.outcome === 'resuming' && agent.state !== 'paused') return { text: t('agent.status.resuming'), tone: 'live' };
  // Cut short by the AI tool's usage limit: paused, not finished or failed,
  // and carried on by AgentBox when the limit resets.
  if (agent.state === 'running' && agent.outcome === 'limited') return { text: limitedText(agent), tone: 'warning' };
  // How its last turn left it, as the daemon judged it (T.Agent.outcome): a
  // question in its own words waits on somebody, and a turn that died
  // mid-work isn't idle.
  if (agent.state === 'running' && agent.chat !== 'starting') {
    if (agent.outcome === 'asking') return { text: t('agent.status.asking'), tone: 'urgent' };
    if (agent.outcome === 'failed') return { text: t('agent.status.failed'), tone: 'error' };
    // Idle reclaim froze what it left running (T.Agent.reclaimed).
    if (agent.reclaimed === 'frozen') return { text: t('agent.status.reclaimed'), tone: 'muted' };
    if (agent.outcome === 'done') return { text: t('agent.status.done'), tone: 'muted' };
  }
  if (agent.state === 'running') return { text: agent.chat === 'starting' ? t('agent.status.starting') : t('agent.status.idle'), tone: 'muted' };
  if (agent.state === 'paused') return { text: t('agent.status.paused'), tone: 'muted' };
  // Stopped by idle reclaim after it finished: a message starts it again.
  if (agent.reclaimed === 'stopped') return { text: t('agent.status.reclaimed'), tone: 'muted' };
  return { text: t('agent.status.stopped'), tone: 'muted' };
}

// limitedText is "Paused: usage limit, resumes at 4:11 PM", without the time
// when AgentBox won't resume it by itself.
function limitedText(agent: Pick<T.Agent, 'outcomeUntil'>): string {
  if (!agent.outcomeUntil) return t('agent.status.limitedNoTime');
  return t('agent.status.limited', { time: formatTime(agent.outcomeUntil, { hour: '2-digit', minute: '2-digit' }) });
}

// statusTip is what chatLabel's words leave out, for a tooltip: what holds
// its commands for memory, the question it asked, the error it stopped on.
export function statusTip(agent: Pick<T.Agent, 'state' | 'unreachable' | 'waiting' | 'chat' | 'memory' | 'outcome' | 'outcomeNote' | 'reclaimed' | 'hold'>): string | undefined {
  if (agent.state === 'queued' && agent.waiting) return agent.waiting;
  const machine = machineHold(agent);
  if (machine) return machine.tip;
  const hold = onHold(agent);
  if (hold) return hold.tip;
  if (agent.unreachable) return t('agent.status.unreachableTip');
  const held = memoryHold(agent);
  if (held) return held.tip;
  if (agent.chat !== 'running' && agent.reclaimed === 'frozen') return t('agent.status.reclaimedFrozenTip');
  if (agent.reclaimed === 'stopped') return t('agent.status.reclaimedStoppedTip');
  if (agent.chat === 'running' || !agent.outcomeNote) return undefined;
  if (agent.outcome === 'asking') return t('agent.status.askingTip', { question: agent.outcomeNote });
  if (agent.outcome === 'failed') return agent.outcomeNote;
  return undefined;
}

// memoryHold is what holds an agent, in words, with the sentences that
// explain it for a tooltip: its machine (machineHold), or, with pausing
// whole agents on, its heavy commands paused for memory, what holds them now
// and that swap is full when it is (T.MemoryHold.why). Nothing else holds
// them: they start at once. undefined when nothing is held.
export function memoryHold(agent: Pick<T.Agent, 'state' | 'memory'>): { text: string; tip: string } | undefined {
  const held = agent.memory;
  if (held?.machine) return machineHold(agent);
  if (agent.state !== 'running' || !held) return undefined;
  const why = memoryWhy(held);
  const tip = (key: MessageKey) => (why ? `${t(key)} ${why}` : t(key));
  if ((held.paused ?? 0) > 0) {
    if (held.swapFull) return { text: t('agent.status.memoryPausedSwapFull'), tip: `${tip('agent.status.memoryPausedTip')} ${t('agent.status.memorySwapFull')}` };
    return { text: t('agent.status.memoryPaused'), tip: tip('agent.status.memoryPausedTip') };
  }
  return undefined;
}

// machineHold is what holds an agent's machine: "On hold: starting" for the
// few seconds its boot waits its turn, "On hold: waiting for your computer"
// while the user's computer is below its hard floor, and, with pausing whole
// agents for memory on (Settings → Experimental), "Paused: waiting for
// memory, 3rd in line" while it is frozen and "On hold: waiting for memory,
// 2nd in line" while it waits to boot, with what holds it for a tooltip.
// Nothing else waits for memory. undefined when nothing holds it.
export function machineHold(agent: Pick<T.Agent, 'memory'>): { text: string; tip: string } | undefined {
  const held = agent.memory;
  if (!held?.machine) return undefined;
  const place = (held.ahead ?? 0) + 1;
  const why = memoryWhy(held);
  const tip = (key: MessageKey) => (why ? `${t(key)} ${why}` : t(key));
  if (held.machine === 'paused' && held.swapFull) {
    return { text: t('agent.status.machinePausedSwapFull', { place }), tip: `${tip('agent.status.machinePausedTip')} ${t('agent.status.memorySwapFull')}` };
  }
  if (held.machine === 'paused') return { text: t('agent.status.machinePaused', { place }), tip: tip('agent.status.machinePausedTip') };
  // Waiting to boot: On hold, machine stopped (T.Agent.hold), for its turn or
  // the user's computer; with pausing whole agents on, for memory.
  if (held.machine === 'waiting' && held.why === 'host') return { text: t('agent.status.onHoldHost'), tip: t('agent.status.onHoldHostTip') };
  if (held.machine === 'waiting' && held.why === 'turn') return { text: t('agent.status.onHoldBoot'), tip: t('agent.status.bootTurnTip') };
  if (held.machine === 'waiting') return { text: t('agent.status.onHoldMemory', { place }), tip: tip('agent.status.onHoldMemoryTip') };
  return undefined;
}

// onHold is an agent On hold that the daemon doesn't hold in line now
// (T.Agent.hold): after sitting idle, until something touches it; after
// AgentBox stopped unexpectedly, until you resume it (RestartHoldNotice); or
// to boot, before a restarted daemon starts it again. undefined otherwise.
export function onHold(agent: Pick<T.Agent, 'hold' | 'state' | 'memory'>): { text: string; tip: string } | undefined {
  if (!agent.hold || agent.state === 'running' || agent.state === 'paused' || agent.memory?.machine) return undefined;
  if (agent.hold === 'idle') return { text: t('agent.status.onHoldIdle'), tip: t('agent.status.onHoldIdleTip') };
  if (agent.hold === 'restart') return { text: t('agent.status.onHoldRestart'), tip: t('agent.status.onHoldRestartTip') };
  return { text: t('agent.status.onHoldBoot'), tip: t('agent.status.onHoldBootTip') };
}

// frozenTip is why an agent is frozen, for the "Frozen" badge on its row, or
// undefined when it isn't: its whole machine paused for memory (T.MemoryHold
// machine "paused", with its place in line to thaw) or, while its chat is
// idle, its processes frozen by idle reclaim (T.Agent.reclaimed). Both
// resume by themselves.
export function frozenTip(agent: Pick<T.Agent, 'state' | 'chat' | 'memory' | 'reclaimed'>): string | undefined {
  const held = agent.memory;
  if (held?.machine === 'paused') {
    const why = memoryWhy(held);
    const tip = t('agent.frozen.memoryTip', { place: formatNumber((held.ahead ?? 0) + 1) });
    return why ? `${tip} ${why}` : tip;
  }
  if (agent.state === 'running' && agent.chat !== 'running' && agent.reclaimed === 'frozen') return t('agent.frozen.idleTip');
  return undefined;
}

const memoryWhys: Record<string, MessageKey> = {
  stalling: 'agent.status.memoryWhy.stalling',
  falling: 'agent.status.memoryWhy.falling',
  churning: 'agent.status.memoryWhy.churning',
  low: 'agent.status.memoryWhy.low',
  easing: 'agent.status.memoryWhy.easing',
};

// memoryWhy is what holds an agent's commands now, a sentence; '' from a
// daemon too old to say.
function memoryWhy(held: T.MemoryHold): string {
  if (held.why === undefined && held.total === undefined) return '';
  const key = held.why ? memoryWhys[held.why] : 'agent.status.memoryWhy.turn';
  if (!key) return '';
  return t(key, {
    stalled: formatNumber(held.stalled ?? 0, { maximumFractionDigits: 0 }),
    rate: humanBytes(held.rate ?? 0),
    available: humanBytes(held.available ?? 0),
    total: humanBytes(held.total ?? 0),
  });
}

// awaiting is an agent between turns with background work still running
// (T.Agent.background): Claude Code wakes it when that work ends.
export function awaiting(agent: Pick<T.Agent, 'state' | 'chat' | 'background'>): boolean {
  return agent.state === 'running' && agent.chat === 'ready' && (agent.background?.length ?? 0) > 0;
}

const prStates: Record<string, MessageKey> = {
  draft: 'agent.pr.draft',
  open: 'agent.pr.open',
  merged: 'agent.pr.merged',
  closed: 'agent.pr.closed',
};
const prChecks: Record<string, MessageKey> = {
  passing: 'agent.pr.passing',
  failing: 'agent.pr.failing',
  pending: 'agent.pr.pending',
};

// prState is a pull request's state in words: draft, open, merged or closed.
export function prState(pr: Pick<T.PullRequest, 'draft' | 'state'>): string {
  const state = pr.draft ? 'draft' : pr.state;
  return prStates[state] ? t(prStates[state]) : state;
}

// prChecks is what the pull request's checks add up to, in words.
export function prChecksText(checks: string): string {
  return prChecks[checks] ? t(prChecks[checks]) : checks;
}

// usageTip is an agent's sample of CPU, memory and disk, in full, for the
// tooltip of the short form the rail and the switcher show.
export function usageTip(sample: T.AgentUsage, humanBytes: (n: number) => string, humanRate: (n: number) => string): string {
  return t('agent.usage.tip', {
    cpu: sample.cpu.toFixed(0),
    memory: humanBytes(sample.memory),
    read: humanRate(sample.diskRead),
    write: humanRate(sample.diskWrite),
  });
}

// rank sorts the agents that need you first, then whatever's running, leaving
// the ones you can safely ignore for now at the bottom. An agent still being
// made isn't waiting on you, so it doesn't jump the queue the way incomplete
// (an unfinished create with nothing left running) does.
//
// asking is a question or credential request waiting on the user (isAsking),
// which lives in the project's questions, not on the agent: it needs you as
// much as a chat waiting does, so the sidebar passes it in.
export function rank(agent: T.Agent, asking = false): number {
  if (agent.state === 'initializing' || agent.state === 'queued') return 1;
  if (asking && agent.state === 'running') return 0;
  if (agent.chat === 'waiting' || agent.state === 'incomplete' || agent.state === 'missing') return 0;
  if (agent.state === 'running' && agent.chat !== 'running' && agent.outcome === 'asking') return 0;
  if (agent.state === 'running' || agent.state === 'initializing' || agent.state === 'queued') return 1;
  if (agent.state === 'paused') return 2;
  return 3;
}

// settled is an agent with nothing going on: it isn't working, starting or
// waiting on you, and nothing about its machine needs a look — idle, paused or
// stopped. The rail folds these into its Finished section, below the ones
// that are still moving.
export function settled(agent: T.Agent): boolean {
  // A queued agent is quiet, but not done: it starts by itself.
  if (agent.state === 'queued') return false;
  return chatLabel(agent).tone === 'muted' && agent.chat !== 'starting';
}

const toneOrder: StatusTone[] = ['urgent', 'error', 'warning', 'live', 'muted'];

// Mood is what an agent's avatar acts out: the same reading as chatLabel,
// cut to the five poses a face can hold.
export type Mood = 'working' | 'asking' | 'idle' | 'sleeping' | 'error';

// avatarMood reads an agent's mood from its machine and its chat. asking is
// whether it has a question or a credential request waiting on the user,
// which lives in the project's questions rather than on the agent (see
// isAsking); a permission prompt is the chat's own 'waiting'.
export function avatarMood(agent: { state: string; chat?: string; stalledSince?: string; outcome?: string }, asking = false): Mood {
  if (agent.state === 'initializing' || agent.state === 'queued') return 'sleeping';
  if (agent.state === 'incomplete' || agent.state === 'missing' || agent.chat === 'error') return 'error';
  if (agent.state === 'running' && agent.chat === 'running' && agent.stalledSince) return 'error';
  if (agent.state !== 'running') return 'sleeping';
  if (agent.chat === 'waiting' || asking) return 'asking';
  if (agent.chat === 'running' || agent.chat === 'starting') return 'working';
  if (agent.outcome === 'asking') return 'asking';
  if (agent.outcome === 'failed') return 'error';
  return 'idle';
}

// isAsking is whether ref has a question the user has to answer: a credential
// request, which only the user can, or a question the lead passed on.
export function isAsking(questions: T.Question[] | undefined, ref: string): boolean {
  return (questions ?? []).some((q) => q.ref === ref && (q.status === 'escalated' || (q.status === 'pending' && !!q.kind)));
}

// summarizeStatus is a one-line breakdown of what a set of agents is up to,
// grouped by chatLabel's own text and ordered by urgency, so whatever needs
// you is the first thing shown. Home's StatusSummary reads this.
export function summarizeStatus(agents: T.Agent[]): { text: string; tone: StatusTone; count: number }[] {
  const counts = new Map<string, { tone: StatusTone; count: number }>();
  for (const agent of agents) {
    const { text, tone } = chatLabel(agent);
    const entry = counts.get(text);
    if (entry) entry.count++;
    else counts.set(text, { tone, count: 1 });
  }
  return Array.from(counts, ([text, v]) => ({ text, ...v })).sort((a, b) => toneOrder.indexOf(a.tone) - toneOrder.indexOf(b.tone));
}

// useMood is avatarMood with the asking read from the agent's project: the
// same ['questions', project] query the rail and the credential cards read,
// so the rows of one project share one request.
export function useMood(agent: { project: string; ref: string; state: string; chat?: string; stalledSince?: string; outcome?: string }): Mood {
  const questions = useQuery({ queryKey: ['questions', agent.project], queryFn: () => api.questions(agent.project) });
  return avatarMood(agent, isAsking(questions.data, agent.ref));
}
