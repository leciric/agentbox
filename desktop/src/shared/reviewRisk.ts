// Why work ready for review ranks where it does, in a few words ("changes CI
// files, no proof"), from the reasons the daemon gives (ReviewItem.risk,
// internal/daemon/reviewrisk.go). The CLI words them in internal/cli/reviewqueue.go.
import * as T from './api.ts';
import type { MessageKey } from './i18n/en-US.ts';
import { formatList } from './i18n/index.ts';

type Translate = (key: MessageKey, values?: Record<string, string | number>) => string;

// How many reasons a list shows: api.RiskShown, which keeps what isn't known
// among them.
const shown = 3;

const words: Record<string, MessageKey> = {
  [T.RiskCIFiles]: 'review.risk.ciFiles',
  [T.RiskHookFiles]: 'review.risk.hookFiles',
  [T.RiskAIToolFiles]: 'review.risk.aiToolFiles',
  [T.RiskEditorFiles]: 'review.risk.editorFiles',
  [T.RiskChecksFailing]: 'review.risk.checksFailing',
  [T.RiskChecksFlaky]: 'review.risk.checksFlaky',
  [T.RiskChecksPending]: 'review.risk.checksPending',
  [T.RiskProblems]: 'review.risk.problems',
  [T.RiskAdversarial]: 'review.risk.adversarial',
  [T.RiskFailedClaims]: 'review.risk.failedClaims',
  [T.RiskLarge]: 'review.risk.large',
  [T.RiskMedium]: 'review.risk.medium',
  [T.RiskNoProof]: 'review.risk.noProof',
  [T.RiskNoTests]: 'review.risk.noTests',
  [T.RiskNoMedia]: 'review.risk.noMedia',
  [T.RiskUnproven]: 'review.risk.unproven',
  [T.RiskClear]: 'review.risk.clear',
};

const unknowns: Record<string, MessageKey> = {
  [T.RiskOfFiles]: 'review.risk.of.files',
  [T.RiskOfSize]: 'review.risk.of.size',
  [T.RiskOfChecks]: 'review.risk.of.checks',
  [T.RiskOfProof]: 'review.risk.of.proof',
};

function reasonText(t: Translate, r: T.RiskReason): string {
  if (r.code === T.RiskUnknown) {
    const what = (r.unknown ?? []).flatMap((u) => (Object.hasOwn(unknowns, u) ? [t(unknowns[u])] : []));
    return what.length ? t('review.risk.unknown', { what: formatList(what) }) : '';
  }
  // A newer daemon's reason this app has no words for is left out.
  return Object.hasOwn(words, r.code) ? t(words[r.code], { count: r.count ?? 0 }) : '';
}

// riskText is an item's reasons, the weightiest first: those a list shows, or
// all of them. "" for an item with none, as one already reviewed.
export function riskText(t: Translate, risk: T.ReviewRisk | undefined, all = false): string {
  const reasons = Array.isArray(risk?.reasons) ? risk.reasons : [];
  return (all ? reasons : reasons.slice(0, shown))
    .map((r) => reasonText(t, r))
    .filter(Boolean)
    .join(', ');
}

// riskStandsOut is whether the item has a reason to look at it first, rather
// than "nothing stands out".
export const riskStandsOut = (risk: T.ReviewRisk | undefined): boolean => (risk?.score ?? 0) > 0;

// otherOrder is the order the lists' switch goes to from order.
export const otherOrder = (order: string | undefined): string => (order === T.ReviewByRisk ? T.ReviewNewest : T.ReviewByRisk);
