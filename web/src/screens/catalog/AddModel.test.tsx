// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { recent } from '../../shell/recent';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as registry } from '../registry/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { tiersOf } from './AddModel';
import { fixtures as catalog, listingsAt } from './fixtures';

const all = [...catalog, ...registry, ...capacity, ...spend];
const IMPORT = /^\/admin\/v1\/catalog\/models\/[^/]+\/[^/]+\/import$/;
const imports = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && IMPORT.test(c.path));
const sentBody = (c: ApiRequest) => JSON.parse(c.body ?? '{}') as { name: string; tiers: string[][] };

// The card "In this project", and the kit's empty states in it as [title, sentence, the names of its next steps].
const inProject = () => screen.getByRole('heading', { name: 'In this project' }).closest('.card') as HTMLElement;
const empties = () => [...inProject().querySelectorAll('.empty')].map((e) => [
  e.querySelector('.empty-t')?.textContent, e.querySelector('.empty-b')?.textContent,
  [...e.querySelectorAll('.empty-a :is(a, button)')].map((a) => a.textContent).join(', '),
]);
const NOT_IN = ['Not in this project', "The project's models that are acme/swift-4 are listed here.", 'Add it to the project'];
const noVendor = (id: string, first = true) => [
  `No vendor of this project lists ${id}`,
  `${first ? "None of this project's models is this identity. " : ''}Add to project needs a vendor of this project that lists it.`,
  'Open Vendors',
];

async function open(hash: string, routes: FixtureRoute[] = all) {
  const app = await renderSettled({ routes, hash });
  await app.user.click(screen.getByRole('button', { name: 'Add to project' }));
  const id = hash.replace('#/catalog/', '');
  return { ...app, dialog: screen.getByRole('dialog', { name: `Add ${id} to the project` }) };
}

