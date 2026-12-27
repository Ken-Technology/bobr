// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The address of a dashboard: #/dashboards/<name>?range=&group=&where=&chart=. #/dashboards is Overview. A
// key at its default is left out, so a dashboard as it opens has the shortest address.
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

// DashAddress is what the address holds. group is the Group by: a dimension, null for none, undefined for the
// dashboard's own. since and until are a fixed window, which wins over range. chart is the chart open large.
export interface DashAddress {
  name: string;
  range: string;
  since?: string;
  until?: string;
  group?: string | null;
  where: string;
  chart?: string;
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
  return {
    name: rest[0] || 'overview',
    range: WINDOW.test(range) ? range : DEFAULT_RANGE,
    ...(Date.parse(until) > Date.parse(since) ? { since, until } : {}),
    ...(group === 'none' ? { group: null } : BYS.some((b) => b.name === group) ? { group } : {}),
    where: query.get('where') ?? '',
    ...(chart ? { chart } : {}),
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
  const base = a.name === 'overview' ? href('dashboards') : href('dashboards', a.name);
  return q.length ? `${base}?${q.join('&')}` : base;
}
