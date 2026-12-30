// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The plan of a dashboard: the fewest POST /admin/v1/query requests that answer all its charts, and the
// reader that turns an answer into what one chart draws. A query has one grain, one grouping, one filter and
// is a series or a table, so the charts that agree on those four share a request, each a column of its
// answer. A sum is also read from an answer in another shape, by adding up (Read): a chart over every call from
// the answer split by a key, and a bar list from the answer over time of its own grouping. A preset comes to two
// requests, and the one that mixes chart kinds to three. Everything here is pure.
import {
  buckets as bucketsOf, BYS, columnOf, type Interval, intervalOf, labelFor, linesFrom, measureLabel, measureOf, MEASURES, OTHER, type QueryResult, type QueryRow,
  type QuerySpec, tableFrom, totalOf, type Unit, windowFor,
} from '../analytics/analytics';
import { TRACE_BYS, traceMeasure } from '../traces/list';
import type { ChartDef, Dashboard } from './presets';

// Scope is what the whole dashboard shares: the window and its bucket, the Group by (a dimension, null for
// none, undefined for each chart's own), the filter, and whether to ask the window before too.
export interface Scope { since: string; until: string; interval: Interval; by?: string | null; where?: string; compare?: boolean }
export interface Request { id: string; spec: QuerySpec }
// Read is how a chart reads an answer that was asked in another shape than its own, for a measure that adds up:
// whole adds up the keys of each bucket (a chart over every call, from the answer split by a key), range adds up
// the buckets of each key (a bar list, from the answer over time of the same grouping).
export type Read = 'whole' | 'range';
// Plan is the requests in the order to send them, the request each chart reads (by chart key), the bucket starts
// of the window, and for a chart that reads another shape of answer than its own, how (reads, by chart key). sides
// is the grain each chart's request is asked at, by chart key: a chart of a measure both ledger grains read rides
// either, and what may be added up from its answer depends on which (distinctAt).
export interface Plan { requests: Request[]; of: Record<string, string>; buckets: string[]; reads?: Record<string, Read>; sides?: Record<string, Side> }

// LIMIT is the keys a grouped chart names; the server folds the rest into _other.
export const LIMIT = 8;

export type Side = NonNullable<QuerySpec['grain']>;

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
// DISTINCT are the measures the server counts as distinct calls over the attempts (count(DISTINCT call_id) in
// internal/analytics/measures.go). A call with attempts under two keys, or in two buckets, is one call under each: a
// retry that failed then answered is a call of both statuses. So the keys of such a measure do not sum to the whole,
// nor do its buckets, whatever the catalog says of its rows. At the calls grain a row is a call and they do.
const DISTINCT = new Set(['calls', 'unpriced_calls']);
// adds says every measure of a chart is a ledger measure that adds up at the grain it is asked at: its keys, and its
// buckets, sum to the whole.
const adds = (c: ChartDef, side: Side): boolean =>
  (c.query.measures?.length ?? 0) > 0
  && c.query.measures!.every((m) => MEASURES.some((x) => x.name === m && x.additive) && !(side === 'attempts' && DISTINCT.has(m)));
