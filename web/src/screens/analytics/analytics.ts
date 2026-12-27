// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The analytics screen's data side: the view in the address, the two queries a view sends to
// POST /admin/v1/query, what the chart and the table draw from the answers, the filter terms the
// server echoes, saved views and the link to the call list. Everything but useQuery is pure, so the
// page only renders what these functions return.
import { useCallback, useEffect, useState } from 'react';
import { api } from '../../api/client';
import type { components } from '../../api/schema';
import { count, dateShort, delta, duration, money, NONE, percent, timeOfDay } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { quote, termOf } from '../../ui/filter';

type S = components['schemas'];
export type QuerySpec = S['QuerySpec'];
export type QueryResult = S['QueryResult'];
export type QueryRow = S['QueryRow'];
export type Column = S['Column'];
export type Filter = S['Filter'];
export type SavedView = S['View']; // View is the page's own state below
export type ViewList = S['ViewList'];

export type Unit = 'count' | 'usd' | 'ratio' | 'ms';
export type RangeName = '24h' | '7d' | '30d';
export type Interval = 'hour' | 'day' | 'week';
export type Compare = 'previous' | 'week';
type Grain = 'attempts' | 'calls' | 'both';

export interface Measure { name: string; label: string; unit: Unit; grain: Grain; additive: boolean }

// measureLabel is how a measure reads: _usd and _ms dropped, _ a space, the first letter upper case.
export function measureLabel(name: string): string {
  return words(name.replace(/_(usd|ms)$/, ''));
}

// words is a name as words: - and _ as spaces, ttft in capitals, the first letter upper case.
// "cost-by-operation" is "Cost by operation", "ttft-by-operation" is "TTFT by operation".
export function words(name: string): string {
  const w = name.replace(/[-_]/g, ' ').replace(/\bttft\b/g, 'TTFT');
  return w.charAt(0).toUpperCase() + w.slice(1);
}

// PRESETS are the names of the built-in views (internal/analytics/presets.go). The server stores no
// shared view of these names and refuses to change or delete them.
const PRESETS = ['cost-by-operation', 'errors-by-vendor', 'p95-latency-by-model', 'cache-share-by-operation',
  'wasted-cost-by-vendor', 'ttft-by-operation', 'unpriced-calls-by-model', 'price-drift-by-model', 'cost-per-trace-by-name',
  'tool-errors-by-tool', 'slowest-steps-by-name'];

// isPreset reports whether v is a preset: a shared view (no owner) with a preset's name.
export function isPreset(v: { name: string; owner: string }): boolean {
  return v.owner === '' && PRESETS.includes(v.name);
}

// The measure catalog of spec 3.6 (internal/core/observability.go): name, unit, grain, adds up.
const CATALOG: [string, Unit, Grain, boolean][] = [
  ['cost_usd', 'usd', 'both', true], ['calls', 'count', 'both', true], ['errors', 'count', 'attempts', true],
  ['attempts', 'count', 'attempts', true], ['failed_calls', 'count', 'calls', true], ['error_rate', 'ratio', 'calls', false],
  ['fallback_rate', 'ratio', 'calls', false], ['wasted_cost_usd', 'usd', 'attempts', true], ['cost_per_call_usd', 'usd', 'calls', false],
  ['input_tokens', 'count', 'attempts', true], ['cache_read_tokens', 'count', 'attempts', true],
  ['cache_write_tokens', 'count', 'attempts', true], ['cache_write_long_tokens', 'count', 'attempts', true],
  ['reasoning_tokens', 'count', 'attempts', true], ['output_tokens', 'count', 'attempts', true], ['units', 'count', 'attempts', true],
  ['cache_share', 'ratio', 'attempts', false], ['cache_savings_usd', 'usd', 'attempts', true],
  ['cache_write_premium_usd', 'usd', 'attempts', true], ['latency_p50_ms', 'ms', 'attempts', false],
  ['latency_p95_ms', 'ms', 'attempts', false], ['latency_p99_ms', 'ms', 'attempts', false], ['call_latency_p95_ms', 'ms', 'calls', false],
  ['ttft_p50_ms', 'ms', 'attempts', false], ['ttft_p95_ms', 'ms', 'attempts', false], ['truncated_share', 'ratio', 'attempts', false],
  ['unpriced_calls', 'count', 'attempts', true], ['price_drift', 'ratio', 'attempts', false],
];
export const MEASURES: Measure[] = CATALOG.map(([name, unit, grain, additive]) => ({ name, label: measureLabel(name), unit, grain, additive }));
// The dimensions a query breaks down by; the label is the name with _ as a space.
export const BYS: { name: string; label: string }[] = ['operation', 'group', 'variant', 'model', 'vendor', 'vendor_model', 'tier',
  'attempt', 'status', 'error_kind', 'cache_status', 'thinking_sent', 'prompt', 'finish_reason', 'stream', 'tenant', 'entity', 'caller',
  'source', 'trusted', 'session_id', 'run', 'experiment', 'lane', 'payer', 'family'].map((name) => ({ name, label: name.replace(/_/g, ' ') }));
