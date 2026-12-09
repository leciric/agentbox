import { ChevronLeft, ChevronRight, Columns2, ExternalLink, Film, Image as ImageIcon, MapPin, Play } from 'lucide-react';
import { ComparisonBadge } from './ComparisonBadge';
import { useEffect, useImperativeHandle, useLayoutEffect, useRef, useState, type CSSProperties, type Ref, type RefObject } from 'react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { mediaThumbUrl, mediaUrl } from '../lib/media';
import { chapterAt, gallery, readableName, shownKey, step, type Chapter, type Proof, type Shown, type Take } from '../lib/review';
import { holdMs } from '../lib/reviewDeck';
import { cn } from '../lib/utils';
import { box, clickZoomed, percent, sizeOf, type Size, type View } from '../lib/zoom';
import { PageIcon } from './pages/PageThumb';
import { BeforeAfter, RecordingPair, type PairSide, type RecordingPairHandle } from './ReviewBeforeAfter';
import { chaptersOfSteps, stepStart } from '../lib/recordingSteps';
import { barHeightOf, Clip, clock, Placeholder, placeholderShape, usePicSize, useRecordingSteps, useSize, Viewport, type ClipHandle, type Zooming } from './ReviewZoom';
import { Button } from './ui/button';
import { Kbd } from './ui/card';
import { PinLayer, type PinTarget } from './ReviewPins';

export { clock };

// The review's proof, its media: everything the agent showed it checked, in
// one gallery (lib/review.ts gallery). The stage takes all the room the
// review leaves it. It shows one piece, a recording, a screenshot or a page,
// in a box hugging it at the largest size that fits (lib/zoom.ts box). A
// before/after pair is one piece, shown on its after, plain, with a switch to
// the before in the same place (ReviewBeforeAfter); a pair of recordings is
// one player. In the claim deck (deck), the stage is the card's: small chips
// under it switch between a claim's pieces when it has several (1–9); in
// Details it's a gallery, a thin column beside it listing every piece and a
// bar under it saying where it is. A recording's chapters are titled steps
// on its bar, the daemon's (lib/recordingSteps.ts). Ctrl or ⌘ and the wheel,
// a pinch or a click zoom (ReviewZoom.tsx).

// ProofHandle is what the review's keys do to the proof.
export interface ProofHandle {
  step: (by: number) => void;
  // pick puts the nth piece on stage (1–9 in the deck).
  pick: (n: number) => void;
  // hold is Space going down: a recording plays or pauses.
  hold: (down: boolean) => void;
  // flip is B going down and up: a pair shows its before, or its after
  // again; let go after holdMs, it goes back (a peek).
  flip: (down: boolean) => void;
  // pin starts or stops pinning a note on the picture on stage, or toggles
  // it; false when there's nothing to pin on.
  pin: (on?: boolean) => boolean;
  pinning: () => boolean;
}

// What the stage leaves the rest of the proof, down the review's body: its
// padding and the bar (or the chips) under the stage.
const reserve = { padding: 32, bar: 40 };

