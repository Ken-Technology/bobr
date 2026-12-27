// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { ApiError } from '../../api/client';
import type { ApiObject, SpendRow } from '../../api/types';
import { failing, isNotBuilt, overridesFor, type Pick, pickId, scopeText, since30, staleFrom, summarize, type TenantKeyItem, type TenantRow, tenantState } from './tenants';

function key(tenant: string, health?: TenantKeyItem['health']): TenantKeyItem {
  return {
    id: `tk_${tenant}`, project: 'demo', tenant, vendor: 'fake-k', hint: 'me-1', verified: 'ok', mode: 'fallback',
    created_at: '2026-11-01T00:00:00Z', created_by: 'ana@example.com', ...(health ? { health } : {}),
  };
}

function pick(p: Partial<Pick>): Pick {
  return { project: 'demo', model: 'small-1', set_at: '2026-11-01T00:00:00Z', set_by: 'ana@example.com', ...p };
}

function spendRow(k: string, cost: number, others = false): SpendRow {
  return {
    key: k, calls: cost * 10, cost_usd: cost, wasted_cost_usd: 0, unpriced_calls: 0, input_tokens: 0, cache_read_tokens: 0,
    cache_write_tokens: 0, cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0, errors: 0, ...(others ? { others } : {}),
  } as SpendRow;
}

function override(name: string, spec: Record<string, unknown>): ApiObject {
  return { project: 'demo', kind: 'override', name, version: 1, spec: spec as never, updated_at: '2026-11-01T00:00:00Z', updated_by: 'ana@example.com' };
}

describe('tenants: since30', () => {
  it('is 30 days back, in whole seconds', () => {
    expect(since30(new Date('2026-11-24T12:00:00.5Z'))).toBe('2026-10-25T12:00:00Z');
  });
});

describe('tenants: isNotBuilt', () => {
  it('tells a stub from a real error', () => {
    expect(isNotBuilt(new ApiError(404, 'not_found', 'GET /admin/v1/picks is not built yet'))).toBe(true);
    expect(isNotBuilt(new ApiError(404, 'not_found', 'tenant acme not found'))).toBe(false);
    expect(isNotBuilt(new ApiError(500, 'internal', 'GET /admin/v1/picks is not built yet'))).toBe(false);
    expect(isNotBuilt(new Error('GET /admin/v1/picks is not built yet'))).toBe(false);
  });
});

describe('tenants: failing', () => {
  it('is a last error with no successful call after it', () => {
    expect(failing(key('acme'))).toBe(false);
    expect(failing(key('acme', { last_error_at: '2026-11-20T10:00:00Z', last_error_kind: 'auth', calls_30d: 3 }))).toBe(true);
    expect(failing(key('acme', { last_error_at: '2026-11-20T10:00:00Z', last_ok_at: '2026-11-21T10:00:00Z', calls_30d: 3 }))).toBe(false);
    expect(failing(key('acme', { last_error_at: '2026-11-22T10:00:00Z', last_ok_at: '2026-11-21T10:00:00Z', calls_30d: 3 }))).toBe(true);
  });
});

describe('tenants: scopeText and pickId', () => {
  it('names the scope and keeps picks apart', () => {
    const op = pick({ operation: 'support.reply', tenant: 'acme', entity: 'e9' });
    const group = pick({ group: 'support', tenant: 'acme' });
    expect(scopeText(op)).toBe('operation support.reply, entity e9');
    expect(scopeText(group)).toBe('group support');
    expect(pickId(op)).toBe(['support.reply', '', 'acme', 'e9'].join('\u0000'));
    expect(pickId(group)).toBe(['', 'support', 'acme', ''].join('\u0000'));
    expect(pickId(pick({ operation: 'support.reply', tenant: 'acme', entity: 'e1' }))).not.toBe(pickId(op));
  });
});

describe('tenants: staleFrom', () => {
  const p = pick({ operation: 'support.reply', tenant: 't2', model: 'alt-1' });
  it('is stale only when the resolve reached the pick and serves another model', () => {
    expect(staleFrom(p, { picked: 'alt-1', model_name: 'small-1' })).toBe(true);
    expect(staleFrom(p, { picked: 'alt-1', model_name: 'alt-1' })).toBe(false);
    expect(staleFrom(p, { picked: '', model_name: 'small-1' })).toBeUndefined();
    expect(staleFrom(p, { model_name: 'small-1' })).toBeUndefined();
    expect(staleFrom(p, { picked: 'other-1', model_name: 'other-1' })).toBeUndefined();
  });
});

describe('tenants: overridesFor', () => {
  it('keeps the overrides of one tenant, by name', () => {
    const all = [
      override('z-acme', { tenant: 'acme', operation: 'support.reply' }),
      override('beta-1', { tenant: 'beta', group: 'support' }),
      override('a-acme', { tenant: 'acme', group: 'support' }),
      override('e9-only', { entity: 'e9', group: 'support' }),
    ];
    expect(overridesFor('acme', all).map((o) => o.name)).toEqual(['a-acme', 'z-acme']);
  });
});

