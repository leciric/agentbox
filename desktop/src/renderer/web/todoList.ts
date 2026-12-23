// What the phone's to-dos tab (web/PhoneTodos.tsx) works out of a project's
// list. Pure, so it is tested without a page.
import type * as T from '../../shared/api.ts';

export const openTodos = (list: readonly T.Todo[]): T.Todo[] => list.filter((x) => !x.done);

// movedAmongOpen is the whole list, in its new order, with an open to-do
// moved past the one above (-1) or below (+1) it on screen, where the done
// ones between them aren't shown; undefined when there is none that way.
export function movedAmongOpen(list: readonly T.Todo[], id: string, by: -1 | 1): T.Todo[] | undefined {
  const open = openTodos(list);
  const at = open.findIndex((x) => x.id === id);
  const other = at < 0 ? undefined : open[at + by];
  if (!other) return undefined;
  const todo = open[at];
  return list.map((x, i) => ({ ...(x === todo ? other : x === other ? todo : x), position: i + 1 }));
}
