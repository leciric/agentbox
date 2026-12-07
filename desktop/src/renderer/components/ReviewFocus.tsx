import { useLayoutEffect, useRef, useState } from 'react';
import type * as T from '../../shared/api';
import { useT } from '../lib/i18n';
import type { Box } from '../lib/pins';

// FocusLayer outlines the part of a picture the agent said shows its claim
// (`agentbox media screenshot --claim <id> --focus <selector>`, L1 of the
// Case Review): the element's box, measured in the browser as the picture
// was taken, as fractions of the picture. Like the pins (ReviewPins.tsx), it
// finds the picture by its data-review-picture and reads where it is on
// screen each frame, so it follows zoom and pan without knowing them.
export function FocusLayer({ id, rect }: { id: string; rect: T.CaseRect }) {
  const t = useT();
  const layer = useRef<HTMLDivElement>(null);
  const [pic, setPic] = useState<Box>();

  useLayoutEffect(() => {
    let frame = 0;
    const measure = () => {
      const el = layer.current;
      const p = el?.parentElement?.querySelector<HTMLElement>(`[data-review-picture="${id}"]`);
      if (el && p) {
        const a = el.getBoundingClientRect();
        const b = p.getBoundingClientRect();
        const next = { x: b.left - a.left, y: b.top - a.top, w: b.width, h: b.height };
        setPic((was) => (was && Math.abs(was.x - next.x) + Math.abs(was.y - next.y) + Math.abs(was.w - next.w) + Math.abs(was.h - next.h) < 0.5 ? was : next));
      }
      frame = requestAnimationFrame(measure);
    };
    measure();
    return () => cancelAnimationFrame(frame);
  }, [id]);

  const style = pic && { left: pic.x + rect.x * pic.w, top: pic.y + rect.y * pic.h, width: rect.w * pic.w, height: rect.h * pic.h };
  return (
    <div ref={layer} className="pointer-events-none absolute inset-0 z-[5] overflow-hidden" data-review-focus={id}>
      {style && (
        <>
          <span className="absolute rounded-sm border-2 border-brand-400 shadow-[0_0_0_1px_rgba(0,0,0,0.5)]" style={style} data-review-focus-box />
          {/* Kept on the stage when the box runs off it (a pair opens framed on its change). */}
          <span
            className="absolute whitespace-nowrap rounded bg-brand-500 px-1.5 py-0.5 text-caption font-medium text-white"
            style={{ left: Math.max(4, style.left), top: style.top >= 26 ? style.top - 24 : Math.max(4, style.top + style.height + 4) }}
          >
            {t('review.focus.label')}
          </span>
        </>
      )}
    </div>
  );
}
