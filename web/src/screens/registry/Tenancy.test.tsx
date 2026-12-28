// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { asReview, describeChange } from '../../lib/describeChange';
import { ADAPTERS } from './fixtures';

// rowText is a table row as a person reads it on a wide screen: its cells' text, without the column name a cell
// carries for a phone and a screen reader.
const rowText = (r: Element) => {
  const row = r.cloneNode(true) as Element;
  row.querySelectorAll('.dtbl-lbl').forEach((l) => l.remove());
  return row.textContent;
};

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
    { method: 'GET', path: '/admin/v1/adapters', reply: () => ({ body: ADAPTERS }) },
  ];
}

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// rowOf is the vendor list's row that holds text.
const rowOf = (text: string) => screen.getByText(text).closest('tr') as HTMLElement;

// card is the operation's "Privacy and picks" card.
const card = async () => (await screen.findByText('Privacy and picks')).closest('.card') as HTMLElement;

// rowIn is what a key-value row of the card says, label left out.
const rowIn = (c: HTMLElement, label: string) => {
  const dt = within(c).getByText(label, { selector: 'dt' });
  return dt.parentElement as HTMLElement;
};

describe('tenancy: vendor badges', () => {
  it('shows privacy badges on vendors, with evidence on hover', async () => {
    renderWithApp({ routes: routes([]), hash: '#/vendors' });
    expect(await screen.findByText('fake-z')).toBeTruthy();
    const z = rowOf('fake-z');
    expect(within(z).getByText('Zero retention').getAttribute('title')).toBe('zdr: account. Evidence: test DPA, section 4');
    // A row of the list is one line: the first claim is a pill, the rest a count whose tooltip and name say
    // them. The vendor's page shows every claim.
    expect(within(z).getByText('+2').getAttribute('title')).toBe('No training, Region eu-west-1');
    expect(within(z).getByText('+2').getAttribute('aria-label')).toBe('2 more privacy claims: No training, Region eu-west-1');
    const r = rowOf('fake-r');
    // A row names the claim alone; that it is asked for on request is in the pill's tooltip and on the vendor's page.
    expect(within(r).getByText('Zero retention').getAttribute('title')).toBe('Zero retention on request. zdr: request. Asked for on each call that needs it');
    expect(within(r).getByText('+2').getAttribute('title')).toBe('No training on request, Region us');
    expect(within(rowOf('fake-a')).getByText('None declared')).toBeTruthy();
    expect(screen.getByRole('columnheader', { name: 'Privacy' })).toBeTruthy();
    // A phone hides the column heads and puts privacy on its own line, so the cell says what it is; the
    // desktop hides that label under its Privacy head.
    expect(rowOf('fake-a').querySelector('.rg-priv')?.textContent).toBe('Privacy:None declared');
    expect(within(z).getByText('Privacy:').className).toBe('rg-priv-l');
  });

  it('shows a route entry\'s own claims', async () => {
    renderWithApp({ routes: routes([]), hash: '#/models/private-1' });
    const z = (await screen.findByText('z-private')).closest('.vrow') as HTMLElement;
    expect(within(z).getByText('Region eu-west-1')).toBeTruthy();
    const a = screen.getByText('a-private').closest('.vrow') as HTMLElement;
    expect(a.querySelector('.pill')).toBeNull();
    expect(within(a).queryByText('None declared')).toBeNull();
  });
});

