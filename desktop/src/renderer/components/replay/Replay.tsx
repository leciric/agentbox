// An agent's run watched again (lib/replay.ts): a scrubber over all of it,
// and at each moment what the agent said, what it did, the files it had
// changed and the picture from then. It opens over whatever is there, from an
// agent's menu, a past agent's page and the Timeline panel.
//
// The index comes first and draws the scrubber; what was said and done comes
// a page of moments at a time, the page under the playhead and the one after.
import { useQueries, useQuery } from '@tanstack/react-query';
import { ChevronLeft, ChevronRight, CircleHelp, GitCommitHorizontal, GitPullRequest, LoaderCircle, MessageSquare, MessageSquareReply, MessageSquareText, Pause, Play, Share2, TriangleAlert, type LucideIcon } from 'lucide-react';
import { memo, useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent, type ReactNode } from 'react';
import type * as T from '../../../shared/api';
import type { View } from '../../App';
import { api } from '../../lib/api';
import { useT, type MessageKey } from '../../lib/i18n';
import { mediaUrl } from '../../lib/media';
import * as R from '../../lib/replay';
import { requestReveal } from '../../lib/reveal';
import { mmss, type StepKind } from '../../lib/timeline';
import { useSaveShare } from '../../lib/useSaveShare';
import { cn, errorMessage } from '../../lib/utils';
import { Markdown } from '../chat/Markdown';
import { kindText, kindTone } from '../timeline/Timeline';
import { Button } from '../ui/button';
import { Notice } from '../ui/card';
import { Dialog, DialogContent, DialogTitle } from '../ui/dialog';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '../ui/tabs';

const markIcon: Record<R.MarkKind, LucideIcon> = {
  turn: MessageSquare,
  commit: GitCommitHorizontal,
  failed: TriangleAlert,
  question: CircleHelp,
  answer: MessageSquareReply,
  pr: GitPullRequest,
};
const markTone: Record<R.MarkKind, string> = {
  turn: 'bg-zinc-400',
  commit: 'bg-emerald-400',
  failed: 'bg-rose-500',
  question: 'bg-amber-400',
  answer: 'bg-sky-400',
  pr: 'bg-brand-400',
};
const markText: Record<R.MarkKind, string> = {
  turn: 'text-secondary',
  commit: 'text-emerald-400',
  failed: 'text-rose-400',
  question: 'text-amber-400',
  answer: 'text-sky-400',
  pr: 'text-brand-400',
};

// The timeline has no hue for what only a replay shows.
const stepKind = (kind: string): StepKind => (kind === 'message' || kind === 'question' ? 'task' : kind in kindTone ? (kind as StepKind) : 'run');

const secs = (ms: number) => mmss(ms / 1000);

// ReplayHost shows the replay something asked to open (openReplay), one for
// the whole window, in App.
export function ReplayHost({ onSelect }: { onSelect: (view: View) => void }) {
  const of = R.useOpenedReplay();
  return (
    <Dialog open={!!of} onOpenChange={(open) => !open && R.openReplay(null)}>
      {of && <Replay key={of.ref} of={of} onSelect={onSelect} />}
    </Dialog>
  );
}

function Replay({ of, onSelect }: { of: R.ReplayOf; onSelect: (view: View) => void }) {
  const t = useT();
  const query = useQuery({
    queryKey: ['replay', of.ref],
    queryFn: () => api.replay(of.ref),
    staleTime: 5_000,
    refetchInterval: (q) => (q.state.data?.working ? 10_000 : false),
  });
  const run = query.data;
  const [project, agent] = of.ref.split('/');
  return (
    <DialogContent className="flex h-[92vh] max-h-[92vh] max-w-[1480px] flex-col gap-0 overflow-hidden p-0" data-replay={of.ref}>
      <header className="flex min-w-0 shrink-0 items-center gap-3 border-b border-line-faint py-3 pl-5 pr-14">
        <DialogTitle className="min-w-0 truncate">{of.title || agent}</DialogTitle>
        <span className="hidden min-w-0 shrink truncate font-mono text-caption text-subtle sm:block">{of.ref}</span>
        {run?.working && (
          <span className="flex shrink-0 items-center gap-1.5 text-caption text-subtle">
            <span className="size-2 animate-working rounded-full bg-emerald-400" /> {t('replay.working')}
          </span>
        )}
        <Export agentRef={of.ref} disabled={!run?.times.length} />
      </header>
      {run && (run.times.length > 0 || run.media.length > 0) ? (
        <Player
          agentRef={of.ref}
          run={run}
          onShowInChat={(item) => {
            R.openReplay(null);
            of.onLeave?.();
            requestReveal({ chat: { project: project!, agent, item } });
            onSelect(of.past ? { kind: 'pastAgents', ref: of.ref } : { kind: 'agent', ref: of.ref, tab: 'chat' });
          }}
        />
      ) : (
        <div className="flex flex-1 items-center justify-center p-6 text-ui text-subtle">
          {query.error ? <Notice>{t('replay.failedToLoad', { error: errorMessage(query.error) })}</Notice> : query.isPending ? <LoaderCircle className="size-5 animate-spin" aria-label={t('common.loading')} /> : t('replay.empty')}
        </div>
      )}
    </DialogContent>
  );
}

