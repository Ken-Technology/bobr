// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { recent } from '../../shell/recent';
import { renderWithApp } from '../../test/render';
import { ADAPTERS, PRESETS } from './fixtures';
import { buildSpec, presetCard, type PresetForm } from './VendorPreset';

const obj = (name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind: 'vendor', name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

const VENDORS = [obj('fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' })];

const admin: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' } }),
};

// routes answer the registry's lists (vendors only), the presets and adapters, and record each vendor write. The
// vendor list follows the writes, as the server's does: a vendor that was created is in the next read of it. first
// are routes asked before these.
function routes(writes: ApiRequest[], vendors = VENDORS, put?: FixtureRoute['reply'], first: FixtureRoute[] = []): FixtureRoute[] {
  const stored = [...vendors];
  return [
    ...first,
    admin,
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z]+)$/, reply: (_req, m) => ({ body: m![1] === 'vendor' ? [...stored] : [] }) },
    { method: 'GET', path: '/admin/v1/presets', reply: () => ({ body: PRESETS }) },
    { method: 'GET', path: '/admin/v1/adapters', reply: () => ({ body: ADAPTERS }) },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/vendor\/([^/]+)$/,
      reply: (req, m) => {
        writes.push(req);
        if (put) return put(req, m);
        const body = JSON.parse(req.body!);
        if (req.query.get('dry_run') !== 'true') stored.push(obj(m![1], body.spec));
        return {
          body: {
            object: obj(m![1], body.spec),
            change: {
              id: req.query.get('dry_run') === 'true' ? 0 : 99, project: 'demo', kind: 'vendor', name: m![1], version: 1, before: null, after: body.spec,
              reason: req.headers['X-Bobr-Reason'], actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
  ];
}

// sheet is the New vendor sheet while it shows the presets or a preset's fields. The plain vendor form is a dialog
// of the same name, one after the other: tests tell them apart by what they hold.
const sheet = () => screen.findByRole('dialog', { name: 'New vendor' });

// open renders the Vendors screen as an admin, presses "New vendor" and then the card of preset (the first preset
// when none is named), which shows that preset's fields.
async function open(writes: ApiRequest[] = [], preset?: string, put?: FixtureRoute['reply'], first: FixtureRoute[] = []) {
  const app = renderWithApp({ routes: routes(writes, VENDORS, put, first), hash: '#/vendors' });
  await app.user.click(await screen.findByRole('button', { name: 'New vendor' }));
  await app.user.click(await within(await sheet()).findByRole('button', { name: preset ?? PRESETS[0].name }));
  await screen.findByLabelText('Preset');
  return app;
}

// repick goes Back to the cards and presses another preset's: the picked preset is a line that only shows.
async function repick(user: UserEvent, preset: string) {
  await user.click(screen.getByRole('button', { name: 'Back' }));
  await user.click(await within(await sheet()).findByRole('button', { name: preset }));
  await waitFor(() => expect(value('Preset')).toBe(preset));
}

const value = (label: string) => (screen.getByLabelText(label) as HTMLInputElement | HTMLSelectElement).value;
const specOf = (req: ApiRequest) => JSON.parse(req.body!).spec;

// next presses Continue and returns the vendor form it opens, named for the vendor it creates.
async function next(user: UserEvent, name: string): Promise<HTMLElement> {
  await user.click(screen.getByRole('button', { name: 'Continue' }));
  const drawer = await screen.findByRole('dialog', { name: `New vendor ${name}` });
  await within(drawer).findByLabelText('Adapter');
  return drawer;
}

// reviewed presses Continue, then Review and create (the vendor is new), and waits for the dry run.
async function reviewed(user: UserEvent, name: string, writes: ApiRequest[]): Promise<HTMLElement> {
  const drawer = await next(user, name);
  await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
  await waitFor(() => expect(writes).toHaveLength(1));
  return drawer;
}

describe('vendors: add from a preset', () => {
  it('says the picked preset in a line that only shows, with its adapter, its types and its docs', async () => {
    await open([], 'groq');
    const line = screen.getByLabelText('Preset') as HTMLInputElement;
    expect([line.tagName, line.readOnly, line.value]).toEqual(['INPUT', true, 'groq']);
    // The adapter is said only when the name does not say it.
    expect(screen.getByText("It speaks the openai adapter's API.")).toBeTruthy();
    const docs = screen.getByRole('link', { name: 'https://console.groq.com/docs/api-reference' });
    expect(docs.getAttribute('href')).toBe('https://console.groq.com/docs/api-reference');
    expect(docs.getAttribute('target')).toBe('_blank');
    expect(docs.getAttribute('rel')).toBe('noreferrer');
    expect(docs.closest('.note')?.textContent).toBe('Types: chat, transcription. Docs: https://console.groq.com/docs/api-reference');
    expect(screen.getByText("The vendor's key is a stored secret: pick it or store a new one in the Key field of the next step.").closest('.note')).toBeTruthy();
    expect(screen.queryByText(/bobr vendor/)).toBeNull();
  });

  it('says nothing of the adapter for a preset named after it', async () => {
    await open([], 'anthropic');
    expect(value('Preset')).toBe('anthropic');
    expect(screen.queryByText(/It speaks the/)).toBeNull();
  });

  it("is built from the kit's form parts, in the sections and words of the vendor form it opens", async () => {
    await open([], 'openrouter');
    const dialog = await sheet();
    // Three sections, each a title beside its fields, as the plain form has them.
    expect([...dialog.querySelectorAll('section.fsec > .fsec-h h3')].map((h) => h.textContent)).toEqual(['Vendor', 'Connection', 'Dialect']);
    // Every choice is the kit's select and no field is hand-built: none sits outside a section.
    const selects = [...dialog.querySelectorAll('select')];
    expect(selects.length).toBeGreaterThan(0);
    expect(selects.every((x) => x.classList.contains('sel-in') && x.closest('.fsec .field') !== null)).toBe(true);
    expect([...dialog.querySelectorAll('input,textarea')].every((x) => x.closest('.fsec .field') !== null)).toBe(true);
    expect(dialog.querySelector('.vb-pform')).toBeNull();
    // The words are the vendor form's: how it signs, and what each dialect value sends.
    const options = (label: string) => [...(screen.getByLabelText(label) as HTMLSelectElement).options].map((o) => o.textContent);
    expect(options('Signing')).toEqual(['Header']);
    expect(options('Thinking field')).toContain('Reasoning object');
    expect(options('Cost field')).toEqual(['Not set', 'OpenRouter cost']);
  });

  it('fills the vendor form from a preset and creates the vendor there, with no note', async () => {
    const writes: ApiRequest[] = [];
    const { user, calls } = await open(writes, 'groq');
    expect(value('Base URL')).toBe('https://api.groq.com/openai/v1');
    expect(screen.getByText(/Types: chat, transcription/)).toBeTruthy();
    expect(screen.getByRole('link', { name: 'https://console.groq.com/docs/api-reference' }).getAttribute('href')).toBe('https://console.groq.com/docs/api-reference');
    expect(value('Thinking field')).toBe('reasoning_effort'); // the preset's dialect
    await user.type(screen.getByLabelText('Name'), 'my-groq');
    expect(screen.queryByText(/bobr vendor key set/)).toBeNull();
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();

    const drawer = await next(user, 'my-groq');
    expect(screen.queryByLabelText('Preset')).toBeNull();
    expect(writes).toHaveLength(0);
    expect((within(drawer).getByLabelText('Base URL') as HTMLInputElement).value).toBe('https://api.groq.com/openai/v1');
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].path).toBe('/admin/v1/objects/vendor/my-groq');
    expect(writes[0].query.get('dry_run')).toBe('true');
    expect(writes[0].headers['X-Bobr-Reason']).toBeUndefined();
    expect(JSON.parse(writes[0].body!).expected_version).toBe(0);
    // groq's dialect, thinking reasoning_effort, is kept though it is the default: bobr vendor add --preset groq keeps it too.
    expect(specOf(writes[0])).toEqual({
      adapter: 'openai', base_url: 'https://api.groq.com/openai/v1', key_ref: 'my-groq', dialect: { thinking: 'reasoning_effort' },
    });

    const lists = calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/vendor').length;
    await user.click(within(drawer).getByRole('button', { name: 'Create vendor' }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[1].query.get('dry_run')).toBeNull();
    expect(writes[1].headers['X-Bobr-Reason']).toBeUndefined();
    expect(specOf(writes[1])).toEqual(specOf(writes[0]));
    // In the review the drawer is named Review changes: it is the element itself that must go.
    await waitFor(() => expect(drawer.isConnected).toBe(false));
    await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/vendor').length).toBe(lists + 1));
    // A created vendor opens its page, as a created operation does, and the toast says what was made.
    await waitFor(() => expect(location.hash).toBe('#/vendors/my-groq'));
    expect(document.querySelector('.toasts')?.textContent).toContain('Created the vendor my-groq.');
  });

  it("opens the new vendor's page once the list holds it: the page never says there is no such vendor, and it is kept as viewed", async () => {
    const writes: ApiRequest[] = [];
    // created is what the writes stored. The list read after the create answers when the test lets it.
    const created = () => writes.filter((w) => w.query.get('dry_run') !== 'true').map((w) => obj(w.path.split('/').pop()!, specOf(w)));
    let answer!: () => void;
    const held = new Promise<void>((done) => {
      answer = done;
    });
    const list: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/vendor',
      reply: async () => {
        if (created().length) await held;
        return { body: [...VENDORS, ...created()] };
      },
    };
    const { user, calls } = await open(writes, 'groq', undefined, [list]);
    await user.type(screen.getByLabelText('Name'), 'my-groq');
    const drawer = await reviewed(user, 'my-groq', writes);
    const reads = () => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/vendor').length;
    const before = reads();
    await user.click(within(drawer).getByRole('button', { name: 'Create vendor' }));
    await waitFor(() => expect(drawer.isConnected).toBe(false));
    await waitFor(() => expect(reads()).toBe(before + 1));
    // The list is being read again and does not hold the vendor yet: its page waits for it.
    expect(location.hash).toBe('#/vendors');
    expect(screen.queryByText('No vendor named my-groq')).toBeNull();
    answer();
    await waitFor(() => expect(location.hash).toBe('#/vendors/my-groq'));
    expect(await screen.findByRole('heading', { level: 1, name: 'my-groq' })).toBeTruthy();
    expect(screen.queryByText('No vendor named my-groq')).toBeNull();
    // A page that said its object is not there is dropped from Recently viewed; this one never said it.
    await waitFor(() => expect(recent('demo', 'ana@example.com')[0]).toMatchObject({ href: '#/vendors/my-groq', label: 'my-groq' }));
  });

  it("opens the new vendor's page also when the list cannot be read again: the page offers Try again", async () => {
    const writes: ApiRequest[] = [];
    const down: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/vendor',
      reply: () => (writes.some((w) => w.query.get('dry_run') !== 'true')
        ? { status: 500, body: { error: { code: 'internal', message: 'The registry is down.' } } }
        : { body: VENDORS }),
    };
    const { user } = await open(writes, 'groq', undefined, [down]);
    await user.type(screen.getByLabelText('Name'), 'my-groq');
    const drawer = await reviewed(user, 'my-groq', writes);
    await user.click(within(drawer).getByRole('button', { name: 'Create vendor' }));
    await waitFor(() => expect(location.hash).toBe('#/vendors/my-groq'));
    expect(await screen.findByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByText('No vendor named my-groq')).toBeNull();
  });

  it('needs a valid name before it continues', async () => {
    const writes: ApiRequest[] = [];
    const { user } = await open(writes);
    await user.type(screen.getByLabelText('Name'), 'My Vendor');
    await user.click(screen.getByRole('button', { name: 'Continue' }));
    expect((await screen.findByRole('alert')).textContent).toMatch(/^A name is 1 to 128 characters/);
    expect(screen.queryByRole('dialog', { name: /^New vendor \S/ })).toBeNull();
    expect(writes).toHaveLength(0);

    // Once the name is fixed, the problem with it goes, before the next Continue.
    await user.clear(screen.getByLabelText('Name'));
    await user.type(screen.getByLabelText('Name'), 'my-vendor');
    expect(screen.queryByText(/A name is 1 to 128 characters/)).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    await next(user, 'my-vendor');
  });

  it("a name in use shows the server's message, not the changed-since-opened one", async () => {
    const message = 'vendor fake-a already exists, at version 1; the write expected version 0';
    const writes: ApiRequest[] = [];
    const { user } = await open(writes, 'groq', () => ({ status: 409, body: { error: { code: 'conflict', message } } }));
    await user.type(screen.getByLabelText('Name'), 'fake-a');
    const drawer = await reviewed(user, 'fake-a', writes);
    await waitFor(() => expect(drawer.textContent).toContain(message));
    expect(drawer.textContent).not.toMatch(/changed this vendor since you opened it/);
    expect(JSON.parse(writes[0].body!).expected_version).toBe(0);
  });

  it('offers the ways to sign that the adapter takes', async () => {
    const { user } = await open([], 'anthropic');
    const auths = () => [...(screen.getByLabelText('Signing') as HTMLSelectElement).options].map((o) => o.value);
    expect(auths()).toEqual(['header', 'google_service_account']); // from GET /admin/v1/adapters
    await user.selectOptions(screen.getByLabelText('Signing'), 'google_service_account');
    expect(screen.queryByLabelText('Key header')).toBeNull();
    expect(screen.getByLabelText('Google project')).toBeTruthy();
    await repick(user, 'bedrock');
    expect(auths()).toEqual(['aws_sigv4', 'header']);
    await repick(user, 'mistral');
    expect(auths()).toEqual(['header']);
  });

  it('shows region and service for aws_sigv4', async () => {
    const writes: ApiRequest[] = [];
    const { user } = await open(writes, 'bedrock');
    expect(value('Signing')).toBe('aws_sigv4');
    expect(screen.getByLabelText('Region')).toBeTruthy();
    expect(screen.getByLabelText('AWS service').getAttribute('placeholder')).toBe('bedrock');
    expect(screen.queryByLabelText('Key header')).toBeNull();
    await user.type(screen.getByLabelText('Name'), 'my-bedrock');
    await user.click(screen.getByRole('button', { name: 'Continue' }));
    expect(await screen.findByText('A region is needed for this auth or platform.')).toBeTruthy();
    expect(writes).toHaveLength(0);

    await user.type(screen.getByLabelText('Region'), 'us-east-1');
    await reviewed(user, 'my-bedrock', writes);
    expect(specOf(writes[0])).toEqual({
      adapter: 'bedrock', base_url: 'https://bedrock-runtime.us-east-1.amazonaws.com', key_ref: 'my-bedrock', auth: 'aws_sigv4', region: 'us-east-1',
    });
  });

  it('shows platform, region and project for vertex', async () => {
    const { user } = await open([], 'vertex-gemini');
    expect(value('Platform')).toBe('vertex');
    expect(value('Signing')).toBe('google_service_account');
    expect(screen.getByLabelText('Region')).toBeTruthy();
    expect(screen.getByLabelText('Google project')).toBeTruthy();
    expect(screen.getByText("Empty means the service account's own.")).toBeTruthy();

    await repick(user, 'gemini');
    expect(value('Platform')).toBe('ai_studio');
    expect(value('Signing')).toBe('header');
    expect(screen.queryByLabelText('Region')).toBeNull();
    expect(screen.queryByLabelText('Google project')).toBeNull();

    await repick(user, 'vertex-anthropic');
    expect(value('Platform')).toBe('vertex');
    await user.selectOptions(screen.getByLabelText('Platform'), 'Anthropic API');
    expect(value('Platform')).toBe('');
  });

  it('shows dialect fields only for openai', async () => {
    const writes: ApiRequest[] = [];
    const { user } = await open(writes, 'openrouter');
    expect(value('Thinking field')).toBe('reasoning');
    expect(value('Stream usage')).toBe('include_usage');
    expect(value('Cost field')).toBe('openrouter');

    await repick(user, 'mistral');
    expect(screen.queryByLabelText('Thinking field')).toBeNull();
    expect(screen.queryByLabelText('Stream usage')).toBeNull();
    expect(screen.queryByLabelText('Cost field')).toBeNull();

    await repick(user, 'openrouter');
    await user.type(screen.getByLabelText('Name'), 'my-router');
    await reviewed(user, 'my-router', writes);
    expect(specOf(writes[0]).dialect).toEqual({ thinking: 'reasoning', cost_field: 'openrouter' });
  });

  it('writes image_options when Image options is provider_options', async () => {
    const writes: ApiRequest[] = [];
    const { user } = await open(writes, 'openai');
    expect(value('Image options')).toBe('top_level');
    await repick(user, 'mistral');
    expect(screen.queryByLabelText('Image options')).toBeNull();
    await repick(user, 'openai');
    expect(value('Image options')).toBe('top_level');
    await user.selectOptions(screen.getByLabelText('Image options'), 'provider_options');

    await user.type(screen.getByLabelText('Name'), 'my-gateway');
    await reviewed(user, 'my-gateway', writes);
    expect(specOf(writes[0]).dialect).toEqual({ image_options: 'provider_options' });
  });

  it('writes image_api when Image API is chat', async () => {
    const writes: ApiRequest[] = [];
    const { user } = await open(writes, 'openai');
    expect(value('Image API')).toBe('images');
    expect(Array.from((screen.getByLabelText('Image API') as HTMLSelectElement).options).map((o) => o.value)).toEqual(['images', 'chat']);
    await repick(user, 'mistral');
    expect(screen.queryByLabelText('Image API')).toBeNull();
    await repick(user, 'openai');
    await user.selectOptions(screen.getByLabelText('Image API'), 'chat');

    await user.type(screen.getByLabelText('Name'), 'my-router');
    await reviewed(user, 'my-router', writes);
    expect(specOf(writes[0]).dialect).toEqual({ image_api: 'chat' });
  });

  it('writes speed when Fast mode is provider_options', async () => {
    const writes: ApiRequest[] = [];
    const { user } = await open(writes, 'openai');
    expect(value('Fast mode')).toBe('');
    expect(Array.from((screen.getByLabelText('Fast mode') as HTMLSelectElement).options).map((o) => o.value)).toEqual(['', 'provider_options']);
    await user.selectOptions(screen.getByLabelText('Fast mode'), 'provider_options');

    await user.type(screen.getByLabelText('Name'), 'my-gateway');
    await reviewed(user, 'my-gateway', writes);
    expect(specOf(writes[0]).dialect).toEqual({ speed: 'provider_options' });
  });

  it('shows platform, region and auth under the adapter', async () => {
    const vendors = [
      obj('fake-v', { adapter: 'gemini', base_url: 'https://us-central1-aiplatform.googleapis.com', platform: 'vertex', region: 'us-central1' }),
      obj('fake-w', { adapter: 'bedrock', base_url: 'https://bedrock-runtime.us-east-1.amazonaws.com', auth: 'aws_sigv4', region: 'us-east-1' }),
      obj('fake-x', { adapter: 'openai', base_url: 'https://fake-x.example.com/v1', auth: 'header' }),
    ];
    renderWithApp({ routes: routes([], vendors), hash: '#/vendors' });
    const row = async (name: string) => (await screen.findByText(name)).closest('tr') as HTMLElement;
    expect(within(await row('fake-v')).getByText('vertex · us-central1')).toBeTruthy();
    expect(within(await row('fake-w')).getByText('aws_sigv4 · us-east-1')).toBeTruthy();
    expect((await row('fake-x')).querySelector('.vb-where')).toBeNull();
  });

  it('opens New vendor as a sheet on the presets as cards, with Empty vendor beside them', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'New vendor' }));
    const dialog = await sheet();
    expect(dialog.classList.contains('sht')).toBe(true);
    expect(dialog.querySelector('.sht-t')?.textContent).toBe('New vendor');
    const cards = within(await within(dialog).findByRole('group', { name: 'Start from a preset' })).getAllByRole('button');
    expect(cards.map((c) => c.querySelector('b')?.textContent)).toEqual(PRESETS.map((p) => p.name));
    expect(cards.every((c) => c.querySelector('svg') !== null)).toBe(true);
    // The hint says the adapter only when the name does not, then the call types.
    expect(within(dialog).getByRole('button', { name: 'groq' }).querySelector('small')?.textContent).toBe('openai adapter · chat, transcription');
    expect(within(dialog).getByRole('button', { name: 'anthropic' }).querySelector('small')?.textContent).toBe('chat');
    const scratch = within(within(dialog).getByRole('group', { name: 'Start from scratch' })).getByRole('button', { name: 'Empty vendor' });
    expect(scratch.querySelector('small')?.textContent).toBe('Set the adapter, the address and the auth yourself.');
    // Nothing of the form shows before a pick, and the bar holds Cancel alone.
    expect(within(dialog).queryByLabelText('Preset')).toBeNull();
    expect(within(dialog).queryByLabelText('Name')).toBeNull();
    const bar = dialog.querySelector('.ph-acts') as HTMLElement;
    expect(within(bar).getAllByRole('button').map((b) => b.textContent)).toEqual(['Cancel']);
    expect(screen.queryByRole('complementary', { name: /preset/i })).toBeNull();
  });

  it("shows the picked preset's fields, the focus in Name, and Back and Continue in the sheet's bar", async () => {
    const { user } = await open([], 'groq');
    const dialog = await sheet();
    expect(value('Preset')).toBe('groq');
    expect(value('Base URL')).toBe('https://api.groq.com/openai/v1');
    expect(within(dialog).queryByRole('group', { name: 'Start from a preset' })).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText('Name')));
    const bar = dialog.querySelector('.ph-acts') as HTMLElement;
    const buttons = within(bar).getAllByRole('button');
    expect(buttons.map((b) => b.textContent)).toEqual(['Back', 'Continue']);
    expect(buttons.map((b) => b.classList.contains('pri'))).toEqual([false, true]);
    // Back shows the cards again; the sheet stays open.
    await user.click(buttons[0]);
    expect(await within(dialog).findByRole('group', { name: 'Start from a preset' })).toBeTruthy();
    expect(within(dialog).queryByRole('button', { name: 'Continue' })).toBeNull();
    expect(dialog.isConnected).toBe(true);
  });

  it('opens the plain vendor form from Empty vendor', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'New vendor' }));
    await user.click(await within(await sheet()).findByRole('button', { name: 'Empty vendor' }));
    const form = await screen.findByRole('dialog', { name: 'New vendor' });
    expect(await within(form).findByLabelText('Adapter')).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Start from a preset' })).toBeNull();
  });

  it('says so, with the way to the plain form, when the server lists no presets', async () => {
    const noPresets: FixtureRoute = { method: 'GET', path: '/admin/v1/presets', reply: () => ({ body: [] }) };
    const { user } = renderWithApp({ routes: [noPresets, ...routes([])], hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'New vendor' }));
    const dialog = await sheet();
    const empty = (await within(dialog).findByText('The server lists no presets')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('Add the vendor with its own adapter and address instead.');
    const scratch = within(empty).getByRole('button', { name: 'Empty vendor' });
    expect(scratch.classList.contains('pri')).toBe(false);
    await user.click(scratch);
    expect(await within(await screen.findByRole('dialog', { name: 'New vendor' })).findByLabelText('Adapter')).toBeTruthy();
  });

  it('still opens the plain form when the presets do not load', async () => {
    const down: FixtureRoute = {
      method: 'GET', path: '/admin/v1/presets', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }),
    };
    const { user } = renderWithApp({ routes: [down, ...routes([])], hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'New vendor' }));
    const alert = await within(await sheet()).findByRole('alert');
    expect(alert.textContent).toContain('The presets did not load');
    expect(within(alert).getByRole('button', { name: 'Try again' })).toBeTruthy();
    await user.click(within(alert).getByRole('button', { name: 'Empty vendor' }));
    expect(await within(await screen.findByRole('dialog', { name: 'New vendor' })).findByLabelText('Adapter')).toBeTruthy();
  });
});

