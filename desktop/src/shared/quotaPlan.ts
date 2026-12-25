// What the quota planner's preview says in words (internal/daemon/quota.go).
// Pure, so it is tested without a page.
import type * as T from './api.ts';
import { formatDateTime, t, type MessageKey } from './i18n/index.ts';

const whys: Record<string, MessageKey> = {
  ready: 'quota.why.ready',
  noTodos: 'quota.why.noTodos',
  noAccount: 'quota.why.noAccount',
  unknown: 'quota.why.unknown',
  early: 'quota.why.early',
  spent: 'quota.why.spent',
  week: 'quota.why.week',
  fiveHour: 'quota.why.fiveHour',
  quiet: 'quota.why.quiet',
  figure: 'quota.why.figure',
  agents: 'quota.why.agents',
  files: 'quota.why.files',
  noTime: 'quota.why.noTime',
  machines: 'quota.why.machines',
  failed: 'quota.why.failed',
};

// quotaWhy is what a plan waits for now, in a sentence.
export function quotaWhy(plan: T.QuotaPlan): string {
  const key = whys[plan.why];
  if (!key) return plan.detail ?? plan.why;
  return t(key, {
    when: plan.until ? formatDateTime(plan.until) : '',
    percent: plan.settings.stopPercent,
    window: plan.window ?? '',
    detail: plan.detail ?? '',
    running: plan.running,
    max: plan.maxRunning,
  });
}

// quotaWhen is when one marked todo would start.
export function quotaWhen(todo: T.QuotaTodo, now = Date.now()): string {
  if (todo.behind) return t('quota.when.behind', { agent: todo.behind });
  if (!todo.at) return t('quota.when.unknown');
  if (todo.waitsForAgent) return t('quota.when.room');
  return new Date(todo.at).getTime() <= now + 60_000 ? t('quota.when.now') : formatDateTime(todo.at);
}
