// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budgets screen's types and pure rules: a budget's scope and window in words, its amounts in
// its metric, its badge, the alert ticks on its bar, the order of the list, the form's check and what it
// writes for When it is spent, what starts a recount, and the whole budget in words.
import type { components } from '../../api/schema';
import { sameMoment, zoneOf } from '../../lib/days';
import { count, dateShort, money, timeOfDay, tokens } from '../../lib/format';
import { patch, specKey } from '../../lib/objects';

type S = components['schemas'];
export type BudgetSpec = S['BudgetSpec'];
export type BudgetScope = S['BudgetScope'];
export type BudgetMetric = S['BudgetMetric'];
export type BudgetLevel = S['BudgetLevel'];
export type BudgetStatus = S['BudgetStatus'];
export type BudgetList = S['BudgetList'];
export type BudgetPreview = S['BudgetPreview'];
export type BudgetPreviewWindow = S['BudgetPreviewWindow'];
export type BudgetPreviewBucket = S['BudgetPreviewBucket'];
export type BudgetExemption = S['BudgetExemption'];
export type BudgetRecountResult = S['BudgetRecountResult'];

const SCOPE_FIELDS: (keyof BudgetScope)[] = ['vendor', 'model', 'group', 'operation', 'tenant', 'caller', 'payer'];

// ScopePart is one part of what a budget counts: its kind in words ("vendor", "not tenant", "each tenant",
// "everything") and the names it lists, with the field they name.
export interface ScopePart { kind: string; names: string[]; field?: keyof BudgetScope }

// scopeParts is what a budget counts, part by part: what it matches, what it leaves out, how it splits.
export function scopeParts(spec: BudgetSpec): ScopePart[] {
  const parts: ScopePart[] = [];
  for (const f of SCOPE_FIELDS) {
    const v = spec.match?.[f];
    if (v?.length) parts.push({ kind: f, names: v, field: f });
  }
  for (const f of SCOPE_FIELDS) {
    const v = spec.exclude?.[f];
    if (v?.length) parts.push({ kind: `not ${f}`, names: v, field: f });
  }
  if (spec.split_by?.length) parts.push({ kind: `each ${spec.split_by.join(' and ')}`, names: [] });
  return parts.length ? parts : [{ kind: 'everything', names: [] }];
}

// scopeWords is what a budget counts, in words: "vendor fake-a, not tenant t-9, each tenant";
// "everything" when it names nothing.
export function scopeWords(spec: BudgetSpec): string {
  return scopeParts(spec).map((p) => (p.names.length ? `${p.kind} ${p.names.join(' or ')}` : p.kind)).join(', ');
}

// dayIn is the date iso falls on in timeZone, "Nov 1". A budget's windows start at 00:00 in its own
// time zone, so their dates read there, not in the viewer's; a zone the browser does not know reads as UTC.
export function dayIn(iso: string, timeZone: string | undefined): string {
  const opts: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric' };
  try {
    return new Intl.DateTimeFormat('en-US', { ...opts, timeZone: timeZone || 'UTC' }).format(new Date(iso));
  } catch {
    return new Intl.DateTimeFormat('en-US', { ...opts, timeZone: 'UTC' }).format(new Date(iso));
  }
}

// The day helpers live in lib/days, for every form that picks a day; budgets re-exports them.
export { dayKeyIn, sameMoment, zoneMidnight } from '../../lib/days';

// windowWords is "day", "week", "month" or "total since Nov 1", with the time zone when it is not UTC.
export function windowWords(spec: BudgetSpec): string {
  const w = spec.window || 'month';
  const words = w === 'total' ? (spec.starts_at ? `total since ${dayIn(spec.starts_at, spec.timezone)}` : 'total') : w;
  return spec.timezone && spec.timezone !== 'UTC' ? `${words}, ${spec.timezone}` : words;
}

// windowLine is the window under a budget's scope on the list: "Each month", "Total since Nov 1", with the
// time zone when it is not UTC: "Each day, Europe/Berlin".
export function windowLine(spec: BudgetSpec): string {
  const w = windowWords(spec);
  return (spec.window || 'month') === 'total' ? w.charAt(0).toUpperCase() + w.slice(1) : `Each ${w}`;
}