export interface Range { name: string; label: string; hours: number; interval: Interval }
// The time ranges the switch offers and the bucket each draws with. A saved view can bring another window.
export const RANGES: (Range & { name: RangeName })[] = [
  { name: '24h', label: '24 hours', hours: 24, interval: 'hour' },
  { name: '7d', label: '7 days', hours: 168, interval: 'day' },
  { name: '30d', label: '30 days', hours: 720, interval: 'day' },
];
export const SERIES = 8; // the chart's top series; the rest is Others
export const OTHER = '_other'; // the key of the row that folds the rest

const HOUR = 3_600_000;
const STEP: Record<Interval, number> = { hour: HOUR, day: 24 * HOUR, week: 168 * HOUR };
const DEFAULT: View = { measure: 'cost_usd', by: 'operation', range: '24h' };
// WINDOW is a relative range as a saved view keeps it: a whole number of minutes, hours or days.
const WINDOW = /^([1-9]\d{0,5})([mhd])$/;

// View is what the page shows, read from and written to the hash query: measure, by and range (a
// window, "24h"), and where, compare, order ("change"), grain, view (a saved view's name) and a fixed
// since and until, each left out when absent.
export interface View {
  measure: string;
  by: string;
  range: string;
  where?: string;
  compare?: Compare;
  order?: 'change';
  grain?: 'attempts' | 'calls';
  view?: string;
  since?: string;
  until?: string;
}

const isTime = (s: string | null): s is string => !!s && !Number.isNaN(Date.parse(s));

// viewFrom reads the view; unknown or missing values fall back to cost_usd, operation, 24h and nothing else.
export function viewFrom(query: URLSearchParams): View {
  const pick = <T extends string>(key: string, names: T[], fallback: T): T => {
    const v = query.get(key);
    return names.find((n) => n === v) ?? fallback;
  };
  const range = query.get('range') ?? '';
  const v: View = {
    measure: pick('measure', MEASURES.map((m) => m.name), DEFAULT.measure),
    by: pick('by', BYS.map((b) => b.name), DEFAULT.by),
    range: WINDOW.test(range) ? range : DEFAULT.range,
  };
  const where = query.get('where');
  if (where) v.where = where;
  const compare = pick<Compare | ''>('compare', ['previous', 'week'], '');
  if (compare) {
    v.compare = compare;
    if (query.get('order') === 'change') v.order = 'change';
  }
  const grain = pick<'attempts' | 'calls' | ''>('grain', ['attempts', 'calls'], '');
  if (grain) v.grain = grain;
  const name = query.get('view');
  if (name) v.view = name;
  const since = query.get('since');
  const until = query.get('until');
  if (isTime(since)) {
    v.range = DEFAULT.range;
    v.since = since;
    if (isTime(until) && Date.parse(until) > Date.parse(since)) v.until = until;
  }
  return v;
}

