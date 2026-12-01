import { Maximize, Minus, Plus } from 'lucide-react';
import { useCallback, useContext, useEffect, useRef, useState } from 'react';
import { useT } from '../lib/i18n';
import { pinchView } from '../lib/pinch';
import { PhoneMode } from '../lib/useDictation';
import { Button } from './ui/button';
import { Tip } from './ui/tooltip';

const MAX_ACTUAL = 8; // the most it zooms in, as a multiple of the picture's own pixels
const STEP = 1.25;

type View = { scale: number; x: number; y: number };
const FIT: View = { scale: 1, x: 0, y: 0 };

// ZoomableImage shows a picture fitted to its box and lets the wheel, a pinch
// (a trackpad's, or two fingers'), double-click or a double tap, the buttons and
// + / − / 0 zoom it. `scale` is relative to the
// fitted size (1 = Fit); x and y are the pan in pixels from the centre.
export function ZoomableImage({ src, alt }: { src: string; alt: string }) {
  const t = useT();
  const box = useRef<HTMLDivElement>(null);
  const img = useRef<HTMLImageElement>(null);
  const [view, setView] = useState<View>(FIT);
  const [dragging, setDragging] = useState(false);
  const drag = useRef<{ x: number; y: number; from: View } | null>(null);
  // The fingers on the picture, each with where it went down and where it is;
  // the pinch two of them make (those two, by pointer ID), from its first
  // midpoint and distance; whether
  // this touch was a pinch, until the last finger leaves; and the last tap,
  // for a double tap. A finger that moved is no tap.
  const touches = useRef(new Map<number, { x0: number; y0: number; x: number; y: number }>());
  const pinch = useRef<{ ids: [number, number]; from: View; x: number; y: number; dist: number } | null>(null);
  const pinched = useRef(false);
  const lastTap = useRef<{ at: number; x: number; y: number } | null>(null);
  const phone = useContext(PhoneMode);
  const viewRef = useRef(view);
  viewRef.current = view;

  // Sizes the maths needs: the fitted picture (unaffected by the transform) and the box.
  const sizes = useCallback(() => {
    const b = box.current!;
    const i = img.current!;
    const fitW = i.offsetWidth || 1;
    return { bw: b.clientWidth, bh: b.clientHeight, fitW, fitH: i.offsetHeight || 1, ratio: fitW / (i.naturalWidth || fitW) };
  }, []);

  const clampTo = useCallback(
    (scale: number, x: number, y: number): View => {
      const { bw, bh, fitW, fitH, ratio } = sizes();
      const max = Math.max(MAX_ACTUAL / ratio, 2);
      const s = Math.min(max, Math.max(1, scale));
      const lx = Math.max(0, (fitW * s - bw) / 2);
      const ly = Math.max(0, (fitH * s - bh) / 2);
      return { scale: s, x: s === 1 ? 0 : Math.min(lx, Math.max(-lx, x)), y: s === 1 ? 0 : Math.min(ly, Math.max(-ly, y)) };
    },
    [sizes],
  );

  // zoomAt sets a new scale keeping the point under (px, py), in pixels from the box's centre, still.
  const zoomAt = useCallback(
    (scale: number, px: number, py: number) => {
      const v = viewRef.current;
      const k = Math.min(Math.max(scale, 1), 1e6) / v.scale;
      setView(clampTo(scale, px - (px - v.x) * k, py - (py - v.y) * k));
    },
    [clampTo],
  );

  const centre = useCallback((event: { clientX: number; clientY: number }) => {
    const r = box.current!.getBoundingClientRect();
    return { px: event.clientX - r.left - r.width / 2, py: event.clientY - r.top - r.height / 2 };
  }, []);

  // React's onWheel is passive, so the page would scroll: listen natively.
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const onWheel = (event: WheelEvent) => {
      event.preventDefault();
      const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? 400 : 1;
      const delta = Math.max(-100, Math.min(100, event.deltaY * unit));
      const { px, py } = centre(event);
      zoomAt(viewRef.current.scale * Math.exp(-delta * (event.ctrlKey ? 0.01 : 0.002)), px, py);
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  }, [centre, zoomAt]);

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement;
      if (event.metaKey || event.ctrlKey || event.altKey || target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'VIDEO') return;
      if (event.key === '+' || event.key === '=') zoomAt(viewRef.current.scale * STEP, 0, 0);
      else if (event.key === '-' || event.key === '_') zoomAt(viewRef.current.scale / STEP, 0, 0);
      else if (event.key === '0') setView(FIT);
      else return;
      event.preventDefault();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [zoomAt]);

  // fingers is two touches' midpoint, from the box's centre, and their distance.
  const fingers = (ids: [number, number]) => {
    const a = touches.current.get(ids[0])!;
    const b = touches.current.get(ids[1])!;
    const r = box.current!.getBoundingClientRect();
    return { x: (a.x + b.x) / 2 - r.left - r.width / 2, y: (a.y + b.y) / 2 - r.top - r.height / 2, dist: Math.hypot(a.x - b.x, a.y - b.y) || 1 };
  };

  // startPinch takes the first two fingers down as the pinch, from the view
  // as it is: when a third came and one of the two left, the next pair takes
  // over from there, so the picture doesn't jump.
  const startPinch = () => {
    const ids = [...touches.current.keys()].slice(0, 2) as [number, number];
    pinch.current = { ids, from: viewRef.current, ...fingers(ids) };
  };

  const toggle = (event: { clientX: number; clientY: number }) => {
    const { ratio } = sizes();
    const actual = 1 / ratio;
    const { px, py } = centre(event);
    if (view.scale > 1.001) setView(FIT);
    else zoomAt(actual > 1.001 ? actual : 2 * actual, px, py);
  };

  const percent = Math.round(view.scale * (img.current ? sizes().ratio : 1) * 100);

  return (
    <div className={`relative w-full select-none ${phone ? 'h-full self-stretch' : 'h-[70vh]'}`}>
      <div
        ref={box}
        className={`flex size-full items-center justify-center overflow-hidden ${dragging ? 'cursor-grabbing' : view.scale > 1 ? 'cursor-grab' : 'cursor-zoom-in'}`}
        style={{ touchAction: 'none' }}
        // A finger's double tap is told apart below, from its pointer events:
        // touch-action none leaves the browser none of its own.
        onDoubleClick={(event) => lastTap.current?.at !== -1 && toggle(event)}
        onPointerDown={(event) => {
          if (event.pointerType === 'touch') {
            touches.current.set(event.pointerId, { x0: event.clientX, y0: event.clientY, x: event.clientX, y: event.clientY });
            if (touches.current.size === 2) {
              startPinch();
              pinched.current = true;
              drag.current = null;
              return;
            }
          }
          if (event.button !== 0 || viewRef.current.scale <= 1 || pinch.current) return;
          event.currentTarget.setPointerCapture(event.pointerId);
          drag.current = { x: event.clientX, y: event.clientY, from: viewRef.current };
          setDragging(true);
        }}
        onPointerMove={(event) => {
          const f = touches.current.get(event.pointerId);
          if (f) {
            f.x = event.clientX;
            f.y = event.clientY;
          }
          const p = pinch.current;
          if (p) {
            // Only the pinch's own two fingers move it.
            if (!p.ids.includes(event.pointerId)) return;
            const v = pinchView(p.from, p, fingers(p.ids));
            setView(clampTo(v.scale, v.x, v.y));
            return;
          }
          const d = drag.current;
          if (d) setView(clampTo(d.from.scale, d.from.x + event.clientX - d.x, d.from.y + event.clientY - d.y));
        }}
        onPointerUp={(event) => {
          const f = touches.current.get(event.pointerId);
          touches.current.delete(event.pointerId);
          if (pinch.current?.ids.includes(event.pointerId)) {
            pinch.current = null;
            if (touches.current.size >= 2) startPinch();
          }
          drag.current = null;
          setDragging(false);
          if (event.pointerType !== 'touch') return;
          const wasPinch = pinched.current;
          if (touches.current.size === 0) pinched.current = false;
          if (wasPinch || !f || Math.hypot(event.clientX - f.x0, event.clientY - f.y0) > 10) return;
          // Two taps within 300 ms and 30 px toggle.
          const last = lastTap.current;
          if (last && last.at > 0 && event.timeStamp - last.at < 300 && Math.hypot(event.clientX - last.x, event.clientY - last.y) < 30) {
            lastTap.current = { at: -1, x: 0, y: 0 }; // the dblclick that follows is this one
            toggle(event);
            setTimeout(() => (lastTap.current = null), 400);
          } else {
            lastTap.current = { at: event.timeStamp, x: event.clientX, y: event.clientY };
          }
        }}
        onPointerCancel={(event) => {
          touches.current.delete(event.pointerId);
          if (pinch.current?.ids.includes(event.pointerId)) {
            pinch.current = null;
            if (touches.current.size >= 2) startPinch();
          }
          if (touches.current.size === 0) pinched.current = false;
          drag.current = null;
          setDragging(false);
        }}
      >
        <img
          ref={img}
          src={src}
          alt={alt}
          draggable={false}
          onLoad={() => setView((v) => ({ ...v }))}
          className="max-h-full max-w-full object-contain will-change-transform"
          style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${view.scale})` }}
        />
      </div>
      <div className="absolute bottom-3 right-3 flex items-center gap-0.5 rounded-lg border border-line bg-surface/90 p-0.5 shadow-pop backdrop-blur">
        <Tip label={t('agent.mediaTab.zoomOut')}>
          <Button size="icon-sm" variant="ghost" aria-label={t('agent.mediaTab.zoomOut')} disabled={view.scale <= 1} onClick={() => zoomAt(view.scale / STEP, 0, 0)}>
            <Minus />
          </Button>
        </Tip>
        <span className="w-11 text-center text-xs tabular-nums text-secondary">{percent}%</span>
        <Tip label={t('agent.mediaTab.zoomIn')}>
          <Button size="icon-sm" variant="ghost" aria-label={t('agent.mediaTab.zoomIn')} onClick={() => zoomAt(view.scale * STEP, 0, 0)}>
            <Plus />
          </Button>
        </Tip>
        <Tip label={t('agent.mediaTab.zoomFit')}>
          <Button size="sm" variant="ghost" aria-label={t('agent.mediaTab.zoomFit')} disabled={view.scale <= 1} onClick={() => setView(FIT)}>
            <Maximize />
            {t('agent.mediaTab.zoomFit')}
          </Button>
        </Tip>
      </div>
    </div>
  );
}
