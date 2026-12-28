// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The registry screens' data and rules: the seven object lists, what an operation runs (the same
// merge the server does, computed here for reading only), the route a call runs on, and the
// lines a change shows.
import { ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { SETTING_KEYS, type SettingKey } from '../../lib/objects';
import { type LevelSource, levelsOf as modelLevels, type Refused } from '../../lib/thinking';
import { useApi } from '../../lib/useApi';
import type { Problem } from '../../ui/formContext';
import { LEVEL_WORDS } from '../../ui/ThinkingSelect';
import type {
  ApiObject, GroupSpec, ModelSpec, ObjectKind, OperationSpec, RouteVendor, Settings, SettingsSpec, ThinkingLevel, Tier, Variant,
} from '../../api/types';

// The change helpers live in lib/objects.ts, beside the object editor; they are exported here too.
export {
  changedPaths, changeLines, editRole, headerProblem, NAME, type PathChange, priceUsd, SETTING_KEYS, type SettingKey, valueText,
} from '../../lib/objects';

export interface Registry {
  operations: ApiObject[];
  models: ApiObject[];
  vendors: ApiObject[];
  groups: ApiObject[];
  overrides: ApiObject[];
  families: ApiObject[];
  settings?: ApiObject; // the "project" settings object, when it exists
  loading: boolean; // true until every list has answered
  error?: unknown; // the first list request that failed
  reload(): void;
}

const path = (kind: ObjectKind) => `/admin/v1/objects/${kind}`;

// useRegistry reads the seven object lists. It keeps what it has while it reloads.
export function useRegistry(): Registry {
  const lists = {
    operations: useApi<ApiObject[]>(path('operation')),
    models: useApi<ApiObject[]>(path('model')),
    vendors: useApi<ApiObject[]>(path('vendor')),
    groups: useApi<ApiObject[]>(path('group')),
    overrides: useApi<ApiObject[]>(path('override')),
    families: useApi<ApiObject[]>(path('family')),
    settings: useApi<ApiObject[]>(path('settings')),
  };
  const all = Object.values(lists);
  return {
    operations: lists.operations.data ?? [],
    models: lists.models.data ?? [],
    vendors: lists.vendors.data ?? [],
    groups: lists.groups.data ?? [],
    overrides: lists.overrides.data ?? [],
    families: lists.families.data ?? [],
    settings: lists.settings.data?.find((o) => o.name === 'project'),
    loading: all.some((l) => l.data === undefined && l.error === undefined),
    error: all.find((l) => l.error !== undefined)?.error,
    reload: () => all.forEach((l) => l.reload()),
  };
}

// specOf is an object's spec as its kind's type; {} for no object.
export function specOf<T>(o: ApiObject | undefined): T {
  return (o?.spec ?? {}) as unknown as T;
}

// byName finds the object called name in list.
export function byName(list: ApiObject[], name: string | undefined): ApiObject | undefined {
  return name === undefined ? undefined : list.find((o) => o.name === name);
}

// Served is what a model setting runs, as the server resolves it. A family name runs the family's
// current model, whose spec then carries the family's name; a model name runs that model. model
// is the name of the model that runs; spec is undefined when no such model is in the registry.
export interface Served { model?: string; family?: string; spec?: ModelSpec }

// served resolves the model setting name: a family in r.families runs its current model.
export function served(r: Pick<Registry, 'models' | 'families'>, name: string | undefined): Served {
  const family = byName(r.families, name);
  if (family) {
    const current = specOf<components['schemas']['FamilySpec']>(family).current;
    const o = byName(r.models, current);
    return { model: current, family: family.name, spec: o ? { ...specOf<ModelSpec>(o), family: family.name } : undefined };
  }
  const o = byName(r.models, name);
  return { model: name, spec: o ? specOf<ModelSpec>(o) : undefined };
}

// levelSource is the registry as the thinking refusal rule reads it (lib/thinking operationRefusals).
export function levelSource(r: Registry): LevelSource {
  return {
    group: (name) => specOf<GroupSpec>(byName(r.groups, name)).settings,
    defaults: () => (r.settings ? specOf<SettingsSpec>(r.settings).defaults : undefined),
    levels: (name) => {
      const s = served(r, name);
      return s.spec && s.model ? { model: s.model, family: s.family, levels: modelLevels(s.spec) } : undefined;
    },
    operation: (name) => {
      const o = byName(r.operations, name);
      return o && specOf<OperationSpec>(o);
    },
  };
}

const orWords = (ws: string[]) => (ws.length < 2 ? ws.join('') : `${ws.slice(0, -1).join(', ')} or ${ws[ws.length - 1]}`);

// refusalProblem is a refused level for a person, under the field that sets it: "small-2 does not have Medium. Pick
// None or Low, or clear the level." or "small-1 has no thinking control. Clear the thinking level to save." A
// variant's own level names the variant first.
export function refusalProblem(x: Refused): Exclude<Problem, string> {
  const word = (l: string) => LEVEL_WORDS[l] ?? l;
  const why = x.levels.length
    ? `${x.model} does not have ${word(x.level)}. Pick ${orWords(x.levels.map(word))}, or clear the level.`
    : `${x.model} has no thinking control. Clear the thinking level to save.`;
  return { field: x.field, message: x.field.startsWith('variants.') ? `Variant ${x.variant}: ${why}` : why };
}

// refusalProblems is the problems of refused levels, one per field: each variant that takes the operation's level
// is refused on its own, but the field to fix, and what to pick, is the same.
export function refusalProblems(xs: Refused[]): Exclude<Problem, string>[] {
  return xs.filter((x, i) => xs.findIndex((y) => y.field === x.field) === i).map(refusalProblem);
}

export type Source = 'variant' | 'operation' | 'group' | 'project';
export interface Effective { value: unknown; source: Source }

export const THINKING_LADDER: ThinkingLevel[] = ['none', 'minimal', 'low', 'medium', 'high', 'max'];

// isSet mirrors the server: an empty string or list, a max_tokens of 0 and an absent pointer are not set.
// A temperature of 0 and a capture of false are set.
function isSet(key: SettingKey, v: unknown): boolean {
  if (v === undefined || v === null || v === '') return false;
  if (Array.isArray(v)) return v.length > 0;
  return !(key === 'max_tokens' && v === 0);
}

// effectiveSettings is what an operation (or one of its variants) runs: each field from the
// narrowest level that sets it. A level that sets a different model and no vendors drops the
// vendors it inherited, because a vendor order belongs to the model it was written for. The
// eval_gate comes from the operation, its group or the project, never a variant, as the server reads it.
export function effectiveSettings(op: OperationSpec, group?: GroupSpec, project?: SettingsSpec, variant?: Variant): Partial<Record<SettingKey, Effective>> {
  const out: Partial<Record<SettingKey, Effective>> = {};
  const levels: [Source, Settings | undefined][] = [
    ['project', project?.defaults],
    ['group', group?.settings],
    ['operation', op.settings],
    ['variant', variant?.settings],
  ];
  for (const [source, s] of levels) {
    if (!s) continue;
    if (isSet('model', s.model) && s.model !== out.model?.value) delete out.vendors;
    for (const key of SETTING_KEYS) {
      if (key === 'eval_gate' && source === 'variant') continue;
      if (isSet(key, s[key])) out[key] = { value: s[key], source };
    }
  }
  return out;
}

// ownSettings is the fields a level sets itself, in SETTING_KEYS order.
export function ownSettings(s: Settings | undefined): [SettingKey, unknown][] {
  return SETTING_KEYS.filter((k) => isSet(k, s?.[k])).map((k) => [k, s![k]]);
}

// effectiveRoute is the route a live call runs on: the model's sync entries (lane absent or
// sync), with tiers left empty dropped, or with vendors those vendors in that order, one per
// tier, each the model's own sync entry for that name (the first in route order). missing is
// the first name the sync route does not have.
export function effectiveRoute(model: ModelSpec | undefined, vendors?: string[]): { tiers: Tier[]; missing?: string } {
  const route = syncRoute(model?.route ?? []);
  if (!vendors?.length) return { tiers: route };
  const all: RouteVendor[] = route.flatMap((t) => t.vendors ?? []);
  const tiers: Tier[] = [];
  for (const name of vendors) {
    const rv = all.find((v) => v.vendor === name);
    if (!rv) return { tiers: [], missing: name };
    tiers.push({ vendors: [rv] });
  }
  return { tiers };
}

// syncRoute is route without its flex and batch entries; route itself when it has none.
export function syncRoute(route: Tier[]): Tier[] {
  const live = (v: RouteVendor) => !v.lane || v.lane === 'sync';
  if (route.every((t) => (t.vendors ?? []).every(live))) return route;
  return route.map((t) => ({ ...t, vendors: (t.vendors ?? []).filter(live) })).filter((t) => t.vendors.length > 0);
}

// Everything an operation's screens need about it: its spec, its group's and the project's
// settings, and what it runs.
export interface OpView {
  object: ApiObject;
  name: string;
  spec: OperationSpec;
  group?: GroupSpec;
  project?: SettingsSpec;
  settings: Partial<Record<SettingKey, Effective>>;
}

// opView reads an operation. With exactly one variant, every call runs that variant, so its
// settings are what the operation runs.
export function opView(r: Registry, o: ApiObject): OpView {
  const spec = specOf<OperationSpec>(o);
  const group = byName(r.groups, spec.group) ? specOf<GroupSpec>(byName(r.groups, spec.group)) : undefined;
  const project = r.settings ? specOf<SettingsSpec>(r.settings) : undefined;
  const only = spec.variants?.length === 1 ? spec.variants[0] : undefined;
  return { object: o, name: o.name, spec, group, project, settings: effectiveSettings(spec, group, project, only) };
}

// modelsRun is every model an operation runs: its own, and each variant's.
export function modelsRun(v: OpView): Set<string> {
  const out = new Set<string>();
  const add = (s: Partial<Record<SettingKey, Effective>>) => {
    if (typeof s.model?.value === 'string') out.add(s.model.value);
  };
  add(v.settings);
  for (const variant of v.spec.variants ?? []) add(effectiveSettings(v.spec, v.group, v.project, variant));
  return out;
}

// routeText is a route's vendors, each tier's joined with commas and the tiers in order: "fake-a, fake-b → fake-c".
export function routeText(route: Tier[] | undefined): string {
  return (route ?? []).map((t) => [...new Set((t.vendors ?? []).map((v) => v.vendor))].join(', ')).filter(Boolean).join(' → ');
}

// initials are two letters for an avatar: "ana@example.com" is AN, "Ana Moss" is AM.
export function initials(name: string): string {
  const words = name.split('@')[0].split(/[^\p{L}\p{N}]+/u).filter(Boolean);
  const two = words.length > 1 ? words[0][0] + words[1][0] : (words[0] ?? '?').slice(0, 2);
  return two.toUpperCase();
}

// Tenancy: privacy claims and requirements, picks and the tenant_keys setting.
type Schemas = components['schemas'];
export type VendorPrivacy = Schemas['VendorPrivacy'];
export type PrivacyNeed = Schemas['PrivacyNeed'];
export type PickPolicy = Schemas['PickPolicy'];
export type TenantKeyUse = Schemas['TenantKeyUse'];
export type PrivacyCheck = Schemas['PrivacyCheck'];
export type TenantKeyList = Schemas['TenantKeyList'];

// short is the claim alone ("Zero retention" for "Zero retention on request", "eu-west-1" for "Region eu-west-1"),
// set where it differs from text: for a list's one line, which says the rest in the badge's tooltip.
export interface Badge { text: string; title?: string; short?: string }

const ON_REQUEST = 'Asked for on each call that needs it';

// claimBadges are the badges of what a vendor, route entry or key declares: zero retention, then no training, then one
// per region, in words. Each title gives the stored key and value, and an account claim's its evidence.
export function claimBadges(p: VendorPrivacy | undefined): Badge[] {
  if (!p) return [];
  const out: Badge[] = [];
  const claim = (key: 'zdr' | 'no_training', words: string) => {
    const level = p[key];
    if (level === 'account') out.push({ text: words, title: `${key}: account${p.evidence ? `. Evidence: ${p.evidence}` : ''}` });
    else if (level === 'request') out.push({ text: `${words} on request`, title: `${key}: request. ${ON_REQUEST}`, short: words });
  };
  claim('zdr', 'Zero retention');
  claim('no_training', 'No training');
  for (const r of p.regions ?? []) out.push({ text: `Region ${r}`, title: `regions: ${r}`, short: r });
  return out;
}

// allows reports whether a region list lets label through: one of its labels is label, or label
// starts with one and a dash (eu allows eu-west-1).
const allows = (list: string[], label: string) => list.some((r) => label === r || label.startsWith(`${r}-`));

// narrow merges two requirements so that each can only narrow: booleans OR, two non-empty region
// lists keep each label of either list that the other allows (equal, or starting with it and a
// dash), and two with nothing in common give ['none'], which no vendor meets.
export function narrow(a: PrivacyNeed | undefined, b: PrivacyNeed | undefined): PrivacyNeed {
  const out: PrivacyNeed = {};
  if (a?.zdr || b?.zdr) out.zdr = true;
  if (a?.no_training || b?.no_training) out.no_training = true;
  const ra = a?.regions ?? [];
  const rb = b?.regions ?? [];
  if (ra.length && rb.length) {
    const kept = [...ra.filter((r) => allows(rb, r)), ...rb.filter((r) => allows(ra, r))];
    out.regions = kept.length ? [...new Set(kept)].sort() : ['none'];
  } else if (ra.length || rb.length) {
    out.regions = [...new Set(ra.length ? ra : rb)].sort();
  }
  return out;
}

// privacyText is a requirement as the X-Bobr-Privacy header and the ledger write it:
// "zdr, no-training, region=eu"; "" for none.
export function privacyText(n: PrivacyNeed | undefined): string {
  const items: string[] = [];
  if (n?.zdr) items.push('zdr');
  if (n?.no_training) items.push('no-training');
  for (const r of n?.regions ?? []) items.push(`region=${r}`);
  return items.join(', ');
}

// needWords is a requirement in the X-Bobr-Privacy form ("zdr, no-training, region=eu"), as the server and
// privacyText write it, in words: "zero data retention, no training, region eu".
export function needWords(need: string): string {
  return need.split(',').map((x) => x.trim()).filter(Boolean).map((x) => {
    if (x === 'zdr') return 'zero data retention';
    if (x === 'no-training') return 'no training';
    if (x.startsWith('region=')) return `region ${x.slice(7)}`;
    return x;
  }).join(', ');
}

// unmetHeadline is the first line of a privacy check's unmet pair: who asks, what happens to the calls, what is asked.
export function unmetHeadline(u: { override?: string; operation: string; need: string }): string {
  const asks = needWords(u.need);
  return u.override
    ? `No vendor on the route meets override \`${u.override}\`, so the calls it covers are refused. It asks for ${asks}.`
    : `No vendor on the route meets what \`${u.operation}\` asks for, so its calls are refused. It asks for ${asks}.`;
}

const CLAIM: Record<string, string> = { zdr: 'zero data retention', 'no-training': 'no training' };

// reasonWords is one reason of an unmet pair as a sentence. The server writes "<vendor> (<why>)"
// (internal/core/privacy.go): "fake-z (region: eu-west-1 is not in ap)" is "`fake-z` is in eu-west-1, outside ap.".
// A why of another form keeps its words; a reason with no vendor in front stays as it is.
export function reasonWords(reason: string): string {
  const m = /^(\S+) \((.+)\)$/.exec(reason);
  if (!m) return reason;
  const v = `\`${m[1]}\``;
  const why = m[2];
  const item = /^(zdr|no-training): (.+)$/.exec(why);
  if (item) {
    const claim = CLAIM[item[1]];
    if (item[2] === 'not declared') return `${v} has not declared ${claim}.`;
    const adapter = /^on request, but adapter (\S+) does not send request fields$/.exec(item[2]);
    if (adapter) return `${v} declares ${claim} only on request, and its adapter \`${adapter[1]}\` does not send request fields.`;
    if (item[2] === 'on request, but no request fields are declared') return `${v} declares ${claim} only on request, and names no request fields to ask for it.`;
  }
  if (why === 'region: none declared') return `${v} declares no region.`;
  const region = /^region: (\S+) is not in (.+)$/.exec(why);
  if (region) return `${v} is in ${region[1]}, outside ${region[2]}.`;
  return `${v}: ${why}.`;
}

// levelsOf are the settings of each level an operation (or one variant) reads, widest first.
function levelsOf(v: OpView, variant?: Variant): [Source, Settings | undefined][] {
  return [['project', v.project?.defaults], ['group', v.group?.settings], ['operation', v.spec.settings], ['variant', variant?.settings]];
}

// effectivePrivacy is what an operation (or one variant) requires, narrowed over project, group,
// operation and variant, with each level that sets something.
export function effectivePrivacy(v: OpView, variant?: Variant): { need: PrivacyNeed; levels: { source: Source; need: PrivacyNeed }[] } {
  let need: PrivacyNeed = {};
  const levels: { source: Source; need: PrivacyNeed }[] = [];
  for (const [source, s] of levelsOf(v, variant)) {
    const own = narrow(s?.privacy, undefined);
    if (!Object.keys(own).length) continue;
    levels.push({ source, need: own });
    need = narrow(need, own);
  }
  return { need, levels };
}

// effectivePicks is the narrowest level's allow-list, or undefined when no level sets one. A stored
// picks: {} reads back as models null, which is an empty list (picks off).
export function effectivePicks(v: OpView, variant?: Variant): { policy: PickPolicy; source: Source } | undefined {
  let out: { policy: PickPolicy; source: Source } | undefined;
  for (const [source, s] of levelsOf(v, variant)) {
    if (s?.picks !== undefined && s.picks !== null) out = { policy: { ...s.picks, models: s.picks.models ?? [] }, source };
  }
  return out;
}

// effectiveUse is the narrowest level's tenant_keys setting; with none set, use and no source.
export function effectiveUse(v: OpView, variant?: Variant): { use: TenantKeyUse; source?: Source } {
  let out: { use: TenantKeyUse; source?: Source } = { use: 'use' };
  for (const [source, s] of levelsOf(v, variant)) {
    if (typeof s?.tenant_keys === 'string' && s.tenant_keys !== '') out = { use: s.tenant_keys, source };
  }
  return out;
}

// isNotBuilt tells a stub route's answer from a real error.
export function isNotBuilt(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && e.code === 'not_found' && e.message.endsWith('is not built yet');
}
