// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budget detail's types and pure rules: which bucket the chart shows, the points of its burn
// line and its forecast, the window's end, and the budget, its alerts and its explain in words.
import type { components } from '../../api/schema';
import { dateShort, percent } from '../../lib/format';
import { amount, type BudgetMetric, type BudgetSpec, type BudgetStatus, dateTime, dayIn, scopeWords, share, unit, usedWord, windowWords } from '../budgets/budgets';

type S = components['schemas'];
export type BudgetBucket = S['BudgetBucket'];
export type BudgetForecast = S['BudgetForecast'];
export type BudgetExplain = S['BudgetExplain'];
export type BudgetAlert = S['BudgetAlert'];
export type BudgetAlertList = S['BudgetAlertList'];
export type BudgetPreview = S['BudgetPreview'];

export const DAY = 86_400_000;

// Point is one point of a line on the chart: a time in ms and an amount in the budget's metric.
export interface Point { t: number; v: number }

const zones = new Map<string, Intl.DateTimeFormat>();

// zoneFormat is the formatter that reads a time's wall clock in timeZone; a zone the browser does
// not know reads as UTC.
function zoneFormat(timeZone: string): Intl.DateTimeFormat {
  let f = zones.get(timeZone);
  if (!f) {
    const opts: Intl.DateTimeFormatOptions = {
      hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric',
    };
    try {
      f = new Intl.DateTimeFormat('en-US', { ...opts, timeZone });
    } catch {
      f = new Intl.DateTimeFormat('en-US', { ...opts, timeZone: 'UTC' });
    }
    zones.set(timeZone, f);
  }
  return f;
}

// zoneOffset is how far the wall clock in timeZone is ahead of UTC at t, in ms.
function zoneOffset(t: number, timeZone: string): number {
  const parts = zoneFormat(timeZone).formatToParts(new Date(t));
  const n = (type: Intl.DateTimeFormatPartTypes) => Number(parts.find((p) => p.type === type)?.value ?? 0);
  const wall = Date.UTC(n('year'), n('month') - 1, n('day'), n('hour'), n('minute'), n('second'));
  return wall - Math.floor(t / 1000) * 1000;
}

// dayStart is the time a YYYY-MM-DD day starts in timeZone - its 00:00 there - in ms. The offset
// is read twice, so a day next to a daylight saving change starts at the right hour.
export function dayStart(day: string, timeZone = 'UTC'): number {
  const [y, m, d] = day.split('-').map(Number);
  const wall = Date.UTC(y, m - 1, d);
  const first = wall - zoneOffset(wall, timeZone);
  return wall - zoneOffset(first, timeZone);
}

// dayEnd is the time a YYYY-MM-DD day ends in timeZone: the next day's 00:00 there, in ms.
export function dayEnd(day: string, timeZone = 'UTC'): number {
  const [y, m, d] = day.split('-').map(Number);
  return dayStart(new Date(Date.UTC(y, m - 1, d + 1)).toISOString().slice(0, 10), timeZone);
}

// windowEnd is where the chart's time axis ends: the reset, or for a total window, which never
// resets, a day after the forecast runs out, else a week from now.
export function windowEnd(status: BudgetStatus, now: number): number {
  if (status.resets_at) return Date.parse(status.resets_at);
  const out = status.forecast?.runs_out_at;
  if (out) return Date.parse(out) + DAY;
  return now + 7 * DAY;
}

// Focus is the bucket the summary's chart shows, and the status with that bucket's numbers. ranOut
// names the other buckets of the first page that already ran out (exhausted or over), and moreRanOut
// counts the ones on later pages, from bucket_counts.
export interface Focus { bucket: string; status: BudgetStatus; why: 'one' | 'asked' | 'closest' | 'most'; ranOut: string[]; moreRanOut: number }

const ranOutState = (s: string) => s === 'exhausted' || s === 'over';