// viewQuery writes the view as a hash query, defaults left out: "measure=errors&by=vendor&range=7d".
export function viewQuery(v: View): string {
  const q = new URLSearchParams();
  if (v.measure !== DEFAULT.measure) q.set('measure', v.measure);
  if (v.by !== DEFAULT.by) q.set('by', v.by);
  if (!v.since && v.range !== DEFAULT.range) q.set('range', v.range);
  if (v.where) q.set('where', v.where);
  if (v.compare) q.set('compare', v.compare);
  if (v.compare && v.order) q.set('order', v.order);
  if (v.grain) q.set('grain', v.grain);
  if (v.view) q.set('view', v.view);
  if (v.since) q.set('since', v.since);
  if (v.since && v.until) q.set('until', v.until);
  return q.toString();
}

export function measureOf(name: string): Measure {
  return MEASURES.find((m) => m.name === name) ?? { name, label: measureLabel(name), unit: 'count', grain: 'both', additive: true };
}

// grainFor is the grain to keep when the measure changes: one the new measure reads, else none (the server picks).
export function grainFor(grain: View['grain'], measure: string): View['grain'] {
  const g = measureOf(measure).grain;
  return g === 'both' || g === grain ? grain : undefined;
}

// rangeOf is a range by its window: one of RANGES, or another window ("2h", "90d"); a bad one is 24 hours.
export function rangeOf(name: string): Range {
  const known = RANGES.find((r) => r.name === name);
  const m = WINDOW.exec(name);
  if (known || !m) return known ?? RANGES[0];
  const n = Number(m[1]);
  const hours = m[2] === 'm' ? n / 60 : m[2] === 'h' ? n : 24 * n;
  const unit = { m: 'minute', h: 'hour', d: 'day' }[m[2] as 'm' | 'h' | 'd'];
  return { name, label: `${n} ${unit}${n === 1 ? '' : 's'}`, hours, interval: hours <= 48 ? 'hour' : 'day' };
}

// titleFor is the title built from the pickers: "Cost by operation", "Errors by vendor".
export function titleFor(v: View): string {
  return `${measureOf(v.measure).label} by ${BYS.find((b) => b.name === v.by)?.label ?? v.by}`;
}

const same = (a: string | undefined, b: string | undefined) => (a ?? '') === (b ?? '');
const sameList = (a: string[] | undefined, b: string[]) => (a ?? []).join(' ') === b.join(' ');

// titleOf is the page title: the words of the first analytics view whose query has the page's
// measures, by, where, grain and compare (empty and absent equal), else titleFor.
export function titleOf(v: View, views: SavedView[]): string {
  const match = views.find(({ page, query: q }) => page === 'analytics' && sameList(q.measures, [v.measure]) && sameList(q.by, [v.by]) &&
    same(q.where, v.where) && same(q.grain, v.grain) && same(q.compare, v.compare));
  return match ? words(match.name) : titleFor(v);
}

// iso is a time in RFC 3339 UTC without milliseconds: "2026-11-24T11:00:00Z".
function iso(ms: number): string {
  return new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');
}

// windowFor is the query window. A fixed range is its since and until (until now's next hour when it
// has none). A relative one of whole buckets (24h, 7d) ends at now rounded up to the next bucket start;
// another (30m, 90m, 50h) ends at now. Each starts its length before its end.
export function windowFor(v: View, now: Date): { since: string; until: string } {
  if (v.since) {
    return { since: iso(Date.parse(v.since)), until: iso(v.until ? Date.parse(v.until) : Math.floor(now.getTime() / HOUR) * HOUR + HOUR) };
  }
  const r = rangeOf(v.range);
  const step = STEP[r.interval];
  const len = r.hours * HOUR;
  const until = len % step ? now.getTime() : Math.floor(now.getTime() / step) * step + step;
  return { since: iso(until - len), until: iso(until) };
}

