// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented registry objects and changes for `pnpm demo`. Times are relative to when the page
// loaded. Only fixtures mode imports this file; the production bundle leaves it out.
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type {
  ApiObject, Change, ChangeList, ChangeSet, GroupSpec, ModelSpec, NoChange, ObjectKind, OperationSpec, OverrideSpec, ReferenceList, SettingsSpec,
  WriteResult,
} from '../../api/types';
import {
  registerSetCheck, registerSetGuard, registerSetKind, registerSetMover, type SetGuard, sets, setKindObject, setOf, type SetWriteMeta,
} from '../../fixtures/changeSets';
import { registerRenamer } from '../../fixtures/renames';
import { type FixtureObjects, findReferences } from '../../fixtures/references';
import type { FixtureRoute } from '../../fixtures/transport';
import type { BulkResult } from '../../lib/changeSets';
import { NAME } from '../../lib/objects';
import { levelsOf, type LevelSource, nearestLevel, operationRefusals, overrideRefusals, type Refused, refusalText } from '../../lib/thinking';
import { storedBudgets } from '../budgets/fixtures';
import { listingsAt, OFFERS } from '../catalog/fixtures';
import { suiteObjects } from '../evals/fixtures.data';
import { experiments } from '../experiments/fixtures.page';
import { familyData } from '../families/fixtures';
import { judgeObjects } from '../judges/fixtures';
import { liveTenantKeys } from '../tenants/fixtures';
import type { PrivacyCheck } from './registry';
import { type FixtureObject, renamedNote, replaceReply } from './replaceFixture';

const HOUR = 3600e3;
const LOADED = Date.now();
const at = (hoursAgo: number) => new Date(LOADED - hoursAgo * HOUR).toISOString();

const vendor = (x: string, adapter: string) => ({ adapter, base_url: `https://fake-${x}.example.com/v1`, key_ref: `fake-${x}-key` });

