// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { dateShort } from '../../lib/format';
import { renderSettled, renderWithApp } from '../../test/render';
import { TRACE_MEASURES } from '../traces/list';
import type { Column, QueryRow, QuerySpec, SavedView } from './analytics';
import { fixtures, parseWhere } from './fixtures';

// The tests run in Node; the app's types leave Node's out, so name the one global a test reads.
declare const process: { env: Record<string, string | undefined> };

// asked is every query the page sent, its body read back.
function asked(calls: ApiRequest[]): (QuerySpec & { method: string })[] {
  return calls.filter((c) => c.path === '/admin/v1/query').map((c) => ({ method: c.method, ...JSON.parse(c.body ?? '{}') }));
}

function hours(spec: QuerySpec): number {
  return (Date.parse(spec.until!) - Date.parse(spec.since!)) / 3_600_000;
}

// The chart over the breakdown has a table of its own values for a screen reader, hidden in .ch-sr and named
// by the chart. These are the page's own table, the breakdown, and its rows.
function pageTable(): HTMLElement {
  const own = screen.getAllByRole('table').filter((t) => !t.closest('.ch-sr'));
  expect(own).toHaveLength(1);
  return own[0];
}
function pageRows(): HTMLElement[] {
  return within(pageTable()).getAllByRole('row');
}

function sidebar() {
  return within(screen.getByRole('navigation', { name: 'Sections' }));
}

// TEN answers 9 keys and _other: k1 is $900 down to k9 at $100, and Others $500, $5,000 in all.
const KEYS = ['k1', 'k2', 'k3', 'k4', 'k5', 'k6', 'k7', 'k8', 'k9', '_other'];
const VALUE = (i: number) => (i < 9 ? 100 * (9 - i) : 500);
function tenRows(spec: QuerySpec): QueryRow[] {
  if (!spec.interval) return KEYS.map((k, i) => ({ keys: [k], values: [VALUE(i)] }));
  // The series: each key in two of the 24 hours, its value split over them.
  return KEYS.flatMap((k, i) => [
    { keys: [k, '2026-11-24T08:00:00Z'], values: [VALUE(i) / 4] },
    { keys: [k, '2026-11-24T09:00:00Z'], values: [(3 * VALUE(i)) / 4] },
  ]);
}

// route answers POST /admin/v1/query with rows, echoing the where as the fixture's parser reads it
// (a 400 with its message for a where it refuses), and columns when given.
function route(rows: (spec: QuerySpec) => QueryRow[], columns: (spec: QuerySpec) => Column[] = () => []): FixtureRoute {
  return {
    method: 'POST',
    path: '/admin/v1/query',
    reply: (req) => {
      const spec = JSON.parse(req.body ?? '{}') as QuerySpec;
      const filters = parseWhere(spec.where ?? '');
      if (typeof filters === 'string') return { status: 400, body: { error: { code: 'invalid', message: filters } } };
      const r = rows(spec);
      const total = r.reduce((s, x) => s + (x.values[0] ?? 0), 0);
      return { body: { columns: columns(spec), rows: r, totals: { keys: [], values: [total] }, filters, source: 'raw', approximate: false } };
    },
  };
}

