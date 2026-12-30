// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import {
  afterLimitText, amount, badge, barTone, blockedCallers, blocks, budgetProblem, type BudgetSpec, type BudgetStatus, dateTimeYear, dayKeyIn, exemptState, fillTone, inWords, recounts,
  recountWhy, sameMoment, scopeParts, scopeWords, setWhenSpent, SHOWN, shownState, shownTone, soFar, sortBudgets, STATE_WORDS, stateFilter, switchAllowed, ticks, usedText, usedWord, windowLine,
  windowLines, windowTitle, windowWords, zoneMidnight,
} from './budgets';
import * as days from '../../lib/days';
import { budgetList } from './fixtures';

// The tests run in Node; the app's types leave Node's out, so name the one global they read.
declare const process: { env: Record<string, string | undefined> };

describe('scopeParts and windowLine', () => {
  it('splits a scope into kinds and names, in scopeWords order', () => {
    expect(scopeParts({ limit: 1 })).toEqual([{ kind: 'everything', names: [] }]);
    expect(scopeParts({ limit: 1, match: { model: ['large-1', 'small-2'] }, exclude: { vendor: ['fake-c'] }, split_by: ['tenant'] })).toEqual([
      { kind: 'model', names: ['large-1', 'small-2'], field: 'model' },
      { kind: 'not vendor', names: ['fake-c'], field: 'vendor' },
      { kind: 'each tenant', names: [] },
    ]);
  });
  it('says the window as a line of its own', () => {
    expect(windowLine({ limit: 1 })).toBe('Each month');
    expect(windowLine({ limit: 1, window: 'day', timezone: 'Europe/Berlin' })).toBe('Each day, Europe/Berlin');
    expect(windowLine({ limit: 1, window: 'total' })).toBe('Total');
    expect(windowLine({ limit: 1, window: 'total', starts_at: '2026-11-01T00:00:00Z', timezone: 'UTC' })).toBe('Total since Nov 1');
  });
});

describe('windowLines', () => {
  const of = (spec: Partial<BudgetSpec>, resets_at?: string) => windowLines({ spec: { limit: 1, ...spec }, resets_at });
  it('says how often a budget starts again, and under it when it does next, on the budget\'s own clock', () => {
    expect(of({}, '2027-01-01T00:00:00Z')).toEqual({ words: 'Each month', zone: '', when: 'Resets Jan 1', title: 'Each month. Resets Jan 1.' });
    // 23:00 UTC on Dec 27 is midnight of Dec 28 in Berlin: the day reads there, and the zone is the tooltip's.
    expect(of({ window: 'day', timezone: 'Europe/Berlin' }, '2026-12-27T23:00:00Z'))
      .toEqual({ words: 'Each day', zone: 'Europe/Berlin', when: 'Resets Dec 28', title: 'Each day, Europe/Berlin. Resets Dec 28.' });
  });
  it('says since when a total counts, which never starts again', () => {
    expect(of({ window: 'total', starts_at: '2026-11-01T00:00:00Z' })).toEqual({ words: 'Total', zone: '', when: 'Since Nov 1', title: 'Total since Nov 1' });
    expect(of({ window: 'total', starts_at: '2026-11-01T00:00:00Z', timezone: 'Europe/Berlin' }))
      .toEqual({ words: 'Total', zone: 'Europe/Berlin', when: 'Since Nov 1', title: 'Total since Nov 1, Europe/Berlin' });
    expect(of({ window: 'total' })).toEqual({ words: 'Total', zone: '', when: '', title: 'Total' });
  });
  it('has no second line while the server has not said when the window ends', () => {
    expect(of({ window: 'week' })).toEqual({ words: 'Each week', zone: '', when: '', title: 'Each week' });
  });
});

describe('usedWord', () => {
  it('calls what a budget in dollars took spent, and what one in calls or tokens took used', () => {
    expect([usedWord(undefined), usedWord('usd'), usedWord('calls'), usedWord('tokens')]).toEqual(['Spent', 'Spent', 'Used', 'Used']);
  });
});

