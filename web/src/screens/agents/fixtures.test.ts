// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the demo answers about one caller: its tiles, its charts and its line in the lists are read from two
// routes, the query and the spend report, and they say the same numbers. install.ts builds the transport exactly
// as `pnpm demo` does, so the order of the screens' routes is the demo's.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from '../../api/client';
import type { SpendReport } from '../../api/types';
import { renameCaller, resetCallers } from '../../fixtures/callers';
import '../../fixtures/install';
import type { QueryResult, QuerySpec } from '../analytics/analytics';
import { answer as analytics } from '../analytics/fixtures';
import { errorsSpec, tileSpec } from './agent';
import { errorRateSpec } from './columns';

const NOW = '2026-12-15T12:00:00Z';
const WEEK = '2026-12-09T00:00:00Z'; // weekStart of NOW
const CALLERS = ['support-bot', 'checkout-web', 'ana@example.com'];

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

  it('counts the failed attempts by vendor as the spend rows do, and the error rate from the same counts', async () => {
    // 40 days back: a window that holds days with failures.
    const since = '2026-11-05T00:00:00Z';
    for (const caller of CALLERS) {
      const failed = await query(errorsSpec(caller, since));
      const byVendor = (await spend({ by: 'vendor', caller, since })).rows.filter((r) => r.errors > 0);
      expect(byVendor.length, caller).toBeGreaterThan(0);
      expect(Object.fromEntries(failed.rows.map((r) => [r.keys[0], r.values[0]])), caller).toEqual(Object.fromEntries(byVendor.map((r) => [r.key, r.errors])));
      expect(failed.totals.values[0], caller).toBe(byVendor.reduce((n, r) => n + r.errors, 0));
      const tiles = await query(tileSpec(caller, since));
      expect(at(tiles, tiles.totals.values, 'error_rate'), caller).toBeCloseTo(failed.totals.values[0]! / at(tiles, tiles.totals.values, 'calls')!, 6);
    }
  });

  it('compares with the window before, as long as the one asked', async () => {
    const tiles = await query(tileSpec('support-bot', WEEK));
    // The window is Dec 9 00:00 to Dec 15 13:00, 6 days and 13 hours: the one before starts on Dec 2 at 11:00.
    const days = await spend({ by: 'caller', caller: 'support-bot', interval: 'day', since: '2026-12-02T00:00:00Z', until: WEEK });
    const cost = days.rows.reduce((n, r) => n + r.cost_usd * (r.day === '2026-12-02' ? 13 / 24 : 1), 0);
    expect(at(tiles, tiles.totals.previous, 'cost_usd')).toBeCloseTo(cost, 5);
    expect(at(tiles, tiles.totals.delta, 'cost_usd')).toBeCloseTo(at(tiles, tiles.totals.values, 'cost_usd')! - cost, 5);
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

  it("reads a time it has no rows for, a caller's p95, from its operations' own", async () => {
    // support-bot calls one operation, so its latency is that operation's.
    const tiles = await query(tileSpec('support-bot', WEEK));
    const plan = analytics({ grain: 'calls', measures: ['call_latency_p95_ms'], where: 'operation:agents.plan', since: WEEK }, Date.now()).body as QueryResult;
    expect(at(tiles, tiles.totals.values, 'call_latency_p95_ms')).toBeCloseTo(plan.totals.values[0]!, 3);
  });

  it("counts a renamed key's calls under the name it has now, asked under both", async () => {
    const before = await query(tileSpec('support-bot', WEEK));
    renameCaller('support-bot', 'helper-bot');
    const after = await query(tileSpec('helper-bot', WEEK, ['support-bot']));
    expect(after.totals.values).toEqual(before.totals.values);
    expect(after.totals.values[1]).toBeGreaterThan(0);
  });

  it('leaves every other question to the screens that answer it', async () => {
    const now = Date.now();
    // No caller in it, a dimension a spend row lacks, and an hour's buckets: the analytics fixture's answers.
    for (const spec of [
      { measures: ['cost_usd'], by: ['operation'], since: WEEK },
      { measures: ['calls'], by: ['cache_status'], where: 'caller:support-bot', since: WEEK },
      { measures: ['calls'], where: 'caller:support-bot', since: '2026-12-15T00:00:00Z', interval: 'hour' },
      { measures: ['calls'], where: 'caller:support-bot operation:agents.plan', since: WEEK },
    ] as QuerySpec[]) {
      expect(await query(spec), JSON.stringify(spec)).toEqual(analytics(spec, now).body);
    }
    // A question the server refuses is refused in its words.
    await expect(query({ measures: ['no_such'], where: 'caller:support-bot' })).rejects.toMatchObject({ status: 400, message: 'unknown measure "no_such"' });
  });

  it('has no calls for anyone in the emptied demo', async () => {
    history.replaceState(null, '', '/?fixture=empty');
    const tiles = await query(tileSpec('support-bot', WEEK));
    expect(tiles.totals.values).toEqual([0, 0, 0, 0]);
    history.replaceState(null, '', '/');
  });
});