// start is where a recording on stage first starts, the second a claim
// points at (in startMedia, when it says which), moved back to the start of
// its step once the steps come; pins, whether notes can be pinned on the
// pictures; focus, the region of each picture that shows the claim, where a
// click zooms; earlier, on round two, round one's picture of a pair, by its
// after's ID. deck is the card's stage; pinning, given, is whether a click
// pins (the deck's N box), onPinned when one is.
export function ReviewProof({
  ref,
  project,
  proof,
  start,
  startMedia,
  pins,
  focus,
  earlier,
  deck = false,
  pinning: pinningGiven,
  onPinned,
}: {
  ref?: Ref<ProofHandle>;
  project: string;
  proof: Proof;
  start?: number;
  startMedia?: string;
  pins?: boolean;
  focus?: Record<string, T.CaseRect>;
  earlier?: Record<string, T.MediaItem>;
  deck?: boolean;
  pinning?: boolean;
  onPinned?: () => void;
}) {
  const t = useT();
  const shown = gallery(proof);
  const [at, setAt] = useState(0);
  const [time, setTime] = useState(start ?? 0);
  const [pinningOwn, setPinning] = useState(false);
  const pinning = pinningGiven ?? pinningOwn;
  const [view, setView] = useState<View>('fit');
  const [side, setSide] = useState<PairSide>('after');
  // flipped is when B went down, and the side before it, for a hold to
  // go back to.
  const flipped = useRef<{ at: number; was: PairSide } | null>(null);
  // frame is the viewport on show and the picture in it.
  const [frame, setFrame] = useState<{ port: Size; pic: Size }>();
  const player = useRef<ClipHandle>(null);
  const pairPlayer = useRef<RecordingPairHandle>(null);
  const root = useRef<HTMLDivElement>(null);
  const column = useRef<HTMLDivElement>(null);
  const width = useSize(column).w;
  const bodyHeight = useParentHeight(root);
  const current = shown[Math.min(at, shown.length - 1)];
  const rec = current?.kind === 'recording' ? current.take : undefined;
  const steps = useRecordingSteps(rec?.media);
  const chapters = rec ? chaptersOfSteps(rec, steps) : [];
  const chapter = rec ? chapterAt(chapters, time) : -1;
  // The screenshots taken during the chapter playing are lit in the strip.
  const lit = new Set(chapters[chapter]?.shots.map((s) => s.id));
  const isPair = current?.kind === 'pair';
  const recordingPair = isPair && current.pair.before.kind === 'recording';
  const earlierOf = isPair && !recordingPair ? earlier?.[current.pair.after.id] : undefined;
  // A claim's moment plays from the start of its step, once the steps have
  // come: where it was placed until then is moved back to it, once.
  const snapped = useRef(false);
  useEffect(() => {
    if (snapped.current || start === undefined || !rec || !steps?.steps.length || at !== 0) return;
    snapped.current = true;
    const from = stepStart(chapters, start);
    if (from < start - 0.05) player.current?.seek(from);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the steps come
  }, [steps]);
  // The picture on stage whose part the claim points at: a pair's after.
  const focusOf = !focus || !current ? undefined : current.kind === 'screenshot' ? focus[current.media.id] : isPair ? (focus[current.pair.after.id] ?? focus[current.pair.before.id]) : undefined;
  // What a pin goes on: the picture on show (a pair's side on show).
  const pairShown = isPair ? (side === 'before' ? current.pair.before : side === 'earlier' && earlierOf ? earlierOf : current.pair.after) : undefined;
  const target: PinTarget | undefined = !pins || !current ? undefined : pairShown ? { id: pairShown.id, kind: pairShown.kind === 'recording' ? 'recording' : 'screenshot' } : current.kind === 'recording' ? { id: current.take.media.id, kind: 'recording' } : current.kind === 'screenshot' ? { id: current.media.id, kind: 'screenshot' } : undefined;
  const pick = (n: number) => {
    if (n < 0 || n >= shown.length) return;
    setPinning(false);
    setAt(n);
    setTime(0);
    setView('fit');
    setSide('after');
    setFrame(undefined);
    // The strip follows the stage, for the keys.
    root.current?.querySelector(`[data-review-media="${n + 1}"]`)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  };
  const flip = (down: boolean) => {
    if (!isPair) return;
    if (down) {
      flipped.current = { at: performance.now(), was: side };
      setSide(side === 'after' ? 'before' : 'after');
      return;
    }
    const f = flipped.current;
    flipped.current = null;
    if (f && performance.now() - f.at > holdMs) setSide(f.was);
  };
  useImperativeHandle(ref, () => ({
    step: (by) => shown.length && pick(step(at, shown.length, by)),
    pick,
    hold: (down) => down && (recordingPair ? pairPlayer.current?.toggle() : player.current?.toggle()),
    flip,
    pin: (on) => {
      if (!target) return false;
      setPinning((was) => on ?? !was);
      return true;
    },
    pinning: () => pinning,
  }));

  if (!current) {
    return (
      <div className="p-4 sm:p-5" data-review-proof>
        <div className="grid justify-items-center gap-2 rounded-xl border border-line bg-surface-faint px-6 py-14 text-center">
          <ImageIcon className="size-8 text-faint" />
          <div className="text-sm font-medium text-secondary">{t('review.noProof')}</div>
          <div className="max-w-sm text-xs text-subtle">{t('review.noProofBody')}</div>
        </div>
      </div>
    );
  }

  // The stage takes what the body has left, down to a floor that keeps a
  // picture worth looking at (the body scrolls under it).
  const room = Math.max(0, bodyHeight - reserve.padding);
  const chips = deck && shown.length > 1;
  const height = Math.max(220, room - (deck ? (chips ? reserve.bar : 0) : reserve.bar));
  const zooming: Zooming = {
    view,
    onView: setView,
    onPort: (port, pic) => setFrame((f) => (f && f.port.w === port.w && f.port.h === port.h && f.pic.w === pic.w && f.pic.h === pic.h ? f : { port, pic })),
  };
  const nav = { shown: current, n: at, count: shown.length, onStep: (by: number) => pick(step(at, shown.length, by)) };

  return (
    <div ref={root} className={cn('flex min-h-full min-w-0 max-w-full items-start gap-4 overflow-x-clip', deck ? 'px-4 py-2' : 'p-4')} data-review-proof data-review-media-at={at + 1}>
      <div ref={column} className="grid min-w-0 flex-1 content-start justify-items-center gap-2">
        {width > 0 && (
          <div className="relative grid w-full max-w-full justify-items-center">
            <Stage
              key={shownKey(current)}
              shown={current}
              project={project}
              room={{ w: width, h: height }}
              zooming={zooming}
              side={side}
              onSide={setSide}
              earlier={earlierOf}
              focus={focusOf}
              player={player}
              pairPlayer={pairPlayer}
              chapters={chapters}
              idle={steps?.idle}
              start={start !== undefined ? { media: startMedia ?? '', at: start } : undefined}
              chapter={chapter}
              time={time}
              onTime={setTime}
            />
            {target && (
              <PinLayer
                key={target.id}
                target={target}
                pinning={pinning}
                onDone={() => {
                  setPinning(false);
                  onPinned?.();
                }}
              />
            )}
          </div>
        )}
        {deck ? chips && <Chips shown={shown} at={at} onPick={pick} /> : <StageBar {...nav} view={view} frame={frame} onFit={() => setView('fit')} pinning={target ? pinning : undefined} onPin={() => setPinning((p) => !p)} />}
      </div>
      {!deck && <Strip shown={shown} at={at} lit={lit} onPick={pick} height={room} />}
    </div>
  );
}

