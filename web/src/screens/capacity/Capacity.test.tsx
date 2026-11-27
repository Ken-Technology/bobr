// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { timeOfDay } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { CapacityList } from './capacity';
import { capacityAt, fixtures } from './fixtures';

const NOW = new Date('2026-11-24T10:01:40Z');
const MIN = 60_000;
const at = (ms: number) => new Date(NOW.getTime() + ms).toISOString();

const answer = (body: CapacityList | ((req: ApiRequest) => CapacityList)): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/capacity', reply: (req) => ({ body: typeof body === 'function' ? body(req) : body }),
});
const READER: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'rae@example.com', kind: 'user', role: 'read' } }),
};

const gets = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/capacity');
const card = async (title: string) => within((await screen.findByRole('heading', { name: title })).closest('.card') as HTMLElement);
const row = (c: ReturnType<typeof within>, name: string) => c.getByText(name).closest('.cap-r') as HTMLElement;
const titles = () => screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent);

describe('capacity', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  it("shows each pool's members with learned limit, ceiling, in flight, rates and source", async () => {
    renderWithApp({ hash: '#/capacity', routes: fixtures });
    const pooled = await card('pooled-1');

    const p2 = row(pooled, 'fake-p2');
    expect(p2.textContent).toContain('6,000 rpm');
    expect(p2.textContent).toContain('1,000,000 tpm');
    expect(within(p2).getByText('vendor header')).toBeTruthy();
    expect(p2.textContent).toContain('11 of 256');
    expect(p2.textContent).toContain('7 in flight');
    expect(p2.textContent).toContain('74%');

    const p1 = row(pooled, 'fake-p1');
    expect(within(p1).getByText('learned')).toBeTruthy();
    expect(p1.textContent).toContain('3.6 of 256');
    expect(p1.querySelector('.cap-429')!.firstChild!.textContent).toBe('4'); // 429s in the last hour
    expect(within(p1).getByText('last 2 min ago')).toBeTruthy();
    expect(p1.textContent).toContain('26%');

    const m1 = pooled.getByRole('meter', { name: 'fake-p1 learned limit' });
    expect([m1.getAttribute('aria-valuenow'), m1.getAttribute('aria-valuemax')]).toEqual(['3.6', '256']);
    expect(m1.textContent).toBe('15'); // the bar's scale: 4 x 3.6, rounded up
    const m2 = pooled.getByRole('meter', { name: 'fake-p2 learned limit' });
    expect([m2.getAttribute('aria-valuenow'), m2.getAttribute('aria-valuemax')]).toEqual(['11.4', '256']);

    const large = await card('large-1');
    expect(row(large, 'fake-a').textContent).toContain('config');
    expect(row(large, 'fake-a').textContent).toContain('24 of 64');
    expect(row(large, 'fake-b').textContent).toContain('large-1-0925'); // the vendor's own model name
    expect(titles()).toEqual(['Holds', 'large-1', 'pooled-1']);
  });

  it('switches to the vendor view and keeps it in the address', async () => {
    const { calls, user } = renderWithApp({ hash: '#/capacity', routes: fixtures });
    await card('pooled-1');

    await user.click(screen.getByRole('button', { name: 'By vendor' }));
    const b = await card('fake-b');
    expect(titles()).toEqual(['Holds', 'fake-a', 'fake-b', 'fake-p1', 'fake-p2']);
    expect(window.location.hash).toContain('view=vendor');
    expect(screen.getByRole('button', { name: 'By vendor' }).getAttribute('aria-pressed')).toBe('true');
    expect(row(b, 'large-1-0925').textContent).toContain('model large-1');
    expect(gets(calls).every((c) => !c.query.has('view'))).toBe(true);
  });

  it('filters by model and sends the filter to the API', async () => {
    const { calls, user } = renderWithApp({ hash: '#/capacity', routes: fixtures });
    await card('large-1');

    await user.type(screen.getByRole('textbox', { name: 'Filter capacity' }), 'model:pooled-1{Enter}');
    await waitFor(() => expect(screen.queryByRole('heading', { name: 'large-1' })).toBeNull());
    expect(await card('pooled-1')).toBeTruthy();
    expect(gets(calls).some((c) => c.query.toString() === 'model=pooled-1')).toBe(true);
    expect(window.location.hash).toContain('model=pooled-1');
  });

  it('reads the view and the filters from the address', async () => {
    const { calls } = renderWithApp({ hash: '#/capacity?view=vendor&vendor=fake-p2', routes: fixtures });
    await card('fake-p2');
    expect(titles()).toEqual(['fake-p2']);
    expect(gets(calls)[0].query.toString()).toBe('vendor=fake-p2');
  });

  it('shows holds with time left and how to end one', async () => {
    renderWithApp({ hash: '#/capacity', routes: fixtures });
    const holds = await card('Holds');
    const items = holds.getAllByRole('listitem');
    expect(items).toHaveLength(2);

    const d = items.find((li) => li.textContent!.includes('fake-d'))!;
    expect(d.textContent).toContain('operator key');
    expect(d.textContent).toContain('billing');
    expect(d.textContent).toContain(`since ${timeOfDay(at(-2 * MIN))}`);
    expect(d.textContent).toContain('8 min left');
    const c = items.find((li) => li.textContent!.includes('fake-c'))!;
    expect(c.textContent).toContain('tk_01');
    expect(c.textContent).toContain('4 min left');

    expect(holds.getByText('bobr capacity release --vendor <vendor> --reason <why>')).toBeTruthy();
    expect(holds.queryAllByRole('button')).toHaveLength(0);
  });

  it('marks a member whose vendor is held', async () => {
    const list = capacityAt(NOW.getTime());
    list.holds = [{ project: 'demo', vendor: 'fake-p2', key_id: '', reason: 'billing', held_until: at(8 * MIN), set_at: at(-2 * MIN) }];
    renderWithApp({ hash: '#/capacity', routes: [answer(list)] });
    const pooled = await card('pooled-1');
    expect(row(pooled, 'fake-p2').textContent).toContain('held, 8 min left');
    expect(row(pooled, 'fake-p1').textContent).not.toContain('held');
  });

  it('says when the numbers were saved', async () => {
    const list = capacityAt(NOW.getTime());
    list.members.forEach((m, i) => {
      m.saved_at = [at(-7 * MIN), undefined, at(-3 * MIN), at(-12 * MIN)][i];
    });
    renderWithApp({ hash: '#/capacity', routes: [answer(list)] });
    expect(await screen.findByText(/^Numbers saved 3 min ago\./)).toBeTruthy();
    expect(screen.getByText(/Each bobr process saves its learned limits every 30 seconds\./)).toBeTruthy();
  });

  it('leaves the save time out when nothing was saved', async () => {
    const list = capacityAt(NOW.getTime());
    list.members.forEach((m) => delete m.saved_at);
    renderWithApp({ hash: '#/capacity', routes: [answer(list)] });
    expect(await screen.findByText('Each bobr process saves its learned limits every 30 seconds.')).toBeTruthy();
    expect(screen.queryByText(/Numbers saved/)).toBeNull();
  });

  it('reloads every 30 seconds while the screen is open', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
    vi.setSystemTime(NOW);
    const { calls } = renderWithApp({ hash: '#/capacity', routes: fixtures });
    await card('pooled-1');
    expect(gets(calls)).toHaveLength(1);

    await act(async () => {
      vi.advanceTimersByTime(30_000);
    });
    expect(gets(calls)).toHaveLength(2);

    // Leaving the screen clears its interval.
    expect(vi.getTimerCount()).toBeGreaterThan(0);
    cleanup();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('shows an empty state with no pools', async () => {
    renderWithApp({ hash: '#/capacity', routes: [answer({ members: [], holds: [] })] });
    expect(await screen.findByText('No learned limits yet')).toBeTruthy();
    expect(screen.getByText(/bobr set model <model> --patch/)).toBeTruthy();
  });

  it('reads a null list from the server as none', async () => {
    const nulls = { members: null, holds: null } as unknown as CapacityList;
    renderWithApp({ hash: '#/capacity', routes: [answer(nulls)] });
    expect(await screen.findByText('No learned limits yet')).toBeTruthy();
    expect(screen.queryByText(/Numbers saved/)).toBeNull();
  });

  it('keeps the last numbers when a reload fails, under a note', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
    vi.setSystemTime(NOW);
    let fail = false;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/capacity',
      reply: () => (fail
        ? { status: 500, body: { error: { code: 'internal', message: 'the store did not answer' } } }
        : { body: capacityAt(NOW.getTime()) }),
    };
    const { calls, user } = renderWithApp({ hash: '#/capacity', routes: [flaky] });
    await card('pooled-1');

    fail = true;
    await act(async () => {
      vi.advanceTimersByTime(30_000);
    });
    expect((await screen.findByRole('alert')).textContent).toBe('Could not refresh: the store did not answer Try again');
    expect(gets(calls)).toHaveLength(2);
    expect(await card('pooled-1')).toBeTruthy();
    expect(screen.getByRole('meter', { name: 'fake-p2 learned limit' })).toBeTruthy();
    expect(document.querySelector('.empty')).toBeNull(); // no error screen in place of the lists

    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(gets(calls)).toHaveLength(3);
    expect(await card('pooled-1')).toBeTruthy();
  });

  it('shows an empty state before capacity is built', async () => {
    const stub: FixtureRoute = {
      method: 'GET', path: '/admin/v1/capacity',
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'GET /admin/v1/capacity is not built yet' } } }),
    };
    renderWithApp({ hash: '#/capacity', routes: [stub] });
    expect(await screen.findByText('Capacity is not available yet')).toBeTruthy();
    expect(screen.getByText('This bobr does not report learned limits yet.')).toBeTruthy();
    expect(screen.queryByText(/Each bobr process/)).toBeNull();
  });

  it('shows any other error with a retry', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/capacity',
      reply: () => (fail
        ? { status: 500, body: { error: { code: 'internal', message: 'the store did not answer' } } }
        : { body: capacityAt(NOW.getTime()) }),
    };
    const { user } = renderWithApp({ hash: '#/capacity', routes: [flaky] });
    expect(await screen.findByText('the store did not answer')).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await card('pooled-1')).toBeTruthy();
  });

  it('shows the same screen to a read user', async () => {
    renderWithApp({ hash: '#/capacity', routes: [READER, ...fixtures] });
    await card('pooled-1');
    expect(screen.getByRole('meter', { name: 'fake-p2 learned limit' })).toBeTruthy();
    const main = within(screen.getByRole('main'));
    expect(main.getAllByRole('button').map((b) => b.textContent)).toEqual(['By model', 'By vendor']);
    expect(main.getByRole('textbox', { name: 'Filter capacity' })).toBeTruthy();
  });
});
