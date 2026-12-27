// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { Change } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures as evalFixtures, suiteObjects } from '../evals/fixtures';
import { datasetLines } from './DatasetsBulk';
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
// said is the toast an apply shows. The list's footer counts its rows in a status of its own, so the toast is
// found by its class and not by the role alone.
const said = () => waitFor(() => {
  const toast = document.querySelector<HTMLElement>('.toast[role="status"]');
  if (!toast) throw new Error('no toast yet');
  return toast;
});

const KEEPS_NAME = 'A labels dataset keeps its name, which is how its rubric finds it';
const ADMIN_ONLY = 'Only an admin deletes a labels dataset';
const LABELS_WRITTEN = 'A labels dataset is written only by the label queue';
const DELETE_MANY = 'Deleting cannot be undone: their cases close for good, and a new dataset of one of these names starts empty.';
const EDIT_NOTE = 'A dataset change has no undo: to put a description back, edit it again.';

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

    const status = await said();
    expect(status.textContent).toContain('Deleted the dataset from-prod.');
    // The name is plain, as in "Created the dataset from-prod."
    expect(status.querySelector('code')).toBeNull();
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
    expect((await said()).textContent).toContain('Deleted the dataset search-gold.');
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

  it("edits a dataset's description on its own page, where Add from a file stays the one filled button", async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/datasets/from-prod' });
    const edit = await screen.findByRole('button', { name: 'Edit description' });
    expect(edit.classList.contains('pri')).toBe(false);
    expect([...document.querySelectorAll('.hdr .btn.pri')].map((b) => b.textContent)).toEqual(['Add from a file']);
    await user.click(edit);
    const dialog = screen.getByRole('dialog', { name: 'Edit description · from-prod' });
    const field = within(dialog).getByLabelText('Description') as HTMLInputElement;
    expect(field.value).toBe('Replies taken from production calls');
    await user.clear(field);
    await user.type(field, 'Hard refund questions');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('Changed the description to "Hard refund questions" (was "Replies taken from production calls").');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));

    expect((await said()).textContent).toContain('Set the description of 1 dataset.');
    expect(screen.queryByRole('dialog', { name: 'Edit description · from-prod' })).toBeNull();
    // The page reads the dataset again and shows the new line.
    expect(await screen.findByText('Hard refund questions', { selector: 'dd' })).toBeTruthy();
    const sent = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/eval/datasets/update');
    expect(sent.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    expect(JSON.parse(sent[1].body ?? '{}')).toEqual({ names: ['from-prod'], description: 'Hard refund questions' });
  });

  it('takes many datasets for Edit description and Delete, one for Rename', async () => {
    const { user } = renderWithApp({ routes, hash: '#/datasets' });
    await user.click(await box('from-prod'));
    await user.click(await box('search-gold'));
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
    expect(button('Rename').disabled).toBe(true);
    expect(button('Rename').title).toBe('One dataset at a time');
    expect(button('Edit description').disabled).toBe(false);
    expect(button('Delete').disabled).toBe(false);
  });

  it('deletes two datasets in one write, names what goes with them, and says it cannot be undone', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/datasets' });
    await user.click(await box('support-gold'));
    await user.click(await box('from-prod'));
    await user.click(button('Delete'));
    const dialog = screen.getByRole('dialog', { name: 'Delete · 2 datasets' });
    expect(dialog.textContent).toContain('Deletes 2 datasets and every case they hold:');
    expect(dialog.textContent).toContain('support-gold 40 cases (34 dev, 6 held out)');
    expect(dialog.textContent).toContain('from-prod 10 cases (7 dev, 3 held out)');
    expect(await within(dialog).findByText(/Suites that name one of them/)).toBeTruthy();
    expect(dialog.textContent).toContain('Suites that name one of them: support-pairwise, support-quality, support-smoke. Their runs fail until each names another dataset.');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('Deleted the dataset.');
    expect(list.textContent).toContain('Its 40 cases (34 dev, 6 held out) close for good.');
    expect(dialog.textContent).toContain(DELETE_MANY);
    await user.click(within(dialog).getByRole('button', { name: 'Delete 2 datasets' }));

    const status = await said();
    expect(status.textContent).toContain('Deleted 2 datasets. One entry in history.');
    expect(within(status).queryByRole('button', { name: /Undo all/ })).toBeNull();
    const posts = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/eval/datasets/delete');
    expect(posts.map((c) => [c.query.get('dry_run'), JSON.parse(c.body ?? '{}').names])).toEqual([
      ['true', ['support-gold', 'from-prod']], [null, ['support-gold', 'from-prod']],
    ]);
    expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
    expect(datasets.map((d) => d.name)).toEqual(['labels.helpful', 'search-gold']);
  });

  it('shows the server refusing a batch, and deletes nothing', async () => {
    const gone: FixtureRoute = {
      method: 'POST', path: '/admin/v1/eval/datasets/delete',
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'dataset from-prod not found' } } }),
    };
    const { user } = renderWithApp({ routes: [gone, ...routes], hash: '#/datasets' });
    await user.click(await box('from-prod'));
    await user.click(await box('search-gold'));
    await user.click(button('Delete'));
    const dialog = screen.getByRole('dialog', { name: 'Delete · 2 datasets' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('dataset from-prod not found');
    expect(datasets.map((d) => d.name)).toEqual(['labels.helpful', 'support-gold', 'from-prod', 'search-gold']);
  });

  it('gives three datasets one description, and names the one that has it', async () => {
    const { user, calls } = renderWithApp({ routes, hash: '#/datasets' });
    await user.click(await box('support-gold'));
    await user.click(await box('from-prod'));
    await user.click(await box('search-gold'));
    await user.click(button('Edit description'));
    const dialog = screen.getByRole('dialog', { name: 'Edit description · 3 datasets' });
    expect(dialog.textContent).toContain('support-gold Invented support questions');
    await user.type(within(dialog).getByLabelText('Description'), 'Invented support questions');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('Changed the description to "Invented support questions" (was "Replies taken from production calls").');
    expect(dialog.textContent).toContain('Already as asked, left as is: support-gold.');
    expect(dialog.textContent).toContain(EDIT_NOTE);
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));

    const status = await said();
    expect(status.textContent).toContain('Set the description of 2 datasets. One entry in history.');
    expect(within(status).queryByRole('button', { name: /Undo all/ })).toBeNull();
    expect(datasets.find((d) => d.name === 'search-gold')!.description).toBe('Invented support questions');
    const sent = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/eval/datasets/update').map((c) => JSON.parse(c.body ?? '{}'));
    expect(sent).toEqual([
      { names: ['support-gold', 'from-prod', 'search-gold'], description: 'Invented support questions' },
      { names: ['support-gold', 'from-prod', 'search-gold'], description: 'Invented support questions' },
    ]);
  });

  it("clears one dataset's description, with no set to name", async () => {
    const { user } = renderWithApp({ routes, hash: '#/datasets' });
    await user.click(await box('from-prod'));
    await user.click(button('Edit description'));
    const dialog = screen.getByRole('dialog', { name: 'Edit description · from-prod' });
    const field = within(dialog).getByLabelText('Description') as HTMLInputElement;
    expect(field.value).toBe('Replies taken from production calls');
    await user.clear(field);
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('Cleared the description (was "Replies taken from production calls").');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    const status = await said();
    expect(status.textContent).toContain('Cleared the description of 1 dataset.');
    expect(status.textContent).not.toContain('One entry in history');
    expect(datasets.find((d) => d.name === 'from-prod')!.description).toBeUndefined();
  });

  it("never edits a labels dataset's description", async () => {
    const { user } = renderWithApp({ routes: [signedInAs('admin'), ...routes], hash: '#/datasets' });
    await user.click(await box('labels.helpful'));
    await user.click(await box('from-prod'));
    expect(button('Edit description').disabled).toBe(true);
    expect(button('Edit description').title).toBe(LABELS_WRITTEN);
    expect(button('Delete').disabled).toBe(false);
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
    expect((await said()).textContent).toContain('Renamed dataset support-gold to support-gold-v2.');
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
    expect((await said()).textContent).toContain('Deleted the dataset from-prod.');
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

  it('says of an empty dataset that it has no cases, while it is still there', () => {
    const before = { description: '', cases: 0, dev: 0, holdout: 0 };
    expect(datasetLines({ kind: 'dataset', name: 'empty-set', before, after: null } as unknown as Change)?.at(-1)).toBe('It has no cases.');
  });

  it('shows no checkboxes to a read person', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...routes], hash: '#/datasets' });
    expect(await screen.findByText('support-gold')).toBeTruthy();
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
    expect(screen.queryByRole('group', { name: 'Selected datasets' })).toBeNull();
  });
});
