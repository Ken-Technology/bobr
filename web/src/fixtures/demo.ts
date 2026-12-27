// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's one project, as a table: who calls what. Its keys and people, the operations each of them calls with
// the share of that operation's calls it makes, each operation's model and the vendors its route tries, the price
// of each model, the tenants and the keys they pay with, and the quotas. The ledger (./ledger.ts) makes the
// project's calls from this table, and every screen's fixture reads the ledger or the table, so a caller, an
// operation or a number shown on two pages is the same one. Every name here is invented. Only fixtures mode and
// tests import this file.
import type { components } from '../api/schema';

type Role4Key = components['schemas']['Role4Key'];

// A key of the project. made and revoked are days ago; used is hours ago, for a key that makes no calls: its last
// use was a read of the admin API. A key that makes calls was last used at its newest call (the ledger says when).
export interface DemoKey {
  name: string;
  role: Role4Key;
  prefix: string;
  made: number;
  used?: number;
  by: string;
  revoked?: { days: number; by: string };
  tenant?: string;
  grants?: string[];
  client?: string; // the client the key was made for: such a key is an agent's
}

// DEMO_KEYS are oldest first, as the server lists keys. The first two were made over a year ago, so a list shows
// their dates with the year. ci-deploy was never used. Three were made for a client: they are the agents.
export const DEMO_KEYS: DemoKey[] = [
  { name: 'admin', role: 'admin', prefix: 'bobr_4hT9wQe', made: 420, by: 'bootstrap', used: 0.05 },
  { name: 'old-ingest', role: 'call', prefix: 'bobr_q2Lx7Vb', made: 400, by: 'admin', revoked: { days: 9, by: 'ana@example.com' } },
  { name: 'ci-deploy', role: 'change', prefix: 'bobr_Zp81mKr', made: 41, by: 'ana@example.com', client: 'codex' },
  { name: 'dashboard-reader', role: 'read', prefix: 'bobr_Rk3sYeu', made: 30, by: 'ana@example.com', used: 24 * 12 },
  { name: 'checkout-web', role: 'call', prefix: 'bobr_8bVn0cH', made: 22, by: 'ana@example.com', tenant: 'tenant-a', used: 5 },
  { name: 'triage-agent', role: 'change', prefix: 'bobr_mW5uJdN', made: 17, by: 'ana@example.com', revoked: { days: 3, by: 'bo@example.com' }, used: 24 * 3 + 2, client: 'cursor' },
  { name: 'support-bot', role: 'change', prefix: 'bobr_Tf6pAa2', made: 6, by: 'bo@example.com', grants: ['tenant_keys', 'budget-limits:support'], used: 1, client: 'claude-code' },
];

// PERSON is the one person who calls through the gateway herself, signed in: the base fixtures' person.
export const PERSON = 'ana@example.com';

// A route entry: the vendor, its name for the model, and the tier (0 is the first).
export type RouteEntry = [vendor: string, vendorModel: string, tier: number];

// An operation of the project. callers is who calls it, each with its share of the operation's calls; a caller
// calls only while its key lives. weight is the operation's share of the project's calls. ms is how long an
// answer takes. Its route is its model's in the registry (src/screens/registry/fixtures.ts), less what the
// operation rules out: support.reply needs zero retention, which fake-c does not offer; agents.plan sets its
// vendors to fake-c, then fake-a, one per tier.
export interface DemoOp {
  op: string;
  group: string;
  type: 'chat' | 'embedding' | 'rerank';
  model: string;
  ms: number;
  route: RouteEntry[];
  weight: number;
  callers: [name: string, share: number][];
  sensitive?: boolean;
  stream?: boolean;
  cached?: boolean; // it uses the response cache
}

const LARGE: RouteEntry[] = [['fake-a', 'fake-a/large-1', 0], ['fake-b', 'large-1-b', 0]];
export const DEMO_OPS: DemoOp[] = [
  { op: 'support.reply', group: 'support', type: 'chat', model: 'large-1', ms: 1500, route: LARGE, stream: true, weight: 0.34,
    callers: [['checkout-web', 1]] },
  { op: 'search.embed', group: 'search', type: 'embedding', model: 'embed-1', ms: 90, route: [['fake-a', 'fake-a/embed-1', 0]], cached: true, weight: 0.14,
    callers: [['support-bot', 1]] },
  { op: 'support.classify', group: 'support', type: 'chat', model: 'small-1', ms: 380, route: [['fake-b', 'small-1-b', 0], ['fake-a', 'fake-a/small-1', 1]],
    cached: true, weight: 0.17, callers: [['checkout-web', 1]] },
  { op: 'search.rerank', group: 'search', type: 'rerank', model: 'small-2', ms: 210, route: [['fake-a', 'fake-a/small-2', 0], ['fake-b', 'small-2-b', 0]],
    weight: 0.15, callers: [['support-bot', 1]] },
  { op: 'agents.plan', group: 'agents', type: 'chat', model: 'large-1', ms: 4800, route: [['fake-c', 'c-large-1', 0], ['fake-a', 'fake-a/large-1', 1]],
    sensitive: true, stream: true, weight: 0.2, callers: [['support-bot', 0.7], ['triage-agent', 0.2], [PERSON, 0.1]] },
];

