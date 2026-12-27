// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, screen } from '@testing-library/react';
import { renderWithApp } from '../test/render';
import type { FixtureRoute } from '../fixtures/transport';

describe('sign-in', () => {
  it('shows only the sign-in screen when the server answers 401', async () => {
    const { calls } = renderWithApp({ search: '?fixture=signed-out' });
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: 'Sections' })).toBeNull();
    expect(calls.map((c) => c.path).sort()).toEqual(['/admin/v1/me', '/healthz']);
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
