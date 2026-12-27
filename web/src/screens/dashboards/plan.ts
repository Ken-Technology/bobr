// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The plan of a dashboard: the fewest POST /admin/v1/query requests that answer all its charts, and the
// reader that turns an answer into what one chart draws. A query has one grain, one grouping, one filter and
// is a series or a table, so the charts that agree on those four share a request, each a column of its
// answer. A preset comes to two requests. Everything here is pure.
import {
  buckets as bucketsOf, BYS, columnOf, type Interval, intervalOf, labelFor, linesFrom, measureLabel, measureOf, OTHER, type QueryResult, type QuerySpec,
  tableFrom, totalOf, type Unit, windowFor,
} from '../analytics/analytics';
import { TRACE_BYS, traceMeasure } from '../traces/list';
import type { ChartDef, Dashboard } from './presets';

// Scope is what the whole dashboard shares: the window and its bucket, the Group by (a dimension, null for
// none, undefined for each chart's own), the filter, and whether to ask the window before too.
export interface Scope { since: string; until: string; interval: Interval; by?: string | null; where?: string; compare?: boolean }
export interface Request { id: string; spec: QuerySpec }
// Plan is the requests in the order to send them, the request each chart reads (by chart key), and the
// bucket starts of the window.
export interface Plan { requests: Request[]; of: Record<string, string>; buckets: string[] }

// LIMIT is the keys a grouped chart names; the server folds the rest into _other.
export const LIMIT = 8;

type Side = NonNullable<QuerySpec['grain']>;

// windowOf is the window and the bucket of a range ("24h", "7d", "30d", any window a saved view holds), or of
// fixed dates: whole buckets, the last one still open.
export function windowOf(o: { range: string; since?: string; until?: string }, now: Date): Pick<Scope, 'since' | 'until' | 'interval'> {
  const v = { measure: 'calls', by: 'operation', range: o.range, since: o.since, until: o.until };
  return { ...windowFor(v, now), interval: intervalOf(v, now) };
}

// sideOf is the grain a chart needs: its query's own, else the grain of its first measure that only one grain
// reads. A chart of measures both ledger grains read needs none.
function sideOf(c: ChartDef): Side | undefined {
  if (c.query.grain) return c.query.grain;
  for (const m of c.query.measures ?? []) {
    const trace = traceMeasure(m)?.grain;
    if (trace) return trace;
    const g = measureOf(m).grain;
    if (g !== 'both') return g;
  }
  return undefined;
}

// hasDim says a chart's grain has the dimension: a trace or span chart its grain's own, any other the ledger's.
function hasDim(c: ChartDef, by: string): boolean {
  const side = sideOf(c);
  return side === 'traces' || side === 'spans' ? TRACE_BYS.some((b) => b.grain === side && b.name === by) : BYS.some((b) => b.name === by);
}

// groupOf is the dimension a chart's request is grouped by: its own when it is pinned or the dashboard leaves
// each chart its own, else the dashboard's, which may be none. A dashboard's dimension the chart's grain does
// not have (operation, for a chart of traces) leaves the chart its own: the server refuses the other. A chart
// of several measures is a line per measure and is never grouped: a ratio or a percentile asked per key cannot
// be added up into the measure's line.
export function groupOf(c: ChartDef, scope: Scope): string | undefined {
  if ((c.query.measures?.length ?? 0) > 1) return undefined;
  const own = c.query.by?.[0];
  if (c.pinned || scope.by === undefined) return own;
  if (scope.by === null) return undefined;
  return hasDim(c, scope.by) ? scope.by : own;
}

// whereOf is the filter a chart's request runs with: the dashboard's, then the chart's own.
export function whereOf(c: ChartDef, scope: Scope): string {
  return [scope.where, c.query.where].map((w) => w?.trim()).filter(Boolean).join(' ');
}
const timed = (c: ChartDef): boolean => c.type === 'line';
// slotOf is what charts must agree on, the grain aside, to share a request.
const slotOf = (c: ChartDef, scope: Scope): string => JSON.stringify([groupOf(c, scope) ?? '', whereOf(c, scope), timed(c)]);

