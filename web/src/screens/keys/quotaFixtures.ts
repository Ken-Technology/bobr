// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's quotas: GET and PUT /admin/v1/quotas as the server answers them. A quota is a budget limited to
// one caller or one tenant, kept here by budget name; what each has spent comes from the demo's spend in the
// demo (ledger), and in a test of a screen from a pace invented here, so a test can set a quota its caller is
// already past. In the demo a quota the table gives a share takes its limit from that spend too (ownLimits), so
// one agent is near its quota and one over it on any day. The
// keys fixture shares its store, so a key rename moves the key's quota. A change set of quotas is undone
// through the store too, as the server reverts budgets. The Budgets screen keeps its own store and lists these
// beside its own (quotaBudgets). Only fixtures mode and tests import this file.
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { Quota, QuotaRequest } from '../../api/types';
import { callerNow } from '../../fixtures/callers';
import { registerSetKind, type SetKindStore, sets } from '../../fixtures/changeSets';
import { QUOTAS } from '../../fixtures/demo';
import type { FixtureRoute } from '../../fixtures/transport';
import type { BudgetSpec } from '../budgets/budgets';
import { operatorSpend } from '../spend/fixtures';

type Change = components['schemas']['Change'];
type ChangeSet = components['schemas']['ChangeSet'];
type Field = 'caller' | 'tenant';
export type QuotaStore = Map<string, { version: number; spec: BudgetSpec }>;

const ACTOR = 'ana@example.com'; // the signed-in person of the base fixtures
const MAX_NAMES = 1000;
const MAX_NAME = 128;

const refuse = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });

// hash8 stands in for the server's 8 hex digits of SHA-256 (FNV-1a): the demo only needs names that differ.
function hash8(s: string): string {
  let h = 0x811c9dc5;
  for (let i = 0; i < s.length; i++) h = Math.imul(h ^ s.charCodeAt(i), 0x01000193) >>> 0;
  return h.toString(16).padStart(8, '0');
}

// quotaBudgetName is the server's rule: quota.<field>.<slug>, with 8 hex digits of the name when the slug is not the name.
export function quotaBudgetName(field: Field, value: string): string {
  const slug = value.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 48).replace(/-+$/, '');
  if (!slug) return `quota.${field}.${hash8(value)}`;
  return slug === value ? `quota.${field}.${slug}` : `quota.${field}.${slug}.${hash8(value)}`;
}

// windowStart is when a quota's window began, in UTC as the server's default time zone: today, or the 1st.
const windowStart = (span: string, now: Date) => new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), span === 'day' ? now.getUTCDate() : 1));

// specOf is the budget spec of one quota, as the server writes it.
function specOf(field: Field, value: string, r: QuotaRequest): BudgetSpec {
  return {
    match: { [field]: [value] }, metric: 'usd', limit: r.limit_usd, window: r.window,
    ...(r.alert_at !== undefined ? { alert_at: [r.alert_at] } : {}),
    ...(r.at_limit === 'block' ? { hard: true } : r.at_limit === 'switch' ? { switch_to: r.switch_to } : { mode: 'observe' }),
  } as BudgetSpec;
}

// PACE is the dollars a day each caller or tenant spends in a test of a screen that shows quotas: invented, steady
// through the window, and enough that a new quota of a few hundred dollars a month is one its caller is already
// past. A renamed key keeps its pace. The demo counts its ledger instead (quotaRoutes with ledger).
const PACE: [field: Field, name: string, usd: number][] = [
  ['caller', 'checkout-web', 90], ['caller', 'support-bot', 120], ['caller', 'ana@example.com', 60], ['tenant', 'tenant-7', 30],
];
function paced(field: Field, value: string, since: Date): number {
  const pace = PACE.find(([f, name]) => f === field && (f === 'caller' ? callerNow(name) : name) === value)?.[2] ?? 0;
  return Math.round(((pace * (Date.now() - since.getTime())) / 86_400_000) * 100) / 100;
}

