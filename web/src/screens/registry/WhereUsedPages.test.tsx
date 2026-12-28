// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { api, setTransport } from '../../api/client';
import type { ReferenceList } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import { renderSettled, renderWithApp } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { fixtures as judges } from '../judges/fixtures';
import { promptFixtures } from '../prompts/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as registry } from './fixtures';

const all = [...registry, ...capacity, ...catalog, ...spend];
const usedBy = () => screen.getByRole('heading', { name: 'Used by' }).closest('.card') as HTMLElement;
const findUsedBy = async () => (await screen.findByRole('heading', { name: 'Used by' })).closest('.card') as HTMLElement;
const groups = (card: HTMLElement) => within(card).getAllByRole('list').map((l) => l.getAttribute('aria-label'));

async function refs(kind: string, name: string) {
  setTransport(fixtureTransport(registry));
  const list = (await api.get<ReferenceList>(`/admin/v1/objects/${kind}/${encodeURIComponent(name)}/references`)).references;
  return list.map((r) => `${r.id} ${r.role}`);
}

describe('where used in the demo, beyond models', () => {
  it('lists what names a vendor', async () => {
    expect(await refs('vendor', 'fake-a')).toEqual([
      'budget/fake-a-monthly#/match/vendor/0 budget_match',
      'model/embed-1#/route/0/vendors/0/vendor route',
      'model/large-1#/route/0/vendors/0/vendor route',
      'model/mid-1#/route/0/vendors/0/vendor route',
      'model/small-1#/route/1/vendors/0/vendor route',
      'model/small-2#/route/0/vendors/0/vendor route',
      'operation/agents.plan#/settings/vendors/1 vendor_order',
    ]);
  });

  it('lists what names an operation, the suites and experiments included', async () => {
    expect(await refs('operation', 'support.reply')).toEqual([
      'budget/tenant-cap#/match/operation/0 budget_match',
      'experiment/reply-thinking#/operation experiment_operation',
      'override/tenant-7.support.reply#/operation override_operation',
      'override/tenant-ap.support.reply#/operation override_operation',
      'suite/support-pairwise#/operation suite_operation',
      'suite/support-quality#/operation suite_operation',
      'suite/support-smoke#/operation suite_operation',
    ]);
  });

  it('lists what binds a prompt and what scores with a judge', async () => {
    // The three operations the prompts fixtures list as its bindings.
    expect(await refs('prompt', 'support/reply-system')).toEqual([
      'operation/agents.plan#/settings/prompt/name prompt_binding', 'operation/support.draft#/settings/prompt/name prompt_binding',
      'operation/support.reply#/settings/prompt/name prompt_binding',
    ]);
    expect(await refs('judge', 'helpful')).toEqual(['suite/support-quality#/scorers/1/judge suite_judge']);
    expect(await refs('judge', 'helpful-pair')).toEqual(['suite/support-pairwise#/scorers/0/judge suite_judge']);
    expect(await refs('judge', 'tone')).toEqual([]);
    await expect(refs('judge', 'nope')).rejects.toMatchObject({ status: 404, message: 'judge nope does not exist' });
  });
});

describe('the Used by card on each page', () => {
  it('shows on a vendor page, after its models', async () => {
    await renderSettled({ routes: all, hash: '#/vendors/fake-a' });
    const card = usedBy();
    expect(within(card).getByText('7 places name this vendor')).toBeTruthy();
    expect(groups(card)).toEqual(['Operations', 'Budgets', 'Models']);
    const models = within(card).getByRole('list', { name: 'Models' });
    expect(within(models).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
    expect(within(models).getAllByText('routes to it in tier 0')).toHaveLength(4);
    expect(within(within(card).getByRole('list', { name: 'Operations' })).getByText('puts it in its vendor order')).toBeTruthy();
    // After the vendor's models card, before its history.
    const titles = [...document.querySelectorAll('.card-h h2')].map((h) => h.textContent);
    expect(titles.indexOf('Used by')).toBe(titles.indexOf('History') - 1);
  });

  it("shows last on an operation's overview", async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const card = usedBy();
    expect(groups(card)).toEqual(['Overrides', 'Budgets', 'Suites', 'Experiments']);
    expect(within(card).getByRole('link', { name: 'reply-thinking' }).getAttribute('href')).toBe('#/experiments/reply-thinking');
    expect(within(within(card).getByRole('list', { name: 'Suites' })).getByText('support-quality')).toBeTruthy();
    expect(within(within(card).getByRole('list', { name: 'Suites' })).getByRole('link', { name: 'support-quality' }).getAttribute('href')).toBe('#/evals?suite=support-quality');
    const titles = [...document.querySelectorAll('.card-h h2')].map((h) => h.textContent);
    expect(titles.at(-1)).toBe('Used by');
  });

  it("shows on a prompt's Used by tab", async () => {
    const { user } = renderWithApp({ routes: [...promptFixtures(), ...registry], hash: '#/prompts/support%2Freply-system' });
    await user.click(await screen.findByRole('link', { name: 'Used by' }));
    expect(location.hash).toBe('#/prompts/support%2Freply-system?tab=bindings');
    const card = await findUsedBy();
    expect(await within(card).findByText('3 places name this prompt')).toBeTruthy();
    const ops = within(card).getByRole('list', { name: 'Operations' });
    expect(within(ops).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    expect(within(ops).getAllByText('starts its calls from it')).toHaveLength(3);
    expect(within(ops).getAllByRole('link').map((a) => a.textContent)).toEqual(['agents.plan', 'support.draft', 'support.reply']);
  });

  it("shows last on a judge's page", async () => {
    renderWithApp({ routes: [...judges, ...registry], hash: '#/judges/helpful' });
    const card = await findUsedBy();
    const suites = await within(card).findByRole('list', { name: 'Suites' });
    expect(within(suites).getByText('support-quality')).toBeTruthy();
    expect(within(suites).getByText('scores with it in a suite')).toBeTruthy();
    window.location.hash = '#/judges/tone';
    expect(await screen.findByText('Nothing uses this judge.')).toBeTruthy();
  });
});
