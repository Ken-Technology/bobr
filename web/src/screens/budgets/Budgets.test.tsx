// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { dateShort } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { dateTimeYear } from './budgets';
import { budgetFixtures } from './fixtures';

const DAY = 86_400_000;

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const rowOf = (name: string) => screen.getByRole('link', { name }).closest('[role="row"]') as HTMLElement;
const listed = () => screen.getAllByRole('row').slice(1).map((r) => within(r).getByRole('link').textContent);
const drawerOf = (title: string) => screen.findByRole('complementary', { name: title });
const button = (in_: HTMLElement, name: string) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const writes = (calls: ApiRequest[]) => calls.filter((c) => c.method !== 'GET');
const lists = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/budgets');

// setSpec replaces the drawer's spec text.
async function setSpec(user: UserEvent, drawer: HTMLElement, text: string) {
  const box = within(drawer).getByLabelText('Spec');
  await user.clear(box);
  await user.click(box);
  await user.paste(text);
}

// answer replaces one fixture route's reply; dry runs go to the fixture still when keepDryRun is set.
function override(routes: FixtureRoute[], method: string, reply: FixtureRoute['reply'], keepDryRun = false): FixtureRoute {
  const base = routes.find((r) => r.method === method)!;
  return {
    method, path: base.path, reply: (req, m) => (keepDryRun && req.query.get('dry_run') === 'true' ? base.reply(req, m) : reply(req, m)),
  };
}

const notBuilt: FixtureRoute = {
  method: 'POST', path: '/admin/v1/budget-preview',
  reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'POST /admin/v1/budget-preview is not built yet' } } }),
};

// openFakeA opens the drawer on fake-a-monthly and sets its limit to 1000, with a note.
async function openFakeA(user: UserEvent): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: 'Edit fake-a-monthly' }));
  const drawer = await drawerOf('Edit budget fake-a-monthly');
  const box = (await within(drawer).findByLabelText('Spec')) as HTMLTextAreaElement;
  const edited = box.value.replace('"limit": 5', '"limit": 1000');
  expect(edited).not.toBe(box.value);
  await setSpec(user, drawer, edited);
  await user.type(within(drawer).getByLabelText('Note (optional)'), 'Raise the cap for the launch');
  return drawer;
}

