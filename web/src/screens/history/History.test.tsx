// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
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

// REVERT answers change 150's revert: the dry run and the write each say the revert writes the input price back.
// before is the object as it is now; later passes an object changed after change 150.
const REVERT_LINE = 'Raised the input price to $0.25 (was $0.20).';
function revertRoute(o: { now?: unknown; same?: boolean } = {}): FixtureRoute {
  return {
    method: 'POST',
    path: '/admin/v1/changes/150/revert',
    reply: (req) => {
      const object = { kind: 'model', name: 'small-1', version: 6, spec: { price: { input: 0.2 } } };
      if (o.same) return { body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object } };
      const dry = req.query.get('dry_run') === 'true';
      return { body: { object, change: change(dry ? 0 : 151, 'model', 'small-1', o.now ?? { price: { input: 0.25 } }, { price: { input: 0.2 } }, { version: 6, revert_of: 150 }) } };
    },
  };
}
const reverts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/changes/150/revert');

// entry is the row of the set or change whose title is title.
const entry = (title: string) => screen.getByText(title).closest('.chg') as HTMLElement;

describe('Settings > History', () => {
  it('is the last page under Project in the Settings menu, and lists each change set once from collapse=sets', async () => {
    const { calls } = await renderSettled({ routes: routes(), hash: '#/history' });
    const tabs = within(screen.getByRole('navigation', { name: 'Settings' })).getByRole('group', { name: 'Project' });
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
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Undid 2 changes. One entry in history.')).toBeTruthy();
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
    const none = screen.getByText('No change set 99').closest('.empty') as HTMLElement;
    expect(none.querySelector('.empty-i svg')).not.toBeNull();
    expect(within(none).getByText('The link may be old, or the set may belong to another project.')).toBeTruthy();
    expect(within(none).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([['All changes', '#/history', 'btn pri']]);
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

  it('reverts a change made alone after reading what the revert writes, then reads the list again', async () => {
    const { calls, user } = await renderSettled({ routes: [revertRoute(), ...routes()], hash: '#/history' });
    await user.click(within(entry(REVERT_LINE)).getByRole('button', { name: 'Revert' }));
    const dialog = await screen.findByRole('dialog', { name: 'Revert · model small-1' });
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('Lowered the input price to $0.20 (was $0.25).')).toBeTruthy();
    expect(within(dialog).getByText(/goes back to how it was before this change\.$/).textContent)
      .toBe('The model small-1 goes back to how it was before this change.');
    expect(within(dialog).queryByText(/changed again after this change/)).toBeNull();
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'too early');
    await user.click(within(dialog).getByRole('button', { name: 'Revert' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Reverted the change to the model small-1.')).toBeTruthy();
    expect(reverts(calls).map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    expect(reverts(calls)[1].headers['X-Bobr-Reason']).toBe('too early');
    await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/changes')).toHaveLength(2));
  });

  it('says when the object changed again after the change, and when there is nothing to revert', async () => {
    const { user } = await renderSettled({ routes: [revertRoute({ now: { price: { input: 0.3 } } }), ...routes()], hash: '#/history' });
    await user.click(within(entry(REVERT_LINE)).getByRole('button', { name: 'Revert' }));
    const dialog = await screen.findByRole('dialog', { name: 'Revert · model small-1' });
    expect(await within(dialog).findByText(/changed again after this change/)).toBeTruthy();
    expect(within(dialog).getByText(/changed again after this change/).textContent)
      .toBe('The model small-1 changed again after this change: reverting also undoes those later changes.');
    cleanup();
    const again = await renderSettled({ routes: [revertRoute({ same: true }), ...routes()], hash: '#/history' });
    await again.user.click(within(entry(REVERT_LINE)).getByRole('button', { name: 'Revert' }));
    const none = await screen.findByRole('dialog', { name: 'Revert · model small-1' });
    expect((await within(none).findByText(/^Nothing to revert/)).textContent)
      .toBe('Nothing to revert: the model small-1 is already as it was before this change.');
    expect(within(none).queryByRole('button', { name: 'Revert' })).toBeNull();
  });

  it('offers no Revert to a reader, nor for a change bobr never reverts', async () => {
    const key = change(160, 'key', 'ci-key', null, { role: 'read' });
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { ...PAGE, changes: [...PAGE.changes, key] } }) };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history' });
    expect(within(entry(REVERT_LINE)).getByRole('button', { name: 'Revert' })).toBeTruthy();
    expect(within(screen.getByText('ci-key').closest('.chg') as HTMLElement).queryByRole('button', { name: 'Revert' })).toBeNull();
    cleanup();
    await renderSettled({ routes: [signedInAs('read'), ...routes()], hash: '#/history' });
    expect(within(entry(REVERT_LINE)).queryByRole('button', { name: 'Revert' })).toBeNull();
    // No empty button slot either: on a phone it is a row of its own under the entry, and adds a gap.
    expect(entry(REVERT_LINE).querySelector('.rg-chg-acts')).toBeNull();
  });

  it('says on whose behalf and which version in words, with no pill', async () => {
    const page: FixtureRoute = {
      method: 'GET', path: '/admin/v1/changes',
      reply: () => ({ body: { ...PAGE, changes: PAGE.changes.map((c) => (c.id === 150 ? { ...c, on_behalf_of: 'TASK-7' } : c)) } }),
    };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history' });
    const meta = entry(REVERT_LINE).querySelector('.meta') as HTMLElement;
    expect(within(meta).getByText('bo@example.com on behalf of TASK-7')).toBeTruthy();
    expect(within(meta).getByText('version 5')).toBeTruthy();
    expect(meta.querySelector('.pill')).toBeNull();
  });

  it('says reverting a change that created its object deletes it, and shows a refusal as the server words it', async () => {
    const made = change(170, 'model', 'tiny-1', null, { price: { input: 0.1 } });
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { ...PAGE, changes: [made, ...PAGE.changes] } }) };
    const undo: FixtureRoute = {
      method: 'POST', path: '/admin/v1/changes/170/revert',
      reply: () => ({ body: { object: { kind: 'model', name: 'tiny-1', version: 2, deleted: true }, change: change(0, 'model', 'tiny-1', { price: { input: 0.1 } }, null) } }),
    };
    const { user } = await renderSettled({ routes: [undo, page, ...routes()], hash: '#/history' });
    await user.click(within(screen.getByText('tiny-1').closest('.chg') as HTMLElement).getByRole('button', { name: 'Revert' }));
    const dialog = await screen.findByRole('dialog', { name: 'Revert · model tiny-1' });
    expect((await within(dialog).findByText(/^This change created/)).textContent)
      .toBe('This change created the model tiny-1, so reverting it deletes the model.');
    expect(within(dialog).queryByText(/changed again after this change/)).toBeNull();
    cleanup();
    const refuse: FixtureRoute = {
      method: 'POST', path: '/admin/v1/changes/150/revert',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'model small-1 is at version 7, not 6' } } }),
    };
    const again = await renderSettled({ routes: [refuse, ...routes()], hash: '#/history' });
    await again.user.click(within(entry(REVERT_LINE)).getByRole('button', { name: 'Revert' }));
    const refused = await screen.findByRole('dialog', { name: 'Revert · model small-1' });
    expect((await within(refused).findByRole('alert')).textContent).toBe('model small-1 is at version 7, not 6');
    expect(within(refused).queryByRole('button', { name: 'Revert' })).toBeNull();
  });

  it('offers a change key Revert on the kinds it may write, and none on a kind that needs admin', async () => {
    const vendor = change(161, 'vendor', 'fake-a', { region: 'eu' }, { region: 'us' });
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { ...PAGE, changes: [...PAGE.changes, vendor] } }) };
    await renderSettled({ routes: [signedInAs('change'), page, ...routes()], hash: '#/history' });
    expect(within(entry(REVERT_LINE)).getByRole('button', { name: 'Revert' })).toBeTruthy();
    expect(within(screen.getByText('fake-a').closest('.chg') as HTMLElement).queryByRole('button', { name: 'Revert' })).toBeNull();
  });

  it('keeps a change set on Show changes and Undo, with no Revert', async () => {
    await renderSettled({ routes: routes(), hash: '#/history' });
    const set = entry('Move 2 operations to search');
    expect(within(set).getAllByRole('button').map((b) => b.textContent)).toEqual(['Show changes', 'Undo']);
  });

  it('shows a reader the sets with no Undo', async () => {
    await renderSettled({ routes: [signedInAs('read'), ...routes()], hash: '#/history' });
    expect(screen.getByText('Move 2 operations to search')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(screen.getAllByRole('button', { name: 'Show changes' })).toHaveLength(2);
  });

  it('reads every entry as who and when, then the note, then the change, under one line that says what the page is', async () => {
    await renderSettled({ routes: routes(), hash: '#/history' });
    const lede = screen.getByText('Every change to this project, newest first. Revert writes the old value back as a new change.');
    expect([lede.tagName, lede.className]).toEqual(['P', 'hs-lede']);
    expect(document.querySelector('.hs-bar')!.nextElementSibling).toBe(lede);
    const order = (el: HTMLElement) => [...(el.querySelector(':scope > div') as HTMLElement).children].map((c) => c.className);
    expect(order(entry(REVERT_LINE))).toEqual(['meta', 'why', 'hs-obj', 'what']);
    expect(order(entry('Move 2 operations to search'))).toEqual(['meta', 'why', 'what']);
  });

  it("draws a change's Revert as a quiet text button with its icon, and keeps Undo's ring", async () => {
    await renderSettled({ routes: routes(), hash: '#/history' });
    const revert = within(entry(REVERT_LINE)).getByRole('button', { name: 'Revert' });
    expect(revert.classList.contains('gh')).toBe(true);
    expect(revert.querySelector('svg')).toBeTruthy();
    expect(within(entry('Move 2 operations to search')).getByRole('button', { name: 'Undo' }).classList.contains('gh')).toBe(false);
  });

  it("links the catalog's name on its changes to Settings > Upstream changes, and leaves a person's as text", async () => {
    await renderSettled({ routes: routes(), hash: '#/history' });
    const catalog = within(entry('Edit 2 models')).getByRole('link', { name: 'catalog' });
    expect([catalog.getAttribute('href'), catalog.className]).toEqual(['#/upstream', 'link']);
    expect(within(entry('Move 2 operations to search')).queryByRole('link', { name: 'ana@example.com' })).toBeNull();
  });
});

