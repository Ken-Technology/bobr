// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { Change, ChangeSet } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';

const at = '2026-12-15T10:00:00Z';
const change = (id: number, kind: string, name: string, before: unknown, after: unknown, more: Partial<Change> = {}): Change => ({
  id, project: 'demo', kind, name, version: 5, before, after, reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: at, ...more,
}) as Change;

const MOVE: ChangeSet = { id: 12, project: 'demo', title: 'Move 2 operations to search', note: 'tidy groups', actor: 'ana@example.com', actor_kind: 'user', size: 2, created_at: at };
const BOT: ChangeSet = { id: 14, project: 'demo', title: 'Edit 2 models', note: '', actor: 'catalog', actor_kind: 'system', size: 2, created_at: at };
const MOVED = [
  change(202, 'operation', 'agents.plan', { group: 'agents' }, { group: 'search' }, { change_set: 12 }),
  change(201, 'operation', 'support.classify', { group: 'support' }, { group: 'search' }, { change_set: 12 }),
];
// The page GET /admin/v1/changes?collapse=sets answers: each set once, as its newest change.
const PAGE = {
  changes: [
    change(220, 'model', 'small-2', { price: { input: 0.4 } }, { price: { input: 0.5 } }, { change_set: 14, actor: 'catalog', actor_kind: 'system' }),
    MOVED[0],
    change(150, 'model', 'small-1', { price: { input: 0.2 } }, { price: { input: 0.25 } }, { actor: 'bo@example.com', reason: 'new price' }),
  ],
  next_cursor: '',
  change_sets: [BOT, MOVE],
};

const signedInAs = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

function routes(): FixtureRoute[] {
  return [
    { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: PAGE }) },
    {
      method: 'GET',
      path: /^\/admin\/v1\/change-sets\/(\d+)$/,
      reply: (_req, m) => (m![1] === '12'
        ? { body: { change_set: MOVE, changes: MOVED } }
        : { status: 404, body: { error: { code: 'not_found', message: `change set ${m![1]} does not exist` } } }),
    },
    {
      method: 'POST',
      path: '/admin/v1/change-sets/12/revert',
      reply: (req) => {
        const dry = req.query.get('dry_run') === 'true';
        return { body: {
          change_set: { ...MOVE, id: dry ? 0 : 15, title: 'Undo: Move 2 operations to search', revert_of: 12 },
          changes: MOVED.map((c, i) => ({ ...c, id: dry ? 0 : 301 + i, before: c.after, after: c.before, change_set: dry ? undefined : 15, revert_of: c.id })),
          unchanged: [], warnings: [],
        } };
      },
    },
  ];
}

// entry is the row of the set or change whose title is title.
const entry = (title: string) => screen.getByText(title).closest('.chg') as HTMLElement;

