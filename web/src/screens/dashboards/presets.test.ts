// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { MEASURES, type QueryResult } from '../analytics/analytics';
import { answer } from '../analytics/fixtures';
import { planFor, type Request, shapeOf, windowOf } from './plan';
import { cardOf, type ChartDef, EVERY, everyKey, keyed, PRESET_NAMES, presetNamed, PRESETS } from './presets';

describe('the preset dashboards', () => {
  it('are seven, in tab order', () => {
    expect(PRESETS.map((d) => [d.name, d.label, d.by ?? null, d.lead])).toEqual([
      ['overview', 'Overview', null, 'calls'],
      ['cost-and-tokens', 'Cost and tokens', 'operation', 'cost_usd'],
      ['latency', 'Latency', 'model', 'calls'],
      ['errors', 'Errors', 'operation', 'calls'],
      ['vendors', 'Vendors', 'vendor', 'calls'],
      ['cache', 'Cache', 'operation', 'calls'],
      ['agents', 'Agents', 'caller', 'cost_usd'],
    ]);
    expect(PRESET_NAMES).toEqual(PRESETS.map((d) => d.name));
    expect(PRESETS.every((d) => d.preset)).toBe(true);
  });

  it('hold six charts each, titled and keyed: charts over time, but for the bar list of Cost and tokens', () => {
    const titles = (name: string) => presetNamed(name)!.charts.map((c) => c.title);
    expect(titles('overview')).toEqual(['Calls', 'Cost', 'Error rate', 'Latency p95', 'Fallback rate', 'Tokens']);
    expect(titles('cost-and-tokens')).toEqual(['Cost', 'Cost by model', 'Tokens', 'Cost per call', 'Reasoning tokens', 'Wasted cost']);
    expect(titles('latency')).toEqual(['Latency p50', 'Latency p95', 'Latency p99', 'Call latency p95', 'TTFT p50', 'TTFT p95']);
    expect(titles('errors')).toEqual(['Error rate', 'Failed calls', 'Errors', 'Fallback rate', 'Wasted cost', 'Truncated share']);
    expect(titles('vendors')).toEqual(['Calls', 'Cost', 'Error rate', 'Latency p95', 'Fallback rate', 'Price drift']);
    expect(titles('cache')).toEqual(['Cache share', 'Cache savings', 'Cache write premium', 'Cache read tokens', 'Cache write tokens', 'Calls by cache status']);
    expect(titles('agents')).toEqual(['Cost', 'Calls', 'Error rate', 'Call latency p95', 'Output tokens', 'Cost per call']);
    for (const d of PRESETS) {
      expect(d.charts).toHaveLength(6);
      expect(d.charts.every((c) => c.span === 1 && (c.type === 'line' || c.key === 'cost_by_model'))).toBe(true);
      const keys = d.charts.map((c) => c.key);
      expect(new Set(keys).size, `${d.name} has two charts of one key`).toBe(keys.length);
    }
  });

  it('use ledger measures only, and tiles only on Overview', () => {
    const known = new Set(MEASURES.map((m) => m.name));
    for (const d of PRESETS) for (const c of d.charts) for (const m of c.query.measures ?? []) expect(known.has(m), `${d.name}: ${m}`).toBe(true);
    expect(presetNamed('overview')!.tiles).toEqual(['calls', 'cost_usd', 'error_rate', 'call_latency_p95_ms']);
    expect(PRESETS.filter((d) => d.tiles.length).map((d) => d.name)).toEqual(['overview']);
  });

  it('pin the cache status chart to its own grouping', () => {
    const c = presetNamed('cache')!.charts.find((x) => x.key === 'cache_status')!;
    expect(c).toMatchObject({ pinned: true, query: { measures: ['calls'], by: ['cache_status'] } });
    expect(PRESETS.filter((d) => d.name !== 'cost-and-tokens').flatMap((d) => d.charts).filter((x) => x.pinned)).toEqual([c]);
  });

  it('draw Cost and tokens in the kind each number asks for: stacked bars, a bar list, and lines for the trends', () => {
    // [key, type, stacked, pinned, what it is split by itself]
    expect(presetNamed('cost-and-tokens')!.charts.map((c) => [c.key, c.type, c.stacked ?? false, c.pinned ?? false, c.query.by?.[0] ?? null, c.query.measures])).toEqual([
      // Cost by the grouping, the keys stacked in each bucket's bar.
      ['cost_usd', 'line', true, false, null, ['cost_usd']],
      // The top spenders: the models over the range, whatever the grouping.
      ['cost_by_model', 'bar', false, true, 'model', ['cost_usd']],
      // Two measures that add up are stacked by the page as they are on Overview.
      ['tokens', 'line', false, false, null, ['input_tokens', 'output_tokens']],
      // A trend is one line for every call: split, all but one key's line would lie on zero.
      ['cost_per_call_usd', 'line', false, true, null, ['cost_per_call_usd']],
      ['reasoning_tokens', 'line', true, false, null, ['reasoning_tokens']],
      ['wasted_cost_usd', 'line', false, true, null, ['wasted_cost_usd']],
    ]);
  });

  it('stack a chart only where its keys are the parts of a sum: a measure that adds up', () => {
    const stacked = PRESETS.flatMap((d) => d.charts.filter((c) => c.stacked).map((c) => `${d.name} ${c.key}`));
    expect(stacked).toEqual([
      'cost-and-tokens cost_usd', 'cost-and-tokens reasoning_tokens',
      // One operation wastes nearly all of it, and one caches nearly all there is to cache.
      'errors wasted_cost_usd',
      'cache cache_savings_usd', 'cache cache_write_premium_usd', 'cache cache_read_tokens', 'cache cache_write_tokens',
    ]);
    for (const d of PRESETS) for (const c of d.charts.filter((x) => x.stacked)) {
      expect(c.type, `${d.name} ${c.key}`).toBe('line');
      expect(c.query.measures!.map((m) => MEASURES.find((x) => x.name === m)!.additive), `${d.name} ${c.key}`).toEqual([true]);
    }
  });

  it('draw no chart whose lines all but one lie on zero in the demo', () => {
    // A line lies on zero when its highest point is under a sixteenth of the plot's: within some 9px of the zero
    // line in a card. A chart with one line off zero and the others on it is a chart of one key: bars, a list or
    // one line say that better.
    const NOW = new Date('2026-11-24T10:20:00Z');
    const flat: string[] = [];
    for (const d of PRESETS) {
      const scope = { ...windowOf({ range: '7d' }, NOW), by: d.by ?? null };
      const p = planFor(d, scope);
      const sent = everyKey(p.requests);
      for (const c of d.charts) {
        const res = answer(sent.find((r) => r.id === p.of[c.key])!.spec, NOW.getTime()).body as QueryResult;
        const shape = shapeOf(c, scope, cardOf(c, res).data, p.buckets);
        // Bars stack their keys, and the lines of several measures are the chart's own parts.
        if (c.type !== 'line' || c.stacked || shape.by === undefined) continue;
        const tops = shape.lines.map((l) => Math.max(0, ...l.points.map((v) => v ?? 0)));
        const off = tops.filter((t) => t >= Math.max(...tops) / 16).length;
        if (shape.lines.length > 1 && off <= 1) flat.push(`${d.name} ${c.key}`);
      }
    }
    expect(flat).toEqual([]);
  });

  it('open Overview for no name, and nothing for a name that is no preset', () => {
    expect(presetNamed(undefined)?.name).toBe('overview');
    expect(presetNamed('')?.name).toBe('overview');
    expect(presetNamed('latency')?.label).toBe('Latency');
    expect(presetNamed('support-costs')).toBeUndefined();
  });

  it("keys a stored dashboard's charts by their place", () => {
    const stored = [
      { title: 'Cost by model', type: 'line' as const, query: { measures: ['cost_usd'], by: ['model'] }, span: 2 as const },
      { title: 'Error rate', type: 'number' as const, query: { measures: ['error_rate'] }, span: 1 as const },
    ];
    expect(keyed(stored)).toEqual([{ ...stored[0], key: 'c1' }, { ...stored[1], key: 'c2' }]);
  });
});

