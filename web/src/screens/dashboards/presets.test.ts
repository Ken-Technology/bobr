// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { MEASURES } from '../analytics/analytics';
import { keyed, PRESET_NAMES, presetNamed, PRESETS } from './presets';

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
