// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { StrictMode } from 'react';
import { describe, expect, it } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { App } from '../../app';
import { type ApiRequest, setTransport } from '../../api/client';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { asReview, describeChange } from '../../lib/describeChange';
import { specKey } from '../../lib/objects';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { ADAPTERS } from './fixtures';

const obj = (name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind: 'vendor', name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

type Stored = ReturnType<typeof obj>;

const MAPPED = {
  adapter: 'mapped', base_url: 'https://fake-a.example.com/v1', key_ref: 'fake-a-key',
  mapping: { evaluation: { path: '/score', request: 'req', response: 'resp.body' } },
  samples: [{ type: 'evaluation', request: {}, response: {} }],
  catalog: { provider: 'demo-a', map: { 'a-large': 'acme/swift-3' } },
  future_field: { kept: true },
};

const VENDORS: Stored[] = [
  obj('fake-a', MAPPED, 3),
  obj('fake-b', { adapter: 'openai', base_url: 'https://fake-b.example.com/v1', key_ref: 'fake-b-key' }),
  obj('fake-c', { adapter: 'anthropic', base_url: 'https://fake-c.example.com', key_ref: 'fake-c-key' }),
  obj('fake-r', {
    adapter: 'openai', base_url: 'https://fake-r.example.com/v1',
    privacy: { zdr: 'request', regions: ['us'], request: { body: { zdr: true, tag: 'blue', quoted: 'false' } } },
  }),
  obj('fake-t', { adapter: 'openai', base_url: 'https://fake-t.example.com/v1', batch: { max_rows: 100 } }),
];

const SECRETS = { secrets: [{ name: 'fake-a-key', updated_at: '2026-11-02T08:00:00Z' }, { name: 'fake-b-key', updated_at: '2026-11-02T08:00:00Z' }] };

// routes answers the vendor list, its writes (recorded in writes), the adapters and the secrets. del
// answers a vendor's DELETE; the demo's DELETE route belongs to another change. The list is a copy that
// follows each save and delete, so a test sees the list read again.
function routes(writes: ApiRequest[], o: { vendors?: Stored[]; models?: Stored[]; del?: FixtureRoute['reply'] } = {}): FixtureRoute[] {
  const vendors = [...(o.vendors ?? VENDORS)];
  return [
    { method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ body: vendors }) },
    { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: o.models ?? [] }) },
    { method: 'GET', path: /^\/admin\/v1\/objects\/[a-z_]+$/, reply: () => ({ body: [] }) },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/vendor\/([a-z0-9._-]+)$/,
      reply: (req, m) => {
        writes.push(req);
        const body = JSON.parse(req.body!);
        const current = vendors.find((v) => v.name === m![1]);
        if (body.expected_version !== (current?.version ?? 0)) {
          return { status: 409, body: { error: { code: 'conflict', message: 'the object changed' } } };
        }
        if (current && specKey(current.spec) === specKey(body.spec)) {
          return { body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: current } };
        }
        const version = (current?.version ?? 0) + 1;
        if (req.query.get('dry_run') !== 'true') {
          vendors.splice(current ? vendors.indexOf(current) : vendors.length, current ? 1 : 0, obj(m![1], body.spec, version));
        }
        return {
          body: {
            object: obj(m![1], body.spec, version),
            change: {
              id: req.query.get('dry_run') === 'true' ? 0 : 99, project: 'demo', kind: 'vendor', name: m![1], version,
              before: current?.spec ?? null, after: body.spec, reason: req.headers['X-Bobr-Reason'],
              actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
    {
      method: 'DELETE',
      path: /^\/admin\/v1\/objects\/vendor\/([a-z0-9._-]+)$/,
      reply: async (req, m) => {
        writes.push(req);
        const answer = await (o.del ? o.del(req, m) : { status: 404, body: { error: { code: 'not_found', message: 'no delete here' } } });
        const gone = vendors.findIndex((v) => v.name === m![1]);
        if (!answer.status && gone >= 0) vendors.splice(gone, 1);
        return answer;
      },
    },
    { method: 'GET', path: '/admin/v1/adapters', reply: () => ({ body: ADAPTERS }) },
    { method: 'GET', path: '/admin/v1/secrets', reply: () => ({ body: SECRETS }) },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/secrets\/([^/]+)$/,
      reply: (req) => {
        writes.push(req);
        return { body: { vendors: [] } };
      },
    },
  ];
}

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT' && c.path.startsWith('/admin/v1/objects/'));
const specOf = (req: ApiRequest) => (JSON.parse(req.body!) as { spec: Record<string, unknown> }).spec;
const button = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const footerOf = (drawer: HTMLElement) => drawer.querySelector('.oe-foot') as HTMLElement;
const linesOf = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((l) => l.textContent);
// said is what the review says for a change: describeChange's lines, as a person reads them (the backticks
// mark the mono parts).
const said = (before: unknown, after: unknown) => asReview(describeChange('vendor', before, after)).map((l) => l.replaceAll('`', ''));

async function openNew(user: UserEvent): Promise<HTMLElement> {
  await user.click((await screen.findAllByRole('button', { name: 'New vendor' }))[0]);
  await user.click(await screen.findByRole('button', { name: 'Empty vendor' }));
  const drawer = await screen.findByRole('dialog', { name: 'New vendor' });
  await within(drawer).findByLabelText('Adapter');
  return drawer;
}

