// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Date ranges in whole UTC days, for the screens that read a period. A range is a preset, which rolls
// with today, or two fixed days (custom). since and until are "YYYY-MM-DD", and until is included.
// Everything here is pure: today comes in as an argument.

export type Preset = '7d' | '30d' | 'month' | 'last-month' | 'quarter' | 'custom';
export interface Range { preset: Preset; since: string; until: string }
type Days = Pick<Range, 'since' | 'until'>;

export const PRESETS: Preset[] = ['7d', '30d', 'month', 'last-month', 'quarter', 'custom'];
export const PRESET_LABELS: Record<Preset, string> = {
  '7d': 'Last 7 days',
  '30d': 'Last 30 days',
  month: 'This month',
  'last-month': 'Last month',
  quarter: 'This quarter',
  custom: 'Custom',
};

const DAY = 86_400_000;
const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October',
  'November', 'December'];
const short = (m: number) => MONTHS[m].slice(0, 3);

// isoDay is the UTC date of d: "2026-11-01".
export function isoDay(d: Date): string {
  return d.toISOString().slice(0, 10);
}

// ymd is a UTC date from a year, a month from 0 and a day; both may run over: ymd(2026, 12, 0) is Dec 31.
function ymd(y: number, m: number, d: number): string {
  return isoDay(new Date(Date.UTC(y, m, d)));
}

function parts(day: string): [number, number, number] {
  return [Number(day.slice(0, 4)), Number(day.slice(5, 7)) - 1, Number(day.slice(8, 10))];
}

const time = (day: string) => Date.parse(`${day}T00:00:00Z`);

export function addDays(day: string, n: number): string {
  return isoDay(new Date(time(day) + n * DAY));
}

// isDay is true for a real date written "YYYY-MM-DD"; Feb 30 is not one.
export function isDay(s: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(s)) return false;
  const [y, m, d] = parts(s);
  return ymd(y, m, d) === s;
}

export function resolve(preset: Exclude<Preset, 'custom'>, today: Date): Range {
  const t = isoDay(today);
  const [y, m] = parts(t);
  switch (preset) {
    case '7d': return { preset, since: addDays(t, -6), until: t };
    case '30d': return { preset, since: addDays(t, -29), until: t };
    case 'month': return { preset, since: ymd(y, m, 1), until: t };
    case 'last-month': return { preset, since: ymd(y, m - 1, 1), until: ymd(y, m, 0) };
    case 'quarter': return { preset, since: ymd(y, m - (m % 3), 1), until: t };
  }
}

export function custom(since: string, until: string): Range {
  return since > until ? { preset: 'custom', since: until, until: since } : { preset: 'custom', since, until };
}

export function days(r: Days): number {
  return Math.round((time(r.until) - time(r.since)) / DAY) + 1;
}

// wholeMonth is true when r runs from the 1st to the last day of one month.
function wholeMonth(r: Days): boolean {
  const [y, m, d] = parts(r.since);
  return d === 1 && r.until === ymd(y, m + 1, 0);
}

// previous is the period r is compared with: the same number of days right before it. This month is
// compared with the same days of the month before (Dec 1 - 10 against Nov 1 - 10, and Mar 1 - 31
// against all of February), and a whole month with the whole month before.
export function previous(r: Range): Days {
  const [y, m] = parts(r.since);
  if (r.preset === 'month') {
    const last = Number(ymd(y, m, 0).slice(8));
    return { since: ymd(y, m - 1, 1), until: ymd(y, m - 1, Math.min(parts(r.until)[2], last)) };
  }
  if (r.preset === 'last-month' || wholeMonth(r)) return { since: ymd(y, m - 1, 1), until: ymd(y, m, 0) };
  const n = days(r);
  return { since: addDays(r.since, -n), until: addDays(r.since, -1) };
}

