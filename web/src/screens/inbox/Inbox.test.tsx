// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { ApiError, type ApiRequest } from '../../api/client';
import { changeSetFixtures, sets } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { PHONE } from '../../lib/usePhone';
import { parseHash } from '../../shell/route';
import { SECTIONS } from '../../shell/sections';
import { renderWithApp } from '../../test/render';
import { replaceHref as replacePage } from '../replace/replace';
import { actSentence } from './ActAction';
import { notDone, notifyToast } from './actions';
import { itemStatus } from './ItemDetails';
import { inboxItems, inboxRoutes } from './fixtures';
import { inboxHref, openHref, replaceHref } from './links';
import type { InboxItem } from './types';
import { sentenceText } from './Sentence';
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
// bar is the bulk bar: its buttons share their names with a row's own ("Dismiss", "Restore").
const bar = () => screen.getByRole('group', { name: 'Selected items' });
// toastOf is the toast that says text.
const toastOf = async (text: string | RegExp) => (await screen.findByText(text)).closest('.toast') as HTMLElement;
// addKind picks a kind in Add filter.
async function addKind(user: UserEvent, kind: string) {
  await user.click(screen.getByRole('button', { name: 'Add filter' }));
  const dialog = screen.getByRole('dialog', { name: 'Add filter' });
  await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Value' }), kind);
  await user.click(within(dialog).getByRole('button', { name: 'Add' }));
}
const kindsOffered = async (user: UserEvent) => {
  await user.click(screen.getByRole('button', { name: 'Add filter' }));
  const dialog = screen.getByRole('dialog', { name: 'Add filter' });
  return within(within(dialog).getByRole('combobox', { name: 'Value' })).getAllByRole('option').map((o) => o.textContent);
};

