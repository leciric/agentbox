// Agents and lead sessions mounted from another computer of the AgentBox
// Connect account: the daemon lists them in the local project they belong to,
// named `<name>@<computer id>` (lead sessions `<id>@<computer id>`) so their
// refs can't clash with this computer's, and says which computer in
// `computer`. What the app shows is the plain name, with the computer as a
// badge beside it.
import * as T from '../../shared/api.ts';

// displayName is an agent's name without its computer's suffix.
export function displayName(agent: Pick<T.Agent, 'name' | 'computer'>): string {
  return stripComputer(agent.name, agent.computer);
}

// stripComputer drops `@<computer.id>` from the end of a name or ID.
export function stripComputer(name: string, computer?: T.OnComputer): string {
  if (!computer) return name;
  const suffix = `@${computer.id}`;
  return name.endsWith(suffix) ? name.slice(0, -suffix.length) : name;
}

// offline: a mounted agent or session whose computer can't be reached now,
// shown from its last synced state, read-only.
export function offline(x: { computer?: T.OnComputer } | undefined): boolean {
  return x?.computer?.online === false;
}

// withoutMounted drops the remote agents (the fleet's notices of agents the
// lead runs elsewhere) that also come as mounted agents, from a Connect
// computer (machineId `connect:<id>`): those are rows of their own.
export function withoutMounted<A extends Pick<T.RemoteAgent, 'name' | 'machineId'>>(remote: A[], agents: Pick<T.Agent, 'ref'>[], project: string): A[] {
  const refs = new Set(agents.map((a) => a.ref));
  return remote.filter((a) => {
    const m = /^connect:(.+)$/.exec(a.machineId);
    return !m || !refs.has(`${project}/${a.name}@${m[1]}`);
  });
}

// awayAgents are a fleet's agents on computers that are off, which no other
// list has until those are back. One the daemon has yet to hear of (reach
// "unknown", for a moment) is neither here nor there.
export function awayAgents(fleet: Pick<T.Fleet, 'away'> | undefined): T.RemoteAgent[] {
  return (fleet?.away ?? []).filter((a) => a.reach === T.ReachOffline);
}

// awayRef is the ref a remote agent opens by: a Connect computer's, which is
// shown from its last synced state while that is off. Others open nothing.
export function awayRef(project: string, a: Pick<T.RemoteAgent, 'name' | 'machineId'>): string | undefined {
  const m = /^connect:(.+)$/.exec(a.machineId);
  return m ? `${project}/${a.name}@${m[1]}` : undefined;
}

// asRemote is a mounted agent as its row among the remote ones, which is what
// removing it from this computer takes.
export function asRemote(agent: Pick<T.Agent, 'name' | 'title' | 'computer'>): Pick<T.RemoteAgent, 'machine' | 'machineId' | 'name' | 'title'> | undefined {
  if (!agent.computer) return undefined;
  return { machine: agent.computer.name || agent.computer.id, machineId: `connect:${agent.computer.id}`, name: displayName(agent), title: agent.title };
}
