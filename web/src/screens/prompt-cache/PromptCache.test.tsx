// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { fixtures as cacheFixtures } from '../cache/fixtures';
import type { CacheStats } from '../cache/types';
import { fixtures as callFixtures, SCORED } from '../calls/fixtures';
import { fixtures } from './fixtures';
import * as index from './index';
import type {
  CacheAlert, CacheCalibration, CacheExplanation, CachePlanRecord, CacheReport, CacheReportRow, CacheTier, CallList, CallRow,
} from './types';

function row(operation: string, tier: CacheTier, more: Partial<CacheReportRow> = {}): CacheReportRow {
  return {
    operation, variant: 'default', vendor: 'fake-a', vendor_model: 'a-large', calls: 100, predicted_read: 0.5, predicted_write: 0.1,
    modeled_read: 0.5, achieved_read: 0.5, achieved_write: 0.1, tier, error_30d: null, plan_id: 0, calibration_id: 0,
    computed_at: '2026-11-23T06:00:00Z', ...more,
  };
}

const ROWS: CacheReportRow[] = [
  row('support.reply', 'hot', { variant: 'a', calls: 900, predicted_read: 0.82, achieved_read: 0.79, error_30d: 0.031 }),
  row('support.reply', 'warm', { variant: 'b', calls: 300, predicted_read: 0.6, achieved_read: 0.58 }),
  row('support.classify', 'cold', { vendor: 'fake-b', vendor_model: 'b-small', calls: 400, predicted_read: 0.2, achieved_read: 0.05 }),
  row('support.draft', 'unknown', { calls: 12, predicted_read: null, modeled_read: null, achieved_read: null }),
];

// DAYS are support.reply's rows per UTC day; a day left out has none.
const DAYS: Record<string, CacheReportRow[]> = {
  '2026-11-21': [
    row('support.reply', 'hot', { variant: 'a', calls: 300, predicted_read: 0.9, modeled_read: 0.8, achieved_read: 0.7 }),
    row('support.reply', 'hot', { variant: 'b', calls: 100, predicted_read: 0.5, modeled_read: null, achieved_read: 0.3 }),
  ],
  '2026-11-23': [row('support.reply', 'hot', { variant: 'a', predicted_read: 0.8, modeled_read: 0.75, achieved_read: 0.74 })],
};

const report: FixtureRoute = {
  method: 'GET',
  path: '/admin/v1/cache/report',
  reply: (req) => {
    const op = req.query.get('operation');
    if (!op) return { body: { rows: ROWS } };
    return { body: { rows: (DAYS[req.query.get('since')!.slice(0, 10)] ?? []).filter((r) => r.operation === op) } };
  },
};

function plan(id: number, operation: string, variant: string, more: Partial<CachePlanRecord> = {}): CachePlanRecord {
  return {
    id, project: 'demo', operation, variant, plan: { affinity_split: 0 }, expected_read_share: 0.8, saving_usd_day: 4.2, levers: [],
    reason: 'computed', active: true, created_at: '2026-11-20T03:00:00Z', ...more,
  };
}

const ACTIVE = plan(7, 'support.reply', 'a', {
  plan: { ttl: 'long', breakpoints: ['system'], affinity_split: 0 },
  levers: [
    { lever: 'ttl', value: 'long', read_share: 0.84, usd_day: 12.5 },
    { lever: 'breakpoints', value: 'system', read_share: 0.81, usd_day: 13.25 },
  ],
});
const REVERTED = plan(5, 'support.reply', 'a', {
  plan: { affinity: 'tenant', affinity_split: 2 }, active: false, created_at: '2026-11-10T03:00:00Z',
  ended_at: '2026-11-12T08:00:00Z', end_reason: 'reverted',
});

const plans: FixtureRoute = { method: 'GET', path: '/admin/v1/cache/plans', reply: () => ({ body: { plans: [ACTIVE] } }) };
const history: FixtureRoute = {
  method: 'GET',
  path: '/admin/v1/cache/plans/history',
  reply: (req) => ({ body: { plans: req.query.get('operation') === 'support.reply' ? [ACTIVE, REVERTED] : [] } }),
};

const alert: CacheAlert = {
  id: 1, project: 'demo', type: 'cache.below_prediction', operation: 'support.classify', variant: 'default', vendor: 'fake-a',
  day: '2026-11-22T00:00:00Z',
  body: { predicted: 0.2, achieved: 0.05 }, created_at: '2026-11-23T00:10:00Z', delivered: {},
};
const alerts: FixtureRoute = { method: 'GET', path: '/admin/v1/cache/alerts', reply: () => ({ body: { alerts: [alert] } }) };

function fit(vendor: string, vendor_model: string, replicas: number): CacheCalibration {
  return {
    id: replicas, project: 'demo', vendor, vendor_model, replicas, stickiness: 0.9, error: 0.02, calls: 5000,
    window_start: '2026-11-16T00:00:00Z', window_end: '2026-11-23T00:00:00Z', computed_at: '2026-11-23T09:00:00Z',
  };
}
const calibrations: FixtureRoute = {
  method: 'GET',
  path: '/admin/v1/cache/calibrations',
  reply: () => ({ body: { calibrations: [fit('fake-a', 'a-large', 4), fit('fake-c', 'c-large', 2)] } }),
};

function call(id: string, minute: number, read: number): CallRow {
  return {
    id, call_id: id, started_at: `2026-11-23T11:${String(minute).padStart(2, '0')}:00Z`, operation: 'support.reply', status: 'ok',
    vendor: 'fake-a', vendor_model: 'a-large', usage: { input_tokens: 1800, cache_read_tokens: read },
  };
}
const CALLS = [call('call-1', 50, 0), call('call-2', 40, 1900), call('call-3', 30, 0)];
const callList: FixtureRoute = {
  method: 'GET',
  path: '/admin/v1/calls',
  reply: (req) => ({ body: { calls: req.query.get('operation') === 'support.reply' ? CALLS : [], next_cursor: '' } }),
};
const explain: FixtureRoute = {
  method: 'GET',
  path: /^\/admin\/v1\/calls\/([^/]+)\/cache$/,
  reply: (_req, m) => {
    const id = m![1];
    const out: CacheExplanation = id === 'call-1'
      ? {
        call_id: id, response_cache: { status: 'off' },
        prompt_cache: { vendor: 'fake-a', read_tokens: 0, modeled_tokens: 1536, previous_call_id: 'call-0', shared_tokens: 1600, first_difference: -1, cause: 'in_flight' },
      }
      : { call_id: id, response_cache: { status: 'off' } };
    return { body: out };
  },
};