// Chips are a claim's pieces of proof, when it has more than one: one small
// numbered button each (1–9), named by its tooltip, the one on stage pressed.
function Chips({ shown, at, onPick }: { shown: Shown[]; at: number; onPick: (n: number) => void }) {
  const t = useT();
  return (
    <div role="group" aria-label={t('review.media')} className="flex flex-wrap items-center justify-center gap-1.5" data-review-chips={shown.length}>
      {shown.map((s, i) => (
        <button
          key={shownKey(s)}
          type="button"
          aria-pressed={i === at}
          title={nameOf(s)}
          onClick={() => onPick(i)}
          className={cn('inline-flex h-7 items-center gap-1.5 rounded-md border px-2 text-caption tabular-nums transition-colors', i === at ? 'border-brand-400 bg-surface-raised text-title' : 'border-line text-secondary hover:border-line-heavy hover:text-primary')}
          data-review-media={i + 1}
        >
          <KindIcon shown={s} className="size-3 shrink-0 text-subtle" />
          {i + 1}
        </button>
      ))}
    </div>
  );
}

// useParentHeight is the height of what el scrolls in: the review's body.
function useParentHeight(el: RefObject<HTMLElement | null>): number {
  const [h, setH] = useState(0);
  useLayoutEffect(() => {
    const parent = el.current?.parentElement;
    if (!parent) return;
    const measure = () => setH(parent.clientHeight);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(parent);
    return () => observer.disconnect();
  }, [el]);
  return h;
}

