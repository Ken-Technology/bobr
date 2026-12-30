// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { money, NONE } from '../../lib/format';
import { PHONE } from '../../lib/usePhone';
import { renderSettled } from '../../test/render';
import { windowOf } from '../../test/window';
import { errorWords } from '../calls/calls';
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
// headText is a column header's word. A header with help (Quota) holds its mark and its sentence too, after the
// sort button: the word is what a person reads in the header, the button's text.
const headText = (h: Element) => (h.querySelector('.dtbl-sort') ?? h).textContent;
const table = (tab = 'Agents') => screen.getByRole('table', { name: tab });
// names are the rows' names, top to bottom; the first cell of a row is its header.
const names = (tab = 'Agents') => within(table(tab)).queryAllByRole('rowheader').map((h) => h.querySelector('a.ent')?.textContent);
const headers = (tab = 'Agents') => within(table(tab)).getAllByRole('columnheader').map(headText);
// row is the row named name.
const row = (name: string, tab = 'Agents') => within(table(tab)).getAllByRole('rowheader').find((h) => h.querySelector('a.ent')?.textContent === name)!.closest('tr')!;
const cell = (name: string, header: string, tab = 'Agents') => row(name, tab).children[headers(tab).indexOf(header)] as HTMLElement;
const value = (name: string, header: string, tab = 'Agents') => cell(name, header, tab).querySelector('.dtbl-v')?.textContent ?? cell(name, header, tab).textContent;
// withCreated ticks Created in the columns menu: the column is off until someone asks for it.
const withCreated = () => {
  fireEvent.click(screen.getByRole('button', { name: /^Columns/ }));
  fireEvent.click(screen.getByRole('checkbox', { name: 'Created' }));
};
// line is the footer's sentences after its count: the revoked keys, what the rows spent, the notes, every caller.
const line = () => document.querySelector('.lbody-foot .lbody-more')?.textContent ?? '';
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

// cents is a written dollar amount in cents.
const cents = (v: string) => Math.round(Number(v.replace(/[$,]/g, '')) * 100);

