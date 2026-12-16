// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented API keys for `pnpm demo` and the tests: one store answers the list, the create New key and
// Connect an agent send and the revoke, so a key made there is listed in the table. Each key write also writes
// its change row, as the server does, and the change list answers them for kind=key. Every other change
// read goes on to the observability fixture, which hands it to the registry's.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { fixtures as observability } from '../observability/fixtures';
import { NAME } from '../registry/registry';

type APIKey = components['schemas']['APIKey'];
type Change = components['schemas']['Change'];
type ChangeList = components['schemas']['ChangeList'];
type CreateKeyResponse = components['schemas']['CreateKeyResponse'];
type Role4Key = components['schemas']['Role4Key'];

// DEMO_KEY has the server's format, "bobr_" and 40 base62 characters, and is plainly not a real one.
export const DEMO_KEY = 'bobr_DEMOdemoDEMOdemoDEMOdemoDEMOdemoDEMOdemo';

const ROLES: Role4Key[] = ['call', 'read', 'change', 'admin'];
const HOUR = 3_600_000;
const DAY = 24 * HOUR;

function error(status: number, code: string, message: string) {
  return { status, body: { error: { code, message } } };
}

const daysAgo = (d: number) => new Date(Date.now() - d * DAY).toISOString();

interface Seed {
  name: string;
  role: Role4Key;
  prefix: string;
  made: number; // days ago
  used?: number; // hours ago; none for a key not used since the server started recording
  by: string;
  revoked?: { days: number; by: string };
  tenant?: string;
  grants?: string[];
}

// SEEDS are oldest first, as the server lists keys. Their names stay clear of the ones the Agents tests create.
// The first two were made over a year ago, so the list shows dates with their year. Most live keys were
// used lately, ci-deploy never.
const SEEDS: Seed[] = [
  { name: 'admin', role: 'admin', prefix: 'bobr_4hT9wQe', made: 420, by: 'bootstrap', used: 0.05 },
  { name: 'old-ingest', role: 'call', prefix: 'bobr_q2Lx7Vb', made: 400, by: 'admin', revoked: { days: 9, by: 'ana@example.com' } },
  { name: 'ci-deploy', role: 'change', prefix: 'bobr_Zp81mKr', made: 41, by: 'ana@example.com' },
  { name: 'dashboard-reader', role: 'read', prefix: 'bobr_Rk3sYeu', made: 30, by: 'ana@example.com', used: 24 * 12 },
  { name: 'checkout-web', role: 'call', prefix: 'bobr_8bVn0cH', made: 22, by: 'ana@example.com', tenant: 'tenant-a', used: 5 },
  { name: 'triage-agent', role: 'change', prefix: 'bobr_mW5uJdN', made: 17, by: 'ana@example.com', revoked: { days: 3, by: 'bo@example.com' }, used: 24 * 3 + 2 },
  { name: 'support-bot', role: 'change', prefix: 'bobr_Tf6pAa2', made: 6, by: 'bo@example.com', grants: ['tenant_keys', 'budget-limits:support'], used: 1 },
];

// The observability fixture's change list: it answers settings and passes the rest to the registry's.
const nextChanges = observability.find((r) => r.method === 'GET' && r.path === '/admin/v1/changes')!;

