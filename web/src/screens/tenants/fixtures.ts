// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented tenants for `pnpm demo`: acme has a healthy key, beta a failing one, t2 two stored picks
// of which one is stale. Writes change these lists until the page reloads.
import type { ApiObject } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import type { Pick, TenantKeyItem } from './tenants';

const ago = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString();

const keys: TenantKeyItem[] = [
  {
    id: 'tk_demo_acme', project: 'demo', tenant: 'acme', vendor: 'fake-k', hint: 'me-1', verified: 'ok', mode: 'fallback',
    privacy: { zdr: 'account', no_training: 'account', regions: ['eu'], evidence: 'The tenant signed the vendor terms' },
    created_at: ago(24 * 9), created_by: 'ana@example.com',
    health: { last_ok_at: ago(0.05), calls_30d: 1204 },
  },
  {
    id: 'tk_demo_beta', project: 'demo', tenant: 'beta', vendor: 'fake-k', hint: 'b-77', verified: 'unverified', mode: 'exclusive',
    created_at: ago(24 * 3), created_by: 'ana@example.com',
    health: { last_ok_at: ago(30), last_error_at: ago(2), last_error_kind: 'auth', calls_30d: 41 },
  },
];

const picks: Pick[] = [
  { project: 'demo', operation: 'support.reply', tenant: 't2', model: 'alt-1', set_at: ago(24 * 6), set_by: 'bo@example.com' },
  { project: 'demo', operation: 'support.classify', tenant: 't2', entity: 'e9', model: 'small-2', set_at: ago(24 * 2), set_by: 'bo@example.com' },
  { project: 'demo', group: 'support', tenant: 'beta', model: 'large-1', set_at: ago(24 * 4), set_by: 'bo@example.com' },
];

const overrides: ApiObject[] = [
  {
    project: 'demo', kind: 'override', name: 't9-private', version: 1, updated_at: ago(24 * 5), updated_by: 'ana@example.com',
    spec: { tenant: 't9', group: 'support', settings: { privacy: { zdr: true, regions: ['eu'] } } } as never,
  },
];

// STALE is the one pick the operation no longer allows: resolve serves the operation's model.
const STALE = 'support.reply';

const tenantOf = (m: RegExpMatchArray | null) => decodeURIComponent(m![1]);
const list = (items: TenantKeyItem[]) => ({ body: { keys: items, next_cursor: '' } });

export const fixtures: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/tenant-keys', reply: () => list(keys) },
  { method: 'GET', path: /^\/admin\/v1\/tenants\/([^/]+)\/keys$/, reply: (_req, m) => list(keys.filter((k) => k.tenant === tenantOf(m))) },
  {
    method: 'GET',
    path: '/admin/v1/picks',
    reply: (req) => {
      const t = req.query.get('tenant');
      return { body: { picks: picks.filter((p) => !t || p.tenant === t), next_cursor: '' } };
    },
  },
  {
    method: 'GET',
    path: '/admin/v1/resolve',
    reply: (req) => {
      const q = req.query;
      const p = picks.find((x) => x.operation === q.get('operation') && x.tenant === (q.get('tenant') ?? undefined) && x.entity === (q.get('entity') ?? undefined));
      if (!p) return { body: { operation: q.get('operation'), model_name: 'small-1' } };
      return { body: { operation: p.operation, model_name: p.operation === STALE ? 'small-1' : p.model, picked: p.model } };
    },
  },
  { method: 'GET', path: '/admin/v1/objects/override', reply: () => ({ body: overrides }) },
  {
    method: 'PATCH',
    path: /^\/admin\/v1\/tenants\/([^/]+)\/keys\/([^/]+)$/,
    reply: (req, m) => {
      const k = keys.find((x) => x.tenant === tenantOf(m) && x.vendor === decodeURIComponent(m![2]));
      const mode = (JSON.parse(req.body ?? '{}') as { mode?: TenantKeyItem['mode'] }).mode;
      if (k && mode) k.mode = mode;
      return { status: 200, body: {} };
    },
  },
  {
    method: 'DELETE',
    path: /^\/admin\/v1\/tenants\/([^/]+)\/keys\/([^/]+)$/,
    reply: (_req, m) => {
      const i = keys.findIndex((x) => x.tenant === tenantOf(m) && x.vendor === decodeURIComponent(m![2]));
      if (i >= 0) keys.splice(i, 1);
      return { status: 200, body: {} };
    },
  },
  {
    method: 'DELETE',
    path: /^\/admin\/v1\/picks\?/,
    reply: (req) => {
      const q = new URLSearchParams(req.path.slice(req.path.indexOf('?') + 1));
      const i = picks.findIndex((p) => ['operation', 'group', 'tenant', 'entity'].every((f) => (p[f as keyof Pick] ?? null) === q.get(f)));
      if (i >= 0) picks.splice(i, 1);
      return { status: 200, body: {} };
    },
  },
];
