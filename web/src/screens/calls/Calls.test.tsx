// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { renderWithApp } from '../../test/render';
import { windowOf } from '../../test/window';
import { type ApiRequest, setTransport } from '../../api/client';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { SessionProvider } from '../../session/session';
import type { SavedView } from '../analytics/analytics';
import { viewFixtures } from '../analytics/fixtures';
import { CallPanel, CallStep } from './CallPanel';
import { StepHolder } from './CallParts';
import { parseRequest, parseResponse } from './capture';
import { fixtures as callsDemo } from './fixtures';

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
// probe is the one request an empty range sends for a call of any time: limit 1 and nothing else.
const isProbe = (c: ApiRequest) => c.path === '/admin/v1/calls' && c.query.get('limit') === '1';
const lists = (calls: ApiRequest[]) => calls.filter((c) => c.path === '/admin/v1/calls' && !isProbe(c));
const lastList = (calls: ApiRequest[]) => lists(calls).at(-1)!;

const routes: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [A2, A1, B1, C1], next_cursor: '' } }) },
  { method: 'GET', path: `/admin/v1/calls/${A}`, reply: () => ({ body: { call_id: A, attempts: [A1, A2] } }) },
  { method: 'GET', path: `/admin/v1/calls/${A}/capture`, reply: () => ({ body: CAPTURE }) },
  { method: 'GET', path: `/admin/v1/calls/${C}`, reply: () => ({ body: { call_id: C, attempts: [C1] } }) },
];

// A saved view as the API answers it.
const sv = (name: string, owner: string, page: string, query: Record<string, unknown>) => ({ project: 'demo', name, owner, page, query, updated_by: 'ana@example.com' });
const viewsRoute = (views: unknown[] = []): FixtureRoute => ({ method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views } }) });
// kept is a view of this page in a list the demo's view routes keep (viewFixtures): what a test changes in that
// list is what someone else stored since the page read it. viewWrites are the PUT and DELETE of a view as sent:
// method, path, query and body.
const kept = (name: string, owner: string, where: string, at = '2026-11-20T09:00:00Z'): SavedView =>
  ({ project: 'demo', name, owner, page: 'calls', query: { measures: ['calls'], where }, updated_at: at, updated_by: owner || 'bo@example.com' });
// viewReads is how often the list of views was read.
const viewReads = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/views').length;
const viewWrites = (calls: ApiRequest[]) => calls.filter((c) => c.method !== 'GET' && c.path.startsWith('/admin/v1/views/'))
  .map((c) => [c.method, c.path, c.query.toString(), c.body ? (JSON.parse(c.body) as unknown) : undefined]);
const table = () => screen.getByRole('table', { name: 'Calls' });
const bar = () => screen.getByRole('toolbar', { name: 'Calls' });
// search is the toolbar's search field; what is typed in it applies 300 ms after the last keystroke, in place of
// the address, and Enter or leaving the field adds the one step to the history.
const search = () => screen.getByRole('textbox', { name: 'Search calls' }) as HTMLInputElement;
const chips = () => screen.getByRole('group', { name: 'Filters' });
const hashQuery = () => new URLSearchParams(location.hash.split('?')[1] ?? '');
// atEnd makes the entry the tab is on the last of its history: a test that counts steps by history.length starts here.
const atEnd = () => history.pushState(null, '', location.href);
// rows are the calls' rows: not the header, not the day rows between them, not a call's attempts.
const rows = () => [...table().querySelectorAll<HTMLElement>('tbody > tr.dtbl-row')];
const days = () => [...table().querySelectorAll('tbody > tr.dtbl-band')].map((r) => r.textContent);
// rowOf is the table row of the first call whose operation matches name.
const rowOf = async (name: RegExp) => (await screen.findAllByRole('link', { name }))[0].closest('tr')!;
// strip is an open call's tabs; pick shows one of its four panels, and pane is a panel, shown or not.
const strip = () => screen.getByRole('tablist', { name: 'Step sections' });
const pick = (user: UserEvent, name: string) => user.click(within(strip()).getByRole('tab', { name: new RegExp(`^${name}`) }));
const pane = (name: 'input' | 'output' | 'attributes' | 'feedback') => document.querySelector<HTMLElement>(`.cpanel [role="tabpanel"][data-step="${name}"]`)!;
// fact is a row of an open call's attributes: the value beside its label.
const fact = (label: string) => within(document.querySelector<HTMLElement>('.cpanel .pfacts')!).getByText(label, { selector: 'dt' }).nextElementSibling as HTMLElement;
// headWords are a column head's own words. A head with a note (Tier, Attempt, TTFT) also holds the kit's help
// mark after its name, with the note's tooltip: that is not part of its name.
const headWords = (h: HTMLElement) => {
  const own = h.cloneNode(true) as HTMLElement;
  own.querySelectorAll('.dtbl-help, [role="tooltip"]').forEach((t) => t.remove());
  return own.textContent;
};
const heads = () => within(table()).getAllByRole('columnheader').map(headWords);
// noteOf is what a head says it means: the kit's help mark after its name (Column.help), a tooltip the mark is
// described by, on hover, on keyboard focus and on a press. It has no title, which a keyboard and a phone cannot read.
const noteOf = (name: string) => {
  const head = within(table()).getAllByRole('columnheader').find((h) => headWords(h) === name)!;
  const mark = head.querySelector<HTMLElement>('.dtbl-help .term')!;
  expect(mark.hasAttribute('title')).toBe(false);
  const tip = document.getElementById(mark.getAttribute('aria-describedby') ?? '')!;
  expect(tip.getAttribute('role')).toBe('tooltip');
  return tip.textContent;
};
// listed is the calls' operations down the list.
const listed = () => rows().map((r) => r.querySelector('a.ent')!.textContent);
// td is a row's cell under a column head, and cell its value: a cell also holds its column's label, for a phone.
const td = (row: HTMLElement, header: string) => [...row.children][heads().indexOf(header)] as HTMLElement;
const cell = (row: HTMLElement, header: string) => td(row, header).querySelector<HTMLElement>('.dtbl-v') ?? td(row, header);
const said = () => document.querySelector('.lbody-foot [role="status"]')?.textContent;
// more is the footer's own part: the range, where the count beside it is only of the calls loaded so far.
const more = () => document.querySelector('.lbody-foot .lbody-more')?.textContent;
const only = (calls: unknown[]): FixtureRoute => ({ method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls, next_cursor: '' } }) });
// openViews opens the saved views and answers their dialog.
async function openViews(user: UserEvent, name: string | RegExp = 'View: All calls'): Promise<HTMLElement> {
  await user.click(within(bar()).getByRole('button', { name }));
  return screen.findByRole('dialog', { name: 'Saved views' });
}
// showColumns turns on columns that start hidden (Cache, TTFT), from the columns menu.
async function showColumns(user: UserEvent, ...names: string[]): Promise<void> {
  await user.click(within(bar()).getByRole('button', { name: /^Columns/ }));
  for (const name of names) await user.click(await screen.findByRole('checkbox', { name }));
  await user.keyboard('{Escape}');
}
// settle puts text in the search field in one step and commits it with Enter. Text that holds a term is pasted,
// not typed key by key: a slow run could pause 300 ms inside a half-typed word, and that word would be searched.
async function settle(user: UserEvent, text: string): Promise<void> {
  await user.click(search());
  await user.paste(text);
  await user.keyboard('{Enter}');
}

