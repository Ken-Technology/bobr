// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expectFormFirst } from '../../test/formFirst';
import { dateShort, timeOfDay } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import type { AlertEvent, AlertSpec, AlertState, AlertStatus } from './alerts';

const NOW = new Date('2026-11-25T12:00:00Z');
const before = (min: number) => new Date(NOW.getTime() - min * 60_000).toISOString();

function st(alert: string, series: string, state: AlertState['state'], value: number, since: string): AlertState {
  return { project: 'demo', alert, series, state, since, value, calls: 120 };
}

const SUPPORT_SPEC: AlertSpec = {
  measure: 'error_rate', where: 'operation:support.reply', by: 'vendor', window: '5m', condition: { op: '>', value: 0.5 }, min_calls: 20,
  for: '2m', repeat: '4h', notify: ['ops-hook', 'pager'], severity: 'critical', muted_until: null, mute_reason: '', disabled: false,
};
const SUPPORT: AlertStatus = {
  name: 'support-errors', version: 7, spec: SUPPORT_SPEC,
  states: [st('support-errors', 'fake-b', 'ok', 0.02, before(300)), st('support-errors', 'fake-a', 'firing', 0.62, before(12))],
};
const LATENCY: AlertStatus = {
  name: 'shop-latency', version: 2, spec: { measure: 'latency_p95_ms', window: '10m', condition: { op: '>', value: 3000 } },
  states: [st('shop-latency', '', 'pending', 3400, before(3))],
};
const MUTED: AlertStatus = {
  name: 'cost-spike', version: 3,
  spec: { measure: 'cost_usd', window: '1h', compare: 'previous', condition: { op: '>', value: 50 }, muted_until: '2026-11-25T15:00:00Z', mute_reason: 'planned backfill' },
  states: [st('cost-spike', '', 'firing', 80, before(30))],
};
const OFF: AlertStatus = {
  name: 'old-check', version: 4, spec: { measure: 'calls', window: '1h', condition: { op: '<', value: 1 }, disabled: true },
  states: [st('old-check', '', 'ok', 40, before(600))],
};
const OVER: AlertStatus = { name: 'zz-extra', version: 1, spec: { measure: 'errors', window: '5m', condition: { op: '>', value: 3 } }, states: [], over_limit: true };
const BAD: AlertStatus = {
  name: 'bad-filter', version: 1, spec: { measure: 'errors', where: 'operation:', window: '5m', condition: { op: '>', value: 3 } }, states: [],
  where_error: 'operation needs a value',
};
const FRESH: AlertStatus = { name: 'new-check', version: 1, spec: { measure: 'calls', window: '1h', condition: { op: '<', value: 1 } }, states: [] };

const ALL = [OVER, SUPPORT, LATENCY, MUTED, OFF, BAD, FRESH];

function event(id: number): AlertEvent {
  return {
    id, project: 'demo', alert: 'support-errors', series: 'fake-a', from: id % 2 ? 'ok' : 'pending', to: id % 2 ? 'pending' : 'firing',
    value: 0.62, threshold: 0.5, at: before(200 - id), channels: id === 120 ? { 'ops-hook': 'ok', pager: 'HTTP 503', 'team-slack': '' } : { 'ops-hook': 'ok' },
  };
}

const QUERY = {
  columns: [{ name: 'vendor', kind: 'key' }, { name: 'hour', kind: 'time' }, { name: 'error_rate', kind: 'measure', unit: 'ratio' }],
  rows: [
    { keys: ['fake-a', '2026-11-25T10:00:00Z'], values: [0.3] },
    { keys: ['fake-a', '2026-11-25T11:00:00Z'], values: [0.62] },
    { keys: ['fake-b', '2026-11-25T11:00:00Z'], values: [0.02] },
  ],
  totals: { keys: [], values: [0.2] }, filters: [], source: 'rollup', approximate: false,
};

