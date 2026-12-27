// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { api, type ApiRequest, setTransport } from '../../api/client';
import type { ApiObject, Change, ChangeSetWrite, ModelSpec, VendorSpec } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as tenants } from '../tenants/fixtures';
import { fixtures as registry } from './fixtures';
import { ruleSentence } from '../upstream/rules';
import { followsCatalogPrices, noPriceWhy, priceSettingOf, pricesByHand, withPriceRule, withPriceSetting } from './VendorsBulk';

const all = [...changeSetFixtures, ...registry, ...tenants, ...capacity, ...catalog, ...spend];

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const tick = (user: UserEvent, name: string) => user.click(screen.getByRole('checkbox', { name: `Select ${name}` }));
const bar = () => screen.getByRole('group', { name: 'Selected vendors' });
const rowText = (name: string) => screen.getByRole('link', { name }).closest('tr')?.textContent ?? '';
const posts = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'POST' && c.path === path);

// onProjectRule puts vendors back on the project's price rule, with catalog prices where they have a catalog
// block, in the fixture store the tests share, so a test starts there whatever the tests before it set.
async function onProjectRule(...names: string[]) {
  setTransport(fixtureTransport(all));
  for (const name of names) {
    const o = await api.get<ApiObject>(`/admin/v1/objects/vendor/${name}`);
    await api.send('PUT', `/admin/v1/objects/vendor/${name}`, { spec: withPriceSetting(o.spec as unknown as VendorSpec, 'project'), expected_version: o.version });
  }
}

describe('vendor list: selection and the bar', () => {
  it('ticks vendors and offers Set limits, Price setting, Rotate key and Rename', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    expect(screen.getByRole('table', { name: 'Vendors' })).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Selected vendors' })).toBeNull();
    await tick(user, 'fake-a');
    await tick(user, 'fake-c');
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
    expect(within(bar()).getAllByRole('button').map((b) => b.textContent)).toEqual(['Set limits', 'Price setting', 'Rotate key', 'Rename', 'Clear']);
  });

  it('greys Rotate key, not Rename, with two vendors ticked, and Rotate key for a vendor with no key secret', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await tick(user, 'fake-a');
    await tick(user, 'fake-b');
    const rotate = within(bar()).getByRole('button', { name: 'Rotate key' }) as HTMLButtonElement;
    expect(rotate.disabled).toBe(true);
    expect(rotate.title).toBe('Rotate one key at a time');
    const rename = within(bar()).getByRole('button', { name: 'Rename' }) as HTMLButtonElement;
    expect([rename.disabled, rename.title]).toEqual([false, '']);
    await user.click(within(bar()).getByRole('button', { name: 'Clear' }));
    await tick(user, 'fake-j');
    const none = within(bar()).getByRole('button', { name: 'Rotate key' }) as HTMLButtonElement;
    expect(none.disabled).toBe(true);
    expect(none.title).toBe('fake-j has no key secret. Set one under Edit first.');
  });

  it('shows no checkboxes to a read person', async () => {
    await renderSettled({ routes: [signedInAs('read'), ...all], hash: '#/vendors' });
    expect(screen.getByRole('link', { name: 'fake-a' })).toBeTruthy();
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
  });

  it('offers a change person only Set limits, as the rest need admin', async () => {
    const { user } = await renderSettled({ routes: [signedInAs('change'), ...all], hash: '#/vendors' });
    await tick(user, 'fake-b');
    expect(within(bar()).getAllByRole('button').map((b) => b.textContent)).toEqual(['Set limits', 'Clear']);
  });

  it('filters by adapter and by text from the address', async () => {
    await renderSettled({ routes: all, hash: '#/vendors?adapter=anthropic' });
    expect(screen.getByRole('link', { name: 'fake-c' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'fake-a' })).toBeNull();
    cleanup();
    await renderSettled({ routes: all, hash: '#/vendors?q=fake-b' });
    expect(screen.getByRole('link', { name: 'fake-b' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'fake-c' })).toBeNull();
  });
});

