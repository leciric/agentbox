import { useQuery } from '@tanstack/react-query';
import { ArrowLeftRight, Pause, Play } from 'lucide-react';
import { useEffect, useImperativeHandle, useRef, useState, type Ref } from 'react';
import type * as T from '../../shared/api';
import type { Pair } from '../../shared/pairs';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { nextSpeed, setPlaybackSpeed, speedLabel, usePlaybackSpeed } from '../lib/playback';
import { alignSteps, chaptersOfSteps, rowOf, shownStep, skippable, stillAt, type StepRow } from '../lib/recordingSteps';
import { chapterAt, step, type Chapter } from '../lib/review';
import { cn } from '../lib/utils';
import { arrangePair, box, type Size } from '../lib/zoom';
import { Kbd } from './ui/card';
import { placeholderShape, usePicSize, type Zooming } from './ReviewCompare';
import { Clip, IdleHatch, Label, Placeholder, useSize, type ClipHandle } from './ReviewZoom';

// A recording's steps and idle stretches, as the daemon cut it (GET
// /v1/media/{id}/steps, worked out once and kept): undefined until they
// come, and for good from a daemon that doesn't cut recordings, whose
// chapters are then the agent's notes as before.
export function useRecordingSteps(item: T.MediaItem | undefined): T.MediaSteps | undefined {
  const q = useQuery({
    queryKey: ['mediaSteps', item?.id],
    queryFn: () => api.mediaSteps(item!.id),
    enabled: item?.kind === 'recording',
    staleTime: Infinity,
    retry: false,
  });
  return q.data;
}

// StepsHandle is what the review's keys do to a pair of recordings.
export interface StepsHandle {
  // hold is Space going down: the side playing plays or pauses.
  hold: (down: boolean) => void;
  // step moves both to the previous or next step ([ ]).
  step: (by: number) => void;
  // swap plays the other recording from the same step (B).
  swap: () => void;
}

type Side = 'before' | 'after';
const other = (s: Side): Side => (s === 'before' ? 'after' : 'before');
const gap = 8;
// The shared bar under the pair: its controls and the steps' titles over it.
const stepsBar = 57;

