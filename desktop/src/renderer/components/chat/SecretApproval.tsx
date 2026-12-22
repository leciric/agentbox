import { ArrowRight } from 'lucide-react';
import type { ReactNode } from 'react';
import type * as T from '../../../shared/api';
import { useT } from '../../lib/i18n';
import { Badge } from '../ui/badge';

// SecretApproval is what the user approves on a secret's card (a lead's share,
// its request for another project's, or a change to its own project's): which
// secret, whose, who would get it and how it reaches agents, now and after.
// Names and settings alone: the daemon sends no value, here or anywhere.
export function SecretApproval({ secret }: { secret: T.ChatSecretApproval }) {
  const t = useT();
  const share = !!secret.to;
  return (
    <div className="mt-2 grid gap-2 rounded-lg border border-line bg-well px-3 py-2.5 text-caption" data-secret-approval={secret.name}>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-4 gap-y-1.5">
        <Row label={t('chat.permission.secret.name')}>
          <span className="break-all font-mono text-primary">${secret.name}</span>
        </Row>
        <Row label={t(share ? 'chat.permission.secret.share' : 'chat.permission.secret.project')}>
          <span className="flex flex-wrap items-center gap-1.5 text-primary">
            <span className="min-w-0 break-words">{secret.from}</span>
            {share && <ArrowRight className="size-3 shrink-0 text-muted" aria-label={t('chat.permission.secret.to')} />}
            {share && <span className="min-w-0 break-words">{secret.to}</span>}
          </span>
        </Row>
        {secret.before && (
          <Row label={t('chat.permission.secret.now')}>
            <Settings delivery={secret.before} managed={!!secret.leadManagedBefore} muted />
          </Row>
        )}
        <Row label={t(secret.before ? 'chat.permission.secret.after' : 'chat.permission.secret.delivered')}>
          {secret.delivery ? <Settings delivery={secret.delivery} managed={!!secret.leadManaged} /> : <span className="text-amber-200">{t('chat.permission.secret.missing')}</span>}
        </Row>
      </dl>
      {secret.note && <p className="break-words leading-relaxed text-muted">{secret.note}</p>}
    </div>
  );
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-subtle">{label}</dt>
      <dd className="min-w-0">{children}</dd>
    </>
  );
}

// Settings is how a secret reaches agents, in full: the host and the header
// are what the user is deciding about, so neither is left to a tooltip.
function Settings({ delivery, managed, muted }: { delivery: T.SecretDelivery; managed: boolean; muted?: boolean }) {
  const t = useT();
  return (
    <span className={muted ? 'grid gap-1 text-muted' : 'grid gap-1 text-primary'}>
      {delivery.host && (
        <span className="break-words">
          {t.rich('chat.permission.secret.host', {
            host: delivery.host,
            header: delivery.header + (delivery.prefix ? `: ${delivery.prefix}…` : ''),
            code: (c) => <code className="break-all font-mono">{c}</code>,
          })}
        </span>
      )}
      {delivery.env && <span className="break-words">{t('chat.permission.secret.env')}</span>}
      {!delivery.host && !delivery.env && <span>{t('chat.permission.secret.nowhere')}</span>}
      {managed && (
        <span>
          <Badge variant="info">{t('agent.secrets.leadManaged')}</Badge>
        </span>
      )}
    </span>
  );
}