const SEEDS: [ObjectKind, string, unknown][] = [
  // The support group requires the evals gate before a production move; lead.fit turns it off for itself.
  ['group', 'support', { settings: { model: 'small-1', eval_gate: 'required' }, owners: ['ana@example.com'] }],
  ['group', 'search', { owners: ['ana@example.com'] }],
  ['group', 'agents', { owners: ['ana@example.com'] }],
  // Its prompt and support.classify's are the bindings the prompts fixtures list. support.draft and agents.plan
  // bind support.reply's prompt too: three bindings, so the prompts list shows its "+1".
  ['operation', 'support.reply', {
    group: 'support', type: 'chat',
    settings: {
      model: 'large-1', thinking: 'medium', max_tokens: 1024, prompt: { name: 'support/reply-system', label: 'production' },
      privacy: { zdr: true }, picks: { models: [{ model: 'small-2' }] },
    },
    // The arms of the running experiment reply-thinking, as the experiments fixtures have them.
    variants: [{ name: 'default', weight: 80 }, { name: 'low-thinking', weight: 20, settings: { thinking: 'low' } }],
  }],
  // small waits at weight 0 for the draft experiment classify-small, as docs/ab.md says to add a treatment first.
  ['operation', 'support.classify', {
    group: 'support', type: 'chat', settings: { prompt: { name: 'support/triage', label: 'production' } },
    variants: [{ name: 'default', weight: 100 }, { name: 'small', weight: 0, settings: { model: 'small-2', max_tokens: 64 } }],
  }],
  // An evaluation operation, so the verdict drift screen (#/drift) has data in the demo. Its own vendor order makes
  // a replace that moves group support to included-1 (routed to fake-c alone) refuse until the group is left out.
  ['operation', 'lead.fit', { group: 'support', type: 'evaluation', settings: { eval_gate: 'off', vendors: ['fake-b'] } }],
  ['operation', 'search.embed', { group: 'search', type: 'embedding', settings: { model: 'embed-1' } }],
  ['operation', 'search.rerank', { group: 'search', type: 'rerank', settings: { model: 'small-2' } }],
  ['operation', 'agents.plan', {
    group: 'agents', type: 'chat', sensitive: true,
    settings: { model: 'large-1', vendors: ['fake-c', 'fake-a'], thinking: 'max', prompt: { name: 'support/reply-system', label: 'production' } },
  }],
  // The operation the experiment draft-concise ran on: it follows group support's small-1, which has no thinking
  // control, so none is no mismatch.
  ['operation', 'support.draft', { group: 'support', type: 'chat', settings: { thinking: 'none', prompt: { name: 'support/reply-system', label: 'production' } } }],
  // The operation the prompts fixtures bind billing/invoice-note v1 to.
  ['operation', 'billing.note', {
    group: 'support', type: 'chat', settings: { model: 'mid-1', thinking: 'none', prompt: { name: 'billing/invoice-note', version: 1 } },
  }],
  ['model', 'large-1', {
    family: 'large', catalog: 'acme/swift-3', types: ['chat'],
    capabilities: { thinking_levels: ['low', 'medium', 'high'], tools: true, json_schema: true, streaming: true, prompt_cache: true, max_output_tokens: 32000 },
    price: { input: 3, output: 15, cache_write: 3.75, cache_write_long: 6 },
    route: [
      { vendors: [
        { vendor: 'fake-a', vendor_model: 'fake-a/large-1', weight: 3, timeout_ms: 30000, first_token_ms: 3000, first_answer_ms: 6000, idle_ms: 10000 },
        { vendor: 'fake-b', vendor_model: 'large-1-b', weight: 1, limits: { concurrency: 10, rpm: 600, tpm: 90000 } },
      ] },
      { vendors: [{
        vendor: 'fake-c', vendor_model: 'c-large-1', capabilities: { thinking_levels: ['low', 'high'], tools: true, streaming: true },
        privacy: { regions: ['eu-west-1'] },
      }] },
    ],
  }],
  // It serves lead.fit's evaluation calls too, through chat: an evaluation model on an openai-adapter vendor routes
  // via chat and declares json_schema, as the server's route check asks (internal/store/adapter_types.go).
  ['model', 'small-1', {
    family: 'small', types: ['chat', 'evaluation'], capabilities: { tools: true, json_schema: true, streaming: true, max_output_tokens: 8192 },
    price: { input: 0.2, cache_read: 0.05, output: 0.8 },
    route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'small-1-b', via: 'chat' }] }, { vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/small-1', via: 'chat' }] }],
  }],
  ['model', 'small-2', {
    family: 'small', types: ['chat', 'rerank'], capabilities: { thinking_levels: ['none', 'low'], streaming: true },
    price: { input: 0.4, output: 1.6, reasoning: 2 },
    route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/small-2', weight: 1 }, { vendor: 'fake-b', vendor_model: 'small-2-b', weight: 1 }] }],
  }],
  ['model', 'embed-1', { types: ['embedding'], price: { input: 0.02 }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/embed-1' }] }] }],
  // No price of its own: each route vendor carries the price its calls bill at, as a registry whose prices all
  // come from vendor offers has it. Tier 0's two vendors bill one price, the fallback another.
  ['model', 'mid-1', {
    types: ['chat'], capabilities: { tools: true, streaming: true, prompt_cache: true, max_output_tokens: 16000 },
    route: [
      { vendors: [
        { vendor: 'fake-a', vendor_model: 'fake-a/mid-1', weight: 2, price: { input: 0.1113, output: 0.4451, cache_read: 0.0223, cache_write: 0.139 } },
        { vendor: 'fake-b', vendor_model: 'mid-1-b', weight: 1, price: { input: 0.1113, output: 0.4451, cache_read: 0.0223, cache_write: 0.139 } },
      ] },
      { vendors: [{ vendor: 'fake-c', vendor_model: 'c-mid-1', price: { input: 0.2, output: 0.8, cache_read: 0.05 } }] },
    ],
  }],
  // An included price: the operator's plan pays for its calls on fake-c, so each costs $0 unless fake-c reports a cost.
  ['model', 'included-1', {
    types: ['chat'], route: [{ vendors: [{ vendor: 'fake-c', vendor_model: 'c-included', price: { included: true } }] }],
  }],
  // fake-a takes its prices from the catalog's fake-a offers (src/screens/catalog/fixtures.ts).
  ['vendor', 'fake-a', {
    ...vendor('a', 'openai'), privacy: { zdr: 'account', no_training: 'account', regions: ['eu-west-1'], evidence: 'Demo DPA, section 4' },
    catalog: { provider: 'fake-a', prices: 'catalog' },
  }],
  ['vendor', 'fake-b', {
    ...vendor('b', 'openai'), headers: { 'X-Region': 'one' }, upstream: { price_change: 'auto' },
    privacy: { zdr: 'request', no_training: 'request', regions: ['us'], request: { body: { zdr: true } } },
  }],
  ['vendor', 'fake-c', vendor('c', 'anthropic')],
  // A rate limit a route entry can name: it counts the tries at each entry that names it.
  ['rate_limit', 'entry-60', { mode: 'enforce', rpm: 60, at: 'entry' }],
  ['override', 'tenant-7.support.reply', { tenant: 'tenant-7', operation: 'support.reply', settings: { thinking: 'low' } }],
  ['override', 'tenant-ap.support.reply', { tenant: 'tenant-ap', operation: 'support.reply', settings: { privacy: { regions: ['ap'] } } }],
  ['override', 'tenant-a.support.classify', { tenant: 'tenant-a', operation: 'support.classify', settings: { model: 'small-2' } }],
  ['settings', 'project', {
    defaults: { thinking: 'low' }, capture_days: 14, members: { 'ana@example.com': 'admin', '@example.com': 'read' },
  }],
];

const clone = <T>(v: T): T => (v === undefined ? v : JSON.parse(JSON.stringify(v)));

// setPath returns a copy of spec with the dot path set to value, or removed for undefined.
function setPath(spec: unknown, path: string, value: unknown): unknown {
  const out = (clone(spec) ?? {}) as Record<string, unknown>;
  const keys = path.split('.');
  let node = out;
  for (const k of keys.slice(0, -1)) {
    if (typeof node[k] !== 'object' || node[k] === null) node[k] = {};
    node = node[k] as Record<string, unknown>;
  }
  const last = keys[keys.length - 1];
  if (value === undefined) delete node[last];
  else node[last] = value;
  return out;
}

// The paths each kind's invented history changed: what the gateway filled in, then an edit by a
// person and one by an agent's key, each with the value it had before.
const EDITS: Record<ObjectKind, [string, string, unknown, string, unknown]> = {
  operation: ['type', 'settings.max_tokens', 512, 'settings.temperature', 0.7],
  model: ['types', 'price.output', 12, 'price.input', 2.5],
  vendor: ['key_ref', 'base_url', 'https://fake-old.example.com/v1', 'max_tokens_field', 'max_completion_tokens'],
  group: ['owners', 'settings.max_tokens', 256, 'settings.model', 'small-2'],
  override: ['tenant', 'settings.max_tokens', 256, 'settings.thinking', 'medium'],
  experiment: ['primary', 'alpha', 0.1, 'unit', 'tenant'],
  settings: ['capture_days', 'defaults.max_tokens', 512, 'defaults.thinking', 'medium'],

  // evals: the rubric, judge and suite kinds.
  rubric: ['codes', 'calibration.min_labels', 20, 'instructions', 'Judge the reply.'],
  judge: ['reasoning', 'max_tokens', 300, 'thinking', 'minimal'],
  suite: ['online', 'item_pass', 0.6, 'repeats', 3],

  // catalog: the family and catalog_source kinds.
  family: ['follow', 'current', 'small-1', 'locked', true],
  catalog_source: ['every_seconds', 'location', 'old.yaml', 'enabled', false],

  // prompts: the prompt and prompt_labels kinds.
  prompt: ['description', 'text', 'Hello {{name}}.', 'tags', ['draft']],
  prompt_labels: ['labels.staging', 'labels.production', 1, 'labels.production', 2],

  // budgets: the budget kind.
  budget: ['window', 'limit', 200, 'alert_at', [0.5, 0.8]],

  // observability: the alert kind.
  alert: ['severity', 'window', '10m', 'condition.value', 0.5],

  // rate limits: the rate_limit kind.
  rate_limit: ['mode', 'rpm', 30, 'wait_ms', 10000],
};

// TUNED_WHY is the reason of the last edit where the default one does not fit what it changed. An
// operation's last edit leaves thinking alone: support.reply's experiment compares thinking levels.
// The default names no effect, as the edit it sits on raises a cost for some objects and lowers it for others.
const TUNED_WHY: Partial<Record<ObjectKind, string>> = { operation: 'The eval scored the default temperature higher' };

type Edits = [string, string, unknown, string, unknown];
const round = (n: number) => Math.round(n * 1e6) / 1e6;

type TokenPrice = { input?: number; output?: number };

// modelEdits are a model's edits and their reasons, from its own spec so that each reason fits what it changed:
// its types are added, then its vendor raises the price it bills most (output, or input when it bills no output)
// by a quarter, then the weekly review trims its input price. A model priced only on its route vendors had the
// first one's price as its own too, until the last edit removed it as no call billed it. undefined for a model
// with no types or input price, which takes the shared edits.
function modelEdits(spec: unknown): { edits: Edits; why: [string, string, string?] } | undefined {
  const s = spec as { types?: string[]; price?: TokenPrice; route?: { vendors?: { price?: TokenPrice }[] }[] };
  const moved = !s.price;
  const p = s.price ?? s.route?.flatMap((t) => t.vendors ?? []).find((v) => v.price?.input)?.price ?? {};
  if (!s.types?.length || !p.input) return undefined;
  const raised = p.output ? 'output' : 'input';
  const why: [string, string] = [`Added ${s.types.join(' and ')}`, `Vendor raised its ${raised} price`];
  if (moved) {
    return { edits: ['types', `price.${raised}`, round(p[raised]! * 0.8), 'price', { input: p.input, output: p.output }], why: [...why, "Removed the model's own price: each route vendor has its own"] };
  }
  return { edits: ['types', `price.${raised}`, round(p[raised]! * 0.8), 'price.input', round(p.input * 1.1)], why };
}

interface Stored { kind: ObjectKind; name: string; version: number; spec: unknown; updated_at: string; updated_by: string }

const store = new Map<string, Stored>();
const keyOf = (kind: string, name: string) => `${kind}/${name}`;
// formerNames is each stored object's former names, sorted, by keyOf, as the server's registry_former_names.
const formerNames = new Map<string, string[]>();
const changes = new Map<number, Change>(); // every change by id, to revert
const logs = new Map<string, Change[]>(); // each object's changes, newest first
let nextId = 100;

function change(c: Omit<Change, 'id' | 'project'>): Change {
  const out = { id: nextId++, project: 'demo', ...c } as Change;
  changes.set(out.id, out);
  return out;
}

// history invents four changes for any kind and name, ending at spec.
function history(kind: ObjectKind, name: string, spec: unknown): Change[] {
  const model = kind === 'model' ? modelEdits(spec) : undefined;
  const [filled, edited, editedWas, tuned, tunedWas] = model?.edits ?? EDITS[kind] ?? EDITS.operation;
  const s3 = setPath(spec, tuned, tunedWas);
  const s2 = setPath(s3, edited, editedWas);
  const s1 = setPath(s2, filled, undefined);
  const base = { kind, name } as const;
  const list = [
    change({ ...base, version: 1, before: null, after: s1 as never, reason: 'Initial registry', actor: 'bootstrap', actor_kind: 'bootstrap', created_at: at(480) }),
    change({
      // The gateway registers an operation on its first call; a person adds a model's types.
      ...base, version: 2, before: s1 as never, after: s2 as never, reason: model?.why[0] ?? 'Registered on its first call',
      actor: model ? 'bo@example.com' : 'gateway', actor_kind: model ? 'user' : 'system', created_at: at(216),
    }),
    change({
      ...base, version: 3, before: s2 as never, after: s3 as never, reason: model?.why[1] ?? 'Replies were cut off at the old limit', actor: 'ana@example.com', actor_kind: 'user',
      created_at: at(72),
    }),
    change({
      ...base, version: 4, before: s3 as never, after: clone(spec) as never, reason: model?.why[2] ?? TUNED_WHY[kind] ?? 'Agreed in the weekly model review', actor: 'ops-agent', actor_kind: 'key',
      on_behalf_of: 'TASK-7', created_at: at(5),
    }),
  ];
  return list.reverse();
}

for (const [kind, name, spec] of SEEDS) {
  logs.set(keyOf(kind, name), history(kind, name, spec));
  store.set(keyOf(kind, name), { kind, name, version: 4, spec: clone(spec), updated_at: at(5), updated_by: 'ops-agent' });
}

function logOf(kind: ObjectKind, name: string): Change[] {
  const k = keyOf(kind, name);
  if (!logs.has(k)) logs.set(k, history(kind, name, store.get(k)?.spec ?? {}));
  return logs.get(k)!;
}

// asObject is a stored object as the server lists it, with its former names when it has some.
const asObject = (s: Stored): ApiObject => {
  const former = formerNames.get(keyOf(s.kind, s.name));
  return { project: 'demo', ...clone(s), spec: s.spec as never, ...(former?.length ? { former_names: [...former] } : {}) };
};

const notFound = (what: string) => ({ status: 404, body: { error: { code: 'not_found', message: `${what} does not exist` } } });
const invalid = (message: string) => ({ status: 400, body: { error: { code: 'invalid', message } } });
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

// PRIVACY_CHECK is the privacy check of support.reply: its zdr requirement, which two vendors meet, and
// an override that asks for a region no vendor of its route declares.
const PRIVACY_CHECK: PrivacyCheck = {
  requirements: [{ scope: 'operation support.reply', need: 'zdr', met_by: ['fake-a', 'fake-b'] }],
  unmet: [{
    override: 'tenant-ap.support.reply', operation: 'support.reply', need: 'zdr, region=ap',
    reasons: ['fake-a (region: eu-west-1 is not in ap)', 'fake-b (region: us is not in ap)', 'fake-c (zdr: not declared)'],
  }],
};

// draft is what a write of spec would do to the stored object, before its change gets an id: the change's
// fields and the object it stores. spec null deletes.
function draft(kind: ObjectKind, name: string, spec: unknown, meta: SetWriteMeta & { onBehalfOf?: string }) {
  const current = store.get(keyOf(kind, name));
  const version = (current?.version ?? 0) + 1;
  const now = new Date().toISOString();
  const next: Stored = { kind, name, version, spec: clone(spec), updated_at: now, updated_by: 'ana@example.com' };
  const fields = {
    kind, name, version, before: (current?.spec ?? null) as never, after: (spec ?? null) as never, reason: meta.reason,
    actor: 'ana@example.com', actor_kind: 'user' as const, created_at: now,
    ...(meta.onBehalfOf ? { on_behalf_of: meta.onBehalfOf } : {}),
    ...(meta.revertOf ? { revert_of: meta.revertOf } : {}),
    ...(meta.changeSet ? { change_set: meta.changeSet } : {}),
  };
  return { fields, next };
}

// record makes one change, adds it to the object's history and stores its result: spec null deletes. The
// PUT route, the revert route and the demo's change sets all write through it.
function record(kind: ObjectKind, name: string, spec: unknown, meta: SetWriteMeta & { onBehalfOf?: string }): Change {
  const { fields, next } = draft(kind, name, spec, meta);
  const c = change(fields);
  logOf(kind, name).unshift(c);
  if (spec === null) store.delete(keyOf(kind, name));
  else store.set(keyOf(kind, name), next);
  return c;
}

// What a rename rewrites in the demo: every value of field equal to the old name, at any depth, in the
// specs of these kinds (a model is named by settings.model and picks.models[].model, a group by group, an
// operation by an override's operation).
const RENAMES: Partial<Record<ObjectKind, { field: string; in: ObjectKind[] }>> = {
  operation: { field: 'operation', in: ['override'] },
  model: { field: 'model', in: ['operation', 'group', 'override', 'settings'] },
  group: { field: 'group', in: ['operation'] },
};

// vendorRenameRefusal is the server's refusal to rename a vendor that holds tenant keys: each is sealed to the
// vendor's name. Dry runs get it too. The server checks it after the new name is found free.
export function vendorRenameRefusal(name: string): { status: number; body: unknown } | undefined {
  const n = liveTenantKeys(name);
  if (!n) return undefined;
  const keys = n === 1 ? '1 tenant key' : `${n} tenant keys`;
  return { status: 409, body: { error: { code: 'conflict', message: `vendor ${name} holds ${keys}, each sealed to the vendor's name; revoke them, rename the vendor, then add them again under the new name` } } };
}

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);

