import { useState, type ReactNode } from 'react';
import { usePrefetchMedia, type MediaScope } from '../lib/mediaPages';

// MediaBench times a Media view from the click that opens it to what it
// paints first, for ?media=project|agent|all&bench=1 (scripts/media-bench.mjs
// drives it). Open mounts the view, Close unmounts it and keeps the query
// cache, so the second open is the app's reopen. Like the app's tabs, Open
// reads the view's first page when the pointer comes to it. What's painted comes from the
// browser's Element Timing: the cards' names are `elementtiming="media-card"`
// and their thumbnails `"media-thumb"` (components/media/MediaParts.tsx).

export interface MediaBenchRun {
  floor: number; // ms from the click to a bare line of text painted with it: this browser's own latency, which no view can beat
  frame: number; // ms from the click to the start of the frame that draws the first card: the page's own work, before raster
  content: number; // to the first card painted, raster included
  thumb: number; // to the first thumbnail painted
  thumbs: number; // to every thumbnail in the first screenful painted
  inView: number; // how many cards that screenful holds
  painted: number; // of their thumbnails, how many were painted
}

declare global {
  interface Window {
    mediaBench?: { ready: () => Promise<void>; measure: (settle: number) => Promise<MediaBenchRun> };
  }
}

interface ElementTiming extends PerformanceEntry {
  identifier: string;
  renderTime: number;
  loadTime: number;
  element: Element | null;
}

let clickedAt = 0;
let framedAt = 0;
// The first card's frame: when one is added, the next animation frame's start.
new MutationObserver(() => {
  if (framedAt || !clickedAt || !document.querySelector('[data-media]')) return;
  framedAt = -1;
  requestAnimationFrame((at) => (framedAt = at));
}).observe(document, { childList: true, subtree: true });
let entries: ElementTiming[] = [];
new PerformanceObserver((list) => {
  entries.push(...(list.getEntries() as ElementTiming[]));
}).observe({ type: 'element', buffered: false });

window.mediaBench = {
  // ready loads the app's fonts, which its shell has drawn text in long
  // before the Media view opens: left to the click, their loading was most
  // of what the bench timed, the cards' text staying blank until it came.
  ready: async () => {
    await Promise.all(['400 13px "Inter Variable"', '500 13px "Inter Variable"', '600 13px "Inter Variable"', '400 11px "JetBrains Mono Variable"'].map((f) => document.fonts.load(f)));
  },
  // measure waits settle ms after the click, then reads what was painted.
  measure: async (settle) => {
    await new Promise((r) => setTimeout(r, settle));
    const at = (e: ElementTiming) => (e.renderTime || e.loadTime) - clickedAt;
    const cards = entries.filter((e) => e.identifier === 'media-card');
    const thumbs = entries.filter((e) => e.identifier === 'media-thumb');
    const inView = [...document.querySelectorAll('[data-media]')].filter((el) => el.getBoundingClientRect().top < window.innerHeight);
    const painted = thumbs.filter((e) => e.element && inView.some((card) => card.contains(e.element)));
    // Cards whose kind has no picture (a note, a report) count as painted with their card.
    const pictured = inView.filter((card) => card.querySelector('img, [data-thumb]'));
    return {
      floor: Math.min(...entries.filter((e) => e.identifier === 'bench-probe').map(at)),
      frame: framedAt - clickedAt,
      content: Math.min(...cards.map(at)),
      thumb: Math.min(...thumbs.map(at)),
      thumbs: Math.max(...painted.map(at)),
      inView: pictured.length,
      painted: painted.length,
    };
  },
};

// scope is the view's, which the Open button reads ahead as the app's tabs
// do when the pointer comes to them (usePrefetchMedia).
export function MediaBench({ scope, children }: { scope: MediaScope; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const prefetch = usePrefetchMedia(scope);
  return (
    <div>
      <div style={{ display: 'flex', gap: 8, padding: 8 }}>
        <button
          data-bench-open
          {...prefetch}
          onClick={() => {
            entries = [];
            framedAt = 0;
            clickedAt = performance.now();
            setOpen(true);
          }}
        >
          Open Media
        </button>
        <button data-bench-close onClick={() => setOpen(false)}>
          Close
        </button>
      </div>
      {open && <div {...{ elementtiming: 'bench-probe' }}>Opened</div>}
      {open && children}
    </div>
  );
}
