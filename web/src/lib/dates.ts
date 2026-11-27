import { LOCALE } from './money';

const dateTime = new Intl.DateTimeFormat(LOCALE, {
  year: 'numeric',
  month: 'short',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
});

const timeOnly = new Intl.DateTimeFormat(LOCALE, { hour: '2-digit', minute: '2-digit', hour12: false });

export function formatDateTime(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : dateTime.format(d);
}

export function formatTime(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : timeOnly.format(d);
}

/**
 * Converts a `YYYY-MM-DD` value from a date input (local time) into an RFC 3339 instant.
 * The API's `from` is inclusive and `to` exclusive, so `endOfDay` gives the start of the next day,
 * which makes the picked "to" date itself included.
 */
export function dateInputToRfc3339(value: string | null | undefined, endOfDay = false): string | undefined {
  if (!value || !/^\d{4}-\d{2}-\d{2}$/.test(value)) return undefined;
  const [y, m, d] = value.split('-').map((s) => Number.parseInt(s, 10));
  const date = new Date(y, m - 1, endOfDay ? d + 1 : d, 0, 0, 0, 0);
  return Number.isNaN(date.getTime()) ? undefined : date.toISOString();
}
