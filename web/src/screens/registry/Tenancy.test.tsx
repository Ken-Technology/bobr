// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { describeChange } from '../../lib/describeChange';

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

type Objects = Record<string, ReturnType<typeof obj>[]>;

const PRIVATE = {
  group: 'support', type: 'chat',
  settings: { model: 'private-1', privacy: { regions: ['eu'] }, picks: { models: [{ model: 'alt-1' }, { model: 'own-1', own_key: true }] } },
};

const OBJECTS: Objects = {
  vendor: [
    obj('vendor', 'fake-z', {
      adapter: 'openai', base_url: 'https://fake-z.example.com/v1',
      privacy: { zdr: 'account', no_training: 'account', regions: ['eu-west-1'], evidence: 'test DPA, section 4' },
    }),
    obj('vendor', 'fake-r', {
      adapter: 'openai', base_url: 'https://fake-r.example.com/v1',
      privacy: { zdr: 'request', no_training: 'request', regions: ['us'], request: { body: { zdr: true } } },
    }),
    obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' }),
  ],
  model: [
    obj('model', 'private-1', {
      types: ['chat'],
      route: [{ vendors: [
        { vendor: 'fake-a', vendor_model: 'a-private' },
        { vendor: 'fake-z', vendor_model: 'z-private', privacy: { regions: ['eu-west-1'] } },
      ] }],
    }),
  ],
  group: [obj('group', 'support', { settings: { privacy: { zdr: true } } })],
  operation: [obj('operation', 'support.private', PRIVATE)],
  override: [],
  settings: [],
};

const NO_CHECK = { requirements: [], unmet: [] };

