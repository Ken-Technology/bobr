// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import { changeSetFixtures, sets } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { PHONE } from '../../lib/usePhone';
import { parseHash } from '../../shell/route';
import { SECTIONS } from '../../shell/sections';
import { renderWithApp } from '../../test/render';
import { replaceHref as replacePage } from '../replace/replace';
import { actSentence } from './ActAction';
import { inboxItems, inboxRoutes } from './fixtures';
import { inboxHref, openHref, replaceHref } from './links';
import type { InboxItem } from './types';
import { byTitle, findTitle, queryTitle } from './testTitle';

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
const table = () => screen.getByRole('table', { name: 'Inbox' });
const rowOf = (title: string) => byTitle(title).closest('tr') as HTMLElement;
const BOBR = 'fake-a lowered the price of small-1: input $0.20 -> $0.18 per 1M tokens.';
const LARGE = 'fake-a lowered the price of large-1: input $3.00 -> $2.40, output $15.00 -> $12.00 per 1M tokens. You set this price by hand.';
// titleOf is the title of the demo's first item of kind: an alert's names the time it started firing.
const titleOf = (kind: string) => inboxItems(new Date()).find((i) => i.kind === kind)!.title;
const dismissCalls = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/inbox/dismiss');
const one = (over: Partial<InboxItem>) => ({ ...inboxItems(new Date())[0], ...over }) as InboxItem;
// holdList is the fixture routes with each list read that matches held until the test calls the release it is given.
function holdList(match: (q: URLSearchParams) => boolean, held: (release: () => void) => void): FixtureRoute[] {
  const routes = inboxRoutes();
  const list = routes.find((r) => r.method === 'GET' && r.path === '/admin/v1/inbox')!;
  const slow: FixtureRoute = {
    ...list,
    reply: (req, m) => (match(req.query) ? new Promise((done) => held(() => done(list.reply(req, m)))) : list.reply(req, m)),
  };
  return [slow, ...routes];
}

