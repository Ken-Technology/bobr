// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as upstream } from '../upstream/fixtures';
import { fixtures as registry } from './fixtures';

const all = [...upstream, ...registry, ...capacity, ...catalog, ...spend];
const ABOUT = 'A vendor is an AI provider bobr sends calls to: its address, and the secret that holds its key.';

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
// none answers the vendor list with no vendor, ahead of the registry fixtures.
const none: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ body: [] }) };

const page = () => document.querySelector('.rg') as HTMLElement;
const table = () => screen.getByRole('table', { name: 'Vendors' });
const heads = () => [...table().querySelectorAll('tr.dtbl-hd > th')].map((h) => h.textContent ?? '');
// names is the vendor of each drawn row, in order.
const names = () => [...table().querySelectorAll('tbody th.dtbl-title .dtbl-link')].map((t) => t.textContent);
const rowOf = (name: string) => within(table()).getByRole('link', { name }).closest('tr') as HTMLElement;
// mark is the status mark of a vendor's row.
const mark = (name: string) => rowOf(name).querySelector('td.dtbl-ic [role="img"]') as HTMLElement;
const search = () => screen.getByRole('textbox', { name: 'Search vendors' }) as HTMLInputElement;
const foot = () => document.querySelector('.lbody-foot [role="status"]')?.textContent;
const emptyOf = (title: string) => screen.getByText(title).closest('.empty') as HTMLElement;