function routes(writes: ApiRequest[], objects: Objects = OBJECTS): FixtureRoute[] {
  return [
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z]+)$/, reply: (_req, m) => ({ body: objects[m![1]] ?? [] }) },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/([a-z]+)\/([a-z0-9._-]+)$/,
      reply: (req, m) => {
        writes.push(req);
        const body = JSON.parse(req.body!);
        const current = objects[m![1]]?.find((o) => o.name === m![2]);
        if (body.expected_version !== (current?.version ?? 0)) {
          return { status: 409, body: { error: { code: 'conflict', message: 'the object changed' } } };
        }
        const version = (current?.version ?? 0) + 1;
        return {
          body: {
            object: { ...obj(m![1], m![2], body.spec, version) },
            change: {
              id: req.query.get('dry_run') === 'true' ? 0 : 99, project: 'demo', kind: m![1], name: m![2], version,
              before: current?.spec ?? null, after: body.spec, reason: req.headers['X-Bobr-Reason'],
              actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
    { method: 'GET', path: '/admin/v1/privacy/check', reply: () => ({ body: NO_CHECK }) },
  ];
}

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// rowOf is the list row that holds text.
const rowOf = (text: string) => screen.getByText(text).closest('.rg-tr') as HTMLElement;

// card is the operation's "Privacy and picks" card.
const card = async () => (await screen.findByText('Privacy and picks')).closest('.card') as HTMLElement;

// rowIn is what a key-value row of the card says, label left out.
const rowIn = (c: HTMLElement, label: string) => {
  const dt = within(c).getByText(label, { selector: 'dt' });
  return dt.parentElement as HTMLElement;
};

// specOfEditor is the JSON the open spec editor holds.
const specOfEditor = () => JSON.parse((screen.getByLabelText('Spec') as HTMLTextAreaElement).value);

describe('tenancy: vendor badges', () => {
  it('shows privacy badges on vendors, with evidence on hover', async () => {
    renderWithApp({ routes: routes([]), hash: '#/vendors' });
    expect(await screen.findByText('fake-z')).toBeTruthy();
    const z = rowOf('fake-z');
    expect(within(z).getByText('ZDR account').getAttribute('title')).toBe('Evidence: test DPA, section 4');
    expect(within(z).getByText('no training account').getAttribute('title')).toBe('Evidence: test DPA, section 4');
    expect(within(z).getByText('region eu-west-1')).toBeTruthy();
    const r = rowOf('fake-r');
    expect(within(r).getByText('ZDR on request')).toBeTruthy();
    expect(within(r).getByText('no training on request')).toBeTruthy();
    expect(within(r).getByText('region us')).toBeTruthy();
    expect(within(rowOf('fake-a')).getByText('None declared')).toBeTruthy();
    expect(screen.getByText('Privacy', { selector: '.th > span' })).toBeTruthy();
    // A phone hides the column heads and puts privacy on its own line, so the cell says what it is; the
    // desktop hides that label under its Privacy head.
    expect(rowOf('fake-a').querySelector('.rg-priv')?.textContent).toBe('Privacy:None declared');
    expect(within(z).getByText('Privacy:').className).toBe('rg-priv-l');
  });

  it('shows a route entry\'s own claims', async () => {
    renderWithApp({ routes: routes([]), hash: '#/models/private-1' });
    const z = (await screen.findByText('z-private')).closest('.vrow') as HTMLElement;
    expect(within(z).getByText('region eu-west-1')).toBeTruthy();
    const a = screen.getByText('a-private').closest('.vrow') as HTMLElement;
    expect(a.querySelector('.pill')).toBeNull();
    expect(within(a).queryByText('None declared')).toBeNull();
  });
});

describe('tenancy: vendor privacy form', () => {
  it('edits a vendor\'s privacy through the spec editor', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'Edit privacy of vendor fake-a' }));
    expect(screen.getByText('Privacy of fake-a', { selector: '.ph-t' })).toBeTruthy();
    expect(screen.queryByLabelText('Request body')).toBeNull(); // only for an on-request claim
    await user.selectOptions(screen.getByLabelText('Zero data retention'), 'account');
    await user.type(screen.getByLabelText('Evidence'), 'test DPA');
    await user.type(screen.getByLabelText('Regions'), 'eu-west-1');
    await user.click(screen.getByRole('button', { name: 'Continue' }));

    expect(screen.getByText('Edit vendor fake-a', { selector: '.ph-t' })).toBeTruthy();
    expect(screen.queryByText('Privacy of fake-a', { selector: '.ph-t' })).toBeNull();
    const privacy = { zdr: 'account', regions: ['eu-west-1'], evidence: 'test DPA' };
    expect(specOfEditor()).toEqual({ adapter: 'openai', base_url: 'https://fake-a.example.com/v1', privacy });
    expect(writes).toHaveLength(0);

    await user.type(screen.getByLabelText('Note (optional)'), 'signed the DPA');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].path).toBe('/admin/v1/objects/vendor/fake-a');
    expect(writes[0].query.get('dry_run')).toBe('true');
    const dry = JSON.parse(writes[0].body!);
    expect(dry.expected_version).toBe(1);
    expect(dry.spec.privacy).toEqual(privacy);
    expect(await screen.findByText('privacy.zdr: set to account')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[1].query.get('dry_run')).toBeNull();
    expect(writes[1].headers['X-Bobr-Reason']).toBe('signed the DPA');
    expect(JSON.parse(writes[1].body!)).toEqual(dry);
    await waitFor(() => expect(screen.queryByLabelText('Spec')).toBeNull());
  });

  it('starts from the vendor\'s privacy, writes the request fields, and drops privacy when nothing is set', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'Edit privacy of vendor fake-r' }));
    expect((screen.getByLabelText('Zero data retention') as HTMLSelectElement).value).toBe('request');
    expect((screen.getByLabelText('Regions') as HTMLInputElement).value).toBe('us');
    expect(JSON.parse((screen.getByLabelText('Request body') as HTMLTextAreaElement).value)).toEqual({ zdr: true });
    await user.clear(screen.getByLabelText('Regions'));
    await user.type(screen.getByLabelText('Regions'), 'us-east-1, us-west-2 ');
    await user.click(screen.getByRole('button', { name: 'Continue' }));
    expect(specOfEditor().privacy).toEqual({
      zdr: 'request', no_training: 'request', regions: ['us-east-1', 'us-west-2'], request: { body: { zdr: true } },
    });

    await user.keyboard('{Escape}');
    await user.click(screen.getByRole('button', { name: 'Edit privacy of vendor fake-r' }));
    await user.selectOptions(screen.getByLabelText('Zero data retention'), '');
    await user.selectOptions(screen.getByLabelText('No training'), '');
    await user.clear(screen.getByLabelText('Regions'));
    expect(screen.queryByLabelText('Request body')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Continue' }));
    expect(specOfEditor()).toEqual({ adapter: 'openai', base_url: 'https://fake-r.example.com/v1' });
  });

  it('a bad request object stays in the form', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'Edit privacy of vendor fake-a' }));
    await user.selectOptions(screen.getByLabelText('Zero data retention'), 'request');
    await user.type(screen.getByLabelText('Request body'), 'not json');
    await user.click(screen.getByRole('button', { name: 'Continue' }));
    expect(screen.getByText(/Write a JSON object/)).toBeTruthy();
    expect(screen.getByText('Privacy of fake-a', { selector: '.ph-t' })).toBeTruthy();
    expect(screen.queryByLabelText('Spec')).toBeNull();
    expect(writes).toHaveLength(0);
  });

  it('the server\'s refusal shows in the editor', async () => {
    const writes: ApiRequest[] = [];
    const refuse: FixtureRoute = {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\//,
      reply: (req) => {
        writes.push(req);
        return { status: 400, body: { error: { code: 'invalid', message: 'privacy.evidence: an account claim needs evidence' } } };
      },
    };
    const { user } = renderWithApp({ routes: [refuse, ...routes([])], hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'Edit privacy of vendor fake-a' }));
    await user.selectOptions(screen.getByLabelText('Zero data retention'), 'account');
    await user.click(screen.getByRole('button', { name: 'Continue' }));
    await user.type(screen.getByLabelText('Note (optional)'), 'claim zdr');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('privacy.evidence: an account claim needs evidence')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Save' }).hasAttribute('disabled')).toBe(true);
    expect(writes).toHaveLength(1);
    expect(writes[0].query.get('dry_run')).toBe('true');
  });

  it('a read user sees badges and no edit control', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...routes([])], hash: '#/vendors' });
    expect(await screen.findByText('ZDR account')).toBeTruthy();
    expect(screen.getByText('no training on request')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /privacy|edit/i })).toBeNull();

    window.location.hash = '#/operations/support.private';
    const c = await card();
    expect(within(c).getByText('zdr, region=eu')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit privacy and picks of support.private' })).toBeNull();
    expect(screen.queryByRole('button', { name: /edit/i })).toBeNull();
  });
});

