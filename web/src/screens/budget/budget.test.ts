// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { type BudgetStatus, dateTime } from '../budgets/budgets';
import {
  alertWords, alertBand, type BudgetAlert, type BudgetPreview, burnPoints, burnSeries, chartLabel, dayEnd, dayStart, DAY, delivery, focusOn, forecastLine, lookupBucket,
  windowEnd, windowText, bucketMatches, bucketParts, bucketText,
} from './budget';

const T = (iso: string) => Date.parse(iso);

// The tests run in Node; the app's types leave Node's out, so name the one global they read.
declare const process: { env: Record<string, string | undefined> };

// month is a $5 budget of November 2026 in UTC that spent 4.1 by now.
function month(over: Partial<BudgetStatus> = {}): BudgetStatus {
  return {
    name: 'fake-a-monthly',
    spec: { match: { vendor: ['fake-a'] }, limit: 5, window: 'month', timezone: 'UTC', alert_at: [0.8], metric: 'usd', mode: 'enforce' },
    def_hash: 'h', state: 'alert', window_start: '2026-11-01T00:00:00Z', resets_at: '2026-12-01T00:00:00Z',
    spent: 4.1, limit: 5, used: 0.82, bucket_counts: { alert: 1 }, ...over,
  };
}

const NOW = T('2026-11-25T12:00:00Z');

// preview is a current window whose bucket "" spent by day, and crossed 80% on Nov 24 at 18:00.
const preview: BudgetPreview = {
  windows: [{
    start: '2026-11-01T00:00:00Z', end: '2026-12-01T00:00:00Z',
    buckets: [{
      bucket: '', spent: 4.1, limit: 5, calls_after_limit: 0,
      crossed: [{ fraction: 0.8, at: '2026-11-24T18:00:00Z' }],
      days: [{ day: '2026-11-23', spent: 3.5 }, { day: '2026-11-24', spent: 4.05 }, { day: '2026-11-25', spent: 4.1 }],
    }],
  }],
};