// intervalOf is the chart's bucket: hours up to 48 hours, days past that.
export function intervalOf(v: View, now: Date): Interval {
  if (!v.since) return rangeOf(v.range).interval;
  const { since, until } = windowFor(v, now);
  return Date.parse(until) - Date.parse(since) <= 48 * HOUR ? 'hour' : 'day';
}

// rangeText says the window in words: "last 24 hours", or a fixed range "Nov 1 - Nov 11".
export function rangeText(v: View, now: Date): string {
  if (!v.since) return `last ${rangeOf(v.range).label}`;
  const { since, until } = windowFor(v, now);
  const at = (t: string) => (intervalOf(v, now) === 'hour' ? `${dateShort(t)} ${timeOfDay(t).slice(0, 5)}` : dateShort(t));
  return `${at(since)} - ${at(until)}`;
}

// queryOf is the page's query without a window: one measure by one dimension, where, grain, and
// compare with its order (-<measure> for Value, delta:<measure> for Change).
export function queryOf(v: View): QuerySpec {
  const q: QuerySpec = { measures: [v.measure], by: [v.by] };
  if (v.where) q.where = v.where;
  if (v.grain) q.grain = v.grain;
  if (v.compare) {
    q.compare = v.compare;
    q.order = (v.order === 'change' ? 'delta:' : '-') + v.measure;
  }
  return q;
}

// specs are the two queries of a view: the series (with interval) and the table (without), both the
// page's query, or { saved } when a saved view is open, with since, until and limit: SERIES. Ordered by
// change, only the table follows the order: the series still draws the top SERIES keys by value, so the
// biggest keys get their own lines and do not fold into Others.
export function specs(v: View, now: Date): { series: QuerySpec; table: QuerySpec } {
  const { since, until } = windowFor(v, now);
  const table: QuerySpec = { ...(v.view ? { saved: v.view } : queryOf(v)), since, until, limit: SERIES };
  const series: QuerySpec = { ...table, interval: intervalOf(v, now) };
  if (v.compare && v.order === 'change') series.order = '-' + v.measure;
  return { series, table };
}

// saveQuery is the query a saved view keeps: the page's, with a relative range as window ("7d"), so
// the view keeps showing the last 7 days, or a fixed range as since and until.
export function saveQuery(v: View): QuerySpec {
  const q = queryOf(v);
  if (!v.since) q.window = v.range;
  else {
    q.since = iso(Date.parse(v.since));
    if (v.until) q.until = iso(Date.parse(v.until));
  }
  return q;
}

// fromSaved is the page a saved view opens: its measure, by, where, grain, compare and order, and its
// range (a window, or a fixed since and until; with neither the page keeps its own). Only a view the page
// draws as it is runs by name (saved): one measure and one dimension the pickers have, the attempts or
// calls grain, and no interval (sent by name, the table query would keep it and come back split by
// time). Any other opens as its first measure by its first dimension, without saved.
export function fromSaved(s: SavedView, cur: View): View {
  const q = s.query;
  const v: View = { measure: q.measures?.[0] ?? cur.measure, by: q.by?.[0] ?? cur.by, range: cur.range };
  if (q.where) v.where = q.where;
  if (q.grain === 'attempts' || q.grain === 'calls') v.grain = q.grain;
  if (q.compare) v.compare = q.compare;
  if (q.compare && q.order?.startsWith('delta:')) v.order = 'change';
  const drawable = q.measures?.length === 1 && q.by?.length === 1 && !q.interval &&
    MEASURES.some((m) => m.name === v.measure) && BYS.some((b) => b.name === v.by) &&
    (!q.grain || q.grain === 'attempts' || q.grain === 'calls');
  if (drawable) v.view = s.name;
  if (q.window && WINDOW.test(q.window)) v.range = q.window;
  else if (q.since || cur.since) {
    v.since = q.since ?? cur.since;
    v.until = q.since ? q.until : cur.until;
    if (!v.until) delete v.until;
  }
  return v;
}

