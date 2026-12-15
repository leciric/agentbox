// What the page does when a part of the app it loads on demand can't be
// loaded: most often a hub upgraded while the page was open, whose new build
// names its scripts differently, so the old names are gone (a 404 since the
// hub's webApp). Loading the page again gets the new build's names. Once:
// a second failure soon after isn't fixed by a third load, and is shown.
const key = 'agentbox.reloadedForChunk';
const window_ = 60_000;

export function reloadOnce(storage: Pick<Storage, 'getItem' | 'setItem'>, reload: () => void, now = Date.now()): boolean {
  const last = Number(storage.getItem(key) ?? 0);
  if (last && now - last < window_) return false;
  storage.setItem(key, String(now));
  reload();
  return true;
}
