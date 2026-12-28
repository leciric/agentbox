// Answers that come a line at a time (GET /v1/overview), apart from what
// imports electron.

// lineReader hands on the whole lines of what it is fed, as they are complete:
// a chunk may end inside one, or inside a character of one.
export function lineReader(onLines: (lines: string[]) => void): (chunk: Buffer) => void {
  let rest: Buffer[] = [];
  return (chunk) => {
    const end = chunk.lastIndexOf(0x0a);
    if (end < 0) {
      rest.push(chunk);
      return;
    }
    const whole = Buffer.concat([...rest, chunk.subarray(0, end)]).toString('utf8');
    rest = [chunk.subarray(end + 1)];
    const lines = whole.split('\n').filter((line) => line !== '');
    if (lines.length > 0) onLines(lines);
  };
}

type OnLines = (lines: string[]) => void;

// SharedLines has windows that ask for the same thing while it is on its way
// share one answer, as they share a read's (windows.ts): one that comes later
// gets the lines so far, then the rest.
export class SharedLines<End> {
  private readonly running = new Map<string, { lines: string[]; readers: Set<OnLines>; end: Promise<End> }>();

  read(key: string, onLines: OnLines, ask: (onLines: OnLines) => Promise<End>): Promise<End> {
    const known = this.running.get(key);
    if (known) {
      if (known.lines.length > 0) onLines([...known.lines]);
      known.readers.add(onLines);
      return known.end;
    }
    const lines: string[] = [];
    const readers = new Set([onLines]);
    const end = ask((more) => {
      lines.push(...more);
      for (const reader of readers) reader(more);
    });
    const entry = { lines, readers, end };
    this.running.set(key, entry);
    const over = () => {
      if (this.running.get(key) === entry) this.running.delete(key);
    };
    end.then(over, over);
    return end;
  }

  // clear has the next to ask start anew: something changed since those
  // running were asked. Who reads one goes on.
  clear(): void {
    this.running.clear();
  }
}
