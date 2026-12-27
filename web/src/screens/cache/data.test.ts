// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { BY_SAVED, crBytes, crCut, crDays, crHours, crHref, crRange, crRow, crRows, crTotals, crWindow, rangeLabel, rangeOf, rangeWords, reasonWords, sortOf, sortParam, widerOf, windowOf } from './data';
import type { CacheOperationStats, CacheStats } from './types';

function op(operation: string, o: Partial<CacheOperationStats> = {}): CacheOperationStats {
  return { operation, calls: 0, statuses: {}, hit_rate: 0, bypass_reasons: {}, saved_usd: 0, saved_ms: 0, entries: 0, bytes: 0, ...o };
}

function stats(...operations: CacheOperationStats[]): CacheStats {
  return { since: '2026-11-18T12:00:00Z', until: '2026-11-25T12:00:00Z', operations };
}

describe('crWindow', () => {
  const now = new Date('2026-11-25T12:34:56.789Z');

  it('ends now and starts the window before, in whole seconds', () => {
    expect(crWindow('24h', now)).toEqual({ since: '2026-11-24T12:34:56Z', until: '2026-11-25T12:34:56Z' });
    expect(crWindow('7d', now)).toEqual({ since: '2026-11-18T12:34:56Z', until: '2026-11-25T12:34:56Z' });
    expect(crWindow('30d', now)).toEqual({ since: '2026-10-26T12:34:56Z', until: '2026-11-25T12:34:56Z' });
  });

  it('reads the address, 7 days by default', () => {
    expect(windowOf('24h')).toBe('24h');
    expect(windowOf('30d')).toBe('30d');
    expect(windowOf(null)).toBe('7d');
    expect(windowOf('90d')).toBe('7d');
  });
});

describe('the range of the address', () => {
  const now = new Date('2026-11-25T12:34:56.789Z');
  const q = (text: string) => new URLSearchParams(text);

  it('reads ?range=, the ?window= of an older link, and 7 days for none or one it does not know', () => {
    expect(rangeOf(q('range=1h'))).toEqual({ value: '1h' });
    expect(rangeOf(q('range=all'))).toEqual({ value: 'all' });
    expect(rangeOf(q('window=24h'))).toEqual({ value: '24h' });
    expect(rangeOf(q('window=24h&range=30d'))).toEqual({ value: '30d' });   // the newer name wins
    expect(rangeOf(q(''))).toEqual({ value: '7d' });
    expect(rangeOf(q('range=90d'))).toEqual({ value: '7d' });
  });

  it('reads a custom range from since and until, and only when both are times in order', () => {
    const dates = { since: '2026-11-20T00:00:00Z', until: '2026-11-22T00:00:00Z' };
    expect(rangeOf(q(`since=${dates.since}&until=${dates.until}&range=24h`))).toEqual({ value: 'dates', ...dates });
    expect(rangeOf(q(`since=${dates.since}`))).toEqual({ value: '7d' });
    expect(rangeOf(q(`since=${dates.until}&until=${dates.since}`))).toEqual({ value: '7d' });
    expect(rangeOf(q('since=soon&until=later&range=24h'))).toEqual({ value: '24h' });
  });

  it('writes a date typed by hand as the RFC 3339 time the server takes', () => {
    // Date.parse reads a day alone, a time with an offset and one with milliseconds; the server reads RFC 3339.
    expect(rangeOf(q('since=2026-11-20&until=2026-11-22'))).toEqual({ value: 'dates', since: '2026-11-20T00:00:00Z', until: '2026-11-22T00:00:00Z' });
    expect(rangeOf(q(`since=${encodeURIComponent('2026-11-20T02:00:00+02:00')}&until=2026-11-22T06:30:00.250Z`)))
      .toEqual({ value: 'dates', since: '2026-11-20T00:00:00Z', until: '2026-11-22T06:30:00.250Z' });
  });

  it('asks for the time back from now, for the dates as they are, and for all time from 1970', () => {
    expect(crRange({ value: '1h' }, now)).toEqual({ since: '2026-11-25T11:34:56Z', until: '2026-11-25T12:34:56Z' });
    expect(crRange({ value: '7d' }, now)).toEqual(crWindow('7d', now));
    expect(crRange({ value: 'all' }, now)).toEqual({ since: '1970-01-01T00:00:00Z', until: '2026-11-25T12:34:56Z' });
    expect(crRange({ value: 'dates', since: '2026-11-20T00:00:00Z', until: '2026-11-22T00:00:00Z' }, now))
      .toEqual({ since: '2026-11-20T00:00:00Z', until: '2026-11-22T00:00:00Z' });
  });

  it('names a range for the chip and inside a sentence, and the wider one to look in', () => {
    const dates = { value: 'dates' as const, since: '2026-11-20T00:00:00Z', until: '2026-11-22T06:30:00Z' };
    expect([rangeLabel({ value: '24h' }), rangeWords({ value: '24h' }), widerOf({ value: '24h' })]).toEqual(['Last 24 hours', 'the last 24 hours', '30d']);
    expect([rangeLabel({ value: '1h' }), rangeWords({ value: '1h' }), widerOf({ value: '7d' })]).toEqual(['Last hour', 'the last hour', '30d']);
    expect([rangeLabel({ value: '30d' }), widerOf({ value: '30d' })]).toEqual(['Last 30 days', 'all']);
    expect([rangeLabel(dates), rangeWords(dates), widerOf(dates)]).toEqual(['Nov 20, 00:00 - Nov 22, 06:30 UTC', 'this range', 'all']);
    expect([rangeLabel({ value: 'all' }), rangeWords({ value: 'all' }), widerOf({ value: 'all' })]).toEqual(['All time', 'this range', undefined]);
  });
});

