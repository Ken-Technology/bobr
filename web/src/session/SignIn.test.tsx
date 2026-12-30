// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../test/render';
import type { FixtureRoute } from '../fixtures/transport';

describe('sign-in', () => {
  it('shows only the sign-in screen when the server answers 401', async () => {
    const { calls } = renderWithApp({ search: '?fixture=signed-out' });
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: 'Sections' })).toBeNull();
    expect(calls.map((c) => c.path).sort()).toEqual(['/admin/v1/me', '/healthz']);
  });

  it('leaves Recently viewed as it is when the session had ended before the page loaded, as when it ends with the page open', async () => {
    const viewed = JSON.stringify([{ href: '#/models/large-1', label: 'large-1', at: Date.now() }]);
    const lists = { 'bobr-recent:demo:ana%40example.com': viewed, 'bobr-recent:demo:bo%40example.com': viewed };
    renderWithApp({ search: '?fixture=signed-out' });
    // Kept from an earlier visit, before the server has answered who is asking (the render starts from an empty store).
    for (const [key, list] of Object.entries(lists)) localStorage.setItem(key, list);
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    // Whoever signs in next reads the list kept under their own name, and no other.
    expect(Object.fromEntries(Object.keys(lists).map((key) => [key, localStorage.getItem(key)]))).toEqual(lists);
  });

  it('says what bobr is beside the sign-in', async () => {
    renderWithApp({ search: '?fixture=signed-out' });
    expect(await screen.findByRole('heading', { level: 1, name: 'One place for every AI call' })).toBeTruthy();
    expect(screen.getByRole('heading', { level: 2, name: 'Sign in' })).toBeTruthy();
    expect([...document.querySelectorAll('.auth-pt > b')].map((b) => b.textContent)).toEqual([
      'Route and fall back', 'See every call and trace', 'Budgets that hold',
    ]);
    // The rows under each point are pictures of the app with invented names: a screen reader skips them.
    const examples = [...document.querySelectorAll('.auth-ex')];
    expect(examples).toHaveLength(6);
    expect(examples.every((e) => e.getAttribute('aria-hidden') === 'true')).toBe(true);
    expect(examples.every((e) => e.querySelector('a, button, input, [tabindex]') === null)).toBe(true);
    expect(examples.at(-1)!.textContent).toBe('support-bot$4,050.00 of $5,000.0081%');
    expect(screen.getByText('Use your work account.')).toBeTruthy();
    expect(screen.getByText(window.location.origin).className).toBe('mono');
    expect(screen.getByText(/^Signing in to/).className).toBe('auth-foot');
    // One filled button on the screen, and nothing of the old screen's classes.
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(1);
    expect(document.querySelector('[class*="signin"]')).toBeNull();
  });

  it('keeps every example on one line on a phone: the trace leaves out its time and the budget its percent, and no row wraps', async () => {
    renderWithApp({ search: '?fixture=signed-out' });
    await screen.findByRole('heading', { level: 2, name: 'Sign in' });
    // What a phone leaves out is the kit's hide-phone; the cost and the amounts stay as the app writes them.
    expect([...document.querySelectorAll('.auth-ex .hide-phone')].map((e) => e.textContent)).toEqual(['3.7\u00a0s', '81%']);
    const rows = [...document.querySelectorAll('.auth-ex')].map((e) => [...e.children].filter((c) => !c.classList.contains('hide-phone')).map((c) => c.textContent).join('|'));
    expect(rows[2]).toBe('|invoke_agent support-bot|$0.0300');
    expect(rows[5]).toBe('support-bot||$4,050.00 of $5,000.00');
    const fs = (await import(/* @vite-ignore */ 'node:fs' as string)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/signin.css`, 'utf8');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.auth-ex\{[^}]*flex-wrap:nowrap[^}]*white-space:nowrap/);
    expect(phone).toMatch(/\.auth-bar\{[^}]*flex:1 1 0[^}]*min-width:/);
  });

  it('switches the theme before signing in', async () => {
    const { user } = renderWithApp({ search: '?fixture=signed-out&theme=dark' });
    const theme = await screen.findByRole('group', { name: 'Theme' });
    await user.click(within(theme).getByRole('button', { name: 'Light theme' }));
    expect(document.documentElement.className).toBe('light');
    expect(localStorage.getItem('bobr-theme')).toBe('light');
    expect(window.location.search).toBe('?fixture=signed-out&theme=light');
    expect(within(theme).getByRole('button', { name: 'Light theme' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('asks for a key in key mode, and says so when none is pasted', async () => {
    const { calls, user } = renderWithApp({ search: '?fixture=key' });
    expect(await screen.findByText('Paste an API key with the read role or higher.')).toBeTruthy();
    expect(screen.getByRole('heading', { level: 1, name: 'One place for every AI call' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Continue with single sign-on' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    expect((await screen.findByRole('alert')).textContent).toBe('Paste an API key.');
    expect(calls.map((c) => c.path)).toEqual(['/healthz']);
  });

  it('says when a key cannot read this bobr', async () => {
    const low: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me', reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'the key has the call role' } } }),
    };
    const { user } = renderWithApp({ routes: [low], search: '?fixture=key' });
    await user.type(await screen.findByLabelText('API key'), 'bobr_call_only');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    expect((await screen.findByRole('alert')).textContent).toBe('That key cannot read this bobr. Use a key with the read role or higher.');
    expect(sessionStorage.getItem('bobr-key')).toBeNull();
  });

  it("follows the device's theme while it shows, as the app does once signed in", async () => {
    // A device whose setting changes while the page is open.
    const state = { light: false, listeners: new Set<() => void>() };
    vi.stubGlobal('matchMedia', vi.fn((query: string) => ({
      get matches() {
        return query === '(prefers-color-scheme: light)' && state.light;
      },
      addEventListener: (_: string, fn: () => void) => state.listeners.add(fn),
      removeEventListener: (_: string, fn: () => void) => state.listeners.delete(fn),
    })));
    try {
      document.documentElement.className = 'dark';
      renderWithApp({ search: '?fixture=signed-out' });
      await screen.findByRole('link', { name: 'Continue with single sign-on' });
      // The page listens to the device from an effect, which runs a moment after it is drawn.
      await waitFor(() => expect(state.listeners.size).toBeGreaterThan(0));
      act(() => {
        state.light = true;
        state.listeners.forEach((fn) => fn());
      });
      expect(document.documentElement.className).toBe('light');
      act(() => {
        state.light = false;
        state.listeners.forEach((fn) => fn());
      });
      expect(document.documentElement.className).toBe('dark');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('explains a refused account', async () => {
    renderWithApp({ search: '?fixture=signed-out&error=forbidden' });
    expect(await screen.findByText(/cannot sign in to this bobr/)).toBeTruthy();
    expect(window.location.search).toBe('?fixture=signed-out');
  });

  it('says that nobody can sign in while no project has members', async () => {
    renderWithApp({ search: '?fixture=signed-out&error=no_members' });
    expect(await screen.findByText(
      'Nobody can sign in yet: no project has members. An admin runs bobr member set <email or @domain> --role admin with an admin key, then you sign in again.',
    )).toBeTruthy();
    expect(window.location.search).toBe('?fixture=signed-out');
  });

  it('signs in with a key and sends it on every request', async () => {
    const { calls, user } = renderWithApp({ search: '?fixture=key' });
    await user.type(await screen.findByLabelText('API key'), 'bobr_test_key');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(await screen.findByRole('navigation', { name: 'Sections' })).toBeTruthy();
    const me = calls.filter((c) => c.path === '/admin/v1/me').at(-1)!;
    expect(me.headers['Authorization']).toBe('Bearer bobr_test_key');
    expect(sessionStorage.getItem('bobr-key')).toBe('bobr_test_key');
    expect(localStorage.getItem('bobr-key')).toBeNull();
  });

  it('refuses a key the server does not accept', async () => {
    const { user } = renderWithApp({ search: '?fixture=key' });
    await user.type(await screen.findByLabelText('API key'), 'wrong');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(await screen.findByText('That key was not accepted.')).toBeTruthy();
    expect(sessionStorage.getItem('bobr-key')).toBeNull();
  });

  it('refuses a key with a character no key has, without sending it', async () => {
    const { calls, user } = renderWithApp({ search: '?fixture=key' });
    await user.type(await screen.findByLabelText('API key'), 'bobr_k\u00e9y\u4e00');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(await screen.findByText('That key was not accepted.')).toBeTruthy();
    expect(calls.map((c) => c.path)).toEqual(['/healthz']);
    expect(sessionStorage.getItem('bobr-key')).toBeNull();
  });

  it('signs in with the cookie in single sign-on mode, forgetting a key left from key mode', async () => {
    const { calls } = renderWithApp();
    // Kept by "Keep me signed in" while this server signed in with keys. Sent, it would be checked
    // as a key and never fall back to the cookie.
    localStorage.setItem('bobr-key', 'bobr_left_over');
    expect(await screen.findByRole('navigation', { name: 'Sections' })).toBeTruthy();
    const me = calls.find((c) => c.path === '/admin/v1/me')!;
    expect(me.headers['Authorization']).toBeUndefined();
    expect(localStorage.getItem('bobr-key')).toBeNull();
  });

  it('signs in only through /admin/v1/me, and shows its error on the sign-in screen', async () => {
    const down: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me', reply: () => ({ status: 503, body: { error: { code: 'unavailable', message: 'The store is not reachable.' } } }),
    };
    const { calls } = renderWithApp({ routes: [down] });
    expect(await screen.findByText('The store is not reachable.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: 'Sections' })).toBeNull();
    expect(calls.map((c) => c.path)).toEqual(['/healthz', '/admin/v1/me']);
  });

  it("shows the server's own message at ?fixture=no-me", async () => {
    const { calls } = renderWithApp({ search: '?fixture=no-me' });
    expect((await screen.findByRole('alert')).textContent).toBe('The store is not reachable.');
    expect(screen.getByRole('link', { name: 'Continue with single sign-on' }).getAttribute('href')).toBe('/auth/login');
    expect(screen.queryByRole('navigation', { name: 'Sections' })).toBeNull();
    expect(calls.map((c) => c.path)).toEqual(['/healthz', '/admin/v1/me']);
  });

  it('explains a sign-in that did not finish, keeping the hash', async () => {
    renderWithApp({ search: '?fixture=signed-out&error=unauthorized', hash: '#/calls?status=error' });
    expect(await screen.findByText('Sign-in did not finish. Try again.')).toBeTruthy();
    expect(window.location.search).toBe('?fixture=signed-out');
    expect(window.location.hash).toBe('#/calls?status=error');
  });

  it('keeps a key in localStorage when asked, and fetches nothing before signing in', async () => {
    const { calls, user } = renderWithApp({ search: '?fixture=key' });
    await user.type(await screen.findByLabelText('API key'), 'bobr_kept');
    expect(calls.map((c) => c.path)).toEqual(['/healthz']);
    await user.click(screen.getByLabelText('Keep me signed in on this device'));
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(await screen.findByRole('navigation', { name: 'Sections' })).toBeTruthy();
    expect(localStorage.getItem('bobr-key')).toBe('bobr_kept');
    expect(sessionStorage.getItem('bobr-key')).toBeNull();
  });
});
