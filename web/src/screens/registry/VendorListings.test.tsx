// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { vendorModelRoutes } from '../inbox/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as registry, storedModels } from './fixtures';
import { addedText } from './VendorListings';

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
// routes starts each test with a vendor list of its own, so an add in one test is not seen by the next.
const routes = () => [...vendorModelRoutes(), ...registry, ...capacity, ...catalog, ...spend];
const table = () => screen.getByRole('table', { name: 'Models fake-a lists' });
const pick = (id: string) => within(table()).getByRole('checkbox', { name: `Select ${id}` });
const posts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/upstream/vendors/fake-a/models');
// An add writes the models into the registry the tests share: each test deletes the ones it made, so the next one
// starts from the seeded models.
const seeded = new Set(storedModels().map((m) => m.name));
afterEach(async () => {
  const send = fixtureTransport(registry);
  for (const { name } of storedModels().filter((m) => !seeded.has(m.name))) {
    await send({ method: 'DELETE', path: `/admin/v1/objects/model/${encodeURIComponent(name)}`, query: new URLSearchParams(), headers: {} });
  }
});

describe('models a vendor lists', () => {
  it("says why bobr does not list a vendor's models", async () => {
    const why = "this vendor's adapter cannot list models; set catalog.list to a lister it serves, such as openai, to list it";
    const notListed: FixtureRoute = {
      method: 'GET', path: '/admin/v1/upstream/vendors/fake-a/models',
      reply: () => ({ body: { vendor: 'fake-a', listed_at: null, models: [], not_listed: why } }),
    };
    renderWithApp({ hash: '#/vendors/fake-a', routes: [notListed, ...routes()] });
    // The server's reason names catalog.list; the app names the field a person sets: Lister, under Catalog.
    expect(await screen.findByText(
      "This vendor's adapter cannot list its models. To list them, set Lister under Catalog in its settings to an adapter it serves, such as openai.",
    )).toBeTruthy();
    expect(screen.queryByText('bobr has not read a model list from this vendor yet.')).toBeNull();
  });

  it('says what Add made', () => {
    expect(addedText({ created: [{ name: 'fake-a-nimbus-2', vendor_model: 'fake-a/nimbus-2', price_confirmed: true }], changes: [] }))
      .toBe('Added the model fake-a-nimbus-2. Nothing uses it yet.');
    expect(addedText({ created: [{ name: 'a', vendor_model: 'a', price_confirmed: false }], changes: [] }))
      .toBe('Added the model a. Nothing uses it yet. Its price is not confirmed.');
    expect(addedText({
      created: [{ name: 'a', vendor_model: 'a', price_confirmed: true }, { name: 'b', vendor_model: 'b', price_confirmed: false }], changes: [],
    })).toBe('Added 2 models: a, b. Nothing uses them yet. One has a price that is not confirmed.');
    expect(addedText({
      created: [{ name: 'a', vendor_model: 'a', price_confirmed: false }, { name: 'b', vendor_model: 'b', price_confirmed: false }], changes: [],
    })).toBe('Added 2 models: a, b. Nothing uses them yet. 2 have a price that is not confirmed.');
  });

  it('reviews, then adds the picked ids in one write', async () => {
    const { user, calls } = renderWithApp({ hash: '#/vendors/fake-a', routes: routes() });
    await screen.findByRole('table', { name: 'Models fake-a lists' });
    await user.click(pick('fake-a/nimbus-2'));
    await user.click(pick('fake-a/small-3'));
    await user.click(screen.getByRole('button', { name: 'Add 2 to project' }));
    const dialog = screen.getByRole('dialog', { name: 'Add 2 models from fake-a' });
    await user.type(within(dialog).getByLabelText('Name for fake-a/nimbus-2'), 'nimbus-2');
    await user.selectOptions(within(dialog).getByLabelText('Copy fake-a/small-3 from'), 'small-1');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect(await within(dialog).findByText('fake-a-small-3')).toBeTruthy();
    expect(within(dialog).getByText('nimbus-2')).toBeTruthy();
    expect(within(dialog).getAllByText('Price not confirmed')).toHaveLength(1);
    expect(posts(calls)).toHaveLength(1);
    await user.click(within(dialog).getByRole('button', { name: 'Add 2 models' }));
    await waitFor(() => expect(posts(calls)).toHaveLength(2));
    const [dry, real] = posts(calls);
    expect(dry.query.get('dry_run')).toBe('true');
    expect(real.query.get('dry_run')).toBeNull();
    expect(JSON.parse(real.body!)).toEqual({ models: [{ id: 'fake-a/nimbus-2', name: 'nimbus-2' }, { id: 'fake-a/small-3', from: 'small-1' }] });
    expect(real.headers['X-Bobr-Reason']).toBeUndefined();
    // Two models are one change set, as the server writes them: one entry in history, undone together.
    expect(await screen.findByText(
      'Added 2 models: nimbus-2, fake-a-small-3. Nothing uses them yet. One has a price that is not confirmed. One entry in history.',
    )).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Undo all 2' })).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    const row = (await within(table()).findByRole('link', { name: 'nimbus-2' })).closest('tr') as HTMLElement;
    expect(within(row).getByText('In use')).toBeTruthy();
    expect(within(table()).queryAllByRole('checkbox', { checked: true })).toHaveLength(0);
  });

  it('offers one undo for models added together', async () => {
    const set = { id: 41, project: 'demo', title: 'Add 2 models from fake-a', note: '', actor: 'bo@example.com', actor_kind: 'user', size: 2,
      created_at: new Date().toISOString() };
    const created = [{ name: 'nimbus-2', vendor_model: 'fake-a/nimbus-2', price_confirmed: true },
      { name: 'fake-a-small-3', vendor_model: 'fake-a/small-3', price_confirmed: true }];
    const change = (id: number, name: string) => ({ id, project: 'demo', kind: 'model', name, version: 1, before: null, after: {},
      reason: 'add 2 models from fake-a', actor: 'bo@example.com', actor_kind: 'user', change_set: 41, created_at: new Date().toISOString() });
    const asSet: FixtureRoute = {
      method: 'POST', path: '/admin/v1/upstream/vendors/fake-a/models',
      reply: (req) => ({ body: req.query.get('dry_run') === 'true'
        ? { created, change_set: { ...set, id: 0 }, changes: [] }
        : { created, change_set: set, changes: [change(501, 'nimbus-2'), change(502, 'fake-a-small-3')] } }),
    };
    const { user } = renderWithApp({ hash: '#/vendors/fake-a', routes: [asSet, ...routes()] });
    await screen.findByRole('table', { name: 'Models fake-a lists' });
    await user.click(pick('fake-a/nimbus-2'));
    await user.click(pick('fake-a/small-3'));
    await user.click(screen.getByRole('button', { name: 'Add 2 to project' }));
    const dialog = screen.getByRole('dialog', { name: 'Add 2 models from fake-a' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Add 2 models' }));
    const status = await screen.findByRole('status');
    expect(status.textContent).toContain('Added 2 models: nimbus-2, fake-a-small-3. Nothing uses them yet.');
    expect(status.textContent).toContain('One entry in history.');
    expect(within(status).getByRole('button', { name: 'Undo all 2' })).toBeTruthy();
  });

  it('sends the note with the write, and goes back to the form from the review', async () => {
    const { user, calls } = renderWithApp({ hash: '#/vendors/fake-a', routes: routes() });
    await screen.findByRole('table', { name: 'Models fake-a lists' });
    await user.click(pick('fake-a/nimbus-2'));
    await user.click(screen.getByRole('button', { name: 'Add 1 to project' }));
    const dialog = screen.getByRole('dialog', { name: 'Add fake-a/nimbus-2 from fake-a' });
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'try it on support');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect(await within(dialog).findByText('fake-a-nimbus-2')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Back' }));
    expect((within(dialog).getByLabelText('Note (optional)') as HTMLInputElement).value).toBe('try it on support');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Add model' }));
    expect(await screen.findByText('Added the model fake-a-nimbus-2. Nothing uses it yet.')).toBeTruthy();
    const real = posts(calls).at(-1)!;
    expect(real.query.get('dry_run')).toBeNull();
    expect(real.headers['X-Bobr-Reason']).toBe('try it on support');
  });

  it('leaves out picked ids that a model already sends', async () => {
    const { user } = renderWithApp({ hash: '#/vendors/fake-a', routes: routes() });
    await screen.findByRole('table', { name: 'Models fake-a lists' });
    await user.click(pick('fake-a/small-1'));
    expect(screen.queryByRole('button', { name: /^Add \d+ to project$/ })).toBeNull();
    await user.click(pick('fake-a/nimbus-2'));
    expect(screen.getByRole('button', { name: 'Add 1 to project' })).toBeTruthy();
    expect(screen.getByText('1 picked is already in the project or gone: Add leaves it out.')).toBeTruthy();
  });

  it("shows the server's refusal in the dialog", async () => {
    const { user } = renderWithApp({ hash: '#/vendors/fake-a', routes: routes() });
    await screen.findByRole('table', { name: 'Models fake-a lists' });
    await user.click(pick('fake-a/nimbus-2'));
    await user.click(screen.getByRole('button', { name: 'Add 1 to project' }));
    const dialog = screen.getByRole('dialog', { name: 'Add fake-a/nimbus-2 from fake-a' });
    await user.type(within(dialog).getByLabelText('Name for fake-a/nimbus-2'), 'large-1');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('a model or a family is named large-1: pick another name');
    expect(within(dialog).getByRole('button', { name: 'Review changes' })).toBeTruthy();
  });

  it('offers to copy only the models that route to this vendor, and reads the registry again after Add', async () => {
    const { user, calls } = renderWithApp({ hash: '#/vendors/fake-a', routes: routes() });
    await screen.findByRole('table', { name: 'Models fake-a lists' });
    await user.click(pick('fake-a/nimbus-2'));
    await user.click(screen.getByRole('button', { name: 'Add 1 to project' }));
    const dialog = screen.getByRole('dialog', { name: 'Add fake-a/nimbus-2 from fake-a' });
    const options = within(within(dialog).getByLabelText('Copy fake-a/nimbus-2 from')).getAllByRole('option').map((o) => o.textContent);
    // included-1 routes only to fake-c: a copy of it would have no entry at fake-a.
    expect(options).toEqual(['Nothing: build it from the catalog', 'embed-1', 'large-1', 'mid-1', 'small-1', 'small-2']);
    const modelReads = () => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/model').length;
    const before = modelReads();
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Add model' }));
    await screen.findByText('Added the model fake-a-nimbus-2. Nothing uses it yet.');
    await waitFor(() => expect(modelReads()).toBeGreaterThan(before));
  });

  it("starts another vendor's page with its own ids, nothing picked and nothing said", async () => {
    const { user } = renderWithApp({ hash: '#/vendors/fake-a', routes: routes() });
    await screen.findByRole('table', { name: 'Models fake-a lists' });
    await user.click(pick('fake-a/nimbus-2'));
    expect(screen.getByRole('button', { name: 'Add 1 to project' })).toBeTruthy();
    window.location.hash = '#/vendors/fake-b';
    const b = await screen.findByRole('table', { name: 'Models fake-b lists' });
    expect(within(b).getAllByRole('row').slice(1).map((r) => r.textContent?.split('In this project')[0]))
      .toEqual(['embed-2', 'large-1-b', 'mid-1-b', 'small-1-1214', 'small-1-b', 'small-2-b']);
    expect(within(b).queryAllByRole('checkbox', { checked: true })).toHaveLength(0);
    expect(screen.queryByRole('button', { name: /to project$/ })).toBeNull();
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('has no checkboxes and no Add for a reader', async () => {
    renderWithApp({ hash: '#/vendors/fake-a', routes: [signedInAs('read'), ...routes()] });
    await screen.findByRole('table', { name: 'Models fake-a lists' });
    expect(within(table()).queryAllByRole('checkbox')).toHaveLength(0);
    expect(screen.queryByRole('button', { name: /to project$/ })).toBeNull();
  });
});
