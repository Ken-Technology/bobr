// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE, utcTime } from '../../lib/format';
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
const names = () => within(table()).getAllByRole('row').slice(1).map((r) => r.querySelector('a.ent')!.textContent);
const bar = () => screen.getByRole('toolbar', { name: 'Traces' });
// search is the toolbar's search field; what is typed in it applies 300 ms after the last keystroke.
const search = () => screen.getByRole('textbox', { name: 'Search traces' }) as HTMLInputElement;
// cells are a row's values after its name: a cell also holds its column's name, for the phone's card.
const cells = (row: HTMLElement) => within(row).getAllByRole('cell').map((c) => (c.querySelector('.dtbl-v') ?? c).textContent);
// openViews opens the saved views and answers their dialog.
async function openViews(user: UserEvent, name: string | RegExp = 'Views'): Promise<HTMLElement> {
  await user.click(within(bar()).getByRole('button', { name }));
  return screen.findByRole('dialog', { name: 'Saved views' });
}

describe('trace list', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  it('draws the toolbar in its order, and no sub-tabs row', async () => {
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    expect(screen.getByRole('heading', { name: 'Calls' })).toBeTruthy();
    const order = [
      within(bar()).getByRole('button', { name: 'Views' }),
      within(bar()).getByRole('button', { name: 'Time range: Last 24 hours' }),
      within(bar()).getByRole('group', { name: 'Scope' }),
      search(),
      within(bar()).getByRole('button', { name: 'Add filter' }),
      within(bar()).getByRole('button', { name: 'Columns' }),
    ];
    for (let i = 1; i < order.length; i++) {
      expect(order[i - 1].compareDocumentPosition(order[i]) & Node.DOCUMENT_POSITION_FOLLOWING, String(i)).toBeTruthy();
    }
    expect(screen.queryByRole('navigation', { name: 'Traces' })).toBeNull(); // the sub-tabs row is the Sessions and Users pages' only
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Order' })).toBeNull(); // the order is the table's headers
  });

  it('lists traces with a status icon, a plain name and chips', async () => {
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    expect(within(table()).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(
      ['Status', 'Name', 'Started (UTC)', 'Duration', 'Tokens', 'Cost', 'Steps', 'Calls', 'Errors', 'User', 'Session', 'Tags', 'Environment']);
    const [, r1, r2] = within(table()).getAllByRole('row');
    expect(within(r1).getByRole('img', { name: 'Error' }).getAttribute('data-tone')).toBe('fail');
    expect(within(r2).getByRole('img', { name: 'Success' }).getAttribute('data-tone')).toBe('ok');
    // The name is the row's header: a plain link, not in the code font.
    const name = within(within(r1).getByRole('rowheader')).getByRole('link', { name: 'invoke_agent support-bot' });
    expect(name.getAttribute('href')).toBe(`#/traces?peek=${T1.trace_id}`);
    expect(name.classList.contains('ent')).toBe(true);
    expect(name.classList.contains('mono')).toBe(false);
    // Duration, tokens and cost are chips with the text format.ts writes; the counts are plain.
    expect(cells(r1)).toEqual(['', utcTime(T1.started_at), '2.4 s', '1.5k tokens', '$0.01', '6', '3', '2', 'user-7', 'sess-42', 'betarefunds', 'default']);
    expect(cells(r2)).toEqual(['', utcTime(T2.started_at), '640 ms', '1.3k tokens', '$0.50', '3', '1', '0', 'user-8', 'sess-50', NONE, 'staging']);
    for (const text of ['2.4 s', '$0.01', 'beta', 'refunds']) expect(within(r1).getByText(text).classList.contains('chip'), text).toBe(true);
    expect(within(r1).getByText('2.4 s').classList.contains('fail')).toBe(false); // under five seconds
    // Only a trace with errors has its count in red.
    expect(within(r1).getByText('2').className).toBe('chip fail');
    expect(within(r2).getByText('0').className).not.toContain('chip');
    expect(within(r2).getByRole('link', { name: 'user-8' }).getAttribute('href')).toBe('#/traces/users/user-8');
    expect(within(r2).getByRole('link', { name: 'sess-50' }).getAttribute('href')).toBe('#/traces/sessions/sess-50');
    expect(screen.queryByRole('list', { name: 'Trace cards' })).toBeNull(); // the table draws the phone's cards itself
  });

  it('a trace with no name shows its id, a slow one its duration in red, and one with no user a dash', async () => {
    const slow = summary(7, { name: '', duration_ms: 5000, user_id: undefined, session_id: undefined });
    renderWithApp({ routes: [traces([slow]), viewsRoute()], hash: '#/traces' });
    const [, row] = within(await screen.findByRole('table', { name: 'Traces' })).getAllByRole('row');
    expect(within(row).getByRole('link', { name: slow.trace_id }).getAttribute('href')).toBe(`#/traces?peek=${slow.trace_id}`);
    expect(within(row).getByText('5.0 s').className).toBe('chip fail');
    expect(cells(row).slice(8, 10)).toEqual([NONE, NONE]);
  });

  it('a row opens its trace', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    await user.click(within(table()).getByText('640 ms'));
    expect(location.hash).toBe(`#/traces?peek=${T2.trace_id}`);
  });

  it('a search by name is one term of the filter, in the address and in the request', async () => {
    const { user, calls } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?range=7d' });
    await screen.findByText('invoke_agent support-bot');
    // A pause after a word keeps the space typed at its end: the next word is a second word.
    await user.type(search(), 'invoke_agent ');
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:invoke_agent*'));
    expect(search().value).toBe('invoke_agent ');
    await user.type(search(), 'shop');
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:"invoke_agent shop"*'));
    expect(hashQuery().get('range')).toBe('7d');
    await waitFor(() => expect(asked(calls).at(-1)!.get('q')).toBe('name:"invoke_agent shop"*'));
    await waitFor(() => expect(names()).toEqual(['invoke_agent shop-search']));
    expect(search().value).toBe('invoke_agent shop');
    // The search is a term of the filter, so it is a chip too, and removing the chip clears the field.
    const chips = screen.getByRole('group', { name: 'Filters' });
    expect(within(chips).getByText('invoke_agent shop')).toBeTruthy();
    await user.click(within(chips).getByRole('button', { name: 'Remove filter: name starts with invoke_agent shop' }));
    await waitFor(() => expect(hashQuery().get('q')).toBeNull());
    await waitFor(() => expect(search().value).toBe(''));
    await user.type(search(), 'older');
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:older*'));
    await user.clear(search());
    await waitFor(() => expect(hashQuery().get('q')).toBeNull());
  });

  it('Enter applies the search at once', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=tag%3Abeta' });
    await screen.findByText('invoke_agent support-bot');
    await user.type(search(), 'invoke{Enter}');
    expect(location.hash).toBe('#/traces?q=tag%3Abeta%20name%3Ainvoke*');
  });

  it('a term typed in the search field is the same filter text a built one is', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent shop-search');
    await user.type(search(), 'status:error');
    await waitFor(() => expect(hashQuery().get('q')).toBe('status:error'));
    await waitFor(() => expect(screen.queryByText('invoke_agent shop-search')).toBeNull());
    await waitFor(() => expect(search().value).toBe('')); // the term is a filter now, not a search
    expect(location.hash).toBe('#/traces?q=status%3Aerror');
    // Each typed term joins the filter that is there.
    await user.type(search(), '-tag:beta meta.plan:pro{Enter}');
    expect(hashQuery().get('q')).toBe('status:error -tag:beta meta.plan:pro');
  });

  it('Add filter writes the same text', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent shop-search');
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const pop = await screen.findByRole('dialog', { name: 'Add filter' });
    expect((within(pop).getByRole('combobox', { name: 'Field' }) as HTMLSelectElement).value).toBe('status'); // the first field
    await user.selectOptions(within(pop).getByRole('combobox', { name: 'Value' }), 'error');
    await user.click(within(pop).getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(location.hash).toBe('#/traces?q=status%3Aerror'));
    await waitFor(() => expect(names()).toEqual(['invoke_agent support-bot']));
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: status is error' })).toBeTruthy();

    // A number key, in the demo's words: the fixture reads what the builder offers.
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const again = await screen.findByRole('dialog', { name: 'Add filter' });
    await user.selectOptions(within(again).getByRole('combobox', { name: 'Field' }), 'cost');
    await user.type(within(again).getByRole('textbox', { name: 'Value' }), '0.1');
    await user.click(within(again).getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(hashQuery().get('q')).toBe('status:error cost:>0.1'));
    expect(await screen.findByText('No traces match this filter.')).toBeTruthy();
  });

  it('picking what the text searches moves the search term', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=status%3Aerror%20name%3Ainvoke*' });
    await screen.findByText('invoke_agent support-bot');
    expect(search().value).toBe('invoke');
    await user.selectOptions(screen.getByRole('combobox', { name: 'Search in' }), 'input');
    expect(hashQuery().get('q')).toBe('status:error input:invoke');
    expect(search().value).toBe('invoke');
    // With nothing typed the pick changes no filter.
    await user.clear(search());
    await waitFor(() => expect(hashQuery().get('q')).toBe('status:error'));
    await user.selectOptions(screen.getByRole('combobox', { name: 'Search in' }), 'name');
    expect(hashQuery().get('q')).toBe('status:error');
  });

  it('reads the drill-through link and shows its dates as the range', async () => {
    const { calls } = renderWithApp({
      routes: [traces(), viewsRoute()],
      hash: '#/traces?q=status%3Aerror&since=2026-11-24T10%3A00%3A00Z&until=2026-11-24T11%3A00%3A00Z',
    });
    await screen.findByText('invoke_agent support-bot');
    const q = asked(calls)[0];
    expect([q.get('q'), q.get('since'), q.get('until'), q.get('limit')]).toEqual(['status:error', '2026-11-24T10:00:00Z', '2026-11-24T11:00:00Z', '50']);
    expect(screen.getByRole('button', { name: 'Time range: Nov 24, 10:00 - Nov 24, 11:00 UTC' })).toBeTruthy();
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: status is error' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Remove the dates' })).toBeNull(); // picking a range removes them
  });

  it('picking a range drops the dates, and a header press changes the order', async () => {
    const { user, calls } = renderWithApp({
      routes: [traces(), viewsRoute()], hash: '#/traces?since=2026-11-24T10%3A00%3A00Z&until=2026-11-24T11%3A00%3A00Z',
    });
    await screen.findByText('invoke_agent support-bot');
    await user.click(screen.getByRole('button', { name: /Nov 24, 10:00/ }));
    // The dates are one more option, the picked one.
    expect((await screen.findByRole('menuitemradio', { name: 'Nov 24, 10:00 - Nov 24, 11:00 UTC' })).getAttribute('aria-checked')).toBe('true');
    expect(screen.getAllByRole('menuitemradio').map((o) => o.textContent)).toEqual(
      ['Last hour', 'Last 24 hours', 'Last 7 days', 'Last 30 days', 'Nov 24, 10:00 - Nov 24, 11:00 UTC']);
    await user.click(screen.getByRole('menuitemradio', { name: 'Last 7 days' }));
    await waitFor(() => expect(location.hash).toBe('#/traces?range=7d'));
    await waitFor(() => expect(Date.parse(asked(calls).at(-1)!.get('since')!)).toBe(NOW.getTime() - 168 * HOUR));
    expect(asked(calls).at(-1)!.get('until')).toBeNull();
    expect(screen.getByRole('button', { name: 'Time range: Last 7 days' })).toBeTruthy();

    expect(within(table()).getByRole('columnheader', { name: /Started/ }).getAttribute('aria-sort')).toBe('descending');
    await user.click(within(table()).getByRole('button', { name: /Cost/ }));
    await waitFor(() => expect(hashQuery().get('order')).toBe('-cost_usd'));
    await waitFor(() => expect(asked(calls).at(-1)!.get('order')).toBe('-cost_usd'));
    expect(within(table()).getByRole('columnheader', { name: /Cost/ }).getAttribute('aria-sort')).toBe('descending');
    // The server has one direction for cost: a second press asks nothing new.
    const before = asked(calls).length;
    await user.click(within(table()).getByRole('button', { name: /Cost/ }));
    expect(hashQuery().get('order')).toBe('-cost_usd');
    expect(asked(calls)).toHaveLength(before);
    await user.click(within(table()).getByRole('button', { name: /Duration/ }));
    await waitFor(() => expect(hashQuery().get('order')).toBe('-duration_ms'));
    await user.click(within(table()).getByRole('button', { name: /Errors/ }));
    await waitFor(() => expect(hashQuery().get('order')).toBe('-errors'));
    await user.click(within(table()).getByRole('button', { name: /Started/ }));
    await waitFor(() => expect(hashQuery().get('order')).toBe('started_at'));
    expect(within(table()).getByRole('columnheader', { name: /Started/ }).getAttribute('aria-sort')).toBe('ascending');
    await user.click(within(table()).getByRole('button', { name: /Started/ }));
    await waitFor(() => expect(hashQuery().get('order')).toBeNull()); // newest first is the default
    expect(hashQuery().get('range')).toBe('7d');
    expect(asked(calls).at(-1)!.get('limit')).toBe('50');
  });

  it('a range the address cannot name is the last 24 hours', async () => {
    const { calls } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?range=90m' });
    await screen.findByText('invoke_agent support-bot');
    expect(Date.parse(asked(calls)[0].get('since')!)).toBe(NOW.getTime() - 24 * HOUR);
    expect(screen.getByRole('button', { name: 'Time range: Last 24 hours' })).toBeTruthy();
  });

  it('the table never reorders rows itself: the server does', async () => {
    renderWithApp({ routes: [traces([T2, T1]), viewsRoute()], hash: '#/traces?order=-cost_usd' });
    await screen.findByText('invoke_agent support-bot');
    expect(names()).toEqual(['invoke_agent shop-search', 'invoke_agent support-bot']); // as answered
  });

  it('the scope switch goes to sessions and users', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=status%3Aerror' });
    await screen.findByText('invoke_agent support-bot');
    const scope = () => screen.getByRole('group', { name: 'Scope' });
    expect(within(scope()).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')])).toEqual(
      [['All', 'true'], ['Sessions', 'false'], ['Users', 'false']]);
    await user.click(within(scope()).getByRole('button', { name: 'Sessions' }));
    expect(location.hash).toBe('#/traces/sessions');
    window.location.hash = '#/traces';
    await screen.findByRole('table', { name: 'Traces' });
    await user.click(within(scope()).getByRole('button', { name: 'Users' }));
    expect(location.hash).toBe('#/traces/users');
  });

  it('a hidden column stays hidden after a reload', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const tokens = await screen.findByRole('checkbox', { name: 'Tokens' });
    expect((screen.getByRole('checkbox', { name: 'Status' }) as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByRole('checkbox', { name: 'Name' }) as HTMLInputElement).disabled).toBe(true);
    expect(screen.getByRole('checkbox', { name: 'Started' })).toBeTruthy(); // its menu name, without the unit
    expect(screen.getAllByRole('checkbox')).toHaveLength(13);
    await user.click(tokens);
    await waitFor(() => expect(within(table()).queryByRole('columnheader', { name: 'Tokens' })).toBeNull());
    // The choice is in the browser's storage, where a reload finds it.
    expect(localStorage.getItem('bobr-cols:traces')).toContain('tokens');
    // Leave the page and come back: the list is drawn anew from what is stored.
    window.location.hash = '#/traces/t/0000000000000000000000000000000a';
    await waitFor(() => expect(screen.queryByRole('table', { name: 'Traces' })).toBeNull());
    window.location.hash = '#/traces';
    await screen.findByText('invoke_agent support-bot');
    expect(within(table()).queryByRole('columnheader', { name: 'Tokens' })).toBeNull();
    expect(within(table()).getByRole('columnheader', { name: /Cost/ })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Columns, 1 hidden' })).toBeTruthy();
  });

  it('a refused filter keeps the rows, shows the server\'s message and offers no Load more', async () => {
    const { calls, user } = renderWithApp({ routes: [traces([T1, T2, T3]), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    expect(screen.getByRole('button', { name: 'Load more' })).toBeTruthy();
    await user.type(search(), 'colour:red');
    expect((await screen.findByRole('alert')).textContent).toMatch(/^unknown key "colour": the keys are name, user, session/);
    expect(search().getAttribute('aria-invalid')).toBe('true');
    expect(names()).toEqual(['invoke_agent support-bot', 'invoke_agent shop-search']); // the rows stay
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    expect(asked(calls).some((q) => q.get('cursor'))).toBe(false);
    // The refused term is a chip: removing it is the way back.
    await user.click(screen.getByRole('button', { name: 'Remove filter: colour:red' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(location.hash).toBe('#/traces');
    expect(await screen.findByRole('button', { name: 'Load more' })).toBeTruthy();
  });

  it('a text search while search is off shows the server\'s message', async () => {
    const message = 'full-text search is off for project demo: turn on observability.traces.search_text';
    const off: FixtureRoute = {
      method: 'GET', path: '/admin/v1/traces',
      reply: (req) => ((req.query.get('q') ?? '').startsWith('text:')
        ? { status: 400, body: { error: { code: 'invalid', message } } }
        : { body: { traces: [T1, T2] } }),
    };
    const { user } = renderWithApp({ routes: [off, viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    await user.selectOptions(screen.getByRole('combobox', { name: 'Search in' }), 'text');
    await user.type(search(), 'refund');
    await waitFor(() => expect(hashQuery().get('q')).toBe('text:refund'));
    expect((await screen.findByRole('alert')).textContent).toBe(message);
    expect(search().value).toBe('refund');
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
      expect(errors.mock.calls.filter((c) => /same key/.test(String(c[0])))).toEqual([]);
    } finally {
      errors.mockRestore();
    }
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
    expect(screen.getByRole('button', { name: 'Time range: Last 24 hours' })).toBeTruthy();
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

  it('opens a saved view with its filter, order and range, and any change closes it', async () => {
    const withRange = [...VIEWS, sv('week-errors', ME, 'traces', { measures: ['traces'], where: 'status:error', order: '-errors', window: '7d' })];
    const { calls, user } = renderWithApp({ routes: [traces(), viewsRoute(withRange)], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const menu = await openViews(user);
    // An analytics view is not offered here.
    expect(within(menu).getAllByRole('button').filter((b) => !b.getAttribute('aria-label')).map((b) => b.textContent))
      .toEqual(['Slow runs', 'My errors', 'Week errors', 'Save current as a view']);
    await user.click(within(menu).getByRole('button', { name: 'Week errors' }));
    await waitFor(() => expect(location.hash).toBe('#/traces?q=status%3Aerror&order=-errors&range=7d&view=week-errors'));
    await waitFor(() => expect(asked(calls).at(-1)!.get('order')).toBe('-errors'));
    expect(asked(calls).at(-1)!.get('q')).toBe('status:error');
    expect(Date.parse(asked(calls).at(-1)!.get('since')!)).toBe(NOW.getTime() - 168 * HOUR);
    expect(within(bar()).getByRole('button', { name: 'View: Week errors' })).toBeTruthy();

    // A view saved before the range was kept opens the last 24 hours.
    await user.click(within(await openViews(user, 'View: Week errors')).getByRole('button', { name: 'Slow runs' }));
    await waitFor(() => expect(location.hash).toBe('#/traces?q=env%3Astaging&order=-duration_ms&view=slow-runs'));

    // Any later change closes the view: the order, the range, the filter.
    await user.click(within(table()).getByRole('button', { name: /Cost/ }));
    await waitFor(() => expect(location.hash).toBe('#/traces?q=env%3Astaging&order=-cost_usd'));
    for (const change of [
      async () => {
        await user.click(screen.getByRole('button', { name: 'Time range: Last 24 hours' }));
        await user.click(await screen.findByRole('menuitemradio', { name: 'Last hour' }));
      },
      () => user.type(search(), 'x{Enter}'),
      () => user.click(screen.getByRole('button', { name: /^Remove filter/ })),
    ]) {
      window.location.hash = '#/traces?q=env%3Astaging&view=slow-runs';
      await screen.findByRole('button', { name: 'View: Slow runs' });
      await change();
      await waitFor(() => expect(hashQuery().get('view')).toBeNull());
    }
  });

  it('saves the list as a view with its range, and says so', async () => {
    let views = VIEWS;
    const put: FixtureRoute = {
      method: 'PUT', path: /^\/admin\/v1\/views\/([^/?]+)(\?shared=true)?$/,
      reply: (req, m) => {
        const body = JSON.parse(req.body!) as { page: SavedView['page']; query: SavedView['query'] };
        views = [...views, sv(m![1], m![2] ? '' : ME, body.page, body.query)];
        return { body: {} };
      },
    };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views } }) };
    const { calls, user } = renderWithApp({ routes: [put, traces(), list], hash: '#/traces?q=status%3Aerror&range=7d' });
    await screen.findByText('invoke_agent support-bot');
    const sent = () => calls.filter((c) => c.method === 'PUT');
    await user.click(within(await openViews(user)).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'week-errors');
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(sent()).toHaveLength(1));
    expect(sent()[0].path).toBe('/admin/v1/views/week-errors');
    expect(JSON.parse(sent()[0].body!)).toEqual({ page: 'traces', query: { measures: ['traces'], where: 'status:error', order: '-started_at', window: '7d' } });
    expect(await screen.findByText('View saved')).toBeTruthy();
    await waitFor(() => expect(location.hash).toBe('#/traces?q=status%3Aerror&range=7d&view=week-errors'));
    expect(await within(bar()).findByRole('button', { name: 'View: Week errors' })).toBeTruthy();

    // A shared one, from fixed dates: they are kept in place of the range.
    window.location.hash = '#/traces?since=2026-11-24T10%3A00%3A00Z&order=-cost_usd';
    await screen.findByRole('button', { name: 'Time range: Since Nov 24, 10:00 UTC' });
    await user.click(within(await openViews(user)).getByRole('button', { name: 'Save current as a view' }));
    const shared = await screen.findByRole('form', { name: 'Save view' });
    await user.type(within(shared).getByRole('textbox', { name: 'Name' }), 'dear');
    await user.click(within(shared).getByRole('checkbox', { name: 'Shared' }));
    await user.click(within(shared).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(sent()).toHaveLength(2));
    expect(sent()[1].path).toBe('/admin/v1/views/dear?shared=true');
    expect(JSON.parse(sent()[1].body!).query).toEqual({ measures: ['traces'], order: '-cost_usd', since: '2026-11-24T10:00:00Z' });
    await waitFor(() => expect(hashQuery().get('view')).toBe('dear'));
  });

  it('a view the server refuses says why in the form, and no toast', async () => {
    const put: FixtureRoute = {
      method: 'PUT', path: /^\/admin\/v1\/views\//,
      reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'query.window takes a duration like 1h or 7d' } } }),
    };
    const { user } = renderWithApp({ routes: [put, traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    await user.click(within(await openViews(user)).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'mine');
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect((await within(form).findByRole('alert')).textContent).toBe('query.window takes a duration like 1h or 7d');
    expect(screen.queryByText('View saved')).toBeNull();
    expect(location.hash).toBe('#/traces');
  });

  it('a name another page\'s view has is refused, so that view is not replaced unasked', async () => {
    const all = [...VIEWS, sv('my-costs', ME, 'analytics', { measures: ['cost_usd'], by: ['model'] })];
    const { calls, user } = renderWithApp({ routes: [traces(), viewsRoute(all)], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    await user.click(within(await openViews(user)).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'my-costs');
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect((await within(form).findByRole('alert')).textContent).toBe('my-costs is a view of the analytics page. Pick another name.');
    expect(calls.some((c) => c.method === 'PUT')).toBe(false);
  });

  it('deletes a view, says so, and closes it when it was the open one', async () => {
    let views = VIEWS;
    const del: FixtureRoute = {
      method: 'DELETE', path: /^\/admin\/v1\/views\/([^/?]+)(\?shared=true)?$/,
      reply: (_req, m) => {
        views = views.filter((v) => v.name !== m![1]);
        return { body: { name: m![1], deleted: true } };
      },
    };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views } }) };
    const { calls, user } = renderWithApp({ routes: [del, traces(), list], hash: '#/traces?q=status%3Aerror&order=-errors&view=my-errors' });
    await screen.findByText('invoke_agent support-bot');
    const gone = () => calls.filter((c) => c.method === 'DELETE').map((c) => c.path);
    const menu = await openViews(user, 'View: My errors');
    await user.click(within(menu).getByRole('button', { name: 'Delete my-errors' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' })); // the picker asks first
    await waitFor(() => expect(gone()).toEqual(['/admin/v1/views/my-errors']));
    expect(await screen.findByText('View deleted')).toBeTruthy();
    await waitFor(() => expect(hashQuery().get('view')).toBeNull());
    expect([hashQuery().get('q'), hashQuery().get('order')]).toEqual(['status:error', '-errors']); // the list stays as it was
    await waitFor(() => expect(screen.queryByRole('button', { name: 'My errors' })).toBeNull());

    // A shared one that is not the open view: the address stays.
    // The picker stays open after a delete.
    window.location.hash = '#/traces?range=7d';
    await user.click(await within(menu).findByRole('button', { name: 'Delete slow-runs' }));
    await user.click(screen.getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(gone()).toEqual(['/admin/v1/views/my-errors', '/admin/v1/views/slow-runs?shared=true']));
    expect(location.hash).toBe('#/traces?range=7d');
  });

  it('deleting the shared view of a name leaves the person\'s own view of that name open', async () => {
    const both = [...VIEWS, sv('my-errors', '', 'traces', { measures: ['traces'], where: 'status:error' })];
    const del: FixtureRoute = { method: 'DELETE', path: /^\/admin\/v1\/views\//, reply: () => ({ body: { deleted: true } }) };
    const { calls, user } = renderWithApp({ routes: [del, traces(), viewsRoute(both)], hash: '#/traces?q=status%3Aerror&view=my-errors' });
    await screen.findByText('invoke_agent support-bot');
    const menu = await openViews(user, 'View: My errors');
    await user.click(within(within(menu).getByRole('group', { name: 'Presets and shared' })).getByRole('button', { name: 'Delete my-errors' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(calls.filter((c) => c.method === 'DELETE').map((c) => c.path)).toEqual(['/admin/v1/views/my-errors?shared=true']));
    expect(await screen.findByText('View deleted')).toBeTruthy();
    expect(hashQuery().get('view')).toBe('my-errors');
  });

  it('a read user saves a view of their own, and neither shares nor deletes a shared one', async () => {
    const readUser: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me',
      reply: () => ({ body: { project: 'demo', name: 'rui@example.com', kind: 'user', role: 'read' } }),
    };
    const { user } = renderWithApp({ routes: [readUser, traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const menu = await openViews(user);
    expect(within(menu).queryByRole('button', { name: 'Delete slow-runs' })).toBeNull();
    await user.click(within(menu).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    expect(within(form).getByRole('textbox', { name: 'Name' })).toBeTruthy();
    expect(within(form).queryByRole('checkbox', { name: 'Shared' })).toBeNull();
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
    expect(chip.querySelector('.chip')).toBeTruthy();
    // The search opens in the field its term names.
    expect((screen.getByRole('combobox', { name: 'Search in' }) as HTMLSelectElement).value).toBe('output');
    expect(search().value).toBe('shipped');
  });
});
