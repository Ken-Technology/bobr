// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The operations list as a list page: one toolbar over one table with a row per group, the status mark first, the
// numbers of the last 24 hours and 7 days, a group's line when the list shows one group, the list's states, and a
// create that opens what it made.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

type Objects = Record<string, ReturnType<typeof obj>[]>;

// objects is a fresh registry for each test: support holds three operations (one sensitive, on a family; one with
// an A/B test), search has one operation and no group object, spare is a group no operation uses.
const objects = (): Objects => ({
  operation: [
    obj('operation', 'search.embed', { group: 'search', type: 'embedding', settings: { model: 'small-1' } }),
    obj('operation', 'support.classify', { group: 'support', type: 'chat' }),
    obj('operation', 'support.draft', { group: 'support', type: 'chat', sensitive: true, settings: { model: 'swift' } }),
    obj('operation', 'support.reply', {
      group: 'support', type: 'chat', settings: { model: 'large-1', thinking: 'medium' },
      variants: [{ name: 'default', weight: 80 }, { name: 'low', weight: 20, settings: { thinking: 'low' } }],
    }),
  ],
  group: [obj('group', 'support', { settings: { model: 'small-1' } }), obj('group', 'spare', { settings: { model: 'small-1' } })],
  model: [
    obj('model', 'large-1', {
      types: ['chat'], capabilities: { thinking_levels: ['low', 'medium', 'high'] }, price: { input: 3, output: 15 },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }],
    }),
    obj('model', 'small-1', { types: ['chat', 'embedding'], route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-small' }] }] }),
  ],
  family: [obj('family', 'swift', { catalog_family: 'acme/swift', current: 'large-1' })],
});

