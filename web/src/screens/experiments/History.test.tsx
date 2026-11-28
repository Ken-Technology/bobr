// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { cleanup, screen, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { dateShort, timeOfDay } from '../../lib/format';
import { renderWithApp } from '../../test/render';

type S = components['schemas'];

// ---- hourly points ------------------------------------------------------------------------------------------
// The tests' own hourly points, a few hours of each phase, so they do not move with the demo's fixtures.

// One hour of one treatment against the control: the change and its interval (absent when the hour has none),
// and the units counted in each arm.
interface Hour { change: number; low?: number; high?: number; controlUnits: number; armUnits: number }

interface Series { metric: string; control: string; arm: string; controlValue: number; better: 'lower' | 'higher'; start: string; hours: Hour[] }

function hourVerdict(h: Hour, better: Series['better']): S['Comparison']['verdict'] {
  if (h.low === undefined || h.high === undefined) return 'undecided';
  if (h.high < 0) return better === 'lower' ? 'better' : 'worse';
  if (h.low > 0) return better === 'lower' ? 'worse' : 'better';
  return 'undecided';
}

// points builds a phase's stored points, one per hour from the series' start, each computed 55 minutes in.
function points(phase: number, s: Series): S['ReportPoint'][] {
  const t0 = Date.parse(s.start);
  return s.hours.map((h, i) => ({
    hour: new Date(t0 + i * 3600_000).toISOString(),
    computed_at: new Date(t0 + i * 3600_000 + 55 * 60_000).toISOString(),
    phase,
    metric: s.metric,
    arms: [
      { variant: s.control, value: s.controlValue, n: h.controlUnits },
      { variant: s.arm, value: s.controlValue + h.change, n: h.armUnits },
    ],
    comparisons: [{
      variant: s.arm, change: h.change, low: h.low, high: h.high, relative: h.change / s.controlValue,
      verdict: hourVerdict(h, s.better), alpha: 0.05,
    }],
  }));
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
      // Phase 3, concise on a new model: two hours, the first with an interval past 0.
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
        metric: 'latency_ms', control: 'default', arm: 'low-thinking', controlValue: 2140, better: 'lower', start: '2026-11-22T10:00:00Z',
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

// historyRoute answers the history route from HISTORY, the newest phase when none is named.
const historyRoute: FixtureRoute = {
  method: 'GET',
  path: /^\/admin\/v1\/experiments\/([^/]+)\/history$/,
  reply: (req, match) => {
    const phases = HISTORY[decodeURIComponent(match![1])]?.[req.query.get('metric') ?? ''] ?? {};
    const phase = req.query.has('phase') ? Number(req.query.get('phase')) : Math.max(0, ...Object.keys(phases).map(Number));
    return { body: { points: phases[phase] ?? [] } satisfies S['ReportHistory'] };
  },
};

// ---- the experiment ------------------------------------------------------------------------------------------

// draft-concise: concluded after a guardrail stop, three phases at the demo fixtures' times. Phase 1 at 90/10,
// phase 2 at 50/50, phase 3 at 50/50 with concise on a new model. As on the real server, the drain and the stop
// rows come a few milliseconds after the experiment's end, and the conclude an hour later; the end stays at the
// stop's.
const variants = (control: number, concise: number, model: string) => [
  { name: 'default', weight: control, settings: { model: 'ab-large' } },
  { name: 'concise', weight: concise, settings: { model } },
] satisfies S['Variant'][];

const ENDED = '2026-11-20T14:00:00.000Z';

const PHASES = [
  { number: 1, start: '2026-11-10T09:00:00Z', end: '2026-11-13T09:00:00Z', change_id: 11, weights: { default: 90, concise: 10 },
    arms: ['default', 'concise'], variants: variants(90, 10, 'ab-small') },
  { number: 2, start: '2026-11-13T09:00:00Z', end: '2026-11-18T09:00:00Z', change_id: 12, weights: { default: 50, concise: 50 },
    arms: ['default', 'concise'], variants: variants(50, 50, 'ab-small') },
  { number: 3, start: '2026-11-18T09:00:00Z', end: ENDED, change_id: 13, weights: { default: 50, concise: 50 },
    arms: ['default', 'concise'], variants: variants(50, 50, 'ab-flaky') },
] satisfies S['Phase'][];

const EVENTS = [
  { at: '2026-11-20T14:00:00.010Z', type: 'drain', phase: 3, change_id: 14, kind: 'operation', name: 'demo.summarize',
    detail: 'arm=concise guardrail=error_rate' },
  { at: '2026-11-20T14:00:00.010Z', type: 'stop', phase: 3, change_id: 15, kind: 'experiment', name: 'draft-concise' },
  { at: '2026-11-20T15:00:00Z', type: 'conclude', phase: 3, change_id: 16, kind: 'experiment', name: 'draft-concise' },
] satisfies S['PhaseEvent'][];

const SPEC = {
  operation: 'demo.summarize',
  control: 'default',
  primary: { metric: 'cost_per_call' },
  mode: 'sequential',
  state: 'concluded',
  started_at: '2026-11-10T09:00:00Z',
  ended_at: ENDED,
  end_reason: 'guardrail error_rate',
  shipped: 'default',
} satisfies S['ExperimentSpec'];

const DETAIL = { name: 'draft-concise', version: 7, spec: SPEC, phases: PHASES, events: EVENTS } satisfies S['ExperimentDetail'];

// report is a stored report of one phase, with only the alerts set.
function report(phase: number, alerts: S['ReportAlert'][] = []): S['Report'] {
  return {
    project: 'demo', experiment: 'draft-concise', operation: 'demo.summarize', phase, phases: 3,
    start: PHASES[phase - 1]?.start ?? PHASES[0].start, computed_at: '2026-11-20T15:00:00Z', state: 'concluded',
    control: 'default', unit: 'unit', mode: 'sequential', alpha: 0.05,
    split_check: { status: 'ok', units: {}, expected: {}, crossovers: 0, leak_units: 0, no_unit_calls: 0 },
    arms: [], metrics: [], verdict: { status: 'undecided', decided: false }, alerts,
  } satisfies S['Report'];
}

const ALERT = { type: 'ab.guardrail', at: ENDED,
  channels: [{ channel: 'ops', sent: false, error: 'channel ops does not exist' }] } satisfies S['ReportAlert'];

// routes answers the experiment with detail, its report by phase (phase 3, the current one, has the alert), and
// its history from HISTORY unless history overrides it.
function routes(detail: S['ExperimentDetail'] = DETAIL, history?: FixtureRoute): FixtureRoute[] {
  return [
    { method: 'GET', path: `/admin/v1/experiments/${detail.name}`, reply: () => ({ body: detail }) },
    {
      method: 'GET',
      path: `/admin/v1/experiments/${detail.name}/report`,
      reply: (req) => {
        const n = Number(req.query.get('phase') ?? detail.phases.length);
        return { body: report(n, n === 3 ? [ALERT] : []) };
      },
    },
    ...(history ? [history] : []),
    historyRoute,
  ];
}

// sized stands in for ResizeObserver, which jsdom lacks: it reports width() as soon as it observes a box.
function sized(width: () => number) {
  class Sized {
    cb: ResizeObserverCallback;
    constructor(cb: ResizeObserverCallback) {
      this.cb = cb;
    }
    observe() {
      this.cb([{ contentRect: { width: width() } } as ResizeObserverEntry], this as unknown as ResizeObserver);
    }
    unobserve() {}
    disconnect() {}
  }
  vi.stubGlobal('ResizeObserver', Sized);
}

const historyCalls = (calls: ApiRequest[]) => calls.filter((c) => c.path === '/admin/v1/experiments/draft-concise/history');

async function shown(hash: string, detail?: S['ExperimentDetail'], history?: FixtureRoute) {
  const out = renderWithApp({ routes: routes(detail, history), hash });
  const root = await screen.findByTestId('exh');
  return { ...out, root };
}

// The table's body rows, each as its cells' text.
function tableRows(root: HTMLElement): string[][] {
  const table = within(root).getByRole('table');
  return within(table).getAllByRole('row').slice(1).map((r) => within(r).getAllByRole('cell').map((c) => c.textContent ?? ''));
}

// An hour is written without its seconds: "Nov 13 09:00".
const hourText = (iso: string) => `${dateShort(iso)} ${timeOfDay(iso).slice(0, 5)}`;

describe('experiment history', () => {
  it('reads the primary metric for the phase in the address', async () => {
    const { calls, root } = await shown('#/experiments/draft-concise/history?phase=2');
    await within(root).findByRole('img');
    const asked = historyCalls(calls);
    expect(asked.length).toBeGreaterThan(0);
    expect(asked.every((c) => c.query.get('phase') === '2' && c.query.get('metric') === 'cost_per_call')).toBe(true);
    const reports = calls.filter((c) => c.path === '/admin/v1/experiments/draft-concise/report');
    expect(reports.length).toBeGreaterThan(0);
    expect(reports.every((c) => c.query.get('phase') === '2' && !c.query.has('fresh'))).toBe(true);
  });

  it('reads the current phase when none is named', async () => {
    const { calls, root } = await shown('#/experiments/draft-concise/history');
    await within(root).findByRole('img');
    const asked = historyCalls(calls);
    expect(asked.length).toBeGreaterThan(0);
    expect(asked.every((c) => !c.query.has('phase') && c.query.get('metric') === 'cost_per_call')).toBe(true);
    expect(calls.some((c) => c.path === '/admin/v1/experiments/draft-concise/report' && !c.query.has('phase'))).toBe(true);
    // The chart names the current phase, the newest.
    expect(within(root).getByRole('img').getAttribute('aria-label')).toBe('cost_per_call change against default by hour, phase 3');
  });

  it('draws a band and a line per treatment arm', async () => {
    const { root } = await shown('#/experiments/draft-concise/history?phase=2');
    const chart = await within(root).findByRole('img', { name: 'cost_per_call change against default by hour, phase 2' });
    expect(chart.getAttribute('viewBox')).toBe('0 0 640 220');
    const arms = chart.querySelectorAll('[data-arm]');
    expect(arms).toHaveLength(1);
    const concise = chart.querySelector('[data-arm="concise"]')!;
    expect(chart.querySelector('[data-arm="default"]')).toBeNull();
    expect(concise.querySelectorAll('polygon')).toHaveLength(1);       // eight hours, each with an interval
    expect(concise.querySelectorAll('path')).toHaveLength(1);          // the line through the changes
    expect(concise.querySelectorAll('circle')).toHaveLength(8);        // a dot per hour
    expect(chart.querySelector('.exh-zero')).not.toBeNull();
    const labels = [...chart.querySelectorAll('text')].map((t) => t.textContent);
    expect(labels).toContain('0');
    // The scale runs from -s to +s, s 1.1 times the largest bound: 0.0058 * 1.1.
    expect(labels).toContain('+$0.00638');
    expect(labels).toContain('-$0.00638');
    expect(within(root).getByRole('list', { name: 'Arms' }).textContent).toContain('concise');
  });

  it('lists each point in the table', async () => {
    const { root } = await shown('#/experiments/draft-concise/history?phase=2');
    await within(root).findByRole('table');
    const rows = tableRows(root);
    expect(rows).toHaveLength(8);
    expect(rows.every((r) => r[1] === 'concise')).toBe(true);
    expect(rows[0][0]).toBe(hourText('2026-11-13T09:00:00Z'));
    expect(rows[0][0]).toMatch(/^[A-Z][a-z]{2} \d{1,2} \d{2}:\d{2}$/);
    expect(rows[7][0]).toBe(hourText('2026-11-13T16:00:00Z'));
    expect(rows[7][2]).toBe('-$0.00385');
    expect(rows[7][3]).toBe('[-$0.00390, -$0.00380]');
  });

  it('writes every number of the table with the same decimals', async () => {
    const { root } = await shown('#/experiments/draft-concise/history?phase=3');
    await within(root).findByRole('table');
    // The largest, 0.0049, has three significant digits at five decimals, so every number has five.
    expect(tableRows(root).map((r) => r.slice(2))).toEqual([
      ['-$0.00210', '[-$0.00490, +$0.00070]'],
      ['-$0.00240', '[-$0.00380, -$0.00100]'],
    ]);
  });

  it('writes the axis with three significant digits and its hours without seconds', async () => {
    const point = { hour: PHASES[1].start, computed_at: PHASES[1].start, phase: 2, metric: 'cost_per_call',
      arms: [{ variant: 'default', n: 40 }, { variant: 'concise', n: 40 }],
      comparisons: [{ variant: 'concise', change: -0.003405, low: -0.005048, high: -0.001762, verdict: 'better', alpha: 0.05 }] } satisfies S['ReportPoint'];
    const history: FixtureRoute = { method: 'GET', path: '/admin/v1/experiments/draft-concise/history',
      reply: () => ({ body: { points: [point] } satisfies S['ReportHistory'] }) };
    const { root } = await shown('#/experiments/draft-concise/history?phase=2', DETAIL, history);
    const labels = [...(await within(root).findByRole('img')).querySelectorAll('text')].map((t) => t.textContent);
    // s = 0.005048 * 1.1 = 0.0055528.
    expect(labels).toEqual(['+$0.00555', '0', '-$0.00555', timeOfDay(PHASES[1].start).slice(0, 5), dateShort(PHASES[1].start)]);
    expect(tableRows(root)[0].slice(2)).toEqual(['-$0.00341', '[-$0.00505, -$0.00176]']);
  });

  it('draws the chart at the width it gets, so a phone keeps its text size', async () => {
    let width = 912;
    sized(() => width);
    try {
      const ticks = (chart: HTMLElement) => chart.querySelectorAll('.exh-tick').length;
      const wide = await within((await shown('#/experiments/draft-concise/history?phase=2')).root).findByRole('img');
      expect(wide.getAttribute('viewBox')).toBe('0 0 912 314');
      expect(wide.getAttribute('width')).toBe('912');
      expect(ticks(wide)).toBe(8);

      cleanup();
      width = 326;
      const phone = await within((await shown('#/experiments/draft-concise/history?phase=2')).root).findByRole('img');
      // One unit of the drawing is one pixel on the phone too, not a 640-wide drawing shrunk to half.
      expect(phone.getAttribute('viewBox')).toBe('0 0 326 200');
      expect(phone.getAttribute('width')).toBe('326');
      // Fewer hours on the x axis, so their labels do not run into each other.
      expect(ticks(phone)).toBe(2);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('leaves out the filled dots where the hours run together', async () => {
    // Sixty hours, the first with no interval.
    const at = (h: number) => new Date(Date.parse(PHASES[1].start) + h * 3600_000).toISOString();
    const points = Array.from({ length: 60 }, (_, h) => ({
      hour: at(h), computed_at: at(h), phase: 2, metric: 'cost_per_call',
      arms: [{ variant: 'default', n: 10 + h }, { variant: 'concise', n: 10 + h }],
      comparisons: [h ? { variant: 'concise', change: -1, low: -2, high: 0, verdict: 'undecided', alpha: 0.05 }
        : { variant: 'concise', change: -1, verdict: 'undecided', alpha: 0.05 }],
    }) satisfies S['ReportPoint']);
    const history: FixtureRoute = { method: 'GET', path: '/admin/v1/experiments/draft-concise/history',
      reply: () => ({ body: { points } satisfies S['ReportHistory'] }) };
    let width = 912;
    sized(() => width);
    try {
      const dots = async () => [...(await within((await shown('#/experiments/draft-concise/history?phase=2', DETAIL, history)).root)
        .findByRole('img')).querySelectorAll('circle')].map((c) => c.getAttribute('class'));
      // About 14px apart: a dot per hour.
      expect(await dots()).toHaveLength(60);
      cleanup();
      // About 4px apart: the line alone, and the open dot of the hour with no interval.
      width = 326;
      expect(await dots()).toEqual(['exh-dot exh-open']);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('formats a duration metric by its name', async () => {
    const detail = { ...DETAIL, name: 'reply-thinking', phases: [PHASES[0]], events: [],
      spec: { ...SPEC, primary: { metric: 'latency_ms' }, state: 'running', ended_at: undefined } } satisfies S['ExperimentDetail'];
    const { root } = await shown('#/experiments/reply-thinking/history', detail);
    await within(root).findByRole('table');
    const rows = tableRows(root);
    expect(rows).toHaveLength(10);
    expect(rows[9].slice(1)).toEqual(['low-thinking', '-150 ms', '[-300 ms, +10 ms]']);
  });

  it('writes a value that rounds to zero with no sign', async () => {
    const point = { hour: PHASES[1].start, computed_at: PHASES[1].start, phase: 2, metric: 'latency_ms',
      arms: [{ variant: 'default', n: 10 }, { variant: 'concise', n: 10 }],
      comparisons: [{ variant: 'concise', change: -150, low: -300, high: -0.3, verdict: 'undecided', alpha: 0.05 }] } satisfies S['ReportPoint'];
    const history: FixtureRoute = { method: 'GET', path: '/admin/v1/experiments/draft-concise/history',
      reply: () => ({ body: { points: [point] } satisfies S['ReportHistory'] }) };
    const detail = { ...DETAIL, spec: { ...SPEC, primary: { metric: 'latency_ms' } } } satisfies S['ExperimentDetail'];
    const { root } = await shown('#/experiments/draft-concise/history?phase=2', detail, history);
    await within(root).findByRole('table');
    expect(tableRows(root)[0].slice(2)).toEqual(['-150 ms', '[-300 ms, 0 ms]']);
  });

  it('says when a phase has no comparison against the control', async () => {
    const point = { hour: PHASES[1].start, computed_at: PHASES[1].start, phase: 2, metric: 'cost_per_call',
      arms: [{ variant: 'concise', n: 10 }], comparisons: [] } satisfies S['ReportPoint'];
    const history: FixtureRoute = { method: 'GET', path: '/admin/v1/experiments/draft-concise/history',
      reply: () => ({ body: { points: [point] } satisfies S['ReportHistory'] }) };
    const { root } = await shown('#/experiments/draft-concise/history?phase=2', DETAIL, history);
    expect(await within(root).findByText('No comparison against default in this phase.')).toBeTruthy();
    expect(within(root).queryByRole('img')).toBeNull();
    expect(within(root).queryByRole('table')).toBeNull();
  });

  it('breaks the band where an hour has no interval', async () => {
    const { root } = await shown('#/experiments/draft-concise/history?phase=1');
    const chart = await within(root).findByRole('img');
    const rows = tableRows(root);
    expect(rows).toHaveLength(6);
    expect(rows[0][3]).toBe('no interval');
    expect(rows[1][3]).toBe('[-$0.00600, -$0.00160]');
    const band = chart.querySelectorAll('[data-arm="concise"] polygon');
    expect(band).toHaveLength(1);
    // The band runs over the five hours after the first: five points along its low side, five along its high side.
    expect(band[0].getAttribute('points')!.trim().split(/\s+/)).toHaveLength(10);
  });

  it('draws a band per run of hours with an interval, never across an hour without one', async () => {
    const at = (h: number) => `2026-11-13T${String(9 + h).padStart(2, '0')}:00:00Z`;
    const cmp = (change: number, low?: number, high?: number) =>
      ({ variant: 'concise', change, low, high, verdict: 'undecided', alpha: 0.05 }) satisfies S['Comparison'];
    const point = (h: number, c: S['Comparison']) => ({ hour: at(h), computed_at: at(h), phase: 2, metric: 'cost_per_call',
      arms: [{ variant: 'default', n: 10 }, { variant: 'concise', n: 10 }], comparisons: [c] }) satisfies S['ReportPoint'];
    const points = [point(0, cmp(-1, -2, 0)), point(1, cmp(-1, -2, 0)), point(2, cmp(-1)), point(3, cmp(-1, -2, 0)),
      point(4, cmp(-1)), point(5, cmp(-1, -2, 0)), point(6, cmp(-1, -2, 0))];
    const history: FixtureRoute = { method: 'GET', path: '/admin/v1/experiments/draft-concise/history',
      reply: () => ({ body: { points } satisfies S['ReportHistory'] }) };
    const { root } = await shown('#/experiments/draft-concise/history?phase=2', DETAIL, history);
    const chart = await within(root).findByRole('img');
    const bands = [...chart.querySelectorAll('[data-arm="concise"] polygon')].map((p) => p.getAttribute('points')!.trim().split(/\s+/).length);
    expect(bands).toEqual([4, 4, 4]); // hours 0-1, hour 3 alone, hours 5-6
    expect(tableRows(root).map((r) => r[3] === 'no interval')).toEqual([false, false, true, false, true, false, false]);
  });

  it('says when there are no points', async () => {
    const history: FixtureRoute = { method: 'GET', path: '/admin/v1/experiments/draft-concise/history', reply: () => ({ body: { points: [] } }) };
    const { root } = await shown('#/experiments/draft-concise/history?phase=2', DETAIL, history);
    expect(await within(root).findByText('No hourly reports for this phase yet.')).toBeTruthy();
    expect(within(root).queryByRole('img')).toBeNull();
    expect(within(root).queryByRole('table')).toBeNull();
  });

  it('names the interval kind', async () => {
    const { root } = await shown('#/experiments/draft-concise/history?phase=2');
    expect(await within(root).findByText('Sequential intervals: valid however often you look.')).toBeTruthy();
    expect(within(root).queryByText('Fixed interval: read it once, at the planned size.')).toBeNull();
  });

  it('takes the control as default and the mode as sequential when the spec leaves them out', async () => {
    const bare = { ...DETAIL, spec: { ...SPEC, control: undefined, mode: undefined } } satisfies S['ExperimentDetail'];
    const { root } = await shown('#/experiments/draft-concise/history?phase=2', bare);
    expect(await within(root).findByRole('img', { name: 'cost_per_call change against default by hour, phase 2' })).toBeTruthy();
    expect(within(root).getByText('Sequential intervals: valid however often you look.')).toBeTruthy();
  });

  it('names a fixed interval', async () => {
    const fixed = { ...DETAIL, spec: { ...SPEC, mode: 'fixed' } } satisfies S['ExperimentDetail'];
    const { root } = await shown('#/experiments/draft-concise/history?phase=2', fixed);
    expect(await within(root).findByText('Fixed interval: read it once, at the planned size.')).toBeTruthy();
    expect(within(root).queryByText('Sequential intervals: valid however often you look.')).toBeNull();
  });

  it('lists the timeline in time order', async () => {
    const { root } = await shown('#/experiments/draft-concise/history?phase=3');
    await within(root).findByText(/^Alert ab\.guardrail/);
    const timeline = within(root).getByRole('list', { name: 'Timeline' });
    const items = within(timeline).getAllByRole('listitem').map((li) => li.querySelector('.exh-what')?.textContent);
    expect(items).toEqual([
      'Started: default 90 / concise 10',
      'Phase 2 started: default 50 / concise 50',
      'Phase 3 started: concise model ab-small to ab-flaky',
      'Alert ab.guardrail: not sent to ops (channel ops does not exist)',
      'concise drained to 0 by bobr (guardrail error_rate)',
      'Stopped: guardrail error_rate',
      'Concluded: shipped default',
    ]);
    // Each entry has its date and time.
    const first = within(timeline).getAllByRole('listitem')[0];
    expect(first.querySelector('time')?.textContent).toBe(`${dateShort(PHASES[0].start)}, ${timeOfDay(PHASES[0].start)}`);
  });

  it('says the arms\' settings changed when the phase data does not say how', async () => {
    const bare = { ...DETAIL, phases: PHASES.map((p) => ({ ...p, variants: p.variants.map(({ name, weight }) => ({ name, weight })) })) };
    const { root } = await shown('#/experiments/draft-concise/history?phase=3', bare);
    expect(await within(root).findByText("Phase 3 started: the arms' settings changed")).toBeTruthy();
  });

  it('words each kind of event', async () => {
    const events = [
      { at: '2026-11-10T10:00:00Z', type: 'model', phase: 1, kind: 'model', name: 'ab-small', detail: 'arm=concise' },
      { at: '2026-11-10T11:00:00Z', type: 'family', phase: 1, kind: 'family', name: 'ab-fast', detail: 'arm=concise from=ab-small to=ab-small-2' },
      { at: '2026-11-10T12:00:00Z', type: 'label', phase: 1, kind: 'prompt_labels', name: 'demo/summary', detail: 'arm=concise label=live from=3 to=4' },
      { at: '2026-11-10T13:00:00Z', type: 'drain', phase: 1, kind: 'operation', name: 'demo.summarize', detail: 'arm=concise' },
      { at: '2026-11-10T14:00:00Z', type: 'not_in_force', phase: 1, kind: 'experiment', name: 'other-test' },
    ] satisfies S['PhaseEvent'][];
    const { root } = await shown('#/experiments/draft-concise/history?phase=1', { ...DETAIL, events });
    expect(await within(root).findByText('Model ab-small changed for concise')).toBeTruthy();
    expect(within(root).getByText('Family ab-fast moved concise to ab-small-2')).toBeTruthy();
    expect(within(root).getByText('Prompt demo/summary label live moved to version 4')).toBeTruthy();
    expect(within(root).getByText('concise drained to 0')).toBeTruthy();
    expect(within(root).getByText('Not in force: other-test runs on this operation')).toBeTruthy();
  });

  it('shows the shown phase\'s alerts with their delivery state', async () => {
    const { root } = await shown('#/experiments/draft-concise/history?phase=3');
    expect(await within(root).findByText('Alert ab.guardrail: not sent to ops (channel ops does not exist)')).toBeTruthy();
  });

  it('words a sent alert and one with no channel', async () => {
    const alerts = [
      { type: 'ab.srm', at: '2026-11-13T10:00:00Z', channels: [{ channel: 'ops', sent: true }, { channel: 'pager', sent: false }] },
      { type: 'ab.decided', at: '2026-11-13T15:00:00Z', channels: [] },
    ] satisfies S['ReportAlert'][];
    const withAlerts: FixtureRoute = { method: 'GET', path: '/admin/v1/experiments/draft-concise/report', reply: () => ({ body: report(2, alerts) }) };
    renderWithApp({ routes: [withAlerts, ...routes()], hash: '#/experiments/draft-concise/history?phase=2' });
    const root = await screen.findByTestId('exh');
    expect(await within(root).findByText('Alert ab.srm: sent to ops')).toBeTruthy();
    expect(within(root).getByText('Alert ab.srm: not sent to pager')).toBeTruthy();
    expect(within(root).getByText('Alert ab.decided: recorded, no channel set')).toBeTruthy();
  });

  it('marks the shown phase', async () => {
    const { root } = await shown('#/experiments/draft-concise/history?phase=2');
    const entry = (text: string) => within(root).getByText(text).closest('li')!;
    await within(root).findByText('Phase 2 started: default 50 / concise 50');
    expect(entry('Phase 2 started: default 50 / concise 50').getAttribute('aria-current')).toBe('true');
    expect(entry('Phase 2 started: default 50 / concise 50').classList.contains('exh-on')).toBe(true);
    expect(entry('Started: default 90 / concise 10').hasAttribute('aria-current')).toBe(false);
    expect(entry('Phase 3 started: concise model ab-small to ab-flaky').hasAttribute('aria-current')).toBe(false);
    expect(entry('concise drained to 0 by bobr (guardrail error_rate)').hasAttribute('aria-current')).toBe(false);
    expect(entry('Stopped: guardrail error_rate').hasAttribute('aria-current')).toBe(false);
    expect(entry('Concluded: shipped default').hasAttribute('aria-current')).toBe(false);
  });

  it('marks the last phase\'s drain, stop and conclude, written after the experiment\'s end', async () => {
    // The default view, the current phase: the newest.
    const { root } = await shown('#/experiments/draft-concise/history');
    await within(root).findByText(/^Alert ab\.guardrail/);
    const entry = (text: string) => within(root).getByText(text).closest('li')!;
    for (const text of [
      'Phase 3 started: concise model ab-small to ab-flaky',
      'Alert ab.guardrail: not sent to ops (channel ops does not exist)',
      'concise drained to 0 by bobr (guardrail error_rate)',
      'Stopped: guardrail error_rate',
      'Concluded: shipped default',
    ]) {
      expect(entry(text).getAttribute('aria-current'), text).toBe('true');
      expect(entry(text).classList.contains('exh-on'), text).toBe(true);
    }
    expect(entry('Phase 2 started: default 50 / concise 50').hasAttribute('aria-current')).toBe(false);
  });

  it('marks an event in the phase the server gives it, not by its time', async () => {
    // A manual drain that starts phase 3 sits on the boundary between phases 2 and 3; the server puts it in 3.
    const events = [{ at: PHASES[2].start, type: 'drain', phase: 3, change_id: 13, kind: 'operation', name: 'demo.summarize',
      detail: 'arm=concise' }] satisfies S['PhaseEvent'][];
    const { root } = await shown('#/experiments/draft-concise/history?phase=2', { ...DETAIL, events });
    const drain = (await within(root).findByText('concise drained to 0')).closest('li')!;
    expect(drain.hasAttribute('aria-current')).toBe(false);
    expect(drain.classList.contains('exh-off')).toBe(true);
  });

  it('shows an event type it does not know', async () => {
    const events = [{ at: '2026-11-14T09:00:00Z', type: 'something_new', phase: 2, kind: 'operation', name: 'demo.summarize',
      detail: 'arm=concise' }] as unknown as S['PhaseEvent'][];
    const { root } = await shown('#/experiments/draft-concise/history?phase=2', { ...DETAIL, events });
    const entry = await within(root).findByText(/something_new/);
    expect(entry.textContent).toContain('demo.summarize');
    expect(entry.textContent).toContain('arm=concise');
  });

  it('says when the experiment has no primary metric, and reads no history', async () => {
    const none = { ...DETAIL, spec: { ...SPEC, primary: { metric: '' } } } satisfies S['ExperimentDetail'];
    const { calls, root } = await shown('#/experiments/draft-concise/history', none);
    expect(await within(root).findByText('This experiment has no primary metric.')).toBeTruthy();
    expect(within(root).getByText('Started: default 90 / concise 10')).toBeTruthy();
    expect(historyCalls(calls)).toHaveLength(0);
  });

  it('shows a draft as not started', async () => {
    const draft = { ...DETAIL, phases: [], events: [],
      spec: { ...SPEC, state: 'draft', started_at: undefined, ended_at: undefined, end_reason: undefined, shipped: undefined } } satisfies S['ExperimentDetail'];
    // The page answers a draft itself, with no tabs, so the history tab is never mounted.
    const { calls } = renderWithApp({ routes: routes(draft), hash: '#/experiments/draft-concise/history' });
    expect(await screen.findByText('Not started yet')).toBeTruthy();
    expect(screen.queryByTestId('exh')).toBeNull();
    expect(historyCalls(calls)).toHaveLength(0);
    expect(calls.some((c) => c.path === '/admin/v1/experiments/draft-concise/report')).toBe(false);
  });
});
