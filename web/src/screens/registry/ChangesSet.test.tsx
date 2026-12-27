// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { api, setTransport } from '../../api/client';
import type { ApiObject, Change, ChangeSetResult } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { entryWords } from './Changes';
import { fixtures } from './fixtures';

const demo = [...changeSetFixtures, ...fixtures];
let set = 0;

beforeAll(async () => {
  setTransport(fixtureTransport(demo));
  const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { title: 'Move 2 operations to search', writes: [
    { kind: 'operation', name: 'support.classify', patch: { group: 'search' } },
    { kind: 'operation', name: 'agents.plan', patch: { group: 'search' } },
  ] }, { reason: 'tidy groups' });
  set = res.change_set!.id;
});

describe("an object's Changes card and its change set", () => {
  it('marks a change of a set, links the set, and undoes all of it', async () => {
    const { calls, user } = await renderSettled({ routes: demo, hash: '#/operations/agents.plan/changes' });
    const part = await screen.findByText(/^Part of/);
    expect(within(part).getByRole('link', { name: 'Move 2 operations to search' }).getAttribute('href')).toBe(`#/history?set=${set}`);
    expect(part.textContent).toBe('Part of Move 2 operations to search, 2 changes');
    expect(screen.getAllByRole('button', { name: 'Revert' }).length).toBeGreaterThan(1); // reverting one change stays
    await user.click(screen.getByRole('button', { name: 'Undo all 2' }));
    const dialog = await screen.findByRole('dialog', { name: 'Undo · Move 2 operations to search' });
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('support.classify')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Undo 2 changes' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(calls.filter((c) => c.path === `/admin/v1/change-sets/${set}/revert`)).toHaveLength(2);
    const op = await api.get<ApiObject>('/admin/v1/objects/operation/agents.plan');
    expect((op.spec as { group?: string }).group).toBe('agents');
    expect(await screen.findByText(/^Reverted change/)).toBeTruthy();
  });

  it("reads one object's own changes as before, never collapsed, and an untitled card has no All changes link", async () => {
    const { calls } = await renderSettled({ routes: demo, hash: '#/operations/support.classify/changes' });
    await screen.findAllByRole('button', { name: 'Revert' });
    const own = calls.filter((c) => c.path === '/admin/v1/changes' && c.query.get('name') === 'support.classify');
    expect(own.length).toBeGreaterThan(0);
    for (const c of own) {
      expect(c.query.get('kind')).toBe('operation');
      expect(c.query.get('collapse')).toBeNull();
      expect(c.query.get('change_set')).toBeNull();
    }
    expect(calls.some((c) => c.path === '/admin/v1/changes' && c.query.get('collapse') !== null)).toBe(false);
    expect(screen.queryByRole('link', { name: 'All changes' })).toBeNull();
  });

  it("links a titled Changes card to all changes", async () => {
    await renderSettled({ routes: demo, hash: '#/models/small-1' });
    expect((await screen.findByRole('link', { name: 'All changes' })).getAttribute('href')).toBe('#/history');
  });

  it('folds an entry of four or more sentences to its first, with a toggle for the rest', async () => {
    const created = {
      id: 7, project: 'demo', kind: 'model', name: 'small-1', version: 1, before: null,
      after: { types: ['chat'], price: { input: 1 }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'x', weight: 2 }] }] },
      reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-12-01T10:00:00Z',
    };
    const history: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [created], next: '' } }) };
    const { user } = await renderSettled({ routes: [history, ...demo], hash: '#/models/small-1' });
    const entry = (await screen.findByText('Created the model.')).closest('.chg') as HTMLElement;
    expect([...entry.querySelectorAll('.what')].map((w) => w.textContent)).toEqual(['Created the model.']);
    const more = within(entry).getByRole('button', { name: 'and 4 more changes' });
    expect(more.getAttribute('aria-expanded')).toBe('false');
    await user.click(more);
    expect(entry.querySelectorAll('.what')).toHaveLength(5);
    await user.click(within(entry).getByRole('button', { name: 'Show fewer' }));
    expect(entry.querySelectorAll('.what')).toHaveLength(1);
  });

  it('draws an entry of three sentences whole, with no toggle', async () => {
    const created = {
      id: 8, project: 'demo', kind: 'model', name: 'small-1', version: 1, before: null,
      after: { types: ['chat'], price: { input: 1 } },
      reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-12-01T10:00:00Z',
    } as unknown as Change;
    expect(entryWords(created)).toHaveLength(3);
    const history: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [created], next: '' } }) };
    await renderSettled({ routes: [history, ...demo], hash: '#/models/small-1' });
    const entry = (await screen.findByText('Created the model.')).closest('.chg') as HTMLElement;
    expect(entry.querySelectorAll('.what')).toHaveLength(3);
    expect(entry.querySelector('.rg-fold')).toBeNull();
  });

  it('leaves Settings > History drawing every sentence of a long entry: only the Changes card folds', async () => {
    const created = {
      id: 9, project: 'demo', kind: 'model', name: 'small-1', version: 1, before: null,
      after: { types: ['chat'], price: { input: 1 }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'x', weight: 2 }] }] },
      reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-12-01T10:00:00Z',
    } as unknown as Change;
    const page: FixtureRoute = {
      method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [created], next_cursor: '', change_sets: [] } }),
    };
    // History's row says the first sentence and how many follow; the change opened beside the list draws them all.
    await renderSettled({ routes: [page, ...demo], hash: '#/history?change=9' });
    const said = within(await screen.findByRole('complementary', { name: 'model small-1' })).getByRole('list', { name: 'What changed' });
    expect(within(said).getAllByRole('listitem')).toHaveLength(entryWords(created).length);
    expect(within(said).getAllByRole('listitem').length).toBeGreaterThanOrEqual(4);
    expect(within(said).getByText('Created the model.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /more changes$/ })).toBeNull();
  });
});
