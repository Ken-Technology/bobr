// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The review screen's pure helpers and words: what a row says beside its sentence, its suggestions, the
// order of the queue and of the retirement map, and the links and choices kept in the address.
import { money } from '../../lib/format';
import { href } from '../../shell/route';
import { entityHref } from '../../ui/EntityLink';
import type { Details, ReviewItem, RetiringRow } from './types';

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

// acceptLabel is an item's accept button: what accepting does to it (docs/catalog.md, The app). An unmatched id is
// mapped to the identity picked; a held price (scope price) is written; any other guard item runs its source again
// without its guards. Accepting any other kind only closes the item, so its button says what then stays: a family
// that is held, tied or failing its test calls keeps its current model, and a conflict keeps the link bobr kept.
export function acceptLabel(item: ReviewItem): string {
  switch (item.kind) {
    case 'unmatched': return 'Map this id';
    case 'guard': return detailsOf(item).scope === 'price' ? 'Write this price' : 'Run without guards';
    case 'hold': case 'tie': case 'probe': return 'Keep the current model';
    case 'conflict': return 'Keep this link';
    default: return 'Keep as is';
  }
}

// aboutPrice: a guard item about a price, a held one (scope price) or the price guard's.
const aboutPrice = (item: ReviewItem): boolean =>
  item.kind === 'guard' && (detailsOf(item).scope === 'price' || detailsOf(item).guard === 'price');

// rejectLabel is an item's other button: what rejecting does to it, so the two choices of a row never read as one.
// Rejecting always closes the item and writes nothing. For an unmatched id that is a decision about the id, which
// stays unmapped and is not opened again; for a guard about a price it keeps the stored price; for any other guard it
// refuses what the source's run would have changed. For a hold, a tie, failing test calls and a conflict, accepting
// already changes nothing, so rejecting is only setting the item aside: Dismiss.
export function rejectLabel(item: ReviewItem): string {
  switch (item.kind) {
    case 'unmatched': return 'Reject this id';
    case 'guard': return aboutPrice(item) ? 'Keep the current price' : 'Reject the change';
    case 'hold': case 'tie': case 'probe': case 'conflict': return 'Dismiss';
    default: return 'Reject';
  }
}

// rejectNote says what rejecting an item does, at the head of its form, as AcceptNote does for accepting.
export function rejectNote(item: ReviewItem): string {
  const source = detailsOf(item).source;
  const run = typeof source === 'string' && source ? `A later run of source ${cut(source)}` : 'A later run of its source';
  switch (item.kind) {
    case 'unmatched':
      return 'Rejecting leaves this id unmapped and closes the item. A later catalog run does not open it again; Reopen puts it back in the queue.';
    case 'guard':
      return aboutPrice(item)
        ? `Rejecting keeps the stored price and closes this item. ${run} that reads the refused price again opens a new item.`
        : `Rejecting closes this item and writes nothing: the catalog keeps what it has. ${run} that trips the guard again opens a new item.`;
    case 'hold': case 'tie': case 'probe': case 'conflict':
      return 'Dismissing closes this item as rejected and changes nothing else. bobr opens a new item when it sees the same cause again.';
    default:
      return 'Rejecting closes this item and changes nothing else.';
  }
}

// RATES are the rates of a price a held price's details carry (core.Price), each per 1M tokens or per unit.
const RATES = ['input', 'output', 'cache_read', 'cache_write', 'cache_write_long', 'reasoning', 'audio_input', 'audio_output',
  'image_input', 'image_output', 'per_unit'];
const CHANGE = /would change from (\S+) to (\S+?):/g;

