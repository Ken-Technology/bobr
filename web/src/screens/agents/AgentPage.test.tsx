// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { api } from '../../api/client';
import type { CallList } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { navigate, parseHash } from '../../shell/route';
import { renderSettled } from '../../test/render';
import { analyticsFixtures } from '../analytics/fixtures';
import { placeFromUrl, placeQuery } from '../calls/calls';
import { fixtures as callFixtures } from '../calls/fixtures';
import { keyFixtures } from '../keys/fixtures';
import { ROLES } from '../keys/NewKey';
import { fixtures as spendFixtures } from '../spend/fixtures';
import { chartHref } from './agent';
import { callerQuery } from './fixtures';

// The tests run on Node, which reads TZ again when it is set.
declare const process: { env: Record<string, string | undefined> };

// The routes the Agents list's tests give its tabs, with the demo's own answer to a query about a caller before
// the analytics fixture's, as the demo has it.
const all = (): FixtureRoute[] => [...keyFixtures(), callerQuery, ...spendFixtures, ...analyticsFixtures()];
// oneKey answers the key list with one live key that was never used.
const oneKey = (over: Record<string, unknown>): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/keys',
  reply: () => ({ body: [{ id: 'key-90', name: 'shop-web', role: 'call', prefix: 'bobr_Sh0pWeb', created_at: '2026-12-14T09:00:00Z', created_by: 'ana@example.com', ...over }] }),
});
const me = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
const TRACE = (n: number, over = {}) => ({
  trace_id: `t${n}`, name: `invoke_agent run ${n}`, started_at: `2026-12-15T11:0${n}:00Z`, ended_at: `2026-12-15T11:0${n}:02Z`, duration_ms: 2000,
  status: 'ok', errors: 0, spans: 3, calls: 1, cost_usd: 0.0123, input_tokens: 900, cache_read_tokens: 0, cache_write_tokens: 0, reasoning_tokens: 0,
  output_tokens: 100, unpriced_calls: 0, tags: [], metadata: {}, operations: [], models: [], names: [], tools: [], agents: [], failed_steps: [],
  truncated: false, sensitive: false, updated_at: '2026-12-15T11:10:00Z', stale: false, ...over,
});
// traced answers the two reads of the traces block: the caller's calls with these trace ids, then those traces,
// the first of them failed and each one minute newer than the one before it.
const traced = (ids: string[]): FixtureRoute[] => [
  { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: ids.map((trace_id, i) => ({ call_id: `c${i}`, trace_id })), next_cursor: '' } }) },
  { method: 'GET', path: '/admin/v1/traces', reply: (req) => ({ body: { traces: (req.query.get('q') ?? '').replace('trace_id:', '').split(',').map((id, i) => TRACE(i + 1, { trace_id: id, status: i ? 'ok' : 'error' })) } }) },
];
// plain answers the two reads for an agent whose n calls ran outside any trace: each call carries a trace id of its
// own, its call id, and the trace list holds none of them.
const plain = (n: number): FixtureRoute[] => [
  { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: {
    calls: Array.from({ length: n }, (_, i) => ({
      id: `r${i}`, call_id: `c${i}`, trace_id: `c${i}`, operation: 'demo.hello', model: 'fake-small', vendor: 'fake', caller: 'support-bot', status: 'ok',
      attempt: 1, started_at: `2026-12-15T11:5${9 - i}:00Z`, ended_at: `2026-12-15T11:5${9 - i}:00.007Z`, latency_ms: 7, cost_usd: 0.0000032,
      usage: { input_tokens: 9, output_tokens: 3 },
    })),
    next_cursor: '',
  } }) },
  { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [] } }) },
];
// heldTraces answers the trace list's first read at once and holds each later one until answer(), as a slow server
// would: the tab that lists more traces asks again, for more ids. asked are the filters of the reads so far, and
// hold() holds the reads from now on again.
function heldTraces(routes: FixtureRoute[]): { routes: FixtureRoute[]; asked(): string[]; answer(): void; hold(): void } {
  const asked: string[] = [];
  let open = () => {};
  let gate: Promise<void> | undefined;
  const hold = () => {
    gate = new Promise<void>((done) => {
      open = done;
    });
  };
  return {
    routes: routes.map((r): FixtureRoute => (r.path !== '/admin/v1/traces' ? r : {
      ...r,
      reply: async (req, match) => {
        asked.push(req.query.get('q') ?? '');
        if (asked.length === 1) hold();
        else await gate;
        return r.reply(req, match);
      },
    })),
    asked: () => asked,
    answer: () => open(),
    hold,
  };
}
// failing answers a request with a 500 while on() says so and when is true of it, else as the fixtures answer it:
// the first route that matches a request answers it, so this one hands the rest on itself.
function failing(method: string, path: string, message: string, on: () => boolean, when: (body: string) => boolean = () => true): FixtureRoute {
  const real = [...traced(['a']), ...all()].filter((r) => r.method === method && r.path === path);
  return {
    method, path,
    reply: (req, match) => (on() && when(req.body ?? '') ? { status: 500, body: { error: { code: 'internal', message } } } : real[0].reply(req, match)),
  };
}
// The calls of support-bot in the week the page shows, and in the month.
const WEEK = '#/calls?q=caller%3Asupport-bot&since=2026-12-09&until=2026-12-16';
const MONTH = '#/calls?q=caller%3Asupport-bot&since=2026-12-01&until=2027-01-01';
const header = () => document.querySelector('header.hdr') as HTMLElement;
const card = (name: string) => screen.getByRole('group', { name });
// mayLines are the lines of "What it may do": what each says, its mark (a check, or the dash of a thing the key
// may not do) and what a screen reader hears after it.
const mayLines = (may: HTMLElement) => within(within(may).getByRole('list', { name: 'What it may do' })).getAllByRole('listitem').map((li) => [
  li.querySelector('.agp-may-t')!.textContent, li.querySelector('svg') ? 'check' : li.querySelector('.agp-dash')!.textContent, li.querySelector('.agp-no')?.textContent ?? '',
]);
const menu = async (user: UserEvent) => {
  await user.click(within(header()).getByRole('button', { name: /^More/ }));
  return screen.getAllByRole('menuitem').map((m) => m.textContent);
};
// The toast that says what was applied. A list's footer is a status too, so the role alone is not enough.
const toast = () => waitFor(() => {
  const t = document.querySelector<HTMLElement>('.toast[role="status"]');
  if (!t) throw new Error('No toast yet.');
  return t;
});