// savedNamed is the view the server runs for a name (internal/api/views.go, findView): the caller's own,
// else the shared one or the preset. views is GET /admin/v1/views, every page: it holds no one else's.
export function savedNamed(name: string, views: SavedView[]): SavedView | undefined {
  return views.find((v) => v.name === name && v.owner !== '') ?? views.find((v) => v.name === name && v.owner === '');
}

// openSaved is the page picking s opens: fromSaved, without saved when a view of the caller's own with
// the same name hides s, since the server would run that one instead.
export function openSaved(s: SavedView, views: SavedView[], cur: View): View {
  const v = fromSaved(s, cur);
  if (savedNamed(s.name, views)?.owner !== s.owner) delete v.view;
  return v;
}

// fixView is the page an address's view opens, or null when the page shows it already: a name with no
// analytics view drops view, and a view whose measure, by, where, compare, order or grain the address
// does not hold opens again, so the pickers, the title and the drill-through match what the server runs.
export function fixView(v: View, views: SavedView[]): View | null {
  if (!v.view) return null;
  const s = savedNamed(v.view, views);
  if (s?.page !== 'analytics') return { ...v, view: undefined };
  const want = fromSaved(s, v);
  return (['measure', 'by', 'where', 'compare', 'order', 'grain', 'view'] as const).every((k) => want[k] === v[k]) ? null : want;
}

// The filter terms live with the grammar in ui/filter.ts; whoever imported them from here still can.
export { quote, termOf };

// FAILS is the term a measure that counts failures or cuts adds to a drill-through.
const FAILS: Record<string, string> = {
  errors: '-status:ok', failed_calls: '-status:ok', error_rate: '-status:ok', wasted_cost_usd: '-status:ok',
  truncated_share: 'finish_reason:length',
};

// Drill is a row or a chart point: the page's where, the row's key per by dimension, the measure, the
// window, and a bucket for a chart point. others are the keys the chart names, for the Others row.
export interface Drill {
  where?: string;
  by: string[];
  keys: string[];
  measure: string;
  since: string;
  until: string;
  bucket?: { start: string; interval: Interval };
  others?: string[];
}

// drillQuery is the call list of a row or a chart point, as GET /admin/v1/calls takes it: q in the filter
// grammar, since and until in RFC 3339. q is the page's where, a term per by dimension of the row, and the
// measure's failure term. The Others row (_other) names no key: with others it excludes the named keys
// (-vendor:fake-a,fake-b), and without them it adds no term. A chart point, or a time key in by, narrows
// the window to its bucket.
export function drillQuery(o: Drill): { q: string; since: string; until: string } {
  let { since, until } = o;
  const narrow = (start: string, interval: Interval) => {
    const t = Date.parse(start);
    since = iso(t);
    until = iso(t + STEP[interval]);
  };
  const terms = o.where?.trim() ? [o.where.trim()] : [];
  o.by.forEach((dim, i) => {
    const key = o.keys[i] ?? '';
    if (Object.hasOwn(STEP, dim)) narrow(key, dim as Interval);
    else if (key !== OTHER) terms.push(`${dim}:${quote(key)}`);
    else if (o.others?.length) terms.push(termOf({ key: dim, op: 'eq', values: o.others, negate: true }));
  });
  const fails = lookup(FAILS, o.measure);
  if (fails) terms.push(fails);
  if (o.bucket) narrow(o.bucket.start, o.bucket.interval);
  return { q: terms.join(' '), since, until };
}

// drillHref is drillQuery as a link to the call list: #/calls?q=<grammar>&since=<RFC 3339>&until=<RFC 3339>.
export function drillHref(o: Drill): string {
  const { q, since, until } = drillQuery(o);
  const e = encodeURIComponent;
  return `#/calls?q=${e(q)}&since=${e(since)}&until=${e(until)}`;
}

