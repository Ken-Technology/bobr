// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The drift screen's data: the report's rows split into one chart per question, the baseline band,
// the days each flag fell on, and the filters read from the address.
import type { components, paths } from '../../api/schema';

export type DriftAnswer = paths['/admin/v1/verdicts/drift']['get']['responses'][200]['content']['application/json'];
export type DriftAnswerRow = components['schemas']['DriftRow'];

// A point's value is null on a day every answer abstained. flags keeps a flag the screen does not know.
export interface DriftPoint { day: string; value: number | null; baseline: number | null; flags: string[]; disagreeWith: string[] }
export interface DriftSeries { vendor: string; points: DriftPoint[] } // points sorted by day
// A question id seen with two kinds has a group for each.
export interface DriftGroup { operation: string; question: string; kind: string; series: DriftSeries[] } // series sorted by vendor

const cmp = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

// groupDrift splits the answer's rows by operation and question, then by vendor.
export function groupDrift(rows: DriftAnswerRow[]): DriftGroup[] {
  const groups = new Map<string, DriftGroup>();
  for (const r of rows) {
    const key = `${r.operation}\u0000${r.question}\u0000${r.kind}`;
    let g = groups.get(key);
    if (!g) groups.set(key, (g = { operation: r.operation, question: r.question, kind: r.kind, series: [] }));
    let s = g.series.find((x) => x.vendor === r.vendor);
    if (!s) g.series.push((s = { vendor: r.vendor, points: [] }));
    s.points.push({ day: r.day, value: r.value, baseline: r.baseline, flags: r.flags ?? [], disagreeWith: r.disagree_with ?? [] });
  }
  const out = [...groups.values()].sort((a, b) => cmp(a.operation, b.operation) || cmp(a.question, b.question) || cmp(a.kind, b.kind));
  for (const g of out) {
    g.series.sort((a, b) => cmp(a.vendor, b.vendor));
    for (const s of g.series) s.points.sort((a, b) => cmp(a.day, b.day));
  }
  return out;
}

const round = (v: number) => Math.round(v * 1e6) / 1e6;

// band is the baseline plus and minus the threshold, clipped to 0 and max; null when there is no baseline.
// The chart passes max Infinity for a score question, whose value is a mean level index.
export function band(baseline: number | null, threshold: number, max = 1): [number, number] | null {
  if (baseline === null) return null;
  return [Math.max(0, round(baseline - threshold)), Math.min(max, round(baseline + threshold))];
}

// flagDays lists, per flag, the days a series carries it: { shift: ['2026-11-22', ...] }.
export function flagDays(series: DriftSeries): Record<string, string[]> {
  const out: Record<string, string[]> = {};
  for (const p of series.points) {
    for (const f of p.flags) (out[f] ??= []).push(p.day);
  }
  return out;
}

type Num = 'days' | 'min' | 'threshold';
const DEFAULTS: Record<Num, number> = { days: 14, min: 50, threshold: 0.15 };

// valid says whether the report accepts n for key: days 1 to 90, min 1 to 1,000,000 (whole numbers),
// threshold above 0 and at most 1.
export function valid(key: Num, n: number): boolean {
  if (!Number.isFinite(n)) return false;
  if (key === 'threshold') return n > 0 && n <= 1;
  return Number.isInteger(n) && n >= 1 && n <= (key === 'days' ? 90 : 1_000_000);
}

// driftQuery reads the filters from the URL query, with the defaults: days 14, min 50, threshold 0.15.
// A value the report would refuse reads as its default.
export function driftQuery(q: URLSearchParams): { operation: string; question: string; days: number; min: number; threshold: number } {
  const num = (key: Num) => {
    const s = q.get(key)?.trim();
    const n = s ? Number(s) : NaN;
    return valid(key, n) ? n : DEFAULTS[key];
  };
  return { operation: q.get('operation') ?? '', question: q.get('question') ?? '', days: num('days'), min: num('min'), threshold: num('threshold') };
}
