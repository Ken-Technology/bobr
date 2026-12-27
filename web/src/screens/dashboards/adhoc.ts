// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The pure parts of a chart the address describes itself: one measure by one dimension, open large over a
// dashboard. It is what the Analytics page was. measure=, by=, grain= and view= in a dashboard's address name
// it; the dashboard's own range, filter, compare= and order= apply to it.
import { BYS, fromSaved, measureLabel, type SavedView, savedNamed, type View, viewFrom } from '../analytics/analytics';
import { TRACE_BYS, traceView } from '../traces/list';
import { type DashAddress, dashHref } from './address';
import type { ChartDef } from './presets';

// Named is what the address says of the chart. view is the saved view it was opened from, a label only: the
// chart always asks its own measure and dimension, never a view by name.
export type Named = Pick<View, 'measure' | 'by' | 'grain' | 'view'>;

// namedOf reads the chart of an address, or undefined when the address names none. A measure or a dimension
// the catalog lacks is cost_usd and operation, as on the page this replaces.
export function namedOf(query: URLSearchParams): Named | undefined {
  if (!query.has('measure') && !query.has('view')) return undefined;
  const { measure, by, grain, view } = traceView(viewFrom(query), query);
  return { measure, by, ...(grain ? { grain } : {}), ...(view ? { view } : {}) };
}

// adhocHref is the address of the chart n open over the dashboard at a: the dashboard's own address, then the
// chart's keys. namedOf and addressOf read it back.
export function adhocHref(a: DashAddress, n: Named): string {
  const e = encodeURIComponent;
  const base = dashHref({ ...a, chart: undefined, compare: undefined, order: undefined });
  const q = [`measure=${e(n.measure)}`, `by=${e(n.by)}`];
  if (n.grain) q.push(`grain=${n.grain}`);
  if (n.view) q.push(`view=${e(n.view)}`);
  if (a.compare) q.push(`compare=${a.compare}`);
  if (a.order) q.push(`order=${a.order}`);
  return `${base}${base.includes('?') ? '&' : '?'}${q.join('&')}`;
}

// titleOf is the chart's title: "Errors by vendor".
export function titleOf(n: Named): string {
  return `${measureLabel(n.measure)} by ${[...BYS, ...TRACE_BYS].find((b) => b.name === n.by)?.label ?? n.by}`;
}

// chartOf is the chart drawn: a line per key, pinned to its own dimension whatever the dashboard groups by.
export function chartOf(n: Named): ChartDef {
  return { key: 'adhoc', title: titleOf(n), type: 'line', span: 2, pinned: true,
    query: { measures: [n.measure], by: [n.by], ...(n.grain ? { grain: n.grain } : {}) } };
}

// viewOf is the chart as the saved-view helpers of analytics.ts know a page: what saveQuery stores and what
// fromSaved opens a view over. The window before is how every open chart compares, so it is stored only when
// the order needs it.
export function viewOf(a: DashAddress, n: Named): View {
  return {
    measure: n.measure, by: n.by, range: a.range,
    ...(a.since && a.until ? { since: a.since, until: a.until } : {}),
    ...(a.where.trim() ? { where: a.where.trim() } : {}),
    ...(a.compare || a.order ? { compare: a.compare ?? 'previous' } : {}),
    ...(a.order ? { order: a.order } : {}),
    ...(n.grain ? { grain: n.grain } : {}),
    ...(n.view ? { view: n.view } : {}),
  };
}

const HOUR = 3600_000;
const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');

// openView is the address picking s opens: its measure, dimension, filter, grain, compare and order, and its
// range (a window, or fixed dates; with neither the dashboard keeps its own). A view kept with a start and no
// end runs to the end of the hour of now. all is every view the person sees: the name is kept as the label
// unless a view of their own with that name stands in front of s.
export function openView(s: SavedView, all: SavedView[], a: DashAddress, n: Named, now: Date): string {
  const v = fromSaved(s, viewOf(a, n));
  const until = v.until ?? iso(Math.floor(now.getTime() / HOUR) * HOUR + HOUR);
  const next: DashAddress = {
    ...a, range: v.range, since: undefined, until: undefined,
    ...(v.since && Date.parse(until) > Date.parse(v.since) ? { since: v.since, until } : {}),
    where: v.where ?? '', compare: v.compare === 'week' ? 'week' : undefined, order: v.order,
  };
  const label = savedNamed(s.name, all)?.owner === s.owner ? s.name : undefined;
  return adhocHref(next, { measure: v.measure, by: v.by, ...(v.grain ? { grain: v.grain } : {}), ...(label ? { view: label } : {}) });
}

// editedSince reports whether the chart is no longer what its view holds: another measure, dimension, filter,
// grain or order, or the other compare. The range is not part of it: a view is opened over any range.
export function editedSince(s: SavedView, a: DashAddress, n: Named): boolean {
  const cur = viewOf(a, n);
  const want = fromSaved(s, cur);
  const week = (v: View) => v.compare === 'week';
  return !(['measure', 'by', 'where', 'order', 'grain'] as const).every((k) => want[k] === cur[k]) || week(want) !== week(cur);
}
