// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompt cache screen's arithmetic: the window, its UTC days, the tier groups, a plan's chips and
// the shares of a day. Everything here is pure, so the screen only renders what these functions return.
import { ApiError } from '../../api/client';
import type { CacheCalibration, CachePlan, CacheReportRow, CacheTier, CallRow, PcWindow } from './types';

const DAY = 86_400_000;

// TIERS is the order of the groups on the page.
export const TIERS: CacheTier[] = ['hot', 'warm', 'cold', 'none', 'unknown'];

// iso is t as a UTC time without milliseconds: "2026-11-23T12:00:00Z".
function iso(t: number): string {
  return new Date(Math.floor(t / 1000) * 1000).toISOString().replace('.000Z', 'Z');
}

// pcWindow is the last 7 or 30 days up to now.
export function pcWindow(w: PcWindow, now: Date): { since: string; until: string } {
  const until = Math.floor(now.getTime() / 1000) * 1000;
  return { since: iso(until - (w === '30d' ? 30 : 7) * DAY), until: iso(until) };
}

export interface PcDay { day: string; since: string; until: string }

// pcDays is each UTC day the window from since to until touches, oldest first: its date, its
// midnight, and the next midnight or until, whichever comes first. It keeps at most the newest 30.
export function pcDays(since: string, until: string): PcDay[] {
  const from = Date.parse(since);
  const to = Date.parse(until);
  if (Number.isNaN(from) || Number.isNaN(to) || to <= from) return [];
  const out: PcDay[] = [];
  for (let t = Math.floor(from / DAY) * DAY; t < to; t += DAY) {
    out.push({ day: iso(t).slice(0, 10), since: iso(t), until: iso(Math.min(t + DAY, to)) });
  }
  return out.slice(-30);
}

export interface PcOperation { operation: string; tier: CacheTier; rows: CacheReportRow[] }
export interface PcGroup { tier: CacheTier; operations: PcOperation[] }

const byText = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

// pcGroups puts each operation in the tier of its row with the most calls, the tiers in TIERS order
// with no empty one, the operations by name and each operation's rows by variant and vendor.
export function pcGroups(rows: CacheReportRow[]): PcGroup[] {
  const ops = new Map<string, CacheReportRow[]>();
  for (const r of rows) {
    const list = ops.get(r.operation);
    if (list) list.push(r);
    else ops.set(r.operation, [r]);
  }
  const operations: PcOperation[] = [...ops].map(([operation, list]) => ({
    operation,
    tier: list.reduce((busiest, r) => (r.calls > busiest.calls ? r : busiest)).tier,
    rows: [...list].sort((a, b) => byText(a.variant, b.variant) || byText(a.vendor, b.vendor)),
  }));
  operations.sort((a, b) => byText(a.operation, b.operation));
  return TIERS.map((tier) => ({ tier, operations: operations.filter((o) => o.tier === tier) })).filter((g) => g.operations.length > 0);
}

// pcChips names a plan's levers that differ from the default, in a fixed order.
export function pcChips(plan: CachePlan): string[] {
  const out: string[] = [];
  if (plan.ttl === 'long') out.push('ttl long');
  for (const b of plan.breakpoints ?? []) out.push(`bp ${b}`);
  if (plan.affinity && plan.affinity !== 'none') out.push(`affinity ${plan.affinity}`);
  if (plan.affinity_split > 1) out.push(`split ${plan.affinity_split}`);
  if (plan.warm_first) out.push('warm first');
  return out;
}

export interface PcShares { predicted: number | null; modeled: number | null; achieved: number | null }

function weighted(rows: CacheReportRow[], share: (r: CacheReportRow) => number | null): number | null {
  let sum = 0;
  let calls = 0;
  for (const r of rows) {
    const s = share(r);
    if (s === null) continue;
    sum += s * r.calls;
    calls += r.calls;
  }
  return calls > 0 ? sum / calls : null;
}

// pcDayShares is the calls-weighted mean of each share over the rows, ignoring rows whose share is
// null; null when no row has one.
export function pcDayShares(rows: CacheReportRow[]): PcShares {
  return {
    predicted: weighted(rows, (r) => r.predicted_read),
    modeled: weighted(rows, (r) => r.modeled_read),
    achieved: weighted(rows, (r) => r.achieved_read),
  };
}

export interface PcFit { vendor: string; vendor_model: string; fit?: CacheCalibration }

// pcFits is each vendor and vendor model the rows run on, by vendor then model, with the fit of that
// same pair, or none: the fit of another model of the same vendor is not its fit.
export function pcFits(calibrations: CacheCalibration[], rows: CacheReportRow[]): PcFit[] {
  const pairs = new Map<string, PcFit>();
  for (const { vendor, vendor_model } of rows) {
    const key = JSON.stringify([vendor, vendor_model]);
    if (pairs.has(key)) continue;
    pairs.set(key, { vendor, vendor_model, fit: calibrations.find((c) => c.vendor === vendor && c.vendor_model === vendor_model) });
  }
  return [...pairs.values()].sort((a, b) => byText(a.vendor, b.vendor) || byText(a.vendor_model, b.vendor_model));
}

// pcMisses is the calls that reached a vendor and read nothing from its cache, newest first, at most n.
export function pcMisses(calls: CallRow[], n = 5): CallRow[] {
  return calls
    .filter((c) => !!c.call_id && !!c.vendor && c.usage?.cache_read_tokens === 0)
    .sort((a, b) => Date.parse(b.started_at ?? '') - Date.parse(a.started_at ?? ''))
    .slice(0, n);
}

// pcNotBuilt says err is the answer of a route whose task has not merged yet: 404, "... is not built yet".
export function pcNotBuilt(err: unknown): boolean {
  return err instanceof ApiError && err.status === 404 && err.message.endsWith('is not built yet');
}

// pcPts is a difference of shares in points, "± 3.1 pts", or a dash when there is none.
export function pcPts(diff: number | null): string {
  return diff === null ? '-' : `± ${(diff * 100).toFixed(1)} pts`;
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

// pcDayLabel is a UTC day as "Nov 21": an alert's day and the daily marks are UTC days, so the local
// time zone must not move them.
export function pcDayLabel(day: string): string {
  const d = new Date(day.length === 10 ? `${day}T00:00:00Z` : day);
  return `${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}`;
}
