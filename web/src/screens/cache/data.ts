// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The response cache screen's arithmetic: the window, its UTC days, and the sums over the rows of
// GET /admin/v1/cache/stats. Everything here is pure, so the screen only renders what these return.
import { count, dateShort } from '../../lib/format';
import type { CacheOperationStats, CacheStats } from './types';

const HOUR = 3_600_000;
const DAY = 24 * HOUR;
const MAX_DAYS = 30;

export type CrWindowName = '24h' | '7d' | '30d';
export const WINDOWS: { value: CrWindowName; label: string; hours: number }[] = [
  { value: '24h', label: '24 h', hours: 24 },
  { value: '7d', label: '7 d', hours: 7 * 24 },
  { value: '30d', label: '30 d', hours: 30 * 24 },
];

// REASON_WORDS are the bypass reasons (cache_reason, X-Bobr-Cache-Reason; internal/respcache/rules.go) in words.
export const REASON_WORDS: Record<string, string> = {
  operation_off: 'the cache is off for the operation',
  not_chat: 'not a chat call',
  sensitive: 'the call is sensitive',
  tools: 'the request has tools',
  no_tenant: 'the call named no tenant',
  sampling: 'the request samples above temperature 0',
  remote_content: 'the request links to remote content',
  unsupported_field: 'the request has a field the cache does not cover',
  no_cache: 'the request asked for a fresh answer',
  not_found: 'no stored answer it could use',
  too_old: 'the stored answer was too old',
  store_error: 'the cache store failed',
  wait_timeout: 'the same call in flight took too long',
};

// knownReason reports whether this build has words for a bypass reason.
export const knownReason = (code: string) => Object.hasOwn(REASON_WORDS, code);

// reasonWords is a bypass reason in words; a reason this build does not know shows as written.
export const reasonWords = (code: string) => (knownReason(code) ? REASON_WORDS[code] : code);

// windowOf reads ?window= from the address; anything else is 7 days.
export function windowOf(param: string | null): CrWindowName {
  return WINDOWS.find((w) => w.value === param)?.value ?? '7d';
}

// iso is t as RFC 3339 in UTC, without milliseconds when it has none: "2026-11-25T12:00:00Z".
function iso(t: number): string {
  return new Date(t).toISOString().replace('.000Z', 'Z');
}

// crWindow is the window that ends now, in whole seconds.
export function crWindow(w: CrWindowName, now: Date): { since: string; until: string } {
  const until = Math.floor(now.getTime() / 1000) * 1000;
  const hours = WINDOWS.find((x) => x.value === w)!.hours;
  return { since: iso(until - hours * HOUR), until: iso(until) };
}

export interface CrDay { since: string; until: string; label: string }

// crDays is the UTC days the window touches, oldest first: the first starts at since, the last ends
// at until. A window that touches more than 30 keeps the newest 30.
export function crDays(since: string, until: string): CrDay[] {
  const s = Date.parse(since);
  const u = Date.parse(until);
  const out: CrDay[] = [];
  if (!(s < u)) return out;
  for (let start = Math.floor(s / DAY) * DAY; start < u; start += DAY) {
    const d = new Date(start);
    // dateShort reads local time, so it gets the UTC day as a local date.
    const label = dateShort(new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()).toISOString());
    out.push({ since: iso(Math.max(start, s)), until: iso(Math.min(start + DAY, u)), label });
  }
  return out.slice(-MAX_DAYS);
}

// Mix is one answer's calls by status: partials are embedding calls that took some inputs from the cache,
// and others are off and any status the screen does not name.
export interface Mix { calls: number; hits: number; misses: number; bypasses: number; refreshes: number; partials: number; others: number }

export function mixOf(o: CacheOperationStats): Mix {
  const s = o.statuses ?? {};
  const hits = s.hit ?? 0;
  const misses = s.miss ?? 0;
  const bypasses = s.bypass ?? 0;
  const refreshes = s.refresh ?? 0;
  const partials = s.partial ?? 0;
  const others = Math.max(0, o.calls - hits - misses - bypasses - refreshes - partials);
  return { calls: o.calls, hits, misses, bypasses, refreshes, partials, others };
}

// rate is hits over hits, misses and refreshes, or null when there are none.
function rate(hits: number, misses: number, refreshes: number): number | null {
  const n = hits + misses + refreshes;
  return n > 0 ? hits / n : null;
}

