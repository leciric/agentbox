// The endless animations (what works, spins or blinks) move at 20 frames a
// second, by one clock. Left to the browser, a single one, however small, has
// the whole window drawn at the display's refresh rate for as long as it shows,
// 165 times a second on some displays.
//
// Each is still a CSS animation: it is paused when it starts, and the clock
// moves its time on. One that ends is left alone.

const frame = 1000 / 20;

const moving = new Set<Animation>();
let timer: ReturnType<typeof setInterval> | undefined;
let last = 0;

const heldStill = () => document.documentElement.hasAttribute('data-blurred');

// tick moves every animation on by the time since the last one, together, so
// those that move as one still do.
function tick(): void {
  if (heldStill() || moving.size === 0) {
    clearInterval(timer);
    timer = undefined;
    return;
  }
  const now = performance.now();
  const passed = now - last;
  last = now;
  // All are read before any is moved: reading one after moving another has the
  // page work out its styles again, once for each.
  const to = new Map<Animation, number>();
  for (const animation of moving) {
    const target = (animation.effect as KeyframeEffect | null)?.target;
    // Its element is gone, or its style no longer names it.
    if (animation.playState === 'idle' || !target?.isConnected) moving.delete(animation);
    // A card off screen (styles.css, .ab-monitor[data-paused]).
    else if (!target.closest('[data-paused]')) to.set(animation, Number(animation.currentTime ?? 0) + passed);
  }
  for (const [animation, time] of to) animation.currentTime = time;
}

function run(): void {
  if (timer !== undefined || heldStill() || moving.size === 0) return;
  last = performance.now();
  timer = setInterval(tick, frame);
}

function take(animations: Animation[]): void {
  for (const animation of animations) {
    if (moving.has(animation) || animation.effect?.getComputedTiming().iterations !== Infinity) continue;
    animation.pause();
    moving.add(animation);
  }
  run();
}

// slowDecorations takes over the endless animations there are and those that
// start later. Called after main.tsx's own focus listener, which says whether
// the window is looked at.
export function slowDecorations(): void {
  document.addEventListener('animationstart', (event) => take((event.target as Element).getAnimations({ subtree: event.pseudoElement !== '' })), true);
  addEventListener('focus', run);
  take(document.getAnimations());
}
