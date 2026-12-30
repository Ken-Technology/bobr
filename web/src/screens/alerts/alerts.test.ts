// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { filterRows, readListText } from '../../ui/listTools';
import { statusOf } from '../../ui/status';
import {
  type AlertSpec, type AlertState, type AlertStatus, alertFields, alertText, buckets, chartQuery, countWords, firedRuns, firedWords, formatValue, inStatus, lastChange,
  lastHourOpen, measureTitle, minutesOf, minutesWords, scopeOf, scopeOne, seconds, sentence, seriesFrom, sortAlerts, stateKey, stateOf, stateTally, stateWord,
  STATUS_FILTERS, STATUS_SENTENCE, type StatusFilter, statusFilter, valueText, valueTone, windowWords, worstState,
} from './alerts';

const spec = (over: Partial<AlertSpec>): AlertSpec => ({ measure: 'error_rate', window: '5m', condition: { op: '>', value: 0.2 }, ...over });
const st = (state: AlertState['state'], over: Partial<AlertState> = {}): AlertState => ({
  project: 'demo', alert: 'a', series: '', state, since: '2026-11-25T11:00:00Z', value: 0.1, calls: 40, ...over,
});
const status = (over: Partial<AlertStatus>): AlertStatus => ({ name: 'a', version: 1, spec: spec({}), states: [], ...over });
const NOW = new Date('2026-11-25T12:00:00Z');

describe('sentence', () => {
  it('says the rule as a sentence', () => {
    expect(sentence(spec({ measure: 'cost_usd', window: '60m', condition: { op: '>', value: 5 } }))).toBe('Cost is over $5.00 in the last 60 minutes');
    expect(sentence(spec({}))).toBe('Error rate is over 20% in the last 5 minutes');
    // A window reads in the unit it is written in: hours as hours, minutes as minutes.
    expect(sentence(spec({ measure: 'calls', window: '1h', condition: { op: '<', value: 1 } }))).toBe('Calls are under 1 in the last 1 hour');
    expect(sentence(spec({ measure: 'cost_usd', window: '2h', condition: { op: '>', value: 5 } }))).toBe('Cost is over $5.00 in the last 2 hours');
    expect(sentence(spec({ measure: 'cost_usd', window: '120m', condition: { op: '>', value: 5 } }))).toBe('Cost is over $5.00 in the last 120 minutes');
  });

  it('reads every op, unit and window', () => {
    expect(sentence(spec({ measure: 'latency_p95_ms', window: '30s', condition: { op: '>=', value: 2500 } })))
      .toBe('Latency p95 is at or over 2.5\u00a0s in the last 0.5 minutes');
    expect(sentence(spec({ measure: 'fallback_share', window: '24h', condition: { op: '<=', value: 0.05 } })))
      .toBe('Fallback share is at or under 5.0% in the last 24 hours');
    expect(sentence(spec({ measure: 'price_drift', window: '1m', condition: { op: '>', value: 0.1 } })))
      .toBe('Price drift is over 10% in the last 1 minute');
    expect(sentence(spec({ measure: 'cost_usd', window: '2h', condition: { op: '>', value: 40 } }))).toBe('Cost is over $40.00 in the last 2 hours');
    // Hours that are not whole, and hours with minutes, read in minutes.
    expect(sentence(spec({ measure: 'cost_usd', window: '1h30m', condition: { op: '>', value: 40 } }))).toBe('Cost is over $40.00 in the last 90 minutes');
    expect(sentence(spec({ measure: 'cost_usd', window: '1.5h', condition: { op: '>', value: 40 } }))).toBe('Cost is over $40.00 in the last 90 minutes');
    // A comparison and a window it cannot read stay as written.
    expect(sentence(spec({ measure: 'calls', window: '10m', condition: { op: '!=' as never, value: 0 } }))).toBe('Calls are != 0 in the last 10 minutes');
    expect(sentence(spec({ window: 'soon' }))).toBe('Error rate is over 20% in the last soon');
  });

  it('says a change against the window before and against a week ago', () => {
    const cost = spec({ measure: 'cost_usd', window: '1h', condition: { op: '>', value: 50 } });
    expect(sentence({ ...cost, compare: 'previous' })).toBe('Cost change is over 50% against the hour before');
    expect(sentence({ ...cost, compare: 'week' })).toBe('Cost change is over 50% against the same hour a week ago');
    expect(sentence({ ...cost, window: '60m', compare: 'previous' })).toBe('Cost change is over 50% against the 60 minutes before');
    expect(sentence({ ...cost, window: '2h', compare: 'week' })).toBe('Cost change is over 50% against the same 2 hours a week ago');
    expect(sentence(spec({ measure: 'calls', window: '1h', compare: 'week', condition: { op: '<', value: -30 } })))
      .toBe('Calls change is under -30% against the same hour a week ago');
  });

  it('reads a window in minutes, and a Go duration in seconds', () => {
    expect([minutesOf('60m'), minutesOf('1h30m'), minutesOf('90s'), minutesOf('soon'), minutesOf(undefined)]).toEqual([60, 90, 1.5, undefined, undefined]);
    expect([minutesWords('1h'), minutesWords('1m'), minutesWords('soon')]).toEqual(['60 minutes', '1 minute', 'soon']);
    expect([seconds('90s'), seconds('1.5h'), seconds('0'), seconds('10 minutes')]).toEqual([90, 5400, 0, undefined]);
    expect([measureTitle('latency_p95_ms'), measureTitle('ttft_p95_ms')]).toEqual(['Latency p95', 'TTFT p95']);
  });
});

