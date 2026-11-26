// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { timeOfDay } from '../../lib/format';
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
// Call F failed on both vendors: a rate limit from fake-a, then a timeout from fake-b.
const F = '0193a1b2-0000-7000-8000-00000000000f';
const F1 = row({ id: F, call_id: F, operation: 'support.failed', status: 'error', error_kind: 'rate_limit', http_status: 429, finish_reason: '', latency_ms: 180, cost_usd: 0, started_at: '2026-11-23T11:30:00Z' });
const F2 = row({ id: '0193a1b2-0000-7000-8000-0000000000f2', call_id: F, operation: 'support.failed', attempt: 2, fell_back: true, vendor: 'fake-b', status: 'error', error_kind: 'timeout', finish_reason: '', latency_ms: 30000, cost_usd: 0, started_at: '2026-11-23T11:30:00.220Z' });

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
    expect(rows[0].querySelector('.c-lat')?.textContent).toBe('1.7 s'); // the whole call, as its panel says: 200 ms + 1530 ms

    await user.click(rows[0]);
    expect(window.location.hash).toBe(`#/calls/${A}`);
  });

  it('filters calls, counts tiers from 1, and opens a call id typed in the filter', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls' });
    await screen.findAllByRole('link', { name: /support\.reply/ });

    await user.click(screen.getByRole('button', { name: 'Failed' }));
    expect(window.location.hash).toBe('#/calls?outcome=failed');
    expect(calls.filter((c) => c.path === '/admin/v1/calls').every((c) => !c.query.has('status') && !c.query.has('outcome'))).toBe(true);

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
    expect(window.location.hash).toBe(`#/calls/${B}?model=small-1&tier=2&since=2026-11-20`);
  });

  it('clears a typed call id from the field once its call opens, so closing it leaves the filters only', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls?model=large-1' });
    await screen.findAllByRole('link', { name: /support\.reply/ });
    const field = () => screen.getByLabelText('Filter or call id') as HTMLInputElement;
    expect(field().value).toBe('model:large-1');

    await user.type(field(), ` ${A}{Enter}`);
    expect(window.location.hash).toBe(`#/calls/${A}?model=large-1`);
    expect(await screen.findByText('Where is my order 1042?')).toBeTruthy();
    expect(field().value).toBe('model:large-1');

    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe('#/calls?model=large-1');
    expect(field().value).toBe('model:large-1');

    // Adding a filter now keeps the closed call closed.
    await user.type(field(), ' vendor:fake-b{Enter}');
    expect(window.location.hash).toBe('#/calls?model=large-1&vendor=fake-b');
  });

  it('marks a sensitive call with a lock and a refused call in amber, and dates a call older than today', async () => {
    const old = new Date(2026, 10, 20, 14, 3, 27).toISOString(); // Nov 20, 14:03 in local time
    const R = '0193a1b2-0000-7000-8000-0000000000e1';
    const R1 = row({ id: R, call_id: R, operation: 'support.limited', status: 'refused', error_kind: 'limited', cost_usd: 0, latency_ms: 0, started_at: old });
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [B1, C1, R1], next_cursor: '' } }) };
    renderWithApp({ routes: [list], hash: '#/calls' });

    const sensitive = await screen.findByRole('link', { name: /agents\.plan/ });
    expect(within(sensitive).getByTitle('Sensitive: text never stored')).toBeTruthy();
    expect(within(screen.getByRole('link', { name: /support\.classify/ })).queryByTitle('Sensitive: text never stored')).toBeNull();

    const refused = screen.getByRole('link', { name: /support\.limited/ });
    const status = refused.querySelector('.c-st .st')!;
    expect(status.textContent).toBe('Refused');
    expect(status.classList.contains('warn')).toBe(true);
    expect(refused.querySelector('.c-time')?.textContent).toBe('Nov 20, 14:03');
    expect(sensitive.querySelector('.c-time')?.textContent).toBe(timeOfDay(C1.started_at as string));
  });

  it('shows all calls again on All, keeping the other filters', async () => {
    const failed: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [A2, A1, B1, F2, F1], next_cursor: '' } }) };
    const { user, calls } = renderWithApp({ routes: [failed], hash: '#/calls?outcome=failed&model=large-1' });
    await screen.findAllByRole('link', { name: /support\.failed/ });
    expect(screen.getByRole('button', { name: 'Failed' }).getAttribute('aria-pressed')).toBe('true');

    await user.click(screen.getByRole('button', { name: 'All' }));
    expect(window.location.hash).toBe('#/calls?model=large-1');
    expect(await screen.findByRole('link', { name: /support\.reply/ })).toBeTruthy();
    expect(calls.filter((c) => c.path === '/admin/v1/calls').at(-1)!.query.get('model')).toBe('large-1');
    expect(screen.getByRole('button', { name: 'All' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('shows the calls that failed on Failed, not a failed attempt a later vendor recovered', async () => {
    const failed: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [A2, A1, B1, F2, F1], next_cursor: '' } }) };
    const { user, calls } = renderWithApp({ routes: [failed], hash: '#/calls' });
    await screen.findAllByRole('link', { name: /support\.reply/ });

    await user.click(screen.getByRole('button', { name: 'Failed' }));
    const name = /support\.(reply|classify|failed)/;
    await waitFor(() => expect(screen.getAllByRole('link', { name })).toHaveLength(1)); // call A fell back and answered: not failed
    const rows = screen.getAllByRole('link', { name });
    expect(rows[0].textContent).toContain('support.failed');
    expect(rows[0].querySelector('.c-st')?.textContent).toBe('Timeout'); // its last attempt's
    expect(rows[0].querySelector('.c-lat')?.textContent).toBe('30 s');
    expect(within(rows[0]).getByTitle('Fell back after 2 attempts')).toBeTruthy();
    expect(calls.filter((c) => c.path === '/admin/v1/calls').every((c) => !c.query.has('status'))).toBe(true);
  });

  it('keeps a failed attempt as asked by status:error, which is an attempt\'s', async () => {
    const { calls } = renderWithApp({ routes, hash: '#/calls?status=error' });
    await screen.findAllByRole('link', { name: /support\.reply/ });
    expect(calls.filter((c) => c.path === '/admin/v1/calls').at(-1)!.query.get('status')).toBe('error');
    expect(screen.getByRole('button', { name: 'Failed' }).getAttribute('aria-pressed')).toBe('false');
    expect(screen.getByRole('button', { name: 'All' }).getAttribute('aria-pressed')).toBe('false');
  });

  it('loads more when no call loaded so far failed', async () => {
    const paged: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/calls',
      reply: (req) => req.query.get('cursor') === 'p2'
        ? { body: { calls: [F2, F1], next_cursor: '' } }
        : { body: { calls: [A2, A1, B1], next_cursor: 'p2' } },
    };
    const { user } = renderWithApp({ routes: [paged], hash: '#/calls?outcome=failed' });

    expect(await screen.findByText('None of the latest 2 calls failed.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await screen.findByRole('link', { name: /support\.failed/ })).toBeTruthy();
    expect(screen.queryByText('None of the latest 2 calls failed.')).toBeNull();
  });

  it('says why a call failed on the phone\'s line too', async () => {
    const failed: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [B1, F2, F1], next_cursor: '' } }) };
    renderWithApp({ routes: [failed], hash: '#/calls' });

    const f = await screen.findByRole('link', { name: /support\.failed/ });
    expect(f.querySelector('.c-op .c-why.fail')?.textContent).toBe('Timeout');
    expect(screen.getByRole('link', { name: /support\.classify/ }).querySelector('.c-why')).toBeNull();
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

