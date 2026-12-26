import { ChevronDown } from 'lucide-react';
import { useEffect, useRef } from 'react';
import { useT } from '../lib/i18n';
import { cn } from '../lib/utils';
import type { Route } from './route';
import type { PhoneTab } from './tabs';

const checksDot: Record<string, string> = { passing: 'bg-emerald-400', failing: 'bg-rose-400', pending: 'bg-amber-400' };

// PhoneTabs is a screen's row of tabs (tabs.ts), which scrolls sideways when
// it doesn't fit, the one shown in view; More, when it has one, opens the
// screen's other places in a sheet. Each tab has its own address, so it is a
// place to go to, marked as the current page.
export function PhoneTabs({ tabs, current, label, onTab, onMore }: { tabs: PhoneTab[]; current: string; label: string; onTab: (route: Route) => void; onMore?: () => void }) {
  const t = useT();
  const bar = useRef<HTMLElement>(null);
  useEffect(() => {
    bar.current?.querySelector('[aria-current]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, [current]);
  if (tabs.length < 2 && !onMore) return null;
  const look = 'relative flex min-h-11 shrink-0 items-center gap-1.5 whitespace-nowrap px-3 text-body font-medium focus-visible:-outline-offset-2!';
  return (
    <nav ref={bar} aria-label={label} className="flex shrink-0 overflow-x-auto border-b border-line bg-overlay/90 px-1 [scrollbar-width:none]" data-phone-tabs>
      {tabs.map((tab) => {
        const on = tab.id === current;
        return (
          <button
            key={tab.id}
            type="button"
            aria-current={on ? 'page' : undefined}
            onClick={() => !on && onTab(tab.route)}
            className={cn(look, on ? 'text-title after:absolute after:inset-x-3 after:bottom-0 after:h-0.5 after:rounded-full after:bg-brand-400' : 'text-subtle active:text-secondary')}
            data-phone-tab={tab.id}
          >
            {tab.checks && checksDot[tab.checks] && <span aria-hidden className={cn('size-1.5 rounded-full', checksDot[tab.checks])} />}
            {tab.label}
            {tab.count !== undefined && tab.count > 0 && <span className="text-caption tabular-nums text-subtle">{tab.count}</span>}
            {tab.dot && !on && <span role="img" aria-label={t(tab.dot === 'needs' ? 'web.phone.needsYou' : 'web.phone.unread')} className={cn('size-1.5 rounded-full', tab.dot === 'needs' ? 'bg-amber-400' : 'bg-brand-400')} data-phone-tab-dot={tab.dot} />}
          </button>
        );
      })}
      {onMore && (
        <button type="button" aria-haspopup="dialog" onClick={onMore} className={cn(look, 'text-subtle active:text-secondary')} data-phone-tab="more">
          {t('common.more')}
          <ChevronDown className="size-3.5" />
        </button>
      )}
    </nav>
  );
}
