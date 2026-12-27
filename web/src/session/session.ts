// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Who is signed in. The app first reads GET /healthz for sign_in, then asks GET /admin/v1/me:
// with the browser's cookie in oidc mode, with the stored API key in key mode. Before that answers,
// the app fetches nothing else and shows no data.
import { createContext, createElement, type ReactNode, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { api, ApiError, onUnauthorized } from '../api/client';
import type { Health, Principal, Role4Key } from '../api/types';
import { forgetBack } from '../shell/back';
import { forgetRecent } from '../shell/recent';
import { forgetFolds } from '../ui/folds';
import { forgetKey, storedKey, storeKey } from './key';

export { storedKey } from './key';

export type SignInMode = 'oidc' | 'key';
export interface Session {
  status: 'loading' | 'signed-out' | 'signed-in';
  mode: SignInMode;
  principal?: Principal; // when signed in
  message?: string; // what the sign-in screen says
}
type SessionContext = Session & { signInWithKey(key: string, keep: boolean): Promise<void>; signOut(): Promise<void> };

const KEY_REFUSED = 'That key was not accepted.';
const SIGN_IN_ERRORS: Record<string, string> = {
  forbidden: "This account cannot sign in to this bobr. Ask an admin to add you to the project's members.",
  unauthorized: 'Sign-in did not finish. Try again.',
  no_members:
    'Nobody can sign in yet: no project has members. An admin runs bobr member set <email or @domain> --role admin with an admin key, then you sign in again.',
};
const RANK: Record<Role4Key, number> = { call: 0, read: 1, change: 2, admin: 3 };

// can reports whether the signed-in principal's role is needed or higher.
export function can(s: Session, needed: Role4Key): boolean {
  return s.principal !== undefined && RANK[s.principal.role] >= RANK[needed];
}

// signInError reads ?error= that /auth/callback sends the browser back with.
function signInError(): string | undefined {
  const e = new URLSearchParams(location.search).get('error');
  return e ? (Object.hasOwn(SIGN_IN_ERRORS, e) ? SIGN_IN_ERRORS[e] : SIGN_IN_ERRORS.unauthorized) : undefined;
}

// dropSignInError removes error from the address bar, keeping the rest of the query and the hash.
function dropSignInError(): void {
  const q = new URLSearchParams(location.search);
  if (!q.has('error')) return;
  q.delete('error');
  const s = q.toString();
  history.replaceState(history.state, '', location.pathname + (s ? `?${s}` : '') + location.hash);
}

function messageOf(e: unknown): string {
  return e instanceof ApiError ? e.message : 'bobr did not answer. Reload the page to try again.';
}

// whoami asks who the caller is.
function whoami(): Promise<Principal> {
  return api.get<Principal>('/admin/v1/me');
}

const Context = createContext<SessionContext | null>(null);

export function SessionProvider(props: { children: ReactNode }) {
  // Read before the first effect removes it from the address bar.
  const [error] = useState(signInError);
  const [s, setS] = useState<Session>({ status: 'loading', mode: 'oidc' });

  useEffect(() => {
    let live = true;
    dropSignInError();
    (async () => {
      let mode: SignInMode;
      try {
        mode = (await api.get<Health>('/healthz')).sign_in === 'key' ? 'key' : 'oidc';
      } catch (e) {
        if (live) setS({ status: 'signed-out', mode: 'oidc', message: messageOf(e) });
        return;
      }
      // In oidc mode the cookie signs in. A key kept from key mode would go on every request, be
      // checked as a key and never fall back to the cookie, so it is removed.
      if (mode === 'oidc') forgetKey();
      if (mode === 'key' && !storedKey()) {
        if (live) setS({ status: 'signed-out', mode });
        return;
      }
      try {
        const principal = await whoami();
        if (live) setS({ status: 'signed-in', mode, principal });
      } catch (e) {
        if (!live) return;
        const refused = e instanceof ApiError && e.status === 401;
        if (mode === 'key' && refused) forgetKey();
        const message = mode === 'oidc' ? (refused ? error : messageOf(e)) : refused ? KEY_REFUSED : messageOf(e);
        setS({ status: 'signed-out', mode, message });
      }
    })();
    return () => {
      live = false;
    };
  }, [error]);

  // Any 401 after signing in returns to the sign-in screen. The pages the person viewed stay in this browser,
  // as they do when the session had ended before the page loaded (the 401 above): each list is kept under its
  // project and person (shell/recent), so whoever signs back in finds their own and nobody reads another's.
  // Only signing out forgets them.
  useEffect(
    () =>
      onUnauthorized(() => {
        setS((prev) => {
          if (prev.status !== 'signed-in') return prev;
          if (prev.mode === 'key') forgetKey();
          return {
            status: 'signed-out',
            mode: prev.mode,
            message: prev.mode === 'key' ? KEY_REFUSED : 'You were signed out. Sign in again.',
          };
        });
      }),
    [],
  );

  const signInWithKey = useCallback(async (key: string, keep: boolean) => {
    const k = key.trim();
    if (!k) {
      setS({ status: 'signed-out', mode: 'key', message: 'Paste an API key.' });
      return;
    }
    // A key is printable ASCII. fetch refuses a header with anything else, which would read as
    // bobr not answering.
    if (!/^[\x21-\x7e]+$/.test(k)) {
      setS({ status: 'signed-out', mode: 'key', message: KEY_REFUSED });
      return;
    }
    storeKey(k, keep);
    try {
      const principal = await whoami();
      setS({ status: 'signed-in', mode: 'key', principal });
    } catch (e) {
      forgetKey();
      let message = messageOf(e);
      if (e instanceof ApiError && e.status === 401) message = KEY_REFUSED;
      if (e instanceof ApiError && e.status === 403) message = 'That key cannot read this bobr. Use a key with the read role or higher.';
      setS({ status: 'signed-out', mode: 'key', message });
    }
  }, []);

  const signOut = useCallback(async () => {
    const mode = s.mode;
    // In either mode: a key kept from key mode must not outlive signing out.
    forgetKey();
    // Nor the pages this person viewed in this project on this browser: signing out is how a person clears their
    // own, and an ended session (a 401) is not. The lists of other people on the browser stay theirs. The same
    // goes for the groups this person folded in a list (ui/folds.ts).
    if (s.principal) {
      forgetRecent(s.principal.project, s.principal.name);
      forgetFolds(s.principal.project, s.principal.name);
    }
    // Nor the page "Back to app" opens (shell/back.ts): it is the tab's, and the tab stays open for the next person.
    forgetBack();
    if (mode === 'oidc') {
      // POST /auth/logout ends the session's cookie; if it fails, the app signs out all the same.
      await api.send('POST', '/auth/logout').catch(() => undefined);
    }
    setS({ status: 'signed-out', mode });
  }, [s.mode, s.principal]);

  const value = useMemo(() => ({ ...s, signInWithKey, signOut }), [s, signInWithKey, signOut]);
  return createElement(Context.Provider, { value }, props.children);
}

export function useSession(): SessionContext {
  const s = useContext(Context);
  if (!s) throw new Error('useSession needs a SessionProvider');
  return s;
}

// useOptionalSession is the session, or null outside a SessionProvider: for a part that also renders alone, such as a
// drawer in its own test.
export function useOptionalSession(): SessionContext | null {
  return useContext(Context);
}
