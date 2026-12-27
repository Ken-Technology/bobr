// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Renaming a group from its line on the operations list, on the demo's own fixtures. The tests share the registry
// fixtures' store and run in order: the last one renames agents.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { changeSetFixtures } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';

const ROUTES: FixtureRoute[] = [...changeSetFixtures, ...fixtures];
// lineOf is the line of the one group the list shows, over the list.
const lineOf = (g: string) => screen.getByRole('group', { name: `Group ${g}` });
// toastNow is the toast on the page. The list's footer count is a status too, so a toast is found in the toast host.
const toastNow = () => waitFor(() => {
  const t = document.querySelector<HTMLElement>('.toasts [role="status"]');
  if (!t) throw new Error('No toast yet.');
  return t;
});
// renameFrom presses Rename group on the line of group g, the one group the list shows.
async function renameFrom(user: UserEvent, g: string): Promise<void> {
  await user.click(await waitFor(() => within(lineOf(g)).getByRole('button', { name: 'Rename group' })));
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
    renderWithApp({ routes: [signedInAs('read'), ...ROUTES], hash: '#/operations?group=agents' });
    expect(await screen.findByRole('link', { name: 'agents.plan' })).toBeTruthy();
    expect(within(lineOf('agents')).queryByRole('button')).toBeNull();
  });

  it('offers no rename on a line with no group object', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/group', reply: () => ({ body: [] }) };
    renderWithApp({ routes: [none, ...ROUTES], hash: '#/operations?group=agents' });
    expect(await screen.findByRole('link', { name: 'agents.plan' })).toBeTruthy();
    expect(within(lineOf('agents')).getByText('No group object')).toBeTruthy();
    expect(within(lineOf('agents')).getAllByRole('button').map((b) => b.textContent)).toEqual(['Edit group']);
  });

  it('offers Rename group on each stored group, after Edit group, on its line', async () => {
    renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'agents.plan' });
    for (const g of ['support', 'search', 'agents']) {
      window.location.hash = `#/operations?group=${g}`;
      await waitFor(() => expect(within(lineOf(g)).getAllByRole('button').map((b) => b.textContent)).toEqual(['Edit group', 'Rename group']));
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
    await waitFor(() => lineOf('lookup'));

    await user.click(within(await toastNow()).getByRole('button', { name: /^Undo all/ }));
    const undo = await screen.findByRole('dialog', { name: /^Undo/ });
    await user.click(await within(undo).findByRole('button', { name: 'Undo 3 changes' }));

    await waitFor(() => expect(document.querySelector('.toasts')?.textContent).toContain('Undid 3 changes.'));
    await waitFor(() => expect(location.hash).toBe('#/operations?group=search'));
    await waitFor(() => lineOf('search'));
    expect(screen.getByRole('link', { name: 'search.embed' })).toBeTruthy();
    // Neither name was left in the search field as a term the filter refused.
    expect((screen.getByRole('textbox', { name: 'Search operations' }) as HTMLInputElement).value).toBe('');
    expect(screen.queryByRole('heading', { level: 2, name: 'lookup' })).toBeNull();
  });

  it('keeps the search when the address follows the renamed group', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations?group=support&q=support' });
    await renameFrom(user, 'support');
    const drawer = await screen.findByRole('dialog', { name: /Rename · group support/ });
    const field = within(drawer).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'help');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(drawer).findByRole('button', { name: /^Apply \d+ changes$/ }));

    expect((await toastNow()).textContent).toContain('Renamed the group support to help.');
    await waitFor(() => lineOf('help'));
    expect(screen.getByRole('link', { name: 'support.reply' })).toBeTruthy();
    expect(location.hash).toBe('#/operations?group=help&q=support');
    // The new name is the filter's chip, and the search field holds the search alone.
    expect(screen.getByRole('button', { name: 'Remove filter: Group is help' })).toBeTruthy();
    expect((screen.getByRole('textbox', { name: 'Search operations' }) as HTMLInputElement).value).toBe('support');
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
    const done = await toastNow();
    expect(done.textContent).toContain('Renamed the group agents to planning.');
    expect(within(done).getByText('planning').className).toContain('mono');
    expect(within(done).getByRole('button', { name: /^Undo all/ })).toBeTruthy();
    // The filter follows the new name and keeps the rest, so the group stays on screen.
    await waitFor(() => expect(location.hash).toBe('#/operations?group=planning&type=chat&q=plan'));
    await waitFor(() => lineOf('planning'));
    expect(screen.getByRole('link', { name: 'agents.plan' })).toBeTruthy();
    expect(screen.queryByRole('heading', { level: 2, name: 'agents' })).toBeNull();
  });

  it("takes the rename's toast away when a bulk action opens its drawer", async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations?group=help' });
    await renameFrom(user, 'help');
    const drawer = await screen.findByRole('dialog', { name: /Rename · group help/ });
    const field = within(drawer).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'helpdesk');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(drawer).findByRole('button', { name: /^Apply \d+ changes$/ }));
    expect((await toastNow()).textContent).toContain('Renamed the group help to helpdesk.');
    await waitFor(() => lineOf('helpdesk'));
    await user.click(screen.getByRole('checkbox', { name: 'Select support.reply' }));
    await user.click(within(screen.getByRole('group', { name: 'Selected operations' })).getByRole('button', { name: 'Move to group' }));
    await screen.findByRole('dialog', { name: 'Move to group · support.reply' });
    expect(document.querySelector('.toasts [role="status"]')).toBeNull();
  });
});
