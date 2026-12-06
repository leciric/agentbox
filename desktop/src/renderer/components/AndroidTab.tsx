import { useIsMutating, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Camera, Check, ClipboardPaste, Ellipsis, FileText, LoaderCircle, MousePointer2, Play, Smartphone, Square, TriangleAlert, Wrench } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { androidStreamPath, api } from '../lib/api';
import { useT } from '../lib/i18n';
import { clock } from '../lib/media';
import { cn, errorMessage } from '../lib/utils';
import { DeviceStreamView, type DeviceStreamHandle } from './device/DeviceStreamView';
import type { StreamState } from './device/session';
import { bootProgress, bootStep, bootSteps, type BootStep } from './androidBoot';
import { Button } from './ui/button';
import { Code, Notice } from './ui/card';
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from './ui/menu';
import { stateLabel } from './state';
import { Switch } from './ui/switch';
import { Tip } from './ui/tooltip';

// When each agent's emulator was started from here, so its progress survives
// the panel switching views (the start request lasts until Android booted).
const bootStarts = new Map<string, number>();

// AndroidTab shows the agent's own Android emulator, shaped like the phone it
// is. You can start it, watch it boot, capture it into Media, and tap and type on it.
// compact (UI v2's narrow panel) names its toolbar's buttons in tooltips only.
export function AndroidTab({ agent, onOpenMedia, onSetup, compact = false }: { agent: T.Agent; onOpenMedia: () => void; onSetup: () => void; compact?: boolean }) {
  const t = useT();
  const queryClient = useQueryClient();
  const running = agent.state === 'running';
  const status = useQuery({
    queryKey: ['android', agent.ref],
    queryFn: () => api.android(agent.ref),
    enabled: running,
    refetchInterval: (query) => (query.state.data?.running && !query.state.data.booted ? 1_500 : 5_000),
  });
  const recording = useQuery({
    queryKey: ['recording', agent.ref],
    queryFn: () => api.recording(agent.ref),
    enabled: running,
    refetchInterval: (query) => (query.state.data?.recording ? 2_000 : 10_000),
  });
  const [control, setControl] = useState(false);
  const [now, setNow] = useState(Date.now());
  const [startedAt, setStartedAt] = useState<number | null>(() => bootStarts.get(agent.ref) ?? null);
  const booted = running && status.data?.booted === true;
  const device = useRef<DeviceStreamHandle>(null);
  const [stream, setStream] = useState<StreamState['phase']>('connecting');
  const connected = stream === 'playing';
  const paste = async () => {
    const text = await window.agentbox.readText();
    if (text) device.current?.send({ type: 'text', text });
  };

  const setStatus = (next: T.AndroidStatus) => queryClient.setQueryData(['android', agent.ref], next);
  const saved = (item: T.MediaItem) => toast(t('agent.media.saved', { name: item.name }), { action: { label: t('agent.media.view'), onClick: onOpenMedia } });
  const startKey = ['android-start', agent.ref];
  const start = useMutation({
    mutationKey: startKey,
    mutationFn: () => api.startAndroid(agent.ref),
    onMutate: () => {
      const at = Date.now();
      bootStarts.set(agent.ref, at);
      setStartedAt(at);
      // The request lasts until Android has booted; meanwhile the status shows it starting.
      setTimeout(() => void queryClient.invalidateQueries({ queryKey: ['android', agent.ref] }), 1_500);
    },
    onSuccess: setStatus,
    onError: () => {
      bootStarts.delete(agent.ref);
      setStartedAt(null);
    },
  });
  // A start from before this view mounted (another view of the panel, or the
  // cockpit) is still under way.
  const startPending = useIsMutating({ mutationKey: startKey }) > 0;
  const stop = useMutation({ mutationFn: () => api.stopAndroid(agent.ref), onSuccess: setStatus });
  const shot = useMutation({ mutationFn: () => api.screenshot(agent.ref, { target: 'android', name: 'android screenshot' }), onSuccess: saved });
  const logs = useMutation({ mutationFn: () => api.addLogs(agent.ref, { android: true, since: '10m', name: 'logcat' }), onSuccess: saved });
  const isRecording = recording.data?.recording === true;
  const recordingHere = isRecording && recording.data?.target === 'android';
  const record = useMutation({
    mutationFn: (): Promise<T.MediaItem | T.RecordingStatus> =>
      recordingHere ? api.stopRecording(agent.ref) : api.startRecording(agent.ref, { target: 'android', name: 'android recording' }),
    onSuccess: (result) => {
      void queryClient.invalidateQueries({ queryKey: ['recording', agent.ref] });
      if ('id' in result) saved(result);
    },
  });
  const error = start.error ?? stop.error ?? shot.error ?? logs.error ?? record.error;
  const starting = startPending || (status.data?.running === true && !booted);
  // Booted, the screen still connecting after a start watched from here is
  // the boot's last step; once it plays, the boot is over.
  const step: BootStep | null = bootStep({ pending: startPending, status: running ? status.data : undefined, stream, watched: startedAt !== null });
  useEffect(() => {
    if (!booted || stream === 'connecting') return;
    bootStarts.delete(agent.ref);
    setStartedAt(null);
  }, [booted, stream, agent.ref]);

  useEffect(() => {
    if (!recordingHere && !step) return;
    const timer = setInterval(() => setNow(Date.now()), 1_000);
    return () => clearInterval(timer);
  }, [recordingHere, step]);

  const elapsed = recording.data?.startedAt ? (now - new Date(recording.data.startedAt).getTime()) / 1000 : 0;
  const image = status.data?.images[0];

  return (
    <div className="flex h-full flex-col">
      <div className="flex h-12 shrink-0 items-center gap-2 border-b border-line-faint px-3">
        <span
          className={cn(
            'flex h-8 min-w-0 items-center gap-2 rounded-full bg-well px-3 text-ui',
            booted ? 'text-secondary' : 'text-subtle',
          )}
          aria-label={t('agent.android.device')}
        >
          <span className={cn('size-1.5 shrink-0 rounded-full', booted ? 'bg-emerald-400' : starting ? 'bg-amber-400' : 'bg-faint')} />
          <Smartphone className="size-3.5 shrink-0 text-subtle" />
          <span className="truncate">{booted ? status.data?.device : starting ? t('agent.android.starting') : t('agent.android.off')}</span>
        </span>
        <div className="flex-1" />
        <Tip label={t('agent.android.screenshotTip')}>
          <Button size="sm" aria-label={compact ? t('agent.browser.screenshot') : undefined} disabled={!booted || shot.isPending} onClick={() => shot.mutate()}>
            {shot.isPending ? <LoaderCircle className="animate-spin" /> : <Camera />}
            {!compact && t('agent.browser.screenshot')}
          </Button>
        </Tip>
        {recordingHere ? (
          <Button size="sm" className="border-rose-400/30 bg-rose-500/15 text-rose-100 hover:bg-rose-500/25" aria-label={compact ? t('agent.browser.stopRecording') : undefined} disabled={record.isPending} onClick={() => record.mutate()}>
            {record.isPending ? <LoaderCircle className="animate-spin" /> : <span className="size-2 rounded-[3px] bg-rose-400" />}
            <span className="font-mono tabular-nums">{clock(elapsed)}</span>
            {!compact && t('agent.browser.stopRecording')}
          </Button>
        ) : (
          <Tip label={isRecording ? t('agent.android.browserRecording') : t('agent.android.recordTip')}>
            <Button size="sm" aria-label={compact ? t('agent.browser.record') : undefined} disabled={!booted || isRecording || record.isPending} onClick={() => record.mutate()}>
              {record.isPending ? <LoaderCircle className="animate-spin" /> : <span className="size-2.5 rounded-full bg-rose-500" />}
              {!compact && t('agent.browser.record')}
            </Button>
          </Tip>
        )}
        <div className="mx-1 h-5 w-px bg-line-strong" />
        <label className={cn('flex items-center gap-2 rounded-lg px-1.5 py-1 text-ui text-tertiary', control && 'text-brand-200')}>
          <Switch id="android-control" checked={control} disabled={!connected} onCheckedChange={setControl} />
          <MousePointer2 className="size-3.5" />
          {compact ? <span className="sr-only">{t('agent.browser.takeControl')}</span> : t('agent.browser.takeControl')}
        </label>
        <Menu>
          <MenuTrigger asChild>
            <Button size="icon-sm" variant="ghost" aria-label={t('agent.android.actions')}>
              <Ellipsis />
            </Button>
          </MenuTrigger>
          <MenuContent>
            <MenuItem icon={FileText} disabled={!booted} onSelect={() => logs.mutate()}>
              {t('agent.android.saveLogcat')}
            </MenuItem>
            <MenuItem icon={ClipboardPaste} disabled={!connected} onSelect={() => void paste()}>
              {t('agent.android.sendClipboard')}
            </MenuItem>
            <MenuSeparator />
            {status.data?.running ? (
              <MenuItem icon={Square} disabled={stop.isPending} onSelect={() => stop.mutate()}>
                {t('agent.android.stop')}
              </MenuItem>
            ) : (
              <MenuItem icon={Play} disabled={!running || !status.data?.available || starting} onSelect={() => start.mutate()}>
                {t('agent.android.start')}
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

      <div className="relative min-h-0 flex-1 overflow-hidden bg-[radial-gradient(ellipse_at_center,rgb(124_58_237/0.10),transparent_60%)]">
        {booted && (
          <div className="absolute inset-5" data-android-view={agent.ref} data-connected={connected}>
            <DeviceStreamView
              ref={device}
              path={androidStreamPath(agent.ref)}
              enabled={booted}
              control={control}
              buttons={['back', 'home', 'recents', 'rotate']}
              onState={(state) => setStream(state.phase)}
            />
          </div>
        )}
        {booted && step === 'screen' && (
          <div className="absolute inset-0 flex items-center justify-center bg-surface/80 p-6 backdrop-blur-sm">
            <BootProgress step={step} startedAt={startedAt} now={now} />
          </div>
        )}

        {!booted && (
          <div className="absolute inset-0 flex items-center justify-center p-6">
            <div className="grid max-w-md animate-slide-up justify-items-center gap-3 text-center">
              <div className="relative flex h-24 w-12 items-center justify-center rounded-[14px] border border-line-vivid bg-gradient-to-b from-surface-raised to-surface-faint">
                <span className="absolute top-1.5 h-1 w-3 rounded-full bg-surface-vivid" />
                {starting ? <LoaderCircle className="size-5 animate-spin text-brand-300" /> : <Smartphone className="size-5 text-muted" />}
              </div>
              {!running ? (
                <p className="text-sm text-tertiary">
                  {t('agent.view.isState', { name: agent.title || agent.name, state: stateLabel(agent.state) })}
                </p>
              ) : step ? (
                <BootProgress step={step} startedAt={startedAt} now={now} />
              ) : status.data && !status.data.available ? (
                <>
                  <p className="flex items-center gap-2 text-sm text-secondary">
                    <TriangleAlert className="size-4 text-amber-300" />
                    {status.data.unsupported ? t('agent.android.unsupported') : t('agent.android.unavailable')}
                  </p>
                  <p className="text-xs leading-relaxed text-subtle">{status.data.problem}</p>
                  {!status.data.unsupported && (
                    <Button className="mt-1" onClick={onSetup}>
                      <Wrench />
                      {t('agent.android.openSettings')}
                    </Button>
                  )}
                </>
              ) : (
                <>
                  <p className="text-sm text-secondary">{t('agent.android.notRunning', { name: agent.name })}</p>
                  <p className="text-xs leading-relaxed text-subtle">
                    {t.rich(image ? 'agent.android.explainApi' : 'agent.android.explain', {
                      api: image?.split(';')[1]?.replace('android-', 'API ') ?? '',
                      code: (c) => <Code>{c}</Code>,
                    })}
                  </p>
                  <Button variant="primary" className="mt-1" disabled={!status.data} onClick={() => start.mutate()} data-android-start>
                    <Play />
                    {t('agent.android.start')}
                  </Button>
                </>
              )}
            </div>
          </div>
        )}
      </div>

      <div className="flex h-8 shrink-0 items-center gap-3 border-t border-line-faint px-4 text-xs text-subtle">
        <span className="truncate font-mono text-caption">{booted ? status.data?.image : ''}</span>
        {booted && (
          <Tip
            side="top"
            label={
              status.data?.gpu
                ? t('agent.android.gpuTip')
                : status.data?.gpuProblem
                  ? t('agent.android.gpuFailedTip', { problem: status.data.gpuProblem })
                  : t('agent.android.softwareTip')
            }
          >
            <span className={cn('shrink-0', !status.data?.gpu && status.data?.gpuProblem && 'text-amber-400')}>
              {status.data?.gpu ? t('agent.android.gpu') : t('agent.android.software')}
            </span>
          </Tip>
        )}
        <span className="ml-auto shrink-0">
          {!booted ? '' : control ? t('agent.android.controlOn') : t('agent.android.viewOnly')}
        </span>
      </div>
    </div>
  );
}

// BootProgress is the emulator's boot, step by step: the machine made ready,
// the emulator's virtual machine, Android's own boot, then its screen.
function BootProgress({ step, startedAt, now }: { step: BootStep; startedAt: number | null; now: number }) {
  const t = useT();
  const elapsed = startedAt ? Math.max(0, (now - startedAt) / 1000) : null;
  const at = bootSteps.indexOf(step);
  return (
    <div className="grid w-64 max-w-full gap-3 text-left" role="status" aria-live="polite" data-android-boot={step}>
      <p className="text-center text-sm text-secondary">{t('agent.android.starting')}</p>
      <div className="h-1 overflow-hidden rounded-full bg-well" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(bootProgress(step, elapsed) * 100)}>
        <div className="h-full rounded-full bg-brand-400 transition-[width] duration-1000 ease-linear" style={{ width: `${bootProgress(step, elapsed) * 100}%` }} />
      </div>
      <ol className="grid gap-1.5">
        {bootSteps.map((s, i) => (
          <li key={s} className={cn('flex items-center gap-2 text-xs', i < at ? 'text-tertiary' : i === at ? 'text-secondary' : 'text-faint')}>
            {i < at ? <Check className="size-3.5 shrink-0 text-emerald-400" /> : i === at ? <LoaderCircle className="size-3.5 shrink-0 animate-spin text-brand-300" /> : <span className="mx-[5px] size-1 shrink-0 rounded-full bg-current" />}
            <span className="min-w-0 truncate">{t(`agent.android.boot.${s}`)}</span>
          </li>
        ))}
      </ol>
      <p className="text-center text-xs text-subtle">
        {elapsed === null ? t('agent.android.booting') : t('agent.android.bootingSoFar', { seconds: Math.round(elapsed) })}
      </p>
    </div>
  );
}
