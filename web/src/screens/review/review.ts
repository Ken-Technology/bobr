// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The review screen's pure helpers: what an item's details say, its suggestions, the order of the
// queue and of the retirement map, and the links and choices kept in the address.
import { money } from '../../lib/format';
import { href } from '../../shell/route';
import type { Details, ReviewItem, ReviewKind, RetiringRow } from './types';

// LINE is the longest line the screen shows of a value that comes from outside bobr.
export const LINE = 200;

// cut shortens s to n characters, ending with "...". It never splits a character outside the basic
// plane (an emoji is two UTF-16 units): it keeps one unit fewer instead.
export function cut(s: string, n = LINE): string {
  if (s.length <= n) return s;
  let end = n - 3;
  const last = s.charCodeAt(end - 1);
  if (last >= 0xd800 && last <= 0xdbff) end--;
  return s.slice(0, end) + '...';
}

// detailsOf is an item's details as an object; {} when they are not one.
export function detailsOf(item: ReviewItem): Details {
  const d: unknown = item.details;
  return typeof d === 'object' && d !== null && !Array.isArray(d) ? (d as Details) : {};
}

const NAMED = new Set(['reason', 'text', 'suggestions']);

function valueText(v: unknown): string {
  if (typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean') return String(v);
  if (Array.isArray(v) && v.every((x) => typeof x === 'string' || typeof x === 'number')) return v.join(', ');
  return JSON.stringify(v) ?? String(v);
}

// WORDS names the details keys bobr writes. Any other key keeps its raw "key: value" form.
const WORDS: Record<string, string> = {
  source: 'Source', guard: 'Guard', vendor: 'Vendor', id: 'Id', family: 'Family', current: 'Current', model: 'Model',
  identity: 'Identity', release_date: 'Released', kept: 'Kept', kept_by: 'Kept by', refused: 'Refused', refused_by: 'Refused by',
};

// detailLine is one key of the details in words: "Run 7", "Source: demo"; an unknown key stays "key: value".
function detailLine(k: string, v: unknown): string {
  if (k === 'run_id' && (typeof v === 'number' || typeof v === 'string')) return `Run ${v}`;
  return `${WORDS[k] ?? k}: ${valueText(v)}`;
}

// PRICE is a price guard's text: "offer <name> price.<class> would change from <old> to <new>: <why>", or
// "would be <new>" when there was no price.
const PRICE = /^offer (\S+) price\.([a-z_]+) would (?:change from (\S+) to (\S+)|be (\S+))(:.*)?$/s;

// priceText says a price guard's text as the catalog's change lines do, in dollars: "offer fake-a/swift-3
// input price would change from $3.00 to $3,000.00: ...". Any other text stays as it is.
export function priceText(text: string): string {
  const m = PRICE.exec(text);
  if (!m) return text;
  const [, name, field, from, to, only, why = ''] = m;
  const usd = (s: string) => (Number.isFinite(Number(s)) ? money(Number(s)) : s);
  const what = `offer ${name} ${field.replace(/_/g, ' ')} price`;
  return only !== undefined ? `${what} would be ${usd(only)}${why}` : `${what} would change from ${usd(from)} to ${usd(to)}${why}`;
}

// detailLines is what an item's details say: its reason (or a guard's text, prices in dollars) first,
// then every other key sorted by name and in words, each line cut to LINE characters.
export function detailLines(item: ReviewItem): string[] {
  const d = detailsOf(item);
  const lines: string[] = [];
  if (typeof d.reason === 'string') lines.push(d.reason);
  else if (typeof d.text === 'string') lines.push(priceText(d.text));
  for (const k of Object.keys(d).filter((k) => !NAMED.has(k)).sort()) lines.push(detailLine(k, d[k]));
  return lines.map((l) => cut(l));
}

// suggestionsOf is an unmatched item's suggested identities, at most three.
export function suggestionsOf(item: ReviewItem): string[] {
  const s = detailsOf(item).suggestions;
  return Array.isArray(s) && s.every((x) => typeof x === 'string') ? (s as string[]).slice(0, 3) : [];
}

const time = (iso?: string) => {
  const t = iso ? Date.parse(iso) : NaN;
  return Number.isNaN(t) ? -Infinity : t;
};

// sortItems puts open items first, newest opened first, then the others, newest resolved first.
export function sortItems(items: ReviewItem[]): ReviewItem[] {
  const open = (i: ReviewItem) => (i.status === 'open' ? 0 : 1);
  const at = (i: ReviewItem) => (i.status === 'open' ? time(i.opened_at) : time(i.resolved_at));
  return [...items].sort((a, b) => open(a) - open(b) || at(b) - at(a) || b.id - a.id);
}

// sortRetiring puts the soonest first, then the most spend.
export function sortRetiring(rows: RetiringRow[]): RetiringRow[] {
  return [...rows].sort((a, b) => a.days_left - b.days_left || b.spend_usd - a.spend_usd);
}

// daysTone is red under a week, amber under a month.
export function daysTone(days: number): 'fail' | 'warn' | 'none' {
  if (days < 8) return 'fail';
  if (days < 31) return 'warn';
  return 'none';
}

// kindTone is a kind's pill: amber for what stopped a change, violet for what needs a look.
export function kindTone(kind: ReviewKind | string): 'amber' | 'violet' | 'outline' {
  if (kind === 'guard' || kind === 'hold') return 'amber';
  if (kind === 'conflict' || kind === 'probe') return 'violet';
  return 'outline';
}

// objectHref links an object that names a model: an operation, a variant's operation, a family or the
// project settings. Other kinds have no page.
export function objectHref(kind: string, name: string): string | undefined {
  switch (kind) {
    case 'operation':
      return href('operations', name);
    case 'variant': {
      const op = name.slice(0, name.lastIndexOf('/'));
      return op ? href('operations', op) : undefined;
    }
    case 'family':
      return href('families', name);
    case 'settings':
      return href('settings');
    default:
      return undefined;
  }
}

// catalogHref is an identity's catalog page: acme/swift-2 is #/catalog/acme/swift-2.
export function catalogHref(identity: string): string {
  return href('catalog', ...identity.split('/'));
}

// signedMoney is money with a + before a rise.
export function signedMoney(n: number): string {
  return n > 0 ? '+' + money(n) : money(n);
}

export type View = 'queue' | 'retiring';
export type StatusChoice = 'open' | 'all';

export const viewOf = (q: URLSearchParams): View => (q.get('view') === 'retiring' ? 'retiring' : 'queue');
export const statusOf = (q: URLSearchParams): StatusChoice => (q.get('status') === 'all' ? 'all' : 'open');
export const WITHIN = [30, 90, 365] as const;
export function withinOf(q: URLSearchParams): number {
  const n = Number(q.get('within'));
  return n === 30 || n === 365 ? n : 90;
}

// reviewHref is #/review with query changed; an undefined value removes its parameter.
export function reviewHref(query: URLSearchParams, changes: Record<string, string | undefined>): string {
  const q = new URLSearchParams(query);
  for (const [k, v] of Object.entries(changes)) {
    if (v === undefined || v === '') q.delete(k);
    else q.set(k, v);
  }
  const s = q.toString();
  return '#/review' + (s ? `?${s}` : '');
}
