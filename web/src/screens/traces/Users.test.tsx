// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { NONE } from '../../lib/format';
import { summary } from './fixtures_list';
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
    // No errors is the table's dash, not a 0.
    expect(rows.map((r) => [within(r).getByRole('rowheader').textContent, ...cells(r)])).toEqual([
      ['user-7', '', '12', '2', '$0.05', '3', '2\u00a0h\u00a0ago'],
      ['user-8', '', '4', '1', '$1.25', NONE, 'just now'],
    ]);
    // Their failing traces could not be read here (the fixture has no trace route), so a user with errors is an
    // error, as the server counts it.
    expect((await within(rows[0]).findByRole('img', { name: '3 errors' })).getAttribute('data-tone')).toBe('fail');
    expect(within(rows[1]).getByRole('img', { name: 'No errors' }).getAttribute('data-tone')).toBe('ok');
    // The counts are plain numbers at the right of their columns, the errors too. The cost is a measure, so it is
    // the kit's chip, as on the sessions and the trace lists, at the right of its column and neutral.
    const chips = [...table.querySelectorAll('td .chip')];
    expect(chips.map((c) => c.textContent)).toEqual(['$0.05', '$1.25']);
    for (const c of chips) expect(c.closest('td')!.classList.contains('r')).toBe(true);
    expect(table.querySelector('td .chip.fail, td .chip.warn')).toBeNull();
    for (const row of rows) expect(within(row).getAllByRole('cell').slice(1, 5).map((c) => c.classList.contains('r'))).toEqual([true, true, true, true]);
    expect(table.querySelector('.dtbl-bad')).toBeNull();
    expect(within(rows[0]).getByRole('link', { name: 'user-7' }).getAttribute('href')).toBe('#/traces/users/user-7');

    // the same toolbar as the sessions list: the scope, the saved views, the range, the search, Add filter
    const bar = screen.getByRole('toolbar', { name: 'Users' });
    expect(screen.getByRole('link', { name: 'Send a call' }).closest('.hdr-bar .acts')).toBeTruthy(); // the header's button, as on Traces
    const order = [
      within(bar).getByRole('button', { name: 'View: All traces' }),
      within(bar).getByRole('button', { name: 'Time range: Last 24 hours' }),
      within(bar).getByRole('group', { name: 'Scope' }),
      within(bar).getByRole('textbox', { name: 'Search users' }),
      within(bar).getByRole('button', { name: 'Add filter' }),
      within(bar).getByRole('button', { name: 'Columns' }),
    ];
    for (let i = 1; i < order.length; i++) {
      expect(order[i - 1].compareDocumentPosition(order[i]) & Node.DOCUMENT_POSITION_FOLLOWING, String(i)).toBeTruthy();
    }
    expect(within(within(bar).getByRole('group', { name: 'Scope' })).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')]))
      .toEqual([['All', 'false'], ['Sessions', 'false'], ['Users', 'true']]);
    expect(within(bar).getByRole('button', { name: 'Columns' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: 'Traces' })).toBeNull();
    expect(screen.queryByRole('list', { name: 'User cards' })).toBeNull();
    expect(document.querySelector('.lbody-foot [role="status"]')?.textContent).toBe('2 users');
    expect(document.querySelector('.lbody-foot .lbody-more')?.textContent).toBe('In the last 24 hours');

    const sent = () => calls.filter((c) => c.path === '/admin/v1/users');
    expect(Date.parse(sent()[0].query.get('since')!)).toBe(NOW.getTime() - 24 * HOUR);
    expect(sent()[0].query.get('limit')).toBe('50');
    await user.click(within(bar).getByRole('button', { name: 'Time range: Last 24 hours' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last hour' }));
    await waitFor(() => expect(sent()).toHaveLength(2));
    expect(Date.parse(sent()[1].query.get('since')!)).toBe(NOW.getTime() - HOUR);
    expect(location.hash).toBe('#/traces/users?range=1h');
  });

  it('writes every cost of the column with one precision', async () => {
    // What a user cost is a total over the range, so it has two decimals. One user cost under a cent: every row
    // has that amount's four (the kit's totalDecimals).
    const cheap: UserSummary = { ...U8, user_id: 'user-9', cost_usd: 0.0042 };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/users', reply: () => ({ body: { users: [U7, U8, cheap] } }) };
    renderWithApp({ routes: [list], hash: '#/traces/users' });
    const chips = [...(await screen.findByRole('table', { name: 'Users' })).querySelectorAll('td .chip')];
    expect(chips.map((c) => c.textContent)).toEqual(['$0.0456', '$1.2500', '$0.0042']);
    expect(chips.map((c) => c.className)).toEqual(['chip nums', 'chip nums', 'chip nums']);
  });

  it('a user\'s status is the worst of their traces: one whose failing traces all went on recovered', async () => {
    // user-7 has three errors: two steps of one trace and one of another, and both traces went on.
    const failing = [
      summary(2, { user_id: 'user-7', status: 'error', errors: 2, failed_steps: ['search'], root_status: 'ok' }),
      summary(3, { user_id: 'user-7', status: 'error', errors: 1, failed_steps: ['search'], root_status: 'ok' }),
    ];
    const traces: FixtureRoute = { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: failing } }) };
    const { calls } = renderWithApp({ routes: [traces, ...routes], hash: '#/traces/users' });
    const table = await screen.findByRole('table', { name: 'Users' });
    expect((await within(rowsOf(table)[0]).findByRole('img', { name: 'Recovered' })).getAttribute('data-tone')).toBe('warn');
    expect(within(rowsOf(table)[1]).getByRole('img', { name: 'No errors' })).toBeTruthy();
    const asked = calls.filter((c) => c.path === '/admin/v1/traces');
    expect(asked.map((c) => [c.query.get('q'), c.query.get('limit')])).toEqual([['user:user-7 status:error', '200']]);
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

  it('has the field picker in its search, with the keys Add filter offers', async () => {
    const { user } = renderWithApp({ routes, hash: '#/traces/users' });
    await screen.findByRole('table', { name: 'Users' });
    await user.click(screen.getByRole('button', { name: 'Filter by a field' }));
    const menu = screen.getByRole('menu', { name: 'Filter by a field' });
    expect(within(menu).getAllByRole('menuitem').map((r) => r.querySelector('.pop-t')!.textContent)).toEqual(['Errors', 'Cost', 'Traces', 'Sessions']);
    await user.click(within(menu).getByRole('menuitem', { name: /^Errors/ }));
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Search users' }).value).toBe('errors:');
  });

  it('Add filter and the search read the rows in the browser: the users route takes no filter', async () => {
    const { calls, user } = renderWithApp({ routes, hash: '#/traces/users?range=7d' });
    const table = await screen.findByRole('table', { name: 'Users' });
    const sent = () => calls.filter((c) => c.path === '/admin/v1/users');
    const names = () => within(table).getAllByRole('rowheader').map((th) => th.textContent);
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const pop = await screen.findByRole('dialog', { name: 'Add filter' });
    expect(within(within(pop).getByRole('combobox', { name: 'Field' })).getAllByRole('option').map((o) => o.textContent))
      .toEqual(['Errors', 'Cost', 'Traces', 'Sessions']);
    await user.type(within(pop).getByRole('textbox', { name: 'Value' }), '0');
    await user.click(within(pop).getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(location.hash).toBe('#/traces/users?range=7d&q=errors%3A%3E0'));
    await waitFor(() => expect(names()).toEqual(['user-7']));
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: Errors > 0' })).toBeTruthy();
    expect(document.querySelector('.lbody-foot [role="status"]')?.textContent).toBe('1 of 2 users');
    // The server was asked once, for the range: no q ever goes to it.
    expect(sent()).toHaveLength(1);
    expect(sent()[0].query.has('q')).toBe(false);

    // A filter no user passes: the filtered empty state, and Clear filters leaves the range.
    location.hash = '#/traces/users?range=7d&q=cost%3A%3E5';
    expect(await screen.findByText('No users match')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Remove filter: Cost > $5.00' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(location.hash).toBe('#/traces/users?range=7d'));

    // The search looks in the user ids.
    await user.type(await screen.findByRole('textbox', { name: 'Search users' }), 'user-8');
    await waitFor(() => expect(within(screen.getByRole('table', { name: 'Users' })).getAllByRole('rowheader').map((th) => th.textContent)).toEqual(['user-8']));
    expect(location.hash).toBe('#/traces/users?range=7d&q=user-8');
    expect(sent().every((c) => !c.query.has('q'))).toBe(true);
  });

  it('a custom range is sent as its dates and named in the footer', async () => {
    const { calls } = renderWithApp({ routes, hash: '#/traces/users?since=2026-11-21T00%3A00%3A00Z&until=2026-11-28T00%3A00%3A00Z' });
    await screen.findByRole('table', { name: 'Users' });
    const asked = calls.find((c) => c.path === '/admin/v1/users')!.query;
    expect([asked.get('since'), asked.get('until')]).toEqual(['2026-11-21T00:00:00Z', '2026-11-28T00:00:00Z']);
    expect(screen.getByRole('button', { name: 'Time range: Nov 21, 00:00 - Nov 28, 00:00 UTC' }).textContent).toContain('Nov 21 to 27');
    expect(document.querySelector('.lbody-foot [role="status"]')?.textContent).toBe('2 users');
    expect(document.querySelector('.lbody-foot .lbody-more')?.textContent).toBe('From Nov 21 to 27');
  });

  it('an empty range says what a user is and offers the longest range', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/users', reply: () => ({ body: { users: [] } }) };
    renderWithApp({ routes: [none], hash: '#/traces/users?range=7d' });
    const empty = (await screen.findByText('No users in the last 7 days')).closest('.empty')!;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('A user is every trace sent with the same user id.');
    expect([...empty.querySelectorAll('.empty-a > *')].map((a) => [a.textContent, a.getAttribute('href')]))
      .toEqual([['Show the last 30 days', '#/traces/users?range=30d']]);
    expect(empty.querySelector('.empty-a > *')!.classList.contains('pri')).toBe(false); // the header's "Send a call" is the filled one
  });

  it('a project with no trace is the first run, not an empty range', async () => {
    const none: FixtureRoute[] = [
      { method: 'GET', path: '/admin/v1/users', reply: () => ({ body: { users: [] } }) },
      { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [] } }) },
    ];
    renderWithApp({ routes: none, hash: '#/traces/users' });
    const empty = (await screen.findByText('No users yet')).closest('.empty')!;
    expect([...empty.querySelectorAll('.empty-a > *')].map((a) => a.textContent)).toEqual(['Send a call', 'Read the quickstart']);
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(1);
  });

  it('on a phone the toolbar is the search and Filters, and the switch between traces, sessions and users is in the Filters sheet', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ routes, hash: '#/traces/users' });
      await screen.findByRole('table', { name: 'Users' });
      const bar = screen.getByRole('toolbar', { name: 'Users' });
      await waitFor(() => expect([...bar.children].slice(0, 2).map((c) => (c as HTMLElement).dataset.slot ?? c.className)).toEqual(['search', 'btn out tb-f']));
      await user.click(within(bar).getByRole('button', { name: 'Filters, 1 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      expect([...sheet.querySelectorAll('.tbs-l')].map((l) => l.textContent).slice(0, 3)).toEqual(['View', 'Time range', 'Show']);
      // No filter text: Clear filters has nothing to take away. The scope is the switch's to change.
      expect(within(sheet).getByRole('button', { name: 'Clear filters' })).toHaveProperty('disabled', true);
      await user.click(within(within(sheet).getByRole('group', { name: 'Scope' })).getByRole('button', { name: 'All' }));
      expect(location.hash).toBe('#/traces');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('on a phone Clear filters takes the filter away and stays on the users, in their range', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ routes, hash: '#/traces/users?range=7d&q=traces%3A%3E0' });
      await screen.findByRole('table', { name: 'Users' });
      await user.click(await screen.findByRole('button', { name: 'Filters, 2 set' }));
      await user.click(within(screen.getByRole('dialog', { name: 'Filters' })).getByRole('button', { name: 'Clear filters' }));
      expect(location.hash).toBe('#/traces/users?range=7d');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('says a range the server refuses in the list\'s place, with a way to reset it that keeps the filter', async () => {
    // Date.parse reads a time with no zone; the server takes RFC 3339 only. The users route reads no filter, so a
    // refusal is of the range, whatever the filter the browser applies.
    const message = 'since must be an RFC 3339 time, like 2026-01-02T15:04:05Z';
    const strict: FixtureRoute = {
      method: 'GET', path: '/admin/v1/users',
      reply: (req) => (req.query.get('since') === '2026-11-20T10:00' ? { status: 400, body: { error: { code: 'invalid', message } } } : { body: { users: [U7, U8] } }),
    };
    const { user } = renderWithApp({ routes: [strict, routes[1]], hash: '#/traces/users?since=2026-11-20T10:00&q=errors%3A%3E0' });
    const state = (await screen.findByText('This range was refused')).closest<HTMLElement>('.empty')!;
    expect(state.querySelector('.empty-b')?.textContent).toBe(message);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByText('This filter was refused')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
    const reset = within(state).getByRole('link', { name: 'Reset the range' });
    expect(reset.getAttribute('href')).toBe('#/traces/users?q=errors%3A%3E0');
    await user.click(reset);
    const table = await screen.findByRole('table', { name: 'Users' });
    expect(rowsOf(table)).toHaveLength(1); // user-7, the one with errors
    expect(screen.queryByText('This range was refused')).toBeNull();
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

  it('one move to another range with a browser filter asks the new range from its start, never with the old range\'s cursor', async () => {
    // Each range has two pages. The cursor of one range is refused by no one here: a route that took it for
    // another range would answer rows that belong to neither.
    const U9: UserSummary = { ...U7, user_id: 'user-9', errors: 2 };
    const U10: UserSummary = { ...U7, user_id: 'user-10', errors: 1 };
    const paged: FixtureRoute = {
      method: 'GET', path: '/admin/v1/users',
      reply: (req) => {
        const week = NOW.getTime() - Date.parse(req.query.get('since')!) > 48 * HOUR;
        const cursor = req.query.get('cursor');
        if (!cursor) return { body: week ? { users: [U9], next_cursor: 'week-2' } : { users: [U7], next_cursor: 'day-2' } };
        if (cursor === 'week-2' && week) return { body: { users: [U10] } };
        return { body: { users: [{ ...U8, user_id: `after ${cursor}`, errors: 5 }] } };
      },
    };
    const { calls } = renderWithApp({ routes: [paged], hash: '#/traces/users' });
    const names = () => within(screen.getByRole('table', { name: 'Users' })).getAllByRole('rowheader').map((th) => th.textContent);
    await waitFor(() => expect(names()).toEqual(['user-7']));
    expect(screen.getByRole('button', { name: 'Load 50 more' })).toBeTruthy();

    // A bookmark, or a jump of two entries in the history: the range and a filter the browser reads, at once.
    location.hash = '#/traces/users?range=7d&q=errors%3A%3E0';
    await waitFor(() => expect(names()).toEqual(['user-9', 'user-10']));
    const sent = calls.filter((c) => c.path === '/admin/v1/users').map((c) => [NOW.getTime() - Date.parse(c.query.get('since')!) > 48 * HOUR ? '7d' : '24h', c.query.get('cursor')]);
    expect(sent).toEqual([['24h', null], ['7d', null], ['7d', 'week-2']]);
    expect(document.querySelector('.lbody-foot [role="status"]')?.textContent).toBe('2 users');
  });

  it('a user shows totals and sessions and links to their traces', async () => {
    renderWithApp({ routes, hash: '#/traces/users/user-7' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    const header = screen.getByRole('heading', { name: 'user-7' }).closest('header')!;
    const crumb = within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getAllByRole('link').at(-1)!;
    expect([crumb.textContent, crumb.getAttribute('href')]).toEqual(['Users', '#/traces/users']);
    expect(await within(header).findByText('3 errors')).toBeTruthy(); // no trace route here: the count stands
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
      .toEqual(['Status', 'Session', 'First', 'Last', 'Traces', 'Calls', 'Cost', 'Errors']);
    expect(within(table).getAllByRole('rowheader').map((th) => th.textContent)).toEqual(['sess-42', 'sess-99']);
    expect(within(table).getByRole('link', { name: 'sess-99' }).getAttribute('href')).toBe('#/traces/sessions/sess-99');
    expect(table.closest('.card')).toBeTruthy();
    expect(document.querySelector('.tl-section')).toBeNull();
  });

  it('a user\'s page marks the user and each session by the worst of their traces', async () => {
    // user-7's three errors: one step of a trace in sess-42 and two of a trace outside any session; both went on.
    const failing = [
      summary(2, { user_id: 'user-7', session_id: 'sess-42', status: 'error', errors: 1, failed_steps: ['search'], root_status: 'ok' }),
      summary(3, { user_id: 'user-7', session_id: undefined, status: 'error', errors: 2, failed_steps: ['search'], root_status: 'ok' }),
    ];
    const traces: FixtureRoute = { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: failing } }) };
    const { calls } = renderWithApp({ routes: [traces, ...routes], hash: '#/traces/users/user-7' });
    const header = (await screen.findByRole('heading', { name: 'user-7' })).closest('header')!;
    expect((await within(header).findByText('Recovered')).getAttribute('data-tone')).toBe('warn');
    const rows = rowsOf(screen.getByRole('table', { name: 'Sessions' }));
    expect((await within(rows[0]).findByRole('img', { name: 'Recovered' })).getAttribute('data-tone')).toBe('warn');
    expect(within(rows[1]).getByRole('img', { name: 'No errors' })).toBeTruthy();
    // The reads are this user's failing traces, and those of their one session with an error. A session's count holds
    // every trace of it while the user was active, whoever's it is, so its read is not narrowed to this user.
    const asked = calls.filter((c) => c.path === '/admin/v1/traces');
    const until = new Date(Date.parse(U7.last_at) + 1).toISOString();
    expect(asked.map((c) => c.query.get('until'))).toEqual([until, until]);
    expect(asked.map((c) => [c.query.get('q'), c.query.get('since')])).toEqual([
      ['user:user-7 status:error', '2026-11-23T12:00:00Z'], ['session:sess-42 status:error', '2026-11-23T12:00:00Z'],
    ]);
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
