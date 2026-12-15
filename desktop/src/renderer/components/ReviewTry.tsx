import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, ExternalLink, Globe, LoaderCircle, MousePointer2, Play, RotateCw } from 'lucide-react';
import { useEffect, useState, type ReactNode } from 'react';
import { api, browserViewPath } from '../lib/api';
import { useT } from '../lib/i18n';
import { tryOutside } from '../lib/reviewCase';
import { useVncView } from '../lib/useVncView';
import { cn, errorMessage } from '../lib/utils';
import { standIn } from './pip/standIn';
import { stateLabel } from './state';
import { Button } from './ui/button';
import { Kbd } from './ui/card';
import { Switch } from './ui/switch';

// TryStage is Try it (L4 of the Case Review): the agent's own app, live on
// its own desktop, on the review's stage, opened at the page the claim's
// screenshot was taken at (lib/reviewCase.ts tryUrl), so you check the claim
// yourself instead of taking the picture's word for it. It is the desktop the
// agent worked on, the same view as its Desktop tab, with your mouse and
// keyboard on it from the start (control); the claim's caption, and its Y
// and N, stay under it. Its machine must still be there: the review offers
// this only while the agent isn't a past one, and starts a stopped machine
// first, on your say. Open in your browser takes the page to your own
// browser through the preview proxy.
export function TryStage({ agent, url, control, onControl, onBack }: { agent: { ref: string; name: string; project: string }; url: string; control: boolean; onControl: (on: boolean) => void; onBack: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents, staleTime: 2_000 });
  const preview = useQuery({ queryKey: ['preview'], queryFn: api.preview, staleTime: Infinity });
  const machine = agents.data?.find((a) => a.ref === agent.ref);
  const running = machine?.state === 'running';
  // ready is the desktop shown once the first page is open; opening it
  // again keeps it shown.
  const [ready, setReady] = useState(false);
  // open opens the page on the desktop, which brings its browser up; with
  // no page to open, the browser as it is.
  const open = useMutation({
    mutationFn: () => (url ? api.browserOpen(agent.ref, url) : api.browserAction(agent.ref, 'start')),
    onSuccess: (status) => {
      queryClient.setQueryData(['browser', agent.ref], status);
      setReady(true);
    },
  });
  const start = useMutation({
    mutationFn: () => api.agentAction(agent.ref, 'start'),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ['agents'] }),
  });
  const openPage = open.mutate;
  // Opened as soon as the machine runs.
  useEffect(() => {
    if (running) openPage();
  }, [running, url, openPage]);
  // The dev preview draws a desktop in place of a stream (pip/standIn.ts).
  const drawn = standIn && machine && running && ready ? standIn(machine) : null;
  const vnc = useVncView(browserViewPath(agent.ref), running && ready && !standIn, control);
  const { view } = vnc;
  const connected = vnc.connected || !!drawn;
  const outside = url ? tryOutside(url, agent, preview.data?.addr) : '';
  const error = open.error ?? start.error;

  return (
    <div
      // As tall as the stage, in the claim's slide as in the whole body.
      className="flex h-full min-h-0 flex-1 flex-col"
      data-review-try={url || 'desktop'}
      // With control on, the keys are the agent's desktop's, not the review's.
      onKeyDown={(e) => control && connected && e.stopPropagation()}
    >
      <div className="flex min-w-0 shrink-0 flex-wrap items-center gap-2 border-b border-line-faint bg-surface-faint px-3 py-1.5">
        <Button size="sm" variant="ghost" onClick={onBack} data-review-try-back>
          <ArrowLeft />
          {t('review.try.back')}
        </Button>
        <span className="flex h-7 min-w-0 flex-1 basis-48 items-center gap-1.5 rounded-md border border-line bg-well px-2 text-caption">
          <Globe className="size-3.5 shrink-0 text-faint" />
          <span className="min-w-0 truncate font-mono text-secondary" title={url} data-review-try-url>
            {url || t('review.try.noPage')}
          </span>
        </span>
        <Button size="icon-sm" variant="ghost" disabled={!running || open.isPending} onClick={() => openPage()} aria-label={t('review.try.reload')} title={t('review.try.reload')} data-review-try-reload>
          <RotateCw />
        </Button>
        <label className="flex shrink-0 items-center gap-1.5 text-caption text-subtle" title={t('review.try.controlTip')}>
          <MousePointer2 className="size-3.5" />
          {t('review.try.control')}
          <Switch checked={control} onCheckedChange={onControl} aria-label={t('review.try.control')} data-review-try-control />
        </label>
        {url && (
          <Button size="sm" variant="secondary" disabled={!outside} title={outside || t('review.try.proxyOff')} onClick={() => void window.agentbox.openExternal(outside)} data-review-try-outside>
            <ExternalLink />
            {t('review.try.outside')}
          </Button>
        )}
      </div>
      {error && <p className="shrink-0 border-b border-line-faint px-4 py-2 text-ui text-rose-400">{errorMessage(error)}</p>}
      <div className="relative min-h-0 flex-1 bg-stage">
        <div ref={view} className="absolute inset-0" data-review-try-view={agent.ref} data-connected={connected} />
        {drawn && (
          <div className="absolute inset-0 flex items-center justify-center [container-type:size]">
            <div className="w-[min(100cqw,160cqh)]">{drawn}</div>
          </div>
        )}
        {/* Keeps your mouse away from the desktop while you only watch. */}
        {connected && !control && <div className="absolute inset-0" />}
        {connected && control && <div className="pointer-events-none absolute inset-0 ring-2 ring-inset ring-brand-400/40" />}
        {agents.isFetched && !machine && <Middle>{t('review.try.gone')}</Middle>}
        {machine && !running && (
          <Middle>
            <span>{t('review.try.stopped', { state: stateLabel(machine.state).toLowerCase() })}</span>
            <Button variant="primary" disabled={start.isPending} onClick={() => start.mutate()} data-review-try-start>
              {start.isPending ? <LoaderCircle className="animate-spin" /> : <Play />}
              {t('review.try.start')}
            </Button>
          </Middle>
        )}
        {running && !connected && !error && (
          <Middle>
            <span className="flex items-center gap-2">
              <LoaderCircle className="size-4 animate-spin" />
              {open.isPending || !ready ? t('review.try.opening') : t('review.try.connecting')}
            </span>
          </Middle>
        )}
      </div>
      <div className="flex h-8 shrink-0 items-center gap-2 border-t border-line-faint px-4 text-caption text-subtle">
        <span className={cn('min-w-0 truncate', control && connected && 'text-brand-300')}>{control ? t('review.try.yours') : t('review.try.viewOnly')}</span>
        <span className="ml-auto flex shrink-0 items-center gap-1 max-md:hidden">
          {control ? (
            t('review.try.leaveControl')
          ) : (
            <>
              <Kbd>Esc</Kbd>
              {t('review.try.leave')}
            </>
          )}
        </span>
      </div>
    </div>
  );
}

function Middle({ children }: { children: ReactNode }) {
  return <div className="absolute inset-0 flex flex-col items-center justify-center gap-3 px-6 text-center text-ui text-subtle">{children}</div>;
}
