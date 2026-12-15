// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budgets screen's types and pure rules: a budget's scope and window in words, its amounts in
// its metric, its badge, the alert ticks on its bar, and the order of the list.
import type { components } from '../../api/schema';
import { count, dateShort, money, timeOfDay, tokens } from '../../lib/format';

type S = components['schemas'];
export type BudgetSpec = S['BudgetSpec'];
export type BudgetScope = S['BudgetScope'];
export type BudgetMetric = S['BudgetMetric'];
export type BudgetLevel = S['BudgetLevel'];
export type BudgetStatus = S['BudgetStatus'];
export type BudgetList = S['BudgetList'];
export type BudgetPreview = S['BudgetPreview'];
export type BudgetPreviewWindow = S['BudgetPreviewWindow'];
export type BudgetPreviewBucket = S['BudgetPreviewBucket'];

const SCOPE_FIELDS: (keyof BudgetScope)[] = ['vendor', 'model', 'group', 'operation', 'tenant', 'caller', 'payer'];

// scopeWords is what a budget counts, in words: "vendor fake-a, not tenant t-9, each tenant";
// "everything" when it names nothing.
export function scopeWords(spec: BudgetSpec): string {
  const parts: string[] = [];
  for (const f of SCOPE_FIELDS) {
    const v = spec.match?.[f];
    if (v?.length) parts.push(`${f} ${v.join(' or ')}`);
  }
  for (const f of SCOPE_FIELDS) {
    const v = spec.exclude?.[f];
    if (v?.length) parts.push(`not ${f} ${v.join(' or ')}`);
  }
  if (spec.split_by?.length) parts.push(`each ${spec.split_by.join(' and ')}`);
  return parts.length ? parts.join(', ') : 'everything';
}

// dayIn is the date iso falls on in timeZone, "Nov 1". A budget's windows start at 00:00 in its own
// time zone, so their dates read there, not in the viewer's; a zone the browser does not know reads as UTC.
export function dayIn(iso: string, timeZone: string | undefined): string {
  const opts: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric' };
  try {
    return new Intl.DateTimeFormat('en-US', { ...opts, timeZone: timeZone || 'UTC' }).format(new Date(iso));
  } catch {
    return new Intl.DateTimeFormat('en-US', { ...opts, timeZone: 'UTC' }).format(new Date(iso));
  }
}

// windowWords is "day", "week", "month" or "total since Nov 1", with the time zone when it is not UTC.
export function windowWords(spec: BudgetSpec): string {
  const w = spec.window || 'month';
  const words = w === 'total' ? (spec.starts_at ? `total since ${dayIn(spec.starts_at, spec.timezone)}` : 'total') : w;
  return spec.timezone && spec.timezone !== 'UTC' ? `${words}, ${spec.timezone}` : words;
}

// amount is n in the metric's unit: dollars (the default), tokens or calls.
export function amount(metric: BudgetMetric | undefined, n: number): string {
  if (metric === 'tokens') return tokens(n);
  if (metric === 'calls') return count(n);
  return money(n);
}

// unit is the word after an amount: none for dollars.
export function unit(metric: BudgetMetric | undefined): string {
  return metric === 'tokens' ? ' tokens' : metric === 'calls' ? ' calls' : '';
}

export type Badge = 'hard' | 'soft' | 'observe';

// badge is what a budget does when spent: observe only alerts, hard blocks, soft moves calls on.
export function badge(spec: BudgetSpec): Badge {
  if (spec.mode === 'observe') return 'observe';
  return spec.hard ? 'hard' : 'soft';
}

// ticks are the shares of the limit that alert; an empty list means [0.8].
export function ticks(spec: BudgetSpec): number[] {
  return spec.alert_at?.length ? spec.alert_at : [0.8];
}

// fillTone is the bar's color: plain below the first tick, amber from it, red when spent.
export function fillTone(used: number, at: number[]): '' | 'warn' | 'fail' {
  if (used >= 1) return 'fail';
  return used >= Math.min(...at) ? 'warn' : '';
}

export const LEVELS: BudgetLevel[] = ['over', 'exhausted', 'alert', 'counting', 'ok'];

// LEVEL_LABEL is each state as the filter names it.
export const LEVEL_LABEL: Record<BudgetLevel, string> = { ok: 'OK', alert: 'Alert', exhausted: 'Exhausted', over: 'Over', counting: 'Counting' };

// stateTone is the dot of a state.
export function stateTone(state: BudgetLevel): 'ok' | 'warn' | 'fail' {
  if (state === 'exhausted' || state === 'over') return 'fail';
  return state === 'alert' || state === 'counting' ? 'warn' : 'ok';
}

// sortBudgets orders by state, worst first (over, exhausted, alert, counting, ok), then by the used
// share, highest first, then by name.
export function sortBudgets(list: BudgetStatus[]): BudgetStatus[] {
  const rank = (s: BudgetLevel) => {
    const i = LEVELS.indexOf(s);
    return i < 0 ? LEVELS.length : i;
  };
  return [...list].sort((a, b) => rank(a.state) - rank(b.state) || b.used - a.used || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}

// bucketTotal is how many buckets a budget has, the sum of its bucket_counts.
export function bucketTotal(counts: Record<string, number>): number {
  return Object.values(counts).reduce((s, n) => s + n, 0);
}

// usedText says what a budget spent: "$4.10 of $5.00", or for a split budget, whose spent is the
// sum of its buckets, "$4.60 in 3 buckets, $3.00 each".
export function usedText(b: BudgetStatus): string {
  const m = b.spec.metric;
  if (!b.spec.split_by?.length) return `${amount(m, b.spent)} of ${amount(m, b.limit)}${unit(m)}`;
  const n = bucketTotal(b.bucket_counts);
  return `${amount(m, b.spent)}${unit(m)} in ${count(n)} ${n === 1 ? 'bucket' : 'buckets'}, ${amount(m, b.limit)} each`;
}

// afterLimitText says what the calls after the limit would have done under spec.
export function afterLimitText(spec: BudgetSpec, n: number): string {
  const calls = n === 1 ? '1 call' : `${count(n)} calls`;
  if (spec.mode === 'observe') return `${calls} would have gone over`;
  if (spec.switch_to) return `${calls} would have run on ${spec.switch_to}`;
  if (spec.hard) return `${calls} would have been blocked`;
  return `${calls} would have moved to another vendor or gone over`;
}

const CURRENT: Record<string, [string, string]> = {
  day: ['Today so far', 'Yesterday'],
  week: ['This week so far', 'Last week'],
  month: ['This month so far', 'Last month'],
};

// windowTitle names a preview window: the current one first, then the previous one; a total
// window, which has no name, by its dates in the budget's time zone.
export function windowTitle(spec: BudgetSpec, w: BudgetPreviewWindow, index: number): string {
  const names = CURRENT[spec.window || 'month'];
  if (names && index < 2) return names[index];
  const tz = spec.timezone;
  return w.end ? `${dayIn(w.start, tz)} - ${dayIn(w.end, tz)}` : `Since ${dayIn(w.start, tz)}`;
}

// dateTime is "Nov 23, 14:03", in local time.
export function dateTime(iso: string): string {
  return `${dateShort(iso)}, ${timeOfDay(iso).slice(0, 5)}`;
}

// dateTimeYear is dateTime with the year when it is not now's: "Jan 1, 2020, 00:00".
export function dateTimeYear(iso: string, now: Date): string {
  const year = new Date(iso).getFullYear();
  return year === now.getFullYear() ? dateTime(iso) : `${dateShort(iso)}, ${year}, ${timeOfDay(iso).slice(0, 5)}`;
}
