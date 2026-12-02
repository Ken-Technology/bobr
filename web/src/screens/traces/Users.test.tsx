// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, within } from '@testing-library/react';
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

const total = (label: string) => screen.getByText(label, { selector: 'dt' }).nextElementSibling as HTMLElement;

describe('users', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  it('lists users', async () => {
    const { calls } = renderWithApp({ routes, hash: '#/traces/users' });
    const table = await screen.findByRole('table', { name: 'Users' });
    expect(within(table).getAllByRole('columnheader').map((th) => th.textContent))
      .toEqual(['User', 'Traces', 'Sessions', 'Cost', 'Errors', 'Last seen']);
    const rows = within(table).getAllByRole('row').slice(1);
    expect(rows.map((r) => [...r.querySelectorAll('td')].map((td) => td.textContent))).toEqual([
      ['user-7', '12', '2', '$0.0456', '3', '2 h ago'],
      ['user-8', '4', '1', '$1.25', '0', 'just now'],
    ]);
    expect(within(rows[0]).getByRole('link', { name: 'user-7' }).getAttribute('href')).toBe('#/traces/users/user-7');
    expect(within(screen.getByRole('list', { name: 'User cards' })).getAllByRole('listitem')).toHaveLength(2);
    const sent = calls.find((c) => c.path === '/admin/v1/users')!;
    expect(Date.parse(sent.query.get('since')!)).toBe(NOW.getTime() - 24 * HOUR);
    expect(sent.query.get('limit')).toBe('50');
  });

  it('a user shows totals and sessions and links to their traces', async () => {
    renderWithApp({ routes, hash: '#/traces/users/user-7' });
    const table = await screen.findByRole('table', { name: 'Sessions' });
    expect(screen.getByRole('heading', { name: 'user-7' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Users' }).getAttribute('href')).toBe('#/traces/users');
    expect(['Traces', 'Sessions', 'Cost', 'Errors'].map((l) => total(l).textContent)).toEqual(['12', '2', '$0.0456', '3']);
    expect(total('First seen').textContent).toMatch(/^Nov 23, \d\d:\d\d UTC$/);
    expect(total('Last seen').textContent).toMatch(/^Nov 24, \d\d:\d\d UTC$/);

    const traces = screen.getByRole('link', { name: 'Traces of this user' }).getAttribute('href')!;
    expect(traces).toBe('#/traces?q=user%3Auser-7');
    expect(new URLSearchParams(traces.split('?')[1]).get('q')).toBe('user:user-7');

    expect(within(table).getAllByRole('row').slice(1).map((r) => r.querySelector('td')!.textContent)).toEqual(['sess-42', 'sess-99']);
    expect(within(table).getByRole('link', { name: 'sess-99' }).getAttribute('href')).toBe('#/traces/sessions/sess-99');
  });

  it('a missing user shows the 404 message', async () => {
    renderWithApp({ routes, hash: '#/traces/users/user-0' });
    expect(await screen.findByText('user user-0 is not stored')).toBeTruthy();
  });
});
