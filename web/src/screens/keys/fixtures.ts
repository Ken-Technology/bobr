// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented API keys for `pnpm demo` and the tests: one store answers the list, the create New key and
// Connect an agent send and the revoke, so a key made there is listed in the table. It also answers the bulk
// revoke, the bulk role change and the rename, as the server does; a rename moves the key's rows to its new
// name and tells the spend fixture. Each key write also writes its change row, as the server does, and the
// change list answers them for kind=key. Every other change read goes on to the observability fixture,
// which hands it to the registry's. It answers the quotas too (quotaFixtures.ts), on a store the rename
// moves a key's quota in.
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import { renameCaller, resetCallers } from '../../fixtures/callers';
import { sets } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { fixtures as observability } from '../observability/fixtures';
import { NAME } from '../registry/registry';
import { moveQuota, newQuotaStore, quotaRoutes } from './quotaFixtures';
import { OWN_CALLERS } from './spenders';

type APIKey = components['schemas']['APIKey'];
type Change = components['schemas']['Change'];
type ChangeList = components['schemas']['ChangeList'];
type ChangeSet = components['schemas']['ChangeSet'];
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
  client?: string; // the client the key was made for
}

// SEEDS are oldest first, as the server lists keys. Their names stay clear of the ones the Agents tests create.
// The first two were made over a year ago, so the list shows dates with their year. Most live keys were
// used lately, ci-deploy never. Three agents were made for a client.
const SEEDS: Seed[] = [
  { name: 'admin', role: 'admin', prefix: 'bobr_4hT9wQe', made: 420, by: 'bootstrap', used: 0.05 },
  { name: 'old-ingest', role: 'call', prefix: 'bobr_q2Lx7Vb', made: 400, by: 'admin', revoked: { days: 9, by: 'ana@example.com' } },
  { name: 'ci-deploy', role: 'change', prefix: 'bobr_Zp81mKr', made: 41, by: 'ana@example.com', client: 'codex' },
  { name: 'dashboard-reader', role: 'read', prefix: 'bobr_Rk3sYeu', made: 30, by: 'ana@example.com', used: 24 * 12 },
  { name: 'checkout-web', role: 'call', prefix: 'bobr_8bVn0cH', made: 22, by: 'ana@example.com', tenant: 'tenant-a', used: 5 },
  { name: 'triage-agent', role: 'change', prefix: 'bobr_mW5uJdN', made: 17, by: 'ana@example.com', revoked: { days: 3, by: 'bo@example.com' }, used: 24 * 3 + 2, client: 'cursor' },
  { name: 'support-bot', role: 'change', prefix: 'bobr_Tf6pAa2', made: 6, by: 'bo@example.com', grants: ['tenant_keys', 'budget-limits:support'], used: 1, client: 'claude-code' },
];

// The observability fixture's change list: it answers settings and passes the rest to the registry's.
const nextChanges = observability.find((r) => r.method === 'GET' && r.path === '/admin/v1/changes')!;

// ACTOR is who the demo's writes are made by: the signed-in person of the base fixtures.
const ACTOR = 'ana@example.com';

// fieldsOf is a key's fields as its change rows hold them. The generated type reads the free-form before
// and after as empty objects.
const fieldsOf = (k: APIKey) => ({
  name: k.name, role: k.role, ...(k.client ? { client: k.client } : {}), ...(k.tenant ? { tenant: k.tenant } : {}),
  ...(k.grants ? { grants: k.grants } : {}),
}) as unknown as Change['after'];

// KEY_CLIENT is the server's rule for a key's client (core.KeyClientPattern), and KEY_CLIENT_RULE its refusal.
const KEY_CLIENT = /^[a-z0-9][a-z0-9._-]{0,63}$/;
const KEY_CLIENT_RULE = "a key client is 1-64 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit";

// KEY_NAME_RULE is the server's refusal of a key name its create would refuse too (core.KeyNameRule).
const KEY_NAME_RULE = "a key name is 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit";
// ownCallerRule is the server's refusal of a key named as one of bobr's own callers (core.OwnCallerError).
const ownCallerRule = (name: string) =>
  `key name ${name} is kept for bobr's own calls (evals for its eval runs, catalog for its catalog probes); pick another name`;

