// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import type { SessionSummary, UserSummary } from './list';

const NOW = new Date('2026-11-24T10:20:00Z');
const HOUR = 3_600_000;

const U7: UserSummary = {
  user_id: 'user-7', traces: 12, sessions: 2, cost_usd: 0.0456, errors: 3, first_at: '2026-11-23T12:00:00Z', last_at: '2026-11-24T08:20:00Z',
};
const U8: UserSummary = { ...U7, user_id: 'user-8', traces: 4, sessions: 1, cost_usd: 1.25, errors: 0, last_at: '2026-11-24T10:19:30Z' };
const SESSIONS: SessionSummary[] = [
  { session_id: 'sess-42', first_at: '2026-11-24T08:00:00Z', last_at: '2026-11-24T08:20:00Z', traces: 2, calls: 3, cost_usd: 0.0123, errors: 1, user_id: 'user-7' },
  { session_id: 'sess-99', first_at: '2026-11-24T07:20:00Z', last_at: '2026-11-24T07:20:00Z', traces: 0, calls: 1, cost_usd: 0.0021, errors: 0, user_id: 'user-7' },
];

const routes: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/users', reply: () => ({ body: { users: [U7, U8] } }) },
  {
    method: 'GET',
    path: /^\/admin\/v1\/users\/(.+)$/,
    reply: (_req, m) => (m![1] === 'user-7'
      ? { body: { user: U7, sessions: SESSIONS } }
      : { status: 404, body: { error: { code: 'not_found', message: `user ${decodeURIComponent(m![1])} is not stored` } } }),
  },
];

// rowsOf are a table's rows: not its header.
const rowsOf = (table: HTMLElement) => [...table.querySelectorAll<HTMLElement>('tbody > tr.dtbl-row')];
// cells are a row's values after its title: a cell also holds its column's name, for the phone's row.
const cells = (row: HTMLElement) => within(row).getAllByRole('cell').map((c) => (c.querySelector('.dtbl-v') ?? c).textContent);
// fact is the value of a fact by its label.
const fact = (label: string) => screen.getByText(label, { selector: 'dt' }).nextElementSibling as HTMLElement;