// nameOf is what a piece of proof is called.
const nameOf = (s: Shown) =>
  s.kind === 'pair' ? readableName(s.pair.name) : s.kind === 'recording' ? readableName(s.take.media.name) : s.kind === 'screenshot' ? readableName(s.media.name) : s.page.title;

// Position is where the piece is in the gallery and its name.
function Position({ shown, n, count, onStep, dark }: { shown: Shown; n: number; count: number; onStep: (by: number) => void; dark?: boolean }) {
  const t = useT();
  const ghost = dark ? 'text-white/80 hover:bg-white/10 hover:text-white' : undefined;
  return (
    <div className={cn('flex min-w-0 flex-1 items-center gap-2 text-ui', dark ? 'text-white/85' : 'text-secondary')}>
      <Button size="icon-sm" variant="ghost" className={ghost} disabled={n === 0} onClick={() => onStep(-1)} aria-label={t('review.previous')} title={`${t('review.previous')} (←)`}>
        <ChevronLeft />
      </Button>
      <span className={cn('shrink-0 font-mono text-caption tabular-nums', dark ? 'text-white/50' : 'text-subtle')}>{t('review.position', { n: n + 1, count })}</span>
      <Button size="icon-sm" variant="ghost" className={ghost} disabled={n === count - 1} onClick={() => onStep(1)} aria-label={t('review.next')} title={`${t('review.next')} (→)`}>
        <ChevronRight />
      </Button>
      <KindIcon shown={shown} className={cn('size-3.5 shrink-0', dark ? 'text-white/50' : 'text-subtle')} />
      <span className="min-w-0 flex-1 truncate">{nameOf(shown)}</span>
    </div>
  );
}

// StageBar is under the stage: where the piece is in the gallery, its name,
// and how far it's zoomed (a click fits it again).
function StageBar({ view, frame, onFit, pinning, onPin, ...nav }: { shown: Shown; n: number; count: number; onStep: (by: number) => void; view: View; frame?: { port: Size; pic: Size }; onFit: () => void; pinning?: boolean; onPin: () => void }) {
  const t = useT();
  const { shown } = nav;
  return (
    <div className="flex w-full min-w-0 items-center gap-2 text-ui text-secondary" data-review-stage-bar>
      <Position {...nav} />
      {pinning !== undefined && (
        <Button size="sm" variant={pinning ? 'primary' : 'ghost'} className="h-7 shrink-0" aria-pressed={pinning} onClick={onPin} title={t('review.pins.buttonTitle')} data-review-pin-button>
          <MapPin />
          {t('review.pins.button')}
          <Kbd>A</Kbd>
        </Button>
      )}
      {view !== 'fit' && frame && (
        <button type="button" onClick={onFit} className="shrink-0 rounded-md px-1.5 font-mono text-caption tabular-nums text-subtle hover:text-primary" title={t('review.zoom.fitTitle')} data-review-zoom={percent(view, frame.port, frame.pic)}>
          {percent(view, frame.port, frame.pic)}% · {t('review.zoom.fit')}
        </button>
      )}
      {shown.kind === 'page' && shown.page.url && (
        <Button size="sm" variant="ghost" className="h-7" onClick={() => void window.agentbox.openExternal(shown.page.url)}>
          <ExternalLink />
          {t('review.openPage')}
        </Button>
      )}
    </div>
  );
}

function KindIcon({ shown, className }: { shown: Shown; className?: string }) {
  if (shown.kind === 'pair') return <Columns2 className={className} />;
  if (shown.kind === 'recording') return <Film className={className} />;
  if (shown.kind === 'screenshot') return <ImageIcon className={className} />;
  return <PageIcon className={className} />;
}

