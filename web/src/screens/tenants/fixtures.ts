// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented tenants for `pnpm demo`, named as the calls and the registry's overrides name them: tenant-a
// has a healthy key, tenant-b a failing one, tenant-7 two stored picks of which one is stale. A key's calls
// are the spend fixture's calls that tenant's key paid. Writes change these lists until the page reloads.
import type { ApiObject } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { TENANT_KEYS, tenantPaidCalls } from '../spend/fixtures';
import type { Pick, TenantKeyItem } from './tenants';

const ago = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString();
const storedAgo = (tenant: string) => 24 * TENANT_KEYS.find((k) => k.tenant === tenant)!.days;

const keys: TenantKeyItem[] = [
  {
    id: 'tk_demo00000000000000000000000', project: 'demo', tenant: 'tenant-a', vendor: 'fake-a', hint: 'me-1', verified: 'ok', mode: 'fallback',
    privacy: { zdr: 'account', no_training: 'account', regions: ['eu'], evidence: 'The tenant signed the vendor terms' },
    created_at: ago(storedAgo('tenant-a')), created_by: 'ana@example.com',
    health: { last_ok_at: ago(0.05), calls_30d: 0 },
  },
  {
    id: 'tk_demo00000000000000000000001', project: 'demo', tenant: 'tenant-b', vendor: 'fake-a', hint: 'b-77', verified: 'unverified', mode: 'exclusive',
    created_at: ago(storedAgo('tenant-b')), created_by: 'ana@example.com',
    health: { last_ok_at: ago(2), last_error_at: ago(0.1), last_error_kind: 'auth', calls_30d: 0 },
  },
];

// liveTenantKeys counts the vendor's tenant keys that are not revoked: each is sealed to the vendor's name,
// so the vendor cannot be renamed while it has one.
export function liveTenantKeys(vendor: string): number {
  return keys.filter((k) => k.vendor === vendor && !k.revoked_at).length;
}

const picks: Pick[] = [
  { project: 'demo', operation: 'support.reply', tenant: 'tenant-7', model: 'alt-1', set_at: ago(24 * 6), set_by: 'bo@example.com' },
  { project: 'demo', operation: 'support.classify', tenant: 'tenant-7', entity: 'e9', model: 'small-2', set_at: ago(24 * 2), set_by: 'bo@example.com' },
  { project: 'demo', group: 'support', tenant: 'tenant-b', model: 'large-1', set_at: ago(24 * 4), set_by: 'bo@example.com' },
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
// list answers keys with their calls of the last 30 days: each tenant has one key, so its key's calls
// are the calls its own keys paid.
const list = (items: TenantKeyItem[]) => ({
  body: { keys: items.map((k) => (k.health ? { ...k, health: { ...k.health, calls_30d: tenantPaidCalls(k.tenant) } } : k)), next_cursor: '' },
});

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

// The demo's routes of this screen. The registry fixture owns the list of overrides there, from the store its
// writes go to.
export const demo: FixtureRoute[] = fixtures.filter((r) => r.path !== '/admin/v1/objects/override');
