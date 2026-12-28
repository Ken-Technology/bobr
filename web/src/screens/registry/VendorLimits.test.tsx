// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, render, screen, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiObject, ChangeSetWrite, ChangeSetWriteItem, ModelSpec } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as tenants } from '../tenants/fixtures';
import { fixtures as registry } from './fixtures';
import type { Registry } from './registry';
import { limitsProblem } from './routeBulk';
import { modelsAt, vendorLimitsAction, vendorLimitWrites } from './VendorLimits';

const all = [...changeSetFixtures, ...registry, ...tenants, ...capacity, ...catalog, ...spend];
const tick = (user: UserEvent, name: string) => user.click(screen.getByRole('checkbox', { name: `Select ${name}` }));
const bar = () => screen.getByRole('group', { name: 'Selected vendors' });
// signedInAsChange answers /admin/v1/me with a person of the change role.
const signedInAsChange: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'change' } }),
};
// specOf reads the model spec a write sends.
const specOf = (w: ChangeSetWriteItem) => w.spec as unknown as ModelSpec;

const model = (name: string, route: ModelSpec['route']): ApiObject =>
  ({ kind: 'model', name, version: 3, spec: { types: ['chat'], route } }) as unknown as ApiObject;
const mA = model('m-a', [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a' }] }]);
const mB = model('m-b', [
  { vendors: [{ vendor: 'fake-b', vendor_model: 'b', limits: { concurrency: 10, rpm: 600 } }] },
  { vendors: [{ vendor: 'fake-c', vendor_model: 'c' }] },
]);
const mC = model('m-c', [{ vendors: [{ vendor: 'fake-c', vendor_model: 'c2' }] }]);

describe('vendorLimitWrites', () => {
  it('writes every model with an entry at a ticked vendor, whole and pinned to the version read', () => {
    expect(modelsAt([mC, mA, mB], ['fake-b', 'fake-c']).map((m) => m.name)).toEqual(['m-b', 'm-c']);
    const writes = vendorLimitWrites([mA, mB, mC], ['fake-b', 'fake-c'], { rpm: 300 });
    expect(writes.map((w) => [w.kind, w.name, w.expected_version])).toEqual([['model', 'm-b', 3], ['model', 'm-c', 3]]);
    const b = specOf(writes[0]);
    expect(b.types).toEqual(['chat']);
    expect(b.route[0].vendors[0].limits).toEqual({ concurrency: 10, rpm: 300 });
    expect(b.route[1].vendors[0].limits).toEqual({ rpm: 300 });
    expect(specOf(writes[1]).route[0].vendors[0].limits).toEqual({ rpm: 300 });
  });

  it('leaves an entry at a vendor that is not ticked as it was', () => {
    const [w] = vendorLimitWrites([mB], ['fake-c'], { concurrency: 4 });
    const b = specOf(w);
    expect(b.route[0].vendors[0].limits).toEqual({ concurrency: 10, rpm: 600 });
    expect(b.route[1].vendors[0].limits).toEqual({ concurrency: 4 });
  });

  it('writes no model whose entries at the ticked vendors already have these limits', () => {
    expect(vendorLimitWrites([mB, mC], ['fake-b'], { concurrency: 10 })).toEqual([]);
    expect(vendorLimitWrites([mB, mC], ['fake-b', 'fake-c'], { concurrency: 10 }).map((w) => w.name)).toEqual(['m-b', 'm-c']);
  });

  it('clears a limit set to No limit, and drops limits left empty', () => {
    const [w] = vendorLimitWrites([mB], ['fake-b'], { concurrency: null });
    expect(specOf(w).route[0].vendors[0].limits).toEqual({ rpm: 600 });
    const [cleared] = vendorLimitWrites([mB], ['fake-b'], { concurrency: null, rpm: null });
    expect(specOf(cleared).route[0].vendors[0]).toEqual({ vendor: 'fake-b', vendor_model: 'b' });
    expect(specOf(cleared).route[1].vendors[0]).toEqual({ vendor: 'fake-c', vendor_model: 'c' });
  });

  it('sets the limits on an entry at a ticked vendor in every lane', () => {
    const lanes = model('m-lanes', [{ vendors: [
      { vendor: 'fake-b', vendor_model: 'b' }, { vendor: 'fake-b', vendor_model: 'b-flex', lane: 'flex', limits: { rpm: 60 } },
      { vendor: 'fake-a', vendor_model: 'a', lane: 'flex', limits: { rpm: 60 } },
    ] }]);
    const [w] = vendorLimitWrites([lanes], ['fake-b'], { rpm: 30 });
    expect(specOf(w).route[0].vendors.map((e) => [e.vendor, e.lane, e.limits?.rpm])).toEqual([
      ['fake-b', undefined, 30], ['fake-b', 'flex', 30], ['fake-a', 'flex', 60],
    ]);
  });

  it('greys Set limits with the reason when no model routes to a ticked vendor', () => {
    const { why } = vendorLimitsAction({ models: [mA, mB] } as unknown as Registry);
    const vendor = (name: string) => ({ kind: 'vendor', name }) as unknown as ApiObject;
    expect(why?.([vendor('fake-j')])).toBe('No model routes to fake-j');
    expect(why?.([vendor('fake-j'), vendor('fake-k')])).toBe('No model routes to these vendors');
    expect(why?.([vendor('fake-j'), vendor('fake-c')])).toBeUndefined();
  });

  it('asks for at least one limit, each a whole number above 0', () => {
    expect(limitsProblem({})).toBe('Change at least one limit.');
    expect(limitsProblem({ rpm: undefined })).toBe('Change at least one limit.');
    expect(limitsProblem({ rpm: 0 })).toBe('Enter each limit you set as a whole number above 0.');
    expect(limitsProblem({ tpm: 1.5 })).toBe('Enter each limit you set as a whole number above 0.');
    expect(limitsProblem({ rpm: 300 })).toBeUndefined();
    expect(limitsProblem({ concurrency: null })).toBeUndefined();
  });
});

describe('Set limits from the vendor list', () => {
  it('sets the limits of every route entry at the ticked vendors in one change set', async () => {
    const { user, calls } = await renderSettled({ routes: all, hash: '#/vendors' });
    await tick(user, 'fake-b');
    await tick(user, 'fake-c');
    await user.click(within(bar()).getByRole('button', { name: 'Set limits' }));
    const dialog = screen.getByRole('dialog', { name: 'Set limits · 2 vendors' });
    // The demo routes six models to fake-b or fake-c: large-1 and mid-1 to both, small-1, small-2 and embed-2 (which
    // bobr added from fake-b's list) to fake-b, included-1 to fake-c. embed-1 routes only to fake-a.
    const now = within(dialog).getByRole('list', { name: 'Now' });
    expect(within(now).getAllByRole('listitem').map((li) => li.textContent)).toEqual([
      'embed-2 at fake-bNo limits',
      'included-1 at fake-cNo limits',
      'large-1 at fake-b10 at once, 600 a minute, 90,000 tokens a minute',
      'large-1 at fake-cNo limits',
      'mid-1 at fake-bNo limits',
      'mid-1 at fake-cNo limits',
      'small-1 at fake-bNo limits',
      'small-2 at fake-bNo limits',
    ]);
    expect(within(dialog).getByText((_, el) => el?.tagName === 'P' && /^Each route entry at fake-b and fake-c on 6 models gets these limits\./.test(el.textContent ?? ''))).toBeTruthy();
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Requests a minute' }), 'Set to');
    await user.type(within(dialog).getByRole('spinbutton', { name: 'Requests a minute, the limit' }), '300');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    for (const m of ['embed-2', 'included-1', 'large-1', 'mid-1', 'small-1', 'small-2']) expect(list.textContent).toContain(m);
    expect(list.textContent).not.toContain('embed-1');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 6 changes' }));
    const banner = (await screen.findByText(/^Set limits at/)).closest('[role="status"]') as HTMLElement;
    expect(banner.textContent).toContain('Set limits at fake-b and fake-c on 6 models. One entry in history.');
    expect([...banner.querySelectorAll('.nm')].map((n) => n.textContent)).toEqual(['fake-b', 'fake-c']);
    expect(banner.querySelector('.mono')).toBeNull();
    const sets = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/change-sets');
    expect(sets.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    const body = JSON.parse(sets[1].body!) as ChangeSetWrite;
    expect(body.title).toBe('Set limits at fake-b and fake-c on 6 models');
    expect(body.writes.map((w) => [w.kind, w.name, w.expected_version])).toEqual([
      ['model', 'embed-2', 1], ['model', 'included-1', 4], ['model', 'large-1', 4], ['model', 'mid-1', 4], ['model', 'small-1', 4],
      ['model', 'small-2', 5],
    ]);
    const large = specOf(body.writes[2]);
    expect(large.route[0].vendors[0].limits?.rpm).toBeUndefined();
    expect(large.route[0].vendors[1].limits).toEqual({ concurrency: 10, rpm: 300, tpm: 90000 });
    expect(large.route[1].vendors[0].limits?.rpm).toBe(300);
    expect(large.route[0].vendors[0].timeout_ms).toBe(30000);
  });

  it('holds the review when every entry at the ticked vendors already has these limits', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await tick(user, 'fake-c');
    await user.click(within(bar()).getByRole('button', { name: 'Set limits' }));
    const dialog = screen.getByRole('dialog', { name: 'Set limits · fake-c' });
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Calls at once' }), 'No limit');
    expect(within(dialog).getByText('Each entry at fake-c already has these limits.')).toBeTruthy();
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('names an entry off the sync lane, and shows the first 12 entries then how many more', () => {
    const nowAt = (models: ApiObject[]) => {
      const { Drawer } = vendorLimitsAction({ models } as unknown as Registry);
      render(<Drawer picked={[{ kind: 'vendor', name: 'fake-b' } as unknown as ApiObject]} onClose={() => {}} onApplied={() => {}} />);
      const items = within(screen.getByRole('list', { name: 'Now' })).getAllByRole('listitem').map((li) => li.textContent);
      cleanup();
      return items;
    };
    expect(nowAt([model('m-lanes', [{ vendors: [
      { vendor: 'fake-b', vendor_model: 'b' }, { vendor: 'fake-b', vendor_model: 'b-flex', lane: 'flex', limits: { rpm: 60 } },
    ] }])])).toEqual(['m-lanes at fake-bNo limits', 'm-lanes at fake-b on the flex lane60 a minute']);
    const many = Array.from({ length: 13 }, (_, i) => model(`m-${String(i).padStart(2, '0')}`, [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b' }] }]));
    const items = nowAt(many);
    expect(items).toHaveLength(13);
    expect(items[11]).toBe('m-11 at fake-bNo limits');
    expect(items[12]).toBe('and 1 more');
  });

  it('lets a change person set limits, writing models and no vendor', async () => {
    const { user, calls } = await renderSettled({ routes: [signedInAsChange, ...all], hash: '#/vendors' });
    await tick(user, 'fake-c');
    await user.click(within(bar()).getByRole('button', { name: 'Set limits' }));
    const dialog = screen.getByRole('dialog', { name: 'Set limits · fake-c' });
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Calls at once' }), 'Set to');
    await user.type(within(dialog).getByRole('spinbutton', { name: 'Calls at once, the limit' }), '4');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 3 changes' }));
    expect(await screen.findByText(/^Set limits at/)).toBeTruthy();
    const sets = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/change-sets');
    const body = JSON.parse(sets[sets.length - 1].body!) as ChangeSetWrite;
    expect(body.writes.map((w) => [w.kind, w.name])).toEqual([['model', 'included-1'], ['model', 'large-1'], ['model', 'mid-1']]);
    expect(calls.filter((c) => c.method !== 'GET' && c.path.startsWith('/admin/v1/vendors'))).toEqual([]);
  });

  it('greys Set limits for a vendor no model routes to', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/vendors' });
    await tick(user, 'fake-j');
    const b = within(bar()).getByRole('button', { name: 'Set limits' }) as HTMLButtonElement;
    expect(b.disabled).toBe(true);
    expect(b.title).toBe('No model routes to fake-j');
  });
});