describe('the sort of the address', () => {
  const KEYS = ['operation', 'calls', 'saved'];

  it('reads ?sort=, and the most saved first for none or a column it does not have', () => {
    expect(sortOf('calls', KEYS)).toEqual({ key: 'calls', dir: 'asc' });
    expect(sortOf('-calls', KEYS)).toEqual({ key: 'calls', dir: 'desc' });
    expect(sortOf(null, KEYS)).toEqual(BY_SAVED);
    expect(sortOf('-price', KEYS)).toEqual(BY_SAVED);
  });

  it('writes a sort, and nothing for the most saved first', () => {
    expect(sortParam({ key: 'calls', dir: 'desc' })).toBe('-calls');
    expect(sortParam({ key: 'operation', dir: 'asc' })).toBe('operation');
    expect(sortParam({ key: 'saved', dir: 'asc' })).toBe('saved');
    expect(sortParam(BY_SAVED)).toBeUndefined();
  });
});

describe('crHref', () => {
  const q = (text: string) => new URLSearchParams(text);

  it('is the plain address for 7 days and the most saved first', () => {
    expect(crHref(q(''), { range: { value: '7d' }, sort: BY_SAVED })).toBe('#/cache');
    expect(crHref(q(''), { range: { value: '7d' }, sort: BY_SAVED, operation: 'support.reply' })).toBe('#/cache/support.reply');
  });

  it('holds the range, the sort and the filter, and writes an older ?window= as ?range=', () => {
    expect(crHref(q('window=24h&reason=tools'), { range: { value: '24h' }, sort: { key: 'calls', dir: 'desc' }, operation: 'support.reply' }))
      .toBe('#/cache/support.reply?reason=tools&range=24h&sort=-calls');
    expect(crHref(q('window=24h'), { range: { value: '7d' }, sort: BY_SAVED })).toBe('#/cache');
  });

  it('holds a custom range as since and until, in place of a named one', () => {
    const range = { value: 'dates' as const, since: '2026-11-20T00:00:00Z', until: '2026-11-22T00:00:00Z' };
    expect(crHref(q('range=24h&q=reply'), { range, sort: BY_SAVED }))
      .toBe('#/cache?q=reply&since=2026-11-20T00%3A00%3A00Z&until=2026-11-22T00%3A00%3A00Z');
    expect(crHref(q('since=2026-11-20T00:00:00Z&until=2026-11-22T00:00:00Z'), { range: { value: 'all' }, sort: BY_SAVED })).toBe('#/cache?range=all');
  });
});

