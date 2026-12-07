// Where a before/after pair changed (components/ReviewCompare.tsx's Change
// mode): the changed pixels gathered into a few boxes, and the view framed
// on them, so a pair opens on the change and not on the whole window around
// it, which hid a badge moved by a few pixels.
import { clamp, fitView, type Size, type View } from './zoom.ts';

// A box is a rectangle of the picture, in its own pixels.
export interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}

// gapCells is how far apart, in cells, two changed cells may be and still be
// one region: a line of text that changed is one box, not one per letter.
const gapCells = 2;
// mostRegions is how many the stage outlines; the rest are in the highlight.
const mostRegions = 8;

// regionsOf is the changed cells of a picture (cols × rows cells of size
// cell, 1 where a pixel in it changed) as boxes, largest first, clipped to
// the picture's width × height.
export function regionsOf(cells: Uint8Array, cols: number, rows: number, cell: number, width: number, height: number): Box[] {
  const seen = new Uint8Array(cells.length);
  const boxes: Box[] = [];
  for (let start = 0; start < cells.length; start++) {
    if (!cells[start] || seen[start]) continue;
    let [x0, y0, x1, y1] = [cols, rows, -1, -1];
    const queue = [start];
    seen[start] = 1;
    while (queue.length) {
      const i = queue.pop() as number;
      const cx = i % cols;
      const cy = Math.floor(i / cols);
      x0 = Math.min(x0, cx);
      y0 = Math.min(y0, cy);
      x1 = Math.max(x1, cx);
      y1 = Math.max(y1, cy);
      for (let dy = -gapCells; dy <= gapCells; dy++) {
        for (let dx = -gapCells; dx <= gapCells; dx++) {
          const nx = cx + dx;
          const ny = cy + dy;
          if (nx < 0 || ny < 0 || nx >= cols || ny >= rows) continue;
          const n = ny * cols + nx;
          if (cells[n] && !seen[n]) {
            seen[n] = 1;
            queue.push(n);
          }
        }
      }
    }
    const x = x0 * cell;
    const y = y0 * cell;
    boxes.push({ x, y, w: Math.min(width, (x1 + 1) * cell) - x, h: Math.min(height, (y1 + 1) * cell) - y });
  }
  return boxes.sort((a, b) => b.w * b.h - a.w * a.h).slice(0, mostRegions);
}

// union is the smallest box holding every one of boxes.
export function union(boxes: readonly Box[]): Box | undefined {
  if (!boxes.length) return undefined;
  const x = Math.min(...boxes.map((b) => b.x));
  const y = Math.min(...boxes.map((b) => b.y));
  return { x, y, w: Math.max(...boxes.map((b) => b.x + b.w)) - x, h: Math.max(...boxes.map((b) => b.y + b.h)) - y };
}

// frameOn is the view that shows box in the middle of port with room around
// it, so what changed is what fills the stage. A change that covers much of
// the picture, or that fitting already shows about as large, keeps 'fit';
// and it never zooms past twice the picture's pixels, where a few changed
// pixels would only be a blur.
export function frameOn(port: Size, pic: Size, box: Box): View {
  if (port.w <= 0 || port.h <= 0) return 'fit';
  const pad = (n: number) => Math.max(48, n * 0.6);
  const w = Math.min(pic.w, box.w + 2 * pad(box.w));
  const h = Math.min(pic.h, box.h + 2 * pad(box.h));
  if (w * h >= pic.w * pic.h * 0.5) return 'fit';
  const fitted = fitView(port, pic);
  const scale = Math.min(2, Math.max(fitted.scale, Math.min(port.w / w, port.h / h)));
  const centred = clamp({ scale, cx: box.x + box.w / 2, cy: box.y + box.h / 2 }, port, pic);
  if (scale >= fitted.scale * 1.2) return centred;
  // Not worth zooming: fitted, unless fitting shows another part of a tall
  // (or wide) picture than the change, which is then brought into view.
  const half = { w: port.w / 2 / fitted.scale, h: port.h / 2 / fitted.scale };
  const inView = box.x >= fitted.cx - half.w && box.x + box.w <= fitted.cx + half.w && box.y >= fitted.cy - half.h && box.y + box.h <= fitted.cy + half.h;
  return inView ? 'fit' : centred;
}
