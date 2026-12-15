// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import type { SpendReport } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import { fixtures } from './fixtures';

const since = new Date(Date.now() - 3 * 86_400_000).toISOString();
const read = (q: Record<string, string>) => api.get<SpendReport>('/admin/v1/spend', { since, ...q });
const sum = (r: SpendReport) => r.rows.reduce((s, row) => s + row.cost_usd, 0);

describe('the demo spend by caller', () => {
  it('splits the same spend by the key or person that made each call', async () => {
    setTransport(fixtureTransport(fixtures));
    const byCaller = await read({ by: 'caller' });
    const byGroup = await read({ by: 'group' });
    expect(byCaller.rows.map((r) => r.key).sort()).toEqual(['ana@example.com', 'checkout-web', 'support-bot']);
    expect(sum(byCaller)).toBeCloseTo(sum(byGroup), 6);
    // support's calls are checkout-web's, agents' are support-bot's.
    const support = byGroup.rows.find((r) => r.key === 'support')!.cost_usd;
    expect(byCaller.rows.find((r) => r.key === 'checkout-web')!.cost_usd).toBeCloseTo(support, 6);
  });

  it('filters to one caller', async () => {
    setTransport(fixtureTransport(fixtures));
    const one = await read({ by: 'operation', caller: 'support-bot' });
    expect(one.rows.map((r) => r.key)).toEqual(['agents.plan']);
  });
});
