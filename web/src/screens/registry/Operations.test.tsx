// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The operations list as a list page: one toolbar over one table with a row per group, the status mark first, the
// numbers of the last 24 hours, a group's line when the list shows one group, the list's states, and a create that
// opens what it made.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { recent } from '../../shell/recent';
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

// day answers the query of the last 24 hours (calls, error rate, p95 and cost) for three of the four operations:
// support.draft had no call. week is the spend of the last 7 days, which the entity previews ask for: the list
// reads none of it.
const day: FixtureRoute = {
  method: 'POST', path: '/admin/v1/query',
  reply: () => ({
    body: {
      columns: [], filters: [], source: 'rollup', approximate: false,
      rows: [
        { keys: ['support.reply'], values: [1204, 0.048, 4100, 1142.33] },
        { keys: ['search.embed'], values: [455, 0, 6800, 177.87] },
        { keys: ['support.classify'], values: [24, 0.083, 420, 236.53] },
      ],
      totals: { keys: [], values: [1683, 0.036, 4100, 1556.73] },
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
// bands is what the group rows say, a group's name and how many of its operations the list shows, in words; names
// the rows' names, top to bottom. band is one group's row.
const bands = () => [...table().querySelectorAll('tr.dtbl-band')].map((b) => `${b.querySelector('.rg-band-n')?.textContent} ${b.querySelector('.rg-band-c')?.textContent}`);
const band = (g: string) => [...table().querySelectorAll<HTMLElement>('tr.dtbl-band')].find((b) => b.querySelector('.rg-band-n')?.textContent === g)!;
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

// newForm is the new operation's form once it is drawn, after a press has opened its dialog. The editor opens on
// the template step first: its "Empty operation" card leads to the form.
async function newForm(user: UserEvent): Promise<HTMLElement> {
  const start = await screen.findByRole('dialog', { name: /^New operation/ });
  await user.click(within(start).getByRole('button', { name: 'Empty operation' }));
  return waitFor(() => {
    const d = screen.getByRole('dialog', { name: /^New operation/ });
    if (!d.querySelector('fieldset.oe-fields')) throw new Error('The form is not drawn yet.');
    return d;
  });
}
const REVIEW = 'Review and create';

describe('the operations list', () => {
  it('has one toolbar over one table: the Types switch, the search, Add filter, Group by, the columns menu and the row height', async () => {
    renderWithApp({ routes: all(), hash: '#/operations?group=support&q=reply' });
    await screen.findByRole('link', { name: 'support.reply' });
    const bar = screen.getByRole('toolbar', { name: 'Operations' });
    expect((within(bar).getByRole('textbox', { name: 'Search operations' }) as HTMLInputElement).value).toBe('reply');
    // Thinking and Type start hidden, and the columns button says so.
    for (const name of ['Search help', 'Add filter', 'Group by: Group', 'Columns, 2 hidden', 'Row height: Comfortable']) {
      expect(within(bar).getByRole('button', { name })).toBeTruthy();
    }
    // The order every list's toolbar has: the scope switch first, then the search, Add filter, and this list's
    // Group by; the columns menu and the row height end it.
    const at = (el: Element) => [...bar.querySelectorAll('*')].indexOf(el);
    const order = [
      within(bar).getByRole('group', { name: 'Types' }), within(bar).getByRole('textbox', { name: 'Search operations' }),
      within(bar).getByRole('button', { name: 'Add filter' }), within(bar).getByRole('button', { name: 'Group by: Group' }),
      within(bar).getByRole('button', { name: 'Columns, 2 hidden' }),
    ].map(at);
    expect(order).toEqual([...order].sort((a, b) => a - b));
    expect(within(bar).getByRole('button', { name: 'Group by: Group' }).textContent).toBe('Group by: Group');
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
    // The four numbers are of one range, the one the two totals' headers name: no header names another.
    expect(heads()).toEqual(['Status', 'Name', '', 'Model', 'Vendors', 'Calls, 24 hours', 'p95', 'Error rate', 'Cost, 24 hours']);
    // Each is a number at the right, so no two headers meet at a left and a right edge.
    for (const name of ['Calls, 24 hours', 'p95', 'Error rate', 'Cost, 24 hours']) {
      expect(screen.getByRole('columnheader', { name }).classList.contains('r')).toBe(true);
    }
    // A right-aligned header draws its sort arrow first (the kit reverses the button's pieces), so a header with its
    // period is one piece: the name never lands after the period.
    for (const name of ['Calls, 24 hours', 'Cost, 24 hours']) {
      const press = screen.getByRole('columnheader', { name }).querySelector('.dtbl-sort') as HTMLElement;
      expect([...press.childNodes].filter((n) => n.nodeName !== 'svg').map((n) => n.textContent)).toEqual([name]);
    }
    expect(bands()).toEqual(['search 1 operation', 'spare 0 operations', 'support 3 operations']);
    expect(names()).toEqual(['search.embed', 'support.classify', 'support.draft', 'support.reply']);
    expect(footer()).toBe('4 operations');
    expect(table().classList.contains('sticky')).toBe(true);
    // The section's tab says how many operations the project has.
    expect(within(screen.getByRole('navigation', { name: 'Operations' })).getByRole('link', { name: 'Operations 4' })).toBeTruthy();
  });

  it('sums the shown rows in the footer: their groups, then their calls and their cost of the last 24 hours', async () => {
    renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(totals()).toBe('2 groups · 1,683 calls and $1,556.73 in the last 24 hours'));
    // One group: its line names it, so the footer does not count groups.
    window.location.hash = '#/operations?group=support';
    await waitFor(() => expect(totals()).toBe('1,228 calls and $1,378.86 in the last 24 hours'));
    expect(footer()).toBe('3 of 4 operations');
  });

  it('asks for the four numbers in one query of the last 24 hours, and reads no 7 days of spend for them', async () => {
    const { calls } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(value('support.reply', 'Cost, 24 hours')).toBe('$1,142.33'));
    const asked = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query').map((c) => JSON.parse(c.body!) as { measures: string[]; by: string[] });
    expect(asked).toHaveLength(1);
    expect([asked[0].measures, asked[0].by]).toEqual([['calls', 'error_rate', 'call_latency_p95_ms', 'cost_usd'], ['operation']]);
    expect(calls.filter((c) => c.path === '/admin/v1/spend')).toHaveLength(0);
  });

  it('leaves the sums out of the footer when the last 24 hours cannot be read', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no' } } }) };
    renderWithApp({ routes: [broken, week, ...serve(objects())], hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(mark('support.reply').getAttribute('aria-label')).toBe('The calls of the last 24 hours could not be read'));
    expect(totals()).toBe('2 groups');
  });

  it('marks each operation by its last 24 hours and says its calls, p95, error rate and cost, each a plain number', async () => {
    renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(mark('support.reply').getAttribute('aria-label')).toBe('Serving: 1,204 calls in the last 24 hours'));
    expect(mark('support.reply').getAttribute('data-tone')).toBe('ok');
    expect([mark('support.classify').getAttribute('aria-label'), mark('support.classify').getAttribute('data-tone')])
      .toEqual(['Failing: 8.3% of 24 calls failed in the last 24 hours', 'fail']);
    expect([mark('support.draft').getAttribute('aria-label'), mark('support.draft').getAttribute('data-tone')])
      .toEqual(['No calls in the last 24 hours', 'none']);
    expect(['Calls, 24 hours', 'p95', 'Error rate', 'Cost, 24 hours'].map((h) => value('support.reply', h))).toEqual(['1,204', '4.1 s', '4.8%', '$1,142.33']);
    // A measure is a chip only in a list of calls: here every number is plain, at the right.
    expect(table().querySelector('tbody td.r .chip')).toBeNull();
    for (const h of ['Calls, 24 hours', 'p95', 'Error rate', 'Cost, 24 hours']) expect(cell('support.reply', h).classList.contains('r')).toBe(true);
    // A p95 of 5 s or more is amber and says why, an error rate from 5% up is red; nothing else has a color.
    const slow = cell('search.embed', 'p95').querySelector('.rg-slow') as HTMLElement;
    expect([slow.textContent, slow.getAttribute('title')]).toEqual(['6.8 s', 'Slow: a p95 of 5.0 s or more']);
    expect(cell('support.reply', 'p95').querySelector('.rg-slow')).toBeNull();
    expect(cell('support.classify', 'Error rate').querySelector('.dtbl-bad')?.textContent).toBe('8.3%');
    expect(cell('support.reply', 'Error rate').querySelector('.dtbl-bad')).toBeNull();
    // No call: a zero, no cost, and no p95 or rate to say.
    expect(['Calls, 24 hours', 'p95', 'Error rate', 'Cost, 24 hours'].map((h) => value('support.draft', h))).toEqual(['0', '–', '–', '$0.00']);
  });

  it('keeps the list when the last 24 hours cannot be read: the mark says so and the cells are empty', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no' } } }) };
    renderWithApp({ routes: [broken, week, ...serve(objects())], hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(mark('support.reply').getAttribute('aria-label')).toBe('The calls of the last 24 hours could not be read'));
    expect(['Calls, 24 hours', 'p95', 'Error rate', 'Cost, 24 hours'].map((h) => value('support.reply', h))).toEqual(['–', '–', '–', '–']);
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

  it("heads each group with its name, a link to the group, how many operations it holds and what the group sets", async () => {
    renderWithApp({ routes: all(), hash: '#/operations?type=chat' });
    await screen.findByRole('link', { name: 'support.reply' });
    const support = band('support');
    // The name opens the list on the group, where its Edit group and Rename group are, and keeps the rest of the filter.
    const link = within(support).getByRole('link', { name: 'support' });
    expect(link.getAttribute('href')).toBe('#/operations?type=chat&group=support');
    expect(support.querySelector('.rg-band-c')?.textContent).toBe('3 operations');
    // What the group sets is one quiet line in its row, as its line over the list says it: no hover is needed to read it.
    expect(support.querySelector('.rg-band-set')?.textContent).toBe('Model small-1');
    expect(support.querySelector('.rg-band-set')?.getAttribute('title')).toBeNull();
    // The kit's bare count is not drawn: the row says the noun.
    expect(support.querySelector('.dtbl-band-n')).toBeNull();
    // A group only its operations name sets nothing, and says nothing of it.
    window.location.hash = '#/operations';
    await screen.findByRole('link', { name: 'search.embed' });
    expect(band('search').querySelector('.rg-band-c')?.textContent).toBe('1 operation');
    expect(band('search').querySelector('.rg-band-set')).toBeNull();
  });

  it('keeps the sort in the address, as the trace list does: Back and a shared link hold it, and by name is no order', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(value('support.reply', 'Calls, 24 hours')).toBe('1,204'));
    const sorted = (header: string) => screen.getByRole('columnheader', { name: header }).getAttribute('aria-sort');
    expect(sorted('Name')).toBe('ascending');
    await user.click(screen.getByRole('button', { name: 'Calls, 24 hours' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations?order=-calls'));
    expect(sorted('Calls, 24 hours')).toBe('descending');
    await user.click(screen.getByRole('button', { name: 'Calls, 24 hours' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations?order=calls'));
    expect(sorted('Calls, 24 hours')).toBe('ascending');
    // A filter keeps the order, and the order keeps the filter.
    await user.click(screen.getByRole('button', { name: 'Group by: Group' }));
    await user.click(within(await screen.findByRole('menu', { name: 'Group by' })).getByRole('menuitem', { name: 'support, 3 operations' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations?order=calls&group=support'));
    expect(names()).toEqual(['support.draft', 'support.classify', 'support.reply']);
    await user.click(screen.getByRole('button', { name: 'Cost, 24 hours' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations?order=-cost&group=support'));
    // By name, A first, is the list as it opens: the address says no order.
    await user.click(screen.getByRole('button', { name: 'Name' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations?group=support'));
    await user.click(screen.getByRole('button', { name: 'Name' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations?group=support&order=-name'));
    expect(names()).toEqual(['support.reply', 'support.draft', 'support.classify']);
  });

  it('opens in the order the address names, and by name for an order it does not know', async () => {
    renderWithApp({ routes: all(), hash: '#/operations?order=-cost' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(value('support.reply', 'Cost, 24 hours')).toBe('$1,142.33'));
    expect(names()).toEqual(['search.embed', 'support.reply', 'support.classify', 'support.draft']);
    expect(screen.getByRole('columnheader', { name: 'Cost, 24 hours' }).getAttribute('aria-sort')).toBe('descending');
    // Typing a search keeps the order.
    window.location.hash = '#/operations?order=-cost&q=support';
    await waitFor(() => expect(names()).toEqual(['support.reply', 'support.classify', 'support.draft']));
    window.location.hash = '#/operations?order=-errors';
    await waitFor(() => expect(names()).toEqual(['search.embed', 'support.classify', 'support.draft', 'support.reply']));
    expect(screen.getByRole('columnheader', { name: 'Name' }).getAttribute('aria-sort')).toBe('ascending');
  });

  it('sorts inside each group, a number highest first, and never mixes two groups', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(value('support.reply', 'Calls, 24 hours')).toBe('1,204'));
    await user.click(screen.getByRole('button', { name: 'Calls, 24 hours' }));
    expect(names()).toEqual(['search.embed', 'support.reply', 'support.classify', 'support.draft']);
    await user.click(screen.getByRole('button', { name: 'Calls, 24 hours' }));
    expect(names()).toEqual(['search.embed', 'support.draft', 'support.classify', 'support.reply']);
    expect(bands()).toEqual(['search 1 operation', 'spare 0 operations', 'support 3 operations']);
    await user.click(screen.getByRole('button', { name: 'Name' }));
    expect(names()).toEqual(['search.embed', 'support.classify', 'support.draft', 'support.reply']);
  });

  it('says where each cell goes in a phone row of two lines: the cost ends the first, and the second holds the model, the vendors, three numbers and the tags', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(value('support.reply', 'Cost, 24 hours')).toBe('$1,142.33'));
    await showColumns(user, 'Thinking', 'Type');
    // Only the two columns that start hidden are left off a phone: its row keeps the vendors and the tags.
    expect([...table().querySelectorAll('thead th.hide-phone')].map((h) => h.textContent)).toEqual(['Thinking', 'Type']);
    expect(row('support.reply').querySelector('td.dtbl-aside .dtbl-v')?.textContent).toBe('$1,142.33');
    // The vendors are the one cell of the line that shows its header before it ("Vendors fake-a"): each number is
    // followed by its noun instead (operations.css), which a singular keeps right.
    expect([...row('support.reply').querySelectorAll('td.dtbl-named:not(.hide-phone) .dtbl-lbl')].map((l) => l.textContent)).toEqual(['Vendors']);
    expect(cell('support.reply', 'Vendors').classList.contains('hide-phone')).toBe(false);
    expect(within(cell('support.reply', 'Vendors')).getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
    // The A/B and Sensitive tags are in the row on a phone too; a row with neither has an empty span, which the
    // sheet leaves out there.
    expect(within(row('support.reply')).getByText('A/B').closest('td')?.classList.contains('hide-phone')).toBe(false);
    expect(within(row('support.draft')).getByText('Sensitive').closest('td')?.classList.contains('hide-phone')).toBe(false);
    expect(row('support.classify').querySelector('.rg-flags')?.childNodes).toHaveLength(0);
    expect(row('support.reply').querySelector('.rg-n-p95')?.getAttribute('data-unit')).toBe('p95');
    expect(row('support.reply').querySelector('.rg-n-calls')?.getAttribute('data-unit')).toBe('calls');
    expect(row('support.reply').querySelector('.rg-n-errors')?.getAttribute('data-unit')).toBe('errors');
    // Where the model comes from is left off a phone too: the model's tag says the model.
    expect(row('support.classify').querySelector('.rg-model .rg-src')?.classList.contains('hide-phone')).toBe(true);
  });

  it('hides a column from the columns menu and sets the row height, and keeps both for the list', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await user.click(screen.getByRole('button', { name: 'Columns, 2 hidden' }));
    const menu = await screen.findByRole('dialog', { name: 'Columns' });
    // The status and the name always show. The flags column has no header: the menu names it Flags.
    expect([...menu.querySelectorAll('label.cols-row')].map((l) => [l.textContent, (l.querySelector('input') as HTMLInputElement).disabled])).toEqual([
      ['Status', true], ['Name', true], ['Flags', false], ['Model', false], ['Vendors', false], ['Thinking', false], ['Type', false],
      ['Calls, 24 hours', false], ['p95, 24 hours', false], ['Error rate, 24 hours', false], ['Cost, 24 hours', false],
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

  it('lists every group under Group by, and shows one with its line: what it sets, Edit group and Rename group', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    expect(screen.queryByRole('group', { name: /^Group / })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Group by: Group' }));
    const menu = await screen.findByRole('menu', { name: 'Group by' });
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
    // The empty group's own New operation is the page's one filled button, with its plus. The header's would open
    // the same form on the same group, so it is not drawn a second time; New group stays there.
    expect([add.textContent, add.className]).toEqual(['New operation', 'btn pri']);
    expect(add.firstElementChild?.tagName.toLowerCase()).toBe('svg');
    expect(headerButtons().map((b) => b.textContent)).toEqual(['New group']);
    expect([...document.querySelectorAll('.rg .btn.pri')]).toEqual([add]);
    await user.click(add);
    const form = await newForm(user);
    await user.type(within(form).getByLabelText('Name'), 'spare.first');
    await user.click(within(form).getByRole('button', { name: REVIEW }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    expect(puts(calls)[0].path).toBe('/admin/v1/objects/operation/spare.first');
    expect(JSON.parse(puts(calls)[0].body!)).toEqual({ spec: { group: 'spare', type: 'chat' }, expected_version: 0 });
  });

  it('puts New group, then New operation as the one filled button, in the header of a project with operations', async () => {
    renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    expect(headerButtons().map((b) => b.textContent)).toEqual(['New group', 'New operation']);
    expect(headerButtons().map((b) => b.classList.contains('pri'))).toEqual([false, true]);
    expect(document.querySelectorAll('.rg .btn.pri')).toHaveLength(1);
  });

  it('greets a project with nothing in it with the empty state alone: the filled New operation, the quiet quickstart link, and no toolbar', async () => {
    const { user } = renderWithApp({ routes: [...use(), ...serve({})], hash: '#/operations' });
    const empty = (await screen.findByText('No operations yet')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent)
      .toBe('The gateway registers an operation on its first call. Add one first to set its model before that call.');
    // The kit's empty state: one filled button with its plus, then one quiet link, which leaves the app.
    const actions = [...empty.querySelectorAll('.empty-a > *')];
    expect(actions.map((a) => [a.tagName.toLowerCase(), a.textContent, a.className])).toEqual([
      ['button', 'New operation', 'btn pri'], ['a', 'Read the quickstart', 'qlink'],
    ]);
    expect(actions[0].firstElementChild?.tagName.toLowerCase()).toBe('svg');
    expect([actions[1].getAttribute('target'), actions[1].getAttribute('href')]).toEqual(['_blank', 'https://github.com/Ken-Technology/bobr/blob/main/docs/quickstart.md']);
    // The header's New operation would open the same form, so the page has one filled button; New group stays.
    expect(headerButtons().map((b) => b.textContent)).toEqual(['New group']);
    expect([...document.querySelectorAll('.rg .btn.pri')]).toEqual([actions[0]]);
    // Nothing to search, filter or group: the toolbar is not drawn.
    expect(screen.queryByRole('toolbar', { name: 'Operations' })).toBeNull();
    expect(screen.queryByRole('textbox', { name: 'Search operations' })).toBeNull();
    expect(footer()).toBeUndefined();
    await user.click(actions[0] as HTMLElement);
    expect(await screen.findByRole('dialog', { name: /^New operation/ })).toBeTruthy();
  });

  it('keeps the toolbar on a project with a group and no operation: Group by is the way to the group', async () => {
    const { user } = renderWithApp({ routes: [...use(), ...serve({ group: objects().group })], hash: '#/operations' });
    const empty = (await screen.findByText('No operations yet')).closest('.empty') as HTMLElement;
    expect(within(empty).getByRole('button', { name: 'New operation' }).className).toBe('btn pri');
    expect(headerButtons().map((b) => b.textContent)).toEqual(['New group']);
    // No operation has a type, so the switch is not drawn.
    expect(screen.queryByRole('group', { name: 'Types' })).toBeNull();
    await user.click(within(screen.getByRole('toolbar', { name: 'Operations' })).getByRole('button', { name: 'Group by: Group' }));
    await user.click(within(await screen.findByRole('menu', { name: 'Group by' })).getByRole('menuitem', { name: 'spare, 0 operations' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations?group=spare'));
    expect(line('spare')).toBeTruthy();
  });

  it('switches the list to one type from the Types switch, which writes the filter the address holds', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    const types = screen.getByRole('group', { name: 'Types' });
    // Each type the project's operations have, with how many.
    expect(within(types).getAllByRole('button').map((b) => b.textContent)).toEqual(['All 4', 'Chat 3', 'Embedding 1']);
    await user.click(within(types).getByRole('button', { name: 'Embedding 1' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations?type=embedding'));
    expect(names()).toEqual(['search.embed']);
    // The switch shows the term, so the filter draws no chip for it.
    expect(screen.queryByRole('button', { name: /^Remove filter: Type/ })).toBeNull();
    expect(within(screen.getByRole('group', { name: 'Types' })).getByRole('button', { name: 'Embedding 1' }).getAttribute('aria-pressed')).toBe('true');
    await user.click(within(screen.getByRole('group', { name: 'Types' })).getByRole('button', { name: 'All 4' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations'));
    expect(names()).toHaveLength(4);
  });

  it('heads the rows by model, by type or by nothing from Group by, and keeps the choice in the address', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    const pick = async (from: string, to: string) => {
      await user.click(screen.getByRole('button', { name: `Group by: ${from}` }));
      await user.click(within(await screen.findByRole('menu', { name: 'Group by' })).getByRole('menuitemradio', { name: to }));
    };
    await pick('Group', 'Model');
    await waitFor(() => expect(window.location.hash).toBe('#/operations?by=model'));
    // support.classify takes its group's model, small-1; a model's and a family's row is the kit's link to its page.
    expect(bands()).toEqual(['large-1 1 operation', 'small-1 2 operations', 'swift 1 operation']);
    expect(names()).toEqual(['support.reply', 'search.embed', 'support.classify', 'support.draft']);
    expect(within(band('large-1')).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
    expect(within(band('swift')).getByRole('link', { name: 'swift' }).getAttribute('href')).toBe('#/families/swift');
    // The footer counts groups only when the rows are headed by group.
    await waitFor(() => expect(totals()).toBe('1,683 calls and $1,556.73 in the last 24 hours'));
    await pick('Model', 'Type');
    await waitFor(() => expect(window.location.hash).toBe('#/operations?by=type'));
    expect(bands()).toEqual(['Chat 3 operations', 'Embedding 1 operation']);
    await pick('Type', 'None');
    await waitFor(() => expect(window.location.hash).toBe('#/operations?by=none'));
    expect(bands()).toEqual([]);
    expect(names()).toEqual(['search.embed', 'support.classify', 'support.draft', 'support.reply']);
    // By group is the list as it opens: the address says no grouping. A filter keeps the grouping.
    await pick('None', 'Group');
    await waitFor(() => expect(window.location.hash).toBe('#/operations'));
    expect(bands()).toEqual(['search 1 operation', 'spare 0 operations', 'support 3 operations']);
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
    // A page that said its object is not there is dropped from Recently viewed; this one never said it.
    await waitFor(() => expect(recent('demo', 'ana@example.com')[0]).toMatchObject({ href: '#/operations/support.summarize', label: 'support.summarize' }));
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