// pageOf answers GET /admin/v1/changes with page, and the next page from the cursor when one is given.
function pageOf(first: object, next?: object): FixtureRoute {
  return { method: 'GET', path: '/admin/v1/changes', reply: (req) => ({ body: req.query.get('cursor') && next ? next : first }) };
}

describe('Settings > History: badges, names and blocks', () => {
  it("draws each actor's badge as a glyph in a ring, and a person as initials, named by its title", async () => {
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
      change(162, 'model', 'small-1', { price: { input: 0.2 } }, { price: { input: 0.3 } }, { actor: 'ops-agent', actor_kind: 'key' }),
      change(161, 'model', 'large-1', { price: { input: 1 } }, { price: { input: 2 } }, { actor: 'bo@example.com', created_at: '2026-12-15T09:00:00Z' }),
      change(160, 'model', 'embed-1', { price: { input: 0.1 } }, { price: { input: 0.2 } }, { actor: 'catalog', actor_kind: 'system', created_at: '2026-12-15T08:00:00Z' }),
    ], next_cursor: '' } }) };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history' });
    const badge = (name: string) => screen.getByRole('link', { name }).closest('.chg')!.querySelector('.avatar') as HTMLElement;
    expect(['small-1', 'large-1', 'embed-1'].map((n) => [badge(n).className, badge(n).title, badge(n).textContent])).toEqual([
      ['avatar who', 'An agent or a script, with an API key', ''],
      ['avatar who ini', 'A person', 'BO'],
      ['avatar who', 'Written by bobr itself', ''],
    ]);
    expect(badge('small-1').querySelector('svg')).toBeTruthy();
    expect(badge('embed-1').querySelector('svg')).toBeTruthy();
    expect(badge('large-1').querySelector('svg')).toBeNull();
  });

  it("lets an object's name break only at its parts", async () => {
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
      change(171, 'operation', 'tenant-a.support.classify', { model: 'small-1' }, { model: 'large-1' }),
    ], next_cursor: '' } }) };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history' });
    const name = screen.getByRole('link', { name: 'tenant-a.support.classify' });
    expect(name.innerHTML).toBe('tenant-<wbr>a.<wbr>support.<wbr>classify');
  });

  it('links a vendor or a model a change sentence names, as its header does', async () => {
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
      change(170, 'operation', 'support.reply', { model: 'small-1' }, { model: 'large-1' }),
    ], next_cursor: '' } }) };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history' });
    const row = screen.getByRole('link', { name: 'support.reply' }).closest('.chg') as HTMLElement;
    expect(within(row).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
    expect(within(row).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
  });

  it('draws changes made alone by one actor, on one behalf, with one note, in one minute as one block', async () => {
    const by = { actor: 'ops-agent', actor_kind: 'key', on_behalf_of: 'TASK-7', reason: 'weekly review' } as const;
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
      change(182, 'model', 'small-1', { price: { input: 0.2 } }, { price: { input: 0.3 } }, { ...by, created_at: '2026-12-15T10:00:40Z' }),
      change(181, 'model', 'large-1', { price: { input: 1 } }, { price: { input: 2 } }, { ...by, created_at: '2026-12-15T10:00:05Z' }),
      change(180, 'model', 'embed-1', { price: { input: 0.1 } }, { price: { input: 0.2 } }, { ...by, reason: 'other note', created_at: '2026-12-15T10:00:01Z' }),
    ], next_cursor: '' } }) };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history' });
    const blocks = document.querySelectorAll('.hs-block');
    expect(blocks).toHaveLength(1);
    const block = blocks[0] as HTMLElement;
    expect(block.querySelectorAll('.hs-sub')).toHaveLength(2);
    expect([...block.querySelectorAll('.why')].map((w) => w.textContent)).toEqual(['Note: weekly review']);
    expect(block.querySelector(':scope > div > .meta')!.textContent).toContain('ops-agent on behalf of TASK-7');
    expect(block.querySelector(':scope > div > .meta')!.textContent).toContain('2 changes');
    expect(within(block).getAllByRole('button', { name: 'Revert' })).toHaveLength(2);
    expect(within(block).queryByText(/^version/)).toBeNull();
    // Another note starts an entry of its own.
    const own = screen.getByRole('link', { name: 'embed-1' }).closest('.chg') as HTMLElement;
    expect(own.classList.contains('hs-block')).toBe(false);
    expect(within(own).getByText('other note')).toBeTruthy();
  });

  it('starts a new entry on another behalf, in another minute, or after a change set between', async () => {
    const by = { actor: 'ops-agent', actor_kind: 'key', on_behalf_of: 'TASK-7', reason: 'weekly review' } as const;
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
      change(195, 'model', 'small-1', { price: { input: 0.2 } }, { price: { input: 0.3 } }, { ...by, created_at: '2026-12-15T10:05:10Z' }),
      change(194, 'model', 'large-1', { price: { input: 1 } }, { price: { input: 2 } }, { ...by, on_behalf_of: 'TASK-8', created_at: '2026-12-15T10:05:05Z' }),
      change(193, 'model', 'embed-1', { price: { input: 0.1 } }, { price: { input: 0.2 } }, { ...by, on_behalf_of: 'TASK-8', created_at: '2026-12-15T10:04:59Z' }),
      MOVED[0],
      // Would join embed-1 but for the set between them.
      change(191, 'model', 'mid-1', { price: { input: 0.5 } }, { price: { input: 0.6 } }, { ...by, on_behalf_of: 'TASK-8', created_at: '2026-12-15T10:04:58Z' }),
    ], next_cursor: '', change_sets: [MOVE] } }) };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history' });
    expect(document.querySelectorAll('.hs-block')).toHaveLength(0);
    for (const n of ['small-1', 'large-1', 'embed-1', 'mid-1']) {
      const row = screen.getByRole('link', { name: n }).closest('.chg') as HTMLElement;
      expect(within(row).getByText(/^version/)).toBeTruthy();
      expect(within(row).getByRole('button', { name: 'Revert' })).toBeTruthy();
    }
    const set = screen.getByText(MOVE.title).closest('.chg') as HTMLElement;
    expect(within(set).getByRole('button', { name: 'Show changes' })).toBeTruthy();
    expect(within(set).queryByRole('button', { name: 'Revert' })).toBeNull();
  });

  it('keeps Revert on a change that created its object, inside a block', async () => {
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
      change(186, 'model', 'tiny-1', { price: { input: 0.1 } }, { price: { input: 0.2 } }),
      change(185, 'model', 'tiny-1', null, { price: { input: 0.1 } }),
    ], next_cursor: '' } }) };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history' });
    const block = document.querySelector('.hs-block') as HTMLElement;
    expect(block.querySelectorAll('.hs-sub')).toHaveLength(2);
    expect(within(block).getAllByRole('button', { name: 'Revert' })).toHaveLength(2);
  });
});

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

  // emptyState is the list's empty state by its title: its sentence, and its one button.
  const emptyState = (title: string) => {
    const box = screen.getByText(title).closest<HTMLElement>('.empty')!;
    const buttons = box.querySelectorAll<HTMLElement>('.btn');
    expect(buttons).toHaveLength(1);
    return { box, says: box.querySelector('.empty-b')?.textContent, button: buttons[0] };
  };

  it('says when there is nothing to list, and leads to where a change is made', async () => {
    await renderSettled({ routes: [pageOf({ changes: [], next_cursor: '', change_sets: [] })], hash: '#/history' });
    const { box, says, button } = emptyState('No changes yet');
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(says).toBe('A change to an operation, a model or any other object of this project lists here, with its revert.');
    expect(button.textContent).toBe('Open Operations');
    expect(button.getAttribute('href')).toBe('#/operations');
    expect(screen.queryByText('No changes yet.')).toBeNull(); // the plain line it was
  });

  it('says when bobr changed nothing by itself, and leads to the page that says what it changes', async () => {
    const people = { changes: [PAGE.changes[2]], next_cursor: '', change_sets: [] };
    await renderSettled({ routes: [pageOf(people)], hash: '#/history?actor=upstream' });
    const { box, says, button } = emptyState('bobr has changed nothing on its own yet');
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(says).toBe('What your rules let bobr apply by itself lists here, with its revert.');
    expect(button.textContent).toBe('Open Upstream changes');
    expect(button.getAttribute('href')).toBe('#/upstream');
  });

  it('says when bobr made none of the changes read so far, and loads more from there', async () => {
    // A full page of people's changes, with more after it: one change by bobr.
    const full = Array.from({ length: 50 }, (_, i) => change(400 - i, 'model', 'small-1', { price: { input: i } }, { price: { input: i + 1 } }, { actor: 'bo@example.com' }));
    const own = change(350, 'model', 'small-1', { price: { input: 0.5 } }, { price: { input: 0.75 } }, { actor: 'upstream', actor_kind: 'system' });
    const { user } = await renderSettled({
      routes: [pageOf({ changes: full, next_cursor: '351', change_sets: [] }, { changes: [own], next_cursor: '', change_sets: [] })], hash: '#/history?actor=upstream',
    });
    const { says, button } = emptyState('bobr made none of the newest 50 changes');
    expect(says).toBe('Older changes are not loaded yet.');
    expect(button.textContent).toBe('Load more');
    // The one Load more is the empty state's: the list's foot draws no second one.
    expect(screen.getAllByRole('button', { name: 'Load more' })).toHaveLength(1);
    await user.click(button);
    await waitFor(() => expect(document.querySelector('.hs-list .empty')).toBeNull());
    expect(document.querySelectorAll('.hs-list .chg')).toHaveLength(1);
  });

  it('says in the empty state that more changes did not load', async () => {
    const full = Array.from({ length: 50 }, (_, i) => change(400 - i, 'model', 'small-1', { price: { input: i } }, { price: { input: i + 1 } }, { actor: 'bo@example.com' }));
    let asked = 0;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/changes',
      reply: () => (asked++ === 0 ? { body: { changes: full, next_cursor: '351', change_sets: [] } } : { status: 500, body: { error: { code: 'internal', message: 'down' } } }),
    };
    const { user } = await renderSettled({ routes: [flaky], hash: '#/history?actor=upstream' });
    await user.click(emptyState('bobr made none of the newest 50 changes').button);
    expect((await screen.findByRole('alert')).textContent).toBe('Could not load more changes.');
    expect(emptyState('bobr made none of the newest 50 changes').button.textContent).toBe('Load more');
  });
});