describe('windowWords', () => {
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
  it('reads off, not evaluated, bad filter and no data before the series, each with the status word of its mark', () => {
    const firing = [st('firing')];
    const read = (a: AlertStatus) => {
      const s = stateOf(a, NOW);
      return [s.text, s.status];
    };
    expect(read(status({ spec: spec({ disabled: true }), states: firing }))).toEqual(['Off', 'off']);
    expect(read(status({ over_limit: true, states: firing }))).toEqual(['Not evaluated', undefined]);
    // The kit's own word for a filter that does not parse (ui/status.ts): failing until a person fixes it.
    expect(read(status({ where_error: 'unknown key', states: firing }))).toEqual(['Bad filter', 'bad_filter']);
    expect(read(status({}))).toEqual(['No data', undefined]);
    expect(read(status({ states: [st('ok'), st('firing')] }))).toEqual(['Firing', 'firing']);
    expect(read(status({ states: [st('pending')] }))).toEqual(['Pending', 'pending']);
    expect(read(status({ states: [st('ok')] }))).toEqual(['OK', 'ok']);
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
    expect(formatValue(1840, 'latency_p95_ms')).toBe('1.8\u00a0s');
    expect(formatValue(1204, 'calls')).toBe('1,204');
  });
});

describe('valueText', () => {
  it('writes a percent change with at most one decimal, as the server sends it unrounded', () => {
    const compare = spec({ measure: 'cost_usd', compare: 'previous', condition: { op: '>', value: 50 } });
    expect(valueText(89.19934640522876, compare)).toBe('89.2%');
    expect(valueText(-12.04, compare)).toBe('-12%');
    expect(valueText(50, compare)).toBe('50%');
    expect(sentence(spec({ measure: 'cost_usd', window: '1h', compare: 'previous', condition: { op: '>', value: 33.333333 } })))
      .toBe('Cost change is over 33.3% against the hour before');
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
      measures: ['error_rate', 'calls'], where: 'operation:support.reply', by: ['vendor'], since: '2026-11-24T12:00:00Z', until: '2026-11-25T12:00:00Z',
      interval: 'hour', grain: 'calls', limit: 50,
    });
    const plain = chartQuery(spec({ measure: 'cost_usd' }), NOW);
    expect(plain.by).toEqual([]);
    expect(plain.grain).toBeUndefined();
  });

  it('asks as the rule is checked: the count its minimum reads beside the measure, and as many series', () => {
    // The server watches the top 50 series and decides nothing under the minimum of calls (internal/alerts).
    expect(chartQuery(spec({ measure: 'cost_usd', by: 'operation' }), NOW)).toMatchObject({ measures: ['cost_usd', 'calls'], limit: 50 });
    // The count is not asked twice, and a measure of traces or of steps is counted in its own rows.
    expect(chartQuery(spec({ measure: 'calls' }), NOW).measures).toEqual(['calls']);
    expect(chartQuery(spec({ measure: 'trace_error_rate' }), NOW).measures).toEqual(['trace_error_rate', 'traces']);
    expect(chartQuery(spec({ measure: 'tool_error_rate' }), NOW).measures).toEqual(['tool_error_rate', 'spans']);
    expect(chartQuery(spec({ measure: 'spans' }), NOW).measures).toEqual(['spans']);
  });

  it('words what the minimum counts: calls, or the traces or the spans of a measure of theirs', () => {
    expect([countWords('error_rate'), countWords('trace_error_rate'), countWords('tool_error_rate'), countWords('')]).toEqual(['calls', 'traces', 'spans', 'calls']);
    expect([countWords('calls', 1), countWords('trace_cost_usd', 1), countWords('spans', 1), countWords('spans', 2), countWords('calls', 0)])
      .toEqual(['call', 'trace', 'span', 'spans', 'calls']);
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
    // The measure is the count itself: each hour's calls are its value.
    expect(lines).toEqual([{ key: '', values: [0, 7], calls: [0, 7] }]);
  });

  it('reads as many lines as it is asked for, each with the calls of its hours when the answer counts them', () => {
    const hours = buckets('2026-11-25T09:00:00Z', '2026-11-25T12:00:00Z');
    const keys = Array.from({ length: 12 }, (_, i) => `k${i + 1}`);
    const res = {
      columns: [
        { name: 'vendor', kind: 'key' as const }, { name: 'hour', kind: 'time' as const },
        { name: 'error_rate', kind: 'measure' as const }, { name: 'calls', kind: 'measure' as const, additive: true },
      ],
      rows: [...keys, '_other'].map((k, i) => ({ keys: [k, '2026-11-25T10:00:00Z'], values: [0.5, i + 1] })),
      totals: { keys: [], values: [] }, filters: [], source: 'raw' as const, approximate: false,
    };
    // The chart draws 8; the preview reads the rule against every series the server watches.
    expect(seriesFrom(res, hours).map((l) => l.key)).toEqual(keys.slice(0, 8));
    const all = seriesFrom(res, hours, 50);
    expect(all.map((l) => l.key)).toEqual(keys);
    // An hour with no row has no value for a rate, and no calls.
    expect(all[11]).toEqual({ key: 'k12', values: [null, 0.5, null], calls: [0, 12, 0] });
    // An answer that counts nothing has no calls to read.
    const bare = { ...res, columns: res.columns.slice(0, 3), rows: res.rows.map((r) => ({ ...r, values: [r.values[0]] })) };
    expect(seriesFrom(bare, hours)[0]).toEqual({ key: 'k1', values: [null, 0.5, null] });
  });
});