// renamedVendorRefs is spec with every place it names vendor from renamed to `to`: a model's route entries,
// and the vendor lists of an operation's, a variant's, a group's and an override's settings and of the
// project's defaults. undefined when spec names from nowhere.
export function renamedVendorRefs(kind: string, spec: unknown, from: string, to: string): unknown | undefined {
  const s = clone(spec);
  if (!isObj(s)) return undefined;
  let hit = false;
  const retarget = (o: unknown, key: string) => {
    if (!isObj(o)) return;
    const v = o[key];
    if (v === from) {
      o[key] = to;
      hit = true;
    } else if (Array.isArray(v) && v.includes(from)) {
      o[key] = v.map((x) => (x === from ? to : x));
      hit = true;
    }
  };
  if (kind === 'model') {
    for (const t of Array.isArray(s.route) ? s.route : []) {
      for (const e of isObj(t) && Array.isArray(t.vendors) ? t.vendors : []) retarget(e, 'vendor');
    }
  }
  retarget(s.settings, 'vendors');
  retarget(s.defaults, 'vendors');
  for (const v of Array.isArray(s.variants) ? s.variants : []) retarget(isObj(v) ? v.settings : undefined, 'vendors');
  return hit ? s : undefined;
}

// VENDOR_HOLDERS are the kinds of this store that can name a vendor.
const VENDOR_HOLDERS: ObjectKind[] = ['model', 'operation', 'group', 'override', 'settings'];

function swap(v: unknown, field: string, from: string, to: string): unknown {
  if (Array.isArray(v)) return v.map((x) => swap(x, field, from, to));
  if (v === null || typeof v !== 'object') return v;
  return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, k === field && x === from ? to : swap(x, field, from, to)]));
}

let nextRenameSet = 900; // the demo's rename sets; the change-set fixtures number theirs from 10

// rename answers POST /admin/v1/objects/{kind}/{name}/rename as the server does for operations, models,
// groups and vendors, refusing in its order (internal/api/rename.go): the object takes the new name with its
// history (versions go on), every object that named it is rewritten, and two or more changes are one
// change set. A vendor that holds tenant keys is refused. A dry run answers the same with ids 0 and writes
// nothing.
function rename(req: ApiRequest, kind: ObjectKind, name: string) {
  const plan = RENAMES[kind];
  if (!plan && kind !== 'vendor') return invalid(`${/^[aeiou]/.test(kind) ? 'an' : 'a'} ${kind.replace(/_/g, ' ')} cannot be renamed yet`);
  const to = String((JSON.parse(req.body || '{}') as { to?: unknown }).to ?? '');
  if (!to) return invalid("to is required: the object's new name");
  if (!NAME.test(to)) return invalid(`${kind} name "${to}" must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit`);
  if (to === name) return invalid(`${kind} ${name} is already named ${name}`);
  const current = store.get(keyOf(kind, name));
  if (!current) return notFound(`${kind} ${name}`);
  if (store.has(keyOf(kind, to))) return { status: 409, body: { error: { code: 'conflict', message: `${kind} ${to} already exists` } } };
  const refusal = kind === 'vendor' ? vendorRenameRefusal(name) : undefined;
  if (refusal) return refusal;
  const holders = plan
    ? [...store.values()].filter((s) => plan.in.includes(s.kind))
      .map((s) => ({ s, spec: swap(s.spec, plan.field, name, to) })).filter((h) => !same(h.s.spec, h.spec))
    : [...store.values()].filter((s) => VENDOR_HOLDERS.includes(s.kind))
      .flatMap((s) => {
        const spec = renamedVendorRefs(s.kind, s.spec, name, to);
        return spec === undefined ? [] : [{ s, spec }];
      });
  const reason = req.headers['X-Bobr-Reason'] ?? '';
  const now = new Date().toISOString();
  const size = 1 + holders.length;
  const set = (id: number): ChangeSet => ({
    id, project: 'demo', title: `Rename ${kind} ${name} to ${to}`, note: reason, actor: 'ana@example.com', actor_kind: 'user', size, created_at: now,
  });
  const version = current.version + 1;
  const own = { kind, name: to, version, before: current.spec as never, after: current.spec as never, reason, actor: 'ana@example.com',
    actor_kind: 'user' as const, created_at: now, renamed_from: name };
  if (req.query.get('dry_run') === 'true') {
    const changes = [{ id: 0, project: 'demo', ...own }, ...holders.map((h) => ({ id: 0, project: 'demo', ...draft(h.s.kind, h.s.name, h.spec, { reason }).fields }))];
    return { body: { change_set: size >= 2 ? set(0) : null, changes, warnings: [] } satisfies BulkResult };
  }
  const id = size >= 2 ? nextRenameSet++ : undefined;
  const moved = move(kind, name, to, current.spec, { reason, ...(id ? { change_set: id } : {}) });
  const changes = [moved, ...holders.map((h) => record(h.s.kind, h.s.name, h.spec, { reason, changeSet: id }))];
  if (id) sets.set(id, { set: set(id), changes });
  return { body: { change_set: id ? set(id) : null, changes, warnings: [] } satisfies BulkResult };
}

// move gives the stored kind/name the name to and the spec spec, with its history: its changes take the new
// name and its versions go on. The old name keeps an empty log, as logOf would invent one for a name it has
// none for. more is the moving change's reason and its set or the change it reverts.
function move(kind: ObjectKind, name: string, to: string, spec: unknown, more: { reason: string; change_set?: number; revert_of?: number }): Change {
  const current = store.get(keyOf(kind, name))!;
  const now = new Date().toISOString();
  const version = current.version + 1;
  const log = logOf(kind, name);
  for (const c of log) c.name = to;
  logs.set(keyOf(kind, to), log);
  logs.set(keyOf(kind, name), []);
  store.delete(keyOf(kind, name));
  store.set(keyOf(kind, to), { ...current, name: to, version, spec: clone(spec), updated_at: now, updated_by: 'ana@example.com' });
  // Every name that led to name leads to to, name joins them, and to stops being one (recordRename on the server).
  const formers = [...(formerNames.get(keyOf(kind, name)) ?? []), name].filter((n) => n !== to);
  formerNames.delete(keyOf(kind, name));
  formerNames.set(keyOf(kind, to), [...new Set(formers)].sort());
  const moved = change({ kind, name: to, version, before: current.spec as never, after: spec as never, actor: 'ana@example.com',
    actor_kind: 'user', created_at: now, renamed_from: name, ...more });
  log.unshift(moved);
  return moved;
}

