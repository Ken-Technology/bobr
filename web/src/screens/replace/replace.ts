// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Replace a model everywhere: the Replace page's address, the request it sends to POST /admin/v1/models/replace,
// and the words it shows each place in. The server plans everything (the places, the thinking level and vendor
// order each changed setting takes, the writes); this file builds the request and names what the answer says.
import { api } from '../../api/client';
import type { components } from '../../api/schema';
import type { ModelSpec, ThinkingLevel } from '../../api/types';
import { howMany, type SendOptions } from '../../lib/changeSets';
import { andList } from '../../lib/describeChange';
import { tokens } from '../../lib/format';
import { NAME, reloadKinds } from '../../lib/objects';
import { LEVEL_WORDS } from '../../ui/ThinkingSelect';
import { priceText } from '../registry/price';

type S = components['schemas'];
export type ReplaceRequest = S['ModelReplaceRequest'];
export type ReplaceResult = S['ModelReplaceResult'];
export type ModelFacts = S['ModelFacts'];
export type ReplaceRef = S['ReplaceRef'];

export interface ReplaceAddress { from: string[]; to?: string; vendor?: string; vendorModel?: string }

// replaceHref is the Replace page's address: #/replace?from=<a>[,<b>][&to=<model>][&vendor=<v>&vendor_model=<id>].
// A model name needs no escaping, so the names stay readable; a vendor's own id may hold anything.
export function replaceHref(o: { from: string[]; to?: string; vendor?: string; vendorModel?: string }): string {
  const q = [`from=${o.from.map(encodeURIComponent).join(',')}`];
  if (o.to) q.push(`to=${encodeURIComponent(o.to)}`);
  if (o.vendor && o.vendorModel) q.push(`vendor=${encodeURIComponent(o.vendor)}`, `vendor_model=${encodeURIComponent(o.vendorModel)}`);
  return `#/replace?${q.join('&')}`;
}

// parseReplace reads the address back; from loses empty and repeated names.
export function parseReplace(q: URLSearchParams): ReplaceAddress {
  const one = (k: string) => q.get(k)?.trim() || undefined;
  const from = [...new Set((q.get('from') ?? '').split(',').map((s) => s.trim()).filter(Boolean))];
  return { from, to: one('to'), vendor: one('vendor'), vendorModel: one('vendor_model') };
}

// proposedName is the new model the page starts on: to, else the vendor's id when it is a valid object name.
export function proposedName(a: ReplaceAddress): string | undefined {
  if (a.to) return a.to;
  return a.vendor && a.vendorModel && NAME.test(a.vendorModel) ? a.vendorModel : undefined;
}

// ReplaceChoice is what the person chose. ticked undefined is the listing: refs [] ticks no place, so the server
// answers every place and each problem, with no write a role check could refuse.
export interface ReplaceChoice {
  from: string[]; to: string; exists: boolean; vendor?: string; vendorModel?: string;
  ticked: ReadonlySet<string> | undefined; levels: Readonly<Record<string, ThinkingLevel>>;
}

// replaceBody is the request for a choice: the ticked place ids in order, a picked level only for a ticked place
// (the server refuses one elsewhere), and the vendor's id for a model the replace adds.
export function replaceBody(c: ReplaceChoice): ReplaceRequest {
  const body: ReplaceRequest = { from: c.from, to: c.to, refs: c.ticked ? [...c.ticked].sort() : [] };
  const thinking = Object.entries(c.levels).filter(([id]) => c.ticked?.has(id));
  if (thinking.length) body.thinking = Object.fromEntries(thinking);
  if (!c.exists && c.vendor && c.vendorModel) body.create = { vendor_models: { [c.vendor]: c.vendorModel } };
  return body;
}

// replaceModel is POST /admin/v1/models/replace; a real write reads every shared list it changed again.
export async function replaceModel(body: ReplaceRequest, o: SendOptions): Promise<ReplaceResult> {
  const res = await api.send<ReplaceResult>('POST', '/admin/v1/models/replace', body, { dryRun: o.dryRun, reason: o.reason, onBehalfOf: o.onBehalfOf });
  if (!o.dryRun) reloadKinds(res.changes.map((c) => c.kind));
  return res;
}

// startTicked is the places ticked first: the server's own rule (every place but an operation that takes its
// model from a default, which moves with that default), less each place the new model cannot take.
export function startTicked(refs: ReplaceRef[]): Set<string> {
  return new Set(refs.filter((r) => r.role !== 'follows' && !r.problem).map((r) => r.id));
}

// takesLevel is a place whose block the replace writes a thinking level into: a settings block's model, an
// operation that follows a default, a judge's own model (not a member of its panel).
export function takesLevel(r: ReplaceRef): boolean {
  return r.role === 'model' || r.role === 'follows' || (r.role === 'judge_model' && r.id.endsWith('#/model'));
}

// Place is what the helpers below read of a place: a dry run's ReplaceRef, or, before a pick, a where-used Reference.
export type Place = Pick<ReplaceRef, 'id' | 'kind' | 'name' | 'field' | 'role'>;

export interface PlaceGroup<T extends Place = ReplaceRef> { key: string; label: string; one: string; more: string; refs: T[] }