describe('add a catalog model to the project', () => {
  it('adds it with no note and opens its page, routed to the vendor', async () => {
    const { calls, user, dialog } = await open('#/catalog/acme/swift-4');
    expect((within(dialog).getByLabelText('Name') as HTMLInputElement).value).toBe('swift-4');
    expect(within(dialog).getByText('fake-a/swift-4')).toBeTruthy();
    expect((within(dialog).getByRole('combobox', { name: 'Use of fake-a' }) as HTMLSelectElement).value).toBe('first');
    await user.click(within(dialog).getByRole('button', { name: 'Add model' }));
    await waitFor(() => expect(window.location.hash).toBe('#/models/swift-4'));
    // The toast is said on the model's page, after the address changed.
    expect(await screen.findByText('Added the model swift-4.')).toBeTruthy();
    const [sent] = imports(calls);
    expect(sent.path).toBe('/admin/v1/catalog/models/acme/swift-4/import');
    expect(sentBody(sent)).toEqual({ name: 'swift-4', tiers: [['fake-a']] });
    expect(sent.headers['X-Bobr-Reason']).toBeUndefined();
    expect(screen.queryByRole('dialog')).toBeNull();
    const table = await screen.findByRole('table', { name: 'Load now' });
    const rows = within(table).getAllByRole('row').slice(1).map((r) => r.textContent ?? '');
    expect(rows).toHaveLength(1);
    expect(rows[0]).toMatch(/fake-a.*Tier 0/); // the model page names a tier by its number
    // The Models screen reads its lists when it opens, after the import answered: the page never said there is no
    // such model, so it is kept as viewed.
    expect(screen.queryByText('No model named swift-4')).toBeNull();
    await waitFor(() => expect(recent('demo', 'ana@example.com')[0]).toMatchObject({ href: '#/models/swift-4', label: 'swift-4' }));
  });

  it('is the one filled button of the page, in the header', async () => {
    await renderSettled({ routes: all, hash: '#/catalog/acme/swift-3' });
    const button = screen.getByRole('button', { name: 'Add to project' });
    expect(button.closest('header')).toBeTruthy();
    expect(button.className).toBe('btn pri sm');
    // It makes a model, so it has the plus every create button has (New operation, New vendor, Add a model).
    expect(button.querySelector('svg')).toBeTruthy();
    expect(screen.getByRole('main').querySelectorAll('.btn.pri')).toHaveLength(1);
  });

  it('is a sheet with three sections and one filled button', async () => {
    const { dialog } = await open('#/catalog/acme/swift-3');
    expect(dialog.classList.contains('sht')).toBe(true);
    expect(within(dialog).getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['Model', 'Route', 'Note']);
    expect(dialog.querySelectorAll('.btn.pri')).toHaveLength(1);
    expect(within(dialog).getByRole('group', { name: 'Vendors' })).toBeTruthy();
  });

  it('waits for a name before the filled button can be pressed', async () => {
    const { user, dialog } = await open('#/catalog/acme/swift-4');
    const add = within(dialog).getByRole('button', { name: 'Add model' }) as HTMLButtonElement;
    expect(add.disabled).toBe(false);
    await user.clear(within(dialog).getByLabelText('Name'));
    expect(add.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText('Name'), 'swift-4b');
    expect(add.disabled).toBe(false);
  });

  it('stays open while the request runs: Cancel, the chevron and Escape do nothing', async () => {
    let answer!: () => void;
    const slow: FixtureRoute = {
      method: 'POST', path: IMPORT,
      reply: () => new Promise((done) => { answer = () => done({ status: 400, body: { error: { code: 'invalid', message: 'not now' } } }); }),
    };
    const { user, dialog } = await open('#/catalog/acme/swift-4', [slow, ...all]);
    await user.click(within(dialog).getByRole('button', { name: 'Add model' }));
    await waitFor(() => expect(dialog.getAttribute('aria-busy')).toBe('true'));
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    await user.keyboard('{Escape}');
    expect(screen.getByRole('dialog', { name: 'Add acme/swift-4 to the project' })).toBeTruthy();
    answer();
    expect((await within(dialog).findByRole('alert')).textContent).toBe('not now');
    // Once it answered, Cancel closes the sheet again.
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('puts the fallbacks in the second tier, leaves out a vendor not used and sends the note', async () => {
    const { calls, user, dialog } = await open('#/catalog/acme/swift-3');
    const use = (vendor: string) => within(dialog).getByRole('combobox', { name: `Use of ${vendor}` }) as HTMLSelectElement;
    expect([use('fake-a').value, use('fake-b').value, use('fake-c').value]).toEqual(['first', 'fallback', 'fallback']);
    await user.selectOptions(use('fake-c'), 'Not used');
    await user.clear(within(dialog).getByLabelText('Name'));
    await user.type(within(dialog).getByLabelText('Name'), 'large-2');
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'a second route');
    await user.click(within(dialog).getByRole('button', { name: 'Add model' }));
    await waitFor(() => expect(window.location.hash).toBe('#/models/large-2'));
    const [sent] = imports(calls);
    expect(sentBody(sent)).toEqual({ name: 'large-2', tiers: [['fake-a'], ['fake-b']] });
    expect(sent.headers['X-Bobr-Reason']).toBe('a second route');
  });

  it('says so for a taken name, and keeps the dialog open', async () => {
    const { user, dialog } = await open('#/catalog/acme/swift-3');
    await user.clear(within(dialog).getByLabelText('Name'));
    await user.type(within(dialog).getByLabelText('Name'), 'large-1');
    await user.click(within(dialog).getByRole('button', { name: 'Add model' }));
    expect(await within(dialog).findByText('A model named large-1 already exists. Choose another name.')).toBeTruthy();
    expect(within(dialog).getByLabelText('Name').getAttribute('aria-invalid')).toBe('true');
    expect(window.location.hash).toBe('#/catalog/acme/swift-3');
  });

  it('says so for a name a family has', async () => {
    const family: FixtureRoute = {
      method: 'POST', path: IMPORT,
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'a family is named swift-4; a model and a family may not share a name' } } }),
    };
    const { user, dialog } = await open('#/catalog/acme/swift-4', [family, ...all]);
    await user.click(within(dialog).getByRole('button', { name: 'Add model' }));
    expect(await within(dialog).findByText('A family named swift-4 already exists. Choose another name.')).toBeTruthy();
  });

  it("says when the name is another model's former name", async () => {
    const former: FixtureRoute = {
      method: 'POST', path: IMPORT,
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'model small-0 is a former name of model small-1, and calls to it run there; pick another name' } } }),
    };
    const { user, dialog } = await open('#/catalog/acme/swift-4', [former, ...all]);
    await user.clear(within(dialog).getByLabelText('Name'));
    await user.type(within(dialog).getByLabelText('Name'), 'small-0');
    await user.click(within(dialog).getByRole('button', { name: 'Add model' }));
    expect(await within(dialog).findByText('Model small-0 is a former name of model small-1, and calls to it run there. Choose another name.')).toBeTruthy();
  });

  it('says a model has a taken name that holds the word family', async () => {
    const taken: FixtureRoute = {
      method: 'POST', path: IMPORT,
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'model family-1 exists; import makes a new model: pick another name' } } }),
    };
    const { user, dialog } = await open('#/catalog/acme/swift-4', [taken, ...all]);
    await user.clear(within(dialog).getByLabelText('Name'));
    await user.type(within(dialog).getByLabelText('Name'), 'family-1');
    await user.click(within(dialog).getByRole('button', { name: 'Add model' }));
    expect(await within(dialog).findByText('A model named family-1 already exists. Choose another name.')).toBeTruthy();
  });

  it("shows another refusal's message above the buttons", async () => {
    const refuse: FixtureRoute = {
      method: 'POST', path: IMPORT,
      reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'vendor fake-a has no current listing of acme/swift-4' } } }),
    };
    const { user, dialog } = await open('#/catalog/acme/swift-4', [refuse, ...all]);
    await user.click(within(dialog).getByRole('button', { name: 'Add model' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('vendor fake-a has no current listing of acme/swift-4');
    expect(window.location.hash).toBe('#/catalog/acme/swift-4');
  });

  it('says so when bobr does not answer, without claiming nothing changed', async () => {
    const lost: FixtureRoute = { method: 'POST', path: IMPORT, reply: () => Promise.reject(new TypeError('Failed to fetch')) };
    const { user, dialog } = await open('#/catalog/acme/swift-4', [lost, ...all]);
    await user.click(within(dialog).getByRole('button', { name: 'Add model' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('bobr did not answer. Try again.');
    expect((within(dialog).getByRole('button', { name: 'Add model' }) as HTMLButtonElement).getAttribute('aria-disabled')).not.toBe('true');
  });

  it('checks the name, the first choice and the note before it sends', async () => {
    const { calls, user, dialog } = await open('#/catalog/acme/swift-3');
    await user.clear(within(dialog).getByLabelText('Name'));
    await user.type(within(dialog).getByLabelText('Name'), 'Large 2');
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Use of fake-a' }), 'Fallback');
    await user.click(within(dialog).getByLabelText('Note (optional)'));
    await user.paste('x'.repeat(1001));
    await user.click(within(dialog).getByRole('button', { name: 'Add model' }));
    expect(within(dialog).getByText('Use 1 to 128 lowercase letters, digits, dots, dashes or underscores, starting with a letter or digit.')).toBeTruthy();
    expect(within(dialog).getByText('Pick at least one vendor as first choice.')).toBeTruthy();
    expect(within(dialog).getByText(/^Too long: a request header holds at most 1,000 bytes/)).toBeTruthy();
    expect(imports(calls)).toHaveLength(0);
  });

  it('shows a vendor that lists the model at two ids once, and names it once in the route', async () => {
    const at = listingsAt(Date.now());
    const alias = { ...at.find((l) => l.vendor_model === 'fake-a/swift-4')!, vendor_model: 'fake-a/swift-4-latest' };
    const two: FixtureRoute = { method: 'GET', path: '/admin/v1/catalog/listings', reply: () => ({ body: { listings: [alias, ...at] } }) };
    const { calls, user, dialog } = await open('#/catalog/acme/swift-4', [two, ...all]);
    expect(within(dialog).getAllByRole('combobox')).toHaveLength(1);
    expect(within(dialog).getByText('fake-a/swift-4, fake-a/swift-4-latest')).toBeTruthy();
    await user.clear(within(dialog).getByLabelText('Name'));
    await user.type(within(dialog).getByLabelText('Name'), 'swift-4-alias');
    await user.click(within(dialog).getByRole('button', { name: 'Add model' }));
    await waitFor(() => expect(window.location.hash).toBe('#/models/swift-4-alias'));
    expect(sentBody(imports(calls)[0])).toEqual({ name: 'swift-4-alias', tiers: [['fake-a']] });
  });

  it('cannot add a model no project vendor lists', async () => {
    await renderSettled({ routes: all, hash: '#/catalog/acme/swift-1' });
    expect((screen.getByRole('button', { name: 'Add to project' }) as HTMLButtonElement).disabled).toBe(true);
    // One empty state says both: it is no model of the project, and what adding it waits for.
    expect(empties()).toEqual([noVendor('acme/swift-1')]);
    expect(within(inProject()).getByRole('link', { name: 'Open Vendors' }).getAttribute('href')).toBe('#/vendors');
    expect(inProject().querySelector('.empty')!.className).toBe('empty sm');
    expect(inProject().querySelector('p:not(.empty-t)')).toBeNull();
    expect(screen.queryByText(/bobr model import/)).toBeNull();
  });

  it('says an identity that is no model of the project in an empty state that offers to add it', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/catalog/acme/swift-4' });
    expect(empties()).toEqual([NOT_IN]);
    expect(inProject().querySelector('.empty')!.className).toBe('empty sm');
    expect(inProject().querySelector('p:not(.empty-t)')).toBeNull();
    // The card's button is the header's step again under its own name, and not a second filled button.
    const add = within(inProject()).getByRole('button', { name: 'Add it to the project' });
    expect(add.className).toBe('btn out sm');
    expect(screen.getAllByRole('button', { name: 'Add to project' })).toHaveLength(1);
    expect(screen.getByRole('main').querySelectorAll('.btn.pri')).toHaveLength(1);
    await user.click(add);
    expect(screen.getByRole('dialog', { name: 'Add acme/swift-4 to the project' })).toBeTruthy();
  });

  it('says that no vendor lists it under the models that are it, when there are some', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/catalog/listings', reply: () => ({ body: { listings: [] } }) };
    await renderSettled({ routes: [none, ...all], hash: '#/catalog/acme/swift-3' });
    expect(within(inProject()).getByRole('link', { name: 'large-1' })).toBeTruthy();
    expect(empties()).toEqual([noVendor('acme/swift-3', false)]);
  });

  // The project's vendors as the registry fixtures answer them, less fake-a: a deleted vendor's listings stay
  // on the server.
  const withoutA: FixtureRoute = {
    method: 'GET', path: '/admin/v1/objects/vendor',
    reply: async (req) => {
      const list = registry.find((r) => r.method === 'GET' && r.path instanceof RegExp && r.path.test(req.path))!;
      const out = await list.reply(req, req.path.match(list.path));
      return { body: (out.body as { name: string }[]).filter((o) => o.name !== 'fake-a') };
    },
  };

  it('does not offer a vendor the project no longer has', async () => {
    const { dialog } = await open('#/catalog/acme/swift-3', [withoutA, ...all]);
    expect(within(dialog).getAllByRole('combobox').map((c) => c.getAttribute('aria-label'))).toEqual(['Use of fake-b', 'Use of fake-c']);
    expect((within(dialog).getByRole('combobox', { name: 'Use of fake-b' }) as HTMLSelectElement).value).toBe('first');
  });

  it('cannot add a model only a deleted vendor lists', async () => {
    await renderSettled({ routes: [withoutA, ...all], hash: '#/catalog/acme/swift-4' });
    expect((screen.getByRole('button', { name: 'Add to project' }) as HTMLButtonElement).disabled).toBe(true);
    expect(empties()).toEqual([noVendor('acme/swift-4')]);
  });

  it("says so when the vendors' lists cannot be read", async () => {
    const down: FixtureRoute = {
      method: 'GET', path: '/admin/v1/catalog/listings', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'down' } } }),
    };
    await renderSettled({ routes: [down, ...all], hash: '#/catalog/acme/swift-4' });
    expect((screen.getByRole('button', { name: 'Add to project' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText("The vendors' lists could not be read. Reload the page to try again.")).toBeTruthy();
    // Nothing can be added while they cannot be read, so the empty state offers no step.
    expect(empties()).toEqual([[NOT_IN[0], NOT_IN[1], '']]);
  });

  it('does not offer a listing the vendor has dropped', async () => {
    // fake-a's only id for acme/swift-2 is gone since yesterday.
    await renderSettled({ routes: all, hash: '#/catalog/acme/swift-2' });
    expect((screen.getByRole('button', { name: 'Add to project' }) as HTMLButtonElement).disabled).toBe(true);
    expect(empties()).toEqual([noVendor('acme/swift-2')]);
  });

  it('sends nothing on Cancel and stays on the page', async () => {
    const { calls, user, dialog } = await open('#/catalog/acme/swift-4');
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'not now');
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(imports(calls)).toHaveLength(0);
    expect(window.location.hash).toBe('#/catalog/acme/swift-4');
    expect((screen.getByRole('button', { name: 'Add to project' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('lists the models that are it next to the button', async () => {
    await renderSettled({ routes: all, hash: '#/catalog/acme/swift-3' });
    expect(screen.getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
    expect((screen.getByRole('button', { name: 'Add to project' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('shows no button to a reader, and does not read the listings', async () => {
    const me: FixtureRoute = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) };
    const { calls } = await renderSettled({ routes: [me, ...all], hash: '#/catalog/acme/swift-4' });
    // A reader cannot add it, so their empty state has the title and the sentence and no step.
    expect(empties()).toEqual([[NOT_IN[0], NOT_IN[1], '']]);
    expect(screen.queryByRole('button', { name: 'Add to project' })).toBeNull();
    expect(calls.some((c) => c.path === '/admin/v1/catalog/listings')).toBe(false);
  });

  it('turns choices into tiers', () => {
    expect(tiersOf({ 'fake-a': 'first', 'fake-b': 'fallback', 'fake-c': 'none' }, ['fake-a', 'fake-b', 'fake-c'])).toEqual([['fake-a'], ['fake-b']]);
    expect(tiersOf({ 'fake-a': 'first', 'fake-b': 'first' }, ['fake-a', 'fake-b'])).toEqual([['fake-a', 'fake-b']]);
    expect(tiersOf({ 'fake-c': 'fallback', 'fake-a': 'first', 'fake-b': 'fallback' }, ['fake-a', 'fake-b', 'fake-c'])).toEqual([['fake-a'], ['fake-b', 'fake-c']]);
  });
});
