// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The analytics screen's data side: the view in the address, the two queries a view sends to
// POST /admin/v1/query, and what the chart and the table draw from the answers. Everything but
// useQuery is pure, so the page only renders what these functions return.
import { useCallback, useEffect, useState } from 'react';
import { api } from '../../api/client';
import type { components } from '../../api/schema';
import { count, money } from '../../lib/format';

type S = components['schemas'];
export type QuerySpec = S['QuerySpec'];
export type QueryResult = S['QueryResult'];
export type QueryRow = S['QueryRow'];

export type Unit = 'count' | 'usd';
export type RangeName = '24h' | '7d' | '30d';
export type Interval = 'hour' | 'day';

// The measures and breakdowns the page offers: what the server answers today (task 03). Task 20 adds more.
export const MEASURES: { name: string; label: string; unit: Unit }[] = [
  { name: 'cost_usd', label: 'Cost', unit: 'usd' },
  { name: 'calls', label: 'Calls', unit: 'count' },
  { name: 'errors', label: 'Errors', unit: 'count' },
  { name: 'attempts', label: 'Attempts', unit: 'count' },
];
export const BYS: { name: string; label: string }[] = [
  { name: 'operation', label: 'operation' },
  { name: 'group', label: 'group' },
  { name: 'model', label: 'model' },
  { name: 'vendor', label: 'vendor' },
];
// The time ranges and the bucket each draws with.
export const RANGES: { name: RangeName; label: string; hours: number; interval: Interval }[] = [
  { name: '24h', label: '24 hours', hours: 24, interval: 'hour' },
  { name: '7d', label: '7 days', hours: 168, interval: 'day' },
  { name: '30d', label: '30 days', hours: 720, interval: 'day' },
];
export const SERIES = 8; // the chart's top series; the rest is Others
export const OTHER = '_other'; // the key of the row that folds the rest

const HOUR = 3_600_000;
const STEP: Record<Interval, number> = { hour: HOUR, day: 24 * HOUR };
const DEFAULT: View = { measure: 'cost_usd', by: 'operation', range: '24h' };

// View is what the page shows, read from and written to the hash query (measure, by, range).
export interface View { measure: string; by: string; range: RangeName }

// viewFrom reads the view; unknown or missing values fall back to cost_usd, operation, 24h.
export function viewFrom(query: URLSearchParams): View {
  const pick = <T extends string>(key: string, names: T[], fallback: T): T => {
    const v = query.get(key);
    return names.find((n) => n === v) ?? fallback;
  };
  return {
    measure: pick('measure', MEASURES.map((m) => m.name), DEFAULT.measure),
    by: pick('by', BYS.map((b) => b.name), DEFAULT.by),
    range: pick('range', RANGES.map((r) => r.name), DEFAULT.range),
  };
}

// viewQuery writes the view as a hash query, defaults left out: "measure=errors&by=vendor&range=7d".
export function viewQuery(v: View): string {
  const q = new URLSearchParams();
  if (v.measure !== DEFAULT.measure) q.set('measure', v.measure);
  if (v.by !== DEFAULT.by) q.set('by', v.by);
  if (v.range !== DEFAULT.range) q.set('range', v.range);
  return q.toString();
}

export function measureOf(name: string): { name: string; label: string; unit: Unit } {
  return MEASURES.find((m) => m.name === name) ?? { name, label: name, unit: 'count' };
}

export function rangeOf(name: RangeName): (typeof RANGES)[number] {
  return RANGES.find((r) => r.name === name) ?? RANGES[0];
}

// titleFor is the page title: "Cost by operation", "Errors by vendor".
export function titleFor(v: View): string {
  return `${measureOf(v.measure).label} by ${BYS.find((b) => b.name === v.by)?.label ?? v.by}`;
}

// iso is a time in RFC 3339 UTC without milliseconds: "2026-11-24T11:00:00Z".
function iso(ms: number): string {
  return new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');
}

// windowFor is the query window: until is now rounded up to the next bucket start, since is until minus the range.
export function windowFor(v: View, now: Date): { since: string; until: string } {
  const r = rangeOf(v.range);
  const step = STEP[r.interval];
  const until = Math.floor(now.getTime() / step) * step + step;
  return { since: iso(until - r.hours * HOUR), until: iso(until) };
}

// specs are the two queries of a view: the series (with interval) and the table (without), both
// { measures: [measure], by: [by], since, until, limit: SERIES }.
export function specs(v: View, now: Date): { series: QuerySpec; table: QuerySpec } {
  const { since, until } = windowFor(v, now);
  const table: QuerySpec = { measures: [v.measure], by: [v.by], since, until, limit: SERIES };
  return { series: { ...table, interval: rangeOf(v.range).interval }, table };
}

// buckets lists every bucket start in [since, until) for the interval, in RFC 3339 UTC.
export function buckets(since: string, until: string, interval: Interval): string[] {
  const out: string[] = [];
  const end = Date.parse(until);
  for (let t = Date.parse(since); t < end; t += STEP[interval]) out.push(iso(t));
  return out;
}

// Series is one line of the chart: its key ("_other" for Others) and one value per bucket (0 where the
// answer has no row: a bucket with no calls). keys are in the order the table query ranked them, Others last.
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

// TableRow is one line of the table: the key, its value, and its share of the total (null when the
// total is 0). label shows "_other" as "Others" and "" as "(none)".
export interface TableRow { key: string; label: string; value: number; share: number | null }

// labelFor is how a key reads: "_other" is "Others" and "" is "(none)".
export function labelFor(key: string): string {
  return key === OTHER ? 'Others' : key === '' ? '(none)' : key;
}

// tableFrom turns the table answer, rows of [key], into the table's lines in the answer's order, Others
// last. The total is the answer's totals, or the sum of the rows when it has none.
export function tableFrom(res: QueryResult): TableRow[] {
  const rows = [...res.rows].sort((a, b) => Number(a.keys[0] === OTHER) - Number(b.keys[0] === OTHER));
  const sum = rows.reduce((s, r) => s + (r.values[0] ?? 0), 0);
  const total = res.totals?.values?.[0] ?? sum;
  return rows.map((r) => {
    const key = r.keys[0] ?? '';
    const value = r.values[0] ?? 0;
    return { key, label: labelFor(key), value, share: total ? value / total : null };
  });
}

// formatValue writes a value in its unit: money for usd, count for count.
export function formatValue(v: number, unit: Unit): string {
  return unit === 'usd' ? money(v) : count(v);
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
