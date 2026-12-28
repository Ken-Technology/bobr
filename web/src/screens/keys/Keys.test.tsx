// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { components } from '../../api/schema';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled, renderWithApp } from '../../test/render';
import { analyticsFixtures } from '../analytics/fixtures';
import { fixtures as spendFixtures } from '../spend/fixtures';
import { keyFixtures } from './fixtures';
import { authors, stamp, stampFull } from './KeysTable';

type APIKey = components['schemas']['APIKey'];
type Change = components['schemas']['Change'];

const me = (role: string, kind = 'user', name = 'bo@example.com'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name, kind, role } }),
});

const reads = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'GET' && c.path === path);
// A tab's table is named as the tab: Agents, API keys or People.
// headText is a column header's word. A header with help (Quota) holds its mark and its sentence too, after the
// sort button: the word is what a person reads in the header, the button's text.
const headText = (h: Element) => (h.querySelector('.dtbl-sort') ?? h).textContent;
const table = (tab = 'Agents') => screen.getByRole('table', { name: tab });
const shown = (tab = 'Agents') => screen.findByRole('table', { name: tab });
// names are the table's rows by name, top to bottom; a row's first cell is its header.
const names = (tab = 'Agents') => within(table(tab)).queryAllByRole('rowheader').map((h) => h.querySelector('a.ent')?.textContent);
// row is the table row whose name is name.
const row = (name: string, tab = 'Agents') => within(table(tab)).getAllByRole('rowheader').find((h) => h.querySelector('a.ent')?.textContent === name)!.closest('tr')!;
// cell is a row's cell under the header named header.
const cell = (name: string, header: string, tab = 'Agents') => {
  const headers = within(table(tab)).getAllByRole('columnheader').map(headText);
  return row(name, tab).children[headers.indexOf(header)] as HTMLElement;
};
// value is what a cell shows, without the label a phone draws before it.
const value = (name: string, header: string, tab = 'Agents') => cell(name, header, tab).querySelector('.dtbl-v')?.textContent ?? cell(name, header, tab).textContent;
// withCreated ticks Created in the columns menu: the column is off until someone asks for it.
const withCreated = () => {
  fireEvent.click(screen.getByRole('button', { name: /^Columns/ }));
  fireEvent.click(screen.getByRole('checkbox', { name: 'Created' }));
};
// scope shows the live keys or the revoked ones of a tab.
const scope = (user: { click(e: Element): Promise<void> }, name: 'Live' | 'Revoked') =>
  user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name }));

// noCalls answers the spend reads: nobody made calls. noQuotas answers no quotas, so no caller has a row for one.
const noCalls: FixtureRoute = { method: 'GET', path: '/admin/v1/spend', reply: () => ({ body: { rows: [], total: { calls: 0, cost_usd: 0 } } }) };
const noQuotas: FixtureRoute = { method: 'GET', path: '/admin/v1/quotas', reply: () => ({ body: { quotas: [] } }) };

// A whole key: "bobr_" and 40 base62 characters. Prefixes are 12 characters, then an ellipsis.
const WHOLE_KEY = /bobr_[A-Za-z0-9]{40}/;