describe('call panel', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-23T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('opens a call with its timeline, tokens and captured text', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls' });
    const rows = await screen.findAllByRole('link', { name: /support\.(reply|classify)|agents\.plan/ });

    await user.click(rows[0]);
    expect(await screen.findByText('Where is my order 1042?')).toBeTruthy();
    expect(screen.getByText('Answer in one short paragraph.')).toBeTruthy();
    expect(screen.getByText('Order 1042 left the warehouse today.').closest('details')).toBeNull();
    expect(screen.getByText('The order number is in the question.').closest('details')).toBeTruthy(); // thinking, apart
    expect(screen.getByText('Empty answer after 180 ms')).toBeTruthy();  // the failed first attempt
    expect(screen.getByText('Tier 2')).toBeTruthy();
    expect(screen.getByText('Cut off at the token limit.')).toBeTruthy();
    expect(screen.getByText('800')).toBeTruthy();                    // cached tokens of the final attempt
    expect(screen.getByText('Cut to the capture size limit: the start was kept.')).toBeTruthy();
    expect(calls.some((c) => c.path === `/admin/v1/calls/${A}/capture`)).toBe(true);
  });

  it('never asks for the text of a sensitive call', async () => {
    const { calls } = renderWithApp({ routes, hash: `#/calls/${C}` });
    expect(await screen.findByText('Not stored')).toBeTruthy();
    expect(calls.some((c) => c.path.endsWith('/capture'))).toBe(false);
  });
});

