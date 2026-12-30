// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { QueryResult } from '../analytics/analytics';
import { answer } from '../analytics/fixtures';
import { against, behind, peekRequests, seriesRows, slowTerm } from './peek';
import { type Scope, shapeOf, windowOf } from './plan';
import { type ChartDef, keyed, presetNamed } from './presets';

const NOW = new Date('2026-11-24T10:20:00Z');
const WEEK = windowOf({ range: '7d' }, NOW);
const chartOf = (name: string, key: string) => presetNamed(name)!.charts.find((c) => c.key === key)!;
const ask = (spec: object) => answer(spec, NOW.getTime()).body as QueryResult;
const PLAIN = { compare: 'previous', order: 'value' } as const;

describe('the requests of an open chart', () => {
  // The Agents preset splits its cost per call by the grouping, a rate with a plot and a table.
  const d = presetNamed('agents')!;
  const scope: Scope = { ...WEEK, by: 'operation', where: 'vendor:fake-a' };

  it('are its plot as the card asks it and its table over the window, both compared', () => {
    const p = peekRequests(d, chartOf('agents', 'cost_per_call_usd'), scope, PLAIN);
    const base = { grain: 'calls', measures: ['cost_usd', 'cost_per_call_usd'], by: ['operation'], where: 'vendor:fake-a', since: WEEK.since, until: WEEK.until,
      compare: 'previous', limit: 8, order: '-cost_usd' };
    expect(p.requests).toEqual([{ id: 'series', spec: { ...base, interval: 'day' } }, { id: 'table', spec: base }]);
    expect([p.series, p.table, p.buckets.length]).toEqual(['series', 'table', 7]);
  });

  it('compare with a week earlier and rank by change when asked', () => {
    const p = peekRequests(d, chartOf('agents', 'cost_per_call_usd'), scope, { compare: 'week', order: 'change' });
    expect(p.requests.map((r) => [r.spec.compare, r.spec.order])).toEqual([['week', 'delta:cost_per_call_usd'], ['week', 'delta:cost_per_call_usd']]);
  });

  it('ask once for a chart with no plot', () => {
    const [bar] = keyed([{ title: 'Calls by vendor', type: 'bar', span: 1, query: { measures: ['calls'], by: ['vendor'] } }]);
    const p = peekRequests({ lead: 'calls' }, bar, WEEK, PLAIN);
    expect(p.requests).toHaveLength(1);
    expect([p.series, p.table]).toEqual(['series', 'series']);
    expect(p.requests[0].spec.interval).toBeUndefined();
  });
});

describe('the series table', () => {
  const rowsOf = (name: string, key: string, scope: Scope) => {
    const c = chartOf(name, key);
    const p = peekRequests(presetNamed(name)!, c, scope, PLAIN);
    return seriesRows(c, scope, ask(p.requests.find((r) => r.id === p.table)!.spec));
  };

  it('has a line per key, Others, then the whole window, each against the window before', () => {
    const rows = rowsOf('cost-and-tokens', 'cost_usd', { ...WEEK, by: 'operation' });
    expect(rows).toHaveLength(10);
    expect(rows.at(-2)).toMatchObject({ key: '_other', label: 'Others' });
    // The last line is every call of the window: all of a measure that adds up.
    expect(rows.at(-1)).toMatchObject({ key: '', label: 'All calls', share: 1, all: true });
    expect(rows.slice(0, -1).reduce((s, r) => s + (r.value ?? 0), 0)).toBeCloseTo(rows.at(-1)!.value!, 2);
    expect(rows.slice(0, -1).reduce((s, r) => s + (r.share ?? 0), 0)).toBeCloseTo(1, 4);
    // A change under zero has the real minus sign, as every change in the app.
    expect(rows.every((r) => r.previous !== undefined && /^([+\u2212]\d+\.\d%|0\.0%|new)$/.test(r.change))).toBe(true);
  });

  it('has no share for a measure that does not add up', () => {
    const rows = rowsOf('latency', 'latency_p95_ms', { ...WEEK, by: 'model' });
    expect(rows.map((r) => r.share)).toEqual(rows.map(() => null));
    expect(rows.at(-1)!.label).toBe('All calls');
  });

  it('is the whole window alone for a chart that is not split, and a line per measure for a chart of several', () => {
    expect(rowsOf('overview', 'cost_usd', { ...WEEK, by: null }).map((r) => [r.label, r.share, r.all])).toEqual([['All calls', null, true]]);
    expect(rowsOf('overview', 'tokens', { ...WEEK, by: 'vendor' }).map((r) => [r.key, r.label, r.all])).toEqual([
      ['input_tokens', 'Input tokens', undefined], ['output_tokens', 'Output tokens', undefined],
    ]);
  });

  it('keeps a key with no value as none, after the keys that have one, and a whole window with none', () => {
    const [c] = keyed([{ title: 'TTFT p95 by model', type: 'bar', span: 1, query: { measures: ['ttft_p95_ms'], by: ['model'] } }]);
    const res: QueryResult = {
      columns: [{ name: 'model', kind: 'key' }, { name: 'ttft_p95_ms', kind: 'measure', unit: 'ms', additive: false }],
      rows: [{ keys: ['embed-1'], values: [null], previous: [null], delta: [null] }, { keys: ['large-1'], values: [420], previous: [400], delta: [20] }],
      totals: { keys: [], values: [null], previous: [400] }, filters: [], source: 'raw', approximate: false,
    };
    expect(seriesRows(c, WEEK, res).map((r) => [r.key, r.value, r.previous, r.change, r.all])).toEqual([
      ['large-1', 420, 400, '+5.0%', undefined], ['embed-1', null, undefined, '', undefined],
      // The whole window has no value now: no change is worked out from nothing.
      ['', null, 400, '', true],
    ]);
    // The calls behind a line with no value are its calls, not the slow ones over 0 ms.
    const shape = shapeOf(c, WEEK, res, []);
    expect(behind(c, shape, WEEK, { key: 'embed-1', value: null }).query!.q).toBe('model:embed-1');
  });

  it('names the earlier window over its change column', () => {
    expect(against(WEEK, PLAIN)).toBe('Against the 7 days before');
    expect(against(windowOf({ range: '24h' }, NOW), PLAIN)).toBe('Against the 24 hours before');
    expect(against(WEEK, { compare: 'week', order: 'value' })).toBe('Against a week earlier');
    expect(against({ since: '2026-11-01T00:00:00Z', until: '2026-11-01T00:30:00Z' }, PLAIN)).toBe('Against the window before');
  });
});

