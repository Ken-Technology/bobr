// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The review screen's pure helpers and words: what a row says beside its sentence, its suggestions, the
// order of the queue and of the retirement map, and the links and choices kept in the address.
import { money } from '../../lib/format';
import { href } from '../../shell/route';
import { entityHref } from '../../ui/EntityLink';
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

// HOW is the line over the queue. Each accept button names what accepting does (acceptLabel); the line says what
// the two buttons that change nothing else do.
export const HOW = "Each item's first button says what accepting it does. Close item and Reject change nothing else: they close the item as accepted or as rejected.";

// acceptLabel is an item's accept button: what accepting does to it (docs/catalog.md, The app). An unmatched id is
// mapped to the identity picked; a held price (scope price) is written; any other guard item runs its source again
// without its guards; every other kind is only closed.
export function acceptLabel(item: ReviewItem): string {
  if (item.kind === 'unmatched') return 'Map this id';
  if (item.kind === 'guard') return detailsOf(item).scope === 'price' ? 'Write this price' : 'Run without guards';
  return 'Close item';
}

// acceptable is false for a moving alias: the server refuses to map one, so its row offers only Reject.
export const acceptable = (item: ReviewItem): boolean => !(item.kind === 'unmatched' && detailsOf(item).reason === 'moving alias');

// ROUTED and NOT_ROUTED say an unmatched item's routed: whether a route of the project sends the id. A decided
// item says only NOT_SENT: the inbox reads open items only, so it neither lists nor counts a decided one.
export const ROUTED = 'A route of this project sends this id, so mapping it lets the catalog price and describe those calls.';
export const NOT_SENT = 'No route of this project sends this id, so it prices no call.';
export const NOT_ROUTED = `${NOT_SENT} The inbox leaves it out and counts it in one line.`;

// routedLine is the line an unmatched item's routed gives; undefined when the list did not say.
export function routedLine(item: ReviewItem): string | undefined {
  if (item.routed === undefined) return undefined;
  if (item.routed) return ROUTED;
  return item.status === 'open' ? NOT_ROUTED : NOT_SENT;
}

// UNDO is under a rejected unmatched item; REOPEN_NOTE heads its Reopen form.
export const UNDO = 'A later catalog run does not open this id again, so it stays rejected until someone reopens it.';
export const REOPEN_NOTE = 'Reopening puts this id back in the queue as an open item: then it can be accepted, which maps it, or rejected again.';

// ALIAS is the line under a moving alias, which the sentence does not tell apart from any unmatched id.
export const ALIAS = 'It is a moving alias: its target changes without notice, so it cannot be mapped. Reject it.';

// STATUS_WORDS says how a decided item ended.
export const STATUS_WORDS: Record<string, string> = { accepted: 'Accepted', rejected: 'Rejected', closed: 'Closed by bobr' };

const KIND_WORDS: Record<string, string> = {
  unmatched: 'No catalog match', conflict: 'Sources disagree', tie: 'Versions tie', hold: 'Family held', probe: 'Test calls fail',
  guard: 'Source to check',
};

// kindWords names a kind in its pill; a kind it does not know stays as it is.
export const kindWords = (kind: string): string => KIND_WORDS[kind] ?? kind;

// reasonLines are what an item's sentence leaves out: why a moving alias cannot be mapped, and how a probe failed.
// Every other reason is in the sentence already. Each line is cut to LINE characters.
export function reasonLines(item: ReviewItem): string[] {
  const reason = detailsOf(item).reason;
  if (typeof reason !== 'string' || !reason) return [];
  if (item.kind === 'unmatched' && reason === 'moving alias') return [ALIAS];
  if (item.kind === 'probe') return [cut(reason)];
  return [];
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

// kindTone is a kind's pill: amber for what stopped a change, red for test calls that fail, grey for what only
// informs. Violet is kept for selection, focus and the active tab.
export function kindTone(kind: ReviewKind | string): 'amber' | 'neutral' | 'red' {
  if (kind === 'guard' || kind === 'hold') return 'amber';
  if (kind === 'probe') return 'red';
  return 'neutral';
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

// namesOfItem is each name an item's details hold, with its page when it has one. A vendor, a family, a catalog
// identity (acme/swift-4) and the family's current model link there; a vendor's id, an offer, a source and a model
// named without its lab have no page. The sentence comes from the server, so only the item's own details say what
// is a name.
export function namesOfItem(item: ReviewItem): Map<string, string | undefined> {
  const d = detailsOf(item);
  const names = new Map<string, string | undefined>();
  const put = (v: unknown, to?: (s: string) => string | undefined) => {
    if (typeof v === 'string' && v && !names.has(v)) names.set(v, to?.(v));
  };
  const identity = (s: string) => (s.includes('/') ? catalogHref(s) : undefined);
  put(d.vendor, (s) => entityHref('vendor', s));
  put(d.family, (s) => href('families', s));
  put(d.current, (s) => entityHref('model', s));
  for (const k of ['model', 'identity', 'kept', 'refused']) put(d[k], identity);
  for (const k of ['id', 'source', 'offer']) put(d[k]);
  // A conflict's subject is offer:<offer>, a price guard's <source>:offer:<offer> <price>.
  put(/^(?:[^:\s]+:)?offer:(\S+)/.exec(item.subject)?.[1]);
  return names;
}

// GUARD_WORDS say what a source's guard checks, after the source's name: "Source demo, size check".
const GUARD_WORDS: Record<string, string> = {
  shrink: 'size check', churn: 'change check', price: 'price check', disagree: 'check against the other sources',
};

// subjectLabel is an item's key as a person reads it: what it is about, its name (mono), and for a source's guard what
// the guard checks. The queue keeps the stored key as the label's tooltip. An unmatched id reads whole (fake-a/Swift-2
// is already a vendor and its id), and so does a key of a shape the queue does not know.
export function subjectLabel(item: ReviewItem): { lead: string; name: string; tail?: string } {
  const d = detailsOf(item);
  const str = (k: string) => (typeof d[k] === 'string' && d[k] ? (d[k] as string) : undefined);
  const [head, second] = item.subject.split(':');
  switch (item.kind) {
    case 'hold':
    case 'tie':
    case 'probe': {
      const family = str('family') ?? (head === 'family' && second ? second : undefined);
      if (family) return { lead: 'Family', name: family };
      break;
    }
    case 'guard': {
      const source = str('source') ?? head;
      const guard = str('guard');
      return { lead: 'Source', name: source, tail: guard ? GUARD_WORDS[guard] : undefined };
    }
    case 'conflict':
      if (head === 'offer' && item.subject.length > 6) return { lead: 'Offer', name: item.subject.slice(6) };
      break;
  }
  return { lead: '', name: item.subject };
}

// signedMoney is money with a + before a rise.
export function signedMoney(n: number): string {
  return n > 0 ? '+' + money(n) : money(n);
}

export type View = 'queue' | 'retiring';
export type StatusChoice = 'open' | 'all';

export const viewOf = (q: URLSearchParams): View => (q.get('view') === 'retiring' ? 'retiring' : 'queue');
export const statusOf = (q: URLSearchParams): StatusChoice => (q.get('status') === 'all' ? 'all' : 'open');
// sourceOf is the one catalog source whose guard items the queue shows, from ?source=; undefined for all.
export const sourceOf = (q: URLSearchParams): string | undefined => q.get('source') || undefined;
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