// windowLines is a budget's window as a list draws it: how often it starts again, and on a small line under it
// when it does next, on the budget's own clock ("Each month" over "Resets Jan 1"). A total never starts again and
// says since when it counts ("Total" over "Since Nov 1"). zone is the time zone when it is not UTC: a wide row
// leaves it to the tooltip (title, which says all of it) and a phone row, which has no tooltip, writes it.
export function windowLines(b: Pick<BudgetStatus, 'spec' | 'resets_at'>): { words: string; zone: string; when: string; title: string } {
  const s = b.spec;
  const zone = s.timezone && s.timezone !== 'UTC' ? s.timezone : '';
  if ((s.window || 'month') === 'total') {
    return { words: 'Total', zone, when: s.starts_at ? `Since ${dayIn(s.starts_at, s.timezone)}` : '', title: windowLine(s) };
  }
  const when = b.resets_at ? `Resets ${dayIn(b.resets_at, s.timezone)}` : '';
  return { words: `Each ${s.window || 'month'}`, zone, when, title: when ? `${windowLine(s)}. ${when}.` : windowLine(s) };
}

// amount is n in the metric's unit: dollars (the default), tokens or calls.
export function amount(metric: BudgetMetric | undefined, n: number): string {
  if (metric === 'tokens') return tokens(n);
  if (metric === 'calls') return count(n);
  return money(n);
}

// unit is the word after an amount: none for dollars.
export function unit(metric: BudgetMetric | undefined): string {
  return metric === 'tokens' ? ' tokens' : metric === 'calls' ? ' calls' : '';
}

// usedWord is the word over what a budget took so far: dollars are spent, calls and tokens are used.
export function usedWord(metric: BudgetMetric | undefined): 'Spent' | 'Used' {
  return metric === 'calls' || metric === 'tokens' ? 'Used' : 'Spent';
}

export type Badge = 'hard' | 'soft' | 'observe';

// badge is what a budget does when spent: observe only alerts, hard blocks, soft moves calls on.
export function badge(spec: BudgetSpec): Badge {
  if (spec.mode === 'observe') return 'observe';
  return spec.hard ? 'hard' : 'soft';
}

// blockedCallers are the callers a spent hard budget that counts only their calls blocks now: a quota on a key,
// an agent or a person. None for any other budget, and the line under its bar is then left out.
export function blockedCallers(b: BudgetStatus): string[] {
  const s = b.spec;
  if (!blocks(s) || (b.state !== 'exhausted' && b.state !== 'over')) return [];
  const others = SCOPE_FIELDS.some((f) => (f !== 'caller' && s.match?.[f]?.length) || s.exclude?.[f]?.length);
  return others || s.split_by?.length ? [] : (s.match?.caller ?? []);
}

// ticks are the shares of the limit that alert; an empty list means [0.8].
export function ticks(spec: BudgetSpec): number[] {
  return spec.alert_at?.length ? spec.alert_at : [0.8];
}

// OVER_MOST is how far past its limit a bar still grows: four times the limit. Past that the limit would sit in
// the bar's first quarter and its alert marks on top of each other.
const OVER_MOST = 4;

// barScale is what the whole of a budget's bar stands for, as a share of the limit: the limit itself until it is
// passed, then what was used, so a bar past full is still full and the limit's mark moves in from its end: at 103%
// it sits just short of the end, at 130% a quarter in. The alert marks move with it.
export function barScale(used: number): number {
  return used > 1 ? Math.min(used, OVER_MOST) : 1;
}

// blocks says whether a spent budget refuses the calls it counts: a hard budget with no cheaper model of its own to
// switch to. A soft budget moves a call to another vendor or lets it go over, an observe one never changes a call,
// and a hard one with switch_to runs the call on that model (docs/budgets.md, "What happens as a bucket fills").
export const blocks = (s: BudgetSpec): boolean => badge(s) === 'hard' && !s.switch_to;

// fillTone is the bar's color: plain below the first tick, amber from it, and once spent red for a budget that
// blocks and amber for one that does not. With state, the server's word for the row, the color is the state's, so a
// bar never disagrees with the mark beside it: a bucket exactly at its alert mark is "alert" there while its share,
// 2.4 of 3, is a hair under 0.8 in floating point. Catching up says nothing of how far the row is, so the share
// decides it, as it does with no state.
export function fillTone(used: number, at: number[], blocking = true, state?: BudgetLevel): '' | 'warn' | 'fail' {
  if (state === 'exhausted' || state === 'over') return blocking ? 'fail' : 'warn';
  if (state === 'alert') return 'warn';
  if (state === 'ok') return '';
  if (used >= 1) return blocking ? 'fail' : 'warn';
  return used >= Math.min(...at) ? 'warn' : '';
}

