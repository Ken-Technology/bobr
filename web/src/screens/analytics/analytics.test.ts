// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import {
  buckets,
  formatValue,
  type QueryResult,
  type QueryRow,
  seriesFrom,
  specs,
  tableFrom,
  titleFor,
  viewFrom,
  viewQuery,
  windowFor,
} from './analytics';
import { answer } from './fixtures';

function result(rows: QueryRow[], total?: number): QueryResult {
  return {
    columns: [],
    rows,
    totals: { keys: [], values: total === undefined ? [] : [total] },
    filters: [],
    source: 'raw',
    approximate: false,
  };
}

const NOW = new Date('2026-11-24T10:20:00Z');

describe('the view in the address', () => {
  it('falls back to cost by operation over 24 hours, and writes only what differs', () => {
    expect(viewFrom(new URLSearchParams(''))).toEqual({ measure: 'cost_usd', by: 'operation', range: '24h' });
    expect(viewFrom(new URLSearchParams('measure=latency&by=tenant&range=1y'))).toEqual({ measure: 'cost_usd', by: 'operation', range: '24h' });
    expect(viewFrom(new URLSearchParams('measure=errors&by=vendor&range=7d'))).toEqual({ measure: 'errors', by: 'vendor', range: '7d' });

    expect(viewQuery({ measure: 'cost_usd', by: 'operation', range: '24h' })).toBe('');
    expect(viewQuery({ measure: 'errors', by: 'vendor', range: '7d' })).toBe('measure=errors&by=vendor&range=7d');
    expect(viewQuery({ measure: 'cost_usd', by: 'model', range: '30d' })).toBe('by=model&range=30d');
    for (const v of [{ measure: 'calls', by: 'group', range: '30d' }, { measure: 'cost_usd', by: 'vendor', range: '24h' }] as const) {
      expect(viewFrom(new URLSearchParams(viewQuery(v)))).toEqual(v);
    }
  });

  it('titles the page after the measure and the breakdown', () => {
    expect(titleFor({ measure: 'cost_usd', by: 'operation', range: '24h' })).toBe('Cost by operation');
    expect(titleFor({ measure: 'errors', by: 'vendor', range: '24h' })).toBe('Errors by vendor');
    expect(titleFor({ measure: 'calls', by: 'model', range: '7d' })).toBe('Calls by model');
  });
});

