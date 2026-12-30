// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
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

// entry is the row of the set whose title is title, or of the change whose first sentence it is.
const entry = (title: string) => within(screen.getByRole('table', { name: 'Changes' })).getByText(title).closest('tr') as HTMLElement;
// rowOf is the row of the change made alone to the object of that name.
const rowOf = (name: string) => screen.getByRole('table', { name: 'Changes' }).querySelector<HTMLElement>(`tr.dtbl-row .hs-obj[title$=" ${name}"]`)!.closest('tr') as HTMLElement;
// peek is the panel beside the list, named by the open row.
const peek = (name: string | RegExp) => screen.findByRole('complementary', { name });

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

  it('is a list like the others: a toolbar, the table with a row a change under its day, and the count', async () => {
    await renderSettled({ routes: routes(), hash: '#/history' });
    const bar = screen.getByRole('toolbar', { name: 'History' });
    expect(within(bar).getByRole('group', { name: 'Whose changes' })).toBeTruthy();
    expect(within(bar).getByPlaceholderText('Search changes')).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Add filter' })).toBeTruthy();
    const table = screen.getByRole('table', { name: 'Changes' });
    expect([...table.querySelectorAll('thead th')].map((h) => h.textContent)).toEqual(['Action', 'Change', 'Object', 'Made by', 'Note', 'Time (UTC)', '']);
    expect([...table.querySelectorAll('tr.dtbl-band')].map((b) => b.textContent)).toEqual(['Dec 15']);
    expect(table.querySelectorAll('tr.dtbl-row')).toHaveLength(3);
    // Each row starts with what kind of change it is, and says its time under the day.
    expect(within(entry(REVERT_LINE)).getByRole('img', { name: 'Changed' })).toBeTruthy();
    expect(within(entry(REVERT_LINE)).getByText('10:00')).toBeTruthy();
    expect(within(table.closest('.lbody') as HTMLElement).getByText('3 changes')).toBeTruthy();
    // The old page's cards are gone, and so is its line of words over them.
    expect(document.querySelector('.chg, .hs-bar, .hs-lede')).toBeNull();
  });

  it('sets the model a row names in the text face, as a name is everywhere, and links none: the row is the link', async () => {
    const page = { ...PAGE, change_sets: [], changes: [change(230, 'operation', 'support.reply', { settings: { model: 'small-1' } }, { settings: { model: 'large-1' } })] };
    await renderSettled({ routes: [{ method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: page }) }, ...routes()], hash: '#/history' });
    const line = [...document.querySelectorAll<HTMLElement>('.hs-line')].find((l) => l.textContent === 'Changed the model to large-1 (was small-1).')!;
    expect([...line.querySelectorAll('.nm')].map((n) => n.textContent)).toEqual(['large-1', 'small-1']);
    expect(line.querySelector('.mono, code, a')).toBeNull();
  });

  it('on a phone the Filters button counts "Made by bobr", and Clear filters shows every change again', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = await renderSettled({ routes: routes(), hash: '#/history?actor=upstream' });
      await user.click(await screen.findByRole('button', { name: 'Filters, 1 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      expect(within(within(sheet).getByRole('group', { name: 'Whose changes' })).getByRole('button', { name: 'Made by bobr' }).getAttribute('aria-pressed')).toBe('true');
      await user.click(within(sheet).getByRole('button', { name: 'Clear filters' }));
      await waitFor(() => expect(location.hash).toBe('#/history'));
      expect(screen.getByRole('button', { name: 'Filters', hidden: true }).textContent).toBe('Filters');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("opens a set beside the list, to each object's change", async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/history' });
    await user.click(within(entry('Move 2 operations to search')).getByRole('link', { name: 'Move 2 operations to search' }));
    expect(location.hash).toBe('#/history?set=12');
    const panel = await peek('Move 2 operations to search');
    const list = await within(panel).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('agents.plan')).toBeTruthy();
    expect(within(list).getByText('support.classify')).toBeTruthy();
    expect(entry('Move 2 operations to search').getAttribute('aria-current')).toBe('true');
    const facts = within(panel).getByLabelText('About this change set');
    expect(facts.textContent).toBe('Made byANana@example.comWhenDec 15, 10:00:00 UTCChanges2 changesNotetidy groups');
    // The panel says the time once, in that row: its bar holds the set's place in the list and no second time.
    expect(panel.querySelector('.pk-meta')).toBeNull();
    expect(panel.querySelector('.pk-head')!.textContent).not.toMatch(/ago|Dec 15/);
    expect(within(panel).getByText('2 of 3')).toBeTruthy();
    await user.click(within(panel).getByRole('button', { name: 'Close' }));
    expect(location.hash).toBe('#/history');
    expect(screen.queryByRole('complementary', { name: 'Move 2 operations to search' })).toBeNull();
  });

  it('opens a change beside the list, with what it changed, its diff, and its neighbours', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/history' });
    await user.click(entry(REVERT_LINE).querySelector('a.dtbl-link') as HTMLElement);
    expect(location.hash).toBe('#/history?change=150');
    const panel = await peek('model small-1');
    expect(within(panel).getByLabelText('About this change').textContent)
      .toBe('Objectmodel small-1Made byBObo@example.comWhenDec 15, 10:00:00 UTCVersion5Notenew price');
    // The panel says the time once, in that row: its bar has no second time.
    expect(panel.querySelector('.pk-meta')).toBeNull();
    expect(panel.querySelector('.pk-head')!.textContent).not.toMatch(/ago|Dec 15/);
    expect(panel.textContent!.match(/Dec 15, 10:00/g)).toHaveLength(1);
    expect(within(within(panel).getByRole('list', { name: 'What changed' })).getByText(REVERT_LINE)).toBeTruthy();
    // One diff of the fields the change changed: the field's place, then its old value and its new one on one line,
    // and no Before and After apart.
    const fields = within(panel).getByRole('heading', { name: 'Changed fields' }).closest('section') as HTMLElement;
    expect(fields.querySelector('.cdiff')!.textContent).toBe('price › inputBefore: 0.2 → After: 0.25');
    expect(within(panel).queryByRole('heading', { name: /^(Before|After)$/ })).toBeNull();
    expect(within(panel).getByText('3 of 3')).toBeTruthy();
    expect((within(panel).getByRole('button', { name: 'Next' }) as HTMLButtonElement).disabled).toBe(true);
    // Previous replaces the address: one Back leaves the peek.
    await user.click(within(panel).getByRole('button', { name: 'Previous' }));
    expect(location.hash).toBe('#/history?set=12');
    expect(await peek('Move 2 operations to search')).toBeTruthy();
  });

  // The kit's list puts a leading icon with no tick box before it at the list's edge, in 36px, and the name 10px
  // after it. The column takes that width from the kit's stylesheet, so the icon never runs into the sentence.
  it('gives the leading icon the room the other lists give one: the column sets no narrower width of its own', async () => {
    await renderSettled({ routes: routes(), hash: '#/history' });
    const table = await screen.findByRole('table', { name: 'Changes' });
    const icon = table.querySelector('col.dtbl-iccol') as HTMLElement;
    expect(icon.style.width).toBe('');
  });

  it('says a change created or deleted its object in place of a side it does not have', async () => {
    const made = change(170, 'model', 'tiny-1', null, { price: { input: 0.1 } });
    const cut = change(171, 'model', 'old-1', { price: { input: 0.1 } }, null);
    await renderSettled({ routes: [pageOf({ changes: [cut, made], next_cursor: '', change_sets: [] })], hash: '#/history?change=170' });
    expect(within(await peek('model tiny-1')).getByText('It did not exist: this change created it.')).toBeTruthy();
    cleanup();
    await renderSettled({ routes: [pageOf({ changes: [cut, made], next_cursor: '', change_sets: [] })], hash: '#/history?change=171' });
    expect(within(await peek('model old-1')).getByText('It is gone: this change deleted it.')).toBeTruthy();
    // What it held is still there to read, as rows.
    expect((await peek('model old-1')).querySelector('.vrows')!.textContent).toBe('priceinput0.1');
  });

  it("starts a row with the kind of change it is, in words for a screen reader, and draws the open one's in the peek", async () => {
    const PUT_BACK: ChangeSet = { ...MOVE, id: 15, title: 'Undo: Move 2 operations to search', note: '', revert_of: 12 };
    const page = {
      changes: [
        change(180, 'model', 'made-1', null, { price: { input: 0.1 } }),
        change(179, 'model', 'cut-1', { price: { input: 0.1 } }, null),
        change(178, 'model', 'back-1', null, { price: { input: 0.1 } }, { revert_of: 170 }),
        change(177, 'model', 'edited-1', { price: { input: 0.1 } }, { price: { input: 0.2 } }),
        // A revert of the change that created it deletes it.
        change(176, 'model', 'cut-2', { price: { input: 0.1 } }, null, { revert_of: 171 }),
        change(175, 'trace_deletion', 'support', null, { traces: 3 }),
        // A purge only writes a change row: it creates nothing.
        change(174, 'cache', 'support.reply', null, { entries: 12 }),
      ],
      next_cursor: '', change_sets: [],
    };
    await renderSettled({ routes: [pageOf(page)], hash: '#/history?change=179' });
    const mark = (name: string) => within(rowOf(name)).getByRole('img');
    expect(['made-1', 'cut-1', 'back-1', 'edited-1', 'cut-2', 'support', 'support.reply'].map((n) => mark(n).getAttribute('aria-label')))
      .toEqual(['Created', 'Deleted', 'Restored', 'Changed', 'Deleted', 'Deleted', 'Changed']);
    expect(rowOf('made-1').querySelector('td')!.contains(mark('made-1'))).toBe(true);
    expect(within(await peek('model cut-1')).getByRole('img', { name: 'Deleted' })).toBeTruthy();
    cleanup();
    await renderSettled({ routes: [pageOf({ changes: [change(302, 'operation', 'agents.plan', { group: 'search' }, { group: 'agents' }, { change_set: 15 }), MOVED[0]], next_cursor: '', change_sets: [PUT_BACK, MOVE] })], hash: '#/history' });
    expect(within(entry(PUT_BACK.title)).getByRole('img').getAttribute('aria-label')).toBe('Restored');
    expect(within(entry(MOVE.title)).getByRole('img').getAttribute('aria-label')).toBe('Change set');
  });

  it("does not say a purge created what it names: it lists what the purge recorded", async () => {
    const purge = change(174, 'cache', 'support.reply', null, { entries: 12 });
    await renderSettled({ routes: [pageOf({ changes: [purge], next_cursor: '', change_sets: [] })], hash: '#/history?change=174' });
    const panel = await peek('cache support.reply');
    expect(within(panel).queryByText(/this change created it/)).toBeNull();
    expect(panel.querySelector('.vrows')!.textContent).toBe('entries12');
  });

  it('names the object and who made the change in each row while one is open beside the list', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/history' });
    // The table's own second line (twoLine): its sheet shows it only beside an open peek, where the columns are gone.
    const line = (row: HTMLElement) => row.querySelector('.dtbl-under')?.textContent;
    await user.click(entry(REVERT_LINE).querySelector('a.dtbl-link') as HTMLElement);
    await peek('model small-1');
    expect(line(entry(REVERT_LINE))).toBe('model small-1 · by bo@example.com');
    expect(line(entry('Move 2 operations to search'))).toBe('2 changes · by ana@example.com');
    // It is text of the row's own link: no link inside it.
    expect(entry(REVERT_LINE).querySelector('a.dtbl-link a')).toBeNull();
  });

  it('undoes a set after reading what the undo puts back, says so, reads the list again and opens the undo', async () => {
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
    expect(location.hash).toBe('#/history?set=15');
  });

  it('opens one set from ?set=, with its Undo in the peek', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/history?set=12' });
    const panel = await peek('Move 2 operations to search');
    expect(within(within(panel).getByRole('list', { name: 'What changes' })).getByText('support.classify')).toBeTruthy();
    // The list is beside it, so the way back is the peek's own.
    expect(screen.getByRole('table', { name: 'Changes' })).toBeTruthy();
    await user.click(within(panel).getByRole('button', { name: 'Undo' }));
    expect(await screen.findByRole('dialog', { name: 'Undo · Move 2 operations to search' })).toBeTruthy();
  });

  it('says when ?set= names no set, with the way back to every change', async () => {
    await renderSettled({ routes: routes(), hash: '#/history?set=99' });
    const panel = await peek('Change set 99');
    const none = within(panel).getByText('No change set 99').closest('.empty') as HTMLElement;
    expect(none.querySelector('.empty-i svg')).not.toBeNull();
    expect(within(none).getByText('The link may be old, or the set may belong to another project.')).toBeTruthy();
    expect(within(none).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([['All changes', '#/history', 'btn pri']]);
    // The panel that waited for the set is the one that says so: the focus is not thrown to the list's first row.
    expect(document.activeElement).toBe(document.body);
  });

  it('says a change the loaded pages do not hold is not loaded yet, or that there is none', async () => {
    const { user } = await renderSettled({ routes: [pageOf({ ...PAGE, next_cursor: '150' }, { changes: [change(90, 'model', 'large-1', { price: { input: 1 } }, { price: { input: 2 } })], next_cursor: '', change_sets: [] })], hash: '#/history?change=90' });
    const panel = await peek('Change 90');
    expect(within(panel).getByText('Change 90 is not loaded yet')).toBeTruthy();
    await user.click(within(panel).getByRole('button', { name: 'Load more' }));
    expect(await peek('model large-1')).toBeTruthy();
    cleanup();
    await renderSettled({ routes: routes(), hash: '#/history?change=7' });
    const gone = await peek('Change 7');
    expect(within(gone).getByText('No change 7')).toBeTruthy();
    expect(within(gone).getByText('The link may be old, or the change may belong to another project.')).toBeTruthy();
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

  it('keeps Made by bobr when the filters are cleared: the switch is no filter', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/history?actor=upstream' });
    await user.type(screen.getByPlaceholderText('Search changes'), 'nowhere');
    expect(location.hash).toBe('#/history?actor=upstream&q=nowhere');
    expect(screen.getByText('No changes match')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(location.hash).toBe('#/history?actor=upstream');
    expect(screen.getByRole('button', { name: 'Made by bobr' }).getAttribute('aria-pressed')).toBe('true');
    // Only what bobr changed is listed, as before the search.
    expect(screen.getByText('Edit 2 models')).toBeTruthy();
    expect(screen.queryByText('Move 2 operations to search')).toBeNull();
    expect((screen.getByPlaceholderText('Search changes') as HTMLInputElement).value).toBe('');
  });

  it('narrows the loaded changes as words are typed, keeps them in the address, and says when none match', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/history' });
    await user.type(screen.getByPlaceholderText('Search changes'), 'new price');
    expect(screen.getByRole('table', { name: 'Changes' }).querySelectorAll('tr.dtbl-row')).toHaveLength(1);
    expect(screen.getByText(REVERT_LINE)).toBeTruthy();
    expect(location.hash).toBe('#/history?q=new+price');
    await user.type(screen.getByPlaceholderText('Search changes'), ' nowhere');
    expect(screen.getByText('No changes match')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(location.hash).toBe('#/history');
    expect(screen.getByRole('table', { name: 'Changes' }).querySelectorAll('tr.dtbl-row')).toHaveLength(3);
  });

  it('asks the server for one kind, from the address or from a typed kind:model', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/history?kind=model' });
    expect(calls.filter((c) => c.path === '/admin/v1/changes').at(-1)!.query.get('kind')).toBe('model');
    // The server's answer is filtered here too: the fixture answers every kind, and the rows are models only.
    expect(screen.queryByText('Move 2 operations to search')).toBeNull();
    expect(screen.getByText(REVERT_LINE)).toBeTruthy();
    cleanup();
    const typed = await renderSettled({ routes: routes(), hash: '#/history' });
    await typed.user.type(screen.getByPlaceholderText('Search changes'), 'kind:operation{Enter}');
    expect(location.hash).toBe('#/history?kind=operation');
    await waitFor(() => expect(typed.calls.filter((c) => c.path === '/admin/v1/changes').at(-1)!.query.get('kind')).toBe('operation'));
    expect(screen.getByText('Move 2 operations to search')).toBeTruthy();
    expect(screen.queryByText(REVERT_LINE)).toBeNull();
    void user;
  });

  it('reverts a change made alone after reading what the revert writes, says so, then reads the list again', async () => {
    const { calls, user } = await renderSettled({ routes: [revertRoute(), ...routes()], hash: '#/history' });
    await user.click(within(entry(REVERT_LINE)).getByRole('button', { name: 'Revert' }));
    const dialog = await screen.findByRole('dialog', { name: 'Revert · model small-1' });
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('Lowers the input price to $0.20 (was $0.25).')).toBeTruthy();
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

  it("reverts from the peek too, with the peek's outline button", async () => {
    const { user } = await renderSettled({ routes: [revertRoute(), ...routes()], hash: '#/history?change=150' });
    const panel = await peek('model small-1');
    const revert = within(panel).getByRole('button', { name: 'Revert' });
    expect(revert.classList.contains('pri')).toBe(false);
    await user.click(revert);
    expect(await screen.findByRole('dialog', { name: 'Revert · model small-1' })).toBeTruthy();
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
    expect(within(rowOf('ci-key')).queryByRole('button', { name: 'Revert' })).toBeNull();
    cleanup();
    await renderSettled({ routes: [signedInAs('read'), ...routes()], hash: '#/history?change=150' });
    expect(within(entry(REVERT_LINE)).queryByRole('button')).toBeNull();
    expect(within(await peek('model small-1')).queryByRole('button', { name: 'Revert' })).toBeNull();
  });

  it('says on whose behalf in the row, and the version in the peek, with no pill', async () => {
    const page: FixtureRoute = {
      method: 'GET', path: '/admin/v1/changes',
      reply: () => ({ body: { ...PAGE, changes: PAGE.changes.map((c) => (c.id === 150 ? { ...c, on_behalf_of: 'TASK-7' } : c)) } }),
    };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history?change=150' });
    const by = entry(REVERT_LINE).querySelector('.hs-by') as HTMLElement;
    expect(by.textContent).toBe('BObo@example.com for TASK-7');
    expect(by.title).toBe('bo@example.com on behalf of TASK-7');
    const facts = within(await peek('model small-1')).getByLabelText('About this change').textContent;
    expect(facts).toContain('Version5');
    expect(facts).toContain('bo@example.com on behalf of TASK-7');
    expect(document.querySelector('.hs .pill')).toBeNull();
  });

  it('says reverting a change that created its object deletes it, and shows a refusal as the server words it', async () => {
    const made = change(170, 'model', 'tiny-1', null, { price: { input: 0.1 } });
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { ...PAGE, changes: [made, ...PAGE.changes] } }) };
    const undo: FixtureRoute = {
      method: 'POST', path: '/admin/v1/changes/170/revert',
      reply: () => ({ body: { object: { kind: 'model', name: 'tiny-1', version: 2, deleted: true }, change: change(0, 'model', 'tiny-1', { price: { input: 0.1 } }, null) } }),
    };
    const { user } = await renderSettled({ routes: [undo, page, ...routes()], hash: '#/history' });
    await user.click(within(rowOf('tiny-1')).getByRole('button', { name: 'Revert' }));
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
    expect(document.querySelector('.toasts')?.textContent ?? '').not.toContain('Reverted');
  });

  it('offers a change key Revert on the kinds it may write, and none on a kind that needs admin', async () => {
    const vendor = change(161, 'vendor', 'fake-a', { region: 'eu' }, { region: 'us' });
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { ...PAGE, changes: [...PAGE.changes, vendor] } }) };
    await renderSettled({ routes: [signedInAs('change'), page, ...routes()], hash: '#/history' });
    expect(within(entry(REVERT_LINE)).getByRole('button', { name: 'Revert' })).toBeTruthy();
    expect(within(rowOf('fake-a')).queryByRole('button', { name: 'Revert' })).toBeNull();
  });

  it('keeps a change set on Undo, with no Revert: the row itself opens its changes', async () => {
    await renderSettled({ routes: routes(), hash: '#/history' });
    const set = entry('Move 2 operations to search');
    expect(within(set).getAllByRole('button').map((b) => b.textContent)).toEqual(['Undo']);
    expect(within(set).getByRole('link', { name: 'Move 2 operations to search' }).getAttribute('href')).toBe('#/history?set=12');
  });

  it('shows a reader the sets with no Undo, in the row or in the peek', async () => {
    await renderSettled({ routes: [signedInAs('read'), ...routes()], hash: '#/history?set=12' });
    expect(screen.getByText('Edit 2 models')).toBeTruthy();
    const panel = await peek('Move 2 operations to search');
    await within(panel).findByRole('list', { name: 'What changes' });
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
  });

  it("draws a change's Revert as a quiet text button with its icon, and keeps Undo's ring", async () => {
    await renderSettled({ routes: routes(), hash: '#/history' });
    const revert = within(entry(REVERT_LINE)).getByRole('button', { name: 'Revert' });
    expect(revert.classList.contains('gh')).toBe(true);
    expect(revert.querySelector('svg')).toBeTruthy();
    expect(within(entry('Move 2 operations to search')).getByRole('button', { name: 'Undo' }).classList.contains('gh')).toBe(false);
    // Neither is the page's filled button: the page has none.
    expect(document.querySelector('.hs .btn.pri')).toBeNull();
  });

  it('leaves out the note, then who made the change, in a window with no room for them, and neither on a phone', async () => {
    // The window is width px wide for the queries a list reads: (max-width: Npx) matches up to N.
    const at = (width: number) => vi.stubGlobal('matchMedia', (query: string) => ({
      matches: width <= Number(/^\(max-width: (\d+)px\)$/.exec(query)?.[1] ?? 0), addEventListener: () => {}, removeEventListener: () => {},
    }));
    const heads = async (width: number) => {
      at(width);
      await renderSettled({ routes: routes(), hash: '#/history' });
      const out = screen.getAllByRole('columnheader').map((h) => h.textContent).filter((h) => h && h !== 'Action');
      cleanup();
      return out;
    };
    try {
      expect(await heads(1176)).toEqual(['Change', 'Object', 'Made by', 'Note', 'Time (UTC)']);
      expect(await heads(1175)).toEqual(['Change', 'Object', 'Made by', 'Time (UTC)']);
      expect(await heads(899)).toEqual(['Change', 'Object', 'Time (UTC)']);
      expect(await heads(767)).toEqual(['Change', 'Object', 'Made by', 'Note', 'Time (UTC)']);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("links the catalog's name on its changes to Settings > Upstream changes, and leaves a person's as text", async () => {
    await renderSettled({ routes: routes(), hash: '#/history' });
    const catalog = within(entry('Edit 2 models')).getByRole('link', { name: 'catalog' });
    expect([catalog.getAttribute('href'), catalog.className]).toEqual(['#/upstream', 'ent']);
    expect(within(entry('Move 2 operations to search')).queryByRole('link', { name: 'ana@example.com' })).toBeNull();
  });
});

// pageOf answers GET /admin/v1/changes with page, and the next page from the cursor when one is given.
function pageOf(first: object, next?: object): FixtureRoute {
  return { method: 'GET', path: '/admin/v1/changes', reply: (req) => ({ body: req.query.get('cursor') && next ? next : first }) };
}

describe('Settings > History: badges, names and rows', () => {
  it("draws each actor's badge as a glyph in a ring, and a person as initials, named by its title", async () => {
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
      change(162, 'model', 'small-1', { price: { input: 0.2 } }, { price: { input: 0.3 } }, { actor: 'ops-agent', actor_kind: 'key' }),
      change(161, 'model', 'large-1', { price: { input: 1 } }, { price: { input: 2 } }, { actor: 'bo@example.com', created_at: '2026-12-15T09:00:00Z' }),
      change(160, 'model', 'embed-1', { price: { input: 0.1 } }, { price: { input: 0.2 } }, { actor: 'catalog', actor_kind: 'system', created_at: '2026-12-15T08:00:00Z' }),
    ], next_cursor: '' } }) };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history' });
    const badge = (name: string) => rowOf(name).querySelector('.avatar') as HTMLElement;
    expect(['small-1', 'large-1', 'embed-1'].map((n) => [badge(n).className, badge(n).title, badge(n).textContent])).toEqual([
      ['avatar who', 'An agent or a script, with an API key', ''],
      ['avatar who ini', 'A person', 'BO'],
      ['avatar who', 'Written by bobr itself', ''],
    ]);
    expect(badge('small-1').querySelector('svg')).toBeTruthy();
    expect(badge('embed-1').querySelector('svg')).toBeTruthy();
    expect(badge('large-1').querySelector('svg')).toBeNull();
  });

  it("keeps an object's name on one line in its row, and lets it break only at its parts in the peek", async () => {
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
      change(171, 'operation', 'tenant-a.support.classify', { model: 'small-1' }, { model: 'large-1' }),
    ], next_cursor: '' } }) };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history?change=171' });
    const inRow = within(rowOf('tenant-a.support.classify')).getByRole('link', { name: 'tenant-a.support.classify' });
    expect(inRow.innerHTML).toBe('tenant-a.support.classify');
    expect(inRow.getAttribute('href')).toBe('#/operations/tenant-a.support.classify');
    const name = within(await peek('operation tenant-a.support.classify')).getByRole('link', { name: 'tenant-a.support.classify' });
    expect(name.innerHTML).toBe('tenant-<wbr>a.<wbr>support.<wbr>classify');
  });

  it("links a vendor or a model a change sentence names in the peek; the row's sentence is the row's own link", async () => {
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
      change(170, 'operation', 'support.reply', { model: 'small-1' }, { model: 'large-1' }),
    ], next_cursor: '' } }) };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history?change=170' });
    const row = rowOf('support.reply');
    expect(row.querySelector('a.dtbl-link')!.getAttribute('href')).toBe('#/history?change=170');
    expect(row.querySelector('a.dtbl-link a')).toBeNull(); // no link inside the row's link
    const said = within(await peek('operation support.reply')).getByRole('list', { name: 'What changed' });
    expect(within(said).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
    expect(within(said).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
  });

  it("sets a name of any kind in the text face: a group, a key's own name and the name a rename left behind, which is no link", async () => {
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
      change(173, 'key', 'support-bot', { name: 'helper-old', role: 'change' }, { name: 'support-bot', role: 'change' }, { renamed_from: 'helper-old' }),
      change(172, 'operation', 'support.answer', { group: 'support' }, { group: 'support' }, { renamed_from: 'support.reply' }),
      change(171, 'operation', 'agents.plan', { group: 'agents' }, { group: 'search' }),
    ], next_cursor: '' } }) };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history?change=173' });
    const line = (name: string) => rowOf(name).querySelector<HTMLElement>('.hs-line')!;
    const faces = (el: HTMLElement) => [[...el.querySelectorAll('.nm')].map((n) => n.textContent), [...el.querySelectorAll('.mono')].map((n) => n.textContent)];
    expect([line('agents.plan').textContent, ...faces(line('agents.plan'))]).toEqual(['Changed the group to search (was agents).', ['search', 'agents'], []]);
    // A rename's sentence holds the name the object had: a name of the object's kind, by the change's own kind.
    expect([line('support.answer').textContent, ...faces(line('support.answer'))]).toEqual(['Renamed from support.reply.', ['support.reply'], []]);
    expect([line('support-bot').textContent, ...faces(line('support-bot'))]).toEqual(['Renamed from helper-old.', ['helper-old'], []]);
    // In the peek the key's name now is the link to it; the name it had is no record to open.
    const said = within(await peek('key support-bot')).getByRole('list', { name: 'What changed' });
    expect(said.textContent).toBe('Renamed from helper-old.Changed the name to support-bot (was helper-old).');
    expect(within(said).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['support-bot', '#/agents/support-bot']]);
    expect([...said.querySelectorAll('.nm')].map((n) => n.textContent)).toEqual(['helper-old', 'helper-old']);
    expect(said.querySelector('.mono')).toBeNull();
  });

  // The old page drew changes made alone by one actor, on one behalf, with one note, in one minute as one block
  // that said who and the note once. A table has a row a change: each says who made it and its note, has its own
  // Revert and opens by itself, so there is no block to draw.
  it('draws every change made alone as a row of its own, with who, its note and its Revert, a set between them too', async () => {
    const by = { actor: 'ops-agent', actor_kind: 'key', on_behalf_of: 'TASK-7', reason: 'weekly review' } as const;
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [
      change(195, 'model', 'small-1', { price: { input: 0.2 } }, { price: { input: 0.3 } }, { ...by, created_at: '2026-12-15T10:05:10Z' }),
      change(194, 'model', 'large-1', { price: { input: 1 } }, { price: { input: 2 } }, { ...by, created_at: '2026-12-15T10:05:05Z' }),
      change(193, 'model', 'embed-1', { price: { input: 0.1 } }, { price: { input: 0.2 } }, { ...by, on_behalf_of: 'TASK-8', created_at: '2026-12-15T10:04:59Z' }),
      MOVED[0],
      change(191, 'model', 'mid-1', { price: { input: 0.5 } }, { price: { input: 0.6 } }, { ...by, reason: 'other note', created_at: '2026-12-15T10:04:58Z' }),
      // A change that created its object keeps its Revert.
      change(185, 'model', 'tiny-1', null, { price: { input: 0.1 } }, { ...by, created_at: '2026-12-15T10:04:00Z' }),
    ], next_cursor: '', change_sets: [MOVE] } }) };
    await renderSettled({ routes: [page, ...routes()], hash: '#/history' });
    expect(document.querySelectorAll('tr.dtbl-row')).toHaveLength(6);
    for (const n of ['small-1', 'large-1', 'embed-1', 'mid-1', 'tiny-1']) {
      expect(within(rowOf(n)).getByRole('button', { name: 'Revert' })).toBeTruthy();
      expect(rowOf(n).querySelector('.hs-by')!.textContent).toContain('ops-agent for TASK-');
    }
    expect(within(rowOf('small-1')).getByText('weekly review')).toBeTruthy();
    expect(within(rowOf('mid-1')).getByText('other note')).toBeTruthy();
    const set = entry(MOVE.title);
    expect(within(set).queryByRole('button', { name: 'Revert' })).toBeNull();
    expect(within(set).getByRole('button', { name: 'Undo' })).toBeTruthy();
  });

  it('says how many more sentences a change has after its first, in a chip after it', async () => {
    const both = change(172, 'model', 'small-1', { price: { input: 0.2, output: 1 } }, { price: { input: 0.3, output: 2 } });
    await renderSettled({ routes: [pageOf({ changes: [both, PAGE.changes[2]], next_cursor: '', change_sets: [] })], hash: '#/history' });
    const rows = [...document.querySelectorAll<HTMLElement>('tr.dtbl-row')];
    expect(rows[0].querySelector('.dtbl-after .chip')!.textContent).toBe('+1');
    expect(rows[1].querySelector('.dtbl-after')).toBeNull();
  });
});