// An error rate counts the calls that ended failed or refused, and the call list has no filter for how a call
// ended: GET /admin/v1/calls filters attempts. So the link of an error rate lists every call with an attempt that
// failed, also one the next vendor then answered, and the number under the rate says so. failedAttemptSpec counts
// those calls for the list's own filter and window (drillQuery, with its -status:ok): at the attempts grain calls
// is the distinct calls of the attempts that pass the filter. failedAttemptWords writes the count.
export function failedAttemptSpec(o: { q: string; since: string; until?: string }): QuerySpec {
  return { grain: 'attempts', measures: ['calls'], where: o.q, since: o.since, ...(o.until ? { until: o.until } : {}) };
}

export const failedAttemptWords = (n: number): string => `${count(n)} ${n === 1 ? 'call' : 'calls'} with a failed attempt`;

// listsFailed says whether the call list behind a measure is that one, the attempts that failed: a link to it then
// says so (FAILED_CALLS), since the calls it lists are not the number the chart draws.
export const listsFailed = (measure: string): boolean => lookup(FAILS, measure) === '-status:ok';
export const FAILED_CALLS = 'calls with a failed attempt';

// useFailedAttempts is that count for a link, n, and its words, once it is read: none for no link (null), while it
// loads (loading) and when it could not be read, where the tile keeps what it said before.
export function useFailedAttempts(o: { q: string; since: string; until?: string } | null): { n?: number; words?: string; loading: boolean } {
  const res = useQuery(o === null ? null : failedAttemptSpec(o));
  const n = res.data?.totals.values[0];
  return typeof n === 'number' ? { n, words: failedAttemptWords(n), loading: false } : { loading: res.loading };
}

// buckets lists every bucket start in [since, until) for the interval, in RFC 3339 UTC, from the
// start of the bucket since is in (a window of a saved view need not start on one).
export function buckets(since: string, until: string, interval: Interval): string[] {
  const out: string[] = [];
  const end = Date.parse(until);
  for (let t = Math.floor(Date.parse(since) / STEP[interval]) * STEP[interval]; t < end; t += STEP[interval]) out.push(iso(t));
  return out;
}

// lastOpen reports whether the last bucket, cut at until, ends after now: its calls are still coming
// in, so its value is a part of what the bucket will hold (today's day, this hour).
export function lastOpen(bks: string[], until: string, interval: Interval, now: Date): boolean {
  if (!bks.length) return false;
  return Math.min(Date.parse(bks[bks.length - 1]) + STEP[interval], Date.parse(until)) > now.getTime();
}

// Series is one line of the chart: its key ("_other" for Others) and one value per bucket (0 where the
// answer has no row: a bucket with no calls). keys are in the order the series query ranked them, Others last.
export interface Series { key: string; values: number[] }

// seriesFrom turns the series answer, rows of [key, bucket], into one line per key. The keys keep the
// order of the answer's rows, which the server ranks by their window total; _other goes last. Past
// SERIES keys, the rest are added to Others, so the chart never draws more than SERIES lines and Others.
export function seriesFrom(res: QueryResult, buckets: string[]): Series[] {
  const at = new Map(buckets.map((b, i) => [Date.parse(b), i]));
  const lines = new Map<string, number[]>();
  for (const row of res.rows) {
    const key = row.keys[0] ?? '';
    const i = at.get(Date.parse(row.keys[1] ?? ''));
    let line = lines.get(key);
    if (!line) {
      line = new Array<number>(buckets.length).fill(0);
      lines.set(key, line);
    }
    if (i !== undefined) line[i] += row.values[0] ?? 0;
  }
  const out: Series[] = [];
  let other: number[] | undefined = lines.get(OTHER);
  for (const [key, values] of lines) {
    if (key === OTHER) continue;
    if (out.length < SERIES) {
      out.push({ key, values });
      continue;
    }
    other ??= new Array<number>(buckets.length).fill(0);
    values.forEach((v, i) => (other![i] += v));
  }
  if (other) out.push({ key: OTHER, values: other });
  return out;
}

// Line is one measure of a series answer for one key ("" when the answer has no key column): one value per
// bucket, null where there is none.
export interface Line { key: string; values: (number | null)[] }

