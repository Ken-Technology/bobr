// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { utcTime } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { SavedView } from '../analytics/analytics';
import { matcher, summary } from './fixtures_list';
import type { TraceSummary } from './list';

const NOW = new Date('2026-11-24T10:20:00Z');
const HOUR = 3_600_000;
const ME = 'ana@example.com';

const T1 = summary(1, {
  name: 'invoke_agent support-bot', started_at: '2026-11-24T09:40:00Z', duration_ms: 2400, spans: 6, calls: 3, cost_usd: 0.0123,
  input_tokens: 1000, cache_read_tokens: 200, cache_write_tokens: 0, reasoning_tokens: 0, output_tokens: 300, status: 'error', errors: 2,
  tags: ['beta', 'refunds'], environment: '',
});
const T2 = summary(2, {
  name: 'invoke_agent shop-search', started_at: '2026-11-24T09:10:00Z', duration_ms: 640, spans: 3, calls: 1, cost_usd: 0.5,
  user_id: 'user-8', session_id: 'sess-50', errors: 0, environment: 'staging',
});
const T3 = summary(3, { name: 'invoke_agent older-run', started_at: '2026-11-24T08:00:00Z' });

// traces answers GET /admin/v1/traces from rows, filtered by q with the fixture's parser (a 400 for a key
// it does not read), one page of two and the rest after cursor "2".
function traces(rows: TraceSummary[] = [T1, T2]): FixtureRoute {
  return {
    method: 'GET',
    path: '/admin/v1/traces',
    reply: (req) => {
      const match = matcher(req.query.get('q') ?? '');
      if (typeof match === 'string') return { status: 400, body: { error: { code: 'invalid', message: match } } };
      const kept = rows.filter(match);
      return req.query.get('cursor') === '2' ? { body: { traces: kept.slice(2) } }
        : { body: { traces: kept.slice(0, 2), ...(kept.length > 2 ? { next_cursor: '2' } : {}) } };
    },
  };
}

function sv(name: string, owner: string, page: SavedView['page'], query: SavedView['query']): SavedView {
  return { project: 'demo', name, owner, page, query, updated_at: '2026-11-20T09:00:00Z', updated_by: owner || 'bobr' };
}
const VIEWS: SavedView[] = [
  sv('cost-by-operation', '', 'analytics', { measures: ['cost_usd'], by: ['operation'] }),
  sv('slow-runs', '', 'traces', { measures: ['traces'], where: 'env:staging', order: '-duration_ms' }),
  sv('my-errors', ME, 'traces', { measures: ['traces'], where: 'status:error', order: '-errors' }),
];
function viewsRoute(views: SavedView[] = VIEWS): FixtureRoute {
  return { method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views } }) };
}

// asked is every trace list request's query.
function asked(calls: ApiRequest[]): URLSearchParams[] {
  return calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/traces').map((c) => c.query);
}
const hashQuery = () => new URLSearchParams(location.hash.split('?')[1] ?? '');
const table = () => screen.getByRole('table', { name: 'Traces' });
const names = () => within(table()).getAllByRole('row').slice(1).map((r) => r.querySelectorAll('td')[1].textContent);

