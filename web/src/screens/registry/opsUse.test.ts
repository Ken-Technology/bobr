// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { QueryResult } from '../analytics/analytics';
import { daySince, daySpec, health, opDaySpec, opTiles, opUse } from './opsUse';

// answer is a query's answer with these totals; before is the totals of the 24 hours before.
const answer = (values: (number | null)[], before?: (number | null)[]): QueryResult => ({
  columns: [], filters: [], source: 'rollup', approximate: false, rows: [], totals: { keys: [], values, ...(before ? { previous: before } : {}) },
} as unknown as QueryResult);

describe('daySpec', () => {
  it('asks for the calls and the cost of every operation from the top of the hour, 24 hours back', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    expect(daySpec(at)).toEqual({
      grain: 'calls', measures: ['calls', 'error_rate', 'call_latency_p95_ms', 'cost_usd'], by: ['operation'],
      since: '2026-12-26T10:00:00.000Z', limit: 50, order: '-calls',
    });
    // A redraw within the hour asks the same question, so nothing is sent again.
    expect(daySpec(at + 15 * 60_000)).toEqual(daySpec(at));
    expect(daySince(at)).toBe('2026-12-26T10:00:00.000Z');
  });
});

describe('opDaySpec', () => {
  it('asks for one operation over the same 24 hours, with the 24 hours before', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    expect(opDaySpec('support.reply', at)).toEqual({
      grain: 'calls', measures: ['calls', 'error_rate', 'call_latency_p95_ms', 'cost_usd'], where: 'operation:support.reply',
      since: '2026-12-26T10:00:00.000Z', compare: 'previous',
    });
  });
});

describe('opUse', () => {
  it("reads the page's answer as the list reads a row, so the two say one status", () => {
    expect(opUse(undefined)).toEqual({});
    expect(opUse(answer([1204, 0.048, 4100, 12.5]))).toEqual({ calls: 1204, errorRate: 0.048, p95: 4100, cost: 12.5 });
    // No call: no rate and no time, whatever the answer holds for them.
    expect(opUse(answer([0, 0, null, 0]))).toEqual({ calls: 0, errorRate: undefined, p95: undefined, cost: 0 });
    expect(health(opUse(answer([24, 0.083, 420, 1])), false).value).toBe('error');
  });
});

describe('opTiles', () => {
  const said = (r: QueryResult | undefined) => opTiles(r).map((t) => [t.label, t.value, t.delta?.text, t.delta?.tone, t.hint]);

  it('writes the four numbers in the order of the list, each against the 24 hours before', () => {
    expect(said(answer([1204, 0.048, 4100, 12.5], [1000, 0.02, 4500, 10]))).toEqual([
      ['Calls', '1,204', '+20.4%', 'neutral', 'vs 1,000'],
      ['p95', '4.1 s', '\u22120.4 s', 'ok', 'vs 4.5 s'],
      ['Error rate', '4.8%', '+2.8 pts', 'fail', 'vs 2.0%'],
      ['Cost', '$12.50', '+25.0%', 'neutral', 'vs $10.00'],
    ]);
  });

  it('says what the number was before and no change when there was nothing to measure a change against', () => {
    // Nothing in the 24 hours before: a count and a cost say so, a rate and a time have nothing to stand against.
    expect(said(answer([26, 0.038, 13000, 1.3], [0, null, null, 0]))).toEqual([
      ['Calls', '26', undefined, undefined, 'vs 0'],
      ['p95', '13 s', undefined, undefined, undefined],
      ['Error rate', '3.8%', undefined, undefined, undefined],
      ['Cost', '$1.30', undefined, undefined, 'vs $0.00'],
    ]);
    // An answer with no window before has no line at all.
    expect(said(answer([26, 0.038, 13000, 1.3])).map((t) => t[4])).toEqual([undefined, undefined, undefined, undefined]);
  });

  it('draws a dash for the rate and the time of a day with no call, and for every number until the answer is read', () => {
    expect(said(answer([0, 0, null, 0], [10, 0.1, 900, 0.5])).map((t) => [t[1], t[2], t[4]])).toEqual([
      ['0', '\u2212100.0%', 'vs 10'], ['–', undefined, undefined], ['–', undefined, undefined], ['$0.00', '\u2212100.0%', 'vs $0.50'],
    ]);
    expect(said(undefined).map((t) => t[1])).toEqual(['–', '–', '–', '–']);
  });
});

describe('health', () => {
  it('reads the last 24 hours as one status and what the mark says', () => {
    expect(health({ calls: 1204, errorRate: 0.048 }, false)).toEqual({ value: 'ok', label: 'Serving: 1,204 calls in the last 24 hours' });
    expect(health({ calls: 1, errorRate: 0 }, false)).toEqual({ value: 'ok', label: 'Serving: 1 call in the last 24 hours' });
    expect(health({ calls: 24, errorRate: 0.083 }, false)).toEqual({ value: 'error', label: 'Failing: 8.3% of 24 calls failed in the last 24 hours' });
    expect(health({ calls: 20, errorRate: 0.05 }, false).value).toBe('error');
    expect(health({ calls: 0 }, false)).toEqual({ value: undefined, label: 'No calls in the last 24 hours' });
    expect(health({}, false)).toEqual({ value: undefined, label: 'Loading the calls of the last 24 hours' });
    expect(health({ folded: true }, false)).toEqual({ value: undefined, label: 'Not among the 50 operations with the most calls in the last 24 hours' });
    expect(health({ calls: 9 }, true)).toEqual({ value: undefined, label: 'The calls of the last 24 hours could not be read' });
  });
});
