// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The pure part of the Batch targets screen: names, order and the numbers each lane shows.
import type { components } from '../../api/schema';
import { count, duration } from '../../lib/format';
import type { Facet } from '../../ui/filter';

type S = components['schemas'];
export type Target = S['TargetView'];
export type TargetList = S['BatchTargetList'];

export const TARGETS_PATH = '/admin/v1/batch/targets';

// TARGET_FACETS are the route's two filters; both take any text.
export const TARGET_FACETS: Facet[] = [
  { key: 'model', label: 'model' },
  { key: 'vendor', label: 'vendor' },
];

const LANES = ['batch', 'flex', 'sync'];

// targetName is "fake-a@batch", the form the CLI and a row's exclusions use.
export function targetName(t: Target): string {
  return `${t.target.vendor}@${t.target.lane}`;
}

const rank = (lane: string) => (LANES.includes(lane) ? LANES.indexOf(lane) : LANES.length);
const cmp = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

// sortTargets orders by model, then lane (batch, flex, sync, then any other), then vendor. It
// returns a new list.
export function sortTargets(ts: Target[]): Target[] {
  return [...ts].sort((a, b) =>
    cmp(a.model, b.model)
    || rank(a.target.lane) - rank(b.target.lane)
    || cmp(a.target.lane, b.target.lane)
    || cmp(a.target.vendor, b.target.vendor)
    || a.tier - b.tier
    || cmp(a.target.vendor_model, b.target.vendor_model));
}

// inFlight is the target's vendor batches in flight against its max_active, "3 of 10", with the
// bar's fill; undefined when max_active is 0, as it is for sync and flex.
export function inFlight(t: Target): { text: string; fraction: number } | undefined {
  if (!(t.max_active > 0)) return undefined;
  const n = num(t.in_flight) ?? 0;
  return { text: `${count(n)} of ${count(t.max_active)}`, fraction: Math.min(1, n / t.max_active) };
}

// num is v when the answer carries it as a number.
export function num(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
}

const ms = (s: unknown) => {
  const v = num(s);
  return v === undefined ? undefined : v * 1000;
};

// times are the p50 and p95 the table shows, in ms: on the batch lane the turnaround from submit
// to end, on any other lane the call latency.
export function times(t: Target): { p50?: number; p95?: number } {
  const s = t.stats;
  if (t.target.lane === 'batch') return { p50: ms(s.turnaround_p50_s), p95: ms(s.turnaround_p95_s) };
  return { p50: num(s.latency_p50_ms), p95: num(s.latency_p95_ms) };
}

// cancelMs is how long a cancel takes, in ms; the batch lane only.
export function cancelMs(t: Target): number | undefined {
  return t.target.lane === 'batch' ? ms(t.stats.cancel_s) : undefined;
}

// busyRate is the share of flex attempts the vendor turned away busy; the flex lane only.
export function busyRate(t: Target): number | undefined {
  return t.target.lane === 'flex' ? num(t.stats.flex_busy_rate) : undefined;
}

// span is a duration that may run to hours: under a minute as duration writes it ("820 ms",
// "48 s"), then "1.5 min", "25 min", "2.4 h", "24 h", one decimal under 10.
export function span(msecs: number): string {
  const one = (v: number, unit: string) => `${v < 9.95 ? v.toFixed(1) : count(Math.round(v))} ${unit}`;
  const s = msecs / 1000;
  if (s < 59.5) return duration(msecs);
  if (s < 3570) return one(s / 60, 'min');
  return one(s / 3600, 'h');
}
