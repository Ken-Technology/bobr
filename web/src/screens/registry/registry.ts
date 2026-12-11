// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The registry screens' data and rules: the seven object lists, what an operation runs (the same
// merge the server does, computed here for reading only), the route a call runs on, and the
// lines a change shows.
import { ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import type {
  ApiObject, GroupSpec, ModelSpec, ObjectKind, OperationSpec, Role4Key, RouteVendor, Settings, SettingsSpec, ThinkingLevel, Tier, Variant,
} from '../../api/types';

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

export type Source = 'variant' | 'operation' | 'group' | 'project';
export type SettingKey = 'model' | 'vendors' | 'thinking' | 'max_tokens' | 'temperature' | 'prompt' | 'cache' | 'capture' | 'eval_gate';
export interface Effective { value: unknown; source: Source }

export const SETTING_KEYS: SettingKey[] = ['model', 'vendors', 'thinking', 'max_tokens', 'temperature', 'prompt', 'cache', 'capture', 'eval_gate'];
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
function syncRoute(route: Tier[]): Tier[] {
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

export interface PathChange { path: string; before?: unknown; after?: unknown }

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
// stable is JSON with each object's keys sorted: the server's stored copy (Postgres jsonb) orders keys its own way.
const stable = (v: unknown) =>
  JSON.stringify(v, (_k, x: unknown) => (isObject(x) ? Object.fromEntries(Object.entries(x).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))) : x));
const same = (a: unknown, b: unknown) => stable(a) === stable(b);

function walk(before: unknown, after: unknown, at: string, out: PathChange[]): void {
  const b = before === null ? undefined : before;
  const a = after === null ? undefined : after;
  if ((isObject(b) || isObject(a)) && (isObject(b) || b === undefined) && (isObject(a) || a === undefined)) {
    const bo = (b ?? {}) as Record<string, unknown>;
    const ao = (a ?? {}) as Record<string, unknown>;
    for (const k of new Set([...Object.keys(bo), ...Object.keys(ao)])) walk(bo[k], ao[k], at ? `${at}.${k}` : k, out);
    return;
  }
  if (same(b, a)) return;
  const c: PathChange = { path: at };
  if (b !== undefined) c.before = b;
  if (a !== undefined) c.after = a;
  out.push(c);
}

// changedPaths is the leaves that differ, in dot form and sorted by path. Arrays compare whole, with no regard
// to the key order of the objects in them.
export function changedPaths(before: unknown, after: unknown): PathChange[] {
  const out: PathChange[] = [];
  walk(before, after, '', out);
  return out.sort((x, y) => (x.path < y.path ? -1 : x.path > y.path ? 1 : 0));
}

// valueText writes a value in a change line: a string as it is, anything else as JSON.
export function valueText(v: unknown): string {
  return typeof v === 'string' ? v : JSON.stringify(v);
}