// routes answers the list, the events (20 then 3, paged by before), the chart and the object
// routes over one in-memory alert list, recording every PUT body.
function routes(opts: { list?: AlertStatus[]; put?: (req: ApiRequest) => { status?: number; body?: unknown } } = {}): FixtureRoute[] {
  const list = opts.list ?? ALL;
  return [
    { method: 'GET', path: '/admin/v1/alerts', reply: () => ({ body: { alerts: list } }) },
    {
      method: 'GET',
      path: /^\/admin\/v1\/alerts\/([^/]+)\/events$/,
      reply: (req) => {
        const b = Number(req.query.get('before') ?? 121);
        const ids = b > 101 ? Array.from({ length: 20 }, (_, i) => 120 - i) : [100, 99, 98];
        return { body: { events: ids.map(event) } };
      },
    },
    { method: 'POST', path: '/admin/v1/query', reply: () => ({ body: QUERY }) },
    {
      method: 'GET',
      path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/,
      reply: (_req, m) => {
        const a = list.find((x) => x.name === decodeURIComponent(m![1]))!;
        return { body: { project: 'demo', kind: 'alert', name: a.name, version: a.version, spec: a.spec, updated_at: before(60), updated_by: 'ana@example.com' } };
      },
    },
    { method: 'PUT', path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/, reply: (req) => (opts.put ? opts.put(req) : { body: {} }) },
  ];
}

const READER: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'rae@example.com', kind: 'user', role: 'read' } }),
};

const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const lists = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/alerts');
const table = async () => within(await screen.findByRole('table', { name: 'Alerts' }));
const rowOf = (t: ReturnType<typeof within>, name: string) => t.getByRole('link', { name }).closest('tr')!;

