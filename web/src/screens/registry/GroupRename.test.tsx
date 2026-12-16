// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Renaming a group from its card on the operations list, on the demo's own fixtures. The tests share the registry
// fixtures' store and run in order: the last one renames agents.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { changeSetFixtures } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';

const ROUTES: FixtureRoute[] = [...changeSetFixtures, ...fixtures];
const cardOf = (g: string) => screen.getByRole('heading', { level: 2, name: g }).closest('.card') as HTMLElement;
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

describe('operations: renaming a group', () => {
  it('offers no rename to a person who may not edit groups', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...ROUTES], hash: '#/operations' });
    expect(await screen.findByRole('link', { name: 'agents.plan' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^Rename group/ })).toBeNull();
  });

  it('offers no rename on a card with no group object', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/group', reply: () => ({ body: [] }) };
    renderWithApp({ routes: [none, ...ROUTES], hash: '#/operations' });
    expect(await screen.findByRole('link', { name: 'agents.plan' })).toBeTruthy();
    expect(within(cardOf('agents')).getByText('No group object')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^Rename group/ })).toBeNull();
  });

  it('offers rename on each stored group, after Edit group', async () => {
    renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'agents.plan' });
    for (const g of ['support', 'search', 'agents']) {
      const buttons = within(cardOf(g)).getAllByRole('button').map((b) => b.getAttribute('aria-label') ?? b.textContent);
      expect(buttons.slice(-2)).toEqual(['Edit group', `Rename group ${g}`]);
    }
  });

  it('renames a group and everything that names it, then says so with undo', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations?group=agents&type=chat&q=plan' });
    await user.click(await screen.findByRole('button', { name: 'Rename group agents' }));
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
