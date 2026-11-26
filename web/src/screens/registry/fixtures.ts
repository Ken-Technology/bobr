// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented registry objects and changes for `pnpm demo`. Times are relative to when the page
// loaded. Only fixtures mode imports this file; the production bundle leaves it out.
import type { ApiRequest } from '../../api/client';
import type { ApiObject, Change, ChangeList, NoChange, ObjectKind, WriteResult } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import type { PrivacyCheck } from './registry';

const HOUR = 3600e3;
const LOADED = Date.now();
const at = (hoursAgo: number) => new Date(LOADED - hoursAgo * HOUR).toISOString();

const vendor = (x: string, adapter: string) => ({ adapter, base_url: `https://fake-${x}.example.com/v1`, key_ref: `fake-${x}-key` });

const SEEDS: [ObjectKind, string, unknown][] = [
  ['group', 'support', { settings: { model: 'small-1' }, owners: ['ana@example.com'] }],
  ['group', 'search', { owners: ['ana@example.com'] }],
  ['group', 'agents', { owners: ['ana@example.com'] }],
  ['operation', 'support.reply', {
    group: 'support', type: 'chat',
    settings: { model: 'large-1', thinking: 'medium', max_tokens: 1024, privacy: { zdr: true }, picks: { models: [{ model: 'small-2' }] } },
    // The arms of the running experiment reply-thinking, as the experiments fixtures have them.
    variants: [{ name: 'default', weight: 80 }, { name: 'low-thinking', weight: 20, settings: { thinking: 'low' } }],
  }],
  ['operation', 'support.classify', { group: 'support', type: 'chat' }],
  ['operation', 'search.embed', { group: 'search', type: 'embedding', settings: { model: 'embed-1' } }],
  ['operation', 'search.rerank', { group: 'search', type: 'rerank', settings: { model: 'small-2' } }],
  ['operation', 'agents.plan', {
    group: 'agents', type: 'chat', sensitive: true, settings: { model: 'large-1', vendors: ['fake-c', 'fake-a'], thinking: 'high' },
  }],
  ['model', 'large-1', {
    family: 'large', catalog: 'acme/swift-3', types: ['chat'],
    capabilities: { thinking_levels: ['low', 'medium', 'high'], tools: true, json_schema: true, streaming: true, prompt_cache: true, max_output_tokens: 32000 },
    price: { input: 3, output: 15, cache_write: 3.75, cache_write_long: 6 },
    route: [
      { vendors: [
        { vendor: 'fake-a', vendor_model: 'fake-a/large-1', weight: 3, timeout_ms: 30000 },
        { vendor: 'fake-b', vendor_model: 'large-1-b', weight: 1, limits: { concurrency: 10, rpm: 600, tpm: 90000 } },
      ] },
      { vendors: [{
        vendor: 'fake-c', vendor_model: 'c-large-1', capabilities: { thinking_levels: ['low', 'high'], tools: true, streaming: true },
        privacy: { regions: ['eu-west-1'] },
      }] },
    ],
  }],
  ['model', 'small-1', {
    family: 'small', types: ['chat'], capabilities: { tools: true, streaming: true, max_output_tokens: 8192 },
    price: { input: 0.2, cache_read: 0.05, output: 0.8 },
    route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'small-1-b' }] }, { vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/small-1' }] }],
  }],
  ['model', 'small-2', {
    family: 'small', types: ['chat', 'rerank'], capabilities: { thinking_levels: ['none', 'low'], streaming: true },
    price: { input: 0.4, output: 1.6, reasoning: 2 },
    route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/small-2', weight: 1 }, { vendor: 'fake-b', vendor_model: 'small-2-b', weight: 1 }] }],
  }],
  ['model', 'embed-1', { types: ['embedding'], price: { input: 0.02 }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/embed-1' }] }] }],
  ['vendor', 'fake-a', {
    ...vendor('a', 'openai'), privacy: { zdr: 'account', no_training: 'account', regions: ['eu-west-1'], evidence: 'Demo DPA, section 4' },
  }],
  ['vendor', 'fake-b', {
    ...vendor('b', 'openai'), headers: { 'X-Region': 'one' },
    privacy: { zdr: 'request', no_training: 'request', regions: ['us'], request: { body: { zdr: true } } },
  }],
  ['vendor', 'fake-c', vendor('c', 'anthropic')],
  ['override', 'tenant-7.support.reply', { tenant: 'tenant-7', operation: 'support.reply', settings: { thinking: 'low' } }],
  ['override', 'tenant-ap.support.reply', { tenant: 'tenant-ap', operation: 'support.reply', settings: { privacy: { regions: ['ap'] } } }],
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
};

// TUNED_WHY is the reason of the last edit where the default one does not fit what it changed. An
// operation's last edit leaves thinking alone: support.reply's experiment compares thinking levels.
const TUNED_WHY: Partial<Record<ObjectKind, string>> = { operation: 'The eval scored the default temperature higher' };

interface Stored { kind: ObjectKind; name: string; version: number; spec: unknown; updated_at: string; updated_by: string }

const store = new Map<string, Stored>();
const keyOf = (kind: string, name: string) => `${kind}/${name}`;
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
  const [filled, edited, editedWas, tuned, tunedWas] = EDITS[kind] ?? EDITS.operation;
  const s3 = setPath(spec, tuned, tunedWas);
  const s2 = setPath(s3, edited, editedWas);
  const s1 = setPath(s2, filled, undefined);
  const base = { kind, name } as const;
  const list = [
    change({ ...base, version: 1, before: null, after: s1 as never, reason: 'Initial registry', actor: 'bootstrap', actor_kind: 'bootstrap', created_at: at(480) }),
    change({
      ...base, version: 2, before: s1 as never, after: s2 as never, reason: 'Registered on its first call', actor: 'gateway', actor_kind: 'system', created_at: at(216),
    }),
    change({
      ...base, version: 3, before: s2 as never, after: s3 as never, reason: 'Replies were cut off at the old limit', actor: 'ana@example.com', actor_kind: 'user',
      created_at: at(72),
    }),
    change({
      ...base, version: 4, before: s3 as never, after: clone(spec) as never, reason: TUNED_WHY[kind] ?? 'Same eval score at a lower cost', actor: 'ops-agent', actor_kind: 'key',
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

const asObject = (s: Stored): ApiObject => ({ project: 'demo', ...clone(s), spec: s.spec as never });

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

// write answers a PUT or a revert as the server would: a dry run writes nothing and its change
// has id 0; a real write stores the new version and adds the change to the object's history.
function write(req: ApiRequest, kind: ObjectKind, name: string, spec: unknown, revertOf?: number) {
  const reason = req.headers['X-Bobr-Reason'] ?? '';
  if (!reason.trim()) return invalid('X-Bobr-Reason is required');
  const k = keyOf(kind, name);
  const current = store.get(k);
  if (current && same(current.spec, spec)) {
    return { body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: asObject(current) } satisfies NoChange };
  }
  const version = (current?.version ?? 0) + 1;
  const dry = req.query.get('dry_run') === 'true';
  const now = new Date().toISOString();
  const next: Stored = { kind, name, version, spec: clone(spec), updated_at: now, updated_by: 'ana@example.com' };
  const fields = {
    kind, name, version, before: (current?.spec ?? null) as never, after: (spec ?? null) as never, reason,
    actor: 'ana@example.com', actor_kind: 'user' as const, created_at: now,
    ...(req.headers['X-Bobr-On-Behalf-Of'] ? { on_behalf_of: req.headers['X-Bobr-On-Behalf-Of'] } : {}),
    ...(revertOf ? { revert_of: revertOf } : {}),
  };
  if (dry) {
    return { body: { object: asObject(spec === null ? { ...current!, version } : next), change: { id: 0, project: 'demo', ...fields } } satisfies WriteResult };
  }
  const c = change(fields);
  logOf(kind, name).unshift(c);
  if (spec === null) store.delete(k);
  else store.set(k, next);
  return { body: { object: asObject(spec === null ? { ...current!, version } : next), change: c } satisfies WriteResult };
}

export const fixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: /^\/admin\/v1\/objects\/([a-z]+)$/,
    reply: (_req, m) => ({
      body: [...store.values()].filter((s) => s.kind === m![1]).sort((a, b) => (a.name < b.name ? -1 : 1)).map(asObject),
    }),
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/objects\/([a-z]+)\/([^/]+)$/,
    reply: (_req, m) => {
      const s = store.get(keyOf(m![1], decodeURIComponent(m![2])));
      return s ? { body: asObject(s) } : notFound(`${m![1]} ${m![2]}`);
    },
  },
  {
    method: 'PUT',
    path: /^\/admin\/v1\/objects\/([a-z]+)\/([^/]+)$/,
    reply: (req, m) => {
      const kind = m![1] as ObjectKind;
      const name = decodeURIComponent(m![2]);
      const body = JSON.parse(req.body ?? '{}') as { spec?: unknown; expected_version?: number };
      if (typeof body.spec !== 'object' || body.spec === null || Array.isArray(body.spec)) return invalid('spec must be an object');
      const stored = store.get(keyOf(kind, name))?.version ?? 0;
      if (body.expected_version !== undefined && body.expected_version !== stored) {
        return { status: 409, body: { error: { code: 'conflict', message: `${kind} ${name} is at version ${stored}, not ${body.expected_version}` } } };
      }
      return write(req, kind, name, body.spec);
    },
  },
  {
    method: 'POST',
    path: /^\/admin\/v1\/changes\/(\d+)\/revert$/,
    reply: (req, m) => {
      const c = changes.get(Number(m![1]));
      if (!c) return notFound(`change ${m![1]}`);
      if (c.kind === 'key' || c.kind === 'secret') return invalid(`a ${c.kind} change cannot be reverted`);
      if (c.before === null && !store.has(keyOf(c.kind, c.name))) return invalid(`${c.kind} ${c.name} is already gone`);
      return write(req, c.kind as ObjectKind, c.name, c.before ?? null, c.id);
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
      const all = logOf((req.query.get('kind') ?? 'operation') as ObjectKind, req.query.get('name') ?? '');
      const limit = Number(req.query.get('limit') ?? 50);
      const from = Number(req.query.get('cursor') ?? 0);
      const page = all.slice(from, from + limit);
      return { body: { changes: page, next_cursor: from + limit < all.length ? String(from + limit) : '' } satisfies ChangeList };
    },
  },
];
