// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { api, ApiError, setTransport } from '../../api/client';
import type { ModelSpec, WriteResult } from '../../api/types';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { recent } from '../../shell/recent';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { duplicateText, renamedVendors } from './DuplicateModel';
import { fixtures as registry } from './fixtures';

const all = [...registry, ...capacity, ...catalog, ...spend];
const DUP = '/admin/v1/models/large-1/duplicate';
const dialog = () => screen.getByRole('dialog', { name: 'Duplicate large-1' });
const nameField = () => within(dialog()).getByLabelText('New name');
const confirm = () => within(dialog()).getByRole('button', { name: 'Duplicate' });

// duplicate picks Duplicate in the model page's More menu.
async function duplicate(user: UserEvent) {
  await user.click(await screen.findByRole('button', { name: /^More for model / }));
  await user.click(screen.getByRole('menuitem', { name: 'Duplicate' }));
}

// changeKey answers GET /admin/v1/me as a change key: the server asks it on whose behalf it writes.
const changeKey: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci-bot', kind: 'key', role: 'change' } }),
};

type Spec = { aliases?: string[]; route: { vendors: { vendor: string; vendor_model: string }[] }[] };

describe('the duplicate route in the demo', () => {
  const post = (from: string, body: unknown) => {
    setTransport(fixtureTransport(registry));
    return api.send<WriteResult>('POST', `/admin/v1/models/${from}/duplicate`, body);
  };

  it("copies the model's spec under the new name, keeps the vendors' ids and says so", async () => {
    const out = await post('small-1', { to: 'small-9' });
    expect(out.object.name).toBe('small-9');
    const spec = out.object.spec as unknown as Spec;
    expect(spec.aliases).toBeUndefined();
    expect(spec.route.map((t) => t.vendors.map((v) => `${v.vendor} ${v.vendor_model}`))).toEqual([['fake-b small-1-b'], ['fake-a fake-a/small-1']]);
    expect(out.warnings?.map((w) => w.message)).toEqual([
      'fake-b keeps vendor model small-1-b from small-1: give its id for small-9 as the vendor model',
      'fake-a keeps vendor model fake-a/small-1 from small-1: give its id for small-9 as the vendor model',
    ]);
    expect((await api.get<{ name: string }>('/admin/v1/objects/model/small-9')).name).toBe('small-9');
  });

  it('refuses as the server does', async () => {
    const refusal = (p: Promise<unknown>) => p.then(() => undefined, (e: ApiError) => `${e.status} ${e.message}`);
    await post('small-1', { to: 'small-8' });
    expect(await refusal(post('small-1', { to: 'small-8' }))).toBe('409 model small-8 already exists, at version 1; the write expected version 0');
    expect(await refusal(post('small-1', {}))).toBe("400 to is required: the new model's name");
    expect(await refusal(post('small-1', { to: 'small-1' }))).toBe('400 to must differ from small-1');
    expect(await refusal(post('nope-9', { to: 'x-1' }))).toBe('404 model nope-9 does not exist');
  });
});

