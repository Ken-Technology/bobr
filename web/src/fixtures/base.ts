// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The base fixtures: sign-in. ?fixture= in the page's query picks a state:
// signed-out (the server answers 401) and key (key sign-in; a key starting "bobr_" is accepted).
// The default is signed in through single sign-on.
import type { Health, Principal } from '../api/types';
import type { ApiRequest } from '../api/client';
import type { FixtureRoute } from './transport';

const unauthorized = { status: 401, body: { error: { code: 'unauthorized', message: 'not signed in' } } };

function state(): string {
  return new URLSearchParams(location.search).get('fixture') ?? '';
}

function signedIn(req: ApiRequest): boolean {
  switch (state()) {
    case 'signed-out':
      return false;
    case 'key':
      return (req.headers['Authorization'] ?? '').startsWith('Bearer bobr_');
    default:
      return true;
  }
}

export function baseFixtures(): FixtureRoute[] {
  return [
    {
      method: 'GET',
      path: '/healthz',
      reply: () => ({ body: { ok: true, sign_in: state() === 'key' ? 'key' : 'oidc' } satisfies Health }),
    },
    {
      method: 'GET',
      path: '/admin/v1/me',
      reply: (req) => {
        if (!signedIn(req)) return unauthorized;
        const me: Principal = state() === 'key'
          ? { project: 'demo', name: 'admin', kind: 'key', role: 'admin' }
          : { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' };
        return { body: me };
      },
    },
    { method: 'POST', path: '/auth/logout', reply: () => ({ status: 204 }) },
  ];
}
