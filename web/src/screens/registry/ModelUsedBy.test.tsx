// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { api, setTransport } from '../../api/client';
import type { ApiObject, ReferenceList } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as registry } from './fixtures';

const all = [...registry, ...capacity, ...catalog, ...spend];
const usedBy = () => screen.getByRole('heading', { name: 'Used by' }).closest('.card') as HTMLElement;

async function refs(kind: string, name: string): Promise<ReferenceList['references']> {
  setTransport(fixtureTransport(registry));
  return (await api.get<ReferenceList>(`/admin/v1/objects/${kind}/${encodeURIComponent(name)}/references`)).references;
}

describe('where used in the demo', () => {
  it('lists what names a model across the registry, the budgets, the families and the judges', async () => {
    expect((await refs('model', 'large-1')).map((r) => `${r.id} ${r.role}`)).toEqual([
      'budget/new-one#/match/model/0 budget_match',
      'family/locked-swift#/current family_current',
      'family/swift#/current family_current',
      'operation/agents.plan#/settings/model model',
      'operation/support.reply#/settings/model model',
    ]);
  });

  it('names the operations that take a group default', async () => {
    const list = await refs('model', 'small-1');
    expect(list.map((r) => r.id)).toEqual(['budget/tenant-cap#/switch_to', 'group/support#/settings/model']);
    expect(list[1].follows).toEqual(['operation/lead.fit', 'operation/support.classify', 'operation/support.draft']);
  });

  it('names the judges that run a model', async () => {
    expect((await refs('model', 'mid-1')).map((r) => r.id)).toEqual(['judge/tone#/model', 'operation/billing.note#/settings/model']);
    expect((await refs('model', 'small-2')).map((r) => r.id)).toEqual([
      'budget/new-one#/match/model/1', 'judge/helpful#/model', 'judge/helpful-pair#/model', 'operation/search.rerank#/settings/model',
      'operation/support.classify#/variants/1/settings/model', 'operation/support.reply#/settings/picks/models/0/model',
      'override/tenant-a.support.classify#/settings/model',
    ]);
  });

  it('answers an empty list for a model nothing names, and for the settings object', async () => {
    expect(await refs('model', 'included-1')).toEqual([]);
    expect(await refs('settings', 'project')).toEqual([]);
  });

  it('answers not_found for a model that does not exist', async () => {
    await expect(refs('model', 'nope-9')).rejects.toMatchObject({ status: 404, message: 'model nope-9 does not exist' });
  });

  it('leaves the object route answering the object itself', async () => {
    setTransport(fixtureTransport(registry));
    expect(await api.get<ApiObject>('/admin/v1/objects/model/small-1')).toMatchObject({ kind: 'model', name: 'small-1' });
    await expect(api.get('/admin/v1/objects/model/nope-9')).rejects.toMatchObject({ status: 404 });
  });
});

describe('the model page', () => {
  it('shows every place that names the model, grouped', async () => {
    await renderSettled({ routes: all, hash: '#/models/small-1' });
    const card = usedBy();
    expect(within(card).getByText('2 places name this model')).toBeTruthy();
    const groups = within(card).getByRole('list', { name: 'Group defaults' });
    expect(within(groups).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
    expect(within(groups).getByText(/take their model from here/).textContent).toBe('lead.fit, support.classify and support.draft take their model from here.');
    expect(within(within(card).getByRole('list', { name: 'Budgets' })).getByText('switches to it when spent')).toBeTruthy();
  });

  it('puts the operations first, then the budgets and the families', async () => {
    await renderSettled({ routes: all, hash: '#/models/large-1' });
    const card = usedBy();
    expect(within(card).getAllByRole('list').map((l) => l.getAttribute('aria-label'))).toEqual(['Operations', 'Budgets', 'Families']);
    expect(within(within(card).getByRole('list', { name: 'Operations' })).getAllByRole('link').map((a) => a.textContent)).toEqual(['agents.plan', 'support.reply']);
  });

  it('says so when nothing uses the model', async () => {
    await renderSettled({ routes: all, hash: '#/models/included-1' });
    const card = usedBy();
    expect(within(card).getByText('Nothing uses this model.')).toBeTruthy();
    expect(within(card).queryByText(/names? this model/)).toBeNull();
  });
});
