// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The spend screen's arithmetic: months in UTC, and the sums over the rows of GET /admin/v1/spend.
// Everything here is pure, so the screen only renders what these functions return.
import type { SpendRow } from '../../api/types';
import { count, delta } from '../../lib/format';
import { type Filters, filterHref } from '../../ui/filter';

const DAY = 86_400_000;
const NAMES = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October',
  'November', 'December'];

// Month is one UTC month: key "2026-11", start its first midnight, end the next month's.
export interface Month { key: string; start: Date; end: Date; days: number; name: string; long: string }

function month(year: number, index: number): Month {
  const start = new Date(Date.UTC(year, index, 1));
  const end = new Date(Date.UTC(year, index + 1, 1));
  const y = start.getUTCFullYear();
  const m = start.getUTCMonth();
  const name = NAMES[m];
  return {
    key: `${y}-${String(m + 1).padStart(2, '0')}`,
    start,
    end,
    days: Math.round((end.getTime() - start.getTime()) / DAY),
    name,
    long: `${name} ${y}`,
  };
}

// monthOf reads a "YYYY-MM" key; a missing, malformed or future key gives now's month.
export function monthOf(key: string | null, now: Date): Month {
  const current = month(now.getUTCFullYear(), now.getUTCMonth());
  const m = /^(\d{4})-(\d{2})$/.exec(key ?? '');
  if (!m || Number(m[2]) < 1 || Number(m[2]) > 12) return current;
  const asked = month(Number(m[1]), Number(m[2]) - 1);
  return asked.start > current.start ? current : asked;
}

export function previousMonth(m: Month): Month {
  return month(m.start.getUTCFullYear(), m.start.getUTCMonth() - 1);
}

export function nextMonth(m: Month): Month {
  return month(m.start.getUTCFullYear(), m.start.getUTCMonth() + 1);
}

// isoDate is the UTC date of d: "2026-11-01".
export function isoDate(d: Date): string {
  return d.toISOString().slice(0, 10);
}

// isoMidnight is the UTC midnight that starts d's day, without milliseconds: "2026-11-01T00:00:00Z".
export function isoMidnight(d: Date): string {
  return `${isoDate(d)}T00:00:00Z`;
}

// Row is a spend row as the screen reads it: the cost of failed attempts, the unpriced calls and the
// others flag are optional, so an older server that leaves them out still reads.
export type Row = Omit<SpendRow, 'wasted_cost_usd' | 'unpriced_calls' | 'others'> & {
  wasted_cost_usd?: number;
  unpriced_calls?: number;
  others?: boolean;
};

// dayOf is the row's day of the month in m, or 0 when the row has no day in m.
function dayOf(r: Row, m?: Month): number {
  if (!r.day || (m && r.day.slice(0, 7) !== m.key)) return 0;
  return Number(r.day.slice(8, 10));
}

// dailyCost is m's dollars per day, index 0 being day 1. With key, only that key's rows count, never
// the others row.
export function dailyCost(rows: Row[], m: Month, key?: string): number[] {
  const out = new Array<number>(m.days).fill(0);
  for (const r of rows) {
    if (key !== undefined && (r.others || r.key !== key)) continue;
    const d = dayOf(r, m);
    if (d >= 1 && d <= m.days) out[d - 1] += r.cost_usd;
  }
  return out;
}

export interface KeyTotal { key: string; calls: number; cost: number; errors: number; wasted: number; unpriced: number; others: boolean }

// totalsByKey sums the rows of each key, the costliest first and the others row last. throughDay
// keeps only days 1 to throughDay of the month.
export function totalsByKey(rows: Row[], throughDay?: number): KeyTotal[] {
  const by = new Map<string, KeyTotal>();
  for (const r of rows) {
    if (throughDay !== undefined && r.day && dayOf(r) > throughDay) continue;
    const others = r.others === true;
    const id = others ? '\u0000others' : r.key;
    let t = by.get(id);
    if (!t) {
      t = { key: others ? '' : r.key, calls: 0, cost: 0, errors: 0, wasted: 0, unpriced: 0, others };
      by.set(id, t);
    }
    t.calls += r.calls;
    t.cost += r.cost_usd;
    t.errors += r.errors;
    t.wasted += r.wasted_cost_usd ?? 0;
    t.unpriced += r.unpriced_calls ?? 0;
  }
  return [...by.values()].sort((a, b) =>
    Number(a.others) - Number(b.others) || b.cost - a.cost || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0));
}

