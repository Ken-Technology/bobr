// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented hourly points for `pnpm demo`: the history route of draft-concise (cost_per_call, three phases) and
// reply-thinking (latency_ms, one phase). Any other experiment or metric has no points.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';

type S = components['schemas'];

// One hour of one treatment against the control: the change and its interval (absent when the hour has none),
// and the units counted in each arm.
interface Hour { change: number; low?: number; high?: number; controlUnits: number; armUnits: number }

interface Series { metric: string; control: string; arm: string; controlValue: number; better: 'lower' | 'higher'; start: string; hours: Hour[] }

const HOUR = 3600_000;

function verdict(h: Hour, better: Series['better']): S['Comparison']['verdict'] {
  if (h.low === undefined || h.high === undefined) return 'undecided';
  if (h.high < 0) return better === 'lower' ? 'better' : 'worse';
  if (h.low > 0) return better === 'lower' ? 'worse' : 'better';
  return 'undecided';
}

// points builds a phase's stored points, one per hour from the series' start, each computed 55 minutes in.
function points(phase: number, s: Series): S['ReportPoint'][] {
  const t0 = Date.parse(s.start);
  return s.hours.map((h, i) => ({
    hour: new Date(t0 + i * HOUR).toISOString(),
    computed_at: new Date(t0 + i * HOUR + 55 * 60_000).toISOString(),
    phase,
    metric: s.metric,
    arms: [
      { variant: s.control, value: s.controlValue, n: h.controlUnits },
      { variant: s.arm, value: s.controlValue + h.change, n: h.armUnits },
    ] satisfies S['ArmValue'][],
    comparisons: [
      {
        variant: s.arm,
        change: h.change,
        low: h.low,
        high: h.high,
        relative: h.change / s.controlValue,
        verdict: verdict(h, s.better),
        alpha: 0.05,
      },
    ] satisfies S['Comparison'][],
  }) satisfies S['ReportPoint']);
}

const cost = { metric: 'cost_per_call', control: 'default', arm: 'concise', controlValue: 0.0102, better: 'lower' } as const;

// HISTORY[experiment][metric][phase] is the phase's points, oldest first.
const HISTORY: Record<string, Record<string, Record<number, S['ReportPoint'][]>>> = {
  'draft-concise': {
    cost_per_call: {
      // Phase 1, at 90/10: the first hour has one concise unit, so no interval.
      1: points(1, {
        ...cost,
        start: '2026-11-10T09:00:00Z',
        hours: [
          { change: -0.0042, controlUnits: 14, armUnits: 1 },
          { change: -0.0038, low: -0.006, high: -0.0016, controlUnits: 41, armUnits: 5 },
          { change: -0.0037, low: -0.0052, high: -0.0022, controlUnits: 88, armUnits: 10 },
          { change: -0.0039, low: -0.0047, high: -0.003, controlUnits: 131, armUnits: 15 },
          { change: -0.0038, low: -0.0044, high: -0.0033, controlUnits: 176, armUnits: 20 },
          { change: -0.0038, low: -0.0041, high: -0.0035, controlUnits: 220, armUnits: 25 },
        ],
      }),
      // Phase 2, at 50/50.
      2: points(2, {
        ...cost,
        start: '2026-11-13T09:00:00Z',
        hours: [
          { change: -0.0036, low: -0.0058, high: -0.0014, controlUnits: 9, armUnits: 8 },
          { change: -0.0039, low: -0.005, high: -0.0027, controlUnits: 31, armUnits: 30 },
          { change: -0.0038, low: -0.0046, high: -0.0031, controlUnits: 64, armUnits: 62 },
          { change: -0.0038, low: -0.0044, high: -0.0033, controlUnits: 97, armUnits: 99 },
          { change: -0.0039, low: -0.0042, high: -0.0035, controlUnits: 130, armUnits: 128 },
          { change: -0.0038, low: -0.0041, high: -0.0036, controlUnits: 166, armUnits: 163 },
          { change: -0.0039, low: -0.004, high: -0.0037, controlUnits: 199, armUnits: 201 },
          { change: -0.00385, low: -0.0039, high: -0.0038, controlUnits: 233, armUnits: 236 },
        ],
      }),
      // Phase 3, concise on a new model: two hours so far.
      3: points(3, {
        ...cost,
        start: '2026-11-18T09:00:00Z',
        hours: [
          { change: -0.0021, low: -0.0049, high: 0.0007, controlUnits: 12, armUnits: 11 },
          { change: -0.0024, low: -0.0038, high: -0.001, controlUnits: 37, armUnits: 39 },
        ],
      }),
    },
  },
  'reply-thinking': {
    latency_ms: {
      // Phase 1: low-thinking about 150 ms faster, the interval still crossing 0.
      1: points(1, {
        metric: 'latency_ms',
        control: 'default',
        arm: 'low-thinking',
        controlValue: 2140,
        better: 'lower',
        start: '2026-11-22T10:00:00Z',
        hours: [
          { change: -210, low: -980, high: 560, controlUnits: 6, armUnits: 5 },
          { change: -120, low: -720, high: 480, controlUnits: 15, armUnits: 14 },
          { change: -170, low: -590, high: 250, controlUnits: 24, armUnits: 25 },
          { change: -140, low: -500, high: 220, controlUnits: 33, armUnits: 31 },
          { change: -160, low: -440, high: 120, controlUnits: 42, armUnits: 41 },
          { change: -150, low: -400, high: 100, controlUnits: 50, armUnits: 52 },
          { change: -155, low: -370, high: 60, controlUnits: 61, armUnits: 59 },
          { change: -145, low: -340, high: 50, controlUnits: 70, armUnits: 69 },
          { change: -150, low: -320, high: 30, controlUnits: 79, armUnits: 80 },
          { change: -150, low: -300, high: 10, controlUnits: 88, armUnits: 90 },
        ],
      }),
    },
  },
};

export const historyFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: /^\/admin\/v1\/experiments\/([^/]+)\/history$/,
    reply: (req, match) => {
      const phases = HISTORY[decodeURIComponent(match![1])]?.[req.query.get('metric') ?? ''] ?? {};
      // No phase is the current one, the newest.
      const phase = req.query.has('phase') ? Number(req.query.get('phase')) : Math.max(0, ...Object.keys(phases).map(Number));
      return { body: { points: phases[phase] ?? [] } satisfies S['ReportHistory'] };
    },
  },
];
