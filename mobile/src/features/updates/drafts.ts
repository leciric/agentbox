// What is typed in a chat's composer, kept across the restart an update
// makes: written just before it, and handed back once to the same chat.
import { useEffect, useRef, useState } from 'react';
import { keep, kept } from './kept.ts';

const typed = new Map<string, string>();

export async function saveDrafts(): Promise<void> {
  // Those not opened again since the last restart are still waiting.
  const drafts = { ...kept().drafts, ...Object.fromEntries(typed) };
  for (const ref of Object.keys(drafts)) if (!drafts[ref]?.trim()) delete drafts[ref];
  await keep({ drafts: Object.keys(drafts).length ? drafts : undefined });
}

function take(ref: string): string {
  const { [ref]: text, ...rest } = kept().drafts ?? {};
  if (text === undefined) return '';
  void keep({ drafts: Object.keys(rest).length ? rest : undefined });
  return text;
}

// useDraft is useState('') for a chat's composer, whose text a restart keeps.
export function useDraft(ref: string): [string, (next: string) => void] {
  const [text, setText] = useState(() => take(ref));
  const latest = useRef(text);
  latest.current = text;
  useEffect(() => {
    typed.set(ref, latest.current);
    return () => void typed.delete(ref);
  }, [ref]);
  useEffect(() => void typed.set(ref, text), [ref, text]);
  return [text, setText];
}
