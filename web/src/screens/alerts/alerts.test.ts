// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import {
  type AlertSpec, type AlertState, type AlertStatus, buckets, chartQuery, formatValue, lastChange, lastHourOpen, ruleText, seriesFrom, sortAlerts,
  stateOf, valueText, windowWords, worstState,
} from './alerts';

const spec = (over: Partial<AlertSpec>): AlertSpec => ({ measure: 'error_rate', window: '5m', condition: { op: '>', value: 0.2 }, ...over });
const st = (state: AlertState['state'], over: Partial<AlertState> = {}): AlertState => ({
  project: 'demo', alert: 'a', series: '', state, since: '2026-11-25T11:00:00Z', value: 0.1, calls: 40, ...over,
});
const status = (over: Partial<AlertStatus>): AlertStatus => ({ name: 'a', version: 1, spec: spec({}), states: [], ...over });
const NOW = new Date('2026-11-25T12:00:00Z');

describe('ruleText', () => {
  it('says the rule in words', () => {
    expect(ruleText(spec({}))).toBe('error rate above 20% over 5 minutes');
    expect(ruleText(spec({ measure: 'calls', window: '1h', condition: { op: '<', value: 1 } }))).toBe('calls below 1 over 1 hour');
    expect(ruleText(spec({ measure: 'cost_usd', window: '1h', compare: 'previous', condition: { op: '>', value: 50 } })))
      .toBe('cost change above 50% against the previous 1 hour');
  });

  it('reads every op, unit and window', () => {
    expect(ruleText(spec({ measure: 'latency_p95_ms', window: '30s', condition: { op: '>=', value: 2500 } })))
      .toBe('latency p95 at or above 2.5 s over 30 seconds');
    expect(ruleText(spec({ measure: 'fallback_share', window: '24h', condition: { op: '<=', value: 0.05 } })))
      .toBe('fallback share at or below 5.0% over 24 hours');
    expect(ruleText(spec({ measure: 'price_drift', window: '1m', condition: { op: '>', value: 0.1 } })))
      .toBe('price drift above 10% over 1 minute');
    expect(ruleText(spec({ measure: 'cost_usd', window: '2h', condition: { op: '>', value: 40 } }))).toBe('cost above $40.00 over 2 hours');
    expect(ruleText(spec({ measure: 'calls', window: '10m', condition: { op: '!=' as never, value: 0 } }))).toBe('calls != 0 over 10 minutes');
  });

  it('reads a compare against last week', () => {
    expect(ruleText(spec({ measure: 'calls', window: '1h', compare: 'week', condition: { op: '<', value: -30 } })))
      .toBe('calls change below -30% against the same 1 hour last week');
  });

  it('keeps a window it cannot read as written', () => {
    expect(windowWords('1h30m')).toBe('1h30m');
    expect(windowWords('90m')).toBe('90 minutes');
  });
});

describe('worstState', () => {
  it('is firing over pending over ok, and none without states', () => {
    expect(worstState([st('ok'), st('firing'), st('pending')])).toBe('firing');
    expect(worstState([st('ok'), st('pending')])).toBe('pending');
    expect(worstState([st('ok')])).toBe('ok');
    expect(worstState([])).toBe('none');
  });
});

describe('stateOf', () => {
  it('reads off, not evaluated, bad filter and no data before the series', () => {
    const firing = [st('firing')];
    expect(stateOf(status({ spec: spec({ disabled: true }), states: firing }), NOW)).toMatchObject({ text: 'Off', tone: 'none' });
    expect(stateOf(status({ over_limit: true, states: firing }), NOW)).toMatchObject({ text: 'Not evaluated', tone: 'none' });
    expect(stateOf(status({ where_error: 'unknown key', states: firing }), NOW)).toMatchObject({ text: 'Bad filter', tone: 'warn' });
    expect(stateOf(status({}), NOW)).toMatchObject({ text: 'No data', tone: 'none' });
    expect(stateOf(status({ states: [st('ok'), st('firing')] }), NOW)).toMatchObject({ text: 'Firing', tone: 'fail' });
    expect(stateOf(status({ states: [st('pending')] }), NOW)).toMatchObject({ text: 'Pending', tone: 'warn' });
    expect(stateOf(status({ states: [st('ok')] }), NOW)).toMatchObject({ text: 'OK', tone: 'ok' });
  });

  it('is muted only while muted_until is ahead', () => {
    expect(stateOf(status({ spec: spec({ muted_until: '2026-11-25T13:00:00Z' }) }), NOW).muted).toBe(true);
    expect(stateOf(status({ spec: spec({ muted_until: '2026-11-25T11:00:00Z' }) }), NOW).muted).toBe(false);
    expect(stateOf(status({ spec: spec({ muted_until: null }) }), NOW).muted).toBe(false);
  });
});

describe('formatValue', () => {
  it('writes a value in its measure unit', () => {
    expect(formatValue(0.62, 'error_rate')).toBe('62%');
    expect(formatValue(0.031, 'cache_share')).toBe('3.1%');
    expect(formatValue(12.5, 'cost_usd')).toBe('$12.50');
    expect(formatValue(1840, 'latency_p95_ms')).toBe('1.8 s');
    expect(formatValue(1204, 'calls')).toBe('1,204');
  });
});

