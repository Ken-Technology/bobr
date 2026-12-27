// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The dashboards bobr ships: seven presets, each six charts over the ledger's measures. A chart here is what
// a stored dashboard's chart is (title, type, query, span), so the page draws a preset and a person's own
// dashboard with the same plan and the same reader. The server stores none of these: their names are
// reserved in the web app, and no stored dashboard may take one.
import type { components } from '../../api/schema';
import { measureLabel } from '../analytics/analytics';

export type DashboardChart = components['schemas']['DashboardChart'];

// ChartDef is one chart as the page draws it. key names it in the address (chart=<key>) and is unique in its
// dashboard. pinned keeps its own grouping whatever the dashboard's Group by says.
export interface ChartDef extends DashboardChart { key: string; pinned?: boolean }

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
    charts: charts('cost_usd', 'cost_per_call_usd', 'input_tokens', 'output_tokens', 'reasoning_tokens', 'wasted_cost_usd'),
  },
  {
    name: 'latency', label: 'Latency', preset: true, by: 'model', lead: 'calls', tiles: [],
    charts: charts('latency_p50_ms', 'latency_p95_ms', 'latency_p99_ms', 'call_latency_p95_ms', 'ttft_p50_ms', 'ttft_p95_ms'),
  },
  {
    name: 'errors', label: 'Errors', preset: true, by: 'operation', lead: 'calls', tiles: [],
    charts: charts('error_rate', 'failed_calls', 'errors', 'fallback_rate', 'wasted_cost_usd', 'truncated_share'),
  },
  {
    name: 'vendors', label: 'Vendors', preset: true, by: 'vendor', lead: 'calls', tiles: [],
    charts: charts('calls', 'cost_usd', 'error_rate', 'latency_p95_ms', 'fallback_rate', 'price_drift'),
  },
  {
    name: 'cache', label: 'Cache', preset: true, by: 'operation', lead: 'calls', tiles: [],
    charts: [
      ...charts('cache_share', 'cache_savings_usd', 'cache_write_premium_usd', 'cache_read_tokens', 'cache_write_tokens'),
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
