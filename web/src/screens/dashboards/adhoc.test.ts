// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { parseHash } from '../../shell/route';
import { type QuerySpec, type SavedView, saveQuery } from '../analytics/analytics';
import { addressOf, type DashAddress } from './address';
import { adhocHref, chartOf, editedSince, namedOf, openView, titleOf, viewOf } from './adhoc';

const read = (hash: string) => {
  const r = parseHash(hash);
  return { a: addressOf(r.rest, r.query), n: namedOf(r.query) };
};
const A: DashAddress = { name: 'overview', range: '7d', where: '' };
const ME = 'ana@example.com';
const view = (name: string, owner: string, query: QuerySpec, page: SavedView['page'] = 'analytics'): SavedView =>
  ({ project: 'demo', name, owner, page, query, updated_at: '2026-11-20T09:00:00Z', updated_by: owner || 'bobr' });
const NOW = new Date('2026-11-24T10:20:00Z');

describe('the chart an address describes', () => {
  it('is named by a measure or a view, and by nothing else', () => {
    expect(read('#/dashboards').n).toBeUndefined();
    expect(read('#/dashboards?range=24h&where=vendor%3Afake-a&by=model').n).toBeUndefined();
    expect(read('#/dashboards?measure=errors').n).toEqual({ measure: 'errors', by: 'operation' });
    expect(read('#/dashboards/errors?measure=calls&by=vendor&grain=calls&view=mine').n).toEqual({ measure: 'calls', by: 'vendor', grain: 'calls', view: 'mine' });
    expect(read('#/dashboards?view=mine').n).toEqual({ measure: 'cost_usd', by: 'operation', view: 'mine' });
    // What the catalog lacks falls back, as on the page this replaces.
    expect(read('#/dashboards?measure=nope&by=nope').n).toEqual({ measure: 'cost_usd', by: 'operation' });
    // A trace measure keeps a dimension of its own grain, else takes the grain's first.
    expect(read('#/dashboards?measure=trace_cost_usd&by=user').n).toEqual({ measure: 'trace_cost_usd', by: 'user' });
    expect(read('#/dashboards?measure=trace_cost_usd&by=vendor').n).toEqual({ measure: 'trace_cost_usd', by: 'trace_name' });
  });

  it('writes its address after the dashboard\'s own, and reads it back', () => {
    expect(adhocHref(A, { measure: 'errors', by: 'vendor' })).toBe('#/dashboards?measure=errors&by=vendor');
    const a: DashAddress = { name: 'errors', range: '24h', group: null, where: 'vendor:fake-a', chart: 'c1', compare: 'week', order: 'change' };
    const href = adhocHref(a, { measure: 'calls', by: 'model', grain: 'calls', view: 'my view' });
    // The dashboard's own open chart goes: one chart is open at a time.
    expect(href).toBe('#/dashboards/errors?range=24h&group=none&where=vendor%3Afake-a&measure=calls&by=model&grain=calls&view=my%20view&compare=week&order=change');
    expect(read(href)).toEqual({ a: { ...a, chart: undefined }, n: { measure: 'calls', by: 'model', grain: 'calls', view: 'my view' } });
  });

  it('draws one pinned line chart of the measure by the dimension', () => {
    expect(chartOf({ measure: 'errors', by: 'vendor_model' })).toEqual({
      key: 'adhoc', title: 'Errors by vendor model', type: 'line', span: 2, pinned: true, query: { measures: ['errors'], by: ['vendor_model'] },
    });
    expect(chartOf({ measure: 'calls', by: 'model', grain: 'calls' }).query).toEqual({ measures: ['calls'], by: ['model'], grain: 'calls' });
    expect(titleOf({ measure: 'trace_cost_usd', by: 'trace_name' })).toBe('Trace cost by trace name');
  });

  it('is stored as the Analytics page stored a view', () => {
    const n = { measure: 'cost_usd', by: 'operation' };
    expect(saveQuery(viewOf({ ...A, where: ' vendor:fake-a ' }, n))).toEqual({ measures: ['cost_usd'], by: ['operation'], where: 'vendor:fake-a', window: '7d' });
    expect(saveQuery(viewOf({ ...A, since: '2026-11-01T00:00:00Z', until: '2026-11-11T00:00:00Z' }, n)))
      .toEqual({ measures: ['cost_usd'], by: ['operation'], since: '2026-11-01T00:00:00Z', until: '2026-11-11T00:00:00Z' });
    // The window before is how every open chart compares: it is stored only with the other compare, or for the order.
    expect(saveQuery(viewOf({ ...A, compare: 'week' }, n))).toMatchObject({ compare: 'week', order: '-cost_usd' });
    expect(saveQuery(viewOf({ ...A, order: 'change' }, n))).toMatchObject({ compare: 'previous', order: 'delta:cost_usd' });
  });

  it('opens a view with what it holds, over the dashboard', () => {
    const a: DashAddress = { name: 'errors', range: '24h', where: 'vendor:fake-a', compare: 'week', chart: 'c1' };
    const n = { measure: 'calls', by: 'model' };
    const week = view('my-week', ME, { measures: ['cost_usd'], by: ['vendor'], window: '7d' });
    // Its window is the range, and a view with no filter and no compare clears both.
    expect(openView(week, [week], a, n, NOW)).toBe('#/dashboards/errors?measure=cost_usd&by=vendor&view=my-week');
    // A view with no window keeps the dashboard's range.
    const slow = view('slow-agents', ME, { measures: ['latency_p95_ms'], by: ['vendor'], where: 'group:agents', compare: 'week', order: 'delta:latency_p95_ms' });
    expect(openView(slow, [slow], a, n, NOW))
      .toBe('#/dashboards/errors?range=24h&where=group%3Aagents&measure=latency_p95_ms&by=vendor&view=slow-agents&compare=week&order=change');
    // Fixed dates are the window; a start with no end runs to the end of the hour.
    const fixed = view('nov', '', { measures: ['calls'], by: ['model'], since: '2026-11-01T00:00:00Z', until: '2026-11-11T00:00:00Z' });
    expect(openView(fixed, [fixed], a, n, NOW)).toBe('#/dashboards/errors?since=2026-11-01T00%3A00%3A00Z&until=2026-11-11T00%3A00%3A00Z&measure=calls&by=model&view=nov');
    const open = view('since', '', { measures: ['calls'], by: ['model'], since: '2026-11-20T00:00:00Z' });
    expect(openView(open, [open], a, n, NOW)).toBe('#/dashboards/errors?since=2026-11-20T00%3A00%3A00Z&until=2026-11-24T11%3A00%3A00Z&measure=calls&by=model&view=since');
    // A view of several measures opens as its first by its first.
    const two = view('two', '', { measures: ['calls', 'errors'], by: ['vendor', 'model'] });
    expect(openView(two, [two], A, n, NOW)).toBe('#/dashboards?measure=calls&by=vendor&view=two');
    // A shared view the person's own of the same name stands in front of opens without the name.
    const shared = view('costs', '', { measures: ['cost_usd'], by: ['model'] });
    expect(openView(shared, [view('costs', ME, { measures: ['calls'], by: ['vendor'] }), shared], A, n, NOW)).toBe('#/dashboards?measure=cost_usd&by=model');
  });

  it('knows when the chart is no longer what its view holds', () => {
    const s = view('slow-agents', ME, { measures: ['latency_p95_ms'], by: ['vendor'], where: 'group:agents', compare: 'previous' });
    const n = { measure: 'latency_p95_ms', by: 'vendor', view: 'slow-agents' };
    const a = { ...A, where: 'group:agents' };
    expect(editedSince(s, a, n)).toBe(false);
    // Any range is the view still.
    expect(editedSince(s, { ...a, range: '24h' }, n)).toBe(false);
    expect(editedSince(s, { ...a, where: '' }, n)).toBe(true);
    expect(editedSince(s, a, { ...n, by: 'model' })).toBe(true);
    expect(editedSince(s, { ...a, compare: 'week' }, n)).toBe(true);
    expect(editedSince(s, { ...a, order: 'change' }, n)).toBe(true);
  });
});