describe('Duplicate on the model page', () => {
  it('copies the model under a new name and opens its page', async () => {
    const { calls, user } = await renderSettled({ routes: all, hash: '#/models/large-1' });
    await duplicate(user);
    expect(document.activeElement).toBe(nameField());
    expect(dialog().textContent).toContain('The new model gets the route, limits, prices and capabilities of large-1');
    await user.type(nameField(), 'large-2');
    await user.click(confirm());
    await waitFor(() => expect(location.hash).toBe('#/models/large-2'));
    expect(await screen.findByRole('heading', { level: 1, name: 'large-2' })).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByText(/^No model named large-2/)).toBeNull();
    // A page that said its object is not there is dropped from Recently viewed; this one never said it.
    await waitFor(() => expect(recent('demo', 'ana@example.com')[0]).toMatchObject({ href: '#/models/large-2', label: 'large-2' }));
    // The write ends with a toast, as every write does: one sentence, verb first, with the article.
    expect(document.querySelector('.toasts')?.textContent).toContain('Duplicated the model large-1 as large-2.');
    const sent = calls.find((c) => c.method === 'POST' && c.path === DUP)!;
    expect(JSON.parse(sent.body!)).toEqual({ to: 'large-2' });
    expect(sent.headers['X-Bobr-Reason']).toBeUndefined();
  });

  it('sends the note when one is given, and confirms on Enter', async () => {
    const { calls, user } = await renderSettled({ routes: all, hash: '#/models/large-1' });
    await duplicate(user);
    await user.type(nameField(), 'large-3');
    await user.type(within(dialog()).getByLabelText('Note (optional)'), 'a copy to try{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/models/large-3'));
    expect(calls.find((c) => c.method === 'POST' && c.path === DUP)!.headers['X-Bobr-Reason']).toBe('a copy to try');
  });

  it('asks a change key on whose behalf it copies the model, and sends it', async () => {
    const { calls, user } = await renderSettled({ routes: [changeKey, ...all], hash: '#/models/large-1' });
    await duplicate(user);
    await user.type(nameField(), 'large-behalf');
    await user.click(confirm());
    const sent = () => calls.filter((c) => c.method === 'POST' && c.path === DUP);
    expect(sent()).toHaveLength(0);
    const field = within(dialog()).getByLabelText('On behalf of');
    expect(document.activeElement).toBe(field);
    await user.type(field, 'OPS-142');
    await user.click(confirm());
    await waitFor(() => expect(location.hash).toBe('#/models/large-behalf'));
    expect(sent()[0].headers['X-Bobr-On-Behalf-Of']).toBe('OPS-142');
  });

  it('checks the name as it is typed', async () => {
    const { calls, user } = await renderSettled({ routes: all, hash: '#/models/large-1' });
    await duplicate(user);
    expect(confirm().hasAttribute('disabled')).toBe(true);
    await user.type(nameField(), 'Large 2');
    expect(within(dialog()).getByText('A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.')).toBeTruthy();
    expect(confirm().hasAttribute('disabled')).toBe(true);
    await user.clear(nameField());
    await user.type(nameField(), 'large-1');
    expect(within(dialog()).getByText('Pick a name other than large-1.')).toBeTruthy();
    await user.clear(nameField());
    await user.type(nameField(), 'small-1{Enter}');
    expect(within(dialog()).getByText('A model named small-1 already exists.')).toBeTruthy();
    expect(calls.some((c) => c.method === 'POST' && c.path === DUP)).toBe(false);
    await user.click(within(dialog()).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(location.hash).toBe('#/models/large-1');
  });

  it("shows the server's refusal and stays open", async () => {
    const taken = { method: 'POST', path: DUP, reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'model large-4 already exists, at version 1; the write expected version 0' } } }) };
    const { user } = await renderSettled({ routes: [taken, ...all], hash: '#/models/large-1' });
    await duplicate(user);
    await user.type(nameField(), 'large-4');
    await user.click(confirm());
    expect((await within(dialog()).findByRole('alert')).textContent).toBe('model large-4 already exists, at version 1; the write expected version 0');
    expect(location.hash).toBe('#/models/large-1');
    expect(confirm().hasAttribute('disabled')).toBe(false);
  });

  it("opens the copy's page when the registry cannot be read again, where Try again reads it", async () => {
    // The model list answers once; after the copy is made its reload fails.
    let failing = false;
    const list = registry.find((f) => f.method === 'GET' && f.path instanceof RegExp && f.path.test('/admin/v1/objects/model'))!;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/model',
      reply: (req) => (failing ? { status: 500, body: { error: { code: 'internal', message: 'the store is not answering' } } } : list.reply(req, req.path.match(list.path as RegExp))),
    };
    const dup = registry.find((f) => f.method === 'POST' && String(f.path).includes('duplicate'))!;
    const done: FixtureRoute = {
      ...dup,
      reply: async (req, m) => {
        const out = await dup.reply(req, m);
        failing = true;
        return out;
      },
    };
    const { user } = await renderSettled({ routes: [flaky, done, ...all], hash: '#/models/large-1' });
    await duplicate(user);
    await user.type(nameField(), 'large-5');
    await user.click(confirm());
    await waitFor(() => expect(location.hash).toBe('#/models/large-5'));
    expect(await screen.findByText('the store is not answering')).toBeTruthy();
    failing = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'large-5' })).toBeTruthy();
    expect(screen.queryByText(/^No model named large-5/)).toBeNull();
  });

  it('refuses a note that cannot travel with the write, and sends nothing', async () => {
    const { calls, user } = await renderSettled({ routes: all, hash: '#/models/large-1' });
    await duplicate(user);
    await user.type(nameField(), 'large-6');
    await user.click(within(dialog()).getByLabelText('Note (optional)'));
    await user.paste('x'.repeat(1001));
    await user.click(confirm());
    expect(within(dialog()).getByText(/1,000 bytes/)).toBeTruthy();
    expect(calls.some((c) => c.method === 'POST' && c.path === DUP)).toBe(false);
    expect(location.hash).toBe('#/models/large-1');
  });

  it('shows neither Duplicate nor Edit to a person who can only read, and Edit still opens the editor', async () => {
    const reader: FixtureRoute = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) };
    await renderSettled({ routes: [reader, ...all], hash: '#/models/large-1' });
    expect(screen.getByRole('heading', { level: 1, name: 'large-1' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^More for model / })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
  });

  it('keeps Edit beside the More menu, opening the editor and not the dialog', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/models/large-1' });
    await user.click(screen.getByRole('button', { name: 'Edit' }));
    expect(await screen.findByRole('dialog', { name: 'model large-1' })).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: 'Duplicate large-1' })).toBeNull();
  });
});

