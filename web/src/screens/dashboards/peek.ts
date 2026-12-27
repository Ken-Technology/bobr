// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The pure parts of a chart opened large: its two requests, the rows of its series table, the header of its
// change column, and the list of calls behind it.
import { count } from '../../lib/format';
import { parseHash } from '../../shell/route';
import { changeText, columnOf, measureLabel, type QueryResult, tableFrom, totalOf } from '../analytics/analytics';
import { traceMeasure } from '../traces/list';
import { drillFor } from './DashChart';
import { groupOf, planFor, type Request, type Scope, type Shape } from './plan';
import type { ChartDef, Dashboard } from './presets';

// Open is how the open chart compares and ranks: against the window before or the same window a week
// earlier, its keys by value or by change.
export interface Open { compare: 'previous' | 'week'; order: 'value' | 'change' }

const firstOf = (c: ChartDef): string => c.query.measures?.[0] ?? 'calls';

// peekRequests are the open chart's requests: its plot as the card asks it, and its table, one row per key
// over the whole window, which is the only way to a ratio or a percentile per key. Both compare, and both
// rank the same way, so the plot and the table name the same keys. A chart with no plot asks once.
export function peekRequests(d: Pick<Dashboard, 'lead'>, c: ChartDef, scope: Scope, o: Open): { requests: Request[]; series: string; table: string; buckets: string[] } {
  const s = { ...scope, compare: true };
  const plot = planFor({ lead: d.lead, charts: [c] }, s);
  const flat = planFor({ lead: d.lead, charts: [{ ...c, type: 'table' }] }, s);
  const fix = (r: Request, id: string): Request =>
    ({ id, spec: { ...r.spec, compare: o.compare, ...(o.order === 'change' ? { order: `delta:${firstOf(c)}` } : {}) } });
  const series = fix(plot.requests[0], 'series');
  const table = fix(flat.requests[0], 'table');
  const one = JSON.stringify(series.spec) === JSON.stringify(table.spec);
  return { requests: one ? [series] : [series, table], series: 'series', table: one ? 'series' : 'table', buckets: plot.buckets };
}

// SeriesRow is a line of the series table: a key of the grouping, or a measure of a chart of several, with
// its value over the window (null when the answer has none for it), its share of the whole (a measure that
// adds up only), the earlier window's value and the change in words. all marks the last line, the whole window.
export interface SeriesRow { key: string; label: string; value: number | null; share: number | null; previous?: number; change: string; all?: boolean }

export function seriesRows(c: ChartDef, scope: Scope, res: QueryResult): SeriesRow[] {
  const measures = c.query.measures?.length ? c.query.measures : ['calls'];
  // whole is a measure over the whole window. As the last line of a split chart it is every call, with its share.
  const whole = (m: string, label: string, all?: { share: number | null }): SeriesRow => {
    const t = totalOf(res, m);
    // No change is worked out from a window with no value.
    const delta = t.previous === undefined || t.value === null ? undefined : t.value - t.previous;
    return { key: all ? '' : m, label, value: t.value, share: all ? all.share : null, previous: t.previous,
      change: changeText({ key: '', label: '', value: t.value, share: null, previous: t.previous, delta }), ...(all ? { all: true } : {}) };
  };
  if (measures.length > 1) return measures.map((m) => whole(m, measureLabel(m)));
  const m = measures[0];
  const every = traceMeasure(m) ? 'All traces' : 'All calls';
  if (!groupOf(c, scope)) return [whole(m, every, { share: null })];
  const additive = columnOf(res, m).additive;
  const rows = tableFrom(res, additive, m).map((r) => ({ key: r.key, label: r.label, value: r.value, share: r.share, previous: r.previous, change: changeText(r) }));
  return [...rows, whole(m, every, { share: additive ? 1 : null })];
}

// against is the header of the change column: "Against the 7 days before", "Against the 24 hours before",
// "Against a week earlier". A window that is no whole number of hours is "the window before".
export function against(scope: Pick<Scope, 'since' | 'until'>, o: Open): string {
  if (o.compare === 'week') return 'Against a week earlier';
  const hours = (Date.parse(scope.until) - Date.parse(scope.since)) / 3_600_000;
  if (!Number.isInteger(hours) || hours <= 0) return 'Against the window before';
  return hours > 24 && hours % 24 === 0 ? `Against the ${count(hours / 24)} days before` : `Against the ${count(hours)} hours before`;
}

// slowTerm narrows the calls behind a latency or a time-to-first-token chart to the slow ones: those at or
// over the value drawn, a p95's own calls.
export function slowTerm(measure: string, value: number): string {
  const key = /^(call_)?latency_/.test(measure) ? 'latency' : measure.startsWith('ttft_') ? 'ttft' : '';
  return key && value > 0 ? `${key}:>=${Math.round(value)}` : '';
}

// behind is the list behind the open chart, or behind one line of its table: the link to it, and for calls
// the query of GET /admin/v1/calls that lists them here. A trace measure's list is the trace list: a link only.
export function behind(c: ChartDef, shape: Shape, scope: Scope, at: { key?: string; value?: number | null } = {}):
  { traces: boolean; href: string; query?: { q: string; since: string; until: string } } {
  const many = (c.query.measures?.length ?? 0) > 1;
  const measure = many && at.key ? at.key : firstOf(c);
  const link = drillFor(c, shape, scope, at.key === undefined ? {} : { key: at.key });
  if (traceMeasure(measure)) return { traces: true, href: link };
  const read = parseHash(link).query;
  // A line with no value has no slow calls to narrow to: its own calls, all of them.
  const q = [read.get('q') ?? '', slowTerm(measure, (at.value === undefined ? shape.total : at.value) ?? 0)].filter(Boolean).join(' ');
  const since = read.get('since') ?? scope.since;
  const until = read.get('until') ?? scope.until;
  const e = encodeURIComponent;
  return { traces: false, href: `#/calls?q=${e(q)}&since=${e(since)}&until=${e(until)}`, query: { q, since, until } };
}