function Export({ agentRef, disabled }: { agentRef: string; disabled: boolean }) {
  const t = useT();
  const { saving, save } = useSaveShare(agentRef, true);
  return (
    <Button size="sm" variant="ghost" className="ml-auto h-7 shrink-0" disabled={disabled || saving} onClick={() => void save()} title={t('replay.exportTitle')} data-replay-export>
      {saving ? <LoaderCircle className="animate-spin" /> : <Share2 />}
      {t('replay.export')}
    </Button>
  );
}

// useMoments reads the pages the moments wanted are on, and ahead's. A page
// is known by what it holds (Replay.pages), so one that hasn't changed is
// read once, however often a running agent's index is.
function useMoments(ref: string, run: T.Replay, wanted: number[], ahead: number) {
  const pageOf = (i: number) => Math.floor(i / run.pageSize);
  const pages = [...new Set([...wanted.filter((i) => i >= 0), Math.min(ahead, run.times.length - 1)].filter((i) => i >= 0).map(pageOf))];
  const settled = useSettled(pages.join(','));
  const list = settled ? settled.split(',').map(Number) : [];
  const results = useQueries({
    queries: list.map((page) => ({
      queryKey: ['replayPage', ref, page, run.pages[page]],
      queryFn: () => api.replayPage(ref, page),
      staleTime: Infinity,
      gcTime: 60_000,
    })),
  });
  // A page already read under an older hash is still nearly right: it shows
  // until the new one is here.
  const kept = useRef(new Map<number, T.ReplayMoment[]>());
  results.forEach((r) => r.data && kept.current.set(r.data.page, r.data.moments));
  for (const page of kept.current.keys()) if (!pages.includes(page) && !list.includes(page) && kept.current.size > 12) kept.current.delete(page);
  return {
    at: (i: number): T.ReplayMoment | undefined => (i < 0 ? undefined : kept.current.get(pageOf(i))?.[i % run.pageSize]),
    failed: results.some((r) => r.isError),
  };
}

// useSettled is value once it has stayed the same for a moment: dragging
// across the whole run reads the page it stops on, not every one it crossed.
function useSettled(value: string): string {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    if (value === settled) return;
    const timer = setTimeout(() => setSettled(value), 60);
    return () => clearTimeout(timer);
  }, [value, settled]);
  return settled;
}

