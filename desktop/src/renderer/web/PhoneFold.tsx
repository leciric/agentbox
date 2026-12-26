import { ChevronRight } from 'lucide-react';
import type { ReactNode } from 'react';
import { useT } from '../lib/i18n';
import { cn } from '../lib/utils';

// Fold is a header that folds what is under it with a tap, and says what is
// in it while it is folded.
export function Fold({ name, icon, folded, summary, onToggle, ...rest }: { name: string; icon?: ReactNode; folded: boolean; summary: string; onToggle: () => void } & Record<`data-${string}`, string | undefined>) {
  const t = useT();
  return (
    <button
      type="button"
      aria-expanded={!folded}
      aria-label={t(folded ? 'web.phone.expand' : 'web.phone.collapse', { name })}
      onClick={onToggle}
      className="flex min-h-11 w-full min-w-0 items-center gap-1.5 rounded-lg px-2 text-left active:bg-surface-raised"
      {...rest}
    >
      <ChevronRight className={cn('size-3.5 shrink-0 text-subtle transition-transform', !folded && 'rotate-90')} />
      {icon}
      <span className="min-w-0 truncate text-caption font-medium text-subtle">{name}</span>
      {folded && <span className="min-w-0 flex-1 truncate text-right text-caption text-faint">{summary}</span>}
    </button>
  );
}