const cents = new Intl.NumberFormat('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 4 });
const underCent = new Intl.NumberFormat('en-US', { maximumSignificantDigits: 3 });

// priceUsd is a model's price, per 1M tokens or per unit: two decimals from a cent up, more only when the
// price has them, "$0.20", "$1.60", "$0.075"; under a cent its significant digits, "$0.0042"; 0 is "$0.00".
export function priceUsd(usd: number): string {
  const a = Math.abs(usd);
  return (usd < 0 ? '-' : '') + '$' + (a === 0 || a >= 0.01 ? cents : underCent).format(a);
}

// routeText is a route's vendors, each tier's joined with commas and the tiers in order: "fake-a, fake-b → fake-c".
export function routeText(route: Tier[] | undefined): string {
  return (route ?? []).map((t) => [...new Set((t.vendors ?? []).map((v) => v.vendor))].join(', ')).filter(Boolean).join(' → ');
}

const words = (key: string) => key.replace(/_/g, ' ');
const namesText = (v: unknown) => (Array.isArray(v) && v.every((x) => typeof x === 'string') ? v.join(', ') : valueText(v));

// fieldWords names the paths a change line says in words, as Catalog's lines do, with how their values read:
// a model's types ("types: chat, rerank") and prices ("input price: $2.50 to $3.00"), and a setting of an
// operation, group or override ("max tokens: 1,024 to 2,048") or of the project ("default thinking"). Any
// other path keeps its dot form and raw values.
function fieldWords(c: PathChange): { name: string; value(v: unknown): string } | undefined {
  if (c.path === 'types') return { name: 'types', value: namesText };
  const price = /^price\.([a-z_]+)$/.exec(c.path);
  if (price && [c.before, c.after].every((v) => v === undefined || typeof v === 'number')) {
    return { name: `${words(price[1])} price`, value: (v) => priceUsd(v as number) };
  }
  const setting = /^(settings|defaults)\.([a-z_]+)$/.exec(c.path);
  if (setting && (SETTING_KEYS as string[]).includes(setting[2])) {
    const key = setting[2];
    return {
      name: (setting[1] === 'defaults' ? 'default ' : '') + words(key),
      value: (v) => (key === 'max_tokens' && typeof v === 'number' ? count(v) : namesText(v)),
    };
  }
  return undefined;
}

// changeLines says what a change did: "Created", "Deleted", or one line per changed leaf.
export function changeLines(before: unknown, after: unknown, revertOf?: number): string[] {
  const lines = revertOf ? [`Reverted change ${revertOf}`] : [];
  if (before === null || before === undefined) return [...lines, 'Created'];
  if (after === null || after === undefined) return [...lines, 'Deleted'];
  for (const c of changedPaths(before, after)) {
    const f = fieldWords(c);
    const name = f?.name ?? c.path;
    const text = f?.value ?? valueText;
    if (c.before === undefined) lines.push(`${name}: set to ${text(c.after)}`);
    else if (c.after === undefined) lines.push(`${name}: removed (was ${text(c.before)})`);
    else lines.push(`${name}: ${text(c.before)} to ${text(c.after)}`);
  }
  return lines;
}

// CHANGE_KINDS are the kinds a change key may write, as the server's changeRoleKinds lists them
// (internal/core/registry.go); every other kind (vendor, settings, catalog_source, budget, rate_limit) needs admin.
const CHANGE_KINDS = new Set<string>([
  'model', 'group', 'operation', 'override', 'family', 'prompt', 'prompt_labels', 'experiment', 'rubric', 'judge', 'suite', 'alert',
]);

// editRole is the role a write of kind needs on this screen. The server also asks for admin on
// any write that changes sensitive or a capture setting; the screen shows that refusal.
export function editRole(kind: string): Role4Key {
  return CHANGE_KINDS.has(kind) ? 'change' : 'admin';
}

// TEMPLATES are a new object's starting spec: the smallest the server accepts, to fill in.
export const TEMPLATES: Record<ObjectKind, unknown> = {
  operation: { group: '', type: 'chat' },
  model: { types: ['chat'], route: [{ vendors: [{ vendor: '', vendor_model: '' }] }] },
  vendor: { adapter: 'openai', base_url: 'https://' },
  group: {},
  override: { tenant: '', operation: '' },
  experiment: { operation: '', primary: { metric: 'cost_per_call' } },
  settings: {},

  // evals: the rubric, judge and suite kinds.
  rubric: { criteria: [{ name: '', question: '', choices: [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }] }] },
  judge: { rubric: '', kind: 'classify', model: '' },
  suite: { operation: '', dataset: '', scorers: [] },

  // catalog: the family and catalog_source kinds.
  family: { catalog_family: '', current: '' },
  catalog_source: { kind: 'file', location: '' },

  // prompts: the prompt and prompt_labels kinds.
  prompt: { type: 'text', text: '' },
  prompt_labels: { labels: {} },

  // budgets: the budget kind.
  budget: { limit: 100 },

  // observability: the alert kind.
  alert: { measure: '', window: '5m', condition: { op: '>', value: 0 } },

  // rate limits: the rate_limit kind.
  rate_limit: { rpm: 60 },
};

// MAX_HEADER is the most UTF-8 bytes the server takes in X-Bobr-Reason and X-Bobr-On-Behalf-Of,
// after it trims the ends (maxAuditField in internal/api/objects.go).
const MAX_HEADER = 1000;

// headerProblem says why s cannot travel in a request header, or undefined when it can. The
// reason and on-behalf-of go in headers as their UTF-8 bytes, so any language fits, up to 1,000
// bytes; a control character, a tab too, does not: the server refuses every one (plainText in
// internal/api/call.go).
export function headerProblem(s: string): string | undefined {
  const bytes = new TextEncoder().encode(s.trim()).length;
  if (bytes > MAX_HEADER) {
    return `Too long: a request header holds at most ${count(MAX_HEADER)} bytes, and this is ${count(bytes)}. Shorten it.`;
  }
  const bad = [...s].find((c) => {
    const n = c.codePointAt(0)!;
    return n === 0x7f || n < 0x20;
  });
  return bad === undefined ? undefined : `A request header cannot carry "${bad}". Remove line breaks, tabs and other control characters.`;
}

// NAME is what the server accepts as an object name.
export const NAME = /^[a-z0-9][a-z0-9._-]{0,127}$/;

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

export interface Badge { text: string; title?: string }

const ON_REQUEST = 'Asked for on each call that needs it';

// claimBadges are the badges of what a vendor, route entry or key declares: zdr, then no training,
// then one per region. An account claim's title is its evidence.
export function claimBadges(p: VendorPrivacy | undefined): Badge[] {
  if (!p) return [];
  const out: Badge[] = [];
  const claim = (level: string | undefined, words: string) => {
    if (level === 'account') out.push({ text: `${words} account`, title: p.evidence ? `Evidence: ${p.evidence}` : undefined });
    else if (level === 'request') out.push({ text: `${words} on request`, title: ON_REQUEST });
  };
  claim(p.zdr, 'ZDR');
  claim(p.no_training, 'no training');
  for (const r of p.regions ?? []) out.push({ text: `region ${r}` });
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
