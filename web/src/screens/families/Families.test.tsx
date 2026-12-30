// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { findScreen } from '../../shell/screens';
import { sectionOf } from '../../shell/sections';
import { expectFormFirst } from '../../test/formFirst';
import { renderSettled, renderWithApp } from '../../test/render';
import {
  familyData, familyObject, familyRoutes, MANUAL_TEXT, MEASURED_TEXT, move, MOVED_TEXT, notice, OTHER_TEXT, PRICE_TEXT, REVERTED_TEXT, WAITING_TEXT,
} from './fixtures';
import type { Move } from './types';

// signedInAs answers /admin/v1/me with a person of role; put it first in routes.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const error = (method: string, path: string, status: number, code: string, message: string): FixtureRoute => ({
  method, path, reply: () => ({ status, body: { error: { code, message } } }),
});

// rowOf is the list row of the family name.
const rowOf = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;
// count is the list's count, in its footer.
const count = () => document.querySelector('.lbody-foot [role="status"]')?.textContent;
// panelOf is the dialog a write opens in, by its title.
const panelOf = (title: string) => screen.getByRole('dialog', { name: title });
// In the list a family's follow is a word in its row, and changing it is in the row's menu, as every row action.
const followCell = (name: string) => rowOf(name).querySelector('.fm-follow')?.textContent;
const menuOf = async (name: string) => screen.findByRole('button', { name: `More for family ${name}` });
async function pickInMenu(user: { click(el: Element): Promise<void> }, name: string, item: string) {
  await user.click(await menuOf(name));
  await user.click(screen.getByRole('menuitem', { name: item }));
}
// waits says a button waits for the server: it keeps the focus, so it is aria-disabled, not disabled.
const waits = (b: HTMLElement) => b.getAttribute('aria-disabled') === 'true';
type User = ReturnType<typeof renderWithApp>['user'];
// more opens the family page's More menu and answers its rows.
const more = async (user: User, name = 'swift') => {
  await user.click(await screen.findByRole('button', { name: `More for family ${name}` }));
  return screen.getAllByRole('menuitem');
};
// openRevert picks Revert the last move in the More menu.
const openRevert = async (user: User) => {
  await more(user);
  await user.click(screen.getByRole('menuitem', { name: /^Revert the last move/ }));
};
// toastOf is the toast that says text. The list's count is a status too, so the toast is looked for among the toasts.
const toastOf = (text: string) => waitFor(() => {
  const found = [...document.querySelectorAll('.toasts .toast')].find((t) => t.querySelector('.toast-m')?.textContent === text);
  if (!found) throw new Error(`no toast says ${text}`);
  return found as HTMLElement;
});
const gets = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'GET' && c.path === path).length;
// moveTitles is each move's title as a screen reader says it, "large-1 to swift-4": two linked models around the
// kit's arrow icon, which is named "to".
const moveTitles = (el: ParentNode = document) => [...el.querySelectorAll('.fm-move-t')].map((t) =>
  [...t.children].map((c) => (c.getAttribute('role') === 'img' ? c.getAttribute('aria-label') : c.textContent)).join(' '));
const messages = (el: ParentNode) => [...el.querySelectorAll('pre.fm-msg')].map((p) => p.textContent);
// events is what each message is, as its line above the text names it.
const events = (el: ParentNode) => [...el.querySelectorAll('.fm-m .fm-meta > :first-child')].map((e) => e.textContent);

// models answers the model list the family form's picker reads.
const modelObject = (name: string) => ({
  project: 'demo', kind: 'model', name, version: 1, spec: { types: ['chat'] }, updated_at: '2026-11-20T15:10:00Z', updated_by: 'ana@example.com',
});
const models: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: [modelObject('large-1'), modelObject('small-1')] }) };
const reviewLines = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent);

