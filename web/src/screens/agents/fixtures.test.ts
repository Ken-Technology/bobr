// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the demo answers about one caller: its tiles, its charts and its line in the lists are read from two
// routes, the query and the spend report, and both add up the rows of the demo's one ledger
// (src/fixtures/ledger.ts), so they say the same numbers. install.ts builds the transport exactly as `pnpm demo`
// does.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from '../../api/client';
import type { SpendReport } from '../../api/types';
import { renameCaller, resetCallers } from '../../fixtures/callers';
import '../../fixtures/install';
import type { QueryResult, QuerySpec } from '../analytics/analytics';
import { errorsSpec, tileSpec } from './agent';
import { errorRateSpec } from './columns';

const NOW = '2026-12-15T12:00:00Z';
const WEEK = '2026-12-09T00:00:00Z'; // weekStart of NOW
const CALLERS = ['support-bot', 'checkout-web'];

const query = (spec: QuerySpec) => api.send<QueryResult>('POST', '/admin/v1/query', spec);
const spend = (q: Record<string, string>) => api.get<SpendReport>('/admin/v1/spend', q);
// at reads one measure of a row of an answer.
const at = (r: QueryResult, values: (number | null)[] | undefined, measure: string) =>
  values?.[r.columns.filter((c) => c.kind === 'measure').map((c) => c.name).indexOf(measure)] ?? null;

describe("the demo's answers about one caller", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date(NOW));
    history.replaceState(null, '', '/');
  });
  afterEach(() => {
    vi.useRealTimers();
    resetCallers();
  });

  it("gives the tiles the calls and the spend the caller's spend rows add up to", async () => {
    for (const caller of CALLERS) {
      const tiles = await query(tileSpec(caller, WEEK));
      const rows = await spend({ by: 'operation', caller, since: WEEK, limit: '1000' });
      expect(rows.total!.calls, caller).toBeGreaterThan(0);
      expect(at(tiles, tiles.totals.values, 'calls'), caller).toBe(rows.total!.calls);
      expect(at(tiles, tiles.totals.values, 'cost_usd'), caller).toBeCloseTo(rows.total!.cost_usd, 5);
      // The week's daily rows, which Spend by day draws, add up to the same.
      const daily = await spend({ by: 'caller', caller, interval: 'day', since: WEEK });
      expect(daily.rows.reduce((n, r) => n + r.cost_usd, 0), caller).toBeCloseTo(at(tiles, tiles.totals.values, 'cost_usd')!, 5);
    }
  });

  it('counts the failed attempts by vendor as the spend rows do, and the error rate from the calls that failed', async () => {
    // 40 days back: a window that holds days with failures.
    const since = '2026-11-05T00:00:00Z';
    for (const caller of CALLERS) {
      const failed = await query(errorsSpec(caller, since));
      const byVendor = (await spend({ by: 'vendor', caller, since })).rows.filter((r) => r.errors > 0);
      expect(byVendor.length, caller).toBeGreaterThan(0);
      expect(Object.fromEntries(failed.rows.map((r) => [r.keys[0], r.values[0]])), caller).toEqual(Object.fromEntries(byVendor.map((r) => [r.key, r.errors])));
      expect(failed.totals.values[0], caller).toBe(byVendor.reduce((n, r) => n + r.errors, 0));
      // The rate is the server's: the calls no attempt answered, of the calls. A failed attempt another vendor made
      // good is an error by vendor and no failed call, so the rate is no more than the attempts' share.
      const tiles = await query(tileSpec(caller, since));
      const calls = at(tiles, tiles.totals.values, 'calls')!;
      const lost = await query({ measures: ['failed_calls'], where: `caller:${caller}`, since });
      expect(at(tiles, tiles.totals.values, 'error_rate'), caller).toBeCloseTo(lost.totals.values[0]! / calls, 6);
      expect(lost.totals.values[0]!, caller).toBeLessThanOrEqual(failed.totals.values[0]!);
    }
  });

  it('stops the calls of the person a quota blocks at the call that used it up', async () => {
    const month = await spend({ by: 'caller', caller: 'ana@example.com', payer: 'operator', since: '2026-12-01T00:00:00Z' });
    expect(month.total!.cost_usd).toBeGreaterThanOrEqual(5);
    expect(month.total!.cost_usd).toBeLessThan(5.25);
    // Nothing since: she was past $5 in the first days of the month.
    expect((await spend({ by: 'caller', caller: 'ana@example.com', since: WEEK })).total!.calls).toBe(0);
  });

  it("gives the lists' error rates the calls the spend report counts for each caller", async () => {
    const rates = await query(errorRateSpec(WEEK));
    const week = await spend({ by: 'caller', since: WEEK });
    expect(Object.fromEntries(rates.rows.map((r) => [r.keys[0], at(rates, r.values, 'calls')])))
      .toEqual(Object.fromEntries(week.rows.map((r) => [r.key, r.calls])));
  });

  it('answers a chart of the caller by day and by a dimension from the same rows', async () => {
    const since = '2026-12-09T00:00:00Z';
    const byDay = await query({ measures: ['cost_usd'], by: ['caller'], where: 'caller:checkout-web', since, interval: 'day' });
    const days = await spend({ by: 'caller', caller: 'checkout-web', interval: 'day', since });
    expect(byDay.columns.map((c) => c.kind)).toEqual(['key', 'time', 'measure']);
    expect(byDay.rows.map((r) => [r.keys[1], r.values[0]])).toEqual(days.rows.map((r) => [`${r.day}T00:00:00Z`, Math.round(r.cost_usd * 1e6) / 1e6]));
    const byOp = await query({ measures: ['calls'], by: ['operation'], where: 'caller:checkout-web', since });
    const ops = await spend({ by: 'operation', caller: 'checkout-web', since });
    expect(byOp.rows.map((r) => [r.keys[0], r.values[0]])).toEqual([...ops.rows].sort((a, b) => b.calls - a.calls).map((r) => [r.key, r.calls]));
  });

  it("counts a renamed key's calls under the name it has now, asked under both", async () => {
    const before = await query(tileSpec('support-bot', WEEK));
    renameCaller('support-bot', 'helper-bot');
    const after = await query(tileSpec('helper-bot', WEEK, ['support-bot']));
    expect(after.totals.values).toEqual(before.totals.values);
    expect(after.totals.values[1]).toBeGreaterThan(0);
  });

  it('refuses a question the server refuses in its words', async () => {
    await expect(query({ measures: ['no_such'], where: 'caller:support-bot' })).rejects.toMatchObject({ status: 400, message: 'unknown measure "no_such"' });
  });

  it('has no calls for anyone in the emptied demo', async () => {
    history.replaceState(null, '', '/?fixture=empty');
    const tiles = await query(tileSpec('support-bot', WEEK));
    expect(tiles.totals.values).toEqual([0, 0, 0, 0]);
    history.replaceState(null, '', '/');
  });
});
