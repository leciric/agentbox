import { useQuery } from '@tanstack/react-query';
import { CircleAlert, Minus, Pause, Play, Plus } from 'lucide-react';
import { useEffect, useImperativeHandle, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode, type Ref, type RefObject } from 'react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { mediaThumbUrl, mediaUrl } from '../lib/media';
import { nextSpeed, setPlaybackSpeed, speedLabel, usePlaybackSpeed } from '../lib/playback';
import { skippable, skipTo } from '../lib/recordingSteps';
import { cn } from '../lib/utils';
import { canPan, limits, panBy, percent, relate, resolve, sizeOf, transform, zoomAt, zoomStep, type Size, type View } from '../lib/zoom';
import { Kbd } from './ui/card';

// The review's zoom (lib/zoom.ts): a viewport a picture or a recording is
// shown in, which Ctrl or ⌘ and the wheel, a trackpad's pinch (which arrives
// as the same) or two fingers zoom around the pointer; the wheel or a drag
// pans once some of it is out of sight; a double-click zooms in, or fits
// again. The view is its owner's (ReviewProof), so a pair's two halves, each
// a viewport of the same size, zoom and pan together, and + − 0 (the
// review's keys) and the viewer's buttons work it too.

// useSize is an element's size as it changes.
export function useSize(ref: RefObject<HTMLElement | null>): Size {
  const [size, setSize] = useState<Size>({ w: 0, h: 0 });
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => setSize((s) => (s.w === el.clientWidth && s.h === el.clientHeight ? s : { w: el.clientWidth, h: el.clientHeight }));
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [ref]);
  return size;
}

// A rect is where the picture lies in its viewport, for what's drawn over it
// unscaled: a half's label, the slider's divider.
export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

// A shared view is kept in another viewport's terms: the other half of a
// pair, whose picture may not be this one's size (lib/zoom.ts relate).
export interface Shared {
  pic: Size;
  port: Size;
}