describe('blockedCallers', () => {
  const spent = (spec: Partial<BudgetStatus['spec']>, state: BudgetStatus['state'] = 'exhausted') =>
    ({ name: 'b', spec: { limit: 5, hard: true, mode: 'enforce', match: { caller: ['ana@example.com'] }, ...spec }, state }) as BudgetStatus;
  it('names the callers a spent hard budget on callers alone blocks', () => {
    expect(blockedCallers(spent({}))).toEqual(['ana@example.com']);
    expect(blockedCallers(spent({ match: { caller: ['ci-bot', 'nightly'] } }, 'over'))).toEqual(['ci-bot', 'nightly']);
  });
  it('names nobody for a budget that is not spent, not hard, switches, or counts more than callers', () => {
    expect(blockedCallers(spent({}, 'alert'))).toEqual([]);
    expect(blockedCallers(spent({ hard: false }))).toEqual([]);
    expect(blockedCallers(spent({ switch_to: 'small-1' }))).toEqual([]);
    expect(blockedCallers(spent({ match: { caller: ['ci-bot'], vendor: ['fake-a'] } }))).toEqual([]);
    expect(blockedCallers(spent({ exclude: { tenant: ['t-9'] } }))).toEqual([]);
    expect(blockedCallers(spent({ split_by: ['tenant'] }))).toEqual([]);
    expect(blockedCallers(spent({ mode: 'observe' }))).toEqual([]);
  });
});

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
    expect(fillTone(1, [0.5], false)).toBe('warn');
  });

  it('colors a bar over its limit as failing whether or not the budget blocks, and one past an alert mark as a warning', () => {
    expect(barTone(1.3, [0.5])).toBe('fail');
    expect(barTone(1.2, [0.8], 'over')).toBe('fail');
    expect(barTone(0.999, [0.8], 'exhausted')).toBe('fail');
    expect(barTone(0.85, [0.8])).toBe('warn');
    expect(barTone(2.4 / 3, [0.8], 'alert')).toBe('warn');
    expect(barTone(0.2, [0.8], 'ok')).toBe('');
    // Every demo budget over its limit, and no other, has the failing bar.
    for (const b of budgetList()) {
      const s = shownState(b.spec, b.state);
      if (s !== 'counting') expect([b.name, barTone(b.used, ticks(b.spec), b.state)]).toEqual([b.name, { ok: '', alert: 'warn', blocking: 'fail', over: 'fail' }[s]]);
    }
  });

  it('takes the bar\'s color from the state when it has one, so a bucket exactly at its alert mark is amber', () => {
    // 2.4 of 3 is 0.7999999999999999 in floating point: under the 0.8 mark by the ratio, at it by the server's state.
    expect(2.4 / 3 >= 0.8).toBe(false);
    expect(fillTone(2.4 / 3, [0.8], true)).toBe('');
    expect(fillTone(2.4 / 3, [0.8], true, 'alert')).toBe('warn');
    expect(fillTone(0.85, [0.8], true, 'ok')).toBe('');
    expect(fillTone(0.999, [0.8], true, 'exhausted')).toBe('fail');
    expect(fillTone(1.2, [0.8], false, 'over')).toBe('warn');
    // Catching up says nothing of how far the bucket is: the share decides.
    expect(fillTone(0.9, [0.8], true, 'counting')).toBe('warn');
    expect(fillTone(0.2, [0.8], true, 'counting')).toBe('');
  });

  it('says what a budget spent in its unit, and across what its buckets are', () => {
    const byName = (n: string) => budgetList().find((b) => b.name === n)!;
    expect(usedText(byName('fake-a-monthly'))).toBe('$4.10 of $5.00');
    expect(usedText(byName('tenant-cap'))).toBe('$9.60 across 5 tenants, $3.00 each');
    expect(usedText(byName('metered-op'))).toBe('9 calls of 7');
    expect(usedText(byName('watch'))).toBe('2,000,000 of 2,000,000 tokens');
    const cap = byName('tenant-cap');
    expect(usedText({ ...cap, bucket_counts: { ok: 1 } })).toBe('$9.60 across 1 tenant, $3.00 each');
    expect(usedText({ ...cap, spec: { ...cap.spec, split_by: ['tenant', 'model'] } })).toBe('$9.60 across 5 buckets, $3.00 each');
    expect(usedText({ ...cap, spec: { ...cap.spec, metric: 'calls' }, spent: 1, limit: 7 })).toBe('1 call across 5 tenants, 7 each');
  });

  it('opens an old exhausted address on the filter that now holds those budgets', () => {
    const list = budgetList();
    expect(stateFilter('over', list)).toBe('over');
    expect(stateFilter('nope', list)).toBe('all');
    expect(stateFilter(null, list)).toBe('all');
    // tenant-cap (hard, switches model) and watch (observe) are exhausted; neither blocks.
    expect(stateFilter('exhausted', list)).toBe('over');
    const blocking = list.map((b) => (b.name === 'fake-a-monthly' ? { ...b, spec: { ...b.spec, hard: true }, state: 'exhausted' as const } : b));
    expect(stateFilter('exhausted', blocking)).toBe('blocking');
  });

  it('gives each demo budget the state its bar shows', () => {
    const tone = { ok: '', alert: 'warn', blocking: 'fail', over: 'warn' } as const;
    for (const b of budgetList()) {
      const s = shownState(b.spec, b.state);
      if (s !== 'counting') expect([b.name, fillTone(b.used, ticks(b.spec), blocks(b.spec))]).toEqual([b.name, tone[s]]);
      if (s !== 'counting') expect([b.name, fillTone(b.used, ticks(b.spec), blocks(b.spec), b.state)]).toEqual([b.name, tone[s]]);
    }
    // tenant-cap is hard but switches to small-1, watch only observes, metered-op is soft: none of them blocks.
    expect(budgetList().map((b) => shownState(b.spec, b.state)).sort()).toEqual(['alert', 'counting', 'ok', 'over', 'over', 'over']);
  });

  it('sorts by the state shown, worst first, then by the used share', () => {
    const b = (name: string, state: BudgetStatus['state'], used: number, hard = false) =>
      ({ ...budgetList()[0], spec: { ...budgetList()[0].spec, hard }, name, state, used });
    expect(sortBudgets([b('a', 'ok', 0.7), b('b', 'alert', 0.81), b('c', 'over', 1.1), b('d', 'alert', 0.95), b('e', 'counting', 0)]).map((x) => x.name))
      .toEqual(['c', 'd', 'b', 'e', 'a']);
    expect(sortBudgets([b('c', 'over', 1.1), b('h', 'exhausted', 1, true)]).map((x) => x.name)).toEqual(['h', 'c']);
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

describe('budgets: recounts and checks', () => {
  it('says what a recount counts again, by window', () => {
    expect(soFar({ limit: 1, window: 'day' })).toBe('today so far');
    expect(soFar({ limit: 1, window: 'week' })).toBe('this week so far');
    expect(soFar({ limit: 1 })).toBe('this month so far');
    expect(soFar({ limit: 1, window: 'month' })).toBe('this month so far');
    expect(soFar({ limit: 1, window: 'total', starts_at: '2026-11-01T00:00:00Z' })).toBe('everything since Nov 1');
  });

  it('names what changed when a change starts a recount', () => {
    const before: BudgetSpec = { limit: 5, match: { vendor: ['fake-a'] } };
    expect(recountWhy(before, { ...before, window: 'day' })).toBe('The window changed');
    expect(recountWhy(before, { ...before, timezone: 'Europe/Berlin' })).toBe('The time zone changed');
    expect(recountWhy(before, { ...before, metric: 'calls' })).toBe('What it counts in changed');
    expect(recountWhy(before, { ...before, exclude: { tenant: ['t-1'] }, split_by: ['tenant'], window: 'week' }))
      .toBe('What it counts and the window changed');
    expect(recountWhy(before, { ...before, exempt: [{ models: ['promo-1'], until: '2099-01-01T00:00:00Z' }], timezone: 'Asia/Tokyo', window: 'day' }))
      .toBe('The window, the time zone and the exemptions changed');
    expect(recountWhy(before, { ...before, limit: 10 })).toBeUndefined();
    expect(recountWhy(undefined, before)).toBeUndefined();
    // A rename's former name counts the calls made under it: adding one recounts, as the server does.
    expect(recountWhy(before, { ...before, former_names: { vendor: { 'fake-old': 'fake-a' } } })).toBe('The former names changed');
    expect(recountWhy(before, { ...before, match: { vendor: ['fake-a'], caller: ['ci-bot'] } })).toBe('What it counts changed');
  });

  it('says which changes start a recount', () => {
    const before: BudgetSpec = { limit: 5, match: { vendor: ['fake-a'] } };
    expect(recounts(before, { ...before, window: 'day' })).toBe(true);
    expect(recounts(before, { ...before, match: { vendor: ['fake-b'] } })).toBe(true);
    expect(recounts(before, { ...before, exempt: [{ models: ['promo-1'], until: '2099-01-01T00:00:00Z' }] })).toBe(true);
    expect(recounts(before, { ...before, limit: 10 })).toBe(false);
    expect(recounts(before, { ...before, note: 'Who owns it' })).toBe(false);
    expect(recounts(undefined, before)).toBe(true);
  });

  it('checks the form before the dry run, first problem first', () => {
    const good: BudgetSpec = { limit: 5, match: { operation: ['support.reply'] }, exclude: { tenant: ['qa'] } };
    const own = 'Own limits need the budget to count separately for exactly one thing.';
    expect(budgetProblem(good)).toBeUndefined();
    expect(budgetProblem({ ...good, limit: 0 })).toEqual({ field: 'limit', message: 'Enter a limit above 0.' });
    expect(budgetProblem({ match: good.match } as BudgetSpec)).toEqual({ field: 'limit', message: 'Enter a limit above 0.' });
    expect(budgetProblem({ ...good, match: { operation: ['support.reply'], model: [] } }))
      .toEqual({ field: 'match', message: 'Pick at least one model on each line, or remove the line.' });
    expect(budgetProblem({ ...good, exclude: { tenant: [] } }))
      .toEqual({ field: 'exclude', message: 'Pick at least one tenant on each line, or remove the line.' });
    expect(budgetProblem({ ...good, exclude: { operation: ['support.reply'] } }))
      .toEqual({ field: 'exclude', message: 'support.reply is both counted and left out. Remove it from one of the two.' });
    expect(budgetProblem({ ...good, window: 'total' })).toEqual({ field: 'starts_at', message: 'Pick the day it starts counting from.' });
    expect(budgetProblem({ ...good, window: 'total', starts_at: '2026-11-01T00:00:00Z' })).toBeUndefined();
    expect(budgetProblem({ ...good, bucket_limits: { 't-big': 2 } })).toEqual({ field: 'bucket_limits', message: own });
    expect(budgetProblem({ ...good, split_by: ['tenant', 'model'], bucket_limits: { 't-big': 2 } })).toEqual({ field: 'bucket_limits', message: own });
    expect(budgetProblem({ ...good, split_by: ['tenant'], bucket_limits: { 't-big': 0 } }))
      .toEqual({ field: 'bucket_limits', message: 'Each own limit needs an amount above 0.' });
    expect(budgetProblem({ ...good, split_by: ['tenant'], bucket_limits: { 't-big': 2 } })).toBeUndefined();
    // A caller is a scope field as the others are.
    expect(budgetProblem({ ...good, match: { operation: ['support.reply'], caller: [] } }))
      .toEqual({ field: 'match', message: 'Pick at least one caller on each line, or remove the line.' });
    expect(budgetProblem({ ...good, match: { caller: ['ci-bot'] }, exclude: { caller: ['ci-bot'] } }))
      .toEqual({ field: 'exclude', message: 'ci-bot is both counted and left out. Remove it from one of the two.' });
  });

  it('refuses a channel that is not set up, as the alert form does, once the channels are read', () => {
    const spec: BudgetSpec = { limit: 5, notify: ['ops-hook', 'slak-ops'] };
    expect(budgetProblem(spec, undefined, undefined, ['ops-hook', 'slack-ops']))
      .toEqual({ field: 'notify', message: 'No channel named slak-ops. Add it under Settings > Notifications > Channels first.' });
    expect(budgetProblem({ ...spec, notify: ['ops-hook', 'slack-ops'] }, undefined, undefined, ['ops-hook', 'slack-ops'])).toBeUndefined();
    // Before the settings are read there is no list to check against: the server takes any name.
    expect(budgetProblem(spec)).toBeUndefined();
    // A limit comes first, as the form checks it first.
    expect(budgetProblem({ ...spec, limit: 0 }, undefined, undefined, [])).toEqual({ field: 'limit', message: 'Enter a limit above 0.' });
  });
});

describe('budgets: the day a budget counts from', () => {
  it('uses the day helpers of lib/days', () => {
    expect(zoneMidnight).toBe(days.zoneMidnight);
    expect(dayKeyIn).toBe(days.dayKeyIn);
    expect(sameMoment).toBe(days.sameMoment);
  });
});

describe('budgets: when it is spent', () => {
  it('changes only what each choice must, from watch only, reroute and block', () => {
    const watch: BudgetSpec = { limit: 1, mode: 'observe', fail: 'open', note: 'x' };
    expect(setWhenSpent(watch, 'observe')).toEqual(watch);
    expect(setWhenSpent(watch, 'soft')).toEqual({ limit: 1, fail: 'open', note: 'x' });
    expect(setWhenSpent(watch, 'hard')).toEqual({ limit: 1, fail: 'open', note: 'x', hard: true });

    const soft: BudgetSpec = { limit: 1, match: { operation: ['support.reply'] }, switch_to: 'small-1' };
    expect(setWhenSpent(soft, 'observe')).toEqual({ limit: 1, match: { operation: ['support.reply'] }, mode: 'observe' });
    expect(setWhenSpent(soft, 'soft')).toEqual(soft);
    expect(setWhenSpent(soft, 'hard')).toEqual({ ...soft, hard: true });

    const hard: BudgetSpec = { limit: 1, hard: true, switch_to: 'small-1', mode: 'enforce', fail: 'open' };
    expect(setWhenSpent(hard, 'observe')).toEqual({ limit: 1, mode: 'observe', fail: 'open' });
    // Reroute keeps a mode the spec names as enforce, and only drops hard.
    expect(setWhenSpent(hard, 'soft')).toEqual({ limit: 1, switch_to: 'small-1', mode: 'enforce', fail: 'open' });
    expect(setWhenSpent(hard, 'hard')).toEqual(hard);
    // A hard: false the spec holds stays for Reroute: it is no change.
    expect(setWhenSpent({ limit: 1, hard: false }, 'soft')).toEqual({ limit: 1, hard: false });

    for (const from of [watch, soft, hard]) {
      for (const to of ['observe', 'soft', 'hard'] as const) expect(badge(setWhenSpent(from, to))).toBe(to);
    }
  });

  it('puts mode and hard back as stored when the choice comes back to the stored one', () => {
    const enforce: BudgetSpec = { limit: 1, mode: 'enforce', note: 'x' };
    expect(setWhenSpent(setWhenSpent(enforce, 'observe', enforce), 'soft', enforce)).toEqual(enforce);
    const notHard: BudgetSpec = { limit: 1, hard: false };
    expect(setWhenSpent(setWhenSpent(notHard, 'hard', notHard), 'soft', notHard)).toEqual(notHard);
    const block: BudgetSpec = { limit: 1, mode: 'enforce', hard: true, switch_to: 'small-1' };
    // Through Watch only, the cheaper model stays off: only mode and hard come back.
    expect(setWhenSpent(setWhenSpent(block, 'observe', block), 'hard', block)).toEqual({ limit: 1, mode: 'enforce', hard: true });
    const watch: BudgetSpec = { limit: 1, mode: 'observe' };
    expect(setWhenSpent({ limit: 1, switch_to: 'small-1' }, 'observe', watch)).toEqual(watch);
  });

  it('allows the cheaper model only where the server does, and says why not', () => {
    const watch = 'Not with Watch only: it never changes a call.';
    const vendor = 'Not when the budget counts by vendor or payer: the cheaper model could run on any vendor.';
    expect(switchAllowed({ limit: 1 })).toEqual({ ok: true });
    expect(switchAllowed({ limit: 1, match: { operation: ['support.reply'] }, split_by: ['tenant'] })).toEqual({ ok: true });
    expect(switchAllowed({ limit: 1, mode: 'observe' })).toEqual({ ok: false, why: watch });
    expect(switchAllowed({ limit: 1, match: { vendor: ['fake-a'] } })).toEqual({ ok: false, why: vendor });
    expect(switchAllowed({ limit: 1, exclude: { payer: ['tenant'] } })).toEqual({ ok: false, why: vendor });
    expect(switchAllowed({ limit: 1, split_by: ['tenant', 'vendor'] })).toEqual({ ok: false, why: vendor });
    // A line still being filled in names no vendor yet.
    expect(switchAllowed({ limit: 1, match: { vendor: [] } })).toEqual({ ok: true });
  });

  it('says whether an exemption is still active', () => {
    const now = new Date('2026-12-11T12:00:00Z');
    expect(exemptState({ models: ['promo-1'], until: '2020-01-01T00:00:00Z' }, now)).toBe('Ended');
    expect(exemptState({ models: ['promo-1'], until: '2026-12-11T12:00:00Z' }, now)).toBe('Ended');
    expect(exemptState({ models: ['promo-1'], until: '2026-12-12T00:00:00Z' }, now)).toBe('Active');
  });
});

describe('budgets: the budget in words', () => {
  const now = new Date('2026-12-11T12:00:00Z');

  it('says a hard budget with a cheaper model', () => {
    expect(inWords({
      match: { operation: ['support.reply'] }, split_by: ['tenant'], limit: 3, hard: true, switch_to: 'small-1', notify: ['ops-hook'],
    }, now)).toBe('Caps spend on operation support.reply at $3.00 a month, for each tenant on its own. Alerts at 80%, on ops-hook. '
      + 'When spent, runs calls on small-1 instead of blocking them.');
    expect(inWords({ limit: 3, hard: true, fail: 'open' }, now)).toBe('Caps spend on every call in the project at $3.00 a month. '
      + "Alerts at 80%, in bobr only. Blocks calls when spent. If bobr can't read it, calls go through.");
  });

  it('says a watch only budget, and leaves its fail out', () => {
    expect(inWords({ match: { group: ['search'] }, metric: 'tokens', limit: 2_000_000, window: 'week', mode: 'observe', fail: 'closed' }, now))
      .toBe('Caps tokens on group search at 2M tokens a week. Alerts at 80%, in bobr only. Only watches: it never changes a call.');
  });

  it('says own limits, and reroute with and without a cheaper model', () => {
    expect(inWords({ limit: 3, metric: 'calls', split_by: ['tenant'], bucket_limits: { 't-big': 2000, 't-small': 5 } }, now))
      .toBe('Caps calls on every call in the project at 3 calls a month, for each tenant on its own. t-big gets 2,000 calls, t-small gets 5 calls. '
        + 'Alerts at 80%, in bobr only. When spent, moves calls to another vendor, or lets them through with an alert.');
    expect(inWords({ limit: 2, switch_to: 'small-1', alert_at: [0.5, 0.7, 0.9] }, now)).toBe('Caps spend on every call in the project at $2.00 a month. '
      + 'Alerts at 50%, 70% and 90%, in bobr only. When spent, moves calls to another vendor, then runs them on small-1.');
  });

  it('says the time zone a window starts in, what it leaves out and who paid', () => {
    expect(inWords({
      match: { vendor: ['fake-a'], tenant: ['t-1', 't-2'] }, exclude: { model: ['large-1'], payer: ['tenant'] }, limit: 5, window: 'day',
      timezone: 'Europe/Berlin', alert_at: [0.5, 0.8], notify: ['ops-hook', 'pager'], fail: 'closed',
    }, now)).toBe("Caps spend on vendor fake-a and tenant t-1 or t-2, leaving out model large-1 and calls paid with a tenant's own key at $5.00 a day. "
      + 'Each day starts at 00:00 Europe/Berlin time. Alerts at 50% and 80%, on ops-hook and pager. '
      + "When spent, moves calls to another vendor, or lets them through with an alert. If bobr can't read it, calls are refused.");
    // A window that never starts over has no time zone line, and counts from a day read in its zone.
    expect(inWords({ limit: 500, window: 'total', timezone: 'Europe/Berlin', starts_at: '2026-10-31T23:00:00Z' }, now))
      .toBe('Caps spend on every call in the project at $500.00 in total from Nov 1. Alerts at 80%, in bobr only. '
        + 'When spent, moves calls to another vendor, or lets them through with an alert.');
  });

  it('names each exemption still active, and none that ended', () => {
    const exempt = [
      { models: ['promo-1'], until: '2020-01-01T00:00:00Z' },
      { models: ['promo-2', 'promo-3'], until: '2099-01-01T00:00:00Z' },
      { models: ['large-1'], until: '2027-01-15T00:00:00Z' },
      { models: [], until: '' },
    ];
    expect(inWords({ limit: 5, mode: 'observe', exempt }, now)).toBe('Caps spend on every call in the project at $5.00 a month. '
      + "Alerts at 80%, in bobr only. Only watches: it never changes a call. promo-2 and promo-3 don't count until Jan 1, 2099. "
      + "large-1 doesn't count until Jan 15, 2027.");
  });

  it('names the callers it counts and leaves out', () => {
    expect(inWords({ match: { operation: ['support.reply'], caller: ['ci-bot'] }, exclude: { caller: ['nightly-job'] }, limit: 5 }, now))
      .toBe('Caps spend on operation support.reply and caller ci-bot, leaving out caller nightly-job at $5.00 a month. Alerts at 80%, in bobr only. '
        + 'When spent, moves calls to another vendor, or lets them through with an alert.');
  });

  it('says when there is no limit yet', () => {
    expect(inWords({} as BudgetSpec, now)).toBe('Caps spend on every call in the project (no limit yet). Alerts at 80%, in bobr only. '
      + 'When spent, moves calls to another vendor, or lets them through with an alert.');
    expect(inWords({ limit: 0, split_by: ['tenant'] }, now)).toBe('Caps spend on every call in the project (no limit yet), for each tenant on its own. '
      + 'Alerts at 80%, in bobr only. When spent, moves calls to another vendor, or lets them through with an alert.');
  });
});

describe('budgets: the checks of when it is spent and the exemptions', () => {
  const now = new Date('2026-12-11T12:00:00Z');
  const vendor = "A budget that counts by vendor or payer can't run calls on a cheaper model. Turn it off under When it is spent.";
  const needs = 'Each exemption needs at least one model and a date.';
  const missing = (field: string) => ({ field, message: needs });
  const past = (field: string) => ({ field, message: "An exemption's date must be after today." });
  const ended = { models: ['promo-1'], until: '2020-01-01T00:00:00Z' };

  it('asks for the cheaper model, and refuses one the budget cannot have', () => {
    expect(budgetProblem({ limit: 5, switch_to: '' })).toEqual({ field: 'switch_to', message: 'Pick the model calls run on.' });
    expect(budgetProblem({ limit: 5, switch_to: 'small-1' })).toBeUndefined();
    // Refused, the problem is on the switch, to turn it off; with no model, on the model.
    expect(budgetProblem({ limit: 5, match: { vendor: ['fake-a'] }, switch_to: 'small-1' })).toEqual({ field: 'switch', message: vendor });
    expect(budgetProblem({ limit: 5, split_by: ['vendor'], switch_to: '' })).toEqual({ field: 'switch', message: vendor });
    expect(budgetProblem({ limit: 5, mode: 'observe', switch_to: 'small-1' }))
      .toEqual({ field: 'switch', message: 'Watch only never changes a call, so it runs none on a cheaper model. Turn it off under When it is spent.' });
    // 03's checks come first.
    expect(budgetProblem({ limit: 0, switch_to: '' })).toEqual({ field: 'limit', message: 'Enter a limit above 0.' });
  });

  it('asks each exemption for a model and a date after today', () => {
    expect(budgetProblem({ limit: 5, exempt: [{ models: [], until: '2099-01-01T00:00:00Z' }] }, undefined, now)).toEqual(missing('exempt.0.models'));
    expect(budgetProblem({ limit: 5, exempt: [{ models: ['large-1'], until: '' }] }, undefined, now)).toEqual(missing('exempt.0.until'));
    expect(budgetProblem({ limit: 5, exempt: [{ models: ['large-1'], until: '2026-12-11T00:00:00Z' }] }, undefined, now)).toEqual(past('exempt.0.until'));
    expect(budgetProblem({ limit: 5, exempt: [{ models: ['large-1'], until: '2026-12-12T00:00:00Z' }] }, undefined, now)).toBeUndefined();
    expect(budgetProblem({ limit: 5, exempt: [ended] }, undefined, now)).toEqual(past('exempt.0.until'));
    // The problem names the row: a missing model or day anywhere comes before a day that has begun.
    const fine = { models: ['large-1'], until: '2099-01-01T00:00:00Z' };
    expect(budgetProblem({ limit: 5, exempt: [ended, fine, { models: [], until: '' }] }, undefined, now)).toEqual(missing('exempt.2.models'));
    expect(budgetProblem({ limit: 5, exempt: [fine, fine, ended] }, undefined, now)).toEqual(past('exempt.2.until'));
    // An entry of an odd shape, written through the API, is a problem, not an error.
    expect(budgetProblem({ limit: 5, exempt: [null, { models: 'large-1', until: 5 }] } as unknown as BudgetSpec, undefined, now))
      .toEqual(missing('exempt.0.models'));
    expect(budgetProblem({ limit: 5, exempt: [{ models: ['large-1'], until: 5 }] } as unknown as BudgetSpec, undefined, now))
      .toEqual(missing('exempt.0.until'));
  });

  it('lets an ended exemption the stored budget holds through, as the server does, and no changed one', () => {
    const stored: BudgetSpec = { limit: 5, exempt: [ended] };
    expect(budgetProblem({ limit: 6, exempt: [ended] }, stored, now)).toBeUndefined();
    // The same entry with its models in another order, its time written another way.
    const two = { models: ['promo-1', 'promo-2'], until: '2020-01-01T00:00:00Z' };
    expect(budgetProblem({ limit: 6, exempt: [{ models: ['promo-2', 'promo-1'], until: '2020-01-01T00:00:00.000Z' }] }, { limit: 5, exempt: [two] }, now))
      .toBeUndefined();
    expect(budgetProblem({ limit: 6, exempt: [{ ...ended, models: ['promo-1', 'large-1'] }] }, stored, now)).toEqual(past('exempt.0.until'));
    expect(budgetProblem({ limit: 0, exempt: [{ models: [], until: '' }] }, stored, now)).toEqual({ field: 'limit', message: 'Enter a limit above 0.' });
  });
});

describe('shownState', () => {
  const spec = (s: Partial<BudgetSpec>) => ({ ...budgetList()[0].spec, ...s });
  it('reads blocking only for a spent hard budget with no cheaper model to switch to', () => {
    expect(shownState(spec({ hard: true }), 'exhausted')).toBe('blocking');
    expect(shownState(spec({ hard: true }), 'over')).toBe('blocking');
    expect(shownState(spec({ hard: true, switch_to: 'small-1' }), 'exhausted')).toBe('over');
    expect(shownState(spec({ hard: false }), 'over')).toBe('over');
    expect(shownState(spec({ hard: true, mode: 'observe' }), 'exhausted')).toBe('over');
    expect(shownState(spec({ hard: true }), 'alert')).toBe('alert');
    expect(shownState(spec({}), 'counting')).toBe('counting');
    expect(SHOWN.map((s) => [STATE_WORDS[s], shownTone(s)])).toEqual([
      ['blocking', 'fail'], ['over, not blocking', 'warn'], ['alert', 'warn'], ['catching up', 'warn'], ['ok', 'ok'],
    ]);
  });
});