describe('tenants: summarize', () => {
  const op = pick({ operation: 'support.reply', tenant: 't2', model: 'alt-1' });
  const group = pick({ group: 'support', tenant: 't2', model: 'alt-2' });
  const input = {
    spend: [spendRow('', 5), spendRow('acme', 3), spendRow('beta', 2), spendRow('', 1, true)],
    tenantPaid: [spendRow('acme', 2)],
    keys: [
      key('acme', { last_ok_at: '2026-11-23T10:00:00Z', calls_30d: 30 }),
      key('beta', { last_error_at: '2026-11-23T10:00:00Z', last_error_kind: 'auth', calls_30d: 4 }),
      key('gamma'),
    ],
    picks: [op, group, pick({ operation: 'support.reply', entity: 'e9' })],
    overrides: [
      override('beta-private', { tenant: 'beta', group: 'support', settings: { privacy: { zdr: true } } }),
      override('acme-low', { tenant: 'acme', group: 'support', settings: { thinking: 'low' } }),
    ],
    stale: new Map<string, boolean | undefined>([[pickId(op), true], [pickId(group), undefined]]),
  };

  it('builds one row per tenant, with the payer split, keys, picks and privacy', () => {
    expect(summarize(input)).toEqual([
      { tenant: 'acme', costUSD: 3, tenantUSD: 2, operatorUSD: 1, calls: 30, keys: 1, failingKeys: 0, picks: 0, stalePicks: 0, privacy: false },
      { tenant: 'beta', costUSD: 2, tenantUSD: 0, operatorUSD: 2, calls: 20, keys: 1, failingKeys: 1, picks: 0, stalePicks: 0, privacy: true },
      { tenant: 'gamma', costUSD: 0, tenantUSD: 0, operatorUSD: 0, calls: 0, keys: 1, failingKeys: 0, picks: 0, stalePicks: 0, privacy: false },
      { tenant: 't2', costUSD: 0, tenantUSD: 0, operatorUSD: 0, calls: 0, keys: 0, failingKeys: 0, picks: 2, stalePicks: 1, privacy: false },
    ]);
  });

  it('lists a tenant with a quota and nothing else', () => {
    const rows = summarize({ ...input, quotaTenants: ['tenant-9', 'acme'] });
    expect(rows.map((r) => r.tenant)).toEqual(['acme', 'beta', 'gamma', 't2', 'tenant-9']);
    expect(rows.find((r) => r.tenant === 'tenant-9')).toMatchObject({ costUSD: 0, calls: 0, keys: 0, picks: 0 });
  });

  it('leaves the money out when spend could not be read', () => {
    const rows = summarize({ ...input, spend: undefined, tenantPaid: undefined });
    expect(rows.map((r) => r.tenant)).toEqual(['acme', 'beta', 'gamma', 't2']);
    for (const r of rows) {
      expect(r.costUSD).toBeUndefined();
      expect(r.tenantUSD).toBeUndefined();
      expect(r.operatorUSD).toBeUndefined();
      expect(r.calls).toBeUndefined();
    }
  });

  it('keeps the total and leaves the split out when only the tenant-paid read failed', () => {
    const acme = summarize({ ...input, tenantPaid: undefined })[0];
    expect(acme).toMatchObject({ tenant: 'acme', costUSD: 3 });
    expect(acme.tenantUSD).toBeUndefined();
    expect(acme.operatorUSD).toBeUndefined();
  });
});

describe('tenantState', () => {
  const row = (r: Partial<TenantRow> = {}): TenantRow => ({ tenant: 'acme', calls: 60, costUSD: 3, keys: 1, failingKeys: 0, picks: 2, stalePicks: 0, privacy: false, ...r });
  const quota = (share: number, at_limit: 'block' | 'alert' | 'switch') => ({ share, at_limit });

  it('names the worst thing about a tenant: a quota that blocks, a failing key, a spent quota, a stale pick', () => {
    const all = row({ failingKeys: 2, stalePicks: 1 });
    expect(tenantState(all, quota(1.2, 'block'))).toEqual({ state: 'blocked', tone: 'fail', label: 'Blocked: its quota is used up' });
    expect(tenantState(all, quota(1.2, 'alert'))).toEqual({ state: 'failing', tone: 'fail', label: '2 keys failing' });
    expect(tenantState(row({ failingKeys: 1 }))).toMatchObject({ state: 'failing', label: '1 key failing' });
    expect(tenantState(row({ stalePicks: 1 }), quota(1, 'switch'))).toEqual({ state: 'over', tone: 'warn', label: 'Over its quota' });
    expect(tenantState(row({ stalePicks: 1 }), quota(0.4, 'block'))).toEqual({ state: 'stale', tone: 'warn', label: '1 stale pick' });
    expect(tenantState(row({ stalePicks: 3 }))).toMatchObject({ label: '3 stale picks' });
  });

  it('is active with calls in the last 30 days, idle with none, and says nothing when the calls could not be read', () => {
    expect(tenantState(row())).toEqual({ state: 'active', tone: 'ok', label: 'Active: 60 calls in 30 days' });
    expect(tenantState(row({ calls: 1 }))).toMatchObject({ label: 'Active: 1 call in 30 days' });
    expect(tenantState(row({ calls: 0 }))).toEqual({ state: 'idle', tone: 'none', label: 'Idle: no calls in 30 days' });
    expect(tenantState(row({ calls: undefined }))).toEqual({ state: 'idle', tone: 'none', label: 'No status' });
  });
});
