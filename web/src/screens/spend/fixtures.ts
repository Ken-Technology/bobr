// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented spend for `pnpm demo`: GET /admin/v1/spend adds up the rows of the demo's ledger
// (src/fixtures/ledger.ts), the same rows the call list lists and the analytics query sums, so every dimension
// adds up to the same totals and a number here is the number another page shows. A call counts with its last
// attempt and an error with the attempt that failed. A caller is the key or person that made the call, under the
// key's name now when the keys fixture renamed it.
import type { SpendRow } from '../../api/types';
import { callerNow } from '../../fixtures/callers';
import { TENANT_KEYS } from '../../fixtures/demo';
import { type Entry, ledgerNow, scan } from '../../fixtures/ledger';
import type { FixtureRoute } from '../../fixtures/transport';
import { usageSince } from '../registry/usage';

// TENANT_KEYS are the demo's tenant keys, which the tenants screen's fixtures list: days is how long ago
// each was stored.
export { TENANT_KEYS };

type Dim = 'group' | 'operation' | 'model' | 'vendor' | 'caller' | 'tenant' | 'payer' | 'variant';
const DIMS: Dim[] = ['group', 'operation', 'model', 'vendor', 'tenant', 'caller', 'payer', 'variant'];
const DAY = 86_400_000;

const SUMS = ['calls', 'cost_usd', 'wasted_cost_usd', 'unpriced_calls', 'input_tokens', 'cache_read_tokens', 'cache_write_tokens',
  'cache_write_long_tokens', 'reasoning_tokens', 'output_tokens', 'errors'] as const;
type Sums = Pick<SpendRow, (typeof SUMS)[number]>;

function invalid(message: string) {
  return { status: 400, body: { error: { code: 'invalid', message } } };
}

function zero(): Sums {
  return Object.fromEntries(SUMS.map((k) => [k, 0])) as unknown as Sums;
}

// valueOf is a row's value of a dimension: its caller follows a key's renames, as the server counts a renamed
// key's calls under its new name.
const valueOf = (e: Entry, f: Dim): string => (f === 'caller' ? callerNow(e.row.caller ?? '') : e.row[f] ?? '');

// count adds one row of the ledger to a sum.
function count(into: Sums, e: Entry): void {
  const r = e.row;
  const u = r.usage ?? {};
  const ok = r.status === 'ok';
  into.calls += e.last ? 1 : 0;
  into.cost_usd += r.cost_usd ?? 0;
  into.wasted_cost_usd += ok ? 0 : r.cost_usd ?? 0;
  into.unpriced_calls += e.last && ok && r.cost_source === 'none' && ((u.input_tokens ?? 0) > 0 || (u.output_tokens ?? 0) > 0) ? 1 : 0;
  into.input_tokens += u.input_tokens ?? 0;
  into.cache_read_tokens += u.cache_read_tokens ?? 0;
  into.cache_write_tokens += u.cache_write_tokens ?? 0;
  into.cache_write_long_tokens += u.cache_write_long_tokens ?? 0;
  into.reasoning_tokens += u.reasoning_tokens ?? 0;
  into.output_tokens += u.output_tokens ?? 0;
  into.errors += ok ? 0 : 1;
}

// spend answers GET /admin/v1/spend as the server does, from the UTC day since is in (since is required here) to
// until or now: one row per key, or per key and day with interval=day, ordered by day then key, and the total.
// It keeps every key, so it never sends an others row.
function spend(q: URLSearchParams, now: number) {
  const by = (q.get('by') || 'group') as Dim;
  if (!DIMS.includes(by)) return invalid('the demo answers by group, operation, model, vendor, tenant, caller, payer or variant');
  const since = Date.parse(q.get('since') ?? '');
  if (Number.isNaN(since)) return invalid('the demo needs since');
  const until = q.get('until') ? Date.parse(q.get('until')!) : now;
  if (Number.isNaN(until)) return invalid('until must be an RFC 3339 time');
  const daily = q.get('interval') === 'day';
  const filters = (['group', 'operation', 'caller', 'tenant', 'payer'] as const).filter((f) => q.get(f)).map((f) => [f, q.get(f)!] as const);

  const rows = new Map<string, SpendRow>();
  const total = zero();
  scan(Math.floor(since / DAY) * DAY, until, now, (e) => {
    if (!filters.every(([f, v]) => valueOf(e, f) === v)) return;
    const key = valueOf(e, by);
    const day = daily ? new Date(e.t).toISOString().slice(0, 10) : '';
    const id = `${day}\u0000${key}`;
    let row = rows.get(id);
    if (!row) rows.set(id, (row = { key, ...(daily && { day }), ...zero() }));
    count(row, e);
    count(total, e);
  });
  const sorted = [...rows.entries()].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)).map(([, r]) => r);
  return { body: { rows: sorted, total } };
}

// hour is when the report is read: the ledger's own clock, so every screen counts the same calls.
const hour = () => ledgerNow();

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
  scan(Math.floor(Date.parse(usageSince().iso) / DAY) * DAY, now, now, (e) => {
    if (e.row.model === model && (!vendor || e.row.vendor === vendor)) count(sum, e);
  });
  return { calls: sum.calls, cost_usd: sum.cost_usd };
}

export const fixtures: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/spend', reply: (req) => spend(req.query, hour()) },
];