// ShownState is a budget's or a bucket's state as the app shows it. The server's exhausted and over read blocking
// for a budget that blocks and over for any other; counting (its window being counted again) reads catching up.
export type ShownState = 'blocking' | 'over' | 'alert' | 'counting' | 'ok';

// SHOWN is every shown state, worst first: the order of the filter and of the list.
export const SHOWN: ShownState[] = ['blocking', 'over', 'alert', 'counting', 'ok'];

export function shownState(spec: BudgetSpec, state: BudgetLevel): ShownState {
  if (state === 'exhausted' || state === 'over') return blocks(spec) ? 'blocking' : 'over';
  return state;
}

// stateFilter is the filter an address asks for: a shown state, or all. An address from before the shown states,
// ?state=exhausted, opens the filter that now holds the budgets the server calls exhausted: Blocking when one of them
// blocks, else Over.
export function stateFilter(param: string | null, list: BudgetStatus[]): 'all' | ShownState {
  if ((SHOWN as string[]).includes(param ?? '')) return param as ShownState;
  if (param === 'exhausted') return list.some((b) => b.state === 'exhausted' && blocks(b.spec)) ? 'blocking' : 'over';
  return 'all';
}

// STATE_WORDS is a state in the State column, STATE_LABEL the same in the filter, and STATE_SENTENCE what it means,
// one sentence under the list for each state the list shows.
export const STATE_WORDS: Record<ShownState, string> = {
  blocking: 'blocking', over: 'over, not blocking', alert: 'alert', counting: 'catching up', ok: 'ok',
};
export const STATE_LABEL: Record<ShownState, string> = { blocking: 'Blocking', over: 'Over', alert: 'Alert', counting: 'Catching up', ok: 'OK' };
export const STATE_SENTENCE: Record<ShownState, string> = {
  blocking: 'Blocking: spent, and a call it counts is refused when no vendor it leaves open and no cheaper model can take it.',
  over: 'Over, not blocking: spent, but its calls still go through, on another vendor, on a cheaper model or past the limit.',
  alert: 'Alert: past an alert mark, still under the limit.',
  counting: 'Catching up: bobr is adding up the calls already made in its window, after the budget was made or what it counts changed; calls go through meanwhile.',
  ok: 'OK: under its first alert mark.',
};

// shownTone is the dot of a shown state: red only for blocking.
export function shownTone(s: ShownState): 'ok' | 'warn' | 'fail' {
  return s === 'blocking' ? 'fail' : s === 'ok' ? 'ok' : 'warn';
}