describe('budgets screen', () => {
  it('lists every budget with its scope, window, bar, state, badge and run-out date', async () => {
    const now = new Date();
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures(now) });
    expect(await screen.findByRole('link', { name: 'metered-op' })).toBeTruthy();
    expect(listed()).toEqual(['metered-op', 'tenant-cap', 'watch', 'fake-a-monthly', 'new-one', 'fc']);
    expect(screen.getByRole('link', { name: 'fake-a-monthly' }).getAttribute('href')).toBe('#/budget/fake-a-monthly');
    // A name stays on one line, cut with an ellipsis when it is long: the whole name is its title.
    expect(screen.getByRole('link', { name: 'fake-a-monthly' }).getAttribute('title')).toBe('fake-a-monthly');

    const metered = within(rowOf('metered-op'));
    expect(metered.getByText('over')).toBeTruthy();
    expect(metered.getByText('soft')).toBeTruthy();
    expect(metered.getByText('9 of 7 calls')).toBeTruthy();

    const cap = within(rowOf('tenant-cap'));
    expect(cap.getByText('hard')).toBeTruthy();
    expect(cap.getByText('$9.60 in 5 buckets, $3.00 each')).toBeTruthy();
    expect(screen.getByRole('meter', { name: 'tenant-cap used' }).getAttribute('aria-valuenow')).toBe('100');
    expect(screen.getByRole('meter', { name: 'metered-op used' }).getAttribute('aria-valuenow')).toBe('129');

    expect(within(rowOf('watch')).getByText('observe')).toBeTruthy();
    expect(within(rowOf('fc')).getByText(dateShort(new Date(now.getTime() + 3 * DAY).toISOString()))).toBeTruthy();
    expect(within(rowOf('fc')).getByText(/^total since .*, Europe\/Berlin$/)).toBeTruthy();
    expect(within(rowOf('new-one')).getByText('counting')).toBeTruthy();
    expect(within(rowOf('new-one')).getByText('-')).toBeTruthy();

    const fakeA = within(rowOf('fake-a-monthly'));
    expect(fakeA.getByText('vendor fake-a')).toBeTruthy();
    expect(fakeA.getByText('month')).toBeTruthy();
    expect(fakeA.getByText('$4.10 of $5.00')).toBeTruthy();
    const meter = screen.getByRole('meter', { name: 'fake-a-monthly used' });
    expect(meter.getAttribute('aria-valuenow')).toBe('82');
    expect(meter.querySelectorAll('.bud-tick')).toHaveLength(1);
    expect(meter.querySelector('.bud-fill')!.className).toContain('warn');
  });

  it('labels a run-out date for the phone card, and only a budget that has one', async () => {
    const now = new Date();
    renderWithApp({ hash: '#/budgets', routes: budgetFixtures(now) });
    expect(await screen.findByRole('link', { name: 'fc' })).toBeTruthy();
    const out = within(rowOf('fc')).getByText(dateShort(new Date(now.getTime() + 3 * DAY).toISOString()));
    expect(out.getAttribute('data-k')).toBe('Runs out');
    expect(within(rowOf('new-one')).getByText('-').hasAttribute('data-k')).toBe(false);
  });

  it('filters by state and keeps the filter in the address', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await user.click(await screen.findByRole('button', { name: 'Over 1' }));
    await waitFor(() => expect(listed()).toEqual(['metered-op']));
    expect(window.location.hash).toBe('#/budgets?state=over');
    expect(screen.getByRole('button', { name: 'All 6' }).getAttribute('aria-pressed')).toBe('false');

    cleanup();
    renderWithApp({ hash: '#/budgets?state=exhausted', routes: budgetFixtures() });
    expect(await screen.findByRole('link', { name: 'tenant-cap' })).toBeTruthy();
    expect(listed()).toEqual(['tenant-cap', 'watch']);
    expect(screen.getByRole('button', { name: 'Exhausted 2' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('shows the empty state, with New budget for an admin', async () => {
    const empty: FixtureRoute = { method: 'GET', path: '/admin/v1/budgets', reply: () => ({ body: { budgets: [] } }) };
    renderWithApp({ hash: '#/budgets', routes: [empty] });
    expect(await screen.findByText('No budgets yet')).toBeTruthy();
    expect(screen.getByText(/caps spend on a vendor, model, group, operation or tenant/)).toBeTruthy();
    expect(screen.getAllByRole('button', { name: 'New budget' })).toHaveLength(2);
  });

  it('creates a budget after a check, with a note', async () => {
    const spec = { match: { group: ['support'] }, limit: 50 };
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await user.click(await screen.findByRole('button', { name: 'New budget' }));
    const drawer = await drawerOf('New budget');
    expect(within(drawer).getByText(/leave match empty to cap everything/)).toBeTruthy();
    await user.type(within(drawer).getByLabelText('Name'), 'support-cap');
    await setSpec(user, drawer, JSON.stringify(spec));
    expect(button(drawer, 'Save').disabled).toBe(true);
    expect(within(drawer).queryByRole('table', { name: 'Exempt models' })).toBeNull(); // no entry, no table

    await user.type(within(drawer).getByLabelText('Note (optional)'), 'Cap the support group');
    await user.click(button(drawer, 'Check'));
    expect(await within(drawer).findByText('Save makes this change')).toBeTruthy();
    expect(await within(drawer).findByText('This month so far')).toBeTruthy();
    expect(within(drawer).getByText('Last month')).toBeTruthy();
    const [dry, preview] = writes(calls);
    expect(dry.method).toBe('PUT');
    expect(dry.path).toBe('/admin/v1/objects/budget/support-cap');
    expect(dry.query.get('dry_run')).toBe('true');
    expect(dry.headers['X-Bobr-Reason']).toBe('Cap the support group');
    expect(JSON.parse(dry.body!)).toEqual({ spec, expected_version: 0 });
    expect(preview.method).toBe('POST');
    expect(preview.path).toBe('/admin/v1/budget-preview');
    expect(JSON.parse(preview.body!)).toEqual(spec);

    expect(button(drawer, 'Save').disabled).toBe(false);
    await user.click(button(drawer, 'Save'));
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'New budget' })).toBeNull());
    const save = writes(calls)[2];
    expect(save.method).toBe('PUT');
    expect(save.query.get('dry_run')).toBeNull();
    expect(save.headers['X-Bobr-Reason']).toBe('Cap the support group');
    expect(JSON.parse(save.body!)).toEqual({ spec, expected_version: 0 });
    await waitFor(() => expect(lists(calls)).toHaveLength(2));
    expect(await screen.findByRole('link', { name: 'support-cap' })).toBeTruthy();
  });

  it('sets each bucket the change moves beside the budget as it is', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    const drawer = await openFakeA(user);
    await user.click(button(drawer, 'Check'));
    const tables = await within(drawer).findAllByRole('table', { name: 'As it is and after the change' });
    expect(within(tables[0]).getByRole('columnheader', { name: 'As it is, $5.00' })).toBeTruthy();
    expect(within(tables[0]).getByRole('columnheader', { name: 'After, $1,000.00' })).toBeTruthy();
    const asked = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/budget-preview').map((c) => JSON.parse(c.body!).limit);
    expect(asked).toEqual([1000, 5]);
  });

  it('drops the preview when the text changes, and asks none for a spec the dry run refuses', async () => {
    const msg = 'limit must be at least 10';
    const routes = budgetFixtures();
    const refuses = override(routes, 'PUT', (req, m) => {
      const { spec } = JSON.parse(req.body!) as { spec: { limit: number } };
      return spec.limit < 10 ? { status: 400, body: { error: { code: 'invalid', message: msg } } } : routes.find((r) => r.method === 'PUT')!.reply(req, m);
    });
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: [refuses, ...routes] });
    const drawer = await openFakeA(user);
    await user.click(button(drawer, 'Check'));
    expect(await within(drawer).findByLabelText('Preview')).toBeTruthy();

    const box = within(drawer).getByLabelText('Spec') as HTMLTextAreaElement;
    await setSpec(user, drawer, box.value.replace('"limit": 1000', '"limit": 7'));
    expect(within(drawer).getByText('The text changed since this check. Check again.')).toBeTruthy();
    expect(within(drawer).queryByLabelText('Preview')).toBeNull();

    await user.click(button(drawer, 'Check'));
    expect(await within(drawer).findByText(msg)).toBeTruthy();
    expect(within(drawer).queryByLabelText('Preview')).toBeNull();
    expect(within(drawer).queryByText('Loading what it would have done')).toBeNull();
    const asked = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/budget-preview').map((c) => JSON.parse(c.body!).limit);
    expect(asked).toEqual([1000, 5]);
  });

  it('still previews a check that finds nothing to change, asking once', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await user.click(await screen.findByRole('button', { name: 'Edit fake-a-monthly' }));
    const drawer = await drawerOf('Edit budget fake-a-monthly');
    await within(drawer).findByLabelText('Spec');
    await user.click(button(drawer, 'Check'));
    expect(await within(drawer).findByText('Nothing to change: the spec is the same.')).toBeTruthy();
    expect(await within(drawer).findByLabelText('Preview')).toBeTruthy();
    expect(within(drawer).queryByRole('table', { name: /as it is and after the change/i })).toBeNull();
    expect(calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/budget-preview')).toHaveLength(1);
  });

  it('checks and saves a budget with no note, and sends no note header', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await user.click(await screen.findByRole('button', { name: 'Edit fake-a-monthly' }));
    const drawer = await drawerOf('Edit budget fake-a-monthly');
    const box = (await within(drawer).findByLabelText('Spec')) as HTMLTextAreaElement;
    await setSpec(user, drawer, box.value.replace('"limit": 5', '"limit": 1000'));
    expect((within(drawer).getByLabelText('Note (optional)') as HTMLInputElement).value).toBe('');

    await user.click(button(drawer, 'Check'));
    expect(await within(drawer).findByText('Save makes this change')).toBeTruthy();
    expect(within(drawer).queryByText(/Say why/)).toBeNull();
    const puts = () => writes(calls).filter((c) => c.method === 'PUT');
    expect(puts()).toHaveLength(1);
    expect(puts()[0].query.get('dry_run')).toBe('true');
    expect(puts()[0].headers['X-Bobr-Reason']).toBeUndefined();

    await user.click(button(drawer, 'Save'));
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'Edit budget fake-a-monthly' })).toBeNull());
    expect(puts()).toHaveLength(2);
    expect(puts()[1].query.get('dry_run')).toBeNull();
    expect(puts()[1].headers['X-Bobr-Reason']).toBeUndefined();
    expect(JSON.parse(puts()[1].body!).spec.limit).toBe(1000);
  });

  it('edits a limit, keeping the fields it does not show', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    const drawer = await openFakeA(user);
    expect(calls.some((c) => c.method === 'GET' && c.path === '/admin/v1/objects/budget/fake-a-monthly')).toBe(true);
    expect(within(drawer).getByText('Version 3')).toBeTruthy();
    // The exempt entries, read from the text: one expired, one live, each with its year, which is not this one.
    const exempt = within(drawer).getByRole('table', { name: 'Exempt models' });
    expect(within(drawer).getByText('Exempt models', { selector: 'h3' })).toBeTruthy();
    const cells = within(exempt).getAllByRole('row').slice(1).map((r) => within(r).getAllByRole('cell').map((c) => c.textContent));
    expect(cells).toEqual([
      ['promo-1', dateTimeYear('2020-01-01T00:00:00Z', new Date()), 'expired'],
      ['promo-2, promo-3', dateTimeYear('2099-01-01T00:00:00Z', new Date()), 'live'],
    ]);
    expect(cells[0][1]).toMatch(/, 20(19|20), \d\d:\d\d$/);
    expect(cells[1][1]).toMatch(/, 209(8|9), \d\d:\d\d$/);
    await user.click(button(drawer, 'Check'));
    expect(await within(drawer).findByText('limit: 5 to 1000')).toBeTruthy();
    await user.click(button(drawer, 'Save'));
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'Edit budget fake-a-monthly' })).toBeNull());
    const save = writes(calls).filter((c) => c.method === 'PUT').at(-1)!;
    expect(save.query.get('dry_run')).toBeNull();
    const body = JSON.parse(save.body!);
    expect(body.expected_version).toBe(3);
    expect(body.spec.limit).toBe(1000);
    expect(body.spec.match).toEqual({ vendor: ['fake-a'] });
    expect(body.spec.notify).toEqual(['ops-hook']);
    expect(body.spec.note).toBe('Caps the fake-a account');
    expect(body.spec.exempt).toEqual([
      { models: ['promo-1'], until: '2020-01-01T00:00:00Z' },
      { models: ['promo-2', 'promo-3'], until: '2099-01-01T00:00:00Z' },
    ]);
    await waitFor(() => expect(within(rowOf('fake-a-monthly')).getByText('$4.10 of $1,000.00')).toBeTruthy());

    // Someone else saved the budget between the check and the save.
    cleanup();
    const routes = budgetFixtures();
    const conflict = override(routes, 'PUT', () => (
      { status: 409, body: { error: { code: 'conflict', message: 'budget fake-a-monthly is at version 4, not 3' } } }
    ), true);
    const second = renderWithApp({ hash: '#/budgets', routes: [conflict, ...routes] });
    const again = await openFakeA(second.user);
    await second.user.click(button(again, 'Check'));
    await within(again).findByText('Save makes this change');
    await second.user.click(button(again, 'Save'));
    expect((await within(again).findByRole('alert')).textContent)
      .toBe('This budget changed since you opened it. Close and open it again to see the new version.');
    expect(button(again, 'Save').disabled).toBe(true);
  });

  it('saves without a preview until the preview is built', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: [notBuilt, ...budgetFixtures()] });
    const drawer = await openFakeA(user);
    await user.click(button(drawer, 'Check'));
    expect(await within(drawer).findByText('Preview not built yet')).toBeTruthy();
    expect(within(drawer).getByText('limit: 5 to 1000')).toBeTruthy();
    expect(button(drawer, 'Save').disabled).toBe(false);
    await user.click(button(drawer, 'Save'));
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'Edit budget fake-a-monthly' })).toBeNull());
    expect(writes(calls).filter((c) => c.method === 'PUT' && c.query.get('dry_run') === null)).toHaveLength(1);
  });

  it('words the preview by the spec', async () => {
    const preview: FixtureRoute = {
      method: 'POST', path: '/admin/v1/budget-preview',
      reply: () => ({
        body: {
          windows: [{
            start: '2026-11-01T00:00:00Z', end: '2026-12-01T00:00:00Z',
            buckets: [{
              bucket: '', spent: 12, limit: 10, crossed: [{ fraction: 0.8, at: '2026-11-20T12:00:00Z' }], days: [],
              exhausted_at: '2026-11-22T12:00:00Z', calls_after_limit: 3,
            }],
          }],
        },
      }),
    };
    const { user } = renderWithApp({ hash: '#/budgets', routes: [preview, ...budgetFixtures()] });
    await user.click(await screen.findByRole('button', { name: 'New budget' }));
    const drawer = await drawerOf('New budget');
    await user.type(within(drawer).getByLabelText('Name'), 'reply-cap');
    await user.type(within(drawer).getByLabelText('Note (optional)'), 'Try a switch');
    await setSpec(user, drawer, JSON.stringify({ match: { operation: ['support.reply'] }, limit: 10, switch_to: 'tiny-1' }));
    await user.click(button(drawer, 'Check'));
    expect(await within(drawer).findByText('3 calls would have run on tiny-1')).toBeTruthy();
    expect(within(drawer).getByText('$12.00 of $10.00')).toBeTruthy();

    await setSpec(user, drawer, JSON.stringify({ match: { operation: ['support.reply'] }, limit: 10, hard: true }));
    await user.click(button(drawer, 'Check'));
    expect(await within(drawer).findByText('3 calls would have been blocked')).toBeTruthy();
    expect(within(drawer).queryByText('3 calls would have run on tiny-1')).toBeNull();
  });

  it('shows a bad spec\'s message from the server', async () => {
    const msg = 'budget nope names vendor no-such-vendor, which does not exist';
    const routes = budgetFixtures();
    const bad = override(routes, 'PUT', () => ({ status: 400, body: { error: { code: 'invalid', message: msg } } }));
    const { user } = renderWithApp({ hash: '#/budgets', routes: [bad, ...routes] });
    await user.click(await screen.findByRole('button', { name: 'New budget' }));
    const drawer = await drawerOf('New budget');
    await user.type(within(drawer).getByLabelText('Name'), 'nope');
    await setSpec(user, drawer, JSON.stringify({ match: { vendor: ['no-such-vendor'] }, limit: 5 }));
    await user.type(within(drawer).getByLabelText('Note (optional)'), 'Cap a vendor');
    await user.click(button(drawer, 'Check'));
    const note = await within(drawer).findByText(msg);
    const box = within(drawer).getByLabelText('Spec');
    expect(box.getAttribute('aria-describedby')).toBe(note.id);
    expect(box.getAttribute('aria-invalid')).toBe('true');
    expect(button(drawer, 'Save').disabled).toBe(true);
  });

  it('says when the check finds nothing to change', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: budgetFixtures() });
    await user.click(await screen.findByRole('button', { name: 'Edit fake-a-monthly' }));
    const drawer = await drawerOf('Edit budget fake-a-monthly');
    await within(drawer).findByLabelText('Spec');
    await user.type(within(drawer).getByLabelText('Note (optional)'), 'Look only');
    await user.click(button(drawer, 'Check'));
    expect(await within(drawer).findByText('Nothing to change: the spec is the same.')).toBeTruthy();
    expect(within(drawer).queryByText('Save makes this change')).toBeNull();
    expect(button(drawer, 'Save').disabled).toBe(true);
    expect(writes(calls).filter((c) => c.method === 'PUT').every((c) => c.query.get('dry_run') === 'true')).toBe(true);
  });

  it('previews the ten most spent buckets, then how many more', async () => {
    // Twelve buckets, in no order: tenant=t-1 spent 1, tenant=t-2 spent 2, and so on.
    const spent = [5, 12, 1, 9, 3, 11, 7, 2, 10, 4, 8, 6];
    const preview: FixtureRoute = {
      method: 'POST', path: '/admin/v1/budget-preview',
      reply: () => ({
        body: {
          windows: [{
            start: '2026-11-01T00:00:00Z', end: '2026-12-01T00:00:00Z',
            buckets: spent.map((s) => ({ bucket: `tenant=t-${s}`, spent: s, limit: 20, crossed: [], days: [], calls_after_limit: 0 })),
          }],
        },
      }),
    };
    const { user } = renderWithApp({ hash: '#/budgets', routes: [preview, ...budgetFixtures()] });
    await user.click(await screen.findByRole('button', { name: 'New budget' }));
    const drawer = await drawerOf('New budget');
    await user.type(within(drawer).getByLabelText('Name'), 'each-tenant');
    await user.type(within(drawer).getByLabelText('Note (optional)'), 'Cap each tenant');
    await setSpec(user, drawer, JSON.stringify({ split_by: ['tenant'], limit: 20 }));
    await user.click(button(drawer, 'Check'));
    const shown = await within(drawer).findByLabelText('Preview');
    const names = within(shown).getAllByText(/^tenant=t-/).map((e) => e.textContent);
    expect(names).toEqual(['tenant=t-12', 'tenant=t-11', 'tenant=t-10', 'tenant=t-9', 'tenant=t-8', 'tenant=t-7', 'tenant=t-6', 'tenant=t-5', 'tenant=t-4', 'tenant=t-3']);
    expect(within(shown).getByText('and 2 more')).toBeTruthy();
  });

  it('shows a failed preview and still saves', async () => {
    const failed: FixtureRoute = {
      method: 'POST', path: '/admin/v1/budget-preview',
      reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the ledger did not answer' } } }),
    };
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: [failed, ...budgetFixtures()] });
    const drawer = await openFakeA(user);
    await user.click(button(drawer, 'Check'));
    expect(await within(drawer).findByText('Preview: the ledger did not answer')).toBeTruthy();
    expect(within(drawer).getByText('limit: 5 to 1000')).toBeTruthy();
    expect(button(drawer, 'Save').disabled).toBe(false);
    await user.click(button(drawer, 'Save'));
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'Edit budget fake-a-monthly' })).toBeNull());
    expect(writes(calls).filter((c) => c.method === 'PUT' && c.query.get('dry_run') === null)).toHaveLength(1);
  });

  it('shows a list that did not load, with a retry', async () => {
    let fail = true;
    const routes = budgetFixtures();
    const flaky = override(routes, 'GET', (req, m) => (
      fail ? { status: 500, body: { error: { code: 'internal', message: 'the store did not answer' } } } : routes[0].reply(req, m)
    ));
    const { user } = renderWithApp({ hash: '#/budgets', routes: [flaky, ...routes] });
    expect(await screen.findByText('the store did not answer')).toBeTruthy();
    expect(screen.queryByRole('table', { name: 'Budgets' })).toBeNull();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('link', { name: 'metered-op' })).toBeTruthy();
  });

  it('shows no edit control to a read user', async () => {
    for (const role of ['read', 'change'] as const) {
      renderWithApp({ hash: '#/budgets', routes: [signedInAs(role), ...budgetFixtures()] });
      expect(await screen.findByRole('link', { name: 'metered-op' })).toBeTruthy();
      expect(listed()).toHaveLength(6);
      expect(screen.queryByRole('button', { name: 'New budget' })).toBeNull();
      expect(screen.queryAllByRole('button', { name: /^Edit/ })).toHaveLength(0);
      cleanup();
    }
  });
});
