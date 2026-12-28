// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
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

const historyCalls = (calls: ApiRequest[]) => calls.filter((c) => c.path === '/admin/v1/experiments/draft-concise/history');

async function shown(hash: string, detail?: S['ExperimentDetail'], history?: FixtureRoute) {
  const out = renderWithApp({ routes: routes(detail, history), hash });
  const root = await screen.findByTestId('exh');
  return { ...out, root };
}

// The by-hour table's body rows, each as its cells' text: the hour, which is the row's name, then each value
// without the column name a phone row shows before it.
function tableRows(root: HTMLElement): string[][] {
  const table = within(root).getByRole('table');
  return [...table.querySelectorAll('tbody tr')].map((r) => [...r.querySelectorAll('th, td')].map((c) => (c.querySelector('.dtbl-v') ?? c).textContent ?? ''));
}

// series are the chart's lines by their key, and runs how many unbroken stretches a line has and how many points.
const lineOf = (chart: HTMLElement, key: string) => chart.querySelector(`path[data-series="${key}"]`)!.getAttribute('d') ?? '';
const runsOf = (d: string) => ({ runs: (d.match(/M/g) ?? []).length, points: (d.match(/[ML]/g) ?? []).length });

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

  it("draws the change as the kit's line chart in a chart card: a line per treatment arm, the ends of its interval dashed beside it", async () => {
    const { root } = await shown('#/experiments/draft-concise/history?phase=2');
    const chart = await within(root).findByRole('img', { name: 'cost_per_call change against default by hour, phase 2' });
    expect(chart.closest('.ch-plot')).not.toBeNull();
    const card = chart.closest('section.cc') as HTMLElement;
    expect(within(card).getByRole('heading', { name: 'Primary metric cost_per_call' })).toBeTruthy();
    expect(within(card).getByText('Phase 2')).toBeTruthy();
    // The control has no line; the treatment has its change and the two ends of its interval.
    expect([...chart.querySelectorAll('path[data-series]')].map((p) => p.getAttribute('data-series')).sort()).toEqual(['concise', 'concise high', 'concise low']);
    // Eight hours, each with a change and an interval: every line runs unbroken through them.
    for (const key of ['concise', 'concise low', 'concise high']) expect(runsOf(lineOf(chart, key))).toEqual({ runs: 1, points: 8 });
    expect(chart.querySelector('.ch-zero')).not.toBeNull();
    const legend = within(card).getByRole('list', { name: 'Legend' });
    expect(within(legend).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['concise', 'Low end of the interval', 'High end of the interval']);
    // Nothing of the hand-drawn chart is left, and the table under it is the chart's table: no hidden second one.
    expect(root.querySelector('.exh-chart, .exh-legend, polygon')).toBeNull();
    expect(root.querySelector('.ch-sr table')).toBeNull();
    expect(within(root).getAllByRole('table')).toHaveLength(1);
  });

  it("lists the hours in the kit's table, in a card of its own under the chart", async () => {
    const { root } = await shown('#/experiments/draft-concise/history?phase=2');
    const table = await within(root).findByRole('table', { name: 'cost_per_call by hour, phase 2' });
    expect(table.classList.contains('dtbl')).toBe(true);
    expect(within(table.closest('.card') as HTMLElement).getByRole('heading', { name: 'By hour' })).toBeTruthy();
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Hour', 'Arm', 'Change', 'Interval']);
    expect(root.querySelector('.exh-table')).toBeNull();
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
    expect(rows[7][2]).toBe('\u2212$0.00385');
    expect(rows[7][3]).toBe('\u2212$0.00390 to \u2212$0.00380');
  });

  it('writes every number of the table with the same decimals', async () => {
    const { root } = await shown('#/experiments/draft-concise/history?phase=3');
    await within(root).findByRole('table');
    // The largest, 0.0049, has three significant digits at five decimals, so every number has five.
    expect(tableRows(root).map((r) => r.slice(2))).toEqual([
      ['\u2212$0.00210', '\u2212$0.00490 to +$0.00070'],
      ['\u2212$0.00240', '\u2212$0.00380 to \u2212$0.00100'],
    ]);
  });

  it('writes the axis in the unit of the metric with its sign, zero as 0, and its hours without seconds', async () => {
    const point = { hour: PHASES[1].start, computed_at: PHASES[1].start, phase: 2, metric: 'cost_per_call',
      arms: [{ variant: 'default', n: 40 }, { variant: 'concise', n: 40 }],
      comparisons: [{ variant: 'concise', change: -0.003405, low: -0.005048, high: -0.001762, verdict: 'better', alpha: 0.05 }] } satisfies S['ReportPoint'];
    const history: FixtureRoute = { method: 'GET', path: '/admin/v1/experiments/draft-concise/history',
      reply: () => ({ body: { points: [point] } satisfies S['ReportHistory'] }) };
    const { root } = await shown('#/experiments/draft-concise/history?phase=2', DETAIL, history);
    const chart = await within(root).findByRole('img');
    const y = [...chart.querySelectorAll('text:not(.ch-x)')].map((t) => t.textContent ?? '');
    expect(y).toContain('0');
    // Every other gridline is a cost with the sign of a change and the decimals the table has, the minus a minus sign.
    expect(y.filter((t) => t !== '0').length).toBeGreaterThan(0);
    for (const t of y.filter((v) => v !== '0')) expect(t).toMatch(/^[+\u2212]\$0\.\d{5}$/);
    // One hour of one day: the axis names the hour alone.
    expect([...chart.querySelectorAll('text.ch-x')].map((t) => t.textContent)).toEqual([timeOfDay(PHASES[1].start).slice(0, 5)]);
    expect(tableRows(root)[0].slice(2)).toEqual(['\u2212$0.00341', '\u2212$0.00505 to \u2212$0.00176']);
  });

  it('formats a duration metric by its name', async () => {
    const detail = { ...DETAIL, name: 'reply-thinking', phases: [PHASES[0]], events: [],
      spec: { ...SPEC, primary: { metric: 'latency_ms' }, state: 'running', ended_at: undefined } } satisfies S['ExperimentDetail'];
    const { root } = await shown('#/experiments/reply-thinking/history', detail);
    await within(root).findByRole('table');
    const rows = tableRows(root);
    expect(rows).toHaveLength(10);
    expect(rows[9].slice(1)).toEqual(['low-thinking', '\u2212150\u00a0ms', '\u2212300\u00a0ms to +10\u00a0ms']);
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
    expect(tableRows(root)[0].slice(2)).toEqual(['\u2212150\u00a0ms', '\u2212300\u00a0ms to 0\u00a0ms']);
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

  it("breaks the interval's lines where an hour has no interval", async () => {
    const { root } = await shown('#/experiments/draft-concise/history?phase=1');
    const chart = await within(root).findByRole('img');
    const rows = tableRows(root);
    expect(rows).toHaveLength(6);
    expect(rows[0][3]).toBe('no interval');
    expect(rows[1][3]).toBe('\u2212$0.00600 to \u2212$0.00160');
    // The change runs through all six hours; the interval's ends run over the five after the first.
    expect(runsOf(lineOf(chart, 'concise'))).toEqual({ runs: 1, points: 6 });
    expect(runsOf(lineOf(chart, 'concise low'))).toEqual({ runs: 1, points: 5 });
    expect(runsOf(lineOf(chart, 'concise high'))).toEqual({ runs: 1, points: 5 });
  });

  it('draws the interval per run of hours that have one, never across an hour without one', async () => {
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
    // Hours 0-1 and 5-6 are stretches of line; hour 3, alone between two hours with no interval, is a dot.
    for (const end of ['concise low', 'concise high']) {
      expect((lineOf(chart, end).match(/M/g) ?? []).length).toBe(3);
      expect(chart.querySelectorAll(`circle[data-dot="${end}"]`)).toHaveLength(1);
    }
    expect(runsOf(lineOf(chart, 'concise'))).toEqual({ runs: 1, points: 7 });
    expect(tableRows(root).map((r) => r[3] === 'no interval')).toEqual([false, false, true, false, true, false, false]);
  });

  it('keeps time on the x axis: an hour the server skipped is a gap in the line, not two hours side by side', async () => {
    const at = (h: number) => `2026-11-13T${String(9 + h).padStart(2, '0')}:00:00Z`;
    const point = (h: number) => ({ hour: at(h), computed_at: at(h), phase: 2, metric: 'cost_per_call',
      arms: [{ variant: 'default', n: 10 }, { variant: 'concise', n: 10 }],
      comparisons: [{ variant: 'concise', change: -1, low: -2, high: 0, verdict: 'undecided', alpha: 0.05 }] }) satisfies S['ReportPoint'];
    const history: FixtureRoute = { method: 'GET', path: '/admin/v1/experiments/draft-concise/history',
      reply: () => ({ body: { points: [point(0), point(1), point(3), point(4)] } satisfies S['ReportHistory'] }) };
    const { root } = await shown('#/experiments/draft-concise/history?phase=2', DETAIL, history);
    const chart = await within(root).findByRole('img');
    expect(runsOf(lineOf(chart, 'concise'))).toEqual({ runs: 2, points: 4 });
    // The table lists the hours that have a report, no row for the one without.
    expect(tableRows(root)).toHaveLength(4);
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
