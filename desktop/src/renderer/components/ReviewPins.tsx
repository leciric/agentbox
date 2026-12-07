import { useLayoutEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from 'react';
import type * as T from '../../shared/api';
import { useT } from '../lib/i18n';
import { pinNumbers, pinRect, type Box } from '../lib/pins';
import { NoteBox, useReviewNotesContext } from './ReviewNotes';
import { clock } from './ReviewZoom';

// Pins on the stage (M3 of the Case Review): a note on a spot in a
// screenshot, a pair's after or a frame of a recording. While pinning (A, or
// the stage bar's Pin), a drag over the picture draws the region and a click
// drops a box around the point; the note's box opens under it. A recording
// pauses and the pin keeps its moment. Drafts on the picture on stage are
// drawn over it, numbered as Send back lists them, and the daemon crops each
// region for the agent when they're sent (internal/daemon/reviewnotes.go).
// The layer finds the picture by its data-review-picture and reads where it
// is on screen each frame, so it follows zoom and pan without knowing them.

export interface PinTarget {
  id: string;
  kind: 'screenshot' | 'recording';
}

export function PinLayer({ target, pinning, onDone }: { target: PinTarget; pinning: boolean; onDone: () => void }) {
  const t = useT();
  const notes = useReviewNotesContext();
  const layer = useRef<HTMLDivElement>(null);
  // pic is where the picture is in the layer, in pixels.
  const [pic, setPic] = useState<Box>();
  const [time, setTime] = useState(0);
  const [drag, setDrag] = useState<{ x0: number; y0: number; x1: number; y1: number }>();
  const [draft, setDraft] = useState<{ rect: T.CaseRect; at?: number }>();
  const all = notes?.notes ?? [];
  const numbers = pinNumbers(all);
  const video = () => layer.current?.parentElement?.querySelector<HTMLVideoElement>(`video[data-review-picture="${target.id}"]`) ?? null;
  const shown = all.filter((n) => n.status === 'draft' && n.target === 'media' && n.media === target.id && n.rect && (target.kind !== 'recording' || n.at === undefined || n.at === null || Math.abs(n.at - time) < 1.5));
  const live = pinning || shown.length > 0 || !!draft;

  useLayoutEffect(() => {
    if (!live) return;
    let frame = 0;
    const measure = () => {
      const el = layer.current;
      const p = el?.parentElement?.querySelector<HTMLElement>(`[data-review-picture="${target.id}"]`);
      if (el && p) {
        const a = el.getBoundingClientRect();
        const b = p.getBoundingClientRect();
        const next = { x: b.left - a.left, y: b.top - a.top, w: b.width, h: b.height };
        setPic((was) => (was && Math.abs(was.x - next.x) + Math.abs(was.y - next.y) + Math.abs(was.w - next.w) + Math.abs(was.h - next.h) < 0.5 ? was : next));
      }
      const v = video();
      if (v) setTime((was) => (Math.abs(was - v.currentTime) < 0.2 ? was : v.currentTime));
      frame = requestAnimationFrame(measure);
    };
    measure();
    return () => cancelAnimationFrame(frame);
    // The picture is found again whenever what's on stage changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [live, target.id]);

  // A recording stops where the pin goes, so its moment is the one seen.
  useLayoutEffect(() => {
    if (pinning) video()?.pause();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pinning]);

  if (!notes || !live) return null;
  const local = (e: ReactPointerEvent) => {
    const a = layer.current!.getBoundingClientRect();
    return { x: e.clientX - a.left, y: e.clientY - a.top };
  };
  const finish = (rect: T.CaseRect | null) => {
    setDrag(undefined);
    if (!rect) return;
    const v = video();
    setDraft({ rect, at: target.kind === 'recording' && v ? Math.round(v.currentTime * 10) / 10 : undefined });
  };
  const box = (r: T.CaseRect) => pic && { left: pic.x + r.x * pic.w, top: pic.y + r.y * pic.h, width: r.w * pic.w, height: r.h * pic.h };
  const draftBox = draft && box(draft.rect);
  const dragBox = drag && { left: Math.min(drag.x0, drag.x1), top: Math.min(drag.y0, drag.y1), width: Math.abs(drag.x1 - drag.x0), height: Math.abs(drag.y1 - drag.y0) };

  return (
    <div ref={layer} className="pointer-events-none absolute inset-0 z-10" data-review-pins={target.id} data-review-pinning={pinning ? '' : undefined}>
      {pinning && !draft && (
        <div
          className="pointer-events-auto absolute inset-0 cursor-crosshair"
          onPointerDown={(e) => {
            if (e.button !== 0 || !pic) return;
            e.currentTarget.setPointerCapture(e.pointerId);
            const p = local(e);
            setDrag({ x0: p.x, y0: p.y, x1: p.x, y1: p.y });
          }}
          onPointerMove={(e) => {
            if (!drag) return;
            const p = local(e);
            setDrag({ ...drag, x1: p.x, y1: p.y });
          }}
          onPointerUp={() => drag && pic && finish(pinRect(drag, pic))}
          data-review-pin-surface
        >
          <span className="absolute left-1/2 top-3 -translate-x-1/2 rounded-md bg-black/75 px-2 py-1 text-caption text-white">{t('review.pins.how')}</span>
        </div>
      )}
      {shown.map((n) => {
        const b = n.rect && box(n.rect);
        return (
          b && (
            <span key={n.id} className="absolute rounded-sm border-2 border-amber-400 shadow-[0_0_0_1px_rgba(0,0,0,0.5)]" style={b} data-review-pin={n.id}>
              <span className="absolute -left-2.5 -top-2.5 grid size-5 place-items-center rounded-full bg-amber-400 text-caption font-semibold text-black">{numbers.get(n.id)}</span>
            </span>
          )
        );
      })}
      {dragBox && <span className="absolute rounded-sm border-2 border-dashed border-brand-300 bg-brand-400/10" style={dragBox} />}
      {draft && draftBox && (
        <>
          <span className="absolute rounded-sm border-2 border-brand-300 bg-brand-400/10" style={draftBox} data-review-pin-draft />
          <div className="pointer-events-auto absolute w-80 max-w-[calc(100%-1rem)]" style={{ left: Math.max(8, Math.min(draftBox.left, (layer.current?.clientWidth ?? 0) - 328)), top: Math.min(draftBox.top + draftBox.height + 8, Math.max(8, (layer.current?.clientHeight ?? 0) - 170)) }}>
            <NoteBox
              title={draft.at !== undefined ? t('review.pins.titleAt', { at: clock(draft.at) }) : t('review.pins.title')}
              saveLabel={t('review.notes.save')}
              onSave={(body) =>
                notes.addOn({ target: 'media', media: target.id, rect: draft.rect, at: draft.at }, body).then((ok) => {
                  if (ok) {
                    setDraft(undefined);
                    onDone();
                  }
                  return ok;
                })
              }
              onCancel={() => {
                setDraft(undefined);
                onDone();
              }}
            />
          </div>
        </>
      )}
    </div>
  );
}
