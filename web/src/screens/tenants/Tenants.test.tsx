// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { ApiObject, Principal } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { quotaFixtures } from '../keys/quotaFixtures';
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
    ...quotaFixtures(false),
  ];
}

// listTable is the tenants list; listRow is its row for tenant and listCell the value under header in that
// row. keyRow and pickRow are rows of the page's tables.
const listTable = () => screen.getByRole('table', { name: 'Tenants' });
const listRow = (tenant: string) => within(listTable()).getByRole('link', { name: tenant }).closest('tr') as HTMLElement;
// listHeaders are the list's headers by name: a header's help mark (Picks has one) is not part of its name.
const listHeaders = () => within(listTable()).getAllByRole('columnheader').map((h) => {
  const c = h.cloneNode(true) as HTMLElement;
  c.querySelector('.dtbl-help')?.remove();
  return c.textContent;
});
const listCell = (tenant: string, header: string) => {
  const headers = listHeaders();
  const c = listRow(tenant).children[headers.indexOf(header)] as HTMLElement;
  return c.querySelector('.dtbl-v')?.textContent ?? c.textContent;
};
// A table of a tenant's page by its name, its row that holds text, and the value under header in that row.
const table = (name: string) => screen.getByRole('table', { name });
const rowIn = (name: string, text: string | RegExp) => within(table(name)).getByText(text).closest('tr') as HTMLElement;
const cellAt = (name: string, row: HTMLElement, header: string) => {
  const headers = within(table(name)).getAllByRole('columnheader').map((h) => h.textContent);
  return row.children[headers.indexOf(header)] as HTMLElement;
};
const keyRow = (vendor: string) => rowIn('Keys', vendor);
const keyCell = (vendor: string, header: string) => cellAt('Keys', keyRow(vendor), header).querySelector('.dtbl-v')?.textContent;
const pickRow = (text: string | RegExp) => rowIn('Stored picks', text);
const pickCell = (text: string | RegExp, header: string) => cellAt('Stored picks', pickRow(text), header).querySelector('.dtbl-v')?.textContent;
// The page header's More button: the shell has one of its own on a phone.
const more = () => within(document.querySelector('.hdr') as HTMLElement).getByRole('button', { name: 'More' });
const sideLink = () => within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Spend' });
// why is what is wrong with a tenant, written beside its name in the list: the reason for its red or amber mark.
// The tenant's page says its quota in the last tile of the row of tiles.
const quotaTile = () => screen.findByRole('group', { name: 'Quota, None' });
const why = (tenant: string) => listRow(tenant).querySelector('th .tn-why')?.textContent;
const STALE = '1 stale pick';
const FAILING = '1 key failing';
const search = () => screen.getByRole('textbox', { name: 'Search tenants' });
const gets = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'GET' && c.path === path);