// keyFixtures answers the key list, its create, its revoke, the bulk revoke and role change, the rename,
// the key changes and the quotas, from a store of its own. A new store forgets the spend fixture's renames
// too.
export function keyFixtures(): FixtureRoute[] {
  resetCallers();
  const keys: APIKey[] = [];
  const changes: Change[] = []; // oldest first
  const former = new Map<string, string>(); // a former key name, to the key's name now
  const quotas = newQuotaStore();
  let nextId = 1;
  let nextSet = 700; // the demo's key change sets, clear of the change-set fixture's own ids
  // keyChange is one key change row as the server writes it: its version follows the key's earlier rows.
  // record also keeps it; a dry run answers keyChange's row with id 0 and keeps nothing.
  const keyChange = (name: string, before: Change['before'], after: Change['after'], reason: string, at: string, actor = ACTOR, more: Partial<Change> = {}): Change => ({
    id: 9000 + changes.length, project: 'demo', kind: 'key', name, version: changes.filter((x) => x.name === name).length + 1,
    before, after, reason, actor, actor_kind: actor === 'bootstrap' ? 'bootstrap' : actor.includes('@') ? 'user' : 'key', created_at: at, ...more,
  });
  const record = (...args: Parameters<typeof keyChange>): Change => {
    const c = keyChange(...args);
    changes.push(c);
    return c;
  };
  const log = (key: APIKey, create: boolean, actor: string, reason: string, at: string) =>
    record(key.name, create ? null : fieldsOf(key), create ? fieldsOf(key) : null, reason, at, actor);

  // batch answers the bulk key routes as the server does: every key checked before any is written, a set
  // for two or more changes, and never a project with no admin key, on a dry run too. next answers what a
  // key becomes, undefined when it stays as it is, or the refusal.
  const batch = (req: ApiRequest, next: (k: APIKey) => APIKey | string | undefined, title: (n: number) => string) => {
    const ids = (JSON.parse(req.body ?? '{}') as { ids?: string[] }).ids ?? [];
    if (ids.length < 1 || ids.length > 1000) return error(400, 'invalid', 'ids must name 1 to 1000 keys');
    const twice = ids.find((id, i) => ids.indexOf(id) !== i);
    if (twice) return error(400, 'invalid', `key ${twice} is named twice`);
    const plan = new Map<APIKey, APIKey>();
    for (const id of ids) {
      const key = keys.find((k) => k.id === id);
      if (!key) return error(404, 'not_found', `key ${id} does not exist`);
      const after = next(key);
      if (typeof after === 'string') return error(400, 'invalid', after);
      if (after) plan.set(key, after);
    }
    const kept = keys.map((k) => plan.get(k) ?? k);
    if (!kept.some((k) => k.role === 'admin' && !k.revoked_at)) return error(409, 'conflict', 'this would leave the project with no admin key');
    const dry = req.query.get('dry_run') === 'true';
    const reason = req.headers['X-Bobr-Reason'] ?? '';
    const now = new Date().toISOString();
    const id = plan.size >= 2 ? (dry ? 0 : nextSet++) : undefined;
    const set: ChangeSet | null = id === undefined ? null
      : { id, project: 'demo', title: title(plan.size), note: reason, actor: ACTOR, actor_kind: 'user', size: plan.size, created_at: now };
    const more = id === undefined ? {} : { change_set: id };
    const out = [...plan].map(([key, after]) => {
      const args = [key.name, fieldsOf(key), after.revoked_at ? null : fieldsOf(after), reason, now, ACTOR, more] as const;
      if (dry) return { ...keyChange(...args), id: 0 };
      Object.assign(key, after);
      return record(...args);
    });
    if (set && !dry) sets.set(set.id, { set, changes: out });
    const answered = (k: APIKey) => ({ ...(dry ? (plan.get(k) ?? k) : k) });
    return { body: { change_set: set, keys: ids.map((x) => answered(keys.find((k) => k.id === x)!)), changes: out } };
  };
  for (const s of SEEDS) {
    const key: APIKey = {
      id: `key-${nextId++}`, project: 'demo', name: s.name, role: s.role, prefix: s.prefix, created_at: daysAgo(s.made),
      ...(s.used !== undefined ? { last_used_at: new Date(Date.now() - s.used * HOUR).toISOString() } : {}),
      ...(s.client ? { client: s.client } : {}), ...(s.tenant ? { tenant: s.tenant } : {}), ...(s.grants ? { grants: s.grants } : {}),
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
    ...quotaRoutes(quotas),
    { method: 'GET', path: '/admin/v1/keys', reply: () => ({ body: keys.map((k) => ({ ...k })) }) },
    {
      method: 'POST',
      path: '/admin/v1/keys',
      reply: (req) => {
        const body = JSON.parse(req.body ?? '{}') as { name?: string; role?: Role4Key; tenant?: string; client?: string };
        const name = body.name ?? '';
        // The note is optional, as on the server.
        const reason = req.headers['X-Bobr-Reason'] ?? '';
        if (!NAME.test(name)) return error(400, 'invalid', `invalid key name "${name}"`);
        if (OWN_CALLERS.includes(name)) return error(400, 'invalid', ownCallerRule(name));
        if (former.has(name)) return error(409, 'conflict', `key ${name} is a former name of key ${former.get(name)}, and its calls count there; pick another name`);
        if (!body.role || !ROLES.includes(body.role)) return error(400, 'invalid', 'role must be call, read, change or admin');
        if (body.client && !KEY_CLIENT.test(body.client)) return error(400, 'invalid', KEY_CLIENT_RULE);
        if (keys.some((k) => k.name === name)) return error(409, 'conflict', `key "${name}" already exists`);
        const key: APIKey = {
          id: `key-${nextId++}`, project: 'demo', name, role: body.role, prefix: DEMO_KEY.slice(0, 12), created_at: new Date().toISOString(),
          ...(body.client ? { client: body.client } : {}), ...(body.tenant ? { tenant: body.tenant } : {}),
        };
        keys.push(key);
        log(key, true, ACTOR, reason, key.created_at);
        const made: CreateKeyResponse = { key: DEMO_KEY, api_key: { ...key } };
        return { status: 201, body: made };
      },
    },
    {
      method: 'DELETE',
      path: /^\/admin\/v1\/keys\/([^/]+)$/,
      reply: (req, m) => {
        const id = decodeURIComponent(m![1]);
        const reason = req.headers['X-Bobr-Reason'] ?? '';
        const key = keys.find((k) => k.id === id);
        if (!key) return error(404, 'not_found', `key ${id} does not exist`);
        if (key.revoked_at) return { body: { ...key } };
        if (key.role === 'admin' && keys.filter((k) => k.role === 'admin' && !k.revoked_at).length === 1) {
          return error(409, 'conflict', "this is the project's last admin key");
        }
        key.revoked_at = new Date().toISOString();
        log(key, false, ACTOR, reason, key.revoked_at);
        return { body: { ...key } };
      },
    },
    {
      method: 'POST', path: '/admin/v1/keys/revoke',
      reply: (req) => batch(req, (k) => (k.revoked_at ? undefined : { ...k, revoked_at: new Date().toISOString() }), (n) => `Revoke ${n} keys`),
    },
    {
      method: 'POST', path: '/admin/v1/keys/update',
      reply: (req) => {
        const role = String((JSON.parse(req.body ?? '{}') as { role?: unknown }).role ?? '');
        if (!ROLES.includes(role as Role4Key)) return error(400, 'invalid', `role must be call, read, change or admin, not "${role}"`);
        return batch(req, (k) => {
          if (k.revoked_at) return `key ${k.name} is revoked; a revoked key keeps its role`;
          if (k.role === role) return undefined;
          if ((k.tenant || k.grants?.length) && role !== 'call' && role !== 'change') return `key ${k.name}: tenant and grants are allowed only on call and change keys`;
          return { ...k, role: role as Role4Key };
        }, (n) => `Set the role of ${n} keys to ${role}`);
      },
    },
    {
      method: 'POST', path: /^\/admin\/v1\/keys\/([^/]+)\/rename$/,
      reply: (req, m) => {
        // The server's checks, in its order (internal/store/key_rename.go). A key may take back a former name
        // of its own, but not another key's.
        const id = decodeURIComponent(m![1]);
        const to = String((JSON.parse(req.body ?? '{}') as { to?: unknown }).to ?? '');
        if (!NAME.test(to)) return error(400, 'invalid', KEY_NAME_RULE);
        if (OWN_CALLERS.includes(to)) return error(400, 'invalid', ownCallerRule(to));
        const key = keys.find((k) => k.id === id);
        if (!key) return error(404, 'not_found', `key ${id} does not exist`);
        if (key.name === to) return error(400, 'invalid', `key ${key.name} is already named ${to}`);
        if (key.revoked_at) return error(400, 'invalid', `key ${key.name} is revoked; a revoked key keeps its name`);
        const owner = former.get(to);
        if (owner !== undefined && owner !== key.name) return error(409, 'conflict', `key ${to} is a former name of key ${owner}, and its calls count there; pick another name`);
        if (keys.some((k) => k.name === to)) return error(409, 'conflict', `key ${to} already exists`);
        const from = key.name;
        const reason = req.headers['X-Bobr-Reason'] ?? '';
        const now = new Date().toISOString();
        const renamed = { ...key, name: to };
        if (req.query.get('dry_run') === 'true') {
          // The old name's rows, as they would move: the new row's version follows them.
          const version = changes.filter((x) => x.name === from).length + 1;
          const c = { ...keyChange(to, fieldsOf(key), fieldsOf(renamed), reason, now, ACTOR, { renamed_from: from, version }), id: 0 };
          return { body: { change_set: null, key: renamed, changes: [c] } };
        }
        // As the server does: the key's rows move to the new name, so its versions go on, the new name is no
        // longer a former one, and every former name now points at the new one.
        for (const c of changes) if (c.name === from) c.name = to;
        former.delete(to);
        for (const [old, cur] of former) if (cur === from) former.set(old, to);
        former.set(from, to);
        const before = fieldsOf(key);
        key.name = to;
        renameCaller(from, to);
        moveQuota(quotas, from, to);
        const c = record(to, before, fieldsOf(key), reason, now, ACTOR, { renamed_from: from });
        return { body: { change_set: null, key: { ...key }, changes: [c] } };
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