describe('keys', () => {
  it('opens under Agents as its API keys tab, with Connect an agent and New key in the header', async () => {
    renderWithApp({ routes: keyFixtures(), hash: '#/keys' });
    const side = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(side).getByRole('link', { name: 'Agents' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('heading', { level: 1, name: 'Agents' })).toBeTruthy();
    const header = document.querySelector('header.hdr') as HTMLElement;
    // The section's one row of tabs, drawn by its header: Agents, API keys and People, each at its own address.
    const tabs = within(screen.getByRole('navigation', { name: 'Agents' })).getAllByRole('link');
    expect(tabs.map((a) => [a.textContent, a.getAttribute('href'), a.getAttribute('aria-current')]))
      .toEqual([['Agents', '#/agents', null], ['API keys', '#/keys', 'page'], ['People', '#/people', null]]);
    expect(within(header).getByRole('link', { name: 'Connect an agent' }).getAttribute('href')).toBe('#/agents?connect=');
    expect(within(header).getByRole('button', { name: 'New key' })).toBeTruthy();
    // No sub-tabs: the list is the whole page.
    expect(screen.getAllByRole('navigation').filter((n) => n.getAttribute('aria-label') === 'Agents')).toHaveLength(1);
  });

  for (const role of ['read', 'change']) {
    it(`shows a ${role} role the callers without reading keys, says only an admin sees kinds, and still offers Connect an agent`, async () => {
      const { calls } = renderWithApp({ routes: [me(role), ...keyFixtures()], hash: '#/agents' });
      expect(await screen.findByText('Only an admin sees which of them are keys.')).toBeTruthy();
      expect(screen.getByRole('table', { name: 'Agents' })).toBeTruthy();
      const header = document.querySelector('header.hdr') as HTMLElement;
      expect(screen.getByRole('heading', { level: 1, name: 'Agents' })).toBeTruthy();
      // Someone who is not an admin sees one tab, so the header draws no tab row.
      expect(screen.queryByRole('navigation', { name: 'Agents' })).toBeNull();
      expect(within(header).getByRole('link', { name: 'Connect an agent' }).getAttribute('href')).toBe('#/agents?connect=');
      expect(within(header).queryByRole('button', { name: 'New key' })).toBeNull();
      expect(reads(calls, '/admin/v1/keys')).toHaveLength(0);
      expect(reads(calls, '/admin/v1/changes')).toHaveLength(0);
    });
  }

  it('opens from Agents in the sidebar, and is no tab of Spend', async () => {
    const { user } = renderWithApp({ routes: keyFixtures(), hash: '#/spend' });
    const tabs = await screen.findByRole('navigation', { name: 'Spend' });
    expect(within(tabs).queryByRole('link', { name: /keys|agents/i })).toBeNull();
    await user.click(within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Agents' }));
    expect(window.location.hash).toBe('#/agents');
    expect(await shown()).toBeTruthy();
  });

  it('lists live keys, and revoked keys under Revoked, with who made and revoked each, never a whole key', async () => {
    const { calls, user } = renderWithApp({ routes: keyFixtures(), hash: '#/agents' });
    await shown();
    expect([...names()].sort()).toEqual(['admin', 'ci-deploy', 'dashboard-reader', 'ide-assist', 'ops-agent', 'pr-reviewer', 'shop-search', 'support-bot']);
    const ci = row('ci-deploy');
    // The key's first 12 characters are on the name's hover.
    expect(within(ci).getByText('ci-deploy').getAttribute('title')).toBe('ci-deploy, bobr_Zp81mKr…');
    expect(within(ci).getByRole('link', { name: 'Change' })).toBeTruthy();
    // The tab says the kind: no Kind column.
    expect(within(table()).getAllByRole('columnheader').map(headText)).not.toContain('Kind');
    // Created is a column to turn on.
    expect(within(table()).getAllByRole('columnheader').map(headText)).not.toContain('Created');
    withCreated();
    // The date and who made the key on one line, by the part before the @. A key from another year shows the
    // year; the hover has the full date and time and the whole address.
    const made = (name: string) => cell(name, 'Created').querySelector('.ky-nw') as HTMLElement;
    await waitFor(() => expect(made('ci-deploy').getAttribute('title')).toMatch(/^[A-Z][a-z]{2} \d{1,2}, \d{4}, \d{2}:\d{2} by ana@example\.com$/));
    expect(made('ci-deploy').textContent).toMatch(/ by ana$/);
    expect(made('admin').getAttribute('title')).toMatch(/ by bootstrap$/);
    expect(made('admin').textContent).toMatch(/^[A-Z][a-z]{2} \d{1,2}, \d{4} by bootstrap$/);
    // What else binds a key, its tenant and its grants, is a count after its role, which names them on its hover.
    const bot = within(row('support-bot')).getByText('+2');
    expect([bot.className, bot.getAttribute('title')]).toEqual(['chip sm ol', expect.stringMatching(/^\S.+, .+\S$/)]);
    expect(within(row('ci-deploy')).queryByText(/^\+\d/)).toBeNull();
    expect(screen.getByRole('link', { name: '1 revoked' }).closest('.lbody-foot')).not.toBeNull();

    await scope(user, 'Revoked');
    expect(names()).toEqual(['triage-agent']);
    // A revoked key says when and by whom, and has no Revoke.
    const gone = cell('triage-agent', 'Revoked').querySelector('.ky-nw') as HTMLElement;
    expect(gone.textContent).toMatch(/^.+ by bo$/);
    expect(gone.getAttribute('title')).toMatch(/^Revoked [A-Z][a-z]{2} \d{1,2}, \d{4}, \d{2}:\d{2} by bo@example\.com$/);
    expect(within(row('triage-agent')).queryByRole('button')).toBeNull();
    expect(document.body.textContent).not.toMatch(WHOLE_KEY);
    expect(reads(calls, '/admin/v1/changes')[0].query.get('kind')).toBe('key');
  });

  it('lists the API keys and the people on their own tabs, a key with what it is bound to', async () => {
    await renderSettled({ routes: keyFixtures(), hash: '#/keys' });
    expect(names('API keys')).toEqual(['checkout-web']);
    const bound = within(row('checkout-web', 'API keys')).getByText('+1');
    expect(bound.getAttribute('title')).toBe('Tenant tenant-a');
    expect(screen.getByRole('link', { name: '1 revoked' }).closest('.lbody-foot')).not.toBeNull();
    cleanup();
    await renderSettled({ routes: keyFixtures(), hash: '#/keys?show=revoked' });
    expect(names('API keys')).toEqual(['old-ingest']);
    // The date of a key from another year, and who made it.
    withCreated();
    const made = cell('old-ingest', 'Created', 'API keys').querySelector('.ky-nw') as HTMLElement;
    expect(made.textContent).toMatch(/^[A-Z][a-z]{2} \d{1,2}, \d{4} by admin$/);
    expect(made.getAttribute('title')).toMatch(/^[A-Z][a-z]{2} \d{1,2}, \d{4}, \d{2}:\d{2} by admin$/);
    expect(document.body.textContent).not.toMatch(WHOLE_KEY);
    cleanup();
    // The callers with a quota and no key: a person, and bobr's own eval caller.
    await renderSettled({ routes: keyFixtures(), hash: '#/people' });
    expect([...names('People')].sort()).toEqual(['ana@example.com', 'evals']);
    expect(value('ana@example.com', 'Kind', 'People')).toBe('Person');
    expect(value('evals', 'Kind', 'People')).toBe('bobr itself');
    expect(screen.queryByRole('link', { name: /revoked$/ })).toBeNull();
  });

  it('Cancel and Escape close the revoke drawer and send nothing', async () => {
    const { calls, user } = renderWithApp({ routes: keyFixtures(), hash: '#/agents' });
    await shown();
    await user.click(within(row('ci-deploy')).getByRole('checkbox'));
    await user.click(screen.getByRole('button', { name: 'Revoke' }));
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Revoke' }));
    expect(screen.getByRole('dialog', { name: 'Revoke ci-deploy' })).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(calls.filter((c) => c.method !== 'GET' && c.path !== '/admin/v1/query')).toHaveLength(0);
    expect(names()).toContain('ci-deploy');
  });

  it('marks the key you are signed in with, in an outline pill', async () => {
    renderWithApp({ routes: [me('admin', 'key', 'admin'), ...keyFixtures()], hash: '#/agents' });
    await shown();
    expect(within(row('admin')).getByText('you').className).toBe('pill ol');
    expect(within(row('ci-deploy')).queryByText('you')).toBeNull();
  });

  it('says it is loading until the keys come', async () => {
    // answer is set when the request reaches the route, which can be after the screen first says loading.
    let answer: ((r: { body: APIKey[] }) => void) | undefined;
    const slow: FixtureRoute = { method: 'GET', path: '/admin/v1/keys', reply: () => new Promise((r) => { answer = r; }) };
    renderWithApp({ routes: [slow, noCalls, noQuotas, ...keyFixtures()], hash: '#/keys' });
    expect(await screen.findByRole('status', { name: 'Loading API keys' })).toBeTruthy();
    await waitFor(() => expect(answer).toBeDefined());
    expect(screen.getByRole('status', { name: 'Loading API keys' })).toBeTruthy(); // still loading while the request is held
    // The toolbar is there meanwhile: the page is the list.
    expect(screen.getByRole('toolbar', { name: 'API keys' })).toBeTruthy();
    answer!({ body: [] });
    expect(await screen.findByText('No keys yet')).toBeTruthy();
    expect(screen.queryByRole('status', { name: 'Loading API keys' })).toBeNull();
  });

  it('shows an error when the keys do not load, and tries again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/keys',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the keys did not load' } } } : { body: [] }),
    };
    const { user } = renderWithApp({ routes: [flaky, noCalls, noQuotas, ...keyFixtures()], hash: '#/keys' });
    expect(within(await screen.findByRole('alert')).getByText('the keys did not load')).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('No keys yet')).toBeTruthy();
    expect(screen.queryByRole('link', { name: /revoked$/ })).toBeNull();
  });

  it('still lists the keys when the change log does not load, without who made them', async () => {
    const broken: FixtureRoute = {
      method: 'GET', path: '/admin/v1/changes', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no changes' } } }),
    };
    renderWithApp({ routes: [broken, ...keyFixtures()], hash: '#/agents' });
    await shown();
    expect(names()).toHaveLength(8);
    // No author on any key's date.
    withCreated();
    const dates = names().map((n) => cell(n!, 'Created').querySelector('.ky-nw')!.getAttribute('title'));
    expect(dates.join('|')).toMatch(/\d{4}, \d{2}:\d{2}/);
    expect(dates.join('|')).not.toMatch(/ by /);
  });
});