describe("an agent's page", () => {
  // The demo spend has rows only for hours gone this month: a fixed clock gives every run the same rows.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-15T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('shows the key in its header: the crumb, the id and its state once', async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    expect(screen.getByRole('heading', { level: 1, name: 'support-bot' })).toBeTruthy();
    expect(within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getByRole('link', { name: 'Agents' }).getAttribute('href')).toBe('#/agents');
    expect(within(header()).getByRole('button', { name: /^Copy the id key-/ })).toBeTruthy();
    expect(within(header()).getByText('Idle: last used 1 h ago')).toBeTruthy();
    // The words are on the page, so the icon beside them is decoration.
    expect(within(header()).queryByRole('img', { name: /^Idle/ })).toBeNull();
    // A record's header: the tabs of its parts, then More, and one filled button last.
    const tabs = within(header()).getByLabelText('Parts of agent support-bot');
    expect(within(tabs).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.getAttribute('aria-current')])).toEqual([
      ['Overview', '#/agents/support-bot', 'page'], ['Calls', '#/agents/support-bot/traces', null], ['Access', '#/agents/support-bot/access', null],
    ]);
    // The second tab is named for what its block lists: this key's calls carry no trace, so both say calls.
    expect(screen.getByRole('heading', { level: 2, name: 'Recent calls' })).toBeTruthy();
    const acts = header().querySelector('.acts')!;
    expect([...acts.querySelectorAll(':scope > .btn, :scope .more, :scope > * > .more')].length).toBeGreaterThan(0);
    expect([...acts.querySelectorAll('a.btn, button.btn')].map((b) => [b.textContent, b.classList.contains('pri')])).toEqual([['Change quota', true]]);
    // Its calls are the second tab, and the block of its newest ones leads to them all.
    expect(screen.getByRole('link', { name: 'See all calls' }).getAttribute('href')).toBe(MONTH);
    expect(within(header()).getByRole('button', { name: 'More for agent support-bot' })).toBeTruthy();
    // The filled button is the last thing in the bar, and the page's only one.
    // support-bot has a quota, so the button changes it, in the words of its Quota card.
    expect(acts.lastElementChild?.textContent).toBe('Change quota');
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(1);
    // The page keeps to the kit's column.
    expect(document.querySelector('.scroll > .content.agp')).toBeTruthy();
  });

  it("calls an API key's page a key's: its icon, its place under API keys and its words", async () => {
    const icon = () => header().querySelector('.hdr-bar > svg')!.innerHTML;
    const crumbs = () => within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')]);
    await renderSettled({ routes: [oneKey({}), ...traced([]), ...all()], hash: '#/agents/shop-web' });
    // The key's own icon, the one its Key card has, and the tab that lists it before its name.
    expect(icon()).toBe(card('Key').querySelector('.card-h > svg')!.innerHTML);
    expect(crumbs().slice(-2)).toEqual([['Agents', '#/agents'], ['API keys', '#/keys']]);
    expect(screen.getByText('Its calls and traces show here once this key makes a call.')).toBeTruthy();
    expect(screen.queryByText(/this agent/)).toBeNull();
    cleanup();
    // The same key made for a client is an agent, and its page says so.
    await renderSettled({ routes: [oneKey({ client: 'codex' }), ...traced([]), ...all()], hash: '#/agents/shop-web' });
    expect(icon()).not.toBe(card('Key').querySelector('.card-h > svg')!.innerHTML);
    expect(crumbs().at(-1)).toEqual(['Agents', '#/agents']);
    expect(screen.getByText('Its calls and traces show here once this agent makes a call.')).toBeTruthy();
  });

  it('reads as active once it has a call, before its last use is written', async () => {
    // ci-deploy has no last use in the demo. With no call it is not used yet.
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/ci-deploy' });
    expect(within(header()).getByText('Not used yet')).toBeTruthy();
    expect(within(card('Key')).getByText('Never')).toBeTruthy();
    cleanup();
    // Its first call arrived: the server writes the last use to about a minute, the call is listed at once.
    await renderSettled({ routes: [...plain(1), ...all()], hash: '#/agents/ci-deploy' });
    expect(await within(header()).findByText('Active: made its first call')).toBeTruthy();
    expect(within(header()).queryByText('Not used yet')).toBeNull();
    expect(within(card('Key')).queryByText('Never')).toBeNull();
    expect(within(card('Key')).getByText('Not recorded yet')).toBeTruthy();
  });

  it('opens one part alone on its tab: more of its traces, or what it may do, its quota and its key', async () => {
    const ids = Array.from({ length: 30 }, (_, i) => `t${i}`);
    const { calls } = await renderSettled({ routes: [...traced(ids), ...all()], hash: '#/agents/support-bot/traces' });
    const on = () => within(header()).getAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page').map((a) => a.textContent);
    expect(on()).toEqual(['Traces']);
    // The tab lists 25 of its traces, where the overview lists five, and none of the other parts.
    expect(calls.find((c) => c.path === '/admin/v1/traces')?.query.get('q')).toBe(`trace_id:${ids.slice(0, 25).join(',')}`);
    expect(within(screen.getByRole('table', { name: 'Recent traces' })).getAllByRole('row').length).toBe(26);
    expect(document.querySelector('.tiles, .cc')).toBeNull();
    expect(screen.queryByRole('group', { name: 'Key' })).toBeNull();
    // No tile or chart is asked for on a tab that draws none.
    expect(calls.some((c) => c.method === 'POST' && c.path === '/admin/v1/query')).toBe(false);
    cleanup();
    await renderSettled({ routes: [...traced(ids), ...all()], hash: '#/agents/support-bot/access' });
    expect(on()).toEqual(['Access']);
    for (const name of ['What it may do', 'Quota', 'Key']) expect(card(name)).toBeTruthy();
    expect(document.querySelector('.tiles, .cc, .dtbl')).toBeNull();
    cleanup();
    // The overview holds every part, with five traces.
    await renderSettled({ routes: [...traced(ids), ...all()], hash: '#/agents/support-bot' });
    expect(within(screen.getByRole('table', { name: 'Recent traces' })).getAllByRole('row').length).toBe(6);
    expect(document.querySelectorAll('.tiles, .cc').length).toBe(4);
    expect(card('Key')).toBeTruthy();
    cleanup();
    // A word the page has no tab for is no page: the shell says so, as at every address no page reads.
    await renderSettled({ routes: [...traced(ids), ...all()], hash: '#/agents/support-bot/nope' });
    expect(screen.getByText('Nothing here')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('names the second tab for what its block lists, on every tab: traces, or calls when none has a listed trace', async () => {
    await renderSettled({ routes: [oneKey({}), ...traced([]), ...all()], hash: '#/agents/shop-web' });
    const tabs = (noun: string, name: string) => within(within(header()).getByLabelText(`Parts of ${noun} ${name}`)).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')]);
    expect(tabs('key', 'shop-web')).toEqual([['Overview', '#/agents/shop-web'], ['Calls', '#/agents/shop-web/traces'], ['Access', '#/agents/shop-web/access']]);
    cleanup();
    // An agent whose calls have listed traces: Traces, also on the tab that draws no block.
    await renderSettled({ routes: [...traced(['a', 'b']), ...all()], hash: '#/agents/support-bot/access' });
    expect(tabs('agent', 'support-bot').map((t) => t[0])).toEqual(['Overview', 'Traces', 'Access']);
    cleanup();
    // The same agent with calls outside any trace: Calls.
    await renderSettled({ routes: [...plain(2), ...all()], hash: '#/agents/support-bot/access' });
    expect(tabs('agent', 'support-bot').map((t) => t[0])).toEqual(['Overview', 'Calls', 'Access']);
  });

  it('keeps the tab, the title and the rows the last answer gave while the tab reads more: no rename under the pointer', async () => {
    const tabs = () => within(within(header()).getByLabelText(/^Parts of /)).getAllByRole('link').map((a) => a.textContent);
    const titles = () => screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent).filter((t) => /^Recent /.test(t ?? ''));
    // An agent with eight calls, none in a listed trace: the overview asks for the traces of five, the tab of eight.
    let wide = heldTraces(plain(8));
    await renderSettled({ routes: [...wide.routes, ...all()], hash: '#/agents/support-bot' });
    expect(tabs()).toEqual(['Overview', 'Calls', 'Access']);
    await act(async () => navigate('#/agents/support-bot/traces'));
    // The wider read is out: the page says what the last answer said, and lists the calls it has.
    expect(wide.asked()).toEqual(['trace_id:c0,c1,c2,c3,c4', 'trace_id:c0,c1,c2,c3,c4,c5,c6,c7']);
    expect(tabs()).toEqual(['Overview', 'Calls', 'Access']);
    expect(titles()).toEqual(['Recent calls']);
    expect(within(screen.getByRole('table', { name: 'Recent calls' })).getAllByRole('row').filter((r) => r.querySelector('td')).length).toBeGreaterThanOrEqual(5);
    expect(document.querySelector('.agp-block [aria-busy="true"], .agp-block .skel')).toBeNull();
    await act(async () => wide.answer());
    expect(tabs()).toEqual(['Overview', 'Calls', 'Access']);
    expect(within(screen.getByRole('table', { name: 'Recent calls' })).getAllByRole('row').filter((r) => r.querySelector('td'))).toHaveLength(8);
    cleanup();
    // The other way: an API key, which most likely lists calls, whose calls have listed traces.
    const ids = Array.from({ length: 30 }, (_, i) => `t${i}`);
    wide = heldTraces(traced(ids));
    await renderSettled({ routes: [oneKey({ last_used_at: '2026-12-15T11:00:00Z' }), ...wide.routes, ...all()], hash: '#/agents/shop-web' });
    expect(tabs()).toEqual(['Overview', 'Traces', 'Access']);
    await act(async () => navigate('#/agents/shop-web/traces'));
    expect(wide.asked()).toHaveLength(2);
    expect(tabs()).toEqual(['Overview', 'Traces', 'Access']);
    expect(titles()).toEqual(['Recent traces']);
    // The five traces it has stay until the 25 arrive.
    expect(within(screen.getByRole('table', { name: 'Recent traces' })).getAllByRole('row')).toHaveLength(6);
    await act(async () => wide.answer());
    expect(tabs()).toEqual(['Overview', 'Traces', 'Access']);
    expect(within(screen.getByRole('table', { name: 'Recent traces' })).getAllByRole('row')).toHaveLength(26);
    // Back on the overview the block is five rows again at once, also while the narrower read is out.
    wide.hold();
    await act(async () => navigate('#/agents/shop-web'));
    expect(wide.asked()).toHaveLength(3);
    expect(within(screen.getByRole('table', { name: 'Recent traces' })).getAllByRole('row')).toHaveLength(6);
    await act(async () => wide.answer());
    expect(within(screen.getByRole('table', { name: 'Recent traces' })).getAllByRole('row')).toHaveLength(6);
  });

  it('says the traces could not be read when the wider read fails, under the name the last answer gave', async () => {
    let fail = false;
    const ids = Array.from({ length: 30 }, (_, i) => `t${i}`);
    const [calls, traces] = traced(ids);
    const broken: FixtureRoute = { ...traces, reply: (req, m) => (fail ? { status: 500, body: { error: { code: 'internal', message: 'The traces are away.' } } } : traces.reply(req, m)) };
    const { user } = await renderSettled({ routes: [oneKey({ last_used_at: '2026-12-15T11:00:00Z' }), calls, broken, ...all()], hash: '#/agents/shop-web' });
    const second = () => within(header()).getByRole('link', { name: /^(Traces|Calls)$/ }).textContent;
    expect(second()).toBe('Traces');
    fail = true;
    await act(async () => navigate('#/agents/shop-web/traces'));
    const block = screen.getByRole('heading', { name: 'Recent traces' }).closest('section') as HTMLElement;
    expect(within(block).getByRole('alert').textContent).toContain('The traces are away.');
    expect(second()).toBe('Traces');
    fail = false;
    await user.click(within(block).getByRole('button', { name: 'Try again' }));
    expect(await screen.findAllByRole('row')).toHaveLength(26);
  });

  it('fills Connect, not Set quota, for a key that is not in use: one never used, and a revoked one', async () => {
    const filled = () => [...document.querySelectorAll('.btn.pri')].map((b) => [b.textContent, b.getAttribute('href')]);
    // ci-deploy was never used: its client's sheet is the way to connect it.
    const { user } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/ci-deploy' });
    const client = new URLSearchParams(filled()[0][1]!.split('?')[1]).get('connect');
    expect(filled()).toEqual([['Connect', `#/agents?connect=${client}`]]);
    // Set quota is then one of the menu's rows, with the rest of what the key takes.
    expect(await menu(user)).toEqual(['Change role', 'Set quota', 'Rename', 'Revoke']);
    cleanup();
    // A key with no client opens the grid of clients.
    await renderSettled({ routes: [oneKey({}), ...traced([]), ...all()], hash: '#/agents/shop-web' });
    expect(filled()).toEqual([['Connect', '#/agents?connect=']]);
    cleanup();
    // A revoked key takes no action: Connect is the one button, and its menu is not drawn.
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/triage-agent' });
    expect(filled().map((b) => b[0])).toEqual(['Connect']);
    expect(within(header()).queryByRole('button', { name: /^More/ })).toBeNull();
    cleanup();
    // Its first call arrived before its last use was written: it is in use, and Set quota is the filled button.
    await renderSettled({ routes: [...plain(1), ...all()], hash: '#/agents/ci-deploy' });
    await within(header()).findByText('Active: made its first call');
    expect(filled().map((b) => b[0])).toEqual(['Set quota']);
  });

  it('draws four tiles from one query, each a link to the calls behind its number', async () => {
    const { calls } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    for (const label of ['Spend, 7 days', 'Calls, 7 days', 'Error rate, 7 days', 'p95 latency, 7 days']) {
      expect(screen.getByText(label)).toBeTruthy();
    }
    const asked = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}'));
    const tiles = asked.filter((b) => b.compare === 'previous');
    expect(tiles).toHaveLength(1);
    expect(tiles[0].where).toBe('caller:support-bot');
    expect(tiles[0].since).toBe('2026-12-09T00:00:00Z');
    const tile = (label: string) => screen.getByText(label).closest('.tile')!;
    // A number of the last 7 days opens those days' calls: Dec 9 to Dec 15, the list ending before Dec 16.
    expect(tile('Spend, 7 days').getAttribute('href')).toBe(WEEK);
    expect(tile('Calls, 7 days').getAttribute('href')).toBe(WEEK);
    // The rate opens the attempts that are not ok, so the calls that failed and the refused ones it counts too: no
    // outcome in the address, which the Calls page reads as the calls that ended in an error alone.
    expect(tile('Error rate, 7 days').getAttribute('href')).toBe(WEEK.replace('&since', '+-status%3Aok&since'));
    // The p95 opens the calls at or above it, which the server filters: no order of the page the list has loaded.
    expect(tile('p95 latency, 7 days').getAttribute('href')).toMatch(/^#\/calls\?q=caller%3Asupport-bot\+latency%3A%3E%3D\d+&since=2026-12-09&until=2026-12-16$/);
    // All four say so the same way: the chevron by the label.
    expect(document.querySelectorAll('.tiles a.tile .tile-l .go')).toHaveLength(4);
  });

  it('leads from the error rate and the p95 to lists that are true in the demo: neither is empty behind its number', async () => {
    // Nov 28 holds a day on which the demo's calls failed. The call list is the demo's own, of the ledger the tiles count.
    vi.setSystemTime(new Date('2026-11-28T12:00:00Z'));
    const noTraces: FixtureRoute = { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [] } }) };
    await renderSettled({ routes: [noTraces, ...callFixtures, ...all()], hash: '#/agents/support-bot' });
    const tile = (label: string) => screen.getByText(label).closest('.tile')!;
    // What the Calls page asks the server under a tile's address.
    const behind = async (label: string) => {
      const place = placeFromUrl(parseHash(tile(label).getAttribute('href')!).query);
      expect([place.outcome, place.sort], label).toEqual([undefined, undefined]);
      return (await api.get<CallList>('/admin/v1/calls', { ...placeQuery(place, new Date()), limit: 500 })).calls;
    };
    expect(tile('Error rate, 7 days').querySelector('.tile-v')!.textContent).not.toBe('0%');
    const failed = await behind('Error rate, 7 days');
    expect(failed.length).toBeGreaterThan(0);
    expect(failed.every((r) => r.caller === 'support-bot' && r.status !== 'ok')).toBe(true);
    const least = Number(/latency%3A%3E%3D(\d+)/.exec(tile('p95 latency, 7 days').getAttribute('href')!)![1]);
    const slow = await behind('p95 latency, 7 days');
    expect(slow.length).toBeGreaterThan(0);
    expect(slow.every((r) => r.caller === 'support-bot' && (r.latency_ms ?? 0) >= least)).toBe(true);
  });

  it('draws a vendor bar in the neutral fill, and red only for a vendor that is failing for this agent', async () => {
    const byVendor = (failed: Record<string, number>, sent: Record<string, number>): FixtureRoute => {
      const real = all().find((r) => r.method === 'POST' && r.path === '/admin/v1/query')!;
      const answer = (of: Record<string, number>, measure: string) => ({ body: {
        columns: [{ name: 'vendor', kind: 'dimension' }, { name: measure, kind: 'measure' }], totals: { values: [Object.values(of).reduce((a, b) => a + b, 0)] },
        rows: Object.entries(of).map(([k, v]) => ({ keys: [k], values: [v] })),
      } });
      return {
        method: 'POST', path: '/admin/v1/query',
        reply: (req, match) => {
          const b = JSON.parse(req.body ?? '{}');
          if (b.by?.[0] !== 'vendor') return real.reply(req, match);
          return b.measures[0] === 'errors' ? answer(failed, 'errors') : answer(sent, 'attempts');
        },
      };
    };
    const { calls } = await renderSettled({ routes: [byVendor({ 'fake-a': 60, 'fake-b': 4, 'fake-c': 9 }, { 'fake-a': 600, 'fake-b': 400 }), ...traced([]), ...all()], hash: '#/agents/support-bot' });
    const bars = () => [...screen.getByRole('region', { name: 'Failed attempts by vendor' }).querySelectorAll('.hb-row')].map((r) => [r.querySelector('.hb-l')!.textContent, r.querySelector('.hb-t')!.className]);
    // fake-a failed a tenth of its attempts. fake-b failed a hundredth, and nothing says how many fake-c took.
    expect(bars()).toEqual([['fake-a', 'hb-t fail'], ['fake-c', 'hb-t'], ['fake-b', 'hb-t']]);
    const asked = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}'));
    expect(asked.filter((b) => b.by?.[0] === 'vendor').map((b) => [b.measures[0], b.where]).sort()).toEqual([['attempts', 'caller:support-bot'], ['errors', 'caller:support-bot -status:ok']]);
    // The operations' bars beside it were never red.
    expect(screen.getByRole('region', { name: 'Calls by operation' }).querySelector('.hb-t.fail')).toBeNull();
    // The card says what its red means, under its bars: the red swatch, then the rule.
    // It is the card's caption, not the legend slot the kit no longer takes.
    const key = screen.getByRole('region', { name: 'Failed attempts by vendor' }).querySelector('.cc-cap')!;
    expect(key.textContent).toBe("Over 5.0% of the vendor's attempts failed");
    expect(key.querySelector('i')!.className).toBe('ch-sw ch-fail');
    expect(document.querySelector('.cc-legend')).toBeNull();
    expect(screen.getByRole('region', { name: 'Calls by operation' }).querySelector('.cc-cap')).toBeNull();
    cleanup();
    // With no vendor failing no bar is red, and the card has nothing to explain.
    await renderSettled({ routes: [byVendor({ 'fake-a': 6, 'fake-b': 4 }, { 'fake-a': 600, 'fake-b': 400 }), ...traced([]), ...all()], hash: '#/agents/support-bot' });
    expect(bars()).toEqual([['fake-a', 'hb-t'], ['fake-b', 'hb-t']]);
    expect(screen.getByRole('region', { name: 'Failed attempts by vendor' }).querySelector('.cc-cap')).toBeNull();
    cleanup();
    // A call that failed before it reached a vendor has none: its bar says so, and leads to no vendor's page.
    await renderSettled({ routes: [byVendor({ 'fake-a': 6, '': 9 }, { 'fake-a': 600, '': 9 }), ...traced([]), ...all()], hash: '#/agents/support-bot' });
    const card = screen.getByRole('region', { name: 'Failed attempts by vendor' });
    expect([...card.querySelectorAll('.hb-row')].map((r) => [r.querySelector('.hb-l')!.textContent, r.tagName, r.getAttribute('href')])).toEqual([
      ['No vendor', 'DIV', null], ['fake-a', 'A', '#/vendors/fake-a'],
    ]);
    expect(card.querySelector('a[href="#/vendors/"]')).toBeNull();
    // It is no vendor, so it is not a vendor that is failing, whatever share of its attempts failed.
    expect(card.querySelector('.hb-t.fail')).toBeNull();
    expect(card.querySelector('.cc-cap')).toBeNull();
  });

  it('keeps the chart cards of a row one height, and the three cards of facts too, their buttons on one line', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const own = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/agent.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(own).toMatch(/\.agp \.agp-three\{[^}]*align-items:stretch/);
    // The cards of facts are stretched to the tallest as the charts are, and a card's facts take the room its
    // buttons leave: the buttons stand at the foot of the card, on one line across the three.
    expect(own).not.toContain('align-items:start');
    expect(own).toMatch(/\.agp \.agp-card\{display:flex;flex-direction:column;/);
    expect(own).toMatch(/\.agp \.agp-body\{[^}]*flex:1/);
    // No rule that gives a line a capital it was not written with.
    expect(own).not.toContain('first-letter');
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    expect(card('Quota').parentElement!.className).toBe('agp-three');
    for (const name of ['What it may do', 'Quota', 'Key']) expect(card(name).lastElementChild!.className, name).toBe('agp-foot');
    expect(screen.getByRole('region', { name: 'Spend by day' }).parentElement!.className).toBe('agp-three');
  });

  it('puts one error with Try again in place of the tiles when their query fails', async () => {
    let fail = true;
    const broken = failing('POST', '/admin/v1/query', 'The query failed.', () => fail, (body) => JSON.parse(body || '{}').compare === 'previous');
    const { user } = await renderSettled({ routes: [broken, ...traced([]), ...all()], hash: '#/agents/support-bot' });
    expect(screen.queryByText('Spend, 7 days')).toBeNull();
    const failed = screen.getByText('The query failed.').closest('.empty') as HTMLElement;
    fail = false;
    await user.click(within(failed).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Spend, 7 days')).toBeTruthy();
  });

  it('draws the three chart cards, each from its own read', async () => {
    const { calls } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    for (const title of ['Spend by day', 'Calls by operation', 'Failed attempts by vendor']) expect(screen.getByRole('region', { name: title })).toBeTruthy();
    const spend = calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/spend').map((c) => c.query);
    const daily = spend.find((q) => q.get('interval') === 'day');
    expect([daily?.get('by'), daily?.get('caller'), daily?.get('since')]).toEqual(['caller', 'support-bot', '2026-12-02T00:00:00.000Z']);
    expect(spend.some((q) => q.get('by') === 'operation' && q.get('limit') === '1000' && q.get('caller') === 'support-bot')).toBe(true);
    const asked = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}'));
    expect(asked.some((b) => b.where === 'caller:support-bot -status:ok' && b.by?.[0] === 'vendor')).toBe(true);
    // The week beside the week before, each named in the chart's legend.
    const days = screen.getByRole('region', { name: 'Spend by day' });
    expect(within(days).getAllByText('This week').length).toBeGreaterThan(0);
    expect(within(days).getAllByText('Week before').length).toBeGreaterThan(0);
    // support-bot calls agents.plan in the demo: its row links to the operation.
    const ops = screen.getByRole('region', { name: 'Calls by operation' });
    expect(within(ops).getByRole('link', { name: /^agents\.plan, / }).getAttribute('href')).toBe('#/operations/agents.plan');
  });

  it("links each chart's total to the week's calls it counts, the failed ones for the errors", async () => {
    // Nov 28 holds a day on which the demo's calls failed.
    vi.setSystemTime(new Date('2026-11-28T12:00:00Z'));
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    const total = (title: string) => screen.getByRole('region', { name: title }).querySelector('a.cc-v')!;
    const week = '#/calls?q=caller%3Asupport-bot&since=2026-11-22&until=2026-11-29';
    expect(total('Spend by day').getAttribute('href')).toBe(week);
    expect(total('Calls by operation').getAttribute('href')).toBe(week);
    expect(total('Failed attempts by vendor').getAttribute('href')).toBe('#/calls?q=caller%3Asupport-bot+-status%3Aok&since=2026-11-22&until=2026-11-29');
  });

  it('gives each chart card an expand control: the chart large on a dashboard, for this agent and this week', async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    const now = new Date();
    for (const [title, chart] of [['Spend by day', 'spend'], ['Calls by operation', 'calls'], ['Failed attempts by vendor', 'errors']] as const) {
      const expand = within(screen.getByRole('region', { name: title })).getByRole('link', { name: `Expand ${title}` });
      expect(expand.getAttribute('href'), title).toBe(chartHref('support-bot', [], now, chart));
      expect(expand.getAttribute('href'), title).toContain('where=caller%3Asupport-bot');
    }
  });

  it('agrees with itself in the demo: the tiles, the charts and the errors count the same calls', async () => {
    vi.setSystemTime(new Date('2026-11-28T12:00:00Z'));
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    const tile = (label: string) => screen.getByText(label).closest('.tile')!.querySelector('.tile-v')!.textContent!;
    const total = (title: string) => screen.getByRole('region', { name: title }).querySelector('.cc-v')!.textContent!;
    const number = (text: string) => Number(text.replace(/[$,%]/g, ''));
    expect(number(tile('Calls, 7 days'))).toBeGreaterThan(0);
    expect(total('Calls by operation')).toBe(tile('Calls, 7 days'));
    expect(total('Spend by day')).toBe(tile('Spend, 7 days'));
    // The card counts failed attempts and is named for them; the tile's rate is of the calls no attempt answered. So
    // the rate is no more than the attempts' share of the calls the tile counts, and the two names do not read as one.
    const failed = number(total('Failed attempts by vendor'));
    expect(failed).toBeGreaterThan(0);
    expect(number(tile('Error rate, 7 days'))).toBeGreaterThan(0);
    expect(number(tile('Error rate, 7 days'))).toBeLessThanOrEqual((failed / number(tile('Calls, 7 days'))) * 100 + 0.05);
  });

  it('names the tile and the card for what each counts: the rate of failed calls, and the failed attempts by vendor', async () => {
    vi.setSystemTime(new Date('2026-11-28T12:00:00Z'));
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    expect(screen.getByText('Error rate, 7 days').closest('.tile')).toBeTruthy();
    const card = within(screen.getByRole('region', { name: 'Failed attempts by vendor' }));
    expect(card.getByRole('list', { name: 'Failed attempts by vendor' })).toBeTruthy();
    expect(card.getByRole('link', { name: 'Expand Failed attempts by vendor' })).toBeTruthy();
    expect(screen.queryByText(/Errors by vendor/)).toBeNull();
  });

  it('says no failed attempts, not no failed calls, when the week had none', async () => {
    const none: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: () => ({ body: { columns: [{ name: 'errors', kind: 'measure', unit: 'count', additive: true }], filters: [], source: 'rollup', approximate: false, rows: [], totals: { keys: [], values: [0] } } }),
    };
    await renderSettled({ routes: [none, ...traced([]), ...all()], hash: '#/agents/support-bot' });
    const card = within(screen.getByRole('region', { name: 'Failed attempts by vendor' }));
    expect(card.getByText('No failed attempts in the last 7 days')).toBeTruthy();
  });

  it('counts every call in Calls by operation: the busiest ten by calls, the rest as Others', async () => {
    // Twelve operations, the cheapest of them the busiest: a cut by cost would leave it out.
    const byOp = Array.from({ length: 12 }, (_, i) => ({ key: i ? `support.op${i}` : 'support.tag', calls: i ? i : 500, cost_usd: i ? 10 * i : 0.01 }));
    const real = all().filter((r) => r.method === 'GET' && r.path === '/admin/v1/spend');
    const ops: FixtureRoute = {
      method: 'GET', path: '/admin/v1/spend',
      reply: (req, match) => (req.query.get('by') === 'operation' ? { body: { rows: byOp, total: { calls: 566, cost_usd: 660.01 } } } : real[0].reply(req, match)),
    };
    const { calls } = await renderSettled({ routes: [ops, ...traced([]), ...all()], hash: '#/agents/support-bot' });
    // The read is not cut to the ten costliest: the page ranks by calls itself.
    const asked = calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/spend').map((c) => c.query).find((q) => q.get('by') === 'operation');
    expect(asked?.get('limit')).toBe('1000');
    const card = within(screen.getByRole('region', { name: 'Calls by operation' }));
    const list = within(card.getByRole('list', { name: 'Calls by operation' })).getAllByRole('listitem').map((li) => li.textContent);
    expect(list).toHaveLength(11);
    expect(list[0]).toBe('support.tag500');
    expect(list[1]).toBe('support.op1111');
    // The two least busy are one last line, and no link: there is no one operation behind it.
    expect(list[10]).toBe('Others3');
    expect(card.queryByRole('link', { name: /^Others/ })).toBeNull();
    // 500 + 1 + ... + 11.
    expect(card.getByText('566')).toBeTruthy();
  });

  it('labels the days of Spend by day as the UTC days they are, also west of UTC', async () => {
    const tz = process.env.TZ;
    process.env.TZ = 'America/New_York'; // here a UTC day's midnight is the evening before
    try {
      await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
      const days = within(screen.getByRole('region', { name: 'Spend by day' }));
      // The demo's clock is in Dec 15 UTC: the week ends on it, and starts on Dec 9.
      expect(days.getAllByText('Dec 15').length).toBeGreaterThan(0);
      expect(days.getAllByText('Dec 9').length).toBeGreaterThan(0);
      expect(days.queryByText('Dec 8')).toBeNull();
    } finally {
      if (tz === undefined) delete process.env.TZ;
      else process.env.TZ = tz;
    }
  });

  it('draws the running day of Spend by day apart: a dashed step into it, named "Today so far"', async () => {
    // Half an hour into a UTC day, today's spend is a sliver of a day's: drawn as a whole day it reads as a drop.
    vi.setSystemTime(new Date('2026-11-28T00:30:00Z'));
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    const days = screen.getByRole('region', { name: 'Spend by day' });
    // This week's line is solid up to yesterday and dashed from there, as on Spend and the dashboards.
    expect(days.querySelector('path[data-open="week"]')?.classList.contains('ch-open')).toBe(true);
    const legend = [...days.querySelectorAll('.ch-legend li')].map((k) => k.textContent);
    expect(legend).toEqual(['This week', 'Week before', 'Today so far']);
    // The days keep their labels: the week still ends on today and starts six days before.
    expect(within(days).getAllByText('Nov 28').length).toBeGreaterThan(0);
    expect(within(days).getAllByText('Nov 22').length).toBeGreaterThan(0);
    // The hidden table says it too.
    expect(within(days).getByRole('rowheader', { name: 'Nov 28, so far' })).toBeTruthy();
  });

  it('lists the recent traces of its calls, newest first, status first', async () => {
    const { calls } = await renderSettled({ routes: [...traced(['a', 'a', 'b']), ...all()], hash: '#/agents/support-bot' });
    // Every chart has a hidden table of its own: the queries are scoped to this one.
    const table = within(await screen.findByRole('table', { name: 'Recent traces' }));
    const rows = table.getAllByRole('row').filter((r) => r.querySelector('td'));
    expect(rows).toHaveLength(2);
    // b started a minute after a, so it lists first.
    expect(table.getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['#/traces/t/b', '#/traces/t/a']);
    expect(table.getByRole('img', { name: 'Error' })).toBeTruthy();
    expect(table.getByRole('img', { name: 'Success' })).toBeTruthy();
    expect(rows[0].querySelectorAll('.chip')).toHaveLength(3);
    const first = calls.find((c) => c.method === 'GET' && c.path === '/admin/v1/calls');
    expect([first?.query.get('q'), first?.query.get('limit')]).toEqual(['caller:support-bot', '100']);
    const asked = calls.find((c) => c.method === 'GET' && c.path === '/admin/v1/traces');
    expect(asked?.query.get('q')).toBe('trace_id:a,b');
    // Every call of its month, not the week's alone: the block lists its latest, whenever they were.
    expect(screen.getByRole('link', { name: 'See all calls' }).getAttribute('href')).toBe(MONTH);
  });

  it('writes the costs of its recent traces with one precision', async () => {
    // One trace cost under a cent: every row of the column has its four decimals (the kit's costDecimals).
    const costs: Record<string, number> = { a: 0.0042, b: 0.25 };
    const listed: FixtureRoute = { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: ['a', 'b'].map((id, i) => TRACE(i + 1, { trace_id: id, cost_usd: costs[id] })) } }) };
    await renderSettled({ routes: [listed, ...traced(['a', 'b']), ...all()], hash: '#/agents/support-bot' });
    const table = await screen.findByRole('table', { name: 'Recent traces' });
    const chips = [...table.querySelectorAll('tbody tr')].map((tr) => tr.querySelectorAll('.chip')[2]);
    expect(chips.map((c) => c.textContent)).toEqual(['$0.2500', '$0.0042']);
    expect(chips.map((c) => c.className)).toEqual(['chip nums', 'chip nums']);
  });

  it('writes the costs of its recent calls with one precision, when no trace lists them', async () => {
    // plain's calls cost $0.0000032 each: a column has four decimals at most, so each reads as under the least
    // they say, with the amount in its chip's tooltip.
    await renderSettled({ routes: [...plain(3), ...all()], hash: '#/agents/support-bot' });
    const table = await screen.findByRole('table', { name: 'Recent calls' });
    const at = within(table).getAllByRole('columnheader').findIndex((h) => h.textContent === 'Cost');
    const chips = [...table.querySelectorAll('tbody tr')].map((tr) => tr.children[at].querySelector('.chip')!);
    expect(chips.map((c) => c.textContent)).toEqual(['<$0.0001', '<$0.0001', '<$0.0001']);
    expect(chips.map((c) => c.getAttribute('title'))).toEqual(['$0.0000032', '$0.0000032', '$0.0000032']);
    expect(chips.map((c) => c.className)).toEqual(['chip nums', 'chip nums', 'chip nums']);
  });

  it('says an agent that was never used has no calls yet, under a title that names calls, and asks for no trace', async () => {
    // ci-deploy has no last use in the demo.
    const { calls } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/ci-deploy' });
    expect(await screen.findByText('No calls yet')).toBeTruthy();
    expect(screen.getByText('Its calls and traces show here once this agent makes a call.')).toBeTruthy();
    expect(screen.queryByText(/carry a trace id/)).toBeNull();
    // The title and the sentence name one thing.
    expect(screen.getByRole('heading', { name: 'Recent calls' })).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Recent traces' })).toBeNull();
    expect(screen.getByRole('link', { name: 'Open its calls' }).getAttribute('href')).toBe('#/calls?q=caller%3Aci-deploy&since=2026-12-01&until=2027-01-01');
    expect(calls.some((c) => c.path === '/admin/v1/traces')).toBe(false);
  });

  it('never says "yet" of a key that was used or is revoked: its calls are only not kept', async () => {
    // support-bot was used an hour ago, and the ledger answers none of its calls.
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    expect(await screen.findByText('No calls to list')).toBeTruthy();
    expect(screen.getByText("None of this agent's calls is kept now.")).toBeTruthy();
    expect(screen.queryByText('No calls yet')).toBeNull();
    expect(screen.getByRole('heading', { name: 'Recent calls' })).toBeTruthy();
    cleanup();
    // old-ingest is a revoked API key with no last use: it makes no call any more.
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/old-ingest' });
    expect(await screen.findByText('No calls to list')).toBeTruthy();
    expect(screen.getByText("None of this key's calls is kept now.")).toBeTruthy();
  });

  it('lists its latest calls as Recent calls when no trace is listed for them', async () => {
    // A plain call has a trace id of its own, and the trace list holds a trace only once a span was sent for it:
    // the card never says "No traces yet" about an agent that has calls.
    const { calls } = await renderSettled({ routes: [...plain(7), ...all()], hash: '#/agents/support-bot' });
    const table = within(await screen.findByRole('table', { name: 'Recent calls' }));
    expect(screen.getByRole('heading', { name: 'Recent calls' })).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Recent traces' })).toBeNull();
    expect(screen.queryByText('No traces yet')).toBeNull();
    expect(screen.queryByText('No calls to list')).toBeNull();
    // The five newest, as the calls come, each a link to its call; a call that failed and retried is one row.
    expect(table.getAllByRole('link', { name: /^demo\.hello/ }).map((a) => a.getAttribute('href'))).toEqual(['#/calls/c0', '#/calls/c1', '#/calls/c2', '#/calls/c3', '#/calls/c4']);
    const rows = table.getAllByRole('row').filter((r) => r.querySelector('td'));
    expect(rows).toHaveLength(5);
    expect(within(rows[0]).getByRole('img', { name: 'Success' })).toBeTruthy();
    expect(rows[0].textContent).toContain('fake-small');
    expect(rows[0].textContent).toContain('7\u00a0ms');
    // The traces were asked for, and none is listed.
    expect(calls.find((c) => c.path === '/admin/v1/traces')?.query.get('q')).toBe('trace_id:c0,c1,c2,c3,c4');
    expect(screen.getByRole('link', { name: 'See all calls' }).getAttribute('href')).toBe(MONTH);
  });

  it('opens a call from its row in Recent calls', async () => {
    const { user } = await renderSettled({ routes: [...plain(2), ...all()], hash: '#/agents/support-bot' });
    const table = within(await screen.findByRole('table', { name: 'Recent calls' }));
    await user.click(table.getAllByRole('row').filter((r) => r.querySelector('td'))[1]);
    expect(window.location.hash).toBe('#/calls/c1');
  });

  it('keeps Recent traces when one of its calls has a listed trace', async () => {
    const some: FixtureRoute = { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: [TRACE(1, { trace_id: 'c1' })] } }) };
    await renderSettled({ routes: [some, ...plain(3), ...all()], hash: '#/agents/support-bot' });
    const table = within(await screen.findByRole('table', { name: 'Recent traces' }));
    expect(table.getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['#/traces/t/c1']);
    expect(screen.queryByRole('table', { name: 'Recent calls' })).toBeNull();
  });

  it('offers Try again when the traces cannot be read', async () => {
    let fail = true;
    const broken = failing('GET', '/admin/v1/traces', 'The traces are away.', () => fail);
    const { user } = await renderSettled({ routes: [broken, ...traced(['a']), ...all()], hash: '#/agents/support-bot' });
    const block = screen.getByRole('heading', { name: 'Recent traces' }).closest('section') as HTMLElement;
    expect(within(block).getByRole('alert')).toBeTruthy();
    fail = false;
    await user.click(within(block).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table', { name: 'Recent traces' })).toBeTruthy();
  });

  it('says what it may do, its quota and its key', async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    const may = card('What it may do');
    // The role is the kit's soft tag in the card's head, never ringed like a button.
    const tag = may.querySelector('.card-h .chip')!;
    expect([tag.textContent, tag.className, tag.tagName]).toEqual(['Role: Change', 'chip sm', 'SPAN']);
    // One line a permission, in the roles' order: a check for what its role may do, a dash for the rest, which a
    // screen reader hears as not allowed. Its two grants follow as lines of their own, in words.
    expect(mayLines(may)).toEqual([
      ['Make AI calls', 'check', ''],
      ['Read the registry, spend, calls and the audit trail', 'check', ''],
      ['Change models, operations, prompts, experiments, evals and alerts', 'check', ''],
      ['Manage vendors, keys, secrets, project settings and members', '–', ', not allowed'],
      // Worded as the roles' lines above them: what the key may do, not what it does.
      ['Set tenant keys', 'check', ''],
      ['Set bucket limits of budget support', 'check', ''],
    ]);
    // No sentence of prose in a narrow column beside a key.
    expect(within(may).queryByText('Role')).toBeNull();
    expect(within(may).queryByText(/^Also change the registry/)).toBeNull();
    // The client the key was made for is a fact of the key, not a thing it may do: it leads the key's facts.
    expect(within(may).queryByText('Client')).toBeNull();
    expect(within(may).queryByText('Claude Code')).toBeNull();
    // The facts of a card are the kit's table of keys and values.
    for (const name of ['Quota', 'Key']) expect(card(name).querySelector('dl.kv.plain'), name).toBeTruthy();
    const key = card('Key');
    expect([...key.querySelectorAll('dl.kv dt')].map((dt) => dt.textContent)).toEqual(['Client', 'Prefix', 'Last used', 'Created']);
    expect(key.querySelector('dl.kv dd')!.textContent).toBe('Claude Code');
    expect(within(key).getByText(/^bobr_Tf6pAa2/)).toBeTruthy();
    expect(within(key).getByText('Last used')).toBeTruthy();
    expect(within(key).getByText(/ by bo@example\.com$/)).toBeTruthy();
    // The demo gives support-bot a quota of 3,000 a month that switches model at its limit.
    const quota = card('Quota');
    expect(within(quota).getByText(/^of \$3,000\.00 a month\. .+ used/)).toBeTruthy();
    expect(within(quota).getByText(/^At the limit: switch to .+\. Alerts at \d+%\.$/)).toBeTruthy();
    // Its bar is the kit's meter, which says the share the sentence under it says.
    const meter = within(quota).getByRole('meter', { name: 'Quota used' });
    expect(meter.className).toBe('mtr');
    expect(meter.getAttribute('aria-valuetext')).toMatch(/^\d+% used$/);
    expect(within(quota).getByText(new RegExp(` ${meter.getAttribute('aria-valuetext')}`))).toBeTruthy();
    expect(quota.querySelector('.qt-bar, .agp-bar')).toBeNull();
    expect(within(quota).getByRole('link', { name: /quota\.caller\.support-bot/ }).getAttribute('href')).toMatch(/^#\/budget\//);
    // The budget is the kit's tag for one, a name in the text face: mono is for an id, and a budget's name is none.
    const budget = within(quota).getByRole('link', { name: /quota\.caller\.support-bot/ });
    expect([budget.className, budget.querySelector('.mono')]).toEqual(['chip ol', null]);
    // A grant's budget is a link to it too, in the line that says the grant.
    expect(within(may).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/budget/support');
    expect(may.querySelector('.agp-may .mono')).toBeNull();
    // The key has a quota, so the header's filled button changes it and the card only removes it: the page offers
    // the change once, and nothing on it offers to set what is set.
    expect(within(quota).getAllByRole('button').map((b) => b.textContent)).toEqual(['Remove quota']);
    expect(screen.queryByRole('button', { name: 'Set quota' })).toBeNull();
    const change = screen.getByRole('button', { name: 'Change quota' });
    expect([change.className, header().contains(change)]).toEqual(['btn pri sm', true]);
  });

  it('changes the quota from its card for a key that is not in use yet: the filled button is then Connect', async () => {
    const quotas: FixtureRoute = {
      method: 'GET', path: '/admin/v1/quotas',
      reply: () => ({ body: { quotas: [{ budget: 'quota.caller.shop-web', caller: 'shop-web', limit_usd: 100, window: 'month', alert_at: 0.8, at_limit: 'block', spent_usd: 0, share: 0 }] } }),
    };
    await renderSettled({ routes: [oneKey({}), quotas, ...traced([]), ...all()], hash: '#/agents/shop-web' });
    expect(document.querySelector('.btn.pri')!.textContent).toBe('Connect');
    expect(within(card('Quota')).getAllByRole('button').map((b) => b.textContent)).toEqual(['Change quota', 'Remove quota']);
  });

  it("writes the key's times in UTC with the zone and the year, wherever the browser is", async () => {
    const tz = process.env.TZ;
    process.env.TZ = 'America/New_York';
    try {
      await renderSettled({ routes: [oneKey({ last_used_at: '2026-12-15T02:35:10Z', created_at: '2025-03-01T00:05:00Z' }), ...traced([]), ...all()], hash: '#/agents/shop-web' });
      const at = (label: string) => within(card('Key')).getByText(label).nextElementSibling!.textContent;
      expect([at('Last used'), at('Created')]).toEqual(['Dec 15, 2026, 02:35 UTC', expect.stringMatching(/^Mar 1, 2025, 00:05 UTC/)]);
    } finally {
      if (tz === undefined) delete process.env.TZ;
      else process.env.TZ = tz;
    }
  });

  it('has Set quota once on the page of a key in use with no quota: the filled button, and no button in the card', async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/ops-agent' });
    expect(within(card('Quota')).getByText('No quota. It may spend without a limit of its own.')).toBeTruthy();
    expect(within(card('Quota')).queryAllByRole('button')).toEqual([]);
    expect(card('Quota').querySelector('.agp-foot')).toBeNull();
    const set = screen.getAllByRole('button', { name: 'Set quota' });
    expect(set.map((b) => [b.className, header().contains(b)])).toEqual([['btn pri sm', true]]);
  });

  it("writes a key's role with the word the roles table has for it, and checks what that role may do", async () => {
    for (const [i, r] of ROLES.entries()) {
      await renderSettled({ routes: [oneKey({ role: r.role }), ...traced([]), ...all()], hash: '#/agents/shop-web' });
      const may = card('What it may do');
      expect(may.querySelector('.card-h .chip')!.textContent, r.role).toBe(`Role: ${r.label}`);
      // The roles build on each other: a role may do what the ones before it may.
      expect(mayLines(may).map((l) => l[1]), r.role).toEqual(ROLES.map((_, at) => (at <= i ? 'check' : '–')));
      expect(mayLines(may).map((l) => l[0])).toEqual(ROLES.map((x) => x.may));
      cleanup();
    }
  });

  it("says when the quota's window starts again, as its budget does, and asks only for a key with a quota", async () => {
    const budgets: FixtureRoute = {
      method: 'GET', path: '/admin/v1/budgets',
      reply: () => ({ body: { budgets: [
        { name: 'monthly-cap', spec: { timezone: 'UTC' }, resets_at: '2026-12-16T00:00:00Z' },
        { name: 'quota.caller.support-bot', spec: { timezone: 'UTC' }, window_start: '2026-12-01T00:00:00Z', resets_at: '2027-01-01T00:00:00Z' },
      ] } }),
    };
    await renderSettled({ routes: [budgets, ...traced([]), ...all()], hash: '#/agents/support-bot' });
    expect(within(card('Quota')).getByText('Resets Jan 1, 00:00 UTC').closest('.card-h')).toBeTruthy();
    cleanup();
    // A budget list that does not answer, or has no row for the quota, leaves the line out: the card is whole without it.
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    expect(within(card('Quota')).getByText(/^of \$3,000\.00 a month\./)).toBeTruthy();
    expect(within(card('Quota')).queryByText(/^Resets /)).toBeNull();
    cleanup();
    const { calls } = await renderSettled({ routes: [budgets, ...traced([]), ...all()], hash: '#/agents/ci-deploy' });
    expect(within(card('Quota')).queryByText(/^Resets /)).toBeNull();
    expect(calls.some((c) => c.path === '/admin/v1/budgets')).toBe(false);
  });

  it("reads the budget list again when the quota changes, so the card's head says the new window's reset", async () => {
    // The budget list answers the quota's budget as the quota is at that read: a month's window, then a day's.
    let reads = 0;
    const budgets: FixtureRoute = {
      method: 'GET', path: '/admin/v1/budgets',
      reply: () => ({ body: { budgets: [
        { name: 'quota.caller.support-bot', spec: { timezone: 'UTC' }, resets_at: reads++ ? '2026-12-16T00:00:00Z' : '2027-01-01T00:00:00Z' },
      ] } }),
    };
    const { user } = await renderSettled({ routes: [budgets, ...traced([]), ...all()], hash: '#/agents/support-bot' });
    expect(within(card('Quota')).getByText('Resets Jan 1, 00:00 UTC')).toBeTruthy();
    await user.click(within(header()).getByRole('button', { name: 'Change quota' }));
    const dialog = screen.getByRole('dialog', { name: 'Set quota · support-bot' });
    await user.click(within(dialog).getByRole('button', { name: 'Day' }));
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: /^Apply / }));
    await toast();
    await waitFor(() => expect(within(card('Quota')).getByText(/^of \$3,000\.00 a day\./)).toBeTruthy());
    await waitFor(() => expect(within(card('Quota')).getByText('Resets Dec 16, 00:00 UTC')).toBeTruthy());
    expect(within(card('Quota')).queryByText('Resets Jan 1, 00:00 UTC')).toBeNull();
  });

  it("draws the quota's meter grey, amber from its alert on and red past its limit", async () => {
    const quotaAt = (share: number): FixtureRoute => ({
      method: 'GET', path: '/admin/v1/quotas',
      reply: () => ({ body: { quotas: [{ budget: 'quota.caller.support-bot', caller: 'support-bot', limit_usd: 100, window: 'month', alert_at: 0.8, at_limit: 'block', spent_usd: share * 100, share }] } }),
    });
    for (const [share, fill, text] of [[0.5, 'mtr-fill', '50% used'], [0.8, 'mtr-fill warn', '80% used'], [1.38, 'mtr-fill fail', '138% used']] as const) {
      await renderSettled({ routes: [quotaAt(share), ...traced([]), ...all()], hash: '#/agents/support-bot' });
      const meter = within(card('Quota')).getByRole('meter', { name: 'Quota used' });
      expect(meter.querySelector('.mtr-fill')?.className, text).toBe(fill);
      expect(meter.getAttribute('aria-valuetext')).toBe(text);
      // Past the limit the bar is full, and nothing is left to say.
      expect((meter.querySelector('.mtr-fill') as HTMLElement).style.width).toBe(share > 1 ? '100%' : `${share * 100}%`);
      expect(within(card('Quota')).queryByText(/ left\.$/) === null).toBe(share > 1);
      cleanup();
    }
  });

  it("names the tenant a key is bound to, and says when it has no grant and no quota", async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/checkout-web' });
    const may = card('What it may do');
    expect(within(may).getByRole('link', { name: 'tenant-a' }).getAttribute('href')).toBe('#/tenants/tenant-a');
    // A key with no grant has the role's four lines and no more.
    expect(mayLines(may).map((l) => l[1])).toEqual(['check', '–', '–', '–']);
    expect(within(may).queryByText('Client')).toBeNull();
  });

  it("offers the list's actions to an admin on a live key, and Remove quota only with a quota", async () => {
    const { user } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/ci-deploy' });
    expect(within(header()).getByText('Not used yet')).toBeTruthy();
    expect(within(card('Quota')).getByText('No quota. It may spend without a limit of its own.')).toBeTruthy();
    // Its filled button is Connect, so the card is where Set quota is.
    expect(within(card('Quota')).getAllByRole('button').map((b) => b.textContent)).toEqual(['Set quota']);
    expect(screen.getAllByRole('button', { name: 'Set quota' })).toHaveLength(1);
    expect(within(card('Key')).getByText('Never')).toBeTruthy();
    // An action is on the card of what it changes, and in the header's menu, which holds them all.
    expect(within(card('What it may do')).getAllByRole('button').map((b) => b.textContent)).toEqual(['Change role']);
    expect(within(card('Key')).getAllByRole('button').map((b) => b.textContent)).toEqual(['Rename', 'Revoke']);
    expect(await menu(user)).toEqual(['Change role', 'Set quota', 'Rename', 'Revoke']);
    await user.keyboard('{Escape}');
    // The way to its calls is the link of the block that lists them.
    expect(screen.queryByRole('link', { name: 'See its calls' })).toBeNull();
    await user.click(screen.getByRole('link', { name: 'See all calls' }));
    expect(window.location.hash).toBe('#/calls?q=caller%3Aci-deploy&since=2026-12-01&until=2027-01-01');
  });

  it('shows a revoked key with its state and who revoked it, and no action', async () => {
    const { user } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/triage-agent' });
    expect(within(header()).getByText(/^Revoked /)).toBeTruthy();
    expect(within(card('Key')).getByText(/ by bo@example\.com$/)).toBeTruthy();
    expect(within(card('Quota')).getByText('No quota.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Revoke' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Change role' })).toBeNull();
    // No action is left, so no menu is drawn: the ways to its calls stay.
    expect(within(header()).queryByRole('button', { name: /^More/ })).toBeNull();
    expect(within(header()).getByRole('link', { name: 'Calls' }).getAttribute('href')).toBe('#/agents/triage-agent/traces');
    expect(screen.getByRole('link', { name: 'See all calls' })).toBeTruthy();
    expect(user).toBeTruthy();
  });

  it('says when no key has the name', async () => {
    const { calls } = await renderSettled({ routes: all(), hash: '#/agents/nobody' });
    expect(await screen.findByText('No agent or API key named nobody')).toBeTruthy();
    expect(screen.getByText('It may have been renamed. A revoked key stays listed under Revoked.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open Agents' }).getAttribute('href')).toBe('#/agents');
    expect(screen.getByRole('heading', { level: 1, name: 'nobody' })).toBeTruthy();
    expect(within(header()).queryByRole('button', { name: 'More' })).toBeNull();
    expect(within(header()).queryByRole('button', { name: /^Copy the id/ })).toBeNull();
    // Nothing is asked about a caller that is no key.
    expect(calls.some((c) => c.path === '/admin/v1/calls')).toBe(false);
  });

  it("sends a key's id on to the page of its name", async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    const id = within(header()).getByRole('button', { name: /^Copy the id key-/ }).getAttribute('aria-label')!.replace('Copy the id ', '');
    await renderSettled({ routes: [...traced([]), ...all()], hash: `#/agents/${id}` });
    await waitFor(() => expect(location.hash).toBe('#/agents/support-bot'));
  });

  it("tells someone who is not an admin that the page is an admin's, in one state with the way back, and reads nothing for it", async () => {
    const { calls } = await renderSettled({ routes: [me('read'), ...traced([]), ...all()], hash: '#/agents/support-bot' });
    const state = document.querySelector('.agp .empty') as HTMLElement;
    expect(state.querySelector('.empty-t')!.textContent).toBe("Only an admin can open an agent's page");
    expect(within(state).getByText('Agents lists every caller and what it spent.')).toBeTruthy();
    // The way back, and the calls of the caller the address names, which this role can read.
    expect(within(state).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')?.replace(/\?.*/, '')])).toEqual([
      ['Open Agents', '#/agents'], ['Open its calls', '#/calls'],
    ]);
    expect(within(state).getByRole('link', { name: 'Open its calls' }).getAttribute('href')).toContain('support-bot');
    // One state, not a page of dashes: no tile, no chart, no card and no menu, and nothing asked for them.
    expect(document.querySelectorAll('.agp > *')).toHaveLength(1);
    expect(screen.queryByText('Spend, 7 days')).toBeNull();
    expect(screen.queryByRole('group', { name: 'Quota' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Key' })).toBeNull();
    expect(within(header()).getByRole('heading', { level: 1, name: 'support-bot' })).toBeTruthy();
    expect(within(header()).queryByRole('button', { name: 'More' })).toBeNull();
    expect(within(header()).queryByRole('button', { name: /^Copy the id/ })).toBeNull();
    for (const path of ['/admin/v1/keys', '/admin/v1/query', '/admin/v1/spend', '/admin/v1/calls', '/admin/v1/traces']) {
      expect(calls.filter((c) => c.path === path).map((c) => c.path)).toEqual([]);
    }
  });

  it('says the same to a non-admin whatever the address names, since it cannot tell a key from a typo', async () => {
    await renderSettled({ routes: [me('change'), ...traced([]), ...all()], hash: '#/agents/no-such-agent' });
    expect(document.querySelector('.agp .empty-t')!.textContent).toBe("Only an admin can open an agent's page");
    expect(screen.queryByText(/^No agent or API key named/)).toBeNull();
  });

  it('opens from a name in the list, which shows its card on keyboard focus', async () => {
    const { user } = await renderSettled({ routes: all(), hash: '#/agents' });
    const name = within(screen.getByRole('table', { name: 'Agents' })).getByRole('link', { name: 'support-bot' });
    expect(name.getAttribute('href')).toBe('#/agents/support-bot');
    name.focus();
    // The card is the kit's card of an agent, drawn on the body: the one every list that names an agent opens.
    const tip = await screen.findByRole('dialog', { name: 'Agent support-bot' });
    // What the row says (its state's icon, the client, the calls, the spend) is not said again: the card has its
    // quota and its last failed attempt.
    expect(within(tip).queryByText('Idle: last used 1 h ago')).toBeNull();
    expect(within(tip).queryByText('Claude Code')).toBeNull();
    expect(within(tip).queryByText(/ calls, 7 days$/)).toBeNull();
    expect(within(tip).getByText('Monthly quota')).toBeTruthy();
    expect(within(tip).getByText('Last failed attempt')).toBeTruthy();
    expect(within(tip).getByRole('meter', { name: 'support-bot quota used' })).toBeTruthy();
    expect(within(tip).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')?.replace(/\?.*/, '')]).filter(([text]) => text?.startsWith('Open') || text?.startsWith('Calls'))).toEqual([
      ['Open agent', '#/agents/support-bot'], ['Calls, last 24 hours', '#/calls'],
    ]);
    await user.keyboard('{Escape}');
  });

  it("keeps a person's name a link to their calls", async () => {
    await renderSettled({ routes: all(), hash: '#/people' });
    await waitFor(() => expect(within(screen.getByRole('table', { name: 'People' })).getByRole('link', { name: 'ana@example.com' }).getAttribute('href')).toMatch(/^#\/calls\?/));
  });

  it("keeps a caller's name a link to its calls for someone who cannot read the keys", async () => {
    await renderSettled({ routes: [me('read'), ...all()], hash: '#/agents' });
    await waitFor(() => expect(within(screen.getByRole('table', { name: 'Agents' })).getByRole('link', { name: 'support-bot' }).getAttribute('href')).toMatch(/^#\/calls\?/));
  });

  it('renames from the page and follows the new name', async () => {
    const { user, calls } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    await user.click(within(card('Key')).getByRole('button', { name: 'Rename' }));
    const dialog = screen.getByRole('dialog', { name: 'Rename · key support-bot' });
    const field = within(dialog).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'helper-bot');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 1 change' }));

    const done = await toast();
    expect(done.textContent).toContain('Renamed key support-bot to helper-bot.');
    expect(location.hash).toBe('#/agents/helper-bot');
    expect(screen.getByRole('heading', { level: 1, name: 'helper-bot' })).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    // The key is the same one: the page never says the new name is nobody's, and its cards stay.
    expect(screen.queryByText('No agent or API key named helper-bot')).toBeNull();
    await waitFor(() => expect(within(card('Key')).getByText(/^bobr_Tf6pAa2/)).toBeTruthy());
    // Its week is asked again under the new name, with the name it had: the calls from before the rename are its own.
    const wheres = () => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}') as { where: string; compare?: string });
    await waitFor(() => expect(wheres().some((q) => q.compare === 'previous' && q.where === 'caller:helper-bot,support-bot')).toBe(true));
    await waitFor(() => expect(wheres().some((q) => q.where === 'caller:helper-bot,support-bot -status:ok')).toBe(true));
    await waitFor(() => expect(calls.some((c) => c.method === 'GET' && c.path === '/admin/v1/calls' && c.query.get('q') === 'caller:helper-bot,support-bot')).toBe(true));
    // The ways to its calls list them under both names too: the traces block's link, a tile and the chart's total.
    const both = '#/calls?q=caller%3Ahelper-bot%2Csupport-bot&';
    await waitFor(() => expect(screen.getByRole('link', { name: 'See all calls' }).getAttribute('href')).toBe(`${both}since=2026-12-01&until=2027-01-01`));
    expect(screen.getByText('Calls, 7 days').closest('.tile')!.getAttribute('href')).toBe(`${both}since=2026-12-09&until=2026-12-16`);
    expect(screen.getByText('Spend, 7 days').closest('.tile')!.getAttribute('href')).toBe(`${both}since=2026-12-09&until=2026-12-16`);
    // The renamed key spent what it spent under its first name: the fixture counts it under the name it has now.
    expect(screen.getByText('Calls, 7 days').closest('.tile')!.querySelector('.tile-v')!.textContent).not.toBe('0');
    // The next action starts from the new name.
    await user.click(within(card('Key')).getByRole('button', { name: 'Rename' }));
    expect(await screen.findByRole('dialog', { name: 'Rename · key helper-bot' })).toBeTruthy();
  });

  it("lands the old address of a renamed key on its page and says so, and still says when no key had the name", async () => {
    const store = all();
    const { user } = await renderSettled({ routes: [...traced([]), ...store], hash: '#/agents/support-bot' });
    await user.click(within(card('Key')).getByRole('button', { name: 'Rename' }));
    const dialog = screen.getByRole('dialog', { name: 'Rename · key support-bot' });
    const field = within(dialog).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'helper-bot');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 1 change' }));
    await waitFor(() => expect(location.hash).toBe('#/agents/helper-bot'));
    await user.click(within(await toast()).getByRole('button', { name: 'Dismiss' }));

    // The address a bookmark or Recently viewed still holds.
    act(() => navigate('#/agents/support-bot'));
    await waitFor(() => expect(location.hash).toBe('#/agents/helper-bot'));
    expect((await toast()).textContent).toContain('Opened helper-bot, the new name of the key support-bot.');
    expect(screen.getByRole('heading', { level: 1, name: 'helper-bot' })).toBeTruthy();
    expect(screen.queryByText(/^No agent or API key named/)).toBeNull();
    await waitFor(() => expect(within(card('Key')).getByText(/^bobr_Tf6pAa2/)).toBeTruthy());

    // A name no key ever had is still nobody's.
    act(() => navigate('#/agents/never-was'));
    expect(await screen.findByText('No agent or API key named never-was')).toBeTruthy();
    expect(location.hash).toBe('#/agents/never-was');
  });

  it('draws Revoke as an outline button like the one beside it, and each card\'s icon before its title, with no class of the page for either', async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    const revoke = await within(card('Key')).findByRole('button', { name: 'Revoke' });
    // Red is for what fails: revoking opens a dialog that says what it does.
    expect(revoke.className).toBe('btn out sm');
    expect(within(card('Key')).getByRole('button', { name: 'Rename' }).className).toBe('btn out sm');
    // The icon is the header's, before the heading and outside it: the heading's name is the title alone.
    for (const name of ['What it may do', 'Quota', 'Key']) {
      const head = card(name).querySelector('.card-h')!;
      expect([head.firstElementChild!.tagName.toLowerCase(), head.children[1].tagName, head.children[1].textContent], name).toEqual(['svg', 'H2', name]);
      expect(head.querySelector('h2 svg'), name).toBeNull();
    }
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const own = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/agent.css`, 'utf8');
    expect(own).not.toContain('agp-danger');
    expect(own).not.toContain('.card-h');
    // Nor a row of a fact: the kit's table of keys and values draws them.
    expect(own).not.toContain('agp-fact');
    // Nor a block's heading: the kit's BlockHead is it.
    expect(own).not.toMatch(/\.agp-h[ {>]/);
  });

  it("heads its traces with the kit's block heading, whose link says where it leads", async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    const head = screen.getByRole('heading', { level: 2, name: 'Recent calls' }).parentElement!;
    expect(head.className).toBe('blk-h');
    expect(screen.getByRole('region', { name: 'Recent calls' }).contains(head)).toBe(true);
    const link = within(head).getByRole('link');
    expect(link.textContent).toBe('See all calls');
    expect(link.getAttribute('aria-label')).toBeNull();
  });

  it("leaves a phone's header to the kit, as every record's is: no rule of the page moves its parts", async () => {
    await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    // The page once kept a lone More button on the title's line. The header now holds a record's actions, which the
    // kit places on a phone as it does on an operation's page.
    expect(header().classList.contains('agp-hd')).toBe(false);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const own = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/agent.css`, 'utf8');
    expect(own).not.toContain('hdr-bar');
    // The bar's own parts in the kit's order: the icon, the title, then the id and the state, the tabs, and the actions last.
    const bar = header().querySelector('.hdr-bar')!;
    expect([...bar.children].map((el) => el.tagName === 'svg' ? 'svg' : el.classList.contains('title') ? 'title' : el.classList.contains('acts') ? 'acts' : 'rest').join(' ')).toMatch(/^svg title (rest )+acts$/);
  });

  it("starts another agent's page clean: not the drawer or the toast of the agent it came from", async () => {
    const { user } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    // A drawer left open on one agent is not open on the next, where it would still change the first.
    await user.click(within(card('What it may do')).getByRole('button', { name: 'Change role' }));
    expect(screen.getByRole('dialog', { name: 'Change role · support-bot' })).toBeTruthy();
    await act(async () => navigate('#/agents/ci-deploy'));
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'ci-deploy' })).toBeTruthy());
    expect(screen.queryByRole('dialog')).toBeNull();
    // Nor is the toast of what was applied there, with its Undo.
    await act(async () => navigate('#/agents/support-bot'));
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'support-bot' })).toBeTruthy());
    await user.click(within(card('Key')).getByRole('button', { name: 'Revoke' }));
    const dialog = screen.getByRole('dialog', { name: 'Revoke · support-bot' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Revoke support-bot' }));
    expect((await toast()).textContent).toContain('Revoked');
    await act(async () => navigate('#/agents/ci-deploy'));
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'ci-deploy' })).toBeTruthy());
    await waitFor(() => expect(document.querySelector('.toast[role="status"]')).toBeNull());
  });

  it('revokes from the page and stays', async () => {
    const { user } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    await user.click(within(card('Key')).getByRole('button', { name: 'Revoke' }));
    // The list's own drawer, for the one key.
    const dialog = screen.getByRole('dialog', { name: 'Revoke · support-bot' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Revoke support-bot' }));

    const done = await toast();
    expect(done.textContent).toContain('Revoked the key support-bot.');
    expect(location.hash).toBe('#/agents/support-bot');
    await waitFor(() => expect(within(header()).getByText(/^Revoked /)).toBeTruthy());
    expect(screen.queryByRole('button', { name: 'Revoke' })).toBeNull();
    expect(within(card('Key')).getByText('Revoked')).toBeTruthy();
    expect(within(header()).queryByRole('button', { name: /^More/ })).toBeNull();
  });

  it("opens each action's drawer from the card it belongs to, and from the header", async () => {
    const { user } = await renderSettled({ routes: [...traced([]), ...all()], hash: '#/agents/support-bot' });
    await user.click(within(card('What it may do')).getByRole('button', { name: 'Change role' }));
    const fromCard = screen.getByRole('dialog', { name: 'Change role · support-bot' });
    await user.click(within(fromCard).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await user.click(within(card('Quota')).getByRole('button', { name: 'Remove quota' }));
    await user.click(within(screen.getByRole('dialog', { name: /^Remove quota/ })).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    // The header's filled button changes the quota, and its menu holds the rest: every action but the filled one.
    await user.click(within(header()).getByRole('button', { name: 'Change quota' }));
    expect(screen.getByRole('dialog', { name: /^Set quota/ })).toBeTruthy();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(await menu(user)).toEqual(['Change role', 'Remove quota', 'Rename', 'Revoke']);
    await user.click(screen.getByRole('menuitem', { name: 'Rename' }));
    expect(screen.getByRole('dialog', { name: /^Rename/ })).toBeTruthy();
  });
});
