// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import type { QueryRow, QuerySpec } from './analytics';
import { fixtures } from './fixtures';

// The tests run in Node; the app's types leave Node's out, so name the one global a test reads.
declare const process: { env: Record<string, string | undefined> };

// asked is every query the page sent, its body read back.
function asked(calls: ApiRequest[]): (QuerySpec & { method: string })[] {
  return calls.filter((c) => c.path === '/admin/v1/query').map((c) => ({ method: c.method, ...JSON.parse(c.body ?? '{}') }));
}

function hours(spec: QuerySpec): number {
  return (Date.parse(spec.until!) - Date.parse(spec.since!)) / 3_600_000;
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

function route(rows: (spec: QuerySpec) => QueryRow[]): FixtureRoute {
  return {
    method: 'POST',
    path: '/admin/v1/query',
    reply: (req) => {
      const spec = JSON.parse(req.body ?? '{}') as QuerySpec;
      const r = rows(spec);
      const total = r.reduce((s, x) => s + (x.values[0] ?? 0), 0);
      return { body: { columns: [], rows: r, totals: { keys: [], values: [total] }, filters: [], source: 'raw', approximate: false } };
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

    expect(await screen.findByRole('heading', { name: 'Cost by operation' })).toBeTruthy();
    expect(await screen.findByRole('img', { name: 'Cost by operation, last 24 hours' })).toBeTruthy();
    expect(sidebar().getByRole('link', { name: 'Analytics' }).getAttribute('aria-current')).toBe('page');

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
    const rows = screen.getAllByRole('row').slice(1);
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

    expect(await screen.findByRole('heading', { name: 'Errors by vendor' })).toBeTruthy();
    expect(await screen.findByRole('columnheader', { name: 'Vendor' })).toBeTruthy();
    expect(screen.getByRole('columnheader', { name: 'Errors' })).toBeTruthy();
    const vendors = screen.getAllByRole('row').slice(1).map((r) => [...r.querySelectorAll('td')].map((td) => td.textContent!));
    expect(vendors.map((v) => v[0]).sort()).toEqual(['fake-a', 'fake-b', 'fake-c']);
    const errors = vendors.map((v) => Number(v[1].replace(/,/g, '')));
    expect(errors).toEqual([...errors].sort((a, b) => b - a));
    expect(errors[0]).toBeGreaterThan(0);
    const last = asked(calls).filter((s) => s.measures?.[0] === 'errors' && s.by?.[0] === 'vendor');
    expect(last).toHaveLength(2);
    expect(last.map((s) => s.interval ?? null).sort()).toEqual(['hour', null]);

    cleanup();
    renderWithApp({ routes: fixtures, hash: '#/analytics?measure=errors&by=vendor' });
    expect(await screen.findByRole('heading', { name: 'Errors by vendor' })).toBeTruthy();
    expect((screen.getByRole('combobox', { name: 'Measure' }) as HTMLSelectElement).value).toBe('errors');
    expect((screen.getByRole('combobox', { name: 'Break down by' }) as HTMLSelectElement).value).toBe('vendor');
    expect(await screen.findByRole('columnheader', { name: 'Vendor' })).toBeTruthy();
  });

  it('draws the top 8 and Others, and a table row selects its line', async () => {
    const { user } = renderWithApp({ routes: [route(tenRows)], hash: '#/analytics' });
    const chart = await screen.findByRole('img', { name: /^Cost by operation/ });

    const rows = screen.getAllByRole('row').slice(1);
    expect(rows.map((r) => r.querySelector('td')!.textContent)).toEqual(['k1', 'k2', 'k3', 'k4', 'k5', 'k6', 'k7', 'k8', 'k9', 'Others']);
    expect([...rows[0].querySelectorAll('td')].map((td) => td.textContent)).toEqual(['k1', '$900.00', '18%']);
    expect([...rows[8].querySelectorAll('td')].map((td) => td.textContent)).toEqual(['k9', '$100.00', '2.0%']);
    expect([...rows[9].querySelectorAll('td')].map((td) => td.textContent)).toEqual(['Others', '$500.00', '10%']);

    const lines = [...chart.querySelectorAll('polyline[data-series]')];
    expect(lines.map((l) => l.getAttribute('data-series'))).toEqual(['k1', 'k2', 'k3', 'k4', 'k5', 'k6', 'k7', 'k8', '_other']);
    expect(chart.querySelector('[data-series="_other"]')!.classList.contains('an-other')).toBe(true);
    expect(chart.querySelector('[data-series="k1"]')!.classList.contains('an-s1')).toBe(true);
    expect(within(screen.getByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.textContent))
      .toEqual(['k1', 'k2', 'k3', 'k4', 'k5', 'k6', 'k7', 'k8', 'Others']);

    await user.click(screen.getByRole('button', { name: 'k3' }));
    expect(rows[2].getAttribute('aria-selected')).toBe('true');
    expect(rows[0].getAttribute('aria-selected')).toBe('false');
    const k3 = chart.querySelector('[data-series="k3"]')!;
    expect(k3.classList.contains('an-selected')).toBe(true);
    expect(chart.querySelector('[data-series="k1"]')!.classList.contains('an-faded')).toBe(true);
    expect(chart.querySelectorAll('polyline')[8]).toBe(k3); // drawn last, on top

    await user.click(screen.getByRole('button', { name: 'k3' }));
    expect(rows[2].getAttribute('aria-selected')).toBe('false');
    expect(chart.querySelector('.an-selected')).toBeNull();
    expect(chart.querySelector('.an-faded')).toBeNull();
  });

  it("shows a bucket's values on hover, highest first", async () => {
    const { user } = renderWithApp({ routes: [route(tenRows)], hash: '#/analytics' });
    const plot = (await screen.findByRole('img', { name: /^Cost by operation/ })).querySelector('rect')!;
    // jsdom lays nothing out: give the plot 10 px per hour from x 0; 2026-11-24T09:00Z is hour 22 of the window.
    plot.getBoundingClientRect = () => ({ left: 0, width: 230, top: 0, height: 236, right: 230, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    await user.pointer({ target: plot, coords: { clientX: 220 } });

    const tip = document.querySelector('.an-tip.on')!;
    expect(tip).toBeTruthy();
    const values = [...tip.querySelectorAll('.r')].map((r) => r.textContent);
    expect(values[0]).toBe('k1$675.00'); // 3/4 of $900
    expect(values[1]).toBe('k2$600.00');
    expect(values).toContain('Others$450.00'); // k9 and _other: 3/4 of $600
    expect(document.querySelector('line.an-hair')).toBeTruthy();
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
    expect(await screen.findByRole('heading', { name: 'Errors by operation' })).toBeTruthy();
    expect(screen.getByRole('columnheader', { name: 'Cost' })).toBeTruthy(); // still the last answer
    expect(screen.getByText('$900.00')).toBeTruthy();

    release();
    expect(await screen.findByRole('columnheader', { name: 'Errors' })).toBeTruthy();
    expect(screen.getAllByRole('row')[1].textContent).toContain('900');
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

  it('labels each day bucket with its UTC date west of UTC', async () => {
    const tz = process.env.TZ;
    process.env.TZ = 'America/Los_Angeles';
    try {
      const { user } = renderWithApp({ routes: fixtures, hash: '#/analytics?range=7d' });
      const chart = await screen.findByRole('img', { name: 'Cost by operation, last 7 days' });

      // The buckets start at UTC midnight, Nov 18 to Nov 24, which is the evening before in Los Angeles.
      const ticks = [...chart.querySelectorAll('text.an-x')].map((t) => t.textContent);
      expect(ticks[0]).toBe('Nov 18');
      expect(ticks[ticks.length - 1]).toBe('Nov 24');

      // jsdom lays nothing out: give the plot 10 px per day from x 0, so x 60 is the last bucket.
      const plot = chart.querySelector('rect')!;
      plot.getBoundingClientRect = () => ({ left: 0, width: 60, top: 0, height: 236, right: 60, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
      await user.pointer({ target: plot, coords: { clientX: 60 } });
      expect(document.querySelector('.an-tip.on .d')!.textContent).toBe('Nov 24');
    } finally {
      if (tz === undefined) delete process.env.TZ;
      else process.env.TZ = tz;
    }
  });
});
