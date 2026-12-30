// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The response cache screen's arithmetic: the range and the sort of its address, the range's UTC days, and
// the sums over the rows of GET /admin/v1/cache/stats. Everything here is pure, so the screen only renders
// what these return.
import { count, dateShort, utcStamp } from '../../lib/format';
import type { Sort } from '../../ui/DataTable';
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

// CR_RANGES are the range chip's picks, the list Calls and Traces have. All time has no start.
export type CrRangeName = '1h' | '24h' | '7d' | '30d' | 'all';
export const CR_RANGES: { value: CrRangeName; label: string; hours: number }[] = [
  { value: '1h', label: 'Last hour', hours: 1 },
  { value: '24h', label: 'Last 24 hours', hours: 24 },
  { value: '7d', label: 'Last 7 days', hours: 7 * 24 },
  { value: '30d', label: 'Last 30 days', hours: 30 * 24 },
  { value: 'all', label: 'All time', hours: 0 },
];
// The range an address that names none asks for.
export const CR_RANGE: CrRangeName = '7d';
// Where all time starts: the server reads a missing since as its own default window, not as no start.
const EVER = '1970-01-01T00:00:00Z';

// CrRange is the range of an address: one of CR_RANGES, or the dates of a custom range (value "dates").
export interface CrRange { value: CrRangeName | 'dates'; since?: string; until?: string }

// timeOf is a time of the address as the server reads one. Date.parse takes more than the server does (a day
// alone, "2026-11-20", a time with an offset), so what it read is written again as RFC 3339 in UTC: a date
// typed by hand asks for that day's midnight, not for a 400.
const timeOf = (v: string | null) => (v && !Number.isNaN(Date.parse(v)) ? iso(Date.parse(v)) : undefined);

// rangeOf reads the address: ?since= and ?until= when both are times and the end is the later one, else
// ?range=, else the ?window= the page wrote before (24h, 7d, 30d), else 7 days. The dates it answers are
// RFC 3339, whatever form the address has them in.
export function rangeOf(query: URLSearchParams): CrRange {
  const [since, until] = [timeOf(query.get('since')), timeOf(query.get('until'))];
  if (since && until && Date.parse(since) < Date.parse(until)) return { value: 'dates', since, until };
  const named = CR_RANGES.find((r) => r.value === (query.get('range') ?? query.get('window')));
  return { value: named?.value ?? CR_RANGE };
}

// crRange is what a range asks the server for at now: its dates, or the time back from now in whole seconds.
// All time starts at 1970.
export function crRange(r: CrRange, now: Date): { since: string; until: string } {
  if (r.value === 'dates') return { since: r.since!, until: r.until! };
  const until = Math.floor(now.getTime() / 1000) * 1000;
  const hours = CR_RANGES.find((x) => x.value === r.value)!.hours;
  return { since: hours ? iso(until - hours * HOUR) : EVER, until: iso(until) };
}

// rangeLabel is a range as the chip names it: "Last 7 days", or a custom range's dates in UTC.
export function rangeLabel(r: CrRange): string {
  if (r.value === 'dates') return `${utcStamp(r.since!)} - ${utcStamp(r.until!)} UTC`;
  return CR_RANGES.find((x) => x.value === r.value)!.label;
}

// rangeWords is a range inside a sentence: "the last 7 days", "this range" for dates and for all time.
export function rangeWords(r: CrRange): string {
  return r.value === 'dates' || r.value === 'all' ? 'this range' : `the ${rangeLabel(r).toLowerCase()}`;
}

// rangeFoot is the range as the list's footer says it, after the count: "In the last 7 days", the dates of a custom
// one, nothing for all time.
export function rangeFoot(r: CrRange): string | undefined {
  return r.value === 'all' ? undefined : r.value === 'dates' ? rangeLabel(r) : `In ${rangeWords(r)}`;
}

// widerOf is the next range to look in when one holds nothing: the last 30 days from a shorter one, then all
// time; none from all time.
export function widerOf(r: CrRange): CrRangeName | undefined {
  if (r.value === 'all') return undefined;
  return r.value === '30d' || r.value === 'dates' ? 'all' : '30d';
}

// BY_SAVED is the list's own order: the most saved first. The address leaves it out.
export const BY_SAVED: Sort = { key: 'saved', dir: 'desc' };

// sortOf reads ?sort= from the address: "calls" is lowest first and "-calls" highest first. One that names no
// column in keys (a link written by hand) is the list's own order.
export function sortOf(param: string | null, keys: readonly string[], own: Sort = BY_SAVED): Sort {
  if (!param) return own;
  const desc = param.startsWith('-');
  const key = desc ? param.slice(1) : param;
  return keys.includes(key) ? { key, dir: desc ? 'desc' : 'asc' } : own;
}

// sortParam is a sort as ?sort= holds it; undefined for the list's own order.
export function sortParam(s: Sort, own: Sort = BY_SAVED): string | undefined {
  return s.key === own.key && s.dir === own.dir ? undefined : `${s.dir === 'desc' ? '-' : ''}${s.key}`;
}

// crHref is the list's address: operation open beside it when given, range and sort as the address holds them
// (the page's own left out), and what else query holds, which is the filter. The ?window= of an older link is
// written as ?range=.
export function crHref(query: URLSearchParams, to: { range: CrRange; sort: Sort; operation?: string }): string {
  const q = new URLSearchParams(query);
  for (const key of ['window', 'range', 'since', 'until', 'sort']) q.delete(key);
  if (to.range.value === 'dates') {
    q.set('since', to.range.since!);
    q.set('until', to.range.until!);
  } else if (to.range.value !== CR_RANGE) q.set('range', to.range.value);
  const sort = sortParam(to.sort);
  if (sort) q.set('sort', sort);
  const path = to.operation ? `#/cache/${encodeURIComponent(to.operation)}` : '#/cache';
  const text = q.toString();
  return text ? `${path}?${text}` : path;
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
  // The newest 30 are the only ones kept, so a range from 1970 does not walk every day since.
  const first = Math.max(Math.floor(s / DAY) * DAY, (Math.ceil(u / DAY) - MAX_DAYS) * DAY);
  for (let start = first; start < u; start += DAY) {
    const d = new Date(start);
    // dateShort reads local time, so it gets the UTC day as a local date.
    const label = dateShort(new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()).toISOString());
    out.push({ since: iso(Math.max(start, s)), until: iso(Math.min(start + DAY, u)), label });
  }
  return out;
}

// crCut says days, which crDays made of a window that starts at since, are not the whole of it: the window
// touches more than 30 days, and they are its newest 30. A chart of them says so.
export function crCut(since: string, days: CrDay[]): boolean {
  return days.length > 0 && Date.parse(since) < Date.parse(days[0].since);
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