// serve answers the registry's reads and writes from store, as the server would: a write checks the version it was
// read at, and a real one (not a dry run) is stored, so the next read of the list holds it.
function serve(store: Objects): FixtureRoute[] {
  return [
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: store[m![1]] ?? [] }) },
    {
      method: 'PUT', path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/,
      reply: (req, m) => {
        const [kind, name] = [m![1], m![2]];
        const body = JSON.parse(req.body!) as { spec: unknown; expected_version: number };
        const current = store[kind]?.find((o) => o.name === name);
        if (body.expected_version !== (current?.version ?? 0)) {
          return { status: 409, body: { error: { code: 'conflict', message: `${kind} ${name} changed` } } };
        }
        const next = obj(kind, name, body.spec, (current?.version ?? 0) + 1);
        const dry = req.query.get('dry_run') === 'true';
        if (!dry) store[kind] = [...(store[kind] ?? []).filter((o) => o.name !== name), next];
        return {
          body: {
            object: next,
            change: {
              id: dry ? 0 : 99, project: 'demo', kind, name, version: next.version, before: current?.spec ?? null, after: body.spec,
              reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
  ];
}

// day answers the query of the last 24 hours and week the spend of the last 7 days, for three of the four
// operations: support.draft had no call.
const day: FixtureRoute = {
  method: 'POST', path: '/admin/v1/query',
  reply: () => ({
    body: {
      columns: [], filters: [], source: 'rollup', approximate: false,
      rows: [
        { keys: ['support.reply'], values: [1204, 0.048, 4100] },
        { keys: ['search.embed'], values: [455, 0, 6800] },
        { keys: ['support.classify'], values: [24, 0.083, 420] },
      ],
      totals: { keys: [], values: [1683, 0.036, 4100] },
    },
  }),
};
const spendRow = (key: string, calls: number, cost_usd: number) => ({
  key, calls, cost_usd, wasted_cost_usd: 0, unpriced_calls: 0, input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0,
  cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0, errors: 0,
});
const week: FixtureRoute = {
  method: 'GET', path: '/admin/v1/spend',
  reply: () => ({
    body: {
      rows: [spendRow('support.reply', 8000, 1142.33), spendRow('search.embed', 3100, 177.87), spendRow('support.classify', 160, 236.53)],
      total: spendRow('', 11260, 1556.73),
    },
  }),
};
const use = (): FixtureRoute[] => [day, week];
const all = (store: Objects = objects()): FixtureRoute[] => [...use(), ...serve(store)];

const reader: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
};

const table = () => screen.getByRole('table', { name: 'Operations' });
const row = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;
// heads is the table's column headers, the checkbox column's left out.
const heads = () => within(table()).getAllByRole('columnheader').filter((h) => !h.classList.contains('dtbl-ck')).map((h) => h.textContent);
// bands is what the group rows say, a group's name and how many of its operations the list shows; names the rows'
// names, top to bottom.
const bands = () => [...table().querySelectorAll('tr.dtbl-band')].map((b) => `${b.querySelector('.dtbl-band-l')?.textContent} ${b.querySelector('.dtbl-band-n')?.textContent}`);
const names = () => [...table().querySelectorAll('tbody th.dtbl-title')].map((t) => t.textContent);
// cell is a row's cell under a column header; value is what it says.
const cell = (name: string, header: string): HTMLElement => {
  const at = [...table().querySelectorAll('thead th')].findIndex((h) => h.textContent === header);
  return row(name).children[at] as HTMLElement;
};
const value = (name: string, header: string) => cell(name, header).querySelector('.dtbl-v')?.textContent;
const mark = (name: string) => within(row(name)).getByRole('img');
const line = (g: string) => screen.getByRole('group', { name: `Group ${g}` });
const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
// toasts is what the toasts on the page say, oldest first. The list's footer count is a status too, so a toast is
// looked for inside the toast host.
const toasts = () => [...document.querySelectorAll('.toasts .toast-m')].map((m) => m.textContent);
const headerButtons = () => [...document.querySelectorAll('header.hdr .acts button')];
const footer = () => document.querySelector('.lbody-foot [role="status"]')?.textContent;
// totals is the footer's part after the count.
const totals = () => document.querySelector('.lbody-foot .lbody-more')?.textContent;
// showColumns ticks columns that start hidden in the columns menu.
async function showColumns(user: UserEvent, ...columns: string[]): Promise<void> {
  await user.click(screen.getByRole('button', { name: /^Columns/ }));
  const menu = await screen.findByRole('dialog', { name: 'Columns' });
  for (const c of columns) await user.click(within(menu).getByRole('checkbox', { name: c }));
  await user.keyboard('{Escape}');
}

// newForm is the new operation's form once it is drawn, after a press has opened its dialog. With templates the
// editor opens on a grid first: its "Empty operation" card leads to the same form, so this passes with and
// without the grid.
async function newForm(user: UserEvent): Promise<HTMLElement> {
  await screen.findByRole('dialog', { name: /^New operation/ });
  const scratch = screen.queryByRole('button', { name: 'Empty operation' });
  if (scratch) await user.click(scratch);
  return waitFor(() => {
    const d = screen.getByRole('dialog', { name: /^New operation/ });
    if (!d.querySelector('fieldset.oe-fields')) throw new Error('The form is not drawn yet.');
    return d;
  });
}
const REVIEW = /^Review (changes|and create)$/;

describe('the operations list', () => {
  it('has one toolbar over one table: the search, Add filter, Groups, the columns menu and the row height', async () => {
    renderWithApp({ routes: all(), hash: '#/operations?group=support&q=reply' });
    await screen.findByRole('link', { name: 'support.reply' });
    const bar = screen.getByRole('toolbar', { name: 'Operations' });
    expect((within(bar).getByRole('textbox', { name: 'Search operations' }) as HTMLInputElement).value).toBe('reply');
    // Thinking and Type start hidden, and the columns button says so.
    for (const name of ['Search help', 'Add filter', 'Groups', 'Columns, 2 hidden', 'Row height: Comfortable']) {
      expect(within(bar).getByRole('button', { name })).toBeTruthy();
    }
    // The group of the address is a chip of the built filter.
    expect(within(bar).getByRole('button', { name: 'Remove filter: Group is support' })).toBeTruthy();
    expect(screen.queryByLabelText('Filter operations')).toBeNull();
    expect(screen.getAllByRole('table')).toHaveLength(1);
    expect(document.querySelector('.rg .card')).toBeNull();
    expect(names()).toEqual(['support.reply']);
  });

  it('draws one table with a row per group, the status first and the numbers last', async () => {
    renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    // Thinking and Type start hidden: the columns menu shows them.
    expect(heads()).toEqual(['Status', 'Name', '', 'Model', 'Vendors', 'Calls, 24 h', 'p95', 'Error rate', 'Cost, 7 d']);
    expect(bands()).toEqual(['search 1', 'support 3']);
    expect(names()).toEqual(['search.embed', 'support.classify', 'support.draft', 'support.reply']);
    expect(footer()).toBe('4 operations');
    expect(table().classList.contains('sticky')).toBe(true);
    // The section's tab says how many operations the project has.
    expect(within(screen.getByRole('navigation', { name: 'Operations' })).getByRole('link', { name: 'Operations 4' })).toBeTruthy();
  });

  it("sums the shown rows in the footer: their groups, their calls of the last 24 hours and their 7 days' cost", async () => {
    renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(totals()).toBe('2 groups · 1,683 calls in the last 24 hours · $1,556.73 in 7 days'));
    // One group: its line names it, so the footer does not count groups.
    window.location.hash = '#/operations?group=support';
    await waitFor(() => expect(totals()).toBe('1,228 calls in the last 24 hours · $1,378.86 in 7 days'));
    expect(footer()).toBe('3 of 4 operations');
  });

  it('leaves the calls out of the footer when the last 24 hours cannot be read', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no' } } }) };
    renderWithApp({ routes: [broken, week, ...serve(objects())], hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(totals()).toBe('2 groups · $1,556.73 in 7 days'));
  });

  it("marks each operation by its last 24 hours and says its calls, p95, error rate and 7 days' cost", async () => {
    renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(mark('support.reply').getAttribute('aria-label')).toBe('Serving: 1,204 calls in the last 24 hours'));
    expect(mark('support.reply').getAttribute('data-tone')).toBe('ok');
    expect([mark('support.classify').getAttribute('aria-label'), mark('support.classify').getAttribute('data-tone')])
      .toEqual(['Failing: 8.3% of 24 calls failed in the last 24 hours', 'fail']);
    expect([mark('support.draft').getAttribute('aria-label'), mark('support.draft').getAttribute('data-tone')])
      .toEqual(['No calls in the last 24 hours', 'none']);
    expect(['Calls, 24 h', 'p95', 'Error rate'].map((h) => value('support.reply', h))).toEqual(['1,204', '4.1 s', '4.8%']);
    await waitFor(() => expect(value('support.reply', 'Cost, 7 d')).toBe('$1,142.33'));
    // A p95 over 5 s is a red chip, an error rate from 5% up is red; nothing else is.
    expect(cell('search.embed', 'p95').querySelector('.chip')?.className).toBe('chip fail');
    expect(cell('support.reply', 'p95').querySelector('.chip')?.className).toBe('chip');
    expect(cell('support.classify', 'Error rate').querySelector('.dtbl-bad')?.textContent).toBe('8.3%');
    expect(cell('support.reply', 'Error rate').querySelector('.dtbl-bad')).toBeNull();
    // No call: a zero, and no p95 or rate to say.
    expect(['Calls, 24 h', 'p95', 'Error rate'].map((h) => value('support.draft', h))).toEqual(['0', '–', '–']);
  });

  it('keeps the list when the last 24 hours cannot be read: the mark says so and the cells are empty', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no' } } }) };
    renderWithApp({ routes: [broken, week, ...serve(objects())], hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(mark('support.reply').getAttribute('aria-label')).toBe('The calls of the last 24 hours could not be read'));
    expect(['Calls, 24 h', 'p95', 'Error rate'].map((h) => value('support.reply', h))).toEqual(['–', '–', '–']);
    await waitFor(() => expect(value('support.reply', 'Cost, 7 d')).toBe('$1,142.33'));
    expect(names()).toHaveLength(4);
  });

  it('draws a name as the plain row link, a model and a family as tags, and the flags as small grey chips', async () => {
    renderWithApp({ routes: all(), hash: '#/operations' });
    const name = await screen.findByRole('link', { name: 'support.reply' });
    expect([name.className, name.getAttribute('href')]).toEqual(['dtbl-link', '#/operations/support.reply']);
    const model = within(row('search.embed')).getByRole('link', { name: 'small-1' });
    expect([model.className, model.getAttribute('href')]).toEqual(['chip ol', '#/models/small-1']);
    const family = within(row('support.draft')).getByRole('link', { name: 'swift' });
    expect([family.className, family.getAttribute('href')]).toEqual(['chip ol', '#/families/swift']);
    expect(within(row('support.classify')).getByText('from group')).toBeTruthy();
    const ab = within(row('support.reply')).getByText('A/B');
    expect([ab.className, ab.getAttribute('title')]).toEqual(['chip sm', 'Runs an A/B test']);
    const sensitive = within(row('support.draft')).getByText('Sensitive');
    expect([sensitive.className, sensitive.getAttribute('title')]).toEqual(['chip sm', "bobr stores no text of this operation's calls"]);
    expect(row('support.classify').querySelector('.rg-flags')?.textContent).toBe('');
    // Only a route's vendors are still mono links.
    expect([...document.querySelectorAll('.rg table .ent.mono')].every((a) => a.closest('.rg-route') !== null)).toBe(true);
  });

  it('sorts inside each group, a number highest first, and never mixes two groups', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(value('support.reply', 'Calls, 24 h')).toBe('1,204'));
    await user.click(screen.getByRole('button', { name: 'Calls, 24 h' }));
    expect(names()).toEqual(['search.embed', 'support.reply', 'support.classify', 'support.draft']);
    await user.click(screen.getByRole('button', { name: 'Calls, 24 h' }));
    expect(names()).toEqual(['search.embed', 'support.draft', 'support.classify', 'support.reply']);
    expect(bands()).toEqual(['search 1', 'support 3']);
    await user.click(screen.getByRole('button', { name: 'Name' }));
    expect(names()).toEqual(['search.embed', 'support.classify', 'support.draft', 'support.reply']);
  });

  it('says where each cell goes in a phone row: the cost ends the first line, two numbers keep their label', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(value('support.reply', 'Cost, 7 d')).toBe('$1,142.33'));
    await showColumns(user, 'Thinking', 'Type');
    expect([...table().querySelectorAll('thead th.hide-phone')].map((h) => h.textContent)).toEqual(['Vendors', 'Thinking', 'Type']);
    expect(row('support.reply').querySelector('td.dtbl-aside .dtbl-v')?.textContent).toBe('$1,142.33');
    expect([...row('support.reply').querySelectorAll('td.dtbl-named:not(.hide-phone) .dtbl-lbl')].map((l) => l.textContent)).toEqual(['Calls, 24 h', 'Error rate']);
  });

  it('hides a column from the columns menu and sets the row height, and keeps both for the list', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await user.click(screen.getByRole('button', { name: 'Columns, 2 hidden' }));
    const menu = await screen.findByRole('dialog', { name: 'Columns' });
    // The status and the name always show. The flags column has no header: the menu names it Flags.
    expect([...menu.querySelectorAll('label.cols-row')].map((l) => [l.textContent, (l.querySelector('input') as HTMLInputElement).disabled])).toEqual([
      ['Status', true], ['Name', true], ['Flags', false], ['Model', false], ['Vendors', false], ['Thinking', false], ['Type', false],
      ['Calls, 24 h', false], ['p95', false], ['Error rate', false], ['Cost, 7 d', false],
    ]);
    // Thinking and Type start unticked.
    expect([...menu.querySelectorAll('label.cols-row')].filter((l) => !(l.querySelector('input') as HTMLInputElement).checked).map((l) => l.textContent)).toEqual(['Thinking', 'Type']);
    await user.click(within(menu).getByRole('checkbox', { name: 'Thinking' }));
    expect(heads()).toContain('Thinking');
    expect(within(row('support.reply')).getByText('Medium').classList.contains('rg-think')).toBe(true);
    await user.click(within(menu).getByRole('checkbox', { name: 'Thinking' }));
    expect(heads()).not.toContain('Thinking');
    await user.click(within(menu).getByRole('checkbox', { name: 'Vendors' }));
    expect(heads()).not.toContain('Vendors');
    expect(localStorage.getItem('bobr-cols:operations')).toBe('["vendors"]');
    await user.keyboard('{Escape}');
    expect(screen.getByRole('button', { name: 'Columns, 3 hidden' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Row height: Comfortable' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Compact' }));
    expect(table().classList.contains('compact')).toBe(true);
    expect(screen.getByRole('button', { name: 'Row height: Compact' })).toBeTruthy();
  });

  it('lists every group in the Groups menu, and shows one with its line: what it sets, Edit group and Rename group', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    expect(screen.queryByRole('group', { name: /^Group / })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Groups' }));
    const menu = await screen.findByRole('menu', { name: 'Groups' });
    expect(within(menu).getAllByRole('menuitem').map((m) => m.getAttribute('aria-label')))
      .toEqual(['search, 1 operation', 'spare, 0 operations', 'support, 3 operations']);
    await user.click(within(menu).getByRole('menuitem', { name: 'support, 3 operations' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations?group=support'));
    const support = line('support');
    expect(within(support).getByRole('heading', { level: 2, name: 'support' })).toBeTruthy();
    expect(support.querySelector('.rg-gset')?.textContent).toBe('Model small-1');
    expect(within(support).getAllByRole('button').map((b) => b.textContent)).toEqual(['Edit group', 'Rename group']);
    // The line names the group, so the table draws no group row; the footer counts what the group holds.
    expect(bands()).toEqual([]);
    expect(names()).toEqual(['support.classify', 'support.draft', 'support.reply']);
    expect(footer()).toBe('3 of 4 operations');
    await user.click(within(support).getByRole('button', { name: 'Edit group' }));
    expect(await screen.findByRole('dialog', { name: 'group support' })).toBeTruthy();
  });

  it('says "No group object" on the line of a group only operations name, with Edit group alone', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations?group=search' });
    await screen.findByRole('link', { name: 'search.embed' });
    const search = line('search');
    expect(within(search).getByText('No group object')).toBeTruthy();
    expect(within(search).getAllByRole('button').map((b) => b.textContent)).toEqual(['Edit group']);
    await user.click(within(search).getByRole('button', { name: 'Edit group' }));
    expect(await screen.findByRole('dialog', { name: 'New group search' })).toBeTruthy();
  });

  it('offers New operation in a group with no operation, which opens the editor with that group set', async () => {
    const { user, calls } = renderWithApp({ routes: all(), hash: '#/operations?group=spare' });
    const empty = (await screen.findByText('No operations in this group yet')).closest('.empty') as HTMLElement;
    expect(line('spare')).toBeTruthy();
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('An operation added here takes what the group sets.');
    const add = within(empty).getByRole('button', { name: 'New operation in spare' });
    // Outline: the header's New operation is the page's one filled button.
    expect([add.textContent, add.classList.contains('pri')]).toEqual(['New operation', false]);
    expect(document.querySelectorAll('.rg .btn.pri')).toHaveLength(1);
    await user.click(add);
    const form = await newForm(user);
    await user.type(within(form).getByLabelText('Name'), 'spare.first');
    await user.click(within(form).getByRole('button', { name: REVIEW }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    expect(puts(calls)[0].path).toBe('/admin/v1/objects/operation/spare.first');
    expect(JSON.parse(puts(calls)[0].body!)).toEqual({ spec: { group: 'spare', type: 'chat' }, expected_version: 0 });
  });

  it('puts New group, then New operation as the one filled button, in the header, also on a project with nothing in it', async () => {
    renderWithApp({ routes: [...use(), ...serve({})], hash: '#/operations' });
    const empty = (await screen.findByText('No operations yet')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent)
      .toBe('The gateway registers an operation on its first call, or add one with New operation to set its model first.');
    const link = within(empty).getByRole('link', { name: 'Read the quickstart' });
    expect(link.className).toBe('btn out');
    expect(headerButtons().map((b) => b.textContent)).toEqual(['New group', 'New operation']);
    expect(headerButtons().map((b) => b.classList.contains('pri'))).toEqual([false, true]);
    expect(document.querySelectorAll('.rg .btn.pri')).toHaveLength(1);
    expect(screen.queryByRole('button', { name: 'Groups' })).toBeNull();
    expect(footer()).toBeUndefined();
  });

  it('docks the bar of the ticked rows under the list', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await user.click(within(row('support.reply')).getByRole('checkbox'));
    const bar = screen.getByRole('group', { name: 'Selected operations' });
    // The list's body comes right before the bar: nothing of the page sits between the list and its actions.
    expect(bar.previousElementSibling?.classList.contains('lbody')).toBe(true);
  });

  it('shows a person who may only read no box, no button and who may add', async () => {
    renderWithApp({ routes: [reader, ...all()], hash: '#/operations?group=spare' });
    const empty = (await screen.findByText('No operations in this group yet')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-b')?.textContent).toBe('A person with the change role adds one with New operation.');
    expect(empty.querySelector('.empty-a')).toBeNull();
    expect(within(line('spare')).queryByRole('button')).toBeNull();
    expect(headerButtons()).toEqual([]);
    window.location.hash = '#/operations';
    await screen.findByRole('link', { name: 'support.reply' });
    expect(screen.queryByRole('checkbox')).toBeNull();
  });

  it('says a filter that matches nothing, and Clear filters brings the list back', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations?q=nothing' });
    const empty = (await screen.findByText('No operations match')).closest('.empty') as HTMLElement;
    expect(screen.getByRole('toolbar', { name: 'Operations' })).toBeTruthy();
    await user.click(within(empty).getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations'));
    expect(await screen.findByRole('link', { name: 'support.reply' })).toBeTruthy();
  });

  it('says what went wrong when the registry cannot be read, with Try again', async () => {
    let down = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/operation',
      reply: () => (down ? { status: 500, body: { error: { code: 'internal', message: 'The registry is down.' } } } : { body: objects().operation }),
    };
    const { user } = renderWithApp({ routes: [flaky, ...all()], hash: '#/operations' });
    expect(await screen.findByText(/The registry is down\./)).toBeTruthy();
    down = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('link', { name: 'support.reply' })).toBeTruthy();
  });

  it("opens the new operation's page after a create, once the list holds it, and lets the editor's toast say it", async () => {
    const { user, calls } = renderWithApp({ routes: all(), hash: '#/operations' });
    await user.click(await screen.findByRole('button', { name: 'New operation' }));
    const form = await newForm(user);
    await user.type(within(form).getByLabelText('Name'), 'support.summarize');
    await user.click(within(form).getByRole('combobox', { name: 'Group' }));
    await user.click(await within(form).findByRole('option', { name: /^support/ }));
    await user.click(within(form).getByRole('button', { name: REVIEW }));
    await within(form).findByText(/dry run/);
    await user.click(within(form).getByRole('button', { name: 'Create operation' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations/support.summarize'));
    expect(await screen.findByRole('heading', { level: 1, name: 'support.summarize' })).toBeTruthy();
    // The list waited for the new operation, so its page knows it.
    expect(screen.queryByText(/^No operation named/)).toBeNull();
    expect(toasts()).toEqual(['Created the operation support.summarize.']);
    expect(puts(calls).map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
  });

  it('starts a new operation in the group the list shows, from the header', async () => {
    const { user, calls } = renderWithApp({ routes: all(), hash: '#/operations?group=support' });
    await screen.findByRole('link', { name: 'support.reply' });
    await user.click(screen.getByRole('button', { name: 'New operation' }));
    const form = await newForm(user);
    await user.type(within(form).getByLabelText('Name'), 'support.next');
    await user.click(within(form).getByRole('button', { name: REVIEW }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    expect(JSON.parse(puts(calls)[0].body!)).toEqual({ spec: { group: 'support', type: 'chat' }, expected_version: 0 });
  });

  it("shows a new group's line once the list holds it", async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await user.click(await screen.findByRole('button', { name: 'New group' }));
    const form = await screen.findByRole('dialog', { name: 'New group' });
    await user.type(within(form).getByLabelText('Name'), 'billing');
    await user.click(within(form).getByRole('button', { name: REVIEW }));
    // A new group's review is titled by what is made.
    const review = await screen.findByRole('dialog', { name: 'Review the group' });
    await within(review).findByText(/dry run/);
    await user.click(within(review).getByRole('button', { name: 'Create group' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations?group=billing'));
    expect(await screen.findByRole('group', { name: 'Group billing' })).toBeTruthy();
    expect(await screen.findByText('No operations in this group yet')).toBeTruthy();
  });
});
