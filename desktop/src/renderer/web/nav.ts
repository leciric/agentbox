// How the phone's screens move, over the page's history (route.ts has the
// addresses).
import { useEffect, useRef, useState } from 'react';
import { parseRoute, routeHash, type Route } from './route.ts';
import { sheets } from './sheetHistory.ts';

// Nav is how a screen moves: open pushes a screen, so back (the arrow, or
// the phone's gesture) returns to the one it came from; swap replaces this
// one, as a tab and the switcher do, so back still goes where it would have;
// home is the list, by going back as far as the list when that's where we
// came from. Each history entry counts how deep it is, for that.
export type Nav = { open: (next: Route) => void; swap: (next: Route) => void; back: () => void; home: () => void };

const depth = () => (typeof history.state?.depth === 'number' ? (history.state.depth as number) : 0);

export function useRoute(): [Route, Nav] {
  const [route, setRoute] = useState(() => parseRoute(location.hash));
  // The depth of the entry on screen, for an entry that comes without one.
  const shown = useRef(0);
  useEffect(() => {
    // The bottom of the app's history is always the list, so back and "All
    // chats" end there: a page opened on a chat (a link, a bookmark) gets
    // the list put under it. A reload keeps its entries' depths.
    if (typeof history.state?.depth !== 'number') {
      const hash = location.hash;
      if (parseRoute(hash).kind === 'list') history.replaceState({ depth: 0 }, '', hash);
      else {
        history.replaceState({ depth: 0 }, '', routeHash({ kind: 'list' }));
        history.pushState({ depth: 1 }, '', hash);
      }
    }
    shown.current = depth();
    const onHash = () => {
      // A fragment typed or followed by hand is a screen pushed on this one.
      if (typeof history.state?.depth !== 'number') history.replaceState({ depth: shown.current + 1 }, '', location.hash);
      shown.current = depth();
      setRoute(parseRoute(location.hash));
    };
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, []);
  const list: Route = { kind: 'list' };
  // Each move waits for an open sheet's entry to go (sheetHistory.ts).
  const swapNow = (next: Route) => {
    history.replaceState(history.state, '', routeHash(next));
    setRoute(next);
  };
  const nav: Nav = {
    open: (next) =>
      sheets().after(() => {
        if (routeHash(next) === location.hash) return;
        history.pushState({ depth: depth() + 1 }, '', routeHash(next));
        shown.current = depth();
        setRoute(next);
      }),
    swap: (next) => sheets().after(() => swapNow(next)),
    back: () =>
      sheets().after(() => {
        if (depth() > 0) history.back();
        else swapNow(list);
      }),
    home: () =>
      sheets().after(() => {
        if (depth() > 0) history.go(-depth());
        else swapNow(list);
      }),
  };
  return [route, nav];
}
