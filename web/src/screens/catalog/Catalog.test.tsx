// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { recent } from '../../shell/recent';
import { renderWithApp } from '../../test/render';
import { windowOf } from '../../test/window';
import { dayText } from './catalog';
import { fixtures as registry } from '../registry/fixtures';
import { diffAnswer, fixtures, identityAnswer, modelsAnswer } from './fixtures';

const MODELS = '/admin/v1/catalog/models';
const DIFF = '/admin/v1/catalog/diff';
const WEEK = 7 * 86400 * 1000;

const asked = (calls: ApiRequest[], path: string) => calls.filter((c) => c.path === path).map((c) => c.query);
const diffReply = (reply: FixtureRoute['reply']): FixtureRoute => ({ method: 'GET', path: DIFF, reply });
const notFound = (message: string) => ({ status: 404, body: { error: { code: 'not_found', message } } });
// listed is the identities of the list's rows, in order.
const listed = () => screen.getAllByRole('link', { name: /^[a-z]+\/[a-z]+-\d$/ }).map((a) => a.textContent);
// cells is what a row of the kit's table says: its name, then each value; an empty one is the table's dash.
const cells = (row: HTMLElement) => [...row.querySelectorAll('th, td')].map((c) => c.querySelector('.dtbl-v, .dtbl-n, .dtbl-link')?.textContent ?? c.textContent);
// OFFER_PHONE is where an offer's row puts its name and its status on a phone: the name is the row's title, the
// status the cell at the end of the first line.
const OFFER_PHONE = (row: HTMLElement) => [row.querySelector('th')!.className.replace(/dtbl-title|dtbl-cut|\s/g, ''), row.querySelectorAll('td')[6].className];
// rowOf is the table row of an identity.
const rowOf = (id: string) => within(screen.getByRole('table', { name: 'Identities' })).getByRole('link', { name: id }).closest('tr')!;
// loaded is what the list's footer counts.
const loaded = () => document.querySelector('.lbody-foot [role="status"]')?.textContent;

