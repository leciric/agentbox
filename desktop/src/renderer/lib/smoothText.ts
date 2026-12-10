// How a streaming message is shown: revealed a little each frame rather than
// in the daemon's 50ms batches (revealStep, used by useSmoothText), and parsed
// a block at a time so a long message doesn't re-parse what has already
// finished (splitBlocks, used by Markdown).

// While the message streams, what has arrived but isn't shown yet drains in
// about drainMs: the reveal keeps the pace the text arrives at and stays
// about that far behind it, whatever the pace. Never slower than minRate
// characters a second, so the end of a burst doesn't crawl. Once the message
// has ended, the rest is caught up in about finishMs: fast, but not snapped
// in mid-sentence.
export const drainMs = 250;
export const finishMs = 120;
export const minRate = 90; // characters a second

// revealStep is how much of text to show dt milliseconds after shown, the
// length shown until now, cut so a word isn't broken (cutAt). streaming is
// whether more is coming. A long frame (a hidden window, a busy main thread)
// catches up all the way.
export function revealStep(text: string, shown: number, dt: number, streaming: boolean): number {
  const target = text.length;
  if (shown >= target) return target;
  const backlog = target - shown;
  const step = Math.max(1, (minRate * dt) / 1000, (backlog * dt) / (streaming ? drainMs : finishMs));
  return cutAt(text, Math.min(target, Math.ceil(shown + step)), streaming ? shown : undefined);
}

// cutAt moves at forward to the end of the word it falls in, when that is
// near, and otherwise to the end of the character (grapheme) it falls in:
// never half an emoji or a letter without its accent. Given after (text is
// still arriving, and the word at its end may not be whole), a word running
// to the end of text is held back to the last word end past after, if any.
export function cutAt(text: string, at: number, after?: number): number {
  if (at <= 0) return 0;
  at = Math.min(at, text.length);
  if (/\s/.test(text[at - 1])) return at;
  const space = text.slice(at, at + 16).search(/\s/);
  if (space >= 0) return at + space;
  if (after !== undefined && text.length - at < 16) {
    const back = text.slice(after, at).search(/\s\S*$/);
    if (back >= 0) return after + back;
  }
  if (at >= text.length) return text.length;
  const from = Math.max(0, at - 16);
  for (const { index, segment } of graphemes.segment(text.slice(from, at + 16))) {
    const end = from + index + segment.length;
    if (end >= at) return end;
  }
  return at;
}

const graphemes = new Intl.Segmenter(undefined, { granularity: 'grapheme' });

// splitBlocks splits markdown into its finished top-level blocks and the one
// still growing at its end (the last element), so each finished one is parsed
// once. A block ends at a blank line outside a code fence, unless what
// follows would join it: an indented line (a list item's or a code block's
// continuation), or a list's next item. Text with reference links or
// footnotes, whose definitions may be in another block, stays whole. Joining
// the blocks gives back the text.
export function splitBlocks(text: string): string[] {
  if (/^ {0,3}\[[^\]]+\]:/m.test(text)) return [text];
  const blocks: string[] = [];
  let start = 0;
  let fence: { char: string; size: number } | null = null;
  let blank = false;
  let inList = false; // the last line with text was a list's
  let at = 0;
  for (const line of text.split('\n')) {
    const m = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(line);
    if (m && !fence) {
      if (blank && at > start && !/^\s/.test(line)) blocks.push(text.slice(start, (start = at)));
      fence = { char: m[1][0], size: m[1].length };
    } else if (m && fence && m[1][0] === fence.char && m[1].length >= fence.size && !m[2].trim()) fence = null;
    else if (!fence && blank && line.trim() && at > start && !/^\s/.test(line) && !(inList && listItem.test(line))) blocks.push(text.slice(start, (start = at)));
    if (!fence) blank = !line.trim();
    if (!fence && line.trim()) inList = listItem.test(line) || (inList && /^\s/.test(line));
    at += line.length + 1;
  }
  blocks.push(text.slice(start));
  return blocks;
}

const listItem = /^ {0,3}([-+*]|\d{1,9}[.)])(\s|$)/;