// revertRename answers the revert of a rename as the server does (internal/api/changes.go): a rename made
// alone is reverted by renaming the object back, with its spec from before; one made in a change set is
// refused, as only the set's undo also puts back what it rewrote.
function revertRename(req: ApiRequest, c: Change & { renamed_from: string }) {
  if (c.change_set) return invalid(`change ${c.id} renamed ${c.kind} ${c.renamed_from}; undo its change set ${c.change_set} to rename it back`);
  const kind = c.kind as ObjectKind;
  const current = store.get(keyOf(kind, c.name));
  if (!current) return notFound(`${kind} ${c.name}`);
  if (store.has(keyOf(kind, c.renamed_from))) return { status: 409, body: { error: { code: 'conflict', message: `${kind} ${c.renamed_from} already exists` } } };
  const reason = req.headers['X-Bobr-Reason'] ?? '';
  if (req.query.get('dry_run') === 'true') {
    const version = current.version + 1;
    const now = new Date().toISOString();
    return { body: { object: asObject({ ...current, name: c.renamed_from, version, spec: c.before, updated_at: now }), change: {
      id: 0, project: 'demo', kind, name: c.renamed_from, version, before: current.spec as never, after: c.before, reason, actor: 'ana@example.com',
      actor_kind: 'user', created_at: now, renamed_from: c.name, revert_of: c.id,
    } } satisfies WriteResult };
  }
  const back = move(kind, c.name, c.renamed_from, c.before, { reason, revert_of: c.id });
  return { body: { object: asObject(store.get(keyOf(kind, back.name))!), change: back } satisfies WriteResult };
}

// write answers a PUT or a revert as the server would: a dry run writes nothing and its change
// has id 0; a real write stores the new version and adds the change to the object's history. The
// note is optional: a write with none stores an empty reason.
function write(req: ApiRequest, kind: ObjectKind, name: string, spec: unknown, revertOf?: number) {
  const meta = { reason: req.headers['X-Bobr-Reason'] ?? '', revertOf, onBehalfOf: req.headers['X-Bobr-On-Behalf-Of'] };
  const current = store.get(keyOf(kind, name));
  if (current && same(current.spec, spec)) {
    return { body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: asObject(current) } satisfies NoChange };
  }
  if (req.query.get('dry_run') === 'true') {
    const { fields, next } = draft(kind, name, spec, meta);
    return { body: { object: asObject(spec === null ? { ...current!, version: next.version } : next), change: { id: 0, project: 'demo', ...fields } } satisfies WriteResult };
  }
  const c = record(kind, name, spec, meta);
  return { body: { object: asObject(spec === null ? { ...current!, version: c.version } : store.get(keyOf(kind, name))!), change: c } satisfies WriteResult };
}

// The registry kinds this store holds write through record in a change set too. The settings object is left
// out: in the demo the observability fixtures answer its routes first, so a set written here would not show
// there. Settings, families, budgets, prompts and the rest keep their own screens' stores, and the change
// that lets a list edit them in bulk registers their kind.
for (const kind of ['vendor', 'model', 'group', 'operation', 'override'] as const) {
  registerSetKind(kind, {
    get: (name) => {
      const s = store.get(keyOf(kind, name));
      return s && { version: s.version, spec: clone(s.spec) };
    },
    write: (name, spec, meta) => record(kind, name, spec, meta),
  });
}

// An undo of a rename set renames the object back through move first, as the server's undo does.
registerSetMover((kind, from, to, spec, meta) => move(kind as ObjectKind, from, to, spec, meta));

// A bulk rename of these kinds renames each object as their one-at-a-time rename does.
for (const kind of ['operation', 'model', 'group', 'vendor'] as const) registerRenamer(kind, (req, name) => rename(req, kind, name));

// allChanges is what GET /admin/v1/changes lists with no name: every object's changes, newest first (the
// same moment by id), kind's only when given. A change set's changes count too: a set can hold a kind whose
// fixtures keep their own history. A change of this store in a set is the same object in both, so it is
// listed once.
function allChanges(kind: string | null): Change[] {
  const all = new Set<Change>([...[...logs.values()].flat(), ...[...sets.values()].flatMap((s) => s.changes)]);
  return [...all].filter((c) => !kind || c.kind === kind)
    .sort((a, b) => (a.created_at === b.created_at ? b.id - a.id : a.created_at < b.created_at ? 1 : -1));
}

// The server refuses deleting an operation an override still names, unless the same set deletes that override
// or points it elsewhere, one sentence per operation (internal/store/refs.go): "operation support.reply is still
// used by override tenant-7.support.reply, override tenant-ap.support.reply".
registerSetGuard((plan) => {
  const planned = new Map(plan.map((w) => [keyOf(w.kind, w.name), w.after]));
  const used: string[] = [];
  for (const w of plan) {
    if (w.kind !== 'operation' || w.after !== null) continue;
    const by = [...store.values()]
      .filter((s) => s.kind === 'override')
      .filter((s) => {
        const k = keyOf('override', s.name);
        const spec = (planned.has(k) ? planned.get(k) : s.spec) as { operation?: string } | null;
        return spec?.operation === w.name;
      })
      .map((s) => `override ${s.name}`)
      .sort();
    if (by.length) used.push(`operation ${w.name} is still used by ${by.join(', ')}`);
  }
  return used.length ? { status: 409, code: 'conflict', message: used.sort().join('; ') } : undefined;
});

// As the server (internal/store/vendors.go): an operation with a type runs only a model whose types hold it. Each
// chain a call can run is resolved as the set leaves the registry, nearest level first, and the first level that
// sets a model wins: the operation's own (skipped when it has variants: every call runs a variant), each variant's
// (variant, operation, group, project defaults), and an override's (override, operation, group, defaults; skipped
// when it sets no model on an operation with variants). An unsorted operation's group and defaults do not count. A
// family name is not in the store as a model, so the check skips it, as the thinking check does. A PUT runs it on its
// one object, as the store checks every write (internal/store/vendors.go).
type Block = { model?: string } | undefined;
const typeRefusal: SetGuard = (plan) => {
  const planned = new Map(plan.map((w) => [keyOf(w.kind, w.name), w.after]));
  const read = (kind: string, name: string): unknown => (planned.has(keyOf(kind, name)) ? planned.get(keyOf(kind, name)) : store.get(keyOf(kind, name))?.spec);
  const defaults = (read('settings', 'project') as SettingsSpec | null | undefined)?.defaults;
  const groupOf = (name: string): Block => (read('group', name) as GroupSpec | null | undefined)?.settings;
  for (const w of plan) {
    if (!w.after || (w.kind !== 'operation' && w.kind !== 'override')) continue;
    let opName = w.name;
    let op: OperationSpec;
    let chains: Block[][];
    let untypedFirst: boolean;
    if (w.kind === 'operation') {
      op = w.after as OperationSpec;
      const wide = [groupOf(op.group), defaults];
      chains = [[op.settings, ...wide], ...(op.variants ?? []).map((v) => [v.settings, op.settings, ...wide])];
      untypedFirst = (op.variants ?? []).length > 0;
    } else {
      const o = w.after as OverrideSpec;
      const found = o.operation ? (read('operation', o.operation) as OperationSpec | null | undefined) : undefined;
      if (!o.operation || !found) continue; // an override of a group, or of no operation, has no type to check
      [opName, op] = [o.operation, found];
      chains = [[o.settings, op.settings, groupOf(op.group), defaults]];
      untypedFirst = (op.variants ?? []).length > 0 && !o.settings?.model;
    }
    if (!op.type) continue;
    for (const [i, chain] of chains.entries()) {
      const at = chain.findIndex((b) => b?.model);
      if ((i === 0 && untypedFirst) || at < 0 || (op.group === 'unsorted' && at >= chain.length - 2)) continue;
      const name = chain[at]!.model!;
      const spec = read('model', name) as ModelSpec | null | undefined;
      if (!spec || !(spec.route ?? []).length) continue;
      if (!(spec.types ?? []).includes(op.type)) {
        return { status: 400, code: 'invalid', message: `operation ${opName}: model ${name} does not serve ${op.type} calls` };
      }
    }
  }
  return undefined;
};
registerSetGuard(typeRefusal);

// As the server does on a dry run, the demo warns about each changed operation whose model lacks the thinking level
// it runs with, and says where a level it does not set itself comes from: "operation support.classify takes
// thinking low from the project defaults, but model mid-1 has no thinking control: no level is sent". (The server
// refuses an own level the operation's own model lacks; the bulk drawers never send one.) A family name as a model
// is not in the store as a model, so the check skips it: the demo's operations name models.
const joined = (xs: readonly string[]) => (xs.length < 2 ? xs.join('') : `${xs.slice(0, -1).join(', ')} and ${xs[xs.length - 1]}`);
registerSetCheck((planned) => planned.flatMap((c) => {
  if (c.kind !== 'operation' || !c.after) return [];
  const op = c.after as unknown as OperationSpec;
  const unsorted = op.group === 'unsorted';
  const group = unsorted ? undefined : (store.get(keyOf('group', op.group))?.spec as GroupSpec | undefined)?.settings;
  const project = (store.get(keyOf('settings', 'project'))?.spec as SettingsSpec | undefined)?.defaults;
  const model = op.settings?.model ?? (unsorted ? undefined : group?.model ?? project?.model);
  const level = op.settings?.thinking ?? group?.thinking ?? project?.thinking;
  const spec = model ? (store.get(keyOf('model', model))?.spec as ModelSpec | undefined) : undefined;
  if (!level || !spec) return [];
  const levels: readonly string[] = levelsOf(spec);
  // None asked of a model with no thinking control is no mismatch: no thinking is what it gets.
  if (levels.includes(level) || (levels.length === 0 && level === 'none')) return [];
  const sent = nearestLevel(levels, level);
  const from = op.settings?.thinking ? '' : group?.thinking ? `group ${op.group}` : 'the project defaults';
  const asks = from ? `takes thinking ${level} from ${from}` : `asks for thinking ${level}`;
  const message = sent
    ? `operation ${c.name} ${asks}, but model ${model} has only ${joined(levels)}: it is sent ${sent}`
    : `operation ${c.name} ${asks}, but model ${model} has no thinking control: no level is sent`;
  return [{ name: 'thinking_level', ok: false, advisory: true, message }];
}));

