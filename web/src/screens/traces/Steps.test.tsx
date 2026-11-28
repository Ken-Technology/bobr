// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { money } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { AGENT_TRACE, fixtures } from './fixtures';

const HASH = `#/traces/t/${AGENT_TRACE}?tab=steps`;
const table = () => screen.findByRole('table', { name: 'Steps' });
const bodyRows = (t: HTMLElement) => [...t.querySelectorAll('tbody tr')] as HTMLElement[];
const names = (t: HTMLElement) => bodyRows(t).map((r) => r.querySelector('.tv-st-name')?.textContent);

describe('trace view: steps', () => {
  it('steps list execute_tool refund with 1 error', async () => {
    renderWithApp({ routes: fixtures, hash: HASH });
    const t = await table();
    expect(names(t)).toEqual(['invoke_agent support-bot', 'chat', 'execute_tool lookup_order', 'retrieval', 'execute_tool refund']);
    const refund = bodyRows(t)[4];
    const cells = [...refund.querySelectorAll('td')].map((td) => td.textContent);
    expect(cells).toEqual(['tool', 'execute_tool refund', '1', '1', '100 ms', '100 ms', money(0)]);
    expect(refund.querySelectorAll('td')[3].querySelector('.st.fail')?.textContent).toBe('1');
    expect(refund.querySelector('td svg')).toBeTruthy(); // the type icon
    expect(bodyRows(t)[2].querySelectorAll('td')[3].querySelector('.fail')).toBeNull(); // no tone at 0
    const chat = [...bodyRows(t)[1].querySelectorAll('td')].map((td) => td.textContent);
    expect(chat).toEqual(['generation', 'chat', '2', '0', '2.2 s', '3.0 s', money(0.026967)]);
  });

  it('a column header sorts the steps', async () => {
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
  });
});
