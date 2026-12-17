// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The operations list on the demo's own fixtures: rows tick across the group cards, and Move to group and
// Delete go through the change-set route into the registry fixtures' store. The tests share that store and
// run in order: a later one sees what an earlier one wrote.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { api, setTransport } from '../../api/client';
import type { ChangeSetResult } from '../../api/types';
import { changeSetFixtures, sets } from '../../fixtures/changeSets';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';
import { namesText } from './OpsBulk';

const ROUTES: FixtureRoute[] = [...changeSetFixtures, ...fixtures];

// cardOf is group g's card; box is a row's checkbox, which the table names after the row's first cell.
const cardOf = (g: string) => screen.getByRole('heading', { level: 2, name: g }).closest('.card') as HTMLElement;
const box = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const bar = () => screen.queryByRole('group', { name: 'Selected operations' });

describe('namesText', () => {
  it('names a few in mono, and counts the rest past max', () => {
    expect(namesText(['a'])).toBe('`a`');
    expect(namesText(['a', 'b', 'c'])).toBe('`a`, `b` and `c`');
    expect(namesText(['a', 'b', 'c', 'd', 'e', 'f', 'g'])).toBe('`a`, `b`, `c` and 4 more');
    expect(namesText(['a', 'b', 'c'], 2)).toBe('`a`, `b` and 1 more');
  });
});

