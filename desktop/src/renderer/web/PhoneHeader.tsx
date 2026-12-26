import { ArrowLeft, ChevronDown } from 'lucide-react';
import type { ReactNode } from 'react';
import type { ChatStatus } from '../lib/chatActivity';
import { useT } from '../lib/i18n';
import { cn } from '../lib/utils';
import { StatusLine } from './PhoneChats';

// HeaderNav is what a screen's header moves with: back, the switcher, and
// how many chats elsewhere want you.
export type HeaderNav = { back: () => void; switcher: () => void; waiting: number; urgent: boolean };

// ScreenHeader is back, and the screen's title, which opens the switcher:
// the chevron says so, and a count beside it says other chats want you.
// action is a button of the screen's own, on the right.
export function ScreenHeader({ title, subtitle, status, header, action }: { title: string; subtitle?: string; status?: ChatStatus; header: HeaderNav; action?: ReactNode }) {
  const t = useT();
  return (
    <header className="flex shrink-0 items-center gap-1 border-b border-line bg-overlay/90 px-1.5 py-1 backdrop-blur">
      <button type="button" aria-label={t('common.back')} onClick={header.back} className="flex size-11 shrink-0 items-center justify-center rounded-full text-secondary active:bg-surface-raised" data-phone-back>
        <ArrowLeft className="size-5" />
      </button>
      <button
        type="button"
        onClick={header.switcher}
        aria-haspopup="dialog"
        aria-label={t('web.phone.switchFrom', { title })}
        className="flex min-h-11 min-w-0 flex-1 items-center gap-2 rounded-xl px-1 text-left active:bg-surface-raised"
        data-phone-switch
      >
        <div className="min-w-0 flex-1">
          <p className="flex min-w-0 items-center gap-1 text-heading font-semibold text-title">
            <span className="truncate">{title}</span>
            <ChevronDown className="size-4 shrink-0 text-subtle" />
          </p>
          {status ? <StatusLine status={status} after={subtitle} className="text-caption" /> : subtitle && <p className="truncate text-caption text-subtle">{subtitle}</p>}
        </div>
        {header.waiting > 0 && (
          <span
            className={cn(
              'flex h-6 min-w-6 shrink-0 items-center justify-center rounded-full px-1.5 text-caption font-semibold tabular-nums',
              header.urgent ? 'bg-amber-400 text-black' : 'bg-brand-500 text-on-brand',
            )}
            aria-label={t('web.phone.waitingElsewhere', { count: header.waiting })}
            data-phone-waiting={header.waiting}
          >
            {header.waiting}
          </span>
        )}
      </button>
      {action}
    </header>
  );
}

// Missing is a screen whose project or agent isn't there, or not yet.
export function Missing({ loading, message }: { loading: boolean; message: string }) {
  const t = useT();
  return <div className="flex flex-1 items-center justify-center px-6 text-center text-sm text-subtle">{loading ? t('common.loading') : message}</div>;
}