export function planFor(d: Pick<Dashboard, 'lead' | 'charts'>, scope: Scope): Plan {
  // The grains each slot needs. A chart that needs none rides the calls request of its slot when there is
  // one, else the attempts one.
  const needed = new Map<string, Set<Side>>();
  for (const c of d.charts) {
    const side = sideOf(c);
    const slot = slotOf(c, scope);
    if (side) needed.set(slot, (needed.get(slot) ?? new Set<Side>()).add(side));
  }
  // The lead goes first in a ledger request whose grain reads it: a query of one grain refuses a measure of
  // the other, and a ledger query knows no trace measure.
  const leadGrain = traceMeasure(d.lead) ? undefined : measureOf(d.lead).grain;
  const leads = (side: Side): boolean => (side === 'attempts' || side === 'calls') && (leadGrain === 'both' || leadGrain === side);
  const requests: Request[] = [];
  const of: Record<string, string> = {};
  for (const c of d.charts) {
    const slot = slotOf(c, scope);
    const side: Side = sideOf(c) ?? (needed.get(slot)?.has('calls') ? 'calls' : 'attempts');
    const id = `${side} ${slot}`;
    let r = requests.find((x) => x.id === id);
    if (!r) {
      const by = groupOf(c, scope);
      const where = whereOf(c, scope);
      r = {
        id,
        spec: {
          // attempts is the server's default grain, so that request names none.
          ...(side === 'attempts' ? {} : { grain: side }),
          measures: leads(side) ? [d.lead] : [],
          ...(by ? { by: [by] } : {}),
          ...(where ? { where } : {}),
          since: scope.since,
          until: scope.until,
          ...(timed(c) ? { interval: scope.interval } : {}),
          ...(scope.compare ? { compare: 'previous' as const } : {}),
          limit: LIMIT,
        },
      };
      requests.push(r);
    }
    for (const m of c.query.measures ?? []) if (!r.spec.measures!.includes(m)) r.spec.measures!.push(m);
    of[c.key] = id;
  }
  // Every request ranks its keys by its first measure: the lead for the ledger's, so the cards agree on them.
  // A request with no measure at all (a chart that names none) leaves the order to the server.
  for (const r of requests) if (r.spec.measures!.length) r.spec.order = `-${r.spec.measures![0]}`;
  return { requests, of, buckets: bucketsOf(scope.since, scope.until, scope.interval) };
}

// Shape is what one chart draws from its request's answer. lines are a line chart's, in rank order; rows a
// bar list's or a table's, one per key over the window; total (and previous, with compare) the stat of its
// first measure, or of every measure summed when a chart of several draws them as the parts of one whole (the
// Tokens card: input plus output). by is the dimension of the keys when the chart is split by one. before is the window before,
// one value per bucket, for a time chart of one measure that is not split, under compare: the comparison line.
// A row's value, and the total, is null when the answer has none (a percentile of no calls): the chart draws
// the dash for it, as a line draws a gap, and never 0.
export interface Shape {
  unit: Unit;
  additive: boolean;
  by?: string;
  lines: { key: string; label: string; points: (number | null)[]; tone?: 'other' }[];
  rows: { key: string; label: string; value: number | null }[];
  total: number | null;
  previous?: number;
  before?: (number | null)[];
}

export function shapeOf(c: ChartDef, scope: Scope, res: QueryResult, buckets: string[]): Shape {
  const measures = c.query.measures?.length ? c.query.measures : [res.columns.find((x) => x.kind === 'measure')?.name ?? 'calls'];
  const first = measures[0];
  const col = columnOf(res, first);
  // An answer whose column names no unit falls back to the catalog's: a trace measure's is in the trace catalog.
  const named = res.columns.some((x) => x.kind === 'measure' && x.name === first && x.unit);
  const unit = named ? col.unit : traceMeasure(first)?.unit ?? col.unit;
  const many = measures.length > 1;
  const by = many ? undefined : groupOf(c, scope);
  let lines: Shape['lines'] = [];
  let rows: Shape['rows'] = [];
  let before: Shape['before'];
  if (timed(c) && many) {
    // One line per measure. Its request has no grouping (groupOf), so the answer's one line is the measure over
    // every call, a ratio or a percentile too. A bucket with no value stays a gap.
    lines = measures.map((m) => ({ key: m, label: measureLabel(m), points: linesFrom(res, buckets, m)[0]?.values ?? buckets.map(() => null) }));
  } else if (timed(c)) {
    lines = linesFrom(res, buckets, first).map((l) => ({
      key: l.key, label: by ? labelFor(l.key) : c.title, points: l.values, ...(l.key === OTHER ? { tone: 'other' as const } : {}),
    }));
    // The rows of a measure that adds up are the sums of its lines; a ratio or a percentile per key needs the
    // table query, which the expanded chart asks.
    if (by && col.additive) rows = lines.map((l) => ({ key: l.key, label: l.label, value: l.points.reduce<number>((s, v) => s + (v ?? 0), 0) }));
    // Under compare a chart that is not split has the window before too, when the answer's rows carry it.
    if (!by && scope.compare && res.rows.some((r) => r.previous)) before = linesFrom(res, buckets, first, true)[0]?.values;
  } else {
    // With no grouping the answer is one row with no key: the chart's own, named by its title.
    rows = tableFrom(res, col.additive, first).map(({ key, label, value }) => ({ key, label: by ? label : c.title, value }));
  }
  // Several measures that add up, in one unit, are the parts the chart stacks: its total is all of them, as drawn.
  const whole = many && measures.every((m) => columnOf(res, m).additive && columnOf(res, m).unit === unit);
  const parts = (whole ? measures : [first]).map((m) => totalOf(res, m));
  const previous = parts.every((p) => p.previous !== undefined) ? parts.reduce((s, p) => s + p.previous!, 0) : undefined;
  // A total the answer has no value for stays none; parts add up over those that have one.
  const total = parts.every((p) => p.value === null) ? null : parts.reduce((s, p) => s + (p.value ?? 0), 0);
  return {
    unit, additive: col.additive, ...(by ? { by } : {}), lines, rows, total,
    ...(previous === undefined ? {} : { previous }), ...(before ? { before } : {}),
  };
}
