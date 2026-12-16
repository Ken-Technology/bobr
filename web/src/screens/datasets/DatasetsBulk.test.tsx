// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { changeSetFixtures } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures as evalFixtures, suiteObjects } from '../evals/fixtures';
import { cases, datasets, fixtures } from './fixtures';

const routes: FixtureRoute[] = [...changeSetFixtures, ...fixtures, ...evalFixtures];

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// Each test starts from the seed. (A name deleted in one test stays "deleted" for later renames in this file.)
const seed = { datasets: datasets.map((d) => ({ ...d })), cases: [...cases].map(([k, v]) => [k, v.slice()] as const), suites: JSON.stringify(suiteObjects) };
afterEach(() => {
  datasets.splice(0, datasets.length, ...seed.datasets.map((d) => ({ ...d })));
  cases.clear();
  for (const [k, v] of seed.cases) cases.set(k, v.slice());
  suiteObjects.splice(0, suiteObjects.length, ...JSON.parse(seed.suites));
});

const box = (name: string) => screen.findByRole('checkbox', { name: new RegExp(`^Select ${name.replace('.', '\\.')}`) });
const bar = () => screen.getByRole('group', { name: 'Selected datasets' });
const button = (name: string) => within(bar()).getByRole('button', { name }) as HTMLButtonElement;

const KEEPS_NAME = 'A labels dataset keeps its name, which is how its rubric finds it';
const ADMIN_ONLY = 'Only an admin deletes a labels dataset';

