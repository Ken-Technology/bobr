// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { target } from './fixtures';
import { busyRate, cancelMs, facts, failRate, inFlight, span, sortTargets, targetName, times } from './targets';

describe('targetName', () => {
  it('is vendor@lane', () => {
    expect(targetName(target('small-1', 'fake-a', 'batch'))).toBe('fake-a@batch');
  });
});

describe('sortTargets', () => {
  it('orders by model, then batch, flex, sync, then an unknown lane, then vendor', () => {
    const ts = [
      target('small-1', 'fake-a', 'sync'),
      target('small-1', 'fake-a', 'later'),
      target('large-1', 'fake-b', 'sync'),
      target('small-1', 'fake-b', 'batch'),
      target('small-1', 'fake-a', 'flex'),
      target('small-1', 'fake-a', 'batch'),
      target('large-1', 'fake-a', 'batch'),
    ];
    const sorted = sortTargets(ts).map((t) => `${t.model} ${targetName(t)}`);
    expect(sorted).toEqual([
      'large-1 fake-a@batch',
      'large-1 fake-b@sync',
      'small-1 fake-a@batch',
      'small-1 fake-b@batch',
      'small-1 fake-a@flex',
      'small-1 fake-a@sync',
      'small-1 fake-a@later',
    ]);
    expect(ts[0].target.lane).toBe('sync'); // the input stays as it was
  });
});

describe('inFlight', () => {
  it('is "3 of 10" for a batch target', () => {
    expect(inFlight({ ...target('small-1', 'fake-a', 'batch'), in_flight: 3, max_active: 10 })).toEqual({ text: '3 of 10', fraction: 0.3 });
  });

  it('fills the bar at most once', () => {
    expect(inFlight({ ...target('small-1', 'fake-a', 'batch'), in_flight: 12, max_active: 10 })?.fraction).toBe(1);
  });

  it('is undefined when max_active is 0', () => {
    expect(inFlight({ ...target('small-1', 'fake-a', 'sync'), in_flight: 0, max_active: 0 })).toBeUndefined();
  });
});

describe('times', () => {
  it('is the turnaround for a batch target, in ms', () => {
    const t = target('small-1', 'fake-a', 'batch', { turnaround_p50_s: 30, turnaround_p95_s: 48, latency_p50_ms: 1, latency_p95_ms: 2 });
    expect(times(t)).toEqual({ p50: 30_000, p95: 48_000 });
  });

  it('is the call latency for sync and flex', () => {
    const t = target('small-1', 'fake-a', 'flex', { turnaround_p50_s: 30, turnaround_p95_s: 48, latency_p50_ms: 900, latency_p95_ms: 4000 });
    expect(times(t)).toEqual({ p50: 900, p95: 4000 });
  });

  it('leaves out a number the answer does not carry', () => {
    const t = target('small-1', 'fake-a', 'sync');
    const stats = { ...t.stats } as Partial<typeof t.stats>;
    delete stats.latency_p95_ms;
    expect(times({ ...t, stats: stats as typeof t.stats })).toEqual({ p50: t.stats.latency_p50_ms, p95: undefined });
  });
});

describe('cancelMs and busyRate', () => {
  it('give the cancel time on the batch lane only', () => {
    expect(cancelMs(target('small-1', 'fake-a', 'batch', { cancel_s: 90 }))).toBe(90_000);
    expect(cancelMs(target('small-1', 'fake-a', 'flex', { cancel_s: 90 }))).toBeUndefined();
  });

  it('give the busy rate on the flex lane only', () => {
    expect(busyRate(target('small-1', 'fake-a', 'flex', { flex_busy_rate: 0.06 }))).toBe(0.06);
    expect(busyRate(target('small-1', 'fake-a', 'sync', { flex_busy_rate: 0.06 }))).toBeUndefined();
  });
});

describe('span', () => {
  it('writes short times as duration does, then minutes and hours', () => {
    expect(span(820)).toBe('820 ms');
    expect(span(48_000)).toBe('48 s');
    expect(span(90_000)).toBe('1.5 min');
    expect(span(25 * 60_000)).toBe('25 min');
    expect(span(2.4 * 3_600_000)).toBe('2.4 h');
    expect(span(24 * 3_600_000)).toBe('24 h');
  });
});

describe('failRate and busyRate', () => {
  it('are nothing before the first sample, not 0%', () => {
    const none = target('small-1', 'fake-a', 'flex', { samples: 0, row_fail_rate: 0, flex_busy_rate: 0 });
    expect(failRate(none)).toBeUndefined();
    expect(busyRate(none)).toBeUndefined();
    const some = target('small-1', 'fake-a', 'flex', { samples: 3, row_fail_rate: 0, flex_busy_rate: 0.06 });
    expect(failRate(some)).toBe(0);
    expect(busyRate(some)).toBe(0.06);
  });

  it('keep the rate of an answer that leaves samples out', () => {
    const t = target('small-1', 'fake-a', 'batch', { row_fail_rate: 0.03 });
    delete (t.stats as Partial<typeof t.stats>).samples;
    expect(failRate(t)).toBe(0.03);
  });
});

describe('facts', () => {
  it('are the numbers a phone shows under a target, the ones the answer carries', () => {
    const batch = target('small-1', 'fake-a', 'batch', {
      samples: 12, turnaround_p50_s: 31, turnaround_p95_s: 48, cancel_s: 90, row_fail_rate: 0.03,
    }, { in_flight: 2, max_active: 10 });
    expect(facts(batch)).toEqual(['p50 31 s', 'p95 48 s', 'cancel 1.5 min', '3.0% row failures', '2 of 10 in flight', '12 samples']);
    const flex = target('small-1', 'fake-a', 'flex', { samples: 1, latency_p50_ms: 2400, latency_p95_ms: 9800, row_fail_rate: 0.01, flex_busy_rate: 0.06 });
    expect(facts(flex)).toEqual(['p50 2.4 s', 'p95 9.8 s', '1.0% row failures', 'busy 6.0%', '1 sample']);
    // A prior with no sample yet: its planned times, no failure rate.
    const prior = target('small-1', 'fake-b', 'batch', { source: 'prior', samples: 0, turnaround_p50_s: 3600, turnaround_p95_s: 86_400, cancel_s: 600 });
    expect(facts(prior)).toEqual(['p50 1.0 h', 'p95 24 h', 'cancel 10 min', '0 of 20 in flight', '0 samples']);
  });
});