// measureAt is the place of a measure among an answer's values: its column among the measure columns. A
// measure the answer does not name, or none, is the first.
export function measureAt(res: QueryResult, measure?: string): number {
  const i = res.columns.filter((c) => c.kind === 'measure').findIndex((c) => c.name === measure);
  return i < 0 ? 0 : i;
}

// linesFrom reads one measure of a series answer by its columns, so it reads an answer with no grouping and
// one with several measures: one line per key in the order of the answer's rows, _other last. A bucket with
// no row is 0 for a measure that adds up and null (a gap) for one that does not. An answer that names no
// column is read as [key, time], or [time] alone. With before it reads each row's previous in place of its
// values: the window before, bucket by bucket, which an answer asked with compare carries.
export function linesFrom(res: QueryResult, buckets: string[], measure?: string, before = false): Line[] {
  const keyCols = res.columns.filter((c) => c.kind !== 'measure');
  const time = keyCols.findIndex((c) => c.kind === 'time');
  const by = keyCols.findIndex((c) => c.kind === 'key');
  const at = measureAt(res, measure);
  const col = res.columns.filter((c) => c.kind === 'measure')[at];
  const fill = (col?.additive ?? measureOf(measure ?? col?.name ?? '').additive) ? 0 : null;
  const index = new Map(buckets.map((b, i) => [Date.parse(b), i]));
  const lines = new Map<string, (number | null)[]>();
  for (const row of res.rows) {
    const named = keyCols.length > 0;
    const key = named ? (by < 0 ? '' : (row.keys[by] ?? '')) : row.keys.length > 1 ? (row.keys[0] ?? '') : '';
    const t = named && time >= 0 ? row.keys[time] : row.keys[row.keys.length - 1];
    let line = lines.get(key);
    if (!line) {
      line = new Array<number | null>(buckets.length).fill(fill);
      lines.set(key, line);
    }
    const i = index.get(Date.parse(t ?? ''));
    const v = (before ? row.previous : row.values)?.[at];
    if (i !== undefined && v !== null && v !== undefined) line[i] = v;
  }
  const out = [...lines].map(([key, values]) => ({ key, values }));
  return [...out.filter((l) => l.key !== OTHER), ...out.filter((l) => l.key === OTHER)];
}

// totalOf is a measure over the whole window, every key: the answer's totals, and with compare the window
// before. An answer with no totals is 0. A total the answer holds as null stays null: the window has no value
// for the measure (a ratio or a percentile of no calls), which is not a value of 0.
export function totalOf(res: QueryResult, measure?: string): { value: number | null; previous?: number } {
  const at = measureAt(res, measure);
  const value = res.totals?.values?.[at];
  const previous = res.totals?.previous?.[at];
  return { value: value === undefined ? 0 : value, ...(previous === null || previous === undefined ? {} : { previous }) };
}

// TableRow is one line of the table: the key, its value, with compare the earlier window's value and
// the change, and its share of the total (null when the total is 0 or the measure does not add up).
// label shows "_other" as "Others" and "" as "(none)". value is null for a key the answer has no value for:
// it is drawn as the dash, never as 0, and has no share.
export interface TableRow { key: string; label: string; value: number | null; previous?: number; delta?: number; share: number | null }

// labelFor is how a key reads: "_other" is "Others" and "" is "(none)".
export function labelFor(key: string): string {
  return key === OTHER ? 'Others' : key === '' ? '(none)' : key;
}

// tableFrom turns the table answer, rows of [key], into the table's lines in the answer's order, the keys
// with no value after those that have one, Others last. The total is the answer's totals, or the sum of the
// rows when it has none. measure is the one to read when the answer has several; without it, the first.
export function tableFrom(res: QueryResult, additive = true, measure?: string): TableRow[] {
  const at = measureAt(res, measure);
  // 0 for a key with a value, 1 for one with none, 2 for Others: the sort is stable, so each keeps the answer's order.
  const place = (r: QueryRow) => (r.keys[0] === OTHER ? 2 : (r.values[at] ?? null) === null ? 1 : 0);
  const rows = [...res.rows].sort((a, b) => place(a) - place(b));
  const sum = rows.reduce((s, r) => s + (r.values[at] ?? 0), 0);
  const total = res.totals?.values?.[at] ?? sum;
  return rows.map((r) => {
    const key = r.keys[0] ?? '';
    const value = r.values[at] ?? null;
    const row: TableRow = { key, label: labelFor(key), value, share: additive && total && value !== null ? value / total : null };
    if (r.previous) row.previous = r.previous[at] ?? undefined;
    if (r.delta) row.delta = r.delta[at] ?? undefined;
    return row;
  });
}

