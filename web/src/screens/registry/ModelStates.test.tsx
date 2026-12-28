// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { statusOf } from '../../ui/status';
import { fixtures as inbox, inboxItems, upstreamModelRoutes, upstreamModels } from '../inbox/fixtures';
import { fixtures as registry } from './fixtures';
import { type ModelState, stateText, stateTitle, UpstreamStatus } from './upstream';

// The tests run in Node; the app's types leave Node's out, so name the one global they set.
declare const process: { env: Record<string, string | undefined> };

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
// markOf is the status mark of a model's row: its tone, its name and its tooltip.
const markOf = (name: string) => {
  const i = rowOf(name).querySelector('.dtbl-ic [data-tone]');
  return [i?.getAttribute('data-tone'), i?.getAttribute('aria-label'), i?.getAttribute('title')];
};
// notice is the model page's amber upstream line, once the states are read.
const notice = async () => {
  await waitFor(() => expect(document.querySelector('.rg-upn')).not.toBeNull());
  return document.querySelector('.rg-upn') as HTMLElement;
};

describe('model upstream states', () => {
  // Twelve and fourteen hours east of UTC, where noon UTC is the next day, and eleven west.
  it.each(['Pacific/Auckland', 'Pacific/Kiritimati', 'Pacific/Pago_Pago'])('says the day a model retires as the catalog stores it, wherever the browser is: %s', (zone) => {
    const tz = process.env.TZ;
    process.env.TZ = zone;
    try {
      expect(stateText(s({ state: 'retiring', retires_at: '2027-01-04' }), NOW)).toBe('Retiring Jan 4');
      expect(stateText(s({ state: 'retiring', retires_at: '2026-12-31' }), NOW)).toBe('Retiring Dec 31');
      expect(stateText(s({ state: 'retiring', retires_at: '2026-12-01' }), NOW)).toBe('Retired Dec 1');
    } finally {
      if (tz === undefined) delete process.env.TZ;
      else process.env.TZ = tz;
    }
  });

  it('says each state in words', () => {
    expect(stateText(s({}))).toBe('Up to date');
    expect(stateText(s({ state: 'newer_version', newer: 'small-1-1214' }))).toBe('Newer version');
    expect(stateTitle(s({ state: 'newer_version', newer: 'small-1-1214', price_vendor: 'fake-b' }))).toBe('A newer version is out: small-1-1214');
    expect(stateTitle(s({ state: 'newer_version', newer: 'small-1-1214', vendor: 'fake-b', new_model: 'small-1-1214' })))
      .toBe('A newer version is out: small-1-1214, added as small-1-1214. Operations still use this model.');
    expect(stateText(s({ state: 'price_changed' }))).toBe('Price changed');
    expect(stateTitle(s({ state: 'price_changed' }))).toBe('A vendor changed the price of this model');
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

  it('shows a state per model on the list: the status mark first in the row, and the state in words', async () => {
    renderWithApp({ hash: '#/models', routes: [...upstreamModelRoutes(), ...registry] });
    await screen.findByText('Newer version');
    expect(screen.getByRole('columnheader', { name: 'Upstream' })).toBeTruthy();
    expect(within(upstreamOf('small-1')).getByText('Newer version').getAttribute('title')).toBe('A newer version is out: small-1-1214');
    expect(within(upstreamOf('large-1')).getByText('Price changed')).toBeTruthy();
    expect(within(upstreamOf('mid-1')).getByText(/^Retiring /)).toBeTruthy();
    expect(within(upstreamOf('small-2')).getByText('Up to date')).toBeTruthy();
    // The mark is the app's one status mark: its tone is statusOf's reading of the state as the API sends it, its
    // name the state in words, its tooltip the long form. The screen keeps no tone map of its own.
    expect(markOf('small-2')).toEqual([statusOf('up_to_date').tone, 'Up to date', 'Nothing new upstream']);
    expect(markOf('small-1')).toEqual([statusOf('newer_version').tone, 'Newer version', 'A newer version is out: small-1-1214']);
    expect(markOf('large-1').slice(0, 2)).toEqual([statusOf('price_changed').tone, 'Price changed']);
    // The mark's column is just before the name, under a header that is read and not drawn.
    expect(rowOf('small-1').querySelector('.dtbl-ic')?.nextElementSibling?.classList.contains('dtbl-title')).toBe(true);
    expect(screen.getByRole('columnheader', { name: 'Status' }).classList.contains('dtbl-ic')).toBe(true);
  });

  it.each([
    ['small-1', /^A newer version of small-1 is out: small-1-1214 at fake-b\./, 'new_version'],
    // No inbox answers here, so the line cannot name the vendor: it still reads as a sentence.
    ['large-1', /^A vendor changed the price of large-1\./, 'price_change'],
    ['mid-1', /^mid-1 (retires|retired) on /, 'retiring'],
  ])('says the state of %s in an amber line above Price, with a way to the inbox on its kind', async (model, words, kind) => {
    renderWithApp({ hash: `#/models/${model}`, routes: [...upstreamModelRoutes(), ...registry] });
    const line = await notice();
    // The kit's warning note: an amber box whose icon says what kind of line it is, the sentence in the text's color.
    expect(line.className).toBe('note warn rg-upn');
    expect(line.firstElementChild?.tagName.toLowerCase()).toBe('svg');
    expect(line.querySelector(':scope > span')?.textContent).toMatch(words);
    expect(line.nextElementSibling?.classList.contains('rg-top')).toBe(true);
    expect(within(line).getByRole('link', { name: 'Open in inbox' }).getAttribute('href')).toBe(`#/inbox?group=models&kind=${kind}`);
    expect(document.querySelector('header.hdr .hdr-facts')?.textContent).not.toContain('Upstream');
  });

  it('names the vendor that changed the price, from the inbox item behind the state, as a link to its page', async () => {
    renderWithApp({ hash: '#/models/large-1', routes: [...inbox, ...registry] });
    const row = await notice();
    await waitFor(() => expect(row.querySelector(':scope > span')?.textContent).toBe('fake-a changed the price of large-1.Open in inbox'));
    // The vendor is a name: the text face, and the kit's link. The model is this page's own: its name alone, in the
    // text face too, and no link.
    const vendor = within(row).getByRole('link', { name: 'fake-a' });
    expect([vendor.className, vendor.getAttribute('href')]).toEqual(['ent', '#/vendors/fake-a']);
    expect([...row.querySelectorAll('.nm')].map((m) => m.textContent)).toEqual(['large-1']);
    expect(row.querySelector('.mono')).toBeNull();
  });

  it('keeps each name and id of the line one piece with the mark that ends it, so none breaks at its hyphen on a phone', async () => {
    renderWithApp({ hash: '#/models/large-1', routes: [...inbox, ...registry] });
    const priced = await notice();
    await waitFor(() => expect(priced.querySelector(':scope > span')?.textContent).toBe('fake-a changed the price of large-1.Open in inbox'));
    // A piece goes to the next line whole (rg-whole, registry.css): "large-" over "1." is never read. The period
    // that ends the sentence is in the name's piece, so it never starts a line alone.
    const pieces = (line: HTMLElement) => [...line.querySelectorAll('.rg-whole')].map((w) => w.textContent);
    expect(pieces(priced)).toEqual(['fake-a', 'large-1.']);
    expect(priced.querySelector('.rg-whole .nm')!.textContent).toBe('large-1');
    cleanup();
    // The vendor's id of the newer version is an id, in the code font, and one piece as a name is.
    renderWithApp({ hash: '#/models/small-1', routes: [...upstreamModelRoutes(), ...registry] });
    const newer = await notice();
    expect(newer.querySelector(':scope > span')?.textContent).toMatch(/^A newer version of small-1 is out: small-1-1214 at fake-b\./);
    expect(pieces(newer)).toEqual(['small-1', 'small-1-1214', 'fake-b.']);
    expect(newer.querySelector('.rg-whole .mono')!.textContent).toBe('small-1-1214');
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
    expect(row.querySelector(':scope > span')?.textContent).toBe('A newer version of small-1 is out, added as model small-1-1214.Review switch');
    // Both are names, in the text face: the page's own model the name alone, the new one a link.
    expect([...row.querySelectorAll(':scope > span .mono')]).toEqual([]);
    expect(row.querySelector(':scope > span .nm')!.textContent).toBe('small-1');
    expect(within(row).getByRole('link', { name: 'small-1-1214' }).getAttribute('href')).toBe('#/models/small-1-1214');
  });

  it('gives a read person no Review switch', async () => {
    renderWithApp({ hash: '#/models/small-1', routes: [signedInAs('read'), ...upstreamModelRoutes(), ...registry] });
    const row = await notice();
    expect(within(row).getByRole('link', { name: 'Open in inbox' })).toBeTruthy();
    expect(within(row).queryByRole('link', { name: 'Review switch' })).toBeNull();
  });

  it("says the state beside the model page's title, the mark and its word", async () => {
    renderWithApp({ hash: '#/models/small-1', routes: [...upstreamModelRoutes(), ...registry] });
    await notice();
    const mark = document.querySelector('header.hdr .hdr-bar .si-w') as HTMLElement;
    expect([mark.getAttribute('data-tone'), mark.textContent, mark.getAttribute('title')])
      .toEqual([statusOf('newer_version').tone, 'Newer version', 'A newer version is out: small-1-1214']);
    expect(mark.previousElementSibling?.tagName).toBe('H1');
    // The line's actions are the kit's sentence link, which is not violet (styles/kit.css); the vendor it names is
    // the kit's entity link.
    expect([...(await notice()).querySelectorAll('a')].map((a) => [a.textContent, a.className]))
      .toEqual([['fake-b', 'ent'], ['Review switch', 'link rg-upn-a'], ['Open in inbox', 'link rg-upn-a']]);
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
    expect(rowOf('small-1').querySelector('.dtbl-ic')!.childElementCount).toBe(0);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('says a state that needs a look in plain words and up to date faint: the mark carries the tone, not a pill', async () => {
    renderWithApp({ hash: '#/models', routes: [...upstreamModelRoutes(), ...registry] });
    await screen.findByText('Newer version');
    expect(within(upstreamOf('small-1')).getByText('Newer version').className).toBe('');
    expect(within(upstreamOf('large-1')).getByText('Price changed').className).toBe('');
    expect(within(upstreamOf('small-2')).getByText('Up to date').className).toBe('faint');
    expect(upstreamOf('small-1').querySelector('.pill')).toBeNull();
  });

  it('draws the empty ring for a model the upstream pass has no state for', () => {
    const { container } = render(<UpstreamStatus />);
    const i = container.querySelector('[data-tone]')!;
    expect([i.getAttribute('data-tone'), i.getAttribute('aria-label')]).toEqual(['none', 'Not checked upstream']);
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
    expect(document.querySelector('header.hdr .si-w')?.textContent).toBe('Up to date');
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
    expect(document.querySelector('header.hdr .si-w')).toBeNull();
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
