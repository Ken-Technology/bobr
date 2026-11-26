// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented capacity for `pnpm demo` and the tests: two models with a pool tier and two billing
// holds. Times are set from the clock at each answer, so the demo always reads "2 min ago".
import type { FixtureRoute } from '../../fixtures/transport';
import type { CapacityList, CapacityMember, VendorHold } from './capacity';

const MIN = 60_000;

// capacityAt is the answer at now: members in route order, models by name.
export function capacityAt(now: number): CapacityList {
  const at = (ms: number) => new Date(now + ms).toISOString().replace(/\.\d+Z$/, 'Z');
  const members: CapacityMember[] = [
    {
      model: 'large-1', vendor: 'fake-a', vendor_model: 'large-1',
      concurrency: 24, ceiling: 64, in_flight: 9, rpm: 500, tpm: 200_000, limits_source: 'config',
      share_last_hour: 0.61, rate_limits_last_hour: 0, saved_at: at(-40_000),
    },
    {
      model: 'large-1', vendor: 'fake-b', vendor_model: 'large-1-0925',
      concurrency: 7.2, ceiling: 256, in_flight: 2, rpm: 0, tpm: 0, limits_source: 'learned',
      last_rate_limit_at: at(-38 * MIN), share_last_hour: 0.39, rate_limits_last_hour: 1, saved_at: at(-40_000),
    },
    {
      model: 'pooled-1', vendor: 'fake-p1', vendor_model: 'pooled-1',
      concurrency: 3.6, ceiling: 256, in_flight: 3, rpm: 0, tpm: 0, limits_source: 'learned',
      last_rate_limit_at: at(-2 * MIN), share_last_hour: 0.26, rate_limits_last_hour: 4, saved_at: at(-18_000),
    },
    {
      model: 'pooled-1', vendor: 'fake-p2', vendor_model: 'pooled-1',
      concurrency: 11.4, ceiling: 256, in_flight: 7, rpm: 6000, tpm: 1_000_000, limits_source: 'vendor_header',
      share_last_hour: 0.74, rate_limits_last_hour: 0, saved_at: at(-12_000),
    },
  ];
  const holds: VendorHold[] = [
    { project: 'demo', vendor: 'fake-d', key_id: '', reason: 'billing', held_until: at(8 * MIN), set_at: at(-2 * MIN) },
    { project: 'demo', vendor: 'fake-c', key_id: 'tk_01', reason: 'billing', held_until: at(4 * MIN), set_at: at(-6 * MIN) },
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
