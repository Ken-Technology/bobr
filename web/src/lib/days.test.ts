// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { dayKeyIn, sameMoment, zoneMidnight } from './days';

describe('days: the day a form picks, in the object\'s time zone', () => {
  it('is 00:00 of the picked day in the time zone, written as UTC', () => {
    expect(zoneMidnight('2026-11-01', 'UTC')).toBe('2026-11-01T00:00:00Z');
    expect(zoneMidnight('2026-11-01', undefined)).toBe('2026-11-01T00:00:00Z');
    expect(zoneMidnight('2026-11-01', 'Europe/Berlin')).toBe('2026-10-31T23:00:00Z');
    expect(zoneMidnight('2026-11-01', 'Asia/Kolkata')).toBe('2026-10-31T18:30:00Z');
    // Summer time ends at 02:00 on Nov 1 in Los Angeles, so that day starts at UTC-7 and the next at UTC-8.
    expect(zoneMidnight('2026-11-01', 'America/Los_Angeles')).toBe('2026-11-01T07:00:00Z');
    expect(zoneMidnight('2026-11-02', 'America/Los_Angeles')).toBe('2026-11-02T08:00:00Z');
    // Summer time starts at 02:00 on Mar 29 in Berlin: that day's 00:00 is still UTC+1.
    expect(zoneMidnight('2026-03-29', 'Europe/Berlin')).toBe('2026-03-28T23:00:00Z');
    expect(zoneMidnight('2026-11-01', 'Not/AZone')).toBe('2026-11-01T00:00:00Z');
  });

  it('is the first moment of a day that has no 00:00, never the day before', () => {
    // Summer time starts at 00:00 here, so the clock goes from 23:59:59 to 01:00 and the day starts at 01:00.
    expect(zoneMidnight('2026-09-06', 'America/Santiago')).toBe('2026-09-06T04:00:00Z');
    expect(dayKeyIn(zoneMidnight('2026-09-06', 'America/Santiago'), 'America/Santiago')).toBe('2026-09-06');
    expect(zoneMidnight('2026-03-08', 'America/Havana')).toBe('2026-03-08T05:00:00Z');
    expect(dayKeyIn(zoneMidnight('2026-03-08', 'America/Havana'), 'America/Havana')).toBe('2026-03-08');
    // East of UTC the same gap already lands on 01:00 of the day.
    expect(dayKeyIn(zoneMidnight('2026-04-24', 'Africa/Cairo'), 'Africa/Cairo')).toBe('2026-04-24');
  });

  it('reads back as the day that moment falls on in the time zone', () => {
    expect(dayKeyIn('2026-10-31T23:00:00Z', 'Europe/Berlin')).toBe('2026-11-01');
    expect(dayKeyIn('2026-10-31T23:00:00Z', 'UTC')).toBe('2026-10-31');
    expect(dayKeyIn('2026-10-31T23:00:00Z', undefined)).toBe('2026-10-31');
    expect(dayKeyIn('2026-11-01T07:00:00Z', 'America/Los_Angeles')).toBe('2026-11-01');
    expect(dayKeyIn('2026-11-01T00:00:00.000Z', 'Not/AZone')).toBe('2026-11-01');
    expect(dayKeyIn('not a date', 'UTC')).toBeUndefined();
    const zones = ['UTC', 'Europe/Berlin', 'Asia/Kolkata', 'America/Los_Angeles', 'Pacific/Auckland', 'America/Santiago', 'America/Havana', 'Pacific/Kiritimati'];
    for (const tz of zones) {
      for (const day of ['2026-01-01', '2026-03-08', '2026-03-29', '2026-09-06', '2026-11-01', '2026-12-31']) {
        expect(dayKeyIn(zoneMidnight(day, tz), tz), `${day} ${tz}`).toBe(day);
      }
    }
  });

  it('tells one moment written two ways', () => {
    expect(sameMoment('2026-11-01T00:00:00Z', '2026-11-01T00:00:00.000Z')).toBe(true);
    expect(sameMoment('2026-11-01T00:00:00Z', '2026-11-01T01:00:00Z')).toBe(false);
    expect(sameMoment(undefined, undefined)).toBe(true);
    expect(sameMoment('2026-11-01T00:00:00Z', undefined)).toBe(false);
  });
});
