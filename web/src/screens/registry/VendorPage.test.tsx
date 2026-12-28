// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiObject } from '../../api/types';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as capacity, resetReleased, TENANT_B_KEY } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { vendorModelRoutes } from '../inbox/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as upstream } from '../upstream/fixtures';
import { fixtures as registry } from './fixtures';
import { addable, type Listed, statusText } from './VendorListings';

// DAY answers the vendor's calls and cost of the last 24 hours, which the header asks the analytics query for.
const dayAsked: { grain?: string; by?: string[]; where?: string; since?: string }[] = [];
const DAY: FixtureRoute = {
  method: 'POST', path: '/admin/v1/query',
  reply: (req) => {
    dayAsked.push(JSON.parse(req.body ?? '{}') as (typeof dayAsked)[number]);
    return { body: { columns: [], filters: [], source: 'rollup', approximate: false, rows: [{ keys: ['fake-a'], values: [988, 7.83] }], totals: { keys: [], values: [988, 7.83] } } };
  },
};
const all = [DAY, ...vendorModelRoutes(), ...registry, ...capacity, ...catalog, ...spend];
const card = (title: string) => screen.getByRole('heading', { name: title }).closest('.card') as HTMLElement;
const rowsOf = (label: string) => within(screen.getByRole('table', { name: label })).getAllByRole('row').slice(1).map((r) => r.textContent ?? '');
// header is the page's header bar.
const header = () => document.querySelector('header.hdr') as HTMLElement;
// factOf is a chip of the header's line of facts: its value, after the label in grey.
const factChip = (label: string) => [...header().querySelectorAll('.hdr-facts .chip')].find((c) => c.querySelector('.faint')?.textContent === label);
const factOf = (label: string) => factChip(label)?.textContent?.slice(label.length);

