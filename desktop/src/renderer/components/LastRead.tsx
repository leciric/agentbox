import * as T from '../../shared/api.ts';
import { formatDateTime, useT } from '../lib/i18n';
import { Notice } from './ui/card';

// errorPastLastRead is why something couldn't be read, when LastRead under it
// doesn't already say so: that the source doesn't answer needs no second
// notice with the network's own words.
export function errorPastLastRead(of: { stale?: boolean; githubError?: T.GitHubError }): T.GitHubError | undefined {
  return of.stale && of.githubError?.kind === T.GitHubOtherErr ? undefined : of.githubError;
}

// LastRead says that what is under it is how something read elsewhere was when
// source (GitHub, AgentBox Connect, a paired AgentBox) last answered, and when
// that was, until it answers: it can't be reached, or is being asked. Nothing when it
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
