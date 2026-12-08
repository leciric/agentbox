import { useEffect, useRef, useState } from 'react';
import { revealStep } from '../../lib/smoothText';

// useSmoothText is text as a streaming message shows it: revealed a few
// characters each frame towards what has arrived (revealStep), rather than in
// the daemon's batches. revealing is while it is behind, after the message
// has ended too, so the caller keeps treating it as streaming until then.
//
// A message that wasn't streaming when it was first shown, or what had
// already arrived when it was (a chat opened mid-answer), shows at once, as
// does everything under prefers-reduced-motion.
export function useSmoothText(text: string, streaming: boolean): { text: string; revealing: boolean } {
  const [shown, setShown] = useState(() => text.length);
  const latest = useRef({ text, streaming });
  latest.current = { text, streaming };
  // Text that isn't a continuation (an item replaced) isn't revealed again.
  const length = Math.min(shown, text.length);
  const at = useRef(length);
  at.current = length;
  const behind = length < text.length;

  // A loop runs while behind, reading what has arrived from latest. It stops
  // when it can't move on — a word still arriving, which waits for its end —
  // and starts again when more arrives or the message ends.
  useEffect(() => {
    if (!behind) return;
    if (reducedMotion()) {
      setShown(latest.current.text.length);
      return;
    }
    let frame = 0;
    let last = performance.now();
    const tick = (now: number) => {
      const { text, streaming } = latest.current;
      const next = revealStep(text, at.current, now - last, streaming);
      last = now;
      const moved = next !== at.current;
      at.current = next;
      setShown(next);
      if (moved && next < text.length) frame = requestAnimationFrame(tick);
    };
    frame = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(frame);
  }, [behind, text.length, streaming]);

  if (!behind) return { text, revealing: false };
  return { text: text.slice(0, length), revealing: true };
}

function reducedMotion(): boolean {
  return typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;
}
