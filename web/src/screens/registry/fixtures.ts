// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented registry objects and changes for `pnpm demo`. Times are relative to when the page
// loaded. Only fixtures mode imports this file; the production bundle leaves it out.
import type { ApiObject, Change, ChangeList, ObjectKind } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';

const HOUR = 3600e3;
const LOADED = Date.now();
const at = (hoursAgo: number) => new Date(LOADED - hoursAgo * HOUR).toISOString();

const vendor = (x: string, adapter: string) => ({ adapter, base_url: `https://fake-${x}.example.com/v1`, key_ref: `fake-${x}-key` });

const SEEDS: [ObjectKind, string, unknown][] = [
  ['group', 'support', { settings: { model: 'small-1' }, owners: ['ana@example.com'] }],
  ['group', 'search', { owners: ['ana@example.com'] }],
  ['group', 'agents', { owners: ['ana@example.com'] }],
  ['operation', 'support.reply', {
    group: 'support', type: 'chat', settings: { model: 'large-1', thinking: 'medium', max_tokens: 1024 },
    variants: [{ name: 'a', weight: 50 }, { name: 'b', weight: 50, settings: { model: 'small-2' } }],
  }],
  ['operation', 'support.classify', { group: 'support', type: 'chat' }],
  ['operation', 'search.embed', { group: 'search', type: 'embedding', settings: { model: 'embed-1' } }],
  ['operation', 'search.rerank', { group: 'search', type: 'rerank', settings: { model: 'small-2' } }],
  ['operation', 'agents.plan', {
    group: 'agents', type: 'chat', sensitive: true, settings: { model: 'large-1', vendors: ['fake-c', 'fake-a'], thinking: 'high' },
  }],
  ['model', 'large-1', {
    family: 'large', types: ['chat'],
    capabilities: { thinking_levels: ['low', 'medium', 'high'], tools: true, json_schema: true, streaming: true, prompt_cache: true, max_output_tokens: 32000 },
    price: { input: 3, output: 15, cache_write: 3.75, cache_write_long: 6 },
    route: [
      { vendors: [
        { vendor: 'fake-a', vendor_model: 'fake-a/large-1', weight: 3, timeout_ms: 30000 },
        { vendor: 'fake-b', vendor_model: 'large-1-b', weight: 1, limits: { concurrency: 10, rpm: 600, tpm: 90000 } },
      ] },
      { vendors: [{ vendor: 'fake-c', vendor_model: 'c-large-1', capabilities: { thinking_levels: ['low', 'high'], tools: true, streaming: true } }] },
    ],
  }],
  ['model', 'small-1', {
    family: 'small', follow: 'latest', types: ['chat'], capabilities: { tools: true, streaming: true, max_output_tokens: 8192 },
    price: { input: 0.2, cache_read: 0.05, output: 0.8 },
    route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'small-1-b' }] }, { vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/small-1' }] }],
  }],
  ['model', 'small-2', {
    family: 'small', types: ['chat', 'rerank'], capabilities: { thinking_levels: ['none', 'low'], streaming: true },
    price: { input: 0.4, output: 1.6, reasoning: 2 },
    route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/small-2', weight: 1 }, { vendor: 'fake-b', vendor_model: 'small-2-b', weight: 1 }] }],
  }],
  ['model', 'embed-1', { types: ['embedding'], price: { input: 0.02 }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/embed-1' }] }] }],
  ['vendor', 'fake-a', vendor('a', 'openai')],
  ['vendor', 'fake-b', { ...vendor('b', 'openai'), headers: { 'X-Region': 'one' } }],
  ['vendor', 'fake-c', vendor('c', 'anthropic')],
  ['override', 'tenant-7.support.reply', { tenant: 'tenant-7', operation: 'support.reply', settings: { thinking: 'low' } }],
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
  operation: ['type', 'settings.max_tokens', 512, 'settings.thinking', 'low'],
  model: ['types', 'price.output', 12, 'price.input', 2.5],
  vendor: ['key_ref', 'base_url', 'https://fake-old.example.com/v1', 'max_tokens_field', 'max_completion_tokens'],
  group: ['owners', 'settings.max_tokens', 256, 'settings.model', 'small-2'],
  override: ['tenant', 'settings.max_tokens', 256, 'settings.thinking', 'medium'],
  settings: ['capture_days', 'defaults.max_tokens', 512, 'defaults.thinking', 'medium'],
};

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
      ...base, version: 4, before: s3 as never, after: clone(spec) as never, reason: 'Same eval score at a lower cost', actor: 'ops-agent', actor_kind: 'key',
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
