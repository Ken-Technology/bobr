// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, render, renderHook, screen, waitFor, within } from '@testing-library/react';
import { setTransport } from '../../api/client';
import type { ModelSpec } from '../../api/types';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { capacityAt, filterCapacity, fixtures as capacity, TENANT_B_KEY } from '../capacity/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as registry } from './fixtures';
import { HoldList, holdFor, last429Text, loadNote, loadText, rateLimit, RouteLoad, tierName } from './Load';
import { useUsage } from './usage';

const notBuilt: FixtureRoute = { method: 'GET', path: '/admin/v1/capacity', reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'capacity is not built yet' } } }) };

const rowsOf = (table: HTMLElement) => within(table).getAllByRole('row').slice(1).map((r) => r.textContent ?? '');

describe('route load', () => {
  afterEach(() => vi.useRealTimers());

  it('shows each route entry with its limits next to its load now', async () => {
    await renderSettled({ routes: [...registry, ...capacity, ...spend], hash: '#/models/large-1' });
    const table = screen.getByRole('table', { name: 'Load now' });
    const rows = rowsOf(table);
    expect(rows).toHaveLength(3);
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(
      ['Vendor', 'Place', 'Route limits', 'Load now', 'Limit a minute', 'Last rate limit', 'Hold']);
    expect(rows[0]).toMatch(/fake-a.*Tier 0.*No limits.*9 in flight of 24 learned.*500 calls · 200,000 tokens a minute.*from the vendor's headers.*None recorded/);
    expect(rows[1]).toMatch(/fake-b.*Tier 0.*10 at once, 600 a minute, 90,000 tokens a minute.*2 in flight of 7 learned/);
    expect(rows[1]).toMatch(/600 calls · 90,000 tokens a minute.*set on the route.*38\u00a0min\u00a0ago, 1 in the last hour/);
    // A Last rate limit cell keeps each part whole: "None recorded" never breaks.
    expect(within(table).getAllByText('None recorded').every((s) => s.classList.contains('ld-nw'))).toBe(true);
    expect(rows[2]).toMatch(/fake-c.*Tier 1.*None recorded.*held, 8\smin\sleft/);
    // No cell is blank: a vendor bobr holds to no limit a minute, and one with no hold, show the table's dash.
    // A cell's text without its column's name, which a phone row and a screen reader get before it.
    const cellsOf = (i: number) => [...table.querySelectorAll('tbody tr')[i].querySelectorAll('th, td')]
      .map((c) => [...c.childNodes].filter((n) => !(n instanceof HTMLElement && n.classList.contains('dtbl-lbl'))).map((n) => n.textContent).join(''));
    expect(cellsOf(2)[4]).toBe('–');
    expect(cellsOf(1)[6]).toBe('–');
    expect([0, 1, 2].flatMap(cellsOf).filter((t) => t === '')).toEqual([]);
    // The model page's Place is the tier's number: the Route card above names its place in words.
    expect([...table.querySelectorAll('tbody tr')].map((tr) => tr.querySelector('td .dtbl-v')?.textContent)).toEqual(['Tier 0', 'Tier 0', 'Tier 1']);
    // The limit is two lines: the numbers, each part whole, then where they came from, in small grey.
    const rate = within(table).getAllByText("from the vendor's headers")[0].closest('.ld-rate') as HTMLElement;
    expect(rate.firstElementChild?.textContent).toBe('500 calls · 200,000 tokens a minute');
    expect([...rate.querySelectorAll('.ld-nw')].map((s) => s.textContent)).toEqual(['500 calls', '200,000 tokens a minute']);
    expect(rate.lastElementChild?.tagName).toBe('SMALL');
    // The note explains only the words the rows show: fake-b and fake-c are stopped, fake-c's key is held.
    expect(screen.getByText(/^Load now is the calls/).textContent).toBe(
      'Load now is the calls in flight against how many at once bobr has learned the vendor takes. ' +
      "Stopped means bobr sends the vendor none of this model's calls, or none of any model's, until the time shown, after it kept failing or asked bobr to wait. " +
      'Held means the key bobr uses for the vendor ran out of money, so calls skip it until the time shown.');
    expect(within(table).getByRole('link', { name: 'fake-b' }).getAttribute('href')).toBe('#/vendors/fake-b');
    // The meter is named for its vendor.
    expect(within(table).getByRole('meter', { name: 'fake-a learned limit' }).getAttribute('aria-valuenow')).toBe('24');
  });

  it('keeps every column on a phone, and keeps the hold cell\'s words', async () => {
    await renderSettled({ routes: [...registry, ...capacity, ...spend], hash: '#/models/large-1' });
    const table = screen.getByRole('table', { name: 'Load now' });
    expect(within(table).getAllByRole('columnheader').filter((h) => h.classList.contains('hide-phone'))).toHaveLength(0);
    // The model page's Hold cell is not the vendor page's sentence: a tenant key's hold still reads as before.
    const hold = within(table).getByText(/tenant key held/).closest('.si-w') as HTMLElement;
    // Where the table is tight the time goes under the hold, each part whole (its spaces do not break), so the
    // table fits its card.
    expect(hold.textContent).toBe('tenant\u00a0key\u00a0held, 4\u00a0min\u00a0left');
    expect(hold.closest('[title]')?.getAttribute('title')).toBe(`Key ${TENANT_B_KEY}`);
    // A hold is a wait that ends on its own: the app's status mark in amber, not red, and no dot of the table's own.
    expect(hold.getAttribute('data-tone')).toBe('warn');
    expect(hold.querySelector('.si')?.getAttribute('data-tone')).toBe('warn');
    expect(table.querySelector('.st')).toBeNull();
  });

  it('asks for this model only', async () => {
    const { calls } = await renderSettled({ routes: [...registry, ...capacity, ...spend], hash: '#/models/large-1' });
    const asked = calls.filter((c) => c.path === '/admin/v1/capacity');
    expect(asked.length).toBeGreaterThan(0);
    expect(asked.every((c) => c.query.get('model') === 'large-1')).toBe(true);
  });

  it('opens from an old Capacity link that names the model, and shows holds without a release', async () => {
    await renderSettled({ routes: [...registry, ...capacity, ...spend], hash: '#/capacity?model=large-1&vendor=fake-a' });
    await waitFor(() => expect(location.hash).toBe('#/models/large-1'));
    const table = await screen.findByRole('table', { name: 'Load now' });
    expect(rowsOf(table)[2]).toMatch(/fake-c.*held, 8\smin\sleft/);
    // Holds are released on the vendor's page only, so the model page stays read-only.
    expect(screen.queryByRole('button', { name: 'Release hold' })).toBeNull();
  });

  it('reads the load again every 30 seconds', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const { calls } = await renderSettled({ routes: [...registry, ...capacity, ...spend], hash: '#/models/large-1' });
    const asked = () => calls.filter((c) => c.path === '/admin/v1/capacity').length;
    const before = asked();
    await act(async () => {
      vi.advanceTimersByTime(30_000);
    });
    expect(asked()).toBe(before + 1);
  });

  it('says a route entry the gateway does not pool is not measured', async () => {
    const some: FixtureRoute = {
      method: 'GET', path: '/admin/v1/capacity',
      reply: () => {
        const all = capacityAt(Date.now());
        return { body: { members: all.members.filter((m) => m.model === 'large-1' && m.vendor !== 'fake-c'), holds: [] } };
      },
    };
    await renderSettled({ routes: [some, ...registry, ...spend], hash: '#/models/large-1' });
    const rows = rowsOf(screen.getByRole('table', { name: 'Load now' }));
    expect(rows[2]).toMatch(/fake-c.*Tier 1.*No limits.*Not measured/);
    expect(rows[2]).not.toMatch(/held/);
    // An answer with no circuits, as an older server sends, shows none.
    expect(screen.queryByText(/^Stopped|^Trying again/)).toBeNull();
  });

  it('says when bobr stopped sending to a vendor, and when it tries again', async () => {
    const stopped: FixtureRoute = {
      method: 'GET', path: '/admin/v1/capacity',
      reply: () => {
        const all = capacityAt(Date.now());
        const at = (ms: number) => new Date(Date.now() + ms).toISOString();
        return { body: { ...filterCapacity(all, new URLSearchParams('model=large-1')), circuits: [
          { model: 'large-1', vendor: 'fake-a', until: at(-1000), trial: true },
          { model: 'large-1', vendor: 'fake-b', until: at(20_000), trial: false },
          { vendor: 'fake-c', until: at(3 * 60_000), trial: false },
        ] } };
      },
    };
    await renderSettled({ routes: [stopped, ...registry, ...spend], hash: '#/models/large-1' });
    const table = screen.getByRole('table', { name: 'Load now' });
    const rows = rowsOf(table);
    expect(rows[0]).toMatch(/fake-a.*9 in flight of 24 learned.*Trying again with the next call/);
    expect(rows[1]).toMatch(/fake-b.*2 in flight of 7 learned.*Stopped, (19|20) s left/);
    expect(rows[2]).toMatch(/fake-c.*Stopped for every model, 3 min left/);
    // The words sit in the Load now cell, as a status: amber while it tries again, red while it sends nothing.
    expect(within(table).getByText('Trying again with the next call').closest('td')?.textContent).toMatch(/9 in flight of 24 learnedTrying again with the next call$/);
    // The circuit is the app's status mark with its words: amber while the next call tries, red while nothing is sent.
    const trying = within(table).getByText('Trying again with the next call');
    expect([trying.className, trying.getAttribute('data-tone'), trying.querySelector('.si')?.getAttribute('data-tone')]).toEqual(['si-w ld-circ', 'warn', 'warn']);
    expect(within(table).getByText(/^Stopped, (19|20) s left$/).getAttribute('data-tone')).toBe('fail');
    expect(table.querySelector('.st')).toBeNull();
  });

  it('shows no circuit words when none is open or the server sends none', async () => {
    await renderSettled({ routes: [...registry, ...capacity, ...spend], hash: '#/models/small-1' });
    expect(rowsOf(screen.getByRole('table', { name: 'Load now' }))).toHaveLength(2);
    expect(screen.queryByText(/^Stopped|^Trying again/)).toBeNull();
  });

  it('says so when the server does not report load', async () => {
    await renderSettled({ routes: [notBuilt, ...registry, ...spend], hash: '#/models/large-1' });
    expect(screen.getByText('This server does not report live load.')).toBeTruthy();
    expect(screen.queryByRole('table', { name: 'Load now' })).toBeNull();
  });

  it('offers to try again when the load cannot be read', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/capacity',
      reply: (req) => (fail
        ? { status: 500, body: { error: { code: 'internal', message: 'the pool is busy' } } }
        : { body: filterCapacity(capacityAt(Date.now()), req.query) }),
    };
    const { user } = await renderSettled({ routes: [flaky, ...registry, ...spend], hash: '#/models/large-1' });
    expect(screen.getByRole('alert').textContent).toMatch(/^Could not read live load/);
    expect(screen.queryByRole('table', { name: 'Load now' })).toBeNull();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table', { name: 'Load now' })).toBeTruthy();
  });

  it('names tiers and load in words', () => {
    expect([tierName(0), tierName(1), tierName(2)]).toEqual(['Tier 0, first choice', 'Tier 1, fallback', 'Tier 2, fallback']);
    expect(loadText({ concurrency: 7.2, in_flight: 2 } as never)).toBe('2 in flight of 7 learned');
    expect(loadText({ concurrency: 24, in_flight: 9 } as never)).toBe('9 in flight of 24 learned');
  });

  it('names a tier one way: Tier 0, first choice; Tier 2, fallback', () => {
    expect(tierName(0)).toBe('Tier 0, first choice');
    expect(tierName(2)).toBe('Tier 2, fallback');
  });

  it('explains only the words the rows show, after what Load now counts', () => {
    const base = 'Load now is the calls in flight against how many at once bobr has learned the vendor takes.';
    const stopped = "Stopped means bobr sends the vendor none of this model's calls, or none of any model's, until the time shown, after it kept failing or asked bobr to wait.";
    const trying = 'Trying again means the next call tests the vendor.';
    const held = 'Held means the key bobr uses for the vendor ran out of money, so calls skip it until the time shown.';
    const unmeasured = 'Not measured means bobr has no live reading yet.';
    expect(loadNote({})).toBe(base);
    expect(loadNote({ held: true })).toBe(`${base} ${held}`);
    expect(loadNote({ stopped: true, trying: true, held: true, unmeasured: true })).toBe([base, stopped, trying, held, unmeasured].join(' '));
  });

  it('says each hold in a sentence: which key is skipped, for how long and why, then the caller\'s action', () => {
    const now = Date.parse('2026-12-15T12:00:00Z');
    const { holds } = capacityAt(now);
    render(<HoldList holds={holds} now={new Date(now)} action={(h) => <button type="button">Release {h.vendor}</button>} />);
    const list = screen.getByRole('list', { name: 'Holds' });
    expect(within(list).getAllByRole('listitem').map((li) => li.textContent)).toEqual([
      'The operator key is skipped for 8 more minutes: fake-c said its account has no money 2\u00a0min\u00a0ago.Release fake-c',
      `Tenant key ${TENANT_B_KEY} is skipped for 4 more minutes: fake-a said its account has no money 6\u00a0min\u00a0ago.Release fake-a`,
    ]);
    // The key's id is an id, in the code font; the vendor's name is a name, in the text face.
    expect(within(list).getByText(TENANT_B_KEY).classList.contains('mono')).toBe(true);
    expect(within(list).getByText('fake-c').className).toBe('nm');
  });

  it('says a hold for a reason other than billing as bobr\'s own', () => {
    const now = Date.parse('2026-12-15T12:00:00Z');
    const hold = { ...capacityAt(now).holds[0], reason: 'manual' };
    render(<HoldList holds={[hold]} now={new Date(now)} />);
    expect(screen.getByRole('listitem').textContent).toBe('The operator key is skipped for 8 more minutes: bobr held it (manual) 2\u00a0min\u00a0ago.');
  });

  it('counts a hold\'s time left in whole minutes', () => {
    const now = new Date('2026-12-15T12:00:00Z');
    const until = (ms: number) => ({ held_until: new Date(now.getTime() + ms).toISOString() });
    expect(holdFor(until(7.2 * 60_000), now)).toBe('for 8 more minutes');
    expect(holdFor(until(60_000), now)).toBe('for 1 more minute');
    expect(holdFor(until(59_000), now)).toBe('for less than a minute more');
    expect(holdFor({ held_until: 'not a time' }, now)).toBe('for less than a minute more');
  });

  it('says where a rate limit came from, and the 429s bobr knows of', () => {
    expect(rateLimit({ rpm: 500, tpm: 200_000, limits_source: 'vendor_header' })).toEqual({ parts: ['500 calls', '200,000 tokens'], source: "from the vendor's headers" });
    expect(rateLimit({ rpm: 600, tpm: 0, limits_source: 'config' })).toEqual({ parts: ['600 calls'], source: 'set on the route' });
    expect(rateLimit({ rpm: 0, tpm: 90_000, limits_source: 'learned' })).toEqual({ parts: ['90,000 tokens'], source: 'set on the route' });
    expect(rateLimit({ rpm: 0, tpm: 0, limits_source: 'vendor_header' })).toBeUndefined();
    const now = new Date('2026-12-15T12:00:00Z');
    expect(last429Text({ last_rate_limit_at: '2026-12-15T11:22:00Z', rate_limits_last_hour: 1 }, now)).toBe('38\u00a0min\u00a0ago, 1 in the last hour');
    expect(last429Text({ last_rate_limit_at: '2026-12-15T09:00:00Z', rate_limits_last_hour: 0 }, now)).toBe('3\u00a0h\u00a0ago');
    // A restarted process forgets the time but not the count.
    expect(last429Text({ rate_limits_last_hour: 4 }, now)).toBe('4 in the last hour');
    expect(last429Text({ rate_limits_last_hour: 0 }, now)).toBe('None recorded');
  });

  it('sums 7 days of calls and spend by model', async () => {
    // useUsage only needs the transport renderSettled sets, so render on the spend page.
    await renderSettled({ routes: [...spend], hash: '#/spend' });
    const { result } = renderHook(() => useUsage('model'));
    await waitFor(() => expect(result.current.ready).toBe(true));
    expect(result.current.error).toBe(false);
    expect(result.current.of('large-1')?.calls).toBeGreaterThan(0);
    expect(result.current.of('no-such-model')).toEqual({ calls: 0, cost: 0 });
  });

  it('leaves out flex and batch entries and numbers the live tiers', async () => {
    setTransport(fixtureTransport(capacity));
    const spec = {
      types: ['chat'],
      route: [
        { vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/large-1', lane: 'batch' }] },
        { vendors: [{ vendor: 'fake-b', vendor_model: 'large-1-b' }, { vendor: 'fake-a', vendor_model: 'fake-a/large-1', lane: 'flex' }] },
        { vendors: [{ vendor: 'fake-c', vendor_model: 'c-large-1', lane: 'sync' }] },
      ],
    } as unknown as ModelSpec;
    render(<RouteLoad model="large-1" spec={spec} />);
    const table = await screen.findByRole('table', { name: 'Load now' });
    const rows = rowsOf(table);
    expect(rows).toHaveLength(2);
    expect(rows[0]).toMatch(/^fake-b/);
    expect(rows[1]).toMatch(/^fake-c/);
    expect([...table.querySelectorAll('tbody tr')].map((tr) => tr.querySelector('td .dtbl-v')?.textContent)).toEqual(['Tier 0', 'Tier 1']);
  });

  it('keeps the last load on screen when a refresh fails', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    let fail = false;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/capacity',
      reply: (req) => (fail
        ? { status: 500, body: { error: { code: 'internal', message: 'the pool is busy' } } }
        : { body: filterCapacity(capacityAt(Date.now()), req.query) }),
    };
    await renderSettled({ routes: [flaky, ...registry, ...spend], hash: '#/models/large-1' });
    expect(screen.getByRole('table', { name: 'Load now' })).toBeTruthy();
    fail = true;
    await act(async () => {
      vi.advanceTimersByTime(30_000);
    });
    expect(screen.getByRole('alert').textContent).toMatch(/^Could not refresh live load: the pool is busy/);
    expect(rowsOf(screen.getByRole('table', { name: 'Load now' }))).toHaveLength(3);
    fail = false;
    await act(async () => {
      vi.advanceTimersByTime(30_000);
    });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(rowsOf(screen.getByRole('table', { name: 'Load now' }))).toHaveLength(3);
  });

  it('draws nothing under a model with no route', async () => {
    const asked: string[] = [];
    const answer = fixtureTransport(capacity);
    setTransport((req) => {
      asked.push(req.path);
      return answer(req);
    });
    render(<RouteLoad model="large-1" spec={{ types: ['chat'], route: [] } as unknown as ModelSpec} />);
    await waitFor(() => expect(asked.length).toBeGreaterThan(0));
    expect(screen.queryByRole('table', { name: 'Load now' })).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