describe('crDays', () => {
  it('keeps the newest 30 days of all time without walking every day since 1970', () => {
    const w = crRange({ value: 'all' }, new Date('2026-11-25T12:00:00Z'));
    const days = crDays(w.since, w.until);
    expect(days).toHaveLength(30);
    expect(days[0]).toEqual({ since: '2026-10-27T00:00:00Z', until: '2026-10-28T00:00:00Z', label: 'Oct 27' });
    expect(days[29]).toEqual({ since: '2026-11-25T00:00:00Z', until: '2026-11-25T12:00:00Z', label: 'Nov 25' });
  });

  it('says when the days are the newest 30 of a longer window, and not all of it', () => {
    const days = (since: string, until: string) => crCut(since, crDays(since, until));
    const all = crRange({ value: 'all' }, new Date('2026-11-25T12:00:00Z'));
    expect(days(all.since, all.until)).toBe(true);
    // Thirty days that end at noon touch 31 UTC days: the first half day has no bar.
    const month = crRange({ value: '30d' }, new Date('2026-11-25T12:00:00Z'));
    expect(days(month.since, month.until)).toBe(true);
    expect(days('2026-10-27T00:00:00Z', '2026-11-25T12:00:00Z')).toBe(false);
    expect(days('2026-11-18T12:00:00Z', '2026-11-25T12:00:00Z')).toBe(false);
    expect(days('2026-11-25T12:00:00Z', '2026-11-25T12:00:00Z')).toBe(false); // no day at all
  });

  it('gives one day for a window inside one UTC day', () => {
    expect(crDays('2026-11-25T02:00:00Z', '2026-11-25T14:00:00Z')).toEqual([
      { since: '2026-11-25T02:00:00Z', until: '2026-11-25T14:00:00Z', label: 'Nov 25' },
    ]);
    // 24 hours that end at midnight touch one day: the next one has no time in the window.
    expect(crDays('2026-11-24T00:00:00Z', '2026-11-25T00:00:00Z')).toEqual([
      { since: '2026-11-24T00:00:00Z', until: '2026-11-25T00:00:00Z', label: 'Nov 24' },
    ]);
  });

  it('splits 24 hours across midnight into two days', () => {
    const w = crWindow('24h', new Date('2026-11-25T12:00:00Z'));
    expect(crDays(w.since, w.until)).toEqual([
      { since: '2026-11-24T12:00:00Z', until: '2026-11-25T00:00:00Z', label: 'Nov 24' },
      { since: '2026-11-25T00:00:00Z', until: '2026-11-25T12:00:00Z', label: 'Nov 25' },
    ]);
  });

  it('keeps the newest 30 days of 30 days that touch 31', () => {
    const w = crWindow('30d', new Date('2026-11-25T12:00:00Z'));
    const days = crDays(w.since, w.until);
    expect(days).toHaveLength(30);
    expect(days[0]).toEqual({ since: '2026-10-27T00:00:00Z', until: '2026-10-28T00:00:00Z', label: 'Oct 27' });
    expect(days[29]).toEqual({ since: '2026-11-25T00:00:00Z', until: '2026-11-25T12:00:00Z', label: 'Nov 25' });
  });

  it('gives 30 days for 30 days from midnight', () => {
    const days = crDays('2026-10-26T00:00:00Z', '2026-11-25T00:00:00Z');
    expect(days).toHaveLength(30);
    expect(days[0].since).toBe('2026-10-26T00:00:00Z');
    expect(days[29].until).toBe('2026-11-25T00:00:00Z');
  });

  it('gives no day for an empty window', () => {
    expect(crDays('2026-11-25T12:00:00Z', '2026-11-25T12:00:00Z')).toEqual([]);
  });
});