describe('alerts table', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  it('lists alerts with state, rule, value and last change', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const t = await table();

    const names = t.getAllByRole('link').map((a) => a.textContent);
    // Firing first (muted after), then pending and a bad filter, then the rest; by name within.
    expect(names).toEqual(['support-errors', 'cost-spike', 'bad-filter', 'shop-latency', 'new-check', 'old-check', 'zz-extra']);

    const row = rowOf(t, 'support-errors');
    expect(row.textContent).toContain('Firing');
    expect(row.textContent).toContain('error rate above 50% over 5 minutes');
    expect(row.textContent).toContain('62%');
    expect(row.textContent).toContain('2 series');
    expect(row.textContent).toContain('12 min ago');

    const latency = rowOf(t, 'shop-latency');
    expect(latency.textContent).toContain('Pending');
    expect(latency.textContent).toContain('latency p95 above 3.0 s over 10 minutes');
    expect(latency.textContent).toContain('3.4 s');
    expect(latency.textContent).not.toContain('series');

    await user.click(row.querySelector('td:nth-child(3)')!);
    expect(window.location.hash).toBe('#/alerts/support-errors');
  });

  it('shows muted, off, not evaluated and bad filter', async () => {
    renderWithApp({ routes: routes(), hash: '#/alerts' });
    const t = await table();

    const muted = rowOf(t, 'cost-spike');
    expect(within(muted).getByText('Firing')).toBeTruthy();
    expect(within(muted).getByText('Muted')).toBeTruthy();
    expect(muted.textContent).toContain('cost change above 50% against the previous 1 hour');
    expect(muted.textContent).toContain('80%');

    expect(within(rowOf(t, 'old-check')).getByText('Off')).toBeTruthy();
    expect(within(rowOf(t, 'zz-extra')).getByText('Not evaluated')).toBeTruthy();
    expect(within(rowOf(t, 'bad-filter')).getByText('Bad filter').className).toContain('warn');
    expect(within(rowOf(t, 'new-check')).getByText('No data')).toBeTruthy();
    expect(within(rowOf(t, 'support-errors')).queryByText('Muted')).toBeNull();
  });

  it('no alerts shows the empty state', async () => {
    renderWithApp({ routes: routes({ list: [] }), hash: '#/alerts' });
    const empty = (await screen.findByText('No alerts yet')).closest('.empty')!;
    expect(empty.querySelector('.empty-b')!.textContent).toBe("An alert watches a number, such as an operation's error rate, and tells your channels when it crosses a line.");
    expect(empty.textContent).not.toMatch(/[{}]/);
    expect(screen.getAllByRole('button', { name: 'New alert' })).toHaveLength(2);
    expect(screen.getByRole('heading', { level: 1, name: 'Monitoring' })).toBeTruthy();
    const side = within(screen.getByRole('navigation', { name: 'Sections' }));
    expect(side.getByRole('link', { name: 'Monitoring' }).getAttribute('aria-current')).toBe('page');
    const tabs = within(screen.getByRole('navigation', { name: 'Monitoring' }));
    expect(tabs.getByRole('link', { name: 'Alerts' }).getAttribute('aria-current')).toBe('page');
    expect(tabs.getByRole('link', { name: 'Dashboards' }).getAttribute('href')).toBe('#/dashboards');
    // The channels are Settings > Notifications now: no row of parts under the header.
    expect(screen.queryByRole('navigation', { name: 'Notifications' })).toBeNull();
  });

  it('an alert whose states is null shows no data', async () => {
    // The contract says an array, but a Go nil slice is sent as null.
    const NIL = { ...FRESH, states: null } as unknown as AlertStatus;
    const { user } = renderWithApp({ routes: routes({ list: [NIL, LATENCY] }), hash: '#/alerts' });
    const t = await table();
    const row = rowOf(t, 'new-check');
    expect(within(row).getByText('No data')).toBeTruthy();
    expect(row.textContent).not.toContain('series');
    await user.click(t.getByRole('link', { name: 'new-check' }));
    const p = within(await screen.findByRole('complementary', { name: 'new-check' }));
    expect(await p.findByText('No data')).toBeTruthy();
  });

  it('filters by state, and the selection starts over with a new filter', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const t = await table();
    await user.click(t.getByRole('checkbox', { name: 'Select support-errors' }));
    expect(within(screen.getByRole('group', { name: 'Selected alerts' })).getByText('1 selected')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'All 7' }).getAttribute('aria-pressed')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Muted 1' }));
    expect(t.getAllByRole('link').map((a) => a.textContent)).toEqual(['cost-spike']);
    expect(screen.queryByRole('group', { name: 'Selected alerts' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Firing 1' }));
    expect(t.getAllByRole('link').map((a) => a.textContent)).toEqual(['support-errors']);
    await user.click(screen.getByRole('button', { name: 'Off 1' }));
    expect(t.getAllByRole('link').map((a) => a.textContent)).toEqual(['old-check']);
  });

  it('shows a read user no checkboxes', async () => {
    renderWithApp({ routes: [READER, ...routes()], hash: '#/alerts' });
    await table();
    expect(screen.queryByRole('checkbox')).toBeNull();
  });
});

