// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { api } from '../api/client';
import type { FixtureRoute } from '../fixtures/transport';
import { renderWithApp } from '../test/render';
import { initials } from './Shell';
import { SECTIONS } from './sections';

// The shell's own tests use the real sections but render no screen, so they hold however many
// screen folders exist.
vi.mock('./screens', async (importOriginal) => ({ ...(await importOriginal<typeof import('./screens')>()), findScreen: () => undefined }));

const names = (el: HTMLElement, role: 'link' | 'button') => within(el).getAllByRole(role).map((x) => x.textContent);
const labels = (bar: boolean) => SECTIONS.filter((x) => !!x.bar === bar).map((x) => x.label);

describe('shell', () => {
  afterEach(() => vi.restoreAllMocks());

  it('lists the sections in the sidebar, the project, and the person', async () => {
    renderWithApp();
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    const links = names(nav, 'link');
    expect(links).toEqual(['Inbox', 'Spend', 'Operations', 'Models', 'Evals', 'Calls']);
    expect(within(nav).getByRole('link', { name: 'Spend' }).getAttribute('aria-current')).toBe('page');
    const side = screen.getByRole('complementary');
    expect(within(side).getByRole('link', { name: 'Settings' }).getAttribute('href')).toBe('#/settings');
    expect(within(side).getByText('demo')).toBeTruthy();
    expect(within(side).getByText('ana@example.com')).toBeTruthy();
    expect(within(side).getByText('Admin')).toBeTruthy();
    expect(within(side).getByText('AN')).toBeTruthy();
    expect(screen.queryByText(/Search or jump/)).toBeNull();
  });

  it('lists the bar entries on the phone bar, and More opens the others, Settings, the theme and Sign out', async () => {
    const { user } = renderWithApp();
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    expect([...names(bar, 'link'), ...names(bar, 'button')]).toEqual([...labels(true), 'More']);
    await user.click(within(bar).getByRole('button', { name: 'More' }));
    const sheet = screen.getByRole('dialog', { name: 'More' });
    expect(names(sheet, 'link')).toEqual([...labels(false), 'Settings']);
    expect(within(sheet).getByRole('group', { name: 'Theme' })).toBeTruthy();
    expect(within(sheet).getByRole('button', { name: 'Sign out' })).toBeTruthy();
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

  it('lights Settings for Notifications', async () => {
    renderWithApp({ hash: '#/alerts' });
    const side = await screen.findByRole('complementary');
    expect(within(side).getByRole('link', { name: 'Settings' }).getAttribute('aria-current')).toBe('page');
  });

  it('sends an old address to its new place', async () => {
    renderWithApp({ hash: '#/agents?from=mail' });
    await screen.findByRole('navigation', { name: 'Sections' });
    await waitFor(() => expect(window.location.hash).toBe('#/keys/connect?from=mail'));
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Spend' }).getAttribute('aria-current')).toBe('page');
  });

  it('puts the new address in place of the old one, so Back goes to the page before', async () => {
    renderWithApp({ hash: '#/models' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    act(() => {
      location.hash = '#/agents';
    });
    await waitFor(() => expect(location.hash).toBe('#/keys/connect'));
    await waitFor(() => expect(within(nav).getByRole('link', { name: 'Spend' }).getAttribute('aria-current')).toBe('page'));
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

  it('shows "Nothing here" for an unknown path, with a link to Spend', async () => {
    renderWithApp({ hash: '#/nope' });
    expect(await screen.findByText('Nothing here')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Go to Spend' }).getAttribute('href')).toBe('#/spend');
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

  it('shows the Inbox count on a phone: a dot on More, and the number on the sheet row', async () => {
    const { user } = renderWithApp({ routes: [inboxOpen(13)] });
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    const more = within(bar).getByRole('button', { name: 'More' });
    await waitFor(() => expect(more.querySelector('.tb-dot')).not.toBeNull());
    expect(more.querySelector('.tb-dot')!.getAttribute('aria-hidden')).toBe('true');
    await user.click(more);
    const sheet = screen.getByRole('dialog', { name: 'More' });
    const inbox = within(sheet).getByRole('link', { name: /^Inbox/ });
    expect(inbox.querySelector('.count')?.textContent).toBe('13');
    expect(within(sheet).getByRole('link', { name: 'Evals' }).querySelector('.count')).toBeNull();
  });

  it('reads the Inbox count once a minute, however many places draw it', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const { user, calls } = renderWithApp({ routes: [inboxOpen(13)] });
      const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
      const more = within(bar).getByRole('button', { name: 'More' });
      await waitFor(() => expect(more.querySelector('.tb-dot')).not.toBeNull());
      // The sidebar link, the dot on More and the sheet's row all draw it now.
      await user.click(more);
      expect(within(screen.getByRole('dialog', { name: 'More' })).getByRole('link', { name: /^Inbox/ }).querySelector('.count')).not.toBeNull();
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

  it('draws no dot on More while nothing in its sheet has a number', async () => {
    const { calls } = renderWithApp({ routes: [inboxOpen(0)] });
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/inbox')).toBe(true));
    expect(within(bar).getByRole('button', { name: 'More' }).querySelector('.tb-dot')).toBeNull();
  });
});
