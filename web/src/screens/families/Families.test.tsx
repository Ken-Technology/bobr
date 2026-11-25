// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { findScreen, navEntries } from '../../shell/screens';
import { renderWithApp } from '../../test/render';
import {
  familyData, familyRoutes, MANUAL_TEXT, MEASURED_TEXT, MOVED_TEXT, OTHER_TEXT, PRICE_TEXT, REVERTED_TEXT, WAITING_TEXT,
} from './fixtures';

// signedInAs answers /admin/v1/me with a person of role; put it first in routes.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const error = (method: string, path: string, status: number, code: string, message: string): FixtureRoute => ({
  method, path, reply: () => ({ status, body: { error: { code, message } } }),
});

// rowOf is the list row of the family name.
const rowOf = (name: string) => screen.getByRole('link', { name }).closest('.fm-tr') as HTMLElement;
const panelOf = (title: string) => screen.getByRole('complementary', { name: title });
const gets = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'GET' && c.path === path).length;
const messages = (el: ParentNode) => [...el.querySelectorAll('pre.fm-msg')].map((p) => p.textContent);

describe('families', () => {
  it('highlights Catalog and adds no sidebar entry', () => {
    expect(findScreen('families')?.nav).toBe('catalog');
    expect(navEntries.some((e) => e.path === 'families')).toBe(false);
  });

  it('lists each family with its current model, follow and next step', async () => {
    const { calls } = renderWithApp({ routes: familyRoutes(), hash: '#/families' });
    expect(await screen.findByText('Waiting: acme/swift-4 lacks tools, which swift-3 has')).toBeTruthy();
    const swift = rowOf('swift');
    expect(within(swift).getByRole('link', { name: 'acme/swift' }).getAttribute('href')).toBe('#/catalog?family=acme%2Fswift');
    expect(within(swift).getByRole('link', { name: 'swift-3' }).getAttribute('href')).toBe('#/models/swift-3');
    const sw = within(swift).getByRole('group', { name: 'Follow swift' });
    expect(within(sw).getByRole('button', { name: 'Latest' }).getAttribute('aria-pressed')).toBe('true');
    expect(within(swift).getByText('Waiting: acme/swift-4 lacks tools, which swift-3 has')).toBeTruthy();
    expect(within(swift).queryByText('Locked')).toBeNull();
    const locked = rowOf('locked-swift');
    expect(within(locked).getByText('Locked')).toBeTruthy();
    expect(await within(locked).findByText('Newest served: acme/swift-3')).toBeTruthy();
    expect(gets(calls, '/admin/v1/families/swift/status')).toBe(1);
    expect(gets(calls, '/admin/v1/families/locked-swift/status')).toBe(1);
  });

  it("shows a row's status error in that row only", async () => {
    const down = error('GET', '/admin/v1/families/locked-swift/status', 503, 'unavailable', 'the catalog is not reachable');
    renderWithApp({ routes: [down, ...familyRoutes()], hash: '#/families' });
    expect(await screen.findByTitle('the catalog is not reachable')).toBeTruthy();
    expect(within(rowOf('locked-swift')).getByTitle('the catalog is not reachable').textContent).toBe('-');
    expect(within(rowOf('swift')).getByText('Waiting: acme/swift-4 lacks tools, which swift-3 has')).toBeTruthy();
  });

  it('says how to create a family when there is none', async () => {
    renderWithApp({ routes: familyRoutes({ ...familyData(), objects: [] }), hash: '#/families' });
    expect(await screen.findByText('No families yet.')).toBeTruthy();
    expect(screen.getByText(/^bobr set family <name> --spec/).className).toContain('mono');
  });

  it('turns following off with a reason', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes(familyData(), writes)], hash: '#/families' });
    const sw = await screen.findByRole('group', { name: 'Follow swift' });
    await user.click(within(sw).getByRole('button', { name: 'Off' }));
    const panel = panelOf('Stop following for swift');
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(within(panel).getByText('Say why you make this change.')).toBeTruthy();
    expect(writes).toHaveLength(0);

    await user.type(within(panel).getByLabelText('Reason'), 'hold swift while the refund eval is fixed');
    const lists = gets(calls, '/admin/v1/objects/family');
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'Stop following for swift' })).toBeNull());
    expect(writes).toHaveLength(1);
    expect(writes[0].method).toBe('PUT');
    expect(writes[0].path).toBe('/admin/v1/objects/family/swift');
    expect(JSON.parse(writes[0].body!)).toEqual({
      spec: { catalog_family: 'acme/swift', current: 'swift-3', follow: 'off' }, expected_version: 4,
    });
    expect(writes[0].headers['X-Bobr-Reason']).toBe('hold swift while the refund eval is fixed');
    await waitFor(() => expect(gets(calls, '/admin/v1/objects/family')).toBe(lists + 1));
    const after = await screen.findByRole('group', { name: 'Follow swift' });
    await waitFor(() => expect(within(after).getByRole('button', { name: 'Off' }).getAttribute('aria-pressed')).toBe('true'));
  });

  it('shows the conflict message', async () => {
    const conflict = error('PUT', '/admin/v1/objects/family/swift', 409, 'conflict', 'family swift is at version 5, not 4');
    const { user } = renderWithApp({ routes: [conflict, ...familyRoutes()], hash: '#/families' });
    const sw = await screen.findByRole('group', { name: 'Follow swift' });
    await user.click(within(sw).getByRole('button', { name: 'Off' }));
    const panel = panelOf('Stop following for swift');
    await user.type(within(panel).getByLabelText('Reason'), 'pause swift');
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(await within(panel).findByText('This family changed since you opened it. Close this and open it again to see the new version.')).toBeTruthy();
    expect(panelOf('Stop following for swift')).toBeTruthy();
  });

  it('says when the family already does this', async () => {
    const same: FixtureRoute = {
      method: 'PUT', path: '/admin/v1/objects/family/swift',
      reply: () => ({ body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' } } }),
    };
    const { user } = renderWithApp({ routes: [same, ...familyRoutes()], hash: '#/families' });
    const sw = await screen.findByRole('group', { name: 'Follow swift' });
    await user.click(within(sw).getByRole('button', { name: 'Off' }));
    const panel = panelOf('Stop following for swift');
    await user.type(within(panel).getByLabelText('Reason'), 'pause swift');
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(await within(panel).findByText('Nothing to change: the family already does this.')).toBeTruthy();
  });

  it("gives a locked family's controls to an admin only", async () => {
    renderWithApp({ routes: [signedInAs('change'), ...familyRoutes()], hash: '#/families' });
    expect(await screen.findByRole('group', { name: 'Follow swift' })).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Follow locked-swift' })).toBeNull();
    expect(within(rowOf('locked-swift')).getByText('off')).toBeTruthy();
    cleanup();

    renderWithApp({ routes: [signedInAs('change'), ...familyRoutes()], hash: '#/families/locked-swift' });
    expect(await screen.findByText('Locked: only an admin changes, moves or reverts it.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Move' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Follow locked-swift' })).toBeNull();
    cleanup();

    renderWithApp({ routes: [signedInAs('admin'), ...familyRoutes()], hash: '#/families' });
    expect(await screen.findByRole('group', { name: 'Follow locked-swift' })).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Follow swift' })).toBeTruthy();
    cleanup();

    renderWithApp({ routes: [signedInAs('admin'), ...familyRoutes()], hash: '#/families/locked-swift' });
    expect(await screen.findByRole('button', { name: 'Move' })).toBeTruthy();
    expect(await screen.findByText('No moves yet.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Revert' })).toBeNull();
  });

  it('shows no controls to a read user', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...familyRoutes()], hash: '#/families' });
    expect(await screen.findByText('Waiting: acme/swift-4 lacks tools, which swift-3 has')).toBeTruthy();
    expect(within(rowOf('swift')).getByText('latest')).toBeTruthy();
    expect(screen.queryByRole('group', { name: /^Follow / })).toBeNull();
    cleanup();

    renderWithApp({ routes: [signedInAs('read'), ...familyRoutes()], hash: '#/families/swift' });
    expect(await screen.findByText('Moved by a person')).toBeTruthy();
    expect(screen.getByText('latest')).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Follow swift' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Move' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Revert' })).toBeNull();
  });

  it('lists every move with its message', async () => {
    renderWithApp({ routes: familyRoutes(), hash: '#/families/swift' });
    expect(await screen.findByText('Moved by a person')).toBeTruthy();
    await waitFor(() => expect(messages(document)).toHaveLength(5));

    const [three, two] = [...document.querySelectorAll<HTMLElement>('.fm-move')];
    expect(document.querySelectorAll('.fm-move')).toHaveLength(2);
    expect(within(three).getByText('swift-2 -> swift-3')).toBeTruthy();
    expect(within(three).getByRole('link', { name: 'acme/swift-3' }).getAttribute('href')).toBe('#/catalog/acme/swift-3');
    expect(within(three).getByText('Moved by a person')).toBeTruthy();
    expect(within(three).getByText('moved')).toBeTruthy();
    expect(within(three).getByText('Predicted: +$0.0192 a month')).toBeTruthy();
    expect(within(three).getByText('Measured: +$0.0210 a month')).toBeTruthy();
    expect(within(three).getByText('Evals: none started')).toBeTruthy();
    expect(messages(three)).toEqual([MEASURED_TEXT, MANUAL_TEXT]);

    expect(within(two).getByText('Moved by the catalog')).toBeTruthy();
    expect(within(two).getByText('reverted')).toBeTruthy();
    expect(within(two).getByText('Measured: 7 days after the move')).toBeTruthy();
    expect(messages(two)).toEqual([REVERTED_TEXT, MOVED_TEXT]);
    expect(messages(two)[1]).toContain('Eval: support.reply has no test set.');

    const before = screen.getByRole('heading', { name: 'Before any move' }).closest('.card') as HTMLElement;
    expect(messages(before)).toEqual([WAITING_TEXT]);
    expect(document.body.textContent).not.toContain(PRICE_TEXT);
    expect(document.body.textContent).not.toContain(OTHER_TEXT);
  });

  it('loads more messages', async () => {
    const data = familyData();
    const pages: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/notices',
      reply: (req) => req.query.get('cursor') === '103'
        ? { body: { notices: data.notices.filter((n) => n.id < 103), next_cursor: '' } }
        : { body: { notices: data.notices.filter((n) => n.id >= 103), next_cursor: '103' } },
    };
    const { calls, user } = renderWithApp({ routes: [pages, ...familyRoutes(data)], hash: '#/families/swift' });
    await user.click(await screen.findByRole('button', { name: 'Load more messages' }));
    expect(await screen.findByRole('heading', { name: 'Before any move' })).toBeTruthy();
    const asked = calls.filter((c) => c.path === '/admin/v1/notices');
    expect(asked.map((c) => [c.query.get('limit'), c.query.get('cursor')])).toEqual([['100', null], ['100', '103']]);
    expect(messages(document)).toContain(WAITING_TEXT);
    expect(screen.queryByRole('button', { name: 'Load more messages' })).toBeNull();
  });

  it('reverts with a reason', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes(familyData(), writes)], hash: '#/families/swift' });
    await user.click(await screen.findByRole('button', { name: 'Revert' }));
    const panel = panelOf('Revert the last move of swift');
    expect(within(panel).getByText('swift goes back from swift-3 to swift-2.')).toBeTruthy();
    await user.click(within(panel).getByRole('button', { name: 'Revert' }));
    expect(within(panel).getByText('Say why you make this change.')).toBeTruthy();
    expect(writes).toHaveLength(0);

    await user.type(within(panel).getByLabelText('Reason'), 'swift-3 answers refunds worse');
    const moves = gets(calls, '/admin/v1/families/swift/moves');
    await user.click(within(panel).getByRole('button', { name: 'Revert' }));
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'Revert the last move of swift' })).toBeNull());
    expect(writes).toHaveLength(1);
    expect([writes[0].method, writes[0].path, writes[0].body]).toEqual(['POST', '/admin/v1/families/swift/revert', undefined]);
    expect(writes[0].headers['X-Bobr-Reason']).toBe('swift-3 answers refunds worse');
    await waitFor(() => expect(gets(calls, '/admin/v1/families/swift/moves')).toBe(moves + 1));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Revert' })).toBeNull());
  });

  it('moves by hand', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), ...familyRoutes(familyData(), writes)], hash: '#/families/swift' });
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const panel = panelOf('Move swift');
    await user.type(within(panel).getByLabelText('Reason'), 'try swift-3 again');
    await user.click(within(panel).getByRole('button', { name: 'Move' }));
    expect(within(panel).getByText('Name the model to move to.')).toBeTruthy();
    expect(writes).toHaveLength(0);

    await user.type(within(panel).getByLabelText('To'), 'swift-3');
    await user.type(within(panel).getByLabelText('On behalf of'), 'TICKET-12');
    await user.click(within(panel).getByRole('button', { name: 'Move' }));
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'Move swift' })).toBeNull());
    expect(writes).toHaveLength(1);
    expect([writes[0].method, writes[0].path]).toEqual(['POST', '/admin/v1/families/swift/move']);
    expect(JSON.parse(writes[0].body!)).toEqual({ to: 'swift-3' });
    expect(writes[0].headers['X-Bobr-Reason']).toBe('try swift-3 again');
    expect(writes[0].headers['X-Bobr-On-Behalf-Of']).toBe('TICKET-12');
  });

  it("shows the server's answer while moves are not built", async () => {
    const stub = error('POST', '/admin/v1/families/swift/move', 404, 'not_found', 'POST /admin/v1/families/{name}/move is not built yet');
    const { user } = renderWithApp({ routes: [stub, ...familyRoutes()], hash: '#/families/swift' });
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const panel = panelOf('Move swift');
    await user.type(within(panel).getByLabelText('To'), 'acme/swift-3');
    await user.type(within(panel).getByLabelText('Reason'), 'try swift-3 again');
    await user.click(within(panel).getByRole('button', { name: 'Move' }));
    expect(await within(panel).findByText('POST /admin/v1/families/{name}/move is not built yet')).toBeTruthy();
    expect(panelOf('Move swift')).toBeTruthy();
  });

  it("shows the server's refusal of a revert", async () => {
    const refused = error('POST', '/admin/v1/families/swift/revert', 403, 'forbidden', 'reverting a locked family needs the admin role');
    const { user } = renderWithApp({ routes: [refused, ...familyRoutes()], hash: '#/families/swift' });
    await user.click(await screen.findByRole('button', { name: 'Revert' }));
    const panel = panelOf('Revert the last move of swift');
    await user.type(within(panel).getByLabelText('Reason'), 'go back');
    await user.click(within(panel).getByRole('button', { name: 'Revert' }));
    expect(await within(panel).findByText('reverting a locked family needs the admin role')).toBeTruthy();
  });

  it("an unknown family shows the server's message", async () => {
    renderWithApp({ routes: familyRoutes(), hash: '#/families/nope' });
    expect(await screen.findByText('family nope does not exist')).toBeTruthy();
  });

  it('shows a waiting member and the skipped ones on the family page', async () => {
    const data = familyData();
    data.statuses.swift.skipped = ['acme/swift-2b'];
    renderWithApp({ routes: familyRoutes(data), hash: '#/families/swift' });
    expect(await screen.findByText('acme/swift-4 lacks tools, which swift-3 has')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'acme/swift-4' }).getAttribute('href')).toBe('#/catalog/acme/swift-4');
    expect(screen.getByRole('link', { name: 'acme/swift-2b' }).getAttribute('href')).toBe('#/catalog/acme/swift-2b');
    expect(screen.getByText('The catalog never moves back to these by itself.')).toBeTruthy();
  });
});