describe('operations: selecting rows', () => {
  it('shows no checkboxes to a person who may not edit operations', async () => {
    const read: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me',
      reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
    };
    renderWithApp({ routes: [read, ...ROUTES], hash: '#/operations' });
    expect(await screen.findByRole('link', { name: 'support.reply' })).toBeTruthy();
    expect(screen.queryByRole('checkbox')).toBeNull();
  });

  it("shows a group's own model in its card header", async () => {
    renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    expect(within(cardOf('support')).getByText('small-1', { selector: '.rg-gm .mono' }).parentElement!.textContent).toBe('Model small-1');
    expect(cardOf('search').querySelector('.rg-gm')).toBeNull();
  });

  it('marks an A/B test with the grey pill: violet is for selection', async () => {
    renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const row = (await screen.findByRole('link', { name: 'support.reply' })).closest('tr') as HTMLElement;
    expect(within(row).getByText('A/B').className).toBe('pill nt');
  });

  it('lists the vendors each operation calls, in route order, narrowed by its own vendor order', async () => {
    renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const row = async (name: string) => (await screen.findByRole('link', { name })).closest('tr') as HTMLElement;
    const vendors = async (name: string) => (await row(name)).querySelector('.rg-route')?.textContent;
    await screen.findByRole('link', { name: 'support.reply' });
    // The checkbox column's header is the hidden word Select; the flags column has none.
    expect(within(cardOf('support')).getAllByRole('columnheader').filter((h) => !h.classList.contains('dtbl-ck')).map((h) => h.textContent).filter(Boolean))
      .toEqual(['Operation', 'Type', 'Model', 'Vendors', 'Thinking']);
    expect(await vendors('support.reply')).toBe('fake-a, fake-b → fake-c');
    expect(await vendors('agents.plan')).toBe('fake-c → fake-a'); // its own vendor order
    expect(await vendors('lead.fit')).toBe('fake-b'); // its own order, within small-1's route
    expect(await vendors('support.draft')).toBe('fake-b → fake-a'); // small-1, from group support
    const link = within(await row('agents.plan')).getByRole('link', { name: 'fake-c' });
    expect(link.getAttribute('href')).toBe('#/vendors/fake-c');
    expect(link.className).toBe('ent mono');
  });

  it("follows a family to its current model's route, warns in amber when a vendor order names a vendor off the route, and leaves a model it cannot find empty", async () => {
    // Its own operations list, so the shared store the later tests write to stays as seeded.
    const op = (name: string, settings: Record<string, unknown>) => ({
      project: 'demo', kind: 'operation', name, version: 1, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ana@example.com',
      spec: { group: 'agents', type: 'chat', settings },
    });
    const ops: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/operation',
      reply: () => ({ body: [op('agents.family', { model: 'swift' }), op('agents.gone', { model: 'gone-1' }), op('agents.stray', { model: 'large-1', vendors: ['fake-c', 'fake-x'] })] }),
    };
    // The families live in their own screen's fixtures: swift follows large-1.
    const families: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/family',
      reply: () => ({ body: [{ project: 'demo', kind: 'family', name: 'swift', version: 1, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ana@example.com', spec: { current: 'large-1' } }] }),
    };
    renderWithApp({ routes: [ops, families, ...ROUTES], hash: '#/operations' });
    const row = async (name: string) => (await screen.findByRole('link', { name })).closest('tr') as HTMLElement;
    expect((await row('agents.family')).querySelector('.rg-route')?.textContent).toBe('fake-a, fake-b → fake-c');
    const stray = await row('agents.stray');
    expect(stray.querySelector('.rg-route')).toBeNull();
    const warn = stray.querySelector('.rg-warn') as HTMLElement;
    expect(warn.textContent).toBe('fake-x is not on the route');
    expect(warn.querySelector('.mono')?.textContent).toBe('fake-x');
    const gone = await row('agents.gone');
    expect(gone.querySelector('.rg-route, .rg-warn')).toBeNull();
  });

  it('marks a sensitive operation with a grey Sensitive pill, where the A/B pill sits', async () => {
    renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const row = (await screen.findByRole('link', { name: 'agents.plan' })).closest('tr') as HTMLElement;
    const pill = within(row).getByText('Sensitive');
    expect(pill.className).toBe('pill nt');
    expect(pill.getAttribute('title')).toBe("bobr stores no text of this operation's calls");
    expect(row.querySelector('.rg-lock')).toBeNull();
  });

  it("tints a group card's header rows when every row in it is ticked", async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'search.embed' });
    const card = cardOf('search');
    // The stylesheet's corner rules reach the table as the card's last child.
    expect(card.querySelector(':scope > .dtbl-wrap:last-child')).not.toBeNull();
    await user.click(box('search.embed'));
    expect(card.classList.contains('rg-ticked')).toBe(false);
    await user.click(box('search.rerank'));
    expect(card.classList.contains('rg-ticked')).toBe(true);
    await user.click(box('search.rerank'));
    expect(card.classList.contains('rg-ticked')).toBe(false);
    await user.click(box('search.embed'));
  });

  it("heads each group's card with its box, its name, how many operations it shows, what it sets, and one menu", async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    const head = cardOf('support').querySelector('.rg-gh') as HTMLElement;
    expect(head.querySelector('.rg-gcount')?.textContent).toBe('5 operations');
    expect(head.querySelector('.rg-gset')?.textContent).toBe('Model small-1 · Eval gate Required');
    expect(cardOf('search').querySelector('.rg-gset')).toBeNull();
    // The box in the header ticks the card's rows; some ticked shows it mixed.
    const all = within(head).getByRole('checkbox', { name: 'Select all in support' }) as HTMLInputElement;
    await user.click(box('lead.fit'));
    expect(all.indeterminate).toBe(true);
    await user.click(all);
    expect(within(bar()!).getByText('5 selected')).toBeTruthy();
    expect(all.checked).toBe(true);
    await user.click(all);
    expect(bar()).toBeNull();
    // Edit group and Rename group are one menu, so Rename is two clicks away.
    await user.click(within(head).getByRole('button', { name: 'More for group support' }));
    expect(within(head).getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Edit group', 'Rename group']);
    await user.click(within(head).getByRole('menuitem', { name: 'Rename group' }));
    expect(await screen.findByRole('dialog', { name: /Rename · group support/ })).toBeTruthy();
  });

  it('ticks a group from its card, a range with Shift, rows of two cards together, and starts over on a new filter', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await user.click(within(cardOf('support')).getByRole('checkbox', { name: 'Select all in support' }));
    expect(within(bar()!).getByText('5 selected')).toBeTruthy();
    await user.click(within(bar()!).getByRole('button', { name: 'Clear' }));
    expect(bar()).toBeNull();

    await user.click(box('lead.fit'));
    await user.keyboard('{Shift>}');
    await user.click(box('support.reply'));
    await user.keyboard('{/Shift}');
    expect(within(bar()!).getByText('4 selected')).toBeTruthy();
    await user.click(box('agents.plan'));
    expect(within(bar()!).getByText('5 selected')).toBeTruthy();
    // Later tasks add actions around these two; the order of these stays.
    const names = within(bar()!).getAllByRole('button').map((b) => b.textContent);
    expect(names.indexOf('Move to group')).toBeGreaterThanOrEqual(0);
    expect(names.indexOf('Delete')).toBeGreaterThan(names.indexOf('Move to group'));
    expect(names.at(-1)).toBe('Clear');

    window.location.hash = '#/operations?group=search';
    await waitFor(() => expect(screen.queryByRole('link', { name: 'support.reply' })).toBeNull());
    expect(bar()).toBeNull();
  });

  it('ticks a range with Shift across the group cards, in the order the cards draw them', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await user.click(box('agents.plan'));
    await user.keyboard('{Shift>}');
    await user.click(box('search.rerank'));
    await user.keyboard('{/Shift}');
    expect(within(bar()!).getByText('3 selected')).toBeTruthy();
    expect((box('search.embed') as HTMLInputElement).checked).toBe(true);
    await user.keyboard('{Shift>}');
    await user.click(box('lead.fit'));
    await user.keyboard('{/Shift}');
    expect(within(bar()!).getByText('5 selected')).toBeTruthy();
    expect((box('billing.note') as HTMLInputElement).checked).toBe(true);
    expect((box('support.classify') as HTMLInputElement).checked).toBe(false);
  });

  it("ticks only the rows a filter shows from a card's header, and acts on those alone", async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations?type=chat' });
    await screen.findByRole('link', { name: 'support.reply' });
    expect(screen.queryByRole('link', { name: 'lead.fit' })).toBeNull();
    await user.click(within(cardOf('support')).getByRole('checkbox', { name: 'Select all in support' }));
    expect(within(bar()!).getByText('4 selected')).toBeTruthy();
    await user.click(within(bar()!).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete · 4 operations' });
    expect(dialog.textContent).toContain('Deletes billing.note, support.classify, support.draft and 1 more with their settings and variants. Their history stays.');
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  });

  it('shows the server refusing to delete an operation still used, and deletes nothing', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await user.click(box('support.reply'));
    await user.click(within(bar()!).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete · 1 operation' });
    expect(dialog.textContent).toContain('Deletes support.reply with its settings and variants. Its history stays.');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('alert')).textContent).toContain(
      'operation support.reply is still used by override tenant-7.support.reply, override tenant-ap.support.reply',
    );
    expect(within(dialog).getByRole('button', { name: 'Review changes' })).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.getByRole('link', { name: 'support.reply' })).toBeTruthy();
  });

  it('deletes an operation after a review that says so', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'search.rerank' });
    await user.click(box('search.rerank'));
    await user.click(within(bar()!).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete · 1 operation' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('search.rerank')).toBeTruthy();
    expect(list.textContent).toMatch(/Deleted/);
    const apply = within(dialog).getByRole('button', { name: 'Delete 1 operation' });
    expect(apply.className).toContain('danger');
    await user.click(apply);
    expect((await screen.findByText(/Deleted 1 operation\./)).closest('[role="status"]')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('link', { name: 'search.rerank' })).toBeNull());
  });

  it('moves operations of two groups to another as one change set, and they show in its card', async () => {
    const before = sets.size;
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'agents.plan' });
    await user.click(box('support.classify'));
    await user.click(box('agents.plan'));
    await user.click(within(bar()!).getByRole('button', { name: 'Move to group' }));
    const dialog = screen.getByRole('dialog', { name: 'Move to group · 2 operations' });
    const group = within(dialog).getByLabelText('Group') as HTMLSelectElement;
    expect([...group.options].filter((o) => !o.hidden).map((o) => o.text)).toEqual(['agents', 'search', 'support', 'No group']);
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    expect(within(dialog).getByText('Pick a group.')).toBeTruthy();
    await user.selectOptions(group, 'search');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('support.classify')).toBeTruthy();
    expect(within(list).getByText('agents.plan')).toBeTruthy();
    expect(list.textContent).toContain('Changed the group to search (was support).');
    expect(list.textContent).toContain('Changed the group to search (was agents).');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    const done = (await screen.findByText(/^Moved 2 operations to/)).closest('[role="status"]') as HTMLElement;
    expect(done.textContent).toContain('Moved 2 operations to search. One entry in history.');
    expect(within(done).getByText('search').className).toContain('mono');
    expect(bar()).toBeNull();
    await waitFor(() => expect(within(cardOf('search')).getByRole('link', { name: 'agents.plan' })).toBeTruthy());
    expect(within(cardOf('search')).getByRole('link', { name: 'support.classify' })).toBeTruthy();
    expect(within(cardOf('support')).queryByRole('link', { name: 'support.classify' })).toBeNull();
    expect(sets.size).toBe(before + 1);
    const last = [...sets.values()].at(-1)!;
    expect(last.set.title).toBe('Move 2 operations to search');
    expect(last.changes.map((c) => c.name).sort()).toEqual(['agents.plan', 'support.classify']);
  });

  it('moves an operation to no group, which writes the group unsorted', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'lead.fit' });
    await user.click(box('lead.fit'));
    await user.click(within(bar()!).getByRole('button', { name: 'Move to group' }));
    const dialog = screen.getByRole('dialog', { name: 'Move to group · 1 operation' });
    await user.selectOptions(within(dialog).getByLabelText('Group'), 'No group');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('Changed the group to unsorted (was support).');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    const done = (await screen.findByText(/Moved 1 operation to no group\./)).closest('[role="status"]') as HTMLElement;
    expect(done.textContent).not.toContain('One entry in history.');
    await waitFor(() => expect(within(cardOf('unsorted')).getByRole('link', { name: 'lead.fit' })).toBeTruthy());
  });
});

