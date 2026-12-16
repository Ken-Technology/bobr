// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { change, unitOf, value } from './units';

describe('a metric in its unit', () => {
  it('reads the unit from the name', () => {
    expect(['cost_per_call', 'latency_ms', 'latency_p95', 'error_rate', 'outcome:resolved', 'output_tokens', 'reply_rate'].map(unitOf))
      .toEqual(['usd', 'ms', 'ms', 'pct', 'pct', 'count', 'num']);
  });
  it('writes a value and a change', () => {
    expect([change('error_rate', 2, 0.25), change('latency_ms', 0, -60), change('cost_per_call', 5, 0.0123), value('cost_per_call', 5, 0.0042)])
      .toEqual(['+25.0%', '-60 ms', '+$0.01230', '$0.00420']);
  });
});