async function openEdit(user: UserEvent, name: string): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: `More for vendor ${name}` }));
  await user.click(await screen.findByRole('menuitem', { name: 'Edit' }));
  const drawer = await screen.findByRole('dialog', { name: `vendor ${name}` });
  await within(drawer).findByLabelText('Adapter');
  return drawer;
}

// openSection opens a section that starts closed: its title is the fold's button.
async function openSection(user: UserEvent, drawer: HTMLElement, title: string) {
  await user.click(button(drawer, title));
}

// review opens the review of an edit: its button is Review changes, and the review is headed What changes.
async function review(user: UserEvent, drawer: HTMLElement) {
  await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
  await within(drawer).findByRole('heading', { name: 'What changes' });
}

// reviewNew opens the review of a new vendor: its button is Review and create, and the review is headed What it
// creates.
async function reviewNew(user: UserEvent, drawer: HTMLElement) {
  await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
  await within(drawer).findByRole('heading', { name: 'What it creates' });
}

// save saves with no note: the note is optional.
async function save(user: UserEvent, drawer: HTMLElement, verb = 'Save vendor') {
  await user.click(button(drawer, verb));
}

async function retype(user: UserEvent, input: HTMLElement, text: string) {
  await user.clear(input);
  if (text) await user.type(input, text);
}

