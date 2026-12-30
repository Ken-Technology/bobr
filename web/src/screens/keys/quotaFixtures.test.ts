// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { type ApiError, api, setTransport } from '../../api/client';
import type { APIKey, ChangeSetResult, QuotaList, QuotaSetResult } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { fixtureTransport } from '../../fixtures/transport';
import { budgetFixtures } from '../budgets/fixtures';
import { operatorSpend } from '../spend/fixtures';
import { keyFixtures } from './fixtures';
import { newQuotaStore, quotaBudgetName, quotaFixtures } from './quotaFixtures';

const put = (body: unknown, o: { dryRun?: boolean; reason?: string } = {}) => api.send<QuotaSetResult>('PUT', '/admin/v1/quotas', body, o);
const list = async () => (await api.get<QuotaList>('/admin/v1/quotas')).quotas;
const MONTH = new Date('2026-12-01T00:00:00Z');

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(new Date('2026-12-15T12:00:00Z'));
});
afterEach(() => vi.useRealTimers());

describe('the demo quota routes', () => {
  it('name budgets as the server does', () => {
    expect(quotaBudgetName('caller', 'ci-bot')).toBe('quota.caller.ci-bot');
    expect(quotaBudgetName('tenant', 't-acme')).toBe('quota.tenant.t-acme');
    expect(quotaBudgetName('caller', 'ana@example.com')).toMatch(/^quota\.caller\.ana-example-com\.[0-9a-f]{8}$/);
    expect(quotaBudgetName('caller', 'ci_bot')).not.toBe(quotaBudgetName('caller', 'ci.bot'));
    expect(quotaBudgetName('caller', '@@')).toMatch(/^quota\.caller\.[0-9a-f]{8}$/);
  });

  it('list the seeds with what each spent this month, on calls the operator paid', async () => {
    setTransport(fixtureTransport(quotaFixtures(true, true)));
    const all = await list();
    // Two agents' limits follow what each has spent, so one is near its quota and one over it on any day.
    const follows = ['pr-reviewer', 'ide-assist'];
    const qs = all.filter((q) => !follows.includes(q.caller ?? ''));
    expect(qs.map((q) => [q.budget, q.limit_usd, q.at_limit])).toEqual([
      [quotaBudgetName('caller', 'ana@example.com'), 5, 'block'], ['quota.caller.checkout-web', 8000, 'block'], ['quota.caller.evals', 50, 'alert'],
      ['quota.caller.support-bot', 3000, 'switch'], ['quota.tenant.tenant-7', 2000, 'alert'], ['quota.tenant.tenant-9', 500, 'block'],
    ]);
    const [near, over] = follows.map((name) => all.find((q) => q.caller === name)!);
    expect([near.at_limit, over.at_limit]).toEqual(['block', 'alert']);
    expect(near.spent_usd).toBeCloseTo(operatorSpend('caller', 'pr-reviewer', MONTH), 6);
    expect(near.share).toBeGreaterThan(0.8);
    expect(near.share).toBeLessThan(1);
    expect(over.share).toBeGreaterThan(1);
    expect(over.share).toBeLessThan(1.25);
    // Each limit is written to two digits, as a person would.
    for (const q of [near, over]) expect(Number(q.limit_usd.toPrecision(2))).toBe(q.limit_usd);
    // A test of a screen, which reads no ledger, has neither: a limit that follows spend needs the spend.
    expect([...newQuotaStore().keys()].filter((name) => /pr-reviewer|ide-assist/.test(name))).toEqual([]);
    const web = qs.find((q) => q.caller === 'checkout-web')!;
    expect(web.spent_usd).toBeCloseTo(operatorSpend('caller', 'checkout-web', MONTH), 6);
    expect(web.share).toBeCloseTo(web.spent_usd / 8000, 9);
    expect(qs.find((q) => q.caller === 'support-bot')!.switch_to).toBe('small-1');
    // A person a small quota stopped at the call that used it up, and bobr's own eval caller and a tenant with no calls.
    expect(qs.find((q) => q.caller === 'ana@example.com')!.share).toBeGreaterThanOrEqual(1);
    expect(qs.find((q) => q.caller === 'ana@example.com')!.share).toBeLessThan(1.05);
    expect(qs.find((q) => q.caller === 'evals')).toMatchObject({ window: 'day', spent_usd: 0 });
    expect(qs.find((q) => q.tenant === 'tenant-9')).toMatchObject({ spent_usd: 0, share: 0 });
  });

  it("spend at a steady invented pace in a screen's test, where a new quota can be one its caller is past", async () => {
    setTransport(fixtureTransport(quotaFixtures()));
    const qs = await list();
    // 14 and a half days of the month at $90 a day, and half a day at nothing.
    expect(qs.find((q) => q.caller === 'checkout-web')).toMatchObject({ spent_usd: 1305, share: 1305 / 8000 });
    expect(qs.find((q) => q.caller === 'ana@example.com')!.spent_usd).toBe(870);
    expect(qs.find((q) => q.caller === 'evals')).toMatchObject({ window: 'day', spent_usd: 0 });
  });

  it('write one set for many, nothing on a dry run, and leave a quota already as asked', async () => {
    setTransport(fixtureTransport(quotaFixtures()));
    const body = { callers: ['checkout-web', 'ana@example.com'], tenants: ['tenant-7'], limit_usd: 2000, window: 'month', at_limit: 'alert' };
    const dry = await put(body, { dryRun: true });
    expect(dry.change_set).toMatchObject({ id: 0, title: 'Set quota for 2 callers and 1 tenant', size: 2 });
    expect(dry.changes.map((c) => [c.kind, c.name, c.id])).toEqual([
      ['budget', 'quota.caller.checkout-web', 0], ['budget', quotaBudgetName('caller', 'ana@example.com'), 0],
    ]);
    expect(dry.quotas).toHaveLength(3);
    expect((await list()).find((q) => q.caller === 'checkout-web')!.at_limit).toBe('block');

    const res = await put(body, { reason: 'month end' });
    expect(res.change_set!.id).toBeGreaterThan(0);
    expect(res.change_set!.note).toBe('month end');
    expect(res.changes.map((c) => c.change_set)).toEqual([res.change_set!.id, res.change_set!.id]);
    expect(res.changes[0].after).toMatchObject({ match: { caller: ['checkout-web'] }, limit: 2000, mode: 'observe' });
    expect((await list()).find((q) => q.caller === 'ana@example.com')).toMatchObject({ limit_usd: 2000, at_limit: 'alert', alert_at: 0.8 });
  });

  it('undo a set of quotas in one step', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...quotaFixtures()]));
    const res = await put({ callers: ['checkout-web', 'ops@example.com'], limit_usd: 500, window: 'day', at_limit: 'block' });
    const undo = await api.send<ChangeSetResult>('POST', `/admin/v1/change-sets/${res.change_set!.id}/revert`, undefined, { reason: 'too low' });
    expect(undo.change_set).toMatchObject({ title: 'Undo: Set quota for 2 callers', size: 2 });
    const qs = await list();
    expect(qs.find((q) => q.caller === 'checkout-web')).toMatchObject({ limit_usd: 8000, window: 'month' });
    expect(qs.find((q) => q.caller === 'ops@example.com')).toBeUndefined();
  });

  it('leave every other budget of a change set to the Budgets screen', async () => {
    // The Budgets screen's store takes the budget kind first, as in the demo, then the quotas wrap it.
    const budgets = budgetFixtures();
    setTransport(fixtureTransport([...changeSetFixtures, ...quotaFixtures(), ...budgets]));
    const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', {
      writes: [{ kind: 'budget', name: 'fake-a-monthly', expected_version: 3, patch: { limit: 7 } }],
    }, { reason: 'r' });
    expect(res.changes.map((c) => [c.name, c.version])).toEqual([['fake-a-monthly', 4]]);
    const object = await api.get<{ version: number; spec: { limit: number } }>('/admin/v1/objects/budget/fake-a-monthly');
    expect(object).toMatchObject({ version: 4, spec: { limit: 7 } });
    expect((await list()).map((q) => q.budget)).not.toContain('fake-a-monthly');
  });

  it('refuse what the server refuses', async () => {
    setTransport(fixtureTransport(quotaFixtures()));
    const refused = (body: unknown) => put(body).catch((e: unknown) => e as ApiError);
    const ok = { callers: ['ci-bot'], limit_usd: 5, window: 'month', at_limit: 'block' };
    expect(await refused({ ...ok, callers: [] })).toMatchObject({ status: 400, message: 'name at least one caller or tenant' });
    expect(await refused({ ...ok, callers: ['ci-bot', 'ci-bot'] })).toMatchObject({ message: 'caller "ci-bot" is named twice' });
    expect(await refused({ ...ok, callers: ['a,b'] })).toMatchObject({ message: 'caller "a,b" must be at most 128 printable characters with no comma' });
    expect(await refused({ ...ok, limit_usd: 0 })).toMatchObject({ message: 'limit_usd must be a number above 0' });
    expect(await refused({ ...ok, window: 'week' })).toMatchObject({ message: 'window must be day or month, not "week"' });
    expect(await refused({ ...ok, alert_at: 1 })).toMatchObject({ message: 'alert_at must be above 0 and below 1' });
    expect(await refused({ ...ok, at_limit: 'stop' })).toMatchObject({ message: 'at_limit must be block, switch or alert, not "stop"' });
    expect(await refused({ ...ok, at_limit: 'switch' })).toMatchObject({ message: 'switch_to is required when at_limit is switch' });
    expect(await refused({ ...ok, switch_to: 'small-1' })).toMatchObject({ message: 'switch_to goes only with at_limit switch' });
  });

  it('move a key quota when the key is renamed', async () => {
    setTransport(fixtureTransport(keyFixtures()));
    const web = (await api.get<APIKey[]>('/admin/v1/keys')).find((k) => k.name === 'checkout-web')!;
    await api.send('POST', `/admin/v1/keys/${web.id}/rename`, { to: 'checkout-app' }, { reason: 'r' });
    const qs = await list();
    expect(qs.map((q) => q.budget)).toContain('quota.caller.checkout-app');
    expect(qs.map((q) => q.budget)).not.toContain('quota.caller.checkout-web');
    // The renamed key's calls still count: spend follows the rename.
    expect(qs.find((q) => q.caller === 'checkout-app')!.spent_usd).toBeGreaterThan(0);
  });
});
