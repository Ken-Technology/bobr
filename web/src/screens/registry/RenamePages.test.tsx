// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { api, setTransport } from '../../api/client';
import type { Change, ChangeSet } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { vendorModelRoutes } from '../inbox/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures } from './fixtures';

const demo = [...changeSetFixtures, ...fixtures];
const vendorDemo = [...changeSetFixtures, ...vendorModelRoutes(), ...fixtures, ...capacity, ...catalog, ...spend];

// rename clicks the page's Rename, types the new name, asks for the review and applies it.
async function rename(user: UserEvent, dialogName: string, to: string, apply: string) {
  await user.click(await screen.findByRole('button', { name: 'Rename' }));
  const d = screen.getByRole('dialog', { name: dialogName });
  const input = within(d).getByLabelText('New name');
  await user.clear(input);
  await user.type(input, to);
  await user.click(within(d).getByRole('button', { name: 'Review changes' }));
  await within(d).findByRole('list', { name: 'What changes' });
  await user.click(within(d).getByRole('button', { name: apply }));
}

// notice is the text of the line over the page whose words match words (SetApplied's .set-done-t).
const notice = async (words: RegExp) => (await screen.findByText(words)).closest('.set-done-t')?.textContent;

// entryOf is the history entry whose first sentence is text.
const entryOf = async (text: string) =>
  (await screen.findByText((_, el) => el?.className === 'what' && el.textContent === text)).closest('.chg') as HTMLElement;

describe("an object's history and the sets of its changes", () => {
  const at = '2026-12-15T10:00:00Z';
  const set = (id: number, more: Partial<ChangeSet>): ChangeSet => ({
    id, project: 'demo', title: `Set ${id}`, note: '', actor: 'ana@example.com', actor_kind: 'user', size: 2, created_at: at, ...more,
  });
  const change = (id: number, of: number): Change => ({
    id, project: 'demo', kind: 'operation', name: 'agents.plan', version: id, before: { group: 'agents' }, after: { group: 'search' },
    reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: at, change_set: of,
  }) as Change;
  // One answer for the card's list and for each set's summary (change_set=<id>&limit=1): both read change_sets.
  const history: FixtureRoute = {
    method: 'GET', path: '/admin/v1/changes',
    reply: () => ({ body: { changes: [change(62, 32), change(61, 31)], next_cursor: '', change_sets: [
      set(31, { title: 'Edit 2 objects', no_undo: true }), set(32, { title: 'Move 2 operations to search', undone_by: 40 }),
    ] } }),
  };

  it('offers Undo all for neither a set bobr never undoes nor a set already undone, and links the undo', async () => {
    await renderSettled({ routes: [history, ...demo], hash: '#/operations/agents.plan/changes' });
    const undone = (await screen.findByText('Move 2 operations to search')).closest('.chg') as HTMLElement;
    expect(undone.querySelector('.rg-set')?.textContent).toBe('Part of Move 2 operations to search, 2 changes, undone by change set 40');
    expect(within(undone).getByRole('link', { name: 'change set 40' }).getAttribute('href')).toBe('#/history?set=40');
    expect(within(undone).queryByRole('button', { name: /^Undo all/ })).toBeNull();
    const never = screen.getByText('Edit 2 objects').closest('.chg') as HTMLElement;
    expect(within(never).queryByRole('button', { name: /^Undo all/ })).toBeNull();
  });
});