describe('the duplicate dialog on a model whose vendor ids are its own name', () => {
  it('names the vendors asked for the new name before Duplicate is pressed, and the copy asks them for it', async () => {
    // small-7 as bobr model add writes it: fake-a and fake-b know it by its own name, fake-c by another.
    setTransport(fixtureTransport(registry));
    await api.send('PUT', '/admin/v1/objects/model/small-7', { spec: { types: ['chat'], route: [
      { vendors: [{ vendor: 'fake-a', vendor_model: 'small-7' }, { vendor: 'fake-b', vendor_model: 'small-7' }] },
      { vendors: [{ vendor: 'fake-c', vendor_model: 'c-small-7' }] },
    ] } });
    const { calls, user } = await renderSettled({ routes: all, hash: '#/models/small-7' });
    await duplicate(user);
    const box = () => screen.getByRole('dialog', { name: 'Duplicate small-7' });
    expect(box().querySelector('.dlg-text')!.textContent).toBe('The new model gets the route, limits, prices and capabilities of small-7. fake-a and ' +
      "fake-b are asked for its new name in place of small-7, and the other vendors for the same ids: change them on the new model's page if a " +
      'vendor calls it something else. Aliases are not copied.');
    await user.type(within(box()).getByLabelText('New name'), 'small-70');
    expect(box().querySelector('.dlg-text')!.textContent).toContain('fake-a and fake-b are asked for small-70, its new name, in place of small-7');
    // The models and the vendors are names: the text face, and nothing of the sentence or the title in the code font.
    expect([...box().querySelectorAll('.dlg-text .nm')].map((e) => e.textContent)).toEqual(['small-7', 'fake-a', 'fake-b', 'small-70', 'small-7']);
    expect(box().querySelector('.dlg-text .mono, h2 .mono, h3 .mono')).toBeNull();
    expect(within(box()).getByRole('heading', { name: 'Duplicate small-7' }).querySelector('.mono, code')).toBeNull();
    await user.click(within(box()).getByRole('button', { name: 'Duplicate' }));
    await waitFor(() => expect(location.hash).toBe('#/models/small-70'));
    const sent = calls.find((c) => c.method === 'POST' && c.path === '/admin/v1/models/small-7/duplicate');
    expect(sent).toBeTruthy();
    const copy = await api.get<{ spec: Spec }>('/admin/v1/objects/model/small-70');
    expect(copy.spec.route.map((t) => t.vendors.map((v) => `${v.vendor} ${v.vendor_model}`))).toEqual([['fake-a small-70', 'fake-b small-70'], ['fake-c c-small-7']]);
  });
});

describe('the duplicate dialog says which vendor ids change', () => {
  const spec = (ids: [string, string][][]) => ({ route: ids.map((t) => ({ vendors: t.map(([vendor, vendor_model]) => ({ vendor, vendor_model })) })) }) as ModelSpec;

  it("lists the vendors whose id is the model's own name, once each, in route order", () => {
    expect(renamedVendors(spec([[['fake-a', 'small-1'], ['fake-b', 'b-small-1']], [['fake-c', 'small-1'], ['fake-a', 'small-1']]]), 'small-1'))
      .toEqual(['fake-a', 'fake-c']);
    expect(renamedVendors(spec([[['fake-b', 'small-1-b']]]), 'small-1')).toEqual([]);
  });

  it('says it in words', () => {
    expect(duplicateText('small-1', 'large-2', [], 2)).toBe(
      'The new model gets the route, limits, prices and capabilities of `small-1`, and asks each vendor for the same model ids: change them on its page. Aliases are not copied.');
    expect(duplicateText('small-1', 'large-2', ['fake-a'], 1)).toBe(
      'The new model gets the route, limits, prices and capabilities of `small-1`. `fake-a` is asked for `large-2`, its new name, in place of `small-1`: change it on the new model\'s page if the vendor calls it something else. Aliases are not copied.');
    expect(duplicateText('small-1', '', ['fake-a', 'fake-c'], 3)).toBe(
      'The new model gets the route, limits, prices and capabilities of `small-1`. `fake-a` and `fake-c` are asked for its new name in place of `small-1`, and the other vendors for the same ids: change them on the new model\'s page if a vendor calls it something else. Aliases are not copied.');
  });
});