// keyFixtures answers the key list, its create and its revoke, and the key changes, from a store of its own.
export function keyFixtures(): FixtureRoute[] {
  const keys: APIKey[] = [];
  const changes: Change[] = []; // oldest first
  let nextId = 1;
  const log = (key: APIKey, create: boolean, actor: string, reason: string, at: string) => {
    // The generated type reads the free-form before and after as empty objects.
    const spec = { name: key.name, role: key.role, ...(key.tenant ? { tenant: key.tenant } : {}), ...(key.grants ? { grants: key.grants } : {}) } as unknown as Change['after'];
    changes.push({
      id: 9000 + changes.length, project: 'demo', kind: 'key', name: key.name, version: create ? 1 : 2,
      before: create ? null : spec, after: create ? spec : null, reason, actor,
      actor_kind: actor === 'bootstrap' ? 'bootstrap' : actor.includes('@') ? 'user' : 'key', created_at: at,
    });
  };
  for (const s of SEEDS) {
    const key: APIKey = {
      id: `key-${nextId++}`, project: 'demo', name: s.name, role: s.role, prefix: s.prefix, created_at: daysAgo(s.made),
      ...(s.used !== undefined ? { last_used_at: new Date(Date.now() - s.used * HOUR).toISOString() } : {}),
      ...(s.tenant ? { tenant: s.tenant } : {}), ...(s.grants ? { grants: s.grants } : {}),
    };
    keys.push(key);
    log(key, true, s.by, 'demo', key.created_at);
  }
  // The revokes, in the order they happened.
  for (const s of SEEDS.filter((x) => x.revoked).sort((a, b) => b.revoked!.days - a.revoked!.days)) {
    const key = keys.find((k) => k.name === s.name)!;
    key.revoked_at = daysAgo(s.revoked!.days);
    log(key, false, s.revoked!.by, 'demo', key.revoked_at);
  }

  return [
    { method: 'GET', path: '/admin/v1/keys', reply: () => ({ body: keys.map((k) => ({ ...k })) }) },
    {
      method: 'POST',
      path: '/admin/v1/keys',
      reply: (req) => {
        const body = JSON.parse(req.body ?? '{}') as { name?: string; role?: Role4Key; tenant?: string };
        const name = body.name ?? '';
        // The note is optional, as on the server.
        const reason = req.headers['X-Bobr-Reason'] ?? '';
        if (!NAME.test(name)) return error(400, 'invalid', `invalid key name "${name}"`);
        if (!body.role || !ROLES.includes(body.role)) return error(400, 'invalid', 'role must be call, read, change or admin');
        if (keys.some((k) => k.name === name)) return error(409, 'conflict', `key "${name}" already exists`);
        const key: APIKey = {
          id: `key-${nextId++}`, project: 'demo', name, role: body.role, prefix: DEMO_KEY.slice(0, 12), created_at: new Date().toISOString(),
          ...(body.tenant ? { tenant: body.tenant } : {}),
        };
        keys.push(key);
        log(key, true, 'ana@example.com', reason, key.created_at);
        const made: CreateKeyResponse = { key: DEMO_KEY, api_key: { ...key } };
        return { status: 201, body: made };
      },
    },
    {
      method: 'DELETE',
      path: /^\/admin\/v1\/keys\/([^/]+)$/,
      reply: (req, m) => {
        const id = decodeURIComponent(m![1]);
        const reason = req.headers['X-Bobr-Reason'];
        if (!reason) return error(400, 'invalid', 'a key write needs X-Bobr-Reason');
        const key = keys.find((k) => k.id === id);
        if (!key) return error(404, 'not_found', `key ${id} does not exist`);
        if (key.revoked_at) return { body: { ...key } };
        if (key.role === 'admin' && keys.filter((k) => k.role === 'admin' && !k.revoked_at).length === 1) {
          return error(409, 'conflict', "this is the project's last admin key");
        }
        key.revoked_at = new Date().toISOString();
        log(key, false, 'ana@example.com', reason, key.revoked_at);
        return { body: { ...key } };
      },
    },
    {
      method: 'GET',
      path: '/admin/v1/changes',
      reply: (req, m) => {
        if (req.query.get('kind') !== 'key') return nextChanges.reply(req, m);
        const name = req.query.get('name');
        // As the server pages: newest first, and the cursor is the last id of the page before.
        const limit = Number(req.query.get('limit') ?? 50);
        const before = Number(req.query.get('cursor') ?? 0);
        const all = changes.filter((c) => !name || c.name === name).reverse();
        const page = all.filter((c) => !before || c.id < before).slice(0, limit);
        return { body: { changes: page, next_cursor: page.length === limit ? String(page.at(-1)!.id) : '' } satisfies ChangeList };
      },
    },
  ];
}

export const fixtures: FixtureRoute[] = keyFixtures();