describe('analytics', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-24T10:20:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('opens on cost by operation with the calls made', async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/analytics' });

    expect(await screen.findByRole('button', { name: 'Cost by operation' })).toBeTruthy();
    expect(await screen.findByRole('img', { name: 'Cost by operation, last 24 hours' })).toBeTruthy();
    expect(sidebar().getByRole('link', { name: 'Monitoring' }).getAttribute('aria-current')).toBe('page');
    expect(within(screen.getByRole('navigation', { name: 'Monitoring' })).getByRole('link', { name: 'Dashboards' }).getAttribute('aria-current')).toBe('page');

    const sent = asked(calls);
    expect(sent).toHaveLength(2);
    for (const s of sent) {
      expect(s.method).toBe('POST');
      expect(s.measures).toEqual(['cost_usd']);
      expect(s.by).toEqual(['operation']);
      expect(s.limit).toBe(8);
      expect(s.until).toBe('2026-11-24T11:00:00Z');
      expect(hours(s)).toBe(24);
    }
    expect(sent.map((s) => s.interval ?? null).sort()).toEqual(['hour', null]);

    // The table: the costliest operation first, the folded rest last, each with its share.
    const rows = pageRows().slice(1);
    expect(rows).toHaveLength(9);
    const first = [...rows[0].querySelectorAll('td')].map((td) => td.textContent);
    expect(first[0]).toBe('support.reply');
    expect(first[1]).toMatch(/^\$[\d,]+\.\d{2}$/);
    expect(first[2]).toMatch(/^\d+%$/);
    expect(rows[8].textContent).toContain('Others');
    expect(screen.getByRole('columnheader', { name: 'Operation' })).toBeTruthy();
    expect(screen.getByRole('columnheader', { name: 'Cost' })).toBeTruthy();
    expect(screen.getByRole('columnheader', { name: 'Share' })).toBeTruthy();
  });

  it('switches to errors by vendor, and keeps the view in the address', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });

    await user.selectOptions(screen.getByRole('combobox', { name: 'Measure' }), 'Errors');
    await waitFor(() => expect(window.location.hash).toBe('#/analytics?measure=errors'));
    await user.selectOptions(screen.getByRole('combobox', { name: 'Break down by' }), 'vendor');
    await waitFor(() => expect(window.location.hash).toBe('#/analytics?measure=errors&by=vendor'));

    expect(await screen.findByRole('button', { name: 'Errors by vendor' })).toBeTruthy();
    expect(await screen.findByRole('columnheader', { name: 'Vendor' })).toBeTruthy();
    expect(screen.getByRole('columnheader', { name: 'Errors' })).toBeTruthy();
    const vendors = pageRows().slice(1).map((r) => [...r.querySelectorAll('td')].map((td) => td.textContent!));
    expect(vendors.map((v) => v[0]).sort()).toEqual(['fake-a', 'fake-b', 'fake-c']);
    const errors = vendors.map((v) => Number(v[1].replace(/,/g, '')));
    expect(errors).toEqual([...errors].sort((a, b) => b - a));
    expect(errors[0]).toBeGreaterThan(0);
    const last = asked(calls).filter((s) => s.measures?.[0] === 'errors' && s.by?.[0] === 'vendor');
    expect(last).toHaveLength(2);
    expect(last.map((s) => s.interval ?? null).sort()).toEqual(['hour', null]);

    cleanup();
    renderWithApp({ routes: fixtures, hash: '#/analytics?measure=errors&by=vendor' });
    expect(await screen.findByRole('button', { name: 'Errors by vendor' })).toBeTruthy();
    expect((screen.getByRole('combobox', { name: 'Measure' }) as HTMLSelectElement).value).toBe('errors');
    expect((screen.getByRole('combobox', { name: 'Break down by' }) as HTMLSelectElement).value).toBe('vendor');
    expect(await screen.findByRole('columnheader', { name: 'Vendor' })).toBeTruthy();
  });

  it('draws the top 8 and Others, and a table row selects its line', async () => {
    const { user } = renderWithApp({ routes: [route(tenRows)], hash: '#/analytics' });
    const chart = await screen.findByRole('img', { name: /^Cost by operation/ });

    const rows = pageRows().slice(1);
    expect(rows.map((r) => r.querySelector('td')!.textContent)).toEqual(['k1', 'k2', 'k3', 'k4', 'k5', 'k6', 'k7', 'k8', 'k9', 'Others']);
    expect([...rows[0].querySelectorAll('td')].map((td) => td.textContent)).toEqual(['k1', '$900.00', '18%']);
    expect([...rows[8].querySelectorAll('td')].map((td) => td.textContent)).toEqual(['k9', '$100.00', '2.0%']);
    expect([...rows[9].querySelectorAll('td')].map((td) => td.textContent)).toEqual(['Others', '$500.00', '10%']);

    const lines = [...chart.querySelectorAll('path[data-series]')];
    expect(lines.map((l) => l.getAttribute('data-series'))).toEqual(['k1', 'k2', 'k3', 'k4', 'k5', 'k6', 'k7', 'k8', '_other']);
    expect(chart.querySelector('[data-series="_other"]')!.classList.contains('ch-other')).toBe(true);
    expect(chart.querySelector('[data-series="k1"]')!.classList.contains('ch-s1')).toBe(true);
    expect(within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.textContent))
      .toEqual(['k1', 'k2', 'k3', 'k4', 'k5', 'k6', 'k7', 'k8', 'Others']);

    await user.click(screen.getByRole('button', { name: 'k3' }));
    expect(rows[2].getAttribute('aria-selected')).toBe('true');
    expect(rows[0].getAttribute('aria-selected')).toBe('false');
    const k3 = chart.querySelector('[data-series="k3"]')!;
    expect(k3.classList.contains('ch-selected')).toBe(true);
    expect(chart.querySelector('[data-series="k1"]')!.classList.contains('ch-faded')).toBe(true);
    expect(chart.querySelectorAll('path[data-series]')[8]).toBe(k3); // drawn last, on top

    await user.click(screen.getByRole('button', { name: 'k3' }));
    expect(rows[2].getAttribute('aria-selected')).toBe('false');
    expect(chart.querySelector('.ch-selected')).toBeNull();
    expect(chart.querySelector('.ch-faded')).toBeNull();
  });

  it("shows a bucket's values on hover, highest first", async () => {
    const { user } = renderWithApp({ routes: [route(tenRows)], hash: '#/analytics' });
    const plot = (await screen.findByRole('img', { name: /^Cost by operation/ })).querySelector('rect')!;
    // jsdom lays nothing out: give the plot 10 px per hour from x 0; 2026-11-24T09:00Z is hour 22 of the window.
    plot.getBoundingClientRect = () => ({ left: 0, width: 230, top: 0, height: 236, right: 230, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ target: plot, coords: { clientX: 220 } });

    const tip = document.querySelector('.ch-tip.on')!;
    expect(tip).toBeTruthy();
    const values = [...tip.querySelectorAll('.r')].map((r) => r.textContent);
    expect(values[0]).toBe('k1$675.00'); // 3/4 of $900
    expect(values[1]).toBe('k2$600.00');
    expect(values).toContain('Others$450.00'); // k9 and _other: 3/4 of $600
    expect(document.querySelector('line.ch-hair')).toBeTruthy();
  });

  it('keeps the last answer on screen while the next view loads', async () => {
    let release = () => {};
    const gate = new Promise<void>((r) => (release = r));
    const slow: FixtureRoute = {
      ...route(tenRows),
      reply: async (req, m) => {
        if (req.body?.includes('"errors"')) await gate;
        return route(tenRows).reply(req, m);
      },
    };
    const { user } = renderWithApp({ routes: [slow], hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });

    await user.selectOptions(screen.getByRole('combobox', { name: 'Measure' }), 'Errors');
    expect(await screen.findByRole('button', { name: 'Errors by operation' })).toBeTruthy();
    expect(screen.getByRole('columnheader', { name: 'Cost' })).toBeTruthy(); // still the last answer
    expect(within(pageTable()).getByText('$900.00')).toBeTruthy();

    release();
    expect(await screen.findByRole('columnheader', { name: 'Errors' })).toBeTruthy();
    expect(pageRows()[1].textContent).toContain('900');
    expect(screen.queryByText('$900.00')).toBeNull();
  });

  it("shows the server's message when a query fails, and asks again on retry", async () => {
    const failing: FixtureRoute = {
      method: 'POST',
      path: '/admin/v1/query',
      reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'by tenant is not built yet' } } }),
    };
    const { calls, user } = renderWithApp({ routes: [failing], hash: '#/analytics' });
    expect(await screen.findByText('by tenant is not built yet')).toBeTruthy();
    expect(asked(calls)).toHaveLength(2);

    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(asked(calls)).toHaveLength(4));
    expect(await screen.findByText('by tenant is not built yet')).toBeTruthy();
  });

  it('says when the window has no calls', async () => {
    renderWithApp({ routes: [route(() => [])], hash: '#/analytics' });
    expect(await screen.findByText('No calls in this window')).toBeTruthy();
    expect(screen.getByText('Calls made through bobr show up here within a minute.')).toBeTruthy();
    expect(screen.queryByRole('img', { name: /^Cost by operation/ })).toBeNull();
  });

  it('says when a filter matches nothing, and clears it', async () => {
    const { calls, user } = renderWithApp({ routes: [route(() => [])], hash: '#/analytics?where=vendor%3Afake-z' });
    expect(await screen.findByText('No calls match these filters')).toBeTruthy();
    expect(screen.queryByText('No calls in this window')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.hash).toBe('#/analytics'));
    await waitFor(() => expect(asked(calls)).toHaveLength(4));
    for (const s of asked(calls).slice(2)) expect(s.where).toBeUndefined();
    expect(await screen.findByText('No calls in this window')).toBeTruthy();
  });

  it('refreshes an empty window over a window that ends now', async () => {
    const { calls, user } = renderWithApp({ routes: [route(() => [])], hash: '#/analytics' });
    await screen.findByText('No calls in this window');
    expect(asked(calls)).toHaveLength(2);

    // Within the same hour the window holds, and both queries are sent again.
    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => expect(asked(calls)).toHaveLength(4));
    expect(asked(calls).slice(2).map((s) => s.until)).toEqual(['2026-11-24T11:00:00Z', '2026-11-24T11:00:00Z']);

    // An hour on, the window moves with the clock.
    vi.setSystemTime(new Date('2026-11-24T11:05:00Z'));
    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => expect(asked(calls)).toHaveLength(6));
    expect(asked(calls).slice(4).map((s) => s.until)).toEqual(['2026-11-24T12:00:00Z', '2026-11-24T12:00:00Z']);
  });

  it('keeps the window on a re-render', async () => {
    const { calls, user } = renderWithApp({ routes: [route(tenRows)], hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    expect(asked(calls)).toHaveLength(2);

    // Selecting a row re-renders the page an hour later: the window stays, so nothing is sent.
    vi.setSystemTime(new Date('2026-11-24T11:05:00Z'));
    await user.click(screen.getByRole('button', { name: 'k3' }));
    await user.click(screen.getByRole('button', { name: 'k3' }));
    expect(asked(calls)).toHaveLength(2);
  });

  it('shows a quiet placeholder until the first answer', async () => {
    let release = () => {};
    const gate = new Promise<void>((r) => (release = r));
    const slow: FixtureRoute = {
      ...route(tenRows),
      reply: async (req, m) => {
        await gate;
        return route(tenRows).reply(req, m);
      },
    };
    renderWithApp({ routes: [slow], hash: '#/analytics' });
    const wait = await screen.findByLabelText('Loading');
    expect(wait.getAttribute('aria-busy')).toBe('true');
    expect(wait.classList.contains('an-wait')).toBe(true);
    expect(screen.queryByRole('table')).toBeNull();

    release();
    expect(await screen.findByRole('img', { name: /^Cost by operation/ })).toBeTruthy();
    expect(screen.queryByLabelText('Loading')).toBeNull();
  });

  it('draws the chart 236 px high, and 190 px under 520 px wide', async () => {
    let width = 720;
    // jsdom has no ResizeObserver: this one reports the plot's width as soon as it observes it.
    class Sized {
      cb: ResizeObserverCallback;
      constructor(cb: ResizeObserverCallback) {
        this.cb = cb;
      }
      observe() {
        this.cb([{ contentRect: { width } } as ResizeObserverEntry], this as unknown as ResizeObserver);
      }
      unobserve() {}
      disconnect() {}
    }
    vi.stubGlobal('ResizeObserver', Sized);
    try {
      renderWithApp({ routes: [route(tenRows)], hash: '#/analytics' });
      const wide = await screen.findByRole('img', { name: /^Cost by operation/ });
      expect(wide.getAttribute('width')).toBe('720');
      expect(wide.getAttribute('height')).toBe('236');

      cleanup();
      width = 400;
      renderWithApp({ routes: [route(tenRows)], hash: '#/analytics' });
      const narrow = await screen.findByRole('img', { name: /^Cost by operation/ });
      expect(narrow.getAttribute('width')).toBe('400');
      expect(narrow.getAttribute('height')).toBe('190');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('asks for days over 7 days', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });

    await user.click(screen.getByRole('button', { name: '7 days' }));
    await waitFor(() => expect(window.location.hash).toBe('#/analytics?range=7d'));
    expect(await screen.findByRole('img', { name: 'Cost by operation, last 7 days' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '7 days' }).getAttribute('aria-pressed')).toBe('true');

    const week = asked(calls).filter((s) => s.until === '2026-11-25T00:00:00Z');
    expect(week).toHaveLength(2);
    for (const s of week) expect(hours(s)).toBe(168);
    expect(week.find((s) => s.interval)?.interval).toBe('day');
  });

  it('draws the open last bucket dashed, so today so far is no drop', async () => {
    // The fixtures add up two 7-day answers hour by hour; the load settles inside act, so a slow
    // runner cannot run out a findBy's 1 s first.
    await renderSettled({ routes: fixtures, hash: '#/analytics?range=7d&by=model' });
    const chart = screen.getByRole('img', { name: 'Cost by model, last 7 days' });
    const points = (el: Element) => el.getAttribute('d')!.split(/[ML]/).filter(Boolean);
    const count = (el: Element) => points(el).length;
    const solid = [...chart.querySelectorAll('path[data-series]')];
    const open = [...chart.querySelectorAll('path[data-open]')];
    expect(solid.length).toBeGreaterThan(0);
    expect(open.map((l) => l.getAttribute('data-open'))).toEqual(solid.map((l) => l.getAttribute('data-series')));
    // Six whole days solid, then a dashed segment from yesterday to today.
    for (const l of solid) expect(count(l)).toBe(6);
    for (const l of open) {
      expect(count(l)).toBe(2);
      expect(l.classList.contains('ch-open')).toBe(true);
    }
    expect(points(open[0])[0]).toBe(points(solid[0])[5]);
  });

  it('draws a range that ended solid to its end', async () => {
    renderWithApp({ routes: fixtures, hash: '#/analytics?by=model&since=2026-11-17T00%3A00%3A00Z&until=2026-11-24T00%3A00%3A00Z' });
    const chart = await screen.findByRole('img', { name: /^Cost by model/ });
    expect(chart.querySelectorAll('path[data-series]').length).toBeGreaterThan(0);
    expect(chart.querySelectorAll('path[data-open]')).toHaveLength(0);
    for (const l of chart.querySelectorAll('path[data-series]')) expect(l.getAttribute('d')!.match(/[ML]/g)).toHaveLength(7);
  });

  it('labels each day bucket with its UTC date west of UTC', async () => {
    const tz = process.env.TZ;
    process.env.TZ = 'America/Los_Angeles';
    try {
      const { user } = renderWithApp({ routes: fixtures, hash: '#/analytics?range=7d' });
      const chart = await screen.findByRole('img', { name: 'Cost by operation, last 7 days' });

      // The buckets start at UTC midnight, Nov 18 to Nov 24, which is the evening before in Los Angeles.
      const ticks = [...chart.querySelectorAll('text.ch-x')].map((t) => t.textContent);
      expect(ticks[0]).toBe('Nov 18');
      expect(ticks[ticks.length - 1]).toBe('Nov 24');

      // jsdom lays nothing out: give the plot 10 px per day from x 0, so x 60 is the last bucket.
      const plot = chart.querySelector('rect')!;
      plot.getBoundingClientRect = () => ({ left: 0, width: 60, top: 0, height: 236, right: 60, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
      await user.pointer({ target: plot, coords: { clientX: 60 } });
      expect(document.querySelector('.ch-tip.on .d')!.textContent).toBe('Nov 24, so far'); // today, still open
    } finally {
      if (tz === undefined) delete process.env.TZ;
      else process.env.TZ = tz;
    }
  });
});

const ME = 'ana@example.com';
const AT = '2026-11-20T09:00:00Z';
function sv(name: string, owner: string, query: QuerySpec, page: SavedView['page'] = 'analytics'): SavedView {
  return { project: 'demo', name, owner, page, query, updated_at: AT, updated_by: owner || 'bobr' };
}
const VIEWS: SavedView[] = [
  sv('cost-by-operation', '', { measures: ['cost_usd'], by: ['operation'] }),
  sv('errors-by-vendor', '', { measures: ['errors'], by: ['vendor'] }),
  sv('team-weekly', '', { measures: ['calls'], by: ['model'], window: '7d' }),
  sv('my-week', ME, { measures: ['cost_usd'], by: ['vendor'], window: '7d' }),
  sv('other-page', ME, { measures: ['calls'], by: ['vendor'] }, 'calls'),
];
function viewsRoute(views: SavedView[] = VIEWS): FixtureRoute {
  return { method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views } }) };
}
const readUser: FixtureRoute = {
  method: 'GET',
  path: '/admin/v1/me',
  reply: () => ({ body: { project: 'demo', name: 'rui@example.com', kind: 'user', role: 'read' } }),
};

