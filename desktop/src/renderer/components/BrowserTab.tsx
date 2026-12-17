import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Camera, ClipboardPaste, Circle, Ellipsis, Globe, Maximize, Minimize, LoaderCircle, Monitor, MousePointer2, MousePointerClick, Play, Square } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api, browserViewPath } from '../lib/api';
import { displayName } from '../lib/agentName';
import { useT } from '../lib/i18n';
import { clock } from '../lib/media';
import { useFullscreen } from '../lib/useFullscreen';
import { useVncView } from '../lib/useVncView';
import { standIn } from './pip/standIn';
import { PickButton, usePicker } from './PickElement';
import { cn, errorMessage } from '../lib/utils';
import { Button } from './ui/button';
import { Code, Notice } from './ui/card';
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from './ui/menu';
import { stateLabel } from './state';
import { Switch } from './ui/switch';
import { Tip } from './ui/tooltip';

// BrowserTab shows the agent's desktop live: the display, with Chromium as one
// window on it. You can capture it into Media and take over its mouse and
// keyboard; there is no address bar, because a page is opened on the desktop
// itself, by the agent or by you with Take control. The browser is not a
// condition for any of it — a desktop with no browser on it still shows.
export function BrowserTab({ agent, onOpenMedia }: { agent: T.Agent; onOpenMedia: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const running = agent.state === 'running';
  const status = useQuery({ queryKey: ['browser', agent.ref], queryFn: () => api.browser(agent.ref), enabled: running, refetchInterval: 3_000 });
  const recording = useQuery({
    queryKey: ['recording', agent.ref],
    queryFn: () => api.recording(agent.ref),
    enabled: running,
    refetchInterval: (query) => (query.state.data?.recording ? 2_000 : 10_000),
  });
  const [control, setControl] = useState(false);
  const [now, setNow] = useState(Date.now());
  const desktopUp = running && status.data?.display === true;
  const browserUp = running && status.data?.running === true;
  const picker = usePicker(agent, agent.ref);
  // Picking takes the pointer, as control does: the overlay is on the page.
  const pointer = control || picker.picking;
  const { view, connected, paste } = useVncView(browserViewPath(agent.ref), desktopUp, pointer);
  const screen = useFullscreen<HTMLDivElement>();
  const toggleScreen = screen.toggle;
  // Shift+F11, not F11: that one is the window's. In control the keys belong to the agent's desktop.
  useEffect(() => {
    if (!connected || control) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'F11' || !event.shiftKey) return;
      event.preventDefault();
      toggleScreen();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [connected, control, toggleScreen]);
  const page = status.data?.pages?.[0];
  const isRecording = recording.data?.recording === true;

  const setStatus = (next: T.BrowserStatus) => queryClient.setQueryData(['browser', agent.ref], next);
  const saved = (item: T.MediaItem) => toast(t('agent.media.saved', { name: item.name }), { action: { label: t('agent.media.view'), onClick: onOpenMedia } });
  const start = useMutation({ mutationFn: () => api.browserAction(agent.ref, 'start'), onSuccess: setStatus });
  const stop = useMutation({ mutationFn: () => api.browserAction(agent.ref, 'stop'), onSuccess: setStatus });
  const shot = useMutation({ mutationFn: (req: T.ScreenshotRequest | void) => api.screenshot(agent.ref, req ?? {}), onSuccess: saved });
  const record = useMutation({
    mutationFn: (input?: string): Promise<T.MediaItem | T.RecordingStatus> =>
      isRecording ? api.stopRecording(agent.ref) : api.startRecording(agent.ref, { name: 'browser recording', input }),
    onSuccess: (result) => {
      void queryClient.invalidateQueries({ queryKey: ['recording', agent.ref] });
      if ('id' in result) saved(result);
    },
  });
  const error = start.error ?? stop.error ?? shot.error ?? record.error;

  useEffect(() => {
    if (!isRecording) return;
    const timer = setInterval(() => setNow(Date.now()), 1_000);
    return () => clearInterval(timer);
  }, [isRecording]);

  const elapsed = recording.data?.startedAt ? (now - new Date(recording.data.startedAt).getTime()) / 1000 : 0;

  return (
    <div className="flex h-full flex-col">
      <div className="flex h-12 shrink-0 items-center gap-2 border-b border-line-faint px-3">
        {/* What the desktop has on it, not a way to drive it: a page is opened
            on the desktop itself, with Take control, like any other window. */}
        <span
          className={cn(
            'flex h-8 min-w-0 max-w-[45%] shrink items-center gap-2 rounded-full bg-well px-3 text-ui',
            browserUp ? 'text-secondary' : 'text-subtle',
          )}
          aria-label={t('agent.browser.browser')}
        >
          <span className={cn('size-1.5 shrink-0 rounded-full', browserUp ? 'bg-emerald-400' : 'bg-faint')} />
          <Globe className="size-3.5 shrink-0 text-subtle" />
          <span className="truncate">
            {browserUp ? page?.title || page?.url || t('agent.browser.noPage') : desktopUp ? t('agent.browser.noBrowser') : t('agent.browser.desktopOff')}
          </span>
        </span>
        <div className="flex-1" />
        <PickButton picking={picker.picking} disabled={!browserUp || !connected} onToggle={picker.toggle} />
        <Tip label={t('agent.browser.screenshotTip')}>
          <Button size="sm" disabled={!browserUp || shot.isPending} onClick={() => shot.mutate()}>
            {shot.isPending ? <LoaderCircle className="animate-spin" /> : <Camera />}
            {t('agent.browser.screenshot')}
          </Button>
        </Tip>
        {isRecording ? (
          <Button size="sm" className="border-rose-400/30 bg-rose-500/15 text-rose-100 hover:bg-rose-500/25" disabled={record.isPending} onClick={() => record.mutate()}>
            {record.isPending ? <LoaderCircle className="animate-spin" /> : <span className="size-2 rounded-[3px] bg-rose-400" />}
            <span className="font-mono tabular-nums">{clock(elapsed)}</span>
            {t('agent.browser.stopRecording')}
          </Button>
        ) : (
          <Menu>
            <Tip label={t('agent.browser.recordTip')}>
              <MenuTrigger asChild>
                <Button size="sm" disabled={!desktopUp || record.isPending}>
                  {record.isPending ? <LoaderCircle className="animate-spin" /> : <span className="size-2.5 rounded-full bg-rose-500" />}
                  {t('agent.browser.record')}
                </Button>
              </MenuTrigger>
            </Tip>
            <MenuContent>
              <MenuItem icon={Circle} onSelect={() => record.mutate()}>
                {t('agent.browser.recordScreen')}
              </MenuItem>
              <MenuItem icon={MousePointerClick} onSelect={() => record.mutate('desktop')}>
                {t('agent.browser.recordInput')}
              </MenuItem>
            </MenuContent>
          </Menu>
        )}

        <div className="mx-1 h-5 w-px bg-line-strong" />
        <Tip label={`${t(screen.full ? 'agent.browser.exitFullscreen' : 'agent.browser.fullscreen')} (Shift+F11)`}>
          <Button size="icon-sm" variant="ghost" disabled={!connected} aria-label={t(screen.full ? 'agent.browser.exitFullscreen' : 'agent.browser.fullscreen')} onClick={screen.toggle} data-fullscreen-toggle>
            {screen.full ? <Minimize /> : <Maximize />}
          </Button>
        </Tip>
        <label className={cn('flex shrink-0 items-center gap-2 whitespace-nowrap rounded-lg px-1.5 py-1 text-ui text-tertiary', control && 'text-brand-200')}>
          <Switch id="browser-control" checked={control} disabled={!connected} onCheckedChange={setControl} />
          <MousePointer2 className="size-3.5" />
          {t('agent.browser.takeControl')}
        </label>
        <Menu>
          <MenuTrigger asChild>
            <Button size="icon-sm" variant="ghost" aria-label={t('agent.browser.actions')}>
              <Ellipsis />
            </Button>
          </MenuTrigger>
          <MenuContent>
            <MenuItem icon={Camera} disabled={!browserUp} onSelect={() => shot.mutate({ fullPage: true, name: 'full page' })}>
              {t('agent.browser.fullPage')}
            </MenuItem>
            <MenuItem icon={Monitor} disabled={!desktopUp} onSelect={() => shot.mutate({ target: 'display', name: 'screen' })}>
              {t('agent.browser.wholeScreen')}
            </MenuItem>
            <MenuItem icon={ClipboardPaste} disabled={!connected} onSelect={() => void paste()}>
              {t('agent.browser.sendClipboard')}
            </MenuItem>
            <MenuSeparator />
            {desktopUp && !browserUp && (
              <MenuItem icon={Play} onSelect={() => start.mutate()}>
                {t('agent.browser.startBrowser')}
              </MenuItem>
            )}
            {desktopUp ? (
              <MenuItem icon={Square} onSelect={() => stop.mutate()}>
                {t('agent.browser.stopDesktop')}
              </MenuItem>
            ) : (
              <MenuItem icon={Play} disabled={!running} onSelect={() => start.mutate()}>
                {t('agent.browser.startDesktop')}
              </MenuItem>
            )}
          </MenuContent>
        </Menu>
      </div>
      {error && (
        <div className="px-4 pt-3">
          <Notice>{errorMessage(error)}</Notice>
        </div>
      )}

      <div ref={screen.ref} className="relative min-h-0 flex-1 bg-stage">
        <div ref={view} className="absolute inset-0" data-browser-view={agent.ref} data-connected={connected} />
        {/* Keeps your mouse and keyboard away from the browser until you take control. */}
        {connected && !pointer && <div className="absolute inset-0" data-view-guard />}
        {standIn ? (
          // Fits the screen whole, as the live view does.
          <div className="absolute inset-0 flex items-center justify-center [container-type:size]">
            <div className="w-[min(100cqw,160cqh)]">{standIn(agent)}</div>
          </div>
        ) : !desktopUp && (
          <div className="absolute inset-0 flex items-center justify-center">
            <div className="grid max-w-md animate-slide-up justify-items-center gap-3 text-center">
              <div className="flex size-12 items-center justify-center rounded-2xl border border-line-strong bg-surface">
                <Monitor className="size-5 text-muted" />
              </div>
              <p className="text-sm text-tertiary">
                {running ? t('agent.browser.notRunning', { name: agent.name }) : t('agent.view.isState', { name: agent.title || displayName(agent), state: stateLabel(agent.state) })}
              </p>
              <p className="text-xs leading-relaxed text-subtle">
                {t.rich('agent.browser.explain', { code: (c) => <Code>{c}</Code> })}
              </p>
              {running && (
                <Button variant="primary" className="mt-1" disabled={start.isPending} onClick={() => start.mutate()}>
                  {start.isPending ? <LoaderCircle className="animate-spin" /> : <Play />}
                  {t('agent.browser.startDesktop')}
                </Button>
              )}
            </div>
          </div>
        )}
        {desktopUp && !connected && (
          <div className="absolute inset-0 flex items-center justify-center text-sm text-subtle">
            <LoaderCircle className="mr-2 size-4 animate-spin" />
            {t('agent.browser.connecting')}
          </div>
        )}
        {screen.full && (
          <Button size="icon-sm" className="absolute right-3 top-3 z-10 opacity-60 hover:opacity-100" aria-label={t('agent.browser.exitFullscreen')} onClick={screen.toggle}>
            <Minimize />
          </Button>
        )}
        {pointer && connected && <div className={cn('pointer-events-none absolute inset-0 rounded-b-2xl ring-2 ring-inset', picker.picking ? 'ring-brand-400/80' : 'ring-brand-400/40')} />}
      </div>

      <div className="flex h-8 shrink-0 items-center gap-3 border-t border-line-faint px-4 text-xs text-subtle">
        {isRecording && (
          <span className="shrink-0 text-rose-300">
            {recording.data?.input === 'desktop' ? t('agent.browser.recordingInput') : t('agent.browser.recording')}
          </span>
        )}
        <span className="ml-auto shrink-0">
          {!desktopUp ? '' : picker.picking ? t('pick.footer') : control ? t('agent.browser.controlOn') : t('agent.browser.viewOnly')}
        </span>
      </div>
    </div>
  );
}
