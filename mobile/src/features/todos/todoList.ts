// What the Todos screen does to a project's list before the daemon answers:
// the same change shown at once (an optimistic update), then replaced by the
// list the daemon sends back or reads again (internal/daemon/todos.go).
import type * as T from '../../shared/api.ts';

// moved is the list's ids with one todo moved by steps (-1 up, +1 down),
// for PUT .../todos/order, which names every todo once; undefined when it
// can't move that way.
export function moved(list: readonly T.Todo[], id: string, by: number): string[] | undefined {
  const from = list.findIndex((t) => t.id === id);
  const to = from + by;
  if (from < 0 || by === 0 || to < 0 || to >= list.length) return undefined;
  const ids = list.map((t) => t.id);
  const [x] = ids.splice(from, 1);
  ids.splice(to, 0, x);
  return ids;
}

// inOrder is the list in ids' order, each renumbered from 1, as the daemon
// will have it; a todo ids doesn't name keeps its place at the end.
export function inOrder(list: readonly T.Todo[], ids: readonly string[]): T.Todo[] {
  const byId = new Map(list.map((t) => [t.id, t]));
  const out = ids.flatMap((id) => (byId.has(id) ? [byId.get(id)!] : []));
  for (const t of list) if (!ids.includes(t.id)) out.push(t);
  return out.map((t, i) => ({ ...t, position: i + 1 }));
}

// withDone is the list with one todo checked off or back on.
export const withDone = (list: readonly T.Todo[], id: string, done: boolean): T.Todo[] => list.map((t) => (t.id === id ? { ...t, done } : t));

// without is the list with one todo deleted, the rest renumbered.
export const without = (list: readonly T.Todo[], id: string): T.Todo[] => list.filter((t) => t.id !== id).map((t, i) => ({ ...t, position: i + 1 }));

// withAdded is the list with a todo the daemon made put at the end, once.
export const withAdded = (list: readonly T.Todo[], todo: T.Todo): T.Todo[] => (list.some((t) => t.id === todo.id) ? [...list] : [...list, todo]);

// openCount is how many are still to do.
export const openCount = (list: readonly T.Todo[]) => list.filter((t) => !t.done).length;
