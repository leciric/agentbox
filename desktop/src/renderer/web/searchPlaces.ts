// Where what the phone's search finds opens (web/PhoneSearch.tsx), and what
// each of its filters asks the daemon for. The daemon finds a phone only
// projects, agents, chats and pull requests, whatever it is asked
// (internal/daemon/lanscreens.go).
import * as T from '../../shared/api.ts';
import { isLeadName, sessionOfRef } from '../lib/api.ts';
import type { Reveal } from '../lib/reveal.ts';
import { searchTarget, type SearchItem } from '../lib/search.ts';
import type { Route } from './route.ts';

export type SearchFilter = 'all' | 'chats' | 'agents' | 'pulls';
export const searchFilters: readonly SearchFilter[] = ['all', 'chats', 'agents', 'pulls'];

export const kindsOf = (filter: SearchFilter): string[] =>
  filter === 'chats' ? [T.SearchChats] : filter === 'agents' ? [T.SearchAgents] : filter === 'pulls' ? [T.SearchPulls] : [T.SearchProjects, T.SearchAgents, T.SearchChats, T.SearchPulls];

// searchPlace is the screen a result opens, with the message to bring into
// view there, for one said in a chat; none for a kind the phone has no screen
// for.
export function searchPlace(item: SearchItem): { route: Route; reveal?: Reveal } | undefined {
  const { kind, hit } = item;
  const project = hit.project ?? '';
  switch (kind) {
    case T.SearchProjects:
      return { route: { kind: 'project', project: project || hit.id } };
    case T.SearchAgents:
      return { route: { kind: 'agent', ref: hit.id } };
    case T.SearchPulls: {
      // The PRs tab lists the open ones; any other shows its files.
      const pr = Number(hit.id);
      return { route: hit.tag === 'open' ? { kind: 'pulls', project, pr } : { kind: 'pullFiles', project, pr } };
    }
    case T.SearchChats: {
      // A message of a project's chat can come under its lead's name, whose
      // session has closed since: it is that session's, not an agent's.
      if (hit.agent && isLeadName(hit.agent)) return searchPlace({ kind, hit: { ...hit, agent: undefined, archived: undefined, session: hit.session ?? sessionOfRef(`${project}/${hit.agent}`) } });
      const target = searchTarget(item);
      const reveal = target.open === 'view' ? target.reveal : undefined;
      if (!hit.agent) return { route: { kind: 'project', project }, reveal };
      return { route: { kind: hit.archived ? 'archived' : 'agent', ref: `${project}/${hit.agent}` }, reveal };
    }
    default:
      return undefined;
  }
}
