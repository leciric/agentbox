import { useQuery } from '@tanstack/react-query';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { accountUsage } from '../lib/usageMeter';
import { useNow } from '../lib/useNow';
import { timeAgo } from '../lib/utils';
import { aiLabel } from './state';
import { LimitBars } from './TokensPanel';
import { Badge } from './ui/badge';

// AccountUsageRow is one account's usage limits under its row in Settings →
// AI accounts: the same readings, refreshed as often, as the top bar's meter,
// drawn with the Tokens tab's bars. It sits in the row's flex-wrap as a line
// of its own.
export function AccountUsageRow({ tool, account }: { tool: string; account: string }) {
  const t = useT();
  const clock = useNow(60_000);
  const reads = tool === 'claude' || tool === 'codex';
  const limits = useQuery({ queryKey: ['claudeLimits'], queryFn: api.claudeLimits, refetchInterval: 30_000, enabled: tool === 'claude' });
  const codexLimits = useQuery({ queryKey: ['codexLimits'], queryFn: api.codexLimits, refetchInterval: 30_000, enabled: tool === 'codex' });
  // Until the first answer, nothing rather than "no reading yet".
  if (reads && !(tool === 'claude' ? limits : codexLimits).data) return null;
  const usage = accountUsage({ tool, account, limits: limits.data ?? [], codexLimits: codexLimits.data ?? [] });
  return (
    <div className="basis-full pb-1 pr-1.5 pt-0.5" data-account-usage={usage.kind} role="group" aria-label={t('settings.accountUsage.label', { name: account })}>
      {usage.kind === 'reading' ? (
        <div className="grid gap-1.5">
          <LimitBars reading={usage.reading} clock={clock} />
          <div className="flex flex-wrap items-center gap-2 text-[11px] text-faint">
            {usage.reading.status && usage.reading.status !== 'allowed' && (
              <Badge variant={usage.reading.status === 'rejected' ? 'danger' : 'warning'}>{usage.reading.status.replace('_', ' ')}</Badge>
            )}
            <span>{t('settings.accountUsage.asOf', { ago: timeAgo(usage.reading.at) })}</span>
          </div>
        </div>
      ) : (
        <p className="text-[11.5px] text-faint">
          {usage.kind === 'notYet' ? t('settings.accountUsage.notYet') : t('settings.accountUsage.none', { tool: aiLabel(tool) })}
        </p>
      )}
    </div>
  );
}
