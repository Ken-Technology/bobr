// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { ApiObject, ModelSpec } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { NONE } from '../../lib/format';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as tenants } from '../tenants/fixtures';
import { vendorSeenRoutes } from '../upstream/fixtures';
import { fixtures as registry } from './fixtures';
import { modelCount, seenWords } from './vendorSeen';

const all = [...changeSetFixtures, ...registry, ...tenants, ...capacity, ...catalog, ...spend];
const NOW = new Date('2026-12-16T12:00:00Z');

const model = (name: string, route: ModelSpec['route']): ApiObject => ({
  project: 'demo', kind: 'model', name, version: 1, spec: { types: ['chat'], route } as never,
  updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

// cell is the value in vendor's row under header, without the label a phone shows before it.
function cell(vendor: string, header: string): string {
  const table = screen.getByRole('table', { name: 'Vendors' });
  const heads = [...table.querySelectorAll('tr.dtbl-hd > th')].map((h) => h.textContent);
  expect(heads).toContain(header);
  const row = within(table).getByRole('link', { name: vendor }).closest('tr')!;
  const td = row.children[heads.indexOf(header)];
  return (td?.querySelector('.dtbl-v') ?? td)?.textContent ?? '';
}

describe('modelCount', () => {
  it('counts each model once, whatever tier or lane names the vendor', () => {
    const models = [
      model('small-1', [
        { vendors: [{ vendor: 'fake-a', vendor_model: 'a' }, { vendor: 'fake-b', vendor_model: 'b' }] },
        { vendors: [{ vendor: 'fake-a', vendor_model: 'a-2' }] },
      ]),
      model('large-1', [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-batch', lane: 'batch' }] }]),
      model('embed-1', []),
    ];
    expect(modelCount(models, 'fake-a')).toBe(1);
    expect(modelCount(models, 'fake-b')).toBe(2);
    expect(modelCount(models, 'fake-c')).toBe(0);
  });
});

describe('seenWords', () => {
  it('says the kind, how long ago, what became of it and the item sentence', () => {
    expect(seenWords({
      vendor: 'fake-a', last_change_at: '2026-12-16T11:22:00Z', last_change_kind: 'new_version', last_change_state: 'open',
      last_change_title: 'fake-a lists small-1-1214, a newer version of small-1.',
    }, NOW)).toEqual({
      text: 'New version, 38\u00a0min\u00a0ago', kind: 'New version', when: '38\u00a0min\u00a0ago', state: 'Needs you',
      title: 'fake-a lists small-1-1214, a newer version of small-1.',
    });
    expect(seenWords({ vendor: 'fake-b', last_change_at: '2026-12-16T07:00:00Z', last_change_kind: 'price_change', last_change_state: 'auto_applied' }, NOW))
      .toEqual({ text: 'Price change, 5\u00a0h\u00a0ago', kind: 'Price change', when: '5\u00a0h\u00a0ago', state: 'Applied automatically', title: '' });
    expect(seenWords({ vendor: 'fake-b', last_change_at: '2026-12-10T07:00:00Z', last_change_kind: 'limits_change', last_change_state: 'undone' }, NOW)?.text)
      .toBe('Limit change, Dec 10');
  });

  it('says bobr closed a change it dismissed itself, and a person dismissed one they did', () => {
    const seen = { vendor: 'fake-a', last_change_at: '2026-12-16T11:22:00Z', last_change_kind: 'new_model' as const, last_change_state: 'dismissed' as const };
    expect(seenWords(seen, NOW)?.state).toBe('Closed by bobr');
    expect(seenWords({ ...seen, last_change_resolved_by: 'ana@example.com' }, NOW)?.state).toBe('Dismissed');
  });

  it('is undefined for a vendor bobr saw nothing at', () => {
    expect(seenWords({ vendor: 'fake-c' }, NOW)).toBeUndefined();
    expect(seenWords(undefined, NOW)).toBeUndefined();
  });
});

describe('vendor list: Your models and Last change', () => {
  it('shows each vendor\'s model count and last change', async () => {
    await renderSettled({ routes: [...vendorSeenRoutes(), ...all], hash: '#/vendors' });
    expect(cell('fake-a', 'Your models')).toBe('5');
    expect(cell('fake-b', 'Your models')).toBe('5');
    expect(cell('fake-c', 'Your models')).toBe('3');
    expect(cell('fake-j', 'Your models')).toBe('0');
    // Each is the newest vendor item the demo's inbox holds: fake-a's new model, fake-b's new version of small-1.
    // A change that waits says so once, as the row's state after its name: Last change is the change and its time.
    // fake-a's reason after its name is another, a tenant key with no money, so its change says here that it waits.
    expect(cell('fake-a', 'Last change')).toBe('Needs youNew model, 2\u00a0h\u00a0ago');
    expect(cell('fake-b', 'Last change')).toBe('New version, 42\u00a0min\u00a0ago');
    expect(cell('fake-c', 'Last change')).toBe('Nothing seen yet');
    const a = within(screen.getByRole('link', { name: 'fake-a' }).closest('tr')!);
    expect(a.getByTitle('fake-a lists fake-a/nimbus-2, a model this project does not use yet.').textContent)
      .toBe('Needs youNew model, 2\u00a0h\u00a0ago');
  });

  it("sits edge to edge with an admin's row menu: the change, its time and what became of it are one line", async () => {
    await renderSettled({ routes: [...vendorSeenRoutes(), ...all], hash: '#/vendors' });
    // One line a cell (the list's rows are as high as every other list's): the kind and the time are one text, and
    // nothing goes under it.
    const seen = screen.getByTitle('fake-b lists small-1-1214, which looks like a newer version of small-1 (a guess from its name).');
    expect(seen.classList.contains('vb-one')).toBe(true);
    expect([...seen.children].map((s) => s.textContent)).toEqual(['New version, 42\u00a0min\u00a0ago']);
    expect(seen.querySelector('.vb-sub')).toBeNull();
    // The list sits in the kit's list body, edge to edge: no page column and no card.
    const table = screen.getByRole('table', { name: 'Vendors' });
    expect([table.closest('.lbody') !== null, table.closest('.content'), table.closest('.card')]).toEqual([true, null, null]);
  });

  it('keeps Last change on a phone: a change that waits is plain text that opens the inbox', async () => {
    await renderSettled({ routes: [...vendorSeenRoutes(), ...all], hash: '#/vendors' });
    const table = screen.getByRole('table', { name: 'Vendors' });
    // A phone row is two lines, so it leaves off what the vendor's page holds: the key, the privacy claims, the
    // price rule and the count of models.
    expect([...table.querySelectorAll('tr.dtbl-hd > th.hide-phone')].map((h) => h.textContent))
      .toEqual(['Key and headers', 'Privacy', 'On a price change', 'Your models']);
    const heads = [...table.querySelectorAll('tr.dtbl-hd > th')].map((h) => h.textContent);
    const row = screen.getByRole('link', { name: 'fake-a' }).closest('tr')!;
    expect(row.children[heads.indexOf('Last change')].classList.contains('hide-phone')).toBe(false);
    const needs = within(row).getByText('New model, 2 h ago');
    expect(needs.className).toBe('ent');
    expect(needs.tagName).toBe('A');
  });

  it('links a change that waits to the inbox on its kind, and Your models to the Models list of that vendor', async () => {
    await renderSettled({ routes: [...vendorSeenRoutes(), ...all], hash: '#/vendors' });
    const row = (name: string) => within(screen.getByRole('link', { name }).closest('tr')!);
    expect(row('fake-a').getByRole('link', { name: /^New model, 2\u00a0h\u00a0ago: Needs you/ }).getAttribute('href')).toBe('#/inbox?group=vendors&kind=new_model');
    expect(row('fake-b').getByRole('link', { name: /^New version, 42\u00a0min\u00a0ago: Needs you/ }).getAttribute('href')).toBe('#/inbox?group=models&kind=new_version');
    const models = row('fake-a').getByRole('link', { name: 'Models that route to fake-a: 5' });
    expect(models.getAttribute('href')).toBe('#/models?vendor=fake-a');
    expect(models.textContent).toBe('5');
    expect(row('fake-j').queryByRole('link', { name: /^Models that route to/ })).toBeNull();
  });

  it('sorts by name, so a phone shows the same Sort control over the list as Models does', async () => {
    await renderSettled({ routes: [...vendorSeenRoutes(), ...all], hash: '#/vendors' });
    const table = screen.getByRole('table', { name: 'Vendors' });
    expect(table.classList.contains('has-sort')).toBe(true);
    expect(within(table).getByRole('columnheader', { name: /^Vendor/ }).getAttribute('aria-sort')).toBe('ascending');
  });

  it('shows the dash when the route fails, and the rest of the list as before', async () => {
    await renderSettled({ routes: all, hash: '#/vendors' });
    expect(cell('fake-a', 'Last change')).toBe(NONE);
    expect(cell('fake-a', 'Your models')).toBe('5');
    expect(cell('fake-a', 'On a price change')).toBeTruthy();
  });
});
