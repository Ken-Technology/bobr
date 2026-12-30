// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { APIKey, SpendReport } from '../../api/types';
import { agentKeys, byCaller, kindOf, monthStart, revokedOf, spendersOf, tabRows, weekStart } from './spenders';

const key = (name: string, role: APIKey['role'], revoked = false): APIKey =>
  ({ id: `k-${name}`, project: 'p', name, role, prefix: 'bobr_x', created_at: '2026-11-01T00:00:00Z', ...(revoked ? { revoked_at: '2026-12-01T00:00:00Z' } : {}) });
// report is a by-caller spend answer; '_other' stands for the row that sums the callers past the limit.
const report = (rows: [string, number, number][]): SpendReport => ({
  rows: rows.map(([k, cost_usd, calls]) => ({ key: k === '_other' ? '' : k, ...(k === '_other' ? { others: true } : {}), calls, cost_usd })),
  total: { calls: 0, cost_usd: 0 },
} as unknown as SpendReport);

describe('spenders', () => {
  const keys = [key('checkout-web', 'call'), key('support-bot', 'change'), key('old-ingest', 'call', true)];
  const month = report([['checkout-web', 12.5, 400], ['ana@example.com', 3, 20], ['old-ingest', 1, 5]]);
  const week = report([['checkout-web', 2, 90], ['ana@example.com', 0.5, 4]]);

  it('makes a key an agent when it has a client or any role but call, and an API key otherwise', () => {
    expect([kindOf(key('a', 'call')), kindOf(key('b', 'read')), kindOf(key('c', 'change')), kindOf(key('d', 'admin'))]).toEqual(['key', 'agent', 'agent', 'agent']);
    expect(kindOf({ ...key('sdk-agent', 'call'), client: 'openai-sdk' })).toBe('agent');
    expect(kindOf({ ...key('e', 'change'), client: 'claude-code' })).toBe('agent');
    expect(kindOf({ ...key('f', 'call'), client: '' })).toBe('key');
  });

  it('lists a call key with a client as an agent, live or revoked', () => {
    const withClient = [{ ...key('sdk-agent', 'call'), client: 'openai-sdk' }, { ...key('old-agent', 'call', true), client: 'codex' }];
    expect(spendersOf(withClient, undefined, undefined).map((r) => [r.name, r.kind])).toEqual([['sdk-agent', 'agent']]);
    expect(revokedOf(withClient).map((r) => [r.name, r.kind])).toEqual([['old-agent', 'agent']]);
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

  it("lists bobr's own callers apart, and every caller with a quota", () => {
    const withOwn = report([['checkout-web', 12.5, 400], ['evals', 0.4, 30]]);
    const rows = spendersOf(keys, withOwn, week, ['catalog', 'ops@example.com', 'checkout-web']);
    expect(rows.map((r) => [r.name, r.kind, r.month_usd, r.calls_7d])).toEqual([
      ['checkout-web', 'key', 12.5, 90],
      ['support-bot', 'agent', 0, 0],
      ['evals', 'bobr', 0.4, 0],
      ['ana@example.com', 'person', 0, 4],
      ['catalog', 'bobr', 0, 0],
      ['ops@example.com', 'person', 0, 0],
    ]);
  });

  it('cannot tell kinds without the key list', () => {
    expect(spendersOf(undefined, month, week).map((r) => [r.name, r.kind])).toEqual([
      ['checkout-web', undefined], ['ana@example.com', undefined], ['old-ingest', undefined],
    ]);
  });

  it('does not know the spend of a key folded into the others row', () => {
    const folded = report([['checkout-web', 12.5, 400], ['_other', 9, 70]]);
    expect(byCaller(folded, 'cost_usd').folded).toBe(true);
    expect(spendersOf(keys, folded, undefined).find((r) => r.name === 'support-bot')?.month_usd).toBeUndefined();
    // The others row is not a person, and neither is its empty key.
    expect(spendersOf(keys, folded, undefined).map((r) => r.name)).not.toContain('');
  });

  it('knows nothing without an answer', () => {
    expect(byCaller(undefined, 'cost_usd').of('checkout-web')).toBeUndefined();
    expect(byCaller(week, 'calls').of('checkout-web')).toBe(90);
    expect(spendersOf(keys, undefined, undefined).map((r) => [r.name, r.month_usd, r.calls_7d])).toEqual([
      ['checkout-web', undefined, undefined], ['support-bot', undefined, undefined],
    ]);
  });

  it('skips calls with no caller', () => {
    const odd = report([['', 2, 3], ['checkout-web', 0, 1]]);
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

  it('says which rows each tab lists, and names the same agents for Home as the Agents tab lists', () => {
    const all = [...keys, { ...key('sdk-agent', 'call'), client: 'openai-sdk' }, key('gone-agent', 'admin', true)];
    const rows = spendersOf(all, report([['ana@example.com', 3, 20], ['evals', 1, 2]]), undefined);
    const listed = (tab: 'agents' | 'keys' | 'people') => tabRows(tab, rows).map((r) => r.name);
    expect(listed('agents')).toEqual(['support-bot', 'sdk-agent']);
    expect(listed('keys')).toEqual(['checkout-web']);
    expect(listed('people')).toEqual(['ana@example.com', 'evals']);
    // Home asks with the keys alone: the live keys of kind agent, the rows the Agents tab lists.
    expect(agentKeys(all).map((k) => k.name)).toEqual(listed('agents'));
    expect(agentKeys(undefined)).toEqual([]);
    // A caller of no known kind (the key list was not read) is on no tab's list of kinds.
    expect(tabRows('agents', spendersOf(undefined, report([['support-bot', 1, 1]]), undefined))).toEqual([]);
  });
});
