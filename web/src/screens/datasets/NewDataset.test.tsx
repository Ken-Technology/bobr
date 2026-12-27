// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { NO_BEHALF } from '../../ui/ObjectEditor';
import { fixtures as registryFixtures } from '../registry/fixtures';
import { cases, datasets, fixtures } from './fixtures';
import { nameProblem } from './NewDataset';

// The registry's fixtures answer the operation picker's list.
const routes: FixtureRoute[] = [...fixtures, ...registryFixtures];
const asKey = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci', kind: 'key', role } }),
});
const asReader: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
};
const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as Record<string, unknown>;
const TAKEN = 'A dataset named support-gold exists already. Pick another name.';

// Each test starts from the seed: a created dataset is taken out again.
const seed = { datasets: datasets.map((d) => ({ ...d })), cases: [...cases].map(([k, v]) => [k, v.slice()] as const) };
afterEach(() => {
  datasets.splice(0, datasets.length, ...seed.datasets.map((d) => ({ ...d })));
  cases.clear();
  for (const [k, v] of seed.cases) cases.set(k, v.slice());
});

async function openSheet(user: ReturnType<typeof renderWithApp>['user']) {
  await user.click((await screen.findAllByRole('button', { name: 'New dataset' }))[0]);
  return screen.findByRole('dialog', { name: 'New dataset' });
}
const create = (sheet: HTMLElement) => within(sheet).getByRole('button', { name: 'Create dataset' }) as HTMLButtonElement;
const nameBox = (sheet: HTMLElement) => within(sheet).getByRole('textbox', { name: 'Name' });

describe('nameProblem', () => {
  it('takes a free, well-formed name and says why another is refused', () => {
    expect(nameProblem('', ['a'])).toBeUndefined();
    expect(nameProblem('refunds-gold', ['support-gold'])).toBeUndefined();
    expect(nameProblem('Refunds', [])).toMatch(/^A name is 1 to 128 characters/);
    expect(nameProblem('labels.tone', [])).toBe('Names that start with labels. are kept for the labelled examples of a rubric.');
    expect(nameProblem('support-gold', ['support-gold'])).toBe(TAKEN);
  });
});