// focusOn picks the chart's bucket. An unsplit budget has one, "". With ?bucket= the server already
// answered for it. A split budget shows the bucket its forecast names, the next to run out, else the
// most used bucket of the first page.
export function focusOn(status: BudgetStatus, asked: string | null): Focus {
  const none = { ranOut: [], moreRanOut: 0 };
  if (asked) return { bucket: asked, status, why: 'asked', ...none };
  if (!status.spec.split_by?.length) return { bucket: '', status, why: 'one', ...none };
  const rows = status.buckets ?? [];
  const f = status.forecast;
  const row = (f && rows.find((r) => r.bucket === f.bucket)) || rows[0];
  if (!row) return { bucket: '', status, why: 'one', ...none };
  const forecast = row.forecast ?? (f?.bucket === row.bucket ? f : undefined);
  const ranOut = rows.filter((r) => r !== row && ranOutState(r.state)).map((r) => r.bucket);
  const counts = status.bucket_counts ?? {};
  const allRanOut = (counts.exhausted ?? 0) + (counts.over ?? 0) - (ranOutState(row.state) ? 1 : 0);
  return {
    bucket: row.bucket,
    status: { ...status, spent: row.spent, limit: row.limit, used: row.used, state: row.state, forecast },
    why: f?.bucket === row.bucket ? 'closest' : 'most',
    ranOut,
    moreRanOut: Math.max(0, allRanOut - ranOut.length),
  };
}

// burnPoints is the cumulative spend of the bucket in the current window, in time order: 0 at the
// window's start, then spent now. The chart draws through each day's end and the times the budget
// crossed its thresholds, which the ledger gives through the preview, and is straight between them.
// The preview lists only the days that had spend, so the line also goes through each such day's
// start at what was spent before it, and stays flat over the days with none. A point after now
// (today's own day end) or above what is spent now is left out; without a preview of this window
// the line is the two end points.
export function burnPoints(status: BudgetStatus, preview: BudgetPreview | undefined, now: number, bucket = ''): Point[] {
  const start = Date.parse(status.window_start);
  const mid: Point[] = [];
  const w = preview?.windows[0];
  const b = w && Date.parse(w.start) === start ? w.buckets.find((x) => x.bucket === bucket) : undefined;
  if (b) {
    const tz = status.spec.timezone || 'UTC';
    b.days.forEach((d, i) => {
      mid.push({ t: dayStart(d.day, tz), v: i ? b.days[i - 1].spent : 0 });
      mid.push({ t: dayEnd(d.day, tz), v: d.spent });
    });
    for (const c of b.crossed) mid.push({ t: Date.parse(c.at), v: c.fraction * b.limit });
    if (b.exhausted_at) mid.push({ t: Date.parse(b.exhausted_at), v: b.limit });
  }
  const kept = mid
    .filter((p) => p.t > start && p.t < now && p.v <= status.spent)
    .sort((a, z) => a.t - z.t || a.v - z.v)
    // A day that follows a day with spend starts where that one ended: draw that point once.
    .filter((p, i, all) => i === 0 || p.t !== all[i - 1].t || p.v !== all[i - 1].v);
  return [{ t: start, v: 0 }, ...kept, { t: Math.max(now, start), v: status.spent }];
}

// forecastLine is the dashed line from now: to the limit when the bucket runs out before the window
// ends, else to the window's end at its rate (the forecast's, or with none the average since the
// window began). None when the bucket is spent, or an observe budget has no forecast.
export function forecastLine(status: BudgetStatus, now: number): Point[] | null {
  const { spent, limit, forecast } = status;
  if (spent >= limit) return null;
  if (status.spec.mode === 'observe' && !forecast) return null;
  const end = windowEnd(status, now);
  if (end <= now) return null;
  const out = forecast?.runs_out_at ? Date.parse(forecast.runs_out_at) : undefined;
  if (out !== undefined && out < end) return [{ t: now, v: spent }, { t: Math.max(out, now), v: limit }];
  const since = (now - Date.parse(status.window_start)) / DAY;
  const rate = forecast ? forecast.rate_per_day : since > 0 ? spent / since : 0;
  return [{ t: now, v: spent }, { t: end, v: spent + (rate * (end - now)) / DAY }];
}

