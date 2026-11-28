// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { navEntries } from '../../shell/screens';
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

// card is the operation's card in a tier's group: an operation whose rows differ in tier has one in each.
const card = (operation: string, tier: string) => within(screen.getByRole('region', { name: tier })).getByRole('article', { name: operation });
const loaded = () => screen.findByRole('region', { name: 'Hot' });

describe('prompt cache', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-23T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('groups operations by tier with bars and the error', async () => {
    const { calls } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();

    const groups = [...document.querySelectorAll<HTMLElement>('.pc-group')];
    expect(groups.map((g) => g.getAttribute('aria-label'))).toEqual(['Hot', 'Warm', 'Cold', 'Unknown']);
    expect(groups.map((g) => g.querySelector('.pc-n')!.textContent)).toEqual(['1', '1', '1', '1']);

    // support.reply's variant a is hot and its variant b warm: each card holds only the rows of its tier.
    const reply = card('support.reply', 'Hot');
    expect(reply.textContent).toContain('82%');
    expect(reply.textContent).toContain('79%');
    expect(reply.textContent).toContain('± 3.1 pts');
    expect(reply.textContent).not.toContain('60%');
    expect(within(reply).getByText('a')).toBeTruthy();                    // two variants: each line names its own
    const warm = card('support.reply', 'Warm');
    expect(warm.textContent).toContain('60%');
    expect(warm.textContent).not.toContain('82%');
    expect(within(warm).getByText('b')).toBeTruthy();
    expect(within(card('support.classify', 'Cold')).queryByText('default')).toBeNull();
    expect(card('support.draft', 'Unknown').querySelectorAll('.pc-pct')[0].textContent).toBe('-');

    const asked = calls.find((c) => c.path === '/admin/v1/cache/report');
    expect(asked?.query.get('since')).toBe('2026-11-16T12:00:00Z');
    expect(asked?.query.get('until')).toBe('2026-11-23T12:00:00Z');
    expect(calls.find((c) => c.path === '/admin/v1/cache/alerts')?.query.get('since')).toBe('2026-11-16T12:00:00Z');
  });

  // The two halves of Cache read the same: title Cache, the tabs Responses and Prompt cache in the
  // header, and on a phone in their own row under it.
  it('heads the page Cache with the Responses and Prompt cache tabs', async () => {
    renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    const header = (await screen.findByRole('heading', { name: 'Cache' })).closest('header')!;
    const tabs = (row: Element) => [...row.querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href'), a.getAttribute('aria-current')]);
    const want = [['Responses', '#/cache', null], ['Prompt cache', '#/prompt-cache', 'page']];
    expect(tabs(header.querySelector('.tabs.hide-phone')!)).toEqual(want);
    expect(tabs(document.querySelector('.pc > .tabs.pc-subtabs')!)).toEqual(want);
    expect(header.querySelector('.crumb')).toBeNull();
  });

  it('reads 30 days when the window says so', async () => {
    const { calls, user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();
    await user.click(screen.getByRole('button', { name: '30 d' }));
    expect(window.location.hash).toBe('#/prompt-cache?window=30d');
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/cache/report' && c.query.get('since') === '2026-10-24T12:00:00Z')).toBe(true));
  });

  it('shows the plan in force as chips and the below-prediction badge', async () => {
    renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();
    const reply = card('support.reply', 'Hot');
    await waitFor(() => expect(within(reply).getByText('Lifetime: long')).toBeTruthy());
    expect(within(reply).getByText('Breakpoint: system prompt')).toBeTruthy();
    expect(within(reply).getByText('Lifetime: long').classList.contains('mono')).toBe(false);
    expect(within(card('support.reply', 'Warm')).queryByText('Lifetime: long')).toBeNull(); // the plan is variant a's
    expect(within(card('support.classify', 'Cold')).queryByText('Lifetime: long')).toBeNull();

    const badge = await within(card('support.classify', 'Cold')).findByText('Below prediction');
    expect(badge.getAttribute('title')).toContain('Nov 22');
    expect(within(reply).queryByText('Below prediction')).toBeNull();
  });

  it('answers #/prompt-cache with no sidebar entry of its own', async () => {
    renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    expect(await screen.findByRole('heading', { name: 'Cache' })).toBeTruthy();
    expect(index.screens).toEqual([expect.objectContaining({ path: 'prompt-cache', nav: 'cache' })]);
    expect('nav' in index).toBe(false);
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).queryByRole('link', { name: 'Prompt cache' })).toBeNull();
  });

  // The Cache entry is task 14's: until it is on main there is nothing to highlight, and this test is skipped.
  it.skipIf(!navEntries.some((e) => e.path === 'cache'))('highlights the Cache entry', async () => {
    renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await screen.findByRole('heading', { name: 'Cache' });
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Cache' }).getAttribute('aria-current')).toBe('page');
  });

  it('opens the drawer with the daily numbers, levers, history, fit and misses', async () => {
    const { calls, user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();
    await user.click(within(card('support.reply', 'Hot')).getByRole('button', { name: 'Open support.reply' }));
    expect(window.location.hash).toBe('#/prompt-cache/support.reply?window=7d');

    const drawer = await screen.findByRole('complementary', { name: 'support.reply' });
    const daily = within(drawer).getByRole('region', { name: 'Daily read share' });
    await waitFor(() => expect(within(daily).getAllByRole('listitem')).toHaveLength(8));
    const days = calls.filter((c) => c.path === '/admin/v1/cache/report' && c.query.get('operation') === 'support.reply');
    expect(days.map((c) => c.query.get('since'))).toEqual(
      ['16', '17', '18', '19', '20', '21', '22', '23'].map((d) => `2026-11-${d}T00:00:00Z`));
    expect(days[7].query.get('until')).toBe('2026-11-23T12:00:00Z');
    const items = within(daily).getAllByRole('listitem');
    expect(items[5].getAttribute('aria-label')).toBe('Nov 21: predicted 80%, modeled 80%, achieved 60%');
    expect(items[6].getAttribute('aria-label')).toBe('Nov 22: no calls');
    expect(items[6].querySelector('.pc-mark')).toBeNull();

    const levers = within(drawer).getByRole('region', { name: 'Levers' });
    expect(within(levers).getAllByRole('row').map((r) => r.textContent)).toEqual([
      'LeverValueRead shareUSD a day', 'LifetimeLong84%$12.50', 'BreakpointsSystem prompt81%$13.25',
    ]);

    const past = within(drawer).getByRole('region', { name: 'Plan history' });
    expect(await within(past).findByText('reverted')).toBeTruthy();
    expect(within(past).getByText('Active')).toBeTruthy();
    expect(within(past).getByText('Vendor affinity: tenant')).toBeTruthy();
    expect(within(past).getByText('Split across 2 keys')).toBeTruthy();

    const fits = within(drawer).getByRole('region', { name: 'Vendor fit' });
    const fitRows = await within(fits).findAllByRole('row');
    expect(fitRows).toHaveLength(2);                                     // the header and fake-a; fake-c serves no row
    expect(fitRows[1].textContent).toContain('fake-a');
    expect(fitRows[1].querySelector('.pc-replicas')!.textContent).toBe('4');

    const misses = within(drawer).getByRole('region', { name: 'Recent misses' });
    const flight = await within(misses).findByText('in_flight');
    expect(flight.closest('a')!.getAttribute('href')).toBe('#/calls/call-1');
    expect(within(misses).getByText('no fingerprint').closest('a')!.getAttribute('href')).toBe('#/calls/call-3');
    expect(within(misses).queryByText(/call-2/)).toBeNull();
    expect(calls.some((c) => c.path === '/admin/v1/calls/call-2/cache')).toBe(false);
    const list = calls.find((c) => c.path === '/admin/v1/calls');
    expect(list?.query.toString()).toBe('operation=support.reply&status=ok&limit=100');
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

  // The stylesheet names only the screen's own pc- classes, and the kit's parts only through one of them.
  it('styles only its own pc- classes', async () => {
    // Vitest hands a test every stylesheet as an empty string, so this one is read from disk. The app's
    // types leave Node's out, hence the module name in a variable and the one function named.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/prompt-cache.css`, 'utf8');
    const kit = new Set(['pbody']); // the body of the kit's Panel, reached through pc-panel
    const classes = [...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/\.(-?[_a-zA-Z][\w-]*)/g)].map((m) => m[1]);
    expect(classes).toContain('pc-tier-hot');
    expect(classes.filter((c) => c !== 'pc' && !c.startsWith('pc-') && !kit.has(c))).toEqual([]);

    const { user } = renderWithApp({ routes: ALL, hash: '#/prompt-cache' });
    await loaded();
    const reply = card('support.reply', 'Hot');
    expect(document.querySelector('.pc-group .pc-tier.pc-tier-hot')).toBeTruthy();
    expect(reply.querySelector('.pc-share.pc-pred .pc-bar i')).toBeTruthy();
    expect(reply.querySelector('.pc-share.pc-ach .pc-bar i')).toBeTruthy();
    expect(document.querySelector('.hdr .pc-win button')).toBeTruthy();

    await user.click(within(reply).getByRole('button', { name: 'Open support.reply' }));
    const drawer = await screen.findByRole('complementary', { name: 'support.reply' });
    await waitFor(() => expect(drawer.querySelector('.pc-mark.pc-achieved')).toBeTruthy());
    expect(drawer.querySelector('.pc-mark.pc-predicted')).toBeTruthy();
    expect([...drawer.querySelectorAll('.pc-legend .pc-key')].map((k) => k.className)).toEqual(
      ['pc-key pc-predicted', 'pc-key pc-modeled', 'pc-key pc-achieved']);
    expect(await within(drawer).findByText('reverted')).toBeTruthy();
    expect(within(drawer).getByText('reverted').closest('.pc-ph')!.querySelector('.pc-sp')).toBeTruthy();
  });

  it('says when prediction is not on this server yet', async () => {
    renderWithApp({ routes: [notBuilt('/admin/v1/cache/report', '/admin/v1/cache/report'), ...ALL], hash: '#/prompt-cache' });
    expect(await screen.findByText('Prediction is not on this server yet')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.queryByText(/is not built yet/)).toBeNull();
  });

  it('says when no operation has recorded calls in the window', async () => {
    renderWithApp({ routes: [{ method: 'GET', path: '/admin/v1/cache/report', reply: () => ({ body: { rows: [] } }) }, ...ALL], hash: '#/prompt-cache' });
    expect(await screen.findByText('No operation has recorded calls in this window.')).toBeTruthy();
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
    const reply = card('support.reply', 'Hot');
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/cache/alerts')).toBe(true));
    expect(reply.textContent).toContain('82%');
    expect(document.querySelector('.pc-chip')).toBeNull();
    expect(screen.queryByText('Below prediction')).toBeNull();

    await user.click(within(reply).getByRole('button', { name: 'Open support.reply' }));
    const drawer = await screen.findByRole('complementary', { name: 'support.reply' });
    for (const name of ['Levers', 'Plan history', 'Vendor fit', 'Recent misses']) {
      const section = within(drawer).getByRole('region', { name });
      expect(await within(section).findByText('Not on this server yet')).toBeTruthy();
    }
    const daily = within(drawer).getByRole('region', { name: 'Daily read share' });
    await waitFor(() => expect(within(daily).getAllByRole('listitem')).toHaveLength(8));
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
    const asked = calls.filter((c) => c.path === '/admin/v1/cache/report').length;

    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findAllByRole('article', { name: 'support.reply' })).toHaveLength(2);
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
    expect([...document.querySelectorAll('.pc-group')].map((g) => g.getAttribute('aria-label'))).toEqual(['Hot', 'Warm', 'Cold', 'None', 'Unknown']);
    const reply = card('support.reply', 'Hot');
    await waitFor(() => expect(within(reply).getByText('Lifetime: long')).toBeTruthy());
    expect(within(reply).getByText('Breakpoint: system prompt')).toBeTruthy();
    // Every row on the hot card is predicted at 80% or more; fake-b's lower row sits on the warm card.
    const shares = (el: HTMLElement) => [...el.querySelectorAll('.pc-pred .pc-pct')].map((p) => parseFloat(p.textContent!));
    expect(shares(reply).length).toBeGreaterThan(0);
    expect(shares(reply).every((p) => p >= 80)).toBe(true);
    expect(within(card('support.reply', 'Warm')).getByText('fake-b')).toBeTruthy();
    expect(within(card('agents.plan', 'Warm')).getByText('Vendor affinity: signature')).toBeTruthy();
    expect(within(card('agents.plan', 'Warm')).getByText('Split across 2 keys')).toBeTruthy();
    expect(await within(card('support.classify', 'Cold')).findByText('Below prediction')).toBeTruthy();
    expect(within(reply).queryByText('Below prediction')).toBeNull();

    await user.click(within(reply).getByRole('button', { name: 'Open support.reply' }));
    const drawer = await screen.findByRole('complementary', { name: 'support.reply' });
    const daily = within(drawer).getByRole('region', { name: 'Daily read share' });
    // 8 days, or 7 when the demo opens on the second a UTC day starts.
    await waitFor(() => expect(within(daily).getAllByRole('listitem').length).toBeGreaterThanOrEqual(7));
    const labels = within(daily).getAllByRole('listitem').map((d) => d.getAttribute('aria-label'));
    expect(new Set(labels.slice(0, 7).map((l) => l!.replace(/^[A-Z][a-z]{2} \d+: /, ''))).size).toBeGreaterThan(1); // the days differ
    expect(within(within(drawer).getByRole('region', { name: 'Levers' })).getAllByRole('row').length).toBeGreaterThan(1);
    expect(await within(within(drawer).getByRole('region', { name: 'Plan history' })).findByText('reverted')).toBeTruthy();
    const fits = within(drawer).getByRole('region', { name: 'Vendor fit' });
    const fitRows = await within(fits).findAllByRole('row');
    expect(fitRows).toHaveLength(3);                                     // fake-a and fake-b serve support.reply
    expect(fitRows[1].textContent).toContain('fake-aa-large');
    // fake-b's fit is of b-small, and support.reply runs on b-large.
    expect(fitRows[2].textContent).toBe('fake-bb-largeNo fit yet: replicas count as 1');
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
