import { formatNumber } from './i18n/index.ts';

// humanBytes is a size as the apps write it: 512 B, 1.5 GiB.
export function humanBytes(n: number): string {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${i === 0 ? formatNumber(n, { useGrouping: false }) : formatNumber(n, { minimumFractionDigits: 1, maximumFractionDigits: 1, useGrouping: false })} ${units[i]}`;
}