describe('Settings > History', () => {
  it('is the last Settings tab, and lists each change set once from collapse=sets', async () => {
    const { calls } = await renderSettled({ routes: routes(), hash: '#/history' });
    const tabs = screen.getByRole('navigation', { name: 'Settings' });
    expect(within(tabs).getAllByRole('link').at(-1)!.textContent).toBe('History');
    expect(within(tabs).getByRole('link', { name: 'History' }).getAttribute('aria-current')).toBe('page');
    const asked = calls.find((c) => c.path === '/admin/v1/changes')!;
    expect(asked.query.get('collapse')).toBe('sets');
    expect(asked.query.get('kind')).toBeNull();
    expect(asked.query.get('name')).toBeNull();
    expect(within(entry('Move 2 operations to search')).getByText('2 changes')).toBeTruthy();
    expect(within(entry('Move 2 operations to search')).getByText('tidy groups')).toBeTruthy();
    expect(within(entry('Edit 2 models')).getByText('catalog')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
    expect(screen.getByText('new price')).toBeTruthy();
    expect(screen.queryByText('agents.plan')).toBeNull(); // a set shows its title, not its objects, until it opens
  });

  it("opens a set to each object's change", async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/history' });
    await user.click(within(entry('Move 2 operations to search')).getByRole('button', { name: 'Show changes' }));
    const list = await screen.findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('agents.plan')).toBeTruthy();
    expect(within(list).getByText('support.classify')).toBeTruthy();
    expect(within(entry('Move 2 operations to search')).getByRole('button', { name: 'Hide changes' }).getAttribute('aria-expanded')).toBe('true');
  });

  it('undoes a set after reading what the undo puts back, then reads the list again', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/history' });
    await user.click(within(entry('Move 2 operations to search')).getByRole('button', { name: 'Undo' }));
    const dialog = await screen.findByRole('dialog', { name: 'Undo · Move 2 operations to search' });
    await within(dialog).findByRole('list', { name: 'What changes' });
    const lists = calls.filter((c) => c.path === '/admin/v1/changes').length;
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'wrong group');
    await user.click(within(dialog).getByRole('button', { name: 'Undo 2 changes' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const undos = calls.filter((c) => c.path === '/admin/v1/change-sets/12/revert');
    expect(undos.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    expect(undos[1].headers['X-Bobr-Reason']).toBe('wrong group');
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/changes').length).toBe(lists + 1));
  });

  it('opens one set from ?set=', async () => {
    await renderSettled({ routes: routes(), hash: '#/history?set=12' });
    expect(within(screen.getByRole('list', { name: 'What changes' })).getByText('support.classify')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Hide changes' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All changes' }).getAttribute('href')).toBe('#/history');
  });

  it('says when ?set= names no set', async () => {
    await renderSettled({ routes: routes(), hash: '#/history?set=99' });
    expect(screen.getByText('No change set 99.')).toBeTruthy();
  });

  it('keeps only what bobr changed by itself with ?actor=upstream', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/history?actor=upstream' });
    expect(screen.getByText('Edit 2 models')).toBeTruthy();
    expect(screen.queryByText('Move 2 operations to search')).toBeNull();
    expect(screen.queryByText('new price')).toBeNull();
    expect(screen.getByRole('button', { name: 'Made by bobr' }).getAttribute('aria-pressed')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'All changes' }));
    expect(location.hash).toBe('#/history');
  });

  it('shows a reader the sets with no Undo', async () => {
    await renderSettled({ routes: [signedInAs('read'), ...routes()], hash: '#/history' });
    expect(screen.getByText('Move 2 operations to search')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(screen.getAllByRole('button', { name: 'Show changes' })).toHaveLength(2);
  });
});

// pageOf answers GET /admin/v1/changes with page, and the next page from the cursor when one is given.
function pageOf(first: object, next?: object): FixtureRoute {
  return { method: 'GET', path: '/admin/v1/changes', reply: (req) => ({ body: req.query.get('cursor') && next ? next : first }) };
}

