// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The tenants screens' types, pure functions and data hooks. A tenant is the name a call gives in
// X-Bobr-Tenant; it has no object of its own, so the list gathers tenants from spend, tenant keys
// and stored picks.
import { useCallback, useEffect, useState } from 'react';
import { api, ApiError, type Query, type WriteOptions } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject, OverrideSpec, Quota, SpendRow } from '../../api/types';
import { howMany } from '../../lib/changeSets';
import { statusOf, type StatusTone } from '../../ui/status';

type S = components['schemas'];
export type TenantKey = S['TenantKey'];
export type Pick = S['Pick'];
export type KeyHealth = S['KeyHealth'];
export type TenantKeyItem = S['TenantKeyItem'];
export type TenantKeyList = S['TenantKeyList'];
export type Resolved = S['Resolved'];

export interface TenantRow {
  tenant: string;
  costUSD?: number; // undefined when spend could not be read
  tenantUSD?: number; // paid by the tenant's own keys
  operatorUSD?: number; // costUSD - tenantUSD
  calls?: number;
  keys: number;
  failingKeys: number;
  picks: number;
  stalePicks: number;
  privacy: boolean; // an override for this tenant sets settings.privacy
}

export const DAY = 86_400_000;

// since30 is the UTC time 30 days before now, in whole seconds: "2026-10-25T12:00:00Z".
export function since30(now = new Date()): string {
  const t = Math.floor((now.getTime() - 30 * DAY) / 1000) * 1000;
  return new Date(t).toISOString().replace(/\.\d+Z$/, 'Z');
}

// isNotBuilt reports a stub's answer: 404 not_found whose message ends with "is not built yet".
export function isNotBuilt(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && e.code === 'not_found' && e.message.endsWith('is not built yet');
}

// failing: the key has health, a last error, and no successful call after it.
export function failing(k: TenantKeyItem): boolean {
  const h = k.health;
  if (!h?.last_error_at) return false;
  return !h.last_ok_at || Date.parse(h.last_ok_at) < Date.parse(h.last_error_at);
}

// pickId is one pick's identity: operation, group, tenant and entity joined by "\u0000".
export function pickId(p: Pick): string {
  return [p.operation ?? '', p.group ?? '', p.tenant ?? '', p.entity ?? ''].join('\u0000');
}

// scopeText is "operation support.reply", "group support", with ", entity e9" when the pick has one.
export function scopeText(p: Pick): string {
  const scope = p.operation ? `operation ${p.operation}` : `group ${p.group ?? ''}`;
  return p.entity ? `${scope}, entity ${p.entity}` : scope;
}

// staleFrom answers whether p is stale from its resolve answer: undefined when the answer did not
// reach this pick (picked is not p.model), else model_name !== p.model.
export function staleFrom(p: Pick, r: { model_name: string; picked?: string }): boolean | undefined {
  if (r.picked !== p.model) return undefined;
  return r.model_name !== p.model;
}

// overrideSpec is an override object's spec.
export function overrideSpec(o: ApiObject): OverrideSpec {
  return (o.spec ?? {}) as unknown as OverrideSpec;
}

// overridesFor is the overrides whose spec.tenant is tenant, by name.
export function overridesFor(tenant: string, overrides: ApiObject[]): ApiObject[] {
  return overrides
    .filter((o) => !o.deleted && overrideSpec(o).tenant === tenant)
    .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}

// byKey is the rows of a spend read by tenant, without the no-tenant row and the others row.
function byKey(rows: SpendRow[]): Map<string, SpendRow> {
  return new Map(rows.filter((r) => r.key && !r.others).map((r) => [r.key, r]));
}

