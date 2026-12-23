// What a Media list asks the daemon for (GET …/media), the desktop's
// (renderer/lib/mediaPages.ts) and the phone apps'.
import type * as T from './api.ts';

export const mediaPageSize = 40;

// MediaScope is one Media list: whose items, and what its filters keep.
export interface MediaScope {
  project?: string;
  agent?: string; // an agent's name, in project
  kinds?: string[]; // what the view shows at all
  only?: string; // one kind of those, a filter chip
  favorite?: boolean;
  unseen?: boolean;
  q?: string; // the search
}

// scopeKey is a scope with what doesn't narrow anything left out, so two
// lists asking for the same items share a cache.
export function scopeKey(scope: MediaScope): MediaScope {
  const out: MediaScope = {};
  if (scope.project) out.project = scope.project;
  if (scope.project && scope.agent) out.agent = scope.agent;
  if (scope.kinds?.length) out.kinds = scope.kinds;
  if (scope.only) out.only = scope.only;
  if (scope.favorite) out.favorite = true;
  if (scope.unseen) out.unseen = true;
  if (scope.q?.trim()) out.q = scope.q.trim();
  return out;
}

export function mediaQuery(scope: MediaScope, cursor = ''): URLSearchParams {
  const s = scopeKey(scope);
  const q = new URLSearchParams();
  if (s.project) q.set('project', s.project);
  if (s.agent) q.set('agent', s.agent);
  if (s.kinds) q.set('kind', s.kinds.join(','));
  if (s.only) q.set('only', s.only);
  if (s.favorite) q.set('favorite', '1');
  if (s.unseen) q.set('unseen', '1');
  if (s.q) q.set('q', s.q);
  if (cursor) q.set('cursor', cursor);
  return q;
}

// pageItems is a page's items, [] when the page or its list didn't arrive
// (the daemon sends a nil list as null), and without holes.
export function pageItems(page: T.MediaPage | undefined): T.MediaItem[] {
  return Array.isArray(page?.items) ? page.items.filter(Boolean) : [];
}
