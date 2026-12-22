// The chat that was on screen when the app was put away. Android ends an app
// in the background when it needs the memory, and the app then starts on its
// list: coming back within a while opens the chat again over it, as if it had
// stayed.
export interface LastChat {
  ref: string;
  // When it was last on screen (ms).
  at: number;
}

export const backWithin = 60 * 60_000;

export function decodeLastChat(v: unknown): LastChat | undefined {
  const o = (typeof v === 'object' && v !== null ? v : {}) as Partial<LastChat>;
  return typeof o.ref === 'string' && o.ref && typeof o.at === 'number' ? { ref: o.ref, at: o.at } : undefined;
}

// reopens is the chat to open at start, if any: not one left long ago, nor
// over what a notification or a link opened.
export const reopens = (last: LastChat | undefined, path: string, now: number): string | undefined => (last && path === '/' && now - last.at >= 0 && now - last.at < backWithin ? last.ref : undefined);

// The chat on screen, or under the screen opened over it: ChatScreen says so,
// since a project's chat may show another of its sessions than its link's.
let shown: string | undefined;
export const shownChat = (): string | undefined => shown;
export function showChat(ref: string): void {
  shown = ref;
}
export function hideChat(ref: string): void {
  if (shown === ref) shown = undefined;
}