describe('tenancy: vendor privacy form', () => {
  // drawerOf opens the vendor form on Privacy from the list's row menu.
  async function drawerOf(user: UserEvent, name: string): Promise<HTMLElement> {
    await user.click(await screen.findByRole('button', { name: `More for vendor ${name}` }));
    await user.click(await screen.findByRole('menuitem', { name: 'Privacy' }));
    const drawer = await screen.findByRole('dialog', { name: `vendor ${name}` });
    await within(drawer).findByLabelText('Zero data retention');
    return drawer;
  }

  it("edits a vendor's privacy in the vendor form and saves it with no note", async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await drawerOf(user, 'fake-a');
    expect(within(drawer).queryByLabelText('Request body')).toBeNull(); // only for an On request claim
    expect(within(drawer).queryByLabelText('Spec')).toBeNull();
    await user.selectOptions(within(drawer).getByLabelText('Zero data retention'), 'account');
    await user.type(within(drawer).getByLabelText('Evidence'), 'test DPA');
    await user.type(within(drawer).getByLabelText('Regions'), 'eu-west-1');
    await user.keyboard('{Enter}');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].path).toBe('/admin/v1/objects/vendor/fake-a');
    expect(writes[0].query.get('dry_run')).toBe('true');
    const privacy = { zdr: 'account', regions: ['eu-west-1'], evidence: 'test DPA' };
    const dry = JSON.parse(writes[0].body!);
    expect(dry).toEqual({ spec: { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', privacy }, expected_version: 1 });

    await user.click(await within(drawer).findByRole('button', { name: 'Save vendor' }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[1].query.get('dry_run')).toBeNull();
    expect(writes[1].headers['X-Bobr-Reason']).toBeUndefined();
    expect(JSON.parse(writes[1].body!)).toEqual(dry);
  });

  it("starts from the vendor's claim and drops the request fields when no claim is On request", async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await drawerOf(user, 'fake-r');
    expect((within(drawer).getByLabelText('Zero data retention') as HTMLSelectElement).value).toBe('request');
    expect(JSON.parse((within(drawer).getByLabelText('Request body') as HTMLTextAreaElement).value)).toEqual({ zdr: true });
    await user.selectOptions(within(drawer).getByLabelText('Zero data retention'), '-');
    await user.selectOptions(within(drawer).getByLabelText('No training'), '-');
    expect(within(drawer).queryByLabelText('Request body')).toBeNull();
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(JSON.parse(writes[0].body!).spec.privacy).toEqual({ regions: ['us'] });
  });

  it('a request body that is not a JSON object stays in the form and sends nothing', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/vendors' });
    const drawer = await drawerOf(user, 'fake-a');
    await user.selectOptions(within(drawer).getByLabelText('Zero data retention'), 'request');
    await user.type(within(drawer).getByLabelText('Request body'), 'not json');
    expect(within(drawer).getByText(/^This is not valid JSON/)).toBeTruthy();
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(writes).toHaveLength(0);
  });

  it("the server's refusal shows in the drawer", async () => {
    const writes: ApiRequest[] = [];
    const refuse: FixtureRoute = {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\//,
      reply: (req) => {
        writes.push(req);
        return { status: 400, body: { error: { code: 'invalid', message: 'privacy.regions: "Bad" is not a region' } } };
      },
    };
    const { user } = renderWithApp({ routes: [refuse, ...routes([])], hash: '#/vendors' });
    const drawer = await drawerOf(user, 'fake-a');
    await user.type(within(drawer).getByLabelText('Regions'), 'Bad');
    await user.keyboard('{Enter}');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    // The editor may say it in the footer and under the field: at least once.
    expect((await within(drawer).findAllByText(/is not a region/)).length).toBeGreaterThan(0);
    expect(within(drawer).queryByRole('button', { name: 'Save vendor' })).toBeNull();
    expect(writes).toHaveLength(1);
    expect(writes[0].query.get('dry_run')).toBe('true');
  });

  it('a read user sees badges and no edit control', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...routes([])], hash: '#/vendors' });
    expect((await screen.findAllByText('Zero retention')).length).toBeGreaterThan(0);
    // The list names the claims after the first in its count.
    expect(screen.getByLabelText('2 more privacy claims: No training on request, Region us')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /privacy|edit/i })).toBeNull();

    window.location.hash = '#/operations/support.private';
    const c = await card();
    expect(within(c).getByText('Zero data retention')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Change privacy and picks' })).toBeNull();
    expect(screen.queryByRole('button', { name: /edit/i })).toBeNull();
  });
});

