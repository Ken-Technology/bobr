// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { money, NONE } from '../../lib/format';
import { renderSettled } from '../../test/render';
import { fixtures as spendFixtures } from '../spend/fixtures';
import { keyFixtures } from './fixtures';
import { quotaBudgetName } from './quotaFixtures';

// cssOf is a stylesheet of this screen, with its comments removed.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const routes = () => [...keyFixtures(), ...spendFixtures];
// A tab's table is named as the tab: Agents, API keys or People.
const table = (tab = 'Agents') => screen.getByRole('table', { name: tab });
// names are the rows' names, top to bottom; the first cell of a row is its header.
const names = (tab = 'Agents') => within(table(tab)).queryAllByRole('rowheader').map((h) => h.querySelector('a.ent')?.textContent);
const headers = (tab = 'Agents') => within(table(tab)).getAllByRole('columnheader').map((h) => h.textContent);
// row is the row named name.
const row = (name: string, tab = 'Agents') => within(table(tab)).getAllByRole('rowheader').find((h) => h.querySelector('a.ent')?.textContent === name)!.closest('tr')!;
const cell = (name: string, header: string, tab = 'Agents') => row(name, tab).children[headers(tab).indexOf(header)] as HTMLElement;
const value = (name: string, header: string, tab = 'Agents') => cell(name, header, tab).querySelector('.dtbl-v')?.textContent ?? cell(name, header, tab).textContent;
// withCreated ticks Created in the columns menu: the column is off until someone asks for it.
const withCreated = () => {
  fireEvent.click(screen.getByRole('button', { name: /^Columns/ }));
  fireEvent.click(screen.getByRole('checkbox', { name: 'Created' }));
};
// line is the line of figures under the table: who spent how much, and the revoked keys.
const line = () => screen.getByText(/ this month\.|under Revoked\./).textContent;
const scope = (user: { click(e: Element): Promise<void> }, name: 'Live' | 'Revoked') =>
  user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name }));
const QUOTA_WORDS = "A quota counts only the calls this project pays for with its own vendor keys, in its own day or month. Spend counts every call this month, a tenant's own key included.";

// NO_QUOTAS answers no quotas, for a test of the callers spend names alone: a caller with a quota has a row
// whatever spend says.
const NO_QUOTAS: FixtureRoute = { method: 'GET', path: '/admin/v1/quotas', reply: () => ({ body: { quotas: [] } }) };

const me = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// spendRow is a by-caller row; '_other' stands for the row that sums the callers past the limit.
const spendRow = (key: string, cost_usd: number, calls: number) => ({
  key: key === '_other' ? '' : key, ...(key === '_other' ? { others: true } : {}), calls, cost_usd,
  wasted_cost_usd: 0, unpriced_calls: 0, input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0,
  cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0, errors: 0,
});
// answer is a by-caller spend answer of the given rows, for both reads.
const answer = (rows: [string, number, number][]): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/spend',
  reply: () => ({ body: { rows: rows.map(([k, cost, calls]) => spendRow(k, cost, calls)), total: { calls: 0, cost_usd: 0 } } }),
});

