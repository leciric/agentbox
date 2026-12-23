// Search on the phone (#/search), from Home's header: every project's
// projects, agents, chats and pull requests at once, or one kind of them. A
// result opens its screen, a message its chat at that message
// (searchPlaces.ts); back returns to the results.
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { ArrowLeft, Bot, GitPullRequest, House, MessageSquare, Search, X } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import * as T from '../../shared/api';
import { ProjectIcon } from '../components/ProjectIcon';
import { EmptyState } from '../components/ui/card';
import { api } from '../lib/api';
import { useT, type MessageKey } from '../lib/i18n';
import { projectLabel } from '../lib/projectName';
import { requestReveal } from '../lib/reveal';
import { highlight, type SearchItem } from '../lib/search';
import { chooseSession } from '../lib/sessions';
import { useNow } from '../lib/useNow';
import { errorMessage, timeAgo } from '../lib/utils';
import type { Nav } from './nav';
import { Chip, Chips } from './PhoneMedia';
import { kindsOf, searchFilters, searchPlace, type SearchFilter } from './searchPlaces';

const filterLabel: Record<SearchFilter, MessageKey> = { all: 'search.all', chats: 'web.phone.search.chats', agents: 'web.phone.tab.agents', pulls: 'web.phone.tab.pulls' };
const groupLabel: Record<string, MessageKey> = { [T.SearchProjects]: 'search.group.projects', [T.SearchAgents]: 'search.group.agents', [T.SearchChats]: 'search.group.chats', [T.SearchPulls]: 'search.group.pulls' };

// What was last searched for, kept while its results are opened one by one.
let last: { typed: string; filter: SearchFilter } = { typed: '', filter: 'all' };
export const freshSearch = () => void (last = { typed: '', filter: 'all' });