describe('tenancy: the operation card', () => {
  it('the operation card narrows and lists picks', async () => {
    renderWithApp({ routes: routes([]), hash: '#/operations/support.private' });
    const c = await card();
    const requires = rowIn(c, 'Requires');
    expect(within(requires).getByText('zdr, region=eu')).toBeTruthy();
    expect(within(requires).getByText('zdr from group')).toBeTruthy();
    expect(within(requires).getByText('region=eu from the operation')).toBeTruthy();
    const picks = rowIn(c, 'Callers may pick');
    expect(within(picks).getByText("private-1 (the operation's model), alt-1, own-1 (own key only)")).toBeTruthy();
    expect(within(picks).getByText('from the operation')).toBeTruthy();
    const keys = rowIn(c, 'Tenant keys');
    expect(within(keys).getByText('use (the default)')).toBeTruthy();
    expect(within(keys).getByText(/A tenant's own key first/)).toBeTruthy();
    expect(within(keys).getByText("Each key's mode is set on the Tenants screen.")).toBeTruthy();
    expect(within(c).getByText('Tenant overrides can require more for their tenant.')).toBeTruthy();
    expect(await within(c).findByText('No requirement to check.')).toBeTruthy();
    expect(within(c).getByRole('button', { name: 'Edit privacy and picks of support.private' })).toBeTruthy();
  });

  it('says when nothing is required and nothing may be picked, and names the tenant_keys level', async () => {
    const plain: Objects = {
      ...OBJECTS,
      group: [obj('group', 'support', { settings: { tenant_keys: 'off' } })],
      operation: [obj('operation', 'support.private', { group: 'support', type: 'chat', settings: { model: 'private-1' } })],
    };
    renderWithApp({ routes: routes([], plain), hash: '#/operations/support.private' });
    const c = await card();
    expect(within(rowIn(c, 'Requires')).getByText('Nothing')).toBeTruthy();
    expect(within(rowIn(c, 'Callers may pick')).getByText("No picks: calls run the operation's model")).toBeTruthy();
    const keys = rowIn(c, 'Tenant keys');
    expect(within(keys).getByText('off')).toBeTruthy();
    expect(within(keys).getByText('Tenant keys are ignored.')).toBeTruthy();
    expect(within(keys).getByText('from group')).toBeTruthy();
  });

  it('says an empty list turns picks off, with its level', async () => {
    const off: Objects = {
      ...OBJECTS,
      operation: [obj('operation', 'support.private', { ...PRIVATE, settings: { ...PRIVATE.settings, picks: { models: [] } } })],
    };
    renderWithApp({ routes: routes([], off), hash: '#/operations/support.private' });
    const picks = rowIn(await card(), 'Callers may pick');
    expect(within(picks).getByText("No picks: calls run the operation's model")).toBeTruthy();
    expect(within(picks).getByText('from the operation')).toBeTruthy();
  });

  it('reads a stored picks: {} (models null) as picks off, at any level', async () => {
    // The server stores picks: {} as {"models": null}; set on the group, every operation in it reads it.
    const stored: Objects = {
      ...OBJECTS,
      group: [obj('group', 'support', { settings: { privacy: { zdr: true }, picks: { models: null } } })],
      operation: [obj('operation', 'support.private', { group: 'support', type: 'chat', settings: { model: 'private-1' } })],
    };
    renderWithApp({ routes: routes([], stored), hash: '#/operations/support.private' });
    const picks = rowIn(await card(), 'Callers may pick');
    expect(within(picks).getByText("No picks: calls run the operation's model")).toBeTruthy();
    expect(within(picks).getByText('from group')).toBeTruthy();
  });

  it('shows a check whose lists come back null without breaking the page', async () => {
    const check: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/privacy/check',
      reply: () => ({
        body: {
          requirements: [{ scope: 'operation support.private', need: 'zdr', met_by: null }],
          unmet: [{ override: 'eu-tenant', operation: 'support.private', need: 'region=eu', reasons: null }],
        },
      }),
    };
    renderWithApp({ routes: [check, ...routes([])], hash: '#/operations/support.private' });
    const c = await card();
    const met = await within(c).findByText('operation support.private: zdr, met by no vendor');
    expect(met.classList.contains('rg-warn')).toBe(true);
    expect(within(c).getByText(/^Override eu-tenant: region=eu - no vendor meets it/)).toBeTruthy();
  });

  it('the operation card shows the privacy check', async () => {
    const check: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/privacy/check',
      reply: () => ({
        body: {
          requirements: [{ scope: 'operation support.private', need: 'zdr', met_by: ['fake-z'] }],
          unmet: [{ override: 'eu-tenant', operation: 'support.private', need: 'region=eu', reasons: ['fake-z (region: eu-west-1 is not in eu)'] }],
        },
      }),
    };
    const { calls } = renderWithApp({ routes: [check, ...routes([])], hash: '#/operations/support.private' });
    const c = await card();
    expect(await within(c).findByText('operation support.private: zdr, met by fake-z')).toBeTruthy();
    const unmet = within(c).getByText(/^Override eu-tenant/);
    expect(unmet.textContent).toBe('Override eu-tenant: region=eu - no vendor meets it (fake-z (region: eu-west-1 is not in eu))');
    expect(unmet.classList.contains('rg-warn')).toBe(true);
    expect(within(c).queryByText('No requirement to check.')).toBeNull();
    const asked = calls.find((x) => x.path === '/admin/v1/privacy/check')!;
    expect(asked.query.get('operation')).toBe('support.private');
  });

  it("names the operation for an unmet pair of its own requirement", async () => {
    const check: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/privacy/check',
      reply: () => ({
        body: {
          requirements: [{ scope: 'operation support.private', need: 'zdr', met_by: [] }],
          unmet: [{ override: '', operation: 'support.private', need: 'zdr', reasons: ['fake-a (zdr: not declared)'] }],
        },
      }),
    };
    renderWithApp({ routes: [check, ...routes([])], hash: '#/operations/support.private' });
    const c = await card();
    const unmet = await within(c).findByText(/^Operation support.private/);
    expect(unmet.textContent).toBe('Operation support.private: zdr - no vendor meets it (fake-a (zdr: not declared))');
  });

  it('the check not built yet', async () => {
    const stub: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/privacy/check',
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'GET /admin/v1/privacy/check is not built yet' } } }),
    };
    renderWithApp({ routes: [stub, ...routes([])], hash: '#/operations/support.private' });
    const c = await card();
    expect(await within(c).findByText('The privacy check is not built yet.')).toBeTruthy();
    expect(within(c).queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(within(rowIn(c, 'Requires')).getByText('zdr, region=eu')).toBeTruthy();
    expect(within(rowIn(c, 'Callers may pick')).getByText(/^private-1 \(the operation's model\)/)).toBeTruthy();
  });

  it('shows a failed check with a retry, in the card only', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/privacy/check',
      reply: () => (fail
        ? { status: 500, body: { error: { code: 'internal', message: 'The check failed.' } } }
        : { body: NO_CHECK }),
    };
    const { user } = renderWithApp({ routes: [flaky, ...routes([])], hash: '#/operations/support.private' });
    const c = await card();
    expect(await within(c).findByText('The check failed.')).toBeTruthy();
    expect(within(c).getByText('zdr, region=eu')).toBeTruthy();
    expect(screen.getByText('Settings', { selector: '.card-h h2' })).toBeTruthy(); // the rest of the page still shows
    fail = false;
    await user.click(within(c).getByRole('button', { name: 'Try again' }));
    expect(await within(c).findByText('No requirement to check.')).toBeTruthy();
  });
});