// storeLevels is the demo's registry as the thinking refusal rule reads it. A family name as a model is not in the
// store as a model, so the rule skips it, as the set check above does: the demo's operations name models.
const storeLevels: LevelSource = {
  group: (name) => (store.get(keyOf('group', name))?.spec as GroupSpec | undefined)?.settings,
  defaults: () => (store.get(keyOf('settings', 'project'))?.spec as SettingsSpec | undefined)?.defaults,
  levels: (name) => {
    const spec = store.get(keyOf('model', name))?.spec as ModelSpec | undefined;
    return spec ? { model: name, levels: levelsOf(spec) } : undefined;
  },
  operation: (name) => store.get(keyOf('operation', name))?.spec as OperationSpec | undefined,
};

// refusalsText is the store's refusal message for refused, as thinking.Refusals writes it (internal/thinking/runs.go):
// the sentences joined by "; ", once for the variants of one operation whose sentences differ only in the variant.
// When those are all of its variants the sentence names the operation alone, else the variants after it: "operation
// support.reply (variants default and b) asks for thinking medium, but model small-2 has only none and low".
function refusalsText(refused: Refused[], variants: number): string {
  const out: { subject: string; rest: string; variants: string[] }[] = [];
  for (const x of refused) {
    const subject = x.variant ? x.subject.slice(0, -` variant ${x.variant}`.length) : x.subject;
    const rest = refusalText(x).slice(x.subject.length);
    let s = x.variant ? out.find((o) => o.variants.length > 0 && o.subject === subject && o.rest === rest) : undefined;
    if (!s) out.push((s = { subject, rest, variants: [] }));
    if (x.variant) s.variants.push(x.variant);
  }
  return out.map((s) => {
    const n = s.variants.length;
    const who = n === 1 ? `${s.subject} variant ${s.variants[0]}` : n > 1 && n < variants ? `${s.subject} (variants ${joined(s.variants)})` : s.subject;
    return who + s.rest;
  }).join('; ');
}

// thinkingRefusal is the store's refusal of a PUT that makes an operation or an override ask for its own level of a
// model that lacks it (internal/store/thinking_check.go), in the server's words, or undefined.
function thinkingRefusal(kind: ObjectKind, name: string, spec: unknown) {
  const before = store.get(keyOf(kind, name))?.spec;
  const refused = kind === 'operation' ? operationRefusals(storeLevels, name, spec as OperationSpec, before as OperationSpec | undefined)
    : kind === 'override' ? overrideRefusals(storeLevels, name, spec as OverrideSpec, before as OverrideSpec | undefined) : [];
  const variants = kind === 'operation' ? ((spec as OperationSpec).variants?.length ?? 0) : 0;
  return refused.length ? invalid(refusalsText(refused, variants)) : undefined;
}

// modelsNamed is every model a spec names: a settings block's, a variant's or a pick's model, and a family's
// current model. The demo's stand-in for the server's reference rules.
function modelsNamed(v: unknown, out: string[] = []): string[] {
  if (Array.isArray(v)) v.forEach((x) => modelsNamed(x, out));
  else if (v !== null && typeof v === 'object') {
    for (const [k, x] of Object.entries(v)) {
      if ((k === 'model' || k === 'current') && typeof x === 'string') out.push(x);
      else modelsNamed(x, out);
    }
  }
  return out;
}

// The server refuses to delete a model something still names, reading the registry as the set leaves it: 409
// conflict, "model large-1 is still used by operation agents.plan, operation support.reply". So does the demo.
registerSetGuard((plan) => {
  const gone = new Set(plan.filter((p) => p.kind === 'model' && p.after === null).map((p) => p.name));
  if (!gone.size) return undefined;
  const after = new Map([...store.values()].map((s) => [`${s.kind} ${s.name}`, s.spec as unknown]));
  for (const p of plan) {
    if (p.after === null) after.delete(`${p.kind} ${p.name}`);
    else after.set(`${p.kind} ${p.name}`, p.after);
  }
  const users = new Map<string, Set<string>>();
  for (const [who, spec] of after) {
    for (const m of modelsNamed(spec)) if (gone.has(m)) users.set(m, (users.get(m) ?? new Set<string>()).add(who));
  }
  if (!users.size) return undefined;
  const used = [...users].map(([m, who]) => `model ${m} is still used by ${[...who].sort().join(', ')}`).sort();
  return { status: 409, code: 'conflict', message: used.join('; ') };
});

// ordersIn is every settings block in a spec that names its model and a vendor order together.
function ordersIn(v: unknown, out: { model: string; vendors: string[] }[] = []): { model: string; vendors: string[] }[] {
  if (Array.isArray(v)) v.forEach((x) => ordersIn(x, out));
  else if (v !== null && typeof v === 'object') {
    const o = v as Record<string, unknown>;
    if (typeof o.model === 'string' && Array.isArray(o.vendors)) {
      out.push({ model: o.model, vendors: o.vendors.filter((x): x is string => typeof x === 'string') });
    }
    Object.values(o).forEach((x) => ordersIn(x, out));
  }
  return out;
}

// The server refuses a model write that takes out of its route a vendor an operation, a group or an override still
// orders, reading the registry as the set leaves it: 400 invalid, "operation agents.plan: vendors names fake-c,
// which is not in the route of model large-1". So does the demo, for a block that names its model and its order
// together.
registerSetGuard((plan) => {
  const routes = new Map(plan.filter((p) => p.kind === 'model' && p.after !== null)
    .map((p) => [p.name, (p.after as { route?: { vendors?: { vendor: string }[] }[] }).route ?? []]));
  if (!routes.size) return undefined;
  const after = new Map([...store.values()].map((s) => [`${s.kind} ${s.name}`, s.spec as unknown]));
  for (const p of plan) {
    if (p.after === null) after.delete(`${p.kind} ${p.name}`);
    else after.set(`${p.kind} ${p.name}`, p.after);
  }
  for (const [who, spec] of after) {
    for (const { model, vendors } of ordersIn(spec)) {
      const route = routes.get(model);
      const gone = route && vendors.find((name) => !route.some((t) => (t.vendors ?? []).some((e) => e.vendor === name)));
      if (gone) return { status: 400, code: 'invalid', message: `${who}: vendors names ${gone}, which is not in the route of model ${model}` };
    }
  }
  return undefined;
});

// EXPERIMENT_OPERATIONS are the experiments the experiments fixtures hold, by the operation each runs on,
// drafts or running: the server refuses to delete an operation one of them names.
const EXPERIMENT_OPERATIONS: Record<string, string> = { 'reply-thinking': 'support.reply', 'classify-small': 'support.classify' };

// operationUsers names what still uses an operation, as the server's refusal of its delete names them.
function operationUsers(name: string): string[] {
  const overrides = [...store.values()].filter((s) => s.kind === 'override' && (s.spec as { operation?: string }).operation === name)
    .map((s) => `override ${s.name}`);
  const experiments = Object.entries(EXPERIMENT_OPERATIONS).filter(([, op]) => op === name).map(([e]) => `experiment ${e}`);
  return [...experiments, ...overrides].sort();
}

// secretVersions is each demo secret's version: the seeds' secrets exist, at version 1.
const secretVersions = new Map<string, number>();

