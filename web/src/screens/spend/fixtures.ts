// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented spend for `pnpm demo`. Every row comes from five operations, so the dimensions add up to the
// same totals. An operation's calls are split among the tenants the tenants and calls screens show, and
// the calls that name no tenant; a tenant's calls on its key's vendor are paid by that key from the UTC day
// after it was stored. Each operation's calls come from one caller, the key or person the keys and
// analytics fixtures name for its group, under the key's name now when the keys fixture renamed it.
// support.reply runs a variant b on a third of its spend. The numbers are deterministic: the same day gives
// the same rows.
import type { SpendRow } from '../../api/types';
import { callerNow } from '../../fixtures/callers';
import type { FixtureRoute } from '../../fixtures/transport';
import { usageSince } from '../registry/usage';

// TENANT_KEYS are the demo's tenant keys, which the tenants screen's fixtures list: days is how long ago
// each was stored.
export const TENANT_KEYS = [
  { tenant: 'tenant-a', vendor: 'fake-a', days: 9 },
  { tenant: 'tenant-b', vendor: 'fake-a', days: 3 },
];

// tenants is each tenant's share of the operation's calls; the rest name no tenant.
const OPS = [
  { operation: 'support.reply', group: 'support', model: 'large-1', vendor: 'fake-a', caller: 'checkout-web', b: 1 / 3, base: 310,
    tenants: { 'tenant-a': 0.45, 'tenant-b': 0.1, 'tenant-7': 0.15 } },
  { operation: 'support.classify', group: 'support', model: 'small-1', vendor: 'fake-b', caller: 'checkout-web', b: 0, base: 64,
    tenants: { 'tenant-7': 0.25 } },
  { operation: 'search.embed', group: 'search', model: 'embed-1', vendor: 'fake-a', caller: 'ana@example.com', b: 0, base: 41, tenants: {} },
  { operation: 'search.rerank', group: 'search', model: 'small-2', vendor: 'fake-b', caller: 'ana@example.com', b: 0, base: 92,
    tenants: { 'tenant-a': 0.4 } },
  { operation: 'agents.plan', group: 'agents', model: 'large-1', vendor: 'fake-c', caller: 'support-bot', b: 0, base: 175, tenants: {} },
];
type OpDim = 'group' | 'operation' | 'model' | 'vendor' | 'caller';
type Dim = OpDim | 'tenant' | 'payer' | 'variant';
// opValue is an operation's value of f: its caller follows a key's renames, as the server counts a renamed
// key's calls under its new name.
const opValue = (op: (typeof OPS)[number], f: OpDim) => (f === 'caller' ? callerNow(op.caller) : op[f]);
const DIMS: Dim[] = ['group', 'operation', 'model', 'vendor', 'tenant', 'caller', 'payer', 'variant'];
const DAY = 86_400_000;
const HOUR = 3_600_000;

const SUMS = ['calls', 'cost_usd', 'wasted_cost_usd', 'unpriced_calls', 'input_tokens', 'cache_read_tokens', 'cache_write_tokens',
  'cache_write_long_tokens', 'reasoning_tokens', 'output_tokens', 'errors'] as const;
type Sums = Pick<SpendRow, (typeof SUMS)[number]>;
interface Part extends Sums { tenant: string; payer: string; variant: string }

function invalid(message: string) {
  return { status: 400, body: { error: { code: 'invalid', message } } };
}

function zero(): Sums {
  return Object.fromEntries(SUMS.map((k) => [k, 0])) as unknown as Sums;
}

function add(a: Sums, b: Sums): void {
  for (const k of SUMS) a[k] += b[k];
}

// rowFor is one operation's calls on the UTC day that starts at t; today's counts the part of the day gone.
function rowFor(index: number, t: number, now: number): Sums {
  const n = Math.floor(t / DAY);
  const weekday = new Date(t).getUTCDay();
  const gone = Math.min(1, (now - t) / DAY);
  const cost = OPS[index].base * (weekday === 0 || weekday === 6 ? 0.62 : 1) * (1 + 0.08 * Math.sin(n * 1.7 + index)) * gone;
  const failing = n % 9 === 0;
  return {
    calls: Math.round(cost * 12),
    cost_usd: cost,
    wasted_cost_usd: failing ? cost * 0.03 : 0,
    unpriced_calls: OPS[index].operation === 'search.embed' && n % 13 === 0 ? 3 : 0,
    input_tokens: Math.round(cost * 4000),
    cache_read_tokens: Math.round(cost * 1500),
    cache_write_tokens: Math.round(cost * 200),
    cache_write_long_tokens: Math.round(cost * 20),
    reasoning_tokens: Math.round(cost * 300),
    output_tokens: Math.round(cost * 600),
    errors: failing ? 2 : 0,
  };
}

