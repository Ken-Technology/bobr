// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { CallRow } from '../api/types';
import { DEMO_KEYS, DEMO_OPS, PERSON } from './demo';
import { type Entry, ingestedRow, lastCallOf, page, rowsOfCall, rowsOfTrace, scan, setFixed } from './ledger';

const DAY = 86_400_000;
// A fixed time, so every run reads the same history.
const NOW = Date.parse('2026-12-15T12:00:00Z');
const read = (since: number, until: number, now = NOW) => {
  const out: Entry[] = [];
  scan(since, until, now, (e) => out.push(e));
  return out;
};

describe("the demo's ledger", () => {
  it('reads the same rows for the same stretch of time, whenever it is asked and in whatever window', () => {
    const day = read(NOW - 3 * DAY, NOW - 2 * DAY);
    expect(day.length).toBeGreaterThan(300);
    expect(read(NOW - 3 * DAY, NOW - 2 * DAY).map((e) => e.row.id)).toEqual(day.map((e) => e.row.id));
    // The same day read as part of a week.
    const week = read(NOW - 7 * DAY, NOW).filter((e) => e.t >= NOW - 3 * DAY && e.t < NOW - 2 * DAY);
    expect(week.map((e) => e.row.id)).toEqual(day.map((e) => e.row.id));
    expect(day.every((e) => e.t >= NOW - 3 * DAY && e.t < NOW - 2 * DAY)).toBe(true);
  });

  it('makes each call by a caller of the table, on its operation, model and route', () => {
    const rows = read(NOW - 2 * DAY, NOW).map((e) => e.row).filter((r) => r.source === 'gateway');
    for (const r of rows) {
      const op = DEMO_OPS.find((o) => o.op === r.operation)!;
      expect(op, r.operation).toBeTruthy();
      expect(op.callers.map(([name]) => name), r.operation).toContain(r.caller);
      expect([r.model, r.group]).toEqual([op.model, op.group]);
      expect(op.route.map(([vendor]) => vendor), r.operation).toContain(r.vendor);
    }
    expect(new Set(rows.map((r) => r.operation)).size).toBe(DEMO_OPS.length);
  });

  it('counts a call once, with its last attempt, however many vendors it took', () => {
    const entries = read(NOW - 5 * DAY, NOW);
    const calls = new Map<string, Entry[]>();
    for (const e of entries) calls.set(e.row.call_id!, [...(calls.get(e.row.call_id!) ?? []), e]);
    expect([...calls.values()].some((c) => c.length > 1)).toBe(true);
    for (const c of calls.values()) {
      expect(c.filter((e) => e.last)).toHaveLength(1);
      expect(c.every((e) => e.attempts === c.length)).toBe(true);
      expect(c.at(-1)!.last).toBe(true);
      // Every attempt before the last failed: that is why there was another.
      expect(c.slice(0, -1).every((e) => e.row.status !== 'ok')).toBe(true);
    }
  });

  it('has no call by a key before the day after it was made, or after it was revoked', () => {
    const made = (name: string) => NOW - DEMO_KEYS.find((k) => k.name === name)!.made * DAY;
    const rows = read(NOW - 40 * DAY, NOW).map((e) => e.row);
    for (const name of ['checkout-web', 'support-bot']) {
      const first = Math.min(...rows.filter((r) => r.caller === name).map((r) => Date.parse(r.started_at!)));
      expect(first, name).toBeGreaterThanOrEqual(made(name));
      expect(first, name).toBeLessThan(made(name) + 2 * DAY);
    }
    expect(rows.some((r) => r.caller === 'triage-agent' || r.caller === 'old-ingest')).toBe(false);
  });

  it('stops the person a quota blocks at the call that took her past it, until the month starts over', () => {
    const month = Date.parse('2026-12-01T00:00:00Z');
    const hers = read(month, NOW).filter((e) => e.row.caller === PERSON);
    const spent = hers.reduce((a, e) => a + (e.row.cost_usd ?? 0), 0);
    expect(spent).toBeGreaterThanOrEqual(5);
    expect(spent - (hers.at(-1)!.row.cost_usd ?? 0)).toBeLessThan(5);
    expect(lastCallOf(PERSON, NOW)).toBe(hers.at(-1)!.row.started_at);
    // The month before she called to its end, and was past $5 then too.
    expect(read(month - 3 * DAY, month).some((e) => e.row.caller === PERSON)).toBe(false);
  });

  it('pages newest first, and a cursor goes on where the page before ended', () => {
    const first = page({ since: NOW - DAY, until: NOW, now: NOW, limit: 50, cursor: '', test: () => true });
    const second = page({ since: NOW - DAY, until: NOW, now: NOW, limit: 50, cursor: first.next, test: () => true });
    const both = [...first.rows, ...second.rows];
    expect(first.rows).toHaveLength(50);
    expect(new Set(both.map((r) => r.id)).size).toBe(100);
    expect(both.map((r) => r.started_at!)).toEqual(both.map((r) => r.started_at!).sort().reverse());
    const all = read(NOW - DAY, NOW);
    expect(both.map((r) => r.id).sort()).toEqual(all.sort((a, b) => b.t - a.t).slice(0, 100).map((e) => e.row.id).sort());
  });

  it('finds a call and a trace by the id alone', () => {
    const row = read(NOW - DAY, NOW).find((e) => e.attempts > 1)!.row;
    const call = rowsOfCall(row.call_id!, NOW);
    expect(call.length).toBeGreaterThan(1);
    expect(call.every((r) => r.call_id === row.call_id)).toBe(true);
    // A trace's rows come newest first, a call's in attempt order.
    expect(rowsOfTrace(row.trace_id!, NOW).map((r) => r.id).sort()).toEqual(call.map((r) => r.id).sort());
    expect(rowsOfCall('0194a3c1-5e1d-7a00-8000-ffffffffffff', NOW)).toEqual([]);
    expect(rowsOfTrace('4bf92f3577b34da6a3ce929d0e0e0001', NOW)).toEqual([]);
  });

  it("lists a fixture's hand-written rows among its own, in place of the ones it registered before", () => {
    const row = (id: string, t: number): CallRow => ingestedRow({ id, op: 'shop-api.chat', type: 'chat', model: 'large-1', t, traceId: '0af7651916cd43dd8448000000000abc', n: 0 });
    const id = '019b7699-0000-7000-8000-000000000001';
    setFixed('ledger.test', [row(id, NOW - 90_000)]);
    expect(read(NOW - DAY, NOW).filter((e) => e.row.id === id)).toHaveLength(1);
    expect(rowsOfCall(id, NOW).map((r) => r.id)).toEqual([id]);
    // A row is not there before it starts.
    expect(read(NOW - DAY, NOW - 120_000).some((e) => e.row.id === id)).toBe(false);
    setFixed('ledger.test', []);
    expect(read(NOW - DAY, NOW).some((e) => e.row.id === id)).toBe(false);
  });
});