// GROUPS are the place groups in page order, by what holds the place.
const GROUPS: Omit<PlaceGroup, 'refs'>[] = [
  { key: 'operations', label: 'Operations', one: 'operation', more: 'operations' },
  { key: 'variants', label: 'Variants', one: 'variant', more: 'variants' },
  { key: 'overrides', label: 'Overrides', one: 'override', more: 'overrides' },
  { key: 'budgets', label: 'Budgets', one: 'budget', more: 'budgets' },
  { key: 'rate_limits', label: 'Rate limits', one: 'rate limit', more: 'rate limits' },
  { key: 'judges', label: 'Judges', one: 'judge', more: 'judges' },
  { key: 'groups', label: 'Group defaults', one: 'group default', more: 'group defaults' },
  { key: 'project', label: 'Project default', one: 'project default', more: 'project defaults' },
  { key: 'families', label: 'Families', one: 'family', more: 'families' },
  { key: 'other', label: 'Other places', one: 'other place', more: 'other places' },
];
const BY_KIND: Record<string, string> = {
  override: 'overrides', budget: 'budgets', rate_limit: 'rate_limits', judge: 'judges', group: 'groups', settings: 'project', family: 'families',
};

// groupOf is the group a place is listed under; a variant of an operation is a group of its own.
export function groupOf(r: Place): string {
  if (r.kind === 'operation') return r.id.includes('#/variants/') ? 'variants' : 'operations';
  return BY_KIND[r.kind] ?? 'other';
}

// placeGroups splits the places into their groups, in page order, each keeping the server's order.
export function placeGroups<T extends Place>(refs: T[]): PlaceGroup<T>[] {
  return GROUPS.map((g) => ({ ...g, refs: refs.filter((r) => groupOf(r) === g.key) })).filter((g) => g.refs.length > 0);
}

// placesText counts the ticked places by group: "2 operations, 1 variant and 1 budget".
export function placesText(groups: PlaceGroup[], ticked: ReadonlySet<string>): string {
  return andList(groups.map((g) => [g, g.refs.filter((r) => ticked.has(r.id)).length] as const)
    .filter(([, n]) => n > 0).map(([g, n]) => howMany(n, g.one, g.more)));
}

const WHERE: Record<string, string> = {
  budget_model: 'Its model once its budget runs out',
  budget_match: 'Counted by the budget',
  budget_exclude: 'Left out of the budget',
  budget_switch_to: 'Switched to when the budget runs out',
  budget_exempt: 'Exempt from the budget',
  rate_limit_match: 'Counted by the rate limit',
  rate_limit_exclude: 'Left out of the rate limit',
  family_current: "The family's current model",
  pick: 'Offered in its pick list',
};

// whereText says where a place is, in words, with object names in backticks.
export function whereText(r: Place): string {
  if (r.role === 'follows') {
    const g = /from group (\S+)$/.exec(r.field);
    return g ? `Takes its model from group \`${g[1]}\`` : 'Takes its model from the project default';
  }
  if (r.role === 'judge_model') return r.id.endsWith('#/model') ? 'The model the judge runs on' : "In the judge's panel";
  if (r.role === 'model') {
    if (r.kind === 'group') return 'Default for its operations';
    if (r.kind === 'settings') return 'Default for every operation';
    if (r.kind === 'override') return 'The model it sets';
    const v = /^variant (.+) model$/.exec(r.field);
    return v ? `Variant \`${v[1]}\`` : 'Its model';
  }
  return WHERE[r.role] ?? r.field.charAt(0).toUpperCase() + r.field.slice(1);
}

// noteText is a server note as a sentence: one that starts with a level ("minimal is not a level of ...") gets a
// capital; one that starts with a model's name keeps it as it is.
export function noteText(s: string): string {
  const first = s.split(' ', 1)[0];
  return Object.hasOwn(LEVEL_WORDS, first) ? LEVEL_WORDS[first] + s.slice(first.length) : s;
}

export interface FactRow { label: string; values: string[]; same: boolean }

// UNKNOWN are the values that say a fact is not known: two of them are not the same fact.
const UNKNOWN: ReadonlySet<string> = new Set(['Unknown', 'No price', 'No route']);

// factRows compare the old models and the new one: the prices their routes bill, context, thinking levels and route
// vendors by tier, in words. Two values the server does not know are never marked the same.
export function factRows(c: ReplaceResult['compare']): FactRow[] {
  const all = [...c.from, c.to];
  const row = (label: string, say: (m: ModelFacts) => string): FactRow => {
    const values = all.map(say);
    return { label, values, same: values.every((v) => v === values[0]) && !UNKNOWN.has(values[0]) };
  };
  return [
    row('Price per 1M tokens', (m) => priceText(m.prices, false)),
    row('Context', (m) => (m.context_window > 0 ? `${tokens(m.context_window)} tokens` : 'Unknown')),
    row('Thinking', (m) => (m.thinking_levels.length ? m.thinking_levels.map((l) => LEVEL_WORDS[l] ?? l).join(', ') : 'No thinking control')),
    row('Vendors', (m) => (m.tiers.length ? m.tiers.map((t) => t.map((v) => `\`${v}\``).join(', ')).join(' → ') : 'No route')),
  ];
}

// vendorsOf is a model's route vendors in route order, once each: the hint beside it in the picker.
export function vendorsOf(spec: ModelSpec): string[] {
  return [...new Set((spec.route ?? []).flatMap((t) => (t.vendors ?? []).map((v) => v.vendor)))];
}