describe('Settings > History: the rest of what it says', () => {
  it('names the set an undo undoes, as a link to it', async () => {
    const UNDO: ChangeSet = { ...MOVE, id: 15, title: 'Undo: Move 2 operations to search', note: '', revert_of: 12 };
    const undone = change(302, 'operation', 'agents.plan', { group: 'search' }, { group: 'agents' }, { change_set: 15, revert_of: 202 });
    const detail: FixtureRoute = { method: 'GET', path: '/admin/v1/change-sets/15', reply: () => ({ body: { change_set: UNDO, changes: [undone] } }) };
    await renderSettled({ routes: [detail, pageOf({ changes: [undone], next_cursor: '', change_sets: [UNDO] })], hash: '#/history?set=15' });
    const link = within(await peek('Undo: Move 2 operations to search')).getByRole('link', { name: 'Change set 12' });
    expect(link.getAttribute('href')).toBe('#/history?set=12');
    expect(link.closest('dd')!.previousElementSibling!.textContent).toBe('Undoes');
  });

  it('offers no Undo for a set of key changes, which the server never undoes', async () => {
    const KEYS: ChangeSet = { ...MOVE, id: 16, title: 'Revoke 2 keys', note: '' };
    const revoked = change(310, 'key', 'ci-bot', {}, null, { change_set: 16 });
    const detail: FixtureRoute = { method: 'GET', path: '/admin/v1/change-sets/16', reply: () => ({ body: { change_set: KEYS, changes: [revoked] } }) };
    const { calls } = await renderSettled({ routes: [detail, pageOf({ changes: [revoked, PAGE.changes[1]], next_cursor: '', change_sets: [KEYS, MOVE] }), ...routes()], hash: '#/history?set=16' });
    expect(within(entry('Revoke 2 keys')).queryByRole('button', { name: 'Undo' })).toBeNull();
    const panel = await peek('Revoke 2 keys');
    await within(panel).findByRole('list', { name: 'What changes' });
    expect(within(panel).queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(within(entry('Move 2 operations to search')).getByRole('button', { name: 'Undo' })).toBeTruthy();
    expect(calls.some((c) => c.path.includes('/revert'))).toBe(false);
  });

  it('marks a set an undo undid, links the undo, and offers no Undo for it', async () => {
    const UNDO: ChangeSet = { ...MOVE, id: 15, title: 'Undo: Move 2 operations to search', note: '', revert_of: 12 };
    const DONE: ChangeSet = { ...MOVE, undone_by: 15 };
    const undone = change(302, 'operation', 'agents.plan', { group: 'search' }, { group: 'agents' }, { change_set: 15, revert_of: 202 });
    const detail: FixtureRoute = { method: 'GET', path: '/admin/v1/change-sets/12', reply: () => ({ body: { change_set: DONE, changes: MOVED } }) };
    await renderSettled({ routes: [detail, pageOf({ changes: [undone, MOVED[0]], next_cursor: '', change_sets: [DONE, UNDO] })], hash: '#/history?set=12' });
    const row = entry('Move 2 operations to search');
    expect(within(row).getByRole('img', { name: 'Undone' }).getAttribute('data-tone')).toBe('off');
    expect(row.classList.contains('dtbl-dim')).toBe(true);
    expect(within(row).queryByRole('button', { name: 'Undo' })).toBeNull();
    const panel = await peek('Move 2 operations to search');
    expect(within(panel).getByRole('link', { name: 'Change set 15' }).getAttribute('href')).toBe('#/history?set=15');
    await within(panel).findByRole('list', { name: 'What changes' });
    expect(within(panel).queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(within(entry('Undo: Move 2 operations to search')).getByRole('button', { name: 'Undo' })).toBeTruthy();
  });

  it('offers no Undo for a set the server never undoes, whatever change the list shows of it', async () => {
    const RENAME: ChangeSet = { ...MOVE, id: 17, title: 'Rename key ci-bot to deploy-bot', note: '', no_undo: true };
    const budget = change(320, 'budget', 'ci-bot-month', { match: { caller: ['ci-bot'] } }, { match: { caller: ['deploy-bot'] } }, { change_set: 17 });
    await renderSettled({ routes: [pageOf({ changes: [budget], next_cursor: '', change_sets: [RENAME] })], hash: '#/history' });
    expect(within(entry('Rename key ci-bot to deploy-bot')).queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(within(entry('Rename key ci-bot to deploy-bot')).getByRole('link', { name: 'Rename key ci-bot to deploy-bot' })).toBeTruthy();
  });

  it('loads the next page with the cursor and adds it under the first, and counts what is loaded until then', async () => {
    const older = change(90, 'model', 'large-1', { price: { input: 1 } }, { price: { input: 2 } }, { reason: 'older price' });
    const { calls, user } = await renderSettled({ routes: [pageOf({ ...PAGE, next_cursor: '150' }, { changes: [older], next_cursor: '', change_sets: [] })], hash: '#/history' });
    expect(screen.queryByText('older price')).toBeNull();
    expect(screen.getByText('3 loaded')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await screen.findByText('older price')).toBeTruthy();
    expect(screen.getByText('new price')).toBeTruthy();
    const more = calls.filter((c) => c.path === '/admin/v1/changes').at(-1)!;
    expect(more.query.get('cursor')).toBe('150');
    expect(more.query.get('collapse')).toBe('sets');
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    expect(screen.getByText('4 changes')).toBeTruthy();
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
    expect(box.closest('.hs .lbody')).toBeTruthy();
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(says).toBe('A change to an operation, a model or any other object of this project lists here, with its revert.');
    expect(button.textContent).toBe('Open Operations');
    expect(button.getAttribute('href')).toBe('#/operations');
    expect(button.classList.contains('pri')).toBe(false);
    expect(screen.queryByText('No changes yet.')).toBeNull(); // the plain line it was
    expect(screen.getByRole('toolbar', { name: 'History' })).toBeTruthy();
  });

  it('says when the list did not load, with Try again', async () => {
    let fail = true;
    const page: FixtureRoute = { method: 'GET', path: '/admin/v1/changes',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the store is away' } } } : { body: PAGE }) };
    const { user } = await renderSettled({ routes: [page, ...routes()], hash: '#/history' });
    expect(within(screen.getByRole('alert')).getByText('Changes did not load')).toBeTruthy();
    expect(screen.getByText('the store is away')).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText(REVERT_LINE)).toBeTruthy();
  });

  it('says when bobr changed nothing by itself, and leads to the page that says what it changes', async () => {
    const people = { changes: [PAGE.changes[2]], next_cursor: '', change_sets: [] };
    const { user } = await renderSettled({ routes: [pageOf(people)], hash: '#/history?actor=upstream' });
    const { box, says, button } = emptyState('bobr has changed nothing on its own yet');
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(says).toBe('What your rules let bobr apply by itself lists here, with its revert.');
    expect(button.textContent).toBe('Open Upstream changes');
    expect(button.getAttribute('href')).toBe('#/upstream');
    // The switch over the list is the way back to every change.
    await user.click(screen.getByRole('button', { name: 'All changes' }));
    expect(location.hash).toBe('#/history');
  });

  it('says when bobr made none of the changes read so far, and loads more from there', async () => {
    // A full page of people's changes, with more after it: one change by bobr.
    const full = Array.from({ length: 50 }, (_, i) => change(400 - i, 'model', 'small-1', { price: { input: i } }, { price: { input: i + 1 } }, { actor: 'bo@example.com' }));
    const own = change(350, 'model', 'embed-1', { price: { input: 0.5 } }, { price: { input: 0.75 } }, { actor: 'upstream', actor_kind: 'system' });
    const { user } = await renderSettled({
      routes: [pageOf({ changes: full, next_cursor: '351', change_sets: [] }, { changes: [own], next_cursor: '', change_sets: [] })], hash: '#/history?actor=upstream',
    });
    const { box, says, button } = emptyState('bobr made none of the newest 50 changes');
    expect(says).toBe('Older changes are not loaded yet.');
    expect(button.textContent).toBe('Search older rows');
    // Nothing here is a filter to clear: the switch over the list says whose changes these are.
    expect(box.querySelector('a.qlink')).toBeNull();
    // The one button is the empty state's: the list's foot draws no "Load more" beside it.
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    await user.click(button);
    await waitFor(() => expect(document.querySelector('.hs .lbody .empty')).toBeNull());
    expect(screen.getByRole('table', { name: 'Changes' }).querySelectorAll('tr.dtbl-row')).toHaveLength(1);
    expect(screen.getByRole('link', { name: 'embed-1' })).toBeTruthy();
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
    expect(emptyState('bobr made none of the newest 50 changes').button.textContent).toBe('Search older rows');
  });

  it('says how far a search looked when older changes are unread, with a way to clear it', async () => {
    const full = Array.from({ length: 50 }, (_, i) => change(400 - i, 'model', 'small-1', { price: { input: i } }, { price: { input: i + 1 } }, { actor: 'bo@example.com' }));
    await renderSettled({ routes: [pageOf({ changes: full, next_cursor: '351', change_sets: [] })], hash: '#/history?q=nothing-like-it' });
    const { box, says, button } = emptyState('None of the newest 50 changes match');
    expect(says).toBe('Older changes are not loaded yet.');
    expect(button.textContent).toBe('Search older rows');
    expect(box.querySelector('a.qlink')?.textContent).toBe('Clear filters');
    expect(box.querySelector('a.qlink')?.getAttribute('href')).toBe('#/history');
  });

  it('keeps Made by bobr in that way to clear a search', async () => {
    const full = Array.from({ length: 50 }, (_, i) => change(400 - i, 'model', 'small-1', { price: { input: i } }, { price: { input: i + 1 } }, { actor: 'upstream', actor_kind: 'system' }));
    await renderSettled({ routes: [pageOf({ changes: full, next_cursor: '351', change_sets: [] })], hash: '#/history?actor=upstream&q=nothing-like-it' });
    const { box } = emptyState('None of the newest 50 changes match');
    expect(box.querySelector('a.qlink')?.getAttribute('href')).toBe('#/history?actor=upstream');
  });
});