export function Viewport({
  pic,
  view: given,
  onView: give,
  shared,
  onPort,
  onTap,
  onDrag,
  over,
  className,
  style,
  children,
  ...data
}: {
  pic: Size;
  view: View;
  onView: (v: View) => void;
  // shared, given, is the viewport the view is kept in the terms of.
  shared?: Shared;
  // onPort is the viewport's size, for the keys to zoom around its middle.
  onPort?: (port: Size) => void;
  // onTap is a click that didn't drag, where it landed in the viewport.
  onTap?: (x: number, y: number) => void;
  // onDrag, given, takes a drag instead of panning: the fraction of the
  // picture's width under the pointer (the slider's divider).
  onDrag?: (x: number) => void;
  over?: (rect: Rect) => ReactNode;
  className?: string;
  style?: CSSProperties;
  children: ReactNode;
  [data: `data-${string}`]: string | undefined;
}) {
  const el = useRef<HTMLDivElement>(null);
  const port = useSize(el);
  const ready = port.w > 0 && port.h > 0;
  const related = !!shared && ready && shared.port.w > 0 && shared.port.h > 0;
  const view = related ? relate(given, shared.port, shared.pic, port, pic) : given;
  const onView = (v: View) => give(related ? relate(v, port, pic, shared.port, shared.pic) : v);
  const latest = useRef({ view, port, pic, onView });
  latest.current = { view, port, pic, onView };
  const pointers = useRef(new Map<number, { x: number; y: number }>());
  const gesture = useRef<{ x: number; y: number; moved: boolean; pinch?: number } | null>(null);

  useEffect(() => {
    if (ready) onPort?.(port);
  }, [ready, port, onPort]);

  // The wheel has to be taken from the page, which React's passive listener
  // can't do; and only when it zooms, or pans something there is to pan, so
  // otherwise the review scrolls.
  useEffect(() => {
    const node = el.current;
    if (!node) return;
    const wheel = (e: WheelEvent) => {
      const { view: v, port: p, pic: q, onView: set } = latest.current;
      if (!p.w) return;
      const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? p.h : 1;
      const r = node.getBoundingClientRect();
      if (e.ctrlKey || e.metaKey) {
        e.preventDefault();
        const delta = Math.max(-100, Math.min(100, e.deltaY * unit));
        return set(zoomAt(v, Math.exp(-delta * 0.0025), e.clientX - r.left, e.clientY - r.top, p, q));
      }
      if (!canPan(v, p, q)) return;
      const dx = (e.shiftKey && !e.deltaX ? e.deltaY : e.deltaX) * unit;
      const dy = e.shiftKey && !e.deltaX ? 0 : e.deltaY * unit;
      const next = panBy(v, -dx, -dy, p, q);
      const from = resolve(v, p, q);
      if (next !== 'fit' && Math.abs(next.cx - from.cx) + Math.abs(next.cy - from.cy) < 0.01) return;
      e.preventDefault();
      set(next);
    };
    node.addEventListener('wheel', wheel, { passive: false });
    return () => node.removeEventListener('wheel', wheel);
  }, []);

  const r = ready ? resolve(view, port, pic) : undefined;
  const rect: Rect | undefined = r && { x: port.w / 2 - r.cx * r.scale, y: port.h / 2 - r.cy * r.scale, w: pic.w * r.scale, h: pic.h * r.scale };
  const pannable = ready && canPan(view, port, pic);
  const fraction = (clientX: number) => {
    const b = el.current?.getBoundingClientRect();
    return b && rect ? Math.min(1, Math.max(0, (clientX - b.left - rect.x) / rect.w)) : 0.5;
  };

  return (
    <div
      ref={el}
      className={cn(
        'relative touch-none select-none overflow-hidden',
        onDrag ? 'cursor-ew-resize' : pannable ? 'cursor-grab active:cursor-grabbing' : onTap ? 'cursor-zoom-in' : 'cursor-default',
        className,
      )}
      style={style}
      onPointerDown={(e) => {
        if (e.button !== 0) return;
        e.currentTarget.setPointerCapture(e.pointerId);
        pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
        const ps = [...pointers.current.values()];
        gesture.current = { x: e.clientX, y: e.clientY, moved: ps.length > 1, pinch: ps.length === 2 ? Math.hypot(ps[0].x - ps[1].x, ps[0].y - ps[1].y) : undefined };
        if (onDrag && ps.length === 1) onDrag(fraction(e.clientX));
      }}
      onPointerMove={(e) => {
        const g = gesture.current;
        const last = pointers.current.get(e.pointerId);
        if (!g || !last) return;
        pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
        if (Math.abs(e.clientX - g.x) + Math.abs(e.clientY - g.y) > 3) g.moved = true;
        const ps = [...pointers.current.values()];
        if (ps.length === 2 && g.pinch) {
          // Two fingers: zoom around their middle by how far they've spread.
          const d = Math.hypot(ps[0].x - ps[1].x, ps[0].y - ps[1].y);
          const b = el.current!.getBoundingClientRect();
          onView(zoomAt(view, d / g.pinch, (ps[0].x + ps[1].x) / 2 - b.left, (ps[0].y + ps[1].y) / 2 - b.top, port, pic));
          g.pinch = d;
          return;
        }
        if (onDrag) return onDrag(fraction(e.clientX));
        if (pannable) onView(panBy(view, e.clientX - last.x, e.clientY - last.y, port, pic));
      }}
      onPointerUp={(e) => {
        pointers.current.delete(e.pointerId);
        if (pointers.current.size) return;
        if (gesture.current && !gesture.current.moved) {
          const b = el.current?.getBoundingClientRect();
          onTap?.(b ? e.clientX - b.left : 0, b ? e.clientY - b.top : 0);
        }
        gesture.current = null;
      }}
      onPointerCancel={(e) => {
        pointers.current.delete(e.pointerId);
        gesture.current = null;
      }}
      onDoubleClick={(e) => {
        if (!ready) return;
        if (view !== 'fit') return onView('fit');
        const b = e.currentTarget.getBoundingClientRect();
        const to = Math.max(1, resolve(view, port, pic).scale * 2);
        onView(zoomAt(view, to / resolve(view, port, pic).scale, e.clientX - b.left, e.clientY - b.top, port, pic));
      }}
      {...data}
    >
      {ready && (
        <div className="absolute left-0 top-0 origin-top-left" style={{ width: pic.w, height: pic.h, transform: transform(view, port, pic) }}>
          {children}
        </div>
      )}
      {rect && <Edges rect={rect} port={port} />}
      {rect && over?.(rect)}
    </div>
  );
}

