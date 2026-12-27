// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompt cache screen's arithmetic: the range of its address, its UTC days, the tier groups, a plan's
// chips and the shares of a day. Everything here is pure, so the screen only renders what these functions return.
import { ApiError } from '../../api/client';
import { delta, NONE, utcStamp } from '../../lib/format';
import type { CacheCalibration, CachePlan, CacheReportRow, CacheTier, CallRow, PcWindow } from './types';

const DAY = 86_400_000;

// TIERS is the order of the groups on the page.
export const TIERS: CacheTier[] = ['hot', 'warm', 'cold', 'none', 'unknown'];

// pcRangeOf reads the range from the address: ?range=, else the ?window= the page wrote before; anything but
// 30 days is 7 days.
export function pcRangeOf(query: URLSearchParams): PcWindow {
  return (query.get('range') ?? query.get('window')) === '30d' ? '30d' : '7d';
}

// iso is t as a UTC time without milliseconds: "2026-11-23T12:00:00Z".
function iso(t: number): string {
  return new Date(Math.floor(t / 1000) * 1000).toISOString().replace('.000Z', 'Z');
}

// pcWindow is the last 7 or 30 UTC days up to now, today the last of them, as the server counts its own
// default window: prompt cache rows are by UTC day, so a since mid-day would bring in one day more.
export function pcWindow(w: PcWindow, now: Date): { since: string; until: string } {
  const until = Math.floor(now.getTime() / 1000) * 1000;
  const today = Math.floor((until - 1) / DAY) * DAY; // the day until ends; at midnight, the day before
  return { since: iso(today - ((w === '30d' ? 30 : 7) - 1) * DAY), until: iso(until) };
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

// PcOperation is an operation's card in one tier: its rows of that tier, and many when the operation runs
// more than one variant, over every tier, so each line names its own.
export interface PcOperation { operation: string; tier: CacheTier; rows: CacheReportRow[]; many: boolean }
export interface PcGroup { tier: CacheTier; operations: PcOperation[] }

const byText = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

// pcGroups files each row under its own tier, so a tier's card holds only the rows predicted for it and
// an operation whose rows differ has a card in each of their tiers. The tiers come in TIERS order with no
// empty one, the operations by name and each card's rows by variant and vendor.
export function pcGroups(rows: CacheReportRow[]): PcGroup[] {
  const variants = new Map<string, Set<string>>();
  for (const r of rows) variants.set(r.operation, (variants.get(r.operation) ?? new Set()).add(r.variant));
  return TIERS.map((tier) => {
    const ops = new Map<string, CacheReportRow[]>();
    for (const r of rows) {
      if (r.tier !== tier) continue;
      const list = ops.get(r.operation);
      if (list) list.push(r);
      else ops.set(r.operation, [r]);
    }
    const operations: PcOperation[] = [...ops].map(([operation, list]) => ({
      operation,
      tier,
      rows: [...list].sort((a, b) => byText(a.variant, b.variant) || byText(a.vendor, b.vendor)),
      many: variants.get(operation)!.size > 1,
    }));
    operations.sort((a, b) => byText(a.operation, b.operation));
    return { tier, operations };
  }).filter((g) => g.operations.length > 0);
}

// pcBreakpoint is where a breakpoint marks the prompt, in words: "tools", "system prompt", "message 3",
// "last message", "message 2 from the end".
export function pcBreakpoint(b: string): string {
  if (b === 'tools') return 'tools';
  if (b === 'system') return 'system prompt';
  const m = /^message:(-?)(\d+)$/.exec(b);
  if (!m) return b;
  if (!m[1]) return `message ${m[2]}`;
  return m[2] === '1' ? 'last message' : `message ${m[2]} from the end`;
}

// pcChips names a plan's levers that differ from the default in words, in a fixed order.
export function pcChips(plan: CachePlan): string[] {
  const out: string[] = [];
  if (plan.ttl === 'long') out.push('Lifetime: long');
  for (const b of plan.breakpoints ?? []) out.push(`Breakpoint: ${pcBreakpoint(b)}`);
  if (plan.affinity && plan.affinity !== 'none') out.push(`Vendor affinity: ${plan.affinity}`);
  // A split spreads one affinity key over that many keys, each kept on its own vendor cache.
  if (plan.affinity_split > 1) out.push(`Split across ${plan.affinity_split} keys`);
  if (plan.warm_first) out.push('Warm first');
  return out;
}

const LEVERS: Record<string, string> = {
  ttl: 'Lifetime',
  breakpoints: 'Breakpoints',
  affinity: 'Vendor affinity',
  affinity_split: 'Affinity split',
  warm_first: 'Warm first',
};

// pcLever is a row of a plan's levers table in words: the lever's name and the value it tried. A lever
// or value this screen does not know is shown as sent.
export function pcLever(lever: string, value: string): { name: string; value: string } {
  const cap = (v: string) => v.charAt(0).toUpperCase() + v.slice(1);
  let words = value;
  switch (lever) {
    case 'ttl':
    case 'affinity':
      words = cap(value);
      break;
    case 'breakpoints':
      words = value === 'none' || value === '' ? 'None' : cap(value.split(',').map(pcBreakpoint).join(', '));
      break;
    case 'affinity_split':
      words = /^[01]$/.test(value) ? 'No split' : /^\d+$/.test(value) ? `${value} keys` : value;
      break;
    case 'warm_first':
      words = value === 'on' || value === 'true' ? 'On' : value === 'off' || value === 'false' ? 'Off' : value;
      break;
  }
  return { name: LEVERS[lever] ?? lever, value: words };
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

// pcPts is how far a share was from its prediction, either way, in points: "± 3.1 pts", or the dash of an
// empty cell when there is none. The number is lib/format's delta, without its sign.
export function pcPts(diff: number | null): string {
  return diff === null ? NONE : `± ${delta(Math.abs(diff), 'pts').replace(/^\+/, '')}`;
}

// pcDayLabel is a UTC day as "Nov 21": an alert's day and the daily marks are UTC days, so the local
// time zone must not move them.
export function pcDayLabel(day: string): string {
  return utcStamp(day.length === 10 ? `${day}T00:00:00Z` : day).split(', ')[0];
}
