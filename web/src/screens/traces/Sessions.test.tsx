// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { CallRow } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { summary } from './fixtures_list';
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
    { ...summary(2, { name: 'invoke_agent shop-search', started_at: '2026-11-24T09:30:00Z' }), input: null, output: null },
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

// total is the value of a total by its label.
const total = (label: string) => screen.getByText(label, { selector: 'dt' }).nextElementSibling as HTMLElement;

describe('sessions', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  it('lists sessions', async () => {
    const { calls, user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    expect(within(table).getAllByRole('columnheader').map((th) => th.textContent))
      .toEqual(['Session', 'User', 'First (UTC)', 'Last', 'Traces', 'Calls', 'Cost', 'Errors']);
    const rows = within(table).getAllByRole('row').slice(1);
    const cells = [...rows[0].querySelectorAll('td')].map((td) => td.textContent);
    expect(cells[0]).toBe('sess-42');
    expect(cells[1]).toBe('user-7');
    expect(cells[2]).toMatch(/^Nov 24, \d\d:\d\d$/);
    expect(cells.slice(3)).toEqual(['15 min ago', '2', '3', '$0.0123', '1']);
    expect(within(rows[0]).getByRole('link', { name: 'sess-42' }).getAttribute('href')).toBe('#/traces/sessions/sess-42');
    expect(within(rows[0]).getByRole('link', { name: 'user-7' }).getAttribute('href')).toBe('#/traces/users/user-7');
    expect(within(screen.getByRole('list', { name: 'Session cards' })).getAllByRole('listitem')).toHaveLength(3);
    expect(screen.getByRole('link', { name: 'Sessions' }).getAttribute('aria-current')).toBe('page');

    const sent = calls.filter((c) => c.path === '/admin/v1/sessions');
    expect(Date.parse(sent[0].query.get('since')!)).toBe(NOW.getTime() - 24 * HOUR);
    expect(sent[0].query.get('limit')).toBe('50');
    await user.click(within(screen.getByRole('group', { name: 'Time range' })).getByRole('button', { name: '7 days' }));
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/sessions')).toHaveLength(2));
    expect(Date.parse(calls.filter((c) => c.path === '/admin/v1/sessions')[1].query.get('since')!)).toBe(NOW.getTime() - 168 * HOUR);
    expect(location.hash).toBe('#/traces/sessions?range=7d');
  });

  it('a session shows its traces in order with their text and its calls outside traces', async () => {
    renderWithApp({ routes: [detail], hash: '#/traces/sessions/sess-42' });
    const list = await screen.findByRole('list', { name: 'Traces of this session' });
    expect(screen.getByRole('heading', { name: 'sess-42' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Sessions' }).getAttribute('href')).toBe('#/traces/sessions');
    expect(within(total('User')).getByRole('link', { name: 'user-7' }).getAttribute('href')).toBe('#/traces/users/user-7');
    expect([total('Traces'), total('Calls'), total('Cost'), total('Errors')].map((d) => d.textContent)).toEqual(['2', '3', '$0.0123', '1']);

    const cards = within(list).getAllByRole('listitem');
    expect(cards.map((c) => c.querySelector('a')!.textContent)).toEqual(['invoke_agent support-bot', 'invoke_agent shop-search']);
    expect(cards[0].querySelector('a')!.getAttribute('href')).toBe(`#/traces/t/${summary(1).trace_id}`);
    expect([...cards[0].querySelectorAll('pre')].map((p) => p.textContent)).toEqual(['Where is my order 1042?', 'It ships on Tuesday.']);
    expect(cards[1].querySelectorAll('pre')).toHaveLength(0);
    expect(within(cards[1]).getAllByText('No text')).toHaveLength(2);

    const outside = screen.getByRole('table', { name: 'Calls outside traces' });
    const row = within(outside).getAllByRole('row')[1];
    expect(within(row).getByText('support.reply')).toBeTruthy();
    expect(within(row).getAllByRole('link')[0].getAttribute('href')).toBe(`#/calls/${CALL.call_id}`);
  });

  it('a session id with a slash opens its page', async () => {
    const { calls, user } = renderWithApp({ routes: [list, detail], hash: '#/traces/sessions' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    await user.click(within(table).getByRole('link', { name: 'sess 4/2' }));
    expect(await screen.findByRole('list', { name: 'Traces of this session' })).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'sess 4/2' })).toBeTruthy();
    expect(location.hash).toBe('#/traces/sessions/sess%204%2F2');
    expect(calls.some((c) => c.path === '/admin/v1/sessions/sess%204%2F2')).toBe(true);
    expect(screen.queryByRole('table', { name: 'Calls outside traces' })).toBeNull();
  });

  it('a missing session shows the 404 message', async () => {
    renderWithApp({ routes: [detail], hash: '#/traces/sessions/sess-404' });
    expect(await screen.findByText('session sess-404 is not stored')).toBeTruthy();
  });
});

describe('sessions: eval actions', () => {
  it('the header holds the two actions, disabled when a trace is sensitive', async () => {
    renderWithApp({ routes: [detail], hash: '#/traces/sessions/sess-42' });
    let header = (await screen.findByRole('heading', { name: 'sess-42' })).closest('header')!;
    for (const name of ['Add session to dataset', 'Send to labels']) {
      expect((await within(header).findByRole('button', { name }) as HTMLButtonElement).disabled).toBe(false);
    }

    const secret: FixtureRoute = {
      method: 'GET', path: '/admin/v1/sessions/sess-42',
      reply: () => ({ body: { ...DETAIL, traces: DETAIL.traces.map((t, i) => (i === 0 ? { ...t, sensitive: true } : t)) } }),
    };
    cleanup();
    renderWithApp({ routes: [secret, detail], hash: '#/traces/sessions/sess-42' });
    header = (await screen.findByRole('heading', { name: 'sess-42' })).closest('header')!;
    for (const name of ['Add session to dataset', 'Send to labels']) {
      expect((await within(header).findByRole('button', { name }) as HTMLButtonElement).disabled).toBe(true);
    }
    expect(within(header).getByText('Sensitive session: no dataset or label keeps its text')).toBeTruthy();
  });
});
