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

// A key of the project. made and revoked are days ago; used is hours ago: for a key that makes no calls its last
// use was a read of the admin API, and a key that makes calls was last used at its newest call (the ledger says
// when; used stands in where no ledger is read, in a test of a screen).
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

// DEMO_KEYS: the first seven are oldest first, and a key's id is its place here. The first two were made over a year
// ago, so a list shows their dates with the year. ci-deploy was never used, and triage-agent called until it was
// revoked. support-bot is over two weeks old, so the week before its last 7 days has calls to compare with. The four
// after them are more agents, each from another client and ops-agent with a plain key; the two
// coding agents are older than a month, so the month before compares. The key list places each key by its date,
// as the server lists keys, oldest first. A key made for a client, or whose role is not call, is an agent's.
export const DEMO_KEYS: DemoKey[] = [
  { name: 'admin', role: 'admin', prefix: 'bobr_4hT9wQe', made: 420, by: 'bootstrap', used: 0.05 },
  { name: 'old-ingest', role: 'call', prefix: 'bobr_q2Lx7Vb', made: 400, by: 'admin', revoked: { days: 9, by: 'ana@example.com' } },
  { name: 'ci-deploy', role: 'change', prefix: 'bobr_Zp81mKr', made: 41, by: 'ana@example.com', client: 'codex' },
  { name: 'dashboard-reader', role: 'read', prefix: 'bobr_Rk3sYeu', made: 30, by: 'ana@example.com', used: 24 * 12 },
  { name: 'checkout-web', role: 'call', prefix: 'bobr_8bVn0cH', made: 22, by: 'ana@example.com', tenant: 'tenant-a', used: 5 },
  { name: 'triage-agent', role: 'change', prefix: 'bobr_mW5uJdN', made: 17, by: 'ana@example.com', revoked: { days: 3, by: 'bo@example.com' }, used: 24 * 3 + 2, client: 'cursor' },
  { name: 'support-bot', role: 'change', prefix: 'bobr_Tf6pAa2', made: 16, by: 'bo@example.com', grants: ['tenant_keys', 'budget-limits:support'], used: 1, client: 'claude-code' },
  { name: 'ops-agent', role: 'change', prefix: 'bobr_u5GtB8z', made: 38, by: 'ana@example.com', used: 0.3 },
  { name: 'shop-search', role: 'call', prefix: 'bobr_Hn4cQ0s', made: 34, by: 'ana@example.com', used: 0.1, client: 'openai-sdk' },
  { name: 'pr-reviewer', role: 'change', prefix: 'bobr_d9XkW3f', made: 64, by: 'bo@example.com', used: 0.2, client: 'codex' },
  { name: 'ide-assist', role: 'call', prefix: 'bobr_Yc7rPm1', made: 47, by: 'ana@example.com', used: 0.4, client: 'cursor' },
];

// PERSON is the person a small quota blocks: the base fixtures' person, who calls through the gateway herself,
// signed in. Two more people of the project call now and then.
export const PERSON = 'ana@example.com';
export const PEOPLE = [PERSON, 'bo@example.com', 'dee@example.com'];

// A route entry: the vendor, its name for the model, and the tier (0 is the first).
export type RouteEntry = [vendor: string, vendorModel: string, tier: number];

// An operation of the project. callers is who calls it, each with its share of the operation's calls and, for a
// coding agent, its context: how many times the operation's usual tokens its calls carry, as it sends the diff or
// the files it works on with each call. A caller calls only while its key lives. weight is the operation's share
// of the project's calls. ms is how long an answer takes. Its route is its model's in the registry
// (src/screens/registry/fixtures.ts), less what the operation rules out: support.reply needs zero retention, which
// fake-c does not offer; agents.plan sets its vendors to fake-c, then fake-a, one per tier; lead.fit sets its to
// fake-b alone.
export interface DemoOp {
  op: string;
  group: string;
  type: 'chat' | 'embedding' | 'rerank' | 'evaluation';
  model: string;
  ms: number;
  route: RouteEntry[];
  weight: number;
  callers: [name: string, share: number, context?: number][];
  sensitive?: boolean;
  stream?: boolean;
  cached?: boolean; // it uses the response cache
}

