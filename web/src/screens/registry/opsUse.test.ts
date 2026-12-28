// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { callsOf, daySpec, dayUseSpec, health, healthWord, slow } from './opsUse';

describe('daySpec', () => {
  it('asks for the calls of every operation from the top of the hour, 24 hours back', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    expect(daySpec(at)).toEqual({
      grain: 'calls', measures: ['calls', 'error_rate', 'call_latency_p95_ms', 'cost_usd'], by: ['operation'],
      since: '2026-12-26T10:00:00.000Z', limit: 50, order: '-calls',
    });
    // A redraw within the hour asks the same question, so nothing is sent again.
    expect(daySpec(at + 15 * 60_000)).toEqual(daySpec(at));
  });

  it('asks for one operation alone for its page', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    expect(daySpec(at, 'support.reply')).toEqual({ ...daySpec(at), where: 'operation:support.reply' });
  });
});

describe('dayUseSpec', () => {
  it("asks for one model's or one vendor's calls and cost of the same 24 hours, for its page's header", () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    // A model's calls are whole calls, as its card and the Operations list count them.
    expect(dayUseSpec('model', 'large-1', at)).toEqual({
      grain: 'calls', measures: ['calls', 'cost_usd'], by: ['model'], where: 'model:large-1', since: daySpec(at).since, limit: 50, order: '-calls',
    });
    // A vendor's are the attempts it took: a call it failed and another vendor answered is its call too.
    expect(dayUseSpec('vendor', 'fake-a', at)).toEqual({
      grain: 'attempts', measures: ['calls', 'cost_usd'], by: ['vendor'], where: 'vendor:fake-a', since: daySpec(at).since, limit: 50, order: '-calls',
    });
  });
});

describe('callsOf', () => {
  it('is the call list behind a number: the same operation from the same moment', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    const read = (href: string) => Object.fromEntries(new URLSearchParams(href.split('?')[1]));
    const since = daySpec(at).since;
    expect(callsOf('support.reply', {}, at).split('?')[0]).toBe('#/calls');
    expect(read(callsOf('support.reply', {}, at))).toEqual({ q: 'operation:support.reply', since });
    expect(read(callsOf('support.reply', { failed: true }, at))).toEqual({ q: 'operation:support.reply -status:ok', since });
    expect(read(callsOf('support.reply', { sort: 'duration' }, at))).toEqual({ q: 'operation:support.reply', since, sort: '-duration' });
  });

  it('narrows the list by a filter the server applies: the calls that took a time or longer, the ones that cost anything', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    const read = (href: string) => Object.fromEntries(new URLSearchParams(href.split('?')[1]));
    const since = daySpec(at).since;
    expect(read(callsOf('support.reply', { slow: 4100 }, at))).toEqual({ q: 'operation:support.reply latency:>=4100', since });
    expect(read(callsOf('support.reply', { paid: true }, at))).toEqual({ q: 'operation:support.reply cost:>0', since });
    expect(read(callsOf('support.reply', { failed: true, slow: 250 }, at))).toEqual({ q: 'operation:support.reply -status:ok latency:>=250', since });
    // No time to filter by is no filter.
    expect(read(callsOf('support.reply', { slow: 0 }, at))).toEqual({ q: 'operation:support.reply', since });
  });
});

describe('health', () => {
  it('reads the last 24 hours as one status and what the mark says', () => {
    expect(health({ calls: 1204, errorRate: 0.048 }, false)).toEqual({ value: 'ok', label: 'Serving: 1,204 calls in the last 24 hours' });
    expect(health({ calls: 1, errorRate: 0 }, false)).toEqual({ value: 'ok', label: 'Serving: 1 call in the last 24 hours' });
    expect(health({ calls: 24, errorRate: 0.083 }, false)).toEqual({ value: 'error', label: 'Failing: 8.3% of 24 calls failed in the last 24 hours' });
    expect(health({ calls: 20, errorRate: 0.05 }, false).value).toBe('error');
    expect(health({ calls: 0 }, false)).toEqual({ value: undefined, label: 'No calls in the last 24 hours' });
    expect(health({}, false)).toEqual({ value: undefined, label: 'Loading the calls of the last 24 hours' });
    expect(health({ folded: true }, false)).toEqual({ value: undefined, label: 'Not among the 50 operations with the most calls in the last 24 hours' });
    expect(health({ calls: 9 }, true)).toEqual({ value: undefined, label: 'The calls of the last 24 hours could not be read' });
  });

  it('is slow, in amber, from a p95 of 5 s up, and failing first when it is both', () => {
    expect(health({ calls: 204, errorRate: 0.034, p95: 22_000 }, false)).toEqual({ value: undefined, tone: 'warn', label: 'Slow: a p95 of 22\u00a0s over 204 calls in the last 24 hours' });
    expect(health({ calls: 1, errorRate: 0, p95: 5000 }, false).tone).toBe('warn');
    expect(health({ calls: 204, errorRate: 0, p95: 4999 }, false)).toEqual({ value: 'ok', label: 'Serving: 204 calls in the last 24 hours' });
    expect(health({ calls: 24, errorRate: 0.083, p95: 22_000 }, false)).toEqual({ value: 'error', label: 'Failing: 8.3% of 24 calls failed in the last 24 hours' });
    expect(slow({ calls: 24, errorRate: 0.083, p95: 22_000 })).toBe(true);
    expect(slow({ calls: 24 })).toBe(false);
  });
});

describe('healthWord', () => {
  it('is the same status in a word, and nothing while the numbers load', () => {
    expect(healthWord({ calls: 1204, errorRate: 0.048 }, false)).toBe('Serving');
    expect(healthWord({ calls: 24, errorRate: 0.083 }, false)).toBe('Failing');
    expect(healthWord({ calls: 24, errorRate: 0.01, p95: 6800 }, false)).toBe('Slow');
    expect(healthWord({ calls: 24, errorRate: 0.083, p95: 6800 }, false)).toBe('Failing');
    expect(healthWord({ calls: 0 }, false)).toBe('No calls');
    expect(healthWord({}, false)).toBeUndefined();
    expect(healthWord({ calls: 9 }, true)).toBe('Calls not read');
  });
});
