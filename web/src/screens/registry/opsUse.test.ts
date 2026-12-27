// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { daySpec, health, opSpec } from './opsUse';

describe('daySpec', () => {
  it('asks for the calls and the cost of every operation from the top of the hour, 24 hours back', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    // One query, so the calls, the p95, the error rate and the cost of a row are of one range.
    expect(daySpec(at)).toEqual({
      grain: 'calls', measures: ['calls', 'error_rate', 'call_latency_p95_ms', 'cost_usd'], by: ['operation'],
      since: '2026-12-26T10:00:00.000Z', limit: 50, order: '-calls',
    });
    // A redraw within the hour asks the same question, so nothing is sent again.
    expect(daySpec(at + 15 * 60_000)).toEqual(daySpec(at));
  });

  it("asks the same 24 hours for one operation by its name, for the operation's page", () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    expect(opSpec('support.reply', at)).toEqual({
      grain: 'calls', measures: ['calls', 'error_rate', 'call_latency_p95_ms', 'cost_usd'], where: 'operation:support.reply',
      since: '2026-12-26T10:00:00.000Z',
    });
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
