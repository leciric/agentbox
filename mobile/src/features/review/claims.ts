// The case's claims as the phone's review shows them (L5 of the Case
// Review): one card at a time, a claim and its proof, marked right or
// wrong, as the desktop walks them (desktop lib/reviewCase.ts).
import type * as T from '../../shared/api.ts';

// Standing is how a claim stands: the user's mark when there is one, else
// how we know it.
export type Standing = 'yes' | 'no' | 'checked' | 'shown' | 'said' | 'failed';

export function standingOf(claim: Pick<T.CaseClaim, 'status' | 'mark'>): Standing {
  if (claim.mark === 'y') return 'yes';
  if (claim.mark === 'n') return 'no';
  return claim.status === 'checked' || claim.status === 'failed' || claim.status === 'shown' ? claim.status : 'said';
}

// proofOf is the media that shows a claim, in its evidence's order, a
// pair's after before its before (the after is what the claim is about),
// the removed and the ones the phone can't show (a test report) left out.
export function proofOf(claim: Pick<T.CaseClaim, 'evidence'>, media: readonly T.MediaItem[]): T.MediaItem[] {
  const byId = new Map(media.map((m) => [m.id, m]));
  const out = (claim.evidence ?? []).flatMap((e) => {
    const m = byId.get(e.media);
    return m && !m.removed && (m.kind === 'screenshot' || m.kind === 'recording') ? [m] : [];
  });
  const rank = (m: T.MediaItem) => (m.meta?.side === 'before' ? 1 : 0);
  return out.map((m, i) => ({ m, i })).sort((a, b) => rank(a.m) - rank(b.m) || a.i - b.i).map(({ m }) => m);
}

// firstToMark is where the cards open: the first claim not yet marked, else
// the first.
export const firstToMark = (claims: readonly T.CaseClaim[]) => Math.max(0, claims.findIndex((c) => !c.mark));

// withMark is the claims with one marked (value "" clears it).
export const withMark = (claims: readonly T.CaseClaim[], id: string, value: string): T.CaseClaim[] => claims.map((c) => (c.id === id ? { ...c, mark: value || undefined } : c));

// clamp keeps a card's index in the deck.
export const clamp = (i: number, count: number) => Math.min(Math.max(i, 0), Math.max(count - 1, 0));
