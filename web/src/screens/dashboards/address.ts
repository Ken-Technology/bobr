// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The address of a dashboard: #/dashboards/<name>?range=&group=&where=&chart=&compare=&order=. #/dashboards is Overview. A
// key at its default is left out, so a dashboard as it opens has the shortest address. On one of the project's
// own, ?add is the Add chart sheet and ?edit=<key> the Edit chart sheet of that chart, so a reload keeps the sheet.
import { href } from '../../shell/route';
import { BYS } from '../analytics/analytics';

export const RANGE_OPTIONS = [
  { value: '24h', label: 'Last 24 hours' },
  { value: '7d', label: 'Last 7 days' },
  { value: '30d', label: 'Last 30 days' },
];
export const DEFAULT_RANGE = '7d';

// The groupings the bar offers. "none" draws every chart as one line.
export const GROUP_OPTIONS = [
  { value: 'none', label: 'Nothing' },
  { value: 'operation', label: 'Operation' },
  { value: 'model', label: 'Model' },
  { value: 'vendor', label: 'Vendor' },
  { value: 'caller', label: 'Caller' },
];

// callsHref is the call list behind a number or a name on a dashboard: #/calls?q=<grammar>&since=&until=, the
// filter and the window GET /admin/v1/calls takes. With nothing to narrow by it has no q at all.
export function callsHref(o: { q: string; since: string; until: string }): string {
  const e = encodeURIComponent;
  const q = o.q.trim();
  return `#/calls?${q ? `q=${e(q)}&` : ''}since=${e(o.since)}&until=${e(o.until)}`;
}

// DashAddress is what the address holds. group is the Group by: a dimension, null for none, undefined for the
// dashboard's own. since and until are a fixed window, which wins over range. chart is the chart open large;
// compare and order are how it compares and ranks, written only with it. add and edit are the sheet that is
// open: a new chart, or the chart of that key being changed. One sheet opens at a time, and add wins.
export interface DashAddress {
  name: string;
  range: string;
  since?: string;
  until?: string;
  group?: string | null;
  where: string;
  chart?: string;
  compare?: 'week'; // the open chart compares with the same window a week earlier, not the window before
  order?: 'change'; // the open chart ranks its keys by their change, not their value
  add?: true; // the Add chart sheet is open
  edit?: string; // the Edit chart sheet is open, on the chart of this key
}

// A range is a window as a saved view keeps one: a whole number of minutes, hours or days ("14d"). The bar
// offers three; any other comes from an address and is shown as it is.
const WINDOW = /^([1-9]\d{0,5})([mhd])$/;

// addressOf reads the address. A range that is no window is the default, a group that is no dimension is
// the dashboard's own, and a fixed window that does not parse or ends before it starts is dropped.
export function addressOf(rest: string[], query: URLSearchParams): DashAddress {
  const range = query.get('range') ?? '';
  const since = query.get('since') ?? '';
  const until = query.get('until') ?? '';
  const group = query.get('group') ?? '';
  const chart = query.get('chart') ?? '';
  const edit = query.get('edit') ?? '';
  return {
    name: rest[0] || 'overview',
    range: WINDOW.test(range) ? range : DEFAULT_RANGE,
    ...(Date.parse(until) > Date.parse(since) ? { since, until } : {}),
    ...(group === 'none' ? { group: null } : BYS.some((b) => b.name === group) ? { group } : {}),
    where: query.get('where') ?? '',
    ...(chart ? { chart } : {}),
    ...(query.get('compare') === 'week' ? { compare: 'week' as const } : {}),
    ...(query.get('order') === 'change' ? { order: 'change' as const } : {}),
    ...(query.has('add') ? { add: true as const } : edit ? { edit } : {}),
  };
}

// dashHref is the address of a: addressOf(dashHref(a)) is a again.
export function dashHref(a: DashAddress): string {
  const q: string[] = [];
  const put = (k: string, v: string) => q.push(`${k}=${encodeURIComponent(v)}`);
  if (a.since && a.until) {
    put('since', a.since);
    put('until', a.until);
  } else if (a.range !== DEFAULT_RANGE) put('range', a.range);
  if (a.group !== undefined) put('group', a.group ?? 'none');
  if (a.where.trim()) put('where', a.where.trim());
  if (a.chart) put('chart', a.chart);
  // How the open chart compares and ranks goes with it: closing the chart drops both.
  if (a.chart && a.compare) put('compare', a.compare);
  if (a.chart && a.order) put('order', a.order);
  // A key with no value, as the alert list's ?new.
  if (a.add) q.push('add');
  else if (a.edit) put('edit', a.edit);
  const base = a.name === 'overview' ? href('dashboards') : href('dashboards', a.name);
  return q.length ? `${base}?${q.join('&')}` : base;
}
