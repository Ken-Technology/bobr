// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The dashboards bobr ships: seven presets, each six charts over the ledger's measures. A chart here is what
// a stored dashboard's chart is (title, type, query, span), so the page draws a preset and a person's own
// dashboard with the same plan and the same reader. The server stores none of these: their names are
// reserved in the web app, and no stored dashboard may take one.
// A preset picks each chart's kind by what the number is for. Cost and tokens has all three: stacked bars for a
// sum made of parts (cost and reasoning tokens by the grouping, tokens in and out), a bar list for a ranking over
// the range (the models that spend the most), and a line only where the trend is the point (cost per call, wasted
// cost), drawn once for every call so no line lies on zero under another. The same holds on the other presets: a
// sum that one key holds nearly all of (the cost Errors counts as wasted, what Cache saved, paid and read) is
// stacked bars, where a line per key would be one line over a row of lines on zero. A stacked chart reads the
// request of its grouping as a line does, so a chart's kind never adds a query.
import type { components } from '../../api/schema';
import type { Rest } from '../../ui/charts/fold';
import { columnOf, labelFor, measureAt, measureLabel, OTHER, type QueryResult, type QueryRow } from '../analytics/analytics';
import { distinctAt, type Request, type Side } from './plan';

export type DashboardChart = components['schemas']['DashboardChart'];

// ChartDef is one chart as the page draws it. key names it in the address (chart=<key>) and is unique in its
// dashboard. pinned keeps its own grouping whatever the dashboard's Group by says. stacked draws a chart over
// time of one measure that adds up as bars, the keys of its grouping stacked in each bucket's bar, in place of a
// line per key: the parts of a sum.
export interface ChartDef extends DashboardChart { key: string; pinned?: boolean; stacked?: boolean }

// Dashboard is a preset or a person's own. by is the grouping it opens with (none when absent). lead is the
// measure that ranks the keys of every chart, so the cards show the same keys in the same colors. tiles are
// measures drawn as stat tiles over the grid, from the totals of the same answers.
export interface Dashboard { name: string; label: string; preset: boolean; by?: string; lead: string; tiles: string[]; charts: ChartDef[] }

// chart is a line over time of one measure, keyed and titled by it.
const chart = (measure: string, title = measureLabel(measure)): ChartDef => ({ key: measure, title, type: 'line', span: 1, query: { measures: [measure] } });
const charts = (...measures: string[]): ChartDef[] => measures.map((m) => chart(m));

export const PRESETS: Dashboard[] = [
  {
    name: 'overview', label: 'Overview', preset: true, lead: 'calls', tiles: ['calls', 'cost_usd', 'error_rate', 'call_latency_p95_ms'],
    charts: [
      ...charts('calls', 'cost_usd', 'error_rate'), chart('call_latency_p95_ms', 'Latency p95'), chart('fallback_rate'),
      // Two measures that add up: one line each, never split by the grouping.
      { key: 'tokens', title: 'Tokens', type: 'line', span: 1, query: { measures: ['input_tokens', 'output_tokens'] } },
    ],
  },
  {
    name: 'cost-and-tokens', label: 'Cost and tokens', preset: true, by: 'operation', lead: 'cost_usd', tiles: [],
    charts: [
      // Cost by the grouping, the keys stacked in each day's bar: the bar is the day's spend.
      { ...chart('cost_usd'), stacked: true },
      // The top spenders of the range, ranked: the models, whatever the dashboard groups by.
      { key: 'cost_by_model', title: 'Cost by model', type: 'bar', span: 1, pinned: true, query: { measures: ['cost_usd'], by: ['model'] } },
      // Tokens in and out: two measures that add up, stacked, as on Overview.
      { key: 'tokens', title: 'Tokens', type: 'line', span: 1, query: { measures: ['input_tokens', 'output_tokens'] } },
      // A trend: one line for every call. Split, all but the dearest key's line would lie on zero.
      { ...chart('cost_per_call_usd'), pinned: true },
      // Most keys reason little or not at all: as lines they would lie on zero, as parts of a bar they add nothing.
      { ...chart('reasoning_tokens'), stacked: true },
      { ...chart('wasted_cost_usd'), pinned: true },
    ],
  },
  {
    name: 'latency', label: 'Latency', preset: true, by: 'model', lead: 'calls', tiles: [],
    charts: charts('latency_p50_ms', 'latency_p95_ms', 'latency_p99_ms', 'call_latency_p95_ms', 'ttft_p50_ms', 'ttft_p95_ms'),
  },
  {
    name: 'errors', label: 'Errors', preset: true, by: 'operation', lead: 'calls', tiles: [],
    charts: [
      ...charts('error_rate', 'failed_calls', 'errors', 'fallback_rate'),
      // One operation wastes nearly all of it: the keys are the parts of each day's bar, not a line each.
      { ...chart('wasted_cost_usd'), stacked: true },
      chart('truncated_share'),
    ],
  },
  {
    name: 'vendors', label: 'Vendors', preset: true, by: 'vendor', lead: 'calls', tiles: [],
    charts: charts('calls', 'cost_usd', 'error_rate', 'latency_p95_ms', 'fallback_rate', 'price_drift'),
  },
  {
    name: 'cache', label: 'Cache', preset: true, by: 'operation', lead: 'calls', tiles: [],
    charts: [
      chart('cache_share'),
      // What the cache saved, cost and read is a sum the few keys that cache hold nearly all of: stacked bars.
      ...['cache_savings_usd', 'cache_write_premium_usd', 'cache_read_tokens', 'cache_write_tokens'].map((m) => ({ ...chart(m), stacked: true })),
      { key: 'cache_status', title: 'Calls by cache status', type: 'line', span: 1, pinned: true, query: { measures: ['calls'], by: ['cache_status'] } },
    ],
  },
  {
    // caller is a key's name. No dimension holds a key's kind, so the page narrows this one to the agents' names
    // for a person who may list the keys, and shows every caller to everyone else.
    name: 'agents', label: 'Agents', preset: true, by: 'caller', lead: 'cost_usd', tiles: [],
    charts: charts('cost_usd', 'calls', 'error_rate', 'call_latency_p95_ms', 'output_tokens', 'cost_per_call_usd'),
  },
];