describe('the list filter', () => {
  // The state field reads the clock itself.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  const firing = status({
    name: 'Shop-Errors', spec: spec({ where: 'operation:shop.checkout', notify: ['ops-hook', 'pager'], severity: 'critical' }), states: [st('ok'), st('firing')],
  });
  const muted = status({ name: 'cost-spike', spec: spec({ measure: 'cost_usd', muted_until: '2026-11-25T15:00:00Z' }), states: [st('firing')] });
  const off = status({ name: 'old-check', spec: spec({ disabled: true, muted_until: '2026-11-25T15:00:00Z' }), states: [st('firing')] });
  const idle = status({ name: 'quiet' });
  const all = [
    firing, muted, off, idle, status({ name: 'late', states: [st('pending')] }), status({ name: 'fine', states: [st('ok')] }),
    status({ name: 'bad', where_error: 'unknown key' }), status({ name: 'extra', over_limit: true }),
  ];

  it('gives each alert one state: off before muted, muted before the rest', () => {
    expect(all.map((a) => stateKey(a, NOW))).toEqual(['firing', 'muted', 'off', 'no_data', 'pending', 'ok', 'bad_filter', 'not_evaluated']);
  });

  it('filters by state, metric, channel and severity, and searches the name, the rule, the filter and the channels', () => {
    const fields = alertFields(all);
    const names = (text: string) => filterRows(all, readListText(text, fields), fields, alertText).map((a) => a.name);
    // What the old switches Firing, Muted and Off held.
    expect(names('state:firing')).toEqual(['Shop-Errors']);
    expect(names('state:muted')).toEqual(['cost-spike']);
    expect(names('state:off')).toEqual(['old-check']);
    // A value's word is the value, whatever its case.
    expect(names('state:Firing,Pending')).toEqual(['Shop-Errors', 'late']);
    expect(names('metric:cost_usd')).toEqual(['cost-spike']);
    expect(names('channel:pager')).toEqual(['Shop-Errors']);
    expect(names('severity:critical')).toEqual(['Shop-Errors']);
    expect(names('severity:warning state:ok')).toEqual(['fine']);
    expect(names('shop')).toEqual(['Shop-Errors']);
    expect(names('checkout')).toEqual(['Shop-Errors']);
    expect(names('PAGER')).toEqual(['Shop-Errors']);
    expect(names('"cost is over"')).toEqual(['cost-spike']);
    expect(readListText('state:loud', fields).errors).toEqual(['State takes Firing, Pending, OK, Muted, Off, No data, Bad filter or Not evaluated.']);
    // Metric and Channel offer what the project's alerts hold, and anything while there is none.
    expect(fields.find((f) => f.key === 'metric')!.values).toEqual(['cost_usd', 'error_rate']);
    expect(fields.find((f) => f.key === 'channel')!.values).toEqual(['ops-hook', 'pager']);
    expect(alertFields([]).find((f) => f.key === 'channel')!.values).toBeUndefined();
  });

  it('reads the one record a filter names', () => {
    expect(scopeOne('operation:support.reply')).toEqual({ kind: 'operation', name: 'support.reply' });
    expect(scopeOne('vendor:fake-a')).toEqual({ kind: 'vendor', name: 'fake-a' });
    expect(scopeOne('model:large-1')).toEqual({ kind: 'model', name: 'large-1' });
    for (const where of [undefined, '', 'operation:shop.*', '-operation:a', 'operation:a,b', 'operation:a vendor:b', 'tenant:acme', 'operation:']) {
      expect(scopeOne(where)).toBeUndefined();
    }
  });

  it('reads a scope one way: the whole project, one record, a pattern of them, or the filter as written', () => {
    expect(scopeOf(undefined)).toBeUndefined();
    expect(scopeOf('  ')).toBeUndefined();
    // One record: its kind in a word, lower case as every screen writes it, and the name the list links.
    expect(scopeOf('operation:support.reply')).toEqual({ noun: 'operation', kind: 'operation', name: 'support.reply' });
    expect(scopeOf('vendor:fake-a')).toEqual({ noun: 'vendor', kind: 'vendor', name: 'fake-a' });
    expect(scopeOf('model:large-1')).toEqual({ noun: 'model', kind: 'model', name: 'large-1' });
    // A pattern is the same words in the plural, the pattern as it is written.
    expect(scopeOf('operation:legacy.*')).toEqual({ noun: 'operations', pattern: 'legacy.*' });
    expect(scopeOf('vendor:fake-*')).toEqual({ noun: 'vendors', pattern: 'fake-*' });
    // Anything else is the filter as written.
    for (const where of ['-operation:a', 'operation:a,b', 'operation:a.*,b.*', 'operation:a vendor:b', 'tenant:acme', 'operation:', '-operation:legacy.*']) {
      expect(scopeOf(where)).toEqual({ noun: 'filter', filter: where });
    }
  });

  it('counts the states the footer names as the marks show them, leaving out the ones no alert is in', () => {
    // Two rows carry the firing mark, one of them muted: the footer counts both and says so.
    expect(all.filter((a) => stateOf(a, NOW).status === 'firing').map((a) => a.name)).toEqual(['Shop-Errors', 'cost-spike']);
    expect(stateTally(all, NOW)).toBe('2 firing, 1 of them muted, 1 pending, 1 off');
    expect(stateTally([firing, idle], NOW)).toBe('1 firing');
    expect(stateTally([idle], NOW)).toBe('');
    // Every firing alert muted, and one that is muted without firing.
    expect(stateTally([muted], NOW)).toBe('1 firing and muted');
    const hushed = status({ name: 'hushed', spec: spec({ muted_until: '2026-11-25T15:00:00Z' }), states: [st('ok')] });
    expect(stateTally([firing, hushed], NOW)).toBe('1 firing, 1 muted');
    expect(stateTally([firing, muted, hushed, off], NOW)).toBe('2 firing, 1 of them muted, 1 more muted, 1 off');
    // The amber mark has its word too, after the firing ones; a pending alert that is muted is counted as muted.
    const pending = status({ name: 'slow', states: [st('pending')] });
    const quiet = status({ name: 'quiet', spec: spec({ muted_until: '2026-11-25T15:00:00Z' }), states: [st('pending')] });
    expect(stateTally([firing, pending, off], NOW)).toBe('1 firing, 1 pending, 1 off');
    expect(stateTally([pending, quiet], NOW)).toBe('1 pending, 1 muted');
  });

  it('the status switch reads the mark: a muted alert that fires is under Firing, and anything else is every alert', () => {
    expect(STATUS_FILTERS).toEqual(['all', 'firing', 'pending', 'ok', 'off']);
    expect([null, '', 'loud', 'muted', 'firing', 'pending', 'ok', 'off'].map(statusFilter)).toEqual(['all', 'all', 'all', 'all', 'firing', 'pending', 'ok', 'off']);
    const pending = status({ name: 'slow', states: [st('pending')] });
    const fine = status({ name: 'fine', states: [st('ok')] });
    // idle has no series: its mark is the empty ring, which only All shows.
    const rows = [firing, muted, fine, off, pending, idle];
    const under = (f: StatusFilter) => rows.filter((a) => inStatus(a, f, NOW)).map((a) => a.name);
    expect(under('all')).toHaveLength(6);
    expect(under('firing')).toEqual([firing.name, muted.name]);
    expect(under('pending')).toEqual(['slow']);
    expect(under('ok')).toEqual(['fine']);
    expect(under('off')).toEqual([off.name]);
    // Every option but All says what it means.
    expect(Object.keys(STATUS_SENTENCE)).toEqual(['firing', 'pending', 'ok', 'off']);
  });

  it('a value has the tone of the state it was read in, and none for an alert that is off', () => {
    expect(valueTone(firing)).toBe('fail');
    expect(valueTone(status({ name: 'slow', states: [st('pending')] }))).toBe('warn');
    expect(valueTone(status({ name: 'fine', states: [st('ok')] }))).toBe('neutral');
    expect(valueTone(status({ name: 'gone', spec: spec({ disabled: true }), states: [st('firing')] }))).toBe('neutral');
    expect(valueTone(status({ name: 'empty', states: [] }))).toBe('neutral');
  });

  it('says each state in the kit\'s words', () => {
    expect(['ok', 'pending', 'firing', 'resolved', 'none', 'off', 'bad_filter'].map(stateWord)).toEqual(['OK', 'Pending', 'Firing', 'Resolved', 'No data', 'Off', 'Bad filter']);
    for (const s of ['ok', 'pending', 'firing', 'off', 'bad_filter', 'muted']) expect(stateWord(s)).toBe(statusOf(s, { of: 'alert' }).word);
  });
});