// summarize builds the list's rows: every non-empty tenant key of spend (never the others row),
// plus every tenant that has a key, a pick or a quota. tenantPaid is the same spend read with payer=tenant.
// spend and tenantPaid are undefined when they could not be read: the money fields stay undefined.
// A tenant with no spend row in a spend that was read gets 0.
// stale maps pickId to true, false or undefined (not checked). Sorted by costUSD, highest first,
// then by tenant.
export function summarize(input: {
  spend?: SpendRow[];
  tenantPaid?: SpendRow[];
  keys: TenantKeyItem[];
  picks: Pick[];
  overrides: ApiObject[];
  stale: Map<string, boolean | undefined>;
  quotaTenants?: string[]; // each tenant with a quota: listed even with nothing else
}): TenantRow[] {
  const rows = new Map<string, TenantRow>();
  const row = (tenant: string): TenantRow => {
    let r = rows.get(tenant);
    if (!r) {
      r = { tenant, keys: 0, failingKeys: 0, picks: 0, stalePicks: 0, privacy: false };
      rows.set(tenant, r);
    }
    return r;
  };

  const spend = input.spend ? byKey(input.spend) : undefined;
  const paid = input.tenantPaid ? byKey(input.tenantPaid) : undefined;
  for (const t of spend?.keys() ?? []) row(t);
  for (const t of input.quotaTenants ?? []) row(t);
  for (const k of input.keys) {
    if (!k.tenant || k.revoked_at) continue;
    const r = row(k.tenant);
    r.keys++;
    if (failing(k)) r.failingKeys++;
  }
  for (const p of input.picks) {
    if (!p.tenant) continue; // an entity-only pick belongs to no tenant
    const r = row(p.tenant);
    r.picks++;
    if (input.stale.get(pickId(p)) === true) r.stalePicks++;
  }
  for (const o of input.overrides) {
    const s = overrideSpec(o);
    const r = s.tenant ? rows.get(s.tenant) : undefined;
    if (r && !o.deleted && s.settings?.privacy) r.privacy = true;
  }

  for (const r of rows.values()) {
    if (!spend) continue;
    const s = spend.get(r.tenant);
    r.costUSD = s?.cost_usd ?? 0;
    r.calls = s?.calls ?? 0;
    if (!paid) continue;
    r.tenantUSD = paid.get(r.tenant)?.cost_usd ?? 0;
    // Two sums of the same rows can differ by a rounding error; the split never shows one.
    const operator = r.costUSD - r.tenantUSD;
    r.operatorUSD = operator > 1e-9 ? operator : 0;
  }

  return [...rows.values()].sort(
    (a, b) => (b.costUSD ?? 0) - (a.costUSD ?? 0) || (a.tenant < b.tenant ? -1 : a.tenant > b.tenant ? 1 : 0),
  );
}

export type TenantStateName = 'blocked' | 'failing' | 'over' | 'stale' | 'active' | 'idle';
export interface TenantState { state: TenantStateName; tone: StatusTone; label: string }

// SPEND_WORD names a tenant's three amounts of the last 30 days, the same on the list and on the tenant's page: all
// it spent, the part the operator's keys paid and the part the tenant's own keys paid.
export const SPEND_WORD = { all: 'Spend, 30 days', operator: 'Spend, operator', tenant: 'Spend, tenant keys' } as const;

// STATE_WORD is each state in the words of the list's Status filter.
export const STATE_WORD: Record<TenantStateName, string> = {
  blocked: 'Blocked', failing: 'Key failing', over: 'Over quota', stale: 'Stale pick', active: 'Active', idle: 'Idle',
};

// tenantState is a tenant's state, for its status mark on the list and on its page and for the Status filter. The
// API sends no status for a tenant: it is the worst thing known about it, worked out here and nowhere else. A
// quota that is used up and blocks comes first, then a failing key, a quota that is spent and only alerts or
// switches, a stale pick; with none of those it is active when it made a call in the last 30 days, else idle.
// The tones are the kit's (ui/status.ts): red only for what fails, amber for a warning or what is stale.
export function tenantState(r: TenantRow, q?: { share: number; at_limit: Quota['at_limit'] }): TenantState {
  const as = (state: TenantStateName, tone: StatusTone, label: string): TenantState => ({ state, tone, label });
  if (q && q.share >= 1 && q.at_limit === 'block') return as('blocked', statusOf('blocked').tone, 'Blocked: its quota is used up');
  if (r.failingKeys) return as('failing', 'fail', `${howMany(r.failingKeys, 'key')} failing`);
  if (q && q.share >= 1) return as('over', statusOf('over').tone, 'Over its quota');
  if (r.stalePicks) return as('stale', statusOf('stale').tone, howMany(r.stalePicks, 'stale pick'));
  if (r.calls === undefined) return as('idle', 'none', statusOf(undefined).word);
  if (r.calls > 0) return as('active', statusOf('active').tone, `Active: ${howMany(r.calls, 'call')} in 30 days`);
  return as('idle', statusOf('idle').tone, 'Idle: no calls in 30 days');
}