// split cuts r into the shares (whole counts rounded down) and what is left, so the parts add up to r.
function split(r: Sums, shares: number[]): Sums[] {
  const rest = { ...r };
  const out = shares.map((s) => {
    const p = zero();
    for (const k of SUMS) {
      p[k] = k.endsWith('_usd') ? r[k] * s : Math.floor(r[k] * s);
      rest[k] -= p[k];
    }
    return p;
  });
  return [...out, rest];
}

// parts are one operation's calls on the UTC day that starts at t, split by tenant, payer and variant.
function parts(index: number, t: number, now: number): Part[] {
  const op = OPS[index];
  const tenants = Object.keys(op.tenants);
  const out: Part[] = [];
  split(rowFor(index, t, now), Object.values(op.tenants)).forEach((r, i) => {
    const tenant = tenants[i] ?? '';
    const key = TENANT_KEYS.find((k) => k.tenant === tenant && k.vendor === op.vendor);
    const payer = key && t >= (Math.floor((now - key.days * DAY) / DAY) + 1) * DAY ? 'tenant' : 'operator';
    const [b, rest] = op.b ? split(r, [op.b]) : [null, r];
    if (b) out.push({ ...b, tenant, payer, variant: 'b' });
    out.push({ ...rest, tenant, payer, variant: 'default' });
  });
  return out;
}

// spend answers GET /admin/v1/spend as the server does, from since (required here) to until or now: one row
// per key, or per key and day with interval=day, ordered by day then key, and the total. It keeps every key,
// so it never sends an others row.
function spend(q: URLSearchParams, now: number) {
  const by = (q.get('by') || 'group') as Dim;
  if (!DIMS.includes(by)) return invalid('the demo answers by group, operation, model, vendor, tenant, caller, payer or variant');
  const since = Date.parse(q.get('since') ?? '');
  if (Number.isNaN(since)) return invalid('the demo needs since');
  const until = q.get('until') ? Date.parse(q.get('until')!) : now;
  if (Number.isNaN(until)) return invalid('until must be an RFC 3339 time');
  const daily = q.get('interval') === 'day';
  const keep = (op: (typeof OPS)[number], p: Part) =>
    (['group', 'operation', 'caller'] as const).every((f) => !q.get(f) || q.get(f) === opValue(op, f))
    && ['tenant', 'payer'].every((f) => !q.get(f) || q.get(f) === p[f as 'tenant' | 'payer']);

  const rows = new Map<string, SpendRow>();
  const total = zero();
  for (let t = Math.floor(since / DAY) * DAY; t < Math.min(until, now); t += DAY) {
    const day = new Date(t).toISOString().slice(0, 10);
    OPS.forEach((op, i) => {
      for (const p of parts(i, t, now)) {
        if (!keep(op, p)) continue;
        const key = by === 'tenant' || by === 'payer' || by === 'variant' ? p[by] : opValue(op, by);
        const id = `${daily ? day : ''}\u0000${key}`;
        let row = rows.get(id);
        if (!row) rows.set(id, (row = { key, ...(daily && { day }), ...zero() }));
        add(row, p);
        add(total, p);
      }
    });
  }
  const sorted = [...rows.entries()].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)).map(([, r]) => r);
  return { body: { rows: sorted, total } };
}

// hour is now rounded down to the start of its hour: every answer in the same hour gives the same
// numbers, so two screens loaded a minute apart agree to the cent.
const hour = () => Math.floor(Date.now() / HOUR) * HOUR;

// tenantPaidCalls is the calls of tenant its own keys paid in the last 30 days.
export function tenantPaidCalls(tenant: string, now = hour()): number {
  const q = new URLSearchParams({ by: 'payer', tenant, payer: 'tenant', since: new Date(now - 30 * DAY).toISOString() });
  return (spend(q, now).body as { total: Sums }).total.calls;
}

// operatorSpend is what a caller or tenant spent since, on the calls the operator paid: what a quota on it
// counts. A renamed key's calls count under its name now.
export function operatorSpend(field: 'caller' | 'tenant', name: string, since: Date, now = hour()): number {
  const q = new URLSearchParams({ by: field, [field]: name, payer: 'operator', since: since.toISOString() });
  return (spend(q, now).body as { total: Sums }).total.cost_usd;
}

// modelUsage is the calls and cost of model (at vendor, when given) over the days a model page reads, from
// usageSince to now, as the spend route sums them: what an inbox item's impact says.
export function modelUsage(model: string, vendor?: string, now = hour()): { calls: number; cost_usd: number } {
  const sum = zero();
  for (let t = Date.parse(usageSince().iso); t < now; t += DAY) {
    OPS.forEach((op, i) => {
      if (op.model !== model || (vendor && op.vendor !== vendor)) return;
      for (const p of parts(i, t, now)) add(sum, p);
    });
  }
  return { calls: sum.calls, cost_usd: sum.cost_usd };
}

export const fixtures: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/spend', reply: (req) => spend(req.query, hour()) },
];
