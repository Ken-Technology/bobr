// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An operation's Overview on the demo's own fixtures: the order of its cards, and the names on it that are links.
import { describe, expect, it } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import type { ApiObject } from '../../api/types';
import { thinkingFixtures } from '../../fixtures/thinking';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as registry } from './fixtures';
import { OverrideRow } from './OverridesCard';

// day answers the page's read of the operation's last 24 hours: its calls, error rate, p95 and cost, asked by name.
const dayOf = (values: number[]): FixtureRoute => ({
  method: 'POST', path: '/admin/v1/query',
  reply: () => ({ body: { columns: [], filters: [], source: 'rollup', approximate: false, rows: [{ keys: [], values }], totals: { keys: [], values } } }),
});
const day = dayOf([1204, 0.048, 4100, 142.33]);
const all = [day, ...registry, ...capacity, ...catalog, ...spend, ...thinkingFixtures()];
// running answers the operation page's read of its running experiments: reply-thinking runs on support.reply.
const running: FixtureRoute = {
  method: 'GET', path: '/admin/v1/experiments',
  reply: (req) => ({
    body: {
      experiments: req.query.get('operation') === 'support.reply' && req.query.get('state') === 'running'
        ? [{ name: 'reply-thinking', spec: { operation: 'support.reply', state: 'running' } }] : [],
    },
  }),
};
// facts is the header's line of facts, a chip each; prop is the value a fact says after its label.
const facts = () => document.querySelector('header.hdr .hdr-facts') as HTMLElement;
const prop = (label: string) => within(facts()).getByText(label, { selector: '.op-fl' }).nextElementSibling as HTMLElement;
const tiles = () => [...document.querySelectorAll<HTMLElement>('.rg .tiles > .tile')];
const card = (title: string) => screen.getByRole('heading', { level: 2, name: title }).closest('.card') as HTMLElement;

describe("an operation's overview", () => {
  it('puts the Model and Thinking cards first, then the A/B test', async () => {
    await renderSettled({ routes: [running, ...all], hash: '#/operations/support.reply' });
    const titles = [...document.querySelectorAll('.card-h h2')].map((h) => h.textContent);
    expect(titles.slice(0, 3)).toEqual(['Model', 'Thinking', 'A/B test']);
  });

  it('names its experiment as Experiment and a plain link, and its model in the code font', async () => {
    await renderSettled({ routes: [running, ...all], hash: '#/operations/support.reply' });
    const link = await screen.findByRole('link', { name: 'Experiment reply-thinking' });
    expect(link.textContent).toBe('reply-thinking');
    // An experiment's name is a name, not an id: plain. A model id stays in the code font.
    expect(link.className).toBe('ent');
    expect(link.getAttribute('href')).toBe('#/experiments/reply-thinking');
    expect(link.parentElement?.textContent).toBe('Experiment reply-thinking');
    const model = document.querySelector('.model a[href="#/models/large-1"]');
    expect(model?.className).toBe('ent mono');
    expect(document.querySelector('.rg a.link, .rg button.link')).toBeNull();
  });

  it("links its group in the header's facts", async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    expect(within(prop('Group')).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
  });

  it("says its facts in the header's line, the kit's, a chip each, and the version once, as the header's chip", async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    expect([...facts().querySelectorAll('.op-fl')].map((l) => l.textContent)).toEqual(['Group', 'Type', 'Sensitive', 'Updated']);
    expect([...facts().children].every((c) => c.classList.contains('chip'))).toBe(true);
    expect(prop('Type').textContent).toBe('Chat');
    expect(prop('Updated').textContent).toMatch(/^ops-agent, /);
    // The page draws no strip of its own under the header.
    expect(document.querySelector('.rg .props')).toBeNull();
  });

  it("links each override's tenant", async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const overrides = card('Overrides');
    expect(within(overrides).getByRole('link', { name: 'tenant-7' }).getAttribute('href')).toBe('#/tenants/tenant-7');
    expect(within(overrides).getByRole('link', { name: 'tenant-ap' }).getAttribute('href')).toBe('#/tenants/tenant-ap');
  });

  it("draws the overrides as the kit's short table, and keeps what each sets on a phone", async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const table = within(card('Overrides')).getByRole('table', { name: 'Overrides' });
    expect(table.classList.contains('brief')).toBe(true);
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['For', 'Sets', '']);
    const cells = [...table.querySelectorAll('tbody tr.ov-row')[0].children] as HTMLElement[];
    expect(cells).toHaveLength(3);
    // On a phone a row is one line: who it is for, what it sets (never left off), and Edit at its end.
    expect(cells[0].classList.contains('dtbl-title')).toBe(true);
    expect(cells[1].classList.contains('hide-phone')).toBe(false);
    expect(cells[1].textContent).toContain('thinking low');
    expect(cells[2].classList.contains('dtbl-aside')).toBe(true);
    expect(within(cells[2]).getByRole('button', { name: 'Edit override tenant-7.support.reply' })).toBeTruthy();
  });

  it("links an override's group", () => {
    const o = { kind: 'override', name: 'tenant-9.support', spec: { tenant: 'tenant-9', group: 'support', settings: { thinking: 'low' } } } as unknown as ApiObject;
    render(<OverrideRow o={o} />);
    expect(screen.getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
    expect(screen.getByRole('link', { name: 'tenant-9' }).closest('span')?.textContent).toBe('Tenant tenant-9 for group support');
  });

  it("says Sensitive in words in the header's facts", async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    expect(prop('Sensitive').textContent).toBe('No');
    window.location.hash = '#/operations/agents.plan';
    expect(await screen.findByText('Yes, never stored')).toBeTruthy();
    expect(facts().querySelector('svg')).toBeNull();
  });

  it('says under the thinking scale whose levels it draws', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const takes = within(card('Thinking')).getByText(/^The levels/);
    expect(takes.textContent).toBe('The levels large-1 takes.');
    expect(within(takes).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
  });
});