// vendorKey answers POST /admin/v1/vendors/{name}/key as the server does, with no vendor to ask: a key that
// starts with sk-wrong is refused by the vendor, one that starts with sk-down finds the vendor not answering,
// any other is taken. A dry run stores nothing; no answer holds the key.
function vendorKey(req: ApiRequest, name: string) {
  const v = store.get(keyOf('vendor', name));
  if (!v) return notFound(`vendor ${name}`);
  const spec = v.spec as { base_url?: string; key_ref?: string };
  if (!spec.key_ref) return invalid(`vendor ${name} has no key_ref: set one first, like bobr set vendor ${name} --patch '{"key_ref":"${name}"}'`);
  const body = JSON.parse(req.body ?? '{}') as { value?: string; check?: boolean };
  if (!body.value) return invalid('value is required');
  const check = body.check !== false;
  if (check && body.value.startsWith('sk-wrong')) return invalid(`${name} refused the key: GET ${spec.base_url}/models: HTTP 401`);
  if (check && body.value.startsWith('sk-down')) {
    return invalid(`could not check the key with ${name}: GET ${spec.base_url}/models: connection refused; send "check": false to store it unchecked`);
  }
  const secret = spec.key_ref;
  const also = [...store.values()]
    .filter((s) => s.kind === 'vendor' && s.name !== name && (s.spec as { key_ref?: string }).key_ref === secret)
    .map((s) => s.name)
    .sort();
  const version = (secretVersions.get(secret) ?? 1) + 1;
  const fields = {
    kind: 'secret', name: secret, version, before: { name: secret } as never, after: { name: secret } as never,
    reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: new Date().toISOString(),
  } as Omit<Change, 'id' | 'project'>;
  if (req.query.get('dry_run') === 'true') return { body: { change: { id: 0, project: 'demo', ...fields }, checked: check, also_used_by: also } };
  secretVersions.set(secret, version);
  return { body: { change: change(fields), checked: check, also_used_by: also } };
}

export const fixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: /^\/admin\/v1\/objects\/([a-z_]+)$/,
    reply: (_req, m) => ({
      body: [...store.values()].filter((s) => s.kind === m![1]).sort((a, b) => (a.name < b.name ? -1 : 1)).map(asObject),
    }),
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/,
    reply: (_req, m) => {
      const s = store.get(keyOf(m![1], decodeURIComponent(m![2])));
      return s ? { body: asObject(s) } : notFound(`${m![1]} ${m![2]}`);
    },
  },
  {
    method: 'PUT',
    path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/,
    reply: (req, m) => {
      const kind = m![1] as ObjectKind;
      const name = decodeURIComponent(m![2]);
      const body = JSON.parse(req.body ?? '{}') as { spec?: unknown; expected_version?: number };
      if (typeof body.spec !== 'object' || body.spec === null || Array.isArray(body.spec)) return invalid('spec must be an object');
      const stored = store.get(keyOf(kind, name))?.version ?? 0;
      if (body.expected_version !== undefined && body.expected_version !== stored) {
        return { status: 409, body: { error: { code: 'conflict', message: `${kind} ${name} is at version ${stored}, not ${body.expected_version}` } } };
      }
      const refused = thinkingRefusal(kind, name, body.spec);
      if (refused) return refused;
      const typed = typeRefusal([{ kind, name, after: body.spec }]);
      if (typed) return invalid(typed.message);
      return write(req, kind, name, body.spec);
    },
  },
  {
    method: 'POST',
    path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)\/rename$/,
    reply: (req, m) => rename(req, m![1] as ObjectKind, decodeURIComponent(m![2])),
  },
  { method: 'POST', path: /^\/admin\/v1\/vendors\/([^/]+)\/key$/, reply: (req, m) => vendorKey(req, decodeURIComponent(m![1])) },
  {
    // A delete keeps the deleted version in the history, as a write of null. A group an operation still uses
    // is refused, as the server refuses it, naming the operations.
    method: 'DELETE',
    path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/,
    reply: (req, m) => {
      const kind = m![1] as ObjectKind;
      const name = decodeURIComponent(m![2]);
      const current = store.get(keyOf(kind, name));
      if (!current) return notFound(`${kind} ${name}`);
      const expected = req.query.get('expected_version');
      if (expected !== null && Number(expected) !== current.version) {
        return { status: 409, body: { error: { code: 'conflict', message: `${kind} ${name} is at version ${current.version}, not ${expected}` } } };
      }
      const users = kind === 'group'
        ? [...store.values()].filter((s) => s.kind === 'operation' && (s.spec as { group?: string }).group === name).map((s) => `operation ${s.name}`).sort()
        : [];
      if (kind === 'operation') users.push(...operationUsers(name));
      if (users.length) return { status: 409, body: { error: { code: 'conflict', message: `${kind} ${name} is still used by ${users.join(', ')}` } } };
      return write(req, kind, name, null);
    },
  },
  {
    method: 'POST',
    path: /^\/admin\/v1\/changes\/(\d+)\/revert$/,
    reply: (req, m) => {
      const c = changes.get(Number(m![1]));
      if (!c) return notFound(`change ${m![1]}`);
      if (c.kind === 'key' || c.kind === 'secret') return invalid(`a ${c.kind} change cannot be reverted`);
      if (c.renamed_from && c.renamed_from !== c.name) return revertRename(req, { ...c, renamed_from: c.renamed_from });
      if (c.before === null && !store.has(keyOf(c.kind, c.name))) return invalid(`${c.kind} ${c.name} is already gone`);
      return write(req, c.kind as ObjectKind, c.name, c.before ?? null, c.id);
    },
  },
  // Replace a model everywhere: the demo's planner over every object where used searches (this store's, and the
  // budgets, families and judges as their change-set stores hold them), writing one change set.
  { method: 'POST', path: '/admin/v1/models/replace', reply: (req) => replaceReply(req, replaceObjects) },
  // Import a catalog model: each vendor needs a current listing of the identity, and the model's route is
  // the tiers, each vendor at its own id for the model. As on the server, a taken name is a conflict, the
  // model's price is the first priced vendor's offer, and a vendor whose offer differs keeps its own.
  {
    method: 'POST',
    path: /^\/admin\/v1\/catalog\/models\/([^/]+)\/([^/]+)\/import$/,
    reply: (req, m) => {
      const id = `${decodeURIComponent(m![1])}/${decodeURIComponent(m![2])}`;
      const body = JSON.parse(req.body ?? '{}') as { name?: string; tiers?: string[][] };
      const name = body.name ?? '';
      if (store.has(keyOf('model', name))) return { status: 409, body: { error: { code: 'conflict', message: `model ${name} already exists` } } };
      const listed = listingsAt(Date.now()).filter((l) => l.model_id === id && !l.gone_since);
      const priceAt = (v: string) => OFFERS.find((o) => o.provider === v && o.model_id === id)?.price;
      const route: { vendors: { vendor: string; vendor_model: string; price?: unknown }[] }[] = [];
      for (const tier of body.tiers ?? []) {
        const vendors = [];
        for (const v of tier) {
          const l = listed.find((x) => x.vendor === v);
          if (!l) return invalid(`vendor ${v} has no current listing of ${id}`);
          vendors.push({ vendor: v, vendor_model: l.vendor_model });
        }
        if (vendors.length) route.push({ vendors });
      }
      if (!route.length) return invalid('tiers must name at least one vendor');
      const price = route.flatMap((t) => t.vendors).map((rv) => priceAt(rv.vendor)).find(Boolean);
      for (const rv of route.flatMap((t) => t.vendors)) {
        const own = priceAt(rv.vendor);
        if (own && !same(own, price)) rv.price = own;
      }
      return write(req, 'model', name, { catalog: id, types: ['chat'], ...(price ? { price } : {}), route });
    },
  },
  {
    // As the server's duplicateModel: the source's spec copied under `to`, aliases dropped, never over an
    // existing model. The app sends only `to`, so catalog and vendor_models are not read here.
    method: 'POST',
    path: /^\/admin\/v1\/models\/([^/]+)\/duplicate$/,
    reply: (req, m) => {
      const from = decodeURIComponent(m![1]);
      const to = (JSON.parse(req.body || '{}') as { to?: string }).to ?? '';
      if (!to) return invalid("to is required: the new model's name");
      if (to === from) return invalid(`to must differ from ${from}`);
      const src = store.get(keyOf('model', from));
      if (!src) return notFound(`model ${from}`);
      if (!NAME.test(to)) return invalid(`model name "${to}" must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit`);
      const taken = store.get(keyOf('model', to));
      if (taken) {
        return { status: 409, body: { error: { code: 'conflict', message: `model ${to} already exists, at version ${taken.version}; the write expected version 0` } } };
      }
      const spec = clone(src.spec) as { aliases?: unknown; route?: { vendors?: { vendor: string; vendor_model: string }[] }[] };
      delete spec.aliases;
      const warnings: S['CheckResult'][] = [];
      const warned = new Set<string>();
      const renamed: string[] = [];
      for (const v of (spec.route ?? []).flatMap((t) => t.vendors ?? [])) {
        if (v.vendor_model === from) {
          v.vendor_model = to;
          if (!renamed.includes(v.vendor)) renamed.push(v.vendor);
        } else if (!warned.has(`${v.vendor} ${v.vendor_model}`)) {
          warned.add(`${v.vendor} ${v.vendor_model}`);
          warnings.push({
            name: 'duplicate', ok: false, advisory: true,
            message: `${v.vendor} keeps vendor model ${v.vendor_model} from ${from}: give its id for ${to} as the vendor model`,
          });
        }
      }
      if (renamed.length) warnings.push({ name: 'duplicate', ok: false, advisory: true, message: renamedNote(renamed, from, to) });
      const out = write(req, 'model', to, spec);
      return warnings.length ? { body: { ...out.body, warnings } } : out;
    },
  },
  {
    method: 'GET',
    path: '/admin/v1/privacy/check',
    reply: (req) => ({ body: req.query.get('operation') === 'support.reply' ? PRIVACY_CHECK : { requirements: [], unmet: [] } }),
  },
  {
    method: 'GET',
    path: '/admin/v1/changes',
    reply: (req) => {
      const name = req.query.get('name');
      const setId = Number(req.query.get('change_set') ?? 0);
      const collapse = req.query.get('collapse') === 'sets';
      let all = name ? logOf((req.query.get('kind') ?? 'operation') as ObjectKind, name) : allChanges(req.query.get('kind'));
      if (setId) all = all.filter((c) => c.change_set === setId);
      if (collapse) {
        // Each set once, as its newest change: the list is newest first, so the first one seen. The whole
        // list is collapsed before it is cut into pages, so a later page does not bring a set back.
        const seen = new Set<number>();
        all = all.filter((c) => {
          if (!c.change_set) return true;
          if (seen.has(c.change_set)) return false;
          seen.add(c.change_set);
          return true;
        });
      }
      const limit = Number(req.query.get('limit') ?? 50);
      const from = Number(req.query.get('cursor') ?? 0);
      const page = all.slice(from, from + limit);
      const next_cursor = from + limit < all.length ? String(from + limit) : '';
      if (!setId && !collapse) return { body: { changes: page, next_cursor } satisfies ChangeList };
      // The sets the page's changes belong to, in id order.
      const ids = [...new Set(page.flatMap((c) => (c.change_set ? [c.change_set] : [])))].sort((a, b) => a - b);
      const change_sets = ids.flatMap((i) => (sets.has(i) ? [setOf(sets.get(i)!)] : []));
      return { body: { changes: page, next_cursor, change_sets } satisfies ChangeList };
    },
  },
];