describe('agents, API keys and people', () => {
  // The demo spend has rows only for hours gone this month: a fixed clock gives every run the same month.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-15T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('lists every key and person that can spend on its tab, with spend and calls', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    expect(names()).not.toContain('old-ingest');
    expect(names()).not.toContain('triage-agent');
    // Highest spend first; the keys nobody called this month spent $0.00 with no calls.
    expect(names()[0]).toBe('support-bot');
    expect(names().slice(1).sort()).toEqual(['admin', 'ci-deploy', 'dashboard-reader']);
    expect(value('support-bot', 'Spend')).toMatch(/^\$[\d,.]+$/);
    expect(value('admin', 'Spend')).toBe('$0.00');
    expect(value('admin', 'Calls, 7 days')).toBe('0');
    // The role and who created a key.
    expect(value('ci-deploy', 'Role')).toBe('change');
    withCreated();
    expect(cell('ci-deploy', 'Created').querySelector('[title]')!.getAttribute('title')).toMatch(/by ana@example\.com$/);
    // The lines under the table: how many of the rows listed spent how much and the tab's revoked keys, on one
    // line, then what a quota counts. No how-to line.
    expect(line()).toMatch(/^1 of 4 agents spent \$[\d,.]+ this month\. 1 revoked key is under Revoked\.$/);
    expect(line()).toContain(`spent ${value('support-bot', 'Spend')} this month`);
    expect(screen.queryByText(/key of any role with New key/)).toBeNull();
    expect(screen.getByText(QUOTA_WORDS)).toBeTruthy();
    expect(screen.queryByText(/top 1,000/)).toBeNull();
    // The lines sit in the list's scroll box, under the table.
    expect(screen.getByText(QUOTA_WORDS).closest('.lbody')).not.toBeNull();
    // Never a whole key: "bobr_" and 40 base62 characters.
    expect(document.body.textContent).not.toMatch(/bobr_[A-Za-z0-9]{40}/);
    cleanup();

    await renderSettled({ routes: routes(), hash: '#/keys' });
    expect(names('API keys')).toEqual(['checkout-web']);
    expect(value('checkout-web', 'Spend', 'API keys')).toMatch(/^\$[\d,.]+$/);
    expect(value('checkout-web', 'Calls, 7 days', 'API keys')).toMatch(/^[\d,]+$/);
    // The role, then how much more binds the key: its tenant.
    expect(value('checkout-web', 'Role', 'API keys')).toBe('call+1');
    expect(cell('checkout-web', 'Quota', 'API keys').querySelector('.qt.over')).toBeNull();
    expect(line()).toMatch(/^1 of 1 API key spent \$[\d,.]+ this month\. 1 revoked key is under Revoked\.$/);
    expect(document.body.textContent).not.toMatch(/bobr_[A-Za-z0-9]{40}/);
    cleanup();

    // People: the callers that match no key. A person, and bobr's own eval caller, listed for its quota.
    await renderSettled({ routes: routes(), hash: '#/people' });
    expect(names('People')).toEqual(['ana@example.com', 'evals']);
    // A person has no role, no last use and no date: People has none of a key's columns.
    expect(headers('People')).toEqual(['Select', 'Name', 'Kind', 'Spend', 'Quota', 'Calls, 7 days', 'Error rate, 7 days']);
    expect(within(row('ana@example.com', 'People')).queryByRole('button')).toBeNull();
    expect(value('ana@example.com', 'Kind', 'People')).toBe('Person');
    // bobr's own caller is no person, and has its quota with no calls.
    expect(value('evals', 'Kind', 'People')).toBe('bobr itself');
    expect(value('evals', 'Spend', 'People')).toBe('$0.00');
    expect(value('evals', 'Quota', 'People')).toBe('0% of $50.00 a day');
    // A person past a small quota: red, with what that does to the calls, and the cell is the link to its budget.
    const quota = cell('ana@example.com', 'Quota', 'People');
    expect(quota.querySelector('.qt.over')).toBeTruthy();
    expect(quota.querySelector('.qt-t')!.textContent).toMatch(/^[\d,]+% of \$5\.00, blocked$/);
    const budget = quotaBudgetName('caller', 'ana@example.com');
    expect(within(quota).getByRole('link').getAttribute('href')).toBe(`#/budget/${budget}`);
    expect(line()).toMatch(/^1 of 2 people spent \$[\d,.]+ this month\.$/);
  });

  it('says when each key was last used, and sorts by it', async () => {
    // The fixture's keys: admin used 3 minutes ago, support-bot an hour ago, checkout-web 5 hours ago,
    // dashboard-reader 12 days ago, ci-deploy never.
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    const header = within(table()).getByRole('columnheader', { name: /Last used/ });
    expect(header.querySelector('[title]')?.getAttribute('title')).toBe(
      'The last request the key authenticated, to about a minute. People signed in to the app are not keys.',
    );
    // Right after the name.
    expect(headers().indexOf('Last used')).toBe(headers().indexOf('Name') + 1);

    expect(value('support-bot', 'Last used')).toBe('1 h ago');
    expect(cell('support-bot', 'Last used').querySelector('.dtbl-v [title]')?.getAttribute('title')).toBe('Dec 15, 11:00 UTC');
    expect(cell('support-bot', 'Last used').querySelector('.dtbl-v .muted')).not.toBeNull();
    expect(value('admin', 'Last used')).toBe('3 min ago');
    expect(value('dashboard-reader', 'Last used')).toBe('Dec 3');
    expect(value('ci-deploy', 'Last used')).toBe(NONE);

    // The first press of a time is newest first, and puts the keys never used last.
    const head = within(within(table()).getByRole('columnheader', { name: /Last used/ })).getByRole('button');
    await user.click(head);
    expect(names()).toEqual(['admin', 'support-bot', 'dashboard-reader', 'ci-deploy']);
    cleanup();
    await renderSettled({ routes: routes(), hash: '#/keys' });
    expect(value('checkout-web', 'Last used', 'API keys')).toBe('5 h ago');
    cleanup();
    // A person is not a key.
    await renderSettled({ routes: routes(), hash: '#/people' });
    expect(headers('People')).not.toContain('Last used');
  });

  it('gives the year of a last use in another year', async () => {
    // A key nothing has sent for over a year must not read as a date of this year: "Nov 20" on Dec 15
    // reads as last month. Created beside it already gives the year.
    const used: FixtureRoute = {
      method: 'GET', path: '/admin/v1/keys',
      reply: () => ({ body: [
        { id: 'k1', project: 'demo', name: 'old-cron', role: 'call', prefix: 'bobr_aaaaaaa', created_at: '2025-01-10T09:00:00Z', last_used_at: '2025-11-20T09:00:00Z' },
        { id: 'k2', project: 'demo', name: 'nightly', role: 'call', prefix: 'bobr_bbbbbbb', created_at: '2025-01-10T09:00:00Z', last_used_at: '2026-01-05T09:00:00Z' },
      ] }),
    };
    await renderSettled({ routes: [used, ...routes()], hash: '#/keys' });
    expect(value('old-cron', 'Last used', 'API keys')).toBe('Nov 20, 2025');
    expect(value('nightly', 'Last used', 'API keys')).toBe('Jan 5');
    withCreated();
    expect(value('nightly', 'Created', 'API keys')).toBe('Jan 10, 2025');
  });

  it('marks an agent active once it has calls, before its last use is written', async () => {
    // The server writes a last use to about a minute; the calls of the week are counted at once. A key with calls
    // and no last use made its first call just now: it does not read "Not used yet". One with neither still does.
    const fresh: FixtureRoute = {
      method: 'GET', path: '/admin/v1/keys',
      reply: () => ({ body: [
        { id: 'k1', project: 'demo', name: 'support-bot', role: 'change', client: 'claude-code', prefix: 'bobr_aaaaaaa', created_at: '2026-12-15T11:59:00Z' },
        { id: 'k2', project: 'demo', name: 'brand-new', role: 'change', client: 'claude-code', prefix: 'bobr_bbbbbbb', created_at: '2026-12-15T11:59:00Z' },
      ] }),
    };
    const { user } = await renderSettled({ routes: [fresh, ...routes()], hash: '#/agents' });
    expect(Number(value('support-bot', 'Calls, 7 days').replace(/,/g, ''))).toBeGreaterThan(1);
    expect(within(row('support-bot')).getByRole('img', { name: 'Active: made its first calls' })).toBeTruthy();
    expect(within(row('brand-new')).getByRole('img', { name: 'Not used yet' })).toBeTruthy();
    // Its name's card says the same.
    await user.hover(within(row('support-bot')).getByRole('link', { name: 'support-bot' }));
    expect((await screen.findByRole('dialog', { name: 'support-bot' })).textContent).toContain('Active: made its first calls');
  });

  it('draws every role as one outlined chip, a link to Access, with the tenant and the grants in its card', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    for (const name of ['admin', 'ci-deploy', 'dashboard-reader', 'support-bot']) {
      const chips = [...cell(name, 'Role').querySelectorAll('.chip')];
      expect(chips.map((c) => [c.tagName, c.getAttribute('href'), c.classList.contains('ol')])).toEqual([['A', '#/access', true]]);
      expect(cell(name, 'Role').querySelectorAll('.pill')).toHaveLength(0);
    }
    // The grants are in the chip's card, in words.
    fireEvent.mouseEnter(within(cell('support-bot', 'Role')).getByRole('link', { name: 'change' }));
    const grants = await screen.findByRole('dialog', { name: 'Role change' });
    expect(grants.textContent).toContain('sets tenant keys');
    expect(grants.textContent).toContain('sets bucket limits of budget support');
    cleanup();
    // The tenant too, as a link to it.
    await renderSettled({ routes: routes(), hash: '#/keys' });
    fireEvent.mouseEnter(within(cell('checkout-web', 'Role', 'API keys')).getByRole('link', { name: 'call' }));
    const card = await screen.findByRole('dialog', { name: 'Role call' });
    expect(within(card).getByRole('link', { name: 'tenant-a' }).getAttribute('href')).toBe('#/tenants/tenant-a');
    expect(card.textContent).toContain('Make AI calls only.');
  });

  it("links a key's name to its page, and a person's name to their calls this month", async () => {
    await renderSettled({ routes: routes(), hash: '#/keys' });
    const key = within(row('checkout-web', 'API keys')).getByRole('link', { name: 'checkout-web' });
    // Plain text: not the code font, not bold.
    expect([key.getAttribute('href'), key.className]).toEqual(['#/agents/checkout-web', 'ent ky-ell']);
    // Its calls are one step on, from the card the name opens.
    fireEvent.mouseEnter(key);
    const card = await screen.findByRole('dialog', { name: 'checkout-web' });
    expect(within(card).getByRole('link', { name: 'Open its calls' }).getAttribute('href')).toBe('#/calls?q=caller%3Acheckout-web&since=2026-12-01&until=2027-01-01');
    expect(within(card).getByRole('link', { name: 'Open agent' }).getAttribute('href')).toBe('#/agents/checkout-web');
    cleanup();
    await renderSettled({ routes: routes(), hash: '#/people' });
    expect(within(row('ana@example.com', 'People')).getByRole('link', { name: 'ana@example.com' }).getAttribute('href'))
      .toBe('#/calls?q=caller%3Aana%40example.com&since=2026-12-01&until=2027-01-01');
  });

  it("places each cell in a phone's two-line row: the name and the spend first, Last used kept, Created left off", async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    withCreated();
    expect(within(table()).getByRole('columnheader', { name: /Last used/ }).classList.contains('hide-phone')).toBe(false);
    expect(cell('support-bot', 'Last used').classList.contains('hide-phone')).toBe(false);
    expect(cell('support-bot', 'Spend').classList.contains('dtbl-aside')).toBe(true);
    // A second-line cell shows its label before its value.
    for (const h of ['Last used', 'Client', 'Role', 'Quota', 'Calls, 7 days', 'Error rate, 7 days']) {
      expect([h, cell('support-bot', h).classList.contains('dtbl-named')]).toEqual([h, true]);
    }
    expect(cell('support-bot', 'Created').classList.contains('hide-phone')).toBe(true);
    // The quota's link has no least width there.
    const css = await cssOf('keys.css');
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toMatch(/\.ky \.ky-quota\{min-width:0\}/);
    cleanup();
    // A kind says what it is by itself: no label before it.
    await renderSettled({ routes: routes(), hash: '#/people' });
    expect(cell('evals', 'Kind', 'People').classList.contains('dtbl-named')).toBe(false);
  });

  it('keeps every header on one line, its sort mark beside its words', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    for (const h of ['Spend', 'Calls, 7 days', 'Error rate, 7 days', 'Last used']) expect(headers()).toContain(h);
    expect(headers()).not.toContain('Spend this month');
    const css = await cssOf('keys.css');
    expect(css).not.toMatch(/thead th\{[^}]*white-space:normal/);
    expect(css).not.toMatch(/\.dtbl-sort\{[^}]*white-space:normal/);
    cleanup();
    // A kind keeps to one line too ("bobr itself").
    await renderSettled({ routes: routes(), hash: '#/people' });
    expect(cell('evals', 'Kind', 'People').querySelector('.ky-nw')).not.toBeNull();
  });

  it('keeps every cell to one line: a date alone, with who made the key on its hover', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    withCreated();
    for (const name of ['admin', 'ci-deploy', 'dashboard-reader', 'support-bot']) {
      const made = cell(name, 'Created').querySelector('.dtbl-v')!;
      expect(made.children).toHaveLength(1);
      expect(made.firstElementChild!.className).toBe('ky-nw');
      expect(made.textContent).not.toMatch(/ by /);
      // One chip in the role, one link in the quota, nothing stacked.
      expect(cell(name, 'Role').querySelectorAll('.chip')).toHaveLength(1);
    }
    const css = await cssOf('keys.css');
    expect(css).toMatch(/\.ky \.ky-nw\{white-space:nowrap\}/);
    expect(css).toMatch(/\.ky \.ky-role\{[^}]*white-space:nowrap/);
    // The rules of the stacked cells are gone with them.
    expect(css).not.toMatch(/ky-when|ky-by|ky-bound|ky-at/);
  });

  it('shows who revoked a key by the part before the @, and the whole address on its hover', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents?show=revoked' });
    const gone = cell('triage-agent', 'Revoked').querySelector('.dtbl-v')!.firstElementChild!;
    expect(gone.className).toBe('ky-nw');
    expect(gone.textContent).toBe('Dec 12 by bo');
    expect(gone.getAttribute('title')).toMatch(/^Revoked Dec 12, 2026, \d{2}:\d{2} by bo@example\.com$/);
    // Right after the name.
    expect(headers().indexOf('Revoked')).toBe(headers().indexOf('Name') + 1);
    // The quota's own sheet still lets a blocking budget's name wrap on a phone, for the lists that draw QuotaCell.
    const quota = await cssOf('quota.css');
    expect(quota.slice(quota.indexOf('@media (max-width:767px)'))).toMatch(/\.qt \.qt-bud\{width:auto;min-width:0;overflow:visible;white-space:normal;overflow-wrap:anywhere\}/);
  });

  it('writes a quota in grey, as Budgets does: the colour is on the bar', async () => {
    const quota = await cssOf('quota.css');
    expect(quota).toMatch(/\.qt \.qt-t\{font-size:12px;color:var\(--muted\)\}/);
    expect(quota).not.toMatch(/\.qt\.(warn|over) \.qt-t\{/);
    expect(quota).toMatch(/\.qt\.warn \.qt-fill\{background:var\(--amber-dot\)\}/);
    expect(quota).toMatch(/\.qt\.over \.qt-fill\{background:var\(--red-dot\)\}/);
    expect(quota).toMatch(/\.qt \.qt-over\{[^}]*color:var\(--red\)/);
  });

  it('draws a key name at the text weight, as a link to its calls', async () => {
    expect(await cssOf('keys.css')).toMatch(/\.ky \.ky-name\{display:flex;align-items:center;gap:6px;min-width:0\}/);
  });

  it("shows someone who is not an admin the name and the usage, and none of a key's columns", async () => {
    await renderSettled({ routes: [me('read'), ...routes()], hash: '#/agents' });
    expect(headers()).toEqual(['Name', 'Spend', 'Quota', 'Calls, 7 days', 'Error rate, 7 days']);
  });

  it('takes every status term out of the filter when Revoked is picked: two states, a negated one, and the one in the address', async () => {
    // Two states are one term of q. Revoked has no Status field, so a term left there would be a word no row holds.
    const two = await renderSettled({ routes: routes(), hash: '#/agents?q=status:active,unused' });
    await scope(two.user, 'Revoked');
    expect(window.location.hash).toBe('#/agents?show=revoked');
    expect(names()).toEqual(['triage-agent']);
    cleanup();
    // The other terms of q stay as typed, the negated state goes.
    const not = await renderSettled({ routes: routes(), hash: `#/agents?q=${encodeURIComponent('-status:blocked triage -role:admin,read')}` });
    await scope(not.user, 'Revoked');
    expect(new URLSearchParams(window.location.hash.split('?')[1]).get('q')).toBe('triage -role:admin,read');
    expect(new URLSearchParams(window.location.hash.split('?')[1]).get('show')).toBe('revoked');
    expect(names()).toEqual(['triage-agent']);
    cleanup();
    const one = await renderSettled({ routes: routes(), hash: '#/agents?status=active' });
    await scope(one.user, 'Revoked');
    expect(window.location.hash).toBe('#/agents?show=revoked');
    expect(names()).toEqual(['triage-agent']);
  });

  it('lists one kind a tab, and the revoked keys under Revoked, in the address', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    const show = screen.getByRole('group', { name: 'Show' });
    expect(within(show).getAllByRole('button').map((b) => b.textContent)).toEqual(['Live', 'Revoked']);
    expect(names('API keys')).toEqual(['checkout-web']);
    // Live is where the tab opens: picking it changes no address.
    await scope(user, 'Live');
    expect(window.location.hash).toBe('#/keys');
    await scope(user, 'Revoked');
    expect(window.location.hash).toBe('#/keys?show=revoked');
    expect(names('API keys')).toEqual(['old-ingest']);
    cleanup();
    const agents = await renderSettled({ routes: routes(), hash: '#/agents' });
    expect(names().sort()).toEqual(['admin', 'ci-deploy', 'dashboard-reader', 'support-bot']);
    await scope(agents.user, 'Revoked');
    expect(window.location.hash).toBe('#/agents?show=revoked');
    expect(names()).toEqual(['triage-agent']);
    // A revoked key says when and by whom, and has no Revoke.
    expect(value('triage-agent', 'Revoked')).toMatch(/^.+ by bo$/);
    expect(within(row('triage-agent')).queryByRole('button')).toBeNull();
    expect(screen.queryByText(/under Revoked/)).toBeNull();
    cleanup();
    // People are the callers with no key, bobr's own among them. They have no revoked half.
    await renderSettled({ routes: routes(), hash: '#/people' });
    expect(names('People')).toEqual(['ana@example.com', 'evals']);
    expect(screen.queryByRole('group', { name: 'Show' })).toBeNull();
  });

  it('resorts by a column head', async () => {
    const { user } = await renderSettled({ routes: [answer([['ci-deploy', 40, 10], ['support-bot', 5, 300], ['admin', 20, 70]]), ...keyFixtures()], hash: '#/agents' });
    expect(names().slice(0, 3)).toEqual(['ci-deploy', 'admin', 'support-bot']);
    const head = (name: string) => within(within(table()).getByRole('columnheader', { name: new RegExp(name) })).getByRole('button');
    // The first press of a number is its highest first.
    await user.click(head('Calls, 7 days'));
    expect(names().slice(0, 3)).toEqual(['support-bot', 'admin', 'ci-deploy']);
    await user.click(head('Name'));
    expect(names()).toEqual(['admin', 'ci-deploy', 'dashboard-reader', 'support-bot']);
  });

  it('reads this month and the last 7 days of spend by caller, and the error rates of the week in one query', async () => {
    const { calls } = await renderSettled({ routes: routes(), hash: '#/agents' });
    const asked = calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/spend');
    // Asked once each, however often the table draws.
    expect(asked.map((c) => [c.query.get('by'), c.query.get('limit')])).toEqual([['caller', '1000'], ['caller', '1000']]);
    expect(asked.map((c) => c.query.get('since')).sort()).toEqual(['2026-12-01T00:00:00Z', '2026-12-09T00:00:00Z']);
    const queries = calls.filter((c) => c.path === '/admin/v1/query');
    expect(queries.map((c) => [c.method, JSON.parse(c.body!)])).toEqual([['POST', {
      grain: 'calls', measures: ['calls', 'error_rate'], by: ['caller'], since: '2026-12-09T00:00:00Z', limit: 50, order: '-calls',
    }]]);
  });

  it("counts the calls a renamed key made under its former name in its error rate, and opens them from its card", async () => {
    // support-bot was helper-old until this week: a call keeps the name its key had when it was made.
    const renamed: FixtureRoute = {
      method: 'GET', path: '/admin/v1/changes',
      reply: () => ({ body: { changes: [{
        id: 91, project: 'demo', kind: 'key', name: 'support-bot', version: 2, renamed_from: 'helper-old', before: { name: 'helper-old', role: 'change' },
        after: { name: 'support-bot', role: 'change' }, reason: '', actor: 'bo', actor_kind: 'user', created_at: '2026-12-14T10:00:00Z',
      }], next_cursor: '' } }),
    };
    const rates: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: () => ({ body: {
        columns: [{ name: 'caller', kind: 'key' }, { name: 'calls', kind: 'measure' }, { name: 'error_rate', kind: 'measure' }],
        rows: [{ keys: ['support-bot'], values: [100, 0.01] }, { keys: ['helper-old'], values: [300, 0.05] }],
        totals: { keys: [], values: [400, 0.04] }, filters: [], source: 'raw', approximate: false,
      } }),
    };
    await renderSettled({ routes: [renamed, rates, ...routes()], hash: '#/agents' });
    // 1 of 100 under the new name and 15 of 300 under the old one.
    const rate = cell('support-bot', 'Error rate, 7 days').querySelector('.ky-err')!;
    expect([rate.textContent, rate.getAttribute('title')]).toEqual(['4.0%', '16 of 400 calls failed']);
    // The card's way to its calls lists them under both names.
    within(row('support-bot')).getByRole('link', { name: 'support-bot' }).focus();
    const tip = await screen.findByRole('dialog', { name: 'support-bot' });
    expect(within(tip).getByText('4.0% errors')).toBeTruthy();
    expect(within(tip).getByRole('link', { name: 'Open its calls' }).getAttribute('href')).toMatch(/^#\/calls\?q=caller%3Asupport-bot%2Chelper-old&/);
    // A key that was never renamed keeps the plain address.
    within(row('ci-deploy')).getByRole('link', { name: 'ci-deploy' }).focus();
    const other = await screen.findByRole('dialog', { name: 'ci-deploy' });
    expect(within(other).getByRole('link', { name: 'Open its calls' }).getAttribute('href')).toMatch(/^#\/calls\?q=caller%3Aci-deploy&/);
  });

  it('shows each caller its error rate over the week, red over 5%, and a dash when the query fails', async () => {
    const rates = (rows: [string, number, number | null][]): FixtureRoute => ({
      method: 'POST', path: '/admin/v1/query',
      reply: () => ({ body: {
        columns: [{ name: 'caller', kind: 'key' }, { name: 'calls', kind: 'measure' }, { name: 'error_rate', kind: 'measure' }],
        rows: rows.map(([caller, n, rate]) => ({ keys: [caller], values: [n, rate] })), totals: { keys: [], values: [0, 0] }, filters: [], source: 'raw', approximate: false,
      } }),
    });
    await renderSettled({ routes: [rates([['support-bot', 2927, 0.024], ['ci-deploy', 212, 0.0613], ['admin', 0, null]]), ...routes()], hash: '#/agents' });
    expect(value('support-bot', 'Error rate, 7 days')).toBe('2.4%');
    expect(cell('support-bot', 'Error rate, 7 days').querySelector('.ky-err')!.className).toBe('ky-err');
    const bad = cell('ci-deploy', 'Error rate, 7 days').querySelector('.ky-err')!;
    expect([bad.textContent, bad.className, bad.getAttribute('title')]).toEqual(['6.1%', 'ky-err ky-bad', '13 of 212 calls failed']);
    // No call, or not among the callers the query names: the dash.
    expect(value('admin', 'Error rate, 7 days')).toBe(NONE);
    expect(value('dashboard-reader', 'Error rate, 7 days')).toBe(NONE);
    expect(await cssOf('keys.css')).toMatch(/\.ky \.ky-bad\{color:var\(--red\)\}/);
    cleanup();
    // Without an answer every row has the dash, and nothing else changes.
    const down: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no query' } } }) };
    await renderSettled({ routes: [down, ...routes()], hash: '#/agents' });
    expect(names().map((n) => value(n!, 'Error rate, 7 days'))).toEqual([NONE, NONE, NONE, NONE]);
    expect(value('support-bot', 'Spend')).toMatch(/^\$[\d,.]+$/);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('writes a revoked date and who revoked the key on one line, after the name', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await scope(user, 'Revoked');
    const revoked = [...table('API keys').querySelectorAll('.ky-nw')].filter((d) => d.getAttribute('title')?.startsWith('Revoked '));
    expect(revoked.map((d) => d.textContent)).toEqual(['Dec 6 by ana']);
    expect(revoked[0].getAttribute('title')).toMatch(/^Revoked Dec 6, 2026, \d{2}:\d{2} by ana@example\.com$/);
    // Under Revoked the last use stays, and the date it was made once Created is ticked, each one line. A revoked
    // row is dimmed.
    expect(headers('API keys')).toEqual(['Status', 'Name', 'Revoked', 'Last used', 'Role', 'Spend', 'Quota', 'Calls, 7 days', 'Error rate, 7 days']);
    withCreated();
    expect(headers('API keys').at(-1)).toBe('Created');
    expect(row('old-ingest', 'API keys').classList.contains('dtbl-dim')).toBe(true);
    await scope(user, 'Live');
    expect(row('checkout-web', 'API keys').classList.contains('dtbl-dim')).toBe(false);
  });

  it('shows someone who is not an admin the callers and their spend, without kinds', async () => {
    const { calls } = await renderSettled({ routes: [me('read'), ...routes()], hash: '#/agents' });
    // The callers spend names, and evals for its quota.
    expect(names().sort()).toEqual(['ana@example.com', 'checkout-web', 'evals', 'support-bot']);
    expect(headers()).not.toContain('Kind');
    expect(value('checkout-web', 'Spend')).toMatch(/^\$[\d,.]+$/);
    expect(screen.queryByRole('group', { name: 'Show' })).toBeNull();
    expect(screen.getByText('Only an admin sees which callers are keys.')).toBeTruthy();
    // They are callers, of no known kind: the line and the count say so.
    expect(line()).toMatch(/^3 of 4 callers spent \$[\d,.]+ this month\.$/);
    expect(within(table()).queryByRole('button', { name: /Revoke/ })).toBeNull();
    expect(calls.filter((c) => c.path === '/admin/v1/keys' || c.path === '/admin/v1/changes')).toHaveLength(0);
  });

  it('shows the rows without spend when spend cannot be read, and tries again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/spend',
      reply: (req, m) => (fail ? { status: 500, body: { error: { code: 'internal', message: 'no spend' } } } : answer([['checkout-web', 4.5, 30]]).reply(req, m)),
    };
    const { user } = await renderSettled({ routes: [flaky, ...keyFixtures()], hash: '#/keys' });
    // The keys are known without spend.
    expect(names('API keys')).toEqual(['checkout-web']);
    expect(value('checkout-web', 'Spend', 'API keys')).toBe('–');
    expect(value('checkout-web', 'Calls, 7 days', 'API keys')).toBe('–');
    expect(screen.getByText(/Could not read spend\./)).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText(/^1 of 1 API key spent \$4\.50 this month\./)).toBeTruthy();
    expect(screen.queryByText(/Could not read spend\./)).toBeNull();
  });

  it('tells whoever lists callers when they could not be read', async () => {
    const broken: FixtureRoute = { method: 'GET', path: '/admin/v1/spend', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no spend' } } }) };
    await renderSettled({ routes: [me('read'), broken, NO_QUOTAS, ...keyFixtures()], hash: '#/agents' });
    expect(screen.queryByRole('table')).toBeNull();
    const failed = screen.getByRole('alert');
    expect(failed.textContent).toContain('Agents did not load');
    expect(failed.textContent).toContain('no spend');
    expect(within(failed).getByRole('button', { name: 'Try again' })).toBeTruthy();
    cleanup();
    // An admin's People too. The callers with a quota keep their rows, with no spend, and the list's foot says why.
    await renderSettled({ routes: [broken, ...keyFixtures()], hash: '#/people' });
    expect(names('People').sort()).toEqual(['ana@example.com', 'evals']);
    expect(value('ana@example.com', 'Spend', 'People')).toBe('–');
    expect(within(document.querySelector('.lbody-foot') as HTMLElement).getByRole('alert').textContent).toContain('no spend');
    expect(within(document.querySelector('.lbody-foot') as HTMLElement).getByRole('button', { name: 'Try again' })).toBeTruthy();
    // Said once: the line under the table is for the tabs whose rows are keys.
    expect(screen.queryByText(/Could not read spend\./)).toBeNull();
  });

  it('says nobody made calls only once spend is read', async () => {
    // A project with no live keys: an empty People list says nobody made calls only when the answers say so,
    // not while they load and not when they fail.
    const noKeys: FixtureRoute = { method: 'GET', path: '/admin/v1/keys', reply: () => ({ body: [] }) };
    let release: (() => void) | undefined;
    const held = new Promise<void>((r) => { release = r; });
    let fail = false;
    const query: FixtureRoute = {
      method: 'GET', path: '/admin/v1/spend',
      reply: async (req, m) => {
        await held;
        return fail ? { status: 500, body: { error: { code: 'internal', message: 'no spend' } } } : answer([]).reply(req, m);
      },
    };
    const { user } = await renderSettled({ routes: [noKeys, query, NO_QUOTAS, ...keyFixtures()], hash: '#/people' });
    expect(await screen.findByRole('status', { name: 'Loading people' })).toBeTruthy();
    expect(screen.queryByText(/made calls/)).toBeNull();

    fail = true;
    release!();
    expect((await screen.findByRole('alert')).textContent).toContain('no spend');
    expect(screen.queryByText(/made calls/)).toBeNull();
    // The keys are known: the API keys tab still says there are none.
    const tabs = within(screen.getByRole('navigation', { name: 'Agents' }));
    await user.click(tabs.getByRole('link', { name: /^API keys/ }));
    expect(await screen.findByText('No API keys yet')).toBeTruthy();

    await user.click(tabs.getByRole('link', { name: /^People/ }));
    expect((await screen.findByRole('alert')).textContent).toContain('no spend');
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Nobody without a key made calls this month')).toBeTruthy();
  });

  it('does not know the spend of a key folded past the top 1,000, and says so', async () => {
    const folded = () => [answer([['checkout-web', 40, 300], ['_other', 2, 10]]), ...keyFixtures()];
    await renderSettled({ routes: folded(), hash: '#/keys' });
    expect(value('checkout-web', 'Spend', 'API keys')).toBe('$40.00');
    expect(names('API keys')).not.toContain('');
    expect(screen.getByText('Spend of callers past the top 1,000 is summed into one row.')).toBeTruthy();
    expect(line()).toMatch(/^1 of 1 API key spent \$40\.00 this month\./);
    cleanup();
    // A key with no row of its own may be among the folded ones: its spend is not known, and no line counts it.
    await renderSettled({ routes: folded(), hash: '#/agents' });
    expect(value('ci-deploy', 'Spend')).toBe('–');
    expect(screen.getByText('Spend of callers past the top 1,000 is summed into one row.')).toBeTruthy();
    expect(line()).toBe('1 revoked key is under Revoked.');
    cleanup();
    // With some rows known the line says the least.
    await renderSettled({ routes: [answer([['support-bot', 40, 300], ['_other', 2, 10]]), ...keyFixtures()], hash: '#/agents' });
    expect(line()).toBe('At least 1 of 4 agents spent $40.00 or more this month. 1 revoked key is under Revoked.');
  });

  it('counts only the rows it lists: a revoked key that spent this month is under Revoked, not one of them', async () => {
    // triage-agent is revoked but spent $5 this month: it is not one of the agents listed, so the line under the
    // table counts neither it nor its spend. The amount is what the rows listed spent.
    const spent = () => [answer([['checkout-web', 40, 300], ['triage-agent', 5, 20]]), NO_QUOTAS, ...keyFixtures()];
    await renderSettled({ routes: spent(), hash: '#/agents' });
    expect(names()).not.toContain('triage-agent');
    expect(line()).toBe(`0 of ${names().length} agents spent $0.00 this month. 1 revoked key is under Revoked.`);
    cleanup();
    await renderSettled({ routes: spent(), hash: '#/keys' });
    expect(line()).toBe('1 of 1 API key spent $40.00 this month. 1 revoked key is under Revoked.');
    cleanup();
    await renderSettled({ routes: spent(), hash: '#/agents?show=revoked' });
    expect(value('triage-agent', 'Spend')).toBe('$5.00');
  });

  it('knows the month but not the calls of a key when only the week folded callers', async () => {
    // The two reads differ by since: the month is whole, the week summed callers past the top 1,000.
    const byWindow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/spend',
      reply: (req, m) => (req.query.get('since') === '2026-12-01T00:00:00Z'
        ? answer([['checkout-web', 40, 300], ['ana@example.com', 3, 20]])
        : answer([['checkout-web', 10, 90], ['_other', 1, 5]])).reply(req, m),
    };
    await renderSettled({ routes: [byWindow, ...keyFixtures()], hash: '#/keys' });
    expect(value('checkout-web', 'Calls, 7 days', 'API keys')).toBe('90');
    expect(line()).toMatch(/^1 of 1 API key spent \$40\.00 this month\./);
    expect(screen.getByText('Spend of callers past the top 1,000 is summed into one row.')).toBeTruthy();
    cleanup();
    await renderSettled({ routes: [byWindow, ...keyFixtures()], hash: '#/people' });
    expect(value('ana@example.com', 'Spend', 'People')).toBe('$3.00');
    expect(value('ana@example.com', 'Calls, 7 days', 'People')).toBe('–');
    expect(line()).toMatch(/^1 of 2 people spent \$3\.00 this month\./);
    cleanup();
    await renderSettled({ routes: [byWindow, ...keyFixtures()], hash: '#/agents' });
    expect(value('ci-deploy', 'Spend')).toBe('$0.00');
    expect(value('ci-deploy', 'Calls, 7 days')).toBe('–');
  });

  it('lists no row for the calls with no caller, and counts their spend on no tab', async () => {
    const some = () => [answer([['', 5, 10], ['checkout-web', 40, 300]]), ...keyFixtures()];
    await renderSettled({ routes: some(), hash: '#/keys' });
    expect(names('API keys')).toEqual(['checkout-web']);
    expect(line()).toMatch(/^1 of 1 API key spent \$40\.00 this month\./);
    expect(screen.queryByText(/top 1,000/)).toBeNull();
    cleanup();
    await renderSettled({ routes: some(), hash: '#/people' });
    expect(names('People')).not.toContain('');
    expect(names('People')).not.toContain(undefined);
  });

  it('shows the spend Spend shows for the same caller this month', async () => {
    await renderSettled({ routes: routes(), hash: '#/keys' });
    const shown = value('checkout-web', 'Spend', 'API keys');
    const report = (await spendFixtures[0].reply({ method: 'GET', path: '/admin/v1/spend', headers: {},
      query: new URLSearchParams({ by: 'caller', caller: 'checkout-web', since: '2026-12-01T00:00:00Z' }) }, null)) as { body: { total: { cost_usd: number } } };
    expect(shown).toBe(money(report.body.total.cost_usd));
  });

  it('shows an error when the keys do not load, and tries again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/keys',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the keys did not load' } } } : { body: [] }),
    };
    const { user } = await renderSettled({ routes: [flaky, ...routes()], hash: '#/people' });
    expect(within(screen.getByRole('alert')).getByText('the keys did not load')).toBeTruthy();
    // No caller reads as a person while nothing says which callers are keys.
    expect(screen.queryByRole('table', { name: 'People' })).toBeNull();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    // With no keys every caller is a person, bobr's own aside.
    expect(await screen.findByRole('table', { name: 'People' })).toBeTruthy();
    expect(names('People').sort()).toEqual(['ana@example.com', 'checkout-web', 'evals', 'support-bot']);
    expect(value('checkout-web', 'Kind', 'People')).toBe('Person');
    expect(value('evals', 'Kind', 'People')).toBe('bobr itself');
  });

  it('says a quota past its limit that switches model switched, and calls its key blocked only when the quota blocks', async () => {
    const quotaOf = (over: object): FixtureRoute => ({
      method: 'GET', path: '/admin/v1/quotas',
      reply: () => ({ body: { quotas: [{
        budget: 'quota.caller.support-bot', caller: 'support-bot', limit_usd: 5, window: 'month', alert_at: 0.8,
        at_limit: 'switch', switch_to: 'small-1', spent_usd: 9, share: 1.8, ...over,
      }] } }),
    });
    await renderSettled({ routes: [quotaOf({}), ...routes()], hash: '#/agents' });
    expect(value('support-bot', 'Quota')).toBe('180% of $5.00, switched');
    expect(cell('support-bot', 'Quota').querySelector('.qt.over')).not.toBeNull();
    expect(within(row('support-bot')).getByRole('img', { name: 'Idle: last used 1 h ago' })).toBeTruthy();
    // The model it switched to is in the cell's card, with the amounts.
    fireEvent.mouseEnter(within(cell('support-bot', 'Quota')).getByRole('link'));
    const card = await screen.findByRole('dialog', { name: 'Budget quota.caller.support-bot' });
    expect(card.textContent).toContain('$9.00 of $5.00 a month');
    expect(card.textContent).toContain('At the limit: switch to small-1. Alerts at 80%.');
    expect(within(card).getByRole('link', { name: 'Open budget' }).getAttribute('href')).toBe('#/budget/quota.caller.support-bot');
    cleanup();
    await renderSettled({ routes: [quotaOf({ at_limit: 'block', switch_to: undefined }), ...routes()], hash: '#/agents' });
    expect(value('support-bot', 'Quota')).toBe('180% of $5.00, blocked');
    expect(within(row('support-bot')).getByRole('img', { name: 'Blocked: its quota is used up' }).getAttribute('data-tone')).toBe('fail');
    // Amber from its alert on, before the limit.
    cleanup();
    await renderSettled({ routes: [quotaOf({ spent_usd: 4.5, share: 0.9 }), ...routes()], hash: '#/agents' });
    expect(value('support-bot', 'Quota')).toBe('90% of $5.00');
    expect(cell('support-bot', 'Quota').querySelector('.qt')!.className).toBe('qt warn');
  });
});
