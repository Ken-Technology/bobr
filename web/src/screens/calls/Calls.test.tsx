// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { parseRequest, parseResponse } from './capture';

// The parsers run as they are; the spies count the runs.
vi.mock('./capture', async (importOriginal) => {
  const m = await importOriginal<typeof import('./capture')>();
  return { ...m, parseRequest: vi.fn(m.parseRequest), parseResponse: vi.fn(m.parseResponse) };
});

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

// Call A got an empty answer from fake-a in tier 0 (billed), then an answer cut at the token limit from fake-b in tier 1.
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

// lastList is the latest request for the call list.
const lastList = (calls: ApiRequest[]) => calls.filter((c) => c.path === '/admin/v1/calls').at(-1)!;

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
    expect(rows[0].textContent).toContain('$0.02');               // both attempts' cost: 0.004 + 0.0123
    expect(rows[0].querySelector('.c-lat')?.textContent).toBe('1.7 s'); // the whole call, as its panel says: 200 ms + 1530 ms

    await user.click(rows[0]);
    expect(window.location.hash).toBe(`#/calls/${A}`);
  });

  it('filters calls with the grammar, and opens a call id typed in the filter', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls' });
    await screen.findAllByRole('link', { name: /support\.reply/ });

    await user.click(screen.getByRole('button', { name: 'Failed' }));
    expect(window.location.hash).toBe('#/calls?outcome=failed');
    expect(calls.filter((c) => c.path === '/admin/v1/calls').every((c) => !c.query.has('status') && !c.query.has('outcome'))).toBe(true);

    const filter = screen.getByLabelText('Filter or call id') as HTMLInputElement;
    expect(filter.value).toBe('outcome:failed');
    await user.clear(filter);
    await user.type(filter, 'model:small-1 tier:1 since:2026-11-20{Enter}');
    await waitFor(() => expect(lastList(calls).query.get('q')).toBe('model:small-1 tier:1'));
    const last = lastList(calls);
    expect(last.query.get('since')).toBe('2026-11-20T00:00:00Z');
    expect(last.query.get('model')).toBeNull();
    expect(last.query.get('tier')).toBeNull();
    expect(window.location.hash).toBe('#/calls?q=model%3Asmall-1%20tier%3A1&since=2026-11-20');

    await user.clear(filter);
    await user.type(filter, `${B}{Enter}`);
    expect(window.location.hash).toBe(`#/calls/${B}?q=model%3Asmall-1%20tier%3A1&since=2026-11-20`);
  });

  it('clears a typed call id from the field once its call opens, so closing it leaves the filters only', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls?model=large-1' });
    await screen.findAllByRole('link', { name: /support\.reply/ });
    const field = () => screen.getByLabelText('Filter or call id') as HTMLInputElement;
    expect(field().value).toBe('model:large-1');

    await user.clear(field());
    await user.type(field(), `${A}{Enter}`);
    expect(window.location.hash).toBe(`#/calls/${A}?model=large-1`);
    expect(await screen.findByText('Where is my order 1042?')).toBeTruthy();
    expect(field().value).toBe('model:large-1');

    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe('#/calls?model=large-1');
    expect(field().value).toBe('model:large-1');

    // Adding a filter now keeps the closed call closed, and writes the link in the new form.
    await user.type(field(), ' vendor:fake-b{Enter}');
    expect(window.location.hash).toBe('#/calls?q=model%3Alarge-1%20vendor%3Afake-b');
  });

  it("says why a locked call's text is not stored: its operation is sensitive, or the call required zero retention", async () => {
    const Z = '0193a1b2-0000-7000-8000-0000000000e2';
    const Z1 = row({ id: Z, call_id: Z, operation: 'support.reply', sensitive: true, privacy: 'zdr', started_at: '2026-11-23T11:45:00Z' });
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [C1, Z1], next_cursor: '' } }) };
    renderWithApp({ routes: [list], hash: '#/calls' });

    const zdr = await screen.findByRole('link', { name: /support\.reply/ });
    expect(within(zdr).getByTitle('Text not stored: the call required zero retention')).toBeTruthy();
    expect(within(screen.getByRole('link', { name: /agents\.plan/ })).getByTitle('Text not stored: its operation is sensitive')).toBeTruthy();
    expect(screen.getByText('Text not stored')).toBeTruthy(); // the legend
    expect(screen.queryByText('Sensitive, text not stored')).toBeNull();
  });

  it('marks a sensitive call with a lock and a refused call in amber, and dates a call older than today', async () => {
    const old = '2026-11-20T14:03:27Z'; // Nov 20, 14:03 UTC, whatever the browser's zone
    const R = '0193a1b2-0000-7000-8000-0000000000e1';
    const R1 = row({ id: R, call_id: R, operation: 'support.limited', status: 'refused', error_kind: 'limited', cost_usd: 0, latency_ms: 0, started_at: old });
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [B1, C1, R1], next_cursor: '' } }) };
    renderWithApp({ routes: [list], hash: '#/calls' });

    const sensitive = await screen.findByRole('link', { name: /agents\.plan/ });
    expect(within(sensitive).getByTitle(/^Text not stored: /)).toBeTruthy();
    expect(within(screen.getByRole('link', { name: /support\.classify/ })).queryByTitle(/^Text not stored/)).toBeNull();

    const refused = screen.getByRole('link', { name: /support\.limited/ });
    const status = refused.querySelector('.c-st .st')!;
    expect(status.textContent).toBe('Refused');
    expect(status.classList.contains('warn')).toBe(true);
    // Times are UTC: the column head says so, and on a phone, which hides the heads, one line above
    // the list says so once; the line under each call ends in its time.
    expect(document.querySelector('.ctr.th')?.firstElementChild?.textContent).toBe('Time (UTC)');
    expect(document.querySelectorAll('.c-utc')).toHaveLength(1);
    expect(document.querySelector('.c-utc')?.textContent).toBe('Times in UTC');
    expect(refused.querySelector('.c-time')?.textContent).toBe('Nov 20, 14:03');
    expect(refused.querySelector('.c-meta')?.lastElementChild?.textContent).toBe('Nov 20, 14:03');
    expect(sensitive.querySelector('.c-time')?.textContent).toBe('11:40:00'); // today, so the time of day
    expect(sensitive.querySelector('.c-meta')?.lastElementChild?.textContent).toBe('11:40:00');
  });

  it('shows all calls again on All, keeping the other filters', async () => {
    const failed: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [A2, A1, B1, F2, F1], next_cursor: '' } }) };
    const { user, calls } = renderWithApp({ routes: [failed], hash: '#/calls?outcome=failed&model=large-1' });
    await screen.findAllByRole('link', { name: /support\.failed/ });
    expect(screen.getByRole('button', { name: 'Failed' }).getAttribute('aria-pressed')).toBe('true');

    await user.click(screen.getByRole('button', { name: 'All' }));
    expect(window.location.hash).toBe('#/calls?q=model%3Alarge-1');
    expect(await screen.findByRole('link', { name: /support\.reply/ })).toBeTruthy();
    expect(lastList(calls).query.get('q')).toBe('model:large-1');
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
    expect(lastList(calls).query.get('q')).toBe('status:error');
    expect(lastList(calls).query.get('status')).toBeNull();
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
    expect(rows[0].textContent).toContain('$0.01');

    expect(screen.queryByRole('button', { name: 'Show attempts' })).toBeNull(); // call A has one row loaded

    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(screen.getAllByRole('link', { name })).toHaveLength(4)); // A1 joins call A, D is new
    expect(screen.getAllByRole('link', { name })[0].textContent).toContain('$0.02');
    // The older attempt gives call A its chevron, with both attempts under it in attempt order.
    expect(screen.getAllByRole('button', { name: 'Show attempts' })).toHaveLength(1);
    await user.click(screen.getByRole('button', { name: 'Show attempts' }));
    expect([...document.querySelectorAll('.ctr.sub .c-op')].map((e) => e.textContent)).toEqual(['Attempt 1', 'Attempt 2']);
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
    // With no call loaded, the example names no vendor.
    expect((screen.getByLabelText('Filter or call id') as HTMLInputElement).placeholder).toBe('Filter, e.g. -status:ok tier:1 cost:>0.01');

    await user.click(screen.getByRole('button', { name: 'Failed' }));
    expect(await screen.findByText('No failed calls.')).toBeTruthy();

    const filter = screen.getByLabelText('Filter or call id');
    await user.clear(filter);
    await user.type(filter, 'op:support.reply{Enter}');
    expect(await screen.findByText('No calls match these filters.')).toBeTruthy();
    expect(window.location.hash).toBe('#/calls?q=op%3Asupport.reply');

    // A filter that matches nothing offers to clear it, Show included.
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(await screen.findByText('No calls yet.')).toBeTruthy();
    expect(window.location.hash).toBe('#/calls');
    expect((filter as HTMLInputElement).value).toBe('');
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