describe('new dataset', () => {
  it('creates a dataset of calls, opens its page and then says so', async () => {
    const { calls, user } = renderWithApp({ routes, hash: '#/datasets' });
    const sheet = await openSheet(user);
    // Not ready: no name and no operation yet.
    expect(create(sheet).disabled).toBe(true);
    await user.type(nameBox(sheet), 'refunds-gold');
    expect(create(sheet).disabled).toBe(true);
    await user.type(within(sheet).getByRole('combobox', { name: 'Operation' }), 'support.reply');
    await user.keyboard('{Enter}');
    await user.type(within(sheet).getByRole('textbox', { name: 'Description (optional)' }), 'Refund questions');
    await user.type(within(sheet).getByLabelText('Note (optional)'), 'seed');
    await waitFor(() => expect(create(sheet).disabled).toBe(false));
    await user.click(create(sheet));

    await waitFor(() => expect(window.location.hash).toBe('#/datasets/refunds-gold'));
    expect(await screen.findByText('Created the dataset refunds-gold.')).toBeTruthy();
    const put = puts(calls)[0];
    expect(put.path).toBe('/admin/v1/eval/datasets/refunds-gold');
    expect(put.query.has('dry_run')).toBe(false);
    expect(put.headers['X-Bobr-Reason']).toBe('seed');
    expect(bodyOf(put)).toEqual({ kind: 'cases', operation: 'support.reply', description: 'Refund questions' });
    // The new dataset's page, with no case yet.
    expect(await screen.findByText('0 cases, 0 dev, 0 held out')).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: 'New dataset' })).toBeNull();
  });

  it('refuses a name the list holds and a name kept for labels, and sends nothing', async () => {
    const { calls, user } = renderWithApp({ routes, hash: '#/datasets?kind=labels' });
    const sheet = await openSheet(user);
    // support-gold is not among the filtered rows, and is still taken.
    await user.type(nameBox(sheet), 'support-gold');
    expect(within(sheet).getByText(TAKEN)).toBeTruthy();
    await user.type(within(sheet).getByRole('combobox', { name: 'Operation' }), 'support.reply');
    await user.keyboard('{Enter}');
    expect(create(sheet).disabled).toBe(true);
    await user.clear(nameBox(sheet));
    await user.type(nameBox(sheet), 'labels.tone');
    expect(within(sheet).getByText('Names that start with labels. are kept for the labelled examples of a rubric.')).toBeTruthy();
    expect(create(sheet).disabled).toBe(true);
    expect(puts(calls)).toHaveLength(0);
  });

  it('asks a change key on whose behalf, and sends it', async () => {
    const { calls, user } = renderWithApp({ routes: [asKey('change'), ...routes], hash: '#/datasets' });
    const sheet = await openSheet(user);
    await user.type(nameBox(sheet), 'refunds-gold');
    await user.selectOptions(within(sheet).getByRole('combobox', { name: 'A case is' }), 'session');
    await user.click(create(sheet));
    expect(within(sheet).getByText(NO_BEHALF)).toBeTruthy();
    expect(puts(calls)).toHaveLength(0);
    await user.type(within(sheet).getByLabelText(/On behalf of/), 'issue 12');
    await user.click(create(sheet));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    expect(puts(calls)[0].headers['X-Bobr-On-Behalf-Of']).toBe('issue 12');
    expect(bodyOf(puts(calls)[0])).toEqual({ kind: 'cases', subject: 'session' });
  });

  it("shows the server's refusal in the sheet and stays on the list", async () => {
    const refuse: FixtureRoute = {
      method: 'PUT', path: '/admin/v1/eval/datasets/refunds-gold',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'dataset refunds-gold already exists with another kind, operation, rubric or description' } } }),
    };
    const { user } = renderWithApp({ routes: [refuse, ...routes], hash: '#/datasets' });
    const sheet = await openSheet(user);
    await user.type(nameBox(sheet), 'refunds-gold');
    await user.selectOptions(within(sheet).getByRole('combobox', { name: 'A case is' }), 'trace');
    // A dataset of traces names no operation.
    expect(within(sheet).queryByRole('combobox', { name: 'Operation' })).toBeNull();
    await user.click(create(sheet));
    expect((await within(sheet).findByRole('alert')).textContent).toBe('dataset refunds-gold already exists with another kind, operation, rubric or description');
    expect(window.location.hash).toBe('#/datasets');
  });

  it('offers no New dataset to a reader', async () => {
    renderWithApp({ routes: [asReader, ...routes], hash: '#/datasets' });
    await screen.findByRole('link', { name: 'support-gold' });
    expect(screen.queryByRole('button', { name: 'New dataset' })).toBeNull();
  });

  it('creates the first dataset of the emptied demo from the empty state, and the list then holds it', async () => {
    const { calls, user } = renderWithApp({ routes, hash: '#/datasets', search: '?fixture=empty' });
    expect(await screen.findByText('No datasets yet')).toBeTruthy();
    expect(screen.getByText('A dataset holds the cases a suite runs on: create one here or with bobr dataset create, then add cases from a file or from a call.')).toBeTruthy();
    // One filled button on the page: the empty state's. The header has none and there is no toolbar.
    expect(screen.getAllByRole('button', { name: 'New dataset' })).toHaveLength(1);
    expect(screen.queryByRole('toolbar', { name: 'Datasets' })).toBeNull();
    const sheet = await openSheet(user);
    await user.type(nameBox(sheet), 'agent-runs');
    await user.selectOptions(within(sheet).getByRole('combobox', { name: 'A case is' }), 'trace');
    await user.click(create(sheet));
    await waitFor(() => expect(window.location.hash).toBe('#/datasets/agent-runs'));
    expect(bodyOf(puts(calls)[0])).toEqual({ kind: 'cases', subject: 'trace' });
    window.location.hash = '#/datasets';
    const table = await screen.findByRole('table', { name: 'Datasets' });
    expect(within(table).getAllByRole('rowheader').map((h) => h.textContent)).toEqual(['agent-runs']);
    expect(within(table).getByText('Agent traces')).toBeTruthy();
  });

  it('answers the same fields again with no change, and other fields with a conflict', async () => {
    const put = fixtures.find((r) => r.method === 'PUT')!;
    type Answer = { status?: number; body: { dataset?: { name: string; cases: number }; change?: { id: number } | null; error?: { code: string; message: string } } };
    const send = async (name: string, body: unknown, query = '') => {
      const path = `/admin/v1/eval/datasets/${name}`;
      return (await put.reply({ method: 'PUT', path, query: new URLSearchParams(query), headers: {}, body: JSON.stringify(body) }, path.match(put.path))) as Answer;
    };
    const same = await send('support-gold', { kind: 'cases', operation: 'support.reply', description: 'Invented support questions' });
    expect(same.body.change).toBeNull();
    expect(same.body.dataset).toMatchObject({ name: 'support-gold', cases: 40 });
    expect((await send('support-gold', { kind: 'cases', operation: 'search.rerank' })).status).toBe(409);
    expect((await send('refunds-gold', { kind: 'cases' })).body.error?.message).toBe('a cases dataset needs an operation');
    expect((await send('refunds-gold', { kind: 'cases', subject: 'trace', operation: 'support.reply' })).body.error?.message).toBe('a trace dataset names no operation');
    expect((await send('labels.tone', { kind: 'cases', operation: 'support.reply' })).body.error?.message).toBe("dataset names starting with labels. are kept for rubrics' labelled examples");
    // A dry run writes nothing and answers the change with id 0.
    expect((await send('refunds-gold', { kind: 'cases', operation: 'support.reply' }, 'dry_run=true')).body.change?.id).toBe(0);
    expect(datasets.some((d) => d.name === 'refunds-gold')).toBe(false);
    expect((await send('refunds-gold', { kind: 'cases', operation: 'support.reply' })).body.change?.id).toBeGreaterThan(0);
    expect(datasets.some((d) => d.name === 'refunds-gold')).toBe(true);
    expect(cases.get('refunds-gold')).toEqual([]);
  });
});