// BurnSeries is the burn as a line chart with evenly spaced buckets takes it: the moments read, in time order, and
// at each the spend so far and the forecast, null where a line has no value.
export interface BurnSeries { times: number[]; spent: (number | null)[]; forecast: (number | null)[] }

// STEPS are the steps a window is read at, in ms: the smallest that takes it in 40 steps or fewer.
const STEPS = [1, 3, 6, 12, 24, 48, 7 * 24, 14 * 24, 30 * 24, 91 * 24, 365 * 24].map((h) => h * 3_600_000);

// valueAt reads a line of points, in time order, at t: straight between two points, and the last value after them.
function valueAt(line: Point[], t: number): number {
  let i = 0;
  while (i + 1 < line.length && line[i + 1].t <= t) i++;
  const [a, b] = [line[i], line[i + 1]];
  if (!b || t <= a.t || b.t === a.t) return a.v;
  return a.v + ((b.v - a.v) * (t - a.t)) / (b.t - a.t);
}

// burnSeries reads the burn (points, ending at now) and its forecast (from now on) at even steps of the window, a
// day for a month, an hour for a day. The steps are counted from now, so both lines are straight where they meet;
// the window's start and end, and the moment the forecast ends, each take the place of a step within half a step
// of them, so both lines keep their ends. The spend has a value up to now, the forecast from now to its end.
export function burnSeries(points: Point[], forecast: Point[] | null, start: number, end: number): BurnSeries {
  const span = Math.max(1, end - start);
  const step = STEPS.find((s) => span / s <= 40) ?? span / 40;
  const now = Math.min(Math.max(points[points.length - 1]?.t ?? start, start), end);
  const last = forecast?.[forecast.length - 1];
  const fixed = [start, end, ...(last && last.t > start && last.t < end ? [last.t] : [])];
  const set = new Set<number>([...fixed, now]);
  const free = (t: number) => fixed.every((f) => Math.abs(t - f) >= step / 2);
  for (let t = now - step; t > start; t -= step) if (free(t)) set.add(t);
  for (let t = now + step; t < end; t += step) if (free(t)) set.add(t);
  const times = [...set].sort((a, b) => a - b);
  return {
    times,
    spent: times.map((t) => (points.length && t <= now ? valueAt(points, t) : null)),
    forecast: times.map((t) => (forecast && last && t >= now && t <= last.t ? valueAt(forecast, t) : null)),
  };
}

// alertBand is where the budget alerts: from its first alert mark up to the limit, named by the marks. None for a
// budget whose only mark is the limit. No screen draws it any more: the burn chart draws each mark as a dashed
// level line named with its percent (BurnChart.tsx).
export function alertBand(alertAt: number[], limit: number): { from: number; to: number; label: string } | undefined {
  const marks = [...new Set(alertAt)].filter((f) => f > 0 && f < 1).sort((a, b) => a - b);
  if (!marks.length) return undefined;
  const words = marks.map(share);
  const label = words.length === 1 ? `Alerts from ${words[0]}` : `Alerts at ${words.slice(0, -1).join(', ')} and ${words.at(-1)}`;
  return { from: marks[0] * limit, to: limit, label };
}

const upperFirst = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// sentence is what the budget counts: the explain answer's sentence, else its scope and window.
export function sentence(status: BudgetStatus, explain?: BudgetExplain): string {
  if (explain?.sentence) return upperFirst(explain.sentence);
  const s = status.spec;
  const w = (s.window || 'month') === 'total' ? windowWords(s) : `each ${windowWords(s)}`;
  return `Counts ${scopeWords(s)}, ${w}`;
}

