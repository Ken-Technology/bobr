// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The operations list on the demo's own fixtures: rows tick across the groups of its one table, and Move to group and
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

// lineOf is the line of the one group the list shows, over the list.
const lineOf = (g: string) => screen.getByRole('group', { name: `Group ${g}` });
// bandOf is the group the row over an operation's row names.
const bandOf = (name: string) => {
  let tr = screen.getByRole('link', { name }).closest('tr')?.previousElementSibling;
  while (tr && !tr.classList.contains('dtbl-band')) tr = tr.previousElementSibling;
  return tr?.querySelector('.rg-band-n')?.textContent ?? '';
};
// box is a row's checkbox, which the table names after the row's name.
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

  it("shows a group's own model on its line", async () => {
    renderWithApp({ routes: ROUTES, hash: '#/operations?group=support' });
    await screen.findByRole('link', { name: 'support.reply' });
    expect(within(lineOf('support')).getByText('small-1', { selector: '.rg-gm .mono' }).parentElement!.textContent).toBe('Model small-1');
    window.location.hash = '#/operations?group=search';
    await waitFor(() => expect(lineOf('search').querySelector('.rg-gm')).toBeNull());
  });

  it('marks an A/B test with a grey chip: violet is for selection', async () => {
    renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const row = (await screen.findByRole('link', { name: 'support.reply' })).closest('tr') as HTMLElement;
    expect(within(row).getByText('A/B').className).toBe('chip sm');
  });

  it('lists the vendors each operation calls, in route order, narrowed by its own vendor order', async () => {
    renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const row = async (name: string) => (await screen.findByRole('link', { name })).closest('tr') as HTMLElement;
    // Each vendor is a tag and each arrow says a new tier: the words as the route reads, tier by tier.
    const vendors = async (name: string) => [...((await row(name)).querySelector('.rg-vendors')?.children ?? [])]
      .map((el) => el.textContent).join(', ').replace(/, →, /g, ' → ');
    await screen.findByRole('link', { name: 'support.reply' });
    // The checkbox column's header is the hidden word Select; the flags column has none. Thinking and Type start hidden.
    expect(within(screen.getByRole('table', { name: 'Operations' })).getAllByRole('columnheader').filter((h) => !h.classList.contains('dtbl-ck')).map((h) => h.textContent).filter(Boolean))
      .toEqual(['Status', 'Name', 'Model', 'Vendors', 'Calls, 24 hours', 'p95', 'Error rate', 'Cost, 24 hours']);
    expect(await vendors('support.reply')).toBe('fake-a, fake-b → fake-c');
    expect(await vendors('agents.plan')).toBe('fake-c → fake-a'); // its own vendor order
    expect(await vendors('lead.fit')).toBe('fake-b'); // its own order, within small-1's route
    expect(await vendors('support.draft')).toBe('fake-b → fake-a'); // small-1, from group support
    const link = within(await row('agents.plan')).getByRole('link', { name: 'fake-c' });
    expect(link.getAttribute('href')).toBe('#/vendors/fake-c');
    expect(link.className).toBe('chip ol'); // a vendor's tag, as the Models list draws a route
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
    expect([...(await row('agents.family')).querySelectorAll('.rg-vendors > *')].map((el) => el.textContent)).toEqual(['fake-a', 'fake-b', '→', 'fake-c']);
    const stray = await row('agents.stray');
    expect(stray.querySelector('.rg-vendors')).toBeNull();
    const warn = stray.querySelector('.rg-warn') as HTMLElement;
    // A vendor's name is a name: in the text's font, as everywhere.
    expect(warn.textContent).toBe('fake-x is not on the route');
    expect(warn.querySelector('.mono')).toBeNull();
    const gone = await row('agents.gone');
    expect(gone.querySelector('.rg-vendors, .rg-warn')).toBeNull();
  });

  it('marks a sensitive operation with a grey Sensitive chip, where the A/B chip sits', async () => {
    renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const row = (await screen.findByRole('link', { name: 'agents.plan' })).closest('tr') as HTMLElement;
    const chip = within(row).getByText('Sensitive');
    expect(chip.className).toBe('chip sm');
    expect(chip.getAttribute('title')).toBe("bobr stores no text of this operation's calls");
    expect(row.querySelector('.rg-lock')).toBeNull();
  });

  it("heads the one group the list shows with its name, what it sets and its two tools, and ticks it from the table's header box", async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations?group=support' });
    await screen.findByRole('link', { name: 'support.reply' });
    const head = lineOf('support');
    expect(within(head).getByRole('heading', { level: 2, name: 'support' })).toBeTruthy();
    expect(head.querySelector('.rg-gset')?.textContent).toBe('Model small-1 · Eval gate Required');
    expect(document.querySelector('.lbody-foot [role="status"]')?.textContent).toMatch(/^5 of \d+ operations$/);
    // The table's header box ticks the group's rows; some ticked shows it mixed.
    const all = screen.getByRole('checkbox', { name: 'Select all shown rows' }) as HTMLInputElement;
    await user.click(box('lead.fit'));
    expect(all.indeterminate).toBe(true);
    await user.click(all);
    expect(within(bar()!).getByText('5 selected')).toBeTruthy();
    expect(all.checked).toBe(true);
    await user.click(all);
    expect(bar()).toBeNull();
    // Edit group and Rename group are two buttons on the line.
    expect(within(head).getAllByRole('button').map((b) => b.textContent)).toEqual(['Edit group', 'Rename group']);
    await user.click(within(head).getByRole('button', { name: 'Rename group' }));
    expect(await screen.findByRole('dialog', { name: /Rename · group support/ })).toBeTruthy();
  });

  it('ticks a group from its line, a range with Shift, rows of two groups together, and starts over on a new filter', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations?group=support' });
    await screen.findByRole('link', { name: 'support.reply' });
    await user.click(screen.getByRole('checkbox', { name: 'Select all shown rows' }));
    expect(within(bar()!).getByText('5 selected')).toBeTruthy();
    await user.click(within(bar()!).getByRole('button', { name: 'Clear' }));
    expect(bar()).toBeNull();
    window.location.hash = '#/operations';
    await screen.findByRole('link', { name: 'agents.plan' });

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

  it('ticks a range with Shift across the groups, in the order the table draws them', async () => {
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

  it('ticks only the rows a filter shows from the header box, and acts on those alone', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations?group=support&type=chat' });
    await screen.findByRole('link', { name: 'support.reply' });
    expect(screen.queryByRole('link', { name: 'lead.fit' })).toBeNull();
    await user.click(screen.getByRole('checkbox', { name: 'Select all shown rows' }));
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
    const dialog = screen.getByRole('dialog', { name: 'Delete support.reply' });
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
    const dialog = screen.getByRole('dialog', { name: 'Delete search.rerank' });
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

  it('moves operations of two groups to another as one change set, and they show under its row', async () => {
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
    await waitFor(() => expect(bandOf('agents.plan')).toBe('search'));
    expect(bandOf('support.classify')).toBe('search');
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
    const dialog = screen.getByRole('dialog', { name: 'Move to group · lead.fit' });
    await user.selectOptions(within(dialog).getByLabelText('Group'), 'No group');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('Changed the group to unsorted (was support).');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    const done = (await screen.findByText(/Moved 1 operation to no group\./)).closest('[role="status"]') as HTMLElement;
    expect(done.textContent).not.toContain('One entry in history.');
    await waitFor(() => expect(bandOf('lead.fit')).toBe('unsorted'));
  });

  it("takes the last action's toast away when the next action opens its drawer", async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'billing.note' });
    await user.click(box('billing.note'));
    await user.click(within(bar()!).getByRole('button', { name: 'Move to group' }));
    const dialog = screen.getByRole('dialog', { name: 'Move to group · billing.note' });
    await user.selectOptions(within(dialog).getByLabelText('Group'), 'search');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByText(/^Moved 1 operation to/)).toBeTruthy();
    await user.click(box('support.draft'));
    await user.click(within(bar()!).getByRole('button', { name: 'Delete' }));
    await screen.findByRole('dialog', { name: 'Delete support.draft' });
    expect(screen.queryByText(/^Moved 1 operation to/)).toBeNull();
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
