// The pages a project's agents made (lib/pages.ts) on the phone: the
// project's, under More (#/pages/<project>), an agent's, as a tab of its
// screen, and one of them filling the screen (#/pages/<project>/<id>).
//
// A page is an agent's HTML, with scripts of its own, and here it comes from
// the origin this phone's session and the API are on. It is framed with no
// allow-same-origin, as on the desktop, and the daemon sends it with a sandbox
// of its own besides (phonePagePolicy in internal/daemon/lanscreens.go): it
// has an opaque origin, reads no cookie or storage of the app's, connects to
// nothing, and its requests carry no session.
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronRight, ExternalLink, Globe, RefreshCw, TriangleAlert } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import * as T from '../../shared/api';
import { AgentName, HatchMark } from '../components/pages/PageThumb';
import { EmptyState } from '../components/ui/card';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { isExpired, livePages, pageSandbox, pagesFor, pagesKey, readPages } from '../lib/pages';
import { projectLabel } from '../lib/projectName';
import { useNow } from '../lib/useNow';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import type { Nav } from './nav';
import { Missing, ScreenHeader, type HeaderNav } from './PhoneHeader';
import { SheetButton } from './PhoneSheet';

const usePages = (project: string) => useQuery({ queryKey: pagesKey(project), queryFn: readPages(project, api.pages) });

// useAgentPages is the pages an agent made or updated that Hatch still has.
export const useAgentPages = (ref: string): T.Artifact[] => pagesFor(usePages(ref.split('/')[0]).data, ref);

export function PhonePagesScreen({ project, header, onOpen }: { project: string; header: (subtitle: string) => ReactNode; onOpen: Nav['open'] }) {
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  return (
    <>
      {header(projectLabel(project, projects.data))}
      <PageList project={project} onOpen={onOpen} />
    </>
  );
}

// PageList is a project's pages or, with agent (a ref), that agent's.
export function PageList({ project, agent, onOpen }: { project: string; agent?: string; onOpen: Nav['open'] }) {
  const t = useT();
  const now = useNow(60_000);
  const pages = usePages(project);
  const list = agent ? pagesFor(pages.data, agent, now) : livePages(pages.data, now);
  if (!pages.data) return <Missing loading={pages.isPending} message={errorMessage(pages.error)} />;
  if (list.length === 0)
    return (
      <div className="flex-1">
        <EmptyState icon={Globe} title={t(pages.data.connector ? 'web.phone.pages.none' : 'web.phone.pages.noHatch')} />
      </div>
    );
  return (
    <div className="grid min-h-0 flex-1 grid-cols-[minmax(0,1fr)] content-start gap-0.5 overflow-y-auto px-2 py-2" data-phone-pages={project}>
      {list.map((p) => (
        <button key={p.id} type="button" onClick={() => onOpen({ kind: 'page', project, id: p.id })} className="flex min-h-14 w-full min-w-0 items-center gap-3 rounded-2xl px-2.5 py-2 text-left active:bg-surface-raised" data-phone-page={p.id}>
          <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-surface-raised text-secondary">
            <HatchMark className="size-4.5" />
          </span>
          <span className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)]">
            <span className="line-clamp-2 break-words text-heading font-medium text-primary">{p.title}</span>
            <span className="truncate text-caption text-subtle">
              <AgentName agentRef={p.agent} /> · {timeAgo(p.updatedAt, now)}
            </span>
          </span>
          <ChevronRight className="size-4 shrink-0 text-faint" />
        </button>
      ))}
    </div>
  );
}

export function PhonePage({ project, id, header }: { project: string; id: string; header: HeaderNav }) {
  const t = useT();
  const queryClient = useQueryClient();
  const now = useNow(30_000);
  const [reloads, setReloads] = useState(0);
  const [loaded, setLoaded] = useState(false);
  const preview = useQuery({ queryKey: ['pagePreview', project, id, reloads], queryFn: () => api.pagePreview(project, id), retry: false, staleTime: 0, gcTime: 0 });
  const listed = usePages(project).data?.artifacts.find((p) => p.id === id);
  const a = preview.data?.artifact ?? listed;
  const browser = a?.url ? () => void window.agentbox.openExternal(a.url) : undefined;
  let body: ReactNode;
  if (preview.isPending) body = <div className="skeleton absolute inset-0 rounded-none" />;
  else if (preview.error) body = <NoPage icon={TriangleAlert} title={t('pages.unavailable')} text={errorMessage(preview.error)} onBrowser={browser} />;
  else if (preview.data.status === T.ArtifactExpired || isExpired(preview.data.artifact, now)) body = <NoPage icon={Globe} title={t('pages.goneTitle')} text={t('pages.goneText')} />;
  else if (preview.data.status === T.ArtifactUnavailable) body = <NoPage icon={TriangleAlert} title={t('pages.unavailable')} text={preview.data.error ?? ''} onBrowser={browser} />;
  else if (!preview.data.page) body = <NoPage icon={Globe} title={t('pages.noPreview')} text={t('pages.noPreviewText')} onBrowser={browser} />;
  else
    body = (
      <>
        {!loaded && <div className="skeleton absolute inset-0 rounded-none" />}
        <iframe
          key={`${preview.data.artifact.version}#${reloads}`}
          title={preview.data.artifact.title}
          src={api.pageUrl(project, id)}
          sandbox={pageSandbox}
          referrerPolicy="no-referrer"
          onLoad={() => setLoaded(true)}
          className={cn('absolute inset-0 size-full border-0 bg-white', !loaded && 'opacity-0')}
          data-phone-page-frame={id}
        />
      </>
    );
  return (
    <>
      <ScreenHeader
        title={a?.title ?? t('web.phone.pages')}
        subtitle={a ? t('pages.published', { when: timeAgo(a.createdAt, now) }) : undefined}
        header={header}
        action={
          <button
            type="button"
            aria-label={t('pages.reload')}
            disabled={preview.isFetching}
            onClick={() => {
              setLoaded(false);
              setReloads((n) => n + 1);
              void queryClient.invalidateQueries({ queryKey: pagesKey(project) });
            }}
            className="flex size-11 shrink-0 items-center justify-center rounded-full text-secondary active:bg-surface-raised disabled:opacity-50"
            data-phone-page-reload
          >
            <RefreshCw className={cn('size-4.5', preview.isFetching && 'animate-spin')} />
          </button>
        }
      />
      <div className="relative min-h-0 flex-1 bg-sunken" data-phone-page-view={id}>
        {body}
      </div>
    </>
  );
}

function NoPage({ icon, title, text, onBrowser }: { icon: typeof Globe; title: string; text: string; onBrowser?: () => void }) {
  const t = useT();
  return (
    <div className="absolute inset-0 grid content-center justify-items-center overflow-y-auto px-4">
      <EmptyState icon={icon} title={title}>
        {text}
      </EmptyState>
      {onBrowser && (
        <div className="flex">
          <SheetButton icon={<ExternalLink className="size-4" />} onClick={onBrowser}>
            {t('pages.openInBrowser')}
          </SheetButton>
        </div>
      )}
    </div>
  );
}
