// The phone's notifications (#/n), behind Home's bell: the questions agents
// asked you, newest first, a page at a time. A tap opens the chat where it is
// answered. Opening the list marks them seen in the daemon, so on the computer
// and on other phones too.
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { BellOff } from 'lucide-react';
import { useEffect, useState, type ReactNode } from 'react';
import * as T from '../../shared/api';
import { NoticeArt } from '../components/Notifications';
import { EmptyState } from '../components/ui/card';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { inboxPageSize, pageItems, questionsKey } from '../lib/inboxPages';
import { byDay, markSeen, noticeVerb } from '../lib/notifications';
import { projectLabel } from '../lib/projectName';
import { chooseSession } from '../lib/sessions';
import { useNow } from '../lib/useNow';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import type { Nav } from './nav';
import { addFresh, noticeRoute } from './notices';
import { SheetButton } from './PhoneSheet';

const pageQuery = (cursor: string, unseen: boolean) => {
  const q = new URLSearchParams({ limit: String(inboxPageSize) });
  if (cursor) q.set('cursor', cursor);
  if (unseen) q.set('unseen', '1');
  return q;
};

function useNotices(unseen: boolean) {
  return useInfiniteQuery({
    queryKey: unseen ? questionsKey : ['notifications', 'all'],
    queryFn: ({ pageParam }) => api.notificationPage(pageQuery(pageParam, unseen)),
    initialPageParam: '',
    getNextPageParam: (last) => last.next || undefined,
  });
}

// useBell is how many the bell counts: the questions nobody has seen. The events keep the unseen ones
// current as they arrive (lib/events.ts).
export function useBell(): number {
  return useNotices(true).data?.pages[0]?.total ?? 0;
}

export function PhoneNotifications({ header, onOpen }: { header: ReactNode; onOpen: Nav['open'] }) {
  const t = useT();
  const now = useNow(60_000);
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const queryClient = useQueryClient();
  // One that arrives while the list is open is read into it.
  const unseen = useNotices(true).data?.pages[0];
  const arrived = unseen?.items[0]?.id;
  const pages = useNotices(false);
  const { refetch } = pages;
  useEffect(() => {
    if (arrived) void refetch();
  }, [arrived, refetch]);
  const items = pageItems(pages.data) as T.Notification[];
  // What was new as the list opened stays marked while it is, once the
  // daemon has it as seen.
  const [fresh, setFresh] = useState<ReadonlySet<string>>(new Set());
  const read = pages.data;
  useEffect(() => {
    const list = pageItems(read) as T.Notification[];
    setFresh((had) => addFresh(had, list));
    if (list.some((n) => !n.seen)) void markSeen(queryClient, { kind: T.NotifyQuestion });
  }, [read, queryClient]);
  return (
    <>
      {header}
      <div className="min-h-0 flex-1 overflow-y-auto px-2 py-2" data-phone-notifications>
        {pages.isPending && <p className="px-2 py-2 text-sm text-subtle">{t('common.loading')}</p>}
        {pages.error && <p className="px-2 py-2 text-sm text-rose-300">{errorMessage(pages.error)}</p>}
        {pages.data && items.length === 0 && <EmptyState icon={BellOff} title={t('web.phone.noNotifications')} />}
        {byDay(items, (n) => n.at, now).map(([day, list]) => (
          <section key={day} className="pb-2">
            <h2 className="px-2.5 py-2 text-caption font-medium text-subtle">{day}</h2>
            {list.map((n) => {
              const isNew = fresh.has(n.id);
              return (
                <button
                  key={n.id}
                  type="button"
                  onClick={() => {
                    // The session whose lead made the agent, when it says one.
                    if (n.session) chooseSession(n.project, n.session);
                    onOpen(noticeRoute(n));
                  }}
                  className="flex min-h-14 w-full min-w-0 items-start gap-3 rounded-2xl px-2.5 py-2.5 text-left active:bg-surface-raised"
                  data-phone-notice={n.kind}
                  data-phone-notice-new={isNew || undefined}
                >
                  <NoticeArt notice={n} />
                  <span className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)]">
                    <span className="flex min-w-0 items-baseline gap-2">
                      <span className={cn('min-w-0 flex-1 truncate text-body', isNew ? 'font-semibold text-title' : 'font-medium text-primary')}>
                        {n.title || n.agent} {noticeVerb(n)}
                      </span>
                      <span className="shrink-0 text-caption tabular-nums text-faint">{timeAgo(n.at, now)}</span>
                    </span>
                    {n.text && <span className="line-clamp-3 break-words text-ui text-secondary">{n.text}</span>}
                    <span className="truncate text-caption text-subtle">{[projectLabel(n.project, projects.data), n.title && n.agent].filter(Boolean).join(' · ')}</span>
                  </span>
                  {isNew && <span role="img" aria-label={t('web.phone.unread')} className="mt-1.5 size-2 shrink-0 rounded-full bg-brand-400" />}
                </button>
              );
            })}
          </section>
        ))}
        {pages.hasNextPage && (
          <div className="flex p-2">
            <SheetButton disabled={pages.isFetchingNextPage} onClick={() => void pages.fetchNextPage()}>
              {t('web.phone.showOlder')}
            </SheetButton>
          </div>
        )}
      </div>
    </>
  );
}
