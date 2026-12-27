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

const all = [...registry, ...capacity, ...catalog, ...spend, ...thinkingFixtures()];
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
// day answers the page's query of the operation's last 24 hours, with the 24 hours before: calls, error rate, p95
// and cost. asked keeps what was asked.
const asked: { measures: string[]; where?: string; compare?: string; since: string }[] = [];
const dayOf = (values: (number | null)[], previous?: (number | null)[]): FixtureRoute => ({
  method: 'POST', path: '/admin/v1/query',
  reply: (req) => {
    asked.push(JSON.parse(req.body!));
    return { body: { columns: [], filters: [], source: 'rollup', approximate: false, rows: [], totals: { keys: [], values, ...(previous ? { previous } : {}) } } };
  },
});
const day = dayOf([1204, 0.048, 4100, 12.5], [1000, 0.02, 4500, 10]);
// tiles is the Overview's four numbers: each tile's label, number and the line under it.
const tiles = () => [...document.querySelectorAll('.op-day .tile')].map((t) => [
  t.querySelector('.tile-l')?.textContent, t.querySelector('.tile-v')?.textContent, t.querySelector('.tile-d')?.textContent ?? '',
]);
// facts is the header's line of facts, a chip each; prop is the value a fact says after its label.
const facts = () => document.querySelector('header.hdr .hdr-facts') as HTMLElement;
const prop = (label: string) => within(facts()).getByText(label, { selector: '.op-fl' }).nextElementSibling as HTMLElement;
const card = (title: string) => screen.getByRole('heading', { level: 2, name: title }).closest('.card') as HTMLElement;

describe("an operation's last 24 hours", () => {
  it('says the status after the title and the version, the list row\'s mark with its first word', async () => {
    asked.length = 0;
    await renderSettled({ routes: [day, ...all], hash: '#/operations/support.reply' });
    const bar = document.querySelector('header.hdr .hdr-bar') as HTMLElement;
    const mark = await waitFor(() => {
      const m = bar.querySelector('.si-w') as HTMLElement | null;
      if (!m) throw new Error('The status is not drawn yet.');
      return m;
    });
    expect([mark.textContent, mark.getAttribute('data-tone'), mark.getAttribute('title')]).toEqual(['Serving', 'ok', 'Serving: 1,204 calls in the last 24 hours']);
    // The header's order: the icon, the title, the version as an outlined chip, the status, the tabs, the actions.
    const version = within(bar).getByRole('link', { name: /^Version \d+, open its changes$/ });
    expect(version.className).toBe('chip ol mono');
    const order = [bar.querySelector('h1')!, version, mark, bar.querySelector('.tabs')!, bar.querySelector('.acts')!].map((el) => [...bar.querySelectorAll('*')].indexOf(el));
    expect(order).toEqual([...order].sort((a, b) => a - b));
    // The actions: More, then the page's one filled button last.
    expect([...bar.querySelectorAll('.acts button')].map((b) => b.textContent || b.getAttribute('aria-label'))).toEqual(['More for operation support.reply', 'Edit']);
    expect([...bar.querySelectorAll('.acts button')].at(-1)?.className).toContain('pri');
    // One query, of this operation alone, with the 24 hours before.
    expect(asked).toHaveLength(1);
    expect([asked[0].measures, asked[0].where, asked[0].compare]).toEqual([['calls', 'error_rate', 'call_latency_p95_ms', 'cost_usd'], 'operation:support.reply', 'previous']);
  });

  it('says Failing in red when 5% or more of its calls failed, and nothing while the numbers load', async () => {
    await renderSettled({ routes: [dayOf([24, 0.083, 420, 1]), ...all], hash: '#/operations/support.reply' });
    const mark = await waitFor(() => {
      const m = document.querySelector('header.hdr .hdr-bar .si-w') as HTMLElement | null;
      if (!m) throw new Error('The status is not drawn yet.');
      return m;
    });
    expect([mark.textContent, mark.getAttribute('data-tone')]).toEqual(['Failing', 'fail']);
  });

  it("opens the Overview on the list row's four numbers as stat tiles, each against the 24 hours before and a link to its calls", async () => {
    asked.length = 0;
    await renderSettled({ routes: [day, ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(tiles()).toEqual([
      ['Calls', '1,204', '+20.4%vs 1,000'], ['p95', '4.1 s', '\u22120.4 svs 4.5 s'], ['Error rate', '4.8%', '+2.8 ptsvs 2.0%'], ['Cost', '$12.50', '+25.0%vs $10.00'],
    ]));
    // The block names the range once and is the page's first: the cards come after it.
    const block = document.querySelector('.op-day') as HTMLElement;
    expect(within(block).getByRole('heading', { level: 2, name: 'Last 24 hours' })).toBeTruthy();
    expect(block.nextElementSibling?.querySelector('.card-h h2')?.textContent).toBe('Model');
    // Every tile is a link to the calls it counts, from the moment the query counts from; the error rate's to the failed ones.
    const since = encodeURIComponent(asked[0].since);
    const links = [...block.querySelectorAll('a.tile')].map((a) => a.getAttribute('href'));
    expect(links).toEqual([
      `#/calls?operation=support.reply&since=${since}`, `#/calls?operation=support.reply&since=${since}`,
      `#/calls?operation=support.reply&since=${since}&q=-status%3Aok`, `#/calls?operation=support.reply&since=${since}`,
    ]);
    // The quiet link at the block's right opens all of them.
    const see = within(block).getByRole('link', { name: 'See its calls' });
    expect([see.className, see.getAttribute('href')]).toEqual(['qlink', `#/calls?operation=support.reply&since=${since}`]);
    // A good change is green and a bad one red: fewer seconds, more errors. Calls and cost have no color.
    expect([...block.querySelectorAll('.tile-d b')].map((b) => b.className)).toEqual(['', 'good', 'bad', '']);
  });

  it('keeps the tiles on the Overview: the Route and Changes tabs have none', async () => {
    await renderSettled({ routes: [day, ...all], hash: '#/operations/support.reply/route' });
    await screen.findByRole('heading', { level: 2, name: 'Route' });
    expect(document.querySelector('.op-day')).toBeNull();
    // The header's status is the page's, on every tab.
    await waitFor(() => expect(document.querySelector('header.hdr .hdr-bar .si-w')?.textContent).toBe('Serving'));
  });

  it('says so in the block, with Try again, when the 24 hours cannot be read, and the rest of the page stays', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'The query failed.' } } }) };
    await renderSettled({ routes: [broken, ...all], hash: '#/operations/support.reply' });
    const block = await waitFor(() => {
      const b = document.querySelector('.op-day') as HTMLElement;
      if (!within(b).queryByText('The query failed.')) throw new Error('The error is not drawn yet.');
      return b;
    });
    expect(within(block).getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(block.querySelector('.tile')).toBeNull();
    expect(screen.getByRole('heading', { level: 2, name: 'Model' })).toBeTruthy();
    expect(document.querySelector('header.hdr .hdr-bar .si-w')?.getAttribute('title')).toBe('The calls of the last 24 hours could not be read');
  });
});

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

describe("an operation's header", () => {
  const header = () => document.querySelector('header.hdr') as HTMLElement;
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
    // Outlined, as every record page draws its id or version: a filled chip is a measure or a tag.
    expect([chip.className, chip.getAttribute('href')]).toEqual(['chip ol mono', '#/operations/support.reply/changes']);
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
    // As the model's and the vendor's pages: the More menu first, then the one filled button.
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
