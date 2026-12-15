import { GitCompare } from 'lucide-react';
import type * as T from '../../shared/api';
import { sideOf } from '../../shared/pairs';
import { useT } from '../lib/i18n';
import { cn } from '../lib/utils';

// isComparison is whether a media item is one half of a before/after pair
// (by its meta or by its name: shared/pairs.ts sideOf), so a list shows the
// badge for a half whose other half hasn't come yet too.
export const isComparison = (m: Pick<T.MediaItem, 'name' | 'meta'>): boolean => sideOf({ id: '', kind: 'screenshot', createdAt: '', ...m }) !== null;

// ComparisonBadge says an item is part of a before/after comparison: laid on
// a thumbnail's corner (`overlay`), or in a line of text.
export function ComparisonBadge({ overlay = false, className }: { overlay?: boolean; className?: string }) {
  const t = useT();
  return (
    <span
      className={cn(
        'inline-flex shrink-0 items-center gap-1 rounded-md px-1.5 text-micro font-medium leading-5',
        overlay ? 'absolute left-1.5 top-1.5 bg-scrim text-white' : 'border border-line-strong bg-surface-strong text-title',
        className,
      )}
      data-comparison-badge
    >
      <GitCompare className="size-3" aria-hidden />
      {t('review.comparison')}
    </span>
  );
}