describe('trace list', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  it('lists traces with their columns', async () => {
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    expect(screen.getByRole('heading', { name: 'Traces' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Sessions' }).getAttribute('href')).toBe('#/traces/sessions');
    expect(screen.getByRole('link', { name: 'Users' }).getAttribute('href')).toBe('#/traces/users');
    expect(within(table()).getAllByRole('columnheader').map((th) => th.textContent)).toEqual(
      ['Time (UTC)', 'Name', 'User', 'Session', 'Duration', 'Steps', 'Calls', 'Cost', 'Tokens', 'Errors', 'Tags', 'Environment']);
    const rows = within(table()).getAllByRole('row').slice(1);
    expect(rows.map((r) => [...r.querySelectorAll('td')].map((td) => td.textContent))).toEqual([
      [utcTime(T1.started_at), 'invoke_agent support-bot', 'user-7', 'sess-42', '2.4 s', '6', '3', '$0.0123', '1.5k', '2', 'betarefunds', 'default'],
      [utcTime(T2.started_at), 'invoke_agent shop-search', 'user-8', 'sess-50', '640 ms', '3', '1', '$0.5000', '1.3k', '0', '', 'staging'],
    ]);
    expect(within(rows[0]).getByText('2').className).toContain('fail');
    expect(within(rows[1]).getByText('0').className).not.toContain('fail');
    expect(within(rows[0]).getByRole('link', { name: 'invoke_agent support-bot' }).getAttribute('href')).toBe(`#/traces/t/${T1.trace_id}`);
    expect(within(rows[0]).getByRole('link', { name: 'user-7' }).getAttribute('href')).toBe('#/traces/users/user-7');
    expect(within(rows[0]).getByRole('link', { name: 'sess-42' }).getAttribute('href')).toBe('#/traces/sessions/sess-42');
    expect(within(rows[0]).getAllByText(/^(beta|refunds)$/).map((p) => p.className)).toEqual(['pill ol', 'pill ol']);

    const cards = within(screen.getByRole('list', { name: 'Trace cards' })).getAllByRole('listitem');
    expect(cards).toHaveLength(2);
    expect(within(cards[1]).getByRole('link', { name: /invoke_agent shop-search/ }).getAttribute('href')).toBe(`#/traces/t/${T2.trace_id}`);
    expect(within(cards[0]).getByText('error').className).toContain('fail');
    expect(within(cards[0]).getByText(`${utcTime(T1.started_at)} UTC`)).toBeTruthy(); // a card has no column head, so its time says UTC
    expect(within(cards[0]).getByRole('link', { name: 'sess-42' }).getAttribute('href')).toBe('#/traces/sessions/sess-42');
  });

  it('a row opens its trace', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    await user.click(within(table()).getByText('640 ms'));
    expect(location.hash).toBe(`#/traces/t/${T2.trace_id}`);
  });

  it('sends the filter as q and keeps it in the URL', async () => {
    const { calls, user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    const field = screen.getByRole('textbox', { name: 'Filter' });
    expect(field.getAttribute('placeholder')).toBe('Filter, e.g. status:error tool:refund');
    expect(field.getAttribute('title')).toContain('key:value terms that must all match');
    await user.type(field, 'status:error{Enter}');
    await waitFor(() => expect(names()).toEqual(['invoke_agent support-bot']));
    expect(asked(calls).at(-1)!.get('q')).toBe('status:error');
    expect(hashQuery().get('q')).toBe('status:error');
    expect(asked(calls)).toHaveLength(2);
  });

  it('reads the drill-through link', async () => {
    const { calls } = renderWithApp({
      routes: [traces(), viewsRoute()], hash: '#/traces?q=user%3Auser-7&since=2026-11-24T10%3A00%3A00Z&until=2026-11-24T11%3A00%3A00Z',
    });
    await screen.findByRole('table', { name: 'Traces' });
    const first = asked(calls)[0];
    expect([first.get('q'), first.get('since'), first.get('until'), first.get('limit')]).toEqual(
      ['user:user-7', '2026-11-24T10:00:00Z', '2026-11-24T11:00:00Z', '50']);
    expect((screen.getByRole('textbox', { name: 'Filter' }) as HTMLInputElement).value).toBe('user:user-7');
    const range = screen.getByRole('group', { name: 'Time range' });
    expect(within(range).queryByRole('button', { pressed: true })).toBeNull();
    expect(screen.getByText('Nov 24, 10:00 - Nov 24, 11:00 UTC')).toBeTruthy(); // the dates in UTC, as the address has them
  });

  it("a 400 shows the server's message and keeps the rows", async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    const field = screen.getByRole('textbox', { name: 'Filter' }) as HTMLInputElement;
    await user.type(field, 'colour:red{Enter}');
    expect((await screen.findByRole('alert')).textContent).toMatch(/^unknown key "colour": the keys are name, user, session/);
    expect(names()).toEqual(['invoke_agent support-bot', 'invoke_agent shop-search']);
    expect(field.value).toBe('colour:red');
  });

  it('order and range change the request', async () => {
    const { calls, user } = renderWithApp({
      routes: [traces(), viewsRoute()], hash: '#/traces?since=2026-11-24T10%3A00%3A00Z&until=2026-11-24T11%3A00%3A00Z',
    });
    await screen.findByRole('table', { name: 'Traces' });
    await user.click(within(screen.getByRole('group', { name: 'Order' })).getByRole('button', { name: 'Cost' }));
    await waitFor(() => expect(asked(calls).at(-1)!.get('order')).toBe('-cost_usd'));
    expect(hashQuery().get('order')).toBe('-cost_usd');

    await user.click(within(screen.getByRole('group', { name: 'Time range' })).getByRole('button', { name: '7 days' }));
    await waitFor(() => expect(Date.parse(asked(calls).at(-1)!.get('since')!)).toBe(NOW.getTime() - 168 * HOUR));
    expect(asked(calls).at(-1)!.get('until')).toBeNull();
    expect(asked(calls).at(-1)!.get('order')).toBe('-cost_usd');
    expect([hashQuery().get('since'), hashQuery().get('until'), hashQuery().get('range')]).toEqual([null, null, '7d']);

    await user.click(screen.getByRole('button', { name: 'Newest' }));
    await waitFor(() => expect(asked(calls).at(-1)!.get('order')).toBe('-started_at'));
    expect(asked(calls).at(-1)!.get('limit')).toBe('50');
  });

  it('removing the dates goes back to the range', async () => {
    const { calls, user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?since=2026-11-24T10%3A00%3A00Z' });
    await screen.findByRole('table', { name: 'Traces' });
    await user.click(screen.getByRole('button', { name: 'Remove the dates' }));
    await waitFor(() => expect(Date.parse(asked(calls).at(-1)!.get('since')!)).toBe(NOW.getTime() - 24 * HOUR));
    expect(location.hash).toBe('#/traces');
  });

  it('load more pages with the cursor', async () => {
    const { calls, user } = renderWithApp({ routes: [traces([T1, T2, T3]), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    expect(names()).toHaveLength(2);
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(names()).toEqual(['invoke_agent support-bot', 'invoke_agent shop-search', 'invoke_agent older-run']));
    const more = asked(calls).at(-1)!;
    expect([more.get('cursor'), more.get('limit')]).toEqual(['2', '50']);
    expect(asked(calls)[0].get('cursor')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('a trace a later page repeats shows twice, with no key clash', async () => {
    // Summaries change while a person pages, so page 2 can bring a trace page 1 showed.
    const repeat: FixtureRoute = {
      method: 'GET', path: '/admin/v1/traces',
      reply: (req) => ({ body: req.query.get('cursor') ? { traces: [T2, T3] } : { traces: [T1, T2], next_cursor: '2' } }),
    };
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {});
    try {
      const { user } = renderWithApp({ routes: [repeat, viewsRoute()], hash: '#/traces' });
      await screen.findByRole('table', { name: 'Traces' });
      await user.click(screen.getByRole('button', { name: 'Load more' }));
      const all = ['invoke_agent support-bot', 'invoke_agent shop-search', 'invoke_agent shop-search', 'invoke_agent older-run'];
      await waitFor(() => expect(names()).toEqual(all));
      expect(within(screen.getByRole('list', { name: 'Trace cards' })).getAllByRole('listitem')).toHaveLength(4);
      expect(errors.mock.calls.filter((c) => /same key/.test(String(c[0])))).toEqual([]);
    } finally {
      errors.mockRestore();
    }
  });

  it('a refused filter drops the old query\'s Load more', async () => {
    const { calls, user } = renderWithApp({ routes: [traces([T1, T2, T3]), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    expect(screen.getByRole('button', { name: 'Load more' })).toBeTruthy();
    await user.type(screen.getByRole('textbox', { name: 'Filter' }), 'colour:red{Enter}');
    await screen.findByRole('alert');
    expect(names()).toHaveLength(2); // the rows stay
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    expect(asked(calls).some((q) => q.get('cursor'))).toBe(false);
  });

  it('a since or until it cannot read is left out', async () => {
    const { calls } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?since=foo&until=2026-11-24T11%3A00%3A00Z' });
    await screen.findByRole('table', { name: 'Traces' });
    const first = asked(calls)[0];
    expect([first.get('since'), first.get('until')]).toEqual([null, '2026-11-24T11:00:00Z']);
    expect(screen.getByText('Until Nov 24, 11:00 UTC')).toBeTruthy();
    expect(screen.queryByText(/NaN|undefined/)).toBeNull();
    cleanup();

    const none = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?since=foo' });
    await screen.findByRole('table', { name: 'Traces' });
    expect(Date.parse(asked(none.calls)[0].get('since')!)).toBe(NOW.getTime() - 24 * HOUR);
    expect(screen.queryByRole('button', { name: 'Remove the dates' })).toBeNull();
    expect(within(screen.getByRole('group', { name: 'Time range' })).getByRole('button', { pressed: true }).textContent).toBe('24 hours');
  });

  it('says when the range has no traces', async () => {
    renderWithApp({ routes: [traces([]), viewsRoute()], hash: '#/traces' });
    expect(await screen.findByText('No traces in this range')).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Clear filter' })).toBeNull();
  });

  it('says when the filter matches nothing, with a link that clears it and keeps the range', async () => {
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=user%3Anobody&range=7d' });
    expect(await screen.findByText('No traces match this filter.')).toBeTruthy();
    expect(screen.queryByText('No traces in this range')).toBeNull();
    expect(screen.getByRole('link', { name: 'Clear filter' }).getAttribute('href')).toBe('#/traces?range=7d');
  });

  it('saves a traces view and opens it', async () => {
    let views = VIEWS;
    const put: FixtureRoute = {
      method: 'PUT',
      path: /^\/admin\/v1\/views\/([^/?]+)$/,
      reply: (req, m) => {
        const body = JSON.parse(req.body!) as { page: SavedView['page']; query: SavedView['query'] };
        views = [...views, sv(m![1], ME, body.page, body.query)];
        return { body: {} };
      },
    };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views } }) };
    const { calls, user } = renderWithApp({ routes: [traces(), list, put], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    await user.type(screen.getByRole('textbox', { name: 'Filter' }), 'status:error{Enter}');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const form = screen.getByRole('dialog', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'failing-refunds');
    await user.click(within(form).getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
    const sent = calls.filter((c) => c.method === 'PUT');
    expect(sent.map((c) => c.path)).toEqual(['/admin/v1/views/failing-refunds']);
    expect(JSON.parse(sent[0].body!)).toEqual({ page: 'traces', query: { measures: ['traces'], where: 'status:error', order: '-started_at' } });
    await waitFor(() => expect(hashQuery().get('view')).toBe('failing-refunds'));
    expect(hashQuery().get('q')).toBe('status:error');

    await user.click(screen.getByRole('button', { name: 'Failing refunds' }));
    const menu = screen.getByRole('dialog', { name: 'Views' });
    expect(within(menu).getAllByRole('button').filter((b) => !b.getAttribute('aria-label')).map((b) => b.textContent))
      .toEqual(['Slow runs', 'My errors', 'Failing refunds']);
    await user.click(within(menu).getByRole('button', { name: 'Slow runs' }));
    await waitFor(() => expect(hashQuery().get('view')).toBe('slow-runs'));
    expect((screen.getByRole('textbox', { name: 'Filter' }) as HTMLInputElement).value).toBe('env:staging');
    expect(within(screen.getByRole('group', { name: 'Order' })).getByRole('button', { pressed: true }).textContent).toBe('Duration');
    await waitFor(() => expect(asked(calls).at(-1)!.get('order')).toBe('-duration_ms'));
    expect(asked(calls).at(-1)!.get('q')).toBe('env:staging');

    // Any later change drops the view.
    await user.click(screen.getByRole('button', { name: 'Newest' }));
    await waitFor(() => expect(hashQuery().get('view')).toBeNull());
  });

  it('deletes a traces view from the menu, and closes it when it is open', async () => {
    let views = VIEWS;
    const del: FixtureRoute = {
      method: 'DELETE', path: /^\/admin\/v1\/views\/([^/?]+)$/,
      reply: (_req, m) => {
        views = views.filter((v) => v.name !== m![1]);
        return { body: { name: m![1], deleted: true } };
      },
    };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views } }) };
    const { calls, user } = renderWithApp({ routes: [traces(), list, del], hash: '#/traces?q=status%3Aerror&order=-errors&view=my-errors' });
    await screen.findByRole('table', { name: 'Traces' });
    await user.click(screen.getByRole('button', { name: 'My errors' }));
    const menu = screen.getByRole('dialog', { name: 'Views' });
    await user.click(within(menu).getByRole('button', { name: 'Delete my-errors' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(within(menu).queryByRole('button', { name: 'My errors' })).toBeNull());
    expect(calls.filter((c) => c.method === 'DELETE').map((c) => c.path)).toEqual(['/admin/v1/views/my-errors']);
    await waitFor(() => expect(hashQuery().get('view')).toBeNull());
    expect([hashQuery().get('q'), hashQuery().get('order')]).toEqual(['status:error', '-errors']);
  });

  it('a read user cannot save shared', async () => {
    const readUser: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/me',
      reply: () => ({ body: { project: 'demo', name: 'rui@example.com', kind: 'user', role: 'read' } }),
    };
    const { user } = renderWithApp({ routes: [readUser, traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const form = screen.getByRole('dialog', { name: 'Save view' });
    expect(within(form).getByRole('textbox', { name: 'Name' })).toBeTruthy();
    expect(within(form).queryByRole('checkbox', { name: 'Shared' })).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Views' }));
    const menu = screen.getByRole('dialog', { name: 'Views' });
    expect(within(menu).queryByRole('button', { name: 'Delete slow-runs' })).toBeNull();
  });

  // Acceptance step 42's search part: a row with text matches shows one chip per step that opens the trace there.
  it('shows the steps a text term matched as chips that open the trace at that step', async () => {
    const trace = '0af7651916cd43dd8448eb211c80319c';
    const step = (i: number) => ({ span_id: `00f067aa0ba9030${i}`, name: `step ${i}`, side: 'input' as const });
    const hit = summary(4, {
      trace_id: trace, name: 'invoke_agent support-bot',
      matches: [{ span_id: '00f067aa0ba90202', name: 'execute_tool lookup_order', side: 'output' },
        { call_id: '0190a000-0000-7000-8000-0000000000b1', name: 'support.reply', side: 'input' }],
    });
    const many = summary(5, { name: 'invoke_agent loop-bot', matches: [1, 2, 3, 4, 5, 6, 7].map(step) });
    const searched: FixtureRoute = { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [hit, many] } }) };
    renderWithApp({ routes: [searched, viewsRoute()], hash: '#/traces?q=output%3Ashipped' });
    await screen.findByRole('table', { name: 'Traces' });
    const [first, second] = within(table()).getAllByRole('row').slice(1);
    const chip = within(first).getByRole('link', { name: 'open execute_tool lookup_order, output matched' });
    expect(chip.textContent).toBe('execute_tool lookup_order · output');
    expect(chip.getAttribute('href')).toBe(`#/traces/t/${trace}?span=00f067aa0ba90202`);
    expect(within(first).getByRole('link', { name: 'open support.reply, input matched' }).getAttribute('href'))
      .toBe(`#/traces/t/${trace}?span=0190a000-0000-7000-8000-0000000000b1`);
    const chips = within(second).getAllByRole('link', { name: /^open step \d, input matched$/ });
    expect(chips.map((c) => c.textContent)).toEqual(['step 1 · input', 'step 2 · input', 'step 3 · input', 'step 4 · input', 'step 5 · input']);
    expect(within(second).getByText('+2')).toBeTruthy();
  });

  it('a text key while search is off shows the server\'s message under the filter bar', async () => {
    const off = 'full-text search is off for project demo: turn on observability.traces.search_text';
    const refuse: FixtureRoute = {
      method: 'GET', path: '/admin/v1/traces',
      reply: (req) => (req.query.get('q') ? { status: 400, body: { error: { code: 'invalid', message: off } } } : { body: { traces: [T1] } }),
    };
    const { user } = renderWithApp({ routes: [refuse, viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    await user.type(screen.getByRole('textbox', { name: 'Filter' }), 'text:shipped{Enter}');
    expect((await screen.findByRole('alert')).textContent).toBe(off);
  });
});