// The demo's guard, as the server's reference check: a set may delete an operation when the same set deletes or
// repoints every override that names it. Each case is a dry run, so the store the tests above share is left as is.
describe('the demo refusing to delete an operation still used', () => {
  const dryRun = (writes: unknown[]) => api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { writes }, { dryRun: true });
  const gone = (kind: string, name: string) => ({ kind, name, delete: true });

  it('lets one set delete an operation with every override that names it, or point them elsewhere', async () => {
    setTransport(fixtureTransport(ROUTES));
    const all = await dryRun([gone('operation', 'support.reply'), gone('override', 'tenant-7.support.reply'), gone('override', 'tenant-ap.support.reply')]);
    expect(all.changes.map((c) => c.name).sort()).toEqual(['support.reply', 'tenant-7.support.reply', 'tenant-ap.support.reply']);
    const moved = await dryRun([
      gone('operation', 'support.reply'),
      { kind: 'override', name: 'tenant-7.support.reply', patch: { operation: 'support.classify' } },
      gone('override', 'tenant-ap.support.reply'),
    ]);
    expect(moved.changes).toHaveLength(3);
  });

  it('names only the overrides the set leaves pointing at it', async () => {
    setTransport(fixtureTransport(ROUTES));
    const err = await dryRun([gone('operation', 'support.reply'), gone('override', 'tenant-7.support.reply')]).catch((e: unknown) => e);
    expect(err).toMatchObject({ status: 409, code: 'conflict', message: 'operation support.reply is still used by override tenant-ap.support.reply' });
  });
});
