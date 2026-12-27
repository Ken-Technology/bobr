// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { chartOf, draftOf } from './AddChart';
import type { DashboardChart } from './presets';

// A chart as the API can store one and the sheet cannot make: two measures, a grain, two groupings, a window.
const RATES: DashboardChart = {
  title: 'Rates', type: 'line', span: 2,
  query: { grain: 'calls', measures: ['error_rate', 'fallback_rate'], by: ['operation', 'model'], where: 'status:ok', window: '7d', limit: 5 },
};

describe('the chart a draft stores', () => {
  it('is one metric, its grouping and its filter for a new chart', () => {
    const d = { ...draftOf(), measure: 'cost_usd', by: 'operation', where: ' status:ok ' };
    expect(chartOf(d)).toEqual({ title: 'Cost by operation', type: 'line', span: 1, query: { measures: ['cost_usd'], by: ['operation'], where: 'status:ok' } });
    // A number is not split.
    expect(chartOf({ ...d, type: 'number', where: '' })).toEqual({ title: 'Cost', type: 'number', span: 1, query: { measures: ['cost_usd'] } });
  });

  it('keeps what the form does not hold of the chart being changed', () => {
    // Only the title changed: the other measure, the grain, the second grouping, the window and the limit stay.
    expect(chartOf({ ...draftOf(RATES), title: 'Failing and falling back' }, RATES)).toEqual({ ...RATES, title: 'Failing and falling back' });
    expect(chartOf({ ...draftOf(RATES), type: 'table', span: 1 }, RATES)).toEqual({ ...RATES, type: 'table', span: 1 });
  });

  it('overwrites the first grouping and the filter, which the form holds', () => {
    const d = draftOf(RATES);
    expect(chartOf({ ...d, by: 'vendor', where: 'vendor:fake-a' }, RATES).query).toEqual({ ...RATES.query, by: ['vendor', 'model'], where: 'vendor:fake-a' });
    // The second grouping picked as the first is not asked twice.
    expect(chartOf({ ...d, by: 'model' }, RATES).query.by).toEqual(['model']);
    // No grouping, and no filter, are none in the query: not an empty list or an empty text.
    const bare = chartOf({ ...d, by: 'none', where: '' }, RATES).query;
    expect(bare).toEqual({ grain: 'calls', measures: ['error_rate', 'fallback_rate'], window: '7d', limit: 5 });
    expect('by' in bare || 'where' in bare).toBe(false);
    // A number keeps no grouping.
    expect('by' in chartOf({ ...d, type: 'number' }, RATES).query).toBe(false);
  });

  it('makes a chart of another metric alone: the measures and the grain of the old one go', () => {
    const d = draftOf(RATES);
    expect(chartOf({ ...d, measure: 'latency_p95_ms' }, RATES).query).toEqual({ measures: ['latency_p95_ms'], by: ['operation', 'model'], where: 'status:ok', window: '7d', limit: 5 });
    // A second grouping the new metric's grain does not have goes too.
    expect(chartOf({ ...d, measure: 'spans', by: 'operation', where: '' }, RATES).query).toEqual({ measures: ['spans'], by: ['operation', 'model'], window: '7d', limit: 5 });
    expect(chartOf({ ...d, measure: 'traces', by: 'trace_name', where: '' }, RATES).query).toEqual({ measures: ['traces'], by: ['trace_name'], window: '7d', limit: 5 });
  });
});