// distinctAt says a chart of one measure draws a count of distinct calls: its answer's column says it adds up, and
// neither its keys nor its buckets do. side is the grain its answer was asked at, as the plan says it (Plan.sides).
// Without one it is the chart's own, and a chart that names none is taken at the attempts grain, the server's
// default: where nobody knows, nothing is added up.
export function distinctAt(c: ChartDef, side: Side | undefined = sideOf(c)): boolean {
  const measures = c.query.measures?.length ? c.query.measures : ['calls'];
  return measures.length === 1 && DISTINCT.has(measures[0]) && (side ?? 'attempts') === 'attempts';
}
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
  const sides: Record<string, Side> = {};
  // What each request is: its grain, grouping and filter, and whether it is a series.
  const shapes = new Map<string, { side: Side; by?: string; where: string; timed: boolean }>();
  for (const c of d.charts) {
    const slot = slotOf(c, scope);
    const side: Side = sideOf(c) ?? (needed.get(slot)?.has('calls') ? 'calls' : 'attempts');
    const id = `${side} ${slot}`;
    let r = requests.find((x) => x.id === id);
    if (!r) {
      const by = groupOf(c, scope);
      const where = whereOf(c, scope);
      shapes.set(id, { side, by, where, timed: timed(c) });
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
    sides[c.key] = side;
  }
  // A request whose charts all draw sums is not sent when a series split by a key, on its grain and filter, is:
  // that answer holds the same sums. A series over every call is its keys added up in each bucket, as the server
  // folds every key it does not name into Others; a table by that same key is its buckets added up. The charts
  // read that answer instead (Read), and the dashboard asks one request fewer. A chart of a count of distinct calls
  // (adds) keeps its own request: the split answer counts a call once under each key and bucket it has an attempt in.
  const reads: Record<string, Read> = {};
  for (const r of [...requests]) {
    const mine = d.charts.filter((c) => of[c.key] === r.id);
    const own = shapes.get(r.id)!;
    if (own.timed ? own.by !== undefined : own.by === undefined) continue;
    if (!mine.every((c) => adds(c, own.side))) continue;
    const host = requests.find((h) => {
      const x = shapes.get(h.id)!;
      return h !== r && x.timed && x.side === own.side && x.where === own.where && (own.timed ? x.by !== undefined : x.by === own.by);
    });
    if (!host) continue;
    for (const c of mine) {
      for (const m of c.query.measures!) if (!host.spec.measures!.includes(m)) host.spec.measures!.push(m);
      of[c.key] = host.id;
      reads[c.key] = own.timed ? 'whole' : 'range';
    }
    requests.splice(requests.indexOf(r), 1);
  }
  // Every request ranks its keys by its first measure: the lead for the ledger's, so the cards agree on them.
  // A request with no measure at all (a chart that names none) leaves the order to the server.
  for (const r of requests) if (r.spec.measures!.length) r.spec.order = `-${r.spec.measures![0]}`;
  return { requests, of, buckets: bucketsOf(scope.since, scope.until, scope.interval), ...(Object.keys(reads).length ? { reads } : {}), sides };
}

// readAs is an answer as a chart that did not ask for it reads it (Read); with no read it is the answer itself.
// whole leaves one row per bucket, the keys' values added up measure by measure, and no key column. range leaves
// one row per key, its buckets added up, ranked by the answer's first measure as the server ranks a table: the
// first LIMIT keys by name, every other one and the answer's own Others in one last Others row. A measure that does
// not add up has no sum: its value is none in every row. The window before is added up the same way, and the
// totals are the answer's own: they are over every call whatever the split.
export function readAs(read: Read | undefined, res: QueryResult): QueryResult {
  const cols = res.columns.filter((c) => c.kind !== 'measure');
  const key = cols.findIndex((c) => c.kind === 'key');
  const time = cols.findIndex((c) => c.kind === 'time');
  if (!read || key < 0 || (read === 'range' && time < 0)) return res;
  const measures = res.columns.filter((c) => c.kind === 'measure');
  const sums = measures.map((m) => m.additive ?? measureOf(m.name).additive);
  const add = (into: (number | null)[], from: (number | null)[] | undefined) => {
    sums.forEach((ok, i) => {
      const v = from?.[i];
      if (ok && v !== null && v !== undefined) into[i] = (into[i] ?? 0) + v;
    });
  };
  const none = (): (number | null)[] => measures.map(() => null);
  const rows = new Map<string, QueryRow>();
  const keep = read === 'whole' ? time : key;
  for (const r of res.rows) {
    const k = keep < 0 ? '' : (r.keys[keep] ?? '');
    let row = rows.get(k);
    if (!row) rows.set(k, row = { keys: keep < 0 ? [] : [k], values: none() });
    add(row.values, r.values);
    if (r.previous) add(row.previous ??= none(), r.previous);
  }
  const columns = res.columns.filter((c) => c.kind === 'measure' || c.kind === (read === 'whole' ? 'time' : 'key'));
  if (read === 'whole') return { ...res, columns, rows: [...rows.values()] };
  const named = [...rows.values()].filter((r) => r.keys[0] !== OTHER).sort((a, b) => (b.values[0] ?? 0) - (a.values[0] ?? 0));
  const rest = [...named.slice(LIMIT), ...(rows.has(OTHER) ? [rows.get(OTHER)!] : [])];
  if (!rest.length) return { ...res, columns, rows: named };
  const others: QueryRow = { keys: [OTHER], values: none() };
  for (const r of rest) {
    add(others.values, r.values);
    if (r.previous) add(others.previous ??= none(), r.previous);
  }
  return { ...res, columns, rows: [...named.slice(0, LIMIT), others] };
}