const ALL = [report, plans, history, alerts, calibrations, callList, explain];

function notBuilt(path: string | RegExp, name: string): FixtureRoute {
  return { method: 'GET', path, reply: () => ({ status: 404, body: { error: { code: 'not_found', message: `GET ${name} is not built yet` } } }) };
}

const list = () => screen.getByRole('table', { name: 'Operations' });
const loaded = () => screen.findByRole('table', { name: 'Operations' });
// bands are the tier rows of the table, as text: "Hot · 1 operation · predicted to read 80% or more".
const bands = () => [...list().querySelectorAll('.dtbl-band')].map((b) => b.textContent);
// nameOf is a row's operation: the link the table makes of its name. The amber chip follows it, outside the link.
const nameOf = (row: Element) => row.querySelector('th .dtbl-link')!.textContent;
// lanes are the rows under a tier's band, up to the next band: a row per variant of an operation on a vendor.
function lanes(tier: string): HTMLElement[] {
  const rows = within(list()).getAllByRole('row');
  const at = rows.findIndex((r) => r.classList.contains('dtbl-band') && r.textContent!.startsWith(`${tier} ·`));
  const out: HTMLElement[] = [];
  for (let i = at + 1; at >= 0 && i < rows.length && !rows[i].classList.contains('dtbl-band'); i++) out.push(rows[i]);
  return out;
}
// lanesOf are an operation's rows in a tier; rowIn is the first of them.
const lanesOf = (operation: string, tier: string) => lanes(tier).filter((r) => nameOf(r) === operation);
const rowIn = (operation: string, tier: string) => lanesOf(operation, tier)[0];
// cells are a row's values after the name, in column order: Vendor, Calls, Predicted, Achieved, 30 d error, Plan.
const cells = (row: Element) => [...row.querySelectorAll('td .dtbl-v')].map((v) => v.textContent ?? '');
// nameIn is the operation's name in a tier, the link the table makes of the title cell.
const nameIn = (operation: string, tier: string) => within(within(rowIn(operation, tier)).getByRole('rowheader')).getByRole('link');
// names are the rows' operations in the order drawn.
const names = () => within(list()).getAllByRole('rowheader').map((h) => nameOf(h.closest('tr')!));
const bar = () => screen.getByRole('toolbar', { name: 'Prompt cache' });
// values are a row's cells as text, the name first: a row of one of the peek's short tables.
const values = (row: Element) => [row.querySelector('th')!.textContent, ...cells(row)];
// dataRows are a table's rows that hold a thing: not its header, a band or a line under a row.
const dataRows = (table: HTMLElement) => within(table).getAllByRole('rowheader').map((h) => h.closest('tr')!);
const path = () => window.location.hash.split('?')[0];
const param = (key: string) => new URLSearchParams(window.location.hash.split('?')[1] ?? '').get(key);

