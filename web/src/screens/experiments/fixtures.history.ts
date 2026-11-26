// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented hourly points for `pnpm demo`, built from the page fixtures' reports so History agrees with Results.
// The server keeps the newest report of each hour (internal/store/ab_reports.go), so a phase has one point per hour
// from its start to its newest report, and that last point is the report's metric as Results shows it.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { experiments } from './fixtures.page';

type S = components['schemas'];
type Report = (typeof experiments)[string]['reports'][number];

const HOUR = 3600_000;
// An arm with fewer units than this has no interval yet.
const MIN_UNITS = 5;

const iso = (t: number) => new Date(t).toISOString();
const round = (v: number) => Number(v.toPrecision(4));

// wobble is a fixed swing in [-1, 1] for hour i, so the points look measured and stay the same on every load.
const wobble = (i: number) => 0.6 * Math.sin(i * 1.7) + 0.4 * Math.sin(i * 0.37);

function verdict(low: number, high: number, better: S['MetricResult']['better']): S['Comparison']['verdict'] {
  if (better === 'none') return 'undecided';
  if (high < 0) return better === 'lower' ? 'better' : 'worse';
  if (low > 0) return better === 'lower' ? 'worse' : 'better';
  return 'undecided';
}

// earlier is comparison c as it stood at hour i, with share of the final units counted: its interval wider by the
// square root of the units still missing, the change wandering inside it, and no interval under MIN_UNITS a arm.
function earlier(c: S['Comparison'], m: S['MetricResult'], i: number, share: number, units: number): S['Comparison'] {
  if (c.change === undefined) return c;
  const widen = 1 / Math.sqrt(share);
  const change = round(c.change + wobble(i) * ((c.high ?? c.change) - (c.low ?? c.change)) * 0.4 * (widen - 1));
  const out: S['Comparison'] = { variant: c.variant, change, verdict: 'undecided', alpha: c.alpha };
  const scale = c.relative !== undefined && c.change !== 0 ? c.relative / c.change : undefined;
  if (scale !== undefined) out.relative = round(change * scale);
  if (units < MIN_UNITS || c.low === undefined || c.high === undefined) return out;
  out.low = round(change - (c.change - c.low) * widen);
  out.high = round(change + (c.high - c.change) * widen);
  if (scale !== undefined) {
    out.relative_low = round(out.low * scale);
    out.relative_high = round(out.high * scale);
  }
  out.verdict = m.role === 'decides' ? verdict(out.low, out.high, m.better) : 'undecided';
  return out;
}

// points is one metric's stored points of the phase report r reads: one per hour from the phase's start to the hour
// r was computed in, each computed 55 minutes into its hour, and the last one r itself.
function points(r: Report, metric: string): S['ReportPoint'][] {
  const m = r.metrics.find((x) => x.metric === metric);
  if (!m) return [];
  const first = Math.floor(Date.parse(r.start) / HOUR) * HOUR;
  const last = Math.floor(Date.parse(r.computed_at) / HOUR) * HOUR;
  const hours = (last - first) / HOUR + 1;
  const control = m.arms.find((a) => a.variant === r.control);
  return Array.from({ length: hours }, (_, i) => {
    const hour = first + i * HOUR;
    if (i === hours - 1) return { hour: iso(hour), computed_at: r.computed_at, phase: r.phase, metric, arms: m.arms, comparisons: m.comparisons };
    const share = (i + 1) / hours;
    const arms = m.arms.map((a) => ({ ...a, n: Math.max(1, Math.round(a.n * share)) }));
    const units = (variant: string) => Math.min(...arms.filter((a) => a.variant === variant || a.variant === r.control).map((a) => a.n));
    const comparisons = (m.comparisons ?? []).map((c) => earlier(c, m, i, share, units(c.variant)));
    // Each treatment's value is the control's plus its change, so the arms and the comparisons agree.
    for (const c of comparisons) {
      const a = arms.find((x) => x.variant === c.variant);
      if (a && control?.value !== undefined && c.change !== undefined) a.value = round(control.value + c.change);
    }
    return { hour: iso(hour), computed_at: iso(hour + 55 * 60_000), phase: r.phase, metric, arms, comparisons };
  });
}

export const historyFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: /^\/admin\/v1\/experiments\/([^/]+)\/history$/,
    reply: (req, match) => {
      const name = decodeURIComponent(match![1]);
      const e = experiments[name];
      if (!e) return { status: 404, body: { error: { code: 'not_found', message: `experiment ${name} does not exist` } } };
      const phases = e.detail.phases.length;
      if (!phases) return { status: 404, body: { error: { code: 'not_found', message: `experiment ${name} has not started` } } };
      // No phase is the current one, the newest.
      const phase = req.query.has('phase') ? Number(req.query.get('phase')) : phases;
      const report = e.reports.find((r) => r.phase === phase);
      return { body: { points: report ? points(report, req.query.get('metric') ?? '') : [] } satisfies S['ReportHistory'] };
    },
  },
];
