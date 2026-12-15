// Pins on the review's stage (components/ReviewPins.tsx): the region a drag
// or a click marks on a picture, as fractions of it, and the numbers pins go
// by, the order Send back lists them in.
import type * as T from '../../shared/api';

// A box in pixels, from the stage's top left.
export interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}

// clickShare is how much of the picture a click's box takes, each way: a
// spot, with enough around it for the agent to see what it's in.
const clickShare = 0.12;

// pinRect is the region a drag from (x0, y0) to (x1, y1) marks on a picture
// at pic, cut to the picture; a drag of a few pixels is a click, and marks
// a box around its point. null when it's off the picture altogether.
export function pinRect(drag: { x0: number; y0: number; x1: number; y1: number }, pic: Box): T.CaseRect | null {
  if (pic.w <= 0 || pic.h <= 0) return null;
  const fx = (x: number) => (x - pic.x) / pic.w;
  const fy = (y: number) => (y - pic.y) / pic.h;
  const click = Math.abs(drag.x1 - drag.x0) < 6 && Math.abs(drag.y1 - drag.y0) < 6;
  let left: number, top: number, right: number, bottom: number;
  if (click) {
    const cx = fx(drag.x0);
    const cy = fy(drag.y0);
    if (cx < 0 || cx > 1 || cy < 0 || cy > 1) return null;
    // A square on screen, whatever the picture's shape.
    const half = (clickShare * Math.min(pic.w, pic.h)) / 2;
    left = cx - half / pic.w;
    right = cx + half / pic.w;
    top = cy - half / pic.h;
    bottom = cy + half / pic.h;
  } else {
    left = fx(Math.min(drag.x0, drag.x1));
    right = fx(Math.max(drag.x0, drag.x1));
    top = fy(Math.min(drag.y0, drag.y1));
    bottom = fy(Math.max(drag.y0, drag.y1));
  }
  const clamp = (v: number) => Math.min(1, Math.max(0, v));
  const x = clamp(left);
  const y = clamp(top);
  const w = clamp(right) - x;
  const h = clamp(bottom) - y;
  if (w <= 0.001 || h <= 0.001) return null;
  const round = (v: number) => Math.round(v * 10000) / 10000;
  return { x: round(x), y: round(y), w: round(Math.min(w, 1 - round(x))), h: round(Math.min(h, 1 - round(y))) };
}

// pinNumbers is each draft media note's number, 1 up, in the order they
// were written: as the pins are drawn and as Send back lists them.
export function pinNumbers(notes: readonly T.ReviewNote[]): Map<number, number> {
  const out = new Map<number, number>();
  for (const n of notes) if (n.status === 'draft' && n.target === 'media') out.set(n.id, out.size + 1);
  return out;
}