// opNamed is an operation of the table by its name.
export const opNamed = (name: string): DemoOp => DEMO_OPS.find((o) => o.op === name)!;

// callerOf is the caller of an operation's calls when one caller makes them all, or makes most of them: the first
// the table names.
export const callerOf = (o: DemoOp): string => o.callers[0][0];

// Each model's price in the registry, in dollars per million tokens. edge-1 is a model an app calls at its vendor
// itself: the registry has no price for it, so its calls are unpriced.
export interface Price { input: number; cache_read?: number; cache_write?: number; cache_write_long?: number; reasoning?: number; output?: number }
export const PRICES: Record<string, Price | undefined> = {
  'large-1': { input: 3, cache_write: 3.75, cache_write_long: 6, output: 15 },
  'small-1': { input: 0.2, cache_read: 0.05, output: 0.8 },
  'small-2': { input: 0.4, output: 1.6, reasoning: 2 },
  'embed-1': { input: 0.02 },
};

// TENANTS is each tenant's share of support.reply's calls, the one operation whose calls name a tenant.
export const TENANTS: [tenant: string, share: number][] = [['tenant-a', 0.6], ['tenant-b', 0.25], ['tenant-7', 0.15]];

// TENANT_KEYS are the tenants' own vendor keys, which the tenants screen lists: days is how long ago each was
// stored, id the key a call it paid names, share the part of the tenant's calls on that vendor the key pays from
// the UTC day after it was stored (tenant-a's key only stands in when the operator's is refused).
export const TENANT_KEYS = [
  { tenant: 'tenant-a', vendor: 'fake-a', days: 9, id: 'tk_demo00000000000000000000000', share: 0.2 },
  { tenant: 'tenant-b', vendor: 'fake-a', days: 3, id: 'tk_demo00000000000000000000001', share: 0.4 },
];

// QUOTAS are the demo's quotas: two keys, the person past a small quota that blocks her, bobr's own eval caller
// with no calls, and two tenants. A quota that blocks stops its caller's calls at the call that crosses it, which
// the ledger follows for the person.
export const QUOTAS: ['caller' | 'tenant', string, { limit_usd: number; window: 'day' | 'month'; at_limit: 'block' | 'switch' | 'alert'; switch_to?: string }][] = [
  ['caller', 'checkout-web', { limit_usd: 8000, window: 'month', at_limit: 'block' }],
  ['caller', 'support-bot', { limit_usd: 3000, window: 'month', at_limit: 'switch', switch_to: 'small-1' }],
  ['caller', PERSON, { limit_usd: 5, window: 'month', at_limit: 'block' }],
  ['caller', 'evals', { limit_usd: 50, window: 'day', at_limit: 'alert' }],
  ['tenant', 'tenant-7', { limit_usd: 2000, window: 'month', at_limit: 'alert' }],
  ['tenant', 'tenant-9', { limit_usd: 500, window: 'month', at_limit: 'block' }],
];

// blockLimit is the dollars a month after which a caller's calls stop: its quota, when that blocks. undefined for
// a caller no quota blocks.
export function blockLimit(caller: string): number | undefined {
  const q = QUOTAS.find(([field, name, r]) => field === 'caller' && name === caller && r.at_limit === 'block' && r.window === 'month');
  return q?.[2].limit_usd;
}

const DAY = 86_400_000;

// livesFrom and livesUntil are when a caller's calls start and stop, at now: a key calls from the UTC day after it
// was made until the UTC day it was revoked on, so its first call is after its Created and its last before its
// revoke. A person, and a caller that is no key of the table, calls at any time.
export function livesFrom(caller: string, now: number): number {
  const k = DEMO_KEYS.find((x) => x.name === caller);
  return k ? (Math.floor((now - k.made * DAY) / DAY) + 1) * DAY : -Infinity;
}
export function livesUntil(caller: string, now: number): number {
  const k = DEMO_KEYS.find((x) => x.name === caller);
  return k?.revoked ? Math.floor((now - k.revoked.days * DAY) / DAY) * DAY : Infinity;
}