describe('Price setting', () => {
  it('hands a vendor back to the project rule by removing its own', () => {
    const base = { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' } as VendorSpec;
    expect(withPriceRule({ ...base, upstream: { price_change: 'auto' } }, 'project')).toEqual(base);
    expect(withPriceRule({ ...base, upstream: { price_change: 'auto', new_model: 'ignore' } }, 'project')).toEqual({ ...base, upstream: { new_model: 'ignore' } });
    expect(withPriceRule(base, 'ask')).toEqual({ ...base, upstream: { price_change: 'ask' } });
    expect(withPriceRule({ ...base, upstream: { new_model: 'ignore' } }, 'auto')).toEqual({ ...base, upstream: { new_model: 'ignore', price_change: 'auto' } });
  });

  it('says why bobr writes no price for a vendor, and reads its setting', () => {
    const base = { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' } as VendorSpec;
    expect(noPriceWhy({ ...base, upstream: { price_change: 'auto' } })).toEqual(
      { short: 'No catalog', why: 'bobr never writes a price for this vendor: it has no catalog settings.' });
    expect(noPriceWhy({ ...base, catalog: { provider: 'fake-a', prices: 'manual' } })?.short).toBe('By hand');
    expect(noPriceWhy({ ...base, catalog: { provider: 'fake-a' } })).toBeUndefined();
    expect(priceSettingOf({ ...base, catalog: { provider: 'fake-a', prices: 'manual' }, upstream: { price_change: 'auto' } })).toBe('manual');
    expect(priceSettingOf({ ...base, catalog: { provider: 'fake-a' }, upstream: { price_change: 'auto' } })).toBe('auto');
    expect(priceSettingOf({ ...base, catalog: { provider: 'fake-a' } })).toBe('');
  });

  it('sets the price setting of two vendors in one change set', async () => {
    const { user, calls } = await renderSettled({ routes: all, hash: '#/vendors' });
    expect(rowText('fake-a')).toContain("Project's rule");
    await tick(user, 'fake-a');
    await tick(user, 'fake-c');
    await user.click(within(bar()).getByRole('button', { name: 'Price setting' }));
    const dialog = screen.getByRole('dialog', { name: 'Price setting · 2 vendors' });
    const now = within(dialog).getByRole('list', { name: 'Now' });
    expect(now.textContent).toContain('fake-a');
    expect(now.textContent).toContain("Project's rule (Ask me in the inbox)");
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    await user.selectOptions(within(dialog).getByLabelText('When a vendor changes a price'), 'ignore');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain("Price changes: Project's rule (Ask me in the inbox) → Ignore.");
    expect(within(dialog).getByText('One entry in history, undone in one step')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    expect(await screen.findByText(/Price changes at 2 vendors are now ignored\. One entry in history\./)).toBeTruthy();
    const sets = posts(calls, '/admin/v1/change-sets');
    expect(sets.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    const body = JSON.parse(sets[1].body!) as ChangeSetWrite;
    expect(body.writes.map((w) => [w.kind, w.name, w.expected_version, (w.spec as unknown as VendorSpec).upstream])).toEqual([
      ['vendor', 'fake-a', 4, { price_change: 'ignore' }],
      ['vendor', 'fake-c', 4, { price_change: 'ignore' }],
    ]);
    await waitFor(() => expect(rowText('fake-a')).toContain('Ignore'));
    // fake-c stores the rule, but with no catalog block bobr writes no price there, and its cell says so.
    expect(rowText('fake-c')).toContain('No catalog');
  });

  it('sets prices by hand on a vendor bound to the catalog only, and a rule takes them back', () => {
    const bound = { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', catalog: { provider: 'fake-a', prices: 'catalog' } } as VendorSpec;
    const unbound = { adapter: 'anthropic', base_url: 'https://fake-c.example.com/v1' } as VendorSpec;
    const byHand = withPriceSetting(bound, 'manual');
    expect(byHand).toEqual({ ...bound, catalog: { provider: 'fake-a', prices: 'manual' } });
    expect(pricesByHand(byHand)).toBe(true);
    expect(pricesByHand(bound)).toBe(false);
    expect(withPriceSetting(unbound, 'manual')).toBe(unbound);
    expect(withPriceSetting({ ...byHand, upstream: { price_change: 'ignore' } }, 'manual')).toEqual({ ...byHand, upstream: { price_change: 'ignore' } });
    expect(withPriceSetting(byHand, 'auto')).toEqual({ ...bound, upstream: { price_change: 'auto' } });
    expect(withPriceSetting({ ...byHand, upstream: { price_change: 'ignore' } }, 'project')).toEqual(bound);
    expect(withPriceSetting(unbound, 'ask')).toEqual(withPriceRule(unbound, 'ask'));
  });

  it('leaves the catalog block of a vendor not set by hand as it is when a rule is picked', () => {
    const bound = { adapter: 'openai', catalog: { provider: 'fake-a' } } as VendorSpec;
    expect(withPriceSetting(bound, 'auto')).toEqual({ ...bound, upstream: { price_change: 'auto' } });
    expect(withPriceSetting({ ...bound, upstream: { price_change: 'ask' } }, 'project')).toEqual(bound);
  });

  it('says whether a vendor follows catalog prices', () => {
    const bound = { adapter: 'openai', catalog: { provider: 'fake-a' } } as VendorSpec;
    expect(followsCatalogPrices(bound, 'ask')).toBe(true);
    expect(followsCatalogPrices(bound, 'ignore')).toBe(false);
    expect(followsCatalogPrices({ ...bound, upstream: { price_change: 'auto' } }, 'ignore')).toBe(true);
    expect(followsCatalogPrices({ ...bound, upstream: { price_change: 'ignore' } }, 'auto')).toBe(false);
    expect(followsCatalogPrices({ ...bound, catalog: { provider: 'fake-a', prices: 'manual' } }, 'auto')).toBe(false);
    expect(followsCatalogPrices({ adapter: 'openai' } as VendorSpec, 'auto')).toBe(false);
    expect(followsCatalogPrices(undefined, 'auto')).toBe(false);
  });

  it('sets prices by hand on the ticked vendor bound to the catalog, and says it leaves the other', async () => {
    await onProjectRule('fake-a', 'fake-c');
    const { user, calls } = await renderSettled({ routes: all, hash: '#/vendors' });
    await tick(user, 'fake-a');
    await tick(user, 'fake-c');
    await user.click(within(bar()).getByRole('button', { name: 'Price setting' }));
    const dialog = screen.getByRole('dialog', { name: 'Price setting · 2 vendors' });
    const select = within(dialog).getByLabelText('When a vendor changes a price') as HTMLSelectElement;
    expect([...select.options].map((o) => o.textContent)).toEqual([
      'Pick one', 'Apply automatically', 'Ask me in the inbox', 'Ignore', 'By hand', "Project's rule (Ask me in the inbox)",
    ]);
    await user.selectOptions(select, 'manual');
    expect(within(dialog).getByText(/^bobr never writes a catalog price for these vendors/)).toBeTruthy();
    expect(within(dialog).getByRole('note').textContent).toBe('fake-c takes no price from the catalog, so By hand leaves it as it is.');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain("Price changes: Project's rule (Ask me in the inbox) → By hand.");
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByText(/^Prices at fake-a are now set by hand\./)).toBeTruthy();
    const sets = posts(calls, '/admin/v1/change-sets');
    const body = JSON.parse(sets[sets.length - 1].body!) as ChangeSetWrite;
    expect(body.title).toBe('Prices at 1 vendor: set by hand');
    expect(body.writes.map((w) => [w.name, (w.spec as unknown as VendorSpec).catalog, (w.spec as unknown as VendorSpec).upstream])).toEqual([
      ['fake-a', { provider: 'fake-a', prices: 'manual' }, undefined],
    ]);
    await waitFor(() => expect(rowText('fake-a')).toContain('By hand'));
    expect(within(screen.getByRole('link', { name: 'fake-a' }).closest('tr')!).getByText('By hand').title)
      .toBe('Prices are set by hand: bobr never writes a catalog price for this vendor.');
    expect(within(screen.getByRole('link', { name: 'fake-c' }).closest('tr')!).getByText('No catalog').title)
      .toBe('bobr never writes a price for this vendor: it has no catalog settings.');

    // A rule takes fake-a back to catalog prices.
    await tick(user, 'fake-a');
    await user.click(within(bar()).getByRole('button', { name: 'Price setting' }));
    const again = screen.getByRole('dialog', { name: 'Price setting · 1 vendor' });
    expect(within(again).getByRole('list', { name: 'Now' }).textContent).toBe('fake-aBy hand');
    await user.selectOptions(within(again).getByLabelText('When a vendor changes a price'), 'auto');
    await user.click(within(again).getByRole('button', { name: 'Review changes' }));
    expect((await within(again).findByRole('list', { name: 'What changes' })).textContent).toContain('Price changes: By hand → Apply automatically.');
    await user.click(within(again).getByRole('button', { name: 'Apply 1 change' }));
    await waitFor(() => expect(rowText('fake-a')).toContain('Apply automatically'));
    // The rule's words stay on one line, as every cell of the list does: Privacy is the column that gives way, so
    // the longer rule does not widen the list past its page at 1280 px.
    const rule = within(screen.getByRole('link', { name: 'fake-a' }).closest('tr')!).getByText('Apply automatically');
    expect(rule.classList.contains('vb-nw')).toBe(true);
    const all2 = posts(calls, '/admin/v1/change-sets');
    const last = JSON.parse(all2[all2.length - 1].body!) as ChangeSetWrite;
    const spec = last.writes[0].spec as unknown as VendorSpec;
    expect([spec.catalog, spec.upstream]).toEqual([{ provider: 'fake-a', prices: 'catalog' }, { price_change: 'auto' }]);
  });

  it('names every ticked vendor By hand leaves, and keeps the hint of a rule as it was', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await tick(user, 'fake-a');
    await tick(user, 'fake-b');
    await tick(user, 'fake-c');
    await user.click(within(bar()).getByRole('button', { name: 'Price setting' }));
    const dialog = screen.getByRole('dialog', { name: 'Price setting · 3 vendors' });
    const select = within(dialog).getByLabelText('When a vendor changes a price');
    await user.selectOptions(select, 'manual');
    expect(within(dialog).getByRole('note').textContent).toBe('fake-b, fake-c take no price from the catalog, so By hand leaves them as they are.');
    await user.selectOptions(select, 'ignore');
    expect(within(dialog).getByText(`${ruleSentence('price_change', 'ignore')} A price set by hand is never changed without asking.`)).toBeTruthy();
    expect(within(dialog).queryByRole('note')).toBeNull();
    await user.selectOptions(select, 'project');
    expect(within(dialog).getByText(
      "Each vendor drops its own setting and takes the project's rule, now and whenever it changes. A price set by hand is never changed without asking.")).toBeTruthy();
  });

  it('holds By hand when no ticked vendor takes its prices from the catalog', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await tick(user, 'fake-c');
    await user.click(within(bar()).getByRole('button', { name: 'Price setting' }));
    const dialog = screen.getByRole('dialog', { name: 'Price setting · 1 vendor' });
    await user.selectOptions(within(dialog).getByLabelText('When a vendor changes a price'), 'manual');
    expect(within(dialog).getByText('None of these vendors takes its prices from the catalog, so there is nothing to set by hand.')).toBeTruthy();
    // The problem says it: no second note under the select saying the same of fake-c.
    expect(within(dialog).queryByRole('note')).toBeNull();
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
  });
});

describe('Rotate key', () => {
  it('rotates one key, checked with the vendor first, and never shows it again', async () => {
    const { user, calls } = await renderSettled({ routes: all, hash: '#/vendors' });
    await tick(user, 'fake-a');
    await user.click(within(bar()).getByRole('button', { name: 'Rotate key' }));
    const dialog = screen.getByRole('dialog', { name: 'Rotate key · fake-a' });
    expect(within(dialog).getByText(/cannot be undone/).textContent).toContain('keeps no copy of the old one');
    // The warning is the kit's amber note with its icon, not a box of the drawer's own.
    const warning = within(dialog).getByText(/cannot be undone/).closest('p') as HTMLElement;
    expect(warning.className).toBe('note warn');
    expect(warning.querySelector('svg')).toBeTruthy();
    const review = within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement;
    expect(review.disabled).toBe(true);
    const field = within(dialog).getByLabelText('New key') as HTMLInputElement;
    expect(field.type).toBe('password');
    await user.type(field, 'sk-new-1');
    expect((within(dialog).getByRole('checkbox', { name: 'Check the key with fake-a first' }) as HTMLInputElement).checked).toBe(true);
    await user.click(review);
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('New key for fake-a, stored in the secret fake-a-key.');
    expect(list.textContent).toContain('fake-a took it: it listed its models with the new key.');
    expect(within(dialog).getByText('No undo: history records that the key changed, never the key.')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Store the new key' }));
    expect(await screen.findByText('Stored a new key for fake-a. fake-a took it.')).toBeTruthy();
    const sent = posts(calls, '/admin/v1/vendors/fake-a/key');
    expect(sent.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    expect(sent.map((c) => JSON.parse(c.body!))).toEqual([{ value: 'sk-new-1', check: true }, { value: 'sk-new-1', check: true }]);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.body.textContent).not.toContain('sk-new-1');
    expect([...document.querySelectorAll('input')].some((i) => i.value === 'sk-new-1')).toBe(false);
  });

  it("shows the vendor's refusal in the drawer's words, and stores the key unchecked when the box is unticked", async () => {
    const { user, calls } = await renderSettled({ routes: all, hash: '#/vendors' });
    await tick(user, 'fake-b');
    await user.click(within(bar()).getByRole('button', { name: 'Rotate key' }));
    const dialog = screen.getByRole('dialog', { name: 'Rotate key · fake-b' });
    const field = within(dialog).getByLabelText('New key');
    await user.type(field, 'sk-down-1');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const down = (await within(dialog).findByRole('alert')).textContent ?? '';
    expect(down).toContain('could not check the key with fake-b');
    expect(down).toContain('Untick "Check the key with fake-b first" to store it unchecked.');
    expect(down).not.toContain('"check": false');
    await user.clear(field);
    await user.type(field, 'sk-wrong-1');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await waitFor(() => expect(within(dialog).getByRole('alert').textContent).toContain('fake-b refused the key'));
    expect(within(dialog).getByRole('alert').textContent).not.toContain('sk-wrong-1');
    await user.click(within(dialog).getByRole('checkbox', { name: 'Check the key with fake-b first' }));
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('list', { name: 'What changes' })).textContent).toContain('Not checked with fake-b.');
    expect(JSON.parse(posts(calls, '/admin/v1/vendors/fake-b/key').at(-1)!.body!)).toEqual({ value: 'sk-wrong-1', check: false });
  });
});

describe('Rename', () => {
  it("refuses to rename a vendor that holds tenant keys, with the server's words", async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await tick(user, 'fake-a');
    await user.click(within(bar()).getByRole('button', { name: 'Rename' }));
    const dialog = await screen.findByRole('dialog');
    const field = within(dialog).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'fake-z');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('alert')).textContent).toContain(
      "vendor fake-a holds 2 tenant keys, each sealed to the vendor's name; revoke them, rename the vendor, then add them again under the new name",
    );
  });

  it('the demo renames a vendor everywhere it is named, and refuses one with tenant keys', async () => {
    setTransport(fixtureTransport(all));
    const res = await api.send<{ changes: Change[] }>('POST', '/admin/v1/objects/vendor/fake-c/rename', { to: 'fake-z' }, { dryRun: true });
    expect(res.changes.map((c) => `${c.kind} ${c.name}`)).toEqual(expect.arrayContaining(['vendor fake-z', 'model large-1', 'model mid-1', 'operation agents.plan']));
    const large = res.changes.find((c) => c.name === 'large-1')!.after as unknown as ModelSpec;
    expect(large.route[1].vendors[0].vendor).toBe('fake-z');
    const plan = res.changes.find((c) => c.name === 'agents.plan')!.after as unknown as { settings: { vendors: string[] } };
    expect(plan.settings.vendors).toEqual(['fake-z', 'fake-a']);
    await expect(api.send('POST', '/admin/v1/objects/vendor/fake-a/rename', { to: 'fake-z' }, { dryRun: true })).rejects.toMatchObject({
      status: 409,
      message: "vendor fake-a holds 2 tenant keys, each sealed to the vendor's name; revoke them, rename the vendor, then add them again under the new name",
    });
  });
});