describe('users', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  it('lists users under the toolbar, in the table', async () => {
    const { calls, user } = renderWithApp({ routes, hash: '#/traces/users' });
    const table = await screen.findByRole('table', { name: 'Users' });
    expect(within(table).getAllByRole('columnheader').map((th) => th.textContent))
      .toEqual(['Status', 'User', 'Traces', 'Sessions', 'Cost', 'Errors', 'Last seen']);
    const rows = rowsOf(table);
    expect(rows.map((r) => [within(r).getByRole('rowheader').textContent, ...cells(r)])).toEqual([
      ['user-7', '', '12', '2', '$0.05', '3', '2 h ago'],
      ['user-8', '', '4', '1', '$1.25', '0', 'just now'],
    ]);
    expect(within(rows[0]).getByRole('img', { name: '3 errors' }).getAttribute('data-tone')).toBe('fail');
    expect(within(rows[1]).getByRole('img', { name: 'No errors' }).getAttribute('data-tone')).toBe('ok');
    expect(rows[0].querySelector('.dtbl-bad')!.textContent).toBe('3');
    expect(within(rows[0]).getByRole('link', { name: 'user-7' }).getAttribute('href')).toBe('#/traces/users/user-7');

    // the same toolbar without a filter or a search: the users route reads neither
    const bar = screen.getByRole('toolbar', { name: 'Users' });
    expect(within(within(bar).getByRole('group', { name: 'Scope' })).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')]))
      .toEqual([['All', 'false'], ['Sessions', 'false'], ['Users', 'true']]);
    expect(within(bar).queryByRole('button', { name: 'Add filter' })).toBeNull();
    expect(within(bar).queryByRole('textbox')).toBeNull();
    expect(within(bar).getByRole('button', { name: 'Columns' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: 'Traces' })).toBeNull();
    expect(screen.queryByRole('list', { name: 'User cards' })).toBeNull();
    expect(document.querySelector('.lbody-foot [role="status"]')?.textContent).toBe('2 users');

    const sent = () => calls.filter((c) => c.path === '/admin/v1/users');
    expect(Date.parse(sent()[0].query.get('since')!)).toBe(NOW.getTime() - 24 * HOUR);
    expect(sent()[0].query.get('limit')).toBe('50');
    await user.click(within(bar).getByRole('button', { name: 'Time range: Last 24 hours' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last hour' }));
    await waitFor(() => expect(sent()).toHaveLength(2));
    expect(Date.parse(sent()[1].query.get('since')!)).toBe(NOW.getTime() - HOUR);
    expect(location.hash).toBe('#/traces/users?range=1h');
  });

  it('a press on a row opens the user', async () => {
    const { user } = renderWithApp({ routes, hash: '#/traces/users' });
    const table = await screen.findByRole('table', { name: 'Users' });
    await user.click(within(rowsOf(table)[0]).getByText('2 h ago'));
    expect(location.hash).toBe('#/traces/users/user-7');
  });

  it('a phone row is two lines: the user with Last seen, then their totals by name', async () => {
    renderWithApp({ routes, hash: '#/traces/users' });
    const table = await screen.findByRole('table', { name: 'Users' });
    const cellOf = (header: string) => within(rowsOf(table)[0]).getAllByRole('cell').find((c) => c.querySelector('.dtbl-lbl')?.textContent === header)!;
    expect(cellOf('Last seen').classList.contains('dtbl-aside')).toBe(true);
    for (const h of ['Traces', 'Sessions', 'Cost', 'Errors']) expect(cellOf(h).classList.contains('dtbl-named'), h).toBe(true);
  });

  it('an empty range says what a user is and offers the longest range', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/users', reply: () => ({ body: { users: [] } }) };
    renderWithApp({ routes: [none], hash: '#/traces/users?range=7d' });
    const empty = (await screen.findByText('No users in the last 7 days')).closest('.empty')!;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('A user is every trace sent with the same user id.');
    expect([...empty.querySelectorAll('.empty-a > *')].map((a) => [a.textContent, a.getAttribute('href')]))
      .toEqual([['Show the last 30 days', '#/traces/users?range=30d']]);
  });

  it('another range whose first page fails takes the rows of the range before away, and says what went wrong', async () => {
    let fail = false;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/users',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'The trace store is not reachable.' } } } : { body: { users: [U7, U8] } }),
    };
    const { user } = renderWithApp({ routes: [flaky], hash: '#/traces/users' });
    await screen.findByRole('table', { name: 'Users' });
    fail = true;
    await user.click(screen.getByRole('button', { name: 'Time range: Last 24 hours' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last hour' }));
    const down = await screen.findByRole('alert');
    expect(down.querySelector('.empty-t')?.textContent).toBe('Users did not load');
    expect(down.textContent).toContain('The trace store is not reachable.');
    expect(screen.queryByRole('table', { name: 'Users' })).toBeNull();
    expect(document.querySelector('.lbody-foot')).toBeNull();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table', { name: 'Users' })).toBeTruthy();
  });

  it('a user shows totals and sessions and links to their traces', async () => {
    renderWithApp({ routes, hash: '#/traces/users/user-7' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    const header = screen.getByRole('heading', { name: 'user-7' }).closest('header')!;
    const crumb = within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getAllByRole('link').at(-1)!;
    expect([crumb.textContent, crumb.getAttribute('href')]).toEqual(['Users', '#/traces/users']);
    expect(within(header).getByText('3 errors')).toBeTruthy();
    for (const name of ['Traces, 12', 'Errors, 3']) expect(screen.getByRole('link', { name })).toBeTruthy();
    for (const name of ['Sessions, 2', 'Cost, $0.05']) expect(screen.getByRole('group', { name })).toBeTruthy();
    expect(fact('First seen').textContent).toMatch(/^Nov 23, \d\d:\d\d UTC$/);
    expect(fact('Last seen').textContent).toMatch(/^Nov 24, \d\d:\d\d UTC$/);

    // their traces: the trace list at this user, from their first time on
    const traces = within(header).getByRole('link', { name: 'Traces of this user' }).getAttribute('href')!;
    expect(traces).toMatch(/^#\/traces\?/);
    const asked = new URLSearchParams(traces.split('?')[1]);
    expect([asked.get('q'), asked.get('since')]).toEqual(['user:user-7', '2026-11-23T12:00:00Z']);
    expect(new URLSearchParams(screen.getByRole('link', { name: 'Errors, 3' }).getAttribute('href')!.split('?')[1]).get('q')).toBe('user:user-7 status:error');

    // the sessions table without its User column, in a card inside the column
    expect(within(table).getAllByRole('columnheader').map((th) => th.textContent))
      .toEqual(['Status', 'Session', 'First (UTC)', 'Last', 'Traces', 'Calls', 'Cost', 'Errors']);
    expect(within(table).getAllByRole('rowheader').map((th) => th.textContent)).toEqual(['sess-42', 'sess-99']);
    expect(within(table).getByRole('link', { name: 'sess-99' }).getAttribute('href')).toBe('#/traces/sessions/sess-99');
    expect(table.closest('.card')).toBeTruthy();
    expect(document.querySelector('.tl-section')).toBeNull();
  });

  it('a user with no session says so and links to their traces', async () => {
    const alone: FixtureRoute = { method: 'GET', path: '/admin/v1/users/user-7', reply: () => ({ body: { user: { ...U7, sessions: 0 }, sessions: [] } }) };
    renderWithApp({ routes: [alone, ...routes], hash: '#/traces/users/user-7' });
    expect(await screen.findByText('No sessions for this user')).toBeTruthy();
    expect(screen.getByText('Their traces were sent without a session id.')).toBeTruthy();
    expect(screen.getAllByRole('link', { name: 'Traces of this user' })).toHaveLength(2); // the header's and the empty state's
  });

  it('a missing user shows the 404 message', async () => {
    renderWithApp({ routes, hash: '#/traces/users/user-0' });
    expect(await screen.findByText('user user-0 is not stored')).toBeTruthy();
  });
});
