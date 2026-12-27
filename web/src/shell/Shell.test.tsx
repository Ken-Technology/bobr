// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { type ReactNode, useContext, useEffect } from 'react';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { api } from '../api/client';
import type { FixtureRoute } from '../fixtures/transport';
import { renderWithApp } from '../test/render';
import { HeaderRoot } from '../ui/kit';
import { recent } from './recent';
import { initials } from './Shell';
import { phoneBar, SECTIONS } from './sections';

// The shell's own tests use the real sections but render no screen, so they hold however many
// screen folders exist. A test that needs a page sets found.screen.
const found = vi.hoisted(() => ({ screen: undefined as undefined | { path: string; nav?: string; render(): ReactNode } }));
vi.mock('./screens', async (importOriginal) => ({ ...(await importOriginal<typeof import('./screens')>()), findScreen: () => found.screen }));

const names = (el: HTMLElement, role: 'link' | 'button') => within(el).getAllByRole(role).map((x) => x.textContent);
const onBar = phoneBar(SECTIONS);
const barLabels = onBar.map((x) => x.label);
const moreLabels = SECTIONS.filter((x) => !onBar.includes(x)).map((x) => x.label);
const PAGES = 'Search pages, operations, models, agents...';

// Root prints what the shell gives a page's header as its first breadcrumb.
function Root() {
  const h = useContext(HeaderRoot);
  return <p data-testid="root">{h?.root ? `${h.root.label} ${h.root.href}` : 'none'}</p>;
}