// Stage is the piece of proof on show: given room, in a box hugging it inside
// that room; without, filling the viewer.
function Stage({
  shown,
  project,
  room,
  zooming,
  side,
  onSide,
  earlier,
  focus,
  player,
  pairPlayer,
  chapters,
  idle,
  start,
  chapter,
  time,
  onTime,
}: {
  shown: Shown;
  project: string;
  room?: Size;
  zooming: Zooming;
  side: PairSide;
  onSide: (s: PairSide) => void;
  earlier?: T.MediaItem;
  focus?: T.CaseRect;
  player: Ref<ClipHandle>;
  pairPlayer: Ref<RecordingPairHandle>;
  chapters: Chapter[];
  idle?: readonly T.MediaSpan[];
  start?: { media: string; at: number };
  chapter: number;
  time: number;
  onTime: (seconds: number) => void;
}) {
  const dark = !room;
  if (shown.kind === 'pair') {
    if (shown.pair.before.kind === 'recording') {
      const mine = start && (!start.media || start.media === shown.pair.before.id || start.media === shown.pair.after.id) ? { media: start.media || shown.pair.after.id, at: start.at } : undefined;
      return <RecordingPair ref={pairPlayer} pair={shown.pair} dark={dark} height={room?.h} zooming={zooming} side={side === 'before' ? 'before' : 'after'} onSide={onSide} start={mine} />;
    }
    return <BeforeAfter pair={shown.pair} earlier={earlier} dark={dark} height={room?.h} zooming={zooming} side={side} onSide={onSide} focus={focus} />;
  }
  if (shown.kind === 'recording') return <Recording ref={player} take={shown.take} chapters={chapters} idle={idle} room={room} zooming={zooming} chapter={chapter} time={time} onTime={onTime} />;
  if (shown.kind === 'screenshot') return <Screenshot media={shown.media} room={room} zooming={zooming} focus={focus} />;
  const page = room ? pageBox(room) : undefined;
  return <PageFrame project={project} page={shown.page} className={cn('overflow-hidden rounded-xl border', room ? 'border-line-strong' : 'size-full min-h-0 border-white/10')} style={page} />;
}

// A page has no size of its own: it gets a 16:10 window's.
const pageBox = (room: Size): CSSProperties => {
  const w = Math.min(room.w, room.h * 1.6);
  return { width: w, height: w / 1.6 };
};

// Screenshot is one picture. Until its size is known (recorded without one,
// still loading) a placeholder stands in for it.
function Screenshot({ media, room, zooming, focus }: { media: T.MediaItem; room?: Size; zooming: Zooming; focus?: T.CaseRect }) {
  const pic = usePicSize(media);
  const [port, setPort] = useState<Size>({ w: 0, h: 0 });
  if (!pic) return <Placeholder size={room && box(room, placeholderShape)} dark={!room} />;
  const size = room && box(room, pic);
  return (
    <Viewport
      pic={pic}
      view={zooming.view}
      onView={zooming.onView}
      onPort={(p) => {
        setPort((was) => (was.w === p.w && was.h === p.h ? was : p));
        zooming.onPort(p, pic);
      }}
      onTap={(x, y) => zooming.onView(clickZoomed(zooming.view, port, pic, x, y, focus))}
      className={cn('shrink-0 rounded-xl', room ? 'border border-line-strong bg-black' : 'size-full min-h-0')}
      style={size && { width: size.w, height: size.h }}
      data-review-stage="screenshot"
      data-review-stage-size={`${pic.w}x${pic.h}`}
    >
      <img src={mediaUrl(media)} alt={media.name} draggable={false} className="size-full object-contain" data-review-picture={media.id} />
    </Viewport>
  );
}

