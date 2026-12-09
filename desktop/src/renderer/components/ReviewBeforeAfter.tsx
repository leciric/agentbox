import { useImperativeHandle, useRef, useState, type KeyboardEvent, type Ref } from 'react';
import type * as T from '../../shared/api';
import type { Pair } from '../../shared/pairs';
import { useT } from '../lib/i18n';
import { mediaUrl } from '../lib/media';
import { alignSteps, chaptersOfSteps, rowOf, shownStep } from '../lib/recordingSteps';
import { chapterAt, type Chapter } from '../lib/review';
import { cn } from '../lib/utils';
import { box, clickZoomed, resolve, type Size } from '../lib/zoom';
import { barHeightOf, Clip, Placeholder, placeholderShape, usePicSize, useRecordingSteps, useSize, Viewport, type ClipHandle, type Rect, type Zooming } from './ReviewZoom';
import { Kbd } from './ui/card';

// A before/after pair in the review (the claim deck's "after, with a
// Before / After switch"): the after, whole and fitted, plain: no boxes on
// what changed, no zoom of its own, no second picture beside it. The switch
// under it, or B, puts the before in exactly the same place at the same
// size: a tap switches, a hold peeks (ReviewProof's flip). Changes jump out
// when a picture flips in place, as a blink comparator's plates did; side by
// side, the eye compares from memory. The label in the corner says which is
// on show, amber for the before. A click zooms in, toward the part the claim
// points at (its --focus) when it names one, else where it landed; a second
// fits it again. On round two, where round one had a picture, the switch
// has a third place: Round 1 (earlier).

export type PairSide = 'before' | 'earlier' | 'after';

// switchHeight is what the switch under the picture takes down.
export const switchHeight = 52;

const sideLabel = { before: 'review.compare.before', earlier: 'review.deck.round1', after: 'review.compare.after' } as const;

// SideSwitch is the switch of a pair, at the top of its viewer: a labelled
// segmented control, Before, Round 1 where there is one, After (Now on round
// two), the one on show pressed, and B beside it. It is a radio group: Tab
// lands on the one on show, and the arrows move between sides.
export function SideSwitch({ side, onSide, earlier, dark, hint = true }: { side: PairSide; onSide: (s: PairSide) => void; earlier?: boolean; dark?: boolean; hint?: boolean }) {
  const t = useT();
  const sides: PairSide[] = earlier ? ['before', 'earlier', 'after'] : ['before', 'after'];
  const group = useRef<HTMLDivElement>(null);
  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const step = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0;
    if (!step || e.altKey || e.ctrlKey || e.metaKey) return;
    e.preventDefault();
    const next = sides[(sides.indexOf(side) + step + sides.length) % sides.length];
    onSide(next);
    group.current?.querySelector<HTMLElement>(`[data-review-side="${next}"]`)?.focus();
  };
  return (
    <div className="flex items-center justify-center gap-3" data-review-switch={side}>
      <span className={cn('text-ui font-medium max-sm:hidden', dark ? 'text-white/70' : 'text-subtle')} aria-hidden>
        {t('review.compare.label')}
      </span>
      <div ref={group} role="radiogroup" aria-label={t('review.deck.switch')} onKeyDown={onKey} className={cn('inline-flex rounded-xl border-2 p-1', dark ? 'border-white/25 bg-black/50' : 'border-line-strong bg-surface')}>
        {sides.map((s) => (
          <button
            key={s}
            type="button"
            role="radio"
            aria-checked={side === s}
            tabIndex={side === s ? 0 : -1}
            onClick={() => onSide(s)}
            className={cn(
              'h-8 min-w-20 rounded-lg px-4 text-body font-semibold transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand-400',
              side === s ? (dark ? 'bg-white text-black' : 'bg-inverted text-on-inverted') : dark ? 'text-white/70 hover:text-white' : 'text-subtle hover:text-primary',
            )}
            data-review-side={s}
          >
            {s === 'after' && earlier ? t('review.deck.now') : t(sideLabel[s])}
          </button>
        ))}
      </div>
      {hint && (
        <span className="max-md:hidden" aria-hidden title={t('review.deck.switchKey')}>
          <Kbd>B</Kbd>
        </span>
      )}
    </div>
  );
}