describe('vendor page', () => {
  // menu opens the More menu of the page's header.
  const menu = async (user: UserEvent, vendor: string, item: string) => {
    await user.click(screen.getByRole('button', { name: `More for vendor ${vendor}` }));
    return screen.findByRole('menuitem', { name: item });
  };

  it('has Rotate key and Rename in its More menu, says when the key is stored, and takes that toast away for the next action', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    await user.click(await menu(user, 'fake-a', 'Rotate key'));
    const dialog = screen.getByRole('dialog', { name: 'Rotate key · fake-a' });
    await user.type(within(dialog).getByLabelText('New key'), 'sk-page-1');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Store the new key' }));
    expect(await screen.findByText('Stored a new key for fake-a. fake-a took it.')).toBeTruthy();
    // Rename opens from the same menu, and the last answer does not lie over its drawer.
    await user.click(await menu(user, 'fake-a', 'Rename'));
    expect(await screen.findByLabelText('New name')).toBeTruthy();
    await waitFor(() => expect(screen.queryByText('Stored a new key for fake-a. fake-a took it.')).toBeNull());
  });

  it('turns Rotate key off in the menu of a vendor with no key secret, and says why', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors/fake-j' });
    const row = await menu(user, 'fake-j', 'Rotate key');
    expect(row.getAttribute('aria-disabled')).toBe('true');
    expect(row.title).toBe('fake-j has no key secret. Set one under Edit first.');
    // A press on it opens nothing.
    await user.click(row);
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});