describe('vendors: buildSpec', () => {
  const form: PresetForm = {
    adapter: 'openai', base_url: 'https://api.example.com/v1', key_header: '', auth: 'header', platform: '', region: '', service: '', project: '', query: '',
    dialect: { thinking: 'reasoning_effort', stream_usage: 'include_usage', cost_field: '', image_options: 'top_level', image_api: 'images', image_inputs: 'image_url', speed: '', upstream: 'as_asked' },
  };

  it('buildSpec leaves out what is not set', () => {
    expect(buildSpec('my-v', form)).toEqual({ spec: { adapter: 'openai', base_url: 'https://api.example.com/v1', key_ref: 'my-v' } });
    expect(buildSpec('my-v', { ...form, query: 'a=1\n\nb=2\n' })).toEqual({
      spec: { adapter: 'openai', base_url: 'https://api.example.com/v1', key_ref: 'my-v', query: { a: '1', b: '2' } },
    });
    expect(buildSpec('my-v', { ...form, query: 'a=1\noops' })).toEqual({ problem: 'Static query line 2: write key=value.' });
    expect(buildSpec('my-v', { ...form, dialect: { ...form.dialect!, stream_usage: 'always' } })).toEqual({
      spec: { adapter: 'openai', base_url: 'https://api.example.com/v1', key_ref: 'my-v', dialect: { stream_usage: 'always' } },
    });
    expect(buildSpec('my-v', { ...form, key_header: 'api-key' })).toMatchObject({ spec: { key_header: 'api-key' } });
    // A field the auth or platform does not take is left out even when it holds text.
    expect(buildSpec('my-v', { ...form, region: 'us-east-1', service: 'bedrock', project: 'p1' })).toEqual({
      spec: { adapter: 'openai', base_url: 'https://api.example.com/v1', key_ref: 'my-v' },
    });
    expect(buildSpec('my-v', { ...form, base_url: '' })).toHaveProperty('problem');
  });

  it('buildSpec keeps a dialect field the preset gives, even at its default', () => {
    const preset = { thinking: 'reasoning_effort' };
    const dialectOf = (r: ReturnType<typeof buildSpec>) => ('spec' in r ? r.spec.dialect : r.problem);
    // stream_usage and cost_field, which the preset does not give, stay out at their defaults.
    expect(dialectOf(buildSpec('my-v', form, preset))).toEqual({ thinking: 'reasoning_effort' });
    expect(dialectOf(buildSpec('my-v', { ...form, dialect: { ...form.dialect!, thinking: 'none' } }, preset))).toEqual({ thinking: 'none' });
    // A field set to empty (cost field None) is left out, as the CLI's spec drops it.
    expect(dialectOf(buildSpec('my-v', form, { cost_field: 'openrouter' }))).toBeUndefined();
    // An adapter that reads no dialect gets none, whatever the preset says.
    expect(dialectOf(buildSpec('my-v', { ...form, dialect: undefined }, preset))).toBeUndefined();
  });

  it('presetCard words a preset as a card', () => {
    const p = (name: string) => PRESETS.find((x) => x.name === name)!;
    expect(presetCard(p('groq'))).toEqual({ key: 'groq', title: 'groq', hint: 'openai adapter · chat, transcription', icon: 'vendor' });
    expect(presetCard(p('anthropic'))).toEqual({ key: 'anthropic', title: 'anthropic', hint: 'chat', icon: 'vendor' });
    // A server on this machine gets the terminal.
    expect(presetCard(p('ollama'))).toEqual({ key: 'ollama', title: 'ollama', hint: 'openai adapter · chat, embedding', icon: 'terminal' });
    expect(presetCard({ ...p('groq'), name: 'bare', types: [] }).hint).toBe('openai adapter');
    expect(presetCard({ ...p('anthropic'), types: [] }).hint).toBe('No call types');
  });
});
