// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api, setTransport } from '../../api/client';
import type { SpendReport } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import { fixtures } from './fixtures';

const since = '2026-12-01T00:00:00Z';
const read = (q: Record<string, string>) => api.get<SpendReport>('/admin/v1/spend', { since, ...q });
const sum = (r: SpendReport) => r.rows.reduce((s, row) => s + row.cost_usd, 0);

describe('the demo spend by caller', () => {
  // The demo's ledger is a function of the time: a fixed clock gives every run the same calls. The month so far
  // holds the days the person called in, before her quota stopped her.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-15T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('splits the same spend by the key or person that made each call', async () => {
    setTransport(fixtureTransport(fixtures));
    const byCaller = await read({ by: 'caller' });
    const byGroup = await read({ by: 'group' });
    // The calls ingest took in from an app's own spans name no caller.
    expect(byCaller.rows.map((r) => r.key).sort()).toEqual(['', 'ana@example.com', 'bo@example.com', 'checkout-web', 'dee@example.com', 'ide-assist',
      'ops-agent', 'pr-reviewer', 'shop-search', 'support-bot', 'triage-agent']);
    expect(sum(byCaller)).toBeCloseTo(sum(byGroup), 6);
    // support.reply's calls are checkout-web's.
    const reply = (await read({ by: 'operation' })).rows.find((r) => r.key === 'support.reply')!.cost_usd;
    expect((await read({ by: 'operation', caller: 'checkout-web' })).rows.find((r) => r.key === 'support.reply')!.cost_usd).toBeCloseTo(reply, 6);
  });

  it('filters to one caller', async () => {
    setTransport(fixtureTransport(fixtures));
    const one = await read({ by: 'operation', caller: 'support-bot' });
    expect(one.rows.map((r) => r.key).sort()).toEqual(['agents.plan', 'search.embed', 'search.rerank', 'support.draft']);
    expect((await read({ by: 'operation', caller: 'ana@example.com' })).rows.map((r) => r.key)).toEqual(['agents.plan']);
  });

  it('splits the whole spend among the callers, and a caller nobody is answers nothing', async () => {
    setTransport(fixtureTransport(fixtures));
    const groups = await read({ by: 'group' });
    // The ingested calls, of no caller, are the group unsorted.
    let parts = groups.rows.find((r) => r.key === 'unsorted')!.cost_usd;
    const callers = (await read({ by: 'caller' })).rows.map((r) => r.key).filter(Boolean);
    expect(callers).toContain('pr-reviewer');
    for (const caller of callers) parts += sum(await read({ by: 'group', caller }));
    expect(parts).toBeCloseTo(sum(groups), 6);
    expect((await read({ by: 'group', caller: 'nobody' })).rows).toEqual([]);
  });

  it('answers every other dimension as before, and still refuses one it does not know', async () => {
    setTransport(fixtureTransport(fixtures));
    const byGroup = await read({ by: 'group' });
    for (const by of ['operation', 'model', 'vendor', 'tenant', 'payer', 'variant']) {
      const r = await read({ by });
      expect(sum(r)).toBeCloseTo(sum(byGroup), 6);
      // The caller of an operation is a dimension of its own, never a field of another dimension's rows.
      expect(r.rows.every((row) => !('caller' in row))).toBe(true);
    }
    expect(byGroup.rows.map((r) => r.key).sort()).toEqual(['agents', 'search', 'support', 'unsorted']);
    await expect(read({ by: 'status' })).rejects.toMatchObject({ status: 400 });
  });
});
