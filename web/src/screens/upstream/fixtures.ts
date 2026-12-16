// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's sources, its 30 days of upstream counts, each vendor's last change seen and its sync: two vendors that
// list, one whose key is refused, the public catalogs (one off) and a file source whose last check failed.
import type { FixtureRoute } from '../../fixtures/transport';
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
        { vendor: 'fake-a', last_run: before(12), last_ok_at: before(12), failures: 0, last_error: '', listed: 41 },
        { vendor: 'fake-b', last_run: before(12), last_ok_at: before(12), failures: 0, last_error: '', listed: 9 },
        { vendor: 'fake-c', last_run: before(12), last_ok_at: before(60 * 26), failures: 3, last_error: 'GET https://fake-c.example.com/v1/models: HTTP 401', listed: 14 },
      ],
    }),
  ];
}

export function upstreamStats(): Stats {
  return {
    days: 30,
    kinds: [
      { kind: 'price_change', seen: 6, waiting: 2, applied: 2, auto_applied: 1, dismissed: 1, closed_by_bobr: 0, undone: 0 },
      { kind: 'new_version', seen: 2, waiting: 1, applied: 0, auto_applied: 0, dismissed: 0, closed_by_bobr: 1, undone: 0 },
      { kind: 'new_model', seen: 38, waiting: 5, applied: 3, auto_applied: 0, dismissed: 4, closed_by_bobr: 26, undone: 0 },
      { kind: 'limits_change', seen: 0, waiting: 0, applied: 0, auto_applied: 0, dismissed: 0, closed_by_bobr: 0, undone: 0 },
    ],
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

// vendorSeenRoutes answers each vendor's last change seen: fake-a's newer version waits in the inbox, fake-b's price
// change was applied automatically, and bobr saw nothing at fake-c or fake-j.
export function vendorSeenRoutes(): FixtureRoute[] {
  return [{
    method: 'GET', path: '/admin/v1/upstream/vendors',
    reply: () => {
      const vendors: VendorSeen[] = [
        { vendor: 'fake-a', last_change_at: before(38), last_change_kind: 'new_version', last_change_state: 'open',
          last_change_title: 'fake-a lists small-1-1214, a newer version of small-1.' },
        { vendor: 'fake-b', last_change_at: before(60 * 5), last_change_kind: 'price_change', last_change_state: 'auto_applied',
          last_change_title: 'fake-b lowered the price of small-1.' },
        { vendor: 'fake-c' },
        { vendor: 'fake-j' },
      ];
      return { body: { vendors } };
    },
  }];
}

export const fixtures: FixtureRoute[] = [...sourceRoutes(), ...vendorSeenRoutes()];