describe('datasets bulk actions', () => {
  it('deletes one dataset after the server reviews it, and says it cannot be undone', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/datasets' });
    await user.click(await box('from-prod'));
    expect(within(bar()).getByText('1 selected')).toBeTruthy();
    await user.click(button('Delete'));
    const dialog = screen.getByRole('dialog', { name: 'Delete dataset · from-prod' });
    expect(dialog.textContent).toContain('Deletes from-prod and its 10 cases (7 dev, 3 held out).');
    expect(dialog.textContent).not.toContain('Suites that name it');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('from-prod');
    expect(list.textContent).toContain('Deleted the dataset.');
    expect(dialog.textContent).toContain('Deleting cannot be undone: its cases close for good, and a new dataset of this name starts empty.');
    expect(dialog.textContent).not.toContain('undone in one step');
    const apply = within(dialog).getByRole('button', { name: 'Delete dataset' });
    expect(apply.className).toContain('danger');
    await user.click(apply);

    const status = await screen.findByRole('status');
    expect(status.textContent).toContain('Deleted dataset from-prod.');
    expect(status.textContent).not.toContain('One entry in history');
    const deletes = calls.filter((c) => c.method === 'DELETE' && c.path === '/admin/v1/eval/datasets/from-prod');
    expect(deletes.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    expect(datasets.map((d) => d.name)).toEqual(['labels.helpful', 'support-gold', 'search-gold']);
    await screen.findByRole('checkbox', { name: /^Select support-gold/ });
    expect(screen.queryByRole('checkbox', { name: /^Select from-prod/ })).toBeNull();
  });

  it('sends the note with the delete', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/datasets' });
    await user.click(await box('search-gold'));
    await user.click(button('Delete'));
    const dialog = screen.getByRole('dialog', { name: 'Delete dataset · search-gold' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'replaced by the new searches');
    await user.click(within(dialog).getByRole('button', { name: 'Delete dataset' }));
    expect((await screen.findByRole('status')).textContent).toContain('Deleted dataset search-gold.');
    const sent = calls.filter((c) => c.method === 'DELETE').map((c) => c.headers['X-Bobr-Reason']);
    expect(sent).toEqual([undefined, 'replaced by the new searches']);
  });

  it('names the suites that still name the dataset', async () => {
    const { user } = renderWithApp({ routes, hash: '#/datasets' });
    await user.click(await box('support-gold'));
    await user.click(button('Delete'));
    const dialog = screen.getByRole('dialog', { name: 'Delete dataset · support-gold' });
    expect(await within(dialog).findByText(/Suites that name it/)).toBeTruthy();
    expect(dialog.textContent).toContain('Suites that name it: support-pairwise, support-quality, support-smoke. Their runs fail until each names another dataset.');
  });

  it('greys both actions with two ticked', async () => {
    const { user } = renderWithApp({ routes, hash: '#/datasets' });
    await user.click(await box('from-prod'));
    await user.click(await box('search-gold'));
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
    for (const name of ['Rename', 'Delete']) {
      expect(button(name).disabled).toBe(true);
      expect(button(name).title).toBe('One dataset at a time');
    }
  });

  it('never renames a labels dataset, and lets only an admin delete one', async () => {
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...routes], hash: '#/datasets' });
    await user.click(await box('labels.helpful'));
    expect(button('Rename').disabled).toBe(true);
    expect(button('Rename').title).toBe(KEEPS_NAME);
    expect(button('Delete').disabled).toBe(true);
    expect(button('Delete').title).toBe(ADMIN_ONLY);
    await user.click(await box('labels.helpful'));
    await user.click(await box('from-prod'));
    expect(button('Rename').disabled).toBe(false);
    expect(button('Delete').disabled).toBe(false);
  });

  it('lets an admin delete a labels dataset, not rename it', async () => {
    const { user } = renderWithApp({ routes: [signedInAs('admin'), ...routes], hash: '#/datasets' });
    await user.click(await box('labels.helpful'));
    expect(button('Rename').disabled).toBe(true);
    expect(button('Rename').title).toBe(KEEPS_NAME);
    expect(button('Delete').disabled).toBe(false);
  });

  it('renames one dataset with the suites that name it', async () => {
    const { user } = renderWithApp({ routes, hash: '#/datasets' });
    await user.click(await box('support-gold'));
    await user.click(button('Rename'));
    const dialog = await screen.findByRole('dialog', { name: 'Rename · dataset support-gold' });
    const field = within(dialog).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'support-gold-v2');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('support-gold-v2');
    expect(list.textContent).toContain('support-quality');
    expect(dialog.textContent).toContain('Rename it back to undo it.');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 4 changes' }));
    expect(await screen.findByRole('checkbox', { name: /^Select support-gold-v2/ })).toBeTruthy();
    expect((await screen.findByRole('status')).textContent).toContain('Renamed dataset support-gold to support-gold-v2.');
    expect(suiteObjects.map((s) => (s.spec as unknown as { dataset: string }).dataset)).toEqual(['support-gold-v2', 'support-gold-v2', 'support-gold-v2']);
  });

  it('says the last dataset was deleted above the empty list', async () => {
    datasets.splice(0, datasets.length, ...datasets.filter((d) => d.name === 'from-prod'));
    const { user } = renderWithApp({ routes, hash: '#/datasets' });
    await user.click(await box('from-prod'));
    await user.click(button('Delete'));
    const dialog = screen.getByRole('dialog', { name: 'Delete dataset · from-prod' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Delete dataset' }));
    expect((await screen.findByRole('status')).textContent).toContain('Deleted dataset from-prod.');
    expect(await screen.findByText('No datasets yet')).toBeTruthy();
  });

  it('shows the server refusing a delete, and keeps the dataset', async () => {
    const gone: FixtureRoute = {
      method: 'DELETE', path: '/admin/v1/eval/datasets/from-prod',
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'dataset from-prod not found' } } }),
    };
    const { user } = renderWithApp({ routes: [gone, ...routes], hash: '#/datasets' });
    await user.click(await box('from-prod'));
    await user.click(button('Delete'));
    const dialog = screen.getByRole('dialog', { name: 'Delete dataset · from-prod' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('dataset from-prod not found');
    expect(within(dialog).queryByRole('list', { name: 'What changes' })).toBeNull();
    expect(datasets.map((d) => d.name)).toContain('from-prod');
  });

  it('keeps the name a link to the dataset page', async () => {
    renderWithApp({ routes, hash: '#/datasets' });
    const link = await screen.findByRole('link', { name: 'support-gold' });
    expect(link.getAttribute('href')).toBe('#/datasets/support-gold');
    expect(link.closest('tr')!.querySelector('input[type=checkbox]')).toBeTruthy();
  });

  it('shows no checkboxes to a read person', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...routes], hash: '#/datasets' });
    expect(await screen.findByText('support-gold')).toBeTruthy();
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
    expect(screen.queryByRole('group', { name: 'Selected datasets' })).toBeNull();
  });
});
