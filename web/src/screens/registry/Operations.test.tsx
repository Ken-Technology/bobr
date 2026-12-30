// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The operations list as a list page: one toolbar over one table with a row per group, the status mark first, the
// numbers of the last 24 hours, Group by, a group's line when the list shows one group, the list's states, and a
// create that opens what it made.
import { describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { recent } from '../../shell/recent';
import { renderWithApp } from '../../test/render';
import { windowOf } from '../../test/window';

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

// day answers the query of the last 24 hours, for three of the four operations: support.draft had no call.
const day: FixtureRoute = {
  method: 'POST', path: '/admin/v1/query',
  reply: () => ({
    body: {
      columns: [], filters: [], source: 'rollup', approximate: false,
      rows: [
        { keys: ['support.reply'], values: [1204, 0.048, 4100, 142.33] },
        { keys: ['search.embed'], values: [455, 0, 6800, 17.87] },
        { keys: ['support.classify'], values: [24, 0.083, 420, 36.53] },
      ],
      totals: { keys: [], values: [1683, 0.036, 4100, 196.73] },
    },
  }),
};
const all = (store: Objects = objects()): FixtureRoute[] => [day, ...serve(store)];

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
const NUMBERS = ['Calls, 24 hours', 'p95', 'Error rate', 'Cost, 24 hours'];

describe('the operations list', () => {
  it('leaves the vendors to the operation\'s page under 1280px, and keeps every number', async () => {
    const w = windowOf(1280);
    try {
      renderWithApp({ routes: all(), hash: '#/operations' });
      await screen.findByRole('link', { name: 'support.reply' });
      const whole = heads();
      expect(whole).toContain('Vendors');
      w.resize(1279);
      expect(heads()).toEqual(whole.filter((h) => h !== 'Vendors'));
      w.resize(1024);
      expect(heads()).toEqual(whole.filter((h) => h !== 'Vendors'));
      w.resize(1280);
      expect(heads()).toEqual(whole);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('has one toolbar over one table: the types, the search, Add filter, Group by, the columns menu and the row height', async () => {
    renderWithApp({ routes: all(), hash: '#/operations?group=support&q=reply' });
    await screen.findByRole('link', { name: 'support.reply' });
    const bar = screen.getByRole('toolbar', { name: 'Operations' });
    expect((within(bar).getByRole('textbox', { name: 'Search operations' }) as HTMLInputElement).value).toBe('reply');
    // Thinking and Type start hidden, and the columns button says so.
    for (const name of ['Search help', 'Add filter', 'Group by: Group', 'Columns, 2 hidden', 'Row height: Comfortable']) {
      expect(within(bar).getByRole('button', { name })).toBeTruthy();
    }
    // The order every list's toolbar has: the scope switch first, then the search, Add filter and the view's choice.
    const inOrder = [within(bar).getByRole('group', { name: 'Types' }), within(bar).getByRole('textbox', { name: 'Search operations' }),
      within(bar).getByRole('button', { name: 'Add filter' }), within(bar).getByRole('button', { name: 'Group by: Group' })];
    for (const [i, el] of inOrder.entries()) {
      if (i > 0) expect(inOrder[i - 1].compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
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
    expect(heads()).toEqual(['Status', 'Name', '', 'Model', 'Vendors', 'Calls, 24 hours', 'p95', 'Error rate', 'Cost, 24 hours']);
    // A right-aligned header draws its sort arrow first (the kit reverses the button's pieces), so a header with its
    // period is one piece: the name never lands after the period.
    for (const name of ['Calls, 24 hours', 'Cost, 24 hours']) {
      const press = screen.getByRole('columnheader', { name }).querySelector('.dtbl-sort') as HTMLElement;
      expect([...press.childNodes].filter((n) => n.nodeName !== 'svg').map((n) => n.textContent)).toEqual([name]);
    }
    expect(bands()).toEqual(['search 1 operation', 'spare 0 operations', 'support 3 operations']);
    expect(names()).toEqual(['search.embed', 'support.classify', 'support.draft', 'support.reply']);
    // The count says how many groups the rows are in: a group with no operation has a row and is not one of them.
    expect(footer()).toBe('4 operations in 2 groups');
    expect(table().classList.contains('sticky')).toBe(true);
    // The section's tab says how many operations the project has.
    expect(within(screen.getByRole('navigation', { name: 'Operations' })).getByRole('link', { name: 'Operations 4' })).toBeTruthy();
  });

  it('switches the types first in the toolbar, and keeps the type in the address with the rest of the filter', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations?group=support' });
    await screen.findByRole('link', { name: 'support.reply' });
    const types = screen.getByRole('group', { name: 'Types' });
    // Only the types the project has, each with how many operations it has.
    expect(within(types).getAllByRole('button').map((b) => b.textContent?.replace(/\s/g, ''))).toEqual(['All4', 'Chat3', 'Embedding1']);
    expect(within(types).getByRole('button', { name: /^All/ }).getAttribute('aria-pressed')).toBe('true');
    await user.click(within(types).getByRole('button', { name: /^Embedding/ }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations?type=embedding&group=support'));
    // The switch says the type, so no chip says it a second time.
    expect(screen.queryByRole('button', { name: /^Remove filter: Type/ })).toBeNull();
    await user.click(within(types).getByRole('button', { name: /^All/ }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations?group=support'));
  });

  it('on a phone the Filters button counts the type the switch holds, which has no chip, and Clear filters takes it away', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ routes: all(), hash: '#/operations?type=embedding' });
      await user.click(await screen.findByRole('button', { name: 'Filters, 1 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      expect(within(within(sheet).getByRole('group', { name: 'Types' })).getByRole('button', { name: /^Embedding/ }).getAttribute('aria-pressed')).toBe('true');
      expect(sheet.querySelectorAll('.fchip')).toHaveLength(0);
      await user.click(within(sheet).getByRole('button', { name: 'Clear filters' }));
      await waitFor(() => expect(window.location.hash).toBe('#/operations'));
      expect(screen.getByRole('button', { name: 'Filters', hidden: true }).textContent).toBe('Filters');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('on a phone the Filters button counts a type the switch cannot show once, as the chip it is', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ routes: all(), hash: '#/operations?type=image' });
      await user.click(await screen.findByRole('button', { name: 'Filters, 1 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      expect(sheet.querySelectorAll('.fchip')).toHaveLength(1);
      expect(within(sheet).getByRole('button', { name: 'Remove filter: Type is Image' })).toBeTruthy();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('says a type of the address the project has no operation of as a chip, as the switch has no option for it', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations?type=image' });
    await screen.findByText('No operations match');
    await user.click(screen.getByRole('button', { name: 'Remove filter: Type is Image' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations'));
    expect(await screen.findByRole('link', { name: 'support.reply' })).toBeTruthy();
  });

  it("groups the rows by the first part of their name, by model or by type, or not at all, and keeps it in the address", async () => {
    const store = objects();
    store.operation.push(obj('operation', 'translate', { group: 'support', type: 'chat', settings: { model: 'gone-1' } }));
    const { user } = renderWithApp({ routes: all(store), hash: '#/operations?order=-calls' });
    await screen.findByRole('link', { name: 'support.reply' });
    const pick = async (from: string, to: string) => {
      await user.click(screen.getByRole('button', { name: `Group by: ${from}` }));
      const menu = await screen.findByRole('menu', { name: 'Group by' });
      expect(within(menu).getAllByRole('menuitemradio').map((m) => m.textContent)).toEqual(['Group', 'Prefix', 'Model', 'Type', 'None']);
      await user.click(within(menu).getByRole('menuitemradio', { name: to }));
    };
    await pick('Group', 'Prefix');
    await waitFor(() => expect(window.location.hash).toBe('#/operations?order=-calls&by=prefix'));
    // A name with no dot has no prefix, and its group comes last.
    expect(bands()).toEqual(['search 1 operation', 'support 3 operations', 'No prefix 1 operation']);
    expect(names()).toEqual(['search.embed', 'support.reply', 'support.classify', 'support.draft', 'translate']);
    // The footer counts groups only while the rows are headed by them, so no two counts of "groups" disagree.
    expect([footer(), totals()]).toEqual(['5 operations', '1,683 calls and $196.73 in the last 24 hours.']);
    await pick('Prefix', 'Model');
    // support.classify takes its group's model; a model the registry has is a link in its row, as it is everywhere.
    await waitFor(() => expect(bands()).toEqual(['gone-1 1 operation', 'large-1 1 operation', 'small-1 2 operations', 'swift 1 operation']));
    expect(within(band('small-1')).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
    await pick('Model', 'Type');
    await waitFor(() => expect(bands()).toEqual(['Chat 4 operations', 'Embedding 1 operation']));
    // A filter keeps the grouping.
    window.location.hash = '#/operations?by=type&type=chat';
    await waitFor(() => expect(bands()).toEqual(['Chat 4 operations']));
    await pick('Type', 'None');
    await waitFor(() => expect(window.location.hash).toBe('#/operations?by=none&type=chat'));
    expect(bands()).toEqual([]);
    // By group is how the list opens: it writes nothing.
    await pick('None', 'Group');
    await waitFor(() => expect(window.location.hash).toBe('#/operations?type=chat'));
    expect(bands()).toEqual(['support 4 operations']);
  });

  it('sums the shown rows in the footer: their groups, and their calls and cost of the last 24 hours', async () => {
    renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    // Plain sentences: the count with its groups, then the calls and the cost.
    await waitFor(() => expect(totals()).toBe('1,683 calls and $196.73 in the last 24 hours.'));
    expect(footer()).toBe('4 operations in 2 groups');
    // One group: its line names it, so the footer does not count groups.
    window.location.hash = '#/operations?group=support';
    await waitFor(() => expect(totals()).toBe('1,228 calls and $178.86 in the last 24 hours.'));
    expect(footer()).toBe('3 of 4 operations');
    // A list another filter narrowed counts its rows of the whole, and says their groups in a sentence of its own.
    window.location.hash = '#/operations?q=support';
    await waitFor(() => expect(footer()).toBe('3 of 4 operations'));
    expect(totals()).toBe('1 group. 1,228 calls and $178.86 in the last 24 hours.');
  });

  it('says in the footer what the 24 hours hold beside the operations listed, so a model\'s calls are never more than the footer says', async () => {
    // The answer's totals hold 52 calls and $1.25 more than its rows: calls under a name the project has no operation
    // for (ingested from an app's own spans, or made before an operation was deleted). A model's card counts them.
    const more: FixtureRoute = {
      ...day,
      reply: () => ({
        body: {
          columns: [], filters: [], source: 'rollup', approximate: false,
          rows: [
            { keys: ['support.reply'], values: [1204, 0.048, 4100, 142.33] },
            { keys: ['search.embed'], values: [455, 0, 6800, 17.87] },
            { keys: ['support.classify'], values: [24, 0.083, 420, 36.53] },
            { keys: ['shop-api.chat'], values: [52, 0, 900, 1.25] },
          ],
          totals: { keys: [], values: [1735, 0.035, 4100, 197.98] },
        },
      }),
    };
    renderWithApp({ routes: [more, ...serve(objects())], hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    // A short second sentence, only when there are such calls.
    await waitFor(() => expect(totals()).toBe('1,683 calls and $196.73 in the last 24 hours. 52 more calls came under other names.'));
    expect(footer()).toBe('4 operations in 2 groups');
    // A filtered list sums its rows alone: what it leaves out is no news.
    window.location.hash = '#/operations?group=support';
    await waitFor(() => expect(totals()).toBe('1,228 calls and $178.86 in the last 24 hours.'));
  });

  it('leaves the calls and the cost out of the footer when the last 24 hours cannot be read', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no' } } }) };
    renderWithApp({ routes: [broken, ...serve(objects())], hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    // The count keeps its groups, and no sentence follows it.
    await waitFor(() => expect(footer()).toBe('4 operations in 2 groups'));
    expect(totals()).toBeUndefined();
  });

  it("marks each operation by its last 24 hours and says its calls, p95, error rate and cost of the same range", async () => {
    renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(mark('support.reply').getAttribute('aria-label')).toBe('Serving: 1,204 calls in the last 24 hours'));
    expect(mark('support.reply').getAttribute('data-tone')).toBe('ok');
    expect([mark('support.classify').getAttribute('aria-label'), mark('support.classify').getAttribute('data-tone')])
      .toEqual(['Failing: 8.3% of 24 calls failed in the last 24 hours', 'fail']);
    expect([mark('support.draft').getAttribute('aria-label'), mark('support.draft').getAttribute('data-tone')])
      .toEqual(['No calls in the last 24 hours', 'none']);
    expect(['Calls, 24 hours', 'p95', 'Error rate'].map((h) => value('support.reply', h))).toEqual(['1,204', '4.1\u00a0s', '4.8%']);
    await waitFor(() => expect(value('support.reply', 'Cost, 24 hours')).toBe('$142.33'));
    // A p95 from 5 s up is the row's state, said once: amber on its mark and on its chip. An error rate from 5% up is
    // red, on the mark and in the number. Nothing else is tinted, so no row opens green and ends red.
    expect([mark('search.embed').getAttribute('aria-label'), mark('search.embed').getAttribute('data-tone')])
      .toEqual(['Slow: a p95 of 6.8\u00a0s over 455 calls in the last 24 hours', 'warn']);
    expect(cell('search.embed', 'p95').querySelector('.chip')?.className).toBe('chip warn rg-p95');
    expect(cell('support.reply', 'p95').querySelector('.chip')?.className).toBe('chip rg-p95');
    expect(cell('support.classify', 'Error rate').querySelector('.dtbl-bad')?.textContent).toBe('8.3%');
    expect(cell('support.reply', 'Error rate').querySelector('.dtbl-bad')).toBeNull();
    expect(table().querySelectorAll('.dtbl-bad, .chip.fail, .chip.warn')).toHaveLength(2);
    // No call: it cost nothing, and there is no p95 or rate to say.
    expect(NUMBERS.map((h) => value('support.draft', h))).toEqual(['0', '–', '–', '$0.00']);
  });

  it('draws the p95 as the measure chip with the clock, and the counts and the money plain, all at the right', async () => {
    renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(value('support.reply', 'p95')).toBe('4.1\u00a0s'));
    for (const h of NUMBERS) {
      expect([h, cell('support.reply', h).classList.contains('r'), cell('support.reply', h).querySelector('.chip') !== null]).toEqual([h, true, h === 'p95']);
    }
    expect(cell('support.reply', 'p95').querySelector('.chip > svg')).toBeTruthy();
  });

  it("counts an operation's calls made under a name it had: its row sums the rows of its names", async () => {
    // support.draft was support.compose until today, and has had no call since.
    const store = objects();
    store.operation = store.operation.map((o) => (o.name === 'support.draft' ? { ...o, former_names: ['support.compose'] } : o));
    const renamed: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: () => ({
        body: {
          columns: [], filters: [], source: 'rollup', approximate: false,
          rows: [{ keys: ['support.reply'], values: [1204, 0.048, 4100, 142.33] }, { keys: ['support.compose'], values: [40, 0, 800, 1.25] }],
          totals: { keys: [], values: [1244, 0.046, 4100, 143.58] },
        },
      }),
    };
    renderWithApp({ routes: [renamed, ...serve(store)], hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.draft' });
    await waitFor(() => expect(mark('support.draft').getAttribute('aria-label')).toBe('Serving: 40 calls in the last 24 hours'));
    expect(['Calls, 24 hours', 'p95', 'Error rate'].map((h) => value('support.draft', h))).toEqual(['40', '800\u00a0ms', '0%']);
  });

  it('keeps the list when the last 24 hours cannot be read: the mark says so and the cells are empty', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no' } } }) };
    renderWithApp({ routes: [broken, ...serve(objects())], hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(mark('support.reply').getAttribute('aria-label')).toBe('The calls of the last 24 hours could not be read'));
    expect(NUMBERS.map((h) => value('support.reply', h))).toEqual(['–', '–', '–', '–']);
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
    // Where the model comes from is no second line under the tag: a screen reader hears it after the tag, and the
    // tag's card says it (below). A family's tag has no card, so its tooltip does.
    const from = within(row('support.classify')).getByText('from group');
    expect([from.className, from.previousElementSibling?.className, from.parentElement?.className]).toEqual(['sr', 'chip ol', 'rg-model']);
    expect(within(row('search.embed')).queryByText(/^from /)).toBeNull();
    expect(family.getAttribute('title')).toBe('Family swift');
    const ab = within(row('support.reply')).getByText('A/B');
    expect([ab.className, ab.getAttribute('title')]).toEqual(['chip sm', 'Runs an A/B test']);
    const sensitive = within(row('support.draft')).getByText('Sensitive');
    expect([sensitive.className, sensitive.getAttribute('title')]).toEqual(['chip sm', "bobr stores no text of this operation's calls"]);
    expect(row('support.classify').querySelector('.rg-flags')?.textContent).toBe('');
    // A vendor is its tag too, tier by tier in route order, as the Models list draws a route.
    const vendor = within(row('support.reply')).getByRole('link', { name: 'fake-a' });
    expect([vendor.className, vendor.getAttribute('href')]).toEqual(['chip ol', '#/vendors/fake-a']);
  });

  it("opens the registry's card from a model's tag: the last 24 hours as chips, and where the operation takes the model from", async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await user.hover(within(row('support.classify')).getByRole('link', { name: 'small-1' }));
    const card = await screen.findByRole('dialog', { name: 'Model small-1' });
    await waitFor(() => expect(card.textContent).toContain('The operation takes this model from its group.'));
    expect(within(card).getByRole('link', { name: 'Calls, last 24 hours' })).toBeTruthy();
    expect(card.textContent).not.toContain('7 days');
  });

  it('draws the vendors of a route with an arrow between its tiers', async () => {
    const store = objects();
    store.model[0] = obj('model', 'large-1', {
      types: ['chat'], price: { input: 3, output: 15 },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a' }, { vendor: 'fake-b', vendor_model: 'b' }] }, { vendors: [{ vendor: 'fake-c', vendor_model: 'c' }] }],
    });
    renderWithApp({ routes: all(store), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    expect([...row('support.reply').querySelectorAll('.rv-tier')].map((t) => [...t.querySelectorAll('a')].map((a) => a.textContent))).toEqual([['fake-a', 'fake-b'], ['fake-c']]);
    // The arrow is the kit's icon, named for a screen reader, not a text glyph.
    const then = row('support.reply').querySelectorAll('.rv-then');
    expect([then.length, then[0].getAttribute('aria-label'), then[0].textContent, then[0].querySelector('svg.i') !== null]).toEqual([1, 'then', '', true]);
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
    expect(within(support).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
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
    await waitFor(() => expect(value('support.reply', 'Cost, 24 hours')).toBe('$142.33'));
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

  it('says where each cell goes in a phone row: the flags and the cost on the name line, then the model and the vendors, then three numbers', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await waitFor(() => expect(value('support.reply', 'Cost, 24 hours')).toBe('$142.33'));
    await showColumns(user, 'Thinking', 'Type');
    // Only the two columns that start hidden are left off a phone.
    expect([...table().querySelectorAll('thead th.hide-phone')].map((h) => h.textContent)).toEqual(['Thinking', 'Type']);
    expect(cell('support.reply', 'Vendors').textContent).toContain('fake-a');
    expect(row('support.reply').querySelector('.rg-flags')?.textContent).toBe('A/B');
    expect(row('support.reply').querySelector('.rg-flags')?.closest('td')?.classList.contains('hide-phone')).toBe(false);
    expect(row('support.reply').querySelector('td.dtbl-aside .dtbl-v')?.textContent).toBe('$142.33');
    // No cell is a line of its own with the table's label: every number carries its own for the card (operations.css):
    // the calls, the p95's chip and the error rate on its last line, and the cost at the end of its first.
    expect(row('support.reply').querySelectorAll('td.dtbl-named:not(.hide-phone)')).toHaveLength(0);
    expect([...row('support.reply').querySelectorAll('.rg-n, .rg-lab')].map((n) => [n.getAttribute('data-label'), n.textContent]))
      .toEqual([['Calls, 24 hours', '1,204'], ['p95', '4.1\u00a0s'], ['Errors', '4.8%'], ['Cost', '$142.33']]);
    expect(row('support.reply').querySelector('.rg-lab[data-label="p95"] > .chip')?.className).toBe('chip rg-p95');
    // The cost is a plain number, a total of money: no chip.
    expect(row('support.reply').querySelector('td.dtbl-aside .chip')).toBeNull();
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const phone = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/operations.css`, 'utf8').split('@media (max-width:767px)')[1];
    expect(phone).toContain('.rg :is(.rg-n,.rg-lab)::before{content:attr(data-label) " ";');
  });

  it('hides a column from the columns menu and sets the row height, and keeps both for the list', async () => {
    const { user } = renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await user.click(screen.getByRole('button', { name: 'Columns, 2 hidden' }));
    const menu = await screen.findByRole('dialog', { name: 'Columns' });
    // The status and the name always show. The flags column has no header: the menu names it Flags.
    expect([...menu.querySelectorAll('label.cols-row')].map((l) => [l.textContent, (l.querySelector('input') as HTMLInputElement).disabled])).toEqual([
      ['Status', true], ['Name', true], ['Flags', false], ['Model', false], ['Vendors', false], ['Thinking', false], ['Type', false],
      ['Calls, 24 hours', false], ['p95', false], ['Error rate', false], ['Cost, 24 hours', false],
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

  it('puts New group, then New operation as the one filled button, in the header of a list with operations', async () => {
    renderWithApp({ routes: all(), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    expect(headerButtons().map((b) => b.textContent)).toEqual(['New group', 'New operation']);
    expect([...document.querySelectorAll('.rg .btn.pri')]).toEqual([headerButtons()[1]]);
  });

  it('starts a project with nothing in it on New operation, the one filled button, with a quiet link to the quickstart and no toolbar', async () => {
    const { user } = renderWithApp({ routes: [day, ...serve({})], hash: '#/operations' });
    const empty = (await screen.findByText('No operations yet')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent)
      .toBe('The gateway registers an operation on its first call. Add one yourself to set its model first.');
    const add = within(empty).getByRole('button', { name: 'New operation' });
    expect(add.className).toBe('btn pri');
    // The button is in the empty state alone: the header does not repeat it, and New group stays there.
    expect([...document.querySelectorAll('.rg .btn.pri')]).toEqual([add]);
    expect(headerButtons().map((b) => b.textContent)).toEqual(['New group']);
    const link = within(empty).getByRole('link', { name: /^Read the quickstart/ });
    expect([link.classList.contains('btn'), link.getAttribute('target')]).toEqual([false, '_blank']);
    // Nothing to search, filter, group or lay out.
    expect(screen.queryByRole('toolbar')).toBeNull();
    expect(footer()).toBeUndefined();
    await user.click(add);
    expect(await screen.findByRole('dialog', { name: /^New operation/ })).toBeTruthy();
  });

  it('says a project with nothing in it is empty whatever the address filters, and to a reader who may add', async () => {
    renderWithApp({ routes: [reader, day, ...serve({})], hash: '#/operations?type=chat&q=reply' });
    const empty = (await screen.findByText('No operations yet')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-b')?.textContent).toBe('The gateway registers an operation on its first call, or a person with the change role adds one.');
    expect(within(empty).queryByRole('button')).toBeNull();
    expect(within(empty).getByRole('link', { name: /^Read the quickstart/ })).toBeTruthy();
    expect(headerButtons()).toEqual([]);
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
