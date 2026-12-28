// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { ApiError } from '../../api/client';
import { NONE } from '../../lib/format';
import { pcBreakpoint, pcChips, pcDayLabel, pcDayShares, pcDays, pcFits, pcGroups, pcLever, pcMisses, pcNotBuilt, pcPts, pcRangeOf, pcWindow } from './data';
import type { CacheCalibration, CacheReportRow, CacheTier, CallRow } from './types';

function row(operation: string, tier: CacheTier, calls: number, more: Partial<CacheReportRow> = {}): CacheReportRow {
  return {
    operation, variant: 'default', vendor: 'fake-a', vendor_model: 'a-large', calls, predicted_read: 0.5, predicted_write: 0.1,
    modeled_read: 0.5, achieved_read: 0.5, achieved_write: 0.1, tier, error_30d: 0.02, plan_id: 0, calibration_id: 0,
    computed_at: '2026-11-23T06:00:00Z', ...more,
  };
}

function call(id: string, started_at: string, vendor: string | undefined, read: number): CallRow {
  return { call_id: id, started_at, status: 'ok', ...(vendor && { vendor }), usage: { input_tokens: 100, cache_read_tokens: read } };
}

describe('pcWindow and pcDays', () => {
  // The server reads prompt cache rows by UTC day: a window from mid-day would read 8 days for 7.
  it('reads the last 7 or 30 UTC days up to now, from a midnight', () => {
    const now = new Date('2026-11-23T12:00:00.123Z');
    expect(pcWindow('7d', now)).toEqual({ since: '2026-11-17T00:00:00Z', until: '2026-11-23T12:00:00Z' });
    expect(pcWindow('30d', now)).toEqual({ since: '2026-10-25T00:00:00Z', until: '2026-11-23T12:00:00Z' });
    expect(pcDays(pcWindow('7d', now).since, pcWindow('7d', now).until)).toHaveLength(7);
    expect(pcDays(pcWindow('30d', now).since, pcWindow('30d', now).until)).toHaveLength(30);
    // At midnight the day that just ended is the last: it has its whole 24 hours.
    expect(pcWindow('7d', new Date('2026-11-23T00:00:00Z'))).toEqual({ since: '2026-11-16T00:00:00Z', until: '2026-11-23T00:00:00Z' });
  });

  it('lists the UTC days the window touches, oldest first, the last one ending now', () => {
    const days = pcDays('2026-11-16T12:00:00Z', '2026-11-23T12:00:00Z');
    expect(days.map((d) => d.day)).toEqual(['2026-11-16', '2026-11-17', '2026-11-18', '2026-11-19', '2026-11-20', '2026-11-21', '2026-11-22', '2026-11-23']);
    expect(days[0]).toEqual({ day: '2026-11-16', since: '2026-11-16T00:00:00Z', until: '2026-11-17T00:00:00Z' });
    expect(days[7]).toEqual({ day: '2026-11-23', since: '2026-11-23T00:00:00Z', until: '2026-11-23T12:00:00Z' });
  });

  it('keeps at most the newest 30 days, and leaves out a day the window only ends at', () => {
    const days = pcDays('2026-10-24T12:00:00Z', '2026-11-23T12:00:00Z');
    expect(days).toHaveLength(30);
    expect(days[0].day).toBe('2026-10-25');
    expect(days[29].day).toBe('2026-11-23');
    expect(pcDays('2026-11-21T00:00:00Z', '2026-11-23T00:00:00Z').map((d) => d.day)).toEqual(['2026-11-21', '2026-11-22']);
  });
});