describe('tenancy: the operation card', () => {
  it('the operation card narrows and lists picks', async () => {
    renderWithApp({ routes: routes([]), hash: '#/operations/support.private' });
    const c = await card();
    const requires = rowIn(c, 'Requires');
    expect([...requires.querySelectorAll('.rg-need')].map((l) => l.textContent)).toEqual(['Zero data retention from group support', 'Region eu from the operation']);
    expect(requires.querySelector('.mono:not(.ent)')).toBeNull(); // in words; only the group, a link, is in mono
    expect(within(requires).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
    const picks = rowIn(c, 'Callers may pick');
    expect(picks.querySelector('.rg-picks')?.textContent).toBe("private-1 (the operation's model), alt-1, own-1 (own key only)");
    expect(within(picks).getByRole('link', { name: 'alt-1' }).getAttribute('href')).toBe('#/models/alt-1');
    expect(within(picks).getByText('from the operation')).toBeTruthy();
    expect(picks.querySelectorAll('dd')).toHaveLength(1);
    const keys = rowIn(c, 'Tenant keys');
    expect(keys.querySelector('.mono')).toBeNull();
    // What calls do with no level set, as the privacy form says it: a whole phrase, not a word cut off.
    expect(within(keys).getByText("Not set: use a tenant's own key first")).toBeTruthy();
    expect(within(keys).getByText(/A tenant's own key first/)).toBeTruthy();
    expect(within(keys).getByText("Each key's mode is set on the Tenants screen.")).toBeTruthy();
    expect(within(c).getByText('Tenant overrides can require more for their tenant.')).toBeTruthy();
    expect(await within(c).findByText('No requirement to check.')).toBeTruthy();
    expect(within(c).getByText('Vendors that qualify', { selector: 'dt' })).toBeTruthy();
    expect(within(c).queryByText('Check', { selector: 'dt' })).toBeNull();
    expect(within(c).getByRole('button', { name: 'Change privacy and picks' })).toBeTruthy();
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
    // The value is a word; only the group it comes from, a link, is in mono.
    expect(keys.querySelector('.mono:not(.ent)')).toBeNull();
    expect(within(keys).getByText('Off')).toBeTruthy();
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
    const met = await within(c).findByText(/met by/);
    // The requirement in words, as the card's Requires row says it.
    expect(met.textContent).toBe('operation support.private: zero data retention, met by no vendor');
    expect(met.querySelector('span.mono:not(.ent)')).toBeNull();
    expect(met.classList.contains('rg-warn')).toBe(true);
    const unmet = within(c).getByText(/^No vendor on the route meets override/).closest('.op-unmet') as HTMLElement;
    expect(unmet.querySelector('.op-unmet-h')?.textContent)
      .toBe('No vendor on the route meets override eu-tenant, so the calls it covers are refused. It asks for region eu.');
    expect(unmet.querySelector('li')).toBeNull();
  });

  it('the operation card shows the privacy check', async () => {
    const check: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/privacy/check',
      reply: () => ({
        body: {
          requirements: [{ scope: 'operation support.private', need: 'zdr', met_by: ['fake-z'] }],
          unmet: [{
            override: 'eu-tenant', operation: 'support.private', need: 'zdr, region=ap',
            reasons: ['fake-z (region: eu-west-1 is not in ap)', 'fake-a (zdr: not declared)'],
          }],
        },
      }),
    };
    const override = obj('override', 'eu-tenant', { tenant: 't-ap', operation: 'support.private', settings: { privacy: { zdr: true, regions: ['ap'] } } });
    const { calls, user } = renderWithApp({ routes: [check, ...routes([], { ...OBJECTS, override: [override] })], hash: '#/operations/support.private' });
    const c = await card();
    const met = await within(c).findByText(/met by/);
    expect(met.textContent).toBe('operation support.private: zero data retention, met by fake-z');
    expect(within(met).getByRole('link', { name: 'fake-z' }).getAttribute('href')).toBe('#/vendors/fake-z');
    // An operation's name is a name: a plain linked name, not the code font.
    const scope = within(met).getByRole('link', { name: 'support.private' });
    expect([scope.getAttribute('href'), scope.className]).toEqual(['#/operations/support.private', 'ent']);
    const unmet = within(c).getByText(/^No vendor on the route meets override/).closest('.op-unmet') as HTMLElement;
    expect(unmet.querySelector('.op-unmet-h')?.textContent)
      .toBe('No vendor on the route meets override eu-tenant, so the calls it covers are refused. It asks for zero data retention, region ap.');
    // An override's and a vendor's name are names: the text face.
    expect(within(unmet).getByText('eu-tenant').className).toBe('nm');
    expect([...unmet.querySelectorAll('li .nm')].length).toBeGreaterThan(0);
    expect(unmet.querySelector('.mono')).toBeNull();
    expect(within(unmet).getAllByRole('listitem').map((li) => li.textContent))
      .toEqual(['fake-z is in eu-west-1, outside ap.', 'fake-a has not declared zero data retention.']);
    expect(unmet.querySelector('.i')).toBeTruthy();
    expect(within(c).queryByText('No requirement to check.')).toBeNull();
    const asked = calls.find((x) => x.path === '/admin/v1/privacy/check')!;
    expect(asked.query.get('operation')).toBe('support.private');
    // Edit override is a small outline button: violet is not the color of a link.
    expect(within(unmet).getByRole('button', { name: 'Edit override' }).className).toBe('btn out xs op-unmet-a');
    await user.click(within(unmet).getByRole('button', { name: 'Edit override' }));
    expect(await screen.findByRole('dialog', { name: 'override eu-tenant' })).toBeTruthy();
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
    const unmet = (await within(c).findByText(/^No vendor on the route meets what/)).closest('.op-unmet') as HTMLElement;
    expect(unmet.querySelector('.op-unmet-h')?.textContent)
      .toBe('No vendor on the route meets what support.private asks for, so its calls are refused. It asks for zero data retention.');
    expect(within(unmet).getByRole('listitem').textContent).toBe('fake-a has not declared zero data retention.');
    expect(within(unmet).queryByRole('button', { name: 'Edit override' })).toBeNull();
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
    expect(within(rowIn(c, 'Requires')).getByText('Zero data retention')).toBeTruthy();
    expect(rowIn(c, 'Callers may pick').querySelector('.rg-picks')?.textContent).toMatch(/^private-1 \(the operation's model\)/);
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
    expect(within(c).getByText('Zero data retention')).toBeTruthy();
    expect(screen.getByText('Settings', { selector: '.card-h h2' })).toBeTruthy(); // the rest of the page still shows
    fail = false;
    await user.click(within(c).getByRole('button', { name: 'Try again' }));
    expect(await within(c).findByText('No requirement to check.')).toBeTruthy();
  });
});

// said is what the review says for a change, as describeChange words it, with the backticks
// ChangeLine draws as mono taken out.
const said = (kind: Parameters<typeof describeChange>[0], before: unknown, after: unknown) =>
  asReview(describeChange(kind, before, after)).map((l) => l.replace(/`/g, ''));

describe('tenancy: the operation form', () => {
  const open = async (user: UserEvent) => {
    await user.click(await screen.findByRole('button', { name: 'Change privacy and picks' }));
    const drawer = await screen.findByRole('dialog', { name: 'operation support.private' });
    expectFormFirst(drawer);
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
    // The editor's toast says what was saved, once, and the card's Edit has the focus back.
    expect([...document.querySelectorAll('.toasts [role="status"]')].map((el) => el.textContent)).toContain('Saved the privacy and picks of support.private.');
    expect(document.querySelector('.rg-done')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Change privacy and picks' }));
    return lines;
  };
  const sw = (drawer: HTMLElement, name: string | RegExp) => within(drawer).getByRole('switch', { name }) as HTMLButtonElement;
  const sel = (drawer: HTMLElement, name: string) => within(drawer).getByRole('combobox', { name }) as HTMLSelectElement;
  const puts = (writes: ApiRequest[]) => writes.filter((w) => w.method === 'PUT');
  const bodyOf = (w: ApiRequest) => JSON.parse(w.body!) as { spec: { settings?: Record<string, unknown> }; expected_version: number };

  it("draws its one block as a section of the sheet, title and hint beside the fields, open and with nothing to fold", async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/operations/support.private' });
    await card();
    const drawer = await open(user);
    // The kit's Section, as the operation, override and route sheets draw theirs: not a block of the form's own.
    const section = within(drawer).getByRole('heading', { name: 'Privacy and picks' }).closest('section') as HTMLElement;
    expect(section.classList.contains('fsec')).toBe(true);
    expect(section.classList.contains('fold')).toBe(false);
    expect(section.querySelector('.fsec-d')?.textContent).toBe('What a vendor must offer to serve these calls, and which models a caller may choose.');
    expect(within(section).getByRole('switch', { name: /zero data retention/i })).toBeTruthy();
    expect(drawer.querySelector('.sf-block')).toBeNull();
    expect(within(drawer).queryByRole('button', { name: /Privacy and picks/ })).toBeNull();
  });

  it('reads no thinking levels: it draws no thinking field', async () => {
    const { user, calls } = renderWithApp({ routes: routes([]), hash: '#/operations/support.private' });
    await card();
    const levels = () => calls.filter((c) => c.path === '/admin/v1/thinking/levels').length;
    await waitFor(() => expect(levels()).toBeGreaterThan(0)); // the page's Thinking card reads them
    const before = levels();
    const drawer = await open(user);
    expect(within(drawer).queryByRole('combobox', { name: 'Thinking' })).toBeNull();
    await new Promise((done) => setTimeout(done, 50));
    expect(levels()).toBe(before);
  });

  it('a change user tightens, and saves through a dry run with no note', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...routes(writes)], hash: '#/operations/support.private' });
    const drawer = await open(user);
    expect(within(drawer).getByText(/^Required above:/).textContent).toBe('Required above: zero data retention, from group support');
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
    const rows = [...document.querySelectorAll('.ov-row')].map(rowText);
    expect(rows).toEqual(['Tenant t-eu for every operationrequires region euEdit']);
  });
});
