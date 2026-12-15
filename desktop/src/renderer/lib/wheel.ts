// What a wheel event over a row that scrolls sideways should do. The row is
// only meant to move on a deliberate horizontal gesture (trackpad deltaX, or
// shift+wheel, which the browser reports as deltaX); a vertical scroll that
// passes over it belongs to whatever scrolls vertically behind it.
export type WheelIntent = 'sideways' | 'vertical';

export function wheelIntent(event: { deltaX: number; deltaY: number; shiftKey?: boolean }): WheelIntent {
  if (event.shiftKey) return 'sideways';
  return Math.abs(event.deltaX) > Math.abs(event.deltaY) ? 'sideways' : 'vertical';
}

// verticalParent is the nearest ancestor that can scroll up and down, or null.
export function verticalParent(el: HTMLElement): HTMLElement | null {
  for (let p = el.parentElement; p; p = p.parentElement) {
    const overflow = getComputedStyle(p).overflowY;
    if ((overflow === 'auto' || overflow === 'scroll') && p.scrollHeight > p.clientHeight) return p;
  }
  return null;
}

// keepWheelVertical stops a row's native sideways scroll on a vertical wheel
// and hands the scroll to the nearest vertical scroller (or drops it). A
// sideways gesture is left alone. It returns the cleanup.
export function keepWheelVertical(el: HTMLElement): () => void {
  const onWheel = (event: WheelEvent) => {
    if (wheelIntent(event) === 'sideways') return;
    event.preventDefault();
    verticalParent(el)?.scrollBy({ top: event.deltaY });
  };
  el.addEventListener('wheel', onWheel, { passive: false });
  return () => el.removeEventListener('wheel', onWheel);
}