describe('call panel details', () => {
  const D = '0193a1b2-0000-7000-8000-00000000000d';
  const D1 = row({ id: D, call_id: D, status: 'error', error_kind: 'rate_limit', http_status: 429, error_message: 'Slow down, please.', finish_reason: '', latency_ms: 180, cost_usd: 0 });
  const D2 = row({
    id: '0193a1b2-0000-7000-8000-0000000000d2', call_id: D, attempt: 2, fell_back: true, tier: 1, vendor: 'fake-b', vendor_model: 'b-large',
    started_at: '2026-11-23T11:58:00.400Z', latency_ms: 1100, cost_usd: 0.02, has_capture: true, tenant: 'tenant-a', entity: 'ticket-7',
    variant: 'b', prompt_name: 'reply', prompt_version: 8,
    usage: { ...NO_TOKENS, input_tokens: 900, cache_write_tokens: 1000, cache_write_long_tokens: 500, output_tokens: 40, raw: { prompt_tokens: 2400 } },
  });
  const R1 = row({ id: '0193a1b2-0000-7000-8000-0000000000e1', call_id: '0193a1b2-0000-7000-8000-0000000000e1', status: 'refused', error_kind: 'limited', cost_usd: 0, latency_ms: 0 });
  const HTML = '<img src=x onerror=alert(1)> <a href="https://example.com">see</a>';
  const capture = {
    request: JSON.stringify({
      messages: [
        { role: 'user', content: [{ type: 'text', text: HTML }] },
        { role: 'assistant', tool_calls: [{ id: 't1', name: 'lookup_order', arguments: { id: 7 } }] },
        { role: 'tool', tool_call_id: 't1', content: [{ type: 'tool_result', tool_call_id: 't1', text: '{"status":"lost"}' }] },
      ],
    }),
    response: 'y'.repeat(25000),
    truncated: false,
  };
  const detail: FixtureRoute[] = [
    { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [D2, D1, R1], next_cursor: '' } }) },
    { method: 'GET', path: `/admin/v1/calls/${D}`, reply: () => ({ body: { call_id: D, attempts: [D1, D2] } }) },
    { method: 'GET', path: `/admin/v1/calls/${D}/capture`, reply: () => ({ body: capture }) },
    { method: 'GET', path: `/admin/v1/calls/${R1.id}`, reply: () => ({ body: { call_id: R1.id, attempts: [R1] } }) },
  ];

  it('shows each attempt, the stats, the tokens, and tool calls as boxes', async () => {
    renderWithApp({ routes: detail, hash: `#/calls/${D}` });
    expect(await screen.findByText('lookup_order')).toBeTruthy();
    expect(screen.getByText('Rate limit (429) after 180 ms')).toBeTruthy();
    expect(screen.getByText('Slow down, please.')).toBeTruthy();
    expect(screen.getByText('Answered in 1.1 s')).toBeTruthy();
    expect(screen.getByText('$0.0200', { selector: '.pstats b' })).toBeTruthy();
    expect(screen.getByText('1.5 s', { selector: '.pstats b' })).toBeTruthy();  // 400 ms to the second attempt, then 1.1 s
    expect(screen.getByText('prompt reply v8')).toBeTruthy();
    expect(screen.getByText('tenant-a')).toBeTruthy();
    expect(screen.getByText('Cache writes')).toBeTruthy();
    expect(screen.getByText('1.5k')).toBeTruthy();
    expect(screen.getByText("Vendor's usage").closest('details')?.open).toBe(false);
    expect(screen.getByText('Tool result')).toBeTruthy();
    expect(screen.getByText('Cut at 20,000 characters.')).toBeTruthy();
    expect(screen.queryByText('Cut to the capture size limit: the start was kept.')).toBeNull();
  });

  it('renders captured text as text, never as markup or a link', async () => {
    renderWithApp({ routes: detail, hash: `#/calls/${D}` });
    expect(await screen.findByText(HTML)).toBeTruthy();
    const panel = document.querySelector('.panel')!;
    expect(panel.querySelector('img')).toBeNull();
    expect(panel.querySelector('a[href^="https:"]')).toBeNull();
  });

  it('shows a refused call', async () => {
    renderWithApp({ routes: detail, hash: `#/calls/${R1.id}` });
    expect(await screen.findByText("Refused: Over bobr's limit")).toBeTruthy();
    expect(screen.getByText('No text was kept')).toBeTruthy();
    expect(screen.getByText("The call was refused: Over bobr's limit.")).toBeTruthy();
    expect(screen.queryByText('Capture was off for this call.')).toBeNull();
  });

  // The gateway keeps text only for an answer: a failed call's note says how it ended, not that capture was off.
  it('says a failed call failed, where an answered one had capture off', async () => {
    const failed: FixtureRoute[] = [
      { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [F2, F1, B1], next_cursor: '' } }) },
      { method: 'GET', path: `/admin/v1/calls/${F}`, reply: () => ({ body: { call_id: F, attempts: [F1, F2] } }) },
      { method: 'GET', path: `/admin/v1/calls/${B}`, reply: () => ({ body: { call_id: B, attempts: [B1] } }) },
    ];
    const { calls } = renderWithApp({ routes: failed, hash: `#/calls/${F}` });
    expect(await screen.findByText('The call failed: Timeout.')).toBeTruthy();
    expect(screen.getByText('No text was kept')).toBeTruthy();
    expect(screen.queryByText('Capture was off for this call.')).toBeNull();
    expect(calls.some((c) => c.path.endsWith('/capture'))).toBe(false);

    window.location.hash = `#/calls/${B}`;
    expect(await screen.findByText('Capture was off for this call.')).toBeTruthy();
    expect(screen.queryByText(/^The call failed/)).toBeNull();
  });

  it('closes on Esc and on the close button, keeping the filters', async () => {
    const { user } = renderWithApp({ routes: detail, hash: `#/calls/${D}?model=large-1` });
    await screen.findByText('lookup_order');
    await user.keyboard('{Escape}');
    expect(window.location.hash).toBe('#/calls?model=large-1');

    window.location.hash = `#/calls/${B}?model=large-1`;
    expect(await screen.findByText('No call with this id.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe('#/calls?model=large-1');
  });

  it.each([
    [404, 'no capture for this call', 'The text has expired'],
    [500, 'The store is not reachable.', 'The store is not reachable.'],
  ])('says why there is no text on a %i', async (status, message, shown) => {
    const failing: FixtureRoute = {
      method: 'GET', path: `/admin/v1/calls/${D}/capture`,
      reply: () => ({ status, body: { error: { code: status === 404 ? 'not_found' : 'internal', message } } }),
    };
    renderWithApp({ routes: [failing, ...detail], hash: `#/calls/${D}` });
    expect(await screen.findByText(shown)).toBeTruthy();
    expect(screen.queryByText('Request')).toBeNull();
  });
});