// addRow adds a row to the key-value rows labelled label and fills it.
async function addRow(user: UserEvent, drawer: HTMLElement, add: string, keyLabel: string, valueLabel: string, k: string, v: string) {
  await user.click(button(drawer, add));
  const keys = within(drawer).getAllByRole('textbox', { name: new RegExp(`^${keyLabel} \\d+$`) });
  const values = within(drawer).getAllByRole('textbox', { name: new RegExp(`^${valueLabel} \\d+$`) });
  await user.type(keys.at(-1)!, k);
  await user.type(values.at(-1)!, v.replace(/[{[]/g, (c) => c + c));
}

describe('vendor form', () => {
  it('creates a vendor from the form, with no note', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openNew(user);
    expectFormFirst(drawer);
    expect(within(drawer).getByText("Like openai-main: the name a model's route uses.")).toBeTruthy();
    expect((within(drawer).getByLabelText('Adapter') as HTMLSelectElement).value).toBe('openai');

    await user.type(within(drawer).getByLabelText('Name'), 'acme-main');
    await user.type(within(drawer).getByLabelText('Base URL'), 'https://api.example.com/v1');
    await reviewNew(user, drawer);
    const dry = puts(writes)[0];
    expect(dry.path).toBe('/admin/v1/objects/vendor/acme-main');
    expect(dry.query.get('dry_run')).toBe('true');
    expect(linesOf(drawer)).toEqual(said(undefined, { adapter: 'openai', base_url: 'https://api.example.com/v1' }));
    expect(linesOf(drawer).join(' ')).not.toContain('{');
    await save(user, drawer, 'Create vendor');
    await waitFor(() => expect(puts(writes)).toHaveLength(2));
    const put = puts(writes)[1];
    expect(put.query.get('dry_run')).toBeNull();
    expect(JSON.parse(put.body!)).toEqual({ spec: { adapter: 'openai', base_url: 'https://api.example.com/v1' }, expected_version: 0 });
    expect(put.headers['X-Bobr-Reason']).toBeUndefined();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New vendor' })).toBeNull());
    // A vendor made from nothing opens its page as one made from a preset does: once the list holds it.
    await waitFor(() => expect(location.hash).toBe('#/vendors/acme-main'));
    expect(await screen.findByRole('heading', { level: 1, name: 'acme-main' })).toBeTruthy();
    expect(screen.queryByText('No vendor named acme-main')).toBeNull();
  });

  it('holds Review and create until a new vendor has a name and a base URL', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/vendors' });
    const drawer = await openNew(user);
    const review = () => within(drawer).getByRole('button', { name: 'Review and create' }) as HTMLButtonElement;
    expect(review().disabled).toBe(true);
    await user.type(within(drawer).getByLabelText('Name'), 'fake-new');
    // A name alone is not enough: the server refuses a vendor with no base URL.
    expect(review().disabled).toBe(true);
    expect(review().title).toBe('Fill in the required fields first.');
    await user.type(within(drawer).getByLabelText('Base URL'), 'https://api.example.com/v1');
    expect(review().disabled).toBe(false);
  });

  it('edits a vendor and keeps every field the form does not show', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-a');
    expectFormFirst(drawer);
    await retype(user, within(drawer).getByLabelText('Base URL'), 'https://fake-a.example.com/v2');
    await addRow(user, drawer, 'Add header', 'Header', 'Value', 'X-Team', 'demo');

    await review(user, drawer);
    expect(linesOf(drawer)).toEqual(said(MAPPED, { ...MAPPED, base_url: 'https://fake-a.example.com/v2', headers: { 'X-Team': 'demo' } }));
    await save(user, drawer);
    await waitFor(() => expect(puts(writes)).toHaveLength(2));
    const body = JSON.parse(puts(writes)[1].body!);
    expect(body.expected_version).toBe(3);
    expect(body.spec).toEqual({ ...MAPPED, base_url: 'https://fake-a.example.com/v2', headers: { 'X-Team': 'demo' } });
  });

  it('writes a stored vendor back exactly as stored when nothing is edited, a key it does not know at any depth too', async () => {
    // Opening the form must change nothing: a default it shows, a body it formats or a field it hides is
    // written back as the stored spec holds it.
    const stored: Stored[] = [
      ...VENDORS,
      obj('fake-g', {
        adapter: 'gemini', base_url: 'https://fake-g.example.com', platform: 'vertex', region: 'us-central1', project: 'demo-1',
        auth: 'google_service_account', key_ref: 'fake-g-key',
      }),
      obj('fake-w', { adapter: 'bedrock', base_url: 'https://fake-w.example.com', auth: 'aws_sigv4', region: 'us-east-1', service: 'bedrock' }),
      obj('fake-u', {
        adapter: 'openai', base_url: 'https://fake-u.example.com/v1', max_tokens_field: 'max_completion_tokens', query: { v: '2' },
        dialect: { thinking: 'none', speed: 'provider_options', later_key: 'x' },
        privacy: { zdr: 'request', no_training: 'account', evidence: 'test DPA', request: { headers: { 'X-Zdr': '1' }, body: { b: 1, a: { z: 2, y: [3] } }, later: 1 }, later: true },
        catalog: { provider: 'demo-u', prices: 'catalog', templates: [{ labs: ['acme'], template: 'u-{model}' }], later: 'kept' },
        upstream: { price_change: 'ignore' },
        batch: { api: 'openai', max_rows: 0, upload_path: '/files/upload', later: 2 },
        otel_provider: 'demo.u',
      }),
    ];
    for (const o of stored) {
      cleanup();
      const writes: ApiRequest[] = [];
      const { user } = renderWithApp({ routes: routes(writes, { vendors: stored }), hash: '#/vendors' });
      const drawer = await openEdit(user, o.name);
      // An unchanged form has nothing to review, so one field changes: the rest goes back as stored.
      expect(button(drawer, 'Review changes').disabled, o.name).toBe(true);
      await user.type(within(drawer).getByLabelText('Base URL'), '/x');
      await review(user, drawer);
      expect(specOf(puts(writes)[0]), o.name).toEqual({ ...(o.spec as object), base_url: `${(o.spec as { base_url: string }).base_url}/x` });
    }
  });

  it('refuses a header bobr sets itself and the header that carries the key, before any request', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-b');
    await addRow(user, drawer, 'Add header', 'Header', 'Value', 'X-Bobr-Op', 'one');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(footerOf(drawer).textContent).toContain('bobr sets the X-Bobr-* headers itself');

    const key = within(drawer).getByRole('textbox', { name: 'Header 1' });
    await retype(user, key, 'authorization');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(footerOf(drawer).textContent).toContain('store the key as a secret and name it in Key');
    expect(puts(writes)).toHaveLength(0);
    cleanup();

    // anthropic carries the key in x-api-key.
    const next = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const c = await openEdit(next.user, 'fake-c');
    expect(within(c).getByText(/Empty uses the adapter's own \(x-api-key\)/)).toBeTruthy();
    await addRow(next.user, c, 'Add header', 'Header', 'Value', 'X-Api-Key', 'secret');
    await next.user.click(within(c).getByRole('button', { name: 'Review changes' }));
    expect(footerOf(c).textContent).toContain('store the key as a secret and name it in Key');
    expect(puts(writes)).toHaveLength(0);
  });

  it('shows the fields each signing mode takes, and asks for a region where one is needed', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openNew(user);
    await user.type(within(drawer).getByLabelText('Name'), 'bedrock-main');
    await user.selectOptions(within(drawer).getByLabelText('Adapter'), 'bedrock');
    await user.type(within(drawer).getByLabelText('Base URL'), 'https://bedrock.example.com');
    const signing = within(drawer).getByLabelText('Signing') as HTMLSelectElement;
    expect(signing.value).toBe('header');
    expect([...signing.options].map((o) => o.textContent)).toEqual(['Header', 'AWS Signature V4']);
    expect(within(drawer).getByLabelText('Key header')).toBeTruthy();
    expect(within(drawer).queryByLabelText('Region')).toBeNull();
    expect(within(drawer).queryByLabelText('AWS service')).toBeNull();
    expect(within(drawer).queryByLabelText('Google project')).toBeNull();

    await user.selectOptions(signing, 'aws_sigv4');
    expect(within(drawer).queryByLabelText('Key header')).toBeNull();
    expect(within(drawer).getByLabelText('AWS service')).toBeTruthy();
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    const region = within(drawer).getByLabelText('Region');
    expect(region.getAttribute('aria-invalid')).toBe('true');
    expect(footerOf(drawer).textContent).toContain('Region: required with AWS signing.');
    expect(puts(writes)).toHaveLength(0);

    await user.type(region, 'us-east-1');
    await reviewNew(user, drawer);
    const spec = { adapter: 'bedrock', base_url: 'https://bedrock.example.com', auth: 'aws_sigv4', region: 'us-east-1' };
    expect(specOf(puts(writes)[0])).toEqual(spec);
    expect(linesOf(drawer)).toEqual(expect.arrayContaining(said(undefined, spec)));
  });

  it('draws the seven dialect fields for an adapter that reads a dialect, in words, and writes only what differs from the default', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openNew(user);
    expect(within(drawer).getByRole('heading', { name: 'Dialect' })).toBeTruthy();
    const select = (label: string) => within(drawer).getByLabelText(label) as HTMLSelectElement;
    expect(select('Thinking field').value).toBe('reasoning_effort');
    expect([...select('Thinking field').options].map((o) => o.textContent)).toContain('Reasoning effort level (default)');
    expect(select('Image options').value).toBe('top_level');
    expect(select('Image API').value).toBe('images');
    expect(select('Image inputs').value).toBe('image_url');
    expect([...select('Fast mode').options].map((o) => o.textContent)).toEqual(['Not set: the host has no fast mode (default)', 'In providerOptions.gateway']);
    expect(drawer.textContent).not.toMatch(/reasoning_effort|include_usage|top_level/);
    // Each dialect select has a row of its own, so its picked words are never cut; none sits in a row of two or three.
    for (const label of ['Thinking field', 'Fast mode', 'Chat upstream']) {
      expect(select(label).closest('.vf-col')).toBeTruthy();
      expect(select(label).closest('.vf-row, .vf-two')).toBeNull();
    }
    // The privacy levels are a row each for the same reason.
    expect(select('Zero data retention').closest('.vf-two')).toBeNull();
    expect(select('No training').closest('.vf-two')).toBeNull();

    await user.selectOptions(within(drawer).getByLabelText('Adapter'), 'anthropic');
    expect(within(drawer).queryByRole('heading', { name: 'Dialect' })).toBeNull();
    expect(within(drawer).queryByLabelText('Image API')).toBeNull();
    expect(within(drawer).queryByLabelText('Send the limit as max_completion_tokens')).toBeNull();
    await user.selectOptions(within(drawer).getByLabelText('Adapter'), 'openai');

    await user.type(within(drawer).getByLabelText('Name'), 'host-a');
    await user.type(within(drawer).getByLabelText('Base URL'), 'https://host-a.example.com/v1');
    await user.selectOptions(select('Thinking field'), 'reasoning');
    await user.selectOptions(select('Image options'), 'provider_options');
    await user.selectOptions(select('Image API'), 'chat');
    await user.selectOptions(select('Fast mode'), 'provider_options');
    await user.click(within(drawer).getByRole('switch', { name: 'Send the limit as max_completion_tokens' }));
    await reviewNew(user, drawer);
    expect(specOf(puts(writes)[0])).toEqual({
      adapter: 'openai', base_url: 'https://host-a.example.com/v1', max_tokens_field: 'max_completion_tokens',
      dialect: { thinking: 'reasoning', image_options: 'provider_options', image_api: 'chat', speed: 'provider_options' },
    });
  });

  it('keeps a stored dialect value at its default, and writes back one it does not know', async () => {
    const writes: ApiRequest[] = [];
    const vendors = [obj('fake-d', { adapter: 'openai', base_url: 'https://fake-d.example.com/v1', dialect: { thinking: 'reasoning_effort', stream_usage: 'later_value' } })];
    const { user } = renderWithApp({ routes: routes(writes, { vendors }), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-d');
    const usage = within(drawer).getByLabelText('Stream usage') as HTMLSelectElement;
    expect(usage.value).toBe('later_value');
    await user.selectOptions(within(drawer).getByLabelText('Cost field'), 'openrouter');
    await review(user, drawer);
    expect(specOf(puts(writes)[0]).dialect).toEqual({ thinking: 'reasoning_effort', stream_usage: 'later_value', cost_field: 'openrouter' });
  });

  it('edits the request body of an On request claim as a checked code field', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-r');
    // A header first, so the claim keeps a request field while the body is being retyped.
    await addRow(user, drawer, 'Add request header', 'Request header', 'Request header value', 'X-Zdr', 'on');
    const body = within(drawer).getByLabelText('Request body') as HTMLTextAreaElement;
    expect(body.closest('[data-code-field]')).toBeTruthy();
    expect(JSON.parse(body.value)).toEqual({ zdr: true, tag: 'blue', quoted: 'false' });

    await user.clear(body);
    await user.click(body);
    await user.paste('{"zdr": true,');
    expect(within(drawer).getByText(/^This is not valid JSON/)).toBeTruthy();
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(footerOf(drawer).textContent).toContain('Request body: This is not valid JSON');
    expect(puts(writes)).toHaveLength(0);

    await user.clear(body);
    await user.paste('["zdr"]');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(footerOf(drawer).textContent).toContain('Request body: Write a JSON object, like {"zdr": true}.');
    expect(puts(writes)).toHaveLength(0);

    await user.clear(body);
    await user.paste('{"zdr": true, "store": false}');
    await review(user, drawer);
    expect(specOf(puts(writes)[0]).privacy).toEqual({
      zdr: 'request', regions: ['us'], request: { headers: { 'X-Zdr': 'on' }, body: { zdr: true, store: false } },
    });
  });

  it('drops the request fields once no claim is On request, and refuses a request header bobr sets', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-r');
    await addRow(user, drawer, 'Add request header', 'Request header', 'Request header value', 'X-Bobr-Tenant', 'one');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(footerOf(drawer).textContent).toContain('Request headers: remove X-Bobr-Tenant. It carries the key or bobr sets it.');
    expect(puts(writes)).toHaveLength(0);

    await user.selectOptions(within(drawer).getByLabelText('Zero data retention'), 'account');
    expect(within(drawer).queryByLabelText('Request body')).toBeNull();
    await user.type(within(drawer).getByLabelText('Evidence'), 'test DPA, section 4');
    await review(user, drawer);
    expect(specOf(puts(writes)[0]).privacy).toEqual({ zdr: 'account', regions: ['us'], evidence: 'test DPA, section 4' });
  });

  it('turns batch jobs off by removing the block, and keeps the window within 168 hours', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-t');
    expect(within(drawer).getByLabelText('Rows per batch').closest('[hidden]')).not.toBeNull(); // the section starts closed
    await openSection(user, drawer, 'Batch');
    const takes = within(drawer).getByRole('switch', { name: 'Takes batch jobs' });
    expect(takes.getAttribute('aria-checked')).toBe('true');
    expect((within(drawer).getByLabelText('Rows per batch') as HTMLInputElement).value).toBe('100');
    const window = within(drawer).getByLabelText('Completion window');
    await user.type(window, '200');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(footerOf(drawer).textContent).toContain('Completion window: at most 168 hours.');
    expect(window.getAttribute('aria-invalid')).toBe('true');
    expect(puts(writes)).toHaveLength(0);

    await retype(user, window, '48');
    await review(user, drawer);
    expect(specOf(puts(writes)[0]).batch).toEqual({ max_rows: 100, window_hours: 48 });
    await user.click(button(drawer, 'Back'));

    await user.click(takes);
    expect(within(drawer).queryByLabelText('Rows per batch')).toBeNull();
    await review(user, drawer);
    const off = { adapter: 'openai', base_url: 'https://fake-t.example.com/v1' };
    expect(specOf(puts(writes)[1])).toEqual(off);
    expect(linesOf(drawer)).toEqual(said(VENDORS[4].spec, off));
    expect(linesOf(drawer)).toEqual(['Turns off batch jobs.']);
  });

  it('says in the review that batch jobs turn on, with no batch field set and next to another change', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-b');
    await user.selectOptions(within(drawer).getByLabelText('Fast mode'), 'provider_options');
    await openSection(user, drawer, 'Batch');
    await user.click(within(drawer).getByRole('switch', { name: 'Takes batch jobs' }));
    await review(user, drawer);
    const after = { ...VENDORS[1].spec as object, dialect: { speed: 'provider_options' }, batch: {} };
    expect(specOf(puts(writes)[0])).toEqual(after);
    expect(linesOf(drawer)).toEqual(['Sets the speed dialect to provider_options.', 'Turns on batch jobs.']);
    expect(linesOf(drawer)).toEqual(said(VENDORS[1].spec, after));
  });

  it('writes the openai batch fields, and refuses them for the anthropic batch API', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-t');
    await openSection(user, drawer, 'Batch');
    await user.type(within(drawer).getByLabelText('Upload path'), '/files/upload');
    await user.type(within(drawer).getByLabelText('Upload purpose'), 'batch_jobs');
    await user.type(within(drawer).getByLabelText('File name field'), 'file');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(footerOf(drawer).textContent).toContain('File name field: not file or purpose, which the upload already sends.');
    await retype(user, within(drawer).getByLabelText('File name field'), 'filename');
    await review(user, drawer);
    expect(specOf(puts(writes)[0]).batch).toEqual({ max_rows: 100, upload_path: '/files/upload', file_purpose: 'batch_jobs', file_name_field: 'filename' });
    await user.click(button(drawer, 'Back'));

    await user.selectOptions(within(drawer).getByLabelText('Batch API'), 'anthropic');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(footerOf(drawer).textContent).toContain('Upload path: only the openai batch API takes it. Pick openai as the batch API, or clear it.');
    expect(puts(writes)).toHaveLength(1);
  });

  it('says in the hint and the review that batch jobs skip Batch entries on a vendor with batch off, naming the models', async () => {
    // The server takes the write: batch jobs then skip the entries (internal/batch/targets.go).
    const model = (name: string, lane: string) => ({
      ...obj(name, { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-t', vendor_model: 'm', lane }] }] }), kind: 'model',
    });
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({
      routes: routes(writes, { models: [model('large-1', 'batch'), model('large-2', 'batch'), model('small-1', 'sync')] }), hash: '#/vendors',
    });
    const drawer = await openEdit(user, 'fake-t');
    expect(within(drawer).getByText(/Without it, batch jobs skip this vendor's Batch entries in a model's route\./)).toBeTruthy();
    await openSection(user, drawer, 'Batch');
    await user.click(within(drawer).getByRole('switch', { name: 'Takes batch jobs' }));
    await review(user, drawer);
    expect(drawer.querySelector('.oe-notice')?.textContent).toBe(
      "Models large-1, large-2 have Batch entries on fake-t. With batch off, batch jobs skip them: move them to another vendor or lane in each model's route, or keep batch on.",
    );
    expect(linesOf(drawer)).toEqual(said(VENDORS[4].spec, { adapter: 'openai', base_url: 'https://fake-t.example.com/v1' }));

    // A vendor no route sends batch jobs to gets no warning.
    cleanup();
    const again = renderWithApp({ routes: routes([], { models: [model('small-1', 'sync')] }), hash: '#/vendors' });
    const other = await openEdit(again.user, 'fake-t');
    await openSection(again.user, other, 'Batch');
    await again.user.click(within(other).getByRole('switch', { name: 'Takes batch jobs' }));
    await review(again.user, other);
    expect(other.querySelector('.oe-notice')).toBeNull();
  });

  it('edits the catalog block and removes it when it is empty', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-b');
    await openSection(user, drawer, 'Catalog');
    await user.type(within(drawer).getByLabelText('Provider'), 'demo-b');
    await user.selectOptions(within(drawer).getByLabelText('Prices'), 'manual');
    await user.click(button(drawer, 'Add a template'));
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(footerOf(drawer).textContent).toContain('Id template 1: name at least one lab.');
    const labs = within(drawer).getByRole('combobox', { name: 'Labs 1' });
    await user.type(labs, 'acme');
    await user.keyboard('{Enter}');
    await user.type(within(drawer).getByRole('textbox', { name: 'Template 1' }), 'b-{{model}');
    await review(user, drawer);
    const catalog = { provider: 'demo-b', prices: 'manual', templates: [{ labs: ['acme'], template: 'b-{model}' }] };
    expect(specOf(puts(writes)[0]).catalog).toEqual(catalog);
    expect(linesOf(drawer)).toEqual(said(VENDORS[1].spec, { ...VENDORS[1].spec as object, catalog }));
    await user.click(button(drawer, 'Back'));

    await user.clear(within(drawer).getByLabelText('Provider'));
    await user.selectOptions(within(drawer).getByLabelText('Prices'), 'catalog');
    await user.click(button(drawer, 'Remove row 1'));
    // The form is the stored vendor again, with no catalog block: there is nothing to review.
    expect(button(drawer, 'Review changes').disabled).toBe(true);
    expect(VENDORS[1].spec).toEqual({ adapter: 'openai', base_url: 'https://fake-b.example.com/v1', key_ref: 'fake-b-key' });
  });

  it('holds the review for a lab typed but not added, and says it once, under that row', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-b');
    await openSection(user, drawer, 'Catalog');
    await user.click(button(drawer, 'Add a template'));
    const labs = within(drawer).getByRole('combobox', { name: 'Labs 1' }) as HTMLInputElement;
    await user.type(labs, 'acme');
    await user.type(within(drawer).getByRole('textbox', { name: 'Template 1' }), 'b-{{model}');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const words = 'Press Enter to add "acme", or clear it.';
    expect(footerOf(drawer).textContent).toContain(words);
    const templates = drawer.querySelector('[data-field="catalog.templates"]') as HTMLElement;
    expect(within(templates).getAllByText(words)).toHaveLength(1);
    expect(templates.querySelector(':scope > .field-err')?.textContent).not.toContain(words);
    expect(document.activeElement).toBe(labs);
    expect(puts(writes)).toHaveLength(0);
    await user.keyboard('{Enter}');
    expect(labs.value).toBe('');
    expect(within(templates).queryByText(words)).toBeNull();
    await review(user, drawer);
    expect(specOf(puts(writes)[0]).catalog).toEqual({ templates: [{ labs: ['acme'], template: 'b-{model}' }] });
  });

  it("sets the vendor's own upstream rules, and leaves a kind on the project's rule out", async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-b');
    await openSection(user, drawer, 'Upstream changes');
    const price = within(drawer).getByLabelText('Price changes') as HTMLSelectElement;
    expect(price.value).toBe('-');
    expect([...price.options].map((o) => o.textContent)).toEqual(["The project's rule", 'Apply automatically', 'Ask me in the inbox', 'Ignore']);
    await user.selectOptions(price, 'auto');
    await user.selectOptions(within(drawer).getByLabelText('New models'), 'ignore');
    await review(user, drawer);
    expect(specOf(puts(writes)[0]).upstream).toEqual({ price_change: 'auto', new_model: 'ignore' });
    await user.click(button(drawer, 'Back'));

    await user.selectOptions(price, '-');
    await user.selectOptions(within(drawer).getByLabelText('New models'), '-');
    // Both kinds are on the project's rule again, as stored: there is nothing to review.
    expect(button(drawer, 'Review changes').disabled).toBe(true);
    expect(puts(writes)).toHaveLength(1);
  });

  it('says every problem at once, and marks each field', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-b');
    await user.clear(within(drawer).getByLabelText('Base URL'));
    await addRow(user, drawer, 'Add header', 'Header', 'Value', 'X-Bobr-Op', 'one');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(footerOf(drawer).textContent).toContain("Base URL: enter where bobr sends this vendor's calls");
    expect(footerOf(drawer).textContent).toContain('1 more problem to fix.');
    expect(within(drawer).getByLabelText('Base URL').getAttribute('aria-invalid')).toBe('true');
    expect(drawer.querySelector('[data-field="headers"] .field-err')?.textContent).toContain('bobr sets the X-Bobr-* headers itself');
    expect(document.activeElement).toBe(within(drawer).getByLabelText('Base URL'));
    expect(puts(writes)).toHaveLength(0);
  });

  it('opens a closed section that holds a problem, and puts the focus in its field', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-t');
    await openSection(user, drawer, 'Batch');
    await user.type(within(drawer).getByLabelText('Completion window'), '200');
    await user.click(button(drawer, 'Batch'));
    // A closed fold keeps its fields drawn, hidden, so they keep what was typed.
    expect(within(drawer).getByLabelText('Completion window').closest('[hidden]')).not.toBeNull();
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const window = await within(drawer).findByLabelText('Completion window');
    await waitFor(() => expect(document.activeElement).toBe(window));
    expect(window.getAttribute('aria-invalid')).toBe('true');
    expect(puts(writes)).toHaveLength(0);
  });

  it("gives a new mapped vendor's first call type and sample a form, and creates them", async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openNew(user);
    await user.type(within(drawer).getByLabelText('Name'), 'judge-a');
    await user.selectOptions(within(drawer).getByLabelText('Adapter'), 'mapped');
    await user.type(within(drawer).getByLabelText('Base URL'), 'https://judge.example.com');
    expectFormFirst(drawer);
    const types = within(drawer).getByRole('region', { name: 'Call types' });
    expect(within(types).getByText(/req is the request your app sent to bobr/)).toBeTruthy();
    expect(within(types).getByText('No call types yet.')).toBeTruthy();

    // Review before a call type says what is missing, and sends nothing.
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    expect(footerOf(drawer).textContent).toContain('Add a call type: a mapped vendor needs at least one.');
    expect(puts(writes)).toHaveLength(0);

    const pick = within(types).getByLabelText('Call type to add') as HTMLSelectElement;
    expect([...pick.options].map((o) => o.value)).toEqual(['chat', 'embedding', 'rerank', 'transcription', 'ocr', 'image', 'evaluation']);
    await user.selectOptions(pick, 'evaluation');
    await user.click(button(types, 'Add a call type'));
    const block = within(types).getByRole('group', { name: 'Evaluation' });
    await waitFor(() => expect(document.activeElement).toBe(within(block).getByLabelText('Method')));
    expect((within(block).getByLabelText('Method') as HTMLSelectElement).value).toBe('POST');
    expect([...pick.options].map((o) => o.value)).not.toContain('evaluation');

    // The path is checked as the server checks it, and the expressions and a sample are asked for.
    await user.type(within(block).getByLabelText('Path'), '//score');
    await user.type(within(block).getByLabelText('Refuse expression'), '""');
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    // The footer says the first problem and how many more; each problem is said under its own field.
    const footer = footerOf(drawer).textContent!;
    expect(footer).toContain('Evaluation: start the path with one /, not two');
    expect(footer).toContain('4 more problems to fix.');
    expect(within(block).getByText('Evaluation: write the request expression.')).toBeTruthy();
    expect(within(block).getByText('Evaluation: write the response expression.')).toBeTruthy();
    expect(within(block).getByText(/^Evaluation: a refuse expression needs a usage expression/)).toBeTruthy();
    expect(within(block).getByText('Evaluation needs at least one sample: add one with Add a sample.')).toBeTruthy();
    expect(within(block).getByLabelText('Path').getAttribute('aria-invalid')).toBe('true');
    expect(puts(writes)).toHaveLength(0);

    await retype(user, within(block).getByLabelText('Path'), '/score');
    await user.type(within(block).getByLabelText('Request expression'), 'req');
    await user.type(within(block).getByLabelText('Response expression'), 'resp.body');
    await user.type(within(block).getByLabelText('Usage expression'), 'resp.body.usage');
    await user.click(button(block, 'Add a sample to Evaluation'));
    const request = within(block).getByLabelText('Sample 1 request') as HTMLTextAreaElement;
    expect(request.closest('[data-code-field]')).toBeTruthy();
    expect(request.value).toBe('{}');
    await user.clear(request);
    await user.click(request);
    await user.paste('{"items": [{"id": "a", "text": "hello"}]}');
    const response = within(block).getByLabelText('Sample 1 response');
    await user.clear(response);
    await user.click(response);
    await user.paste('{"results": []}');

    const spec = {
      adapter: 'mapped', base_url: 'https://judge.example.com',
      mapping: { evaluation: { path: '/score', request: 'req', response: 'resp.body', usage: 'resp.body.usage', refuse: '""' } },
      samples: [{ type: 'evaluation', request: { items: [{ id: 'a', text: 'hello' }] }, response: { results: [] } }],
    };
    await reviewNew(user, drawer);
    expect(linesOf(drawer)).toEqual(said(undefined, spec));
    await save(user, drawer, 'Create vendor');
    await waitFor(() => expect(puts(writes)).toHaveLength(2));
    expect(specOf(puts(writes)[1])).toEqual(spec);
  });

  it('adds a call type to a stored mapped vendor, and removes one with the samples that go with it', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-a');
    const types = within(drawer).getByRole('region', { name: 'Call types' });
    await user.selectOptions(within(types).getByLabelText('Call type to add'), 'chat');
    await user.click(button(types, 'Add a call type'));
    const chat = within(types).getByRole('group', { name: 'Chat' });
    await user.type(within(chat).getByLabelText('Path'), '/chat');
    await user.type(within(chat).getByLabelText('Request expression'), 'req');
    await user.type(within(chat).getByLabelText('Response expression'), 'resp.body');
    await user.click(button(chat, 'Add a sample to Chat'));
    await user.click(button(within(types).getByRole('group', { name: 'Evaluation' }), 'Remove call type Evaluation'));
    expect(within(types).queryByRole('group', { name: 'Evaluation' })).toBeNull();
    // The chat sample was sample 2; with Evaluation's sample gone it is sample 1.
    expect(within(chat).getByLabelText('Sample 1 request')).toBeTruthy();

    const after = { ...MAPPED, mapping: { chat: { path: '/chat', request: 'req', response: 'resp.body' } }, samples: [{ type: 'chat', request: {}, response: {} }] };
    await review(user, drawer);
    expect(linesOf(drawer)).toEqual(said(MAPPED, after));
    await save(user, drawer);
    await waitFor(() => expect(puts(writes)).toHaveLength(2));
    expect(specOf(puts(writes)[1])).toEqual(after);
  });

  it('keeps a mapped vendor from leaving the mapped adapter while it holds call types, and lets it once they are removed', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-a');
    await user.selectOptions(within(drawer).getByLabelText('Adapter'), 'openai');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(footerOf(drawer).textContent).toContain(
      "Adapter: this vendor's call types and samples work only with the mapped adapter. Pick mapped again, or remove each call type under Call types.",
    );
    // The call types stay in view, so the person can remove them here.
    const evaluation = within(drawer).getByRole('group', { name: 'Evaluation' });
    expect(puts(writes)).toHaveLength(0);

    await user.click(button(evaluation, 'Remove call type Evaluation'));
    expect(within(drawer).queryByRole('region', { name: 'Call types' })).toBeNull();
    await review(user, drawer);
    const { mapping: _mapping, samples: _samples, ...rest } = MAPPED;
    expect(specOf(puts(writes)[0])).toEqual({ ...rest, adapter: 'openai' });
  });

  it('deletes a vendor from the More menu with an optional note, and shows a refusal as the server words it', async () => {
    const writes: ApiRequest[] = [];
    const del: FixtureRoute['reply'] = (_req, m) => (m![1] === 'fake-c'
      ? { status: 409, body: { error: { code: 'in_use', message: 'vendor fake-c is used by models large-1, small-1' } } }
      : { body: { change: { id: 100, kind: 'vendor', name: m![1], version: 2, before: {}, after: null } } });
    const { user } = renderWithApp({ routes: routes(writes, { del }), hash: '#/vendors' });
    let drawer = await openEdit(user, 'fake-b');
    await user.click(button(drawer, 'More'));
    await user.click(await screen.findByRole('menuitem', { name: /Delete vendor/ }));
    let confirm = await screen.findByRole('dialog', { name: 'Delete vendor fake-b?' });
    expect(within(confirm).getByLabelText('Note (optional)')).toBeTruthy();
    await user.click(button(confirm, 'Delete vendor'));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'vendor fake-b' })).toBeNull());
    const gone = writes.find((w) => w.method === 'DELETE')!;
    expect(gone.path).toBe('/admin/v1/objects/vendor/fake-b');
    expect(gone.query.get('expected_version')).toBe('1');
    expect(gone.headers['X-Bobr-Reason']).toBeUndefined();

    drawer = await openEdit(user, 'fake-c');
    await user.click(button(drawer, 'More'));
    await user.click(await screen.findByRole('menuitem', { name: /Delete vendor/ }));
    confirm = await screen.findByRole('dialog', { name: 'Delete vendor fake-c?' });
    await user.type(within(confirm).getByLabelText('Note (optional)'), 'Tidy up');
    await user.click(button(confirm, 'Delete vendor'));
    expect(await within(confirm).findByText('vendor fake-c is used by models large-1, small-1')).toBeTruthy();
    expect(writes.filter((w) => w.method === 'DELETE').at(-1)!.headers['X-Bobr-Reason']).toBe('Tidy up');
  });

  it("opens on the Privacy section from the list's row menu", async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'More for vendor fake-b' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Privacy' }));
    const drawer = await screen.findByRole('dialog', { name: 'vendor fake-b' });
    const zdr = await within(drawer).findByLabelText('Zero data retention');
    await waitFor(() => expect(document.activeElement).toBe(zdr));
  });

  it('keeps the focus on the Privacy section when the app runs in StrictMode, as main.tsx renders it', async () => {
    // In development React runs a new drawer's effects twice; the drawer's own first focus must not take
    // the focus back from the Privacy section on the second run.
    history.replaceState(null, '', '/#/vendors');
    sessionStorage.clear();
    localStorage.clear();
    setTransport(fixtureTransport([...routes([]), ...baseFixtures()]));
    const user = userEvent.setup();
    render(<StrictMode><App /></StrictMode>);
    await user.click(await screen.findByRole('button', { name: 'More for vendor fake-b' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Privacy' }));
    const drawer = await screen.findByRole('dialog', { name: 'vendor fake-b' });
    const zdr = await within(drawer).findByLabelText('Zero data retention');
    await waitFor(() => expect(document.activeElement).toBe(zdr));
  });

  it('copies the stored vendor as JSON from the More menu and shows no JSON on screen', async () => {
    // user-event's setup puts a clipboard stub on navigator, as Observability.test.tsx reads it.
    const { user } = renderWithApp({ routes: routes([]), hash: '#/vendors' });
    const drawer = await openEdit(user, 'fake-b');
    await user.click(button(drawer, 'More'));
    await user.click(await screen.findByRole('menuitem', { name: /Copy as JSON/ }));
    await waitFor(async () => expect(JSON.parse(await navigator.clipboard.readText())).toEqual(VENDORS[1].spec));
    expect(drawer.textContent).not.toContain('"adapter"');
  });

  it('gives no way to add or edit a vendor below the admin role', async () => {
    renderWithApp({ routes: [signedInAs('change'), ...routes([])], hash: '#/vendors' });
    expect(await screen.findByText('fake-b')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'New vendor' })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Edit (privacy of )?vendor/ })).toBeNull();
  });
});
