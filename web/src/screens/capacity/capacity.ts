// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Live capacity's types and pure functions, for the model and vendor pages: a pool's members grouped
// by model or by vendor, and the words for a learned limit, a rate, a limit's source and a billing hold.
import { ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { count, percent, tokens } from '../../lib/format';

type S = components['schemas'];
export type CapacityList = S['CapacityList'];
export type CapacityMember = S['CapacityMember'];
export type VendorHold = S['VendorHold'];

export interface Group { key: string; members: CapacityMember[] }

const cmp = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

// group gathers members under key(m), each group in the order the members came, the groups by key.
function group(members: CapacityMember[], key: (m: CapacityMember) => string): Group[] {
  const out = new Map<string, CapacityMember[]>();
  for (const m of members) {
    const k = key(m);
    const list = out.get(k);
    if (list) list.push(m);
    else out.set(k, [m]);
  }
  return [...out].map(([k, ms]) => ({ key: k, members: ms })).sort((a, b) => cmp(a.key, b.key));
}

// byModel is the members grouped by model, the models by name, each model's members in route order.
export function byModel(members: CapacityMember[]): Group[] {
  return group(members, (m) => m.model);
}

// byVendor is the members grouped by vendor, the vendors by name, each vendor's members by vendor
// model, then model.
export function byVendor(members: CapacityMember[]): Group[] {
  return group(members, (m) => m.vendor).map((g) => ({
    key: g.key,
    members: [...g.members].sort((a, b) => cmp(a.vendor_model, b.vendor_model) || cmp(a.model, b.model)),
  }));
}

const SOURCES = new Map([['vendor_header', 'vendor header'], ['learned', 'learned'], ['config', 'config']]);

// sourceLabel is where a member's limits came from, in words; an unknown source as given.
export function sourceLabel(s: string): string {
  return SOURCES.get(s) ?? s;
}

// learned is a learned limit: one decimal under 10, "3.6", none from 10 up, "11".
export function learned(n: number): string {
  return Math.abs(n) < 9.95 ? n.toFixed(1) : count(n);
}

// limitText is the learned limit against the ceiling: "3.6 of 256".
export function limitText(m: Pick<CapacityMember, 'concurrency' | 'ceiling'>): string {
  return `${learned(m.concurrency)} of ${count(m.ceiling)}`;
}

// rateText is a rate limit with its unit, "6,000 rpm", or "-" when it is not known (0).
export function rateText(n: number, unit: 'rpm' | 'tpm'): string {
  return n > 0 ? `${count(n)} ${unit}` : '-';
}

// barScale is what the right end of a member's bar stands for: four times the larger of the learned
// limit and the tries in flight, whole, and never above the ceiling, so a limit of 4 against 256
// is not a sliver. When it is the ceiling, the bar marks its end as the ceiling.
export function barScale(m: Pick<CapacityMember, 'concurrency' | 'ceiling' | 'in_flight'>): number {
  const s = Math.min(m.ceiling, Math.ceil(4 * Math.max(m.concurrency, m.in_flight)));
  return s > 0 ? s : Math.max(m.ceiling, 1);
}

// ratesLine is a member's rates, 429s and share on one line, as a phone shows them under its bar:
// "500 RPM · 200k TPM · 0 429s · 61% share". A rate that is not known (0) is left out.
export function ratesLine(m: Pick<CapacityMember, 'rpm' | 'tpm' | 'rate_limits_last_hour' | 'share_last_hour'>): string {
  const parts: string[] = [];
  if (m.rpm > 0) parts.push(`${count(m.rpm)} RPM`);
  if (m.tpm > 0) parts.push(`${tokens(m.tpm)} TPM`);
  const n = m.rate_limits_last_hour;
  parts.push(n === 1 ? '1 429' : `${count(n)} 429s`, `${percent(m.share_last_hour)} share`);
  return parts.join(' · ');
}

// holdLeft is the time until a hold ends, in whole minutes rounded up, "8 min left", or "ending"
// under one minute or when held_until is not a time.
export function holdLeft(h: Pick<VendorHold, 'held_until'>, now: Date): string {
  const ms = Date.parse(h.held_until) - now.getTime();
  return !(ms >= 60_000) ? 'ending' : `${Math.ceil(ms / 60_000)} min left`;
}

// keyText is the key a hold is on: the tenant key's id, or "operator key" for the operator's own.
export function keyText(h: Pick<VendorHold, 'key_id'>): string {
  return h.key_id === '' ? 'operator key' : h.key_id;
}

// holdOf is the hold a vendor's members show: the one on the operator's key, else the tenant key
// hold that ends last; undefined when the vendor has none.
export function holdOf(vendor: string, holds: VendorHold[]): VendorHold | undefined {
  const mine = holds.filter((h) => h.vendor === vendor);
  return mine.find((h) => h.key_id === '') ?? [...mine].sort((a, b) => Date.parse(b.held_until) - Date.parse(a.held_until))[0];
}

// newestSave is the latest saved_at of the members, or undefined when none was saved.
export function newestSave(members: CapacityMember[]): string | undefined {
  let best: string | undefined;
  for (const m of members) {
    if (m.saved_at && (best === undefined || Date.parse(m.saved_at) > Date.parse(best))) best = m.saved_at;
  }
  return best;
}

// isNotBuilt reports a stub's answer: 404 not_found whose message ends with "is not built yet".
export function isNotBuilt(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && e.code === 'not_found' && e.message.endsWith('is not built yet');
}