describe('pcGroups', () => {
  it('orders the tiers, drops empty ones and sorts operations by name', () => {
    const groups = pcGroups([
      row('zeta.chat', 'unknown', 12),
      row('alpha.chat', 'hot', 50, { vendor: 'fake-b' }),
      row('alpha.chat', 'hot', 40, { vendor: 'fake-a' }),
      row('gamma.chat', 'cold', 80),
    ]);
    expect(groups.map((g) => g.tier)).toEqual(['hot', 'cold', 'unknown']);
    expect(groups[0].operations.map((o) => o.operation)).toEqual(['alpha.chat']);
    expect(groups[0].operations[0].rows.map((r) => r.vendor)).toEqual(['fake-a', 'fake-b']);
    expect(groups[1].operations.map((o) => o.operation)).toEqual(['gamma.chat']);
    expect(groups[2].operations.map((o) => o.operation)).toEqual(['zeta.chat']);
  });

  // A hot card says its rows are predicted to read 80% or more: a warm row of the same operation is not one of them.
  it('files each row under its own tier, so an operation with rows of two tiers has a card in each', () => {
    const groups = pcGroups([
      row('beta.chat', 'hot', 900, { variant: 'a', vendor: 'fake-a', predicted_read: 0.87 }),
      row('beta.chat', 'warm', 60, { variant: 'a', vendor: 'fake-b', predicted_read: 0.58 }),
      row('beta.chat', 'hot', 800, { variant: 'b', vendor: 'fake-a', predicted_read: 0.83 }),
      row('alpha.chat', 'warm', 50),
    ]);
    expect(groups.map((g) => [g.tier, g.operations.map((o) => o.operation)])).toEqual([['hot', ['beta.chat']], ['warm', ['alpha.chat', 'beta.chat']]]);
    for (const g of groups) for (const o of g.operations) expect(o.rows.every((r) => r.tier === g.tier)).toBe(true);
    const [hot] = groups[0].operations;
    expect(hot.rows.map((r) => r.predicted_read)).toEqual([0.87, 0.83]);
    expect(groups[1].operations[1].rows.map((r) => r.predicted_read)).toEqual([0.58]);
    // beta.chat runs two variants, so even its warm card, with one, names it; alpha.chat runs one.
    expect(groups[1].operations.map((o) => o.many)).toEqual([false, true]);
    expect(hot.many).toBe(true);
  });

  it('gives nothing for no rows', () => {
    expect(pcGroups([])).toEqual([]);
  });
});

describe('pcChips', () => {
  it('names every lever in words, in order', () => {
    expect(pcChips({ ttl: 'long', breakpoints: ['system', 'message:-1'], affinity: 'signature', affinity_split: 4, warm_first: true }))
      .toEqual(['Lifetime: long', 'Breakpoint: system prompt', 'Breakpoint: last message', 'Vendor affinity: signature', 'Split across 4 keys', 'Warm first']);
  });

  it('leaves out the defaults', () => {
    expect(pcChips({ affinity: 'none', affinity_split: 1 })).toEqual([]);
    expect(pcChips({ ttl: 'short', breakpoints: [], affinity_split: 0, warm_first: false })).toEqual([]);
  });
});

describe('pcBreakpoint', () => {
  it('says where a breakpoint marks the prompt', () => {
    expect(['tools', 'system', 'message:3', 'message:-1', 'message:-2', 'odd'].map(pcBreakpoint))
      .toEqual(['tools', 'system prompt', 'message 3', 'last message', 'message 2 from the end', 'odd']);
  });
});

describe('pcLever', () => {
  it('puts each row of the levers table in words', () => {
    expect(pcLever('ttl', 'long')).toEqual({ name: 'Lifetime', value: 'Long' });
    expect(pcLever('breakpoints', 'tools,system')).toEqual({ name: 'Breakpoints', value: 'Tools, system prompt' });
    expect(pcLever('breakpoints', 'system,message:-1')).toEqual({ name: 'Breakpoints', value: 'System prompt, last message' });
    expect(pcLever('breakpoints', 'none')).toEqual({ name: 'Breakpoints', value: 'None' });
    expect(pcLever('affinity', 'signature')).toEqual({ name: 'Vendor affinity', value: 'Signature' });
    expect(pcLever('affinity_split', '1')).toEqual({ name: 'Affinity split', value: 'No split' });
    expect(pcLever('affinity_split', '4')).toEqual({ name: 'Affinity split', value: '4 keys' });
    expect(pcLever('warm_first', 'on')).toEqual({ name: 'Warm first', value: 'On' });
  });

  it('shows a lever it does not know as sent', () => {
    expect(pcLever('new_lever', 'x:1')).toEqual({ name: 'new_lever', value: 'x:1' });
  });
});

describe('pcDayShares', () => {
  it('weights each share by calls and skips null shares', () => {
    const shares = pcDayShares([
      row('a', 'hot', 300, { predicted_read: 0.9, modeled_read: 0.8, achieved_read: null }),
      row('a', 'hot', 100, { predicted_read: 0.5, modeled_read: null, achieved_read: 0.4 }),
    ]);
    expect(shares.predicted).toBeCloseTo(0.8);
    expect(shares.modeled).toBeCloseTo(0.8);
    expect(shares.achieved).toBeCloseTo(0.4);
  });

  it('gives null when every share is null, and for no rows', () => {
    const none = { predicted: null, modeled: null, achieved: null };
    expect(pcDayShares([row('a', 'unknown', 10, { predicted_read: null, modeled_read: null, achieved_read: null })])).toEqual(none);
    expect(pcDayShares([])).toEqual(none);
  });
});