const all = () => [...keyFixtures(), ...spendFixtures, ...analyticsFixtures()];
// counted is the list's footer: "4 agents", "2 of 4 agents".
const counted = () => (document.querySelector('.lbody-foot [role="status"]') as HTMLElement).textContent;
// A quota of support-bot, answered before the fixtures' own: 81.5% of its month used.
const quotaOf = (over = {}): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/quotas',
  reply: () => ({ body: { quotas: [{ budget: 'quota.caller.support-bot', caller: 'support-bot', limit_usd: 5000, window: 'month', alert_at: 0.8, at_limit: 'block', spent_usd: 4075, share: 0.815, ...over }] } }),
});

describe('the three tabs', () => {
  it('list agents, API keys and people at their own addresses, and count them', async () => {
    await renderSettled({ routes: all(), hash: '#/agents' });
    const tabs = within(screen.getByRole('navigation', { name: 'Agents' })).getAllByRole('link');
    // Each tab says how many rows it lists.
    expect(tabs.map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['Agents 8', '#/agents'], ['API keys 1', '#/keys'], ['People 4', '#/people']]);
    expect([...names()].sort()).toEqual(['admin', 'ci-deploy', 'dashboard-reader', 'ide-assist', 'ops-agent', 'pr-reviewer', 'shop-search', 'support-bot']);
    expect(counted()).toBe('8 agents');
    cleanup();
    await renderSettled({ routes: all(), hash: '#/keys' });
    expect(names('API keys')).toEqual(['checkout-web']);
    expect(counted()).toBe('1 key');
    cleanup();
    await renderSettled({ routes: all(), hash: '#/people' });
    expect(names('People')).toContain('ana@example.com');
    expect(names('People')).not.toContain('support-bot');
    expect(counted()).toBe('4 people');
  });

  it("keeps New key and Connect an agent in one order on every tab, and fills the tab's own action", async () => {
    const header = () => document.querySelector('header.hdr') as HTMLElement;
    const filled = () => [...header().querySelectorAll('.btn.pri')].map((b) => b.textContent);
    const order = () => [...header().querySelectorAll('.btn')].map((b) => b.textContent);
    for (const [tab, own] of [['agents', 'Connect an agent'], ['keys', 'New key']]) {
      await renderSettled({ routes: all(), hash: `#/${tab}` });
      expect([tab, order()]).toEqual([tab, ['New key', 'Connect an agent']]);
      expect([tab, filled()]).toEqual([tab, [own]]);
      expect(within(header()).getByRole('link', { name: 'Connect an agent' }).className).toBe(tab === 'agents' ? 'btn pri sm' : 'btn out sm');
      expect(within(header()).getByRole('button', { name: 'New key' }).className).toBe(tab === 'keys' ? 'btn pri sm' : 'btn out sm');
      cleanup();
    }
    // Nobody is made on People: the same two buttons in the same places, and none filled.
    await renderSettled({ routes: all(), hash: '#/people' });
    expect(filled()).toEqual([]);
    expect(order()).toEqual(['New key', 'Connect an agent']);
  });

  it('is one toolbar: the scope, the search, Add filter, then Columns and Row height', async () => {
    await renderSettled({ routes: all(), hash: '#/agents' });
    const bar = screen.getByRole('toolbar', { name: 'Agents' });
    expect(within(within(bar).getByRole('group', { name: 'Show' })).getAllByRole('button').map((b) => b.textContent)).toEqual(['Live', 'Revoked']);
    expect(within(bar).getByPlaceholderText('Search agents')).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Add filter' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: /^Columns/ })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: /^Row height/ })).toBeTruthy();
    // No second row of tabs, and no card around the table.
    expect(screen.getAllByRole('navigation').filter((n) => n.getAttribute('aria-label') === 'Agents')).toHaveLength(1);
    expect(table().closest('.card')).toBeNull();
    cleanup();
    // People has no revoked half: no scope there.
    await renderSettled({ routes: all(), hash: '#/people' });
    const people = screen.getByRole('toolbar', { name: 'People' });
    expect(within(people).queryByRole('group', { name: 'Show' })).toBeNull();
    expect(within(people).getByPlaceholderText('Search people')).toBeTruthy();
  });

  it('shows each key its status first, its client, its role as one chip and its error rate', async () => {
    await renderSettled({ routes: all(), hash: '#/agents' });
    expect(within(row('admin')).getByRole('img', { name: /^Active: used / }).getAttribute('data-tone')).toBe('ok');
    expect(within(row('support-bot')).getByRole('img', { name: /^Idle: last used / }).getAttribute('data-tone')).toBe('none');
    expect(within(row('dashboard-reader')).getByRole('img', { name: /^Stale: last used / }).getAttribute('data-tone')).toBe('warn');
    expect(within(row('ci-deploy')).getByRole('img', { name: 'Not used yet' })).toBeTruthy();
    // The status is the first cell after the row's box.
    expect(row('admin').children[1].querySelector('[role="img"]')).not.toBeNull();
    // A client by its words, after its icon; a key made for none has the dash.
    expect(within(row('support-bot')).getByText('Claude Code').querySelector('svg')).not.toBeNull();
    expect(within(row('ci-deploy')).getByText('Codex')).toBeTruthy();
    expect(value('admin', 'Client')).toBe('–');
    // One chip a role, with the count of what else binds the key; no pill of a tenant or a grant in the row.
    expect(within(row('support-bot')).getByRole('link', { name: 'Change' }).getAttribute('href')).toBe('#/access');
    expect(within(row('support-bot')).getByText('+2')).toBeTruthy();
    expect(row('support-bot').querySelectorAll('.pill')).toHaveLength(0);
    const headers = within(table()).getAllByRole('columnheader').map(headText);
    expect(headers).toEqual(['Select', 'Status', 'Agent', 'Last used', 'Client', 'Role', 'Spend this month', 'Quota', 'Calls, 7 days', 'Error rate, 7 days']);
    // A caller the week's query names has its rate; one with no calls has the dash.
    expect(row('support-bot').querySelector('.ky-err')!.getAttribute('title')).toMatch(/^[\d,]+ of [\d,]+ calls failed$/);
    expect(value('ci-deploy', 'Error rate, 7 days')).toBe('–');
  });

  it('draws a quota on one line, linked to its budget', async () => {
    await renderSettled({ routes: [quotaOf(), ...all()], hash: '#/agents' });
    const link = within(row('support-bot')).getByRole('link', { name: /82% of \$5,000\.00/ });
    expect(link.getAttribute('href')).toBe('#/budget/quota.caller.support-bot');
    expect(link.textContent).toBe('82% of $5,000.00');
    // A row with no quota has the dash, not words.
    expect(value('admin', 'Quota')).toBe('–');
    cleanup();
    // Used up, a quota that blocks says so on the same line, and the key's status with it.
    await renderSettled({ routes: [quotaOf({ spent_usd: 5000, share: 1 }), ...all()], hash: '#/agents' });
    expect(within(row('support-bot')).getByRole('link', { name: /blocked/ }).textContent).toBe('100% of $5,000.00, blocked');
    expect(within(row('support-bot')).getByRole('img', { name: 'Blocked: its quota is used up' }).getAttribute('data-tone')).toBe('fail');
  });

  it('lists revoked keys under the Revoked scope, in the address', async () => {
    const { user } = await renderSettled({ routes: all(), hash: '#/agents?role=change' });
    await scope(user, 'Revoked');
    // Revoked keeps the filter.
    expect(location.hash).toBe('#/agents?role=change&show=revoked');
    expect(names()).toEqual(['triage-agent']);
    expect(within(table()).getByRole('img', { name: /^Revoked / }).getAttribute('data-tone')).toBe('off');
    expect(within(table()).getAllByRole('columnheader').map(headText)).toContain('Revoked');
    // A revoked key takes no action: no boxes. And it has no state to filter by.
    expect(within(table()).queryAllByRole('checkbox')).toEqual([]);
    expect(screen.queryByRole('link', { name: /revoked$/ })).toBeNull();
    await scope(user, 'Live');
    expect(location.hash).toBe('#/agents?role=change');
    expect([...names()].sort()).toEqual(['ci-deploy', 'ops-agent', 'pr-reviewer', 'support-bot']);
  });

  it('searches as you type, without a history entry per letter', async () => {
    const { user } = await renderSettled({ routes: all(), hash: '#/agents' });
    const entries = history.length;
    await user.type(screen.getByPlaceholderText('Search agents'), 'bot');
    expect(names()).toEqual(['support-bot']);
    expect(location.hash).toBe('#/agents?q=bot');
    expect(history.length).toBe(entries);
    expect(counted()).toBe('1 of 8 agents');
    // The plain words look in the client's words too.
    await user.clear(screen.getByPlaceholderText('Search agents'));
    await user.type(screen.getByPlaceholderText('Search agents'), 'codex');
    expect(names()).toEqual(['pr-reviewer', 'ci-deploy']);
  });

  it('filters by a field from the address, keeps the scope, and clears', async () => {
    await renderSettled({ routes: all(), hash: '#/agents?client=codex' });
    expect(names()).toEqual(['pr-reviewer', 'ci-deploy']);
    cleanup();
    await renderSettled({ routes: all(), hash: '#/agents?status=stale' });
    expect(names()).toEqual(['dashboard-reader']);
    cleanup();
    await renderSettled({ routes: all(), hash: '#/agents?q=calls%3A%3E0' });
    expect(names()).toEqual(['pr-reviewer', 'ide-assist', 'support-bot', 'shop-search', 'ops-agent']);
    cleanup();
    const { user } = await renderSettled({ routes: all(), hash: '#/agents?show=revoked&role=call' });
    expect(screen.getByText('No agents match')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(location.hash).toBe('#/agents?show=revoked');
    expect(names()).toEqual(['triage-agent']);
  });

  it("offers each tab its own fields: a key's role and state, an agent's client, and the usage everywhere", async () => {
    const fields = async (user: { click(e: Element): Promise<void> }) => {
      await user.click(screen.getByRole('button', { name: 'Add filter' }));
      return [...(screen.getByLabelText('Field') as HTMLSelectElement).options].map((o) => o.textContent);
    };
    const agents = await renderSettled({ routes: all(), hash: '#/agents' });
    expect(await fields(agents.user)).toEqual(['Role', 'Client', 'Status', 'Spend this month', 'Calls, 7 days']);
    cleanup();
    const revoked = await renderSettled({ routes: all(), hash: '#/agents?show=revoked' });
    expect(await fields(revoked.user)).toEqual(['Role', 'Client', 'Spend this month', 'Calls, 7 days']);
    cleanup();
    const keys = await renderSettled({ routes: all(), hash: '#/keys' });
    expect(await fields(keys.user)).toEqual(['Role', 'Status', 'Spend this month', 'Calls, 7 days']);
    cleanup();
    const people = await renderSettled({ routes: all(), hash: '#/people' });
    expect(await fields(people.user)).toEqual(['Spend this month', 'Calls, 7 days']);
  });

  it('reads a client named like a part of every object as the name it is: the cell, the search, the sort and the filter', async () => {
    // The server takes any slug as a key's client, and constructor is one: a plain table answers it for a key it
    // was never given.
    const fixtures = all();
    const listed = fixtures.find((r) => r.method === 'GET' && r.path === '/admin/v1/keys')!;
    const odd: FixtureRoute = {
      method: 'GET', path: '/admin/v1/keys',
      reply: async (req, m) => {
        const body = (await listed.reply(req, m)).body as APIKey[];
        return { body: [...body, { ...body[0], id: 'key-odd', name: 'odd-runner', prefix: 'bobr_0dd0dd0', client: 'constructor' }] };
      },
    };
    const { user } = await renderSettled({ routes: [odd, ...fixtures], hash: '#/agents' });
    expect(value('odd-runner', 'Client')).toBe('constructor');
    // Sorted by Client, by the words each cell shows; a key with no client comes first.
    await user.click(within(within(table()).getByRole('columnheader', { name: /Client/ })).getByRole('button'));
    expect(names().map((n) => value(n!, 'Client'))).toEqual(['–', '–', '–', 'Claude Code', 'Codex', 'Codex', 'constructor', 'Cursor', 'OpenAI SDK']);
    // The search reads a client's words.
    await user.type(screen.getByPlaceholderText('Search agents'), 'constr');
    expect(names()).toEqual(['odd-runner']);
    await user.clear(screen.getByPlaceholderText('Search agents'));
    // The filter offers the client by its name, takes it, and shows it on its chip.
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    await user.selectOptions(screen.getByLabelText('Field'), 'Client');
    const values = screen.getByRole('combobox', { name: 'Value' }) as HTMLSelectElement;
    expect([...values.options].map((o) => o.textContent)).toEqual(['Claude Code', 'Codex', 'constructor', 'Cursor', 'OpenAI SDK']);
    await user.selectOptions(values, 'constructor');
    await user.click(screen.getByRole('button', { name: 'Add' }));
    expect(names()).toEqual(['odd-runner']);
    expect(location.hash).toBe('#/agents?sort=client&client=constructor');
    expect(screen.getByRole('group', { name: 'Filters' }).textContent).toContain('constructor');
  });

  it("keeps the bulk bar: tick two agents and the actions are today's five", async () => {
    const { user } = await renderSettled({ routes: all(), hash: '#/agents' });
    await user.click(within(row('support-bot')).getByRole('checkbox'));
    await user.click(within(row('ci-deploy')).getByRole('checkbox'));
    const bar = screen.getByRole('group', { name: 'Selected agents' });
    for (const name of ['Set quota', 'Remove quota', 'Change role', 'Rename', 'Revoke']) expect(within(bar).getByRole('button', { name })).toBeTruthy();
    // The bar is docked under the list, as on the other lists.
    expect(bar.className).toBe('bulk-bar foot');
    expect(bar.previousElementSibling?.classList.contains('lbody')).toBe(true);
    // A new filter starts the ticks over.
    await user.type(screen.getByPlaceholderText('Search agents'), 'bot');
    expect(screen.queryByRole('group', { name: 'Selected agents' })).toBeNull();
  });

  it('hides a column and sets the row height from the toolbar, and keeps both for the next visit', async () => {
    const { user } = await renderSettled({ routes: all(), hash: '#/agents' });
    await user.click(screen.getByRole('button', { name: /^Columns/ }));
    await user.click(screen.getByRole('checkbox', { name: 'Client' }));
    expect(within(table()).getAllByRole('columnheader').map(headText)).not.toContain('Client');
    expect(localStorage.getItem('bobr-cols:agents')).toContain('client');
    // The status and the name cannot be hidden.
    expect((screen.getByRole('checkbox', { name: 'Status' }) as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByRole('checkbox', { name: 'Agent' }) as HTMLInputElement).disabled).toBe(true);
    await user.keyboard('{Escape}');
    await user.click(screen.getByRole('button', { name: 'Row height: Comfortable' }));
    await user.click(screen.getByRole('menuitemradio', { name: 'Compact' }));
    expect(table().className).toContain('compact');
    expect(localStorage.getItem('bobr-density:agents')).toContain('compact');
  });

  it('shows someone who is not an admin every caller on Agents, and sends them there from the other two', async () => {
    await renderSettled({ routes: [me('read'), ...all()], hash: '#/agents' });
    expect(screen.queryByRole('navigation', { name: 'Agents' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Show' })).toBeNull();
    expect(names()).toEqual(expect.arrayContaining(['checkout-web', 'support-bot', 'ana@example.com']));
    expect(within(table()).getAllByRole('columnheader').map(headText)).toEqual(['Agent', 'Spend this month', 'Quota', 'Calls, 7 days', 'Error rate, 7 days']);
    expect(screen.getByText('Only an admin sees which of them are keys.')).toBeTruthy();
    // The count is in the list's own noun: no footer of Agents says "callers".
    expect(counted()).toMatch(/^\d+ agents$/);
    expect(document.querySelector('.lbody-foot')!.textContent).not.toMatch(/caller/);
    for (const tab of ['keys', 'people']) {
      cleanup();
      const { calls } = await renderSettled({ routes: [me('read'), ...all()], hash: `#/${tab}` });
      expect(screen.getByText(tab === 'keys' ? 'Only an admin lists API keys' : 'Only an admin lists people')).toBeTruthy();
      expect(screen.getByText('Agents shows every caller and its spend.')).toBeTruthy();
      expect(screen.getByRole('link', { name: 'Open Agents' }).getAttribute('href')).toBe('#/agents');
      expect(screen.queryByRole('toolbar')).toBeNull();
      expect(screen.queryByRole('table')).toBeNull();
      expect(calls.some((c) => c.path === '/admin/v1/keys')).toBe(false);
    }
  });

  it('says so, with a way to try again, when the key list does not load', async () => {
    const down: FixtureRoute = { method: 'GET', path: '/admin/v1/keys', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'The key list is not reachable.' } } }) };
    for (const [tab, label] of [['agents', 'Agents'], ['people', 'People']]) {
      await renderSettled({ routes: [down, ...all()], hash: `#/${tab}` });
      expect(within(screen.getByRole('alert')).getByText(/The key list is not reachable\./)).toBeTruthy();
      expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
      // The toolbar stays: the page is still the list. No caller is listed as a person while nothing says which are keys.
      expect(screen.getByRole('toolbar', { name: label })).toBeTruthy();
      expect(screen.queryByRole('table')).toBeNull();
      cleanup();
    }
  });

  it('shows an empty state with one action on each emptied tab', async () => {
    const empty = () => document.querySelector('.empty') as HTMLElement;
    await renderSettled({ routes: all(), hash: '#/agents', search: '?fixture=empty' });
    expect(screen.getByText('No agents yet')).toBeTruthy();
    expect(screen.getByText('An agent is a key made for a client such as Claude Code, or any key that may read or change the project.')).toBeTruthy();
    expect(within(empty()).getByRole('link', { name: 'Connect an agent' }).getAttribute('href')).toBe('#/agents?connect=');
    expect(empty().querySelectorAll('.btn')).toHaveLength(1);
    cleanup();
    const { user } = await renderSettled({ routes: all(), hash: '#/keys', search: '?fixture=empty' });
    expect(screen.getByText('No keys yet')).toBeTruthy();
    expect(screen.getByText('This tab lists the keys that let an app make AI calls through bobr and nothing else.')).toBeTruthy();
    expect(empty().querySelectorAll('.btn')).toHaveLength(1);
    await user.click(within(empty()).getByRole('button', { name: 'New key' }));
    expect(screen.getByRole('dialog', { name: 'New key' })).toBeTruthy();
    cleanup();
    await renderSettled({ routes: all(), hash: '#/people', search: '?fixture=empty' });
    expect(screen.getByText('Nobody without a key made calls this month')).toBeTruthy();
    expect(screen.getByText('People who call from the playground or with their own sign-in show here once they do.')).toBeTruthy();
    expect(within(empty()).getByRole('link', { name: 'Manage members' }).getAttribute('href')).toBe('#/access');
    cleanup();
    await renderSettled({ routes: all(), hash: '#/agents?show=revoked', search: '?fixture=empty' });
    expect(screen.getByText('No revoked agents')).toBeTruthy();
    expect(screen.getByText('A revoked key stops working at once and stays listed here.')).toBeTruthy();
    expect(within(empty()).getByRole('link', { name: 'Show live agents' }).getAttribute('href')).toBe('#/agents');
    cleanup();
    await renderSettled({ routes: all(), hash: '#/keys?show=revoked', search: '?fixture=empty' });
    expect(screen.getByText('No revoked keys')).toBeTruthy();
    expect(within(empty()).getByRole('link', { name: 'Show live keys' }).getAttribute('href')).toBe('#/keys');
    cleanup();
    await renderSettled({ routes: [me('read'), noCalls, noQuotas, ...all()], hash: '#/agents' });
    expect(screen.getByText('Nobody made calls this month')).toBeTruthy();
    expect(screen.getByText('Callers show here with their spend once they call.')).toBeTruthy();
    expect(within(empty()).getByRole('link', { name: 'Connect an agent' }).getAttribute('href')).toBe('#/agents?connect=');
  });
});