describe('tenants', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-24T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('lists tenants with the payer split, quota, keys and picks', async () => {
    const { calls } = renderWithApp({ routes: routes(), hash: '#/tenants' });
    expect(await screen.findByRole('heading', { name: 'Spend' })).toBeTruthy();
    await waitFor(() => expect(why('t2')).toBe(STALE));

    const headers = listHeaders();
    expect(headers.slice(1)).toEqual(['Status', 'Tenant', 'Spend, 30 days', 'Spend, operator', 'Spend, tenant keys', 'Quota', 'Keys', 'Picks']);
    // The numbers are right-aligned, the quota's bar is not.
    const right = within(listTable()).getAllByRole('columnheader').map((h, i) => (h.classList.contains('r') ? headers[i] : '')).filter(Boolean);
    expect(right).toEqual(['Spend, 30 days', 'Spend, operator', 'Spend, tenant keys', 'Keys', 'Picks']);
    expect(listCell('acme', 'Spend, 30 days')).toBe('$3.50');
    expect(listCell('acme', 'Spend, operator')).toBe('$2.25');
    expect(listCell('acme', 'Spend, tenant keys')).toBe('$1.25');
    expect(listCell('acme', 'Quota')).toBe('No quota');
    expect(listCell('acme', 'Keys')).toBe('1');
    // The name is plain text, and the row's link: no code font, no link of the screen's own.
    const name = within(listRow('acme')).getByRole('link', { name: 'acme' });
    expect(name.getAttribute('href')).toBe('#/tenants/acme');
    expect(name.className).toBe('dtbl-link');
    // The count under the list.
    expect(within(screen.getByRole('table', { name: 'Tenants' }).closest('.lbody') as HTMLElement).getByRole('status').textContent).toBe('3 tenants');

    expect(why('beta')).toBe(FAILING);
    expect(within(listRow('beta')).getByText('privacy')).toBeTruthy();
    expect(within(listRow('acme')).queryByText('privacy')).toBeNull();
    // Costliest first; the no-tenant and others rows are not tenants.
    const order = within(listTable()).getAllByRole('rowheader').map((h) => h.querySelector('a')?.textContent);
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

  it('filters the list by the tenant, in the address, with a way back', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/tenants' });
    await waitFor(() => expect(why('t2')).toBe(STALE));
    const tenantsShown = () => within(listTable()).getAllByRole('rowheader').map((h) => h.querySelector('a')?.textContent);
    expect(tenantsShown()).toContain('beta');
    await user.type(search(), 'ac{Enter}');
    await waitFor(() => expect(tenantsShown()).toEqual(['acme']));
    expect(window.location.hash).toBe('#/tenants?q=ac');
    expect(screen.getByText('1 of 3 tenants')).toBeTruthy();
    await user.clear(search());
    await user.type(search(), 'nobody{Enter}');
    expect(await screen.findByText('No tenants match')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(tenantsShown()).toEqual(['acme', 'beta', 't2']));
    expect(window.location.hash).toBe('#/tenants');
  });

  it('is the kit\'s list: a toolbar with the search, its help, Add filter, the columns and the row height', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/tenants' });
    await waitFor(() => expect(why('t2')).toBe(STALE));
    const bar = screen.getByRole('toolbar', { name: 'Tenants' });
    expect(within(bar).getByRole('textbox', { name: 'Search tenants' })).toBeTruthy();
    expect(bar.querySelector('.srch button')).toBeTruthy();
    expect(within(bar).getByRole('button', { name: /Columns/ })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: /Add filter/ })).toBeTruthy();
    // The table is the list's own scroll box's: its header stays in view, and no card is drawn around it.
    expect(listTable().classList.contains('sticky')).toBe(true);
    expect(listTable().closest('.card')).toBeNull();
    // A column is hidden from the menu; the tenant and its status cannot be.
    await user.click(within(bar).getByRole('button', { name: /Columns/ }));
    await user.click(screen.getByRole('checkbox', { name: 'Spend, operator' }));
    expect(within(listTable()).getAllByRole('columnheader').map((h) => h.textContent)).not.toContain('Spend, operator');
    expect((screen.getByRole('checkbox', { name: 'Tenant' }) as HTMLInputElement).disabled).toBe(true);
  });

  it('marks each tenant with its state, and filters by it in the address', async () => {
    renderWithApp({ routes: routes(), hash: '#/tenants' });
    await waitFor(() => expect(why('t2')).toBe(STALE));
    const mark = (tenant: string) => listRow(tenant).querySelector('td.dtbl-ic [role="img"]') as HTMLElement;
    expect(mark('acme').getAttribute('aria-label')).toBe('Active: 60 calls in 30 days');
    expect(mark('acme').dataset.tone).toBe('ok');
    expect(mark('beta').getAttribute('aria-label')).toBe('1 key failing');
    expect(mark('beta').dataset.tone).toBe('fail');
    expect(mark('t2').getAttribute('aria-label')).toBe('1 stale pick');
    expect(mark('t2').dataset.tone).toBe('warn');
    // The mark has the color. Why it is red or amber is written once, beside the name, in small quiet words: no
    // chip. A tenant with nothing wrong has no such words.
    const reason = (tenant: string) => listRow(tenant).querySelector('th .dtbl-after .tn-why');
    expect([reason('beta')!.textContent, reason('t2')!.textContent, reason('acme')]).toEqual(['1 key failing', '1 stale pick', null]);
    expect(reason('beta')!.closest('a')).toBeNull();
    // Keys and Picks are plain counts, so a column's numbers line up.
    expect([listCell('beta', 'Keys'), listCell('t2', 'Picks'), listCell('acme', 'Keys')]).toEqual(['1', '2', '1']);
    expect(listTable().querySelector('.tn-flag, .tn-cnt')).toBeNull();
    expect(listTable().querySelector('.chip.fail, .chip.warn')).toBeNull();
    // Picks says what it counts: the kit's help mark after the header's name, with one sentence.
    const picks = within(listTable()).getAllByRole('columnheader')[listHeaders().indexOf('Picks')];
    expect(picks.querySelector('.dtbl-help [role="tooltip"]')!.textContent)
      .toBe('Stored picks: the models chosen for this tenant on an operation or a group, in place of the operation\'s own.');
    expect(within(listTable()).getAllByRole('columnheader').filter((h) => h.querySelector('.dtbl-help'))).toHaveLength(1);
  });

  it('leaves out the spend by payer, then the counts, in a window with no room for them, and none on a phone', async () => {
    // The window is width px wide for the queries a list reads: (max-width: Npx) matches up to N.
    const at = async (width: number) => {
      vi.stubGlobal('matchMedia', (query: string) => ({
        matches: width <= Number(/^\(max-width: (\d+)px\)$/.exec(query)?.[1] ?? 0), addEventListener: () => {}, removeEventListener: () => {},
      }));
      renderWithApp({ routes: routes(), hash: '#/tenants' });
      await waitFor(() => expect(listRow('acme')).toBeTruthy());
      const heads = listHeaders().filter((h) => h !== 'Select' && h !== 'Status');
      cleanup();
      return heads;
    };
    const all = ['Tenant', 'Spend, 30 days', 'Spend, operator', 'Spend, tenant keys', 'Quota', 'Keys', 'Picks'];
    try {
      expect(await at(1140)).toEqual(all);
      expect(await at(1139)).toEqual(all.filter((h) => h !== 'Spend, tenant keys'));
      expect(await at(999)).toEqual(['Tenant', 'Spend, 30 days', 'Quota', 'Keys', 'Picks']);
      expect(await at(879)).toEqual(['Tenant', 'Spend, 30 days', 'Quota']);
      expect(await at(767)).toEqual(all);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('says everything wrong with a tenant beside its name: the worst first, which the mark shows, then the rest', async () => {
    // t2 has a stale pick; here its key fails too. The mark is red for the key, and the stale pick is still said:
    // the Keys and Picks columns are plain counts and no longer say it.
    const failing: FixtureRoute = {
      method: 'GET', path: '/admin/v1/tenant-keys',
      reply: () => ({ body: { keys: KEYS.map((k) => (k.tenant === 't2' ? { ...k, health: { last_error_at: '2026-11-24T10:00:00Z', last_error_kind: 'auth', calls_30d: 3 } } : k)), next_cursor: '' } }),
    };
    renderWithApp({ routes: [failing, ...routes()], hash: '#/tenants' });
    await waitFor(() => expect(why('t2')).toBe('1 key failing, 1 stale pick'));
    expect(listRow('t2').querySelector('td.dtbl-ic [role="img"]')!.getAttribute('aria-label')).toBe('1 key failing');
    expect(listRow('t2').querySelector('.tn-why')!.getAttribute('title')).toBe("Its last call on the key failed. The operation no longer allows the pick's model.");
    expect(why('beta')).toBe(FAILING);
  });

  it('opens the list filtered by a state, a quota and a number, from a link', async () => {
    const shown = () => within(listTable()).getAllByRole('rowheader').map((h) => h.querySelector('a')?.textContent);
    renderWithApp({ routes: routes(), hash: '#/tenants?status=failing' });
    await waitFor(() => expect(shown()).toEqual(['beta']));
    expect(screen.getByText('1 of 3 tenants')).toBeTruthy();
    window.location.hash = '#/tenants?q=' + encodeURIComponent('picks:>=1');
    await waitFor(() => expect(shown()).toEqual(['t2']));
    window.location.hash = '#/tenants?quota=none&privacy=required';
    await waitFor(() => expect(shown()).toEqual(['beta']));
  });

  it('finds a tenant whose name holds a colon, as text and with no error', async () => {
    // A tenant is any text a call names, so "eu:north" is one; with no filter keys, the colon is part of the text.
    const colon: FixtureRoute = {
      method: 'GET', path: '/admin/v1/spend',
      reply: (req) => (req.query.get('by') === 'tenant' && !req.query.get('payer')
        ? { body: report([spendRow('acme', 3.5, 60), spendRow('eu:north', 2, 30)]) }
        : spend(req)),
    };
    const { user } = renderWithApp({ routes: [colon, ...routes()], hash: '#/tenants' });
    await waitFor(() => expect(listCell('eu:north', 'Picks')).toBe('0'));
    await user.type(search(), 'eu:north{Enter}');
    const tenantsShown = () => within(listTable()).getAllByRole('rowheader').map((h) => h.querySelector('a')?.textContent);
    await waitFor(() => expect(tenantsShown()).toEqual(['eu:north']));
    expect(screen.queryByRole('alert')).toBeNull();
    expect(window.location.hash).toBe('#/tenants?q=eu%3Anorth');
  });

  it('marks privacy in grey after the name, and names each problem once', async () => {
    renderWithApp({ routes: routes(), hash: '#/tenants' });
    await waitFor(() => expect(why('t2')).toBe(STALE));
    const chip = within(listRow('beta')).getByText('privacy');
    // In the name cell, after the link and outside it, so a phone row keeps it in its first line and the tick box
    // is named by the tenant alone; grey, since violet marks a ticked row.
    expect(chip.closest('th')).toBeTruthy();
    expect(chip.closest('.dtbl-after')).toBeTruthy();
    expect(chip.closest('a')).toBeNull();
    expect(chip.className).toBe('chip sm');
    expect(chip.getAttribute('title')).toBe('An override for this tenant sets a privacy requirement');
    expect(within(listRow('beta')).getByRole('checkbox', { name: 'Select beta' })).toBeTruthy();
    // A phone row shows the Keys and Picks lines, so nothing is drawn twice.
    expect(listTable().querySelectorAll('.only-phone')).toHaveLength(0);
    expect(within(listRow('beta')).getAllByText(/failing/)).toHaveLength(1);
  });

  it('draws a phone row in two lines: the tenant and its spend, then the quota, the keys and the picks', async () => {
    // jsdom draws no layout, so this reads where the table puts each cell on a phone: the title, the one end cell,
    // the second line, and the two columns a phone leaves off. The table cuts a long name itself (its title
    // cell), keeping the privacy chip whole, so the screen's sheet has no rule for it.
    renderWithApp({ routes: routes(), hash: '#/tenants' });
    await waitFor(() => expect(why('beta')).toBe(FAILING));
    const headers = listHeaders();
    const at = (header: string) => listRow('beta').children[headers.indexOf(header)] as HTMLElement;
    expect(at('Tenant').classList.contains('dtbl-title')).toBe(true);
    expect(at('Spend, 30 days').classList.contains('dtbl-aside')).toBe(true);
    for (const h of ['Spend, operator', 'Spend, tenant keys']) expect(at(h).classList.contains('hide-phone')).toBe(true);
    for (const h of ['Quota', 'Keys', 'Picks']) expect(at(h).className).not.toMatch(/hide-phone|dtbl-aside/);
    // Keys and Picks say what they count; the quota's bar and words need no label.
    expect(at('Keys').classList.contains('dtbl-named')).toBe(true);
    expect(at('Picks').classList.contains('dtbl-named')).toBe(true);
    expect(at('Quota').classList.contains('dtbl-named')).toBe(false);
  });

  it('opens a tenant from anywhere on its row', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/tenants' });
    await waitFor(() => expect(why('beta')).toBe(FAILING));
    // The first right-aligned cell is Spend, 30 days: a click there is the row's.
    await user.click(listRow('beta').querySelector('td.r')!);
    expect(location.hash).toBe('#/tenants/beta');
  });

  it('sets a quota on the tenants an admin ticks', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/tenants' });
    await waitFor(() => expect(why('t2')).toBe(STALE));
    await user.click(within(listRow('acme')).getByRole('checkbox'));
    await user.click(within(listRow('beta')).getByRole('checkbox'));
    expect(location.hash).toBe('#/tenants');
    const bar = screen.getByRole('group', { name: 'Selected tenants' });
    // The bar is docked under the list, after its count.
    expect(bar.classList.contains('foot')).toBe(true);
    expect(bar.previousElementSibling?.classList.contains('lbody')).toBe(true);
    expect(bar.textContent).toContain('2 selected');
    expect([...bar.querySelectorAll('button')].map((b) => b.textContent)).toEqual(['Set quota', 'Remove quota', 'Clear']);
    expect((within(bar).getByRole('button', { name: 'Remove quota' }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(within(bar).getByRole('button', { name: 'Set quota' }));

    const dialog = screen.getByRole('dialog', { name: 'Set quota · 2 tenants' });
    await user.type(within(dialog).getByLabelText('Quota'), '100');
    await user.click(within(dialog).getByRole('button', { name: 'Only alert' }));
    expect(within(dialog).getByText('Calls go on as before; the quota only counts and alerts.')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));

    const changes = await within(dialog).findByRole('list', { name: 'What changes' });
    for (const t of ['acme', 'beta']) {
      const item = within(changes).getByText(t).closest('li')!.textContent ?? '';
      expect(item).toContain('Quota: none → $100.00 a month.');
      expect(item).toContain('At the limit: none → only alert.');
      expect(item).toContain('Alert at: none → 80%.');
    }
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));

    // The toast: a sentence, verb first, with the article and a period.
    expect((await screen.findByText(/^Set a quota of/)).closest('[role="status"]')!.textContent).toContain('Set a quota of $100.00 a month on 2 tenants. One entry in history.');
    await waitFor(() => expect(listCell('acme', 'Quota')).toBe('$0.00 of $100.00 a month'));
    expect(listCell('beta', 'Quota')).toBe('$0.00 of $100.00 a month');
    expect(listCell('t2', 'Quota')).toBe('No quota');
    expect(screen.queryByRole('group', { name: 'Selected tenants' })).toBeNull();
    const put = calls.filter((c) => c.method === 'PUT' && c.path === '/admin/v1/quotas');
    expect(put.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    expect(JSON.parse(put[1].body!)).toEqual({ tenants: ['acme', 'beta'], limit_usd: 100, window: 'month', alert_at: 0.8, at_limit: 'alert' });
  });

  it('says when the quotas cannot be read, and still lists the tenants', async () => {
    const broken: FixtureRoute = {
      method: 'GET', path: '/admin/v1/quotas',
      reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the budgets cannot be read' } } }),
    };
    renderWithApp({ routes: [broken, ...routes()], hash: '#/tenants' });
    expect(await screen.findByText('Quotas could not be read: the budgets cannot be read')).toBeTruthy();
    await waitFor(() => expect(listCell('acme', 'Spend, 30 days')).toBe('$3.50'));
    expect(listCell('acme', 'Quota')).toBe(NONE);
  });

  it('shows each tenant its own quota, never a caller quota of the same name, and lists a tenant with only a quota', async () => {
    const quotas: FixtureRoute = {
      method: 'GET', path: '/admin/v1/quotas',
      reply: () => ({
        body: {
          quotas: [
            { budget: 'quota.caller.acme', caller: 'acme', limit_usd: 50, window: 'month', alert_at: 0.8, at_limit: 'block', spent_usd: 4, share: 0.08 },
            { budget: 'quota.tenant.beta', tenant: 'beta', limit_usd: 10, window: 'day', alert_at: 0.8, at_limit: 'alert', spent_usd: 1.5, share: 0.15 },
            { budget: 'quota.tenant.tenant-9', tenant: 'tenant-9', limit_usd: 500, window: 'month', alert_at: 0.8, at_limit: 'block', spent_usd: 0, share: 0 },
          ],
        },
      }),
    };
    renderWithApp({ routes: [quotas, ...routes()], hash: '#/tenants' });
    await waitFor(() => expect(listCell('beta', 'Quota')).toBe('$1.50 of $10.00 a day'));
    expect(listCell('acme', 'Quota')).toBe('No quota');
    expect(listCell('t2', 'Quota')).toBe('No quota');
    // A caller quota makes no tenant row; a tenant quota with no calls, keys or picks does.
    expect(within(listTable()).queryByRole('link', { name: 'tenant-9' })).toBeTruthy();
    expect(listCell('tenant-9', 'Quota')).toBe('$0.00 of $500.00 a month');
    expect(listCell('tenant-9', 'Spend, 30 days')).toBe('$0.00');
  });

  it('undoes the set from the banner, and the tenants show no quota again', async () => {
    const { user } = renderWithApp({ routes: [...changeSetFixtures, ...routes()], hash: '#/tenants' });
    await waitFor(() => expect(why('t2')).toBe(STALE));
    await user.click(within(listRow('acme')).getByRole('checkbox'));
    await user.click(within(listRow('beta')).getByRole('checkbox'));
    await user.click(within(screen.getByRole('group', { name: 'Selected tenants' })).getByRole('button', { name: 'Set quota' }));
    const dialog = screen.getByRole('dialog', { name: 'Set quota · 2 tenants' });
    await user.type(within(dialog).getByLabelText('Quota'), '100');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 2 changes' }));
    await waitFor(() => expect(listCell('beta', 'Quota')).toBe('$0.00 of $100.00 a month'));

    await user.click(screen.getByRole('button', { name: 'Undo all 2' }));
    const undo = await screen.findByRole('dialog', { name: 'Undo · Set quota for 2 tenants' });
    await user.click(await within(undo).findByRole('button', { name: 'Undo 2 changes' }));
    await waitFor(() => expect(listCell('acme', 'Quota')).toBe('No quota'));
    expect(listCell('beta', 'Quota')).toBe('No quota');
  });

  it("reads the quota's budget again when the quota changes, so the tile's reset date is the new window's", async () => {
    const { calls, user } = renderWithApp({ routes: [...changeSetFixtures, ...routes()], hash: '#/tenants/acme' });
    await quotaTile();
    const reads = () => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/budgets/quota.tenant.acme').length;
    const apply = async (button: string, amount: string) => {
      await user.click(screen.getByRole('button', { name: button }));
      const set = screen.getByRole('dialog', { name: 'Set quota · 1 tenant' });
      await user.clear(within(set).getByLabelText('Quota'));
      await user.type(within(set).getByLabelText('Quota'), amount);
      await user.click(within(set).getByRole('button', { name: 'Review changes' }));
      await user.click(await within(set).findByRole('button', { name: 'Apply 1 change' }));
    };
    await apply('Set quota', '100');
    expect(await screen.findByText('$0.00 of $100.00 a month')).toBeTruthy();
    await waitFor(() => expect(reads()).toBe(1));
    // The budget's name is the same after a change, so the read is asked for again by hand.
    await apply('Change the quota', '200');
    expect(await screen.findByText('$0.00 of $200.00 a month')).toBeTruthy();
    await waitFor(() => expect(reads()).toBe(2));
  });

  it("sets and removes a tenant's quota on its page", async () => {
    const { calls, user } = renderWithApp({ routes: [...changeSetFixtures, ...routes()], hash: '#/tenants/acme' });
    expect((await quotaTile()).textContent).toBe('QuotaNone');
    // Set quota is the header's one filled button, after More; with no quota the More menu offers no Remove quota.
    const header = document.querySelector('.hdr') as HTMLElement;
    const filled = () => [...header.querySelectorAll('button.pri')] as HTMLElement[];
    expect(filled().map((x) => x.textContent)).toEqual(['Set quota']);
    expect(more().compareDocumentPosition(filled()[0]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await user.click(more());
    expect(screen.getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Open its calls']);
    await user.keyboard('{Escape}');
    await user.click(screen.getByRole('button', { name: 'Set quota' }));
    const set = screen.getByRole('dialog', { name: 'Set quota · 1 tenant' });
    await user.type(within(set).getByLabelText('Quota'), '100');
    await user.click(within(set).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(set).findByRole('button', { name: 'Apply 1 change' }));
    // A toast says it: a sentence, verb first, with the article and a period.
    expect((await screen.findByText(/^Set a quota of/)).closest('.toast')!.textContent).toContain('Set a quota of $100.00 a month on 1 tenant.');
    expect(await screen.findByText('$0.00 of $100.00 a month')).toBeTruthy();
    // With a quota set, the button says what it does now: it changes that quota.
    expect(filled().map((x) => x.textContent)).toEqual(['Change the quota']);
    expect(within(header).queryByRole('button', { name: 'Set quota' })).toBeNull();
    await user.click(filled()[0]);
    await user.click(within(screen.getByRole('dialog', { name: 'Set quota · 1 tenant' })).getByRole('button', { name: 'Cancel' }));
    // The quota's budget joins the header's facts, as a link.
    expect(within(header).getByRole('link', { name: 'quota.tenant.acme' }).getAttribute('href')).toBe('#/budget/quota.tenant.acme');

    await user.click(more());
    await user.click(screen.getByRole('menuitem', { name: 'Remove quota' }));
    const dialog = screen.getByRole('dialog', { name: 'Remove quota · 1 tenant' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const changes = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(changes).getByText('acme').closest('li')!.textContent).toContain('Quota: $100.00 a month → none.');
    await user.click(within(dialog).getByRole('button', { name: 'Remove 1 quota' }));
    expect((await screen.findByText(/^Removed the quota of/)).closest('.toast')!.textContent).toContain('Removed the quota of 1 tenant.');
    expect((await quotaTile()).textContent).toBe('QuotaNone');
    const posts = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/change-sets');
    expect(posts.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    expect(JSON.parse(posts[1].body!)).toEqual({
      title: 'Remove the quota of 1 tenant', writes: [{ kind: 'budget', name: 'quota.tenant.acme', delete: true }],
    });
  });

  it('opens a tenant', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/tenants' });
    await user.click(await screen.findByRole('link', { name: 'acme' }));
    expect(location.hash).toBe('#/tenants/acme');

    expect(await screen.findByText('fake-k')).toBeTruthy();
    const k = keyRow('fake-k');
    expect(within(k).getByRole('link', { name: 'fake-k' }).getAttribute('href')).toBe('#/vendors/fake-k');
    expect(within(k).getByText('…me-1').closest('.dtbl-after')).toBeTruthy();
    expect(keyCell('fake-k', 'Verified')).toBe('Verified');
    expect(keyCell('fake-k', 'Mode')).toBe('fallback');
    expect(keyCell('fake-k', 'Claims')).toBe('ZDR accountno training on requestregion eu');
    expect(within(k).getByText('ZDR account').getAttribute('title')).toBe('Signed terms, 2026');
    // The date and its author on one line that may end in an ellipsis: the tooltip has both.
    expect(keyCell('fake-k', 'Created')).toBe('Nov 1 by ana@example.com');
    expect(cellAt('Keys', k, 'Created').querySelector('.dtbl-cut')!.getAttribute('title')).toBe('Nov 1 by ana@example.com');
    expect(keyCell('fake-k', 'Last OK')).toBe('3\u00a0min\u00a0ago');
    expect(keyCell('fake-k', 'Last error')).toBe(NONE);
    expect(keyCell('fake-k', 'Calls, 30 days')).toBe('1,204');
    expect(gets(calls, '/admin/v1/tenants/acme/keys')).toHaveLength(1);

    expect(sideLink().getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('heading', { name: 'acme' })).toBeTruthy();
    // The crumbs read Spend / Tenants / acme.
    const crumbs = within(screen.getByRole('navigation', { name: 'Breadcrumb' }));
    expect(crumbs.getByRole('link', { name: 'Spend' })).toBeTruthy();
    expect(document.querySelector('.hdr .crumb')?.getAttribute('href')).toBe('#/tenants');
    expect(crumbs.getByText('acme').getAttribute('aria-current')).toBe('page');

    // The header: the tenant as calls name it, once; its state in words; what it has. A tenant has no id beyond
    // its name, so no id chip says the title a second time.
    const header = document.querySelector('.hdr') as HTMLElement;
    expect(within(header).getByRole('heading', { level: 1 }).textContent).toBe('acme');
    expect(within(header).queryByRole('button', { name: /^Copy the id/ })).toBeNull();
    expect(header.querySelector('.hdr-bar')?.textContent?.split('acme')).toHaveLength(2);
    await waitFor(() => expect(header.querySelector('.si-w')?.textContent).toBe('Active: 60 calls in 30 days'));
    expect((header.querySelector('.si-w') as HTMLElement).dataset.tone).toBe('ok');
    // How many keys, picks and overrides it has is each section's own count: the header repeats none of them, and
    // with no privacy requirement and no quota it has no line of facts at all.
    expect(header.querySelector('.hdr-facts')).toBeNull();
    expect(header.textContent).not.toMatch(/\d (key|stored pick|override)/);
    expect([...document.querySelectorAll('.tn-secs .fsec-h')].map((h) => h.textContent)).toEqual(['Keys1', 'Stored picks0', 'Overrides that apply0', 'Spend, 30 days']);

    // The spend of the last 30 days in tiles; the first two open the tenant's calls.
    const tiles = document.querySelector('.tiles') as HTMLElement;
    const spent = await within(tiles).findByRole('link', { name: 'Spend, 30 days, $3.50' });
    expect(spent.getAttribute('href')).toBe('#/calls?tenant=acme&since=2026-10-25T12%3A00%3A00Z');
    expect(within(tiles).getByRole('link', { name: 'Calls, 30 days, 60' })).toBeTruthy();
    expect(within(tiles).getByRole('group', { name: 'Spend, operator, $2.25' })).toBeTruthy();
    expect(within(tiles).getByRole('group', { name: 'Spend, tenant keys, $1.25' })).toBeTruthy();

    // Spend by payer and by model.
    const cost = (name: string, text: string) => cellAt(name, rowIn(name, text), 'Cost').textContent;
    expect(cost('By payer', 'Tenant keys')).toContain('$1.25');
    expect(cost('By payer', 'Operator')).toContain('$2.25');
    expect(cost('By model', 'small-1')).toContain('$3.50');
    expect(within(table('By model')).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
    const spendReads = gets(calls, '/admin/v1/spend').filter((c) => c.query.get('tenant') === 'acme');
    expect(spendReads.map((c) => c.query.get('by')).sort()).toEqual(['model', 'payer']);
    expect(spendReads.every((c) => c.query.get('since') === '2026-10-25T12:00:00Z')).toBe(true);
  });

  it("draws a tenant's quota as a tile beside its spend, as wide as what it says: the bar, the amounts, when it starts again, and a link to its budget", async () => {
    const quotas: FixtureRoute = {
      method: 'GET', path: '/admin/v1/quotas',
      reply: () => ({ body: { quotas: [
        { budget: 'quota.tenant.beta', tenant: 'beta', limit_usd: 10, window: 'day', alert_at: 0.8, at_limit: 'alert', spent_usd: 1.5, share: 0.15 },
      ] } }),
    };
    const budget: FixtureRoute = {
      method: 'GET', path: '/admin/v1/budgets/quota.tenant.beta',
      reply: () => ({ body: {
        name: 'quota.tenant.beta', spec: { match: { tenant: ['beta'] }, limit: 10, window: 'day', timezone: 'UTC' }, def_hash: 'h', state: 'ok',
        window_start: '2026-11-24T00:00:00Z', resets_at: '2026-11-25T00:00:00Z', spent: 1.5, limit: 10, used: 0.15, bucket_counts: { ok: 1 },
      } }),
    };
    renderWithApp({ routes: [quotas, budget, ...routes()], hash: '#/tenants/beta' });
    await screen.findByText('fake-k');
    // The quota is the last tile of the row of tiles: no card of its own, a page wide, around a short bar.
    const tile = await screen.findByRole('link', { name: /^Quota, / });
    expect(tile.parentElement).toBe(document.querySelector('.tiles'));
    expect(tile.parentElement!.lastElementChild).toBe(tile);
    expect(tile.className).toBe('tile tn-quota');
    expect(document.querySelector('.tn-page > .card')).toBeNull();
    // The whole tile opens the quota's budget, and its name says where it goes.
    expect(tile.getAttribute('href')).toBe('#/budget/quota.tenant.beta');
    await waitFor(() => expect(tile.getAttribute('aria-label')).toBe('Quota, $1.50 of $10.00 a day, resets Nov 25. Opens its budget, quota.tenant.beta'));
    expect(tile.getAttribute('title')).toBe('15% used. At the limit: only alert. Opens the budget quota.tenant.beta.');
    expect(within(tile).getByRole('meter', { name: 'beta quota used' }).getAttribute('aria-valuenow')).toBe('15');
    expect(tile.querySelector('.qt-t')!.textContent).toBe('$1.50 of $10.00 a dayResets Nov 25');
    expect(tile.querySelector('.tn-q-when')!.textContent).toBe('Resets Nov 25');

    // A tenant with no quota has a plain tile that says so, and nothing to open.
    cleanup();
    renderWithApp({ routes: [quotas, budget, ...routes()], hash: '#/tenants/acme' });
    await screen.findByText('fake-k');
    const none = await screen.findByRole('group', { name: 'Quota, None' });
    expect(none.parentElement).toBe(document.querySelector('.tiles'));
    expect(screen.queryByRole('link', { name: /^Quota, / })).toBeNull();

    // When the budget cannot be read the tile still says the amounts and still opens the budget.
    cleanup();
    renderWithApp({ routes: [quotas, ...routes()], hash: '#/tenants/beta' });
    const bare = await screen.findByRole('link', { name: 'Quota, $1.50 of $10.00 a day. Opens its budget, quota.tenant.beta' });
    expect(bare.querySelector('.tn-q-when')).toBeNull();
  });

  it('says a failing key in the header and by the mark that leads its row, and keeps the error and the calls on a phone', async () => {
    renderWithApp({ routes: routes(), hash: '#/tenants/beta' });
    await screen.findByText('fake-k');
    const header = document.querySelector('.hdr') as HTMLElement;
    await waitFor(() => expect(header.querySelector('.si-w')?.textContent).toBe('1 key failing'));
    expect((header.querySelector('.si-w') as HTMLElement).dataset.tone).toBe('fail');
    expect(within(header).getByText('privacy').getAttribute('title')).toBe('An override for this tenant sets a privacy requirement');
    expect(keyCell('fake-k', 'Verified')).toBe('Unverified');
    const err = cellAt('Keys', keyRow('fake-k'), 'Last error');
    // The row says its state once, with the mark before the vendor: the cells after it are plain words.
    const keyMark = keyRow('fake-k').querySelector('td.dtbl-ic [role="img"]') as HTMLElement;
    expect([keyMark.dataset.tone, keyMark.getAttribute('aria-label')]).toEqual(['fail', 'Failing: auth, 2\u00a0h\u00a0ago']);
    expect(err.querySelector('.dtbl-v')?.textContent).toBe('auth, 2\u00a0h\u00a0ago');
    expect(table('Keys').querySelectorAll('[data-tone]')).toHaveLength(1);
    expect(within(keyRow('fake-k')).queryByText('exclusive', { selector: '.chip' })).toBeNull();
    // The keys are the kit's short table in a card, as the picks, the overrides and the spend tables are. A phone
    // row keeps its second line, which the table asks the kit for (twoLine): the vendor, its hint and its calls,
    // then the rest; only the claims and the creation are left off.
    expect(table('Keys').className.split(' ').slice(0, 3)).toEqual(['dtbl', 'brief', 'two']);
    expect(document.querySelector('.tn-rows2')).toBeNull();
    expect(cellAt('Keys', keyRow('fake-k'), 'Calls, 30 days').classList.contains('dtbl-aside')).toBe(true);
    const off = within(table('Keys')).getAllByRole('columnheader').filter((h) => h.classList.contains('hide-phone')).map((h) => h.textContent);
    expect(off).toEqual(['Claims', 'Created']);
  });

  it('folds each section of the page, and opens the tenant\'s calls from the More menu', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/tenants/acme' });
    await screen.findByText('fake-k');
    for (const title of ['Keys', 'Stored picks', 'Overrides that apply', 'Spend, 30 days']) {
      expect(screen.getByRole('button', { name: title }).getAttribute('aria-expanded')).toBe('true');
    }
    // The count of a section's rows is beside its title, not in its name.
    expect(screen.getByRole('button', { name: 'Keys' }).closest('.fsec-h')!.querySelector('.tn-n')!.textContent).toBe('1');
    await user.click(screen.getByRole('button', { name: 'Keys' }));
    expect(screen.getByRole('button', { name: 'Keys' }).getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByRole('table', { name: 'Keys' })).toBeNull();
    await user.click(more());
    await user.click(screen.getByRole('menuitem', { name: 'Open its calls' }));
    expect(location.hash).toBe('#/calls?tenant=acme&since=2026-10-25T12%3A00%3A00Z');
  });

  it('escapes the tenant', async () => {
    const { calls } = renderWithApp({ routes: routes(), hash: '#/tenants/a%2Fb' });
    expect(await screen.findByRole('heading', { name: 'a/b' })).toBeTruthy();
    await waitFor(() => expect(gets(calls, '/admin/v1/tenants/a%2Fb/keys')).toHaveLength(1));
    expect(await screen.findByText(/^No live keys\./)).toBeTruthy();
  });

  it("shows the command that sets a key, for a tenant with none, in the kit's code block with its copy button", async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/tenants/a%2Fb' });
    const note = await screen.findByText(/^No live keys\./);
    expect(note.textContent).toBe("No live keys. Set one from a terminal, with the vendor's name in place of <vendor>:");
    // No command is written inside the sentence: it is the kit's snippet, named, under it.
    expect(note.querySelector('code')).toBeNull();
    const block = screen.getByRole('group', { name: 'Set a key' });
    expect(block.className).toBe('snip');
    expect(note.nextElementSibling).toBe(block);
    // The tenant is in the command, written as a shell takes it.
    expect(block.querySelector('.snip-code')!.textContent).toBe('bobr tenant-key set a/b <vendor> --value -');
    const copy = within(block).getByRole('button', { name: 'Copy code' });
    const written: string[] = [];
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: (t: string) => { written.push(t); return Promise.resolve(); } } });
    await user.click(copy);
    expect(written).toEqual(['bobr tenant-key set a/b <vendor> --value -']);
    expect(await within(block).findByRole('button', { name: 'Copied' })).toBeTruthy();
  });

  it('moves what a narrow window has no room for in the keys to a line under the key, and nothing on a phone', async () => {
    const at = async (width: number) => {
      vi.stubGlobal('matchMedia', (query: string) => ({
        matches: width <= Number(/^\(max-width: (\d+)px\)$/.exec(query)?.[1] ?? 0), addEventListener: () => {}, removeEventListener: () => {},
      }));
      renderWithApp({ routes: routes({ me: { role: 'read' } }), hash: '#/tenants/acme' });
      await screen.findByText('fake-k');
      const heads = within(table('Keys')).getAllByRole('columnheader').map((h) => h.textContent);
      const under = keyRow('fake-k').nextElementSibling?.querySelector('.tn-under')?.textContent;
      cleanup();
      return [heads, under] as const;
    };
    const all = ['Status', 'Vendor', 'Verified', 'Mode', 'Claims', 'Created', 'Last OK', 'Last error', 'Calls, 30 days'];
    try {
      expect(await at(1236)).toEqual([all, undefined]);
      const [heads, under] = await at(1235);
      expect(heads).toEqual(all.filter((h) => h !== 'Claims' && h !== 'Created'));
      expect(under).toMatch(/^Created .+ by \S+/);
      const [narrow, more] = await at(899);
      expect(narrow).toEqual(['Status', 'Vendor', 'Verified', 'Mode', 'Calls, 30 days']);
      expect(more).toMatch(/^Last OK .+ \u00b7 Created /);
      expect(await at(767)).toEqual([all, undefined]);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('an admin revokes a key with an empty note, sent as no header', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ routes: routes({ writes }), hash: '#/tenants/acme' });
    await user.click(await screen.findByRole('button', { name: 'Revoke key fake-k' }));
    const dialog = screen.getByRole('dialog', { name: 'Revoke the key fake-k?' });
    expect(within(dialog).getByText(/This cannot be undone\./).textContent).toContain('Calls for this tenant on fake-k go back');
    expect(within(dialog).getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    await user.click(within(dialog).getByRole('button', { name: 'Revoke' }));
    expect(await screen.findByText('Revoked the key fake-k.')).toBeTruthy();
    await waitFor(() => expect(gets(calls, '/admin/v1/tenants/acme/keys')).toHaveLength(2));
    expect(writes).toHaveLength(1);
    expect(writes[0].method).toBe('DELETE');
    expect(writes[0].path).toBe('/admin/v1/tenants/acme/keys/fake-k');
    expect(writes[0].headers).not.toHaveProperty('X-Bobr-Reason');
    await waitFor(() => expect(screen.queryByLabelText('Note (optional)')).toBeNull());
  });

  it('keeps the revoke form open on a refusal', async () => {
    const { user } = renderWithApp({ routes: routes({ refuse: true }), hash: '#/tenants/acme' });
    await user.click(await screen.findByRole('button', { name: 'Revoke key fake-k' }));
    await user.type(screen.getByLabelText('Note (optional)'), 'The tenant left');
    await user.click(screen.getByRole('button', { name: 'Revoke' }));
    expect((await screen.findByRole('alert')).textContent).toBe('This needs admin or the tenant_keys grant.');
    expect(screen.getByLabelText('Note (optional)')).toBeTruthy();
  });

  it("an admin switches a key's mode with a note", async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ routes: routes({ writes }), hash: '#/tenants/acme' });
    await screen.findByText('fake-k');
    expect(keyCell('fake-k', 'Mode')).toBe('fallback');
    await user.click(screen.getByRole('button', { name: 'Set key fake-k to exclusive' }));
    expect(within(screen.getByRole('dialog', { name: 'Set the key fake-k to exclusive?' })).getByText(/With exclusive, they fail instead\./)).toBeTruthy();
    await user.type(screen.getByLabelText('Note (optional)'), 'Never fall back for this tenant');
    await user.click(screen.getByRole('button', { name: 'Set to exclusive' }));
    await waitFor(() => expect(gets(calls, '/admin/v1/tenants/acme/keys')).toHaveLength(2));
    expect(writes).toHaveLength(1);
    expect(writes[0].method).toBe('PATCH');
    expect(writes[0].path).toBe('/admin/v1/tenants/acme/keys/fake-k');
    expect(writes[0].body).toBe('{"mode":"exclusive"}');
    expect(writes[0].headers['X-Bobr-Reason']).toBe('Never fall back for this tenant');
    expect(await screen.findByText('Set the key fake-k to exclusive.')).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('keeps the mode form open on a refusal', async () => {
    const { user } = renderWithApp({ routes: routes({ refuse: true }), hash: '#/tenants/acme' });
    await user.click(await screen.findByRole('button', { name: 'Set key fake-k to exclusive' }));
    await user.type(screen.getByLabelText('Note (optional)'), 'Never fall back');
    await user.click(screen.getByRole('button', { name: 'Set to exclusive' }));
    expect((await screen.findByRole('alert')).textContent).toBe('This needs admin or the tenant_keys grant.');
    expect(screen.getByLabelText('Note (optional)')).toBeTruthy();
  });

  it('a change user deletes a pick, and sees no Revoke', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ routes: routes({ writes, me: { role: 'change' } }), hash: '#/tenants/t2' });
    expect(await screen.findByText('fake-j')).toBeTruthy();
    // The row's one action is in its menu, not a button of its own.
    const menu = await screen.findByRole('button', { name: 'More for pick operation support.reply' });
    expect(screen.queryByRole('button', { name: /^Delete/ })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Revoke/ })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Set key/ })).toBeNull();

    await user.click(menu);
    expect(screen.getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Delete']);
    await user.click(screen.getByRole('menuitem', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete the pick?' });
    expect(within(dialog).getByText(/This cannot be undone\./).textContent).toContain("sends this tenant's calls to the operation's model");
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }));
    expect(await screen.findByText('Deleted the pick for operation support.reply.')).toBeTruthy();
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].method).toBe('DELETE');
    expect(writes[0].path).toBe('/admin/v1/picks?operation=support.reply&tenant=t2');
    expect(writes[0].headers).not.toHaveProperty('X-Bobr-Reason');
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
    expect(keyCell('fake-k', 'Mode')).toBe('fallback');
    expect(screen.getByText('fallback').getAttribute('title')).toBe("calls move to the operator's key when this key fails");
    await screen.findByText('No stored picks');
    expect(screen.queryByRole('button', { name: /Revoke|Set key|Delete|Set quota/ })).toBeNull();
    // The More menu still opens the tenant's calls, and offers nothing that writes.
    await user.click(more());
    expect(screen.getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Open its calls']);
    await user.keyboard('{Escape}');

    await user.click(document.querySelector<HTMLAnchorElement>('.hdr .crumb')!);
    await waitFor(() => expect(why('t2')).toBe(STALE));
    expect(within(listTable()).queryAllByRole('checkbox')).toHaveLength(0);
    expect(screen.queryByRole('group', { name: 'Selected tenants' })).toBeNull();
    expect(screen.queryByRole('button', { name: /Revoke|Set key|Delete/ })).toBeNull();

    // t2 has picks, so a pick's menu would show here.
    await user.click(screen.getByRole('link', { name: 't2' }));
    expect(await screen.findByText('alt-1')).toBeTruthy();
    expect(screen.getByText('fake-j')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Revoke|Set key|Delete|More for pick/ })).toBeNull();
  });

  it('stale picks', async () => {
    const { calls } = renderWithApp({ routes: routes(), hash: '#/tenants/t2' });
    // The pick's mark leads its row, amber with the kit's word; a group's pick is never resolved, so its mark is empty.
    const pickMark = (text: RegExp) => {
      const m = pickRow(text).querySelector('td.dtbl-ic [role="img"]') as HTMLElement;
      return [m.dataset.tone, m.getAttribute('aria-label')];
    };
    await screen.findByRole('table', { name: 'Stored picks' });
    await waitFor(() => expect(pickMark(/^operation/)).toEqual(['warn', 'Stale']));
    // The mark says it, once: no column repeats "Stale" in words, and the mark's tooltip says what it means.
    expect(within(table('Stored picks')).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Status', 'Scope', 'Model', 'Set', '']);
    expect(pickRow(/^operation/).textContent).not.toMatch(/stale/i);
    expect(pickRow(/^operation/).querySelector('td.dtbl-ic [role="img"]')!.getAttribute('title')).toBe("The operation no longer allows this model: calls run on the operation's model");
    // Why it is not used is in the row too, beside the model: the mark alone would say it only to a pointer.
    expect(pickCell(/^operation/, 'Model')).toBe("alt-1No longer allowed, so calls run on the operation's model");
    expect(pickRow(/^group/).querySelector('.tn-stale')).toBeNull();
    // The model is the chip the calls table draws one with.
    expect(within(pickRow(/^operation/)).getByRole('link', { name: 'alt-1' }).className).toBe('chip ol');
    // What a pick applies to: the kind in grey words, the name in the color of the text, as a scope of the Budgets list.
    expect([...table('Stored picks').querySelectorAll('.tn-k')].map((k) => k.textContent).sort()).toEqual(['group', 'operation']);
    expect(pickRow(/^operation/).querySelector('.tn-k')!.nextElementSibling!.tagName).toBe('A');
    expect(pickMark(/^group/)).toEqual(['none', 'Not checked']);
    // The picks are the kit's short table too, and a phone row keeps its model and who set it on a second line.
    expect(table('Stored picks').className.split(' ').slice(0, 3)).toEqual(['dtbl', 'brief', 'two']);
    expect(pickRow(/^group/).textContent).not.toContain('Not checked');
    expect(pickCell(/^operation/, 'Set')).toBe('by bo@example.com, Nov 10');
    expect(within(pickRow(/^operation/)).getByRole('link', { name: 'alt-1' }).getAttribute('href')).toBe('#/models/alt-1');
    expect(within(pickRow(/^group/)).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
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
    // The kit's dash for a value there is none of.
    for (const h of ['Last OK', 'Last error', 'Calls, 30 days']) expect(keyCell('fake-k', h)).toBe(NONE);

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
      expect(listCell(t, 'Spend, 30 days')).toBe(NONE);
      expect(listCell(t, 'Spend, operator')).toBe(NONE);
      expect(listCell(t, 'Spend, tenant keys')).toBe(NONE);
    }
    expect(listCell('acme', 'Keys')).toBe('1');
  });

  it('lists the overrides that apply', async () => {
    renderWithApp({ routes: routes(), hash: '#/tenants/beta' });
    const row = (await screen.findByText('beta-private')).closest('tr') as HTMLElement;
    const name = 'Overrides that apply';
    // A short table in a card: the kit's brief table.
    expect(table(name).classList.contains('brief')).toBe(true);
    expect(within(table(name)).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Name', 'Scope', 'Settings']);
    expect(cellAt(name, row, 'Scope').querySelector('.dtbl-v')!.textContent).toBe('operation support.reply');
    expect(within(row).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    expect(cellAt(name, row, 'Settings').querySelector('.dtbl-v')!.textContent).toBe('privacy, thinking');
    // Privacy is a grey chip after the name: violet is for what is selected.
    expect(within(row).getByText('privacy').className).toBe('chip sm');
    expect(within(row).getByText('privacy').closest('.dtbl-after')).toBeTruthy();
  });

  it('says when only the payer split cannot be read', async () => {
    renderWithApp({ routes: routes({ paidFails: true }), hash: '#/tenants' });
    expect(await screen.findByText('The payer split could not be read: since is not a time')).toBeTruthy();
    expect(screen.queryByText(/^Spend by tenant could not be read/)).toBeNull();
    await screen.findByRole('link', { name: 'acme' });
    expect(listCell('acme', 'Spend, 30 days')).toBe('$3.50');
    expect(listCell('acme', 'Spend, operator')).toBe(NONE);
    expect(listCell('acme', 'Spend, tenant keys')).toBe(NONE);
  });

  it('says what each empty part of a tenant would hold, with the next step for who may take it', async () => {
    // The kit's empty state a title stands in: its sentence, then its button or link.
    const part = async (title: string) => {
      const box = (await screen.findByText(title)).closest('.empty')!;
      return [box.querySelector('.empty-b')!.textContent, ...[...box.querySelectorAll('.empty-a a, .empty-a button')].map((a) => `${a.textContent} -> ${a.getAttribute('href')}`)];
    };
    renderWithApp({ routes: routes({ me: { role: 'change' } }), hash: '#/tenants/nobody' });
    expect(await part('No stored picks')).toEqual([
      'A model chosen for this tenant on an operation or a group shows here.',
      'How stored picks work -> https://github.com/Ken-Technology/bobr/blob/main/docs/tenancy.md#stored-picks',
    ]);
    expect(await part('No overrides name this tenant')).toEqual([
      "An override changes an operation's settings for this tenant, and is added on the operation's page.",
      'Open Operations -> #/operations',
    ]);
    // Only a call fills the spend: no button of the page makes one.
    expect(await part('No calls in the last 30 days')).toEqual(["This tenant's spend by payer and by model shows here once a call names it."]);
    cleanup();

    // A reader cannot write an override, so the list does not send them to where one is written.
    renderWithApp({ routes: routes({ me: { role: 'read' } }), hash: '#/tenants/nobody' });
    expect(await part('No overrides name this tenant')).toEqual(["An override changes an operation's settings for this tenant."]);
  });

  for (const tenant of ['..', '.']) {
    it(`a tenant named ${tenant} reads no key route`, async () => {
      // What a browser does: it drops "." and ".." from a path, so ".." reaches GET /admin/v1/keys,
      // which answers a list of API keys.
      const browser: FixtureRoute = { method: 'GET', path: /\/\.\.?\//, reply: () => ({ body: [{ name: 'k1' }] }) };
      const { calls } = renderWithApp({ routes: [browser, ...routes()], hash: `#/tenants/${tenant}` });
      expect(await screen.findByRole('heading', { name: tenant })).toBeTruthy();
      expect(await screen.findByText("This tenant's keys cannot be read: its name is a path segment.")).toBeTruthy();
      expect(await screen.findByText('No stored picks')).toBeTruthy();
      expect(await screen.findByText('No overrides name this tenant')).toBeTruthy();
      expect(await screen.findByText('No calls in the last 30 days')).toBeTruthy();
      expect(calls.filter((c) => /\/keys(\/|$)/.test(new URL(c.path, 'http://h').pathname))).toEqual([]);
      expect(screen.queryByRole('button', { name: /Revoke|Set key/ })).toBeNull();
    });
  }

  it('a keys answer of another shape does not blank the page', async () => {
    const odd: FixtureRoute = { method: 'GET', path: '/admin/v1/tenants/odd/keys', reply: () => ({ body: [{ name: 'k1' }] }) };
    renderWithApp({ routes: [odd, ...routes()], hash: '#/tenants/odd' });
    expect(await screen.findByText('No stored picks')).toBeTruthy();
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
    // An icon, a sentence and one action; with no tenant there is nothing to search, so no toolbar.
    const title = await screen.findByText('No tenants in the last 30 days');
    const box = title.closest('.empty') as HTMLElement;
    expect(box.querySelector('svg')).toBeTruthy();
    expect(within(box).getByText('A call names its tenant in the X-Bobr-Tenant header.')).toBeTruthy();
    expect(within(box).getAllByRole('link').map((l) => l.textContent)).toEqual(['Send a call']);
    expect(screen.queryByRole('toolbar', { name: 'Tenants' })).toBeNull();
  });

  it('says what failed in place of the list, with a way to try again', async () => {
    let fail = true;
    const broken: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/override',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the overrides cannot be read' } } } : { body: OVERRIDES }),
    };
    const { user } = renderWithApp({ routes: [broken, ...routes()], hash: '#/tenants' });
    expect((await screen.findByRole('alert')).textContent).toContain('the overrides cannot be read');
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(why('beta')).toBe(FAILING));
  });

  it('says a tenant quota that blocks is Blocking, as a budget is, with no budget link: only Keys and agents names the budget', async () => {
    const blocked: FixtureRoute = {
      method: 'GET', path: '/admin/v1/quotas',
      reply: () => ({ body: { quotas: [{
        budget: 'quota.tenant.acme', tenant: 'acme', limit_usd: 5, window: 'month', alert_at: 0.8, at_limit: 'block', spent_usd: 9, share: 1.8,
      }] } }),
    };
    renderWithApp({ routes: [blocked, ...routes()], hash: '#/tenants' });
    await waitFor(() => expect(listRow('acme').querySelector('.qt-over')?.textContent).toBe('Blocking'));
    expect(within(listRow('acme')).queryByRole('link', { name: 'quota.tenant.acme' })).toBeNull();
  });
});
