// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented batch targets for `pnpm demo` and the tests: model small-1 on fake-a's batch, flex and
// sync lanes, measured, and on fake-b's batch lane, still on its priors. Only fixtures mode loads it.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { type Target, type TargetList, TARGETS_PATH } from './targets';

type TargetStats = components['schemas']['TargetStats'];

// target builds one target: zero numbers, measured, and a max_active of 20 on the batch lane.
export function target(model: string, vendor: string, lane: string, stats: Partial<TargetStats> = {}, rest: Partial<Target> = {}): Target {
  return {
    target: { vendor, vendor_model: `${vendor.replace(/^fake-/, '')}-${model}`, lane },
    model,
    tier: 0,
    stats: {
      source: 'measured', samples: 12, turnaround_s: 0, turnaround_p50_s: 0, turnaround_p95_s: 0, cancel_s: 0,
      row_fail_rate: 0, latency_p50_ms: 0, latency_p95_ms: 0, flex_busy_rate: 0, ...stats,
    },
    in_flight: 0,
    max_active: lane === 'batch' ? 20 : 0,
    ...rest,
  };
}

// TARGETS are out of order on purpose: the screen sorts them.
export const TARGETS: Target[] = [
  target('small-1', 'fake-a', 'sync', { samples: 1240, latency_p50_ms: 1100, latency_p95_ms: 4200, row_fail_rate: 0.004 }),
  target('small-1', 'fake-b', 'batch', {
    source: 'prior', samples: 4, turnaround_s: 86_400, turnaround_p50_s: 3600, turnaround_p95_s: 86_400, cancel_s: 600,
  }, { tier: 1 }),
  target('small-1', 'fake-a', 'flex', {
    samples: 340, latency_p50_ms: 2400, latency_p95_ms: 9800, row_fail_rate: 0.01, flex_busy_rate: 0.06,
  }),
  target('small-1', 'fake-a', 'batch', {
    samples: 12, turnaround_s: 48, turnaround_p50_s: 31, turnaround_p95_s: 48, cancel_s: 90, row_fail_rate: 0.03,
  }, { tier: 1, in_flight: 2, max_active: 10 }),
];

// targetsAnswer is the route's answer: the targets of the model and vendor asked, when asked.
export function targetsAnswer(q: URLSearchParams, ts: Target[] = TARGETS): TargetList {
  const model = q.get('model');
  const vendor = q.get('vendor');
  return { targets: ts.filter((t) => (!model || t.model === model) && (!vendor || t.target.vendor === vendor)) };
}

export const fixtures: FixtureRoute[] = [
  { method: 'GET', path: TARGETS_PATH, reply: (req) => ({ body: targetsAnswer(req.query) }) },
];
