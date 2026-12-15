// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { addDays, custom, dayLong, days, fromQuery, label, parseDay, previous, type Range, resolve, shift, span, toQuery } from './range';

// A fixed today, late in the UTC day so a local-time slip would show.
const today = new Date('2026-12-10T23:30:00Z');
const r = (since: string, until: string): Omit<Range, 'preset'> => ({ since, until });

describe('resolve', () => {
  it('gives each preset on a fixed today, until included', () => {
    expect(resolve('7d', today)).toEqual({ preset: '7d', since: '2026-12-04', until: '2026-12-10' });
    expect(resolve('30d', today)).toEqual({ preset: '30d', since: '2026-11-11', until: '2026-12-10' });
    expect(resolve('month', today)).toEqual({ preset: 'month', since: '2026-12-01', until: '2026-12-10' });
    expect(resolve('last-month', today)).toEqual({ preset: 'last-month', since: '2026-11-01', until: '2026-11-30' });
    expect(resolve('quarter', today)).toEqual({ preset: 'quarter', since: '2026-10-01', until: '2026-12-10' });
  });

  it('crosses month and year ends', () => {
    const jan2 = new Date('2027-01-02T08:00:00Z');
    expect(resolve('7d', jan2)).toMatchObject({ since: '2026-12-27', until: '2027-01-02' });
    expect(resolve('last-month', jan2)).toMatchObject({ since: '2026-12-01', until: '2026-12-31' });
    expect(resolve('quarter', jan2)).toMatchObject({ since: '2027-01-01', until: '2027-01-02' });
    expect(resolve('month', new Date('2026-03-31T12:00:00Z'))).toMatchObject({ since: '2026-03-01', until: '2026-03-31' });
    expect(resolve('quarter', new Date('2026-06-30T12:00:00Z'))).toMatchObject({ since: '2026-04-01' });
  });

  it('knows a leap February', () => {
    expect(resolve('last-month', new Date('2028-03-15T00:00:00Z'))).toMatchObject({ since: '2028-02-01', until: '2028-02-29' });
    expect(resolve('last-month', new Date('2027-03-15T00:00:00Z'))).toMatchObject({ until: '2027-02-28' });
    expect(resolve('7d', new Date('2028-03-02T00:00:00Z'))).toMatchObject({ since: '2028-02-25' });
  });
});

describe('custom and days', () => {
  it('swaps the two days when since is later', () => {
    expect(custom('2026-11-15', '2026-11-01')).toEqual({ preset: 'custom', since: '2026-11-01', until: '2026-11-15' });
    expect(custom('2026-11-01', '2026-11-15')).toEqual({ preset: 'custom', since: '2026-11-01', until: '2026-11-15' });
  });

  it('counts both ends', () => {
    expect(days(custom('2026-11-01', '2026-11-15'))).toBe(15);
    expect(days(custom('2026-11-03', '2026-11-03'))).toBe(1);
    expect(days(resolve('30d', today))).toBe(30);
    expect(days(custom('2028-02-01', '2028-03-01'))).toBe(30);
    expect(days(custom('2026-03-01', '2026-03-31'))).toBe(31); // across the change to summer time in Europe
  });
});

describe('previous', () => {
  it('is the same number of days right before', () => {
    expect(previous(custom('2026-11-01', '2026-11-15'))).toEqual(r('2026-10-17', '2026-10-31'));
    expect(previous(resolve('7d', today))).toEqual(r('2026-11-27', '2026-12-03'));
    expect(previous(resolve('30d', today))).toEqual(r('2026-10-12', '2026-11-10'));
    expect(previous(resolve('quarter', today))).toEqual(r('2026-07-22', '2026-09-30'));
    expect(previous(custom('2026-11-03', '2026-11-03'))).toEqual(r('2026-11-02', '2026-11-02'));
  });

  it('compares this month with the same days of the month before', () => {
    expect(previous(resolve('month', today))).toEqual(r('2026-11-01', '2026-11-10'));
    // The month before may be shorter: Mar 1 - 31 is compared with all of February.
    expect(previous(resolve('month', new Date('2026-03-31T12:00:00Z')))).toEqual(r('2026-02-01', '2026-02-28'));
    expect(previous(resolve('month', new Date('2028-03-30T12:00:00Z')))).toEqual(r('2028-02-01', '2028-02-29'));
    expect(previous(resolve('month', new Date('2027-01-05T12:00:00Z')))).toEqual(r('2026-12-01', '2026-12-05'));
  });

  it('compares a whole month with the whole month before', () => {
    expect(previous(resolve('last-month', today))).toEqual(r('2026-10-01', '2026-10-31'));
    expect(previous(custom('2026-10-01', '2026-10-31'))).toEqual(r('2026-09-01', '2026-09-30'));
    expect(previous(custom('2026-01-01', '2026-01-31'))).toEqual(r('2025-12-01', '2025-12-31'));
  });
});

