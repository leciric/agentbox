// A project's media on the phone's web app (#/m/<project>): what its agents
// kept to show their work, newest first, a page at a time, narrowed to one
// agent or one kind, in the desktop's cards and viewer (components/media). A
// phone with the "chat" scope stars an item, which keeps it, or deletes it,
// asked first; the daemon refuses deleting many at once, recording and
// exporting from a phone (internal/daemon/lan.go).
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Images, LoaderCircle } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { MediaCard, MediaViewer, MoreMedia } from '../components/media/MediaParts';
import { EmptyState, Notice } from '../components/ui/card';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { mediaKinds } from '../lib/media';
import { applyMediaEvent, loadedItems, useMediaCounts, useMediaPages, useNextPageNear } from '../lib/mediaPages';
import type * as T from '../../shared/api';
import { projectLabel } from '../lib/projectName';
import { cn, errorMessage } from '../lib/utils';

export function PhoneMediaScreen({ project, change, header }: { project: string; change: boolean; header: (subtitle: string) => ReactNode }) {
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  return (
    <>
      {header(projectLabel(project, projects.data))}
      <MediaBrowser project={project} change={change} />
    </>
  );
}

// MediaBrowser is the media, a project's or, with agent, one agent's: what its
// Evidence tab shows (PhoneAgent.tsx). empty is what it says with none, and
// change whether this phone may star and delete.
export function MediaBrowser({ project, agent: only, empty, change }: { project: string; agent?: string; empty?: string; change: boolean }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [deleting, setDeleting] = useState<T.MediaItem | null>(null);
  const [chosen, setAgent] = useState('');
  const agent = only ?? chosen;
  const [kind, setKind] = useState('');
  const [openId, setOpenId] = useState<string | null>(null);
  const pages = useMediaPages({ project, agent, only: kind });
  // The agents counted across every kind; the kinds within the agent chosen,
  // as the desktop's filters count them.
  const byAgent = useMediaCounts({ project });
  const byKind = useMediaCounts({ project, agent });
  const items = loadedItems(pages.data);
  const index = items.findIndex((m) => m.id === openId);
  useNextPageNear(pages, index, items.length);
  const agents = byAgent.data?.agents ?? [];
  const kinds = byKind.data?.kinds ?? {};
  const filtered = !!(chosen || kind);
  return (
    <>
      <div className="min-h-0 flex-1 overflow-y-auto" data-phone-media={project}>
        <div className="sticky top-0 z-10 grid gap-1.5 border-b border-line-faint bg-overlay/90 py-2 backdrop-blur">
          {/* Shown while an agent is chosen, even one whose last item went, so
              the filter can always be cleared. */}
          {!only && (agents.length > 1 || agent) && (
            <Chips label={t('media.view.scope')}>
              <Chip on={!agent} count={byAgent.data?.total} onClick={() => setAgent('')}>
                {t('web.phone.mediaAllAgents')}
              </Chip>
              {agents.map((a) => (
                <Chip key={a.agent} on={agent === a.name} count={a.count} dim={a.gone} onClick={() => setAgent(a.name)}>
                  {a.title || a.name}
                </Chip>
              ))}
            </Chips>
          )}
          <Chips label={t('agent.mediaTab.filter')}>
            <Chip on={!kind} onClick={() => setKind('')}>
              {t('web.phone.mediaAllKinds')}
            </Chip>
            {mediaKinds
              .filter((k) => (kinds[k.kind] ?? 0) > 0 || kind === k.kind)
              .map((k) => (
                <Chip key={k.kind} on={kind === k.kind} count={kinds[k.kind] ?? 0} onClick={() => setKind(k.kind)}>
                  <k.icon className="size-3.5" />
                  {k.label}
                </Chip>
              ))}
          </Chips>
        </div>
        <div className="p-3 pb-8">
          {pages.error ? (
            <Notice tone="danger">{errorMessage(pages.error)}</Notice>
          ) : pages.isPending ? (
            <div className="flex justify-center py-12 text-subtle">
              <LoaderCircle className="size-5 animate-spin" />
            </div>
          ) : items.length === 0 ? (
            <EmptyState icon={Images} title={filtered ? t('web.phone.mediaNoMatch') : (empty ?? t('web.phone.mediaEmpty'))} />
          ) : (
            <div className="grid grid-cols-2 gap-3" data-phone-media-grid>
              {items.map((m) => (
                <MediaCard key={m.id} item={m} readOnly={!change} label={agent ? undefined : m.agentTitle || m.agentName} onOpen={() => setOpenId(m.id)} />
              ))}
            </div>
          )}
          <MoreMedia pages={pages} />
        </div>
      </div>
      {/* Without onDelete, a viewer that reads only. */}
      <MediaViewer items={items} index={index} onIndex={(i) => setOpenId(items[i]?.id ?? null)} onClose={() => setOpenId(null)} onDelete={change ? setDeleting : undefined} />
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={t('agent.mediaTab.deleteTitle', { name: deleting?.name ?? '' })}
        description={t('agent.mediaTab.deleteDescription')}
        confirmLabel={t('common.delete')}
        destructive
        onConfirm={async () => {
          if (!deleting) return;
          await api.deleteMedia(deleting.id);
          setOpenId(null);
          // Its media event does the same, in every window.
          applyMediaEvent(queryClient, { ...deleting, removed: true });
        }}
      />
    </>
  );
}

// Chips is a row of filters that scrolls sideways when it doesn't fit.
export function Chips({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div role="group" aria-label={label} className="flex gap-1.5 overflow-x-auto px-3 [scrollbar-width:none]">
      {children}
    </div>
  );
}

export function Chip({ on, count, dim, onClick, children }: { on: boolean; count?: number; dim?: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button
      type="button"
      aria-pressed={on}
      onClick={onClick}
      className={cn(
        'flex min-h-11 max-w-56 shrink-0 items-center gap-1.5 rounded-full border border-line px-3 text-ui text-secondary active:bg-surface-raised',
        on && 'border-brand-400/60 bg-brand-500/15 text-title',
        dim && !on && 'text-subtle',
      )}
    >
      <span className="flex min-w-0 items-center gap-1.5 truncate">{children}</span>
      {count !== undefined && <span className="tabular-nums text-subtle">{count}</span>}
    </button>
  );
}
