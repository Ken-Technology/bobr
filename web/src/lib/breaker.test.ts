// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { breakerWords, circuitOf, circuitWords, type OpenCircuit } from './breaker';

describe('breakerWords', () => {
  it("says the server's numbers", () => {
    expect(breakerWords({ failures: 5, cool_down_ms: 30_000, vendor_cool_down_ms: 300_000, max_open_ms: 3_600_000, slow_timeout_ms: 5_000 })).toBe(
      "After 5 failures in a row, bobr stops sending this model's calls to that vendor for 30\u00a0s, then lets one call through to try it again. " +
        'A rate limit with a wait stops it for that wait, never longer than 1 hour. ' +
        'A billing or key failure stops every model of that vendor for 5 minutes. ' +
        "A timeout counts as a failure only once the try has run 5.0\u00a0s, or the vendor's own timeout when that is shorter.",
    );
  });

  it('words other numbers', () => {
    const s = breakerWords({ failures: 1, cool_down_ms: 60_000, vendor_cool_down_ms: 90_000, max_open_ms: 7_200_000, slow_timeout_ms: 500 });
    expect(s).toContain('After 1 failure in a row');
    expect(s).toContain('for 1 minute, then');
    expect(s).toContain('never longer than 2 hours');
    expect(s).toContain('for 1\u00a0min 30\u00a0s.');
    expect(s).toContain('has run 500\u00a0ms');
  });

  it('says a wait in hours or minutes only when it is whole, and counts through count', () => {
    const s = breakerWords({ failures: 1200, cool_down_ms: 45_000, vendor_cool_down_ms: 5_400_000, max_open_ms: 1_500, slow_timeout_ms: 12_000 });
    expect(s).toContain('After 1,200 failures in a row');
    expect(s).toContain('for 45\u00a0s, then');
    expect(s).toContain('never longer than 1.5\u00a0s.');
    expect(s).toContain('every model of that vendor for 90 minutes.');
    expect(s).toContain('has run 12\u00a0s,');
  });
});

describe('circuits', () => {
  const now = Date.parse('2026-11-24T10:00:00Z');
  const at = (ms: number) => new Date(now + ms).toISOString();
  const model: OpenCircuit = { model: 'small-1', vendor: 'fake-a', until: at(20_000), trial: false };
  const vendor: OpenCircuit = { vendor: 'fake-a', until: at(4 * 60_000 - 500), trial: false };

  it('says how long bobr stops sending, or that the next call tries again', () => {
    expect(circuitWords(undefined, now)).toBe('');
    expect(circuitWords(model, now)).toBe('Stopped, 20 s left');
    expect(circuitWords({ ...model, until: at(19_200) }, now)).toBe('Stopped, 20 s left');
    expect(circuitWords({ ...model, until: at(400) }, now)).toBe('Stopped, ending');
    expect(circuitWords({ ...model, until: at(-400) }, now)).toBe('Stopped, ending');
    expect(circuitWords({ ...model, until: at(59_500) }, now)).toBe('Stopped, 1 min left');
    expect(circuitWords({ ...model, until: at(60_000) }, now)).toBe('Stopped, 1 min left');
    expect(circuitWords({ ...model, until: 'not a time' }, now)).toBe('Stopped, ending');
    expect(circuitWords(vendor, now)).toBe('Stopped for every model, 4 min left');
    expect(circuitWords({ ...model, until: at(-5_000), trial: true }, now)).toBe('Trying again with the next call');
  });

  it("picks the vendor's own circuit first, else the row's model's", () => {
    const other: OpenCircuit = { model: 'large-1', vendor: 'fake-a', until: at(1000), trial: false };
    expect(circuitOf([other, model], 'small-1', 'fake-a')).toBe(model);
    expect(circuitOf([model, vendor], 'small-1', 'fake-a')).toBe(vendor);
    expect(circuitOf([model], 'small-1', 'fake-b')).toBeUndefined();
    expect(circuitOf(undefined, 'small-1', 'fake-a')).toBeUndefined();
  });
});
