// Which request goes first. Android's HTTP client opens five connections to
// a computer at most, and the event stream holds one. The first screen reads
// a few lists and then two to five things for each project: all sent at
// once they filled the other four, and a chat opened meanwhile waited behind
// every one of them, half a minute over a slow tunnel. So reads are sent from
// here, never more than the connections there are:
//
//   - a chat's messages at once, with a connection kept free for them;
//   - what a screen reads next, the latest asked first: the screen just
//     opened goes before the one under it;
//   - the background last, in order, and one at a time beside a chat's
//     messages, which it shares the connection's speed with.
export type Lane = 'chat' | 'screen' | 'background';

export interface Lanes {
  // run runs fn when its turn comes. One of the background's still waiting
  // with the same tag is the same read: it hasn't started, so it will see
  // what is new.
  run: <R>(lane: Lane, fn: () => Promise<R>, tag?: string) => Promise<R>;
  // promote runs now what waits with that tag: the user opened it.
  promote: (tag: string) => void;
  // idle says nothing runs or waits.
  idle: () => boolean;
}

// How many reads besides a chat's messages run at once: with nothing of the
// chats' under way, and beside it.
export const others = 3;
export const beside = 1;

interface Job {
  tag?: string;
  start: () => void;
  promise: Promise<unknown>;
}

export function lanes(): Lanes {
  const screen: Job[] = [];
  const background: Job[] = [];
  let chats = 0;
  let running = 0;
  const next = () => {
    while (running < others && screen.length > 0) screen.pop()!.start();
    while (running < (chats > 0 ? beside : others) && background.length > 0) background.shift()!.start();
  };
  const job = <R>(fn: () => Promise<R>, tag: string | undefined, before: () => void, after: () => void): Job => {
    let start = () => {};
    const promise = new Promise<R>((resolve, reject) => {
      start = () => {
        before();
        // A fn that throws rather than rejects is a failed read too.
        void (async () => fn())()
          .then(resolve, reject)
          .finally(() => {
            after();
            next();
          });
      };
    });
    return { tag, start, promise };
  };
  return {
    run: <R>(lane: Lane, fn: () => Promise<R>, tag?: string) => {
      const same = lane === 'background' && tag !== undefined ? background.find((j) => j.tag === tag) : undefined;
      if (same) return same.promise as Promise<R>;
      const j =
        lane === 'chat'
          ? job(fn, tag, () => chats++, () => chats--)
          : job(fn, tag, () => running++, () => running--);
      if (lane === 'chat') j.start();
      else {
        (lane === 'screen' ? screen : background).push(j);
        next();
      }
      return j.promise as Promise<R>;
    },
    promote: (tag) => {
      const i = background.findIndex((j) => j.tag === tag);
      if (i >= 0) background.splice(i, 1)[0].start();
    },
    idle: () => running === 0 && chats === 0 && screen.length === 0 && background.length === 0,
  };
}
