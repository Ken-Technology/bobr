// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { CallRow } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { duration, NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { listFixtures, summary } from './fixtures_list';
import type { SessionDetail, SessionSummary } from './list';

const NOW = new Date('2026-11-24T10:20:00Z');
const HOUR = 3_600_000;

function session(id: string, over: Partial<SessionSummary> = {}): SessionSummary {
  return {
    session_id: id, first_at: '2026-11-24T08:00:00Z', last_at: '2026-11-24T10:05:00Z', traces: 2, calls: 3, cost_usd: 0.0123, errors: 1,
    user_id: 'user-7', ...over,
  };
}
const S42 = session('sess-42');
const S99 = session('sess-99', { traces: 0, calls: 1, cost_usd: 0.0021, errors: 0, user_id: 'user-8', last_at: '2026-11-24T07:20:00Z' });
const SLASH = session('sess 4/2', { user_id: undefined });

const CALL: CallRow = {
  id: '019b7680-0064-7000-8000-0000000000a1', call_id: '019b7680-0064-7000-8000-0000000000a1', attempt: 1,
  started_at: '2026-11-24T07:20:00Z', operation: 'support.reply', model: 'small-1', vendor: 'fake-a', status: 'ok', cost_usd: 0.0021,
};
// DETAIL is sess-42 as the API answers it: the later trace first, so the page puts them in start order.
const DETAIL: SessionDetail = {
  session: S42,
  traces: [
    // The session's one error: a step of this trace failed.
    { ...summary(2, { name: 'invoke_agent shop-search', started_at: '2026-11-24T09:30:00Z', status: 'error', errors: 1, failed_steps: ['search'] }),
      input: null, output: null },
    { ...summary(1, { started_at: '2026-11-24T08:00:00Z' }), input: 'Where is my order 1042?', output: 'It ships on Tuesday.' },
  ],
  calls: [CALL],
};

const list: FixtureRoute = { method: 'GET', path: '/admin/v1/sessions', reply: () => ({ body: { sessions: [S42, S99, SLASH] } }) };
const detail: FixtureRoute = {
  method: 'GET',
  path: /^\/admin\/v1\/sessions\/(.+)$/,
  reply: (_req, m) => {
    const id = decodeURIComponent(m![1]);
    if (id === 'sess-42') return { body: DETAIL };
    if (id === 'sess 4/2') return { body: { session: SLASH, traces: [], calls: [] } };
    return { status: 404, body: { error: { code: 'not_found', message: `session ${id} is not stored` } } };
  },
};

// rowsOf are a table's rows: not its header.
const rowsOf = (table: HTMLElement) => [...table.querySelectorAll<HTMLElement>('tbody > tr.dtbl-row')];
// cells are a row's values after its title: a cell also holds its column's name, for the phone's row.
const cells = (row: HTMLElement) => within(row).getAllByRole('cell').map((c) => (c.querySelector('.dtbl-v') ?? c).textContent);
// fact is the value of a fact by its label.
const fact = (label: string) => screen.getByText(label, { selector: 'dt' }).nextElementSibling as HTMLElement;
const sent = (calls: { path: string; query: URLSearchParams }[]) => calls.filter((c) => c.path === '/admin/v1/sessions');

// paged answers two sessions, then the third on the next page.
const paged: FixtureRoute = {
  method: 'GET', path: '/admin/v1/sessions',
  reply: (req) => (req.query.get('cursor') === '2' ? { body: { sessions: [SLASH] } } : { body: { sessions: [S42, S99], next_cursor: '2' } }),
};

