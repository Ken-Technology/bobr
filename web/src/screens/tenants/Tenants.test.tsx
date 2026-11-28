// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { ApiObject, Principal } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import type { Pick, TenantKeyItem } from './tenants';

const KEYS: TenantKeyItem[] = [
  {
    id: 'tk_1', project: 'demo', tenant: 'acme', vendor: 'fake-k', hint: 'me-1', verified: 'ok', mode: 'fallback',
    privacy: { zdr: 'account', no_training: 'request', regions: ['eu'], evidence: 'Signed terms, 2026' },
    created_at: '2026-11-01T09:00:00Z', created_by: 'ana@example.com',
    health: { last_ok_at: '2026-11-24T11:57:00Z', calls_30d: 1204 },
  },
  {
    id: 'tk_2', project: 'demo', tenant: 'beta', vendor: 'fake-k', hint: 'b-77', verified: 'unverified', mode: 'exclusive',
    created_at: '2026-11-02T09:00:00Z', created_by: 'ana@example.com',
    health: { last_ok_at: '2026-11-20T10:00:00Z', last_error_at: '2026-11-24T10:00:00Z', last_error_kind: 'auth', calls_30d: 40 },
  },
  {
    id: 'tk_3', project: 'demo', tenant: 't2', vendor: 'fake-j', hint: 'j-02', verified: 'ok', mode: 'fallback',
    created_at: '2026-11-03T09:00:00Z', created_by: 'ana@example.com', health: { calls_30d: 0 },
  },
];

const PICKS: Pick[] = [
  { project: 'demo', operation: 'support.reply', tenant: 't2', model: 'alt-1', set_at: '2026-11-10T09:00:00Z', set_by: 'bo@example.com' },
  { project: 'demo', group: 'support', tenant: 't2', model: 'alt-2', set_at: '2026-11-11T09:00:00Z', set_by: 'bo@example.com' },
];

const OVERRIDES: ApiObject[] = [
  {
    project: 'demo', kind: 'override', name: 'beta-private', version: 1, updated_at: '2026-11-01T09:00:00Z', updated_by: 'ana@example.com',
    spec: { tenant: 'beta', operation: 'support.reply', settings: { privacy: { zdr: true }, thinking: 'low' } } as never,
  },
];

function spendRow(key: string, cost_usd: number, calls: number) {
  return { key, calls, cost_usd, wasted_cost_usd: 0, unpriced_calls: 0, input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0,
    cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0, errors: 0 };
}

function report(rows: ReturnType<typeof spendRow>[]) {
  const total = { ...spendRow('', rows.reduce((s, r) => s + r.cost_usd, 0), rows.reduce((s, r) => s + r.calls, 0)) } as Record<string, unknown>;
  delete total.key;
  return { rows, total };
}

function spend(req: ApiRequest) {
  const q = req.query;
  if (q.get('by') === 'tenant') {
    if (q.get('payer') === 'tenant') return { body: report([spendRow('acme', 1.25, 20)]) };
    return { body: report([spendRow('', 5, 90), spendRow('acme', 3.5, 60), spendRow('beta', 2, 30)]) };
  }
  if (q.get('tenant') !== 'acme') return { body: report([]) };
  if (q.get('by') === 'payer') return { body: report([spendRow('operator', 2.25, 40), spendRow('tenant', 1.25, 20)]) };
  if (q.get('by') === 'model') return { body: report([spendRow('small-1', 3.5, 60)]) };
  return { status: 400, body: { error: { code: 'invalid', message: 'by is not known' } } };
}

interface Opts {
  me?: Partial<Principal>; writes?: ApiRequest[]; refuse?: boolean; picksNotBuilt?: boolean; spendFails?: boolean; paidFails?: boolean;
  noHealth?: boolean;
}

