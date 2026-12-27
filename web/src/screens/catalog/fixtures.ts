// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An invented catalog for `pnpm demo` and the tests: the acme/swift family of four, the registry's
// three vendors offering acme/swift-3 at large-1's prices (fake-a's lowered to the price its model list and the
// inbox's large-1 item show), acme/swift-2 retiring, and a preview from
// another lab. The builders let a test change one answer and keep the rest.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import type { CatalogChange, CatalogDiff, CatalogModel, CatalogModelDetail, CatalogModelList, Listing, ListingList, Offer } from './types';

const swift = (n: number, release_date: string): CatalogModel => ({
  id: `acme/swift-${n}`, lab: 'acme', name: `swift-${n}`, family: 'acme/swift', release_date, knowledge_cutoff: release_date.slice(0, 7),
  status: 'ga', open_weights: false, input_modalities: ['text', 'image'], output_modalities: ['text'],
  context_window: 200000, max_input: 168000, max_output: 32000, source: 'file',
});

export const MODELS: CatalogModel[] = [
  swift(1, '2025-12-01'),
  swift(2, '2026-06-01'),
  swift(3, '2026-11-20'),
  swift(4, '2026-11-22'),
  {
    id: 'nimbus/cirrus-1', lab: 'nimbus', name: 'cirrus-1', family: 'nimbus/cirrus', release_date: '2026-10-02', status: 'preview',
    open_weights: true, input_modalities: ['text'], output_modalities: ['text'], context_window: 128000, max_output: 8000, source: 'modelsdev',
  },
];

const FETCHED = '2026-11-24T06:00:00Z';

const offer = (provider: string, model: string, price: Offer['price'], more: Partial<Offer> = {}): Offer => ({
  provider, provider_model: model.slice(model.indexOf('/') + 1), model_id: model, linked_by: 'file', price,
  context_window: 200000, max_output: 32000, capabilities: { tools: true, streaming: true }, status: 'ga',
  source_url: `https://${provider}.example.com/pricing`, fetched_at: FETCHED, ...more,
});

const retiring: Partial<Offer> = { retires_at: '2026-12-14', successor: 'acme/swift-3', deprecated_at: '2026-11-20', status: 'deprecated' };

export const OFFERS: Offer[] = [
  offer('fake-a', 'acme/swift-1', { input: 3, output: 15, cache_read: 0.3 }),
  offer('fake-a', 'acme/swift-2', { input: 3, output: 15, cache_read: 0.3 }, retiring),
  offer('fake-b', 'acme/swift-2', { input: 3.2, output: 15 }, retiring),
  offer('fake-a', 'acme/swift-3', { input: 2.4, output: 12, cache_read: 0.3 }, {
    capabilities: { thinking_levels: ['low', 'medium', 'high'], tools: true, json_schema: true, streaming: true },
  }),
  offer('fake-b', 'acme/swift-3', { input: 3, output: 15 }, { source_url: 'see the vendor console' }),
  offer('fake-c', 'acme/swift-3', { input: 3, output: 15 }),
  offer('fake-a', 'acme/swift-4', { input: 2.4, output: 12, cache_read: 0.24 }, { capabilities: { thinking_levels: ['low', 'high'] } }),
  offer('fake-c', 'nimbus/cirrus-1', { input: 0.4, output: 1.6 }, { context_window: 128000, max_output: 8000, linked_by: 'modelsdev', status: 'preview' }),
];

const DAY = 86_400_000;
const daysAgo = (now: number, n: number) => new Date(now - n * DAY).toISOString().replace(/\.\d+Z$/, 'Z');

// listingsAt is what the vendors list of their own models, as bobr last read it: fake-a lists the
// project's large-1 and small ids, a model that arrived two days ago, one it dropped, and one bobr
// could not match to the catalog. The ids the registry's routes name (src/screens/registry/fixtures.ts)
// match acme/swift-3 on all three vendors.
export function listingsAt(now: number): Listing[] {
  const l = (vendor: string, vendor_model: string, model_id: string, first: number, more: Partial<Listing> = {}): Listing => ({
    project: 'demo', vendor, vendor_model, model_id, matched_by: model_id ? 'offer' : undefined,
    first_seen: daysAgo(now, first), last_seen: daysAgo(now, 0), missed: 0, ...more,
  });
  return [
    l('fake-a', 'fake-a/large-1', 'acme/swift-3', 40),
    l('fake-a', 'fake-a/swift-4', 'acme/swift-4', 2),
    l('fake-a', 'fake-a/swift-2', 'acme/swift-2', 200, { gone_since: daysAgo(now, 1), gone_reason: 'listing', missed: 3 }),
    l('fake-a', 'fake-a/small-1', '', 90),
    l('fake-a', 'fake-a/small-2', '', 60),
    l('fake-b', 'large-1-b', 'acme/swift-3', 30),
    l('fake-c', 'c-large-1', 'acme/swift-3', 30),
    l('fake-c', 'c-cirrus-1', 'nimbus/cirrus-1', 5),
  ];
}