describe('calls', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-23T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('leaves out what the call\'s panel says where the window has no room: the tokens under 1280px, the caller under 1152px', async () => {
    const w = windowOf(1280);
    try {
      renderWithApp({ routes, hash: '#/calls' });
      await rowOf(/support\.reply/);
      expect(heads()).toEqual(['Status', 'Operation', 'Started (UTC)', 'Duration', 'Tokens', 'Cost', 'Model', 'Vendor', 'Caller']);
      w.resize(1279);
      expect(heads()).toEqual(['Status', 'Operation', 'Started (UTC)', 'Duration', 'Cost', 'Model', 'Vendor', 'Caller']);
      w.resize(1152);
      expect(heads()).toEqual(['Status', 'Operation', 'Started (UTC)', 'Duration', 'Cost', 'Model', 'Vendor', 'Caller']);
      w.resize(1024);
      expect(heads()).toEqual(['Status', 'Operation', 'Started (UTC)', 'Duration', 'Cost', 'Model', 'Vendor']);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('draws a call as the trace list draws a trace: under its day, the status first, a plain name, chips', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls' });
    const a = await rowOf(/support\.reply/);
    // Tier, Attempt, Cache and TTFT start hidden: the columns menu turns them on.
    expect(heads()).toEqual(['Status', 'Operation', 'Started (UTC)', 'Duration', 'Tokens', 'Cost', 'Model', 'Vendor', 'Caller']);
    expect(table().classList.contains('sticky')).toBe(true);
    expect(table().closest('.peek-list')).toBeTruthy();                       // the list side of the layout
    expect(bar().closest('.peek-tb')).toBeTruthy();                           // the toolbar in its slot
    expect(rows()).toHaveLength(3);                                           // four attempt rows, three calls
    // The zone is said once, by the header of Started: a day row is the day alone.
    expect(days()).toEqual(['Today, Nov 23']);
    expect(a.firstElementChild!.classList.contains('dtbl-ic')).toBe(true);    // the status, first
    expect(within(a).getByRole('img', { name: 'Success' })).toBeTruthy();
    const name = within(a).getByRole('link', { name: 'support.reply' });
    expect(name.className).toBe('ent');                                       // plain text: not the code font, not bold
    expect(name.getAttribute('href')).toBe(`#/calls/${A}`);
    expect(cell(a, 'Started (UTC)').textContent).toBe('11:58:00');
    expect(cell(a, 'Duration').textContent).toBe('1.7\u00a0s');                    // the whole call: 200 ms + 1530 ms
    expect(cell(a, 'Cost').textContent).toBe('$0.0163');                      // both attempts: 0.004 + 0.0123
    expect(within(cell(a, 'Tokens')).getByTitle('2,510 tokens')).toBeTruthy(); // 1200 + 800 + 300 + 210
    const model = within(cell(a, 'Model')).getByRole('link', { name: 'large-1' });
    expect([model.getAttribute('href'), model.classList.contains('chip')]).toEqual(['#/models/large-1', true]);   // a tag
    const vendor = within(cell(a, 'Vendor')).getByRole('link', { name: 'fake-b' });
    expect([vendor.getAttribute('href'), vendor.classList.contains('mono')]).toEqual(['#/vendors/fake-b', false]);
    // A call that did not end where it started says so beside its vendor; the others say nothing.
    expect(within(cell(a, 'Vendor')).getByText('Fallback').getAttribute('title')).toBe('Fell back to tier 1 on its 2nd attempt');
    expect(cell(await rowOf(/support\.classify/), 'Vendor').textContent).toBe('fake-b');
    expect(cell(a, 'Caller').textContent).toBe('–');                          // an empty cell is the table's dash
    expect(said()).toBe('3 calls');                                           // every call of the range is loaded
    expect(more()).toBe('In the last 24 hours');                              // the range, worded one way on every list
    // No mono column, no dot and word, no legend, no line about stale.
    expect(table().querySelector('th.dtbl-title .mono')).toBeNull();
    expect(document.querySelector('.calls-page .legend2, .calls-page .calls-note, .calls-page .c-dot')).toBeNull();

    await user.click(name);
    expect(window.location.hash).toBe(`#/calls/${A}`);
    expect(a.getAttribute('aria-current')).toBe('true');
  });

  it('marks for a phone what its row holds on a wide screen, and keeps three columns beside an open call', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls' });
    await rowOf(/support\.reply/);
    await showColumns(user, 'Tier', 'Attempt', 'Cache', 'TTFT');
    const a = await rowOf(/support\.reply/);
    expect(td(a, 'Started (UTC)').classList.contains('dtbl-aside')).toBe(true);
    for (const h of ['Duration', 'Cost', 'Model', 'Vendor']) expect(td(a, h).className, h).not.toMatch(/hide-phone|dtbl-aside/);
    for (const h of ['Duration', 'Cost', 'Model']) expect(td(a, h).classList.contains('dtbl-named'), h).toBe(false);
    for (const h of ['Tokens', 'Tier', 'Attempt', 'Cache', 'TTFT']) expect(td(a, h).classList.contains('hide-phone'), h).toBe(true);
    const kept = within(table()).getAllByRole('columnheader').filter((h) => h.hasAttribute('data-keep')).map((h) => h.textContent);
    expect(kept).toEqual(['Status', 'Operation', 'Started (UTC)']);            // what stays beside an open call in a window with no more room
  });

  describe('on a phone', () => {
    beforeEach(() => {
      vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    });
    afterEach(() => vi.unstubAllGlobals());

    it('puts a call on two lines: the operation, how it ended, who called and the time, then the model, the duration, the cost and the vendor', async () => {
      const B2 = row({ id: B, call_id: B, operation: 'support.classify', model: 'small-1', vendor: 'fake-b', started_at: '2026-11-23T11:50:00Z', caller: 'ci-bot' });
      renderWithApp({ routes: [only([A2, A1, B2])], hash: '#/calls' });
      const a = await rowOf(/support\.reply/);
      const b = await rowOf(/support\.classify/);
      const cells = (r: HTMLElement) => [...r.children].filter((c) => !c.classList.contains('hide-phone')) as HTMLElement[];
      const label = (c: HTMLElement) => c.querySelector('.dtbl-lbl')?.textContent ?? (c.classList.contains('dtbl-ic') ? 'Status' : 'Operation');
      // The card's order: the mark, the name, the time, then the second line.
      expect(cells(b).map(label)).toEqual(['Status', 'Operation', 'Caller', 'Started (UTC)', 'Model', 'Duration', 'Cost', 'Vendor']);
      expect(td(b, 'Started (UTC)').classList.contains('dtbl-aside')).toBe(true);
      // No cell of the second line shows its label: no line is spent on "Vendor fake-b".
      for (const c of cells(b).slice(4)) expect(c.classList.contains('dtbl-named'), label(c)).toBe(false);
      // The second line is held to one row by the kit (DataTable phoneOneLine).
      expect(b.closest('table')!.classList.contains('one-line')).toBe(true);
      expect(cell(b, 'Vendor').textContent).toBe('fake-b');
      // Who called is on the first line, after the name.
      expect(within(b.querySelector<HTMLElement>('td.dtbl-first')!).getByRole('link', { name: 'ci-bot' }).getAttribute('href')).toBe('#/agents/ci-bot');
      // How the call ended is there too; the vendor is its name alone. A call with no caller says none.
      const name = a.querySelector<HTMLElement>('.dtbl-title .calls-name')!;
      expect(within(name).getByRole('button', { name: 'Fallback: show attempts' })).toBeTruthy();
      expect(cell(a, 'Vendor').textContent).toBe('fake-b');
      expect(a.querySelector('td.dtbl-first')!.classList.contains('dtbl-nil')).toBe(true);
    });

    it('says the zone in the footer, where the cards have no header to say it', async () => {
      renderWithApp({ routes, hash: '#/calls' });
      await rowOf(/support\.reply/);
      expect(days()).toEqual(['Today, Nov 23']);
      expect(more()).toBe('In the last 24 hours · Times in UTC');
    });

    it('has the search and Filters, and the scope in the Filters sheet', async () => {
      const { user } = renderWithApp({ routes, hash: '#/calls' });
      await rowOf(/support\.reply/);
      await waitFor(() => expect(within(bar()).getByRole('button', { name: 'Filters' })).toBeTruthy());
      // The row is folded to the search and Filters: the scope is the sheet's, under "Show".
      expect(bar().classList.contains('fold')).toBe(true);
      expect((bar().children[0] as HTMLElement).dataset.slot).toBe('search');
      await user.click(within(bar()).getByRole('button', { name: 'Filters' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      await user.click(within(within(sheet).getByRole('group', { name: 'Scope' })).getByRole('button', { name: 'Errors' }));
      expect(hashQuery().get('outcome')).toBe('failed');
    });
  });

  it('shows tier, attempt, cache and TTFT when they are turned on, the caller always, and says what the short heads mean', async () => {
    const B2 = row({ id: B, call_id: B, operation: 'support.classify', model: 'small-1', vendor: 'fake-b', started_at: '2026-11-23T11:50:00Z', cache_status: 'hit', stream: true, ttft_ms: 420, caller: 'ci-bot' });
    const { user } = renderWithApp({ routes: [only([A2, A1, B2])], hash: '#/calls' });
    await rowOf(/support\.reply/);
    await showColumns(user, 'Tier', 'Attempt', 'Cache', 'TTFT');
    expect(heads().slice(-5)).toEqual(['Caller', 'Tier', 'Attempt', 'Cache', 'TTFT']);
    const a = await rowOf(/support\.reply/);
    const b = await rowOf(/support\.classify/);
    expect(cell(a, 'Tier').textContent).toBe('1');
    expect(cell(a, 'Attempt').textContent).toBe('2');
    expect(cell(a, 'Cache').textContent).toBe('–');   // off
    expect(cell(a, 'TTFT').textContent).toBe('–');    // not streamed
    expect(cell(b, 'Tier').textContent).toBe('0');
    expect(cell(b, 'Attempt').textContent).toBe('1');
    expect(within(cell(b, 'Vendor')).queryByText('Fallback')).toBeNull();
    expect(cell(b, 'Cache').textContent).toBe('hit');
    expect(cell(b, 'TTFT').textContent).toBe('420\u00a0ms');
    // A caller is a link: an API key's to its agent.
    expect(within(cell(b, 'Caller')).getByRole('link', { name: 'ci-bot' }).getAttribute('href')).toBe('#/agents/ci-bot');
    expect(noteOf('Tier')).toBe('The route tier that answered: 0 is the first choice, 1 the first fallback. Filters, the CLI and the API count it the same way.');
    expect(noteOf('Attempt')).toBe('How many tries the call took. More than 1 means a try failed and bobr tried again or moved on to the next vendor.');
    expect(noteOf('TTFT')).toBe('Time to first token: how long until the first part of the answer arrived. Only a streamed call has one.');
  });

  it("says why a call did not answer beside its vendor, why a locked call's text is not stored, and puts an older call under its day", async () => {
    const R = '0193a1b2-0000-7000-8000-0000000000e1';
    const Z = '0193a1b2-0000-7000-8000-0000000000e2';
    const R1 = row({ id: R, call_id: R, operation: 'support.limited', status: 'refused', error_kind: 'limited', cost_usd: 0, latency_ms: 0, usage: NO_TOKENS, started_at: '2026-11-20T14:03:27Z' });
    const Z1 = row({ id: Z, call_id: Z, operation: 'support.zdr', sensitive: true, privacy: 'zdr', started_at: '2026-11-23T11:45:00Z' });
    renderWithApp({ routes: [only([Z1, C1, F2, F1, R1])], hash: '#/calls' });

    const zdr = await rowOf(/support\.zdr/);
    // The lock is the kit's flag: its word is text in the row, which a phone draws beside the icon and a screen
    // reader reads, and its sentence, said on hover, focus and a press, is the word's description.
    const lock = (r: HTMLElement) => within(r).getByText('Not stored', { selector: '.flag-w' }).closest<HTMLElement>('.term')!;
    const why = (mark: HTMLElement) => document.getElementById(mark.getAttribute('aria-describedby')!)!.textContent;
    expect(lock(zdr).closest('.flag')!.className).toBe('term-w flag calls-lk');
    expect(lock(zdr).querySelector('svg')).toBeTruthy();
    expect(why(lock(zdr))).toBe('Not stored: the call required zero retention, so bobr keeps no text of it');
    expect(zdr.querySelector('.chip.calls-lk, [title^="Not stored"]')).toBeNull();
    const plan = await rowOf(/agents\.plan/);
    expect(why(lock(plan))).toBe('Not stored: its operation is sensitive, so bobr keeps no text of the call');

    // One status everywhere: the mark says Error, the chip beside the vendor says which.
    const failed = await rowOf(/support\.failed/);
    expect(within(failed).getByRole('img', { name: 'Error' }).getAttribute('data-tone')).toBe('fail');
    expect(within(cell(failed, 'Vendor')).getByText('Timeout').classList.contains('fail')).toBe(true);   // its last attempt's
    expect(cell(failed, 'Duration').textContent).toBe('30\u00a0s');
    expect(cell(failed, 'Duration').querySelector('.chip')!.classList.contains('fail')).toBe(true);     // slow
    expect(cell(failed, 'Cost').textContent).toBe('–');
    expect(cell(failed, 'Tokens').textContent).not.toBe('–');           // its attempts sent tokens

    const refused = await rowOf(/support\.limited/);
    expect(within(refused).getByRole('img', { name: 'Refused' }).getAttribute('data-tone')).toBe('warn');
    expect(within(cell(refused, 'Vendor')).getByText("Over bobr's limit").classList.contains('warn')).toBe(true);
    expect(cell(refused, 'Tokens').textContent).toBe('–');
    expect(cell(refused, 'Cost').textContent).toBe('–');
    // The day is the row above; the cell is the time alone, and its tooltip the whole stamp.
    expect(days()).toEqual(['Today, Nov 23', 'Nov 20']);
    expect(cell(refused, 'Started (UTC)').textContent).toBe('14:03:27');
    expect(within(cell(refused, 'Started (UTC)')).getByTitle('Nov 20, 14:03:27 UTC')).toBeTruthy();
  });

  it('opens the attempts in a row under their call, each a link to the call', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls' });
    const a = await rowOf(/support\.reply/);
    expect(screen.getAllByRole('button', { name: /show attempts$/ })).toHaveLength(1);   // only call A has two rows
    // The chip that says the call fell back is the button: no chevron stands after it.
    const toggle = within(cell(a, 'Vendor')).getByRole('button', { name: 'Fallback: show attempts' });
    expect(toggle.querySelector('.chip')!.textContent).toBe('Fallback');
    expect(cell(a, 'Vendor').querySelector('.ibtn')).toBeNull();
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByRole('list', { name: 'Attempts' })).toBeNull();

    await user.click(toggle);
    expect(window.location.hash).toBe('#/calls');   // the button opens the attempts, not the call
    expect(within(cell(a, 'Vendor')).getByRole('button', { name: 'Fallback: hide attempts' }).getAttribute('aria-expanded')).toBe('true');
    const lines = within(screen.getByRole('list', { name: 'Attempts' })).getAllByRole('link');
    expect(lines).toHaveLength(2);
    expect(lines[0].textContent).toContain('Attempt 1');
    expect(lines[0].textContent).toContain('fake-a');
    expect(lines[0].textContent).toContain('Tier 0');
    expect(lines[0].textContent).toContain('180\u00a0ms');
    expect(lines[0].textContent).toContain('$0.0040');
    expect(within(lines[0]).getByRole('img', { name: 'Error' })).toBeTruthy();
    expect(within(lines[0]).getByText('Empty answer').classList.contains('fail')).toBe(true);
    expect(lines[1].textContent).toContain('Attempt 2');
    expect(lines[1].textContent).toContain('fake-b');
    expect(lines[1].textContent).toContain('Tier 1');
    expect(within(lines[1]).getByRole('img', { name: 'Success' })).toBeTruthy();
    expect(rows()).toHaveLength(3);   // the attempts are not rows of the list

    await user.click(lines[0]);
    expect(window.location.hash).toBe(`#/calls/${A}`);
  });

  it('a call with no cost recorded shows a dash in its attempts and on its own page, as its row does', async () => {
    const failed: FixtureRoute[] = [
      { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [F2, F1], next_cursor: '' } }) },
      { method: 'GET', path: `/admin/v1/calls/${F}`, reply: () => ({ body: { call_id: F, attempts: [F1, F2] } }) },
    ];
    const { user } = renderWithApp({ routes: failed, hash: '#/calls' });
    const line = await rowOf(/support\.failed/);
    expect(cell(line, 'Cost').textContent).toBe('–');
    await user.click(within(cell(line, 'Vendor')).getByRole('button', { name: /show attempts$/ }));
    const attempts = within(screen.getByRole('list', { name: 'Attempts' })).getAllByRole('link');
    for (const a of attempts) {
      expect(within(a).getByTitle('No cost recorded').textContent).toBe('–');
      expect(a.textContent).not.toContain('$0.00');
    }
    await user.click(attempts[0]);
    await waitFor(() => expect(document.querySelector('.sd-meta')).not.toBeNull());
    expect(within(document.querySelector<HTMLElement>('.sd-meta')!).getByTitle('No cost recorded').textContent).toBe('–');
    expect(fact('Cost').textContent).toBe('–');
  });

  it("the open call's panel says its cost with the digits its row has: one rule for the column and the panel beside it", async () => {
    // A cost under a dollar has four decimals (the kit's costDecimals): the dearer call's row reads $0.0114, and
    // the panel that opens beside it says the same, in its chip and its facts.
    const call = (n: number, operation: string, cost_usd: number) => {
      const id = `0193a1b2-0000-7000-8000-0000000007${n}0`;
      return row({ id, call_id: id, operation, cost_usd });
    };
    const [dear, cheap] = [call(1, 'cost.dear', 0.0114), call(2, 'cost.cheap', 0.0042)];
    const detailOf = (c: ReturnType<typeof row>, attempts = [c]): FixtureRoute => (
      { method: 'GET', path: `/admin/v1/calls/${c.call_id}`, reply: () => ({ body: { call_id: c.call_id, attempts } }) });
    const list = (rows: ReturnType<typeof row>[]): FixtureRoute => ({ method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: rows, next_cursor: '' } }) });
    const chips = () => within(document.querySelector<HTMLElement>('.cpanel .sd-meta')!);
    const { user } = renderWithApp({ routes: [list([dear, cheap]), detailOf(dear), detailOf(cheap)], hash: '#/calls' });
    const line = await rowOf(/cost\.dear/);
    expect(cell(line, 'Cost').textContent).toBe('$0.0114');
    expect(cell(await rowOf(/cost\.cheap/), 'Cost').textContent).toBe('$0.0042');
    // Each is the kit's cost chip with the column's decimals: the cost icon, digits of one width.
    expect(cell(line, 'Cost').querySelector('.chip')!.className).toBe('chip nums');
    expect(cell(line, 'Cost').querySelector('.chip svg')).not.toBeNull();
    await user.click(line);
    await waitFor(() => expect(document.querySelector('.cpanel .sd-meta')).not.toBeNull());
    expect(chips().getByText('$0.0114')).toBeTruthy();
    expect(chips().queryByText('$0.01')).toBeNull();
    expect(fact('Cost').textContent).toBe('$0.0114');
    cleanup();
    // A column with no cost under a dollar writes two digits, and so does the panel beside it. A cost under a dollar
    // beside them gives the whole column four, and the panel of the dearer call too.
    const [large, round] = [call(3, 'cost.large', 2.5), call(5, 'cost.round', 1.75)];
    const again = renderWithApp({ routes: [list([large, round]), detailOf(large), detailOf(round)], hash: '#/calls' });
    const two = await rowOf(/cost\.large/);
    expect(cell(two, 'Cost').textContent).toBe('$2.50');
    await again.user.click(two);
    await waitFor(() => expect(document.querySelector('.cpanel .sd-meta')).not.toBeNull());
    expect(chips().getByText('$2.50')).toBeTruthy();
    expect(fact('Cost').textContent).toBe('$2.50');
    cleanup();
    const mixed = renderWithApp({ routes: [list([large, dear]), detailOf(large), detailOf(dear)], hash: '#/calls' });
    const four = await rowOf(/cost\.large/);
    expect(cell(four, 'Cost').textContent).toBe('$2.5000');
    await mixed.user.click(four);
    await waitFor(() => expect(document.querySelector('.cpanel .sd-meta')).not.toBeNull());
    expect(chips().getByText('$2.5000')).toBeTruthy();
    expect(fact('Cost').textContent).toBe('$2.5000');
    cleanup();
    // Never more than four: a call of $0.000059 does not give the column six. It reads as under the least four
    // decimals say, with the amount in its chip's tooltip.
    const tiny = call(4, 'cost.tiny', 0.000059);
    renderWithApp({ routes: [list([dear, tiny])], hash: '#/calls' });
    expect(cell(await rowOf(/cost\.dear/), 'Cost').textContent).toBe('$0.0114');
    const least = cell(await rowOf(/cost\.tiny/), 'Cost');
    expect(least.textContent).toBe('<$0.0001');
    expect(least.querySelector('.chip')!.getAttribute('title')).toBe('$0.000059');
  });

  it("the demo's calls have four decimals down the Cost column, and an embedding call reads as under $0.0001", async () => {
    // The demo's embedding calls cost a few thousandths of a cent. The column has one precision, four decimals,
    // and never the six such a call's own two digits take: no "$0.011400" over "$0.000000".
    renderWithApp({ routes: callsDemo, hash: '#/calls' });
    const rows = (await screen.findAllByRole('link', { name: /search\.embed/ })).map((a) => a.closest('tr')!);
    const costs = [...rows[0].closest('tbody')!.querySelectorAll<HTMLElement>('tr')].filter((tr) => tr.children.length === rows[0].children.length).map((tr) => cell(tr, 'Cost').textContent!);
    expect(costs.length).toBeGreaterThan(20);
    expect(costs.filter((c) => !/^(\$[\d,]+\.\d{4}|<\$0\.0001|–)$/.test(c))).toEqual([]);
    expect(costs.some((c) => /^\$\d+\.\d{4}$/.test(c))).toBe(true);
    // An embedding that was not a cache hit cost something, under $0.0001: its chip says so, and its tooltip the amount.
    const embeds = rows.map((tr) => cell(tr, 'Cost')).filter((c) => c.textContent !== '$0.0000' && c.textContent !== '–');
    expect(embeds.length).toBeGreaterThan(0);
    for (const c of embeds) {
      expect(c.textContent).toBe('<$0.0001');
      expect(c.querySelector('.chip')!.getAttribute('title')).toMatch(/^\$0\.0000\d\d$/);
    }
  });

  it("the attempt of an open call says the cost and the vendor's model once each: the cost as the call's own chip has it", async () => {
    const id = '0193a1b2-0000-7000-8000-000000000910';
    const only = row({ id, call_id: id, operation: 'cost.once', vendor_model: 'fake-a/large-1', cost_usd: 0.0114 });
    renderWithApp({ routes: [
      { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [only], next_cursor: '' } }) },
      { method: 'GET', path: `/admin/v1/calls/${id}`, reply: () => ({ body: { call_id: id, attempts: [only] } }) },
    ], hash: `#/calls/${id}` });
    const ledger = within(await screen.findByRole('region', { name: 'Attempts' }));
    const attempt = ledger.getByText('Attempt 1, tier 0').nextElementSibling as HTMLElement;
    const top = document.querySelector<HTMLElement>('.cpanel .sd-meta')!;
    expect(within(top).getByText('$0.0114')).toBeTruthy();
    expect(within(attempt).getByText('$0.0114')).toBeTruthy();
    // The vendor's name for the model starts with the vendor, so it is the vendor's link and the vendor is not said
    // before it.
    expect(within(attempt).getByRole('link', { name: 'fake-a/large-1' }).getAttribute('href')).toBe('#/vendors/fake-a');
    expect(attempt.textContent!.split('fake-a')).toHaveLength(2);
  });

  it('a call that is no row of the list keeps its own cost: the column\'s digits are for the rows', async () => {
    // A call opened from a trace's step, a typed id or a link is often no row of the list under it: older than the
    // range, filtered out, or the list holds nothing. A column of two digits would write $0.0034 as "<$0.01" and
    // $0.0074 as "$0.01"; the panel says the amount as one cost is written, in its chip and among its facts.
    const call = (n: number, operation: string, cost_usd: number) => {
      const id = `0193a1b2-0000-7000-8000-0000000008${n}0`;
      return row({ id, call_id: id, operation, cost_usd });
    };
    const detailOf = (c: ReturnType<typeof row>): FixtureRoute => (
      { method: 'GET', path: `/admin/v1/calls/${c.call_id}`, reply: () => ({ body: { call_id: c.call_id, attempts: [c] } }) });
    const list = (rows: ReturnType<typeof row>[]): FixtureRoute => ({ method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: rows, next_cursor: '' } }) });
    const chips = () => within(document.querySelector<HTMLElement>('.cpanel .sd-meta')!);
    const [small, under, round] = [call(1, 'cost.small', 0.0034), call(2, 'cost.under', 0.0074), call(3, 'cost.round', 2.5)];
    // Over a list that holds nothing.
    renderWithApp({ routes: [list([]), detailOf(small)], hash: `#/calls/${small.call_id}` });
    await waitFor(() => expect(document.querySelector('.cpanel .sd-meta')).not.toBeNull());
    expect(chips().getByText('$0.0034')).toBeTruthy();
    expect(fact('Cost').textContent).toBe('$0.0034');
    cleanup();
    // Over a list of one dearer call, whose column writes two digits.
    renderWithApp({ routes: [list([round]), detailOf(under), detailOf(round)], hash: `#/calls/${under.call_id}` });
    expect(cell(await rowOf(/cost\.round/), 'Cost').textContent).toBe('$2.50');
    await waitFor(() => expect(document.querySelector('.cpanel .sd-meta')).not.toBeNull());
    expect(chips().getByText('$0.0074')).toBeTruthy();
    expect(chips().queryByText('$0.01')).toBeNull();
    expect(fact('Cost').textContent).toBe('$0.0074');
  });

  it('loads more, grouping a new attempt under a call already shown, and counts the calls', async () => {
    const D = '0193a1b2-0000-7000-8000-00000000000d';
    const D1 = row({ id: D, call_id: D, operation: 'search.embed', model: 'embed-1', started_at: '2026-11-23T11:30:00Z' });
    const paged: FixtureRoute = {
      method: 'GET', path: '/admin/v1/calls',
      reply: (req) => (req.query.get('cursor') === 'p2' ? { body: { calls: [A1, D1], next_cursor: '' } } : { body: { calls: [A2, B1, C1], next_cursor: 'p2' } }),
    };
    const { user, calls } = renderWithApp({ routes: [paged], hash: '#/calls' });
    const a = await rowOf(/support\.reply/);
    expect(rows()).toHaveLength(3);
    expect(said()).toBe('3 loaded');                                              // the server has more
    expect(more()).toBe('In the last 24 hours');                                  // the range, beside a count that is not its total
    expect(cell(a, 'Cost').textContent).toBe('$0.0123');
    expect(screen.queryByRole('button', { name: /show attempts$/ })).toBeNull();   // call A has one row loaded

    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(rows()).toHaveLength(4));   // A1 joins call A, D is new
    expect(said()).toBe('4 calls');                         // and that was the last page
    expect(more()).toBe('In the last 24 hours');
    expect(cell(await rowOf(/support\.reply/), 'Cost').textContent).toBe('$0.0163');
    expect(screen.getAllByRole('button', { name: /show attempts$/ })).toHaveLength(1);
    expect(lastList(calls).query.get('cursor')).toBe('p2');
    expect(lastList(calls).query.get('limit')).toBe('100');
    expect(screen.queryByRole('button', { name: /^Load/ })).toBeNull();
    // The button the focus was on is gone: the focus is on the first call the page brought.
    await waitFor(() => expect(document.activeElement).toBe(rows()[3]));
    expect(within(rows()[3]).getByRole('link', { name: 'search.embed' })).toBeTruthy();
  });

  it('opens a call from anywhere on its row, by a press or by Enter, and keeps the filter', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls?q=vendor%3Afake-a' });
    const b = await rowOf(/support\.classify/);
    await user.click(cell(b, 'Tokens'));
    expect(window.location.hash).toBe(`#/calls/${B}?q=vendor%3Afake-a`);
    expect(b.getAttribute('aria-current')).toBe('true');
    const c = await rowOf(/agents\.plan/);
    c.focus();
    await user.keyboard('{Enter}');
    expect(window.location.hash).toBe(`#/calls/${C}?q=vendor%3Afake-a`);
    // A link in a cell is its own: the model's tag opens the model, not the call.
    expect(within(cell(c, 'Model')).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
  });

  it('shows the calls that ended in an error on Errors, not a failed attempt a later vendor recovered, and all again on All', async () => {
    const { user, calls } = renderWithApp({ routes: [only([A2, A1, B1, F2, F1])], hash: '#/calls?q=model%3Alarge-1' });
    await rowOf(/support\.reply/);
    const scope = within(within(bar()).getByRole('group', { name: 'Scope' }));
    expect(scope.getByRole('button', { name: 'All' }).getAttribute('aria-pressed')).toBe('true');
    expect(scope.getAllByRole('button').map((b) => b.textContent)).toEqual(['All', 'Errors']);   // the status mark's word
    await user.click(scope.getByRole('button', { name: 'Errors' }));
    expect(window.location.hash).toBe('#/calls?q=model%3Alarge-1&outcome=failed');   // the address keeps its key
    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(within(await rowOf(/support\.failed/)).getByRole('img', { name: 'Error' })).toBeTruthy();
    expect(said()).toBe('1 call with an error');
    expect(more()).toBe('In the last 24 hours');
    expect(calls.filter((c) => c.path === '/admin/v1/calls').every((c) => !c.query.has('status') && !c.query.has('outcome'))).toBe(true);

    await user.click(scope.getByRole('button', { name: 'All' }));
    expect(window.location.hash).toBe('#/calls?q=model%3Alarge-1');
    expect(await rowOf(/support\.reply/)).toBeTruthy();
  });

  it("keeps a failed attempt as asked by status:error, which is an attempt's, and presses neither scope", async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls?status=error' });
    await rowOf(/support\.reply/);
    expect(lastList(calls).query.get('q')).toBe('status:error');
    expect(within(chips()).getByRole('button', { name: 'Remove filter: Status is Error' })).toBeTruthy();
    expect(within(bar()).getByRole('button', { name: 'Errors' }).getAttribute('aria-pressed')).toBe('false');
    expect(within(bar()).getByRole('button', { name: 'All' }).getAttribute('aria-pressed')).toBe('false');
    // Errors drops the status term, which is an attempt's.
    await user.click(within(bar()).getByRole('button', { name: 'Errors' }));
    expect(window.location.hash).toBe('#/calls?outcome=failed');
  });

  it('shows skeleton rows while the first page loads', async () => {
    let answer: (() => void) | undefined;
    const slow: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => new Promise((resolve) => { answer = () => resolve({ body: { calls: [B1], next_cursor: '' } }); }) };
    renderWithApp({ routes: [slow], hash: '#/calls' });
    const loading = await screen.findByRole('status', { name: 'Loading calls' });
    expect(loading.querySelectorAll('.lbody-skr').length).toBeGreaterThan(3);
    expect(screen.queryByRole('table', { name: 'Calls' })).toBeNull();
    answer!();
    expect(await rowOf(/support\.classify/)).toBeTruthy();
    expect(screen.queryByRole('status', { name: 'Loading calls' })).toBeNull();
  });

  it('says what went wrong when the list does not load, and tries again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/calls',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'The ledger is not reachable.' } } } : { body: { calls: [B1], next_cursor: '' } }),
    };
    const { user } = renderWithApp({ routes: [flaky], hash: '#/calls' });
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Calls did not load');
    expect(alert.textContent).toContain('The ledger is not reachable.');
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await rowOf(/support\.classify/)).toBeTruthy();
  });

  it('keeps the rows when a later page fails, and says so in the footer with Try again', async () => {
    let fail = true;
    const D = '0193a1b2-0000-7000-8000-00000000000d';
    const D1 = row({ id: D, call_id: D, operation: 'search.embed', model: 'embed-1', started_at: '2026-11-23T11:30:00Z' });
    const paged: FixtureRoute = {
      method: 'GET', path: '/admin/v1/calls',
      reply: (req) => {
        if (req.query.get('cursor') !== 'p2') return { body: { calls: [B1, C1], next_cursor: 'p2' } };
        return fail ? { status: 500, body: { error: { code: 'internal', message: 'The ledger is not reachable.' } } } : { body: { calls: [D1], next_cursor: '' } };
      },
    };
    const { user } = renderWithApp({ routes: [paged], hash: '#/calls' });
    await rowOf(/support\.classify/);
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    const foot = await waitFor(() => {
      const f = document.querySelector<HTMLElement>('.lbody-foot [role="alert"]');
      expect(f).toBeTruthy();
      return f!;
    });
    expect(foot.textContent).toBe('The ledger is not reachable.');
    expect(rows()).toHaveLength(2);
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await rowOf(/search\.embed/)).toBeTruthy();
    expect(rows()).toHaveLength(3);
  });

  it('says why the list is empty: an icon, a title, one sentence, one action', async () => {
    const { user, calls } = renderWithApp({ routes: [only([])], hash: '#/calls' });
    expect(await screen.findByText('No calls yet')).toBeTruthy();
    expect(screen.getByText('Calls made through the gateway are listed here, newest first.')).toBeTruthy();
    const empty = screen.getByText('No calls yet').closest('.empty') as HTMLElement;
    expect(empty.querySelector('svg')).toBeTruthy();
    // One action, the way to the first call, and the written quickstart quiet beside it, which leaves the app.
    expect(within(empty).queryAllByRole('button')).toHaveLength(0);
    expect(within(empty).getAllByRole('link').map((l) => [l.textContent, l.getAttribute('href'), l.classList.contains('pri'), l.getAttribute('target')])).toEqual([
      ['Send a call', '#/quickstart', true, null],
      ['Read the quickstart', 'https://github.com/Ken-Technology/bobr/blob/main/docs/quickstart.md', false, '_blank'],
    ]);
    // The empty list offers it, so the header does not offer it a second time.
    expect(screen.getAllByRole('link', { name: 'Send a call' })).toHaveLength(1);
    expect(bar()).toBeTruthy();   // the toolbar stays over an empty list
    // The list is the last 24 hours: "No calls yet" was said only after one request for a call of any time.
    expect(calls.filter(isProbe)).toHaveLength(1);
    expect([...calls.find(isProbe)!.query.keys()]).toEqual(['limit']);

    await user.click(within(bar()).getByRole('button', { name: 'Errors' }));
    expect(await screen.findByText('No errors')).toBeTruthy();
    // Any other empty state leaves the offer to the header.
    expect(screen.getByRole('link', { name: 'Send a call' }).classList.contains('sm')).toBe(true);
    expect(screen.getByText('None of the calls in the last 24 hours ended in an error.')).toBeTruthy();
    expect(calls.filter(isProbe)).toHaveLength(1);   // the scope is a filter: it asks nothing more
    await user.click(screen.getByRole('button', { name: 'Show all calls' }));
    expect(window.location.hash).toBe('#/calls');
    expect(await screen.findByText('No calls yet')).toBeTruthy();
    expect(calls.filter(isProbe)).toHaveLength(2);   // the empty range again: asked again, once

    // A filter that matches nothing is the list body's own state.
    await settle(user, 'op:support.reply');
    expect(await screen.findByText('No calls match')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Send a call' }).classList.contains('sm')).toBe(true);
    expect(screen.getByText('Nothing matches these filters.')).toBeTruthy();
    expect(window.location.hash).toBe('#/calls?q=op%3Asupport.reply');
    expect(calls.filter(isProbe)).toHaveLength(2);   // nor does a filter that matches nothing
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(await screen.findByText('No calls yet')).toBeTruthy();
    expect(window.location.hash).toBe('#/calls');
    await waitFor(() => expect(calls.filter(isProbe)).toHaveLength(3));

    // With no range the sentence names the project, not a range, and the list of all time is its own answer.
    window.location.hash = '#/calls?outcome=failed&range=all';
    expect(await screen.findByText('None of the calls of this project ended in an error.')).toBeTruthy();
    window.location.hash = '#/calls?range=all';
    expect(await screen.findByText('No calls yet')).toBeTruthy();
    expect(calls.filter(isProbe)).toHaveLength(3);
  });

  // ranged answers no call to the list (a request with since or until) and found to the one request without a
  // range, the probe: a project whose calls are all older than the range.
  const ranged = (found: unknown[] | 'down'): FixtureRoute => ({
    method: 'GET', path: '/admin/v1/calls',
    reply: (req) => {
      if (req.query.has('since') || req.query.has('until')) return { body: { calls: [], next_cursor: '' } };
      return found === 'down' ? { status: 500, body: { error: { code: 'internal', message: 'The ledger is not reachable.' } } } : { body: { calls: found, next_cursor: '' } };
    },
  });

  it('a range with no call in it says so and offers a longer one: never the first-run page of a project that has calls', async () => {
    const { user, calls } = renderWithApp({ routes: [ranged([B1])], hash: '#/calls' });
    expect(await screen.findByText('No calls in the last 24 hours')).toBeTruthy();
    expect(screen.getByText('This project has calls outside this range.')).toBeTruthy();
    const empty = screen.getByText('No calls in the last 24 hours').closest('.empty') as HTMLElement;
    expect(empty.querySelector('svg')).toBeTruthy();
    // One action, a button; the offer of a first call stays the header's, small.
    expect(within(empty).getAllByRole('button').map((b) => b.textContent)).toEqual(['Show the last 30 days']);
    expect(within(empty).queryAllByRole('link')).toHaveLength(0);
    expect(screen.getByRole('link', { name: 'Send a call' }).classList.contains('sm')).toBe(true);
    // The first-run page was never drawn, also not while the project was asked for a call of any time.
    expect(screen.queryByText('No calls yet')).toBeNull();
    expect(screen.queryByRole('link', { name: 'Read the quickstart' })).toBeNull();
    expect(calls.filter(isProbe)).toHaveLength(1);
    expect([...calls.find(isProbe)!.query.keys()]).toEqual(['limit']);
    expect(lastList(calls).query.get('since')).toBe('2026-11-22T12:00:00Z');

    await user.click(within(empty).getByRole('button', { name: 'Show the last 30 days' }));
    expect(window.location.hash).toBe('#/calls?range=30d');
    expect(await screen.findByText('No calls in the last 30 days')).toBeTruthy();
    // From the longest range the way on is all time, which lists the call.
    await user.click(screen.getByRole('button', { name: 'Show all time' }));
    expect(window.location.hash).toBe('#/calls?range=all');
    expect(await rowOf(/support\.classify/)).toBeTruthy();
    expect(said()).toBe('1 call');
    expect(screen.queryByText('No calls yet')).toBeNull();
  });

  it('dates with no call in them say "No calls in this range" and offer the last 30 days in their place', async () => {
    const { user } = renderWithApp({ routes: [ranged([B1])], hash: '#/calls?since=2026-11-01&until=2026-11-02&sort=-cost' });
    expect(await screen.findByText('No calls in this range')).toBeTruthy();
    expect(screen.getByText('This project has calls outside this range.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Show the last 30 days' }));
    expect(window.location.hash).toBe('#/calls?range=30d&sort=-cost');   // the dates give way, the sort stays
  });

  it('holds the skeleton while an empty range asks for a call of any time, and says the range when that fails', async () => {
    let answer!: () => void;
    const held = new Promise<void>((resolve) => { answer = resolve; });
    const slow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/calls',
      reply: async (req) => {
        if (req.query.has('since')) return { body: { calls: [], next_cursor: '' } };
        await held;
        return { status: 500, body: { error: { code: 'internal', message: 'The ledger is not reachable.' } } };
      },
    };
    const { calls } = renderWithApp({ routes: [slow], hash: '#/calls' });
    await waitFor(() => expect(calls.filter(isProbe)).toHaveLength(1));
    expect(screen.getByRole('status', { name: 'Loading calls' })).toBeTruthy();
    expect(screen.queryByText('No calls yet')).toBeNull();
    await act(async () => {
      answer();
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    // No answer is not an empty ledger: the page says the range, not "No calls yet", and not the read's error.
    expect(await screen.findByText('No calls in the last 24 hours')).toBeTruthy();
    expect(screen.queryByText('No calls yet')).toBeNull();
    expect(screen.queryByText('The ledger is not reachable.')).toBeNull();
    expect(screen.getByRole('button', { name: 'Show the last 30 days' })).toBeTruthy();
  });

  it('Clear filters clears the search, the scope and the batch job, and keeps the range, the sort, the view and the open call', async () => {
    const views = [sv('slow', '', 'calls', { measures: ['calls'], where: 'latency:>5000', window: '7d' })];
    const { user } = renderWithApp({
      routes: [only([]), viewsRoute(views), ...routes],
      hash: `#/calls/${A}?q=op%3Asupport.reply&outcome=failed&job_id=j1&range=7d&sort=-cost&view=slow`,
    });
    expect(await screen.findByText('No calls match')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(window.location.hash).toBe(`#/calls/${A}?range=7d&sort=-cost&view=slow`);
    expect(await screen.findByText('Where is my order 1042?')).toBeTruthy();   // the call stays open
  });

  it('on a phone the Filters button counts Errors, and its Clear filters shows every call again', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ routes, hash: '#/calls?outcome=failed&range=7d' });
      await user.click(await screen.findByRole('button', { name: 'Filters, 1 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      expect(within(within(sheet).getByRole('group', { name: 'Scope' })).getByRole('button', { name: 'Errors' }).getAttribute('aria-pressed')).toBe('true');
      await user.click(within(sheet).getByRole('button', { name: 'Clear filters' }));
      await waitFor(() => expect(location.hash).toBe('#/calls?range=7d'));
      expect(screen.getByRole('button', { name: 'Filters', hidden: true }).textContent).toBe('Filters');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('offers Send a call in the header of a list with calls, as the one filled button of the page', async () => {
    renderWithApp({ routes, hash: '#/calls' });
    await rowOf(/support\.reply/);
    const send = screen.getByRole('link', { name: 'Send a call' });
    expect(send.getAttribute('href')).toBe('#/quickstart');
    expect(['btn', 'pri', 'sm', 'hide-phone'].filter((c) => !send.classList.contains(c))).toEqual([]);
    expect(send.querySelector('svg')).toBeTruthy();                  // the terminal icon
    expect(send.closest('.hdr-bar .acts')).toBeTruthy();                 // in the header's actions
    expect(document.querySelectorAll('.calls-page .btn.pri')).toHaveLength(1);
  });

  it('has no Send a call in the header while the first page loads or when it failed', async () => {
    let answer!: () => void;
    const held = new Promise<void>((resolve) => { answer = resolve; });
    const slow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/calls',
      reply: async () => {
        await held;
        return { status: 500, body: { error: { code: 'internal', message: 'The ledger is not reachable.' } } };
      },
    };
    renderWithApp({ routes: [slow], hash: '#/calls' });
    expect(await screen.findByRole('status', { name: 'Loading calls' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Send a call' })).toBeNull();
    await act(async () => {
      answer();
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    expect(await screen.findByText('Calls did not load')).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Send a call' })).toBeNull();
  });

  it('offers to load more when no call loaded so far ended in an error', async () => {
    const paged: FixtureRoute = {
      method: 'GET', path: '/admin/v1/calls',
      reply: (req) => (req.query.get('cursor') === 'p2' ? { body: { calls: [F2, F1], next_cursor: '' } } : { body: { calls: [B1, C1], next_cursor: 'p2' } }),
    };
    const { user } = renderWithApp({ routes: [paged], hash: '#/calls?outcome=failed' });
    expect(await screen.findByText('None of the latest 2 calls ended in an error')).toBeTruthy();
    expect(screen.getByText('Older calls are not loaded yet.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await rowOf(/support\.failed/)).toBeTruthy();
  });

  it('hides a column from the columns menu and keeps it hidden, and keeps the row height', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls' });
    await rowOf(/support\.reply/);
    // Tier, Attempt, Cache and TTFT start hidden, so the list fits a 1280px window.
    await user.click(within(bar()).getByRole('button', { name: 'Columns, 4 hidden' }));
    await user.click(await screen.findByRole('checkbox', { name: 'Tokens' }));
    expect(within(table()).queryByRole('columnheader', { name: 'Tokens' })).toBeNull();
    expect(JSON.parse(localStorage.getItem('bobr-cols:calls')!)).toEqual(['tokens']);
    expect(screen.getByRole('button', { name: 'Columns, 5 hidden' })).toBeTruthy();
    // A column that starts hidden is turned on here, and that is kept too.
    expect((screen.getByRole('checkbox', { name: 'Cache' }) as HTMLInputElement).checked).toBe(false);
    await user.click(screen.getByRole('checkbox', { name: 'Cache' }));
    expect(within(table()).getByRole('columnheader', { name: 'Cache' })).toBeTruthy();
    expect(JSON.parse(localStorage.getItem('bobr-cols:calls')!)).toEqual(['tokens', '+cache']);
    expect(screen.getByRole('checkbox', { name: 'Started' })).toBeTruthy();   // its menu name, without the unit
    // The status, the operation and the vendor, which holds the attempts' button, cannot be hidden.
    for (const name of ['Status', 'Operation', 'Vendor']) expect((screen.getByRole('checkbox', { name }) as HTMLInputElement).disabled).toBe(true);
    await user.keyboard('{Escape}');

    expect(table().classList.contains('compact')).toBe(false);
    await user.click(within(bar()).getByRole('button', { name: 'Row height: Comfortable' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Compact' }));
    expect(table().classList.contains('compact')).toBe(true);
    expect(localStorage.getItem('bobr-density:calls')).toBeTruthy();
  });
});

describe('calls: the toolbar', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-23T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('holds the view, the range, the scope, the search, Add filter, the columns and the row height, in that order', async () => {
    renderWithApp({ routes: [...routes, viewsRoute()], hash: '#/calls' });
    await rowOf(/support\.reply/);
    const order = ['View: All calls', 'Time range: Last 24 hours', 'All', 'Errors', 'Search help', 'Add filter', 'Columns, 4 hidden', 'Row height: Comfortable']
      .map((name) => within(bar()).getByRole('button', { name }));
    order.slice(1).forEach((b, i) => expect(order[i].compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING, b.textContent ?? '').toBeTruthy());
    expect(order[3].compareDocumentPosition(search()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();   // the search after the range
    // The search field holds one small control, the kit's key menu: no picker of what the text searches.
    expect(screen.queryByRole('combobox', { name: 'Search in' })).toBeNull();
    expect(bar().querySelector('.srch-field')).toBeNull();
    expect(within(bar()).getAllByRole('button', { name: 'Filter by a field' })).toHaveLength(1);
    // The header has the tabs and nothing else: the Show switch is the toolbar's Scope now, and the tab keeps its name.
    expect(screen.queryByRole('group', { name: 'Show' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'All calls' })).toBeNull();
  });

  it('typing replaces the address and the commit adds one step, so one Back undoes one search', async () => {
    atEnd();
    const { user, calls } = renderWithApp({ routes: [...routes, viewsRoute()], hash: '#/calls?q=vendor%3Afake-a' });
    await rowOf(/support\.reply/);
    const before = history.length;
    for (const [part, q] of [['su', 'vendor:fake-a operation:su*'], ['pp', 'vendor:fake-a operation:supp*']]) {
      await user.type(search(), part);
      await waitFor(() => expect(hashQuery().get('q')).toBe(q));
      expect(history.length, part).toBe(before);
    }
    await waitFor(() => expect(lastList(calls).query.get('q')).toBe('vendor:fake-a operation:supp*'));
    expect(search().value).toBe('supp');
    // The search's own term is in the field, not a chip; the other term is a chip.
    expect(within(chips()).getAllByRole('button', { name: /^Remove filter/ })).toHaveLength(1);
    expect(within(chips()).getByRole('button', { name: 'Remove filter: Vendor is fake-a' })).toBeTruthy();
    await user.keyboard('{Enter}');
    expect(history.length).toBe(before + 1);
    expect(location.hash).toBe('#/calls?q=vendor%3Afake-a%20operation%3Asupp*');
    await user.clear(search());
    await waitFor(() => expect(hashQuery().get('q')).toBe('vendor:fake-a'));
  });

  it('searches the operation with a plain word, and shows the start of another field as a chip', async () => {
    renderWithApp({ routes: [...routes, viewsRoute()], hash: '#/calls?q=operation%3Asupp*' });
    await rowOf(/support\.reply/);
    expect(search().value).toBe('supp');
    expect(screen.queryByRole('button', { name: /^Remove filter/ })).toBeNull();   // the search's term is in the field, not a chip
    cleanup();
    // A model by its start is a filter like any other: a chip in words, and the field stays empty.
    renderWithApp({ routes: [...routes, viewsRoute()], hash: '#/calls?q=model%3Alar*' });
    await rowOf(/support\.reply/);
    expect(search().value).toBe('');
    expect(within(chips()).getAllByRole('button', { name: /^Remove filter/ }).map((b) => b.getAttribute('aria-label'))).toEqual(['Remove filter: Model starts with lar']);
  });

  it('narrows to a model or a caller by its start through the key menu, which the Search in picker did', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls' });
    await rowOf(/support\.reply/);
    await user.click(within(bar()).getByRole('button', { name: 'Filter by a field' }));
    await user.click(within(screen.getByRole('menu', { name: 'Filter by a field' })).getByRole('menuitem', { name: /^Model/ }));
    expect(search().value).toBe('model:');
    await user.paste('lar*');
    await user.keyboard('{Enter}');
    expect(window.location.hash).toBe('#/calls?q=model%3Alar*');
    await waitFor(() => expect(lastList(calls).query.get('q')).toBe('model:lar*'));
    expect(within(chips()).getByRole('button', { name: 'Remove filter: Model starts with lar' })).toBeTruthy();
    expect(search().value).toBe('');
    // The help says what a plain word searches, now that no picker does.
    await user.click(within(bar()).getByRole('button', { name: 'Search help' }));
    expect((await screen.findByRole('dialog', { name: 'Search help' })).textContent).toContain('A plain word finds the calls whose operation starts with it.');
  });

  it('takes terms typed in the search on Enter, with the dates and the batch job as their own keys', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls' });
    await rowOf(/support\.reply/);
    const asked = () => calls.filter((c) => c.path === '/admin/v1/calls').length;
    const then = asked();
    await user.click(search());
    await user.paste('model:small-1 tier:1 since:2026-11-20');
    // A term is not a filter until it is settled: a pause does not apply it.
    await new Promise((r) => setTimeout(r, 400));
    expect(window.location.hash).toBe('#/calls');
    expect(asked()).toBe(then);
    await user.keyboard('{Enter}');
    expect(window.location.hash).toBe('#/calls?q=model%3Asmall-1%20tier%3A1&since=2026-11-20');
    await waitFor(() => expect(lastList(calls).query.get('q')).toBe('model:small-1 tier:1'));
    expect(lastList(calls).query.get('since')).toBe('2026-11-20T00:00:00Z');
    expect(lastList(calls).query.has('model')).toBe(false);
    expect(search().value).toBe('');   // the terms are filters now, not a search
    expect(within(bar()).getByRole('button', { name: /^Time range: .*Nov 20/ })).toBeTruthy();

    await settle(user, 'job_id:j1 cost:>0.01');
    expect(window.location.hash).toBe('#/calls?q=model%3Asmall-1%20tier%3A1%20cost%3A%3E0.01&since=2026-11-20&job_id=j1');
    await waitFor(() => expect(lastList(calls).query.get('job_id')).toBe('j1'));
    // The batch job is a chip like any term, and removing the chip drops it.
    await user.click(within(chips()).getByRole('button', { name: 'Remove filter: Batch job is j1' }));
    expect(hashQuery().has('job_id')).toBe(false);
  });

  it('checks since and until before sending, and shows why under the field', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls' });
    await rowOf(/support\.reply/);
    const asked = calls.filter((c) => c.path === '/admin/v1/calls').length;
    await settle(user, 'since:yesterday');
    expect((await screen.findByRole('alert')).textContent).toBe('since takes a date (2026-11-20) or a time.');
    expect(search().getAttribute('aria-invalid')).toBe('true');
    expect(window.location.hash).toBe('#/calls');
    expect(calls.filter((c) => c.path === '/admin/v1/calls')).toHaveLength(asked);
    // Changing the text takes the error away.
    await user.clear(search());
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('says a filter the server refuses in one line under the field, and keeps the rows', async () => {
    // The server lists every key it has: three lines of them. The page says the key, once.
    const message = 'unknown key colour; the keys are attempt, cache, caller';
    const strict: FixtureRoute = {
      method: 'GET', path: '/admin/v1/calls',
      reply: (req) => (req.query.get('q') ? { status: 400, body: { error: { code: 'invalid', message } } } : { body: { calls: [A2, A1, B1], next_cursor: '' } }),
    };
    const { user } = renderWithApp({ routes: [strict], hash: '#/calls' });
    await rowOf(/support\.reply/);
    // Typed, colour:red is text to search for; only a link can bring it as a filter.
    window.location.hash = '#/calls?q=colour%3Ared';
    expect((await screen.findByRole('alert')).textContent).toBe('colour is not a filter key.');
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    expect(screen.queryByText(/the keys are/)).toBeNull();
    expect(search().getAttribute('aria-invalid')).toBe('true');
    expect(rows()).toHaveLength(2);
    // The refused term is a chip, as typed; removing it lists again.
    await user.click(within(chips()).getByRole('button', { name: /^Remove filter: .*colour/ }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(window.location.hash).toBe('#/calls');
  });

  it('says a range the server refuses in the list\'s place, with a way to reset it: never the first-run state', async () => {
    const message = 'since must be an RFC 3339 time, like 2026-01-02T15:04:05Z';
    const strict: FixtureRoute = {
      method: 'GET', path: '/admin/v1/calls',
      reply: (req) => (req.query.get('since') === 'yesterday' ? { status: 400, body: { error: { code: 'invalid', message } } } : { body: { calls: [A2, A1, B1], next_cursor: '' } }),
    };
    const { user, calls } = renderWithApp({ routes: [strict], hash: '#/calls?since=yesterday' });
    const state = (await screen.findByText('This range was refused')).closest('.empty')!;
    expect(state.querySelector('.empty-b')?.textContent).toBe(message);
    // Not a project with no call: no "No calls yet", no "Send a call" in the list's place, and no look for a
    // call of any time. The header keeps its button.
    expect(screen.queryByText('No calls yet')).toBeNull();
    expect(within(state as HTMLElement).queryByRole('link', { name: 'Send a call' })).toBeNull();
    expect(screen.getAllByRole('link', { name: 'Send a call' })).toHaveLength(1);
    expect(calls.filter(isProbe)).toHaveLength(0);
    // The sentence is said once, in the list's place: the search holds nothing that is wrong.
    expect(screen.queryByRole('alert')).toBeNull();
    expect(search().hasAttribute('aria-invalid')).toBe(false);
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
    expect(within(bar()).getByRole('button', { name: 'Time range: Since yesterday UTC' })).toBeTruthy();

    await user.click(within(state as HTMLElement).getByRole('button', { name: 'Reset the range' }));
    expect(window.location.hash).toBe('#/calls');
    await rowOf(/support\.reply/);
    expect(screen.queryByText('This range was refused')).toBeNull();
  });

  it('a refused range with a filter beside it keeps the filter through the reset, and errors only is no "No errors"', async () => {
    const message = 'until must be an RFC 3339 time, like 2026-01-02T15:04:05Z';
    const strict: FixtureRoute = {
      method: 'GET', path: '/admin/v1/calls',
      reply: (req) => (req.query.get('until') === 'soon' ? { status: 400, body: { error: { code: 'invalid', message } } } : { body: { calls: [A2, A1, B1], next_cursor: '' } }),
    };
    const { user } = renderWithApp({ routes: [strict], hash: '#/calls?q=vendor%3Afake-a&until=soon&outcome=failed' });
    const state = (await screen.findByText('This list was refused')).closest('.empty')!;
    expect(state.querySelector('.empty-b')?.textContent).toBe(message);
    expect(screen.queryByText('No errors')).toBeNull();
    expect(screen.queryByText('No calls match')).toBeNull();
    await user.click(within(state as HTMLElement).getByRole('button', { name: 'Reset the range' }));
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a&outcome=failed');
  });

  it('searches for a typed word with a colon that is no filter key: no error, no chip', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls' });
    await rowOf(/support\.reply/);
    // An operation named llama3:8b.
    await settle(user, 'llama3:8b');
    expect(window.location.hash).toBe('#/calls?q=operation%3Allama3%3A8b*');
    await waitFor(() => expect(lastList(calls).query.get('q')).toBe('operation:llama3:8b*'));
    expect(search().value).toBe('llama3:8b');                                       // the search, as typed
    expect(screen.queryByRole('alert')).toBeNull();
    expect(search().hasAttribute('aria-invalid')).toBe(false);
    expect(screen.queryByRole('button', { name: /^Remove filter/ })).toBeNull();
    // colour:red is no key of the filter either: it is searched for, not refused before it is sent.
    await user.clear(search());
    await settle(user, 'colour:red');
    expect(window.location.hash).toBe('#/calls?q=operation%3Acolour%3Ared*');
    expect(search().value).toBe('colour:red');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByRole('button', { name: /^Remove filter/ })).toBeNull();
  });

  it('applies a word with a colon that is no key as it is typed, and waits for Enter on the start of a term', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls' });
    await rowOf(/support\.reply/);
    await user.click(search());
    await user.paste('llama3:8b');
    await waitFor(() => expect(hashQuery().get('q')).toBe('operation:llama3:8b*'));   // a search: it applies on a pause
    await user.clear(search());
    await waitFor(() => expect(window.location.hash).toBe('#/calls'));
    // status: is a key of the filter with no value yet: half a term, which a pause does not apply.
    await user.paste('status:');
    await new Promise((r) => setTimeout(r, 400));
    expect(window.location.hash).toBe('#/calls');
    expect(screen.queryByRole('alert')).toBeNull();
    await user.paste('error');
    await user.keyboard('{Enter}');
    expect(window.location.hash).toBe('#/calls?q=status%3Aerror');
    expect(within(chips()).getByRole('button', { name: 'Remove filter: Status is Error' })).toBeTruthy();
  });

  it('keeps every cell of a row on one line with the columns\' own nowrap', async () => {
    renderWithApp({ routes, hash: '#/calls' });
    const r = await rowOf(/support\.reply/);
    // The kit's class for a nowrap column, on every cell: no rule of the screen finds the table by its name.
    expect([...r.children].every((cell) => cell.classList.contains('dtbl-nw'))).toBe(true);
    expect(r.children.length).toBeGreaterThan(8);
  });

  it('has the key menu in the search field: a pick writes a filter key and its colon, and Enter makes the chip', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls' });
    await rowOf(/support\.reply/);
    await user.click(within(bar()).getByRole('button', { name: 'Filter by a field' }));
    const menu = screen.getByRole('menu', { name: 'Filter by a field' });
    // The keys Add filter offers, in its order, each in words with what it writes; the keys that are only typed
    // (op, finish_reason) are in the help.
    expect(within(menu).getAllByRole('menuitem').map((r) => r.textContent)).toEqual([
      'Statusstatus:', 'Operationoperation:', 'Modelmodel:', 'Vendorvendor:', 'Callercaller:', 'Groupgroup:', 'Tiertier:', 'Attemptattempt:',
      'Cachecache:', 'Error kinderror:', 'Costcost:', 'Durationlatency:', 'TTFTttft:', 'Tokenstokens:', 'Tenanttenant:', 'Payerpayer:',
      'Trace idtrace_id:', 'Sessionsession_id:', 'Batch jobjob_id:',
    ]);
    await user.click(within(menu).getByRole('menuitem', { name: /^Vendor/ }));
    expect(search().value).toBe('vendor:');
    expect(document.activeElement).toBe(search());
    // The key and its colon are half a term: a pause applies nothing.
    await new Promise((r) => setTimeout(r, 400));
    expect(window.location.hash).toBe('#/calls');
    await user.paste('fake-a');
    await user.keyboard('{Enter}');
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a');
    expect(within(chips()).getByRole('button', { name: 'Remove filter: Vendor is fake-a' })).toBeTruthy();
    expect(search().value).toBe('');
  });

  it('refuses a key left with its colon and no value: said under the field, nothing applied, nothing written to the address', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls' });
    await rowOf(/support\.reply/);
    const asked = lists(calls).length;
    const steps = history.length;
    const unchanged = () => {
      expect(window.location.hash).toBe('#/calls');
      expect(history.length).toBe(steps);
      expect(lists(calls)).toHaveLength(asked);
      expect(screen.queryByText('No calls match')).toBeNull();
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
    await pickKey(/^Vendor/);
    await user.tab();
    expect((await screen.findByRole('alert')).textContent).toBe('Vendor needs a value.');
    expect(search().value).toBe('vendor:');
    unchanged();
    // Opening the key menu again leaves the field too: it is no search for "operation:vendor:*".
    await user.click(search());
    await user.clear(search());
    await pickKey(/^Model/);
    await user.click(within(bar()).getByRole('button', { name: 'Filter by a field' }));
    expect((await screen.findByRole('alert')).textContent).toBe('Model needs a value.');
    unchanged();
    await user.keyboard('{Escape}');
    // A key that is only typed, a key the page reads itself, and a key to leave out: the same.
    for (const [typed, says] of [['op:', 'Operation needs a value.'], ['since:', 'Since needs a value.'], ['-vendor:', 'Vendor needs a value.'], ['billing status:', 'Status needs a value.']]) {
      await user.clear(search());
      await settle(user, typed);
      expect((await screen.findByRole('alert')).textContent).toBe(says);
      expect(search().value).toBe(typed);
      unchanged();
    }
    // With its value the term is a filter like any other.
    await user.clear(search());
    await settle(user, 'status:error');
    expect(window.location.hash).toBe('#/calls?q=status%3Aerror');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(search().value).toBe('');
  });

  it('names a typed key in words on its chip, as it names the keys Add filter offers', async () => {
    renderWithApp({ routes, hash: '#/calls?q=finish_reason%3Alength%20op%3Asupport.reply%20latency%3A%3E%3D3000' });
    await screen.findByRole('toolbar', { name: 'Calls' });
    expect(within(chips()).getAllByRole('button', { name: /^Remove filter/ }).map((b) => b.getAttribute('aria-label'))).toEqual([
      'Remove filter: Finish reason is length', 'Remove filter: Operation is support.reply', 'Remove filter: Duration ≥ 3.0\u00a0s',
    ]);
  });

  it('opens a call id typed in the search, in any case, and keeps the filters', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls?q=vendor%3Afake-a' });
    await rowOf(/support\.reply/);
    await settle(user, C.toUpperCase());
    expect(window.location.hash).toBe(`#/calls/${C}?q=vendor%3Afake-a`);
    await waitFor(() => expect(within(pane('input')).getByText('Not stored')).toBeTruthy());   // call C's panel, not its row's lock
    expect(search().value).toBe('');   // the id does not stay in the field
    expect(calls.some((c) => c.path === '/admin/v1/calls' && (c.query.get('q') ?? '').toLowerCase().includes(C))).toBe(false);
    expect(lastList(calls).query.get('q')).toBe('vendor:fake-a');
  });

  it('Add filter starts on the failed ones and writes the same text the search would', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls' });
    await rowOf(/support\.reply/);
    await user.click(within(bar()).getByRole('button', { name: 'Add filter' }));
    const pop = await screen.findByRole('dialog', { name: 'Add filter' });
    expect((within(pop).getByRole('combobox', { name: 'Field' }) as HTMLSelectElement).value).toBe('status');
    expect((within(pop).getByRole('combobox', { name: 'Value' }) as HTMLSelectElement).value).toBe('error');
    await user.click(within(pop).getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(window.location.hash).toBe('#/calls?q=status%3Aerror'));
    expect(within(chips()).getByRole('button', { name: 'Remove filter: Status is Error' })).toBeTruthy();
  });

  it('a second term of the search\'s shape is a chip: the field shows one term, and every other one can be seen and removed', async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls?q=operation%3Asupp*%20operation%3Azzz*%20vendor%3Afake-a&job_id=j1' });
    await screen.findByRole('toolbar', { name: 'Calls' });
    expect(search().value).toBe('supp');
    const labels = () => within(chips()).getAllByRole('button', { name: /^Remove filter/ }).map((b) => b.getAttribute('aria-label'));
    expect(labels()).toEqual(['Remove filter: Operation starts with zzz', 'Remove filter: Vendor is fake-a', 'Remove filter: Batch job is j1']);
    await user.click(within(chips()).getByRole('button', { name: 'Remove filter: Operation starts with zzz' }));
    await waitFor(() => expect(hashQuery().get('q')).toBe('operation:supp* vendor:fake-a'));
    expect(search().value).toBe('supp');
    // Clear all leaves the field's own term, and nothing else.
    await user.click(within(chips()).getByRole('button', { name: 'Clear all' }));
    await waitFor(() => expect(window.location.hash).toBe('#/calls?q=operation%3Asupp*'));
  });

  it('reads old links: one parameter per facet, tier counted from 1, and the drill-through with dates', async () => {
    const { calls } = renderWithApp({ routes, hash: '#/calls?operation=support.reply&tier=2&since=2026-11-20&until=2026-11-21' });
    await rowOf(/support\.reply/);
    expect(lastList(calls).query.get('q')).toBe('operation:support.reply tier:1');
    expect(lastList(calls).query.get('since')).toBe('2026-11-20T00:00:00Z');
    expect(lastList(calls).query.get('until')).toBe('2026-11-21T00:00:00Z');
    expect(within(chips()).getByRole('button', { name: 'Remove filter: Operation is support.reply' })).toBeTruthy();
    // The dates are the range chip's picked option.
    expect(within(bar()).getByRole('button', { name: /^Time range: .*Nov 20.*Nov 21/ })).toBeTruthy();
  });

  it('takes a custom range from the range chip: From and To, in UTC, become the dates of the address', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls?q=vendor%3Afake-a&range=7d' });
    await rowOf(/support\.reply/);
    await user.click(within(bar()).getByRole('button', { name: 'Time range: Last 7 days' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Custom range' }));
    fireEvent.change(screen.getByLabelText('From'), { target: { value: '2026-11-20T08:00' } });
    fireEvent.change(screen.getByLabelText('To'), { target: { value: '2026-11-21T08:00' } });
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    // The dates replace the range and keep the filter.
    await waitFor(() => expect(lastList(calls).query.get('since')).toBe('2026-11-20T08:00:00Z'));
    expect(lastList(calls).query.get('until')).toBe('2026-11-21T08:00:00Z');
    const place = new URLSearchParams(window.location.hash.split('?')[1]);
    expect([place.get('q'), place.get('since'), place.get('until'), place.get('range')]).toEqual(['vendor:fake-a', '2026-11-20T08:00:00Z', '2026-11-21T08:00:00Z', null]);
    expect(within(bar()).getByRole('button', { name: /^Time range: .*Nov 20.*Nov 21/ })).toBeTruthy();
  });

  it('lists the last 24 hours with no range in the address, a range counted from now, and every call on All time', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/calls?q=vendor%3Afake-a' });
    await rowOf(/support\.reply/);
    // No range in the address is the last 24 hours, counted from now.
    expect(lastList(calls).query.get('since')).toBe('2026-11-22T12:00:00Z');
    expect(lastList(calls).query.has('until')).toBe(false);
    expect(within(bar()).getByRole('button', { name: 'Time range: Last 24 hours' })).toBeTruthy();
    expect([said(), more()]).toEqual(['3 calls', 'In the last 24 hours']);
    // Dates take the range's place, and a range picked after them takes theirs.
    window.location.hash = '#/calls?q=vendor%3Afake-a&since=2026-11-20';
    await waitFor(() => expect(lastList(calls).query.get('since')).toBe('2026-11-20T00:00:00Z'));
    await user.click(within(bar()).getByRole('button', { name: /^Time range:/ }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last 7 days' }));
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a&range=7d');
    await waitFor(() => expect(lastList(calls).query.get('since')).toBe('2026-11-16T12:00:00Z'));
    expect([said(), more()]).toEqual(['3 calls', 'In the last 7 days']);
    // All time is written in the address: a link with no range is not it.
    await user.click(within(bar()).getByRole('button', { name: 'Time range: Last 7 days' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'All time' }));
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a&range=all');
    await waitFor(() => expect(lastList(calls).query.has('since')).toBe(false));
    expect(within(bar()).getByRole('button', { name: 'Time range: All time' })).toBeTruthy();
    expect([said(), more()]).toEqual(['3 calls', undefined]);
    // The last 24 hours is the default: picking it writes no range.
    await user.click(within(bar()).getByRole('button', { name: 'Time range: All time' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last 24 hours' }));
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a');
    await waitFor(() => expect(lastList(calls).query.get('since')).toBe('2026-11-22T12:00:00Z'));
    expect(within(bar()).getByRole('button', { name: 'Time range: Last 24 hours' })).toBeTruthy();
  });

  it('sorts the loaded calls from a header, in the address, and asks the server nothing new', async () => {
    // Newest first, as the server answers: the cheap slow one, the dear fast one, then the one between.
    const call = (n: number, operation: string, over: Record<string, unknown>) => {
      const id = `0193a1b2-0000-7000-8000-0000000005${n}0`;
      return row({ id, call_id: id, operation, ...over });
    };
    const slow = call(1, 'sort.slow', { cost_usd: 0.001, latency_ms: 9000, started_at: '2026-11-23T11:58:00Z' });
    const dear = call(2, 'sort.dear', { cost_usd: 0.5, latency_ms: 100, started_at: '2026-11-23T11:50:00Z' });
    const mid = call(3, 'sort.mid', { cost_usd: 0.02, latency_ms: 1000, started_at: '2026-11-22T13:40:00Z' });
    const { user, calls } = renderWithApp({ routes: [only([slow, dear, mid])], hash: '#/calls?q=vendor%3Afake-a' });
    await rowOf(/sort\.slow/);
    const head = (name: string) => within(table()).getByRole('columnheader', { name });
    const press = (name: string) => user.click(within(head(name)).getByRole('button', { name }));
    const sorts = () => within(table()).getAllByRole('columnheader').filter((h) => h.hasAttribute('aria-sort')).map((h) => [headWords(h), h.getAttribute('aria-sort')]);
    // Started, Duration and Cost sort, and no other head does.
    expect(within(table().querySelector('thead')!).getAllByRole('button').map((b) => b.textContent)).toEqual(['Started (UTC)', 'Duration', 'Cost']);
    expect(listed()).toEqual(['sort.slow', 'sort.dear', 'sort.mid']);
    expect(sorts()).toEqual([['Started (UTC)', 'descending']]);
    expect(days()).toEqual(['Today, Nov 23', 'Yesterday, Nov 22']);
    const asked = lists(calls).length;

    // The first press on Cost is the highest first.
    await press('Cost');
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a&sort=-cost');
    expect(listed()).toEqual(['sort.dear', 'sort.mid', 'sort.slow']);
    expect(sorts()).toEqual([['Cost', 'descending']]);
    // Out of the order of time the days are mixed: no day rows, and every row has its date.
    expect(days()).toEqual([]);
    expect(cell(await rowOf(/sort\.mid/), 'Started (UTC)').textContent).toBe('Nov 22, 13:40:00');
    await press('Cost');
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a&sort=cost');
    expect(listed()).toEqual(['sort.slow', 'sort.mid', 'sort.dear']);
    expect(sorts()).toEqual([['Cost', 'ascending']]);

    await press('Duration');
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a&sort=-duration');
    expect(listed()).toEqual(['sort.slow', 'sort.mid', 'sort.dear']);
    expect(sorts()).toEqual([['Duration', 'descending']]);
    await press('Duration');
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a&sort=duration');
    expect(listed()).toEqual(['sort.dear', 'sort.mid', 'sort.slow']);

    // The sort stays when a call opens, and the peek's place and its moves follow the order on screen.
    await user.click(within(await rowOf(/sort\.mid/)).getByRole('link', { name: 'sort.mid' }));
    expect(window.location.hash).toBe(`#/calls/${mid.id}?q=vendor%3Afake-a&sort=duration`);
    expect(document.querySelector('.cpanel .pk-pos')!.textContent).toBe('2 of 3');
    await user.keyboard('j');
    await waitFor(() => expect(window.location.hash).toBe(`#/calls/${slow.id}?q=vendor%3Afake-a&sort=duration`));
    expect(document.querySelector('.cpanel .pk-pos')!.textContent).toBe('3 of 3');
    await user.keyboard('{Escape}');
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a&sort=duration');

    // Started from another column is newest first, the default: the address names no sort, and the days are back.
    await press('Started (UTC)');
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a');
    expect(listed()).toEqual(['sort.slow', 'sort.dear', 'sort.mid']);
    expect(sorts()).toEqual([['Started (UTC)', 'descending']]);
    expect(days()).toEqual(['Today, Nov 23', 'Yesterday, Nov 22']);
    expect(cell(await rowOf(/sort\.mid/), 'Started (UTC)').textContent).toBe('13:40:00');
    await press('Started (UTC)');
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a&sort=started');
    expect(listed()).toEqual(['sort.mid', 'sort.dear', 'sort.slow']);
    expect(sorts()).toEqual([['Started (UTC)', 'ascending']]);
    // Every order was of the calls already loaded: the list was asked once.
    expect(lists(calls)).toHaveLength(asked);
  });

  it('reads the sort from the address, and a sort it does not have as newest first', async () => {
    renderWithApp({ routes, hash: '#/calls?sort=-cost' });
    await rowOf(/support\.reply/);
    expect(listed()[0]).toBe('support.reply');                       // $0.02, over two calls of $0.01
    expect(within(table()).getByRole('columnheader', { name: 'Cost' }).getAttribute('aria-sort')).toBe('descending');
    expect(days()).toEqual([]);
    window.location.hash = '#/calls?sort=tokens';
    await waitFor(() => expect(days()).toEqual(['Today, Nov 23']));
    expect(within(table()).getByRole('columnheader', { name: 'Started (UTC)' }).getAttribute('aria-sort')).toBe('descending');
    expect(listed()).toEqual(['support.reply', 'support.classify', 'agents.plan']);
  });

  it('opens a saved view of this page, and a later change keeps it open, marked as changed', async () => {
    const views = [sv('slow', '', 'calls', { measures: ['calls'], where: 'latency:>5000', window: '7d' }), sv('costs', 'ana@example.com', 'dashboard', {}),
      sv('old', '', 'calls', { measures: ['calls'], where: 'vendor:fake-a' })];
    const { user, calls } = renderWithApp({ routes: [...routes, viewsRoute(views)], hash: '#/calls?q=status%3Aerror&range=24h&outcome=failed' });
    await screen.findByRole('toolbar', { name: 'Calls' });
    const menu = await openViews(user, 'View: All calls, changed');   // a filter and a range: not every call
    expect(within(menu).queryByText('Costs')).toBeNull();             // another page's view is not listed here
    await user.click(within(menu).getByRole('button', { name: 'Slow' }));
    await waitFor(() => expect(window.location.hash).toBe('#/calls?q=latency%3A%3E5000&range=7d&view=slow'));   // a view holds no All / Errors
    expect(within(bar()).getByRole('button', { name: 'View: Slow' })).toBeTruthy();
    // Errors is not part of a view; a filter is.
    await user.click(within(bar()).getByRole('button', { name: 'Errors' }));
    expect(hashQuery().get('view')).toBe('slow');
    expect(within(bar()).getByRole('button', { name: 'View: Slow' })).toBeTruthy();
    // The chip's word for the latency key is the column's: Duration.
    await user.click(within(bar()).getByRole('button', { name: 'Remove filter: Duration > 5.0\u00a0s' }));
    expect(hashQuery().get('view')).toBe('slow');
    expect(await within(bar()).findByRole('button', { name: 'View: Slow, changed' })).toBeTruthy();
    expect(calls.some((c) => c.method === 'PUT')).toBe(false);
    // A view saved with no window and no dates is one of all time, as it was when it was saved: it opens so.
    await user.click(within(await openViews(user, 'View: Slow, changed')).getByRole('button', { name: 'Old' }));
    await waitFor(() => expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a&range=all&view=old'));
    expect(within(bar()).getByRole('button', { name: 'View: Old' })).toBeTruthy();
    expect(within(bar()).getByRole('button', { name: 'Time range: All time' })).toBeTruthy();
    // The default view opens the calls of the last 24 hours, with no filter.
    await user.click(within(await openViews(user, 'View: Old')).getByRole('button', { name: 'All calls' }));
    await waitFor(() => expect(window.location.hash).toBe('#/calls'));
    expect(within(bar()).getByRole('button', { name: 'Time range: Last 24 hours' })).toBeTruthy();
  });

  it('a view in the address that no saved view has is not open: the picker shows the default and the address loses it, in place', async () => {
    atEnd();
    const views = [sv('slow', '', 'calls', { measures: ['calls'], where: 'latency:>5000', window: '7d' }), sv('costs', 'ana@example.com', 'dashboard', {})];
    renderWithApp({ routes: [...routes, viewsRoute(views)], hash: `#/calls/${A}?q=status%3Aerror&view=gone` });
    const before = history.length;
    await screen.findByRole('toolbar', { name: 'Calls' });
    // The rest of the address stays, the open call too, and Back does not return to the unknown name.
    await waitFor(() => expect(window.location.hash).toBe(`#/calls/${A}?q=status%3Aerror`));
    expect(history.length).toBe(before);
    expect(within(bar()).getByRole('button', { name: 'View: All calls, changed' })).toBeTruthy();
    expect(within(bar()).getByRole('button', { name: 'All calls · Last 24 hours' })).toBeTruthy();
    expect(screen.queryByText(/Gone/)).toBeNull();
    // This page never had such a view, so it does not say one was deleted.
    expect(screen.queryByText(/was deleted/)).toBeNull();
    // A name only another page's view has is not a view of this list either.
    window.location.hash = '#/calls?view=costs';
    await waitFor(() => expect(window.location.hash).toBe('#/calls'));
    expect(within(bar()).getByRole('button', { name: 'View: All calls' })).toBeTruthy();
    // A saved view's name stays.
    window.location.hash = '#/calls?q=latency%3A%3E5000&range=7d&view=slow';
    expect(await within(bar()).findByRole('button', { name: 'View: Slow' })).toBeTruthy();
    expect(hashQuery().get('view')).toBe('slow');
  });

  it('keeps the view the address names while the saved views cannot be read', async () => {
    const down: FixtureRoute = { method: 'GET', path: '/admin/v1/views', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'The views did not load.' } } }) };
    renderWithApp({ routes: [...routes, down], hash: '#/calls?view=slow' });
    await rowOf(/support\.reply/);
    expect(await within(bar()).findByRole('button', { name: 'View: Slow' })).toBeTruthy();
    expect(window.location.hash).toBe('#/calls?view=slow');
  });

  it('saves the list as a view with its filter and its range, and says so', async () => {
    let views: unknown[] = [];
    const put: FixtureRoute = {
      method: 'PUT', path: /^\/admin\/v1\/views\/([^/?]+)/,
      reply: (req, m) => {
        views = [sv(m![1], 'ana@example.com', 'calls', JSON.parse(req.body!).query)];
        return { body: {} };
      },
    };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views } }) };
    // No range in the address: the view keeps the default one by its name, the last 24 hours.
    const { user, calls } = renderWithApp({ routes: [...routes, put, list], hash: '#/calls?q=status%3Aerror&outcome=failed' });
    await screen.findByRole('toolbar', { name: 'Calls' });
    const sent = () => calls.filter((c) => c.method === 'PUT');
    await user.click(within(await openViews(user, 'View: All calls, changed')).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'Errors');
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(sent()).toHaveLength(1));
    expect(sent()[0].path).toBe('/admin/v1/views/errors');
    // A new view is stored only if no view has the name: the write says so.
    expect(JSON.parse(sent()[0].body!)).toEqual({ page: 'calls', query: { measures: ['calls'], where: 'status:error', window: '24h' }, expected_absent: true });
    // A toast is a sentence, verb first, with a period.
    expect(await screen.findByText('Saved the view errors.')).toBeTruthy();
    await waitFor(() => expect(hashQuery().get('view')).toBe('errors'));
    expect(hashQuery().get('outcome')).toBe('failed');   // the list stays as it was
    expect(hashQuery().has('range')).toBe(false);
    expect(await within(bar()).findByRole('button', { name: 'View: Errors' })).toBeTruthy();   // open, and not changed
  });

  it("refuses a name another page's view or a dashboard has, before it is sent", async () => {
    const views = [sv('costs', 'ana@example.com', 'dashboard', {}), sv('cost-by-operation', '', 'analytics', { measures: ['cost_usd'], by: ['operation'] })];
    const { user, calls } = renderWithApp({ routes: [...routes, viewsRoute(views)], hash: '#/calls' });
    await rowOf(/support\.reply/);
    await user.click(within(await openViews(user)).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    const name = within(form).getByRole('textbox', { name: 'Name' });
    await user.type(name, 'Costs');
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect(form.textContent).toContain('Costs is a dashboard. Pick another name.');
    await user.clear(name);
    await user.type(name, 'cost-by-operation');
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect(form.textContent).toContain('Cost by operation is a saved chart view. Pick another name.');
    expect(calls.some((c) => c.method === 'PUT')).toBe(false);
  });

  it('deletes a view, says so, and closes it when it was the open one', async () => {
    let views: unknown[] = [sv('errors', 'ana@example.com', 'calls', { measures: ['calls'], where: 'status:error' })];
    const del: FixtureRoute = {
      method: 'DELETE', path: /^\/admin\/v1\/views\/([^/?]+)(\?shared=true)?$/,
      reply: (_req, m) => {
        views = [];
        return { body: { name: m![1], deleted: true } };
      },
    };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views } }) };
    // The view holds no window: it is open, unchanged, on all time.
    const { user, calls } = renderWithApp({ routes: [...routes, del, list], hash: '#/calls?q=status%3Aerror&range=all&view=errors' });
    await rowOf(/support\.reply/);
    const gone = () => calls.filter((c) => c.method === 'DELETE').map((c) => c.path);
    const menu = await openViews(user, 'View: Errors');
    await user.click(within(menu).getByRole('button', { name: 'Delete Errors' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' })); // the picker asks first
    await waitFor(() => expect(gone()).toEqual(['/admin/v1/views/errors']));
    expect(await within(document.querySelector<HTMLElement>('.toasts')!).findByText('Deleted the view errors.')).toBeTruthy();
    await waitFor(() => expect(hashQuery().get('view')).toBeNull());
    expect(hashQuery().get('q')).toBe('status:error');   // the list stays as it was
    expect(hashQuery().get('range')).toBe('all');
  });

  it('saves a new view only where none is stored: one a colleague saved under the name since stays, until the person asks to replace it', async () => {
    const views: SavedView[] = [];
    const { user, calls } = renderWithApp({ routes: [...routes, ...viewFixtures(views)], hash: '#/calls?q=status%3Aerror' });
    await rowOf(/support\.reply/);
    // A colleague saves the shared view Errors after this page read the list.
    views.push(kept('errors', '', 'vendor:fake-a', '2026-11-23T11:00:00Z'));
    await user.click(within(await openViews(user, 'View: All calls, changed')).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'Errors');
    await user.click(within(form).getByRole('checkbox', { name: 'Shared' }));
    // The page's list has no Errors, so the form asks nothing.
    const read = viewReads(calls);
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect((await within(form).findByRole('alert')).textContent).toBe('A view named Errors was saved since this page read the list: pick another name or replace it.');
    // The write was one that only creates, and theirs is as they saved it.
    const mine = { page: 'calls', query: { measures: ['calls'], where: 'status:error', window: '24h' } };
    expect(viewWrites(calls)).toEqual([['PUT', '/admin/v1/views/errors?shared=true', '', { ...mine, expected_absent: true }]]);
    expect(views[0].query.where).toBe('vendor:fake-a');
    expect(screen.queryByText(/^Saved the view/)).toBeNull();
    expect(hashQuery().has('view')).toBe(false);
    // The list is read again, to word the refusal and for the page, and holds their view. The button is still Save:
    // the form asks only when it is pressed, and only an agreed Replace writes over their view.
    await waitFor(() => expect(viewReads(calls)).toBeGreaterThanOrEqual(read + 2));
    await act(async () => undefined);
    expect(within(form).queryByText('Replace Errors?')).toBeNull();
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect(await within(form).findByText('Replace Errors?')).toBeTruthy();
    expect(viewWrites(calls)).toHaveLength(1);
    await user.click(within(form).getByRole('button', { name: 'Replace' }));
    expect(await screen.findByText('Saved the view errors.')).toBeTruthy();
    expect(viewWrites(calls).at(-1)).toEqual(['PUT', '/admin/v1/views/errors?shared=true', '', mine]);
    expect(views[0].query.where).toBe('status:error');
  });

  it('saves changes only over the view this page read: one stored again since stays, until the person saves again', async () => {
    const views = [kept('errors', 'ana@example.com', 'status:error')];
    const { user, calls } = renderWithApp({ routes: [...routes, ...viewFixtures(views)], hash: '#/calls?q=status%3Aerror%20tier%3A1&range=all&view=errors' });
    await rowOf(/support\.reply/);
    // The view is stored again in another tab after this page read it.
    views[0] = { ...views[0], query: { measures: ['calls'], where: 'vendor:fake-a' }, updated_at: '2026-11-23T11:00:00Z' };
    const menu = await openViews(user, 'View: Errors, changed');
    await user.click(within(menu).getByRole('button', { name: 'Save changes' }));
    expect((await within(menu).findByRole('alert')).textContent)
      .toBe('Someone changed the view Errors since this page read it. Save changes again to replace what it holds now, or save this page as a new view.');
    // The write named the updated_at this page read, and what is stored is as the other tab left it.
    const mine = { page: 'calls', query: { measures: ['calls'], where: 'status:error tier:1' } };
    expect(viewWrites(calls)).toEqual([['PUT', '/admin/v1/views/errors', '', { ...mine, expected_updated_at: '2026-11-20T09:00:00Z' }]]);
    expect(views[0].query.where).toBe('vendor:fake-a');
    expect(screen.queryByText(/^Saved the view/)).toBeNull();
    // The list was read again, so a second Save changes names what the view holds now, and goes through.
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/views').length).toBeGreaterThanOrEqual(3));
    await act(async () => undefined);
    await user.click(within(menu).getByRole('button', { name: 'Save changes' }));
    expect(await screen.findByText('Saved the view errors.')).toBeTruthy();
    expect(viewWrites(calls).at(-1)).toEqual(['PUT', '/admin/v1/views/errors', '', { ...mine, expected_updated_at: '2026-11-23T11:00:00Z' }]);
    expect(views[0].query.where).toBe('status:error tier:1');
  });

  it('does not make a view again that was deleted since this page read it: Save changes says it is gone', async () => {
    const views = [kept('errors', 'ana@example.com', 'status:error')];
    const { user, calls } = renderWithApp({ routes: [...routes, ...viewFixtures(views)], hash: '#/calls?q=status%3Aerror%20tier%3A1&range=all&view=errors' });
    await rowOf(/support\.reply/);
    const menu = await openViews(user, 'View: Errors, changed');
    // Deleted in another tab.
    views.splice(0, 1);
    await user.click(within(menu).getByRole('button', { name: 'Save changes' }));
    expect((await within(menu).findByRole('alert')).textContent).toBe('The view Errors was deleted since this page read it. Save this page as a new view to keep it.');
    expect(viewWrites(calls).map((w) => w[3])).toEqual([{ page: 'calls', query: { measures: ['calls'], where: 'status:error tier:1' }, expected_updated_at: '2026-11-20T09:00:00Z' }]);
    expect(views).toEqual([]);
    // The list is read again: no view is open, and the list stays as it was.
    await waitFor(() => expect(hashQuery().get('view')).toBeNull());
    expect(hashQuery().get('q')).toBe('status:error tier:1');
    // The picker said it: no second line says it again.
    await waitFor(() => expect(viewReads(calls)).toBeGreaterThanOrEqual(3));
    await act(async () => undefined);
    expect(screen.queryByText('The view errors was deleted.')).toBeNull();
  });

  it('lets go of a view saved here and deleted elsewhere when the list is read again, with one line, and keeps the filters', async () => {
    const views = [kept('slow', '', 'latency:>5000')];
    const kit = viewFixtures(views);
    const list = kit.find((r) => r.method === 'GET')!;
    // gone is a view someone deletes just before the list is next read.
    let gone: string | undefined;
    const raced: FixtureRoute = { ...list, reply: (req, m) => {
      views.splice(0, views.length, ...views.filter((v) => v.name !== gone));
      return list.reply(req, m);
    } };
    const { user, calls } = renderWithApp({ routes: [...routes, raced, ...kit], hash: '#/calls?q=status%3Aerror&range=7d' });
    await rowOf(/support\.reply/);
    const toasts = () => within(document.querySelector<HTMLElement>('.toasts')!);
    const saveAs = async (button: string, name: string) => {
      await user.click(within(await openViews(user, button)).getByRole('button', { name: 'Save current as a view' }));
      const form = await screen.findByRole('form', { name: 'Save view' });
      await user.type(within(form).getByRole('textbox', { name: 'Name' }), name);
      await user.click(within(form).getByRole('button', { name: 'Save' }));
    };
    // The person saves the page as a view of their own, which opens it, and the list read after the save holds it.
    const read = viewReads(calls);
    await saveAs('View: All calls, changed', 'Errors');
    expect(await within(bar()).findByRole('button', { name: 'View: Errors' })).toBeTruthy();
    expect(window.location.hash).toBe('#/calls?q=status%3Aerror&range=7d&view=errors');
    await waitFor(() => expect(viewReads(calls)).toBeGreaterThan(read));
    await act(async () => undefined);
    expect(hashQuery().get('view')).toBe('errors');
    // It is deleted in another tab. The page reads the list again when the person deletes another view here.
    views.splice(views.findIndex((v) => v.name === 'errors'), 1);
    const menu = await openViews(user, 'View: Errors');
    await user.click(within(menu).getByRole('button', { name: 'Delete Slow' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' }));
    // The address lets go of the name in place; the filter and the range stay as they are, and one line says why.
    await waitFor(() => expect(window.location.hash).toBe('#/calls?q=status%3Aerror&range=7d'));
    expect(within(bar()).getByRole('button', { name: 'View: All calls, changed' })).toBeTruthy();
    expect(await toasts().findByText('The view errors was deleted.')).toBeTruthy();
    expect(toasts().getAllByText(/The view errors was/)).toHaveLength(1);
    await user.keyboard('{Escape}');
    // A view deleted before the list was read after its save: that read does not hold it, and it is let go the same way.
    gone = 'errors-2';
    await saveAs('View: All calls, changed', 'Errors 2');
    expect(await toasts().findByText('Saved the view errors-2.')).toBeTruthy();
    expect(await toasts().findByText('The view errors-2 was deleted.')).toBeTruthy();
    await waitFor(() => expect(window.location.hash).toBe('#/calls?q=status%3Aerror&range=7d'));
    expect(within(bar()).getByRole('button', { name: 'View: All calls, changed' })).toBeTruthy();
    expect(views).toEqual([]);
  });

  // The open view is remembered by its owner and its name. A name the person's own view and the project's share
  // opens whichever the list holds, so a list read again may hold only the other one: the page then lets go of
  // the name, and no Save changes lands on a view the person did not open.
  const sharedPuts = (calls: ApiRequest[]) => viewWrites(calls).filter((w) => w[0] === 'PUT' && w[2] === 'shared=true');
  const rereadByDelete = async (user: UserEvent, button: string) => {
    const menu = await openViews(user, button);
    await user.click(within(menu).getByRole('button', { name: 'Delete Slow' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' }));
    return menu;
  };

  it("never saves changes over the project's view after the person's own view of that name is gone: the page lets go of the name with one line", async () => {
    const views = [kept('errors', 'ana@example.com', 'status:error'), kept('errors', '', 'vendor:fake-a'), kept('slow', '', 'latency:>5000')];
    const { user, calls } = renderWithApp({ routes: [...routes, ...viewFixtures(views)], hash: '#/calls?q=status%3Aerror%20tier%3A1&range=all&view=errors' });
    await rowOf(/support\.reply/);
    expect(within(bar()).getByRole('button', { name: 'View: Errors, changed' })).toBeTruthy();
    // The person's own Errors is deleted in another tab. This page reads the list again when a view is deleted here.
    views.splice(0, 1);
    const menu = await rereadByDelete(user, 'View: Errors, changed');
    const toasts = () => within(document.querySelector<HTMLElement>('.toasts')!);
    expect(await toasts().findByText('Your own view errors was deleted.')).toBeTruthy();
    expect(toasts().getAllByText(/view errors was/)).toHaveLength(1);
    // The address lets go of the name in place, and the filter and the range stay.
    expect(window.location.hash).toBe('#/calls?q=status%3Aerror%20tier%3A1&range=all');
    expect(within(bar()).getByRole('button', { name: 'View: All calls, changed' })).toBeTruthy();
    // No view is open: the project's Errors is a row like any other, and nothing offers to save over it.
    expect(within(menu).queryByRole('button', { name: 'Save changes' })).toBeNull();
    expect(within(menu).queryByRole('button', { name: 'Errors, changed' })).toBeNull();
    expect(within(menu).getByRole('button', { name: 'Errors' }).getAttribute('aria-current')).toBeNull();
    // What is left is a save as a new view, which stores only where no view is.
    await user.click(within(menu).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'Errors');
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect(await toasts().findByText('Saved the view errors.')).toBeTruthy();
    const mine = { page: 'calls', query: { measures: ['calls'], where: 'status:error tier:1' } };
    expect(viewWrites(calls).at(-1)).toEqual(['PUT', '/admin/v1/views/errors', '', { ...mine, expected_absent: true }]);
    // The project's view was never written, and holds what it held.
    expect(sharedPuts(calls)).toEqual([]);
    expect(views.find((v) => v.name === 'errors' && v.owner === '')!.query.where).toBe('vendor:fake-a');
  });

  it("lets go of the project's view too when the person's own of that name was made since: Save changes never lands on the one they did not open", async () => {
    const views = [kept('errors', '', 'vendor:fake-a'), kept('slow', '', 'latency:>5000')];
    const { user, calls } = renderWithApp({ routes: [...routes, ...viewFixtures(views)], hash: '#/calls?q=vendor%3Afake-a%20tier%3A1&range=all&view=errors' });
    await rowOf(/support\.reply/);
    expect(within(bar()).getByRole('button', { name: 'View: Errors, changed' })).toBeTruthy();
    // The person saves a view of their own named Errors in another tab.
    views.push(kept('errors', 'ana@example.com', 'status:error', '2026-11-23T11:00:00Z'));
    const menu = await rereadByDelete(user, 'View: Errors, changed');
    const toasts = () => within(document.querySelector<HTMLElement>('.toasts')!);
    expect(await toasts().findByText("Your own view errors now opens in place of the project's.")).toBeTruthy();
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a%20tier%3A1&range=all');
    expect(within(bar()).getByRole('button', { name: 'View: All calls, changed' })).toBeTruthy();
    expect(within(menu).queryByRole('button', { name: 'Save changes' })).toBeNull();
    expect(viewWrites(calls).filter((w) => w[0] === 'PUT')).toEqual([]);
    expect(views.find((v) => v.owner === 'ana@example.com')!.query.where).toBe('status:error');
  });

  it("opens a view of the person's own saved under the project's name as their own at once, before the list holds it", async () => {
    const views = [kept('errors', '', 'vendor:fake-a')];
    const kit = viewFixtures(views);
    const list = kit.find((r) => r.method === 'GET')!;
    // The list read after the save is held back until the test lets it go.
    let hold: Promise<void> | undefined;
    const slow: FixtureRoute = { ...list, reply: async (req, m) => {
      await hold;
      return list.reply(req, m);
    } };
    const { user, calls } = renderWithApp({ routes: [...routes, slow, ...kit], hash: '#/calls?q=status%3Aerror&range=all' });
    await rowOf(/support\.reply/);
    await user.click(within(await openViews(user, 'View: All calls, changed')).getByRole('button', { name: 'Save current as a view' }));
    const form = await screen.findByRole('form', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'Errors');
    let release = () => undefined as void;
    hold = new Promise((done) => {
      release = done;
    });
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Saved the view errors.')).toBeTruthy();
    // The page's list still holds only the project's Errors. The open view is the one just saved, which that
    // list does not hold: nothing is lit, and nothing offers to save over the project's.
    await user.click(within(bar()).getByRole('button', { name: 'Remove filter: Status is Error' }));
    const menu = await openViews(user, /^View: Errors/);
    expect(within(menu).queryByRole('button', { name: 'Save changes' })).toBeNull();
    expect(within(within(menu).getByRole('group', { name: 'Presets and shared' })).getByRole('button', { name: 'Errors' }).getAttribute('aria-current')).toBeNull();
    // The list comes back with both: the person's own is the open one, and Save changes writes it.
    release();
    await user.click(await within(menu).findByRole('button', { name: 'Save changes' }));
    await waitFor(() => expect(viewWrites(calls)).toHaveLength(2));
    expect(viewWrites(calls).map((w) => [w[0], w[1], w[2]])).toEqual([['PUT', '/admin/v1/views/errors', ''], ['PUT', '/admin/v1/views/errors', '']]);
    expect(sharedPuts(calls)).toEqual([]);
    expect(screen.queryByText(/view errors (was|now)/)).toBeNull();
  });

  it("deletes only the view this page read, and takes the person's own view that is gone as deleted, never the project's of its name", async () => {
    const views = [kept('errors', 'ana@example.com', 'status:error'), kept('errors', '', 'vendor:fake-a'), kept('slow', '', 'latency:>5000')];
    const { user, calls } = renderWithApp({ routes: [...routes, ...viewFixtures(views)], hash: '#/calls?q=status%3Aerror&range=all&view=errors' });
    await rowOf(/support\.reply/);
    // A colleague stores the shared view Slow again after this page read it.
    views[2] = { ...views[2], query: { measures: ['calls'], where: 'latency:>9000' }, updated_at: '2026-11-23T11:00:00Z' };
    const menu = await openViews(user, 'View: Errors');
    await user.click(within(menu).getByRole('button', { name: 'Delete Slow' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' }));
    expect((await within(menu).findByRole('alert')).textContent).toBe('Someone changed the view Slow since this page read it. Look at what it holds now, then delete it again.');
    expect(viewWrites(calls)).toEqual([['DELETE', '/admin/v1/views/slow', 'shared=true&expected_updated_at=2026-11-20T09%3A00%3A00Z', undefined]]);
    expect(views).toHaveLength(3);
    expect(screen.queryByText(/^Deleted the view/)).toBeNull();
    // The person's own Errors is deleted in another tab, and the project has an Errors too. Its delete here finds
    // nothing of theirs: that is a delete done, and nothing asks for the project's view.
    views.splice(0, 1);
    await user.click(within(within(menu).getByRole('group', { name: 'Yours' })).getByRole('button', { name: 'Delete Errors' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' }));
    expect(await within(document.querySelector<HTMLElement>('.toasts')!).findByText('The view errors was already deleted.')).toBeTruthy();
    expect(viewWrites(calls).at(-1)).toEqual(['DELETE', '/admin/v1/views/errors', 'expected_updated_at=2026-11-20T09%3A00%3A00Z', undefined]);
    expect(views.map((v) => [v.name, v.owner])).toEqual([['errors', ''], ['slow', '']]);
    // It was the open view: the address lets go of it, and Yours lists it no more.
    await waitFor(() => expect(hashQuery().get('view')).toBeNull());
    await waitFor(() => expect(within(within(menu).getByRole('group', { name: 'Yours' })).queryByRole('button', { name: 'Delete Errors' })).toBeNull());
    expect(within(within(menu).getByRole('group', { name: 'Presets and shared' })).getByRole('button', { name: 'Errors' })).toBeTruthy();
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
  // opened shows an open call's attributes, where the row Trace is.
  const opened = async (user: UserEvent) => {
    await screen.findByText('Where is my order 1042?');
    await pick(user, 'Attributes');
  };
  // The id is the kit's id chip: a button that copies it, named with the whole id however it is cut on screen.
  const idChip = (id: string) => within(line()).getByRole('button', { name: `Copy the trace id ${id}` });
  // links are the line's links in order: the words, the address, and where each opens.
  const links = () => [...line().querySelectorAll('a')].map((l) => [l.textContent, l.getAttribute('href'), l.getAttribute('target'), l.getAttribute('rel')]);

  it("shows the trace id, Open trace to bobr's own view, and the project's tool beside it", async () => {
    const { calls, user } = renderWithApp({
      routes: traceRoutes(settings(200, { observability: { trace_url: 'http://localhost:16686/trace/{trace_id}' } })),
      hash: `#/calls/${A}`,
    });
    await opened(user);
    // The tool's link comes with the settings: it opens the tool in a new tab, named by its host.
    const tool = await screen.findByRole('link', { name: 'Open in localhost:16686' });
    expect(tool.getAttribute('title')).toBe('Opens in a new tab');
    // Open trace is bobr's own trace view, first, in this tab, with the template set or not.
    expect(links()).toEqual([
      ['Open trace', `#/traces/t/${TRACE}`, null, null],
      ['Open in localhost:16686', `http://localhost:16686/trace/${TRACE}`, '_blank', 'noopener noreferrer'],
    ]);
    expect(idChip(TRACE).classList.contains('idchip')).toBe(true);
    expect(idChip(TRACE).textContent).toBe(TRACE);
    expect(fact('Trace').contains(line())).toBe(true);               // a row like any other: its label, then the id

    // The screen reads the settings once, not once per call.
    window.location.hash = `#/calls/${C}`;
    // Call C's panel, on the tab that was open.
    await waitFor(() => expect(within(strip()).getByRole('tab', { name: /^Attributes/ }).getAttribute('aria-selected')).toBe('true'));
    await waitFor(() => expect(fact('Call id').textContent).toBe(C));
    expect(idChip(C2.trace_id)).toBeTruthy();
    expect(links()).toEqual([
      ['Open trace', `#/traces/t/${C2.trace_id}`, null, null],
      ['Open in localhost:16686', `http://localhost:16686/trace/${C2.trace_id}`, '_blank', 'noopener noreferrer'],
    ]);
    expect(calls.filter((c) => c.path === '/admin/v1/objects/settings/project')).toHaveLength(1);
  });

  it("Open trace opens bobr's view without a template, and is the line's one link", async () => {
    const { user } = renderWithApp({ routes: traceRoutes(settings(200, {}, 0)), hash: `#/calls/${A}` });
    await opened(user);
    expect(idChip(TRACE)).toBeTruthy();
    // The id itself copies: there is no Copy button beside it.
    expect(within(line()).getAllByRole('button')).toHaveLength(1);
    expect(links()).toEqual([['Open trace', `#/traces/t/${TRACE}`, null, null]]);
    expect(line().textContent).toBe(`${TRACE}Open trace`);
  });

  it.each([['not-a-trace-id'], ['4BF92F3577B34DA6A3CE929D0E0E4736']])('only a trace id of 32 lowercase hex opens bobr\'s view: %s', async (odd) => {
    const { user } = renderWithApp({
      routes: [{ method: 'GET', path: `/admin/v1/calls/${A}`, reply: () => ({ body: { call_id: A, attempts: [A1, A2].map((r) => ({ ...r, trace_id: odd })) } }) },
        ...traceRoutes(settings(200, {}, 0))],
      hash: `#/calls/${A}`,
    });
    await opened(user);
    expect(idChip(odd).textContent).toBe(odd);
    expect(line().querySelector('a')).toBeNull();
  });

  it('copies the trace id from the id itself, and says so', async () => {
    const { user } = renderWithApp({ routes: traceRoutes(settings(200, {}, 0)), hash: `#/calls/${A}` });
    await opened(user);
    await user.click(idChip(TRACE));
    expect(await navigator.clipboard.readText()).toBe(TRACE);
    expect(await within(line()).findByRole('button', { name: `Copied ${TRACE}` })).toBeTruthy();
    expect(within(line()).getAllByRole('button')).toHaveLength(1);
  });

  it("a template that is not http or https adds no link: Open trace opens bobr's view", async () => {
    const { calls, user } = renderWithApp({ routes: traceRoutes(settings(200, { observability: { trace_url: 'javascript:alert(1)/{trace_id}' } })), hash: `#/calls/${A}` });
    await opened(user);
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/objects/settings/project')).toBe(true));
    expect(idChip(TRACE)).toBeTruthy();
    expect(links()).toEqual([['Open trace', `#/traces/t/${TRACE}`, null, null]]);
  });

  it('a failed settings read still shows the panel', async () => {
    const { calls, user } = renderWithApp({ routes: traceRoutes(settings(500, {})), hash: `#/calls/${A}` });
    await opened(user);
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/objects/settings/project')).toBe(true));
    expect(idChip(TRACE)).toBeTruthy();
    expect(links()).toEqual([['Open trace', `#/traces/t/${TRACE}`, null, null]]);
    expect(screen.queryByText('The settings store is not reachable.')).toBeNull();
    expect(within(table()).getAllByRole('link', { name: /support\.reply|agents\.plan/ })).toHaveLength(2); // the list still works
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
    // The answer has a tab of its own; the thinking is apart, in a section that starts folded.
    await pick(user, 'Output');
    expect(screen.getByText('Order 1042 left the warehouse today.').closest('.sd-think, [hidden]')).toBeNull();
    const thinking = screen.getByRole('region', { name: 'Thinking' });
    expect(within(thinking).getByRole('button', { name: 'Thinking' }).getAttribute('aria-expanded')).toBe('false');
    expect(screen.getByText('The order number is in the question.').closest('.fsec-body[hidden]')!.closest('section')).toBe(thinking);
    expect(document.querySelector('.cpanel details')).toBeNull();
    const ledger = within(screen.getByRole('region', { name: 'Attempts' }));
    expect(within(ledger.getByText('Attempt 1, tier 0').nextElementSibling as HTMLElement).getByText('Empty answer')).toBeTruthy();   // the failed first attempt
    expect(ledger.getByText('Attempt 2, tier 1')).toBeTruthy();      // the second attempt's tier, counted from 0 as the list counts it
    expect(fact('Started').textContent).toBe('Nov 23, 11:58:00 UTC');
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

    // Beside the open panel the scope switch is a select. The list loads again under the panel.
    await user.selectOptions(within(bar()).getByRole('combobox', { name: 'Scope' }), 'Errors');
    expect(await screen.findByText('No errors')).toBeTruthy();
    expect(screen.getByText('Where is my order 1042?')).toBeTruthy();
    expect(parseRequest).not.toHaveBeenCalled();
    expect(parseResponse).not.toHaveBeenCalled();
  });

  it('never asks for the text of a sensitive call', async () => {
    const { calls } = renderWithApp({ routes, hash: `#/calls/${C}` });
    await screen.findByRole('region', { name: 'Attempts' });
    expect(within(pane('input')).getByText('Not stored')).toBeTruthy();   // the panel's note, not the row's lock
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
    // The wire comes with the levels, which can answer after the call: wait for it. A field that says the level again
    // is not drawn after it: it is the line's tooltip, so the row says the level once.
    const line = await screen.findByTitle('Sent as reasoning_effort: high');
    expect(line.textContent).toBe('Thinking: asked max, sent high');
    expect(screen.queryByText(/reasoning_effort/)).toBeNull();
  });

  it('draws the field its vendor was sent where it says more than the level: a budget of tokens', async () => {
    const T = '0193a1b2-0000-7000-8000-0000000000d3';
    const T1 = row({ id: T, call_id: T, operation: 'agents.plan', thinking_asked: 'high', thinking_sent: 'high', started_at: '2026-11-23T11:20:00Z' });
    const levels = { models: [{ name: 'large-1', model: 'large-1', levels: ['low', 'medium', 'high'], vendors: [
      { vendor: 'fake-a', vendor_model: 'a-large', tier: 0, lane: 'sync', sends: [{ level: 'high', sent: 'high', word: 'High', wire: 'thinking.budget_tokens: 16384' }] },
    ] }] };
    renderWithApp({
      routes: [
        { method: 'GET', path: `/admin/v1/calls/${T}`, reply: () => ({ body: { call_id: T, attempts: [T1] } }) },
        { method: 'GET', path: '/admin/v1/thinking/levels', reply: () => ({ body: levels }) },
        ...routes,
      ],
      hash: `#/calls/${T}`,
    });
    expect((await screen.findByText('thinking.budget_tokens: 16384')).parentElement!.textContent).toBe('Thinking: high thinking.budget_tokens: 16384');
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
    expect(await screen.findByText('Thinking: asked max, sent high')).toBeTruthy();
    await act(async () => {
      answer();
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    const line = screen.getByText('Thinking: asked max, sent high');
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
    expect((await screen.findByTitle('Sent as reasoning_effort: xhigh')).textContent).toBe('Thinking: max, sent as xhigh');
    expect(screen.getByTitle('Sent as output_config.effort: high').textContent).toBe('Thinking: asked max, sent high');
    expect(screen.queryByText('other: max')).toBeNull();
  });

  it('draws no thinking line for an attempt that asked no level', async () => {
    const { calls } = renderWithApp({ routes, hash: `#/calls/${C}` });
    expect(within(await screen.findByRole('region', { name: 'Attempts' })).getByText('1.5 s')).toBeTruthy();
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/thinking/levels')).toBe(true));
    expect(screen.queryByText(/^Thinking:/)).toBeNull();
    expect(document.querySelector('.cpanel .sd-at-th')).toBeNull();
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

  it('shows each attempt, the facts and the tokens as rows, and tool calls as boxes', async () => {
    const { user } = renderWithApp({ routes: detail, hash: `#/calls/${D}` });
    expect(await screen.findByText('lookup_order')).toBeTruthy();
    const ledger = within(screen.getByRole('region', { name: 'Attempts' }));
    const first = within(ledger.getByText('Attempt 1, tier 0').nextElementSibling as HTMLElement);
    expect(first.getByText('Rate limit (429)').classList.contains('fail')).toBe(true);
    expect(first.getByText('180 ms')).toBeTruthy();
    expect(screen.getByText('Slow down, please.')).toBeTruthy();
    expect(within(ledger.getByText('Attempt 2, tier 1').nextElementSibling as HTMLElement).getByText('1.1 s')).toBeTruthy();
    // The attributes are rows, a label and a value each, as on a span's step: no tile and no run of small facts.
    await pick(user, 'Attributes');
    const rowsOf = (list: Element) => [...list.querySelectorAll(':scope > dt')].map((t) => [t.textContent, t.nextElementSibling!.textContent]);
    expect(rowsOf(pane('attributes').querySelector('.pfacts')!)).toEqual([
      ['Started', 'Nov 23, 11:58:00 UTC'], ['Call id', D], ['Duration', '1.5\u00a0s'],   // 400 ms to the second attempt, then 1.1 s
      ['Cost', '$0.0200'], ['Variant', 'b'], ['Prompt', 'reply v8'], ['Tenant', 'tenant-a'], ['Entity', 'ticket-7'], ['Paid by', 'Operator'],
    ]);
    // A record in a row is its link, as everywhere.
    expect(within(fact('Prompt')).getByRole('link', { name: 'reply' }).getAttribute('href')).toBe('#/prompts/reply');
    expect(within(fact('Tenant')).getByRole('link', { name: 'tenant-a' }).getAttribute('href')).toBe('#/tenants/tenant-a');
    expect(pane('attributes').querySelector('.tiles, .stat')).toBeNull();
    // The tokens are rows too, a row a kind.
    const tokens = screen.getByRole('region', { name: 'Tokens' });
    expect(rowsOf(tokens.querySelector('.ptoks')!)).toEqual([
      ['Input', '900'], ['Cached', '0'], ['Output', '40'], ['Thinking', '0'], ['Cache writes', '1,500'],
    ]);
    // What the vendor itself reported is a section under them, folded until it is asked for.
    const usage = within(tokens).getByRole('region', { name: "Vendor's usage" });
    expect(within(usage).getByRole('button', { name: "Vendor's usage" }).getAttribute('aria-expanded')).toBe('false');
    expect(usage.querySelector('.fsec-body')!.hasAttribute('hidden')).toBe(true);
    expect(document.querySelector('.cpanel details')).toBeNull();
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
    // The four tabs. A tab says how much its panel holds: three messages; an answer that is no messages has none to
    // count; fourteen facts (the nine rows and five kinds of tokens); no score, which is no number.
    expect(within(strip()).getAllByRole('tab').map((t) => t.textContent)).toEqual(['Input 3', 'Output', 'Attributes 14', 'Feedback']);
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
    const row1 = within(await screen.findByRole('region', { name: 'Attempts' })).getByText('Attempt 1, tier 0').nextElementSibling as HTMLElement;
    expect(within(row1).getByText('Refused').getAttribute('data-tone')).toBe('warn');
    expect(within(row1).getByText("Over bobr's limit").classList.contains('warn')).toBe(true);
    expect(within(pane('input')).getByText('No text was kept')).toBeTruthy();
    expect(within(pane('input')).getByText("The call was refused: Over bobr's limit.")).toBeTruthy();
    expect(screen.queryByText('Capture was off for this call.')).toBeNull();
    expect(screen.getByText('left out for an input of about 500 tokens: fake-a small-1 (max_input_tokens 300)')).toBeTruthy();
  });

  it("keeps a failed attempt's time plain beside its mark, and red only when it was slow, as in the list", async () => {
    const S = '0193a1b2-0000-7000-8000-0000000000e1';
    const S1 = row({ id: S, call_id: S, status: 'error', error_kind: 'rate_limit', http_status: 429, finish_reason: '', latency_ms: 180, cost_usd: 0 });
    const S2 = row({ id: '0193a1b2-0000-7000-8000-0000000000e2', call_id: S, attempt: 2, latency_ms: 12000 });
    renderWithApp({ routes: [{ method: 'GET', path: `/admin/v1/calls/${S}`, reply: () => ({ body: { call_id: S, attempts: [S1, S2] } }) }, ...detail], hash: `#/calls/${S}` });
    const ledger = within(await screen.findByRole('region', { name: 'Attempts' }));
    const chip = (text: string) => ledger.getByText(text).closest('.chip')!;
    // The attempt's mark says that it failed: its time is a plain chip beside it, and only its reason is red.
    expect(within(ledger.getByText('Attempt 1, tier 0').nextElementSibling as HTMLElement).getByText('Error').getAttribute('data-tone')).toBe('fail');
    expect(chip('180 ms').classList.contains('fail')).toBe(false);
    expect(chip('Rate limit (429)').classList.contains('fail')).toBe(true);
    // A slow attempt's time is red by the list's own rule (5 s and up), whether it answered or not.
    expect(chip('12 s').classList.contains('fail')).toBe(true);
  });

  // The gateway keeps text only for an answer: a failed call's note says how it ended, not that capture was off.
  it('says a failed call failed, where an answered one had capture off', async () => {
    const failed: FixtureRoute[] = [
      { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [F2, F1, B1], next_cursor: '' } }) },
      { method: 'GET', path: `/admin/v1/calls/${F}`, reply: () => ({ body: { call_id: F, attempts: [F1, F2] } }) },
      { method: 'GET', path: `/admin/v1/calls/${B}`, reply: () => ({ body: { call_id: B, attempts: [B1] } }) },
    ];
    const { calls } = renderWithApp({ routes: failed, hash: `#/calls/${F}` });
    await screen.findByRole('region', { name: 'Attempts' });
    expect(within(pane('input')).getByText('The call failed: Timeout.')).toBeTruthy();
    expect(within(pane('input')).getByText('No text was kept')).toBeTruthy();
    expect(screen.queryByText('Capture was off for this call.')).toBeNull();
    expect(calls.some((c) => c.path.endsWith('/capture'))).toBe(false);

    window.location.hash = `#/calls/${B}`;
    await waitFor(() => expect(within(pane('input')).getByText('Capture was off for this call.')).toBeTruthy());
    expect(screen.queryByText(/^The call failed/)).toBeNull();
  });

  it('closes on Esc and on the close button, keeping the filters', async () => {
    const { user } = renderWithApp({ routes: detail, hash: `#/calls/${D}?model=large-1` });
    await screen.findByText('lookup_order');
    await user.keyboard('{Escape}');
    expect(window.location.hash).toBe('#/calls?model=large-1');

    window.location.hash = `#/calls/${B}?model=large-1`;
    expect(await screen.findByText('No call with this id')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe('#/calls?model=large-1');
  });

  it('says a call the ledger does not have in an empty state, with the way back to the list as it was', async () => {
    const { user } = renderWithApp({ routes: detail, hash: `#/calls/${B}?q=vendor%3Afake-a&range=7d&sort=-cost` });
    const title = await screen.findByText('No call with this id');
    const gone = title.closest('.empty') as HTMLElement;
    expect(gone.closest('.cpanel')).toBeTruthy();                     // in the peek, beside the list
    expect(gone.hasAttribute('data-gone')).toBe(true);
    expect(gone.querySelector('.empty-i svg')).toBeTruthy();
    expect(title.className).toBe('empty-t');
    expect(gone.querySelector('.empty-b')!.textContent).toBe('The ledger holds no call with this id. Check the address, or find the call in the list.');
    // One action, a button: it closes the peek and keeps the filter, the range and the sort.
    expect(within(gone).queryAllByRole('link')).toHaveLength(0);
    expect(within(gone).getAllByRole('button').map((b) => b.textContent)).toEqual(['Back to Calls']);
    await user.click(within(gone).getByRole('button', { name: 'Back to Calls' }));
    expect(window.location.hash).toBe('#/calls?q=vendor%3Afake-a&range=7d&sort=-cost');
    expect(screen.queryByText('No call with this id')).toBeNull();
    expect(document.querySelector('.cpanel')).toBeNull();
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
    await screen.findByRole('region', { name: 'Attempts' });
    await waitFor(() => expect(within(pane('input')).getByText(shown)).toBeTruthy());
    expect(screen.queryByText('Request')).toBeNull();
  });
});

describe('call peek', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-23T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  const layout = () => document.querySelector<HTMLElement>('.calls-page .peek-layout')!;
  // The peek is a child of the layout's own element: beside the list, not over it.
  const peek = () => document.querySelector<HTMLElement>('.calls-page .peek-layout > .peek.cpanel')!;

  it("opens a call beside the list, with the trace peek's bar", async () => {
    const { user } = renderWithApp({ routes, hash: '#/calls' });
    const a = await rowOf(/support\.reply/);
    expect(layout().hasAttribute('data-peek')).toBe(false);
    atEnd();
    const steps = history.length;
    await user.click(within(a).getByRole('link', { name: 'support.reply' }));
    await screen.findByText('Where is my order 1042?');
    expect(location.hash).toBe(`#/calls/${A}`);
    expect(history.length).toBe(steps + 1);                          // opening is a step: Back closes the peek
    expect(layout().hasAttribute('data-peek')).toBe(true);
    expect(a.getAttribute('aria-current')).toBe('true');
    // The bar: the status mark, the name as the row says it, the id to copy, the start time, Copy link.
    const head = within(peek().querySelector<HTMLElement>('.ph')!);
    expect(head.getByRole('img', { name: 'Success' })).toBeTruthy();
    const title = peek().querySelector<HTMLElement>('.cp-t')!;
    expect(title.textContent).toBe('support.reply');
    expect(title.querySelector('.mono')).toBeNull();                 // plain text, as the row
    expect(screen.getByRole('complementary', { name: 'support.reply' })).toBe(peek());
    expect(head.getByRole('button', { name: `Copy the call id ${A}` })).toBeTruthy();
    expect(head.getByTitle('Started, UTC').textContent).toBe('11:58:00');
    expect(head.getByRole('button', { name: 'Copy link' })).toBeTruthy();
    expect(head.queryByRole('link', { name: 'Open full page' })).toBeNull();   // a call has no full page
    expect(head.queryByText('Esc')).toBeNull();
    // Previous and Next over the loaded calls, and where this one is among them.
    expect((head.getByRole('button', { name: 'Previous' }) as HTMLButtonElement).disabled).toBe(true);
    expect((head.getByRole('button', { name: 'Next' }) as HTMLButtonElement).disabled).toBe(false);
    expect(peek().querySelector('.pk-pos')!.textContent).toBe('1 of 3');
  });

  it('moves through the loaded calls with J, K and the buttons, in place of the address', async () => {
    const { user } = renderWithApp({ routes, hash: `#/calls/${A}?q=project%3Ademo` });
    await screen.findByText('Where is my order 1042?');
    await rowOf(/support\.reply/);
    atEnd();
    const steps = history.length;
    const panel = peek();
    await user.keyboard('j');
    await waitFor(() => expect(location.hash).toBe(`#/calls/${B}?q=project%3Ademo`));
    expect((await rowOf(/support\.classify/)).getAttribute('aria-current')).toBe('true');
    expect(peek().querySelector('.pk-pos')!.textContent).toBe('2 of 3');
    expect(await within(peek()).findByText('No call with this id')).toBeTruthy();   // call B has no detail route
    expect(peek()).toBe(panel);                                      // one panel while the call changes
    await user.keyboard('j');
    await waitFor(() => expect(location.hash).toBe(`#/calls/${C}?q=project%3Ademo`));
    expect((within(peek()).getByRole('button', { name: 'Next' }) as HTMLButtonElement).disabled).toBe(true);   // the last loaded call
    await user.keyboard('j');
    expect(location.hash).toBe(`#/calls/${C}?q=project%3Ademo`);
    await user.click(within(peek()).getByRole('button', { name: 'Previous' }));
    await waitFor(() => expect(location.hash).toBe(`#/calls/${B}?q=project%3Ademo`));
    await user.keyboard('k');
    await waitFor(() => expect(location.hash).toBe(`#/calls/${A}?q=project%3Ademo`));
    expect(history.length).toBe(steps);                              // every move replaced the address
    expect(await screen.findByText('Where is my order 1042?')).toBeTruthy();
    expect(peek()).toBe(panel);
  });

  it("shows the row's name in the bar while the next call loads, not the word Call", async () => {
    // Call B's read never answers: the bar has only what the list's row says about it.
    const slow: FixtureRoute = { method: 'GET', path: `/admin/v1/calls/${B}`, reply: () => new Promise<never>(() => undefined) };
    const { user } = renderWithApp({ routes: [slow, ...routes], hash: `#/calls/${A}` });
    await screen.findByText('Where is my order 1042?');
    await rowOf(/support\.classify/);
    await user.keyboard('j');
    await waitFor(() => expect(location.hash).toBe(`#/calls/${B}`));
    expect(peek().querySelector('.cp-t')!.textContent).toBe('support.classify');
    expect(screen.getByRole('complementary', { name: 'support.classify' })).toBe(peek());
    expect(screen.queryByRole('complementary', { name: 'Call' })).toBeNull();
  });

  it('names a call no row of the list has "Call" until it is read', async () => {
    const slow: FixtureRoute = { method: 'GET', path: `/admin/v1/calls/${A}`, reply: () => new Promise<never>(() => undefined) };
    renderWithApp({ routes: [slow, only([B1]), ...routes], hash: `#/calls/${A}` });
    await rowOf(/support\.classify/);
    expect(screen.getByRole('complementary', { name: 'Call' })).toBe(peek());
  });

  it('opens a call that is not among the loaded rows with no Previous, Next or position', async () => {
    renderWithApp({ routes: [only([B1]), ...routes], hash: `#/calls/${A}` });
    await screen.findByText('Where is my order 1042?');
    await rowOf(/support\.classify/);
    expect(within(peek()).queryByRole('button', { name: 'Previous' })).toBeNull();
    expect(within(peek()).queryByRole('button', { name: 'Next' })).toBeNull();
    expect(peek().querySelector('.pk-pos')).toBeNull();
  });

  it('folds the toolbar to one line that closes the call', async () => {
    const { user } = renderWithApp({ routes: [...routes, viewsRoute()], hash: `#/calls/${A}?range=7d` });
    await screen.findByText('Where is my order 1042?');
    await user.click(within(bar()).getByRole('button', { name: 'All calls · Last 7 days' }));
    expect(location.hash).toBe('#/calls?range=7d');
    expect(layout().hasAttribute('data-peek')).toBe(false);
    expect(peek()).toBeNull();
  });

  it('copies the link to the call and says so', async () => {
    const { user } = renderWithApp({ routes, hash: `#/calls/${A}` });
    await screen.findByText('Where is my order 1042?');
    await user.click(within(peek()).getByRole('button', { name: 'Copy link' }));
    expect(await navigator.clipboard.readText()).toBe(location.href);
    // The peek says it, once, in its own words: the screen writes no toast for it.
    expect(await screen.findByText('Copied the link.')).toBeTruthy();
    expect(document.querySelectorAll('.toast')).toHaveLength(1);
  });

  it('says it could not copy the link when the browser refuses', async () => {
    const { user } = renderWithApp({ routes, hash: `#/calls/${A}` });
    await screen.findByText('Where is my order 1042?');
    const refuse = vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'));
    try {
      await user.click(within(peek()).getByRole('button', { name: 'Copy link' }));
      const said = await within(document.querySelector<HTMLElement>('.toasts')!).findByText('Could not copy the link. Copy it from the address bar.');
      expect(said.closest('[role="alert"]')).toBeTruthy();           // a failure: it stays until it is read
      expect(screen.queryByText('Copied the link.')).toBeNull();
    } finally {
      refuse.mockRestore();
    }
  });

  it('shows the attempts once, in a section that leads the call', async () => {
    renderWithApp({ routes, hash: `#/calls/${A}` });
    const ledger = await screen.findByRole('region', { name: 'Attempts' });
    expect(within(peek()).getAllByText('Attempts')).toHaveLength(1);
    expect(within(ledger).getByRole('button', { name: 'Attempts' }).getAttribute('aria-expanded')).toBe('true');
    expect(within(ledger).getByText('2 attempts')).toBeTruthy();
    const first = within(ledger).getByText('Attempt 1, tier 0').nextElementSibling as HTMLElement;   // the failed first attempt
    expect(within(first).getByText('Error').getAttribute('data-tone')).toBe('fail');
    expect(within(first).getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
    expect(within(first).getByText('a-large')).toBeTruthy();
    expect(within(first).getByText('Empty answer').classList.contains('fail')).toBe(true);
    expect(within(first).getByText('180 ms').classList.contains('fail')).toBe(false);   // its mark says that it failed
    const second = within(ledger).getByText('Attempt 2, tier 1').nextElementSibling as HTMLElement;   // tiers count from 0, as the list counts them
    expect(within(second).getByText('Success')).toBeTruthy();
    expect(within(second).getByText('Cut off at the token limit.')).toBeTruthy();
    // The twin of the line "Tier 1, fallback" the panel had: that the call fell back is the visible chip beside
    // its vendor in the list's row, and the tier it ended on is the attempt's own row, "Attempt 2, tier 1".
    const a = await rowOf(/support\.reply/);
    const fellBack = within(cell(a, 'Vendor')).getByText('Fallback');
    expect(fellBack.classList.contains('chip')).toBe(true);
    expect(fellBack.getAttribute('title')).toBe('Fell back to tier 1 on its 2nd attempt');
    expect(within(ledger).getAllByText(/^Attempt \d+, tier \d+$/).map((t) => t.textContent)).toEqual(['Attempt 1, tier 0', 'Attempt 2, tier 1']);
    // It leads the step: before the tabs, not under Attributes.
    expect(ledger.compareDocumentPosition(strip()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const attributes = pane('attributes');
    expect(within(attributes).queryByRole('heading', { name: /^Attempt/, hidden: true })).toBeNull();
    expect(attributes.querySelector('.att, .at')).toBeNull();
  });

  it('links the records the call ran for, as tags under its measures', async () => {
    const called = [A1, A2].map((r) => ({ ...r, caller: 'ci-bot' }));
    renderWithApp({ routes: [{ method: 'GET', path: `/admin/v1/calls/${A}`, reply: () => ({ body: { call_id: A, attempts: called } }) }, ...routes], hash: `#/calls/${A}` });
    await screen.findByText('Where is my order 1042?');
    const tags = peek().querySelector<HTMLElement>('.sd-tags')!;
    expect([...tags.querySelectorAll('a')].map((t) => [t.textContent, t.getAttribute('href'), t.classList.contains('chip')])).toEqual([
      ['support.reply', '#/operations/support.reply', true], ['large-1', '#/models/large-1', true], ['fake-b', '#/vendors/fake-b', true], ['ci-bot', '#/agents/ci-bot', true],
    ]);
    expect(within(fact('Caller')).getByRole('link', { name: 'ci-bot', hidden: true }).getAttribute('href')).toBe('#/agents/ci-bot');
  });

  it('switches what it shows by its tabs: one panel at a time, with no second title, kept while J moves on', async () => {
    const { user } = renderWithApp({ routes, hash: `#/calls/${A}` });
    await screen.findByText('Where is my order 1042?');
    const shown = () => within(peek()).getAllByRole('tabpanel').map((p) => p.getAttribute('data-step'));
    const picked = () => within(strip()).getAllByRole('tab').filter((t) => t.getAttribute('aria-selected') === 'true').map((t) => t.getAttribute('aria-controls'));
    expect(shown()).toEqual(['input']);
    for (const name of ['Output', 'Attributes', 'Feedback', 'Input']) {
      await user.click(within(strip()).getByRole('tab', { name: new RegExp(`^${name}`) }));
      expect(shown()).toEqual([name.toLowerCase()]);
      expect(picked()).toEqual([pane(name.toLowerCase() as 'input').id]);
      // The tab is the panel's title: no heading and no fold repeats it.
      expect(within(peek()).queryByRole('heading', { name })).toBeNull();
      expect(within(peek()).queryByRole('region', { name })).toBeNull();
    }
    expect(within(peek()).queryByRole('navigation', { name: 'Step sections' })).toBeNull();
    // The arrow keys move the tabs, as any tab strip, and the next call opens on the same one.
    await user.keyboard('{ArrowRight}');
    expect(shown()).toEqual(['output']);
    await rowOf(/support\.classify/);
    (document.activeElement as HTMLElement).blur();
    await user.keyboard('j');
    await user.keyboard('j');
    await waitFor(() => expect(location.hash).toBe(`#/calls/${C}`));
    await screen.findByRole('region', { name: 'Attempts' });
    expect(shown()).toEqual(['output']);
  });

  // feedbackTab is the Feedback tab of the open call, which counts the call's scores.
  const feedbackTab = () => within(strip()).getByRole('tab', { name: /^Feedback/ });

  it('counts what each of the four sections holds, in its tab', async () => {
    const scores: FixtureRoute = { method: 'GET', path: `/admin/v1/calls/${A}/scores`, reply: () => ({ body: { scores: [{ id: 's1', name: 'helpful', value: 0.9, source: 'api' }] } }) };
    renderWithApp({ routes: [scores, ...routes], hash: `#/calls/${A}` });
    await screen.findByText('Where is my order 1042?');
    const tabs = () => within(strip()).getAllByRole('tab').map((t) => t.textContent);
    // Input: the system line and the question. Output: the answer (the thinking is folded away). Attributes: when,
    // the id, who paid, the cost, the latency, the variant and four kinds of tokens. Feedback: the one score.
    await waitFor(() => expect(tabs()).toEqual(['Input 2', 'Output 1', 'Attributes 10', 'Feedback 1']));
    // The tab says the count: the panel has no title line to say it again.
    expect(pane('attributes').querySelector('.sd-n')).toBeNull();
  });

  it("reads a call's scores once: the Feedback tab counts what its section read", async () => {
    const scores: FixtureRoute = { method: 'GET', path: `/admin/v1/calls/${A}/scores`, reply: () => ({ body: { scores: [{ id: 's1', name: 'helpful', value: 0.9, source: 'api' }, { id: 's2', name: 'tone', choice: 'warm', source: 'api' }] } }) };
    const { calls } = renderWithApp({ routes: [scores, ...routes], hash: `#/calls/${A}` });
    await screen.findByText('Where is my order 1042?');
    await waitFor(() => expect(feedbackTab().textContent).toBe('Feedback 2'));
    expect(within(pane('feedback')).getByText('tone')).toBeTruthy();
    expect(calls.filter((c) => c.path === `/admin/v1/calls/${A}/scores`)).toHaveLength(1);
  });

  it('counts no score on a call that has none, and nothing while its scores cannot be read', async () => {
    // The base fixtures have no scores for this call: its tab has no number and its panel says so, read once.
    const none = renderWithApp({ routes, hash: `#/calls/${A}` });
    await screen.findByText('Where is my order 1042?');
    await waitFor(() => expect(within(pane('feedback')).getByText('No scores on this call.')).toBeTruthy());
    expect(feedbackTab().textContent).toBe('Feedback');
    expect(none.calls.filter((c) => c.path === `/admin/v1/calls/${A}/scores`)).toHaveLength(1);
    cleanup();
    const down: FixtureRoute = { method: 'GET', path: `/admin/v1/calls/${A}/scores`, reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'boom' } } }) };
    renderWithApp({ routes: [down, ...routes], hash: `#/calls/${A}` });
    await screen.findByText('Where is my order 1042?');
    expect(await within(peek()).findByText(/Scores could not be read\./)).toBeTruthy();
    expect(feedbackTab().textContent).toBe('Feedback');   // the section says why
  });

  it('prints the request as it was sent on the JSON side', async () => {
    const { user } = renderWithApp({ routes, hash: `#/calls/${A}` });
    await screen.findByText('Where is my order 1042?');
    const input = pane('input');
    await user.click(within(within(input).getByRole('group', { name: 'Input format' })).getByRole('button', { name: 'JSON' }));
    const cards = within(input).getAllByRole('article');
    expect(cards).toHaveLength(1);                                   // the request whole, not one card a turn
    expect(JSON.parse(cards[0].querySelector('pre.msg-code')!.textContent!)).toEqual(JSON.parse(CAPTURE.request));
  });

  it('says why a call kept no text once, where the text would be', async () => {
    const { user } = renderWithApp({ routes, hash: `#/calls/${C}` });
    await screen.findByRole('region', { name: 'Attempts' });
    // One panel shows, and its note is the only place that says it: nothing over the tabs, no word under it.
    expect(within(pane('input')).getByText('Not stored').closest('.note')).toBeTruthy();
    expect(peek().querySelector('.sd-top .note')).toBeNull();
    expect(within(peek()).queryByText('Not stored.')).toBeNull();
    await user.click(within(strip()).getByRole('tab', { name: 'Output' }));
    expect(within(within(peek()).getByRole('tabpanel')).getByText('Not stored')).toBeTruthy();
    expect(screen.queryByText('No input text.')).toBeNull();
    expect(screen.queryByText('No output text.')).toBeNull();
  });

  it('says how a call that failed ended in place of its text', async () => {
    const failed: FixtureRoute[] = [only([F2, F1]), { method: 'GET', path: `/admin/v1/calls/${F}`, reply: () => ({ body: { call_id: F, attempts: [F1, F2] } }) }];
    renderWithApp({ routes: failed, hash: `#/calls/${F}` });
    await screen.findByRole('region', { name: 'Attempts' });
    expect(within(within(peek()).getByRole('tabpanel')).getByText('The call failed: Timeout.')).toBeTruthy();
    expect(within(peek()).queryByText('Not kept.')).toBeNull();
    expect(screen.queryByText('No input text.')).toBeNull();
  });

  it('says a call\'s text has expired in place of the text', async () => {
    const gone: FixtureRoute = { method: 'GET', path: `/admin/v1/calls/${A}/capture`, reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'no capture' } } }) };
    renderWithApp({ routes: [gone, ...routes], hash: `#/calls/${A}` });
    await screen.findByRole('region', { name: 'Attempts' });
    await waitFor(() => expect(within(within(peek()).getByRole('tabpanel')).getByText('The text has expired')).toBeTruthy());
    expect(within(peek()).queryByText('Expired.')).toBeNull();
    expect(screen.queryByText('No output text.')).toBeNull();
  });
});

// A trace's step that went through bobr draws the call under a StepHolder: the trace gives the step's name and
// leads it with its own Attempts section (traces/StepDetail.tsx).
describe('call under a holder', () => {
  const D = '0193a1b2-0000-7000-8000-00000000000d';
  const D1 = row({ id: D, call_id: D, status: 'error', error_kind: 'rate_limit', http_status: 429, error_message: 'Slow down, please.', finish_reason: '', latency_ms: 180, cost_usd: 0, thinking_asked: 'max', thinking_sent: 'high' });
  const D2 = row({ id: '0193a1b2-0000-7000-8000-0000000000d2', call_id: D, attempt: 2, fell_back: true, tier: 1, vendor: 'fake-b', vendor_model: 'b-large', latency_ms: 1100 });
  const held = { title: 'chat large-1', lead: <p>the trace's attempts</p> };
  const answer = (...attempts: unknown[]) => {
    const one: FixtureRoute = { method: 'GET', path: `/admin/v1/calls/${D}`, reply: () => ({ body: { call_id: D, attempts } }) };
    setTransport(fixtureTransport([one, ...baseFixtures()]));
  };

  it("adds no second list of attempts, and keeps the attempts' own lines under Attributes", async () => {
    answer(D1, D2);
    render(<SessionProvider><StepHolder.Provider value={held}><CallStep id={D} tab="attributes" /></StepHolder.Provider></SessionProvider>);
    const attributes = await screen.findByRole('tabpanel');
    expect(attributes.getAttribute('data-step')).toBe('attributes');
    expect(screen.getByText("the trace's attempts")).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Attempts' })).toBeNull();
    expect(within(attributes).getByRole('heading', { name: 'Attempt notes' })).toBeTruthy();
    // Only an attempt that has a line of its own has a row: the first asked a thinking level and failed with a message.
    const notes = attributes.querySelector<HTMLElement>('.sd-at-notes')!;
    expect([...notes.querySelectorAll('dt')].map((t) => t.textContent)).toEqual(['Attempt 1']);
    expect(within(notes).getByText('Thinking: asked max, sent high')).toBeTruthy();
    expect(within(notes).getByText('Slow down, please.')).toBeTruthy();
    // No status, vendor or chip there: those are the trace's section's.
    expect(notes.querySelector('.chip, .si-w, a')).toBeNull();
  });

  it('draws no notes when no attempt has a line of its own', async () => {
    answer(D2);
    render(<SessionProvider><StepHolder.Provider value={held}><CallStep id={D} tab="attributes" /></StepHolder.Provider></SessionProvider>);
    const attributes = await screen.findByRole('tabpanel');
    expect(attributes.getAttribute('data-step')).toBe('attributes');
    expect(within(attributes).getByText('Tokens')).toBeTruthy();
    expect(within(attributes).queryByRole('heading', { name: /Attempt/ })).toBeNull();
  });

  // A call that no ledger row has, read once: the detail route answers no attempt.
  const NO_CALL = 'The ledger holds no call with this id. Check the address, or find the call in the list.';

  it("says a missing call with no way back under a holder, which has its own way out", async () => {
    answer();
    render(<SessionProvider><StepHolder.Provider value={held}><CallStep id={D} /></StepHolder.Provider></SessionProvider>);
    const gone = (await screen.findByText('No call with this id')).closest('.empty') as HTMLElement;
    expect(gone.hasAttribute('data-gone')).toBe(true);
    expect(gone.querySelector('.empty-b')!.textContent).toBe(NO_CALL);
    expect(within(gone).queryByRole('button')).toBeNull();
    expect(within(gone).queryByRole('link')).toBeNull();
  });

  it('draws the way back as a link to the list where a page draws the call alone', async () => {
    answer();
    render(<SessionProvider><CallStep id={D} /></SessionProvider>);
    const gone = (await screen.findByText('No call with this id')).closest('.empty') as HTMLElement;
    expect(gone.hasAttribute('data-gone')).toBe(true);
    expect(gone.querySelector('.empty-b')!.textContent).toBe(NO_CALL);
    expect(within(gone).queryByRole('button')).toBeNull();
    const back = within(gone).getByRole('link', { name: 'Back to Calls' });
    expect(back.getAttribute('href')).toBe('#/calls');
    expect(within(gone).getAllByRole('link')).toHaveLength(1);
  });

  it("is a peek named as the holder names the step, with no moves, where a page draws it alone", async () => {
    answer(D1, D2);
    const onClose = vi.fn();
    render(<SessionProvider><StepHolder.Provider value={held}><CallPanel id={D} onClose={onClose} /></StepHolder.Provider></SessionProvider>);
    const panel = await screen.findByRole('complementary', { name: 'chat large-1' });
    expect(panel.classList.contains('cpanel')).toBe(true);
    // The call's detail is styled by its own class: it puts no second calls page inside the page that draws it.
    expect(panel.querySelector('.sd-call')).toBeTruthy();
    expect(document.querySelector('.calls-page')).toBeNull();
    expect(panel.querySelector('.cp-t')!.textContent).toBe('chat large-1');
    await within(panel).findByRole('tab', { name: /^Attributes/ });
    expect(within(panel).getByRole('img', { name: 'Success' })).toBeTruthy();      // the last attempt's status
    expect(within(panel).queryByRole('button', { name: 'Previous' })).toBeNull();
    expect(within(panel).queryByRole('button', { name: 'Next' })).toBeNull();
    expect(panel.querySelector('.pk-pos, .pk-keys')).toBeNull();
    expect(within(panel).queryByRole('button', { name: 'Back to the list' })).toBeNull();   // it floats: no list under it
  });
});
