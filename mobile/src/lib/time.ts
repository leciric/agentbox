// How long ago, and how long until, in the app's words (the desktop's
// timeAgo/timeUntil in renderer/lib/utils.ts, which pulls in what Metro
// doesn't watch).
import { t } from '../shared/i18n.ts';

export function ago(iso: string, now = Date.now()): string {
  const s = Math.max(0, Math.round((now - Date.parse(iso)) / 1000));
  if (s < 45) return t('common.justNow');
  if (s < 3600) return t('common.minutesAgo', { n: Math.max(1, Math.round(s / 60)) });
  if (s < 86400) return t('common.hoursAgo', { n: Math.round(s / 3600) });
  return t('common.daysAgo', { n: Math.round(s / 86400) });
}

export function until(iso: string, now = Date.now()): string {
  const s = Math.max(0, Math.round((Date.parse(iso) - now) / 1000));
  if (s < 3600) return t('common.inMinutes', { n: Math.max(1, Math.round(s / 60)) });
  if (s < 86400) return t('common.inHours', { n: Math.round(s / 3600) });
  return t('common.inDays', { n: Math.round(s / 86400) });
}
