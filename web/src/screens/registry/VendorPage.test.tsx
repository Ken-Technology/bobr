// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { ApiObject } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as registry } from './fixtures';
import { listingState } from './VendorPage';

const all = [...registry, ...capacity, ...catalog, ...spend];
const card = (title: string) => screen.getByRole('heading', { name: title }).closest('.card') as HTMLElement;
const rowsOf = (label: string) => within(screen.getByRole('table', { name: label })).getAllByRole('row').slice(1).map((r) => r.textContent ?? '');
// header is the page's header bar.
const header = () => document.querySelector('header.hdr') as HTMLElement;
const propOf = (label: string) => screen.getByText(label, { selector: 'dt' }).nextElementSibling?.textContent;

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// vendorsAre answers the vendor list with these vendors, ahead of the registry fixtures.
const vendorsAre = (vendors: [string, object][]): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/objects/vendor',
  reply: () => ({
    body: vendors.map(([name, spec]): ApiObject => ({
      project: 'demo', kind: 'vendor', name, version: 1, spec: spec as ApiObject['spec'], updated_at: '2026-12-01T00:00:00Z', updated_by: 'ana@example.com',
    })),
  }),
});

// modelsAre answers the model list with these models, ahead of the registry fixtures.
const modelsAre = (models: [string, object][]): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/objects/model',
  reply: () => ({
    body: models.map(([name, spec]): ApiObject => ({
      project: 'demo', kind: 'model', name, version: 1, spec: spec as ApiObject['spec'], updated_at: '2026-12-01T00:00:00Z', updated_by: 'ana@example.com',
    })),
  }),
});

const notBuilt = (path: string): FixtureRoute => ({
  method: 'GET', path, reply: () => ({ status: 404, body: { error: { code: 'not_found', message: `${path} is not built yet` } } }),
});

