import type { Repeats } from './types';

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });
const time = new Intl.DateTimeFormat(undefined, { timeStyle: 'medium' });
const day = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' });

export const formatDateTime = (value: string) => dateTime.format(new Date(value));
export const formatTime = (value: string) => time.format(new Date(value));
export const formatDay = (value: string) => day.format(new Date(value));
export const formatPercent = (value: number) => `${Math.floor(value * 100)}%`;
export const formatNumber = (value: number) => value.toLocaleString();
const compact = new Intl.NumberFormat(undefined, { notation: 'compact', maximumFractionDigits: 1 });
export const formatCompact = (value: number) => compact.format(value);

export function formatMinutes(total: number): string {
  const minutes = Math.max(Math.round(total), 0);
  const days = Math.floor(minutes / 1440);
  const hours = Math.floor((minutes % 1440) / 60);
  if (days > 0) return `${days}d ${hours}h`;
  return hours > 0 ? `${hours}h ${minutes % 60}m` : `${minutes}m`;
}

/** The day a reward watched on several days is on, as a prefix. */
export const dayText = (r: Repeats | null) => (r ? `Day ${r.done + 1} of ${r.total}, ` : '');

export const minutesUntil = (value: string, now: number) => (new Date(value).getTime() - now) / 60_000;