// bucketParts splits a bucket name into its dimensions and values, in order: "tenant=t1,vendor=fake-a" is
// [["tenant", "t1"], ["vendor", "fake-a"]]. A part with no "=" has no dimension.
export function bucketParts(bucket: string): [string, string][] {
  return bucket.split(',').map((p) => {
    const i = p.indexOf('=');
    return i < 0 ? ['', p] : [p.slice(0, i), p.slice(i + 1)];
  });
}

// bucketText is a bucket name in words, as the page draws it: "tenant t1, vendor fake-a"; an empty value, as the
// bucket of calls with no tenant, is "no tenant".
export function bucketText(bucket: string): string {
  return bucketParts(bucket).map(([d, v]) => (!d ? v : v ? `${d} ${v}` : `no ${d}`)).join(', ');
}

// bucketMatches says whether a bucket matches the list's search: each comma-separated part of the text is in its name
// as the API writes it (tenant=t1) or as the table shows it (tenant t1), case aside, in any order.
export function bucketMatches(bucket: string, text: string): boolean {
  const forms = [bucket, bucketText(bucket)].map((s) => s.toLowerCase());
  return text.toLowerCase().split(',').map((p) => p.trim()).filter(Boolean).every((p) => forms.some((f) => f.includes(p)));
}

// amountOf is n with its unit: "$4.10", "2M tokens", "9 calls".
export function amountOf(metric: BudgetMetric | undefined, n: number): string {
  return amount(metric, n) + unit(metric);
}

// windowText is the window and its time zone: "month, UTC", or "total since Nov 16".
export function windowText(spec: BudgetSpec): string {
  const w = spec.window || 'month';
  if (w === 'total') return spec.starts_at ? `total since ${dayIn(spec.starts_at, spec.timezone)}` : 'total';
  return `${w}, ${spec.timezone || 'UTC'}`;
}

// limitText is "Limit $3.00 per bucket" for a split budget, else per window, or "in total".
export function limitText(status: BudgetStatus): string {
  const s = status.spec;
  const w = s.window || 'month';
  const per = s.split_by?.length ? 'per bucket' : w === 'total' ? 'in total' : `per ${w}`;
  return `Limit ${amountOf(s.metric, status.limit)} ${per}`;
}

// zoned is a time on the wall clock of timeZone: "Dec 1, 00:00".
export function zoned(iso: string, timeZone: string): string {
  const opts: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' };
  try {
    return new Intl.DateTimeFormat('en-US', { ...opts, timeZone }).format(new Date(iso));
  } catch {
    return new Intl.DateTimeFormat('en-US', { ...opts, timeZone: 'UTC' }).format(new Date(iso));
  }
}

// resetsText is "Resets Dec 1, 00:00 UTC"; none for a total window.
export function resetsText(status: BudgetStatus): string | null {
  if (!status.resets_at) return null;
  const tz = status.spec.timezone || 'UTC';
  return `Resets ${zoned(status.resets_at, tz)} ${tz}`;
}

const SO_FAR: Record<string, string> = { day: 'today', week: 'this week', month: 'this month' };

// chartLabel says the chart in words: "Spend $4.10 of $5.00 so far this month; at this rate the
// limit is reached on Nov 28." A budget counted in calls or tokens uses them, it does not spend: "Used 9 of 7
// calls so far this month; the limit is used up."
export function chartLabel(focus: Focus, line: Point[] | null): string {
  const st = focus.status;
  const m = st.spec.metric;
  const w = st.spec.window || 'month';
  const when = SO_FAR[w] ?? `since ${dayIn(st.window_start, st.spec.timezone)}`;
  const where = focus.bucket ? ` in bucket ${focus.bucket}` : '';
  const used = usedWord(m) === 'Used';
  const head = `${used ? 'Used' : 'Spend'} ${amount(m, st.spent)} of ${amountOf(m, st.limit)}${where} so far ${when}`;
  if (st.spent >= st.limit) return `${head}; the limit is ${used ? 'used up' : 'spent'}.`;
  if (!line) return `${head}.`;
  const end = line[line.length - 1];
  const day = dateShort(new Date(end.t).toISOString());
  if (end.v >= st.limit) return `${head}; at this rate the limit is reached on ${day}.`;
  return `${head}; at this rate it reaches ${amountOf(m, end.v)} by ${day}.`;
}