// Recording is a recording, the chapter playing named over the picture, its
// bar cut into its chapters. It goes on from where it was when it moves
// with the stage.
function Recording({ ref, take, chapters, idle, room, zooming, chapter, time, onTime }: { ref: Ref<ClipHandle>; take: Take; chapters: Chapter[]; idle?: readonly T.MediaSpan[]; room?: Size; zooming: Zooming; chapter: number; time: number; onTime: (seconds: number) => void }) {
  const t = useT();
  const pic = usePicSize(take.media);
  const bar = barHeightOf(chapters);
  const size = room && box({ w: room.w, h: room.h - bar }, pic ?? placeholderShape);
  const current = chapters[chapter];
  // Where it starts is where it was when this stage opened, not as it plays.
  const [startAt] = useState(time);
  if (!pic) return <Placeholder size={size && { w: size.w, h: size.h + bar }} dark={!room} />;
  return (
    <Clip
      ref={ref}
      item={take.media}
      pic={pic}
      size={size}
      view={zooming.view}
      onView={zooming.onView}
      onPort={(port) => zooming.onPort(port, pic)}
      dark={!room}
      marks={chapters}
      idle={idle}
      chapter={chapter}
      startAt={startAt}
      autoPlay
      onTime={onTime}
      over={() =>
        current && (
          <span className="pointer-events-none absolute left-3 top-3 max-w-[80%] truncate rounded-md bg-black/70 px-2 py-1 text-caption text-white">
            <span className="tabular-nums text-white/60">{t('review.position', { n: chapter + 1, count: chapters.length })}</span> {current.title}
          </span>
        )
      }
    />
  );
}

// Strip is every piece of proof, a thin column beside the stage, in cards
// of one height whatever the size of what's in them, the one on stage
// marked in the brand's colour (the review's mark for what's picked), those
// taken during the chapter playing outlined; a click puts one on stage. With
// one piece there's nothing to pick, and no column.
function Strip({ shown, at, lit, onPick, height }: { shown: Shown[]; at: number; lit: ReadonlySet<string>; onPick: (n: number) => void; height: number }) {
  const t = useT();
  if (shown.length < 2) return null;
  return (
    <nav aria-label={t('review.media')} className="sticky top-4 grid w-36 shrink-0 content-start gap-2 overflow-y-auto overscroll-contain p-0.5 [scrollbar-width:thin] max-sm:hidden" style={{ maxHeight: height }} data-review-shots>
      {shown.map((s, i) => (
        <button
          key={shownKey(s)}
          type="button"
          title={nameOf(s)}
          aria-current={i === at || undefined}
          onClick={() => onPick(i)}
          className={cn(
            'relative w-full overflow-hidden rounded-lg border bg-surface text-left transition-colors hover:border-line-heavy',
            'before:absolute before:inset-y-2 before:left-0 before:z-10 before:w-0.5 before:rounded-full',
            i === at ? 'border-line-heavy before:bg-brand-400' : s.kind === 'screenshot' && lit.has(s.media.id) ? 'border-line-heavy' : 'border-line',
          )}
          data-review-media={i + 1}
          data-review-media-kind={s.kind}
        >
          <Thumb shown={s} />
          <span className={cn('flex h-6 min-w-0 items-center gap-1.5 px-2 text-caption', i === at ? 'text-title' : 'text-secondary')}>
            <KindIcon shown={s} className="size-3 shrink-0 text-subtle" />
            <span className="min-w-0 truncate">{nameOf(s)}</span>
          </span>
        </button>
      ))}
    </nav>
  );
}

// thumbHeight is every card's picture, whatever the shape of what's in it:
// cropped from its top-left corner, where an app's title and navigation are,
// or, for a portrait or very wide one that cropping would reduce to a strip
// of it (Still), all of it, contained.
const thumb = 'relative block h-20 overflow-hidden bg-black';

