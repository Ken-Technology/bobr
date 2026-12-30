// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { windowOf } from '../../test/window';
import { statusOf } from '../../ui/status';
import type { SavedView } from '../analytics/analytics';
import { viewFixtures } from '../analytics/fixtures';
import { fixtures as demoFixtures } from './fixtures';
import { AGENT_TRACE as AGENT, matcher, summary, TRACES } from './fixtures_list';
import type { TraceSummary } from './list';
import { traceStatus } from './TraceBody';
import type { TraceDetail } from './traces';

const NOW = new Date('2026-11-24T10:20:00Z');
const HOUR = 3_600_000;
const ME = 'ana@example.com';

const T1 = summary(1, {
  name: 'invoke_agent support-bot', started_at: '2026-11-24T09:40:00Z', duration_ms: 2400, spans: 6, calls: 3, cost_usd: 0.0123,
  input_tokens: 1000, cache_read_tokens: 200, cache_write_tokens: 0, reasoning_tokens: 0, output_tokens: 300, status: 'error', errors: 2,
  failed_steps: ['execute_tool refund'], tags: ['beta', 'refunds'], environment: '',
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

// ranged answers the list as the server does a range: the traces that started at or after since and before until,
// all of them with neither, at most limit of them.
function ranged(rows: TraceSummary[]): FixtureRoute {
  return {
    method: 'GET',
    path: '/admin/v1/traces',
    reply: (req) => {
      const [since, until] = [req.query.get('since'), req.query.get('until')];
      const kept = rows.filter((t) => (!since || Date.parse(t.started_at) >= Date.parse(since)) && (!until || Date.parse(t.started_at) < Date.parse(until)));
      return { body: { traces: kept.slice(0, Number(req.query.get('limit') ?? 50)) } };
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
// viewWrites are the PUT and DELETE of a view as sent: method, path, query and body.
// viewReads is how often the list of views was read.
const viewReads = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/views').length;
const viewWrites = (calls: ApiRequest[]) => calls.filter((c) => c.method !== 'GET' && c.path.startsWith('/admin/v1/views/'))
  .map((c) => [c.method, c.path, c.query.toString(), c.body ? (JSON.parse(c.body) as unknown) : undefined]);
// settings answers the project's settings: its trace text search on or off. Off is what a new project has.
function settings(searchText: boolean): FixtureRoute {
  return {
    method: 'GET', path: '/admin/v1/objects/settings/project',
    reply: () => ({ body: { project: 'demo', kind: 'settings', name: 'project', version: 1, spec: { observability: { traces: { search_text: searchText } } } } }),
  };
}
const TEXT_OFF = 'Full-text search is off for this project. An admin can turn it on in Settings.';

// asked is every trace list request's query.
function asked(calls: ApiRequest[]): URLSearchParams[] {
  return calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/traces').map((c) => c.query);
}
const hashQuery = () => new URLSearchParams(location.hash.split('?')[1] ?? '');
// atEnd makes the entry the tab is on the last of its history, as it is after a link. A test that went Back
// leaves entries ahead of it, and a new step then takes their place without the history growing: a test that
// counts steps by history.length starts here.
const atEnd = () => history.pushState(null, '', location.href);
const table = () => screen.getByRole('table', { name: 'Traces' });
// rows are the traces' rows: not the header, and not the day rows between them.
const rows = () => [...table().querySelectorAll<HTMLElement>('tbody > tr.dtbl-row')];
const days = () => [...table().querySelectorAll('tbody > tr.dtbl-band')].map((r) => r.textContent);
const names = () => rows().map((r) => r.querySelector('a.ent')!.textContent);
const bar = () => screen.getByRole('toolbar', { name: 'Traces' });
// search is the toolbar's search field; what is typed in it applies 300 ms after the last keystroke, in place
// of the address, and Enter or leaving the field adds the one step to the history. Text that holds a term
// (status:error) applies only then.
const search = () => screen.getByRole('textbox', { name: 'Search traces' }) as HTMLInputElement;
// cells are a row's values after its name: a cell also holds its column's name, for the phone's card.
const cells = (row: HTMLElement) => within(row).getAllByRole('cell').map((c) => (c.querySelector('.dtbl-v') ?? c).textContent);
// openViews opens the saved views and answers their dialog.
async function openViews(user: UserEvent, name: string | RegExp = 'View: All traces'): Promise<HTMLElement> {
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
      within(bar()).getByRole('button', { name: 'View: All traces' }),
      within(bar()).getByRole('button', { name: 'Time range: Last 24 hours' }),
      within(bar()).getByRole('group', { name: 'Scope' }),
      search(),
      within(bar()).getByRole('button', { name: 'Add filter' }),
      within(bar()).getByRole('button', { name: 'Columns, 3 hidden' }),
      within(bar()).getByRole('button', { name: 'Row height: Comfortable' }),
    ];
    for (let i = 1; i < order.length; i++) {
      expect(order[i - 1].compareDocumentPosition(order[i]) & Node.DOCUMENT_POSITION_FOLLOWING, String(i)).toBeTruthy();
    }
    expect(screen.queryByRole('navigation', { name: 'Traces' })).toBeNull(); // the sub-tabs row is the Sessions and Users pages' only
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Order' })).toBeNull(); // the order is the table's headers
    // The toolbar is the layout's own, above the list, so it folds when a trace opens beside the list.
    expect(bar().closest('.peek-tb')?.parentElement?.classList.contains('peek-side')).toBe(true);
    expect(table().closest('.peek-list')?.parentElement?.classList.contains('peek-side')).toBe(true);
    expect(table().classList.contains('sticky')).toBe(true); // the header stays while the list scrolls
  });

  it('leaves out what the trace\'s panel says where the window has no room: the user and the session under 1280px, the two counts under 1152px', async () => {
    const named = () => within(table()).getAllByRole('columnheader').map((h) => h.textContent);
    const w = windowOf(1280);
    try {
      renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
      await screen.findByText('invoke_agent support-bot');
      expect(named()).toEqual(['Status', 'Name', 'Started (UTC)', 'Duration', 'Tokens', 'Cost', 'Errors', 'Steps', 'User', 'Session']);
      w.resize(1279);
      expect(named()).toEqual(['Status', 'Name', 'Started (UTC)', 'Duration', 'Tokens', 'Cost', 'Errors', 'Steps']);
      w.resize(1152);
      expect(named()).toEqual(['Status', 'Name', 'Started (UTC)', 'Duration', 'Tokens', 'Cost', 'Errors', 'Steps']);
      w.resize(1024);
      expect(named()).toEqual(['Status', 'Name', 'Started (UTC)', 'Duration', 'Tokens', 'Cost']);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('lists traces with a status icon, a plain name and chips', async () => {
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    // The status mark has a column of its own, the first, as in every list; nine named columns follow it.
    expect(within(table()).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(
      ['Status', 'Name', 'Started (UTC)', 'Duration', 'Tokens', 'Cost', 'Errors', 'Steps', 'User', 'Session']);
    expect(within(table()).getAllByRole('columnheader')[0].classList.contains('dtbl-ic')).toBe(true);
    const [r1, r2] = rows();
    expect(r1.firstElementChild!.classList.contains('dtbl-ic')).toBe(true);
    expect(r1.firstElementChild!.querySelector('.si')).toBe(within(r1).getByRole('img', { name: 'Recovered' }));
    // The one status mark of the app, with the word ui/status.ts gives. T1 went on after a step under it failed.
    expect(within(r1).getByRole('img', { name: 'Recovered' }).getAttribute('data-tone')).toBe('warn');
    expect(within(r2).getByRole('img', { name: 'Success' }).getAttribute('data-tone')).toBe('ok');
    expect(within(r1).getByRole('img', { name: 'Recovered' }).classList.contains('si')).toBe(true);
    // The name is the row's header: a plain link, not in the code font.
    const name = within(within(r1).getByRole('rowheader')).getByRole('link', { name: 'invoke_agent support-bot' });
    expect(name.getAttribute('href')).toBe(`#/traces?peek=${T1.trace_id}`);
    expect(name.classList.contains('ent')).toBe(true);
    expect(name.classList.contains('mono')).toBe(false);
    // Duration, tokens and cost are chips with the text format.ts writes; the counts are plain numbers, and a
    // trace no step of which failed has a dash for its errors, not a chip that says 0.
    expect(cells(r1)).toEqual(['', '09:40:00', '2.4\u00a0s', '1.5k tokens', '$0.0123', '2', '6', 'user-7', 'sess-42']);
    expect(cells(r2)).toEqual(['', '09:10:00', '640\u00a0ms', '1.3k tokens', '$0.5000', NONE, '3', 'user-8', 'sess-50']);
    for (const text of ['2.4 s', '$0.0123']) expect(within(r1).getByText(text).classList.contains('chip'), text).toBe(true);
    expect(within(r1).getByText('2.4 s').classList.contains('fail')).toBe(false); // under five seconds
    // A trace with a failed step names it in a red chip after its name; the status icon says the rest.
    const why = within(within(r1).getByRole('rowheader')).getByText('execute_tool refund');
    expect(why.className).toBe('chip fail sm tl-why');
    expect(within(r2).getByRole('rowheader').querySelector('.chip')).toBeNull();
    // A user and a session are the kit's entity links, ids in the code font.
    expect(within(r2).getByRole('link', { name: 'user-8' }).getAttribute('href')).toBe('#/traces/users/user-8');
    expect(within(r2).getByRole('link', { name: 'sess-50' }).getAttribute('href')).toBe('#/traces/sessions/sess-50');
    expect(within(r2).getByRole('link', { name: 'sess-50' }).className).toBe('ent mono');
    expect(screen.queryByRole('list', { name: 'Trace cards' })).toBeNull(); // the table draws the phone's cards itself
  });

  it('writes every cost of the column with one precision, each the kit\'s cost chip', async () => {
    // One trace cost under a cent: every row has its four decimals (the kit's costDecimals), so the digits end
    // on one edge.
    renderWithApp({ routes: [traces([T1, summary(4, { name: 'invoke_agent cheap-run', started_at: '2026-11-24T09:20:00Z', cost_usd: 0.0042 })]), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const costs = rows().map((r) => within(r).getAllByRole('cell')[4].querySelector('.chip')!);
    expect(costs.map((c) => c.textContent)).toEqual(['$0.0123', '$0.0042']);
    expect(costs.map((c) => c.className)).toEqual(['chip nums', 'chip nums']);
  });

  it('starts with nine named columns: Calls, Tags and Environment wait in the columns menu', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const named = () => within(table()).getAllByRole('columnheader').filter((h) => !h.classList.contains('dtbl-ic')).map((h) => h.textContent);
    expect(named()).toHaveLength(9);
    await user.click(screen.getByRole('button', { name: 'Columns, 3 hidden' }));
    for (const name of ['Calls', 'Tags', 'Environment']) expect((await screen.findByRole('checkbox', { name }) as HTMLInputElement).checked, name).toBe(false);
    // Each is one tick away, and draws as it did: the tags as outlined chips, the environment in the quiet tone.
    for (const name of ['Calls', 'Tags', 'Environment']) await user.click(screen.getByRole('checkbox', { name }));
    await waitFor(() => expect(named()).toEqual(['Name', 'Started (UTC)', 'Duration', 'Tokens', 'Cost', 'Errors', 'Steps', 'Calls', 'User', 'Session', 'Tags', 'Environment']));
    const [r1, r2] = rows();
    expect(cells(r1).slice(7)).toEqual(['3', 'user-7', 'sess-42', 'betarefunds', 'default']);
    expect(cells(r2).slice(7)).toEqual(['1', 'user-8', 'sess-50', NONE, 'staging']);
    expect(within(r1).getByText('beta').className).toBe('chip sm ol');
    expect(within(r2).getByText('staging').classList.contains('tl-muted')).toBe(true);
  });

  it('a user and a session open a card with their totals, read when the card opens', async () => {
    vi.useRealTimers();
    const session: FixtureRoute = {
      method: 'GET', path: '/admin/v1/sessions/sess-50',
      reply: () => ({ body: {
        session: { session_id: 'sess-50', first_at: '2026-11-24T08:00:00Z', last_at: '2026-11-24T09:12:00Z', traces: 2, calls: 5, cost_usd: 0.5, errors: 1, user_id: 'user-8' },
        traces: [{ ...summary(9, { status: 'error', errors: 1, failed_steps: ['execute_tool refund'], root_status: 'ok' }), input: null, output: null }], calls: [],
      } }),
    };
    const { user, calls } = renderWithApp({ routes: [session, traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const read = () => calls.filter((c) => c.path === '/admin/v1/sessions/sess-50').length;
    expect(read()).toBe(0); // nothing is asked for a card nobody opened
    await user.hover(within(rows()[1]).getByRole('link', { name: 'sess-50' }));
    const card = await screen.findByRole('dialog', { name: 'Session sess-50' });
    await within(card).findByText('Traces');
    expect(read()).toBe(1);
    expect([...card.querySelectorAll('.hc-row')].map((r) => r.textContent)).toEqual(['Traces2', 'Calls5', 'Cost$0.5000', 'Errors1', 'Useruser-8', 'LastNov 24, 09:12 UTC']);
    // Its status is the worst of its traces: the one that failed went on, so the session recovered.
    expect(card.querySelector('.hc-as')!.textContent).toBe('Recovered');
    expect(within(card).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['Open session', '#/traces/sessions/sess-50'], ['Its traces', `#/traces?q=${encodeURIComponent('session:sess-50')}&since=${encodeURIComponent('2026-11-24T08:00:00Z')}`],
    ]);
  });

  it('a row has the status its opened trace has: recovered in amber when a step under it failed, an error in red when it failed itself', async () => {
    const own = summary(4, { name: 'invoke_agent billing-bot', started_at: '2026-11-24T09:30:00Z', status: 'error', errors: 2,
      failed_steps: ['execute_tool charge', 'invoke_agent billing-bot'] });
    const bare = summary(5, { name: 'support.reply', started_at: '2026-11-24T09:20:00Z', status: 'error', errors: 1, failed_steps: [] });
    renderWithApp({ routes: [{ method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [T1, own, bare, T2] } }) }, viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const mark = (r: HTMLElement) => {
      const m = within(r).getByRole('img');
      return [m.getAttribute('aria-label'), m.getAttribute('data-tone'), m.getAttribute('title')];
    };
    const [recovered, failed, unnamed, passed] = rows();
    // A step under the trace failed and the trace went on: the amber mark and the word, and the step stays as the reason.
    expect(mark(recovered)).toEqual(['Recovered', 'warn', 'Recovered']);
    expect(within(recovered).getByText('execute_tool refund').className).toBe('chip fail sm tl-why');
    expect(within(recovered).queryByRole('img', { name: 'Error' })).toBeNull();
    // The trace's own name is among its failed steps: it failed itself, and stays red.
    expect(mark(failed)).toEqual(['Error', 'fail', 'Error']);
    expect(within(failed).getByText('execute_tool charge +1').classList.contains('tl-why')).toBe(true);
    // A failed trace that names no failed step has no reason to read as recovered.
    expect(mark(unnamed)).toEqual(['Error', 'fail', 'Error']);
    expect(mark(passed)).toEqual(['Success', 'ok', 'Success']);
  });

  it('a row takes its status from the summary\'s root status, not from names: a named trace whose root failed is an error', async () => {
    // The trace is named apart from its root span, which failed: the names alone would call it recovered.
    const named = summary(4, { name: 'checkout', started_at: '2026-11-24T09:30:00Z', status: 'error', errors: 1,
      failed_steps: ['invoke_agent root'], root_status: 'error', first_failed_step: 'invoke_agent root' });
    // The root passed and a step under it with the root's own name failed: the names alone would call it an error.
    const same = summary(5, { name: 'agent', started_at: '2026-11-24T09:20:00Z', status: 'error', errors: 1,
      failed_steps: ['agent'], root_status: 'ok', first_failed_step: 'agent' });
    renderWithApp({ routes: [{ method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [named, same] } }) }, viewsRoute()], hash: '#/traces' });
    await screen.findByText('checkout');
    const mark = (r: HTMLElement) => within(r).getByRole('img').getAttribute('aria-label');
    expect(rows().map(mark)).toEqual(['Error', 'Recovered']);
    // The opened trace says the same of the same facts: a failed root is an error, a passed one over a failed step recovered.
    const span = (id: string, parent: string, status: string) => ({ span_id: id, parent_span_id: parent, status, started_at: named.started_at, name: 'agent' });
    const opened = (root: string) => traceStatus({
      trace: { status: 'error' }, calls: [], spans: [span('a', '', root), span('b', 'a', root === 'error' ? 'ok' : 'error')],
    } as unknown as TraceDetail).value;
    expect([opened('error'), opened('ok')]).toEqual(['error', 'recovered']);
  });

  it('the red chip after a name is the step the trace failed in, with how many more failed', async () => {
    // zeta failed first and alpha after it: the names come in the order of the alphabet, the step does not.
    const two = summary(4, { name: 'invoke_agent billing-bot', started_at: '2026-11-24T09:30:00Z', status: 'error', errors: 2,
      failed_steps: ['alpha', 'zeta'], root_status: 'ok', first_failed_step: 'zeta' });
    const one = summary(5, { name: 'support.reply', started_at: '2026-11-24T09:20:00Z', status: 'error', errors: 1,
      failed_steps: ['execute_tool refund', 'refund'], root_status: 'ok', first_failed_step: 'execute_tool refund' });
    renderWithApp({ routes: [{ method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [two, one] } }) }, viewsRoute()], hash: '#/traces' });
    await screen.findByText('support.reply');
    const chip = (r: HTMLElement) => within(r).getByRole('rowheader').querySelector<HTMLElement>('.tl-why')!;
    const [first, second] = rows();
    expect(chip(first).textContent).toBe('zeta +1');
    expect(chip(first).getAttribute('title')).toBe('Failed in zeta. 2 steps failed: alpha, zeta');
    // One step failed: its span's name and its tool's are two names of the one step, so nothing more is counted.
    expect(chip(second).textContent).toBe('execute_tool refund');
    expect(chip(second).getAttribute('title')).toBe('Failed in execute_tool refund');
  });

  it('the errors count is a column from the start, so its header orders the list by errors in one press', async () => {
    const { user, calls } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    // No trip through the columns menu: the header is there, among the row's numbers.
    const head = within(table()).getByRole('columnheader', { name: /Errors/ });
    // A plain number at the right of its column, as the sessions and users lists write the count: the row's
    // status mark says that it failed, and no red chip says it again. None is the table's dash, not a 0.
    expect(rows().map((r) => cells(r)[5])).toEqual(['2', NONE]);
    const errorCells = rows().map((r) => within(r).getAllByRole('cell')[5]);
    expect(errorCells.map((c) => c.querySelector('.chip'))).toEqual([null, null]);
    expect(errorCells.map((c) => c.classList.contains('r'))).toEqual([true, true]);
    expect(errorCells[1].querySelector('.none')!.textContent).toBe(NONE);
    expect(head.getAttribute('aria-sort')).toBeNull();
    await user.click(within(head).getByRole('button', { name: /Errors/ }));
    await waitFor(() => expect(location.hash).toBe('#/traces?order=-errors'));
    await waitFor(() => expect(asked(calls).at(-1)!.get('order')).toBe('-errors'));
    expect(within(table()).getByRole('columnheader', { name: /Errors/ }).getAttribute('aria-sort')).toBe('descending');
    // The server has one direction for errors: a second press asks nothing new.
    const before = asked(calls).length;
    await user.click(within(table()).getByRole('button', { name: /Errors/ }));
    expect(location.hash).toBe('#/traces?order=-errors');
    expect(asked(calls)).toHaveLength(before);
    // The column can still be hidden, and stays so.
    await user.click(screen.getByRole('button', { name: 'Columns, 3 hidden' }));
    const box = await screen.findByRole('checkbox', { name: 'Errors' }) as HTMLInputElement;
    expect(box.checked).toBe(true);
    await user.click(box);
    await waitFor(() => expect(within(table()).queryByRole('columnheader', { name: /Errors/ })).toBeNull());
  });

  it('a list ordered by errors shows the count it is ordered by, with its header marked', async () => {
    // A saved view or a link orders by errors: the column is there, so the order is on screen.
    const { calls } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?order=-errors' });
    await screen.findByText('invoke_agent support-bot');
    expect(asked(calls).at(-1)!.get('order')).toBe('-errors');
    expect(within(table()).getByRole('columnheader', { name: /Errors/ }).getAttribute('aria-sort')).toBe('descending');
    expect(rows().map((r) => cells(r)[5])).toEqual(['2', NONE]);
    // The rows are not under their days in this order, so each has its date.
    expect(days()).toEqual([]);
    // A phone row holds the count by its name, and the phone's sort row offers the order: the column is not one
    // a phone leaves off.
    const head = within(table()).getByRole('columnheader', { name: /Errors/ });
    expect(head.classList.contains('hide-phone')).toBe(false);
    expect(within(table()).getByRole('columnheader', { name: 'User' }).classList.contains('hide-phone')).toBe(true);
    const cell = within(rows()[0]).getAllByRole('cell')[5];
    expect(cell.classList.contains('dtbl-named')).toBe(true);
  });

  it('the Status is Error filter keeps the server\'s meaning: it asks status:error and shows what answers, recovered rows too', async () => {
    const { calls } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=status%3Aerror' });
    await screen.findByText('invoke_agent support-bot');
    expect(asked(calls).at(-1)!.get('q')).toBe('status:error');
    expect(names()).toEqual(['invoke_agent support-bot']);
    expect(within(rows()[0]).getByRole('img', { name: 'Recovered' })).toBeTruthy();
    // The footer counts the rows, with the range: it never said how many failed.
    expect(screen.getByRole('status').textContent).toBe('1 trace');
    expect(document.querySelector('.lbody-foot .lbody-more')?.textContent).toBe('In the last 24 hours');
  });

  it('writes Started as a time under a row that names the day', async () => {
    const old = summary(3, { name: 'invoke_agent older-run', started_at: '2026-11-23T23:56:10Z' });
    const older = summary(4, { name: 'invoke_agent oldest-run', started_at: '2026-11-20T08:00:00Z' });
    renderWithApp({ routes: [{ method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [T1, T2, old, older] } }) }, viewsRoute()], hash: '#/traces?range=7d' });
    await screen.findByText('invoke_agent support-bot');
    expect(days()).toEqual(['Today, Nov 24', 'Yesterday, Nov 23', 'Nov 20']);
    // One format in the column: the time of day to the second, as the call list writes it, with the whole stamp
    // in its tooltip.
    expect(rows().map((r) => cells(r)[1])).toEqual(['09:40:00', '09:10:00', '23:56:10', '08:00:00']);
    expect(within(rows()[2]).getByText('23:56:10').getAttribute('title')).toBe('Nov 23, 23:56:10 UTC');
    expect(within(rows()[2]).getByText('23:56:10').classList.contains('tl-muted')).toBe(true);
  });

  it('in another order has no day rows, and Started is the date and the time on every row', async () => {
    const old = summary(3, { name: 'invoke_agent older-run', started_at: '2026-11-23T23:56:10Z' });
    renderWithApp({ routes: [{ method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [T2, old, T1] } }) }, viewsRoute()], hash: '#/traces?order=-cost_usd' });
    await screen.findByText('invoke_agent support-bot');
    expect(days()).toEqual([]);
    expect(rows().map((r) => cells(r)[1])).toEqual(['Nov 24, 09:10', 'Nov 23, 23:56', 'Nov 24, 09:40']);
  });

  it('a phone row is two lines: the name with Started, then the measures and the steps', async () => {
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const cellOf = (header: string) => within(rows()[0]).getAllByRole('cell').find((c) => c.querySelector('.dtbl-lbl')?.textContent === header)!;
    expect(cellOf('Started (UTC)').classList.contains('dtbl-aside')).toBe(true); // at the end of the first line
    for (const h of ['Duration', 'Tokens', 'Cost', 'Steps']) expect(cellOf(h).className, h).not.toMatch(/hide-phone|dtbl-aside/);
    expect(cellOf('Steps').classList.contains('dtbl-named')).toBe(true); // "Steps 6"
    // A chip says what it is: no column name before it.
    for (const h of ['Duration', 'Tokens', 'Cost']) expect(cellOf(h).classList.contains('dtbl-named'), h).toBe(false);
    for (const h of ['User', 'Session']) expect(cellOf(h).classList.contains('hide-phone'), h).toBe(true);
    // A failed row's failed step is in the row once, after its name and before the measures: list.css draws it
    // at the start of the second line.
    const why = within(rows()[0]).getByText('execute_tool refund');
    expect(why.classList.contains('tl-why')).toBe(true);
    expect(why.previousElementSibling).toBe(within(rows()[0]).getByRole('link', { name: 'invoke_agent support-bot' }));
    expect(why.compareDocumentPosition(cellOf('Duration')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(rows()[1].querySelector('.tl-why')).toBeNull();
  });

  it('keeps the status, the name and Started beside an open trace', async () => {
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const kept = within(table()).getAllByRole('columnheader').filter((h) => h.hasAttribute('data-keep')).map((h) => h.textContent);
    expect(kept).toEqual(['Status', 'Name', 'Started (UTC)']);
  });

  it('beside an open trace Started gives its room to the name: no unit in its header, no date in its cells', async () => {
    const old = summary(3, { name: 'invoke_agent older-run', started_at: '2026-11-23T23:56:10Z' });
    renderWithApp({
      routes: [{ method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [T2, old, T1] } }) }, viewsRoute()],
      hash: `#/traces?order=-cost_usd&peek=${T1.trace_id}`,
    });
    await screen.findByText('invoke_agent support-bot');
    // The parts marked pk-hide are the ones the layout's styles fold beside a trace: what is left is drawn.
    const drawn = (el: Element) => {
      const copy = el.cloneNode(true) as Element;
      copy.querySelectorAll('.pk-hide').forEach((x) => x.remove());
      return copy.textContent;
    };
    const head = within(table()).getByRole('columnheader', { name: /Started/ });
    expect(head.textContent).toBe('Started (UTC)');
    expect(drawn(head)).toBe('Started');
    // In an order that mixes the days a row has its date; beside a trace it is the time alone, and the tooltip
    // still has the whole stamp with its zone.
    const at = rows().map((r) => r.querySelector('td .dtbl-v .tl-at')!);
    expect(at.map((x) => x.textContent)).toEqual(['Nov 24, 09:10', 'Nov 23, 23:56', 'Nov 24, 09:40']);
    expect(at.map(drawn)).toEqual(['09:10', '23:56', '09:40']);
    expect(at[1].getAttribute('title')).toBe('Nov 23, 23:56:10 UTC');
  });

  it('beside an open trace the name has its column to itself: the failed step is not drawn, and comes back with the full list', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: `#/traces?peek=${T2.trace_id}` });
    await screen.findByText('invoke_agent support-bot');
    // T1 failed in a step: in the narrowed list its row is the mark, the whole name and the time.
    const head = within(rows()[0]).getByRole('rowheader');
    expect(head.querySelector('.tl-why')).toBeNull();
    expect(head.querySelector('.chip')).toBeNull();
    expect(within(head).getByRole('link', { name: 'invoke_agent support-bot' }).getAttribute('title'))
      .toBe('invoke_agent support-bot. Failed step: execute_tool refund'); // the step is in the name's tooltip
    expect(within(rows()[1]).getByRole('link', { name: 'invoke_agent shop-search' }).getAttribute('title')).toBe('invoke_agent shop-search');
    expect(within(rows()[0]).getByRole('img', { name: 'Recovered' })).toBeTruthy(); // the mark still says it
    // Closed, the list is the full one again, with the step after the name.
    await user.click(within(bar()).getByRole('button', { name: 'All traces · Last 24 hours' }));
    await waitFor(() => expect(location.hash).toBe('#/traces'));
    expect(within(within(rows()[0]).getByRole('rowheader')).getByText('execute_tool refund').className).toBe('chip fail sm tl-why');
  });

  it('the row height is the person\'s pick, kept for the next visit', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    expect(table().classList.contains('compact')).toBe(false);
    await user.click(within(bar()).getByRole('button', { name: 'Row height: Comfortable' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Compact' }));
    await waitFor(() => expect(table().classList.contains('compact')).toBe(true));
    expect(within(bar()).getByRole('button', { name: 'Row height: Compact' })).toBeTruthy();
    expect(localStorage.getItem('bobr-density:traces')).toContain('compact');
  });

  it('a trace with no name shows its id, a slow one its duration in red, and one with no user a dash', async () => {
    const slow = summary(7, { name: '', duration_ms: 5000, user_id: undefined, session_id: undefined });
    renderWithApp({ routes: [traces([slow]), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    const [row] = rows();
    expect(within(row).getByRole('link', { name: slow.trace_id }).getAttribute('href')).toBe(`#/traces?peek=${slow.trace_id}`);
    expect(within(row).getByText('5.0 s').className).toBe('chip fail');
    expect(cells(row).slice(7, 9)).toEqual([NONE, NONE]);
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
    // The field shows the search, so no chip says it a second time.
    expect(screen.queryByRole('group', { name: 'Filters' })).toBeNull();
    await user.clear(search());
    await waitFor(() => expect(hashQuery().get('q')).toBeNull());
    await user.type(search(), 'older');
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:older*'));
    await user.clear(search());
    await waitFor(() => expect(hashQuery().get('q')).toBeNull());
  });

  it('typing replaces the address and the commit adds one step, so one Back undoes one search', async () => {
    atEnd();
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?range=7d' });
    await screen.findByText('invoke_agent support-bot');
    const before = history.length;
    // Three pauses while typing: each shows its result, none is a step of the history.
    for (const [part, q] of [['invoke', 'name:invoke*'], ['_agent ', 'name:invoke_agent*'], ['shop', 'name:"invoke_agent shop"*']]) {
      await user.type(search(), part);
      await waitFor(() => expect(hashQuery().get('q')).toBe(q));
      expect(history.length, part).toBe(before);
    }
    await user.keyboard('{Enter}');
    expect(history.length).toBe(before + 1);
    expect(location.hash).toBe('#/traces?q=name%3A%22invoke_agent%20shop%22*&range=7d');
    // Enter again says nothing new.
    await user.keyboard('{Enter}');
    expect(history.length).toBe(before + 1);
    // One Back is the list before the search, not the search half typed.
    history.back();
    await waitFor(() => expect(location.hash).toBe('#/traces?range=7d'));
    await waitFor(() => expect(search().value).toBe(''));
    await waitFor(() => expect(names()).toEqual(['invoke_agent support-bot', 'invoke_agent shop-search']));
  });

  it('leaving the search field commits what was typed, once', async () => {
    atEnd();
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const before = history.length;
    await user.type(search(), 'shop');
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:shop*'));
    expect(history.length).toBe(before);
    await user.tab();
    await waitFor(() => expect(history.length).toBe(before + 1));
    expect(location.hash).toBe('#/traces?q=name%3Ashop*');
    history.back();
    await waitFor(() => expect(location.hash).toBe('#/traces'));
  });

  it('a search beside an open trace keeps the trace open and adds one step; Back from the field undoes it and the trace stays open', async () => {
    atEnd();
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    await user.click(within(table()).getByText('2.4 s'));
    await waitFor(() => expect(location.hash).toBe(`#/traces?peek=${T1.trace_id}`));
    const before = history.length;
    // Typing replaces the address, and the trace stays in it.
    await user.type(search(), 'invoke_agent shop');
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:"invoke_agent shop"*'));
    expect(hashQuery().get('peek')).toBe(T1.trace_id);
    expect(history.length).toBe(before);
    await user.keyboard('{Enter}');
    expect(history.length).toBe(before + 1);
    expect(location.hash).toBe(`#/traces?q=name%3A%22invoke_agent%20shop%22*&peek=${T1.trace_id}`);
    // The trace's row left the list; the trace is still open beside it.
    await waitFor(() => expect(names()).toEqual(['invoke_agent shop-search']));
    expect(screen.getByRole('button', { name: `Copy the trace id ${T1.trace_id}` })).toBeTruthy();
    // Back with the focus still in the field: the address before the search, and nothing after it.
    expect(document.activeElement).toBe(search());
    history.back();
    await waitFor(() => expect(location.hash).toBe(`#/traces?peek=${T1.trace_id}`));
    await waitFor(() => expect(search().value).toBe(''));
    await waitFor(() => expect(names()).toEqual(['invoke_agent support-bot', 'invoke_agent shop-search']));
    // Leaving the field then says nothing new: no step, and Forward is still the search.
    search().blur();
    expect(location.hash).toBe(`#/traces?peek=${T1.trace_id}`);
    expect(history.length).toBe(before + 1);
    history.forward();
    await waitFor(() => expect(location.hash).toBe(`#/traces?q=name%3A%22invoke_agent%20shop%22*&peek=${T1.trace_id}`));
  });

  it('Enter in the empty search beside an open trace changes nothing and adds no step', async () => {
    atEnd();
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: `#/traces?range=7d&peek=${T1.trace_id}&span=s2&tab=output` });
    await screen.findByText('invoke_agent support-bot');
    const [before, here] = [history.length, location.hash];
    await user.click(search());
    await user.keyboard('{Enter}');
    expect(location.hash).toBe(here);
    expect(history.length).toBe(before);
    // Nor does leaving the field, nor Enter on a search that is already the address's.
    await user.tab();
    expect(location.hash).toBe(here);
    window.location.hash = `#/traces?q=name%3Ashop*&peek=${T1.trace_id}`;
    await waitFor(() => expect(search().value).toBe('shop'));
    const settled = history.length;
    await user.click(search());
    await user.keyboard('{Enter}');
    expect(location.hash).toBe(`#/traces?q=name%3Ashop*&peek=${T1.trace_id}`);
    expect(history.length).toBe(settled);
  });

  it('opening a trace adds a step, and moving through the rows does not: one Back leaves the peek', async () => {
    atEnd();
    const { user } = renderWithApp({ routes: [traces([T1, T2, T3].map((t) => ({ ...t }))), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    await user.click(screen.getByRole('button', { name: 'Load 50 more' }));
    await waitFor(() => expect(names()).toHaveLength(3));
    const before = history.length;
    await user.click(within(table()).getByText('2.4 s'));
    await waitFor(() => expect(hashQuery().get('peek')).toBe(T1.trace_id));
    expect(history.length).toBe(before + 1);
    await screen.findByRole('button', { name: 'Next' });
    await user.keyboard('j');
    await waitFor(() => expect(hashQuery().get('peek')).toBe(T2.trace_id));
    await user.keyboard('j');
    await waitFor(() => expect(hashQuery().get('peek')).toBe(T3.trace_id));
    await user.keyboard('k');
    await waitFor(() => expect(hashQuery().get('peek')).toBe(T2.trace_id));
    await user.click(screen.getByRole('button', { name: 'Previous' }));
    await waitFor(() => expect(hashQuery().get('peek')).toBe(T1.trace_id));
    await user.click(screen.getByRole('button', { name: 'Next' }));
    await waitFor(() => expect(hashQuery().get('peek')).toBe(T2.trace_id));
    expect(history.length).toBe(before + 1);
    history.back();
    await waitFor(() => expect(location.hash).toBe('#/traces'));
  });

  it('beside an open trace the toolbar keeps the scope as a select, the search and Add filter, over one line that closes the trace', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: `#/traces?range=7d&peek=${T1.trace_id}` });
    await screen.findByText('invoke_agent support-bot');
    // The layout marks itself, and the toolbar is inside it: the styles hide every part marked pk-hide.
    expect(bar().closest('.peek-layout')!.hasAttribute('data-peek')).toBe(true);
    const line = within(bar()).getByRole('button', { name: 'All traces · Last 7 days' });
    expect(line.classList.contains('tb-sum')).toBe(true);
    // The scope does not go away: beside the trace it is a select, with the switch's name and options.
    expect(within(bar()).queryByRole('group', { name: 'Scope' })).toBeNull();
    expect([...(within(bar()).getByRole('combobox', { name: 'Scope' }) as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(['All', 'Sessions', 'Users']);
    // The columns and the row height are the full list's: they are in the end box, which the styles hide there.
    expect(within(bar()).getByRole('button', { name: 'Columns, 3 hidden' }).closest('.pk-hide')).not.toBeNull();
    expect(search().closest('.pk-hide')).toBeNull(); // the search stays
    // And Add filter, the full list's own button, so a filter can be added with the trace still open: the row
    // does not fold to a Filters button on a wide screen.
    expect(within(bar()).getByRole('button', { name: 'Add filter' }).className).toBe('btn gh');
    expect(within(bar()).queryByRole('button', { name: /^Filters/ })).toBeNull();
    await user.click(line);
    await waitFor(() => expect(location.hash).toBe('#/traces?range=7d'));
  });

  it('the line beside an open trace names the open view and the dates', async () => {
    renderWithApp({
      routes: [traces(), viewsRoute()],
      hash: `#/traces?q=status%3Aerror&order=-errors&since=2026-11-24T10%3A00%3A00Z&until=2026-11-24T11%3A00%3A00Z&view=my-errors&peek=${T1.trace_id}`,
    });
    await screen.findByText('invoke_agent support-bot');
    expect(within(bar()).getByRole('button', { name: 'My errors · Nov 24, 10:00 to 11:00' })).toBeTruthy();
  });

  it('Enter applies the search at once', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=tag%3Abeta' });
    await screen.findByText('invoke_agent support-bot');
    await user.type(search(), 'invoke{Enter}');
    expect(location.hash).toBe('#/traces?q=tag%3Abeta%20name%3Ainvoke*');
  });

  it('a term typed in the search field is the same filter text a built one is, once it is committed', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent shop-search');
    await user.type(search(), 'status:error{Enter}');
    expect(location.hash).toBe('#/traces?q=status%3Aerror');
    await waitFor(() => expect(screen.queryByText('invoke_agent shop-search')).toBeNull());
    await waitFor(() => expect(search().value).toBe('')); // the term is a filter now, not a search
    // Each typed term joins the filter that is there.
    await user.type(search(), '-tag:beta meta.plan:pro{Enter}');
    expect(hashQuery().get('q')).toBe('status:error -tag:beta meta.plan:pro');
  });

  it('keeps every cell of a row on one line with the columns\' own nowrap', async () => {
    atEnd();
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    const row = (await screen.findByText('invoke_agent shop-search')).closest('tr')!;
    // The kit's class for a nowrap column, on every cell: no rule of the screen finds the table by its name.
    expect([...row.children].every((cell) => cell.classList.contains('dtbl-nw'))).toBe(true);
    expect(row.children.length).toBeGreaterThan(8);
  });

  it('has the key menu in the search field: a pick writes a filter key and its colon, and Enter makes the chip', async () => {
    atEnd();
    const { user } = renderWithApp({ routes: [settings(false), traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent shop-search');
    await user.click(within(bar()).getByRole('button', { name: 'Filter by a field' }));
    const menu = screen.getByRole('menu', { name: 'Filter by a field' });
    // The keys Add filter offers, in its order, each in words with what it writes; the keys that are only typed
    // (type, a metadata key) are in the help, and the text keys follow where the project searches text.
    expect(within(menu).getAllByRole('menuitem').map((r) => r.textContent)).toEqual([
      'Statusstatus:', 'Costcost:', 'Durationduration:', 'Tokenstokens:', 'Tooltool:', 'Useruser:', 'Sessionsession:', 'Tagtag:',
      'Environmentenvironment:', 'Namename:', 'Operationoperation:', 'Modelmodel:', 'Agentagent:', 'Stepstep:', 'Failed stepfailed:',
      'Stepssteps:', 'Callscalls:', 'Tenanttenant:', 'Releaserelease:', 'Trace idtrace_id:', 'Sensitivesensitive:',
    ]);
    await user.click(within(menu).getByRole('menuitem', { name: /^Status/ }));
    expect(search().value).toBe('status:');
    expect(document.activeElement).toBe(search());
    // The key and its colon are half a term: a pause applies nothing.
    await new Promise((r) => setTimeout(r, 450));
    expect(location.hash).toBe('#/traces');
    await user.type(search(), 'error{Enter}');
    expect(hashQuery().get('q')).toBe('status:error');
    expect(search().value).toBe('');
  });

  it('refuses a key left with its colon and no value: said under the field, nothing applied, nothing written to the address', async () => {
    atEnd();
    const { user, calls } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent shop-search');
    const listed = () => calls.filter((c) => c.path === '/admin/v1/traces').length;
    const asked = listed();
    const steps = history.length;
    const unchanged = () => {
      expect(location.hash).toBe('#/traces');
      expect(history.length).toBe(steps);
      expect(listed()).toBe(asked);
      expect(screen.queryByText('No traces match')).toBeNull();
      expect(screen.queryByRole('button', { name: /^Remove filter/ })).toBeNull();
    };
    const pickKey = async (name: RegExp) => {
      await user.click(within(bar()).getByRole('button', { name: 'Filter by a field' }));
      await user.click(within(screen.getByRole('menu', { name: 'Filter by a field' })).getByRole('menuitem', { name }));
    };
    // Picked from the key menu, then Enter.
    await pickKey(/^Status/);
    expect(search().value).toBe('status:');
    await user.keyboard('{Enter}');
    expect((await screen.findByRole('alert')).textContent).toBe('Status needs a value.');
    expect(search().getAttribute('aria-invalid')).toBe('true');
    expect(search().value).toBe('status:');
    unchanged();
    // Typing takes the line away; leaving the field with the key alone says it again.
    await user.clear(search());
    expect(screen.queryByRole('alert')).toBeNull();
    await pickKey(/^Tool/);
    await user.tab();
    expect((await screen.findByRole('alert')).textContent).toBe('Tool needs a value.');
    expect(search().value).toBe('tool:');
    unchanged();
    // A key that is only typed, the server's short key, a metadata key and a key to leave out: the same.
    for (const [typed, says] of [['type:', 'Step type needs a value.'], ['env:', 'Environment needs a value.'], ['meta.plan:', 'meta.plan needs a value.'],
      ['-user:', 'User needs a value.'], ['refund status:', 'Status needs a value.']]) {
      await user.click(search());
      await user.clear(search());
      await user.type(search(), `${typed}{Enter}`);
      expect((await screen.findByRole('alert')).textContent).toBe(says);
      expect(search().value).toBe(typed);
      unchanged();
    }
    // With its value the term is a filter like any other.
    await user.clear(search());
    await user.type(search(), 'status:error{Enter}');
    expect(hashQuery().get('q')).toBe('status:error');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(search().value).toBe('');
  });

  it('a term half typed waits for Enter: a pause neither filters by it nor takes it out of the field', async () => {
    atEnd();
    const { user, calls } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent shop-search');
    const before = history.length;
    const sent = asked(calls).length;
    // A pause on the key and its colon, then on the first letter of the value: longer than the pause that
    // applies a plain search.
    for (const [part, typed] of [['status:', 'status:'], ['e', 'status:e']]) {
      await user.type(search(), part);
      await new Promise((r) => setTimeout(r, 450));
      expect(location.hash, typed).toBe('#/traces');
      expect(search().value).toBe(typed);
    }
    expect(history.length).toBe(before);
    expect(asked(calls)).toHaveLength(sent);
    expect(screen.queryByRole('alert')).toBeNull();
    // The rest of the word finishes the one term.
    await user.type(search(), 'rror');
    await new Promise((r) => setTimeout(r, 450));
    expect(location.hash).toBe('#/traces');
    expect(search().value).toBe('status:error');
    await user.keyboard('{Enter}');
    expect(location.hash).toBe('#/traces?q=status%3Aerror');
    expect(history.length).toBe(before + 1);
    await waitFor(() => expect(search().value).toBe(''));
    await waitFor(() => expect(names()).toEqual(['invoke_agent support-bot']));
  });

  it('a term typed after a search waits too, and leaving the field commits both', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent shop-search');
    await user.type(search(), 'invoke');
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:invoke*'));
    await user.type(search(), ' status:err');
    await new Promise((r) => setTimeout(r, 450));
    expect(hashQuery().get('q')).toBe('name:invoke*');
    expect(search().value).toBe('invoke status:err');
    await user.type(search(), 'or');
    await user.tab();
    await waitFor(() => expect(hashQuery().get('q')).toBe('status:error name:invoke*'));
    await waitFor(() => expect(search().value).toBe('invoke'));
  });

  it('a name with a colon in it is searched as a name: its first word is no key of the filter', async () => {
    const chat = summary(4, { name: 'chat:completion', started_at: '2026-11-24T09:50:00Z' });
    const { user, calls } = renderWithApp({ routes: [traces([chat, T2]), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent shop-search');
    await user.type(search(), 'chat:comp');
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:chat:comp*'));
    await waitFor(() => expect(asked(calls).at(-1)!.get('q')).toBe('name:chat:comp*'));
    await waitFor(() => expect(names()).toEqual(['chat:completion']));
    expect(search().value).toBe('chat:comp'); // it stays in the field
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByRole('group', { name: 'Filters' })).toBeNull();
  });

  it('Add filter writes the same text', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent shop-search');
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const pop = await screen.findByRole('dialog', { name: 'Add filter' });
    expect((within(pop).getByRole('combobox', { name: 'Field' }) as HTMLSelectElement).value).toBe('status'); // the first field
    // The fields read as words, and the panel starts on the failed traces: one press adds that filter.
    expect(within(within(pop).getByRole('combobox', { name: 'Field' })).getAllByRole('option').slice(0, 4).map((o) => o.textContent)).toEqual(['Status', 'Cost', 'Duration', 'Tokens']);
    expect((within(pop).getByRole('combobox', { name: 'Value' }) as HTMLSelectElement).value).toBe('error');
    expect(within(within(pop).getByRole('combobox', { name: 'Value' })).getAllByRole('option').map((o) => o.textContent)).toEqual(['Success', 'Error']);
    await user.click(within(pop).getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(location.hash).toBe('#/traces?q=status%3Aerror'));
    await waitFor(() => expect(names()).toEqual(['invoke_agent support-bot']));
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: Status is Error' })).toBeTruthy();

    // A number key, in the demo's words: the fixture reads what the builder offers.
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const again = await screen.findByRole('dialog', { name: 'Add filter' });
    await user.selectOptions(within(again).getByRole('combobox', { name: 'Field' }), 'cost');
    await user.type(within(again).getByRole('textbox', { name: 'Value' }), '0.1');
    await user.click(within(again).getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(hashQuery().get('q')).toBe('status:error cost:>0.1'));
    // The chip writes the value as the Cost column does.
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: Cost > $0.10' })).toBeTruthy();
    expect(await screen.findByText('No traces match')).toBeTruthy();
  });

  it('a chip writes a duration as the column does, and one typed with no number as typed', async () => {
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=duration%3A%3E%3D3000%20failed%3Arefund' });
    const chips = await screen.findByRole('group', { name: 'Filters' });
    expect(within(chips).getByRole('button', { name: 'Remove filter: Duration ≥ 3.0\u00a0s' })).toBeTruthy();
    expect(within(chips).getByRole('button', { name: 'Remove filter: Failed step is refund' })).toBeTruthy();
  });

  it('the search term is in the field and not among the chips, and Clear all leaves it', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=status%3Aerror%20name%3Ainvoke*%20tag%3Abeta' });
    await screen.findByText('invoke_agent support-bot');
    expect(search().value).toBe('invoke');
    const chips = screen.getByRole('group', { name: 'Filters' });
    expect(within(chips).getAllByRole('button', { name: /^Remove filter/ }).map((b) => b.getAttribute('aria-label')))
      .toEqual(['Remove filter: Status is Error', 'Remove filter: Tag is beta']);
    await user.click(within(chips).getByRole('button', { name: 'Clear all' }));
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:invoke*'));
    expect(search().value).toBe('invoke');
  });

  it('a second term of the search\'s shape is a chip: the field shows one term, and every other one can be seen and removed', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=name%3Ainvoke*%20name%3Azzz*%20tag%3Abeta' });
    expect(await screen.findByText('No traces match')).toBeTruthy();
    expect(search().value).toBe('invoke');
    const chips = screen.getByRole('group', { name: 'Filters' });
    expect(within(chips).getAllByRole('button', { name: /^Remove filter/ }).map((b) => b.getAttribute('aria-label')))
      .toEqual(['Remove filter: Name starts with zzz', 'Remove filter: Tag is beta']);
    // Clear all takes it out with the other chips, and leaves the field's own term.
    await user.click(within(chips).getByRole('button', { name: 'Clear all' }));
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:invoke*'));
    expect(search().value).toBe('invoke');
    await waitFor(() => expect(names()).toEqual(['invoke_agent support-bot', 'invoke_agent shop-search']));
  });

  it('removing the chip of a second search-shaped term leaves the field\'s term', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=name%3Ainvoke*%20name%3Azzz*' });
    expect(await screen.findByText('No traces match')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Remove filter: Name starts with zzz' }));
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:invoke*'));
    expect(screen.queryByRole('group', { name: 'Filters' })).toBeNull();
  });

  it('explains the typed filters, and names the keys that are only typed', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    await user.click(within(bar()).getByRole('button', { name: 'Search help' }));
    const help = await screen.findByRole('dialog', { name: 'Search help' });
    expect(help.querySelector('.srch-gram')).toBeTruthy(); // key:value, -key:value, key:val*
    const more = help.querySelector('.srch-more')!;
    expect([...more.querySelectorAll('code')].map((c) => c.textContent)).toEqual(['type:tool', 'meta.plan:pro']);
  });

  it('holds one small control in the search field, the key menu: a plain word searches the name, a text search is a key', async () => {
    const { user } = renderWithApp({ routes: [settings(true), traces(), viewsRoute()], hash: '#/traces?q=status%3Aerror%20name%3Ainvoke*' });
    await screen.findByText('invoke_agent support-bot');
    // No picker of what the text searches: the plain words are the name's start.
    expect(screen.queryByRole('combobox', { name: 'Search in' })).toBeNull();
    expect(bar().querySelector('.srch-field')).toBeNull();
    expect(within(bar()).getAllByRole('button', { name: 'Filter by a field' })).toHaveLength(1);
    expect(search().value).toBe('invoke');
    await user.clear(search());
    await waitFor(() => expect(hashQuery().get('q')).toBe('status:error'));
    // What the picker did, the key menu does: Input writes its key, and the value typed after it is the filter.
    await user.click(within(bar()).getByRole('button', { name: 'Filter by a field' }));
    await user.click(await within(screen.getByRole('menu', { name: 'Filter by a field' })).findByRole('menuitem', { name: /^Input/ }));
    expect(search().value).toBe('input:');
    await user.type(search(), 'refund{Enter}');
    expect(hashQuery().get('q')).toBe('status:error input:refund');
    expect(search().value).toBe('');
    expect(within(screen.getByRole('group', { name: 'Filters' })).getAllByRole('button', { name: /^Remove filter/ }).map((b) => b.getAttribute('aria-label')))
      .toEqual(['Remove filter: Status is Error', 'Remove filter: Input is refund']);
  });

  it('reads the drill-through link and shows its dates as the range', async () => {
    const { calls } = renderWithApp({
      routes: [traces(), viewsRoute()],
      hash: '#/traces?q=status%3Aerror&since=2026-11-24T10%3A00%3A00Z&until=2026-11-24T11%3A00%3A00Z',
    });
    await screen.findByText('invoke_agent support-bot');
    const q = asked(calls)[0];
    expect([q.get('q'), q.get('since'), q.get('until'), q.get('limit')]).toEqual(['status:error', '2026-11-24T10:00:00Z', '2026-11-24T11:00:00Z', '50']);
    // The closed chip has the dates whole, in their short form; its name and its tooltip have the long one.
    const chip = screen.getByRole('button', { name: 'Time range: Nov 24, 10:00 - Nov 24, 11:00 UTC' });
    expect(chip.querySelector('.pick-v.whole')?.textContent).toBe('Nov 24, 10:00 to 11:00');
    expect(chip.getAttribute('title')).toBe('Nov 24, 10:00 - Nov 24, 11:00 UTC');
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: Status is Error' })).toBeTruthy();
  });

  it('a range pick keeps the order and the filter', async () => {
    const { user } = renderWithApp({
      routes: [traces(), viewsRoute()], hash: '#/traces?q=tag%3Abeta&since=2026-11-24T10%3A00%3A00Z&order=-cost_usd',
    });
    await screen.findByText('invoke_agent support-bot');
    await user.click(screen.getByRole('button', { name: 'Time range: Since Nov 24, 10:00 UTC' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last 30 days' }));
    await waitFor(() => expect(location.hash).toBe('#/traces?q=tag%3Abeta&order=-cost_usd&range=30d'));
    expect(within(table()).getByRole('columnheader', { name: /Cost/ }).getAttribute('aria-sort')).toBe('descending');
  });

  it('takes a custom range from the range chip: From and To, in UTC, become the dates of the address', async () => {
    const { user, calls } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?range=7d&q=status%3Aerror' });
    await screen.findByText('invoke_agent support-bot');
    await user.click(screen.getByRole('button', { name: 'Time range: Last 7 days' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Custom range' }));
    fireEvent.change(screen.getByLabelText('From'), { target: { value: '2026-11-24T10:00' } });
    fireEvent.change(screen.getByLabelText('To'), { target: { value: '2026-11-24T11:00' } });
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    // The dates replace the range and keep the filter.
    await waitFor(() => expect(location.hash).toBe('#/traces?q=status%3Aerror&since=2026-11-24T10%3A00%3A00Z&until=2026-11-24T11%3A00%3A00Z'));
    await waitFor(() => expect(asked(calls).at(-1)!.get('since')).toBe('2026-11-24T10:00:00Z'));
    expect(asked(calls).at(-1)!.get('until')).toBe('2026-11-24T11:00:00Z');
    expect(await screen.findByRole('button', { name: 'Time range: Nov 24, 10:00 - Nov 24, 11:00 UTC' })).toBeTruthy();
  });

  it('picking a range drops the dates, and a header press changes the order', async () => {
    const { user, calls } = renderWithApp({
      routes: [traces(), viewsRoute()], hash: '#/traces?since=2026-11-24T10%3A00%3A00Z&until=2026-11-24T11%3A00%3A00Z',
    });
    await screen.findByText('invoke_agent support-bot');
    await user.click(screen.getByRole('button', { name: 'Time range: Nov 24, 10:00 - Nov 24, 11:00 UTC' }));
    // The dates are one more option, the picked one.
    expect((await screen.findByRole('menuitemradio', { name: 'Nov 24, 10:00 - Nov 24, 11:00 UTC' })).getAttribute('aria-checked')).toBe('true');
    expect(screen.getAllByRole('menuitemradio').map((o) => o.textContent)).toEqual(
      ['Last hour', 'Last 24 hours', 'Last 7 days', 'Last 30 days', 'All time', 'Nov 24, 10:00 - Nov 24, 11:00 UTC']);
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
    // One press on Started from another order is newest first, the default; the next is oldest first.
    await user.click(within(table()).getByRole('button', { name: /Started/ }));
    await waitFor(() => expect(hashQuery().get('order')).toBeNull());
    expect(within(table()).getByRole('columnheader', { name: /Started/ }).getAttribute('aria-sort')).toBe('descending');
    await user.click(within(table()).getByRole('button', { name: /Started/ }));
    await waitFor(() => expect(hashQuery().get('order')).toBe('started_at'));
    expect(within(table()).getByRole('columnheader', { name: /Started/ }).getAttribute('aria-sort')).toBe('ascending');
    await user.click(within(table()).getByRole('button', { name: /Started/ }));
    await waitFor(() => expect(hashQuery().get('order')).toBeNull());
    expect(hashQuery().get('range')).toBe('7d');
    expect(asked(calls).at(-1)!.get('limit')).toBe('50');
  });

  it('all time is a range of the chip: it asks for no start, and the footer counts every trace', async () => {
    const { user, calls } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    await user.click(screen.getByRole('button', { name: 'Time range: Last 24 hours' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'All time' }));
    await waitFor(() => expect(location.hash).toBe('#/traces?range=all'));
    await waitFor(() => expect(asked(calls).at(-1)!.has('since')).toBe(false));
    expect(asked(calls).at(-1)!.has('until')).toBe(false);
    expect(await screen.findByRole('button', { name: 'Time range: All time' })).toBeTruthy();
    expect(document.querySelector('.lbody-foot [role="status"]')?.textContent).toBe('2 traces');
    expect(document.querySelector('.lbody-foot .lbody-more')?.textContent).toBeUndefined();                                // all time has no range to say
    // The default is the last 24 hours, written as nothing.
    await user.click(screen.getByRole('button', { name: 'Time range: All time' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last 24 hours' }));
    await waitFor(() => expect(location.hash).toBe('#/traces'));
  });

  it('the footer names the dates of a custom range', async () => {
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?since=2026-11-21T00%3A00%3A00Z&until=2026-11-28T00%3A00%3A00Z' });
    await screen.findByText('invoke_agent support-bot');
    expect(document.querySelector('.lbody-foot [role="status"]')?.textContent).toBe('2 traces');
    expect(document.querySelector('.lbody-foot .lbody-more')?.textContent).toBe('From Nov 21 to 27');
  });

  it('how the open trace draws its steps is in the address: it stays through the rows and a reload, and leaves with the trace', async () => {
    const { user } = renderWithApp({ routes: [...demoFixtures, viewsRoute()], hash: '#/traces?range=30d' });
    const first = (await screen.findAllByRole('link', { name: 'invoke_agent support-bot' }))[0];
    await user.click(first);
    // Not the peek by its role alone: the shell's sidebar is a complementary landmark too.
    const way = (name: string) => within(screen.getByRole('group', { name: 'View' })).getByRole('button', { name });
    await screen.findByRole('group', { name: 'View' });
    await user.click(way('Timeline'));
    await waitFor(() => expect(hashQuery().get('layout')).toBe('timeline'));
    // The saved view's name is another key: the trace's own page calls the same thing view=.
    expect(hashQuery().get('view')).toBeNull();
    // The next row keeps it, as a person set it.
    const opened = hashQuery().get('peek');
    await user.keyboard('j');
    await waitFor(() => expect(hashQuery().get('peek')).not.toBe(opened));
    expect(hashQuery().get('layout')).toBe('timeline');
    await waitFor(() => expect(way('Timeline').getAttribute('aria-pressed')).toBe('true'));
    // The tree is the default, written as nothing.
    await user.click(way('Tree'));
    await waitFor(() => expect(hashQuery().has('layout')).toBe(false));
    await user.click(way('Timeline'));
    await waitFor(() => expect(hashQuery().get('layout')).toBe('timeline'));
    // Closing the trace leaves the list's own address.
    await user.keyboard('{Escape}');
    await waitFor(() => expect(location.hash).toBe('#/traces?range=30d'));
  });

  it('a link with the graph opens the trace on its graph, and a run of the graph opens the tree at that step', async () => {
    const { user } = renderWithApp({ routes: [...demoFixtures, viewsRoute()], hash: `#/traces?range=30d&peek=${AGENT}&layout=graph` });
    const graph = await screen.findByRole('group', { name: 'Agent graph' });
    expect(within(screen.getByRole('group', { name: 'View' })).getByRole('button', { name: 'Graph' }).getAttribute('aria-pressed')).toBe('true');
    await user.click(within(graph).getByRole('button', { name: /^execute_tool refund,/ }));
    await user.click(await screen.findByRole('button', { name: /^Run 1 · / }));
    await waitFor(() => expect(hashQuery().has('layout')).toBe(false));
    expect(hashQuery().get('span')).toBeTruthy();
    expect(await screen.findByRole('list', { name: 'Steps' })).toBeTruthy();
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

  it('on a phone the toolbar is the search and Filters, and the switch to sessions and users is in the Filters sheet, as on Calls', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=status%3Aerror' });
      await screen.findByText('invoke_agent support-bot');
      // The row is the search and Filters: the switch takes no line of the page.
      await waitFor(() => expect([...bar().children].slice(0, 2).map((c) => (c as HTMLElement).dataset.slot ?? c.className)).toEqual(['search', 'btn out tb-f']));
      // Every trace is the scope a list starts on, so it is no filter: the count is the one chip's.
      await user.click(within(bar()).getByRole('button', { name: 'Filters, 1 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      expect([...sheet.querySelectorAll('.tbs-l')].map((l) => l.textContent).slice(0, 4)).toEqual(['View', 'Time range', 'Show', 'Filters']);
      await user.click(within(within(sheet).getByRole('group', { name: 'Scope' })).getByRole('button', { name: 'Sessions' }));
      expect(location.hash).toBe('#/traces/sessions');
    } finally {
      vi.unstubAllGlobals();
    }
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
    await user.click(screen.getByRole('button', { name: 'Columns, 3 hidden' })); // Calls, Tags and Environment start hidden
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
    expect(screen.getByRole('button', { name: 'Columns, 4 hidden' })).toBeTruthy();
  });

  it('a refused filter keeps the rows, shows the server\'s message and offers no Load more', async () => {
    const { calls, user } = renderWithApp({ routes: [traces([T1, T2, T3]), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    expect(screen.getByRole('button', { name: 'Load 50 more' })).toBeTruthy();
    // A key the page knows and this server does not read: the term is sent, and refused.
    await user.type(search(), 'type:tool{Enter}');
    expect((await screen.findByRole('alert')).textContent).toMatch(/^unknown key "type": the keys are name, user, session/);
    expect(search().getAttribute('aria-invalid')).toBe('true');
    expect(names()).toEqual(['invoke_agent support-bot', 'invoke_agent shop-search']); // the rows stay
    expect(screen.queryByRole('button', { name: 'Load 50 more' })).toBeNull();
    expect(asked(calls).some((q) => q.get('cursor'))).toBe(false);
    // The refused term is a chip: removing it is the way back.
    await user.click(screen.getByRole('button', { name: 'Remove filter: Step type is tool' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(location.hash).toBe('#/traces');
    expect(await screen.findByRole('button', { name: 'Load 50 more' })).toBeTruthy();
  });

  // off answers a text term as a project with full-text search off does.
  const message = 'full-text search is off for project demo: turn on observability.traces.search_text';
  const off: FixtureRoute = {
    method: 'GET', path: '/admin/v1/traces',
    reply: (req) => (/(^| )(text|input|output):/.test(req.query.get('q') ?? '')
      ? { status: 400, body: { error: { code: 'invalid', message } } }
      : { body: { traces: [T1, T2] } }),
  };

  it('offers the text searches only where the project keeps full-text search', async () => {
    // The key menu's last rows: the three text keys follow the keys Add filter offers.
    const last = async (user: ReturnType<typeof renderWithApp>['user']) => {
      if (!screen.queryByRole('menu', { name: 'Filter by a field' })) await user.click(within(bar()).getByRole('button', { name: 'Filter by a field' }));
      return within(screen.getByRole('menu', { name: 'Filter by a field' })).getAllByRole('menuitem').map((r) => r.textContent).slice(-4);
    };
    const without = renderWithApp({ routes: [settings(false), off, viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    expect(await last(without.user)).toEqual(['Tenanttenant:', 'Releaserelease:', 'Trace idtrace_id:', 'Sensitivesensitive:']);
    cleanup();

    const withText = renderWithApp({ routes: [settings(true), traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    await waitFor(async () => expect(await last(withText.user)).toEqual(['Sensitivesensitive:', 'Texttext:', 'Inputinput:', 'Outputoutput:']));
  });

  it('a text term typed while full-text search is off says where to turn it on, and shows no rows of the filter before', async () => {
    const { user } = renderWithApp({ routes: [settings(false), off, viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    await user.type(search(), 'text:refund{Enter}'); // a typed term is a filter once it is committed
    await waitFor(() => expect(hashQuery().get('q')).toBe('text:refund'));
    expect((await screen.findByRole('alert')).textContent).toBe(TEXT_OFF);
    expect(screen.queryByText(/observability\.traces/)).toBeNull(); // not the setting's path
    // The rows on screen were the answer to another filter: they go.
    expect(screen.queryByRole('table', { name: 'Traces' })).toBeNull();
    expect(screen.queryByText('invoke_agent support-bot')).toBeNull();
    // The term is a chip in words, the field says what is wrong with it, and the way back is there.
    expect(screen.getByRole('button', { name: 'Remove filter: Text is refund' })).toBeTruthy();
    expect(search().value).toBe('');
    expect(search().getAttribute('aria-invalid')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(location.hash).toBe('#/traces'));
    expect(await screen.findByText('invoke_agent support-bot')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('says the same when the settings could not be read and the server refuses the text term', async () => {
    const denied: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/settings/project', reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'no' } } }) };
    const { user } = renderWithApp({ routes: [denied, off, viewsRoute()], hash: '#/traces?q=output%3Ashipped' });
    expect((await screen.findByRole('alert')).textContent).toBe(TEXT_OFF);
    // Not known to be off, so the key menu still offers the text keys, and the term is a chip in words.
    expect(screen.getByRole('button', { name: 'Remove filter: Output is shipped' })).toBeTruthy();
    await user.click(within(bar()).getByRole('button', { name: 'Filter by a field' }));
    expect(within(screen.getByRole('menu', { name: 'Filter by a field' })).getByRole('menuitem', { name: /^Output/ }).textContent).toBe('Outputoutput:');
  });

  it('load more pages with the cursor', async () => {
    const { calls, user } = renderWithApp({ routes: [traces([T1, T2, T3]), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    expect(names()).toHaveLength(2);
    await user.click(screen.getByRole('button', { name: 'Load 50 more' }));
    await waitFor(() => expect(names()).toEqual(['invoke_agent support-bot', 'invoke_agent shop-search', 'invoke_agent older-run']));
    const more = asked(calls).at(-1)!;
    expect([more.get('cursor'), more.get('limit')]).toEqual(['2', '50']);
    expect(asked(calls)[0].get('cursor')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Load 50 more' })).toBeNull();
  });

  it('counts the rows it has loaded, as the API gives no total', async () => {
    const { user } = renderWithApp({ routes: [traces([T1, T2, T3]), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    const said = () => document.querySelector('.lbody-foot [role="status"]')?.textContent;
    // While pages are left the kit counts what is loaded, the range is after it, and the button names the page.
    expect(said()).toBe('2 loaded');
    expect(document.querySelector('.lbody-foot .lbody-more')?.textContent).toBe('In the last 24 hours');
    await user.click(screen.getByRole('button', { name: 'Load 50 more' }));
    // That was the last page: the rows are all of them, and the range is still said beside them.
    await waitFor(() => expect(said()).toBe('3 traces'));
    expect(document.querySelector('.lbody-foot .lbody-more')?.textContent).toBe('In the last 24 hours');
  });

  it('says in its footer the keys that move through the list, once a trace of it is open', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const keys = () => [...document.querySelectorAll('.lbody-foot .lkeys kbd')].map((k) => k.textContent);
    expect(keys()).toEqual([]);
    await user.click(within(rows()[0]).getAllByRole('cell').at(-1)!);
    await waitFor(() => expect(keys()).toEqual(['K', 'J']));
    // The narrow list has room for the count and the keys alone: the line over it says the range.
    expect(document.querySelector('.lbody-foot .lbody-more')?.textContent).toBe('KJprevious and next');
    expect(screen.getByRole('button', { name: 'All traces · Last 24 hours' })).toBeTruthy();
  });

  it('after the last page, loaded by keyboard, the focus is on the first new row and not lost', async () => {
    const { user } = renderWithApp({ routes: [traces([T1, T2, T3]), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    screen.getByRole('button', { name: 'Load 50 more' }).focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(names()).toHaveLength(3));
    await waitFor(() => expect(document.activeElement).toBe(rows()[2]));
  });

  it('draws skeleton rows while the first page loads', async () => {
    let answer: (() => void) | undefined;
    const slow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/traces',
      reply: () => new Promise((resolve) => {
        answer = () => resolve({ body: { traces: [T1, T2] } });
      }),
    };
    renderWithApp({ routes: [slow, viewsRoute()], hash: '#/traces' });
    const loading = await screen.findByRole('status', { name: 'Loading traces' });
    expect(loading.querySelectorAll('.lbody-skr').length).toBeGreaterThan(3);
    expect(screen.queryByRole('table', { name: 'Traces' })).toBeNull();
    // The skeleton is drawn before the request leaves: the answer is held from when it has.
    await waitFor(() => expect(answer).toBeDefined());
    answer!();
    expect(await screen.findByText('invoke_agent support-bot')).toBeTruthy();
    expect(screen.queryByRole('status', { name: 'Loading traces' })).toBeNull();
  });

  it('says what went wrong when the list does not load, and tries again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/traces',
      reply: () => (fail ? { status: 503, body: { error: { code: 'unavailable', message: 'The trace store is not reachable.' } } } : { body: { traces: [T1, T2] } }),
    };
    const { user } = renderWithApp({ routes: [flaky, viewsRoute()], hash: '#/traces' });
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Traces did not load');
    expect(alert.textContent).toContain('The trace store is not reachable.');
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('invoke_agent support-bot')).toBeTruthy();
  });

  it('a new filter whose first page fails takes the rows of the filter before away: the error stands in the list\'s place', async () => {
    let fail = false;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/traces',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'The trace store is not reachable.' } } } : { body: { traces: [T1, T2] } }),
    };
    const { user } = renderWithApp({ routes: [flaky, viewsRoute()], hash: `#/traces?peek=${T1.trace_id}` });
    await screen.findByText('invoke_agent support-bot');
    expect(await screen.findByRole('button', { name: 'Next' })).toBeTruthy();
    fail = true;
    // Another range: the rows on screen answered the last 24 hours, not this.
    window.location.hash = `#/traces?range=1h&peek=${T1.trace_id}`;
    const alert = (await screen.findByText('Traces did not load')).closest<HTMLElement>('[role="alert"]')!;
    expect(alert.textContent).toContain('The trace store is not reachable.');
    expect(screen.queryByRole('table', { name: 'Traces' })).toBeNull();
    expect(screen.queryByText('invoke_agent shop-search')).toBeNull();
    // No footer that counts rows as if a later page had failed, and the open trace has no neighbours to walk.
    expect(document.querySelector('.lbody-foot')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Next' })).toBeNull();
    fail = false;
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('invoke_agent shop-search')).toBeTruthy();
  });

  it('a later page that fails keeps the rows, and says so in the footer with Try again', async () => {
    let fail = true;
    const paged: FixtureRoute = {
      method: 'GET', path: '/admin/v1/traces',
      reply: (req) => {
        if (req.query.get('cursor') !== '2') return { body: { traces: [T1, T2], next_cursor: '2' } };
        return fail ? { status: 500, body: { error: { code: 'internal', message: 'The trace store is not reachable.' } } } : { body: { traces: [T3] } };
      },
    };
    const { user } = renderWithApp({ routes: [paged, viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    await user.click(screen.getByRole('button', { name: 'Load 50 more' }));
    const foot = await waitFor(() => {
      const f = document.querySelector<HTMLElement>('.lbody-foot [role="alert"]');
      expect(f).toBeTruthy();
      return f!;
    });
    expect(foot.textContent).toBe('The trace store is not reachable.');
    expect(names()).toEqual(['invoke_agent support-bot', 'invoke_agent shop-search']);
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('invoke_agent older-run')).toBeTruthy();
    expect(names()).toHaveLength(3);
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
      await user.click(screen.getByRole('button', { name: 'Load 50 more' }));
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
    expect(screen.getByRole('button', { name: 'Time range: Until Nov 24, 11:00 UTC' }).querySelector('.pick-v')?.textContent).toBe('Until Nov 24, 11:00');
    expect(screen.queryByText(/NaN|undefined/)).toBeNull();
    cleanup();

    const none = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?since=foo' });
    await screen.findByRole('table', { name: 'Traces' });
    expect(Date.parse(asked(none.calls)[0].get('since')!)).toBe(NOW.getTime() - 24 * HOUR);
    // With no date it can read, the range chip has no dates to offer: only the five ranges.
    await none.user.click(screen.getByRole('button', { name: 'Time range: Last 24 hours' }));
    expect((await screen.findAllByRole('menuitemradio')).map((o) => o.textContent)).toEqual(['Last hour', 'Last 24 hours', 'Last 7 days', 'Last 30 days', 'All time']);
  });

  it('says when there are no traces yet, with the way to the first one', async () => {
    renderWithApp({ routes: [traces([]), viewsRoute()], hash: '#/traces' });
    const title = await screen.findByText('No traces yet');
    const empty = title.closest('.empty')!;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy(); // an icon
    expect(empty.querySelector('.empty-b')?.textContent).toBe('Traces show here once a call goes through the gateway.');
    // One action, the way to the first call, and the written quickstart quiet beside it, which leaves the app.
    const actions = [...empty.querySelectorAll('.empty-a > *')];
    expect(actions.map((a) => [a.textContent, a.getAttribute('href'), a.classList.contains('pri'), a.getAttribute('target')])).toEqual([
      ['Send a call', '#/quickstart', true, null],
      ['Read the quickstart', 'https://github.com/Ken-Technology/bobr/blob/main/docs/quickstart.md', false, '_blank'],
    ]);
    // The empty list offers it, so the header does not offer it a second time.
    expect(screen.getAllByRole('link', { name: 'Send a call' })).toHaveLength(1);
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
    expect(screen.queryByRole('table', { name: 'Traces' })).toBeNull();
  });

  it('a range with no trace in a project that has traces says so, offers the last 30 days and keeps the header\'s button', async () => {
    // Both traces started four days ago: none in the last hour, both in the last 30 days.
    const old = [summary(4, { name: 'invoke_agent old-run', started_at: '2026-11-20T08:00:00Z' }), summary(5, { started_at: '2026-11-20T07:00:00Z' })];
    const { user, calls } = renderWithApp({ routes: [ranged(old), viewsRoute()], hash: '#/traces?range=1h' });
    const title = await screen.findByText('No traces in this range');
    const empty = title.closest('.empty')!;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('No trace started in the last hour.');
    expect(screen.queryByText('No traces yet')).toBeNull();
    // The project has traces, so the header keeps its button, and the state has one way on.
    expect(screen.getByRole('link', { name: 'Send a call' }).closest('.hdr-bar .acts')).toBeTruthy();
    expect([...empty.querySelectorAll('.empty-a > *')].map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['Show the last 30 days', '#/traces?range=30d']]);
    // It asked once whether the project has any trace: one row, no start.
    const probe = asked(calls).filter((q) => q.get('limit') === '1');
    expect(probe.map((q) => [q.get('since'), q.get('until'), q.get('q')])).toEqual([[null, null, null]]);
    await user.click(screen.getByRole('link', { name: 'Show the last 30 days' }));
    expect(await screen.findByText('invoke_agent old-run')).toBeTruthy();
  });

  it('dates with no trace are a narrowed list too, and from 30 days or dates the way on is all time', async () => {
    const old = [summary(4, { name: 'invoke_agent old-run', started_at: '2026-09-01T08:00:00Z' })];
    const { user } = renderWithApp({ routes: [ranged(old), viewsRoute()], hash: '#/traces?since=2030-01-01T00%3A00%3A00Z' });
    expect(await screen.findByText('No traces in this range')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Send a call' })).toBeTruthy();
    await user.click(screen.getByRole('link', { name: 'Show the last 30 days' }));
    // The trace is older than 30 days: the last way on is every trace.
    await waitFor(() => expect(location.hash).toBe('#/traces?range=30d'));
    await user.click(await screen.findByRole('link', { name: 'Show all time' }));
    await waitFor(() => expect(location.hash).toBe('#/traces?range=all'));
    expect(await screen.findByText('invoke_agent old-run')).toBeTruthy();
  });

  it('a range with no trace in a project with no trace at all is the first-run state, not a narrowed list', async () => {
    renderWithApp({ routes: [ranged([]), viewsRoute()], hash: '#/traces?range=7d' });
    expect(await screen.findByText('No traces yet')).toBeTruthy();
    expect(screen.queryByText('No traces in this range')).toBeNull();
    expect(screen.getAllByRole('link', { name: 'Send a call' })).toHaveLength(1);
  });

  it('offers Send a call in the header of a list with traces, and over a filter that matches nothing', async () => {
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByRole('table', { name: 'Traces' });
    const send = screen.getByRole('link', { name: 'Send a call' });
    expect(send.getAttribute('href')).toBe('#/quickstart');
    expect(['btn', 'pri', 'sm', 'hide-phone'].filter((c) => !send.classList.contains(c))).toEqual([]);
    expect(send.querySelector('svg')).toBeTruthy();                      // the terminal icon
    expect(send.closest('.hdr-bar .acts')).toBeTruthy();                 // in the header's actions
    expect(document.querySelectorAll('.tl .btn.pri')).toHaveLength(1);   // the page's one filled button

    window.location.hash = '#/traces?q=user%3Anobody';
    expect(await screen.findByText('No traces match')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Send a call' }).classList.contains('sm')).toBe(true);
  });

  it('has no Send a call in the header while the first page loads or when it failed', async () => {
    let answer!: () => void;
    const held = new Promise<void>((resolve) => { answer = resolve; });
    const slow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/traces',
      reply: async () => {
        await held;
        return { status: 500, body: { error: { code: 'internal', message: 'The trace store is not reachable.' } } };
      },
    };
    renderWithApp({ routes: [slow, viewsRoute()], hash: '#/traces' });
    expect(await screen.findByRole('status', { name: 'Loading traces' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Send a call' })).toBeNull();
    answer();
    expect(await screen.findByText('Traces did not load')).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Send a call' })).toBeNull();
  });

  it('says a range the server refuses in the list\'s place, with a way to reset it: never the first-run state', async () => {
    // Date.parse reads a time with no zone; the server takes RFC 3339 only.
    const message = 'since must be an RFC 3339 time, like 2026-01-02T15:04:05Z';
    const strict: FixtureRoute = {
      method: 'GET', path: '/admin/v1/traces',
      reply: (req) => (req.query.get('since') === '2026-11-20T10:00' ? { status: 400, body: { error: { code: 'invalid', message } } } : { body: { traces: [T1, T2] } }),
    };
    const { calls, user } = renderWithApp({ routes: [strict, viewsRoute([])], hash: '#/traces?since=2026-11-20T10:00&order=-cost_usd' });
    const state = (await screen.findByText('This range was refused')).closest<HTMLElement>('.empty')!;
    expect(state.querySelector('.empty-b')?.textContent).toBe(message);
    expect(screen.queryByText('No traces yet')).toBeNull();
    expect(within(state).queryByRole('link', { name: 'Send a call' })).toBeNull();
    expect(screen.getAllByRole('link', { name: 'Send a call' })).toHaveLength(1);
    // Said once, in the list's place; and the page does not ask whether the project has any trace.
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('textbox', { name: 'Search traces' }).hasAttribute('aria-invalid')).toBe(false);
    expect(calls.filter((c) => c.path === '/admin/v1/traces' && c.query.get('limit') === '1')).toHaveLength(0);
    // The reset keeps the order, and lists the last 24 hours.
    const reset = within(state).getByRole('link', { name: 'Reset the range' });
    expect(reset.getAttribute('href')).toBe('#/traces?order=-cost_usd');
    await user.click(reset);
    expect(await screen.findByRole('table', { name: 'Traces' })).toBeTruthy();
    expect(screen.queryByText('This range was refused')).toBeNull();
  });

  it('says when the filter matches nothing, with a button that clears it and keeps the range', async () => {
    const { user } = renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=user%3Anobody&range=7d' });
    expect(await screen.findByText('No traces match')).toBeTruthy();
    expect(screen.queryByText('No traces yet')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(location.hash).toBe('#/traces?range=7d'));
    expect(await screen.findByText('invoke_agent support-bot')).toBeTruthy();
  });

  it('opens a saved view with its filter, order and range, and a later change keeps it open, marked as changed', async () => {
    const withRange = [...VIEWS, sv('week-errors', ME, 'traces', { measures: ['traces'], where: 'status:error', order: '-errors', window: '7d' })];
    const { calls, user } = renderWithApp({ routes: [traces(), viewsRoute(withRange)], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const menu = await openViews(user);
    // The default view first, ticked while no view is open. An analytics view is not offered here.
    expect(within(menu).getAllByRole('button').filter((b) => !b.getAttribute('aria-label')).map((b) => b.textContent))
      .toEqual(['All traces', 'Slow runs', 'My errors', 'Week errors', 'Save current as a view']);
    expect(within(menu).getByRole('button', { name: 'All traces' }).getAttribute('aria-current')).toBe('true');
    await user.click(within(menu).getByRole('button', { name: 'Week errors' }));
    await waitFor(() => expect(location.hash).toBe('#/traces?q=status%3Aerror&order=-errors&range=7d&view=week-errors'));
    await waitFor(() => expect(asked(calls).at(-1)!.get('order')).toBe('-errors'));
    expect(asked(calls).at(-1)!.get('q')).toBe('status:error');
    expect(Date.parse(asked(calls).at(-1)!.get('since')!)).toBe(NOW.getTime() - 168 * HOUR);
    expect(within(bar()).getByRole('button', { name: 'View: Week errors' })).toBeTruthy();

    // A view saved with no range has none to open: the page keeps the one it has, and is not "changed" for it.
    await user.click(within(await openViews(user, 'View: Week errors')).getByRole('button', { name: 'Slow runs' }));
    await waitFor(() => expect(location.hash).toBe('#/traces?q=env%3Astaging&order=-duration_ms&range=7d&view=slow-runs'));
    expect(within(bar()).getByRole('button', { name: 'View: Slow runs' })).toBeTruthy();

    // Any later change keeps the view in the address and says it was changed: the order, the filter, the range.
    await user.click(within(table()).getByRole('button', { name: /Cost/ }));
    await waitFor(() => expect(location.hash).toBe('#/traces?q=env%3Astaging&order=-cost_usd&range=7d&view=slow-runs'));
    expect(await within(bar()).findByRole('button', { name: 'View: Slow runs, changed' })).toBeTruthy();
    const pickLastHour = async (from: string) => {
      await user.click(screen.getByRole('button', { name: `Time range: ${from}` }));
      await user.click(await screen.findByRole('menuitemradio', { name: 'Last hour' }));
    };
    for (const [start, view, change] of [
      ['#/traces?q=env%3Astaging&order=-duration_ms&view=slow-runs', 'Slow runs', () => user.type(search(), 'x{Enter}')],
      ['#/traces?q=env%3Astaging&order=-duration_ms&view=slow-runs', 'Slow runs', () => user.click(screen.getByRole('button', { name: /^Remove filter/ }))],
      ['#/traces?q=status%3Aerror&order=-errors&range=7d&view=week-errors', 'Week errors', () => pickLastHour('Last 7 days')],
    ] as const) {
      window.location.hash = start;
      await screen.findByRole('button', { name: `View: ${view}` });
      await change();
      await waitFor(() => expect(location.hash).not.toBe(start));
      expect(hashQuery().get('view')).not.toBeNull();
      expect(await within(bar()).findByRole('button', { name: `View: ${view}, changed` })).toBeTruthy();
    }
    // The range is no part of a view saved without one: another range does not change it.
    window.location.hash = '#/traces?q=env%3Astaging&order=-duration_ms&view=slow-runs';
    await screen.findByRole('button', { name: 'View: Slow runs' });
    await pickLastHour('Last 24 hours');
    await waitFor(() => expect(location.hash).toBe('#/traces?q=env%3Astaging&order=-duration_ms&range=1h&view=slow-runs'));
    expect(within(bar()).getByRole('button', { name: 'View: Slow runs' })).toBeTruthy();
    // Changed, its row in the menu says so too, and the default view is the way back to every trace.
    await user.click(within(table()).getByRole('button', { name: /Cost/ }));
    const changed = await openViews(user, 'View: Slow runs, changed');
    expect(within(changed).getByRole('button', { name: 'Slow runs, changed' }).getAttribute('aria-current')).toBe('true');
    await user.click(within(changed).getByRole('button', { name: 'All traces' }));
    await waitFor(() => expect(location.hash).toBe('#/traces'));
    expect(within(bar()).getByRole('button', { name: 'View: All traces' })).toBeTruthy();
  });

  it('a view in the address that no saved view has is not open: the picker shows the default and the address loses it, in place', async () => {
    atEnd();
    renderWithApp({ routes: [traces(), viewsRoute()], hash: `#/traces?q=status%3Aerror&view=nope&peek=${T1.trace_id}` });
    const before = history.length;
    await screen.findByText('invoke_agent support-bot');
    // The rest of the address stays, the open trace too, and Back does not return to the unknown name.
    await waitFor(() => expect(location.hash).toBe(`#/traces?q=status%3Aerror&peek=${T1.trace_id}`));
    expect(history.length).toBe(before);
    expect(within(bar()).getByRole('button', { name: 'View: All traces, changed' })).toBeTruthy();
    expect(within(bar()).getByRole('button', { name: 'All traces · Last 24 hours' })).toBeTruthy();
    expect(screen.queryByText(/Nope/)).toBeNull();
    // This page never had such a view, so it does not say one was deleted.
    expect(screen.queryByText(/was deleted/)).toBeNull();
    // A name only another page's view has is not a view of this list either.
    window.location.hash = '#/traces?view=cost-by-operation';
    await waitFor(() => expect(location.hash).toBe('#/traces'));
    expect(within(bar()).getByRole('button', { name: 'View: All traces' })).toBeTruthy();
    // A saved view's name stays.
    window.location.hash = '#/traces?q=env%3Astaging&order=-duration_ms&view=slow-runs';
    expect(await within(bar()).findByRole('button', { name: 'View: Slow runs' })).toBeTruthy();
    expect(hashQuery().get('view')).toBe('slow-runs');
  });

  it('keeps the view the address names while the saved views cannot be read', async () => {
    const down: FixtureRoute = { method: 'GET', path: '/admin/v1/views', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'The views did not load.' } } }) };
    renderWithApp({ routes: [traces(), down], hash: '#/traces?view=slow-runs' });
    await screen.findByText('invoke_agent support-bot');
    expect(await within(bar()).findByRole('button', { name: 'View: Slow runs' })).toBeTruthy();
    expect(location.hash).toBe('#/traces?view=slow-runs');
  });

  it('with no view open, a filter marks the default view as changed', async () => {
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?q=status%3Aerror' });
    await screen.findByText('invoke_agent support-bot');
    expect(within(bar()).getByRole('button', { name: 'View: All traces, changed' })).toBeTruthy();
    cleanup();
    // The defaults written out are no change.
    renderWithApp({ routes: [traces(), viewsRoute()], hash: '#/traces?range=24h&order=-started_at' });
    await screen.findByText('invoke_agent support-bot');
    expect(within(bar()).getByRole('button', { name: 'View: All traces' })).toBeTruthy();
  });

  // putRoute keeps the views a PUT wrote, as the server does: one per name and owner.
  function saving(start: SavedView[]): { routes: FixtureRoute[] } {
    let views = start;
    const put: FixtureRoute = {
      method: 'PUT', path: /^\/admin\/v1\/views\/([^/?]+)(\?shared=true)?$/,
      reply: (req, m) => {
        const body = JSON.parse(req.body!) as { page: SavedView['page']; query: SavedView['query'] };
        const made = sv(m![1], m![2] ? '' : ME, body.page, body.query);
        views = [...views.filter((v) => !(v.name === made.name && v.owner === made.owner)), made];
        return { body: {} };
      },
    };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views } }) };
    return { routes: [put, list] };
  }

  it('saves the list as a view under a plain name, with its range, and says so', async () => {
    const { calls, user } = renderWithApp({ routes: [...saving(VIEWS).routes, traces()], hash: '#/traces?q=status%3Aerror&range=7d' });
    await screen.findByText('invoke_agent support-bot');
    const sent = () => calls.filter((c) => c.method === 'PUT');
    await user.click(within(await openViews(user, 'View: All traces, changed')).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    // A person types words; the store keeps them as a name.
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'Week errors');
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(sent()).toHaveLength(1));
    expect(sent()[0].path).toBe('/admin/v1/views/week-errors');
    // A new view is stored only if no view has the name: the write says so.
    expect(JSON.parse(sent()[0].body!)).toEqual({ page: 'traces', query: { measures: ['traces'], where: 'status:error', order: '-started_at', window: '7d' }, expected_absent: true });
    // A toast is a sentence, verb first, with a period.
    expect(await screen.findByText('Saved the view week-errors.')).toBeTruthy();
    await waitFor(() => expect(location.hash).toBe('#/traces?q=status%3Aerror&range=7d&view=week-errors'));
    expect(await within(bar()).findByRole('button', { name: 'View: Week errors' })).toBeTruthy();

    // A shared one, from fixed dates: they are kept in place of the range.
    window.location.hash = '#/traces?since=2026-11-24T10%3A00%3A00Z&order=-cost_usd';
    await screen.findByRole('button', { name: 'Time range: Since Nov 24, 10:00 UTC' });
    await user.click(within(await openViews(user, 'View: All traces, changed')).getByRole('button', { name: 'Save current as a view' }));
    const shared = await screen.findByRole('form', { name: 'Save view' });
    await user.type(within(shared).getByRole('textbox', { name: 'Name' }), 'dear');
    await user.click(within(shared).getByRole('checkbox', { name: 'Shared' }));
    await user.click(within(shared).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(sent()).toHaveLength(2));
    expect(sent()[1].path).toBe('/admin/v1/views/dear?shared=true');
    expect(JSON.parse(sent()[1].body!).query).toEqual({ measures: ['traces'], order: '-cost_usd', since: '2026-11-24T10:00:00Z' });
    await waitFor(() => expect(hashQuery().get('view')).toBe('dear'));
  });

  it('Save changes writes the changed page over its open view, without asking the name again', async () => {
    const { calls, user } = renderWithApp({ routes: [...saving(VIEWS).routes, traces()], hash: '#/traces?q=status%3Aerror&order=-errors&view=my-errors' });
    await screen.findByText('invoke_agent support-bot');
    const sent = () => calls.filter((c) => c.method === 'PUT');
    // Unchanged, the menu has nothing to save over.
    const clean = await openViews(user, 'View: My errors');
    expect(within(clean).queryByRole('button', { name: 'Save changes' })).toBeNull();
    await user.keyboard('{Escape}');
    await user.click(within(table()).getByRole('button', { name: /Cost/ }));
    const menu = await openViews(user, 'View: My errors, changed');
    expect(within(menu).getByRole('button', { name: 'Save as new' })).toBeTruthy();
    await user.click(within(menu).getByRole('button', { name: 'Save changes' }));
    await waitFor(() => expect(sent()).toHaveLength(1));
    expect(sent()[0].path).toBe('/admin/v1/views/my-errors');
    expect(JSON.parse(sent()[0].body!).query).toEqual({ measures: ['traces'], where: 'status:error', order: '-cost_usd', window: '24h' });
    // It is written only over the view this page read.
    expect(JSON.parse(sent()[0].body!).expected_updated_at).toBe('2026-11-20T09:00:00Z');
    expect(await screen.findByText('Saved the view my-errors.')).toBeTruthy();
    // The view is as the page is again.
    expect(await within(bar()).findByRole('button', { name: 'View: My errors' })).toBeTruthy();
    expect(location.hash).toBe('#/traces?q=status%3Aerror&order=-cost_usd&view=my-errors');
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
    expect(screen.queryByText(/^Saved the view/)).toBeNull();
    expect(location.hash).toBe('#/traces');
  });

  it('a name another page\'s view has is refused before it is sent, so that view is not hidden or replaced unasked', async () => {
    const all = [...VIEWS, sv('my-costs', ME, 'analytics', { measures: ['cost_usd'], by: ['model'] })];
    const { calls, user } = renderWithApp({ routes: [traces(), viewsRoute(all)], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    await user.click(within(await openViews(user)).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    const name = within(form).getByRole('textbox', { name: 'Name' });
    await user.type(name, 'My costs');
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    // The reason is announced: it is the invalid field's description, or an alert.
    const announced = () => {
      const described = name.getAttribute('aria-invalid') === 'true'
        ? (name.getAttribute('aria-describedby') ?? '').split(' ').map((id) => document.getElementById(id)?.textContent ?? '') : [];
      return [...described, ...within(form).queryAllByRole('alert').map((a) => a.textContent ?? '')].filter(Boolean);
    };
    expect(announced()).toEqual(['My costs is a saved chart view. Pick another name.']);
    // A view of the person's own named like another page's shared one would open in its place there.
    await user.clear(name);
    await user.type(name, 'cost-by-operation');
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect(announced()).toEqual(['Cost by operation is a saved chart view. Pick another name.']);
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
    // A delete names the group in its address, beside the updated_at this page read.
    const gone = () => calls.filter((c) => c.method === 'DELETE').map((c) => `${c.path}${c.query.get('shared') ? '?shared=true' : ''}`);
    const menu = await openViews(user, 'View: My errors');
    await user.click(within(menu).getByRole('button', { name: 'Delete My errors' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' })); // the picker asks first
    await waitFor(() => expect(gone()).toEqual(['/admin/v1/views/my-errors']));
    expect(calls.find((c) => c.method === 'DELETE')!.query.get('expected_updated_at')).toBe('2026-11-20T09:00:00Z');
    expect(await screen.findByText('Deleted the view my-errors.')).toBeTruthy();
    await waitFor(() => expect(hashQuery().get('view')).toBeNull());
    expect([hashQuery().get('q'), hashQuery().get('order')]).toEqual(['status:error', '-errors']); // the list stays as it was
    await waitFor(() => expect(screen.queryByRole('button', { name: 'My errors' })).toBeNull());

    // A shared one that is not the open view: the address stays.
    // The picker stays open after a delete.
    window.location.hash = '#/traces?range=7d';
    await user.click(await within(menu).findByRole('button', { name: 'Delete Slow runs' }));
    await user.click(screen.getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(gone()).toEqual(['/admin/v1/views/my-errors', '/admin/v1/views/slow-runs?shared=true']));
    expect(await screen.findByText('Deleted the view slow-runs.')).toBeTruthy();
    expect(location.hash).toBe('#/traces?range=7d');
  });

  it('deleting the shared view of a name leaves the person\'s own view of that name open', async () => {
    const both = [...VIEWS, sv('my-errors', '', 'traces', { measures: ['traces'], where: 'status:error' })];
    const del: FixtureRoute = { method: 'DELETE', path: /^\/admin\/v1\/views\//, reply: () => ({ body: { deleted: true } }) };
    const { calls, user } = renderWithApp({ routes: [del, traces(), viewsRoute(both)], hash: '#/traces?q=status%3Aerror&order=-errors&view=my-errors' });
    await screen.findByText('invoke_agent support-bot');
    const menu = await openViews(user, 'View: My errors');
    await user.click(within(within(menu).getByRole('group', { name: 'Presets and shared' })).getByRole('button', { name: 'Delete My errors' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(calls.filter((c) => c.method === 'DELETE').map((c) => [c.path, c.query.get('shared')])).toEqual([['/admin/v1/views/my-errors', 'true']]));
    expect(await screen.findByText('Deleted the view my-errors.')).toBeTruthy();
    expect(hashQuery().get('view')).toBe('my-errors');
  });

  // The next tests run on the demo's view routes over a list the test keeps: what it changes there is what
  // someone else stored since this page read the list.
  it('saves a new view only where none is stored: one saved under the name since stays, until the person asks to replace it', async () => {
    const views = [...VIEWS];
    const { calls, user } = renderWithApp({ routes: [traces(), ...viewFixtures(views)], hash: '#/traces?q=status%3Aerror&range=7d' });
    await screen.findByText('invoke_agent support-bot');
    // The person saves Week errors in another tab after this page read the list.
    views.push({ ...sv('week-errors', ME, 'traces', { measures: ['traces'], where: 'env:staging' }), updated_at: '2026-11-24T10:00:00Z' });
    await user.click(within(await openViews(user, 'View: All traces, changed')).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'Week errors');
    // The page's list has no Week errors, so the form asks nothing.
    const read = viewReads(calls);
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect((await within(form).findByRole('alert')).textContent).toBe('A view named Week errors was saved since this page read the list: pick another name or replace it.');
    // The write was one that only creates, and the other tab's view is as it was saved.
    const mine = { page: 'traces', query: { measures: ['traces'], where: 'status:error', order: '-started_at', window: '7d' } };
    expect(viewWrites(calls)).toEqual([['PUT', '/admin/v1/views/week-errors', '', { ...mine, expected_absent: true }]]);
    expect(views.at(-1)!.query.where).toBe('env:staging');
    expect(screen.queryByText(/^Saved the view/)).toBeNull();
    expect(hashQuery().has('view')).toBe(false);
    // The list is read again, to word the refusal and for the page, and holds that view. The button is still Save:
    // the form asks only when it is pressed, and only an agreed Replace writes over the view.
    await waitFor(() => expect(viewReads(calls)).toBeGreaterThanOrEqual(read + 2));
    await act(async () => undefined);
    expect(within(form).queryByText('Replace Week errors?')).toBeNull();
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect(await within(form).findByText('Replace Week errors?')).toBeTruthy();
    expect(viewWrites(calls)).toHaveLength(1);
    await user.click(within(form).getByRole('button', { name: 'Replace' }));
    expect(await screen.findByText('Saved the view week-errors.')).toBeTruthy();
    expect(viewWrites(calls).at(-1)).toEqual(['PUT', '/admin/v1/views/week-errors', '', mine]);
    expect(views.at(-1)!.query.where).toBe('status:error');
  });

  it('a name a dashboard took since the list was read is said as that, with no offer to replace it', async () => {
    const views = [...VIEWS];
    const { calls, user } = renderWithApp({ routes: [traces(), ...viewFixtures(views)], hash: '#/traces?q=status%3Aerror' });
    await screen.findByText('invoke_agent support-bot');
    const board: SavedView = { project: 'demo', name: 'late-board', owner: ME, page: 'dashboard', query: {}, charts: [{ title: 'Calls', type: 'line', span: 1, query: { measures: ['calls'] } }], updated_at: '2026-11-24T10:00:00Z', updated_by: ME };
    views.push(board);
    await user.click(within(await openViews(user, 'View: All traces, changed')).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'Late board');
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect((await within(form).findByRole('alert')).textContent).toBe('Late board is a dashboard now. Pick another name.');
    expect(viewWrites(calls).map((w) => w.slice(0, 2))).toEqual([['PUT', '/admin/v1/views/late-board']]);
    // Its charts are as they were, and the form never asks to replace it: after the list is read again its own
    // check refuses the name before anything is sent.
    expect(views.at(-1)).toEqual(board);
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/views').length).toBeGreaterThanOrEqual(3));
    expect(within(form).queryByText(/^Replace /)).toBeNull();
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(form.textContent).toContain('Late board is a dashboard. Pick another name.'));
    expect(viewWrites(calls)).toHaveLength(1);
  });

  it('saves changes only over the view this page read: one stored again since stays, and one deleted since is not made again', async () => {
    const views = [...VIEWS];
    const { calls, user } = renderWithApp({ routes: [traces(), ...viewFixtures(views)], hash: '#/traces?q=status%3Aerror&order=-cost_usd&view=my-errors' });
    await screen.findByText('invoke_agent support-bot');
    // The view is stored again in another tab after this page read it.
    views[2] = { ...views[2], query: { measures: ['traces'], where: 'env:staging' }, updated_at: '2026-11-24T10:00:00Z' };
    const menu = await openViews(user, 'View: My errors, changed');
    await user.click(within(menu).getByRole('button', { name: 'Save changes' }));
    expect((await within(menu).findByRole('alert')).textContent)
      .toBe('Someone changed the view My errors since this page read it. Save changes again to replace what it holds now, or save this page as a new view.');
    const mine = { page: 'traces', query: { measures: ['traces'], where: 'status:error', order: '-cost_usd', window: '24h' } };
    expect(viewWrites(calls)).toEqual([['PUT', '/admin/v1/views/my-errors', '', { ...mine, expected_updated_at: '2026-11-20T09:00:00Z' }]]);
    expect(views[2].query.where).toBe('env:staging');
    expect(screen.queryByText(/^Saved the view/)).toBeNull();
    // Deleted in another tab before the next press: it is not made again, and the picker says it is gone.
    views.splice(2, 1);
    await user.click(within(menu).getByRole('button', { name: 'Save changes' }));
    await waitFor(() => expect(within(menu).getByRole('alert').textContent).toBe('The view My errors was deleted since this page read it. Save this page as a new view to keep it.'));
    expect(views.map((v) => v.name)).toEqual(['cost-by-operation', 'slow-runs']);
    // The list is read again: no view is open, and the list stays as it was.
    await waitFor(() => expect(hashQuery().get('view')).toBeNull());
    expect([hashQuery().get('q'), hashQuery().get('order')]).toEqual(['status:error', '-cost_usd']);
    // The picker said it: no second line says it again.
    await waitFor(() => expect(viewReads(calls)).toBeGreaterThanOrEqual(5));
    await act(async () => undefined);
    expect(screen.queryByText('The view my-errors was deleted.')).toBeNull();
  });

  it('lets go of a view saved here and deleted elsewhere when the list is read again, with one line, and keeps the filters', async () => {
    const views = [...VIEWS];
    const kit = viewFixtures(views);
    const list = kit.find((r) => r.method === 'GET')!;
    // gone is a view someone deletes just before the list is next read.
    let gone: string | undefined;
    const raced: FixtureRoute = { ...list, reply: (req, m) => {
      views.splice(0, views.length, ...views.filter((v) => v.name !== gone));
      return list.reply(req, m);
    } };
    const { calls, user } = renderWithApp({ routes: [traces(), raced, ...kit], hash: '#/traces?q=status%3Aerror&range=7d' });
    await screen.findByText('invoke_agent support-bot');
    const toasts = () => within(document.querySelector<HTMLElement>('.toasts')!);
    const shown = () => [hashQuery().get('q'), hashQuery().get('range'), hashQuery().get('view')];
    const saveAs = async (button: string, name: string) => {
      await user.click(within(await openViews(user, button)).getByRole('button', { name: 'Save current as a view' }));
      const form = await screen.findByRole('form', { name: 'Save view' });
      await user.type(within(form).getByRole('textbox', { name: 'Name' }), name);
      await user.click(within(form).getByRole('button', { name: 'Save' }));
    };
    // The person saves the page as a view of their own, which opens it, and the list read after the save holds it.
    const read = viewReads(calls);
    await saveAs('View: All traces, changed', 'Week errors');
    expect(await within(bar()).findByRole('button', { name: 'View: Week errors' })).toBeTruthy();
    await waitFor(() => expect(viewReads(calls)).toBeGreaterThan(read));
    await act(async () => undefined);
    expect(shown()).toEqual(['status:error', '7d', 'week-errors']);
    // It is deleted in another tab. The page reads the list again when the person deletes another view here.
    views.splice(views.findIndex((v) => v.name === 'week-errors'), 1);
    const menu = await openViews(user, 'View: Week errors');
    await user.click(within(menu).getByRole('button', { name: 'Delete Slow runs' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' }));
    // The address lets go of the name in place; the filter and the range stay as they are, and one line says why.
    await waitFor(() => expect(shown()).toEqual(['status:error', '7d', null]));
    expect(within(bar()).getByRole('button', { name: 'View: All traces, changed' })).toBeTruthy();
    expect(await toasts().findByText('The view week-errors was deleted.')).toBeTruthy();
    expect(toasts().getAllByText(/The view week-errors was/)).toHaveLength(1);
    await user.keyboard('{Escape}');
    // A view deleted before the list was read after its save: that read does not hold it, and it is let go the same way.
    gone = 'day-errors';
    await saveAs('View: All traces, changed', 'Day errors');
    expect(await toasts().findByText('Saved the view day-errors.')).toBeTruthy();
    expect(await toasts().findByText('The view day-errors was deleted.')).toBeTruthy();
    await waitFor(() => expect(shown()).toEqual(['status:error', '7d', null]));
    expect(within(bar()).getByRole('button', { name: 'View: All traces, changed' })).toBeTruthy();
    expect(views.map((v) => v.name)).toEqual(['cost-by-operation', 'my-errors']);
  });

  // The open view is remembered by its owner and its name (ui/ViewPicker's useOpenView, as on Calls). A list read
  // again that holds only the other owner's view under the name lets go of the name: no Save changes lands on a
  // view the person did not open.
  const PROJECTS: SavedView = { ...sv('my-errors', '', 'traces', { measures: ['traces'], where: 'env:staging' }), updated_at: '2026-11-19T08:00:00Z' };
  const rereadByDelete = async (user: UserEvent, button: string) => {
    const menu = await openViews(user, button);
    await user.click(within(menu).getByRole('button', { name: 'Delete Slow runs' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' }));
    return menu;
  };

  it("never saves changes over the project's view after the person's own view of that name is gone: the page lets go of the name with one line", async () => {
    const views = [...VIEWS, PROJECTS];
    const { calls, user } = renderWithApp({ routes: [traces(), ...viewFixtures(views)], hash: '#/traces?q=status%3Aerror&order=-cost_usd&view=my-errors' });
    await screen.findByText('invoke_agent support-bot');
    expect(within(bar()).getByRole('button', { name: 'View: My errors, changed' })).toBeTruthy();
    // The person's own My errors is deleted in another tab. This page reads the list again when a view is deleted here.
    views.splice(2, 1);
    const menu = await rereadByDelete(user, 'View: My errors, changed');
    const toasts = () => within(document.querySelector<HTMLElement>('.toasts')!);
    expect(await toasts().findByText('Your own view my-errors was deleted.')).toBeTruthy();
    expect(toasts().getAllByText(/view my-errors was/)).toHaveLength(1);
    // The address lets go of the name in place, and the filter and the order stay.
    expect(window.location.hash).toBe('#/traces?q=status%3Aerror&order=-cost_usd');
    expect(within(bar()).getByRole('button', { name: 'View: All traces, changed' })).toBeTruthy();
    // No view is open: the project's My errors is a row like any other, and nothing offers to save over it.
    expect(within(menu).queryByRole('button', { name: 'Save changes' })).toBeNull();
    expect(within(menu).getByRole('button', { name: 'My errors' }).getAttribute('aria-current')).toBeNull();
    // What is left is a save as a new view, which stores only where no view is.
    await user.click(within(menu).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'My errors');
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect(await toasts().findByText('Saved the view my-errors.')).toBeTruthy();
    const mine = { page: 'traces', query: { measures: ['traces'], where: 'status:error', order: '-cost_usd', window: '24h' } };
    expect(viewWrites(calls).at(-1)).toEqual(['PUT', '/admin/v1/views/my-errors', '', { ...mine, expected_absent: true }]);
    // The project's view was never written, and holds what it held.
    expect(viewWrites(calls).filter((w) => w[0] === 'PUT' && w[2] === 'shared=true')).toEqual([]);
    expect(views.find((v) => v.name === 'my-errors' && v.owner === '')!.query.where).toBe('env:staging');
  });

  it("lets go of the project's view too when the person's own of that name was made since: Save changes never lands on the one they did not open", async () => {
    const views = [VIEWS[0], VIEWS[1], PROJECTS];
    const { calls, user } = renderWithApp({ routes: [traces(), ...viewFixtures(views)], hash: '#/traces?q=status%3Aerror&order=-cost_usd&view=my-errors' });
    await screen.findByText('invoke_agent support-bot');
    expect(within(bar()).getByRole('button', { name: 'View: My errors, changed' })).toBeTruthy();
    // The person saves a view of their own named My errors in another tab.
    views.push({ ...VIEWS[2], updated_at: '2026-11-24T10:00:00Z' });
    const menu = await rereadByDelete(user, 'View: My errors, changed');
    const toasts = () => within(document.querySelector<HTMLElement>('.toasts')!);
    expect(await toasts().findByText("Your own view my-errors now opens in place of the project's.")).toBeTruthy();
    expect(window.location.hash).toBe('#/traces?q=status%3Aerror&order=-cost_usd');
    expect(within(bar()).getByRole('button', { name: 'View: All traces, changed' })).toBeTruthy();
    expect(within(menu).queryByRole('button', { name: 'Save changes' })).toBeNull();
    expect(viewWrites(calls).filter((w) => w[0] === 'PUT')).toEqual([]);
    expect(views.find((v) => v.owner === ME)!.query.where).toBe('status:error');
  });

  it("deletes only the view this page read, and takes the person's own view that is gone as deleted, never the project's of its name", async () => {
    // The project's My errors was stored at another time than the person's own, as it is outside a test.
    const views = [...VIEWS, { ...sv('my-errors', '', 'traces', { measures: ['traces'], where: 'env:staging' }), updated_at: '2026-11-19T08:00:00Z' }];
    const { calls, user } = renderWithApp({ routes: [traces(), ...viewFixtures(views)], hash: '#/traces?q=status%3Aerror&order=-errors&view=my-errors' });
    await screen.findByText('invoke_agent support-bot');
    // A colleague stores the shared view Slow runs again after this page read it.
    views[1] = { ...views[1], query: { measures: ['traces'], where: 'env:prod' }, updated_at: '2026-11-24T10:00:00Z' };
    const menu = await openViews(user, 'View: My errors');
    await user.click(within(menu).getByRole('button', { name: 'Delete Slow runs' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' }));
    expect((await within(menu).findByRole('alert')).textContent).toBe('Someone changed the view Slow runs since this page read it. Look at what it holds now, then delete it again.');
    expect(viewWrites(calls)).toEqual([['DELETE', '/admin/v1/views/slow-runs', 'shared=true&expected_updated_at=2026-11-20T09%3A00%3A00Z', undefined]]);
    expect(views).toHaveLength(4);
    expect(screen.queryByText(/^Deleted the view/)).toBeNull();
    // The person's own My errors is deleted in another tab, and the project has a My errors too. Its delete here
    // finds nothing of theirs: that is a delete done, and nothing asks for the project's view.
    views.splice(2, 1);
    await user.click(within(within(menu).getByRole('group', { name: 'Yours' })).getByRole('button', { name: 'Delete My errors' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' }));
    expect(await screen.findByText('The view my-errors was already deleted.')).toBeTruthy();
    expect(viewWrites(calls).at(-1)).toEqual(['DELETE', '/admin/v1/views/my-errors', 'expected_updated_at=2026-11-20T09%3A00%3A00Z', undefined]);
    expect(views.map((v) => [v.name, v.owner])).toEqual([['cost-by-operation', ''], ['slow-runs', ''], ['my-errors', '']]);
    // It was the open view: the address lets go of it, and Yours lists it no more.
    await waitFor(() => expect(hashQuery().get('view')).toBeNull());
    await waitFor(() => expect(within(within(menu).getByRole('group', { name: 'Yours' })).queryByRole('button', { name: 'Delete My errors' })).toBeNull());
    expect(within(within(menu).getByRole('group', { name: 'Presets and shared' })).getByRole('button', { name: 'My errors' })).toBeTruthy();
  });

  it('a read user saves a view of their own, and neither shares nor deletes a shared one', async () => {
    const readUser: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me',
      reply: () => ({ body: { project: 'demo', name: 'rui@example.com', kind: 'user', role: 'read' } }),
    };
    const { user } = renderWithApp({ routes: [readUser, traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const menu = await openViews(user);
    expect(within(menu).queryByRole('button', { name: 'Delete Slow runs' })).toBeNull();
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
    renderWithApp({ routes: [settings(true), searched, viewsRoute()], hash: '#/traces?q=output%3Ashipped' });
    await screen.findByRole('table', { name: 'Traces' });
    const [first, second] = rows();
    const chip = within(first).getByRole('link', { name: 'open execute_tool lookup_order, output matched' });
    expect(chip.textContent).toBe('execute_tool lookup_order · output');
    expect(chip.getAttribute('href')).toBe(`#/traces/t/${trace}?span=00f067aa0ba90202`);
    expect(within(first).getByRole('link', { name: 'open support.reply, input matched' }).getAttribute('href'))
      .toBe(`#/traces/t/${trace}?span=0190a000-0000-7000-8000-0000000000b1`);
    const chips = within(second).getAllByRole('link', { name: /^open step \d, input matched$/ });
    expect(chips.map((c) => c.textContent)).toEqual(['step 1 · input', 'step 2 · input', 'step 3 · input', 'step 4 · input', 'step 5 · input']);
    expect(within(second).getByText('+2')).toBeTruthy();
    expect(chip.querySelector('.chip')).toBeTruthy();
    // A long step name is cut inside its chip, and the side that matched stays whole.
    expect([...chip.querySelector('.chip')!.children].map((c) => [c.className, c.textContent])).toEqual([['tl-m-n', 'execute_tool lookup_order'], ['tl-m-s', ' · output']]);
    // The text term is a chip in words; the field is for the name.
    expect(screen.getByRole('button', { name: 'Remove filter: Output is shipped' })).toBeTruthy();
    expect(search().value).toBe('');
  });

  it('the search field follows the address: a name term a view or Back brings is in the field, a text term is a chip', async () => {
    renderWithApp({ routes: [settings(true), traces(), viewsRoute()], hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    const chipNames = () => within(screen.getByRole('group', { name: 'Filters' })).getAllByRole('button', { name: /^Remove filter/ }).map((b) => b.getAttribute('aria-label'));
    window.location.hash = '#/traces?q=status%3Aerror%20name%3Ainvoke*';
    await waitFor(() => expect(search().value).toBe('invoke'));
    expect(chipNames()).toEqual(['Remove filter: Status is Error']);
    // A text term has the field's words on its chip, not the grammar's, and the search field stays empty.
    window.location.hash = '#/traces?q=text%3Arefund%20output%3Ashipped%20type%3Atool';
    await waitFor(() => expect(chipNames()).toEqual(['Remove filter: Text is refund', 'Remove filter: Output is shipped', 'Remove filter: Step type is tool']));
    expect(search().value).toBe('');
    window.location.hash = '#/traces';
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Filters' })).toBeNull());
  });
});

// The demo's fixtures place their traces by the real clock, so this runs outside the fixed time above.
describe('trace list: one status per trace', () => {
  it('every demo trace has in its row the status it has when opened', async () => {
    renderWithApp({ routes: demoFixtures, hash: '#/traces?range=7d' });
    await waitFor(() => expect(rows()).toHaveLength(TRACES.length));
    const open = fixtureTransport(demoFixtures);
    const seen: Record<string, number> = {};
    for (const r of rows()) {
      const id = new URLSearchParams(r.querySelector('a.ent')!.getAttribute('href')!.split('?')[1]).get('peek')!;
      const answer = await open({ method: 'GET', path: `/admin/v1/traces/${id}`, query: new URLSearchParams(), headers: {} });
      // The opened trace's one status, as its bar and its header read it (statusOf gives the mark and the word).
      const opened = traceStatus(JSON.parse(answer.body) as TraceDetail);
      const want = statusOf(opened.value, { ended: opened.ended });
      const mark = within(r).getByRole('img');
      expect([mark.getAttribute('aria-label'), mark.getAttribute('data-tone')], id).toEqual([want.word, want.tone]);
      seen[want.word] = (seen[want.word] ?? 0) + 1;
    }
    // Every fifth run kept its failed refund. Five went on after it; the one named apart from its root span
    // failed itself, which only the summary's root status tells its row.
    expect(seen).toEqual({ Recovered: 5, Success: 24, Error: 1 });
    const own = rows().find((r) => r.querySelector('a.ent')!.textContent === 'shop.search')!;
    expect(within(own).getByRole('img').getAttribute('aria-label')).toBe('Error');
    expect(own.querySelector('.tl-why')!.textContent).toBe('execute_tool refund +1');
  });
});
