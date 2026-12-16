// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { breakerWords } from './breaker';

describe('breakerWords', () => {
  it("says the server's numbers", () => {
    expect(breakerWords({ failures: 5, cool_down_ms: 30_000, vendor_cool_down_ms: 300_000, max_open_ms: 3_600_000, slow_timeout_ms: 5_000 })).toBe(
      "After 5 failures in a row, bobr stops sending this model's calls to that vendor for 30 s, then lets one call through to try it again. " +
        'A rate limit with a wait stops it for that wait, never longer than 1 hour. ' +
        'A billing or key failure stops every model of that vendor for 5 minutes. ' +
        "A timeout counts as a failure only once the try has run 5.0 s, or the vendor's own timeout when that is shorter.",
    );
  });

  it('words other numbers', () => {
    const s = breakerWords({ failures: 1, cool_down_ms: 60_000, vendor_cool_down_ms: 90_000, max_open_ms: 7_200_000, slow_timeout_ms: 500 });
    expect(s).toContain('After 1 failure in a row');
    expect(s).toContain('for 1 minute, then');
    expect(s).toContain('never longer than 2 hours');
    expect(s).toContain('for 90 s.');
    expect(s).toContain('has run 500 ms');
  });

  it('says a wait in hours or minutes only when it is whole, and counts through count', () => {
    const s = breakerWords({ failures: 1200, cool_down_ms: 45_000, vendor_cool_down_ms: 5_400_000, max_open_ms: 1_500, slow_timeout_ms: 12_000 });
    expect(s).toContain('After 1,200 failures in a row');
    expect(s).toContain('for 45 s, then');
    expect(s).toContain('never longer than 1.5 s.');
    expect(s).toContain('every model of that vendor for 90 minutes.');
    expect(s).toContain('has run 12 s,');
  });
});