describe('budget detail rules', () => {
  it('ends a day at the next midnight in its time zone', () => {
    expect(dayEnd('2026-11-25', 'UTC')).toBe(T('2026-11-26T00:00:00Z'));
    expect(dayEnd('2026-11-25', 'America/New_York')).toBe(T('2026-11-26T05:00:00Z'));
    expect(dayEnd('2026-07-04', 'America/New_York')).toBe(T('2026-07-05T04:00:00Z'));
    // The day the clocks go forward ends on daylight time.
    expect(dayEnd('2026-03-08', 'America/New_York')).toBe(T('2026-03-09T04:00:00Z'));
    expect(dayEnd('2026-12-31', 'UTC')).toBe(T('2027-01-01T00:00:00Z'));
    expect(dayEnd('2026-11-25', 'Not/AZone')).toBe(T('2026-11-26T00:00:00Z'));
  });

  it('draws the burn through each day end and crossing, in time order, up to now', () => {
    expect(burnPoints(month(), preview, NOW)).toEqual([
      { t: T('2026-11-01T00:00:00Z'), v: 0 },
      { t: T('2026-11-23T00:00:00Z'), v: 0 }, // nothing spent before Nov 23
      { t: T('2026-11-24T00:00:00Z'), v: 3.5 },
      { t: T('2026-11-24T18:00:00Z'), v: 4 },
      { t: T('2026-11-25T00:00:00Z'), v: 4.05 },
      // Nov 25 ends after now: left out.
      { t: NOW, v: 4.1 },
    ]);
    // A day in New York ends at 05:00 UTC.
    const ny = month({ spec: { ...month().spec, timezone: 'America/New_York' } });
    expect(burnPoints(ny, preview, NOW).map((p) => p.t)).toContain(T('2026-11-24T05:00:00Z'));
  });

  it('keeps the burn flat over the days with no spend', () => {
    // Spend starts on Nov 20 and skips Nov 21: the line stays at 0 until Nov 20 and flat over Nov 21.
    const late: BudgetPreview = {
      windows: [{
        ...preview.windows[0],
        buckets: [{ ...preview.windows[0].buckets[0], crossed: [], days: [{ day: '2026-11-20', spent: 1 }, { day: '2026-11-22', spent: 2 }] }],
      }],
    };
    expect(burnPoints(month({ spent: 2, used: 0.4 }), late, NOW)).toEqual([
      { t: T('2026-11-01T00:00:00Z'), v: 0 },
      { t: T('2026-11-20T00:00:00Z'), v: 0 },
      { t: T('2026-11-21T00:00:00Z'), v: 1 },
      { t: T('2026-11-22T00:00:00Z'), v: 1 },
      { t: T('2026-11-23T00:00:00Z'), v: 2 },
      { t: NOW, v: 2 },
    ]);
  });

  it('starts a day at its midnight in its time zone', () => {
    expect(dayStart('2026-11-20', 'UTC')).toBe(T('2026-11-20T00:00:00Z'));
    expect(dayStart('2026-11-20', 'America/New_York')).toBe(T('2026-11-20T05:00:00Z'));
    // The days the clocks change start on the time before the change.
    expect(dayStart('2026-03-08', 'America/New_York')).toBe(T('2026-03-08T05:00:00Z'));
    expect(dayStart('2026-11-01', 'America/New_York')).toBe(T('2026-11-01T04:00:00Z'));
  });

  it('draws the burn as its two ends without a preview of this window', () => {
    const two = [{ t: T('2026-11-01T00:00:00Z'), v: 0 }, { t: NOW, v: 4.1 }];
    expect(burnPoints(month(), undefined, NOW)).toEqual(two);
    const old: BudgetPreview = { windows: [{ ...preview.windows[0], start: '2026-10-01T00:00:00Z' }] };
    expect(burnPoints(month(), old, NOW)).toEqual(two);
    // Another bucket than the one drawn.
    expect(burnPoints(month(), preview, NOW, 'tenant=t1')).toEqual(two);
  });

  it('leaves out a point above what is spent now', () => {
    const high: BudgetPreview = {
      windows: [{ ...preview.windows[0], buckets: [{ ...preview.windows[0].buckets[0], days: [{ day: '2026-11-20', spent: 9 }] }] }],
    };
    expect(burnPoints(month(), high, NOW).map((p) => p.v)).toEqual([0, 0, 4, 4.1]);
  });

  it('says the chart of a budget counted in calls or tokens without the word spend', () => {
    const calls = month({ spec: { ...month().spec, metric: 'calls', limit: 7 }, spent: 9, limit: 7, used: 9 / 7 });
    expect(chartLabel({ bucket: '', status: calls, why: 'one', ranOut: [], moreRanOut: 0 }, null)).toBe('Used 9 of 7 calls so far this month; the limit is used up.');
    const under = month({ spec: { ...month().spec, metric: 'calls', limit: 70 }, spent: 9, limit: 70, used: 9 / 70 });
    expect(chartLabel({ bucket: '', status: under, why: 'one', ranOut: [], moreRanOut: 0 }, null)).toBe('Used 9 of 70 calls so far this month.');
    expect(chartLabel({ bucket: '', status: month({ spent: 5, used: 1 }), why: 'one', ranOut: [], moreRanOut: 0 }, null)).toBe('Spend $5.00 of $5.00 so far this month; the limit is spent.');
  });

  it("dates a total window in the budget's time zone, not the viewer's", () => {
    const tz = process.env.TZ;
    process.env.TZ = 'America/Los_Angeles'; // west of UTC, where UTC midnight is the evening before
    try {
      const spec = { ...month().spec, window: 'total' as const, starts_at: '2026-11-01T00:00:00Z' };
      expect(windowText(spec)).toBe('total since Nov 1');
      const total = month({ spec, resets_at: undefined });
      expect(chartLabel({ bucket: '', status: total, why: 'one', ranOut: [], moreRanOut: 0 }, null)).toBe('Spend $4.10 of $5.00 so far since Nov 1.');
    } finally {
      if (tz === undefined) delete process.env.TZ;
      else process.env.TZ = tz;
    }
  });

  it('forecasts to the limit when it runs out before the window ends', () => {
    const st = month({ forecast: { bucket: '', spent: 4.1, remaining: 0.9, rate_per_day: 0.3, since: '2026-11-18T12:00:00Z', runs_out_at: '2026-11-28T12:00:00Z', runs_out_in_window: true } });
    expect(forecastLine(st, NOW)).toEqual([{ t: NOW, v: 4.1 }, { t: T('2026-11-28T12:00:00Z'), v: 5 }]);
  });

  it('forecasts to the window end at the rate when it runs out after it', () => {
    const st = month({ forecast: { bucket: '', spent: 4.1, remaining: 0.9, rate_per_day: 0.1, since: '2026-11-18T12:00:00Z', runs_out_at: '2026-12-04T12:00:00Z', runs_out_in_window: false } });
    const line = forecastLine(st, NOW)!;
    expect(line[1].t).toBe(T('2026-12-01T00:00:00Z'));
    expect(line[1].v).toBeCloseTo(4.1 + 0.1 * 5.5);
    // No forecast: the average since the window began, 4.1 over 24.5 days.
    const avg = forecastLine(month(), NOW)!;
    expect(avg[1].v).toBeCloseTo(4.1 + (4.1 / 24.5) * 5.5);
  });

  it('reads the burn and its forecast at even steps counted from now, with the ends of the window and of the forecast', () => {
    const start = T('2026-11-01T00:00:00Z');
    const end = T('2026-12-01T00:00:00Z');
    const out = T('2026-11-28T18:00:00Z');
    const points = burnPoints(month(), preview, NOW);
    const s = burnSeries(points, [{ t: NOW, v: 4.1 }, { t: out, v: 5 }], start, end);
    // A step a day from now (noon), back to the start and on to the end: so the lines are straight where they meet.
    expect(s.times[0]).toBe(start);
    expect(s.times.at(-1)).toBe(end);
    expect(s.times).toEqual([...s.times].sort((a, b) => a - b));
    const at = (t: number) => s.times.indexOf(t);
    expect(at(NOW)).toBe(25);
    expect(at(T('2026-11-01T12:00:00Z'))).toBe(1);
    expect(at(T('2026-11-24T12:00:00Z'))).toBe(24);
    expect(at(T('2026-11-26T12:00:00Z'))).toBe(26);
    // The moment the forecast ends takes the place of the step nearest it, Nov 28 at noon.
    expect(at(T('2026-11-28T12:00:00Z'))).toBe(-1);
    expect(at(out)).toBe(28);
    expect(s.times).toHaveLength(32);
    // The spend is read off the line: flat at 0 until Nov 23, straight between a day's end and a crossing, up to now.
    expect(s.spent[at(T('2026-11-10T12:00:00Z'))]).toBe(0);
    expect(s.spent[at(T('2026-11-23T12:00:00Z'))]).toBeCloseTo(1.75);
    expect(s.spent[at(T('2026-11-24T12:00:00Z'))]).toBeCloseTo(3.5 + (0.5 * 12) / 18);
    expect(s.spent[at(NOW)]).toBe(4.1);
    expect(s.spent.slice(at(NOW) + 1).every((v) => v === null)).toBe(true);
    // The forecast starts where the spend is now, reaches the limit when it runs out, and stops there.
    expect(s.forecast.slice(0, at(NOW)).every((v) => v === null)).toBe(true);
    expect(s.forecast[at(NOW)]).toBe(4.1);
    expect(s.forecast[at(T('2026-11-26T12:00:00Z'))]).toBeCloseTo(4.1 + (0.9 * 24) / 78);
    expect(s.forecast[at(out)]).toBe(5);
    expect(s.forecast.slice(at(out) + 1).every((v) => v === null)).toBe(true);

    // No forecast: the series is all gaps. A day's window steps by the hour, a year's by more than a day.
    const none = burnSeries(points, null, start, end);
    expect(none.times).toHaveLength(32);
    expect(none.forecast.every((v) => v === null)).toBe(true);
    const day = burnSeries([{ t: start, v: 0 }, { t: start + DAY / 2, v: 1 }], null, start, start + DAY);
    expect(day.times).toHaveLength(25);
    expect(day.spent[6]).toBeCloseTo(0.5);
    expect(day.spent[13]).toBeNull();
    const year = burnSeries([{ t: start, v: 0 }, { t: start + 100 * DAY, v: 1 }], null, start, start + 365 * DAY);
    expect(year.times.length).toBeLessThanOrEqual(42);
    expect(year.times.at(-1)).toBe(start + 365 * DAY);
    // A window that has only begun: its start and now, then the steps to its end.
    const fresh = burnSeries([{ t: start, v: 0 }, { t: start, v: 0 }], null, start, end);
    expect(fresh.times[0]).toBe(start);
    expect(fresh.spent[0]).toBe(0);
    expect(fresh.spent[1]).toBeNull();
  });

  it('says where the budget alerts as a band under the limit', () => {
    expect(alertBand([0.8], 5)).toEqual({ from: 4, to: 5, label: 'Alerts from 80%' });
    expect(alertBand([0.9, 0.7], 500)).toEqual({ from: 350, to: 500, label: 'Alerts at 70% and 90%' });
    expect(alertBand([0.5, 0.75, 0.9], 10)?.label).toBe('Alerts at 50%, 75% and 90%');
    // A mark at the limit is the limit's own line.
    expect(alertBand([1], 5)).toBeUndefined();
    expect(alertBand([], 5)).toBeUndefined();
  });

  it('forecasts nothing for a spent bucket, or an observe budget with no forecast', () => {
    expect(forecastLine(month({ spent: 5, used: 1 }), NOW)).toBeNull();
    expect(forecastLine(month({ spec: { ...month().spec, mode: 'observe' } }), NOW)).toBeNull();
  });

  it('ends a total window a day after it runs out, else a week from now', () => {
    const total = month({ spec: { ...month().spec, window: 'total', starts_at: '2026-11-15T00:00:00Z' }, resets_at: undefined });
    expect(windowEnd(total, NOW)).toBe(NOW + 7 * DAY);
    const out = { ...total, forecast: { bucket: '', spent: 4.1, remaining: 0.9, rate_per_day: 0.3, since: '2026-11-18T12:00:00Z', runs_out_at: '2026-11-28T12:00:00Z', runs_out_in_window: true } };
    expect(windowEnd(out, NOW)).toBe(T('2026-11-29T12:00:00Z'));
    expect(windowEnd(month(), NOW)).toBe(T('2026-12-01T00:00:00Z'));
  });

  it('charts the bucket closest to running out of a split budget', () => {
    const rows = [
      { bucket: 'tenant=t1', spent: 3, limit: 3, used: 1, remaining: 0, state: 'exhausted' as const },
      { bucket: 'tenant=t2', spent: 2.4, limit: 3, used: 0.8, remaining: 0.6, state: 'alert' as const },
    ];
    const split = month({ spec: { ...month().spec, split_by: ['tenant'], limit: 3 }, spent: 5.4, limit: 3, used: 1, buckets: rows });
    expect(focusOn(split, null)).toMatchObject({ bucket: 'tenant=t1', why: 'most', status: { spent: 3 } });
    const fc = { ...split, forecast: { bucket: 'tenant=t2', spent: 2.4, remaining: 0.6, rate_per_day: 0.3, since: '2026-11-18T12:00:00Z', runs_out_at: '2026-11-27T12:00:00Z', runs_out_in_window: true } };
    expect(focusOn(fc, null)).toMatchObject({ bucket: 'tenant=t2', why: 'closest', status: { spent: 2.4, used: 0.8 } });
    // The buckets that already ran out, beside the one forecast to: on the first page by name, the rest counted.
    expect(focusOn(fc, null)).toMatchObject({ ranOut: ['tenant=t1'], moreRanOut: 0 });
    expect(focusOn({ ...fc, bucket_counts: { exhausted: 3, over: 1, alert: 1 } }, null)).toMatchObject({ ranOut: ['tenant=t1'], moreRanOut: 3 });
    expect(focusOn(split, null)).toMatchObject({ ranOut: [], moreRanOut: 0 }); // t1 is the bucket shown
    expect(focusOn(fc, 'tenant=t9')).toMatchObject({ bucket: 'tenant=t9', why: 'asked' });
    expect(focusOn(month(), null)).toMatchObject({ bucket: '', why: 'one' });
  });

  it('names a bucket to look up from the search text', () => {
    const spec = { limit: 3, split_by: ['tenant' as const] };
    expect(lookupBucket('t-zzz', spec)).toBe('tenant=t-zzz');
    expect(lookupBucket(' tenant=t-1 ', spec)).toBe('tenant=t-1');
    expect(lookupBucket('t-1', { limit: 3, split_by: ['tenant', 'vendor'] })).toBeNull();
  });

  it('reads a bucket written as the table writes it', () => {
    const spec = { limit: 3, split_by: ['tenant' as const] };
    expect(lookupBucket('tenant t-zzz', spec)).toBe('tenant=t-zzz');
    expect(lookupBucket('no tenant', spec)).toBe('tenant=');
    expect(lookupBucket('acme corp', spec)).toBe('tenant=acme corp'); // no dimension named: the text is the value
    const two = { limit: 3, split_by: ['tenant' as const, 'vendor' as const] };
    expect(lookupBucket('tenant t-1, vendor fake-a', two)).toBe('tenant=t-1,vendor=fake-a');
    expect(lookupBucket('tenant t-1, no vendor', two)).toBe('tenant=t-1,vendor=');
    expect(lookupBucket('tenant t-1', two)).toBeNull(); // a value for each dimension, or nothing to look up
    // The pairs in any order, in the table's words or the API's: the bucket names them in split_by order.
    expect(lookupBucket('vendor fake-a, tenant t-1', two)).toBe('tenant=t-1,vendor=fake-a');
    expect(lookupBucket('vendor=fake-a,tenant=t-1', two)).toBe('tenant=t-1,vendor=fake-a');
    expect(lookupBucket('no vendor, tenant t-1', two)).toBe('tenant=t-1,vendor=');
    expect(lookupBucket('tenant t-1, tenant t-2', two)).toBeNull(); // one dimension twice names no bucket
  });

  it('says each alert kind and where it went', () => {
    const a = (over: Partial<BudgetAlert>): BudgetAlert => ({
      id: 1, project: 'demo', budget: 'b', def_hash: 'h', bucket: '', window_start: '2026-11-01T00:00:00Z', kind: 'threshold',
      fraction: 0, spent: 1, limit: 2, fired_at: '2026-11-20T10:00:00Z', ...over,
    });
    expect(alertWords(a({ kind: 'threshold', fraction: 0.8 }))).toBe('Reached 80%');
    expect(alertWords(a({ kind: 'exhausted' }))).toBe('Spent');
    // Dollars are spent; calls and tokens are used up.
    expect(alertWords(a({ kind: 'exhausted', metric: 'usd' }))).toBe('Spent');
    expect(alertWords(a({ kind: 'exhausted', metric: 'calls' }))).toBe('Used up');
    expect(alertWords(a({ kind: 'exhausted', metric: 'tokens' }))).toBe('Used up');
    expect(alertWords(a({ kind: 'over' }))).toBe('Over: a call went ahead with no vendor left');
    expect(alertWords(a({ kind: 'blocked' }))).toBe('Blocked a call');
    expect(alertWords(a({ kind: 'switched', model: 'tiny-1' }))).toBe('Switched: calls run on tiny-1');
    expect(alertWords(a({ kind: 'forecast', runs_out_at: '2026-11-28T12:00:00Z' }))).toMatch(/^Forecast: runs out on Nov 2[89]$/);
    expect(alertWords(a({ kind: 'vendor_billing' }))).toBe('Vendor out of money');
    expect(delivery(a({ delivered_at: '2026-11-20T10:00:03Z' }), ['hook']).text).toBe(`Delivered ${dateTime('2026-11-20T10:00:03Z')}`);
    expect(delivery(a({ delivery_error: 'channel hook does not exist' }), []).text).toBe('channel hook does not exist');
    expect(delivery(a({}), [])).toEqual({ text: 'No one was notified: the budget names no channel.', tone: 'muted' });
    expect(delivery(a({}), ['hook']).text).toBe('Not delivered yet');
  });
});

describe('bucket names', () => {
  it('says a bucket in words, each dimension then its value, and an empty value as none', () => {
    expect(bucketParts('tenant=t1,vendor=fake-a')).toEqual([['tenant', 't1'], ['vendor', 'fake-a']]);
    expect(bucketText('tenant=t-new')).toBe('tenant t-new');
    expect(bucketText('tenant=t1,vendor=fake-a')).toBe('tenant t1, vendor fake-a');
    expect(bucketText('tenant=')).toBe('no tenant');
    expect(bucketText('')).toBe('');
  });
});

describe('bucketMatches', () => {
  it('matches each comma-separated part of a search, in any order, as the API or the table writes it', () => {
    expect(bucketMatches('tenant=t1,vendor=fake-a', 'vendor fake-a, tenant t1')).toBe(true);
    expect(bucketMatches('tenant=t1,vendor=fake-a', 'vendor=fake-a,tenant=t1')).toBe(true);
    expect(bucketMatches('tenant=t1,vendor=fake-a', 'T1')).toBe(true);
    expect(bucketMatches('tenant=t1,vendor=fake-a', 'vendor fake-b, tenant t1')).toBe(false);
    expect(bucketMatches('tenant=,vendor=fake-a', 'no tenant')).toBe(true);
  });
});
