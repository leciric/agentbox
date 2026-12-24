// The order of what's ready to review (internal/daemon/revieworder.go): the
// switch between riskiest and newest first, which the daemon keeps for every
// client, and why an item ranks where it does. The Work page's To review, the
// review, the panel's agents and the phone's web app show them.
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { ArrowDownWideNarrow, ShieldAlert, ShieldCheck } from 'lucide-react';
import { toast } from 'sonner';
import * as T from '../../shared/api';
import { otherOrder, riskStandsOut, riskText } from '../../shared/reviewRisk';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { refreshInbox } from '../lib/inboxPages';
import { cn, errorMessage } from '../lib/utils';

// ReviewOrderSwitch shows the order the list is in, and switches to the other.
// A list from a daemon too old to say its order has no switch.
export function ReviewOrderSwitch({ order, className }: { order?: string; className?: string }) {
  const t = useT();
  const queryClient = useQueryClient();
  const change = useMutation({
    mutationFn: api.setReviewOrder,
    onError: (err) => toast.error(t('review.order.failed', { error: errorMessage(err) })),
    onSettled: () => refreshInbox(queryClient),
  });
  if (!order) return null;
  const byRisk = (change.isPending ? change.variables : order) === T.ReviewByRisk;
  return (
    <button
      type="button"
      disabled={change.isPending}
      onClick={() => change.mutate(otherOrder(order))}
      title={t(byRisk ? 'review.order.toNewest' : 'review.order.toRisk')}
      className={cn('inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-ui font-medium text-subtle transition hover:bg-surface-raised hover:text-primary', className)}
      data-review-order={byRisk ? T.ReviewByRisk : T.ReviewNewest}
    >
      <ArrowDownWideNarrow className="size-3.5 shrink-0" />
      {t(byRisk ? 'review.order.risk' : 'review.order.newest')}
    </button>
  );
}

// RiskReason is why an item ranks where it does: its weightiest reasons, all
// of them when pointed at. It wraps rather than cut one off: the last may be
// what the reviewer found, or what isn't known.
export function RiskReason({ risk, className }: { risk?: T.ReviewRisk; className?: string }) {
  const t = useT();
  const text = riskText(t, risk);
  if (!text) return null;
  const Icon = riskStandsOut(risk) ? ShieldAlert : ShieldCheck;
  return (
    <span className={cn('flex min-w-0 max-w-full items-start gap-1', riskStandsOut(risk) ? 'text-amber-300' : 'text-subtle', className)} title={t('review.risk.hint', { why: riskText(t, risk, true) })} data-review-risk={risk?.score}>
      <Icon aria-hidden className="mt-[0.15em] size-3 shrink-0" />
      <span className="min-w-0 break-words">{text}</span>
    </span>
  );
}