// quotaOf reads a stored budget as a quota, with what its caller or tenant has spent in its window so far: on the
// calls the operator paid in the demo's ledger, or at its invented pace.
function quotaOf(budget: string, spec: BudgetSpec): Quota {
  const field: Field = spec.match?.caller?.length ? 'caller' : 'tenant';
  const value = spec.match?.[field]?.[0] ?? '';
  const span = spec.window === 'day' ? 'day' : 'month';
  const since = windowStart(span, new Date());
  const spent = liveLedger ? operatorSpend(field, value, since) : paced(field, value, since);
  return {
    budget, [field]: value, limit_usd: spec.limit, window: span, alert_at: spec.alert_at?.[0] ?? 0.8,
    at_limit: spec.mode === 'observe' ? 'alert' : spec.hard ? 'block' : 'switch', ...(spec.switch_to ? { switch_to: spec.switch_to } : {}),
    spent_usd: spent, share: spent / spec.limit,
  } as Quota;
}

// SEEDS are the demo's quotas (src/fixtures/demo.ts): two keys the demo spend names, a person past a small quota,
// bobr's own eval caller and a tenant with no calls yet, a tenant, and two agents whose limit follows their spend
// in the demo.
const SEEDS = QUOTAS;

// newQuotaStore is a store of quotas, the seeds in it unless seed is false. A seed with a share takes its limit
// from the ledger, so only the demo's store (ledger) has it.
export function newQuotaStore(seed = true, ledger = false): QuotaStore {
  const store: QuotaStore = new Map();
  if (seed) for (const [f, v, r] of SEEDS) if (ledger || !r.share) store.set(quotaBudgetName(f, v), { version: 1, spec: specOf(f, v, r) });
  return store;
}

// moveQuota moves a caller's quota to its new name, as a key rename does on the server.
export function moveQuota(store: QuotaStore, from: string, to: string): void {
  const old = quotaBudgetName('caller', from);
  const q = store.get(old);
  if (!q) return;
  store.delete(old);
  store.set(quotaBudgetName('caller', to), { version: 1, spec: { ...q.spec, match: { caller: [to] } } });
}

// check is the server's QuotaRequest.Check, in its order: the first refusal, or undefined.
function check(r: QuotaRequest): string | undefined {
  const callers = r.callers ?? [];
  const tenants = r.tenants ?? [];
  const n = callers.length + tenants.length;
  if (!n) return 'name at least one caller or tenant';
  if (n > MAX_NAMES) return `at most ${MAX_NAMES} callers and tenants in one write, not ${n}`;
  // Each name in turn: empty, then not printable, then named before.
  for (const [field, names] of [['caller', callers], ['tenant', tenants]] as const) {
    const seen = new Set<string>();
    for (const v of names) {
      if (v === '') return `a ${field} name must not be empty`;
      if ([...v].length > MAX_NAME || [...v].some((ch) => ch < ' ' || ch === '\u007f' || ch === ',')) {
        return `${field} "${v}" must be at most ${MAX_NAME} printable characters with no comma`;
      }
      if (seen.has(v)) return `${field} "${v}" is named twice`;
      seen.add(v);
    }
  }
  if (!(Number.isFinite(r.limit_usd) && r.limit_usd > 0)) return 'limit_usd must be a number above 0';
  if (r.window !== 'day' && r.window !== 'month') return `window must be day or month, not "${String(r.window)}"`;
  if (r.alert_at !== undefined && !(r.alert_at > 0 && r.alert_at < 1)) return 'alert_at must be above 0 and below 1';
  if (!['block', 'switch', 'alert'].includes(r.at_limit)) return `at_limit must be block, switch or alert, not "${String(r.at_limit)}"`;
  if (r.at_limit === 'switch' && !r.switch_to) return 'switch_to is required when at_limit is switch';
  if (r.at_limit !== 'switch' && r.switch_to) return 'switch_to goes only with at_limit switch';
  return undefined;
}