const byName = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

// reasonsOf is the bypass reasons with their counts, largest first, a tie by name.
export function reasonsOf(o: CacheOperationStats): [string, number][] {
  return Object.entries(o.bypass_reasons ?? {})
    .filter(([, n]) => n > 0)
    .sort((a, b) => b[1] - a[1] || byName(a[0], b[0]));
}

export interface CrRow extends Mix {
  operation: string;
  hitRate: number | null;
  reasons: [string, number][];
  topReason?: string;
  savedUSD: number;
  savedMs: number;
  entries: number;
  bytes: number;
}

function rowOf(o: CacheOperationStats): CrRow {
  const m = mixOf(o);
  const reasons = reasonsOf(o);
  return {
    operation: o.operation,
    ...m,
    hitRate: rate(m.hits, m.misses, m.refreshes),
    reasons,
    topReason: reasons[0]?.[0],
    savedUSD: o.saved_usd,
    savedMs: o.saved_ms,
    entries: o.entries,
    bytes: o.bytes,
  };
}

// used says the operation used the response cache in the window: a call whose status is not off, or a
// stored entry. An operation whose every call was off says nothing about the cache.
function used(o: CacheOperationStats): boolean {
  return o.entries > 0 || o.calls > (o.statuses?.off ?? 0);
}

// crRows is the table: one row per operation that used the cache, the most saved first, a tie by name.
export function crRows(stats: CacheStats): CrRow[] {
  return stats.operations
    .filter(used)
    .map(rowOf)
    .sort((a, b) => b.savedUSD - a.savedUSD || byName(a.operation, b.operation));
}

// crRow is one operation's row for its drawer, used or not, so calls that were all off still count;
// none when it has no calls and no entries.
export function crRow(stats: CacheStats, operation: string): CrRow | undefined {
  const o = stats.operations.find((x) => x.operation === operation && (x.calls > 0 || x.entries > 0));
  return o && rowOf(o);
}

export interface CrTotals { hitRate: number | null; savedUSD: number; savedHours: number; entries: number; bytes: number }

// crTotals is the figures over every operation.
export function crTotals(stats: CacheStats): CrTotals {
  let hits = 0;
  let misses = 0;
  let refreshes = 0;
  const t = { savedUSD: 0, savedMs: 0, entries: 0, bytes: 0 };
  for (const o of stats.operations) {
    const m = mixOf(o);
    hits += m.hits;
    misses += m.misses;
    refreshes += m.refreshes;
    t.savedUSD += o.saved_usd;
    t.savedMs += o.saved_ms;
    t.entries += o.entries;
    t.bytes += o.bytes;
  }
  return { hitRate: rate(hits, misses, refreshes), savedUSD: t.savedUSD, savedHours: t.savedMs / HOUR, entries: t.entries, bytes: t.bytes };
}

const UNITS = ['B', 'KB', 'MB', 'GB'];

// crBytes is "512 B", "1.5 KB", "3.2 MB", "250 MB", "1.1 GB": one decimal under 100, none from 100 up.
export function crBytes(n: number): string {
  for (let i = 0; ; i++) {
    const v = n / 1024 ** i;
    const s = i === 0 || Math.abs(v) >= 99.95 ? String(Math.round(v)) : v.toFixed(1).replace(/\.0$/, '');
    if (Math.abs(Number(s)) < 1024 || i === UNITS.length - 1) return `${s} ${UNITS[i]}`;
  }
}

// crHours is time saved: "0 h", "< 0.1 h", "2.4 h", and whole hours from 10 up, "1,204 h".
export function crHours(h: number): string {
  if (h === 0) return '0 h';
  if (h < 0.05) return '< 0.1 h';
  return h < 9.95 ? `${h.toFixed(1)} h` : `${count(h)} h`;
}

// entries is "1 entry", "3 entries".
export function entries(n: number): string {
  return n === 1 ? '1 entry' : `${count(n)} entries`;
}

// notBuilt reports an answer that says the route is not on this server yet.
export function notBuilt(e: unknown): boolean {
  const x = e as { status?: number; code?: string; message?: string } | undefined;
  return x?.status === 404 && x.code === 'not_found' && /is not built yet\.?$/.test(x.message ?? '');
}