const LARGE: RouteEntry[] = [['fake-a', 'fake-a/large-1', 0], ['fake-b', 'large-1-b', 0]];
const SMALL: RouteEntry[] = [['fake-b', 'small-1-b', 0], ['fake-a', 'fake-a/small-1', 1]];
const MID: RouteEntry[] = [['fake-a', 'fake-a/mid-1', 0], ['fake-b', 'mid-1-b', 0], ['fake-c', 'c-mid-1', 1]];
// The eight operations of the registry that take calls. The first five are the ones the newest calls cycle through
// (src/screens/calls/fixtures.ts), and the first caller of each makes those. The shop's checkout sends the support
// calls and shop-search most of the searches. The two coding agents plan with their whole working context, so
// their agents.plan calls cost the most by far, and search the code they work on. The two people who plan a change
// themselves send as much, so the person's small quota blocks her within two days of a month's start.
export const DEMO_OPS: DemoOp[] = [
  { op: 'support.reply', group: 'support', type: 'chat', model: 'large-1', ms: 1500, route: LARGE, stream: true, weight: 0.18,
    callers: [['checkout-web', 1]] },
  { op: 'search.embed', group: 'search', type: 'embedding', model: 'embed-1', ms: 90, route: [['fake-a', 'fake-a/embed-1', 0]], cached: true, weight: 0.16,
    callers: [['support-bot', 0.2], ['shop-search', 0.55], ['ide-assist', 0.25]] },
  { op: 'support.classify', group: 'support', type: 'chat', model: 'small-1', ms: 380, route: SMALL,
    cached: true, weight: 0.14, callers: [['checkout-web', 0.8], ['triage-agent', 0.2]] },
  { op: 'search.rerank', group: 'search', type: 'rerank', model: 'small-2', ms: 210, route: [['fake-a', 'fake-a/small-2', 0], ['fake-b', 'small-2-b', 0]],
    weight: 0.14, callers: [['support-bot', 0.2], ['shop-search', 0.5], ['ide-assist', 0.15], ['pr-reviewer', 0.15]] },
  { op: 'agents.plan', group: 'agents', type: 'chat', model: 'large-1', ms: 4800, route: [['fake-c', 'c-large-1', 0], ['fake-a', 'fake-a/large-1', 1]],
    sensitive: true, stream: true, weight: 0.16,
    callers: [['support-bot', 0.2], ['pr-reviewer', 0.4, 12], ['ide-assist', 0.3, 7], [PERSON, 0.06, 12], ['dee@example.com', 0.04, 12]] },
  { op: 'support.draft', group: 'support', type: 'chat', model: 'small-1', ms: 1100, route: SMALL, weight: 0.09,
    callers: [['support-bot', 0.7], ['triage-agent', 0.25], ['bo@example.com', 0.05]] },
  { op: 'billing.note', group: 'support', type: 'chat', model: 'mid-1', ms: 900, route: MID, weight: 0.07, callers: [['ops-agent', 1]] },
  { op: 'lead.fit', group: 'support', type: 'evaluation', model: 'small-1', ms: 520, route: [['fake-b', 'small-1-b', 0]], weight: 0.06,
    callers: [['ops-agent', 1]] },
];

// opNamed is an operation of the table by its name.
export const opNamed = (name: string): DemoOp => DEMO_OPS.find((o) => o.op === name)!;

// callerOf is the caller of an operation's calls when one caller makes them all, or makes most of them: the first
// the table names.
export const callerOf = (o: DemoOp): string => o.callers[0][0];

// contextOf is how many times the operation's usual tokens a caller's calls of it carry: 1 for any but a coding
// agent.
export const contextOf = (o: DemoOp, caller: string): number => o.callers.find(([name]) => name === caller)?.[2] ?? 1;

// Each model's price in the registry, in dollars per million tokens. edge-1 is a model an app calls at its vendor
// itself: the registry has no price for it, so its calls are unpriced. mid-1 has no price of its own in the
// registry: each of its route entries carries one, the two of its first tier the same and fake-c another
// (ENTRY_PRICES, by model and vendor).
export interface Price { input: number; cache_read?: number; cache_write?: number; cache_write_long?: number; reasoning?: number; output?: number }
export const PRICES: Record<string, Price | undefined> = {
  'large-1': { input: 3, cache_write: 3.75, cache_write_long: 6, output: 15 },
  'small-1': { input: 0.2, cache_read: 0.05, output: 0.8 },
  'small-2': { input: 0.4, output: 1.6, reasoning: 2 },
  'embed-1': { input: 0.02 },
  'mid-1': { input: 0.1113, output: 0.4451, cache_read: 0.0223, cache_write: 0.139 },
};
export const ENTRY_PRICES: Record<string, Price | undefined> = {
  'mid-1@fake-c': { input: 0.2, output: 0.8, cache_read: 0.05 },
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

// QUOTAS are the demo's quotas: two keys well under theirs, the person past a small quota that blocks her, bobr's
// own eval caller with no calls, two tenants, and two agents whose quota has a share: pr-reviewer near its quota
// and ide-assist over one that only tells. A share is the part of its limit the caller has spent so far: the demo
// sets such a limit from the caller's spend when it is first read (src/screens/keys/quotaFixtures.ts), so the
// quota keeps its state on any day of the month, and the limit written here stands only where nothing was spent.
// A quota that blocks stops its caller's calls at the call that crosses it, which the ledger follows for the
// person.
export interface DemoQuota { limit_usd: number; window: 'day' | 'month'; at_limit: 'block' | 'switch' | 'alert'; switch_to?: string; share?: number }
export const QUOTAS: ['caller' | 'tenant', string, DemoQuota][] = [
  ['caller', 'checkout-web', { limit_usd: 8000, window: 'month', at_limit: 'block' }],
  ['caller', 'support-bot', { limit_usd: 3000, window: 'month', at_limit: 'switch', switch_to: 'small-1' }],
  ['caller', PERSON, { limit_usd: 5, window: 'month', at_limit: 'block' }],
  ['caller', 'evals', { limit_usd: 50, window: 'day', at_limit: 'alert' }],
  ['tenant', 'tenant-7', { limit_usd: 2000, window: 'month', at_limit: 'alert' }],
  ['tenant', 'tenant-9', { limit_usd: 500, window: 'month', at_limit: 'block' }],
  ['caller', 'pr-reviewer', { limit_usd: 2500, window: 'month', at_limit: 'block', share: 0.86 }],
  ['caller', 'ide-assist', { limit_usd: 800, window: 'month', at_limit: 'alert', share: 1.12 }],
];

// blockLimit is the dollars a month after which a caller's calls stop: its quota, when that blocks. undefined for
// a caller no quota blocks, and for one whose limit follows its spend (a share), which it never reaches.
export function blockLimit(caller: string): number | undefined {
  const q = QUOTAS.find(([field, name, r]) => field === 'caller' && name === caller && r.at_limit === 'block' && r.window === 'month' && !r.share);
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