describe('sessions', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  it('lists sessions under the toolbar, in the table', async () => {
    const { calls, user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    expect(within(table).getAllByRole('columnheader').map((th) => th.textContent))
      .toEqual(['Status', 'Session', 'User', 'First', 'Last', 'Traces', 'Calls', 'Cost', 'Errors']);
    const rows = rowsOf(table);
    expect(rows).toHaveLength(3);
    // One status: the mark. Its failing traces could not be read here (the fixture has no trace route), so a
    // session with errors is an error, as the server counts it.
    expect((await within(rows[0]).findByRole('img', { name: '1 error' })).getAttribute('data-tone')).toBe('fail');
    expect(within(rows[1]).getByRole('img', { name: 'No errors' }).getAttribute('data-tone')).toBe('ok');
    // The counts are plain numbers at the right of their columns, the errors too: no red count beside the mark
    // that already says it failed. No errors is the table's dash, not a 0. The cost is a measure, so it is the
    // kit's chip, as a call's and a trace's are, at the right of its column like the numbers beside it.
    const chips = [...table.querySelectorAll('td .chip')];
    // The sessions cost under a dollar, so every cost of the column has four decimals (the kit's costDecimals).
    expect(chips.map((c) => c.textContent)).toEqual(['$0.0123', '$0.0021', '$0.0123']);
    expect(chips.map((c) => c.className)).toEqual(['chip nums', 'chip nums', 'chip nums']);
    for (const c of chips) expect(c.closest('td')!.classList.contains('r')).toBe(true);
    expect(table.querySelector('td .chip.fail, td .chip.warn')).toBeNull(); // neutral: no row's state is about its cost
    for (const row of rows) {
      const right = within(row).getAllByRole('cell').slice(-4);
      expect(right.map((c) => c.classList.contains('r'))).toEqual([true, true, true, true]);
    }
    expect(cells(rows[1]).slice(3)).toEqual([expect.stringMatching(/ago$/), '0', '1', '$0.0021', NONE]);
    expect(table.querySelector('.dtbl-bad')).toBeNull();
    expect(table.querySelector('.st')).toBeNull(); // no dot-and-word status
    expect(within(rows[0]).getByRole('rowheader').textContent).toBe('sess-42');
    const shown = cells(rows[0]);
    expect(shown[0]).toBe(''); // the status mark
    expect(shown[1]).toBe('user-7');
    // Its first and its last call are said one way: how long ago, with the time itself in the tooltip.
    expect(shown.slice(2)).toEqual([expect.stringMatching(/ago$/), '15\u00a0min\u00a0ago', '2', '3', '$0.0123', '1']);
    for (const i of [3, 4]) expect(within(rows[0]).getAllByRole('cell')[i - 1].querySelector('[title]')!.getAttribute('title')).toMatch(/^Nov 24, \d\d:\d\d(:\d\d)?( UTC)?$/);
    expect(cells(rows[2])[1]).toBe(NONE); // a session with no user
    expect(within(rows[0]).getByRole('link', { name: 'sess-42' }).getAttribute('href')).toBe('#/traces/sessions/sess-42');
    expect(within(rows[0]).getByRole('link', { name: 'user-7' }).getAttribute('href')).toBe('#/traces/users/user-7');

    // one toolbar, the trace list's: the saved views, the range, the scope, the search, Add filter, then the
    // columns and the row height. No second row of tabs, no cards of the page's own.
    const bar = screen.getByRole('toolbar', { name: 'Sessions' });
    const order = [
      within(bar).getByRole('button', { name: 'View: All traces' }),
      within(bar).getByRole('button', { name: 'Time range: Last 24 hours' }),
      within(bar).getByRole('group', { name: 'Scope' }),
      within(bar).getByRole('textbox', { name: 'Search sessions' }),
      within(bar).getByRole('button', { name: 'Add filter' }),
      within(bar).getByRole('button', { name: 'Columns' }),
      within(bar).getByRole('button', { name: 'Row height: Comfortable' }),
    ];
    for (let i = 1; i < order.length; i++) {
      expect(order[i - 1].compareDocumentPosition(order[i]) & Node.DOCUMENT_POSITION_FOLLOWING, String(i)).toBeTruthy();
    }
    expect(within(order[2]).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')]))
      .toEqual([['All', 'false'], ['Sessions', 'true'], ['Users', 'false']]);
    expect(screen.queryByRole('navigation', { name: 'Traces' })).toBeNull();
    expect(screen.queryByRole('list', { name: 'Session cards' })).toBeNull();

    expect(Date.parse(sent(calls)[0].query.get('since')!)).toBe(NOW.getTime() - 24 * HOUR);
    expect(sent(calls)[0].query.get('limit')).toBe('50');
    expect(sent(calls)[0].query.get('q')).toBeNull();
    await user.click(order[1]);
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last 7 days' }));
    await waitFor(() => expect(sent(calls)).toHaveLength(2));
    expect(Date.parse(sent(calls)[1].query.get('since')!)).toBe(NOW.getTime() - 168 * HOUR);
    expect(location.hash).toBe('#/traces/sessions?range=7d');
  });

  it('a session\'s status is the worst of its traces, as the trace list marks them', async () => {
    // Three sessions with one error each. sess-42's failing trace went on after its failed step; sess-50's
    // failed itself; sess-77's error is a call outside any trace, so no failing trace accounts for it.
    const rows = [S42, session('sess-50'), session('sess-77'), S99];
    const failing = [
      summary(2, { session_id: 'sess-42', status: 'error', errors: 1, failed_steps: ['search'], root_status: 'ok' }),
      summary(3, { session_id: 'sess-50', status: 'error', errors: 1, failed_steps: ['invoke_agent support-bot'], root_status: 'error' }),
    ];
    const routes: FixtureRoute[] = [
      { method: 'GET', path: '/admin/v1/sessions', reply: () => ({ body: { sessions: rows } }) },
      { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: failing } }) },
    ];
    const { calls } = renderWithApp({ routes, hash: '#/traces/sessions' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    const mark = (i: number) => rowsOf(table)[i].querySelector<HTMLElement>('td.dtbl-ic [role="img"]')!;
    const said = (i: number) => [mark(i).getAttribute('aria-label'), mark(i).getAttribute('data-tone')];
    // Until its traces are read, a session with errors has an empty ring: no red cross that turns amber.
    expect(said(3)).toEqual(['No errors', 'ok']);
    await waitFor(() => expect(said(0)).toEqual(['Recovered', 'warn']));
    expect(said(1)).toEqual(['1 error', 'fail']);
    expect(said(2)).toEqual(['1 error', 'fail']);
    expect(said(3)).toEqual(['No errors', 'ok']);
    // One read for the page's rows: the traces the server calls an error, over the list's own range.
    const asked = calls.filter((c) => c.path === '/admin/v1/traces');
    expect(asked).toHaveLength(1);
    // It names the sessions that have an error, so it never pages through the failing traces of all the others.
    expect([asked[0].query.get('q'), asked[0].query.get('limit'), asked[0].query.get('order')])
      .toEqual(['session:sess-42,sess-50,sess-77 status:error', '200', '-started_at']);
    expect(asked[0].query.get('since')).toBe(sent(calls)[0].query.get('since'));
  });

  it('reads the failing traces of many sessions in parts the filter can hold, and a session\'s next page only while it needs one', async () => {
    // Sixty sessions whose ids are 36 characters: more than one filter text (2048 characters) holds. The first
    // session's one failing trace is on the second page of its part.
    const ids = Array.from({ length: 60 }, (_, i) => `${String(i).padStart(8, '0')}-0000-4000-8000-000000000000`);
    const of = (i: number) => summary(100 + i, { session_id: ids[i], status: 'error', errors: 1, failed_steps: ['search'], root_status: 'ok' });
    const routes: FixtureRoute[] = [
      { method: 'GET', path: '/admin/v1/sessions', reply: () => ({ body: { sessions: ids.map((id) => session(id)) } }) },
      { method: 'GET', path: '/admin/v1/traces', reply: (r) => {
        const asked = ids.map((id, i) => [id, i] as const).filter(([id]) => r.query.get('q')!.includes(id)).map(([, i]) => i);
        if (r.query.get('cursor')) return { body: { traces: [of(0)] } };
        return { body: { traces: asked.filter((i) => i > 0).map(of), next_cursor: 'more' } };
      } },
    ];
    const { calls } = renderWithApp({ routes, hash: '#/traces/sessions' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    await waitFor(() => expect(within(table).getAllByRole('img', { name: 'Recovered' })).toHaveLength(60));
    const asked = calls.filter((c) => c.path === '/admin/v1/traces');
    expect(asked.every((c) => c.query.get('q')!.length <= 2048)).toBe(true);
    // The first part has a second page, for its first session; the second part's one page answers all of it.
    expect(asked.map((c) => c.query.get('cursor'))).toEqual([null, 'more', null]);
  });

  it('never counts a trace twice when a later page of the failing traces repeats it', async () => {
    // sess-42 has three errors: two failed steps of one trace that went on, and a failed call outside any trace.
    // sess-50's failing trace is on the second page, which repeats sess-42's trace, as a later page may.
    const rows = [session('sess-42', { errors: 3 }), session('sess-50')];
    const went = summary(2, { session_id: 'sess-42', status: 'error', errors: 2, failed_steps: ['search', 'rerank'], root_status: 'ok' });
    const other = summary(3, { session_id: 'sess-50', status: 'error', errors: 1, failed_steps: ['search'], root_status: 'ok' });
    const routes: FixtureRoute[] = [
      { method: 'GET', path: '/admin/v1/sessions', reply: () => ({ body: { sessions: rows } }) },
      { method: 'GET', path: '/admin/v1/traces', reply: (r) => (r.query.get('cursor') ? { body: { traces: [went, other] } } : { body: { traces: [went], next_cursor: 'more' } }) },
    ];
    const { calls } = renderWithApp({ routes, hash: '#/traces/sessions' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    const mark = (i: number) => rowsOf(table)[i].querySelector<HTMLElement>('td.dtbl-ic [role="img"]')!;
    const said = (i: number) => [mark(i).getAttribute('aria-label'), mark(i).getAttribute('data-tone')];
    await waitFor(() => expect(said(1)).toEqual(['Recovered', 'warn']));
    expect(calls.filter((c) => c.path === '/admin/v1/traces').map((c) => c.query.get('cursor'))).toEqual([null, 'more']);
    // The trace's two failed steps are counted once: the third error is not accounted for, so the session failed.
    expect(said(0)).toEqual(['3 errors', 'fail']);
  });

  it('a list with no error reads no trace, and a session waits as an empty ring while its traces are read', async () => {
    let answer: (() => void) | undefined;
    const slow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/traces',
      reply: () => new Promise((done) => {
        answer = () => done({ body: { traces: [summary(2, { session_id: 'sess-42', status: 'error', errors: 1, failed_steps: ['search'], root_status: 'ok' })] } });
      }),
    };
    const quiet: FixtureRoute = { method: 'GET', path: '/admin/v1/sessions', reply: () => ({ body: { sessions: [S99] } }) };
    const first = renderWithApp({ routes: [quiet, slow], hash: '#/traces/sessions' });
    await screen.findByRole('table', { name: 'Sessions' });
    expect(first.calls.some((c) => c.path === '/admin/v1/traces')).toBe(false);

    cleanup();
    renderWithApp({ routes: [list, slow], hash: '#/traces/sessions' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    const ring = await within(rowsOf(table)[0]).findByRole('img', { name: 'Reading its traces' });
    expect(ring.getAttribute('data-tone')).toBe('none');
    await waitFor(() => expect(answer).toBeTruthy());
    answer!();
    expect((await within(rowsOf(table)[0]).findByRole('img', { name: 'Recovered' })).getAttribute('data-tone')).toBe('warn');
  });

  it('keeps the trace list\'s header button and its saved views, which open the trace list', async () => {
    const views: FixtureRoute = {
      method: 'GET', path: '/admin/v1/views',
      reply: () => ({ body: { views: [
        { project: 'demo', name: 'slow-runs', owner: '', page: 'traces', query: { measures: ['traces'], where: 'env:staging', order: '-duration_ms' }, updated_at: '2026-11-20T09:00:00Z', updated_by: 'bobr' },
        { project: 'demo', name: 'cost-by-operation', owner: '', page: 'analytics', query: { measures: ['cost_usd'], by: ['operation'] }, updated_at: '2026-11-20T09:00:00Z', updated_by: 'bobr' },
      ] } }),
    };
    const { user } = renderWithApp({ routes: [list, detail, views], hash: '#/traces/sessions?range=7d' });
    await screen.findByRole('table', { name: 'Sessions' });
    // The header's one filled button, as on Traces.
    const send = screen.getByRole('link', { name: 'Send a call' });
    expect(send.closest('.hdr-bar .acts')).toBeTruthy();
    expect(send.getAttribute('href')).toBe('#/quickstart');
    // The saved views are the toolbar's first control, before the range and the scope switch, as on Traces.
    const bar = screen.getByRole('toolbar', { name: 'Sessions' });
    const slot = within(bar).getByRole('button', { name: 'View: All traces' });
    const scope = within(bar).getByRole('group', { name: 'Scope' });
    expect(bar.querySelectorAll('button')[0]).toBe(slot);
    expect(slot.compareDocumentPosition(scope) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await user.click(slot);
    const pop = await screen.findByRole('dialog', { name: 'Saved views' });
    // Only the trace list's views, and no way to save one: this scope keeps none of its own.
    await within(pop).findByText('Slow runs');
    expect(within(pop).queryByText('Cost by operation')).toBeNull();
    expect(within(pop).queryByRole('button', { name: /^Save/ })).toBeNull();
    await user.click(within(pop).getByText('Slow runs'));
    await waitFor(() => expect(location.hash.startsWith('#/traces?')).toBe(true));
    expect(new URLSearchParams(location.hash.split('?')[1]).get('view')).toBe('slow-runs');
  });

  it('a press on a row opens the session', async () => {
    const { user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    await user.click(within(rowsOf(table)[0]).getByText('15 min ago'));
    expect(location.hash).toBe('#/traces/sessions/sess-42');
  });

  it('a phone row is two lines: the session with Last, then its totals by name', async () => {
    renderWithApp({ routes: [list, detail], hash: '#/traces/sessions' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    const cellOf = (header: string) => within(rowsOf(table)[0]).getAllByRole('cell').find((c) => c.querySelector('.dtbl-lbl')?.textContent === header)!;
    expect(cellOf('Last').classList.contains('dtbl-aside')).toBe(true); // at the end of the first line
    for (const h of ['Traces', 'Calls', 'Cost', 'Errors']) expect(cellOf(h).className, h).not.toMatch(/hide-phone|dtbl-aside/);
    for (const h of ['Traces', 'Calls', 'Cost', 'Errors']) expect(cellOf(h).classList.contains('dtbl-named'), h).toBe(true); // "Traces 2"
    for (const h of ['User', 'First']) expect(cellOf(h).classList.contains('hide-phone'), h).toBe(true);
  });

  it('has the field picker in its search, with the keys Add filter offers', async () => {
    const { calls, user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions' });
    await screen.findByRole('table', { name: 'Sessions' });
    await user.click(screen.getByRole('button', { name: 'Filter by a field' }));
    const menu = screen.getByRole('menu', { name: 'Filter by a field' });
    expect(within(menu).getAllByRole('menuitem').map((r) => r.textContent)).toEqual(['Useruser:', 'Environmentenvironment:', 'Tagtag:', 'Costcost:']);
    await user.click(within(menu).getByRole('menuitem', { name: /^User/ }));
    const search = screen.getByRole<HTMLInputElement>('textbox', { name: 'Search sessions' });
    expect([search.value, document.activeElement]).toEqual(['user:', search]);
    await user.type(search, 'user-7{Enter}');
    await waitFor(() => expect(sent(calls).at(-1)!.query.get('q')).toBe('user:user-7'));
  });

  it('Add filter writes the session filter into the address and sends it', async () => {
    const { calls, user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions?range=7d' });
    await screen.findByRole('table', { name: 'Sessions' });
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const pop = await screen.findByRole('dialog', { name: 'Add filter' });
    expect(within(within(pop).getByRole('combobox', { name: 'Field' })).getAllByRole('option').map((o) => o.textContent))
      .toEqual(['User', 'Environment', 'Tag', 'Cost']);
    await user.type(within(pop).getByRole('textbox', { name: 'Value' }), 'user-7');
    await user.click(within(pop).getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(location.hash).toBe('#/traces/sessions?range=7d&q=user%3Auser-7'));
    await waitFor(() => expect(sent(calls).at(-1)!.query.get('q')).toBe('user:user-7'));
    expect(Date.parse(sent(calls).at(-1)!.query.get('since')!)).toBe(NOW.getTime() - 168 * HOUR);

    await user.click(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: User is user-7' }));
    await waitFor(() => expect(location.hash).toBe('#/traces/sessions?range=7d'));
  });

  it('a cost filter reads on its chip as the Cost column writes it', async () => {
    renderWithApp({ routes: [list, detail], hash: '#/traces/sessions?q=cost%3A%3E0.1' });
    await screen.findByRole('table', { name: 'Sessions' });
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: Cost > $0.10' })).toBeTruthy();
  });

  it('a hidden column stays hidden, and the row height is the person\'s', async () => {
    const { user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    expect((await screen.findByRole('checkbox', { name: 'Status' }) as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByRole('checkbox', { name: 'Session' }) as HTMLInputElement).disabled).toBe(true);
    await user.click(screen.getByRole('checkbox', { name: 'First' }));
    await waitFor(() => expect(within(table).queryByRole('columnheader', { name: 'First' })).toBeNull());
    expect(localStorage.getItem('bobr-cols:traces-sessions')).toContain('first');
    expect(screen.getByRole('button', { name: 'Columns, 1 hidden' })).toBeTruthy();
    await user.keyboard('{Escape}');
    await user.click(screen.getByRole('button', { name: 'Row height: Comfortable' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Compact' }));
    expect(screen.getByRole('button', { name: 'Row height: Compact' })).toBeTruthy();
    expect(localStorage.getItem('bobr-density:traces-sessions')).toContain('compact');
  });

  it('an empty range says what a session is and offers the longest range', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/sessions', reply: () => ({ body: { sessions: [] } }) };
    renderWithApp({ routes: [none], hash: '#/traces/sessions' });
    const empty = (await screen.findByText('No sessions in the last 24 hours')).closest('.empty')!;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy(); // an icon
    expect(empty.querySelector('.empty-b')?.textContent).toBe('A session is every trace and call sent with the same session id.');
    const actions = [...empty.querySelectorAll('.empty-a > *')];
    expect(actions.map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['Show the last 30 days', '#/traces/sessions?range=30d']]);
    expect(actions[0].classList.contains('pri')).toBe(false); // outlined: the header's "Send a call" is the page's one filled button
    expect(screen.getByRole('toolbar', { name: 'Sessions' })).toBeTruthy(); // the toolbar stays over an empty list
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();

    cleanup();
    renderWithApp({ routes: [none], hash: '#/traces/sessions?range=30d' });
    expect(await screen.findByText('No sessions in the last 30 days')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Show all time' }).getAttribute('href')).toBe('#/traces/sessions?range=all');

    // With no session at all, the way on is the traces.
    cleanup();
    renderWithApp({ routes: [none], hash: '#/traces/sessions?range=all' });
    expect(await screen.findByText('No sessions yet')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'See all traces' }).getAttribute('href')).toBe('#/traces');

    // Dates with no session offer the longest range too.
    cleanup();
    renderWithApp({ routes: [none], hash: '#/traces/sessions?since=2026-11-01T00%3A00%3A00Z&until=2026-11-08T00%3A00%3A00Z' });
    expect(await screen.findByText('No sessions in this range')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Show the last 30 days' }).getAttribute('href')).toBe('#/traces/sessions?range=30d');
  });

  it('a project with no trace is the first run, whatever the range, as the trace list says it', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/sessions', reply: () => ({ body: { sessions: [] } }) };
    const traces = (rows: unknown[]): FixtureRoute => ({ method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: rows } }) });
    for (const at of ['', '?range=all', '?since=2026-11-01T00%3A00%3A00Z']) {
      const { calls } = renderWithApp({ routes: [none, traces([])], hash: `#/traces/sessions${at}` });
      const empty = (await screen.findByText('No sessions yet')).closest('.empty')!;
      expect([...empty.querySelectorAll('.empty-a > *')].map((a) => a.textContent), at).toEqual(['Send a call', 'Read the quickstart']);
      // The state holds the page's one filled button, so the header draws no second one.
      expect(document.querySelectorAll('.btn.pri'), at).toHaveLength(1);
      // It asks once whether any range holds a session (one row, no start), and only then whether one holds a trace.
      const probes = calls.filter((c) => c.query.get('limit') === '1').map((c) => [c.path, c.query.get('since')]);
      expect(probes, at).toEqual([['/admin/v1/sessions', null], ['/admin/v1/traces', null]]);
      cleanup();
    }
    // With a trace outside the range, the range is what holds none.
    renderWithApp({ routes: [none, traces([{ trace_id: 't1' }])], hash: '#/traces/sessions' });
    expect(await screen.findByText('No sessions in the last 24 hours')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Send a call' })).toBeTruthy();
  });

  it('a project with a session and no listed trace has an empty range, not the first run', async () => {
    // Calls sent with a session id and no span make a session and no listed trace. The newest is older than the
    // range: the sessions route says there is one (one row, no start), so the trace list is not asked.
    const old: FixtureRoute = {
      method: 'GET', path: '/admin/v1/sessions', reply: (req) => ({ body: { sessions: req.query.get('since') ? [] : [S99] } }),
    };
    const traces: FixtureRoute = { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [] } }) };
    const { calls } = renderWithApp({ routes: [old, traces], hash: '#/traces/sessions' });
    const empty = (await screen.findByText('No sessions in the last 24 hours')).closest('.empty')!;
    expect([...empty.querySelectorAll('.empty-a > *')].map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['Show the last 30 days', '#/traces/sessions?range=30d']]);
    expect(screen.queryByText('No sessions yet')).toBeNull();
    expect(screen.getByRole('link', { name: 'Send a call' }).closest('.hdr-bar .acts')).toBeTruthy(); // the header keeps it
    expect(sent(calls).filter((c) => c.query.get('limit') === '1').map((c) => c.query.get('since'))).toEqual([null]);
    expect(calls.filter((c) => c.path === '/admin/v1/traces')).toHaveLength(0);
  });

  it('a filter that matches nothing offers to clear it and keeps the range', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/sessions', reply: () => ({ body: { sessions: [] } }) };
    const { user } = renderWithApp({ routes: [none], hash: '#/traces/sessions?range=7d&q=user%3Anobody' });
    expect(await screen.findByText('No sessions match')).toBeTruthy();
    expect(screen.queryByText(/^No sessions in the last/)).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(location.hash).toBe('#/traces/sessions?range=7d'));
  });

  it('a filter the server refuses shows its message in the list\'s place and keeps the chips', async () => {
    const refuse: FixtureRoute = {
      method: 'GET', path: '/admin/v1/sessions', reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'tag takes one value' } } }),
    };
    renderWithApp({ routes: [refuse], hash: '#/traces/sessions?q=tag%3Aa%2Cb' });
    const refusal = await screen.findByRole('alert');
    expect(refusal.textContent).toContain('tag takes one value');
    expect(refusal.querySelector('.empty-t')?.textContent).toBe('This filter was refused');
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByRole('table', { name: 'Sessions' })).toBeNull();
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: /^Remove filter:/ })).toBeTruthy();
  });

  it('on a phone the toolbar is the search and Filters, and the switch between traces, sessions and users is in the Filters sheet', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions' });
      await screen.findByRole('table', { name: 'Sessions' });
      const bar = screen.getByRole('toolbar', { name: 'Sessions' });
      await waitFor(() => expect([...bar.children].slice(0, 2).map((c) => (c as HTMLElement).dataset.slot ?? c.className)).toEqual(['search', 'btn out tb-f']));
      // The sessions are a scope off the list's default, every trace: the button counts it, as Calls counts Errors.
      await user.click(within(bar).getByRole('button', { name: 'Filters, 1 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      expect([...sheet.querySelectorAll('.tbs-l')].map((l) => l.textContent).slice(0, 3)).toEqual(['View', 'Time range', 'Show']);
      const scope = within(sheet).getByRole('group', { name: 'Scope' });
      expect(within(scope).getByRole('button', { name: 'Sessions' }).getAttribute('aria-pressed')).toBe('true');
      await user.click(within(scope).getByRole('button', { name: 'Users' }));
      expect(location.hash).toBe('#/traces/users');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('on a phone Clear filters takes the filter and the search away and stays on the sessions, in their range', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions?range=7d&q=user%3Auser-7%20sess' });
      await screen.findByRole('table', { name: 'Sessions' });
      await user.click(await screen.findByRole('button', { name: 'Filters, 2 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      await user.click(within(sheet).getByRole('button', { name: 'Clear filters' }));
      // As "Clear filters" under a list that matched nothing: the filter text goes, the page and its range stay.
      // The way to every trace is the scope switch of the same sheet.
      expect(location.hash).toBe('#/traces/sessions?range=7d');
      // Nothing is left for it to take away: the scope is still counted on the button, and is not a filter to clear.
      await waitFor(() => expect(within(sheet).getByRole('button', { name: 'Clear filters' })).toHaveProperty('disabled', true));
      await user.click(within(sheet).getByRole('button', { name: 'Done' }));
      expect(screen.getByRole('button', { name: 'Filters, 1 set' })).toBeTruthy();
      expect(screen.getByRole('textbox', { name: 'Search sessions' })).toHaveProperty('value', '');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('on a phone Clear filters is there for a search of plain words alone', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions?q=sess-4' });
      await screen.findByRole('table', { name: 'Sessions' });
      await user.click(await screen.findByRole('button', { name: 'Filters, 1 set' }));
      const clear = within(screen.getByRole('dialog', { name: 'Filters' })).getByRole('button', { name: 'Clear filters' });
      expect(clear).toHaveProperty('disabled', false);
      await user.click(clear);
      expect(location.hash).toBe('#/traces/sessions');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('says a range the server refuses in the list\'s place, with a way to reset it: the server\'s sentence, not a filter\'s', async () => {
    // Date.parse reads a time with no zone; the server takes RFC 3339 only.
    const message = 'since must be an RFC 3339 time, like 2026-01-02T15:04:05Z';
    const strict: FixtureRoute = {
      method: 'GET', path: '/admin/v1/sessions',
      reply: (req) => (req.query.get('since') === '2026-11-20T10:00' ? { status: 400, body: { error: { code: 'invalid', message } } } : { body: { sessions: [S42] } }),
    };
    const { user } = renderWithApp({ routes: [strict, detail], hash: '#/traces/sessions?since=2026-11-20T10:00' });
    const state = (await screen.findByText('This range was refused')).closest<HTMLElement>('.empty')!;
    expect(state.querySelector('.empty-b')?.textContent).toBe(message);
    // Said once, as a state of the list: not the load error with "Try again", and not a filter's refusal.
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByText('This filter was refused')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
    const reset = within(state).getByRole('link', { name: 'Reset the range' });
    expect(reset.getAttribute('href')).toBe('#/traces/sessions');
    await user.click(reset);
    expect(await screen.findByRole('table', { name: 'Sessions' })).toBeTruthy();
    expect(screen.queryByText('This range was refused')).toBeNull();
  });

  it.each([['traces', '#/traces', 'Traces'], ['sessions', '#/traces/sessions', 'Sessions'], ['users', '#/traces/users', 'Users']])('lists the %s since a date with no time', async (path, at, name) => {
    // The demo's routes refuse a day alone, as the server does.
    const { calls } = renderWithApp({ routes: listFixtures, hash: `${at}?since=2025-03-01` });
    expect(await screen.findByRole('table', { name })).toBeTruthy();
    expect(screen.queryByText('This range was refused')).toBeNull();
    expect(calls.filter((c) => c.path === `/admin/v1/${path}`).map((c) => c.query.get('since'))).toContain('2025-03-01T00:00:00Z');
  });

  it('a refused range beside a filter says the list was refused, and the reset keeps the filter', async () => {
    const message = 'until must be an RFC 3339 time, like 2026-01-02T15:04:05Z';
    const strict: FixtureRoute = {
      method: 'GET', path: '/admin/v1/sessions',
      reply: (req) => (req.query.get('until') === '2026-11-25T10:00' ? { status: 400, body: { error: { code: 'invalid', message } } } : { body: { sessions: [S42] } }),
    };
    renderWithApp({ routes: [strict, detail], hash: '#/traces/sessions?until=2026-11-25T10:00&q=user%3Auser-7' });
    const state = (await screen.findByText('This list was refused')).closest<HTMLElement>('.empty')!;
    expect(state.querySelector('.empty-b')?.textContent).toBe(message);
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
    // The filter's chip stays in the toolbar, and the reset lists the last 24 hours under it.
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: /^Remove filter:/ })).toBeTruthy();
    expect(within(state).getByRole('link', { name: 'Reset the range' }).getAttribute('href')).toBe('#/traces/sessions?q=user%3Auser-7');
  });

  it('a filter refused after rows were shown takes those rows away: they answered another filter', async () => {
    const picky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/sessions',
      reply: (req) => (req.query.get('q') ? { status: 400, body: { error: { code: 'invalid', message: 'tag takes one value' } } } : { body: { sessions: [S42] } }),
    };
    renderWithApp({ routes: [picky, detail], hash: '#/traces/sessions' });
    await screen.findByRole('table', { name: 'Sessions' });
    location.hash = '#/traces/sessions?q=tag%3Aa%2Cb';
    expect((await screen.findByRole('alert')).textContent).toContain('tag takes one value');
    expect(screen.queryByRole('table', { name: 'Sessions' })).toBeNull();
  });

  it('draws skeleton rows while the first page loads, and says what went wrong when it fails', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/sessions',
      reply: () => (fail ? { status: 503, body: { error: { code: 'unavailable', message: 'The trace store is not reachable.' } } } : { body: { sessions: [S42] } }),
    };
    const { user } = renderWithApp({ routes: [flaky, detail], hash: '#/traces/sessions' });
    expect((await screen.findByRole('status', { name: 'Loading sessions' })).querySelectorAll('.lbody-skr').length).toBeGreaterThan(3);
    const down = await screen.findByRole('alert');
    expect(down.textContent).toContain('The trace store is not reachable.');
    expect(down.querySelector('.empty-t')?.textContent).toBe('Sessions did not load');
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table', { name: 'Sessions' })).toBeTruthy();
  });

  it('another range whose first page fails takes the rows of the range before away', async () => {
    let fail = false;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/sessions',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'The trace store is not reachable.' } } } : { body: { sessions: [S42, S99] } }),
    };
    const { user } = renderWithApp({ routes: [flaky, detail], hash: '#/traces/sessions' });
    await screen.findByRole('table', { name: 'Sessions' });
    fail = true;
    await user.click(screen.getByRole('button', { name: 'Time range: Last 24 hours' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last hour' }));
    const down = await screen.findByRole('alert');
    expect(down.querySelector('.empty-t')?.textContent).toBe('Sessions did not load');
    expect(down.textContent).toContain('The trace store is not reachable.');
    // The rows answered the last 24 hours: under "Last hour" they would be a lie.
    expect(screen.queryByRole('table', { name: 'Sessions' })).toBeNull();
    expect(document.querySelector('.lbody-foot')).toBeNull();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table', { name: 'Sessions' })).toBeTruthy();
  });

  it('counts the rows it has loaded and loads more; after the last page it counts sessions and the focus is on the first new one', async () => {
    const { calls, user } = renderWithApp({ routes: [paged, detail], hash: '#/traces/sessions' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    const said = () => document.querySelector('.lbody-foot [role="status"]')?.textContent;
    // The API gives no total: the rows loaded so far, the range, and a button that names its page.
    expect(said()).toBe('2 loaded');
    const range = () => document.querySelector('.lbody-foot .lbody-more')?.textContent;
    expect(range()).toBe('In the last 24 hours');
    screen.getByRole('button', { name: 'Load 50 more' }).focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(said()).toBe('3 sessions')); // every page is here, and the range is still beside the count
    expect(range()).toBe('In the last 24 hours');
    expect(sent(calls).at(-1)!.query.get('cursor')).toBe('2');
    expect(screen.queryByRole('button', { name: /^Load/ })).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(within(rowsOf(table)[2]).getByRole('link', { name: 'sess 4/2' })));
  });

  it('the search looks in the ids of the rows in the browser, loads the pages that are left, and asks the server nothing new', async () => {
    const { calls, user } = renderWithApp({ routes: [paged, detail], hash: '#/traces/sessions?range=7d' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    expect(rowsOf(table)).toHaveLength(2);
    const before = history.length;
    const box = screen.getByRole<HTMLInputElement>('textbox', { name: 'Search sessions' });
    await user.type(box, '4/2');
    // The one session with it is on the next page: the page loads it, so no row is passed over.
    await waitFor(() => expect(within(table).getAllByRole('rowheader').map((th) => th.textContent)).toEqual(['sess 4/2']));
    expect(location.hash).toBe('#/traces/sessions?range=7d&q=4%2F2'); // as it is typed, in place of the address
    expect(history.length).toBe(before);
    expect(sent(calls).map((c) => [c.query.get('q'), c.query.get('cursor')])).toEqual([[null, null], [null, '2']]);
    expect(document.querySelector('.lbody-foot [role="status"]')?.textContent).toBe('1 of 3 sessions');
    await user.keyboard('{Enter}');
    await waitFor(() => expect(history.length).toBe(before + 1)); // settled: one step of the history

    // A user's id is on the row too.
    await user.clear(box);
    await user.type(box, 'user-8');
    await waitFor(() => expect(within(table).getAllByRole('rowheader').map((th) => th.textContent)).toEqual(['sess-99']));

    // Words no row has: the filtered empty state, whose button clears the search and leaves the range.
    await user.clear(box);
    await user.type(box, 'nobody{Enter}');
    expect(await screen.findByText('No sessions match')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(location.hash).toBe('#/traces/sessions?range=7d'));
    await waitFor(() => expect(box.value).toBe(''));
    expect(rowsOf(await screen.findByRole('table', { name: 'Sessions' }))).toHaveLength(3);
  });

  it('a filter typed in the search joins the chips on Enter and goes to the server; one the list cannot read says why', async () => {
    const { calls, user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions' });
    await screen.findByRole('table', { name: 'Sessions' });
    const box = screen.getByRole<HTMLInputElement>('textbox', { name: 'Search sessions' });
    await user.type(box, 'user:user-7');
    expect(sent(calls)).toHaveLength(1); // a filter being typed waits for the commit
    expect(location.hash).toBe('#/traces/sessions');
    await user.keyboard('{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/traces/sessions?q=user%3Auser-7'));
    await waitFor(() => expect(sent(calls).at(-1)!.query.get('q')).toBe('user:user-7'));
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: User is user-7' })).toBeTruthy();
    expect(box.value).toBe('');

    await user.type(box, 'cost:cheap{Enter}');
    expect(await screen.findByText('Cost takes a number.')).toBeTruthy();
    expect(location.hash).toBe('#/traces/sessions?q=user%3Auser-7');
    expect(sent(calls).at(-1)!.query.get('q')).toBe('user:user-7');
  });

  it('a custom range is the kit\'s, written as dates in the address and sent as they are; All time sends none', async () => {
    const { calls, user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions?since=2026-11-21T00%3A00%3A00Z&until=2026-11-28T00%3A00%3A00Z&q=user%3Auser-7' });
    await screen.findByRole('table', { name: 'Sessions' });
    expect([sent(calls)[0].query.get('since'), sent(calls)[0].query.get('until')]).toEqual(['2026-11-21T00:00:00Z', '2026-11-28T00:00:00Z']);
    expect(document.querySelector('.lbody-foot [role="status"]')?.textContent).toBe('3 sessions');
    expect(document.querySelector('.lbody-foot .lbody-more')?.textContent).toBe('From Nov 21 to 27');
    // The closed chip says the dates short; the whole stamps are its name.
    const chip = screen.getByRole('button', { name: 'Time range: Nov 21, 00:00 - Nov 28, 00:00 UTC' });
    expect(chip.textContent).toContain('Nov 21 to 27');
    await user.click(chip);
    expect((await screen.findAllByRole('menuitemradio')).map((o) => o.textContent))
      .toEqual(['Last hour', 'Last 24 hours', 'Last 7 days', 'Last 30 days', 'All time', 'Nov 21, 00:00 - Nov 28, 00:00 UTC']);
    // The kit's own row opens From and To, which start at the dates shown; Apply writes the new ones.
    await user.click(screen.getByRole('menuitem', { name: 'Custom range' }));
    const to = await screen.findByLabelText<HTMLInputElement>('To');
    expect([screen.getByLabelText<HTMLInputElement>('From').value, to.value]).toEqual(['2026-11-21T00:00', '2026-11-28T00:00']);
    fireEvent.change(to, { target: { value: '2026-11-23T00:00' } });
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    await waitFor(() => expect(location.hash).toBe('#/traces/sessions?since=2026-11-21T00%3A00%3A00Z&until=2026-11-23T00%3A00%3A00Z&q=user%3Auser-7'));
    await waitFor(() => expect(sent(calls).at(-1)!.query.get('until')).toBe('2026-11-23T00:00:00Z'));
    expect(document.querySelector('.lbody-foot [role="status"]')?.textContent).toBe('3 sessions');
    expect(document.querySelector('.lbody-foot .lbody-more')?.textContent).toBe('From Nov 21 to 22');
    await user.click(screen.getByRole('button', { name: /^Time range: / }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'All time' }));
    await waitFor(() => expect(location.hash).toBe('#/traces/sessions?range=all&q=user%3Auser-7')); // the filter stays
    await waitFor(() => expect(sent(calls).at(-1)!.query.has('since')).toBe(false));
    expect(sent(calls).at(-1)!.query.has('until')).toBe(false);
    expect(document.querySelector('.lbody-foot [role="status"]')?.textContent).toBe('3 sessions');
  });

  it('a session shows its totals, its traces in order with their text, and its calls outside traces', async () => {
    renderWithApp({ routes: [detail], hash: '#/traces/sessions/sess-42' });
    const traces = await screen.findByRole('list', { name: 'Traces of this session' });
    const header = screen.getByRole('heading', { name: 'sess-42' }).closest('header')!;
    const crumb = within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getAllByRole('link').at(-1)!;
    expect([crumb.textContent, crumb.getAttribute('href')]).toEqual(['Sessions', '#/traces/sessions']);
    // The status, a mark with its words: the worst of its traces, as the trace list marks them. Its one failing
    // trace went on after the failed step, so the session recovered: amber, not a red cross.
    expect(within(header).getByText('Recovered').getAttribute('data-tone')).toBe('warn');
    expect(within(header).queryByText('1 error')).toBeNull();

    // the totals as tiles; Traces and Errors open the trace list at this session, from its first time on
    const asked = (name: string) => new URLSearchParams(screen.getByRole('link', { name }).getAttribute('href')!.split('?')[1]);
    expect(screen.getByRole('link', { name: 'Traces, 2' }).getAttribute('href')).toMatch(/^#\/traces\?/);
    expect([asked('Traces, 2').get('q'), asked('Traces, 2').get('since')]).toEqual(['session:sess-42', '2026-11-24T08:00:00Z']);
    expect(asked('Errors, 1').get('q')).toBe('session:sess-42 status:error');
    for (const name of ['Calls, 3', 'Cost, $0.0123']) expect(screen.getByRole('group', { name })).toBeTruthy();
    expect(within(fact('User')).getByRole('link', { name: 'user-7' }).getAttribute('href')).toBe('#/traces/users/user-7');
    expect(fact('First').textContent).toMatch(/^Nov 24, \d\d:\d\d UTC$/);
    expect(fact('Last').textContent).toMatch(/^Nov 24, \d\d:\d\d UTC$/);

    const cards = [...traces.children] as HTMLElement[];
    expect(cards.map((c) => c.querySelector('a')!.textContent)).toEqual(['invoke_agent support-bot', 'invoke_agent shop-search']);
    expect(cards[0].querySelector('a')!.getAttribute('href')).toBe(`#/traces/t/${summary(1).trace_id}`);
    expect(within(cards[0]).getByRole('img', { name: 'Success' })).toBeTruthy();
    // A trace has here the status its row has in the trace list: one that went on after a failed step recovered.
    expect(within(cards[1]).getByRole('img', { name: 'Recovered' }).getAttribute('data-tone')).toBe('warn');
    expect(within(cards[0]).getByText(duration(summary(1).duration_ms).replace('\u00a0', ' '))).toBeTruthy(); // the duration chip; a text query reads a no-break space as a space
    expect(within(within(cards[0]).getByRole('article', { name: 'Input message' })).getByText('Where is my order 1042?')).toBeTruthy();
    expect(within(within(cards[0]).getByRole('article', { name: 'Output message' })).getByText('It ships on Tuesday.')).toBeTruthy();
    expect(cards[0].querySelector('pre.tl-text, .tl-text')).toBeNull();
    expect(within(cards[1]).getAllByText('No text')).toHaveLength(2);

    const outside = screen.getByRole('table', { name: 'Calls outside traces' });
    expect(within(outside).getAllByRole('columnheader').map((th) => th.textContent)).toEqual(['Status', 'Operation', 'Started (UTC)', 'Model', 'Cost']);
    const row = outside.querySelector<HTMLElement>('tbody > tr.dtbl-row')!;
    expect(within(row).getByRole('img', { name: 'Success' })).toBeTruthy();
    expect(within(row).getByRole('rowheader').textContent).toBe('support.reply');
    expect(within(row).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe(`#/calls/${CALL.call_id}`);
    expect(within(row).getByText('small-1').closest('a')!.classList.contains('chip')).toBe(true); // the model, a tag
    expect(outside.closest('.card')).toBeTruthy(); // in a card inside the column
  });

  it('a call outside a trace that failed with no cost recorded shows a dash for it, not $0.00', async () => {
    const free: CallRow = { ...CALL, id: '019b7680-0064-7000-8000-0000000000c1', call_id: '019b7680-0064-7000-8000-0000000000c1', status: 'error', cost_usd: 0 };
    renderWithApp({
      routes: [{ method: 'GET', path: /^\/admin\/v1\/sessions\/(.+)$/, reply: () => ({ body: { session: session('sess-99', { traces: 0, calls: 2, errors: 1 }), traces: [], calls: [CALL, free] } }) }],
      hash: '#/traces/sessions/sess-99',
    });
    const rows = within(await screen.findByRole('table', { name: 'Calls outside traces' })).getAllByRole('row').slice(1);
    expect(rows.map((r) => within(r).getAllByRole('cell').at(-1)!.textContent)).toEqual(['Cost$0.0021', `Cost${NONE}`]); // the phone's label, then the value
  });

  it('the calls outside traces write their costs with one precision', async () => {
    // One call cost under a dollar: every cost of the column has four decimals (the kit's costDecimals).
    const cheap: CallRow = { ...CALL, id: '019b7680-0064-7000-8000-0000000000c2', call_id: '019b7680-0064-7000-8000-0000000000c2', cost_usd: 0.0042 };
    const dear: CallRow = { ...CALL, cost_usd: 1.25 };
    renderWithApp({
      routes: [{ method: 'GET', path: /^\/admin\/v1\/sessions\/(.+)$/, reply: () => ({ body: { session: session('sess-99', { traces: 0, calls: 2, errors: 0 }), traces: [], calls: [dear, cheap] } }) }],
      hash: '#/traces/sessions/sess-99',
    });
    const chips = [...(await screen.findByRole('table', { name: 'Calls outside traces' })).querySelectorAll('td.r .chip')];
    expect(chips.map((c) => c.textContent)).toEqual(['$1.2500', '$0.0042']);
    expect(chips.map((c) => c.className)).toEqual(['chip nums', 'chip nums']);
  });

  it('the Errors tile leads to what it counts: the failed traces, or the failed calls outside any trace', async () => {
    const tile = async (d: SessionDetail) => {
      cleanup();
      renderWithApp({ routes: [{ method: 'GET', path: /^\/admin\/v1\/sessions\/(.+)$/, reply: () => ({ body: d }) }], hash: `#/traces/sessions/${encodeURIComponent(d.session.session_id)}` });
      await screen.findByRole('heading', { name: d.session.session_id });
      const link = await screen.findByRole('link', { name: /^Errors, / });
      const address = link.getAttribute('href')!;
      return { name: link.getAttribute('aria-label'), page: address.split('?')[0], q: new URLSearchParams(address.split('?')[1]) };
    };
    const failedCall: CallRow = { ...CALL, id: '019b7680-0064-7000-8000-0000000000b1', call_id: '019b7680-0064-7000-8000-0000000000b1', status: 'error' };
    const ok = { ...DETAIL.traces[1] };

    // Only a call outside any trace failed: no trace has status error, so the trace list would be empty. The
    // tile opens the session's calls that did not end well.
    const outside = await tile({ session: session('sess-99', { traces: 1, calls: 2, errors: 1 }), traces: [ok], calls: [CALL, failedCall] });
    expect([outside.name, outside.page, outside.q.get('q')]).toEqual(['Errors, 1', '#/calls', 'session_id:sess-99 -status:ok']);
    // The page shows the whole session, so the link asks for All time: the call list's own range is 24 hours.
    expect(outside.q.get('range')).toBe('all');

    // A trace failed and a call outside did too: the tile opens the failed traces and says how many of its
    // errors are calls, which are listed on this page.
    const both = await tile({ session: session('sess-42', { errors: 2 }), traces: DETAIL.traces, calls: [CALL, failedCall] });
    expect([both.name, both.page, both.q.get('q'), both.q.get('since')])
      .toEqual(['Errors, 2, 1 in calls outside traces', '#/traces', 'session:sess-42 status:error', '2026-11-24T08:00:00Z']);

    // A call that failed and was sent again is one call, and its last attempt says how it ended.
    const again: CallRow = { ...failedCall, id: '019b7680-0064-7000-8000-0000000000b2', attempt: 2, status: 'ok' };
    const retried = await tile({ session: session('sess-42', { errors: 1 }), traces: DETAIL.traces, calls: [failedCall, again] });
    expect([retried.name, retried.page]).toEqual(['Errors, 1', '#/traces']);

    // A session id is written as the filter writes a value: one with a space is quoted.
    const spaced = await tile({ session: session('sess 4/2', { traces: 0, calls: 1, errors: 1 }), traces: [], calls: [failedCall] });
    expect(spaced.q.get('q')).toBe('session_id:"sess 4/2" -status:ok');
    expect(spaced.q.get('range')).toBe('all');
  });

  it('a trace of a session that failed itself is marked an error, by the summary\'s root status', async () => {
    const own = { ...DETAIL.traces[0], root_status: 'error' as const };
    const d: SessionDetail = { ...DETAIL, traces: [own, DETAIL.traces[1]] };
    renderWithApp({ routes: [{ method: 'GET', path: /^\/admin\/v1\/sessions\/(.+)$/, reply: () => ({ body: d }) }], hash: '#/traces/sessions/sess-42' });
    const cards = [...(await screen.findByRole('list', { name: 'Traces of this session' })).children] as HTMLElement[];
    expect(within(cards[1]).getByRole('img', { name: 'Error' }).getAttribute('data-tone')).toBe('fail');
  });

  it('a session with no error has no link on its Errors tile', async () => {
    const quiet: SessionDetail = { session: session('sess-42', { errors: 0 }), traces: [DETAIL.traces[1]], calls: [CALL] };
    renderWithApp({ routes: [{ method: 'GET', path: /^\/admin\/v1\/sessions\/(.+)$/, reply: () => ({ body: quiet }) }], hash: '#/traces/sessions/sess-42' });
    await screen.findByRole('list', { name: 'Traces of this session' });
    expect(screen.getByRole('group', { name: 'Errors, 0' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: /^Errors/ })).toBeNull();
  });

  it('a session id with a slash opens its page, which says so when it has no trace', async () => {
    const { calls, user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    await user.click(within(table).getByRole('link', { name: 'sess 4/2' }));
    const empty = (await screen.findByText('No traces in this session')).closest('.empty')!;
    expect(empty.querySelector('.empty-b')?.textContent).toBe('Its calls were sent with this session id but outside any trace.');
    expect(within(empty as HTMLElement).getByRole('link', { name: 'All sessions' }).getAttribute('href')).toBe('#/traces/sessions');
    expect(screen.getByRole('heading', { name: 'sess 4/2' })).toBeTruthy();
    expect(location.hash).toBe('#/traces/sessions/sess%204%2F2');
    expect(calls.some((c) => c.path === '/admin/v1/sessions/sess%204%2F2')).toBe(true);
    expect(screen.queryByRole('list', { name: 'Traces of this session' })).toBeNull();
    expect(screen.queryByRole('table', { name: 'Calls outside traces' })).toBeNull();
    expect(fact('User').textContent).toBe(NONE);
  });

  it('a missing session shows the 404 message', async () => {
    renderWithApp({ routes: [detail], hash: '#/traces/sessions/sess-404' });
    expect(await screen.findByText('session sess-404 is not stored')).toBeTruthy();
  });
});

describe('sessions: eval actions', () => {
  it('the header holds the two actions; with a sensitive trace it holds neither, and a chip after its status says why', async () => {
    renderWithApp({ routes: [detail], hash: '#/traces/sessions/sess-42' });
    let header = (await screen.findByRole('heading', { name: 'sess-42' })).closest('header')!;
    for (const name of ['Add session to dataset', 'Send to labels']) {
      expect((await within(header).findByRole('button', { name })).getAttribute('aria-disabled')).toBeNull();
    }
    expect(screen.queryByText('Sensitive')).toBeNull();

    const secret: FixtureRoute = {
      method: 'GET', path: '/admin/v1/sessions/sess-42',
      reply: () => ({ body: { ...DETAIL, traces: DETAIL.traces.map((t, i) => (i === 0 ? { ...t, sensitive: true } : t)) } }),
    };
    cleanup();
    renderWithApp({ routes: [secret, detail], hash: '#/traces/sessions/sess-42' });
    header = (await screen.findByRole('heading', { name: 'sess-42' })).closest('header')!;
    // The chip is the trace page's own, with the sentence as its description. A button that could do nothing is
    // not drawn, and no banner stands over the tiles.
    const chip = await within(header).findByText('Sensitive', { selector: '.chip' });
    expect(document.getElementById(chip.closest('[tabindex="0"]')!.getAttribute('aria-describedby')!)!.textContent)
      .toBe('A trace of this session is sensitive, so no dataset or label takes the session.');
    expect(document.querySelector('.note')).toBeNull();
    expect(within(header).queryByRole('button')).toBeNull();
  });
});