// SideLabel is the corner's name for what's on show.
function SideLabel({ rect, side, earlier }: { rect: Rect; side: PairSide; earlier?: boolean }) {
  const t = useT();
  return (
    <span
      className={cn('pointer-events-none absolute rounded-md px-1.5 py-0.5 text-caption font-medium', side === 'after' ? 'bg-black/75 text-white' : 'bg-amber-400 text-black')}
      style={{ left: Math.max(8, rect.x + 8), top: Math.max(8, rect.y + 8) }}
      data-review-side-label={side}
    >
      {side === 'after' && earlier ? t('review.deck.now') : t(sideLabel[side])}
    </span>
  );
}

// BeforeAfter is a pair of screenshots. Given a height, the picture is a box
// hugging the after at the largest size that fits (lib/zoom.ts box), the
// switch under it; without, it fills its parent.
export function BeforeAfter({ pair, earlier, height, zooming, side, onSide, focus, dark = false }: { pair: Pair; earlier?: T.MediaItem; height?: number; zooming: Zooming; side: PairSide; onSide: (s: PairSide) => void; focus?: T.CaseRect; dark?: boolean }) {
  const after = usePicSize(pair.after);
  const space = useRef<HTMLDivElement>(null);
  const measured = useSize(space);
  const [port, setPort] = useState<Size>({ w: 0, h: 0 });
  const room: Size = { w: measured.w, h: (height ?? measured.h) - switchHeight };
  const pic = after ?? placeholderShape;
  const size = height === undefined ? undefined : box(room, pic);
  const shown = side === 'before' ? pair.before : side === 'earlier' && earlier ? earlier : pair.after;
  const items = [pair.after, pair.before, ...(earlier ? [earlier] : [])];
  // A click zooms in toward the claim's part, or where it landed; a second
  // fits it again.
  const tap = (x: number, y: number) => after && zooming.onView(clickZoomed(zooming.view, port, after, x, y, focus));
  return (
    <div className={cn('grid w-full min-w-0 justify-items-center gap-2', height === undefined && 'h-full min-h-0 grid-rows-[auto_minmax(0,1fr)]')} data-review-pair={side}>
      <SideSwitch side={side} onSide={onSide} earlier={!!earlier} dark={dark} />
      <div ref={space} className={cn('flex w-full min-w-0 items-center justify-center', height === undefined && 'min-h-0')} style={{ height: size?.h }}>
        {measured.w > 0 &&
          (!after ? (
            <Placeholder size={size} dark={dark} />
          ) : (
            <Viewport
              pic={after}
              view={zooming.view}
              onView={zooming.onView}
              onPort={(p) => {
                setPort((was) => (was.w === p.w && was.h === p.h ? was : p));
                zooming.onPort(p, after);
              }}
              onTap={tap}
              className={cn('shrink-0 rounded-xl border bg-black', dark ? 'border-white/10' : 'border-line-strong', !size && 'size-full min-h-0')}
              style={size && { width: size.w, height: size.h }}
              over={(r) => <SideLabel rect={r} side={side} earlier={!!earlier} />}
              data-review-stage="pair"
              data-review-zoomed={zooming.view === 'fit' ? undefined : String(Math.round(resolve(zooming.view, port, after).scale * 100))}
            >
              {/* Every side is on the page, the ones not on show hidden, so a
                  flip is instant: no picture loads as B goes down. */}
              {items.map((m) => (
                <img key={m.id} src={mediaUrl(m)} alt={m.name} draggable={false} className={cn('absolute inset-0 size-full object-contain', m.id !== shown.id && 'invisible')} data-review-picture={m.id === shown.id ? m.id : undefined} />
              ))}
            </Viewport>
          ))}
      </div>
    </div>
  );
}