describe('calls: the filter grammar', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-23T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  const field = () => screen.getByLabelText('Filter or call id') as HTMLInputElement;

  it('sends the filter text as q', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls' });
    await screen.findAllByRole('link', { name: /support\.reply/ });
    // The example names a vendor of the calls loaded, the newest row's.
    expect(field().placeholder).toBe('Filter, e.g. vendor:fake-b -status:ok tier:1 cost:>0.01');

    await user.type(field(), 'vendor:fake-a -status:ok{Enter}');
    await waitFor(() => expect(lastList(calls).query.get('q')).toBe('vendor:fake-a -status:ok'));
    expect(lastList(calls).query.has('vendor')).toBe(false);
    expect(lastList(calls).query.has('status')).toBe(false);
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a%20-status%3Aok');

    // The text stays as typed: a key twice, in its order, with the window first.
    await user.clear(field());
    await user.type(field(), 'since:2026-11-20 cost:>0.01 cost:<1{Enter}');
    await waitFor(() => expect(lastList(calls).query.get('q')).toBe('cost:>0.01 cost:<1'));
    expect(lastList(calls).query.get('since')).toBe('2026-11-20T00:00:00Z');
    expect(window.location.hash).toBe('#/calls?q=cost%3A%3E0.01%20cost%3A%3C1&since=2026-11-20');
    expect(field().value).toBe('since:2026-11-20 cost:>0.01 cost:<1');
  });

  it('reads the drill-through link', async () => {
    const { calls } = renderWithApp({
      routes,
      hash: '#/calls?q=vendor%3Afake-a%20-status%3Aok&since=2026-11-24T10%3A00%3A00Z&until=2026-11-24T11%3A00%3A00Z',
    });
    await screen.findAllByRole('link', { name: /support\.reply/ });
    const first = calls.find((c) => c.path === '/admin/v1/calls')!;
    expect(first.query.get('q')).toBe('vendor:fake-a -status:ok');
    expect(first.query.get('since')).toBe('2026-11-24T10:00:00Z');
    expect(first.query.get('until')).toBe('2026-11-24T11:00:00Z');
    expect(field().value).toBe('vendor:fake-a -status:ok since:2026-11-24T10:00:00Z until:2026-11-24T11:00:00Z');
  });

  it('old facet links still work', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls?operation=support.reply&tier=2&since=2026-11-20' });
    await screen.findAllByRole('link', { name: /support\.reply/ });
    const first = calls.find((c) => c.path === '/admin/v1/calls')!;
    expect(first.query.get('q')).toBe('operation:support.reply tier:1'); // the link's tier counts from 1, the grammar's from 0
    expect(first.query.get('since')).toBe('2026-11-20T00:00:00Z');
    expect(first.query.has('operation')).toBe(false);
    expect(first.query.has('tier')).toBe(false);
    expect(field().value).toBe('operation:support.reply tier:1 since:2026-11-20');

    await user.type(field(), '{Enter}');
    expect(window.location.hash).toBe('#/calls?q=operation%3Asupport.reply%20tier%3A1&since=2026-11-20');
  });

  it("a 400 shows the server's message and keeps the rows", async () => {
    const message = 'unknown key colour; the keys are attempt, cache, caller';
    const strict: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/calls',
      reply: (req) => (req.query.get('q')
        ? { status: 400, body: { error: { code: 'invalid', message: req.query.get('q') === 'support.reply' ? 'support.reply is not key:value' : message } } }
        : { body: { calls: [A2, A1, B1], next_cursor: '' } }),
    };
    const { user } = renderWithApp({ routes: [strict], hash: '#/calls' });
    await screen.findAllByRole('link', { name: /support\.reply/ });

    await user.type(field(), 'colour:red{Enter}');
    expect((await screen.findByRole('alert')).textContent).toBe(message);
    expect(screen.getByRole('link', { name: /support\.reply/ })).toBeTruthy();
    expect(screen.getByRole('link', { name: /support\.classify/ })).toBeTruthy();
    expect(field().value).toBe('colour:red');
    expect(field().getAttribute('aria-invalid')).toBe('true');

    // A bare word is no longer an operation's name: it goes in q, and the server says why not.
    await user.clear(field());
    await user.type(field(), 'support.reply{Enter}');
    await waitFor(() => expect(screen.getByRole('alert').textContent).toBe('support.reply is not key:value'));
    expect(screen.getByRole('link', { name: /support\.classify/ })).toBeTruthy();

    await user.clear(field());
    await user.type(field(), '{Enter}');
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
  });

  it('checks since and until before sending', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls' });
    await screen.findAllByRole('link', { name: /support\.reply/ });
    const before = calls.length;
    await user.type(field(), 'vendor:fake-a since:yesterday{Enter}');
    expect((await screen.findByRole('alert')).textContent).toBe('since takes a date (2026-11-20) or a time.');
    expect(window.location.hash).toBe('#/calls');
    expect(calls.slice(before).some((c) => c.path === '/admin/v1/calls')).toBe(false);
  });

  it('an error under the field goes when the filter changes from outside', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls' });
    await screen.findAllByRole('link', { name: /support\.reply/ });
    await user.type(field(), 'since:yesterday{Enter}');
    expect((await screen.findByRole('alert')).textContent).toBe('since takes a date (2026-11-20) or a time.');
    expect(field().getAttribute('aria-invalid')).toBe('true');

    await user.click(screen.getByRole('button', { name: 'Failed' }));
    expect(window.location.hash).toBe('#/calls?outcome=failed');
    await waitFor(() => expect(field().value).toBe('outcome:failed'));
    expect(screen.queryByRole('alert')).toBeNull();
    expect(field().getAttribute('aria-invalid')).toBeNull();
  });

  it('shows tier, attempt, cache and TTFT', async () => {
    const B2 = row({ id: B, call_id: B, operation: 'support.classify', model: 'small-1', vendor: 'fake-b', started_at: '2026-11-23T11:50:00Z', cache_status: 'hit', stream: true, ttft_ms: 420 });
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [A2, A1, B2], next_cursor: '' } }) };
    renderWithApp({ routes: [list], hash: '#/calls' });
    const [a, b] = await screen.findAllByRole('link', { name: /support\.(reply|classify)/ });

    const head = document.querySelector('.ctr.th')!;
    expect([...head.children].map((c) => c.textContent)).toEqual(
      ['Time (UTC)', 'Operation', 'Model', 'Vendor', 'Tier', 'Attempt', 'Cache', 'TTFT', 'Cost', 'Latency', 'Status'],
    );
    expect(within(head as HTMLElement).getByText('Tier').getAttribute('title')).toMatch(/^The route tier that answered: 0 is the first choice/);

    const cell = (r: HTMLElement, c: string) => r.querySelector(`.${c}`)?.textContent;
    expect(cell(a, 'c-tier')).toBe('1'); // ledger tier 1, as a filter says it: tier:1
    expect(cell(a, 'c-att')).toBe('2');
    expect(within(a.querySelector<HTMLElement>('.c-att')!).getByTitle('Fell back after 2 attempts')).toBeTruthy();
    expect(cell(a, 'c-cache')).toBe('-');  // off
    expect(cell(a, 'c-ttft')).toBe('-');   // not streamed
    expect(cell(b, 'c-tier')).toBe('0');
    expect(cell(b, 'c-att')).toBe('1');
    expect(b.querySelector('.c-att .fbk')).toBeNull();
    expect(cell(b, 'c-cache')).toBe('hit');
    expect(cell(b, 'c-ttft')).toBe('420 ms');
  });

  it('glosses the Tier, Attempt and TTFT heads on hover', async () => {
    renderWithApp({ routes: [{ method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [B1], next_cursor: '' } }) }], hash: '#/calls' });
    await screen.findByRole('link', { name: /support\.classify/ });
    expect(screen.getByText('TTFT').getAttribute('title')).toBe(
      'Time to first token: how long until the first part of the answer arrived. Only a streamed call has one.');
    expect(screen.getByText('Attempt').getAttribute('title')).toBe(
      'How many tries the call took. More than 1 means a try failed and bobr tried again or moved on to the next vendor.');
    expect(screen.getByText('Tier').getAttribute('title')).toBe(
      'The route tier that answered: 0 is the first choice, 1 the first fallback. Filters, the CLI and the API count it the same way.');
  });

  it('a TTFT of 0 shows as none', async () => {
    const B0 = row({ id: B, call_id: B, operation: 'support.classify', stream: true, ttft_ms: 0 });
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [B0], next_cursor: '' } }) };
    renderWithApp({ routes: [list], hash: '#/calls' });
    const b = await screen.findByRole('link', { name: /support\.classify/ });
    expect(b.querySelector('.c-ttft')?.textContent).toBe('-');
  });

  it('attempts open under the chevron', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls' });
    await screen.findAllByRole('link', { name: /support\.reply/ });

    expect(screen.getAllByRole('button', { name: 'Show attempts' })).toHaveLength(1); // only call A has two rows
    const chevron = screen.getByRole('button', { name: 'Show attempts' });
    expect(chevron.getAttribute('aria-expanded')).toBe('false');
    expect(document.querySelectorAll('.ctr.sub')).toHaveLength(0);

    await user.click(chevron);
    expect(window.location.hash).toBe('#/calls'); // the chevron opens the attempts, not the call
    expect(chevron.getAttribute('aria-expanded')).toBe('true');
    expect(chevron.getAttribute('aria-label')).toBe('Hide attempts');
    const subs = [...document.querySelectorAll<HTMLElement>('.ctr.sub')];
    expect(subs.map((r) => [r.querySelector('.c-att')?.textContent, r.querySelector('.c-tier')?.textContent, r.querySelector('.c-vendor')?.textContent]))
      .toEqual([['1', '0', 'fake-a'], ['2', '1', 'fake-b']]);
    expect(subs[0].querySelector('.c-st')?.textContent).toBe('Empty answer');
    expect(subs[1].querySelector('.c-meta')?.textContent).toContain('Tier 1');
    expect(subs[0].querySelector('.c-cost')?.textContent).toBe('$0.0040');
    expect(subs[0].querySelector('.c-lat')?.textContent).toBe('180 ms');
    expect(subs[1].querySelector('.c-st')?.textContent).toBe('Success');

    await user.click(subs[0]);
    expect(window.location.hash).toBe(`#/calls/${A}`);

    await user.click(screen.getByRole('button', { name: 'Hide attempts' }));
    expect(document.querySelectorAll('.ctr.sub')).toHaveLength(0);
  });

  it('a typed call id opens the call', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls?q=vendor%3Afake-a' });
    await screen.findAllByRole('link', { name: /support\.reply/ });
    await user.clear(field());
    await user.type(field(), `${C.toUpperCase()}{Enter}`);
    expect(window.location.hash).toBe(`#/calls/${C}?q=vendor%3Afake-a`);
    expect(await screen.findByText('Not stored')).toBeTruthy();
    expect(calls.some((c) => c.path === '/admin/v1/calls' && (c.query.get('q') ?? '').toLowerCase().includes(C))).toBe(false);
    expect(lastList(calls).query.get('q')).toBe('vendor:fake-a');
  });
});