describe('inbox', () => {
  it('is the first section, with a count, and the landing page', async () => {
    expect(SECTIONS[0].key).toBe('inbox');
    expect(SECTIONS[0].tabs).toEqual([{ path: 'inbox', label: 'Inbox' }]);
    expect(parseHash('').path).toBe('inbox');
    renderWithApp({ hash: '#', routes: inboxRoutes() });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    const link = within(nav).getByRole('link', { name: /Inbox/ });
    await waitFor(() => expect(link.querySelector('.count')?.textContent).toBe('13'));
    expect(link.getAttribute('aria-current')).toBe('page');
  });

  it('heads the page with the section name alone: its one tab draws no tab row', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    expect(await screen.findByRole('table', { name: 'Inbox' })).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: 'Inbox' })).toBeNull();
    expect(screen.getByRole('navigation', { name: 'Inbox states' })).toBeTruthy();
  });

  it('reads the sidebar count again every minute, on any page', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      let open = 3; // what needs a decision grows by one between reads, as when bobr notices something new
      const count: FixtureRoute = {
        method: 'GET', path: '/admin/v1/inbox',
        reply: () => ({ body: { items: [], counts: { open: open++, auto_applied: 0, dismissed: 0, by_kind: {}, by_group: {} }, next_cursor: '', unavailable: [], truncated: false } }),
      };
      const { calls } = renderWithApp({ hash: '#/nothing', routes: [count] });
      const nav = await screen.findByRole('navigation', { name: 'Sections' });
      const badge = () => within(nav).getByRole('link', { name: /Inbox/ }).querySelector('.count')?.textContent;
      await waitFor(() => expect(badge()).toBe('3'));
      await act(() => vi.advanceTimersByTimeAsync(59_000));
      expect(badge()).toBe('3');
      await act(() => vi.advanceTimersByTimeAsync(1_000));
      await waitFor(() => expect(badge()).toBe('4'));
      expect(calls.filter((c) => c.path === '/admin/v1/inbox').map((c) => c.query.get('limit'))).toEqual(['1', '1']);
    } finally {
      vi.useRealTimers();
    }
  });

  it('opens only an empty address on the inbox: an address that names a page keeps it', () => {
    expect(parseHash('#/').path).toBe('inbox');
    expect(parseHash('#/?state=dismissed')).toMatchObject({ path: 'inbox', rest: [] });
    expect(parseHash('#/spend').path).toBe('spend');
    expect(parseHash('#/budget/fake-a-monthly')).toMatchObject({ path: 'budget', rest: ['fake-a-monthly'] });
  });

  it('lists what needs a decision, newest first, with the counts on the sub-tabs', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    expect(await screen.findByText('13 things need a decision, newest first. Nothing changes until you pick an action.')).toBeTruthy();
    const tabs = screen.getByRole('navigation', { name: 'Inbox states' });
    expect(within(tabs).getAllByRole('link').map((a) => a.textContent)).toEqual(['Needs you13', 'Applied automatically2', 'Dismissed2']);
    const titles = within(table()).getAllByRole('row').slice(1).map((r) => r.querySelector('.ib-title')?.textContent);
    expect(titles[0]).toBe('fake-b lists small-1-1214, which looks like a newer version of small-1 (a guess from its name).');
    expect(titles).toHaveLength(13);
  });

  it('scrolls the sub-tabs to the one that is on when a phone is too narrow for them', async () => {
    // jsdom lays nothing out: the row is 390px wide, as on a phone, and each sub-tab 150px wide with 10px after it,
    // so Dismissed spans 320 to 470.
    const real = HTMLElement.prototype.getBoundingClientRect;
    const spy = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const row = this.closest<HTMLElement>('.tabs.subnav');
      if (!row) return real.call(this);
      if (this === row) return new DOMRect(0, 0, 390, 40);
      return new DOMRect(160 * [...row.children].indexOf(this) - row.scrollLeft, 0, 150, 40);
    });
    try {
      renderWithApp({ hash: '#/inbox?state=dismissed', routes: inboxRoutes() });
      const tabs = await screen.findByRole('navigation', { name: 'Inbox states' });
      expect(within(tabs).getByRole('link', { current: 'page' }).textContent).toMatch(/^Dismissed/);
      expect(tabs.scrollLeft).toBe(80);
    } finally {
      spy.mockRestore();
    }
  });

  it('filters by group, keeping the group in the address', async () => {
    const { user } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    const chips = screen.getByRole('group', { name: 'Show' });
    expect(within(chips).getAllByRole('button').map((b) => b.textContent)).toEqual(
      ['All13', 'Models5', 'Vendors2', 'Spend1', 'Quality4', 'Config1']);
    await user.click(within(chips).getByRole('button', { name: /Quality/ }));
    await waitFor(() => expect(location.hash).toBe('#/inbox?group=quality'));
    expect(within(table()).getAllByRole('row')).toHaveLength(5);
  });

  it('builds the inbox address with the state, group and kind that are not the defaults', () => {
    expect(inboxHref({})).toBe('#/inbox');
    expect(inboxHref({ state: 'open' })).toBe('#/inbox');
    expect(inboxHref({ group: 'models', kind: 'price_change' })).toBe('#/inbox?group=models&kind=price_change');
    expect(inboxHref({ state: 'dismissed', kind: 'alert' })).toBe('#/inbox?state=dismissed&kind=alert');
  });

  it('filters by kind, keeping the kind in the address and sending it to the server', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    const menu = screen.getByRole('combobox', { name: 'Kind' });
    expect((menu as HTMLSelectElement).value).toBe('');
    await user.selectOptions(menu, 'price_change');
    await waitFor(() => expect(location.hash).toBe('#/inbox?kind=price_change'));
    await waitFor(() => expect(within(table()).getAllByRole('row')).toHaveLength(2));
    expect(rowOf('fake-a lowered the price of large-1: input $3.00 -> $2.40, output $15.00 -> $12.00 per 1M tokens. You set this price by hand.')).toBeTruthy();
    expect(calls.filter((c) => c.path === '/admin/v1/inbox' && c.query.get('limit') === '200').at(-1)?.query.get('kind')).toBe('price_change');
    // The state tabs keep the kind; a group the kind is not in drops it.
    const tabs = screen.getByRole('navigation', { name: 'Inbox states' });
    expect(within(tabs).getByRole('link', { name: /Dismissed/ }).getAttribute('href')).toBe('#/inbox?state=dismissed&kind=price_change');
    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: /Models/ }));
    await waitFor(() => expect(location.hash).toBe('#/inbox?group=models&kind=price_change'));
    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: /Quality/ }));
    await waitFor(() => expect(location.hash).toBe('#/inbox?group=quality'));
  });

  it('keeps the Kind menu and its focus while the list of the kind picked is read', async () => {
    let release = () => {};
    const { user } = renderWithApp({ hash: '#/inbox', routes: holdList((q) => q.get('kind') === 'alert', (r) => { release = r; }) });
    await screen.findByRole('table', { name: 'Inbox' });
    const menu = screen.getByRole('combobox', { name: 'Kind' });
    await user.selectOptions(menu, 'alert');
    await waitFor(() => expect(location.hash).toBe('#/inbox?kind=alert'));
    // While the alerts are read, the menu stays where it was, with the focus, and says what was picked.
    expect(screen.getByRole('combobox', { name: 'Kind' })).toBe(menu);
    expect(document.activeElement).toBe(menu);
    expect((menu as HTMLSelectElement).value).toBe('alert');
    release();
    await waitFor(() => expect(within(table()).getAllByRole('row')).toHaveLength(2));
    expect(rowOf(titleOf('alert'))).toBeTruthy();
    expect(document.activeElement).toBe(menu);
  });

  it('shows nothing of the last state tab while another one is read', async () => {
    const { user } = renderWithApp({ hash: '#/inbox?kind=price_change', routes: holdList((q) => q.get('state') === 'dismissed', () => {}) });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(within(screen.getByRole('navigation', { name: 'Inbox states' })).getByRole('link', { name: /Dismissed/ }));
    await waitFor(() => expect(location.hash).toBe('#/inbox?state=dismissed&kind=price_change'));
    expect(screen.queryByRole('table', { name: 'Inbox' })).toBeNull();
    expect(screen.queryByRole('combobox', { name: 'Kind' })).toBeNull();
  });

  it.each(['nope', 'alert'])('offers the kinds of the group shown, and ignores the kind %s, which is not one of them', async (k) => {
    const { calls } = renderWithApp({ hash: `#/inbox?group=spend&kind=${k}`, routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    const menu = screen.getByRole('combobox', { name: 'Kind' });
    expect(within(menu).getAllByRole('option').map((o) => o.textContent)).toEqual(['Every kind', 'Price drift', 'Budgets']);
    expect(calls.filter((c) => c.path === '/admin/v1/inbox').every((c) => !c.query.has('kind'))).toBe(true);
  });

  it('draws no Kind menu on a chip that holds one kind', async () => {
    renderWithApp({ hash: '#/inbox?group=config', routes: inboxRoutes() });
    await screen.findByRole('group', { name: 'Show' });
    expect(screen.queryByRole('combobox', { name: 'Kind' })).toBeNull();
  });

  it('says when a kind has nothing', async () => {
    renderWithApp({ hash: '#/inbox?kind=gone', routes: inboxRoutes() });
    expect(await screen.findByText('Nothing of this kind')).toBeTruthy();
  });

  it.each([
    ['#/inbox', 'The list holds the newest 1,000 stored items, so older ones are left out. Pick a kind to list more of one kind.'],
    ['#/inbox?kind=alert', 'The list holds the newest 1,000 stored items of this kind, so older ones are left out.'],
  ])('says when the list at %s was cut at the stored items it reads', async (hash, text) => {
    const cut: FixtureRoute = {
      method: 'GET', path: '/admin/v1/inbox',
      reply: () => ({ body: { items: [], counts: { open: 0, auto_applied: 0, dismissed: 0, by_kind: {}, by_group: {} }, next_cursor: '', unavailable: [], truncated: true } }),
    };
    renderWithApp({ hash, routes: [cut] });
    expect(await screen.findByText(text)).toBeTruthy();
  });

  it('draws each row its actions in its order, with Open where nothing else leads', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    const budget = rowOf('The budget fake-a-monthly has used 82% of $5.00 this month.');
    expect(within(budget).getByRole('link', { name: 'Open budget' }).getAttribute('href')).toBe('#/budget/fake-a-monthly');
    const version = rowOf('fake-b lists small-1-1214, which looks like a newer version of small-1 (a guess from its name).');
    expect(within(version).getByRole('link', { name: 'Review switch' }).getAttribute('href'))
      .toBe(replacePage({ from: ['small-1'], vendor: 'fake-b', vendorModel: 'small-1-1214' }));
    expect(within(version).getByRole('button', { name: 'Add model only' })).toBeTruthy();
    // An item whose own actions lead somewhere gets no Open: Use this price leads, then Always follow; Dismiss comes last.
    const price = rowOf('fake-a lowered the price of large-1: input $3.00 -> $2.40, output $15.00 -> $12.00 per 1M tokens. You set this price by hand.');
    expect(within(price).getAllByRole('button').map((b) => b.textContent)).toEqual(['Use this price', 'Always follow', 'Dismiss']);
    expect(within(price).queryByRole('link', { name: 'Open model' })).toBeNull();
    expect(within(rowOf('fake-b lists mid-1-b, and no catalog model matches it.')).getByRole('link', { name: 'Open the review queue' })
      .getAttribute('href')).toBe('#/review');
    expect(within(price).getByText('support.reply')).toBeTruthy();
  });

  it('dismisses many rows at once, and undoes it', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(within(rowOf('The judge tone needs 18 more labels before it can gate.')).getByRole('checkbox'));
    await user.click(within(rowOf("fake-c has refused bobr's key since 14:02 UTC (HTTP 401, 12 calls).")).getByRole('checkbox'));
    expect(screen.getByText('2 selected')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Dismiss 2' }));
    expect(await screen.findByText('2 dismissed. They are under Dismissed.')).toBeTruthy();
    expect(JSON.parse(dismissCalls(calls)[0].body!)).toEqual({ ids: ['vendor_key:fake-c:1765800000', 'judge_labels:tone:1'] });
    expect(queryTitle('The judge tone needs 18 more labels before it can gate.')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await findTitle('The judge tone needs 18 more labels before it can gate.')).toBeTruthy();
    expect(JSON.parse(dismissCalls(calls)[1].body!)).toEqual({ ids: ['vendor_key:fake-c:1765800000', 'judge_labels:tone:1'], undo: true });
  });

  it("dismisses one row from its own button, and reads the sidebar's count again", async () => {
    const { user } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    const badge = () => within(nav).getByRole('link', { name: /Inbox/ }).querySelector('.count')?.textContent;
    await waitFor(() => expect(badge()).toBe('13'));
    const title = 'The budget fake-a-monthly has used 82% of $5.00 this month.';
    await user.click(within(rowOf(title)).getByRole('button', { name: 'Dismiss' }));
    expect(await screen.findByText('1 dismissed. It is under Dismissed.')).toBeTruthy();
    expect(queryTitle(title)).toBeNull();
    await waitFor(() => expect(badge()).toBe('12'));
    const tabs = screen.getByRole('navigation', { name: 'Inbox states' });
    await waitFor(() => expect(within(tabs).getAllByRole('link').map((a) => a.textContent)).toEqual(['Needs you12', 'Applied automatically2', 'Dismissed3']));
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await findTitle(title)).toBeTruthy();
    await waitFor(() => expect(badge()).toBe('13'));
    expect(screen.queryByText('1 dismissed. It is under Dismissed.')).toBeNull();
  });

  it("holds a row's Dismiss while its request runs, so a second click sends nothing", async () => {
    let release = () => {};
    const routes = inboxRoutes();
    const dismiss = routes.find((r) => r.method === 'POST')!;
    const held: FixtureRoute = {
      ...dismiss, reply: (req, m) => new Promise((ok) => { release = () => ok(dismiss.reply(req, m)); }),
    };
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: [held, ...routes] });
    await screen.findByRole('table', { name: 'Inbox' });
    const title = 'The budget fake-a-monthly has used 82% of $5.00 this month.';
    const button = within(rowOf(title)).getByRole('button', { name: 'Dismiss' });
    await user.click(button);
    await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(true));
    await user.click(button);
    expect(dismissCalls(calls)).toHaveLength(1);
    release();
    expect(await screen.findByText('1 dismissed. It is under Dismissed.')).toBeTruthy();
    expect(dismissCalls(calls)).toHaveLength(1);
  });

  it('says why a dismiss was refused, and changes nothing', async () => {
    const refuse: FixtureRoute = {
      method: 'POST', path: '/admin/v1/inbox/dismiss',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'inbox item "judge_labels:tone:1" is dismissed, not open' } } }),
    };
    const { user } = renderWithApp({ hash: '#/inbox', routes: [refuse, ...inboxRoutes()] });
    await screen.findByRole('table', { name: 'Inbox' });
    const title = 'The judge tone needs 18 more labels before it can gate.';
    await user.click(within(rowOf(title)).getByRole('checkbox'));
    await user.click(screen.getByRole('button', { name: 'Dismiss 1' }));
    expect((await screen.findByRole('status')).textContent).toBe('inbox item "judge_labels:tone:1" is dismissed, not open');
    expect(byTitle(title)).toBeTruthy();
    expect(screen.getByText('1 selected')).toBeTruthy();
  });

  const PRICE = 'fake-a lowered the price of large-1: input $3.00 -> $2.40, output $15.00 -> $12.00 per 1M tokens. You set this price by hand.';
  const NEW_MODEL = 'fake-a lists fake-a/nimbus-2, a model this project does not use yet.';
  const BUDGET = 'The budget fake-a-monthly has used 82% of $5.00 this month.';
  const LIMITS = "The catalog raised large-1's max output from 32,000 to 64,000 tokens.";
  const manyCalls = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/inbox/act-many');

  it('applies the ticked items as one change set, then undoes the set', async () => {
    // The set is the demo's own, so its undo is too: it puts the registry back for the tests after this one.
    const reverted: string[] = [];
    const undoSet = changeSetFixtures.find((r) => r.method === 'POST' && String(r.path).includes('revert'))!;
    const revert: FixtureRoute = {
      method: 'POST', path: /^\/admin\/v1\/change-sets\/(\d+)\/revert$/,
      reply: (req, m) => {
        reverted.push(m![1]);
        return undoSet.reply(req, m);
      },
    };
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: [revert, ...inboxRoutes()] });
    await screen.findByRole('table', { name: 'Inbox' });
    for (const title of [NEW_MODEL, BUDGET, PRICE]) await user.click(within(rowOf(title)).getByRole('checkbox'));
    expect(screen.getByText("Apply takes each item's first action")).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Apply 3' }));
    const drawer = await screen.findByRole('dialog');
    expect(within(drawer).getByText("Each item's first action, as one change in history with one undo.")).toBeTruthy();
    // One line per item it carries out, as the item's own dialog says it, its names in mono.
    const [nimbus, large] = [NEW_MODEL, PRICE].map((t) => inboxItems(new Date()).find((it) => it.title === t)!);
    const lines = [...drawer.querySelectorAll('.ib-picks > li')];
    expect(lines.map((li) => li.textContent)).toEqual([actSentence(nimbus, 'add_model'), actSentence(large, 'apply_price')]);
    expect(lines[0].textContent).toMatch(/^bobr adds fake-a\/nimbus-2 as a model, routed to fake-a\./);
    expect([...lines[0].querySelectorAll('.mono')].map((m) => m.textContent)).toEqual(['fake-a/nimbus-2', 'fake-a']);
    expect(within(drawer).getByText(/^Left out, since their first action is not one Apply carries out:/).textContent)
      .toBe('Left out, since their first action is not one Apply carries out: fake-a-monthly.');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByRole('button', { name: 'Apply 2 changes' });
    expect(manyCalls(calls)[0].query.get('dry_run')).toBe('true');
    expect(JSON.parse(manyCalls(calls)[0].body!)).toEqual({ acts: [
      { id: 'new_model:fake-a/nimbus-2', action: 'add_model' },
      { id: 'price_change:large-1:fake-a:3f9a0c1b2d4e', action: 'apply_price' },
    ] });
    await user.click(within(drawer).getByRole('button', { name: 'Apply 2 changes' }));
    expect(await screen.findByText('2 items applied, as one change in history.')).toBeTruthy();
    expect(manyCalls(calls)[1].query.get('dry_run')).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(queryTitle(PRICE)).toBeNull();
    expect(queryTitle(NEW_MODEL)).toBeNull();
    expect(byTitle(BUDGET)).toBeTruthy();
    // The set act-many wrote is kept with the demo's change sets, so its undo finds it.
    const applied = [...sets.values()].at(-1)!.set;
    expect(applied.title).toBe('Apply 2 inbox items');
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(reverted).toEqual([String(applied.id)]));
    expect(await screen.findByText('Undone. bobr put back what the changes replaced. The items do not come back to Needs you.')).toBeTruthy();
    expect(queryTitle(PRICE)).toBeNull();
  });

  it('offers Apply only on Needs you, and only when a ticked item has an action it carries out', async () => {
    const { user } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(within(rowOf(BUDGET)).getByRole('checkbox'));
    expect((screen.getByRole('button', { name: 'Apply 1' }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(within(rowOf(NEW_MODEL)).getByRole('checkbox'));
    expect((screen.getByRole('button', { name: 'Apply 2' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('says why a greyed Apply takes nothing, and gives the hint back once a ticked item has an action it carries out', async () => {
    const VERSION = 'fake-b lists small-1-1214, which looks like a newer version of small-1 (a guess from its name).';
    const NO_APPLY = 'None of the selected items has an action Apply can take here: open each one, or dismiss them.';
    const { user } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(within(rowOf(VERSION)).getByRole('checkbox')); // its first action, Review switch, opens a page
    const apply = screen.getByRole('button', { name: 'Apply 1' }) as HTMLButtonElement;
    expect(apply.disabled).toBe(true);
    expect(apply.getAttribute('title')).toBe(NO_APPLY);
    expect(screen.getByText(NO_APPLY)).toBeTruthy();
    expect(screen.queryByText("Apply takes each item's first action")).toBeNull();
    await user.click(within(rowOf(PRICE)).getByRole('checkbox'));
    const two = screen.getByRole('button', { name: 'Apply 2' }) as HTMLButtonElement;
    expect(two.disabled).toBe(false);
    expect(two.getAttribute('title')).toBeNull();
    expect(screen.getByText("Apply takes each item's first action")).toBeTruthy();
    expect(screen.queryByText(NO_APPLY)).toBeNull();
  });

  it('counts what the list shows on the All chip, the kind\'s group chip and the heading when a kind is chosen', async () => {
    const open = inboxItems(new Date()).filter((i) => i.state === 'open');
    const n = open.filter((i) => i.kind === 'price_change').length;
    const quality = open.filter((i) => i.group === 'quality').length;
    renderWithApp({ hash: '#/inbox?kind=price_change', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    const show = screen.getByRole('group', { name: 'Show' });
    const chipText = (name: RegExp) => within(show).getByRole('button', { name }).textContent;
    expect(chipText(/^All/)).toBe(`All${n}`);
    expect(chipText(/^Models/)).toBe(`Models${n}`);
    expect(chipText(/^Quality/)).toBe(`Quality${quality}`); // a group the kind is not in keeps its own count
    expect(screen.getByText(`${n === 1 ? '1 thing needs' : `${n} things need`} a decision, newest first. Nothing changes until you pick an action.`))
      .toBeTruthy();
  });

  it('counts a chosen group\'s open items in the heading', async () => {
    const models = inboxItems(new Date()).filter((i) => i.state === 'open' && i.group === 'models').length;
    renderWithApp({ hash: '#/inbox?group=models', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    expect(screen.getByText(`${models} things need a decision, newest first. Nothing changes until you pick an action.`)).toBeTruthy();
  });

  it('offers no Apply on Dismissed, where the bar restores', async () => {
    const { user } = renderWithApp({ hash: '#/inbox?state=dismissed', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(screen.getByRole('checkbox', { name: 'Select all shown rows' }));
    expect(screen.getByRole('button', { name: 'Restore 1' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^Apply/ })).toBeNull();
    expect(screen.queryByText("Apply takes each item's first action")).toBeNull();
  });

  it("undoes a bulk Apply that changed one object with that item's own undo", async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    for (const title of [NEW_MODEL, BUDGET]) await user.click(within(rowOf(title)).getByRole('checkbox'));
    await user.click(screen.getByRole('button', { name: 'Apply 2' }));
    const drawer = await screen.findByRole('dialog', { name: 'Apply · 1 item' });
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const review = await within(drawer).findByRole('list', { name: 'What changes' });
    // The server names the new model from the id fake-a lists.
    expect(review.querySelector('.bulk-obj')?.textContent).toBe('fake-a-nimbus-2');
    expect(within(review).getByText('Created the model.')).toBeTruthy();
    await user.type(within(drawer).getByRole('textbox'), 'try nimbus-2');
    await user.click(within(drawer).getByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByText('1 item applied.')).toBeTruthy();
    expect(manyCalls(calls)[1].headers['X-Bobr-Reason']).toBe('try nimbus-2');
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await screen.findByText('Undone. bobr put back what the change replaced.')).toBeTruthy();
    const undo = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/inbox/act');
    expect(undo.map((c) => JSON.parse(c.body!))).toEqual([{ id: 'new_model:fake-a/nimbus-2', action: 'undo' }]);
  });

  it("undoes a bulk Apply of one item's limits with that item's own undo", async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(within(rowOf(LIMITS)).getByRole('checkbox'));
    await user.click(screen.getByRole('button', { name: 'Apply 1' }));
    const drawer = await screen.findByRole('dialog');
    expect(within(drawer).queryByText(/^Left out/)).toBeNull();
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(drawer).findByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByText('1 item applied.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await screen.findByText('Undone. bobr put back what the change replaced.')).toBeTruthy();
    const undo = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/inbox/act').map((c) => JSON.parse(c.body!));
    expect(undo).toEqual([{ id: 'limits_change:large-1:9b1c2d3e4f5a', action: 'undo' }]);
  });

  it('says why a bulk Apply was refused, and changes nothing', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    for (const title of [PRICE, LIMITS]) await user.click(within(rowOf(title)).getByRole('checkbox'));
    await user.click(screen.getByRole('button', { name: 'Apply 2' }));
    const drawer = await screen.findByRole('dialog');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(await within(drawer).findByText(
      'inbox items "price_change:large-1:fake-a:3f9a0c1b2d4e" and "limits_change:large-1:9b1c2d3e4f5a" both change model large-1; tick one of them',
    )).toBeTruthy();
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    expect(byTitle(PRICE)).toBeTruthy();
    expect(byTitle(LIMITS)).toBeTruthy();
    expect(manyCalls(calls).map((c) => c.query.get('dry_run'))).toEqual(['true']);
  });

  it('restores many dismissed rows at once', async () => {
    const seed = inboxItems(new Date()).map((it) => (it.kind === 'alert' || it.kind === 'budget' ? { ...it, state: 'dismissed' as const } : it));
    const { user, calls } = renderWithApp({ hash: '#/inbox?state=dismissed', routes: inboxRoutes(seed) });
    await screen.findByRole('table', { name: 'Inbox' });
    expect(screen.getByText('Restore an item to see it under Needs you again while its cause lasts.')).toBeTruthy();
    await user.click(screen.getByRole('checkbox', { name: 'Select all shown rows' }));
    expect(screen.getByText('3 selected')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Restore 3' }));
    expect(await screen.findByText('3 restored.')).toBeTruthy();
    expect(JSON.parse(dismissCalls(calls)[0].body!).undo).toBe(true);
    // bobr's own dismissal stays: it cannot be restored.
    await waitFor(() => expect(within(table()).getAllByRole('row').slice(1).map((r) => r.querySelector('.ib-title')?.textContent)).toEqual([BOBR]));
  });

  it('shows what bobr dismissed itself with no Restore, and leaves it out of a bulk Restore', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox?state=dismissed', routes: inboxRoutes() });
    await findTitle(BOBR);
    expect(within(rowOf(BOBR)).queryByRole('button', { name: 'Restore' })).toBeNull();
    expect(within(rowOf(BOBR)).getByText('Closed by bobr')).toBeTruthy();
    expect(within(rowOf(BOBR)).queryByText(/dismissed by bobr/i)).toBeNull();
    // Its box takes no tick, and Select all leaves it out: the header box then reads all ticked, and clears again.
    const box = within(rowOf(BOBR)).getByRole('checkbox') as HTMLInputElement;
    expect(box.disabled).toBe(true);
    await user.click(box);
    expect(screen.queryByText('1 selected')).toBeNull();
    const all = screen.getByRole('checkbox', { name: 'Select all shown rows' }) as HTMLInputElement;
    await user.click(all);
    expect(screen.getByText('1 selected')).toBeTruthy();
    expect(all.checked).toBe(true);
    await user.click(all);
    expect(screen.queryByText('1 selected')).toBeNull();
    await user.click(all);
    await user.click(screen.getByRole('button', { name: 'Restore 1' }));
    expect(await screen.findByText('1 restored.')).toBeTruthy();
    expect(JSON.parse(dismissCalls(calls)[0].body!).ids).toEqual(['price_drift:fake-a/mid-1:3']);
    expect(await findTitle(BOBR)).toBeTruthy();
  });

  it('refuses, in the demo as on the server, to restore what bobr dismissed', async () => {
    const bobr = inboxItems(new Date()).find((it) => it.title === BOBR)!;
    const dismiss = inboxRoutes().find((r) => r.method === 'POST' && r.path === '/admin/v1/inbox/dismiss')!;
    const answer = await dismiss.reply({ method: 'POST', path: '/admin/v1/inbox/dismiss', query: new URLSearchParams(), headers: {},
      body: JSON.stringify({ ids: [bobr.id], undo: true }) }, null);
    expect(answer).toMatchObject({ status: 409, body: { error: { code: 'conflict' } } });
  });

  it('puts the time at the top right of a row on a phone, with no When line', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === PHONE, addEventListener: () => {}, removeEventListener: () => {} }));
    try {
      renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
      const title = await findTitle(LARGE);
      const at = (title.parentElement as HTMLElement).firstElementChild as HTMLElement;
      expect([at.className, at.textContent]).toEqual(['ib-when ib-at', '5 h ago']);
      const when = (title.closest('tr') as HTMLElement).querySelector('.ib-when:not(.ib-at)')!.closest('td') as HTMLElement;
      expect(when.classList.contains('hide-phone')).toBe(true);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('keeps the time in its own column on a wide screen', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    expect(document.querySelector('.ib-at')).toBeNull();
  });

  it('names the kind menu beside it, at the end of the chip row', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    const menu = await screen.findByRole('combobox', { name: 'Kind' });
    const label = menu.closest('label') as HTMLElement;
    expect(label.className).toBe('ib-kf');
    expect(label.querySelector('.ib-kt')?.textContent).toBe('Kind');
    expect(label.parentElement!.className).toBe('ib-top');
  });

  it('says when nothing needs you, with no lede', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes([]) });
    expect(await screen.findByText('Nothing needs you')).toBeTruthy();
    expect(screen.getByText('bobr lists here what changed outside it and what needs a decision.')).toBeTruthy();
    expect(screen.queryByText(/a decision, newest first/)).toBeNull();
  });

  it('says under the list how many unmatched ids wait in the review queue, and links to it', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    const line = document.querySelector('.ib-unrouted');
    expect(line?.textContent).toBe(
      '3 model ids at your vendors match no catalog model, and 2 catalog prices are held back. Nothing of yours uses them, so they wait in the review queue.');
    expect(within(line as HTMLElement).getByRole('link', { name: 'review queue' }).getAttribute('href')).toBe('#/review');
    expect(within(line as HTMLElement).getByRole('link', { name: 'review queue' }).className).toBe('link');
    expect(table().compareDocumentPosition(line!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // The heading's count and the chips leave them out.
    expect(screen.getByText('13 things need a decision, newest first. Nothing changes until you pick an action.')).toBeTruthy();
    expect(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: /All/ }).textContent).toBe('All13');
  });

  it.each([
    [1, '1 model id at your vendors matches no catalog model. Nothing of yours uses it, so it waits in the review queue.'],
    [0, undefined],
  ])('says it of %i ids under the empty state too: one in the singular, none with no line', async (n, text) => {
    const answer: FixtureRoute = {
      method: 'GET', path: '/admin/v1/inbox',
      reply: () => ({ body: { items: [], counts: { open: 0, auto_applied: 0, dismissed: 0, by_kind: {}, by_group: {} }, next_cursor: '',
        unavailable: [], truncated: false, review_unrouted: n } }),
    };
    renderWithApp({ hash: '#/inbox', routes: [answer] });
    expect(await screen.findByText('Nothing needs you')).toBeTruthy();
    expect(document.querySelector('.ib-unrouted')?.textContent).toBe(text);
  });

  it.each([
    [1, 0, '1 catalog price is held back. Nothing of yours uses it, so it waits in the review queue.'],
    [1, 1, '1 model id at your vendors matches no catalog model, and 1 catalog price is held back. Nothing of yours uses them, so they wait in the review queue.'],
  ])('says %i held prices (and %i ids) under the empty state', async (prices, ids, text) => {
    const answer: FixtureRoute = {
      method: 'GET', path: '/admin/v1/inbox',
      reply: () => ({ body: { items: [], counts: { open: 0, auto_applied: 0, dismissed: 0, by_kind: {}, by_group: {} }, next_cursor: '',
        unavailable: [], truncated: false, review_unrouted: ids, review_unrouted_prices: prices } }),
    };
    renderWithApp({ hash: '#/inbox', routes: [answer] });
    expect(await screen.findByText('Nothing needs you')).toBeTruthy();
    expect(document.querySelector('.ib-unrouted')?.textContent).toBe(text);
  });

  it.each([
    ['auto_applied', 'fake-b lowered the price of small-2: output $1.60 -> $1.20 per 1M tokens.'],
    ['dismissed', "fake-a reports charging 14% more than bobr's price for mid-1 over the last 7 days."],
  ])('says nothing of the review queue on %s', async (state, row) => {
    renderWithApp({ hash: `#/inbox?state=${state}`, routes: inboxRoutes() });
    expect(await findTitle(row)).toBeTruthy();
    expect(document.querySelector('.ib-unrouted')).toBeNull();
  });

  it('says when a group filter leaves nothing', async () => {
    const seed = inboxItems(new Date()).filter((it) => it.group !== 'config');
    renderWithApp({ hash: '#/inbox?group=config', routes: inboxRoutes(seed) });
    expect(await screen.findByText('Nothing in this group')).toBeTruthy();
    // The heading counts the group, which holds nothing: the empty list says so, and there is no heading.
    expect(screen.queryByText(/a decision, newest first/)).toBeNull();
  });

  it('counts the listed rows on the chips off Needs you, and says when a group there holds nothing', async () => {
    const { user } = renderWithApp({ hash: '#/inbox?state=auto_applied', routes: inboxRoutes() });
    expect(await findTitle('fake-b lowered the price of small-2: output $1.60 -> $1.20 per 1M tokens.')).toBeTruthy();
    const chips = screen.getByRole('group', { name: 'Show' });
    expect(within(chips).getAllByRole('button').map((b) => b.textContent)).toEqual(
      ['All2', 'Models1', 'Vendors1', 'Spend0', 'Quality0', 'Config0']);
    await user.click(within(chips).getByRole('button', { name: /Quality/ }));
    expect(await screen.findByText('Nothing in this group')).toBeTruthy();
    expect(location.hash).toBe('#/inbox?state=auto_applied&group=quality');
  });

  it('restores from Dismissed and lists what bobr applied by itself', async () => {
    const { user } = renderWithApp({ hash: '#/inbox?state=dismissed', routes: inboxRoutes() });
    const row = (await findTitle("fake-a reports charging 14% more than bobr's price for mid-1 over the last 7 days.")).closest('tr')!;
    await user.click(within(row as HTMLElement).getByRole('button', { name: 'Restore' }));
    expect(await screen.findByText('1 restored.')).toBeTruthy();
    location.hash = '#/inbox?state=auto_applied';
    expect(await findTitle('fake-b lowered the price of small-2: output $1.60 -> $1.20 per 1M tokens.')).toBeTruthy();
    expect(screen.getByText('What bobr applied by itself under your rules, newest first. Each one can be undone. The number on the tab counts the last 7 days.')).toBeTruthy();
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
  });

  it('lists a restored item under Needs you with its Dismiss back', async () => {
    const title = "fake-a reports charging 14% more than bobr's price for mid-1 over the last 7 days.";
    const { user } = renderWithApp({ hash: '#/inbox?state=dismissed', routes: inboxRoutes() });
    await findTitle(title);
    await user.click(within(rowOf(title)).getByRole('button', { name: 'Restore' }));
    expect(await screen.findByText('1 restored.')).toBeTruthy();
    location.hash = '#/inbox';
    await screen.findByText('14 things need a decision, newest first. Nothing changes until you pick an action.');
    expect(within(rowOf(title)).getByRole('link', { name: 'Open model' }).getAttribute('href')).toBe('#/models/mid-1');
    expect(within(rowOf(title)).getByRole('button', { name: 'Dismiss' })).toBeTruthy();
  });

  it('gives a read person the list and no way to dismiss', async () => {
    renderWithApp({ hash: '#/inbox', routes: [signedInAs('read'), ...inboxRoutes()] });
    await screen.findByRole('table', { name: 'Inbox' });
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
    expect(screen.queryAllByRole('button', { name: 'Dismiss' })).toHaveLength(0);
  });

  it('shows a read person a dismissed item with its Open link and no Restore', async () => {
    renderWithApp({ hash: '#/inbox?state=dismissed', routes: [signedInAs('read'), ...inboxRoutes()] });
    const row = (await findTitle("fake-a reports charging 14% more than bobr's price for mid-1 over the last 7 days.")).closest('tr') as HTMLElement;
    expect(within(row).getByRole('link', { name: 'Open model' }).getAttribute('href')).toBe('#/models/mid-1');
    expect(within(row).queryByRole('button', { name: 'Restore' })).toBeNull();
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
  });

  it('names what an item touches as a sentence, by kind, up to three names each', async () => {
    const op = (name: string) => ({ kind: 'operation', name });
    const seed = [
      one({ id: 'alert:a:1', title: 'Alert one is firing.', touches: [op('support.reply'), op('support.classify'), op('agents.plan')] }),
      one({ id: 'alert:a:2', title: 'Alert two is firing.', touches: ['a', 'b', 'c', 'd', 'e', 'f'].map((n) => op(`op.${n}`)) }),
    ];
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes(seed) });
    await screen.findByRole('table', { name: 'Inbox' });
    const meta = (title: string) => rowOf(title).querySelector('.ib-meta')?.textContent;
    expect(meta('Alert one is firing.')).toBe('Touchesoperations support.reply, support.classify and agents.plan');
    expect(meta('Alert two is firing.')).toBe('Touchesoperations op.a, op.b, op.c and 3 more');
  });

  it('says which kinds could not be read, and pages with Show more', async () => {
    const items = Array.from({ length: 3 }, (_, i) => one({ id: `alert:a:${i}`, kind: 'alert', group: 'quality', title: `Alert ${i} is firing.` }));
    const list = (cursor: string | null) => ({
      items: cursor ? items.slice(2) : items.slice(0, 2),
      counts: { open: 3, auto_applied: 0, dismissed: 0, by_kind: { alert: 3 }, by_group: { quality: 3 } },
      next_cursor: cursor ? '' : '2', unavailable: ['budget', 'alert'],
    });
    // The second page waits for release, so the test sees Show more held while it is read.
    let release = () => {};
    const reply = (r: ApiRequest) => {
      const cursor = r.query.get('cursor');
      return cursor ? new Promise<{ body: unknown }>((ok) => { release = () => ok({ body: list(cursor) }); }) : { body: list(null) };
    };
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: [{ method: 'GET', path: '/admin/v1/inbox', reply }] });
    expect(await screen.findByText('Some kinds could not be read just now: budgets and alerts. The rest are listed.')).toBeTruthy();
    const more = screen.getByRole('button', { name: 'Show more' }) as HTMLButtonElement;
    await user.click(more);
    await waitFor(() => expect(more.disabled).toBe(true));
    await user.click(more);
    release();
    expect(await screen.findByText('Alert 2 is firing.')).toBeTruthy();
    expect(screen.getAllByText('Alert 2 is firing.')).toHaveLength(1);
    expect(calls.filter((c) => c.path === '/admin/v1/inbox' && c.query.get('cursor'))).toHaveLength(1);
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
  });

  it('links each subject to its page', () => {
    expect(openHref(one({ kind: 'alert', subject: { kind: 'alert', name: 'support-errors' } }))).toBe('#/alerts/support-errors');
    expect(openHref(one({ kind: 'eval_gate', subject: { kind: 'eval_run', name: 'run-q2' } }))).toBe('#/evals/runs/run-q2');
    expect(openHref(one({ kind: 'family_move', subject: { kind: 'family', name: 'swift' } }))).toBe('#/families/swift');
    expect(openHref(one({ kind: 'thinking_level', subject: { kind: 'override', name: 'tenant-7.support.reply' } }))).toBeUndefined();
  });

  it('sends Review switch to Replace, from the model to the new version', () => {
    // A newer version bobr added as a model: Replace switches to it, and keeps the vendor's id should the model be gone.
    expect(replaceHref(one({ model: 'small-1', new_model: 'small-1-1214' })))
      .toBe(replacePage({ from: ['small-1'], to: 'small-1-1214', vendor: 'fake-b', vendorModel: 'small-1-1214' }));
    // Another kind that names a model to switch to passes only that.
    expect(replaceHref(one({ kind: 'retiring', model: 'small-1', new_model: 'small-2', vendor: 'fake-b', vendor_model: 'small-1' })))
      .toBe(replacePage({ from: ['small-1'], to: 'small-2' }));
    expect(replaceHref(one({ model: 'small-1', new_model: 'small-1-1214' }))).toMatch(/^#\/replace\?/);
    expect(replaceHref(one({ kind: 'new_version', model: 'small-1', new_model: undefined, vendor: 'fake-b', vendor_model: 'small-1-1214' })))
      .toBe(replacePage({ from: ['small-1'], vendor: 'fake-b', vendorModel: 'small-1-1214' }));
    expect(replaceHref(one({ kind: 'retiring', model: 'mid-1', new_model: undefined, vendor: undefined, vendor_model: undefined })))
      .toBe(replacePage({ from: ['mid-1'] }));
    // A vendor that no longer lists an id names the id that is gone, not a new version: the person picks one.
    expect(replaceHref(one({ kind: 'gone', model: 'small-1', new_model: undefined, vendor: 'fake-a', vendor_model: 'small-1-v' })))
      .toBe(replacePage({ from: ['small-1'] }));
    // An item with no model of its own replaces its subject.
    expect(replaceHref(one({ model: undefined, subject: { kind: 'model', name: 'large-1' }, new_model: 'large-2', vendor: undefined, vendor_model: undefined })))
      .toBe(replacePage({ from: ['large-1'], to: 'large-2' }));
  });
});