export interface RecordingPairHandle {
  toggle: () => void;
}

// RecordingPair is a pair of recordings: one player, the after first,
// starting at the claim's step; the switch, or B, plays the before from the
// same step (the steps lined up by their titles, lib/recordingSteps.ts
// alignSteps), and back. The scrubber is cut at the steps of the one
// playing, the step's name over the picture.
export function RecordingPair({ ref, pair, height, zooming, side, onSide, start, dark = false }: { ref?: Ref<RecordingPairHandle>; pair: Pair; height?: number; zooming: Zooming; side: 'before' | 'after'; onSide: (s: PairSide) => void; start?: { media: string; at: number }; dark?: boolean }) {
  const t = useT();
  const steps = { before: useRecordingSteps(pair.before), after: useRecordingSteps(pair.after) };
  const chapters: Record<'before' | 'after', Chapter[]> = {
    before: chaptersOfSteps({ media: pair.before, chapters: [] }, steps.before),
    after: chaptersOfSteps({ media: pair.after, chapters: [] }, steps.after),
  };
  const rows = alignSteps(chapters.before, chapters.after);
  const item = pair[side];
  const pic = usePicSize(item);
  const clip = useRef<ClipHandle>(null);
  // Where the one playing is, and the step it's in, so a switch starts the
  // other at the same step.
  const [time, setTime] = useState(() => (start && (start.media === item.id || !start.media) ? start.at : 0));
  const [startAt, setStartAt] = useState(time);
  const chapter = chapterAt(chapters[side], time);
  const [shownSide, setShownSide] = useState(side);
  if (shownSide !== side) {
    // The other side starts at the start of its step on the same row.
    const from = shownSide;
    const row = rows.length && chapter >= 0 ? rowOf(rows, from, chapter) : 0;
    const s = rows.length ? shownStep(rows, row, side) : undefined;
    const at = s === undefined ? 0 : (chapters[side][s]?.at ?? 0);
    setShownSide(side);
    setStartAt(at);
    setTime(at);
  }
  useImperativeHandle(ref, () => ({ toggle: () => clip.current?.toggle() }));
  const space = useRef<HTMLDivElement>(null);
  const measured = useSize(space);
  const bar = barHeightOf(chapters[side]);
  const room: Size = { w: measured.w, h: (height ?? measured.h) - switchHeight - bar };
  const size = height === undefined ? undefined : box(room, pic ?? placeholderShape);
  const current = chapters[side][chapter];
  return (
    <div ref={space} className={cn('grid w-full min-w-0 justify-items-center gap-2', height === undefined && 'h-full min-h-0 grid-rows-[auto_minmax(0,1fr)]')} data-review-recording-pair={side}>
      <SideSwitch side={side} onSide={onSide} dark={dark} />
      {measured.w > 0 &&
        (!pic ? (
          <Placeholder size={size && { w: size.w, h: size.h + bar }} dark={dark} />
        ) : (
          <Clip
            key={item.id}
            ref={clip}
            item={item}
            pic={pic}
            size={size}
            view={zooming.view}
            onView={zooming.onView}
            onPort={(port) => zooming.onPort(port, pic)}
            dark={dark}
            marks={chapters[side]}
            idle={steps[side]?.idle}
            chapter={chapter}
            startAt={startAt}
            autoPlay
            onTime={setTime}
            over={(r) => (
              <>
                <SideLabel rect={r} side={side} />
                {current?.title && (
                  <span className="pointer-events-none absolute bottom-3 left-3 max-w-[80%] truncate rounded-md bg-black/70 px-2 py-1 text-caption text-white">
                    <span className="tabular-nums text-white/60">{t('review.position', { n: chapter + 1, count: chapters[side].length })}</span> {current.title}
                  </span>
                )}
              </>
            )}
          />
        ))}
    </div>
  );
}