export function PhoneSearch({ nav }: { nav: Nav }) {
  const t = useT();
  const now = useNow(60_000);
  const [typed, setTyped] = useState(last.typed);
  const [asked, setAsked] = useState(last.typed.trim());
  const [filter, setFilter] = useState<SearchFilter>(last.filter);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    last = { typed, filter };
    const id = setTimeout(() => setAsked(typed.trim()), 200);
    return () => clearTimeout(id);
  }, [typed, filter]);
  // The keyboard comes up for a new search, not over the results come back to.
  useEffect(() => {
    if (!last.typed) input.current?.focus();
  }, []);
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const results = useQuery({
    queryKey: ['phoneSearch', asked, filter],
    queryFn: () => api.search(asked, { kinds: kindsOf(filter), limit: filter === 'all' ? 6 : 50, archived: true }),
    enabled: asked !== '',
    placeholderData: keepPreviousData,
  });
  const groups = asked === '' ? [] : (results.data?.groups ?? []).filter((g) => g.hits.length > 0);
  const open = (item: SearchItem) => {
    const place = searchPlace(item);
    if (!place) return;
    if (item.hit.session && item.hit.project) chooseSession(item.hit.project, item.hit.session);
    if (place.reveal) requestReveal(place.reveal);
    nav.open(place.route);
  };
  const whose = ({ kind, hit }: SearchItem) =>
    [
      hit.project === T.HomeProject ? t('chat.home.title') : kind === T.SearchProjects ? '' : hit.project && projectLabel(hit.project, projects.data),
      kind === T.SearchPulls ? hit.detail : hit.agent && kind === T.SearchChats ? agents.data?.find((a) => a.ref === `${hit.project}/${hit.agent}`)?.title || hit.agent : kind === T.SearchAgents ? hit.agent : '',
      hit.archived && t('search.pastAgent'),
    ]
      .filter(Boolean)
      .join(' · ');
  return (
    <>
      <header className="flex shrink-0 items-center gap-1 border-b border-line bg-overlay/90 px-1.5 py-1 backdrop-blur">
        <button type="button" aria-label={t('common.back')} onClick={nav.back} className="flex size-11 shrink-0 items-center justify-center rounded-full text-secondary active:bg-surface-raised" data-phone-back>
          <ArrowLeft className="size-5" />
        </button>
        <form
          role="search"
          className="flex min-h-11 min-w-0 flex-1 items-center"
          onSubmit={(e) => {
            e.preventDefault();
            setAsked(typed.trim());
            input.current?.blur();
          }}
        >
          <input
            ref={input}
            type="text"
            inputMode="search"
            enterKeyHint="search"
            autoComplete="off"
            autoCapitalize="none"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            placeholder={t('web.phone.search.placeholder')}
            aria-label={t('search.label')}
            // 16px: under it, Safari zooms the page in on focusing it.
            style={{ fontSize: 16 }}
            className="h-11 min-w-0 flex-1 rounded-xl bg-transparent px-1 text-primary placeholder:text-subtle focus:outline-none"
            data-phone-search-input
          />
        </form>
        {typed && (
          <button
            type="button"
            aria-label={t('web.phone.search.clear')}
            onClick={() => {
              setTyped('');
              setAsked('');
              input.current?.focus();
            }}
            className="flex size-11 shrink-0 items-center justify-center rounded-full text-secondary active:bg-surface-raised"
          >
            <X className="size-5" />
          </button>
        )}
      </header>
      <div className="shrink-0 border-b border-line-faint py-2">
        <Chips label={t('search.label')}>
          {searchFilters.map((f) => (
            <Chip key={f} on={filter === f} onClick={() => setFilter(f)}>
              {t(filterLabel[f])}
            </Chip>
          ))}
        </Chips>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-6 pt-1" aria-busy={results.isFetching} data-phone-search={asked}>
        {asked === '' ? (
          <p className="px-6 py-16 text-center text-sm text-subtle">{t('web.phone.search.hint')}</p>
        ) : results.error ? (
          <p className="px-2 py-2 text-sm text-rose-300">{errorMessage(results.error)}</p>
        ) : results.isPending ? (
          <p className="px-2 py-2 text-sm text-subtle">{t('common.loading')}</p>
        ) : (
          groups.length === 0 && <EmptyState icon={Search} title={t('search.nothing', { query: asked })} />
        )}
        {groups.map((g) => (
          <section key={g.kind} className="grid min-w-0 grid-cols-[minmax(0,1fr)] pt-1" data-phone-search-group={g.kind}>
            <h2 className="flex min-h-9 items-center gap-1.5 px-2.5 text-caption font-medium text-subtle">
              {t(groupLabel[g.kind] ?? 'search.group.other')}
              <span className="font-normal tabular-nums text-faint">
                {g.total}
                {g.capped && '+'}
              </span>
            </h2>
            {g.hits.map((hit) => {
              const item = { kind: g.kind, hit };
              const project = projects.data?.find((p) => p.name === hit.project);
              const line = whose(item);
              return (
                <button key={`${hit.project}/${hit.agent ?? ''}/${hit.id}`} type="button" onClick={() => open(item)} className="flex min-h-14 w-full min-w-0 items-center gap-3 rounded-2xl px-2.5 py-2 text-left active:bg-surface-raised" data-phone-search-hit={hit.id}>
                  {g.kind === T.SearchProjects && project ? (
                    <ProjectIcon project={project} className="size-9 shrink-0 rounded-lg text-body" />
                  ) : (
                    <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-surface-raised text-secondary">
                      {g.kind === T.SearchPulls ? <GitPullRequest className="size-4.5" /> : g.kind === T.SearchAgents ? <Bot className="size-4.5" /> : hit.project === T.HomeProject ? <House className="size-4.5" /> : <MessageSquare className="size-4.5" />}
                    </span>
                  )}
                  <span className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)]">
                    <span className="line-clamp-2 break-words text-body font-medium text-primary">
                      {highlight(hit.title, asked).map((part, i) =>
                        part.match ? (
                          <mark key={i} className="rounded-sm bg-brand-500/25 text-title">
                            {part.text}
                          </mark>
                        ) : (
                          part.text
                        ),
                      )}
                    </span>
                    {line && <span className="truncate text-caption text-subtle">{line}</span>}
                  </span>
                  {hit.at && <span className="shrink-0 self-start pt-0.5 text-caption tabular-nums text-faint">{timeAgo(hit.at, now)}</span>}
                </button>
              );
            })}
          </section>
        ))}
        {filter === 'all' && groups.some((g) => g.more) && <p className="px-2.5 py-3 text-caption text-subtle">{t('web.phone.search.best')}</p>}
      </div>
    </>
  );
}
