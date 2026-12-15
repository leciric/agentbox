// What the app kept before saved computers (computers.ts), made into them:
// the computer it was paired with by QR code ("agentbox.session", one origin
// and token), and its sessions with an AgentBox Connect account's computers
// ("agentbox.connect.sessions", one per machine). Each becomes a saved
// computer with the route it was reached over; the computer's ID and its
// other routes come with its first session.
import type * as T from '../shared/api.ts';
import type { NewComputer } from '../shared/computers.ts';

export interface OldSession {
  origin: string;
  token: string;
  phone: T.LANPhone;
  connect?: { machine: string; name: string };
}

export interface OldMachineSession {
  origin: string;
  token: string;
  phone: T.LANPhone;
}

export interface Migration {
  computers: NewComputer[];
  // active is the index in computers of the one the app had open.
  active?: number;
}

const valid = (s: { origin?: unknown; token?: unknown; phone?: { id?: unknown } } | null | undefined) =>
  !!s && typeof s.origin === 'string' && typeof s.token === 'string' && !!s.token && typeof s.phone?.id === 'string';

export function migrate(old: OldSession | null, machines: Record<string, OldMachineSession>, names: Record<string, string> = {}): Migration {
  const computers: NewComputer[] = [];
  let active: number | undefined;
  const credentialOf = (s: { token: string; phone: T.LANPhone }) => ({ token: s.token, phone: s.phone.id });
  for (const [machine, s] of Object.entries(machines)) {
    if (!valid(s)) continue;
    if (old?.connect?.machine === machine) active = computers.length;
    computers.push({ url: s.origin, credential: credentialOf(s), name: names[machine], connect: { machine }, extra: { phones: { [`phone:${s.phone.id}`]: s.phone } } });
  }
  if (valid(old) && old && !old.connect) {
    active = computers.length;
    computers.push({ url: old.origin, credential: credentialOf(old), extra: { phones: { [`phone:${old.phone.id}`]: old.phone } } });
  } else if (valid(old) && old?.connect && active === undefined) {
    // Open, though the Connect sessions no longer list it.
    active = computers.length;
    computers.push({ url: old.origin, credential: credentialOf(old), name: old.connect.name, connect: { machine: old.connect.machine }, extra: { phones: { [`phone:${old.phone.id}`]: old.phone } } });
  }
  return { computers, active };
}
