// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A toast belongs to the session it was shown in: none outlives Sign out or a 401, so no Undo of one person
// runs with the next person's credential and no object's name stays over the sign-in screen.
import type { ReactNode } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor } from '@testing-library/react';
import { api } from '../api/client';
import type { FixtureRoute } from '../fixtures/transport';
import { renderWithApp } from '../test/render';
import { toast, toastShown } from './Toast';

const ENDED: FixtureRoute = {
  method: 'GET', path: '/admin/v1/ended', reply: () => ({ status: 401, body: { error: { code: 'unauthorized', message: 'session ended' } } }),
};
const LINE = 'Revoked the key ci-deploy.';
const shown = () => [...document.querySelectorAll('.toasts .toast-m')].map((m) => m.textContent);
const signedIn = () => screen.findByRole('navigation', { name: 'Sections' });
// undoToast shows a toast that waits with Undo, as a revoke or a delete does, and answers its id and its action.
function undoToast(opens?: () => ReactNode): { id: string; run: ReturnType<typeof vi.fn> } {
  const run = vi.fn();
  let id = '';
  act(() => {
    id = toast({ message: LINE, action: { label: 'Undo', run, ...(opens ? { opens } : {}) } });
  });
  return { id, run };
}
async function signOut(user: ReturnType<typeof renderWithApp>['user']): Promise<void> {
  await user.click(await screen.findByRole('button', { name: 'Account' }));
  await user.click(screen.getByRole('menuitem', { name: 'Sign out' }));
}

describe('a toast and the end of the session', () => {
  it('goes with its Undo when the person signs out', async () => {
    const { user } = renderWithApp();
    await signedIn();
    const { id, run } = undoToast();
    expect(shown()).toEqual([LINE]);
    expect(screen.getByRole('button', { name: 'Undo' })).toBeTruthy();
    await signOut(user);
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    // Nothing of it is over the sign-in screen: not the name of the key, not the action.
    expect(shown()).toEqual([]);
    expect(screen.queryByText(LINE)).toBeNull();
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(toastShown(id)).toBe(false);
    expect(run).not.toHaveBeenCalled();
  });

  it('goes with its Undo when the session ends on a 401', async () => {
    renderWithApp({ routes: [ENDED] });
    await signedIn();
    const { id, run } = undoToast();
    expect(shown()).toEqual([LINE]);
    await act(() => api.get('/admin/v1/ended').catch(() => undefined));
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    expect(shown()).toEqual([]);
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(toastShown(id)).toBe(false);
    expect(run).not.toHaveBeenCalled();
  });

  it('closes what a toast action opened, on Sign out and on a 401', async () => {
    const opens = () => <div role="dialog" aria-label="Restore the key">Restore ci-deploy?</div>;
    const first = renderWithApp({ routes: [ENDED] });
    await signedIn();
    undoToast(opens);
    await first.user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(screen.getByRole('dialog', { name: 'Restore the key' })).toBeTruthy();
    await act(() => api.get('/admin/v1/ended').catch(() => undefined));
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: 'Restore the key' })).toBeNull();
    cleanup();

    const second = renderWithApp();
    await signedIn();
    undoToast(opens);
    await second.user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(screen.getByRole('dialog', { name: 'Restore the key' })).toBeTruthy();
    await signOut(second.user);
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: 'Restore the key' })).toBeNull();
  });

  it('shows the next person to sign in with a key none of it', async () => {
    const { user } = renderWithApp({ search: '?fixture=key' });
    await user.type(await screen.findByLabelText('API key'), 'bobr_first');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    await signedIn();
    const { id, run } = undoToast();
    await signOut(user);
    await user.type(await screen.findByLabelText('API key'), 'bobr_second');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    await signedIn();
    expect(shown()).toEqual([]);
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(toastShown(id)).toBe(false);
    expect(run).not.toHaveBeenCalled();
  });

  it('keeps no toast shown once the session has ended: a request that was on its way reports to nobody', async () => {
    renderWithApp({ routes: [ENDED] });
    await signedIn();
    await act(() => api.get('/admin/v1/ended').catch(() => undefined));
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    let id = '';
    act(() => {
      id = toast({ message: 'The key ci-deploy was not revoked: the server answered 401.', tone: 'fail', action: { label: 'Try again', run: () => undefined } });
    });
    expect(shown()).toEqual([]);
    await waitFor(() => expect(toastShown(id)).toBe(false));
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('leaves a toast alone where no session has ended: before anyone signed in', async () => {
    renderWithApp({ search: '?fixture=signed-out' });
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    const { id } = undoToast();
    expect(shown()).toEqual([LINE]);
    expect(toastShown(id)).toBe(true);
  });

  it('still shows a toast to the person signed in', async () => {
    renderWithApp();
    await signedIn();
    const { id } = undoToast();
    expect(shown()).toEqual([LINE]);
    expect(toastShown(id)).toBe(true);
  });
});