describe('the queries of a view', () => {
  it('round the window up to the next bucket start and ask for the top 8', () => {
    expect(windowFor({ measure: 'cost_usd', by: 'operation', range: '24h' }, NOW))
      .toEqual({ since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z' });
    expect(windowFor({ measure: 'cost_usd', by: 'operation', range: '7d' }, NOW))
      .toEqual({ since: '2026-11-18T00:00:00Z', until: '2026-11-25T00:00:00Z' });
    expect(windowFor({ measure: 'cost_usd', by: 'operation', range: '30d' }, NOW))
      .toEqual({ since: '2026-10-26T00:00:00Z', until: '2026-11-25T00:00:00Z' });
    // On a bucket's first instant, the window still holds that bucket.
    expect(windowFor({ measure: 'calls', by: 'group', range: '24h' }, new Date('2026-11-24T10:00:00Z')).until).toBe('2026-11-24T11:00:00Z');

    const { series, table } = specs({ measure: 'errors', by: 'vendor', range: '24h' }, NOW);
    const both = { measures: ['errors'], by: ['vendor'], since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z', limit: 8 };
    expect(table).toEqual(both);
    expect(series).toEqual({ ...both, interval: 'hour' });
    expect(specs({ measure: 'calls', by: 'model', range: '30d' }, NOW).series.interval).toBe('day');
  });

  it('list every bucket start in the window, the end left out', () => {
    expect(buckets('2026-11-23T22:00:00Z', '2026-11-24T02:00:00Z', 'hour'))
      .toEqual(['2026-11-23T22:00:00Z', '2026-11-23T23:00:00Z', '2026-11-24T00:00:00Z', '2026-11-24T01:00:00Z']);
    expect(buckets('2026-11-29T00:00:00Z', '2026-12-02T00:00:00Z', 'day'))
      .toEqual(['2026-11-29T00:00:00Z', '2026-11-30T00:00:00Z', '2026-12-01T00:00:00Z']);
    expect(buckets('2026-11-24T00:00:00Z', '2026-11-24T00:00:00Z', 'hour')).toEqual([]);
  });
});

describe('what the chart and the table draw', () => {
  const bks = buckets('2026-11-24T08:00:00Z', '2026-11-24T12:00:00Z', 'hour');

  it('makes one line per key in the answer order, Others last, 0 where a bucket has no row', () => {
    const res = result([
      { keys: ['support.reply', '2026-11-24T08:00:00Z'], values: [5] },
      { keys: ['support.reply', '2026-11-24T10:00:00.000Z'], values: [7] },
      { keys: ['_other', '2026-11-24T09:00:00Z'], values: [1] },
      { keys: ['agents.plan', '2026-11-24T11:00:00Z'], values: [4] },
      { keys: ['search.embed', '2026-11-24T09:00:00Z'], values: [null] },
      { keys: ['search.embed', '2026-11-24T08:00:00Z'], values: [2] },
    ]);
    expect(seriesFrom(res, bks)).toEqual([
      { key: 'support.reply', values: [5, 0, 7, 0] },
      { key: 'agents.plan', values: [0, 0, 0, 4] },
      { key: 'search.embed', values: [2, 0, 0, 0] },
      { key: '_other', values: [0, 1, 0, 0] },
    ]);
  });

  it('draws at most 8 lines and adds the rest to Others', () => {
    const rows: QueryRow[] = [];
    for (let i = 1; i <= 9; i++) rows.push({ keys: [`k${i}`, '2026-11-24T08:00:00Z'], values: [10 - i] });
    rows.push({ keys: ['_other', '2026-11-24T08:00:00Z'], values: [0.5] });
    const lines = seriesFrom(result(rows), bks);
    expect(lines.map((s) => s.key)).toEqual(['k1', 'k2', 'k3', 'k4', 'k5', 'k6', 'k7', 'k8', '_other']);
    expect(lines[8].values[0]).toBe(1.5); // k9 and _other
  });

  it('gives each row its share, names Others and the empty key, and formats values in their unit', () => {
    const rows = tableFrom(result([
      { keys: ['_other'], values: [10] },
      { keys: ['support.reply'], values: [50] },
      { keys: [''], values: [10] },
      { keys: ['agents.plan'], values: [30] },
    ], 100));
    expect(rows).toEqual([
      { key: 'support.reply', label: 'support.reply', value: 50, share: 0.5 },
      { key: '', label: '(none)', value: 10, share: 0.1 },
      { key: 'agents.plan', label: 'agents.plan', value: 30, share: 0.3 },
      { key: '_other', label: 'Others', value: 10, share: 0.1 },
    ]);
    expect(rows.reduce((s, r) => s + (r.share ?? 0), 0)).toBeCloseTo(1);

    expect(tableFrom(result([{ keys: ['a'], values: [0] }, { keys: ['b'], values: [null] }], 0)).map((r) => r.share)).toEqual([null, null]);
    // With no totals, the total is the sum of the rows.
    expect(tableFrom(result([{ keys: ['a'], values: [3] }, { keys: ['b'], values: [1] }])).map((r) => r.share)).toEqual([0.75, 0.25]);

    expect(formatValue(1234.5, 'usd')).toBe('$1,234.50');
    expect(formatValue(0.0042, 'usd')).toBe('$0.0042');
    expect(formatValue(1204, 'count')).toBe('1,204');
    expect(formatValue(3.6, 'count')).toBe('4');
  });
});

describe('the demo fixture', () => {
  const now = NOW.getTime();

  it('answers the top keys and folds the rest into _other, adding up to the totals', () => {
    const { table, series } = specs({ measure: 'cost_usd', by: 'operation', range: '24h' }, NOW);
    const t = answer(table, now).body as QueryResult;
    expect(t.rows.map((r) => r.keys[0]).slice(0, 2)).toEqual(['support.reply', 'agents.plan']);
    expect(t.rows).toHaveLength(9);
    expect(t.rows[8].keys).toEqual(['_other']);
    const sum = t.rows.reduce((s, r) => s + r.values[0]!, 0);
    expect(sum).toBeCloseTo(t.totals.values[0]!, 4);
    expect(t.columns).toEqual([
      { name: 'operation', kind: 'key' },
      { name: 'cost_usd', kind: 'measure', unit: 'usd', additive: true },
    ]);

    const s = answer(series, now).body as QueryResult;
    expect(s.columns.map((c) => c.kind)).toEqual(['key', 'time', 'measure']);
    expect(new Set(s.rows.map((r) => r.keys[0])).size).toBe(9);
    // No row after now: the last bucket is the hour now is in.
    expect(s.rows.every((r) => r.keys[1] < '2026-11-24T11:00:00Z')).toBe(true);
    expect(s.totals.values[0]).toBeCloseTo(t.totals.values[0]!, 4);
  });

  it('refuses a measure the server does not answer yet', () => {
    expect(answer({ measures: ['latency_p95_ms'] }, now)).toEqual({
      status: 400,
      body: { error: { code: 'invalid', message: 'measure latency_p95_ms is not built yet' } },
    });
  });
});