// ReviewSteps compares a pair of recordings step by step (L2 of the Case
// Review). Two walkthroughs rarely show the same screen at the same moment,
// but they do the same steps: the steps are lined up by their titles
// (lib/recordingSteps.ts alignSteps), and on each, the before's frame and
// the after's are side by side. One plays at a time, the after first; the
// other shows the end of the same step, still, and follows as the one
// playing moves into the next. B plays the other from the same step; [ ]
// move both a step. One bar under both lists the steps, a click on one
// going there. start, a claim's moment in one of the two, opens on its step
// with that one playing.
export function ReviewSteps({ ref, pair, dark, height, zooming, start }: { ref?: Ref<StepsHandle>; pair: Pair; dark: boolean; height?: number; zooming: Zooming; start?: { media: string; at: number } }) {
  const t = useT();
  const speed = usePlaybackSpeed();
  const steps = {
    before: useRecordingSteps(pair.before),
    after: useRecordingSteps(pair.after),
  };
  const chapters: Record<Side, Chapter[]> = {
    before: chaptersOfSteps({ media: pair.before, chapters: [] }, steps.before),
    after: chaptersOfSteps({ media: pair.after, chapters: [] }, steps.after),
  };
  const aligned = alignSteps(chapters.before, chapters.after);
  const rows: StepRow[] = aligned.length ? aligned : [{}];
  const startSide: Side = start?.media === pair.before.id ? 'before' : 'after';
  const [active, setActiveState] = useState<Side>(startSide);
  // The side playing, as the players' events need it before a render.
  const activeNow = useRef<Side>(startSide);
  const setActive = (s: Side) => {
    activeNow.current = s;
    setActiveState(s);
  };
  const [row, setRow] = useState(0);
  const [playing, setPlaying] = useState(false);
  // Where a claim starts is placed once its steps have come.
  const placed = useRef(false);
  const clips = useRef<Record<Side, ClipHandle | null>>({
    before: null,
    after: null,
  });
  const lengths = {
    before: steps.before?.duration ?? pair.before.meta.duration ?? 0,
    after: steps.after?.duration ?? pair.after.meta.duration ?? 0,
  };

  // stepOf is the step a side shows on row r, and where in it.
  const startOf = (side: Side, r: number) => {
    const s = shownStep(rows, r, side);
    return s === undefined ? 0 : (chapters[side][s]?.at ?? 0);
  };
  const stillOf = (side: Side, r: number) => {
    const s = shownStep(rows, r, side);
    return s === undefined ? 0 : stillAt(chapters[side], s, lengths[side]);
  };
  // go puts both on row r: the side playing at the start of its step,
  // playing or not, the other at its end, still.
  const go = (r: number, side: Side = active, play = playing) => {
    setRow(r);
    clips.current[side]?.seek(startOf(side, r), play);
    clips.current[other(side)]?.seek(stillOf(other(side), r), false);
  };
  const swap = () => {
    const from = activeNow.current;
    clips.current[from]?.pause();
    setActive(other(from));
    go(row, other(from), true);
  };
  useImperativeHandle(ref, () => ({
    hold: (down) => down && clips.current[active]?.toggle(),
    step: (by) => go(step(row, rows.length, by)),
    swap,
  }));
  // As the side playing moves into its next step, the comparison follows.
  const onTime = (side: Side, seconds: number) => {
    if (side !== active || !chapters[side].length) return;
    const s = chapterAt(chapters[side], seconds);
    if (rows[row]?.[side] === s || shownStep(rows, row, side) === s) return;
    const r = rowOf(rows, side, s);
    if (r === row) return;
    setRow(r);
    clips.current[other(side)]?.seek(stillOf(other(side), r), false);
  };

  const space = useRef<HTMLDivElement>(null);
  const measured = useSize(space);
  const sizes = {
    after: usePicSize(pair.after),
    before: usePicSize(pair.before),
  };
  const known = sizes.after && sizes.before ? { after: sizes.after, before: sizes.before } : undefined;
  const pic = known?.after ?? { w: 16, h: 10 };
  const room: Size = { w: measured.w, h: (height ?? measured.h) - stepsBar };
  const halves = arrangePair(room, known?.before ?? pic, pic, gap);
  const rowsLayout = halves.arrangement === 'rows';
  const half = (s: Side): Size => (height === undefined ? (rowsLayout ? { w: room.w, h: (room.h - gap) / 2 } : { w: (room.w - gap) / 2, h: room.h }) : halves[s]);
  const placeholder = box(room, placeholderShape);
  const title = (r: StepRow) => chapters.after[r.after ?? -1]?.title ?? chapters.before[r.before ?? -1]?.title ?? '';
  const titled = rows.some((r) => title(r));
  const current = rows[row] ?? {};
  // Ready once its steps have come and its players are on the page.
  const ready = !!steps[startSide] && !!known && measured.w > 0;
  useEffect(() => {
    if (placed.current || !start || !ready || !clips.current[startSide]) return;
    placed.current = true;
    go(rowOf(rows, startSide, chapterAt(chapters[startSide], start.at)), startSide, true);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the claim's side is ready
  }, [ready]);
  return (
    <div className={cn('flex w-full min-w-0 flex-col items-center', height === undefined && 'h-full min-h-0')} data-review-steps-compare={rows.length}>
      <div
        ref={space}
        className={cn('flex w-full min-w-0 items-center justify-center', height === undefined && 'min-h-0 flex-1', rowsLayout && 'flex-col')}
        style={{
          gap,
          height: height === undefined ? undefined : !known ? placeholder.h : rowsLayout ? half('before').h + half('after').h + gap : Math.max(half('before').h, half('after').h),
        }}
      >
        {measured.w > 0 && !known && <Placeholder size={height === undefined ? undefined : placeholder} dark={dark} />}
        {measured.w > 0 &&
          known &&
          (['before', 'after'] as const).map((s) => {
            const mine = current[s];
            return (
              <div key={s} className={cn('rounded-xl ring-2 ring-offset-0 transition-shadow', s === active ? 'ring-brand-400' : 'ring-transparent opacity-90')} data-review-steps-side={s} data-review-steps-active={s === active || undefined}>
                <Clip
                  ref={(c) => {
                    clips.current[s] = c;
                  }}
                  item={pair[s]}
                  pic={known[s]}
                  size={{ w: Math.floor(half(s).w), h: Math.floor(half(s).h) }}
                  view={zooming.view}
                  onView={zooming.onView}
                  onPort={s === 'after' ? (port) => zooming.onPort(port, pic) : undefined}
                  dark={dark}
                  idle={steps[s]?.idle}
                  startAt={s === active ? startOf(s, row) : stillOf(s, row)}
                  autoPlay={s === active && !start}
                  bare
                  onTime={(sec) => onTime(s, sec)}
                  onPlaying={(on) => {
                    // A click on the one that wasn't playing plays it: it is
                    // the one playing now, and the other stops.
                    if (on && s !== activeNow.current) {
                      clips.current[activeNow.current]?.pause();
                      setActive(s);
                    }
                    if (s === activeNow.current) setPlaying(on);
                  }}
                  over={(r) => (
                    <Label rect={r}>
                      {pair.sides?.[s] ?? t(s === 'before' ? 'review.compare.before' : 'review.compare.after')}
                      {mine === undefined && chapters[s].length > 0 ? <span className="text-white/60"> · {t('review.steps.noSuchStep')}</span> : null}
                    </Label>
                  )}
                />
              </div>
            );
          })}
      </div>
      <div className="flex w-full max-w-full shrink-0 items-end gap-3 px-1 pt-2" style={{ height: stepsBar }} data-review-steps-bar>
        <button
          type="button"
          onClick={() => clips.current[active]?.toggle()}
          aria-label={t(playing ? 'review.pause' : 'review.play')}
          title={`${t(playing ? 'review.pause' : 'review.play')} (Space)`}
          className="flex h-5 items-center text-secondary hover:text-primary"
        >
          {playing ? <Pause className="size-4 fill-current" /> : <Play className="size-4 fill-current" />}
        </button>
        <div className="flex min-w-0 flex-1 items-end gap-1">
          {rows.map((r, i) => {
            const on = i === row;
            const s = shownStep(rows, i, active);
            const from = s === undefined ? 0 : (chapters[active][s]?.at ?? 0);
            const to = s === undefined ? lengths[active] : (chapters[active][s + 1]?.at ?? lengths[active]);
            return (
              <button
                key={i}
                type="button"
                title={title(r)}
                aria-label={title(r) || t('review.play')}
                aria-current={on || undefined}
                onClick={() => go(i, active, true)}
                className="group flex min-w-1 flex-1 flex-col items-stretch gap-1"
                data-review-steps-row={i + 1}
              >
                {titled && (
                  <span className={cn('block truncate text-left text-micro leading-4', on ? 'text-primary' : 'text-subtle group-hover:text-secondary')}>
                    {r.before === undefined || r.after === undefined ? <span className="text-faint">{t(r.after === undefined ? 'review.steps.beforeOnly' : 'review.steps.afterOnly')} · </span> : null}
                    {title(r)}
                  </span>
                )}
                <span className="flex h-5 items-center">
                  <span className={cn('relative block h-1 w-full overflow-hidden rounded-full transition-[height] group-hover:h-1.5', on ? 'h-1.5 bg-brand-400' : 'bg-line-strong')}>
                    <IdleHatch idle={skippable(steps[active]?.idle)} from={from} to={to} />
                  </span>
                </span>
              </button>
            );
          })}
        </div>
        <button type="button" onClick={swap} className="flex h-5 shrink-0 items-center gap-1.5 rounded px-1.5 text-caption text-secondary hover:bg-surface-faint hover:text-primary" title={t('review.steps.swapTitle')} data-review-steps-swap={active}>
          <ArrowLeftRight className="size-3.5" />
          {t(active === 'after' ? 'review.steps.playingAfter' : 'review.steps.playingBefore')}
          <Kbd>B</Kbd>
        </button>
        <button
          type="button"
          onClick={() => setPlaybackSpeed(nextSpeed(speed))}
          className={cn('flex h-5 w-9 shrink-0 items-center justify-center rounded text-caption font-medium tabular-nums hover:bg-surface-faint', speed === 1 ? 'text-subtle' : 'text-primary')}
          aria-label={t('review.speed', { speed: speedLabel(speed) })}
          title={t('review.speedTitle')}
          data-review-speed={speed}
        >
          {speedLabel(speed)}
        </button>
      </div>
    </div>
  );
}
