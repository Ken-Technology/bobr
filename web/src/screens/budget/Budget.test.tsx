// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { dateShort } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { ticks } from '../budgets/budgets';
import { budgetFixtures } from '../budgets/fixtures';
import { budgetAlerts, budgetDetailFixtures, budgetDetails } from './fixtures';
import * as detail from './index';

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

// routesAt answers the detail and, behind it, the list's routes (the drawer reads the stored budget).
function routesAt(now = new Date()): FixtureRoute[] {
  const list = budgetFixtures(now);
  return [...budgetDetailFixtures(now, list), ...list];
}

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const notBuilt = (method: string, path: string | RegExp, what: string): FixtureRoute => ({
  method, path, reply: () => ({ status: 404, body: { error: { code: 'not_found', message: `${what} is not built yet` } } }),
});

const bucketGets = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/budgets/tenant-cap');
const bucketLinks = () => within(screen.getByRole('table', { name: 'Buckets' })).getAllByRole('row').slice(1)
  .map((r) => within(r).getByRole('link').textContent);
const card = (title: string) => screen.getByRole('heading', { name: title }).closest('.card') as HTMLElement;

describe('budget detail screen', () => {
  it('registers #/budget under the Budgets entry, with no entry of its own', () => {
    expect(detail.screens.map((s) => [s.path, s.nav])).toEqual([['budget', 'budgets']]);
    expect('nav' in detail).toBe(false);
  });

  it('shows the scope, limit, window and reset time', async () => {
    const now = new Date();
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt(now) });
    expect(await screen.findByText('Limit $5.00 per month')).toBeTruthy();
    expect(await screen.findByText(/^Dollars of trusted attempts with vendor fake-a, month of \w+ \d{4}, UTC$/)).toBeTruthy();
    expect(screen.getByText('Window: month, UTC')).toBeTruthy();
    const resets = new Date(budgetDetails(now).get('fake-a-monthly')!.status.resets_at!);
    expect(screen.getByText(`Resets ${MONTHS[resets.getUTCMonth()]} 1, 00:00 UTC`)).toBeTruthy();
    expect(screen.getByText('82% of $5.00 used')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'fake-a-monthly' })).toBeTruthy();
    expect(screen.getByText('soft')).toBeTruthy();
    expect(screen.getByText('alert')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Budgets', current: false }).getAttribute('href')).toBe('#/budgets');
    const current = [...document.querySelectorAll('a[aria-current="page"]')];
    expect(current.length).toBeGreaterThan(0);
    expect(current.every((a) => a.getAttribute('href') === '#/budgets' && a.textContent === 'Budgets')).toBe(true);
    expect(screen.queryByText(/^When spent/)).toBeNull();

    cleanup();
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt(now) });
    expect(await screen.findByText('When spent, calls run on tiny-1')).toBeTruthy();
    expect(screen.getByText('Limit $3.00 per bucket')).toBeTruthy();
    expect(screen.getByText('hard')).toBeTruthy();

    cleanup();
    renderWithApp({ hash: '#/budget/fc', routes: routesAt(now) });
    const starts = budgetDetails(now).get('fc')!.status.spec.starts_at!;
    expect(await screen.findByText(`Window: total since ${dateShort(starts)}`)).toBeTruthy();
    expect(screen.getByText('Limit $500.00 in total')).toBeTruthy();
    expect(screen.queryByText(/^Resets/)).toBeNull();
  });

  it('draws the burn chart with the forecast', async () => {
    const now = new Date();
    const { calls } = renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt(now) });
    const out = budgetDetails(now).get('fake-a-monthly')!.status.forecast!.runs_out_at!;
    const chart = await screen.findByRole('img', { name: /^Spend \$4\.10 of \$5\.00 so far this month/ });
    expect(chart.getAttribute('aria-label')).toBe(`Spend $4.10 of $5.00 so far this month; at this rate the limit is reached on ${dateShort(out)}.`);
    expect(chart.querySelectorAll('path.g-burn')).toHaveLength(1);
    expect(chart.querySelectorAll('path[stroke-dasharray]')).toHaveLength(1);
    expect(chart.querySelectorAll('path:not([stroke-dasharray]):not(.g-area)')).toHaveLength(1);
    expect(chart.querySelector('.g-limit-t')?.textContent).toBe('limit');
    // The preview asks with the budget's own spec, and its days and crossing time join the line.
    await waitFor(() => expect(chart.querySelector('path.g-burn')!.getAttribute('d')!.split('L').length).toBeGreaterThan(2));
    const preview = calls.find((c) => c.method === 'POST' && c.path === '/admin/v1/budget-preview')!;
    expect(JSON.parse(preview.body!)).toMatchObject({ match: { vendor: ['fake-a'] }, limit: 5 });
  });

  it('lists buckets by used share, searches and pages', async () => {
    const { calls, user } = renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt() });
    await screen.findByRole('table', { name: 'Buckets' });
    expect(bucketLinks()).toEqual(['tenant=t-new', 'tenant=t-sw', 'tenant=t-big']);
    expect(screen.getByText('Showing', { exact: false }).textContent).toBe('Showing tenant=t-big, the bucket closest to running out.');

    const search = screen.getByLabelText('Search buckets');
    await user.type(search, 't-new');
    expect(bucketLinks()).toEqual(['tenant=t-new']);

    await user.clear(search);
    await user.type(search, 't-zzz{Enter}');
    expect(await screen.findByText('No spend in tenant=t-zzz this window')).toBeTruthy();
    expect(bucketGets(calls).some((c) => c.query.get('bucket') === 'tenant=t-zzz')).toBe(true);

    await user.clear(search);
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(bucketLinks()).toHaveLength(5));
    expect(bucketGets(calls).some((c) => c.query.get('cursor') === 'after-3')).toBe(true);
    expect(bucketLinks()).toEqual(['tenant=t-new', 'tenant=t-sw', 'tenant=t-big', 'tenant=t-a', 'tenant=t-b']);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();

    await user.click(screen.getByRole('link', { name: 'tenant=t-a' }));
    expect(location.hash).toBe('#/budget/tenant-cap?bucket=tenant%3Dt-a');
    expect(await screen.findByText('Show all buckets')).toBeTruthy();
    await waitFor(() => expect(bucketGets(calls).some((c) => c.query.get('bucket') === 'tenant=t-a')).toBe(true));
    expect(await screen.findByRole('img', { name: /^Spend \$0\.9000 of \$3\.00 in bucket tenant=t-a so far this month/ })).toBeTruthy();
  });

  it('shows the alert timeline with delivery state', async () => {
    const now = new Date();
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt(now) });
    const timeline = await screen.findByRole('list', { name: 'Alert timeline' });
    expect(within(timeline).getByText('Reached 80%')).toBeTruthy();
    expect(within(timeline).getByText(/^Delivered /)).toBeTruthy();
    expect(within(timeline).getByText('$4.00 of $5.00')).toBeTruthy();

    cleanup();
    renderWithApp({ hash: '#/budget/watch', routes: routesAt(now) });
    const watch = await screen.findByRole('list', { name: 'Alert timeline' });
    expect(within(watch).getByText('Spent')).toBeTruthy();
    expect(within(watch).getByText('channel hook does not exist')).toBeTruthy();
    expect(within(watch).getByText('observe')).toBeTruthy();

    cleanup();
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt(now) });
    const cap = await screen.findByRole('list', { name: 'Alert timeline' });
    expect(within(cap).getByText('Switched: calls run on tiny-1')).toBeTruthy();
    expect(within(cap).getByText('Blocked a call')).toBeTruthy();
    expect(within(cap).getAllByText('tenant=t-new').length).toBeGreaterThan(0);

    cleanup();
    renderWithApp({ hash: '#/budget/fc', routes: routesAt(now) });
    const fc = await screen.findByRole('list', { name: 'Alert timeline' });
    const out = budgetDetails(now).get('fc')!.status.forecast!.runs_out_at!;
    expect(within(fc).getByText(`Forecast: runs out on ${dateShort(out)}`)).toBeTruthy();
    expect(within(fc).queryByText(/^Reached /)).toBeNull(); // 60% used, its lines are at 70% and 90%
    await waitFor(() => expect(within(fc).getAllByText('Kept, no channel named')).toHaveLength(1));
  });

  it('fires a demo threshold alert only on one of its budget alert lines, once crossed', () => {
    const now = new Date();
    const details = budgetDetails(now);
    for (const a of budgetAlerts(now, details).filter((x) => x.kind === 'threshold')) {
      expect(ticks(details.get(a.budget)!.status.spec), a.budget).toContain(a.fraction);
      expect(a.spent, a.budget).toBeGreaterThanOrEqual(a.fraction * a.limit);
    }
  });

  it('shows explain with no drift and copies the SQL', async () => {
    const now = new Date();
    const { user } = renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt(now) });
    expect(await screen.findByText('No drift')).toBeTruthy();
    const explain = card('Explain');
    expect(within(explain).getByText('Counter').nextElementSibling?.textContent).toBe('$4.10');
    expect(within(explain).getByText('Ledger sum').nextElementSibling?.textContent).toBe('$4.10');
    expect(within(explain).getByText('Anyone with read access to the database can run this query.')).toBeTruthy();
    const sql = budgetDetails(now).get('fake-a-monthly')!.explain.sql;
    expect(explain.querySelector('pre.mono')?.textContent).toBe(sql);

    // user-event puts its own clipboard on navigator; watch its writeText.
    const write = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue(undefined);
    await user.click(within(explain).getByRole('button', { name: 'Copy SQL' }));
    expect(write).toHaveBeenCalledWith(sql);
    expect(await within(explain).findByText('Copied')).toBeTruthy();

    // A clipboard that refuses: the SQL is selected instead.
    write.mockRejectedValue(new Error('denied'));
    await user.click(within(explain).getByRole('button', { name: 'Copy SQL' }));
    expect(await within(explain).findByText('Selected: copy it with your keyboard')).toBeTruthy();
    expect(window.getSelection()?.rangeCount).toBe(1);

    cleanup();
    renderWithApp({ hash: '#/budget/fc', routes: routesAt(now) });
    expect(await screen.findByText('Drift $0.5000: the daily check recounts it')).toBeTruthy();
    expect(screen.queryByText('No drift')).toBeNull();
  });

  it('shows the bounds for a hard budget only', async () => {
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt() });
    expect(await screen.findByText('Can go over by about $0.1200 (tries in flight: 4)')).toBeTruthy();
    expect(screen.getByText("Can refuse up to $0.3000 early (other processes' unused leases)")).toBeTruthy();

    cleanup();
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt() });
    await screen.findByText('Limit $5.00 per month');
    expect(screen.queryByRole('heading', { name: 'Bounds' })).toBeNull();
    expect(screen.queryByText(/^Can go over/)).toBeNull();
  });

  it('shows the untrusted spend, muted when it is 0', async () => {
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt() });
    const line = await screen.findByText('$0.2000 in rows other apps posted. They never count toward this budget.');
    expect(line.className).toBe('bdt-line');

    cleanup();
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt() });
    const zero = await screen.findByText('$0.00 in rows other apps posted. They never count toward this budget.');
    expect(zero.className).toBe('bdt-line muted');

    cleanup();
    renderWithApp({ hash: '#/budget/metered-op', routes: routesAt() });
    await screen.findByText('Limit 7 calls per month');
    expect(screen.queryByRole('heading', { name: 'Untrusted spend' })).toBeNull();
  });

  it('leaves out what is not built yet', async () => {
    renderWithApp({
      hash: '#/budget/fake-a-monthly',
      routes: [
        notBuilt('GET', /^\/admin\/v1\/budgets\/[^/]+\/explain$/, 'GET /admin/v1/budgets/{name}/explain'),
        notBuilt('GET', '/admin/v1/budget-alerts', 'GET /admin/v1/budget-alerts'),
        notBuilt('POST', '/admin/v1/budget-preview', 'POST /admin/v1/budget-preview'),
        ...routesAt(),
      ],
    });
    expect(await screen.findByText('Explain is not available yet')).toBeTruthy();
    expect(await screen.findByText('Alerts are not available yet')).toBeTruthy();
    expect(await screen.findByText(/^The daily burn is not available yet/)).toBeTruthy();
    expect(screen.getByText('Limit $5.00 per month')).toBeTruthy();
    // The sentence falls back to the scope and window in words.
    expect(screen.getByText('Counts vendor fake-a, each month')).toBeTruthy();
    const chart = screen.getByRole('img', { name: /^Spend \$4\.10 of \$5\.00/ });
    expect(chart.querySelector('path.g-burn')!.getAttribute('d')!.split('L')).toHaveLength(2);
  });

  it('shows a failed section with a retry and keeps the rest', async () => {
    let fail = true;
    const { user } = renderWithApp({
      hash: '#/budget/fake-a-monthly',
      routes: [
        {
          method: 'GET', path: '/admin/v1/budget-alerts',
          reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the alerts did not load' } } } : { body: { alerts: [], next_before: 0 } }),
        },
        ...routesAt(),
      ],
    });
    expect(await screen.findByText('the alerts did not load')).toBeTruthy();
    expect(await screen.findByText('No drift')).toBeTruthy();
    fail = false;
    await user.click(within(card('Alerts')).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('No alerts yet.')).toBeTruthy();
  });

  it('says when the budget does not exist', async () => {
    renderWithApp({ hash: '#/budget/nope', routes: routesAt() });
    expect(await screen.findByText('No budget named nope')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All budgets' }).getAttribute('href')).toBe('#/budgets');
    expect(screen.queryByRole('heading', { name: 'Alerts' })).toBeNull();
  });

  it('edits from the detail for an admin only', async () => {
    const { user } = renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt() });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    expect(await screen.findByRole('complementary', { name: 'Edit budget fake-a-monthly' })).toBeTruthy();

    cleanup();
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: [signedInAs('read'), ...routesAt()] });
    expect(await screen.findByText('Limit $5.00 per month')).toBeTruthy();
    expect(await screen.findByText('No drift')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
  });
});