// ---- Vendor presets, the adapter list and the mapped vendor fake-j, with its test route. The presets are the
// ones bobr ships, with their public URLs; fake-j is the example of the mapped adapter.
type S = components['schemas'];
type VendorSpec = S['VendorSpec'];
const preset = (name: string, adapter: string, base_url: string, types: S['OperationType'][], docs_url: string, more: Partial<S['Preset']> = {}): S['Preset'] => ({
  name, adapter, base_url, ...more, types, docs_url,
});
export const PRESETS: S['Preset'][] = [
  preset('anthropic', 'anthropic', 'https://api.anthropic.com', ['chat'], 'https://docs.anthropic.com/en/api/overview'),
  preset('azure-openai', 'openai', '', ['chat', 'embedding'], 'https://learn.microsoft.com/azure/ai-foundry/openai/reference', { key_header: 'api-key' }),
  preset('bedrock', 'bedrock', 'https://bedrock-runtime.{region}.amazonaws.com', ['chat'], 'https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_Converse.html', { auth: 'aws_sigv4' }),
  preset('cerebras', 'openai', 'https://api.cerebras.ai/v1', ['chat'], 'https://inference-docs.cerebras.ai/api-reference/chat-completions', { dialect: { thinking: 'reasoning_effort' } }),
  preset('deepgram', 'deepgram', 'https://api.deepgram.com', ['transcription', 'speech'], 'https://developers.deepgram.com/reference'),
  preset('deepseek', 'openai', 'https://api.deepseek.com', ['chat'], 'https://api-docs.deepseek.com/', { dialect: { thinking: 'none' } }),
  preset('elevenlabs', 'elevenlabs', 'https://api.elevenlabs.io', ['speech', 'transcription'], 'https://elevenlabs.io/docs/api-reference'),
  preset('fireworks', 'openai', 'https://api.fireworks.ai/inference/v1', ['chat', 'embedding'], 'https://docs.fireworks.ai/api-reference', { dialect: { thinking: 'reasoning_effort' } }),
  preset('gemini', 'gemini', 'https://generativelanguage.googleapis.com/v1beta', ['chat', 'embedding'], 'https://ai.google.dev/api', { platform: 'ai_studio' }),
  preset('groq', 'openai', 'https://api.groq.com/openai/v1', ['chat', 'transcription'], 'https://console.groq.com/docs/api-reference', { dialect: { thinking: 'reasoning_effort' } }),
  preset('lmstudio', 'openai', 'http://localhost:1234/v1', ['chat', 'embedding'], 'https://lmstudio.ai/docs/app/api/endpoints/openai', { dialect: { thinking: 'none' } }),
  preset('mistral', 'mistral', 'https://api.mistral.ai', ['ocr'], 'https://docs.mistral.ai/api/'),
  preset('ollama', 'openai', 'http://localhost:11434/v1', ['chat', 'embedding'], 'https://github.com/ollama/ollama/blob/main/docs/openai.md', { dialect: { thinking: 'none' } }),
  preset('openai', 'openai', 'https://api.openai.com/v1', ['chat', 'embedding', 'transcription', 'speech', 'image'], 'https://platform.openai.com/docs/api-reference'),
  preset('openrouter', 'openai', 'https://openrouter.ai/api/v1', ['chat'], 'https://openrouter.ai/docs/api-reference/overview', { dialect: { thinking: 'reasoning', cost_field: 'openrouter' } }),
  preset('together', 'openai', 'https://api.together.xyz/v1', ['chat', 'embedding', 'rerank'], 'https://docs.together.ai/reference'),
  preset('vertex-anthropic', 'anthropic', 'https://{region}-aiplatform.googleapis.com', ['chat'], 'https://cloud.google.com/vertex-ai/generative-ai/docs/partner-models/claude', {
    auth: 'google_service_account', platform: 'vertex',
  }),
  preset('vertex-gemini', 'gemini', 'https://{region}-aiplatform.googleapis.com', ['chat'], 'https://cloud.google.com/vertex-ai/generative-ai/docs/model-reference/inference', {
    auth: 'google_service_account', platform: 'vertex',
  }),
  preset('vllm', 'openai', 'http://localhost:8000/v1', ['chat', 'embedding', 'rerank'], 'https://docs.vllm.ai/en/latest/serving/openai_compatible_server.html', { dialect: { thinking: 'chat_template_kwargs' } }),
  preset('xai', 'openai', 'https://api.x.ai/v1', ['chat', 'image'], 'https://docs.x.ai/docs/api-reference', { dialect: { thinking: 'reasoning_effort' } }),
];
// ADAPTERS is what GET /admin/v1/adapters answers on the real binary.
const adapter = (name: string, types: S['OperationType'][], auth: string[], key_header: string, dialects = false): S['AdapterInfo'] => ({ name, types, auth, key_header, dialects });
export const ADAPTERS: S['AdapterInfo'][] = [
  adapter('anthropic', ['chat'], ['header', 'google_service_account'], 'x-api-key'),
  adapter('bedrock', ['chat'], ['header', 'aws_sigv4'], 'Authorization'),
  adapter('deepgram', ['transcription', 'speech'], ['header'], 'Authorization'),
  adapter('elevenlabs', ['transcription', 'speech'], ['header'], 'xi-api-key'),
  adapter('gemini', ['chat', 'embedding'], ['header', 'google_service_account'], 'x-goog-api-key'),
  adapter('mapped', ['chat', 'embedding', 'rerank', 'evaluation', 'ocr', 'image', 'transcription'], ['header'], 'Authorization'),
  adapter('mistral', ['ocr'], ['header'], 'Authorization'),
  adapter('openai', ['chat', 'embedding', 'rerank', 'transcription', 'speech', 'image'], ['header'], '', true),
  adapter('wire', ['evaluation', 'chat', 'embedding', 'rerank', 'transcription', 'speech', 'ocr', 'image'], ['header'], ''),
];
export const FAKE_J: VendorSpec = {
  adapter: 'mapped', base_url: 'http://127.0.0.1:9923', key_header: 'X-Judge-Key',
  mapping: {
    evaluation: {
      method: 'POST', path: '/score',
      request: '{"subjects": req.items.map(i, {"ref": i.id, "text": i.text}),\n "checks": req.questions.map(q, {"name": q.id, "ask": q.instructions})}',
      response: '{"verdicts": req.items.map(i, {"item": i.id, "answers":\n  resp.body.results.filter(r, r.ref == i.id).map(r,\n    {"question": r.name, "kind": "boolean", "boolean": r.p >= 0.5, "probability": r.p})})}',
      usage: '{"units": double(resp.body.billing.credits), "unit_kind": "vendor_unit"}',
    },
  },
  samples: [{
    type: 'evaluation', status: 200,
    request: { items: [{ id: 'a', text: 'hello' }], questions: [{ id: 'q1', kind: 'boolean', instructions: 'Is it a greeting?' }] },
    response: { results: [{ ref: 'a', name: 'q1', p: 0.8 }], billing: { credits: 1 } },
  }],
};
logs.set(keyOf('vendor', 'fake-j'), history('vendor', 'fake-j', FAKE_J));
store.set(keyOf('vendor', 'fake-j'), { kind: 'vendor', name: 'fake-j', version: 4, spec: clone(FAKE_J), updated_at: at(5), updated_by: 'ops-agent' });