describe('catalog list', () => {
  it('leaves out what the identity\'s page says where the window has no room: the release day and the context under 1280px, the family under 1152px', async () => {
    const w = windowOf(1280);
    try {
      renderWithApp({ routes: [...fixtures, ...registry], hash: '#/catalog' });
      await screen.findByRole('table', { name: 'Identities' });
      const has = (name: RegExp) => within(screen.getByRole('table', { name: 'Identities' })).queryByRole('columnheader', { name }) !== null;
      const shown = () => [/^Family/, /^Released/, /^Context/].map(has);
      expect(shown()).toEqual([true, true, true]);
      w.resize(1279);
      expect(shown()).toEqual([true, false, false]);
      w.resize(1151);
      expect(shown()).toEqual([false, false, false]);
      // The identity, who lists it, the project's model of it and its price stay at every width.
      expect([/^Identity/, /^Vendors/, /^Your model/, /^In, per 1M/].map(has)).toEqual([true, true, true, true]);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('opens as Models > Catalog > Identities', async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Models' }).getAttribute('aria-current')).toBe('page');
    expect(within(screen.getByRole('navigation', { name: 'Models' })).getByRole('link', { name: /^Catalog( \d+)?$/ }).getAttribute('aria-current')).toBe('page');
    // Families and Review are tabs of Models, the one way to them: the catalog draws no switch of its own, neither
    // a second row of tabs nor a scope in its toolbar.
    expect(screen.queryByRole('navigation', { name: 'Catalog' })).toBeNull();
    expect(within(screen.getByRole('toolbar', { name: 'Identities' })).queryByRole('group', { name: 'Catalog' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Families' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Review' })).toBeNull();
    await screen.findByRole('link', { name: 'acme/swift-4' });
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2', 'acme/swift-3', 'acme/swift-4', 'nimbus/cirrus-1']);
    expect(screen.getByRole('link', { name: 'acme/swift-3' }).getAttribute('href')).toBe('#/catalog/acme/swift-3');
    // The status is a mark first in the row, its word the mark's name. A row that is not Available says so in a chip too.
    const row = rowOf('nimbus/cirrus-1');
    expect(within(row).getByRole('img', { name: 'Preview' })).toBeTruthy();
    expect(within(row).getByText('Preview')).toBeTruthy();
    // The release date is written as the app writes a date, the stored day in its hover.
    expect(cells(row as HTMLElement).filter((c) => c && c !== '–')).toEqual(['nimbus/cirrus-1', 'nimbus/cirrus', dayText('2026-10-02'), '128k']);
    expect(within(row).getByText(dayText('2026-10-02')).getAttribute('title')).toBe('2026-10-02');
    // A catalog family is the chip a model's own page draws for it: its icon, the name in the code font, and a
    // link to the catalog filtered by it.
    const family = within(row).getByRole('link', { name: 'Catalog family nimbus/cirrus' });
    expect([family.getAttribute('href'), family.textContent, family.querySelector('svg') !== null]).toEqual(['#/catalog?family=nimbus%2Fcirrus', 'nimbus/cirrus', true]);
    expect(['chip', 'ol', 'mono'].every((c) => family.classList.contains(c))).toBe(true);
    const ga = rowOf('acme/swift-1');
    expect(within(ga).getByRole('img', { name: 'Available' })).toBeTruthy();
    expect(within(ga).queryByText('Available')).toBeNull();
    // An identity is the row's link, in the code font; a long one is cut by the table, whole in its tooltip.
    const name = within(ga).getByRole('rowheader');
    expect(name.classList.contains('mono')).toBe(true);
    expect(name.getAttribute('title')).toBe('acme/swift-1');
    // The chip is outside the link, so the link is named by the identity alone.
    expect(within(row).getByRole('link', { name: 'nimbus/cirrus-1' }).textContent).toBe('nimbus/cirrus-1');
    // The list creates nothing: no filled button on the page.
    expect(screen.getByRole('main').querySelector('.btn.pri')).toBeNull();
  });

  // What the project has of each identity: the vendors of its own that list it, the model of its own that is it,
  // and what that model bills. The list's own answer holds none of it, so a row says only what the project's data has.
  it("shows the project's vendors that list an identity, its own model of it and that model's price", async () => {
    renderWithApp({ routes: [...fixtures, ...registry], hash: '#/catalog' });
    const table = await screen.findByRole('table', { name: 'Identities' });
    await within(table).findByRole('link', { name: 'large-1' });
    // A header's help mark says what the column is; the name is what comes before it.
    const heads = [...table.querySelectorAll('tr.dtbl-hd > th')].map((h) => h.textContent?.replace(/Help.*$/, ''));
    expect(heads).toEqual(['Status', 'Identity', 'Family', 'Vendors', 'Your model', 'In, per 1M', 'Out, per 1M', 'Released', 'Context']);
    const at = (id: string, header: string) => rowOf(id).children[heads.indexOf(header)] as HTMLElement;
    // acme/swift-3 is large-1, which three vendors of the project list. A row names the first two and counts the
    // rest, so the list fits a 1280px window however many vendors list an identity; the count names them.
    const vendors = within(at('acme/swift-3', 'Vendors')).getAllByRole('link');
    expect(vendors.map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['fake-a', '#/vendors/fake-a'], ['fake-b', '#/vendors/fake-b'],
    ]);
    const rest = within(at('acme/swift-3', 'Vendors')).getByLabelText('1 more vendor: fake-c');
    expect([rest.textContent, rest.getAttribute('title')]).toEqual(['+1', 'fake-c']);
    // The count is the kit's ring chip, as the tags before it are.
    expect([...rest.classList]).toEqual(['chip', 'ol']);
    // Each is the kit's tag for its kind, as the Models list draws a route's vendors and every list a model.
    expect(vendors.every((a) => a.classList.contains('chip') && a.classList.contains('ol') && a.querySelector('svg') !== null)).toBe(true);
    const model = within(at('acme/swift-3', 'Your model')).getByRole('link', { name: 'large-1' });
    expect([model.getAttribute('href'), model.classList.contains('chip')]).toEqual(['#/models/large-1', true]);
    // The price is the model's, a plain number at the right, in the Models list's own words and rounding.
    const value = (id: string, header: string) => at(id, header).querySelector('.dtbl-v')?.textContent ?? at(id, header).textContent;
    expect([value('acme/swift-3', 'In, per 1M'), value('acme/swift-3', 'Out, per 1M')]).toEqual(['$3.00', '$15.00']);
    expect(at('acme/swift-3', 'In, per 1M').classList.contains('r')).toBe(true);
    expect(at('acme/swift-3', 'In, per 1M').querySelector('.chip')).toBeNull();
    // An identity no model of the project is has vendors and no model: its price is on its own page, with the offers.
    expect(within(at('acme/swift-4', 'Vendors')).getAllByRole('link').map((a) => a.textContent)).toEqual(['fake-a']);
    expect([value('acme/swift-4', 'Your model'), value('acme/swift-4', 'In, per 1M')]).toEqual(['–', '–']);
    // fake-a dropped acme/swift-2 from its list, and nothing of the project lists acme/swift-1.
    expect([value('acme/swift-2', 'Vendors'), value('acme/swift-1', 'Vendors')]).toEqual(['–', '–']);
    expect(within(at('nimbus/cirrus-1', 'Vendors')).getAllByRole('link').map((a) => a.textContent)).toEqual(['fake-c']);
    // A day with its year stays on one line beside those columns: the row is one line at 1280px.
    expect(at('acme/swift-1', 'Released').querySelector('.ct-day')?.textContent).toBe('Dec 1, 2025');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/catalog.css`, 'utf8');
    expect(css).toContain('.ct .ct-day{white-space:nowrap}');
    expect(css).toContain('.ct .ct-tags{display:inline-flex;align-items:center;gap:4px;white-space:nowrap}');
  });

  it('keeps a phone row to two lines: the model joins the family and the context, the vendors and the price stay off', async () => {
    renderWithApp({ routes: [...fixtures, ...registry], hash: '#/catalog' });
    const table = await screen.findByRole('table', { name: 'Identities' });
    expect([...table.querySelectorAll('tr.dtbl-hd > th.hide-phone')].map((h) => h.textContent?.replace(/Help.*$/, ''))).toEqual(['Vendors', 'In, per 1M', 'Out, per 1M']);
    expect(within(screen.getByRole('columnheader', { name: /^Vendors/ })).getByText('The vendors of this project whose own list has the identity now.')).toBeTruthy();
  });

  it('leaves those cells empty, and keeps the list, when the project cannot be read', async () => {
    const down = (path: string): FixtureRoute => ({ method: 'GET', path, reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'down' } } }) });
    renderWithApp({ routes: [down('/admin/v1/catalog/listings'), down('/admin/v1/objects/model'), ...fixtures, ...registry], hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-3' });
    expect(listed()).toHaveLength(5);
    expect(cells(rowOf('acme/swift-3') as HTMLElement).filter((c) => c && c !== '–')).toEqual(['acme/swift-3', 'acme/swift', dayText('2026-11-20'), '200k']);
  });

  it('sends the search and the filters from the address', async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/catalog?q=swift&lab=acme&status=ga' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    expect(Object.fromEntries(asked(calls, MODELS)[0])).toEqual({ q: 'swift', lab: 'acme', status: 'ga', limit: '50' });
    expect(screen.queryByRole('link', { name: 'nimbus/cirrus-1' })).toBeNull();
    // The free text is in the search field; each field's value is a chip of the filter builder.
    expect((screen.getByLabelText('Search the catalog') as HTMLInputElement).value).toBe('swift');
    const bar = screen.getByRole('toolbar', { name: 'Identities' });
    expect(within(bar).getByRole('button', { name: 'Remove filter: Lab is acme' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Remove filter: Status is Available' })).toBeTruthy();
  });

  it('writes a new search into the address', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
    await screen.findByRole('link', { name: 'nimbus/cirrus-1' });
    await user.type(screen.getByLabelText('Search the catalog'), 'provider:fake-a swift{Enter}');
    await waitFor(() => expect(screen.queryByRole('link', { name: 'nimbus/cirrus-1' })).toBeNull());
    expect(window.location.hash).toContain('provider=fake-a');
    expect(window.location.hash).toContain('q=swift');
    const last = asked(calls, MODELS).at(-1)!;
    expect(last.get('provider')).toBe('fake-a');
    expect(last.get('q')).toBe('swift');
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2', 'acme/swift-3', 'acme/swift-4']);
    expect((screen.getByLabelText('Search the catalog') as HTMLInputElement).value).toBe('swift');
  });

  it('leads to Families and Review from the tabs of Models, at the addresses the old switch had', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    const tabs = within(screen.getByRole('navigation', { name: 'Models' }));
    expect(['Catalog', 'Families', 'Review'].map((t) => tabs.getByRole('link', { name: new RegExp(`^${t}( \\d+)?$`) }).getAttribute('href')))
      .toEqual(['#/catalog', '#/families', '#/review']);
    await user.click(tabs.getByRole('link', { name: /^Families( \d+)?$/ }));
    await waitFor(() => expect(window.location.hash).toBe('#/families'));
  });

  it('asks the server when the search is settled, not while it is typed', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    await user.type(screen.getByLabelText('Search the catalog'), 'cirrus');
    expect(window.location.hash).toBe('#/catalog');
    expect(asked(calls, MODELS)).toHaveLength(1);
    await user.keyboard('{Enter}');
    await waitFor(() => expect(window.location.hash).toBe('#/catalog?q=cirrus'));
    await waitFor(() => expect(listed()).toEqual(['nimbus/cirrus-1']));
    expect(asked(calls, MODELS)).toHaveLength(2);
    expect(asked(calls, MODELS).at(-1)!.get('q')).toBe('cirrus');
  });

  it('removes a field from the address when its chip is removed', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: '#/catalog?q=swift&lab=acme&status=ga' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    await user.click(screen.getByRole('button', { name: 'Remove filter: Status is Available' }));
    await waitFor(() => expect(window.location.hash).not.toContain('status='));
    expect(window.location.hash).toContain('lab=acme');
    expect(window.location.hash).toContain('q=swift');
    await waitFor(() => expect(asked(calls, MODELS).at(-1)!.get('status')).toBeNull());
  });

  it('takes a status by its word, and says under the field why a term is refused', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    const field = screen.getByLabelText('Search the catalog');
    await user.type(field, 'status:beta{Enter}');
    expect((await screen.findByRole('alert')).textContent).toBe('Status takes Available, Preview, Deprecated or Retired.');
    expect(window.location.hash).toBe('#/catalog');
    for (const loose of ['-lab:acme', 'lab:a,b', 'lab:ac*', 'lab:a lab:b']) {
      await user.clear(field);
      await user.type(field, `${loose}{Enter}`);
      expect((await screen.findByRole('alert')).textContent).toBe('The catalog filters by one exact value, such as lab:acme.');
      expect(window.location.hash).toBe('#/catalog');
    }
    await user.clear(field);
    await user.type(field, 'status:Preview{Enter}');
    await waitFor(() => expect(window.location.hash).toBe('#/catalog?status=preview'));
    expect(screen.queryByRole('alert')).toBeNull();
    expect((field as HTMLInputElement).value).toBe('');
    await waitFor(() => expect(listed()).toEqual(['nimbus/cirrus-1']));
  });

  it('searches a word before a colon that is no field as text', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    await user.type(screen.getByLabelText('Search the catalog'), 'color:red{Enter}');
    await waitFor(() => expect(asked(calls, MODELS).at(-1)!.get('q')).toBe('color:red'));
    expect(screen.queryByRole('alert')).toBeNull();
    expect((screen.getByLabelText('Search the catalog') as HTMLInputElement).value).toBe('color:red');
  });

  it('hides a column from the columns menu and remembers it', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    const table = screen.getByRole('table', { name: 'Identities' });
    expect(within(table).getByRole('columnheader', { name: 'Family' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const menu = screen.getByRole('dialog', { name: 'Columns' });
    await user.click(within(menu).getByRole('checkbox', { name: 'Family' }));
    expect(within(table).queryByRole('columnheader', { name: 'Family' })).toBeNull();
    expect(localStorage.getItem('bobr-cols:catalog')).toContain('family');
    // The status and the identity are listed, ticked, and cannot be hidden.
    expect((within(menu).getByRole('checkbox', { name: 'Identity' }) as HTMLInputElement).disabled).toBe(true);
    expect((within(menu).getByRole('checkbox', { name: 'Status' }) as HTMLInputElement).disabled).toBe(true);
    expect(screen.getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
  });

  it('opens an identity from anywhere on its row', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    await user.click(within(rowOf('acme/swift-2')).getByText(dayText('2026-06-01')));
    await waitFor(() => expect(window.location.hash).toBe('#/catalog/acme/swift-2'));
  });

  it('counts the rows loaded in the footer', async () => {
    const paged: FixtureRoute = { method: 'GET', path: MODELS, reply: (req) => ({ body: modelsAnswer(req.query, 2) }) };
    const { user } = renderWithApp({ routes: [paged, ...fixtures], hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-2' });
    expect(loaded()).toBe('2 loaded');
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await screen.findByRole('link', { name: 'acme/swift-4' });
    expect(loaded()).toBe('4 loaded');
    // With every page here the footer says what the rows are.
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await screen.findByRole('link', { name: 'nimbus/cirrus-1' });
    expect(loaded()).toBe('5 identities');
  });

  it('names in its help only the typed filter the server takes', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    await user.click(screen.getByRole('button', { name: 'Search help' }));
    const help = screen.getByRole('dialog', { name: 'Search help' });
    expect([...help.querySelectorAll('dt')].map((t) => t.textContent)).toEqual(['key:value']);
  });

  it('keeps the rows when a later page fails, and asks for that page again', async () => {
    let down = true;
    const paged: FixtureRoute = {
      method: 'GET', path: MODELS,
      reply: (req) => (req.query.get('cursor') && down
        ? { status: 503, body: { error: { code: 'unavailable', message: 'the catalog store is down' } } }
        : { body: modelsAnswer(req.query, 2) }),
    };
    const { calls, user } = renderWithApp({ routes: [paged, ...fixtures], hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-2' });
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(document.querySelector('.lbody-foot [role="alert"]')?.textContent).toBe('the catalog store is down'));
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2']);
    down = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await screen.findByRole('link', { name: 'acme/swift-4' });
    const asks = asked(calls, MODELS);
    expect(asks.at(-1)!.get('cursor')).toBe(asks.at(-2)!.get('cursor'));
  });

  it('reads a status as the whole app does: a retired identity is off, not a warning', async () => {
    const retired: FixtureRoute = {
      method: 'GET', path: MODELS,
      reply: (req) => {
        const answer = modelsAnswer(req.query);
        return { body: { ...answer, models: answer.models.map((m) => (m.id === 'acme/swift-1' ? { ...m, status: 'retired' } : m)) } };
      },
    };
    renderWithApp({ routes: [retired, ...fixtures], hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    const tone = (id: string, word: string) => within(rowOf(id)).getByRole('img', { name: word }).getAttribute('data-tone');
    expect(tone('acme/swift-1', 'Retired')).toBe('off');
    expect(within(rowOf('acme/swift-1')).getByText('Retired')).toBeTruthy();
    expect(tone('acme/swift-2', 'Available')).toBe('ok');
    expect(tone('nimbus/cirrus-1', 'Preview')).toBe('warn');
  });

  it('loads more with the cursor', async () => {
    const paged: FixtureRoute = { method: 'GET', path: MODELS, reply: (req) => ({ body: modelsAnswer(req.query, 2) }) };
    const { calls, user } = renderWithApp({ routes: [paged, ...fixtures], hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-2' });
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2']);
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await screen.findByRole('link', { name: 'acme/swift-4' });
    const [first, more] = asked(calls, MODELS);
    expect(first.get('cursor')).toBeNull();
    expect(more.get('cursor')).toBe(modelsAnswer(first, 2).next_cursor);
    expect(more.get('limit')).toBe('50');
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2', 'acme/swift-3', 'acme/swift-4']);
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await screen.findByRole('link', { name: 'nimbus/cirrus-1' });
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('offers Try again only when asking again can help', async () => {
    const refused: FixtureRoute = {
      method: 'GET', path: MODELS,
      reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'status is ga, preview, deprecated or retired' } } }),
    };
    renderWithApp({ routes: [refused, ...fixtures], hash: '#/catalog?status=beta' });
    expect(await screen.findByText('status is ga, preview, deprecated or retired')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    cleanup();

    const down: FixtureRoute = { method: 'GET', path: MODELS, reply: () => ({ status: 503, body: { error: { code: 'unavailable', message: 'the catalog store is down' } } }) };
    renderWithApp({ routes: [down, ...fixtures], hash: '#/catalog' });
    expect(await screen.findByText('the catalog store is down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('says when the catalog is empty and when nothing matches', async () => {
    const empty: FixtureRoute = { method: 'GET', path: MODELS, reply: (req) => ({ body: modelsAnswer(req.query, 50, []) }) };
    renderWithApp({ routes: [empty, ...fixtures], hash: '#/catalog' });
    const box = (await screen.findByText('The catalog is empty')).closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(box.textContent).toContain('The catalog fills when bobr checks its sources, and someone with the change role can check them now.');
    const upstream = within(box).getByRole('link', { name: 'Open Upstream changes' });
    expect(upstream.getAttribute('href')).toBe('#/upstream');
    // The way forward is another page, not a create: an outline button, and no filled one.
    expect(upstream.className).toBe('btn out');
    expect(screen.getByRole('main').querySelector('.btn.pri')).toBeNull();
    expect(box.textContent).not.toContain('bobr catalog');
    // The toolbar stays over an empty catalog, and so do the tabs of Models, the way to Families and Review.
    expect(screen.getByRole('toolbar', { name: 'Identities' })).toBeTruthy();
    expect(within(screen.getByRole('navigation', { name: 'Models' })).getByRole('link', { name: /^Families( \d+)?$/ }).getAttribute('href')).toBe('#/families');
    cleanup();
    const { user } = renderWithApp({ routes: fixtures, hash: '#/catalog?q=nothing-like-it' });
    const none = (await screen.findByText('No identities match')).closest('.empty') as HTMLElement;
    expect(none.querySelector('.empty-i')).toBeTruthy();
    expect(screen.queryByText('The catalog is empty')).toBeNull();
    expect((screen.getByLabelText('Search the catalog') as HTMLInputElement).value).toBe('nothing-like-it');
    // Clear filters empties the search and the fields and lists the whole catalog again.
    await user.click(within(none).getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.hash).toBe('#/catalog'));
    await screen.findByRole('link', { name: 'acme/swift-1' });
    expect((screen.getByLabelText('Search the catalog') as HTMLInputElement).value).toBe('');
  });
});

describe('the order of the catalog list', () => {
  const sortButton = (name: string) => within(screen.getByRole('columnheader', { name: new RegExp(`^${name}`) })).getByRole('button');
  // sorted is the header the table sorts by, and which way.
  const sorted = () => [...document.querySelectorAll('.ct-list th[aria-sort]')]
    .filter((th) => th.getAttribute('aria-sort') !== 'none').map((th) => [th.textContent, th.getAttribute('aria-sort')]);

  it('sorts by Released and by Context once the whole list is loaded, and writes the order in the address', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
    await screen.findByRole('link', { name: 'acme/swift-4' });
    // The server's order first: no order in the address and no sorted header.
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2', 'acme/swift-3', 'acme/swift-4', 'nimbus/cirrus-1']);
    expect(sorted()).toEqual([]);
    // The newest release first on the first press, as a time sorts on the Traces list.
    await user.click(sortButton('Released'));
    await waitFor(() => expect(window.location.hash).toBe('#/catalog?order=-released'));
    expect(listed()).toEqual(['acme/swift-4', 'acme/swift-3', 'nimbus/cirrus-1', 'acme/swift-2', 'acme/swift-1']);
    expect(sorted()).toEqual([['Released', 'descending']]);
    await user.click(sortButton('Released'));
    await waitFor(() => expect(window.location.hash).toBe('#/catalog?order=released'));
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2', 'nimbus/cirrus-1', 'acme/swift-3', 'acme/swift-4']);
    // The largest context first.
    await user.click(sortButton('Context'));
    await waitFor(() => expect(window.location.hash).toBe('#/catalog?order=-context'));
    expect(listed().at(-1)).toBe('nimbus/cirrus-1');
    // The identity and the family have no sort: the server's order is theirs.
    expect(within(screen.getByRole('columnheader', { name: 'Identity' })).queryByRole('button')).toBeNull();
  });

  it('opens in the order the address names, keeps it when the filter changes, and reads an order it does not know as none', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/catalog?order=-released&lab=acme' });
    await screen.findByRole('link', { name: 'acme/swift-4' });
    expect(listed()).toEqual(['acme/swift-4', 'acme/swift-3', 'acme/swift-2', 'acme/swift-1']);
    await user.click(screen.getByRole('button', { name: 'Remove filter: Lab is acme' }));
    await screen.findByRole('link', { name: 'nimbus/cirrus-1' });
    expect(window.location.hash).toBe('#/catalog?order=-released');
    expect(listed()[0]).toBe('acme/swift-4');
    cleanup();
    renderWithApp({ routes: fixtures, hash: '#/catalog?order=-name' });
    await screen.findByRole('link', { name: 'acme/swift-4' });
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2', 'acme/swift-3', 'acme/swift-4', 'nimbus/cirrus-1']);
  });

  it('offers no sort while a page is still to load: the browser cannot order what it does not have', async () => {
    const paged: FixtureRoute = { method: 'GET', path: MODELS, reply: (req) => ({ body: modelsAnswer(req.query, 2) }) };
    const { user } = renderWithApp({ routes: [paged, ...fixtures], hash: '#/catalog?order=-released' });
    await screen.findByRole('link', { name: 'acme/swift-2' });
    expect(within(screen.getByRole('columnheader', { name: 'Released' })).queryByRole('button')).toBeNull();
    // The rows keep the server's order, whatever the address asks for.
    expect(listed()).toEqual(['acme/swift-1', 'acme/swift-2']);
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await screen.findByRole('link', { name: 'acme/swift-4' });
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await screen.findByRole('link', { name: 'nimbus/cirrus-1' });
    // The last page is here: the list is whole, the order of the address applies and the headers sort.
    expect(listed()).toEqual(['acme/swift-4', 'acme/swift-3', 'nimbus/cirrus-1', 'acme/swift-2', 'acme/swift-1']);
    expect(sortButton('Released')).toBeTruthy();
  });
});

describe("the week's changes", () => {
  const toggle = () => screen.findByRole('button', { name: /^Changed this week/ });

  it('is a filter in the toolbar, off as the list opens: a chip with how many changes the week holds', async () => {
    const now = Date.now();
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
    const bar = await screen.findByRole('toolbar', { name: 'Identities' });
    const chip = await within(bar).findByRole('button', { name: 'Changed this week, 5 changes' });
    // One of the page's quick filters, which the toolbar draws before the search; pressed says whether it is on.
    expect(chip.closest('.tb-p')?.getAttribute('data-slot')).toBe('quick');
    expect([chip.className, chip.getAttribute('aria-pressed'), chip.textContent]).toEqual(['ct-chg', 'false', 'Changed this week5']);
    expect(chip.querySelector('.ct-chg-n')?.textContent).toBe('5');
    // Off, nothing is listed and every identity is in the list.
    expect(screen.queryByRole('region', { name: 'Changed this week' })).toBeNull();
    expect(bar.previousElementSibling?.matches('header')).toBe(true);
    await screen.findByRole('link', { name: 'acme/swift-1' });
    expect(listed()).toHaveLength(5);
    const [ask] = asked(calls, DIFF);
    const since = Date.parse(ask.get('since')!);
    expect(since).toBeGreaterThanOrEqual(now - WEEK);
    expect(since).toBeLessThanOrEqual(now - WEEK + 60_000);
    expect(ask.get('limit')).toBe('500');
  });

  it('narrows the list to the identities that changed, says what changed over them, and lives in the address', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: '#/catalog?family=acme%2Fswift&order=-released' });
    const bar = await screen.findByRole('toolbar', { name: 'Identities' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    await user.click(await toggle());
    // On is a step of the history, beside the other filters and the order.
    expect(window.location.hash).toBe('#/catalog?order=-released&family=acme%2Fswift&changed=week');
    expect((await toggle()).getAttribute('aria-pressed')).toBe('true');
    expect((await toggle()).className).toBe('ct-chg on');
    // The rows are the identities the week's changes name: one added, one whose status changed.
    await waitFor(() => expect(listed()).toEqual(['acme/swift-4', 'acme/swift-3']));
    expect(loaded()).toBe('2 identities');
    // The lines of what changed stand under the toolbar, over the rows.
    const strip = screen.getByRole('region', { name: 'Changed this week' });
    expect(bar.nextElementSibling).toBe(strip);
    expect(within(strip).getByRole('link', { name: 'acme/swift-4 added' }).getAttribute('href')).toBe('#/catalog/acme/swift-4');
    // A line's link is plain, not violet.
    expect(within(strip).getByRole('link', { name: 'acme/swift-4 added' }).className).toBe('ent');
    expect(within(strip).getByText('fake-a/swift-3 input price: $3.00 to $2.40')).toBeTruthy();
    expect(within(strip).getByText('fake-a/swift-3 output price: $15.00 to $12.00')).toBeTruthy();
    expect(within(strip).queryByRole('link', { name: /fake-a\/swift-3/ })).toBeNull(); // an offer has no page
    expect(within(strip).getAllByRole('listitem')).toHaveLength(5);
    expect(within(strip).queryByText(/more$/)).toBeNull();
    expect(asked(calls, DIFF)).toHaveLength(1); // the same since on every render
    // The server is not asked for it: the filter is the browser's, over the rows the server sent.
    expect(asked(calls, MODELS).every((query) => !query.has('changed'))).toBe(true);
    // It stays through a change of another filter, and a second press takes it off again.
    await user.click(screen.getByRole('button', { name: 'Remove filter: Family is acme/swift' }));
    await waitFor(() => expect(window.location.hash).toBe('#/catalog?order=-released&changed=week'));
    await user.click(await toggle());
    expect(window.location.hash).toBe('#/catalog?order=-released');
    expect((await toggle()).getAttribute('aria-pressed')).toBe('false');
    expect(screen.queryByRole('region', { name: 'Changed this week' })).toBeNull();
    await waitFor(() => expect(listed()).toHaveLength(5));
  });

  it('opens on from the address, and Clear filters takes it off with the rest', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/catalog?changed=week&q=swift-1' });
    expect((await toggle()).getAttribute('aria-pressed')).toBe('true');
    // No identity that changed matches the text: the list says a filter hides them all, and offers to clear it.
    const none = (await screen.findByText('No identities match')).closest('.empty') as HTMLElement;
    await user.click(within(none).getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.hash).toBe('#/catalog'));
    await waitFor(() => expect(listed()).toHaveLength(5));
    expect((await toggle()).getAttribute('aria-pressed')).toBe('false');
  });

  it('lists the first six changes and counts the rest', async () => {
    renderWithApp({ routes: [diffReply(() => ({ body: diffAnswer(6) })), ...fixtures], hash: '#/catalog?changed=week' });
    expect(await screen.findByRole('button', { name: 'Changed this week, 11 changes' })).toBeTruthy();
    const eleven = await screen.findByRole('region', { name: 'Changed this week' });
    expect(within(eleven).getAllByRole('listitem')).toHaveLength(6);
    expect(within(eleven).getByText('and 5 more')).toBeTruthy();
  });

  it('says when nothing changed', async () => {
    const { user } = renderWithApp({ routes: [diffReply(() => ({ body: { changes: [] } })), ...fixtures], hash: '#/catalog' });
    // The chip has no count; on, the lines' place says so and no identity is listed.
    const chip = await screen.findByRole('button', { name: 'Changed this week' });
    expect(chip.querySelector('.ct-chg-n')).toBeNull();
    await user.click(chip);
    expect(within(await screen.findByRole('region', { name: 'Changed this week' })).getByText('Nothing changed in the catalog this week.')).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'acme/swift-1' })).toBeNull();
  });

  it("has it in a phone's Filters sheet, counted on the Filters button when it is on", async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ routes: fixtures, hash: '#/catalog' });
      await screen.findByRole('link', { name: 'acme/swift-1' });
      // No line over the toolbar: the toolbar is the search and Filters.
      expect(screen.queryByRole('region', { name: 'Changed this week' })).toBeNull();
      await user.click(await screen.findByRole('button', { name: 'Filters' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      await user.click(await within(sheet).findByRole('button', { name: 'Changed this week, 5 changes' }));
      expect(window.location.hash).toBe('#/catalog?changed=week');
      await user.click(within(sheet).getByRole('button', { name: 'Done' }));
      expect(await screen.findByRole('button', { name: 'Filters, 1 set' })).toBeTruthy();
      expect(within(screen.getByRole('region', { name: 'Changed this week' })).getAllByRole('listitem')).toHaveLength(5);
      // In the server's order, as the list is with no order of the address.
      await waitFor(() => expect(listed()).toEqual(['acme/swift-3', 'acme/swift-4']));
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('draws no filter while the diff is not built, and reads the address without it', async () => {
    let answered = false;
    const diff = diffReply(() => {
      answered = true;
      return notFound('GET /admin/v1/catalog/diff is not built yet');
    });
    renderWithApp({ routes: [diff, ...fixtures], hash: '#/catalog?changed=week' });
    await screen.findByRole('link', { name: 'acme/swift-1' });
    await waitFor(() => expect(answered).toBe(true));
    await new Promise((r) => setTimeout(r, 0));
    expect(screen.queryByText('Changed this week')).toBeNull();
    expect(screen.queryByText(/not built yet/)).toBeNull();
    expect(listed()).toHaveLength(5);
  });

  it('shows another diff error under the toolbar, and the list still works', async () => {
    const diff = diffReply(() => ({ status: 500, body: { error: { code: 'internal', message: 'the catalog store is down' } } }));
    renderWithApp({ routes: [diff, ...fixtures], hash: '#/catalog' });
    // A diff that was not read says so without a press: the lines' place is open, under the toolbar.
    const strip = await screen.findByRole('region', { name: 'Changed this week' });
    expect(screen.getByRole('button', { name: 'Changed this week' }).getAttribute('aria-pressed')).toBe('false');
    // The kit's red line, said to a screen reader.
    const said = await within(strip).findByText('the catalog store is down');
    expect([said.className, said.getAttribute('role')]).toEqual(['field-err', 'alert']);
    expect(await screen.findByRole('link', { name: 'acme/swift-1' })).toBeTruthy();
    expect(listed()).toHaveLength(5);
  });
});

describe('one identity', () => {
  it('opens under Models / Catalog, with its status beside the id', async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog/acme/swift-3' });
    const nav = await screen.findByRole('navigation', { name: 'Breadcrumb' });
    expect(within(nav).getByRole('link', { name: 'Catalog' }).getAttribute('href')).toBe('#/catalog');
    expect(nav.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('acme/swift-3');
    const header = screen.getByRole('heading', { level: 1, name: 'acme/swift-3' }).closest('header')!;
    // The one status mark with its word, the status as stored on hover.
    expect((await within(header).findByText('Available')).getAttribute('title')).toBe('ga');
    expect(within(header).getByText('Available').querySelector('.si')?.getAttribute('data-tone')).toBe('ok');
    // Under the bar, the kit's line of facts: the catalog family, a chip that opens the catalog filtered by it,
    // then when it was released and its context window.
    const facts = [...header.querySelectorAll('.hdr-facts .chip')];
    expect(facts.map((c) => c.textContent)).toEqual(['acme/swift', `Released${dayText('2026-11-20')}`, 'Context200k']);
    expect([facts[0].getAttribute('href'), facts[0].getAttribute('aria-label')]).toEqual(['#/catalog?family=acme%2Fswift', 'Catalog family acme/swift']);
    expect(facts[1].getAttribute('title')).toBe('2026-11-20');
  });

  it('draws every status as the mark, never as a dot, and no link in violet', async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog/acme/swift-2' });
    const table = await screen.findByRole('table', { name: 'Offers' });
    expect(within(table).getAllByText('Deprecated').every((s) => s.querySelector('.si[data-tone="warn"]'))).toBe(true);
    const main = screen.getByRole('main');
    expect(main.querySelector('.st')).toBeNull();
    expect(main.querySelector('.link, .ct-link, .pill.vi')).toBeNull();
    expect(within(table).getByRole('link', { name: 'fake-b' }).className).toBe('ent');
  });

  it('gives an identity without offers a way forward', async () => {
    const bare: FixtureRoute = {
      method: 'GET', path: `${MODELS}/acme/swift-3`,
      reply: () => ({ body: { ...identityAnswer('acme/swift-3')!, offers: [] } }),
    };
    renderWithApp({ routes: [bare, ...fixtures], hash: '#/catalog/acme/swift-3' });
    const box = (await screen.findByText('No offers')).closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(box.textContent).toContain('No vendor offers this model in the catalog.');
    expect(within(box).getByRole('link', { name: 'Open Upstream changes' }).getAttribute('href')).toBe('#/upstream');
  });

  it('says what an address that is no identity should be', async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog/acme' });
    const box = (await screen.findByText('Not a catalog identity')).closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(box.textContent).toContain('A catalog model is <lab>/<model>, such as acme/swift-3.');
    expect(within(box).getByRole('link', { name: 'All of the catalog' }).getAttribute('href')).toBe('#/catalog');
    // The page is named as the address wrote it, "acme", with no slash after it: in the title and in the crumbs.
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('acme');
    expect(screen.getByRole('navigation', { name: 'Breadcrumb' }).textContent).toMatch(/Catalog\s*\/?\s*acme$/);
    // An address that is no identity is no page to come back to: Search does not list it under Recently viewed.
    await waitFor(() => expect(recent('demo', 'ana@example.com')).toEqual([]));
  });

  it("shows an identity's offers side by side", async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/catalog/acme/swift-3' });
    const table = await screen.findByRole('table', { name: 'Offers' });
    const [head, ...rows] = within(table).getAllByRole('row');
    expect(within(head).getAllByRole('columnheader').map((c) => c.textContent)).toEqual(
      ['Provider', 'Id', 'Input', 'Output', 'Cache', 'Context', 'Thinking', 'Status', 'Retires', 'Linked by'],
    );
    expect(rows).toHaveLength(3);
    // The kit's table: a value an offer does not have is its dash.
    expect(table.tagName).toBe('TABLE');
    expect(table.classList.contains('dtbl')).toBe(true);
    expect(cells(rows[0])).toEqual(['fake-a', 'swift-3', '$2.40', '$12.00', '$0.30', '200k', 'low, medium, high', 'Available', '–', 'A catalog file']);
    expect(cells(rows[1])).toEqual(['fake-b', 'swift-3', '$3.00', '$15.00', '–', '200k', '–', 'Available', '–', 'A catalog file']);
    expect(cells(rows[2])).toEqual(['fake-c', 'swift-3', '$3.00', '$15.00', '–', '200k', '–', 'Available', '–', 'A catalog file']);
    // On a phone the provider names the row, the status ends its first line and every other value is on the second.
    expect(OFFER_PHONE(rows[0])).toEqual(['', 'dtbl-aside']);
    // The status as stored is on the hover.
    expect(within(rows[0]).getByText('Available').getAttribute('title')).toBe('ga');
    expect(calls.some((c) => c.path === '/admin/v1/catalog/models/acme/swift-3')).toBe(true);

    // A source URL on the web links the provider in a new tab; anything else is plain text.
    const link = within(rows[0]).getByRole('link', { name: 'fake-a' });
    expect(link.getAttribute('href')).toBe('https://fake-a.example.com/pricing');
    expect(link.getAttribute('target')).toBe('_blank');
    expect(link.getAttribute('rel')).toBe('noreferrer');
    expect(within(rows[1]).queryByRole('link')).toBeNull();
  });

  it('shows when an offer retires and never links a script', async () => {
    const answer = identityAnswer('acme/swift-2')!;
    const route: FixtureRoute = {
      method: 'GET',
      path: `${MODELS}/acme/swift-2`,
      reply: () => ({ body: { ...answer, offers: answer.offers.map((o, i) => (i ? o : { ...o, source_url: 'javascript:alert(1)' })) } }),
    };
    renderWithApp({ routes: [route, ...fixtures], hash: '#/catalog/acme/swift-2' });
    const table = await screen.findByRole('table', { name: 'Offers' });
    const [, a, b] = within(table).getAllByRole('row');
    expect(cells(a)[8]).toBe(`${dayText('2026-12-14')}, successor acme/swift-3`);
    // The day is the first line, never cut; the successor is the second, cut where the column is narrow, with the
    // whole of it and the day as stored on the hover, the way the table cuts a long cell.
    const retires = a.querySelector('.ct-ret') as HTMLElement;
    expect(retires.getAttribute('title')).toBe('2026-12-14, successor acme/swift-3');
    expect([...retires.children].map((c) => [c.textContent, c.className])).toEqual([[`${dayText('2026-12-14')}, `, ''], ['successor acme/swift-3', 'ct-cut']]);
    expect(within(a).queryByRole('link')).toBeNull();
    expect(within(b).getByRole('link', { name: 'fake-b' }).getAttribute('href')).toBe('https://fake-b.example.com/pricing');
  });

  it('fits the ten offer columns in the card at 1280px, and scrolls sideways only under that', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/catalog.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const phone = css.indexOf('@media (max-width:767px)');
    const wide = css.slice(0, phone);
    // The table is the kit's now, so no rule here lays out a row of its own or asks for a least width.
    expect(css).not.toMatch(/ct-tr|ct-offer|min-width:\d+px/);
    // Retires is two lines whatever its width: the day, then the successor on one line with an ellipsis, in a
    // column held to 190px, so the ten columns fit the 1004px card.
    expect(wide).toContain('.ct .ct-ret{display:block;max-width:190px}');
    expect(wide).toContain('.ct .ct-ret > *{display:block}');
    expect(wide).toContain('.ct .ct-cut{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}');
    // A phone's row has the room: nothing is cut there.
    expect(css.slice(phone)).toContain('.ct .ct-cut{white-space:normal}');
  });

  it("shows the identity's facts, its family a link to the filtered list", async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog/acme/swift-3' });
    const family = await screen.findByRole('link', { name: 'acme/swift' });
    expect(family.getAttribute('href')).toBe('#/catalog?family=acme%2Fswift');
    const fact = (label: string) => screen.getByText(label, { selector: 'dt' }).nextElementSibling?.textContent;
    expect(family.className).toBe('ent mono');
    // A date is written as the app writes one, the stored day in its hover; a value the catalog does not have
    // is the dash every empty value shows.
    expect(fact('Released')).toBe(dayText('2026-11-20'));
    expect(screen.getByText('Released', { selector: 'dt' }).nextElementSibling?.querySelector('[title]')?.getAttribute('title')).toBe('2026-11-20');
    // The facts are the kit's key and value rows, two lists side by side on the page.
    expect(document.querySelector('dl.ct-facts')).toBeNull();
    expect([...document.querySelectorAll('.ct-kv2 > dl')].map((dl) => dl.className)).toEqual(['kv plain', 'kv plain']);
    expect(fact('Open weights')).toBe('No');
    expect(fact('Input modalities')).toBe('text, image');
    expect(fact('Output modalities')).toBe('text');
    expect(fact('Context window')).toBe('200k');
    expect(fact('Source')).toBe('A catalog file');
    expect(fact('Status')).toBe('Available');
  });

  it("keeps its own Facts card: titled Facts, with no link back to the catalog", async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog/acme/swift-3' });
    await screen.findByRole('link', { name: 'acme/swift' });
    expect(screen.getByRole('heading', { name: 'Facts' })).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Catalog facts' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open in the catalog' })).toBeNull();
  });

  it('shows the family timeline with this model marked', async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog/acme/swift-3' });
    const timeline = await screen.findByRole('list', { name: 'Family timeline' });
    const items = within(timeline).getAllByRole('listitem');
    expect(items.map((li) => within(li).getByRole('link').textContent)).toEqual(['acme/swift-1', 'acme/swift-2', 'acme/swift-3', 'acme/swift-4']);
    expect(items.map((li) => li.getAttribute('aria-current'))).toEqual([null, null, 'true', null]);
    expect(within(items[2]).getByText('this model')).toBeTruthy();
    expect(within(items[0]).getByText(dayText('2025-12-01')).getAttribute('title')).toBe('2025-12-01');
    expect(within(timeline).getAllByText('this model')).toHaveLength(1);
  });

  it("links the project's models that are this identity", async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/catalog/acme/swift-3' });
    const model = await screen.findByRole('link', { name: 'large-1' });
    expect(model.getAttribute('href')).toBe('#/models/large-1');
    // A model of the project is an entity tag, not a bare link in the code font.
    expect(model.classList.contains('chip')).toBe(true);
    expect(screen.queryByText(/bobr model import/)).toBeNull();

    await user.click(within(screen.getByRole('list', { name: 'Family timeline' })).getByRole('link', { name: 'acme/swift-4' }));
    expect((await screen.findByText('Not in this project')).className).toBe('empty-t');
    expect(screen.queryByText(/bobr model import/)).toBeNull();
    expect(screen.queryByRole('link', { name: 'large-1' })).toBeNull();
  });

  it('says an identity the catalog does not have as every page says a missing object, not in the server\'s words', async () => {
    renderWithApp({ routes: fixtures, hash: '#/catalog/acme/nope' });
    // An icon, a title with no period, one sentence and the way back.
    const box = (await screen.findByText('No catalog model named acme/nope')).closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i svg')).toBeTruthy();
    expect(box.querySelector('.empty-b')?.textContent).toBe('The catalog does not list it, or the address is mistyped.');
    const back = within(box).getByRole('link', { name: 'All of the catalog' });
    expect([back.getAttribute('href'), back.className]).toEqual(['#/catalog', 'btn out']);
    expect(screen.queryByText(/does not exist/)).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    // No identity, so the header has no status, no facts and no action.
    const header = screen.getByRole('heading', { level: 1, name: 'acme/nope' }).closest('header')!;
    expect(header.querySelector('.hdr-facts, .si-w, .acts button')).toBeNull();
  });

  it('offers Try again on an identity only when asking again can help', async () => {
    const answer = (status: number, code: string, message: string): FixtureRoute => ({
      method: 'GET', path: `${MODELS}/acme/swift-3`, reply: () => ({ status, body: { error: { code, message } } }),
    });
    renderWithApp({ routes: [answer(400, 'invalid', 'acme/swift-3 is not a catalog id'), ...fixtures], hash: '#/catalog/acme/swift-3' });
    expect(await screen.findByText('acme/swift-3 is not a catalog id')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    cleanup();

    renderWithApp({ routes: [answer(500, 'internal', 'the catalog store is down'), ...fixtures], hash: '#/catalog/acme/swift-3' });
    expect(await screen.findByText('the catalog store is down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });
});