export const PRESET_NAMES: readonly string[] = PRESETS.map((d) => d.name);

// presetNamed is the preset of an address: #/dashboards is Overview. A name that is no preset is a stored
// dashboard's, or nothing.
export function presetNamed(name: string | undefined): Dashboard | undefined {
  return PRESETS.find((d) => d.name === (name || 'overview'));
}

// keyed gives a stored dashboard's charts their keys: c1, c2, ... by place, so chart=c2 is the second chart
// until the list is reordered.
export function keyed(stored: DashboardChart[]): ChartDef[] {
  return stored.map((c, i) => ({ ...c, key: `c${i + 1}` }));
}

// TOP is how many keys a card's chart over time names: with the rest that is one row of its legend, so the plots
// of the cards beside each other are equally high. EVERY is the most keys the server names in one answer.
export const TOP = 4;
export const EVERY = 50;

// everyKey is the requests with each split chart asked for every key: a card folds what it does not name itself, so
// it can say how many that is, and the chart opened large draws them all.
export function everyKey(requests: Request[]): Request[] {
  return requests.map((r) => (r.spec.interval && r.spec.by?.length ? { ...r, spec: { ...r.spec, limit: EVERY } } : r));
}

// cardOf is the answer a card draws its chart from, and what the chart says of its rest. A measure that adds up names
// the first TOP keys that have a value over the range: a key at zero gives its place to the next, and every key not
// named is summed into the answer's own Others, bucket by bucket. The rest of a rate or a percentile has no value to
// be worked out from its keys', so its answer stays whole and the plot draws those keys apart. Nor has the rest of a
// count of distinct calls (distinctAt; side is the grain the answer was asked at, Plan.sides): a call with attempts
// under two keys is one call under each, and one call of the rest, so its keys are drawn apart too, those with a
// value over the range first, as the plot names the first TOP it is given. A chart that is not a line, not split, or
// of several measures is drawn from the answer as it is, and has no rest.
export function cardOf(c: ChartDef, res: QueryResult, side?: Side): { data: QueryResult; rest?: Rest } {
  const measure = c.query.measures?.[0];
  if (c.type !== 'line' || !measure || c.query.measures!.length > 1 || res.columns[0]?.kind !== 'key' || res.columns[1]?.kind !== 'time') return { data: res };
  if (!columnOf(res, measure).additive) return { data: res, rest: { sums: false, top: TOP } };
  const at = measureAt(res, measure);
  const places = [...new Set(res.rows.map((r) => r.keys[0]))].filter((k) => k !== OTHER);
  const live = places.filter((k) => res.rows.some((r) => r.keys[0] === k && r.values[at]));
  if (distinctAt(c, side)) {
    // The rows keep their order within each part: the keys with a value, then those at zero, then the answer's rest.
    const part = (r: QueryRow) => (r.keys[0] === OTHER ? 2 : live.includes(r.keys[0]) ? 0 : 1);
    const rows = live.length && live.length < places.length ? [0, 1, 2].flatMap((p) => res.rows.filter((r) => part(r) === p)) : res.rows;
    return { data: rows === res.rows ? res : { ...res, rows }, rest: { sums: false, top: TOP } };
  }
  // With no value anywhere the names are all the chart has.
  const top = new Set((live.length ? live : places).slice(0, TOP));
  const past = places.filter((k) => !top.has(k));
  // The server names EVERY keys: past those it folds too, and nobody knows how many.
  const names = res.rows.some((r) => r.keys[0] === OTHER) ? undefined : past.map(labelFor);
  const rest: Rest = { sums: true, places, ...(names ? { names } : {}) };
  if (!past.length) return { data: res, rest };
  // Only this measure is summed: another chart may read the same answer for a rate.
  const one = (r: QueryRow): QueryRow => ({ keys: r.keys, values: [r.values[at]], ...(r.previous ? { previous: [r.previous[at]] } : {}) });
  const sums = new Map<string, number>();
  for (const r of res.rows) if (!top.has(r.keys[0])) sums.set(r.keys[1], (sums.get(r.keys[1]) ?? 0) + (r.values[at] ?? 0));
  return {
    rest,
    data: {
      ...res,
      columns: res.columns.filter((x) => x.kind !== 'measure' || x.name === measure),
      rows: [...res.rows.filter((r) => top.has(r.keys[0])).map(one), ...[...sums].map(([t, v]) => ({ keys: [OTHER, t], values: [v] }))],
      totals: one(res.totals),
    },
  };
}