// Placeholder stands where a picture goes while its size isn't known (one
// recorded without, its file still loading): neutral, and not the picture
// drawn at a guessed shape. Given a size it is a box that size; without, it
// fills its parent.
export function Placeholder({ size, dark }: { size?: Size; dark: boolean }) {
  return <div className={cn('skeleton shrink-0 rounded-xl border', dark ? 'border-white/10' : 'border-line-strong', !size && 'size-full min-h-0')} style={size && { width: size.w, height: size.h }} data-review-placeholder />;
}

// Edges shade each edge the picture goes on past, so a tall screenshot shown
// from its top says there's more of it to scroll to.
function Edges({ rect, port }: { rect: Rect; port: Size }) {
  const fade = 'pointer-events-none absolute from-black/60 to-transparent';
  return (
    <>
      {rect.y < -1 && <span className={cn(fade, 'inset-x-0 top-0 h-6 bg-gradient-to-b')} data-review-more="top" />}
      {rect.y + rect.h > port.h + 1 && <span className={cn(fade, 'inset-x-0 bottom-0 h-6 bg-gradient-to-t')} data-review-more="bottom" />}
      {rect.x < -1 && <span className={cn(fade, 'inset-y-0 left-0 w-6 bg-gradient-to-r')} data-review-more="left" />}
      {rect.x + rect.w > port.w + 1 && <span className={cn(fade, 'inset-y-0 right-0 w-6 bg-gradient-to-l')} data-review-more="right" />}
    </>
  );
}

// Label is a half's name, at its picture's top-left corner, or the
// viewport's while that corner is out of sight.
export function Label({ rect, children }: { rect: Rect; children: ReactNode }) {
  return (
    <span
      className="pointer-events-none absolute rounded-md bg-black/75 px-1.5 py-0.5 text-caption font-medium text-white"
      style={{ left: Math.max(8, rect.x + 8), top: Math.max(8, rect.y + 8) }}
    >
      {children}
    </span>
  );
}

// ZoomControls are the viewer's: − the scale + , and Fit, which says it's
// fitted when it is. The keys are the review's: + − 0.
export function ZoomControls({ view, port, pic, onView }: { view: View; port: Size | undefined; pic: Size | undefined; onView: (v: View) => void }) {
  const t = useT();
  const on = !!port && !!pic && port.w > 0;
  const [least, most] = on ? limits(port, pic) : [1, 1];
  const scale = on ? resolve(view, port, pic).scale : 1;
  const by = (f: number) => on && onView(zoomAt(view, f, port.w / 2, port.h / 2, port, pic));
  const button = 'inline-flex size-7 items-center justify-center rounded-md text-white/80 transition-colors hover:bg-white/10 hover:text-white disabled:pointer-events-none disabled:opacity-35';
  return (
    <div className="flex shrink-0 items-center gap-0.5 rounded-lg border border-white/10 bg-white/[0.04] p-0.5 text-caption text-white/80" data-review-zoom-controls>
      <button type="button" className={button} disabled={!on || scale <= least + 1e-6} onClick={() => by(1 / zoomStep)} aria-label={t('review.zoom.out')} title={`${t('review.zoom.out')} (−)`} data-review-zoom-out>
        <Minus className="size-3.5" />
      </button>
      <span className="w-12 text-center font-mono tabular-nums" data-review-zoom={on ? percent(view, port, pic) : undefined}>
        {on ? `${percent(view, port, pic)}%` : '—'}
      </span>
      <button type="button" className={button} disabled={!on || scale >= most - 1e-6} onClick={() => by(zoomStep)} aria-label={t('review.zoom.in')} title={`${t('review.zoom.in')} (+)`} data-review-zoom-in>
        <Plus className="size-3.5" />
      </button>
      <button
        type="button"
        className={cn('inline-flex h-7 items-center gap-1.5 rounded-md px-2 font-medium transition-colors hover:bg-white/10 hover:text-white disabled:pointer-events-none', view === 'fit' ? 'text-white/45' : 'text-white/85')}
        disabled={!on || view === 'fit'}
        onClick={() => onView('fit')}
        title={t('review.zoom.fitTitle')}
        data-review-zoom-fit
      >
        {t('review.zoom.fit')}
        <span className="max-md:hidden" aria-hidden>
          <Kbd>0</Kbd>
        </span>
      </button>
    </div>
  );
}