describe('pcFits', () => {
  const cal = (id: number, vendor: string, vendor_model: string): CacheCalibration => ({
    id, project: 'demo', vendor, vendor_model, replicas: 2, stickiness: 0.8, error: 0.03, calls: 900,
    window_start: '2026-11-16T00:00:00Z', window_end: '2026-11-23T00:00:00Z', computed_at: '2026-11-23T09:00:00Z',
  });

  it("matches a fit on vendor and vendor model: another model's fit is not the operation's", () => {
    const rows = [row('support.reply', 'warm', 60, { vendor: 'fake-b', vendor_model: 'b-large' })];
    expect(pcFits([cal(4, 'fake-b', 'b-small')], rows)).toEqual([{ vendor: 'fake-b', vendor_model: 'b-large', fit: undefined }]);
    const large = cal(5, 'fake-b', 'b-large');
    expect(pcFits([cal(4, 'fake-b', 'b-small'), large], rows)).toEqual([{ vendor: 'fake-b', vendor_model: 'b-large', fit: large }]);
  });

  it('lists each vendor and vendor model once, by vendor then model', () => {
    const rows = [
      row('support.reply', 'hot', 900, { variant: 'a', vendor: 'fake-b', vendor_model: 'b-large' }),
      row('support.reply', 'hot', 800, { variant: 'b' }),
      row('support.reply', 'hot', 700, { variant: 'a' }),
      row('support.reply', 'hot', 10, { vendor: 'fake-a', vendor_model: 'a-1' }),
    ];
    expect(pcFits([], rows).map((f) => `${f.vendor}/${f.vendor_model}`)).toEqual(['fake-a/a-1', 'fake-a/a-large', 'fake-b/b-large']);
    expect(pcFits([cal(1, 'fake-a', 'a-large')], [])).toEqual([]);
  });
});

describe('pcMisses', () => {
  it('keeps calls with a vendor that read nothing, newest first, at most n', () => {
    const calls = [
      call('c1', '2026-11-23T10:00:00Z', 'fake-a', 0),
      call('c2', '2026-11-23T11:00:00Z', 'fake-a', 1200),
      call('c3', '2026-11-23T11:30:00Z', undefined, 0),
      call('c4', '2026-11-23T11:45:00Z', 'fake-b', 0),
      call('c5', '2026-11-23T09:00:00Z', 'fake-b', 0),
      { call_id: 'c6', started_at: '2026-11-23T11:50:00Z', status: 'ok', vendor: 'fake-a' } satisfies CallRow,
    ];
    expect(pcMisses(calls).map((c) => c.call_id)).toEqual(['c4', 'c1', 'c5']);
    expect(pcMisses(calls, 2).map((c) => c.call_id)).toEqual(['c4', 'c1']);
  });
});

describe('pcNotBuilt', () => {
  it('is true only for the 404 of a route that is not built yet', () => {
    expect(pcNotBuilt(new ApiError(404, 'not_found', 'GET /admin/v1/cache/report is not built yet'))).toBe(true);
    expect(pcNotBuilt(new ApiError(404, 'not_found', 'no call with this id'))).toBe(false);
    expect(pcNotBuilt(new ApiError(500, 'internal', 'GET /admin/v1/cache/report is not built yet'))).toBe(false);
    expect(pcNotBuilt(new Error('is not built yet'))).toBe(false);
    expect(pcNotBuilt(undefined)).toBe(false);
  });
});

describe('pcDayLabel', () => {
  it('names a UTC day, from a date or from a time, whatever the time zone', () => {
    expect(pcDayLabel('2026-11-21')).toBe('Nov 21');
    expect(pcDayLabel('2026-11-22T00:00:00Z')).toBe('Nov 22');
    expect(pcDayLabel('2026-01-01T23:59:59Z')).toBe('Jan 1');
  });
});

describe('pcRangeOf', () => {
  it('reads ?range=, the ?window= of an older link, and 7 days for anything else', () => {
    const q = (text: string) => new URLSearchParams(text);
    expect(pcRangeOf(q('range=30d'))).toBe('30d');
    expect(pcRangeOf(q('window=30d'))).toBe('30d');
    expect(pcRangeOf(q('window=30d&range=7d'))).toBe('7d');   // the newer name wins
    expect(pcRangeOf(q(''))).toBe('7d');
    expect(pcRangeOf(q('range=24h'))).toBe('7d');
  });
});

describe('pcPts', () => {
  it('writes a share difference in points', () => {
    expect(pcPts(0.031)).toBe('± 3.1\u00a0pts');
    expect(pcPts(0)).toBe('± 0.0\u00a0pts');
    expect(pcPts(-0.031)).toBe('± 3.1\u00a0pts');   // either way
    expect(pcPts(null)).toBe(NONE);            // the dash every empty cell shows
  });
});
