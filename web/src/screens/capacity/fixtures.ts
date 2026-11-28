// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented capacity for `pnpm demo` and the tests: the pool members of the registry's demo routes
// (src/screens/registry/fixtures.ts) and two billing holds, one on the operator's fake-c key and one on
// tenant-b's fake-a key (src/screens/tenants/fixtures.ts). Times are set from the clock at each answer,
// so the demo always reads "2 min ago".
import type { FixtureRoute } from '../../fixtures/transport';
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
  return { members, holds };
}

// filterCapacity keeps what the server would for the query: members of the model and the vendor,
// and holds of the vendor.
export function filterCapacity(list: CapacityList, query: URLSearchParams): CapacityList {
  const model = query.get('model');
  const vendor = query.get('vendor');
  return {
    members: list.members.filter((m) => (!model || m.model === model) && (!vendor || m.vendor === vendor)),
    holds: list.holds.filter((h) => !vendor || h.vendor === vendor),
  };
}

export const fixtures: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/capacity', reply: (req) => ({ body: filterCapacity(capacityAt(Date.now()), req.query) }) },
];