// said is what the review and the history say for a change, as describeChange words it, with the backticks
// ChangeLine draws as mono taken out.
const said = (kind: Parameters<typeof describeChange>[0], before: unknown, after: unknown) =>
  describeChange(kind, before, after).map((l) => l.replace(/`/g, ''));

describe('tenancy: the operation form', () => {
  const open = async (user: UserEvent) => {
    await user.click(await screen.findByRole('button', { name: 'Edit privacy and picks of support.private' }));
    const drawer = await screen.findByRole('dialog', { name: 'operation support.private' });
    expectFormFirst(drawer);
    // Opening the drawer clears what the last save said.
    expect(document.querySelector('.rg-done')?.textContent).toBe('');
    return drawer;
  };
  // save reviews the change and saves it with no note; it answers the review's lines.
  const save = async (user: UserEvent, drawer: HTMLElement) => {
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByText(/dry run/);
    const lines = [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent);
    expect(lines.length).toBeGreaterThan(0);
    expect(drawer.textContent).not.toMatch(/[{}]|"\w+":/);
    await user.click(within(drawer).getByRole('button', { name: 'Save operation' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    // The page says what was saved, and the card's Edit has the focus back.
    expect(screen.getByRole('status').textContent).toBe('Saved the privacy and picks of support.private.');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Edit privacy and picks of support.private' }));
    return lines;
  };
  const sw = (drawer: HTMLElement, name: string | RegExp) => within(drawer).getByRole('switch', { name }) as HTMLButtonElement;
  const sel = (drawer: HTMLElement, name: string) => within(drawer).getByRole('combobox', { name }) as HTMLSelectElement;
  const puts = (writes: ApiRequest[]) => writes.filter((w) => w.method === 'PUT');
  const bodyOf = (w: ApiRequest) => JSON.parse(w.body!) as { spec: { settings?: Record<string, unknown> }; expected_version: number };

  it('a change user tightens, and saves through a dry run with no note', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...routes(writes)], hash: '#/operations/support.private' });
    const drawer = await open(user);
    expect(within(drawer).getByText('Required above: zero data retention, from group support')).toBeTruthy();
    expect(sw(drawer, 'Require zero data retention').getAttribute('aria-checked')).toBe('false'); // the group requires it, the operation does not
    expect(sw(drawer, 'Require zero data retention').disabled).toBe(false);
    expect(sw(drawer, 'Require no training').disabled).toBe(false);
    expect(within(drawer).getByRole('button', { name: 'Remove eu' })).toBeTruthy();
    expect([...sel(drawer, 'Tenant keys').options].map((o) => o.value)).toEqual(['inherit', 'use', 'required', 'off']);
    // The drawer draws only this block: the model and the rest stay as they are.
    expect(within(drawer).queryByRole('combobox', { name: 'Model' })).toBeNull();

    await user.click(sw(drawer, 'Require no training'));
    await user.selectOptions(sel(drawer, 'Tenant keys'), 'required');
    const lines = await save(user, drawer);
    const [dry, real] = puts(writes);
    expect(lines).toEqual(said('operation', PRIVATE, bodyOf(real).spec));
    expect(dry.query.get('dry_run')).toBe('true');
    expect(real.query.has('dry_run')).toBe(false);
    expect(real.headers['X-Bobr-Reason'] ?? '').toBe('');
    expect(bodyOf(real)).toEqual({
      spec: { ...PRIVATE, settings: { ...PRIVATE.settings, privacy: { regions: ['eu'], no_training: true }, tenant_keys: 'required' } },
      expected_version: 1,
    });
  });

  it('keeps a change user from removing a requirement the operation sets', async () => {
    const strict: Objects = {
      ...OBJECTS,
      operation: [obj('operation', 'support.private', { ...PRIVATE, settings: { ...PRIVATE.settings, privacy: { zdr: true, regions: ['eu'] } } })],
    };
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...routes([], strict)], hash: '#/operations/support.private' });
    const drawer = await open(user);
    expect(sw(drawer, 'Require zero data retention').getAttribute('aria-checked')).toBe('true');
    expect(sw(drawer, 'Require zero data retention').disabled).toBe(true);
    expect(within(drawer).getByText('Removing a requirement needs the admin role.')).toBeTruthy();
    expect(sw(drawer, 'Require no training').disabled).toBe(false);
    expect(within(drawer).getByText('Adding a region or emptying the list needs the admin role.')).toBeTruthy();
  });

  it("shows the server's refusal when a change user loosens a requirement", async () => {
    const writes: ApiRequest[] = [];
    const refuse: FixtureRoute = {
      method: 'PUT', path: '/admin/v1/objects/operation/support.private',
      reply: (req) => {
        writes.push(req);
        return { status: 403, body: { error: { code: 'forbidden', message: 'loosening a privacy requirement needs the admin role' } } };
      },
    };
    const { user } = renderWithApp({ routes: [signedInAs('change'), refuse, ...routes([])], hash: '#/operations/support.private' });
    const drawer = await open(user);
    await user.click(within(drawer).getByRole('button', { name: 'Remove eu' }));
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const foot = drawer.querySelector('.oe-foot') as HTMLElement;
    expect((await within(foot).findByRole('alert')).textContent).toBe('loosening a privacy requirement needs the admin role');
    expect(writes).toHaveLength(1);
    expect(writes[0].query.get('dry_run')).toBe('true');
  });

  it('lets an admin remove a requirement, and drops an empty privacy', async () => {
    const writes: ApiRequest[] = [];
    const spec = { ...PRIVATE, settings: { ...PRIVATE.settings, privacy: { zdr: true } } };
    const strict: Objects = { ...OBJECTS, operation: [obj('operation', 'support.private', spec)] };
    const { user } = renderWithApp({ routes: routes(writes, strict), hash: '#/operations/support.private' });
    const drawer = await open(user);
    expect(sw(drawer, 'Require zero data retention').disabled).toBe(false);
    expect(within(drawer).queryByText('Removing a requirement needs the admin role.')).toBeNull();
    await user.click(sw(drawer, 'Require zero data retention'));
    const lines = await save(user, drawer);
    expect(lines).toEqual(said('operation', spec, bodyOf(puts(writes).at(-1)!).spec));
    const { settings } = bodyOf(puts(writes).at(-1)!).spec;
    expect(settings).toEqual({ model: 'private-1', picks: PRIVATE.settings.picks });
  });

  it('the list edits', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...routes(writes)], hash: '#/operations/support.private' });
    let drawer = await open(user);
    expect(sel(drawer, 'Models callers may pick').value).toBe('list');
    const list = () => within(drawer).getByRole('group', { name: 'Models callers may pick' });
    expect((within(list()).getByRole('combobox', { name: 'Model 1' }) as HTMLInputElement).value).toBe('alt-1');
    expect(sw(drawer, "Model 2 only on the tenant's own key").getAttribute('aria-checked')).toBe('true');
    await user.click(within(list()).getByRole('button', { name: 'Add a model' }));
    await user.click(within(list()).getByRole('combobox', { name: 'Model 3' }));
    await user.click(await screen.findByRole('option', { name: /^private-1/ }));
    let lines = await save(user, drawer);
    expect(lines).toEqual(said('operation', PRIVATE, bodyOf(puts(writes).at(-1)!).spec));
    expect(bodyOf(puts(writes).at(-1)!).spec.settings!.picks).toEqual({ models: [{ model: 'alt-1' }, { model: 'own-1', own_key: true }, { model: 'private-1' }] });

    drawer = await open(user);
    await user.click(within(list()).getByRole('button', { name: 'Remove row 2' }));
    await user.click(within(list()).getByRole('button', { name: 'Remove row 1' }));
    lines = await save(user, drawer);
    expect(lines).toEqual(said('operation', PRIVATE, bodyOf(puts(writes).at(-1)!).spec));
    expect(bodyOf(puts(writes).at(-1)!).spec.settings!.picks).toEqual({ models: [] });

    drawer = await open(user);
    await user.selectOptions(sel(drawer, 'Models callers may pick'), 'inherit');
    expect(within(drawer).queryByRole('group', { name: 'Models callers may pick' })).toBeNull();
    lines = await save(user, drawer);
    expect(lines).toEqual(said('operation', PRIVATE, bodyOf(puts(writes).at(-1)!).spec));
    expect(bodyOf(puts(writes).at(-1)!).spec.settings!.picks).toBeUndefined();
  });

  it('starts on Inherit when the operation sets no list', async () => {
    const writes: ApiRequest[] = [];
    const plain: Objects = {
      ...OBJECTS,
      operation: [obj('operation', 'support.private', { group: 'support', type: 'chat' })],
    };
    const { user } = renderWithApp({ routes: routes(writes, plain), hash: '#/operations/support.private' });
    const drawer = await open(user);
    expect(sel(drawer, 'Models callers may pick').value).toBe('inherit');
    await user.selectOptions(sel(drawer, 'Models callers may pick'), 'list');
    await user.click(within(drawer).getByRole('button', { name: 'Add a model' }));
    await user.click(within(drawer).getByRole('combobox', { name: 'Model 1' }));
    await user.click(await screen.findByRole('option', { name: /^private-1/ }));
    await user.selectOptions(sel(drawer, 'Tenant keys'), 'off');
    await save(user, drawer);
    expect(bodyOf(puts(writes).at(-1)!).spec).toEqual({
      group: 'support', type: 'chat', settings: { picks: { models: [{ model: 'private-1' }] }, tenant_keys: 'off' },
    });
  });
});

describe('tenancy: overrides', () => {
  it('project-wide overrides show', async () => {
    const withOverride: Objects = {
      ...OBJECTS,
      override: [
        obj('override', 't-eu', { tenant: 't-eu', settings: { privacy: { regions: ['eu'] } } }),
        obj('override', 't-other.search', { tenant: 't-other', group: 'search', settings: { thinking: 'low' } }),
      ],
    };
    renderWithApp({ routes: routes([], withOverride), hash: '#/operations/support.private' });
    expect(await screen.findByText('Overrides')).toBeTruthy();
    const rows = [...document.querySelectorAll('.rg-ov')].map((r) => r.textContent);
    expect(rows).toEqual(['Tenant t-eu for every operationprivacy: {"regions":["eu"]}Edit']);
  });
});
