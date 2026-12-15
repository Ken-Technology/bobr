// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { APIKey } from '../../api/types';
import type { QueryResult } from '../analytics/analytics';
import { byCaller, kindOf, monthStart, revokedOf, spendersOf, weekStart } from './spenders';

const key = (name: string, role: APIKey['role'], revoked = false): APIKey =>
  ({ id: `k-${name}`, project: 'p', name, role, prefix: 'bobr_x', created_at: '2026-11-01T00:00:00Z', ...(revoked ? { revoked_at: '2026-12-01T00:00:00Z' } : {}) });
const result = (rows: [string, ...number[]][], measures: string[]): QueryResult => ({
  columns: [{ name: 'caller', kind: 'key' }, ...measures.map((m) => ({ name: m, kind: 'measure' as const }))],
  rows: rows.map(([k, ...v]) => ({ keys: [k], values: v })),
  totals: { keys: [], values: [] }, filters: [],
} as unknown as QueryResult);

describe('spenders', () => {
  const keys = [key('checkout-web', 'call'), key('support-bot', 'change'), key('old-ingest', 'call', true)];
  const month = result([['checkout-web', 12.5, 400], ['ana@example.com', 3, 20], ['old-ingest', 1, 5]], ['cost_usd', 'calls']);
  const week = result([['checkout-web', 90], ['ana@example.com', 4]], ['calls']);

  it('makes a call key an API key and any other key an agent', () => {
    expect([kindOf(key('a', 'call')), kindOf(key('b', 'read')), kindOf(key('c', 'change')), kindOf(key('d', 'admin'))]).toEqual(['key', 'agent', 'agent', 'agent']);
  });

  it('lists live keys and people, with spend and calls, revoked keys apart', () => {
    const rows = spendersOf(keys, month, week);
    expect(rows.map((r) => [r.name, r.kind, r.month_usd, r.calls_7d])).toEqual([
      ['checkout-web', 'key', 12.5, 90],
      ['support-bot', 'agent', 0, 0],
      ['ana@example.com', 'person', 3, 4],
    ]);
    expect(rows.map((r) => r.id)).toEqual(['k-checkout-web', 'k-support-bot', 'caller:ana@example.com']);
    expect(rows[0].key?.name).toBe('checkout-web');
    expect(rows[0].role).toBe('call');
    expect(rows[2].role).toBeUndefined();
    expect(revokedOf(keys).map((r) => [r.name, r.kind, r.month_usd])).toEqual([['old-ingest', 'key', undefined]]);
    // With the answers, a revoked key shows what it spent this month before it was revoked.
    expect(revokedOf(keys, month, week).map((r) => [r.name, r.month_usd, r.calls_7d])).toEqual([['old-ingest', 1, 0]]);
  });

  it('cannot tell kinds without the key list', () => {
    expect(spendersOf(undefined, month, week).map((r) => [r.name, r.kind])).toEqual([
      ['checkout-web', undefined], ['ana@example.com', undefined], ['old-ingest', undefined],
    ]);
  });

  it('does not know the spend of a key folded into the others row', () => {
    const folded = result([['checkout-web', 12.5, 400], ['_other', 9, 70]], ['cost_usd', 'calls']);
    expect(byCaller(folded, 'cost_usd').folded).toBe(true);
    expect(spendersOf(keys, folded, undefined).find((r) => r.name === 'support-bot')?.month_usd).toBeUndefined();
    // The others row is not a person.
    expect(spendersOf(keys, folded, undefined).map((r) => r.name)).not.toContain('_other');
  });

  it('knows nothing without an answer, and reads a measure the answer lacks as not known', () => {
    expect(byCaller(undefined, 'cost_usd').of('checkout-web')).toBeUndefined();
    expect(byCaller(week, 'cost_usd').of('checkout-web')).toBeUndefined();
    expect(spendersOf(keys, undefined, undefined).map((r) => [r.name, r.month_usd, r.calls_7d])).toEqual([
      ['checkout-web', undefined, undefined], ['support-bot', undefined, undefined],
    ]);
  });

  it('reads a null value as 0 and skips calls with no caller', () => {
    const odd = result([['', 2, 3], ['checkout-web', null as unknown as number, 1]], ['cost_usd', 'calls']);
    expect(byCaller(odd, 'cost_usd').of('checkout-web')).toBe(0);
    expect(spendersOf(undefined, odd, undefined).map((r) => r.name)).toEqual(['checkout-web']);
  });

  it('starts the month and the week at midnight UTC', () => {
    const now = new Date('2026-12-15T15:30:00Z');
    expect(monthStart(now)).toBe('2026-12-01T00:00:00Z');
    expect(weekStart(now)).toBe('2026-12-09T00:00:00Z');
    expect(monthStart(new Date('2027-01-01T00:00:00Z'))).toBe('2027-01-01T00:00:00Z');
    expect(weekStart(new Date('2027-01-02T23:59:59Z'))).toBe('2026-12-27T00:00:00Z');
  });
});