describe('agents, API keys and people', () => {
  // The demo spend has rows only for hours gone this month: a fixed clock gives every run the same month.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-15T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('leaves out the counts the row\'s page says where the window has no room: the error rate under 1280px, the calls under 1152px', async () => {
    const w = windowOf(1280);
    try {
      await renderSettled({ routes: routes(), hash: '#/agents' });
      const whole = headers();
      expect(whole.slice(-2)).toEqual(['Calls, 7 days', 'Error rate, 7 days']);
      w.resize(1279);
      expect(headers()).toEqual(whole.slice(0, -1));
      w.resize(1152);
      expect(headers()).toEqual(whole.slice(0, -1));
      w.resize(1024);
      expect(headers()).toEqual(whole.slice(0, -2));
      // The name, the last use, the spend and the quota stay.
      for (const name of ['Agent', 'Last used', 'Spend this month', 'Quota']) expect(headers()).toContain(name);
      // API keys has no Client column, so it keeps both to 1152px and the calls under it; People fits whole.
      cleanup();
      w.resize(1152);
      await renderSettled({ routes: routes(), hash: '#/keys' });
      expect(headers('API keys').slice(-2)).toEqual(['Calls, 7 days', 'Error rate, 7 days']);
      w.resize(1024);
      expect(headers('API keys').slice(-2)).toEqual(['Quota', 'Calls, 7 days']);
      cleanup();
      await renderSettled({ routes: routes(), hash: '#/people' });
      expect(headers('People').slice(-2)).toEqual(['Calls, 7 days', 'Error rate, 7 days']);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('lists every key and person that can spend on its tab, with spend and calls', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    expect(names()).not.toContain('old-ingest');
    expect(names()).not.toContain('triage-agent');
    // Highest spend first; the keys nobody called this month spent $0.00 with no calls.
    expect(names()[0]).toBe('pr-reviewer');
    expect(names().slice(1).sort()).toEqual(['admin', 'ci-deploy', 'dashboard-reader', 'ide-assist', 'ops-agent', 'shop-search', 'support-bot']);
    expect(value('support-bot', 'Spend this month')).toMatch(/^\$[\d,.]+$/);
    expect(value('admin', 'Spend this month')).toBe('$0.00');
    expect(value('admin', 'Calls, 7 days')).toBe('0');
    // The role and who created a key.
    expect(value('ci-deploy', 'Role')).toBe('Change');
    withCreated();
    expect(cell('ci-deploy', 'Created').querySelector('[title]')!.getAttribute('title')).toMatch(/by ana@example\.com$/);
    // The footer's sentences, and no other: the tab's revoked keys, what the rows listed spent, then the
    // project's month. No how-to line, and what a quota counts is the Quota header's help.
    expect(line()).toMatch(/^1 revoked\. \$[\d,.]+ spent this month\. All agents, keys and people spent \$[\d,.]+ this month\.$/);
    // The count before them is the list's noun, and no sentence says "callers": the last one names the three tabs, a link to Spend by caller.
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe('8 agents');
    expect(document.querySelector('.lbody-foot')!.textContent).not.toMatch(/caller/);
    expect(within(document.querySelector<HTMLElement>('.lbody-foot')!).getByRole('link', { name: 'All agents, keys and people' }).getAttribute('href')).toBe('#/spend?by=caller');
    // What the rows listed spent is their Spend cells added up, each rounded to the cent.
    const spent = /^1 revoked\. (\$[\d,.]+) spent this month\./.exec(line())![1];
    expect(Math.abs(cents(spent) - names().reduce((n, name) => n + cents(value(name!, 'Spend this month')), 0))).toBeLessThanOrEqual(names().length);
    expect(screen.queryByText(/key of any role with New key/)).toBeNull();
    expect(screen.queryByText(/top 1,000/)).toBeNull();
    expect(document.querySelector('.lbody-foot')!.textContent).not.toContain('A quota counts');
    expect(within(within(table()).getByRole('columnheader', { name: /Quota/ })).getByRole('tooltip', { hidden: true }).textContent).toBe(QUOTA_WORDS);
    // Never a whole key: "bobr_" and 40 base62 characters.
    expect(document.body.textContent).not.toMatch(/bobr_[A-Za-z0-9]{40}/);
    cleanup();

    await renderSettled({ routes: routes(), hash: '#/keys' });
    expect(names('API keys')).toEqual(['checkout-web']);
    expect(value('checkout-web', 'Spend this month', 'API keys')).toMatch(/^\$[\d,.]+$/);
    expect(value('checkout-web', 'Calls, 7 days', 'API keys')).toMatch(/^[\d,]+$/);
    // The role, then how much more binds the key: its tenant.
    expect(value('checkout-web', 'Role', 'API keys')).toBe('Call+1');
    expect(cell('checkout-web', 'Quota', 'API keys').querySelector('.qt.over')).toBeNull();
    expect(line()).toMatch(/^1 revoked\. \$[\d,.]+ spent this month\. /);
    expect(document.body.textContent).not.toMatch(/bobr_[A-Za-z0-9]{40}/);
    cleanup();

    // People: the callers that match no key. A person, and bobr's own eval caller, listed for its quota.
    await renderSettled({ routes: routes(), hash: '#/people' });
    expect(names('People').sort()).toEqual(['ana@example.com', 'bo@example.com', 'dee@example.com', 'evals']);
    // A person has no role, no last use and no date: People has none of a key's columns.
    expect(headers('People')).toEqual(['Select', 'Name', 'Kind', 'Spend this month', 'Quota', 'Calls, 7 days', 'Error rate, 7 days']);
    expect(within(row('ana@example.com', 'People')).queryByRole('button')).toBeNull();
    expect(value('ana@example.com', 'Kind', 'People')).toBe('Person');
    // bobr's own caller is no person, and has its quota with no calls.
    expect(value('evals', 'Kind', 'People')).toBe('bobr itself');
    expect(value('evals', 'Spend this month', 'People')).toBe('$0.00');
    expect(value('evals', 'Quota', 'People')).toBe('0% of $50.00 a day');
    // A person past a small quota: red, with what that does to the calls, and the cell is the link to its budget.
    const quota = cell('ana@example.com', 'Quota', 'People');
    expect(quota.querySelector('.qt.over')).toBeTruthy();
    expect(quota.querySelector('.qt-t')!.textContent).toMatch(/^[\d,]+% of \$5\.00, blocked$/);
    const budget = quotaBudgetName('caller', 'ana@example.com');
    expect(within(quota).getByRole('link').getAttribute('href')).toBe(`#/budget/${budget}`);
    expect(line()).toMatch(/^\$[\d,.]+ spent this month\. /);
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
    expect(headers().indexOf('Last used')).toBe(headers().indexOf('Agent') + 1);

    expect(value('support-bot', 'Last used')).toBe('1\u00a0h\u00a0ago');
    expect(cell('support-bot', 'Last used').querySelector('.dtbl-v [title]')?.getAttribute('title')).toBe('Dec 15, 11:00 UTC');
    expect(cell('support-bot', 'Last used').querySelector('.dtbl-v .muted')).not.toBeNull();
    expect(value('admin', 'Last used')).toBe('3\u00a0min\u00a0ago');
    expect(value('dashboard-reader', 'Last used')).toBe('Dec 3');
    expect(value('ci-deploy', 'Last used')).toBe(NONE);

    // The first press of a time is newest first, and puts the keys never used last.
    const head = within(within(table()).getByRole('columnheader', { name: /Last used/ })).getByRole('button');
    await user.click(head);
    expect(names()).toEqual(['admin', 'shop-search', 'pr-reviewer', 'ops-agent', 'ide-assist', 'support-bot', 'dashboard-reader', 'ci-deploy']);
    cleanup();
    await renderSettled({ routes: routes(), hash: '#/keys' });
    expect(value('checkout-web', 'Last used', 'API keys')).toBe('5\u00a0h\u00a0ago');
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
    // Its name opens the kit's card of an agent, which says what the row does not: the state is the row's icon.
    await user.hover(within(row('support-bot')).getByRole('link', { name: 'support-bot' }));
    expect((await screen.findByRole('dialog', { name: 'Agent support-bot' })).textContent).not.toContain('Active: made its first calls');
  });

  it('draws every role as one soft tag, never ringed like a button, a link to Access, with the tenant and the grants in its card', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    for (const name of ['admin', 'ci-deploy', 'dashboard-reader', 'support-bot']) {
      // The role comes first, and is the cell's one link; the count of what else binds the key may follow it.
      const [role, ...more] = [...cell(name, 'Role').querySelectorAll('.chip')];
      expect([role.tagName, role.getAttribute('href'), role.className]).toEqual(['A', '#/access', 'chip sm']);
      expect(more.map((c) => [c.tagName, c.textContent, c.getAttribute('title')])).toEqual(
        name === 'support-bot' ? [['SPAN', '+2', 'sets tenant keys, sets bucket limits of budget support']] : []);
      expect(cell(name, 'Role').querySelectorAll('.pill')).toHaveLength(0);
    }
    // The grants are in the chip's card, in words.
    fireEvent.mouseEnter(within(cell('support-bot', 'Role')).getByRole('link', { name: 'Change' }));
    const grants = await screen.findByRole('dialog', { name: 'Role Change' });
    expect(grants.textContent).toContain('sets tenant keys');
    expect(grants.textContent).toContain('sets bucket limits of budget support');
    cleanup();
    // The tenant too, as a link to it.
    await renderSettled({ routes: routes(), hash: '#/keys' });
    fireEvent.mouseEnter(within(cell('checkout-web', 'Role', 'API keys')).getByRole('link', { name: 'Call' }));
    const card = await screen.findByRole('dialog', { name: 'Role Call' });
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
    // The kit's card of an agent, as every list that names one opens: the 24 hours every card counts.
    const card = await screen.findByRole('dialog', { name: 'Agent checkout-web' });
    expect(within(card).getByRole('link', { name: 'Calls, last 24 hours' }).getAttribute('href'))
      .toBe(`#/calls?${new URLSearchParams({ q: 'caller:checkout-web', since: '2026-12-14T12:00:00.000Z' }).toString()}`);
    expect(within(card).getByRole('link', { name: 'Open agent' }).getAttribute('href')).toBe('#/agents/checkout-web');
    cleanup();
    await renderSettled({ routes: routes(), hash: '#/people' });
    expect(within(row('ana@example.com', 'People')).getByRole('link', { name: 'ana@example.com' }).getAttribute('href'))
      .toBe('#/calls?q=caller%3Aana%40example.com&since=2026-12-01&until=2027-01-01');
  });

  it("opens the kit's card of an agent from a name: its quota's amounts under the bar and its last failed attempt with its time, read when it opens", async () => {
    const failed: FixtureRoute = {
      method: 'GET', path: '/admin/v1/calls',
      reply: (req) => ({ body: { next_cursor: '', calls: req.query.get('q') === 'caller:support-bot -status:ok'
        ? [{ id: 'r1', call_id: 'c1', caller: 'support-bot', status: 'error', error_kind: 'rate_limited', vendor: 'fake-a', attempt: 1, started_at: '2026-12-15T09:00:00Z' }] : [] } }),
    };
    const { calls } = await renderSettled({ routes: [failed, ...routes()], hash: '#/agents' });
    // Nothing is asked for a card that is not open.
    expect(calls.some((c) => c.path === '/admin/v1/calls')).toBe(false);
    fireEvent.mouseEnter(within(row('support-bot')).getByRole('link', { name: 'support-bot' }));
    const card = await screen.findByRole('dialog', { name: 'Agent support-bot' });
    const rows = () => Object.fromEntries([...card.querySelectorAll('.hc-row')].map((r) => [r.children[0].textContent, r.children[1].textContent]));
    // It is the kit's line: worded as an attempt, since the call list holds a row an attempt, with the vendor it
    // failed on, and the link opens the attempt's call.
    await waitFor(() => expect(rows()['Last failed attempt']).toBe(`${errorWords('rate_limited')} on fake-a 3\u00a0h\u00a0ago`));
    expect(within(card).getByRole('link', { name: `${errorWords('rate_limited')} on fake-a` }).getAttribute('href')).toBe('#/calls/c1');
    // The time keeps to one line, in a part of its own: a card as narrow as this one would break it between the
    // number and "ago".
    expect(card.querySelector('time')!.closest('.hc-pair > span')).toBeTruthy();
    // The quota is the kit's bar over the amounts the row's percent stands for.
    expect(within(card).getByRole('meter', { name: 'support-bot quota used' }).className).toBe('mtr sm');
    expect(rows()['Monthly quota']).toMatch(/^\$[\d,.]+ of \$3,000\.00/);
    // What the row's own cells say is not said again: no chip of calls, spend or errors, no client and no role.
    expect(card.querySelector('.hc-chips')).toBeNull();
    expect(Object.keys(rows())).toEqual(['Monthly quota', 'Last failed attempt']);
    // One read of the caller's newest attempts that did not answer, of the 24 hours the cards count.
    expect(calls.filter((c) => c.path === '/admin/v1/calls').map((c) => Object.fromEntries(c.query)))
      .toEqual([{ q: 'caller:support-bot -status:ok', since: '2026-12-14T12:00:00.000Z', limit: '5' }]);
    // The screen draws no card of its own: the one card of an agent is the kit's (ui/EntityLink.tsx's AgentCard).
    expect(await cssOf('keys.css')).not.toMatch(/\.ky-c[tq]\b/);
    cleanup();
    // A key with no quota and no failed attempt has the one row, which says so.
    await renderSettled({ routes: [failed, ...routes()], hash: '#/agents' });
    fireEvent.mouseEnter(within(row('ci-deploy')).getByRole('link', { name: 'ci-deploy' }));
    const other = await screen.findByRole('dialog', { name: 'Agent ci-deploy' });
    await waitFor(() => expect(other.textContent).toContain('Last failed attemptNone in 24 hours'));
    expect(other.querySelector('[role="meter"]')).toBeNull();
  });

  it("places each cell in a phone's card of at most four lines: the name, the client and the role with the last use at their right, the calls and the spend, the quota", async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    withCreated();
    const marks = (h: string) => ['dtbl-title', 'dtbl-aside', 'dtbl-named', 'hide-phone'].filter((c) => cell('support-bot', h).classList.contains(c)).join(' ');
    expect(marks('Agent')).toBe('dtbl-title');
    // The client's icon, the role's chip, a number with its noun and the quota's bar say what they are: no label.
    for (const h of ['Client', 'Role', 'Spend this month', 'Quota', 'Calls, 7 days']) expect([h, marks(h)]).toEqual([h, '']);
    // The last use is the time alone, as a list's time is: no label, so no line of its own. A screen reader still
    // hears what it is.
    expect(marks('Last used')).toBe('');
    expect(cell('support-bot', 'Last used').querySelector('.dtbl-lbl')!.textContent).toBe('Last used');
    // The error rate and who made the key are a wider screen's, and the key's page's.
    for (const h of ['Error rate, 7 days', 'Created']) expect([h, marks(h)]).toEqual([h, 'hide-phone']);
    // A number is followed by what it counts, where no header stands over it.
    expect(cell('support-bot', 'Calls, 7 days').querySelector('.ky-n')!.getAttribute('data-unit')).toBe('calls, 7 days');
    expect(cell('support-bot', 'Spend this month').querySelector('.ky-n')!.getAttribute('data-unit')).toBe('this month');
    // A wide table shows the numbers alone.
    expect(value('support-bot', 'Calls, 7 days')).toMatch(/^[\d,]+$/);
    const css = await cssOf('keys.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(css.slice(0, css.indexOf('@media (max-width:767px)'))).not.toContain('.ky-n::after');
    // The quota's link has no least width there.
    expect(phone).toMatch(/\.ky \.ky-quota\{min-width:0\}/);
    // The lines in their order: the last use ends the client's line, at its right; the row's own break after it;
    // then the numbers on one line, the quota on its own with its bar beside its words, and when a key was revoked.
    expect(phone).toMatch(/\.ky \.ky-n::after\{content:" " attr\(data-unit\)/);
    expect(phone).toMatch(/td:has\(\.ky-used\)\{order:5;margin-left:auto;/);
    expect(phone).toMatch(/\.dtbl-row::after\{content:"";order:6;flex-basis:100%/);
    expect([...phone.matchAll(/td:has\(\.(ky-[a-z]+)\)\{order:(\d)/g)].map((m) => `${m[1]} ${m[2]}`)).toEqual(['ky-used 5', 'ky-n 7', 'ky-quota 8', 'ky-gone 9']);
    expect(phone).toMatch(/td:has\(\.ky-quota\) \.qt\{display:flex;flex-direction:row/);
    cleanup();
    // A kind says what it is by itself: no label before it.
    await renderSettled({ routes: routes(), hash: '#/people' });
    expect(cell('evals', 'Kind', 'People').classList.contains('dtbl-named')).toBe(false);
  });

  it('keeps every header on one line, its sort mark beside its words', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    // Spend names its window, as the columns beside it do.
    for (const h of ['Spend this month', 'Calls, 7 days', 'Error rate, 7 days', 'Last used']) expect(headers()).toContain(h);
    expect(headers()).not.toContain('Spend');
    const css = await cssOf('keys.css');
    expect(css).not.toMatch(/thead th\{[^}]*white-space:normal/);
    expect(css).not.toMatch(/\.dtbl-sort\{[^}]*white-space:normal/);
    cleanup();
    // A kind keeps to one line too ("bobr itself").
    await renderSettled({ routes: routes(), hash: '#/people' });
    expect(cell('evals', 'Kind', 'People').querySelector('.ky-nw')).not.toBeNull();
  });

  it('keeps every cell to one line: a date and who made the key, the whole address on its hover', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    withCreated();
    for (const name of ['admin', 'ci-deploy', 'dashboard-reader', 'support-bot']) {
      const made = cell(name, 'Created').querySelector('.dtbl-v')!;
      expect(made.children).toHaveLength(1);
      expect(made.firstElementChild!.className).toBe('ky-nw');
      expect(made.textContent).toMatch(/ by [^@ ]+$/);
      // One role, one link in the quota, nothing stacked.
      expect(cell(name, 'Role').querySelectorAll('a.chip')).toHaveLength(1);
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
    expect(gone.className).toBe('ky-nw ky-gone');
    expect(gone.textContent).toBe('Dec 12 by bo');
    expect(gone.getAttribute('title')).toMatch(/^Revoked Dec 12, 2026, \d{2}:\d{2} by bo@example\.com$/);
    // Right after the name.
    expect(headers().indexOf('Revoked')).toBe(headers().indexOf('Agent') + 1);
    // The quota's own sheet still lets a blocking budget's name wrap on a phone, for the lists that draw QuotaCell.
    const quota = await cssOf('quota.css');
    expect(quota.slice(quota.indexOf('@media (max-width:767px)'))).toMatch(/\.qt \.qt-bud\{width:auto;min-width:0;overflow:visible;white-space:normal;overflow-wrap:anywhere\}/);
  });

  it('writes a quota in grey, as Budgets does: the colour is on the bar', async () => {
    const quota = await cssOf('quota.css');
    expect(quota).toMatch(/\.qt \.qt-t\{font-size:12px;color:var\(--muted\)\}/);
    expect(quota).not.toMatch(/\.qt\.(warn|over) \.qt-t\{/);
    // The bar is the kit's Meter, which has the track, the fill and its amber and red: the sheet only says how
    // wide it may be in a cell.
    expect(quota).not.toMatch(/qt-fill|var\(--track\)|var\(--(amber|red)-dot\)/);
    expect(quota).toMatch(/\.qt \.qt-bar\{max-width:160px\}/);
    expect(quota).toMatch(/\.qt \.qt-over\{[^}]*color:var\(--red\)/);
  });

  it('draws a key name at the text weight, as a link to its calls, and no paragraphs under the table', async () => {
    const css = await cssOf('keys.css');
    expect(css).toMatch(/\.ky \.ky-name\{display:flex;align-items:center;gap:6px;min-width:0\}/);
    expect(css).not.toMatch(/ky-notes|ky-foot/);
  });

  it("shows someone who is not an admin the name and the usage, and none of a key's columns", async () => {
    await renderSettled({ routes: [me('read'), ...routes()], hash: '#/agents' });
    // The Agents list heads its first column "Agent"; API keys and People keep "Name".
    expect(headers()).toEqual(['Agent', 'Spend this month', 'Quota', 'Calls, 7 days', 'Error rate, 7 days']);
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
    expect(names().sort()).toEqual(['admin', 'ci-deploy', 'dashboard-reader', 'ide-assist', 'ops-agent', 'pr-reviewer', 'shop-search', 'support-bot']);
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
    expect(names('People').sort()).toEqual(['ana@example.com', 'bo@example.com', 'dee@example.com', 'evals']);
    expect(screen.queryByRole('group', { name: 'Show' })).toBeNull();
  });

  it('resorts by a column head', async () => {
    const { user } = await renderSettled({ routes: [answer([['ci-deploy', 40, 10], ['support-bot', 5, 300], ['admin', 20, 70]]), ...keyFixtures()], hash: '#/agents' });
    expect(names().slice(0, 3)).toEqual(['ci-deploy', 'admin', 'support-bot']);
    const head = (name: string) => within(within(table()).getByRole('columnheader', { name: new RegExp(name) })).getByRole('button');
    // The first press of a number is its highest first.
    await user.click(head('Calls, 7 days'));
    expect(names().slice(0, 3)).toEqual(['support-bot', 'admin', 'ci-deploy']);
    await user.click(head('Agent'));
    expect(names()).toEqual(['admin', 'ci-deploy', 'dashboard-reader', 'ide-assist', 'ops-agent', 'pr-reviewer', 'shop-search', 'support-bot']);
  });

  it('writes every spend of the column with one precision', async () => {
    // One agent spent under a cent this month: every row has that amount's four decimals (the kit's
    // costDecimals), a key that spent nothing too, so the digits end on one edge.
    await renderSettled({ routes: [answer([['pr-reviewer', 12.5, 40], ['support-bot', 0.0042, 3]]), ...routes()], hash: '#/agents' });
    expect(value('pr-reviewer', 'Spend this month')).toBe('$12.5000');
    expect(value('support-bot', 'Spend this month')).toBe('$0.0042');
    expect(value('admin', 'Spend this month')).toBe('$0.0000');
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

  it("counts the calls a renamed key made under its former name in its error rate", async () => {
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
    expect(names().map((n) => value(n!, 'Error rate, 7 days'))).toEqual(Array(8).fill(NONE));
    expect(value('support-bot', 'Spend this month')).toMatch(/^\$[\d,.]+$/);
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
    expect(headers('API keys')).toEqual(['Status', 'Name', 'Revoked', 'Last used', 'Role', 'Spend this month', 'Quota', 'Calls, 7 days', 'Error rate, 7 days']);
    withCreated();
    expect(headers('API keys').at(-1)).toBe('Created');
    expect(row('old-ingest', 'API keys').classList.contains('dtbl-dim')).toBe(true);
    await scope(user, 'Live');
    expect(row('checkout-web', 'API keys').classList.contains('dtbl-dim')).toBe(false);
  });

  it('shows someone who is not an admin the callers and their spend, without kinds', async () => {
    const { calls } = await renderSettled({ routes: [me('read'), ...routes()], hash: '#/agents' });
    // The callers spend names, and evals for its quota.
    expect(names().sort()).toEqual(['ana@example.com', 'bo@example.com', 'checkout-web', 'dee@example.com', 'evals', 'ide-assist', 'ops-agent', 'pr-reviewer', 'shop-search',
      'support-bot', 'triage-agent']);
    expect(headers()).not.toContain('Kind');
    expect(value('checkout-web', 'Spend this month')).toMatch(/^\$[\d,.]+$/);
    expect(screen.queryByRole('group', { name: 'Show' })).toBeNull();
    expect(screen.getByText('Only an admin sees which of them are keys.')).toBeTruthy();
    // The count is the list's noun, as an admin's is, and no sentence of the footer says "callers".
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe('11 agents');
    expect(line()).toMatch(/^\$[\d,.]+ spent this month\. .*Only an admin sees which of them are keys\.$/);
    expect(document.querySelector('.lbody-foot')!.textContent).not.toMatch(/caller/);
    // Every caller is listed already: no second sum of them.
    expect(line()).not.toMatch(/people spent/);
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
    expect(value('checkout-web', 'Spend this month', 'API keys')).toBe('–');
    expect(value('checkout-web', 'Calls, 7 days', 'API keys')).toBe('–');
    expect(screen.getByText(/Could not read spend\./)).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('$4.50 spent this month.')).toBeTruthy();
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
    expect(value('ana@example.com', 'Spend this month', 'People')).toBe('–');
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
    expect(await screen.findByText('No keys yet')).toBeTruthy();

    await user.click(tabs.getByRole('link', { name: /^People/ }));
    expect((await screen.findByRole('alert')).textContent).toContain('no spend');
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Nobody without a key made calls this month')).toBeTruthy();
  });

  it('does not know the spend of a key folded past the top 1,000, and says so', async () => {
    const folded = () => [answer([['checkout-web', 40, 300], ['_other', 2, 10]]), ...keyFixtures()];
    await renderSettled({ routes: folded(), hash: '#/keys' });
    expect(value('checkout-web', 'Spend this month', 'API keys')).toBe('$40.00');
    expect(names('API keys')).not.toContain('');
    expect(screen.getByText('Spend of keys past the top 1,000 is summed into one row.')).toBeTruthy();
    expect(line()).toMatch(/^1 revoked\. \$40\.00 spent this month\. /);
    // The last line counts the folded spend too, and names no number of spenders to be a least.
    expect(line()).toMatch(/All agents, keys and people spent \$42\.00 this month\.$/);
    expect(document.querySelector('.lbody-foot')!.textContent).not.toMatch(/caller/);
    cleanup();
    // A key with no row of its own may be among the folded ones: its spend is not known, and no sentence sums it.
    await renderSettled({ routes: folded(), hash: '#/agents' });
    expect(value('ci-deploy', 'Spend this month')).toBe('–');
    expect(screen.getByText('Spend of agents past the top 1,000 is summed into one row.')).toBeTruthy();
    expect(line()).toMatch(/^1 revoked\. Spend of agents past the top 1,000 is summed into one row\. /);
    cleanup();
    // With some rows known the sentence says the least.
    await renderSettled({ routes: [answer([['support-bot', 40, 300], ['_other', 2, 10]]), ...keyFixtures()], hash: '#/agents' });
    expect(line()).toMatch(/^1 revoked\. At least \$40\.00 spent this month\. /);
  });

  it('counts only the rows it lists: a revoked key that spent this month is under Revoked, not one of them', async () => {
    // triage-agent is revoked but spent $5 this month: it is not one of the agents listed, so the tab's sentence
    // counts neither it nor its spend. The amount is what the rows listed spent; the project's is every caller's.
    const spent = () => [answer([['checkout-web', 40, 300], ['triage-agent', 5, 20]]), NO_QUOTAS, ...keyFixtures()];
    await renderSettled({ routes: spent(), hash: '#/agents' });
    expect(names()).not.toContain('triage-agent');
    expect(line()).toBe('1 revoked. $0.00 spent this month. All agents, keys and people spent $45.00 this month.');
    cleanup();
    await renderSettled({ routes: spent(), hash: '#/keys' });
    expect(line()).toBe('1 revoked. $40.00 spent this month. All agents, keys and people spent $45.00 this month.');
    cleanup();
    await renderSettled({ routes: spent(), hash: '#/agents?show=revoked' });
    expect(value('triage-agent', 'Spend this month')).toBe('$5.00');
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
    expect(line()).toMatch(/^1 revoked\. \$40\.00 spent this month\. /);
    expect(screen.getByText('Spend of keys past the top 1,000 is summed into one row.')).toBeTruthy();
    cleanup();
    await renderSettled({ routes: [byWindow, ...keyFixtures()], hash: '#/people' });
    expect(value('ana@example.com', 'Spend this month', 'People')).toBe('$3.00');
    expect(value('ana@example.com', 'Calls, 7 days', 'People')).toBe('–');
    expect(line()).toMatch(/^\$3\.00 spent this month\. /);
    cleanup();
    await renderSettled({ routes: [byWindow, ...keyFixtures()], hash: '#/agents' });
    expect(value('ci-deploy', 'Spend this month')).toBe('$0.00');
    expect(value('ci-deploy', 'Calls, 7 days')).toBe('–');
  });

  it('lists no row for the calls with no caller, and counts their spend on no tab', async () => {
    const some = () => [answer([['', 5, 10], ['checkout-web', 40, 300]]), ...keyFixtures()];
    await renderSettled({ routes: some(), hash: '#/keys' });
    expect(names('API keys')).toEqual(['checkout-web']);
    expect(line()).toMatch(/^1 revoked\. \$40\.00 spent this month\. /);
    // Nobody made those calls: the project's line counts one caller, and not their $5.00.
    expect(line()).toMatch(/All agents, keys and people spent \$40\.00 this month\.$/);
    expect(screen.queryByText(/top 1,000/)).toBeNull();
    cleanup();
    await renderSettled({ routes: some(), hash: '#/people' });
    expect(names('People')).not.toContain('');
    expect(names('People')).not.toContain(undefined);
  });

  it('shows the spend Spend shows for the same caller this month', async () => {
    await renderSettled({ routes: routes(), hash: '#/keys' });
    const shown = value('checkout-web', 'Spend this month', 'API keys');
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
    expect(names('People').sort()).toEqual(['ana@example.com', 'bo@example.com', 'checkout-web', 'dee@example.com', 'evals', 'ide-assist', 'ops-agent', 'pr-reviewer', 'shop-search',
      'support-bot', 'triage-agent']);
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
    // Past its limit and letting the calls through is amber, as on Home: red is for a quota that blocks.
    expect(cell('support-bot', 'Quota').querySelector('.qt')!.className).toBe('qt warn');
    expect(cell('support-bot', 'Quota').querySelector('.mtr-fill')!.className).toBe('mtr-fill warn');
    expect(within(row('support-bot')).getByRole('img', { name: 'Idle: last used 1\u00a0h\u00a0ago' })).toBeTruthy();
    // The model it switched to is in the cell's card, with the amounts.
    fireEvent.mouseEnter(within(cell('support-bot', 'Quota')).getByRole('link'));
    const card = await screen.findByRole('dialog', { name: 'Budget quota.caller.support-bot' });
    expect(card.textContent).toContain('$9.00 of $5.00 a month');
    expect(card.textContent).toContain('At the limit: switch to small-1. Alerts at 80%.');
    expect(within(card).getByRole('link', { name: 'Open budget' }).getAttribute('href')).toBe('#/budget/quota.caller.support-bot');
    cleanup();
    await renderSettled({ routes: [quotaOf({ at_limit: 'block', switch_to: undefined }), ...routes()], hash: '#/agents' });
    expect(value('support-bot', 'Quota')).toBe('180% of $5.00, blocked');
    expect(cell('support-bot', 'Quota').querySelector('.qt')!.className).toBe('qt over');
    expect(cell('support-bot', 'Quota').querySelector('.mtr-fill')!.className).toBe('mtr-fill fail');
    expect(within(row('support-bot')).getByRole('img', { name: 'Blocked: its quota is used up' }).getAttribute('data-tone')).toBe('fail');
    // Amber from its alert on, before the limit.
    cleanup();
    await renderSettled({ routes: [quotaOf({ spent_usd: 4.5, share: 0.9 }), ...routes()], hash: '#/agents' });
    expect(value('support-bot', 'Quota')).toBe('90% of $5.00');
    expect(cell('support-bot', 'Quota').querySelector('.qt')!.className).toBe('qt warn');
    const bar = within(cell('support-bot', 'Quota')).getByRole('meter', { name: 'support-bot quota used' });
    expect(bar.className).toBe('mtr sm qt-bar');
    expect(bar.querySelector('.mtr-fill')!.className).toBe('mtr-fill warn');
  });
});

describe('a row, the sort and the footer of a tab', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-15T12:00:00Z'));
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  const rows = (tab = 'Agents') => [...table(tab).querySelectorAll<HTMLElement>('tbody > tr.dtbl-row')];
  const head = (name: string, tab = 'Agents') => within(within(table(tab)).getByRole('columnheader', { name: new RegExp(name) })).getByRole('button');
  const foot = () => document.querySelector('.lbody-foot') as HTMLElement;
  // said is the footer's count, and more the sentences after it.
  const said = () => foot().querySelector('[role="status"]')!.textContent;
  const more = () => foot().querySelector('.lbody-more')?.textContent ?? '';

  it("opens a key's page from anywhere in its row, and a person's calls on People", async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    // The row takes the focus and opens what its name links to; the name stays a link of its own, for a new tab.
    const name = within(row('support-bot')).getByRole('link', { name: 'support-bot' });
    expect(name.getAttribute('href')).toBe('#/agents/support-bot');
    expect(name.closest('a a')).toBeNull();
    expect(row('support-bot').tabIndex).toBe(0);
    expect(row('support-bot').classList.contains('click')).toBe(true);
    await user.click(cell('support-bot', 'Calls, 7 days'));
    expect(location.hash).toBe('#/agents/support-bot');
    cleanup();
    // A tick, or the role's own link, is not the row's click.
    const again = await renderSettled({ routes: routes(), hash: '#/agents' });
    await again.user.click(within(row('ci-deploy')).getByRole('checkbox'));
    expect(location.hash).toBe('#/agents');
    cleanup();
    const keys = await renderSettled({ routes: routes(), hash: '#/keys' });
    await keys.user.click(cell('checkout-web', 'Last used', 'API keys'));
    expect(location.hash).toBe('#/agents/checkout-web');
    cleanup();
    const people = await renderSettled({ routes: routes(), hash: '#/people' });
    const calls = '#/calls?q=caller%3Aana%40example.com&since=2026-12-01&until=2027-01-01';
    expect(within(row('ana@example.com', 'People')).getByRole('link', { name: 'ana@example.com' }).getAttribute('href')).toBe(calls);
    await people.user.click(cell('ana@example.com', 'Kind', 'People'));
    expect(location.hash).toBe(calls);
  });

  it('walks the rows with J and K, and opens the one in focus with Enter', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    const first = names()[0]!;
    await user.keyboard('j');
    expect(document.activeElement).toBe(rows()[0]);
    await user.keyboard('j');
    expect(document.activeElement).toBe(rows()[1]);
    // Past the last row J stays on it, and K walks back up; before the first it stays.
    await user.keyboard('jjjjjjjjj');
    expect(document.activeElement).toBe(rows()[rows().length - 1]);
    await user.keyboard('kkkkkkkkkkk');
    expect(document.activeElement).toBe(rows()[0]);
    // The arrows move as the kit's rows do.
    await user.keyboard('{ArrowDown}{ArrowUp}');
    expect(document.activeElement).toBe(rows()[0]);
    await user.keyboard('{Enter}');
    expect(location.hash).toBe(`#/agents/${first}`);
  });

  it('leaves J and K to a field that is typed in, and to an open drawer', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    const search = screen.getByPlaceholderText('Search agents') as HTMLInputElement;
    await user.type(search, 'j');
    expect(document.activeElement).toBe(search);
    expect(search.value).toBe('j');
    await user.clear(search);
    await user.click(within(row('ci-deploy')).getByRole('checkbox'));
    await user.click(within(screen.getByRole('group', { name: 'Selected agents' })).getByRole('button', { name: 'Revoke' }));
    const dialog = screen.getByRole('dialog', { name: 'Revoke ci-deploy' });
    await user.keyboard('j');
    expect(dialog.contains(document.activeElement)).toBe(true);
  });

  it('keeps the sort in the address, and the default out of it', async () => {
    const usage = answer([['ci-deploy', 40, 10], ['support-bot', 5, 300], ['admin', 20, 70]]);
    const { user } = await renderSettled({ routes: [usage, ...keyFixtures()], hash: '#/agents?sort=name' });
    expect(names()).toEqual(['admin', 'ci-deploy', 'dashboard-reader', 'ide-assist', 'ops-agent', 'pr-reviewer', 'shop-search', 'support-bot']);
    expect(within(table()).getByRole('columnheader', { name: /^Agent/ }).getAttribute('aria-sort')).toBe('ascending');
    // The first press of a number is its highest first, a minus in the address; the next turns it.
    await user.click(head('Calls, 7 days'));
    expect(location.hash).toBe('#/agents?sort=-calls');
    expect(names().slice(0, 3)).toEqual(['support-bot', 'admin', 'ci-deploy']);
    await user.click(head('Calls, 7 days'));
    expect(location.hash).toBe('#/agents?sort=calls');
    expect(names().slice(-3)).toEqual(['ci-deploy', 'admin', 'support-bot']);
    // Highest spend first is where the list starts: the address says nothing for it.
    await user.click(head('Spend this month'));
    expect(location.hash).toBe('#/agents');
    expect(names().slice(0, 3)).toEqual(['ci-deploy', 'admin', 'support-bot']);
    cleanup();
    // A sort the list does not have is the default; a reload and a link keep one it has.
    await renderSettled({ routes: [usage, ...keyFixtures()], hash: '#/agents?sort=-nope' });
    expect(names().slice(0, 3)).toEqual(['ci-deploy', 'admin', 'support-bot']);
    expect(within(table()).getByRole('columnheader', { name: /Spend this month/ }).getAttribute('aria-sort')).toBe('descending');
  });

  it('keeps the sort through the scope and the filter, and the filter through a sort', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?sort=name' });
    await user.type(screen.getByPlaceholderText('Search agents'), 'bot');
    expect(new URLSearchParams(location.hash.split('?')[1]).get('sort')).toBe('name');
    expect(new URLSearchParams(location.hash.split('?')[1]).get('q')).toBe('bot');
    await user.click(head('Calls, 7 days'));
    const at = new URLSearchParams(location.hash.split('?')[1]);
    expect([at.get('q'), at.get('sort')]).toEqual(['bot', '-calls']);
    await scope(user, 'Revoked');
    const gone = new URLSearchParams(location.hash.split('?')[1]);
    expect([gone.get('show'), gone.get('sort')]).toEqual(['revoked', '-calls']);
  });

  it("says the tab in its footer as the mock does, the notes after it, and every caller's spend last", async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    expect(said()).toBe('8 agents');
    // Three sentences after the count, one line at 1280px: the revoked keys, the tab's spend, the project's month.
    const all = /^1 revoked\. (\$[\d,.]+) spent this month\. All agents, keys and people spent (\$[\d,.]+) this month\.$/.exec(more())!;
    expect(all).not.toBeNull();
    // The tab's spend is its rows' added up, each rounded to the cent.
    expect(Math.abs(cents(all[1]) - names().reduce((n, name) => n + cents(value(name!, 'Spend this month')), 0))).toBeLessThanOrEqual(names().length);
    // The revoked ones are one press away, and so is Spend, by caller.
    expect(within(foot()).getByRole('link', { name: '1 revoked' }).getAttribute('href')).toBe('#/agents?show=revoked');
    // What a quota counts is neither a sentence of the footer nor a paragraph under the table.
    expect(foot().textContent).not.toContain('A quota counts');
    expect(document.querySelector('.ky-notes')).toBeNull();
    // The last sentence is what every caller of the project spent, whatever the tab, in the three tabs' own words.
    expect(within(foot()).getByRole('link', { name: 'All agents, keys and people' }).getAttribute('href')).toBe('#/spend?by=caller');
    cleanup();
    await renderSettled({ routes: routes(), hash: '#/keys' });
    expect(said()).toBe('1 key');
    expect(more()).toMatch(new RegExp(`^1 revoked\\. \\$[\\d,.]+ spent this month\\. All agents, keys and people spent \\${all[2]} this month\\.$`));
    cleanup();
    await renderSettled({ routes: routes(), hash: '#/people' });
    expect(said()).toBe('4 people');
    expect(more()).toMatch(new RegExp(`^\\$[\\d,.]+ spent this month\\. All agents, keys and people spent \\${all[2]} this month\\.$`));
    cleanup();
    // Revoked says how many are listed, and the project's line still.
    await renderSettled({ routes: routes(), hash: '#/agents?show=revoked' });
    expect(said()).toBe('1 agent');
    expect(more()).toBe(`All agents, keys and people spent ${all[2]} this month.`);
  });

  it("says what a quota counts in the Quota header's help, a mark of its own beside the name: the name sorts, the mark explains", async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    const header = within(table()).getByRole('columnheader', { name: /Quota/ });
    // The sort button holds the name alone: no word with a dotted underline in it.
    const sort = within(header).getByRole('button', { name: 'Quota' });
    expect(sort.querySelector('.term')).toBeNull();
    // The help is the kit's mark after the button: the sentence is its description, hidden until asked for.
    const word = header.querySelector<HTMLElement>('.dtbl-help .term')!;
    expect(sort.contains(word)).toBe(false);
    const tip = document.getElementById(word.getAttribute('aria-describedby')!)!;
    expect(tip.textContent).toBe(QUOTA_WORDS);
    expect(tip.hidden).toBe(true);
    act(() => word.focus());
    expect(tip.hidden).toBe(false);
    await user.keyboard('{Escape}');
    expect(tip.hidden).toBe(true);
    // A press on the mark explains and sorts nothing.
    await user.click(word);
    expect(tip.hidden).toBe(false);
    expect(window.location.hash).toBe('#/agents');
    expect(header.getAttribute('aria-sort')).toBeNull();
    // A press on the name sorts by the share used, highest first.
    await user.click(sort);
    expect(window.location.hash).toBe('#/agents?sort=-quota');
    expect(header.getAttribute('aria-sort')).toBe('descending');
    // A phone row's label before the quota is the word alone, with no underline and no sentence in it.
    expect(document.querySelector('.dtbl-lbl .term')).toBeNull();
    // The columns menu names the column by its word.
    await user.click(screen.getByRole('button', { name: /^Columns/ }));
    expect(screen.getByRole('checkbox', { name: 'Quota' })).toBeTruthy();
  });

  it('sums the rows a filter leaves, and counts every caller with the calls of none left out', async () => {
    const usage = answer([['ci-deploy', 40, 10], ['support-bot', 5, 300], ['ana@example.com', 2, 3], ['', 100, 9]]);
    const { user } = await renderSettled({ routes: [usage, NO_QUOTAS, ...keyFixtures()], hash: '#/agents' });
    expect(said()).toBe('8 agents');
    expect(more()).toBe('1 revoked. $45.00 spent this month. All agents, keys and people spent $47.00 this month.');
    await user.type(screen.getByPlaceholderText('Search agents'), 'support');
    expect(said()).toBe('1 of 8 agents');
    expect(more()).toBe('1 revoked. $5.00 spent this month. All agents, keys and people spent $47.00 this month.');
  });

  it('on a phone the Filters button counts Revoked, the switch off Live, and Clear filters shows the live keys', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === PHONE, addEventListener: () => {}, removeEventListener: () => {} }));
    try {
      const { user } = await renderSettled({ routes: routes(), hash: '#/agents?show=revoked' });
      await user.click(await screen.findByRole('button', { name: 'Filters, 1 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      expect(within(within(sheet).getByRole('group', { name: 'Show' })).getByRole('button', { name: 'Revoked' }).getAttribute('aria-pressed')).toBe('true');
      await user.click(within(sheet).getByRole('button', { name: 'Clear filters' }));
      expect(location.hash).toBe('#/agents');
      expect(screen.getByRole('button', { name: 'Filters', hidden: true }).textContent).toBe('Filters');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('writes a role as its word, in the cell, the filter and the drawer', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?role=change' });
    expect(value('support-bot', 'Role')).toMatch(/^Change/);
    expect(within(cell('support-bot', 'Role')).getByRole('link', { name: 'Change' }).getAttribute('href')).toBe('#/access');
    // The filter's chip says the word; the address keeps the API's value.
    expect(screen.getByRole('toolbar', { name: 'Agents' }).textContent).toContain('Change');
    expect(screen.getByRole('toolbar', { name: 'Agents' }).textContent).not.toMatch(/\bchange\b/);
    await user.click(within(row('support-bot')).getByRole('checkbox'));
    await user.click(within(screen.getByRole('group', { name: 'Selected agents' })).getByRole('button', { name: 'Change role' }));
    const dialog = screen.getByRole('dialog', { name: 'Change role · support-bot' });
    expect([...dialog.querySelectorAll('option:not([hidden])')].map((o) => o.textContent)).toEqual(['Call', 'Read', 'Change', 'Admin']);
  });
});
