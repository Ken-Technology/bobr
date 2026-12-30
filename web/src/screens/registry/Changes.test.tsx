// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { Change } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures } from './fixtures';

const demo = [...changeSetFixtures, ...fixtures];
const at = '2026-12-15T10:00:00Z';
const change = (id: number, version: number, before: unknown, after: unknown, more: Partial<Change>): Change => ({
  id, project: 'demo', kind: 'operation', name: 'agents.plan', version, before, after, reason: '', actor: 'ana@example.com',
  actor_kind: 'user', created_at: at, ...more,
}) as Change;
// list answers the card's GET /admin/v1/changes: an edit by a person, and the change that created the operation, by the catalog.
const list: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
  change(2, 2, { group: 'agents' }, { group: 'search' }, { reason: 'tidy groups' }),
  change(1, 1, null, { group: 'agents' }, { reason: 'first write', actor: 'catalog', actor_kind: 'system' }),
], next_cursor: '' } }) };

describe("an object's History card", () => {
  it('puts every note under the row, to its right edge, with or without a Revert', async () => {
    await renderSettled({ routes: [list, ...demo], hash: '#/operations/agents.plan/changes' });
    const notes = [await screen.findByText('tidy groups'), screen.getByText('first write')];
    for (const n of notes) {
      expect(n.className).toBe('why');
      expect(n.parentElement!.classList.contains('chg')).toBe(true); // a cell of the row's grid, not of its middle column
    }
    const [edit, created] = notes.map((n) => n.parentElement as HTMLElement);
    const revert = within(edit).getByRole('button', { name: 'Revert' });
    expect(revert.classList.contains('gh')).toBe(true);
    expect(within(created).queryByRole('button', { name: 'Revert' })).toBeNull();
    expect(created.querySelector('.rg-chg-acts')).toBeNull(); // no empty button slot
    expect(within(created).getByRole('link', { name: 'catalog' }).getAttribute('href')).toBe('#/upstream');
  });

  it('says what the card would hold when the object has no change', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [], next_cursor: '' } }) };
    await renderSettled({ routes: [none, ...demo], hash: '#/operations/agents.plan/changes' });
    const title = await screen.findByText('No changes yet');
    const box = title.closest('.empty') as HTMLElement; // the kit's empty state, not a bare line
    expect(box).toBeTruthy();
    expect(box.querySelector('.empty-b')!.textContent).toBe('Each change shows here with who made it, what it changed and a way to revert it.');
    expect(within(box).queryByRole('button')).toBeNull();
    expect(screen.queryByText('No changes yet.')).toBeNull();
  });

  it("sets a group's name and the name a rename left behind in the text face: the group is its link, the former name is none", async () => {
    const renamed: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
      change(3, 3, { group: 'search' }, { group: 'search' }, { renamed_from: 'agents.draft' }),
      change(2, 2, { group: 'agents' }, { group: 'search' }, {}),
    ], next_cursor: '' } }) };
    await renderSettled({ routes: [renamed, ...demo], hash: '#/operations/agents.plan/changes' });
    const what = (text: string) => screen.findByText((_, el) => el?.className === 'what' && el.textContent === text);
    const moved = await what('Changed the group to search (was agents).');
    expect(within(moved).getAllByRole('link').map((a) => a.textContent)).toEqual(['search', 'agents']);
    const was = await what('Renamed from agents.draft.');
    expect([...was.querySelectorAll('.nm')].map((n) => n.textContent)).toEqual(['agents.draft']);
    expect(was.querySelector('.mono, a')).toBeNull();
  });

  it('reverts from an outline button, closes the form on Escape and says the revert in a toast', async () => {
    const user = userEvent.setup();
    await renderSettled({ routes: demo, hash: '#/operations/support.reply/changes' });
    const entry = (await screen.findAllByRole('button', { name: 'Revert' }))[0].closest('.chg') as HTMLElement;
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    const form = entry.querySelector('form.rg-revert') as HTMLElement;
    // The page's one filled button is the header's Edit: the form's own Revert is an outline one.
    const submit = within(form).getByRole('button', { name: 'Revert' });
    expect(submit.classList.contains('pri')).toBe(false);
    expect(submit.classList.contains('out')).toBe(true);
    expect(document.activeElement).toBe(within(form).getByLabelText('Note (optional)'));

    await user.keyboard('{Escape}');
    expect(entry.querySelector('form.rg-revert')).toBeNull();
    const again = within(entry).getByRole('button', { name: 'Revert' });
    expect(document.activeElement).toBe(again);

    await user.click(again);
    await user.click(within(entry.querySelector('form.rg-revert') as HTMLElement).getByRole('button', { name: 'Revert' }));
    await waitFor(() => expect([...document.querySelectorAll('.toasts .toast-m')].map((m) => m.textContent)).toContain('Reverted the change.'));
  });
});
