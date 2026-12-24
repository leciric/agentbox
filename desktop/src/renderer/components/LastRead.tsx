import { formatDateTime, useT } from '../lib/i18n';
import { Notice } from './ui/card';

// LastRead says that what is under it is how something read elsewhere was when
// source (GitHub, AgentBox Connect, a paired AgentBox) last answered, and when
// that was: it can't be reached now, or hasn't answered yet. Nothing when it
// is as fresh as such a list normally is.
export function LastRead({ of, source, className }: { of?: { fetchedAt?: string; stale?: boolean }; source: string; className?: string }) {
  const t = useT();
  if (!of?.stale || !of.fetchedAt) return null;
  return (
    <Notice tone="info" className={className}>
      <span data-last-read={of.fetchedAt}>{t('lastRead.note', { date: formatDateTime(of.fetchedAt), source })}</span>
    </Notice>
  );
}