// titleOf is the server's QuotaTitle: "Set quota for 3 callers", "Set quota for 1 caller and 2 tenants".
const some = (n: number, one: string) => `${n} ${one}${n === 1 ? '' : 's'}`;
const titleOf = (c: number, t: number) => `Set quota for ${[c ? some(c, 'caller') : '', t ? some(t, 'tenant') : ''].filter(Boolean).join(' and ')}`;
let nextSet = 900; // the demo's quota change sets, clear of the other fixtures' ids
let nextChange = 9500;

// live is the store the latest quota routes answer from: the demo builds one, a test one per keyFixtures.
let live: QuotaStore = new Map();
// liveLedger is whether those routes count what a quota has spent from the demo's ledger.
let liveLedger = false;
// unset is whether the demo's limits that follow its spend are still to be set.
let unset = false;

// ownLimits sets, once, the limit of each quota the table gives a share: the limit its caller's spend so far in
// the demo's ledger is that share of, to two digits as a person would write it. So pr-reviewer is past its alert
// line and ide-assist over its limit on any day of the month, not only late in it. It waits for the first read,
// when every fixture has put its calls in the ledger. A caller that has spent nothing keeps the limit written in
// the table.
function ownLimits(): void {
  if (!unset) return;
  unset = false;
  for (const [field, value, r] of SEEDS) {
    const q = live.get(quotaBudgetName(field, value));
    if (!r.share || !q) continue;
    const limit = Number((operatorSpend(field, value, windowStart(r.window, new Date())) / r.share).toPrecision(2));
    if (limit > 0) q.spec.limit = limit;
  }
}
// budgets is the store the budget kind had before the quotas took it: the Budgets screen's.
let budgets: SetKindStore | undefined;

// A budget whose name starts with quota. is a quota's, as on the server, where no other budget may take such a name.
const isQuota = (name: string) => name.startsWith('quota.');

// QUOTA_SETS writes a change set's budgets, an undo of a set of quotas among them: a quota's through live,
// any other through the Budgets screen's store.
const QUOTA_SETS: SetKindStore = {
  get: (name) => {
    if (!isQuota(name)) return budgets?.get(name);
    ownLimits();
    const b = live.get(name);
    return b && { version: b.version, spec: JSON.parse(JSON.stringify(b.spec)) as BudgetSpec };
  },
  write: (name, spec, meta) => {
    if (!isQuota(name)) {
      if (!budgets) throw new Error(`the demo has no budget store to write budget ${name} to`);
      return budgets.write(name, spec, meta);
    }
    const before = live.get(name);
    const version = (before?.version ?? 0) + 1;
    if (spec === null) live.delete(name);
    else live.set(name, { version, spec: spec as BudgetSpec });
    return {
      id: nextChange++, project: 'demo', kind: 'budget', name, version, reason: meta.reason,
      before: (before?.spec ?? null) as unknown as Change['before'], after: spec as Change['after'], actor: ACTOR, actor_kind: 'user',
      created_at: new Date().toISOString(), ...(meta.changeSet ? { change_set: meta.changeSet } : {}), ...(meta.revertOf ? { revert_of: meta.revertOf } : {}),
    };
  },
};

// quotaShaped says whether spec keeps a quota's shape under name, as the server's core.QuotaOf reads it: one caller or
// one tenant, named as that one's quota, nothing else matched or left out, no split, USD over a day or a month, at
// most one alert point, and one action at the limit (block, switch or only alert).
export function quotaShaped(name: string, spec: BudgetSpec): boolean {
  const m = spec.match ?? {};
  const field: Field | undefined = m.caller?.length === 1 && !m.tenant?.length ? 'caller'
    : m.tenant?.length === 1 && !m.caller?.length ? 'tenant' : undefined;
  if (!field || name !== quotaBudgetName(field, m[field]![0])) return false;
  const others = [m.vendor, m.model, m.group, m.operation, m.payer, ...Object.values(spec.exclude ?? {})];
  const window = spec.window ?? 'month';
  if (others.some((v) => Array.isArray(v) && v.length) || spec.split_by?.length || Object.keys(spec.bucket_limits ?? {}).length
    || (spec.metric ?? 'usd') !== 'usd'
    || spec.starts_at || (spec.alert_at?.length ?? 0) > 1 || (window !== 'day' && window !== 'month')) return false;
  const observe = spec.mode === 'observe';
  return (Boolean(spec.hard) && !observe && !spec.switch_to) || (!spec.hard && !observe && Boolean(spec.switch_to)) || (!spec.hard && observe && !spec.switch_to);
}

