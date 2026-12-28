// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { NONE } from '../../lib/format';
import { change, minusSigns, MINUS, sig4Change, unitOf, value } from './units';

describe('a metric in its unit', () => {
  it('reads the unit from the name', () => {
    expect(['cost_per_call', 'latency_ms', 'latency_p95', 'error_rate', 'outcome:resolved', 'output_tokens', 'reply_rate'].map(unitOf))
      .toEqual(['usd', 'ms', 'ms', 'pct', 'pct', 'count', 'num']);
  });
  it('writes a value and a change', () => {
    expect([change('error_rate', 2, 0.25), change('latency_ms', 0, -60), change('cost_per_call', 5, 0.0123), value('cost_per_call', 5, 0.0042)])
      .toEqual(['+25.0%', '\u221260\u00a0ms', '+$0.01230', '$0.00420']);
  });
  it('writes a negative number with the minus sign, never a hyphen, and nothing as the dash', () => {
    expect(MINUS).toBe('\u2212');
    expect([change('cost_per_call', 5, -0.0123), value('reply_rate', 2, -0.5), sig4Change(-0.0038), sig4Change(144), sig4Change(0)])
      .toEqual(['\u2212$0.01230', '\u22120.50', '\u22120.0038', '+144', '0']);
    // A change that rounds to zero has no sign.
    expect(change('latency_ms', 0, -0.12)).toBe('0\u00a0ms');
    expect([change('latency_ms', 0, undefined), value('latency_ms', 0, undefined)]).toEqual([NONE, NONE]);
  });
  it("gives the server's words the minus sign before a number, and leaves a name's hyphen", () => {
    expect(minusSigns('-2.7% and -$3')).toBe('\u22122.7% and \u2212$3');
    expect(minusSigns(' on latency_ms is -2.7% (95% interval -8.1% to +2.7%); low-thinking and large-1 stay, so does -$0.01 as [-$0.01, -.5]'))
      .toBe(' on latency_ms is \u22122.7% (95% interval \u22128.1% to +2.7%); low-thinking and large-1 stay, so does \u2212$0.01 as [\u2212$0.01, \u2212.5]');
  });
});
