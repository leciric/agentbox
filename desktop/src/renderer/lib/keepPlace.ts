// Where a chat's scroller is, kept across a page of older messages put in
// front of what you are reading (components/chat/ChatTab.tsx): the first
// message in view stays where it was. Its distance from the end does instead
// only when that message is gone, since a page can arrive at the end at the
// same time, as when a search result opens the chat.
export type Place = { row?: { id: string; top: number }; fromEnd: number };

type Box = Pick<HTMLElement, 'scrollTop' | 'scrollHeight' | 'getBoundingClientRect' | 'querySelectorAll'>;

const rowsOf = (box: Box) => [...box.querySelectorAll<HTMLElement>('[data-chat-id]')];

export function placeOf(box: Box): Place {
  const top = box.getBoundingClientRect().top;
  const row = rowsOf(box).find((r) => r.getBoundingClientRect().bottom > top);
  return { row: row && { id: row.dataset.chatId!, top: row.getBoundingClientRect().top - top }, fromEnd: box.scrollHeight - box.scrollTop };
}

export function keepPlace(box: Box, place: Place): void {
  const row = place.row && rowsOf(box).find((r) => r.dataset.chatId === place.row!.id);
  if (row) box.scrollTop += row.getBoundingClientRect().top - box.getBoundingClientRect().top - place.row!.top;
  else box.scrollTop = box.scrollHeight - place.fromEnd;
}