// columnOf is the answer's column of the measure: its unit and whether it adds up, the catalog's when
// the answer names none.
export function columnOf(res: QueryResult, measure: string): { unit: Unit; additive: boolean } {
  const m = measureOf(measure);
  const c = res.columns.find((x) => x.kind === 'measure' && x.name === measure);
  const unit = ['count', 'usd', 'ratio', 'ms'].includes(c?.unit ?? '') ? (c!.unit as Unit) : m.unit;
  return { unit, additive: c?.additive ?? m.additive };
}

// formatValue writes a value in its unit: money for usd, percent for ratio, duration for ms, count for count.
// No value (null) is the dash an empty cell shows, in any unit.
export function formatValue(v: number | null, unit: Unit): string {
  if (v === null) return NONE;
  return unit === 'usd' ? money(v) : unit === 'ratio' ? percent(v) : unit === 'ms' ? duration(v) : count(v);
}

// changeText is the Change cell: always the change as a fraction of the earlier value, so the column
// reads in one unit; "new" when there is no earlier value (none or 0) and the key has one now.
export function changeText(r: TableRow): string {
  if (r.delta === undefined) return '';
  if (r.previous) return delta(r.delta / r.previous);
  return r.delta ? 'new' : delta(0);
}

const STEPS = [1, 2, 2.5, 4, 5, 10];

// niceMax is the chart's y scale: four gridlines 0, step, 2*step and 3*step = top, with top >= max
// and step a round number. A copy of the spend screen's, so the two screens do not depend on each other.
export function niceMax(max: number): { top: number; step: number } {
  if (!(max > 0)) return { top: 3, step: 1 };
  const raw = max / 3;
  const power = 10 ** Math.floor(Math.log10(raw));
  const unit = STEPS.find((s) => s * power >= raw * (1 - 1e-9)) ?? 10;
  const step = Number((unit * power).toPrecision(12));
  return { top: Number((3 * step).toPrecision(12)), step };
}

interface Answer { key: string; data?: QueryResult; error?: unknown; done: boolean }

// useQuery posts spec to /admin/v1/query, as useApi does for GET: a null spec sends nothing, a new spec
// (compared as JSON) asks again, an answer to an older spec is dropped, and reload asks again and keeps
// the data it has until the answer comes. A page that keeps its last answer on screen while a new spec
// loads holds it itself, as the analytics page does.
export function useQuery(spec: QuerySpec | null): { data?: QueryResult; error?: unknown; loading: boolean; reload(): void } {
  const key = spec === null ? null : JSON.stringify(spec);
  const [answer, setAnswer] = useState<Answer | null>(null);
  const [tick, setTick] = useState(0);

  useEffect(() => {
    if (spec === null || key === null) return;
    let live = true;
    setAnswer((a) => (a && a.key === key ? { ...a, error: undefined, done: false } : { key, done: false }));
    api.send<QueryResult>('POST', '/admin/v1/query', spec).then(
      (data) => live && setAnswer({ key, data, done: true }),
      (error: unknown) => live && setAnswer({ key, error, done: true }),
    );
    return () => {
      live = false;
    };
    // key holds the spec, so the effect runs again only when it changes.
  }, [key, tick]);

  const reload = useCallback(() => setTick((t) => t + 1), []);
  const current = answer && answer.key === key ? answer : undefined;
  return { data: current?.data, error: current?.error, loading: key !== null && !current?.done, reload };
}
