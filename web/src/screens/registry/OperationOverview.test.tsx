// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An operation's Overview on the demo's own fixtures: its last 24 hours in tiles, the order of its cards, and the
// names on it that are links.
import { describe, expect, it } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import { api } from '../../api/client';
import type { ApiObject, CallList } from '../../api/types';
import { thinkingFixtures } from '../../fixtures/thinking';
import type { FixtureRoute } from '../../fixtures/transport';
import { parseHash } from '../../shell/route';
import { renderSettled } from '../../test/render';
import { analyticsFixtures } from '../analytics/fixtures';
import { placeFromUrl, placeQuery } from '../calls/calls';
import { fixtures as callFixtures } from '../calls/fixtures';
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
// facts is the header's line of facts, a chip each; prop is the value a fact says after its label.
const facts = () => document.querySelector('header.hdr .hdr-facts') as HTMLElement;
const prop = (label: string) => within(facts()).getByText(label, { selector: '.op-fl' }).nextElementSibling as HTMLElement;
const card = (title: string) => screen.getByRole('heading', { level: 2, name: title }).closest('.card') as HTMLElement;

// today answers the query of the operation's last 24 hours: its calls, error rate, p95 and cost; null for no call.
// withFailed answers the other question the page asks when the rate is not 0: how many calls have an attempt that
// failed, the calls the rate's link lists.
const today = (values: number[] | null, withFailed = 0): FixtureRoute => ({
  method: 'POST', path: '/admin/v1/query',
  reply: (req) => {
    const asked = JSON.parse(req.body ?? '{}') as { grain?: string };
    const answer = asked.grain === 'attempts' ? [withFailed] : values;
    return {
      body: {
        columns: [], filters: [], source: 'rollup', approximate: false,
        rows: asked.grain !== 'attempts' && values ? [{ keys: ['support.reply'], values }] : [], totals: { keys: [], values: answer ?? [0, 0, 0, 0] },
      },
    };
  },
});

