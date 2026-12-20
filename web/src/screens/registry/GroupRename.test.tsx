// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Renaming a group from its card on the operations list, on the demo's own fixtures. The tests share the registry
// fixtures' store and run in order: the last one renames agents.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { changeSetFixtures } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';

const ROUTES: FixtureRoute[] = [...changeSetFixtures, ...fixtures];
const cardOf = (g: string) => screen.getByRole('heading', { level: 2, name: g }).closest('.card') as HTMLElement;
// renameFrom opens group g's card menu and chooses Rename group.
async function renameFrom(user: UserEvent, g: string): Promise<void> {
  await user.click(await waitFor(() => within(cardOf(g)).getByRole('button', { name: `More for group ${g}` })));
  await user.click(within(cardOf(g)).getByRole('menuitem', { name: 'Rename group' }));
}
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
// undoRename answers a change set's undo as the server does for a rename's set, which the demo refuses: it renames
// group from back to to, through the demo's own rename route, so the store and its answer are the server's.
const RENAME = fixtures.find((f) => f.method === 'POST' && f.path instanceof RegExp && f.path.test('/admin/v1/objects/group/x/rename'))!;
const undoRename = (from: string, to: string): FixtureRoute => ({
  method: 'POST',
  path: /^\/admin\/v1\/change-sets\/\d+\/revert$/,
  reply: (req) => {
    const path = `/admin/v1/objects/group/${from}/rename`;
    return RENAME.reply({ ...req, path, body: JSON.stringify({ to }) }, path.match(RENAME.path as RegExp));
  },
});

describe('operations: renaming a group', () => {
  it('offers no rename to a person who may not edit groups', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...ROUTES], hash: '#/operations' });
    expect(await screen.findByRole('link', { name: 'agents.plan' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^More for group/ })).toBeNull();
  });

  it('offers no rename on a card with no group object', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/group', reply: () => ({ body: [] }) };
    const { user } = renderWithApp({ routes: [none, ...ROUTES], hash: '#/operations' });
    expect(await screen.findByRole('link', { name: 'agents.plan' })).toBeTruthy();
    expect(within(cardOf('agents')).getByText('No group object')).toBeTruthy();
    await user.click(within(cardOf('agents')).getByRole('button', { name: 'More for group agents' }));
    expect(within(cardOf('agents')).getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Edit group']);
  });

  it('offers Rename group on each stored group, after Edit group, in its menu', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'agents.plan' });
    for (const g of ['support', 'search', 'agents']) {
      await user.click(within(cardOf(g)).getByRole('button', { name: `More for group ${g}` }));
      expect(within(cardOf(g)).getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Edit group', 'Rename group']);
      await user.keyboard('{Escape}');
    }
  });

  it('undo puts the group back on the page, and the filter follows it back', async () => {
    const { user } = renderWithApp({ routes: [undoRename('lookup', 'search'), ...ROUTES], hash: '#/operations?group=search' });
    await renameFrom(user, 'search');
    const drawer = await screen.findByRole('dialog', { name: /Rename · group search/ });
    const field = within(drawer).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'lookup');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(drawer).findByRole('button', { name: 'Apply 3 changes' }));
    await waitFor(() => expect(location.hash).toBe('#/operations?group=lookup'));
    await waitFor(() => cardOf('lookup'));

    await user.click(within(await screen.findByRole('status')).getByRole('button', { name: /^Undo all/ }));
    const undo = await screen.findByRole('dialog', { name: /^Undo/ });
    await user.click(await within(undo).findByRole('button', { name: 'Undo 3 changes' }));

    await waitFor(() => expect(screen.getByRole('status').textContent).toContain('Undid 3 changes.'));
    await waitFor(() => expect(location.hash).toBe('#/operations?group=search'));
    expect(within(await waitFor(() => cardOf('search'))).getByRole('link', { name: 'search.embed' })).toBeTruthy();
    expect(screen.queryByRole('heading', { level: 2, name: 'lookup' })).toBeNull();
  });

  it('leaves a filter that is not on the renamed group as it is', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations?q=support' });
    await renameFrom(user, 'support');
    const drawer = await screen.findByRole('dialog', { name: /Rename · group support/ });
    const field = within(drawer).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'help');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(drawer).findByRole('button', { name: /^Apply \d+ changes$/ }));

    expect((await screen.findByRole('status')).textContent).toContain('Renamed group support to help.');
    expect(within(await waitFor(() => cardOf('help'))).getByRole('link', { name: 'support.reply' })).toBeTruthy();
    expect(location.hash).toBe('#/operations?q=support');
  });

  it('renames a group and everything that names it, then says so with undo', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations?group=agents&type=chat&q=plan' });
    await renameFrom(user, 'agents');
    const drawer = await screen.findByRole('dialog', { name: /Rename · group agents/ });
    const field = within(drawer).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'planning');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(drawer).findByRole('button', { name: 'Apply 2 changes' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const done = await screen.findByRole('status');
    expect(done.textContent).toContain('Renamed group agents to planning.');
    expect(within(done).getByText('planning').className).toContain('mono');
    expect(within(done).getByRole('button', { name: /^Undo all/ })).toBeTruthy();
    // The filter follows the new name and keeps the rest, so the card stays on screen.
    await waitFor(() => expect(location.hash).toBe('#/operations?group=planning&type=chat&q=plan'));
    expect(within(await waitFor(() => cardOf('planning'))).getByRole('link', { name: 'agents.plan' })).toBeTruthy();
    expect(screen.queryByRole('heading', { level: 2, name: 'agents' })).toBeNull();
  });
});
