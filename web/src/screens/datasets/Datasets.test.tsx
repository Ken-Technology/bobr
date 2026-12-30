// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';
import { suiteObjects } from '../evals/fixtures.data';
import { fixtures } from './fixtures';

const empty: FixtureRoute = { method: 'GET', path: '/admin/v1/eval/datasets', reply: () => ({ body: { datasets: [] } }) };

const failing: FixtureRoute = {
  method: 'GET',
  path: '/admin/v1/eval/datasets',
  reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'internal error' } } }),
};
const asReader: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
};

const row = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;
// values are a row's cells after its name, as the table draws them: Kind, Operation or rubric, Suites, Cases, Dev,
// Held out.
const values = (name: string) => [...row(name).querySelectorAll('.dtbl-v')].map((v) => v.textContent);
const shown = () => within(screen.getByRole('table', { name: 'Datasets' })).getAllByRole('rowheader').map((h) => h.textContent);
const links = (name: string) => within(row(name)).getAllByRole('link').map((a) => a.getAttribute('href'));
// suitesOf is a row's Suites cell: the third of its values, after Kind and Operation or rubric.
const suitesOf = (name: string) => row(name).querySelectorAll('.dtbl-v')[2] as HTMLElement;
const search = () => screen.getByRole('textbox', { name: 'Search datasets' });