function routes(o: Opts = {}): FixtureRoute[] {
  const keys = () => (o.noHealth ? KEYS.map(({ health: _health, ...k }) => k) : KEYS);
  const write = (req: ApiRequest) => {
    o.writes?.push(req);
    return o.refuse ? { status: 403, body: { error: { code: 'forbidden', message: 'This needs admin or the tenant_keys grant.' } } } : { body: {} };
  };
  return [
    ...(o.me ? [{ method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', ...o.me } }) }] : []),
    {
      method: 'GET', path: '/admin/v1/spend',
      reply: (req) => (o.spendFails || (o.paidFails && req.query.get('payer') === 'tenant')
        ? { status: 400, body: { error: { code: 'invalid', message: 'since is not a time' } } }
        : spend(req)),
    },
    { method: 'GET', path: '/admin/v1/tenant-keys', reply: () => ({ body: { keys: keys(), next_cursor: '' } }) },
    {
      method: 'GET', path: /^\/admin\/v1\/tenants\/([^/]+)\/keys$/,
      reply: (_req, m) => ({ body: { keys: keys().filter((k) => k.tenant === decodeURIComponent(m![1])), next_cursor: '' } }),
    },
    {
      method: 'GET', path: '/admin/v1/picks',
      reply: (req) => (o.picksNotBuilt
        ? { status: 404, body: { error: { code: 'not_found', message: 'GET /admin/v1/picks is not built yet' } } }
        : { body: { picks: PICKS.filter((p) => !req.query.get('tenant') || p.tenant === req.query.get('tenant')), next_cursor: '' } }),
    },
    {
      method: 'GET', path: '/admin/v1/resolve',
      reply: (req) => ({ body: { model_name: 'small-1', ...(req.query.get('tenant') === 't2' ? { picked: 'alt-1' } : {}) } }),
    },
    { method: 'GET', path: '/admin/v1/objects/override', reply: () => ({ body: OVERRIDES }) },
    { method: 'PATCH', path: /^\/admin\/v1\/tenants\/([^/]+)\/keys\/([^/]+)$/, reply: write },
    { method: 'DELETE', path: /^\/admin\/v1\/tenants\/([^/]+)\/keys\/([^/]+)$/, reply: write },
    { method: 'DELETE', path: /^\/admin\/v1\/picks\?/, reply: write },
  ];
}

// listRow is the list's row for tenant; keyRow and pickRow are rows of the detail's cards.
const listRow = (tenant: string) => screen.getByRole('link', { name: tenant }).closest('.tn-tr') as HTMLElement;
const keyRow = (vendor: string) => screen.getByText(vendor).closest('.tn-tr') as HTMLElement;
const pickRow = (text: string | RegExp) => screen.getByText(text).closest('.tn-tr') as HTMLElement;
const cell = (row: HTMLElement, name: string) => row.querySelector(`.tn-${name}`)?.textContent;
const sideLink = () => within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Tenants' });
const gets = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'GET' && c.path === path);

describe('tenants', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-24T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('lists tenants with the payer split, keys and picks', async () => {
    const { calls } = renderWithApp({ routes: routes(), hash: '#/tenants' });
    expect(await screen.findByRole('heading', { name: 'Tenants' })).toBeTruthy();
    await waitFor(() => expect(cell(listRow('t2'), 'picks')).toBe('2 · 1 stale'));

    const acme = listRow('acme');
    expect(cell(acme, 'cost')).toBe('$3.50');
    expect(cell(acme, 'operator')).toBe('$2.25');
    expect(cell(acme, 'tenant')).toBe('$1.25');
    expect(cell(acme, 'keys')).toBe('1');
    expect(within(acme).getByRole('link', { name: 'acme' }).getAttribute('href')).toBe('#/tenants/acme');

    const beta = listRow('beta');
    expect(cell(beta, 'keys')).toBe('1 · 1 failing');
    expect(within(beta).getByText('privacy')).toBeTruthy();
    expect(within(acme).queryByText('privacy')).toBeNull();
    // Costliest first; the no-tenant and others rows are not tenants.
    const order = [...document.querySelectorAll('.tn-tr:not(.th) a')].map((a) => a.textContent);
    expect(order).toEqual(['acme', 'beta', 't2']);

    const reads = gets(calls, '/admin/v1/spend');
    expect(reads).toHaveLength(2);
    for (const r of reads) {
      expect(r.query.get('by')).toBe('tenant');
      expect(r.query.get('since')).toBe('2026-10-25T12:00:00Z');
      expect(r.query.get('limit')).toBe('1000');
    }
    expect(reads.filter((r) => r.query.get('payer') === 'tenant')).toHaveLength(1);
    expect(sideLink().getAttribute('aria-current')).toBe('page');
  });

  it('names failing keys and stale picks on the line a phone keeps', async () => {
    renderWithApp({ routes: routes(), hash: '#/tenants' });
    // A phone hides the keys and picks columns; the flags cell stays, and says what is wrong.
    await waitFor(() => expect(cell(listRow('t2'), 'flags')).toBe('1 stale pick'));
    expect(cell(listRow('beta'), 'flags')).toBe('privacy1 failing key');
    expect(cell(listRow('acme'), 'flags')).toBe('');
    expect(within(listRow('beta')).getByText('1 failing key').classList.contains('only-phone')).toBe(true);
    expect(within(listRow('t2')).getByText('1 stale pick').classList.contains('only-phone')).toBe(true);
  });

  it('opens a tenant', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/tenants' });
    await user.click(await screen.findByRole('link', { name: 'acme' }));
    expect(location.hash).toBe('#/tenants/acme');

    expect(await screen.findByText('fake-k')).toBeTruthy();
    const k = keyRow('fake-k');
    expect(cell(k, 'hint')).toBe('…me-1');
    expect(cell(k, 'verified')).toBe('ok');
    expect(cell(k, 'mode')).toBe('fallback');
    expect(cell(k, 'claims')).toBe('ZDR accountno training on requestregion eu');
    expect(within(k).getByText('ZDR account').getAttribute('title')).toBe('Signed terms, 2026');
    // The date, then its author on a line of their own that may end in an ellipsis: the title has both.
    expect([...k.querySelector('.tn-created')!.children].map((c) => c.textContent)).toEqual(['Nov 1', 'by ana@example.com']);
    expect(k.querySelector('.tn-created')!.getAttribute('title')).toBe('Nov 1 by ana@example.com');
    expect(cell(k, 'ok')).toBe('3 min ago');
    expect(cell(k, 'err')).toBe('-');
    expect(cell(k, 'calls')).toBe('1,204');
    expect(gets(calls, '/admin/v1/tenants/acme/keys')).toHaveLength(1);

    expect(sideLink().getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('heading', { name: 'acme' })).toBeTruthy();
    expect(document.querySelector('.hdr .crumb')?.getAttribute('href')).toBe('#/tenants');

    // Spend by payer and by model.
    const payer = await screen.findByText("Tenant's keys");
    expect(payer.closest('.tn-tr')?.textContent).toContain('$1.25');
    expect(screen.getByText('Operator').closest('.tn-tr')?.textContent).toContain('$2.25');
    expect(screen.getByText('small-1').closest('.tn-tr')?.textContent).toContain('$3.50');
    const spendReads = gets(calls, '/admin/v1/spend').filter((c) => c.query.get('tenant') === 'acme');
    expect(spendReads.map((c) => c.query.get('by')).sort()).toEqual(['model', 'payer']);
    expect(spendReads.every((c) => c.query.get('since') === '2026-10-25T12:00:00Z')).toBe(true);
  });

  it('escapes the tenant', async () => {
    const { calls } = renderWithApp({ routes: routes(), hash: '#/tenants/a%2Fb' });
    expect(await screen.findByRole('heading', { name: 'a/b' })).toBeTruthy();
    await waitFor(() => expect(gets(calls, '/admin/v1/tenants/a%2Fb/keys')).toHaveLength(1));
    expect(await screen.findByText(/^No live keys\./)).toBeTruthy();
  });

  it('an admin revokes a key with a reason', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ routes: routes({ writes }), hash: '#/tenants/acme' });
    await user.click(await screen.findByRole('button', { name: 'Revoke key fake-k' }));
    expect(screen.getByText(/This cannot be undone\./).textContent).toContain('Calls for this tenant on fake-k go back');
    await user.click(screen.getByRole('button', { name: 'Revoke' }));
    expect(screen.getByRole('alert').textContent).toBe('Say why you revoke this key.');
    expect(writes).toHaveLength(0);

    await user.type(screen.getByLabelText('Reason'), 'The tenant left');
    await user.click(screen.getByRole('button', { name: 'Revoke' }));
    await waitFor(() => expect(gets(calls, '/admin/v1/tenants/acme/keys')).toHaveLength(2));
    expect(writes).toHaveLength(1);
    expect(writes[0].method).toBe('DELETE');
    expect(writes[0].path).toBe('/admin/v1/tenants/acme/keys/fake-k');
    expect(writes[0].headers['X-Bobr-Reason']).toBe('The tenant left');
    await waitFor(() => expect(screen.queryByLabelText('Reason')).toBeNull());
  });

  it('keeps the revoke form open on a refusal', async () => {
    const { user } = renderWithApp({ routes: routes({ refuse: true }), hash: '#/tenants/acme' });
    await user.click(await screen.findByRole('button', { name: 'Revoke key fake-k' }));
    await user.type(screen.getByLabelText('Reason'), 'The tenant left');
    await user.click(screen.getByRole('button', { name: 'Revoke' }));
    expect((await screen.findByRole('alert')).textContent).toBe('This needs admin or the tenant_keys grant.');
    expect(screen.getByLabelText('Reason')).toBeTruthy();
  });

  it("an admin switches a key's mode with a reason", async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ routes: routes({ writes }), hash: '#/tenants/acme' });
    await screen.findByText('fake-k');
    expect(cell(keyRow('fake-k'), 'mode')).toBe('fallback');
    await user.click(screen.getByRole('button', { name: 'Set key fake-k to exclusive' }));
    expect(screen.getByText(/With exclusive, they fail instead\./)).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Set to exclusive' }));
    expect(screen.getByRole('alert').textContent).toBe("Say why you change this key's mode.");
    expect(writes).toHaveLength(0);

    await user.type(screen.getByLabelText('Reason'), 'Never fall back for this tenant');
    await user.click(screen.getByRole('button', { name: 'Set to exclusive' }));
    await waitFor(() => expect(gets(calls, '/admin/v1/tenants/acme/keys')).toHaveLength(2));
    expect(writes).toHaveLength(1);
    expect(writes[0].method).toBe('PATCH');
    expect(writes[0].path).toBe('/admin/v1/tenants/acme/keys/fake-k');
    expect(writes[0].body).toBe('{"mode":"exclusive"}');
    expect(writes[0].headers['X-Bobr-Reason']).toBe('Never fall back for this tenant');
  });

  it('keeps the mode form open on a refusal', async () => {
    const { user } = renderWithApp({ routes: routes({ refuse: true }), hash: '#/tenants/acme' });
    await user.click(await screen.findByRole('button', { name: 'Set key fake-k to exclusive' }));
    await user.type(screen.getByLabelText('Reason'), 'Never fall back');
    await user.click(screen.getByRole('button', { name: 'Set to exclusive' }));
    expect((await screen.findByRole('alert')).textContent).toBe('This needs admin or the tenant_keys grant.');
    expect(screen.getByLabelText('Reason')).toBeTruthy();
  });

  it('a change user deletes a pick, and sees no Revoke', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ routes: routes({ writes, me: { role: 'change' } }), hash: '#/tenants/t2' });
    expect(await screen.findByText('fake-j')).toBeTruthy();
    const del = await screen.findByRole('button', { name: 'Delete pick operation support.reply' });
    expect(screen.queryByRole('button', { name: /^Revoke/ })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Set key/ })).toBeNull();

    await user.click(del);
    expect(screen.getByText(/This cannot be undone\./).textContent).toContain("sends this tenant's calls to the operation's model");
    await user.click(screen.getByRole('button', { name: 'Delete' }));
    expect(screen.getByRole('alert').textContent).toBe('Say why you delete this pick.');
    expect(writes).toHaveLength(0);

    await user.type(screen.getByLabelText('Reason'), 'The model is retired');
    await user.click(screen.getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].method).toBe('DELETE');
    expect(writes[0].path).toBe('/admin/v1/picks?operation=support.reply&tenant=t2');
    expect(writes[0].headers['X-Bobr-Reason']).toBe('The model is retired');
    await waitFor(() => expect(gets(calls, '/admin/v1/picks').filter((c) => c.query.get('tenant') === 't2')).toHaveLength(2));
  });

  it('the grant shows Revoke', async () => {
    renderWithApp({ routes: routes({ me: { kind: 'key', name: 'ops', role: 'change', grants: ['tenant_keys'] } }), hash: '#/tenants/acme' });
    expect(await screen.findByRole('button', { name: 'Revoke key fake-k' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Set key fake-k to exclusive' })).toBeTruthy();
  });

  it('a read user sees no controls', async () => {
    const { user } = renderWithApp({ routes: routes({ me: { role: 'read' } }), hash: '#/tenants' });
    await user.click(await screen.findByRole('link', { name: 'acme' }));
    expect(await screen.findByText('fake-k')).toBeTruthy();
    expect(cell(keyRow('fake-k'), 'mode')).toBe('fallback');
    expect(screen.getByText('fallback').getAttribute('title')).toBe("calls move to the operator's key when this key fails");
    await screen.findByText(/No stored picks\./);
    expect(screen.queryByRole('button', { name: /Revoke|Set key|Delete/ })).toBeNull();

    await user.click(document.querySelector<HTMLAnchorElement>('.hdr .crumb')!);
    await waitFor(() => expect(cell(listRow('t2'), 'picks')).toBe('2 · 1 stale'));
    expect(screen.queryByRole('button', { name: /Revoke|Set key|Delete/ })).toBeNull();

    // t2 has picks, so a Delete button would show here.
    await user.click(screen.getByRole('link', { name: 't2' }));
    expect(await screen.findByText('alt-1')).toBeTruthy();
    expect(screen.getByText('fake-j')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Revoke|Set key|Delete/ })).toBeNull();
  });

  it('stale picks', async () => {
    const { calls } = renderWithApp({ routes: routes(), hash: '#/tenants/t2' });
    await waitFor(() => expect(cell(pickRow(/^operation/), 'stale')).toBe('stale'));
    expect(cell(pickRow(/^group/), 'stale')).toBe('not checked');
    const resolves = gets(calls, '/admin/v1/resolve');
    expect(resolves).toHaveLength(1);
    expect(resolves[0].query.get('operation')).toBe('support.reply');
    expect(resolves[0].query.get('tenant')).toBe('t2');
    expect(resolves[0].query.has('group')).toBe(false);
    expect(within(pickRow(/^operation/)).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
  });

  it('not built yet', async () => {
    const { user } = renderWithApp({ routes: routes({ picksNotBuilt: true, noHealth: true }), hash: '#/tenants/acme' });
    expect(await screen.findByText('Stored picks are not built yet.')).toBeTruthy();
    expect(await screen.findByText('fake-k')).toBeTruthy();
    const k = keyRow('fake-k');
    expect(cell(k, 'ok')).toBe('-');
    expect(cell(k, 'err')).toBe('-');
    expect(cell(k, 'calls')).toBe('-');

    await user.click(document.querySelector<HTMLAnchorElement>('.hdr .crumb')!);
    expect(await screen.findByText('Stored picks are not built yet.')).toBeTruthy();
    expect(await screen.findByRole('link', { name: 'acme' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'beta' })).toBeTruthy();
  });

  it('spend that cannot be read', async () => {
    renderWithApp({ routes: routes({ spendFails: true }), hash: '#/tenants' });
    expect(await screen.findByText('Spend by tenant could not be read: since is not a time')).toBeTruthy();
    await screen.findByRole('link', { name: 'acme' });
    for (const t of ['acme', 'beta', 't2']) {
      const row = listRow(t);
      expect(cell(row, 'cost')).toBe('-');
      expect(cell(row, 'operator')).toBe('-');
      expect(cell(row, 'tenant')).toBe('-');
    }
    expect(cell(listRow('acme'), 'keys')).toBe('1');
  });

  it('lists the overrides that apply', async () => {
    renderWithApp({ routes: routes(), hash: '#/tenants/beta' });
    const row = (await screen.findByText('beta-private')).closest('.tn-tr') as HTMLElement;
    const head = row.previousElementSibling as HTMLElement;
    expect(head.matches('.tn-ovrow.th')).toBe(true);
    expect([...head.children].map((c) => c.textContent)).toEqual(['Name', 'Scope', 'Settings', '']);
    expect(cell(row, 'target')).toBe('operation support.reply');
    expect(within(row).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    expect(cell(row, 'settings')).toBe('privacy, thinking');
    expect(cell(row, 'flags')).toBe('privacy');
  });

  it('says when only the payer split cannot be read', async () => {
    renderWithApp({ routes: routes({ paidFails: true }), hash: '#/tenants' });
    expect(await screen.findByText('The payer split could not be read: since is not a time')).toBeTruthy();
    expect(screen.queryByText(/^Spend by tenant could not be read/)).toBeNull();
    await screen.findByRole('link', { name: 'acme' });
    const acme = listRow('acme');
    expect(cell(acme, 'cost')).toBe('$3.50');
    expect(cell(acme, 'operator')).toBe('-');
    expect(cell(acme, 'tenant')).toBe('-');
  });

  for (const tenant of ['..', '.']) {
    it(`a tenant named ${tenant} reads no key route`, async () => {
      // What a browser does: it drops "." and ".." from a path, so ".." reaches GET /admin/v1/keys,
      // which answers a list of API keys.
      const browser: FixtureRoute = { method: 'GET', path: /\/\.\.?\//, reply: () => ({ body: [{ name: 'k1' }] }) };
      const { calls } = renderWithApp({ routes: [browser, ...routes()], hash: `#/tenants/${tenant}` });
      expect(await screen.findByRole('heading', { name: tenant })).toBeTruthy();
      expect(await screen.findByText("This tenant's keys cannot be read: its name is a path segment.")).toBeTruthy();
      expect(await screen.findByText('No stored picks.')).toBeTruthy();
      expect(await screen.findByText('No overrides name this tenant.')).toBeTruthy();
      expect(await screen.findByText('No calls in the last 30 days.')).toBeTruthy();
      expect(calls.filter((c) => /\/keys(\/|$)/.test(new URL(c.path, 'http://h').pathname))).toEqual([]);
      expect(screen.queryByRole('button', { name: /Revoke|Set key/ })).toBeNull();
    });
  }

  it('a keys answer of another shape does not blank the page', async () => {
    const odd: FixtureRoute = { method: 'GET', path: '/admin/v1/tenants/odd/keys', reply: () => ({ body: [{ name: 'k1' }] }) };
    renderWithApp({ routes: [odd, ...routes()], hash: '#/tenants/odd' });
    expect(await screen.findByText('No stored picks.')).toBeTruthy();
    expect(await screen.findByText(/^No live keys\./)).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'odd' })).toBeTruthy();
  });

  it('shows an empty list', async () => {
    const empty: FixtureRoute[] = [
      { method: 'GET', path: '/admin/v1/spend', reply: () => ({ body: report([]) }) },
      { method: 'GET', path: '/admin/v1/tenant-keys', reply: () => ({ body: { keys: [], next_cursor: '' } }) },
      { method: 'GET', path: '/admin/v1/picks', reply: () => ({ body: { picks: [], next_cursor: '' } }) },
      { method: 'GET', path: '/admin/v1/objects/override', reply: () => ({ body: [] }) },
    ];
    renderWithApp({ routes: empty, hash: '#/tenants' });
    expect(await screen.findByText('No tenants in the last 30 days.')).toBeTruthy();
    expect(screen.getByText('A call names its tenant in the X-Bobr-Tenant header.')).toBeTruthy();
  });
});
