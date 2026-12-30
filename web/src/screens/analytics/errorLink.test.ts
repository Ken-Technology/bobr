// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An error rate counts the calls that ended failed or refused. Its link opens the call list, which filters
// attempts: it lists every call with an attempt that failed, also one the next vendor then answered. The API has
// no filter for how a call ended, so the number under the rate says what the link lists. These tests ask the demo,
// as `pnpm demo` answers it, for the rate, for the list its link opens and for the count the caption says.
import { describe, expect, it } from 'vitest';
import { api } from '../../api/client';
import type { CallRow } from '../../api/types';
import '../../fixtures/install';
import { weekStart } from '../keys/spenders';
import { callsOf, daySpec, failedOf } from '../registry/opsUse';
import { drillQuery, failedAttemptSpec, failedAttemptWords, type QueryResult, type QuerySpec } from './analytics';

const query = (spec: QuerySpec) => api.send<QueryResult>('POST', '/admin/v1/query', spec);

// listed is every row the Calls list would load for q, page after page.
async function listed(q: Record<string, string>): Promise<CallRow[]> {
  const out: CallRow[] = [];
  for (let cursor = ''; ;) {
    const page = await api.get<{ calls: CallRow[]; next_cursor: string }>('/admin/v1/calls', { limit: '500', ...q, ...(cursor && { cursor }) });
    out.push(...page.calls);
    cursor = page.next_cursor;
    if (!cursor) return out;
  }
}
const callsIn = (rows: CallRow[]) => new Set(rows.map((r) => r.call_id)).size;

// ended is how many of the calls in rows ended failed or refused: the last attempt of each is not ok.
function ended(rows: CallRow[]): number {
  const last = new Map<string, CallRow>();
  for (const r of rows) if ((r.attempt ?? 0) >= (last.get(r.call_id!)?.attempt ?? 0)) last.set(r.call_id!, r);
  return [...last.values()].filter((r) => r.status !== 'ok').length;
}

describe('an error rate and the calls its link lists, on the demo data', () => {
  it("says under an operation's rate how many calls the link lists, which is more than the rate counts", async () => {
    const now = Date.now();
    const day = await query(daySpec(now));
    let wider = 0;
    for (const row of day.rows) {
      const [name] = row.keys;
      const [calls, rate] = row.values;
      if (!rate) continue;
      // The rate's numerator: the calls of the 24 hours whose last attempt failed or was refused.
      const failed = Math.round((rate ?? 0) * (calls ?? 0));
      const all = await listed({ q: `operation:${name}`, since: daySpec(now).since! });
      expect(ended(all), name).toBe(failed);
      // The link: the address the tile opens, read as the call list reads it.
      const link = new URLSearchParams(callsOf(name, { failed: true }, now).split('?')[1]);
      expect(Object.fromEntries(link), name).toEqual(failedOf(name, now));
      const opened = callsIn(await listed(Object.fromEntries(link)));
      // The caption counts what the link lists, never fewer than the rate counts.
      const said = await query(failedAttemptSpec(failedOf(name, now)));
      expect(said.totals.values[0], name).toBe(opened);
      expect(opened, name).toBeGreaterThanOrEqual(failed);
      if (opened > failed) wider += 1;
    }
    // The demo has calls that failed once and were answered by the next vendor: there the two numbers differ.
    expect(wider).toBeGreaterThan(0);
  });

  it("says the same under a dashboard's error rate, for its window and filter", async () => {
    const now = new Date();
    const since = weekStart(now);
    const until = new Date(Math.floor(now.getTime() / 3_600_000) * 3_600_000 + 3_600_000).toISOString();
    for (const where of ['', 'operation:support.*', 'vendor:fake-a']) {
      const rates = await query({ grain: 'calls', measures: ['failed_calls'], where, since, until });
      const drill = drillQuery({ where, by: [], keys: [], measure: 'error_rate', since, until });
      const opened = callsIn(await listed(drill));
      expect((await query(failedAttemptSpec(drill))).totals.values[0], where).toBe(opened);
      expect(opened, where).toBeGreaterThan(rates.totals.values[0] ?? 0);
    }
  });

  it('writes the count as the calls the link lists', () => {
    expect(failedAttemptWords(10)).toBe('10 calls with a failed attempt');
    expect(failedAttemptWords(1)).toBe('1 call with a failed attempt');
    expect(failedAttemptWords(1204)).toBe('1,204 calls with a failed attempt');
  });

  it('asks for the distinct calls of the attempts the list filters, in the same window', () => {
    expect(failedAttemptSpec({ q: 'operation:support.reply -status:ok', since: '2026-12-26T10:00:00.000Z' })).toEqual({
      grain: 'attempts', measures: ['calls'], where: 'operation:support.reply -status:ok', since: '2026-12-26T10:00:00.000Z',
    });
    expect(failedAttemptSpec({ q: '-status:ok', since: 'a', until: 'b' })).toEqual({ grain: 'attempts', measures: ['calls'], where: '-status:ok', since: 'a', until: 'b' });
  });
});