// toasts is what the toasts on screen say.
const toasts = () => [...document.querySelectorAll('.toasts [role="status"]')].map((t) => t.textContent);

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
  // A release in one test must not take the hold away from the next.
  beforeEach(() => resetReleased());

  it('opens from the vendor list', async () => {
    await renderSettled({ routes: all, hash: '#/vendors' });
    expect(screen.getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
  });

  it('counts the calls of the last 24 hours made under a name the vendor had, as the list its chip opens does', async () => {
    // fake-a was fake-old until today: the calls before the rename are under that name.
    const renamed: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/vendor',
      reply: async (req) => {
        const list = JSON.parse((await fixtureTransport(registry)(req)).body) as { name: string }[];
        return { body: list.map((o) => (o.name === 'fake-a' ? { ...o, former_names: ['fake-old'] } : o)) };
      },
    };
    const day: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: (req) => {
        dayAsked.push(JSON.parse(req.body ?? '{}') as (typeof dayAsked)[number]);
        const rows = [{ keys: ['fake-a'], values: [0, 0] }, { keys: ['fake-old'], values: [988, 7.83] }];
        return { body: { columns: [], filters: [], source: 'rollup', approximate: false, rows, totals: { keys: [], values: [988, 7.83] } } };
      },
    };
    const before = dayAsked.length;
    await renderSettled({ routes: [renamed, day, ...all], hash: '#/vendors/fake-a' });
    expect(factOf('Formerly')).toBe('fake-old');
    // Not "0 calls" beside a chip whose list shows the 988.
    expect(factOf('Last 24 hours')).toBe('988 calls, $7.83');
    expect(dayAsked.slice(before).map((q) => q.where)).toEqual(['vendor:fake-a,fake-old']);
    expect(factChip('Last 24 hours')?.getAttribute('href')).toMatch(/^#\/calls\?vendor=fake-a&since=/);
  });

  it('names the vendor under a Vendors crumb, with its calls, spend and models', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    expect(within(header()).getByRole('link', { name: 'Vendors' }).getAttribute('href')).toBe('#/vendors');
    expect(within(header()).getByRole('heading', { level: 1 }).textContent).toBe('fake-a');
    // The facts are the kit's line of chips under the header's bar, not a list of the page's own.
    expect(document.querySelector('dl.props')).toBeNull();
    // Its calls and spend are of the last 24 hours, the range the lists' numbers are of.
    expect([...header().querySelectorAll('.hdr-facts .chip .faint')].map((l) => l.textContent)).toEqual(['Last 24 hours', 'Models', 'Updated']);
    expect(factOf('Last 24 hours')).toBe('988 calls, $7.83');
    expect(header().textContent).not.toContain('7 days');
    const asked = dayAsked[dayAsked.length - 1];
    expect([asked.grain, asked.by, asked.where]).toEqual(['attempts', ['vendor'], 'vendor:fake-a']);
    // The chip of the calls and spend opens those calls, from the hour the numbers start at. It is a fact of the
    // vendor, so it is the tinted chip the facts beside it are and a model's page draws for its own 24 hours, also
    // though it leads somewhere: never the ringed tag of a record.
    const calls = factChip('Last 24 hours') as HTMLElement;
    expect(calls.getAttribute('href')).toBe(`#/calls?vendor=fake-a&since=${encodeURIComponent(asked.since!)}`);
    expect([calls.tagName, calls.className]).toEqual(['A', 'chip']);
    expect([factChip('Models')!.tagName, factChip('Models')!.className]).toEqual(['SPAN', 'chip']);
    expect(factOf('Models')).toBe('5 in this project');
    // The version is the header's outlined chip, after the name and before the status, as on every record page.
    const version = header().querySelector('.hdr-bar > .chip') as HTMLElement;
    expect(version.textContent).toMatch(/^v\d+$/);
    expect(['ol', 'mono'].every((c) => version.classList.contains(c))).toBe(true);
    expect(version.getAttribute('aria-label')).toMatch(/^Version \d+$/);
    expect(version.previousElementSibling?.tagName).toBe('H1');
    expect(version.nextElementSibling?.classList.contains('si-w')).toBe(true);
    expect(factOf('Updated')).toMatch(/^\S+, .+\u00a0ago$/);
  });

  it('says the calls and spend could not be read when the report fails', async () => {
    const failing: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no' } } }) };
    await renderSettled({ routes: [failing, ...all], hash: '#/vendors/fake-a' });
    expect(factOf('Calls and spend, 24 hours')).toBe('Could not be read');
    expect(factChip('Last 24 hours')).toBeUndefined();
  });

  it('shows how bobr connects, without the key', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const c = card('Connection');
    expect(within(c).getByText('https://fake-a.example.com/v1')).toBeTruthy();
    expect(c.textContent).toContain('From secret fake-a-key');
    expect(c.textContent).toContain('No extra headers');
    expect(c.textContent).toContain('Zero retention');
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
    expect(within(screen.getByRole('table', { name: 'Limits and load' })).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(
      ['Model', 'Vendor id', 'Place', 'Route limits', 'Load now', 'Limit a minute', 'Last rate limit']);
    // A phone keeps Limit a minute, as the model page does.
    expect(within(screen.getByRole('table', { name: 'Limits and load' })).getAllByRole('columnheader')
      .filter((h) => h.classList.contains('hide-phone'))).toHaveLength(0);
    // With Limit a minute beside it, a vendor id such as fake-a/embed-1 broke at its hyphen: it keeps to one line.
    const ids = within(screen.getByRole('table', { name: 'Limits and load' })).getAllByText(/^fake-a\//);
    expect(ids.map((s) => s.textContent)).toEqual(['fake-a/embed-1', 'fake-a/large-1', 'fake-a/mid-1', 'fake-a/small-1', 'fake-a/small-2']);
    expect(ids.every((s) => s.classList.contains('ld-nw') && s.closest('.ld') !== null)).toBe(true);
    expect(rows.find((r) => r.startsWith('large-1'))).toMatch(/500 calls · 200,000 tokens a minute.*from the vendor's headers.*None recorded/);
    expect(rows.map((r) => r.split('Vendor id')[0])).toEqual(['embed-1', 'large-1', 'mid-1', 'small-1', 'small-2']);
    expect(rows.find((r) => r.startsWith('large-1'))).toMatch(/fake-a\/large-1.*Tier 0, first choice.*No limits.*9 in flight of 24 learned/);
    expect(rows.find((r) => r.startsWith('small-1'))).toMatch(/Tier 1, fallback/);
    // The place is a few words: it stays on one line, so every row is one row high.
    const places = within(screen.getByRole('table', { name: 'Limits and load' })).getAllByText(/^Tier \d, /);
    expect(places.map((p) => p.textContent)).toEqual(['Tier 0, first choice', 'Tier 0, first choice', 'Tier 0, first choice', 'Tier 1, fallback', 'Tier 0, first choice']);
    expect(places.every((p) => p.classList.contains('ld-nw'))).toBe(true);
    expect(rows.find((r) => r.startsWith('small-2'))).toMatch(/3 in flight of 4 learned.*2\u00a0min\u00a0ago, 4 in the last hour/);
    expect(rows.find((r) => r.startsWith('embed-1'))).toContain('Not measured');
    const table = screen.getByRole('table', { name: 'Limits and load' });
    // A model is the kit's tag for a model, as on the Operations and the Families lists: the icon, the id, one link.
    const model = within(table).getByRole('link', { name: 'large-1' });
    expect(model.getAttribute('href')).toBe('#/models/large-1');
    expect(['chip', 'ol'].every((c) => model.classList.contains(c))).toBe(true);
    expect(model.querySelector('svg')).toBeTruthy();
    expect(within(card('Limits and load')).getByRole('list', { name: 'Holds' }).textContent)
      .toContain(`Tenant key ${TENANT_B_KEY} is skipped for 4 more minutes: fake-a said its account has no money 6\u00a0min\u00a0ago.`);
    // fake-a's rows show Trying again (small-2) and Not measured (embed-1); its holds are sentences, not a column.
    expect(within(card('Limits and load')).getByText(/^Load now is the calls/).textContent).toBe(
      'Load now is the calls in flight against how many at once bobr has learned the vendor takes. ' +
      'Trying again means the next call tests the vendor. Not measured means bobr has no live reading yet.');
  });

  it('says on each model row when bobr stopped sending there', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const rows = rowsOf('Limits and load');
    expect(rows.find((r) => r.startsWith('small-2'))).toMatch(/3 in flight of 4 learned.*Trying again with the next call/);
    expect(rows.find((r) => r.startsWith('large-1'))).not.toMatch(/Stopped|Trying again/);
  });

  it("says on every model row when the vendor's own circuit stops them all, until its hold is released", async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors/fake-c' });
    const rows = rowsOf('Limits and load');
    expect(rows.length).toBeGreaterThan(1);
    for (const r of rows) expect(r).toMatch(/Load now.*Stopped for every model, 3 min left/);
    const chips = within(screen.getByRole('table', { name: 'Limits and load' })).getAllByText('Stopped for every model, 3 min left');
    expect(chips.every((c) => c.getAttribute('data-tone') === 'fail')).toBe(true);
    // Releasing the operator key's hold ends the vendor's circuit, as the server's release does.
    await user.click(within(card('Limits and load')).getByRole('button', { name: 'Release hold' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Release' }));
    await waitFor(() => expect(screen.queryByText(/^Stopped for every model/)).toBeNull());
  });

  it("keeps a model's circuit when a tenant key's hold is released", async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    await user.click(within(card('Limits and load')).getByRole('button', { name: 'Release hold' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Release' }));
    await waitFor(() => expect(within(card('Limits and load')).queryByRole('list', { name: 'Holds' })).toBeNull());
    expect(rowsOf('Limits and load').find((r) => r.startsWith('small-2'))).toMatch(/Trying again with the next call/);
  });

  it('asks for this vendor\'s load only', async () => {
    const { calls } = await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const asked = calls.filter((c) => c.path === '/admin/v1/capacity');
    expect(asked.length).toBeGreaterThan(0);
    expect(asked.every((c) => c.query.get('vendor') === 'fake-a' && !c.query.get('model'))).toBe(true);
  });

  it('lets an admin release a hold, with or without a note', async () => {
    const { calls, user } = await renderSettled({ routes: all, hash: '#/vendors/fake-c' });
    await user.click(within(card('Limits and load')).getByRole('button', { name: 'Release hold' }));
    const dialog = screen.getByRole('dialog', { name: 'Release the hold on fake-c?' });
    expect(within(dialog).getByText(/The operator key/)).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Release' }));
    const sent = calls.find((c) => c.method === 'POST' && c.path === '/admin/v1/capacity/release');
    expect(JSON.parse(sent!.body!)).toEqual({ vendor: 'fake-c' });
    expect(sent?.headers['X-Bobr-Reason']).toBeUndefined();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    // The card reads capacity again, and the released hold is gone.
    await waitFor(() => expect(within(card('Limits and load')).queryByRole('list', { name: 'Holds' })).toBeNull());
    // The write ends with a toast: a sentence, verb first, with a period.
    expect(toasts()).toEqual(['Released the hold on fake-c.']);
  });

  it('opens from an old Capacity link that names the vendor, with its hold', async () => {
    await renderSettled({ routes: all, hash: '#/capacity?vendor=fake-c' });
    await waitFor(() => expect(location.hash).toBe('#/vendors/fake-c'));
    expect(await screen.findByRole('heading', { name: 'fake-c', level: 1 })).toBeTruthy();
    expect(await within(card('Limits and load')).findByRole('list', { name: 'Holds' })).toBeTruthy();
  });

  it('sends no note when the note is only spaces', async () => {
    const { calls, user } = await renderSettled({ routes: all, hash: '#/vendors/fake-c' });
    await user.click(within(card('Limits and load')).getByRole('button', { name: 'Release hold' }));
    const dialog = screen.getByRole('dialog', { name: 'Release the hold on fake-c?' });
    await user.type(within(dialog).getByLabelText('Note (optional)'), '   ');
    await user.click(within(dialog).getByRole('button', { name: 'Release' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const sent = calls.find((c) => c.method === 'POST' && c.path === '/admin/v1/capacity/release');
    expect(sent?.headers['X-Bobr-Reason']).toBeUndefined();
  });

  it('sends a tenant key hold with its key and the note', async () => {
    const { calls, user } = await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    await user.click(within(card('Limits and load')).getByRole('button', { name: 'Release hold' }));
    const dialog = screen.getByRole('dialog', { name: 'Release the hold on fake-a?' });
    expect(within(dialog).getByText(TENANT_B_KEY).closest('p')?.textContent).toMatch(/^Tenant key tk_\w+ is held/);
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'paid the invoice');
    await user.click(within(dialog).getByRole('button', { name: 'Release' }));
    const sent = calls.find((c) => c.method === 'POST' && c.path === '/admin/v1/capacity/release');
    expect(JSON.parse(sent!.body!)).toEqual({ vendor: 'fake-a', key_id: TENANT_B_KEY });
    expect(sent?.headers['X-Bobr-Reason']).toBe('paid the invoice');
    await waitFor(() => expect(toasts()).toEqual([`Released the hold on fake-a for the tenant key ${TENANT_B_KEY}.`]));
  });

  it('refuses a note over 1,000 bytes or with a control character, before sending', async () => {
    const { calls, user } = await renderSettled({ routes: all, hash: '#/vendors/fake-c' });
    await user.click(within(card('Limits and load')).getByRole('button', { name: 'Release hold' }));
    const dialog = screen.getByRole('dialog', { name: 'Release the hold on fake-c?' });
    const note = within(dialog).getByRole('textbox', { name: 'Note (optional)' });
    for (const text of ['x'.repeat(1001), 'paid\tthe invoice']) {
      await user.clear(note);
      await user.click(note);
      await user.paste(text);
      await user.click(within(dialog).getByRole('button', { name: 'Release' }));
      expect(within(dialog).getByText('Keep the note under 1000 bytes, on one line.')).toBeTruthy();
    }
    expect(calls.filter((c) => c.path === '/admin/v1/capacity/release')).toEqual([]);
  });

  it('shows a refused release in the dialog, and keeps the hold', async () => {
    const refused: FixtureRoute = {
      method: 'POST', path: '/admin/v1/capacity/release',
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'No hold on fake-c.' } } }),
    };
    const { user } = await renderSettled({ routes: [refused, ...all], hash: '#/vendors/fake-c' });
    await user.click(within(card('Limits and load')).getByRole('button', { name: 'Release hold' }));
    const dialog = screen.getByRole('dialog', { name: 'Release the hold on fake-c?' });
    await user.click(within(dialog).getByRole('button', { name: 'Release' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('No hold on fake-c.');
    expect(toasts()).toEqual([]);
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(within(card('Limits and load')).getByRole('list', { name: 'Holds' })).toBeTruthy();
  });

  it('offers no release below admin', async () => {
    await renderSettled({ routes: [signedInAs('change'), ...all], hash: '#/vendors/fake-c' });
    expect(within(card('Limits and load')).getByRole('list', { name: 'Holds' })).toBeTruthy();
    expect(within(card('Limits and load')).queryByRole('button', { name: 'Release hold' })).toBeNull();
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
    expect(within(card('Limits and load')).getByText('No model in this project routes to fake-j')).toBeTruthy();
    expect(factOf('Models')).toBe('None in this project');
  });

  it('lists the models the vendor lists, with what is new', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const rows = rowsOf('Models fake-a lists');
    expect(rows).toHaveLength(8);
    expect(rows.find((r) => r.includes('fake-a/nimbus-2'))).toContain('New');
    expect(rows.find((r) => r.includes('fake-a/large-0'))).toContain('Gone');
    expect(rows.find((r) => r.includes('fake-a/large-1'))).toContain('Price changed');
    expect(rows.find((r) => r.includes('fake-a/large-1'))).toContain('$2.40 in, $12.00 out per 1M tokens');
    expect(rows.find((r) => r.includes('fake-a/mid-1'))).toContain('Retiring');
    expect(rows.find((r) => r.includes('fake-a/small-3'))).toMatch(/Not known.*Available/);
    expect(within(card('Models fake-a lists')).getByText(/^Listed .*, 1 new this week\.$/)).toBeTruthy();
    await user.click(within(card('Models fake-a lists')).getByRole('button', { name: 'New' }));
    expect(rowsOf('Models fake-a lists')).toHaveLength(1);
  });

  it('asks for this vendor\'s model list only', async () => {
    const { calls } = await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const asked = calls.filter((c) => c.path.startsWith('/admin/v1/upstream/vendors/'));
    expect(asked.length).toBeGreaterThan(0);
    expect(asked.every((c) => c.path === '/admin/v1/upstream/vendors/fake-a/models')).toBe(true);
    expect(calls.some((c) => c.path === '/admin/v1/catalog/listings')).toBe(false);
  });

  it('writes the adapter in the text face, as the Vendors list does: code font is for the address and the secret', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const row = (label: string) => [...card('Connection').querySelectorAll('.rg-kvr')].find((r) => r.querySelector('dt')?.textContent === label)?.querySelector('dd') as HTMLElement;
    expect(row('Adapter').textContent).toContain('openai');
    expect(row('Adapter').querySelector('.mono')).toBeNull();
    expect(row('Base URL').classList.contains('mono')).toBe(true);
  });

  it('says why bobr does not list a vendor on an adapter no lister serves', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-j' });
    expect(within(card('Models fake-j lists')).getByText(
      "This vendor's adapter cannot list its models. To list them, set Lister under Catalog in its settings to an adapter it serves, such as openai.",
    )).toBeTruthy();
    expect(card('Models fake-j lists').textContent).not.toContain('catalog.list');
    // A card with no list is the kit's empty state, as the Limits and load card over it: an icon, a title with no
    // period, the reason as its sentence, and one way on.
    const empty = card('Models fake-j lists').querySelector('.empty') as HTMLElement;
    expect(empty.classList.contains('sm')).toBe(true);
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-t')?.textContent).toBe('No model list from fake-j');
    const on = within(empty).getByRole('link', { name: 'Where bobr looks' });
    expect([on.getAttribute('href'), on.className]).toEqual(['#/upstream', 'btn out sm']);
    expect(card('Models fake-j lists').querySelector('.rg-note')).toBeNull();
    expect(screen.queryByRole('table', { name: 'Models fake-j lists' })).toBeNull();
  });

  it('names the Lister field for a vendor whose list is off, and says any other reason as the server does', async () => {
    const said = (why: string): FixtureRoute => ({
      method: 'GET', path: '/admin/v1/upstream/vendors/fake-a/models', reply: () => ({ body: { vendor: 'fake-a', listed_at: null, models: [], not_listed: why } }),
    });
    await renderSettled({ routes: [said('its catalog.list is off'), ...all], hash: '#/vendors/fake-a' });
    expect(within(card('Models fake-a lists')).getByText("bobr does not list this vendor's models: Lister under Catalog in its settings is off.")).toBeTruthy();
    cleanup();
    await renderSettled({ routes: [said('it has no catalog block; add one to list it'), ...all], hash: '#/vendors/fake-a' });
    expect(within(card('Models fake-a lists')).getByText("bobr does not list this vendor's models: it has no catalog block; add one to list it.")).toBeTruthy();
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
    // Said once, by the line that says what happens on a price change, not twice in one card.
    expect(card('Prices').textContent).toMatch(/^PricesWhen fake-c changes a price: Nothing happensbobr never writes a price for this vendor: it has no catalog settings\./);
    expect(card('Prices').textContent?.match(/no catalog settings/g)).toHaveLength(1);
  });

  it('gives an admin the vendor list\'s editors', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    expect(within(header()).getByRole('button', { name: 'Edit vendor fake-a' })).toBeTruthy();
    await user.click(within(header()).getByRole('button', { name: 'More for vendor fake-a' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Privacy' }));
    // Privacy opens the vendor form on its Privacy section.
    const drawer = await screen.findByRole('dialog', { name: 'vendor fake-a' });
    const zdr = await within(drawer).findByLabelText('Zero data retention');
    await waitFor(() => expect(document.activeElement).toBe(zdr));
    expect(within(drawer).queryByLabelText('Spec')).toBeNull();
  });

  it('goes to the vendor list once the vendor is deleted from its page', async () => {
    const deletes: string[] = [];
    // Its own DELETE, ahead of the registry fixtures, so no other test loses fake-c.
    const del: FixtureRoute = {
      method: 'DELETE', path: /^\/admin\/v1\/objects\/vendor\/([^/]+)$/,
      reply: (req, m) => {
        deletes.push(`${req.path}?expected_version=${req.query.get('expected_version')}`);
        return { body: { change: { id: 100, kind: 'vendor', name: m![1], version: 2, before: {}, after: null } } };
      },
    };
    const { user } = await renderSettled({ routes: [del, ...all], hash: '#/vendors/fake-c' });
    await user.click(within(header()).getByRole('button', { name: 'Edit vendor fake-c' }));
    const drawer = await screen.findByRole('dialog', { name: 'vendor fake-c' });
    await within(drawer).findByLabelText('Adapter');
    await user.click(within(drawer).getByRole('button', { name: 'More' }));
    await user.click(await screen.findByRole('menuitem', { name: /Delete vendor/ }));
    const confirm = await screen.findByRole('dialog', { name: 'Delete vendor fake-c?' });
    await user.click(within(confirm).getByRole('button', { name: 'Delete vendor' }));
    await waitFor(() => expect(window.location.hash).toBe('#/vendors'));
    expect(deletes).toHaveLength(1);
    expect(deletes[0]).toMatch(/^\/admin\/v1\/objects\/vendor\/fake-c\?expected_version=\d+$/);
    expect(screen.queryByRole('dialog', { name: 'vendor fake-c' })).toBeNull();
  });

  it('shows Mapping for a mapped vendor, which opens its call types in the Mapping drawer', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors/fake-j' });
    await user.click(within(header()).getByRole('button', { name: 'More for vendor fake-j' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Mapping' }));
    const drawer = await screen.findByRole('dialog', { name: 'Mapping of fake-j' });
    expect(within(drawer).getByRole('group', { name: 'Evaluation' })).toBeTruthy();
    expect(within(drawer).getByRole('region', { name: 'Test' })).toBeTruthy();
  });

  it('shows no editors below admin', async () => {
    await renderSettled({ routes: [signedInAs('change'), ...all], hash: '#/vendors/fake-j' });
    for (const name of [/Edit/, /Mapping/, /Privacy/]) {
      expect(within(header()).queryByRole('button', { name })).toBeNull();
    }
  });

  it('says so for an unknown vendor', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-x' });
    expect(screen.getByText('No vendor named fake-x')).toBeTruthy();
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
    expect(rows[0]).toMatch(/^lim-1.*4 at once, 600 a minute/);
    expect(factOf('Models')).toBe('1 in this project');
  });

  it('links each id a model sends to that model, and filters by where the project stands', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const table = screen.getByRole('table', { name: 'Models fake-a lists' });
    const model = within(table).getByRole('link', { name: 'small-2' });
    expect(model.getAttribute('href')).toBe('#/models/small-2');
    expect(['chip', 'ol'].every((c) => model.classList.contains(c))).toBe(true);
    // The card's title names the vendor in the text face: a name, not an id.
    expect(card('Models fake-a lists').querySelector('.card-h .mono')).toBeNull();
    const ids = () => rowsOf('Models fake-a lists').map((r) => r.split('In this project')[0]);
    await user.click(within(card('Models fake-a lists')).getByRole('button', { name: 'In this project' }));
    expect(ids()).toEqual(['fake-a/embed-1', 'fake-a/large-1', 'fake-a/mid-1', 'fake-a/small-1', 'fake-a/small-2']);
    await user.click(within(card('Models fake-a lists')).getByRole('button', { name: 'Not in this project' }));
    expect(ids()).toEqual(['fake-a/nimbus-2', 'fake-a/small-3']);
    await user.click(within(card('Models fake-a lists')).getByRole('button', { name: 'Gone' }));
    expect(ids()).toEqual(['fake-a/large-0']);
  });

  it('words each state, and adds only ids listed now that no model sends', () => {
    const l = (over: Partial<Listed>): Listed => ({ id: 'x', model: '', status: 'new', first_seen: '2026-12-15T10:00:00Z', price: null, context_window: 0, ...over });
    expect(statusText('price_changed')).toBe('Price changed');
    expect(statusText('in_use')).toBe('In use');
    expect(addable(l({}))).toBe(true);
    expect(addable(l({ status: 'available' }))).toBe(true);
    expect(addable(l({ status: 'retiring' }))).toBe(true);
    expect(addable(l({ model: 'small-1', status: 'in_use' }))).toBe(false);
    expect(addable(l({ status: 'gone' }))).toBe(false);
  });
});

describe("a vendor's header, its column and its empty states", () => {
  const checked = [...upstream, ...all];
  // more is the button of the header's More menu.
  const more = (name: string) => within(header()).getByRole('button', { name: `More for vendor ${name}` });

  it('draws the crumb line, the name as plain text, and Edit as the one filled button, last', async () => {
    const { user } = await renderSettled({ routes: checked, hash: '#/vendors/fake-j' });
    const crumbs = within(header()).getByRole('navigation', { name: 'Breadcrumb' });
    const links = [...crumbs.querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href')]);
    expect(links.slice(-2)).toEqual([['Models', '#/models'], ['Vendors', '#/vendors']]);
    expect(crumbs.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('fake-j');
    const h1 = within(header()).getByRole('heading', { level: 1 });
    expect(h1.textContent).toBe('fake-j');
    expect(h1.querySelector('.mono')).toBeNull();
    const buttons = [...header().querySelectorAll('.acts button')];
    expect(buttons.map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual(['More for vendor fake-j', 'Edit vendor fake-j']);
    expect(buttons.map((b) => b.classList.contains('pri'))).toEqual([false, true]);
    // The button reads Edit, as on the operation's and the model's pages; a screen reader hears which vendor.
    expect(buttons[1].textContent).toBe('Edit');
    // The rarer actions are one menu: Privacy, Mapping for a mapped vendor, Rotate key, Rename, and Delete last.
    await user.click(more('fake-j'));
    expect(screen.getAllByRole('menuitem').map((i) => i.querySelector('.more-t > span')?.textContent)).toEqual(['Privacy', 'Mapping', 'Rotate key', 'Rename', 'Delete']);
  });

  it('leaves Mapping out of the menu of a vendor that is not mapped, and holds one filled button on the page', async () => {
    const { user } = await renderSettled({ routes: checked, hash: '#/vendors/fake-a' });
    expect(document.querySelectorAll('.rg .btn.pri')).toHaveLength(1);
    await user.click(more('fake-a'));
    expect(screen.getAllByRole('menuitem').map((i) => i.textContent)).toEqual(['Privacy', 'Rotate key', 'Rename', 'Delete']);
  });

  it('deletes the vendor from the More menu after a red confirm, says so in a toast and opens the list', async () => {
    const del: FixtureRoute = {
      method: 'DELETE', path: '/admin/v1/objects/vendor/fake-c',
      reply: () => ({ body: { object: null, change: { id: 701, project: 'demo', kind: 'vendor', name: 'fake-c', version: 3, before: {}, after: null } } }),
    };
    const { user, calls } = await renderSettled({ routes: [del, ...checked], hash: '#/vendors/fake-c' });
    await user.click(more('fake-c'));
    await user.click(screen.getByRole('menuitem', { name: 'Delete' }));
    const confirm = await screen.findByRole('dialog', { name: 'Delete vendor fake-c?' });
    const go = within(confirm).getByRole('button', { name: 'Delete vendor' });
    expect(go.className).toBe('btn pri danger');
    await user.click(go);
    await waitFor(() => expect(window.location.hash).toBe('#/vendors'));
    expect(calls.filter((c) => c.method === 'DELETE').map((c) => c.path)).toEqual(['/admin/v1/objects/vendor/fake-c']);
    expect([...document.querySelectorAll('.toasts .toast-m')].map((m) => m.textContent)).toContain('Deleted the vendor fake-c.');
  });

  it("says in the header how the last check of the vendor's model list went", async () => {
    // No hold and nothing that waits: the header is the list check's.
    const quiet: FixtureRoute = { method: 'GET', path: '/admin/v1/upstream/vendors', reply: () => ({ body: { vendors: [] } }) };
    const calm: FixtureRoute = { method: 'GET', path: '/admin/v1/capacity', reply: () => ({ body: { members: [], holds: [], circuits: [] } }) };
    await renderSettled({ routes: [quiet, calm, ...checked], hash: '#/vendors/fake-a' });
    const ok = header().querySelector('.si-w') as HTMLElement;
    expect(ok.getAttribute('data-tone')).toBe('ok');
    expect(ok.textContent).toMatch(/^Checked /);
    cleanup();
    await renderSettled({ routes: [quiet, calm, ...checked], hash: '#/vendors/fake-c' });
    const failing = header().querySelector('.si-w') as HTMLElement;
    expect([failing.getAttribute('data-tone'), failing.textContent]).toEqual(['fail', 'Model list check failing']);
    cleanup();
    // bobr checks no list of fake-j: the header says nothing.
    await renderSettled({ routes: checked, hash: '#/vendors/fake-j' });
    expect(header().querySelector('.si-w')).toBeNull();
  });

  it('never says a green Checked in the header while the account is refused: it says why, in red', async () => {
    // fake-c's operator key is held: its account has no money.
    await renderSettled({ routes: checked, hash: '#/vendors/fake-c' });
    const refused = header().querySelector('.si-w') as HTMLElement;
    expect([refused.getAttribute('data-tone'), refused.textContent]).toEqual(['fail', 'Account has no money']);
    cleanup();
    // A tenant's own key at fake-a is held: the header warns, and the hold's sentence is in Limits and load.
    await renderSettled({ routes: checked, hash: '#/vendors/fake-a' });
    const tenant = header().querySelector('.si-w') as HTMLElement;
    expect([tenant.getAttribute('data-tone'), tenant.textContent]).toEqual(['warn', '1 tenant key has no money']);
    expect(header().textContent).not.toMatch(/Checked/);
    cleanup();
    // Nothing is held at fake-b, and its new version waits for a person.
    await renderSettled({ routes: checked, hash: '#/vendors/fake-b' });
    const waits = header().querySelector('.si-w') as HTMLElement;
    expect([waits.getAttribute('data-tone'), waits.textContent]).toEqual(['warn', 'New version needs you']);
  });

  it('goes back to the list check once an admin releases the hold', async () => {
    const quiet: FixtureRoute = { method: 'GET', path: '/admin/v1/upstream/vendors', reply: () => ({ body: { vendors: [] } }) };
    const { user } = await renderSettled({ routes: [quiet, ...checked], hash: '#/vendors/fake-a' });
    expect(header().querySelector('.si-w')?.textContent).toBe('1 tenant key has no money');
    await user.click(screen.getByRole('button', { name: 'Release hold' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Release' }));
    await waitFor(() => expect(header().querySelector('.si-w')?.textContent).toMatch(/^Checked /));
    expect(header().querySelector('.si-w')?.getAttribute('data-tone')).toBe('ok');
  });

  it('draws Change as the outlined button the operation page has, not grey text', async () => {
    await renderSettled({ routes: checked, hash: '#/vendors/fake-a' });
    const change = within(screen.getByRole('heading', { name: 'Prices' }).closest('.card') as HTMLElement).getByRole('button', { name: 'Change' });
    expect(change.className).toBe('btn out xs');
    // The rule's sentence names the vendor in the text face.
    expect(change.closest('.rg-rule-h')?.querySelector('.mono')).toBeNull();
    expect(change.closest('.rg-rule-h')?.textContent).toMatch(/^When fake-a changes a price: /);
  });

  it("sits in the kit's page column, with no width of its own, and underlines its sentence links with the kit's link", async () => {
    await renderSettled({ routes: checked, hash: '#/vendors/fake-a' });
    expect(card('Limits and load').closest('.content')?.className).toBe('content');
    expect(within(card('Prices')).getByRole('link', { name: 'All rules' }).className).toBe('link');
  });

  it('says a name no vendor has with an icon, one sentence and the way back', async () => {
    await renderSettled({ routes: checked, hash: '#/vendors/fake-x' });
    // The title is a name, with no period; the sentence under it has one.
    const empty = screen.getByText('No vendor named fake-x').closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('It may have been renamed or deleted.');
    const back = within(empty).getByRole('link', { name: 'All vendors' });
    expect([back.getAttribute('href'), back.className]).toEqual(['#/vendors', 'btn out']);
    // No vendor, so no actions in the header.
    expect(within(header()).queryByRole('button', { name: /Edit vendor/ })).toBeNull();
  });

  it('shows the same missing page for a vendor of the emptied demo', async () => {
    await renderSettled({ routes: checked, hash: '#/vendors/fake-a', search: '?fixture=empty' });
    expect(within(screen.getByText('No vendor named fake-a').closest('.empty') as HTMLElement).getByRole('link', { name: 'All vendors' })).toBeTruthy();
  });

  it('gives the empty Limits and load table an icon, a sentence and the way to the models', async () => {
    await renderSettled({ routes: checked, hash: '#/vendors/fake-j' });
    const empty = within(card('Limits and load')).getByText('No model in this project routes to fake-j').closest('.empty') as HTMLElement;
    expect(empty.classList.contains('sm')).toBe(true);
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe("Add this vendor to a model's route, and its limits and load show here.");
    const models = within(empty).getByRole('link', { name: 'Open Models' });
    expect([models.getAttribute('href'), models.className]).toEqual(['#/models', 'btn out sm']);
  });

  it('says so, with the way back to all, when the Show switch leaves no listed model', async () => {
    const one: FixtureRoute = {
      method: 'GET', path: '/admin/v1/upstream/vendors/fake-a/models',
      reply: () => ({
        body: {
          vendor: 'fake-a', listed_at: '2026-12-15T10:00:00Z',
          models: [{ id: 'fake-a/nimbus-2', model: '', status: 'new', first_seen: '2026-12-15T10:00:00Z', price: null, context_window: 0 }],
        },
      }),
    };
    const { user } = await renderSettled({ routes: [one, ...checked], hash: '#/vendors/fake-a' });
    await user.click(within(card('Models fake-a lists')).getByRole('button', { name: 'Gone' }));
    // The switch is in the address, so a reload and a copied link keep it.
    expect(window.location.hash).toBe('#/vendors/fake-a?show=gone');
    const empty = within(card('Models fake-a lists')).getByText('No listed model matches this filter').closest('.empty') as HTMLElement;
    expect(empty.classList.contains('sm')).toBe(true);
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe("The rest of this vendor's list is under All.");
    await user.click(within(empty).getByRole('button', { name: 'Show all' }));
    expect(rowsOf('Models fake-a lists')).toHaveLength(1);
    // All is the card's first state: no parameter.
    expect(window.location.hash).toBe('#/vendors/fake-a');
  });

  it('opens with the Show switch the address names, and with All for one it does not know', async () => {
    await renderSettled({ routes: checked, hash: '#/vendors/fake-a?show=used' });
    const show = () => within(card('Models fake-a lists')).getByRole('group', { name: 'Show' });
    const on = () => [...show().querySelectorAll('button')].filter((b) => b.getAttribute('aria-pressed') === 'true' || b.getAttribute('aria-checked') === 'true').map((b) => b.textContent);
    expect(on()).toEqual(['In this project']);
    // Only ids a model of the project sends: none of them is new.
    expect(rowsOf('Models fake-a lists').length).toBeGreaterThan(0);
    expect(rowsOf('Models fake-a lists').some((r) => r.endsWith('New'))).toBe(false);
    cleanup();
    await renderSettled({ routes: checked, hash: '#/vendors/fake-a?show=nope' });
    expect(on()).toEqual(['All']);
  });

  it("draws a listed id's state with the kit's status mark and words", async () => {
    await renderSettled({ routes: checked, hash: '#/vendors/fake-a' });
    const marks = [...card('Models fake-a lists').querySelectorAll('td .si-w')];
    expect(marks.length).toBeGreaterThan(0);
    expect(marks.every((m) => ['New', 'In use', 'Available', 'Price changed', 'Retiring', 'Gone'].includes(m.textContent ?? ''))).toBe(true);
    expect(card('Models fake-a lists').querySelector('td .pill.vio')).toBeNull();
  });
});
