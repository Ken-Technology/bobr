// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's sources, its 30 days of upstream counts (counted from the inbox's items), each vendor's last change seen
// and its sync: two vendors that list, one whose key is refused, the public catalogs (one off) and a file source whose
// last check failed. The counts each vendor listed and its last change come from the inbox's fixtures, so the vendor
// pages and the inbox agree.
import type { FixtureRoute } from '../../fixtures/transport';
import { demoItems, listedCount } from '../inbox/fixtures';
import type { InboxItem } from '../inbox/types';
import type { VendorSeen } from '../registry/vendorSeen';
import type { Source, Stats, SyncResult } from './sources';

const MIN = 60e3;
const before = (min: number) => new Date(Date.now() - min * MIN).toISOString();

const source = (name: string, kind: string, over: Partial<Source> = {}): Source => ({
  name, kind, location: '', enabled: true, every_seconds: 21600, built_in: true, version: 0, editable: true,
  state: { name, failures: 0, last_ok_at: before(120) }, last_status: 'ok', skipped: '', ...over,
});

export function sources(): Source[] {
  return [
    source('seed', 'seed', { every_seconds: 3600, state: { name: 'seed', failures: 0, last_ok_at: before(60 * 24 * 9) } }),
    source('modelsdev', 'modelsdev'),
    source('litellm', 'litellm', { last_status: 'not_modified', state: { name: 'litellm', failures: 0, last_ok_at: before(125) } }),
    source('openrouter', 'openrouter', { enabled: false, skipped: 'disabled', last_status: '', state: { name: 'openrouter', failures: 0 } }),
    source('demo', 'file', {
      location: 'demo.yaml', built_in: false, version: 2, last_status: 'failed',
      state: { name: 'demo', failures: 2, last_error: 'demo.yaml: models[3].price.input: must be a number', last_ok_at: before(60 * 30) },
    }),
    source('vendors', 'vendors', {
      every_seconds: 3600, state: { name: 'vendors', failures: 0, last_ok_at: before(12) },
      vendors: [
        // listed is what each vendor's list on its page holds now, gone ids left out.
        { vendor: 'fake-a', last_run: before(12), last_ok_at: before(12), failures: 0, last_error: '', listed: listedCount('fake-a') },
        { vendor: 'fake-b', last_run: before(12), last_ok_at: before(12), failures: 0, last_error: '', listed: listedCount('fake-b') },
        {
          vendor: 'fake-c', last_run: before(12), last_ok_at: before(60 * 26), failures: 3, last_error: 'GET https://fake-c.example.com/v1/models: HTTP 401',
          listed: listedCount('fake-c'),
        },
      ],
    }),
  ];
}

// upstreamStats is GET /admin/v1/upstream/stats as the server counts it (store.CountInboxOutcomes): the items of the
// four kinds updated in the last 30 days, by state, a dismissal with no resolver counted as closed by bobr, and seen
// their sum. It reads the demo's items when asked, so applying or dismissing one moves the counts.
export function upstreamStats(items: InboxItem[] = demoItems): Stats {
  const since = Date.now() - 30 * 86400e3;
  return {
    days: 30,
    kinds: (SEEN_KINDS as Stats['kinds'][number]['kind'][]).map((kind) => {
      const of = items.filter((i) => i.kind === kind && Date.parse(i.updated_at) >= since);
      const n = (test: (i: InboxItem) => boolean) => of.filter(test).length;
      return {
        kind, seen: of.length, waiting: n((i) => i.state === 'open'), applied: n((i) => i.state === 'applied'),
        auto_applied: n((i) => i.state === 'auto_applied'), dismissed: n((i) => i.state === 'dismissed' && !!i.resolved_by),
        closed_by_bobr: n((i) => i.state === 'dismissed' && !i.resolved_by), undone: n((i) => i.state === 'undone'),
      };
    }),
  };
}

