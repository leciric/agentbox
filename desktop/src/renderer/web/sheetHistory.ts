// A bottom sheet (web/PhoneSheet.tsx) in the phone's history, so the back
// gesture closes it instead of leaving the screen under it. Opening one
// pushes an entry of the same address, marked; going back takes it off and
// closes the sheet, and closing the sheet any other way takes it off too.
//
// history.back() answers later (popstate), and what is chosen in a sheet
// often moves to another screen at once: after runs a move once no sheet's
// entry is on top, or the move would land on it and then be undone.
type Hist = Pick<History, 'state' | 'pushState' | 'back'>;
type Events = { addEventListener: (type: 'popstate', fn: () => void) => void; removeEventListener: (type: 'popstate', fn: () => void) => void };

export type SheetHistory = {
  // open puts a sheet on the history, with what a back does; the answer
  // takes it off again, for a sheet closed some other way.
  open: (onBack: () => void) => () => void;
  after: (move: () => void) => void;
};

export function sheetHistory(history: Hist, events: Events): SheetHistory {
  let popping = false;
  let waiting: (() => void)[] = [];
  const onTop = () => !!(history.state as { sheet?: boolean } | null)?.sheet;
  const pop = () => {
    if (popping || !onTop()) return;
    popping = true;
    const done = () => {
      events.removeEventListener('popstate', done);
      popping = false;
      const moves = waiting;
      waiting = [];
      for (const move of moves) move();
    };
    events.addEventListener('popstate', done);
    history.back();
  };
  const after = (move: () => void) => {
    if (!popping && !onTop()) return move();
    waiting.push(move);
    pop();
  };
  const open = (onBack: () => void) => {
    let state: 'waiting' | 'open' | 'closed' = 'waiting';
    const onPop = () => {
      if (onTop()) return;
      close();
      onBack();
    };
    const close = () => {
      state = 'closed';
      events.removeEventListener('popstate', onPop);
    };
    after(() => {
      if (state === 'closed') return;
      state = 'open';
      history.pushState({ ...(history.state as object | null), sheet: true }, '');
      events.addEventListener('popstate', onPop);
    });
    return () => {
      const was = state;
      close();
      if (was === 'open') pop();
    };
  };
  return { open, after };
}

let shared: SheetHistory | undefined;
// sheets is this page's.
export const sheets = (): SheetHistory => (shared ??= sheetHistory(history, window as unknown as Events));