// clock is seconds as m:ss.
export const clock = (s: number) => `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, '0')}`;

export interface ClipHandle {
  toggle: () => void;
  // seek goes to seconds into it and plays from there, or, with play
  // false, stops there.
  seek: (seconds: number, play?: boolean) => void;
  pause: () => void;
  playing: () => boolean;
}

// Clip is a recording in a viewport, playing muted, its poster the daemon's
// thumbnail (a real frame, not a blank box), with a bar under it: play and
// pause, a scrubber cut at marks (a recording's chapters), each segment
// titled over it so the steps read at a glance and a click starts one, the
// time, and the speed (1×, 1.5×, 2×, remembered: lib/playback.ts). The
// stretches where its screen stands still (idle, from the daemon) are
// hatched on the bar and skipped as it plays, but for a moment at each end
// (lib/recordingSteps.ts skippable). A click on the picture plays or
// pauses it. Given a size it is a box that size and its bar (barHeightOf);
// without, it fills its parent; with bare, it has no bar, and whoever shows
// it drives it through its handle (ReviewSteps).
export function Clip({
  ref,
  item,
  pic,
  size,
  view,
  onView,
  shared,
  onPort,
  dark,
  marks = [],
  idle,
  chapter = -1,
  startAt = 0,
  autoPlay = false,
  bare = false,
  onTime,
  onPlaying,
  onUse,
  over,
}: {
  ref?: Ref<ClipHandle>;
  item: T.MediaItem;
  pic: Size;
  size?: Size;
  view: View;
  onView: (v: View) => void;
  shared?: Shared;
  onPort?: (port: Size) => void;
  dark: boolean;
  marks?: readonly { at: number; title: string }[];
  idle?: readonly T.MediaSpan[];
  chapter?: number;
  startAt?: number;
  autoPlay?: boolean;
  bare?: boolean;
  onTime?: (seconds: number) => void;
  onPlaying?: (playing: boolean) => void;
  // onUse is a press on it: the one Space plays is the one last used.
  onUse?: () => void;
  over?: (rect: Rect) => ReactNode;
}) {
  const t = useT();
  const video = useRef<HTMLVideoElement>(null);
  const [time, setTime] = useState(startAt);
  const [length, setLength] = useState(item.meta.duration ?? 0);
  const [playing, setPlaying] = useState(false);
  const [broken, setBroken] = useState(false);
  const speed = usePlaybackSpeed();
  useEffect(() => {
    if (video.current) video.current.playbackRate = speed;
  }, [speed]);
  const titled = marks.length > 1 && marks.some((m) => m.title);
  const skips = skippable(idle);
  const skipsKey = skips.map((s) => `${s.from}-${s.to}`).join(',');
  const [skipped, setSkipped] = useState(0);
  // While it plays, a frame inside an idle stretch jumps past it: checked
  // every frame, since timeupdate comes only four times a second.
  useEffect(() => {
    const v = video.current;
    if (!playing || !v || !skips.length) return;
    let frame = 0;
    const check = () => {
      const to = skipTo(skips, v.currentTime);
      if (to !== undefined && !v.seeking) {
        setSkipped(to - v.currentTime);
        v.currentTime = to;
      }
      frame = requestAnimationFrame(check);
    };
    frame = requestAnimationFrame(check);
    return () => cancelAnimationFrame(frame);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- skips is skipsKey
  }, [playing, skipsKey]);
  useEffect(() => {
    if (!skipped) return;
    const done = setTimeout(() => setSkipped(0), 1200);
    return () => clearTimeout(done);
  }, [skipped]);
  // A seek asked for before the video is on the page (its viewport puts it
  // there once measured) waits for it to load.
  const pending = useRef<{ s: number; play: boolean }>(undefined);
  const seek = (s: number, play = true) => {
    const v = video.current;
    setTime(s);
    if (!v || v.readyState < 1) {
      pending.current = { s, play };
      return;
    }
    v.currentTime = s;
    if (play) void v.play().catch(() => {});
    else v.pause();
  };
  const toggle = () => {
    const v = video.current;
    if (v) void (v.paused ? v.play().catch(() => {}) : v.pause());
  };
  useImperativeHandle(ref, () => ({ seek, toggle, pause: () => video.current?.pause(), playing: () => !!video.current && !video.current.paused }));
  // The scrubber's segments: one per chapter, or the whole recording.
  const starts = marks.length ? marks.map((c) => c.at) : [0];
  if (broken) {
    return (
      <div className="flex flex-col items-center gap-2 rounded-xl border border-line bg-surface-faint p-10 text-center" style={size && { width: size.w }}>
        <CircleAlert className="size-8 text-faint" />
        <div className="text-sm font-medium text-secondary">{t('agent.mediaTab.unplayable')}</div>
        <div className="max-w-sm text-xs text-subtle">{t('agent.mediaTab.unplayableBody')}</div>
      </div>
    );
  }
  return (
    <div
      className={cn('flex min-w-0 shrink-0 flex-col overflow-hidden rounded-xl border bg-black', dark ? 'border-white/10' : 'border-line-strong', !size && 'size-full min-h-0')}
      style={size && { width: size.w }}
      onPointerDown={onUse}
      data-review-player={item.id}
    >
      <Viewport pic={pic} view={view} onView={onView} shared={shared} onPort={onPort} onTap={toggle} className={cn(!size && 'min-h-0 flex-1')} style={size && { height: size.h }} over={over} data-review-stage="recording">
        <video
          ref={video}
          data-review-picture={item.id}
          src={mediaUrl(item)}
          poster={mediaThumbUrl(item)}
          autoPlay={autoPlay}
          muted
          playsInline
          preload="metadata"
          onLoadedMetadata={(e) => {
            if (Number.isFinite(e.currentTarget.duration)) setLength(e.currentTarget.duration);
            e.currentTarget.playbackRate = speed;
            const asked = pending.current;
            pending.current = undefined;
            if (asked) {
              e.currentTarget.currentTime = asked.s;
              if (asked.play) void e.currentTarget.play().catch(() => {});
            } else if (startAt) e.currentTarget.currentTime = startAt;
          }}
          onTimeUpdate={(e) => {
            setTime(e.currentTarget.currentTime);
            onTime?.(e.currentTarget.currentTime);
          }}
          onPlay={() => {
            setPlaying(true);
            onPlaying?.(true);
            onUse?.();
          }}
          onPause={() => {
            setPlaying(false);
            onPlaying?.(false);
          }}
          onError={() => setBroken(true)}
          className="block size-full object-contain"
        />
        {skipped > 0 && (
          <span className="pointer-events-none absolute bottom-3 right-3 rounded-md bg-black/70 px-2 py-1 text-caption text-white/85" data-review-skipped>
            {t('review.skippedIdle', { seconds: skipped.toFixed(1) })}
          </span>
        )}
      </Viewport>
      {!bare && (
        <div className="flex shrink-0 items-end gap-3 px-3 py-2 text-white" data-review-player-bar data-review-idle={skips.length || undefined}>
          <button type="button" onClick={toggle} aria-label={t(playing ? 'review.pause' : 'review.play')} title={`${t(playing ? 'review.pause' : 'review.play')} (Space)`} className="flex h-5 items-center text-white/85 hover:text-white">
            {playing ? <Pause className="size-4 fill-current" /> : <Play className="size-4 fill-current" />}
          </button>
          <div className="flex min-w-0 flex-1 items-end gap-1" data-review-steps={titled ? marks.length : undefined}>
            {starts.map((start, i) => {
              const end = starts[i + 1] ?? length;
              const span = Math.max(end - start, 0.001);
              const p = Math.max(0, Math.min(1, (time - start) / span));
              const on = i === chapter && marks.length > 0;
              return (
                <button
                  key={`${start}-${i}`}
                  type="button"
                  title={marks[i]?.title}
                  aria-label={marks[i]?.title ?? t('review.play')}
                  aria-current={on || undefined}
                  onClick={(e) => {
                    const r = e.currentTarget.getBoundingClientRect();
                    // A click on a step's title starts the step; on its bar, where it lands.
                    seek(titled && e.clientY < r.bottom - 12 ? start : start + ((e.clientX - r.left) / r.width) * span);
                  }}
                  className="group flex min-w-1 flex-col items-stretch gap-1"
                  style={{ flex: `${span} 1 0` }}
                  data-review-step={titled ? i + 1 : undefined}
                >
                  {titled && <span className={cn('block truncate text-left text-micro leading-4', on ? 'text-white' : 'text-white/55 group-hover:text-white/85')}>{marks[i]?.title}</span>}
                  <span className="flex h-5 items-center">
                    <span className={cn('relative block h-1 w-full overflow-hidden rounded-full bg-white/25 transition-[height] group-hover:h-1.5', on && 'h-1.5')}>
                      <span className="block h-full bg-white" style={{ width: `${p * 100}%` }} />
                      <IdleHatch idle={skips} from={start} to={end} />
                    </span>
                  </span>
                </button>
              );
            })}
          </div>
          <span className="flex h-5 shrink-0 items-center text-caption tabular-nums text-white/70">
            {clock(time)} / {clock(length)}
          </span>
          <button
            type="button"
            onClick={() => setPlaybackSpeed(nextSpeed(speed))}
            className={cn('flex h-5 w-9 shrink-0 items-center justify-center rounded text-caption font-medium tabular-nums hover:bg-white/10', speed === 1 ? 'text-white/60' : 'text-white')}
            aria-label={t('review.speed', { speed: speedLabel(speed) })}
            title={t('review.speedTitle')}
            data-review-speed={speed}
          >
            {speedLabel(speed)}
          </button>
        </div>
      )}
    </div>
  );
}