describe('call panel: trace', () => {
  const TRACE = '4bf92f3577b34da6a3ce929d0e0e4736';
  const traced = [A1, A2].map((r) => ({ ...r, trace_id: TRACE }));
  const C2 = { ...C1, trace_id: '00f067aa0ba902b700f067aa0ba902b7' };
  const settings = (status: number, spec: unknown, version = 3): FixtureRoute => ({
    method: 'GET',
    path: '/admin/v1/objects/settings/project',
    reply: () => (status === 200
      ? { body: { kind: 'settings', name: 'project', version, spec } }
      : { status, body: { error: { code: 'internal', message: 'The settings store is not reachable.' } } }),
  });
  const traceRoutes = (s: FixtureRoute): FixtureRoute[] => [
    s,
    { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [traced[1], traced[0], C2], next_cursor: '' } }) },
    { method: 'GET', path: `/admin/v1/calls/${A}`, reply: () => ({ body: { call_id: A, attempts: traced } }) },
    { method: 'GET', path: `/admin/v1/calls/${A}/capture`, reply: () => ({ body: CAPTURE }) },
    { method: 'GET', path: `/admin/v1/calls/${C}`, reply: () => ({ body: { call_id: C, attempts: [C2] } }) },
  ];
  const line = () => document.querySelector('.ptrace') as HTMLElement;

  it('shows the trace id and Open trace', async () => {
    const { calls } = renderWithApp({
      routes: traceRoutes(settings(200, { observability: { trace_url: 'http://localhost:16686/trace/{trace_id}' } })),
      hash: `#/calls/${A}`,
    });
    const link = await screen.findByRole('link', { name: 'Open trace' });
    expect(link.getAttribute('href')).toBe(`http://localhost:16686/trace/${TRACE}`);
    expect(link.getAttribute('target')).toBe('_blank');
    expect(link.getAttribute('rel')).toBe('noopener noreferrer');
    expect(within(line()).getByText(TRACE).classList.contains('mono')).toBe(true);
    expect(within(line()).getByText('Trace')).toBeTruthy();

    // The screen reads the settings once, not once per call.
    window.location.hash = `#/calls/${C}`;
    await screen.findByText('Not stored'); // call C's panel
    expect(within(line()).getByText(C2.trace_id)).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open trace' }).getAttribute('href')).toBe(`http://localhost:16686/trace/${C2.trace_id}`);
    expect(calls.filter((c) => c.path === '/admin/v1/objects/settings/project')).toHaveLength(1);
  });

  it("Open trace opens bobr's view without a template", async () => {
    renderWithApp({ routes: traceRoutes(settings(200, {}, 0)), hash: `#/calls/${A}` });
    expect(await screen.findByText(TRACE)).toBeTruthy();
    expect(within(line()).getByRole('button', { name: 'Copy trace id' })).toBeTruthy();
    const link = within(line()).getByRole('link', { name: 'Open trace' });
    expect(link.getAttribute('href')).toBe(`#/traces/t/${TRACE}`);
    expect(link.hasAttribute('target')).toBe(false);
    expect(line().textContent).toBe(`Trace${TRACE}CopyOpen trace`);
  });

  it.each([['not-a-trace-id'], ['4BF92F3577B34DA6A3CE929D0E0E4736']])('only a trace id of 32 lowercase hex opens bobr\'s view: %s', async (odd) => {
    renderWithApp({
      routes: [{ method: 'GET', path: `/admin/v1/calls/${A}`, reply: () => ({ body: { call_id: A, attempts: [A1, A2].map((r) => ({ ...r, trace_id: odd })) } }) },
        ...traceRoutes(settings(200, {}, 0))],
      hash: `#/calls/${A}`,
    });
    expect(await screen.findByText(odd)).toBeTruthy();
    expect(line().querySelector('a')).toBeNull();
  });

  it('copies the trace id', async () => {
    const { user } = renderWithApp({ routes: traceRoutes(settings(200, {}, 0)), hash: `#/calls/${A}` });
    await user.click(await screen.findByRole('button', { name: 'Copy trace id' }));
    expect(await navigator.clipboard.readText()).toBe(TRACE);
    expect(within(line()).getByText('Copied')).toBeTruthy();
  });

  it("a template that is not http or https opens bobr's view", async () => {
    renderWithApp({ routes: traceRoutes(settings(200, { observability: { trace_url: 'javascript:alert(1)/{trace_id}' } })), hash: `#/calls/${A}` });
    expect(await screen.findByText(TRACE)).toBeTruthy();
    await screen.findByText('Where is my order 1042?');
    expect(line().querySelectorAll('a')).toHaveLength(1);
    const link = screen.getByRole('link', { name: 'Open trace' });
    expect(link.getAttribute('href')).toBe(`#/traces/t/${TRACE}`);
    expect(link.hasAttribute('target')).toBe(false);
  });

  it('a failed settings read still shows the panel', async () => {
    const { calls } = renderWithApp({ routes: traceRoutes(settings(500, {})), hash: `#/calls/${A}` });
    expect(await screen.findByText('Where is my order 1042?')).toBeTruthy();
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/objects/settings/project')).toBe(true));
    expect(within(line()).getByText(TRACE)).toBeTruthy();
    expect(within(line()).getByRole('link', { name: 'Open trace' }).getAttribute('href')).toBe(`#/traces/t/${TRACE}`);
    expect(screen.queryByText('The settings store is not reachable.')).toBeNull();
    expect(screen.getAllByRole('link', { name: /support\.reply|agents\.plan/ })).toHaveLength(2); // the list still works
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
    expect(screen.getByText('Tier 1, fallback')).toBeTruthy(); // the second attempt's tier, counted from 0 as the list counts it
    expect(screen.getByText('Nov 23, 11:58:00 UTC')).toBeTruthy(); // the call's start
    expect(screen.getByText('Cut off at the token limit.')).toBeTruthy();
    expect(screen.getByText('800')).toBeTruthy();                    // cached tokens of the final attempt
    expect(screen.getByText('Cut to the capture size limit: the start was kept.')).toBeTruthy();
    expect(calls.some((c) => c.path === `/admin/v1/calls/${A}/capture`)).toBe(true);
  });

  it('parses the captured text once, not again each time the list behind the panel draws', async () => {
    const { user } = renderWithApp({ routes, hash: `#/calls/${A}` });
    expect(await screen.findByText('Where is my order 1042?')).toBeTruthy();
    vi.mocked(parseRequest).mockClear();
    vi.mocked(parseResponse).mockClear();

    await user.click(screen.getByRole('button', { name: 'Failed' })); // the list loads again under the open panel
    expect(await screen.findByText('No failed calls.')).toBeTruthy();
    expect(screen.getByText('Where is my order 1042?')).toBeTruthy();
    expect(parseRequest).not.toHaveBeenCalled();
    expect(parseResponse).not.toHaveBeenCalled();
  });

  it('never asks for the text of a sensitive call', async () => {
    const { calls } = renderWithApp({ routes, hash: `#/calls/${C}` });
    expect(await screen.findByText('Not stored')).toBeTruthy();
    expect(calls.some((c) => c.path.endsWith('/capture'))).toBe(false);
  });

  it('shows the thinking level each attempt asked and what its vendor was sent', async () => {
    const T = '0193a1b2-0000-7000-8000-0000000000d1';
    const T1 = row({ id: T, call_id: T, operation: 'agents.plan', thinking_asked: 'max', thinking_sent: 'high', started_at: '2026-11-23T11:20:00Z' });
    const levels = { models: [{ name: 'large-1', model: 'large-1', levels: ['low', 'medium', 'high'], vendors: [
      { vendor: 'fake-a', vendor_model: 'a-large', tier: 0, lane: 'sync', sends: [{ level: 'max', sent: 'high', word: 'High', wire: 'reasoning_effort: high' }] },
    ] }] };
    renderWithApp({
      routes: [
        { method: 'GET', path: `/admin/v1/calls/${T}`, reply: () => ({ body: { call_id: T, attempts: [T1] } }) },
        { method: 'GET', path: '/admin/v1/thinking/levels', reply: () => ({ body: levels }) },
        ...routes,
      ],
      hash: `#/calls/${T}`,
    });
    // The wire comes with the levels, which can answer after the call: wait for it, then read the line.
    expect(await screen.findByText('reasoning_effort: high')).toBeTruthy();
    expect(screen.getByText('Thinking: asked Max, sent High')).toBeTruthy();
  });

  it("words the thinking level in bobr's words when the levels cannot be read", async () => {
    const T = '0193a1b2-0000-7000-8000-0000000000d2';
    const T1 = row({ id: T, call_id: T, operation: 'agents.plan', thinking_asked: 'max', thinking_sent: 'high', started_at: '2026-11-23T11:20:00Z' });
    // The levels answer only when the test says, so the line is read after the failed read, not before it.
    let answer!: () => void;
    const held = new Promise<void>((resolve) => { answer = resolve; });
    renderWithApp({
      routes: [
        { method: 'GET', path: `/admin/v1/calls/${T}`, reply: () => ({ body: { call_id: T, attempts: [T1] } }) },
        {
          method: 'GET', path: '/admin/v1/thinking/levels',
          reply: async () => {
            await held;
            return { status: 500, body: { error: { code: 'internal', message: 'The store is not reachable.' } } };
          },
        },
        ...routes,
      ],
      hash: `#/calls/${T}`,
    });
    expect(await screen.findByText('Thinking: asked Max, sent High')).toBeTruthy();
    await act(async () => {
      answer();
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    const line = screen.getByText('Thinking: asked Max, sent High');
    expect(line.querySelector('.mono')).toBeNull();                 // no request fields without the levels
    expect(screen.queryByText('The store is not reachable.')).toBeNull(); // the failed read is not shown
  });

  it("words each attempt from its own model's entry for its own vendor", async () => {
    const T = '0193a1b2-0000-7000-8000-0000000000d3';
    const T1 = row({
      id: T, call_id: T, status: 'error', error_kind: 'rate_limit', http_status: 429, finish_reason: '', latency_ms: 180,
      thinking_asked: 'max', thinking_sent: 'max',
    });
    const T2 = row({
      id: '0193a1b2-0000-7000-8000-0000000000d4', call_id: T, attempt: 2, fell_back: true, tier: 1, vendor: 'fake-b',
      vendor_model: 'b-large', started_at: '2026-11-23T11:58:00.200Z', thinking_asked: 'max', thinking_sent: 'high',
    });
    const entry = (vendor: string, vendorModel: string, sent: string, word: string, wire: string) => (
      { vendor, vendor_model: vendorModel, tier: 0, lane: 'sync', sends: [{ level: 'max', sent, word, wire }] }
    );
    // Another model listed first, with the same vendor and vendor model: its words must not be read.
    const levels = { models: [
      { name: 'large-0', model: 'large-0', levels: ['max'], vendors: [entry('fake-a', 'a-large', 'max', 'Other', 'other: max')] },
      { name: 'large-1', model: 'large-1', levels: ['low', 'medium', 'high', 'max'], vendors: [
        entry('fake-b', 'b-large', 'high', 'High', 'output_config.effort: high'),
        entry('fake-a', 'a-large', 'max', 'Xhigh', 'reasoning_effort: xhigh'),
      ] },
    ] };
    renderWithApp({
      routes: [
        { method: 'GET', path: `/admin/v1/calls/${T}`, reply: () => ({ body: { call_id: T, attempts: [T1, T2] } }) },
        { method: 'GET', path: '/admin/v1/thinking/levels', reply: () => ({ body: levels }) },
        ...routes,
      ],
      hash: `#/calls/${T}`,
    });
    expect(await screen.findByText('reasoning_effort: xhigh')).toBeTruthy();
    expect(screen.getByText('Thinking: Max, sent as Xhigh')).toBeTruthy();
    expect(screen.getByText('Thinking: asked Max, sent High')).toBeTruthy();
    expect(screen.getByText('output_config.effort: high')).toBeTruthy();
    expect(screen.queryByText('other: max')).toBeNull();
  });

  it('draws no thinking line for an attempt that asked no level', async () => {
    const { calls } = renderWithApp({ routes, hash: `#/calls/${C}` });
    expect(await screen.findByText('Answered in 1.5 s')).toBeTruthy();
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/thinking/levels')).toBe(true));
    expect(screen.queryByText(/^Thinking:/)).toBeNull();
    expect(document.querySelector('.cpanel .th')).toBeNull();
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
  const R1 = row({
    id: '0193a1b2-0000-7000-8000-0000000000e1', call_id: '0193a1b2-0000-7000-8000-0000000000e1', status: 'refused', error_kind: 'limited', cost_usd: 0, latency_ms: 0,
    left_out: 'left out for an input of about 500 tokens: fake-a small-1 (max_input_tokens 300)',
  });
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
    expect(screen.getByText('$0.02', { selector: '.pstats b' })).toBeTruthy();
    expect(screen.getByText('1.5 s', { selector: '.pstats b' })).toBeTruthy();  // 400 ms to the second attempt, then 1.1 s
    expect(screen.getByText('prompt reply v8')).toBeTruthy();
    expect(screen.getByText('tenant-a')).toBeTruthy();
    expect(screen.getByText('Cache writes')).toBeTruthy();
    expect(screen.getByText('1.5k')).toBeTruthy();
    const usage = screen.getByText("Vendor's usage").closest('details')!;
    expect(usage.open).toBe(false);
    // The vendor's usage reads as rows of its keys and values, never as JSON.
    expect(within(usage).getByText('prompt_tokens', { selector: 'dt' }).nextElementSibling!.textContent).toBe('2,400');
    expect(usage.textContent).not.toMatch(/[{}]|":/);
    // A tool call's arguments and a tool result read as rows of their keys and values, each in its card;
    // the JSON as it was sent is one press away.
    const call = screen.getByText('lookup_order').closest('article')!;
    expect(within(call).getByText('id', { selector: 'dt' }).nextElementSibling!.textContent).toBe('7');
    expect(call.querySelector('pre')).toBeNull();
    const result = screen.getByText('Tool result').closest('article')!;
    expect(within(result).getByText('status', { selector: 'dt' }).nextElementSibling!.textContent).toBe('lost');
    expect(result.querySelector('pre')).toBeNull();
    // The step's tabs and its four sections, all open in the call panel.
    const panel = document.querySelector<HTMLElement>('.cpanel')!;
    expect(within(within(panel).getByRole('tablist', { name: 'Step' })).getAllByRole('tab').map((t) => t.textContent)).toEqual(['Input 3', 'Output', 'Attributes', 'Feedback']);
    for (const name of ['Input', 'Output', 'Attributes', 'Feedback']) {
      expect(within(panel).getByRole('button', { name }).getAttribute('aria-expanded')).toBe('true');
    }
    expect(screen.getByText('Cut at 20,000 characters.')).toBeTruthy();
    expect(screen.queryByText('Cut to the capture size limit: the start was kept.')).toBeNull();
    expect(screen.queryByText('Left out')).toBeNull();
  });

  // withCapture is the detail routes with another capture of call D.
  const withCapture = (c: typeof capture): FixtureRoute[] =>
    detail.map((r) => (r.path === `/admin/v1/calls/${D}/capture` ? { ...r, reply: () => ({ body: c }) } : r));

  it("keeps a tool call's arguments as sent when they are not a JSON object or list", async () => {
    const request = JSON.stringify({
      messages: [{ role: 'assistant', tool_calls: [
        { id: 't1', name: 'lookup_order', arguments: 'order 7, please' },
        { id: 't2', name: 'count_orders', arguments: '42' },
      ] }],
    });
    renderWithApp({ routes: withCapture({ ...capture, request }), hash: `#/calls/${D}` });
    const text = (await screen.findByText('lookup_order')).closest('article')!;
    expect(text.querySelector('.msg-b')!.textContent).toBe('order 7, please');
    expect(text.querySelector('.vrows')).toBeNull();
    const scalar = screen.getByText('count_orders').closest('article')!;
    expect(scalar.querySelector('.msg-b')!.textContent).toBe('42');
    expect(scalar.querySelector('.vrows')).toBeNull();
  });

  it('shows a captured request it cannot read as messages exactly as it was sent, not as rows', async () => {
    const request = '{"input":["a","b"],"dimensions":256}';
    renderWithApp({ routes: withCapture({ ...capture, request }), hash: `#/calls/${D}` });
    const raw = await waitFor(() => {
      const pre = [...document.querySelectorAll('.panel pre.msg-code')].find((p) => p.textContent === request);
      expect(pre).toBeTruthy();
      return pre!;
    });
    expect(raw.closest('article')!.querySelector('.vrows')).toBeNull();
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
    expect(screen.getByText('left out for an input of about 500 tokens: fake-a small-1 (max_input_tokens 300)')).toBeTruthy();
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

  // On a phone the panel fills the screen and More stays on the bar under it: Escape closes only the sheet.
  it('Escape over an open call closes the More sheet, not the call', async () => {
    const { user } = renderWithApp({ routes: detail, hash: `#/calls/${D}` });
    await screen.findByText('lookup_order');
    const more = within(screen.getByRole('navigation', { name: 'Sections on phone' })).getByRole('button', { name: 'More' });
    await user.click(more);
    within(screen.getByRole('dialog', { name: 'More' })).getByRole('link', { name: 'Settings' }).focus();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'More' })).toBeNull();
    expect(document.activeElement).toBe(more);
    expect(screen.getByText('lookup_order')).toBeTruthy();
    expect(window.location.hash).toBe(`#/calls/${D}`);
    // With the sheet gone, the next Escape closes the call as before.
    await user.keyboard('{Escape}');
    expect(window.location.hash).toBe('#/calls');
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