describe('vendor list: the header, the toolbar and the table', () => {
  afterEach(() => vi.useRealTimers());
  it('has one button in the header, New vendor, filled and with the plus every create button has', async () => {
    await renderSettled({ routes: all, hash: '#/vendors' });
    const buttons = [...document.querySelectorAll('header.hdr .acts button')];
    expect(buttons.map((b) => b.textContent)).toEqual(['New vendor']);
    expect(buttons[0].classList.contains('pri')).toBe(true);
    expect(buttons[0].querySelector('svg')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Add from preset' })).toBeNull();
    expect(page().querySelectorAll('.btn.pri')).toHaveLength(1);
  });

  it('draws one toolbar over a table that runs edge to edge, with the count at its foot', async () => {
    await renderSettled({ routes: all, hash: '#/vendors' });
    const bar = screen.getByRole('toolbar', { name: 'Vendors' });
    expect(within(bar).getByRole('textbox', { name: 'Search vendors' })).toBeTruthy();
    for (const name of ['Search help', 'Add filter', 'Columns', 'Row height: Comfortable']) expect(within(bar).getByRole('button', { name })).toBeTruthy();
    expect(screen.queryByPlaceholderText('Filter vendors')).toBeNull();
    // The toolbar is the page's own row, the table is in the list body, and no card or page column wraps it.
    expect(bar.parentElement).toBe(page());
    expect(table().classList.contains('sticky')).toBe(true);
    expect(table().closest('.lbody')?.classList.contains('vb-list')).toBe(true);
    expect(table().closest('.card')).toBeNull();
    expect(table().closest('.content')).toBeNull();
    expect(foot()).toBe('4 vendors');
  });

  it("opens each row on a status mark: how the last check of the vendor's model list went", async () => {
    // With no load to read, the mark is the list check's alone.
    await renderSettled({ routes: [...upstream, ...registry, ...catalog, ...spend], hash: '#/vendors' });
    expect(heads()).toContain('Status');
    expect(mark('fake-c').getAttribute('data-tone')).toBe('fail');
    expect(mark('fake-c').getAttribute('aria-label')).toMatch(/^Failed: the key was refused \(HTTP 401\)/);
    expect([mark('fake-j').getAttribute('data-tone'), mark('fake-j').getAttribute('aria-label')]).toEqual(['none', 'No model list to check']);
  });

  // why is the reason a row says after its vendor's name.
  const why = (name: string) => rowOf(name).querySelector('th.dtbl-title .vb-why');

  it('says why a mark is red in the row: the reason in plain text after the name, a link to the vendor', async () => {
    await renderSettled({ routes: all, hash: '#/vendors' });
    // fake-c's operator key is held: its account has no money, which is worse than its failing list check.
    expect([mark('fake-c').getAttribute('data-tone'), mark('fake-c').getAttribute('aria-label')])
      .toEqual(['fail', expect.stringMatching(/^fake-c said its account has no money 2\u00a0min\u00a0ago\. Calls skip it for /)]);
    const reason = why('fake-c') as HTMLAnchorElement;
    expect([reason.tagName, reason.textContent, reason.getAttribute('href')]).toEqual(['A', 'Account has no money', '#/vendors/fake-c']);
    // Plain text: no pill and no chip repeats the mark's red.
    expect(reason.className).toBe('ent vb-why');
    expect(rowOf('fake-c').querySelector('th.dtbl-title :is(.pill, .chip)')).toBeNull();
    // The mark comes first in the row, before the name.
    expect(mark('fake-c').closest('td')?.nextElementSibling?.classList.contains('dtbl-title')).toBe(true);
  });

  it('never draws a green mark beside a state that is not: a refused tenant key and a change that waits are amber', async () => {
    await renderSettled({ routes: all, hash: '#/vendors' });
    // A tenant's own key at fake-a has no money: the row says so. Its new model also waits, which Last change says.
    expect(mark('fake-a').getAttribute('data-tone')).toBe('warn');
    expect(why('fake-a')?.textContent).toBe('1 tenant key has no money');
    // fake-b's new version waits for a person: amber, and the row says so once, in Last change, where every row
    // that waits says it: no reason after its name says it in other words.
    expect([mark('fake-b').getAttribute('data-tone'), mark('fake-b').getAttribute('aria-label')]).toEqual(['warn', 'New version needs you, in the inbox.']);
    expect(why('fake-b')).toBeNull();
    expect(rowOf('fake-b').textContent?.match(/needs you/gi)).toEqual(['Needs you']);
    // fake-a's mark says both states; the worse one is the reason in the row.
    expect(mark('fake-a').getAttribute('aria-label')).toBe('1 tenant key has no money: their calls skip this vendor. New model needs you, in the inbox.');
    expect(why('fake-j')).toBeNull();
    const tones = ['fake-a', 'fake-b', 'fake-c', 'fake-j'].map((n) => mark(n).getAttribute('data-tone'));
    expect(tones).not.toContain('ok');
  });

  it('reads the holds again every 30 seconds: a hold that ended since the page opened takes the red away, and a new one shows', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const quiet: FixtureRoute = { method: 'GET', path: '/admin/v1/upstream/vendors', reply: () => ({ body: { vendors: [] } }) };
    const soon = new Date(Date.now() + 5 * 60_000).toISOString();
    const held = (vendor: string) => ({ project: 'demo', vendor, key_id: '', reason: 'billing', held_until: soon, set_at: new Date().toISOString() });
    let holds = [held('fake-a')];
    const load: FixtureRoute = { method: 'GET', path: '/admin/v1/capacity', reply: () => ({ body: { members: [], holds, circuits: [] } }) };
    await renderSettled({ routes: [quiet, load, ...all], hash: '#/vendors' });
    expect([mark('fake-a').getAttribute('data-tone'), why('fake-a')?.textContent]).toEqual(['fail', 'Account has no money']);
    expect(mark('fake-b').getAttribute('data-tone')).toBe('ok');
    holds = [held('fake-b')];
    await act(async () => {
      vi.advanceTimersByTime(30_000);
    });
    await waitFor(() => expect(mark('fake-a').getAttribute('data-tone')).toBe('ok'));
    expect(why('fake-a')).toBeNull();
    expect([mark('fake-b').getAttribute('data-tone'), why('fake-b')?.textContent]).toEqual(['fail', 'Account has no money']);
  });

  it('is green for a vendor whose check worked and that nothing waits on', async () => {
    const quiet: FixtureRoute = { method: 'GET', path: '/admin/v1/upstream/vendors', reply: () => ({ body: { vendors: [] } }) };
    const calm: FixtureRoute = { method: 'GET', path: '/admin/v1/capacity', reply: () => ({ body: { members: [], holds: [], circuits: [] } }) };
    await renderSettled({ routes: [quiet, calm, ...all], hash: '#/vendors' });
    expect(mark('fake-a').getAttribute('data-tone')).toBe('ok');
    expect(mark('fake-a').getAttribute('aria-label')).toMatch(/^Checked /);
    expect(why('fake-a')).toBeNull();
  });

  it('draws the empty mark in every row when the checks cannot be read', async () => {
    await renderSettled({ routes: [...registry, ...capacity, ...catalog, ...spend], hash: '#/vendors' });
    expect([mark('fake-b').getAttribute('data-tone'), mark('fake-b').getAttribute('aria-label')]).toEqual(['none', 'No status']);
    // A refused key is read from the gateway, not from the checks: it still shows.
    expect(mark('fake-c').getAttribute('data-tone')).toBe('fail');
    expect(names()).toEqual(['fake-a', 'fake-b', 'fake-c', 'fake-j']);
  });

  it('draws a vendor name as a plain link and the adapter as plain text in the secondary tone, and keeps the seven columns', async () => {
    await renderSettled({ routes: all, hash: '#/vendors' });
    const link = screen.getByRole('link', { name: 'fake-b' });
    expect([link.className, link.getAttribute('href')]).toEqual(['dtbl-link', '#/vendors/fake-b']);
    // dtbl-n is the table's own mark of a name with a reason after it: a tenant's key at fake-a has no money.
    expect(screen.getByRole('link', { name: 'fake-a' }).className).toBe('dtbl-link dtbl-n');
    expect(link.closest('th')?.querySelector('.mono')).toBeNull();
    // A kind is plain text, as on every list: no chip.
    const kind = within(rowOf('fake-j')).getByText('mapped');
    expect(kind.className).toBe('vb-kind');
    expect(kind.closest('.muted')).toBeTruthy();
    expect(rowOf('fake-j').querySelector('.vb-ad .chip')).toBeNull();
    for (const h of ['Adapter and host', 'Key and headers', 'Privacy', 'On a price change', 'Last change', 'Your models']) expect(heads()).toContain(h);
    expect(heads().some((h) => h.startsWith('Vendor'))).toBe(true);
    // The numbers sit at the right: Your models is the last column before the row menu.
    expect(heads().indexOf('Your models')).toBeGreaterThan(heads().indexOf('Last change'));
    expect(names()).toEqual(['fake-a', 'fake-b', 'fake-c', 'fake-j']);
  });

  it('says where each column goes on a phone: a row is its name and one line, the adapter and the last change', async () => {
    await renderSettled({ routes: all, hash: '#/vendors' });
    const hidden = [...table().querySelectorAll('tr.dtbl-hd > th.hide-phone')].map((h) => h.textContent);
    expect(hidden).toEqual(['Key and headers', 'Privacy', 'On a price change', 'Your models']);
    const cells = [...rowOf('fake-a').children];
    const at = (header: string) => cells[heads().indexOf(header)];
    // Neither shows its header: a tag and "New model, 2 h ago" say what they are, and the line stays one line.
    expect(at('Last change').classList.contains('dtbl-named')).toBe(false);
    expect(at('Adapter and host').classList.contains('dtbl-named')).toBe(false);
    expect(cells[cells.length - 1].classList.contains('dtbl-aside')).toBe(true);
  });

  it('says a change waits on a vendor whose mark has another reason: in the mark and beside the change', async () => {
    // fake-c's operator key is held and its list check fails; a price change of its also waits for a person.
    const waits: FixtureRoute = {
      method: 'GET', path: '/admin/v1/upstream/vendors',
      reply: () => ({ body: { vendors: [
        { vendor: 'fake-c', last_change_at: new Date(Date.now() - 2 * 3_600_000).toISOString(), last_change_kind: 'price_change', last_change_state: 'open', last_change_title: 'fake-c changed a price' },
        { vendor: 'fake-b', last_change_at: new Date(Date.now() - 42 * 60_000).toISOString(), last_change_kind: 'new_version', last_change_state: 'open', last_change_title: 'fake-b has a new version' },
      ] } }),
    };
    await renderSettled({ routes: [waits, ...all], hash: '#/vendors' });
    const last = (name: string) => rowOf(name).children[heads().indexOf('Last change')].querySelector('.vb-one') as HTMLElement;
    // The reason after the name is the red one, and it opens the vendor.
    expect([why('fake-c')?.textContent, why('fake-c')?.getAttribute('href')]).toEqual(['Account has no money', '#/vendors/fake-c']);
    // So the wait is said where the change is, as its state, and the mark's words end on it.
    expect(mark('fake-c').getAttribute('aria-label')).toMatch(/ Price change needs you, in the inbox\.$/);
    // It is the kit's amber state, its mark and its words, first in the cell: never grey words after the time.
    expect(last('fake-c').textContent).toBe('Needs youPrice change, 2\u00a0h\u00a0ago');
    const state = last('fake-c').firstElementChild as HTMLElement;
    expect([state.className, state.getAttribute('data-tone'), state.textContent]).toEqual(['si-w', 'warn', 'Needs you']);
    expect(state.querySelector('.si')?.getAttribute('data-tone')).toBe('warn');
    expect(last('fake-c').querySelector('.muted')).toBeNull();
    const link = within(last('fake-c')).getByRole('link');
    expect([link.textContent, link.getAttribute('aria-label'), link.getAttribute('href')])
      .toEqual(['Price change, 2\u00a0h\u00a0ago', 'Price change, 2\u00a0h\u00a0ago: Needs you, open it in the inbox', '#/inbox?group=models&kind=price_change']);
    // The link's name says the state, so the state beside it is not read a second time.
    expect(state.getAttribute('aria-hidden')).toBe('true');
    // One rule for every row that waits, read from the change's own state: a row whose mark is amber for the wait
    // alone says it the same way, with the same mark, and has no other words for it after its name.
    expect(why('fake-b')).toBeNull();
    expect(last('fake-b').textContent).toBe('Needs youNew version, 42\u00a0min\u00a0ago');
    const same = last('fake-b').firstElementChild as HTMLElement;
    expect([same.className, same.getAttribute('data-tone'), same.textContent, same.getAttribute('aria-hidden')]).toEqual(['si-w', 'warn', 'Needs you', 'true']);
  });

  it('sets the reason apart from the name it follows: muted, a size down and a gap away', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/vendors-bulk.css`, 'utf8');
    expect(css).toContain('.rg .vb-why{margin-left:6px;color:var(--muted);font-size:12.5px;font-weight:400;white-space:nowrap}');
  });

  it('keeps each cell to one line: the host beside the adapter, one privacy pill and how many more, a change that waits a link to the inbox', async () => {
    await renderSettled({ routes: all, hash: '#/vendors' });
    const row = rowOf('fake-b');
    // Nothing is stacked under another value.
    expect(row.querySelector('.vb-sub')).toBeNull();
    const host = within(row).getByText('fake-b.example.com');
    expect(host.closest('.vb-one')?.querySelector('.vb-kind')?.textContent).toBe('openai');
    expect(host.getAttribute('title')).toBe('https://fake-b.example.com/v1');
    expect(host.closest('.vb-one')?.getAttribute('title')).toBe('openai · https://fake-b.example.com/v1');
    // The first claim is a pill, the rest a count whose tooltip and name say them.
    const pills = [...row.querySelectorAll('.rg-badges > *')].map((x) => x.textContent);
    // In a row the pill names the claim alone, so it is never cut in a word; its tooltip has the whole of it.
    expect(pills).toEqual(['Zero retention', '+2']);
    expect(within(row).getByText('Zero retention').getAttribute('title')).toBe('Zero retention on request. zdr: request. Asked for on each call that needs it');
    // The count is the kit's ring chip, the one shape every list counts the rest in.
    const more = within(row).getByText('+2');
    expect([...more.classList]).toEqual(['chip', 'ol']);
    expect(more.getAttribute('title')).toBe('No training on request, Region us');
    expect(more.getAttribute('aria-label')).toBe('2 more privacy claims: No training on request, Region us');
    // The key is the secret's name; how many headers go with it follows on the same line, said in words to a
    // screen reader and in the cell's tooltip.
    const key = within(row).getByText('fake-b-key').closest('.vb-one') as HTMLElement;
    expect(key.textContent).toBe('fake-b-key+1');
    expect(within(key).getByText('+1').getAttribute('aria-label')).toBe('1 more header: X-Region');
    expect([...within(key).getByText('+1').classList]).toEqual(['chip', 'ol']);
    expect(key.getAttribute('title')).toBe('Key from secret fake-b-key. 1 extra header.');
    // A change that waits is plain text, a link to the inbox, after the state that says it waits, on one line.
    const needs = within(row).getByRole('link', { name: 'New version, 42\u00a0min\u00a0ago: Needs you, open it in the inbox' });
    expect(needs.className).toBe('ent');
    expect(needs.getAttribute('href')).toMatch(/^#\/inbox\?/);
    expect(needs.closest('.vb-one')?.textContent).toBe('Needs youNew version, 42\u00a0min\u00a0ago');
  });

  it('says a vendor with nothing declared, no key and no change in one muted line each', async () => {
    await renderSettled({ routes: all, hash: '#/vendors' });
    const row = rowOf('fake-j');
    for (const text of ['None declared', 'No key', 'Nothing seen yet']) expect(within(row).getByText(text).classList.contains('muted')).toBe(true);
  });
});

describe('vendor list: the order is in the address', () => {
  it('writes a header press to the address, and the first order as no parameter', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await user.click(within(table()).getByRole('button', { name: /^Vendor/ }));
    await waitFor(() => expect(location.hash).toBe('#/vendors?order=-name'));
    expect(names()).toEqual(['fake-j', 'fake-c', 'fake-b', 'fake-a']);
    await user.click(within(table()).getByRole('button', { name: /^Vendor/ }));
    await waitFor(() => expect(location.hash).toBe('#/vendors'));
    expect(names()).toEqual(['fake-a', 'fake-b', 'fake-c', 'fake-j']);
  });

  it('reads the order from the address, so a reload and a copied link keep it', async () => {
    await renderSettled({ routes: all, hash: '#/vendors?order=models' });
    expect(names()).toEqual(['fake-j', 'fake-c', 'fake-a', 'fake-b']);
    expect(within(table()).getByRole('columnheader', { name: /^Your models/ }).getAttribute('aria-sort')).toBe('ascending');
  });

  it('sorts the models and the last change highest and newest first on the first press', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await user.click(within(table()).getByRole('button', { name: /^Your models/ }));
    await waitFor(() => expect(location.hash).toBe('#/vendors?order=-models'));
    expect(names().slice(2)).toEqual(['fake-c', 'fake-j']);
    await user.click(within(table()).getByRole('button', { name: /^Last change/ }));
    await waitFor(() => expect(location.hash).toBe('#/vendors?order=-seen'));
    // Newest first, and the vendors bobr saw nothing at last, by name.
    expect(names()).toEqual(['fake-b', 'fake-a', 'fake-c', 'fake-j']);
  });

  it('keeps the order through a filter, and the filter through a new order', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors?order=-name' });
    await user.type(search(), 'adapter:openai{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/vendors?order=-name&adapter=openai'));
    expect(names()).toEqual(['fake-b', 'fake-a']);
    await user.click(within(table()).getByRole('button', { name: /^Vendor/ }));
    await waitFor(() => expect(location.hash).toBe('#/vendors?adapter=openai'));
  });

  it('reads an order that names no column as the list starts', async () => {
    await renderSettled({ routes: all, hash: '#/vendors?order=-nope' });
    expect(names()).toEqual(['fake-a', 'fake-b', 'fake-c', 'fake-j']);
  });
});

describe('vendor list: search, filter, columns and row height', () => {
  it('reads the filter from the address as before: the adapter as a chip, the text in the search field', async () => {
    await renderSettled({ routes: all, hash: '#/vendors?adapter=mapped&q=fake' });
    expect(search().value).toBe('fake');
    expect(screen.getByRole('button', { name: 'Remove filter: Adapter is mapped' })).toBeTruthy();
    expect(names()).toEqual(['fake-j']);
    expect(foot()).toBe('1 of 4 vendors');
  });

  it('searches the name and the base URL as it is typed, and writes the address it always wrote', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await user.type(search(), 'fake-j');
    await waitFor(() => expect(names()).toEqual(['fake-j']));
    await waitFor(() => expect(location.hash).toBe('#/vendors?q=fake-j'));
  });

  it('takes a typed adapter:mapped on Enter as a filter, which leaves the field for a chip', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await user.type(search(), 'adapter:mapped{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/vendors?adapter=mapped'));
    await waitFor(() => expect(search().value).toBe(''));
    await user.click(await screen.findByRole('button', { name: 'Remove filter: Adapter is mapped' }));
    await waitFor(() => expect(location.hash).toBe('#/vendors'));
  });

  it('says an adapter no vendor uses under the field, and filters nothing', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await user.type(search(), 'adapter:nope{Enter}');
    expect((await screen.findByRole('alert')).textContent).toMatch(/^Adapter takes /);
    expect(names()).toHaveLength(4);
  });

  it('hides a column from the columns menu and keeps it hidden; the status, the name and the row menu stay', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const menu = await screen.findByRole('dialog', { name: 'Columns' });
    for (const fixed of ['Status', 'Vendor', 'Actions']) expect((within(menu).getByRole('checkbox', { name: fixed }) as HTMLInputElement).disabled).toBe(true);
    await user.click(within(menu).getByRole('checkbox', { name: 'Privacy' }));
    expect(heads()).not.toContain('Privacy');
    expect(localStorage.getItem('bobr-cols:vendors')).toContain('privacy');
    expect(screen.getByRole('button', { name: 'Columns, 1 hidden' })).toBeTruthy();
  });

  it('lists no Actions column for a person with no row menu, and no New vendor', async () => {
    const { user } = await renderSettled({ routes: [signedInAs('change'), ...all], hash: '#/vendors' });
    expect(screen.queryByRole('button', { name: 'New vendor' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    expect(within(await screen.findByRole('dialog', { name: 'Columns' })).queryByRole('checkbox', { name: 'Actions' })).toBeNull();
  });

  it('draws the rows compact from the row-height menu, and keeps it', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await user.click(screen.getByRole('button', { name: 'Row height: Comfortable' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Compact' }));
    expect(table().classList.contains('compact')).toBe(true);
    expect(localStorage.getItem('bobr-density:vendors')).toContain('compact');
  });

  it('docks the bar of the ticked rows under the list', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await user.click(within(rowOf('fake-a')).getByRole('checkbox'));
    const bar = screen.getByRole('group', { name: 'Selected vendors' });
    expect(bar.className).toBe('bulk-bar foot');
    expect(bar.previousElementSibling?.classList.contains('lbody')).toBe(true);
  });
});

describe('vendor list: its states', () => {
  it('says no vendor matches, with Clear filters, and keeps the toolbar', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors?q=nothing-like-this' });
    expect(search().value).toBe('nothing-like-this');
    await user.click(within(emptyOf('No vendors match')).getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(location.hash).toBe('#/vendors'));
    await waitFor(() => expect(names()).toHaveLength(4));
  });

  it('gives an admin an empty list whose own New vendor is the one filled button: the header does not repeat it', async () => {
    const { user } = await renderSettled({ routes: [none, ...all], hash: '#/vendors' });
    const empty = emptyOf('No vendors yet');
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe(ABOUT);
    expect(screen.getByRole('toolbar', { name: 'Vendors' })).toBeTruthy();
    // As the Traces list does it: the empty state holds the filled button, with the plus every create button has,
    // and the header waits for the first vendor before it offers New vendor too.
    const make = within(empty).getByRole('button', { name: 'New vendor' });
    expect(make.className).toBe('btn pri');
    expect(make.firstElementChild?.tagName.toLowerCase()).toBe('svg');
    expect(screen.getAllByRole('button', { name: 'New vendor' })).toEqual([make]);
    expect([...page().querySelectorAll('.btn.pri')]).toEqual([make]);
    await user.click(make);
    const sheet = await screen.findByRole('dialog', { name: 'New vendor' });
    expect(await within(sheet).findByRole('group', { name: 'Start from a preset' })).toBeTruthy();
  });

  it.each(['#/vendors?q=groq', '#/vendors?adapter=openai'])('keeps New vendor on a project with no vendor, whatever filter the address holds: %s', async (hash) => {
    const { user } = await renderSettled({ routes: [none, ...all], hash });
    // Nothing is there to match: the list says there is no vendor, not that none matches, and holds the button.
    expect(screen.queryByText('No vendors match')).toBeNull();
    const make = within(emptyOf('No vendors yet')).getByRole('button', { name: 'New vendor' });
    expect(screen.getAllByRole('button', { name: 'New vendor' })).toEqual([make]);
    expect([...page().querySelectorAll('.btn.pri')]).toEqual([make]);
    await user.click(make);
    expect(await screen.findByRole('dialog', { name: 'New vendor' })).toBeTruthy();
  });

  it('keeps New vendor in the header while a filter matches none of the vendors there are', async () => {
    await renderSettled({ routes: all, hash: '#/vendors?q=nothing-like-it' });
    expect(emptyOf('No vendors match')).toBeTruthy();
    expect(document.querySelector('header.hdr')!.querySelector('.btn.pri')?.textContent).toBe('New vendor');
  });

  it('tells a person who may not add a vendor who may', async () => {
    await renderSettled({ routes: [signedInAs('change'), none, ...all], hash: '#/vendors' });
    const empty = emptyOf('No vendors yet');
    expect(empty.querySelector('.empty-b')?.textContent).toBe(`${ABOUT} An admin adds one with New vendor.`);
    expect(within(empty).queryByRole('button')).toBeNull();
  });

  it('shows the same empty list on the emptied demo', async () => {
    await renderSettled({ routes: all, hash: '#/vendors', search: '?fixture=empty' });
    expect(within(emptyOf('No vendors yet')).getByRole('button', { name: 'New vendor' })).toBeTruthy();
  });

  it('says a list that did not load, with the way to try again', async () => {
    const failing: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }),
    };
    await renderSettled({ routes: [failing, ...all], hash: '#/vendors' });
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toContain('the store is down');
    expect(within(alert).getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByRole('table', { name: 'Vendors' })).toBeNull();
  });
});

// window is a window that many pixels wide, for what asks by media query: a (max-width: Npx) query matches while
// the width is no more than N. resize changes the width and tells the listeners, as a browser does.
function windowOf(width: number) {
  const state = { width, listeners: new Set<() => void>() };
  vi.stubGlobal('matchMedia', (query: string) => ({
    get matches() {
      const max = /^\(max-width: (\d+)px\)$/.exec(query);
      return max ? state.width <= Number(max[1]) : false;
    },
    addEventListener: (_: string, fn: () => void) => state.listeners.add(fn),
    removeEventListener: (_: string, fn: () => void) => state.listeners.delete(fn),
  }));
  return {
    resize(next: number) {
      state.width = next;
      act(() => state.listeners.forEach((fn) => fn()));
    },
  };
}

describe('vendor list: the columns a window has room for', () => {
  afterEach(() => vi.unstubAllGlobals());
  // named is each column a person reads the name of, without the sort arrow and the host's part of Adapter.
  const named = () => heads().filter((h) => h && h !== 'Status' && h !== 'Select').map((h) => h.replace(' and host', ''));
  const WHOLE = ['Vendor', 'Adapter', 'Key and headers', 'Privacy', 'On a price change', 'Last change', 'Your models'];

  // A row says why its mark is not green after the vendor's name and what waits at the vendor in its last change,
  // so the least needed column leaves earlier than it did: the reason and the first privacy claim are read whole
  // from a 1280px window up.
  it('shows every column from 1600px up', async () => {
    windowOf(1600);
    await renderSettled({ routes: all, hash: '#/vendors' });
    expect(named()).toEqual(WHOLE);
  });

  it('leaves out Key and headers under 1600px, and On a price change too under 1280px, so the list does not scroll sideways', async () => {
    const w = windowOf(1599);
    await renderSettled({ routes: all, hash: '#/vendors' });
    expect(named()).toEqual(WHOLE.filter((h) => h !== 'Key and headers'));
    w.resize(1280);
    expect(named()).toEqual(WHOLE.filter((h) => h !== 'Key and headers'));
    w.resize(1279);
    expect(named()).toEqual(['Vendor', 'Adapter', 'Privacy', 'Last change', 'Your models']);
    w.resize(1024);
    expect(named()).toEqual(['Vendor', 'Adapter', 'Privacy', 'Last change', 'Your models']);
    // The row's menu stays at every width, and the columns come back with the room.
    expect(within(table()).getByRole('button', { name: 'More for vendor fake-a' })).toBeTruthy();
    w.resize(1600);
    expect(named()).toEqual(WHOLE);
  });

  it('offers in the columns menu only the columns the window has room for', async () => {
    windowOf(1100);
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const offered = [...document.querySelectorAll('.cols-row > span')].map((b) => b.textContent);
    expect(offered).not.toContain('Key and headers');
    expect(offered).not.toContain('On a price change');
    expect(offered).toContain('Privacy');
  });

  it('still says what a narrow row leaves out on the vendor page', async () => {
    windowOf(1100);
    await renderSettled({ routes: all, hash: '#/vendors/fake-b' });
    const connection = screen.getByRole('heading', { name: 'Connection' }).closest('.card') as HTMLElement;
    expect(within(connection).getByText('fake-b-key')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Prices' })).toBeTruthy();
  });
});
