import type * as T from '../../shared/api';

// A phone moves a session's chip a place at a time, where the desktop drags
// its tab: past the one beside it in its own lot (the pinned, its group's, or
// the loose ones), as lib/tabGroups moveBefore keeps it there. past is the
// session it goes over, and before what onMove takes: the one it lands in
// front of, or none for the end.
export type Move = { past: T.LeadSession; before?: string };

// sessionMoves is where id can go from here, of the open sessions in the
// row's order; another computer's session (LeadSession.computer) stays where
// it is, and isn't gone past.
export function sessionMoves(sessions: readonly T.LeadSession[], id: string): { before?: Move; after?: Move } {
  const s = sessions.find((x) => x.id === id);
  if (!s || s.computer) return {};
  const lot = sessions.filter((x) => !x.computer && !!x.pinned === !!s.pinned && (s.pinned || (x.group || '') === (s.group || '')));
  const at = lot.indexOf(s);
  const previous = lot[at - 1];
  const next = lot[at + 1];
  return {
    before: previous && { past: previous, before: previous.id },
    after: next && { past: next, before: lot[at + 2]?.id },
  };
}
