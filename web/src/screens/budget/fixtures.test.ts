// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's budgets and their alerts agree: a budget or a quota past one of its alert marks has the line that says
// so, and one below them has none.
import { beforeEach, describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { type BudgetList, ticks } from '../budgets/budgets';
import type { BudgetAlertList } from './budget';

const DEMO: FixtureRoute[] = Object.values(import.meta.glob<{ fixtures?: FixtureRoute[] }>('../*/fixtures.ts', { eager: true }))
  .flatMap((m) => m.fixtures ?? []);

describe('the demo\'s budget alerts', () => {
  beforeEach(() => setTransport(fixtureTransport(DEMO)));

  it('has a line for each mark a budget with one bucket is past, a quota among them, and none for a mark ahead', async () => {
    const { budgets } = await api.get<BudgetList>('/admin/v1/budgets');
    const { alerts } = await api.get<BudgetAlertList>('/admin/v1/budget-alerts');
    const one = budgets.filter((b) => !b.spec.split_by?.length && b.state !== 'counting');
    expect(one.map((b) => b.name)).toContain('quota.caller.pr-reviewer');
    for (const b of one) {
      const mine = alerts.filter((a) => a.budget === b.name);
      const reached = mine.filter((a) => a.kind === 'threshold').map((a) => a.fraction).sort();
      expect(reached, b.name).toEqual(ticks(b.spec).filter((f) => b.spent >= f * b.limit).sort());
      expect(mine.some((a) => a.kind === 'exhausted'), b.name).toBe(b.spent >= b.limit);
      for (const a of mine) {
        expect(Date.parse(a.fired_at), b.name).toBeGreaterThanOrEqual(Date.parse(b.window_start));
        expect(Date.parse(a.fired_at), b.name).toBeLessThanOrEqual(Date.now());
      }
    }
  });
});