describe('valueText', () => {
  it('writes a percent change with at most one decimal, as the server sends it unrounded', () => {
    const compare = spec({ measure: 'cost_usd', compare: 'previous', condition: { op: '>', value: 50 } });
    expect(valueText(89.19934640522876, compare)).toBe('89.2%');
    expect(valueText(-12.04, compare)).toBe('-12%');
    expect(valueText(50, compare)).toBe('50%');
    expect(ruleText(spec({ measure: 'cost_usd', window: '1h', compare: 'previous', condition: { op: '>', value: 33.333333 } })))
      .toBe('cost change above 33.3% against the previous 1 hour');
  });
});

describe('sortAlerts', () => {
  it('puts firing first, then pending, ok and the rest, muted after unmuted, by name within', () => {
    const muted = spec({ muted_until: '2026-11-25T13:00:00Z' });
    const order = sortAlerts([
      status({ name: 'a-ok', states: [st('ok')] }),
      status({ name: 'b-off', spec: spec({ disabled: true }), states: [st('firing')] }),
      status({ name: 'c-muted', spec: muted, states: [st('firing')] }),
      status({ name: 'd-pending', states: [st('pending')] }),
      status({ name: 'e-none' }),
      status({ name: 'f-firing', states: [st('ok'), st('firing')] }),
      status({ name: 'a-bad', where_error: 'unknown key' }),
      status({ name: 'a-firing', states: [st('firing')] }),
    ], NOW).map((a) => a.name);
    expect(order).toEqual(['a-firing', 'f-firing', 'c-muted', 'a-bad', 'd-pending', 'a-ok', 'b-off', 'e-none']);
  });
});

describe('lastChange', () => {
  it('is the newest since', () => {
    expect(lastChange([st('ok', { since: '2026-11-25T10:00:00Z' }), st('firing', { since: '2026-11-25T11:30:00Z' })])).toBe('2026-11-25T11:30:00Z');
    expect(lastChange([])).toBeUndefined();
  });
});

describe('the chart', () => {
  it('asks for the last 24 hours by hour, in calls grain for a calls measure', () => {
    const q = chartQuery(spec({ where: 'operation:support.reply', by: 'vendor' }), NOW);
    expect(q).toEqual({
      measures: ['error_rate'], where: 'operation:support.reply', by: ['vendor'], since: '2026-11-24T12:00:00Z', until: '2026-11-25T12:00:00Z',
      interval: 'hour', grain: 'calls',
    });
    const plain = chartQuery(spec({ measure: 'cost_usd' }), NOW);
    expect(plain.by).toEqual([]);
    expect(plain.grain).toBeUndefined();
  });

  it('starts on the hour, so only the current hour is cut short', () => {
    const q = chartQuery(spec({ measure: 'calls' }), new Date('2026-11-25T12:23:45.678Z'));
    expect([q.since, q.until]).toEqual(['2026-11-24T12:00:00Z', '2026-11-25T12:23:45Z']);
    const hours = buckets(q.since!, q.until!);
    expect([hours.length, hours[0], hours.at(-1)]).toEqual([25, '2026-11-24T12:00:00Z', '2026-11-25T12:00:00Z']);
    expect(lastHourOpen(hours, q.until!)).toBe(true);

    const whole = chartQuery(spec({ measure: 'calls' }), NOW);
    expect(lastHourOpen(buckets(whole.since!, whole.until!), whole.until!)).toBe(false);
  });

  it('reads one line per key, at most 8, with the rest and _other left out', () => {
    const hours = buckets('2026-11-25T09:00:00Z', '2026-11-25T12:00:00Z');
    expect(hours).toEqual(['2026-11-25T09:00:00Z', '2026-11-25T10:00:00Z', '2026-11-25T11:00:00Z']);
    const keys = ['k1', 'k2', 'k3', 'k4', 'k5', 'k6', 'k7', 'k8', 'k9', '_other'];
    const lines = seriesFrom({
      columns: [{ name: 'vendor', kind: 'key' }, { name: 'hour', kind: 'time' }, { name: 'error_rate', kind: 'measure' }],
      rows: [
        ...keys.map((k) => ({ keys: [k, '2026-11-25T10:00:00Z'], values: [0.5] })),
        { keys: ['k1', '2026-11-25T11:00:00Z'], values: [null] },
      ],
      totals: { keys: [], values: [] }, filters: [], source: 'raw', approximate: false,
    }, hours);
    expect(lines.map((l) => l.key)).toEqual(['k1', 'k2', 'k3', 'k4', 'k5', 'k6', 'k7', 'k8']);
    expect(lines[0].values).toEqual([null, 0.5, null]);
  });

  it('reads one line without by, an hour with no row 0 for a measure that adds up', () => {
    const hours = buckets('2026-11-25T10:30:00Z', '2026-11-25T12:00:00Z');
    const lines = seriesFrom({
      columns: [{ name: 'hour', kind: 'time' }, { name: 'calls', kind: 'measure', additive: true }],
      rows: [{ keys: ['2026-11-25T11:00:00Z'], values: [7] }],
      totals: { keys: [], values: [] }, filters: [], source: 'raw', approximate: false,
    }, hours);
    expect(lines).toEqual([{ key: '', values: [0, 7] }]);
  });
});
