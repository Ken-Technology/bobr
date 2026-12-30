// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The base fixtures: sign-in, and the server's status with its default breaker. ?fixture= in the page's
// query picks a state: signed-out (the server answers 401), key (key sign-in; a key starting "bobr_"
// is accepted), no-me (single sign-on, and GET /admin/v1/me fails with the server's own message, which the
// sign-in screen shows) and empty (signed in, and every list answers no rows: ./empty). The default is
// signed in through single sign-on.
import type { Health, Principal, Status } from '../api/types';
import type { ApiRequest } from '../api/client';
import type { FixtureRoute } from './transport';

const unauthorized = { status: 401, body: { error: { code: 'unauthorized', message: 'not signed in' } } };
const unreachable = { status: 503, body: { error: { code: 'unavailable', message: 'The store is not reachable.' } } };

function state(): string {
  return new URLSearchParams(location.search).get('fixture') ?? '';
}

function signedIn(req: ApiRequest): boolean {
  switch (state()) {
    case 'signed-out':
    case 'no-me':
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
        if (state() === 'no-me') return unreachable;
        if (!signedIn(req)) return unauthorized;
        const me: Principal = state() === 'key'
          ? { project: 'demo', name: 'admin', kind: 'key', role: 'admin' }
          : { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' };
        return { body: me };
      },
    },
    {
      // The server's defaults (internal/gate), which a route's drawing says under its tiers.
      method: 'GET',
      path: '/admin/v1/status',
      reply: (req) => (signedIn(req) ? { body: {
        ready: true, version: 'demo', project: 'demo', last_change_id: 1, skipped_objects: [],
        breaker: { failures: 5, cool_down_ms: 30_000, vendor_cool_down_ms: 300_000, max_open_ms: 3_600_000, slow_timeout_ms: 5_000 },
      } satisfies Status } : unauthorized),
    },
    { method: 'POST', path: '/auth/logout', reply: () => ({ status: 204 }) },
  ];
}
