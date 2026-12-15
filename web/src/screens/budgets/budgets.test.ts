// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import {
  afterLimitText, amount, badge, type BudgetStatus, dateTimeYear, fillTone, scopeWords, sortBudgets, ticks, usedText, windowTitle, windowWords,
} from './budgets';
import { budgetList } from './fixtures';

// The tests run in Node; the app's types leave Node's out, so name the one global they read.
declare const process: { env: Record<string, string | undefined> };

describe('budgets: words', () => {
  it('says the scope in plain words', () => {
    expect(scopeWords({ limit: 1 })).toBe('everything');
    expect(scopeWords({ limit: 1, match: { operation: ['support.reply', 'support.metered'] } })).toBe('operation support.reply or support.metered');
    expect(scopeWords({
      limit: 1,
      match: { tenant: ['t-1'], vendor: ['fake-a'], payer: ['tenant'] },
      exclude: { model: ['large-1'], vendor: ['fake-b'] },
      split_by: ['tenant', 'vendor'],
    })).toBe('vendor fake-a, tenant t-1, payer tenant, not vendor fake-b, not model large-1, each tenant and vendor');
    expect(scopeWords({ limit: 1, split_by: ['tenant'] })).toBe('each tenant');
    expect(scopeWords({ limit: 1, match: { caller: ['ci-bot'] }, exclude: { caller: ['nightly-job'] } }))
      .toBe('caller ci-bot, not caller nightly-job');
  });

  it('says the window, with a time zone other than UTC', () => {
    expect(windowWords({ limit: 1 })).toBe('month');
    expect(windowWords({ limit: 1, window: 'week', timezone: 'UTC' })).toBe('week');
    expect(windowWords({ limit: 1, window: 'month', timezone: 'Europe/Berlin' })).toBe('month, Europe/Berlin');
    expect(windowWords({ limit: 1, window: 'total', starts_at: '2026-11-01T12:00:00Z' })).toBe('total since Nov 1');
  });

  it("dates a window in the budget's time zone, not the viewer's", () => {
    const tz = process.env.TZ;
    process.env.TZ = 'America/Los_Angeles'; // west of UTC, where UTC midnight is the evening before
    try {
      // A window starts at 00:00 in the budget's zone: UTC by default, Tokyo's is 15:00 UTC the day before.
      expect(windowWords({ limit: 1, window: 'total', starts_at: '2026-11-01T00:00:00Z' })).toBe('total since Nov 1');
      expect(windowWords({ limit: 1, window: 'total', timezone: 'Asia/Tokyo', starts_at: '2026-10-31T15:00:00Z' }))
        .toBe('total since Nov 1, Asia/Tokyo');
      const total = { limit: 1, window: 'total' as const, starts_at: '2026-11-01T00:00:00Z' };
      expect(windowTitle(total, { start: '2026-11-01T00:00:00Z', buckets: [] }, 0)).toBe('Since Nov 1');
      const tokyo = { limit: 1, window: 'week' as const, timezone: 'Asia/Tokyo' };
      expect(windowTitle(tokyo, { start: '2026-11-15T15:00:00Z', end: '2026-11-22T15:00:00Z', buckets: [] }, 2)).toBe('Nov 16 - Nov 23');
    } finally {
      if (tz === undefined) delete process.env.TZ;
      else process.env.TZ = tz;
    }
  });

  it('writes an amount in its metric', () => {
    expect(amount('usd', 4.1)).toBe('$4.10');
    expect(amount(undefined, 300)).toBe('$300.00');
    expect(amount('tokens', 2_000_000)).toBe('2M');
    expect(amount('calls', 1204)).toBe('1,204');
  });

  it('badges, ticks and colors a budget', () => {
    expect(badge({ limit: 1 })).toBe('soft');
    expect(badge({ limit: 1, hard: true })).toBe('hard');
    expect(badge({ limit: 1, hard: true, mode: 'observe' })).toBe('observe');
    expect(ticks({ limit: 1 })).toEqual([0.8]);
    expect(ticks({ limit: 1, alert_at: [] })).toEqual([0.8]);
    expect(ticks({ limit: 1, alert_at: [0.5, 0.9] })).toEqual([0.5, 0.9]);
    expect(fillTone(0.49, [0.5, 0.9])).toBe('');
    expect(fillTone(0.5, [0.5, 0.9])).toBe('warn');
    expect(fillTone(1, [0.5])).toBe('fail');
    expect(fillTone(1.3, [0.5])).toBe('fail');
  });

  it('says what a budget spent, per bucket when it splits', () => {
    const byName = (n: string) => budgetList().find((b) => b.name === n)!;
    expect(usedText(byName('fake-a-monthly'))).toBe('$4.10 of $5.00');
    expect(usedText(byName('tenant-cap'))).toBe('$9.60 in 5 buckets, $3.00 each');
    expect(usedText(byName('metered-op'))).toBe('9 of 7 calls');
    expect(usedText(byName('watch'))).toBe('2M of 2M tokens');
  });

  it('gives each demo budget the state its bar shows', () => {
    const tone = { ok: '', alert: 'warn', exhausted: 'fail', over: 'fail' } as const;
    for (const b of budgetList()) {
      if (b.state !== 'counting') expect([b.name, fillTone(b.used, ticks(b.spec))]).toEqual([b.name, tone[b.state]]);
    }
    expect(budgetList().map((b) => b.state).sort()).toEqual(['alert', 'counting', 'exhausted', 'exhausted', 'ok', 'over']);
  });

  it('sorts by state, worst first, then by the used share', () => {
    const b = (name: string, state: BudgetStatus['state'], used: number) => ({ ...budgetList()[0], name, state, used });
    expect(sortBudgets([b('a', 'ok', 0.7), b('b', 'alert', 0.81), b('c', 'over', 1.1), b('d', 'alert', 0.95), b('e', 'counting', 0)]).map((x) => x.name))
      .toEqual(['c', 'd', 'b', 'e', 'a']);
  });

  it('writes the year of a date only when it is not this one', () => {
    const now = new Date(2026, 10, 28, 9, 0);
    expect(dateTimeYear(new Date(2026, 10, 23, 14, 3).toISOString(), now)).toBe('Nov 23, 14:03');
    expect(dateTimeYear(new Date(2020, 0, 1, 0, 0).toISOString(), now)).toBe('Jan 1, 2020, 00:00');
    expect(dateTimeYear(new Date(2099, 0, 1, 0, 0).toISOString(), now)).toBe('Jan 1, 2099, 00:00');
  });

  it('says what the calls after the limit would have done', () => {
    expect(afterLimitText({ limit: 1, switch_to: 'small-1' }, 3)).toBe('3 calls would have run on small-1');
    expect(afterLimitText({ limit: 1, hard: true }, 3)).toBe('3 calls would have been blocked');
    expect(afterLimitText({ limit: 1 }, 1)).toBe('1 call would have moved to another vendor or gone over');
    expect(afterLimitText({ limit: 1, mode: 'observe' }, 1200)).toBe('1,200 calls would have gone over');
  });
});