describe('prompt cache', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-23T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('lists a row per lane under its tier, with the shares and the error', async () => {
    const { calls } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    const t = await loaded();

    expect(bands()).toEqual([
      'Hot · 1 operation · predicted to read 80% or more', 'Warm · 1 operation · from 50%',
      'Cold · 1 operation · under 50%', 'Unknown · 1 operation · under 50 calls in 7 days',
    ]);
    expect(within(t).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(
      ['Operation', 'Vendor', 'Calls', 'Predicted', 'Achieved', '30 d error', 'Plan']);
    // Every column but the plan's chips sorts; the list's own order is by name in each tier.
    expect(within(t).getAllByRole('columnheader').filter((h) => within(h).queryByRole('button')).map((h) => h.textContent)).toEqual(
      ['Operation', 'Vendor', 'Calls', 'Predicted', 'Achieved', '30 d error']);
    expect(within(t).getByRole('columnheader', { name: 'Operation' }).getAttribute('aria-sort')).toBe('ascending');
    expect(names()).toEqual(['support.reply', 'support.reply', 'support.classify', 'support.draft']);
    // The footer counts the rows on screen, then says how many operations they are and the range.
    const foot = document.querySelector('.lbody-foot')!;
    expect(within(foot as HTMLElement).getByRole('status').textContent).toBe('4 rows');
    expect(foot.querySelector('.lbody-more')!.textContent).toBe('3 operations · In the last 7 days');

    // support.reply's variant a is hot and its variant b warm: each is a row under its own tier, and names
    // the variant, since the operation runs two.
    expect(cells(rowIn('support.reply', 'Hot')).slice(0, 5)).toEqual(['afake-a', '900', '82%', '79%', '± 3.1\u00a0pts']);
    expect(cells(rowIn('support.reply', 'Warm')).slice(0, 5)).toEqual(['bfake-a', '300', '60%', '58%', NONE]);
    expect(cells(rowIn('support.classify', 'Cold'))[0]).toBe('fake-b');                    // one variant: not named
    expect(cells(rowIn('support.draft', 'Unknown')).slice(2, 4)).toEqual([NONE, NONE]);
    expect(nameIn('support.reply', 'Hot').getAttribute('href')).toBe('#/prompt-cache/support.reply/a/fake-a');
    expect(rowIn('support.reply', 'Hot').querySelector('th .mono')).toBeNull();            // a name is plain text
    // The vendor is a plain name that links to the vendor's page, as in every list.
    const vendor = within(rowIn('support.reply', 'Hot')).getByRole('link', { name: 'fake-a' });
    expect([vendor.getAttribute('href'), vendor.className]).toEqual(['#/vendors/fake-a', 'ent']);
    expect(document.querySelector('.pc-bar, .pc-tier')).toBeNull();                        // no bar beside a share, no dot

    const asked = calls.find((c) => c.path === '/admin/v1/cache/report');
    expect(asked?.query.get('since')).toBe('2026-11-17T00:00:00Z');
    expect(asked?.query.get('until')).toBe('2026-11-23T12:00:00Z');
    expect(calls.find((c) => c.path === '/admin/v1/cache/alerts')?.query.get('since')).toBe('2026-11-17T00:00:00Z');
  });

  it("shows a lane's vendor model and age in the vendor's card", async () => {
    const { user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();
    await user.hover(within(rowIn('support.reply', 'Hot')).getByRole('link', { name: 'fake-a' }));
    const card = await screen.findByRole('dialog', { name: 'Vendor fake-a' });
    expect(card.textContent).toContain('a-large');
    expect(card.textContent).toMatch(/Computed.*ago/);
  });

  // The two halves of Cache read the same: the Calls header with Cache on, and the two lists as the
  // toolbar's scope. The header's tabs are the only row of tabs.
  it("heads the page Calls > Cache, with the two caches as the toolbar's scope", async () => {
    const { user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();
    expect(within(screen.getByRole('navigation', { name: 'Calls' })).getByRole('link', { name: 'Cache' }).getAttribute('aria-current')).toBe('page');
    expect(document.querySelector('.tabs.subnav')).toBeNull();
    expect([...document.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Send a call']);   // the header's
    const scope = within(bar()).getByRole('group', { name: 'Scope' });
    expect(within(scope).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')])).toEqual(
      [['Responses', 'false'], ['Prompt cache', 'true']]);
    expect(scope.classList.contains('pk-hide')).toBe(true);
    await user.click(within(scope).getByRole('button', { name: 'Prompt cache' }));
    expect(window.location.hash).toBe('#/prompt-cache');         // the one that is on does nothing
    await user.click(within(scope).getByRole('button', { name: 'Responses' }));
    expect(window.location.hash).toBe('#/cache');
  });

  it('reads 30 days when the range says so', async () => {
    const { calls, user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();
    await user.click(within(bar()).getByRole('button', { name: 'Time range: Last 7 days' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last 30 days' }));
    expect(window.location.hash).toBe('#/prompt-cache?range=30d');
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/cache/report' && c.query.get('since') === '2026-10-25T00:00:00Z')).toBe(true));
    // 7 days is the page's own range: the address says nothing of it.
    await user.click(within(bar()).getByRole('button', { name: 'Time range: Last 30 days' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last 7 days' }));
    expect(window.location.hash).toBe('#/prompt-cache');
  });

  it('still opens the range of an address written with ?window=, and writes it as ?range= from there on', async () => {
    const { calls, user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache?window=30d' });
    await loaded();
    expect(calls.find((c) => c.path === '/admin/v1/cache/report')!.query.get('since')).toBe('2026-10-25T00:00:00Z');
    expect(within(bar()).getByRole('button', { name: 'Time range: Last 30 days' })).toBeTruthy();
    await user.click(rowIn('support.classify', 'Cold'));
    expect(window.location.hash).toBe('#/prompt-cache/support.classify/default/fake-b?range=30d');
  });

  it('sorts the rows of each tier by a header, and keeps the sort in the address', async () => {
    const more = [...ROWS, row('agents.plan', 'hot', { calls: 2000, predicted_read: 0.9, achieved_read: 0.5 })];
    const wide: FixtureRoute = { ...report, reply: (req, m) => (req.query.get('operation') ? report.reply(req, m) : { body: { rows: more } }) };
    const { user } = renderWithApp({ routes: [wide, ...ALL], hash: '#/prompt-cache?range=30d' });
    const t = await loaded();
    // By name in each tier: agents.plan before support.reply under Hot.
    expect(names()).toEqual(['agents.plan', 'support.reply', 'support.reply', 'support.classify', 'support.draft']);

    // A number's first press puts the highest first. The tiers keep their order and each has one band.
    await user.click(within(t).getByRole('button', { name: 'Achieved' }));
    expect(within(t).getByRole('columnheader', { name: 'Achieved' }).getAttribute('aria-sort')).toBe('descending');
    expect(within(t).getByRole('columnheader', { name: 'Operation' }).getAttribute('aria-sort')).toBeNull();
    expect(names()).toEqual(['support.reply', 'agents.plan', 'support.reply', 'support.classify', 'support.draft']);   // 79% before 50%
    expect(bands().map((b) => b!.split(' ·')[0])).toEqual(['Hot', 'Warm', 'Cold', 'Unknown']);
    expect([path(), param('sort'), param('range')]).toEqual(['#/prompt-cache', '-achieved', '30d']);
    await user.click(within(t).getByRole('button', { name: 'Achieved' }));
    expect(names().slice(0, 2)).toEqual(['agents.plan', 'support.reply']);
    expect(param('sort')).toBe('achieved');

    // The sort stays through a search and an open row, whose position is its place among the rows as drawn.
    await user.type(screen.getByRole('textbox', { name: 'Search operations' }), 'fake-a');
    expect([param('q'), param('sort'), param('range')]).toEqual(['fake-a', 'achieved', '30d']);
    await user.click(rowIn('support.reply', 'Hot'));
    expect([path(), param('sort'), param('q')]).toEqual(['#/prompt-cache/support.reply/a/fake-a', 'achieved', 'fake-a']);
    const peek = await screen.findByRole('complementary', { name: 'support.reply' });
    expect(within(peek).getByText('2 of 4')).toBeTruthy();   // fake-b's row is filtered out

    // A sort changed beside the peek keeps the row open. By name is the page's own order: the address says nothing of it.
    await user.click(within(list()).getByRole('button', { name: 'Operation' }));
    expect([path(), param('sort')]).toEqual(['#/prompt-cache/support.reply/a/fake-a', null]);
  });

  it('opens sorted as the address says, and by name for a column it does not have', async () => {
    renderWithApp({ routes: ALL, hash: '#/prompt-cache?sort=-calls' });
    const t = await loaded();
    expect(within(t).getByRole('columnheader', { name: 'Calls' }).getAttribute('aria-sort')).toBe('descending');
    expect(nameIn('support.reply', 'Hot').getAttribute('href')).toBe('#/prompt-cache/support.reply/a/fake-a?sort=-calls');

    cleanup();
    renderWithApp({ routes: ALL, hash: '#/prompt-cache?sort=plan' });
    expect(within(await loaded()).getByRole('columnheader', { name: 'Operation' }).getAttribute('aria-sort')).toBe('ascending');
  });

  it('shows the plan in force as chips and the below-prediction badge', async () => {
    renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();
    const reply = rowIn('support.reply', 'Hot');
    await waitFor(() => expect(within(reply).getByText('Lifetime: long')).toBeTruthy());
    expect(within(reply).getByText('Breakpoint: system prompt')).toBeTruthy();
    expect(within(reply).getByText('Lifetime: long').classList.contains('mono')).toBe(false);
    expect(within(rowIn('support.reply', 'Warm')).queryByText('Lifetime: long')).toBeNull(); // the plan is variant a's
    expect(within(rowIn('support.classify', 'Cold')).queryByText('Lifetime: long')).toBeNull();

    const badge = await within(rowIn('support.classify', 'Cold')).findByText('Below prediction');
    expect(badge.getAttribute('title')).toBe('Closed Nov 22 more than 10 points below its prediction');
    expect(badge.classList.contains('warn')).toBe(true);
    expect(badge.closest('a')).toBeNull();                                // after the name, not inside the row's link
    expect(within(reply).getByText('Lifetime: long').classList.contains('chip')).toBe(true);
    expect(within(reply).queryByText('Below prediction')).toBeNull();
  });

  it('answers #/prompt-cache with no sidebar entry of its own', async () => {
    renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    expect(await screen.findByRole('heading', { name: 'Calls' })).toBeTruthy();
    expect(index.screens).toEqual([expect.objectContaining({ path: 'prompt-cache', nav: 'cache' })]);
    expect('nav' in index).toBe(false);
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).queryByRole('link', { name: 'Prompt cache' })).toBeNull();
  });

  it('lights Calls in the sidebar', async () => {
    renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await screen.findByRole('heading', { name: 'Calls' });
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Calls' }).getAttribute('aria-current')).toBe('page');
  });

  it('opens the operation beside the list with the daily shares, levers, history, fit and misses', async () => {
    const { calls, user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();
    await user.click(rowIn('support.reply', 'Hot'));
    expect(window.location.hash).toBe('#/prompt-cache/support.reply/a/fake-a');

    const drawer = await screen.findByRole('complementary', { name: 'support.reply' });
    // The row pressed is the one marked open: the Hot one, not the Warm one.
    expect(rowIn('support.reply', 'Hot').getAttribute('aria-current')).toBe('true');
    expect(rowIn('support.reply', 'Warm').getAttribute('aria-current')).toBeNull();
    // The operation's page is the peek's full page, the link of its bar as a trace's peek has one, not a fact
    // beside the name: the bar keeps its room for the position.
    const full = within(drawer).getByRole('link', { name: 'Open full page' });
    expect(full.getAttribute('href')).toBe('#/operations/support.reply');
    expect(full.className).toBe('ibtn pk-full');
    expect(drawer.querySelector('.pk-meta')).toBeNull();
    expect(within(drawer).queryByText('Open operation')).toBeNull();
    const daily = within(drawer).getByRole('region', { name: 'Daily read share' });
    // One chart, its days in the hidden table: Achieved in ink, Modeled, and Predicted as the dashed line.
    const shares = await within(daily).findByRole('table', { name: 'Daily read share' });
    expect(within(shares).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Time', 'Achieved', 'Modeled', 'Predicted']);
    const dayRows = within(shares).getAllByRole('row').slice(1).map((r) => [...r.children].map((c) => c.textContent));
    expect(dayRows).toHaveLength(7);
    expect(dayRows[4]).toEqual(['Nov 21', '60%', '80%', '80%']);
    expect(dayRows[5]).toEqual(['Nov 22', '', '', '']);   // no calls: a gap in each line
    expect(daily.querySelector('.ch-legend')!.textContent).toBe('AchievedModeledPredicted');
    const days = calls.filter((c) => c.path === '/admin/v1/cache/report' && c.query.get('operation') === 'support.reply');
    expect(days.map((c) => c.query.get('since'))).toEqual(
      ['17', '18', '19', '20', '21', '22', '23'].map((d) => `2026-11-${d}T00:00:00Z`));
    expect(days[6].query.get('until')).toBe('2026-11-23T12:00:00Z');

    // The kit's table, a row per lever; the band names the variant, since the operation runs two.
    const levers = within(within(drawer).getByRole('region', { name: 'Levers' })).getByRole('table', { name: 'Levers' });
    expect(within(levers).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Lever', 'Value', 'Read share', 'USD a day']);
    expect(dataRows(levers).map(values)).toEqual([['Lifetime', 'Long', '84%', '$12.50'], ['Breakpoints', 'System prompt', '81%', '$13.25']]);
    expect([...levers.querySelectorAll('.dtbl-band')].map((b) => b.textContent)).toEqual(['Variant a']);
    expect(drawer.querySelector('.pc-table')).toBeNull();

    // How a plan ended is a status, in the words every status has (ui/status.ts): never the API's own word.
    const past = within(drawer).getByRole('region', { name: 'Plan history' });
    expect(await within(past).findByText('Reverted')).toBeTruthy();
    expect(within(past).queryByText('reverted')).toBeNull();
    expect(within(past).getByText('Active')).toBeTruthy();
    expect(within(past).getByText('Active').getAttribute('data-tone')).toBe('ok');        // the one status mark
    expect(within(past).getByText('Reverted').getAttribute('data-tone')).toBe('off');
    expect(within(past).getByText('Vendor affinity: tenant')).toBeTruthy();
    expect(within(past).getByText('Split across 2 keys')).toBeTruthy();

    const fits = await within(within(drawer).getByRole('region', { name: 'Vendor fit' })).findByRole('table', { name: 'Vendor fit' });
    expect(within(fits).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Vendor', 'Replicas', 'Stickiness', 'Error', 'Calls', 'Computed']);
    const fitRows = dataRows(fits);
    expect(fitRows.map(values)).toEqual([['fake-aa-large', '4', '90%', '± 2.0\u00a0pts', '5,000', '3\u00a0h\u00a0ago']]);   // fake-c serves no row
    expect(within(fitRows[0]).getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
    expect(fitRows[0].querySelector('.pc-replicas')!.textContent).toBe('4');
    expect(fits.querySelector('.dtbl-sub')).toBeNull();                  // every row has its fit

    const misses = within(drawer).getByRole('region', { name: 'Recent misses' });
    const flight = await within(misses).findByText('in_flight');
    expect(flight.classList.contains('chip')).toBe(true);                // a cause is a code in a chip, not a status
    expect(flight.closest('a')!.getAttribute('href')).toBe('#/calls/call-1');
    expect(within(misses).getByText('no fingerprint').closest('a')!.getAttribute('href')).toBe('#/calls/call-3');
    expect(within(misses).queryByText(/call-2/)).toBeNull();
    expect(calls.some((c) => c.path === '/admin/v1/calls/call-2/cache')).toBe(false);
    const list = calls.find((c) => c.path === '/admin/v1/calls');
    expect(list?.query.toString()).toBe('operation=support.reply&status=ok&limit=100');
  });

  // An operation has a row per variant and vendor, each under its own tier: the row pressed is the one marked,
  // by its operation, its variant and its vendor, and the position and the footer count the rows on screen.
  it('marks the row that was pressed, not the first row of its operation', async () => {
    const { user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();
    await user.click(rowIn('support.reply', 'Warm'));
    expect(window.location.hash).toBe('#/prompt-cache/support.reply/b/fake-a');
    const peek = await screen.findByRole('complementary', { name: 'support.reply' });
    expect(rowIn('support.reply', 'Warm').getAttribute('aria-current')).toBe('true');
    expect(rowIn('support.reply', 'Hot').getAttribute('aria-current')).toBeNull();
    expect(list().querySelectorAll('[aria-current="true"]')).toHaveLength(1);
    expect(within(peek).getByText('2 of 4')).toBeTruthy();              // the second of the four rows drawn
    expect(nameIn('support.reply', 'Warm').getAttribute('href')).toBe('#/prompt-cache/support.reply/b/fake-a');
  });

  it('walks the rows with Previous and Next, in place of the address, and closes on Escape', async () => {
    // An address from before a row was named opens the operation at its first row.
    const { user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache/support.reply' });
    await loaded();
    const peek = await screen.findByRole('complementary', { name: 'support.reply' });
    // support.reply has a row under Hot and one under Warm: four rows, and the position counts them.
    expect(await within(peek).findByText('1 of 4')).toBeTruthy();
    expect(rowIn('support.reply', 'Hot').getAttribute('aria-current')).toBe('true');
    expect(within(peek).getByRole('button', { name: 'Previous' }).hasAttribute('disabled')).toBe(true);
    expect(within(peek).queryByText('Esc')).toBeNull();

    const steps = window.history.length;
    await user.click(within(peek).getByRole('button', { name: 'Next' }));
    // The next row is the same operation's other variant: the mark moves to it, and the peek stays.
    expect(window.location.hash).toBe('#/prompt-cache/support.reply/b/fake-a');
    expect(window.history.length).toBe(steps);
    expect(within(peek).getByText('2 of 4')).toBeTruthy();
    expect(rowIn('support.reply', 'Warm').getAttribute('aria-current')).toBe('true');
    expect(rowIn('support.reply', 'Hot').getAttribute('aria-current')).toBeNull();
    await user.click(within(peek).getByRole('button', { name: 'Next' }));
    expect(window.location.hash).toBe('#/prompt-cache/support.classify/default/fake-b');
    const next = await screen.findByRole('complementary', { name: 'support.classify' });
    expect(next).toBe(peek);                                         // the peek is not drawn anew
    expect(within(next).getByText('3 of 4')).toBeTruthy();
    await user.click(within(next).getByRole('button', { name: 'Next' }));
    expect(window.location.hash).toBe('#/prompt-cache/support.draft/default/fake-a');
    const last = await screen.findByRole('complementary', { name: 'support.draft' });
    expect(within(last).getByText('4 of 4')).toBeTruthy();
    expect(within(last).getByRole('button', { name: 'Next' }).hasAttribute('disabled')).toBe(true);

    await user.keyboard('{Escape}');
    expect(window.location.hash).toBe('#/prompt-cache');
  });

  it('says what the levers of a plan with no lever would hold', async () => {
    const bare: FixtureRoute = { method: 'GET', path: '/admin/v1/cache/plans', reply: () => ({ body: { plans: [plan(9, 'support.reply', 'a')] } }) };
    renderWithApp({ routes: [bare, ...ALL], hash: '#/prompt-cache/support.reply/a/fake-a' });
    const peek = await screen.findByRole('complementary', { name: 'support.reply' });
    const region = within(peek).getByRole('region', { name: 'Levers' });
    await waitFor(() => expect(region.querySelector('.empty')).toBeTruthy());
    expect([...region.querySelectorAll('.empty-t, .empty-b')].map((el) => el.textContent)).toEqual([
      'No lever tried yet',
      "The plan in force names no lever. Each lever bobr's planner tries shows here with its read share and its saving a day.",
    ]);
    expect(region.querySelector('.pc-none')).toBeNull(); // the bare line it was
  });

  it('says what the levers and the history of an operation with no plan would hold', async () => {
    const none = (path: string): FixtureRoute => ({ method: 'GET', path, reply: () => ({ body: { plans: [] } }) });
    renderWithApp({ routes: [none('/admin/v1/cache/plans'), none('/admin/v1/cache/plans/history'), ...ALL], hash: '#/prompt-cache/support.reply/a/fake-a' });
    const peek = await screen.findByRole('complementary', { name: 'support.reply' });
    // The kit's empty state of a section: its title, its sentence, then its link.
    const said = async (section: string) => {
      const region = within(peek).getByRole('region', { name: section });
      await waitFor(() => expect(region.querySelector('.empty')).toBeTruthy());
      return [...region.querySelectorAll('.empty-t, .empty-b, .empty-a a')].map((el) => el.getAttribute('href') ?? el.textContent);
    };
    // bobr's planner writes a plan and nothing a person presses does: the levers link to how it picks one.
    expect(await said('Levers')).toEqual([
      'No plan in force',
      "The levers of this operation's plan show here once bobr's planner finds one that saves on its calls.",
      'https://github.com/Ken-Technology/bobr/blob/main/docs/recipes/raise-the-prompt-cache-hit-rate.md#8-the-plan-bobr-chose',
    ]);
    expect(await said('Plan history')).toEqual(['No plan yet', 'Each plan bobr puts in force for this operation shows here, with how it ended.']);
  });

  it('gives a row the address names but the list does not have no place, and still opens its operation', async () => {
    renderWithApp({ routes: ALL, hash: '#/prompt-cache/support.reply/z/fake-z' });
    await loaded();
    const peek = await screen.findByRole('complementary', { name: 'support.reply' });
    expect(await within(within(peek).getByRole('region', { name: 'Levers' })).findByText('Lifetime')).toBeTruthy();
    expect(list().querySelector('[aria-current="true"]')).toBeNull();
    expect(within(peek).queryByRole('button', { name: 'Next' })).toBeNull();
  });

  it('keeps the filter through a peek, and gives an operation the filter hides no place', async () => {
    const { user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache?tier=cold' });
    await loaded();
    expect(names()).toEqual(['support.classify']);
    expect(bar().textContent).toContain('Cold');                     // the builder's chip, in the tier's word
    await user.click(rowIn('support.classify', 'Cold'));
    expect([path(), param('tier'), param('range')]).toEqual(['#/prompt-cache/support.classify/default/fake-b', 'cold', null]);
    const peek = await screen.findByRole('complementary', { name: 'support.classify' });
    expect(within(peek).getByText('1 of 1')).toBeTruthy();
    await user.click(within(peek).getByRole('button', { name: 'Close' }));
    expect([window.location.hash.split('?')[0], param('tier')]).toEqual(['#/prompt-cache', 'cold']);

    cleanup();
    renderWithApp({ routes: ALL, hash: '#/prompt-cache/support.reply?tier=cold' });
    const hidden = await screen.findByRole('complementary', { name: 'support.reply' });
    await loaded();
    expect(within(hidden).queryByRole('button', { name: 'Next' })).toBeNull();
    // The filter never empties the open peek: its levers are the whole operation's.
    expect(await within(within(hidden).getByRole('region', { name: 'Levers' })).findByText('Lifetime')).toBeTruthy();
  });

  it('keeps the range in reach in the peek, and copies its link', async () => {
    const { calls, user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache/support.reply?window=7d' });
    const peek = await screen.findByRole('complementary', { name: 'support.reply' });
    // The toolbar's chip is hidden beside a peek; the peek has its own, at the head of the chart it rules.
    expect(within(peek.querySelector<HTMLElement>('.ph')!).queryByRole('button', { name: /^Time range/ })).toBeNull();
    await user.click(within(within(peek).getByRole('region', { name: 'Daily read share' })).getByRole('button', { name: 'Time range: Last 7 days' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last 30 days' }));
    expect(window.location.hash).toBe('#/prompt-cache/support.reply?range=30d');
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/cache/report' && !c.query.has('operation')).at(-1)!.query.get('since')).toBe('2026-10-25T00:00:00Z'));

    await user.click(within(peek).getByRole('button', { name: 'Copy link' }));
    expect(await navigator.clipboard.readText()).toBe(location.href);
    // The peek says it, once, in its own words: the screen writes no toast for it.
    expect(await screen.findByText('Copied the link.')).toBeTruthy();
    expect(document.querySelectorAll('.toast')).toHaveLength(1);
  });

  it('keeps every miss when one explanation fails', async () => {
    const broken: FixtureRoute = {
      method: 'GET', path: '/admin/v1/calls/call-1/cache', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the explain failed' } } }),
    };
    renderWithApp({ routes: [broken, ...ALL], hash: '#/prompt-cache/support.reply' });
    const drawer = await screen.findByRole('complementary', { name: 'support.reply' });
    const misses = within(drawer).getByRole('region', { name: 'Recent misses' });
    expect((await within(misses).findByText('no explanation')).closest('a')!.getAttribute('href')).toBe('#/calls/call-1');
    expect(within(misses).getByText('no fingerprint').closest('a')!.getAttribute('href')).toBe('#/calls/call-3');
    expect(within(misses).queryByText('the explain failed')).toBeNull();
    expect(within(misses).queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  // The stylesheet names only the screen's own pc- classes: the kit's parts are the kit's to style, the side of a
  // sort arrow too (before the label of a column of numbers, inside the column).
  it('styles only its own pc- classes', async () => {
    // Vitest hands a test every stylesheet as an empty string, so this one is read from disk. The app's
    // types leave Node's out, hence the module name in a variable and the one function named.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/prompt-cache.css`, 'utf8');
    const rules = css.replace(/\/\*[\s\S]*?\*\//g, '');
    const classes = [...rules.matchAll(/\.(-?[_a-zA-Z][\w-]*)/g)].map((m) => m[1]);
    expect(classes).toContain('pc-who');
    expect(classes.filter((c) => c !== 'pc' && !c.startsWith('pc-'))).toEqual([]);
    expect(css).not.toContain('violet');

    const { user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();
    await user.click(rowIn('support.reply', 'Hot'));
    const peek = await screen.findByRole('complementary', { name: 'support.reply' });
    expect(await within(peek).findByText('Reverted')).toBeTruthy();
    expect(within(peek).getByText('Reverted').closest('.pc-ph')!.querySelector('.pc-sp')).toBeTruthy();
    expect(peek.querySelector('.pc-mark, .pc-key, .pc-legend')).toBeNull();   // the chart is the kit's
  });

  it('says when prediction is not on this server yet', async () => {
    renderWithApp({ routes: [notBuilt('/admin/v1/cache/report', '/admin/v1/cache/report'), ...ALL], hash: '#/prompt-cache' });
    // A title without a period, one sentence, an icon and the one way on.
    expect(await screen.findByText('Prompt cache prediction is not on this server yet')).toBeTruthy();
    expect(screen.getByText('This server does not predict vendor prompt caches yet.')).toBeTruthy();
    expect(document.querySelector('.pc-empty .empty-i svg')).toBeTruthy();
    const back = screen.getByRole('link', { name: 'Back to Calls' });
    expect([back.getAttribute('href'), back.className]).toEqual(['#/calls', 'btn pri']);
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(1);
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.queryByText(/is not built yet/)).toBeNull();
  });

  // reportFrom answers the page's report with rows only for a range that starts on day, and with none otherwise.
  const reportFrom = (day: string): FixtureRoute => ({
    method: 'GET', path: '/admin/v1/cache/report', reply: (req) => ({ body: { rows: req.query.get('since')!.startsWith(day) && !req.query.has('operation') ? ROWS : [] } }),
  });

  it('shows the first-run state with one filled action when no operation sent a call in 30 days', async () => {
    const { calls } = renderWithApp({ routes: [reportFrom('never'), ...ALL], hash: '#/prompt-cache' });
    expect(await screen.findByText('No calls yet')).toBeTruthy();
    expect(screen.getByText("A vendor's prompt cache is predicted for each operation that sent calls.")).toBeTruthy();
    expect(document.querySelector('.empty .empty-i svg')).toBeTruthy();
    const action = screen.getByRole('link', { name: 'Open Operations' });
    expect([action.getAttribute('href'), action.className]).toEqual(['#/operations', 'btn pri']);   // the kit's Button, filled
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(1);
    // The page looked over the 30 days it can show before it said "yet".
    expect(calls.filter((c) => c.path === '/admin/v1/cache/report').map((c) => c.query.get('since'))).toEqual(['2026-11-17T00:00:00Z', '2026-10-25T00:00:00Z']);
  });

  it('says 7 days with no call are a narrowed list, never the first-run state, and offers the 30 days', async () => {
    const { user } = renderWithApp({ routes: [reportFrom('2026-10-25'), ...ALL], hash: '#/prompt-cache?sort=-calls' });
    expect(await screen.findByText('No calls in this range')).toBeTruthy();
    expect(screen.getByText('No operation sent a call in the last 7 days.')).toBeTruthy();
    expect(screen.queryByText('No calls yet')).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open Operations' })).toBeNull();
    const wider = screen.getByRole('link', { name: 'Show the last 30 days' });
    expect([wider.getAttribute('href'), wider.className]).toEqual(['#/prompt-cache?sort=-calls&range=30d', 'btn pri']);
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(1);
    await user.click(wider);
    await loaded();
    expect(names()).toHaveLength(4);
  });

  it('asks once for 30 days, and says "yet" there with no wider range to offer', async () => {
    const { calls } = renderWithApp({ routes: [reportFrom('never'), ...ALL], hash: '#/prompt-cache?range=30d' });
    expect(await screen.findByText('No calls yet')).toBeTruthy();
    expect(screen.queryByRole('link', { name: /^Show/ })).toBeNull();
    expect(calls.filter((c) => c.path === '/admin/v1/cache/report')).toHaveLength(1);
  });

  it('searches by operation and vendor, filters by tier from a link, and says when none matches', async () => {
    const { user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();
    const box = screen.getByRole('textbox', { name: 'Search operations' });
    await user.type(box, 'fake-b');
    expect(names()).toEqual(['support.classify']);
    expect(bands()).toEqual(['Cold · 1 operation · under 50%']);
    expect(screen.getByText('1 of 4 rows')).toBeTruthy();
    expect(screen.getByText('1 of 3 operations · In the last 7 days')).toBeTruthy();
    expect(param('q')).toBe('fake-b');
    await user.type(box, 'zz');
    expect(await screen.findByText('No operations match')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await loaded();
    expect(names()).toHaveLength(4);

    // A term is read when it is committed, not while it is typed.
    await user.type(screen.getByRole('textbox', { name: 'Search operations' }), 'calls:>=400{Enter}');
    await loaded();
    expect(names()).toEqual(['support.reply', 'support.classify']);   // 900 and 400 calls; the warm lane has 300
    expect(param('q')).toBe('calls:>=400');

    cleanup();
    renderWithApp({ routes: ALL, hash: '#/prompt-cache?tier=hot' });
    await loaded();
    expect(names()).toEqual(['support.reply']);
    // The variant is still named: the operation runs two, though the filter shows one.
    expect(cells(rowIn('support.reply', 'Hot'))[0]).toBe('afake-a');
  });

  it('hides a column from the columns menu', async () => {
    const { user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    const t = await loaded();
    expect(within(bar()).getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    await user.click(screen.getByRole('checkbox', { name: 'Achieved' }));
    expect(within(t).queryByRole('columnheader', { name: 'Achieved' })).toBeNull();
    expect(within(t).getByRole('columnheader', { name: 'Predicted' })).toBeTruthy();
    expect(localStorage.getItem('bobr-cols:prompt-cache')).toContain('achieved');
  });

  it('hides what is not built and keeps the rest', async () => {
    const routes = [
      notBuilt('/admin/v1/cache/plans', '/admin/v1/cache/plans'),
      notBuilt('/admin/v1/cache/plans/history', '/admin/v1/cache/plans/history'),
      notBuilt('/admin/v1/cache/alerts', '/admin/v1/cache/alerts'),
      notBuilt('/admin/v1/cache/calibrations', '/admin/v1/cache/calibrations'),
      notBuilt(/^\/admin\/v1\/calls\/[^/]+\/cache$/, '/admin/v1/calls/{id}/cache'),
      ...ALL,
    ];
    const { calls, user } = renderWithApp({ routes, hash: '#/prompt-cache' });
    await loaded();
    const reply = rowIn('support.reply', 'Hot');
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/cache/alerts')).toBe(true));
    expect(reply.textContent).toContain('82%');
    expect(document.querySelector('.pc-chip')).toBeNull();
    expect(screen.queryByText('Below prediction')).toBeNull();

    await user.click(reply);
    const drawer = await screen.findByRole('complementary', { name: 'support.reply' });
    for (const name of ['Levers', 'Plan history', 'Vendor fit', 'Recent misses']) {
      const section = within(drawer).getByRole('region', { name });
      expect(await within(section).findByText('Not on this server yet')).toBeTruthy();
    }
    const daily = within(drawer).getByRole('region', { name: 'Daily read share' });
    await waitFor(() => expect(within(within(daily).getByRole('table', { name: 'Daily read share' })).getAllByRole('row')).toHaveLength(8));
    expect(within(daily).getByRole('button', { name: 'Time range: Last 7 days' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.queryByText(/is not built yet/)).toBeNull();
  });

  it('shows an error for any other failure', async () => {
    let fail = true;
    const broken: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/cache/report',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the report failed' } } } : { body: { rows: ROWS } }),
    };
    const { calls, user } = renderWithApp({ routes: [broken, ...ALL], hash: '#/prompt-cache' });
    expect(await screen.findByText('the report failed')).toBeTruthy();
    expect(screen.getByText('Operations did not load')).toBeTruthy();
    const asked = calls.filter((c) => c.path === '/admin/v1/cache/report').length;

    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await loaded();
    expect(names()).toEqual(['support.reply', 'support.reply', 'support.classify', 'support.draft']);
    expect(calls.filter((c) => c.path === '/admin/v1/cache/report').length).toBe(asked + 1);
  });

  it("shows no fit for a vendor model whose vendor has only another model's fit", async () => {
    const fits: FixtureRoute = {
      method: 'GET', path: '/admin/v1/cache/calibrations', reply: () => ({ body: { calibrations: [fit('fake-b', 'b-large', 3)] } }),
    };
    renderWithApp({ routes: [fits, ...ALL], hash: '#/prompt-cache/support.classify' });
    const drawer = await screen.findByRole('complementary', { name: 'support.classify' });
    const region = within(drawer).getByRole('region', { name: 'Vendor fit' });
    expect(await within(region).findByText('No fit yet: replicas count as 1')).toBeTruthy();  // support.classify runs on fake-b's b-small
    expect(within(region).queryByRole('table')).toBeNull();
  });

  it('shows an error in a drawer section when its route fails', async () => {
    const broken: FixtureRoute = {
      method: 'GET', path: '/admin/v1/cache/calibrations', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no fits' } } }),
    };
    renderWithApp({ routes: [broken, ...ALL], hash: '#/prompt-cache/support.reply' });
    const drawer = await screen.findByRole('complementary', { name: 'support.reply' });
    const fits = within(drawer).getByRole('region', { name: 'Vendor fit' });
    expect(await within(fits).findByText('no fits')).toBeTruthy();
    expect(within(fits).getByRole('button', { name: 'Try again' })).toBeTruthy();
  });
});

// The demo's fixtures, on the real clock: they hold every tier, both plans, the badge and a full drawer.
describe('prompt cache demo fixtures', () => {
  it('fill every tier, the chips, the badge and the drawer', async () => {
    const misses: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/calls',
      reply: () => ({ body: { calls: [{ ...call(SCORED, 10, 0), started_at: new Date().toISOString() }], next_cursor: '' } }),
    };
    const { user } = renderWithApp({ routes: [...fixtures, misses], hash: '#/prompt-cache' });
    await loaded();
    expect(bands().map((b) => b!.split(' ·')[0])).toEqual(['Hot', 'Warm', 'Cold', 'None', 'Unknown']);
    const hot = () => lanesOf('support.reply', 'Hot');
    const text = (rows: HTMLElement[]) => rows.map((r) => r.textContent).join(' ');
    await waitFor(() => expect(text(hot())).toContain('Lifetime: long'));
    expect(text(hot())).toContain('Breakpoint: system prompt');
    // Every hot row is predicted at 80% or more; fake-b's lower row sits under Warm. The third value is Predicted.
    expect(hot().length).toBeGreaterThan(0);
    expect(hot().every((r) => parseFloat(cells(r)[2]) >= 80)).toBe(true);
    expect(text(lanesOf('support.reply', 'Warm'))).toContain('fake-b');
    expect(text(lanesOf('agents.plan', 'Warm'))).toContain('Vendor affinity: signature');
    expect(text(lanesOf('agents.plan', 'Warm'))).toContain('Split across 2 keys');
    await waitFor(() => expect(text(lanesOf('support.classify', 'Cold'))).toContain('Below prediction'));
    expect(text(hot())).not.toContain('Below prediction');

    await user.click(hot()[0]);
    const drawer = await screen.findByRole('complementary', { name: 'support.reply' });
    const daily = within(drawer).getByRole('region', { name: 'Daily read share' });
    // 8 days, or 7 when the demo opens on the second a UTC day starts.
    const days = () => within(within(daily).getByRole('table', { name: 'Daily read share' })).getAllByRole('row').slice(1);
    await waitFor(() => expect(days().length).toBeGreaterThanOrEqual(7));
    expect(new Set(days().slice(0, 7).map((r) => [...r.children].slice(1).map((c) => c.textContent).join(' '))).size).toBeGreaterThan(1); // the days differ
    expect(within(within(drawer).getByRole('region', { name: 'Levers' })).getAllByRole('row').length).toBeGreaterThan(1);
    const past = within(drawer).getByRole('region', { name: 'Plan history' });
    expect(await within(past).findByText('Reverted')).toBeTruthy();
    expect(within(past).getByText('Replaced')).toBeTruthy();
    expect(past.textContent).not.toMatch(/reverted|replaced/);           // never the API's own word
    const fits = await within(within(drawer).getByRole('region', { name: 'Vendor fit' })).findByRole('table', { name: 'Vendor fit' });
    const fitRows = dataRows(fits);
    expect(fitRows).toHaveLength(2);                                     // fake-a and fake-b serve support.reply
    expect(values(fitRows[0])[0]).toBe('fake-aa-large');
    // fake-b's fit is of b-small, and support.reply runs on b-large: no number, and the line under the row says why.
    expect(values(fitRows[1])).toEqual(['fake-bb-large', NONE, NONE, NONE, NONE, NONE]);
    expect([...fits.querySelectorAll('.dtbl-sub')].map((r) => r.textContent)).toEqual(['No fit yet: replicas count as 1']);
    expect(fitRows[1].nextElementSibling!.classList.contains('dtbl-sub')).toBe(true);
    const recent = within(drawer).getByRole('region', { name: 'Recent misses' });
    expect((await within(recent).findByRole('link')).getAttribute('href')).toBe(`#/calls/${SCORED}`);
    await waitFor(() => expect(recent.querySelector('.pc-cause, .muted')).toBeTruthy());
    expect(within(recent).queryByText('no explanation')).toBeNull();
  });

  // The prompt cache sees the calls the response cache did not answer: a hit never reaches a vendor.
  it("count each operation's calls as the response cache's fixtures do, less their hits", async () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-25T12:34:56Z'));
    try {
      const answer = fixtureTransport([...fixtures, ...cacheFixtures]);
      const get = async <T,>(path: string, query: Record<string, string>) =>
        JSON.parse((await answer({ method: 'GET', path, query: new URLSearchParams(query), headers: {} })).body) as T;
      const window = { since: '2026-11-18T00:00:00Z', until: '2026-11-25T12:34:56Z' };
      const report = await get<CacheReport>('/admin/v1/cache/report', window);
      const stats = await get<CacheStats>('/admin/v1/cache/stats', window);
      const both = stats.operations.filter((o) => report.rows.some((r) => r.operation === o.operation)).map((o) => o.operation);
      expect(both.sort()).toEqual(['agents.plan', 'support.classify', 'support.reply']);
      for (const op of both) {
        const o = stats.operations.find((x) => x.operation === op)!;
        const calls = report.rows.filter((r) => r.operation === op).reduce((n, r) => n + r.calls, 0);
        expect([op, calls]).toEqual([op, o.calls - (o.statuses.hit ?? 0)]);
      }
    } finally {
      vi.useRealTimers();
    }
  });

  it('explain each call on the vendor of its last attempt', async () => {
    const answer = fixtureTransport([...fixtures, ...callFixtures]);
    const get = async <T,>(path: string, query: Record<string, string> = {}) => {
      const out = await answer({ method: 'GET', path, query: new URLSearchParams(query), headers: {} });
      return { status: out.status, body: JSON.parse(out.body) as T };
    };
    const { body } = await get<CallList>('/admin/v1/calls', { status: 'ok', limit: '500' });
    const vendors = new Set<string>();
    for (const c of body.calls) {
      const e = (await get<CacheExplanation>(`/admin/v1/calls/${c.call_id}/cache`)).body;
      if (!e.prompt_cache) continue;
      expect([c.call_id, e.prompt_cache.vendor]).toEqual([c.call_id, c.vendor]);
      vendors.add(e.prompt_cache.vendor);
    }
    expect(vendors.size).toBeGreaterThan(1);
    expect((await get('/admin/v1/calls/no-such-call/cache')).status).toBe(404);
  });
});