// VENDORS answers two vendors: fake-a 6 and fake-b 3, both in the 09:00 bucket.
function vendorRows(spec: QuerySpec): QueryRow[] {
  const rows = [{ keys: ['fake-a'], values: [6] }, { keys: ['fake-b'], values: [3] }];
  return spec.interval ? rows.map((r) => ({ ...r, keys: [...r.keys, '2026-11-24T09:00:00Z'] })) : rows;
}

// drilled reads the call list address the page went to.
function drilled(): { q: string | null; since: string | null; until: string | null } {
  expect(window.location.hash.startsWith('#/calls?')).toBe(true);
  const q = new URLSearchParams(window.location.hash.slice('#/calls?'.length));
  return { q: q.get('q'), since: q.get('since'), until: q.get('until') };
}

function cells(row: HTMLElement): string[] {
  return [...row.querySelectorAll('td')].map((td) => td.textContent ?? '');
}

describe('analytics, task 20', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-24T10:20:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('opens on cost by operation', async () => {
    // The views button draws before the page sends its queries; reading calls once the load settles
    // does not race the effect that sends them.
    const { calls } = await renderSettled({ routes: [route(tenRows), viewsRoute([])], hash: '#/analytics' });
    expect(screen.getByRole('button', { name: 'Cost by operation' })).toBeTruthy();
    const first = asked(calls)[0];
    expect(first.measures).toEqual(['cost_usd']);
    expect(first.by).toEqual(['operation']);
    expect(first.where).toBeUndefined();
    expect(first.saved).toBeUndefined();
    expect(hours(first)).toBe(24);
    await waitFor(() => expect(calls.some((c) => c.method === 'GET' && c.path === '/admin/v1/views')).toBe(true));
  });

  it('names the views button after a matching view in its words', async () => {
    const views = [sv('support_spend-daily', '', { measures: ['cost_usd'], by: ['operation'], where: 'vendor:fake-a' })];
    renderWithApp({ routes: [route(tenRows), viewsRoute(views)], hash: '#/analytics?where=vendor%3Afake-a' });
    expect(await screen.findByRole('button', { name: 'Support spend daily' })).toBeTruthy();
  });

  it('sends the filter text and shows the echoed chips', async () => {
    const { calls, user } = renderWithApp({ routes: [route(tenRows), viewsRoute()], hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    expect(screen.queryByRole('list', { name: 'Filters' })).toBeNull();

    const field = screen.getByRole('textbox', { name: 'Filter' });
    await user.type(field, 'vendor:fake-a -status:ok');
    expect(asked(calls)).toHaveLength(2); // nothing is sent while typing
    await user.keyboard('{Enter}');

    await waitFor(() => expect(asked(calls)).toHaveLength(4));
    for (const s of asked(calls).slice(2)) expect(s.where).toBe('vendor:fake-a -status:ok');
    expect(window.location.hash).toBe('#/analytics?where=vendor%3Afake-a+-status%3Aok');
    const chips = await screen.findByRole('list', { name: 'Filters' });
    expect(within(chips).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['vendor:fake-a', '-status:ok']);
    expect(within(chips).getByRole('button', { name: 'Remove -status:ok' })).toBeTruthy();

    // Blur with the same text sends nothing more.
    await user.click(document.body);
    expect(asked(calls)).toHaveLength(4);
  });

  it('applies the filter on blur', async () => {
    const { calls, user } = renderWithApp({ routes: [route(tenRows), viewsRoute()], hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    await user.type(screen.getByRole('textbox', { name: 'Filter' }), 'op:support.*');
    await user.click(document.body);
    await waitFor(() => expect(asked(calls)).toHaveLength(4));
    expect(asked(calls)[3].where).toBe('op:support.*');
    const chips = await screen.findByRole('list', { name: 'Filters' });
    expect(chips.textContent).toBe('operation:support.*'); // the server's reading, not the text
    expect((screen.getByRole('textbox', { name: 'Filter' }) as HTMLInputElement).value).toBe('op:support.*');
  });

  it('removing a chip rewrites where', async () => {
    const { calls, user } = renderWithApp({ routes: [route(tenRows), viewsRoute()], hash: '#/analytics?where=vendor%3Afake-a+-status%3Aok' });
    const chips = await screen.findByRole('list', { name: 'Filters' });
    await user.click(within(chips).getByRole('button', { name: 'Remove vendor:fake-a' }));

    await waitFor(() => expect(asked(calls)).toHaveLength(4));
    expect(asked(calls)[3].where).toBe('-status:ok');
    expect(window.location.hash).toBe('#/analytics?where=-status%3Aok');
    expect((screen.getByRole('textbox', { name: 'Filter' }) as HTMLInputElement).value).toBe('-status:ok');
    await waitFor(() => expect(within(screen.getByRole('list', { name: 'Filters' })).getAllByRole('listitem')).toHaveLength(1));

    await user.click(screen.getByRole('button', { name: 'Remove -status:ok' }));
    await waitFor(() => expect(asked(calls)).toHaveLength(6));
    expect(asked(calls)[5].where).toBeUndefined();
    expect(window.location.hash).toBe('#/analytics');
  });

  it('a 400 keeps the chart and shows the message', async () => {
    const { calls, user } = renderWithApp({ routes: [route(tenRows), viewsRoute()], hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    await user.type(screen.getByRole('textbox', { name: 'Filter' }), 'nope:1{Enter}');

    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toMatch(/^unknown key nope; the keys are /);
    expect(asked(calls).slice(2).map((s) => s.where)).toEqual(['nope:1', 'nope:1']);
    expect(screen.getByRole('img', { name: /^Cost by operation/ })).toBeTruthy();
    expect(pageRows()).toHaveLength(11);
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect((screen.getByRole('textbox', { name: 'Filter' }) as HTMLInputElement).value).toBe('nope:1');
  });

  it('compare adds previous and change', async () => {
    const compared: FixtureRoute = route((spec) => tenRows(spec).map((r) => {
      if (!spec.compare) return r;
      const k = r.keys[0];
      const previous = k === 'k1' ? (r.values[0] ?? 0) * (2 / 3) : k === 'k2' ? 0 : r.values[0]!;
      return { ...r, previous: [previous], delta: [r.values[0]! - previous] };
    }));
    const { calls, user } = renderWithApp({ routes: [compared, viewsRoute()], hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    expect(screen.queryByRole('columnheader', { name: 'Previous' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Order' })).toBeNull();

    await user.click(within(screen.getByRole('group', { name: 'Compare' })).getByRole('button', { name: 'Previous' }));
    await waitFor(() => expect(asked(calls)).toHaveLength(4));
    for (const s of asked(calls).slice(2)) {
      expect(s.compare).toBe('previous');
      expect(s.order).toBe('-cost_usd');
    }
    expect(window.location.hash).toBe('#/analytics?compare=previous');
    expect(await screen.findByRole('columnheader', { name: 'Previous' })).toBeTruthy();
    expect(within(pageTable()).getAllByRole('columnheader').map((th) => th.textContent)).toEqual(['Operation', 'Cost', 'Previous', 'Change', 'Share']);
    const rows = pageRows().slice(1);
    expect(cells(rows[0])).toEqual(['k1', '$900.00', '$600.00', '+50.0%', '18%']);
    expect(cells(rows[1])).toEqual(['k2', '$800.00', '$0.00', 'new', '16%']); // no earlier value: new, never a dollar change
    expect(cells(rows[2])).toEqual(['k3', '$700.00', '$700.00', '0.0%', '14%']);

    await user.click(within(screen.getByRole('group', { name: 'Order' })).getByRole('button', { name: 'Change' }));
    // Only the table follows the order: the chart's series still takes the top keys by value, the same
    // query as before, so only the table is asked again.
    await waitFor(() => expect(asked(calls)).toHaveLength(5));
    expect(asked(calls)[4]).toMatchObject({ compare: 'previous', order: 'delta:cost_usd' });
    expect(asked(calls)[4].interval).toBeUndefined();
    expect(window.location.hash).toBe('#/analytics?compare=previous&order=change');

    await user.click(within(screen.getByRole('group', { name: 'Compare' })).getByRole('button', { name: 'Last week' }));
    await waitFor(() => expect(asked(calls)).toHaveLength(7));
    const byQuery = (sent: ReturnType<typeof asked>) => sent.map((s) => [s.interval ?? 'table', s.compare, s.order]).sort();
    expect(byQuery(asked(calls).slice(5))).toEqual([['hour', 'week', '-cost_usd'], ['table', 'week', 'delta:cost_usd']]);

    // Off drops the order back to Value.
    await user.click(within(screen.getByRole('group', { name: 'Compare' })).getByRole('button', { name: 'Off' }));
    await waitFor(() => expect(asked(calls)).toHaveLength(9));
    for (const s of asked(calls).slice(7)) {
      expect(s.compare).toBeUndefined();
      expect(s.order).toBeUndefined();
    }
    expect(window.location.hash).toBe('#/analytics');
    await waitFor(() => expect(screen.queryByRole('columnheader', { name: 'Previous' })).toBeNull());
    await user.click(within(screen.getByRole('group', { name: 'Compare' })).getByRole('button', { name: 'Previous' }));
    await waitFor(() => expect(within(screen.getByRole('group', { name: 'Order' })).getByRole('button', { name: 'Value' }).getAttribute('aria-pressed')).toBe('true'));
  });

  it('reads where, compare and order back from the address', async () => {
    const { calls } = renderWithApp({ routes: [route(tenRows), viewsRoute()], hash: '#/analytics?where=vendor%3Afake-a&compare=week&order=change' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    expect((screen.getByRole('textbox', { name: 'Filter' }) as HTMLInputElement).value).toBe('vendor:fake-a');
    expect(within(screen.getByRole('group', { name: 'Compare' })).getByRole('button', { name: 'Last week' }).getAttribute('aria-pressed')).toBe('true');
    expect(within(screen.getByRole('group', { name: 'Order' })).getByRole('button', { name: 'Change' }).getAttribute('aria-pressed')).toBe('true');
    expect(asked(calls).find((s) => !s.interval)).toMatchObject({ where: 'vendor:fake-a', compare: 'week', order: 'delta:cost_usd' });
    expect(asked(calls).find((s) => s.interval)).toMatchObject({ where: 'vendor:fake-a', compare: 'week', order: '-cost_usd' });
  });

  it('share only for additive measures', async () => {
    const ratio = route(
      (spec) => (spec.interval ? [] : [{ keys: ['fake-a'], values: [0.075] }, { keys: ['fake-b'], values: [0.02] }]),
      (spec) => [{ name: 'vendor', kind: 'key' }, { name: spec.measures![0], kind: 'measure', unit: 'ratio', additive: false }],
    );
    renderWithApp({ routes: [ratio, viewsRoute()], hash: '#/analytics?measure=error_rate&by=vendor' });
    expect(await screen.findByRole('columnheader', { name: 'Error rate' })).toBeTruthy();
    const rows = pageRows().slice(1);
    expect(cells(rows[0])).toEqual(['fake-a', '7.5%', '']);
    expect(cells(rows[1])).toEqual(['fake-b', '2.0%', '']);
  });

  it('formats a duration measure in ms and s', async () => {
    const ms = route(
      (spec) => (spec.interval ? [] : [{ keys: ['large-1'], values: [3420] }, { keys: ['small-1'], values: [480] }]),
      () => [{ name: 'model', kind: 'key' }, { name: 'latency_p95_ms', kind: 'measure', unit: 'ms', additive: false }],
    );
    renderWithApp({ routes: [ms, viewsRoute()], hash: '#/analytics?measure=latency_p95_ms&by=model' });
    expect(await screen.findByRole('button', { name: 'Latency p95 by model' })).toBeTruthy();
    await screen.findByRole('columnheader', { name: 'Latency p95' });
    expect(pageRows().slice(1).map(cells)).toEqual([['large-1', '3.4 s', ''], ['small-1', '480 ms', '']]);
  });

  it('View calls drills to the call list', async () => {
    const { user } = renderWithApp({ routes: [route(vendorRows), viewsRoute()], hash: '#/analytics?measure=errors&by=vendor&where=operation%3Asupport.*' });
    await screen.findByRole('img', { name: /^Errors by vendor/ });
    const table = pageTable();
    expect(within(table).queryByRole('button', { name: 'View calls' })).toBeNull();

    await user.click(within(table).getByRole('button', { name: 'fake-a' }));
    await user.click(within(table).getByRole('button', { name: 'View calls' }));
    expect(drilled()).toEqual({ q: 'operation:support.* vendor:fake-a -status:ok', since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z' });
  });

  it('a chart point narrows the window', async () => {
    const { user } = renderWithApp({ routes: [route(tenRows), viewsRoute()], hash: '#/analytics' });
    const plot = (await screen.findByRole('img', { name: /^Cost by operation/ })).querySelector('rect')!;
    // jsdom lays nothing out: 10 px per hour from x 0, so x 220 is 2026-11-24T09:00Z; y 0 is the top line there, k1.
    plot.getBoundingClientRect = () => ({ left: 0, width: 230, top: 0, height: 236, right: 230, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ keys: '[MouseLeft]', target: plot, coords: { clientX: 220, clientY: 0 } });
    expect(drilled()).toEqual({ q: 'operation:k1', since: '2026-11-24T09:00:00Z', until: '2026-11-24T10:00:00Z' });
  });

  it('a chart point drills into the selected series', async () => {
    const { user } = renderWithApp({ routes: [route(tenRows), viewsRoute()], hash: '#/analytics?measure=errors' });
    const chart = await screen.findByRole('img', { name: /^Errors by operation/ });
    await user.click(within(pageTable()).getByRole('button', { name: 'Others' }));
    const plot = chart.querySelector('rect')!;
    plot.getBoundingClientRect = () => ({ left: 0, width: 230, top: 0, height: 236, right: 230, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ keys: '[MouseLeft]', target: plot, coords: { clientX: 210, clientY: 0 } });
    expect(drilled()).toEqual({ q: '-status:ok', since: '2026-11-24T08:00:00Z', until: '2026-11-24T09:00:00Z' });
  });

  it('the list holds the rows', async () => {
    const { user } = renderWithApp({ routes: [route(vendorRows), viewsRoute()], hash: '#/analytics?measure=errors&by=vendor&compare=previous' });
    await screen.findByRole('img', { name: /^Errors by vendor/ });
    const list = screen.getByRole('list', { name: 'Rows' });
    const items = within(list).getAllByRole('listitem');
    expect(items.map((li) => li.querySelector('.an-k')!.textContent)).toEqual(['fake-a', 'fake-b']);
    expect(items[0].querySelector('.an-v')!.textContent).toBe('6');
    expect(items[0].querySelector('.an-c')).toBeTruthy();
    expect(within(list).queryByRole('button', { name: 'View calls' })).toBeNull();

    await user.click(within(items[1]).getByRole('button', { pressed: false }));
    expect(within(items[1]).getAllByRole('button')[0].getAttribute('aria-pressed')).toBe('true');
    expect(pageRows()[2].getAttribute('aria-selected')).toBe('true'); // the table follows
    await user.click(within(items[1]).getByRole('button', { name: 'View calls' }));
    expect(drilled()).toEqual({ q: 'vendor:fake-b -status:ok', since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z' });
  });

  it('lists presets and yours', async () => {
    const { user } = renderWithApp({ routes: [route(tenRows), viewsRoute()], hash: '#/analytics' });
    await user.click(await screen.findByRole('button', { name: 'Cost by operation' }));
    const menu = screen.getByRole('dialog', { name: 'Views' });
    const shared = within(menu).getByRole('region', { name: 'Presets and shared' });
    const yours = within(menu).getByRole('region', { name: 'Yours' });
    const names = (el: HTMLElement) => [...el.querySelectorAll('.an-view')].map((b) => b.textContent);
    expect(names(shared)).toEqual(['Cost by operation', 'Errors by vendor', 'Team weekly']);
    expect(names(yours)).toEqual(['My week']); // other-page opens the call list, so it is not here
    expect(within(yours).getByRole('button', { name: 'Delete my-week' })).toBeTruthy();
    expect(within(shared).getByRole('button', { name: 'Delete team-weekly' })).toBeTruthy(); // an admin
    // The server refuses to delete a preset, so no one gets the button.
    expect(within(shared).queryByRole('button', { name: 'Delete cost-by-operation' })).toBeNull();
    expect(within(shared).queryByRole('button', { name: 'Delete errors-by-vendor' })).toBeNull();
    // Delete is a trash can, not the x of Close.
    const close = within(menu).getByRole('button', { name: 'Close' }).querySelector('svg')!.innerHTML;
    expect(within(yours).getByRole('button', { name: 'Delete my-week' }).querySelector('svg')!.innerHTML).not.toBe(close);

    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'Views' })).toBeNull();
  });

  it('picking a view sends saved and sets view', async () => {
    const { calls, user } = renderWithApp({ routes: [route(vendorRows), viewsRoute()], hash: '#/analytics?where=op%3Ax&compare=previous' });
    await user.click(await screen.findByRole('button', { name: 'Cost by operation' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Views' })).getByRole('button', { name: 'Errors by vendor' }));

    await waitFor(() => expect(window.location.hash).toBe('#/analytics?measure=errors&by=vendor&view=errors-by-vendor'));
    expect(screen.queryByRole('dialog', { name: 'Views' })).toBeNull();
    expect(await screen.findByRole('button', { name: 'Errors by vendor' })).toBeTruthy();
    await waitFor(() => expect(asked(calls).filter((s) => s.saved)).toHaveLength(2));
    for (const s of asked(calls).filter((x) => x.saved)) {
      expect(s.saved).toBe('errors-by-vendor');
      expect(s.measures).toBeUndefined();
      expect(s.where).toBeUndefined();
      expect([s.since, s.until]).toEqual(['2026-11-23T11:00:00Z', '2026-11-24T11:00:00Z']); // the page's 24 hours
    }
    expect((screen.getByRole('textbox', { name: 'Filter' }) as HTMLInputElement).value).toBe('');

    // The range is sent beside saved; a picker closes the view and sends the whole query.
    await user.click(screen.getByRole('button', { name: '7 days' }));
    await waitFor(() => expect(window.location.hash).toBe('#/analytics?measure=errors&by=vendor&range=7d&view=errors-by-vendor'));
    await waitFor(() => expect(asked(calls).filter((s) => s.saved && hours(s) === 168)).toHaveLength(2));
    const before = asked(calls).length;
    await user.selectOptions(screen.getByRole('combobox', { name: 'Measure' }), 'Calls');
    await waitFor(() => expect(window.location.hash).toBe('#/analytics?measure=calls&by=vendor&range=7d'));
    await waitFor(() => expect(asked(calls).length).toBe(before + 2));
    for (const s of asked(calls).slice(before)) {
      expect(s.saved).toBeUndefined();
      expect(s.measures).toEqual(['calls']);
      expect(s.by).toEqual(['vendor']);
    }
  });

  it('picking a view takes its range', async () => {
    const { calls, user } = renderWithApp({ routes: [route(vendorRows), viewsRoute()], hash: '#/analytics' });
    await user.click(await screen.findByRole('button', { name: 'Cost by operation' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Views' })).getByRole('button', { name: 'My week' }));

    await waitFor(() => expect(window.location.hash).toBe('#/analytics?by=vendor&range=7d&view=my-week'));
    await waitFor(() => expect(screen.getByRole('button', { name: '7 days' }).getAttribute('aria-pressed')).toBe('true'));
    await waitFor(() => expect(asked(calls).filter((s) => s.saved === 'my-week')).toHaveLength(2));
    for (const s of asked(calls).filter((x) => x.saved)) expect(hours(s)).toBe(168);
    expect(await screen.findByRole('button', { name: 'My week' })).toBeTruthy();
  });

  it('shows a window the switch has no button for', async () => {
    const views = [sv('last-90-min', ME, { measures: ['calls'], by: ['vendor'], window: '90m' })];
    const { calls, user } = renderWithApp({ routes: [route(vendorRows), viewsRoute(views)], hash: '#/analytics' });
    await user.click(await screen.findByRole('button', { name: 'Cost by operation' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Views' })).getByRole('button', { name: 'Last 90 min' }));
    expect(await screen.findByText('last 90 minutes')).toBeTruthy();
    const time = screen.getByRole('group', { name: 'Time range' });
    expect(within(time).queryByRole('button', { pressed: true })).toBeNull();
    await waitFor(() => expect(asked(calls).filter((s) => s.saved)).toHaveLength(2));
    // 90 minutes is no whole number of hours: the window ends now, not at the next hour.
    for (const s of asked(calls).filter((x) => x.saved)) expect([s.since, s.until]).toEqual(['2026-11-24T08:50:00Z', '2026-11-24T10:20:00Z']);
  });

  it('opens a view with an interval as a plain query', async () => {
    const views = [sv('hourly-calls', ME, { measures: ['calls'], by: ['vendor'], interval: 'hour' })];
    const { calls, user } = renderWithApp({ routes: [route(vendorRows), viewsRoute(views)], hash: '#/analytics' });
    await user.click(await screen.findByRole('button', { name: 'Cost by operation' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Views' })).getByRole('button', { name: 'Hourly calls' }));

    await waitFor(() => expect(window.location.hash).toBe('#/analytics?measure=calls&by=vendor'));
    await waitFor(() => expect(asked(calls)).toHaveLength(4));
    const sent = asked(calls).slice(2);
    for (const s of sent) {
      expect(s.saved).toBeUndefined();
      expect([s.measures, s.by]).toEqual([['calls'], ['vendor']]);
    }
    expect(sent.map((s) => s.interval)).toEqual(['hour', undefined]); // the table is not split by time
    expect(await screen.findByRole('button', { name: 'Hourly calls' })).toBeTruthy();
  });

  it('a view of yours named as a shared one does not open in its place', async () => {
    const views = [...VIEWS, sv('cost-by-operation', ME, { measures: ['errors'], by: ['vendor'] })];
    const { calls, user } = renderWithApp({ routes: [route(vendorRows), viewsRoute(views)], hash: '#/analytics?by=model' });
    await user.click(await screen.findByRole('button', { name: 'Cost by model' }));
    const shared = within(screen.getByRole('dialog', { name: 'Views' })).getByRole('region', { name: 'Presets and shared' });
    await user.click(within(shared).getByRole('button', { name: 'Cost by operation' }));

    // The server would run yours for {saved: "cost-by-operation"}: the preset opens as its query.
    await waitFor(() => expect(window.location.hash).toBe('#/analytics'));
    await waitFor(() => expect(asked(calls)).toHaveLength(4));
    for (const s of asked(calls).slice(2)) {
      expect(s.saved).toBeUndefined();
      expect([s.measures, s.by]).toEqual([['cost_usd'], ['operation']]);
    }

    await user.click(screen.getByRole('button', { name: 'Cost by operation' }));
    const yours = within(screen.getByRole('dialog', { name: 'Views' })).getByRole('region', { name: 'Yours' });
    await user.click(within(yours).getByRole('button', { name: 'Cost by operation' }));
    await waitFor(() => expect(window.location.hash).toBe('#/analytics?measure=errors&by=vendor&view=cost-by-operation'));
    await waitFor(() => expect(asked(calls).filter((s) => s.saved === 'cost-by-operation')).toHaveLength(2));
  });

  it('an address that names a view shows what the view runs', async () => {
    const { calls } = renderWithApp({ routes: [route(vendorRows), viewsRoute()], hash: '#/analytics?view=errors-by-vendor' });
    await waitFor(() => expect(window.location.hash).toBe('#/analytics?measure=errors&by=vendor&view=errors-by-vendor'));
    expect(await screen.findByRole('button', { name: 'Errors by vendor' })).toBeTruthy();
    expect(await screen.findByRole('columnheader', { name: 'Errors' })).toBeTruthy();
    expect((screen.getByRole('combobox', { name: 'Measure' }) as HTMLSelectElement).value).toBe('errors');
    expect(asked(calls).every((s) => s.saved === 'errors-by-vendor')).toBe(true);
  });

  it('an address that names no view drops it', async () => {
    renderWithApp({ routes: [route(vendorRows), viewsRoute()], hash: '#/analytics?by=model&view=nope' });
    await waitFor(() => expect(window.location.hash).toBe('#/analytics?by=model'));
    expect(await screen.findByRole('button', { name: 'Cost by model' })).toBeTruthy();
  });

  it('warns when a name hides a view of the other group', async () => {
    const { user } = renderWithApp({ routes: [route(tenRows), viewsRoute()], hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const form = screen.getByRole('dialog', { name: 'Save view' });
    const name = within(form).getByRole('textbox', { name: 'Name' });
    const shared = within(form).getByRole('checkbox', { name: 'Shared' });
    const HIDES_SHARED = 'A shared view is named errors-by-vendor: yours will open in its place for you.';
    const HIDDEN = 'A view of yours is named my-week: it will open in place of this one for you.';

    await user.type(name, 'errors-by-vendor');
    expect(within(form).getByText(HIDES_SHARED)).toBeTruthy();
    await user.click(shared); // the same group: Replace asks instead
    expect(within(form).queryByText(HIDES_SHARED)).toBeNull();

    await user.clear(name);
    await user.type(name, 'my-week');
    expect(within(form).getByText(HIDDEN)).toBeTruthy();
    await user.click(shared);
    expect(within(form).queryByText(HIDDEN)).toBeNull();
    await user.clear(name);
    await user.type(name, 'fresh-name');
    expect(form.querySelector('.field-hint')).toBeNull();
  });

  it('removing a chip with filter text not yet applied sends once', async () => {
    const { calls, user } = renderWithApp({ routes: [route(tenRows), viewsRoute()], hash: '#/analytics?where=vendor%3Afake-a+-status%3Aok' });
    const chips = await screen.findByRole('list', { name: 'Filters' });
    const field = screen.getByRole('textbox', { name: 'Filter' });
    await user.type(field, ' op:x');
    // A press and its release are apart in a browser: the press must not blur the field and apply its text.
    const remove = within(chips).getByRole('button', { name: 'Remove vendor:fake-a' });
    await user.pointer({ keys: '[MouseLeft>]', target: remove });
    expect(document.activeElement).toBe(field);
    expect(window.location.hash).toBe('#/analytics?where=vendor%3Afake-a+-status%3Aok');
    await user.pointer({ keys: '[/MouseLeft]', target: remove });

    await waitFor(() => expect(window.location.hash).toBe('#/analytics?where=-status%3Aok'));
    await waitFor(() => expect(asked(calls)).toHaveLength(4));
    expect(asked(calls).map((s) => s.where)).toEqual(['vendor:fake-a -status:ok', 'vendor:fake-a -status:ok', '-status:ok', '-status:ok']);
  });

  it('saves a personal view', async () => {
    let views = VIEWS;
    const put: FixtureRoute = {
      method: 'PUT',
      path: /^\/admin\/v1\/views\/([^/?]+)$/,
      reply: (req, m) => {
        views = [...views, sv(m![1], ME, (JSON.parse(req.body!) as { query: QuerySpec }).query)];
        return { body: {} };
      },
    };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views } }) };
    const { calls, user } = renderWithApp({ routes: [route(tenRows), list, put], hash: '#/analytics?where=vendor%3Afake-a' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    await user.click(screen.getByRole('button', { name: '7 days' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const form = screen.getByRole('dialog', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'my-costs');
    await user.click(within(form).getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
    const sent = calls.filter((c) => c.method === 'PUT');
    expect(sent).toHaveLength(1);
    expect(sent[0].path).toBe('/admin/v1/views/my-costs');
    expect(JSON.parse(sent[0].body!)).toEqual({ page: 'analytics', query: { measures: ['cost_usd'], by: ['operation'], where: 'vendor:fake-a', window: '7d' } });
    await waitFor(() => expect(window.location.hash).toBe('#/analytics?range=7d&where=vendor%3Afake-a&view=my-costs'));
    expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/views')).toHaveLength(2); // the menu reloads
    expect(screen.queryByRole('dialog', { name: 'Save view' })).toBeNull();
  });

  it('saves a fixed range with since and until', async () => {
    const put: FixtureRoute = { method: 'PUT', path: /^\/admin\/v1\/views\//, reply: () => ({ body: {} }) };
    const { calls, user } = renderWithApp({ routes: [route(tenRows), viewsRoute(), put], hash: '#/analytics?since=2026-11-01T00:00:00Z&until=2026-11-11T00:00:00Z' });
    // The range reads in local dates: "Nov 1 - Nov 11" in UTC, "Oct 31 - Nov 10" west of it.
    const range = `${dateShort('2026-11-01T00:00:00Z')} - ${dateShort('2026-11-11T00:00:00Z')}`;
    await screen.findByRole('img', { name: `Cost by operation, ${range}` });
    expect(screen.getByText(range)).toBeTruthy();
    expect(asked(calls)[0]).toMatchObject({ since: '2026-11-01T00:00:00Z', until: '2026-11-11T00:00:00Z' });
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const form = screen.getByRole('dialog', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'early-november{Enter}');
    await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
    expect(JSON.parse(calls.find((c) => c.method === 'PUT')!.body!).query)
      .toEqual({ measures: ['cost_usd'], by: ['operation'], since: '2026-11-01T00:00:00Z', until: '2026-11-11T00:00:00Z' });
  });

  it('checks the name, and asks before replacing a view of the same name', async () => {
    const put: FixtureRoute = { method: 'PUT', path: /^\/admin\/v1\/views\//, reply: () => ({ body: {} }) };
    const { calls, user } = renderWithApp({ routes: [route(tenRows), viewsRoute(), put], hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const form = screen.getByRole('dialog', { name: 'Save view' });
    const name = within(form).getByRole('textbox', { name: 'Name' });
    await user.type(name, 'My Costs{Enter}');
    expect(within(form).getByText(/^A name is 1 to 128 characters/)).toBeTruthy();

    await user.clear(name);
    await user.type(name, 'my-week{Enter}');
    expect(within(form).getByText('Replace my-week?')).toBeTruthy();
    expect(calls.some((c) => c.method === 'PUT')).toBe(false);
    await user.click(within(form).getByRole('button', { name: 'Replace' }));
    await waitFor(() => expect(calls.filter((c) => c.method === 'PUT').map((c) => c.path)).toEqual(['/admin/v1/views/my-week']));
  });

  it('says a name is a dashboard instead of offering to replace it, and shows the refusal of a server that knows of one', async () => {
    const board: SavedView = { ...sv('team-board', ME, {}, 'dashboard'), charts: [{ title: 'Calls', type: 'line', span: 1, query: { measures: ['calls'] } }] };
    const refused = 'view late-board is a dashboard: a view of one query does not replace it; pick another name, or delete the dashboard first';
    const put: FixtureRoute = { method: 'PUT', path: /^\/admin\/v1\/views\//, reply: () => ({ status: 409, body: { error: { code: 'conflict', message: refused } } }) };
    const { calls, user } = renderWithApp({ routes: [route(tenRows), viewsRoute([...VIEWS, board, { ...board, name: 'shared-board', owner: '' }]), put], hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const form = screen.getByRole('dialog', { name: 'Save view' });
    const name = within(form).getByRole('textbox', { name: 'Name' });
    // The person's own dashboard has the name: its charts would be gone, so there is nothing to confirm.
    await user.type(name, 'team-board{Enter}');
    expect(within(form).getByText('team-board is a dashboard. Pick another name.')).toBeTruthy();
    expect(within(form).queryByText('Replace team-board?')).toBeNull();
    expect(within(form).queryByRole('button', { name: 'Replace' })).toBeNull();
    // The project's dashboard is in the way of a shared view only: a view of one's own beside it is another view.
    await user.clear(name);
    await user.type(name, 'shared-board');
    await user.click(within(form).getByRole('checkbox', { name: 'Shared' }));
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect(within(form).getByText('shared-board is a dashboard. Pick another name.')).toBeTruthy();
    expect(calls.some((c) => c.method === 'PUT')).toBe(false);
    // A dashboard made since the list was read: the server refuses, and the form shows its sentence.
    await user.clear(name);
    await user.type(name, 'late-board{Enter}');
    expect((await within(form).findByRole('alert')).textContent).toBe(refused);
    expect(calls.filter((c) => c.method === 'PUT').map((c) => c.path)).toEqual(['/admin/v1/views/late-board?shared=true']);
  });

  it('saves a shared view with shared=true, and shows a 403', async () => {
    const put: FixtureRoute = {
      method: 'PUT',
      path: /^\/admin\/v1\/views\//,
      reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'a shared view needs the change role' } } }),
    };
    const { calls, user } = renderWithApp({ routes: [route(tenRows), viewsRoute(), put], hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const form = screen.getByRole('dialog', { name: 'Save view' });
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'team-costs');
    await user.click(within(form).getByRole('checkbox', { name: 'Shared' }));
    await user.click(within(form).getByRole('button', { name: 'Save' }));
    expect((await within(form).findByRole('alert')).textContent).toBe('a shared view needs the change role');
    expect(calls.filter((c) => c.method === 'PUT').map((c) => c.path)).toEqual(['/admin/v1/views/team-costs?shared=true']);
    expect(window.location.hash).toBe('#/analytics');
  });

  it('a read user cannot save shared', async () => {
    const { user } = renderWithApp({ routes: [readUser, route(tenRows), viewsRoute(VIEWS.map((v) => ({ ...v, owner: v.owner && 'rui@example.com' })))], hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const form = screen.getByRole('dialog', { name: 'Save view' });
    expect(within(form).getByRole('textbox', { name: 'Name' })).toBeTruthy();
    expect(within(form).queryByRole('checkbox', { name: 'Shared' })).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Cost by operation' }));
    const menu = screen.getByRole('dialog', { name: 'Views' });
    expect(within(menu).queryByRole('button', { name: 'Delete team-weekly' })).toBeNull();
    expect(within(menu).getByRole('button', { name: 'Delete my-week' })).toBeTruthy();
  });

  it('delete refused shows the message', async () => {
    const del: FixtureRoute = {
      method: 'DELETE',
      path: /^\/admin\/v1\/views\//,
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'view team-weekly not found' } } }),
    };
    const confirm = vi.fn(() => true);
    vi.stubGlobal('confirm', confirm);
    try {
      const { calls, user } = renderWithApp({ routes: [route(tenRows), viewsRoute(), del], hash: '#/analytics' });
      await user.click(await screen.findByRole('button', { name: 'Cost by operation' }));
      const menu = screen.getByRole('dialog', { name: 'Views' });
      await user.click(within(menu).getByRole('button', { name: 'Delete team-weekly' }));
      expect(within(menu).getByText('Delete Team weekly?')).toBeTruthy();
      expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
      await user.click(within(menu).getByRole('button', { name: 'Delete' }));

      expect((await within(menu).findByRole('alert')).textContent).toBe('view team-weekly not found');
      expect(calls.filter((c) => c.method === 'DELETE').map((c) => c.path)).toEqual(['/admin/v1/views/team-weekly?shared=true']);
      expect(within(menu).getByRole('button', { name: 'Team weekly' })).toBeTruthy();
      expect(confirm).not.toHaveBeenCalled();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('deletes a view of yours and closes it', async () => {
    let views = VIEWS;
    const del: FixtureRoute = {
      method: 'DELETE',
      path: /^\/admin\/v1\/views\/([^/?]+)$/,
      reply: (_req, m) => {
        views = views.filter((v) => v.name !== m![1]);
        return { body: { name: m![1], deleted: true } };
      },
    };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views } }) };
    const { calls, user } = renderWithApp({ routes: [route(vendorRows), list, del], hash: '#/analytics?by=vendor&range=7d&view=my-week' });
    await user.click(await screen.findByRole('button', { name: 'My week' }));
    const menu = screen.getByRole('dialog', { name: 'Views' });
    await user.click(within(menu).getByRole('button', { name: 'Delete my-week' }));
    await user.click(within(menu).getByRole('button', { name: 'Delete' }));

    await waitFor(() => expect(within(menu).queryByRole('button', { name: 'My week' })).toBeNull());
    expect(calls.filter((c) => c.method === 'DELETE').map((c) => c.path)).toEqual(['/admin/v1/views/my-week']);
    await waitFor(() => expect(window.location.hash).toBe('#/analytics?by=vendor&range=7d'));
  });
});

describe('analytics, trace measures', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-24T10:20:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  // userRows answers two keys, user-7 0.42 and user-8 0.18, both in the 09:00 bucket; traceColumns names the trace cost's unit.
  function userRows(spec: QuerySpec): QueryRow[] {
    const rows = [{ keys: ['user-7'], values: [0.42] }, { keys: ['user-8'], values: [0.18] }];
    return spec.interval ? rows.map((r) => ({ ...r, keys: [...r.keys, '2026-11-24T09:00:00Z'] })) : rows;
  }
  const traceColumns = (spec: QuerySpec): Column[] =>
    [{ name: spec.by?.[0] ?? '', kind: 'key' }, { name: spec.measures?.[0] ?? '', kind: 'measure', unit: 'usd', additive: true }];
  const by = () => screen.getByRole('combobox', { name: 'Break down by' }) as HTMLSelectElement;

  it('a trace measure drills to the trace list', async () => {
    const { calls, user } = renderWithApp({ routes: [route(userRows, traceColumns), viewsRoute()], hash: '#/analytics' });
    await screen.findByRole('img', { name: /^Cost by operation/ });
    const measure = screen.getByRole('combobox', { name: 'Measure' }) as HTMLSelectElement;
    expect([...measure.options].slice(-24).map((o) => o.value)).toEqual(TRACE_MEASURES.map((m) => m.name));
    await user.selectOptions(measure, 'trace_cost_usd');
    await user.selectOptions(by(), 'user');
    await screen.findByRole('columnheader', { name: 'Trace cost' });
    const sent = asked(calls).at(-1)!;
    expect([sent.measures, sent.by, sent.grain]).toEqual([['trace_cost_usd'], ['user'], 'traces']);

    const table = pageTable();
    expect(within(table).getAllByRole('columnheader')[0].textContent).toBe('User');
    await user.click(within(table).getByRole('button', { name: 'user-7' }));
    await user.click(within(table).getByRole('button', { name: 'View traces' }));
    expect(window.location.hash.startsWith('#/traces?q=')).toBe(true);
    const q = new URLSearchParams(window.location.hash.slice('#/traces?'.length));
    expect([...q.keys()]).toEqual(['q', 'since', 'until']);
    expect([q.get('q'), q.get('since'), q.get('until')]).toEqual(['user:user-7', '2026-11-23T11:00:00Z', '2026-11-24T11:00:00Z']);
  });

  it('a chart point of a trace measure drills to the trace list, narrowed to its bucket', async () => {
    const { user } = renderWithApp({ routes: [route(userRows, traceColumns), viewsRoute()], hash: '#/analytics?measure=trace_cost_usd&by=user' });
    const plot = (await screen.findByRole('img', { name: /^Trace cost by user/ })).querySelector('rect')!;
    // jsdom lays nothing out: 10 px per hour from x 0, so x 220 is 2026-11-24T09:00Z; y 0 is the top line there, user-7.
    plot.getBoundingClientRect = () => ({ left: 0, width: 230, top: 0, height: 236, right: 230, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ keys: '[MouseLeft]', target: plot, coords: { clientX: 220, clientY: 0 } });
    expect(window.location.hash.startsWith('#/traces?q=')).toBe(true);
    const q = new URLSearchParams(window.location.hash.slice('#/traces?'.length));
    expect([q.get('q'), q.get('since'), q.get('until')]).toEqual(['user:user-7', '2026-11-24T09:00:00Z', '2026-11-24T10:00:00Z']);
  });

  it('a trace measure says no traces when the window has none, and keeps its unit when the answer names none', async () => {
    renderWithApp({ routes: [route(() => []), viewsRoute()], hash: '#/analytics?measure=traces&by=user' });
    expect(await screen.findByText('No traces in this window')).toBeTruthy();
    expect(screen.queryByText('No calls in this window')).toBeNull();
    cleanup();

    // userRows with no columns: trace cost is in dollars, not a count.
    renderWithApp({ routes: [route(userRows), viewsRoute()], hash: '#/analytics?measure=trace_cost_usd&by=user' });
    await screen.findByRole('img', { name: /^Trace cost by user/ });
    const rows = within(pageTable()).getAllByRole('row').slice(1);
    expect(rows.map((r) => r.querySelectorAll('td')[1].textContent)).toEqual(['$0.42', '$0.18']);
  });

  it('the by picker follows the grain', async () => {
    const { calls, user } = renderWithApp({ routes: [route(userRows), viewsRoute()], hash: '#/analytics?by=vendor_model' });
    await screen.findByRole('img', { name: /^Cost by vendor model/ });
    const measure = screen.getByRole('combobox', { name: 'Measure' });
    await user.selectOptions(measure, 'tool_error_rate');
    await waitFor(() => expect(by().value).toBe('span_name'));
    const options = [...by().options].map((o) => o.value);
    expect(options).toEqual(expect.arrayContaining(['tool', 'span_type']));
    expect(options).not.toContain('vendor');
    await waitFor(() => expect(asked(calls).at(-1)).toMatchObject({ measures: ['tool_error_rate'], by: ['span_name'], grain: 'spans' }));

    await user.selectOptions(measure, 'trace_cost_usd');
    await waitFor(() => expect(by().value).toBe('trace_name'));
    expect(new URLSearchParams(window.location.hash.split('?')[1]).get('by')).toBe('trace_name');
    await waitFor(() => expect(asked(calls).at(-1)).toMatchObject({ measures: ['trace_cost_usd'], by: ['trace_name'], grain: 'traces' }));
  });
});