// quotaBudgets is each quota the latest quota routes hold, as the budgets it is, in name order, with what it has
// spent in its window and the share of its limit: the rows the Budgets list shows beside its own.
export function quotaBudgets(): { name: string; version: number; spec: BudgetSpec; spent: number; share: number }[] {
  ownLimits();
  return [...live].sort(([a], [b]) => (a < b ? -1 : 1)).map(([name, b]) => {
    const q = quotaOf(name, b.spec);
    return { name, version: b.version, spec: b.spec, spent: q.spent_usd, share: q.share };
  });
}

// quotaRoutes answers the quota routes from store. A write puts one budget per caller and tenant named, a
// set for two or more changed, and leaves a quota already as asked; a dry run answers the same and keeps
// nothing.
export function quotaRoutes(store: QuotaStore, ledger = false): FixtureRoute[] {
  live = store;
  liveLedger = ledger;
  unset = ledger;
  const was = registerSetKind('budget', QUOTA_SETS);
  if (was && was !== QUOTA_SETS) budgets = was;
  const put = (req: ApiRequest) => {
    ownLimits();
    let r: QuotaRequest;
    try {
      r = JSON.parse(req.body ?? '') as QuotaRequest;
    } catch {
      return refuse(400, 'invalid', 'the body is not JSON');
    }
    const problem = check(r);
    if (problem) return refuse(400, 'invalid', problem);
    const dry = req.query.get('dry_run') === 'true';
    const reason = req.headers['X-Bobr-Reason'] ?? '';
    const now = new Date().toISOString();
    const named: [Field, string][] = [
      ...(r.callers ?? []).map((v): [Field, string] => ['caller', v]), ...(r.tenants ?? []).map((v): [Field, string] => ['tenant', v]),
    ];
    const plan = named.map(([f, v]) => {
      const budget = quotaBudgetName(f, v);
      return { budget, before: store.get(budget), spec: specOf(f, v, r) };
    });
    const changing = plan.filter((p) => !p.before || JSON.stringify(p.before.spec) !== JSON.stringify(p.spec));
    const id = changing.length >= 2 ? (dry ? 0 : nextSet++) : undefined;
    const set: ChangeSet | null = id === undefined ? null : {
      id, project: 'demo', title: titleOf(r.callers?.length ?? 0, r.tenants?.length ?? 0), note: reason,
      actor: ACTOR, actor_kind: 'user', size: changing.length, created_at: now,
    };
    const changes = changing.map((p): Change => ({
      id: dry ? 0 : nextChange++, project: 'demo', kind: 'budget', name: p.budget, version: (p.before?.version ?? 0) + 1,
      before: (p.before?.spec ?? null) as unknown as Change['before'], after: p.spec as unknown as Change['after'], reason,
      actor: ACTOR, actor_kind: 'user', created_at: now, ...(id ? { change_set: id } : {}),
    }));
    if (!dry) {
      for (const p of changing) store.set(p.budget, { version: (p.before?.version ?? 0) + 1, spec: p.spec });
      if (set) sets.set(set.id, { set, changes });
    }
    return { body: { change_set: set, quotas: plan.map((p) => quotaOf(p.budget, p.spec)), changes } };
  };
  return [
    {
      method: 'GET', path: '/admin/v1/quotas',
      reply: () => {
        ownLimits();
        return { body: { quotas: [...store].sort(([a], [b]) => (a < b ? -1 : 1)).map(([name, s]) => quotaOf(name, s.spec)) } };
      },
    },
    { method: 'PUT', path: '/admin/v1/quotas', reply: put },
  ];
}

// quotaFixtures is the quota routes on a store of their own, for tests without the keys fixture.
export function quotaFixtures(seed = true, ledger = false): FixtureRoute[] {
  return quotaRoutes(newQuotaStore(seed, ledger), ledger);
}
