// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { crBytes, crDays, crHours, crRow, crRows, crTotals, crWindow, reasonWords, windowOf } from './data';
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

describe('crDays', () => {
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
