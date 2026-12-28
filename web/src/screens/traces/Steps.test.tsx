// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { money } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { AGENT_DETAIL, AGENT_TRACE, fixtures } from './fixtures';

// An address from before the split, where tab= was the view: it still opens the totals.
const HASH = `#/traces/t/${AGENT_TRACE}?tab=steps`;
const table = () => screen.findByRole('table', { name: 'Step totals' });
const bodyRows = (t: HTMLElement) => within(t).getAllByRole('row').slice(1);
const names = (t: HTMLElement) => bodyRows(t).map((r) => within(r).getByRole('rowheader').textContent);
// cells are a row's values after its name. A cell also holds its column's name, for the phone's row.
const cells = (row: HTMLElement) => within(row).getAllByRole('cell').map((c) => (c.querySelector('.dtbl-v') ?? c).textContent);

describe('trace view: step totals', () => {
  it('lists execute_tool refund with 1 error', async () => {
    renderWithApp({ routes: fixtures, hash: HASH });
    const t = await table();
    expect(within(t).getAllByRole('columnheader').map((th) => th.textContent)).toEqual(['Name', 'Type', 'Count', 'Errors', 'p95', 'Total', 'Cost']);
    expect(names(t)).toEqual(['invoke_agent support-bot', 'chat', 'execute_tool lookup_order', 'retrieval', 'execute_tool refund']);
    const refund = bodyRows(t)[4];
    expect(cells(refund)).toEqual(['Tool', '1', '1', '100\u00a0ms', '100\u00a0ms', money(0)]);
    const errors = within(refund).getAllByRole('cell')[2];
    expect(errors.querySelector('.dtbl-bad')?.textContent).toBe('1');
    expect(within(refund).getAllByRole('cell')[0].querySelector('.chip svg')).toBeTruthy(); // the type's icon, in its chip
    expect(within(bodyRows(t)[2]).getAllByRole('cell')[2].querySelector('.dtbl-bad')).toBeNull(); // no red at 0
    expect(cells(bodyRows(t)[1])).toEqual(['Model call', '2', '0', '2.2\u00a0s', '3.0\u00a0s', money(0.026967)]);
    // The view switch says where the page is, and the totals take the whole body: no step is shown beside them.
    expect(within(screen.getByRole('group', { name: 'View' })).getByRole('button', { name: 'Step totals' }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.queryByRole('region', { name: 'Step' })).toBeNull();
  });

  it('a phone row is the name and its total, then the count, the errors and the cost after their labels', async () => {
    renderWithApp({ routes: fixtures, hash: HASH });
    const chat = bodyRows(await table())[1];
    const [type, count, errors, p95, total, cost] = within(chat).getAllByRole('cell');
    expect([type, p95].map((c) => c.classList.contains('hide-phone'))).toEqual([true, true]);
    expect(total.classList.contains('dtbl-aside')).toBe(true);
    expect([count, errors, cost].map((c) => c.classList.contains('dtbl-named'))).toEqual([true, true, true]);
    expect([count, errors, cost].map((c) => c.querySelector('.dtbl-lbl')?.textContent)).toEqual(['Count', 'Errors', 'Cost']);
    expect(type.classList.contains('dtbl-named')).toBe(false); // the chip says what it is
  });

  it('a column header sorts the steps, highest first', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const t = await table();
    const total = within(t).getByRole('button', { name: 'Total' });
    const th = total.closest('th')!;
    expect(th.hasAttribute('aria-sort')).toBe(false); // the API's order first
    await user.click(total);
    expect(names(t)).toEqual(['invoke_agent support-bot', 'chat', 'retrieval', 'execute_tool lookup_order', 'execute_tool refund']);
    expect(th.getAttribute('aria-sort')).toBe('descending');
    await user.click(total);
    expect(names(t)).toEqual(['execute_tool refund', 'execute_tool lookup_order', 'retrieval', 'chat', 'invoke_agent support-bot']);
    expect(th.getAttribute('aria-sort')).toBe('ascending');
    const errors = within(t).getByRole('button', { name: 'Errors' });
    await user.click(errors);
    expect(names(t)[0]).toBe('execute_tool refund');
    expect(errors.closest('th')!.getAttribute('aria-sort')).toBe('descending');
    expect(th.hasAttribute('aria-sort')).toBe(false);
    // Name and Type do not sort: the five numbers do.
    expect(within(t).getAllByRole('columnheader').filter((h) => h.querySelector('button')).map((h) => h.textContent)).toEqual(['Count', 'Errors', 'p95', 'Total', 'Cost']);
  });

  it('writes every cost of the column with one precision', async () => {
    // One step cost under a cent: every row has its four decimals (the kit's costDecimals), so the digits end on
    // one edge. The trace's own steps hold none, so its costs keep their cents.
    const [first, second, ...rest] = AGENT_DETAIL.steps;
    const steps = [{ ...first, cost_usd: 0.25 }, { ...second, cost_usd: 0.0042 }, ...rest.map((s) => ({ ...s, cost_usd: 0 }))];
    const cheap: FixtureRoute = { method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`, reply: () => ({ body: { ...AGENT_DETAIL, steps } }) };
    renderWithApp({ routes: [cheap, ...fixtures], hash: HASH });
    expect(bodyRows(await table()).map((r) => cells(r).at(-1))).toEqual(steps.map((s) => money(s.cost_usd, 4)));
    expect(cells(bodyRows(await table())[0]).at(-1)).toBe('$0.2500');
  });

  it('a trace with no totals says so and goes back to the tree', async () => {
    const none: FixtureRoute = { method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`, reply: () => ({ body: { ...AGENT_DETAIL, steps: [] } }) };
    const { user } = renderWithApp({ routes: [none, ...fixtures], hash: HASH });
    expect(await screen.findByText('No step totals yet')).toBeTruthy();
    expect(screen.getByText("Totals are counted from the trace's summary, which is not built yet.")).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Show the tree' }));
    expect(await screen.findByRole('list', { name: 'Steps' })).toBeTruthy();
    expect(location.hash).toBe(`#/traces/t/${AGENT_TRACE}`);
  });
});
