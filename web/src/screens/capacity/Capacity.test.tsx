// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { timeOfDay } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { CapacityList } from './capacity';
import { capacityAt, fixtures, TENANT_B_KEY } from './fixtures';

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
    const small1 = await card('small-1');

    const b = row(small1, 'fake-b');
    expect(b.textContent).toContain('6,000 rpm');
    expect(b.textContent).toContain('1,000,000 tpm');
    expect(within(b).getByText('vendor header')).toBeTruthy();
    expect(b.textContent).toContain('11 of 256');
    expect(b.textContent).toContain('7 in flight');
    expect(b.textContent).toContain('100%');

    const small2 = await card('small-2');
    const a = row(small2, 'fake-a');
    expect(within(a).getByText('learned')).toBeTruthy();
    expect(a.textContent).toContain('3.6 of 256');
    expect(a.querySelector('.cap-429')!.firstChild!.textContent).toBe('4'); // 429s in the last hour
    expect(within(a).getByText('last 2 min ago')).toBeTruthy();
    expect(a.textContent).toContain('26%');

    const m1 = small2.getByRole('meter', { name: 'fake-a learned limit' });
    expect([m1.getAttribute('aria-valuenow'), m1.getAttribute('aria-valuemax')]).toEqual(['3.6', '256']);
    const m2 = small2.getByRole('meter', { name: 'fake-b learned limit' });
    expect([m2.getAttribute('aria-valuenow'), m2.getAttribute('aria-valuemax')]).toEqual(['11', '256']);

    const large = await card('large-1');
    expect(row(large, 'fake-a').textContent).toContain('24 of 256');
    expect(row(large, 'fake-b').textContent).toContain('config');
    expect(row(large, 'fake-b').textContent).toContain('7.2 of 10');
    expect(row(large, 'fake-b').textContent).toContain('large-1-b'); // the vendor's own model name
    expect(row(large, 'fake-c').textContent).toContain('c-large-1');
    expect(titles()).toEqual(['Holds', 'large-1', 'small-1', 'small-2']);
  });

  it('scales a bar with no number at its end, and ticks the ceiling when the bar reaches it', async () => {
    renderWithApp({ hash: '#/capacity', routes: fixtures });
    const large = await card('large-1');
    // fake-a: 24 of 256, a bar of 4 x 24 = 96, below the ceiling: no tick.
    const a = large.getByRole('meter', { name: 'fake-a learned limit' });
    expect(a.textContent).toBe('');
    expect(a.querySelector('.cap-ceil')).toBeNull();
    // fake-b: 7.2 of 10, 4 x 7.2 is past the ceiling, so the bar ends at the ceiling, ticked.
    const b = large.getByRole('meter', { name: 'fake-b learned limit' });
    expect(b.textContent).toBe('');
    expect(b.querySelector('.cap-ceil')).toBeTruthy();
    expect(screen.getByText(/^A bar is scaled to four times the larger of the learned limit and the tries in flight/)).toBeTruthy();
  });

  it('puts the rates, 429s and share on one line for a phone', async () => {
    renderWithApp({ hash: '#/capacity', routes: fixtures });
    const large = await card('large-1');
    const line = (r: HTMLElement) => r.querySelector('.cap-ph')!.textContent;
    expect(line(row(large, 'fake-a'))).toBe('500 RPM · 200k TPM · 0 429s · 74% share');
    expect(line(row(large, 'fake-b'))).toBe('600 RPM · 90k TPM · 1 429 · 26% share');
    expect(line(row(large, 'fake-c'))).toBe('0 429s · 0% share'); // no rate known
  });

  it('switches to the vendor view and keeps it in the address', async () => {
    const { calls, user } = renderWithApp({ hash: '#/capacity', routes: fixtures });
    await card('small-2');

    await user.click(screen.getByRole('button', { name: 'By vendor' }));
    const b = await card('fake-b');
    expect(titles()).toEqual(['Holds', 'fake-a', 'fake-b', 'fake-c']);
    expect(window.location.hash).toContain('view=vendor');
    expect(screen.getByRole('button', { name: 'By vendor' }).getAttribute('aria-pressed')).toBe('true');
    expect(row(b, 'large-1-b').textContent).toContain('model large-1');
    expect(gets(calls).every((c) => !c.query.has('view'))).toBe(true);
  });

  it('filters by model and sends the filter to the API', async () => {
    const { calls, user } = renderWithApp({ hash: '#/capacity', routes: fixtures });
    await card('large-1');

    await user.type(screen.getByRole('textbox', { name: 'Filter capacity' }), 'model:small-2{Enter}');
    await waitFor(() => expect(screen.queryByRole('heading', { name: 'large-1' })).toBeNull());
    expect(await card('small-2')).toBeTruthy();
    expect(gets(calls).some((c) => c.query.toString() === 'model=small-2')).toBe(true);
    expect(window.location.hash).toContain('model=small-2');
  });

  it('reads the view and the filters from the address', async () => {
    const { calls } = renderWithApp({ hash: '#/capacity?view=vendor&vendor=fake-b', routes: fixtures });
    await card('fake-b');
    expect(titles()).toEqual(['fake-b']);
    expect(gets(calls)[0].query.toString()).toBe('vendor=fake-b');
  });

  it('shows holds with time left and how to end one', async () => {
    renderWithApp({ hash: '#/capacity', routes: fixtures });
    const holds = await card('Holds');
    const items = holds.getAllByRole('listitem');
    expect(items).toHaveLength(2);

    const c = items.find((li) => li.textContent!.includes('fake-c'))!;
    expect(c.textContent).toContain('operator key');
    expect(c.textContent).toContain('billing');
    expect(c.textContent).toContain(`since ${timeOfDay(at(-2 * MIN))}`);
    expect(c.textContent).toContain('8 min left');
    const a = items.find((li) => li.textContent!.includes('fake-a'))!;
    expect(a.textContent).toContain(TENANT_B_KEY);
    expect(a.textContent).toContain('4 min left');

    expect(holds.getByText('bobr capacity release --vendor <vendor> --reason <why>')).toBeTruthy();
    expect(holds.queryAllByRole('button')).toHaveLength(0);
  });

  it('shows only the holds on the vendors of the members a filter keeps', async () => {
    // The server answers every hold to a model filter: small-2 runs on fake-a and fake-b, so fake-c's hold goes.
    renderWithApp({ hash: '#/capacity?model=small-2', routes: fixtures });
    const holds = await card('Holds');
    expect(holds.getAllByRole('listitem').map((li) => li.querySelector('.cap-hv')!.textContent)).toEqual(['fake-a']);
    cleanup();

    // A model with no pool keeps no member, so no hold either: no holds above the empty state.
    const all = capacityAt(NOW.getTime());
    renderWithApp({ hash: '#/capacity?model=embed-1', routes: [answer({ members: [], holds: all.holds })] });
    expect(await screen.findByText('No pool members match these filters.')).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Holds' })).toBeNull();
  });

  it('marks a member whose vendor is held', async () => {
    const list = capacityAt(NOW.getTime());
    list.holds = [{ project: 'demo', vendor: 'fake-b', key_id: '', reason: 'billing', held_until: at(8 * MIN), set_at: at(-2 * MIN) }];
    renderWithApp({ hash: '#/capacity', routes: [answer(list)] });
    const small2 = await card('small-2');
    expect(row(small2, 'fake-b').textContent).toContain('held, 8 min left');
    expect(row(small2, 'fake-a').textContent).not.toContain('held');
  });

  it("says a tenant key is held without its long id, which the Holds card and the badge's title give", async () => {
    renderWithApp({ hash: '#/capacity', routes: fixtures });
    const small2 = await card('small-2');
    const badge = within(row(small2, 'fake-a')).getByText('tenant key held, 4 min left');
    expect(badge.getAttribute('title')).toBe(`Key ${TENANT_B_KEY}`);
    expect(within(row(small2, 'fake-b')).queryByText(/held/)).toBeNull();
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
    await card('small-2');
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
    await card('small-2');

    fail = true;
    await act(async () => {
      vi.advanceTimersByTime(30_000);
    });
    expect((await screen.findByRole('alert')).textContent).toBe('Could not refresh: the store did not answer Try again');
    expect(gets(calls)).toHaveLength(2);
    expect(await card('small-2')).toBeTruthy();
    expect(screen.getAllByRole('meter', { name: 'fake-b learned limit' })).toHaveLength(3);
    expect(document.querySelector('.empty')).toBeNull(); // no error screen in place of the lists

    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(gets(calls)).toHaveLength(3);
    expect(await card('small-2')).toBeTruthy();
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
    expect(await card('small-2')).toBeTruthy();
  });

  it('shows the same screen to a read user', async () => {
    renderWithApp({ hash: '#/capacity', routes: [READER, ...fixtures] });
    await card('small-2');
    expect(screen.getAllByRole('meter', { name: 'fake-b learned limit' })).toHaveLength(3);
    const main = within(screen.getByRole('main'));
    expect(main.getAllByRole('button').map((b) => b.textContent)).toEqual(['By model', 'By vendor']);
    expect(main.getByRole('textbox', { name: 'Filter capacity' })).toBeTruthy();
  });
});