// IdleHatch hatches the stretches of a bar's segment, from to to seconds,
// that the player skips, so a reviewer sees where the recording stood still.
export function IdleHatch({ idle, from, to }: { idle: readonly T.MediaSpan[]; from: number; to: number }) {
  const span = to - from;
  if (!(span > 0)) return null;
  return (
    <>
      {idle
        .filter((s) => s.to > from && s.from < to)
        .map((s) => {
          const left = (Math.max(s.from, from) - from) / span;
          const width = (Math.min(s.to, to) - Math.max(s.from, from)) / span;
          return (
            <span
              key={`${s.from}-${s.to}`}
              className="pointer-events-none absolute inset-y-0 text-black/60"
              style={{ left: `${left * 100}%`, width: `${width * 100}%`, backgroundImage: 'repeating-linear-gradient(135deg, currentColor 0 2px, transparent 2px 4px)' }}
              data-review-idle-span
            />
          );
        })}
    </>
  );
}

// barHeight is a clip's bar, which its room leaves for it; barHeightOf, with
// its steps titled over it.
export const barHeight = 37;
export const barHeightOf = (marks: readonly { title: string }[] = []) => (marks.length > 1 && marks.some((m) => m.title) ? barHeight + 20 : barHeight);

// The zoom a piece of proof is shown at (lib/zoom.ts), kept by the proof
// (ReviewProof) for the bar's Fit, and shared by a pair's before and after so
// the switch shows the before at the same place and scale.
export interface Zooming {
  view: View;
  onView: (v: View) => void;
  onPort: (port: Size, pic: Size) => void;
}

// placeholderShape is the box a piece of proof whose size isn't known yet
// waits in: a window's 16:10, as large as fits.
export const placeholderShape: Size = { w: 1600, h: 1000 };

// usePicSize is a screenshot's or a recording's size: as its file says once
// it has loaded, and as recorded until then. The file wins: a phone recording
// can be stored landscape and play portrait, rotated. Unknown (undefined)
// while a piece recorded without a size loads, which the stage shows as a
// placeholder rather than guess a shape and stretch it to it.
export function usePicSize(item: T.MediaItem | undefined): Size | undefined {
  const known = item && sizeOf(item.meta);
  const [loaded, setLoaded] = useState<{ url: string; size: Size }>();
  const url = item ? mediaUrl(item) : '';
  const kind = item?.kind;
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