// sourceRoutes answers the sources, the stats, the sync and a source's switch. limited: every sync answers 429, as
// when a source ran less than a minute ago. editable false: the caller may turn no source on or off, as anyone but an
// admin of the catalog admin project, and the switch's write answers 403.
export function sourceRoutes(o: { limited?: boolean; editable?: boolean } = {}): FixtureRoute[] {
  const turned = new Map<string, boolean>(); // each source a switch turned, on or off
  const listed = () => sources().map((s): Source => {
    const enabled = turned.get(s.name) ?? s.enabled;
    const skipped = enabled ? (s.skipped === 'disabled' ? '' : s.skipped) : 'disabled';
    return { ...s, editable: o.editable ?? true, enabled, skipped };
  });
  return [
    { method: 'GET', path: '/admin/v1/catalog/sources', reply: () => ({ body: { sources: listed() } }) },
    { method: 'GET', path: '/admin/v1/upstream/stats', reply: () => ({ body: upstreamStats() }) },
    {
      method: 'PUT', path: /^\/admin\/v1\/catalog\/sources\/([^/]+)$/,
      reply: (req, m) => {
        if (o.editable === false) {
          return { status: 403, body: { error: { code: 'forbidden', message: 'catalog sources are set in the catalog admin project, demo' } } };
        }
        const name = decodeURIComponent(m![1]);
        const { enabled } = JSON.parse(req.body ?? '{}') as { enabled?: boolean };
        if (enabled !== undefined) turned.set(name, enabled);
        const object = { project: 'demo', kind: 'catalog_source', name, version: 1, spec: { enabled }, updated_at: new Date().toISOString(), updated_by: 'ana@example.com' };
        return { body: { object, change: { id: 501 } } };
      },
    },
    {
      method: 'POST', path: '/admin/v1/catalog/sync',
      reply: (req) => {
        const names = req.query.getAll('source');
        if (o.limited) {
          return { status: 429, body: { error: { code: 'limited', message: `catalog source ${names[0] ?? 'modelsdev'} ran less than a minute ago; try again in 54s` } } };
        }
        const now = new Date().toISOString();
        const runs = (names.length ? names : ['modelsdev', 'litellm', 'demo', 'vendors']).map((name, i) => ({
          id: 300 + i, source: name, project: name === 'vendors' ? 'demo' : '', started_at: now, finished_at: now,
          status: name === 'litellm' ? 'not_modified' as const : name === 'demo' ? 'failed' as const : 'ok' as const,
          ...(name === 'demo' ? { error: 'demo.yaml: models[3].price.input: must be a number' } : {}),
        }));
        return { body: { runs, moves: [], notices: [], running: [] } satisfies SyncResult };
      },
    },
  ];
}

// VENDORS are the demo registry's vendors, the ones the list names.
const VENDORS = ['fake-a', 'fake-b', 'fake-c', 'fake-j'];
const SEEN_KINDS = ['price_change', 'new_version', 'new_model', 'limits_change'];

// vendorSeenRoutes answers each vendor's last change seen as the server reads it (UpstreamVendorSeen): the newest item,
// in any state, of a kind the vendor's rules govern that names the vendor, from the items the inbox serves. Who
// resolved it is left out while it is open and when bobr applied or closed it itself.
export function vendorSeenRoutes(items: () => InboxItem[] = () => demoItems): FixtureRoute[] {
  return [{
    method: 'GET', path: '/admin/v1/upstream/vendors',
    reply: () => {
      const vendors: VendorSeen[] = VENDORS.map((vendor) => {
        const it = items().filter((i) => i.vendor === vendor && SEEN_KINDS.includes(i.kind))
          .sort((x, y) => y.created_at.localeCompare(x.created_at))[0];
        if (!it) return { vendor };
        return {
          vendor, last_change_at: it.created_at, last_change_kind: it.kind as VendorSeen['last_change_kind'], last_change_state: it.state,
          last_change_title: it.title, ...(it.resolved_by ? { last_change_resolved_by: it.resolved_by } : {}),
        };
      });
      return { body: { vendors } };
    },
  }];
}

export const fixtures: FixtureRoute[] = [...sourceRoutes(), ...vendorSeenRoutes()];