// alertWords is an alert's kind in words: "Reached 80%", "Switched: calls run on tiny-1". A limit in dollars is
// "Spent", one in calls or tokens "Used up".
export function alertWords(a: BudgetAlert): string {
  switch (a.kind) {
    case 'threshold':
      return `Reached ${percent(a.fraction)}`;
    case 'exhausted':
      return usedWord(a.metric) === 'Used' ? 'Used up' : 'Spent';
    case 'over':
      return 'Over: a call went ahead with no vendor left';
    case 'blocked':
      return 'Blocked a call';
    case 'switched':
      return `Switched: calls run on ${a.model ?? 'a cheaper model'}`;
    case 'forecast':
      return a.runs_out_at ? `Forecast: runs out on ${dateShort(a.runs_out_at)}` : 'Forecast: runs out soon';
    case 'vendor_billing':
      return 'Vendor out of money';
    case 'unbucketed':
      return 'A value fell in no bucket';
    default:
      return a.kind;
  }
}

// delivery says where an alert went: delivered, the error that stopped it, to no one because the budget
// names no channel (notify is the budget's channels; undefined while they are not known), or still
// on its way. NO_CHANNEL is that third line: the page ends it with the link that names one (Budget.tsx).
export const NO_CHANNEL = 'No one was notified: the budget names no channel.';
export function delivery(a: BudgetAlert, notify: string[] | undefined): { text: string; tone: 'ok' | 'warn' | 'muted' } {
  if (a.delivered_at) return { text: `Delivered ${dateTime(a.delivered_at)}`, tone: 'ok' };
  if (a.delivery_error) return { text: a.delivery_error, tone: 'warn' };
  if (notify && !notify.length) return { text: NO_CHANNEL, tone: 'muted' };
  return { text: 'Not delivered yet', tone: 'muted' };
}

// isZero is true for an amount that rounds to nothing: drift is a difference of float sums.
export function isZero(n: number): boolean {
  return Math.abs(n) < 1e-9;
}

// lookupBucket is the bucket a search asks the server for: the text read as pairs ("tenant t-new, vendor fake-a",
// "no tenant", "vendor=fake-a,tenant=t-1") when it gives one value for each dimension the budget splits by, in any
// order, named in split_by order as the server names buckets; else the text when it holds "="; else
// "<dimension>=<text>" for a budget split by one dimension; null when the text cannot name one.
export function lookupBucket(text: string, spec: BudgetSpec): string | null {
  const t = text.trim();
  if (!t) return null;
  const dims: readonly string[] = spec.split_by ?? [];
  const pairs = t.split(',').map((p) => p.trim())
    .map((p) => /^([^=\s]+)=(.*)$/.exec(p) ?? /^no (\S+)$/.exec(p) ?? /^(\S+)\s+(.+)$/.exec(p));
  const named = new Map(pairs.flatMap((m) => (m && dims.includes(m[1]) ? [[m[1], (m[2] ?? '').trim()] as const] : [])));
  if (pairs.length === dims.length && named.size === dims.length) return dims.map((d) => `${d}=${named.get(d)}`).join(',');
  if (t.includes('=')) return t;
  return dims.length === 1 ? `${dims[0]}=${t}` : null;
}

// sortBuckets orders buckets by used share, highest first, then by name.
export function sortBuckets(rows: BudgetBucket[]): BudgetBucket[] {
  return [...rows].sort((a, b) => b.used - a.used || (a.bucket < b.bucket ? -1 : a.bucket > b.bucket ? 1 : 0));
}