// bobrChange is a change bobr made by itself, as an upstream rule writes it (internal/modelcat/upstream_models.go:
// actor catalog, actor kind system), with a fixed id the inbox's applied-automatically items name. A new object's
// history is this change alone.
function bobrChange(id: number, kind: ObjectKind, name: string, spec: unknown, reason: string, hours: number): void {
  const k = keyOf(kind, name);
  const current = store.get(k);
  if (!current) logs.set(k, []);
  const version = (current?.version ?? 0) + 1;
  const c = {
    id, project: 'demo', kind, name, version, before: (current?.spec ?? null) as never, after: clone(spec) as never,
    reason, actor: 'catalog', actor_kind: 'system', created_at: at(hours),
  } as Change;
  changes.set(id, c);
  logOf(kind, name).unshift(c);
  store.set(k, { kind, name, version, spec: clone(spec), updated_at: at(hours), updated_by: 'catalog' });
}

// fake-b lowered small-2's output price and bobr applied it at the fake-b entry, where fake-b's rule says auto: fake-a
// still bills the model's own price, so the new one goes on the entry. fake-b listed embed-2, and bobr added it with
// no price, as none is confirmed. The inbox's Applied automatically tab names both changes.
const SMALL_2 = store.get(keyOf('model', 'small-2'))!.spec as ModelSpec;
bobrChange(41, 'model', 'small-2', {
  ...SMALL_2, route: SMALL_2.route!.map((t) => ({
    ...t, vendors: t.vendors!.map((v) => (v.vendor === 'fake-b' ? { ...v, price: { input: 0.4, output: 1.2, source: 'catalog' } } : v)),
  })),
}, 'catalog facts: fake-b output $1.60 -> $1.20', 3);
bobrChange(42, 'model', 'embed-2', { types: ['embedding'], route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'embed-2' }] }] }, 'add embed-2 from fake-b', 4);

// storedModels is the live model store, by name: what the inbox's upstream states and vendor lists read.
export function storedModels(): { name: string; version: number; spec: ModelSpec }[] {
  return [...store.values()].filter((s) => s.kind === 'model').sort((a, b) => (a.name < b.name ? -1 : 1))
    .map((s) => ({ name: s.name, version: s.version, spec: clone(s.spec) as ModelSpec }));
}

// changeOf is a change this store made, by id: what the inbox's Undo writes back.
export function changeOf(id: number): Change | undefined {
  return changes.get(id);
}

// routedAt is the model whose route sends vendorModel at vendor, other than except, or "" when none does: the
// server's modelcat.RoutedAtOther.
export function routedAt(vendor: string, vendorModel: string, except = ''): string {
  return storedModels().find((m) => m.name !== except && (m.spec.route ?? []).some((t) => (t.vendors ?? [])
    .some((v) => v.vendor === vendor && v.vendor_model === vendorModel)))?.name ?? '';
}

// judgeSample runs one fake-j sample the way fake-j's mapping does, in JavaScript: the demo has no CEL, so an
// edited expression does not change the answer, while an edited sample does.
function judgeSample(s: S['Sample'], index: number): S['VendorSampleResult'] {
  type Req = { items: { id: string; text: string }[]; questions: { id: string; instructions: string }[] };
  type Body = { results: { ref: string; name: string; p: number }[]; billing: { credits: number } };
  const req = s.request as Req;
  const body = s.response as Body;
  const out: S['VendorSampleResult'] = { index, type: s.type, passed: false };
  try {
    out.request = { subjects: req.items.map((i) => ({ ref: i.id, text: i.text })), checks: req.questions.map((q) => ({ name: q.id, ask: q.instructions })) };
  } catch {
    return { ...out, error: `mapping.${s.type}.request: sample ${index}: no such key: items` };
  }
  try {
    out.answer = { verdicts: req.items.map((i) => ({ item: i.id, answers: body.results.filter((r) => r.ref === i.id).map((r) => ({
      question: r.name, kind: 'boolean', boolean: r.p >= 0.5, probability: r.p,
    })) })) };
    out.usage = { units: Number(body.billing.credits), unit_kind: 'vendor_unit' };
  } catch {
    return { ...out, error: `mapping.${s.type}.response: sample ${index}: no such key: results` };
  }
  return { ...out, passed: true };
}

fixtures.push(
  { method: 'GET', path: '/admin/v1/presets', reply: () => ({ body: PRESETS }) },
  { method: 'GET', path: '/admin/v1/adapters', reply: () => ({ body: ADAPTERS }) },
  {
    method: 'POST',
    path: /^\/admin\/v1\/vendors\/([^/]+)\/test$/,
    reply: (req, m) => {
      const name = decodeURIComponent(m![1]);
      const body = JSON.parse(req.body || '{}') as S['VendorTestRequest'];
      const spec = (body.spec ?? store.get(keyOf('vendor', name))?.spec) as VendorSpec | undefined;
      if (!spec) return notFound(`vendor ${name}`);
      if (spec.adapter !== 'mapped') return invalid(`vendor ${name}: the ${spec.adapter} adapter has no samples to run`);
      if (body.type && !spec.mapping?.[body.type]) return invalid(`vendor ${name} has no mapping for type ${body.type}`);
      const samples = (spec.samples ?? []).map((s, i) => [s, i + 1] as const).filter(([s]) => !body.type || s.type === body.type);
      if (!samples.length) return invalid(`vendor ${name} has no sample to run`);
      const results = samples.map(([s, i]) => judgeSample(s, i));
      return { body: { vendor: name, passed: results.every((r) => r.passed), samples: results } satisfies S['VendorTestAnswer'] };
    },
  },
);

// replaceObjects are the objects a demo replace plans over: this store's, then each budget, family and judge where
// used names, at the version and spec its change-set store holds now.
function replaceObjects(): FixtureObject[] {
  const out: FixtureObject[] = [...store.values()];
  for (const [kind, names] of referenceObjects()) {
    if (!['budget', 'family', 'judge'].includes(kind)) continue;
    for (const name of names.keys()) {
      const o = setKindObject(kind, name);
      if (o) out.push({ kind, name, version: o.version, spec: o.spec });
    }
  }
  return out;
}

// ---- Where used. referenceObjects are the objects the demo's where-used reads: the registry store as it is now,
// and the budgets, families, judges, suites and experiments of their own screens' fixtures as seeded.
function referenceObjects(): FixtureObjects {
  const objs: FixtureObjects = new Map();
  const add = (kind: string, name: string, spec: unknown) => {
    if (!objs.has(kind)) objs.set(kind, new Map());
    objs.get(kind)!.set(name, spec);
  };
  for (const s of store.values()) add(s.kind, s.name, s.spec);
  for (const [name, b] of Object.entries(storedBudgets())) add('budget', name, b.spec);
  for (const f of familyData().objects) add('family', f.name, f.spec);
  for (const j of judgeObjects) add('judge', j.name, j.spec);
  for (const s of suiteObjects) add('suite', s.name, s.spec);
  for (const [name, e] of Object.entries(experiments)) add('experiment', name, e.detail.spec);
  return objs;
}

fixtures.push({
  method: 'GET',
  path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)\/references$/,
  reply: (_req, m) => {
    const kind = m![1];
    const name = decodeURIComponent(m![2]);
    const objs = referenceObjects();
    // As the server: an object that does not exist is not_found, and the settings object always exists. A kind
    // the demo holds no objects of answers what names it.
    if (kind !== 'settings' && objs.has(kind) && !objs.get(kind)!.has(name)) return notFound(`${kind} ${name}`);
    return { body: { references: findReferences(objs, kind, name) } satisfies ReferenceList };
  },
});

// ---- The demo's routes of this screen. This file answers any kind of object from its store, but a kind with a
// screen of its own is that screen's fixture's: ELSEWHERE names, route by route, the kinds another folder's
// fixture answers, and the demo's routes here leave them out. The keys fixture owns the list of changes there
// and the observability fixture a revert: each answers its own and calls this file's route for the rest.
const ONE = /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/;
const ELSEWHERE: [method: string, path: RegExp, kinds: string[]][] = [
  ['GET', /^\/admin\/v1\/objects\/([a-z_]+)$/, ['alert', 'budget', 'family', 'judge', 'rubric', 'settings', 'suite']],
  ['GET', ONE, ['alert', 'budget', 'experiment', 'family', 'judge', 'rubric', 'settings', 'suite']],
  ['PUT', ONE, ['alert', 'budget', 'experiment', 'family', 'judge', 'prompt', 'rubric', 'settings', 'suite']],
  ['DELETE', ONE, ['alert', 'budget', 'experiment', 'family', 'judge', 'rubric', 'suite']],
  ['POST', /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)\/rename$/, ['alert', 'budget', 'judge', 'prompt', 'suite']],
];
export const demo: FixtureRoute[] = fixtures
  .filter((r) => r.path !== '/admin/v1/changes' && !(typeof r.path !== 'string' && r.path.test('/admin/v1/changes/1/revert')))
  .map((r) => {
    if (typeof r.path === 'string') return r;
    const source = r.path.source;
    const kinds = ELSEWHERE.find(([method, path]) => method === r.method && path.source === source)?.[2];
    return kinds ? { ...r, path: new RegExp(source.replace('([a-z_]+)', `(?!(?:${kinds.join('|')})(?:\\/|$))([a-z_]+)`)) } : r;
  });