// shift is the range dir periods away, for the earlier and later arrows. A month moves by a calendar
// month; any other range by its own length, so one step back shows the period it was compared with.
// It never ends after today: a range of days keeps its length and ends today. A result that a preset
// describes takes that preset again, so it keeps rolling with today.
export function shift(r: Range, dir: 1 | -1, today: Date): Range {
  const t = isoDay(today);
  const months = r.preset === 'month' || r.preset === 'last-month' || wholeMonth(r);
  let since: string;
  let until: string;
  if (months) {
    const [y, m] = parts(r.since);
    since = ymd(y, m + dir, 1);
    until = ymd(y, m + dir + 1, 0);
    if (since > t) return r;
    if (until > t) until = t;
  } else {
    const n = days(r);
    until = addDays(r.until, dir * n);
    if (until > t) until = t;
    since = addDays(until, 1 - n);
  }
  const offer: Exclude<Preset, 'custom'>[] = months ? ['month', 'last-month'] : ['7d', '30d', 'quarter'];
  const fits = offer.find((p) => {
    const x = resolve(p, today);
    return x.since === since && x.until === until;
  });
  return fits ? { preset: fits, since, until } : custom(since, until);
}

// toQuery is the range in a hash query: the preset alone, or since and until for a custom range.
export function toQuery(r: Range): Record<string, string> {
  return r.preset === 'custom' ? { since: r.since, until: r.until } : { range: r.preset };
}

// fromQuery reads what toQuery wrote. A custom range needs both days; anything missing or malformed
// gives the fallback preset (Last 30 days unless one is given).
export function fromQuery(q: URLSearchParams, today: Date, fallback?: Preset): Range {
  const since = q.get('since') ?? '';
  const until = q.get('until') ?? '';
  if (isDay(since) && isDay(until)) return custom(since, until);
  const p = q.get('range');
  if (p && p !== 'custom' && (PRESETS as string[]).includes(p)) return resolve(p as Exclude<Preset, 'custom'>, today);
  return resolve(fallback && fallback !== 'custom' ? fallback : '30d', today);
}

// dayShort is "Nov 3"; dayLong is "Nov 3, 2026".
export function dayShort(day: string): string {
  const [, m, d] = parts(day);
  return `${short(m)} ${d}`;
}

export function dayLong(day: string): string {
  return `${dayShort(day)}, ${day.slice(0, 4)}`;
}

// span is two days as short as they read, joined by an en dash, the range mark: "Nov 3", "Nov 1–15",
// "Oct 17 – Nov 15", and with the years when they differ, "Dec 20, 2025 – Jan 5, 2026". The dash takes
// spaces when either side has one.
// RANGE is the en dash between the two ends of a range.
export const RANGE = '\u2013';

export function span(since: string, until: string): string {
  if (since === until) return dayShort(since);
  const [ya, ma] = parts(since);
  const [yb, mb, db] = parts(until);
  if (ya !== yb) return `${dayLong(since)} ${RANGE} ${dayLong(until)}`;
  if (ma === mb) return `${dayShort(since)}${RANGE}${db}`;
  return `${dayShort(since)} ${RANGE} ${dayShort(until)}`;
}

// label is a preset's name, "Last 30 days"; a custom range that is one whole month, "October 2026";
// any other custom range as its days, "Nov 1–15".
export function label(r: Range): string {
  if (r.preset !== 'custom') return PRESET_LABELS[r.preset];
  if (wholeMonth(r)) {
    const [y, m] = parts(r.since);
    return `${MONTHS[m]} ${y}`;
  }
  return span(r.since, r.until);
}

// monthName is the month of a day: "November 2026".
export function monthName(day: string): string {
  const [y, m] = parts(day);
  return `${MONTHS[m]} ${y}`;
}

// parseDay reads a typed day, "2026-11-03" or "Nov 3, 2026" (the month may be written out, the comma
// left out), or gives null.
export function parseDay(text: string): string | null {
  const s = text.trim();
  if (isDay(s)) return s;
  const m = /^([a-z]{3,9})\.?\s+(\d{1,2}),?\s+(\d{4})$/i.exec(s);
  if (!m) return null;
  const month = MONTHS.findIndex((name) => name.toLowerCase().startsWith(m[1].toLowerCase()) && m[1].length >= 3);
  if (month < 0) return null;
  const day = `${m[3]}-${String(month + 1).padStart(2, '0')}-${m[2].padStart(2, '0')}`;
  return isDay(day) ? day : null;
}