describe("an operation's last 24 hours", () => {
  const tiles = () => [...document.querySelectorAll<HTMLElement>('.op-tiles .tile')];
  const said = () => tiles().map((t) => [t.querySelector('.tile-l')?.textContent, t.querySelector('.tile-v')?.textContent, t.querySelector('.tile-d')?.textContent]);
  // where is a tile's link to the call list, as the filter, the sort and the moment it starts at.
  const where = (t: HTMLElement) => {
    const q = new URLSearchParams((t.getAttribute('href') ?? '').split('?')[1]);
    return [q.get('q'), q.get('sort'), q.get('since')];
  };
  const status = () => document.querySelector('header.hdr .si-w') as HTMLElement | null;
  // lines is every caption line under a tile's number.
  const lines = (t: HTMLElement) => [...t.querySelectorAll('.tile-d')].map((d) => d.textContent);

  it('opens on the numbers of its row in the list, each a link to the calls it counts', async () => {
    const { calls } = await renderSettled({ routes: [today([1204, 0, 4100, 142.33]), ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(said()).toEqual([
      ['Calls', '1,204', 'Last 24 hours'], ['p95', '4.1\u00a0s', 'Last 24 hours'], ['Error rate', '0%', '0 of 1,204 calls failed'], ['Cost', '$142.33', 'Last 24 hours'],
    ]));
    // One question, of this operation alone: one past the 50 with the most calls has its numbers here too.
    const asked = calls.filter((c) => c.path === '/admin/v1/query').map((c) => JSON.parse(c.body!) as { where: string; since: string });
    expect(asked.map((a) => a.where)).toEqual(['operation:support.reply']);
    // No call failed: the rate has no list to open. The p95 opens the calls at or above it and the cost the calls
    // that cost anything, each by a filter the server applies to the whole 24 hours: no tile orders a list, which
    // would order only the page the Calls page has loaded.
    expect(tiles().map(where)).toEqual([
      ['operation:support.reply', null, asked[0].since], ['operation:support.reply latency:>=4100', null, asked[0].since],
      [null, null, null], ['operation:support.reply cost:>0', null, asked[0].since],
    ]);
    // The tiles come first on the page, over the cards.
    expect(document.querySelector('.content')?.firstElementChild).toBe(document.querySelector('.op-tiles'));
  });

  it('cuts the p95 its link filters by to whole milliseconds, and opens every call under a p95 below one', async () => {
    await renderSettled({ routes: [today([1204, 0, 4100.7, 142.33]), ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(said()[1].slice(0, 2)).toEqual(['p95', '4.1\u00a0s']));
    // Cut, not rounded up: the slowest call, the one the p95 may be, is never left out.
    expect(where(tiles()[1])[0]).toBe('operation:support.reply latency:>=4100');
    document.body.innerHTML = '';
    await renderSettled({ routes: [today([3, 0, 0.4, 0]), ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(said()[0].slice(0, 2)).toEqual(['Calls', '3']));
    expect(where(tiles()[1])).toEqual(['operation:support.reply', null, where(tiles()[0])[2]]);
  });

  it("lists behind the demo's p95 and cost the calls the number counts, all of them and no other: every one at or above the p95, every one with a cost", async () => {
    await renderSettled({ routes: [...callFixtures, ...analyticsFixtures(), ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(said()[0][1]).toMatch(/^[1-9]/));
    const tile = (label: string) => tiles().find((t) => t.querySelector('.tile-l')?.textContent === label)!;
    // The demo goes on calling while the test reads it: the lists are compared on the rows that had started by now.
    const before = Date.now();
    // What the Calls page asks the server under a tile's address, page after page: the filter alone, no order of its own.
    const behind = async (label: string) => {
      const place = placeFromUrl(parseHash(tile(label).getAttribute('href')!).query);
      expect([place.outcome, place.sort], label).toEqual([undefined, undefined]);
      const out: CallList['calls'] = [];
      for (let cursor = ''; ;) {
        const page = await api.get<CallList>('/admin/v1/calls', { ...placeQuery(place, new Date()), limit: 500, ...(cursor && { cursor }) });
        out.push(...page.calls);
        cursor = page.next_cursor ?? '';
        if (!cursor) return out.filter((r) => Date.parse(r.started_at!) < before);
      }
    };
    const ids = (rows: CallList['calls']) => rows.map((r) => r.id).sort();
    const least = Number(/latency%3A%3E%3D(\d+)/.exec(tile('p95').getAttribute('href')!)![1]);
    expect(least).toBeGreaterThan(0);
    // The day's rows, which the Calls tile opens, are the measure: each list is the ones of them its filter names.
    // On a day with no slow call the p95 list is empty, and true: the demo's p95 is a mean times 1.9, no percentile.
    const day = await behind('Calls');
    expect(day.length).toBeGreaterThan(0);
    expect(day.every((r) => r.operation === 'support.reply')).toBe(true);
    expect(ids(await behind('p95'))).toEqual(ids(day.filter((r) => (r.latency_ms ?? 0) >= least)));
    expect(ids(await behind('Cost'))).toEqual(ids(day.filter((r) => (r.cost_usd ?? 0) > 0)));
  });

  it('says with the error rate what it counts, and on a second line how many calls its link lists when that is another number', async () => {
    // 58 of 1,204 calls ended failed or refused (4.8%); 131 had an attempt that failed, and the next vendor answered 73.
    const { calls } = await renderSettled({ routes: [today([1204, 0.048, 4100, 142.33], 131), ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(lines(tiles()[2])).toEqual(['58 of 1,204 calls failed', '131 had a failed attempt']));
    expect(said()[2].slice(0, 2)).toEqual(['Error rate', '4.8%']);
    const asked = calls.filter((c) => c.path === '/admin/v1/query').map((c) => JSON.parse(c.body!) as { grain: string; measures: string[]; where: string; since: string });
    // The count is of the list's own filter and start.
    expect(asked[1]).toEqual({ grain: 'attempts', measures: ['calls'], where: 'operation:support.reply -status:ok', since: asked[0].since });
    expect(where(tiles()[2])).toEqual(['operation:support.reply -status:ok', null, asked[0].since]);
    expect(tiles()[2].getAttribute('aria-label')).toBe('Error rate, 4.8%, 58 of 1,204 calls failed, 131 had a failed attempt');
    // The two lines share a row where the tile has the room.
    expect(tiles()[2].classList.contains('beside')).toBe(true);
    // The other tiles keep the time they are of.
    expect(said().filter((_, i) => i !== 2).map((t) => t[2])).toEqual(Array(3).fill('Last 24 hours'));
  });

  it('says the failed calls once when every call with a failed attempt ended failed', async () => {
    await renderSettled({ routes: [today([1204, 0.048, 4100, 142.33], 58), ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(tiles()[2].getAttribute('aria-busy')).toBeNull());
    expect(lines(tiles()[2])).toEqual(['58 of 1,204 calls failed']);
    expect(tiles()[2].classList.contains('beside')).toBe(false);
  });

  it('keeps what the error rate counts when the count of its list could not be read', async () => {
    const day = today([1204, 0.048, 4100, 142.33]);
    const half: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: (req, m) => ((JSON.parse(req.body ?? '{}') as { grain?: string }).grain === 'attempts' ? { status: 500, body: { error: { code: 'internal', message: 'no' } } } : day.reply(req, m)),
    };
    await renderSettled({ routes: [half, ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(lines(tiles()[2])).toEqual(['58 of 1,204 calls failed']));
    expect(where(tiles()[2])[0]).toBe('operation:support.reply -status:ok');
  });

  it('says its status in a word after its version, and the numbers behind it in the title', async () => {
    await renderSettled({ routes: [today([24, 0.083, 420, 1]), ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(status()?.textContent).toBe('Failing'));
    expect([status()?.dataset.tone, status()?.title]).toEqual(['fail', 'Failing: 8.3% of 24 calls failed in the last 24 hours']);
    const version = document.querySelector('header.hdr a.chip.mono') as HTMLElement;
    expect(version.compareDocumentPosition(status()!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // Said once: the word is plain text beside its icon, with no chip round it.
    expect(status()?.closest('.chip')).toBeNull();
  });

  it('links no tile when it had no call, and keeps See its calls, which every reader has', async () => {
    const reader: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
    };
    await renderSettled({ routes: [reader, today(null), ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(said().map((t) => t[1])).toEqual(['0', '–', '–', '$0.00']));
    expect(tiles().every((t) => !t.hasAttribute('href'))).toBe(true);
    expect(status()?.textContent).toBe('No calls');
    expect(screen.getByRole('link', { name: 'See its calls' }).getAttribute('href')).toBe('#/calls?operation=support.reply');
    expect(document.querySelectorAll('header.hdr .acts button')).toHaveLength(0);
  });

  it('says when the numbers could not be read, and keeps the page', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no' } } }) };
    await renderSettled({ routes: [broken, ...all], hash: '#/operations/support.reply' });
    await waitFor(() => expect(said().map((t) => [t[1], t[2]])).toEqual(Array(4).fill(['–', 'Could not be read'])));
    expect(status()?.textContent).toBe('Calls not read');
    expect(card('Model')).toBeTruthy();
  });
});

describe("an operation's overview", () => {
  it('puts the Model and Thinking cards first, then the A/B test', async () => {
    await renderSettled({ routes: [running, ...all], hash: '#/operations/support.reply' });
    const titles = [...document.querySelectorAll('.card-h h2')].map((h) => h.textContent);
    expect(titles.slice(0, 3)).toEqual(['Model', 'Thinking', 'A/B test']);
    // A variant's name is a name: the text face, a little heavier than its share.
    const names = [...document.querySelectorAll('.var .vn')];
    expect(names.length).toBeGreaterThan(1);
    expect(names.map((n) => n.className)).toEqual(names.map(() => 'vn'));
  });

  it('names its experiment, its model, its family and its vendors as their tags, each after its label, never as a sentence', async () => {
    await renderSettled({ routes: [running, ...all], hash: '#/operations/support.reply' });
    const link = await screen.findByRole('link', { name: 'Experiment reply-thinking' });
    expect([link.textContent, link.className, link.getAttribute('href')]).toEqual(['reply-thinking', 'chip ol', '#/experiments/reply-thinking']);
    expect(link.parentElement?.textContent).toBe('Experimentreply-thinking');
    // The Model card is labelled lines, every record the tag a list's cell draws.
    const lines = [...card('Model').querySelectorAll('dl.op-model .rg-kvr')].map((r) => [
      r.querySelector('dt')?.textContent, [...r.querySelectorAll('dd a')].map((a) => `${a.className} ${a.getAttribute('href')}`),
    ]);
    expect(lines[0]).toEqual(['Model', ['chip ol #/models/large-1']]);
    expect(lines.at(-1)?.[0]).toBe('Vendors');
    expect((lines.at(-1)?.[1] as string[]).every((a) => a.startsWith('chip ol #/vendors/'))).toBe(true);
    expect(card('Model').textContent).not.toMatch(/served by|, then /i);
    expect(document.querySelector('.rg a.link, .rg button.link')).toBeNull();
  });

  it('names what each card\'s button changes: only the header\'s says Edit', async () => {
    await renderSettled({ routes: [running, ...all], hash: '#/operations/support.reply' });
    const named = (title: string) => [...card(title).querySelectorAll('.card-h button')].map((b) => b.textContent);
    expect([named('Model'), named('Thinking'), named('A/B test'), named('Settings'), named('Privacy and picks')])
      .toEqual([['Change model'], ['Change thinking'], ['Edit variants'], ['Change settings'], ['Change privacy and picks']]);
    expect(screen.getAllByRole('button', { name: 'Edit' })).toHaveLength(1);
    expect(screen.getByRole('button', { name: 'Edit' }).closest('header.hdr')).toBeTruthy();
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

  it('labels the thinking scale with whose levels it draws: the label is over the scale, not a sentence under it', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const label = within(card('Thinking')).getByText(/^Levels of/);
    expect(label.textContent).toBe('Levels of large-1');
    expect(within(label).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
    expect(label.nextElementSibling?.className).toBe('ladder');
    expect(within(card('Thinking')).queryByText(/takes\.$/)).toBeNull();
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
    // The outline link first, then the More menu, then the one filled button.
    expect(header().querySelector('.acts')?.firstElementChild?.textContent).toBe('See its calls');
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

  it("names a family as its tag, after its label on the Model card", async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const families = [...document.querySelectorAll('.rg a[href^="#/families/"]')];
    expect(families.length).toBeGreaterThan(0);
    for (const a of families) expect([a.className, a.closest('.rg-kvr')?.querySelector('dt')?.textContent]).toEqual(['chip ol', 'Family']);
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