// callsLink is the calls list between two UTC dates, with filters: "#/calls?model=small-1&since=2026-11-01&until=2026-12-01".
export function callsLink(since: Date, until: Date, filters: Filters): string {
  return filterHref('calls', { ...filters, since: isoDate(since), until: isoDate(until) });
}

// callerLink is a caller's calls this month on the Calls page: "#/calls?q=caller%3Aci-bot&since=2026-12-01&until=2027-01-01".
// The Calls page has no caller chip, but its search sends q to the server, whose grammar filters on caller. A value
// with a space, a comma, a quote, *, <, > or a backslash is quoted, as the Calls page quotes one (calls/calls.ts).
export function callerLink(caller: string, now: Date): string {
  const m = monthOf(null, now);
  const v = caller === '' || /[\s,"*<>\\]/.test(caller) ? `"${caller.replace(/["\\]/g, '\\$&')}"` : caller;
  return callsLink(m.start, m.end, { q: `caller:${v}` });
}

// sameDays is m's days 1 to day, the days the headline compares with: "Oct 1–23" (an en dash, no spaces), or
// "Oct 1" alone. The month may be shorter than the one it is compared with, so day stops at its last day.
export function sameDays(m: Month, day: number): string {
  const last = Math.min(day, m.days);
  const mon = m.name.slice(0, 3);
  return last > 1 ? `${mon} 1\u2013${last}` : `${mon} 1`;
}

// deltaText is a change as delta writes it, with a real minus sign for a fall: "−2.6%", "+8.4%", "0.0%".
export const deltaText = (fraction: number): string => delta(fraction).replace(/^-/, '\u2212');

const STEPS = [1, 2, 2.5, 4, 5, 10];

// niceMax is the chart's y scale: four gridlines 0, step, 2*step and 3*step = top, with top >= max
// and step a round number.
export function niceMax(max: number): { top: number; step: number } {
  if (!(max > 0)) return { top: 3, step: 1 };
  const raw = max / 3;
  const power = 10 ** Math.floor(Math.log10(raw));
  const unit = STEPS.find((s) => s * power >= raw * (1 - 1e-9)) ?? 10;
  const step = Number((unit * power).toPrecision(12));
  return { top: Number((3 * step).toPrecision(12)), step };
}

// axisFormat writes the chart's y labels in one precision, the one its step needs: whole dollars,
// "$400", "$1,200"; from $10,000 thousands, "$4k", "$12k", and from $10M millions, "$4M"; with a step
// under a whole dollar as many decimals as the step has, at least two: "$0.20", "$0.40", "$0.60", or
// "$0.00004", "$0.00008", "$0.00012". The baseline is "$0".
export function axisFormat(step: number, top: number): (v: number) => string {
  if (top >= 10_000) {
    const [size, unit] = top >= 1e7 ? [1e6, 'M'] : [1e3, 'k'];
    return (v) => (v === 0 ? '$0' : `$${count(v / size)}${unit}`);
  }
  const d = Number.isInteger(step) ? 0 : Math.max(2, decimals(step));
  const f = new Intl.NumberFormat('en-US', { minimumFractionDigits: d, maximumFractionDigits: d });
  return (v) => (v === 0 ? '$0' : '$' + f.format(v));
}

// decimals is how many decimals x needs, at most 12.
function decimals(x: number): number {
  for (let d = 0; d < 12; d++) if (Math.abs(Number(x.toFixed(d)) - x) <= Math.abs(x) * 1e-9) return d;
  return 12;
}