describe('alert panel', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  // panel waits for the alert's panel and for its rule, which shows once the list has answered.
  const panel = async (name = 'support-errors') => {
    const el = await screen.findByRole('complementary', { name });
    await waitFor(() => expect(el.querySelector('.al-words')).not.toBeNull());
    return within(el);
  };

  it('opens the panel with its chart and events', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();

    expect(p.getByText('Firing')).toBeTruthy();
    expect(p.getByText('Critical').className).toContain('al-red');
    expect(p.getByText('error rate above 50% over 5 minutes')).toBeTruthy();
    const details = p.getByRole('list', { name: 'Details' }).textContent!;
    for (const s of ['operation:support.reply', 'vendor', '20', '2 minutes', '4 hours', 'ops-hook, pager']) expect(details).toContain(s);

    const thr = await p.findByLabelText('Threshold 50%');
    // The label sits at the left end of the threshold line, away from where the live lines end.
    const thrText = thr.parentElement!.querySelector('text')!;
    expect(thrText.textContent).toBe('Threshold 50%');
    expect(thrText.getAttribute('text-anchor')).toBe('start');
    expect(thrText.getAttribute('x')).toBe(thr.getAttribute('x1'));
    const queries = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query');
    expect(queries).toHaveLength(1);
    expect(JSON.parse(queries[0].body!)).toEqual({
      measures: ['error_rate'], where: 'operation:support.reply', by: ['vendor'], since: '2026-11-24T12:00:00Z', until: '2026-11-25T12:00:00Z',
      interval: 'hour', grain: 'calls',
    });
    expect(screen.getByRole('complementary', { name: 'support-errors' }).querySelectorAll('path.ch-line')).toHaveLength(2);
    expect(p.getByRole('list', { name: 'Legend' }).textContent).toContain('fake-b');

    const events = within(await p.findByRole('list', { name: 'Events' }));
    expect(events.getAllByRole('listitem')).toHaveLength(20);
    const first = events.getAllByRole('listitem')[0];
    expect(first.textContent).toContain('fake-a');
    expect(first.textContent).toContain('Pending to Firing');
    expect(first.textContent).toContain('62% against 50%');
    expect(within(first).getByText('ops-hook: ok').className).not.toContain('al-warn');
    expect(within(first).getByText('pager: HTTP 503').className).toContain('al-warn');
    // An empty answer is a channel with nothing to say, not a failure.
    expect(within(first).getByText('team-slack').className).not.toContain('al-warn');
    const req = calls.find((c) => c.path === '/admin/v1/alerts/support-errors/events')!;
    expect(req.query.get('limit')).toBe('20');
    expect(req.query.get('before')).toBeNull();

    await user.click(p.getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe('#/alerts');
  });

  it('load more sends before', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    const events = await p.findByRole('list', { name: 'Events' });
    await waitFor(() => expect(within(events).getAllByRole('listitem')).toHaveLength(20));

    await user.click(p.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(within(events).getAllByRole('listitem')).toHaveLength(23));
    const pages = calls.filter((c) => c.path === '/admin/v1/alerts/support-errors/events');
    expect(pages[1].query.get('before')).toBe('101');
    expect(pages[1].query.get('limit')).toBe('20');
    expect(p.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('draws the step into the current hour dashed', async () => {
    vi.setSystemTime(new Date('2026-11-25T12:20:00Z'));
    const res = { ...QUERY, rows: [...QUERY.rows, { keys: ['fake-a', '2026-11-25T12:00:00Z'], values: [0.4] }] };
    const query: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ body: res }) };
    const { calls } = renderWithApp({ routes: [query, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();

    expect(await p.findByLabelText('Threshold 50%')).toBeTruthy();
    const q = JSON.parse(calls.find((c) => c.path === '/admin/v1/query')!.body!);
    expect([q.since, q.until]).toEqual(['2026-11-24T12:00:00Z', '2026-11-25T12:20:00Z']);

    const svg = screen.getByRole('complementary', { name: 'support-errors' }).querySelector('.al-chart svg')!;
    // fake-a has a value in the current hour: its line stops at 11:00 and a dashed step goes on to 12:00, the right edge.
    const a = svg.querySelector('path.ch-line[data-series="fake-a"]')!;
    expect(a.getAttribute('d')).not.toContain('714.0,');
    const open = svg.querySelectorAll('path.ch-open');
    expect(open).toHaveLength(1);
    expect(open[0].getAttribute('d')).toMatch(/^M[\d.]+,[\d.]+L714\.0,/);
    expect(open[0].getAttribute('class')).toContain('ch-s1');
    // fake-b has no row this hour, so it has no step to dash.
    expect(svg.querySelectorAll('path.ch-line:not(.ch-open)')).toHaveLength(2);
  });

  it('hovering the chart shows the hour and every series there, in the measure\'s unit', async () => {
    vi.setSystemTime(new Date('2026-11-25T12:20:00Z'));
    const res = { ...QUERY, rows: [...QUERY.rows, { keys: ['fake-a', '2026-11-25T12:00:00Z'], values: [0.4] }] };
    const query: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ body: res }) };
    renderWithApp({ routes: [query, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();
    await p.findByLabelText('Threshold 50%');
    const chart = screen.getByRole('complementary', { name: 'support-errors' }).querySelector('.al-chart')!;
    expect(chart.querySelector('.ch-tip.on')).toBeNull();
    // The chart's values are a table too, for a screen reader: a row per hour, a column per vendor.
    const values = within(chart as HTMLElement).getByRole('table');
    expect(values.parentElement!.className).toBe('ch-sr');
    expect(within(values).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Time', 'fake-a', 'fake-b']);
    expect(within(values).getAllByRole('rowheader')).toHaveLength(25);

    const hit = chart.querySelector('rect.ch-hit')!;
    hit.getBoundingClientRect = () => ({ left: 0, width: 240, top: 0, height: 168, right: 240, bottom: 168, x: 0, y: 0, toJSON: () => ({}) });
    // 25 hours across 240px: 230 is 11:00, where both vendors have a value, the larger first.
    fireEvent.pointerMove(hit, { clientX: 230 });
    const tip = chart.querySelector('.ch-tip.on')!;
    // The heading carries the date: the first and the last hour of the 24 are the same time of day.
    expect(tip.querySelector('.d')!.textContent).toBe(`${dateShort('2026-11-25T11:00:00Z')}, ${timeOfDay('2026-11-25T11:00:00Z').slice(0, 5)}`);
    expect([...tip.querySelectorAll('.r')].map((r) => r.textContent)).toEqual(['fake-a62%', 'fake-b2.0%']);
    expect(chart.querySelector('line.ch-hair')).toBeTruthy();
    // The running hour says so, and lists only the vendor that has calls in it.
    fireEvent.pointerMove(hit, { clientX: 240 });
    expect(chart.querySelector('.ch-tip.on .d')!.textContent).toBe(`${dateShort('2026-11-25T12:00:00Z')}, ${timeOfDay('2026-11-25T12:00:00Z').slice(0, 5)}, so far`);
    // The same hour a day earlier reads as its own day.
    fireEvent.pointerMove(hit, { clientX: 0 });
    expect(chart.querySelector('.ch-tip.on .d')!.textContent).toBe(`${dateShort('2026-11-24T12:00:00Z')}, ${timeOfDay('2026-11-24T12:00:00Z').slice(0, 5)}`);
    fireEvent.pointerMove(hit, { clientX: 240 });
    expect([...chart.querySelectorAll('.ch-tip.on .r')].map((r) => r.textContent)).toEqual(['fake-a40%']);
    fireEvent.pointerLeave(hit, { pointerType: 'mouse' });
    expect(chart.querySelector('.ch-tip.on')).toBeNull();
  });

  it('an alert with no split has one line named by its measure and no legend, and compare leaves out the threshold', async () => {
    const res = {
      columns: [{ name: 'hour', kind: 'time' }, { name: 'cost_usd', kind: 'measure', unit: 'usd', additive: true }],
      rows: [{ keys: ['2026-11-25T10:00:00Z'], values: [12.5] }, { keys: ['2026-11-25T11:00:00Z'], values: [1480] }],
      totals: { keys: [], values: [1492.5] }, filters: [], source: 'rollup', approximate: false,
    };
    const query: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ body: res }) };
    renderWithApp({ routes: [query, ...routes()], hash: '#/alerts/cost-spike' });
    const p = await panel('cost-spike');
    const svg = await p.findByRole('img', { name: 'cost over the last 24 hours' });
    const chart = svg.closest('.al-chart')!;
    expect(svg.getAttribute('height')).toBe('168');
    expect(chart.querySelectorAll('path.ch-line')).toHaveLength(1);
    expect(p.queryByRole('list', { name: 'Legend' })).toBeNull();
    expect(chart.querySelector('.ch-thr')).toBeNull();
    // The chart stands on its own, outside a chart card, so it asks for the table of its values: a row per hour
    // for a screen reader, headed by the time and the line's name.
    const values = within(chart as HTMLElement).getByRole('table', { name: 'cost over the last 24 hours' });
    expect(within(values).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Time', 'cost']);
    expect(within(values).getAllByRole('rowheader').length).toBeGreaterThanOrEqual(24);
    expect(p.getByText(/The threshold is a percent change against the previous window/)).toBeTruthy();
    // The y labels are the measure's, short; a point is the measure's value, not a percent change.
    expect([...svg.querySelectorAll('g > text')].map((t) => t.textContent)).toEqual(['$0', '$500', '$1k', '$1.5k']);
    const hit = chart.querySelector('rect.ch-hit')!;
    hit.getBoundingClientRect = () => ({ left: 0, width: 240, top: 0, height: 168, right: 240, bottom: 168, x: 0, y: 0, toJSON: () => ({}) });
    fireEvent.pointerMove(hit, { clientX: 240 });
    expect([...chart.querySelectorAll('.ch-tip.on .r')].map((r) => r.textContent)).toEqual(['cost$1,480.00']);
  });

  it('a query error shows its message in place of the chart', async () => {
    const failing: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'measure error_rate is not built yet' } } }),
    };
    renderWithApp({ routes: [failing, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();
    expect(await p.findByText('measure error_rate is not built yet')).toBeTruthy();
    expect(p.queryByLabelText('Threshold 50%')).toBeNull();
  });

  it('mute for 1 hour writes the object', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();

    // The app mutes for 1 hour up to 24 hours, nothing longer.
    const mutes = p.getAllByRole('button', { name: /^Mute / }).map((b) => b.textContent);
    expect(mutes).toEqual(['Mute 1 h', 'Mute 4 h', 'Mute 24 h']);

    await user.click(p.getByRole('button', { name: 'Mute 1 h' }));
    await user.type(p.getByLabelText('Note (optional)'), 'quiet night');
    const listsBefore = lists(calls).length;
    await user.click(p.getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    const put = puts(calls)[0];
    expect(put.path).toBe('/admin/v1/objects/alert/support-errors');
    expect(put.headers['X-Bobr-Reason']).toBe('quiet night');
    const body = JSON.parse(put.body!) as { spec: AlertSpec; expected_version: number };
    expect(body.expected_version).toBe(7);
    expect(Math.abs(Date.parse(body.spec.muted_until!) - (Date.now() + 3_600_000))).toBeLessThan(60_000);
    expect(body.spec.mute_reason).toBe('quiet night');
    const { muted_until: _m, mute_reason: _r, ...rest } = body.spec;
    const { muted_until: _m2, mute_reason: _r2, ...was } = SUPPORT_SPEC;
    expect(rest).toEqual(was);
    await waitFor(() => expect(lists(calls).length).toBeGreaterThan(listsBefore));
    expect(p.queryByLabelText('Note (optional)')).toBeNull();
  });

  it('a mute with an empty note is sent with no header and no mute reason', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Mute 4 h' }));
    expect(p.getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    const put = puts(calls)[0];
    expect(put.headers).not.toHaveProperty('X-Bobr-Reason');
    const body = JSON.parse(put.body!) as { spec: AlertSpec };
    expect(Math.abs(Date.parse(body.spec.muted_until!) - (Date.now() + 4 * 3_600_000))).toBeLessThan(60_000);
    expect(body.spec).not.toHaveProperty('mute_reason');
  });

  it('a note of only spaces is sent as none, and is no mute reason', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Mute 1 h' }));
    await user.type(p.getByLabelText('Note (optional)'), '   ');
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    expect(puts(calls)[0].headers).not.toHaveProperty('X-Bobr-Reason');
    expect((JSON.parse(puts(calls)[0].body!) as { spec: AlertSpec }).spec).not.toHaveProperty('mute_reason');
  });

  it('unmute with an empty note still clears the mute reason', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/cost-spike' });
    const p = await panel('cost-spike');
    await user.click(p.getByRole('button', { name: 'Unmute' }));
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    expect(puts(calls)[0].headers).not.toHaveProperty('X-Bobr-Reason');
    const body = JSON.parse(puts(calls)[0].body!) as { spec: AlertSpec };
    expect(body.spec.muted_until).toBeNull();
    expect(body.spec.mute_reason).toBe('');
  });

  it('a 409 reloads and says so', async () => {
    const conflict = () => ({ status: 409, body: { error: { code: 'conflict', message: 'alert support-errors is at version 8, not 7' } } });
    const { calls, user } = renderWithApp({ routes: routes({ put: conflict }), hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Mute 24 h' }));
    await user.type(p.getByLabelText('Note (optional)'), 'deploy');
    const listsBefore = lists(calls).length;
    await user.click(p.getByRole('button', { name: 'Save' }));
    expect(await p.findByText('This alert changed meanwhile. It has been reloaded; try again.')).toBeTruthy();
    expect(lists(calls).length).toBeGreaterThan(listsBefore);
  });

  it('another error shows the server message', async () => {
    const refused = () => ({ status: 403, body: { error: { code: 'forbidden', message: 'this key needs the change role' } } });
    const { user } = renderWithApp({ routes: routes({ put: refused }), hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Disable' }));
    await user.type(p.getByLabelText('Note (optional)'), 'noisy');
    await user.click(p.getByRole('button', { name: 'Save' }));
    expect(await p.findByText('this key needs the change role')).toBeTruthy();
  });

  it('disable writes disabled true', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Disable' }));
    await user.type(p.getByLabelText('Note (optional)'), 'too noisy');
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    const body = JSON.parse(puts(calls)[0].body!) as { spec: AlertSpec };
    expect(body.spec.disabled).toBe(true);
    expect(body.spec.measure).toBe('error_rate');
  });

  it('enable on a disabled alert writes false', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/old-check' });
    const p = await panel('old-check');
    expect(p.getByText('Off')).toBeTruthy();
    expect(p.queryByRole('button', { name: 'Disable' })).toBeNull();
    await user.click(p.getByRole('button', { name: 'Enable' }));
    await user.type(p.getByLabelText('Note (optional)'), 'back on');
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    expect((JSON.parse(puts(calls)[0].body!) as { spec: AlertSpec; expected_version: number })).toMatchObject({ spec: { disabled: false }, expected_version: 4 });
  });

  it('unmute clears the mute', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/cost-spike' });
    const p = await panel('cost-spike');
    expect(p.getByText(/Muted until .*: planned backfill/)).toBeTruthy();
    expect(await p.findByText(/percent change against the previous window/)).toBeTruthy();
    expect(p.queryByLabelText(/^Threshold/)).toBeNull(); // a compare alert's threshold is a change, so no line
    expect(p.queryByRole('button', { name: /^Mute / })).toBeNull();
    await user.click(p.getByRole('button', { name: 'Unmute' }));
    await user.type(p.getByLabelText('Note (optional)'), 'backfill done');
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    const body = JSON.parse(puts(calls)[0].body!) as { spec: AlertSpec };
    expect(body.spec.muted_until).toBeNull();
    expect(body.spec.mute_reason).toBe('');
    expect(body.spec.compare).toBe('previous');
  });

  it('shows a bad filter and an alert past the limit', async () => {
    renderWithApp({ routes: routes(), hash: '#/alerts/bad-filter' });
    const bad = await panel('bad-filter');
    expect(bad.getByRole('alert').textContent).toContain('operation needs a value');

    window.location.hash = '#/alerts/zz-extra';
    const over = await panel('zz-extra');
    expect(over.getByText('Not evaluated: only the first 100 alerts by name are checked')).toBeTruthy();
    expect(over.getByRole('list', { name: 'Details' }).textContent).toContain('every call');
    expect(over.getByRole('list', { name: 'Details' }).textContent).toContain('one series');
  });

  it('a read user sees no actions', async () => {
    renderWithApp({ routes: [READER, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();
    await p.findByRole('list', { name: 'Events' });
    for (const name of ['Mute 1 h', 'Disable', 'Edit', 'Unmute', 'Enable']) expect(p.queryByRole('button', { name })).toBeNull();
    expect(screen.queryByRole('button', { name: 'New alert' })).toBeNull();
  });

  it('edit opens the alert form over the panel', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'alert support-errors' });
    expectFormFirst(drawer);
    const editor = within(drawer);
    expect((editor.getByRole('spinbutton', { name: 'Value' }) as HTMLInputElement).value).toBe('50');
    expect((editor.getByRole('spinbutton', { name: 'Over the last' }) as HTMLInputElement).value).toBe('5');
    expect(editor.getByText(/^Version 7/)).toBeTruthy();
    await user.click(editor.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'alert support-errors' })).toBeNull());
    expect(await panel()).toBeTruthy();
  });

  it('edit opens the alert as stored now', async () => {
    // Someone changed the alert through the CLI after the list loaded: the list still says version 7.
    const now: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/objects/alert/support-errors',
      reply: () => ({
        body: {
          project: 'demo', kind: 'alert', name: 'support-errors', version: 8, spec: { ...SUPPORT_SPEC, window: '10m' }, updated_at: before(1),
          updated_by: 'ops-agent',
        },
      }),
    };
    const { calls, user } = renderWithApp({ routes: [now, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Edit' }));
    const editor = within(await screen.findByRole('dialog', { name: 'alert support-errors' }));
    expect(editor.getByText(/^Version 8/)).toBeTruthy();
    expect((editor.getByRole('spinbutton', { name: 'Over the last' }) as HTMLInputElement).value).toBe('10');
    await user.click(editor.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'alert support-errors' })).toBeNull());
    expect(puts(calls)).toHaveLength(0);
  });

  it('edit says why when the alert cannot be read', async () => {
    const gone: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/alert/support-errors',
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'alert support-errors does not exist' } } }),
    };
    const { user } = renderWithApp({ routes: [gone, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Edit' }));
    expect(await p.findByText('alert support-errors does not exist')).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: 'alert support-errors' })).toBeNull();
  });

  it('a save in the alert form reloads the list and the events, and the panel stays open', async () => {
    const put = (req: ApiRequest) => {
      const spec = (JSON.parse(req.body!) as { spec: AlertSpec }).spec;
      const object = { project: 'demo', kind: 'alert', name: 'support-errors', version: 8, spec };
      return { body: { object, change: { id: 0, project: 'demo', kind: 'alert', name: 'support-errors', version: 8, before: SUPPORT_SPEC, after: spec, reason: '' } } };
    };
    const { calls, user } = renderWithApp({ routes: routes({ put }), hash: '#/alerts/support-errors' });
    const p = await panel();
    await p.findByRole('list', { name: 'Events' });
    await user.click(p.getByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'alert support-errors' });
    const over = within(drawer).getByRole('spinbutton', { name: 'Over the last' });
    await user.clear(over);
    await user.type(over, '10');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const save = await screen.findByRole('button', { name: 'Save alert' });
    const listsBefore = lists(calls).length;
    const eventsBefore = calls.filter((c) => c.path.endsWith('/events')).length;
    await user.click(save);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const saved = puts(calls).filter((c) => c.query.get('dry_run') !== 'true');
    expect(saved).toHaveLength(1);
    expect(JSON.parse(saved[0].body!)).toEqual({ spec: { ...SUPPORT_SPEC, window: '10m' }, expected_version: 7 });
    await waitFor(() => expect(lists(calls).length).toBeGreaterThan(listsBefore));
    await waitFor(() => expect(calls.filter((c) => c.path.endsWith('/events')).length).toBeGreaterThan(eventsBefore));
    expect(await panel()).toBeTruthy();
    expect(window.location.hash).toBe('#/alerts/support-errors');
  });

  it('Escape closes the alert form and leaves the panel open', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Edit' }));
    await screen.findByRole('dialog', { name: 'alert support-errors' });
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'alert support-errors' })).toBeNull());
    expect(await panel()).toBeTruthy();
    expect(window.location.hash).toBe('#/alerts/support-errors');
    expect(puts(calls)).toHaveLength(0);
  });
});
