// A grace before something stops counting: UI v2's sidebar keeps a project
// working for graceMs after the last sign of work, so the gaps a busy project
// goes through (a lead's turn ending as the next queued one starts, a
// permission asked mid-turn, an agent finishing before the review list says
// it is to review) don't drop it to the Idle list and bring it back a moment
// later, which is what made working projects flicker.

export const graceMs = 15_000;

// hold is the names seen within grace of at, now included, with seen the
// last time each was: it records now's in it and forgets the expired ones.
// until is when the next of those not in now expires, to look again then.
export function hold(seen: Map<string, number>, now: Iterable<string>, at: number, grace = graceMs): { held: Set<string>; until?: number } {
  const present = new Set(now);
  for (const name of present) seen.set(name, at);
  const held = new Set<string>();
  let until: number | undefined;
  for (const [name, last] of seen) {
    const end = last + grace;
    if (end <= at) {
      seen.delete(name);
      continue;
    }
    held.add(name);
    if (!present.has(name) && (until === undefined || end < until)) until = end;
  }
  return { held, until };
}