// Shape is what one chart draws from its request's answer. lines are a line chart's, in rank order; rows a
// bar list's or a table's, one per key over the window; total (and previous, with compare) the stat of its
// first measure, or of every measure summed when a chart of several draws them as the parts of one whole (the
// Tokens card: input plus output). A line of a chart of several measures has its measure's own total over the
// window, the answer's: the number its legend says, which for a count of distinct calls is not its buckets added up.
// by is the dimension of the keys when the chart is split by one. before is the window before,
// one value per bucket, for a time chart of one measure that is not split, under compare: the comparison line.
// A row's value, and the total, is null when the answer has none (a percentile of no calls): the chart draws
// the dash for it, as a line draws a gap, and never 0.
export interface Shape {
  unit: Unit;
  additive: boolean;
  by?: string;
  lines: { key: string; label: string; points: (number | null)[]; tone?: 'other'; total?: number | null }[];
  rows: { key: string; label: string; value: number | null }[];
  total: number | null;
  previous?: number;
  before?: (number | null)[];
}

// side is the grain the answer was asked at (Plan.sides), for a chart whose plan was made with other charts.
export function shapeOf(c: ChartDef, scope: Scope, given: QueryResult, buckets: string[], side?: Side): Shape {
  // An answer in another shape than the chart's own is one the plan had it share (Read): a series split by a key
  // for a chart that is not split, or a series for a chart of the range. It is read as the chart's own would be.
  const split = (c.query.measures?.length ?? 0) > 1 ? undefined : groupOf(c, scope);
  const has = (kind: string) => given.columns.some((x) => x.kind === kind);
  const res = timed(c) ? (split === undefined && has('key') ? readAs('whole', given) : given) : (has('time') ? readAs('range', given) : given);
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
    lines = measures.map((m) => ({ key: m, label: measureLabel(m), points: linesFrom(res, buckets, m)[0]?.values ?? buckets.map(() => null), total: totalOf(res, m).value }));
  } else if (timed(c)) {
    lines = linesFrom(res, buckets, first).map((l) => ({
      key: l.key, label: by ? labelFor(l.key) : c.title, points: l.values, ...(l.key === OTHER ? { tone: 'other' as const } : {}),
    }));
    // The rows of a measure that adds up are the sums of its lines; a ratio or a percentile per key needs the
    // table query, which the expanded chart asks. So does a count of distinct calls: a call with attempts in two
    // buckets is one call in each, and one call of its key over the window, which no sum of the line gives.
    if (by && col.additive && !distinctAt(c, side)) rows = lines.map((l) => ({ key: l.key, label: l.label, value: l.points.reduce<number>((s, v) => s + (v ?? 0), 0) }));
    // Under compare a chart that is not split has the window before too, when the answer's rows carry it.
    if (!by && scope.compare && res.rows.some((r) => r.previous)) before = linesFrom(res, buckets, first, true)[0]?.values;
  } else {
    // With no grouping the answer is one row with no key: the chart's own, named by its title.
    rows = tableFrom(res, col.additive, first).map(({ key, label, value }) => ({ key, label: by ? label : c.title, value }));
    // A bar list is a ranking by the measure it draws, the largest first. The answer ranks its keys by the request's
    // first measure, which is the dashboard's and need not be the chart's: a list of cost by model is not in the
    // order of the models' calls. Others, and a key with no value, stay last (tableFrom).
    if (c.type === 'bar') {
      const named = rows.filter((r) => r.key !== OTHER && r.value !== null).sort((a, b) => b.value! - a.value!);
      rows = [...named, ...rows.filter((r) => r.key === OTHER || r.value === null)];
    }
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