// refusal is what a failed write says under its form.
export function refusal(e: unknown): string {
  return e instanceof ApiError ? e.message : 'Something went wrong.';
}

// send is api.send with PATCH allowed. client.ts types send's method as POST, PUT or DELETE; its
// transport passes any method through, and client.ts is not this screen's file.
export const send = api.send as <T>(method: 'PATCH' | 'DELETE', path: string, body?: unknown, opts?: WriteOptions) => Promise<T>;

const PAGE = 500;
const MAX_PAGES = 20;

// readAll follows next_cursor from path (limit 500) for at most 20 pages and answers every item
// of field ("keys" or "picks"), and whether it stopped early.
export async function readAll<T>(path: string, field: string, query?: Query): Promise<{ items: T[]; more: boolean }> {
  const items: T[] = [];
  let cursor = '';
  for (let i = 0; i < MAX_PAGES; i++) {
    const page = await api.get<Record<string, unknown>>(path, { ...query, limit: PAGE, cursor: cursor || undefined });
    const got = page?.[field];
    if (Array.isArray(got)) items.push(...(got as T[]));
    cursor = typeof page?.next_cursor === 'string' ? page.next_cursor : '';
    if (!cursor) return { items, more: false };
  }
  return { items, more: true };
}

interface AllAnswer<T> { key: string; items: T[]; more: boolean; error?: unknown; done: boolean }

// NONE is the items before an answer: one array, so a hook that depends on them does not run again.
const NONE: never[] = [];

// useAll is readAll in a hook: { items, more, error, loading, reload }; a new path or query reads
// again, and an answer to an older read is dropped. reload keeps the items it has until the answer.
export function useAll<T>(path: string, field: string, query?: Query): {
  items: T[]; more: boolean; error?: unknown; loading: boolean; reload(): void;
} {
  const key = JSON.stringify([path, field, query ?? {}]);
  const [answer, setAnswer] = useState<AllAnswer<T> | null>(null);
  const [tick, setTick] = useState(0);

  useEffect(() => {
    let live = true;
    setAnswer((a) => (a && a.key === key ? { ...a, error: undefined, done: false } : { key, items: NONE, more: false, done: false }));
    readAll<T>(path, field, query).then(
      (r) => live && setAnswer({ key, items: r.items, more: r.more, done: true }),
      (error: unknown) => live && setAnswer({ key, items: NONE, more: false, error, done: true }),
    );
    return () => {
      live = false;
    };
    // key holds path, field and query, so the effect runs again only when one of them changes.
  }, [key, tick]);

  const reload = useCallback(() => setTick((t) => t + 1), []);
  const current = answer && answer.key === key ? answer : undefined;
  return { items: current?.items ?? NONE, more: current?.more ?? false, error: current?.error, loading: !current?.done, reload };
}

const MAX_RESOLVES = 100;
const AT_ONCE = 4;
const NO_STALE = new Map<string, boolean | undefined>();

// useStale resolves the operation picks of picks, at most 100, 4 at a time, and answers pickId to
// true, false or undefined. A resolve that fails leaves undefined. Answers that come after the
// hook's picks changed are dropped. A group pick is never resolved: no one operation stands for it.
export function useStale(picks: Pick[]): Map<string, boolean | undefined> {
  const [stale, setStale] = useState<{ picks: Pick[]; map: Map<string, boolean | undefined> }>({ picks, map: NO_STALE });

  useEffect(() => {
    let live = true;
    const todo = picks.filter((p) => p.operation).slice(0, MAX_RESOLVES);
    let next = 0;
    const worker = async () => {
      while (live && next < todo.length) {
        const p = todo[next++];
        let v: boolean | undefined;
        try {
          v = staleFrom(p, await api.get<Resolved>('/admin/v1/resolve', { operation: p.operation, tenant: p.tenant, entity: p.entity }));
        } catch {
          continue; // not checked
        }
        if (!live) return;
        setStale((s) => ({ picks, map: new Map(s.picks === picks ? s.map : NO_STALE).set(pickId(p), v) }));
      }
    };
    for (let i = 0; i < AT_ONCE; i++) void worker();
    return () => {
      live = false;
    };
  }, [picks]);

  return stale.picks === picks ? stale.map : NO_STALE;
}