describe('families', () => {
  it('is a tab of Models', () => {
    expect(findScreen('families')?.nav).toBeUndefined();
    expect(sectionOf('families')?.label).toBe('Models');
  });

  it('lists each family with its current model, follow and next step', async () => {
    const { calls } = renderWithApp({ routes: familyRoutes(), hash: '#/families' });
    expect(await screen.findByText('Waiting: acme/swift-4 lacks tools, which large-1 has')).toBeTruthy();
    const swift = rowOf('swift');
    expect(screen.getByRole('table', { name: 'Families' })).toBeTruthy();
    // The name is the row's link, in plain text: not the code font.
    const name = within(swift).getByRole('link', { name: 'swift' });
    expect(name.getAttribute('href')).toBe('#/families/swift');
    expect(name.className).not.toContain('mono');
    expect(within(swift).getByRole('img', { name: 'Waiting for acme/swift-4' }).getAttribute('data-tone')).toBe('warn');
    expect(within(swift).getByRole('link', { name: 'Catalog family acme/swift' }).getAttribute('href')).toBe('#/catalog?family=acme%2Fswift');
    expect(within(swift).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
    // Follow is a word in the row, never a live switch: what changes it is in the row's menu.
    expect(followCell('swift')).toBe('Latest');
    expect(within(swift).queryByRole('group')).toBeNull();
    expect(followCell('locked-swift')).toBe('Off');
    expect(within(swift).getByText('Waiting: acme/swift-4 lacks tools, which large-1 has')).toBeTruthy();
    expect(within(swift).queryByText('Locked')).toBeNull();
    const locked = rowOf('locked-swift');
    // Locked is a chip after the name, outside the row's link.
    expect(within(locked).getByText('Locked').className).toContain('chip');
    expect(within(locked).getByRole('link', { name: 'locked-swift' }).textContent).toBe('locked-swift');
    // Its mark waits for its own status, which may come a moment after swift's.
    expect((await within(locked).findByRole('img', { name: 'Not following' })).getAttribute('data-tone')).toBe('off');
    // The current model is an entity tag: an outlined chip that is the link.
    expect(within(locked).getByRole('link', { name: 'large-1' }).className).toContain('chip');
    expect(await within(locked).findByText('Newest served: acme/swift-3')).toBeTruthy();
    expect(gets(calls, '/admin/v1/families/swift/status')).toBe(1);
    expect(gets(calls, '/admin/v1/families/locked-swift/status')).toBe(1);
  });

  it("shows a row's status error in that row only", async () => {
    const down = error('GET', '/admin/v1/families/locked-swift/status', 503, 'unavailable', 'the catalog is not reachable');
    renderWithApp({ routes: [down, ...familyRoutes()], hash: '#/families' });
    // The reason is in the cell, not in a tooltip a phone cannot open.
    expect(await screen.findByText('Not read: the catalog is not reachable')).toBeTruthy();
    expect(within(rowOf('locked-swift')).getByText('Not read: the catalog is not reachable')).toBeTruthy();
    expect(document.querySelector('[title="the catalog is not reachable"]')).toBeNull();
    // The mark states no state the list has not read: a newer member may wait, and only the status says so.
    expect(within(rowOf('locked-swift')).getByRole('img', { name: 'Status not read' }).getAttribute('data-tone')).toBe('none');
    expect(within(rowOf('locked-swift')).queryByRole('img', { name: 'Not following' })).toBeNull();
    expect(within(rowOf('swift')).getByText('Waiting: acme/swift-4 lacks tools, which large-1 has')).toBeTruthy();
  });

  it('draws the empty ring until a family that follows the latest has its status, not the green mark', async () => {
    // quick follows the latest release and nothing waits; its status answers only when the test releases it.
    const data = familyData();
    const status = { ...data.statuses['locked-swift'], name: 'quick', follow: 'latest' };
    const routes = familyRoutes({ ...data, objects: [familyObject('quick', { catalog_family: 'acme/swift', current: 'large-1', follow: 'latest' })], statuses: { quick: status } });
    let release = () => {};
    const slow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/families/quick/status',
      reply: () => new Promise((ok) => { release = () => ok({ body: status }); }),
    };
    renderWithApp({ routes: [slow, ...routes], hash: '#/families' });
    await screen.findByRole('link', { name: 'quick' });
    const mark = () => within(rowOf('quick')).getByRole('img');
    expect([mark().getAttribute('aria-label'), mark().getAttribute('data-tone')]).toEqual(['Reading the status', 'none']);
    release();
    await waitFor(() => expect([mark().getAttribute('aria-label'), mark().getAttribute('data-tone')]).toEqual(['Following the latest release', 'ok']));
  });

  it('offers New family when there is none, and tells a reader who adds one', async () => {
    renderWithApp({ routes: [signedInAs('change'), models, ...familyRoutes({ ...familyData(), objects: [] })], hash: '#/families' });
    const empty = (await screen.findByText('No families yet')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe(
      'A family follows a catalog family, such as acme/swift, and can move its model to each newer release that passes the checks.',
    );
    // One filled button on the page: the empty state holds it, so the header does not.
    expect(screen.getAllByRole('button', { name: 'New family' })).toHaveLength(1);
    const add = within(empty).getByRole('button', { name: 'New family' });
    expect(add.className).toContain('pri');
    expect(add.querySelector('svg')).toBeTruthy();
    expect(document.body.textContent).not.toMatch(/bobr set|--spec|\{"/);
    cleanup();
    renderWithApp({ routes: [signedInAs('read'), ...familyRoutes({ ...familyData(), objects: [] })], hash: '#/families' });
    const read = (await screen.findByText('No families yet')).closest('.empty') as HTMLElement;
    expect(read.querySelector('.empty-b')?.textContent).toBe(
      'A family follows a catalog family, such as acme/swift, and can move its model to each newer release that passes the checks. A person with the change role adds one.',
    );
    expect(screen.queryByRole('button', { name: 'New family' })).toBeNull();
  });

  it('keeps New family on a project with no family, whatever filter the address holds', async () => {
    renderWithApp({ routes: [signedInAs('change'), models, ...familyRoutes({ ...familyData(), objects: [] })], hash: '#/families?q=swift' });
    // Nothing is there to match: the list says there is no family, not that none matches, and holds the button.
    const empty = (await screen.findByText('No families yet')).closest('.empty') as HTMLElement;
    expect(screen.queryByText('No families match')).toBeNull();
    expect(screen.getAllByRole('button', { name: 'New family' })).toEqual([within(empty).getByRole('button', { name: 'New family' })]);
  });

  it('creates a family in a form: a dry run, then the write with version 0', async () => {
    const data = { ...familyData(), objects: [] };
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), models, ...familyRoutes(data, writes)], hash: '#/families' });
    // The header shows the button until the list is known to be empty: then the empty state holds the one.
    await screen.findByText('No families yet');
    await user.click(screen.getByRole('button', { name: 'New family' }));
    const drawer = await screen.findByRole('dialog', { name: 'New family' });
    expectFormFirst(drawer);
    await user.type(within(drawer).getByLabelText('Name'), 'swift-2');
    await user.type(within(drawer).getByLabelText('Catalog family'), 'acme/swift');
    await user.click(within(drawer).getByRole('combobox', { name: 'Model it runs' }));
    await user.click(await within(drawer).findByRole('option', { name: /^small-1/ }));
    // The kit's select, with both ways to follow.
    const follow = within(drawer).getByLabelText('Follow') as HTMLSelectElement;
    expect(follow.value).toBe('latest');
    expect(follow.className).toContain('sel-in');
    expect([...follow.options].map((o) => o.textContent)).toEqual(['Follow each new release', 'Stay on this model until someone moves it']);
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    await within(drawer).findByText(/dry run/);
    expect(reviewLines(drawer)).toEqual([
      'Creates the family.',
      'Sets the catalog family to acme/swift.',
      'Sets the model it runs to small-1.',
      'Now follows each new release that passes the checks.',
    ]);
    const spec = { catalog_family: 'acme/swift', current: 'small-1', follow: 'latest' };
    expect(writes.map((w) => [w.path, w.query.get('dry_run'), JSON.parse(w.body!)])).toEqual([
      ['/admin/v1/objects/family/swift-2', 'true', { spec, expected_version: 0 }],
    ]);
    expect(data.objects).toHaveLength(0);
    await user.click(within(drawer).getByRole('button', { name: 'Create family' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(writes).toHaveLength(2);
    expect(writes[1].query.get('dry_run')).toBeNull();
    expect(await toastOf('Created the family swift-2.')).toBeTruthy();
    expect(await screen.findByRole('link', { name: 'swift-2' })).toBeTruthy();
    expect(within(rowOf('swift-2')).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
  });

  it('waits for the catalog family and the model, then checks the catalog family before the dry run', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), models, ...familyRoutes(familyData(), writes)], hash: '#/families' });
    await user.click(await screen.findByRole('button', { name: 'New family' }));
    const drawer = await screen.findByRole('dialog', { name: 'New family' });
    const review = () => within(drawer).getByRole('button', { name: 'Review and create' }) as HTMLButtonElement;
    expect(review().disabled).toBe(true);
    await user.type(within(drawer).getByLabelText('Name'), 'bad');
    expect(review().disabled).toBe(true);
    await user.type(within(drawer).getByLabelText('Catalog family'), 'swift');
    expect(review().disabled).toBe(true);
    await user.click(within(drawer).getByRole('combobox', { name: 'Model it runs' }));
    await user.click(await within(drawer).findByRole('option', { name: /^small-1/ }));
    expect(review().disabled).toBe(false);
    await user.click(review());
    expect((await within(drawer).findAllByText('Write the catalog family as lab/line, like acme/swift.')).length).toBeGreaterThan(0);
    expect(writes).toHaveLength(0);
  });

  it('offers New family in the header to the change role only, beside the stored families', async () => {
    renderWithApp({ routes: [signedInAs('change'), models, ...familyRoutes()], hash: '#/families' });
    await screen.findByRole('link', { name: 'swift' });
    expect(screen.getAllByRole('button', { name: 'New family' })).toHaveLength(1);
    // The one filled button of the page, with the plus, last in the header.
    const add = screen.getByRole('button', { name: 'New family' });
    expect(add.className).toContain('pri');
    expect(add.querySelector('svg')).toBeTruthy();
    expect(add.closest('header')).toBeTruthy();
    cleanup();
    renderWithApp({ routes: [signedInAs('read'), ...familyRoutes()], hash: '#/families' });
    await screen.findByRole('link', { name: 'swift' });
    expect(screen.queryByRole('button', { name: 'New family' })).toBeNull();
  });

  it('is reached by its own tab of Models, with no scope switch in the toolbar', async () => {
    renderWithApp({ routes: familyRoutes(), hash: '#/families' });
    await screen.findByRole('link', { name: 'swift' });
    const tabs = screen.getByRole('navigation', { name: 'Models' });
    expect(within(tabs).getAllByRole('link').map((a) => (a.firstChild?.textContent ?? '').trim())).toEqual(['Models', 'Vendors', 'Catalog', 'Families', 'Review']);
    // The tab says how many families there are, from the list the page reads; Review is a queue and says none.
    const own = within(tabs).getByRole('link', { name: 'Families 2' });
    expect(own.getAttribute('aria-current')).toBe('page');
    expect(own.querySelector('.n')?.textContent).toBe('2');
    expect(within(tabs).getByRole('link', { name: 'Review' }).querySelector('.n')).toBeNull();
    expect(within(tabs).getByRole('link', { name: 'Review' }).getAttribute('href')).toBe('#/review');
    // The toolbar starts at the search: the tab row says where the page is.
    const bar = screen.getByRole('toolbar', { name: 'Families' });
    expect(within(bar).queryByRole('group', { name: 'Catalog' })).toBeNull();
    expect(bar.firstElementChild?.contains(screen.getByLabelText('Search families'))).toBe(true);
    const crumbs = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(crumbs.textContent).toBe('demo/Models/Families');
  });

  it('sorts by a column, lowest first, and keeps the order in the address', async () => {
    const names = () => within(screen.getByRole('table', { name: 'Families' })).getAllByRole('rowheader').map((e) => e.querySelector('a')?.textContent);
    const { user } = renderWithApp({ routes: familyRoutes(), hash: '#/families' });
    await screen.findByRole('link', { name: 'swift' });
    // The list's own order is by name, and is written as nothing.
    expect(names()).toEqual(['locked-swift', 'swift']);
    expect(screen.getByRole('columnheader', { name: /^Family/ }).getAttribute('aria-sort')).toBe('ascending');
    await user.click(within(screen.getByRole('columnheader', { name: /^Family/ })).getByRole('button'));
    await waitFor(() => expect(window.location.hash).toBe('#/families?order=-name'));
    expect(names()).toEqual(['swift', 'locked-swift']);
    await user.click(within(screen.getByRole('columnheader', { name: /^Follow/ })).getByRole('button'));
    await waitFor(() => expect(window.location.hash).toBe('#/families?order=follow'));
    expect(names()).toEqual(['swift', 'locked-swift']);
    // A search keeps the order, and the list's own order takes it out of the address again.
    await user.type(screen.getByLabelText('Search families'), 'swift');
    await waitFor(() => expect(window.location.hash).toBe('#/families?order=follow&q=swift'));
    await user.clear(screen.getByLabelText('Search families'));
    await user.click(within(screen.getByRole('columnheader', { name: /^Family/ })).getByRole('button'));
    await waitFor(() => expect(window.location.hash).toBe('#/families'));
    expect(names()).toEqual(['locked-swift', 'swift']);
  });

  it('reads the order from the address, and an order it does not know as its own', async () => {
    const names = () => within(screen.getByRole('table', { name: 'Families' })).getAllByRole('rowheader').map((e) => e.querySelector('a')?.textContent);
    renderWithApp({ routes: familyRoutes(), hash: '#/families?order=-name' });
    await screen.findByRole('link', { name: 'swift' });
    expect(names()).toEqual(['swift', 'locked-swift']);
    expect(screen.getByRole('columnheader', { name: /^Family/ }).getAttribute('aria-sort')).toBe('descending');
    cleanup();
    renderWithApp({ routes: familyRoutes(), hash: '#/families?order=nothing' });
    await screen.findByRole('link', { name: 'swift' });
    expect(names()).toEqual(['locked-swift', 'swift']);
  });

  it('narrows the list as the search is typed, and keeps the search in the address', async () => {
    const { calls, user } = renderWithApp({ routes: familyRoutes(), hash: '#/families' });
    await screen.findByRole('link', { name: 'locked-swift' });
    expect(count()).toBe('2 families');
    await user.type(screen.getByLabelText('Search families'), 'locked');
    await waitFor(() => expect(window.location.hash).toBe('#/families?q=locked'));
    expect(screen.queryByRole('link', { name: 'swift' })).toBeNull();
    expect(screen.getByRole('link', { name: 'locked-swift' })).toBeTruthy();
    expect(count()).toBe('1 of 2 families');
    // The browser filters: neither the list nor a status is asked again.
    expect(gets(calls, '/admin/v1/objects/family')).toBe(1);
    expect(gets(calls, '/admin/v1/families/swift/status')).toBe(1);
    expect(gets(calls, '/admin/v1/families/locked-swift/status')).toBe(1);
  });

  it('searches the catalog family and the current model too', async () => {
    const data = familyData();
    data.objects[1] = familyObject('locked-swift', { catalog_family: 'nimbus/cirrus', current: 'small-1', locked: true }, 2);
    renderWithApp({ routes: familyRoutes(data), hash: '#/families?q=cirrus' });
    await screen.findByRole('link', { name: 'locked-swift' });
    expect(screen.queryByRole('link', { name: 'swift' })).toBeNull();
    cleanup();
    renderWithApp({ routes: familyRoutes(data), hash: '#/families?q=large-1' });
    await screen.findByRole('link', { name: 'swift' });
    expect(screen.queryByRole('link', { name: 'locked-swift' })).toBeNull();
  });

  it('filters by a field from the address, and takes the filter off by its chip', async () => {
    const { user } = renderWithApp({ routes: familyRoutes(), hash: '#/families?follow=off' });
    await screen.findByRole('link', { name: 'locked-swift' });
    expect(screen.queryByRole('link', { name: 'swift' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Remove filter: Follow is Off' }));
    expect(await screen.findByRole('link', { name: 'swift' })).toBeTruthy();
    expect(window.location.hash).toBe('#/families');
  });

  it('filters by Locked, the chip that took the place of the Locked column', async () => {
    renderWithApp({ routes: familyRoutes(), hash: '#/families?locked=no' });
    await screen.findByRole('link', { name: 'swift' });
    expect(screen.queryByRole('link', { name: 'locked-swift' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Remove filter: Locked is No' })).toBeTruthy();
    expect(screen.queryByRole('columnheader', { name: 'Locked' })).toBeNull();
  });

  it('says when no family matches, with a way back', async () => {
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes()], hash: '#/families?q=nothing-like-it' });
    const box = (await screen.findByText('No families match')).closest('.empty') as HTMLElement;
    expect(box.textContent).toContain('Nothing matches these filters.');
    expect((screen.getByLabelText('Search families') as HTMLInputElement).value).toBe('nothing-like-it');
    // The project has families, so the header keeps its button.
    expect(screen.getAllByRole('button', { name: 'New family' })).toHaveLength(1);
    await user.click(within(box).getByRole('button', { name: 'Clear filters' }));
    expect(await screen.findByRole('link', { name: 'swift' })).toBeTruthy();
    expect(window.location.hash).toBe('#/families');
  });

  it('hides a column from the columns menu, and offers the row height', async () => {
    const { user } = renderWithApp({ routes: familyRoutes(), hash: '#/families' });
    await screen.findByRole('link', { name: 'locked-swift' });
    const table = screen.getByRole('table', { name: 'Families' });
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Status', 'Family', 'Catalog family', 'Current', 'Follow', 'Next', '']);
    // No gutter before the mark: the first column is the status, as wide as the mark and the row's inset.
    expect((table.querySelector('tr.dtbl-hd > th') as HTMLElement).className).toContain('dtbl-ic');
    // A catalog family is the chip the Catalog list draws for it: ringed, with its icon, the id in the code font, a
    // link to the catalog filtered by it.
    const family = within(rowOf('locked-swift')).getByRole('link', { name: /^Catalog family / });
    expect([family.className, family.querySelector('svg') !== null]).toEqual(['chip sm ol mono', true]);
    expect(family.getAttribute('href')).toBe(`#/catalog?family=${encodeURIComponent(family.textContent ?? '')}`);
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Columns' })).getByRole('checkbox', { name: 'Catalog family' }));
    expect(within(table).queryByRole('columnheader', { name: 'Catalog family' })).toBeNull();
    expect(localStorage.getItem('bobr-cols:families')).toContain('catalog');
    expect(screen.getByRole('button', { name: /^Row height/ })).toBeTruthy();
  });

  it('shows the list while it loads and when it did not load, with Try again', async () => {
    const down = error('GET', '/admin/v1/objects/family', 503, 'unavailable', 'the store is not reachable');
    renderWithApp({ routes: [down, ...familyRoutes()], hash: '#/families' });
    expect(await screen.findByRole('status', { name: 'Loading families' })).toBeTruthy();
    expect(await screen.findByText('Families did not load')).toBeTruthy();
    expect(screen.getByText('the store is not reachable')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('opens a family from anywhere on its row, and leaves the menu its own press', async () => {
    const { user } = renderWithApp({ routes: familyRoutes(), hash: '#/families' });
    await screen.findByText('Newest served: acme/swift-3');
    await pickInMenu(user, 'swift', 'Stop following');
    expect(window.location.hash).toBe('#/families');
    await user.click(within(panelOf('Stop following for swift')).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    await user.click(screen.getByText('Newest served: acme/swift-3'));
    await waitFor(() => expect(window.location.hash).toBe('#/families/locked-swift'));
  });

  it('a new family named as a stored one is refused and stores nothing', async () => {
    const data = familyData();
    const before = JSON.stringify(data.objects);
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), models, ...familyRoutes(data, writes)], hash: '#/families' });
    await user.click(await screen.findByRole('button', { name: 'New family' }));
    const drawer = await screen.findByRole('dialog', { name: 'New family' });
    await user.type(within(drawer).getByLabelText('Name'), 'swift');
    await user.type(within(drawer).getByLabelText('Catalog family'), 'acme/swift');
    await user.click(within(drawer).getByRole('combobox', { name: 'Model it runs' }));
    await user.click(await within(drawer).findByRole('option', { name: /^small-1/ }));
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect((await within(drawer).findAllByText('family swift is at version 4, not 0')).length).toBeGreaterThan(0);
    expect(within(drawer).queryByRole('button', { name: 'Create family' })).toBeNull();
    expect(JSON.stringify(data.objects)).toBe(before);
  });

  it('turns following off with an empty note, sent as no header', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes(familyData(), writes)], hash: '#/families' });
    await pickInMenu(user, 'swift', 'Stop following');
    const panel = panelOf('Stop following for swift');
    expect(within(panel).getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    const lists = gets(calls, '/admin/v1/objects/family');
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Stop following for swift' })).toBeNull());
    expect(await toastOf('Turned following off for the family swift.')).toBeTruthy();
    expect(writes).toHaveLength(1);
    expect(writes[0].method).toBe('PUT');
    expect(writes[0].path).toBe('/admin/v1/objects/family/swift');
    expect(JSON.parse(writes[0].body!)).toEqual({
      spec: { catalog_family: 'acme/swift', current: 'large-1', follow: 'off' }, expected_version: 4,
    });
    expect(writes[0].headers).not.toHaveProperty('X-Bobr-Reason');
    await waitFor(() => expect(gets(calls, '/admin/v1/objects/family')).toBe(lists + 1));
    await waitFor(() => expect(followCell('swift')).toBe('Off'));
    // The menu now offers the other way.
    await user.click(await menuOf('swift'));
    expect(screen.getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Follow the latest release']);
  });

  it('shows the conflict message', async () => {
    const conflict = error('PUT', '/admin/v1/objects/family/swift', 409, 'conflict', 'family swift is at version 5, not 4');
    const { user } = renderWithApp({ routes: [conflict, ...familyRoutes()], hash: '#/families' });
    await pickInMenu(user, 'swift', 'Stop following');
    const panel = panelOf('Stop following for swift');
    await user.type(within(panel).getByLabelText('Note (optional)'), 'pause swift');
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(await within(panel).findByText('This family changed since you opened it. Close this and open it again to see the new version.')).toBeTruthy();
    expect(panelOf('Stop following for swift')).toBeTruthy();
  });

  it('says when the family already does this', async () => {
    const same: FixtureRoute = {
      method: 'PUT', path: '/admin/v1/objects/family/swift',
      reply: () => ({ body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' } } }),
    };
    const { user } = renderWithApp({ routes: [same, ...familyRoutes()], hash: '#/families' });
    await pickInMenu(user, 'swift', 'Stop following');
    const panel = panelOf('Stop following for swift');
    await user.type(within(panel).getByLabelText('Note (optional)'), 'pause swift');
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(await within(panel).findByText('Nothing to change: the family already does this.')).toBeTruthy();
    // An answer that stays in the panel says no toast.
    expect(document.querySelector('.toasts .toast')).toBeNull();
  });

  it('says a toast after following is turned on', async () => {
    const { user } = renderWithApp({ routes: [signedInAs('admin'), ...familyRoutes()], hash: '#/families' });
    await pickInMenu(user, 'locked-swift', 'Follow the latest release');
    await user.click(within(panelOf('Follow the latest release of locked-swift')).getByRole('button', { name: 'Save' }));
    expect(await toastOf('Turned following on for the family locked-swift.')).toBeTruthy();
  });

  it("gives a locked family's controls to an admin only", async () => {
    renderWithApp({ routes: [signedInAs('change'), ...familyRoutes()], hash: '#/families' });
    expect(await menuOf('swift')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'More for family locked-swift' })).toBeNull();
    expect(followCell('locked-swift')).toBe('Off');
    cleanup();

    renderWithApp({ routes: [signedInAs('change'), ...familyRoutes()], hash: '#/families/locked-swift' });
    expect(await screen.findByText('Locked: only an admin changes, moves or reverts it.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Move' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Follow locked-swift' })).toBeNull();
    cleanup();

    renderWithApp({ routes: [signedInAs('admin'), ...familyRoutes()], hash: '#/families' });
    expect(await menuOf('locked-swift')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'More for family swift' })).toBeTruthy();
    cleanup();

    renderWithApp({ routes: [signedInAs('admin'), ...familyRoutes()], hash: '#/families/locked-swift' });
    // A family with no move: the Moves card says so, and offers the move beside the header's own button.
    const none = (await screen.findByText('No moves yet')).closest('.empty') as HTMLElement;
    expect(none.className).toContain('sm');
    expect(none.querySelector('.empty-i')).toBeTruthy();
    expect(none.textContent).toContain('A move shows here when the family follows a new release or someone moves it.');
    expect(within(none).getByRole('button', { name: 'Move' }).className).not.toContain('pri');
    expect(screen.getAllByRole('button', { name: 'Move' })).toHaveLength(2);
    expect(screen.queryByRole('button', { name: 'Revert' })).toBeNull();
    cleanup();

    // A person who may not move it reads the same state with no button.
    renderWithApp({ routes: [signedInAs('change'), ...familyRoutes()], hash: '#/families/locked-swift' });
    const plain = (await screen.findByText('No moves yet')).closest('.empty') as HTMLElement;
    expect(within(plain).queryByRole('button')).toBeNull();
  });

  it('shows no controls to a read user', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...familyRoutes()], hash: '#/families' });
    expect(await screen.findByText('Waiting: acme/swift-4 lacks tools, which large-1 has')).toBeTruthy();
    expect(followCell('swift')).toBe('Latest');
    expect(screen.queryByRole('group', { name: /^Follow / })).toBeNull();
    expect(screen.queryByRole('button', { name: /^More for family/ })).toBeNull();
    cleanup();

    renderWithApp({ routes: [signedInAs('read'), ...familyRoutes()], hash: '#/families/swift' });
    expect(await screen.findByText('Moved by a person')).toBeTruthy();
    expect(screen.getByText('Latest')).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Follow swift' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Move' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Revert' })).toBeNull();
  });

  it('lists every move with its message', async () => {
    renderWithApp({ routes: familyRoutes(), hash: '#/families/swift' });
    expect(await screen.findByText('Moved by a person')).toBeTruthy();
    await waitFor(() => expect(messages(document)).toHaveLength(5));

    const [three, two] = [...document.querySelectorAll<HTMLElement>('.fm-move')];
    expect(document.querySelectorAll('.fm-move')).toHaveLength(2);
    // The arrow is the arrow, not a hyphen and an angle bracket.
    expect(moveTitles(three)).toEqual(['swift-2 to large-1']);
    // The arrow between the two models is the kit's icon, not a character of the text.
    const title = three.querySelector('.fm-move-t') as HTMLElement;
    expect(title.textContent).toBe('swift-2large-1');
    expect(title.querySelector('.fm-to > svg.i.s12')).toBeTruthy();
    expect(document.body.textContent).not.toContain('->' + ' large-1');
    expect(within(three).getByRole('link', { name: 'acme/swift-3' }).getAttribute('href')).toBe('#/catalog/acme/swift-3');
    expect(within(three).getByText('Moved by a person')).toBeTruthy();
    // A move's status is its mark, first in the entry; the move the family runs now says so in a chip.
    expect(within(three).getByRole('img', { name: 'Moved' }).getAttribute('data-tone')).toBe('ok');
    expect(three.firstElementChild).toBe(within(three).getByRole('img', { name: 'Moved' }));
    expect(within(three).getByText('Current').className).toContain('chip');
    expect(within(three).queryByText('moved')).toBeNull();
    expect(within(three).getByText('Predicted: +$0.02 a month')).toBeTruthy();
    expect(within(three).getByText('Measured: +$0.02 a month')).toBeTruthy();
    expect(within(three).getByText('Evals: none started')).toBeTruthy();
    expect(messages(three)).toEqual([MEASURED_TEXT, MANUAL_TEXT]);

    expect(within(two).getByText('Moved by the catalog')).toBeTruthy();
    // A move taken back is the kit's grey slash: amber is for a warning, and nothing here warns.
    expect(within(two).getByRole('img', { name: 'Reverted' }).getAttribute('data-tone')).toBe('off');
    expect(within(two).queryByText('Current')).toBeNull();
    expect(within(two).queryByText('reverted')).toBeNull();
    expect(within(two).getByText('Measured: 7 days after the move')).toBeTruthy();
    expect(messages(two)).toEqual([REVERTED_TEXT, MOVED_TEXT]);
    expect(messages(two)[1]).toContain('Eval: support.reply has no test set.');

    const before = screen.getByRole('heading', { name: 'Before any move' }).closest('.card') as HTMLElement;
    expect(messages(before)).toEqual([WAITING_TEXT]);
    // Each message is named in words, not by its type.
    expect(events(three)).toEqual(['Measured after the move', 'Moved to another model']);
    expect(events(two)).toEqual(['Moved back', 'Moved to another model']);
    expect(events(before)).toEqual(['Waiting to move']);
    expect(document.querySelector('.fm-m .fm-meta .mono')).toBeNull();
    expect(document.body.textContent).not.toContain(PRICE_TEXT);
    expect(document.body.textContent).not.toContain(OTHER_TEXT);
  });

  it('names a message of a type this build does not know as written, in mono', async () => {
    const data = familyData();
    data.notices.unshift(notice(109, 'family.renamed', 'family:swift', '2026-11-28T09:00:00Z', 'swift is now swifty.'));
    await renderSettled({ routes: familyRoutes(data), hash: '#/families/swift' });
    const name = screen.getByText('family.renamed');
    expect(name.classList.contains('mono')).toBe(true);
    expect(screen.getByText('Measured after the move').classList.contains('mono')).toBe(false);
  });

  it('loads more messages', async () => {
    const data = familyData();
    const pages: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/notices',
      reply: (req) => req.query.get('cursor') === '103'
        ? { body: { notices: data.notices.filter((n) => n.id < 103), next_cursor: '' } }
        : { body: { notices: data.notices.filter((n) => n.id >= 103), next_cursor: '103' } },
    };
    const { calls, user } = renderWithApp({ routes: [pages, ...familyRoutes(data)], hash: '#/families/swift' });
    await user.click(await screen.findByRole('button', { name: 'Load more messages' }));
    expect(await screen.findByRole('heading', { name: 'Before any move' })).toBeTruthy();
    const asked = calls.filter((c) => c.path === '/admin/v1/notices');
    expect(asked.map((c) => [c.query.get('limit'), c.query.get('cursor')])).toEqual([['100', null], ['100', '103']]);
    expect(messages(document)).toContain(WAITING_TEXT);
    expect(screen.queryByRole('button', { name: 'Load more messages' })).toBeNull();
  });

  it('reverts with a note', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes(familyData(), writes)], hash: '#/families/swift' });
    await openRevert(user);
    const panel = panelOf('Revert the last move of swift');
    expect(within(panel).getByText('swift goes back from large-1 to swift-2.')).toBeTruthy();
    await user.type(within(panel).getByLabelText('Note (optional)'), 'swift-3 answers refunds worse');
    const moves = gets(calls, '/admin/v1/families/swift/moves');
    await user.click(within(panel).getByRole('button', { name: 'Revert' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Revert the last move of swift' })).toBeNull());
    expect(await toastOf('Reverted the family swift to swift-2.')).toBeTruthy();
    // The panel sent the revert as a dry run when it opened, then the revert itself.
    const real = () => writes.filter((w) => w.query.get('dry_run') !== 'true');
    expect(writes[0].query.get('dry_run')).toBe('true');
    expect(real()).toHaveLength(1);
    expect([real()[0].method, real()[0].path, real()[0].body]).toEqual(['POST', '/admin/v1/families/swift/revert', '{"expected_move":3}']);
    expect(real()[0].headers['X-Bobr-Reason']).toBe('swift-3 answers refunds worse');
    // The panel reads the moves once before it reverts, and the page reads them again after.
    await waitFor(() => expect(gets(calls, '/admin/v1/families/swift/moves')).toBe(moves + 2));
    // Nothing is left to revert once the page has drawn the moves it read again: its last move is marked taken back.
    // The menu reads the same moves, so it is opened once, after that. Opening and closing it in a retry until its row
    // was off had to finish a whole round within the wait's one second, which a busy machine does not give it.
    await waitFor(() => expect(within(document.querySelector('.fm-move') as HTMLElement).getByRole('img', { name: 'Reverted' })).toBeTruthy());
    const [row] = await more(user);
    expect(row.getAttribute('aria-disabled')).toBe('true');
    expect(row.textContent).toContain('The family has no move to revert.');
  });

  it('lists what a revert leaves asking for a thinking level when the panel opens', async () => {
    const data = familyData();
    data.moves.swift[0].from_model = 'small-1';
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes(data, writes)], hash: '#/families/swift' });
    await openRevert(user);
    const panel = panelOf('Revert the last move of swift');
    expect(await within(panel).findByText(
      'operation support.reply asks for thinking medium, but family swift (now model small-1) has no thinking control: no level is sent')).toBeTruthy();
    expect(writes.map((w) => [w.path, w.query.get('dry_run')])).toEqual([['/admin/v1/families/swift/revert', 'true']]);
    expect(data.moves.swift[0].status).toBe('moved');
  });

  it('moves by hand, after a review', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes(familyData(), writes)], hash: '#/families/swift' });
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const panel = panelOf('Move swift');
    await user.type(within(panel).getByLabelText('Note (optional)'), 'try swift-3 again');
    await user.click(within(panel).getByRole('button', { name: 'Review move' }));
    expect(within(panel).getByText('Name the model to move to.')).toBeTruthy();
    expect(writes).toHaveLength(0);

    await user.type(within(panel).getByLabelText('To'), 'swift-3');
    await user.type(within(panel).getByLabelText('On behalf of'), 'TICKET-12');
    await user.click(within(panel).getByRole('button', { name: 'Review move' }));
    const checked = await within(panel).findByText('Checked: no setting asks swift-3 for a thinking level it lacks. Press Move to move swift.');
    // The review's answer is the kit's note, said to a screen reader without taking the focus.
    expect(checked.closest('.note')?.getAttribute('role')).toBe('status');
    expect(writes).toHaveLength(1);
    expect(writes[0].query.get('dry_run')).toBe('true');
    // The review's answer stays in the panel: no toast yet.
    expect(document.querySelector('.toasts .toast')).toBeNull();
    await user.click(within(panel).getByRole('button', { name: 'Move' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Move swift' })).toBeNull());
    expect(await toastOf('Moved the family swift to swift-3.')).toBeTruthy();
    expect(writes).toHaveLength(2);
    expect([writes[1].method, writes[1].path, writes[1].query.has('dry_run')]).toEqual(['POST', '/admin/v1/families/swift/move', false]);
    expect(JSON.parse(writes[1].body!)).toEqual({ to: 'swift-3' });
    expect(writes[1].headers['X-Bobr-Reason']).toBe('try swift-3 again');
    expect(writes[1].headers['X-Bobr-On-Behalf-Of']).toBe('TICKET-12');
  });

  it('lists the settings a move leaves asking for a thinking level the new model lacks, and asks again when To changes', async () => {
    const writes: ApiRequest[] = [];
    const data = familyData();
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes(data, writes)], hash: '#/families/swift' });
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const panel = panelOf('Move swift');
    await user.type(within(panel).getByLabelText('To'), 'small-1');
    await user.click(within(panel).getByRole('button', { name: 'Review move' }));
    expect(await within(panel).findByText(
      'operation support.reply asks for thinking medium, but family swift (now model small-1) has no thinking control: no level is sent')).toBeTruthy();
    expect(within(panel).getByText('Checked: the settings above ask for a thinking level small-1 lacks. Press Move to move swift anyway.')).toBeTruthy();
    // What the move leaves is the kit's amber note.
    expect(within(panel).getByText(/^After this, these settings ask for a thinking level the model lacks:/).closest('.note')?.className).toBe('note warn');
    expect(within(panel).getByRole('button', { name: 'Move' })).toBeTruthy();
    // The dry run wrote nothing.
    expect(data.objects.find((o) => o.name === 'swift')?.version).toBe(4);
    expect(data.moves.swift).toHaveLength(2);

    await user.type(within(panel).getByLabelText('To'), '0');
    expect(within(panel).getByRole('button', { name: 'Review move' })).toBeTruthy();
    expect(within(panel).queryByText(/support\.reply asks for thinking medium/)).toBeNull();
    expect(within(panel).queryByText(/^Checked:/)).toBeNull();
  });

  it('moves to a model the move must build, which cannot be previewed', async () => {
    const built: FixtureRoute = {
      method: 'POST', path: '/admin/v1/families/swift/move',
      reply: (req) => (req.query.get('dry_run') === 'true'
        ? { status: 409, body: { error: { code: 'conflict', message: 'a dry run cannot show a move to acme/swift-3 before its model is built; run it without --dry-run' } } }
        : { body: { move: { id: 9, family: 'swift', from_model: 'large-1', to_model: 'swift-3', to_catalog: 'acme/swift-3' }, change: { id: 99 }, notice: null, would_hold: [], warnings: [] } }),
    };
    const { user } = renderWithApp({ routes: [signedInAs('change'), built, ...familyRoutes()], hash: '#/families/swift' });
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const panel = panelOf('Move swift');
    await user.type(within(panel).getByLabelText('To'), 'acme/swift-3');
    await user.click(within(panel).getByRole('button', { name: 'Review move' }));
    expect(await within(panel).findByText('acme/swift-3 is built by the move itself, so it cannot be checked first. Press Move to build it and move swift.')).toBeTruthy();
    await user.click(within(panel).getByRole('button', { name: 'Move' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Move swift' })).toBeNull());
  });

  it("shows the server's answer while moves are not built", async () => {
    const stub = error('POST', '/admin/v1/families/swift/move', 404, 'not_found', 'POST /admin/v1/families/{name}/move is not built yet');
    const { user } = renderWithApp({ routes: [stub, ...familyRoutes()], hash: '#/families/swift' });
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const panel = panelOf('Move swift');
    await user.type(within(panel).getByLabelText('To'), 'acme/swift-3');
    await user.type(within(panel).getByLabelText('Note (optional)'), 'try swift-3 again');
    await user.click(within(panel).getByRole('button', { name: 'Review move' }));
    expect(await within(panel).findByText('POST /admin/v1/families/{name}/move is not built yet')).toBeTruthy();
    expect(panelOf('Move swift')).toBeTruthy();
  });

  it("shows the server's refusal of a revert", async () => {
    const refused = error('POST', '/admin/v1/families/swift/revert', 403, 'forbidden', 'reverting a locked family needs the admin role');
    const { user } = renderWithApp({ routes: [refused, ...familyRoutes()], hash: '#/families/swift' });
    await openRevert(user);
    const panel = panelOf('Revert the last move of swift');
    await user.type(within(panel).getByLabelText('Note (optional)'), 'go back');
    await user.click(within(panel).getByRole('button', { name: 'Revert' }));
    // A refusal is the kit's red box, said to a screen reader at once.
    const refusal = await within(panel).findByText('reverting a locked family needs the admin role');
    expect(refusal.className).toBe('dlg-err');
    expect(refusal.getAttribute('role')).toBe('alert');
  });

  it('an unknown family says so and links every family, with no Try again', async () => {
    renderWithApp({ routes: familyRoutes(), hash: '#/families/nope' });
    const box = (await screen.findByText('No family named nope')).closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(box.textContent).toContain('No family of this project has this name.');
    expect(screen.getByRole('link', { name: 'All families' }).getAttribute('href')).toBe('#/families');
    // An outline button that is a link, not a violet one.
    expect(screen.getByRole('link', { name: 'All families' }).className).toBe('btn out');
    expect(screen.queryByText('family nope does not exist')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it("opens a family's page with the crumb line, the name and its state", async () => {
    renderWithApp({ routes: [signedInAs('change'), ...familyRoutes()], hash: '#/families/swift' });
    const mark = await screen.findByRole('img', { name: 'Waiting for acme/swift-4' });
    expect(mark.getAttribute('data-tone')).toBe('warn');
    const header = mark.closest('header') as HTMLElement;
    // The name is the title in plain text, and the state's words follow its mark for the eye only.
    expect(within(header).getByRole('heading', { name: 'swift' }).querySelector('.mono')).toBeNull();
    expect(mark.nextElementSibling?.textContent).toBe('Waiting for acme/swift-4');
    expect(mark.nextElementSibling?.getAttribute('aria-hidden')).toBe('true');
    // The words are a plain span: the kit's header finds them after the mark, and leaves them out where a phone's
    // bar has no room. No class of the screen's own names them.
    expect(mark.nextElementSibling?.hasAttribute('class')).toBe(false);
    const crumbs = within(header).getByRole('navigation', { name: 'Breadcrumb' });
    expect(within(crumbs).getAllByRole('link').map((a) => a.textContent)).toEqual(['demo', 'Models', 'Families']);
    expect(within(crumbs).getByRole('link', { name: 'Families' }).getAttribute('href')).toBe('#/families');
    // Its version is a chip beside the name, and its facts are one line of chips under the bar.
    expect(within(header).getByLabelText('Version 4').textContent).toBe('v4');
    // The version is an outlined chip, after the name and before the status, as on every record page.
    const version = within(header).getByLabelText('Version 4');
    expect(['chip', 'ol', 'mono'].every((c) => version.classList.contains(c))).toBe(true);
    expect(version.previousElementSibling?.tagName).toBe('H1');
    const facts = header.querySelector('.hdr-facts') as HTMLElement;
    expect(within(facts).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
    expect(within(facts).getByRole('link', { name: 'Catalog family acme/swift' }).getAttribute('href')).toBe('#/catalog?family=acme%2Fswift');
    expect(within(facts).getByText(/^Updated .* by ana@example\.com$/)).toBeTruthy();
    expect(within(facts).queryByText('Locked')).toBeNull();
    // One filled button, Move, last in the header; Revert is in the More menu before it.
    const acts = [...header.querySelectorAll('.acts button')];
    expect(acts.map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual(['More for family swift', 'Move']);
    expect(within(header).getByRole('button', { name: 'Move' }).className).toContain('pri');
    expect(document.querySelectorAll('.fm .btn.pri')).toHaveLength(1);
    expect(within(header).queryByRole('button', { name: 'Revert' })).toBeNull();
  });

  it('deletes the family from the More menu after a red confirm, says so in a toast and opens the list without it', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('admin'), ...familyRoutes(familyData(), writes)], hash: '#/families/swift' });
    await screen.findByText('Moved by a person');
    const rows = await more(user);
    // Delete ends the menu, in red, after Revert.
    expect(rows.map((r) => r.querySelector('.more-t > span')?.textContent)).toEqual(['Revert the last move', 'Delete']);
    expect(rows[1].classList.contains('danger')).toBe(true);
    await user.click(rows[1]);
    const confirm = panelOf('Delete family swift?');
    const go = within(confirm).getByRole('button', { name: 'Delete family' });
    expect(go.className).toBe('btn pri danger');
    await user.click(go);
    await waitFor(() => expect(window.location.hash).toBe('#/families'));
    expect(writes.filter((w) => w.method === 'DELETE').map((w) => [w.path, w.query.get('expected_version')])).toEqual([['/admin/v1/objects/family/swift', '4']]);
    await toastOf('Deleted the family swift.');
    await screen.findByRole('link', { name: 'locked-swift' });
    expect(screen.queryByRole('link', { name: 'swift' })).toBeNull();
  });

  it('keeps the delete dialog open with what the server says when it refuses', async () => {
    const refused = error('DELETE', '/admin/v1/objects/family/swift', 409, 'conflict', 'family swift is still used by operation support.reply');
    const { user } = renderWithApp({ routes: [signedInAs('admin'), refused, ...familyRoutes()], hash: '#/families/swift' });
    await screen.findByText('Moved by a person');
    await user.click((await more(user))[1]);
    const confirm = panelOf('Delete family swift?');
    await user.click(within(confirm).getByRole('button', { name: 'Delete family' }));
    expect((await within(confirm).findByRole('alert')).textContent).toBe('family swift is still used by operation support.reply');
    expect(window.location.hash).toBe('#/families/swift');
  });

  it('deletes a family that changed since the page read it on the second press: the dialog reads it again and says so', async () => {
    const data = familyData();
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('admin'), ...familyRoutes(data, writes)], hash: '#/families/swift' });
    await screen.findByText('Moved by a person');
    // Someone else saves the family: the server holds version 5, the page shows 4.
    const at = data.objects.findIndex((o) => o.name === 'swift');
    data.objects[at] = { ...data.objects[at], version: 5 };
    await user.click((await more(user))[1]);
    const confirm = panelOf('Delete family swift?');
    await user.click(within(confirm).getByRole('button', { name: 'Delete family' }));
    expect((await within(confirm).findByRole('alert')).textContent)
      .toBe('This family changed since the page read it, and is at version 5 now. Delete family deletes that version.');
    // The page reads the family again: its header shows the version that is stored.
    expect(await within(document.querySelector('header.hdr') as HTMLElement).findByLabelText('Version 5')).toBeTruthy();
    await user.click(within(confirm).getByRole('button', { name: 'Delete family' }));
    await waitFor(() => expect(window.location.hash).toBe('#/families'));
    expect(writes.filter((w) => w.method === 'DELETE').map((w) => w.query.get('expected_version'))).toEqual(['4', '5']);
    await toastOf('Deleted the family swift.');
  });

  it('says why Revert is off while the moves are being read, and when they could not be read', async () => {
    const data = familyData();
    let answer!: () => void;
    const held = new Promise<void>((done) => {
      answer = done;
    });
    const slow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/families/swift/moves',
      reply: async () => {
        await held;
        return { body: { moves: data.moves.swift } };
      },
    };
    const { user } = renderWithApp({ routes: [signedInAs('admin'), slow, ...familyRoutes(data)], hash: '#/families/swift' });
    // The menu is there as soon as the family is read. The family has a move that stands: the row does not say it has none.
    const [reading] = await more(user);
    expect(reading.getAttribute('aria-disabled')).toBe('true');
    expect(reading.textContent).toContain('Reading the moves.');
    expect(reading.textContent).not.toContain('The family has no move to revert.');
    await user.keyboard('{Escape}');
    answer();
    await screen.findByText('Moved by a person');
    const [revert] = await more(user);
    expect(revert.getAttribute('aria-disabled')).toBeNull();
    expect(revert.textContent).toContain('Back to swift-2');
    cleanup();

    const down = error('GET', '/admin/v1/families/swift/moves', 500, 'internal', 'The store is down.');
    const failed = renderWithApp({ routes: [signedInAs('admin'), down, ...familyRoutes()], hash: '#/families/swift' });
    // The Moves card says the read failed, and the row says the same: it does not say there is no move.
    expect((await screen.findByRole('alert')).textContent).toBe('The store is down.');
    const [off] = await more(failed.user);
    expect(off.getAttribute('aria-disabled')).toBe('true');
    expect(off.textContent).toContain('The moves were not read: The store is down.');
    expect(off.textContent).not.toContain('The family has no move to revert.');
  });

  it.each([
    ['Move swift', 'Review move'],
    ['Stop following for swift', 'Save'],
    ['Revert the last move of swift', 'Revert'],
  ])('sends the write on Enter in On behalf of, as in the note: %s', async (title) => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes(familyData(), writes)], hash: '#/families/swift' });
    await screen.findByText('Moved by a person');
    if (title === 'Move swift') {
      await user.click(screen.getByRole('button', { name: 'Move' }));
      await user.type(within(panelOf(title)).getByLabelText('To'), 'swift-3');
    } else if (title === 'Stop following for swift') {
      await user.click(within(screen.getByRole('group', { name: 'Follow swift' })).getByRole('button', { name: 'Off' }));
    } else await openRevert(user);
    const panel = panelOf(title);
    // What the dialog sent by itself when it opened: Revert's dry run.
    await waitFor(() => expect(writes).toHaveLength(title.startsWith('Revert') ? 1 : 0));
    const opened = writes.length;
    await user.type(within(panel).getByLabelText('On behalf of'), 'TICKET-12{Enter}');
    await waitFor(() => expect(writes).toHaveLength(opened + 1));
    expect(writes[opened].headers['X-Bobr-On-Behalf-Of']).toBe('TICKET-12');
    // Move's first press is its review, which stays in the dialog; the other two write and close.
    if (title === 'Move swift') expect(await within(panel).findByText(/^Checked: no setting asks swift-3/)).toBeTruthy();
    else await waitFor(() => expect(screen.queryByRole('dialog', { name: title })).toBeNull());
  });

  it('keeps Revert in the More menu, off with its reason while no move stands', async () => {
    const { user } = renderWithApp({ routes: [signedInAs('admin'), ...familyRoutes()], hash: '#/families/swift' });
    await screen.findByText('Moved by a person');
    const [revert] = await more(user);
    expect(revert.textContent).toContain('Revert the last move');
    expect(revert.textContent).toContain('Back to swift-2');
    expect(revert.getAttribute('aria-disabled')).toBeNull();
    cleanup();
    const locked = renderWithApp({ routes: [signedInAs('admin'), ...familyRoutes()], hash: '#/families/locked-swift' });
    await screen.findByText('No moves yet');
    const [off] = await more(locked.user, 'locked-swift');
    expect(off.getAttribute('aria-disabled')).toBe('true');
    expect(off.textContent).toContain('The family has no move to revert.');
    // A locked family says so among its facts.
    expect(within(document.querySelector('.hdr-facts') as HTMLElement).getByText('Locked')).toBeTruthy();
  });

  it('opens Move in a dialog the keyboard lands in, which Escape closes', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes(familyData(), writes)], hash: '#/families/swift' });
    const open = await screen.findByRole('button', { name: 'Move' });
    await user.click(open);
    const panel = panelOf('Move swift');
    expect(panel.getAttribute('aria-modal')).toBe('true');
    // The focus is in the first field, so a person types the model at once.
    expect(document.activeElement).toBe(within(panel).getByLabelText('To'));
    // One filled button in the dialog, after Cancel.
    expect([...panel.querySelectorAll('.dlg-f button')].map((b) => [b.textContent, b.className.includes('pri')])).toEqual([['Cancel', false], ['Review move', true]]);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(open);
    // Enter in the field is a press on the button.
    await user.click(open);
    await user.keyboard('swift-3{Enter}');
    expect(await within(panelOf('Move swift')).findByText(/^Checked: no setting asks swift-3/)).toBeTruthy();
    expect(writes.map((w) => w.query.get('dry_run'))).toEqual(['true']);
  });

  it('opens Follow and Revert in dialogs too, with the focus in the note', async () => {
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes()], hash: '#/families/swift' });
    const sw = await screen.findByRole('group', { name: 'Follow swift' });
    await user.click(within(sw).getByRole('button', { name: 'Off' }));
    const follow = panelOf('Stop following for swift');
    expect(document.activeElement).toBe(within(follow).getByLabelText('Note (optional)'));
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    await openRevert(user);
    const revert = panelOf('Revert the last move of swift');
    expect(document.activeElement).toBe(within(revert).getByLabelText('Note (optional)'));
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it("says a family's follow state in the header when nothing waits", async () => {
    const data = familyData();
    data.statuses.swift = { ...data.statuses.swift, waiting: null };
    renderWithApp({ routes: familyRoutes(data), hash: '#/families/swift' });
    expect((await screen.findByRole('img', { name: 'Following the latest release' })).getAttribute('data-tone')).toBe('ok');
    expect(screen.getByText('Nothing waits')).toBeTruthy();
    cleanup();
    renderWithApp({ routes: familyRoutes(), hash: '#/families/locked-swift' });
    expect((await screen.findByRole('img', { name: 'Not following' })).getAttribute('data-tone')).toBe('off');
  });

  it('draws the current model as a tag and the waiting member with its mark, with no dot and no pill', async () => {
    renderWithApp({ routes: familyRoutes(), hash: '#/families/swift' });
    const waits = await screen.findByRole('img', { name: 'Waiting' });
    expect(waits.getAttribute('data-tone')).toBe('warn');
    expect(waits.nextElementSibling?.textContent).toBe('acme/swift-4');
    const now = screen.getByRole('heading', { name: 'Now' }).closest('.card') as HTMLElement;
    const model = within(now).getByRole('link', { name: 'large-1' });
    expect(model.className).toContain('chip');
    expect(model.getAttribute('href')).toBe('#/models/large-1');
    await screen.findByText('Moved by a person');
    expect(document.querySelector('.fm .fm-dot')).toBeNull();
    expect(document.querySelector('.fm .st')).toBeNull();
    expect(document.querySelector('.fm .pill')).toBeNull();
  });

  it('shows a status error on the family page, with no Move or Revert', async () => {
    const down = error('GET', '/admin/v1/families/swift/status', 503, 'unavailable', 'the catalog is not reachable');
    await renderSettled({ routes: [signedInAs('change'), down, ...familyRoutes()], hash: '#/families/swift' });
    expect(screen.getByText('the catalog is not reachable')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Move' })).toBeNull();
    expect(screen.queryByRole('button', { name: /^More for family/ })).toBeNull();
    expect(document.querySelector('.hdr-facts')).toBeNull();
  });

  it('shows a moves error and a notices error inside the Moves card only', async () => {
    const moves = error('GET', '/admin/v1/families/swift/moves', 500, 'internal', 'the moves store is down');
    const notices = error('GET', '/admin/v1/notices', 500, 'internal', 'the notices store is down');
    await renderSettled({ routes: [moves, notices, ...familyRoutes()], hash: '#/families/swift' });
    const card = screen.getByRole('heading', { name: 'Moves' }).closest('.card') as HTMLElement;
    // Each is the kit's red error line.
    expect(within(card).getByText('the moves store is down').className).toContain('field-err');
    expect(within(card).getByText('the notices store is down').className).toContain('field-err');
    expect(screen.getByText('acme/swift-4 lacks tools, which large-1 has')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Move' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('turns following off on the family page and reads the status again', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes(familyData(), writes)], hash: '#/families/swift' });
    const sw = await screen.findByRole('group', { name: 'Follow swift' });
    await user.click(within(sw).getByRole('button', { name: 'Off' }));
    const panel = panelOf('Stop following for swift');
    expect(within(panel).getByText('swift stays on large-1 until someone moves it.')).toBeTruthy();
    await user.type(within(panel).getByLabelText('Note (optional)'), 'pause swift');
    const statuses = gets(calls, '/admin/v1/families/swift/status');
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(gets(calls, '/admin/v1/families/swift/status')).toBe(statuses + 1));
    expect(writes.map((w) => [w.method, w.path])).toEqual([['PUT', '/admin/v1/objects/family/swift']]);
    const after = screen.getByRole('group', { name: 'Follow swift' });
    await waitFor(() => expect(within(after).getByRole('button', { name: 'Off' }).getAttribute('aria-pressed')).toBe('true'));
  });

  it('disables the button while the request runs', async () => {
    let release!: () => void;
    const held = new Promise<void>((r) => {
      release = r;
    });
    const slow: FixtureRoute = {
      method: 'POST', path: '/admin/v1/families/swift/move', reply: async () => {
        await held;
        return { body: {} };
      },
    };
    const { user } = renderWithApp({ routes: [slow, ...familyRoutes()], hash: '#/families/swift' });
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const panel = panelOf('Move swift');
    await user.type(within(panel).getByLabelText('To'), 'swift-2');
    await user.type(within(panel).getByLabelText('Note (optional)'), 'back to swift-2');
    const button = within(panel).getByRole('button', { name: 'Review move' }) as HTMLButtonElement;
    await user.click(button);
    // Held, not disabled: the button keeps the focus while the request runs, and takes no second press.
    await waitFor(() => expect(waits(button)).toBe(true));
    expect(button.disabled).toBe(false);
    release();
    await user.click(await within(panel).findByRole('button', { name: 'Move' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Move swift' })).toBeNull());
  });

  it("lists a move's eval runs", async () => {
    const data = familyData();
    data.moves.swift[0].evals = [
      { operation: 'support.reply', done: false },
      { operation: 'support.refund', done: true, gate: 'pass' },
    ] as unknown as Move['evals'];
    renderWithApp({ routes: familyRoutes(data), hash: '#/families/swift' });
    expect(await screen.findByText('Moved by a person')).toBeTruthy();
    const [three, two] = [...document.querySelectorAll<HTMLElement>('.fm-move')];
    expect([...three.querySelectorAll('.fm-evals li')].map((li) => li.textContent)).toEqual([
      'support.reply: running', 'support.refund: done, gate pass',
    ]);
    expect(within(three).queryByText('Evals: none started')).toBeNull();
    expect(within(two).getByText('Evals: none started')).toBeTruthy();
    // A run's line is a sentence: the text face, not the code font.
    expect(three.querySelector('.fm-evals .mono')).toBeNull();
  });

  it("names a move's two models as the kit's links to them", async () => {
    renderWithApp({ routes: familyRoutes(familyData()), hash: '#/families/swift' });
    expect(await screen.findByText('Moved by a person')).toBeTruthy();
    const title = document.querySelector('.fm-move .fm-move-t') as HTMLElement;
    const models = within(title).getAllByRole('link');
    // Between them the kit's arrow icon, said "to": the title's text is the two names alone.
    expect(moveTitles()[0]).toBe(`${models[0].textContent} to ${models[1].textContent}`);
    expect(title.textContent).toBe(`${models[0].textContent}${models[1].textContent}`);
    expect(models.map((a) => [a.className, a.getAttribute('href')])).toEqual(
      models.map((a) => ['ent', `#/models/${a.textContent}`]));
  });

  it('drops a Load more that was still running when the page reads its messages again', async () => {
    // Pages of 4: the first is 108 to 105 and Load more asks below 105. That answer waits until the
    // test releases it, after a move added notice 109 and the page read 109 to 106 again.
    const data = familyData();
    let release!: () => void;
    const held = new Promise<void>((r) => {
      release = r;
    });
    const pages: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/notices',
      reply: async (req) => {
        const cursor = Number(req.query.get('cursor') ?? 0);
        const page = data.notices.filter((n) => !cursor || n.id < cursor).slice(0, 4);
        if (cursor === 105) await held;
        return { body: { notices: page, next_cursor: page.length === 4 ? String(page[3].id) : '' } };
      },
    };
    const { calls, user } = renderWithApp({ routes: [pages, ...familyRoutes(data)], hash: '#/families/swift' });
    await user.click(await screen.findByRole('button', { name: 'Load more messages' }));
    await user.click(screen.getByRole('button', { name: 'Move' }));
    const panel = panelOf('Move swift');
    await user.type(within(panel).getByLabelText('To'), 'swift-2');
    await user.type(within(panel).getByLabelText('Note (optional)'), 'back to swift-2');
    await user.click(within(panel).getByRole('button', { name: 'Review move' }));
    await user.click(await within(panel).findByRole('button', { name: 'Move' }));
    expect(await screen.findByText('swift moved from large-1 to swift-2 (acme/swift-2).')).toBeTruthy();
    release();

    // The old page would have put 104 to 102 after 106 and ended the list, so 105 never showed.
    const more = screen.getByRole('button', { name: 'Load more messages' }) as HTMLButtonElement;
    await waitFor(() => expect(more.disabled).toBe(false));
    expect(messages(document)).not.toContain(REVERTED_TEXT);
    await user.click(more);
    await waitFor(() => expect(messages(document)).toContain(MANUAL_TEXT));
    const ids = messages(document);
    expect(new Set(ids).size).toBe(ids.length);
    expect(calls.filter((c) => c.path === '/admin/v1/notices').map((c) => c.query.get('cursor'))).toEqual([null, '105', null, '106']);
  });

  it('reverts nothing when the family moved since the page read it', async () => {
    const data = familyData();
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: familyRoutes(data, writes), hash: '#/families/swift' });
    await openRevert(user);
    const panel = panelOf('Revert the last move of swift');
    expect(within(panel).getByText('swift goes back from large-1 to swift-2.')).toBeTruthy();
    // Meanwhile the catalog moves swift on to swift-4.
    data.moves.swift.unshift(move({ id: 4, from_model: 'large-1', to_model: 'swift-4', to_catalog: 'acme/swift-4', created_at: '2026-11-25T09:00:00Z' }));
    await user.type(within(panel).getByLabelText('Note (optional)'), 'go back');
    await user.click(within(panel).getByRole('button', { name: 'Revert' }));
    expect(await within(panel).findByText('This family moved since you opened this. Close this and open Revert again to see its last move.')).toBeTruthy();
    // Only the dry run the panel sent when it opened.
    expect(writes.map((w) => w.query.get('dry_run'))).toEqual(['true']);
    await waitFor(() => expect(moveTitles()).toContain('large-1 to swift-4'));
  });

  it('reverts nothing when the family moves between the panel reading it and the revert', async () => {
    const data = familyData();
    const writes: ApiRequest[] = [];
    const routes = familyRoutes(data, writes);
    const revert = routes.find((r) => r.method === 'POST' && String(r.path).endsWith('/revert$/'))!;
    // The catalog moves swift on to swift-4 after the panel read the moves, just before the revert lands.
    const racing: FixtureRoute = {
      ...revert,
      reply: (req, m) => {
        if (req.query.get('dry_run') !== 'true') {
          data.moves.swift.unshift(move({ id: 4, from_model: 'swift-3', to_model: 'swift-4', to_catalog: 'acme/swift-4', created_at: '2026-11-25T09:00:00Z' }));
        }
        return revert.reply(req, m);
      },
    };
    const { user } = renderWithApp({ routes: [racing, ...routes], hash: '#/families/swift' });
    await openRevert(user);
    const panel = panelOf('Revert the last move of swift');
    await user.type(within(panel).getByLabelText('Note (optional)'), 'go back');
    await user.click(within(panel).getByRole('button', { name: 'Revert' }));
    expect(await within(panel).findByText("family swift's last move to revert is move 4, not move 3; read its moves again")).toBeTruthy();
    expect(writes.filter((w) => w.query.get('dry_run') !== 'true').map((w) => w.body)).toEqual(['{"expected_move":3}']);
    expect(data.moves.swift.map((m) => [m.id, m.status])).toEqual([[4, 'moved'], [3, 'moved'], [2, 'reverted']]);
  });

  it('shows a waiting member and the skipped ones on the family page', async () => {
    const data = familyData();
    data.statuses.swift.skipped = ['acme/swift-2b'];
    renderWithApp({ routes: familyRoutes(data), hash: '#/families/swift' });
    expect(await screen.findByText('acme/swift-4 lacks tools, which large-1 has')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'acme/swift-4' }).getAttribute('href')).toBe('#/catalog/acme/swift-4');
    expect(screen.getByRole('link', { name: 'acme/swift-2b' }).getAttribute('href')).toBe('#/catalog/acme/swift-2b');
    expect(screen.getByText('The catalog never moves back to these by itself.')).toBeTruthy();
  });
});