describe('the keys a card names', () => {
  const scope = { since: '2026-11-18T00:00:00Z', until: '2026-11-20T00:00:00Z', interval: 'day' as const, by: 'operation' };
  const DAYS = ['2026-11-18T00:00:00Z', '2026-11-19T00:00:00Z'];
  // Agents splits both by its grouping: a cost, which adds up, and a cost per call, which does not.
  const dash = presetNamed('agents')!;
  const cost = dash.charts.find((c) => c.key === 'cost_usd')!;
  const perCall = dash.charts.find((c) => c.key === 'cost_per_call_usd')!;
  // Key n costs n a day over n calls: every operation's cost per call is 1.
  const answer = (keys: string[]): QueryResult => ({
    columns: [{ name: 'operation', kind: 'key' }, { name: 'day', kind: 'time' }, { name: 'cost_per_call_usd', kind: 'measure', unit: 'usd', additive: false },
      { name: 'cost_usd', kind: 'measure', unit: 'usd', additive: true }],
    rows: keys.flatMap((k, i) => DAYS.map((d) => ({ keys: [k, d], values: [1, i + 1] }))),
    totals: { keys: [], values: [1, 42], previous: [2, 40] }, filters: [], source: 'raw', approximate: false,
  });

  it('come from one answer with every key of a chart over time that is split; nothing else is asked for more', () => {
    const plan = planFor(dash, scope);
    expect(everyKey(plan.requests).map((r) => [r.id, r.spec.limit])).toEqual(plan.requests.map((r) => [r.id, EVERY]));
    const flat = planFor(dash, { ...scope, by: null });
    expect(everyKey(flat.requests)).toEqual(flat.requests);
    // A bar list and a table have a row per key and no legend.
    const rows: Request[] = [{ id: 'bar', spec: { measures: ['calls'], by: ['model'], limit: 8 } }];
    expect(everyKey(rows)).toEqual(rows);
  });

  it('are the top 4 of a measure that adds up, the others summed for each bucket and named for the count', () => {
    const { data, rest } = cardOf(cost, answer(['a', 'b', 'c', 'd', 'e', '', 'g']));
    expect(rest).toEqual({ sums: true, names: ['e', '(none)', 'g'], places: ['a', 'b', 'c', 'd', 'e', '', 'g'] });
    expect([...new Set(data.rows.map((r) => r.keys[0]))]).toEqual(['a', 'b', 'c', 'd', '_other']);
    expect(data.rows.slice(-2)).toEqual([{ keys: ['_other', DAYS[0]], values: [5 + 6 + 7] }, { keys: ['_other', DAYS[1]], values: [18] }]);
    // The answer is this measure's alone now, its total too.
    expect(data.columns.map((c) => c.name)).toEqual(['operation', 'day', 'cost_usd']);
    expect(data.rows[0].values).toEqual([1]);
    expect(data.totals).toMatchObject({ values: [42], previous: [40] });
  });

  it('count no others past the keys one answer names, and add those up too', () => {
    const { data, rest } = cardOf(cost, answer(['a', 'b', 'c', 'd', 'e', '_other']));
    expect(rest).toEqual({ sums: true, places: ['a', 'b', 'c', 'd', 'e'] });
    expect(data.rows.at(-1)).toEqual({ keys: ['_other', DAYS[1]], values: [11] });
  });

  it('leave a key that is zero over the whole range to the others, and name the next one in its place', () => {
    const res = answer(['a', 'b', 'c', 'd', 'e', 'f']);
    const zero = (keys: string[]) => ({ ...res, rows: res.rows.map((r) => (keys.includes(r.keys[0]) ? { ...r, values: [null, 0] } : r)) });
    const { data, rest } = cardOf(cost, zero(['a', 'c']));
    expect([...new Set(data.rows.map((r) => r.keys[0]))]).toEqual(['b', 'd', 'e', 'f', '_other']);
    // They are in the count, and each key keeps its rank, so its color.
    expect(rest).toEqual({ sums: true, names: ['a', 'c'], places: ['a', 'b', 'c', 'd', 'e', 'f'] });
    expect(data.rows.at(-1)!.values).toEqual([0]);
    // A chart that is zero all over names its first keys.
    expect(cardOf(cost, zero(['a', 'b', 'c', 'd', 'e', 'f'])).rest).toMatchObject({ names: ['e', 'f'] });
  });

  it('leave a rate and a percentile whole: their others are drawn apart, never added up', () => {
    const res = answer(['a', 'b', 'c', 'd', 'e', 'f']);
    expect(cardOf(perCall, res)).toEqual({ data: res, rest: { sums: false, top: 4 } });
  });

  it('never add up a count of distinct calls: a call with attempts under two keys the card does not name is one call of the rest, not two', () => {
    // Six vendors on one day. One call failed at e and was answered by f: it is a call of each, as the server counts
    // the calls of a key at the attempts grain, and one of the 12 calls of the day.
    const byVendor = (measure: string, grain?: 'calls'): ChartDef =>
      ({ key: 'c1', title: `${measure} by vendor`, type: 'line', span: 1, query: { ...(grain ? { grain } : {}), measures: [measure], by: ['vendor'] } });
    const of = (measure: string, values: Record<string, number>): QueryResult => ({
      columns: [{ name: 'vendor', kind: 'key' }, { name: 'day', kind: 'time' }, { name: measure, kind: 'measure', unit: 'count', additive: true }],
      rows: Object.entries(values).map(([k, v]) => ({ keys: [k, DAYS[0]], values: [v] })),
      totals: { keys: [], values: [12] }, filters: [], source: 'raw', approximate: false,
    });
    const res = of('calls', { a: 4, b: 3, c: 2, d: 2, e: 1, f: 1 });
    const card = cardOf(byVendor('calls'), res, 'attempts');
    // No row adds e and f up to 2: each key keeps its own line, and the plot draws the ones past the top apart.
    expect(card).toEqual({ data: res, rest: { sums: false, top: 4 } });
    expect(card.data.rows.some((r) => r.keys[0] === '_other')).toBe(false);
    // A chart that names no grain is asked at the server's default, attempts, unless its plan says otherwise.
    expect(cardOf(byVendor('calls'), res)).toEqual(card);
    // At the calls grain a row is a call under one key: e and f are two calls there, and the rest is their sum.
    for (const summed of [cardOf(byVendor('calls'), res, 'calls'), cardOf(byVendor('calls', 'calls'), res)]) {
      expect(summed.rest).toEqual({ sums: true, names: ['e', 'f'], places: ['a', 'b', 'c', 'd', 'e', 'f'] });
      expect(summed.data.rows.at(-1)).toEqual({ keys: ['_other', DAYS[0]], values: [2] });
    }
    // Attempts are rows: they add up at their own grain.
    expect(cardOf(byVendor('attempts'), of('attempts', { a: 4, b: 3, c: 2, d: 2, e: 1, f: 1 }), 'attempts').data.rows.at(-1)).toEqual({ keys: ['_other', DAYS[0]], values: [2] });
    // The calls that ran without a price are counted distinct too. A key with none gives its place to the next, as
    // in a chart that adds up: the keys with a value come first, and the plot names the first four.
    const unpriced = cardOf(byVendor('unpriced_calls'), of('unpriced_calls', { a: 0, b: 3, c: 0, d: 2, e: 1, f: 1 }));
    expect(unpriced.rest).toEqual({ sums: false, top: 4 });
    expect(unpriced.data.rows.map((r) => [r.keys[0], r.values[0]])).toEqual([['b', 3], ['d', 2], ['e', 1], ['f', 1], ['a', 0], ['c', 0]]);
  });

  it('leave the answer as it is with four keys or fewer, and for a chart with no rest to speak of', () => {
    const four = answer(['a', 'b', 'c', 'd']);
    expect(cardOf(cost, four)).toEqual({ data: four, rest: { sums: true, names: [], places: ['a', 'b', 'c', 'd'] } });
    const res = answer(['a', 'b', 'c', 'd', 'e']);
    const many: ChartDef = { key: 'm', title: 'Tokens', type: 'line', span: 1, query: { measures: ['input_tokens', 'output_tokens'] } };
    for (const c of [many, { ...cost, type: 'table' as const }]) expect(cardOf(c, res)).toEqual({ data: res });
    const flat = { ...res, columns: res.columns.slice(1), rows: res.rows.slice(0, 2).map((r) => ({ ...r, keys: r.keys.slice(1) })) };
    expect(cardOf(cost, flat)).toEqual({ data: flat });
  });
});