// priceJump is how many times a guard item would change a price, a fall counted as a rise: 3 to 3000 and 3000 to 3
// are both 1000. A held price's details hold the stored price and the one the run read; any other price guard says
// the two numbers in its text ("... price.input would change from 3 to 3000: more than 3x"). The largest move of
// any rate counts. 1 for an item that changes no price, and for a price from or to nothing.
export function priceJump(item: ReviewItem): number {
  if (item.kind !== 'guard') return 1;
  const d = detailsOf(item);
  const times = (a: unknown, b: unknown) => {
    const [x, y] = [Number(a), Number(b)];
    return x > 0 && y > 0 ? Math.max(x / y, y / x) : 1;
  };
  const rates = (v: unknown) => (typeof v === 'object' && v !== null ? (v as Record<string, unknown>) : {});
  const [stored, read] = [rates(d.stored), rates(d.price)];
  const held = RATES.map((k) => times(stored[k], read[k]));
  const said = typeof d.text === 'string' ? [...d.text.matchAll(CHANGE)].map((m) => times(m[1], m[2])) : [];
  return Math.max(1, ...held, ...said);
}

// GUARDED is the price move past which the form that skips the guard warns.
export const GUARDED = 10;

// guarded: accepting the item would move a price more than GUARDED times. The form that skips the guard warns
// first; the row outlines the action that keeps the stored price, as every guard item's row does.
// The margin is for a ratio of two decimals: 24 / 2.4 is a hair over 10, and is not "more than 10 times".
export const guarded = (item: ReviewItem): boolean => priceJump(item) > GUARDED * (1 + 1e-9);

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

const KIND_WORDS: Record<string, string> = {
  unmatched: 'No catalog match', conflict: 'Sources disagree', tie: 'Versions tie', hold: 'Family held', probe: 'Test calls fail',
  guard: 'Source to check',
};

// kindWords names a kind, in a row's last line and in the filter; a kind it does not know stays as it is.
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

// daysTone is amber under a month: a model that retires soon is a warning, however soon. Red is for what fails,
// and nothing has failed yet.
export function daysTone(days: number): 'warn' | 'none' {
  return days < 31 ? 'warn' : 'none';
}

// soonWords says a retiring row's mark in words: the week and the month are told apart here, not by color.
export function soonWords(days: number): string {
  if (days < 8) return 'Retires within a week';
  if (days < 31) return 'Retires within a month';
  return 'Retires in more than a month';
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

// NameKind is what a name in an item's sentence is: a thing with a page (a vendor, a family, a model of the project,
// a catalog identity), an id with no page (a vendor's id, an offer, a model named without its lab), or a word (a
// catalog source's name).
export type NameKind = 'vendor' | 'family' | 'model' | 'catalog' | 'id' | 'word';

// kindsOfItem is each name an item's details hold, with what it is. The sentence comes from the server, so only the
// item's own details say what is a name.
export function kindsOfItem(item: ReviewItem): Map<string, NameKind> {
  const d = detailsOf(item);
  const names = new Map<string, NameKind>();
  const put = (v: unknown, kind: NameKind | ((s: string) => NameKind)) => {
    if (typeof v === 'string' && v && !names.has(v)) names.set(v, typeof kind === 'function' ? kind(v) : kind);
  };
  put(d.vendor, 'vendor');
  put(d.family, 'family');
  put(d.current, 'model');
  // A catalog identity is lab/model (acme/swift-4); a model named without its lab has no catalog page.
  for (const k of ['model', 'identity', 'kept', 'refused']) put(d[k], (s) => (s.includes('/') ? 'catalog' : 'id'));
  put(d.id, 'id');
  put(d.source, 'word');
  put(d.offer, 'id');
  // A conflict's subject is offer:<offer>, a price guard's <source>:offer:<offer> <price>.
  put(/^(?:[^:\s]+:)?offer:(\S+)/.exec(item.subject)?.[1], 'id');
  return names;
}

// namesOfItem is each name an item's details hold, with its page when it has one. A vendor, a family, a catalog
// identity and the family's current model link there; a vendor's id, an offer, a source and a model named without
// its lab have no page.
export function namesOfItem(item: ReviewItem): Map<string, string | undefined> {
  return new Map([...kindsOfItem(item)].map(([name, kind]) => [name, kind === 'id' || kind === 'word' ? undefined : entityHref(kind, name)]));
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
