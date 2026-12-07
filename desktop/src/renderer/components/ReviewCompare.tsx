import { Columns2, Highlighter, ScanSearch, SplitSquareHorizontal } from 'lucide-react';
import { useEffect, useImperativeHandle, useRef, useState, type Ref } from 'react';
import type * as T from '../../shared/api';
import type { Pair, Side } from '../../shared/pairs';
import { compareModes, nextMode, pixelDiff, setComparePrefs, startMode, useComparePrefs, type CompareMode } from '../lib/compare';
import { useT } from '../lib/i18n';
import { mediaUrl } from '../lib/media';
import { frameOn, union, type Box } from '../lib/regions';
import { cn, errorMessage } from '../lib/utils';
import { arrangePair, box, sizeOf, type Size, type View } from '../lib/zoom';
import { barHeight, Clip, Label, Placeholder, useSize, Viewport, type ClipHandle, type Rect } from './ReviewZoom';
import { Kbd } from './ui/card';

// The review's stage for a before/after pair of screenshots
// (shared/pairs.ts). It opens on Change (S2 of the Case Review): the after at
// the stage's full size, each region that changed outlined, the view framed
// on them (lib/regions.ts), and the before in exactly the same place while
// Space is held (or after a click, until the next), which is the quickest
// way for the eye to compare. Side by side, zoomed and panned together, is
// where a pair whose halves differ in size opens, as they can't share a
// place; the slider lays one over the other with a divider to drag.
// Highlight marks the pixels that changed, for two of the same size, and is
// on until turned off. Q cycles the modes and H highlights (ReviewProof's
// handle, the keys being the review's). A pair of recordings isn't
// compared: two walkthroughs rarely show the same screen at the same
// moment, so ReviewVideos plays each with its own controls.

export interface CompareHandle {
  cycle: () => void;
  highlight: () => void;
  // hold is the review's Space going down and up: Change shows the before
  // while it's held; a pair of recordings plays or pauses the one last used
  // as it goes down.
  hold: (down: boolean) => void;
}

// A pair's own state, kept by the proof so it survives a resize: the mode
// picked for it (none: startMode's), which half Change shows, where the
// slider's divider is, and whether it was framed on its change already.
export interface PairState {
  mode?: CompareMode;
  side: Side;
  split: number;
  framed?: boolean;
}

export const pairStart: PairState = { side: 'after', split: 0.5 };

// The zoom a pair is shown at, shared by its halves (lib/zoom.ts), and kept
// by the proof (ReviewProof) for the keys and the bar's Fit.
export interface Zooming {
  view: View;
  onView: (v: View) => void;
  onPort: (port: Size, pic: Size) => void;
}

const modeIcon: Record<CompareMode, typeof Columns2> = { change: ScanSearch, side: Columns2, slider: SplitSquareHorizontal };
const modeLabel = { change: 'review.compare.change', side: 'review.compare.side', slider: 'review.compare.slider' } as const;
const gap = 8;
// placeholderShape is the box a piece of proof whose size isn't known yet
// waits in: a window's 16:10, as large as fits.
export const placeholderShape: Size = { w: 1600, h: 1000 };
// The highlight's colour (lib/compare.ts pixelDiff), which the outlines of
// what changed share, so the two read as one mark.
const changeColour = 'rgb(255 0 170)';

