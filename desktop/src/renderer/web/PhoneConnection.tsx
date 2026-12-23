import { LoaderCircle, Wifi, WifiOff } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { useConnection } from '../lib/events';
import { useT } from '../lib/i18n';
import { reconnectNow } from './bridge';

// ConnectionBar says the phone lost AgentBox, and is getting it back, until
// it is: the page loading for the first time says nothing, and getting back
// says so for a moment.
export function ConnectionBar() {
  const t = useT();
  const connection = useConnection();
  const [back, setBack] = useState(false);
  const ever = useRef(false);
  const wasLost = useRef(false);
  useEffect(() => {
    if (connection.state === 'connected') {
      ever.current = true;
      if (!wasLost.current) return;
      wasLost.current = false;
      setBack(true);
      const timer = setTimeout(() => setBack(false), 2_000);
      return () => clearTimeout(timer);
    }
    if (ever.current || connection.state === 'disconnected') {
      wasLost.current = true;
      setBack(false);
    }
  }, [connection.state]);
  const lost = connection.state === 'disconnected' || (ever.current && connection.state === 'connecting');
  if (lost) {
    return (
      <div className="flex min-h-9 items-center gap-2 bg-amber-500/15 px-4 py-1 text-caption text-amber-200" role="status" data-phone-offline={connection.state}>
        <WifiOff className="size-3.5 shrink-0" />
        <span className="min-w-0 flex-1 truncate font-medium" title={connection.error || t('web.phone.unreachable')}>
          {t('web.phone.reconnecting')}
        </span>
        <LoaderCircle className="size-3.5 shrink-0 animate-spin" />
        {connection.state === 'disconnected' && (
          <button type="button" className="-my-1 min-h-11 shrink-0 rounded-full px-3 font-medium active:bg-amber-500/20" onClick={reconnectNow} data-phone-retry>
            {t('web.phone.retryNow')}
          </button>
        )}
      </div>
    );
  }
  if (back) {
    return (
      <div className="flex min-h-9 animate-fade-in items-center gap-2 bg-emerald-500/15 px-4 py-1 text-caption text-emerald-200" role="status" data-phone-online>
        <Wifi className="size-3.5 shrink-0" />
        <span className="truncate font-medium">{t('web.phone.backOnline')}</span>
      </div>
    );
  }
  return null;
}
