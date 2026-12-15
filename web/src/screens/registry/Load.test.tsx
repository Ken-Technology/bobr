// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, render, renderHook, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { capacityAt, filterCapacity, fixtures as capacity, TENANT_B_KEY } from '../capacity/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as registry } from './fixtures';
import { HoldList, loadText, tierName } from './Load';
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
    expect(rows[0]).toMatch(/fake-a.*First choice.*No limits.*9 of 24 learned/);
    expect(rows[1]).toMatch(/fake-b.*First choice.*10 at once, 600 per minute, 90,000 tokens per minute.*2 of 7\.2 learned/);
    expect(rows[1]).toMatch(/600 rpm, 90,000 tpm.*38 min ago/);
    expect(rows[2]).toMatch(/fake-c.*Fallback 1.*None in the last hour.*held, 8 min left/);
    expect(within(table).getByRole('link', { name: 'fake-b' }).getAttribute('href')).toBe('#/vendors/fake-b');
    // The meter is the one the Capacity screen draws, under the same name.
    expect(within(table).getByRole('meter', { name: 'fake-a learned limit' }).getAttribute('aria-valuenow')).toBe('24');
  });

  it('asks for this model only', async () => {
    const { calls } = await renderSettled({ routes: [...registry, ...capacity, ...spend], hash: '#/models/large-1' });
    const asked = calls.filter((c) => c.path === '/admin/v1/capacity');
    expect(asked.length).toBeGreaterThan(0);
    expect(asked.every((c) => c.query.get('model') === 'large-1')).toBe(true);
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
    expect(rows[2]).toMatch(/fake-c.*Fallback 1.*No limits.*Not measured/);
    expect(rows[2]).not.toMatch(/held/);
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
    expect([tierName(0), tierName(1), tierName(2)]).toEqual(['First choice', 'Fallback 1', 'Fallback 2']);
    expect(loadText({ concurrency: 7.2, in_flight: 2 } as never)).toBe('2 of 7.2 learned');
    expect(loadText({ concurrency: 24, in_flight: 9 } as never)).toBe('9 of 24 learned');
  });

  it('lists holds with their key, reason and time left, and the caller\'s action', () => {
    const now = Date.parse('2026-12-15T12:00:00Z');
    const { holds } = capacityAt(now);
    render(<HoldList holds={holds} now={new Date(now)} action={(h) => <button type="button">Release {h.vendor}</button>} />);
    const items = within(screen.getByRole('list', { name: 'Holds' })).getAllByRole('listitem').map((li) => li.textContent);
    expect(items).toEqual([
      'operator keybilling, since 2 min ago8 min leftRelease fake-c',
      `${TENANT_B_KEY}billing, since 6 min ago4 min leftRelease fake-a`,
    ]);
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
});