// ReviewCompare is a pair of screenshots. Given a height, each half is a box
// hugging its picture (lib/zoom.ts box), side by side or one over the other,
// whichever shows them larger; without, the halves take all of its room.
export function ReviewCompare({
  ref,
  pair,
  dark,
  height,
  zooming,
  state,
  onState,
}: {
  ref?: Ref<CompareHandle>;
  pair: Pair;
  dark: boolean;
  // height is the most the pair takes down; without it, it fills its parent.
  height?: number;
  zooming: Zooming;
  state: PairState;
  onState: (s: PairState) => void;
}) {
  const t = useT();
  const { highlight } = useComparePrefs();
  const sizes = { after: usePicSize(pair.after), before: usePicSize(pair.before) };
  // Until both sizes are known (one recorded without, still loading) the
  // pair is a placeholder: drawn at a guess it would be stretched.
  const known = sizes.after && sizes.before ? { after: sizes.after, before: sizes.before } : undefined;
  const mode = state.mode ?? startMode(known?.before, known?.after);
  // Change needs the difference for its outlines whether or not the pixels
  // are painted.
  const difference = useDifference(pair, highlight || mode === 'change');
  const latest = useRef(state);
  latest.current = state;
  const show = (side: Side) => latest.current.side !== side && onState({ ...latest.current, side });
  useImperativeHandle(ref, () => ({
    cycle: () => onState({ ...state, mode: nextMode(mode), side: 'after' }),
    highlight: () => setComparePrefs({ highlight: !highlight }),
    hold: (down) => mode === 'change' && show(down ? 'before' : 'after'),
  }));

  const space = useRef<HTMLDivElement>(null);
  const measured = useSize(space);
  const room: Size = { w: measured.w, h: height ?? measured.h };
  // The after's port, which the before's half keeps the shared view in the
  // terms of (Viewport shared), the two not always being the same size.
  const [afterPort, setAfterPort] = useState<Size>({ w: 0, h: 0 });
  const pic = known?.after ?? { w: 16, h: 10 };
  const ready = difference.status === 'ready' ? difference : undefined;
  const overlay = highlight && ready ? ready.url : undefined;
  const regions = ready?.regions ?? [];
  // Change opens framed on what changed, once: a zoom of the reviewer's own,
  // or 0, isn't undone.
  useEffect(() => {
    if (mode !== 'change' || state.framed || !ready || !known || afterPort.w <= 0) return;
    const all = union(ready.regions);
    onState({ ...state, framed: true });
    if (all && zooming.view === 'fit') zooming.onView(frameOn(afterPort, known.after, all));
    // Framing waits for the difference and the stage; it runs once a pair.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mode, ready, afterPort.w, afterPort.h, !!known]);
  const label = (s: Side) => t(s === 'before' ? 'review.compare.before' : 'review.compare.after');
  const hint = t(mode === 'side' ? 'review.compare.sideHint' : 'review.compare.sliderHint', { mod: modKey() });
  // Side by side, each half is boxed to its own picture (a 4:3 before
  // beside a 16:9 after); Change and the slider lay both in the after's box.
  const { arrangement, ...halves } = arrangePair(room, known?.before ?? pic, pic, gap);
  const single = height === undefined ? room : box(room, known ? pic : placeholderShape);
  const halfRoom = arrangement === 'columns' ? { w: (room.w - gap) / 2, h: room.h } : { w: room.w, h: (room.h - gap) / 2 };
  const halfBox = (s: Side) => (height === undefined ? halfRoom : halves[s]);
  const tallest = Math.max(halfBox('before').h, halfBox('after').h);
  const onPort = (port: Size) => {
    setAfterPort((p) => (p.w === port.w && p.h === port.h ? p : port));
    zooming.onPort(port, pic);
  };
  const frame = cn('rounded-lg border bg-black', dark ? 'border-white/10' : 'border-line-strong');
  const pressed = (on: boolean) =>
    cn(
      'relative inline-flex h-7 items-center gap-1.5 font-medium transition-colors after:absolute after:inset-x-0 after:bottom-0 after:h-px',
      on ? (dark ? 'text-white after:bg-brand-400' : 'text-title after:bg-brand-400') : dark ? 'text-white/50 hover:text-white' : 'text-subtle hover:text-primary',
    );

  return (
    <div className={cn('grid w-full min-w-0 gap-2', height === undefined && 'h-full min-h-0 grid-rows-[auto_minmax(0,1fr)]')} data-review-compare={mode} data-review-compare-side={mode === 'change' ? state.side : undefined} data-review-compare-arrangement={mode === 'side' ? arrangement : undefined}>
      <div className={cn('flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 text-caption', dark ? 'text-white/80' : 'text-secondary')}>
        {/* The mode in use is underlined, as the review marks what's picked. */}
        <div role="radiogroup" aria-label={t('review.compare.modes')} className="flex items-center gap-4">
          {compareModes.map((m) => {
            const Icon = modeIcon[m];
            return (
              <button key={m} type="button" role="radio" aria-checked={mode === m} onClick={() => onState({ ...state, mode: m, side: 'after' })} title={t('review.compare.modeTitle', { mode: t(modeLabel[m]) })} className={pressed(mode === m)} data-review-compare-mode={m}>
                <Icon className="size-3.5" />
                {t(modeLabel[m])}
              </button>
            );
          })}
        </div>
        <span className={cn('flex items-center gap-1 max-md:hidden', dark ? 'text-white/50' : 'text-subtle')} aria-hidden title={t('review.key.compareMode')}>
          <Kbd>Q</Kbd>
          {t('review.compare.cycle')}
        </span>
        <button type="button" aria-pressed={highlight} onClick={() => setComparePrefs({ highlight: !highlight })} title={t('review.compare.highlightTitle')} className={pressed(highlight)} data-review-highlight>
          {/* On, its icon is the colour the changed pixels are painted in
              (lib/compare.ts pixelDiff): the key to them. */}
          <Highlighter className={cn('size-3.5', highlight && 'text-[rgb(255_0_170)]')} />
          {t('review.compare.highlight')}
          <span className="max-md:hidden" aria-hidden>
            <Kbd>H</Kbd>
          </span>
        </button>
        {(highlight || mode === 'change') && (
          <span className={cn('min-w-0 truncate', dark ? 'text-white/50' : 'text-subtle')} data-review-highlight-note={difference.status}>
            {differenceNote(t, difference)}
          </span>
        )}
        <span className={cn('ml-auto min-w-0 truncate', mode === 'change' ? (dark ? 'text-white/80' : 'text-secondary') : 'text-subtle', mode !== 'change' && '@max-5xl:hidden')} data-review-compare-hint>
          {mode === 'change' ? (
            <span className="inline-flex items-center gap-1">
              {t('review.compare.holdBefore.pre')}
              <Kbd>Space</Kbd>
              {t('review.compare.holdBefore.post')}
            </span>
          ) : (
            hint
          )}
        </span>
      </div>

      <div ref={space} className={cn('flex min-w-0 items-center justify-center', height === undefined && 'min-h-0', mode === 'side' && arrangement === 'rows' && 'flex-col')} style={{ gap, height: height === undefined ? undefined : !known ? single.h : mode === 'side' ? (arrangement === 'columns' ? tallest : halfBox('before').h + halfBox('after').h + gap) : single.h }}>
        {room.w > 0 &&
          (!known ? (
            <Placeholder size={height === undefined ? undefined : single} dark={dark} />
          ) : mode === 'side' ? (
            (['before', 'after'] as const).map((s) => (
              <Viewport
                key={s}
                pic={known[s]}
                view={zooming.view}
                onView={zooming.onView}
                shared={s === 'before' ? { pic, port: afterPort } : undefined}
                onPort={s === 'after' ? onPort : undefined}
                className={cn(frame, 'shrink-0')}
                style={{ width: halfBox(s).w, height: halfBox(s).h }}
                over={(r) => <Label rect={r}>{label(s)}</Label>}
                data-review-frame={s}
                data-review-frame-size={`${known[s].w}x${known[s].h}`}
              >
                <Picture item={pair[s]} overlay={overlay} />
              </Viewport>
            ))
          ) : mode === 'slider' ? (
            <Viewport
              pic={pic}
              view={zooming.view}
              onView={zooming.onView}
              onPort={onPort}
              onDrag={(x) => onState({ ...state, split: x })}
              className={cn(frame, 'shrink-0')}
              style={{ width: single.w, height: single.h }}
              over={(r) => (
                <>
                  <Divider x={r.x + r.w * state.split} />
                  <Label rect={r}>{label('before')}</Label>
                  <span className="pointer-events-none absolute" style={{ right: 8, top: Math.max(8, r.y + 8) }}>
                    <span className="rounded-md bg-black/75 px-1.5 py-0.5 text-caption font-medium text-white">{label('after')}</span>
                  </span>
                </>
              )}
              data-review-frame="slider"
            >
              <Picture item={pair.before} overlay={overlay} />
              <div className="absolute inset-0" style={{ clipPath: `inset(0 0 0 ${state.split * 100}%)` }}>
                <Picture item={pair.after} overlay={overlay} />
              </div>
            </Viewport>
          ) : (
            <Viewport
              pic={pic}
              view={zooming.view}
              onView={zooming.onView}
              onPort={onPort}
              onTap={() => show(state.side === 'after' ? 'before' : 'after')}
              className={cn(frame, 'shrink-0 cursor-pointer')}
              style={{ width: single.w, height: single.h }}
              over={(r) => (
                <>
                  {state.side === 'after' && <Outlines rect={r} pic={pic} regions={regions} />}
                  <Label rect={r}>{state.side === 'before' ? t('review.compare.beforeHeld') : label('after')}</Label>
                </>
              )}
              data-review-frame="change"
            >
              {(['before', 'after'] as const).map((s) => (
                <div key={s} className={cn('absolute inset-0', s !== state.side && 'invisible')}>
                  <Picture item={pair[s]} overlay={s === 'after' ? overlay : undefined} soft />
                </div>
              ))}
            </Viewport>
          ))}
      </div>
    </div>
  );
}

// Outlines are the regions that changed, drawn unscaled over the picture at
// rect, each numbered, the largest first.
function Outlines({ rect, pic, regions }: { rect: Rect; pic: Size; regions: readonly Box[] }) {
  const s = rect.w / pic.w;
  return (
    <>
      {regions.map((b, i) => (
        <span
          key={`${b.x}-${b.y}`}
          className="pointer-events-none absolute rounded-sm"
          style={{ left: rect.x + b.x * s - 3, top: rect.y + b.y * s - 3, width: b.w * s + 6, height: b.h * s + 6, boxShadow: `0 0 0 2px ${changeColour}, 0 0 0 3px rgb(0 0 0 / 0.5)` }}
          data-review-region={i + 1}
        >
          <span className="absolute -left-0.5 -top-5 rounded px-1 text-micro font-semibold leading-4 text-white" style={{ background: changeColour }}>
            {i + 1}
          </span>
        </span>
      ))}
    </>
  );
}

// modKey is the key held to zoom with the wheel, as this computer names it.
export const modKey = () => (navigator.platform.toLowerCase().includes('mac') ? '⌘' : 'Ctrl');

// usePicSize is a screenshot's or a recording's size: as its file says once
// it has loaded, and as recorded until then. The file wins: a phone recording
// can be stored landscape and play portrait, rotated. Unknown (undefined)
// while a piece recorded without a size loads, which the stage shows as a
// placeholder rather than guess a shape and stretch it to it.
export function usePicSize(item: T.MediaItem): Size | undefined {
  const known = sizeOf(item.meta);
  const [loaded, setLoaded] = useState<{ url: string; size: Size }>();
  const url = mediaUrl(item);
  const { kind } = item;
  useEffect(() => {
    if (!url) return;
    const run = { live: true };
    const found = (w: number, h: number) => run.live && w > 0 && h > 0 && setLoaded({ url, size: { w, h } });
    if (kind === 'recording') {
      const v = document.createElement('video');
      v.preload = 'metadata';
      v.muted = true;
      v.onloadedmetadata = () => found(v.videoWidth, v.videoHeight);
      v.src = url;
      return () => {
        run.live = false;
        v.removeAttribute('src');
        v.load();
      };
    }
    const img = new Image();
    img.onload = () => found(img.naturalWidth, img.naturalHeight);
    img.src = url;
    return () => {
      run.live = false;
    };
  }, [url, kind]);
  return (loaded?.url === url ? loaded.size : undefined) ?? known;
}

// Picture is one half of a pair, the scale being its viewport's: side by
// side at its own size, in the slider and Change in the after's box,
// contained in it, never stretched, if they differ; the highlight over it
// (only ever for two of the same size), faint in Change (soft), where the
// outlines say where and the after itself must still be read.
function Picture({ item, overlay, soft }: { item: T.MediaItem; overlay?: string; soft?: boolean }) {
  return (
    <div className="absolute inset-0" data-review-picture={item.id}>
      <img src={mediaUrl(item)} alt={item.name} draggable={false} className="size-full object-contain" />
      {overlay && <img src={overlay} alt="" draggable={false} className={cn('pointer-events-none absolute inset-0 size-full object-fill [image-rendering:pixelated]', soft && 'opacity-35')} data-review-overlay />}
    </div>
  );
}

// Divider is the slider's line, the before left of it and the after right,
// drawn unscaled over the viewport at x.
function Divider({ x }: { x: number }) {
  return (
    <div className="pointer-events-none absolute inset-y-0 w-0.5 -translate-x-1/2 bg-white shadow-[0_0_0_1px_rgba(0,0,0,0.4)]" style={{ left: x }} data-review-divider>
      <span className="absolute left-1/2 top-1/2 flex size-7 -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full border border-black/30 bg-white text-micro text-black shadow">⇔</span>
    </div>
  );
}

type Difference = { status: 'off' | 'working' } | { status: 'ready'; url: string; changed: number; total: number; regions: Box[] } | { status: 'sizes'; before: string; after: string } | { status: 'failed'; error: string };

function differenceNote(t: ReturnType<typeof useT>, d: Difference): string {
  if (d.status === 'working') return t('review.compare.working');
  if (d.status === 'sizes') return t('review.compare.sizes', { before: d.before, after: d.after });
  if (d.status === 'failed') return t('review.compare.failed', { error: d.error });
  if (d.status !== 'ready') return '';
  if (!d.changed) return t('review.compare.unchanged');
  const percent = (d.changed / d.total) * 100;
  return t('review.compare.changedAreas', { count: d.regions.length, percent: percent < 0.1 ? '<0.1' : percent.toFixed(1) });
}

// Differences already worked out, by pair, kept while the app runs: going
// back to a pair shows its highlight at once.
const differences = new Map<string, Difference>();

// useDifference is the pixels that changed between a pair's screenshots,
// worked out when on.
function useDifference(pair: Pair, on: boolean): Difference {
  const key = `${pair.before.id}|${pair.after.id}`;
  const [d, setD] = useState<Difference>(() => differences.get(key) ?? { status: 'off' });
  useEffect(() => {
    if (!on) return;
    const known = differences.get(key);
    if (known) return setD(known);
    const run = { live: true };
    setD({ status: 'working' });
    void diffPair(pair)
      .catch((err): Difference => ({ status: 'failed', error: errorMessage(err) }))
      .then((result) => {
        if (result.status !== 'failed') differences.set(key, result);
        if (run.live) setD(result);
      });
    return () => {
      run.live = false;
    };
    // The pair is the key's.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, on]);
  return on ? d : { status: 'off' };
}

async function diffPair(pair: Pair): Promise<Difference> {
  const load = async (item: T.MediaItem) => createImageBitmap(await (await fetch(mediaUrl(item))).blob());
  const [a, b] = await Promise.all([load(pair.before), load(pair.after)]);
  if (a.width !== b.width || a.height !== b.height) return { status: 'sizes', before: `${a.width}×${a.height}`, after: `${b.width}×${b.height}` };
  const pixels = (bitmap: ImageBitmap) => {
    const canvas = new OffscreenCanvas(bitmap.width, bitmap.height);
    const context = canvas.getContext('2d') as OffscreenCanvasRenderingContext2D;
    context.drawImage(bitmap, 0, 0);
    return context.getImageData(0, 0, bitmap.width, bitmap.height).data;
  };
  const diff = pixelDiff(pixels(a), pixels(b), a.width, a.height);
  const canvas = new OffscreenCanvas(a.width, a.height);
  (canvas.getContext('2d') as OffscreenCanvasRenderingContext2D).putImageData(new ImageData(diff.overlay, a.width, a.height), 0, 0);
  const url = URL.createObjectURL(await canvas.convertToBlob({ type: 'image/png' }));
  return { status: 'ready', url, changed: diff.changed, total: diff.total, regions: diff.regions };
}

// ReviewVideos is a pair of recordings: the before and the after, each a
// player of its own (Clip), neither following the other in time but zoomed
// and panned together, side by side or one over the other as a pair of
// screenshots is. Space plays or pauses the one last used, the before until
// then.
export function ReviewVideos({ ref, pair, dark, height, zooming }: { ref?: Ref<CompareHandle>; pair: Pair; dark: boolean; height?: number; zooming: Zooming }) {
  const t = useT();
  const clips = useRef<Record<Side, ClipHandle | null>>({ before: null, after: null });
  const used = useRef<Side>('before');
  useImperativeHandle(ref, () => ({
    cycle: () => {},
    highlight: () => {},
    hold: (down) => down && clips.current[used.current]?.toggle(),
  }));
  const space = useRef<HTMLDivElement>(null);
  const measured = useSize(space);
  const sizes = { after: usePicSize(pair.after), before: usePicSize(pair.before) };
  const known = sizes.after && sizes.before ? { after: sizes.after, before: sizes.before } : undefined;
  const pic = known?.after ?? { w: 16, h: 10 };
  const [afterPort, setAfterPort] = useState<Size>({ w: 0, h: 0 });
  // Each half's bar is under its picture, so the pictures share what's left.
  const bars = (n: number) => n * barHeight;
  const roomFor = (rows: number): Size => ({ w: measured.w, h: (height ?? measured.h) - bars(rows) });
  const { arrangement } = arrangePair({ w: measured.w, h: (height ?? measured.h) - barHeight }, known?.before ?? pic, pic, gap);
  const room = roomFor(arrangement === 'rows' ? 2 : 1);
  const halves = arrangePair(room, known?.before ?? pic, pic, gap);
  const halfRoom = arrangement === 'columns' ? { w: (room.w - gap) / 2, h: room.h } : { w: room.w, h: (room.h - gap) / 2 };
  const half = (s: Side) => (height === undefined ? halfRoom : halves[s]);
  const placeholder = box({ w: measured.w, h: (height ?? measured.h) - barHeight }, placeholderShape);
  return (
    <div
      ref={space}
      className={cn('flex w-full min-w-0 items-center justify-center', height === undefined && 'h-full min-h-0', arrangement === 'rows' && 'flex-col')}
      style={{
        gap,
        height: height === undefined ? undefined : !known ? placeholder.h + barHeight : arrangement === 'columns' ? Math.max(half('before').h, half('after').h) + barHeight : half('before').h + half('after').h + 2 * barHeight + gap,
      }}
      data-review-videos={arrangement}
    >
      {measured.w > 0 && !known && <Placeholder size={height === undefined ? undefined : { w: placeholder.w, h: placeholder.h + barHeight }} dark={dark} />}
      {measured.w > 0 &&
        known &&
        (['before', 'after'] as const).map((s) => (
          <Clip
            key={s}
            ref={(c) => {
              clips.current[s] = c;
            }}
            item={pair[s]}
            pic={known[s]}
            size={{ w: Math.floor(half(s).w), h: Math.floor(half(s).h) }}
            view={zooming.view}
            onView={zooming.onView}
            shared={s === 'before' ? { pic, port: afterPort } : undefined}
            onPort={
              s === 'after'
                ? (port) => {
                    setAfterPort((p) => (p.w === port.w && p.h === port.h ? p : port));
                    zooming.onPort(port, pic);
                  }
                : undefined
            }
            dark={dark}
            onUse={() => {
              used.current = s;
            }}
            over={(r) => <Label rect={r}>{t(s === 'before' ? 'review.compare.before' : 'review.compare.after')}</Label>}
          />
        ))}
    </div>
  );
}