describe('inbox', () => {
  it('is the section after Home, with a count', async () => {
    expect(SECTIONS.slice(0, 2).map((s) => s.key)).toEqual(['home', 'inbox']);
    expect(SECTIONS[1].tabs).toEqual([{ path: 'inbox', label: 'Inbox' }]);
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    const link = within(nav).getByRole('link', { name: /Inbox/ });
    await waitFor(() => expect(link.querySelector('.count')?.textContent).toBe('13'));
    expect(link.getAttribute('aria-current')).toBe('page');
  });

  it("draws the three states as the header's tabs, with their counts, and no second row of tabs", async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    expect(await screen.findByRole('table', { name: 'Inbox' })).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: 'Inbox' })).toBeNull();
    const tabs = screen.getByRole('navigation', { name: 'Inbox states' });
    expect(tabs.closest('header')?.className).toContain('hdr');
    expect(tabs.className).toContain('sec-tabs');
    expect(document.querySelector('.tabs.subnav')).toBeNull();
    expect(within(tabs).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['Needs you 13', '#/inbox'], ['Applied automatically 2', '#/inbox?state=auto_applied'], ['Dismissed 2', '#/inbox?state=dismissed'],
    ]);
    // A count is the header's own: the class the shell styles on a tab, faint, and in the tab's color on the one that is on.
    expect(within(tabs).getAllByRole('link').map((a) => a.querySelector('span')?.className)).toEqual(['n', 'n', 'n']);
    // One toolbar: the group switch and Add filter. No native Kind menu, and no filled button on the page.
    const toolbar = screen.getByRole('toolbar', { name: 'Inbox' });
    expect(within(toolbar).getByRole('group', { name: 'Show' })).toBeTruthy();
    expect(within(toolbar).getByRole('button', { name: 'Add filter' })).toBeTruthy();
    expect(screen.queryByRole('combobox', { name: 'Kind' })).toBeNull();
    const rules = screen.getByRole('link', { name: 'Rules' });
    expect([rules.getAttribute('href'), rules.className]).toEqual(['#/upstream', 'btn out sm']);
    expect(document.querySelector('.ib-notice')).toBeNull();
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
      expect(calls.filter((c) => c.path === '/admin/v1/inbox').map((c) => c.query.get('limit'))).toEqual(['3', '3']);
    } finally {
      vi.useRealTimers();
    }
  });

  it('opens only an empty address on Home: an address that names a page keeps it', () => {
    expect(parseHash('#/').path).toBe('home');
    expect(parseHash('#/?state=dismissed')).toMatchObject({ path: 'home', rest: [] });
    expect(parseHash('#/spend').path).toBe('spend');
    expect(parseHash('#/budget/fake-a-monthly')).toMatchObject({ path: 'budget', rest: ['fake-a-monthly'] });
  });

  it('lists what needs a decision, newest first, with the counts on the tabs', async () => {
    // The demo dates the budget's item by its alert, which fires minutes ago in a month's first hour: which item is
    // newest depends on the day, so the order is read from the items' own times.
    const seed = inboxItems(new Date());
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes(seed) });
    expect(await screen.findByText('13 things need a decision, newest first. Nothing changes until you pick an action.')).toBeTruthy();
    const tabs = screen.getByRole('navigation', { name: 'Inbox states' });
    expect(within(tabs).getAllByRole('link').map((a) => a.textContent)).toEqual(['Needs you 13', 'Applied automatically 2', 'Dismissed 2']);
    const titles = within(table()).getAllByRole('row').slice(1).map((r) => r.querySelector('.ib-title')?.textContent);
    const open = seed.filter((i) => i.state === 'open').sort((a, b) => b.updated_at.localeCompare(a.updated_at));
    expect(titles).toEqual(open.map((i) => sentenceText(i.title)));
    expect(titles).toContain('fake-b lists small-1-1214, which looks like a newer version of small-1 (a guess from its name).');
    expect(titles).toHaveLength(13);
  });

  it('scrolls the tabs to the one that is on when a phone is too narrow for them', async () => {
    // jsdom lays nothing out: the row is 390px wide, as on a phone, and each tab 150px wide with 10px after it,
    // so Dismissed spans 320 to 470.
    const real = HTMLElement.prototype.getBoundingClientRect;
    const spy = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const row = this.closest<HTMLElement>('.tabs.sec-tabs');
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
      ['All 13', 'Models 5', 'Vendors 2', 'Spend 1', 'Quality 4', 'Config 1']);
    await user.click(within(chips).getByRole('button', { name: /Quality/ }));
    await waitFor(() => expect(location.hash).toBe('#/inbox?group=quality'));
    expect(within(table()).getAllByRole('row')).toHaveLength(5);
  });

  describe('on a phone', () => {
    beforeEach(() => {
      vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === PHONE, addEventListener: () => undefined, removeEventListener: () => undefined })));
    });
    afterEach(() => {
      vi.unstubAllGlobals();
    });

    it('has one button over the list, Filters, whose sheet holds the groups and Add filter, each applied as it changes', async () => {
      const { user } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
      await screen.findByRole('table', { name: 'Inbox' });
      const bar = screen.getByRole('toolbar', { name: 'Inbox' });
      // The fold is the kit's toolbar's (phoneFold "all"): Filters alone is drawn, and the two parts wait in the
      // row, drawn by nothing (styles/toolbar.css), until the sheet opens.
      expect(bar.className).toBe('tb fold');
      const parts = () => [...bar.children].map((c) => (c as HTMLElement).dataset.slot ?? c.className);
      expect(parts()).toEqual(['btn out tb-f', 'scope', 'filter']);
      expect(bar.querySelector('.tb-k')).toBeNull();
      await user.click(within(bar).getByRole('button', { name: 'Filters' }));
      const sheet = await screen.findByRole('dialog', { name: 'Filters' });
      // The sheet is the kit's, with the same two parts under the same names, in the same order.
      expect(sheet.className).toContain('tbs');
      expect(sheet.className).not.toContain('ib-fs');
      expect(parts()).toEqual(['btn out tb-f']);
      expect([...sheet.querySelectorAll('.tbs-l')].map((l) => l.textContent)).toEqual(['Show', 'Filters']);
      const show = within(sheet).getByRole('group', { name: 'Show' });
      expect(within(show).getAllByRole('button').map((b) => b.textContent)).toEqual(
        ['All 13', 'Models 5', 'Vendors 2', 'Spend 1', 'Quality 4', 'Config 1']);
      expect(within(sheet).getByRole('button', { name: 'Add filter' })).toBeTruthy();
      expect(within(sheet).getByRole<HTMLButtonElement>('button', { name: 'Clear filters' }).disabled).toBe(true);
      await user.click(within(show).getByRole('button', { name: /^Quality/ }));
      await waitFor(() => expect(location.hash).toBe('#/inbox?group=quality'));
      // The sheet stays open over the list it just narrowed, and the button counts the group.
      expect(screen.getByRole('dialog', { name: 'Filters' })).toBeTruthy();
      expect(within(table()).getAllByRole('row')).toHaveLength(5);
      expect(bar.querySelector('.tb-f')!.getAttribute('aria-label')).toBe('Filters, 1 set');
      await user.click(within(sheet).getByRole('button', { name: 'Clear filters' }));
      await waitFor(() => expect(location.hash).toBe('#/inbox'));
      await user.click(within(sheet).getByRole('button', { name: 'Done' }));
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    });

    it('counts a group and a kind the address holds', async () => {
      renderWithApp({ hash: '#/inbox?group=models&kind=price_change', routes: inboxRoutes() });
      await screen.findByRole('table', { name: 'Inbox' });
      const button = within(screen.getByRole('toolbar', { name: 'Inbox' })).getByRole('button', { name: 'Filters, 2 set' });
      expect(button.textContent).toBe('Filters2');
    });
  });

  it('builds the inbox address with the state, group and kind that are not the defaults', () => {
    expect(inboxHref({})).toBe('#/inbox');
    expect(inboxHref({ state: 'open' })).toBe('#/inbox');
    expect(inboxHref({ group: 'models', kind: 'price_change' })).toBe('#/inbox?group=models&kind=price_change');
    expect(inboxHref({ state: 'dismissed', kind: 'alert' })).toBe('#/inbox?state=dismissed&kind=alert');
  });

  it('filters by kind with Add filter, keeping the kind in the address and sending it to the server', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    await addKind(user, 'price_change');
    await waitFor(() => expect(location.hash).toBe('#/inbox?kind=price_change'));
    await waitFor(() => expect(within(table()).getAllByRole('row')).toHaveLength(2));
    expect(rowOf(LARGE)).toBeTruthy();
    expect(calls.filter((c) => c.path === '/admin/v1/inbox' && c.query.get('limit') === '200').at(-1)?.query.get('kind')).toBe('price_change');
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: Kind is Price changes' })).toBeTruthy();
    // The state tabs keep the kind; a group the kind is not in drops it.
    const tabs = screen.getByRole('navigation', { name: 'Inbox states' });
    expect(within(tabs).getByRole('link', { name: /Dismissed/ }).getAttribute('href')).toBe('#/inbox?state=dismissed&kind=price_change');
    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: /Models/ }));
    await waitFor(() => expect(location.hash).toBe('#/inbox?group=models&kind=price_change'));
    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: /Quality/ }));
    await waitFor(() => expect(location.hash).toBe('#/inbox?group=quality'));
  });

  it('replaces the kind with another pick, and drops it with the chip', async () => {
    const { user } = renderWithApp({ hash: '#/inbox?kind=price_change', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    await addKind(user, 'alert');
    await waitFor(() => expect(location.hash).toBe('#/inbox?kind=alert'));
    await user.click(await screen.findByRole('button', { name: 'Remove filter: Kind is Alerts' }));
    await waitFor(() => expect(location.hash).toBe('#/inbox'));
    expect(screen.queryByRole('group', { name: 'Filters' })).toBeNull();
  });

  it('keeps the rows and the chip while the list of the kind picked is read', async () => {
    let release = () => {};
    const { user } = renderWithApp({ hash: '#/inbox', routes: holdList((q) => q.get('kind') === 'alert', (r) => { release = r; }) });
    await screen.findByRole('table', { name: 'Inbox' });
    await addKind(user, 'alert');
    await waitFor(() => expect(location.hash).toBe('#/inbox?kind=alert'));
    // While the alerts are read the list stays as it was, with the chip that says what was picked.
    expect(within(table()).getAllByRole('row')).toHaveLength(14);
    expect(screen.getByRole('button', { name: 'Remove filter: Kind is Alerts' })).toBeTruthy();
    release();
    await waitFor(() => expect(within(table()).getAllByRole('row')).toHaveLength(2));
    expect(rowOf(titleOf('alert'))).toBeTruthy();
  });

  it('shows the skeleton, and nothing of the last state tab, while another one is read', async () => {
    const { user } = renderWithApp({ hash: '#/inbox?kind=price_change', routes: holdList((q) => q.get('state') === 'dismissed', () => {}) });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(within(screen.getByRole('navigation', { name: 'Inbox states' })).getByRole('link', { name: /Dismissed/ }));
    await waitFor(() => expect(location.hash).toBe('#/inbox?state=dismissed&kind=price_change'));
    expect(screen.queryByRole('table', { name: 'Inbox' })).toBeNull();
    expect(screen.getByRole('status', { name: 'Loading items' })).toBeTruthy();
    // The tabs keep the counts they had.
    expect(within(screen.getByRole('navigation', { name: 'Inbox states' })).getByRole('link', { name: /Needs you/ }).textContent).toBe('Needs you 13');
  });

  it.each(['nope', 'alert'])('offers the kinds of the group shown, and ignores the kind %s, which is not one of them', async (k) => {
    const { user, calls } = renderWithApp({ hash: `#/inbox?group=spend&kind=${k}`, routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    expect(await kindsOffered(user)).toEqual(['Price drift', 'Budgets']);
    expect(screen.queryByRole('group', { name: 'Filters' })).toBeNull();
    expect(calls.filter((c) => c.path === '/admin/v1/inbox').every((c) => !c.query.has('kind'))).toBe(true);
  });

  it('offers the one kind of a group that holds one', async () => {
    const { user } = renderWithApp({ hash: '#/inbox?group=config', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    expect(await kindsOffered(user)).toEqual(['Thinking levels']);
  });

  it('says when a kind has nothing, and clears the filter from there', async () => {
    const { user } = renderWithApp({ hash: '#/inbox?kind=gone', routes: inboxRoutes() });
    expect(await screen.findByText('No items match')).toBeTruthy();
    expect(screen.getByText('Nothing matches these filters.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(location.hash).toBe('#/inbox'));
    expect(await screen.findByRole('table', { name: 'Inbox' })).toBeTruthy();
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
    await user.click(within(bar()).getByRole('button', { name: 'Dismiss' }));
    expect(await screen.findByText('Dismissed 2 items. They are under Dismissed.')).toBeTruthy();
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
    expect(await screen.findByText('Dismissed 1 item. It is under Dismissed.')).toBeTruthy();
    expect(queryTitle(title)).toBeNull();
    await waitFor(() => expect(badge()).toBe('12'));
    const tabs = screen.getByRole('navigation', { name: 'Inbox states' });
    await waitFor(() => expect(within(tabs).getAllByRole('link').map((a) => a.textContent)).toEqual(['Needs you 12', 'Applied automatically 2', 'Dismissed 3']));
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await findTitle(title)).toBeTruthy();
    await waitFor(() => expect(badge()).toBe('13'));
    expect(screen.queryByText('Dismissed 1 item. It is under Dismissed.')).toBeNull();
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
    expect(await screen.findByText('Dismissed 1 item. It is under Dismissed.')).toBeTruthy();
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
    await user.click(within(bar()).getByRole('button', { name: 'Dismiss' }));
    const said = await screen.findByRole('alert');
    expect([said.className, said.textContent]).toEqual(['toast err', 'The item was not dismissed: inbox item "judge_labels:tone:1" is dismissed, not open.']);
    expect(byTitle(title)).toBeTruthy();
    expect(screen.getByText('1 selected')).toBeTruthy();
  });

  const PRICE = 'fake-a lowered the price of large-1: input $3.00 -> $2.40, output $15.00 -> $12.00 per 1M tokens. You set this price by hand.';
  const NEW_MODEL = 'fake-a lists fake-a/nimbus-2, a model this project does not use yet.';
  const BUDGET = 'The budget fake-a-monthly has used 82% of $5.00 this month.';
  const LIMITS = "The catalog raised large-1's max output from 32,000 to 64,000 tokens.";
  const manyCalls = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/inbox/act-many');

  it('starts each row with one status mark: failing where calls fail now, waiting for the rest', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    const mark = (title: string) => {
      const el = rowOf(title).querySelector('.dtbl-ic [role="img"]')!;
      return [el.getAttribute('aria-label'), el.getAttribute('data-tone')];
    };
    expect(mark("fake-c has refused bobr's key since 14:02 UTC (HTTP 401, 12 calls).")).toEqual(['Failing', 'fail']);
    expect(mark(titleOf('alert'))).toEqual(['Failing', 'fail']);
    expect(mark(BUDGET)).toEqual(['Waiting', 'warn']);
    expect(mark(PRICE)).toEqual(['Waiting', 'warn']);
    // The mark's column is as narrow as the mark: its header is the kit's hidden text.
    const status = within(table()).getByRole('columnheader', { name: 'Status' });
    expect(status.querySelector('span')?.className).toBe('sr');
    expect(within(table()).queryByRole('columnheader', { name: 'When' })).toBeNull();
  });

  it.each([
    ['auto_applied', 'fake-b lowered the price of small-2: output $1.60 -> $1.20 per 1M tokens.', 'Applied automatically', 'ok'],
    ['dismissed', "fake-a reports charging 14% more than bobr's price for mid-1 over the last 7 days.", 'Dismissed', 'off'],
  ])('marks a row of %s as such, and counts the rows under the list', async (state, title, word, tone) => {
    renderWithApp({ hash: `#/inbox?state=${state}`, routes: inboxRoutes() });
    const el = (await findTitle(title)).closest('tr')!.querySelector('.dtbl-ic [role="img"]')!;
    expect([el.getAttribute('aria-label'), el.getAttribute('data-tone')]).toEqual([word, tone]);
    expect(document.querySelector('.ib-list [role="status"]')?.textContent).toBe('2 items');
  });

  it('reads an item that is no longer open as the kit reads its state', () => {
    const read = (over: Partial<InboxItem>) => itemStatus(one(over));
    expect(read({ state: 'open', kind: 'vendor_key' })).toEqual({ tone: 'fail', word: 'Failing' });
    expect(read({ state: 'open', kind: 'budget' })).toEqual({ tone: 'warn', word: 'Waiting' });
    expect(read({ state: 'applied', kind: 'vendor_key' })).toEqual({ tone: 'ok', word: 'Applied' });
    expect(read({ state: 'undone', kind: 'alert' })).toEqual({ tone: 'off', word: 'Undone' });
  });

  it("ends a row with its group, what made it ask and its time, under the sentence and its lines", async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    const what = (await findTitle(LARGE)).parentElement as HTMLElement;
    const sub = what.lastElementChild as HTMLElement;
    // A price change asks because of the upstream rule for price changes: the row names it and links where it is set.
    expect([what.className, sub.className, sub.textContent]).toEqual(['ib-what', 'ib-sub', 'Models · Rule: Price changes · 5\u00a0h\u00a0ago']);
    const rule = within(sub).getByRole('link', { name: 'Price changes' });
    expect([rule.getAttribute('href'), rule.className]).toEqual(['#/upstream', 'ent']);
    // A firing alert's row names the alert, and a refused key the check that found it.
    const subOf = (kind: string) => (byTitle(titleOf(kind)).parentElement as HTMLElement).lastElementChild as HTMLElement;
    expect(subOf('alert').textContent).toMatch(/^Firing · Quality · Alert: [\w.-]+ · /);
    expect(within(subOf('alert')).getByRole('link').getAttribute('href')).toMatch(/^#\/alerts\//);
    expect(subOf('vendor_key').textContent).toMatch(/^Calls failing · Vendors · Check: Vendor keys · /);
    // Every row names one.
    const subs = [...document.querySelectorAll('.ib-list .ib-sub')];
    expect(subs.length).toBeGreaterThan(5);
    expect(subs.filter((x) => !x.querySelector('.ib-src'))).toEqual([]);
    const time = sub.querySelector('time')!;
    expect([time.className, time.textContent, Number.isNaN(Date.parse(time.getAttribute('datetime')!))]).toEqual(['ib-when', '5\u00a0h\u00a0ago', false]);
    expect(document.querySelector('.ib-at')).toBeNull();
    expect(document.querySelector('.ib-list [role="status"]')?.textContent).toBe('13 items');
  });

  it('draws no filled button of the page: each row draws its actions as outlines', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    // The box asks for outlines and each action draws one: no button is filled and then repainted by a stylesheet.
    expect(document.querySelectorAll('.ib .btn.pri')).toHaveLength(0);
    expect(within(rowOf(PRICE)).getByRole('button', { name: 'Use this price' }).className).toBe('btn out sm');
    expect(within(rowOf(PRICE)).getByRole('button', { name: 'Always follow' }).className).toBe('btn out sm');
    expect(document.querySelectorAll('.ib-acts:not(.ib-outline)')).toHaveLength(0);
  });

  it('docks the bar of the ticked rows at the foot of the list, as the other lists do', async () => {
    const { user } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    const table = await screen.findByRole('table', { name: 'Inbox' });
    const header = document.querySelector('header.hdr') as HTMLElement;
    const top = () => [...header.parentElement!.children].indexOf(header);
    await user.click(within(rowOf(PRICE)).getByRole('checkbox'));
    expect(bar().className).toBe('bulk-bar foot');
    // It comes after the list, so ticking a row moves nothing above it.
    expect(table.compareDocumentPosition(bar()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(top()).toBe(0);
  });

  it('says a dismiss in a toast with Undo, and a second dismiss takes the place of the first', async () => {
    const { user } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(within(rowOf(BUDGET)).getByRole('button', { name: 'Dismiss' }));
    const first = await toastOf('Dismissed 1 item. It is under Dismissed.');
    expect(first.getAttribute('role')).toBe('status');
    expect(within(first).getByRole('button', { name: 'Undo' })).toBeTruthy();
    await waitFor(() => expect(queryTitle(BUDGET)).toBeNull());
    await user.click(within(rowOf(PRICE)).getByRole('button', { name: 'Dismiss' }));
    await waitFor(() => expect(first.isConnected).toBe(false));
    await waitFor(() => expect(document.querySelectorAll('.toast')).toHaveLength(1));
    // The Undo that is left is the second dismiss's.
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await findTitle(PRICE)).toBeTruthy();
    expect(queryTitle(BUDGET)).toBeNull();
    expect(document.querySelector('.toast')).toBeNull();
  });

  it('keeps the toast when the person opens another tab of the Inbox', async () => {
    const { user } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(within(rowOf(BUDGET)).getByRole('button', { name: 'Dismiss' }));
    await toastOf('Dismissed 1 item. It is under Dismissed.');
    await user.click(within(screen.getByRole('navigation', { name: 'Inbox states' })).getByRole('link', { name: /Dismissed/ }));
    expect(await findTitle(BUDGET)).toBeTruthy();
    await user.click(within(await toastOf('Dismissed 1 item. It is under Dismissed.')).getByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(queryTitle(BUDGET)).toBeNull());
  });

  it("words a refusal as what did not happen, then the server's message, with one period", () => {
    const refused = (message: string) => new ApiError(409, 'conflict', message);
    expect(notDone('The item was not dismissed', refused('inbox item "a" is dismissed, not open')))
      .toBe('The item was not dismissed: inbox item "a" is dismissed, not open.');
    // A message that ends in a period of its own gets no second one. A request with no answer has no message.
    expect(notDone('The item was not restored', refused('bobr dismissed it. '))).toBe('The item was not restored: bobr dismissed it.');
    expect(notDone('Nothing was undone', new TypeError('Failed to fetch'))).toBe('Nothing was undone.');
  });

  it('says how many items were not restored when a bulk Restore is refused', async () => {
    const refuse: FixtureRoute = {
      method: 'POST', path: '/admin/v1/inbox/dismiss',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'inbox item "alert:a" is open, not dismissed.' } } }),
    };
    const seed = inboxItems(new Date()).map((it) => (it.kind === 'alert' || it.kind === 'budget' ? { ...it, state: 'dismissed' as const } : it));
    const { user } = renderWithApp({ hash: '#/inbox?state=dismissed', routes: [refuse, ...inboxRoutes(seed)] });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(screen.getByRole('checkbox', { name: 'Select all shown rows' }));
    await user.click(within(bar()).getByRole('button', { name: 'Restore' }));
    const said = await screen.findByRole('alert');
    expect([said.className, said.textContent]).toEqual(['toast err', 'The 3 items were not restored: inbox item "alert:a" is open, not dismissed.']);
    expect(screen.getByText('3 selected')).toBeTruthy();
  });

  it('says that nothing was undone when the Undo of a toast is refused', async () => {
    const routes = inboxRoutes();
    const dismiss = routes.find((r) => r.method === 'POST' && r.path === '/admin/v1/inbox/dismiss')!;
    // The dismiss goes through; its undo is refused.
    const noUndo: FixtureRoute = {
      ...dismiss,
      reply: (req, m) => ((JSON.parse(req.body!) as { undo?: boolean }).undo
        ? { status: 409, body: { error: { code: 'conflict', message: 'inbox item "budget:fake-a-monthly" is open, not dismissed' } } }
        : dismiss.reply(req, m)),
    };
    const { user } = renderWithApp({ hash: '#/inbox', routes: [noUndo, ...routes] });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(within(rowOf(BUDGET)).getByRole('button', { name: 'Dismiss' }));
    await user.click(within(await toastOf('Dismissed 1 item. It is under Dismissed.')).getByRole('button', { name: 'Undo' }));
    const said = await screen.findByRole('alert');
    expect([said.className, said.textContent]).toEqual(['toast err', 'Nothing was undone: inbox item "budget:fake-a-monthly" is open, not dismissed.']);
    expect(queryTitle(BUDGET)).toBeNull();
  });

  it('says that the next items were not loaded when Load more is refused, and keeps the rows', async () => {
    const items = Array.from({ length: 3 }, (_, i) => one({ id: `alert:a:${i}`, kind: 'alert', group: 'quality', title: `Alert ${i} is firing.` }));
    const reply = (r: ApiRequest) => (r.query.get('cursor')
      ? { status: 503, body: { error: { code: 'unavailable', message: 'the inbox is being rebuilt' } } }
      : { body: { items: items.slice(0, 2), counts: { open: 3, auto_applied: 0, dismissed: 0, by_kind: { alert: 3 }, by_group: { quality: 3 } }, next_cursor: '2', unavailable: [] } });
    const { user } = renderWithApp({ hash: '#/inbox', routes: [{ method: 'GET', path: '/admin/v1/inbox', reply }] });
    await user.click(await screen.findByRole('button', { name: 'Load more' }));
    const said = await screen.findByRole('alert');
    expect([said.className, said.textContent]).toEqual(['toast err', 'The next items were not loaded: the inbox is being rebuilt.']);
    expect(within(table()).getAllByRole('row')).toHaveLength(3);
    expect(screen.getByRole('button', { name: 'Load more' })).toBeTruthy();
  });

  it("makes a link with no undo the toast's button, and puts one beside an undo in the sentence", async () => {
    const { user } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    const notify = notifyToast(() => {});
    act(() => notify('Added small-1-1214. Nothing uses it yet.', undefined, { href: '#/inbox?state=dismissed', label: 'Review switch' }));
    const alone = await toastOf('Added small-1-1214. Nothing uses it yet.');
    expect(within(alone).queryByRole('link')).toBeNull();
    act(() => notify('Added small-1-1214. Nothing uses it yet.', () => Promise.resolve(), { href: '#/inbox?state=dismissed', label: 'Review switch' }));
    await waitFor(() => expect(alone.isConnected).toBe(false));
    const both = document.querySelector('.toast') as HTMLElement;
    expect(within(both).getByRole('link', { name: 'Review switch' }).className).toBe('ib-next');
    expect(within(both).getAllByRole('button').map((b) => b.textContent || b.getAttribute('aria-label'))).toEqual(['Undo', 'Dismiss']);
    act(() => notify('Added small-1-1214. Nothing uses it yet.', undefined, { href: '#/inbox?state=dismissed', label: 'Review switch' }));
    await user.click(await screen.findByRole('button', { name: 'Review switch' }));
    await waitFor(() => expect(location.hash).toBe('#/inbox?state=dismissed'));
  });

  it.each([
    ['#/inbox', 'All caught up', 'Nothing needs a decision now: bobr lists here what changed outside it and what needs one.', 'See the rules', '#/upstream'],
    ['#/inbox?state=auto_applied', 'bobr has applied nothing by itself', 'A change your rules let bobr apply by itself is listed here, with its undo.', 'Set the rules', '#/upstream'],
    ['#/inbox?state=dismissed', 'Nothing dismissed', 'An item you dismiss moves here, and Restore puts it back under Needs you while its cause lasts.', 'Back to Needs you', '#/inbox'],
  ])('says %s holds nothing with an icon, a title, one sentence and one filled action', async (hash, title, body, action, to) => {
    renderWithApp({ hash, routes: inboxRoutes([]) });
    const empty = (await screen.findByText(title)).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).not.toBeNull();
    expect(title.endsWith('.')).toBe(false);
    expect(within(empty).getByText(body)).toBeTruthy();
    expect(within(empty).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([[action, to, 'btn pri']]);
    // The page's one filled button is the empty state's, and the header draws no second way to the same page.
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(1);
    expect(screen.queryAllByRole('link', { name: 'Rules' }).map((a) => a.getAttribute('href'))).toEqual(to === '#/upstream' ? [] : ['#/upstream']);
    // An empty tab stands alone: no toolbar, no table, no lede. The header keeps its tabs.
    expect(screen.queryByRole('toolbar', { name: 'Inbox' })).toBeNull();
    expect(screen.queryByRole('table', { name: 'Inbox' })).toBeNull();
    expect(screen.queryByText(/a decision, newest first/)).toBeNull();
    expect(within(screen.getByRole('navigation', { name: 'Inbox states' })).getAllByRole('link')).toHaveLength(3);
  });

  it('says a list that cannot be read in its place, with Try again, under the header and its tabs', async () => {
    let fail = true;
    const routes = inboxRoutes();
    const list = routes.find((r) => r.method === 'GET' && r.path === '/admin/v1/inbox')!;
    const flaky: FixtureRoute = {
      ...list,
      reply: (req, m) => (fail && req.query.get('limit') === '200' ? { status: 503, body: { error: { code: 'unavailable', message: 'the inbox is being rebuilt' } } } : list.reply(req, m)),
    };
    const { user } = renderWithApp({ hash: '#/inbox', routes: [flaky, ...routes] });
    expect(await screen.findByText('Items did not load')).toBeTruthy();
    expect(screen.getByText('the inbox is being rebuilt')).toBeTruthy();
    expect(within(screen.getByRole('navigation', { name: 'Inbox states' })).getAllByRole('link')).toHaveLength(3);
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table', { name: 'Inbox' })).toBeTruthy();
  });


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
    await user.click(within(bar()).getByRole('button', { name: 'Apply' }));
    const drawer = await screen.findByRole('dialog');
    expect(within(drawer).getByText("Each item's first action, as one change in history with one undo.")).toBeTruthy();
    // One line per item it carries out, as the item's own dialog says it: a vendor's id in the code font, a name in the text face.
    const [nimbus, large] = [NEW_MODEL, PRICE].map((t) => inboxItems(new Date()).find((it) => it.title === t)!);
    const lines = [...drawer.querySelectorAll('.ib-picks > li')];
    expect(lines.map((li) => li.textContent)).toEqual([actSentence(nimbus, 'add_model'), actSentence(large, 'apply_price')]);
    expect(lines[0].textContent).toMatch(/^bobr adds fake-a\/nimbus-2 as a model, routed to fake-a\./);
    expect([...lines[0].querySelectorAll('.mono')].map((m) => m.textContent)).toEqual(['fake-a/nimbus-2']);
    expect(within(drawer).getByText(/^Left out, since their first action is not one Apply carries out:/).textContent)
      .toBe('Left out, since their first action is not one Apply carries out: fake-a-monthly.');
    expect(drawer.querySelector('.ib-skip .mono')).toBeNull();
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByRole('button', { name: 'Apply 2 changes' });
    expect(manyCalls(calls)[0].query.get('dry_run')).toBe('true');
    expect(JSON.parse(manyCalls(calls)[0].body!)).toEqual({ acts: [
      { id: 'new_model:fake-a/nimbus-2', action: 'add_model' },
      { id: 'price_change:large-1:fake-a:3f9a0c1b2d4e', action: 'apply_price' },
    ] });
    await user.click(within(drawer).getByRole('button', { name: 'Apply 2 changes' }));
    expect(await screen.findByText('Applied 2 items, as one change in history.')).toBeTruthy();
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
    expect(await screen.findByText('Undid the changes. bobr put back what they replaced. The items do not come back to Needs you.')).toBeTruthy();
    expect(queryTitle(PRICE)).toBeNull();
  });

  it('offers Apply only on Needs you, and only when a ticked item has an action it carries out', async () => {
    const { user } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(within(rowOf(BUDGET)).getByRole('checkbox'));
    expect((within(bar()).getByRole('button', { name: 'Apply' }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(within(rowOf(NEW_MODEL)).getByRole('checkbox'));
    expect((within(bar()).getByRole('button', { name: 'Apply' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('says why a greyed Apply takes nothing, on the page and in its tooltip, until a ticked item has an action it carries out', async () => {
    const VERSION = 'fake-b lists small-1-1214, which looks like a newer version of small-1 (a guess from its name).';
    const NO_APPLY = 'None of the selected items has an action Apply can take here: open each one, or dismiss them.';
    const { user } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(within(rowOf(VERSION)).getByRole('checkbox')); // its first action, Review switch, opens a page
    const apply = within(bar()).getByRole('button', { name: 'Apply' }) as HTMLButtonElement;
    expect(apply.disabled).toBe(true);
    expect(apply.getAttribute('title')).toBe(NO_APPLY);
    // A phone has no tooltip: the sentence is on the page too, once, in the bar under its buttons (the kit's
    // BulkBar says why an action is off), and Apply is described by it.
    const why = screen.getByText(NO_APPLY);
    expect([why.parentElement!.className, why.closest('.bulk-bar') === bar(), apply.getAttribute('aria-describedby') === why.id]).toEqual(['bulk-why', true, true]);
    await user.click(within(rowOf(PRICE)).getByRole('checkbox'));
    const two = within(bar()).getByRole('button', { name: 'Apply' }) as HTMLButtonElement;
    expect(two.disabled).toBe(false);
    expect(two.getAttribute('title')).toBeNull();
    expect(screen.queryByText(NO_APPLY)).toBeNull();
    expect(screen.getByText('2 selected')).toBeTruthy();
  });

  it('counts what the list shows on the All chip, the kind\'s group chip and the heading when a kind is chosen', async () => {
    const open = inboxItems(new Date()).filter((i) => i.state === 'open');
    const n = open.filter((i) => i.kind === 'price_change').length;
    const quality = open.filter((i) => i.group === 'quality').length;
    renderWithApp({ hash: '#/inbox?kind=price_change', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    const show = screen.getByRole('group', { name: 'Show' });
    const chipText = (name: RegExp) => within(show).getByRole('button', { name }).textContent;
    expect(chipText(/^All/)).toBe(`All ${n}`);
    expect(chipText(/^Models/)).toBe(`Models ${n}`);
    expect(chipText(/^Quality/)).toBe(`Quality ${quality}`); // a group the kind is not in keeps its own count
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
    expect(within(bar()).getByRole('button', { name: 'Restore' })).toBeTruthy();
    expect(within(bar()).queryByRole('button', { name: 'Apply' })).toBeNull();
  });

  it("undoes a bulk Apply that changed one object with that item's own undo", async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    for (const title of [NEW_MODEL, BUDGET]) await user.click(within(rowOf(title)).getByRole('checkbox'));
    await user.click(within(bar()).getByRole('button', { name: 'Apply' }));
    const drawer = await screen.findByRole('dialog', { name: 'Apply · 1 item' });
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const review = await within(drawer).findByRole('list', { name: 'What changes' });
    // The server names the new model from the id fake-a lists.
    expect(review.querySelector('.bulk-obj')?.textContent).toBe('fake-a-nimbus-2');
    expect(within(review).getByText('Creates the model.')).toBeTruthy();
    await user.type(within(drawer).getByRole('textbox'), 'try nimbus-2');
    await user.click(within(drawer).getByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByText('Applied 1 item.')).toBeTruthy();
    expect(manyCalls(calls)[1].headers['X-Bobr-Reason']).toBe('try nimbus-2');
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await screen.findByText('Undid the change. bobr put back what it replaced.')).toBeTruthy();
    const undo = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/inbox/act');
    expect(undo.map((c) => JSON.parse(c.body!))).toEqual([{ id: 'new_model:fake-a/nimbus-2', action: 'undo' }]);
  });

  it("undoes a bulk Apply of one item's limits with that item's own undo", async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    await user.click(within(rowOf(LIMITS)).getByRole('checkbox'));
    await user.click(within(bar()).getByRole('button', { name: 'Apply' }));
    const drawer = await screen.findByRole('dialog');
    expect(within(drawer).queryByText(/^Left out/)).toBeNull();
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(drawer).findByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByText('Applied 1 item.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await screen.findByText('Undid the change. bobr put back what it replaced.')).toBeTruthy();
    const undo = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/inbox/act').map((c) => JSON.parse(c.body!));
    expect(undo).toEqual([{ id: 'limits_change:large-1:9b1c2d3e4f5a', action: 'undo' }]);
  });

  it('says why a bulk Apply was refused, and changes nothing', async () => {
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    await screen.findByRole('table', { name: 'Inbox' });
    for (const title of [PRICE, LIMITS]) await user.click(within(rowOf(title)).getByRole('checkbox'));
    await user.click(within(bar()).getByRole('button', { name: 'Apply' }));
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
    await user.click(within(bar()).getByRole('button', { name: 'Restore' }));
    expect(await screen.findByText('Restored 3 items.')).toBeTruthy();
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
    await user.click(within(bar()).getByRole('button', { name: 'Restore' }));
    expect(await screen.findByText('Restored 1 item.')).toBeTruthy();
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

  it('says when nothing needs you, with no lede', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes([]) });
    expect(await screen.findByText('All caught up')).toBeTruthy();
    expect(screen.getByText('Nothing needs a decision now: bobr lists here what changed outside it and what needs one.')).toBeTruthy();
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
    // It ends the list, after the last row, in the box the list scrolls in.
    expect(line!.parentElement?.className).toBe('lbody ib-list');
    // The heading's count and the chips leave them out.
    expect(screen.getByText('13 things need a decision, newest first. Nothing changes until you pick an action.')).toBeTruthy();
    expect(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: /All/ }).textContent).toBe('All 13');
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
    expect(await screen.findByText('All caught up')).toBeTruthy();
    expect(document.querySelector('.ib-unrouted')?.textContent).toBe(text);
    // Under the empty state it is the foot of the page, not part of the list's box.
    if (text) expect(document.querySelector('.ib-unrouted')?.parentElement?.className).toBe('ib');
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
    expect(await screen.findByText('All caught up')).toBeTruthy();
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
    expect(await screen.findByText('No items match')).toBeTruthy();
    // The heading counts the group, which holds nothing: the empty list says so, and there is no heading.
    expect(screen.queryByText(/a decision, newest first/)).toBeNull();
  });

  it('keeps Load more in reach when no loaded item is of the group picked, though the tab holds more', async () => {
    const alerts = Array.from({ length: 2 }, (_, i) => one({ id: `alert:a:${i}`, kind: 'alert', group: 'quality', title: `Alert ${i} is firing.` }));
    const budget = one({ id: 'budget:b', kind: 'budget', group: 'spend', title: 'The budget fake-a-monthly is at 90%.' });
    const counts = { open: 3, auto_applied: 0, dismissed: 0, by_kind: { alert: 2, budget: 1 }, by_group: { quality: 2, spend: 1 } };
    // The second page waits for release, so the test sees the button held while it is read.
    let release = () => {};
    const reply = (r: ApiRequest) => (r.query.get('cursor')
      ? new Promise<{ body: unknown }>((ok) => { release = () => ok({ body: { items: [budget], counts, next_cursor: '', unavailable: [] } }); })
      : { body: { items: alerts, counts, next_cursor: '2', unavailable: [] } });
    const { user, calls } = renderWithApp({ hash: '#/inbox?group=spend', routes: [{ method: 'GET', path: '/admin/v1/inbox', reply }] });
    // The switch counts one spend item, the two loaded are alerts: the list says so and offers the next page.
    const none = (await screen.findByText('No Spend items loaded yet')).closest('.empty') as HTMLElement;
    expect(none.querySelector('.empty-b')?.textContent).toBe('None of the 2 items loaded so far is in this group, and the tab holds more.');
    expect(screen.queryByText('Nothing matches these filters.')).toBeNull();
    expect(within(none).getByRole('link', { name: 'Clear filters' }).getAttribute('href')).toBe('#/inbox');
    const more = within(none).getByRole('button', { name: 'Load more' });
    await user.click(more);
    await waitFor(() => expect(more.getAttribute('aria-disabled')).toBe('true'));
    await user.click(more);
    release();
    expect(await findTitle('The budget fake-a-monthly is at 90%.')).toBeTruthy();
    expect(calls.filter((c) => c.path === '/admin/v1/inbox' && c.query.get('cursor') === '2')).toHaveLength(1);
    expect(within(table()).getAllByRole('row')).toHaveLength(2);
    // The button went with the empty state: the focus is in the row it brought, not on the page's body.
    expect(rowOf('The budget fake-a-monthly is at 90%.').contains(document.activeElement)).toBe(true);
  });

  it('holds Load more and the row boxes while the list of another kind is read', async () => {
    const alerts = Array.from({ length: 2 }, (_, i) => one({ id: `alert:a:${i}`, kind: 'alert', group: 'quality', title: `Alert ${i} is firing.` }));
    const counts = { open: 5, auto_applied: 0, dismissed: 0, by_kind: { alert: 4, budget: 1 }, by_group: { quality: 4, spend: 1 } };
    let release = () => {};
    const reply = (r: ApiRequest) => (r.query.get('kind')
      ? new Promise<{ body: unknown }>((ok) => { release = () => ok({ body: { items: [], counts, next_cursor: '', unavailable: [] } }); })
      : { body: { items: alerts, counts, next_cursor: '2', unavailable: [] } });
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: [signedInAs('change'), { method: 'GET', path: '/admin/v1/inbox', reply }] });
    const box = () => within(rowOf('Alert 0 is firing.')).getByRole('checkbox') as HTMLInputElement;
    await screen.findByRole('table', { name: 'Inbox' });
    expect(box().disabled).toBe(false);
    await addKind(user, 'budget');
    await waitFor(() => expect(location.hash).toBe('#/inbox?kind=budget'));
    // The alerts stay in view under the new chip, but they are the last list's: no box ticks, and Load more,
    // whose cursor is that list's, waits.
    expect(box().disabled).toBe(true);
    const more = screen.getByRole('button', { name: 'Loading' });
    expect(more.getAttribute('aria-disabled')).toBe('true');
    await user.click(more);
    expect(calls.filter((c) => c.path === '/admin/v1/inbox' && c.query.get('cursor'))).toHaveLength(0);
    release();
    expect(await screen.findByText('No items match')).toBeTruthy();
  });

  it('counts the listed rows on the chips off Needs you, and says when a group there holds nothing', async () => {
    const { user } = renderWithApp({ hash: '#/inbox?state=auto_applied', routes: inboxRoutes() });
    expect(await findTitle('fake-b lowered the price of small-2: output $1.60 -> $1.20 per 1M tokens.')).toBeTruthy();
    const chips = screen.getByRole('group', { name: 'Show' });
    expect(within(chips).getAllByRole('button').map((b) => b.textContent)).toEqual(
      ['All 2', 'Models 1', 'Vendors 1', 'Spend 0', 'Quality 0', 'Config 0']);
    await user.click(within(chips).getByRole('button', { name: /Quality/ }));
    expect(await screen.findByText('No items match')).toBeTruthy();
    expect(location.hash).toBe('#/inbox?state=auto_applied&group=quality');
  });

  it('restores from Dismissed and lists what bobr applied by itself', async () => {
    const { user } = renderWithApp({ hash: '#/inbox?state=dismissed', routes: inboxRoutes() });
    const row = (await findTitle("fake-a reports charging 14% more than bobr's price for mid-1 over the last 7 days.")).closest('tr')!;
    await user.click(within(row as HTMLElement).getByRole('button', { name: 'Restore' }));
    expect(await screen.findByText('Restored 1 item.')).toBeTruthy();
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
    expect(await screen.findByText('Restored 1 item.')).toBeTruthy();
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

  it('says which kinds could not be read, and pages with Load more', async () => {
    const items = Array.from({ length: 3 }, (_, i) => one({ id: `alert:a:${i}`, kind: 'alert', group: 'quality', title: `Alert ${i} is firing.` }));
    const list = (cursor: string | null) => ({
      items: cursor ? items.slice(2) : items.slice(0, 2),
      counts: { open: 3, auto_applied: 0, dismissed: 0, by_kind: { alert: 3 }, by_group: { quality: 3 } },
      next_cursor: cursor ? '' : '2', unavailable: ['budget', 'alert'],
    });
    // The second page waits for release, so the test sees Load more held while it is read.
    let release = () => {};
    const reply = (r: ApiRequest) => {
      const cursor = r.query.get('cursor');
      return cursor ? new Promise<{ body: unknown }>((ok) => { release = () => ok({ body: list(cursor) }); }) : { body: list(null) };
    };
    const { user, calls } = renderWithApp({ hash: '#/inbox', routes: [{ method: 'GET', path: '/admin/v1/inbox', reply }] });
    expect(await screen.findByText('Some kinds could not be read just now: budgets and alerts. The rest are listed.')).toBeTruthy();
    const more = screen.getByRole('button', { name: 'Load more' }) as HTMLButtonElement;
    expect(screen.getByText('2 of 3 items')).toBeTruthy();
    await user.click(more);
    await waitFor(() => expect(more.getAttribute('aria-disabled')).toBe('true'));
    await user.click(more);
    release();
    expect(await screen.findByText('Alert 2 is firing.')).toBeTruthy();
    expect(screen.getAllByText('Alert 2 is firing.')).toHaveLength(1);
    expect(calls.filter((c) => c.path === '/admin/v1/inbox' && c.query.get('cursor'))).toHaveLength(1);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    expect(screen.getByText('3 items')).toBeTruthy();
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