describe('crRows', () => {
  it('sorts by saved USD, largest first, a tie by name', () => {
    const rows = crRows(stats(
      op('b.tie', { calls: 1, saved_usd: 2 }),
      op('c.most', { calls: 1, saved_usd: 9 }),
      op('a.tie', { calls: 1, saved_usd: 2 }),
    ));
    expect(rows.map((r) => r.operation)).toEqual(['c.most', 'a.tie', 'b.tie']);
  });

  it('counts partial on its own, missing statuses as 0 and the rest as others', () => {
    const [r] = crRows(stats(op('support.reply', { calls: 8, statuses: { hit: 4, off: 3, partial: 1 } })));
    expect(r).toMatchObject({ calls: 8, hits: 4, misses: 0, bypasses: 0, refreshes: 0, partials: 1, others: 3, hitRate: 1 });
  });

  it('names the top bypass reason, a tie by name', () => {
    const [r] = crRows(stats(op('support.reply', {
      calls: 20, statuses: { bypass: 12, miss: 8 }, bypass_reasons: { sampling: 2, tools: 5, sensitive: 5 },
    })));
    expect(r.topReason).toBe('sensitive');
    expect(r.reasons).toEqual([['sensitive', 5], ['tools', 5], ['sampling', 2]]);
    expect(r.hitRate).toBe(0);
  });

  it('has no hit rate and no top reason when nothing counts', () => {
    const [r] = crRows(stats(op('agents.plan', { calls: 3, statuses: { off: 2, partial: 1 } })));
    expect(r.hitRate).toBeNull();
    expect(r.topReason).toBeUndefined();
  });

  it('leaves out an operation with no calls and no entries, and keeps one with entries only', () => {
    const rows = crRows(stats(op('gone.op'), op('kept.op', { entries: 4, bytes: 900 })));
    expect(rows.map((r) => r.operation)).toEqual(['kept.op']);
  });

  it('leaves out an operation whose every call was off, and keeps one with a single call that was not', () => {
    const rows = crRows(stats(
      op('all.off', { calls: 10, statuses: { off: 10 } }),
      op('one.bypass', { calls: 11, statuses: { off: 10, bypass: 1 }, bypass_reasons: { tools: 1 } }),
      op('off.stored', { calls: 10, statuses: { off: 10 }, entries: 2, bytes: 300 }),
    ));
    expect(rows.map((r) => r.operation)).toEqual(['off.stored', 'one.bypass']);
  });
});

describe('crRow', () => {
  it("gives an operation's row whether or not it used the cache, and none with no calls and no entries", () => {
    const s = stats(op('all.off', { calls: 10, statuses: { off: 10 } }), op('gone.op'));
    expect(crRow(s, 'all.off')).toMatchObject({ operation: 'all.off', calls: 10, others: 10, hitRate: null });
    expect(crRow(s, 'gone.op')).toBeUndefined();
    expect(crRow(s, 'never.seen')).toBeUndefined();
  });
});

describe('crTotals', () => {
  it('sums every operation, the hit rate over hits, misses and refreshes', () => {
    const t = crTotals(stats(
      op('a', { calls: 10, statuses: { hit: 6, miss: 2, bypass: 2 }, saved_usd: 1.5, saved_ms: 5_400_000, entries: 3, bytes: 1024 }),
      op('b', { calls: 4, statuses: { hit: 1, refresh: 1 }, saved_usd: 0.5, saved_ms: 1_800_000, entries: 2, bytes: 2048 }),
    ));
    expect(t).toEqual({ hitRate: 7 / 10, savedUSD: 2, savedHours: 2, entries: 5, bytes: 3072 });
  });

  it('has no hit rate when there are no hits, misses or refreshes', () => {
    expect(crTotals(stats(op('a', { calls: 4, statuses: { bypass: 4 } }))).hitRate).toBeNull();
    expect(crTotals(stats()).hitRate).toBeNull();
  });
});

describe('crBytes', () => {
  it('writes bytes in the largest unit under 1024', () => {
    expect(crBytes(0)).toBe('0 B');
    expect(crBytes(512)).toBe('512 B');
    expect(crBytes(1536)).toBe('1.5 KB');
    expect(crBytes(1024)).toBe('1 KB');
    expect(crBytes(3.2 * 1024 ** 2)).toBe('3.2 MB');
    expect(crBytes(250 * 1024 ** 2)).toBe('250 MB');
    expect(crBytes(1.1 * 1024 ** 3)).toBe('1.1 GB');
    expect(crBytes(1023.99 * 1024)).toBe('1 MB');
  });
});

describe('crHours', () => {
  it('writes hours with one decimal under 10, whole from 10 up', () => {
    expect(crHours(0)).toBe('0 h');
    expect(crHours(0.01)).toBe('< 0.1 h');
    expect(crHours(2.04)).toBe('2.0 h');
    expect(crHours(1204.4)).toBe('1,204 h');
  });
});

describe('bypass reasons', () => {
  it('says each reason in words, and one this build does not know as written', () => {
    expect(reasonWords('no_tenant')).toBe('the call named no tenant');
    expect(reasonWords('tools')).toBe('the request has tools');
    expect(reasonWords('sampling')).toBe('the request samples above temperature 0');
    expect(reasonWords('brand_new')).toBe('brand_new');
    expect(reasonWords('constructor')).toBe('constructor'); // not a key of every object
  });
});
