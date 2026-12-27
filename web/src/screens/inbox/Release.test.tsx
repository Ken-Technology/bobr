// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { reviewRoutes } from '../review/fixtures';
import { heldItem, inboxItems, inboxRoutes } from './fixtures';
import { openHref, openLabel } from './links';
import { byTitle, drawn, findTitle, queryTitle } from './testTitle';

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
const HELD = 'The demo source has written nothing since 2026-11-24 because 2 problems hold it: 1 about the size of the run and ' +
  '1 about prices out of range or moved more than 3x.';
const RUN = 'Its run 7 would have changed 1 offer, and it left out 2 of the models and offers its last good run had.';
const RELEASE = 'Release runs it once without its guards, writes what it reads then, and accepts all 2 open guard items of this source.';
const rowOf = (title: string) => byTitle(title).closest('tr') as HTMLElement;
const acts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/inbox/act');
const routes = () => inboxRoutes([...inboxItems(new Date()), heldItem(new Date())]);

describe('a held catalog source', () => {
  it('opens the review queue at its guard items', () => {
    const held = heldItem(new Date());
    expect(openHref(held)).toBe('#/review?source=demo');
    expect(openLabel(held)).toBe('See what is held');
  });

  it('says its lines under its title', async () => {
    renderWithApp({ hash: '#/inbox?kind=catalog_review', routes: [signedInAs('admin'), ...routes()] });
    await findTitle(HELD);
    const detail = rowOf(HELD).querySelectorAll('.ib-meta:not(.ib-touch)');
    expect(detail).toHaveLength(1);
    expect(within(rowOf(HELD)).getByText(drawn(`${RUN} ${RELEASE}`, 'ib-meta'))).toBeTruthy();
  });

  it('releases it after a dialog that says what the run writes', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox?kind=catalog_review', routes: [signedInAs('admin'), ...routes()] });
    await findTitle(HELD);
    const release = within(rowOf(HELD)).getByRole('button', { name: 'Release' });
    // The Inbox asks its rows for outlines: the item's first action is one too.
    expect(release.className).toBe('btn out sm');
    await user.click(release);
    const dialog = screen.getByRole('dialog', { name: 'Release the demo source' });
    expect(dialog.querySelector('.dlg-text')?.textContent).toBe(
      `${RUN}${RELEASE}If that run fails or is stopped, nothing is accepted and this item stays open.`);
    await user.type(within(dialog).getByRole('textbox', { name: 'Note (optional)' }), 'the new file is right');
    await user.click(within(dialog).getByRole('button', { name: 'Release' }));
    expect(await screen.findByText('Released the demo source. Its guard items are accepted, and any held price that could not be written is closed.')).toBeTruthy();
    expect(JSON.parse(acts(calls)[0].body!)).toEqual({ id: heldItem(new Date()).id, action: 'release_source' });
    expect(acts(calls)[0].headers['X-Bobr-Reason']).toBe('the new file is right');
    expect(queryTitle(HELD)).toBeNull();
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
  });

  it('shows a refusal in the dialog, which stays open', async () => {
    const refuse: FixtureRoute = {
      method: 'POST', path: '/admin/v1/inbox/act',
      reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'releasing catalog source demo needs the admin role in project acme' } } }),
    };
    const { user } = renderWithApp({ hash: '#/inbox?kind=catalog_review', routes: [signedInAs('admin'), refuse, ...routes()] });
    await findTitle(HELD);
    await user.click(within(rowOf(HELD)).getByRole('button', { name: 'Release' }));
    const dialog = screen.getByRole('dialog', { name: 'Release the demo source' });
    await user.click(within(dialog).getByRole('button', { name: 'Release' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('releasing catalog source demo needs the admin role in project acme');
    expect(byTitle(HELD)).toBeTruthy();
  });

  it.each(['change', 'read'] as const)('is not drawn for %s, who still gets Open', async (role) => {
    renderWithApp({ hash: '#/inbox?kind=catalog_review', routes: [signedInAs(role), ...routes()] });
    await findTitle(HELD);
    expect(within(rowOf(HELD)).queryByRole('button', { name: 'Release' })).toBeNull();
    expect(within(rowOf(HELD)).getByRole('link', { name: 'See what is held' }).getAttribute('href')).toBe('#/review?source=demo');
  });

  it("lists only that source's guard items in the review queue, with a way back to all", async () => {
    const { calls } = renderWithApp({ hash: '#/review?source=demo', routes: [signedInAs('admin'), ...reviewRoutes()] });
    expect(await screen.findByText((_, el) => el?.textContent === 'Showing only the guard items of source demo. Show all')).toBeTruthy();
    const list = calls.find((c) => c.path === '/admin/v1/catalog/review')!;
    expect(list.query.get('source')).toBe('demo');
    expect(document.querySelectorAll('.rv-list .rv-item')).toHaveLength(2);
    expect(screen.getByRole('link', { name: 'Show all' }).getAttribute('href')).toBe('#/review');
  });
});
