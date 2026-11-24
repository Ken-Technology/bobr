// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';

function row(key: string, day: string, cost_usd: number, calls = 10) {
  return { key, day, calls, cost_usd, input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0,
    cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0, errors: 0 };
}

// ROWS[by][month], the month being the first 7 characters of since.
const ROWS: Record<string, Record<string, ReturnType<typeof row>[]>> = {
  group: {
    '2026-11': [row('search', '2026-11-01', 50), row('support', '2026-11-01', 100), row('support', '2026-11-22', 200), row('search', '2026-11-23', 150)],
    '2026-10': [row('support', '2026-10-01', 150), row('search', '2026-10-20', 80), row('support', '2026-10-30', 300)],
  },
  operation: {
    '2026-11': [row('search.embed', '2026-11-01', 200), row('support.reply', '2026-11-01', 300)],
    '2026-10': [],
  },
};

const spend: FixtureRoute = {
  method: 'GET',
  path: '/admin/v1/spend',
  reply: (req) => ({ body: { rows: ROWS[req.query.get('by') ?? 'group']?.[req.query.get('since')!.slice(0, 7)] ?? [] } }),
};

describe('spend', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-23T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('shows the month against the same days of last month, split by group', async () => {
    const { calls } = renderWithApp({ routes: [spend], hash: '#/spend' });

    expect(await screen.findByText('$500.00')).toBeTruthy();                // spent this month
    expect(screen.getByText('+117.4%')).toBeTruthy();                      // 500 against 230
    expect(screen.getByText(/against \$230\.00 by Oct 23/)).toBeTruthy();  // October's days 1 to 23
    expect(screen.getByText('$666.67')).toBeTruthy();                       // projected: 500 / (22.5 / 30)
    expect(screen.getByText(/October closed at \$530\.00/)).toBeTruthy();

    const nov = calls.find((c) => c.path === '/admin/v1/spend' && c.query.get('since') === '2026-11-01T00:00:00Z');
    expect(nov?.query.get('until')).toBe('2026-12-01T00:00:00Z');
    expect(nov?.query.get('interval')).toBe('day');
    expect(nov?.query.get('by')).toBe('group');
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('since') === '2026-10-01T00:00:00Z')).toBe(true);

    const support = screen.getByRole('button', { name: 'support' }).closest('.tr')!;
    const search = screen.getByRole('button', { name: 'search' }).closest('.tr')!;
    expect(support.textContent).toContain('$300.00');
    expect(support.textContent).toContain('60%');
    expect(support.textContent).toContain('+100.0%');                       // 300 against 150
    expect(search.textContent).toContain('+150.0%');                        // 200 against 80
    expect(support.compareDocumentPosition(search) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('switches the dimension and follows one key in the chart', async () => {
    const { calls, user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    await screen.findByText('$500.00');

    await user.click(screen.getByRole('button', { name: 'Operation' }));
    const reply = await screen.findByRole('button', { name: 'support.reply' });
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('by') === 'operation')).toBe(true);
    expect(window.location.hash).toContain('by=operation');

    await user.click(reply);
    expect(screen.getByRole('button', { name: 'support.reply' }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('img', { name: /Daily spend of support\.reply/ })).toBeTruthy();
  });

  it('shows a past month with no projection', async () => {
    const { calls } = renderWithApp({ routes: [spend], hash: '#/spend?month=2026-10' });
    expect(await screen.findByText('Spent in October 2026')).toBeTruthy();
    expect(screen.queryByText(/Projected/)).toBeNull();
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('since') === '2026-09-01T00:00:00Z')).toBe(true);
    expect(screen.getByRole('button', { name: 'Next month' }).hasAttribute('disabled')).toBe(false);
  });

  it('shows the others row, what failed attempts cost and unpriced calls', async () => {
    const extra: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith('2026-11') ? [
        { ...row('support', '2026-11-02', 300), wasted_cost_usd: 30, unpriced_calls: 0 },
        { ...row('', '2026-11-02', 100), others: true, wasted_cost_usd: 0, unpriced_calls: 4 },
      ] : [] } }),
    };
    renderWithApp({ routes: [extra], hash: '#/spend' });

    expect(await screen.findByText('Others')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Others' })).toBeNull();
    expect(screen.getByText('$30.00')).toBeTruthy();                        // spent on failed attempts
    expect(screen.getByText('7.5% of spend')).toBeTruthy();                 // 30 of 400
    expect(screen.getByText('4 calls had no price and count as $0.')).toBeTruthy();
  });

  it('opens the calls behind a number, and filters by group or operation', async () => {
    const { calls, user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    await screen.findByText('$500.00');
    expect(screen.getByRole('link', { name: 'Calls of support' }).getAttribute('href'))
      .toBe('#/calls?group=support&since=2026-11-01&until=2026-12-01');

    await user.type(screen.getByLabelText('Filter spend'), 'operation:support.reply{Enter}');
    expect(window.location.hash).toContain('operation=support.reply');
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('operation') === 'support.reply')).toBe(true);
    expect((await screen.findByRole('link', { name: 'Calls of support' })).getAttribute('href'))
      .toBe('#/calls?operation=support.reply&group=support&since=2026-11-01&until=2026-12-01');
  });

  it('says so while the server has no spend report', async () => {
    const notBuilt: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'GET /admin/v1/spend is not built yet' } } }),
    };
    renderWithApp({ routes: [notBuilt], hash: '#/spend' });
    expect(await screen.findByText('This server does not have this yet.')).toBeTruthy();
  });

  it('steps between months and back to this one', async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend?by=operation' });
    await screen.findByText('Spent this month');
    expect(screen.getByRole('button', { name: 'Next month' }).hasAttribute('disabled')).toBe(true);

    await user.click(screen.getByRole('button', { name: 'Previous month' }));
    expect(window.location.hash).toBe('#/spend?by=operation&month=2026-10');
    expect(await screen.findByText('Spent in October 2026')).toBeTruthy();
    expect(screen.getByText('No calls in October 2026.')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'October 2026' }));
    expect(window.location.hash).toBe('#/spend?by=operation');
    expect(await screen.findByText('Spent this month')).toBeTruthy();
  });

  it('opens the failed attempts of a past month', async () => {
    const failing: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith('2026-10') ? [{ ...row('support', '2026-10-04', 20, 7), errors: 3 }] : [] } }),
    };
    renderWithApp({ routes: [failing], hash: '#/spend?month=2026-10&group=support' });
    const link = await screen.findByRole('link', { name: '3 failed attempts' });
    expect(link.getAttribute('href')).toBe('#/calls?group=support&status=error&since=2026-10-01&until=2026-11-01');
    expect(screen.getByText('Nothing spent in September')).toBeTruthy();
    expect(screen.getByRole('link', { name: '$20.00' }).getAttribute('href')).toBe('#/calls?group=support&since=2026-10-01&until=2026-11-01');
  });

  it('says free text filters nothing here', async () => {
    const { calls, user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    await screen.findByText('$500.00');
    await user.type(screen.getByLabelText('Filter spend'), 'group:search refunds{Enter}');
    expect(await screen.findByText('Filter with group: or operation:.')).toBeTruthy();
    expect(window.location.hash).toBe('#/spend?group=search');
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('group') === 'search')).toBe(true);
    expect((screen.getByLabelText('Filter spend') as HTMLInputElement).value).toBe('group:search refunds');
  });

  it("opens a day's calls from the chart, of the selected key", async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend?key=support' });
    const plot = (await screen.findByRole('img', { name: 'Daily spend of support, November 2026 against October 2026' }))
      .querySelector('rect')!;
    // jsdom lays nothing out: give the plot 29 px per day from x 0.
    plot.getBoundingClientRect = () => ({ left: 0, width: 29 * 29, top: 0, height: 236, right: 841, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ target: plot, coords: { clientX: 22 * 29 } });
    expect(screen.getByText('Nov 23, so far')).toBeTruthy();
    expect(screen.getByText('Oct 23')).toBeTruthy();
    await user.pointer({ keys: '[MouseLeft]', target: plot, coords: { clientX: 22 * 29 } });
    expect(window.location.hash).toBe('#/calls?group=support&since=2026-11-23&until=2026-11-24');
  });
});
