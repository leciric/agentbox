import assert from 'node:assert/strict';
import { test } from 'node:test';
import { keepPlace, placeOf } from './keepPlace.ts';

// A scroller at y 50 whose messages are 100 tall each.
function chat(ids: string[], scrollTop: number) {
  const box = {
    ids,
    scrollTop,
    get scrollHeight() {
      return box.ids.length * 100;
    },
    getBoundingClientRect: () => ({ top: 50 }) as DOMRect,
    querySelectorAll: () => box.ids.map((id, i) => ({ dataset: { chatId: id }, getBoundingClientRect: () => ({ top: 50 + i * 100 - box.scrollTop, bottom: 150 + i * 100 - box.scrollTop }) })),
  };
  return box as typeof box & Parameters<typeof placeOf>[0];
}
const topOf = (box: ReturnType<typeof chat>, id: string) => box.ids.indexOf(id) * 100 - box.scrollTop;

test('a page put in front leaves the message on screen where it was', () => {
  const box = chat(['c', 'd', 'e'], 130);
  const place = placeOf(box);
  box.ids = ['a', 'b', 'c', 'd', 'e'];
  keepPlace(box, place);
  assert.equal(topOf(box, 'd'), -30);
});

test('so does one put at the end at the same time', () => {
  const box = chat(['c', 'd', 'e'], 130);
  const place = placeOf(box);
  box.ids = ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h'];
  keepPlace(box, place);
  assert.equal(topOf(box, 'd'), -30);
});

test('without that message, the distance from the end is kept', () => {
  const box = chat(['c', 'd', 'e'], 130);
  const place = placeOf(box);
  box.ids = ['x', 'y', 'z', 'e'];
  keepPlace(box, place);
  assert.equal(box.scrollHeight - box.scrollTop, 170);
});
