// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { MEASURES, type QueryResult } from '../analytics/analytics';
import { planFor, type Request } from './plan';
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

  it('hold six line charts each, titled and keyed', () => {
    const titles = (name: string) => presetNamed(name)!.charts.map((c) => c.title);
    expect(titles('overview')).toEqual(['Calls', 'Cost', 'Error rate', 'Latency p95', 'Fallback rate', 'Tokens']);
    expect(titles('cost-and-tokens')).toEqual(['Cost', 'Cost per call', 'Input tokens', 'Output tokens', 'Reasoning tokens', 'Wasted cost']);
    expect(titles('latency')).toEqual(['Latency p50', 'Latency p95', 'Latency p99', 'Call latency p95', 'TTFT p50', 'TTFT p95']);
    expect(titles('errors')).toEqual(['Error rate', 'Failed calls', 'Errors', 'Fallback rate', 'Wasted cost', 'Truncated share']);
    expect(titles('vendors')).toEqual(['Calls', 'Cost', 'Error rate', 'Latency p95', 'Fallback rate', 'Price drift']);
    expect(titles('cache')).toEqual(['Cache share', 'Cache savings', 'Cache write premium', 'Cache read tokens', 'Cache write tokens', 'Calls by cache status']);
    expect(titles('agents')).toEqual(['Cost', 'Calls', 'Error rate', 'Call latency p95', 'Output tokens', 'Cost per call']);
    for (const d of PRESETS) {
      expect(d.charts.every((c) => c.type === 'line' && c.span === 1)).toBe(true);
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
    expect(PRESETS.flatMap((d) => d.charts).filter((x) => x.pinned)).toEqual([c]);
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
  const dash = presetNamed('cost-and-tokens')!;
  const [cost, perCall] = dash.charts;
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