function Thumb({ shown }: { shown: Shown }) {
  const t = useT();
  if (shown.kind === 'pair') {
    // Its halves, before then after, each named.
    return (
      <span className={cn(thumb, 'grid grid-cols-2 gap-px bg-line-strong')} data-review-thumb="pair">
        <ComparisonBadge overlay className="left-1/2 z-10 -translate-x-1/2" />
        {(['before', 'after'] as const).map((side) => (
          <span key={side} className="relative block min-w-0 overflow-hidden bg-black">
            <Still item={shown.pair[side]} />
            <span className="absolute bottom-1 left-1 rounded bg-black/75 px-1 text-micro font-medium leading-4 text-white">{t(side === 'before' ? 'review.compare.before' : 'review.compare.after')}</span>
          </span>
        ))}
      </span>
    );
  }
  if (shown.kind === 'screenshot') {
    return (
      <span className={thumb}>
        <Still item={shown.media} />
      </span>
    );
  }
  if (shown.kind === 'recording') {
    return (
      <span className={thumb}>
        <Still item={shown.take.media} />
        {shown.take.media.meta.duration ? <span className="absolute bottom-1 right-1.5 rounded bg-black/75 px-1 text-caption tabular-nums text-white">{clock(shown.take.media.meta.duration)}</span> : null}
      </span>
    );
  }
  return (
    <span className={cn(thumb, 'flex items-center justify-center bg-surface-faint')}>
      <PageIcon className="size-6 text-subtle" />
    </span>
  );
}

// Still is a screenshot, or a recording's poster (the daemon's thumbnail,
// its first frame where there is none) under a play mark, covering its card;
// or contained in it when it's portrait or more than about 2.5 times as wide
// as tall (stillFit), by its file's size once loaded.
function Still({ item }: { item: T.MediaItem }) {
  const [loaded, setLoaded] = useState<Size>();
  const [poster, setPoster] = useState(true);
  const fit = stillFit(loaded ?? sizeOf(item.meta));
  const cls = cn('absolute inset-0 size-full', fit === 'contain' ? 'object-contain' : 'object-cover object-left-top');
  if (item.kind !== 'recording') {
    return <img src={mediaUrl(item)} alt="" draggable={false} loading="lazy" className={cls} onLoad={(e) => setLoaded({ w: e.currentTarget.naturalWidth, h: e.currentTarget.naturalHeight })} data-review-still={fit} />;
  }
  return (
    <>
      {poster ? (
        <img src={mediaThumbUrl(item)} alt="" draggable={false} loading="lazy" className={cn(cls, 'opacity-80')} onLoad={(e) => setLoaded({ w: e.currentTarget.naturalWidth, h: e.currentTarget.naturalHeight })} onError={() => setPoster(false)} data-review-still={fit} />
      ) : (
        <video
          src={`${mediaUrl(item)}#t=0.1`}
          muted
          preload="metadata"
          tabIndex={-1}
          className={cn(cls, 'pointer-events-none opacity-70')}
          onLoadedMetadata={(e) => setLoaded({ w: e.currentTarget.videoWidth, h: e.currentTarget.videoHeight })}
          data-review-still={fit}
        />
      )}
      <span className="absolute inset-0 flex items-center justify-center text-white/90">
        <Play className="size-5 fill-current drop-shadow" />
      </span>
    </>
  );
}

// stillFit is how a card shows a picture of this size: cropped, for one
// about as wide as a card; contained, for a portrait one (a phone's) or one
// more than 2.5 times as wide as tall (monitors side by side), which a crop
// would reduce to a corner of it.
export function stillFit(size: Size | undefined): 'cover' | 'contain' {
  if (!size || !size.w || !size.h) return 'cover';
  const ratio = size.w / size.h;
  return ratio < 1 || ratio > 2.5 ? 'contain' : 'cover';
}

// PageFrame is a Hatch page, framed as the page preview frames it: an opaque
// origin, no reach into the app.
export function PageFrame({ project, page, className, style }: { project: string; page: T.Artifact; className?: string; style?: CSSProperties }) {
  const [loaded, setLoaded] = useState(false);
  useEffect(() => setLoaded(false), [page.id]);
  return (
    <div className={cn('relative bg-white', className)} style={style} data-review-stage="page" data-review-page={page.id}>
      {!loaded && <div className="skeleton absolute inset-0 rounded-none" />}
      <iframe
        title={page.title}
        src={api.pageUrl(project, page.id)}
        sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox allow-modals"
        referrerPolicy="no-referrer"
        onLoad={() => setLoaded(true)}
        className={cn('absolute inset-0 size-full border-0 bg-white', loaded ? 'opacity-100' : 'opacity-0')}
      />
    </div>
  );
}