// sortBudgets orders by the state shown, worst first (blocking, over, alert, catching up, ok), then by the used
// share, highest first, then by name.
export function sortBudgets(list: BudgetStatus[]): BudgetStatus[] {
  const rank = (b: BudgetStatus) => SHOWN.indexOf(shownState(b.spec, b.state));
  return [...list].sort((a, b) => rank(a) - rank(b) || b.used - a.used || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}

// bucketTotal is how many buckets a budget has, the sum of its bucket_counts.
export function bucketTotal(counts: Record<string, number>): number {
  return Object.values(counts).reduce((s, n) => s + n, 0);
}

// spentIn is n in the metric's unit with its word: "$4.10", "9 calls", "1 call", "2,000,000 tokens". A count is written
// in full, never "2M", so the amounts on a list read alike.
function spentIn(metric: BudgetMetric | undefined, n: number): string {
  if (metric === 'calls') return `${count(n)} ${n === 1 ? 'call' : 'calls'}`;
  if (metric === 'tokens') return `${count(n)} ${n === 1 ? 'token' : 'tokens'}`;
  return money(n);
}

// limitIn is a limit after "of" or before "each": "$5.00", "7", "2,000,000".
const limitIn = (metric: BudgetMetric | undefined, n: number) => (metric === 'calls' || metric === 'tokens' ? count(n) : money(n));

// bucketsWord names a split budget's buckets by what it splits by when that is one thing ("tenant", "tenants"), and
// "bucket" or "buckets" when it splits by two.
function bucketsWord(split: string[], n: number): string {
  const one = split.length === 1 ? split[0] : 'bucket';
  return n === 1 ? one : `${one}s`;
}

// usedText says what a budget spent: "$4.10 of $5.00", "9 calls of 7", "2,000,000 of 2,000,000 tokens", or for a split
// budget, whose spent is the sum of its buckets, "$9.60 across 5 tenants, $3.00 each".
export function usedText(b: BudgetStatus): string {
  const m = b.spec.metric;
  const split = b.spec.split_by ?? [];
  if (split.length) {
    const n = bucketTotal(b.bucket_counts);
    return `${spentIn(m, b.spent)} across ${count(n)} ${bucketsWord(split, n)}, ${limitIn(m, b.limit)} each`;
  }
  if (m === 'tokens') return `${count(b.spent)} of ${count(b.limit)} tokens`;
  return `${spentIn(m, b.spent)} of ${limitIn(m, b.limit)}`;
}

// afterLimitText says what the calls after the limit would have done under spec.
export function afterLimitText(spec: BudgetSpec, n: number): string {
  const calls = n === 1 ? '1 call' : `${count(n)} calls`;
  if (spec.mode === 'observe') return `${calls} would have gone over`;
  if (spec.switch_to) return `${calls} would have run on ${spec.switch_to}`;
  if (spec.hard) return `${calls} would have been blocked`;
  return `${calls} would have moved to another vendor or gone over`;
}

const CURRENT: Record<string, [string, string]> = {
  day: ['Today so far', 'Yesterday'],
  week: ['This week so far', 'Last week'],
  month: ['This month so far', 'Last month'],
};

// windowTitle names a preview window: the current one first, then the previous one; a total
// window, which has no name, by its dates in the budget's time zone.
export function windowTitle(spec: BudgetSpec, w: BudgetPreviewWindow, index: number): string {
  const names = CURRENT[spec.window || 'month'];
  if (names && index < 2) return names[index];
  const tz = spec.timezone;
  return w.end ? `${dayIn(w.start, tz)} - ${dayIn(w.end, tz)}` : `Since ${dayIn(w.start, tz)}`;
}

// dateTime is "Nov 23, 14:03", in local time.
export function dateTime(iso: string): string {
  return `${dateShort(iso)}, ${timeOfDay(iso).slice(0, 5)}`;
}

// dateTimeYear is dateTime with the year when it is not now's: "Jan 1, 2020, 00:00".
export function dateTimeYear(iso: string, now: Date): string {
  const year = new Date(iso).getFullYear();
  return year === now.getFullYear() ? dateTime(iso) : `${dateShort(iso)}, ${year}, ${timeOfDay(iso).slice(0, 5)}`;
}

// SCOPE_ORDER is the order the form and its check name a scope's fields in.
export const SCOPE_ORDER: (keyof BudgetScope)[] = ['operation', 'group', 'model', 'vendor', 'tenant', 'caller', 'payer'];

// PAYER_WORDS says who paid for a call, for the payer values operator and tenant.
export const PAYER_WORDS: Record<string, string> = { operator: 'your own vendor keys', tenant: "a tenant's own key" };
const payerWords = (v: string[], join: string) => v.map((p) => PAYER_WORDS[p] ?? p).join(join);

// soFar is what a recount counts again: "today so far", "this week so far", "this month so far" or
// "everything since Nov 1".
export function soFar(spec: BudgetSpec): string {
  switch (spec.window || 'month') {
    case 'day':
      return 'today so far';
    case 'week':
      return 'this week so far';
    case 'total':
      return spec.starts_at ? `everything since ${dayIn(spec.starts_at, spec.timezone)}` : 'everything so far';
    default:
      return 'this month so far';
  }
}

// RECOUNT_WORDS are the fields whose change starts a recount (docs/budgets.md, "Write a budget"), with
// what a change to them is called.
const RECOUNT_WORDS: [(keyof BudgetSpec)[], string][] = [
  [['match', 'exclude', 'split_by'], 'what it counts'],
  [['metric'], 'what it counts in'],
  [['window'], 'the window'],
  [['starts_at'], 'the start date'],
  [['timezone'], 'the time zone'],
  [['exempt'], 'the exemptions'],
  [['former_names'], 'the former names'],
];

// recountWhy names what changed from before to after that starts a recount, "The window and the time
// zone changed", or is undefined when nothing did. starts_at compares as a moment.
export function recountWhy(before: BudgetSpec | undefined, after: BudgetSpec): string | undefined {
  if (!before) return undefined;
  const same = (k: keyof BudgetSpec) => (k === 'starts_at' ? sameMoment(before[k], after[k]) : specKey(before[k] ?? null) === specKey(after[k] ?? null));
  const parts = RECOUNT_WORDS.filter(([keys]) => !keys.every(same)).map(([, w]) => w);
  if (!parts.length) return undefined;
  const text = parts.length === 1 ? parts[0] : `${parts.slice(0, -1).join(', ')} and ${parts.at(-1)}`;
  return `${text[0].toUpperCase()}${text.slice(1)} changed`;
}

// recounts says whether saving after over before starts a recount. A new budget counts from the log too.
export function recounts(before: BudgetSpec | undefined, after: BudgetSpec): boolean {
  return !before || recountWhy(before, after) !== undefined;
}

// share is an alert share as a percent with no needless decimals: 0.8 is "80%", 0.075 "7.5%".
export function share(f: number): string {
  return `${Number((f * 100).toFixed(1))}%`;
}

// BudgetProblem is one problem the form's check finds: its message, and the data-field of the form's
// field it is about. It is the shape the object editor's Problem takes for a field.
export interface BudgetProblem { field: string; message: string }

// budgetProblem is the form's own check before the dry run, the first problem it finds, with the
// data-field of the form's field it is about: limit, match, exclude, starts_at, bucket_limits, notify, switch (the
// cheaper model's switch), switch_to (its model) or exempt. stored is the saved spec: an exemption it holds may have ended, as the server allows.
// channels are the names of the settings' notification channels, undefined until they are read: a name in
// notify that is none of them is refused, as the alert form refuses it, since the server takes any name and
// the budget's alerts would go nowhere.
export function budgetProblem(spec: BudgetSpec, stored?: BudgetSpec, now = new Date(), channels?: string[]): BudgetProblem | undefined {
  if (!(typeof spec.limit === 'number' && spec.limit > 0)) return { field: 'limit', message: 'Enter a limit above 0.' };
  for (const [field, scope] of [['match', spec.match], ['exclude', spec.exclude]] as const) {
    for (const f of SCOPE_ORDER) {
      const v = scope?.[f];
      if (v && !v.length) {
        return { field, message: `Pick at least one ${f === 'payer' ? 'payer' : f} on each line, or remove the line.` };
      }
    }
  }
  for (const f of SCOPE_ORDER) {
    const out = new Set<string>(spec.exclude?.[f] ?? []);
    const both = (spec.match?.[f] ?? []).find((v: string) => out.has(v));
    if (both !== undefined) {
      const name = f === 'payer' ? `Paid with ${PAYER_WORDS[both] ?? both}` : both;
      return { field: 'exclude', message: `${name} is both counted and left out. Remove it from one of the two.` };
    }
  }
  if (spec.window === 'total' && !spec.starts_at) return { field: 'starts_at', message: 'Pick the day it starts counting from.' };
  const own = Object.values(spec.bucket_limits ?? {});
  if (own.length && spec.split_by?.length !== 1) {
    return { field: 'bucket_limits', message: 'Own limits need the budget to count separately for exactly one thing.' };
  }
  if (own.some((n) => !(n > 0))) return { field: 'bucket_limits', message: 'Each own limit needs an amount above 0.' };
  const missing = channels && (spec.notify ?? []).find((n) => !channels.includes(n));
  if (missing !== undefined) return { field: 'notify', message: `No channel named ${missing}. Add it under Settings > Notifications > Channels first.` };
  if (spec.switch_to !== undefined) {
    // A cheaper model the budget cannot have comes first: picking one would not help.
    const sw = switchAllowed(spec);
    if (!sw.ok) {
      const message = spec.mode === 'observe'
        ? 'Watch only never changes a call, so it runs none on a cheaper model.'
        : "A budget that counts by vendor or payer can't run calls on a cheaper model.";
      return { field: 'switch', message: `${message} Turn it off under When it is spent.` };
    }
    if (spec.switch_to === '') return { field: 'switch_to', message: 'Pick the model calls run on.' };
  }
  // An entry of an odd shape (written through the API) reads as one with no model or no date. The field is the
  // row's models or its day, exempt.<i>.models or exempt.<i>.until, so the form focuses that row.
  const exempt = Array.isArray(spec.exempt) ? spec.exempt : [];
  const needs = 'Each exemption needs at least one model and a date.';
  for (const [i, e] of exempt.entries()) {
    if (!Array.isArray(e?.models) || !e.models.length) return { field: `exempt.${i}.models`, message: needs };
    if (typeof e.until !== 'string' || Number.isNaN(Date.parse(e.until))) return { field: `exempt.${i}.until`, message: needs };
  }
  // The server takes an entry that has begun only when the stored budget holds the same one.
  const begun = exempt.findIndex((e) => Date.parse(e.until) <= now.getTime() && !holdsExemption(stored, e));
  if (begun >= 0) return { field: `exempt.${begun}.until`, message: "An exemption's date must be after today." };
  return undefined;
}

// sameExemption says whether a and b list the same models, in any order, until the same moment, as the
// server compares them.
export function sameExemption(a: BudgetExemption, b: BudgetExemption): boolean {
  const sorted = (e: BudgetExemption) => specKey([...(e.models ?? [])].sort());
  return sameMoment(a.until, b.until) && !Number.isNaN(Date.parse(a.until)) && sorted(a) === sorted(b);
}

// holdsExemption is the stored spec's entry equal to e, if it holds one.
export function holdsExemption(stored: BudgetSpec | undefined, e: BudgetExemption): BudgetExemption | undefined {
  return stored?.exempt?.find((x) => sameExemption(x, e));
}

// exemptState says whether an exemption still keeps its models out: Active until its moment, Ended from it.
export function exemptState(entry: BudgetExemption, now: Date): 'Active' | 'Ended' {
  return Date.parse(entry.until) > now.getTime() ? 'Active' : 'Ended';
}

// setWhenSpent is spec with what it does when spent set to choice, changing only what it must. Watch only
// (observe) drops hard and switch_to, which the server refuses with it. Reroute (soft) and Block (hard)
// drop mode only when it is observe, so a spec that names enforce keeps it; Reroute drops a hard that is true.
// Back on the stored budget's choice, mode and hard read as stored, so a round trip through another choice
// writes nothing: a stored enforce or hard: false comes back.
export function setWhenSpent(spec: BudgetSpec, choice: Badge, stored?: BudgetSpec): BudgetSpec {
  if (stored && badge(stored) === choice) {
    return patch(spec, { mode: stored.mode, hard: stored.hard, ...(choice === 'observe' ? { switch_to: undefined } : {}) });
  }
  if (choice === 'observe') return patch(spec, { mode: 'observe', hard: undefined, switch_to: undefined });
  const mode = spec.mode === 'observe' ? undefined : spec.mode;
  if (choice === 'hard') return patch(spec, { mode, hard: true });
  return patch(spec, { mode, hard: spec.hard ? undefined : spec.hard });
}

const NOT_WATCHING = 'Not with Watch only: it never changes a call.';
const NOT_VENDOR = 'Not when the budget counts by vendor or payer: the cheaper model could run on any vendor.';

// switchAllowed says whether the budget may run calls on a cheaper model (switch_to), and why not, as the
// server rules: never in observe mode, nor on a budget that names a vendor or a payer or splits by vendor.
export function switchAllowed(spec: BudgetSpec): { ok: true } | { ok: false; why: string } {
  if (spec.mode === 'observe') return { ok: false, why: NOT_WATCHING };
  const names = (s: BudgetScope | undefined) => !!(s?.vendor?.length || s?.payer?.length);
  if (names(spec.match) || names(spec.exclude) || spec.split_by?.includes('vendor')) return { ok: false, why: NOT_VENDOR };
  return { ok: true };
}

// list joins words as a sentence does: "a", "a and b", "a, b and c".
function list(words: string[]): string {
  return words.length < 2 ? words.join('') : `${words.slice(0, -1).join(', ')} and ${words.at(-1)}`;
}

// dayWords is the day iso falls on in timeZone, "Nov 1", with the year when it is not now's there: "Jan 1, 2099".
function dayWords(iso: string, timeZone: string | undefined, now: Date): string {
  const tz = zoneOf(timeZone);
  const year = (d: Date) => new Intl.DateTimeFormat('en-US', { year: 'numeric', timeZone: tz }).format(d);
  const at = new Date(iso);
  const opts: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric', timeZone: tz, ...(year(at) === year(now) ? {} : { year: 'numeric' }) };
  return new Intl.DateTimeFormat('en-US', opts).format(at);
}

// scopeSentence is one scope in words, its lines joined with "and": "operation support.reply and calls paid with a tenant's own key".
function scopeSentence(scope: BudgetScope | undefined): string {
  return SCOPE_ORDER.flatMap((f) => {
    const v = scope?.[f];
    if (!v?.length) return [];
    return f === 'payer' ? [`calls paid with ${payerWords(v, ' or ')}`] : [`${f} ${v.join(' or ')}`];
  }).join(' and ');
}

const METRIC_NOUN: Record<string, string> = { usd: 'spend', tokens: 'tokens', calls: 'calls' };
const PER_WINDOW: Record<string, string> = { day: 'a day', week: 'a week', month: 'a month' };

// inWords is the whole budget in a few sentences, as the form's In words box says it: what it caps and at
// what, its own limits, the time zone its windows start in, its alerts, what it does when spent and when
// bobr can't read it, and the exemptions still active. now dates the exemptions.
export function inWords(spec: BudgetSpec, now = new Date()): string {
  const out: string[] = [];
  const m = spec.metric ?? 'usd';
  const w = spec.window ?? 'month';
  const amt = (n: number) => `${amount(m, n)}${unit(m)}`;
  const counts = scopeSentence(spec.match) || 'every call in the project';
  const leaves = scopeSentence(spec.exclude);
  const per = w === 'total' ? `in total${spec.starts_at && !Number.isNaN(Date.parse(spec.starts_at)) ? ` from ${dayWords(spec.starts_at, spec.timezone, now)}` : ''}` : PER_WINDOW[w] ?? w;
  const at = typeof spec.limit === 'number' && spec.limit > 0 ? ` at ${amt(spec.limit)} ${per}` : ' (no limit yet)';
  const split = spec.split_by?.length ? `, for each ${spec.split_by.join(' and ')} on its own` : '';
  out.push(`Caps ${METRIC_NOUN[m] ?? m} on ${counts}${leaves ? `, leaving out ${leaves}` : ''}${at}${split}.`);
  const own = spec.split_by?.length === 1 ? Object.entries(spec.bucket_limits ?? {}).filter(([, n]) => n > 0) : [];
  if (own.length) out.push(`${own.map(([v, n]) => `${v} gets ${amt(n)}`).join(', ')}.`);
  if (w !== 'total' && spec.timezone && spec.timezone !== 'UTC') out.push(`Each ${w} starts at 00:00 ${spec.timezone} time.`);
  const to = spec.notify?.length ? `on ${list(spec.notify)}` : 'in bobr only';
  out.push(`Alerts at ${list([...ticks(spec)].sort((a, b) => a - b).map(share))}, ${to}.`);
  const model = spec.switch_to;
  if (spec.mode === 'observe') out.push('Only watches: it never changes a call.');
  else if (spec.hard) out.push(model ? `When spent, runs calls on ${model} instead of blocking them.` : 'Blocks calls when spent.');
  else out.push(model ? `When spent, moves calls to another vendor, then runs them on ${model}.` : 'When spent, moves calls to another vendor, or lets them through with an alert.');
  if (spec.mode !== 'observe' && (spec.fail === 'open' || spec.fail === 'closed')) {
    out.push(spec.fail === 'open' ? "If bobr can't read it, calls go through." : "If bobr can't read it, calls are refused.");
  }
  for (const e of spec.exempt ?? []) {
    if (!e.models?.length || Number.isNaN(Date.parse(e.until)) || exemptState(e, now) === 'Ended') continue;
    out.push(`${list(e.models)} ${e.models.length > 1 ? "don't" : "doesn't"} count until ${dayWords(e.until, spec.timezone, now)}.`);
  }
  return out.join(' ');
}