const header = () => document.querySelector('header.hdr') as HTMLElement;

describe("an operation's header", () => {
  // The header's links are the crumbs, the version chip and the tabs: a tab is looked for in the tab row.
  const tabRow = () => header().querySelector('.tabs') as HTMLElement;

  it('draws the crumb line from the project down, the name as plain text and the version as a chip that opens the changes', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const crumbs = within(header()).getByRole('navigation', { name: 'Breadcrumb' });
    // The shell's project, then the section, which is this page's own first crumb and so drawn once, then the name.
    expect([...crumbs.querySelectorAll('a')].map((a) => a.textContent)).toEqual(['demo', 'Operations']);
    expect(crumbs.querySelector('a.crumb')?.getAttribute('href')).toBe('#/operations');
    expect(crumbs.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('support.reply');
    const h1 = within(header()).getByRole('heading', { level: 1 });
    expect(h1.textContent).toBe('support.reply');
    expect(h1.querySelector('.mono')).toBeNull();
    const chip = within(header()).getByRole('link', { name: /^Version \d+, open its changes$/ });
    expect(chip.textContent).toMatch(/^v\d+$/);
    expect(chip.getAttribute('aria-label')).toBe(`Version ${chip.textContent!.slice(1)}, open its changes`);
    // Outlined, as the id or version chip of every record page.
    expect([chip.className, chip.getAttribute('href')]).toEqual(['chip ol mono', '#/operations/support.reply/changes']);
  });

  it('says its status after the title and the version, by its last 24 hours, as its row on the list does', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const status = await waitFor(() => {
      const s = header().querySelector('.hdr-bar .si-w') as HTMLElement | null;
      if (!s) throw new Error('No status yet.');
      return s;
    });
    expect([status.textContent, status.getAttribute('data-tone'), status.getAttribute('title')])
      .toEqual(['Serving', 'ok', 'Serving: 1,204 calls in the last 24 hours']);
    // The title, the version chip, the status, then the tabs.
    const bar = [...header().querySelector('.hdr-bar')!.children];
    const at = (sel: string) => bar.findIndex((el) => el.matches(sel));
    expect([at('h1'), at('a.chip'), at('.si-w'), at('.tabs')]).toEqual([...[at('h1'), at('a.chip'), at('.si-w'), at('.tabs')]].sort((a, b) => a - b));
    expect(at('.si-w')).toBeGreaterThan(0);
  });

  it('says Failing from 5% of failed calls up', async () => {
    await renderSettled({ routes: [dayOf([24, 0.083, 420, 2.5]), ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(header().querySelector('.hdr-bar .si-w')?.textContent).toBe('Failing'));
    expect(header().querySelector('.hdr-bar .si-w')?.getAttribute('data-tone')).toBe('fail');
  });

  it('says No calls with none in the last 24 hours', async () => {
    await renderSettled({ routes: [dayOf([0, 0, 0, 0]), ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(header().querySelector('.hdr-bar .si-w')?.textContent).toBe('No calls'));
    expect(header().querySelector('.hdr-bar .si-w')?.getAttribute('data-tone')).toBe('none');
  });

  it('says no status when the 24 hours cannot be read, and keeps the page: each tile is a dash', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no' } } }) };
    await renderSettled({ routes: [broken, ...all], hash: '#/operations/support.reply' });
    expect(await screen.findByRole('heading', { level: 2, name: 'Model' })).toBeTruthy();
    await waitFor(() => expect(tiles().map((t) => t.querySelector('.tile-d')?.textContent)).toEqual(Array(4).fill('Could not be read')));
    expect(tiles().map((t) => t.querySelector('.tile-v')?.textContent)).toEqual(['–', '–', '–', '–']);
    expect(header().querySelector('.hdr-bar .si-w')).toBeNull();
  });

  it('opens its calls from the header, for a reader too, before the More menu and the filled Edit', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply/changes' });
    const acts = [...header().querySelectorAll('.acts a, .acts button')];
    expect(acts.map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual(['See its calls', 'More for operation support.reply', 'Edit']);
    const calls = within(header()).getByRole('link', { name: 'See its calls' });
    // The call list opens on the last 24 hours, the range of the tiles.
    expect([calls.getAttribute('href'), calls.className]).toEqual(['#/calls?operation=support.reply', 'btn out sm']);
  });

  it('has one row of tabs, in the header, a More menu that holds Rename, and Edit as the one filled button of the page, last', async () => {
    const { user } = await renderSettled({ routes: all, hash: '#/operations/support.reply/route' });
    for (const name of ['Overview', 'Route', 'Changes']) expect(screen.getAllByRole('link', { name })).toHaveLength(1);
    expect(within(tabRow()).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.getAttribute('aria-current')])).toEqual([
      ['Overview', '#/operations/support.reply', null],
      ['Route', '#/operations/support.reply/route', 'page'],
      ['Changes', '#/operations/support.reply/changes', null],
    ]);
    expect(tabRow().classList.contains('hide-phone')).toBe(false);
    expect(document.querySelector('.subtabs')).toBeNull();
    // As the model's and the vendor's pages: the More menu, then the one filled button, last.
    const buttons = [...header().querySelectorAll('.acts button')];
    expect(buttons.map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual(['More for operation support.reply', 'Edit']);
    expect(buttons.map((b) => b.classList.contains('pri'))).toEqual([false, true]);
    expect([...document.querySelectorAll('.rg .btn.pri')].map((b) => b.textContent)).toEqual(['Edit']);
    await user.click(buttons[0]);
    expect(within(screen.getByRole('menu', { name: 'More for operation support.reply' })).getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Rename', 'Delete']);
    await user.click(screen.getByRole('menuitem', { name: 'Rename' }));
    expect(screen.getByRole('dialog', { name: 'Rename · operation support.reply' })).toBeTruthy();
  });

  it('asks before Delete in the More menu, and says in the dialog what still uses an operation the server will not delete', async () => {
    // support.reply runs an experiment, so the server refuses: the page stays, and nothing is said in a toast.
    const { user, calls } = await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    await user.click(screen.getByRole('button', { name: 'More for operation support.reply' }));
    const item = screen.getByRole('menuitem', { name: 'Delete' });
    expect(item.classList.contains('danger')).toBe(true);
    await user.click(item);
    const confirm = await screen.findByRole('dialog', { name: 'Delete operation support.reply?' });
    const go = within(confirm).getByRole('button', { name: 'Delete operation' });
    expect(go.className).toBe('btn pri danger');
    await user.click(go);
    expect((await within(confirm).findByRole('alert')).textContent).toMatch(/^operation support\.reply is still used by experiment reply-thinking/);
    expect(calls.filter((c) => c.method === 'DELETE').map((c) => c.path)).toEqual(['/admin/v1/objects/operation/support.reply']);
    expect(window.location.hash).toBe('#/operations/support.reply');
    expect(document.querySelector('.toasts .toast-m')).toBeNull();
  });

  it('opens the list after a delete from the More menu, with a toast that names the operation', async () => {
    const del: FixtureRoute = {
      method: 'DELETE', path: '/admin/v1/objects/operation/billing.note',
      reply: () => ({ body: { object: null, change: { id: 702, project: 'demo', kind: 'operation', name: 'billing.note', version: 3, before: {}, after: null } } }),
    };
    const { user } = await renderSettled({ routes: [del, ...all], hash: '#/operations/billing.note' });
    await user.click(screen.getByRole('button', { name: 'More for operation billing.note' }));
    await user.click(screen.getByRole('menuitem', { name: 'Delete' }));
    await user.click(within(await screen.findByRole('dialog', { name: 'Delete operation billing.note?' })).getByRole('button', { name: 'Delete operation' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations'));
    expect([...document.querySelectorAll('.toasts .toast-m')].map((m) => m.textContent)).toEqual(['Deleted the operation billing.note.']);
  });

  it('sits in the kit\'s detail column, with no class of its own on it', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    expect(document.querySelector('.rg .scroll > .content')?.className).toBe('content');
  });

  it('names a family as a plain link', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const families = [...document.querySelectorAll('.rg a[href^="#/families/"]')];
    expect(families.length).toBeGreaterThan(0);
    for (const a of families) expect(a.className).toBe('ent');
  });

  it('keeps no status line of its own: a save is said by the toast', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    expect(document.querySelector('.rg-done')).toBeNull();
  });

  it('says a name no operation has as every missing object is said: an icon, a title with no period, one sentence and the way back', async () => {
    await renderSettled({ routes: all, hash: '#/operations/never.was' });
    const empty = (await screen.findByText('No operation named never.was')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('It may have been renamed or deleted.');
    // An outline button, as the lists' empty states have: the page has no filled button to stand beside it.
    const back = within(empty).getByRole('link', { name: 'All operations' });
    expect([back.getAttribute('href'), back.className]).toEqual(['#/operations', 'btn out']);
    expect(document.querySelector('.rg .btn.pri')).toBeNull();
    // No operation, so no version, no tabs and no actions in the header.
    expect(header().querySelector('.acts')).toBeNull();
    expect(header().querySelector('.tabs')).toBeNull();
    expect(within(header()).queryByRole('link', { name: /^Version / })).toBeNull();
  });
});

describe("an operation's numbers", () => {
  it("draws one row of the kit's stat tiles on the Overview: the calls, the p95, the error rate and the cost of the last 24 hours, each a link to its calls", async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    await waitFor(() => expect(tiles()[0]?.querySelector('.tile-v')?.textContent).toBe('1,204'));
    expect(tiles().map((t) => [t.querySelector('.tile-l')?.textContent, t.querySelector('.tile-v')?.textContent, t.getAttribute('href')])).toEqual([
      ['Calls, 24 hours', '1,204', '#/calls?operation=support.reply'],
      ['p95, 24 hours', '4.1 s', '#/calls?operation=support.reply'],
      ['Error rate, 24 hours', '4.8%', '#/calls?operation=support.reply&outcome=failed'],
      ['Cost, 24 hours', '$142.33', '#/calls?operation=support.reply'],
    ]);
    // One row, the kit's, first on the page: over the Model and Thinking cards.
    const row = document.querySelector('.rg .content > .tiles') as HTMLElement;
    expect([...row.children]).toEqual(tiles());
    expect(row.nextElementSibling?.querySelector('.card-h h2')?.textContent).toBe('Model');
    // The query asks for this operation by its name.
    expect(tiles()[0].getAttribute('aria-label')).toBe('Calls, 24 hours, 1,204');
  });

  it('asks the 24 hours by the operation name and says a dash for a p95 and a rate with no call', async () => {
    const { calls } = await renderSettled({ routes: [dayOf([0, 0, 0, 0]), ...all], hash: '#/operations/billing.note' });
    await waitFor(() => expect(tiles()[0]?.querySelector('.tile-v')?.textContent).toBe('0'));
    expect(tiles().map((t) => t.querySelector('.tile-v')?.textContent)).toEqual(['0', '–', '–', '$0.00']);
    const asked = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query').map((c) => JSON.parse(c.body!) as { where?: string; measures: string[] });
    expect(asked.some((q) => q.where === 'operation:billing.note' && q.measures.join() === 'calls,error_rate,call_latency_p95_ms,cost_usd')).toBe(true);
  });

  it('keeps the tiles off the Route and Changes tabs', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply/route' });
    expect(await screen.findByRole('heading', { level: 2, name: 'Route' })).toBeTruthy();
    expect(tiles()).toEqual([]);
  });
});
