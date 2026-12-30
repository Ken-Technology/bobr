// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The pure part of the Batch targets screen: names, order and the numbers each lane shows.
import type { components } from '../../api/schema';
import { count, duration } from '../../lib/format';
import type { ListField } from '../../ui/listTools';

type S = components['schemas'];
export type Target = S['TargetView'];
export type TargetList = S['BatchTargetList'];

export const TARGETS_PATH = '/admin/v1/batch/targets';

// TARGET_FIELDS are what a person filters the targets by. The list is loaded whole, so the browser filters it.
export const TARGET_FIELDS: ListField<Target>[] = [
  { key: 'model', label: 'Model', get: (t) => t.model },
  { key: 'vendor', label: 'Vendor', get: (t) => t.target.vendor },
  { key: 'lane', label: 'Lane', values: ['batch', 'flex', 'sync'], get: (t) => t.target.lane },
  { key: 'source', label: 'Source', values: ['measured', 'prior'], words: { measured: 'Measured', prior: 'Prior' }, get: (t) => sourceOf(t) },
];

// sourceOf is where a target's numbers come from: measured, or the priors it plans with until then.
export function sourceOf(t: Target): 'measured' | 'prior' {
  return t.stats.source === 'measured' ? 'measured' : 'prior';
}

// targetKey tells one target from every other of the answer: its model, vendor, lane, the vendor's model and its
// tier. It is the row's key and, in the address, the target open beside the list.
export const targetKey = (t: Target) => `${t.model} ${t.target.vendor} ${t.target.lane} ${t.target.vendor_model} ${t.tier}`;

// targetText is what the plain words search: the name, the model and the vendor's own name for the model.
export const targetText = (t: Target) => [targetName(t), t.model, t.target.vendor_model];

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

// measured reports whether the target has ended a batch or a call: with 0 samples its rates are
// nothing yet, not 0%. An answer without samples keeps its rates.
const measured = (t: Target) => num(t.stats.samples) !== 0;

// failRate is the share of rows expired or errored; undefined before the first sample.
export function failRate(t: Target): number | undefined {
  return measured(t) ? num(t.stats.row_fail_rate) : undefined;
}

// busyRate is the share of flex attempts the vendor turned away busy; the flex lane only, and
// undefined before the first sample.
export function busyRate(t: Target): number | undefined {
  return t.target.lane === 'flex' && measured(t) ? num(t.stats.flex_busy_rate) : undefined;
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
