// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';

const A = '0193a1b2-0000-7000-8000-00000000000a';
const B = '0193a1b2-0000-7000-8000-00000000000b';
const C = '0193a1b2-0000-7000-8000-00000000000c';
const NO_TOKENS = { input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0 };

function row(over: Record<string, unknown>) {
  return {
    id: '', call_id: '', attempt: 1, project: 'demo', started_at: '2026-11-23T11:58:00Z', operation: 'support.reply',
    group: 'support', variant: 'default', type: 'chat', model: 'large-1', model_version: 1, vendor: 'fake-a',
    vendor_model: 'a-large', status: 'ok', finish_reason: 'stop', tier: 0,
    usage: { input_tokens: 1200, cache_read_tokens: 800, cache_write_tokens: 0, cache_write_long_tokens: 0, reasoning_tokens: 300, output_tokens: 210 },
    cost_usd: 0.0123, cost_source: 'price_table', latency_ms: 1530, cache_status: 'off', trusted: true, source: 'gateway',
    ...over,
  };
}

// Call A got an empty answer from fake-a in tier 1 (billed), then an answer cut at the token limit from fake-b in tier 2.
// Call B answered at once. Newest first, as the server answers.
const A1 = row({ id: A, call_id: A, status: 'error', error_kind: 'empty_output', http_status: 200, finish_reason: '', latency_ms: 180, cost_usd: 0.004 });
const A2 = row({ id: '0193a1b2-0000-7000-8000-0000000000a2', call_id: A, attempt: 2, fell_back: true, tier: 1, vendor: 'fake-b', vendor_model: 'b-large', started_at: '2026-11-23T11:58:00.200Z', finish_reason: 'length', has_capture: true });
const B1 = row({ id: B, call_id: B, operation: 'support.classify', model: 'small-1', vendor: 'fake-b', started_at: '2026-11-23T11:50:00Z' });
const C1 = row({ id: C, call_id: C, operation: 'agents.plan', sensitive: true, started_at: '2026-11-23T11:40:00Z' });

const CAPTURE = {
  request: JSON.stringify({ system: [{ type: 'text', text: 'Answer in one short paragraph.' }], messages: [{ role: 'user', content: [{ type: 'text', text: 'Where is my order 1042?' }] }] }),
  response: JSON.stringify({ id: 'r1', vendor_model: 'b-large', content: [{ type: 'thinking', text: 'The order number is in the question.' }, { type: 'text', text: 'Order 1042 left the warehouse today.' }], finish_reason: 'length', usage: NO_TOKENS }),
  truncated: true,
};

const routes: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [A2, A1, B1, C1], next_cursor: '' } }) },
  { method: 'GET', path: `/admin/v1/calls/${A}`, reply: () => ({ body: { call_id: A, attempts: [A1, A2] } }) },
  { method: 'GET', path: `/admin/v1/calls/${A}/capture`, reply: () => ({ body: CAPTURE }) },
  { method: 'GET', path: `/admin/v1/calls/${C}`, reply: () => ({ body: { call_id: C, attempts: [C1] } }) },
];

describe('calls', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-23T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('groups attempts under their call, with the cost of every attempt', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls' });

    const rows = await screen.findAllByRole('link', { name: /support\.(reply|classify)|agents\.plan/ });
    expect(rows).toHaveLength(3);                                   // four attempt rows, three calls
    expect(screen.getByTitle('Fell back after 2 attempts')).toBeTruthy();
    expect(rows[0].textContent).toContain('$0.0163');               // both attempts' cost: 0.004 + 0.0123

    await user.click(rows[0]);
    expect(window.location.hash).toBe(`#/calls/${A}`);
  });

  it('filters calls, counts tiers from 1, and opens a call id typed in the filter', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls' });
    await screen.findAllByRole('link', { name: /support\.reply/ });

    await user.click(screen.getByRole('button', { name: 'Failed' }));
    expect(calls.some((c) => c.path === '/admin/v1/calls' && c.query.get('status') === 'error')).toBe(true);

    const filter = screen.getByLabelText('Filter or call id');
    await user.clear(filter);
    await user.type(filter, 'model:small-1 tier:2 since:2026-11-20{Enter}');
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/calls' && c.query.get('tier') === '1')).toBe(true));
    const last = calls.filter((c) => c.path === '/admin/v1/calls').at(-1)!;
    expect(last.query.get('model')).toBe('small-1');
    expect(last.query.get('since')).toBe('2026-11-20T00:00:00Z');
    expect(last.query.get('status')).toBeNull();
    expect(window.location.hash).toContain('tier=2');

    await user.clear(filter);
    await user.type(filter, `${B}{Enter}`);
    expect(window.location.hash.startsWith(`#/calls/${B}`)).toBe(true);
  });

  it('loads more, grouping a new attempt under a call already shown', async () => {
    const D = '0193a1b2-0000-7000-8000-00000000000d';
    const D1 = row({ id: D, call_id: D, operation: 'search.embed', model: 'embed-1', started_at: '2026-11-23T11:30:00Z' });
    const paged: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/calls',
      reply: (req) => req.query.get('cursor') === 'p2'
        ? { body: { calls: [A1, D1], next_cursor: '' } }
        : { body: { calls: [A2, B1, C1], next_cursor: 'p2' } },
    };
    const { user, calls } = renderWithApp({ routes: [paged], hash: '#/calls' });
    const name = /support\.(reply|classify)|agents\.plan|search\.embed/;

    const rows = await screen.findAllByRole('link', { name });
    expect(rows).toHaveLength(3);
    expect(rows[0].textContent).toContain('$0.0123');

    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(screen.getAllByRole('link', { name })).toHaveLength(4)); // A1 joins call A, D is new
    expect(screen.getAllByRole('link', { name })[0].textContent).toContain('$0.0163');
    const more = calls.filter((c) => c.path === '/admin/v1/calls').at(-1)!;
    expect(more.query.get('cursor')).toBe('p2');
    expect(more.query.get('limit')).toBe('100');
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('says why the list is empty', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [], next_cursor: '' } }) };
    const { user } = renderWithApp({ routes: [none], hash: '#/calls' });
    expect(await screen.findByText('No calls yet.')).toBeTruthy();
    expect(screen.getByText('Calls through the gateway show up here.')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'Failed' }));
    expect(await screen.findByText('No failed calls.')).toBeTruthy();

    const filter = screen.getByLabelText('Filter or call id');
    await user.clear(filter);
    await user.type(filter, 'support.reply{Enter}'); // free text is the operation's name
    expect(await screen.findByText('No calls match these filters.')).toBeTruthy();
    expect(window.location.hash).toBe('#/calls?operation=support.reply');
  });

  it('shows a failed list with a retry', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/calls',
      reply: () => fail
        ? { status: 500, body: { error: { code: 'internal', message: 'The ledger is not reachable.' } } }
        : { body: { calls: [B1], next_cursor: '' } },
    };
    const { user } = renderWithApp({ routes: [flaky], hash: '#/calls' });
    expect(await screen.findByText('The ledger is not reachable.')).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('link', { name: /support\.classify/ })).toBeTruthy();
  });
});