describe('the header, the first action and the New key sheet', () => {
  const header = () => document.querySelector('header.hdr') as HTMLElement;
  const buttons = () => [...header().querySelectorAll('.btn')].map((b) => [b.textContent, b.classList.contains('pri'), b.querySelector('svg') !== null]);
  const empty = () => document.querySelector('.empty') as HTMLElement;

  it('keeps the two buttons in the same places on each tab, the one it fills with its plus', async () => {
    await renderSettled({ routes: all(), hash: '#/agents' });
    expect(buttons()).toEqual([['New key', false, false], ['Connect an agent', true, true]]);
    cleanup();
    await renderSettled({ routes: all(), hash: '#/keys' });
    expect(buttons()).toEqual([['New key', true, true], ['Connect an agent', false, false]]);
    cleanup();
    // Nobody is made on People: no filled button there.
    await renderSettled({ routes: all(), hash: '#/people' });
    expect(buttons()).toEqual([['New key', false, false], ['Connect an agent', false, false]]);
  });

  it('fills the first action in the empty state of a tab with no rows, and not again in the header', async () => {
    await renderSettled({ routes: all(), hash: '#/agents', search: '?fixture=empty' });
    expect(within(empty()).getByRole('link', { name: 'Connect an agent' }).className).toBe('btn pri');
    expect(header().querySelector('.btn.pri')).toBeNull();
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(1);
    cleanup();
    await renderSettled({ routes: all(), hash: '#/keys', search: '?fixture=empty' });
    expect(within(empty()).getByRole('button', { name: 'New key' }).className).toBe('btn pri');
    expect(header().querySelector('.btn.pri')).toBeNull();
    cleanup();
    // People has no first action of its own, and Revoked only leads back: neither is filled.
    await renderSettled({ routes: all(), hash: '#/people', search: '?fixture=empty' });
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(0);
    cleanup();
    await renderSettled({ routes: all(), hash: '#/agents?show=revoked', search: '?fixture=empty' });
    expect(empty().querySelector('.btn.pri')).toBeNull();
    expect([...header().querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Connect an agent']);
    cleanup();
    // A filter that leaves nothing is no empty tab: the header keeps its filled button.
    await renderSettled({ routes: all(), hash: '#/agents?q=zzzz' });
    expect([...header().querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Connect an agent']);
    cleanup();
    // Someone who is not an admin, with no caller yet: the same rule.
    await renderSettled({ routes: [me('read'), noCalls, noQuotas, ...all()], hash: '#/agents' });
    expect(within(empty()).getByRole('link', { name: 'Connect an agent' }).className).toBe('btn pri');
    expect(header().querySelector('.btn.pri')).toBeNull();
  });

  it('holds the New key sheet in the address, and closing it leaves no entry to come back to', async () => {
    // back presses the browser's Back once and waits for the entry it lands on.
    const back = () => act(async () => {
      const landed = new Promise((done) => window.addEventListener('popstate', done, { once: true }));
      history.back();
      await landed;
    });
    const { user } = await renderSettled({ routes: all(), hash: '#/agents' });
    // The Keys tab, reached from Agents: the history holds Agents, then the key list.
    await act(async () => {
      window.location.hash = '#/keys?sort=name';
    });
    await waitFor(() => expect(location.hash).toBe('#/keys?sort=name'));
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    await user.click(await within(header()).findByRole('button', { name: 'New key' }));
    expect(location.hash).toBe('#/keys?sort=name&new');
    const sheet = screen.getByRole('dialog', { name: 'New key' });
    // Closing goes back to the list New key was pressed on: the history is no longer, and holds the list once.
    const entries = history.length;
    await user.click(within(sheet).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull());
    expect(location.hash).toBe('#/keys?sort=name');
    expect(history.length).toBe(entries);
    // So one Back leaves the list.
    await back();
    expect([location.hash, history.length]).toEqual(['#/agents', entries]);
    // Opened by the address alone (a link from Agents), the list takes the sheet's entry: Back skips the sheet.
    await act(async () => {
      window.location.hash = '#/keys?sort=name&new';
    });
    const linked = await screen.findByRole('dialog', { name: 'New key' });
    const held = history.length;
    await user.click(within(linked).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull());
    expect([location.hash, history.length]).toEqual(['#/keys?sort=name', held]);
    await back();
    expect(location.hash).toBe('#/agents');
    cleanup();
    // A link or a reload opens it; someone who is not an admin gets the list alone.
    await renderSettled({ routes: all(), hash: '#/agents?new' });
    expect(screen.getByRole('dialog', { name: 'New key' })).toBeTruthy();
    cleanup();
    await renderSettled({ routes: [me('read'), ...all()], hash: '#/agents?new' });
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
  });
});

describe("the Quota header's help", () => {
  it('stands 4px from its word, and the sort arrow comes after it', async () => {
    await renderSettled({ routes: all(), hash: '#/agents' });
    // The mark is the kit's, beside the sort button and not in it.
    const head = screen.getAllByRole('columnheader').find((h) => h.querySelector('.dtbl-help'))!;
    expect(head.querySelector('.dtbl-sort')!.nextElementSibling!.classList.contains('dtbl-help')).toBe(true);
    const fs = (await import(/* @vite-ignore */ 'node:fs' as string)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/keys.css`, 'utf8');
    // The arrow is drawn over the room the mark keeps after it, so between the word and the mark nothing stands.
    expect(css).toMatch(/\.ky \.dtbl-hd :has\(> \.dtbl-help\) > \.dtbl-sort svg\{position:absolute;/);
    expect(css).toMatch(/\.ky \.dtbl thead \.dtbl-help\{margin:0 \d+px 0 4px\}/);
  });
});

describe('key helpers', () => {
  const change = (name: string, before: object | null, after: object | null, actor: string): Change => ({
    id: 1, project: 'demo', kind: 'key', name, version: 1, before: before as Change['before'], after: after as Change['after'],
    reason: 'r', actor, actor_kind: 'user', created_at: '2026-11-01T00:00:00Z',
  });

  it('authors reads who created and who revoked each key, and skips other kinds', () => {
    const got = authors([
      change('a', { name: 'a' }, null, 'bo@example.com'),
      change('a', null, { name: 'a' }, 'ana@example.com'),
      change('b', null, { name: 'b' }, 'admin'),
      { ...change('c', null, {}, 'x'), kind: 'operation' },
    ]);
    expect(got.get('a')).toEqual({ created: 'ana@example.com', revoked: 'bo@example.com' });
    expect(got.get('b')).toEqual({ created: 'admin' });
    expect(got.has('c')).toBe(false);
  });

  it('stamp shows the year only for a date from another year, and stampFull always has it, with the time', () => {
    const now = new Date(2026, 11, 2, 12, 0);
    const at = (y: number, mo: number, d: number, h = 9, mi = 30) => new Date(y, mo, d, h, mi).toISOString();
    expect(stamp(at(2026, 11, 2, 9, 0), now)).toBe('3\u00a0h\u00a0ago');
    expect(stamp(at(2026, 10, 26), now)).toBe('Nov 26');
    expect(stamp(at(2025, 10, 26), now)).toBe('Nov 26, 2025');
    // Within a day it is "ago", even across a new year.
    expect(stamp(at(2026, 11, 31, 23, 0), new Date(2027, 0, 1, 1, 0))).toBe('2\u00a0h\u00a0ago');
    expect(stamp(at(2026, 11, 30), new Date(2027, 0, 1, 1, 0))).toBe('Dec 30, 2026');
    expect(stampFull(at(2026, 10, 26, 14, 3))).toBe('Nov 26, 2026, 14:03');
  });
});