describe('vendor page', () => {
  it('opens from the vendor list', async () => {
    await renderSettled({ routes: all, hash: '#/vendors' });
    expect(screen.getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
  });

  it('names the vendor under a Vendors crumb, with its calls, spend and models', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    expect(within(header()).getByRole('link', { name: 'Vendors' }).getAttribute('href')).toBe('#/vendors');
    expect(within(header()).getByRole('heading', { level: 1 }).textContent).toBe('fake-a');
    expect(propOf('Calls, 7 days')).toMatch(/^[\d,]+$/);
    expect(screen.getByText('Calls, 7 days', { selector: 'dt' }).nextElementSibling?.querySelector('a')?.getAttribute('href')).toMatch(/^#\/calls\?vendor=fake-a&since=/);
    expect(propOf('Spend, 7 days')).toMatch(/^\$/);
    expect(propOf('Models')).toBe('5 in this project');
  });

  it('says the calls and spend could not be read when the report fails', async () => {
    const failing: FixtureRoute = { method: 'GET', path: '/admin/v1/spend', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no' } } }) };
    await renderSettled({ routes: [failing, ...all], hash: '#/vendors/fake-a' });
    expect(propOf('Calls and spend, 7 days')).toBe('Could not be read');
    expect(screen.queryByText('Calls, 7 days')).toBeNull();
  });

  it('shows how bobr connects, without the key', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const c = card('Connection');
    expect(within(c).getByText('https://fake-a.example.com/v1')).toBeTruthy();
    expect(c.textContent).toContain('From secret fake-a-key');
    expect(c.textContent).toContain('No extra headers');
    expect(c.textContent).toContain('ZDR');
  });

  it('counts the headers and hides their values', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-b' });
    const c = card('Connection');
    expect(c.textContent).toContain('1 extra header, value hidden');
    expect(c.textContent).not.toMatch(/\bone\b/);
  });

  it('shows the limits each route sets next to the load, across models', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const rows = rowsOf('Limits and load');
    expect(rows.map((r) => r.split('Vendor id')[0])).toEqual(['embed-1', 'large-1', 'mid-1', 'small-1', 'small-2']);
    expect(rows.find((r) => r.startsWith('large-1'))).toMatch(/fake-a\/large-1.*First choice.*No limits.*9 of 24 learned/);
    expect(rows.find((r) => r.startsWith('small-1'))).toMatch(/Fallback 1/);
    expect(rows.find((r) => r.startsWith('small-2'))).toMatch(/3 of 3\.6 learned.*2 min ago/);
    expect(rows.find((r) => r.startsWith('embed-1'))).toContain('Not measured');
    const table = screen.getByRole('table', { name: 'Limits and load' });
    expect(within(table).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
    expect(within(card('Limits and load')).getByRole('list', { name: 'Holds' }).textContent).toContain('4 min left');
    expect(within(card('Limits and load')).getByText('Limits are set on each model\'s route.')).toBeTruthy();
  });

  it('asks for this vendor\'s load only', async () => {
    const { calls } = await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const asked = calls.filter((c) => c.path === '/admin/v1/capacity');
    expect(asked.length).toBeGreaterThan(0);
    expect(asked.every((c) => c.query.get('vendor') === 'fake-a' && !c.query.get('model'))).toBe(true);
  });

  it('keeps the rows on a server that does not report load', async () => {
    await renderSettled({ routes: [notBuilt('/admin/v1/capacity'), ...all], hash: '#/vendors/fake-a' });
    const rows = rowsOf('Limits and load');
    expect(rows).toHaveLength(5);
    expect(rows.every((r) => r.includes('Not measured'))).toBe(true);
    expect(within(card('Limits and load')).getByText('This server does not report live load.')).toBeTruthy();
    expect(within(card('Limits and load')).queryByRole('list', { name: 'Holds' })).toBeNull();
  });

  it('says so when no model routes to the vendor', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-j' });
    expect(within(card('Limits and load')).getByText('No model in this project routes to fake-j.')).toBeTruthy();
    expect(propOf('Models')).toBe('None in this project');
  });

  it('lists the models the vendor lists, with what is new', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const rows = rowsOf('Models fake-a lists');
    expect(rows.find((r) => r.startsWith('fake-a/swift-4'))).toContain('New');
    expect(rows.find((r) => r.startsWith('fake-a/swift-2'))).toMatch(/Gone since/);
    expect(rows.find((r) => r.startsWith('fake-a/small-1'))).toContain('Not matched');
    expect(rows.find((r) => r.startsWith('fake-a/large-1'))).toMatch(/large-1.*Listed/);
    const table = screen.getByRole('table', { name: 'Models fake-a lists' });
    expect(within(table).getByRole('link', { name: 'acme/swift-3' }).getAttribute('href')).toBe('#/catalog/acme/swift-3');
    expect(within(table).getByRole('link', { name: 'small-2' }).getAttribute('href')).toBe('#/models/small-2');
    await user.click(within(card('Models fake-a lists')).getByRole('button', { name: 'New' }));
    expect(rowsOf('Models fake-a lists')).toHaveLength(1);
    await user.click(within(card('Models fake-a lists')).getByRole('button', { name: 'In this project' }));
    expect(rowsOf('Models fake-a lists').map((r) => r.split('Catalog model')[0])).toEqual(['fake-a/large-1', 'fake-a/small-1', 'fake-a/small-2']);
    await user.click(within(card('Models fake-a lists')).getByRole('button', { name: 'Gone' }));
    expect(rowsOf('Models fake-a lists')).toEqual([expect.stringMatching(/^fake-a\/swift-2/)]);
  });

  it('asks for this vendor\'s model list only', async () => {
    const { calls } = await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const asked = calls.filter((c) => c.path === '/admin/v1/catalog/listings');
    expect(asked.length).toBeGreaterThan(0);
    expect(asked.every((c) => c.query.get('vendor') === 'fake-a')).toBe(true);
  });

  it('says so when bobr has read no model list from the vendor', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-j' });
    expect(within(card('Models fake-j lists')).getByText('bobr has not read a model list from this vendor.')).toBeTruthy();
  });

  it('says how prices are set, and keeps the history', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const prices = card('Prices');
    expect(prices.textContent).toContain('Prices may come from the catalog');
    expect(prices.textContent).not.toContain('Prices are set by hand');
    expect(prices.textContent).toContain('Catalog provider fake-a');
    expect(screen.getByRole('heading', { name: 'History' })).toBeTruthy();
  });

  it('says prices are set by hand, and where the model list comes from', async () => {
    const vendors = vendorsAre([['fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', catalog: { prices: 'manual', list: 'openai' } }]]);
    await renderSettled({ routes: [vendors, ...all], hash: '#/vendors/fake-a' });
    const prices = card('Prices');
    expect(prices.textContent).toContain('Prices are set by hand');
    expect(prices.textContent).toContain('Model list from openai');
    expect(card('Connection').textContent).toContain('No key');
  });

  it('reads a catalog block with no price setting as prices that may come from the catalog', async () => {
    const vendors = vendorsAre([['fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', catalog: { list: 'off' } }]]);
    await renderSettled({ routes: [vendors, ...all], hash: '#/vendors/fake-a' });
    const prices = card('Prices');
    expect(prices.textContent).toContain('Prices may come from the catalog');
    expect(prices.textContent).toContain('No model list');
  });

  it('says so for a vendor with no catalog settings', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-c' });
    expect(within(card('Prices')).getByText('This vendor has no catalog settings.')).toBeTruthy();
  });

  it('gives an admin the vendor list\'s editors', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    expect(within(header()).getByRole('button', { name: 'Edit vendor fake-a' })).toBeTruthy();
    expect(within(header()).queryByRole('button', { name: 'Mapping of vendor fake-a' })).toBeNull();
    await user.click(within(header()).getByRole('button', { name: 'Edit privacy of vendor fake-a' }));
    expect(screen.getByText('Privacy of fake-a', { selector: '.ph-t' })).toBeTruthy();
  });

  it('shows Mapping for a mapped vendor', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-j' });
    expect(within(header()).getByRole('button', { name: 'Mapping of vendor fake-j' })).toBeTruthy();
  });

  it('shows no editors below admin', async () => {
    await renderSettled({ routes: [signedInAs('change'), ...all], hash: '#/vendors/fake-j' });
    for (const name of [/Edit/, /Mapping/, /Privacy/]) {
      expect(within(header()).queryByRole('button', { name })).toBeNull();
    }
  });

  it('says so for an unknown vendor', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-x' });
    expect(screen.getByText('No vendor named fake-x.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All vendors' }).getAttribute('href')).toBe('#/vendors');
  });

  it('shows the limits a route entry sets, and counts live entries only', async () => {
    // lim-1 sets limits on fake-a; bat-1 sends fake-a/small-1 only through the vendor's batch lane.
    const models = modelsAre([
      ['lim-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/large-1', limits: { concurrency: 4, rpm: 600 } }] }] }],
      ['bat-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-1' }, { vendor: 'fake-a', vendor_model: 'fake-a/small-1', lane: 'batch' }] }] }],
    ]);
    await renderSettled({ routes: [models, ...all], hash: '#/vendors/fake-a' });
    const rows = rowsOf('Limits and load');
    expect(rows).toHaveLength(1);
    expect(rows[0]).toMatch(/^lim-1.*4 at once, 600 per minute/);
    expect(propOf('Models')).toBe('1 in this project');
  });

  it('names a model that uses a listed id on any lane as in this project', async () => {
    const models = modelsAre([
      ['bat-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-1' }, { vendor: 'fake-a', vendor_model: 'fake-a/small-1', lane: 'batch' }] }] }],
    ]);
    const { user } = await renderSettled({ routes: [models, ...all], hash: '#/vendors/fake-a' });
    const table = screen.getByRole('table', { name: 'Models fake-a lists' });
    expect(within(table).getByRole('link', { name: 'bat-1' }).getAttribute('href')).toBe('#/models/bat-1');
    await user.click(within(card('Models fake-a lists')).getByRole('button', { name: 'In this project' }));
    expect(rowsOf('Models fake-a lists')).toEqual([expect.stringMatching(/^fake-a\/small-1.*bat-1/)]);
  });

  it('marks a listing new for 7 days and gone once dropped', () => {
    const now = new Date('2026-12-15T12:00:00Z');
    const l = (first_seen: string, gone_since?: string) => ({ project: 'p', vendor: 'v', vendor_model: 'm', model_id: '', first_seen, last_seen: first_seen, missed: 0, gone_since });
    expect(listingState(l('2026-12-10T00:00:00Z'), now)).toBe('new');
    expect(listingState(l('2026-12-01T00:00:00Z'), now)).toBe('listed');
    expect(listingState(l('2026-12-10T00:00:00Z', '2026-12-14T00:00:00Z'), now)).toBe('gone');
  });
});