describe('Settings > History: the rest of what it says', () => {
  it('names the set an undo undoes, as a link to it', async () => {
    const UNDO: ChangeSet = { ...MOVE, id: 15, title: 'Undo: Move 2 operations to search', note: '', revert_of: 12 };
    const undone = change(302, 'operation', 'agents.plan', { group: 'search' }, { group: 'agents' }, { change_set: 15, revert_of: 202 });
    await renderSettled({ routes: [pageOf({ changes: [undone], next_cursor: '', change_sets: [UNDO] })], hash: '#/history' });
    const link = within(entry('Undo: Move 2 operations to search')).getByRole('link', { name: 'Undoes change set 12' });
    expect(link.getAttribute('href')).toBe('#/history?set=12');
  });

  it('offers no Undo for a set of key changes, which the server never undoes', async () => {
    const KEYS: ChangeSet = { ...MOVE, id: 16, title: 'Revoke 2 keys', note: '' };
    const revoked = change(310, 'key', 'ci-bot', {}, null, { change_set: 16 });
    const { calls } = await renderSettled({ routes: [pageOf({ changes: [revoked, PAGE.changes[1]], next_cursor: '', change_sets: [KEYS, MOVE] })], hash: '#/history' });
    expect(within(entry('Revoke 2 keys')).queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(within(entry('Revoke 2 keys')).getByRole('button', { name: 'Show changes' })).toBeTruthy();
    expect(within(entry('Move 2 operations to search')).getByRole('button', { name: 'Undo' })).toBeTruthy();
    expect(calls.some((c) => c.path.includes('/revert'))).toBe(false);
  });

  it('marks a set an undo undid, links the undo, and offers no Undo for it', async () => {
    const UNDO: ChangeSet = { ...MOVE, id: 15, title: 'Undo: Move 2 operations to search', note: '', revert_of: 12 };
    const undone = change(302, 'operation', 'agents.plan', { group: 'search' }, { group: 'agents' }, { change_set: 15, revert_of: 202 });
    await renderSettled({ routes: [pageOf({ changes: [undone, MOVED[0]], next_cursor: '', change_sets: [{ ...MOVE, undone_by: 15 }, UNDO] })], hash: '#/history' });
    const row = entry('Move 2 operations to search');
    expect(within(row).getByRole('link', { name: 'Undone by change set 15' }).getAttribute('href')).toBe('#/history?set=15');
    expect(within(row).queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(within(entry('Undo: Move 2 operations to search')).getByRole('button', { name: 'Undo' })).toBeTruthy();
  });

  it('offers no Undo for a set the server never undoes, whatever change the list shows of it', async () => {
    const RENAME: ChangeSet = { ...MOVE, id: 17, title: 'Rename key ci-bot to deploy-bot', note: '', no_undo: true };
    const budget = change(320, 'budget', 'ci-bot-month', { match: { caller: ['ci-bot'] } }, { match: { caller: ['deploy-bot'] } }, { change_set: 17 });
    await renderSettled({ routes: [pageOf({ changes: [budget], next_cursor: '', change_sets: [RENAME] })], hash: '#/history' });
    expect(within(entry('Rename key ci-bot to deploy-bot')).queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(within(entry('Rename key ci-bot to deploy-bot')).getByRole('button', { name: 'Show changes' })).toBeTruthy();
  });

  it('loads the next page with the cursor and adds it under the first', async () => {
    const older = change(90, 'model', 'large-1', { price: { input: 1 } }, { price: { input: 2 } }, { reason: 'older price' });
    const { calls, user } = await renderSettled({ routes: [pageOf({ ...PAGE, next_cursor: '150' }, { changes: [older], next_cursor: '', change_sets: [] })], hash: '#/history' });
    expect(screen.queryByText('older price')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await screen.findByText('older price')).toBeTruthy();
    expect(screen.getByText('new price')).toBeTruthy();
    const more = calls.filter((c) => c.path === '/admin/v1/changes').at(-1)!;
    expect(more.query.get('cursor')).toBe('150');
    expect(more.query.get('collapse')).toBe('sets');
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('says a save with no change to its settings in words', async () => {
    const same = change(160, 'model', 'small-1', { price: { input: 0.25 } }, { price: { input: 0.25 } }, { actor: 'bo@example.com' });
    await renderSettled({ routes: [pageOf({ changes: [same], next_cursor: '', change_sets: [] })], hash: '#/history' });
    expect(screen.getByText('Saved again with no change to its settings.')).toBeTruthy();
    expect(document.body.textContent).not.toMatch(/the spec/); // the old words named a spec
  });

  it('says when there is nothing to list', async () => {
    await renderSettled({ routes: [pageOf({ changes: [], next_cursor: '', change_sets: [] })], hash: '#/history' });
    expect(screen.getByText('No changes yet.')).toBeTruthy();
  });

  it('says when bobr changed nothing by itself, on the whole list or on the page read', async () => {
    const people = { changes: [PAGE.changes[2]], next_cursor: '', change_sets: [] };
    await renderSettled({ routes: [pageOf(people)], hash: '#/history?actor=upstream' });
    expect(screen.getByText('bobr has changed nothing on its own yet.')).toBeTruthy();
    cleanup();
    // A full page of people's changes, with more after it.
    const full = Array.from({ length: 50 }, (_, i) => change(400 - i, 'model', 'small-1', { price: { input: i } }, { price: { input: i + 1 } }, { actor: 'bo@example.com' }));
    await renderSettled({ routes: [pageOf({ changes: full, next_cursor: '351', change_sets: [] })], hash: '#/history?actor=upstream' });
    expect(screen.getByText('bobr made none of the newest 50 changes.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Load more' })).toBeTruthy();
  });
});
