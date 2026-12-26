import { Check, Star } from 'lucide-react';
import type { ReactNode } from 'react';
import { cn } from '../lib/utils';

// ChoiceChip is one thing a profile or a project may use, an account or a
// place: a tick allows it, and the star makes it the one new agents start on.
// onToggle is absent for the last one ticked, which has to stay.
export function ChoiceChip({
  id,
  name,
  on,
  isDefault,
  allowLabel,
  defaultLabel,
  defaultTip,
  lastOne,
  onToggle,
  onDefault,
  children,
}: {
  id: string;
  name: string;
  on: boolean;
  isDefault: boolean;
  allowLabel: string;
  defaultLabel: string;
  defaultTip: string;
  lastOne: string;
  onToggle?: () => void;
  onDefault: () => void;
  children?: ReactNode;
}) {
  return (
    <div className={cn('flex min-w-0 max-w-full items-center gap-0.5 rounded-lg border py-0.5 pl-0.5 pr-2', on ? 'border-line bg-surface-raised' : 'border-line-faint')} data-account-chip={id}>
      <button
        type="button"
        aria-pressed={on}
        aria-label={allowLabel}
        title={onToggle ? undefined : lastOne}
        disabled={!onToggle}
        onClick={onToggle}
        data-allow={id}
        className={cn(
          'flex size-6 shrink-0 items-center justify-center rounded-md border border-line text-muted transition hover:bg-surface disabled:cursor-default disabled:opacity-60',
          on && 'border-transparent bg-surface-strong text-title',
        )}
      >
        {on && <Check className="size-3.5" />}
      </button>
      <button
        type="button"
        role="radio"
        aria-checked={isDefault}
        aria-label={defaultLabel}
        title={defaultTip}
        disabled={!on || isDefault}
        onClick={onDefault}
        data-default={id}
        className={cn(
          'flex size-6 shrink-0 items-center justify-center rounded-md text-faint transition hover:bg-surface hover:text-secondary disabled:cursor-default',
          !on && 'invisible',
          isDefault && 'text-brand-400',
        )}
      >
        <Star className={cn('size-3.5', isDefault && 'fill-current')} />
      </button>
      <span className="min-w-0 truncate font-mono text-ui text-secondary">{name}</span>
      {children}
    </div>
  );
}