// These run last: the page's rename renames fake-c in the shared fixture store.
describe('vendor list: what the table keeps', () => {
  const box = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` }) as HTMLInputElement;

  it('ticks only the shown rows from the header, and starts from nothing ticked when the filter changes', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors?adapter=openai' });
    await user.click(screen.getByRole('checkbox', { name: 'Select all shown rows' }));
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
    expect([box('fake-a').checked, box('fake-b').checked]).toEqual([true, true]);
    await act(async () => {
      location.hash = '#/vendors?adapter=openai&q=fake-a';
    });
    await waitFor(() => expect(screen.queryByRole('link', { name: 'fake-b' })).toBeNull());
    expect(screen.queryByRole('group', { name: 'Selected vendors' })).toBeNull();
    expect(box('fake-a').checked).toBe(false);
  });

  it('ticks a range with Shift+click', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await tick(user, 'fake-a');
    await user.keyboard('{Shift>}');
    await tick(user, 'fake-c');
    await user.keyboard('{/Shift}');
    expect(within(bar()).getByText('3 selected')).toBeTruthy();
    expect([box('fake-a').checked, box('fake-b').checked, box('fake-c').checked, box('fake-j').checked]).toEqual([true, true, true, false]);
  });

  it("keeps the row menu: Edit opens its vendor's form and ticks no row", async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await user.click(screen.getByRole('button', { name: 'More for vendor fake-b' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Edit' }));
    expect(await screen.findByRole('dialog', { name: 'vendor fake-b' })).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Selected vendors' })).toBeNull();
    expect(box('fake-b').checked).toBe(false);
  });

  it('shows a change person no Rotate key or Rename on the page', async () => {
    await renderSettled({ routes: [signedInAs('change'), ...all], hash: '#/vendors/fake-a' });
    expect(screen.getByRole('heading', { level: 1, name: 'fake-a' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'More for vendor fake-a' })).toBeNull();
  });

  it("renames a vendor from its page and opens the page under the new name", async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors/fake-c' });
    await user.click(screen.getByRole('button', { name: 'More for vendor fake-c' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Rename' }));
    const dialog = await screen.findByRole('dialog');
    const field = within(dialog).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'fake-z');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('large-1');
    await user.click(within(dialog).getByRole('button', { name: /^Apply \d+ changes$/ }));
    await waitFor(() => expect(location.hash).toBe('#/vendors/fake-z'));
    expect(await screen.findByRole('heading', { level: 1, name: 'fake-z' })).toBeTruthy();
    expect(screen.queryByText(/No vendor named/)).toBeNull();
  });
});
