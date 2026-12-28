// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Everything that can spend in a project: its live API keys, the people the ledger names as callers,
// bobr's own callers and every caller with a quota, with what each spent this month and its calls in the
// last 7 days, from spend by caller (GET /admin/v1/spend?by=caller). A call's caller is the name of the
// key or person that made it. The API has no kind of key: a key made for a client, and any key whose role
// is not call, is an agent's; any other call key is an app's API key.
import type { APIKey, Role4Key, SpendReport } from '../../api/types';
import type { KeysTab } from './Keys';

export type SpenderKind = 'key' | 'agent' | 'person' | 'bobr';

// OWN_CALLERS are the callers bobr's own work calls as (core.OwnCallers): its eval runs and its catalog
// probes. The server keeps both names from keys.
export const OWN_CALLERS: readonly string[] = ['evals', 'catalog'];

export interface Spender {
  id: string; // the key's id, or "caller:<name>" for any other caller
  name: string; // the key's name or the caller
  kind?: SpenderKind; // undefined when the key list cannot be read
  role?: Role4Key; // a key's role
  key?: APIKey; // the key, for keys
  month_usd?: number; // spend this month; undefined when not known
  calls_7d?: number; // calls in the last 7 days; undefined when not known
}

const DAY = 86_400_000;
const iso = (t: number) => new Date(t).toISOString().replace(/\.\d+Z$/, 'Z');

// kindOf is a key's kind: an agent when the key was made for a client or its role is not call, else an
// API key. So an agent that only calls, on a call key, still lists as an agent.
export function kindOf(k: APIKey): SpenderKind {
  return k.client || k.role !== 'call' ? 'agent' : 'key';
}

// TAB_KINDS are the kinds of row each tab lists: Agents the agents' keys, API keys the other keys, People the
// callers that match no key, bobr's own included.
export const TAB_KINDS: Record<KeysTab, readonly SpenderKind[]> = { agents: ['agent'], keys: ['key'], people: ['person', 'bobr'] };

// tabRows is the rows a tab lists, of rows whose kind is known (the key list was read): the one rule behind a
// tab's table, its count in the header and its footer.
export function tabRows(tab: KeysTab, rows: Spender[]): Spender[] {
  const kinds = TAB_KINDS[tab];
  return rows.filter((r) => r.kind !== undefined && kinds.includes(r.kind));
}

// agentKeys is the keys the Agents tab lists: every live key of kind agent. Home's Agents table starts from it and
// lists fewer, by design: only the keys made for a client (home/steps.ts connectedAgents). A key with a role above
// call that nobody connected is a row of the Agents tab and no row of Home's table.
export function agentKeys(keys: APIKey[] | undefined): APIKey[] {
  return (keys ?? []).filter((k) => !k.revoked_at && kindOf(k) === 'agent');
}

// monthStart is the first of now's month, 00:00 UTC.
export function monthStart(now: Date): string {
  return iso(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), 1));
}

// weekStart is 00:00 UTC six days before now's day, so the week is today and the six days before it.
export function weekStart(now: Date): string {
  return iso(Math.floor(now.getTime() / DAY) * DAY - 6 * DAY);
}

// byCaller reads one measure of a by-caller spend answer. A name with no row is 0, unless the answer
// summed the callers past its limit into the others row: then it is not known. No answer knows nothing.
export function byCaller(r: SpendReport | undefined, measure: 'cost_usd' | 'calls'): { of(name: string): number | undefined; folded: boolean } {
  if (!r) return { of: () => undefined, folded: false };
  const folded = r.rows.some((row) => row.others);
  const rows = new Map(r.rows.filter((row) => !row.others).map((row) => [row.key, row[measure] ?? 0]));
  return { folded, of: (name) => rows.get(name) ?? (folded ? undefined : 0) };
}

// callers are the names the answers hold, in their order, each once: not the others row, not the calls
// with no caller.
function callers(...rs: (SpendReport | undefined)[]): string[] {
  const out = new Set<string>();
  for (const r of rs) for (const row of r?.rows ?? []) if (row.key && !row.others) out.add(row.key);
  return [...out];
}

function usageOf(month: SpendReport | undefined, week: SpendReport | undefined) {
  const cost = byCaller(month, 'cost_usd');
  const calls = byCaller(week, 'calls');
  return (name: string) => ({ month_usd: cost.of(name), calls_7d: calls.of(name) });
}

function keyRow(k: APIKey, usage?: ReturnType<typeof usageOf>): Spender {
  return { id: k.id, name: k.name, kind: kindOf(k), role: k.role, key: k, ...usage?.(k.name) };
}

// spendersOf is the live keys and the other callers, each with its spend this month and its calls in the
// last 7 days: the callers the answers name, then each caller with a quota (quotaCallers) and no row, so a
// quota shows with no calls. A caller whose name matches no key, live or revoked, is bobr's own
// (OWN_CALLERS) or a person. Without the key list (someone who is not an admin), it is every caller, of no
// known kind.
export function spendersOf(keys: APIKey[] | undefined, month: SpendReport | undefined, week: SpendReport | undefined,
  quotaCallers: string[] = []): Spender[] {
  const usage = usageOf(month, week);
  const all = [...new Set([...callers(month, week), ...quotaCallers])];
  if (!keys) return all.map((name) => ({ id: `caller:${name}`, name, ...usage(name) }));
  const named = new Set(keys.map((k) => k.name));
  const live = keys.filter((k) => !k.revoked_at).map((k) => keyRow(k, usage));
  const others = all.filter((n) => !named.has(n)).map((name): Spender => ({
    id: `caller:${name}`, name, kind: OWN_CALLERS.includes(name) ? 'bobr' : 'person', ...usage(name),
  }));
  return [...live, ...others];
}

// revokedOf is the revoked keys; with the answers, each with what it spent before it was revoked.
export function revokedOf(keys: APIKey[] | undefined, month?: SpendReport, week?: SpendReport): Spender[] {
  const usage = month || week ? usageOf(month, week) : undefined;
  return (keys ?? []).filter((k) => k.revoked_at).map((k) => keyRow(k, usage));
}