// objects answers a kind's list with objects of these names.
const objects = (kind: string, names: string[]): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/objects/${kind}`, reply: () => ({ body: names.map((name) => ({ kind, name, version: 1, spec: {} })) }),
});
// keys answers the key list: one agent, one plain key, one revoked agent.
const keys: FixtureRoute = {
  method: 'GET', path: '/admin/v1/keys',
  reply: () => ({ body: [{ name: 'support-bot', role: 'read' }, { name: 'ci-deploy', role: 'call' }, { name: 'old-bot', role: 'read', revoked_at: '2026-11-01T00:00:00Z' }] }),
};
const LISTS = [objects('operation', ['support.reply', 'support.classify']), objects('model', ['large-1']), objects('vendor', ['fake-a']), objects('prompt', ['support/reply']), objects('budget', ['support']), keys];
const asReader: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
};

// groups are the open palette's groups, and labels their names in order.
const groups = () => within(screen.getByRole('listbox', { name: 'Results' })).getAllByRole('group');
const labels = () => groups().map((g) => g.firstElementChild!.textContent);

// Viewed is a page that reports itself as a header with breadcrumbs does.
function Viewed() {
  const h = useContext(HeaderRoot);
  useEffect(() => h?.viewed?.({ href: '#/operations/support.reply', label: 'support.reply' }), [h]);
  return null;
}

describe('shell', () => {
  afterEach(() => {
    found.screen = undefined;
    vi.restoreAllMocks();
  });

  it('lists the project, Search, the sections in three groups, and the person', async () => {
    renderWithApp();
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(names(nav, 'link')).toEqual(['Inbox', 'Agents', 'Operations', 'Models', 'Calls', 'Monitoring', 'Evals', 'Spend']);
    // A divider sits where the group changes: after Inbox and after Models.
    expect([...nav.children].map((el) => (el.tagName === 'HR' ? '|' : el.textContent))).toEqual([
      'Inbox', '|', 'Agents', 'Operations', 'Models', '|', 'Calls', 'Monitoring', 'Evals', 'Spend',
    ]);
    expect(within(nav).getByRole('link', { name: 'Spend' }).getAttribute('aria-current')).toBe('page');
    expect(within(nav).getByRole('link', { name: 'Agents' }).getAttribute('href')).toBe('#/keys');
    expect(within(nav).getByRole('link', { name: 'Monitoring' }).getAttribute('href')).toBe('#/analytics');
    const side = screen.getByRole('complementary');
    expect(within(side).getByRole('button', { name: 'Project demo' }).textContent).toBe('bobr/demo');
    expect(within(side).getByRole('button', { name: 'Search' })).toBeTruthy();
    expect(within(side).getByRole('link', { name: 'Settings' }).getAttribute('href')).toBe('#/settings');
    expect(within(side).getByText('ana@example.com')).toBeTruthy();
    expect(within(side).getByText('Admin')).toBeTruthy();
    expect(within(side).getByText('AN')).toBeTruthy();
  });

  it('opens the project menu, which names the project and copies its name', async () => {
    const { user } = renderWithApp();
    const side = await screen.findByRole('complementary');
    const button = within(side).getByRole('button', { name: 'Project demo' });
    expect(button.getAttribute('aria-expanded')).toBe('false');
    await user.click(button);
    expect(button.getAttribute('aria-expanded')).toBe('true');
    const menu = screen.getByRole('menu', { name: 'Project' });
    expect(within(menu).getByText('demo')).toBeTruthy();
    await user.click(within(menu).getByRole('menuitem', { name: 'Copy project name' }));
    expect(await navigator.clipboard.readText()).toBe('demo');
    expect(await screen.findByText('Project name copied')).toBeTruthy();
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(button);
    // Escape closes it too, and the focus goes back to the button.
    await user.click(button);
    screen.getByRole('menuitem', { name: 'Copy project name' }).focus();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it('opens the palette from Search and from Ctrl+K, and a picked page opens', async () => {
    const { user } = renderWithApp();
    const side = await screen.findByRole('complementary');
    await user.click(within(side).getByRole('button', { name: 'Search' }));
    await user.type(await screen.findByPlaceholderText(PAGES), 'Vendors');
    await user.keyboard('{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/vendors'));
    await waitFor(() => expect(screen.queryByPlaceholderText(PAGES)).toBeNull());
    await user.keyboard('{Control>}k{/Control}');
    expect(await screen.findByPlaceholderText(PAGES)).toBeTruthy();
    await user.keyboard('{Control>}k{/Control}');
    await waitFor(() => expect(screen.queryByPlaceholderText(PAGES)).toBeNull());
  });

  it('reads the lists only once the palette is open, and opens an operation by its name', async () => {
    const { calls, user } = renderWithApp({ routes: LISTS });
    const side = await screen.findByRole('complementary');
    const lists = () => calls.map((c) => c.path).filter((p) => p.startsWith('/admin/v1/objects/') || p === '/admin/v1/keys').sort();
    expect(lists()).toEqual([]);
    await user.click(within(side).getByRole('button', { name: 'Search' }));
    const box = await screen.findByPlaceholderText(PAGES);
    await waitFor(() => expect(lists()).toEqual([
      '/admin/v1/keys', '/admin/v1/objects/budget', '/admin/v1/objects/model', '/admin/v1/objects/operation', '/admin/v1/objects/prompt', '/admin/v1/objects/vendor',
    ]));
    // An agent is a key that is not a plain call key and is not revoked.
    expect(await screen.findByText('support-bot')).toBeTruthy();
    expect(screen.getByText('Calls this month')).toBeTruthy();
    // A prompt and a budget are listed by name too.
    expect(await screen.findByText('support/reply')).toBeTruthy();
    expect(await screen.findByText('support')).toBeTruthy(); // the budget; "Budgets" alone would also be the Spend tab's line
    expect(screen.queryByText('ci-deploy')).toBeNull();
    expect(screen.queryByText('old-bot')).toBeNull();
    // The groups stand in their order, and nothing was viewed yet.
    expect(labels()).toEqual(['Pages', 'Operations', 'Models', 'Vendors', 'Agents', 'Prompts', 'Budgets']);
    await user.type(box, 'support.cl');
    await user.keyboard('{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/operations/support.classify'));
    expect(recent('demo')[0]).toMatchObject({ href: '#/operations/support.classify', label: 'support.classify' });
    // The next time it opens, the picked operation is first under Recently viewed.
    await user.keyboard('{Control>}k{/Control}');
    await screen.findByPlaceholderText(PAGES);
    expect(labels()[0]).toBe('Recently viewed');
    expect(within(groups()[0]).getAllByRole('option')[0].getAttribute('href')).toBe('#/operations/support.classify');
  });

  it('reads the lists again the next time the palette opens', async () => {
    const { calls, user } = renderWithApp({ routes: LISTS });
    const side = await screen.findByRole('complementary');
    const reads = () => calls.filter((c) => c.path === '/admin/v1/objects/operation').length;
    await user.click(within(side).getByRole('button', { name: 'Search' }));
    await screen.findByPlaceholderText(PAGES);
    await waitFor(() => expect(reads()).toBe(1));
    await user.keyboard('{Control>}k{/Control}');
    await waitFor(() => expect(screen.queryByPlaceholderText(PAGES)).toBeNull());
    await user.keyboard('{Control>}k{/Control}');
    await waitFor(() => expect(reads()).toBe(2));
  });

  it('leaves the agents out for a role that cannot list keys', async () => {
    const { calls, user } = renderWithApp({ routes: [asReader, ...LISTS] });
    const side = await screen.findByRole('complementary');
    await user.click(within(side).getByRole('button', { name: 'Search' }));
    await screen.findByPlaceholderText('Search pages, operations, models...');
    expect(await screen.findByText('support.reply')).toBeTruthy();
    expect(calls.some((c) => c.path === '/admin/v1/keys')).toBe(false);
    expect(screen.queryByText('support-bot')).toBeNull();
  });

  it('shows no group for a list that cannot be read', async () => {
    const refused: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'no' } } }) };
    const { user } = renderWithApp({ routes: [refused, ...LISTS] });
    await user.click(within(await screen.findByRole('complementary')).getByRole('button', { name: 'Search' }));
    await screen.findByPlaceholderText(PAGES);
    expect(await screen.findByText('support')).toBeTruthy();
    await waitFor(() => expect(labels()).toEqual(['Pages', 'Operations', 'Models', 'Agents', 'Prompts', 'Budgets']));
  });

  it('keeps what a page reports as viewed, and the palette lists it under Recently viewed', async () => {
    found.screen = { path: 'operations', render: () => <Viewed /> };
    const { user } = renderWithApp({ hash: '#/operations/support.reply' });
    await waitFor(() => expect(recent('demo')[0]).toMatchObject({ href: '#/operations/support.reply', label: 'support.reply' }));
    await user.click(within(await screen.findByRole('complementary')).getByRole('button', { name: 'Search' }));
    await screen.findByPlaceholderText(PAGES);
    expect(await screen.findByText('Recently viewed')).toBeTruthy();
    expect(screen.getByText('support.reply')).toBeTruthy();
  });

  it("gives a page's header its section as the first breadcrumb, and none outside a section", async () => {
    found.screen = { path: 'prompts', render: () => <Root /> };
    renderWithApp({ hash: '#/prompts/support' });
    expect((await screen.findByTestId('root')).textContent).toBe('Operations #/operations');
    found.screen = { path: 'nowhere', render: () => <Root /> };
    act(() => {
      location.hash = '#/nowhere';
    });
    await waitFor(() => expect(screen.getByTestId('root').textContent).toBe('none'));
  });

  it('lists the bar entries on the phone bar, and More opens the others, Settings, the theme and Sign out', async () => {
    const { user } = renderWithApp();
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    expect([...names(bar, 'link'), ...names(bar, 'button')]).toEqual([...barLabels, 'More']);
    expect(barLabels).toEqual(['Inbox', 'Calls', 'Agents', 'Operations']);
    await user.click(within(bar).getByRole('button', { name: 'More' }));
    const sheet = screen.getByRole('dialog', { name: 'More' });
    expect(names(sheet, 'link')).toEqual([...moreLabels, 'Settings']);
    expect(within(sheet).getByRole('group', { name: 'Theme' })).toBeTruthy();
    expect(within(sheet).getByRole('button', { name: 'Sign out' })).toBeTruthy();
  });

  it('puts Search first in the More sheet, and it opens the palette', async () => {
    const { user } = renderWithApp();
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    await user.click(within(bar).getByRole('button', { name: 'More' }));
    const sheet = screen.getByRole('dialog', { name: 'More' });
    const search = within(sheet).getByRole('button', { name: 'Search' });
    expect(search.parentElement!.firstElementChild).toBe(search);
    await user.click(search);
    expect(screen.queryByRole('dialog', { name: 'More' })).toBeNull();
    expect(await screen.findByPlaceholderText(PAGES)).toBeTruthy();
  });

  it('closes the More sheet on Escape and puts the focus back on More', async () => {
    const { user } = renderWithApp();
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    const more = within(bar).getByRole('button', { name: 'More' });
    await user.click(more);
    const sheet = screen.getByRole('dialog', { name: 'More' });
    within(sheet).getByRole('link', { name: 'Settings' }).focus(); // the focus is in the sheet, not on More
    expect(document.activeElement).not.toBe(more);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'More' })).toBeNull();
    expect(more.getAttribute('aria-expanded')).toBe('false');
    expect(document.activeElement).toBe(more);
    // A key other than Escape leaves an open sheet open.
    await user.click(more);
    await user.keyboard('{ArrowDown}');
    expect(screen.queryByRole('dialog', { name: 'More' })).toBeTruthy();
  });

  it('scrolls only the More list, fading its foot while more is below, under a pinned theme and Sign out', async () => {
    // jsdom lays nothing out: every element says it is 600px tall with 400px showing.
    vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(600);
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(400);
    const { user } = renderWithApp();
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    await user.click(within(bar).getByRole('button', { name: 'More' }));
    const sheet = screen.getByRole('dialog', { name: 'More' });
    const list = within(sheet).getByRole('link', { name: 'Settings' }).parentElement!;
    expect(list).not.toBe(sheet);
    expect(list.contains(within(sheet).getByRole('group', { name: 'Theme' }))).toBe(false);
    expect(list.contains(within(sheet).getByRole('button', { name: 'Sign out' }))).toBe(false);
    expect(list.classList.contains('fade')).toBe(true);
    Object.defineProperty(list, 'scrollTop', { configurable: true, value: 200 });
    fireEvent.scroll(list);
    expect(list.classList.contains('fade')).toBe(false);
  });

  it('shows "Not in this build yet" for a section with no screen', async () => {
    renderWithApp({ hash: '#/models' });
    expect(await screen.findByText('Not in this build yet')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Models' })).toBeTruthy();
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Models' }).getAttribute('aria-current')).toBe('page');
  });

  it('lights the section of a tab, and the tab', async () => {
    renderWithApp({ hash: '#/vendors' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Models' }).getAttribute('aria-current')).toBe('page');
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('heading', { name: 'Models' })).toBeTruthy();
    expect(within(header).getByRole('link', { name: 'Vendors' }).getAttribute('aria-current')).toBe('page');
    expect(within(header).getAllByRole('link').map((a) => a.textContent)).toEqual(['Models', 'Vendors', 'Catalog']);
  });

  it('lights Monitoring for Alerts, and Settings for Notifications', async () => {
    renderWithApp({ hash: '#/alerts' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Monitoring' }).getAttribute('aria-current')).toBe('page');
    expect(within(screen.getByRole('navigation', { name: 'Monitoring' })).getByRole('link', { name: 'Alerts' }).getAttribute('aria-current')).toBe('page');
    act(() => {
      location.hash = '#/channels';
    });
    const side = screen.getByRole('complementary');
    await waitFor(() => expect(within(side).getByRole('link', { name: 'Settings' }).getAttribute('aria-current')).toBe('page'));
    expect(within(screen.getByRole('navigation', { name: 'Settings' })).getByRole('link', { name: 'Notifications' }).getAttribute('aria-current')).toBe('page');
  });

  it('sends an old address to its new place', async () => {
    renderWithApp({ hash: '#/agents?from=mail' });
    await screen.findByRole('navigation', { name: 'Sections' });
    await waitFor(() => expect(window.location.hash).toBe('#/keys/connect?from=mail'));
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Agents' }).getAttribute('aria-current')).toBe('page');
  });

  it('puts the new address in place of the old one, so Back goes to the page before', async () => {
    renderWithApp({ hash: '#/models' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    act(() => {
      location.hash = '#/agents';
    });
    await waitFor(() => expect(location.hash).toBe('#/keys/connect'));
    await waitFor(() => expect(within(nav).getByRole('link', { name: 'Agents' }).getAttribute('aria-current')).toBe('page'));
    act(() => history.back());
    await waitFor(() => expect(location.hash).toBe('#/models'));
    await waitFor(() => expect(within(nav).getByRole('link', { name: 'Models' }).getAttribute('aria-current')).toBe('page'));
    // Forward comes back to the new address, never to the old one.
    act(() => history.forward());
    await waitFor(() => expect(location.hash).toBe('#/keys/connect'));
  });

  it('leaves an address that has not moved where it is', async () => {
    renderWithApp({ hash: '#/observability/ingest?x=1' });
    const side = await screen.findByRole('complementary');
    expect(within(side).getByRole('link', { name: 'Settings' }).getAttribute('aria-current')).toBe('page');
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('link', { name: 'Integrations' }).getAttribute('aria-current')).toBe('page');
    expect(location.hash).toBe('#/observability/ingest?x=1');
  });

  it('shows "Nothing here" for an unknown path, with a link to Inbox', async () => {
    renderWithApp({ hash: '#/nope' });
    expect(await screen.findByText('Nothing here')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Go to Inbox' }).getAttribute('href')).toBe('#/inbox');
  });

  it('shows Inbox for an empty hash', async () => {
    renderWithApp({ hash: '#' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Inbox' }).getAttribute('aria-current')).toBe('page');
  });

  it('switches the theme and remembers it', async () => {
    const { user } = renderWithApp({ search: '?theme=dark' });
    await user.click(await screen.findByRole('button', { name: 'Light theme' }));
    expect(document.documentElement.className).toBe('light');
    expect(localStorage.getItem('bobr-theme')).toBe('light');
    expect(window.location.search).toBe('?theme=light');
    expect(window.location.hash).toBe('#/spend');
    expect(screen.getByRole('button', { name: 'Light theme' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('signs out from the person menu', async () => {
    const { calls, user } = renderWithApp();
    await user.click(await screen.findByRole('button', { name: 'Account' }));
    const menu = screen.getByRole('menu');
    expect(within(menu).getByText('demo')).toBeTruthy();
    // A key another tab kept while this server signed in with keys: signing out removes it too.
    localStorage.setItem('bobr-key', 'bobr_other_tab');
    await user.click(within(menu).getByRole('menuitem', { name: 'Sign out' }));
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    const logout = calls.find((c) => c.method === 'POST' && c.path === '/auth/logout');
    expect(logout?.headers['Authorization']).toBeUndefined();
    expect(localStorage.getItem('bobr-key')).toBeNull();
  });

  it('signs out with a key by forgetting it', async () => {
    const { calls, user } = renderWithApp({ search: '?fixture=key' });
    await user.type(await screen.findByLabelText('API key'), 'bobr_k');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    await user.click(await screen.findByRole('button', { name: 'Account' }));
    await user.click(screen.getByRole('menuitem', { name: 'Sign out' }));
    expect(await screen.findByLabelText('API key')).toBeTruthy();
    expect(sessionStorage.getItem('bobr-key')).toBeNull();
    expect(calls.some((c) => c.path === '/auth/logout')).toBe(false);
  });

  it('returns to the sign-in screen on a later 401', async () => {
    renderWithApp({
      routes: [{ method: 'GET', path: '/admin/v1/ended', reply: () => ({ status: 401, body: { error: { code: 'unauthorized', message: 'session ended' } } }) }],
    });
    await screen.findByRole('navigation', { name: 'Sections' });
    await act(() => api.get('/admin/v1/ended').catch(() => undefined));
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: 'Sections' })).toBeNull();
  });

  it('writes initials', () => {
    expect([initials('Ana Moss'), initials('ana@example.com'), initials('API key'), initials('admin')]).toEqual(['AM', 'AN', 'AK', 'AD']);
  });

  // inboxOpen answers the Inbox count's read with n open items.
  const inboxOpen = (n: number): FixtureRoute => ({
    method: 'GET', path: '/admin/v1/inbox', reply: () => ({ body: { items: [], counts: { open: n, auto_applied: 0, dismissed: 0, by_kind: {}, by_group: {} }, next_cursor: '', unavailable: [] } }),
  });

  it('shows the Inbox count on a phone as a dot on the Inbox bar link, and none on More', async () => {
    renderWithApp({ routes: [inboxOpen(13)] });
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    const inbox = within(bar).getByRole('link', { name: 'Inbox' });
    await waitFor(() => expect(inbox.querySelector('.tb-dot')).not.toBeNull());
    expect(inbox.querySelector('.tb-dot')!.getAttribute('aria-hidden')).toBe('true');
    expect(within(bar).getByRole('button', { name: 'More' }).querySelector('.tb-dot')).toBeNull();
  });

  it('reads the Inbox count once a minute, however many places draw it', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const { calls } = renderWithApp({ routes: [inboxOpen(13)] });
      const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
      // The sidebar link and the dot on the Inbox bar link both draw it now.
      await waitFor(() => expect(within(bar).getByRole('link', { name: 'Inbox' }).querySelector('.tb-dot')).not.toBeNull());
      const reads = () => calls.filter((c) => c.path === '/admin/v1/inbox').length;
      expect(reads()).toBe(1);
      await act(() => vi.advanceTimersByTimeAsync(60_000));
      await waitFor(() => expect(reads()).toBe(2));
      await act(() => vi.advanceTimersByTimeAsync(1_000));
      expect(reads()).toBe(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it('draws no dot on the Inbox bar link while nothing is open', async () => {
    const { calls } = renderWithApp({ routes: [inboxOpen(0)] });
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/inbox')).toBe(true));
    expect(within(bar).getByRole('link', { name: 'Inbox' }).querySelector('.tb-dot')).toBeNull();
    expect(within(bar).getByRole('button', { name: 'More' }).querySelector('.tb-dot')).toBeNull();
  });
});
