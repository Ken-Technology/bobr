// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Everything that can spend in a project: its live API keys and the people the ledger names as
// callers, with what each spent this month and its calls in the last 7 days. A call's caller is the
// name of the key or person that made it. The API has no kind of key: a call key is an app's API
// key, any other key an agent's.
import type { APIKey, Role4Key } from '../../api/types';
import type { QueryResult } from '../analytics/analytics';

export type SpenderKind = 'key' | 'agent' | 'person';

export interface Spender {
  id: string; // the key's id, or "caller:<name>" for a person
  name: string; // the key's name or the caller
  kind?: SpenderKind; // undefined when the key list cannot be read
  role?: Role4Key; // a key's role
  key?: APIKey; // the key, for keys
  month_usd?: number; // spend this month; undefined when not known
  calls_7d?: number; // calls in the last 7 days; undefined when not known
}

const DAY = 86_400_000;
const OTHER = '_other'; // the key of the row that folds the callers past the limit
const iso = (t: number) => new Date(t).toISOString().replace(/\.\d+Z$/, 'Z');

// kindOf is a key's kind: an API key for role call, an agent for any other role.
export function kindOf(k: APIKey): SpenderKind {
  return k.role === 'call' ? 'key' : 'agent';
}

// monthStart is the first of now's month, 00:00 UTC.
export function monthStart(now: Date): string {
  return iso(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), 1));
}

// weekStart is 00:00 UTC six days before now's day, so the week is today and the six days before it.
export function weekStart(now: Date): string {
  return iso(Math.floor(now.getTime() / DAY) * DAY - 6 * DAY);
}

// byCaller reads one measure of a by-caller answer. A name with no row is 0, unless the answer folded
// callers past its limit into the others row: then it is not known. No answer, or an answer without
// the measure, knows nothing.
export function byCaller(r: QueryResult | undefined, measure: string): { of(name: string): number | undefined; folded: boolean } {
  if (!r) return { of: () => undefined, folded: false };
  const at = r.columns.filter((c) => c.kind === 'measure').findIndex((c) => c.name === measure);
  const folded = r.rows.some((row) => row.keys[0] === OTHER);
  if (at < 0) return { of: () => undefined, folded };
  const rows = new Map(r.rows.map((row) => [row.keys[0], row.values[at] ?? 0]));
  return { folded, of: (name) => rows.get(name) ?? (folded ? undefined : 0) };
}

// callers are the names the answers hold, in their order, each once: not the others row, not a call
// with no caller.
function callers(...rs: (QueryResult | undefined)[]): string[] {
  const out = new Set<string>();
  for (const r of rs) for (const row of r?.rows ?? []) if (row.keys[0] && row.keys[0] !== OTHER) out.add(row.keys[0]);
  return [...out];
}

function usageOf(month: QueryResult | undefined, week: QueryResult | undefined) {
  const cost = byCaller(month, 'cost_usd');
  const calls = byCaller(week, 'calls');
  return (name: string) => ({ month_usd: cost.of(name), calls_7d: calls.of(name) });
}

function keyRow(k: APIKey, usage?: ReturnType<typeof usageOf>): Spender {
  return { id: k.id, name: k.name, kind: kindOf(k), role: k.role, key: k, ...usage?.(k.name) };
}

// spendersOf is the live keys and the people, each with its spend this month and its calls in the last
// 7 days. A person is a caller whose name matches no key, live or revoked. Without the key list
// (someone who is not an admin), it is every caller, of no known kind.
export function spendersOf(keys: APIKey[] | undefined, month: QueryResult | undefined, week: QueryResult | undefined): Spender[] {
  const usage = usageOf(month, week);
  if (!keys) return callers(month, week).map((name) => ({ id: `caller:${name}`, name, ...usage(name) }));
  const named = new Set(keys.map((k) => k.name));
  const live = keys.filter((k) => !k.revoked_at).map((k) => keyRow(k, usage));
  const people = callers(month, week).filter((n) => !named.has(n)).map((name): Spender => ({ id: `caller:${name}`, name, kind: 'person', ...usage(name) }));
  return [...live, ...people];
}

// revokedOf is the revoked keys; with the answers, each with what it spent before it was revoked.
export function revokedOf(keys: APIKey[] | undefined, month?: QueryResult, week?: QueryResult): Spender[] {
  const usage = month || week ? usageOf(month, week) : undefined;
  return (keys ?? []).filter((k) => k.revoked_at).map((k) => keyRow(k, usage));
}