describe('the address', () => {
  it('holds a preset alone, and a custom range as its two days', () => {
    expect(toQuery(resolve('30d', today))).toEqual({ range: '30d' });
    expect(toQuery(resolve('last-month', today))).toEqual({ range: 'last-month' });
    expect(toQuery(custom('2026-11-01', '2026-11-15'))).toEqual({ since: '2026-11-01', until: '2026-11-15' });
  });

  it('reads back what it wrote', () => {
    for (const range of [resolve('7d', today), resolve('quarter', today), resolve('month', today), custom('2025-12-20', '2026-01-05')]) {
      expect(fromQuery(new URLSearchParams(toQuery(range)), today)).toEqual(range);
    }
  });

  it('rolls a preset with today, and keeps a custom range fixed', () => {
    const later = new Date('2026-12-20T10:00:00Z');
    expect(fromQuery(new URLSearchParams({ range: '7d' }), later)).toEqual(resolve('7d', later));
    expect(fromQuery(new URLSearchParams({ since: '2026-11-01', until: '2026-11-15' }), later)).toEqual(custom('2026-11-01', '2026-11-15'));
  });

  it('falls back on a missing or bad address', () => {
    expect(fromQuery(new URLSearchParams(), today)).toEqual(resolve('30d', today));
    expect(fromQuery(new URLSearchParams(), today, 'month')).toEqual(resolve('month', today));
    expect(fromQuery(new URLSearchParams(), today, 'custom')).toEqual(resolve('30d', today));
    for (const q of ['range=year', 'range=custom', 'since=2026-11-01', 'since=2026-02-30&until=2026-03-02', 'since=nope&until=2026-11-02',
      'since=2026-1-01&until=2026-11-02']) {
      expect(fromQuery(new URLSearchParams(q), today, 'month')).toEqual(resolve('month', today));
    }
    expect(fromQuery(new URLSearchParams('since=2026-11-15&until=2026-11-01'), today)).toEqual(custom('2026-11-01', '2026-11-15'));
  });
});

describe('words', () => {
  it('names a preset, or writes the days as short as they read', () => {
    expect(label(resolve('30d', today))).toBe('Last 30 days');
    expect(label(resolve('7d', today))).toBe('Last 7 days');
    expect(label(resolve('month', today))).toBe('This month');
    expect(label(resolve('last-month', today))).toBe('Last month');
    expect(label(resolve('quarter', today))).toBe('This quarter');
    expect(label(custom('2026-11-01', '2026-11-15'))).toBe('Nov 1\u201315');
    expect(label(custom('2026-10-17', '2026-11-15'))).toBe('Oct 17 \u2013 Nov 15');
    expect(label(custom('2025-12-20', '2026-01-05'))).toBe('Dec 20, 2025 \u2013 Jan 5, 2026');
    expect(label(custom('2026-11-03', '2026-11-03'))).toBe('Nov 3');
    expect(label(custom('2026-10-01', '2026-10-31'))).toBe('October 2026');
    expect(span('2026-10-17', '2026-10-31')).toBe('Oct 17\u201331');
    expect(dayLong('2026-11-03')).toBe('Nov 3, 2026');
  });

  it('reads a day typed either way', () => {
    expect(parseDay('2026-11-03')).toBe('2026-11-03');
    expect(parseDay(' Nov 3, 2026 ')).toBe('2026-11-03');
    expect(parseDay('november 3 2026')).toBe('2026-11-03');
    expect(parseDay('Feb 29, 2028')).toBe('2028-02-29');
    for (const bad of ['Feb 29, 2027', '2026-13-01', 'Nov 31, 2026', 'tomorrow', '', 'Nov 2026']) expect(parseDay(bad)).toBeNull();
  });

  it('adds days across a month', () => {
    expect(addDays('2026-11-30', 1)).toBe('2026-12-01');
    expect(addDays('2026-03-01', -1)).toBe('2026-02-28');
  });
});

describe('shift', () => {
  it('moves a range of days by its own length, and never past today', () => {
    expect(shift(resolve('7d', today), -1, today)).toEqual(custom('2026-11-27', '2026-12-03'));
    expect(shift(custom('2026-11-27', '2026-12-03'), 1, today)).toEqual(resolve('7d', today));
    expect(shift(custom('2026-11-01', '2026-11-15'), -1, today)).toEqual(custom('2026-10-17', '2026-10-31'));
    // Ten days after Nov 25 - Dec 4 would end after today: the range keeps its length and ends today.
    expect(shift(custom('2026-11-25', '2026-12-04'), 1, today)).toEqual(custom('2026-12-01', '2026-12-10'));
    expect(shift(resolve('quarter', today), -1, today)).toEqual(custom('2026-07-22', '2026-09-30'));
  });

  it('moves a month by a calendar month', () => {
    expect(shift(resolve('month', today), -1, today)).toEqual(resolve('last-month', today));
    expect(shift(resolve('last-month', today), -1, today)).toEqual(custom('2026-10-01', '2026-10-31'));
    expect(shift(custom('2026-10-01', '2026-10-31'), 1, today)).toEqual(resolve('last-month', today));
    expect(shift(resolve('last-month', today), 1, today)).toEqual(resolve('month', today));
    // On Dec 7, Dec 1 - 7 is also the last 7 days; stepping by month keeps it this month.
    const dec7 = new Date('2026-12-07T09:00:00Z');
    expect(shift(resolve('last-month', dec7), 1, dec7)).toEqual(resolve('month', dec7));
    expect(shift(resolve('month', today), 1, today)).toEqual(resolve('month', today));
  });
});