function Player({ agentRef, run, onShowInChat }: { agentRef: string; run: T.Replay; onShowInChat: (item: string) => void }) {
  const t = useT();
  const shots = useMemo(() => R.shotsOf(run), [run]);
  const track = useMemo(() => R.trackOf(run, shots), [run, shots]);
  const marks = useMemo(() => R.placeMarks(track, run.marks), [track, run]);
  const lately = useMemo(() => R.lately(run.kinds), [run]);
  const changeTimes = useMemo(() => run.changes.map((c) => c.at), [run]);
  const [hidden, setHidden] = useState<ReadonlySet<string>>(new Set());
  const shown = useMemo(() => marks.filter((m) => !hidden.has(m.mark.kind)), [marks, hidden]);
  const [x, setX] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [speed, setSpeed] = useState<R.Speed>(R.defaultSpeed);

  useEffect(() => {
    if (!playing) return;
    let last = performance.now();
    let frame = requestAnimationFrame(function tick(now) {
      const dt = now - last;
      last = now;
      setX((v) => R.advance(track, shots, v, dt, speed));
      frame = requestAnimationFrame(tick);
    });
    return () => cancelAnimationFrame(frame);
  }, [playing, speed, track, shots]);
  const ended = x >= track.length;
  useEffect(() => {
    if (ended) setPlaying(false);
  }, [ended]);
  const play = useCallback(() => {
    if (!playing && ended) setX(0);
    setPlaying(!playing);
  }, [playing, ended]);

  const at = R.clockAt(track, x);
  const i = R.lastAt(run.times, at + 0.5);
  const said = i < 0 ? -1 : lately.said[i]!;
  const done = i < 0 ? -1 : lately.done[i]!;
  const moments = useMoments(agentRef, run, [said, done], i + run.pageSize);
  const spoken = R.spokenAt(run.marks, at + 0.5, said < 0 ? 0 : run.times[said]!);
  const change = R.lastAt(changeTimes, at + 0.5);
  const files = useMemo(() => R.filesAt(run, change), [run, change]);
  const shot = R.shotAt(shots, at);
  const start = new Date(run.start).getTime();
  const passed = shown.findLastIndex((m) => m.x <= x + 1);
  const jump = useCallback((by: 1 | -1) => setX((v) => R.nextMark(shown, v, by)?.x ?? v), [shown]);

  const onKey = (e: KeyboardEvent) => {
    const el = e.target as HTMLElement;
    if (e.key === ' ' && !el.closest('button')) play();
    else if ((e.key === 'ArrowLeft' || e.key === 'ArrowRight') && !el.closest('[role=tab]')) {
      const by = e.key === 'ArrowRight' ? 1 : -1;
      if (e.shiftKey) jump(by);
      else setX((v) => R.stepBy(track, run.times, v, by));
    } else return;
    e.preventDefault();
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col" onKeyDown={onKey}>
      <div className="grid min-h-0 flex-1 grid-rows-[minmax(0,1fr)_minmax(0,14rem)] md:grid-cols-[minmax(0,1fr)_14rem] md:grid-rows-1 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <div className="flex min-h-0 min-w-0 flex-col">
          {shot && <Picture shot={shot} playing={playing} rate={Math.min(speed, R.maxVideoSpeed)} at={secs(R.placeOf(track, shot.shot.from))} />}
          <div className={cn('grid min-h-0 grid-cols-2', shot ? 'flex-[2] border-t border-line-faint' : 'flex-1')}>
            <Said moment={spoken ? undefined : moments.at(said)} kind={spoken?.kind ?? run.kinds[said]} text={spoken?.text} at={said < 0 && !spoken ? undefined : secs(R.placeOf(track, spoken?.at ?? run.times[said]!))} loading={!spoken && said >= 0 && !moments.at(said)} failed={moments.failed} onShowInChat={onShowInChat} />
            <Did moment={moments.at(done)} at={done < 0 ? undefined : secs(R.placeOf(track, run.times[done]!))} loading={done >= 0 && !moments.at(done)} failed={moments.failed} onShowInChat={onShowInChat} />
          </div>
        </div>
        <Tabs defaultValue="files" className="flex min-h-0 min-w-0 flex-col border-t border-line-faint md:border-l md:border-t-0">
          <TabsList className="m-2 self-start">
            <TabsTrigger value="files">{t('replay.files', { count: files.length })}</TabsTrigger>
            <TabsTrigger value="marks">{t('replay.marks', { count: shown.length })}</TabsTrigger>
          </TabsList>
          <TabsContent value="files" className="overflow-y-auto px-3 pb-3">
            <Files files={files} />
          </TabsContent>
          <TabsContent value="marks" className="overflow-y-auto px-2 pb-3">
            <Marks marks={shown} passed={passed} onJump={setX} />
          </TabsContent>
        </Tabs>
      </div>
      <div className="shrink-0 border-t border-line-faint px-5 pb-4 pt-3">
        <div className="mb-2 flex min-w-0 items-center gap-1.5">
          <Button size="icon-sm" variant="ghost" onClick={() => jump(-1)} disabled={!R.nextMark(shown, x, -1)} title={t('replay.previousMark')} aria-label={t('replay.previousMark')} data-replay-previous>
            <ChevronLeft />
          </Button>
          <Button size="icon-sm" variant="primary" onClick={play} aria-label={playing ? t('timeline.pause') : t('timeline.play')} autoFocus data-replay-play>
            {playing ? <Pause /> : <Play />}
          </Button>
          <Button size="icon-sm" variant="ghost" onClick={() => jump(1)} disabled={!R.nextMark(shown, x, 1)} title={t('replay.nextMark')} aria-label={t('replay.nextMark')} data-replay-next>
            <ChevronRight />
          </Button>
          <div role="group" aria-label={t('replay.speed')} className="ml-1 flex shrink-0 rounded-lg bg-surface p-0.5">
            {R.speeds.map((s) => (
              <button key={s} type="button" aria-pressed={s === speed} onClick={() => setSpeed(s)} className={cn('h-6 rounded-md px-2 text-caption tabular-nums', s === speed ? 'bg-surface-strong text-title' : 'text-subtle hover:text-primary')} data-replay-speed={s}>
                {s}×
              </button>
            ))}
          </div>
          <span className="ml-2 min-w-0 flex-1 truncate text-caption text-subtle" data-replay-clock>
            {new Date(start + at).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' })}
            {R.skippedBefore(track, x) >= min && <span className="text-faint"> · {t('replay.skipped', { time: spell(R.skippedBefore(track, x), t) })}</span>}
          </span>
          <span className="shrink-0 text-caption tabular-nums text-subtle">
            {secs(x)} / {secs(track.length)}
          </span>
        </div>
        <Scrubber track={track} run={run} marks={shown} x={x} onX={setX} />
        <div className="mt-2 flex flex-wrap items-center gap-1.5">
          {R.markKinds.map((kind) => {
            const count = marks.filter((m) => m.mark.kind === kind).length;
            if (!count) return null;
            const on = !hidden.has(kind);
            return (
              <button
                key={kind}
                type="button"
                aria-pressed={on}
                onClick={() => setHidden((was) => { const next = new Set(was); if (!next.delete(kind)) next.add(kind); return next; })}
                className={cn('flex h-6 items-center gap-1.5 rounded-md border border-line px-2 text-caption', on ? 'text-secondary' : 'text-faint opacity-60')}
                data-replay-filter={kind}
              >
                <span className={cn('size-2 rounded-full', on ? markTone[kind] : 'bg-surface-strong')} />
                {t(`replay.mark.${kind}` as MessageKey, { count })}
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}

const min = 60_000;

// spell is a length of time in its two largest units.
function spell(ms: number, t: ReturnType<typeof useT>): string {
  const m = Math.floor(ms / min);
  const h = Math.floor(m / 60);
  if (h >= 24) return t('replay.days', { days: Math.floor(h / 24), hours: h % 24 });
  return h ? t('replay.hours', { hours: h, minutes: m % 60 }) : t('replay.minutes', { minutes: m });
}

// Picture is the recording at the playhead, following it, or a screenshot.
function Picture({ shot: { shot, offset, when }, playing, rate, at }: { shot: NonNullable<ReturnType<typeof R.shotAt>>; playing: boolean; rate: number; at: string }) {
  const t = useT();
  const video = useRef<HTMLVideoElement>(null);
  const run = playing && when === 'now';
  useEffect(() => {
    const v = video.current;
    if (!v || !shot.video) return;
    v.playbackRate = rate;
    if (run && v.paused) void v.play().catch(() => {});
    if (!run && !v.paused) v.pause();
    // While it plays by itself it is only put right when it has drifted.
    if (v.readyState > 0 && Math.abs(v.currentTime - offset) > (run ? 0.6 * rate : 0.05)) v.currentTime = offset;
  }, [shot, offset, run, rate]);
  return (
    <div className="relative min-h-0 flex-[3] bg-sunken" data-replay-picture={when}>
      {shot.video ? (
        <video key={shot.media.id} ref={video} src={mediaUrl(shot.media)} muted playsInline preload="auto" className="absolute inset-0 size-full object-contain" onLoadedMetadata={(e) => { e.currentTarget.currentTime = offset; }} />
      ) : (
        <img src={mediaUrl(shot.media)} alt={shot.media.name} draggable={false} className="absolute inset-0 size-full object-contain" />
      )}
      <p className="absolute bottom-2 left-2 max-w-[calc(100%-1rem)] truncate rounded-md border border-line bg-overlay px-2 py-0.5 text-caption text-secondary">
        {when === 'now' && <span className="mr-1.5 inline-block size-1.5 rounded-full bg-rose-500 align-middle" />}
        {shot.media.name} · {when === 'later' ? t('replay.takenLater', { time: at }) : at}
      </p>
    </div>
  );
}

function Pane({ head, at, item, onShowInChat, children, className, name }: { head: ReactNode; at?: string; item?: string; onShowInChat: (item: string) => void; children: ReactNode; className?: string; name: string }) {
  const t = useT();
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (box.current) box.current.scrollTop = 0;
  }, [item, at]);
  return (
    <section className={cn('flex min-h-0 min-w-0 flex-col', className)} data-replay-pane={name}>
      <div className="flex h-8 shrink-0 items-center gap-2 px-4 text-caption">
        <span className="min-w-0 truncate font-medium text-muted">{head}</span>
        <span className="ml-auto shrink-0 tabular-nums text-faint">{at}</span>
        {item && (
          <button type="button" onClick={() => onShowInChat(item)} title={t('replay.showInChat')} aria-label={t('replay.showInChat')} className="shrink-0 text-faint hover:text-title" data-replay-show-in-chat>
            <MessageSquareText className="size-3.5" />
          </button>
        )}
      </div>
      <div ref={box} className="min-h-0 flex-1 overflow-y-auto px-4 pb-3">{children}</div>
    </section>
  );
}

function Waiting({ failed }: { failed: boolean }) {
  const t = useT();
  return <p className="text-caption text-faint">{failed ? t('replay.pageFailed') : t('common.loading')}</p>;
}

const Said = memo(function Said({ moment, kind, text, at, loading, failed, onShowInChat }: { moment?: T.ReplayMoment; kind?: string; text?: string; at?: string; loading: boolean; failed: boolean; onShowInChat: (item: string) => void }) {
  const t = useT();
  const words = text ?? moment?.text;
  const head: Record<string, MessageKey> = { task: 'replay.said.task', question: 'replay.said.question', answer: 'replay.said.answer', lifecycle: 'replay.said.lifecycle' };
  return (
    <Pane name="said" head={t((kind && head[kind]) || 'replay.said.message')} at={at} item={moment?.item} onShowInChat={onShowInChat} className="border-r border-line-faint">
      {loading ? <Waiting failed={failed} /> : words ? <Markdown text={words} className="text-ui" /> : <p className="text-caption text-faint">{t('replay.nothingSaid')}</p>}
    </Pane>
  );
});

const Did = memo(function Did({ moment: m, at, loading, failed, onShowInChat }: { moment?: T.ReplayMoment; at?: string; loading: boolean; failed: boolean; onShowInChat: (item: string) => void }) {
  const t = useT();
  const kind = stepKind(m?.kind ?? 'run');
  return (
    <Pane
      name="did"
      at={at}
      item={m?.item}
      onShowInChat={onShowInChat}
      head={
        <>
          <span className={m && kindText[kind]}>{t(`timeline.kind.${kind}`)}</span>
          {m?.subagent && <span> · {t('replay.subagent')}</span>}
          {m?.status === 'failed' && <span className="text-rose-400"> · {t('timeline.failed')}</span>}
          {m?.status === 'passed' && <span className="text-emerald-400"> · {t('timeline.passed')}</span>}
          {m?.status === 'running' && <span className="text-emerald-400"> · {t('timeline.running')}</span>}
          {!!m?.took && m.took >= 1000 && <span className="font-normal text-faint"> · {secs(m.took)}</span>}
        </>
      }
    >
      {loading ? (
        <Waiting failed={failed} />
      ) : !m ? (
        <p className="text-caption text-faint">{t('replay.nothingDone')}</p>
      ) : (
        <div className="space-y-2 font-mono text-caption leading-relaxed text-secondary [overflow-wrap:anywhere]">
          {m.text && <p className="whitespace-pre-wrap">{m.text}</p>}
          {m.lines?.length ? (
            <div>
              {m.lines.map((l, i) => (
                <p key={i} className={cn('whitespace-pre-wrap', l.startsWith('--- ') ? 'mt-1 text-subtle first:mt-0' : l.startsWith('+') ? 'bg-emerald-500/10 text-emerald-300' : l.startsWith('-') && 'bg-rose-500/10 text-rose-300')}>
                  {l.startsWith('--- ') ? l.slice(4) : l || ' '}
                </p>
              ))}
            </div>
          ) : (
            <>
              {m.command && <p className="whitespace-pre-wrap text-title">{m.command}</p>}
              {kind === 'read' && m.paths?.map((p) => <p key={p} className="text-subtle">{p}</p>)}
              {m.output && <p className="whitespace-pre-wrap text-subtle">{m.output}</p>}
            </>
          )}
        </div>
      )}
    </Pane>
  );
});

// Only so many rows: a run that touched thousands of files (a generated
// folder, a rename) still says how many.
const mostFiles = 300;

const Files = memo(function Files({ files }: { files: R.FileSoFar[] }) {
  const t = useT();
  if (!files.length) return <p className="px-1 text-caption text-faint">{t('replay.noFiles')}</p>;
  return (
    <ul className="space-y-0.5" data-replay-files={files.length}>
      {files.slice(0, mostFiles).map((f) => (
        <li key={f.path} className="flex min-w-0 items-baseline gap-2 rounded px-1 py-0.5 font-mono text-caption" title={f.path}>
          <span className="min-w-0 flex-1 truncate text-left text-secondary [direction:rtl]">
            <bdi>{f.path}</bdi>
          </span>
          <span className="shrink-0 tabular-nums">
            <span className="text-emerald-400">+{f.added}</span> <span className="text-rose-400">−{f.removed}</span>
          </span>
        </li>
      ))}
      {files.length > mostFiles && <li className="px-1 text-caption text-faint">{t('replay.moreFiles', { count: files.length - mostFiles })}</li>}
    </ul>
  );
});

const Marks = memo(function Marks({ marks, passed, onJump }: { marks: R.PlacedMark[]; passed: number; onJump: (x: number) => void }) {
  const t = useT();
  const rows = useRef<HTMLOListElement>(null);
  useEffect(() => {
    rows.current?.children[passed]?.scrollIntoView({ block: 'nearest' });
  }, [passed]);
  if (!marks.length) return <p className="px-2 text-caption text-faint">{t('replay.noMarks')}</p>;
  return (
    <ol ref={rows} data-replay-marks={marks.length}>
      {marks.map(({ mark, x }, i) => {
        const kind = mark.kind as R.MarkKind;
        const Icon = markIcon[kind] ?? MessageSquare;
        return (
          <li key={i} className="[content-visibility:auto] [contain-intrinsic-size:auto_28px]">
            <button type="button" onClick={() => onJump(x)} aria-current={i === passed} className={cn('flex w-full min-w-0 items-center gap-2 rounded-md px-2 py-1 text-left text-caption hover:bg-surface', i === passed ? 'bg-surface text-title' : 'text-secondary')}>
              <Icon className={cn('size-3.5 shrink-0', markText[kind])} aria-label={t(`replay.mark.${kind}` as MessageKey, { count: 1 })} />
              <span className={cn('min-w-0 flex-1 truncate', kind === 'failed' && 'font-mono')}>
                {kind === 'pr' && `#${mark.ref} `}
                {mark.title}
              </span>
              <span className="shrink-0 tabular-nums text-faint">{secs(x)}</span>
            </button>
          </li>
        );
      })}
    </ol>
  );
});

const slices = 240;

// Bars is what the run was, however long, in one row: how much happened in
// each slice of the track, in the hue of what most of it was.
const Bars = memo(function Bars({ track, run }: { track: R.Track; run: T.Replay }) {
  const bars = useMemo(() => R.barsOf(track, run, slices), [track, run]);
  const most = Math.max(1, ...bars.map((b) => b?.count ?? 0));
  return (
    <div className="absolute inset-x-0 bottom-0 top-4 flex items-end overflow-hidden rounded-md bg-surface">
      {bars.map((b, i) => (
        <span key={i} className={cn('min-w-0 flex-1 opacity-70', b && kindTone[stepKind(b.kind)])} style={b && { height: `${20 + 80 * Math.sqrt(b.count / most)}%` }} />
      ))}
    </div>
  );
});

const Ticks = memo(function Ticks({ marks, length }: { marks: R.PlacedMark[]; length: number }) {
  return marks.map(({ mark, x }, i) => <span key={i} className={cn('absolute top-0 h-3 w-1.5 -translate-x-1/2 rounded-sm', markTone[mark.kind as R.MarkKind])} style={{ left: `${(x / length) * 100}%` }} />);
});

// Scrubber moves the playhead: drag it anywhere, or press a mark, which it
// snaps to. Hovering names the mark there, or the time.
function Scrubber({ track, run, marks, x, onX }: { track: R.Track; run: T.Replay; marks: R.PlacedMark[]; x: number; onX: (x: number) => void }) {
  const t = useT();
  const ref = useRef<HTMLDivElement>(null);
  const [hover, setHover] = useState<number>();
  const L = track.length || 1;
  const at = (clientX: number) => {
    const r = ref.current!.getBoundingClientRect();
    return Math.min(L, Math.max(0, ((clientX - r.left) / r.width) * L));
  };
  const near = (v: number) => {
    const reach = (5 / (ref.current?.clientWidth || 1000)) * L;
    let found: R.PlacedMark | undefined;
    for (const m of marks) if (Math.abs(m.x - v) <= reach && (!found || Math.abs(m.x - v) < Math.abs(found.x - v))) found = m;
    return found;
  };
  const hovered = hover === undefined ? undefined : near(hover);
  const pct = (v: number) => `${(v / L) * 100}%`;
  return (
    <div
      ref={ref}
      role="slider"
      tabIndex={0}
      aria-label={t('replay.playhead')}
      aria-valuemin={0}
      aria-valuemax={Math.round(L / 1000)}
      aria-valuenow={Math.round(x / 1000)}
      aria-valuetext={secs(x)}
      className="relative h-14 cursor-pointer touch-none select-none rounded-md outline-none focus-visible:ring-2 focus-visible:ring-brand-500/60"
      onPointerDown={(e: PointerEvent<HTMLDivElement>) => {
        e.currentTarget.setPointerCapture(e.pointerId);
        const v = at(e.clientX);
        onX(near(v)?.x ?? v);
      }}
      onPointerMove={(e) => {
        const v = at(e.clientX);
        setHover(v);
        if (e.buttons) onX(v);
      }}
      onPointerLeave={() => setHover(undefined)}
      data-replay-scrubber
    >
      <Bars track={track} run={run} />
      <Shots track={track} run={run} />
      <Ticks marks={marks} length={L} />
      <span className="pointer-events-none absolute inset-y-0 w-0.5 -translate-x-1/2 rounded bg-title" style={{ left: pct(x) }}>
        <span className="absolute -left-1 -top-1 size-2.5 rounded-full bg-title" />
      </span>
      {hover !== undefined && (
        <span className="pointer-events-none absolute bottom-full z-20 mb-1.5 max-w-[320px] -translate-x-1/2 truncate rounded-md border border-line bg-overlay px-2 py-1 text-caption text-secondary shadow-pop" style={{ left: `clamp(120px, ${pct(hover)}, calc(100% - 120px))` }}>
          {secs(hovered?.x ?? hover)}
          {hovered && ` · ${t(`replay.mark.${hovered.mark.kind}` as MessageKey, { count: 1 })}: ${hovered.mark.kind === 'pr' ? `#${hovered.mark.ref} ` : ''}${hovered.mark.title}`}
        </span>
      )}
    </div>
  );
}

// Shots are where there are pictures: a line along each recording, a dot for
// a screenshot.
const Shots = memo(function Shots({ track, run }: { track: R.Track; run: T.Replay }) {
  return R.shotsOf(run).map((s) => {
    const from = (R.placeOf(track, s.from) / (track.length || 1)) * 100;
    const to = (R.placeOf(track, s.to) / (track.length || 1)) * 100;
    return <span key={s.media.id} className={cn('absolute bottom-0 h-1 rounded-full', s.video ? 'min-w-1 bg-rose-400' : 'w-1 -translate-x-1/2 bg-title')} style={{ left: `${from}%`, width: s.video ? `${to - from}%` : undefined }} />;
  });
});
