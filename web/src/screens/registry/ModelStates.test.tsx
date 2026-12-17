// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { inboxItems, upstreamModelRoutes, upstreamModels } from '../inbox/fixtures';
import { fixtures as registry } from './fixtures';
import { type ModelState, stateText, stateTitle } from './upstream';

const s = (over: Partial<ModelState>): ModelState => ({
  model: 'small-1', state: 'up_to_date', item_id: '', retires_at: '', newer: '', price: 'follows', price_vendor: 'fake-b', vendor: '', new_model: '',
  ...over,
});
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
const NOW = new Date('2026-12-16T10:00:00Z');
const rowOf = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;
// upstreamOf is the Upstream cell of a model's row.
const upstreamOf = (name: string) => [...rowOf(name).querySelectorAll('td')].pop() as HTMLElement;
// notice is the model page's amber upstream line, once the states are read.
const notice = async () => {
  await waitFor(() => expect(document.querySelector('.rg-upn')).not.toBeNull());
  return document.querySelector('.rg-upn') as HTMLElement;
};

describe('model upstream states', () => {
  it('says each state in words', () => {
    expect(stateText(s({}))).toBe('Up to date');
    expect(stateText(s({ state: 'newer_version', newer: 'small-1-1214' }))).toBe('Newer version');
    expect(stateTitle(s({ state: 'newer_version', newer: 'small-1-1214', price_vendor: 'fake-b' }))).toBe('A newer version is out: small-1-1214');
    expect(stateTitle(s({ state: 'newer_version', newer: 'small-1-1214', vendor: 'fake-b', new_model: 'small-1-1214' })))
      .toBe('A newer version is out: small-1-1214, added as small-1-1214. Operations still use this model.');
    expect(stateText(s({ state: 'price_changed' }))).toBe('Price changed');
    expect(stateTitle(s({ state: 'price_changed' }))).toBe('A vendor changed the price calls to this model bill');
    expect(stateText(s({ state: 'retiring', retires_at: '2027-01-04' }), NOW)).toBe('Retiring Jan 4');
    expect(stateTitle(s({ state: 'retiring', retires_at: '2027-01-04' }), NOW)).toBe('Retires on 2027-01-04');
    expect(stateText(s({ state: 'retiring', retires_at: '' }))).toBe('Retiring');
  });

  // The server lists a retire date that has passed as retiring too: the words say it is gone.
  it('says a model whose date has passed retired', () => {
    expect(stateText(s({ state: 'retiring', retires_at: '2026-11-01' }), NOW)).toBe('Retired Nov 1');
    expect(stateTitle(s({ state: 'retiring', retires_at: '2026-11-01' }), NOW)).toBe('Retired on 2026-11-01');
    // the day itself still reads retiring: the date is a UTC day and the model serves until it ends
    expect(stateText(s({ state: 'retiring', retires_at: '2026-12-16' }), NOW)).toBe('Retiring Dec 16');
    expect(stateTitle(s({ state: 'retiring', retires_at: '2026-12-16' }), NOW)).toBe('Retires on 2026-12-16');
  });

  it('shows a state per model on the list', async () => {
    renderWithApp({ hash: '#/models', routes: [...upstreamModelRoutes(), ...registry] });
    await screen.findByText('Newer version');
    expect(screen.getByRole('columnheader', { name: 'Upstream' })).toBeTruthy();
    expect(within(upstreamOf('small-1')).getByText('Newer version').getAttribute('title')).toBe('A newer version is out: small-1-1214');
    expect(within(upstreamOf('large-1')).getByText('Price changed')).toBeTruthy();
    expect(within(upstreamOf('mid-1')).getByText(/^Retiring /)).toBeTruthy();
    expect(within(upstreamOf('small-2')).getByText('Up to date')).toBeTruthy();
  });

  it.each([
    ['small-1', /^A newer version of small-1 is out: small-1-1214 at fake-b\./, 'new_version'],
    ['large-1', /^A vendor changed the price calls to large-1 bill\./, 'price_change'],
    ['mid-1', /^mid-1 (retires|retired) on /, 'retiring'],
  ])('says the state of %s in an amber line above Price, with a way to the inbox on its kind', async (model, words, kind) => {
    renderWithApp({ hash: `#/models/${model}`, routes: [...upstreamModelRoutes(), ...registry] });
    const line = await notice();
    expect(line.classList.contains('rg-unmet')).toBe(true);
    expect(line.querySelector('.rg-unmet-h')?.textContent).toMatch(words);
    expect(line.nextElementSibling?.classList.contains('rg-top')).toBe(true);
    expect(within(line).getByRole('link', { name: 'Open in inbox' }).getAttribute('href')).toBe(`#/inbox?group=models&kind=${kind}`);
    expect(document.querySelector('.props')?.textContent).not.toContain('Upstream');
  });

  it('gives a change person Review switch to the newer version, and the inbox only while an item waits', async () => {
    renderWithApp({ hash: '#/models/small-1', routes: [signedInAs('change'), ...upstreamModelRoutes(), ...registry] });
    const row = await notice();
    expect((await within(row).findByRole('link', { name: 'Review switch' })).getAttribute('href'))
      .toBe('#/replace?from=small-1&vendor=fake-b&vendor_model=small-1-1214');
    expect(within(row).getByRole('link', { name: 'Open in inbox' })).toBeTruthy();
  });

  it('switches to the model added for the newer version, with no inbox link once no item waits', async () => {
    const added: FixtureRoute = {
      method: 'GET', path: '/admin/v1/upstream/models',
      reply: () => ({ body: { models: [s({ state: 'newer_version', newer: 'small-1-1214', vendor: 'fake-b', new_model: 'small-1-1214',
        price: 'set_by_hand', price_vendor: '' })] } }),
    };
    renderWithApp({ hash: '#/models/small-1', routes: [signedInAs('change'), added, ...registry] });
    const row = await notice();
    expect((await within(row).findByRole('link', { name: 'Review switch' })).getAttribute('href')).toBe('#/replace?from=small-1&to=small-1-1214');
    expect(within(row).queryByRole('link', { name: 'Open in inbox' })).toBeNull();
    // The line names the model bobr added, not the vendor's id at a vendor.
    expect(row.querySelector('.rg-unmet-h')?.textContent).toBe('A newer version of small-1 is out, added as model small-1-1214.Review switch');
    expect([...row.querySelectorAll('.rg-unmet-h .mono')].map((m) => m.textContent)).toEqual(['small-1', 'small-1-1214']);
  });

  it('gives a read person no Review switch', async () => {
    renderWithApp({ hash: '#/models/small-1', routes: [signedInAs('read'), ...upstreamModelRoutes(), ...registry] });
    const row = await notice();
    expect(within(row).getByRole('link', { name: 'Open in inbox' })).toBeTruthy();
    expect(within(row).queryByRole('link', { name: 'Review switch' })).toBeNull();
  });

  it('leaves the column empty when the route fails', async () => {
    let answered = false;
    const down: FixtureRoute = {
      method: 'GET', path: '/admin/v1/upstream/models',
      reply: () => {
        answered = true;
        return { status: 500, body: { error: { code: 'internal', message: 'down' } } };
      },
    };
    renderWithApp({ hash: '#/models', routes: [down, ...registry] });
    await screen.findByRole('link', { name: 'small-1' });
    await waitFor(() => expect(answered).toBe(true));
    await act(async () => {}); // the failed answer reaches the page
    expect(screen.getByRole('columnheader', { name: 'Upstream' })).toBeTruthy();
    expect(screen.queryByText('Up to date')).toBeNull();
    expect(upstreamOf('small-1').querySelector('.dtbl-v')!.textContent).toBe('–');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('marks a newer version grey, a price change and a retirement amber, and leaves up to date plain', async () => {
    renderWithApp({ hash: '#/models', routes: [...upstreamModelRoutes(), ...registry] });
    await screen.findByText('Newer version');
    expect(within(rowOf('small-1')).getByText('Newer version').className).toBe('pill nt');
    expect(within(rowOf('large-1')).getByText('Price changed').className).toBe('pill am');
    expect(within(rowOf('mid-1')).getByText(/^Retiring /).className).toBe('pill am');
    expect(within(rowOf('small-2')).getByText('Up to date').className).toBe('faint');
  });

  it('reads the states once for the whole list', async () => {
    const { calls } = renderWithApp({ hash: '#/models', routes: [...upstreamModelRoutes(), ...registry] });
    await screen.findByText('Newer version');
    expect(calls.filter((c) => c.path === '/admin/v1/upstream/models')).toHaveLength(1);
  });

  it('draws no upstream line for an up to date model', async () => {
    const { calls } = renderWithApp({ hash: '#/models/small-2', routes: [...upstreamModelRoutes(), ...registry] });
    await screen.findByText('Types');
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/upstream/models')).toBe(true));
    await act(async () => {}); // the answer reaches the page
    expect(document.querySelector('.rg-upn')).toBeNull();
    expect(screen.queryByText('Upstream')).toBeNull();
  });

  it('keeps the model page whole when the route fails', async () => {
    let answered = false;
    const down: FixtureRoute = {
      method: 'GET', path: '/admin/v1/upstream/models',
      reply: () => {
        answered = true;
        return { status: 404, body: { error: { code: 'not_found', message: 'no such route' } } };
      },
    };
    renderWithApp({ hash: '#/models/small-1', routes: [down, ...registry] });
    await screen.findByText('Types');
    await waitFor(() => expect(answered).toBe(true));
    await act(async () => {});
    expect(screen.queryByText('Upstream')).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open in inbox' })).toBeNull();
    expect(screen.getByText('Updated')).toBeTruthy();
    expect(document.querySelector('.rg-upn')).toBeNull();
    // the registry's test routes answer no live load, which says so on its own; nothing says the upstream read failed
    expect(screen.queryAllByRole('alert').filter((a) => a.textContent?.includes('no such route'))).toEqual([]);
  });

  // The demo's answer names the open inbox items it stands for, so the list and the inbox tell one story.
  it('answers the demo from the open inbox items', () => {
    const now = new Date();
    const items = new Map(inboxItems(now).map((it) => [it.id, it]));
    const rows = upstreamModels([...items.values()]);
    for (const r of rows.filter((r) => r.item_id)) {
      const it = items.get(r.item_id);
      expect(it?.state, r.item_id).toBe('open');
      expect(it?.model).toBe(r.model);
    }
    const mid = rows.find((r) => r.model === 'mid-1')!;
    expect(items.get(`retiring:mid-1:${mid.retires_at}`)?.state).toBe('open');
    // large-1's price change says its price was set by hand; the row says the same.
    const large = rows.find((r) => r.model === 'large-1')!;
    expect(items.get(large.item_id)?.set_by_hand).toBe(true);
    expect([large.price, large.price_vendor]).toEqual(['set_by_hand', '']);
  });
});
