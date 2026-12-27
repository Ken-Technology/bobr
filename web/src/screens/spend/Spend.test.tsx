// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { NONE } from '../../lib/format';
import { renderSettled, renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';
import { budgetFixtures, budgetList } from '../budgets/fixtures';

// cssOf is a stylesheet of this screen, with its comments removed.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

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
  tenant: {
    '2026-11': [row('', '2026-11-01', 50, 2), row('t-acme', '2026-11-01', 300, 7), row('t-globex', '2026-11-22', 150, 4)],
    '2026-10': [],
  },
  caller: {
    '2026-11': [row('', '2026-11-01', 20, 2), row('checkout-web', '2026-11-01', 300, 7), row('ana@example.com', '2026-11-22', 180, 4)],
    '2026-10': [],
  },
  variant: {
    '2026-11': [row('b', '2026-11-02', 100, 3), row('default', '2026-11-01', 400, 12)],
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
    expect(screen.getByText(/against \$230\.00 on Oct 1\u201323/)).toBeTruthy(); // October's days 1 to 23
    expect(screen.getByText('$477.27')).toBeTruthy(); // projected from the days that ended: 350 over Nov 1-22, times 30 / 22
    expect(screen.getByText(/October closed at \$530\.00/)).toBeTruthy();

    const nov = calls.find((c) => c.path === '/admin/v1/spend' && c.query.get('since') === '2026-11-01T00:00:00Z');
    expect(nov?.query.get('until')).toBe('2026-12-01T00:00:00Z');
    expect(nov?.query.get('interval')).toBe('day');
    expect(nov?.query.get('by')).toBe('group');
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('since') === '2026-10-01T00:00:00Z')).toBe(true);

    const support = screen.getByRole('button', { name: 'Show support on the chart' }).closest('.tr')!;
    const search = screen.getByRole('button', { name: 'Show search on the chart' }).closest('.tr')!;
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
    const reply = await screen.findByRole('button', { name: 'Show support.reply on the chart' });
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('by') === 'operation')).toBe(true);
    expect(window.location.hash).toContain('by=operation');

    await user.click(reply);
    expect(screen.getByRole('button', { name: 'Show support.reply on the chart' }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('img', { name: /Daily spend of support\.reply/ })).toBeTruthy();
  });

  it('breaks spend down by tenant and by variant', async () => {
    const { calls, user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    await screen.findByText('$500.00');
    const picker = screen.getByRole('group', { name: 'Break down by' });
    expect([...picker.querySelectorAll('button')].map((b) => b.textContent))
      .toEqual(['Group', 'Operation', 'Model', 'Vendor', 'Tenant', 'Caller', 'Variant']);

    await user.click(screen.getByRole('button', { name: 'Variant' }));
    expect(window.location.hash).toBe('#/spend?by=variant');
    const b = (await screen.findByRole('button', { name: 'Show b on the chart' })).closest('.tr')!;
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('by') === 'variant')).toBe(true);
    expect(b.textContent).toContain('$100.00');
    expect(screen.getByRole('button', { name: 'Show default on the chart' }).closest('.tr')!.textContent).toContain('$400.00');
    expect(screen.getByText('Variant', { selector: '.th span' })).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'Tenant' }));
    expect(window.location.hash).toBe('#/spend?by=tenant');
    expect((await screen.findByRole('button', { name: 'Show t-acme on the chart' })).closest('.tr')!.textContent).toContain('$300.00');
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('by') === 'tenant')).toBe(true);
    expect(screen.getByText('No tenant')).toBeTruthy();                     // calls with no tenant
  });

  it('offers the dimensions as a select on a phone', async () => {
    const matchMedia = vi.fn((query: string) => ({ matches: query === '(max-width: 767px)', addEventListener() {}, removeEventListener() {} }));
    vi.stubGlobal('matchMedia', matchMedia);
    try {
      const { calls, user } = renderWithApp({ routes: [spend], hash: '#/spend' });
      await screen.findByText('$500.00');
      expect(screen.queryByRole('group', { name: 'Break down by' })).toBeNull();
      const select = screen.getByRole('combobox', { name: 'Break down by' }) as HTMLSelectElement;
      expect([...select.options].map((o) => o.textContent)).toEqual(['Group', 'Operation', 'Model', 'Vendor', 'Tenant', 'Caller', 'Variant']);
      expect(select.value).toBe('group');

      await user.selectOptions(select, 'Variant');
      expect(window.location.hash).toBe('#/spend?by=variant');
      await screen.findByRole('button', { name: 'Show default on the chart' });
      expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('by') === 'variant')).toBe(true);
      expect((screen.getByRole('combobox', { name: 'Break down by' }) as HTMLSelectElement).value).toBe('variant');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('links a tenant row to its calls but not a variant row', async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend?by=tenant' });
    expect((await screen.findByRole('link', { name: 'Calls of t-acme' })).getAttribute('href'))
      .toBe('#/calls?tenant=t-acme&since=2026-11-01&until=2026-12-01');
    expect(screen.getByText('No tenant').closest('.tr')!.querySelector('a')).toBeNull();

    // The calls screen has no variant filter: a variant row keeps its key button, and its count is plain text.
    await user.click(screen.getByRole('button', { name: 'Variant' }));
    const b = (await screen.findByRole('button', { name: 'Show b on the chart' })).closest('.tr')!;
    expect(b.querySelector('a')).toBeNull();
    expect(b.children[1].textContent).toBe('3');
    expect(screen.queryAllByRole('link', { name: /^Calls of/ })).toEqual([]);

    // Selecting a variant follows it in the chart, and a day of it opens nothing.
    await user.click(screen.getByRole('button', { name: 'Show b on the chart' }));
    expect(window.location.hash).toBe('#/spend?by=variant&key=b');
    const plot = screen.getByRole('img', { name: 'Daily spend of b, November 2026 against October 2026' }).querySelector('rect')!;
    expect(plot.classList.contains('spend-hit')).toBe(false); // no pointer cursor on a day that opens nothing
    plot.getBoundingClientRect = () => ({ left: 0, width: 29 * 29, top: 0, height: 236, right: 841, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ keys: '[MouseLeft]', target: plot, coords: { clientX: 1 * 29 } });
    expect(window.location.hash).toBe('#/spend?by=variant&key=b');
  });

  it('breaks spend down by caller, with no link to calls', async () => {
    const { calls, user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    await screen.findByText('$500.00');
    await user.click(screen.getByRole('button', { name: 'Caller' }));
    expect(window.location.hash).toBe('#/spend?by=caller');
    const web = (await screen.findByRole('button', { name: 'Show checkout-web on the chart' })).closest('.tr')!;
    expect(web.textContent).toContain('$300.00');
    expect(screen.getByRole('button', { name: 'Show ana@example.com on the chart' }).closest('.tr')!.textContent).toContain('$180.00');
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('by') === 'caller')).toBe(true);
    expect(screen.getByText('Caller', { selector: '.th span' })).toBeTruthy();
    expect(screen.getByText('No caller')).toBeTruthy();                     // calls with no caller
    // The calls screen has no caller filter: a caller row keeps its key button and links nowhere.
    expect(web.querySelector('a')).toBeNull();
  });

  it('opens the caller breakdown from its address, and a selected caller opens no calls', async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend?by=caller' });
    await screen.findByRole('button', { name: 'Show checkout-web on the chart' });
    expect(screen.getByRole('button', { name: 'Caller' }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.queryAllByRole('link', { name: /^Calls of/ })).toEqual([]);

    // Selecting a caller follows it in the chart, and a day of it opens nothing, as for a variant.
    await user.click(screen.getByRole('button', { name: 'Show checkout-web on the chart' }));
    expect(window.location.hash).toBe('#/spend?by=caller&key=checkout-web');
    const plot = screen.getByRole('img', { name: 'Daily spend of checkout-web, November 2026 against October 2026' }).querySelector('rect')!;
    expect(plot.classList.contains('spend-hit')).toBe(false);
    plot.getBoundingClientRect = () => ({ left: 0, width: 29 * 29, top: 0, height: 236, right: 841, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ keys: '[MouseLeft]', target: plot, coords: { clientX: 1 * 29 } });
    expect(window.location.hash).toBe('#/spend?by=caller&key=checkout-web');
  });

  it('reads Caller in the phone select when the address asks for it', async () => {
    vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === '(max-width: 767px)', addEventListener() {}, removeEventListener() {} })));
    try {
      renderWithApp({ routes: [spend], hash: '#/spend?by=caller' });
      await screen.findByRole('button', { name: 'Show checkout-web on the chart' });
      expect((screen.getByRole('combobox', { name: 'Break down by' }) as HTMLSelectElement).value).toBe('caller');
    } finally {
      vi.unstubAllGlobals();
    }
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
    // What failed attempts cost opens those calls; unpriced calls have no filter of their own, so they stay words.
    expect(screen.getByRole('link', { name: '$30.00' }).getAttribute('href')).toBe('#/calls?status=error&since=2026-11-01&until=2026-12-01');
    expect(screen.getByText('4 calls had no price and count as $0.').closest('a')).toBeNull();
  });

  it('links the key chosen for the chart to its page, when it has one', async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    await user.click(await screen.findByRole('button', { name: 'Show support on the chart' }));
    const head = document.querySelector('.card-h') as HTMLElement;
    expect(within(head).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
  });

  it('links a breakdown name to its calls that month, and picks it for the chart with the button beside it', async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    const name = await screen.findByRole('link', { name: 'support' });
    expect(name.className).toBe('ent mono spend-key');
    expect(name.getAttribute('href')).toBe(screen.getByRole('link', { name: 'Calls of support' }).getAttribute('href'));
    const pick = screen.getByRole('button', { name: 'Show support on the chart' });
    expect(pick.getAttribute('aria-pressed')).toBe('false');
    await user.click(pick);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Show support on the chart' }).getAttribute('aria-pressed')).toBe('true'));
  });

  it('draws today apart from the closed days, so a partial day does not look like a fall', async () => {
    renderWithApp({ routes: [spend], hash: '#/spend' });
    await screen.findByText('$500.00');
    const svg = document.querySelector('.spend-chart svg')!;
    // Nov 1 to Nov 22 have ended: 22 points, 21 segments, and the area adds two to the baseline.
    expect(svg.querySelector('.g-cur')!.getAttribute('d')!.match(/L/g)).toHaveLength(21);
    expect(svg.querySelector('.g-area')!.getAttribute('d')!.match(/L/g)).toHaveLength(23);
    expect(svg.querySelector('.g-today')).toBeNull(); // no line drops to today
    expect(svg.querySelector('circle.g-now')).toBeTruthy();
    expect(svg.querySelector('.g-nowlbl')!.textContent).toBe('Today so far');
    expect(svg.querySelectorAll('circle.g-dot')).toHaveLength(1); // on Nov 22, the last day that ended
  });

  it('draws the month in the text colour with a faint fill of it, and today a hollow dot', async () => {
    const css = await cssOf('spend.css');
    expect(css).toMatch(/\.spend \.g-cur\{fill:none;stroke:var\(--text\);/);
    expect(css).toMatch(/\.spend \.g-area\{fill:var\(--text\);opacity:\.06\}/);
    expect(css).toMatch(/\.spend \.g-now\{fill:var\(--surface\);stroke:var\(--text\);stroke-width:2\}/);
    expect(css).toMatch(/\.spend \.spend-legend i\{[^}]*background:var\(--text\)\}/);
    expect(css).toMatch(/\.spend \.g-prev\{fill:none;stroke:var\(--faint\);stroke-width:1\.5;stroke-dasharray:3 4;opacity:\.8\}/);
    expect(css).not.toMatch(/g-today/);
    expect(css.slice(css.indexOf('.spend .spend-legend'), css.indexOf('.spend .spend-gap'))).not.toContain('--violet');
  });

  it('lists the budgets near a limit under the figures, worst first, from one read', async () => {
    const { calls } = renderWithApp({ routes: [spend, ...budgetFixtures()], hash: '#/spend' });
    const card = (await screen.findByRole('heading', { name: 'Near a limit' })).closest('.card') as HTMLElement;
    const rows = [...card.querySelectorAll('.sp-near-row')] as HTMLElement[];
    // metered-op is 129% used; tenant-cap and watch are at 100%, by name; fake-a-monthly (alert, 82%) would be fourth.
    expect(rows.map((r) => r.querySelector('a')!.textContent)).toEqual(['metered-op', 'tenant-cap', 'watch']);
    const name = within(rows[0]).getByRole('link', { name: 'metered-op' });
    expect([name.getAttribute('href'), name.className]).toEqual(['#/budget/metered-op', 'ent mono sp-near-name']);
    expect(rows[0].querySelector('.st')!.textContent).toBe('over, not blocking');
    expect(within(rows[0]).getByRole('meter', { name: 'metered-op used' }).getAttribute('aria-valuenow')).toBe('129');
    expect(rows[0].querySelector('.bud-amt')!.textContent).toMatch(/ of 7/);
    expect(within(card).getByRole('link', { name: 'See all 6 budgets' }).getAttribute('href')).toBe('#/budgets');
    // Under the figures, above Daily spend.
    const daily = screen.getByRole('heading', { name: 'Daily spend' });
    expect(document.querySelector('.spend-stats')!.compareDocumentPosition(card) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(card.compareDocumentPosition(daily) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(calls.filter((c) => c.path === '/admin/v1/budgets')).toHaveLength(1);
  });

  it('links a project with one budget to the Budgets list without counting it', async () => {
    const one: FixtureRoute = { method: 'GET', path: '/admin/v1/budgets', reply: () => ({ body: { budgets: budgetList().filter((b) => b.name === 'metered-op') } }) };
    renderWithApp({ routes: [spend, one], hash: '#/spend' });
    const card = (await screen.findByRole('heading', { name: 'Near a limit' })).closest('.card') as HTMLElement;
    expect([...card.querySelectorAll('.sp-near-row')]).toHaveLength(1);
    expect(within(card).getByRole('link', { name: 'Open Budgets' }).getAttribute('href')).toBe('#/budgets');
    expect(within(card).queryByText(/See all/)).toBeNull();
  });

  it('draws no Near a limit card when every budget is fine, the budgets cannot be read, or the month is past', async () => {
    const fine: FixtureRoute = { method: 'GET', path: '/admin/v1/budgets', reply: () => ({ body: { budgets: budgetList().filter((b) => b.name === 'fc') } }) };
    await renderSettled({ routes: [spend, fine], hash: '#/spend' });
    expect(screen.getByText('$500.00')).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Near a limit' })).toBeNull();
    cleanup();
    const broken: FixtureRoute = {
      method: 'GET', path: '/admin/v1/budgets', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'budgets are down' } } }),
    };
    await renderSettled({ routes: [spend, broken], hash: '#/spend' });
    expect(screen.getByText('$500.00')).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Near a limit' })).toBeNull();
    expect(screen.queryByText('budgets are down')).toBeNull();
    cleanup();
    // A past month has no card. The budgets are still read, once, for the count on the Budgets tab.
    const { calls } = await renderSettled({ routes: [spend, ...budgetFixtures()], hash: '#/spend?month=2026-10' });
    expect(screen.queryByRole('heading', { name: 'Near a limit' })).toBeNull();
    expect(calls.filter((c) => c.path === '/admin/v1/budgets')).toHaveLength(1);
  });

  it('projects nothing on the 1st, when no day of the month has ended', async () => {
    vi.setSystemTime(new Date('2026-11-01T12:00:00Z'));
    renderWithApp({ routes: [spend], hash: '#/spend' });
    const stat = (await screen.findByText('Projected for November')).closest('.stat')!;
    expect(stat.querySelector('.mid')!.textContent).toBe(NONE);
  });

  it('keeps a caller in the chart heading as words: a caller has no page', async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend?by=caller' });
    await user.click(await screen.findByRole('button', { name: 'Show checkout-web on the chart' }));
    expect(screen.queryByRole('link', { name: 'checkout-web' })).toBeNull();
  });

  it('tops the figures on one line and fills the share bars grey', async () => {
    const css = await cssOf('spend.css');
    expect(css).toMatch(/\.spend \.spend-stats\{[^}]*align-items:flex-start/);
    const bar = css.match(/\.spend \.share \.bar i\{([^}]*)\}/)![1];
    expect(bar).toContain('background:var(--text-2)');
    expect(bar).not.toContain('--violet');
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

  it('counts calls from the total, so a call that fell back counts once', async () => {
    const total = { calls: 1, cost_usd: 0.000026, wasted_cost_usd: 0.000004, unpriced_calls: 1, input_tokens: 24,
      cache_read_tokens: 0, cache_write_tokens: 0, cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 5, errors: 1 };
    const fellBack: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: (req) => (req.query.get('since')!.startsWith('2026-10')
        ? { body: { rows: [
          { ...row('fake-a', '2026-10-04', 0.000004, 1), unpriced_calls: 1, errors: 1 },
          { ...row('fake-b', '2026-10-04', 0.000022, 1), unpriced_calls: 1 },
        ], total } }
        : { body: { rows: [], total: { ...total, calls: 0, cost_usd: 0, unpriced_calls: 0 } } }),
    };
    renderWithApp({ routes: [fellBack], hash: '#/spend?month=2026-10&by=vendor' });

    await screen.findByText('Spent in October 2026');
    const tile = screen.getAllByText('Calls').map((e) => e.closest('.stat')).find((e) => e !== null)!;
    expect(tile.querySelector('.mid')!.textContent).toBe('1');               // not 2, the sum of the rows
    expect(screen.getByText('1 call had no price and counts as $0.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Show fake-a on the chart' }).closest('.tr')!.textContent).toContain('$0.0000040');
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
    expect(plot.classList.contains('spend-hit')).toBe(true); // a day opens its calls: the pointer cursor
    // jsdom lays nothing out: give the plot 29 px per day from x 0.
    plot.getBoundingClientRect = () => ({ left: 0, width: 29 * 29, top: 0, height: 236, right: 841, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ target: plot, coords: { clientX: 22 * 29 } });
    expect(screen.getByText('Nov 23, so far')).toBeTruthy();
    expect(screen.getByText('Oct 23')).toBeTruthy();
    await user.pointer({ keys: '[MouseRight]', target: plot, coords: { clientX: 22 * 29 } });
    await user.pointer({ keys: '[MouseMiddle]', target: plot, coords: { clientX: 22 * 29 } });
    expect(window.location.hash).toBe('#/spend?key=support');               // only the main button opens a day
    await user.pointer({ keys: '[MouseLeft]', target: plot, coords: { clientX: 22 * 29 } });
    expect(window.location.hash).toBe('#/calls?group=support&since=2026-11-23&until=2026-11-24');
  });

  it("shows a day on the first tap and opens its calls on the second", async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    const plot = (await screen.findByRole('img', { name: /^Daily spend,/ })).querySelector('rect')!;
    plot.getBoundingClientRect = () => ({ left: 0, width: 29 * 29, top: 0, height: 236, right: 841, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ keys: '[TouchA]', target: plot, coords: { clientX: 20 * 29 } });
    expect(screen.getByText('Nov 21')).toBeTruthy();                       // the tooltip; day 21 has no axis label
    expect(window.location.hash).toBe('#/spend');
    await user.pointer({ keys: '[TouchA]', target: plot, coords: { clientX: 20 * 29 } });
    expect(window.location.hash).toBe('#/calls?since=2026-11-21&until=2026-11-22');
  });

  it('clears the key when it is clicked again or the dimension changes, and asks for no limit', async () => {
    const { calls, user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    await user.click(await screen.findByRole('button', { name: 'Show support on the chart' }));
    expect(window.location.hash).toBe('#/spend?key=support');
    await user.click(screen.getByRole('button', { name: 'Show support on the chart' }));
    expect(window.location.hash).toBe('#/spend');
    expect(screen.getByRole('button', { name: 'Show support on the chart' }).getAttribute('aria-pressed')).toBe('false');

    await user.click(screen.getByRole('button', { name: 'Show search on the chart' }));
    expect(window.location.hash).toBe('#/spend?key=search');
    await user.click(screen.getByRole('button', { name: 'Operation' }));
    expect(window.location.hash).toBe('#/spend?by=operation');
    await screen.findByRole('button', { name: 'Show support.reply on the chart' });
    // The overview's own reads are by day. The read for the count on the Tenants tab is not one of them.
    const asked = calls.filter((c) => c.path === '/admin/v1/spend' && c.query.has('interval'));
    expect(asked.length).toBeGreaterThanOrEqual(4);
    expect(asked.some((c) => c.query.has('limit'))).toBe(false);
  });

  it('names a row with no key, and gives it nothing to select or open', async () => {
    // A call refused before it had an operation is stored with an empty group, operation and vendor.
    const blank: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith('2026-11')
        ? [row('', '2026-11-02', 0, 1), row('support', '2026-11-02', 300)] : [] } }),
    };
    renderWithApp({ routes: [blank], hash: '#/spend?key=' });

    const none = await screen.findByText('No group');
    expect(none.classList.contains('mono')).toBe(false);
    const tr = none.closest('.tr')!;
    expect(tr.querySelector('button')).toBeNull();
    expect(tr.querySelector('a')).toBeNull();
    expect(screen.getAllByRole('link', { name: /^Calls of/ }).map((a) => a.getAttribute('aria-label'))).toEqual(['Calls of support']);
    // An empty key in the address selects nothing.
    expect(screen.getByRole('img', { name: 'Daily spend, November 2026 against October 2026' })).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Daily spend' })).toBeTruthy();
  });

  it('says when the month has no calls yet', async () => {
    renderWithApp({ routes: [{ ...spend, reply: () => ({ body: { rows: [] } }) }], hash: '#/spend' });
    expect(await screen.findByText('No calls in November yet.')).toBeTruthy();
  });

  it('says when the filter matches nothing, and links to the month without it', async () => {
    const { user } = renderWithApp({ routes: [{ ...spend, reply: () => ({ body: { rows: [] } }) }], hash: '#/spend?by=operation&group=nope' });
    expect(await screen.findByText('No calls in November match this filter.')).toBeTruthy();
    expect(screen.getByText('Nothing spent on Oct 1\u201323')).toBeTruthy();  // the same days of last month
    // An all-zero month has no scale: the chart draws its $0 baseline and no gridline or label above it.
    const chart = screen.getByRole('img', { name: /^Daily spend/ });
    expect(chart.querySelectorAll('line.g-line')).toHaveLength(1);
    expect([...chart.querySelectorAll('text')].map((t) => t.textContent).filter((t) => t!.startsWith('$'))).toEqual(['$0']);
    const clear = screen.getByRole('link', { name: 'Clear the filter' });
    expect(clear.getAttribute('href')).toBe('#/spend?by=operation');

    await user.click(clear);
    expect(window.location.hash).toBe('#/spend?by=operation');
    expect(await screen.findByText('No calls in November yet.')).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Clear the filter' })).toBeNull();
  });

  it('counts one unpriced call in the singular', async () => {
    const one: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: () => ({ body: { rows: [{ ...row('support', '2026-11-02', 3), wasted_cost_usd: 0, unpriced_calls: 1 }] } }),
    };
    renderWithApp({ routes: [one], hash: '#/spend' });
    expect(await screen.findByText('1 call had no price and counts as $0.')).toBeTruthy();
  });

  it('dates the comparison on the last day of a month longer than the one before', async () => {
    vi.setSystemTime(new Date('2026-12-31T12:00:00Z'));
    const dec: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith('2026-12')
        ? [row('support', '2026-12-31', 120)] : [row('support', '2026-11-30', 100)] } }),
    };
    renderWithApp({ routes: [dec], hash: '#/spend' });
    expect(await screen.findByText(/against \$100\.00 on Nov 1\u201330/)).toBeTruthy();
  });

  it('writes a fall with a real minus sign, in the headline and in the vs column', async () => {
    const down: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith('2026-11') ? [row('support', '2026-11-01', 100)] : [row('support', '2026-10-01', 200)] } }),
    };
    renderWithApp({ routes: [down], hash: '#/spend' });
    expect(await screen.findByText(/against \$200\.00 on Oct 1\u201323/)).toBeTruthy();
    expect(screen.getByText('\u221250.0%', { selector: '.dl b' })).toBeTruthy();
    const tr = screen.getByRole('link', { name: 'support' }).closest('.tr') as HTMLElement;
    expect(tr.lastElementChild!.textContent).toBe('\u221250.0%');
    expect(document.body.textContent).not.toContain('-50.0%');
  });

  it('leaves room for the y labels of a spend under a dollar', async () => {
    const tiny: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: () => ({ body: { rows: [row('support', '2026-11-02', 0.002)] } }),
    };
    renderWithApp({ routes: [tiny], hash: '#/spend' });
    const svg = await screen.findByRole('img', { name: /^Daily spend,/ });
    const labels = [...svg.querySelectorAll('g text')];
    expect(labels.map((t) => t.textContent)).toEqual(['$0', '$0.001', '$0.002', '$0.003']); // one precision on the axis
    // An 11px label is at most 6.4px a character; it ends at its x, so it needs that much room on its left.
    for (const t of labels) expect(Number(t.getAttribute('x'))).toBeGreaterThanOrEqual(6.4 * t.textContent!.length);
  });

  it('writes the y labels of a spend in thousandths of a cent in one precision', async () => {
    const tiny: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: () => ({ body: { rows: [row('support', '2026-11-02', 0.00011)] } }),
    };
    renderWithApp({ routes: [tiny], hash: '#/spend' });
    const svg = await screen.findByRole('img', { name: /^Daily spend,/ });
    expect([...svg.querySelectorAll('g text')].map((t) => t.textContent)).toEqual(['$0', '$0.00004', '$0.00008', '$0.00012']);
  });

  it('keeps the 44px label column for whole-dollar labels', async () => {
    renderWithApp({ routes: [spend], hash: '#/spend' });
    const svg = await screen.findByRole('img', { name: /^Daily spend,/ });
    expect(svg.querySelector('line.g-line')!.getAttribute('x1')).toBe('44');
  });

  it('opens the failed attempts behind what they cost with the filter the page has', async () => {
    const failing: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith('2026-11') ? [{ ...row('support', '2026-11-02', 300), wasted_cost_usd: 30, unpriced_calls: 0 }] : [] } }),
    };
    renderWithApp({ routes: [failing], hash: '#/spend?group=support' });
    const link = await screen.findByRole('link', { name: '$30.00' });
    expect(link.getAttribute('href')).toBe('#/calls?group=support&status=error&since=2026-11-01&until=2026-12-01');
  });

  it("links a tenant chosen for the chart to the tenant's page, and keeps a variant as words", async () => {
    renderWithApp({ routes: [spend], hash: '#/spend?by=tenant&key=t-acme' });
    const head = await screen.findByRole('heading', { name: 'Daily spend: t-acme' });
    expect(within(head).getByRole('link', { name: 't-acme' }).getAttribute('href')).toBe('#/tenants/t-acme');
    cleanup();
    renderWithApp({ routes: [spend], hash: '#/spend?by=variant&key=default' });
    expect((await screen.findByRole('heading', { name: 'Daily spend: default' })).querySelector('a')).toBeNull();
    expect(screen.queryByRole('link', { name: 'default' })).toBeNull();
  });
});