describe('datasets', () => {
  it('lists the datasets: a plain name, the kind, what it belongs to as a tag, and the counts as plain numbers', async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/datasets' });
    const name = await screen.findByRole('link', { name: 'support-gold' });
    expect(name.getAttribute('href')).toBe('#/datasets/support-gold');
    expect(name.closest('.mono')).toBeNull();

    const gold = values('support-gold');
    expect(gold[0]).toBe('Cases');
    // A kind is plain text in the secondary tone, as the Judges list's Kind is: no chip.
    expect(row('support-gold').querySelector('.chip:not(a)')).toBeNull();
    expect(within(row('support-gold')).getByText('Cases', { selector: 'td .muted' }).className).toBe('muted');
    // The column names both things it holds: a labels dataset's cell is a rubric, not an operation.
    expect(within(screen.getByRole('table', { name: 'Datasets' })).getAllByRole('columnheader').map((h) => h.textContent))
      .toEqual(expect.arrayContaining(['Operation or rubric']));
    expect(gold.slice(3)).toEqual(['40', '34', '6']);
    expect(gold[1]).toContain('support.reply');
    expect(links('support-gold').slice(0, 2)).toEqual(['#/datasets/support-gold', '#/operations/support.reply']);

    const labels = values('labels.helpful');
    expect(labels[0]).toBe('Labels');
    expect(labels.slice(3)).toEqual(['34', '15', '19']);
    // A labels dataset belongs to a rubric: its tag opens the rubric.
    expect(links('labels.helpful')).toEqual(['#/datasets/labels.helpful', '#/labels/helpful']);

    expect(screen.getByText('4 datasets')).toBeTruthy();
    // In the header New dataset is the small button every list's header has.
    expect(screen.getByRole('button', { name: 'New dataset' }).classList.contains('sm')).toBe(true);
    expect(calls.some((c) => c.path === '/admin/v1/eval/datasets')).toBe(true);
  });

  it('names the suites that run on a dataset: the first as its tag, the rest as a count that opens them', async () => {
    // The list of suites is the one the header's Suites tab counts: the page reads it once.
    const suites: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/suite', reply: () => ({ body: suiteObjects }) };
    const { calls } = renderWithApp({ routes: [suites, ...fixtures], hash: '#/datasets' });
    await screen.findByRole('link', { name: 'support-gold' });
    const cell = () => suitesOf('support-gold');
    await waitFor(() => expect(cell().querySelector('a')).toBeTruthy());
    const names = suiteObjects.filter((o) => (o.spec as { dataset?: string }).dataset === 'support-gold').map((o) => o.name).sort();
    expect(names.length).toBeGreaterThan(1);
    const [first, more] = [...cell().querySelectorAll('a')];
    expect([first.textContent, first.getAttribute('href')]).toEqual([names[0], `#/evals?suite=${names[0]}`]);
    expect(more.textContent).toBe(`+${names.length - 1}`);
    expect(more.getAttribute('href')).toBe('#/suites?dataset=support-gold');
    expect(more.getAttribute('aria-label')).toBe(`${names.length - 1} more ${names.length === 2 ? 'suite' : 'suites'}: ${names.slice(1).join(', ')}. Open Suites`);
    // A dataset no suite runs on has the table's dash.
    expect(suitesOf('search-gold').querySelector('a')).toBeNull();
    expect(suitesOf('search-gold').textContent).toBe(NONE);
    expect(calls.filter((c) => c.path === '/admin/v1/objects/suite')).toHaveLength(1);
    expect(within(screen.getByRole('table', { name: 'Datasets' })).getAllByRole('columnheader').map((h) => h.textContent)).toContain('Suites');
  });

  it('filters by kind, operation and text, in the address', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/datasets' });
    await screen.findByRole('link', { name: 'support-gold' });
    await user.type(search(), 'kind:labels{Enter}');
    await waitFor(() => expect(shown()).toEqual(['labels.helpful']));
    expect(window.location.hash).toBe('#/datasets?kind=labels');
    expect(screen.getByRole('button', { name: 'Remove filter: Kind is Labels' })).toBeTruthy();
    expect(screen.getByText('1 of 4 datasets')).toBeTruthy();
    window.location.hash = '#/datasets?operation=support.reply';
    await waitFor(() => expect(shown().sort()).toEqual(['from-prod', 'support-gold']));
    window.location.hash = '#/datasets?q=production';
    await waitFor(() => expect(shown()).toEqual(['from-prod']));
    window.location.hash = '#/datasets?q=nothing-like-this';
    expect(await screen.findByText('No datasets match')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.hash).toBe('#/datasets'));
    await waitFor(() => expect(shown()).toHaveLength(4));
  });

  it('hides a column from the columns menu and keeps the name', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/datasets' });
    await screen.findByRole('link', { name: 'support-gold' });
    const table = screen.getByRole('table', { name: 'Datasets' });
    expect(within(table).getByRole('columnheader', { name: 'Held out' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const menu = screen.getByRole('dialog', { name: 'Columns' });
    await user.click(within(menu).getByRole('checkbox', { name: 'Held out' }));
    await waitFor(() => expect(within(table).queryByRole('columnheader', { name: 'Held out' })).toBeNull());
    expect(within(table).getByRole('columnheader', { name: 'Name' })).toBeTruthy();
    // The name is the row's title: the menu cannot hide it.
    expect((within(menu).getByRole('checkbox', { name: 'Name' }) as HTMLInputElement).disabled).toBe(true);
    expect(screen.getByRole('button', { name: /^Row height/ })).toBeTruthy();
  });

  it('docks the bar of the ticked rows under the list', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/datasets' });
    await user.click(await screen.findByRole('checkbox', { name: /^Select from-prod/ }));
    const bar = screen.getByRole('group', { name: 'Selected datasets' });
    // The list's body comes right before the bar: nothing of the page sits between the list and its actions.
    expect(bar.previousElementSibling?.classList.contains('lbody')).toBe(true);
  });

  it('says there is no dataset yet, with its action, also under a filter left in the address', async () => {
    renderWithApp({ routes: [empty], hash: '#/datasets?kind=labels' });
    expect(await screen.findByText('No datasets yet')).toBeTruthy();
    expect(screen.queryByText('No datasets match')).toBeNull();
    expect(screen.getAllByRole('button', { name: 'New dataset' })).toHaveLength(1);
  });

  it('says what a dataset is when there is none, with the action only for who may create one', async () => {
    renderWithApp({ routes: [asReader, empty], hash: '#/datasets' });
    expect(await screen.findByText('No datasets yet')).toBeTruthy();
    expect(screen.getByText('A dataset holds the cases a suite runs on. A person with the change role creates one here or with bobr dataset create.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'New dataset' })).toBeNull();
  });

  it('shows the error with a retry', async () => {
    renderWithApp({ routes: [failing], hash: '#/datasets' });
    expect(await screen.findByRole('button', { name: 'Try again' })).toBeTruthy();
  });
});