describe('the list behind an open chart', () => {
  const scope: Scope = { ...WEEK, by: 'operation', where: 'vendor:fake-a' };
  const shapeFor = (c: ChartDef, s: Scope) => {
    const p = peekRequests({ lead: 'calls' }, c, s, PLAIN);
    return shapeOf(c, s, ask(p.requests[0].spec), p.buckets);
  };
  const e = encodeURIComponent;
  const window = `&since=${e(WEEK.since)}&until=${e(WEEK.until)}`;

  it('is the calls of the chart, of one key, or of what the named keys leave', () => {
    const c = chartOf('cost-and-tokens', 'cost_usd');
    const shape = shapeFor(c, scope);
    expect(behind(c, shape, scope)).toEqual({ traces: false, href: `#/calls?q=${e('vendor:fake-a')}${window}`, query: { q: 'vendor:fake-a', since: WEEK.since, until: WEEK.until } });
    expect(behind(c, shape, scope, { key: 'support.reply', value: 3 }).query!.q).toBe('vendor:fake-a operation:support.reply');
    const named = shape.lines.map((l) => l.key).filter((k) => k !== '_other');
    expect(behind(c, shape, scope, { key: '_other' }).query!.q).toBe(`vendor:fake-a -operation:${named.join(',')}`);
  });

  it('links to the call list with no filter at all when nothing narrows the chart', () => {
    const c = chartOf('cost-and-tokens', 'cost_usd');
    const open = { ...scope, where: '' };
    const b = behind(c, shapeFor(c, open), open);
    expect(b.href).toBe(`#/calls?${window.slice(1)}`);
    // The request still names its filter, empty: GET /admin/v1/calls takes that.
    expect(b.query).toEqual({ q: '', since: WEEK.since, until: WEEK.until });
  });

  it('keeps to the failures for a failure measure, and to the slow calls for a latency', () => {
    const errors = chartOf('errors', 'errors');
    expect(behind(errors, shapeFor(errors, scope), scope).query!.q).toBe('vendor:fake-a -status:ok');
    const p95 = chartOf('latency', 'latency_p95_ms');
    const shape = shapeFor(p95, scope);
    expect(behind(p95, shape, scope).query!.q).toBe(`vendor:fake-a latency:>=${Math.round(shape.total!)}`);
    expect(behind(p95, shape, scope, { key: 'support.reply', value: 1234.4 }).query!.q).toBe('vendor:fake-a operation:support.reply latency:>=1234');
    expect([slowTerm('call_latency_p95_ms', 900.6), slowTerm('ttft_p50_ms', 120), slowTerm('cost_usd', 5), slowTerm('latency_p50_ms', 0)])
      .toEqual(['latency:>=901', 'ttft:>=120', '', '']);
  });

  it('is a link to the trace list for a trace measure', () => {
    const [c] = keyed([{ title: 'Trace cost', type: 'line', span: 1, query: { measures: ['trace_cost_usd'], by: ['trace_name'] } }]);
    const shape = { unit: 'usd' as const, additive: true, by: 'trace_name', lines: [], rows: [], total: 0 };
    const b = behind(c, shape, WEEK, { key: 'checkout' });
    expect(b.traces).toBe(true);
    expect(b.query).toBeUndefined();
    expect(b.href.startsWith('#/traces?')).toBe(true);
  });
});
