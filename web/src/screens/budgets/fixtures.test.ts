// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import type { ApiObject } from '../../api/types';
import type { BudgetList } from './budgets';
import { fixtureTransport } from '../../fixtures/transport';
import { budgetFixtures } from './fixtures';

describe('budget rename (fixture)', () => {
  it('renames in place, keeps the spend, and refuses as the server does', async () => {
    setTransport(fixtureTransport(budgetFixtures()));
    const rename = (name: string, to: string, dryRun = false) => api.send<{ changes: { name: string; renamed_from?: string }[] }>(
      'POST', `/admin/v1/objects/budget/${encodeURIComponent(name)}/rename`, { to }, { dryRun });
    const dry = await rename('fake-a-monthly', 'fake-a-cap', true);
    expect(dry.changes[0]).toMatchObject({ name: 'fake-a-cap', renamed_from: 'fake-a-monthly' });
    expect((await api.get<BudgetList>('/admin/v1/budgets')).budgets.some((b) => b.name === 'fake-a-monthly')).toBe(true);
    await rename('fake-a-monthly', 'fake-a-cap');
    const after = (await api.get<BudgetList>('/admin/v1/budgets')).budgets.find((b) => b.name === 'fake-a-cap')!;
    expect(after.spent).toBe(4.1);
    await expect(rename('gone', 'x')).rejects.toMatchObject({ status: 404, message: 'budget gone does not exist' });
    await expect(rename('watch', 'fc')).rejects.toMatchObject({ status: 409, message: 'budget fc already exists' });
    await expect(rename('watch', 'watch')).rejects.toMatchObject({ status: 400, message: 'budget watch is already named watch' });
    await expect(rename('watch', 'quota.caller.ci-bot')).rejects.toMatchObject({ status: 400, message: 'budget names that start with "quota." are kept for quotas; pick another name' });
  });
});

describe('budget objects (fixture)', () => {
  it('lists the stored budgets by name, the list the command palette reads to find one', async () => {
    setTransport(fixtureTransport(budgetFixtures()));
    const objects = await api.get<ApiObject[]>('/admin/v1/objects/budget');
    const listed = (await api.get<BudgetList>('/admin/v1/budgets')).budgets.map((b) => b.name);
    expect(objects.map((o) => o.name)).toEqual(listed);
    expect(objects.map((o) => o.name)).toContain('fc');
    expect(objects.every((o) => o.kind === 'budget' && o.version > 0)).toBe(true);
    // Each is the object its own address answers.
    expect(objects.find((o) => o.name === 'fc')).toEqual(await api.get<ApiObject>('/admin/v1/objects/budget/fc'));
  });
});
