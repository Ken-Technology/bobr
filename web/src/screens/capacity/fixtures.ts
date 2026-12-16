// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented capacity for `pnpm demo` and the tests: the pool members of the registry's demo routes
// (src/screens/registry/fixtures.ts), two billing holds, one on the operator's fake-c key and one on
// tenant-b's fake-a key (src/screens/tenants/fixtures.ts), and three open circuits, one of each kind.
// Times are set from the clock at each answer, so the demo always reads "2 min ago".
import type { components } from '../../api/schema';
import type { FixtureReply, FixtureRoute } from '../../fixtures/transport';
import type { OpenCircuit } from '../../lib/breaker';
import type { CapacityList, CapacityMember, VendorHold } from './capacity';

const MIN = 60_000;

// TENANT_B_KEY is tenant-b's key on fake-a, as the tenants screen lists it.
export const TENANT_B_KEY = 'tk_demo00000000000000000000001';

// capacityAt is the answer at now: members in route order (tier by tier), models by name. A member's
// share is of its own tier's tries, so a tier's shares add up to 1; the second tiers take no tries
// while the first tiers serve, and fake-c, which is held, takes none.
export function capacityAt(now: number): CapacityList {
  const at = (ms: number) => new Date(now + ms).toISOString().replace(/\.\d+Z$/, 'Z');
  const members: CapacityMember[] = [
    {
      model: 'large-1', vendor: 'fake-a', vendor_model: 'fake-a/large-1',
      concurrency: 24, ceiling: 256, in_flight: 9, rpm: 500, tpm: 200_000, limits_source: 'vendor_header',
      share_last_hour: 0.74, rate_limits_last_hour: 0, saved_at: at(-40_000),
    },
    {
      // The route caps it at 10 tries, 600 rpm and 90k tpm.
      model: 'large-1', vendor: 'fake-b', vendor_model: 'large-1-b',
      concurrency: 7.2, ceiling: 10, in_flight: 2, rpm: 600, tpm: 90_000, limits_source: 'config',
      last_rate_limit_at: at(-38 * MIN), share_last_hour: 0.26, rate_limits_last_hour: 1, saved_at: at(-40_000),
    },
    {
      // Tier 2, never used yet: it shows what a pool starts a member at.
      model: 'large-1', vendor: 'fake-c', vendor_model: 'c-large-1',
      concurrency: 4, ceiling: 256, in_flight: 0, rpm: 0, tpm: 0, limits_source: 'config',
      share_last_hour: 0, rate_limits_last_hour: 0,
    },
    {
      model: 'small-1', vendor: 'fake-b', vendor_model: 'small-1-b',
      concurrency: 11.4, ceiling: 256, in_flight: 7, rpm: 6000, tpm: 1_000_000, limits_source: 'vendor_header',
      share_last_hour: 1, rate_limits_last_hour: 0, saved_at: at(-12_000),
    },
    {
      model: 'small-1', vendor: 'fake-a', vendor_model: 'fake-a/small-1',
      concurrency: 4, ceiling: 256, in_flight: 0, rpm: 0, tpm: 0, limits_source: 'learned',
      share_last_hour: 0, rate_limits_last_hour: 0, saved_at: at(-3 * 60 * MIN),
    },
    {
      model: 'small-2', vendor: 'fake-a', vendor_model: 'fake-a/small-2',
      concurrency: 3.6, ceiling: 256, in_flight: 3, rpm: 0, tpm: 0, limits_source: 'learned',
      last_rate_limit_at: at(-2 * MIN), share_last_hour: 0.26, rate_limits_last_hour: 4, saved_at: at(-18_000),
    },
    {
      model: 'small-2', vendor: 'fake-b', vendor_model: 'small-2-b',
      concurrency: 11, ceiling: 256, in_flight: 6, rpm: 0, tpm: 0, limits_source: 'learned',
      share_last_hour: 0.74, rate_limits_last_hour: 0, saved_at: at(-18_000),
    },
  ];
  const holds: VendorHold[] = [
    { project: 'demo', vendor: 'fake-c', key_id: '', reason: 'billing', held_until: at(8 * MIN), set_at: at(-2 * MIN) },
    { project: 'demo', vendor: 'fake-a', key_id: TENANT_B_KEY, reason: 'billing', held_until: at(4 * MIN), set_at: at(-6 * MIN) },
  ];
  // In the server's order, by vendor then model: small-2's fake-a waited out its cool-down and its next call tries
  // it again; large-1's fake-b failed five times in a row 10 s ago; fake-c's account failed (its hold above).
  // small-1 routes to fake-b and fake-a only, so its page shows none.
  const circuits: OpenCircuit[] = [
    { model: 'small-2', vendor: 'fake-a', until: at(-5_000), trial: true },
    { model: 'large-1', vendor: 'fake-b', until: at(20_000), trial: false },
    { vendor: 'fake-c', until: at(3 * MIN), trial: false },
  ];
  return { members, holds, circuits };
}

// filterCapacity keeps what the server would for the query: members of the model and the vendor,
// holds of the vendor, and circuits of the vendor and of the model, with the vendor-wide ones that
// stop the model too.
export function filterCapacity(list: CapacityList, query: URLSearchParams): CapacityList {
  const model = query.get('model');
  const vendor = query.get('vendor');
  return {
    members: list.members.filter((m) => (!model || m.model === model) && (!vendor || m.vendor === vendor)),
    holds: list.holds.filter((h) => !vendor || h.vendor === vendor),
    circuits: (list.circuits ?? []).filter((c) => (!vendor || c.vendor === vendor) && (!model || !c.model || c.model === model)),
  };
}

// released holds the holds a release took away this session, by vendor and key, so the demo and the tests
// see a release take effect. resetReleased puts them back: the tests share this module.
const released = new Set<string>();
const holdKey = (vendor: string, key = '') => `${vendor}/${key}`;

export function resetReleased(): void {
  released.clear();
}

// release ends the hold on the vendor's operator key, or on key_id: a change of kind hold named for the
// vendor, as the server writes. A hold that is not there, or was released already, answers not_found.
function release(body: string | undefined, reason: string): FixtureReply {
  const b = JSON.parse(body ?? '{}') as { vendor?: string; key_id?: string };
  const vendor = b.vendor ?? '';
  const k = holdKey(vendor, b.key_id);
  const held = capacityAt(Date.now()).holds.some((h) => holdKey(h.vendor, h.key_id) === k);
  if (!held || released.has(k)) return { status: 404, body: { error: { code: 'not_found', message: `No billing hold on ${vendor}.` } } };
  released.add(k);
  const result: components['schemas']['BudgetWriteResult'] = {
    change: {
      id: 1, project: 'demo', kind: 'hold', name: vendor, version: 1, before: null, after: null,
      reason, actor: 'ana@example.com', actor_kind: 'user', created_at: new Date().toISOString(),
    },
  };
  return { body: result };
}

export const fixtures: FixtureRoute[] = [
  {
    method: 'GET', path: '/admin/v1/capacity',
    reply: (req) => {
      const list = capacityAt(Date.now());
      const holds = list.holds.filter((h) => !released.has(holdKey(h.vendor, h.key_id)));
      // Releasing the operator key's hold closes the vendor's own circuit, as the server's release does.
      const circuits = list.circuits.filter((c) => c.model || !released.has(holdKey(c.vendor)));
      return { body: filterCapacity({ ...list, holds, circuits }, req.query) };
    },
  },
  { method: 'POST', path: '/admin/v1/capacity/release', reply: (req) => release(req.body, req.headers['X-Bobr-Reason'] ?? '') },
];
