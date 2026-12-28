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

// rowOf is the breakdown's row that holds el. valueOf is the value of its nth cell, without the label a phone shows
// before it: 1 is Calls, 2 Spend, 3 Share, 4 the change.
const rowOf = (el: Element) => el.closest('tr') as HTMLElement;
const valueOf = (tr: Element, n: number) => tr.children[n].querySelector('.dtbl-v')!.textContent;
// countOf is what the breakdown's footer says it holds: the card's own status line, not a toast's or the shell's.
const countOf = () => (screen.getByRole('heading', { name: 'Breakdown' }).closest('.card') as HTMLElement).querySelector('.sp-bd [role="status"]')?.textContent;
// pending never answers, so the first read stays on its way.
const pending: FixtureRoute = { method: 'GET', path: '/admin/v1/spend', reply: () => new Promise<never>(() => undefined) };
// only answers month (the first 7 characters of since) with rows, and every other month with none.
const only = (month: string, rows: ReturnType<typeof row>[]): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/spend', reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith(month) ? rows : [] } }),
});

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

    const support = rowOf(screen.getByRole('button', { name: 'Show support on the chart' }));
    const search = rowOf(screen.getByRole('button', { name: 'Show search on the chart' }));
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
    const b = rowOf(await screen.findByRole('button', { name: 'Show b on the chart' }));
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('by') === 'variant')).toBe(true);
    expect(b.textContent).toContain('$100.00');
    expect(rowOf(screen.getByRole('button', { name: 'Show default on the chart' })).textContent).toContain('$400.00');
    expect(screen.getByRole('columnheader', { name: 'Variant' })).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'Tenant' }));
    expect(window.location.hash).toBe('#/spend?by=tenant');
    expect(rowOf(await screen.findByRole('button', { name: 'Show t-acme on the chart' })).textContent).toContain('$300.00');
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
    expect(rowOf(screen.getByText('No tenant')).querySelector('a')).toBeNull();

    // The calls screen has no variant filter: a variant row keeps its key button, and its count is plain text.
    await user.click(screen.getByRole('button', { name: 'Variant' }));
    const b = rowOf(await screen.findByRole('button', { name: 'Show b on the chart' }));
    expect(b.querySelector('a')).toBeNull();
    expect(valueOf(b, 1)).toBe('3');
    expect(screen.queryAllByRole('link', { name: /^Calls of/ })).toEqual([]);

    // Selecting a variant follows it in the chart, and a day of it opens nothing.
    await user.click(screen.getByRole('button', { name: 'Show b on the chart' }));
    expect(window.location.hash).toBe('#/spend?by=variant&key=b');
    const plot = screen.getByRole('img', { name: 'Daily spend of b, November 2026 against October 2026' }).querySelector('.ch-hit')!;
    expect(plot.classList.contains('ch-click')).toBe(false); // no pointer cursor on a day that opens nothing
    plot.getBoundingClientRect = () => ({ left: 0, width: 29 * 29, top: 0, height: 236, right: 841, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ keys: '[MouseLeft]', target: plot, coords: { clientX: 1 * 29 } });
    expect(window.location.hash).toBe('#/spend?by=variant&key=b');
  });

  it('breaks spend down by caller, with no link to calls', async () => {
    const { calls, user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    await screen.findByText('$500.00');
    await user.click(screen.getByRole('button', { name: 'Caller' }));
    expect(window.location.hash).toBe('#/spend?by=caller');
    const web = rowOf(await screen.findByRole('button', { name: 'Show checkout-web on the chart' }));
    expect(web.textContent).toContain('$300.00');
    expect(rowOf(screen.getByRole('button', { name: 'Show ana@example.com on the chart' })).textContent).toContain('$180.00');
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('by') === 'caller')).toBe(true);
    expect(screen.getByRole('columnheader', { name: 'Caller' })).toBeTruthy();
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
    const plot = screen.getByRole('img', { name: 'Daily spend of checkout-web, November 2026 against October 2026' }).querySelector('.ch-hit')!;
    expect(plot.classList.contains('ch-click')).toBe(false);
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
    expect(screen.getByRole('link', { name: 'Spent on failed attempts, $30.00, 7.5% of spend' }).getAttribute('href')).toBe('#/calls?status=error&since=2026-11-01&until=2026-12-01');
    expect(screen.getByText('4 calls had no price and count as $0.').closest('a')).toBeNull();
  });

  it('links the key chosen for the chart to its page, when it has one', async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    await user.click(await screen.findByRole('button', { name: 'Show support on the chart' }));
    // In the chart card's header, as the group's tag: the outlined chip with its kind's icon.
    const tag = within(document.querySelector('.sp-daily .cc-a') as HTMLElement).getByRole('link', { name: 'support' });
    expect(tag.getAttribute('href')).toBe('#/operations?group=support');
    expect(tag.className).toBe('chip ol');
  });

  it("draws today as the kit draws an open bucket: a dashed segment to it, read as so far, and no loose dot", async () => {
    renderWithApp({ routes: [spend], hash: '#/spend' });
    const svg = await screen.findByRole('img', { name: 'Daily spend, November 2026 against October 2026' });
    // The running month ends today: Nov 1 to Nov 23. The 22 days that ended are the solid line, 21 segments, and
    // one dashed segment joins Nov 22 to today.
    expect(svg.querySelector('path[data-series="cur"]')!.getAttribute('d')!.match(/L/g)).toHaveLength(21);
    const open = svg.querySelector('path[data-open="cur"]')!;
    expect(open.classList.contains('ch-open')).toBe(true);
    expect(open.getAttribute('d')!.match(/L/g)).toHaveLength(1);
    expect(svg.querySelector('circle')).toBeNull();
    // The legend names the dashed step, as it does under a dashboard's chart.
    expect([...document.querySelectorAll('.sp-daily .ch-legend li')].map((li) => li.textContent)).toEqual(['November', 'October', 'Today so far']);
    // The month before is the same days, as the comparison line, and the table a screen reader gets says so far.
    expect(svg.querySelector('path[data-series="prev"]')!.getAttribute('d')!.match(/L/g)).toHaveLength(21);
    const heads = [...document.querySelectorAll('.sp-daily table tbody th')].map((th) => th.textContent);
    expect(heads).toHaveLength(23);
    expect(heads[22]).toBe('Nov 23, so far');
    // Today has spend, so the chart shows it and no line of words stands in for it.
    expect(document.querySelector('.sp-daily .sp-today')).toBeNull();
  });

  it('says in words that nothing is spent yet today: the line ends at the day before and does not fall to $0', async () => {
    // The UTC day has just begun (or the project is quiet): the month's spend is all on days that ended. Joined to
    // them, today's $0 so far would draw as a fall to zero, which reads as spend that stopped.
    const quiet: FixtureRoute = {
      method: 'GET', path: '/admin/v1/spend',
      reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith('2026-11')
        ? [row('support', '2026-11-01', 100), row('support', '2026-11-22', 200)] : ROWS.group['2026-10'] } }),
    };
    renderWithApp({ routes: [quiet], hash: '#/spend' });
    const svg = await screen.findByRole('img', { name: 'Daily spend, November 2026 against October 2026' });
    // The month's line is the 22 days that ended, solid, and stops at Nov 22: no dashed step into today, no dot at $0.
    expect(svg.querySelector('path[data-series="cur"]')!.getAttribute('d')!.match(/L/g)).toHaveLength(21);
    expect(svg.querySelector('path[data-open="cur"]')).toBeNull();
    expect(svg.querySelector('circle')).toBeNull();
    // The words say what the line does not draw, under the plot where the legend would name the dashed step.
    const said = document.querySelector('.sp-daily .sp-today')!;
    expect(said.textContent).toBe('Nothing spent yet today (Nov 23, UTC).');
    expect(document.querySelector('.sp-daily .ch-plot')!.compareDocumentPosition(said) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect([...document.querySelectorAll('.sp-daily .ch-legend li')].map((li) => li.textContent)).toEqual(['November', 'October']);
    // The month before keeps its line through the same day, so the comparison is whole.
    expect(svg.querySelector('path[data-series="prev"]')!.getAttribute('d')!.match(/L/g)).toHaveLength(22);
    // The table a screen reader gets has today's row with no amount for the month: not "$0.00", and not "so far".
    const last = [...document.querySelectorAll('.sp-daily table tbody tr')].at(-1)!;
    expect([...last.children].map((c) => c.textContent)).toEqual(['Nov 23', '', '$0.00']);
    // The page's own numbers are as they were: the month's total counts the days that ended.
    expect(screen.getByRole('link', { name: /^Spent this month, \$300\.00/ })).toBeTruthy();
  });

  it("sets the chart in the kit's chart card: a subtitle, expand, and the legend under the plot", async () => {
    renderWithApp({ routes: [spend], hash: '#/spend?group=support' });
    const card = (await screen.findByRole('heading', { name: 'Daily spend' })).closest('.cc') as HTMLElement;
    expect(card.classList.contains('sp-daily')).toBe(true);
    expect(card.querySelector('.cc-h')!.textContent).toContain('November against October, per day');
    // Expand opens the same spend large: the month up to now and the page's filter, split as the breakdown is.
    const expand = within(card).getByRole('link', { name: /Expand/ });
    const to = new URLSearchParams(expand.getAttribute('href')!.split('?')[1]);
    expect(expand.getAttribute('href')!.startsWith('#/dashboards')).toBe(true);
    expect(to.get('since')).toBe('2026-11-01T00:00:00Z');
    expect(to.get('until')).toBe('2026-11-23T13:00:00Z');
    expect(expand.getAttribute('href')).toContain('cost_usd');
    expect(decodeURIComponent(expand.getAttribute('href')!)).toContain('group:support');
    // The legend is the kit's, under the plot: the month, the month before, and the day that still runs.
    const legend = card.querySelector('.ch-legend')!;
    expect([...legend.querySelectorAll('li')].map((li) => li.textContent)).toEqual(['November', 'October', 'Today so far']);
    expect(card.querySelector('.ch-plot')!.compareDocumentPosition(legend) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // The screen's sheet draws no chart of its own any more.
    expect(await cssOf('spend.css')).not.toMatch(/spend-legend|spend-chart|spend-tip|\.g-[a-z]/);
  });

  it('lists the budgets near a limit under the figures, worst first, from one read', async () => {
    const { calls } = renderWithApp({ routes: [spend, ...budgetFixtures()], hash: '#/spend' });
    const card = (await screen.findByRole('heading', { name: 'Near a limit' })).closest('.card') as HTMLElement;
    const rows = [...card.querySelectorAll('.sp-near-row')] as HTMLElement[];
    // metered-op is 129% used; tenant-cap and watch are at 100%, by name; fake-a-monthly (alert, 82%) would be fourth.
    expect(rows.map((r) => r.querySelector('a')!.textContent)).toEqual(['metered-op', 'tenant-cap', 'watch']);
    const name = within(rows[0]).getByRole('link', { name: 'metered-op' });
    expect([name.getAttribute('href'), name.className]).toEqual(['#/budget/metered-op', 'ent sp-near-name']);
    // The row leads with the state's mark, as a row of every list does: the mark names the state and no word
    // repeats it.
    const mark = rows[0].firstElementChild as HTMLElement;
    expect(mark.getAttribute('data-tone')).toBe('warn');
    expect(within(rows[0]).getByRole('img', { name: 'Over, not blocking' })).toBe(mark);
    expect(rows[0].textContent).not.toMatch(/over, not blocking/i);
    expect(mark.nextElementSibling).toBe(name);
    // Then what the budget counts, the operation a link to its page, and when its window starts again.
    expect(within(rows[0]).getByRole('link', { name: 'support.classify' }).getAttribute('href')).toBe('#/operations/support.classify');
    expect(rows[0].querySelector('.bud-scope')!.textContent).toBe('operation support.classify');
    // It is the Budgets list's window cell: how often, and under it when next.
    expect([...rows[0].querySelector('.bud-win')!.children].map((c) => [c.className, c.textContent])).toEqual([['bud-win-w', 'Each month'], ['bud-when', 'Resets Dec 1']]);
    expect(rows[2].querySelector('.bud-when')!.textContent).toBe('Resets Nov 30'); // watch counts by the week
    // The percent is written beside the bar, and a bar past its limit marks where the limit was passed.
    expect(rows.map((r) => r.querySelector('.bud-pct')!.textContent)).toEqual(['129%', '100%', '100%']);
    expect(rows.map((r) => r.querySelector('.mtr-cap') !== null)).toEqual([true, false, false]);
    expect(within(rows[0]).getByRole('meter', { name: 'metered-op used' }).getAttribute('aria-valuenow')).toBe('129');
    expect(rows[0].querySelector('.bud-amt')!.textContent).toMatch(/ of 7/);
    // Over the rows, the headers of the Budgets list on the same columns, the bar's with the kit's key to its marks.
    const head = card.querySelector('.sp-near-head') as HTMLElement;
    expect([...head.children].map((h) => h.textContent)).toEqual(['', 'Budget', 'Scope', 'Window', 'Used', 'Type']);
    expect([...head.querySelectorAll('.mtr-key > i')].map((k) => [k.className, k.getAttribute('data-word')])).toEqual([['mtr-ka', 'alert'], ['mtr-kl', 'limit']]);
    expect(head.nextElementSibling).toBe(rows[0]);
    // The row ends with what the budget does when it is spent, in the list's words.
    expect(rows.map((r) => r.lastElementChild!.className)).toEqual(['bud-type', 'bud-type', 'bud-type']);
    expect(rows.map((r) => r.lastElementChild!.textContent)).toEqual(['Soft', 'Hard', 'Observe']);
    const all = within(card).getByRole('link', { name: 'See all 6 budgets' });
    expect([all.getAttribute('href'), all.className]).toEqual(['#/budgets', 'qlink']);
    // Under the figures, above Daily spend.
    const daily = screen.getByRole('heading', { name: 'Daily spend' });
    expect(document.querySelector('.spend-stats')!.compareDocumentPosition(card) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(card.compareDocumentPosition(daily) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(calls.filter((c) => c.path === '/admin/v1/budgets')).toHaveLength(1);
  });

  it('says whose calls a blocking budget near its limit blocks, under its bar as the Budgets list does', async () => {
    const blocking = budgetList().filter((b) => b.name === 'fake-a-monthly').map((b) => ({
      ...b, state: 'exhausted' as const, spent: 6, used: 1.2, spec: { ...b.spec, match: { caller: ['ana@example.com'] }, hard: true },
    }));
    const one: FixtureRoute = { method: 'GET', path: '/admin/v1/budgets', reply: () => ({ body: { budgets: blocking } }) };
    renderWithApp({ routes: [spend, one], hash: '#/spend' });
    const card = (await screen.findByRole('heading', { name: 'Near a limit' })).closest('.card') as HTMLElement;
    const row = card.querySelector('.sp-near-row') as HTMLElement;
    expect(row.querySelector('.bud-line > .bud-why')!.textContent).toBe('Blocks ana@example.com');
    expect(row.querySelector('.bud-line')!.getAttribute('title')).toContain('Blocks ana@example.com.');
    expect(row.querySelector('.bud-type')!.textContent).toBe('Hard');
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
    const stat = (await screen.findByText('Projected for November')).closest('.tile')!;
    expect(stat.querySelector('.tile-v')!.textContent).toBe(NONE);
  });

  it('keeps a caller in the chart heading as words: a caller has no page', async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend?by=caller' });
    await user.click(await screen.findByRole('button', { name: 'Show checkout-web on the chart' }));
    expect(screen.queryByRole('link', { name: 'checkout-web' })).toBeNull();
  });

  it("draws the month's figures as the kit's stat tiles, the ones with calls behind them as links to those calls", async () => {
    renderWithApp({ routes: [spend], hash: '#/spend' });
    await screen.findByText('$500.00');
    const tiles = document.querySelector('.spend-stats') as HTMLElement;
    expect(tiles.className).toBe('tiles spend-stats');
    expect([...tiles.children].map((t) => [t.className, t.tagName, t.querySelector('.tile-l')!.textContent, t.querySelector('.tile-v')!.textContent, t.querySelector('.tile-d')?.textContent])).toEqual([
      ['tile', 'A', 'Spent this month', '$500.00', '+117.4%against $230.00 on Oct 1\u201323'],
      ['tile', 'DIV', 'Projected for November', '$477.27', 'October closed at $530.00'],
    ]);
    // The change is the tile's own, in the weight of a change and no color: more spend is neither good nor bad.
    expect(tiles.querySelector('.tile-d b')!.className).toBe('');
    // The month's tile opens the month's calls, and is named by all it says.
    const month = within(tiles).getByRole('link', { name: 'Spent this month, $500.00, +117.4%, against $230.00 on Oct 1\u201323' });
    expect(month.getAttribute('href')).toBe('#/calls?since=2026-11-01&until=2026-12-01');
    // No figure is bare text in the page's own sizes.
    expect(document.querySelector('.spend .stat, .spend .big, .spend .mid')).toBeNull();

    // A past month has its calls in the second tile, which opens the ones with a failed attempt and counts them.
    cleanup();
    renderWithApp({ routes: [spend], hash: '#/spend?month=2026-10' });
    await screen.findByText('Spent in October 2026');
    const calls = screen.getByRole('link', { name: /^Calls, [\d,]+, [\d,]+ failed attempts?$/ });
    expect(calls.className).toBe('tile');
    expect(calls.getAttribute('href')).toBe('#/calls?status=error&since=2026-10-01&until=2026-11-01');
  });

  it('fills the share bars grey', async () => {
    const css = await cssOf('spend.css');
    const bar = css.match(/\.spend \.sp-bar i\{([^}]*)\}/)![1];
    expect(bar).toContain('background:var(--text-2)');
    expect(bar).not.toContain('--violet');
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
    const tile = screen.getAllByText('Calls').map((e) => e.closest('.tile')).find((e) => e !== null)!;
    expect(tile.querySelector('.tile-v')!.textContent).toBe('1');            // not 2, the sum of the rows
    expect(screen.getByText('1 call had no price and counts as $0.')).toBeTruthy();
    expect(rowOf(screen.getByRole('button', { name: 'Show fake-a on the chart' })).textContent).toContain('$0.0000040');
  });

  it('opens the failed attempts of a past month', async () => {
    const failing: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith('2026-10') ? [{ ...row('support', '2026-10-04', 20, 7), errors: 3 }] : [] } }),
    };
    renderWithApp({ routes: [failing], hash: '#/spend?month=2026-10&group=support' });
    const link = await screen.findByRole('link', { name: 'Calls, 7, 3 failed attempts' });
    expect(link.getAttribute('href')).toBe('#/calls?group=support&status=error&since=2026-10-01&until=2026-11-01');
    expect(screen.getByRole('link', { name: 'Spent in October 2026, $20.00, Nothing spent in September' }).getAttribute('href')).toBe('#/calls?group=support&since=2026-10-01&until=2026-11-01');
  });

  it("opens a day's calls from the chart, of the selected key", async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend?key=support' });
    const plot = (await screen.findByRole('img', { name: 'Daily spend of support, November 2026 against October 2026' }))
      .querySelector('.ch-hit')!;
    expect(plot.classList.contains('ch-click')).toBe(true); // a day opens its calls: the pointer cursor
    // jsdom lays nothing out: give the plot 29 px per day from x 0. The running month ends today, Nov 23.
    plot.getBoundingClientRect = () => ({ left: 0, width: 22 * 29, top: 0, height: 236, right: 638, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ target: plot, coords: { clientX: 22 * 29 } });
    const tip = document.querySelector('.sp-daily .ch-tip') as HTMLElement;
    // support spent nothing yet today, so its line ends at Nov 22 and the words under the plot say so: the reading
    // of today names the day and no amount for the month, never "$0.00 so far".
    expect(tip.querySelector('.d')!.textContent).toBe('Nov 23');
    expect([...tip.querySelectorAll('.r')].map((r) => r.textContent)).toEqual(['October$0.00']);
    expect(document.querySelector('.sp-daily .sp-today')!.textContent).toBe('Nothing spent yet today (Nov 23, UTC).');
    // The reading links the day's calls too, which the keyboard reaches.
    expect(tip.querySelector('a.ch-tip-a')!.getAttribute('href')).toBe('#/calls?group=support&since=2026-11-23&until=2026-11-24');
    await user.pointer({ keys: '[MouseRight]', target: plot, coords: { clientX: 22 * 29 } });
    await user.pointer({ keys: '[MouseMiddle]', target: plot, coords: { clientX: 22 * 29 } });
    expect(window.location.hash).toBe('#/spend?key=support');               // only the main button opens a day
    await user.pointer({ keys: '[MouseLeft]', target: plot, coords: { clientX: 22 * 29 } });
    expect(window.location.hash).toBe('#/calls?group=support&since=2026-11-23&until=2026-11-24');
  });

  it("shows a day on the first tap and opens its calls on the second", async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    const plot = (await screen.findByRole('img', { name: /^Daily spend,/ })).querySelector('.ch-hit')!;
    plot.getBoundingClientRect = () => ({ left: 0, width: 22 * 29, top: 0, height: 236, right: 638, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ keys: '[TouchA]', target: plot, coords: { clientX: 20 * 29 } });
    expect(document.querySelector('.sp-daily .ch-pin .d, .sp-daily .ch-tip.on .d')!.textContent).toBe('Nov 21'); // the reading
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
    const tr = rowOf(none);
    expect(tr.querySelector('button')).toBeNull();
    expect(tr.querySelector('a')).toBeNull();
    expect(screen.getAllByRole('link', { name: /^Calls of/ }).map((a) => a.getAttribute('aria-label'))).toEqual(['Calls of support']);
    expect(countOf()).toBe('1 group'); // the row with no group is a row, not a key
    // An empty key in the address selects nothing.
    expect(screen.getByRole('img', { name: 'Daily spend, November 2026 against October 2026' })).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Daily spend' })).toBeTruthy();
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

  it('writes a change over 1,000% in words with the number in its tooltip, and a share under 0.1% as "<0.1%"', async () => {
    // docs cost a cent in October's first 23 days and $30 in November's; scraps spent 4 cents of $1,030.04.
    const routes = [{
      method: 'GET', path: '/admin/v1/spend',
      reply: (req: { query: URLSearchParams }) => ({ body: { rows: req.query.get('since')!.startsWith('2026-11')
        ? [row('agents', '2026-11-03', 1000), row('docs', '2026-11-03', 30), row('scraps', '2026-11-04', 0.04), row('idle', '2026-11-04', 0)]
        : [row('agents', '2026-10-03', 900), row('docs', '2026-10-03', 0.01)] } }),
    } as FixtureRoute];
    renderWithApp({ routes, hash: '#/spend' });
    const tr = (key: string) => rowOf(screen.getByRole('button', { name: `Show ${key} on the chart` }));
    await screen.findByRole('button', { name: 'Show docs on the chart' });
    expect(valueOf(tr('agents'), 4)).toBe('+11.1%');
    expect(valueOf(tr('docs'), 4)).toBe('over 1,000%');
    expect(tr('docs').children[4].querySelector('.sp-chg')!.getAttribute('title')).toBe('+299,900%');
    expect(document.body.textContent).not.toMatch(/\+\d{4,}/);
    // A share that rounds to nothing is not written as nothing.
    expect(valueOf(tr('scraps'), 3)).toBe('<0.1%');
    expect(valueOf(tr('idle'), 3)).toBe('0%');
    expect(valueOf(tr('docs'), 3)).toBe('2.9%');
  });

  it("starts the breakdown's footer where its rows start", async () => {
    // A row of a table in a card starts 16px in, and so does the kit's footer in a card (styles/listbody.css):
    // the screen shifts nothing itself, or the count would stand 4px left of the rows.
    expect(await cssOf('../../styles/listbody.css')).toContain('.card .lbody-foot{padding-left:16px}');
    expect(await cssOf('spend.css')).not.toContain('margin-left:-4px');
  });

  it('writes a fall with a real minus sign, in the headline and in the vs column', async () => {
    const down: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith('2026-11') ? [row('support', '2026-11-01', 100)] : [row('support', '2026-10-01', 200)] } }),
    };
    renderWithApp({ routes: [down], hash: '#/spend' });
    expect(await screen.findByText(/against \$200\.00 on Oct 1\u201323/)).toBeTruthy();
    expect(screen.getByText('\u221250.0%', { selector: '.tile-d b' })).toBeTruthy();
    const tr = rowOf(screen.getByRole('link', { name: 'support' }));
    expect(valueOf(tr, 4)).toBe('\u221250.0%');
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
    const labels = [...svg.querySelectorAll('g > text:not(.ch-x)')];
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
    expect([...svg.querySelectorAll('g > text:not(.ch-x)')].map((t) => t.textContent)).toEqual(['$0', '$0.00004', '$0.00008', '$0.00012']);
  });

  it('keeps the 44px label column for whole-dollar labels', async () => {
    renderWithApp({ routes: [spend], hash: '#/spend' });
    const svg = await screen.findByRole('img', { name: /^Daily spend,/ });
    expect(svg.querySelector('line.ch-grid')!.getAttribute('x1')).toBe('44');
  });

  it('opens the failed attempts behind what they cost with the filter the page has', async () => {
    const failing: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/spend',
      reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith('2026-11') ? [{ ...row('support', '2026-11-02', 300), wasted_cost_usd: 30, unpriced_calls: 0 }] : [] } }),
    };
    renderWithApp({ routes: [failing], hash: '#/spend?group=support' });
    const link = await screen.findByRole('link', { name: 'Spent on failed attempts, $30.00, 10% of spend' });
    expect(link.getAttribute('href')).toBe('#/calls?group=support&status=error&since=2026-11-01&until=2026-12-01');
  });

  it("links a tenant chosen for the chart to the tenant's page, and keeps a variant as words", async () => {
    renderWithApp({ routes: [spend], hash: '#/spend?by=tenant&key=t-acme' });
    await screen.findByRole('heading', { name: 'Daily spend' });
    const acts = () => document.querySelector('.sp-daily .cc-a') as HTMLElement;
    expect(within(acts()).getByRole('link', { name: 't-acme' }).getAttribute('href')).toBe('#/tenants/t-acme');
    cleanup();
    renderWithApp({ routes: [spend], hash: '#/spend?by=variant&key=default' });
    await screen.findByRole('heading', { name: 'Daily spend' });
    expect(acts().querySelector('.chip.ol')!.textContent).toBe('default');
    expect(screen.queryByRole('link', { name: 'default' })).toBeNull();
  });

  it('puts the month and the filter on one toolbar under the header, and nothing in the header', async () => {
    renderWithApp({ routes: [spend], hash: '#/spend' });
    await screen.findByText('$500.00');
    const bar = screen.getByRole('toolbar', { name: 'Spend' });
    const stepper = within(bar).getByRole('group', { name: 'Month' });
    expect([...stepper.querySelectorAll('button')].map((b) => b.getAttribute('aria-label')))
      .toEqual(['Previous month', 'Month: November 2026', 'Next month']);
    expect(within(bar).getByRole('button', { name: 'Add filter' })).toBeTruthy();
    // The stepper comes first, where a list has its range chip.
    expect(stepper.compareDocumentPosition(within(bar).getByRole('button', { name: 'Add filter' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const header = document.querySelector('.spend .hdr') as HTMLElement;
    expect(within(header).queryByRole('button', { name: /month/i })).toBeNull();
    expect(header.compareDocumentPosition(bar) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.queryByLabelText('Filter spend')).toBeNull();
    // The page's column is the kit's wide one, so it starts at the toolbar's left edge; sp-col brings it up under the toolbar.
    expect(document.querySelector('.spend .scroll > .content.wide.sp-col')).toBeTruthy();
  });

  it('steps between months, picks one from the menu, and comes back to this one', async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend?by=operation' });
    await screen.findByText('Spent this month');
    expect(screen.getByRole('button', { name: 'Next month' }).hasAttribute('disabled')).toBe(true);

    await user.click(screen.getByRole('button', { name: 'Previous month' }));
    expect(window.location.hash).toBe('#/spend?by=operation&month=2026-10');
    // Nothing was spent by operation in October or September: the page says so and offers the way back.
    expect(await screen.findByText('No spend in October 2026')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Month: October 2026' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Next month' }).hasAttribute('disabled')).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Back to this month' }));
    expect(window.location.hash).toBe('#/spend?by=operation');
    expect(await screen.findByText('Spent this month')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'Month: November 2026' }));
    const months = await screen.findAllByRole('menuitemradio');
    expect(months).toHaveLength(12);
    expect([months[0].textContent, months[1].textContent, months[11].textContent]).toEqual(['November 2026', 'October 2026', 'December 2025']);
    expect(months[0].getAttribute('aria-checked')).toBe('true');
    await user.click(months[1]);
    expect(window.location.hash).toBe('#/spend?by=operation&month=2026-10');
    await user.click(await screen.findByRole('button', { name: 'Month: October 2026' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'November 2026' }));
    expect(window.location.hash).toBe('#/spend?by=operation');
  });

  it('lists a month older than a year last in the month menu', async () => {
    const { user } = renderWithApp({ routes: [only('2024-03', [row('support', '2024-03-02', 40)])], hash: '#/spend?month=2024-03' });
    await user.click(await screen.findByRole('button', { name: 'Month: March 2024' }));
    const months = await screen.findAllByRole('menuitemradio');
    expect(months).toHaveLength(13);
    expect([months[12].textContent, months[12].getAttribute('aria-checked')]).toEqual(['March 2024', 'true']);
  });

  it('builds the filter from Group and Operation, keeps it in the address, and opens the calls behind a number with it', async () => {
    const { calls, user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    await screen.findByText('$500.00');
    expect(screen.getByRole('link', { name: 'Calls of support' }).getAttribute('href'))
      .toBe('#/calls?group=support&since=2026-11-01&until=2026-12-01');

    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const pop = await screen.findByRole('dialog', { name: 'Add filter' });
    expect(within(within(pop).getByRole('combobox', { name: 'Field' })).getAllByRole('option').map((o) => o.textContent)).toEqual(['Group', 'Operation']);
    await user.selectOptions(within(pop).getByRole('combobox', { name: 'Field' }), 'operation');
    await user.type(within(pop).getByRole('textbox', { name: 'Value' }), 'support.reply');
    await user.click(within(pop).getByRole('button', { name: 'Add' }));
    expect(window.location.hash).toBe('#/spend?operation=support.reply');
    expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('operation') === 'support.reply')).toBe(true);
    expect((await screen.findByRole('link', { name: 'Calls of support' })).getAttribute('href'))
      .toBe('#/calls?operation=support.reply&group=support&since=2026-11-01&until=2026-12-01');

    await user.click(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: Operation is support.reply' }));
    expect(window.location.hash).toBe('#/spend');
    expect(screen.queryByRole('group', { name: 'Filters' })).toBeNull();
  });

  it('shows the filter of the address as chips, a value with a space too, and keeps the month and the dimension through a change', async () => {
    const { calls, user } = renderWithApp({ routes: [spend], hash: '#/spend?by=operation&month=2026-11&group=my%20team&operation=support.reply' });
    const chips = await screen.findByRole('group', { name: 'Filters' });
    expect(within(chips).getAllByRole('button', { name: /^Remove filter/ }).map((b) => b.getAttribute('aria-label')))
      .toEqual(['Remove filter: Group is my team', 'Remove filter: Operation is support.reply']);
    // The chips are drawn from the address, before the page's first request leaves: the test waits for it.
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/spend' && c.query.get('group') === 'my team' && c.query.get('operation') === 'support.reply')).toBe(true));
    await user.click(within(chips).getByRole('button', { name: 'Remove filter: Group is my team' }));
    expect(window.location.hash).toBe('#/spend?by=operation&month=2026-11&operation=support.reply');
  });

  it("names a breakdown row with a plain link to its record's page, links its calls on the number, and picks it for the chart with the button beside it", async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    const table = await screen.findByRole('table', { name: 'Spend by group' });
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Group', 'Calls', 'Spend', 'Share', 'vs Oct', 'Chart']);
    // The last column's header is for a screen reader and the columns menu: no word is drawn over its buttons.
    const chart = within(table).getByRole('columnheader', { name: 'Chart' });
    expect([...chart.querySelectorAll('*')].filter((e) => e.textContent === 'Chart' && !e.children.length).map((e) => e.className)).toEqual(['sr']);
    // The name is the kit's text link, in the row's title cell, with all of it in its tooltip.
    const name = within(table).getByRole('link', { name: 'support' });
    expect([name.className, name.getAttribute('href'), name.getAttribute('title')]).toEqual(['ent sp-key', '#/operations?group=support', 'support']);
    expect(name.closest('th')!.classList.contains('dtbl-title')).toBe(true);
    expect(within(table).getByRole('link', { name: 'Calls of support' }).getAttribute('href')).toBe('#/calls?group=support&since=2026-11-01&until=2026-12-01');
    const tr = rowOf(name);
    expect([valueOf(tr, 1), valueOf(tr, 2), valueOf(tr, 4)]).toEqual(['20', '$300.00', '+100.0%']);
    expect(valueOf(tr, 3)).toContain('60%');
    // No chip in the row: its name is plain text, not a tag, and its totals are plain numbers.
    expect(tr.querySelector('.chip')).toBeNull();
    const pick = screen.getByRole('button', { name: 'Show support on the chart' });
    expect(pick.getAttribute('aria-pressed')).toBe('false');
    // It is the kit's small ghost button with its icon alone: named, with a tooltip that says what it does, and a
    // 28px square by the sheet (jsdom lays nothing out).
    expect([pick.className, pick.getAttribute('title'), pick.querySelector('svg') !== null]).toEqual(['btn gh sm sp-pick', 'Show support on the chart', true]);
    expect(await cssOf('spend.css')).toMatch(/\.spend \.sp-pick\{width:28px;padding:0;justify-content:center\}/);
    expect(tr.classList.contains('sp-on')).toBe(false);
    await user.click(pick);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Show support on the chart' }).getAttribute('aria-pressed')).toBe('true'));
    // The row of the key on the chart is marked for the tint, and is not the table's open row: that would scroll the page to it.
    const on = rowOf(screen.getByRole('button', { name: 'Show support on the chart' }));
    expect([on.classList.contains('sp-on'), on.getAttribute('aria-current')]).toEqual([true, null]);
    expect(table.querySelectorAll('.sp-on')).toHaveLength(1);
    expect(countOf()).toBe('2 groups');
  });

  it('names a model in the text face, as every name is', async () => {
    const models: FixtureRoute = { ...spend, reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith('2026-11') ? [row('large-1', '2026-11-02', 40)] : [] } }) };
    renderWithApp({ routes: [models], hash: '#/spend?by=model' });
    const name = await screen.findByRole('link', { name: 'large-1' });
    expect([name.className, name.getAttribute('href')]).toEqual(['ent sp-key', '#/models/large-1']);
    expect(countOf()).toBe('1 model');
  });

  it('names a caller and a variant in plain words, and draws an en dash where there is nothing to compare', async () => {
    renderWithApp({ routes: [spend], hash: '#/spend?by=caller' });
    const web = rowOf(await screen.findByRole('button', { name: 'Show checkout-web on the chart' }));
    const key = web.querySelector('.sp-key')!;
    expect([key.tagName, key.textContent, key.classList.contains('mono')]).toEqual(['SPAN', 'checkout-web', false]);
    expect(valueOf(web, 4)).toBe(NONE); // October has no callers
    expect(countOf()).toBe('2 callers'); // the row with no caller is not counted
  });

  it('draws a breakdown of rows with no key as a table with no count, never as an empty state', async () => {
    const refused: FixtureRoute = { ...spend, reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith('2026-11') ? [row('', '2026-11-02', 0, 3)] : [] } }) };
    renderWithApp({ routes: [refused], hash: '#/spend?group=support' });
    const table = await screen.findByRole('table', { name: 'Spend by group' });
    expect(within(table).getByText('No group')).toBeTruthy();
    expect(countOf()).toBeUndefined();
    expect(screen.queryByText('No groups match')).toBeNull();
  });

  it('says where each cell goes in a phone row', async () => {
    renderWithApp({ routes: [spend], hash: '#/spend' });
    const tr = rowOf(await screen.findByRole('button', { name: 'Show support on the chart' }));
    const cls = (n: number) => tr.children[n].className;
    expect(tr.children[0].classList.contains('dtbl-title')).toBe(true);
    expect(cls(2)).toContain('dtbl-aside'); // Spend ends the first line
    for (const n of [1, 3, 4]) {
      expect(cls(n)).toContain('dtbl-named'); // Calls, Share and the change say what they are on the second line
      expect(cls(n)).not.toContain('hide-phone');
    }
  });

  it('hides a column and makes the rows compact, and keeps both', async () => {
    const { user } = renderWithApp({ routes: [spend], hash: '#/spend' });
    const table = await screen.findByRole('table', { name: 'Spend by group' });
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const menu = await screen.findByRole('dialog', { name: 'Columns' });
    expect((within(menu).getByRole('checkbox', { name: 'Group' }) as HTMLInputElement).disabled).toBe(true);
    await user.click(within(menu).getByRole('checkbox', { name: 'Calls' }));
    expect(within(table).queryByRole('columnheader', { name: 'Calls' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Columns, 1 hidden' })).toBeTruthy();
    expect(JSON.parse(localStorage.getItem('bobr-cols:spend')!)).toEqual(['calls']);
    await user.keyboard('{Escape}');

    await user.click(screen.getByRole('button', { name: 'Row height: Comfortable' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Compact' }));
    expect(table.classList.contains('compact')).toBe(true);
    expect(screen.getByRole('button', { name: 'Row height: Compact' })).toBeTruthy();
    expect(JSON.parse(localStorage.getItem('bobr-density:spend')!)).toBe('compact');
  });

  it('shows a skeleton while the first read is on its way, with the toolbar already there', async () => {
    renderWithApp({ routes: [pending], hash: '#/spend' });
    expect(await screen.findByRole('status', { name: 'Loading spend' })).toBeTruthy();
    expect(screen.getByRole('toolbar', { name: 'Spend' })).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Breakdown' })).toBeNull();
  });

  it('says when the read failed, and asks again on Try again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/spend',
      reply: (req) => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the ledger is down' } } } : spend.reply(req, null)),
    };
    const { user } = renderWithApp({ routes: [flaky], hash: '#/spend' });
    expect(await screen.findByText('Spend did not load')).toBeTruthy();
    expect(screen.getByText('the ledger is down')).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('$500.00')).toBeTruthy();
  });

  it('sends a project with no spend at all to its first call', async () => {
    renderWithApp({ routes: [{ ...spend, reply: () => ({ body: { rows: [] } }) }], hash: '#/spend' });
    expect(await screen.findByText('No spend yet')).toBeTruthy();
    expect(screen.getByText('Every call that goes through the gateway shows here with what it cost.')).toBeTruthy();
    const first = screen.getByRole('link', { name: 'Send your first call' });
    expect([first.getAttribute('href'), first.className]).toEqual(['#/quickstart', 'btn pri']);
    // The state is the page: no figures, no chart, no breakdown. The toolbar stays, so another month is one press away.
    expect(screen.queryByText('Spent this month')).toBeNull();
    expect(screen.queryByRole('heading', { name: 'Daily spend' })).toBeNull();
    expect(screen.queryByRole('heading', { name: 'Breakdown' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Previous month' })).toBeTruthy();
    expect(document.body.textContent).not.toContain('Nothing to show');
  });

  it('shows the same state in the emptied demo', async () => {
    renderWithApp({ routes: [spend], search: 'fixture=empty', hash: '#/spend' });
    expect(await screen.findByText('No spend yet')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Send your first call' })).toBeTruthy();
  });

  it('keeps the figures and the chart when only this month is empty, and offers the month before', async () => {
    const { user } = renderWithApp({ routes: [only('2026-10', [row('support', '2026-10-04', 80)])], hash: '#/spend' });
    expect(await screen.findByText('No spend in November yet')).toBeTruthy();
    expect(screen.getByText('Calls made this month show here with what they cost.')).toBeTruthy();
    expect(screen.getByText('Spent this month')).toBeTruthy();
    expect(screen.getByText(/October closed at \$80\.00/)).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Daily spend' })).toBeTruthy();
    // The state sits in the Breakdown card.
    const card = screen.getByRole('heading', { name: 'Breakdown' }).closest('.card') as HTMLElement;
    expect(within(card).getByText('No spend in November yet')).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Send your first call' })).toBeNull();
    await user.click(within(card).getByRole('button', { name: 'See October' }));
    expect(window.location.hash).toBe('#/spend?month=2026-10');
  });

  it('says a past month had no spend, in the Breakdown card when the month before it had some', async () => {
    const { user } = renderWithApp({ routes: [only('2026-09', [row('support', '2026-09-04', 80)])], hash: '#/spend?month=2026-10' });
    const title = await screen.findByText('No spend in October 2026');
    expect(title.closest('.card')).toBeTruthy();
    expect(screen.getByText('No call went through the gateway that month.')).toBeTruthy();
    expect(screen.getByText('Spent in October 2026')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Back to this month' }));
    expect(window.location.hash).toBe('#/spend');
  });

  it('says when the filter matches nothing, and clears it', async () => {
    const { user } = renderWithApp({ routes: [{ ...spend, reply: () => ({ body: { rows: [] } }) }], hash: '#/spend?by=operation&group=nope' });
    expect(await screen.findByText('No operations match')).toBeTruthy();
    expect(screen.getByText('Nothing matches these filters.')).toBeTruthy();
    expect(screen.getByText('Nothing spent on Oct 1\u201323')).toBeTruthy();  // the same days of last month: the figures stay
    // An all-zero month keeps its chart, the kit's empty scale with the lines on its $0 baseline.
    const chart = screen.getByRole('img', { name: /^Daily spend/ });
    expect([...chart.querySelectorAll('g > text:not(.ch-x)')].map((t) => t.textContent)).toEqual(['$0', '$1', '$2', '$3']);

    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(window.location.hash).toBe('#/spend?by=operation');
    expect(await screen.findByText('No spend yet')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
  });

  it('keeps the last answer on screen while the read without the filter is on its way, and never says a project has no spend meanwhile', async () => {
    const waiting: (() => void)[] = [];
    // The overview's reads are by day. The read for the count on the Tenants tab, which has no interval, answers at once.
    const slow: FixtureRoute = {
      ...spend,
      reply: (req) => (req.query.has('group') || !req.query.has('interval')
        ? { body: { rows: [] } }
        : new Promise((answer) => { waiting.push(() => answer(spend.reply(req, null))); })),
    };
    const { user } = renderWithApp({ routes: [slow], hash: '#/spend?group=nope' });
    await user.click(await screen.findByRole('button', { name: 'Clear filters' }));
    expect(window.location.hash).toBe('#/spend');
    await waitFor(() => expect(waiting).toHaveLength(2)); // both months are asked again, without the filter
    expect(screen.queryByText('No spend yet')).toBeNull();
    expect(screen.getByRole('heading', { name: 'Breakdown' })).toBeTruthy();
    for (const answer of waiting) answer();
    expect(await screen.findByText('$500.00')).toBeTruthy();
    expect(screen.queryByText('No groups match')).toBeNull();
  });

  it('keeps the month, the dimension and the chosen key when the filter is cleared', async () => {
    const none: FixtureRoute = { ...spend, reply: (req) => ({ body: { rows: req.query.has('group') ? [] : ROWS.operation['2026-11'] } }) };
    const { user } = renderWithApp({ routes: [none], hash: '#/spend?by=operation&month=2026-10&key=support.reply&group=nope&operation=x' });
    await user.click(await screen.findByRole('button', { name: 'Clear filters' }));
    expect(window.location.hash).toBe('#/spend?by=operation&month=2026-10&key=support.reply');
  });
});
