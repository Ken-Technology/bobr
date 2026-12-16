// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The secrets the demo's objects name, for `pnpm demo` only: GET /admin/v1/secrets lists them (each name and when it
// was stored, never a value), and PUT /admin/v1/secrets/{name} stores one, so a key field and Store a new one work.
// The demo keeps the name and drops the value. Tests answer these routes themselves.
import type { FixtureRoute } from './transport';

const SEEDED = '2026-11-02T08:00:00Z';

// stored is each secret's name and when it was stored: the demo vendors' keys (vendor fake-x reads fake-x-key) and
// the secrets the demo's trace exporter and alert channels name.
const stored = new Map<string, string>(
  ['fake-a-key', 'fake-b-key', 'fake-c-key', 'hook-secret', 'slack-url', 'tempo-headers'].map((n) => [n, SEEDED]),
);

const invalid = (message: string) => ({ status: 400, body: { error: { code: 'invalid', message } } });

export function secretFixtures(): FixtureRoute[] {
  return [
    {
      method: 'GET',
      path: '/admin/v1/secrets',
      reply: () => ({
        body: { secrets: [...stored].sort(([a], [b]) => (a < b ? -1 : 1)).map(([name, updated_at]) => ({ name, updated_at })) },
      }),
    },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/secrets\/([^/]+)$/,
      reply: (req, m) => {
        const name = decodeURIComponent(m![1]);
        const body = JSON.parse(req.body ?? '{}') as { value?: string };
        if (!body.value) return invalid('value is required');
        if (req.query.get('dry_run') !== 'true') stored.set(name, new Date().toISOString());
        const vendor = /^fake-([a-z])-key$/.exec(name);
        return { body: { vendors: vendor ? [`fake-${vendor[1]}`] : [] } };
      },
    },
  ];
}
