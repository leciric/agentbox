import assert from 'node:assert/strict';
import { test } from 'node:test';
import { sheetHistory } from './sheetHistory.ts';

// A page's history whose back() answers when the test says so (settle), as a
// browser's does later.
function page() {
  const entries: unknown[] = [{ depth: 0 }, { depth: 1 }];
  let at = 1;
  let backs = 0;
  const listeners = new Set<() => void>();
  const history = {
    get state() {
      return entries[at];
    },
    pushState(state: unknown) {
      entries.splice(at + 1, Infinity, state);
      at++;
    },
    back() {
      backs++;
    },
  };
  const settle = () => {
    while (backs > 0) {
      backs--;
      at--;
      for (const fn of Array.from(listeners)) fn();
    }
  };
  const sheets = sheetHistory(history, { addEventListener: (_, fn) => void listeners.add(fn), removeEventListener: (_, fn) => void listeners.delete(fn) });
  return { sheets, history, settle, entries: () => entries.slice(0, at + 1), listeners };
}

test("the phone's back closes the sheet, and stays on the screen", () => {
  const { sheets, history, settle, entries, listeners } = page();
  let closed = 0;
  const off = sheets.open(() => closed++);
  assert.deepEqual(entries().at(-1), { depth: 1, sheet: true });
  history.back();
  settle();
  off();
  settle();
  assert.equal(closed, 1);
  assert.deepEqual(entries(), [{ depth: 0 }, { depth: 1 }]);
  assert.equal(listeners.size, 0);
});

test('a sheet closed another way takes its entry off, without closing twice', () => {
  const { sheets, settle, entries, listeners } = page();
  let closed = 0;
  sheets.open(() => closed++)();
  settle();
  assert.equal(closed, 0);
  assert.deepEqual(entries(), [{ depth: 0 }, { depth: 1 }]);
  assert.equal(listeners.size, 0);
});

test("a move chosen in a sheet waits for the sheet's entry to go", () => {
  const { sheets, history, settle, entries } = page();
  const off = sheets.open(() => {});
  sheets.after(() => history.pushState({ depth: 2 }));
  off();
  assert.equal(entries().length, 3, 'nothing moved yet');
  settle();
  assert.deepEqual(entries(), [{ depth: 0 }, { depth: 1 }, { depth: 2 }]);
});

test('with no sheet a move is made at once', () => {
  let moved = false;
  page().sheets.after(() => (moved = true));
  assert.ok(moved);
});

test('a sheet that opens as another closes waits, and keeps its own entry', () => {
  const { sheets, settle, entries } = page();
  let second = 0;
  sheets.open(() => {})();
  sheets.open(() => second++);
  settle();
  assert.equal(second, 0);
  assert.deepEqual(entries().at(-1), { depth: 1, sheet: true });
  assert.equal(entries().length, 3);
});