describe('firedRuns', () => {
  const HOURS = ['2026-11-25T06:00:00Z', '2026-11-25T07:00:00Z', '2026-11-25T08:00:00Z', '2026-11-25T09:00:00Z', '2026-11-25T10:00:00Z', '2026-11-25T11:00:00Z'];
  const line = (key: string, values: (number | null)[]) => ({ key, values });

  it('counts each run of hours the condition holds in, per series, with its peak', () => {
    const runs = firedRuns([line('fake-a', [0.1, 0.3, 0.42, 0.1, 0.25, 0.1]), line('fake-b', [0, 0, 0, 0, 0, 0.5])], HOURS, { op: '>', value: 0.2 });
    expect(runs).toEqual([
      { key: 'fake-a', from: 1, to: 2, peak: 0.42, peakAt: 2 },
      { key: 'fake-a', from: 4, to: 4, peak: 0.25, peakAt: 4 },
      { key: 'fake-b', from: 5, to: 5, peak: 0.5, peakAt: 5 },
    ]);
  });

  it('reads every comparison, and an hour with no row as 0, as the rule does', () => {
    // Under: the peak is the lowest value. The hour with no row reads 0, which is under 1: the run goes on through it.
    expect(firedRuns([line('', [3, 0, 0.5, 4, null, 0])], HOURS, { op: '<', value: 1 })).toEqual([
      { key: '', from: 1, to: 2, peak: 0, peakAt: 1 },
      { key: '', from: 4, to: 5, peak: 0, peakAt: 4 },
    ]);
    expect(firedRuns([line('', [1, 2, 1, 1, 1, 1])], HOURS, { op: '>=', value: 2 })).toHaveLength(1);
    expect(firedRuns([line('', [1, 2, 1, 1, 1, 1])], HOURS, { op: '>', value: 2 })).toEqual([]);
    expect(firedRuns([line('', [1, 2, 3, 3, 3, 3])], HOURS, { op: '<=', value: 1 })).toEqual([{ key: '', from: 0, to: 0, peak: 1, peakAt: 0 }]);
    // An op the rule does not take holds nowhere.
    expect(firedRuns([line('', [9, 9, 9, 9, 9, 9])], HOURS, { op: '==', value: 9 })).toEqual([]);
  });

  it('decides nothing in an hour under the minimum of calls, as the rule does: it starts no run and ends none', () => {
    const counted = (values: (number | null)[], calls: number[]) => ({ key: '', values, calls });
    // One call that failed in a quiet hour is 100%, and no reason to fire.
    const night = counted([1, 0.02, 0.03, 0.02, 0.02, 0.02], [1, 40, 40, 40, 40, 40]);
    expect(firedRuns([night], HOURS, { op: '>', value: 0.05 })).toHaveLength(1);
    expect(firedRuns([night], HOURS, { op: '>', value: 0.05 }, HOURS.length, 20)).toEqual([]);
    // Calls under 5 can never fire under a minimum of 20 calls; with no minimum every quiet hour does.
    const calls = counted([0, 0, 3, 30, 0, 0], [0, 0, 3, 30, 0, 0]);
    expect(firedRuns([calls], HOURS, { op: '<', value: 5 }, HOURS.length, 20)).toEqual([]);
    expect(firedRuns([calls], HOURS, { op: '<', value: 5 }, HOURS.length, 0)).toEqual([
      { key: '', from: 0, to: 2, peak: 0, peakAt: 0 }, { key: '', from: 4, to: 5, peak: 0, peakAt: 4 },
    ]);
    // A firing rule stays as it is through an hour it cannot decide: one time, not two. An hour that decides ends it.
    const dip = counted([0.3, 0.9, 0.4, 0.01, 0.9, 0.3], [50, 2, 50, 50, 3, 50]);
    expect(firedRuns([dip], HOURS, { op: '>', value: 0.2 }, HOURS.length, 20)).toEqual([
      { key: '', from: 0, to: 2, peak: 0.4, peakAt: 2 }, { key: '', from: 5, to: 5, peak: 0.3, peakAt: 5 },
    ]);
    // Lines that came with no calls are read by their values alone.
    expect(firedRuns([line('', [1, 0, 0, 0, 0, 0])], HOURS, { op: '>', value: 0.05 }, HOURS.length, 20)).toHaveLength(1);
  });

  it('reads an hour with no row as the server does: value 0 and no calls', () => {
    const counted = (values: (number | null)[], calls: number[], key = '') => ({ key, values, calls });
    // A rate has no value in an hour with no calls. With a minimum of 0 the rule decides there, on 0: under a
    // threshold it holds, over one it does not.
    const quiet = counted([0.5, null, null, 0.5, 0.1, null], [40, 0, 0, 40, 40, 0]);
    expect(firedRuns([quiet], HOURS, { op: '<', value: 0.2 }, HOURS.length, 0)).toEqual([
      { key: '', from: 1, to: 2, peak: 0, peakAt: 1 }, { key: '', from: 4, to: 5, peak: 0, peakAt: 5 },
    ]);
    expect(firedRuns([quiet], HOURS, { op: '>', value: 0.2 }, HOURS.length, 0)).toEqual([
      { key: '', from: 0, to: 0, peak: 0.5, peakAt: 0 }, { key: '', from: 3, to: 3, peak: 0.5, peakAt: 3 },
    ]);
    // With a minimum over 0 that hour has fewer calls: nothing is decided, and a run goes on through it.
    expect(firedRuns([quiet], HOURS, { op: '>', value: 0.2 }, HOURS.length, 20)).toEqual([{ key: '', from: 0, to: 3, peak: 0.5, peakAt: 0 }]);
    expect(firedRuns([line('', [0.5, null, 0.5, 0.1, 0.1, 0.1])], HOURS, { op: '>', value: 0.2 }, HOURS.length, 20)).toEqual([{ key: '', from: 0, to: 2, peak: 0.5, peakAt: 0 }]);
    // A row with no value (a rate nothing of that hour counts toward) decides nothing, at any minimum.
    const gap = counted([0.5, null, 0.5, 0.1, 0.1, 0.1], [40, 40, 40, 40, 40, 40]);
    expect(firedRuns([gap], HOURS, { op: '>', value: 0.2 }, HOURS.length, 0)).toEqual([{ key: '', from: 0, to: 2, peak: 0.5, peakAt: 0 }]);
    expect(firedRuns([gap], HOURS, { op: '<', value: 0.2 }, HOURS.length, 0)).toEqual([{ key: '', from: 3, to: 5, peak: 0.1, peakAt: 3 }]);
    // Split by a key, a series with no row is read only while it is not ok: its 0 keeps a run going or ends it, and
    // starts none. A sum's hour with no row is the same hour, though the chart draws it as 0.
    const a = counted([0.5, null, null, 0.1, null, null], [40, 0, 0, 40, 0, 0], 'fake-a');
    expect(firedRuns([a], HOURS, { op: '<', value: 0.2 }, HOURS.length, 0, true)).toEqual([{ key: 'fake-a', from: 3, to: 5, peak: 0, peakAt: 4 }]);
    expect(firedRuns([a], HOURS, { op: '>', value: 0.2 }, HOURS.length, 0, true)).toEqual([{ key: 'fake-a', from: 0, to: 0, peak: 0.5, peakAt: 0 }]);
    const sum = counted([0, 0, 3, 30, 0, 0], [0, 0, 3, 30, 0, 0], 'fake-b');
    expect(firedRuns([sum], HOURS, { op: '<', value: 5 }, HOURS.length, 0, true)).toEqual([{ key: 'fake-b', from: 2, to: 2, peak: 3, peakAt: 2 }]);
  });

  it('leaves out the hours past last: an hour still running holds only part of a sum', () => {
    expect(firedRuns([line('', [0, 0, 0, 0, 9, 9])], HOURS, { op: '>', value: 5 }, 5)).toEqual([{ key: '', from: 4, to: 4, peak: 9, peakAt: 4 }]);
    expect(firedRuns([line('', [0, 0, 0, 0, 0, 9])], HOURS, { op: '>', value: 5 }, 5)).toEqual([]);
  });

  it('says how often in words', () => {
    expect(firedWords(0)).toBe('Would not have fired');
    expect(firedWords(1)).toBe('Would have fired once');
    expect(firedWords(2)).toBe('Would have fired twice');
    expect(firedWords(3)).toBe('Would have fired 3 times');
    expect(firedWords(1204)).toBe('Would have fired 1,204 times');
  });
});