// REGISTRY is the project's models whose catalog is each identity: large-1 of the registry fixtures
// (web/src/screens/registry/fixtures.ts) is acme/swift-3.
export const REGISTRY: Record<string, string[]> = { 'acme/swift-3': ['large-1'] };

// modelsAnswer is GET /admin/v1/catalog/models: q a part of the id, the other filters exact, sorted
// by id, paged with limit (at most page) and a numeric cursor.
export function modelsAnswer(query: URLSearchParams, page = 500, models: CatalogModel[] = MODELS): CatalogModelList {
  const q = (query.get('q') ?? '').toLowerCase();
  const provider = query.get('provider');
  const hit = models
    .filter((m) => !q || m.id.toLowerCase().includes(q))
    .filter((m) => (['lab', 'family', 'status'] as const).every((k) => !query.get(k) || m[k] === query.get(k)))
    .filter((m) => !provider || OFFERS.some((o) => o.model_id === m.id && o.provider === provider))
    .sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  const from = Number(query.get('cursor') ?? 0) || 0;
  const size = Math.min(Number(query.get('limit') ?? 50) || 50, page);
  const to = from + size;
  return { models: hit.slice(from, to), next_cursor: to < hit.length ? String(to) : '' };
}

// identityAnswer is GET /admin/v1/catalog/models/<id>, or undefined for an id the catalog lacks.
export function identityAnswer(id: string, models: CatalogModel[] = MODELS): CatalogModelDetail | undefined {
  const model = models.find((m) => m.id === id);
  if (!model) return undefined;
  const members = model.family
    ? models.filter((m) => m.family === model.family).sort((a, b) => (a.release_date ?? '').localeCompare(b.release_date ?? ''))
    : [];
  return { model, offers: OFFERS.filter((o) => o.model_id === id), members, registry_models: REGISTRY[id] ?? [] };
}

const CHANGES: CatalogChange[] = [
  { run_id: 42, subject: 'model:acme/swift-4', field: '*', before: null, after: MODELS[3] },
  { run_id: 42, subject: 'offer:fake-a/swift-3', field: 'price.input', before: 3, after: 2.4 },
  { run_id: 42, subject: 'offer:fake-a/swift-3', field: 'price.output', before: 15, after: 12 },
  { run_id: 42, subject: 'offer:fake-a/swift-4', field: '*', before: null, after: OFFERS[6] },
  { run_id: 41, subject: 'model:acme/swift-3', field: 'status', before: 'preview', after: 'ga' },
];

// diffAnswer is GET /admin/v1/catalog/diff, newest first: the five changes above, then extra
// older ones.
export function diffAnswer(extra = 0): CatalogDiff {
  const older: CatalogChange[] = Array.from({ length: extra }, (_, i) => ({
    run_id: 40 - i, subject: `offer:fake-b/swift-${i + 1}`, field: 'price.output', before: 15 + i, after: 14 + i,
  }));
  return { changes: [...CHANGES, ...older] };
}

const notFound = (message: string) => ({ status: 404, body: { error: { code: 'not_found', message } } });

export const fixtures: FixtureRoute[] = [
  { method: 'GET', path: /^\/admin\/v1\/catalog\/models$/, reply: (req) => ({ body: modelsAnswer(req.query) }) },
  // The catalog's size, which the Catalog tab's count is read from (shell/counts.tsx).
  { method: 'GET', path: '/admin/v1/catalog/status', reply: () => ({ body: { ready: true, models: MODELS.length, offers: OFFERS.length, sources: [] } satisfies components['schemas']['CatalogStatus'] }) },
  {
    method: 'GET',
    path: /^\/admin\/v1\/catalog\/models\/([^/]+)\/([^/]+)$/,
    reply: (_req, m) => {
      const id = `${decodeURIComponent(m![1])}/${decodeURIComponent(m![2])}`;
      const answer = identityAnswer(id);
      return answer ? { body: answer } : notFound(`catalog model ${id} does not exist`);
    },
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/catalog\/diff$/,
    reply: (req) => {
      const limit = Number(req.query.get('limit') ?? 50) || 50;
      const d = diffAnswer();
      return { body: { ...d, changes: d.changes.slice(0, limit) } };
    },
  },
  {
    method: 'GET',
    path: '/admin/v1/catalog/listings',
    reply: (req) => {
      const vendor = req.query.get('vendor');
      const matched = req.query.get('matched');
      // An empty matched is no filter, as the server reads it.
      const listings = listingsAt(Date.now()).filter((x) => (!vendor || x.vendor === vendor)
        && (!matched || (matched === 'true') === (x.model_id !== '')));
      return { body: { listings } satisfies ListingList };
    },
  },
];
